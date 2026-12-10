package detect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// speedCorpus is ~1 MB of what a gateway actually sees: Turkish prose with
// personal data (TR-PII-Bench), source code and JSON (tool results), and CSV.
func speedCorpus(tb testing.TB) string {
	tb.Helper()
	var b strings.Builder
	raw, err := os.ReadFile("../../bench/veri/tr-pii-bench-v1.tsv")
	if err != nil {
		tb.Fatal(err)
	}
	for b.Len() < 300_000 {
		b.Write(raw)
	}
	files, _ := filepath.Glob("../*/*.go")
	for b.Len() < 650_000 {
		for _, f := range files {
			src, _ := os.ReadFile(f)
			b.Write(src)
		}
	}
	for i := 0; b.Len() < 1_000_000; i++ {
		fmt.Fprintf(&b, `{"id":%d,"musteri":"Ayşe Yılmaz","tc":"10000000146","tel":"0532 123 45 %02d","not":"teslim edildi"}`+"\n", i, i%100)
		fmt.Fprintf(&b, "%d;Mehmet Demir;Atatürk Mahallesi 12. Sokak No:4;%d TL\n", i, i*7)
	}
	return b.String()
}

func BenchmarkScan1MB(b *testing.B) {
	text := speedCorpus(b)
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		Scan(text)
	}
}
