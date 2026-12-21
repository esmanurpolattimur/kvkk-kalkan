// Command egit trains the embedded Turkish person-name model.
//
//	go run ./internal/ner/egit -veri train.jsonl -cikti internal/detect/model/kisi.ner
//
// Training data: BTX24/turkish-privacy-pii-ner (CC-BY-4.0), train.jsonl,
// https://huggingface.co/datasets/BTX24/turkish-privacy-pii-ner
// Only "private_person" spans are used. 10% is held out to choose the
// decision threshold; the TR-PII-Bench and TR-NER-Elle test sets are never seen.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/ner"
)

func main() {
	in := flag.String("veri", "", "BTX24 train.jsonl")
	out := flag.String("cikti", "internal/detect/model/kisi.ner", "model dosyası")
	epochs := flag.Int("tur", 8, "eğitim turu")
	drop := flag.Float64("dusur", 0.5, "sözlük özelliklerini gizleme olasılığı")
	seed := flag.Uint64("tohum", 42, "rastgelelik tohumu")
	hideRate := flag.Float64("gizle", 0.5, "ad kelimelerinin kimliğini gizleme olasılığı")
	ctxRate := flag.Float64("baglam", 0.4, "bağlam kelimelerini gizleme olasılığı")
	negN := flag.Int("negatif", 60000, "üretilecek negatif / ek örnek sayısı")
	valOut := flag.String("ek-dogrulama", "", "ek verinin doğrulama payını kalkan olc biçiminde bu dosyaya yaz (ayar için)")
	extra := flag.String("ek", "", "aynı biçimde ek veri (ör. turkish-wikiNER train bölümünden dönüştürülmüş)")
	flag.Parse()

	f, err := os.Open(*in)
	if err != nil {
		log.Fatal(err)
	}
	h := sha256.New()
	data := readBTX(io.TeeReader(f, h))
	f.Close()
	log.Printf("veri: %d cümle, sha256 %s", len(data), hex.EncodeToString(h.Sum(nil))[:16])

	rng := rand.New(rand.NewPCG(*seed, *seed))
	rng.Shuffle(len(data), func(i, j int) { data[i], data[j] = data[j], data[i] })
	cut := len(data) / 10
	val, train := data[:cut], data[cut:]

	// Ek veri (gerçek cümleler) ayrı bir doğrulama payıyla eklenir, böylece
	// iki kaynaktaki başarı ayrı görülür.
	var valExtra []ner.Example
	if *extra != "" {
		ef, err := os.Open(*extra)
		if err != nil {
			log.Fatal(err)
		}
		eh := sha256.New()
		ed := readBTX(io.TeeReader(ef, eh))
		ef.Close()
		log.Printf("ek veri: %d cümle, sha256 %s", len(ed), hex.EncodeToString(eh.Sum(nil))[:16])
		rng.Shuffle(len(ed), func(i, j int) { ed[i], ed[j] = ed[j], ed[i] })
		ec := len(ed) / 10
		valExtra = ed[:ec]
		train = append(train, ed[ec:]...)
		if *valOut != "" {
			if err := writeBench(*valOut, valExtra); err != nil {
				log.Fatal(err)
			}
		}
	}

	train = append(train, synth(train, *negN, rng)...)
	log.Printf("eğitim: %d cümle (üretilmiş ek örnekler dahil)", len(train))
	m := ner.Train(train, *epochs, detect.Lexicon(), *drop, *hideRate, *ctxRate, rng.Float64,
		func(d []ner.Example) { rng.Shuffle(len(d), func(i, j int) { d[i], d[j] = d[j], d[i] }) },
		func(e, errs, n int) {
			log.Printf("tur %d: hata %d / %d (%.2f%%)", e, errs, n, 100*float64(errs)/float64(n))
		})

	// Eşik: doğrulama kümesinde F1'i en yüksek yapan (kesinlik >= 0,95 şartıyla) marj.
	best, bestF := float32(0), -1.0
	fmt.Println("eşik  kesinlik  duyarlılık  F1")
	for _, th := range []float32{-2, 0, 2, 4, 6, 8, 10, 12, 15, 20} {
		m.Threshold = th
		p, r := evaluate(m, append(append([]ner.Example{}, val...), valExtra...))
		f1 := 2 * p * r / max(p+r, 1e-9)
		fmt.Printf("%5.1f  %.3f     %.3f       %.3f\n", th, p, r, f1)
		if p >= 0.95 && f1 > bestF {
			best, bestF = th, f1
		}
	}
	m.Threshold = best
	log.Printf("seçilen eşik %.1f", best)
	o, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	if err := m.Save(o); err != nil {
		log.Fatal(err)
	}
	o.Close()
	raw, _ := os.ReadFile(*out)
	re, err := ner.Load(raw)
	if err != nil {
		log.Fatal(err)
	}
	re.SetLexicon(detect.Lexicon())
	p0, r0 := evaluate(m, val)
	p1, r1 := evaluate(re, val)
	if len(valExtra) > 0 {
		pe, re2 := evaluate(m, valExtra)
		pb, rb := evaluate(m, val)
		log.Printf("doğrulama: BTX24 kesinlik %.3f duyarlılık %.3f · ek veri kesinlik %.3f duyarlılık %.3f", pb, rb, pe, re2)
	}
	log.Printf("kaydet/yükle sonrası: kesinlik %.3f→%.3f duyarlılık %.3f→%.3f", p0, p1, r0, r1)
	st, _ := os.Stat(*out)
	log.Printf("model yazıldı: %s (%d KB)", *out, st.Size()/1024)
}

// readBTX keeps the text of every sentence and its private_person spans,
// converting code-point offsets to byte offsets.
func readBTX(r io.Reader) []ner.Example {
	var out []ner.Example
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var row struct {
			Text  string `json:"text"`
			Label []struct {
				Category   string `json:"category"`
				Start, End int
			} `json:"label"`
		}
		if json.Unmarshal(sc.Bytes(), &row) != nil {
			continue
		}
		byteAt := make([]int, 0, len(row.Text)+1)
		for i := range row.Text {
			byteAt = append(byteAt, i)
		}
		byteAt = append(byteAt, len(row.Text))
		ex := ner.Example{Text: row.Text}
		for _, l := range row.Label {
			if l.Category == "private_person" && l.End < len(byteAt) {
				ex.Names = append(ex.Names, [2]int{byteAt[l.Start], byteAt[l.End]})
			}
		}
		out = append(out, ex)
	}
	return out
}

// evaluate returns span precision and recall (overlap counts as a hit).
func evaluate(m *ner.Model, data []ner.Example) (float64, float64) {
	tp, fp, fn := 0, 0, 0
	for _, ex := range data {
		pred := m.Predict(ex.Text)
		hit := make([]bool, len(ex.Names))
		for _, p := range pred {
			i := slices.IndexFunc(ex.Names, func(n [2]int) bool { return p.Start < n[1] && n[0] < p.End })
			if i < 0 {
				fp++
				continue
			}
			if !hit[i] {
				tp++
				hit[i] = true
			}
		}
		for _, h := range hit {
			if !h {
				fn++
			}
		}
	}
	return float64(tp) / max(float64(tp+fp), 1), float64(tp) / max(float64(tp+fn), 1)
}

// Üretilmiş ek örnekler. BTX24'te büyük harfle yazılmış ama ad olmayan
// ifade (kurum, yer, başlık, ay adı) neredeyse yoktur; model bunları ad
// sanmasın diye eklenir. Kelimeler BTX24'ün kendi sözcüklerinden ve genel
// Türkçe listelerinden gelir; test setlerinden kopyalanmaz.
var (
	heads = strings.Fields(`Holding Bankası Üniversitesi Fakültesi Hastanesi Lisesi Okulu Derneği Vakfı Bakanlığı
		Müdürlüğü Başkanlığı Komutanlığı Kurulu Kurumu Ajansı Gazetesi Dergisi Yayınları Sigorta Enerji Gıda Tekstil
		İnşaat Lojistik Otomotiv Teknoloji Yazılım Sistemleri Grubu Topluluğu Şirketi Anonim Limited Kooperatifi
		Parkı Bahçesi Meydanı Caddesi Sokağı Bulvarı Köprüsü Tüneli Limanı Havalimanı Terminali Çarşısı Pazarı
		Camii Kilisesi Müzesi Kütüphanesi Stadyumu Salonu Sitesi Plazası Kulesi Merkezi Ofisi Şubesi Fabrikası
		Festivali Ödülü Yarışması Kupası Ligi Fuarı Zirvesi Kongresi Konferansı Programı Projesi Planı Raporu
		Kılavuzu Endeksi Fonu Kampanyası Platformu Uygulaması Servisi Paketi Modeli Serisi Kuvvetleri Birliği Gücü`)
	modifiers = strings.Fields(`Yeni Büyük Küçük Merkez Kuzey Güney Doğu Batı Ulusal Uluslararası Türk Avrupa Anadolu
		Ege Akdeniz Karadeniz Marmara Mavi Yeşil Kırmızı Beyaz Kara Altın Gümüş Güneş Ay Yıldız Deniz Dağ Orman Göl
		Bilgi Bilim Sanat Kültür Spor Sağlık Eğitim Teknik Dijital Akıllı Hızlı Güven Barış Umut Sevgi Huzur Birlik
		Halk Şehir Kent Köy Liman Sahil Vadi Tepe Çınar Lale Gül Zambak Kartal Aslan Kaplan Atlas Zirve Kale`)
	months = strings.Fields(`Ocak Şubat Mart Nisan Mayıs Haziran Temmuz Ağustos Eylül Ekim Kasım Aralık
		Pazartesi Salı Çarşamba Perşembe Cuma Cumartesi Pazar`)
	openers = strings.Fields(`Merhaba Selam Günaydın Teşekkürler Saygılarımla Not Konu Özet Bilgi Uyarı Duyuru Hatırlatma`)
	titles  = strings.Fields(`Dr. Av. Prof. Doç. Op. Uzm. Mühendis Hemşire Öğretmen Müdür Başkan`)
)

func capWord(w string) string {
	r := []rune(strings.ToLowerSpecial(unicode.TurkishCase, w))
	if len(r) == 0 {
		return w
	}
	return strings.ToUpperSpecial(unicode.TurkishCase, string(r[0])) + string(r[1:])
}

func synth(base []ner.Example, n int, rng *rand.Rand) []ner.Example {
	var plain, named []ner.Example
	for _, ex := range base {
		if len(ex.Names) == 0 {
			plain = append(plain, ex)
		} else {
			named = append(named, ex)
		}
	}
	pick := func(xs []string) string { return xs[rng.IntN(len(xs))] }
	pickEx := func(xs []ner.Example) ner.Example { return xs[rng.IntN(len(xs))] }
	given := strings.Fields(`Fatih Sultan Mehmet Kemal Osman Selim Yavuz Kanuni Mimar Sinan Piri Reis Yunus Emre Hacı Bektaş`)
	var out []ner.Example
	for len(out) < n {
		switch rng.IntN(9) {
		case 6, 7, 8: // Ad, sıradan bir cümlenin rastgele bir yerine: bağlam çeşitliliği.
			nex := named[rng.IntN(len(named))]
			nm := nex.Text[nex.Names[0][0]:nex.Names[0][1]]
			ws := strings.Fields(pickEx(plain).Text)
			if len(ws) < 2 {
				continue
			}
			k := rng.IntN(len(ws))
			for i := 1; i < len(ws); i++ { // yalnız ilk kelime büyük harfle kalsın
				if i != k {
					ws[i] = lowerFirstIfCommon(ws[i])
				}
			}
			pre := strings.Join(ws[:k], " ")
			if pre != "" {
				pre += " "
			}
			post := ""
			if rng.IntN(4) == 0 {
				post = []string{"'nin", "'e", "'den", "'ı"}[rng.IntN(4)]
			}
			text := pre + nm + post + " " + strings.Join(ws[k:], " ")
			out = append(out, ner.Example{Text: text, Names: [][2]int{{len(pre), len(pre) + len(nm)}}})
		case 0: // Başlık biçimli cümle: her kelime büyük harfle, ad yok.
			ex := plain[rng.IntN(len(plain))]
			ws := strings.Fields(ex.Text)
			for i, w := range ws {
				ws[i] = capWord(w)
			}
			out = append(out, ner.Example{Text: strings.Join(ws, " ")})
		case 1, 2: // Kurum / yer / etkinlik adı + sıradan cümle.
			k := 1 + rng.IntN(3)
			var ph []string
			for i := 0; i < k; i++ {
				switch rng.IntN(3) {
				case 0:
					ph = append(ph, pick(given))
				default:
					ph = append(ph, pick(modifiers))
				}
			}
			ph = append(ph, pick(heads))
			if rng.IntN(3) == 0 {
				ph = append(ph, pick(heads))
			}
			ex := plain[rng.IntN(len(plain))]
			suffix := []string{"", "'nde", "'na", "'nın", "'ndan"}[rng.IntN(5)]
			out = append(out, ner.Example{Text: strings.Join(ph, " ") + suffix + " " + lowerFirst(ex.Text)})
		case 3: // Ay / gün adları.
			ex := plain[rng.IntN(len(plain))]
			out = append(out, ner.Example{Text: pick(months) + " " + pick(months) + " döneminde " + lowerFirst(ex.Text)})
		case 4: // Selamlama ve unvan + gerçek ad (ad pozitif kalır).
			ex := named[rng.IntN(len(named))]
			nm := ex.Text[ex.Names[0][0]:ex.Names[0][1]]
			pre := pick(openers) + ", "
			if rng.IntN(2) == 0 {
				pre = pick(openers) + " " + pick(titles) + " "
			}
			text := pre + nm + " " + lowerFirst(pickEx(plain).Text)
			out = append(out, ner.Example{Text: text, Names: [][2]int{{len(pre), len(pre) + len(nm)}}})
		case 5: // Ad, kurum adının yanında: "Ayşe Kaya, Mavi Enerji'de çalışıyor".
			ex := named[rng.IntN(len(named))]
			nm := ex.Text[ex.Names[0][0]:ex.Names[0][1]]
			text := nm + ", " + pick(modifiers) + " " + pick(heads) + " adına " + lowerFirst(pickEx(plain).Text)
			out = append(out, ner.Example{Text: text, Names: [][2]int{{0, len(nm)}}})
		}
	}
	return out
}

func lowerFirst(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToLowerSpecial(unicode.TurkishCase, string(r[0])) + string(r[1:])
}

// lowerFirstIfCommon lower-cases sentence words that are not acronyms.
func lowerFirstIfCommon(w string) string {
	r := []rune(w)
	if len(r) > 1 && unicode.IsUpper(r[1]) {
		return w
	}
	return lowerFirst(w)
}

// writeBench writes examples in the bench TSV format ([[KISI|...]]).
func writeBench(path string, data []ner.Example) error {
	var b strings.Builder
	b.WriteString("# Ek verinin doğrulama payı (eğitimde kullanılmadı); yalnız ayar için.\n")
	clean := func(s string) string {
		return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ", "[[", "[ [", "]]", "] ]").Replace(s)
	}
	for i, ex := range data {
		grp := "zor_negatif"
		if len(ex.Names) > 0 {
			grp = "pozitif"
		}
		fmt.Fprintf(&b, "%s\tek\te%05d\t", grp, i+1)
		last := 0
		for _, n := range ex.Names {
			if n[0] < last {
				continue
			}
			b.WriteString(clean(ex.Text[last:n[0]]))
			b.WriteString("[[KISI|" + clean(ex.Text[n[0]:n[1]]) + "]]")
			last = n[1]
		}
		b.WriteString(clean(ex.Text[last:]) + "\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}
