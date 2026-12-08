// Command uret expands bench/kaynak/sablonlar.tsv into the TR-PII-Bench
// data file. Output is deterministic for a given seed, so anyone can
// regenerate and verify the published file.
//
//	go run ./bench/uret -tohum 42 > bench/veri/tr-pii-bench-v1.tsv
package main

import (
	"bufio"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
)

// Adlar: generator lists are separate from the detector's dictionary.
// "Yaygın" names overlap with it on purpose (realistic); "nadir" names
// are chosen to be outside it, to measure recall honestly.
var (
	commonGiven = []string{"Ayşe", "Mehmet", "Fatma", "Mustafa", "Emine", "Ahmet", "Zeynep", "Hüseyin",
		"Elif", "Hasan", "Merve", "İbrahim", "Büşra", "Murat", "Esra", "Emre", "Gizem", "Burak", "Ayşe Nur", "Mehmet Ali"}
	commonSur = []string{"Yılmaz", "Kaya", "Demir", "Şahin", "Çelik", "Yıldız", "Öztürk", "Aydın", "Özdemir",
		"Arslan", "Doğan", "Kılıç", "Aslan", "Çetin", "Koç", "Kurt", "Polat", "Korkmaz", "Erdoğan", "Yavuz"}
	rareGiven = []string{"Yekta", "Tuğrul", "Ilgaz", "Alaz", "Eflin", "Duru", "Aral", "Toygar", "Bengisu",
		"Mira", "Atlas", "Doruk", "Lavin", "Ilgın", "Asya", "Kayra", "Rüzgar", "Nehir", "Çağıl", "Öykü"}
	rareSur = []string{"Akalın", "Bayındır", "Tanrıverdi", "Kantarcı", "Gezgin", "Ertem", "Dalkılıç",
		"Pehlivan", "Çobanoğlu", "Taşçı", "Ilıcak", "Özsoy", "Karabacak", "Sevindik", "Uzunhasan"}
	mahalle  = []string{"Cumhuriyet", "Atatürk", "Yenişehir", "Bahçelievler", "Fatih", "Kültür", "Esentepe"}
	sokak    = []string{"Gül", "Lale", "Çınar", "Menekşe", "Papatya", "Akasya"}
	cadde    = []string{"İstiklal", "Bağdat", "Cumhuriyet", "Gazi", "Kazım Karabekir"}
	ilceIl   = []string{"Kadıköy/İstanbul", "Çankaya/Ankara", "Bornova/İzmir", "Nilüfer/Bursa", "Konyaaltı/Antalya", "Selçuklu/Konya"}
	postaIl  = []string{"34710 Kadıköy/İstanbul", "06420 Çankaya/Ankara", "35040 Bornova/İzmir"}
	domains  = []string{"ornek.com.tr", "posta.net", "firma.com.tr", "kurum.org.tr"}
	asciiMap = strings.NewReplacer("ç", "c", "ğ", "g", "ı", "i", "İ", "i", "ö", "o", "ş", "s", "ü", "u",
		"Ç", "c", "Ğ", "g", "Ö", "o", "Ş", "s", "Ü", "u", " ", "")
)

type gen struct{ r *rand.Rand }

func (g gen) pick(xs []string) string { return xs[g.r.IntN(len(xs))] }
func (g gen) digits(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteByte(byte('0' + g.r.IntN(10)))
	}
	return b.String()
}

func (g gen) tckn() string {
	d := make([]int, 11)
	d[0] = 1 + g.r.IntN(9)
	for i := 1; i < 9; i++ {
		d[i] = g.r.IntN(10)
	}
	odd := d[0] + d[2] + d[4] + d[6] + d[8]
	even := d[1] + d[3] + d[5] + d[7]
	d[9] = ((odd*7-even)%10 + 10) % 10
	sum := 0
	for i := 0; i < 10; i++ {
		sum += d[i]
	}
	d[10] = sum % 10
	var b strings.Builder
	for _, x := range d {
		b.WriteByte(byte('0' + x))
	}
	return b.String()
}

func bump(s string, i int) string { // change one digit, keep it a digit
	b := []byte(s)
	b[i] = byte('0' + (int(b[i]-'0')+1+0)%10)
	return string(b)
}

func mod97(s string) int {
	rem := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			rem = (rem*10 + int(c-'0')) % 97
		} else {
			rem = (rem*100 + int(c-'A'+10)) % 97
		}
	}
	return rem
}

func (g gen) iban() string {
	bban := g.digits(5) + "0" + g.digits(16)
	return fmt.Sprintf("TR%02d%s", 98-mod97(bban+"TR00"), bban)
}

func group4(s string) string {
	var parts []string
	for i := 0; i < len(s); i += 4 {
		parts = append(parts, s[i:min(i+4, len(s))])
	}
	return strings.Join(parts, " ")
}

func luhnDigit(body string) int {
	sum := 0
	double := true
	for i := len(body) - 1; i >= 0; i-- {
		d := int(body[i] - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return (10 - sum%10) % 10
}

func (g gen) card() string {
	prefix := g.pick([]string{"4", "5" + strconv.Itoa(1+g.r.IntN(5)), "9792"})
	body := prefix + g.digits(15-len(prefix))
	return body + strconv.Itoa(luhnDigit(body))
}

func (g gen) cardFmt(c string) string {
	switch g.r.IntN(3) {
	case 0:
		return group4(c)
	case 1:
		return strings.ReplaceAll(group4(c), " ", "-")
	}
	return c
}

func (g gen) vkn() string {
	for {
		nine := g.digits(9)
		for d := 0; d <= 9; d++ {
			c := nine + strconv.Itoa(d)
			if validVKN(c) {
				return c
			}
		}
	}
}

func validVKN(s string) bool {
	sum := 0
	for i := 0; i < 9; i++ {
		tmp := (int(s[i]-'0') + 9 - i) % 10
		if tmp == 0 {
			continue
		}
		v := (tmp * (1 << (9 - i))) % 9
		if v == 0 {
			v = 9
		}
		sum += v
	}
	return (10-sum%10)%10 == int(s[9]-'0')
}

func (g gen) mobile() string {
	n := "5" + strconv.Itoa(g.r.IntN(6)) + g.digits(8)
	a, b, c, d := n[:3], n[3:6], n[6:8], n[8:]
	switch g.r.IntN(5) {
	case 0:
		return "0" + a + " " + b + " " + c + " " + d
	case 1:
		return "+90 " + a + " " + b + " " + c + " " + d
	case 2:
		return "+90 (" + a + ") " + b + " " + c + d
	case 3:
		return "0" + a + "-" + b + "-" + c + "-" + d
	}
	return n
}

func (g gen) landline() string {
	area := g.pick([]string{"212", "216", "312", "232", "224", "242"})
	n := g.digits(7)
	if g.r.IntN(2) == 0 {
		return "0" + area + " " + n[:3] + " " + n[3:5] + " " + n[5:]
	}
	return "+90 " + area + " " + n[:3] + " " + n[3:]
}

func (g gen) name(rare bool) string {
	if rare {
		return g.pick(rareGiven) + " " + g.pick(rareSur)
	}
	return g.pick(commonGiven) + " " + g.pick(commonSur)
}

func (g gen) email() string {
	return strings.ToLower(asciiMap.Replace(g.pick(commonGiven))) + "." +
		strings.ToLower(asciiMap.Replace(g.pick(commonSur))) + strconv.Itoa(g.r.IntN(100)) + "@" + g.pick(domains)
}

func (g gen) address() string {
	no := strconv.Itoa(1+g.r.IntN(120)) + "/" + strconv.Itoa(1+g.r.IntN(20))
	switch g.r.IntN(3) {
	case 0:
		return g.pick(mahalle) + " Mahallesi " + g.pick(sokak) + " Sokak No: " + no + " " + g.pick(ilceIl)
	case 1:
		return g.pick(cadde) + " Cad. No:" + no + ", " + g.pick(ilceIl)
	}
	return g.pick(mahalle) + " Mah. " + g.pick(sokak) + " Sk. No " + no + " " + g.pick(postaIl)
}

func label(kind, v string) string { return "[[" + kind + "|" + v + "]]" }

func (g gen) fill(tmpl string) string {
	repl := map[string]func() string{
		"{TCKN}":          func() string { return label("TCKN", g.tckn()) },
		"{TCKN_BOSLUKLU}": func() string { t := g.tckn(); return label("TCKN", t[:3]+" "+t[3:6]+" "+t[6:9]+" "+t[9:]) },
		"{TCKN_GECERSIZ}": func() string { return bump(g.tckn(), 10) },
		"{VKN}":           func() string { return label("VKN", g.vkn()) },
		"{IBAN}":          func() string { return label("IBAN", g.iban()) },
		"{IBAN_GRUPLU}":   func() string { return label("IBAN", group4(g.iban())) },
		"{IBAN_GECERSIZ}": func() string { return bump(g.iban(), 12) },
		"{KART}":          func() string { return label("KART", g.cardFmt(g.card())) },
		"{KART_GECERSIZ}": func() string { return g.cardFmt(bump(g.card(), 15)) },
		"{CEP}":           func() string { return label("TELEFON", g.mobile()) },
		"{SABIT}":         func() string { return label("TELEFON", g.landline()) },
		"{EPOSTA}":        func() string { return label("EPOSTA", g.email()) },
		"{AD}":            func() string { return label("KISI", g.name(false)) },
		"{AD_NADIR}":      func() string { return label("KISI", g.name(true)) },
		"{ADRES}":         func() string { return label("ADRES", g.address()) },
		"{SAYI11}":        func() string { return bump(g.tckn(), 9) },
		"{SAYI12}":        func() string { return strconv.Itoa(1+g.r.IntN(9)) + g.digits(11) },
	}
	out := tmpl
	for {
		i := strings.Index(out, "{")
		if i < 0 {
			return out
		}
		j := strings.Index(out[i:], "}")
		if j < 0 {
			return out
		}
		key := out[i : i+j+1]
		f, ok := repl[key]
		if !ok {
			fmt.Fprintf(os.Stderr, "bilinmeyen yer tutucu %s\n", key)
			os.Exit(1)
		}
		out = out[:i] + f() + out[i+j+1:]
	}
}

func main() {
	seed := flag.Uint64("tohum", 42, "rastgelelik tohumu")
	src := flag.String("kaynak", "bench/kaynak/sablonlar.tsv", "şablon dosyası")
	flag.Parse()
	g := gen{rand.New(rand.NewPCG(*seed, *seed^0x9e3779b97f4a7c15))}

	f, err := os.Open(*src)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()
	fmt.Fprintf(w, "# TR-PII-Bench v1 — tohum %d. Üreten: go run ./bench/uret -tohum %d\n", *seed, *seed)
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p := strings.SplitN(line, "\t", 4)
		if len(p) != 4 {
			fmt.Fprintln(os.Stderr, "bozuk satır:", line)
			os.Exit(1)
		}
		rep, _ := strconv.Atoi(p[2])
		for i := 0; i < rep; i++ {
			n++
			fmt.Fprintf(w, "%s\t%s\t%04d\t%s\n", p[0], p[1], n, g.fill(p[3]))
		}
	}
}
