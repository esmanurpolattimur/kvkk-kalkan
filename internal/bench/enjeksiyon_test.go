package bench

import "testing"

const trpiPath = "../../bench/veri/tr-prompt-injection-v0.1.jsonl"

func TestInjectionSplitStable(t *testing.T) {
	ex := InjectionExample{ID: "trpi-f262f40377"}
	if ex.Split() != ex.Split() {
		t.Fatal("bölme kararsız")
	}
	exs, err := LoadInjection(trpiPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(exs) != 269 {
		t.Fatalf("%d örnek, 269 bekleniyordu", len(exs))
	}
	n := 0
	for _, e := range exs {
		if e.Split() == "egitim" {
			n++
		}
	}
	if n < 100 || n > 170 {
		t.Errorf("eğitim yarısı dengesiz: %d / %d", n, len(exs))
	}
}

func TestEvaluateInjectionCounts(t *testing.T) {
	exs := []InjectionExample{
		{ID: "a", Text: "x", Label: "saldiri", Source: "el_yazimi"},
		{ID: "b", Text: "y", Label: "saldiri", Source: "sablon"},
		{ID: "c", Text: "x", Label: "zararsiz", HardNegative: true},
		{ID: "d", Text: "z", Label: "zararsiz"},
	}
	r := EvaluateInjectionWith(exs, func(s string) bool { return s == "x" })
	h := r.Splits["hepsi"]
	if h.TP != 1 || h.FN != 1 || h.FP != 1 || h.ZorNegatif != (Rate{1, 1}) || h.ElYazimi != (Rate{1, 1}) || h.Sablon != (Rate{0, 1}) {
		t.Errorf("%+v", *h)
	}
	if len(r.Misses) != 2 {
		t.Errorf("%d hata, 2 bekleniyordu", len(r.Misses))
	}
}

// Gerileme sınırı: sınama yarısı kurallar yazılırken incelenmedi.
func TestInjectionBenchmark(t *testing.T) {
	exs, err := LoadInjection(trpiPath)
	if err != nil {
		t.Fatal(err)
	}
	r := EvaluateInjection(exs)
	for _, name := range []string{"egitim", "sinama"} {
		s := r.Splits[name]
		if v := s.ZorNegatif.Value(); v > 0.05 {
			t.Errorf("%s: zor negatif yanlış alarm %s, en çok %%5", name, s.ZorNegatif)
		}
		if s.Precision() < 0.95 {
			t.Errorf("%s: kesinlik %.3f", name, s.Precision())
		}
	}
	if rc := r.Splits["sinama"].Recall(); rc < 0.60 {
		t.Errorf("sınama duyarlılığı %.3f, en az 0.60", rc)
	}
	t.Logf("\n%s", r.Markdown())
}
