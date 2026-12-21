package vault

import (
	"strings"
	"testing"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

func TestRoundTrip(t *testing.T) {
	v := New()
	text := "Sayın Ayşe Demir, TC 10000000146. Tekrar: 100 000 001 46. Ayşe Demir'in dosyası."
	masked, n := v.Mask(text, detect.Scan(text), nil)
	if n == 0 || strings.Contains(masked, "10000000146") || strings.Contains(masked, "Ayşe") {
		t.Fatalf("maskelenmedi: %s", masked)
	}
	if strings.Count(masked, "[TCKN_1]") != 2 || strings.Count(masked, "[KISI_1]") != 2 {
		t.Errorf("aynı değer aynı tokeni almalı: %s", masked)
	}
	answer := "[KISI_1] için [tckn_1] doğrulandı. [KART_9] bilinmiyor."
	got := v.Unmask(answer)
	want := "Ayşe Demir için 10000000146 doğrulandı. [KART_9] bilinmiyor."
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestStreamSplitToken(t *testing.T) {
	v := New()
	tok := v.Token(detect.TCKN, "10000000146")
	if tok != "[TCKN_1]" {
		t.Fatal(tok)
	}
	s := v.NewStream()
	var out strings.Builder
	for _, c := range []string{"Numara: [TC", "KN_", "1] onaylandı [", "not]", " son ["} {
		out.WriteString(s.Push(c))
	}
	out.WriteString(s.Flush())
	if got, want := out.String(), "Numara: 10000000146 onaylandı [not] son ["; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestStoreSessions(t *testing.T) {
	s := NewStore(time.Hour)
	a := s.Get("oturum-1")
	a.Token(detect.KISI, "Ali Veli")
	if s.Get("oturum-1").Len() != 1 {
		t.Error("oturum korunmadı")
	}
	if s.Get("").Len() != 0 || s.Get("oturum-2").Len() != 0 {
		t.Error("oturumlar karıştı")
	}
}

// Scope yalnız bu isteğin maskelediği tokenları geri çevirir.
func TestScopeRestoresOnlyIssued(t *testing.T) {
	v := New()
	v.Token(detect.TCKN, "10000000146") // önceki bir istekten (başka biri)
	s := v.NewScope()
	text := "Sayın Ayşe Demir aradı."
	masked, _ := s.Mask(text, detect.Scan(text), nil)
	if !strings.Contains(masked, "[KISI_1]") {
		t.Fatalf("maskelenmedi: %s", masked)
	}
	if got := s.Unmask("[KISI_1] / [TCKN_1]"); got != "Ayşe Demir / [TCKN_1]" {
		t.Errorf("got %q", got)
	}
	st := s.NewStream()
	out := st.Push("[TC") + st.Push("KN_1] [KI") + st.Push("SI_1]") + st.Flush()
	if out != "[TCKN_1] Ayşe Demir" {
		t.Errorf("akış: %q", out)
	}
}

// URL içindeki token hiçbir zaman gerçek değere çevrilmez; akışta URL
// parçalara bölünse bile.
func TestNoRestoreInsideURL(t *testing.T) {
	v := New()
	v.Token(detect.TCKN, "10000000146")
	for in, want := range map[string]string{
		"![a](https://x.example/p?d=[TCKN_1])":     "![a](https://x.example/p?d=[TCKN_1])",
		"bkz https://x.example/ ve [TCKN_1]":       "bkz https://x.example/ ve 10000000146",
		`{"u":"https:\/\/x.example\/?d=[TCKN_1]"}`: `{"u":"https:\/\/x.example\/?d=[TCKN_1]"}`,
		`{"u":"https://x.example","n":"[TCKN_1]"}`: `{"u":"https://x.example","n":"10000000146"}`,
		"[TCKN_1]": "10000000146",
	} {
		if got := v.Unmask(in); got != want {
			t.Errorf("Unmask(%q) = %q, want %q", in, got, want)
		}
	}
	s := v.NewStream()
	var b strings.Builder
	for _, c := range []string{"Resim: ![](htt", "ps:", "/", "/x.example/?d=", "[TCKN", "_1]) bitti [TCKN_1]"} {
		b.WriteString(s.Push(c))
	}
	b.WriteString(s.Flush())
	if got, want := b.String(), "Resim: ![](https://x.example/?d=[TCKN_1]) bitti 10000000146"; got != want {
		t.Errorf("akış: got %q want %q", got, want)
	}
}
