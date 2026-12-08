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
