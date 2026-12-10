package detect

import (
	_ "embed"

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
	return m
}()

// scanModelNames returns the names found by the statistical model. They
// have the lowest priority, so dictionary and context rules win overlaps.
// The model is only trusted for full names: leading greetings and titles are
// trimmed ("Sayın Yetkili" -> "Yetkili"), and what remains must be at least
// two words, none of which is a known non-name word.
func scanModelNames(text string) []Finding {
	var out []Finding
	for _, s := range nerModel.Predict(text) {
		start := trimLeadingStopWords(text, s.Start, s.End)
		ws := words(text[start:s.End])
		if len(ws) < 2 {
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
		if !ok {
			continue
		}
		out = append(out, Finding{Kind: KISI, Category: Kisisel, Start: start, End: s.End,
			Detail: "model", Value: text[start:s.End], prio: 5})
	}
	return out
}
