// Package audit writes a tamper-evident, append-only JSONL log. Each
// record carries the keyed hash (HMAC) of the previous one, so editing or
// deleting a line breaks the chain, and without the key the chain cannot
// be rebuilt. A sealed side file ("<log>.muhur") holds the record count
// and the last hash, so deleting records from the end is caught too. Raw personal data is never written: values are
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
	"path/filepath"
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
	// Surum is the hash format: 0 (old logs) plain SHA-256, 2 HMAC-SHA256
	// with the audit key.
	Surum int `json:"surum,omitempty"`
}

// keyed is the hash format of new records.
const keyed = 2

const genesis = "0000000000000000000000000000000000000000000000000000000000000000"

// Log is an open audit log.
type Log struct {
	mu   sync.Mutex
	f    *os.File
	path string
	key  []byte
	last string
	n    int

	// SyncEach makes every Append fsync the file. Otherwise a background
	// loop syncs once a second, and Close syncs.
	SyncEach bool
	// OnAppend, if set, is called with every record once it is written
	// (alerts). It must not block and must not call back into the log.
	OnAppend  func(Record)
	dirty     bool
	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

// Recovery is the action of the record written when Open finds a half
// written last line (a crash while writing) and moves it aside.
const Recovery = "kurtarma"

// LoadKey returns the HMAC key from the environment variable env, from
// the passphrase in KALKAN_PAROLA (no key file is written then), or from
// "<path>.anahtar", creating a random one there if none of them exists.
func LoadKey(path, env string) ([]byte, error) { return loadKey(path, env, true) }

// ReadKey is LoadKey without creating a key: it is for reading an
// existing log, where a new key could not verify anything.
func ReadKey(path, env string) ([]byte, error) { return loadKey(path, env, false) }

func loadKey(path, env string, create bool) ([]byte, error) {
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
	if !create {
		return nil, fmt.Errorf("denetim anahtarı bulunamadı: %s dosyası, %s ortam değişkeni ya da KALKAN_PAROLA gerekli", kf, env)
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
// A half written last line is moved to "<path>.yarim-<time>" and noted in
// a Recovery record, so the log stays verifiable after a crash.
func Open(path string, key []byte) (*Log, error) {
	if len(key) == 0 {
		return nil, errors.New("denetim anahtarı boş")
	}
	torn, err := cutTorn(path)
	if err != nil {
		return nil, err
	}
	last, n := genesis, 0
	if _, err := os.Stat(path); err == nil {
		recs, err := readAll(path)
		if err != nil {
			return nil, err
		}
		if n = len(recs); n > 0 {
			last = recs[n-1].Hash
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	l := &Log{f: f, path: path, key: key, last: last, n: n, stop: make(chan struct{}), done: make(chan struct{})}
	if torn != "" {
		err = l.Append(Record{IstekID: "kalkan", Eylem: Recovery,
			Gerekce: "yarım kalmış son satır " + torn + " dosyasına taşındı"})
	} else if _, serr := os.Stat(sealPath(path)); n == 0 || serr != nil {
		// Yeni kayıt ya da mühürsüz eski kayıt: mühür şimdi başlar.
		err = l.seal()
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	go l.syncLoop()
	return l, nil
}

func (l *Log) syncLoop() {
	defer close(l.done)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
			l.mu.Lock()
			if l.dirty {
				l.f.Sync()
				l.dirty = false
			}
			l.mu.Unlock()
		}
	}
}

// cutTorn moves a last line that has no newline and is not valid JSON out
// of the log. It returns the file it was moved to, or "".
func cutTorn(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 || b[len(b)-1] == '\n' {
		if os.IsNotExist(err) {
			err = nil
		}
		return "", err
	}
	i := strings.LastIndexByte(string(b), '\n') + 1
	tail := b[i:]
	if json.Valid(tail) {
		// Satır tam, yalnız satır sonu eksik.
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return "", err
		}
		_, err = f.Write([]byte{'\n'})
		return "", errors.Join(err, f.Close())
	}
	aside := fmt.Sprintf("%s.yarim-%d", path, time.Now().UnixNano())
	if err := os.WriteFile(aside, tail, 0o600); err != nil {
		return "", err
	}
	return aside, os.Truncate(path, int64(i))
}

// Key returns the log's HMAC key.
func (l *Log) Key() []byte { return l.key }

// Close syncs and closes the file.
func (l *Log) Close() error {
	l.closeOnce.Do(func() { close(l.stop) })
	<-l.done
	l.mu.Lock()
	defer l.mu.Unlock()
	return errors.Join(l.f.Sync(), l.f.Close())
}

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
	r.Surum = keyed
	h, err := hashOf(r, l.key)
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
	if l.SyncEach {
		if err := l.f.Sync(); err != nil {
			return err
		}
	} else {
		l.dirty = true
	}
	l.last = h
	l.n++
	err = l.seal()
	if l.OnAppend != nil {
		l.OnAppend(r)
	}
	return err
}

func hashOf(r Record, key []byte) (string, error) {
	r.Hash = ""
	b, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	if r.Surum >= keyed {
		m := hmac.New(sha256.New, key)
		m.Write(b)
		return hex.EncodeToString(m.Sum(nil)), nil
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// seal is the content of "<log>.muhur": how many records the log has and
// the last one's hash, signed with the key.
type seal struct {
	Sayi    int    `json:"sayi"`
	SonHash string `json:"son_hash"`
	Mac     string `json:"mac"`
}

func sealPath(path string) string { return path + ".muhur" }

func sealMac(key []byte, n int, last string) string {
	m := hmac.New(sha256.New, key)
	fmt.Fprintf(m, "kalkan-muhur\x00%d\x00%s", n, last)
	return hex.EncodeToString(m.Sum(nil))
}

// seal writes the side file through a temporary file, so a crash leaves
// the old or the new seal, never half of one.
func (l *Log) seal() error {
	b, _ := json.Marshal(seal{l.n, l.last, sealMac(l.key, l.n, l.last)})
	tmp := sealPath(l.path) + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, sealPath(l.path))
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

// Verify checks every record's hash and link with the audit key, and the
// seal that catches records deleted from the end. It returns the number
// of valid records.
func Verify(path string, key []byte) (int, error) {
	if len(key) == 0 {
		return 0, errors.New("denetim anahtarı olmadan zincir doğrulanamaz")
	}
	recs, err := readAll(path)
	if err != nil {
		return 0, err
	}
	prev, v := genesis, 0
	for i, r := range recs {
		if r.OncekiHash != prev {
			return i, fmt.Errorf("%w: kayıt %d önceki kayda bağlanmıyor (silme veya araya ekleme)", ErrBroken, i+1)
		}
		if r.Surum < v {
			return i, fmt.Errorf("%w: kayıt %d anahtarsız eski biçimde (sonradan eklenmiş)", ErrBroken, i+1)
		}
		v = r.Surum
		h, err := hashOf(r, key)
		if err != nil {
			return i, err
		}
		if h != r.Hash {
			return i, fmt.Errorf("%w: kayıt %d değiştirilmiş ya da başka anahtarla yazılmış", ErrBroken, i+1)
		}
		prev = r.Hash
	}
	return checkSeal(path, key, recs)
}

// checkSeal compares the log with its seal. The log may be one record
// ahead: the process can stop between writing a record and its seal.
func checkSeal(path string, key []byte, recs []Record) (int, error) {
	n := len(recs)
	b, err := os.ReadFile(sealPath(path))
	if os.IsNotExist(err) {
		if n == 0 {
			return 0, nil
		}
		return n, fmt.Errorf("%w: mühür dosyası (%s) yok; kayıtlar silinmiş olabilir. Eski sürümden kalan kayıtta Kalkan bir kez başlatılınca oluşur", ErrBroken, filepath.Base(sealPath(path)))
	}
	if err != nil {
		return n, err
	}
	var s seal
	if err := json.Unmarshal(b, &s); err != nil || !hmac.Equal([]byte(s.Mac), []byte(sealMac(key, s.Sayi, s.SonHash))) {
		return n, fmt.Errorf("%w: mühür dosyası değiştirilmiş", ErrBroken)
	}
	switch {
	case s.Sayi > n:
		return n, fmt.Errorf("%w: mühürde %d kayıt var, dosyada %d; sondan kayıt silinmiş", ErrBroken, s.Sayi, n)
	case s.Sayi == 0 && n <= 1, s.Sayi > 0 && s.Sayi >= n-1 && recs[s.Sayi-1].Hash == s.SonHash:
		return n, nil
	}
	return n, fmt.Errorf("%w: kayıtlar mühürle uyuşmuyor", ErrBroken)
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
