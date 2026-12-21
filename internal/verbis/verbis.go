// Package verbis builds the Kurumsal edition's VERBİS export package:
// what the gateway saw and did, arranged the way a data controller fills
// in its VERBİS (Veri Sorumluları Sicil Bilgi Sistemi) record: personal
// data categories, recipients and transfers abroad, and the technical
// measures in place. It is evidence and a draft, not a filing: the data
// controller chooses what to enter in VERBİS.
//
// The package holds counts, data kinds and settings only; like the audit
// log it never contains a value or a fingerprint.
package verbis

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
)

// Girdi is what the package is built from.
type Girdi struct {
	AuditPath string
	AuditKey  []byte
	Policy    *policy.Policy
	Bas, Son  time.Time // [Bas, Son); sıfır: sınırsız
	Now       time.Time
	Surum     string
	Musteri   string // lisanstaki kurum adı
	// Ortam: ağ geçidinin çalışma ayarları (tedbir kanıtı).
	KullanicilarAcik bool
	ErisimAnahtari   bool
	TLS              *bool // nil: bilinmiyor (komut satırından üretildi)
	OzelKurallarAcik bool
}

// Kategori is one VERBİS personal data category.
type Kategori struct {
	Ad            string   `json:"verbis_kategorisi"`
	OzelNitelikli bool     `json:"ozel_nitelikli"`
	Turler        []string `json:"kalkan_turleri"`
	Toplam        int      `json:"toplam"`
	Maskelenen    int      `json:"maskelenen"`
	Engellenen    int      `json:"engellenen"`
	YereleGiden   int      `json:"yerel_modele_giden"`
	BulutaAcik    int      `json:"buluta_maskesiz_giden"`
}

// Aktarim is one recipient: a model target the gateway forwarded to.
type Aktarim struct {
	Hedef        string         `json:"hedef"`
	Tur          string         `json:"tur"` // bulut | yerel | mcp
	Sunucu       string         `json:"sunucu,omitempty"`
	Saglayici    string         `json:"saglayici,omitempty"`
	Ulke         string         `json:"ulke_tahmini,omitempty"`
	AliciGrubu   string         `json:"alici_grubu"`
	Istek        int            `json:"istek"`
	Maskesiz     map[string]int `json:"maskesiz_giden_kategoriler,omitempty"`
	MaskeliGiden int            `json:"maskelenerek_giden"`
}

// Tedbir is one technical or administrative measure with its evidence.
type Tedbir struct {
	Tedbir string `json:"tedbir"`
	Durum  string `json:"durum"` // var | yok | kısmen
	Kanit  string `json:"kanit"`
}

// Paket is the whole export.
type Paket struct {
	Uretildi    time.Time  `json:"uretildi"`
	Bas         time.Time  `json:"donem_bas,omitzero"`
	Son         time.Time  `json:"donem_son,omitzero"`
	Surum       string     `json:"kalkan_surum"`
	Musteri     string     `json:"kurum,omitempty"`
	Istek       int        `json:"istek"`
	Zincir      string     `json:"denetim_zinciri"`
	Kategoriler []Kategori `json:"veri_kategorileri"`
	Aktarimlar  []Aktarim  `json:"alicilar_ve_aktarimlar"`
	Tedbirler   []Tedbir   `json:"teknik_ve_idari_tedbirler"`
	Not         string     `json:"not"`

	rapor *audit.Report
}

// Not is the disclaimer carried by every output.
const Not = "Bu paket VERBİS kaydına yardımcı olmak için KVKK Kalkanı'nın gördüğü ve yaptığı işlemlerden üretilmiştir; " +
	"bir başvuru ya da hukuki görüş değildir. VERBİS'e hangi bilginin girileceğine veri sorumlusu karar verir. " +
	"Kategori eşlemeleri ve ülke tahminleri öneridir. Paket kişisel verinin kendisini içermez."

// kategoriOf maps a Kalkan finding to a VERBİS category.
func kategoriOf(tur, kategori, ayrinti string) (string, bool, bool) {
	switch tur {
	case "TCKN", "VKN", "KISI":
		return "Kimlik", false, true
	case "TELEFON", "EPOSTA", "ADRES":
		return "İletişim", false, true
	case "IBAN", "KART":
		return "Finans", false, true
	case "OZEL":
		ad, ok := map[string]string{
			"saglik":     "Sağlık Bilgileri",
			"din_inanc":  "Felsefi İnanç, Din, Mezhep ve Diğer İnançlar",
			"siyasi":     "Siyasi Düşünce",
			"cinsel":     "Cinsel Hayat",
			"ceza":       "Ceza Mahkûmiyeti ve Güvenlik Tedbirleri",
			"biyometrik": "Biyometrik Veri",
			"genetik":    "Genetik Veri",
		}[ayrinti]
		if !ok {
			ad = "Özel nitelikli – diğer"
		}
		return ad, true, true
	case "SIR", "ENJEKSIYON":
		return "", false, false
	}
	switch kategori {
	case "kisisel":
		return "Diğer (kurum tanımlı: " + tur + ")", false, true
	case "ozel_nitelikli":
		return "Özel nitelikli – diğer (kurum tanımlı: " + tur + ")", true, true
	}
	return "", false, false
}

// saglayici guesses the provider and its country from a target's host.
func saglayici(host string) (string, string) {
	h := strings.ToLower(host)
	for _, k := range []struct{ suffix, ad, ulke string }{
		{"api.openai.com", "OpenAI", "ABD"},
		{"api.anthropic.com", "Anthropic", "ABD"},
		{"generativelanguage.googleapis.com", "Google", "ABD"},
		{"api.mistral.ai", "Mistral AI", "Fransa"},
		{"openai.azure.com", "Microsoft Azure OpenAI", "bölgeye göre (Azure kaynağının bölgesi)"},
		{"api.deepseek.com", "DeepSeek", "Çin"},
		{"api.groq.com", "Groq", "ABD"},
		{"openrouter.ai", "OpenRouter", "ABD"},
	} {
		if h == k.suffix || strings.HasSuffix(h, "."+k.suffix) {
			return k.ad, k.ulke
		}
	}
	if h == "localhost" || strings.HasPrefix(h, "127.") || h == "::1" {
		return "kurum içi", "Türkiye (kurum içi)"
	}
	return "", ""
}

// Olustur builds the package.
func Olustur(g Girdi) (*Paket, error) {
	p := g.Policy
	if g.Now.IsZero() {
		g.Now = time.Now()
	}
	o := audit.ReportOptions{From: g.Bas, To: g.Son, Now: g.Now, Key: g.AuditKey, Targets: map[string]string{}}
	for n, t := range p.Hedefler {
		o.Targets[n] = t.Tur
	}
	rep, err := audit.BuildReport(g.AuditPath, o)
	if err != nil {
		return nil, err
	}
	recs, err := audit.Records(g.AuditPath)
	if err != nil {
		return nil, err
	}
	pk := &Paket{Uretildi: g.Now, Bas: g.Bas, Son: g.Son, Surum: g.Surum, Musteri: g.Musteri, Not: Not, rapor: rep}
	pk.Zincir = "sağlam"
	if !rep.Zincir.Saglam {
		pk.Zincir = "sorunlu: " + rep.Zincir.Hata
	}

	kats := map[string]*Kategori{}
	akt := map[string]*Aktarim{}
	for _, r := range recs {
		if r.Eylem == audit.PolicyChange || r.Eylem == audit.Recovery {
			continue
		}
		if (!g.Bas.IsZero() && r.Zaman.Before(g.Bas)) || (!g.Son.IsZero() && !r.Zaman.Before(g.Son)) {
			continue
		}
		pk.Istek++
		kind := o.TargetKind(r.Hedef)
		blocked := r.Eylem == "engellendi"
		var a *Aktarim // engellenen istek hedefe gitmedi: alıcı sayılmaz
		if !blocked {
			a = akt[r.Hedef]
		}
		if a == nil && !blocked {
			a = &Aktarim{Hedef: r.Hedef, Tur: kind, Maskesiz: map[string]int{}}
			if t, ok := p.Hedefler[r.Hedef]; ok {
				if u, err := url.Parse(t.URL); err == nil {
					a.Sunucu = u.Hostname()
					a.Saglayici, a.Ulke = saglayici(a.Sunucu)
				}
			}
			switch kind {
			case "bulut":
				a.AliciGrubu = "Yapay zekâ hizmet sağlayıcısı (bulut, veri işleyen)"
			case "yerel":
				a.AliciGrubu = "Kurum içi yapay zekâ modeli (aktarım yok)"
			case "mcp":
				a.AliciGrubu = "MCP aracı (kurum içi ya da dış hizmet; aracı kontrol edin)"
			default:
				a.AliciGrubu = "Bilinmiyor (politikada tanımlı olmayan hedef)"
			}
			akt[r.Hedef] = a
		}
		if a != nil {
			a.Istek++
		}
		for _, f := range r.Bulgular {
			ad, ozel, ok := kategoriOf(f.Tur, f.Kategori, f.Ayrinti)
			if !ok {
				continue
			}
			k := kats[ad]
			if k == nil {
				k = &Kategori{Ad: ad, OzelNitelikli: ozel}
				kats[ad] = k
			}
			if !containsStr(k.Turler, f.Tur) {
				k.Turler = append(k.Turler, f.Tur)
			}
			k.Toplam++
			switch {
			case blocked:
				k.Engellenen++
			case f.Maskelendi:
				k.Maskelenen++
				if a != nil {
					a.MaskeliGiden++
				}
			case kind == "yerel":
				k.YereleGiden++
			case kind == "bulut":
				k.BulutaAcik++
				a.Maskesiz[ad]++
			}
		}
	}
	for _, k := range kats {
		sort.Strings(k.Turler)
		pk.Kategoriler = append(pk.Kategoriler, *k)
	}
	sort.Slice(pk.Kategoriler, func(i, j int) bool {
		a, b := pk.Kategoriler[i], pk.Kategoriler[j]
		if a.OzelNitelikli != b.OzelNitelikli {
			return !a.OzelNitelikli
		}
		return a.Toplam > b.Toplam
	})
	for _, a := range akt {
		pk.Aktarimlar = append(pk.Aktarimlar, *a)
	}
	sort.Slice(pk.Aktarimlar, func(i, j int) bool { return pk.Aktarimlar[i].Istek > pk.Aktarimlar[j].Istek })
	pk.Tedbirler = tedbirler(g, rep)
	return pk, nil
}

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func durum(b bool) string {
	if b {
		return "var"
	}
	return "yok"
}

func tedbirler(g Girdi, rep *audit.Report) []Tedbir {
	p := g.Policy
	act := func(c string) string { return string(p.Action(detect.Category(c))) }
	mask := act("kisisel") == "maskele" || act("ozel_nitelikli") == "maskele"
	var out []Tedbir
	out = append(out,
		Tedbir{"Kişisel veriler yapay zekâ modellerine gönderilmeden önce maskelenmektedir (veri en aza indirme, takma adlandırma)", durum(mask),
			fmt.Sprintf("kategoriler: kisisel=%s, ozel_nitelikli=%s; dönemde kişisel verinin %s'i maskelendi", act("kisisel"), act("ozel_nitelikli"), rep.Oran())},
		Tedbir{"Veri kaybı önleme (DLP): kişisel veri, sır ve özel nitelikli veri içeren istekler denetlenmekte, gerektiğinde engellenmekte ya da kurum içi modele yönlendirilmektedir", "var",
			fmt.Sprintf("sir=%s, ozel_nitelikli=%s, yerel_hedef=%q", act("sir"), act("ozel_nitelikli"), p.YerelHedef)},
		Tedbir{"İşlem kayıtları (log) kullanıcı müdahalesi olmadan, değiştirilemez biçimde tutulmaktadır", durum(p.Denetim.Dosya != ""),
			"HMAC zincirli denetim kaydı; zincir: " + map[bool]string{true: "sağlam", false: "sorunlu"}[rep.Zincir.Saglam] + "; kayıtta değer değil yalnız tür ve parmak izi"},
	)
	if p.Denetim.Dosya != "" {
		out[len(out)-1].Kanit += fmt.Sprintf("; doğrulanan kayıt: %d", rep.Zincir.Dogrulanan)
	}
	out = append(out,
		Tedbir{"Maskeleme eşleşmeleri şifreli saklanmaktadır", map[bool]string{true: "var", false: "kısmen"}[p.Kasa.Dosya != ""],
			map[bool]string{true: "kasa diskte AES-256-GCM ile şifreli", false: "kasa yalnız bellekte; diske yazılmıyor"}[p.Kasa.Dosya != ""]},
		Tedbir{"Kullanıcı hesap yönetimi ve yetki kontrolü (yönetici / izleyici rolleri)", durum(g.KullanicilarAcik),
			map[bool]string{true: "panel kullanıcıları ve roller açık; politika değişiklikleri kullanıcı adıyla kaydediliyor", false: "panel kullanıcıları tanımlı değil"}[g.KullanicilarAcik]},
		Tedbir{"Ağ geçidine erişim yetkilendirilmiştir", durum(g.ErisimAnahtari), "KALKAN_ERISIM_ANAHTARI " + map[bool]string{true: "tanımlı", false: "tanımlı değil"}[g.ErisimAnahtari]},
		tlsTedbir(g.TLS, p),
		Tedbir{"Prompt injection (yapay zekâya yönelik komut enjeksiyonu) girişimleri tespit edilip kaydedilmektedir", "var",
			"enjeksiyon=" + act("enjeksiyon")},
	)
	if len(p.OzelKurallar) > 0 {
		out = append(out, Tedbir{"Kuruma özel veriler (müşteri numarası, proje adı vb.) için ek tespit kuralları uygulanmaktadır", durum(g.OzelKurallarAcik),
			fmt.Sprintf("%d özel kural", len(p.OzelKurallar))})
	}
	if len(rep.Politika) > 0 {
		out = append(out, Tedbir{"Politika değişiklikleri kayıt altındadır", "var", fmt.Sprintf("dönemde %d değişiklik denetim kaydında", len(rep.Politika))})
	}
	return out
}

func tlsTedbir(on *bool, p *policy.Policy) Tedbir {
	t := Tedbir{Tedbir: "İletişim şifrelenmektedir (TLS)"}
	cloudHTTPS := true
	for _, h := range p.Hedefler {
		if h.Tur == "bulut" && !strings.HasPrefix(h.URL, "https://") {
			cloudHTTPS = false
		}
	}
	hedef := map[bool]string{true: "bulut hedeflerine HTTPS", false: "HTTPS olmayan bulut hedefi var"}[cloudHTTPS]
	switch {
	case on == nil:
		t.Durum, t.Kanit = "kısmen", hedef+"; ağ geçidinin kendi TLS durumu komut satırından bilinemiyor (panelden indirilen pakette yazar)"
	case *on && cloudHTTPS:
		t.Durum, t.Kanit = "var", "ağ geçidi HTTPS ile dinliyor; "+hedef
	case *on:
		t.Durum, t.Kanit = "kısmen", "ağ geçidi HTTPS ile dinliyor; "+hedef
	default:
		t.Durum, t.Kanit = "kısmen", "ağ geçidi HTTP dinliyor (yalnız yerel erişim önerilir); "+hedef
	}
	return t
}

// Yaz writes the package as a zip: ozet.html, three CSV files, the JSON
// and the audit report for the same period.
func (pk *Paket) Yaz(w io.Writer) error {
	z := zip.NewWriter(w)
	add := func(name string, f func(io.Writer) error) error {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: pk.Uretildi}
		fw, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		return f(fw)
	}
	steps := []struct {
		name string
		f    func(io.Writer) error
	}{
		{"verbis-ozet.html", pk.HTML},
		{"veri-kategorileri.csv", pk.kategoriCSV},
		{"alicilar-ve-aktarimlar.csv", pk.aktarimCSV},
		{"teknik-ve-idari-tedbirler.csv", pk.tedbirCSV},
		{"verbis.json", func(w io.Writer) error {
			e := json.NewEncoder(w)
			e.SetIndent("", "  ")
			return e.Encode(pk)
		}},
		{"denetim-raporu.html", pk.rapor.HTML},
	}
	for _, s := range steps {
		if err := add(s.name, s.f); err != nil {
			return err
		}
	}
	return z.Close()
}

func writeCSV(w io.Writer, rows [][]string) error {
	io.WriteString(w, "\ufeff") // Excel UTF-8'i tanısın
	c := csv.NewWriter(w)
	c.Comma = ';'
	if err := c.WriteAll(rows); err != nil {
		return err
	}
	c.Flush()
	return c.Error()
}

func itoa(n int) string { return fmt.Sprint(n) }

func (pk *Paket) kategoriCSV(w io.Writer) error {
	rows := [][]string{{"VERBİS veri kategorisi", "Özel nitelikli", "Kalkan türleri", "Bulunan", "Maskelenen", "Engellenen", "Yerel modele giden", "Buluta maskesiz giden"}}
	for _, k := range pk.Kategoriler {
		rows = append(rows, []string{k.Ad, map[bool]string{true: "evet", false: "hayır"}[k.OzelNitelikli], strings.Join(k.Turler, ", "),
			itoa(k.Toplam), itoa(k.Maskelenen), itoa(k.Engellenen), itoa(k.YereleGiden), itoa(k.BulutaAcik)})
	}
	return writeCSV(w, rows)
}

func (pk *Paket) aktarimCSV(w io.Writer) error {
	rows := [][]string{{"Hedef", "Tür", "Sunucu", "Sağlayıcı", "Ülke (tahmini)", "Alıcı grubu", "İstek", "Maskelenerek giden", "Maskesiz giden kategoriler"}}
	for _, a := range pk.Aktarimlar {
		rows = append(rows, []string{a.Hedef, a.Tur, a.Sunucu, a.Saglayici, a.Ulke, a.AliciGrubu, itoa(a.Istek), itoa(a.MaskeliGiden), a.maskesizYazi()})
	}
	return writeCSV(w, rows)
}

func (a Aktarim) maskesizYazi() string {
	var parts []string
	for k, n := range a.Maskesiz {
		parts = append(parts, fmt.Sprintf("%s: %d", k, n))
	}
	sort.Strings(parts)
	return strings.Join(parts, "; ")
}

func (pk *Paket) tedbirCSV(w io.Writer) error {
	rows := [][]string{{"Tedbir (öneri ifade)", "Durum", "Kanıt"}}
	for _, t := range pk.Tedbirler {
		rows = append(rows, []string{t.Tedbir, t.Durum, t.Kanit})
	}
	return writeCSV(w, rows)
}

var page = template.Must(template.New("v").Funcs(template.FuncMap{
	"tarih": func(t time.Time) string {
		if t.IsZero() {
			return "—"
		}
		return t.Format("02.01.2006")
	},
	"maskesiz": func(a Aktarim) string { return a.maskesizYazi() },
}).Parse(`<!DOCTYPE html>
<html lang="tr"><head><meta charset="utf-8"><title>VERBİS dışa aktarım paketi</title>
<style>
body{font:14px/1.5 system-ui,sans-serif;color:#1a1a1a;max-width:1000px;margin:32px auto;padding:0 20px}
h1{font-size:22px;margin:0 0 4px} h2{font-size:16px;margin:28px 0 8px}
table{border-collapse:collapse;width:100%;font-size:13px} th,td{border-bottom:1px solid #ddd;padding:6px 8px;text-align:left;vertical-align:top}
th{background:#f4f4f2} td.n{text-align:right;font-variant-numeric:tabular-nums} .bad{color:#b3261e;font-weight:600}
.not{background:#fff8e1;border:1px solid #f0d98a;padding:10px 12px;border-radius:6px;font-size:13px} .muted{color:#666}
@media print{body{margin:0}}
</style></head><body>
<h1>VERBİS dışa aktarım paketi</h1>
<p class="muted">{{if .Musteri}}{{.Musteri}} · {{end}}Dönem: {{tarih .Bas}} – {{tarih .Son}} · Üretildi: {{.Uretildi.Format "02.01.2006 15:04"}} · KVKK Kalkanı {{.Surum}} · {{.Istek}} istek · denetim zinciri {{.Zincir}}</p>
<p class="not">{{.Not}}</p>

<h2>1. Kişisel veri kategorileri</h2>
<p class="muted">Çalışanların yapay zekâ araçlarına yazdığı metinlerde görülen kişisel veriler. VERBİS'te "veri kategorileri" bölümüne karşılık gelir.</p>
<table><tr><th>VERBİS kategorisi</th><th>Kalkan türleri</th><th>Bulunan</th><th>Maskelenen</th><th>Engellenen</th><th>Yerel modele</th><th>Buluta maskesiz</th></tr>
{{range .Kategoriler}}<tr><td>{{.Ad}}{{if .OzelNitelikli}} <b>(özel nitelikli)</b>{{end}}</td><td>{{range $i, $t := .Turler}}{{if $i}}, {{end}}{{$t}}{{end}}</td>
<td class="n">{{.Toplam}}</td><td class="n">{{.Maskelenen}}</td><td class="n">{{.Engellenen}}</td><td class="n">{{.YereleGiden}}</td><td class="n{{if .BulutaAcik}} bad{{end}}">{{.BulutaAcik}}</td></tr>
{{else}}<tr><td colspan="7">Dönemde kişisel veri görülmedi.</td></tr>{{end}}</table>

<h2>2. Alıcılar ve yurt dışına aktarım</h2>
<p class="muted">İsteklerin iletildiği modeller. Bulut sağlayıcısı yurt dışındaysa maskesiz giden kişisel veri KVKK md. 9 kapsamında aktarımdır; dayanağını (standart sözleşme, bağlayıcı şirket kuralları vb.) siz belirleyin. Ülke, sunucu adından tahmindir.</p>
<table><tr><th>Hedef</th><th>Alıcı grubu</th><th>Sağlayıcı / ülke</th><th>İstek</th><th>Maskeli giden</th><th>Maskesiz giden</th></tr>
{{range .Aktarimlar}}<tr><td>{{.Hedef}}<div class="muted">{{.Sunucu}}</div></td><td>{{.AliciGrubu}}</td><td>{{.Saglayici}}{{if .Ulke}} · {{.Ulke}}{{end}}</td>
<td class="n">{{.Istek}}</td><td class="n">{{.MaskeliGiden}}</td><td{{if .Maskesiz}} class="bad"{{end}}>{{with maskesiz .}}{{.}}{{else}}yok{{end}}</td></tr>
{{else}}<tr><td colspan="6">Dönemde iletilen istek yok.</td></tr>{{end}}</table>

<h2>3. Teknik ve idari tedbirler</h2>
<p class="muted">Ağ geçidinin ayarlarından çıkarılmıştır. İfadeler öneridir; VERBİS'teki karşılığını siz seçin.</p>
<table><tr><th>Tedbir</th><th>Durum</th><th>Kanıt</th></tr>
{{range .Tedbirler}}<tr><td>{{.Tedbir}}</td><td>{{.Durum}}</td><td class="muted">{{.Kanit}}</td></tr>{{end}}</table>

<h2>4. Ekler</h2>
<p>Pakette ayrıca: <code>veri-kategorileri.csv</code>, <code>alicilar-ve-aktarimlar.csv</code>, <code>teknik-ve-idari-tedbirler.csv</code> (Excel), <code>verbis.json</code> (makine okunur) ve aynı dönemin <code>denetim-raporu.html</code> dosyası.</p>
</body></html>
`))

// HTML writes the printable summary.
func (pk *Paket) HTML(w io.Writer) error {
	var b bytes.Buffer
	if err := page.Execute(&b, pk); err != nil {
		return err
	}
	_, err := w.Write(b.Bytes())
	return err
}
