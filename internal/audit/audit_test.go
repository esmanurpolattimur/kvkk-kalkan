package audit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

func TestChainAndSearch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.jsonl")
	key := []byte("test-anahtari")
	l, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	for i, txt := range []string{"TC 10000000146", "merhaba", "tekrar 100 000 001 46"} {
		fs := detect.Scan(txt)
		if err := l.Append(Record{IstekID: string(rune('a' + i)), Eylem: "iletildi", Bulgular: l.Findings(fs, nil)}); err != nil {
			t.Fatal(err)
		}
	}
	l.Close()

	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "10000000146") {
		t.Fatal("ham veri denetim kaydına yazılmış")
	}
	if n, err := Verify(path, key); err != nil || n != 3 {
		t.Fatalf("doğrulama: %d %v", n, err)
	}
	hits, _ := Search(path, key, "10000000146")
	if len(hits) != 2 {
		t.Errorf("arama: %d kayıt", len(hits))
	}

	// Yeniden açınca zincir devam etmeli.
	l, _ = Open(path, key)
	l.Append(Record{IstekID: "d", Eylem: "engellendi"})
	l.Close()
	if n, err := Verify(path, key); err != nil || n != 4 {
		t.Fatalf("devam: %d %v", n, err)
	}

	// Kurcalama tespit edilmeli.
	raw, _ = os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(string(raw), `"engellendi"`, `"iletildi"`, 1)), 0o600)
	if _, err := Verify(path, key); !errors.Is(err, ErrBroken) {
		t.Errorf("değişiklik yakalanmadı: %v", err)
	}
	lines := strings.SplitAfter(string(raw), "\n")
	os.WriteFile(path, []byte(lines[0]+strings.Join(lines[2:], "")), 0o600)
	if _, err := Verify(path, key); !errors.Is(err, ErrBroken) {
		t.Errorf("silme yakalanmadı: %v", err)
	}
}

func writeN(t *testing.T, path string, key []byte, n int) {
	t.Helper()
	l, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if err := l.Append(Record{IstekID: "r", Eylem: "iletildi"}); err != nil {
			t.Fatal(err)
		}
	}
	l.Close()
}

// Sondan kayıt silmek mühürle yakalanır; mühürü silmek de.
func TestTailDeletion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.jsonl")
	key := []byte("k")
	writeN(t, path, key, 5)
	raw, _ := os.ReadFile(path)
	lines := strings.SplitAfter(string(raw), "\n")
	os.WriteFile(path, []byte(strings.Join(lines[:3], "")), 0o600)
	if _, err := Verify(path, key); !errors.Is(err, ErrBroken) {
		t.Errorf("sondan silme yakalanmadı: %v", err)
	}
	os.WriteFile(path, raw, 0o600)
	if _, err := Verify(path, key); err != nil {
		t.Fatalf("sağlam kayıt: %v", err)
	}
	os.Remove(sealPath(path))
	if _, err := Verify(path, key); !errors.Is(err, ErrBroken) {
		t.Errorf("mühür silinmesi yakalanmadı: %v", err)
	}
}

// Anahtarı bilmeyen biri değiştirilmiş zinciri yeniden kuramaz.
func TestRebuildWithoutKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "d.jsonl")
	writeN(t, path, []byte("gizli"), 3)
	fake := filepath.Join(dir, "sahte.jsonl")
	writeN(t, fake, []byte("tahmin"), 3)
	if _, err := Verify(fake, []byte("gizli")); !errors.Is(err, ErrBroken) {
		t.Errorf("başka anahtarla kurulan zincir kabul edildi: %v", err)
	}
	// Eski (anahtarsız) biçimde kayıt sona eklenemez.
	raw, _ := os.ReadFile(path)
	recs, _ := readAll(path)
	r := Record{Zaman: recs[2].Zaman, IstekID: "x", Eylem: "iletildi", Bulgular: []Finding{}, OncekiHash: recs[2].Hash}
	r.Hash, _ = hashOf(r, nil)
	line, _ := json.Marshal(r)
	os.WriteFile(path, append(raw, append(line, '\n')...), 0o600)
	if _, err := Verify(path, []byte("gizli")); !errors.Is(err, ErrBroken) {
		t.Errorf("anahtarsız kayıt kabul edildi: %v", err)
	}
	if _, err := Open(path, nil); err == nil {
		t.Error("boş anahtarla açıldı")
	}
}

// Çökmeden kalan yarım satır kenara alınır; kayıt açılır ve doğrulanır.
func TestTornLineRecovered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.jsonl")
	key := []byte("k")
	writeN(t, path, key, 2)
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(`{"zaman":"2026-12-19T10:00:00Z","istek_id":"ya`)
	f.Close()
	writeN(t, path, key, 1)
	n, err := Verify(path, key)
	if err != nil || n != 4 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	recs, _ := readAll(path)
	if recs[2].Eylem != Recovery {
		t.Errorf("kurtarma kaydı yok: %+v", recs[2])
	}
	aside, _ := filepath.Glob(path + ".yarim-*")
	if len(aside) != 1 {
		t.Errorf("yarım satır saklanmadı: %v", aside)
	}
}

// Kayıt yazılıp mühür yazılamadan durulursa doğrulama yine geçer.
func TestSealOneBehind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.jsonl")
	key := []byte("k")
	writeN(t, path, key, 2)
	old, _ := os.ReadFile(sealPath(path))
	writeN(t, path, key, 1)
	os.WriteFile(sealPath(path), old, 0o600)
	if _, err := Verify(path, key); err != nil {
		t.Errorf("bir kayıt geride mühür reddedildi: %v", err)
	}
}
