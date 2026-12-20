package kullanici

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func init() { tekrar = 1000 } // testler hızlı olsun; biçim aynı

func TestAyarlaOkuYaz(t *testing.T) {
	path := filepath.Join(t.TempDir(), DosyaAdi)
	l, err := Oku(path)
	if err != nil || len(l.Kullanicilar) != 0 {
		t.Fatalf("olmayan dosya: %v %v", l, err)
	}
	for _, c := range []struct {
		ad, pw string
		rol    Rol
		want   error
	}{
		{"", "uzun-bir-parola-1", Yonetici, ErrAd},
		{"a:b", "uzun-bir-parola-1", Yonetici, ErrAd},
		{"ali veli", "uzun-bir-parola-1", Yonetici, ErrAd},
		{"ayse", "kisa", Yonetici, ErrParola},
		{"ayse", "uzun-bir-parola-1", "patron", ErrRol},
	} {
		if err := l.Ayarla(c.ad, c.pw, c.rol); err != c.want {
			t.Errorf("Ayarla(%q,%q,%q) = %v, %v bekleniyordu", c.ad, c.pw, c.rol, err, c.want)
		}
	}
	if err := l.Ayarla("ayşe", "uzun-bir-parola-1", Yonetici); err != nil {
		t.Fatal(err)
	}
	if err := l.Ayarla("mehmet", "baska-bir-parola-2", Izleyici); err != nil {
		t.Fatal(err)
	}
	if err := l.Yaz(path); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "uzun-bir-parola-1") {
		t.Fatal("parola dosyada açık")
	}
	l2, err := Oku(path)
	if err != nil || len(l2.Kullanicilar) != 2 || l2.YoneticiSayisi() != 1 {
		t.Fatalf("geri okuma: %+v %v", l2, err)
	}
	if !l2.Sil("mehmet") || l2.Sil("mehmet") {
		t.Fatal("Sil")
	}
	os.WriteFile(path, []byte(`{"surum":1,"kullanicilar":[{"ad":"x","rol":"patron","ozet":"pbkdf2-sha256$1$a$b"}]}`), 0o600)
	if _, err := Oku(path); err == nil {
		t.Fatal("geçersiz rol okundu")
	}
	os.WriteFile(path, []byte(`{"surum":9}`), 0o600)
	if _, err := Oku(path); err == nil {
		t.Fatal("bilinmeyen sürüm okundu")
	}
}

func TestDepoDogrulaVeYenile(t *testing.T) {
	path := filepath.Join(t.TempDir(), DosyaAdi)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	d := &Depo{Yol: path, Now: func() time.Time { return now }}
	if on, err := d.Etkin(); on || err != nil {
		t.Fatalf("dosya yokken etkin: %v %v", on, err)
	}
	l := &Liste{}
	l.Ayarla("ayse", "uzun-bir-parola-1", Yonetici)
	l.Yaz(path)
	if on, _ := d.Etkin(); !on {
		t.Fatal("kullanıcı eklenince etkin değil")
	}
	if k, ok := d.Dogrula("ayse", "uzun-bir-parola-1"); !ok || k.Rol != Yonetici {
		t.Fatalf("doğru parola: %v %v", k, ok)
	}
	if _, ok := d.Dogrula("ayse", "yanlis-parola-123"); ok {
		t.Fatal("yanlış parola kabul edildi")
	}
	if _, ok := d.Dogrula("olmayan", "uzun-bir-parola-1"); ok {
		t.Fatal("olmayan kullanıcı kabul edildi")
	}

	// Rol değişince önbellek eski rolü vermez.
	l.Ayarla("ayse", "uzun-bir-parola-1", Izleyici)
	l.Yaz(path)
	future := time.Now().Add(time.Hour)
	os.Chtimes(path, future, future)
	if k, ok := d.Dogrula("ayse", "uzun-bir-parola-1"); !ok || k.Rol != Izleyici {
		t.Fatalf("dosya değişikliği okunmadı: %v %v", k, ok)
	}

	// Silinen kullanıcı giremez.
	l.Sil("ayse")
	l.Ayarla("baska", "uzun-bir-parola-1", Yonetici)
	l.Yaz(path)
	os.Chtimes(path, future.Add(time.Hour), future.Add(time.Hour))
	if _, ok := d.Dogrula("ayse", "uzun-bir-parola-1"); ok {
		t.Fatal("silinen kullanıcı girebildi")
	}

	// Bozuk dosya: etkin sayılır, kimse giremez (kapalı hata).
	os.WriteFile(path, []byte("{bozuk"), 0o600)
	os.Chtimes(path, future.Add(2*time.Hour), future.Add(2*time.Hour))
	if on, err := d.Etkin(); !on || err == nil {
		t.Fatalf("bozuk dosya: %v %v", on, err)
	}
	if _, ok := d.Dogrula("baska", "uzun-bir-parola-1"); ok {
		t.Fatal("bozuk dosyayla giriş yapıldı")
	}
}
