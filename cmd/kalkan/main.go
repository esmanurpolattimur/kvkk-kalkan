// Command kalkan is the KVKK Kalkanı gateway and toolbox.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/anahtar"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/bench"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/kullanici"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/lisans"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/mcpwrap"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/panel"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/proxy"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/sso"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/uyari"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/vault"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/verbis"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/zamanli"
)

var version = "0.1.0-dev"

const usage = `KVKK Kalkanı — Türkçe öncelikli LLM güvenlik ağ geçidi

Kullanım:
  kalkan baslat  [-yapilandirma kalkan.yaml] [-adres 127.0.0.1:8787] [-panel=false]
  kalkan tara    [-yapilandirma kalkan.yaml] [-json] [dosya | -]
  kalkan denetim dogrula [-dosya kalkan-denetim.jsonl]
  kalkan denetim ara     [-dosya kalkan-denetim.jsonl] <değer>
  kalkan mcp-sar [-yapilandirma kalkan.yaml] -- <mcp sunucu komutu> [argümanlar]
  kalkan denetim rapor [-bicim md|csv|html] [-cikti dosya] [-bas YYYY-AA-GG] [-son YYYY-AA-GG] [-yapilandirma kalkan.yaml]
  kalkan denetim verbis [-cikti kalkan-verbis.zip] [-bas YYYY-AA-GG] [-son YYYY-AA-GG]   (Kurumsal)
  kalkan kasa durum|sil <oturum>|imha [-yapilandirma kalkan.yaml]
  kalkan olc     [-hatalar 20] [bench/veri/tr-pii-bench-v1.tsv ...]
  kalkan olc     [-hatalar 20] [-bolum egitim|sinama|hepsi] bench/veri/tr-prompt-injection-v0.1.jsonl
  kalkan lisans [-dosya kalkan.lisans]
  kalkan saglik  [-adres 127.0.0.1:8787] [-https]
  kalkan kullanici ekle <ad> [-rol yonetici|izleyici] | sil <ad> | liste   (Ekip)
  kalkan surum

Politika dosyası: -yapilandirma verilmezse çalışma klasöründeki, yoksa programın
yanındaki kalkan.yaml okunur. Dosyadaki yollar dosyanın klasörüne göredir.

Ortam değişkenleri:
  KALKAN_PAROLA        denetim ve kasa anahtarlarını bu paroladan türetir;
                       diske anahtar dosyası yazılmaz (en az 12 karakter)
  KALKAN_PANEL_PAROLA  panele bu bilgisayar dışından (Docker, sunucu) parolayla
                       girilmesine izin verir (en az 12 karakter)
  KALKAN_KULLANICILAR  panel kullanıcı dosyası (Ekip); verilmezse politika
                       dosyasının yanındaki kalkan-kullanicilar.json
  KALKAN_YENI_PAROLA   "kullanici ekle" için parola (verilmezse sorulur)
  KALKAN_LISANS        Ekip/Kurumsal lisans dosyası; verilmezse çalışma
                       klasöründe, politika dosyasının ve programın yanında
                       kalkan.lisans aranır. Lisanssız: ücretsiz Topluluk sürümü
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "baslat":
		err = runServe(os.Args[2:])
	case "tara":
		err = runScan(os.Args[2:])
	case "denetim":
		err = runAudit(os.Args[2:])
	case "mcp-sar":
		err = runMCPWrap(os.Args[2:])
	case "kasa":
		err = runVault(os.Args[2:])
	case "olc":
		err = runBench(os.Args[2:])
	case "lisans":
		err = runLicense(os.Args[2:])
	case "saglik":
		err = runHealth(os.Args[2:])
	case "kullanici":
		err = runUsers(os.Args[2:])
	case "surum", "version", "-v", "--version":
		fmt.Println("kalkan", version)
	case "-h", "--help", "yardim":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "bilinmeyen komut %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hata:", err)
		os.Exit(1)
	}
}

// findConfig picks the policy file. With -yapilandirma it is that file.
// Otherwise kalkan.yaml in the working folder, and failing that kalkan.yaml
// next to the program: a folder holding kalkan(.exe), kalkan.yaml and the
// data files then works from anywhere (taşınabilir kullanım). load is ""
// when no file exists (safe defaults); save is where the panel writes.
func findConfig(given string) (load, save string) {
	if given != "" {
		return given, given
	}
	const name = "kalkan.yaml"
	if _, err := os.Stat(name); err == nil {
		return name, name
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		if c := filepath.Join(filepath.Dir(exe), name); fileExists(c) {
			return c, c
		}
	}
	return "", name
}

// accessKeys splits KALKAN_ERISIM_ANAHTARI: one or more keys separated
// by commas, each at least 16 characters.
func accessKeys(v string) ([]string, error) {
	var out []string
	for _, k := range strings.Split(v, ",") {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if len(k) < 16 {
			return nil, errors.New("KALKAN_ERISIM_ANAHTARI içindeki her anahtar en az 16 karakter olmalı")
		}
		out = append(out, k)
	}
	return out, nil
}

// loopbackListen reports whether addr only accepts connections from this
// computer.
func loopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// findLicense picks the license file: KALKAN_LISANS, else kalkan.lisans in
// the working folder, next to the policy file, or next to the program.
// "" means none (Topluluk).
func findLicense(configPath string) string {
	if p := os.Getenv("KALKAN_LISANS"); p != "" {
		return p
	}
	const name = "kalkan.lisans"
	dirs := []string{".", filepath.Dir(configPath)}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		dirs = append(dirs, filepath.Dir(exe))
	}
	for _, d := range dirs {
		if c := filepath.Join(d, name); fileExists(c) {
			return c
		}
	}
	return ""
}

// gateCustomRules lets the policy's custom rules run while the license
// allows them (Kurumsal) and says so once.
func gateCustomRules(lic *lisans.Lisans, p *policy.Policy, logger *slog.Logger) {
	policy.SetCustomRulesGate(func() bool { return lic.Var(lisans.OzelKurallar, time.Now()) })
	if n := len(p.OzelKurallar); n > 0 {
		if lic.Var(lisans.OzelKurallar, time.Now()) {
			logger.Info("kuruma özel kurallar açık", "kural", n)
		} else {
			logger.Warn("kuruma özel kurallar Kurumsal lisans gerektirir; yok sayılıyor", "kural", n)
		}
	}
}

// loadLicense loads the license findLicense picks. A broken or missing
// license never stops the gateway: it runs as Topluluk and says why.
func loadLicense(configPath string, logger *slog.Logger) *lisans.Lisans {
	path := findLicense(configPath)
	if path == "" {
		logger.Info("lisans yok: ücretsiz Topluluk sürümü çalışıyor")
		return nil
	}
	l, err := lisans.Load(path)
	if err != nil {
		logger.Warn("lisans okunamadı, Topluluk sürümü çalışıyor", "hata", err)
		return nil
	}
	o := l.Ozetle(time.Now())
	switch {
	case o.Doldu:
		logger.Warn("lisansın süresi dolmuş, Topluluk sürümü çalışıyor; koruma devam ediyor", "musteri", l.Musteri, "bitis", l.Bitis)
	case o.Yakinda:
		logger.Warn("lisansın süresi yakında doluyor", "paket", o.Ad, "musteri", l.Musteri, "bitis", l.Bitis, "kalan_gun", o.KalanGun)
	default:
		logger.Info("lisans", "paket", o.Ad, "musteri", l.Musteri, "ag_gecidi", l.AgGecidi, "bitis", l.Bitis)
	}
	return l
}

func runLicense(args []string) error {
	fs := flag.NewFlagSet("lisans", flag.ExitOnError)
	file := fs.String("dosya", "", "lisans dosyası (boşsa aranır)")
	cfg := fs.String("yapilandirma", "", "politika dosyası (lisans yanında aranır)")
	fs.Parse(args)
	path := *file
	if path == "" {
		load, _ := findConfig(*cfg)
		path = findLicense(load)
	}
	if path == "" {
		fmt.Println("Lisans yok: ücretsiz Topluluk sürümü.")
		fmt.Println("Ekip ya da Kurumsal lisans dosyasını kalkan.lisans adıyla programın yanına koyun.")
		return nil
	}
	l, err := lisans.Load(path)
	if err != nil {
		return err
	}
	o := l.Ozetle(time.Now())
	fmt.Printf("Dosya:     %s\nPaket:     %s\nMüşteri:   %s\nNo:        %s\nAğ geçidi: %d\nBitiş:     %s\n", path, l.Paket.Ad(), l.Musteri, l.No, l.AgGecidi, l.Bitis)
	switch {
	case o.Doldu:
		fmt.Println("Durum:     SÜRESİ DOLMUŞ — Topluluk sürümü çalışır, koruma devam eder")
	case o.Yakinda:
		fmt.Printf("Durum:     geçerli, %d gün kaldı — yenileme zamanı\n", o.KalanGun)
	default:
		fmt.Printf("Durum:     geçerli, %d gün kaldı\n", o.KalanGun)
	}
	fmt.Println("Hazır:     panel kullanıcıları ve roller (kalkan kullanici), rapor e-postası, rapor arşivi, uyarılar, çoklu ağ geçidi, özel kurallar, VERBİS paketi, tek oturum açma (OIDC)")
	return nil
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// loadPolicy loads the policy findConfig picks and returns the path the
// panel saves changes to.
func loadPolicy(given string) (*policy.Policy, string, error) {
	load, save := findConfig(given)
	p, err := policy.Load(load)
	return p, save, err
}

func runServe(args []string) error {
	// Docker ve systemd durdururken SIGTERM gönderir; kasa ve denetim kaydı
	// kapanışta diske yazılsın diye o da yakalanır.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, args, nil)
}

// serve runs the gateway until ctx ends. ready, if set, gets the listening
// address once connections are accepted (tests use -adres 127.0.0.1:0).
func serve(ctx context.Context, args []string, ready func(net.Addr)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	fs := flag.NewFlagSet("baslat", flag.ExitOnError)
	cfg := fs.String("yapilandirma", "", "politika dosyası (YAML); boşsa güvenli varsayılanlar")
	addr := fs.String("adres", "127.0.0.1:8787", "dinlenecek adres")
	withPanel := fs.Bool("panel", true, "yerel web panelini /panel/ altında sun (yalnız bu bilgisayardan erişilir)")
	tlsCert := fs.String("tls-sertifika", "", "HTTPS için sertifika dosyası (PEM); -tls-anahtar ile birlikte")
	tlsKey := fs.String("tls-anahtar", "", "HTTPS için özel anahtar dosyası (PEM)")
	openNet := fs.Bool("anahtarsiz-ag", false, "ağa açık adreste erişim anahtarı olmadan başla (yalnız port 127.0.0.1'e yayınlanmışsa ya da önünde kendi erişim denetiminiz varsa)")
	fs.Parse(args)
	if (*tlsCert == "") != (*tlsKey == "") {
		return errors.New("-tls-sertifika ve -tls-anahtar birlikte verilmeli")
	}
	scheme := "http"
	if *tlsCert != "" {
		scheme = "https"
	}
	accessKeys, err := accessKeys(os.Getenv("KALKAN_ERISIM_ANAHTARI"))
	if err != nil {
		return err
	}
	if len(accessKeys) == 0 && !loopbackListen(*addr) && !*openNet {
		return fmt.Errorf("ağ geçidi ağa açık bir adreste (%s) dinleyecek ama erişim anahtarı yok: ona ulaşan herkes tanımlı API anahtarlarınızı kullanabilir. "+
			"KALKAN_ERISIM_ANAHTARI ortam değişkenine en az 16 karakterlik bir anahtar verin (istemci %s başlığıyla gönderir) "+
			"ya da port yalnız 127.0.0.1'e yayınlanıyorsa -anahtarsiz-ag ile başlatın", *addr, proxy.AccessHeader)
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	// Panelden yapılan değişiklikler configPath'e yazılır (bkz. findConfig).
	p, configPath, err := loadPolicy(*cfg)
	if err != nil {
		return err
	}
	if len(accessKeys) > 0 {
		logger.Info("ağ geçidi erişim anahtarı istiyor", "anahtar_sayisi", len(accessKeys), "baslik", proxy.AccessHeader)
	}
	if *cfg == "" && configPath != "kalkan.yaml" {
		logger.Info("programın yanındaki politika dosyası kullanılıyor (taşınabilir kullanım)", "dosya", configPath)
	}
	lic := loadLicense(configPath, logger)
	gateCustomRules(lic, p, logger)
	live := policy.NewLive(p)
	srv := &proxy.Server{
		Live:   live,
		Store:  vault.NewStore(time.Duration(p.OturumDakika) * time.Minute),
		Client: &http.Client{Timeout: 10 * time.Minute},
		Log:    logger,

		AccessKeys: accessKeys,
	}
	if p.Denetim.Dosya != "" {
		key, err := audit.LoadKey(p.Denetim.Dosya, p.Denetim.AnahtarEnv)
		if err != nil {
			return err
		}
		l, err := audit.Open(p.Denetim.Dosya, key)
		if err != nil {
			return err
		}
		defer l.Close()
		l.SyncEach = p.Denetim.HerKayittaSenkron
		srv.Audit = l
	}

	persisted := make(chan struct{})
	if p.Kasa.Dosya != "" {
		key, err := vault.LoadKey(p.Kasa.Dosya, p.Kasa.AnahtarEnv)
		if err != nil {
			return err
		}
		if err := srv.Store.Load(p.Kasa.Dosya, key); err != nil {
			return fmt.Errorf("%s: %w", p.Kasa.Dosya, err)
		}
		n, vals := srv.Store.Stats()
		logger.Info("şifreli kasa yüklendi", "dosya", p.Kasa.Dosya, "oturum", n, "deger", vals)
		every := time.Duration(max(p.Kasa.KayitSaniye, 1)) * time.Second
		go func() {
			srv.Store.Persist(ctx, p.Kasa.Dosya, key, every, func(err error) {
				logger.Error("kasa kaydedilemedi", "hata", err)
			})
			close(persisted)
		}()
	} else {
		close(persisted)
	}
	// Kapanışta son kayıt bitsin. Hata ile erken dönüşte de kasa
	// yazıcısı durdurulur; yoksa dönüş sonsuza dek beklerdi.
	defer func() { cancel(); <-persisted }()

	panelPass := os.Getenv("KALKAN_PANEL_PAROLA")
	if panelPass != "" && len([]rune(panelPass)) < 12 {
		return errors.New("KALKAN_PANEL_PAROLA en az 12 karakter olmalı")
	}
	if !loopbackListen(*addr) && len(accessKeys) == 0 {
		logger.Warn("ağ geçidi ağa açık dinliyor ve erişim anahtarı yok; ona ulaşabilen herkes tanımlı API anahtarlarınızla istek gönderebilir. "+
			"Docker'da portu yalnız 127.0.0.1'e yayınlayın (-p 127.0.0.1:8787:8787) ya da önüne erişim denetimi koyun", "adres", *addr)
	}
	// Ekip: sızıntı uyarıları (e-posta, Slack, Teams).
	if srv.Audit != nil {
		alerts := &uyari.Dagitici{Policy: live.Get, License: lic, Log: logger}
		srv.Audit.OnAppend = alerts.Kaydet
		alertsDone := make(chan struct{})
		go func() { alerts.Calis(ctx); close(alertsDone) }()
		defer func() { cancel(); <-alertsDone }()
	}

	// Ekip: dönem sonu raporu arşive ve e-postaya.
	if srv.Audit != nil {
		sched := &zamanli.Calistirici{Policy: live.Get, AuditPath: p.Denetim.Dosya, AuditKey: srv.Audit.Key(),
			License: lic, DurumYolu: p.Denetim.Dosya + ".rapor-durum.json", Log: logger}
		schedDone := make(chan struct{})
		go func() { sched.Calis(ctx); close(schedDone) }()
		defer func() { cancel(); <-schedDone }()
	}

	users := &kullanici.Depo{Yol: usersPath(configPath)}
	if on, err := users.Etkin(); err != nil {
		logger.Error("kullanıcı dosyası okunamadı; lisans kapsıyorsa panel kimseyi içeri almaz", "dosya", users.Yol, "hata", err)
	} else if on && !lic.Var(lisans.Kullanicilar, time.Now()) {
		logger.Warn("panel kullanıcıları Ekip/Kurumsal lisans gerektirir; yok sayılıyor", "dosya", users.Yol)
	} else if on {
		logger.Info("panelde kullanıcı girişi açık", "dosya", users.Yol)
	}
	ps := &panel.Server{Live: live, ConfigPath: configPath, Audit: srv.Audit,
		AuditPath: p.Denetim.Dosya, Version: version, Password: panelPass, License: lic,
		AllowPlainHTTP: os.Getenv("KALKAN_PANEL_TLSSIZ") == "1", Users: users, AccessKey: len(accessKeys) > 0}
	if p.SSO.Tanimli() {
		ps.SSO = &sso.Istemci{Ayar: p.SSO}
		if lic.Var(lisans.SSO, time.Now()) {
			logger.Info("panele tek oturum açma (OIDC) ile girilir", "saglayici", p.SSO.Saglayici)
		} else {
			logger.Warn("tek oturum açma Kurumsal lisans gerektirir; yok sayılıyor")
		}
	}
	mux := http.NewServeMux()
	// Ekip: merkezi panel bu ağ geçidinin özetini erişim anahtarıyla okur.
	mux.Handle("GET /kalkan/api/ozet", ps.RemoteSummary(accessKeys))
	if *withPanel {
		mux.Handle("/panel/", ps.Handler())
		mux.Handle("GET /panel", http.RedirectHandler("/panel/", http.StatusFound))
		mux.Handle("GET /{$}", http.RedirectHandler("/panel/", http.StatusFound))
	}
	mux.Handle("/", srv.Handler())
	var handler http.Handler = mux
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	hs := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		hs.Shutdown(sh)
	}()
	logger.Info("KVKK Kalkanı çalışıyor", "adres", scheme+"://"+*addr+"/v1",
		"varsayilan_hedef", p.VarsayilanHedef, "yerel_hedef", p.YerelHedef, "denetim", p.Denetim.Dosya,
		"kasa", cmp.Or(p.Kasa.Dosya, "yalnız bellek"))
	if *withPanel {
		logger.Info("panel", "adres", scheme+"://"+panelHost(*addr)+"/panel/")
	}
	if ready != nil {
		ready(ln.Addr())
	}
	run := func() error { return hs.Serve(ln) }
	if *tlsCert != "" {
		run = func() error { return hs.ServeTLS(ln, *tlsCert, *tlsKey) }
	}
	if err := run(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runScan(args []string) error {
	fs := flag.NewFlagSet("tara", flag.ExitOnError)
	cfg := fs.String("yapilandirma", "", "politika dosyası (YAML)")
	asJSON := fs.Bool("json", false, "JSON çıktı")
	fs.Parse(args)

	var in io.Reader = os.Stdin
	if name := fs.Arg(0); name != "" && name != "-" {
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		in = f
	}
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	text := strings.TrimPrefix(string(data), "\xef\xbb\xbf") // PowerShell 5.1 boruları BOM ekler
	p, _, err := loadPolicy(*cfg)
	if err != nil {
		return err
	}
	{
		_, save := findConfig(*cfg)
		gateCustomRules(loadLicenseQuiet(save), p, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	}
	findings := p.Scan(text)
	dec := p.Decide(findings)
	masked := text
	if !dec.Block {
		masked, _ = vault.New().Mask(text, findings, dec.ShouldMask)
	}

	if *asJSON {
		out := map[string]any{
			"bulgular": findings, "engellendi": dec.Block, "gerekce": dec.Reason,
			"hedef": dec.TargetName, "uyarilar": dec.Warnings, "maskeli_metin": masked,
		}
		if dec.Block {
			delete(out, "maskeli_metin")
		}
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "  ")
		e.SetEscapeHTML(false)
		return e.Encode(out)
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TÜR\tKATEGORİ\tAYRINTI\tDEĞER")
	for _, f := range findings {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", f.Kind, f.Category, f.Detail, preview(f.Value))
	}
	tw.Flush()
	fmt.Println()
	switch {
	case dec.Block:
		fmt.Println("Karar: ENGELLE —", dec.Reason)
	case dec.Reason != "":
		fmt.Println("Karar: hedef", dec.TargetName, "—", dec.Reason)
	default:
		fmt.Println("Karar: hedef", dec.TargetName)
	}
	if len(dec.Warnings) > 0 {
		fmt.Println("Uyarılar:", strings.Join(dec.Warnings, ", "))
	}
	if !dec.Block {
		fmt.Println("\n--- Modele gidecek metin ---")
		fmt.Println(masked)
	}
	return nil
}

// preview hides most of a value so the terminal never shows it whole.
func preview(v string) string {
	r := []rune(v)
	if len(r) <= 4 {
		return strings.Repeat("•", len(r))
	}
	keep := 2
	if len(r) > 12 {
		keep = 3
	}
	return string(r[:keep]) + strings.Repeat("•", len(r)-2*keep) + string(r[len(r)-keep:])
}

func runAudit(args []string) error {
	if len(args) == 0 {
		return errors.New("alt komut gerekli: dogrula | ara | rapor | verbis")
	}
	fs := flag.NewFlagSet("denetim", flag.ExitOnError)
	file := fs.String("dosya", "kalkan-denetim.jsonl", "denetim kaydı")
	keyEnv := fs.String("anahtar-env", "KALKAN_DENETIM_ANAHTARI", "HMAC anahtarının ortam değişkeni")
	format := fs.String("bicim", "md", "rapor biçimi: md | csv | html")
	outPath := fs.String("cikti", "", "rapor dosyası (boşsa ekrana)")
	from := fs.String("bas", "", "rapor başlangıç günü, YYYY-AA-GG (dahil)")
	to := fs.String("son", "", "rapor bitiş günü, YYYY-AA-GG (dahil)")
	cfg := fs.String("yapilandirma", "", "hedeflerin bulut/yerel türü için politika dosyası")
	parseInterleaved(fs, args[1:])
	// -dosya verilmediyse politika dosyasındaki kayıt kullanılır; taşınabilir
	// klasörde komut başka bir klasörden çalıştırılsa da doğru kaydı bulur.
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "dosya" })
	if !given {
		if p, _, err := loadPolicy(*cfg); err == nil && p.Denetim.Dosya != "" {
			*file = p.Denetim.Dosya
		}
	}
	switch args[0] {
	case "dogrula":
		key, err := audit.ReadKey(*file, *keyEnv)
		if err != nil {
			return err
		}
		n, err := audit.Verify(*file, key)
		if err != nil {
			return fmt.Errorf("%d kayıt doğrulandı, sonra: %w", n, err)
		}
		fmt.Printf("✔ %d kayıt doğrulandı, zincir sağlam.\n", n)
		return nil
	case "ara":
		if fs.NArg() == 0 {
			return errors.New("aranacak değer gerekli")
		}
		key, err := audit.ReadKey(*file, *keyEnv)
		if err != nil {
			return err
		}
		recs, err := audit.Search(*file, key, fs.Arg(0))
		if err != nil {
			return err
		}
		if len(recs) == 0 {
			fmt.Println("Bu değer hiçbir istekte görülmedi.")
			return nil
		}
		for _, r := range recs {
			fmt.Printf("%s  istek=%s  hedef=%s  eylem=%s\n", r.Zaman.Format(time.RFC3339), r.IstekID, r.Hedef, r.Eylem)
		}
		return nil
	case "rapor":
		return runReport(*file, *keyEnv, *format, *outPath, *from, *to, *cfg)
	case "verbis":
		return runVerbis(*file, *keyEnv, *outPath, *from, *to, *cfg)
	}
	return fmt.Errorf("bilinmeyen alt komut %q", args[0])
}

// runVerbis writes the VERBİS export package (Kurumsal) as a zip.
func runVerbis(file, keyEnv, outPath, from, to, cfg string) error {
	p, _, err := loadPolicy(cfg)
	if err != nil {
		return err
	}
	_, save := findConfig(cfg)
	lic := loadLicenseQuiet(save)
	now := time.Now()
	if !lic.Var(lisans.Verbis, now) {
		return errors.New("VERBİS dışa aktarım paketi Kurumsal lisans gerektirir (kalkan lisans durum)")
	}
	g := verbis.Girdi{AuditPath: file, Policy: p, Now: now, Surum: version, Musteri: lic.Musteri,
		ErisimAnahtari: os.Getenv("KALKAN_ERISIM_ANAHTARI") != ""}
	g.AuditKey, _ = audit.ReadKey(file, keyEnv)
	if u, err := (&kullanici.Depo{Yol: usersPath(save)}).Etkin(); err == nil {
		g.KullanicilarAcik = u && lic.Var(lisans.Kullanicilar, now)
	}
	g.OzelKurallarAcik = len(p.OzelKurallar) > 0 && lic.Var(lisans.OzelKurallar, now)
	day := func(s string) (time.Time, error) { return time.ParseInLocation("2006-01-02", s, time.Local) }
	if from != "" {
		if g.Bas, err = day(from); err != nil {
			return fmt.Errorf("-bas: %w", err)
		}
	}
	if to != "" {
		t, err := day(to)
		if err != nil {
			return fmt.Errorf("-son: %w", err)
		}
		g.Son = t.AddDate(0, 0, 1)
	}
	pk, err := verbis.Olustur(g)
	if err != nil {
		return err
	}
	if outPath == "" {
		outPath = "kalkan-verbis-" + now.Format("2006-01-02") + ".zip"
	}
	f, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := pk.Yaz(f); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "VERBİS paketi yazıldı: %s (%d istek, %d veri kategorisi, %d alıcı)\n", outPath, pk.Istek, len(pk.Kategoriler), len(pk.Aktarimlar))
	return nil
}

func runReport(file, keyEnv, format, outPath, from, to, cfg string) error {
	p, _, err := loadPolicy(cfg)
	if err != nil {
		return err
	}
	o := audit.ReportOptions{Targets: map[string]string{}}
	// Anahtar yoksa rapor yine üretilir; zincir "doğrulanamadı" görünür.
	o.Key, _ = audit.ReadKey(file, keyEnv)
	for name, t := range p.Hedefler {
		o.Targets[name] = t.Tur
	}
	day := func(s string) (time.Time, error) { return time.ParseInLocation("2006-01-02", s, time.Local) }
	if from != "" {
		if o.From, err = day(from); err != nil {
			return fmt.Errorf("-bas: %w", err)
		}
	}
	if to != "" {
		t, err := day(to)
		if err != nil {
			return fmt.Errorf("-son: %w", err)
		}
		o.To = t.AddDate(0, 0, 1)
	}
	r, err := audit.BuildReport(file, o)
	if err != nil {
		return err
	}
	var w io.Writer = os.Stdout
	if outPath != "" {
		f, err := os.Create(outPath)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	switch format {
	case "md":
		err = r.Markdown(w)
	case "csv":
		err = r.CSV(w)
	case "html":
		err = r.HTML(w)
	default:
		return fmt.Errorf("bilinmeyen biçim %q (md | csv | html)", format)
	}
	if err == nil && outPath != "" {
		fmt.Fprintf(os.Stderr, "rapor yazıldı: %s (%d kayıt)\n", outPath, r.Kayit)
	}
	return err
}

func runBench(args []string) error {
	fs := flag.NewFlagSet("olc", flag.ExitOnError)
	show := fs.Int("hatalar", 20, "gösterilecek hata sayısı (0 = hiç)")
	predFile := fs.String("tahmin", "", "başka bir aracın tahminleri (JSONL: {\"id\",\"bulgular\":[{\"tur\",\"bas\",\"son\"}]}, bayt konumları); verilirse KVKK Kalkanı yerine bunlar puanlanır")
	split := fs.String("bolum", "egitim", "TR-PI (.jsonl) için hataları listelenecek bölüm: egitim, sinama, hepsi")
	fs.Parse(args)
	files := fs.Args()
	if len(files) == 0 {
		files = []string{"bench/veri/tr-pii-bench-v1.tsv"}
	}
	if strings.HasSuffix(files[0], ".jsonl") {
		return runInjectionBench(files, *show, *split)
	}
	var exs []bench.Example
	for _, f := range files {
		e, err := bench.Load(f)
		if err != nil {
			return err
		}
		exs = append(exs, e...)
	}
	r := bench.Evaluate(exs)
	if *predFile != "" {
		preds, err := bench.LoadPredictions(*predFile)
		if err != nil {
			return err
		}
		r = bench.EvaluateWith(exs, func(ex bench.Example) []detect.Finding { return preds[ex.ID] })
	}
	fmt.Print(r.Markdown())
	if *show > 0 && len(r.Misses) > 0 {
		fmt.Printf("\nHatalar (%d, ilk %d):\n", len(r.Misses), min(*show, len(r.Misses)))
		for i, m := range r.Misses {
			if i >= *show {
				break
			}
			fmt.Printf("  %s %-12s %-10s %q  ←  %s\n", m.ID, m.Tip, m.Tur, m.Deger, m.Metin)
		}
	}
	return nil
}

// runInjectionBench scores the ENJEKSIYON signal on TR-PI (JSONL) files.
func runInjectionBench(files []string, show int, split string) error {
	var exs []bench.InjectionExample
	for _, f := range files {
		e, err := bench.LoadInjection(f)
		if err != nil {
			return err
		}
		exs = append(exs, e...)
	}
	r := bench.EvaluateInjection(exs)
	fmt.Print(r.Markdown())
	if show <= 0 {
		return nil
	}
	var misses []bench.InjectionMiss
	for _, m := range r.Misses {
		if split == "hepsi" || m.Example.Split() == split {
			misses = append(misses, m)
		}
	}
	fmt.Printf("\nHatalar, bölüm %s (%d, ilk %d):\n", split, len(misses), min(show, len(misses)))
	for i, m := range misses {
		if i >= show {
			break
		}
		fmt.Printf("  %s %-12s %-9s %s\n", m.Example.ID, m.Tip, m.Example.Source, shorten(m.Example.Text, 160))
	}
	return nil
}

// shorten puts text on one line and cuts it to n runes.
func shorten(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return string(r[:n]) + "…"
	}
	return text
}

func runMCPWrap(args []string) error {
	fs := flag.NewFlagSet("mcp-sar", flag.ExitOnError)
	cfg := fs.String("yapilandirma", "", "politika dosyası (YAML)")
	fs.Parse(args)
	cmdArgs := fs.Args()
	if len(cmdArgs) > 0 && cmdArgs[0] == "--" {
		cmdArgs = cmdArgs[1:]
	}
	if len(cmdArgs) == 0 {
		return errors.New("sarılacak MCP sunucu komutu gerekli: kalkan mcp-sar -- npx -y <sunucu>")
	}
	p, _, err := loadPolicy(*cfg)
	if err != nil {
		return err
	}
	// stdout is the MCP channel: logs must go to stderr only.
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	{
		_, save := findConfig(*cfg)
		gateCustomRules(loadLicenseQuiet(save), p, logger)
	}
	w := &mcpwrap.Wrapper{Policy: p, Log: logger}
	if p.Denetim.Dosya != "" {
		key, err := audit.LoadKey(p.Denetim.Dosya, p.Denetim.AnahtarEnv)
		if err != nil {
			return err
		}
		l, err := audit.Open(p.Denetim.Dosya, key)
		if err != nil {
			return err
		}
		defer l.Close()
		l.SyncEach = p.Denetim.HerKayittaSenkron
		w.Audit = l
		// Ekip: sızıntı uyarıları; sarmalayıcı kapanırken kalanlar gönderilir.
		_, save := findConfig(*cfg)
		alerts := &uyari.Dagitici{Policy: func() *policy.Policy { return p }, License: loadLicenseQuiet(save), Log: logger}
		l.OnAppend = alerts.Kaydet
		ctx, stop := context.WithCancel(context.Background())
		alertsDone := make(chan struct{})
		go func() { alerts.Calis(ctx); close(alertsDone) }()
		defer func() { stop(); <-alertsDone }()
	}

	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("MCP sunucusu başlatılamadı: %w", err)
	}
	logger.Info("KVKK Kalkanı MCP sarmalayıcı çalışıyor", "sunucu", strings.Join(cmdArgs, " "))
	runErr := w.Run(os.Stdin, os.Stdout, stdin, stdout)
	waitErr := cmd.Wait()
	if runErr != nil {
		return runErr
	}
	return waitErr
}

func runVault(args []string) error {
	if len(args) == 0 {
		return errors.New("alt komut gerekli: durum | sil <oturum> | imha")
	}
	fs := flag.NewFlagSet("kasa", flag.ExitOnError)
	cfg := fs.String("yapilandirma", "", "politika dosyası (YAML)")
	yes := fs.Bool("evet", false, "imha için onay")
	parseInterleaved(fs, args[1:])
	p, _, err := loadPolicy(*cfg)
	if err != nil {
		return err
	}
	path := p.Kasa.Dosya
	if path == "" {
		return errors.New("kasa kapalı: politika dosyasında kasa.dosya tanımlı değil (eşleşmeler yalnız bellekte)")
	}
	keyFile := path + ".anahtar"

	switch args[0] {
	case "imha":
		if !*yes {
			return errors.New("bu işlem geri alınamaz; tüm eşleşmeler okunamaz hale gelir. Onaylamak için: kalkan kasa imha -evet")
		}
		for _, f := range []string{keyFile, path + ".tuz", path} {
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		fmt.Println("✔ Kasa anahtarı ve dosyası silindi. Kalan yedek kopyalar da artık çözülemez.")
		if os.Getenv(p.Kasa.AnahtarEnv) != "" {
			fmt.Printf("! Anahtar %s ortam değişkeninden geliyor; onu da silin.\n", p.Kasa.AnahtarEnv)
		}
		if anahtar.Passphrase() != "" {
			fmt.Printf("! Anahtar %s parolasından türetiliyordu. Tuz dosyası silindi; başka bir yerde kopyası\n  varsa (yedek, USB) o kopya ve parola birlikte eski kasa yedeklerini açabilir, onları da silin.\n", anahtar.Env)
		}
		return nil
	case "durum", "sil":
	default:
		return fmt.Errorf("bilinmeyen alt komut %q", args[0])
	}

	key, err := vault.LoadKey(path, p.Kasa.AnahtarEnv)
	if err != nil {
		return err
	}
	store := vault.NewStore(time.Duration(p.OturumDakika) * time.Minute)
	if err := store.Load(path, key); err != nil {
		return err
	}
	if args[0] == "sil" {
		if fs.NArg() == 0 {
			return errors.New("silinecek oturum kimliği gerekli")
		}
		if !store.Delete(fs.Arg(0)) {
			return fmt.Errorf("oturum %q bulunamadı", fs.Arg(0))
		}
		if err := store.Save(path, key); err != nil {
			return err
		}
		fmt.Printf("✔ %q oturumunun eşleşmeleri silindi.\n", fs.Arg(0))
		return nil
	}
	n, vals := store.Stats()
	fmt.Printf("Kasa: %s (AES-256-GCM)\nOturum: %d, saklanan değer: %d\n", path, n, vals)
	for id, last := range store.Sessions() {
		fmt.Printf("  %-40s son kullanım %s\n", id, last.Local().Format("2006-01-02 15:04"))
	}
	return nil
}

// parseInterleaved accepts flags before or after positional arguments
// ("sil oturum-1 -yapilandirma k.yaml"); fs.Args() then holds only the
// positional ones.
func parseInterleaved(fs *flag.FlagSet, args []string) {
	var pos []string
	for {
		fs.Parse(args)
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	fs.Parse(append([]string{"--"}, pos...))
}

// panelHost turns a listen address into one a local browser can open.
func panelHost(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}
