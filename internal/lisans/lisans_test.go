package lisans

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := acikAnahtar
	acikAnahtar = pub
	t.Cleanup(func() { acikAnahtar = old })
	return priv
}

func sample() Bilgi {
	return Bilgi{No: "KL-2026-0001", Musteri: "Örnek A.Ş.", Paket: Ekip, AgGecidi: 2, Verilis: "2026-12-19", Bitis: "2027-12-31"}
}

func at(s string) time.Time {
	t, _ := time.ParseInLocation("2006-01-02 15:04", s, turkiye)
	return t
}

func TestSignParseRoundTrip(t *testing.T) {
	priv := testKey(t)
	data, err := Sign(sample(), priv)
	if err != nil {
		t.Fatal(err)
	}
	l, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if l.Musteri != "Örnek A.Ş." || l.Paket != Ekip || l.AgGecidi != 2 {
		t.Fatalf("içerik: %+v", l.Bilgi)
	}
	now := at("2027-06-01 12:00")
	if !l.Gecerli(now) || l.Etkin(now) != Ekip {
		t.Fatal("geçerli olmalı")
	}
	if !l.Var(Kullanicilar, now) || l.Var(SSO, now) {
		t.Fatal("Ekip: kullanıcılar var, SSO yok")
	}
}

func TestTamperedRejected(t *testing.T) {
	priv := testKey(t)
	data, _ := Sign(sample(), priv)
	var f file
	json.Unmarshal(data, &f)
	payload, _ := base64.StdEncoding.DecodeString(f.Veri)
	payload = bytes.Replace(payload, []byte(`"ekip"`), []byte(`"kurumsal"`), 1)
	f.Veri = base64.StdEncoding.EncodeToString(payload)
	bad, _ := json.Marshal(f)
	if _, err := Parse(bad); !errors.Is(err, ErrImza) {
		t.Fatalf("değiştirilmiş lisans reddedilmeli, hata: %v", err)
	}
}

func TestOtherKeyRejected(t *testing.T) {
	testKey(t)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	data, _ := Sign(sample(), other)
	if _, err := Parse(data); !errors.Is(err, ErrImza) {
		t.Fatalf("başka anahtarla imzalı lisans reddedilmeli, hata: %v", err)
	}
}

func TestBuiltInKeyRejectsTestLicense(t *testing.T) {
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	data, _ := Sign(sample(), other)
	if _, err := Parse(data); !errors.Is(err, ErrImza) {
		t.Fatalf("gömülü anahtar yabancı imzayı reddetmeli, hata: %v", err)
	}
}

func TestExpiry(t *testing.T) {
	priv := testKey(t)
	data, _ := Sign(sample(), priv)
	l, _ := Parse(data)
	if !l.Gecerli(at("2027-12-31 23:59")) {
		t.Fatal("bitiş günü dahil geçerli")
	}
	end := at("2028-01-01 00:00")
	if l.Gecerli(end) || l.Etkin(end) != Topluluk || l.Var(Kullanicilar, end) {
		t.Fatal("süre dolunca Topluluk")
	}
	if got := l.KalanGun(at("2027-12-31 08:00")); got != 1 {
		t.Fatalf("son gün kalan 1 olmalı, %d", got)
	}
	o := l.Ozetle(at("2027-12-10 10:00"))
	if !o.Yakinda || o.Doldu || o.KalanGun != 22 {
		t.Fatalf("özet: %+v", o)
	}
	if o := l.Ozetle(end); !o.Doldu || o.Paket != Topluluk {
		t.Fatalf("dolmuş özet: %+v", o)
	}
}

func TestNilIsTopluluk(t *testing.T) {
	var l *Lisans
	now := time.Now()
	if l.Gecerli(now) || l.Etkin(now) != Topluluk || l.Var(Kullanicilar, now) {
		t.Fatal("lisanssız Topluluk")
	}
	if o := l.Ozetle(now); o.Ad != "Topluluk" || o.Musteri != "" {
		t.Fatalf("özet: %+v", o)
	}
}

func TestKurumsalHasAll(t *testing.T) {
	priv := testKey(t)
	b := sample()
	b.Paket = Kurumsal
	data, _ := Sign(b, priv)
	l, _ := Parse(data)
	now := at("2027-01-01 10:00")
	for _, o := range []Ozellik{Kullanicilar, CokluGecit, RaporEposta, UyariKanallari, Arsiv, SSO, Verbis, OzelKurallar} {
		if !l.Var(o, now) {
			t.Fatalf("Kurumsal %s içermeli", o)
		}
	}
}

func TestSignRejectsBadContent(t *testing.T) {
	priv := testKey(t)
	for _, mod := range []func(*Bilgi){
		func(b *Bilgi) { b.Paket = "topluluk" },
		func(b *Bilgi) { b.Musteri = " " },
		func(b *Bilgi) { b.AgGecidi = 0 },
		func(b *Bilgi) { b.Bitis = "31.12.2027" },
		func(b *Bilgi) { b.Bitis = "2026-01-01" },
	} {
		b := sample()
		mod(&b)
		if _, err := Sign(b, priv); !errors.Is(err, ErrIcerik) {
			t.Fatalf("%+v reddedilmeli, hata: %v", b, err)
		}
	}
}

func TestLoadWithBOM(t *testing.T) {
	priv := testKey(t)
	data, _ := Sign(sample(), priv)
	path := filepath.Join(t.TempDir(), "kalkan.lisans")
	os.WriteFile(path, append([]byte("\xef\xbb\xbf"), data...), 0o600)
	if _, err := Load(path); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path + "x"); !os.IsNotExist(err) {
		t.Fatalf("olmayan dosya: %v", err)
	}
}
