// Package proxy is an OpenAI-compatible HTTP gateway. Every chat request
// is scanned, decided by the policy, masked, logged and forwarded; the
// answer (plain or streamed) is unmasked on the way back.
package proxy

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/vault"
)

const maxBody = 10 << 20

// Server holds the gateway's dependencies.
type Server struct {
	Policy *policy.Policy
	Store  *vault.Store
	Audit  *audit.Log // nil disables auditing
	Client *http.Client
	Log    *slog.Logger
}

// Handler returns the HTTP routes.
func (s *Server) Handler() http.Handler {
	if s.Client == nil {
		s.Client = http.DefaultClient
	}
	if s.Log == nil {
		s.Log = slog.Default()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", s.chat)
	mux.HandleFunc("GET /v1/models", s.models)
	mux.HandleFunc("GET /saglik", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "tamam\n")
	})
	return mux
}

type textRef struct {
	val string
	set func(string)
}

// collectTexts finds every user-controlled string in a chat request:
// message contents, multi-part text parts and tool-call arguments.
func collectTexts(body map[string]any) []textRef {
	var refs []textRef
	msgs, _ := body["messages"].([]any)
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		switch c := mm["content"].(type) {
		case string:
			refs = append(refs, textRef{c, func(v string) { mm["content"] = v }})
		case []any:
			for _, p := range c {
				pm, ok := p.(map[string]any)
				if !ok {
					continue
				}
				if t, ok := pm["text"].(string); ok {
					refs = append(refs, textRef{t, func(v string) { pm["text"] = v }})
				}
			}
		}
		refs = append(refs, toolArgs(mm)...)
	}
	return refs
}

func toolArgs(m map[string]any) []textRef {
	var refs []textRef
	tcs, _ := m["tool_calls"].([]any)
	for _, tc := range tcs {
		tm, _ := tc.(map[string]any)
		fn, _ := tm["function"].(map[string]any)
		if fn == nil {
			continue
		}
		if a, ok := fn["arguments"].(string); ok {
			refs = append(refs, textRef{a, func(v string) { fn["arguments"] = v }})
		}
	}
	return refs
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	reqID := newID()
	w.Header().Set("X-Kalkan-Istek", reqID)

	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(raw) > maxBody {
		writeErr(w, http.StatusRequestEntityTooLarge, "istek_cok_buyuk", "İstek gövdesi okunamadı veya 10 MB sınırını aşıyor.")
		return
	}
	body, err := decode(raw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "gecersiz_json", "Geçersiz JSON: "+err.Error())
		return
	}

	refs := collectTexts(body)
	per := make([][]detect.Finding, len(refs))
	var all []detect.Finding
	for i, ref := range refs {
		per[i] = detect.Scan(ref.val)
		all = append(all, per[i]...)
	}
	dec := s.Policy.Decide(all)
	session := r.Header.Get("X-Kalkan-Oturum")

	if dec.Block {
		s.record(reqID, session, dec, all, "engellendi")
		s.Log.Warn("istek engellendi", "istek", reqID, "gerekce", dec.Reason)
		writeErr(w, http.StatusForbidden, "kalkan_engelledi", "Kalkan bu isteği engelledi: "+dec.Reason)
		return
	}

	v := s.Store.Get(session)
	masked := 0
	for i, ref := range refs {
		if out, n := v.Mask(ref.val, per[i], dec.ShouldMask); n > 0 {
			ref.set(out)
			masked += n
		}
	}
	s.record(reqID, session, dec, all, "iletildi")

	w.Header().Set("X-Kalkan-Hedef", dec.TargetName)
	w.Header().Set("X-Kalkan-Maskelenen", strconv.Itoa(masked))
	if len(dec.Warnings) > 0 {
		w.Header().Set("X-Kalkan-Uyari", strings.Join(dec.Warnings, ","))
	}
	if dec.Target.Model != "" {
		body["model"] = dec.Target.Model
	}
	payload, _ := encode(body)

	up, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
		strings.TrimRight(dec.Target.URL, "/")+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hedef_hatasi", err.Error())
		return
	}
	up.Header.Set("Content-Type", "application/json")
	setAuth(up, r, dec.Target)

	resp, err := s.Client.Do(up)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "hedef_ulasilamadi", "Hedef modele ulaşılamadı: "+err.Error())
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode/100 != 2 {
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
		return
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		s.relayStream(w, resp, v)
		return
	}
	s.relayJSON(w, resp, v)
}

func (s *Server) record(id, session string, d policy.Decision, fs []detect.Finding, action string) {
	if s.Audit == nil {
		return
	}
	mask := d.ShouldMask
	if d.Block {
		mask = nil
	}
	err := s.Audit.Append(audit.Record{
		IstekID: id, Oturum: session, Hedef: d.TargetName, Eylem: action,
		Gerekce: d.Reason, Uyarilar: d.Warnings, Bulgular: s.Audit.Findings(fs, mask),
	})
	if err != nil {
		s.Log.Error("denetim kaydı yazılamadı", "hata", err)
	}
}

func (s *Server) relayJSON(w http.ResponseWriter, resp *http.Response, v *vault.Vault) {
	data, _ := io.ReadAll(resp.Body)
	m, err := decode(data)
	if err != nil {
		w.WriteHeader(resp.StatusCode)
		w.Write([]byte(v.Unmask(string(data))))
		return
	}
	choices, _ := m["choices"].([]any)
	for _, c := range choices {
		cm, _ := c.(map[string]any)
		msg, _ := cm["message"].(map[string]any)
		if msg == nil {
			continue
		}
		if t, ok := msg["content"].(string); ok {
			msg["content"] = v.Unmask(t)
		}
		for _, ref := range toolArgs(msg) {
			ref.set(v.Unmask(ref.val))
		}
	}
	out, _ := encode(m)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	w.Write(out)
}

func (s *Server) relayStream(w http.ResponseWriter, resp *http.Response, v *vault.Vault) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	streams := map[string]*vault.StreamUnmasker{}
	get := func(idx string) *vault.StreamUnmasker {
		if streams[idx] == nil {
			streams[idx] = v.NewStream()
		}
		return streams[idx]
	}
	br := bufio.NewReader(resp.Body)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			trimmed := strings.TrimRight(line, "\r\n")
			if payload, ok := strings.CutPrefix(trimmed, "data:"); ok {
				payload = strings.TrimSpace(payload)
				if payload == "[DONE]" {
					for idx, u := range streams {
						if rest := u.Flush(); rest != "" {
							n, _ := strconv.Atoi(idx)
							ev, _ := encode(map[string]any{"choices": []any{map[string]any{
								"index": n, "delta": map[string]any{"content": rest}}}})
							io.WriteString(w, "data: "+string(ev)+"\n\n")
						}
					}
					io.WriteString(w, line)
				} else if out, ok := rewriteChunk(payload, get); ok {
					io.WriteString(w, "data: "+out+"\n")
				} else {
					io.WriteString(w, line)
				}
			} else {
				io.WriteString(w, line)
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func rewriteChunk(payload string, get func(string) *vault.StreamUnmasker) (string, bool) {
	m, err := decode([]byte(payload))
	if err != nil {
		return "", false
	}
	choices, _ := m["choices"].([]any)
	for _, c := range choices {
		cm, _ := c.(map[string]any)
		if cm == nil {
			continue
		}
		idx := "0"
		if n, ok := cm["index"].(json.Number); ok {
			idx = n.String()
		}
		u := get(idx)
		delta, _ := cm["delta"].(map[string]any)
		text := ""
		if delta != nil {
			if t, ok := delta["content"].(string); ok {
				text = u.Push(t)
			}
		}
		if fr, ok := cm["finish_reason"].(string); ok && fr != "" {
			text += u.Flush()
		}
		if delta != nil {
			if _, had := delta["content"]; had || text != "" {
				delta["content"] = text
			}
		}
	}
	out, err := encode(m)
	if err != nil {
		return "", false
	}
	return string(out), true
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	t := s.Policy.Hedefler[s.Policy.VarsayilanHedef]
	up, err := http.NewRequestWithContext(r.Context(), http.MethodGet, strings.TrimRight(t.URL, "/")+"/models", nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hedef_hatasi", err.Error())
		return
	}
	setAuth(up, r, t)
	resp, err := s.Client.Do(up)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "hedef_ulasilamadi", err.Error())
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

func setAuth(up, in *http.Request, t policy.Target) {
	if t.AnahtarEnv != "" {
		if k := os.Getenv(t.AnahtarEnv); k != "" {
			up.Header.Set("Authorization", "Bearer "+k)
			return
		}
	}
	if a := in.Header.Get("Authorization"); a != "" {
		up.Header.Set("Authorization", a)
	}
}

func decode(b []byte) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var m map[string]any
	return m, d.Decode(&m)
}

func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	b, _ := encode(map[string]any{"error": map[string]any{"message": msg, "type": "kalkan", "code": code}})
	w.Write(b)
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
