package panel

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/sso"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/sso/ssotest"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/kullanici"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/lisans"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
)

func testServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "denetim.jsonl")
	l, err := audit.Open(path, []byte("anahtar"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	text := "Sayın Ayşe Demir, TC 10000000146"
	fs := detect.Scan(text)
	all := func(detect.Finding) bool { return true }
	for _, r := range []audit.Record{
		{IstekID: "1", Oturum: "a", Hedef: "anthropic", Eylem: "iletildi", Bulgular: l.Findings(fs, all)},
		{IstekID: "2", Oturum: "a", Hedef: "bulut", Eylem: "iletildi", Bulgular: l.Findings(fs, nil)},
		{IstekID: "3", Oturum: "b", Hedef: "bulut", Eylem: "engellendi", Gerekce: "sır", Bulgular: l.Findings(fs, nil)},
	} {
		if err := l.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	return &Server{Policy: policy.Default(), AuditPath: path, AuditKey: []byte("anahtar"), Version: "test"}, path
}

func do(h http.Handler, method, target, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Host = "127.0.0.1:8787"
	r.RemoteAddr = "127.0.0.1:50000"
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestGuardRejectsRemoteAndRebinding(t *testing.T) {
	s, _ := testServer(t)
	h := s.Handler()

	r := httptest.NewRequest("GET", "/panel/api/ozet", nil)
	r.Host = "127.0.0.1:8787"
	r.RemoteAddr = "192.168.1.20:5000"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("uzak istemci: %d, 403 bekleniyordu", w.Code)
	}

	r = httptest.NewRequest("GET", "/panel/api/ozet", nil)
	r.Host = "kotu.example:8787" // DNS rebinding
	r.RemoteAddr = "127.0.0.1:5000"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("yabancı Host: %d, 403 bekleniyordu", w.Code)
	}

	for _, host := range []string{"localhost:8787", "[::1]:8787", "127.0.0.1"} {
		r = httptest.NewRequest("GET", "/panel/api/ozet", nil)
		r.Host = host
		r.RemoteAddr = "[::1]:5000"
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Errorf("Host %s: %d, 200 bekleniyordu", host, w.Code)
		}
	}
}

func TestTryNeedsPanelHeader(t *testing.T) {
	s, _ := testServer(t)
	h := s.Handler()
	body := `{"metin":"Sayın Ayşe Demir"}`
	if w := do(h, "POST", "/panel/api/dene", body, map[string]string{"Content-Type": "application/json"}); w.Code != http.StatusForbidden {
		t.Errorf("başlıksız POST: %d, 403 bekleniyordu", w.Code)
	}
	cross := map[string]string{"Content-Type": "application/json", "X-Kalkan-Panel": "1", "Sec-Fetch-Site": "cross-site"}
	if w := do(h, "POST", "/panel/api/dene", body, cross); w.Code != http.StatusForbidden {
		t.Errorf("siteler arası POST: %d, 403 bekleniyordu", w.Code)
	}
	plain := map[string]string{"Content-Type": "text/plain", "X-Kalkan-Panel": "1"}
	if w := do(h, "POST", "/panel/api/dene", body, plain); w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain POST: %d, 415 bekleniyordu", w.Code)
	}
}

func TestTryMasks(t *testing.T) {
	s, _ := testServer(t)
	w := do(s.Handler(), "POST", "/panel/api/dene", `{"metin":"Sayın Ayşe Demir, TC 10000000146 onaylandı."}`,
		map[string]string{"Content-Type": "application/json", "X-Kalkan-Panel": "1"})
	if w.Code != http.StatusOK {
		t.Fatalf("durum %d: %s", w.Code, w.Body)
	}
	var out struct {
		Engellendi bool
		Orijinal   []Segment
		Maskeli    []Segment
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var orig, masked strings.Builder
	for _, s := range out.Orijinal {
		orig.WriteString(s.Metin)
	}
	for _, s := range out.Maskeli {
		masked.WriteString(s.Metin)
	}
	if orig.String() != "Sayın Ayşe Demir, TC 10000000146 onaylandı." {
		t.Errorf("orijinal parçalar metni vermiyor: %q", orig.String())
	}
	if got := masked.String(); got != "Sayın [KISI_1], TC [TCKN_1] onaylandı." {
		t.Errorf("maskeli = %q", got)
	}
}

func TestSummaryCounts(t *testing.T) {
	s, _ := testServer(t)
	w := do(s.Handler(), "GET", "/panel/api/ozet?gun=1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("durum %d: %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "Ayşe") || strings.Contains(w.Body.String(), "10000000146") {
		t.Fatal("özet ham değer içeriyor")
	}
	var o struct {
		Kayit      int
		Maskelenen int
		BulutaAcik int `json:"buluta_acik"`
		Engellenen int
		Son        []recent
		Zincir     audit.ChainStatus
	}
	if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil {
		t.Fatal(err)
	}
	if o.Kayit != 3 || o.Maskelenen != 2 || o.BulutaAcik != 2 || o.Engellenen != 2 || !o.Zincir.Saglam {
		t.Errorf("özet = %+v", o)
	}
	if len(o.Son) != 3 || o.Son[0].Eylem != "engellendi" || o.Son[1].Acik != 2 || o.Son[2].Acik != 0 {
		t.Errorf("son istekler = %+v", o.Son)
	}
}

func TestSummaryWithoutLog(t *testing.T) {
	s := &Server{Policy: policy.Default(), AuditPath: filepath.Join(t.TempDir(), "yok.jsonl")}
	w := do(s.Handler(), "GET", "/panel/api/ozet", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"bos":true`) {
		t.Errorf("kayıt yokken: %d %s", w.Code, w.Body)
	}
	// Lisans verilmemişse özet Topluluk der.
	if !strings.Contains(w.Body.String(), `"lisans":{"paket":"topluluk","ad":"Topluluk"}`) {
		t.Errorf("lisanssız özet Topluluk demeli: %s", w.Body)
	}
}

func TestStaticAndReport(t *testing.T) {
	s, _ := testServer(t)
	s.Now = func() time.Time { return time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC) }
	h := s.Handler()
	w := do(h, "GET", "/panel/", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "KVKK Kalkanı") {
		t.Fatalf("index: %d", w.Code)
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Error("CSP başlığı yok")
	}
	for _, f := range []string{"app.js", "app.css"} {
		if w := do(h, "GET", "/panel/"+f, "", nil); w.Code != http.StatusOK {
			t.Errorf("%s: %d", f, w.Code)
		}
	}
	w = do(h, "GET", "/panel/api/rapor?bicim=csv", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Disposition"), "kalkan-rapor-2026-12-11.csv") {
		t.Errorf("rapor: %d %v", w.Code, w.Header())
	}
}

func TestUpdatePolicy(t *testing.T) {
	dir := t.TempDir()
	auditPath := filepath.Join(dir, "denetim.jsonl")
	l, err := audit.Open(auditPath, []byte("anahtar"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	cfg := filepath.Join(dir, "kalkan.yaml")
	live := policy.NewLive(policy.Default())
	s := &Server{Live: live, ConfigPath: cfg, Audit: l, AuditPath: auditPath}
	h := s.Handler()
	hdr := map[string]string{"Content-Type": "application/json", "X-Kalkan-Panel": "1"}

	if w := do(h, "PUT", "/panel/api/politika", `{"kategoriler":{"kisisel":"uyar"}}`, map[string]string{"Content-Type": "application/json"}); w.Code != http.StatusForbidden {
		t.Errorf("başlıksız PUT: %d", w.Code)
	}
	if w := do(h, "PUT", "/panel/api/politika", `{"kategoriler":{"ozel_nitelikli":"maskele"}}`, hdr); w.Code != http.StatusBadRequest {
		t.Errorf("özel nitelikli için maskele kabul edildi: %d", w.Code)
	}
	if w := do(h, "PUT", "/panel/api/politika", `{"kategoriler":{"yok":"izin"}}`, hdr); w.Code != http.StatusBadRequest {
		t.Errorf("bilinmeyen kategori kabul edildi: %d", w.Code)
	}
	if live.Get().Action(detect.Kisisel) != policy.Maskele {
		t.Fatal("reddedilen istek politikayı değiştirdi")
	}

	w := do(h, "PUT", "/panel/api/politika", `{"kategoriler":{"kisisel":"uyar","sir":"engelle"},"yerelde_maskele":true}`, hdr)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), "kisisel: maskele → uyar; yerelde_maskele: false → true") {
		t.Errorf("değişiklik açıklaması: %s", w.Body)
	}
	if p := live.Get(); p.Action(detect.Kisisel) != policy.Uyar || !p.YereldeMaskele {
		t.Error("politika yürürlüğe girmedi")
	}
	if p, err := policy.Load(cfg); err != nil || p.Action(detect.Kisisel) != policy.Uyar {
		t.Errorf("dosyaya yazılmadı: %v", err)
	}
	recs, _ := audit.Records(auditPath)
	if len(recs) != 1 || recs[0].Eylem != audit.PolicyChange || recs[0].Hedef != "panel" {
		t.Fatalf("denetim kaydı = %+v", recs)
	}
	if _, err := audit.Verify(auditPath, []byte("anahtar")); err != nil {
		t.Fatal(err)
	}
	rep, err := audit.BuildReport(auditPath, audit.ReportOptions{})
	if err != nil || rep.Kayit != 0 || len(rep.Politika) != 1 {
		t.Errorf("rapor politika değişikliğini istek saydı: kayıt=%d politika=%d", rep.Kayit, len(rep.Politika))
	}

	// Değişiklik yoksa kayıt eklenmez.
	do(h, "PUT", "/panel/api/politika", `{"kategoriler":{"kisisel":"uyar"}}`, hdr)
	if recs, _ := audit.Records(auditPath); len(recs) != 1 {
		t.Errorf("değişiklik yokken kayıt eklendi: %d", len(recs))
	}
}

func TestReadOnlyWithoutLive(t *testing.T) {
	s, _ := testServer(t)
	w := do(s.Handler(), "PUT", "/panel/api/politika", `{"kategoriler":{"kisisel":"izin"}}`,
		map[string]string{"Content-Type": "application/json", "X-Kalkan-Panel": "1"})
	if w.Code != http.StatusConflict {
		t.Errorf("Live yokken PUT: %d", w.Code)
	}
}

func TestSummaryTimelineAndAlerts(t *testing.T) {
	s, _ := testServer(t)
	w := do(s.Handler(), "GET", "/panel/api/ozet?saat=4", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("durum %d: %s", w.Code, w.Body)
	}
	var o struct {
		Kayit         int
		ToplamKayit   int            `json:"toplam_kayit"`
		Dilimler      []Slice        `json:"dilimler"`
		Uyarilar      []Alert        `json:"uyarilar"`
		UyariSayilari map[string]int `json:"uyari_sayilari"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil {
		t.Fatal(err)
	}
	if len(o.Dilimler) != sliceCount {
		t.Fatalf("dilim sayısı %d", len(o.Dilimler))
	}
	istek, engel := 0, 0
	for i, d := range o.Dilimler {
		istek += d.Istek
		engel += d.Engellenen
		if i > 0 && !d.Bas.After(o.Dilimler[i-1].Bas) {
			t.Fatal("dilimler sıralı değil")
		}
	}
	if istek != o.Kayit || engel != 1 || o.ToplamKayit != 3 {
		t.Errorf("dilim toplamı %d/%d, engel %d, toplam %d", istek, o.Kayit, engel, o.ToplamKayit)
	}
	if o.UyariSayilari["engel"] != 1 || o.UyariSayilari["acik"] != 1 || len(o.Uyarilar) != 2 {
		t.Errorf("uyarılar = %v %+v", o.UyariSayilari, o.Uyarilar)
	}
	if strings.Contains(w.Body.String(), "Ayşe") {
		t.Error("uyarılar ham değer içeriyor")
	}
}

func TestHourRangeExcludesOld(t *testing.T) {
	s, _ := testServer(t)
	s.Now = func() time.Time { return time.Now().Add(10 * time.Hour) }
	w := do(s.Handler(), "GET", "/panel/api/ozet?saat=4", "", nil)
	if !strings.Contains(w.Body.String(), `"toplam_kayit":3`) || strings.Contains(w.Body.String(), `"kayit":3`) {
		t.Errorf("4 saatlik aralık eski kayıtları saymamalı: %s", w.Body)
	}
}

func TestRemoteNeedsPassword(t *testing.T) {
	failDelay = 0
	s, _ := testServer(t)
	remote := func(h http.Handler, user, pass string, auth bool) int {
		r := httptest.NewRequest("GET", "/panel/api/ozet", nil)
		r.Host = "kalkan.sirket.local:8787"
		r.RemoteAddr = "172.17.0.1:40000"
		if auth {
			r.SetBasicAuth(user, pass)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := remote(s.Handler(), "", "", false); c != http.StatusForbidden {
		t.Errorf("parola tanımlı değilken uzak istemci %d almalı 403", c)
	}
	s.Password = "uzun bir panel parolasi"
	// TLS'siz uzak erişim reddedilir (KK-18).
	if c := remote(s.Handler(), "herhangi", "uzun bir panel parolasi", true); c != http.StatusForbidden {
		t.Errorf("TLS'siz: %d", c)
	}
	s.AllowPlainHTTP = true
	h := s.Handler()
	if c := remote(h, "", "", false); c != http.StatusUnauthorized {
		t.Errorf("parolasız: %d", c)
	}
	if c := remote(h, "x", "yanlis parola", true); c != http.StatusUnauthorized {
		t.Errorf("yanlış parola: %d", c)
	}
	if c := remote(h, "herhangi", "uzun bir panel parolasi", true); c != http.StatusOK {
		t.Errorf("doğru parola: %d", c)
	}
	// Parola, yazma isteklerindeki CSRF korumasını kaldırmaz.
	r := httptest.NewRequest("PUT", "/panel/api/politika", strings.NewReader(`{}`))
	r.Host, r.RemoteAddr = "kalkan.sirket.local:8787", "172.17.0.1:40000"
	r.SetBasicAuth("", "uzun bir panel parolasi")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("başlıksız yazma: %d", w.Code)
	}
}

// Hatalı denemeler yalnız o adresi bekletir; doğru parolayla gelen başka
// bir adres etkilenmez (KK-18).
func TestFailuresPerIP(t *testing.T) {
	failDelay = 0
	fails = &failures{m: map[string]*failState{}}
	s, _ := testServer(t)
	s.Password, s.AllowPlainHTTP = "uzun bir panel parolasi", true
	h := s.Handler()
	try := func(ip, pass string) int {
		r := httptest.NewRequest("GET", "/panel/api/ozet", nil)
		r.Host, r.RemoteAddr = "kalkan.sirket.local:8787", ip+":40000"
		r.SetBasicAuth("x", pass)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < failFree+1; i++ {
		try("10.0.0.9", "yanlis")
	}
	if c := try("10.0.0.9", "uzun bir panel parolasi"); c != http.StatusTooManyRequests {
		t.Errorf("saldırgan adres bekletilmedi: %d", c)
	}
	if c := try("10.0.0.5", "uzun bir panel parolasi"); c != http.StatusOK {
		t.Errorf("başka adres etkilendi: %d", c)
	}
	r := httptest.NewRequest("GET", "/panel/api/ozet", nil)
	r.Host, r.RemoteAddr = "kalkan.sirket.local:8787", "10.0.0.7:40000"
	r.Header.Set("X-Forwarded-Proto", "https")
	r.SetBasicAuth("x", "uzun bir panel parolasi")
	s.AllowPlainHTTP = false
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Errorf("HTTPS vekil arkasında: %d", w.Code)
	}
}

func usersServer(t *testing.T, paket lisans.Paket) (*Server, *policy.Live, string) {
	t.Helper()
	dir := t.TempDir()
	auditPath := filepath.Join(dir, "denetim.jsonl")
	l, err := audit.Open(auditPath, []byte("anahtar"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	users := &kullanici.Liste{}
	users.Ayarla("ayse", "yonetici-parola-1", kullanici.Yonetici)
	users.Ayarla("mehmet", "izleyici-parola-1", kullanici.Izleyici)
	upath := filepath.Join(dir, kullanici.DosyaAdi)
	if err := users.Yaz(upath); err != nil {
		t.Fatal(err)
	}
	var lic *lisans.Lisans
	if paket != lisans.Topluluk {
		lic, err = lisans.YalnizTest(lisans.Bilgi{No: "T-1", Musteri: "Test A.Ş.", Paket: paket, AgGecidi: 1, Verilis: "2026-01-01", Bitis: "2099-12-31"})
		if err != nil {
			t.Fatal(err)
		}
	}
	live := policy.NewLive(policy.Default())
	s := &Server{Live: live, Audit: l, AuditPath: auditPath, License: lic, Users: &kullanici.Depo{Yol: upath}}
	return s, live, auditPath
}

func basic(user, pw string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pw))
}

// Ekip lisansıyla bu bilgisayardan da kullanıcı adı ve parola istenir;
// izleyici politikayı göremez değil, değiştiremez; değişiklik kimin
// yaptığıyla denetime yazılır.
func TestUsersAndRoles(t *testing.T) {
	failDelay = 0
	s, live, auditPath := usersServer(t, lisans.Ekip)
	h := s.Handler()
	put := func(auth string) *httptest.ResponseRecorder {
		return do(h, "PUT", "/panel/api/politika", `{"kategoriler":{"kisisel":"uyar"}}`,
			map[string]string{"Content-Type": "application/json", "X-Kalkan-Panel": "1", "Authorization": auth})
	}

	if w := do(h, "GET", "/panel/api/ozet", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("yerelden girişsiz: %d", w.Code)
	}
	if w := do(h, "GET", "/panel/api/ozet", "", map[string]string{"Authorization": basic("ayse", "yanlis-parola-99")}); w.Code != http.StatusUnauthorized {
		t.Fatalf("yanlış parola: %d", w.Code)
	}
	fails.reset("127.0.0.1")

	w := do(h, "GET", "/panel/api/ben", "", map[string]string{"Authorization": basic("mehmet", "izleyici-parola-1")})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"rol":"izleyici"`) {
		t.Fatalf("ben: %d %s", w.Code, w.Body)
	}
	w = do(h, "GET", "/panel/api/politika", "", map[string]string{"Authorization": basic("mehmet", "izleyici-parola-1")})
	if !strings.Contains(w.Body.String(), `"duzenlenebilir":false`) {
		t.Errorf("izleyiciye düzenlenebilir göründü: %s", w.Body)
	}
	if w := put(basic("mehmet", "izleyici-parola-1")); w.Code != http.StatusForbidden {
		t.Fatalf("izleyici politikayı değiştirdi: %d", w.Code)
	}
	if live.Get().Action(detect.Kisisel) != policy.Maskele {
		t.Fatal("reddedilen istek politikayı değiştirdi")
	}
	if w := put(basic("ayse", "yonetici-parola-1")); w.Code != http.StatusOK {
		t.Fatalf("yönetici: %d %s", w.Code, w.Body)
	}
	recs, _ := audit.Records(auditPath)
	if len(recs) != 1 || !strings.Contains(recs[0].Gerekce, "değiştiren: ayse") {
		t.Fatalf("denetimde değiştiren yok: %+v", recs)
	}

	// Uzaktan TLS'siz giriş reddedilir (parola ağda açık gitmesin).
	r := httptest.NewRequest("GET", "/panel/api/ozet", nil)
	r.Host, r.RemoteAddr = "kalkan.sirket.local", "10.0.0.5:4000"
	r.Header.Set("Authorization", basic("ayse", "yonetici-parola-1"))
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != http.StatusForbidden {
		t.Fatalf("uzaktan TLS'siz: %d", rw.Code)
	}
	r.Header.Set("X-Forwarded-Proto", "https")
	rw = httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != http.StatusOK {
		t.Fatalf("uzaktan HTTPS ile: %d %s", rw.Code, rw.Body)
	}
}

// Lisans yoksa kullanıcı dosyası yok sayılır; panel eskisi gibi çalışır.
func TestUsersNeedLicense(t *testing.T) {
	s, _, _ := usersServer(t, lisans.Topluluk)
	h := s.Handler()
	if w := do(h, "GET", "/panel/api/ozet", "", nil); w.Code != http.StatusOK {
		t.Fatalf("lisanssız yerel erişim: %d", w.Code)
	}
	w := do(h, "GET", "/panel/api/ben", "", nil)
	if !strings.Contains(w.Body.String(), `"kullanicilar":false`) || !strings.Contains(w.Body.String(), `"rol":"yonetici"`) {
		t.Fatalf("ben: %s", w.Body)
	}
}

func TestArchiveEndpoints(t *testing.T) {
	s, live, _ := usersServer(t, lisans.Ekip)
	os.Remove(s.Users.Yol) // kullanıcısız: yerel erişim açık
	dir := filepath.Join(t.TempDir(), "arsiv")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "2026-11.html"), []byte("<h1>kasım</h1>"), 0o600)
	os.WriteFile(filepath.Join(dir, "gizli.txt"), []byte("x"), 0o600)
	p := live.Get().Clone()
	p.Rapor.Arsiv = dir
	live.Update(func(q *policy.Policy) error { *q = *p; return nil }, nil)
	h := s.Handler()

	w := do(h, "GET", "/panel/api/arsiv", "", nil)
	if !strings.Contains(w.Body.String(), `"etkin":true`) || !strings.Contains(w.Body.String(), "2026-11.html") || strings.Contains(w.Body.String(), "gizli") {
		t.Fatalf("liste: %s", w.Body)
	}
	if w := do(h, "GET", "/panel/api/arsiv/2026-11.html", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "kasım") {
		t.Fatalf("indirme: %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{"gizli.txt", "..%2Fkalkan.yaml", "2026-12.html"} {
		if w := do(h, "GET", "/panel/api/arsiv/"+bad, "", nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	s.License = nil
	if w := do(h, "GET", "/panel/api/arsiv", "", nil); !strings.Contains(w.Body.String(), `"etkin":false`) {
		t.Fatalf("lisanssız arşiv: %s", w.Body)
	}
}

func TestMultiGateway(t *testing.T) {
	// Uzak ağ geçidi: kendi denetim kaydı, bir kayıt.
	remote, _, _ := usersServer(t, lisans.Topluluk)
	remote.Audit.Append(audit.Record{IstekID: "u1", Hedef: "bulut", Eylem: "engellendi",
		Bulgular: []audit.Finding{{Tur: "TCKN", Kategori: "kisisel"}}})
	key := "uzak-anahtar-0123456789"
	rs := httptest.NewServer(remote.RemoteSummary([]string{key}))
	defer rs.Close()

	// Anahtarsız ve yanlış anahtarla özet verilmez; anahtar tanımsızsa hiç verilmez.
	for _, k := range []string{"", "yanlis-anahtar-0123456789"} {
		req, _ := http.NewRequest("GET", rs.URL+"/kalkan/api/ozet", nil)
		req.Header.Set("X-Kalkan-Anahtar", k)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anahtar %q: %v %v", k, err, resp.StatusCode)
		}
		resp.Body.Close()
	}
	if w := do(remote.RemoteSummary(nil), "GET", "/kalkan/api/ozet", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("anahtarsız sunucu: %d", w.Code)
	}

	s, live, _ := usersServer(t, lisans.Ekip)
	os.Remove(s.Users.Yol)
	lic, _ := lisans.YalnizTest(lisans.Bilgi{No: "T-2", Musteri: "Test", Paket: lisans.Ekip, AgGecidi: 2, Verilis: "2026-01-01", Bitis: "2099-12-31"})
	s.License = lic
	t.Setenv("TEST_UZAK_ANAHTAR", key)
	live.Update(func(p *policy.Policy) error {
		p.AgGecitleri = []policy.UzakGecit{
			{Ad: "ankara", URL: rs.URL, AnahtarEnv: "TEST_UZAK_ANAHTAR"},
			{Ad: "izmir", URL: "http://127.0.0.1:1", AnahtarEnv: "TEST_UZAK_ANAHTAR"},
		}
		return nil
	}, nil)
	w := do(s.Handler(), "GET", "/panel/api/gecitler?gun=0", "", nil)
	var got struct {
		Etkin    bool
		Gecitler []Gecit
	}
	json.Unmarshal(w.Body.Bytes(), &got)
	if !got.Etkin || len(got.Gecitler) != 3 {
		t.Fatalf("geçitler: %s", w.Body)
	}
	if g := got.Gecitler[1]; g.Ad != "ankara" || g.Durum != "tamam" || g.Kayit != 1 || g.Engellenen != 1 || g.Uyarilar["engel"] != 1 || !g.ZincirSaglam {
		t.Errorf("ankara: %+v", g)
	}
	// Lisans 2 ağ geçidi: bu + ankara. İzmir sorulmaz.
	if g := got.Gecitler[2]; g.Durum != "lisans" {
		t.Errorf("izmir: %+v", g)
	}

	s.License = nil
	if w := do(s.Handler(), "GET", "/panel/api/gecitler", "", nil); !strings.Contains(w.Body.String(), `"etkin":false`) {
		t.Fatalf("lisanssız: %s", w.Body)
	}
}

func TestVerbisExport(t *testing.T) {
	s, _, _ := usersServer(t, lisans.Ekip)
	os.Remove(s.Users.Yol)
	s.Audit.Append(audit.Record{IstekID: "v1", Hedef: "bulut", Eylem: "iletildi", Bulgular: []audit.Finding{{Tur: "TCKN", Kategori: "kisisel", Maskelendi: true}}})
	h := s.Handler()
	if w := do(h, "GET", "/panel/api/verbis", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("Ekip lisansıyla VERBİS: %d", w.Code)
	}
	lic, _ := lisans.YalnizTest(lisans.Bilgi{No: "K-1", Musteri: "Kurum A.Ş.", Paket: lisans.Kurumsal, AgGecidi: 1, Verilis: "2026-01-01", Bitis: "2099-12-31"})
	s.License = lic
	w := do(h, "GET", "/panel/api/verbis?gun=0", "", nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" || !bytes.HasPrefix(w.Body.Bytes(), []byte("PK")) {
		t.Fatalf("paket: %d %s", w.Code, w.Header())
	}
	if w := do(h, "GET", "/panel/api/ozet", "", nil); !strings.Contains(w.Body.String(), `"verbis":true`) {
		t.Fatal("özet verbis bayrağı yok")
	}
}

func TestSSOPanel(t *testing.T) {
	prov := ssotest.Yeni(t)
	s, _, _ := usersServer(t, lisans.Ekip)
	kur, _ := lisans.YalnizTest(lisans.Bilgi{No: "K-1", Musteri: "Kurum", Paket: lisans.Kurumsal, AgGecidi: 1, Verilis: "2026-01-01", Bitis: "2099-12-31"})
	s.License = kur
	s.SSO = &sso.Istemci{Ayar: sso.Ayar{Saglayici: prov.URL, IstemciID: prov.ClientID, DonusAdresi: "https://k.ornek/panel/sso/donus",
		Yoneticiler: []string{"ayse@ornek.com"}, Izleyiciler: []string{"alan:ornek.com"}}}
	h := s.Handler()

	// Oturumsuz: sayfa girişe, API 401 + işaret.
	if w := do(h, "GET", "/panel/", "", nil); w.Code != http.StatusFound || w.Header().Get("Location") != "/panel/sso/giris" {
		t.Fatalf("sayfa: %d %s", w.Code, w.Header())
	}
	if w := do(h, "GET", "/panel/api/ozet", "", nil); w.Code != http.StatusUnauthorized || w.Header().Get("X-Kalkan-SSO") != "giris" {
		t.Fatalf("api: %d", w.Code)
	}
	// Acil durum: kullanıcı dosyasındaki yönetici parolayla girebilir.
	if w := do(h, "GET", "/panel/api/ben", "", map[string]string{"Authorization": basic("ayse", "yonetici-parola-1")}); w.Code != 200 {
		t.Fatalf("parolayla giriş: %d", w.Code)
	}

	login := func(email string) *http.Cookie {
		prov.Claims = map[string]any{"email": email}
		w := do(h, "GET", "/panel/sso/giris", "", nil)
		var state *http.Cookie
		for _, ck := range w.Result().Cookies() {
			state = ck
		}
		q, _ := prov.Onayla(w.Header().Get("Location"))
		r := httptest.NewRequest("GET", "/panel/sso/donus?code="+q.Get("code")+"&state="+q.Get("state"), nil)
		r.RemoteAddr = "127.0.0.1:5000"
		r.Host = "127.0.0.1"
		r.AddCookie(state)
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, r)
		if rw.Code != http.StatusFound {
			t.Fatalf("dönüş: %d %s", rw.Code, rw.Body)
		}
		for _, ck := range rw.Result().Cookies() {
			if ck.Name == sso.OturumCerezi {
				return ck
			}
		}
		t.Fatal("oturum çerezi yok")
		return nil
	}
	withCookie := func(method, path string, ck *http.Cookie, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr, r.Host = "127.0.0.1:5000", "127.0.0.1"
		r.AddCookie(ck)
		if method != "GET" {
			r.Header.Set("X-Kalkan-Panel", "1")
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	izl := login("mehmet@ornek.com")
	if w := withCookie("GET", "/panel/api/ben", izl, ""); !strings.Contains(w.Body.String(), `"rol":"izleyici"`) || !strings.Contains(w.Body.String(), `"sso":true`) {
		t.Fatalf("izleyici: %s", w.Body)
	}
	if w := withCookie("PUT", "/panel/api/politika", izl, `{"kategoriler":{"kisisel":"izin"}}`); w.Code != http.StatusForbidden {
		t.Fatalf("izleyici politikayı değiştirdi: %d", w.Code)
	}
	yon := login("ayse@ornek.com")
	if w := withCookie("PUT", "/panel/api/politika", yon, `{"kategoriler":{"kisisel":"engelle"},"yerelde_maskele":false}`); w.Code != 200 {
		t.Fatalf("yönetici: %d %s", w.Code, w.Body)
	}
	recs, _ := audit.Records(s.AuditPath)
	if last := recs[len(recs)-1]; !strings.Contains(last.Gerekce, "ayse@ornek.com") {
		t.Errorf("denetimde değiştiren yok: %+v", last)
	}
	if w := withCookie("POST", "/panel/sso/cikis", yon, ""); w.Code != http.StatusNoContent {
		t.Fatalf("çıkış: %d", w.Code)
	}
	if w := withCookie("GET", "/panel/api/ben", yon, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("çıkıştan sonra: %d", w.Code)
	}

	// Lisans Kurumsal değilse SSO devreye girmez; kullanıcı girişi eskisi gibi.
	s.License, _ = lisans.YalnizTest(lisans.Bilgi{No: "E-1", Musteri: "Ekip", Paket: lisans.Ekip, AgGecidi: 1, Verilis: "2026-01-01", Bitis: "2099-12-31"})
	if w := do(h, "GET", "/panel/api/ozet", "", nil); w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("Ekip lisansıyla: %d %s", w.Code, w.Header())
	}
}
