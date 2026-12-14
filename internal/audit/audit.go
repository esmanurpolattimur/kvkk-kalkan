// Package audit writes a tamper-evident, append-only JSONL log. Each
// record carries the hash of the previous one, so editing or deleting a
// line breaks the chain. Raw personal data is never written: values are
// stored as keyed HMAC fingerprints, which still lets an auditor answer
// "was this T.C. Kimlik No ever sent, and where?".
package audit

import (
	"bufio"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/anahtar"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

// Finding is the logged form of a detection.
type Finding struct {
	Tur        string `json:"tur"`
	Kategori   string `json:"kategori"`
	Ayrinti    string `json:"ayrinti,omitempty"`
	ParmakIzi  string `json:"parmak_izi,omitempty"`
	Maskelendi bool   `json:"maskelendi"`
}

// Record is one line of the log.
type Record struct {
	Zaman      time.Time `json:"zaman"`
	IstekID    string    `json:"istek_id"`
	Oturum     string    `json:"oturum,omitempty"`
	Hedef      string    `json:"hedef,omitempty"`
	Eylem      string    `json:"eylem"`
	Gerekce    string    `json:"gerekce,omitempty"`
	Uyarilar   []string  `json:"uyarilar,omitempty"`
	Bulgular   []Finding `json:"bulgular"`
	OncekiHash string    `json:"onceki_hash"`
	Hash       string    `json:"hash"`
}

const genesis = "0000000000000000000000000000000000000000000000000000000000000000"

// Log is an open audit log.
type Log struct {
	mu   sync.Mutex
	f    *os.File
	key  []byte
	last string
}

// LoadKey returns the HMAC key from the environment variable env, from
// the passphrase in KALKAN_PAROLA (no key file is written then), or from
// "<path>.anahtar", creating a random one there if none of them exists.
func LoadKey(path, env string) ([]byte, error) {
	if env != "" {
		if k := os.Getenv(env); k != "" {
			return []byte(k), nil
		}
	}
	if pass := anahtar.Passphrase(); pass != "" {
		return anahtar.Derive(path, "denetim", pass)
	}
	kf := path + ".anahtar"
	if b, err := os.ReadFile(kf); err == nil {
		return []byte(strings.TrimSpace(string(b))), nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	k := hex.EncodeToString(buf)
	if err := os.WriteFile(kf, []byte(k+"\n"), 0o600); err != nil {
		return nil, err
	}
	return []byte(k), nil
}

// Open opens (or creates) the log at path and resumes its hash chain.
func Open(path string, key []byte) (*Log, error) {
	last := genesis
	if _, err := os.Stat(path); err == nil {
		recs, err := readAll(path)
		if err != nil {
			return nil, err
		}
		if n := len(recs); n > 0 {
			last = recs[n-1].Hash
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &Log{f: f, key: key, last: last}, nil
}

// Close closes the file.
func (l *Log) Close() error { return l.f.Close() }

// Fingerprint returns the keyed fingerprint of a sensitive value.
func Fingerprint(key []byte, value string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(detect.Normalize(value)))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

// Findings converts detections to their logged form.
func (l *Log) Findings(fs []detect.Finding, masked func(detect.Finding) bool) []Finding {
	out := make([]Finding, 0, len(fs))
	for _, f := range fs {
		af := Finding{Tur: string(f.Kind), Kategori: string(f.Category), Ayrinti: f.Detail}
		if f.Kind.Maskable() {
			af.ParmakIzi = Fingerprint(l.key, f.Value)
			af.Maskelendi = masked != nil && masked(f)
		}
		out = append(out, af)
	}
	return out
}

// Append chains and writes one record.
func (l *Log) Append(r Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.Zaman.IsZero() {
		r.Zaman = time.Now().UTC().Truncate(time.Millisecond)
	}
	if r.Bulgular == nil {
		r.Bulgular = []Finding{}
	}
	r.OncekiHash = l.last
	r.Hash = ""
	h, err := hashOf(r)
	if err != nil {
		return err
	}
	r.Hash = h
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if _, err := l.f.Write(append(line, '\n')); err != nil {
		return err
	}
	l.last = h
	return nil
}

func hashOf(r Record) (string, error) {
	r.Hash = ""
	b, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func readAll(path string) ([]Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	n := 0
	for sc.Scan() {
		n++
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var r Record
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			return nil, fmt.Errorf("satır %d okunamadı: %w", n, err)
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

// ErrBroken is returned when the hash chain does not verify.
var ErrBroken = errors.New("denetim zinciri bozuk")

// Verify checks every record's hash and link. It returns the number of
// valid records.
func Verify(path string) (int, error) {
	recs, err := readAll(path)
	if err != nil {
		return 0, err
	}
	prev := genesis
	for i, r := range recs {
		if r.OncekiHash != prev {
			return i, fmt.Errorf("%w: kayıt %d önceki kayda bağlanmıyor (silme veya araya ekleme)", ErrBroken, i+1)
		}
		h, err := hashOf(r)
		if err != nil {
			return i, err
		}
		if h != r.Hash {
			return i, fmt.Errorf("%w: kayıt %d değiştirilmiş", ErrBroken, i+1)
		}
		prev = r.Hash
	}
	return len(recs), nil
}

// Search returns the records in which value was detected.
func Search(path string, key []byte, value string) ([]Record, error) {
	recs, err := readAll(path)
	if err != nil {
		return nil, err
	}
	fp := Fingerprint(key, value)
	var out []Record
	for _, r := range recs {
		for _, f := range r.Bulgular {
			if f.ParmakIzi == fp {
				out = append(out, r)
				break
			}
		}
	}
	return out, nil
}

// Records reads every record of the log at path, oldest first. It does
// not verify the chain; use Verify for that.
func Records(path string) ([]Record, error) { return readAll(path) }
