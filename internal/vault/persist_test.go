package vault

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kasa.bin")
	key, err := LoadKey(path, "")
	if err != nil || len(key) != 32 {
		t.Fatalf("anahtar: %v %d", err, len(key))
	}
	if again, _ := LoadKey(path, ""); !bytes.Equal(key, again) {
		t.Fatal("anahtar dosyası yeniden okunamadı")
	}

	s := NewStore(time.Hour)
	s.Get("sohbet-1").Token(detect.TCKN, "10000000146")
	s.Get("sohbet-1").Token(detect.KISI, "Ayşe Demir")
	if err := s.Save(path, key); err != nil {
		t.Fatal(err)
	}

	raw, _ := os.ReadFile(path)
	for _, leak := range []string{"10000000146", "Ayşe", "sohbet-1", "TCKN"} {
		if bytes.Contains(raw, []byte(leak)) {
			t.Errorf("dosyada açık metin var: %s", leak)
		}
	}

	s2 := NewStore(time.Hour)
	if err := s2.Load(path, key); err != nil {
		t.Fatal(err)
	}
	v := s2.Get("sohbet-1")
	if got := v.Unmask("[KISI_1] / [TCKN_1]"); got != "Ayşe Demir / 10000000146" {
		t.Errorf("geri yüklenmedi: %q", got)
	}
	// Sayaçlar korunmalı: yeni değer yeni numara almalı, eskisini ezmemeli.
	if tok := v.Token(detect.TCKN, "100 000 001 46"); tok != "[TCKN_1]" {
		t.Errorf("aynı değer farklı token aldı: %s", tok)
	}
	if tok := v.Token(detect.KISI, "Mehmet Kaya"); tok != "[KISI_2]" {
		t.Errorf("sayaç korunmadı: %s", tok)
	}
}

func TestWrongKeyAndTamper(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kasa.bin")
	key, _ := LoadKey(path, "")
	s := NewStore(time.Hour)
	s.Get("a").Token(detect.TCKN, "10000000146")
	s.Save(path, key)

	other := bytes.Repeat([]byte{7}, 32)
	if err := NewStore(time.Hour).Load(path, other); !errors.Is(err, ErrKey) {
		t.Errorf("yanlış anahtar kabul edildi: %v", err)
	}
	raw, _ := os.ReadFile(path)
	raw[len(raw)-5] ^= 1
	os.WriteFile(path, raw, 0o600)
	if err := NewStore(time.Hour).Load(path, key); !errors.Is(err, ErrKey) {
		t.Errorf("değiştirilmiş dosya kabul edildi: %v", err)
	}
	if err := NewStore(time.Hour).Load(filepath.Join(t.TempDir(), "yok.bin"), key); err != nil {
		t.Errorf("olmayan dosya hata vermemeli: %v", err)
	}
}

func TestExpiredSessionsNotPersisted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kasa.bin")
	key, _ := LoadKey(path, "")
	s := NewStore(time.Hour)
	s.Get("eski").Token(detect.TCKN, "10000000146")
	s.m["eski"].last = time.Now().Add(-2 * time.Hour)
	s.Get("yeni").Token(detect.KISI, "Ali Veli")
	s.Save(path, key)
	s2 := NewStore(time.Hour)
	s2.Load(path, key)
	if n, _ := s2.Stats(); n != 1 || s2.Sessions()["yeni"].IsZero() {
		t.Errorf("süresi dolan oturum diske yazıldı: %v", s2.Sessions())
	}
}

func TestPersistLoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kasa.bin")
	key, _ := LoadKey(path, "")
	s := NewStore(time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Persist(ctx, path, key, 10*time.Millisecond, func(err error) { t.Error(err) }); close(done) }()
	s.Get("x").Token(detect.EPOSTA, "a@b.com")
	time.Sleep(60 * time.Millisecond)
	cancel()
	<-done
	s2 := NewStore(time.Hour)
	if err := s2.Load(path, key); err != nil {
		t.Fatal(err)
	}
	if _, n := s2.Stats(); n != 1 {
		t.Errorf("kaydedilmedi: %d değer", n)
	}
}
