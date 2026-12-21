package detect

import (
	_ "embed"
	"unicode/utf8"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/ner"
)

// Gömülü istatistiksel ad modeli (internal/ner, eğitim: internal/ner/egit).
//
//go:embed model/kisi.ner
var nerModelData []byte

var nerModel = func() *ner.Model {
	m, err := ner.Load(nerModelData)
	if err != nil {
		panic(err)
	}
	m.SetLexicon(dictLexicon{})
	m.Threshold = -1e9 // eşikler scanModelNames'te uygulanır
	return m
}()

// Model margins. A full name (two or more words) needs ModelMargin; a lone
// word, which is far more often an ordinary capitalised word, needs the
// higher ModelSingleMargin. Both were tuned on held-out real sentences
// (the validation share of turkish-wikiNER train), never on a test set.
var (
	ModelMargin       float32 = 0
	ModelSingleMargin float32 = 12
	// ModelFirstMargin applies to a lone word that starts a sentence, where
	// every word is capitalised ("Rutin kontrol…").
	ModelFirstMargin float32 = 25
)

// sentenceStart reports whether only spaces, quotes or opening brackets
// stand between i and the start of text or a sentence end (. ! ? : or a
// line break).
func sentenceStart(text string, i int) bool {
	for i > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:i])
		switch {
		case r == ' ' || r == '\t' || r == '"' || r == '(' || r == '\'' || r == '“':
			i -= size
		case r == '.' || r == '!' || r == '?' || r == ':' || r == '\n' || r == '\r':
			return true
		default:
			return false
		}
	}
	return true
}

// scanModelNames returns the names found by the statistical model. They
// have the lowest priority, so dictionary and context rules win overlaps.
// Leading greetings and titles are trimmed ("Sayın Yetkili" -> "Yetkili"),
// and no word of what remains may be a known non-name word.
func scanModelNames(text string) []Finding {
	var out []Finding
	for _, s := range nerModel.Predict(text) {
		start := trimLeadingStopWords(text, s.Start, s.End)
		ws := words(text[start:s.End])
		need := ModelMargin
		if len(ws) == 1 {
			need = ModelSingleMargin
			if sentenceStart(text, start) {
				need = max(need, ModelFirstMargin)
			}
		}
		if len(ws) == 0 || s.Margin < need {
			continue
		}
		ok := true
		for _, w := range ws {
			lw := lowerTR(w.text)
			if nameStops[lw] || stopWords[lw] || !capitalized(w.text) {
				ok = false
				break
			}
		}
		// "Rutin kontrol", "Sabit Hat:": a span that starts with an ordinary
		// word is not trusted unless the word is also a known name.
		if first := lowerTR(ws[0].text); commonWords[first] && !givenNames[first] && !ambiguous[first] && !surnames[first] {
			ok = false
		}
		if !ok {
			continue
		}
		out = append(out, Finding{Kind: KISI, Category: Kisisel, Start: start, End: s.End,
			Detail: "model", Value: text[start:s.End], prio: 5})
	}
	return out
}
