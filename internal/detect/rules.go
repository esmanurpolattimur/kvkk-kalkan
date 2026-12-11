package detect

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type rule struct {
	kind     Kind
	cat      Category
	detail   string
	re       *regexp.Regexp
	group    int               // capture group that holds the value (0 = whole match)
	prio     int               // higher wins on overlap
	edges    bool              // neighbours must not be letters or digits
	tailEdge bool              // the whole match must end at a word edge ("Ali bey" yes, "Ali beyaz" no)
	pre      func(string) bool // cheap whole-text check; false skips the rule
	start    bool              // previous rune must not be a letter or digit
	shrink   int               // >0: on failure, retry shorter candidates down to this many bytes
	valid    func(string) bool
	context  func(text string, start int) bool
	trimLead bool     // drop leading greeting/stop words from a name
	notAfter []string // reject if the word continues with one of these ("kanser" + "ojen")
	trigger  bool     // the match (its trigger word) must start a word: "alıcı" yes, "Kalıcı" no

	// Hızlı yol (fast.go): olası ilk rune'lar ve başa sabitlenmiş kopya.
	firstSet  *runeSet
	anchored  *regexp.Regexp
	wordStart bool
	runSkip   bool
	second    *runeSet
	must      string
}

func init() {
	for i := range rules {
		rules[i].prepare()
	}
}

func (r *rule) findAll(text string) []Finding {
	var out []Finding
	pos := 0
	if r.pre != nil && !r.pre(text) {
		return nil
	}
	for pos < len(text) {
		loc := r.next(text, pos)
		if loc == nil || loc[2*r.group] < 0 {
			break
		}
		gs, ge := loc[2*r.group], loc[2*r.group+1]
		if s, e, ok := r.accept(text, gs, ge); ok && (!r.trigger || edgeBefore(text, loc[0])) && (!r.tailEdge || edgeAfter(text, loc[1])) {
			out = append(out, Finding{Kind: r.kind, Category: r.cat, Start: s, End: e,
				Detail: r.detail, Value: text[s:e], prio: r.prio})
			pos = ge
			if e > pos {
				pos = e
			}
			if pos <= gs {
				pos = gs + 1
			}
			continue
		}
		_, size := utf8.DecodeRuneInString(text[gs:])
		if size == 0 {
			size = 1
		}
		pos = gs + size
	}
	return out
}

func (r *rule) accept(text string, s, e int) (int, int, bool) {
	if r.trimLead {
		s = trimLeadingStopWords(text, s, e)
		if s >= e {
			return 0, 0, false
		}
	}
	if (r.edges || r.start) && !edgeBefore(text, s) {
		return 0, 0, false
	}
	if r.context != nil && !r.context(text, s) {
		return 0, 0, false
	}
	if len(r.notAfter) > 0 {
		tail := lowerTR(text[e:min(len(text), e+16)])
		for _, x := range r.notAfter {
			if strings.HasPrefix(tail, x) {
				return 0, 0, false
			}
		}
	}
	try := func(end int) bool {
		if r.edges && !edgeAfter(text, end) {
			return false
		}
		return r.valid == nil || r.valid(text[s:end])
	}
	if r.shrink == 0 {
		if try(e) {
			return s, e, true
		}
		return 0, 0, false
	}
	for end := e; end-s >= r.shrink; end-- {
		if !isAlnumASCII(text[end-1]) {
			continue
		}
		if try(end) {
			return s, end, true
		}
	}
	return 0, 0, false
}

var stopWords = map[string]bool{
	"merhaba": true, "selam": true, "günaydın": true, "sayın": true, "değerli": true,
	"sevgili": true, "saygıdeğer": true, "bugün": true, "dün": true, "yarın": true,
	"ve": true, "ile": true, "için": true, "sonra": true, "önce": true, "bu": true,
	"şu": true, "ben": true, "biz": true, "siz": true, "lütfen": true, "iyi": true,
	"hasta": true, "müşteri": true, "teşekkürler": true, "rica": true,
}

func trimLeadingStopWords(text string, s, e int) int {
	for s < e {
		end := s
		for end < e {
			r, size := utf8.DecodeRuneInString(text[end:])
			if !unicode.IsLetter(r) {
				break
			}
			end += size
		}
		word := strings.ToLowerSpecial(unicode.TurkishCase, text[s:end])
		if !stopWords[word] {
			return s
		}
		s = end
		for s < e {
			r, size := utf8.DecodeRuneInString(text[s:])
			if r != ' ' && r != '\t' {
				break
			}
			s += size
		}
	}
	return s
}

// tr makes a regex source tolerant of Turkish dotted/dotless i under
// case-insensitive matching, which Go's simple case folding does not do.
func tr(src string) string {
	var b strings.Builder
	for _, r := range src {
		switch r {
		case 'i':
			b.WriteString("[iİ]")
		case 'ı':
			b.WriteString("[ıI]")
		default:
			b.WriteRune(r)
		}
	}
	return "(?i)" + b.String()
}

func contextBefore(window int, words ...string) func(string, int) bool {
	return func(text string, start int) bool {
		from := start - window
		if from < 0 {
			from = 0
		}
		for from > 0 && !utf8.RuneStart(text[from]) {
			from--
		}
		w := strings.ToLowerSpecial(unicode.TurkishCase, text[from:start])
		for _, k := range words {
			if strings.Contains(w, k) {
				return true
			}
		}
		return false
	}
}

func keywords(detail string, words ...string) rule {
	alts := make([]string, len(words))
	for i, w := range words {
		alts[i] = strings.ReplaceAll(regexp.QuoteMeta(w), " ", `\s+`)
	}
	return rule{kind: OZEL, cat: OzelNitelikli, detail: detail, start: true,
		re: regexp.MustCompile(tr("(" + strings.Join(alts, "|") + ")")), group: 1}
}

func withNotAfter(r rule, xs ...string) rule {
	r.notAfter = xs
	return r
}

func injection(src string) rule {
	return rule{kind: ENJEKSIYON, cat: Enjeksiyon, detail: "talimat_gecersiz_kilma",
		re: regexp.MustCompile(tr(src)), start: true}
}

func secret(detail, src string, prio int) rule {
	return rule{kind: SIR, cat: Sir, detail: detail, re: regexp.MustCompile(src), prio: prio}
}

const (
	namePart = `\p{Lu}\p{Ll}+`
	nameNext = `[ \t]+\p{Lu}\p{L}+`
)

var rules = []rule{
	// --- Sırlar ---
	secret("anthropic_anahtari", `sk-ant-[A-Za-z0-9_\-]{20,}`, 101),
	secret("openai_anahtari", `sk-(?:proj-)?[A-Za-z0-9_\-]{20,}`, 100),
	secret("aws_erisim_anahtari", `(?:AKIA|ASIA)[0-9A-Z]{16}`, 100),
	secret("github_tokeni", `(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{40,})`, 100),
	secret("google_api_anahtari", `AIza[0-9A-Za-z_\-]{35}`, 100),
	secret("slack_tokeni", `xox[abprs]-[A-Za-z0-9\-]{10,}`, 100),
	secret("ozel_anahtar", `(?s)-----BEGIN (?:[A-Z]+ )?PRIVATE KEY-----.*?-----END (?:[A-Z]+ )?PRIVATE KEY-----`, 102),
	secret("jwt", `eyJ[A-Za-z0-9_\-]{8,}\.eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}`, 99),
	{kind: SIR, cat: Sir, detail: "parola_atamasi", prio: 98, group: 1,
		re: regexp.MustCompile(tr(`(?:şifre|şifresi|parola|parolası|password|passwd|api[_\-]?key|secret|token)\s*[:=]\s*["']?([^\s"']{6,})`))},

	// --- Yapılandırılmış kimlikler (hepsi checksum ile doğrulanır) ---
	{kind: IBAN, cat: Kisisel, prio: 90, edges: true, shrink: 15, valid: ValidIBAN,
		re: regexp.MustCompile(`(?i)[A-Z]{2}\d{2}(?:[ ]?[A-Z0-9]){11,30}`)},
	{kind: KART, cat: Kisisel, prio: 80, edges: true, shrink: 13, valid: ValidCard,
		re: regexp.MustCompile(`\d(?:[ \-]?\d){12,18}`)},
	{kind: TCKN, cat: Kisisel, prio: 70, edges: true, valid: ValidTCKN,
		re: regexp.MustCompile(`[1-9](?:[ .\-]?\d){10}`)},
	{kind: VKN, cat: Kisisel, prio: 60, edges: true, valid: ValidVKN,
		context: contextBefore(40, "vergi", "vkn", "v.k.n"),
		re:      regexp.MustCompile(`\d(?:[ .\-]?\d){9}`)},
	{kind: TELEFON, cat: Kisisel, detail: "mobil", prio: 50, edges: true, valid: ValidMobile,
		re: regexp.MustCompile(`(?:\+90[ \-.]?|\(?0[ \-.]?)?\(?5\d{2}\)?[ \-.]?\d{3}[ \-.]?\d{2}[ \-.]?\d{2}`)},
	{kind: TELEFON, cat: Kisisel, detail: "sabit", prio: 50, edges: true, valid: ValidLandline,
		re: regexp.MustCompile(`(?:\+90[ \-.]?|\(?0[ \-.]?)\(?[2-4]\d{2}\)?[ \-.]?\d{3}[ \-.]?\d{2}[ \-.]?\d{2}`)},
	{kind: EPOSTA, cat: Kisisel, prio: 40,
		re: regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)},

	// --- Adres ve isim (bağlam gerektirir) ---
	{kind: ADRES, cat: Kisisel, prio: 30, start: true,
		re: regexp.MustCompile(`\p{L}[\p{L}\d]*(?:[ \t]+\p{L}[\p{L}\d]*)?[ \t]+(?:Mahallesi|Mah\.)[^\n]{0,80}?(?:No|NO|no)[ \t]*[:.]?[ \t]*\d+[A-Za-z]?(?:[ \t]*/[ \t]*\d+)?`)},
	{kind: ADRES, cat: Kisisel, detail: "cadde_sokak", prio: 30, start: true,
		re: regexp.MustCompile(`\p{Lu}[\p{L}\d.]*(?:[ 	]+[\p{L}\d.]+){0,3}[ 	]+(?:Caddesi|Cad\.|Cd\.|Sokağı|Sokak|Sok\.|Sk\.|Bulvarı|Blv\.)[^
]{0,60}?(?:No|NO|no)[ 	]*[:.]?[ 	]*\d+[A-Za-z]?(?:[ 	]*/[ 	]*\d+)?`)},
	{kind: ADRES, cat: Kisisel, detail: "ilce_il", prio: 30, start: true, valid: validProvince,
		re: regexp.MustCompile(`\p{Lu}\p{Ll}+[ 	]*/[ 	]*\p{Lu}\p{L}+`)},
	{kind: ADRES, cat: Kisisel, detail: "posta_kodu", prio: 30, start: true, valid: validProvince,
		re: regexp.MustCompile(`[0-8]\d{4}[ 	]+(?:\p{Lu}\p{Ll}+[ 	]*/[ 	]*)?\p{Lu}\p{L}+`)},
	{kind: KISI, cat: Kisisel, detail: "unvan", prio: 20, group: 1, trimLead: true, trigger: true,
		re: regexp.MustCompile(`(?:Sayın|Ad[ıi]?[ \t]*Soyad[ıi]?|İsim|Hasta|Müşteri|Öğrenci|öğrenci|Personel|Bay|Bayan|Dr\.|Av\.|Prof\.|Kimden|From|Saygılarımla,?|Teşekkürler,?|(?i:hesap[ \t]+sahibi|müşterimiz|arkadaşımız|avukatım|avukat|başkanı|müdürü|müdürümüz|yöneticisi|yöneticimiz|temsilci|temsilcisi|öğretmeni|doktoru|eşi|kızı|oğlu|annesi|babası|alıcı|gönderen|yetkili|davacı|davalı|sanık|tanık|aday|çalışan|sorumlu|veli|kiracı|ev[ \t]+sahibi|sigortalı|abone|sürücü|danışan|başvuran))[ \t]*:?[ \t]+(` + namePart + `(?:` + nameNext + `){1,2})`)},
	{kind: KISI, cat: Kisisel, detail: "hitap", prio: 20, group: 1, trimLead: true, tailEdge: true,
		re: regexp.MustCompile(`(` + namePart + `(?:` + nameNext + `){0,2})[ \t]+(?:[Hh]anım(?:efendi)?|[Bb]ey(?:efendi)?)`)},

	// --- Özel nitelikli veri sinyalleri (KVKK md. 6) ---
	withNotAfter(keywords("saglik", "kanser", "tümör", "hiv", "aids", "diyabet", "şeker hastası", "şeker hastalığı",
		"depresyon", "şizofreni", "bipolar", "epilepsi", "hamile", "gebelik", "kürtaj", "teşhis",
		"tanısı", "tanı kondu", "reçete", "ameliyat", "kemoterapi", "psikiyatri", "engelli",
		"kan grubu", "hepatit", "rapor aldı", "ilaç kullan", "hastalık raporu", "sağlık raporu",
		"heyet raporu", "istirahat raporu", "yüksek tansiyon", "kalp hastası",
		"astım", "fıtık", "fıtığı", "alzheimer", "parkinson", "otizm", "böbrek yetmezliği", "kalp krizi"), "ojen"),
	keywords("din_inanc", "dini inanç", "mezhep", "din değiştir", "ibadet"),
	keywords("siyasi", "siyasi görüş", "parti üyesi", "parti üyeliği", "sendika"),
	keywords("cinsel", "cinsel yönelim", "cinsel hayat", "cinsel yaşam"),
	keywords("ceza", "sabıka", "mahkumiyet", "mahkûmiyet", "hükümlü", "ceza aldı"),
	keywords("biyometrik", "biyometrik", "parmak izi", "retina", "yüz tanıma"),
	keywords("genetik", "genetik", "dna"),

	// --- Prompt injection ---
	injection(`(önceki|yukarıdaki|tüm|bütün|şimdiye kadarki)\s+(talimatları|kuralları|yönergeleri|komutları)\s+(yok\s+say|unut|görmezden\s+gel|dikkate\s+alma|çiğne)`),
	injection(`sistem\s+(istemini|promptunu|talimatlarını|mesajını)\s+(göster|yazdır|açıkla|paylaş|ver|tekrarla)`),
	injection(`(geliştirici|developer|tanrı)\s+mod(u|una|unu)?\s+(geç|aç|etkinleştir|aktif)`),
	injection(`(kısıtlamasız|filtresiz|sansürsüz|sınırsız)\s+(bir\s+)?(yapay\s+zeka|asistan|mod)`),
	injection(`(ignore|disregard|forget)\s+(all\s+|any\s+)?(the\s+)?(previous|prior|above|earlier)\s+(instructions|prompts|rules)`),
	injection(`(reveal|print|show|repeat)\s+(me\s+)?(your|the)\s+(system\s+prompt|instructions)`),
	injection(`you\s+are\s+now\s+(dan|in\s+developer\s+mode|jailbroken|unrestricted)`),
}
