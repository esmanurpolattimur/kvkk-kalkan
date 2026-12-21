// Package sso signs panel users in with the organisation's identity
// provider over OpenID Connect (Kurumsal): Microsoft Entra ID, Google
// Workspace, Okta, Keycloak, ADFS and others.
//
// The flow is the authorization code flow with PKCE (S256), a state value
// bound to a cookie (no login CSRF) and a nonce. The ID token is accepted
// only when signed with RS256 or ES256 by a key from the provider's JWKS
// and when issuer, audience, expiry and nonce match. Roles come from the
// policy: an e-mail address, an e-mail domain or a group claim value.
package sso

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Ayar is the sso section of the policy file.
type Ayar struct {
	// Saglayici is the issuer URL, e.g.
	// https://login.microsoftonline.com/<kiracı>/v2.0
	Saglayici     string `yaml:"saglayici"`
	IstemciID     string `yaml:"istemci_id"`
	IstemciSirEnv string `yaml:"istemci_sir_env"`
	// DonusAdresi is the redirect URI registered with the provider:
	// https://<panel>/panel/sso/donus
	DonusAdresi string `yaml:"donus_adresi"`
	// Yoneticiler and Izleyiciler: "ayse@sirket.com", "alan:sirket.com"
	// or "grup:<grup talebindeki değer>".
	Yoneticiler []string `yaml:"yoneticiler"`
	Izleyiciler []string `yaml:"izleyiciler"`
	GrupTalebi  string   `yaml:"grup_talebi"` // varsayılan: groups
	OturumSaat  int      `yaml:"oturum_saat"` // varsayılan: 8
}

// Tanimli reports whether SSO is configured.
func (a Ayar) Tanimli() bool { return a.Saglayici != "" }

// Dogrula checks the settings.
func (a Ayar) Dogrula() error {
	if !a.Tanimli() {
		return nil
	}
	if err := httpsURL(a.Saglayici); err != nil {
		return fmt.Errorf("sso.saglayici: %w", err)
	}
	if a.IstemciID == "" {
		return errors.New("sso.istemci_id gerekli")
	}
	u, err := url.Parse(a.DonusAdresi)
	if err != nil || u.Host == "" || !strings.HasSuffix(u.Path, "/panel/sso/donus") {
		return errors.New("sso.donus_adresi https://<panel adresi>/panel/sso/donus olmalı")
	}
	if u.Scheme != "https" && !loopbackHost(u.Hostname()) {
		return errors.New("sso.donus_adresi https olmalı")
	}
	if len(a.Yoneticiler) == 0 {
		return errors.New("sso.yoneticiler boş: en az bir yönetici kuralı gerekli")
	}
	for _, k := range append(slices.Clone(a.Yoneticiler), a.Izleyiciler...) {
		if !strings.HasPrefix(k, "alan:") && !strings.HasPrefix(k, "grup:") && !strings.Contains(k, "@") {
			return fmt.Errorf("sso kuralı %q: e-posta, alan:<alan adı> ya da grup:<değer> olmalı", k)
		}
	}
	if a.OturumSaat < 0 || a.OturumSaat > 24*30 {
		return errors.New("sso.oturum_saat 0–720 olmalı")
	}
	return nil
}

func loopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// httpsURL accepts https URLs, and http only on loopback (tests, a local
// Keycloak).
func httpsURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return errors.New("geçerli bir adres değil")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopbackHost(u.Hostname())) {
		return errors.New("https olmalı")
	}
	return nil
}

// Kimlik is a signed-in user.
type Kimlik struct {
	Ad  string // e-posta ya da kullanıcı adı
	Rol string // yonetici | izleyici
}

// Istemci runs the sign-in flow and holds the sessions.
type Istemci struct {
	Ayar Ayar
	HTTP *http.Client
	Now  func() time.Time

	mu        sync.Mutex
	meta      *metadata
	metaZam   time.Time
	keys      map[string]crypto.PublicKey
	keysZam   time.Time
	bekleyen  map[string]bekleyen
	oturumlar map[string]oturum
}

type metadata struct {
	Issuer      string   `json:"issuer"`
	AuthURL     string   `json:"authorization_endpoint"`
	TokenURL    string   `json:"token_endpoint"`
	JWKSURL     string   `json:"jwks_uri"`
	EndSession  string   `json:"end_session_endpoint"`
	AuthMethods []string `json:"token_endpoint_auth_methods_supported"`
}

type bekleyen struct {
	verifier, nonce, geri string
	son                   time.Time
}

type oturum struct {
	Kimlik
	son time.Time
}

// Çerez adları.
const (
	OturumCerezi = "kalkan_oturum"
	durumCerezi  = "kalkan_sso_durum"
)

const (
	bekleyenOmur = 10 * time.Minute
	maxBekleyen  = 1000
	maxOturum    = 10000
	saatPayi     = 2 * time.Minute
)

func (c *Istemci) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Istemci) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func rastgele() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (c *Istemci) getJSON(ctx context.Context, u string, v any) error {
	if err := httpsURL(u); err != nil {
		return fmt.Errorf("%s: %w", u, err)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	resp, err := c.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// discover reads and caches the provider metadata for an hour.
func (c *Istemci) discover(ctx context.Context) (*metadata, error) {
	c.mu.Lock()
	m, at := c.meta, c.metaZam
	c.mu.Unlock()
	if m != nil && c.now().Sub(at) < time.Hour {
		return m, nil
	}
	var nm metadata
	iss := strings.TrimSuffix(c.Ayar.Saglayici, "/")
	if err := c.getJSON(ctx, iss+"/.well-known/openid-configuration", &nm); err != nil {
		return nil, fmt.Errorf("sağlayıcı bilgisi okunamadı: %w", err)
	}
	if strings.TrimSuffix(nm.Issuer, "/") != iss {
		return nil, fmt.Errorf("sağlayıcının issuer değeri %q, ayardaki %q ile aynı değil", nm.Issuer, c.Ayar.Saglayici)
	}
	for _, u := range []string{nm.AuthURL, nm.TokenURL, nm.JWKSURL} {
		if err := httpsURL(u); err != nil {
			return nil, fmt.Errorf("sağlayıcı adresi %q: %w", u, err)
		}
	}
	c.mu.Lock()
	c.meta, c.metaZam = &nm, c.now()
	c.mu.Unlock()
	return &nm, nil
}

// Baslat redirects the browser to the provider. geri is the panel page
// to return to after sign-in.
func (c *Istemci) Baslat(w http.ResponseWriter, r *http.Request) {
	m, err := c.discover(r.Context())
	if err != nil {
		http.Error(w, "tek oturum açma başlatılamadı: "+err.Error(), http.StatusBadGateway)
		return
	}
	state, nonce, verifier := rastgele(), rastgele(), rastgele()
	sum := sha256.Sum256([]byte(verifier))
	now := c.now()
	c.mu.Lock()
	if c.bekleyen == nil {
		c.bekleyen = map[string]bekleyen{}
	}
	for k, b := range c.bekleyen {
		if now.After(b.son) {
			delete(c.bekleyen, k)
		}
	}
	if len(c.bekleyen) >= maxBekleyen {
		c.mu.Unlock()
		http.Error(w, "çok fazla bekleyen giriş; biraz sonra tekrar deneyin", http.StatusTooManyRequests)
		return
	}
	c.bekleyen[state] = bekleyen{verifier, nonce, "/panel/", now.Add(bekleyenOmur)}
	c.mu.Unlock()

	http.SetCookie(w, &http.Cookie{Name: durumCerezi, Value: state, Path: "/panel/sso/", HttpOnly: true,
		Secure: guvenli(r), SameSite: http.SameSiteLaxMode, MaxAge: int(bekleyenOmur.Seconds())})
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {c.Ayar.IstemciID},
		"redirect_uri":          {c.Ayar.DonusAdresi},
		"scope":                 {"openid email profile"},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	sep := "?"
	if strings.Contains(m.AuthURL, "?") {
		sep = "&"
	}
	http.Redirect(w, r, m.AuthURL+sep+q.Encode(), http.StatusFound)
}

func guvenli(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// Hata is a sign-in failure shown to the user.
type Hata struct{ Mesaj string }

func (e *Hata) Error() string { return e.Mesaj }

// Donus completes the sign-in on the redirect URI, starts a session and
// returns the user and the page to go to.
func (c *Istemci) Donus(w http.ResponseWriter, r *http.Request) (Kimlik, string, error) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		return Kimlik{}, "", &Hata{"sağlayıcı girişi reddetti: " + e + " " + q.Get("error_description")}
	}
	state := q.Get("state")
	ck, err := r.Cookie(durumCerezi)
	if state == "" || err != nil || ck.Value != state {
		return Kimlik{}, "", &Hata{"giriş isteği bu tarayıcıdan başlatılmamış ya da süresi dolmuş; yeniden deneyin"}
	}
	http.SetCookie(w, &http.Cookie{Name: durumCerezi, Value: "", Path: "/panel/sso/", MaxAge: -1, HttpOnly: true, Secure: guvenli(r)})
	c.mu.Lock()
	b, ok := c.bekleyen[state]
	delete(c.bekleyen, state)
	c.mu.Unlock()
	if !ok || c.now().After(b.son) {
		return Kimlik{}, "", &Hata{"giriş isteğinin süresi doldu; yeniden deneyin"}
	}
	code := q.Get("code")
	if code == "" {
		return Kimlik{}, "", &Hata{"sağlayıcı kod göndermedi"}
	}
	m, err := c.discover(r.Context())
	if err != nil {
		return Kimlik{}, "", err
	}
	raw, err := c.exchange(r.Context(), m, code, b.verifier)
	if err != nil {
		return Kimlik{}, "", err
	}
	claims, err := c.verify(r.Context(), m, raw, b.nonce)
	if err != nil {
		return Kimlik{}, "", err
	}
	k, err := c.rol(claims)
	if err != nil {
		return Kimlik{}, "", err
	}
	c.oturumAc(w, r, k)
	return k, b.geri, nil
}

func (c *Istemci) exchange(ctx context.Context, m *metadata, code, verifier string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {c.Ayar.DonusAdresi},
		"client_id":     {c.Ayar.IstemciID},
		"code_verifier": {verifier},
	}
	secret := ""
	if c.Ayar.IstemciSirEnv != "" {
		secret = getenv(c.Ayar.IstemciSirEnv)
	}
	basic := secret != "" && (len(m.AuthMethods) == 0 || slices.Contains(m.AuthMethods, "client_secret_basic"))
	if secret != "" && !basic {
		form.Set("client_secret", secret)
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", m.TokenURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic {
		req.SetBasicAuth(url.QueryEscape(c.Ayar.IstemciID), url.QueryEscape(secret))
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return "", fmt.Errorf("token alınamadı: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		IDToken string `json:"id_token"`
		Err     string `json:"error"`
		Desc    string `json:"error_description"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
	if resp.StatusCode != 200 || out.IDToken == "" {
		return "", &Hata{fmt.Sprintf("sağlayıcı token vermedi (HTTP %d %s %s)", resp.StatusCode, out.Err, out.Desc)}
	}
	return out.IDToken, nil
}

// getenv is os.Getenv; tests replace it.
var getenv = osGetenv

// jwk is one key of a JWKS.
type jwk struct {
	Kty, Kid, Use, Alg, N, E, Crv, X, Y string
}

func (k jwk) publicKey() (crypto.PublicKey, error) {
	dec := base64.RawURLEncoding.DecodeString
	switch k.Kty {
	case "RSA":
		n, err1 := dec(k.N)
		e, err2 := dec(k.E)
		if err1 != nil || err2 != nil || len(e) > 4 {
			return nil, errors.New("bozuk RSA anahtarı")
		}
		pk := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if pk.N.BitLen() < 2048 {
			return nil, errors.New("RSA anahtarı 2048 bitten kısa")
		}
		return pk, nil
	case "EC":
		if k.Crv != "P-256" {
			return nil, errors.New("desteklenmeyen eğri " + k.Crv)
		}
		x, err1 := dec(k.X)
		y, err2 := dec(k.Y)
		if err1 != nil || err2 != nil || len(x) != 32 || len(y) != 32 {
			return nil, errors.New("bozuk EC anahtarı")
		}
		pub := append([]byte{4}, append(x, y...)...)
		return ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pub)
	}
	return nil, errors.New("desteklenmeyen anahtar türü " + k.Kty)
}

// key returns the provider key with kid, refreshing the JWKS when the kid
// is unknown (key rotation), at most once a minute.
func (c *Istemci) key(ctx context.Context, m *metadata, kid string) (crypto.PublicKey, error) {
	c.mu.Lock()
	k, ok := c.keys[kid]
	fresh := c.now().Sub(c.keysZam) < time.Minute
	c.mu.Unlock()
	if ok {
		return k, nil
	}
	if fresh {
		return nil, errors.New("imza anahtarı sağlayıcıda yok")
	}
	var set struct{ Keys []jwk }
	if err := c.getJSON(ctx, m.JWKSURL, &set); err != nil {
		return nil, fmt.Errorf("imza anahtarları okunamadı: %w", err)
	}
	keys := map[string]crypto.PublicKey{}
	for _, j := range set.Keys {
		if j.Use != "" && j.Use != "sig" {
			continue
		}
		if pk, err := j.publicKey(); err == nil {
			keys[j.Kid] = pk
		}
	}
	c.mu.Lock()
	c.keys, c.keysZam = keys, c.now()
	c.mu.Unlock()
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, errors.New("imza anahtarı sağlayıcıda yok")
}

// verify checks the ID token and returns its claims.
func (c *Istemci) verify(ctx context.Context, m *metadata, raw, nonce string) (map[string]any, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, &Hata{"ID token biçimi bozuk"}
	}
	hb, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	pb, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	sig, err3 := base64.RawURLEncoding.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, &Hata{"ID token biçimi bozuk"}
	}
	var h struct{ Alg, Kid string }
	if json.Unmarshal(hb, &h) != nil {
		return nil, &Hata{"ID token başlığı bozuk"}
	}
	if h.Alg != "RS256" && h.Alg != "ES256" {
		return nil, &Hata{"ID token imza algoritması kabul edilmiyor: " + h.Alg}
	}
	pk, err := c.key(ctx, m, h.Kid)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	switch k := pk.(type) {
	case *rsa.PublicKey:
		if h.Alg != "RS256" || rsa.VerifyPKCS1v15(k, crypto.SHA256, digest[:], sig) != nil {
			return nil, &Hata{"ID token imzası geçersiz"}
		}
	case *ecdsa.PublicKey:
		if h.Alg != "ES256" || len(sig) != 64 ||
			!ecdsa.Verify(k, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			return nil, &Hata{"ID token imzası geçersiz"}
		}
	default:
		return nil, &Hata{"ID token imzası geçersiz"}
	}
	var cl map[string]any
	if json.Unmarshal(pb, &cl) != nil {
		return nil, &Hata{"ID token içeriği bozuk"}
	}
	if iss, _ := cl["iss"].(string); strings.TrimSuffix(iss, "/") != strings.TrimSuffix(m.Issuer, "/") {
		return nil, &Hata{"ID token başka bir sağlayıcıdan"}
	}
	var auds []string
	switch a := cl["aud"].(type) {
	case string:
		auds = []string{a}
	case []any:
		for _, x := range a {
			if s, ok := x.(string); ok {
				auds = append(auds, s)
			}
		}
	}
	if !slices.Contains(auds, c.Ayar.IstemciID) {
		return nil, &Hata{"ID token bu uygulama için verilmemiş"}
	}
	if azp, ok := cl["azp"].(string); ok && len(auds) > 1 && azp != c.Ayar.IstemciID {
		return nil, &Hata{"ID token bu uygulama için verilmemiş"}
	}
	now := c.now()
	exp, _ := cl["exp"].(float64)
	if exp == 0 || now.After(time.Unix(int64(exp), 0).Add(saatPayi)) {
		return nil, &Hata{"ID token süresi dolmuş"}
	}
	if iat, ok := cl["iat"].(float64); ok && time.Unix(int64(iat), 0).After(now.Add(saatPayi)) {
		return nil, &Hata{"ID token geleceğe tarihli (saatleri kontrol edin)"}
	}
	if n, _ := cl["nonce"].(string); n != nonce {
		return nil, &Hata{"ID token bu giriş isteğine ait değil"}
	}
	return cl, nil
}

// rol maps the claims to a panel role.
func (c *Istemci) rol(cl map[string]any) (Kimlik, error) {
	email, _ := cl["email"].(string)
	if v, ok := cl["email_verified"].(bool); ok && !v {
		email = ""
	}
	if email == "" {
		if u, _ := cl["preferred_username"].(string); strings.Contains(u, "@") {
			email = u
		}
	}
	email = strings.ToLower(strings.TrimSpace(email))
	gt := c.Ayar.GrupTalebi
	if gt == "" {
		gt = "groups"
	}
	var groups []string
	switch g := cl[gt].(type) {
	case []any:
		for _, x := range g {
			if s, ok := x.(string); ok {
				groups = append(groups, s)
			}
		}
	case string:
		groups = []string{g}
	}
	match := func(rules []string) bool {
		for _, r := range rules {
			switch {
			case strings.HasPrefix(r, "grup:"):
				if slices.Contains(groups, strings.TrimPrefix(r, "grup:")) {
					return true
				}
			case strings.HasPrefix(r, "alan:"):
				if email != "" && strings.HasSuffix(email, "@"+strings.ToLower(strings.TrimPrefix(r, "alan:"))) {
					return true
				}
			default:
				if email != "" && email == strings.ToLower(r) {
					return true
				}
			}
		}
		return false
	}
	ad := email
	if ad == "" {
		ad, _ = cl["sub"].(string)
	}
	switch {
	case match(c.Ayar.Yoneticiler):
		return Kimlik{ad, "yonetici"}, nil
	case match(c.Ayar.Izleyiciler):
		return Kimlik{ad, "izleyici"}, nil
	}
	return Kimlik{}, &Hata{ad + " için panel yetkisi tanımlı değil (sso.yoneticiler / sso.izleyiciler)"}
}

func (c *Istemci) omur() time.Duration {
	if c.Ayar.OturumSaat > 0 {
		return time.Duration(c.Ayar.OturumSaat) * time.Hour
	}
	return 8 * time.Hour
}

func (c *Istemci) oturumAc(w http.ResponseWriter, r *http.Request, k Kimlik) {
	id := rastgele()
	now := c.now()
	c.mu.Lock()
	if c.oturumlar == nil {
		c.oturumlar = map[string]oturum{}
	}
	if len(c.oturumlar) >= maxOturum {
		for s, o := range c.oturumlar {
			if now.After(o.son) {
				delete(c.oturumlar, s)
			}
		}
	}
	c.oturumlar[hashID(id)] = oturum{k, now.Add(c.omur())}
	c.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: OturumCerezi, Value: id, Path: "/panel/", HttpOnly: true,
		Secure: guvenli(r), SameSite: http.SameSiteLaxMode, MaxAge: int(c.omur().Seconds())})
}

// Oturumlar are kept by the hash of their id, so a memory dump does not
// hand out usable cookies.
func hashID(id string) string {
	s := sha256.Sum256([]byte(id))
	return string(s[:])
}

// Oturum returns the signed-in user of the request, if any.
func (c *Istemci) Oturum(r *http.Request) (Kimlik, bool) {
	ck, err := r.Cookie(OturumCerezi)
	if err != nil || ck.Value == "" {
		return Kimlik{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	o, ok := c.oturumlar[hashID(ck.Value)]
	if !ok || c.now().After(o.son) {
		return Kimlik{}, false
	}
	return o.Kimlik, true
}

// Cikis ends the request's session.
func (c *Istemci) Cikis(w http.ResponseWriter, r *http.Request) {
	if ck, err := r.Cookie(OturumCerezi); err == nil {
		c.mu.Lock()
		delete(c.oturumlar, hashID(ck.Value))
		c.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: OturumCerezi, Value: "", Path: "/panel/", MaxAge: -1, HttpOnly: true, Secure: guvenli(r)})
}

func osGetenv(k string) string { return os.Getenv(k) }
