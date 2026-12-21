package uyari

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/eposta"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/lisans"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
)

var targets = map[string]string{"bulut": "bulut", "yerel": "yerel"}

func TestSiniflandir(t *testing.T) {
	z := time.Now()
	cases := []struct {
		r    audit.Record
		want []string
	}{
		{audit.Record{Zaman: z, Hedef: "bulut", Eylem: "engellendi", Gerekce: "engellenen veri: SIR"}, []string{Engel}},
		{audit.Record{Zaman: z, Hedef: "bulut", Eylem: "iletildi", Bulgular: []audit.Finding{{Kategori: "kisisel"}, {Kategori: "kisisel", Maskelendi: true}}}, []string{Acik}},
		{audit.Record{Zaman: z, Hedef: "yerel", Eylem: "iletildi", Bulgular: []audit.Finding{{Kategori: "ozel_nitelikli"}}}, nil},
		{audit.Record{Zaman: z, Hedef: "mcp:crm", Eylem: "iletildi", Bulgular: []audit.Finding{{Kategori: "kisisel"}}}, nil},
		{audit.Record{Zaman: z, Hedef: "bulut", Eylem: "iletildi", Uyarilar: []string{"ENJEKSIYON:talimat"}}, []string{Enjeksiyon}},
		{audit.Record{Zaman: z, Hedef: "panel", Eylem: audit.PolicyChange}, nil},
	}
	for i, c := range cases {
		var got []string
		for _, o := range Siniflandir(c.r, targets) {
			got = append(got, o.Tur)
		}
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%d: %v, %v bekleniyordu", i, got, c.want)
		}
	}
}

type fakeMail struct{ sent []eposta.Ileti }

func (f *fakeMail) Gonder(m eposta.Ileti) error { f.sent = append(f.sent, m); return nil }

func TestDagiticiKanallar(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{}
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got[r.URL.Path] = string(b)
		mu.Unlock()
	}))
	defer hook.Close()
	t.Setenv("TEST_SLACK", hook.URL+"/slack")
	t.Setenv("TEST_TEAMS", hook.URL+"/teams")

	p := policy.Default()
	p.Eposta = eposta.Ayar{Sunucu: "smtp.ornek.com:587", Gonderen: "k@ornek.com"}
	p.Uyari.Alicilar = []string{"guvenlik@ornek.com"}
	p.Uyari.SlackWebhookEnv, p.Uyari.TeamsWebhookEnv = "TEST_SLACK", "TEST_TEAMS"
	p.Uyari.Olaylar = []string{Engel, Acik}
	lic, _ := lisans.YalnizTest(lisans.Bilgi{No: "1", Musteri: "T", Paket: lisans.Ekip, AgGecidi: 1, Verilis: "2026-01-01", Bitis: "2099-01-01"})
	m := &fakeMail{}
	d := &Dagitici{Policy: func() *policy.Policy { return p }, License: lic,
		Eposta: func(eposta.Ayar) interface{ Gonder(eposta.Ileti) error } { return m }}

	// Gerçek denetim kaydı üzerinden: kayıt yazılınca olay kuyruğa girer.
	l, err := audit.Open(filepath.Join(t.TempDir(), "d.jsonl"), []byte("anahtar"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.OnAppend = d.Kaydet
	l.Append(audit.Record{IstekID: "1", Hedef: "bulut", Eylem: "engellendi", Gerekce: "engellenen veri: SIR"})
	l.Append(audit.Record{IstekID: "2", Hedef: "bulut", Eylem: "iletildi", Uyarilar: []string{"ENJEKSIYON"}}) // olaylarda yok
	l.Append(audit.Record{IstekID: "3", Hedef: "bulut", Eylem: "iletildi",
		Bulgular: []audit.Finding{{Tur: "TCKN", Kategori: "kisisel", ParmakIzi: "gizli-parmak-izi"}}})

	if err := d.Gonder(); err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 1 || !strings.Contains(m.sent[0].Konu, "1 maskesiz, 1 engel") {
		t.Fatalf("e-posta: %+v", m.sent)
	}
	mu.Lock()
	defer mu.Unlock()
	var slack map[string]string
	json.Unmarshal([]byte(got["/slack"]), &slack)
	if !strings.Contains(slack["text"], "ENGEL") || strings.Contains(slack["text"], "ENJEKS") {
		t.Errorf("Slack: %s", got["/slack"])
	}
	if !strings.Contains(got["/teams"], "AdaptiveCard") {
		t.Errorf("Teams: %s", got["/teams"])
	}
	for ch, body := range got {
		if strings.Contains(body, "gizli-parmak-izi") {
			t.Errorf("%s parmak izi içeriyor", ch)
		}
	}
	// Kuyruk boşaldı: ikinci gönderim bir şey yollamaz.
	d.Gonder()
	if len(m.sent) != 1 {
		t.Fatal("aynı olaylar iki kez gönderildi")
	}
}

func TestDagiticiLisanssizVeKapali(t *testing.T) {
	p := policy.Default()
	m := &fakeMail{}
	d := &Dagitici{Policy: func() *policy.Policy { return p },
		Eposta: func(eposta.Ayar) interface{ Gonder(eposta.Ileti) error } { return m }}
	d.Kaydet(audit.Record{Hedef: "bulut", Eylem: "engellendi"})
	if len(d.bekleyen) != 0 {
		t.Fatal("uyarı kapalıyken olay toplandı")
	}
	p.Eposta = eposta.Ayar{Sunucu: "smtp.ornek.com:587", Gonderen: "k@ornek.com"}
	p.Uyari.Alicilar = []string{"g@ornek.com"}
	d.Kaydet(audit.Record{Hedef: "bulut", Eylem: "engellendi"})
	d.Gonder()
	if len(m.sent) != 0 {
		t.Fatal("lisanssız uyarı gönderildi")
	}
}

func TestWebhookYalnizHTTPS(t *testing.T) {
	d := &Dagitici{}
	for _, u := range []string{"", "http://hooks.slack.com/x", "ftp://x", "http://10.0.0.1:80/x"} {
		if err := d.post(u, map[string]string{}); err == nil {
			t.Errorf("%q kabul edildi", u)
		}
	}
}

func TestMesajKesilir(t *testing.T) {
	var os []Olay
	for i := 0; i < 30; i++ {
		os = append(os, Olay{time.Now(), Engel, "bulut", "x"})
	}
	_, metin := Mesaj(os, 5)
	if strings.Count(metin, "ENGEL") != maxSatir || !strings.Contains(metin, "10 olay daha") || !strings.Contains(metin, "5 olay daha oldu") {
		t.Fatalf("metin:\n%s", metin)
	}
}
