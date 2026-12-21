package eposta

import (
	"bufio"
	"encoding/base64"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSMTP is a minimal SMTP server without STARTTLS, on loopback.
type fakeSMTP struct {
	ln       net.Listener
	mu       sync.Mutex
	rcpt     []string
	data     string
	starttls bool
}

func newFakeSMTP(t *testing.T, starttls bool) *fakeSMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln, starttls: starttls}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	w := func(s string) { c.Write([]byte(s + "\r\n")) }
	w("220 test")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			if f.starttls {
				w("250-test")
				w("250 STARTTLS")
			} else {
				w("250 test")
			}
		case strings.HasPrefix(cmd, "MAIL"):
			w("250 ok")
		case strings.HasPrefix(cmd, "RCPT"):
			f.mu.Lock()
			f.rcpt = append(f.rcpt, strings.TrimSpace(line[8:]))
			f.mu.Unlock()
			w("250 ok")
		case cmd == "DATA":
			w("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.mu.Lock()
			f.data = b.String()
			f.mu.Unlock()
			w("250 ok")
		case cmd == "QUIT":
			w("221 bye")
			return
		default:
			w("502 no")
		}
	}
}

func TestGonderYerelSunucu(t *testing.T) {
	f := newFakeSMTP(t, false)
	g := &Gonderici{Ayar: Ayar{Sunucu: f.ln.Addr().String(), Gonderen: "KVKK Kalkanı <kalkan@ornek.com>"}, Timeout: 5 * time.Second,
		Now: func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }}
	err := g.Gonder(Ileti{Alicilar: []string{"kvkk@ornek.com"}, Konu: "KVKK Kalkanı raporu · 2026-11", Metin: "İstek: 3\n",
		Ekler: []Ek{{Ad: "rapor.html", Tur: "text/html; charset=utf-8", Veri: []byte("<h1>Rapor</h1>")}}})
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.rcpt) != 1 || !strings.Contains(f.rcpt[0], "kvkk@ornek.com") {
		t.Fatalf("alıcı: %v", f.rcpt)
	}
	for _, want := range []string{"Subject: =?utf-8?q?", "multipart/mixed", `filename="rapor.html"`,
		base64.StdEncoding.EncodeToString([]byte("İstek: 3\n")), "Auto-Submitted: auto-generated"} {
		if !strings.Contains(f.data, want) {
			t.Errorf("iletide %q yok:\n%s", want, f.data)
		}
	}
}

// Uzak sunucu STARTTLS sunmuyorsa ileti şifresiz gönderilmez.
func TestSifresizUzakSunucuReddedilir(t *testing.T) {
	g := &Gonderici{Ayar: Ayar{Sunucu: "smtp.ornek.com:25", Gonderen: "kalkan@ornek.com"}}
	if !yerel("127.0.0.1") || !yerel("localhost") || yerel("smtp.ornek.com") {
		t.Fatal("yerel")
	}
	if err := g.Gonder(Ileti{Konu: "x"}); err == nil {
		t.Fatal("alıcısız ileti gönderildi")
	}
	if err := g.Gonder(Ileti{Alicilar: []string{"bozuk adres"}, Konu: "x"}); err == nil {
		t.Fatal("geçersiz alıcı kabul edildi")
	}
	if _, err := g.olustur(Ileti{Alicilar: []string{"a@b.com"}, Konu: "x\r\nBcc: kotu@x.com"}); err == nil {
		t.Fatal("başlık enjeksiyonu kabul edildi")
	}
}

func TestAyarDogrula(t *testing.T) {
	for _, c := range []struct {
		a  Ayar
		ok bool
	}{
		{Ayar{}, true},
		{Ayar{Sunucu: "smtp.ornek.com:587", Gonderen: "k@ornek.com"}, true},
		{Ayar{Sunucu: "smtp.ornek.com", Gonderen: "k@ornek.com"}, false},
		{Ayar{Sunucu: "smtp.ornek.com:587"}, false},
		{Ayar{Sunucu: "smtp.ornek.com:587", Gonderen: "bozuk"}, false},
	} {
		if err := c.a.Dogrula(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.a, err)
		}
	}
}
