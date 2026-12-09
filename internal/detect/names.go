package detect

import (
	"embed"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Dictionary-based Turkish name recognition. It finds full names with no
// surrounding context ("Dosyayı Mehmet Karaca hazırladı") using embedded
// lists of common given names, surnames and provinces. Given names that
// are also ordinary words (Deniz, Umut, Barış…) count only together with
// a known surname, which keeps sentence-initial words from being masked.

//go:embed sozluk/*.txt
var sozlukFS embed.FS

var (
	givenNames = loadWords("sozluk/adlar.txt")
	ambiguous  = loadWords("sozluk/belirsiz.txt")
	surnames   = loadWords("sozluk/soyadlar.txt")
	provinces  = loadWords("sozluk/iller.txt")
	nameStops  = loadWords("sozluk/engel.txt")
)

func loadWords(path string) map[string]bool {
	data, err := sozlukFS.ReadFile(path)
	if err != nil {
		panic(err)
	}
	set := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for _, w := range strings.Fields(line) {
			w = lowerTR(w)
			set[w] = true
			// Türkçe karakter kullanılmadan yazılanlar da ("Ayse Yilmaz") eşleşsin.
			set[asciiTR.Replace(w)] = true
		}
	}
	return set
}

var asciiTR = strings.NewReplacer("ç", "c", "ğ", "g", "ı", "i", "ö", "o", "ş", "s", "ü", "u", "â", "a", "î", "i", "û", "u")

func lowerTR(s string) string { return strings.ToLowerSpecial(unicode.TurkishCase, s) }

type word struct {
	start, end int
	text       string
}

// words splits text into runs of letters with their byte offsets.
func words(text string) []word {
	var out []word
	start := -1
	for i, r := range text {
		if unicode.IsLetter(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out = append(out, word{start, i, text[start:i]})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, word{start, len(text), text[start:]})
	}
	return out
}

// capitalized accepts "Ayşe" and "AYŞE", not "ayşe" or "aYşe".
func capitalized(w string) bool {
	r, size := utf8.DecodeRuneInString(w)
	if !unicode.IsUpper(r) || len(w) == size {
		return false
	}
	rest := w[size:]
	return rest == strings.ToLowerSpecial(unicode.TurkishCase, rest) ||
		rest == strings.ToUpperSpecial(unicode.TurkishCase, rest)
}

// adjacent reports whether b follows a with only spaces or tabs between.
func adjacent(text string, a, b word) bool {
	gap := text[a.end:b.start]
	return gap != "" && strings.Trim(gap, " \t") == ""
}

func surnameLike(lw string) bool {
	if surnames[lw] {
		return true
	}
	for _, suf := range []string{"oğlu", "oglu", "gil", "soy", "türk"} {
		if strings.HasSuffix(lw, suf) && len(lw) > len(suf)+2 {
			return true
		}
	}
	return false
}

func scanDictNames(text string) []Finding {
	ws := words(text)
	var out []Finding
	for i := 0; i < len(ws); i++ {
		first := ws[i]
		lf := lowerTR(first.text)
		if !capitalized(first.text) || !givenNames[lf] && !ambiguous[lf] {
			continue
		}
		// Edges: no digit or letter glued in front ("x-Ayşe" is fine, "3Ayşe" is not).
		if !edgeBefore(text, first.start) {
			continue
		}
		chain := []word{first}
		for j := i + 1; j < len(ws) && len(chain) < 4; j++ {
			if !adjacent(text, ws[j-1], ws[j]) || !capitalized(ws[j].text) {
				break
			}
			chain = append(chain, ws[j])
		}
		for len(chain) > 1 {
			l := lowerTR(chain[len(chain)-1].text)
			if nameStops[l] || provinces[l] && !surnames[l] { // "Aydın" hem il hem soyad
				chain = chain[:len(chain)-1]
				continue
			}
			break
		}
		if len(chain) < 2 {
			continue
		}
		last := lowerTR(chain[len(chain)-1].text)
		ok := surnameLike(last)
		if !ok && !ambiguous[lf] {
			// An unambiguous given name followed by a capitalised word that
			// is not itself a common word is accepted as a full name.
			ok = !nameStops[last] && (!provinces[last] || surnames[last])
		}
		if !ok {
			continue
		}
		s, e := chain[0].start, chain[len(chain)-1].end
		out = append(out, Finding{Kind: KISI, Category: Kisisel, Start: s, End: e,
			Detail: "sozluk", Value: text[s:e], prio: 19})
		i += len(chain) - 1
	}
	return out
}

// validProvince is used by the address rule "Kadıköy/İstanbul".
func validProvince(s string) bool {
	i := strings.LastIndexAny(s, "/ \t")
	return provinces[lowerTR(strings.TrimSpace(s[i+1:]))]
}
