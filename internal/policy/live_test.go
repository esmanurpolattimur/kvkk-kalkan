package policy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

func TestSaveSettingsKeepsCommentsAndOtherKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kalkan.yaml")
	src := `# başlık yorumu
kategoriler:
  kisisel: maskele   # kişisel veri
  sir: engelle

varsayilan_hedef: bulut  # hedef
oturum_dakika: 30
`
	os.WriteFile(path, []byte(src), 0o600)
	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p.Kategoriler[detect.Kisisel] = Uyar
	p.Kategoriler[detect.Enjeksiyon] = Engelle
	p.YereldeMaskele = true
	if err := SaveSettings(path, p); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(path)
	s := string(out)
	for _, want := range []string{"# başlık yorumu", "kisisel: uyar", "# kişisel veri", "enjeksiyon: engelle",
		"varsayilan_hedef: bulut", "# hedef", "oturum_dakika: 30", "yerelde_maskele: true"} {
		if !strings.Contains(s, want) {
			t.Errorf("çıktıda %q yok:\n%s", want, s)
		}
	}
	q, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if q.Action(detect.Kisisel) != Uyar || q.Action(detect.Enjeksiyon) != Engelle || !q.YereldeMaskele || q.OturumDakika != 30 {
		t.Errorf("yeniden okunan politika = %+v", q)
	}
	if st, _ := os.Stat(path); st.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("dosya izinleri genişledi: %v", st.Mode())
	}
}

func TestSaveSettingsCreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yeni.yaml")
	p := Default()
	p.Kategoriler[detect.OzelNitelikli] = Engelle
	if err := SaveSettings(path, p); err != nil {
		t.Fatal(err)
	}
	q, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if q.Action(detect.OzelNitelikli) != Engelle || q.Action(detect.Kisisel) != Maskele {
		t.Errorf("politika = %+v", q.Kategoriler)
	}
}

func TestLiveUpdateIsAllOrNothing(t *testing.T) {
	l := NewLive(Default())
	before := l.Get()
	_, _, err := l.Update(func(p *Policy) error {
		p.Kategoriler[detect.Kisisel] = Izin
		return nil
	}, func(_, _ *Policy) error { return errors.New("disk dolu") })
	if err == nil || l.Get() != before || before.Action(detect.Kisisel) != Maskele {
		t.Fatal("kalıcılaştırma başarısızken politika değişti")
	}
	_, _, err = l.Update(func(p *Policy) error {
		p.Kategoriler[detect.Kisisel] = "sil"
		return nil
	}, nil)
	if err == nil || l.Get().Action(detect.Kisisel) != Maskele {
		t.Fatal("geçersiz eylem kabul edildi")
	}
	old, next, err := l.Update(func(p *Policy) error {
		p.Kategoriler[detect.Kisisel] = Engelle
		return nil
	}, nil)
	if err != nil || old != before || l.Get() != next || before.Action(detect.Kisisel) != Maskele || next.Action(detect.Kisisel) != Engelle {
		t.Fatal("güncelleme eski anlık görüntüyü değiştirdi ya da yayınlanmadı")
	}
}

func TestLiveConcurrent(t *testing.T) {
	l := NewLive(Default())
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 200 {
				l.Get().Decide([]detect.Finding{{Kind: detect.KISI, Category: detect.Kisisel}})
			}
		}()
		go func() {
			defer wg.Done()
			a := []Action{Maskele, Engelle}[i%2]
			for range 50 {
				l.Update(func(p *Policy) error { p.Kategoriler[detect.Kisisel] = a; return nil }, nil)
			}
		}()
	}
	wg.Wait()
}

func TestValidateRaporUyari(t *testing.T) {
	dir := t.TempDir()
	for src, ok := range map[string]bool{
		"rapor: {siklik: aylik, arsiv: arsiv}\n": true,
		"rapor: {siklik: gunluk}\n":              false,
		"rapor: {alicilar: [kvkk@ornek.com]}\n":  false, // eposta yok
		"eposta: {sunucu: 'smtp.ornek.com:587', gonderen: k@ornek.com}\nrapor: {alicilar: [kvkk@ornek.com]}\n": true,
		"eposta: {sunucu: 'smtp.ornek.com:587', gonderen: k@ornek.com}\nuyari: {alicilar: [bozuk]}\n":          false,
		"uyari: {slack_webhook_env: SLACK, olaylar: [engel, acik]}\n":                                          true,
		"uyari: {olaylar: [deprem]}\n": false,
		"ag_gecitleri: [{ad: ankara, url: 'https://k.ornek:8787', anahtar_env: K}]\n":                                true,
		"ag_gecitleri: [{ad: ankara, url: 'https://k.ornek:8787'}]\n":                                                false,
		"ag_gecitleri: [{ad: a, url: 'https://x:1', anahtar_env: K}, {ad: a, url: 'https://y:1', anahtar_env: K}]\n": false,
		"ag_gecitleri: [{ad: b, url: 'ftp://x', anahtar_env: K}]\n":                                                  false,
	} {
		path := filepath.Join(dir, "k.yaml")
		os.WriteFile(path, []byte(src), 0o600)
		p, err := Load(path)
		if (err == nil) != ok {
			t.Errorf("%q: %v", src, err)
		}
		if err == nil && p.Rapor.Arsiv != "" && !filepath.IsAbs(p.Rapor.Arsiv) {
			t.Errorf("arşiv yolu politika klasörüne göre çözülmedi: %q", p.Rapor.Arsiv)
		}
	}
}

func TestOzelKuralSozlukDosyasi(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "projeler.txt"), []byte("\xef\xbb\xbf# proje adları\nAtlas\n\nMavi Işık\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "k.yaml"), []byte("ozel_kurallar:\n  - {ad: PROJE, kategori: sir, sozluk_dosyasi: projeler.txt}\n"), 0o600)
	p, err := Load(filepath.Join(dir, "k.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	SetCustomRulesGate(func() bool { return true })
	defer SetCustomRulesGate(nil)
	fs := p.Scan("Mavi ışık ve atlas")
	if len(fs) != 2 || fs[0].Kind != "PROJE" {
		t.Fatalf("%+v", fs)
	}
	if c := p.Clone(); !c.CustomRulesActive() {
		t.Fatal("kopya özel kuralları kaybetti")
	}
	SetCustomRulesGate(nil)
	if len(p.Scan("atlas")) != 0 {
		t.Fatal("kapı kapalıyken çalıştı")
	}
	os.WriteFile(filepath.Join(dir, "k.yaml"), []byte("ozel_kurallar:\n  - {ad: PROJE, kategori: sir, sozluk_dosyasi: yok.txt}\n"), 0o600)
	if _, err := Load(filepath.Join(dir, "k.yaml")); err == nil {
		t.Fatal("eksik sözlük dosyası kabul edildi")
	}
}
