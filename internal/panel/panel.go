// Package panel serves the local web panel at /panel/: a live summary of
// the audit log, recent requests, the active policy, a "try a text" box
// and report downloads. It only ever answers loopback clients that reach
// it by a loopback host name, and it never shows raw values from the
// log (the log only holds fingerprints).
package panel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/kullanici"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/lisans"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/sso"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/vault"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/verbis"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/zamanli"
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
	AuditKey   []byte         // zinciri doğrulamak için; boşsa Audit'in anahtarı
	Version    string
	Now        func() time.Time
	// Password, if set, also lets clients that are not on this computer in
	// (Docker, a server): they must send it with HTTP Basic auth. Without
	// it the panel only answers loopback clients.
	Password string
	// AllowPlainHTTP lets remote clients send the password without TLS
	// (KALKAN_PANEL_TLSSIZ=1). Only for a port published to 127.0.0.1,
	// as in compose.yaml, where the traffic never leaves the computer.
	AllowPlainHTTP bool
	// License is the Ekip/Kurumsal license; nil means Topluluk.
	License *lisans.Lisans
	// Users is the panel's users file (Ekip). It takes effect only with a
	// license that includes lisans.Kullanicilar and once it holds at least
	// one user; then every client, this computer included, signs in with
	// a user name and password, and only yonetici may change the policy.
	Users *kullanici.Depo
	// AccessKey: the gateway requires KALKAN_ERISIM_ANAHTARI (evidence
	// for the VERBİS package).
	AccessKey bool
	// SSO signs users in with the organisation's identity provider
	// (Kurumsal). With a license that includes lisans.SSO every client,
	// this computer included, signs in; users from the users file can
	// still sign in with a password (break-glass).
	SSO *sso.Istemci
}

func (s *Server) ssoOn() bool { return s.SSO != nil && s.License.Var(lisans.SSO, s.Now()) }

type ctxKey struct{}

// oturum is who is using the panel. Without users it is "yerel" with full
// rights, as before.
type oturum struct {
	Ad  string
	Rol kullanici.Rol
}

func kim(r *http.Request) oturum {
	if o, ok := r.Context().Value(ctxKey{}).(oturum); ok {
		return o
	}
	return oturum{Ad: "yerel", Rol: kullanici.Yonetici}
}

// usersOn reports whether user sign-in applies, and why it does not when a
// users file exists but the license does not cover it.
func (s *Server) usersOn() (bool, error) {
	if s.Users == nil || !s.License.Var(lisans.Kullanicilar, s.Now()) {
		return false, nil
	}
	return s.Users.Etkin()
}

func (s *Server) auditKey() []byte {
	if s.AuditKey == nil && s.Audit != nil {
		return s.Audit.Key()
	}
	return s.AuditKey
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
	mux.HandleFunc("GET /panel/api/ben", s.me)
	mux.HandleFunc("GET /panel/api/arsiv", s.archive)
	mux.HandleFunc("GET /panel/api/gecitler", s.gateways)
	mux.HandleFunc("GET /panel/api/verbis", s.verbisExport)
	mux.HandleFunc("GET /panel/api/arsiv/{ad}", s.archiveFile)
	return s.guard(mux)
}

// guard lets in loopback clients using a loopback host name (DNS
// rebinding), or, when a password is set, clients that send it. It also
// rejects cross-site writes (CSRF).
func (s *Server) guard(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		users, usersErr := s.usersOn()
		single := s.ssoOn()
		local := loopbackAddr(r.RemoteAddr) && loopbackHost(r.Host)
		if users || single {
			if usersErr != nil && !single {
				http.Error(w, "kullanıcı dosyası okunamadı: "+usersErr.Error(), http.StatusInternalServerError)
				return
			}
			if !local && r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" && !s.AllowPlainHTTP {
				http.Error(w, "panele uzaktan yalnız HTTPS ile girilir (kalkan baslat -tls-sertifika/-tls-anahtar ya da önünde HTTPS sunan bir vekil); port yalnız 127.0.0.1'e yayınlanıyorsa KALKAN_PANEL_TLSSIZ=1", http.StatusForbidden)
				return
			}
		}
		if single && strings.HasPrefix(r.URL.Path, "/panel/sso/") {
			s.ssoRoutes(w, r)
			return
		}
		if k, ok := s.ssoSession(r, single); ok {
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, oturum{Ad: k.Ad, Rol: kullanici.Rol(k.Rol)}))
		} else if single && (!users || r.Header.Get("Authorization") == "") {
			// Oturum yok: sayfa isteği sağlayıcıya, API isteği 401 (panel yönlendirir).
			if strings.HasPrefix(r.URL.Path, "/panel/api/") {
				w.Header().Set("X-Kalkan-SSO", "giris")
				http.Error(w, "oturum açılmamış", http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/panel/sso/giris", http.StatusFound)
			return
		} else if users {
			if usersErr != nil {
				http.Error(w, "kullanıcı dosyası okunamadı: "+usersErr.Error(), http.StatusInternalServerError)
				return
			}
			if wait := fails.blocked(clientIP(r.RemoteAddr), time.Now()); wait > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
				http.Error(w, "çok fazla hatalı deneme; biraz sonra tekrar deneyin", http.StatusTooManyRequests)
				return
			}
			u, ok := s.checkUser(r)
			if !ok {
				w.Header().Set("WWW-Authenticate", `Basic realm="KVKK Kalkani", charset="UTF-8"`)
				http.Error(w, "kullanıcı adı ve parola gerekli", http.StatusUnauthorized)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, oturum{Ad: u.Ad, Rol: u.Rol}))
		} else if !local {
			if s.Password == "" {
				http.Error(w, "panel yalnız bu bilgisayardan açılabilir; uzaktan erişim için KALKAN_PANEL_PAROLA tanımlayın", http.StatusForbidden)
				return
			}
			if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" && !s.AllowPlainHTTP {
				http.Error(w, "panele uzaktan yalnız HTTPS ile girilir (kalkan baslat -tls-sertifika/-tls-anahtar ya da önünde HTTPS sunan bir vekil); port yalnız 127.0.0.1'e yayınlanıyorsa KALKAN_PANEL_TLSSIZ=1", http.StatusForbidden)
				return
			}
			if wait := fails.blocked(clientIP(r.RemoteAddr), time.Now()); wait > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
				http.Error(w, "çok fazla hatalı deneme; biraz sonra tekrar deneyin", http.StatusTooManyRequests)
				return
			}
			if !s.checkPassword(r) {
				w.Header().Set("WWW-Authenticate", `Basic realm="KVKK Kalkani", charset="UTF-8"`)
				http.Error(w, "parola gerekli", http.StatusUnauthorized)
				return
			}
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

func (s *Server) ssoSession(r *http.Request, on bool) (sso.Kimlik, bool) {
	if !on {
		return sso.Kimlik{}, false
	}
	return s.SSO.Oturum(r)
}

// ssoRoutes serves /panel/sso/: giris (start), donus (redirect URI) and
// cikis (sign out, POST from the panel).
func (s *Server) ssoRoutes(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	switch {
	case r.URL.Path == "/panel/sso/giris" && r.Method == http.MethodGet:
		s.SSO.Baslat(w, r)
	case r.URL.Path == "/panel/sso/donus" && r.Method == http.MethodGet:
		k, geri, err := s.SSO.Donus(w, r)
		if err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprintf(w, `<!DOCTYPE html><meta charset="utf-8"><title>Giriş yapılamadı</title><body style="font:15px system-ui;max-width:560px;margin:60px auto"><h1 style="font-size:20px">Giriş yapılamadı</h1><p>%s</p><p><a href="/panel/sso/giris">Yeniden dene</a></p>`, html.EscapeString(err.Error()))
			return
		}
		_ = k
		http.Redirect(w, r, geri, http.StatusFound)
	case r.URL.Path == "/panel/sso/cikis" && r.Method == http.MethodPost:
		site := r.Header.Get("Sec-Fetch-Site")
		if r.Header.Get("X-Kalkan-Panel") != "1" || site != "" && site != "same-origin" {
			http.Error(w, "geçersiz istek kaynağı", http.StatusForbidden)
			return
		}
		s.SSO.Cikis(w, r)
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

// failures counts wrong passwords per client address. After failFree
// wrong guesses an address waits 2, 4, 8 … seconds (at most failMax)
// before it may try again; other addresses are not affected, so an
// attacker cannot lock the real user out.
type failures struct {
	mu sync.Mutex
	m  map[string]*failState
}

type failState struct {
	n     int
	until time.Time
}

const failFree = 5

var (
	fails     = &failures{m: map[string]*failState{}}
	failDelay = time.Second
	failMax   = 5 * time.Minute
)

func (f *failures) blocked(ip string, now time.Time) time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	if st := f.m[ip]; st != nil && now.Before(st.until) {
		return st.until.Sub(now)
	}
	return 0
}

func (f *failures) fail(ip string, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.m) > 10000 { // bellek sınırı: eskileri unut
		for k, st := range f.m {
			if now.After(st.until) {
				delete(f.m, k)
			}
		}
	}
	st := f.m[ip]
	if st == nil {
		st = &failState{}
		f.m[ip] = st
	}
	st.n++
	if st.n > failFree {
		d := min(time.Second<<min(st.n-failFree, 20), failMax)
		st.until = now.Add(d)
	}
}

func (f *failures) reset(ip string) {
	f.mu.Lock()
	delete(f.m, ip)
	f.mu.Unlock()
}

func clientIP(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

func (s *Server) checkPassword(r *http.Request) bool {
	_, pw, ok := r.BasicAuth()
	want := sha256.Sum256([]byte(s.Password))
	got := sha256.Sum256([]byte(pw))
	ip := clientIP(r.RemoteAddr)
	if ok && subtle.ConstantTimeCompare(want[:], got[:]) == 1 {
		fails.reset(ip)
		return true
	}
	if ok { // tarayıcının ilk (parolasız) isteği sayılmaz
		fails.fail(ip, time.Now())
		time.Sleep(failDelay) // yalnız bu isteği yavaşlatır, başkalarını değil
	}
	return false
}

func (s *Server) checkUser(r *http.Request) (kullanici.Kullanici, bool) {
	ad, pw, ok := r.BasicAuth()
	ip := clientIP(r.RemoteAddr)
	if !ok {
		return kullanici.Kullanici{}, false // tarayıcının ilk (parolasız) isteği sayılmaz
	}
	if u, ok := s.Users.Dogrula(ad, pw); ok {
		fails.reset(ip)
		return u, true
	}
	fails.fail(ip, time.Now())
	time.Sleep(failDelay)
	return kullanici.Kullanici{}, false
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
	q := r.URL.Query()
	if h, _ := strconv.Atoi(q.Get("saat")); h > 0 {
		return s.Now().Add(-time.Duration(min(h, 24*3660)) * time.Hour), 0
	}
	days, _ = strconv.Atoi(q.Get("gun"))
	if days <= 0 {
		return time.Time{}, 0
	}
	days = min(days, 3660)
	y, m, d := s.Now().Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, s.Now().Location())
	return start.AddDate(0, 0, -(days - 1)), days
}

// Slice is one bar of the overview charts.
type Slice struct {
	Bas        time.Time `json:"bas"`
	Istek      int       `json:"istek"`
	Engellenen int       `json:"engellenen"`
	Maskelenen int       `json:"maskelenen"`
	Acik       int       `json:"acik"`
}

// Alert is a request that needs a look: something went to the cloud
// unmasked, was blocked, or carried a prompt injection warning.
type Alert struct {
	Zaman    time.Time `json:"zaman"`
	Tur      string    `json:"tur"` // acik | engel | enjeksiyon
	Hedef    string    `json:"hedef"`
	Aciklama string    `json:"aciklama"`
}

const sliceCount = 24

func timeline(recs []recent, from, now time.Time) []Slice {
	if from.IsZero() {
		from = now.Add(-24 * time.Hour)
		for _, r := range recs {
			if r.Zaman.Before(from) {
				from = r.Zaman
			}
		}
	}
	span := now.Sub(from)
	if span <= 0 {
		span = time.Hour
	}
	step := span / sliceCount
	out := make([]Slice, sliceCount)
	for i := range out {
		out[i].Bas = from.Add(time.Duration(i) * step)
	}
	for _, r := range recs {
		i := int(r.Zaman.Sub(from) / step)
		if i < 0 {
			continue
		}
		i = min(i, sliceCount-1)
		out[i].Istek++
		if r.Eylem == "engellendi" {
			out[i].Engellenen++
		}
		out[i].Acik += r.Acik
		for _, b := range r.Bulgular {
			out[i].Maskelenen += b.Maskelenen
		}
	}
	return out
}

func alertsOf(r recent) []Alert {
	var out []Alert
	if r.Eylem == "engellendi" {
		out = append(out, Alert{r.Zaman, "engel", r.Hedef, r.Gerekce})
	}
	if r.Acik > 0 {
		out = append(out, Alert{r.Zaman, "acik", r.Hedef, strconv.Itoa(r.Acik) + " kişisel veri maskelenmeden gitti"})
	}
	for _, w := range r.Uyarilar {
		if strings.HasPrefix(w, "ENJEKSIYON") {
			out = append(out, Alert{r.Zaman, "enjeksiyon", r.Hedef, strings.TrimPrefix(strings.TrimPrefix(w, "ENJEKSIYON"), ":")})
			break
		}
	}
	return out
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
	out := map[string]any{"surum": s.Version, "denetim": s.AuditPath != "", "lisans": s.License.Ozetle(s.Now()),
		"verbis": s.License.Var(lisans.Verbis, s.Now())}
	if s.AuditPath == "" {
		writeJSON(w, out)
		return
	}
	from, days := s.period(r)
	opts := audit.ReportOptions{From: from, Targets: s.targets(), Now: s.Now(), Key: s.auditKey()}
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
	var last, inRange []recent
	var alerts []Alert
	counts := map[string]int{"acik": 0, "engel": 0, "enjeksiyon": 0}
	total := 0
	for i := len(recs) - 1; i >= 0; i-- {
		rec := recs[i]
		if rec.Eylem == audit.Recovery {
			continue
		}
		if rec.Eylem == audit.PolicyChange {
			if (from.IsZero() || !rec.Zaman.Before(from)) && len(last) < 30 {
				last = append(last, toRecent(rec, opts))
			}
			continue
		}
		total++
		if !from.IsZero() && rec.Zaman.Before(from) {
			continue
		}
		r := toRecent(rec, opts)
		inRange = append(inRange, r)
		if len(last) < 30 {
			last = append(last, r)
		}
		for _, a := range alertsOf(r) {
			counts[a.Tur]++
			if len(alerts) < 50 {
				alerts = append(alerts, a)
			}
		}
	}
	out["toplam_kayit"] = total
	out["dilimler"] = timeline(inRange, from, s.Now())
	out["uyari_sayilari"] = counts
	out["uyarilar"] = nonNil(alerts)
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

func (s *Server) policy(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.policyView(s.pol(), kim(r)))
}

// verbisExport downloads the VERBİS export package (Kurumsal).
func (s *Server) verbisExport(w http.ResponseWriter, r *http.Request) {
	now := s.Now()
	if !s.License.Var(lisans.Verbis, now) {
		http.Error(w, "VERBİS dışa aktarım paketi Kurumsal lisans gerektirir", http.StatusForbidden)
		return
	}
	if s.AuditPath == "" {
		http.Error(w, "denetim kaydı kapalı", http.StatusNotFound)
		return
	}
	p := s.pol()
	from, _ := s.period(r)
	tls := r.TLS != nil
	users, _ := s.usersOn()
	g := verbis.Girdi{AuditPath: s.AuditPath, AuditKey: s.auditKey(), Policy: p, Bas: from, Now: now, Surum: s.Version,
		Musteri: s.License.Musteri, KullanicilarAcik: users, ErisimAnahtari: s.AccessKey, TLS: &tls,
		OzelKurallarAcik: p.CustomRulesActive()}
	pk, err := verbis.Olustur(g)
	if err != nil {
		http.Error(w, "paket üretilemedi: "+err.Error(), http.StatusInternalServerError)
		return
	}
	var b bytes.Buffer
	if err := pk.Yaz(&b); err != nil {
		http.Error(w, "paket üretilemedi: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="kalkan-verbis-`+now.Format("2006-01-02")+`.zip"`)
	w.Write(b.Bytes())
}

// archiveDir is the report archive, or "" when it is off or unlicensed.
func (s *Server) archiveDir() string {
	if !s.License.Var(lisans.Arsiv, s.Now()) {
		return ""
	}
	return s.pol().Rapor.Arsiv
}

// archive lists the archived reports (Ekip).
func (s *Server) archive(w http.ResponseWriter, _ *http.Request) {
	dir := s.archiveDir()
	if dir == "" {
		writeJSON(w, map[string]any{"etkin": false})
		return
	}
	files, err := zamanli.Liste(dir)
	if err != nil {
		http.Error(w, "arşiv okunamadı: "+err.Error(), http.StatusInternalServerError)
		return
	}
	r := s.pol().Rapor
	ay := r.ArsivAy
	if ay == 0 {
		ay = 12
	}
	writeJSON(w, map[string]any{"etkin": true, "siklik": cmpOr(r.Siklik, "aylik"), "ay": ay, "dosyalar": files})
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// archiveFile serves one archived report. Only names that the archive
// listing returns are served, so the path cannot leave the folder.
func (s *Server) archiveFile(w http.ResponseWriter, r *http.Request) {
	dir := s.archiveDir()
	if dir == "" {
		http.NotFound(w, r)
		return
	}
	name := r.PathValue("ad")
	files, err := zamanli.Liste(dir)
	if err != nil || !slices.ContainsFunc(files, func(f zamanli.Dosya) bool { return f.Ad == name }) {
		http.NotFound(w, r)
		return
	}
	types := map[string]string{".html": "text/html; charset=utf-8", ".csv": "text/csv; charset=utf-8", ".md": "text/markdown; charset=utf-8"}
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", types[filepath.Ext(name)])
	w.Header().Set("Content-Disposition", `attachment; filename="kalkan-rapor-`+name+`"`)
	w.Write(data)
}

// me tells the panel who is signed in.
func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	o := kim(r)
	on, _ := s.usersOn()
	single := s.ssoOn()
	writeJSON(w, map[string]any{"ad": o.Ad, "rol": o.Rol, "kullanicilar": on || single, "sso": single})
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

func (s *Server) policyView(p *policy.Policy, o oturum) map[string]any {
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
	// Kuruma özel kurallar yalnız ad, kategori ve biçimiyle görünür;
	// desen ve sözlük içeriği panelde gösterilmez (sözlük gizli ad içerebilir).
	type ozel struct {
		Ad       string `json:"ad"`
		Kategori string `json:"kategori"`
		Bicim    string `json:"bicim"`
	}
	var oz []ozel
	for _, k := range p.OzelKurallar {
		var b []string
		if k.Desen != "" {
			b = append(b, "desen")
		}
		if len(k.Sozluk) > 0 || k.SozlukDosyasi != "" {
			b = append(b, "sözlük")
		}
		oz = append(oz, ozel{k.Ad, string(k.Kategori), strings.Join(b, " + ")})
	}
	return map[string]any{
		"ozel_kurallar": nonNil(oz), "ozel_etkin": p.CustomRulesActive(),
		"duzenlenebilir": s.Live != nil && o.Rol == kullanici.Yonetici, "dosya": s.ConfigPath, "izinli": izinli,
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
	who := kim(r)
	if who.Rol != kullanici.Yonetici {
		http.Error(w, "politikayı yalnız yonetici rolündeki kullanıcılar değiştirebilir", http.StatusForbidden)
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
			Eylem: audit.PolicyChange, Gerekce: change + " (değiştiren: " + who.Ad + ")"}); err != nil {
			http.Error(w, "politika değişti ama denetim kaydına yazılamadı: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	out := s.policyView(updated, who)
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
	fs := s.pol().Scan(in.Metin)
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
	rep, err := audit.BuildReport(s.AuditPath, audit.ReportOptions{From: from, Targets: s.targets(), Now: s.Now(), Key: s.auditKey()})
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
