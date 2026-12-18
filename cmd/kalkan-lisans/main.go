// Command kalkan-lisans is the vendor's tool for issuing KVKK Kalkanı
// licenses. It is not shipped to customers.
//
//	kalkan-lisans anahtar-uret -anahtar ozel.anahtar
//	kalkan-lisans imzala -anahtar ozel.anahtar -musteri "Örnek A.Ş." -paket ekip -gecit 2 -bitis 2027-12-31 [-no KL-2026-0001] [-cikti ornek.lisans]
//	kalkan-lisans goster ornek.lisans
//
// The private key file can also be named with KALKAN_LISANS_ANAHTARI.
// Keep it offline and backed up: whoever holds it can issue licenses, and
// losing it means every customer needs a new program build.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/lisans"
)

const usage = `kalkan-lisans — KVKK Kalkanı lisans aracı (yalnız satıcı kullanır)

  kalkan-lisans anahtar-uret -anahtar <dosya>
  kalkan-lisans anahtar-goster -anahtar <dosya>
  kalkan-lisans imzala -anahtar <dosya> -musteri "Ad" -paket ekip|kurumsal -gecit N -bitis YYYY-AA-GG [-no KL-...] [-verilis YYYY-AA-GG] [-cikti dosya]
  kalkan-lisans goster <lisans dosyası>

-anahtar verilmezse KALKAN_LISANS_ANAHTARI ortam değişkeni kullanılır.
`

const keyHeader = "kvkk-kalkan-lisans-ozel-anahtar-v1"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "anahtar-uret":
		err = runKeygen(os.Args[2:])
	case "anahtar-goster":
		err = runShowKey(os.Args[2:])
	case "imzala":
		err = runSign(os.Args[2:])
	case "goster":
		err = runShow(os.Args[2:])
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hata:", err)
		os.Exit(1)
	}
}

func keyFlag(fs *flag.FlagSet) *string {
	return fs.String("anahtar", os.Getenv("KALKAN_LISANS_ANAHTARI"), "özel anahtar dosyası")
}

func runKeygen(args []string) error {
	fs := flag.NewFlagSet("anahtar-uret", flag.ExitOnError)
	path := keyFlag(fs)
	fs.Parse(args)
	if *path == "" {
		return errors.New("-anahtar gerekli")
	}
	if _, err := os.Stat(*path); err == nil {
		return fmt.Errorf("%s zaten var; üzerine yazılmaz (eski anahtarla verilen lisanslar geçersiz kalırdı)", *path)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	data := keyHeader + "\n" + base64.StdEncoding.EncodeToString(priv.Seed()) + "\n"
	f, err := os.OpenFile(*path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Println("Özel anahtar yazıldı:", *path)
	fmt.Println("Bunu güvenli bir yerde saklayın ve yedekleyin; asla repoya koymayın.")
	fmt.Println()
	fmt.Println("Açık anahtar (internal/lisans/acik_anahtar.go içindeki AcikAnahtarB64):")
	fmt.Println(base64.StdEncoding.EncodeToString(pub))
	return nil
}

func loadKey(path string) (ed25519.PrivateKey, error) {
	if path == "" {
		return nil, errors.New("-anahtar ya da KALKAN_LISANS_ANAHTARI gerekli")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := strings.Fields(strings.TrimPrefix(string(data), "\xef\xbb\xbf"))
	if len(lines) != 2 || lines[0] != keyHeader {
		return nil, fmt.Errorf("%s bir Kalkan lisans anahtarı değil", path)
	}
	seed, err := base64.StdEncoding.DecodeString(lines[1])
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("%s bozuk", path)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func runShowKey(args []string) error {
	fs := flag.NewFlagSet("anahtar-goster", flag.ExitOnError)
	path := keyFlag(fs)
	fs.Parse(args)
	priv, err := loadKey(*path)
	if err != nil {
		return err
	}
	fmt.Println(base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)))
	return nil
}

func runSign(args []string) error {
	fs := flag.NewFlagSet("imzala", flag.ExitOnError)
	path := keyFlag(fs)
	musteri := fs.String("musteri", "", "şirket adı")
	paket := fs.String("paket", "", "ekip | kurumsal")
	gecit := fs.Int("gecit", 1, "ağ geçidi sayısı")
	today := time.Now().Format("2006-01-02")
	verilis := fs.String("verilis", today, "veriliş tarihi")
	bitis := fs.String("bitis", "", "bitiş tarihi (bu gün dahil)")
	no := fs.String("no", "", "lisans numarası (boşsa üretilir)")
	out := fs.String("cikti", "", "lisans dosyası (boşsa ekrana)")
	fs.Parse(args)

	priv, err := loadKey(*path)
	if err != nil {
		return err
	}
	if *no == "" {
		var b [3]byte
		rand.Read(b[:])
		*no = fmt.Sprintf("KL-%s-%X", strings.ReplaceAll(today, "-", ""), b)
	}
	b := lisans.Bilgi{No: *no, Musteri: strings.TrimSpace(*musteri), Paket: lisans.Paket(strings.ToLower(*paket)),
		AgGecidi: *gecit, Verilis: *verilis, Bitis: *bitis}
	data, err := lisans.Sign(b, priv)
	if err != nil {
		return err
	}
	if *out == "" {
		os.Stdout.Write(data)
		return nil
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("Lisans yazıldı: %s (%s · %s · %d ağ geçidi · %s'e kadar · %s)\n", *out, b.Musteri, b.Paket.Ad(), b.AgGecidi, b.Bitis, b.No)
	return nil
}

func runShow(args []string) error {
	if len(args) != 1 {
		return errors.New("lisans dosyası verin")
	}
	l, err := lisans.Load(args[0])
	if err != nil {
		return err
	}
	o := l.Ozetle(time.Now())
	fmt.Printf("No:        %s\nMüşteri:   %s\nPaket:     %s\nAğ geçidi: %d\nVeriliş:   %s\nBitiş:     %s\n", l.No, l.Musteri, l.Paket.Ad(), l.AgGecidi, l.Verilis, l.Bitis)
	if o.Doldu {
		fmt.Println("Durum:     süresi dolmuş")
	} else {
		fmt.Printf("Durum:     geçerli, %d gün kaldı\n", o.KalanGun)
	}
	return nil
}
