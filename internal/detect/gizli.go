package detect

import "regexp"

// Gizlenmiş e-posta: "ayse [at] ornek [dot] com", "ayse(at)ornek.com",
// "ali {AT} firma {nokta} com". The scan starts only at an "at" between
// brackets, then reads the parts around it, so ordinary text costs nothing.
var (
	obfAt     = regexp.MustCompile(`^[\[\(\{][ \t]*(?i:at|et)[ \t]*[\]\)\}]`)
	obfDomain = regexp.MustCompile(`^[ \t]*[A-Za-z0-9\-]+(?:(?:[ \t]*[\[\(\{][ \t]*(?i:dot|nokta)[ \t]*[\]\)\}][ \t]*|\.)[A-Za-z0-9\-]+)+`)
)

func isLocalByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '%' || c == '+' || c == '-'
}

func scanObfuscatedEmails(text string) []Finding {
	var out []Finding
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c != '[' && c != '(' && c != '{' {
			continue
		}
		at := obfAt.FindStringIndex(text[i:min(len(text), i+12)])
		if at == nil {
			continue
		}
		// Local part: letters before the bracket, spaces allowed in between.
		k := i
		for k > 0 && (text[k-1] == ' ' || text[k-1] == '\t') {
			k--
		}
		s := k
		for s > 0 && isLocalByte(text[s-1]) {
			s--
		}
		if s == k || !edgeBefore(text, s) {
			continue
		}
		rest := text[i+at[1] : min(len(text), i+at[1]+120)]
		d := obfDomain.FindStringIndex(rest)
		if d == nil {
			continue
		}
		e := i + at[1] + d[1]
		if !edgeAfter(text, e) {
			continue
		}
		out = append(out, Finding{Kind: EPOSTA, Category: Kisisel, Start: s, End: e,
			Detail: "gizlenmis", Value: text[s:e], prio: 40})
		i = e - 1
	}
	return out
}
