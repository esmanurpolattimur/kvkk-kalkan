package anahtar

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func init() { Iterations = 1000 }

func TestDeriveStableAndSeparated(t *testing.T) {
	p := filepath.Join(t.TempDir(), "veri.bin")
	a, err := Derive(p, "kasa", "uzun bir parola 123")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Derive(p, "kasa", "uzun bir parola 123")
	if !bytes.Equal(a, b) || len(a) != 32 {
		t.Fatal("aynı parola ve tuz aynı anahtarı vermeli")
	}
	c, _ := Derive(p, "denetim", "uzun bir parola 123")
	d, _ := Derive(p, "kasa", "başka bir parola 456")
	if bytes.Equal(a, c) || bytes.Equal(a, d) {
		t.Fatal("amaç ya da parola değişince anahtar değişmeli")
	}
	if _, err := os.Stat(p + ".anahtar"); err == nil {
		t.Fatal("parola kipinde anahtar dosyası yazılmamalı")
	}
}

func TestDeriveRefusesShortAndExistingKeyFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "veri.bin")
	if _, err := Derive(p, "kasa", "kisa"); err == nil {
		t.Error("kısa parola kabul edilmemeli")
	}
	os.WriteFile(p+".anahtar", []byte("x"), 0o600)
	if _, err := Derive(p, "kasa", "uzun bir parola 123"); err == nil {
		t.Error("anahtar dosyası varken parolaya sessizce geçilmemeli")
	}
}
