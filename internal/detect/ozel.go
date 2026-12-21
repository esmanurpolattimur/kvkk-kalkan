package detect

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// OzelTanim is one of an organisation's own rules (Kurumsal): a regular
// expression (Desen) and/or a dictionary of words and phrases (Sozluk).
// Ad becomes the token name ("[MUSTERI_NO_1]").
type OzelTanim struct {
	Ad       string
	Kategori Category
	Desen    string
	Sozluk   []string
}

// Ozel is a compiled set of custom rules. It is immutable and safe for
// concurrent use.
type Ozel struct {
	desenler []ozelDesen
	// sozluk: ilk kelime → o kelimeyle başlayan ifadeler (en uzunu önce).
	sozluk   map[string][]ozelIfade
	kurallar int
}

type ozelDesen struct {
	kind Kind
	cat  Category
	re   *regexp.Regexp
}

type ozelIfade struct {
	kind  Kind
	cat   Category
	words []string
}

// Sınırlar: kötü yazılmış bir kural taramayı durdurmasın.
const (
	MaxOzelKural    = 200
	MaxSozlukIfade  = 200_000
	maxIfadeKelime  = 8
	MaxOzelDesenLen = 1000
)

var ozelAdRe = regexp.MustCompile(`^[A-Z][A-Z_]{1,13}$`)

var yerlesik = map[Kind]bool{TCKN: true, VKN: true, IBAN: true, KART: true, TELEFON: true, EPOSTA: true,
	KISI: true, ADRES: true, SIR: true, OZEL: true, ENJEKSIYON: true}

// ValidOzelAd reports whether name can be a custom kind.
func ValidOzelAd(name string) bool {
	return ozelAdRe.MatchString(name) && !strings.HasSuffix(name, "_") && !yerlesik[Kind(name)]
}

// Derle compiles custom rules.
func Derle(tanimlar []OzelTanim) (*Ozel, error) {
	if len(tanimlar) > MaxOzelKural {
		return nil, fmt.Errorf("en çok %d özel kural olabilir", MaxOzelKural)
	}
	o := &Ozel{sozluk: map[string][]ozelIfade{}, kurallar: len(tanimlar)}
	ifade := 0
	for _, t := range tanimlar {
		if !ValidOzelAd(t.Ad) {
			return nil, fmt.Errorf("özel kural adı %q: 2–14 büyük ASCII harf ya da _ olmalı (MUSTERI_NO gibi) ve yerleşik türlerden biri olmamalı", t.Ad)
		}
		switch t.Kategori {
		case Kisisel, OzelNitelikli, Sir:
		default:
			return nil, fmt.Errorf("özel kural %s: kategori %q (kisisel | ozel_nitelikli | sir)", t.Ad, t.Kategori)
		}
		if t.Desen == "" && len(t.Sozluk) == 0 {
			return nil, fmt.Errorf("özel kural %s: desen ya da sözlük gerekli", t.Ad)
		}
		if t.Desen != "" {
			if len(t.Desen) > MaxOzelDesenLen {
				return nil, fmt.Errorf("özel kural %s: desen en çok %d karakter olabilir", t.Ad, MaxOzelDesenLen)
			}
			re, err := regexp.Compile(t.Desen)
			if err != nil {
				return nil, fmt.Errorf("özel kural %s: desen derlenemedi: %v", t.Ad, err)
			}
			if re.MatchString("") {
				return nil, fmt.Errorf("özel kural %s: desen boş metinle eşleşiyor", t.Ad)
			}
			o.desenler = append(o.desenler, ozelDesen{Kind(t.Ad), t.Kategori, re})
		}
		for _, s := range t.Sozluk {
			words := ozelKelimeler(s)
			if len(words) == 0 {
				continue
			}
			if len(words) > maxIfadeKelime {
				return nil, fmt.Errorf("özel kural %s: %q en çok %d kelime olabilir", t.Ad, s, maxIfadeKelime)
			}
			if ifade++; ifade > MaxSozlukIfade {
				return nil, fmt.Errorf("sözlüklerde en çok %d ifade olabilir", MaxSozlukIfade)
			}
			o.sozluk[words[0]] = append(o.sozluk[words[0]], ozelIfade{Kind(t.Ad), t.Kategori, words})
		}
	}
	for k := range o.sozluk {
		sort.SliceStable(o.sozluk[k], func(i, j int) bool { return len(o.sozluk[k][i].words) > len(o.sozluk[k][j].words) })
	}
	return o, nil
}

// Len is the number of rules.
func (o *Ozel) Len() int {
	if o == nil {
		return 0
	}
	return o.kurallar
}

// foldOzel lower-cases a word the Turkish way and treats ı as i, so
// "IŞIK", "Işık" and "ışık" match one another.
func foldOzel(w string) string {
	return strings.ReplaceAll(strings.ToLowerSpecial(unicode.TurkishCase, w), "ı", "i")
}

func ozelKelimeler(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !isWordRune(r) }) {
		out = append(out, foldOzel(w))
	}
	return out
}

type kelime struct {
	s, e int
	w    string
}

func kelimeler(text string) []kelime {
	var out []kelime
	start := -1
	for i, r := range text {
		if isWordRune(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out = append(out, kelime{start, i, foldOzel(text[start:i])})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, kelime{start, len(text), foldOzel(text[start:])})
	}
	return out
}

// find returns the custom findings in text (not merged with built-ins).
func (o *Ozel) find(text string) []Finding {
	var out []Finding
	for _, d := range o.desenler {
		for _, loc := range d.re.FindAllStringIndex(text, -1) {
			if loc[0] == loc[1] || !edgeBefore(text, loc[0]) || !edgeAfter(text, loc[1]) {
				continue
			}
			out = append(out, Finding{Kind: d.kind, Category: d.cat, Start: loc[0], End: loc[1], Detail: "özel kural", Value: text[loc[0]:loc[1]]})
		}
	}
	if len(o.sozluk) > 0 {
		ws := kelimeler(text)
		for i := 0; i < len(ws); i++ {
			for _, c := range o.sozluk[ws[i].w] {
				if i+len(c.words) > len(ws) {
					continue
				}
				ok := true
				for j := 1; j < len(c.words); j++ {
					// Kelimeler arasında yalnız boşluk ve noktalama olabilir, satır sonu değil.
					if ws[i+j].w != c.words[j] || strings.ContainsAny(text[ws[i+j-1].e:ws[i+j].s], "\n\r") {
						ok = false
						break
					}
				}
				if ok {
					s, e := ws[i].s, ws[i+len(c.words)-1].e
					out = append(out, Finding{Kind: c.kind, Category: c.cat, Start: s, End: e, Detail: "özel sözlük", Value: text[s:e]})
					i += len(c.words) - 1
					break
				}
			}
		}
	}
	return out
}

// Scan is detect.Scan plus the custom rules. When a custom finding
// overlaps a built-in one, the longer span wins; on a tie the built-in
// one does, so a loose custom pattern cannot relabel a TCKN.
func (o *Ozel) Scan(text string) []Finding {
	base := Scan(text)
	if o == nil || (len(o.desenler) == 0 && len(o.sozluk) == 0) {
		return base
	}
	norm, offsets := foldEvasion(text)
	var extra []Finding
	if offsets == nil {
		extra = o.find(text)
	} else {
		extra = o.find(norm)
		for i := range extra {
			s, e := offsets[extra[i].Start], offsets[extra[i].End]
			extra[i].Start, extra[i].End, extra[i].Value = s, e, text[s:e]
		}
	}
	if len(extra) == 0 {
		return base
	}
	// Özel bulgular kendi aralarında: önce uzun olan.
	sort.SliceStable(extra, func(i, j int) bool {
		li, lj := extra[i].End-extra[i].Start, extra[j].End-extra[j].Start
		if li != lj {
			return li > lj
		}
		return extra[i].Start < extra[j].Start
	})
	var kept []Finding
	for _, f := range extra {
		if !overlapsAny(kept, f) {
			kept = append(kept, f)
		}
	}
	out := make([]Finding, 0, len(base)+len(kept))
	for _, b := range base {
		if !b.Kind.Maskable() {
			out = append(out, b)
			continue
		}
		lost := false
		for _, k := range kept {
			if k.Start < b.End && b.Start < k.End && k.End-k.Start > b.End-b.Start {
				lost = true
				break
			}
		}
		if !lost {
			out = append(out, b)
		}
	}
	spans := maskable(out)
	for _, k := range kept {
		if !overlapsAny(spans, k) {
			out = append(out, k)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

func maskable(fs []Finding) []Finding {
	var out []Finding
	for _, f := range fs {
		if f.Kind.Maskable() {
			out = append(out, f)
		}
	}
	return out
}

func overlapsAny(fs []Finding, f Finding) bool {
	for _, g := range fs {
		if g.Start < f.End && f.Start < g.End {
			return true
		}
	}
	return false
}
