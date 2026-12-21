// Package policy turns findings into a decision: block the request,
// mask some spans, route it to a local model, or forward it with a warning.
package policy

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"

	"gopkg.in/yaml.v3"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/eposta"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/sso"
)

// Action is what happens to a request that contains a category.
type Action string

const (
	Izin    Action = "izin"    // olduğu gibi gönder
	Maskele Action = "maskele" // tokenle değiştir, cevapta geri çevir
	Engelle Action = "engelle" // isteği reddet
	Yerel   Action = "yerel"   // yerel modele yönlendir
	Uyar    Action = "uyar"    // gönder, ama başlık ve denetim kaydına işle
)

// Target is an upstream model API.
type Target struct {
	URL        string `yaml:"url"`
	Tur        string `yaml:"tur"`           // "bulut" veya "yerel"
	API        string `yaml:"api,omitempty"` // "openai" (varsayılan) veya "anthropic"
	Model      string `yaml:"model,omitempty"`
	AnahtarEnv string `yaml:"api_anahtari_env,omitempty"`
}

// APIType returns the wire format the target speaks.
func (t Target) APIType() string {
	if t.API == "" {
		return "openai"
	}
	return t.API
}

// Route names the default and local targets for one API.
type Route struct{ Default, Local string }

// Policy is the YAML configuration.
type Policy struct {
	Kategoriler     map[detect.Category]Action `yaml:"kategoriler"`
	Hedefler        map[string]Target          `yaml:"hedefler"`
	VarsayilanHedef string                     `yaml:"varsayilan_hedef"`
	YerelHedef      string                     `yaml:"yerel_hedef"`
	// Anthropic Messages API (/v1/messages) için hedefler. Yerel hedef
	// boşsa özel nitelikli veri içeren istekler engellenir.
	AnthropicHedef      string `yaml:"anthropic_hedef"`
	AnthropicYerelHedef string `yaml:"anthropic_yerel_hedef"`
	YereldeMaskele      bool   `yaml:"yerelde_maskele"`
	// AracGeriCozme: modelin araç çağrılarında tokenların gerçek değere
	// çevrilmesine izin verilen araçlar. Varsayılan boş: hiçbir araç
	// gerçek değer almaz, çünkü prompt injection ile yönlendirilen bir
	// model "[TCKN_1]" yazarak veriyi bir araçla dışarı yollayabilir.
	AracGeriCozme struct {
		Izinli []string `yaml:"izinli"`
	} `yaml:"arac_geri_cozme"`
	Denetim struct {
		Dosya      string `yaml:"dosya"`
		AnahtarEnv string `yaml:"anahtar_env"`
		// Zorunlu: kayıt yazılamazsa istek iletilmez (503).
		Zorunlu bool `yaml:"zorunlu"`
		// HerKayittaSenkron: her kayıttan sonra diske zorla yazılır
		// (fsync). Kapalıyken saniyede bir yazılır.
		HerKayittaSenkron bool `yaml:"her_kayitta_senkron"`
	} `yaml:"denetim"`
	OturumDakika int `yaml:"oturum_dakika"`
	// IkiliIcerik: görsel, PDF ve ses gibi taranamayan içerik için eylem:
	// "uyar" (varsayılan: iletilir, uyarı ve denetim kaydı), "engelle"
	// (bulut hedefine gitmez; yerel hedefe gider) ya da "izin".
	IkiliIcerik Action `yaml:"ikili_icerik"`
	// Kasa: token↔değer eşleşmelerinin diskte şifreli tutulması. Dosya
	// boşsa (varsayılan) eşleşmeler yalnız bellekte durur.
	Kasa struct {
		Dosya       string `yaml:"dosya"`
		AnahtarEnv  string `yaml:"anahtar_env"`
		KayitSaniye int    `yaml:"kayit_saniye"`
	} `yaml:"kasa"`
	// Eposta: rapor ve uyarı e-postaları için SMTP sunucusu (Ekip).
	Eposta eposta.Ayar `yaml:"eposta"`
	// Rapor: dönem sonunda denetim raporu arşive yazılır ve e-postayla
	// gönderilir (Ekip).
	Rapor Rapor `yaml:"rapor"`
	// Uyari: engellenen istek, buluta maskesiz giden kişisel veri ve
	// prompt injection için e-posta, Slack ve Teams uyarıları (Ekip).
	Uyari Uyari `yaml:"uyari"`
	// AgGecitleri: bu panelde özeti gösterilecek diğer ağ geçitleri (Ekip).
	AgGecitleri []UzakGecit `yaml:"ag_gecitleri"`
	// OzelKurallar: kuruma özel desenler ve sözlükler (Kurumsal).
	OzelKurallar []OzelKural `yaml:"ozel_kurallar"`
	// SSO: panele kurumun kimlik sağlayıcısıyla giriş, OpenID Connect (Kurumsal).
	SSO sso.Ayar `yaml:"sso"`

	ozel *detect.Ozel // Validate derler
}

// OzelKural is one custom rule as written in the policy file.
type OzelKural struct {
	Ad       string          `yaml:"ad"`
	Kategori detect.Category `yaml:"kategori"`
	Desen    string          `yaml:"desen"`
	Sozluk   []string        `yaml:"sozluk"`
	// SozlukDosyasi: satır başına bir ifade; # ile başlayan satırlar yorum.
	SozlukDosyasi string `yaml:"sozluk_dosyasi"`
}

// customGate reports whether custom rules may run (the license allows
// them). Nil: they may not.
var customGate atomic.Pointer[func() bool]

// SetCustomRulesGate sets the check that allows custom rules to run.
// The gateway passes a license check, so rules stop when it expires.
func SetCustomRulesGate(f func() bool) {
	if f == nil {
		customGate.Store(nil)
		return
	}
	customGate.Store(&f)
}

// CustomRulesActive reports whether p has custom rules that will run.
func (p *Policy) CustomRulesActive() bool {
	if p.ozel.Len() == 0 {
		return false
	}
	g := customGate.Load()
	return g != nil && (*g)()
}

// Scan detects personal data in text with the built-in detectors and,
// when licensed, the policy's custom rules.
func (p *Policy) Scan(text string) []detect.Finding {
	if p.CustomRulesActive() {
		return p.ozel.Scan(text)
	}
	return detect.Scan(text)
}

func (p *Policy) compileCustom() error {
	if len(p.OzelKurallar) == 0 {
		p.ozel = nil
		return nil
	}
	tanim := make([]detect.OzelTanim, 0, len(p.OzelKurallar))
	for _, k := range p.OzelKurallar {
		t := detect.OzelTanim{Ad: k.Ad, Kategori: k.Kategori, Desen: k.Desen, Sozluk: k.Sozluk}
		if k.SozlukDosyasi != "" {
			data, err := os.ReadFile(k.SozlukDosyasi)
			if err != nil {
				return fmt.Errorf("özel kural %s: sözlük dosyası okunamadı: %w", k.Ad, err)
			}
			t.Sozluk = slices.Clone(k.Sozluk)
			for _, line := range strings.Split(strings.TrimPrefix(string(data), "\xef\xbb\xbf"), "\n") {
				if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
					t.Sozluk = append(t.Sozluk, line)
				}
			}
		}
		tanim = append(tanim, t)
	}
	o, err := detect.Derle(tanim)
	if err != nil {
		return err
	}
	p.ozel = o
	return nil
}

// UzakGecit is another gateway whose summary this panel shows. It must
// have an access key (KALKAN_ERISIM_ANAHTARI); the key is read from
// AnahtarEnv here.
type UzakGecit struct {
	Ad         string `yaml:"ad"`
	URL        string `yaml:"url"` // https://kalkan-ankara.sirket.local:8787
	AnahtarEnv string `yaml:"anahtar_env"`
}

// Rapor is the scheduled report settings.
type Rapor struct {
	Siklik   string   `yaml:"siklik"`   // haftalik | aylik (varsayılan)
	Alicilar []string `yaml:"alicilar"` // boşsa e-posta gönderilmez
	Arsiv    string   `yaml:"arsiv"`    // klasör; boşsa arşiv kapalı
	ArsivAy  int      `yaml:"arsiv_ay"` // saklama süresi, ay (varsayılan 12)
}

// Etkin reports whether any scheduled report output is configured.
func (r Rapor) Etkin() bool { return len(r.Alicilar) > 0 || r.Arsiv != "" }

// Uyari is the alert settings.
type Uyari struct {
	Alicilar        []string `yaml:"alicilar"`          // e-posta alıcıları
	SlackWebhookEnv string   `yaml:"slack_webhook_env"` // Slack gelen webhook adresinin ortam değişkeni
	TeamsWebhookEnv string   `yaml:"teams_webhook_env"` // Teams iş akışı webhook adresinin ortam değişkeni
	// Olaylar: engel, acik, enjeksiyon. Boşsa hepsi.
	Olaylar []string `yaml:"olaylar"`
}

// Etkin reports whether any alert channel is configured.
func (u Uyari) Etkin() bool {
	return len(u.Alicilar) > 0 || u.SlackWebhookEnv != "" || u.TeamsWebhookEnv != ""
}

// Default returns a safe built-in policy: personal data is masked,
// secrets are blocked, special-category data never leaves the machine.
func Default() *Policy {
	p := &Policy{
		Kategoriler: map[detect.Category]Action{
			detect.Kisisel:       Maskele,
			detect.Sir:           Engelle,
			detect.OzelNitelikli: Yerel,
			detect.Enjeksiyon:    Uyar,
		},
		Hedefler: map[string]Target{
			"bulut": {URL: "https://api.openai.com/v1", Tur: "bulut", AnahtarEnv: "OPENAI_API_KEY"},
			"yerel": {URL: "http://127.0.0.1:11434/v1", Tur: "yerel"},
			"anthropic": {URL: "https://api.anthropic.com/v1", Tur: "bulut", API: "anthropic",
				AnahtarEnv: "ANTHROPIC_API_KEY"},
		},
		AnthropicHedef:  "anthropic",
		VarsayilanHedef: "bulut",
		YerelHedef:      "yerel",
		OturumDakika:    60,
		IkiliIcerik:     Uyar,
	}
	p.Denetim.Dosya = "kalkan-denetim.jsonl"
	p.Denetim.AnahtarEnv = "KALKAN_DENETIM_ANAHTARI"
	p.Kasa.AnahtarEnv = "KALKAN_KASA_ANAHTARI"
	p.Kasa.KayitSaniye = 30
	return p
}

// Load reads a YAML file on top of the defaults.
func Load(path string) (*Policy, error) {
	p := Default()
	if path == "" {
		return p, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(data, p); err != nil {
		return nil, fmt.Errorf("politika okunamadı: %w", err)
	}
	p.Resolve(filepath.Dir(path))
	return p, p.Validate()
}

// Resolve makes the relative file paths of the policy (audit log, vault)
// relative to dir. Load calls it with the policy file's folder, so a
// folder holding kalkan.yaml and its data can be moved or run from
// anywhere (a USB stick, another machine) and still finds its files.
func (p *Policy) Resolve(dir string) {
	files := []*string{&p.Denetim.Dosya, &p.Kasa.Dosya, &p.Rapor.Arsiv}
	for i := range p.OzelKurallar {
		files = append(files, &p.OzelKurallar[i].SozlukDosyasi)
	}
	for _, f := range files {
		if *f != "" && !filepath.IsAbs(*f) {
			*f = filepath.Join(dir, *f)
		}
	}
}

// Validate checks that actions and targets make sense.
func (p *Policy) Validate() error {
	for c, a := range p.Kategoriler {
		switch a {
		case Izin, Maskele, Engelle, Yerel, Uyar:
		default:
			return fmt.Errorf("%s: bilinmeyen eylem %q", c, a)
		}
		if a == Yerel && p.YerelHedef == "" {
			return fmt.Errorf("%s yerel'e yönlendiriliyor ama yerel_hedef tanımlı değil", c)
		}
	}
	switch p.IkiliIcerik {
	case "", Uyar, Engelle, Izin:
	default:
		return fmt.Errorf("ikili_icerik: bilinmeyen eylem %q (uyar | engelle | izin)", p.IkiliIcerik)
	}
	if err := p.Eposta.Dogrula(); err != nil {
		return err
	}
	switch p.Rapor.Siklik {
	case "", "haftalik", "aylik":
	default:
		return fmt.Errorf("rapor.siklik: %q (haftalik | aylik)", p.Rapor.Siklik)
	}
	if p.Rapor.ArsivAy < 0 {
		return errors.New("rapor.arsiv_ay negatif olamaz")
	}
	for _, o := range p.Uyari.Olaylar {
		if o != "engel" && o != "acik" && o != "enjeksiyon" {
			return fmt.Errorf("uyari.olaylar: bilinmeyen olay %q (engel | acik | enjeksiyon)", o)
		}
	}
	for _, list := range [][]string{p.Rapor.Alicilar, p.Uyari.Alicilar} {
		for _, a := range list {
			if _, err := mail.ParseAddress(a); err != nil {
				return fmt.Errorf("e-posta alıcısı %q geçersiz", a)
			}
		}
		if len(list) > 0 && !p.Eposta.Tanimli() {
			return errors.New("e-posta alıcısı var ama eposta.sunucu ve eposta.gonderen tanımlı değil")
		}
	}
	if err := p.SSO.Dogrula(); err != nil {
		return err
	}
	if err := p.compileCustom(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, g := range p.AgGecitleri {
		if g.Ad == "" || seen[g.Ad] || g.Ad == "bu" {
			return fmt.Errorf("ag_gecitleri: ad boş, yinelenen ya da ayrılmış (%q)", g.Ad)
		}
		seen[g.Ad] = true
		u, err := url.Parse(g.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return fmt.Errorf("ag_gecitleri %q: url http(s)://sunucu:port olmalı", g.Ad)
		}
		if g.AnahtarEnv == "" {
			return fmt.Errorf("ag_gecitleri %q: anahtar_env gerekli (uzak ağ geçidinin erişim anahtarı)", g.Ad)
		}
	}
	for name, t := range p.Hedefler {
		if a := t.APIType(); a != "openai" && a != "anthropic" {
			return fmt.Errorf("hedef %q: bilinmeyen api %q", name, a)
		}
	}
	for _, name := range []string{p.VarsayilanHedef, p.YerelHedef, p.AnthropicHedef, p.AnthropicYerelHedef} {
		if name == "" {
			continue
		}
		t, ok := p.Hedefler[name]
		if !ok {
			return fmt.Errorf("hedef %q tanımlı değil", name)
		}
		if t.URL == "" {
			return fmt.Errorf("hedef %q için url boş", name)
		}
	}
	return nil
}

// Decision is the outcome for one request.
type Decision struct {
	Block      bool
	Reason     string
	TargetName string
	Target     Target
	Warnings   []string
	mask       map[detect.Category]bool
}

// ShouldMask reports whether a finding must be replaced by a token.
func (d Decision) ShouldMask(f detect.Finding) bool { return d.mask[f.Category] }

// Action returns the configured action for a category.
func (p *Policy) Action(c detect.Category) Action {
	if a, ok := p.Kategoriler[c]; ok {
		return a
	}
	if c == detect.Enjeksiyon || c == detect.OzelNitelikli {
		return Uyar
	}
	return Maskele
}

// ToolMayRestore reports whether a tool call to name may receive real
// values in place of tokens. Entries match exactly; a trailing "*"
// matches a prefix ("mcp__crm__*"), and "*" alone allows every tool.
func (p *Policy) ToolMayRestore(name string) bool {
	if name == "" {
		return false
	}
	for _, pat := range p.AracGeriCozme.Izinli {
		if pre, ok := strings.CutSuffix(pat, "*"); ok {
			if strings.HasPrefix(name, pre) {
				return true
			}
		} else if pat == name {
			return true
		}
	}
	return false
}

// OpenAIRoute is used for /v1/chat/completions.
func (p *Policy) OpenAIRoute() Route { return Route{p.VarsayilanHedef, p.YerelHedef} }

// AnthropicRoute is used for /v1/messages.
func (p *Policy) AnthropicRoute() Route { return Route{p.AnthropicHedef, p.AnthropicYerelHedef} }

// Decide applies the policy for the OpenAI-compatible route.
func (p *Policy) Decide(fs []detect.Finding) Decision { return p.DecideRoute(fs, p.OpenAIRoute()) }

// DecideRoute applies the policy to all findings of a request. When the
// route has no local target, data that must stay local is blocked
// instead of being sent to the cloud.
func (p *Policy) DecideRoute(fs []detect.Finding, r Route) Decision {
	d := Decision{TargetName: r.Default, mask: map[detect.Category]bool{}}
	var blocked, local []string
	warn := map[string]bool{}
	for _, f := range fs {
		label := string(f.Kind)
		if f.Detail != "" && !f.Kind.Maskable() {
			label += ":" + f.Detail
		}
		switch p.Action(f.Category) {
		case Engelle:
			blocked = append(blocked, label)
		case Yerel:
			local = append(local, label)
		case Uyar:
			warn[label] = true
		case Maskele:
			d.mask[f.Category] = true
		}
	}
	for w := range warn {
		d.Warnings = append(d.Warnings, w)
	}
	sort.Strings(d.Warnings)
	if len(blocked) > 0 {
		d.Block = true
		d.Reason = "engellenen veri: " + strings.Join(uniq(blocked), ", ")
		return d
	}
	if len(local) > 0 && r.Local == "" {
		d.Block = true
		d.Reason = "yerel hedef tanımlı değil, buluta gönderilmedi: " + strings.Join(uniq(local), ", ")
		return d
	}
	if len(local) > 0 {
		d.TargetName = r.Local
		d.Reason = "yerel modele yönlendirildi: " + strings.Join(uniq(local), ", ")
		if !p.YereldeMaskele {
			d.mask = map[detect.Category]bool{}
		}
	}
	d.Target = p.Hedefler[d.TargetName]
	return d
}

func uniq(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
