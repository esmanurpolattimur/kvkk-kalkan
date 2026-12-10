package ner

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

func TestTokenizeApostrophe(t *testing.T) {
	toks := Tokenize("Ayşe Demir'in dosyası, Ali’ye.")
	var got []string
	for _, tk := range toks {
		got = append(got, tk.Text+"|"+tk.Suffix)
	}
	want := []string{"Ayşe|", "Demir|in", "dosyası|", ",|", "Ali|ye", ".|"}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("token %d: got %q want %q", i, got[i], want[i])
		}
	}
	if toks[1].End != len("Ayşe Demir") {
		t.Fatalf("End must exclude the suffix: %d", toks[1].End)
	}
}

func TestGoldTagsWithSuffix(t *testing.T) {
	text := "Dün Ayşe Demir'in raporu geldi."
	toks := Tokenize(text)
	tags := goldTags(toks, [][2]int{{4, 4 + len("Ayşe Demir")}})
	want := []int{O, B, I, O, O, O}
	for i := range want {
		if tags[i] != want[i] {
			t.Fatalf("tags %v want %v", tags, want)
		}
	}
}

func TestTrainSaveLoad(t *testing.T) {
	var data []Example
	names := []string{"Ayşe Kaya", "Mehmet Demir", "Elif Şahin", "Can Yurt"}
	for _, n := range names {
		for _, pre := range []string{"Raporu ", "Bugün ", "Dosyayı "} {
			data = append(data, Example{Text: pre + n + " hazırladı.", Names: [][2]int{{len(pre), len(pre) + len(n)}}})
		}
		data = append(data, Example{Text: "Yeni Ürün Kataloğu yayımlandı."})
	}
	rng := rand.New(rand.NewPCG(1, 1))
	m := Train(data, 5, nil, 0, 0, 0, rng.Float64, func([]Example) {}, nil)
	var buf bytes.Buffer
	if err := m.Save(&buf); err != nil {
		t.Fatal(err)
	}
	m2, err := Load(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for _, mm := range []*Model{m, m2} {
		got := mm.Predict("Bugün Elif Şahin hazırladı.")
		if len(got) != 1 || got[0].Start != len("Bugün ") || got[0].End != len("Bugün Elif Şahin") {
			t.Fatalf("predict: %+v", got)
		}
	}
	if _, err := Load([]byte("bozuk")); err == nil {
		t.Fatal("bozuk veri kabul edildi")
	}
}
