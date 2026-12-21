package sso_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/sso"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/sso/ssotest"
)

func ayar(p *ssotest.Saglayici) sso.Ayar {
	return sso.Ayar{Saglayici: p.URL, IstemciID: p.ClientID, DonusAdresi: "https://kalkan.ornek/panel/sso/donus",
		Yoneticiler: []string{"ayse@ornek.com", "grup:kalkan-yonetici"}, Izleyiciler: []string{"alan:ornek.com"}}
}

// giris runs Baslat and Donus and returns the result of Donus.
func giris(t *testing.T, c *sso.Istemci, p *ssotest.Saglayici, edit func(stateCookie *http.Cookie, q map[string][]string)) (sso.Kimlik, *http.Cookie, error) {
	t.Helper()
	w := httptest.NewRecorder()
	c.Baslat(w, httptest.NewRequest("GET", "/panel/sso/giris", nil))
	if w.Code != http.StatusFound {
		t.Fatalf("başlat: %d %s", w.Code, w.Body)
	}
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "code_challenge_method=S256") || !strings.Contains(loc, "nonce=") {
		t.Fatalf("yönlendirme: %s", loc)
	}
	var state *http.Cookie
	for _, ck := range w.Result().Cookies() {
		if ck.Name == "kalkan_sso_durum" {
			state = ck
		}
	}
	q, _ := p.Onayla(loc)
	if edit != nil {
		edit(state, q)
	}
	r := httptest.NewRequest("GET", "/panel/sso/donus?"+urlEncode(q), nil)
	if state != nil {
		r.AddCookie(state)
	}
	w = httptest.NewRecorder()
	k, _, err := c.Donus(w, r)
	var sess *http.Cookie
	for _, ck := range w.Result().Cookies() {
		if ck.Name == sso.OturumCerezi && ck.MaxAge > 0 {
			sess = ck
		}
	}
	return k, sess, err
}

func urlEncode(q map[string][]string) string {
	var parts []string
	for k, vs := range q {
		for _, v := range vs {
			parts = append(parts, k+"="+v)
		}
	}
	return strings.Join(parts, "&")
}

func TestGirisVeRoller(t *testing.T) {
	p := ssotest.Yeni(t)
	c := &sso.Istemci{Ayar: ayar(p)}
	for _, tc := range []struct {
		claims map[string]any
		ad     string
		rol    string
	}{
		{map[string]any{"email": "Ayse@ornek.com"}, "ayse@ornek.com", "yonetici"},
		{map[string]any{"email": "mehmet@ornek.com"}, "mehmet@ornek.com", "izleyici"},
		{map[string]any{"email": "x@baska.com", "groups": []string{"kalkan-yonetici"}}, "x@baska.com", "yonetici"},
		{map[string]any{"preferred_username": "zeynep@ornek.com"}, "zeynep@ornek.com", "izleyici"},
	} {
		p.Claims = tc.claims
		k, sess, err := giris(t, c, p, nil)
		if err != nil || k.Ad != tc.ad || k.Rol != tc.rol || sess == nil {
			t.Fatalf("%v: %+v %v", tc.claims, k, err)
		}
		r := httptest.NewRequest("GET", "/panel/", nil)
		r.AddCookie(sess)
		if got, ok := c.Oturum(r); !ok || got != k {
			t.Fatalf("oturum: %+v %v", got, ok)
		}
	}
}

func TestReddedilenler(t *testing.T) {
	p := ssotest.Yeni(t)
	c := &sso.Istemci{Ayar: ayar(p)}
	cases := map[string]struct {
		claims map[string]any
		bozuk  func(string) string
		edit   func(*http.Cookie, map[string][]string)
	}{
		"yetkisiz kullanıcı":    {claims: map[string]any{"email": "x@baska.com"}},
		"doğrulanmamış e-posta": {claims: map[string]any{"email": "ayse@ornek.com", "email_verified": false}},
		"başka uygulama":        {claims: map[string]any{"email": "ayse@ornek.com", "aud": "baska"}},
		"başka sağlayıcı":       {claims: map[string]any{"email": "ayse@ornek.com", "iss": "https://kotu.ornek"}},
		"süresi dolmuş":         {claims: map[string]any{"email": "ayse@ornek.com", "exp": 1000}},
		"yanlış nonce":          {claims: map[string]any{"email": "ayse@ornek.com", "nonce": "x"}},
		"imza bozuk":            {claims: map[string]any{"email": "ayse@ornek.com"}, bozuk: func(s string) string { return s[:len(s)-4] + "AAAA" }},
		"alg none": {claims: map[string]any{"email": "ayse@ornek.com"}, bozuk: func(s string) string {
			parts := strings.Split(s, ".")
			return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." + parts[1] + "."
		}},
		"çerezsiz dönüş (CSRF)":  {claims: map[string]any{"email": "ayse@ornek.com"}, edit: func(ck *http.Cookie, q map[string][]string) { ck.Value = "baska" }},
		"PKCE doğrulayıcısı yok": {claims: map[string]any{"email": "ayse@ornek.com"}, edit: func(ck *http.Cookie, q map[string][]string) { q["code"] = []string{"uydurma"} }},
	}
	for ad, tc := range cases {
		p.Claims, p.Bozuk = tc.claims, tc.bozuk
		if k, sess, err := giris(t, c, p, tc.edit); err == nil || sess != nil {
			t.Errorf("%s: kabul edildi %+v", ad, k)
		}
	}
	// Aynı state ikinci kez kullanılamaz.
	p.Claims, p.Bozuk = map[string]any{"email": "ayse@ornek.com"}, nil
	var saved *http.Cookie
	var savedQ map[string][]string
	if _, _, err := giris(t, c, p, func(ck *http.Cookie, q map[string][]string) { saved, savedQ = ck, q }); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/panel/sso/donus?"+urlEncode(savedQ), nil)
	r.AddCookie(saved)
	if _, _, err := c.Donus(httptest.NewRecorder(), r); err == nil {
		t.Fatal("state yeniden kullanıldı")
	}
}

func TestCikis(t *testing.T) {
	p := ssotest.Yeni(t)
	c := &sso.Istemci{Ayar: ayar(p)}
	p.Claims = map[string]any{"email": "ayse@ornek.com"}
	_, sess, err := giris(t, c, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/panel/sso/cikis", nil)
	r.AddCookie(sess)
	c.Cikis(httptest.NewRecorder(), r)
	if _, ok := c.Oturum(r); ok {
		t.Fatal("çıkıştan sonra oturum sürüyor")
	}
}

func TestAyarDogrula(t *testing.T) {
	ok := sso.Ayar{Saglayici: "https://login.ornek/v2.0", IstemciID: "x", DonusAdresi: "https://k.ornek/panel/sso/donus", Yoneticiler: []string{"a@b.com"}}
	if err := ok.Dogrula(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []func(*sso.Ayar){
		func(a *sso.Ayar) { a.Saglayici = "http://login.ornek" },
		func(a *sso.Ayar) { a.IstemciID = "" },
		func(a *sso.Ayar) { a.DonusAdresi = "https://k.ornek/baska" },
		func(a *sso.Ayar) { a.DonusAdresi = "http://k.ornek/panel/sso/donus" },
		func(a *sso.Ayar) { a.Yoneticiler = nil },
		func(a *sso.Ayar) { a.Izleyiciler = []string{"herkes"} },
	} {
		a := ok
		bad(&a)
		if a.Dogrula() == nil {
			t.Errorf("%+v kabul edildi", a)
		}
	}
}
