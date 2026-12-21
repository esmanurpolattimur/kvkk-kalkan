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

// fakeModel echoes the last user message back, so the test can see both
// what the model received and what the client gets.
type fakeModel struct {
	srv      *httptest.Server
	received []string
}

func newFake(t *testing.T, stream bool) *fakeModel {
	f := &fakeModel{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		last := body.Messages[len(body.Messages)-1].Content
		f.received = append(f.received, last)
		if !stream {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
				"index": 0, "message": map[string]any{"role": "assistant", "content": "Aldım: " + last}}}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		// Tokenı bilerek parçalara bölerek gönder.
		parts := []string{}
		rs := []rune(last)
		for i := 0; i < len(rs); i += 3 {
			parts = append(parts, string(rs[i:min(i+3, len(rs))]))
		}
		for _, p := range parts {
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": p}}}})
			io.WriteString(w, "data: "+string(b)+"\n\n")
		}
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func setup(t *testing.T, cloud, local *fakeModel) (*httptest.Server, string) {
	p := policy.Default()
	p.Hedefler = map[string]policy.Target{
		"bulut": {URL: cloud.srv.URL, Tur: "bulut"},
		"yerel": {URL: local.srv.URL, Tur: "yerel", Model: "yerel-model"},
	}
	path := filepath.Join(t.TempDir(), "d.jsonl")
	l, err := audit.Open(path, []byte("k"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := &Server{Policy: p, Store: vault.NewStore(time.Hour), Audit: l}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv, path
}

func post(t *testing.T, url, content string, stream bool) (*http.Response, string) {
	body, _ := json.Marshal(map[string]any{"model": "gpt-x", "stream": stream,
		"messages": []any{map[string]any{"role": "user", "content": content}}})
	resp, err := http.Post(url+"/v1/chat/completions", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

const msg = "Sayın Ayşe Demir, TC 10000000146 ile başvurdu."

func TestMaskAndUnmask(t *testing.T) {
	cloud, local := newFake(t, false), newFake(t, false)
	srv, logPath := setup(t, cloud, local)
	resp, body := post(t, srv.URL, msg, false)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	got := cloud.received[0]
	if strings.Contains(got, "10000000146") || strings.Contains(got, "Ayşe") || !strings.Contains(got, "[TCKN_1]") {
		t.Fatalf("model ham veri gördü: %s", got)
	}
	if !strings.Contains(body, "Aldım: Sayın Ayşe Demir, TC 10000000146") {
		t.Errorf("cevap geri çevrilmedi: %s", body)
	}
	if resp.Header.Get("X-Kalkan-Maskelenen") != "2" {
		t.Errorf("başlık: %v", resp.Header)
	}
	if n, err := audit.Verify(logPath, []byte("k")); err != nil || n != 1 {
		t.Errorf("denetim: %d %v", n, err)
	}
}

func TestStream(t *testing.T) {
	cloud, local := newFake(t, true), newFake(t, true)
	srv, _ := setup(t, cloud, local)
	_, body := post(t, srv.URL, msg, true)
	var text strings.Builder
	for _, line := range strings.Split(body, "\n") {
		p, ok := strings.CutPrefix(line, "data: ")
		if !ok || p == "[DONE]" {
			continue
		}
		var ev struct {
			Choices []struct {
				Delta struct{ Content string } `json:"delta"`
			} `json:"choices"`
		}
		json.Unmarshal([]byte(p), &ev)
		for _, c := range ev.Choices {
			text.WriteString(c.Delta.Content)
		}
	}
	if text.String() != msg {
		t.Errorf("stream geri çevrilmedi:\n got %q\nwant %q", text.String(), msg)
	}
}

func TestBlockSecret(t *testing.T) {
	cloud, local := newFake(t, false), newFake(t, false)
	srv, _ := setup(t, cloud, local)
	resp, body := post(t, srv.URL, "şu anahtarla dene: sk-ant-"+strings.Repeat("q7", 15), false)
	if resp.StatusCode != 403 || !strings.Contains(body, "kalkan_engelledi") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if len(cloud.received)+len(local.received) != 0 {
		t.Error("engellenen istek modele ulaştı")
	}
}

func TestSpecialCategoryGoesLocal(t *testing.T) {
	cloud, local := newFake(t, false), newFake(t, false)
	srv, _ := setup(t, cloud, local)
	resp, _ := post(t, srv.URL, "TC 10000000146, kanser teşhisi kondu. Rapor yaz.", false)
	if resp.StatusCode != 200 || resp.Header.Get("X-Kalkan-Hedef") != "yerel" {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	if len(cloud.received) != 0 || len(local.received) != 1 {
		t.Fatal("özel nitelikli veri buluta gitti")
	}
}
