package proxy

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/vault"
)

// Erişim anahtarı tanımlıysa anahtarsız istek 401 alır; anahtar
// sağlayıcıya iletilmez (KK-04).
func TestAccessKey(t *testing.T) {
	const key = "erisim-anahtari-1234567"
	var gotAuth []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = append(gotAuth, r.Header.Get("Authorization")+"|"+r.Header.Get(AccessHeader))
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"tamam"}}]}`)
	}))
	defer up.Close()
	p := policy.Default()
	p.Hedefler = map[string]policy.Target{"bulut": {URL: up.URL, Tur: "bulut"}, "yerel": {URL: up.URL, Tur: "yerel"}}
	s := &Server{Policy: p, Store: vault.NewStore(time.Hour), AccessKeys: []string{key}}
	g := httptest.NewServer(s.Handler())
	defer g.Close()

	do := func(h map[string]string) int {
		req, _ := http.NewRequest("POST", g.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"selam"}]}`))
		for k, v := range h {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := do(nil); c != 401 {
		t.Errorf("anahtarsız: %d", c)
	}
	if c := do(map[string]string{AccessHeader: "yanlis-anahtar-123456"}); c != 401 {
		t.Errorf("yanlış anahtar: %d", c)
	}
	if c := do(map[string]string{AccessHeader: key, "Authorization": "Bearer sk-saglayici"}); c != 200 {
		t.Errorf("başlıkla: %d", c)
	}
	if c := do(map[string]string{"Authorization": "Bearer " + key}); c != 200 {
		t.Errorf("Bearer ile: %d", c)
	}
	if len(gotAuth) != 2 || gotAuth[0] != "Bearer sk-saglayici|" || gotAuth[1] != "|" {
		t.Errorf("sağlayıcıya giden başlıklar: %q", gotAuth)
	}
	resp, _ := http.Get(g.URL + "/saglik")
	if resp.StatusCode != 200 {
		t.Errorf("sağlık ucu kapandı: %d", resp.StatusCode)
	}
	resp.Body.Close()
}

// Sınırı aşan yanıt belleğe alınmaz; 502 döner (KK-08).
func TestResponseLimit(t *testing.T) {
	old, oldLine := maxResponse, maxLine
	maxResponse, maxLine = 1<<10, 1<<10
	defer func() { maxResponse, maxLine = old, oldLine }()
	big := strings.Repeat("a", 4<<10)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "messages") {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: "+big+"\n\n")
			return
		}
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"`+big+`"}}]}`)
	}))
	defer up.Close()
	g := p0Gateway(t, up.URL)
	out := p0Chat(t, g.URL, "", "", "selam")
	if strings.Contains(out, big) || !strings.Contains(out, "boyut") {
		t.Errorf("sınır uygulanmadı: %.200s", out)
	}
	if _, err := readLine(bufioReader(big + "\n")); err != errTooLarge {
		t.Errorf("satır sınırı: %v", err)
	}
}

func bufioReader(s string) *bufio.Reader { return bufio.NewReaderSize(strings.NewReader(s), 64) }
