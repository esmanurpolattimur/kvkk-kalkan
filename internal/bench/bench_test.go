package bench

import (
	"testing"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

func TestParseText(t *testing.T) {
	text, labels, err := ParseText("Sayın [[KISI|Ayşe Demir]], TC [[TCKN|10000000146]].")
	if err != nil {
		t.Fatal(err)
	}
	if text != "Sayın Ayşe Demir, TC 10000000146." || len(labels) != 2 {
		t.Fatalf("%q %v", text, labels)
	}
	if text[labels[1].Start:labels[1].End] != "10000000146" {
		t.Errorf("ofset hatalı: %+v", labels[1])
	}
	if _, _, err := ParseText("[[YOK|x]]"); err == nil {
		t.Error("bilinmeyen etiket reddedilmeli")
	}
}

func TestEvaluate(t *testing.T) {
	ex := func(grup, s string) Example {
		text, labels, _ := ParseText(s)
		return Example{ID: grup, Grup: grup, Text: text, Labels: labels}
	}
	r := Evaluate([]Example{
		ex("pozitif", "TC [[TCKN|10000000146]], kart [[KART|4111 1111 1111 1111]]."),
		ex("pozitif", "Bana [[EPOSTA|ayse [at] ornek [dot] com]] yazın."), // kaçırılacak
		ex("zor_negatif", "Sipariş 10000000147 kargoda."),
		ex("pozitif", "[[OZEL|kanser]] tedavisi."),
	})
	if r.Gold != 3 || r.Leaked != 1 || r.Spans[detect.TCKN].TP != 1 || r.Spans[detect.EPOSTA].FN != 1 {
		t.Errorf("%+v", r)
	}
	if r.NegDocs != 1 || r.NegDocsHit != 0 || r.Signals[detect.OZEL].TP != 1 {
		t.Errorf("negatif/sinyal: %+v", r)
	}
}
