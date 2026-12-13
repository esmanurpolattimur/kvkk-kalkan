// Command demo writes a realistic, hash-chained audit log for trying the
// web panel without real traffic. Texts come from the open test sets;
// requests are spread over the last N days with a working-hours rhythm.
// The log holds fingerprints only, like a real one.
//
//	go run ./bench/demo -cikti demo-denetim.jsonl
//	kalkan baslat   # kalkan.yaml içinde denetim.dosya: demo-denetim.jsonl
package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/bench"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
)

func main() {
	out := flag.String("cikti", "demo-denetim.jsonl", "yazılacak denetim kaydı (varsa üzerine yazılmaz)")
	days := flag.Int("gun", 7, "kaç güne yayılsın")
	n := flag.Int("istek", 600, "istek sayısı")
	seed := flag.Uint64("tohum", 7, "rastgele tohum")
	flag.Parse()
	if _, err := os.Stat(*out); err == nil {
		fmt.Fprintln(os.Stderr, "hata:", *out, "zaten var; silin ya da başka bir ad verin")
		os.Exit(1)
	}

	var texts []string
	for _, f := range []string{"bench/veri/tr-gercekci-v1.tsv", "bench/veri/tr-pii-bench-v1.tsv", "bench/veri/tr-ner-elle-v1.tsv"} {
		exs, err := bench.Load(f)
		if err != nil {
			fmt.Fprintln(os.Stderr, "hata:", err)
			os.Exit(1)
		}
		for _, e := range exs {
			texts = append(texts, e.Text)
		}
	}

	rnd := rand.New(rand.NewPCG(*seed, *seed^0x9e3779b97f4a7c15))
	now := time.Now().UTC().Truncate(time.Second)
	start := now.AddDate(0, 0, -*days)
	var times []time.Time
	for len(times) < *n {
		t := start.Add(time.Duration(rnd.Int64N(int64(now.Sub(start)))))
		h := t.In(time.Local).Hour()
		wd := t.In(time.Local).Weekday()
		// Mesai saatlerinde yoğun, gece ve hafta sonu seyrek.
		p := 0.08
		if h >= 9 && h < 19 {
			p = 1
		}
		if wd == time.Saturday || wd == time.Sunday {
			p *= 0.2
		}
		if rnd.Float64() < p {
			times = append(times, t)
		}
	}
	slices.SortFunc(times, func(a, b time.Time) int { return a.Compare(b) })

	key := []byte("demo-anahtari")
	l, err := audit.Open(*out, key)
	if err != nil {
		fmt.Fprintln(os.Stderr, "hata:", err)
		os.Exit(1)
	}
	defer l.Close()
	p := policy.Default()
	routes := []policy.Route{p.OpenAIRoute(), p.AnthropicRoute()}
	for i, t := range times {
		text := texts[rnd.IntN(len(texts))]
		fs := detect.Scan(text)
		dec := p.DecideRoute(fs, routes[rnd.IntN(2)])
		action, mask := "iletildi", dec.ShouldMask
		if dec.Block {
			action, mask = "engellendi", nil
		}
		err := l.Append(audit.Record{Zaman: t, IstekID: fmt.Sprintf("demo-%04d", i), Oturum: fmt.Sprintf("demo-%02d", rnd.IntN(40)),
			Hedef: dec.TargetName, Eylem: action, Gerekce: dec.Reason, Uyarilar: dec.Warnings, Bulgular: l.Findings(fs, mask)})
		if err != nil {
			fmt.Fprintln(os.Stderr, "hata:", err)
			os.Exit(1)
		}
	}
	fmt.Fprintf(os.Stderr, "%d istek yazıldı: %s (%s – %s)\n", len(times), *out, times[0].Format("2006-01-02"), times[len(times)-1].Format("2006-01-02"))
}
