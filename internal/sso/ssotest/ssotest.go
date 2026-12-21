// Package ssotest is a fake OpenID Connect provider for tests.
package ssotest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

// Saglayici is a fake provider on a loopback HTTP server.
type Saglayici struct {
	URL      string
	ClientID string
	Key      *rsa.PrivateKey
	Kid      string

	// Claims are added to (and override) the ID token's claims.
	Claims map[string]any
	// Bozuk, if set, edits the signed token before it is returned.
	Bozuk func(token string) string

	mu    sync.Mutex
	codes map[string]kod
}

type kod struct{ nonce, challenge string }

// Yeni starts a provider.
func Yeni(t testing.TB) *Saglayici {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &Saglayici{ClientID: "kalkan-panel", Key: k, Kid: "k1", codes: map[string]kod{}}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": s.URL, "authorization_endpoint": s.URL + "/auth", "token_endpoint": s.URL + "/token",
			"jwks_uri": s.URL + "/jwks", "token_endpoint_auth_methods_supported": []string{"client_secret_basic"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		e := big.NewInt(int64(k.E)).Bytes()
		json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{
			"kty": "RSA", "kid": s.Kid, "use": "sig", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(e),
		}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		s.mu.Lock()
		c, ok := s.codes[r.Form.Get("code")]
		delete(s.codes, r.Form.Get("code"))
		s.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		claims := map[string]any{"iss": s.URL, "aud": s.ClientID, "sub": "u-1", "nonce": c.nonce,
			"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix()}
		for k, v := range s.Claims {
			claims[k] = v
		}
		tok := s.Imzala(map[string]any{"alg": "RS256", "kid": s.Kid}, claims)
		if s.Bozuk != nil {
			tok = s.Bozuk(tok)
		}
		json.NewEncoder(w).Encode(map[string]string{"id_token": tok, "token_type": "Bearer"})
	})
	return s
}

// Imzala signs a JWT with the provider's RSA key.
func (s *Saglayici) Imzala(header, claims map[string]any) string {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	in := enc(header) + "." + enc(claims)
	d := sha256.Sum256([]byte(in))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, s.Key, crypto.SHA256, d[:])
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// Onayla plays the user signing in at the provider: given the
// authorization URL the panel redirected to, it returns the query the
// provider would send back to the redirect URI.
func (s *Saglayici) Onayla(authURL string) (url.Values, error) {
	u, err := url.Parse(authURL)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	code := base64.RawURLEncoding.EncodeToString(big.NewInt(time.Now().UnixNano()).Bytes())
	s.mu.Lock()
	s.codes[code] = kod{q.Get("nonce"), q.Get("code_challenge")}
	s.mu.Unlock()
	return url.Values{"code": {code}, "state": {q.Get("state")}}, nil
}
