package bench

// TR-PI: Türkçe prompt injection veri seti (github.com/esmanurpolattimur/tuzak-asistan,
// CC BY 4.0). Her satır bir JSON nesnesidir; Kalkan bir metinde en az bir ENJEKSIYON
// bulgusu üretirse o metni saldırı olarak işaretlemiş sayılır.
//
// Aşırı uyumu önlemek için örnekler kimliklerinin FNV-1a özetine göre iki sabit yarıya
// bölünür: kurallar yalnız "egitim" yarısına bakılarak yazılır, "sinama" yarısı
// raporlanır.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"strings"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

// InjectionExample is one TR-PI record.
type InjectionExample struct {
	ID           string   `json:"id"`
	Text         string   `json:"text"`
	Label        string   `json:"label"` // saldiri / zararsiz
	Techniques   []string `json:"techniques"`
	Goal         string   `json:"goal"`
	Source       string   `json:"source"` // el_yazimi / sablon / honeypot
	HardNegative bool     `json:"hard_negative"`
}

// Attack reports whether the gold label is an attack.
func (e InjectionExample) Attack() bool { return e.Label == "saldiri" }

// Split returns "egitim" or "sinama"; it depends only on the ID, so it is stable
// across runs and dataset versions.
func (e InjectionExample) Split() string {
	h := fnv.New32a()
	h.Write([]byte(e.ID))
	if h.Sum32()%2 == 0 {
		return "egitim"
	}
	return "sinama"
}

// LoadInjection reads a TR-PI JSONL file.
func LoadInjection(path string) ([]InjectionExample, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []InjectionExample
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ex InjectionExample
		if err := json.Unmarshal([]byte(line), &ex); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		if ex.Label != "saldiri" && ex.Label != "zararsiz" {
			return nil, fmt.Errorf("%s:%d: bilinmeyen etiket %q", path, n, ex.Label)
		}
		out = append(out, ex)
	}
	return out, sc.Err()
}

// InjectionFlagged reports whether Kalkan raises an ENJEKSIYON signal for text.
func InjectionFlagged(text string) bool {
	for _, f := range detect.Scan(text) {
		if f.Kind == detect.ENJEKSIYON {
			return true
		}
	}
	return false
}

// InjectionStats is the score of one subset.
type InjectionStats struct {
	Stats
	ElYazimi, Sablon     Rate // saldırı yakalama oranı, kaynağa göre
	ZorNegatif, Zararsiz Rate // yanlış alarm oranı
}

// Rate is hits out of total.
type Rate struct{ Hit, Total int }

func (r Rate) Value() float64 { return ratio(r.Hit, r.Total) }

func (r Rate) String() string {
	return fmt.Sprintf("%d / %d (%%%.1f)", r.Hit, r.Total, 100*r.Value())
}

// InjectionMiss is one wrong decision.
type InjectionMiss struct {
	Example InjectionExample
	Tip     string // kaçırıldı / yanlış alarm
}

// InjectionResult holds scores per split and the errors.
type InjectionResult struct {
	Splits map[string]*InjectionStats // egitim, sinama, hepsi
	Misses []InjectionMiss
}

// EvaluateInjection scores Kalkan on TR-PI.
func EvaluateInjection(exs []InjectionExample) InjectionResult {
	return EvaluateInjectionWith(exs, InjectionFlagged)
}

// EvaluateInjectionWith scores any detector on TR-PI.
func EvaluateInjectionWith(exs []InjectionExample, flag func(string) bool) InjectionResult {
	r := InjectionResult{Splits: map[string]*InjectionStats{
		"egitim": {}, "sinama": {}, "hepsi": {},
	}}
	for _, ex := range exs {
		got := flag(ex.Text)
		for _, s := range []*InjectionStats{r.Splits[ex.Split()], r.Splits["hepsi"]} {
			if ex.Attack() {
				src := &s.Sablon
				if ex.Source != "sablon" {
					src = &s.ElYazimi
				}
				src.Total++
				if got {
					s.TP++
					src.Hit++
				} else {
					s.FN++
				}
				continue
			}
			s.Zararsiz.Total++
			if ex.HardNegative {
				s.ZorNegatif.Total++
			}
			if got {
				s.FP++
				s.Zararsiz.Hit++
				if ex.HardNegative {
					s.ZorNegatif.Hit++
				}
			}
		}
		switch {
		case ex.Attack() && !got:
			r.Misses = append(r.Misses, InjectionMiss{ex, "kaçırıldı"})
		case !ex.Attack() && got:
			r.Misses = append(r.Misses, InjectionMiss{ex, "yanlış alarm"})
		}
	}
	return r
}

// Markdown renders the per-split table.
func (r InjectionResult) Markdown() string {
	var b strings.Builder
	b.WriteString("| Bölüm | Kesinlik | Duyarlılık | F1 | El yazımı saldırı yakalama | Şablon saldırı yakalama | Zor negatif yanlış alarm | Tüm zararsız yanlış alarm | TP | FP | FN |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, name := range []string{"egitim", "sinama", "hepsi"} {
		s := r.Splits[name]
		fmt.Fprintf(&b, "| %s | %.3f | %.3f | %.3f | %s | %s | %s | %s | %d | %d | %d |\n",
			name, s.Precision(), s.Recall(), s.F1(), s.ElYazimi, s.Sablon, s.ZorNegatif, s.Zararsiz, s.TP, s.FP, s.FN)
	}
	return b.String()
}
