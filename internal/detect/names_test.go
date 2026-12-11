package detect

import (
	"strings"
	"testing"
)

func TestDictNames(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"Dosyayı Mehmet Karaca hazırladı.", []string{"Mehmet Karaca"}},
		{"Toplantıya Ayşe Nur Yılmaz ve Hasan Öztürk katıldı.", []string{"Ayşe Nur Yılmaz", "Hasan Öztürk"}},
		{"RAPOR: ALİ VELİOĞLU tarafından imzalandı.", []string{"ALİ VELİOĞLU"}},
		{"Deniz Yılmaz'ın raporu geldi.", []string{"Deniz Yılmaz"}}, // belirsiz ad + bilinen soyad
		{"Deniz Kenarında yürüdük. Umut Verici bir gün.", nil},      // belirsiz ad, soyad yok
		{"Mehmet Bey aradı, Ankara'ya gidecek.", nil},               // hitap ayrı kuralla bulunur, burada değil
		{"Ali Ankara'ya taşındı.", nil},                             // il soyad sayılmaz
		{"mehmet karaca küçük harfle yazılmış.", nil},
		{"Musteri Ayse Yilmaz ve Hasan Ozturk aradi.", []string{"Ayse Yilmaz", "Hasan Ozturk"}}, // Türkçe karaktersiz
	}
	for _, c := range cases {
		var got []string
		for _, f := range scanDictNames(c.text) {
			got = append(got, f.Value)
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%q:\n got %v\nwant %v", c.text, got, c.want)
		}
	}
}

func TestDictNamePropagates(t *testing.T) {
	fs := kinds(Scan("Dilekçeyi Kemal Aksoy verdi. Kemal Aksoy'un adresi bilinmiyor."))
	if len(fs[KISI]) != 2 {
		t.Errorf("got %v", fs[KISI])
	}
}

func TestAddresses(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"Adres: Atatürk Cad. No: 15/3, Kadıköy/İstanbul", "Atatürk Cad. No: 15/3, Kadıköy/İstanbul"},
		{"Gül Sokak No 7 adresine gönderin.", "Gül Sokak No 7"},
		{"Teslimat 06420 Çankaya/Ankara bölgesine.", "06420 Çankaya/Ankara"},
		{"Kargo Bornova/İzmir şubesinde.", "Bornova/İzmir"},
	}
	for _, c := range cases {
		got := kinds(Scan(c.text))[ADRES]
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%q: got %q want %q", c.text, got, c.want)
		}
	}
	if got := kinds(Scan("Oran 3/4 ve Giriş/Çıkış kapısı"))[ADRES]; len(got) != 0 {
		t.Errorf("yanlış adres: %v", got)
	}
}

func TestModelFindsUnknownNames(t *testing.T) {
	for _, c := range []struct{ text, name string }{
		{"Toplantıyı Doruk Tezcan erteledi.", "Doruk Tezcan"},
		{"Tutanak Yağmur Akbaba tarafından tutulmuştur.", "Yağmur Akbaba"},
	} {
		found := false
		for _, f := range Scan(c.text) {
			if f.Kind == KISI && f.Value == c.name {
				found = true
			}
		}
		if !found {
			t.Errorf("%q: %q bulunamadı: %+v", c.text, c.name, Scan(c.text))
		}
	}
	for _, text := range []string{"Sayın Yetkili, başvurunuz alınmıştır.", "Güneş Paneli Montaj Kılavuzu ekte.", "Ocak Şubat dönemi satışları."} {
		for _, f := range Scan(text) {
			if f.Kind == KISI {
				t.Errorf("%q: yanlış ad %q", text, f.Value)
			}
		}
	}
}

func TestContextNameRules(t *testing.T) {
	kisi := func(text string) []string {
		var out []string
		for _, f := range Scan(text) {
			if f.Kind == KISI {
				out = append(out, f.Value)
			}
		}
		return out
	}
	for _, c := range []struct {
		text string
		want []string
	}{
		{"Cansu'nun numarası bende.", []string{"Cansu"}},
		{"Selam Tarkan, dosya hazır.", nil}, // Tarkan sözlükte yok: tek ad tahmin edilmez
		{"Selam Cemil, dosya hazır.", []string{"Cemil"}},
		{"akşam Melike ile Baran gelecek", []string{"Melike", "Baran"}},
		{"Yorum yapan: Neslihan K. — güzel ürün", []string{"Neslihan K."}},
		{"Mustafa bey ve Aynur hanım geldi.", []string{"Mustafa", "Aynur"}},
		{`{"ad": "Eda", "soyad": "Karakaş"}`, []string{"Eda", "Karakaş"}},
		{"musteri_adi=Okan Yeşilkaya;sehir=Bursa", []string{"Okan Yeşilkaya"}},
		{"Fatih Sultan Mehmet Köprüsü'nde bakım var.", nil},
		{"Mustafa Kemal Atatürk Bulvarı'nda trafik var.", nil},
		{"Mimar Sinan'ın eserleri.", nil},
		{"Fatih'te bir ev aldı.", nil},
		{"Ali beyaz gömlek giydi.", nil},
	} {
		got := kisi(c.text)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%q: got %q want %q", c.text, got, c.want)
		}
	}
}

func TestObfuscatedEmailAndBarcode(t *testing.T) {
	has := func(text string, k Kind) bool {
		for _, f := range Scan(text) {
			if f.Kind == k {
				return true
			}
		}
		return false
	}
	for _, s := range []string{"ayse [at] ornek [dot] com", "ayse(at)ornek.com", "ali {AT} firma {nokta} com {nokta} tr"} {
		if !has("Bana "+s+" adresinden yaz.", EPOSTA) {
			t.Errorf("gizlenmiş e-posta bulunamadı: %q", s)
		}
	}
	if has("barkod 8690504012345, stok 12", KART) {
		t.Error("EAN-13 barkodu kart sanıldı")
	}
	if !has("kart 4111 1111 1111 1111", KART) || !has("Troy 9792 0300 0000 0000", KART) {
		t.Error("geçerli kart bulunamadı")
	}
}
