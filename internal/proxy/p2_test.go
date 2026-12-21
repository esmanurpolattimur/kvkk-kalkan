package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/vault"
)

type p2Upstream struct {
	srv  *httptest.Server
	hits []string // gelen gövdeler
}

func newP2Upstream(t *testing.T) *p2Upstream {
	u := &p2Upstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		u.hits = append(u.hits, r.URL.Path+" "+string(b))
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/embeddings") {
			io.WriteString(w, `{"data":[{"embedding":[0.1,0.2],"index":0}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"tamam"}}]}`)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func p2Server(t *testing.T, up string, edit func(*policy.Policy), l *audit.Log) *httptest.Server {
	p := policy.Default()
	p.Hedefler = map[string]policy.Target{"bulut": {URL: up, Tur: "bulut"}, "yerel": {URL: up, Tur: "yerel"}}
	if edit != nil {
		edit(p)
	}
	s := &Server{Policy: p, Store: vault.NewStore(time.Hour), Audit: l}
	g := httptest.NewServer(s.Handler())
	t.Cleanup(g.Close)
	return g
}

func p2Post(t *testing.T, url, body string) (int, string) {
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// Denetim kaydı yazılamazsa, denetim.zorunlu açıkken istek iletilmez (KK-10).
func TestAuditRequired(t *testing.T) {
	up := newP2Upstream(t)
	l, err := audit.Open(filepath.Join(t.TempDir(), "d.jsonl"), []byte("k"))
	if err != nil {
		t.Fatal(err)
	}
	l.Close() // yazma artık hata verir
	body := `{"model":"m","messages":[{"role":"user","content":"selam"}]}`
	g := p2Server(t, up.srv.URL, func(p *policy.Policy) { p.Denetim.Zorunlu = true }, l)
	if code, out := p2Post(t, g.URL+"/v1/chat/completions", body); code != 503 || len(up.hits) != 0 {
		t.Errorf("zorunlu: %d %s, iletilen %d", code, out, len(up.hits))
	}
	g2 := p2Server(t, up.srv.URL, nil, l)
	if code, _ := p2Post(t, g2.URL+"/v1/chat/completions", body); code != 200 {
		t.Errorf("zorunlu değilken: %d", code)
	}
}

// Görsel içerik: varsayılan uyarı, "engelle" ile buluta gitmez (KK-13).
func TestBinaryContent(t *testing.T) {
	up := newP2Upstream(t)
	body := `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"bu ne?"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`
	g := p2Server(t, up.srv.URL, nil, nil)
	resp, err := http.Post(g.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("X-Kalkan-Uyari"), "TARANAMAYAN_ICERIK:image_url") {
		t.Errorf("uyarı yok: %d %q", resp.StatusCode, resp.Header.Get("X-Kalkan-Uyari"))
	}
	g2 := p2Server(t, up.srv.URL, func(p *policy.Policy) { p.IkiliIcerik = policy.Engelle }, nil)
	n := len(up.hits)
	if code, out := p2Post(t, g2.URL+"/v1/chat/completions", body); code != 403 || len(up.hits) != n || !strings.Contains(out, "taranamayan") {
		t.Errorf("engellenmedi: %d %s", code, out)
	}
}

// Embeddings girdisi maskelenir; taranmayan uçlar açıkça reddedilir (KK-14).
func TestEmbeddingsAndUnsupported(t *testing.T) {
	up := newP2Upstream(t)
	g := p2Server(t, up.srv.URL, nil, nil)
	code, out := p2Post(t, g.URL+"/v1/embeddings", `{"model":"e","input":["Müşteri TC 10000000146","merhaba"]}`)
	if code != 200 || !strings.Contains(out, "embedding") {
		t.Fatalf("embeddings: %d %s", code, out)
	}
	if len(up.hits) != 1 || strings.Contains(up.hits[0], "10000000146") || !strings.Contains(up.hits[0], "[TCKN_1]") {
		t.Errorf("maskelenmedi: %v", up.hits)
	}
	for _, path := range []string{"/v1/responses", "/v1/responses/abc", "/v1/files"} {
		code, out := p2Post(t, g.URL+path, `{"input":"TC 10000000146"}`)
		var e struct{ Error struct{ Code string } }
		json.Unmarshal([]byte(out), &e)
		if code != 501 || e.Error.Code != "desteklenmeyen_uc" {
			t.Errorf("%s: %d %s", path, code, out)
		}
	}
	if len(up.hits) != 1 {
		t.Errorf("desteklenmeyen uç iletildi: %v", up.hits)
	}
}

func TestCustomRuleMaskAndRestore(t *testing.T) {
	var seen string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = string(b)
		var req struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		json.Unmarshal(b, &req)
		w.Header().Set("Content-Type", "application/json")
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0,
			"message": map[string]any{"role": "assistant", "content": "Aldım: " + req.Messages[0].Content}}}})
		w.Write(out)
	}))
	defer up.Close()
	body := `{"model":"m","messages":[{"role":"user","content":"MUS-123456 kaydını Atlas projesine bağla"}]}`
	edit := func(p *policy.Policy) {
		p.OzelKurallar = []policy.OzelKural{
			{Ad: "MUSTERI_NO", Kategori: "kisisel", Desen: `MUS-\d{6}`},
			{Ad: "PROJE", Kategori: "sir", Sozluk: []string{"atlas"}},
		}
		p.Kategoriler["sir"] = policy.Maskele
		p.AnthropicHedef, p.AnthropicYerelHedef = "", ""
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
	}

	policy.SetCustomRulesGate(func() bool { return true })
	defer policy.SetCustomRulesGate(nil)
	g := p2Server(t, up.URL, edit, nil)
	code, resp := p2Post(t, g.URL+"/v1/chat/completions", body)
	if code != 200 || strings.Contains(seen, "MUS-123456") || strings.Contains(seen, "Atlas") ||
		!strings.Contains(seen, "[MUSTERI_NO_1]") || !strings.Contains(seen, "[PROJE_1]") {
		t.Fatalf("model gördü: %s", seen)
	}
	if !strings.Contains(resp, "Aldım: MUS-123456 kaydını Atlas projesine") {
		t.Fatalf("geri çevrilmedi: %s", resp)
	}

	// Lisans yoksa özel kurallar çalışmaz.
	policy.SetCustomRulesGate(func() bool { return false })
	g2 := p2Server(t, up.URL, edit, nil)
	p2Post(t, g2.URL+"/v1/chat/completions", body)
	if !strings.Contains(seen, "MUS-123456") {
		t.Fatalf("lisanssız özel kural çalıştı: %s", seen)
	}
}
