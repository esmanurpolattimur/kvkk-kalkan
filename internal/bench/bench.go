// Package bench evaluates the detector on TR-PII-Bench.
//
// Data format: one example per line, tab separated:
//
//	grup <TAB> alan <TAB> id <TAB> metin
//
// Gold spans are written inline as [[TUR|değer]]. OZEL and ENJEKSIYON
// are request-level signals and are scored per document, not per span.
package bench

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

// Label is one gold span.
type Label struct {
	Kind       detect.Kind
	Start, End int
	Value      string
}

// Example is one labelled text.
type Example struct {
	ID, Grup, Alan, Text string
	Labels               []Label
}

var markup = regexp.MustCompile(`\[\[([A-Z]+)\|(.*?)\]\]`)

// ParseText strips inline markup and returns plain text and labels.
func ParseText(s string) (string, []Label, error) {
	var b strings.Builder
	var labels []Label
	last := 0
	for _, m := range markup.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(s[last:m[0]])
		kind := detect.Kind(s[m[2]:m[3]])
		val := s[m[4]:m[5]]
		if !validKind(kind) {
			return "", nil, fmt.Errorf("bilinmeyen etiket %q", kind)
		}
		start := b.Len()
		b.WriteString(val)
		labels = append(labels, Label{kind, start, b.Len(), val})
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String(), labels, nil
}

func validKind(k detect.Kind) bool {
	switch k {
	case detect.TCKN, detect.VKN, detect.IBAN, detect.KART, detect.TELEFON, detect.EPOSTA,
		detect.KISI, detect.ADRES, detect.SIR, detect.OZEL, detect.ENJEKSIYON:
		return true
	}
	return false
}

// Load reads a TR-PII-Bench file.
func Load(path string) ([]Example, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Example
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "\t", 4)
		if len(parts) != 4 {
			return nil, fmt.Errorf("%s:%d: 4 sütun bekleniyordu", path, n)
		}
		text, labels, err := ParseText(parts[3])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		out = append(out, Example{ID: parts[2], Grup: parts[0], Alan: parts[1], Text: text, Labels: labels})
	}
	return out, sc.Err()
}

// Stats counts matches for one kind.
type Stats struct{ TP, FP, FN, Exact int }

func (s Stats) Precision() float64 { return ratio(s.TP, s.TP+s.FP) }
func (s Stats) Recall() float64    { return ratio(s.TP, s.TP+s.FN) }
func (s Stats) F1() float64 {
	p, r := s.Precision(), s.Recall()
	if p+r == 0 {
		return 0
	}
	return 2 * p * r / (p + r)
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

// Miss is an error worth reading.
type Miss struct {
	ID, Tip, Tur, Deger, Metin string
}

// Result is the outcome of an evaluation.
type Result struct {
	Docs       int
	Spans      map[detect.Kind]*Stats
	Signals    map[detect.Kind]*Stats
	Groups     map[string]*Stats // span-level, all kinds pooled
	Gold       int               // gold maskable spans
	Leaked     int               // gold spans not covered by any prediction of any kind
	Spurious   int               // predictions overlapping no gold span at all
	NegDocs    int               // zor_negatif documents
	NegDocsHit int               // ... with at least one spurious mask
	Misses     []Miss
}

func overlap(a0, a1, b0, b1 int) bool { return a0 < b1 && b0 < a1 }

// Evaluate runs the detector on every example.
//
// Matching is lenient on span bounds and strict on kind: a gold span is
// found if a prediction of the same kind overlaps it; a prediction is a
// false positive if it overlaps no gold span of its kind. Exact counts
// gold spans whose bounds were hit exactly. Leaked measures privacy
// directly: gold values left without any mask.
func Evaluate(exs []Example) Result {
	return EvaluateWith(exs, func(ex Example) []detect.Finding { return detect.Scan(ex.Text) })
}

// EvaluateWith scores the findings of any detector (e.g. another tool's
// predictions loaded from a file) with the same rules as Evaluate.
func EvaluateWith(exs []Example, scan func(Example) []detect.Finding) Result {
	r := Result{Spans: map[detect.Kind]*Stats{}, Signals: map[detect.Kind]*Stats{}, Groups: map[string]*Stats{}}
	get := func(m map[detect.Kind]*Stats, k detect.Kind) *Stats {
		if m[k] == nil {
			m[k] = &Stats{}
		}
		return m[k]
	}
	for _, ex := range exs {
		r.Docs++
		g := r.Groups[ex.Grup]
		if g == nil {
			g = &Stats{}
			r.Groups[ex.Grup] = g
		}
		var preds []detect.Finding
		predSignal := map[detect.Kind]bool{}
		for _, f := range scan(ex) {
			if f.End > len(ex.Text) {
				f.End = len(ex.Text)
			}
			if f.Value == "" && f.Start < f.End {
				f.Value = ex.Text[f.Start:f.End]
			}
			if f.Kind.Maskable() {
				preds = append(preds, f)
			} else {
				predSignal[f.Kind] = true
			}
		}
		var gold []Label
		goldSignal := map[detect.Kind]bool{}
		for _, l := range ex.Labels {
			if l.Kind.Maskable() {
				gold = append(gold, l)
			} else {
				goldSignal[l.Kind] = true
			}
		}

		for _, l := range gold {
			r.Gold++
			found, exact, covered := false, false, false
			for _, p := range preds {
				if !overlap(l.Start, l.End, p.Start, p.End) {
					continue
				}
				covered = true
				if p.Kind == l.Kind {
					found = true
					exact = exact || (p.Start == l.Start && p.End == l.End)
				}
			}
			s := get(r.Spans, l.Kind)
			if found {
				s.TP++
				g.TP++
				if exact {
					s.Exact++
				}
			} else {
				s.FN++
				g.FN++
				r.Misses = append(r.Misses, Miss{ex.ID, "kaçırıldı", string(l.Kind), l.Value, ex.Text})
			}
			if !covered {
				r.Leaked++
			}
		}
		spuriousHere := false
		for _, p := range preds {
			sameKind, any := false, false
			for _, l := range gold {
				if overlap(l.Start, l.End, p.Start, p.End) {
					any = true
					sameKind = sameKind || l.Kind == p.Kind
				}
			}
			if !sameKind {
				get(r.Spans, p.Kind).FP++
				g.FP++
				r.Misses = append(r.Misses, Miss{ex.ID, "yanlış_alarm", string(p.Kind), p.Value, ex.Text})
			}
			if !any {
				r.Spurious++
				spuriousHere = true
			}
		}
		if ex.Grup == "zor_negatif" {
			r.NegDocs++
			if spuriousHere {
				r.NegDocsHit++
			}
		}

		for _, k := range []detect.Kind{detect.OZEL, detect.ENJEKSIYON} {
			s := get(r.Signals, k)
			switch {
			case goldSignal[k] && predSignal[k]:
				s.TP++
			case goldSignal[k]:
				s.FN++
				r.Misses = append(r.Misses, Miss{ex.ID, "kaçırıldı", string(k), "(belge)", ex.Text})
			case predSignal[k]:
				s.FP++
				r.Misses = append(r.Misses, Miss{ex.ID, "yanlış_alarm", string(k), "(belge)", ex.Text})
			}
		}
	}
	return r
}

// Markdown renders the result as tables.
func (r Result) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%d belge, %d etiketli değer.** Sızıntı (hiç maskelenmeyen değer): **%d / %d (%%%.1f)**. "+
		"Zor negatif belgelerde yanlış maskeleme: **%d / %d (%%%.1f)**.\n\n",
		r.Docs, r.Gold, r.Leaked, r.Gold, 100*ratio(r.Leaked, r.Gold),
		r.NegDocsHit, r.NegDocs, 100*ratio(r.NegDocsHit, r.NegDocs))

	b.WriteString("| Tür | Kesinlik | Duyarlılık | F1 | Tam sınır | TP | FP | FN |\n|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, k := range sortedKinds(r.Spans) {
		s := r.Spans[k]
		fmt.Fprintf(&b, "| %s | %.3f | %.3f | %.3f | %.3f | %d | %d | %d |\n",
			k, s.Precision(), s.Recall(), s.F1(), ratio(s.Exact, s.TP), s.TP, s.FP, s.FN)
	}
	b.WriteString("\nBelge düzeyi sinyaller:\n\n| Sinyal | Kesinlik | Duyarlılık | F1 | TP | FP | FN |\n|---|---:|---:|---:|---:|---:|---:|\n")
	for _, k := range sortedKinds(r.Signals) {
		s := r.Signals[k]
		fmt.Fprintf(&b, "| %s | %.3f | %.3f | %.3f | %d | %d | %d |\n", k, s.Precision(), s.Recall(), s.F1(), s.TP, s.FP, s.FN)
	}
	b.WriteString("\nGruplara göre (tüm türler birlikte):\n\n| Grup | Kesinlik | Duyarlılık | F1 | TP | FP | FN |\n|---|---:|---:|---:|---:|---:|---:|\n")
	var gs []string
	for g := range r.Groups {
		gs = append(gs, g)
	}
	sort.Strings(gs)
	for _, g := range gs {
		s := r.Groups[g]
		fmt.Fprintf(&b, "| %s | %.3f | %.3f | %.3f | %d | %d | %d |\n", g, s.Precision(), s.Recall(), s.F1(), s.TP, s.FP, s.FN)
	}
	return b.String()
}

func sortedKinds(m map[detect.Kind]*Stats) []detect.Kind {
	var ks []detect.Kind
	for k := range m {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool { return ks[i] < ks[j] })
	return ks
}
