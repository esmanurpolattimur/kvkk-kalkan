// Package vault implements reversible pseudonymisation: sensitive values
// are swapped for stable tokens such as [TCKN_1] before a request leaves,
// and swapped back in the model's answer. The model never sees the data;
// the user still gets a complete answer.
package vault

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

// Vault holds the value↔token mapping of one session. It is safe for
// concurrent use.
type Vault struct {
	mu       sync.Mutex
	byValue  map[string]string // normalised value -> token
	byToken  map[string]string // token key (KIND_N) -> original value
	counters map[detect.Kind]int
	changes  uint64 // bumped on every new value, so the store knows when to save
}

// New returns an empty vault.
func New() *Vault {
	return &Vault{
		byValue:  map[string]string{},
		byToken:  map[string]string{},
		counters: map[detect.Kind]int{},
	}
}

// Token returns the token for value, creating one if needed. The same
// value (after normalisation) always gets the same token in a vault.
func (v *Vault) Token(kind detect.Kind, value string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	key := string(kind) + "|" + detect.Normalize(value)
	if t, ok := v.byValue[key]; ok {
		return t
	}
	v.counters[kind]++
	v.changes++
	id := string(kind) + "_" + strconv.Itoa(v.counters[kind])
	v.byValue[key] = "[" + id + "]"
	v.byToken[id] = value
	return "[" + id + "]"
}

// Mask replaces every finding accepted by should with its token and
// returns the new text and the number of replacements.
func (v *Vault) Mask(text string, fs []detect.Finding, should func(detect.Finding) bool) (string, int) {
	sel := make([]detect.Finding, 0, len(fs))
	for _, f := range fs {
		if f.Kind.Maskable() && (should == nil || should(f)) {
			sel = append(sel, f)
		}
	}
	if len(sel) == 0 {
		return text, 0
	}
	sort.Slice(sel, func(i, j int) bool { return sel[i].Start < sel[j].Start })
	var b strings.Builder
	last := 0
	for _, f := range sel {
		if f.Start < last {
			continue
		}
		b.WriteString(text[last:f.Start])
		b.WriteString(v.Token(f.Kind, f.Value))
		last = f.End
	}
	b.WriteString(text[last:])
	return b.String(), len(sel)
}

var tokenRe = regexp.MustCompile(`(?i)\[\s*(TCKN|VKN|IBAN|KART|TELEFON|EPOSTA|KISI|ADRES|SIR)_(\d+)\s*\]`)

// Unmask restores original values for every known token in text.
// Unknown tokens are left untouched.
func (v *Vault) Unmask(text string) string { return v.unmask(text, nil) }

// UnmaskJSON is Unmask for text that sits inside a JSON string literal,
// such as a streamed tool-call argument: values are JSON-escaped.
func (v *Vault) UnmaskJSON(text string) string { return v.unmask(text, jsonEscape) }

func jsonEscape(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}

func (v *Vault) unmask(text string, esc func(string) string) string {
	if !strings.Contains(text, "[") {
		return text
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return tokenRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := tokenRe.FindStringSubmatch(m)
		if orig, ok := v.byToken[strings.ToUpper(sub[1])+"_"+sub[2]]; ok {
			if esc != nil {
				return esc(orig)
			}
			return orig
		}
		return m
	})
}

// Len returns the number of distinct values in the vault.
func (v *Vault) Len() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.byToken)
}

// maxTokenLen bounds how much text a StreamUnmasker may hold back.
const maxTokenLen = 24

// StreamUnmasker unmasks a streamed answer whose tokens may be split
// across chunks ("[TC" + "KN_1]"). It holds back only a possible token
// prefix, so latency stays at a few characters.
type StreamUnmasker struct {
	v       *Vault
	pending string
	json    bool
}

// NewStream returns a StreamUnmasker bound to v.
func (v *Vault) NewStream() *StreamUnmasker { return &StreamUnmasker{v: v} }

// NewJSONStream unmasks a streamed JSON fragment (tool-call arguments).
func (v *Vault) NewJSONStream() *StreamUnmasker { return &StreamUnmasker{v: v, json: true} }

func (s *StreamUnmasker) out(t string) string {
	if s.json {
		return s.v.UnmaskJSON(t)
	}
	return s.v.Unmask(t)
}

// Push consumes a chunk and returns the text that is safe to emit.
func (s *StreamUnmasker) Push(chunk string) string {
	data := s.pending + chunk
	s.pending = ""
	if i := strings.LastIndex(data, "["); i >= 0 && !strings.Contains(data[i:], "]") && len(data)-i <= maxTokenLen {
		s.pending = data[i:]
		data = data[:i]
	}
	return s.out(data)
}

// Flush returns any held-back text.
func (s *StreamUnmasker) Flush() string {
	out := s.out(s.pending)
	s.pending = ""
	return out
}

// Store keeps one vault per session id, so a multi-turn conversation
// keeps consistent tokens. Idle sessions expire after ttl.
type Store struct {
	mu    sync.Mutex
	ttl   time.Duration
	m     map[string]*entry
	saved uint64 // change counter at the last save
}

type entry struct {
	v    *Vault
	last time.Time
}

// NewStore returns a session store.
func NewStore(ttl time.Duration) *Store {
	return &Store{ttl: ttl, m: map[string]*entry{}}
}

// Get returns the vault for id; an empty id yields a fresh, unshared vault.
func (s *Store) Get(id string) *Vault {
	if id == "" {
		return New()
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	e, ok := s.m[id]
	if !ok {
		e = &entry{v: New()}
		s.m[id] = e
	}
	e.last = now
	return e.v
}

func (s *Store) pruneLocked(now time.Time) {
	for k, e := range s.m {
		if now.Sub(e.last) > s.ttl {
			delete(s.m, k)
		}
	}
}
