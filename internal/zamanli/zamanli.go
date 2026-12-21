// Package zamanli runs the Ekip edition's scheduled reports: when a week
// or month ends, the audit report for it is written to the archive folder
// (lisans.Arsiv) and e-mailed to the configured recipients
// (lisans.RaporEposta). What has been done is remembered in a small state
// file, so a restart neither repeats nor skips a period.
package zamanli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/eposta"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/lisans"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
)

// Gonderici sends one e-mail; *eposta.Gonderici satisfies it.
type Gonderici interface {
	Gonder(eposta.Ileti) error
}

// Calistirici runs scheduled reports.
type Calistirici struct {
	Policy    func() *policy.Policy
	AuditPath string
	AuditKey  []byte
	License   *lisans.Lisans
	// DurumYolu is the state file; it sits next to the audit log.
	DurumYolu string
	// Eposta builds a sender for the current settings; tests replace it.
	Eposta func(eposta.Ayar) Gonderici
	Now    func() time.Time
	Log    *slog.Logger

	mu       sync.Mutex
	sonHata  map[string]time.Time // görev → son başarısız deneme
	uyarildi map[string]bool
}

// TekrarBekleme is how long a failed task waits before it is retried.
const TekrarBekleme = time.Hour

func (c *Calistirici) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Calistirici) log() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}

// Calis checks once a minute until ctx ends.
func (c *Calistirici) Calis(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		c.Tik()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Donem is one report period.
type Donem struct {
	Bas, Son time.Time // [Bas, Son)
	Ad       string    // 2026-11 ya da 2026-11-16-hafta
}

// SonBiten is the last period that has fully ended at now, in now's zone.
func SonBiten(now time.Time, siklik string) Donem {
	y, m, d := now.Date()
	loc := now.Location()
	if siklik == "haftalik" {
		today := time.Date(y, m, d, 0, 0, 0, 0, loc)
		back := (int(today.Weekday()) + 6) % 7 // pazartesiden bu yana gün
		son := today.AddDate(0, 0, -back)
		bas := son.AddDate(0, 0, -7)
		return Donem{bas, son, bas.Format("2006-01-02") + "-hafta"}
	}
	son := time.Date(y, m, 1, 0, 0, 0, 0, loc)
	bas := son.AddDate(0, -1, 0)
	return Donem{bas, son, bas.Format("2006-01")}
}

// durum is the state file.
type durum struct {
	Arsiv  string `json:"arsiv,omitempty"`  // arşive yazılan son dönem
	Eposta string `json:"eposta,omitempty"` // e-postayla gönderilen son dönem
}

func (c *Calistirici) oku() durum {
	var d durum
	if b, err := os.ReadFile(c.DurumYolu); err == nil {
		json.Unmarshal(b, &d)
	}
	return d
}

func (c *Calistirici) yaz(d durum) error {
	b, _ := json.MarshalIndent(d, "", "  ")
	tmp := c.DurumYolu + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.DurumYolu)
}

// uyar logs a message once per key, so a missing license does not fill
// the log every minute.
func (c *Calistirici) uyar(key, msg string, args ...any) {
	if c.uyarildi == nil {
		c.uyarildi = map[string]bool{}
	}
	if !c.uyarildi[key] {
		c.uyarildi[key] = true
		c.log().Warn(msg, args...)
	}
}

func (c *Calistirici) bekliyor(gorev string, now time.Time) bool {
	t, ok := c.sonHata[gorev]
	return ok && now.Sub(t) < TekrarBekleme
}

func (c *Calistirici) basarisiz(gorev string, now time.Time, err error) {
	if c.sonHata == nil {
		c.sonHata = map[string]time.Time{}
	}
	c.sonHata[gorev] = now
	c.log().Error("zamanlanmış rapor: "+gorev+" yapılamadı; 1 saat sonra yeniden denenecek", "hata", err)
}

// Tik does whatever is due now. It returns the first error, if any; the
// failed task is retried after TekrarBekleme.
func (c *Calistirici) Tik() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.Policy()
	r := p.Rapor
	if !r.Etkin() {
		return nil
	}
	now := c.now()
	if c.AuditPath == "" {
		c.uyar("denetim", "zamanlanmış rapor için denetim kaydı açık olmalı (denetim.dosya)")
		return nil
	}
	arsiv := r.Arsiv != ""
	if arsiv && !c.License.Var(lisans.Arsiv, now) {
		c.uyar("lisans-arsiv", "rapor arşivi Ekip/Kurumsal lisans gerektirir; arşiv yazılmıyor")
		arsiv = false
	}
	mail := len(r.Alicilar) > 0
	if mail && !c.License.Var(lisans.RaporEposta, now) {
		c.uyar("lisans-eposta", "rapor e-postası Ekip/Kurumsal lisans gerektirir; gönderilmiyor")
		mail = false
	}
	if !arsiv && !mail {
		return nil
	}

	donem := SonBiten(now, r.Siklik)
	st := c.oku()
	needArsiv := arsiv && st.Arsiv != donem.Ad && !c.bekliyor("arsiv", now)
	needMail := mail && st.Eposta != donem.Ad && !c.bekliyor("eposta", now)
	if !needArsiv && !needMail {
		return nil
	}

	o := audit.ReportOptions{From: donem.Bas, To: donem.Son, Now: now, Key: c.AuditKey, Targets: map[string]string{}}
	for name, t := range p.Hedefler {
		o.Targets[name] = t.Tur
	}
	rep, err := audit.BuildReport(c.AuditPath, o)
	if err != nil {
		if needArsiv {
			c.basarisiz("arsiv", now, err)
		}
		if needMail {
			c.basarisiz("eposta", now, err)
		}
		return err
	}
	files, err := dosyalar(rep)
	if err != nil {
		return err
	}

	var first error
	if needArsiv {
		if err := arsivle(r.Arsiv, donem.Ad, files); err != nil {
			c.basarisiz("arsiv", now, err)
			first = err
		} else {
			st.Arsiv = donem.Ad
			delete(c.sonHata, "arsiv")
			c.log().Info("rapor arşive yazıldı", "donem", donem.Ad, "klasor", r.Arsiv)
			ay := r.ArsivAy
			if ay == 0 {
				ay = 12
			}
			if n, err := Temizle(r.Arsiv, now.AddDate(0, -ay, 0)); err != nil {
				c.log().Warn("eski arşiv dosyaları silinemedi", "hata", err)
			} else if n > 0 {
				c.log().Info("saklama süresi dolan arşiv dosyaları silindi", "sayi", n)
			}
		}
	}
	if needMail {
		g := c.Eposta
		if g == nil {
			g = func(a eposta.Ayar) Gonderici { return &eposta.Gonderici{Ayar: a} }
		}
		msg := eposta.Ileti{
			Alicilar: r.Alicilar,
			Konu:     "KVKK Kalkanı denetim raporu · " + donem.Ad,
			Metin:    ozet(rep, donem),
			Ekler: []eposta.Ek{
				{Ad: "kalkan-rapor-" + donem.Ad + ".html", Tur: "text/html; charset=utf-8", Veri: files["html"]},
				{Ad: "kalkan-rapor-" + donem.Ad + ".csv", Tur: "text/csv; charset=utf-8", Veri: files["csv"]},
			},
		}
		if err := g(p.Eposta).Gonder(msg); err != nil {
			c.basarisiz("eposta", now, err)
			if first == nil {
				first = err
			}
		} else {
			st.Eposta = donem.Ad
			delete(c.sonHata, "eposta")
			c.log().Info("rapor e-postası gönderildi", "donem", donem.Ad, "alici", len(r.Alicilar))
		}
	}
	if err := c.yaz(st); err != nil && first == nil {
		first = err
	}
	return first
}

func dosyalar(r *audit.Report) (map[string][]byte, error) {
	out := map[string][]byte{}
	for ext, f := range map[string]func(*bytes.Buffer) error{
		"md":   func(b *bytes.Buffer) error { return r.Markdown(b) },
		"html": func(b *bytes.Buffer) error { return r.HTML(b) },
		"csv":  func(b *bytes.Buffer) error { return r.CSV(b) },
	} {
		var b bytes.Buffer
		if err := f(&b); err != nil {
			return nil, err
		}
		out[ext] = b.Bytes()
	}
	return out, nil
}

func arsivle(dir, ad string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for ext, data := range files {
		path := filepath.Join(dir, ad+"."+ext)
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
	}
	return nil
}

// ozet is the e-mail body: a few numbers, no personal data.
func ozet(r *audit.Report, d Donem) string {
	var b strings.Builder
	son := d.Son.AddDate(0, 0, -1)
	fmt.Fprintf(&b, "KVKK Kalkanı denetim raporu: %s – %s\n\n", d.Bas.Format("02.01.2006"), son.Format("02.01.2006"))
	fmt.Fprintf(&b, "İstek:                       %d\n", r.Kayit)
	fmt.Fprintf(&b, "Bulunan veri:                %d\n", r.Bulgu)
	fmt.Fprintf(&b, "Maskelenen:                  %d (kişisel verinin %s)\n", r.Maskelenen, r.Oran())
	fmt.Fprintf(&b, "Buluta maskesiz giden:       %d\n", r.BulutaAcikToplam)
	engel := 0
	for _, e := range r.Engeller {
		engel += e.Sayi
	}
	fmt.Fprintf(&b, "Engellenen istek:            %d\n", engel)
	zincir := "sağlam"
	if !r.Zincir.Saglam {
		zincir = "SORUNLU: " + r.Zincir.Hata
	}
	fmt.Fprintf(&b, "Denetim kaydı zinciri:       %s\n", zincir)
	if len(r.Politika) > 0 {
		fmt.Fprintf(&b, "Politika değişikliği:        %d\n", len(r.Politika))
	}
	b.WriteString("\nAyrıntılı rapor ektedir (HTML; tarayıcıda açıp PDF olarak yazdırılabilir). Rapor ham kişisel veri içermez.\n")
	return b.String()
}

// Dosya is one archived report file.
type Dosya struct {
	Ad    string    `json:"ad"`
	Donem string    `json:"donem"`
	Bicim string    `json:"bicim"`
	Boyut int64     `json:"boyut"`
	Zaman time.Time `json:"zaman"`
}

// donemBasi parses a period name back to its start.
func donemBasi(ad string) (time.Time, bool) {
	if t, err := time.ParseInLocation("2006-01-02", strings.TrimSuffix(ad, "-hafta"), time.Local); err == nil && strings.HasSuffix(ad, "-hafta") {
		return t, true
	}
	if t, err := time.ParseInLocation("2006-01", ad, time.Local); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// Liste lists the archive, newest period first. Only files whose names
// the archive itself writes are listed.
func Liste(dir string) ([]Dosya, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Dosya{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Dosya{}
	for _, e := range ents {
		name := e.Name()
		ext := filepath.Ext(name)
		donem := strings.TrimSuffix(name, ext)
		if e.IsDir() || (ext != ".md" && ext != ".html" && ext != ".csv") {
			continue
		}
		if _, ok := donemBasi(donem); !ok {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Dosya{Ad: name, Donem: donem, Bicim: ext[1:], Boyut: info.Size(), Zaman: info.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Donem != out[j].Donem {
			a, _ := donemBasi(out[i].Donem)
			b, _ := donemBasi(out[j].Donem)
			return a.After(b)
		}
		return out[i].Bicim < out[j].Bicim
	})
	return out, nil
}

// Temizle deletes archived reports of periods that started before cutoff
// and returns how many files it removed.
func Temizle(dir string, cutoff time.Time) (int, error) {
	files, err := Liste(dir)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, f := range files {
		if bas, _ := donemBasi(f.Donem); bas.Before(cutoff) {
			if err := os.Remove(filepath.Join(dir, f.Ad)); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}
