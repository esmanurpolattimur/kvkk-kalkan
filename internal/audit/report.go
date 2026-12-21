package audit

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"html/template"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ReportOptions narrows and labels a report.
type ReportOptions struct {
	From, To time.Time         // [From, To); zero means unbounded
	Targets  map[string]string // target name -> "bulut" | "yerel" (from the policy)
	Now      time.Time
	Key      []byte // denetim anahtarı: zinciri doğrulamak için gerekli
}

// PolicyChange is the action recorded when the policy is changed at
// run time (from the panel); such records are not requests.
const PolicyChange = "politika_degisti"

// PolicyEvent is one policy change in the period.
type PolicyEvent struct {
	Zaman    time.Time
	Aciklama string
}

// Count is one labelled number in a report table.
type Count struct {
	Ad   string
	Sayi int
}

// KindRow summarises one kind of personal data.
type KindRow struct {
	Tur, Kategori                              string
	Toplam, Maskelenen, BulutaAcik, YereleAcik int
	Engellenen, MCP                            int
	FarkliDeger                                int
}

// DayRow is the activity of one day, in the time zone of ReportOptions.Now.
type DayRow struct {
	Gun                                  string
	Istek, Bulgu, Maskelenen, Engellenen int
}

// Report is the KVKK audit summary of a log. It never contains raw
// personal data: the log itself only holds HMAC fingerprints.
type Report struct {
	Dosya                string
	Uretildi             time.Time
	Bas, Son             time.Time
	Zincir               ChainStatus
	Kayit                int // records in the period
	Oturum               int
	Eylemler, Hedefler   []Count
	Turler               []KindRow
	Uyarilar, Engeller   []Count
	Gunler               []DayRow
	BulutaAcikToplam     int
	OzelNitelikliBulutta int
	Bulgu, Maskelenen    int
	// Kişisel ve özel nitelikli veri: engellenmeyen bulgular ve bunlardan maskelenenler.
	KisiselIletilen, KisiselMaskelenen int
	Politika                           []PolicyEvent // dönemdeki politika değişiklikleri
	records                            []Record
	opts                               ReportOptions
}

// ChainStatus is the result of verifying the whole log (not only the period).
type ChainStatus struct {
	Saglam     bool
	Dogrulanan int
	Toplam     int
	Hata       string
}

// TargetKind classifies a record's target as bulut, yerel or mcp.
func (o ReportOptions) TargetKind(hedef string) string {
	if strings.HasPrefix(hedef, "mcp:") {
		return "mcp"
	}
	if k, ok := o.Targets[hedef]; ok && k != "" {
		return k
	}
	return "bilinmiyor"
}

// BuildReport reads, verifies and summarises the log at path.
func BuildReport(path string, o ReportOptions) (*Report, error) {
	all, err := readAll(path)
	if err != nil {
		return nil, err
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	r := &Report{Dosya: path, Uretildi: o.Now, opts: o}
	n, verr := Verify(path, o.Key)
	r.Zincir = ChainStatus{Saglam: verr == nil, Dogrulanan: n, Toplam: len(all)}
	if verr != nil {
		r.Zincir.Hata = verr.Error()
	}

	acts, tgts, warns, blocks := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	kinds := map[string]*KindRow{}
	distinct := map[string]map[string]bool{}
	days := map[string]*DayRow{}
	sessions := map[string]bool{}
	for _, rec := range all {
		if !o.From.IsZero() && rec.Zaman.Before(o.From) || !o.To.IsZero() && !rec.Zaman.Before(o.To) {
			continue
		}
		r.records = append(r.records, rec)
		if rec.Eylem == Recovery {
			continue
		}
		if rec.Eylem == PolicyChange {
			r.Politika = append(r.Politika, PolicyEvent{rec.Zaman, rec.Gerekce})
			continue
		}
		r.Kayit++
		if r.Bas.IsZero() || rec.Zaman.Before(r.Bas) {
			r.Bas = rec.Zaman
		}
		if rec.Zaman.After(r.Son) {
			r.Son = rec.Zaman
		}
		if rec.Oturum != "" {
			sessions[rec.Oturum] = true
		}
		acts[rec.Eylem]++
		tgts[rec.Hedef]++
		for _, w := range rec.Uyarilar {
			warns[w]++
		}
		blocked := rec.Eylem == "engellendi"
		if blocked {
			blocks[cmp.Or(rec.Gerekce, "(gerekçe yok)")]++
		}
		day := rec.Zaman.In(o.Now.Location()).Format("2006-01-02")
		d := days[day]
		if d == nil {
			d = &DayRow{Gun: day}
			days[day] = d
		}
		d.Istek++
		if blocked {
			d.Engellenen++
		}
		tk := o.TargetKind(rec.Hedef)
		for _, f := range rec.Bulgular {
			k := kinds[f.Tur]
			if k == nil {
				k = &KindRow{Tur: f.Tur, Kategori: f.Kategori}
				kinds[f.Tur] = k
				distinct[f.Tur] = map[string]bool{}
			}
			k.Toplam++
			r.Bulgu++
			d.Bulgu++
			if f.ParmakIzi != "" {
				distinct[f.Tur][f.ParmakIzi] = true
			}
			if personal := f.Kategori == "kisisel" || f.Kategori == "ozel_nitelikli"; personal && !blocked {
				r.KisiselIletilen++
				if f.Maskelendi {
					r.KisiselMaskelenen++
				}
			}
			switch {
			case blocked:
				k.Engellenen++
			case tk == "mcp":
				k.MCP++
				if f.Maskelendi {
					k.Maskelenen++
					r.Maskelenen++
					d.Maskelenen++
				}
			case f.Maskelendi:
				k.Maskelenen++
				r.Maskelenen++
				d.Maskelenen++
			case tk == "yerel":
				k.YereleAcik++
			default: // bulut veya sınıflandırılamayan hedef: en kötüsünü varsay
				k.BulutaAcik++
				if f.Kategori == "kisisel" || f.Kategori == "ozel_nitelikli" {
					r.BulutaAcikToplam++
				}
				if f.Kategori == "ozel_nitelikli" {
					r.OzelNitelikliBulutta++
				}
			}
		}
	}
	r.Oturum = len(sessions)
	r.Eylemler, r.Hedefler = sorted(acts), sorted(tgts)
	r.Uyarilar, r.Engeller = sorted(warns), sorted(blocks)
	for t, k := range kinds {
		k.FarkliDeger = len(distinct[t])
		r.Turler = append(r.Turler, *k)
	}
	slices.SortFunc(r.Turler, func(a, b KindRow) int { return cmp.Or(b.Toplam-a.Toplam, strings.Compare(a.Tur, b.Tur)) })
	for _, k := range slices.Sorted(maps.Keys(days)) {
		r.Gunler = append(r.Gunler, *days[k])
	}
	return r, nil
}

func sorted(m map[string]int) []Count {
	out := make([]Count, 0, len(m))
	for k, v := range m {
		out = append(out, Count{k, v})
	}
	slices.SortFunc(out, func(a, b Count) int { return cmp.Or(b.Sayi-a.Sayi, strings.Compare(a.Ad, b.Ad)) })
	return out
}

func (r *Report) period() string {
	if r.Kayit == 0 {
		return "kayıt yok"
	}
	f := "2006-01-02 15:04"
	return r.Bas.In(r.Uretildi.Location()).Format(f) + " – " + r.Son.In(r.Uretildi.Location()).Format(f)
}

func pct(a, b int) string {
	if b == 0 {
		return "–"
	}
	return strconv.FormatFloat(100*float64(a)/float64(b), 'f', 1, 64) + "%"
}

// Oran is the share of forwarded personal data that was masked.
func (r *Report) Oran() string { return pct(r.KisiselMaskelenen, r.KisiselIletilen) }

// Findings lists the points an auditor should look at first.
func (r *Report) Findings() []string {
	var out []string
	if !r.Zincir.Saglam {
		out = append(out, "Denetim zinciri bozuk: "+r.Zincir.Hata+". Kayıtlar değiştirilmiş veya silinmiş olabilir.")
	}
	if r.OzelNitelikliBulutta > 0 {
		out = append(out, fmt.Sprintf("%d özel nitelikli veri bulut hedefine maskelenmeden gitti (KVKK md. 6).", r.OzelNitelikliBulutta))
	}
	if n := r.BulutaAcikToplam - r.OzelNitelikliBulutta; n > 0 {
		out = append(out, fmt.Sprintf("%d kişisel veri bulut hedefine maskelenmeden gitti; politikadaki \"izin\" kararlarını gözden geçirin.", n))
	}
	for _, h := range r.Hedefler {
		if r.opts.TargetKind(h.Ad) == "bilinmiyor" {
			out = append(out, fmt.Sprintf("\"%s\" hedefi politikada yok; raporda bulut sayıldı.", h.Ad))
		}
	}
	if len(out) == 0 {
		out = append(out, "Bulut hedeflerine maskelenmemiş kişisel veri gitmedi ve zincir sağlam.")
	}
	if n := len(r.Politika); n > 0 {
		out = append(out, fmt.Sprintf("Dönemde politika %d kez değiştirildi; ayrıntılar \"Politika değişiklikleri\" bölümünde.", n))
	}
	return out
}

// Markdown writes the report as Markdown.
func (r *Report) Markdown(w io.Writer) error {
	b := &strings.Builder{}
	p := func(f string, a ...any) { fmt.Fprintf(b, f, a...) }
	p("# KVKK Kalkanı denetim raporu\n\n")
	p("| | |\n|---|---|\n")
	p("| Kayıt dosyası | `%s` |\n| Dönem | %s |\n| Üretildi | %s |\n", r.Dosya, r.period(), r.Uretildi.Format("2006-01-02 15:04"))
	zs := "✔ sağlam"
	if !r.Zincir.Saglam {
		zs = "✘ BOZUK: " + r.Zincir.Hata
	}
	p("| Hash zinciri | %s (%d / %d kayıt doğrulandı) |\n", zs, r.Zincir.Dogrulanan, r.Zincir.Toplam)
	p("| İstek / oturum | %d / %d |\n", r.Kayit, r.Oturum)
	p("| Bulgu (tümü) | %d |\n", r.Bulgu)
	p("| İletilen kişisel veri / maskelenen | %d / %d (%s) |\n\n", r.KisiselIletilen, r.KisiselMaskelenen, r.Oran())
	p("## Öne çıkanlar\n\n")
	for _, f := range r.Findings() {
		p("- %s\n", f)
	}
	p("\n## Veri türleri\n\n| Tür | Kategori | Bulgu | Farklı değer | Maskelenen | Engellenen | Yerele açık | Buluta açık | MCP sonucu |\n|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, k := range r.Turler {
		p("| %s | %s | %d | %d | %d | %d | %d | %d | %d |\n", k.Tur, k.Kategori, k.Toplam, k.FarkliDeger, k.Maskelenen, k.Engellenen, k.YereleAcik, k.BulutaAcik, k.MCP)
	}
	table := func(title, col string, cs []Count) {
		if len(cs) == 0 {
			return
		}
		p("\n## %s\n\n| %s | Sayı |\n|---|---:|\n", title, col)
		for _, c := range cs {
			p("| %s | %d |\n", c.Ad, c.Sayi)
		}
	}
	table("Eylemler", "Eylem", r.Eylemler)
	hs := make([]Count, len(r.Hedefler))
	for i, h := range r.Hedefler {
		hs[i] = Count{h.Ad + " (" + r.opts.TargetKind(h.Ad) + ")", h.Sayi}
	}
	table("Hedefler", "Hedef", hs)
	table("Engelleme gerekçeleri", "Gerekçe", r.Engeller)
	table("Uyarılar", "Uyarı", r.Uyarilar)
	p("\n## Günlük\n\n| Gün | İstek | Bulgu | Maskelenen | Engellenen |\n|---|---:|---:|---:|---:|\n")
	for _, d := range r.Gunler {
		p("| %s | %d | %d | %d | %d |\n", d.Gun, d.Istek, d.Bulgu, d.Maskelenen, d.Engellenen)
	}
	if len(r.Politika) > 0 {
		p("\n## Politika değişiklikleri\n\n| Zaman | Değişiklik |\n|---|---|\n")
		for _, e := range r.Politika {
			p("| %s | %s |\n", e.Zaman.In(r.Uretildi.Location()).Format("2006-01-02 15:04:05"), e.Aciklama)
		}
	}
	p("\n---\nRapor ham kişisel veri içermez: kayıtta değerler yalnızca HMAC parmak izi olarak tutulur. ")
	p("Belirli bir değeri aramak için: `kalkan denetim ara <değer>`.\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// CSV writes one row per finding (and one per record without findings),
// with a UTF-8 BOM and ';' so that Excel in Turkish opens it directly.
func (r *Report) CSV(w io.Writer) error {
	if _, err := io.WriteString(w, "\xef\xbb\xbf"); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	cw.Comma = ';'
	cw.Write([]string{"zaman", "istek_id", "oturum", "hedef", "hedef_turu", "eylem", "gerekce", "uyarilar",
		"tur", "kategori", "ayrinti", "maskelendi", "parmak_izi"})
	for _, rec := range r.records {
		base := []string{rec.Zaman.In(r.Uretildi.Location()).Format(time.RFC3339), rec.IstekID, rec.Oturum, rec.Hedef,
			r.opts.TargetKind(rec.Hedef), rec.Eylem, rec.Gerekce, strings.Join(rec.Uyarilar, " | ")}
		if len(rec.Bulgular) == 0 {
			cw.Write(append(base, "", "", "", "", ""))
			continue
		}
		for _, f := range rec.Bulgular {
			cw.Write(append(slices.Clone(base), f.Tur, f.Kategori, f.Ayrinti, yesNo(f.Maskelendi), f.ParmakIzi))
		}
	}
	cw.Flush()
	return cw.Error()
}

func yesNo(b bool) string {
	if b {
		return "evet"
	}
	return "hayir"
}

// HTML writes a self-contained, printable page (print it to PDF from a browser).
func (r *Report) HTML(w io.Writer) error {
	type hedef struct {
		Ad, Tur string
		Sayi    int
	}
	type olay struct{ Zaman, Aciklama string }
	var pol []olay
	for _, e := range r.Politika {
		pol = append(pol, olay{e.Zaman.In(r.Uretildi.Location()).Format("2006-01-02 15:04:05"), e.Aciklama})
	}
	var hs []hedef
	for _, h := range r.Hedefler {
		hs = append(hs, hedef{h.Ad, r.opts.TargetKind(h.Ad), h.Sayi})
	}
	return htmlTmpl.Execute(w, map[string]any{
		"R": r, "Donem": r.period(), "Oran": r.Oran(), "Bulgular": r.Findings(), "Hedefler": hs,
		"Temiz": r.Zincir.Saglam && r.BulutaAcikToplam == 0, "Politika": pol,
	})
}

var htmlTmpl = template.Must(template.New("rapor").Parse(`<!DOCTYPE html>
<html lang="tr"><head><meta charset="utf-8"><title>KVKK Kalkanı denetim raporu</title>
<style>
body{font:14px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif;color:#0f172a;max-width:960px;margin:32px auto;padding:0 24px}
h1{font-size:22px;margin:0 0 4px}h2{font-size:16px;margin:28px 0 8px;border-bottom:1px solid #e2e8f0;padding-bottom:4px}
.sub{color:#64748b}table{border-collapse:collapse;width:100%;margin:8px 0}th,td{padding:5px 8px;border-bottom:1px solid #e2e8f0;text-align:left}
th{background:#f8fafc;font-weight:600}td.n,th.n{text-align:right;font-variant-numeric:tabular-nums}
.kpi{display:grid;grid-template-columns:repeat(4,1fr);gap:10px;margin:18px 0}.kpi div{border:1px solid #e2e8f0;border-radius:8px;padding:10px}
.kpi b{display:block;font-size:22px}.ok{color:#15803d}.bad{color:#b91c1c}
.note{border-left:4px solid #15803d;background:#f0fdf4;padding:8px 12px}.note.bad{border-color:#b91c1c;background:#fef2f2;color:#0f172a}
footer{margin-top:32px;color:#64748b;font-size:12px}
@media print{body{margin:0}h2{break-after:avoid}table{break-inside:auto}tr{break-inside:avoid}}
</style></head><body>
<h1>🛡️ KVKK Kalkanı denetim raporu</h1>
<div class="sub">Dönem: {{.Donem}} · Üretildi: {{.R.Uretildi.Format "2006-01-02 15:04"}} · Kayıt: <code>{{.R.Dosya}}</code></div>
<div class="kpi">
<div>İstek<b>{{.R.Kayit}}</b></div>
<div>Bulgu<b>{{.R.Bulgu}}</b></div>
<div>Kişisel veri maskelenme<b>{{.Oran}}</b></div>
<div>Hash zinciri<b class="{{if .R.Zincir.Saglam}}ok{{else}}bad{{end}}">{{if .R.Zincir.Saglam}}✔ sağlam{{else}}✘ bozuk{{end}}</b></div>
</div>
<h2>Öne çıkanlar</h2>
<div class="note{{if not .Temiz}} bad{{end}}"><ul>{{range .Bulgular}}<li>{{.}}</li>{{end}}</ul></div>
<h2>Veri türleri</h2>
<table><tr><th>Tür</th><th>Kategori</th><th class="n">Bulgu</th><th class="n">Farklı değer</th><th class="n">Maskelenen</th><th class="n">Engellenen</th><th class="n">Yerele açık</th><th class="n">Buluta açık</th><th class="n">MCP sonucu</th></tr>
{{range .R.Turler}}<tr><td>{{.Tur}}</td><td>{{.Kategori}}</td><td class="n">{{.Toplam}}</td><td class="n">{{.FarkliDeger}}</td><td class="n">{{.Maskelenen}}</td><td class="n">{{.Engellenen}}</td><td class="n">{{.YereleAcik}}</td><td class="n{{if .BulutaAcik}} bad{{end}}">{{.BulutaAcik}}</td><td class="n">{{.MCP}}</td></tr>
{{else}}<tr><td colspan="9">Bulgu yok.</td></tr>{{end}}</table>
<h2>Hedefler</h2>
<table><tr><th>Hedef</th><th>Tür</th><th class="n">İstek</th></tr>{{range .Hedefler}}<tr><td>{{.Ad}}</td><td>{{.Tur}}</td><td class="n">{{.Sayi}}</td></tr>{{end}}</table>
<h2>Eylemler</h2>
<table><tr><th>Eylem</th><th class="n">Sayı</th></tr>{{range .R.Eylemler}}<tr><td>{{.Ad}}</td><td class="n">{{.Sayi}}</td></tr>{{end}}</table>
{{if .R.Engeller}}<h2>Engelleme gerekçeleri</h2>
<table><tr><th>Gerekçe</th><th class="n">Sayı</th></tr>{{range .R.Engeller}}<tr><td>{{.Ad}}</td><td class="n">{{.Sayi}}</td></tr>{{end}}</table>{{end}}
{{if .R.Uyarilar}}<h2>Uyarılar</h2>
<table><tr><th>Uyarı</th><th class="n">Sayı</th></tr>{{range .R.Uyarilar}}<tr><td>{{.Ad}}</td><td class="n">{{.Sayi}}</td></tr>{{end}}</table>{{end}}
{{if .R.Politika}}<h2>Politika değişiklikleri</h2>
<table><tr><th>Zaman</th><th>Değişiklik</th></tr>{{range .Politika}}<tr><td>{{.Zaman}}</td><td>{{.Aciklama}}</td></tr>{{end}}</table>{{end}}
<h2>Günlük</h2>
<table><tr><th>Gün</th><th class="n">İstek</th><th class="n">Bulgu</th><th class="n">Maskelenen</th><th class="n">Engellenen</th></tr>
{{range .R.Gunler}}<tr><td>{{.Gun}}</td><td class="n">{{.Istek}}</td><td class="n">{{.Bulgu}}</td><td class="n">{{.Maskelenen}}</td><td class="n">{{.Engellenen}}</td></tr>{{end}}</table>
<footer>Zincir: {{.R.Zincir.Dogrulanan}} / {{.R.Zincir.Toplam}} kayıt doğrulandı{{if .R.Zincir.Hata}} ({{.R.Zincir.Hata}}){{end}}.
Rapor ham kişisel veri içermez; kayıtta değerler yalnızca HMAC parmak izi olarak tutulur. PDF için tarayıcıda Yazdır → PDF olarak kaydet.</footer>
</body></html>
`))
