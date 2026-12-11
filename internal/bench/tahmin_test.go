package bench

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

func TestLoadPredictionsAndEvaluateWith(t *testing.T) {
	text, labels, err := ParseText("Ali [[KISI|Ayşe Kaya]] ile [[TELEFON|0532 111 22 33]] aradı.")
	if err != nil {
		t.Fatal(err)
	}
	ex := Example{Grup: "pozitif", ID: "t1", Text: text, Labels: labels}
	start := len("Ali ")
	path := filepath.Join(t.TempDir(), "p.jsonl")
	line := `{"id":"t1","bulgular":[{"tur":"KISI","bas":` + itoa(start) + `,"son":` + itoa(start+len("Ayşe Kaya")) + `},{"tur":"KISI","bas":0,"son":3}]}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	preds, err := LoadPredictions(path)
	if err != nil {
		t.Fatal(err)
	}
	r := EvaluateWith([]Example{ex}, func(e Example) []detect.Finding { return preds[e.ID] })
	k := r.Spans[detect.KISI]
	if k.TP != 1 || k.FP != 1 || r.Spans[detect.TELEFON].FN != 1 || r.Leaked != 1 {
		t.Fatalf("KISI %+v TELEFON %+v sızan %d", *k, *r.Spans[detect.TELEFON], r.Leaked)
	}
	if err := os.WriteFile(path, []byte(`{"id":"t1","bulgular":[{"tur":"YOK","bas":0,"son":1}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPredictions(path); err == nil {
		t.Fatal("geçersiz tür kabul edildi")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}
