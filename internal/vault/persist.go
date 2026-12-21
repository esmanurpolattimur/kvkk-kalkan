package vault

// Encrypted persistence for the session store.
//
// The token↔value mapping is the most sensitive thing Kalkan holds: it
// is the bridge back from [TCKN_1] to a real identity number. By default
// it lives only in memory. When a file is configured, the whole store is
// sealed with AES-256-GCM (random nonce per write, authenticated, atomic
// replace) so conversations survive a restart without plaintext ever
// touching the disk.
//
// Erasure is cryptographic: destroying the key makes every copy of the
// file, backups included, unreadable ("kripto-imha").

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/anahtar"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

const (
	fileMagic = "KKASA1"
	aad       = "kvkk-kalkan-kasa-v1"
)

// ErrKey means the file could not be opened with this key: wrong key,
// corrupted or tampered file.
var ErrKey = errors.New("kasa açılamadı: anahtar yanlış ya da dosya bozuk/değiştirilmiş")

type snapshot struct {
	Surum     int                    `json:"surum"`
	Oturumlar map[string]sessionSnap `json:"oturumlar"`
}

type sessionSnap struct {
	Son      time.Time           `json:"son"`
	Degerler []valueSnap         `json:"degerler"`
	Sayaclar map[detect.Kind]int `json:"sayaclar"`
}

type valueSnap struct {
	Anahtar string `json:"a"` // KIND|normalised value
	Token   string `json:"t"` // KIND_N
	Deger   string `json:"d"` // original text
}

func (v *Vault) snapshot(last time.Time) (sessionSnap, uint64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	ss := sessionSnap{Son: last, Sayaclar: map[detect.Kind]int{}}
	for k, n := range v.counters {
		ss.Sayaclar[k] = n
	}
	for key, tok := range v.byValue {
		id := strings.Trim(tok, "[]")
		ss.Degerler = append(ss.Degerler, valueSnap{Anahtar: key, Token: id, Deger: v.byToken[id]})
	}
	return ss, v.changes
}

func restore(ss sessionSnap) *Vault {
	v := New()
	for k, n := range ss.Sayaclar {
		v.counters[k] = n
	}
	for _, e := range ss.Degerler {
		v.byValue[e.Anahtar] = "[" + e.Token + "]"
		v.byToken[e.Token] = e.Deger
	}
	return v
}

// LoadKey returns a 32-byte key from the environment variable env (64 hex
// characters), from the passphrase in KALKAN_PAROLA, or from
// "<path>.anahtar", creating a random one there.
func LoadKey(path, env string) ([]byte, error) {
	if env != "" {
		if k := strings.TrimSpace(os.Getenv(env)); k != "" {
			return parseKey(k)
		}
	}
	if pass := anahtar.Passphrase(); pass != "" {
		return anahtar.Derive(path, "kasa", pass)
	}
	kf := path + ".anahtar"
	if b, err := os.ReadFile(kf); err == nil {
		return parseKey(strings.TrimSpace(string(b)))
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(kf, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func parseKey(s string) ([]byte, error) {
	if b, err := hex.DecodeString(s); err == nil && len(b) == 32 {
		return b, nil
	}
	if len(s) < 32 {
		return nil, errors.New("kasa anahtarı 64 hex karakter (32 bayt) olmalı")
	}
	// Uzun bir parola verildiyse 32 bayta indir.
	sum := sha256.Sum256([]byte(s))
	return sum[:], nil
}

func seal(key, plain []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte(fileMagic), nonce...)
	return gcm.Seal(out, nonce, plain, []byte(aad)), nil
}

func open(key, data []byte) ([]byte, error) {
	if !bytes.HasPrefix(data, []byte(fileMagic)) {
		return nil, ErrKey
	}
	data = data[len(fileMagic):]
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(data) < gcm.NonceSize() {
		return nil, ErrKey
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], []byte(aad))
	if err != nil {
		return nil, ErrKey
	}
	return plain, nil
}

func (s *Store) totalChanges() uint64 {
	var n uint64
	for _, e := range s.m {
		e.v.mu.Lock()
		n += e.v.changes
		e.v.mu.Unlock()
	}
	return n + uint64(len(s.m))
}

// Save writes the store, encrypted, atomically replacing path. Expired
// sessions are dropped first, so they are also gone from disk.
func (s *Store) Save(path string, key []byte) error {
	s.mu.Lock()
	s.pruneLocked(time.Now())
	snap := snapshot{Surum: 1, Oturumlar: map[string]sessionSnap{}}
	for id, e := range s.m {
		ss, _ := e.v.snapshot(e.last)
		snap.Oturumlar[id] = ss
	}
	s.saved = s.totalChanges()
	s.mu.Unlock()

	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zw).Encode(snap); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	sealed, err := seal(key, buf.Bytes())
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".kasa-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(sealed); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	os.Chmod(tmp.Name(), 0o600)
	return os.Rename(tmp.Name(), path)
}

// Load replaces the store's sessions with those in path, dropping expired
// ones. A missing file is not an error.
func (s *Store) Load(path string, key []byte) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	plain, err := open(key, data)
	if err != nil {
		return err
	}
	zr, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return fmt.Errorf("kasa çözülemedi: %w", err)
	}
	var snap snapshot
	if err := json.NewDecoder(io.LimitReader(zr, 1<<30)).Decode(&snap); err != nil {
		return fmt.Errorf("kasa okunamadı: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m = map[string]*entry{}
	for id, ss := range snap.Oturumlar {
		s.m[id] = &entry{v: restore(ss), last: ss.Son}
	}
	s.pruneLocked(time.Now())
	s.saved = s.totalChanges()
	return nil
}

// Persist saves every interval when something changed, and once more when
// ctx ends. Errors go to onErr.
func (s *Store) Persist(ctx context.Context, path string, key []byte, every time.Duration, onErr func(error)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			if err := s.Save(path, key); err != nil && onErr != nil {
				onErr(err)
			}
			return
		case <-t.C:
			s.mu.Lock()
			dirty := s.totalChanges() != s.saved
			s.mu.Unlock()
			if dirty {
				if err := s.Save(path, key); err != nil && onErr != nil {
					onErr(err)
				}
			}
		}
	}
}

// Stats returns the number of sessions and stored values.
func (s *Store) Stats() (sessions, values int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.m {
		values += e.v.Len()
	}
	return len(s.m), values
}

// Delete forgets one session. The gateway keys sessions as
// "<oturum>|<kimlik özeti>", so id also removes every such key.
func (s *Store) Delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ok := false
	for k := range s.m {
		if k == id || strings.HasPrefix(k, id+"|") {
			delete(s.m, k)
			ok = true
		}
	}
	return ok
}

// Sessions lists session ids with their last use.
func (s *Store) Sessions() map[string]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]time.Time{}
	for id, e := range s.m {
		out[id] = e.last
	}
	return out
}
