// Package ner is a small, pure-Go statistical tagger for Turkish person
// names. It finds names that are not in the dictionaries ("Doruk Tezcan
// erteledi") from their shape, suffixes and surrounding words.
//
// Model: an averaged perceptron over hashed features, decoded greedily left
// to right with B / I / O tags. Only capitalised words can be tagged, which
// keeps it fast and conservative. The weights are embedded in the binary
// (no CGo, no runtime, no download).
package ner

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Tags.
const (
	O = iota
	B
	I
	nTags
)

// Lexicon gives dictionary knowledge as features. The detect package
// provides it; the model learns how far to trust it.
type Lexicon interface {
	Given(lw string) bool     // yaygın ad
	Ambiguous(lw string) bool // hem ad hem sözcük (Deniz, Umut)
	Surname(lw string) bool
	Province(lw string) bool
	Stop(lw string) bool // ad olamayacak sözcük
}

// Token is a word or punctuation mark.
type Token struct {
	Start, End int    // byte offsets of the word itself
	Text       string // the word (without an apostrophe suffix)
	Suffix     string // lower-cased suffix after an apostrophe: "Demir'in" -> "in"
	Word       bool   // letters/digits (false: punctuation)
	Cap        bool   // starts with an upper-case letter
}

// Tokenize splits text into words and single punctuation marks.
func Tokenize(text string) []Token {
	var out []Token
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		switch {
		case unicode.IsSpace(r):
			i += size
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			j := i
			for j < len(text) {
				r2, s2 := utf8.DecodeRuneInString(text[j:])
				if !unicode.IsLetter(r2) && !unicode.IsDigit(r2) {
					break
				}
				j += s2
			}
			t := Token{Start: i, End: j, Text: text[i:j], Word: true, Cap: unicode.IsUpper(r)}
			// Kesme işaretinden sonraki ek kelimeye aittir: Demir'in, Ali’ye.
			if a, as := utf8.DecodeRuneInString(text[j:]); a == '\'' || a == '’' {
				k := j + as
				for k < len(text) {
					r2, s2 := utf8.DecodeRuneInString(text[k:])
					if !unicode.IsLetter(r2) {
						break
					}
					k += s2
				}
				if k > j+as {
					t.Suffix = lower(text[j+as : k])
					j = k
				}
			}
			out = append(out, t)
			i = j
		default:
			out = append(out, Token{Start: i, End: i + size, Text: text[i : i+size]})
			i += size
		}
	}
	return out
}

func lower(s string) string { return strings.ToLowerSpecial(unicode.TurkishCase, s) }

// shape collapses a word to its character classes: "Ayşe" -> "Xx", "ABC" -> "X", "12" -> "d".
func shape(t Token) string {
	if !t.Word {
		return t.Text
	}
	var b strings.Builder
	last := rune(0)
	for _, r := range t.Text {
		c := 'x'
		switch {
		case unicode.IsUpper(r):
			c = 'X'
		case unicode.IsDigit(r):
			c = 'd'
		}
		if c != last {
			b.WriteRune(c)
			last = c
		}
	}
	return b.String()
}

func suffix(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

func prefix(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

const nBuckets = 1 << 20

// sentence-ending tokens
func boundary(t Token) bool {
	return !t.Word && strings.ContainsAny(t.Text, ".!?:;\n\"(")
}

// features of token i, given the previous tag. drop hides dictionary
// features during training so that the model also learns from context.
func features(toks []Token, lows []string, i, prevTag int, lex Lexicon, drop func() bool) []uint32 {
	return featuresHide(toks, lows, i, prevTag, lex, drop, nil)
}

// featuresHide is features with some words' identities hidden (hide[j]):
// training hides name words so the model learns names it has never seen
// from shape, suffixes and context. Unseen words at prediction time behave
// the same way: their identity features carry no weight.
func featuresHide(toks []Token, lows []string, i, prevTag int, lex Lexicon, drop func() bool, hide []uint8) []uint32 {
	t := toks[i]
	lw := lows[i]
	hid := func(j int) bool { return hide != nil && j >= 0 && j < len(hide) && hide[j]&hideSelf != 0 }
	ctxHid := func(j int) bool { return hide != nil && j >= 0 && j < len(hide) && hide[j] != 0 }
	out := make([]uint32, 0, 64)
	add := func(parts ...string) { // FNV-1a over the concatenated parts
		h := uint32(2166136261)
		for _, p := range parts {
			for k := 0; k < len(p); k++ {
				h ^= uint32(p[k])
				h *= 16777619
			}
		}
		out = append(out, h&(nBuckets-1))
	}
	sh := shape(t)
	add("b")
	if !hid(i) {
		add("w=", lw)
		add("p3=", prefix(lw, 3))
	}
	add("sh=", sh)
	// Karakter üçlüleri: görülmemiş adları biçiminden tanımak için.
	if t.Word {
		w := "^" + lw + "$"
		var at [64]int
		n := 0
		for k := range w {
			if n < len(at) {
				at[n] = k
				n++
			}
		}
		for k := 0; k+3 <= n; k++ {
			end := len(w)
			if k+3 < n {
				end = at[k+3]
			}
			add("c3=", w[at[k]:end])
		}
	}
	add("s2=", suffix(lw, 2))
	add("s3=", suffix(lw, 3))
	add("s4=", suffix(lw, 4))
	add("len=", string(rune('0'+min(utf8.RuneCountInString(lw), 9))))
	if t.Suffix != "" {
		add("apos")
		add("apos=", t.Suffix)
	}
	if i == 0 || boundary(toks[i-1]) {
		add("first")
	}
	dict := func(tag string, w string) {
		if lex == nil || w == "" {
			return
		}
		for _, d := range []struct {
			k  string
			on bool
		}{{"G", lex.Given(w)}, {"A", lex.Ambiguous(w)}, {"S", lex.Surname(w)}, {"P", lex.Province(w)}, {"E", lex.Stop(w)}} {
			if d.on && (drop == nil || !drop()) {
				add(tag, d.k)
			}
		}
	}
	if !hid(i) {
		dict("d0", lw)
	}
	ctx := func(off int) (string, string, string, bool) {
		j := i + off
		if j < 0 || j >= len(toks) {
			return "<s>", "<s>", "", false
		}
		if ctxHid(j) {
			return "<?>", shape(toks[j]), suffix(lows[j], 3), toks[j].Cap
		}
		return lows[j], shape(toks[j]), suffix(lows[j], 3), toks[j].Cap
	}
	w1, sh1, s31, _ := ctx(-1)
	w2, sh2, _, _ := ctx(-2)
	n1, nsh1, ns31, ncap1 := ctx(1)
	n2, nsh2, _, _ := ctx(2)
	add("w-1=", w1)
	add("w-2=", w2)
	add("w+1=", n1)
	add("w+2=", n2)
	add("sh-1=", sh1)
	add("sh+1=", nsh1)
	add("sh-1|sh|sh+1=", sh1, "|", sh, "|", nsh1)
	add("w-1|sh=", w1, "|", sh)
	add("sh|w+1=", sh, "|", n1)
	add("s3-1=", s31)
	add("s3+1=", ns31)
	add("w-2|w-1=", w2, "|", w1)
	add("w+1|w+2=", n1, "|", n2)
	_ = sh2
	_ = nsh2
	if i > 0 && !ctxHid(i-1) {
		dict("d-1", lows[i-1])
	}
	if i+1 < len(toks) {
		if !ctxHid(i + 1) {
			dict("d+1", lows[i+1])
		}
		if ncap1 {
			add("cap+1")
		}
	}
	tag := string(rune('0' + prevTag))
	add("t-1=", tag)
	add("t-1|sh=", tag, "|", sh)
	if !hid(i) {
		add("t-1|w=", tag, "|", lw)
	}
	return out
}

// Model holds the weights: nBuckets x nTags.
type Model struct {
	W   []float32
	lex Lexicon
	// Threshold is the minimum score margin of a name's first word over O.
	Threshold float32
}

func (m *Model) scores(fs []uint32) [nTags]float32 {
	var s [nTags]float32
	for _, f := range fs {
		w := m.W[int(f)*nTags : int(f)*nTags+nTags]
		s[0] += w[0]
		s[1] += w[1]
		s[2] += w[2]
	}
	return s
}

// Span is a predicted name.
type Span struct {
	Start, End int
	Margin     float32 // score margin of the first word over O
}

// Predict returns the names in text.
func (m *Model) Predict(text string) []Span {
	toks := Tokenize(text)
	return m.predictTokens(toks, lowers(toks))
}

func lowers(toks []Token) []string {
	out := make([]string, len(toks))
	for i, t := range toks {
		out[i] = lower(t.Text)
	}
	return out
}

func (m *Model) tag(toks []Token, lows []string) ([]int, []float32) {
	tags := make([]int, len(toks))
	margins := make([]float32, len(toks))
	prev := O
	for i, t := range toks {
		if !t.Cap {
			prev = O
			continue
		}
		s := m.scores(features(toks, lows, i, prev, m.lex, nil))
		best := O
		for k := 1; k < nTags; k++ {
			if s[k] > s[best] {
				best = k
			}
		}
		if best == I && prev == O { // I yalnızca bir adın devamı olabilir
			best = B
			if s[O] >= s[B] {
				best = O
			}
		}
		tags[i] = best
		margins[i] = max(s[B], s[I]) - s[O]
		prev = best
	}
	return tags, margins
}

func (m *Model) predictTokens(toks []Token, lows []string) []Span {
	tags, margins := m.tag(toks, lows)
	var out []Span
	for i := 0; i < len(toks); i++ {
		if tags[i] != B {
			continue
		}
		j := i + 1
		for j < len(toks) && tags[j] == I {
			j++
		}
		if margins[i] >= m.Threshold {
			out = append(out, Span{toks[i].Start, toks[j-1].End, margins[i]})
		}
		i = j - 1
	}
	return out
}

// Example is a training sentence with its name spans (byte offsets).
type Example struct {
	Text  string
	Names [][2]int
}

func goldTags(toks []Token, names [][2]int) []int {
	tags := make([]int, len(toks))
	for _, n := range names {
		first := true
		for i, t := range toks {
			if t.Start >= n[0] && t.Start < n[1] && t.Word {
				if first {
					tags[i] = B
					first = false
				} else {
					tags[i] = I
				}
			}
		}
	}
	return tags
}

// Train fits an averaged perceptron. rnd returns uniform numbers in [0,1).
// Bits of the per-word hide mask used in training.
const (
	hideSelf uint8 = 1 // ad kelimesinin kimliği gizli
	hideCtx  uint8 = 2 // bağlam kelimesi gizli
)

func Train(data []Example, epochs int, lex Lexicon, dropRate, hideRate, ctxRate float64, rnd func() float64, shuffle func([]Example), progress func(epoch, errs, n int)) *Model {
	w := make([]float32, nBuckets*nTags)
	total := make([]float64, nBuckets*nTags) // sum of weights over time (lazy)
	stamp := make([]int, nBuckets*nTags)
	t := 1
	upd := func(f uint32, tag int, d float32) {
		k := int(f)*nTags + tag
		total[k] += float64(t-stamp[k]) * float64(w[k])
		stamp[k] = t
		w[k] += d
	}
	drop := func() bool { return rnd() < dropRate }
	for e := 0; e < epochs; e++ {
		shuffle(data)
		errs, n := 0, 0
		for _, ex := range data {
			toks := Tokenize(ex.Text)
			lows := lowers(toks)
			gold := goldTags(toks, ex.Names)
			hide := make([]uint8, len(toks))
			for i := range toks {
				if gold[i] != O && rnd() < hideRate {
					hide[i] |= hideSelf
				}
				if rnd() < ctxRate {
					hide[i] |= hideCtx
				}
			}
			prev := O
			for i, tk := range toks {
				if !tk.Cap {
					prev = O
					continue
				}
				fs := featuresHide(toks, lows, i, prev, lex, drop, hide)
				var s [nTags]float32
				for _, f := range fs {
					s[0] += w[int(f)*nTags]
					s[1] += w[int(f)*nTags+1]
					s[2] += w[int(f)*nTags+2]
				}
				pred := O
				for k := 1; k < nTags; k++ {
					if s[k] > s[pred] {
						pred = k
					}
				}
				n++
				if pred != gold[i] {
					errs++
					for _, f := range fs {
						upd(f, gold[i], 1)
						upd(f, pred, -1)
					}
				}
				prev = gold[i] // öğretmen zorlaması
				t++
			}
		}
		if progress != nil {
			progress(e+1, errs, n)
		}
	}
	avg := make([]float32, len(w))
	for k := range w {
		tot := total[k] + float64(t-stamp[k])*float64(w[k])
		avg[k] = float32(tot / float64(t))
	}
	return &Model{W: avg, lex: lex}
}

// SetLexicon attaches dictionary knowledge to a loaded model.
func (m *Model) SetLexicon(lex Lexicon) { m.lex = lex }

// Save writes the model as gzip: threshold, scale, then int8-quantised
// weights for the non-zero buckets (bucket index delta + 3 weights).
func (m *Model) Save(w io.Writer) error {
	var peak float32
	for _, v := range m.W {
		peak = max(peak, float32(math.Abs(float64(v))))
	}
	scale := peak / 127
	if scale == 0 {
		scale = 1
	}
	zw, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
	bw := func(v any) { binary.Write(zw, binary.LittleEndian, v) }
	bw([4]byte{'K', 'N', 'E', 'R'})
	bw(m.Threshold)
	bw(scale)
	last := 0
	var buf [binary.MaxVarintLen64]byte
	for b := 0; b < nBuckets; b++ {
		var q [nTags]int8
		nz := false
		for k := 0; k < nTags; k++ {
			q[k] = int8(math.Round(float64(m.W[b*nTags+k] / scale)))
			nz = nz || q[k] != 0
		}
		if !nz {
			continue
		}
		n := binary.PutUvarint(buf[:], uint64(b-last))
		zw.Write(buf[:n])
		bw(q)
		last = b
	}
	return zw.Close()
}

// Load reads a model written by Save.
func Load(data []byte) (*Model, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	if len(raw) < 12 || string(raw[:4]) != "KNER" {
		return nil, errors.New("ner: geçersiz model dosyası")
	}
	m := &Model{W: make([]float32, nBuckets*nTags)}
	m.Threshold = math.Float32frombits(binary.LittleEndian.Uint32(raw[4:]))
	scale := math.Float32frombits(binary.LittleEndian.Uint32(raw[8:]))
	r := bytes.NewReader(raw[12:])
	b := 0
	for r.Len() > 0 {
		d, err := binary.ReadUvarint(r)
		if err != nil {
			return nil, err
		}
		b += int(d)
		var q [nTags]int8
		if err := binary.Read(r, binary.LittleEndian, &q); err != nil {
			return nil, err
		}
		if b >= nBuckets {
			return nil, errors.New("ner: bozuk model dosyası")
		}
		for k := 0; k < nTags; k++ {
			m.W[b*nTags+k] = float32(q[k]) * scale
		}
	}
	return m, nil
}
