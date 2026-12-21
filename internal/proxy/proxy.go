// Package proxy is an OpenAI-compatible HTTP gateway. Every chat request
// is scanned, decided by the policy, masked, logged and forwarded; the
// answer (plain or streamed) is unmasked on the way back.
package proxy

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/vault"
)

const maxBody = 10 << 20

// maxResponse bounds a provider's JSON answer and maxLine one line of a
// stream; past them the gateway stops instead of holding it all in memory.
var (
	maxResponse = 64 << 20
	maxLine     = 8 << 20
)

var errTooLarge = errors.New("hedef modelin yanıtı boyut sınırını aştı")

// readBody reads at most maxResponse bytes of r.
func readBody(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, int64(maxResponse)+1))
	if err == nil && len(data) > maxResponse {
		err = errTooLarge
	}
	return data, err
}

// readLine is bufio.Reader.ReadString('\n') limited to maxLine bytes.
func readLine(br *bufio.Reader) (string, error) {
	var b []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(b)+len(chunk) > maxLine {
			return "", errTooLarge
		}
		b = append(b, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return string(b), err
	}
}

// Server holds the gateway's dependencies.
type Server struct {
	Policy *policy.Policy // Live boşsa kullanılır
	Live   *policy.Live   // çalışırken değiştirilebilen politika
	Store  *vault.Store
	Audit  *audit.Log // nil disables auditing
	Client *http.Client
	Log    *slog.Logger
	// AccessKeys, if not empty, are the keys a client must send to use
	// the gateway (KALKAN_ERISIM_ANAHTARI). Empty: no check, which is
	// only safe when the gateway listens on loopback.
	AccessKeys []string
}

// pol returns the policy for one request.
func (s *Server) pol() *policy.Policy {
	if s.Live != nil {
		return s.Live.Get()
	}
	return s.Policy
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
	mux.HandleFunc("POST /v1/messages", s.messages)
	mux.HandleFunc("POST /v1/messages/count_tokens", s.countTokens)
	mux.HandleFunc("GET /v1/models", s.models)
	mux.HandleFunc("POST /v1/embeddings", s.embeddings)
	// Henüz taranmayan uçlar açıkça reddedilir; sessizce 404 dönmez.
	for _, path := range []string{"/v1/responses", "/v1/completions", "/v1/audio/", "/v1/images/", "/v1/files", "/v1/uploads", "/v1/batches", "/v1/assistants", "/v1/threads", "/v1/realtime"} {
		mux.HandleFunc(path, s.unsupported)
		if !strings.HasSuffix(path, "/") {
			mux.HandleFunc(path+"/", s.unsupported)
		}
	}
	// Claude Code açılışta HEAD /api/hello ile bağlantıyı yoklar.
	mux.HandleFunc("HEAD /api/hello", func(http.ResponseWriter, *http.Request) {})
	open := http.NewServeMux()
	open.HandleFunc("GET /saglik", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "tamam\n")
	})
	open.Handle("/", s.requireKey(mux))
	return s.logRequests(open)
}

// AccessHeader carries the gateway access key when the client's
// Authorization header holds the provider's API key.
const AccessHeader = "X-Kalkan-Anahtar"

// requireKey lets a request through only with one of s.AccessKeys, in
// AccessHeader, as "Authorization: Bearer <key>" or as X-Api-Key. A key
// sent in Authorization or X-Api-Key is removed, so it never reaches the
// provider.
func (s *Server) requireKey(h http.Handler) http.Handler {
	if len(s.AccessKeys) == 0 {
		return h
	}
	sums := make([][32]byte, len(s.AccessKeys))
	for i, k := range s.AccessKeys {
		sums[i] = sha256.Sum256([]byte(k))
	}
	ok := func(k string) bool {
		if k == "" {
			return false
		}
		got := sha256.Sum256([]byte(k))
		found := 0
		for _, s := range sums {
			found |= subtle.ConstantTimeCompare(got[:], s[:])
		}
		return found == 1
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case ok(r.Header.Get(AccessHeader)):
		case ok(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")):
			// Oturum anahtarı için başlığa taşınır; sağlayıcıya iletilmez.
			r.Header.Set(AccessHeader, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			r.Header.Del("Authorization")
		case ok(r.Header.Get("X-Api-Key")):
			r.Header.Set(AccessHeader, r.Header.Get("X-Api-Key"))
			r.Header.Del("X-Api-Key")
		default:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("WWW-Authenticate", `Bearer realm="kvkk-kalkan"`)
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"type":"authentication_error","message":"KVKK Kalkanı erişim anahtarı gerekli (`+AccessHeader+` başlığı)"}}`+"\n")
			return
		}
		h.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int) { w.code = c; w.ResponseWriter.WriteHeader(c) }
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// logRequests, bilinmeyen yolları ve hata kodlarını görünür kılar.
func (s *Server) logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w, code: 200}
		t := time.Now()
		h.ServeHTTP(sw, r)
		if sw.code >= 400 {
			s.Log.Warn("yanit", "yontem", r.Method, "yol", r.URL.Path, "durum", sw.code, "sure", time.Since(t).Round(time.Millisecond))
		}
	})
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

// prepared is a scanned, decided and masked request.
type prepared struct {
	id     string
	body   map[string]any
	scope  *vault.Scope
	dec    policy.Decision
	masked int
}

// binaryTypes are content parts Kalkan cannot scan (OpenAI and Anthropic).
var binaryTypes = map[string]bool{"image": true, "image_url": true, "input_image": true, "input_audio": true,
	"audio": true, "file": true, "input_file": true, "document": true, "video": true}

// binaryParts returns the types of the unscannable parts of a request.
// An Anthropic document with a plain-text source is scanned, so it is not
// counted.
func binaryParts(v any, out map[string]int) {
	switch x := v.(type) {
	case map[string]any:
		if t, _ := x["type"].(string); binaryTypes[t] {
			src, _ := x["source"].(map[string]any)
			if !(t == "document" && src != nil && src["type"] == "text") {
				out[t]++
			}
		}
		for _, val := range x {
			binaryParts(val, out)
		}
	case []any:
		for _, val := range x {
			binaryParts(val, out)
		}
	}
}

// checkBinary applies ikili_icerik to images, PDFs and audio, which are
// sent on unscanned: with "engelle" they never reach a cloud target.
func (s *Server) checkBinary(p *prepared) {
	act := s.pol().IkiliIcerik
	if act == policy.Izin || p.dec.Block {
		return
	}
	found := map[string]int{}
	binaryParts(p.body["messages"], found)
	binaryParts(p.body["system"], found)
	binaryParts(p.body["input"], found)
	if len(found) == 0 {
		return
	}
	kinds := make([]string, 0, len(found))
	for k := range found {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	if act == policy.Engelle && p.dec.Target.Tur != "yerel" {
		p.dec.Block = true
		p.dec.Reason = "taranamayan içerik (" + strings.Join(kinds, ", ") + ") bulut hedefine gönderilmez (ikili_icerik: engelle)"
		return
	}
	p.dec.Warnings = append(p.dec.Warnings, "TARANAMAYAN_ICERIK:"+strings.Join(kinds, "+"))
}

// prepare reads the body, scans every text that collect returns, applies
// the policy for route, masks and audits. It writes the error response
// itself and returns false when the request must not go on.
func (s *Server) prepare(w http.ResponseWriter, r *http.Request, collect func(map[string]any) []textRef,
	route policy.Route, session func(map[string]any) string) (*prepared, bool) {
	p := &prepared{id: newID()}
	w.Header().Set("X-Kalkan-Istek", p.id)

	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(raw) > maxBody {
		writeErr(w, http.StatusRequestEntityTooLarge, "istek_cok_buyuk", "İstek gövdesi okunamadı veya 10 MB sınırını aşıyor.")
		return nil, false
	}
	if p.body, err = decode(raw); err != nil {
		writeErr(w, http.StatusBadRequest, "gecersiz_json", "Geçersiz JSON: "+err.Error())
		return nil, false
	}

	refs := collect(p.body)
	per := make([][]detect.Finding, len(refs))
	var all []detect.Finding
	for i, ref := range refs {
		per[i] = s.pol().Scan(ref.val)
		all = append(all, per[i]...)
	}
	p.dec = s.pol().DecideRoute(all, route)
	s.checkBinary(p)
	sid := r.Header.Get("X-Kalkan-Oturum")
	if sid == "" && session != nil {
		sid = session(p.body)
	}

	if p.dec.Block {
		s.record(p.id, sid, p.dec, all, "engellendi") // engellenen istek zaten gitmez
		s.Log.Warn("istek engellendi", "istek", p.id, "gerekce", p.dec.Reason)
		writeErr(w, http.StatusForbidden, "kalkan_engelledi", "Kalkan bu isteği engelledi: "+p.dec.Reason)
		return nil, false
	}

	p.scope = s.Store.Get(sessionKey(sid, r)).NewScope()
	for i, ref := range refs {
		if out, n := p.scope.Mask(ref.val, per[i], p.dec.ShouldMask); n > 0 {
			ref.set(out)
			p.masked += n
		}
	}
	if err := s.record(p.id, sid, p.dec, all, "iletildi"); err != nil && s.pol().Denetim.Zorunlu {
		writeErr(w, http.StatusServiceUnavailable, "denetim_yazilamadi",
			"Denetim kaydı yazılamadığı için istek iletilmedi (denetim.zorunlu açık)")
		return nil, false
	}
	s.Log.Info("istek", "istek", p.id, "yol", r.URL.Path, "hedef", p.dec.TargetName, "bulgu", len(all), "maskelenen", p.masked)

	w.Header().Set("X-Kalkan-Hedef", p.dec.TargetName)
	w.Header().Set("X-Kalkan-Maskelenen", strconv.Itoa(p.masked))
	if len(p.dec.Warnings) > 0 {
		w.Header().Set("X-Kalkan-Uyari", strings.Join(p.dec.Warnings, ","))
	}
	if p.dec.Target.Model != "" {
		p.body["model"] = p.dec.Target.Model
	}
	return p, true
}

// sessionKey binds a client-chosen session id to the credentials that
// came with the request, so two clients with different API keys never
// share a vault even if they send the same id. An empty id stays empty:
// the request gets a fresh vault of its own.
func sessionKey(sid string, r *http.Request) string {
	if sid == "" {
		return ""
	}
	cred := r.Header.Get("Authorization") + "\x00" + r.Header.Get("X-Api-Key") + "\x00" + r.Header.Get(AccessHeader)
	if cred == "\x00\x00" {
		return sid
	}
	sum := sha256.Sum256([]byte(cred))
	return sid + "|" + hex.EncodeToString(sum[:8])
}

// forward sends the prepared body to path on the decided target. It
// relays error statuses itself and returns nil in that case.
func (s *Server) forward(w http.ResponseWriter, r *http.Request, p *prepared, path string) *http.Response {
	payload, _ := encode(p.body)
	up, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
		strings.TrimRight(p.dec.Target.URL, "/")+path, bytes.NewReader(payload))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hedef_hatasi", err.Error())
		return nil
	}
	up.Header.Set("Content-Type", "application/json")
	setAuth(up, r, p.dec.Target)
	resp, err := s.Client.Do(up)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "hedef_ulasilamadi", "Hedef modele ulaşılamadı: "+err.Error())
		return nil
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, io.LimitReader(resp.Body, int64(maxResponse)))
		return nil
	}
	return resp
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	p, ok := s.prepare(w, r, collectTexts, s.pol().OpenAIRoute(), nil)
	if !ok {
		return
	}
	if p.dec.Target.APIType() != "openai" {
		writeErr(w, http.StatusBadGateway, "hedef_hatasi", "hedef "+p.dec.TargetName+" OpenAI uyumlu değil")
		return
	}
	resp := s.forward(w, r, p, "/chat/completions")
	if resp == nil {
		return
	}
	defer resp.Body.Close()
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		s.relayStream(w, resp, p.scope)
		return
	}
	s.relayJSON(w, resp, p.scope)
}

// collectEmbeddingInput returns the input strings of an embeddings
// request ("input": "..." or ["...", ...]; token arrays are left alone).
func collectEmbeddingInput(body map[string]any) []textRef {
	switch in := body["input"].(type) {
	case string:
		return []textRef{{in, func(v string) { body["input"] = v }}}
	case []any:
		var refs []textRef
		for i, el := range in {
			if s, ok := el.(string); ok {
				refs = append(refs, textRef{s, func(v string) { in[i] = v }})
			}
		}
		return refs
	}
	return nil
}

// embeddings masks the input before it is embedded. The vectors then
// describe "[KISI_1]", not the person: search over them still works for
// meaning, but not for the masked values themselves.
func (s *Server) embeddings(w http.ResponseWriter, r *http.Request) {
	p, ok := s.prepare(w, r, collectEmbeddingInput, s.pol().OpenAIRoute(), nil)
	if !ok {
		return
	}
	if p.dec.Target.APIType() != "openai" {
		writeErr(w, http.StatusBadGateway, "hedef_hatasi", "hedef "+p.dec.TargetName+" OpenAI uyumlu değil")
		return
	}
	resp := s.forward(w, r, p, "/embeddings")
	if resp == nil {
		return
	}
	defer resp.Body.Close()
	data, err := readBody(resp.Body)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "hedef_yaniti_okunamadi", "Hedef modelin yanıtı okunamadı: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

// unsupported answers the OpenAI endpoints Kalkan does not scan yet, so a
// client gets a clear error instead of a silent 404 or an unscanned pass.
func (s *Server) unsupported(w http.ResponseWriter, r *http.Request) {
	writeErr(w, http.StatusNotImplemented, "desteklenmeyen_uc",
		"KVKK Kalkanı "+r.URL.Path+" ucunu henüz taramıyor; istek iletilmedi. Desteklenen uçlar: /v1/chat/completions, /v1/messages, /v1/embeddings, /v1/models")
}

func (s *Server) record(id, session string, d policy.Decision, fs []detect.Finding, action string) error {
	if s.Audit == nil {
		return nil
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
	return err
}

// toolRestore reports whether the arguments of a tool call to name may
// carry real values, and logs a refusal when they held tokens.
func (s *Server) toolRestore(name, args string) bool {
	if s.pol().ToolMayRestore(name) {
		return true
	}
	if vault.HasToken(args) {
		s.Log.Warn("araç argümanındaki tokenlar geri çözülmedi (arac_geri_cozme.izinli listesinde değil)", "arac", name)
	}
	return false
}

func (s *Server) relayJSON(w http.ResponseWriter, resp *http.Response, v *vault.Scope) {
	data, err := readBody(resp.Body)
	if err != nil {
		s.Log.Error("hedef yanıtı okunamadı", "hata", err)
		writeErr(w, http.StatusBadGateway, "hedef_yaniti_okunamadi", "Hedef modelin yanıtı okunamadı: "+err.Error())
		return
	}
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
		tcs, _ := msg["tool_calls"].([]any)
		for _, tc := range tcs {
			tm, _ := tc.(map[string]any)
			fn, _ := tm["function"].(map[string]any)
			name, _ := fn["name"].(string)
			if a, ok := fn["arguments"].(string); ok && s.toolRestore(name, a) {
				fn["arguments"] = v.UnmaskJSON(a)
			}
		}
	}
	out, _ := encode(m)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	w.Write(out)
}

func (s *Server) relayStream(w http.ResponseWriter, resp *http.Response, v *vault.Scope) {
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
	// Her araç çağrısı için karar, adının göründüğü ilk parçada verilir:
	// izinli değilse argümanlar olduğu gibi (tokenlı) iletilir.
	tools := map[string]*toolStream{}
	getTool := func(key, name, args string) *toolStream {
		t := tools[key]
		if t == nil {
			t = &toolStream{}
			if s.toolRestore(name, args) {
				t.u = v.NewJSONStream()
			}
			tools[key] = t
		}
		return t
	}
	br := bufio.NewReader(resp.Body)
	for {
		line, err := readLine(br)
		if errors.Is(err, errTooLarge) {
			s.Log.Error("akıştaki satır boyut sınırını aştı; akış kesildi", "sinir_bayt", maxLine)
		}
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
				} else if out, ok := rewriteChunk(payload, get, getTool, tools); ok {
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

// toolStream is one streamed tool call; u is nil when its arguments must
// not be unmasked.
type toolStream struct{ u *vault.StreamUnmasker }

func (t *toolStream) push(a string) string {
	if t.u == nil {
		return a
	}
	return t.u.Push(a)
}

func (t *toolStream) flush() string {
	if t.u == nil {
		return ""
	}
	return t.u.Flush()
}

func rewriteChunk(payload string, get func(string) *vault.StreamUnmasker,
	getTool func(key, name, args string) *toolStream, tools map[string]*toolStream) (string, bool) {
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
		finished := false
		if fr, ok := cm["finish_reason"].(string); ok && fr != "" {
			text += u.Flush()
			finished = true
		}
		// Streamed tool-call arguments are JSON fragments: unmask with escaping.
		seen := map[string]bool{}
		if delta != nil {
			tcs, _ := delta["tool_calls"].([]any)
			for _, tc := range tcs {
				tm, _ := tc.(map[string]any)
				fn, _ := tm["function"].(map[string]any)
				ti, _ := tm["index"].(json.Number)
				key := idx + "/" + ti.String()
				seen[key] = true
				name, _ := fn["name"].(string)
				a, ok := fn["arguments"].(string)
				ts := getTool(key, name, a)
				if ok {
					a = ts.push(a)
					if finished {
						a += ts.flush()
					}
					fn["arguments"] = a
				}
			}
		}
		if finished {
			var extra []any
			for key, ts := range tools {
				n, ok := strings.CutPrefix(key, idx+"/")
				if !ok || seen[key] {
					continue
				}
				if rest := ts.flush(); rest != "" {
					ti, _ := strconv.Atoi(n)
					extra = append(extra, map[string]any{"index": ti, "function": map[string]any{"arguments": rest}})
				}
			}
			if len(extra) > 0 {
				if delta == nil {
					delta = map[string]any{}
					cm["delta"] = delta
				}
				delta["tool_calls"] = extra
			}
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
	pol := s.pol()
	t := pol.Hedefler[pol.VarsayilanHedef]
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

// setAuth uses the target's own key when its environment variable is
// set, and otherwise passes the client's credentials through unchanged.
func setAuth(up, in *http.Request, t policy.Target) {
	anthropic := t.APIType() == "anthropic"
	if anthropic {
		for _, h := range []string{"Anthropic-Version", "Anthropic-Beta"} {
			if v := in.Header.Get(h); v != "" {
				up.Header.Set(h, v)
			}
		}
		if up.Header.Get("Anthropic-Version") == "" {
			up.Header.Set("Anthropic-Version", "2023-06-01")
		}
	}
	if t.AnahtarEnv != "" {
		if k := os.Getenv(t.AnahtarEnv); k != "" {
			if anthropic {
				up.Header.Set("X-Api-Key", k)
			} else {
				up.Header.Set("Authorization", "Bearer "+k)
			}
			return
		}
	}
	for _, h := range []string{"Authorization", "X-Api-Key"} {
		if v := in.Header.Get(h); v != "" {
			up.Header.Set(h, v)
		}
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
