package detect

// Hızlı eşleşme. Go'nun regexp paketi büyük girdide (ve 500 komuttan büyük
// programlarda her zaman) Pike NFA kullanır: anahtar kelime alternatifleri
// metnin her baytında yeniden denenir ve 1 MB, saniyeler sürer.
//
// Burada her kural için regex'in hangi rune ile başlayabileceği,
// regexp/syntax ağacından çıkarılır. Tarama yalnızca bu rune'larla başlayan
// konumlarda, başa sabitlenmiş (^) kopyayla eşleşme dener. Kurallarda çapa
// veya kelime sınırı olmadığından (TestRulesHaveNoAnchors) bu, sabitlenmemiş
// aramanın bulacağı en soldaki eşleşmenin aynısını verir; eşdeğerlik
// TestFastMatchEqualsRegexp ile denetlenir.

import (
	"reflect"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// runeSet is a set of runes: a byte table for ASCII and sorted ranges above.
type runeSet struct {
	ascii  [128]bool
	ranges []rune // [lo0, hi0, lo1, hi1, ...], sorted, non-ASCII part only
}

func (s *runeSet) add(lo, hi rune) {
	for r := lo; r <= hi && r < 128; r++ {
		s.ascii[r] = true
	}
	if hi >= 128 {
		s.ranges = append(s.ranges, max(lo, 128), hi)
	}
}

func (s *runeSet) addFold(r rune) {
	s.add(r, r)
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		s.add(f, f)
	}
}

func (s *runeSet) has(r rune) bool {
	if r < 128 {
		return s.ascii[r]
	}
	i, _ := slices.BinarySearch(s.ranges, r) // first index with ranges[i] >= r
	if i < len(s.ranges) && s.ranges[i] == r {
		return true
	}
	return i%2 == 1 // r lies strictly inside [ranges[i-1], ranges[i]]
}

func (s *runeSet) normalize() {
	type rg struct{ lo, hi rune }
	var rs []rg
	for i := 0; i < len(s.ranges); i += 2 {
		rs = append(rs, rg{s.ranges[i], s.ranges[i+1]})
	}
	slices.SortFunc(rs, func(a, b rg) int { return int(a.lo - b.lo) })
	s.ranges = s.ranges[:0]
	for _, r := range rs {
		if n := len(s.ranges); n > 0 && r.lo <= s.ranges[n-1]+1 {
			s.ranges[n-1] = max(s.ranges[n-1], r.hi)
			continue
		}
		s.ranges = append(s.ranges, r.lo, r.hi)
	}
}

// first adds the runes a match of re can start with and reports whether re
// can match the empty string. ok is false when the set cannot be computed.
func first(re *syntax.Regexp, s *runeSet) (nullable, ok bool) {
	switch re.Op {
	case syntax.OpLiteral:
		if len(re.Rune) == 0 {
			return true, true
		}
		if re.Flags&syntax.FoldCase != 0 {
			s.addFold(re.Rune[0])
		} else {
			s.add(re.Rune[0], re.Rune[0])
		}
		return false, true
	case syntax.OpCharClass:
		for i := 0; i < len(re.Rune); i += 2 {
			s.add(re.Rune[i], re.Rune[i+1])
		}
		return false, true
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		s.add(0, unicode.MaxRune)
		return false, true
	case syntax.OpEmptyMatch:
		return true, true
	case syntax.OpCapture, syntax.OpPlus:
		return first(re.Sub[0], s)
	case syntax.OpStar, syntax.OpQuest:
		_, ok := first(re.Sub[0], s)
		return true, ok
	case syntax.OpRepeat:
		n, ok := first(re.Sub[0], s)
		return n || re.Min == 0, ok
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			n, ok := first(sub, s)
			if !ok {
				return false, false
			}
			if !n {
				return false, true
			}
		}
		return true, true
	case syntax.OpAlternate:
		nullable := false
		for _, sub := range re.Sub {
			n, ok := first(sub, s)
			if !ok {
				return false, false
			}
			nullable = nullable || n
		}
		return nullable, true
	}
	return false, false // çapa, kelime sınırı vb.: hızlı yol kullanılmaz
}

// prepare builds the fast path of a rule; rules it cannot handle keep the
// plain regexp search.
func (r *rule) prepare() {
	tree, err := syntax.Parse(r.re.String(), syntax.Perl)
	if err != nil {
		return
	}
	var s runeSet
	nullable, ok := first(tree.Simplify(), &s)
	if !ok || nullable {
		return
	}
	s.normalize()
	r.firstSet = &s
	r.anchored = regexp.MustCompile(`^(?:` + r.re.String() + `)`)
	// Değer grubu eşleşmenin başıysa ve kural kelime başı istiyorsa, kelime
	// ortasındaki adaylar hiç denenmez (accept onları zaten reddederdi).
	r.wordStart = r.trigger ||
		(r.start || r.edges) && !r.trimLead && (r.group == 0 || r.group == 1 && tree.Op == syntax.OpCapture && tree.Cap == 1)
	// X+ ile başlayan kurallar (e-posta): c'de eşleşme yoksa aynı X dizisinin
	// sonraki konumlarında da yoktur, çünkü X+ yalnızca dizinin sonuna kadar
	// uzanabilir ve kısalan önek yeni bir bitiş noktası açmaz.
	// Aynı akıl yürütme X[Y]* başlangıcı için de geçerlidir, X ⊆ Y ise
	// (adres kurallarındaki \p{L}[\p{L}\d]*): sonraki konumdan erişilebilen
	// bitişler, öncekinden erişilebilenlerin alt kümesidir.
	simple := tree.Simplify()
	for simple.Op == syntax.OpCapture {
		simple = simple.Sub[0]
	}
	if simple.Op == syntax.OpConcat {
		h := simple.Sub[0]
		switch {
		case h.Op == syntax.OpPlus && h.Sub[0].Op == syntax.OpCharClass:
			r.runSkip = sameSet(classSet(h.Sub[0]), s)
		case h.Op == syntax.OpCharClass && len(simple.Sub) > 1 && simple.Sub[1].Op == syntax.OpStar &&
			simple.Sub[1].Sub[0].Op == syntax.OpCharClass:
			x, y := classSet(h), classSet(simple.Sub[1].Sub[0])
			r.runSkip = sameSet(x, s) && x.subsetOf(y)
		}
	}
	// Zorunlu sabit metin: her eşleşmede geçen en uzun büyük/küçük harf
	// duyarlı parça ("Mah"). Adaydan sonra hiç geçmiyorsa arama biter.
	r.must = required(tree.Simplify())
	// İkinci rune süzgeci: kelime alternatiflerinde ("kanser|tümör|…") aday
	// konumun ilk iki rune'u, alternatiflerin ilk iki konumuna uymalıdır.
	if seq, _ := lead(tree.Simplify()); len(seq) >= 2 {
		seq[1].normalize()
		r.second = &seq[1]
	}
}

// required returns the longest case-sensitive literal that every match of re
// contains, or "" (only literals directly on the top-level concatenation).
func required(re *syntax.Regexp) string {
	for re.Op == syntax.OpCapture {
		re = re.Sub[0]
	}
	best := ""
	consider := func(x *syntax.Regexp) {
		for x.Op == syntax.OpCapture {
			x = x.Sub[0]
		}
		if x.Op == syntax.OpLiteral && x.Flags&syntax.FoldCase == 0 && len(string(x.Rune)) > len(best) {
			best = string(x.Rune)
		}
	}
	if re.Op == syntax.OpConcat {
		for _, sub := range re.Sub {
			consider(sub)
		}
	} else {
		consider(re)
	}
	if len(best) < 2 {
		return ""
	}
	return best
}

func classSet(re *syntax.Regexp) runeSet {
	var s runeSet
	first(re, &s)
	s.normalize()
	return s
}

func sameSet(a, b runeSet) bool { return reflect.DeepEqual(a, b) }

// subsetOf reports whether every rune of s is in t.
func (s *runeSet) subsetOf(t runeSet) bool {
	for i, in := range s.ascii {
		if in && !t.ascii[i] {
			return false
		}
	}
	for i := 0; i < len(s.ranges); i += 2 {
		lo, hi := s.ranges[i], s.ranges[i+1]
		j, _ := slices.BinarySearch(t.ranges, lo)
		if j < len(t.ranges) && t.ranges[j] == lo && j%2 == 0 {
			j++ // lo, bir aralığın başı: bitişi j'de
		} else if j%2 == 0 {
			return false // lo hiçbir aralığın içinde değil
		}
		if hi > t.ranges[j] {
			return false
		}
	}
	return true
}

// lead returns the rune sets that the first positions of every match must
// belong to (at most two), and whether re is entirely such fixed positions.
func lead(re *syntax.Regexp) ([]runeSet, bool) {
	switch re.Op {
	case syntax.OpLiteral:
		var out []runeSet
		for _, c := range re.Rune[:min(2, len(re.Rune))] {
			var s runeSet
			if re.Flags&syntax.FoldCase != 0 {
				s.addFold(c)
			} else {
				s.add(c, c)
			}
			out = append(out, s)
		}
		return out, len(re.Rune) <= 2
	case syntax.OpCharClass:
		return []runeSet{classSet(re)}, true
	case syntax.OpCapture:
		return lead(re.Sub[0])
	case syntax.OpConcat:
		var out []runeSet
		for _, sub := range re.Sub {
			p, full := lead(sub)
			out = append(out, p...)
			if len(out) >= 2 || !full {
				return out[:min(2, len(out))], false
			}
		}
		return out, true
	case syntax.OpAlternate:
		var out []runeSet
		for i, sub := range re.Sub {
			p, _ := lead(sub)
			if i == 0 {
				out = p
				continue
			}
			out = out[:min(len(out), len(p))]
			for k := range out {
				out[k].merge(p[k])
			}
		}
		return out, false
	}
	return nil, false
}

func (s *runeSet) merge(t runeSet) {
	for i, in := range t.ascii {
		s.ascii[i] = s.ascii[i] || in
	}
	s.ranges = append(s.ranges, t.ranges...)
	s.normalize()
}

// next returns the submatch indexes of the leftmost match at or after pos,
// relative to text, like r.re.FindStringSubmatchIndex(text[pos:]) shifted by pos.
func (r *rule) next(text string, pos int) []int {
	if r.firstSet == nil {
		loc := r.re.FindStringSubmatchIndex(text[pos:])
		shift(loc, pos)
		return loc
	}
	mustAt := -1
	for c := pos; c < len(text); {
		if r.must != "" && mustAt < c {
			i := strings.Index(text[c:], r.must)
			if i < 0 {
				return nil // zorunlu parça kalmadı: bundan sonra eşleşme yok
			}
			mustAt = c + i
		}
		ch, size := rune(text[c]), 1
		if ch >= utf8.RuneSelf {
			ch, size = utf8.DecodeRuneInString(text[c:])
		}
		if r.firstSet.has(ch) && (!r.wordStart || edgeBefore(text, c)) && r.secondOK(text, c+size) {
			if loc := r.anchored.FindStringSubmatchIndex(text[c:]); loc != nil {
				shift(loc, c)
				return loc
			}
			if r.runSkip {
				for c += size; c < len(text); c += size {
					ch, size = utf8.DecodeRuneInString(text[c:])
					if !r.firstSet.has(ch) {
						break
					}
				}
				continue
			}
		}
		c += size
	}
	return nil
}

func (r *rule) secondOK(text string, i int) bool {
	if r.second == nil {
		return true
	}
	if i >= len(text) {
		return false
	}
	ch := rune(text[i])
	if ch >= utf8.RuneSelf {
		ch, _ = utf8.DecodeRuneInString(text[i:])
	}
	return r.second.has(ch)
}

func shift(loc []int, by int) {
	for i := range loc {
		if loc[i] >= 0 {
			loc[i] += by
		}
	}
}
