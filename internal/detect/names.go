package detect

import (
	"embed"
	"regexp"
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
	// commonWords are ordinary words: in the training text they appear in
	// lower case and are never part of a name.
	commonWords = loadWords("sozluk/yaygin.txt")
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

// institutionHeads are nouns that turn a preceding name into the name of a
// place or institution: "Fatih Sultan Mehmet Köprüsü", "Mimar Sinan Güzel
// Sanatlar Üniversitesi", "Mustafa Kemal Atatürk Bulvarı".
var institutionHeads = toSet(`köprüsü bulvarı caddesi sokağı meydanı parkı bahçesi üniversitesi fakültesi
	enstitüsü lisesi okulu koleji hastanesi camii camisi türbesi müzesi merkezi kütüphanesi stadyumu salonu
	havalimanı limanı istasyonu terminali vakfı derneği holding holdingi şirketi grubu mahallesi köyü
	ilçesi tüneli barajı kampüsü yurdu ödülü kupası festivali ormanı adası tepesi kalesi çarşısı sarayı
	kışlası köşkü anıtı heykeli vapuru gemisi otoyolu kavşağı
	ltd şti aş inc llc gmbh corp san tic sanayi ticaret inşaat tekstil otomotiv gıda lojistik bilişim
	enerji sigorta yazılım teknoloji danışmanlık records associates aircraft`)

func toSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// dropInstitutionNames removes person findings that are really part of a
// place or institution name.
func dropInstitutionNames(text string, fs []Finding) []Finding {
	out := fs[:0]
	for _, f := range fs {
		if f.Kind == KISI && institutionName(text, f.Start, f.End) {
			continue
		}
		out = append(out, f)
	}
	return out
}

func institutionName(text string, s, e int) bool {
	in := words(text[s:e])
	if len(in) > 0 && institutionHeads[lowerTR(in[len(in)-1].text)] {
		return true
	}
	// The next words, while capitalised and separated only by spaces.
	rest := text[e:min(len(text), e+160)] // yalnız yakın kelimeler
	for k := 0; k < 4; k++ {
		trimmed := strings.TrimLeft(rest, " \t")
		if len(trimmed) == len(rest) && k > 0 || trimmed == "" {
			return false
		}
		ws := words(trimmed)
		if len(ws) == 0 || ws[0].start != 0 || !capitalized(ws[0].text) && !isUpperWord(ws[0].text) {
			return false
		}
		if institutionHeads[lowerTR(ws[0].text)] {
			return true
		}
		rest = trimmed[ws[0].end:]
	}
	return false
}

func isUpperWord(w string) bool {
	return w == strings.ToUpperSpecial(unicode.TurkishCase, w) && w != strings.ToLowerSpecial(unicode.TurkishCase, w)
}

var greetings = toSet(`selam merhaba sevgili canım günaydın iyi akşamlar tebrikler teşekkürler hocam`)

// locative / ablative suffixes: "Fatih'te" is more often a place than a person.
var placeSuffixes = toSet(`de da te ta den dan ten tan deki daki teki taki`)

// scanSingleNames finds a lone, unambiguous given name when the context says
// it is a person: a possessive/case suffix ("Cansu'nun"), a greeting before it
// ("Selam Tarkan,"), "X ile Y" with two given names, or an initial after it
// ("Neslihan K.").
func scanSingleNames(text string) []Finding {
	ws := words(text)
	single := func(i int) bool {
		lw := lowerTR(ws[i].text)
		return capitalized(ws[i].text) && givenNames[lw] && !ambiguous[lw] && !nameStops[lw] &&
			!provinces[lw] && edgeBefore(text, ws[i].start)
	}
	var out []Finding
	add := func(s, e int, detail string) {
		out = append(out, Finding{Kind: KISI, Category: Kisisel, Start: s, End: e,
			Detail: detail, Value: text[s:e], prio: 18})
	}
	for i := range ws {
		if !single(i) {
			continue
		}
		w := ws[i]
		// "Mimar Sinan'ın", "Fatih Sultan": büyük harfli bir zincirin parçası.
		if i > 0 && adjacent(text, ws[i-1], w) && capitalized(ws[i-1].text) && !greetings[lowerTR(ws[i-1].text)] {
			continue
		}
		after := text[w.end:]
		// Kesme işaretli ek: Cansu'nun, Ali’ye (yer ekleri hariç).
		if r, n := utf8.DecodeRuneInString(after); (r == '\'' || r == '’') && i+1 < len(ws) && ws[i+1].start == w.end+n {
			if !placeSuffixes[lowerTR(ws[i+1].text)] {
				add(w.start, w.end, "ek")
				continue
			}
		}
		// Baş harf: "Neslihan K."
		if i+1 < len(ws) && adjacent(text, w, ws[i+1]) && utf8.RuneCountInString(ws[i+1].text) == 1 &&
			capitalized(ws[i+1].text+"x") && strings.HasPrefix(text[ws[i+1].end:], ".") {
			add(w.start, ws[i+1].end+1, "kisaltma")
			continue
		}
		// Selamlama: "Selam Tarkan,"
		if i > 0 && greetings[lowerTR(ws[i-1].text)] && strings.Trim(text[ws[i-1].end:w.start], " \t,") == "" {
			add(w.start, w.end, "selam")
			continue
		}
		// "Melike ile Baran"
		if i+2 < len(ws) && lowerTR(ws[i+1].text) == "ile" && single(i+2) &&
			adjacent(text, w, ws[i+1]) && adjacent(text, ws[i+1], ws[i+2]) {
			add(w.start, w.end, "ile")
			add(ws[i+2].start, ws[i+2].end, "ile")
		}
	}
	return out
}

// fieldKeys are structured-data keys whose value is a person's name:
// {"ad_soyad": "Ayşe Kaya"}, musteri_adi=Ayşe Kaya, Ad: Ayşe.
var fieldKeys = toSet(`ad adı adi soyad soyadı soyadi adsoyad ad_soyad adı_soyadı adi_soyadi ad_soyadi isim
	full_name fullname first_name firstname last_name lastname surname müşteri_adı musteri_adi musteriadi
	customer_name customername`)

var fieldValue = regexp.MustCompile(`^[ \t]*["']?(` + namePart + `(?:` + nameNext + `){0,2})`)

// scanFieldNames looks only at ':' and '=' and reads the key before them,
// which keeps it linear in the text length.
func scanFieldNames(text string) []Finding {
	var out []Finding
	for i := 0; i < len(text); i++ {
		if text[i] != ':' && text[i] != '=' {
			continue
		}
		k := i
		for k > 0 && (text[k-1] == ' ' || text[k-1] == '\t' || text[k-1] == '"' || text[k-1] == '\'') {
			k--
		}
		ks := k
		for ks > 0 && i-ks < 40 {
			r, n := utf8.DecodeLastRuneInString(text[:ks])
			if !unicode.IsLetter(r) && r != '_' {
				break
			}
			ks -= n
		}
		if ks == k || !fieldKeys[lowerTR(text[ks:k])] {
			continue
		}
		m := fieldValue.FindStringSubmatchIndex(text[i+1 : min(len(text), i+120)])
		if m == nil {
			continue
		}
		s, e := i+1+m[2], i+1+m[3]
		if nameStops[lowerTR(text[s:e])] {
			continue
		}
		out = append(out, Finding{Kind: KISI, Category: Kisisel, Start: s, End: e,
			Detail: "alan", Value: text[s:e], prio: 20})
	}
	return out
}
