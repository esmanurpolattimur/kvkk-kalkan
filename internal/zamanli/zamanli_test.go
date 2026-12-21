package zamanli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/eposta"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/lisans"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
)

type fakeMail struct {
	sent []eposta.Ileti
	err  error
}

func (f *fakeMail) Gonder(m eposta.Ileti) error {
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, m)
	return nil
}

func TestSonBiten(t *testing.T) {
	loc := time.FixedZone("TRT", 3*3600)
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, loc) // pazartesi
	if d := SonBiten(now, "aylik"); d.Ad != "2026-11" || !d.Son.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, loc)) {
		t.Errorf("aylık: %+v", d)
	}
	if d := SonBiten(now, "haftalik"); d.Ad != "2026-12-14-hafta" || !d.Son.Equal(time.Date(2026, 12, 21, 0, 0, 0, 0, loc)) {
		t.Errorf("haftalık (pazartesi): %+v", d)
	}
	if d := SonBiten(now.AddDate(0, 0, 6), "haftalik"); d.Ad != "2026-12-14-hafta" {
		t.Errorf("haftalık (pazar): %+v", d)
	}
	if d := SonBiten(time.Date(2027, 1, 3, 0, 0, 0, 0, loc), "aylik"); d.Ad != "2026-12" {
		t.Errorf("yıl dönümü: %+v", d)
	}
}

func setup(t *testing.T, paket lisans.Paket) (*Calistirici, *policy.Policy, *fakeMail, string) {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "denetim.jsonl")
	l, err := audit.Open(logPath, []byte("anahtar"))
	if err != nil {
		t.Fatal(err)
	}
	for _, z := range []time.Time{time.Date(2026, 11, 5, 12, 0, 0, 0, time.Local), time.Date(2026, 12, 2, 12, 0, 0, 0, time.Local)} {
		l.Append(audit.Record{Zaman: z, IstekID: "x", Hedef: "bulut", Eylem: "iletildi"})
	}
	l.Close()
	p := policy.Default()
	p.Eposta = eposta.Ayar{Sunucu: "smtp.ornek.com:587", Gonderen: "kalkan@ornek.com"}
	p.Rapor.Alicilar = []string{"kvkk@ornek.com"}
	p.Rapor.Arsiv = filepath.Join(dir, "arsiv")
	var lic *lisans.Lisans
	if paket != lisans.Topluluk {
		lic, _ = lisans.YalnizTest(lisans.Bilgi{No: "1", Musteri: "T", Paket: paket, AgGecidi: 1, Verilis: "2026-01-01", Bitis: "2099-01-01"})
	}
	m := &fakeMail{}
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	c := &Calistirici{Policy: func() *policy.Policy { return p }, AuditPath: logPath, AuditKey: []byte("anahtar"), License: lic,
		DurumYolu: logPath + ".rapor-durum.json", Eposta: func(eposta.Ayar) Gonderici { return m }, Now: func() time.Time { return now }}
	return c, p, m, dir
}

func TestTikArsivVeEposta(t *testing.T) {
	c, p, m, dir := setup(t, lisans.Ekip)
	if err := c.Tik(); err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 1 || !strings.Contains(m.sent[0].Konu, "2026-11") || len(m.sent[0].Ekler) != 2 {
		t.Fatalf("e-posta: %+v", m.sent)
	}
	if !strings.Contains(m.sent[0].Metin, "İstek:                       1") {
		t.Errorf("özet yalnız dönemi saymalı:\n%s", m.sent[0].Metin)
	}
	files, _ := Liste(p.Rapor.Arsiv)
	if len(files) != 3 || files[0].Donem != "2026-11" {
		t.Fatalf("arşiv: %+v", files)
	}
	// Aynı dönem tekrar gönderilmez, yeniden başlatmada da.
	c.Tik()
	c2, _, _, _ := setup(t, lisans.Ekip)
	c2.DurumYolu, c2.AuditPath, c2.Eposta = c.DurumYolu, c.AuditPath, c.Eposta
	c2.Policy = c.Policy
	c2.Tik()
	if len(m.sent) != 1 {
		t.Fatalf("aynı dönem %d kez gönderildi", len(m.sent))
	}
	_ = dir
}

func TestTikLisanssiz(t *testing.T) {
	c, p, m, _ := setup(t, lisans.Topluluk)
	if err := c.Tik(); err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 0 {
		t.Fatal("lisanssız e-posta gönderildi")
	}
	if files, _ := Liste(p.Rapor.Arsiv); len(files) != 0 {
		t.Fatal("lisanssız arşiv yazıldı")
	}
}

// Gönderim başarısızsa arşiv yine yazılır; e-posta bir saat sonra yeniden denenir.
func TestTikHataSonraTekrar(t *testing.T) {
	c, p, m, _ := setup(t, lisans.Ekip)
	m.err = errors.New("sunucu kapalı")
	now := c.Now()
	if err := c.Tik(); err == nil {
		t.Fatal("hata dönmedi")
	}
	if files, _ := Liste(p.Rapor.Arsiv); len(files) != 3 {
		t.Fatal("e-posta hatası arşivi engelledi")
	}
	m.err = nil
	c.Tik()
	if len(m.sent) != 0 {
		t.Fatal("bekleme süresinden önce yeniden denendi")
	}
	c.Now = func() time.Time { return now.Add(TekrarBekleme + time.Minute) }
	if err := c.Tik(); err != nil || len(m.sent) != 1 {
		t.Fatalf("yeniden deneme: %v %d", err, len(m.sent))
	}
}

func TestTemizle(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"2025-10.html", "2025-10.csv", "2025-12.html", "2026-11-16-hafta.md", "notlar.txt", "rastgele.html"} {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}
	n, err := Temizle(dir, time.Date(2025, 12, 1, 0, 0, 0, 0, time.Local))
	if err != nil || n != 2 {
		t.Fatalf("silinen %d, %v", n, err)
	}
	files, _ := Liste(dir)
	if len(files) != 2 || files[0].Ad != "2026-11-16-hafta.md" {
		t.Fatalf("kalan: %+v", files)
	}
	if _, err := os.Stat(filepath.Join(dir, "notlar.txt")); err != nil {
		t.Fatal("arşive ait olmayan dosya silindi")
	}
}
