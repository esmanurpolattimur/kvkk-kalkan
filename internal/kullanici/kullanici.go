// Package kullanici keeps the panel's users and their roles (Ekip özelliği:
// "panelde kullanıcı girişi ve roller"). Users live in a small JSON file
// next to the policy file; passwords are stored only as PBKDF2-SHA256
// hashes. The panel reloads the file when it changes, so "kalkan kullanici"
// commands take effect without a restart.
package kullanici

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Rol is what a user may do in the panel.
type Rol string

const (
	Yonetici Rol = "yonetici" // her şey, politika değiştirme dahil
	Izleyici Rol = "izleyici" // özet, rapor ve deneme; politika değiştiremez
)

// Gecerli reports whether r is a known role.
func (r Rol) Gecerli() bool { return r == Yonetici || r == Izleyici }

// DosyaAdi is the default users file name, next to the policy file.
const DosyaAdi = "kalkan-kullanicilar.json"

// MinParola is the shortest password accepted.
const MinParola = 12

// Kullanici is one panel user.
type Kullanici struct {
	Ad   string `json:"ad"`
	Rol  Rol    `json:"rol"`
	Ozet string `json:"ozet"` // pbkdf2-sha256$tekrar$tuz$özet (base64)
}

type dosya struct {
	Surum        int         `json:"surum"`
	Kullanicilar []Kullanici `json:"kullanicilar"`
}

// Liste is the users file's content.
type Liste struct {
	Kullanicilar []Kullanici
}

const (
	sema   = "pbkdf2-sha256"
	tuzLen = 16
	ozLen  = 32
)

// tekrar is the PBKDF2 iteration count (OWASP 2023). Tests lower it.
var tekrar = 600_000

var (
	ErrAd     = errors.New("kullanıcı adı 1–64 karakter olmalı; boşluk, ':' ve denetim karakteri içeremez")
	ErrParola = fmt.Errorf("parola en az %d karakter olmalı", MinParola)
	ErrRol    = errors.New("rol yonetici ya da izleyici olmalı")
)

func adGecerli(ad string) bool {
	if n := len([]rune(ad)); n < 1 || n > 64 {
		return false
	}
	for _, r := range ad {
		if r == ':' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// Oz hashes a password for storage.
func Oz(parola string) (string, error) {
	tuz := make([]byte, tuzLen)
	if _, err := rand.Read(tuz); err != nil {
		return "", err
	}
	return ozle(parola, tuz, tekrar)
}

func ozle(parola string, tuz []byte, n int) (string, error) {
	k, err := pbkdf2.Key(sha256.New, parola, tuz, n, ozLen)
	if err != nil {
		return "", err
	}
	e := base64.RawStdEncoding
	return sema + "$" + strconv.Itoa(n) + "$" + e.EncodeToString(tuz) + "$" + e.EncodeToString(k), nil
}

// esles checks parola against a stored hash.
func esles(parola, ozet string) bool {
	p := strings.Split(ozet, "$")
	if len(p) != 4 || p[0] != sema {
		return false
	}
	n, err := strconv.Atoi(p[1])
	if err != nil || n < 1 || n > 10_000_000 {
		return false
	}
	e := base64.RawStdEncoding
	tuz, err1 := e.DecodeString(p[2])
	want, err2 := e.DecodeString(p[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, parola, tuz, n, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// Oku reads a users file. A missing file is an empty list.
func Oku(path string) (*Liste, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Liste{}, nil
	}
	if err != nil {
		return nil, err
	}
	var d dosya
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if d.Surum != 1 {
		return nil, fmt.Errorf("%s: bilinmeyen sürüm %d", path, d.Surum)
	}
	for _, k := range d.Kullanicilar {
		if !adGecerli(k.Ad) || !k.Rol.Gecerli() || !strings.HasPrefix(k.Ozet, sema+"$") {
			return nil, fmt.Errorf("%s: %q kaydı geçersiz", path, k.Ad)
		}
	}
	return &Liste{Kullanicilar: d.Kullanicilar}, nil
}

// Yaz writes the list atomically with 0600 permissions.
func (l *Liste) Yaz(path string) error {
	b, err := json.MarshalIndent(dosya{Surum: 1, Kullanicilar: l.Kullanicilar}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".kullanicilar-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Ayarla adds a user or changes an existing user's password and role.
func (l *Liste) Ayarla(ad, parola string, rol Rol) error {
	if !adGecerli(ad) {
		return ErrAd
	}
	if len([]rune(parola)) < MinParola {
		return ErrParola
	}
	if !rol.Gecerli() {
		return ErrRol
	}
	oz, err := Oz(parola)
	if err != nil {
		return err
	}
	k := Kullanici{Ad: ad, Rol: rol, Ozet: oz}
	if i := slices.IndexFunc(l.Kullanicilar, func(x Kullanici) bool { return x.Ad == ad }); i >= 0 {
		l.Kullanicilar[i] = k
	} else {
		l.Kullanicilar = append(l.Kullanicilar, k)
	}
	return nil
}

// Sil removes a user; it reports whether the user existed.
func (l *Liste) Sil(ad string) bool {
	n := len(l.Kullanicilar)
	l.Kullanicilar = slices.DeleteFunc(l.Kullanicilar, func(x Kullanici) bool { return x.Ad == ad })
	return len(l.Kullanicilar) != n
}

// YoneticiSayisi counts users with the yonetici role.
func (l *Liste) YoneticiSayisi() int {
	n := 0
	for _, k := range l.Kullanicilar {
		if k.Rol == Yonetici {
			n++
		}
	}
	return n
}

// Depo serves a users file to the panel: it reloads the file when it
// changes and remembers successful logins for a while, because PBKDF2 on
// every Basic-auth request would make the panel slow.
type Depo struct {
	Yol string
	Now func() time.Time

	mu     sync.Mutex
	liste  *Liste
	mtime  time.Time
	size   int64
	err    error
	onbel  map[[32]byte]onbellek
	yuklen bool
}

type onbellek struct {
	k     Kullanici
	bitis time.Time
}

const onbellekSure = 10 * time.Minute

func (d *Depo) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// yenile reloads the file if it changed. Caller holds d.mu.
func (d *Depo) yenile() {
	st, err := os.Stat(d.Yol)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if d.liste == nil || len(d.liste.Kullanicilar) > 0 || !d.yuklen {
			d.liste, d.err, d.onbel, d.yuklen = &Liste{}, nil, nil, true
		}
		d.mtime, d.size = time.Time{}, 0
		return
	case err != nil:
		d.err = err
		return
	}
	if d.yuklen && st.ModTime().Equal(d.mtime) && st.Size() == d.size {
		return
	}
	l, err := Oku(d.Yol)
	d.mtime, d.size, d.yuklen = st.ModTime(), st.Size(), true
	if err != nil {
		// Bozuk dosyada eski listeyle devam edilmez: kimse giremez, hata görünür.
		d.liste, d.err, d.onbel = &Liste{}, err, nil
		return
	}
	d.liste, d.err, d.onbel = l, nil, nil
}

// Etkin reports whether the file has at least one user, and the error, if
// any, from reading it. A broken file counts as active so that the panel
// fails closed instead of opening up.
func (d *Depo) Etkin() (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.yenile()
	return d.err != nil || len(d.liste.Kullanicilar) > 0, d.err
}

// Dogrula checks a name and password and returns the user.
func (d *Depo) Dogrula(ad, parola string) (Kullanici, bool) {
	anahtar := sha256.Sum256([]byte(ad + "\x00" + parola))
	now := d.now()
	d.mu.Lock()
	d.yenile()
	if c, ok := d.onbel[anahtar]; ok && now.Before(c.bitis) {
		d.mu.Unlock()
		return c.k, true
	}
	var k Kullanici
	bulundu := false
	if d.err == nil {
		for _, x := range d.liste.Kullanicilar {
			if x.Ad == ad {
				k, bulundu = x, true
			}
		}
	}
	d.mu.Unlock()

	if !bulundu {
		// Olmayan kullanıcıda da aynı süre harcanır (kullanıcı adı tahmini).
		esles(parola, sahte())
		return Kullanici{}, false
	}
	if !esles(parola, k.Ozet) {
		return Kullanici{}, false
	}
	d.mu.Lock()
	if d.onbel == nil {
		d.onbel = map[[32]byte]onbellek{}
	}
	if len(d.onbel) > 1000 {
		clear(d.onbel)
	}
	d.onbel[anahtar] = onbellek{k: k, bitis: now.Add(onbellekSure)}
	d.mu.Unlock()
	return k, true
}

// sahte is a hash with the real cost, used for unknown user names. It is
// built on first use so that other commands do not pay for it.
var sahte = sync.OnceValue(func() string {
	s, _ := ozle("kalkan-sahte-parola", make([]byte, tuzLen), tekrar)
	return s
})
