// Package lisans reads the license file that unlocks the paid editions
// (Ekip, Kurumsal). A license is a small JSON document signed with Ed25519;
// the program checks the signature against the public key built into it,
// offline: nothing is sent anywhere, so a customer's data never reaches
// the vendor.
//
// Without a license, or with an expired one, Kalkan runs as the free
// Topluluk edition. Protection itself (detection, masking, audit) is never
// switched off by licensing; only paid extras are.
package lisans

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Paket is an edition.
type Paket string

const (
	Topluluk Paket = "topluluk"
	Ekip     Paket = "ekip"
	Kurumsal Paket = "kurumsal"
)

// Ozellik is a paid feature that a license may unlock. Kullanicilar
// (internal/kullanici), RaporEposta and Arsiv (internal/zamanli),
// UyariKanallari (internal/uyari) and CokluGecit (panel/gecitler.go) are
// built, and of Kurumsal OzelKurallar (detect/ozel.go), Verbis
// (internal/verbis) and SSO (internal/sso, OIDC): all are built.
type Ozellik string

const (
	Kullanicilar   Ozellik = "kullanicilar"    // panelde kullanıcı girişi ve roller
	CokluGecit     Ozellik = "coklu_gecit"     // birden çok ağ geçidi, tek panel
	RaporEposta    Ozellik = "rapor_eposta"    // zamanlanmış rapor e-postası
	UyariKanallari Ozellik = "uyari_kanallari" // e-posta, Slack, Teams uyarıları
	Arsiv          Ozellik = "arsiv"           // rapor arşivi
	SSO            Ozellik = "sso"             // OpenID Connect
	Verbis         Ozellik = "verbis"          // VERBİS dışa aktarım paketi
	OzelKurallar   Ozellik = "ozel_kurallar"   // kuruma özel kurallar ve sözlükler
)

var ekipOzellikleri = []Ozellik{Kullanicilar, CokluGecit, RaporEposta, UyariKanallari, Arsiv}

var paketOzellikleri = map[Paket][]Ozellik{
	Ekip:     ekipOzellikleri,
	Kurumsal: append(append([]Ozellik{}, ekipOzellikleri...), SSO, Verbis, OzelKurallar),
}

// Bilgi is the signed content of a license.
type Bilgi struct {
	Surum    int    `json:"v"`         // biçim sürümü: 1
	No       string `json:"no"`        // lisans numarası, faturayla eşleşir
	Musteri  string `json:"musteri"`   // şirket adı
	Paket    Paket  `json:"paket"`     // ekip | kurumsal
	AgGecidi int    `json:"ag_gecidi"` // izin verilen ağ geçidi sayısı
	Verilis  string `json:"verilis"`   // YYYY-AA-GG
	Bitis    string `json:"bitis"`     // YYYY-AA-GG, bu gün dahil geçerli
}

// file is the license file on disk.
type file struct {
	Urun string `json:"urun"`
	Veri string `json:"veri"` // base64(JSON(Bilgi))
	Imza string `json:"imza"` // base64(Ed25519(imzaOneki + veri baytları))
}

const (
	urun      = "kvkk-kalkan-lisans"
	imzaOneki = "kvkk-kalkan/lisans/v1\n"
	tarih     = "2006-01-02"
)

// turkiye is Türkiye time (UTC+3 all year since 2016); a fixed zone needs
// no tz database, which Windows builds may lack.
var turkiye = time.FixedZone("TRT", 3*60*60)

// Lisans is a license whose signature has been checked. A nil *Lisans is
// the free edition; every method accepts it.
type Lisans struct {
	Bilgi
	son time.Time // geçerliliğin bittiği an (bitiş gününün ertesi 00:00)
}

var (
	ErrImza   = errors.New("lisans imzası geçersiz: dosya değiştirilmiş ya da bu programa ait değil")
	ErrBicim  = errors.New("lisans dosyası okunamadı")
	ErrIcerik = errors.New("lisans içeriği geçersiz")
)

// Parse checks a license file's signature with the built-in public key and
// returns its content. An expired license still parses; ask Gecerli.
func Parse(data []byte) (*Lisans, error) {
	return parse(data, acikAnahtar)
}

func parse(data []byte, pub ed25519.PublicKey) (*Lisans, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var f file
	if err := json.Unmarshal(data, &f); err != nil || f.Urun != urun {
		return nil, ErrBicim
	}
	payload, err1 := base64.StdEncoding.DecodeString(f.Veri)
	sig, err2 := base64.StdEncoding.DecodeString(f.Imza)
	if err1 != nil || err2 != nil {
		return nil, ErrBicim
	}
	if len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, signed(payload), sig) {
		return nil, ErrImza
	}
	var b Bilgi
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIcerik, err)
	}
	return check(b)
}

func check(b Bilgi) (*Lisans, error) {
	bad := func(why string) (*Lisans, error) { return nil, fmt.Errorf("%w: %s", ErrIcerik, why) }
	if b.Surum != 1 {
		return bad(fmt.Sprintf("desteklenmeyen biçim sürümü %d; programı güncelleyin", b.Surum))
	}
	if _, ok := paketOzellikleri[b.Paket]; !ok {
		return bad(fmt.Sprintf("bilinmeyen paket %q", b.Paket))
	}
	if strings.TrimSpace(b.Musteri) == "" || strings.TrimSpace(b.No) == "" {
		return bad("müşteri adı ve lisans numarası gerekli")
	}
	if b.AgGecidi < 1 {
		return bad("ağ geçidi sayısı en az 1 olmalı")
	}
	from, err1 := time.ParseInLocation(tarih, b.Verilis, turkiye)
	to, err2 := time.ParseInLocation(tarih, b.Bitis, turkiye)
	if err1 != nil || err2 != nil {
		return bad("tarihler YYYY-AA-GG biçiminde olmalı")
	}
	if to.Before(from) {
		return bad("bitiş tarihi veriliş tarihinden önce")
	}
	return &Lisans{Bilgi: b, son: to.AddDate(0, 0, 1)}, nil
}

func signed(payload []byte) []byte {
	return append([]byte(imzaOneki), payload...)
}

// Sign makes a license file. Only the vendor's license tool calls it; the
// private key never ships with the program.
func Sign(b Bilgi, priv ed25519.PrivateKey) ([]byte, error) {
	if b.Surum == 0 {
		b.Surum = 1
	}
	if _, err := check(b); err != nil {
		return nil, err
	}
	if len(priv) != ed25519.PrivateKeySize {
		return nil, errors.New("özel anahtar geçersiz")
	}
	payload, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	f := file{
		Urun: urun,
		Veri: base64.StdEncoding.EncodeToString(payload),
		Imza: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, signed(payload))),
	}
	out, err := json.MarshalIndent(f, "", "  ")
	return append(out, '\n'), err
}

// Load reads and checks a license file.
func Load(path string) (*Lisans, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	l, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return l, nil
}

// Gecerli reports whether the license is in force at now.
func (l *Lisans) Gecerli(now time.Time) bool {
	return l != nil && now.Before(l.son)
}

// KalanGun is the number of days left, the last day counted; 0 once expired.
func (l *Lisans) KalanGun(now time.Time) int {
	if !l.Gecerli(now) {
		return 0
	}
	return int((l.son.Sub(now) + 24*time.Hour - 1) / (24 * time.Hour))
}

// Etkin is the edition in force at now: Topluluk without a valid license.
func (l *Lisans) Etkin(now time.Time) Paket {
	if !l.Gecerli(now) {
		return Topluluk
	}
	return l.Paket
}

// Var reports whether feature o is unlocked at now.
func (l *Lisans) Var(o Ozellik, now time.Time) bool {
	for _, x := range paketOzellikleri[l.Etkin(now)] {
		if x == o {
			return true
		}
	}
	return false
}

// Ad is the edition's display name.
func (p Paket) Ad() string {
	switch p {
	case Ekip:
		return "Ekip"
	case Kurumsal:
		return "Kurumsal"
	}
	return "Topluluk"
}

// Ozet is the license status for the panel and the lisans command.
type Ozet struct {
	Paket    Paket  `json:"paket"`
	Ad       string `json:"ad"`
	Musteri  string `json:"musteri,omitempty"`
	No       string `json:"no,omitempty"`
	AgGecidi int    `json:"ag_gecidi,omitempty"`
	Bitis    string `json:"bitis,omitempty"`
	KalanGun int    `json:"kalan_gun,omitempty"`
	Doldu    bool   `json:"doldu,omitempty"` // lisans var ama süresi bitti
	Yakinda  bool   `json:"yakinda,omitempty"`
}

// UyariGun is how many days before expiry Kalkan starts warning.
const UyariGun = 30

// Ozetle summarises the license at now.
func (l *Lisans) Ozetle(now time.Time) Ozet {
	p := l.Etkin(now)
	o := Ozet{Paket: p, Ad: p.Ad()}
	if l == nil {
		return o
	}
	o.Musteri, o.No, o.AgGecidi, o.Bitis = l.Musteri, l.No, l.AgGecidi, l.Bitis
	o.KalanGun = l.KalanGun(now)
	o.Doldu = !l.Gecerli(now)
	o.Yakinda = !o.Doldu && o.KalanGun <= UyariGun
	return o
}

// YalnizTest returns a license with the given content without a signature.
// It is for other packages' tests: a running program only ever gets a
// license from Load or Parse, which check the signature.
func YalnizTest(b Bilgi) (*Lisans, error) {
	if b.Surum == 0 {
		b.Surum = 1
	}
	return check(b)
}
