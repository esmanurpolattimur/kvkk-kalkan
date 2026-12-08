package audit

import (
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
	if n, err := Verify(path); err != nil || n != 3 {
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
	if n, err := Verify(path); err != nil || n != 4 {
		t.Fatalf("devam: %d %v", n, err)
	}

	// Kurcalama tespit edilmeli.
	raw, _ = os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(string(raw), `"engellendi"`, `"iletildi"`, 1)), 0o600)
	if _, err := Verify(path); !errors.Is(err, ErrBroken) {
		t.Errorf("değişiklik yakalanmadı: %v", err)
	}
	lines := strings.SplitAfter(string(raw), "\n")
	os.WriteFile(path, []byte(lines[0]+strings.Join(lines[2:], "")), 0o600)
	if _, err := Verify(path); !errors.Is(err, ErrBroken) {
		t.Errorf("silme yakalanmadı: %v", err)
	}
}
