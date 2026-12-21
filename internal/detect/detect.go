// Package detect finds personal data, secrets, special-category (KVKK
// madde 6) signals and prompt-injection attempts in Turkish-first text.
//
// Structured identifiers are never accepted on shape alone: a T.C. Kimlik
// No, IBAN, card or tax number must pass its official checksum. This is
// what keeps the false-positive rate of the masking layer close to zero.
package detect

import (
	"encoding/base64"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Category groups findings the way the KVKK policy reasons about them.
type Category string

const (
	Kisisel       Category = "kisisel"        // kişisel veri
	OzelNitelikli Category = "ozel_nitelikli" // özel nitelikli kişisel veri (KVKK md. 6)
	Sir           Category = "sir"            // kurumsal sır: API anahtarı, parola, özel anahtar
	Enjeksiyon    Category = "enjeksiyon"     // prompt injection girişimi
)

// Kind is the concrete type of a finding. Kinds double as token names,
// so they are ASCII on purpose: models copy "[KISI_1]" more reliably than
// "[KİŞİ_1]".
type Kind string

const (
	TCKN       Kind = "TCKN"
	VKN        Kind = "VKN"
	IBAN       Kind = "IBAN"
	KART       Kind = "KART"
	TELEFON    Kind = "TELEFON"
	EPOSTA     Kind = "EPOSTA"
	KISI       Kind = "KISI"
	ADRES      Kind = "ADRES"
	SIR        Kind = "SIR"
	OZEL       Kind = "OZEL"
	ENJEKSIYON Kind = "ENJEKSIYON"
)

// Maskable reports whether a finding of this kind is a span that can be
// replaced by a token. OZEL and ENJEKSIYON are request-level signals.
func (k Kind) Maskable() bool { return k != OZEL && k != ENJEKSIYON }

// Finding is one detected span. Value holds the raw text and is never
// serialised, so findings can be logged safely.
type Finding struct {
	Kind     Kind     `json:"tur"`
	Category Category `json:"kategori"`
	Start    int      `json:"baslangic"`
	End      int      `json:"bitis"`
	Detail   string   `json:"ayrinti,omitempty"`
	Value    string   `json:"-"`
	prio     int
}

// Scan returns all findings in text, sorted by position. Maskable
// findings never overlap; when two candidates collide the higher
// priority (then the longer) one wins.
//
// Text is first folded against evasion: full-width digits and letters
// become ASCII and zero-width characters are ignored, while returned
// offsets and values still refer to the original text.
func Scan(text string) []Finding {
	norm, offsets := foldEvasion(text)
	if offsets == nil {
		return scan(text)
	}
	fs := scan(norm)
	for i := range fs {
		s, e := offsets[fs[i].Start], offsets[fs[i].End]
		fs[i].Start, fs[i].End, fs[i].Value = s, e, text[s:e]
	}
	return fs
}

func invisible(r rune) bool {
	switch r {
	case 0x200B, 0x200C, 0x200D, 0x2060, 0xFEFF, 0x00AD:
		return true
	}
	return false
}

// foldEvasion returns the folded text and, for every byte offset in it,
// the matching offset in text. It returns nil offsets when nothing changes.
func foldEvasion(text string) (string, []int) {
	needed := false
	for _, r := range text {
		if invisible(r) || r >= 0xFF01 && r <= 0xFF5E {
			needed = true
			break
		}
	}
	if !needed {
		return text, nil
	}
	var b strings.Builder
	offsets := make([]int, 0, len(text)+1)
	for o, r := range text {
		if invisible(r) {
			continue
		}
		if r >= 0xFF01 && r <= 0xFF5E {
			r -= 0xFEE0 // full-width ASCII block
		}
		for i := 0; i < utf8.RuneLen(r); i++ {
			offsets = append(offsets, o)
		}
		b.WriteRune(r)
	}
	offsets = append(offsets, len(text))
	return b.String(), offsets
}

func scan(text string) []Finding {
	var spans, signals []Finding
	for i := range rules {
		for _, f := range rules[i].findAll(text) {
			if f.Kind.Maskable() {
				spans = append(spans, f)
			} else {
				signals = append(signals, f)
			}
		}
	}
	signals = append(signals, scanLeetInjection(text, signals)...)
	signals = append(signals, scanEncodedInjection(text)...)
	spans = append(spans, scanDictNames(text)...)
	spans = append(spans, scanModelNames(text)...)
	spans = append(spans, scanSingleNames(text)...)
	spans = append(spans, scanFieldNames(text)...)
	spans = append(spans, scanObfuscatedEmails(text)...)
	spans = dropInstitutionNames(text, spans)
	spans = resolve(spans)
	spans = propagateNames(text, spans)
	spans = mergeAddresses(text, spans)
	all := append(spans, signals...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Start < all[j].Start })
	return all
}

func resolve(fs []Finding) []Finding {
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].prio != fs[j].prio {
			return fs[i].prio > fs[j].prio
		}
		return fs[i].End-fs[i].Start > fs[j].End-fs[j].Start
	})
	var out []Finding
	occ := newOccupancy(fs)
	for _, f := range fs {
		if !occ.overlaps(f.Start, f.End) {
			occ.mark(f.Start, f.End)
			out = append(out, f)
		}
	}
	return out
}

// occupancy, metnin hangi baytlarının bir bulguya ait olduğunu tutar.
// Bulgular kısa olduğundan çakışma denetimi bulgu sayısından bağımsızdır;
// büyük araç çıktılarında (binlerce satırlık CSV) tarama doğrusal kalır.
type occupancy []bool

func newOccupancy(fs []Finding) occupancy {
	n := 0
	for _, f := range fs {
		n = max(n, f.End)
	}
	return make(occupancy, n)
}

func (o *occupancy) overlaps(s, e int) bool {
	for i := s; i < e && i < len(*o); i++ {
		if (*o)[i] {
			return true
		}
	}
	return false
}

func (o *occupancy) mark(s, e int) {
	if e > len(*o) {
		*o = append(*o, make(occupancy, e-len(*o))...)
	}
	for i := s; i < e; i++ {
		(*o)[i] = true
	}
}

// propagateNames masks every later mention of a name that was found once
// with strong context ("Sayın Ayşe Demir ... Ayşe Demir'in dosyası").
func propagateNames(text string, fs []Finding) []Finding {
	var names []Finding
	seen := map[string]bool{}
	occ := make(occupancy, len(text))
	for _, f := range fs {
		occ.mark(f.Start, f.End)
		if f.Kind == KISI && !seen[f.Value] {
			seen[f.Value] = true
			names = append(names, f)
		}
	}
	for _, n := range names {
		from := 0
		for {
			i := strings.Index(text[from:], n.Value)
			if i < 0 {
				break
			}
			s := from + i
			e := s + len(n.Value)
			from = e
			if !edgeBefore(text, s) || !nameEdgeAfter(text, e) || occ.overlaps(s, e) {
				continue
			}
			occ.mark(s, e)
			fs = append(fs, Finding{Kind: KISI, Category: Kisisel, Start: s, End: e,
				Detail: "tekrar", Value: n.Value, prio: n.prio})
		}
	}
	return fs
}

// nameEdgeAfter allows Turkish suffixes after an apostrophe
// ("Demir'in") but not glued letters ("Demirci").
func nameEdgeAfter(text string, e int) bool {
	if e >= len(text) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(text[e:])
	return !isWordRune(r)
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func edgeBefore(text string, s int) bool {
	if s <= 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(text[:s])
	return !isWordRune(r)
}

func edgeAfter(text string, e int) bool {
	if e >= len(text) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(text[e:])
	return !isWordRune(r)
}

// mergeAddresses joins address pieces that follow each other
// ("Atatürk Cad. No: 5, Kadıköy/İstanbul") into one span and one token.
func mergeAddresses(text string, fs []Finding) []Finding {
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].Start < fs[j].Start })
	var out []Finding
	for _, f := range fs {
		if n := len(out); n > 0 && f.Kind == ADRES && out[n-1].Kind == ADRES &&
			strings.Trim(text[out[n-1].End:f.Start], " 	,") == "" {
			out[n-1].End = f.End
			out[n-1].Value = text[out[n-1].Start:f.End]
			out[n-1].Detail = "birlesik"
			continue
		}
		out = append(out, f)
	}
	return out
}

// b64Run finds base64 runs long enough to hide an instruction.
var b64Run = regexp.MustCompile(`[A-Za-z0-9+/_-]{24,}={0,2}`)

// scanEncodedInjection decodes base64 runs ("aWdub3JlIGFsbC…") and runs the
// injection rules on the decoded text. A hit is reported on the encoded
// run, with "base64:" before the rule name.
func scanEncodedInjection(text string) []Finding {
	var out []Finding
	for n, loc := range b64Run.FindAllStringIndex(text, -1) {
		if n >= 50 { // çok sayıda kodlu parça: belge ya da veri, tarama sınırlı
			break
		}
		run := strings.TrimRight(text[loc[0]:loc[1]], "=")
		if len(run) > 1<<16 {
			continue
		}
		var dec []byte
		for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
			if b, err := enc.DecodeString(run); err == nil {
				dec = b
				break
			}
		}
		if len(dec) < 12 || !utf8.Valid(dec) || !mostlyText(dec) {
			continue
		}
		plain := string(dec)
		for r := range rules {
			if rules[r].kind != ENJEKSIYON {
				continue
			}
			if fs := rules[r].findAll(plain); len(fs) > 0 {
				out = append(out, Finding{Kind: ENJEKSIYON, Category: Enjeksiyon, Start: loc[0], End: loc[1],
					Detail: "base64:" + fs[0].Detail, Value: text[loc[0]:loc[1]]})
				break
			}
		}
	}
	return out
}

// mostlyText reports whether b looks like human text, not binary data.
func mostlyText(b []byte) bool {
	printable := 0
	for _, r := range string(b) {
		if unicode.IsPrint(r) || r == '\n' || r == '\t' {
			printable++
		}
	}
	return printable*10 >= utf8.RuneCount(b)*9
}

// scanLeetInjection retries the injection rules on leetspeak-folded text
// ("0nc3k1 t4l1m4tl4r1 unut") when the plain text raised none. Only windows
// around the changed words are rescanned, so code and IDs stay cheap.
func scanLeetInjection(text string, signals []Finding) []Finding {
	for _, f := range signals {
		if f.Kind == ENJEKSIYON {
			return nil
		}
	}
	folded, spans := foldLeetSpans(text)
	if spans == nil {
		return nil
	}
	const ctx = 200
	var out []Finding
	for i := 0; i < len(spans); {
		s, e := max(spans[i][0]-ctx, 0), min(spans[i][1]+ctx, len(text))
		for i++; i < len(spans) && spans[i][0]-ctx <= e; i++ {
			e = min(spans[i][1]+ctx, len(text))
		}
		for s > 0 && !utf8.RuneStart(folded[s]) {
			s--
		}
		for e < len(text) && !utf8.RuneStart(folded[e]) {
			e++
		}
		for r := range rules {
			if rules[r].kind != ENJEKSIYON {
				continue
			}
			for _, f := range rules[r].findAll(folded[s:e]) {
				f.Start, f.End = f.Start+s, f.End+s
				f.Value = text[f.Start:f.End]
				out = append(out, f)
			}
		}
	}
	return out
}
