// Package panel serves the local web panel at /panel/: a live summary of
// the audit log, recent requests, the active policy, a "try a text" box
// and report downloads. It only ever answers loopback clients that reach
// it by a loopback host name, and it never shows raw values from the
// log (the log only holds fingerprints).
package panel

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/vault"
)

//go:embed web
var webFS embed.FS

const maxTry = 64 << 10 // "dene" kutusuna en çok 64 KB

// Server holds what the panel reads.
type Server struct {
	Policy     *policy.Policy // Live boşsa kullanılır (salt okunur)
	Live       *policy.Live   // doluysa panel politikayı değiştirebilir
	ConfigPath string         // değişikliklerin yazılacağı YAML dosyası
	Audit      *audit.Log     // politika değişiklikleri buraya kaydedilir
	AuditPath  string         // boşsa denetim kapalı
	Version    string
	Now        func() time.Time
}

// Handler returns the panel routes, all under /panel/.
func (s *Server) Handler() http.Handler {
	if s.Now == nil {
		s.Now = time.Now
	}
	static, _ := fs.Sub(webFS, "web")
	mux := http.NewServeMux()
	mux.Handle("GET /panel/", http.StripPrefix("/panel/", http.FileServerFS(static)))
	mux.HandleFunc("GET /panel/api/ozet", s.summary)
	mux.HandleFunc("GET /panel/api/politika", s.policy)
	mux.HandleFunc("PUT /panel/api/politika", s.updatePolicy)
	mux.HandleFunc("POST /panel/api/dene", s.try)
	mux.HandleFunc("GET /panel/api/rapor", s.report)
	return guard(mux)
}

// guard rejects anything that is not a loopback client using a loopback
// host name (DNS rebinding), and cross-site writes (CSRF).
func guard(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackAddr(r.RemoteAddr) || !loopbackHost(r.Host) {
			http.Error(w, "panel yalnız bu bilgisayardan açılabilir", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			site := r.Header.Get("Sec-Fetch-Site")
			if r.Header.Get("X-Kalkan-Panel") != "1" || site != "" && site != "same-origin" {
				http.Error(w, "geçersiz istek kaynağı", http.StatusForbidden)
				return
			}
		}
		hd := w.Header()
		hd.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

func loopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	e := json.NewEncoder(w)
	e.SetEscapeHTML(false)
	e.Encode(v)
}

func (s *Server) targets() map[string]string {
	m := map[string]string{}
	for n, t := range s.pol().Hedefler {
		m[n] = t.Tur
	}
	return m
}

// period turns ?gun=N into [from, now); 0 or missing means all time.
func (s *Server) period(r *http.Request) (from time.Time, days int) {
	days, _ = strconv.Atoi(r.URL.Query().Get("gun"))
	if days <= 0 {
		return time.Time{}, 0
	}
	days = min(days, 3660)
	y, m, d := s.Now().Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, s.Now().Location())
	return start.AddDate(0, 0, -(days - 1)), days
}

type recentFinding struct {
	Tur        string `json:"tur"`
	Kategori   string `json:"kategori"`
	Sayi       int    `json:"sayi"`
	Maskelenen int    `json:"maskelenen"`
}

type recent struct {
	Zaman     time.Time       `json:"zaman"`
	Hedef     string          `json:"hedef"`
	HedefTuru string          `json:"hedef_turu"`
	Eylem     string          `json:"eylem"`
	Gerekce   string          `json:"gerekce,omitempty"`
	Uyarilar  []string        `json:"uyarilar,omitempty"`
	Bulgular  []recentFinding `json:"bulgular"`
	Acik      int             `json:"acik"` // maskelenmeden buluta giden kişisel veri
}

func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"surum": s.Version, "denetim": s.AuditPath != ""}
	if s.AuditPath == "" {
		writeJSON(w, out)
		return
	}
	from, days := s.period(r)
	opts := audit.ReportOptions{From: from, Targets: s.targets(), Now: s.Now()}
	rep, err := audit.BuildReport(s.AuditPath, opts)
	if errors.Is(err, os.ErrNotExist) {
		out["bos"] = true
		writeJSON(w, out)
		return
	}
	if err != nil {
		http.Error(w, "denetim kaydı okunamadı: "+err.Error(), http.StatusInternalServerError)
		return
	}
	recs, _ := audit.Records(s.AuditPath)
	var last []recent
	for i := len(recs) - 1; i >= 0 && len(last) < 30; i-- {
		rec := recs[i]
		if !from.IsZero() && rec.Zaman.Before(from) {
			break
		}
		last = append(last, toRecent(rec, opts))
	}
	blocked, local := 0, 0
	for _, k := range rep.Turler {
		blocked += k.Engellenen
		local += k.YereleAcik
	}
	out["gun"] = days
	out["kayit"] = rep.Kayit
	out["oturum"] = rep.Oturum
	out["bulgu"] = rep.Bulgu
	out["maskelenen"] = rep.Maskelenen
	out["engellenen"] = blocked
	out["yerelde"] = local
	out["kisisel_iletilen"] = rep.KisiselIletilen
	out["kisisel_maskelenen"] = rep.KisiselMaskelenen
	out["buluta_acik"] = rep.BulutaAcikToplam
	out["ozel_bulutta"] = rep.OzelNitelikliBulutta
	out["turler"] = rep.Turler
	out["hedefler"] = rep.Hedefler
	out["gunler"] = rep.Gunler
	out["zincir"] = rep.Zincir
	if last == nil {
		last = []recent{}
	}
	out["son"] = last
	writeJSON(w, out)
}

func toRecent(rec audit.Record, o audit.ReportOptions) recent {
	tk := o.TargetKind(rec.Hedef)
	out := recent{Zaman: rec.Zaman, Hedef: rec.Hedef, HedefTuru: tk, Eylem: rec.Eylem,
		Gerekce: rec.Gerekce, Uyarilar: rec.Uyarilar, Bulgular: []recentFinding{}}
	idx := map[string]int{}
	for _, f := range rec.Bulgular {
		i, ok := idx[f.Tur]
		if !ok {
			i = len(out.Bulgular)
			idx[f.Tur] = i
			out.Bulgular = append(out.Bulgular, recentFinding{Tur: f.Tur, Kategori: f.Kategori})
		}
		out.Bulgular[i].Sayi++
		if f.Maskelendi {
			out.Bulgular[i].Maskelenen++
		}
		personal := f.Kategori == "kisisel" || f.Kategori == "ozel_nitelikli"
		if personal && !f.Maskelendi && rec.Eylem != "engellendi" && tk != "yerel" && tk != "mcp" {
			out.Acik++
		}
	}
	return out
}

func (s *Server) pol() *policy.Policy {
	if s.Live != nil {
		return s.Live.Get()
	}
	return s.Policy
}

func (s *Server) policy(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.policyView(s.pol()))
}

// allowed lists the actions the panel offers for each category.
// Özel nitelikli veri ve enjeksiyon belge düzeyinde sinyallerdir:
// maskelenecek bir değerleri yoktur.
var allowed = map[detect.Category][]policy.Action{
	detect.Kisisel:       {policy.Maskele, policy.Engelle, policy.Yerel, policy.Uyar, policy.Izin},
	detect.OzelNitelikli: {policy.Yerel, policy.Engelle, policy.Uyar, policy.Izin},
	detect.Sir:           {policy.Engelle, policy.Maskele, policy.Yerel, policy.Uyar, policy.Izin},
	detect.Enjeksiyon:    {policy.Uyar, policy.Engelle, policy.Yerel, policy.Izin},
}

func (s *Server) policyView(p *policy.Policy) map[string]any {
	type target struct {
		Ad, URL, Tur, API, Model string
	}
	var ts []target
	for n, t := range p.Hedefler {
		ts = append(ts, target{n, t.URL, t.Tur, t.APIType(), t.Model})
	}
	slices.SortFunc(ts, func(a, b target) int { return strings.Compare(a.Ad, b.Ad) })
	cats := map[string]string{}
	izinli := map[string][]policy.Action{}
	for _, c := range policy.Categories {
		cats[string(c)] = string(p.Action(c))
		izinli[string(c)] = allowed[c]
	}
	return map[string]any{
		"duzenlenebilir": s.Live != nil, "dosya": s.ConfigPath, "izinli": izinli,
		"surum": s.Version, "kategoriler": cats, "hedefler": ts,
		"openai":          map[string]string{"varsayilan": p.VarsayilanHedef, "yerel": p.YerelHedef},
		"anthropic":       map[string]string{"varsayilan": p.AnthropicHedef, "yerel": p.AnthropicYerelHedef},
		"yerelde_maskele": p.YereldeMaskele, "denetim": p.Denetim.Dosya,
		"kasa": p.Kasa.Dosya, "oturum_dakika": p.OturumDakika,
	}
}

func (s *Server) updatePolicy(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "JSON bekleniyor", http.StatusUnsupportedMediaType)
		return
	}
	if s.Live == nil {
		http.Error(w, "bu modda politika panelden değiştirilemez", http.StatusConflict)
		return
	}
	var in struct {
		Kategoriler    map[string]string `json:"kategoriler"`
		YereldeMaskele *bool             `json:"yerelde_maskele"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		http.Error(w, "geçersiz istek", http.StatusBadRequest)
		return
	}
	old, updated, err := s.Live.Update(func(p *policy.Policy) error {
		for k, v := range in.Kategoriler {
			c, a := detect.Category(k), policy.Action(v)
			opts, ok := allowed[c]
			if !ok {
				return fmt.Errorf("bilinmeyen kategori %q", k)
			}
			if !slices.Contains(opts, a) {
				return fmt.Errorf("%s için %q seçilemez", k, v)
			}
			p.Kategoriler[c] = a
		}
		if in.YereldeMaskele != nil {
			p.YereldeMaskele = *in.YereldeMaskele
		}
		return nil
	}, func(_, next *policy.Policy) error {
		if s.ConfigPath == "" {
			return nil
		}
		if err := policy.SaveSettings(s.ConfigPath, next); err != nil {
			return fmt.Errorf("%s yazılamadı: %w", s.ConfigPath, err)
		}
		return nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	change := Describe(old, updated)
	if change != "" && s.Audit != nil {
		if err := s.Audit.Append(audit.Record{IstekID: "panel-" + randomID(), Hedef: "panel",
			Eylem: audit.PolicyChange, Gerekce: change}); err != nil {
			http.Error(w, "politika değişti ama denetim kaydına yazılamadı: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	out := s.policyView(updated)
	out["degisiklik"] = change
	writeJSON(w, out)
}

// Describe lists what changed between two policies, e.g.
// "kisisel: maskele → uyar; yerelde_maskele: false → true".
func Describe(old, updated *policy.Policy) string {
	var parts []string
	for _, c := range policy.Categories {
		if a, b := old.Action(c), updated.Action(c); a != b {
			parts = append(parts, fmt.Sprintf("%s: %s → %s", c, a, b))
		}
	}
	if old.YereldeMaskele != updated.YereldeMaskele {
		parts = append(parts, fmt.Sprintf("yerelde_maskele: %t → %t", old.YereldeMaskele, updated.YereldeMaskele))
	}
	return strings.Join(parts, "; ")
}

func randomID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Segment is a piece of text; Tur is set when the piece is a finding.
type Segment struct {
	Metin    string `json:"metin"`
	Tur      string `json:"tur,omitempty"`
	Kategori string `json:"kategori,omitempty"`
	Ayrinti  string `json:"ayrinti,omitempty"`
	Token    string `json:"token,omitempty"`
	No       int    `json:"no,omitempty"` // aynı bulguyu iki metinde eşleştirir
}

func (s *Server) try(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "JSON bekleniyor", http.StatusUnsupportedMediaType)
		return
	}
	var in struct {
		Metin string `json:"metin"`
		Rota  string `json:"rota"` // "openai" (varsayılan) veya "anthropic"
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxTry+1024)).Decode(&in); err != nil {
		http.Error(w, "geçersiz istek", http.StatusBadRequest)
		return
	}
	if len(in.Metin) > maxTry {
		http.Error(w, "metin çok uzun (en çok 64 KB)", http.StatusRequestEntityTooLarge)
		return
	}
	pol := s.pol()
	route := pol.OpenAIRoute()
	if in.Rota == "anthropic" {
		route = pol.AnthropicRoute()
	}
	start := time.Now()
	fs := detect.Scan(in.Metin)
	dec := pol.DecideRoute(fs, route)
	orig, masked := Segments(in.Metin, fs, dec)
	writeJSON(w, map[string]any{
		"sure_ms":    float64(time.Since(start).Microseconds()) / 1000,
		"engellendi": dec.Block, "gerekce": dec.Reason, "hedef": dec.TargetName,
		"hedef_turu": dec.Target.Tur, "uyarilar": nonNil(dec.Warnings),
		"orijinal": orig, "maskeli": masked,
	})
}

// Segments splits text into plain pieces and findings, twice: as written
// and as the model would see it after masking with dec.
func Segments(text string, fs []detect.Finding, dec policy.Decision) (orig, masked []Segment) {
	v := vault.New()
	sorted := slices.Clone(fs)
	slices.SortStableFunc(sorted, func(a, b detect.Finding) int { return a.Start - b.Start })
	last, no := 0, 0
	for _, f := range sorted {
		if f.Start < last || f.End > len(text) || f.End <= f.Start {
			continue
		}
		if f.Start > last {
			p := Segment{Metin: text[last:f.Start]}
			orig, masked = append(orig, p), append(masked, p)
		}
		no++
		seg := Segment{Metin: text[f.Start:f.End], Tur: string(f.Kind), Kategori: string(f.Category), Ayrinti: f.Detail, No: no}
		orig = append(orig, seg)
		if !dec.Block && f.Kind.Maskable() && dec.ShouldMask(f) {
			seg.Token = v.Token(f.Kind, f.Value)
			seg.Metin = seg.Token
		}
		masked = append(masked, seg)
		last = f.End
	}
	if last < len(text) {
		p := Segment{Metin: text[last:]}
		orig, masked = append(orig, p), append(masked, p)
	}
	if dec.Block {
		masked = nil
	}
	return nonNil(orig), masked
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	if s.AuditPath == "" {
		http.Error(w, "denetim kaydı kapalı", http.StatusNotFound)
		return
	}
	from, _ := s.period(r)
	rep, err := audit.BuildReport(s.AuditPath, audit.ReportOptions{From: from, Targets: s.targets(), Now: s.Now()})
	if err != nil {
		http.Error(w, "rapor üretilemedi: "+err.Error(), http.StatusInternalServerError)
		return
	}
	name := "kalkan-rapor-" + s.Now().Format("2006-01-02")
	switch r.URL.Query().Get("bicim") {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		rep.CSV(w)
	case "md":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.md"`)
		rep.Markdown(w)
	default:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.html"`)
		rep.HTML(w)
	}
}
