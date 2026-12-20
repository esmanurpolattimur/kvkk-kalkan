package main

// cmd/kalkan için uçtan uca testler (KK-22): komutlar süreç içinde, gerçek
// dosyalar ve sahte bir model sunucusuyla çalıştırılır.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testTCKN = "10000000146"

// testEnv runs the test in an empty folder with no key or password from the
// developer's environment leaking in.
func testEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	for _, k := range []string{"KALKAN_PAROLA", "KALKAN_PANEL_PAROLA", "KALKAN_ERISIM_ANAHTARI",
		"KALKAN_DENETIM_ANAHTARI", "KALKAN_KASA_ANAHTARI", "KALKAN_LISANS", "KALKAN_PANEL_TLSSIZ",
		"KALKAN_KULLANICILAR", "KALKAN_YENI_PAROLA"} {
		t.Setenv(k, "")
	}
	return dir
}

// capture returns what fn writes to stdout.
func capture(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	runErr := fn()
	os.Stdout = old
	w.Close()
	return <-done, runErr
}

// fakeModel answers OpenAI chat requests with "Aldım: <last message>" and
// remembers what it was sent.
type fakeModel struct {
	mu       sync.Mutex
	received []string
}

func (f *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Messages []struct{ Content string } `json:"messages"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	last := ""
	if n := len(body.Messages); n > 0 {
		last = body.Messages[n-1].Content
	}
	f.mu.Lock()
	f.received = append(f.received, last)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
		"index": 0, "message": map[string]any{"role": "assistant", "content": "Aldım: " + last}}}})
}

func writePolicy(t *testing.T, dir, upstream string, extra string) string {
	t.Helper()
	path := filepath.Join(dir, "kalkan.yaml")
	y := "hedefler:\n" +
		"  bulut: {url: " + upstream + ", tur: bulut}\n" +
		"  yerel: {url: " + upstream + ", tur: yerel}\n" +
		"varsayilan_hedef: bulut\nyerel_hedef: yerel\n" +
		"denetim:\n  dosya: denetim.jsonl\n" + extra
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// startGateway runs "kalkan baslat" on a free port and stops it when the
// test ends. It returns the address and a function that stops it early.
func startGateway(t *testing.T, args ...string) (string, func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	addrCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- serve(ctx, append([]string{"-adres", "127.0.0.1:0"}, args...), func(a net.Addr) { addrCh <- a.String() })
	}()
	var addr string
	select {
	case addr = <-addrCh:
	case err := <-errCh:
		cancel()
		t.Fatalf("ağ geçidi başlamadı: %v", err)
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("ağ geçidi 10 sn içinde başlamadı")
	}
	var once sync.Once
	var stopErr error
	stop := func() error {
		once.Do(func() {
			cancel()
			select {
			case stopErr = <-errCh:
			case <-time.After(10 * time.Second):
				stopErr = errors.New("ağ geçidi 10 sn içinde kapanmadı")
			}
		})
		return stopErr
	}
	t.Cleanup(func() { stop() })
	return addr, stop
}

func chat(t *testing.T, addr, content string, header http.Header) (int, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"model": "m", "messages": []any{map[string]any{"role": "user", "content": content}}})
	req, _ := http.NewRequest("POST", "http://"+addr+"/v1/chat/completions", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// Ağ geçidi uçtan uca: maskeler, cevabı geri çevirir, denetim kaydı yazar;
// kayıt doğrulanır, aranır ve rapora dönüşür; sağlık komutu çalışır.
func TestGatewayEndToEnd(t *testing.T) {
	dir := testEnv(t)
	model := &fakeModel{}
	up := httptest.NewServer(model)
	defer up.Close()
	cfg := writePolicy(t, dir, up.URL, "")

	addr, stop := startGateway(t, "-yapilandirma", cfg, "-panel=false")

	out, err := capture(t, func() error { return runHealth([]string{"-adres", addr}) })
	if err != nil || strings.TrimSpace(out) != "tamam" {
		t.Fatalf("saglik: %q, %v", out, err)
	}

	code, reply := chat(t, addr, "Müşteri Ayşe Demir, TC "+testTCKN+" iade istiyor.", nil)
	if code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", code, reply)
	}
	if !strings.Contains(reply, testTCKN) {
		t.Fatalf("cevapta gerçek değer geri konmadı: %s", reply)
	}
	model.mu.Lock()
	sent := strings.Join(model.received, "\n")
	model.mu.Unlock()
	if strings.Contains(sent, testTCKN) || !strings.Contains(sent, "[TCKN_1]") {
		t.Fatalf("modele giden metin maskelenmemiş: %s", sent)
	}
	if err := stop(); err != nil {
		t.Fatalf("kapanış: %v", err)
	}

	out, err = capture(t, func() error { return runAudit([]string{"dogrula", "-yapilandirma", cfg}) })
	if err != nil || !strings.Contains(out, "zincir sağlam") {
		t.Fatalf("denetim dogrula: %q, %v", out, err)
	}
	out, err = capture(t, func() error { return runAudit([]string{"ara", testTCKN, "-yapilandirma", cfg}) })
	if err != nil || !strings.Contains(out, "hedef=bulut") {
		t.Fatalf("denetim ara: %q, %v", out, err)
	}
	out, err = capture(t, func() error { return runAudit([]string{"ara", "99999999999", "-yapilandirma", cfg}) })
	if err != nil || !strings.Contains(out, "görülmedi") {
		t.Fatalf("denetim ara (yok): %q, %v", out, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "denetim.jsonl"))
	if strings.Contains(string(raw), testTCKN) {
		t.Fatal("denetim kaydında açık TCKN var")
	}
	for _, format := range []string{"md", "csv", "html"} {
		outFile := filepath.Join(dir, "rapor."+format)
		if _, err := capture(t, func() error {
			return runAudit([]string{"rapor", "-bicim", format, "-cikti", outFile, "-yapilandirma", cfg, "-bas", "2000-01-01", "-son", "2999-12-31"})
		}); err != nil {
			t.Fatalf("rapor %s: %v", format, err)
		}
		if b, _ := os.ReadFile(outFile); len(b) == 0 || strings.Contains(string(b), testTCKN) {
			t.Fatalf("rapor %s boş ya da açık değer içeriyor", format)
		}
	}
	if err := runAudit([]string{"rapor", "-bicim", "pdf", "-yapilandirma", cfg}); err == nil {
		t.Fatal("bilinmeyen biçim kabul edildi")
	}
	if err := runAudit([]string{"rapor", "-bas", "dün", "-yapilandirma", cfg}); err == nil {
		t.Fatal("hatalı tarih kabul edildi")
	}

	// Kayıt değiştirilirse doğrulama başarısız olur.
	tampered := strings.Replace(string(raw), `"bulut"`, `"yerel"`, 1)
	os.WriteFile(filepath.Join(dir, "denetim.jsonl"), []byte(tampered), 0o600)
	if _, err := capture(t, func() error { return runAudit([]string{"dogrula", "-yapilandirma", cfg}) }); err == nil {
		t.Fatal("değiştirilmiş kayıt doğrulandı")
	}
}

// Erişim anahtarı tanımlıysa anahtarsız istek reddedilir, anahtarlı geçer.
func TestGatewayAccessKey(t *testing.T) {
	dir := testEnv(t)
	up := httptest.NewServer(&fakeModel{})
	defer up.Close()
	cfg := writePolicy(t, dir, up.URL, "")
	key := "test-erisim-anahtari-0123456789"
	t.Setenv("KALKAN_ERISIM_ANAHTARI", key)
	addr, _ := startGateway(t, "-yapilandirma", cfg, "-panel=false")

	if code, _ := chat(t, addr, "merhaba", nil); code != http.StatusUnauthorized {
		t.Fatalf("anahtarsız istek: HTTP %d, 401 bekleniyordu", code)
	}
	if code, body := chat(t, addr, "merhaba", http.Header{"X-Kalkan-Anahtar": {key}}); code != http.StatusOK {
		t.Fatalf("anahtarlı istek: HTTP %d: %s", code, body)
	}
	// Sağlık ucu anahtar istemez (Docker HEALTHCHECK).
	if _, err := capture(t, func() error { return runHealth([]string{"-adres", addr}) }); err != nil {
		t.Fatalf("saglik anahtar istememeli: %v", err)
	}
}

// Panel açıkken kök adres panele yönlenir ve API çalışmaya devam eder.
func TestGatewayWithPanel(t *testing.T) {
	dir := testEnv(t)
	up := httptest.NewServer(&fakeModel{})
	defer up.Close()
	cfg := writePolicy(t, dir, up.URL, "")
	addr, _ := startGateway(t, "-yapilandirma", cfg)

	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/panel/" {
		t.Fatalf("kök: HTTP %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if code, body := chat(t, addr, "merhaba", nil); code != http.StatusOK {
		t.Fatalf("panel açıkken API: HTTP %d: %s", code, body)
	}
}

// Şifreli kasa kapanışta diske yazılır; kasa komutları onu okur, siler, imha eder.
func TestGatewayVaultPersistsOnShutdown(t *testing.T) {
	dir := testEnv(t)
	up := httptest.NewServer(&fakeModel{})
	defer up.Close()
	cfg := writePolicy(t, dir, up.URL, "kasa:\n  dosya: kasa.bin\n  kayit_saniye: 3600\n")
	addr, stop := startGateway(t, "-yapilandirma", cfg, "-panel=false")
	if code, body := chat(t, addr, "TC "+testTCKN, http.Header{"X-Kalkan-Oturum": {"oturum-1"}}); code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", code, body)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "kasa.bin"))
	if err != nil {
		t.Fatalf("kapanışta kasa yazılmadı: %v", err)
	}
	if strings.Contains(string(raw), testTCKN) {
		t.Fatal("kasa dosyası şifresiz")
	}

	out, err := capture(t, func() error { return runVault([]string{"durum", "-yapilandirma", cfg}) })
	if err != nil || !strings.Contains(out, "Oturum: 1") {
		t.Fatalf("kasa durum: %q, %v", out, err)
	}
	if out := sessionID(t, out); out == "" {
		t.Fatal("kasa durum oturum listelemedi")
	} else if _, err := capture(t, func() error { return runVault([]string{"sil", out, "-yapilandirma", cfg}) }); err != nil {
		t.Fatalf("kasa sil: %v", err)
	}
	if err := runVault([]string{"sil", "olmayan", "-yapilandirma", cfg}); err == nil {
		t.Fatal("olmayan oturum silindi")
	}
	if err := runVault([]string{"imha", "-yapilandirma", cfg}); err == nil {
		t.Fatal("imha onaysız çalıştı")
	}
	if _, err := capture(t, func() error { return runVault([]string{"imha", "-evet", "-yapilandirma", cfg}) }); err != nil {
		t.Fatalf("kasa imha: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "kasa.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("imhadan sonra kasa dosyası duruyor")
	}
}

// sessionID picks the first session id from "kalkan kasa durum" output.
func sessionID(t *testing.T, out string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "  ") {
			if f := strings.Fields(line); len(f) > 0 {
				return f[0]
			}
		}
	}
	return ""
}

func TestVaultCommandErrors(t *testing.T) {
	testEnv(t)
	if err := runVault(nil); err == nil {
		t.Fatal("alt komutsuz kasa kabul edildi")
	}
	if err := runVault([]string{"durum"}); err == nil || !strings.Contains(err.Error(), "kasa kapalı") {
		t.Fatalf("kasa kapalıyken: %v", err)
	}
}

// Ağa açık adreste erişim anahtarı yoksa ağ geçidi başlamaz.
func TestServeRefusesOpenAddressWithoutKey(t *testing.T) {
	testEnv(t)
	err := serve(context.Background(), []string{"-adres", "0.0.0.0:0"}, nil)
	if err == nil || !strings.Contains(err.Error(), "erişim anahtarı yok") {
		t.Fatalf("hata bekleniyordu, alınan: %v", err)
	}
	if err := serve(context.Background(), []string{"-tls-sertifika", "a.pem"}, nil); err == nil {
		t.Fatal("-tls-anahtar olmadan başladı")
	}
	t.Setenv("KALKAN_ERISIM_ANAHTARI", "kisa")
	if err := serve(context.Background(), []string{"-adres", "127.0.0.1:0"}, nil); err == nil {
		t.Fatal("16 karakterden kısa erişim anahtarı kabul edildi")
	}
}

// Kasa açıkken başlangıç hatası dönüşü kilitlememeli.
func TestServeEarlyErrorDoesNotHang(t *testing.T) {
	dir := testEnv(t)
	cfg := writePolicy(t, dir, "http://127.0.0.1:1", "kasa:\n  dosya: kasa.bin\n")
	t.Setenv("KALKAN_PANEL_PAROLA", "kisa")
	done := make(chan error, 1)
	go func() {
		done <- serve(context.Background(), []string{"-yapilandirma", cfg, "-adres", "127.0.0.1:0"}, nil)
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "KALKAN_PANEL_PAROLA") {
			t.Fatalf("beklenmeyen sonuç: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("hatalı başlangıçta serve geri dönmedi")
	}
}

func TestHealthCommand(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer bad.Close()
	if err := runHealth([]string{"-adres", strings.TrimPrefix(bad.URL, "http://")}); err == nil {
		t.Fatal("503 sağlıklı sayıldı")
	}
	odd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "?") }))
	defer odd.Close()
	if err := runHealth([]string{"-adres", strings.TrimPrefix(odd.URL, "http://")}); err == nil {
		t.Fatal("beklenmeyen gövde sağlıklı sayıldı")
	}
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "tamam\n") }))
	defer tlsSrv.Close()
	if _, err := capture(t, func() error {
		return runHealth([]string{"-https", "-adres", strings.TrimPrefix(tlsSrv.URL, "https://")})
	}); err != nil {
		t.Fatalf("HTTPS sağlık: %v", err)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := ln.Addr().String()
	ln.Close()
	if err := runHealth([]string{"-adres", closed, "-zaman-asimi", "2s"}); err == nil {
		t.Fatal("kapalı port sağlıklı sayıldı")
	}
}

func TestScanCommand(t *testing.T) {
	dir := testEnv(t)
	in := filepath.Join(dir, "girdi.txt")
	os.WriteFile(in, []byte("\xef\xbb\xbfAyşe Demir, TC "+testTCKN+", IBAN TR330006100519786457841326"), 0o600)

	out, err := capture(t, func() error { return runScan([]string{in}) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, testTCKN) {
		t.Fatalf("tara çıktısı değeri açık gösteriyor:\n%s", out)
	}
	for _, want := range []string{"TCKN", "[TCKN_1]", "Karar: hedef"} {
		if !strings.Contains(out, want) {
			t.Fatalf("tara çıktısında %q yok:\n%s", want, out)
		}
	}

	out, err = capture(t, func() error { return runScan([]string{"-json", in}) })
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Engellendi bool   `json:"engellendi"`
		Maskeli    string `json:"maskeli_metin"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("JSON çıktı: %v\n%s", err, out)
	}
	if res.Engellendi || strings.Contains(res.Maskeli, testTCKN) || !strings.Contains(res.Maskeli, "[TCKN_1]") {
		t.Fatalf("JSON maskeleme: %+v", res)
	}

	// Sır içeren metin engellenir; modele gidecek metin gösterilmez.
	secret := filepath.Join(dir, "sir.txt")
	os.WriteFile(secret, []byte("anahtar: sk-proj-"+strings.Repeat("a1B2c3D4", 6)), 0o600)
	out, err = capture(t, func() error { return runScan([]string{secret}) })
	if err != nil || !strings.Contains(out, "ENGELLE") || strings.Contains(out, "Modele gidecek") {
		t.Fatalf("sır engellenmedi: %v\n%s", err, out)
	}
	out, err = capture(t, func() error { return runScan([]string{"-json", secret}) })
	if err != nil || strings.Contains(out, "maskeli_metin") {
		t.Fatalf("engellenen metin JSON'da gösterildi: %v\n%s", err, out)
	}

	if err := runScan([]string{filepath.Join(dir, "yok.txt")}); err == nil {
		t.Fatal("olmayan dosya taranabildi")
	}
}

func TestBenchCommand(t *testing.T) {
	root, _ := filepath.Abs("../..")
	pii := filepath.Join(root, "bench", "veri", "tr-ner-elle-v1.tsv")
	out, err := capture(t, func() error { return runBench([]string{"-hatalar", "2", pii}) })
	if err != nil || !strings.Contains(out, "|") {
		t.Fatalf("olc: %v\n%s", err, out)
	}
	pi := filepath.Join(root, "bench", "veri", "tr-prompt-injection-v0.1.jsonl")
	out, err = capture(t, func() error { return runBench([]string{"-hatalar", "2", "-bolum", "hepsi", pi}) })
	if err != nil || !strings.Contains(out, "|") {
		t.Fatalf("olc TR-PI: %v\n%s", err, out)
	}
	if err := runBench([]string{filepath.Join(root, "yok.tsv")}); err == nil {
		t.Fatal("olmayan set ölçüldü")
	}
}

func TestLicenseCommandWithoutLicense(t *testing.T) {
	testEnv(t)
	out, err := capture(t, func() error { return runLicense(nil) })
	if err != nil || !strings.Contains(out, "Topluluk") {
		t.Fatalf("lisans: %q, %v", out, err)
	}
	if err := runLicense([]string{"-dosya", "yok.lisans"}); err == nil {
		t.Fatal("olmayan lisans dosyası okundu")
	}
}

func TestAuditCommandErrors(t *testing.T) {
	testEnv(t)
	if err := runAudit(nil); err == nil {
		t.Fatal("alt komutsuz denetim kabul edildi")
	}
	if err := runAudit([]string{"bilinmeyen"}); err == nil {
		t.Fatal("bilinmeyen alt komut kabul edildi")
	}
	if err := runAudit([]string{"dogrula"}); err == nil {
		t.Fatal("anahtarsız kayıt doğrulandı")
	}
	if err := runAudit([]string{"ara"}); err == nil {
		t.Fatal("değersiz arama kabul edildi")
	}
}

func TestMCPWrapNeedsCommand(t *testing.T) {
	testEnv(t)
	if err := runMCPWrap(nil); err == nil {
		t.Fatal("komutsuz mcp-sar kabul edildi")
	}
	if err := runMCPWrap([]string{"--", filepath.Join(t.TempDir(), "olmayan-program")}); err == nil {
		t.Fatal("olmayan sunucu başlatıldı")
	}
}

func TestFindConfig(t *testing.T) {
	dir := testEnv(t)
	if load, save := findConfig("x.yaml"); load != "x.yaml" || save != "x.yaml" {
		t.Fatalf("verilen dosya: %q %q", load, save)
	}
	if load, save := findConfig(""); load != "" || save != "kalkan.yaml" {
		t.Fatalf("dosya yokken: %q %q", load, save)
	}
	os.WriteFile(filepath.Join(dir, "kalkan.yaml"), []byte("oturum_dakika: 5\n"), 0o600)
	if load, _ := findConfig(""); load != "kalkan.yaml" {
		t.Fatalf("çalışma klasöründeki dosya bulunmadı: %q", load)
	}
	os.WriteFile(filepath.Join(dir, "kalkan.lisans"), []byte("x"), 0o600)
	if got := findLicense("kalkan.yaml"); got == "" {
		t.Fatal("çalışma klasöründeki lisans bulunmadı")
	}
	t.Setenv("KALKAN_LISANS", "/bir/yer/kalkan.lisans")
	if got := findLicense(""); got != "/bir/yer/kalkan.lisans" {
		t.Fatalf("KALKAN_LISANS: %q", got)
	}
}

func TestHelpers(t *testing.T) {
	keys, err := accessKeys(" 0123456789abcdef , ,fedcba9876543210")
	if err != nil || len(keys) != 2 {
		t.Fatalf("accessKeys: %v %v", keys, err)
	}
	if _, err := accessKeys("kisa"); err == nil {
		t.Fatal("kısa anahtar kabul edildi")
	}
	for addr, want := range map[string]bool{"127.0.0.1:8787": true, "localhost:1": true, "[::1]:1": true,
		"0.0.0.0:8787": false, ":8787": false, "192.168.1.2:1": false, "bozuk": false} {
		if got := loopbackListen(addr); got != want {
			t.Errorf("loopbackListen(%q) = %v", addr, got)
		}
	}
	for addr, want := range map[string]string{"0.0.0.0:8787": "127.0.0.1:8787", ":9": "127.0.0.1:9",
		"[::]:9": "127.0.0.1:9", "10.0.0.1:9": "10.0.0.1:9", "bozuk": "bozuk"} {
		if got := panelHost(addr); got != want {
			t.Errorf("panelHost(%q) = %q, %q bekleniyordu", addr, got, want)
		}
	}
	for v, want := range map[string]string{"abc": "•••", testTCKN: "10•••••••46", "TR330006100519786457841326": "TR3••••••••••••••••••••326"} {
		if got := preview(v); got != want {
			t.Errorf("preview(%q) = %q", v, got)
		}
	}
	if got := shorten("a\n  b\tc", 10); got != "a b c" {
		t.Errorf("shorten: %q", got)
	}
	if got := shorten("çok uzun bir metin", 3); got != "çok…" {
		t.Errorf("shorten kesme: %q", got)
	}

	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	cfg := fs.String("yapilandirma", "", "")
	parseInterleaved(fs, []string{"sil", "oturum-1", "-yapilandirma", "k.yaml"})
	if *cfg != "k.yaml" || fs.NArg() != 2 || fs.Arg(1) != "oturum-1" {
		t.Fatalf("parseInterleaved: %q %v", *cfg, fs.Args())
	}
}

func TestUsersCommand(t *testing.T) {
	dir := testEnv(t)
	t.Setenv("KALKAN_KULLANICILAR", "")
	t.Setenv("KALKAN_YENI_PAROLA", "")
	path := filepath.Join(dir, "kalkan-kullanicilar.json")

	out, err := capture(t, func() error { return runUsers([]string{"liste"}) })
	if err != nil || !strings.Contains(out, "Kullanıcı yok") {
		t.Fatalf("boş liste: %q %v", out, err)
	}
	// İlk kullanıcı yönetici olmalı.
	t.Setenv("KALKAN_YENI_PAROLA", "yonetici-parola-1")
	if err := runUsers([]string{"ekle", "mehmet"}); err == nil {
		t.Fatal("yöneticisiz liste kabul edildi")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("reddedilen ekleme dosya yazdı")
	}
	if out, err := capture(t, func() error { return runUsers([]string{"ekle", "ayse", "-rol", "yonetici"}) }); err != nil || !strings.Contains(out, "eklendi") {
		t.Fatalf("ekle: %q %v", out, err)
	}
	// Parola stdin'den de okunur.
	t.Setenv("KALKAN_YENI_PAROLA", "")
	stdin = strings.NewReader("izleyici-parola-1\r\n")
	t.Cleanup(func() { stdin = os.Stdin })
	if _, err := capture(t, func() error { return runUsers([]string{"ekle", "mehmet"}) }); err != nil {
		t.Fatalf("stdin parolası: %v", err)
	}
	out, _ = capture(t, func() error { return runUsers([]string{"liste"}) })
	if !strings.Contains(out, "ayse") || !strings.Contains(out, "mehmet") || !strings.Contains(out, "izleyici") {
		t.Fatalf("liste: %s", out)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "parola-1") {
		t.Fatal("parola dosyada açık")
	}
	if err := runUsers([]string{"sil", "ayse"}); err == nil {
		t.Fatal("son yönetici silindi")
	}
	if _, err := capture(t, func() error { return runUsers([]string{"sil", "mehmet"}) }); err != nil {
		t.Fatal(err)
	}
	if err := runUsers([]string{"sil", "olmayan"}); err == nil {
		t.Fatal("olmayan kullanıcı silindi")
	}
	t.Setenv("KALKAN_YENI_PAROLA", "kisa")
	if err := runUsers([]string{"ekle", "ali", "-rol", "yonetici"}); err == nil {
		t.Fatal("kısa parola kabul edildi")
	}
	for _, args := range [][]string{nil, {"ekle"}, {"sil"}, {"bilinmeyen"}} {
		if err := runUsers(args); err == nil {
			t.Errorf("%v kabul edildi", args)
		}
	}
	t.Setenv("KALKAN_KULLANICILAR", "/baska/yer.json")
	if got := usersPath("kalkan.yaml"); got != "/baska/yer.json" {
		t.Errorf("KALKAN_KULLANICILAR: %q", got)
	}
}
