package detect

import "github.com/esmanurpolattimur/kvkk-kalkan/internal/ner"

// dictLexicon exposes the embedded dictionaries to the statistical tagger.
type dictLexicon struct{}

func (dictLexicon) Given(w string) bool     { return givenNames[w] }
func (dictLexicon) Ambiguous(w string) bool { return ambiguous[w] }
func (dictLexicon) Surname(w string) bool   { return surnames[w] }
func (dictLexicon) Province(w string) bool  { return provinces[w] }
func (dictLexicon) Stop(w string) bool      { return nameStops[w] }

// Lexicon returns the dictionaries as an ner.Lexicon (used for training).
func Lexicon() ner.Lexicon { return dictLexicon{} }
