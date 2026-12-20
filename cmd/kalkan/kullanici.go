package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/kullanici"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/lisans"
)

// usersPath is the panel's users file: KALKAN_KULLANICILAR, else
// kalkan-kullanicilar.json next to the policy file.
func usersPath(configPath string) string {
	if p := os.Getenv("KALKAN_KULLANICILAR"); p != "" {
		return p
	}
	return filepath.Join(filepath.Dir(configPath), kullanici.DosyaAdi)
}

// stdin is where "kullanici ekle" reads the password; tests replace it.
var stdin io.Reader = os.Stdin

func readPassword() (string, error) {
	if p := os.Getenv("KALKAN_YENI_PAROLA"); p != "" {
		return p, nil
	}
	fmt.Fprint(os.Stderr, "Parola (en az 12 karakter, ekranda görünür; gizli girmek için KALKAN_YENI_PAROLA kullanın): ")
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func runUsers(args []string) error {
	if len(args) == 0 {
		return errors.New("alt komut gerekli: ekle <ad> [-rol yonetici|izleyici] | sil <ad> | liste")
	}
	fs := flag.NewFlagSet("kullanici", flag.ExitOnError)
	cfg := fs.String("yapilandirma", "", "politika dosyası; kullanıcı dosyası onun yanında tutulur")
	rol := fs.String("rol", string(kullanici.Izleyici), "yonetici (politika değiştirebilir) ya da izleyici")
	parseInterleaved(fs, args[1:])
	_, save := findConfig(*cfg)
	path := usersPath(save)
	l, err := kullanici.Oku(path)
	if err != nil {
		return err
	}

	switch args[0] {
	case "liste":
		if len(l.Kullanicilar) == 0 {
			fmt.Printf("Kullanıcı yok (%s). Panel tek parolayla ya da yalnız bu bilgisayardan açılır.\n", path)
			return nil
		}
		fmt.Printf("Dosya: %s\n", path)
		for _, k := range l.Kullanicilar {
			fmt.Printf("  %-24s %s\n", k.Ad, k.Rol)
		}
	case "ekle":
		if fs.NArg() != 1 {
			return errors.New("kullanıcı adı gerekli: kalkan kullanici ekle <ad> [-rol yonetici|izleyici]")
		}
		pw, err := readPassword()
		if err != nil {
			return err
		}
		ad := fs.Arg(0)
		yeni := !l.Sil(ad)
		if err := l.Ayarla(ad, pw, kullanici.Rol(*rol)); err != nil {
			return err
		}
		if l.YoneticiSayisi() == 0 {
			return errors.New("en az bir yonetici olmalı; ilk kullanıcıyı -rol yonetici ile ekleyin")
		}
		if err := l.Yaz(path); err != nil {
			return err
		}
		if yeni {
			fmt.Printf("✔ %q eklendi (%s).\n", ad, *rol)
		} else {
			fmt.Printf("✔ %q güncellendi (%s).\n", ad, *rol)
		}
	case "sil":
		if fs.NArg() != 1 {
			return errors.New("silinecek kullanıcı adı gerekli")
		}
		if !l.Sil(fs.Arg(0)) {
			return fmt.Errorf("kullanıcı %q yok", fs.Arg(0))
		}
		if len(l.Kullanicilar) > 0 && l.YoneticiSayisi() == 0 {
			return errors.New("son yonetici silinemez; önce başka bir kullanıcıyı -rol yonetici ile ekleyin")
		}
		if err := l.Yaz(path); err != nil {
			return err
		}
		fmt.Printf("✔ %q silindi.\n", fs.Arg(0))
		if len(l.Kullanicilar) == 0 {
			fmt.Println("Kullanıcı kalmadı: panel tek parolaya ya da yalnız bu bilgisayardan erişime döner.")
		}
	default:
		return fmt.Errorf("bilinmeyen alt komut %q", args[0])
	}

	if lic := loadLicenseQuiet(save); !lic.Var(lisans.Kullanicilar, time.Now()) && len(l.Kullanicilar) > 0 {
		fmt.Println("! Panel kullanıcıları Ekip ve Kurumsal lisansla çalışır. Geçerli lisans yokken panel kullanıcıları yok sayar.")
	}
	return nil
}

// loadLicenseQuiet loads the license without logging; nil is Topluluk.
func loadLicenseQuiet(configPath string) *lisans.Lisans {
	path := findLicense(configPath)
	if path == "" {
		return nil
	}
	l, err := lisans.Load(path)
	if err != nil {
		return nil
	}
	return l
}
