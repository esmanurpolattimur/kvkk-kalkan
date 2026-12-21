package audit

import (
	"bytes"
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func reportLog(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "d.jsonl")
	l, err := Open(path, []byte("k"))
	if err != nil {
		t.Fatal(err)
	}
	day := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	tc := Finding{Tur: "TCKN", Kategori: "kisisel", ParmakIzi: "a"}
	recs := []Record{
		{Zaman: day(1, 9), IstekID: "1", Oturum: "s1", Hedef: "bulut", Eylem: "iletildi",
			Bulgular: []Finding{{Tur: "TCKN", Kategori: "kisisel", ParmakIzi: "a", Maskelendi: true}}},
		{Zaman: day(1, 10), IstekID: "2", Oturum: "s1", Hedef: "bulut", Eylem: "iletildi", Bulgular: []Finding{tc}}, // buluta açık
		{Zaman: day(2, 9), IstekID: "3", Oturum: "s2", Hedef: "yerel", Eylem: "iletildi",
			Bulgular: []Finding{{Tur: "OZEL", Kategori: "ozel_nitelikli", ParmakIzi: "b"}}}, // yerele açık: uygun
		{Zaman: day(2, 10), IstekID: "4", Hedef: "bulut", Eylem: "engellendi", Gerekce: "engellenen veri: SIR",
			Bulgular: []Finding{{Tur: "SIR", Kategori: "sir", ParmakIzi: "c"}}},
		{Zaman: day(3, 9), IstekID: "5", Hedef: "mcp:tools/call", Eylem: "iletildi", Uyarilar: []string{"ENJEKSIYON:x"},
			Bulgular: []Finding{{Tur: "TCKN", Kategori: "kisisel", ParmakIzi: "a", Maskelendi: true}}},
		{Zaman: day(3, 10), IstekID: "6", Hedef: "eski", Eylem: "iletildi",
			Bulgular: []Finding{{Tur: "OZEL", Kategori: "ozel_nitelikli", ParmakIzi: "d"}}}, // bilinmeyen hedef: bulut sayılır
	}
	for _, r := range recs {
		if err := l.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	l.Close()
	return path
}

var opts = ReportOptions{Targets: map[string]string{"bulut": "bulut", "yerel": "yerel"},
	Now: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC), Key: []byte("k")}

func TestReportCounts(t *testing.T) {
	r, err := BuildReport(reportLog(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Zincir.Saglam || r.Kayit != 6 || r.Oturum != 2 {
		t.Fatalf("zincir=%v kayit=%d oturum=%d", r.Zincir, r.Kayit, r.Oturum)
	}
	if r.BulutaAcikToplam != 2 || r.OzelNitelikliBulutta != 1 {
		t.Errorf("buluta açık=%d özel=%d, 2 ve 1 bekleniyordu", r.BulutaAcikToplam, r.OzelNitelikliBulutta)
	}
	if r.KisiselIletilen != 5 || r.KisiselMaskelenen != 2 {
		t.Errorf("kişisel iletilen=%d maskelenen=%d", r.KisiselIletilen, r.KisiselMaskelenen)
	}
	rows := map[string]KindRow{}
	for _, k := range r.Turler {
		rows[k.Tur] = k
	}
	if k := rows["TCKN"]; k.Toplam != 3 || k.Maskelenen != 2 || k.BulutaAcik != 1 || k.MCP != 1 || k.FarkliDeger != 1 {
		t.Errorf("TCKN satırı: %+v", k)
	}
	if k := rows["OZEL"]; k.YereleAcik != 1 || k.BulutaAcik != 1 {
		t.Errorf("OZEL satırı: %+v", k)
	}
	if k := rows["SIR"]; k.Engellenen != 1 {
		t.Errorf("SIR satırı: %+v", k)
	}
	f := strings.Join(r.Findings(), "\n")
	for _, want := range []string{"özel nitelikli", "1 kişisel veri bulut", `"eski" hedefi politikada yok`} {
		if !strings.Contains(f, want) {
			t.Errorf("öne çıkanlarda %q yok:\n%s", want, f)
		}
	}
}

func TestReportPeriodFilter(t *testing.T) {
	o := opts
	o.From = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	o.To = time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	r, err := BuildReport(reportLog(t), o)
	if err != nil {
		t.Fatal(err)
	}
	if r.Kayit != 2 || len(r.Gunler) != 1 || r.Gunler[0].Engellenen != 1 {
		t.Errorf("kayit=%d günler=%+v", r.Kayit, r.Gunler)
	}
	if r.Zincir.Toplam != 6 {
		t.Errorf("zincir tüm dosyayı doğrulamalı: %+v", r.Zincir)
	}
}

func TestReportDetectsTampering(t *testing.T) {
	path := reportLog(t)
	raw, _ := os.ReadFile(path)
	os.WriteFile(path, bytes.Replace(raw, []byte(`"eylem":"engellendi"`), []byte(`"eylem":"iletildi"`), 1), 0o600)
	r, err := BuildReport(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	if r.Zincir.Saglam || !strings.Contains(r.Findings()[0], "zinciri bozuk") {
		t.Errorf("değişiklik yakalanmadı: %+v", r.Zincir)
	}
}

func TestReportFormats(t *testing.T) {
	r, err := BuildReport(reportLog(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	var md, h, c bytes.Buffer
	if err := r.Markdown(&md); err != nil || !strings.Contains(md.String(), "| TCKN | kisisel | 3 |") {
		t.Errorf("markdown: %v\n%s", err, md.String())
	}
	if err := r.HTML(&h); err != nil || !strings.Contains(h.String(), "<table>") || strings.Contains(h.String(), "<script") {
		t.Errorf("html: %v", err)
	}
	if err := r.CSV(&c); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(c.Bytes(), []byte("\xef\xbb\xbf")) {
		t.Error("CSV Excel için BOM ile başlamalı")
	}
	cr := csv.NewReader(bytes.NewReader(c.Bytes()[3:]))
	cr.Comma = ';'
	rows, err := cr.ReadAll()
	if err != nil || len(rows) != 7 || rows[0][8] != "tur" || rows[2][11] != "hayir" {
		t.Errorf("csv: %v %d satır %v", err, len(rows), rows[:min(3, len(rows))])
	}
}
