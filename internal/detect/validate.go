package detect

import (
	"strings"
	"unicode"
)

// digitsOnly returns only the ASCII digits of s.
func digitsOnly(s string) []int {
	out := make([]int, 0, len(s))
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= '0' && c <= '9' {
			out = append(out, int(c-'0'))
		}
	}
	return out
}

// ValidTCKN checks a Turkish national identity number (T.C. Kimlik No)
// with its official two-digit checksum.
func ValidTCKN(s string) bool {
	n := digitsOnly(s)
	if len(n) != 11 || n[0] == 0 {
		return false
	}
	odd := n[0] + n[2] + n[4] + n[6] + n[8]
	even := n[1] + n[3] + n[5] + n[7]
	if ((odd*7-even)%10+10)%10 != n[9] {
		return false
	}
	sum := 0
	for i := 0; i < 10; i++ {
		sum += n[i]
	}
	return sum%10 == n[10]
}

// ValidVKN checks a 10-digit Turkish tax identity number (Vergi Kimlik No).
func ValidVKN(s string) bool {
	n := digitsOnly(s)
	if len(n) != 10 {
		return false
	}
	sum := 0
	for i := 0; i < 9; i++ {
		tmp := (n[i] + 9 - i) % 10
		if tmp == 0 {
			continue
		}
		v := (tmp * (1 << (9 - i))) % 9
		if v == 0 {
			v = 9
		}
		sum += v
	}
	return (10-sum%10)%10 == n[9]
}

// ValidIBAN checks an IBAN with the ISO 13616 mod-97 rule. Turkish IBANs
// must also be exactly 26 characters.
func ValidIBAN(s string) bool {
	c := strings.ToUpper(strings.ReplaceAll(s, " ", ""))
	if len(c) < 15 || len(c) > 34 {
		return false
	}
	if !isUpper(c[0]) || !isUpper(c[1]) || !isDigit(c[2]) || !isDigit(c[3]) {
		return false
	}
	if c[:2] == "TR" && len(c) != 26 {
		return false
	}
	r := c[4:] + c[:4]
	rem := 0
	for i := 0; i < len(r); i++ {
		ch := r[i]
		switch {
		case isDigit(ch):
			rem = (rem*10 + int(ch-'0')) % 97
		case isUpper(ch):
			rem = (rem*100 + int(ch-'A'+10)) % 97
		default:
			return false
		}
	}
	return rem == 1
}

// ValidCard checks a payment card number with the Luhn algorithm.
func ValidCard(s string) bool {
	n := digitsOnly(s)
	if len(n) < 13 || len(n) > 19 {
		return false
	}
	// Kart ağlarının numara aralıkları (IIN): 2-6 ve Troy (9792). Barkodlar
	// (869… EAN-13) ve sipariş numaraları böylece elenir. 13 hane yalnız Visa'dır.
	if (n[0] < 2 || n[0] > 6) && !(len(n) >= 4 && n[0] == 9 && n[1] == 7 && n[2] == 9 && n[3] == 2) {
		return false
	}
	if len(n) == 13 && n[0] != 4 {
		return false
	}
	allSame := true
	for _, d := range n {
		if d != n[0] {
			allSame = false
			break
		}
	}
	if allSame {
		return false
	}
	sum := 0
	double := false
	for i := len(n) - 1; i >= 0; i-- {
		d := n[i]
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

// ValidMobile checks a Turkish mobile number: 10 significant digits
// starting with 5, optionally prefixed by 0 or +90.
func ValidMobile(s string) bool {
	n := trimPhonePrefix(digitsOnly(s))
	return len(n) == 10 && n[0] == 5
}

// ValidLandline checks a Turkish landline number with a 2xx-4xx area code.
func ValidLandline(s string) bool {
	n := trimPhonePrefix(digitsOnly(s))
	return len(n) == 10 && n[0] >= 2 && n[0] <= 4
}

func trimPhonePrefix(n []int) []int {
	if len(n) == 12 && n[0] == 9 && n[1] == 0 {
		return n[2:]
	}
	if len(n) == 11 && n[0] == 0 {
		return n[1:]
	}
	return n
}

// Normalize returns a canonical form of a sensitive value so that the
// same value written differently ("100 000 001 46" and "10000000146")
// maps to the same token and the same audit fingerprint.
func Normalize(v string) string {
	v = strings.TrimSpace(v)
	if strings.Contains(v, "@") {
		return strings.ToLowerSpecial(unicode.TurkishCase, v)
	}
	var b strings.Builder
	for _, r := range v {
		switch r {
		case ' ', '\t', '.', '-', '(', ')':
			continue
		}
		b.WriteRune(r)
	}
	return strings.ToUpperSpecial(unicode.TurkishCase, b.String())
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }
func isAlnumASCII(c byte) bool {
	return isDigit(c) || isUpper(c) || (c >= 'a' && c <= 'z')
}
