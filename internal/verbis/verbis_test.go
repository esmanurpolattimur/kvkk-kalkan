package verbis

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
)

func setup(t *testing.T) Girdi {
	t.Helper()
	path := filepath.Join(t.TempDir(), "d.jsonl")
	l, err := audit.Open(path, []byte("k"))
	if err != nil {
		t.Fatal(err)
	}
	z := time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)
	l.Append(audit.Record{Zaman: z, IstekID: "1", Hedef: "bulut", Eylem: "iletildi", Bulgular: []audit.Finding{
		{Tur: "TCKN", Kategori: "kisisel", Maskelendi: true, ParmakIzi: "gizli-iz"},
		{Tur: "TELEFON", Kategori: "kisisel"},
		{Tur: "SIR", Kategori: "sir", Maskelendi: true},
		{Tur: "MUSTERI_NO", Kategori: "kisisel", Maskelendi: true},
	}})
	l.Append(audit.Record{Zaman: z, IstekID: "2", Hedef: "yerel", Eylem: "iletildi", Bulgular: []audit.Finding{
		{Tur: "OZEL", Kategori: "ozel_nitelikli", Ayrinti: "saglik"},
	}})
	l.Append(audit.Record{Zaman: z, IstekID: "3", Hedef: "bulut", Eylem: "engellendi", Bulgular: []audit.Finding{
		{Tur: "IBAN", Kategori: "kisisel"},
	}})
	l.Append(audit.Record{Zaman: z.AddDate(0, -3, 0), IstekID: "eski", Hedef: "bulut", Eylem: "iletildi",
		Bulgular: []audit.Finding{{Tur: "EPOSTA", Kategori: "kisisel"}}})
	l.Close()
	p := policy.Default()
	p.Hedefler = map[string]policy.Target{"bulut": {URL: "https://api.openai.com/v1", Tur: "bulut"}, "yerel": {URL: "http://127.0.0.1:11434/v1", Tur: "yerel"}}
	p.Denetim.Dosya = path
	on := true
	return Girdi{AuditPath: path, AuditKey: []byte("k"), Policy: p, Bas: time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local),
		Son: time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local), Now: time.Date(2026, 12, 21, 0, 0, 0, 0, time.Local),
		Surum: "test", Musteri: "Örnek A.Ş.", TLS: &on, ErisimAnahtari: true}
}

func kat(pk *Paket, ad string) *Kategori {
	for i := range pk.Kategoriler {
		if pk.Kategoriler[i].Ad == ad {
			return &pk.Kategoriler[i]
		}
	}
	return nil
}

func TestOlustur(t *testing.T) {
	pk, err := Olustur(setup(t))
	if err != nil {
		t.Fatal(err)
	}
	if pk.Istek != 3 || pk.Zincir != "sağlam" {
		t.Fatalf("istek %d, zincir %s", pk.Istek, pk.Zincir)
	}
	if k := kat(pk, "Kimlik"); k == nil || k.Toplam != 1 || k.Maskelenen != 1 {
		t.Errorf("kimlik: %+v", k)
	}
	if k := kat(pk, "İletişim"); k == nil || k.BulutaAcik != 1 {
		t.Errorf("iletişim (dönem dışı e-posta sayılmamalı): %+v", k)
	}
	if k := kat(pk, "Finans"); k == nil || k.Engellenen != 1 {
		t.Errorf("finans: %+v", k)
	}
	if k := kat(pk, "Sağlık Bilgileri"); k == nil || !k.OzelNitelikli || k.YereleGiden != 1 {
		t.Errorf("sağlık: %+v", k)
	}
	if kat(pk, "Diğer (kurum tanımlı: MUSTERI_NO)") == nil {
		t.Error("özel tür eşlenmedi")
	}
	for _, k := range pk.Kategoriler {
		if strings.Contains(k.Ad, "SIR") {
			t.Error("sır kişisel veri kategorisi sayıldı")
		}
	}
	if pk.Kategoriler[len(pk.Kategoriler)-1].Ad != "Sağlık Bilgileri" {
		t.Error("özel nitelikli kategoriler sonda olmalı")
	}
	var bulut *Aktarim
	for i := range pk.Aktarimlar {
		if pk.Aktarimlar[i].Hedef == "bulut" {
			bulut = &pk.Aktarimlar[i]
		}
	}
	if bulut == nil || bulut.Saglayici != "OpenAI" || bulut.Ulke != "ABD" || bulut.Istek != 1 || bulut.Maskesiz["İletişim"] != 1 {
		t.Errorf("bulut aktarımı: %+v", bulut)
	}
	tedbir := map[string]string{}
	for _, td := range pk.Tedbirler {
		tedbir[td.Tedbir[:20]] = td.Durum
	}
	if len(pk.Tedbirler) < 7 {
		t.Errorf("tedbirler: %+v", pk.Tedbirler)
	}
}

func TestYazZipDegerIcermez(t *testing.T) {
	pk, err := Olustur(setup(t))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := pk.Yaz(&b); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range z.File {
		names[f.Name] = true
		rc, _ := f.Open()
		data, _ := io.ReadAll(rc)
		rc.Close()
		if bytes.Contains(data, []byte("gizli-iz")) {
			t.Errorf("%s parmak izi içeriyor", f.Name)
		}
		if f.Name == "verbis.json" {
			var v map[string]any
			if err := json.Unmarshal(data, &v); err != nil || v["veri_kategorileri"] == nil {
				t.Errorf("json: %v", err)
			}
		}
		if f.Name == "verbis-ozet.html" && !bytes.Contains(data, []byte("Örnek A.Ş.")) {
			t.Error("kurum adı yok")
		}
	}
	for _, n := range []string{"verbis-ozet.html", "veri-kategorileri.csv", "alicilar-ve-aktarimlar.csv", "teknik-ve-idari-tedbirler.csv", "verbis.json", "denetim-raporu.html"} {
		if !names[n] {
			t.Errorf("%s yok", n)
		}
	}
}

func TestTLSBilinmiyor(t *testing.T) {
	g := setup(t)
	g.TLS = nil
	pk, _ := Olustur(g)
	for _, td := range pk.Tedbirler {
		if strings.Contains(td.Tedbir, "TLS") && (td.Durum != "kısmen" || !strings.Contains(td.Kanit, "bilinemiyor")) {
			t.Errorf("%+v", td)
		}
	}
}
