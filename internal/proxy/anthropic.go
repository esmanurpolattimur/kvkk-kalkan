package proxy

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/vault"
)

// Anthropic Messages API (/v1/messages). This is what Claude Code and the
// Anthropic SDKs speak, so pointing ANTHROPIC_BASE_URL at Kalkan puts a
// KVKK filter in front of every prompt, file and tool result they send.

// stringRefs collects every string inside v, so values in nested tool
// inputs ({"to": "ayse@..."}) are masked too.
func stringRefs(v any, refs *[]textRef) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if s, ok := val.(string); ok {
				*refs = append(*refs, textRef{s, func(n string) { x[k] = n }})
			} else {
				stringRefs(val, refs)
			}
		}
	case []any:
		for i, val := range x {
			if s, ok := val.(string); ok {
				*refs = append(*refs, textRef{s, func(n string) { x[i] = n }})
			} else {
				stringRefs(val, refs)
			}
		}
	}
}

// blockRefs collects the user-visible strings of Anthropic content blocks.
// Thinking blocks are skipped: they are signed and must not change.
func blockRefs(blocks []any, refs *[]textRef) {
	for _, b := range blocks {
		bm, ok := b.(map[string]any)
		if !ok {
			continue
		}
		switch bm["type"] {
		case "text":
			if t, ok := bm["text"].(string); ok {
				*refs = append(*refs, textRef{t, func(n string) { bm["text"] = n }})
			}
		case "tool_use":
			stringRefs(bm["input"], refs)
		case "tool_result":
			switch c := bm["content"].(type) {
			case string:
				*refs = append(*refs, textRef{c, func(n string) { bm["content"] = n }})
			case []any:
				blockRefs(c, refs)
			}
		case "document":
			if src, ok := bm["source"].(map[string]any); ok && src["type"] == "text" {
				if d, ok := src["data"].(string); ok {
					*refs = append(*refs, textRef{d, func(n string) { src["data"] = n }})
				}
			}
		}
	}
}

func collectAnthropic(body map[string]any) []textRef {
	var refs []textRef
	switch sys := body["system"].(type) {
	case string:
		refs = append(refs, textRef{sys, func(n string) { body["system"] = n }})
	case []any:
		blockRefs(sys, &refs)
	}
	msgs, _ := body["messages"].([]any)
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		switch c := mm["content"].(type) {
		case string:
			refs = append(refs, textRef{c, func(n string) { mm["content"] = n }})
		case []any:
			blockRefs(c, &refs)
		}
	}
	return refs
}

// anthropicSession keeps tokens stable across a Claude Code conversation,
// which sends metadata.user_id with every request.
func anthropicSession(body map[string]any) string {
	md, _ := body["metadata"].(map[string]any)
	id, _ := md["user_id"].(string)
	// Yeni Claude Code sürümleri user_id içine JSON koyar (hesap ve cihaz
	// kimliğiyle). Denetim kaydına yalnız konuşma kimliği yazılsın.
	var u struct {
		SessionID string `json:"session_id"`
	}
	if strings.HasPrefix(id, "{") && json.Unmarshal([]byte(id), &u) == nil && u.SessionID != "" {
		return u.SessionID
	}
	if i := strings.LastIndex(id, "_session_"); i >= 0 { // eski biçim: user_<hash>_account_<uuid>_session_<uuid>
		return id[i+len("_session_"):]
	}
	return id
}

func (s *Server) messages(w http.ResponseWriter, r *http.Request) {
	p, ok := s.prepare(w, r, collectAnthropic, s.pol().AnthropicRoute(), anthropicSession)
	if !ok {
		return
	}
	if p.dec.Target.APIType() != "anthropic" {
		writeErr(w, http.StatusBadGateway, "hedef_hatasi", "hedef "+p.dec.TargetName+" Anthropic API'si konuşmuyor")
		return
	}
	resp := s.forward(w, r, p, "/messages")
	if resp == nil {
		return
	}
	defer resp.Body.Close()
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		s.relayAnthropicStream(w, resp, p.scope)
		return
	}
	data, err := readBody(resp.Body)
	if err != nil {
		s.Log.Error("hedef yanıtı okunamadı", "hata", err)
		writeErr(w, http.StatusBadGateway, "hedef_yaniti_okunamadi", "Hedef modelin yanıtı okunamadı: "+err.Error())
		return
	}
	m, err := decode(data)
	if err != nil {
		w.WriteHeader(resp.StatusCode)
		w.Write(data)
		return
	}
	if content, ok := m["content"].([]any); ok {
		s.unmaskAnthropic(content, p.scope)
	}
	out, _ := encode(m)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	w.Write(out)
}

// unmaskAnthropic restores tokens in an answer's content blocks. Text is
// always restored; a tool_use input only when the policy allows that tool.
func (s *Server) unmaskAnthropic(content []any, v *vault.Scope) {
	for _, b := range content {
		bm, ok := b.(map[string]any)
		if !ok {
			continue
		}
		var refs []textRef
		if bm["type"] == "tool_use" {
			name, _ := bm["name"].(string)
			stringRefs(bm["input"], &refs)
			var all strings.Builder
			for _, r := range refs {
				all.WriteString(r.val)
			}
			if !s.toolRestore(name, all.String()) {
				continue
			}
		} else {
			blockRefs([]any{bm}, &refs)
		}
		for _, ref := range refs {
			ref.set(v.Unmask(ref.val))
		}
	}
}

// countTokens masks exactly like messages, so the count matches what the
// model will really receive.
func (s *Server) countTokens(w http.ResponseWriter, r *http.Request) {
	p, ok := s.prepare(w, r, collectAnthropic, s.pol().AnthropicRoute(), anthropicSession)
	if !ok {
		return
	}
	resp := s.forward(w, r, p, "/messages/count_tokens")
	if resp == nil {
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

// relayAnthropicStream rewrites text_delta and input_json_delta events.
// Before each content_block_stop it emits whatever a split token held
// back, so no character is lost.
func (s *Server) relayAnthropicStream(w http.ResponseWriter, resp *http.Response, v *vault.Scope) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	type block struct {
		u     *vault.StreamUnmasker // nil: argümanlar olduğu gibi iletilir
		delta string                // text_delta | input_json_delta
	}
	blocks := map[string]*block{}
	toolNames := map[string]string{} // içerik bloğu dizini -> araç adı

	writeEvent := func(name string, payload any) {
		b, _ := encode(payload)
		io.WriteString(w, "event: "+name+"\ndata: "+string(b)+"\n\n")
	}
	flushBlock := func(idx json.Number) {
		bl := blocks[idx.String()]
		if bl == nil || bl.u == nil {
			return
		}
		if rest := bl.u.Flush(); rest != "" {
			key := "text"
			if bl.delta == "input_json_delta" {
				key = "partial_json"
			}
			writeEvent("content_block_delta", map[string]any{"type": "content_block_delta", "index": idx,
				"delta": map[string]any{"type": bl.delta, key: rest}})
		}
	}

	br := bufio.NewReader(resp.Body)
	var event []string
	emit := func() {
		defer func() { event = event[:0] }()
		var name, data string
		for _, l := range event {
			t := strings.TrimRight(l, "\r\n")
			if v, ok := strings.CutPrefix(t, "event:"); ok {
				name = strings.TrimSpace(v)
			} else if v, ok := strings.CutPrefix(t, "data:"); ok {
				data = strings.TrimSpace(v)
			}
		}
		m, err := decode([]byte(data))
		if err != nil {
			io.WriteString(w, strings.Join(event, ""))
			return
		}
		idx, _ := m["index"].(json.Number)
		switch m["type"] {
		case "content_block_delta":
			d, _ := m["delta"].(map[string]any)
			typ, _ := d["type"].(string)
			key := map[string]string{"text_delta": "text", "input_json_delta": "partial_json"}[typ]
			if key == "" {
				break
			}
			t, _ := d[key].(string)
			bl := blocks[idx.String()]
			if bl == nil {
				bl = &block{delta: typ, u: v.NewStream()}
				if typ == "input_json_delta" {
					bl.u = nil
					if s.toolRestore(toolNames[idx.String()], t) {
						bl.u = v.NewJSONStream()
					}
				}
				blocks[idx.String()] = bl
			}
			if bl.u == nil {
				break
			}
			d[key] = bl.u.Push(t)
			if d[key] == "" {
				return // whole chunk held back; nothing to send yet
			}
			writeEvent(name, m)
			return
		case "content_block_start":
			if cb, _ := m["content_block"].(map[string]any); cb != nil {
				if name, ok := cb["name"].(string); ok {
					toolNames[idx.String()] = name
				}
			}
		case "content_block_stop":
			flushBlock(idx)
		}
		io.WriteString(w, strings.Join(event, ""))
	}
	for {
		line, err := readLine(br)
		if errors.Is(err, errTooLarge) {
			s.Log.Error("akıştaki satır boyut sınırını aştı; akış kesildi", "sinir_bayt", maxLine)
		}
		if line != "" {
			event = append(event, line)
			if strings.TrimRight(line, "\r\n") == "" {
				emit()
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
		if err != nil {
			if len(event) > 0 {
				emit()
			}
			return
		}
	}
}
