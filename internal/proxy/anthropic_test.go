package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/vault"
)

// fakeClaude echoes the last user text block back; in stream mode it
// splits the echo into 3-rune text deltas and also streams a tool call
// whose JSON arguments contain the TCKN token split in two.
type fakeClaude struct {
	srv      *httptest.Server
	received []string
	apiKey   string
}

func newFakeClaude(t *testing.T) *fakeClaude {
	f := &fakeClaude{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.apiKey = r.Header.Get("X-Api-Key")
		raw, _ := io.ReadAll(r.Body)
		f.received = append(f.received, string(raw))
		var body struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Content []map[string]any `json:"content"`
			} `json:"messages"`
		}
		json.Unmarshal(raw, &body)
		last := ""
		for _, b := range body.Messages[len(body.Messages)-1].Content {
			if t, ok := b["text"].(string); ok {
				last = t
			}
		}
		if !body.Stream {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"type": "message", "content": []any{
				map[string]any{"type": "text", "text": "Aldım: " + last},
				map[string]any{"type": "tool_use", "id": "t1", "name": "ara", "input": map[string]any{"tc": "[TCKN_1]"}},
			}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		ev := func(name string, v any) {
			b, _ := json.Marshal(v)
			io.WriteString(w, "event: "+name+"\ndata: "+string(b)+"\n\n")
		}
		ev("message_start", map[string]any{"type": "message_start"})
		ev("content_block_start", map[string]any{"type": "content_block_start", "index": 0})
		rs := []rune(last)
		for i := 0; i < len(rs); i += 3 {
			ev("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0,
				"delta": map[string]any{"type": "text_delta", "text": string(rs[i:min(i+3, len(rs))])}})
		}
		ev("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		ev("content_block_start", map[string]any{"type": "content_block_start", "index": 1,
			"content_block": map[string]any{"type": "tool_use", "id": "t1", "name": "ara", "input": map[string]any{}}})
		for _, part := range []string{`{"tc": "[TC`, `KN_1]"}`} {
			ev("content_block_delta", map[string]any{"type": "content_block_delta", "index": 1,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": part}})
		}
		ev("content_block_stop", map[string]any{"type": "content_block_stop", "index": 1})
		ev("message_stop", map[string]any{"type": "message_stop"})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// setupClaude starts the gateway; izinli lists the tools that may get
// real values (nil: the tests' "ara" tool).
func setupClaude(t *testing.T, f *fakeClaude, izinli ...string) *httptest.Server {
	p := policy.Default()
	if izinli == nil {
		izinli = []string{"ara"}
	}
	p.AracGeriCozme.Izinli = izinli
	p.Hedefler["anthropic"] = policy.Target{URL: f.srv.URL, Tur: "bulut", API: "anthropic"}
	s := &Server{Policy: p, Store: vault.NewStore(time.Hour)}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv
}

func postClaude(t *testing.T, url string, stream bool, msgs []any) (*http.Response, string) {
	body, _ := json.Marshal(map[string]any{"model": "claude-x", "stream": stream, "max_tokens": 100,
		"system":   []any{map[string]any{"type": "text", "text": "Sen bir asistansın."}},
		"metadata": map[string]any{"user_id": "oturum-claude"},
		"messages": msgs})
	req, _ := http.NewRequest("POST", url+"/v1/messages", strings.NewReader(string(body)))
	req.Header.Set("X-Api-Key", "istemci-anahtari")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

func userText(s string) map[string]any {
	return map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": s}}}
}

func TestAnthropicMessages(t *testing.T) {
	f := newFakeClaude(t)
	srv := setupClaude(t, f)
	msgs := []any{
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "t0", "name": "oku", "input": map[string]any{"yol": "musteri.txt", "kisi": "Ayşe Demir"}}}},
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "t0", "content": "IBAN TR330006100519786457841326 sahibi Sayın Ayşe Demir"},
			map[string]any{"type": "text", "text": "TC 10000000146 için özet çıkar"}}},
	}
	resp, body := postClaude(t, srv.URL, false, msgs)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	sent := f.received[0]
	for _, leak := range []string{"10000000146", "Ayşe", "TR330006100519786457841326"} {
		if strings.Contains(sent, leak) {
			t.Errorf("modele sızdı: %s", leak)
		}
	}
	if f.apiKey != "istemci-anahtari" {
		t.Errorf("x-api-key iletilmedi: %q", f.apiKey)
	}
	if !strings.Contains(body, "Aldım: TC 10000000146") || !strings.Contains(body, `"tc":"10000000146"`) {
		t.Errorf("cevap geri çevrilmedi: %s", body)
	}
}

func TestAnthropicStream(t *testing.T) {
	f := newFakeClaude(t)
	srv := setupClaude(t, f)
	_, body := postClaude(t, srv.URL, true, []any{userText("Sayın Ayşe Demir, TC 10000000146.")})
	var text, js strings.Builder
	for _, line := range strings.Split(body, "\n") {
		p, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var ev struct {
			Type  string `json:"type"`
			Delta struct {
				Type, Text  string
				PartialJSON string `json:"partial_json"`
			} `json:"delta"`
		}
		json.Unmarshal([]byte(p), &ev)
		text.WriteString(ev.Delta.Text)
		js.WriteString(ev.Delta.PartialJSON)
	}
	if text.String() != "Sayın Ayşe Demir, TC 10000000146." {
		t.Errorf("metin: %q", text.String())
	}
	if js.String() != `{"tc": "10000000146"}` {
		t.Errorf("araç argümanı: %q", js.String())
	}
}

func TestAnthropicSpecialCategoryBlockedWithoutLocal(t *testing.T) {
	f := newFakeClaude(t)
	srv := setupClaude(t, f)
	resp, body := postClaude(t, srv.URL, false, []any{userText("Hastaya kanser teşhisi kondu.")})
	if resp.StatusCode != 403 || !strings.Contains(body, "yerel hedef") || len(f.received) != 0 {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
}

func TestAnthropicSessionHidesAccount(t *testing.T) {
	for in, want := range map[string]string{
		`{"device_id":"d1","account_uuid":"acc","session_id":"s-1"}`: "s-1",
		"user_abc_account_acc_session_s-2":                           "s-2",
		"duz-oturum":                                                 "duz-oturum",
	} {
		body := map[string]any{"metadata": map[string]any{"user_id": in}}
		if got := anthropicSession(body); got != want {
			t.Errorf("%s: got %q want %q", in, got, want)
		}
	}
}
