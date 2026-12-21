package panel

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/lisans"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
)

// RemoteSummary serves this gateway's summary to another gateway's panel
// (Ekip: "birden çok ağ geçidi, tek panel") at GET /kalkan/api/ozet. It
// answers only requests that carry one of keys in X-Kalkan-Anahtar; with
// no keys configured it refuses everyone. The summary holds counts and
// data kinds, never values.
func (s *Server) RemoteSummary(keys []string) http.Handler {
	if s.Now == nil {
		s.Now = time.Now
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(keys) == 0 {
			http.Error(w, "bu ağ geçidinin özeti paylaşılmıyor: KALKAN_ERISIM_ANAHTARI tanımlayın", http.StatusForbidden)
			return
		}
		got := r.Header.Get("X-Kalkan-Anahtar")
		ok := false
		for _, k := range keys {
			if subtle.ConstantTimeCompare([]byte(got), []byte(k)) == 1 {
				ok = true
			}
		}
		if !ok {
			http.Error(w, "erişim anahtarı gerekli", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.summary(w, r)
	})
}

// Gecit is one gateway's row in the panel.
type Gecit struct {
	Ad           string         `json:"ad"`
	URL          string         `json:"url,omitempty"`
	Durum        string         `json:"durum"` // tamam | hata | lisans
	Hata         string         `json:"hata,omitempty"`
	Surum        string         `json:"surum,omitempty"`
	Kayit        int            `json:"kayit"`
	Bulgu        int            `json:"bulgu"`
	Maskelenen   int            `json:"maskelenen"`
	Engellenen   int            `json:"engellenen"`
	BulutaAcik   int            `json:"buluta_acik"`
	Uyarilar     map[string]int `json:"uyari_sayilari,omitempty"`
	ZincirSaglam bool           `json:"zincir_saglam"`
}

// GatewayClient fetches remote summaries; tests replace it.
var GatewayClient = &http.Client{Timeout: 5 * time.Second}

func gecitOf(ad string, data []byte) Gecit {
	var o struct {
		Surum      string                `json:"surum"`
		Kayit      int                   `json:"kayit"`
		Bulgu      int                   `json:"bulgu"`
		Maskelenen int                   `json:"maskelenen"`
		Engellenen int                   `json:"engellenen"`
		BulutaAcik int                   `json:"buluta_acik"`
		Uyarilar   map[string]int        `json:"uyari_sayilari"`
		Zincir     struct{ Saglam bool } `json:"zincir"`
		Denetim    bool                  `json:"denetim"`
	}
	if err := json.Unmarshal(data, &o); err != nil {
		return Gecit{Ad: ad, Durum: "hata", Hata: "cevap okunamadı"}
	}
	g := Gecit{Ad: ad, Durum: "tamam", Surum: o.Surum, Kayit: o.Kayit, Bulgu: o.Bulgu, Maskelenen: o.Maskelenen,
		Engellenen: o.Engellenen, BulutaAcik: o.BulutaAcik, Uyarilar: o.Uyarilar, ZincirSaglam: o.Zincir.Saglam}
	if !o.Denetim {
		g.Durum, g.Hata = "hata", "denetim kaydı kapalı"
	}
	return g
}

func fetchGateway(ctx context.Context, g policy.UzakGecit, gun string) Gecit {
	out := Gecit{Ad: g.Ad, URL: g.URL, Durum: "hata"}
	key := os.Getenv(g.AnahtarEnv)
	if key == "" {
		out.Hata = g.AnahtarEnv + " ortam değişkeni boş"
		return out
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(g.URL, "/")+"/kalkan/api/ozet?gun="+gun, nil)
	if err != nil {
		out.Hata = "geçersiz adres"
		return out
	}
	req.Header.Set("X-Kalkan-Anahtar", key)
	resp, err := GatewayClient.Do(req)
	if err != nil {
		out.Hata = "ulaşılamadı"
		return out
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		out.Hata = "cevap okunamadı"
		return out
	}
	if resp.StatusCode != http.StatusOK {
		out.Hata = "HTTP " + strconv.Itoa(resp.StatusCode)
		if resp.StatusCode == http.StatusUnauthorized {
			out.Hata = "erişim anahtarı reddedildi"
		}
		return out
	}
	r := gecitOf(g.Ad, data)
	r.URL = g.URL
	return r
}

// gateways lists this gateway and the configured remote ones with their
// summaries for the selected period.
func (s *Server) gateways(w http.ResponseWriter, r *http.Request) {
	remotes := s.pol().AgGecitleri
	now := s.Now()
	if len(remotes) == 0 || !s.License.Var(lisans.CokluGecit, now) {
		writeJSON(w, map[string]any{"etkin": false})
		return
	}
	_, days := s.period(r)
	gun := strconv.Itoa(days)

	rec := httptest.NewRecorder()
	s.summary(rec, r)
	local := gecitOf("bu ağ geçidi", rec.Body.Bytes())
	if rec.Code != http.StatusOK {
		local = Gecit{Ad: "bu ağ geçidi", Durum: "hata", Hata: strings.TrimSpace(rec.Body.String())}
	}

	allowed := 0
	if s.License != nil {
		allowed = s.License.AgGecidi - 1 // biri bu ağ geçidi
	}
	out := make([]Gecit, len(remotes))
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i, g := range remotes {
		if i >= allowed {
			out[i] = Gecit{Ad: g.Ad, URL: g.URL, Durum: "lisans",
				Hata: fmt.Sprintf("lisans %d ağ geçidine izin veriyor", s.License.AgGecidi)}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = fetchGateway(ctx, g, gun)
		}()
	}
	wg.Wait()
	writeJSON(w, map[string]any{"etkin": true, "gecitler": append([]Gecit{local}, out...)})
}
