package detect

import (
	"strings"
	"testing"
)

func ozelKinds(fs []Finding) string {
	var b []string
	for _, f := range fs {
		b = append(b, string(f.Kind)+"="+f.Value)
	}
	return strings.Join(b, "; ")
}

func TestOzelDesenVeSozluk(t *testing.T) {
	o, err := Derle([]OzelTanim{
		{Ad: "MUSTERI_NO", Kategori: Kisisel, Desen: `MUS-\d{6}`},
		{Ad: "PROJE", Kategori: Sir, Sozluk: []string{"Mavi Işık", "Atlas", "Kod Adı Mavi Işık Plus"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := ozelKinds(o.Scan("MUS-123456 numaralı müşteri ATLAS ve mavi ışık projelerinde; XMUS-123456 değil. Kod adı MAVİ IŞIK plus hazır."))
	for _, want := range []string{"MUSTERI_NO=MUS-123456", "PROJE=ATLAS", "PROJE=mavi ışık", "PROJE=Kod adı MAVİ IŞIK plus"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q yok: %s", want, got)
		}
	}
	if strings.Contains(got, "XMUS") || strings.Count(got, "MUSTERI_NO") != 1 {
		t.Errorf("kelime sınırı: %s", got)
	}
	// Satır sonu ifadeyi böler; kelimenin parçası eşleşmez.
	if got := ozelKinds(o.Scan("mavi\nışık Atlası")); strings.Contains(got, "PROJE") {
		t.Errorf("yanlış eşleşme: %s", got)
	}
}

func TestOzelCakisma(t *testing.T) {
	o, _ := Derle([]OzelTanim{
		{Ad: "NUMARA", Kategori: Sir, Desen: `\d{11}`},
		{Ad: "SIRKET", Kategori: Sir, Sozluk: []string{"Ayşe Demir Holding"}},
	})
	// Aynı uzunlukta yerleşik TCKN kazanır; özel kural TCKN'yi başka türe çeviremez.
	got := ozelKinds(o.Scan("TC 10000000146, Ayşe Demir Holding'e yazıldı."))
	if !strings.Contains(got, "TCKN=10000000146") || strings.Contains(got, "NUMARA") {
		t.Errorf("TCKN: %s", got)
	}
	// Daha uzun özel ifade, içindeki kişi adını kapsar.
	if !strings.Contains(got, "SIRKET=Ayşe Demir Holding") || strings.Contains(got, "KISI=") {
		t.Errorf("şirket: %s", got)
	}
}

func TestOzelGecersiz(t *testing.T) {
	for _, tn := range []OzelTanim{
		{Ad: "TCKN", Kategori: Kisisel, Desen: "x"},
		{Ad: "kucuk", Kategori: Kisisel, Desen: "x"},
		{Ad: "COK_UZUN_KURAL_ADI", Kategori: Kisisel, Desen: "x"},
		{Ad: "NO1", Kategori: Kisisel, Desen: "x"},
		{Ad: "ABC", Kategori: Enjeksiyon, Desen: "x"},
		{Ad: "ABC", Kategori: Kisisel},
		{Ad: "ABC", Kategori: Kisisel, Desen: "(("},
		{Ad: "ABC", Kategori: Kisisel, Desen: "a*"},
	} {
		if _, err := Derle([]OzelTanim{tn}); err == nil {
			t.Errorf("%+v kabul edildi", tn)
		}
	}
}

// Tam genişlikli rakamlarla kaçış özel desende de işe yaramaz.
func TestOzelKacis(t *testing.T) {
	o, _ := Derle([]OzelTanim{{Ad: "MUSTERI_NO", Kategori: Kisisel, Desen: `MUS-\d{6}`}})
	text := "MUS-１２３４５６ yazıldı"
	fs := o.Scan(text)
	if len(fs) != 1 || fs[0].Value != "MUS-１２３４５６" {
		t.Fatalf("%s", ozelKinds(fs))
	}
}
