// Package eposta sends the Ekip edition's report and alert e-mails over
// SMTP. The connection is always encrypted (STARTTLS, or TLS on port 465)
// unless the server is on this computer; the password comes from an
// environment variable, never from the policy file.
package eposta

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
)

// Ayar is the policy's eposta section.
type Ayar struct {
	Sunucu       string `yaml:"sunucu"`        // smtp.sirket.com:587
	KullaniciEnv string `yaml:"kullanici_env"` // SMTP kullanıcı adının ortam değişkeni
	ParolaEnv    string `yaml:"parola_env"`    // SMTP parolasının ortam değişkeni
	Gonderen     string `yaml:"gonderen"`      // kalkan@sirket.com
}

// Tanimli reports whether e-mail is configured.
func (a Ayar) Tanimli() bool { return a.Sunucu != "" && a.Gonderen != "" }

// Dogrula checks the settings without connecting.
func (a Ayar) Dogrula() error {
	if !a.Tanimli() {
		if a.Sunucu != "" || a.Gonderen != "" {
			return errors.New("eposta: sunucu ve gonderen birlikte verilmeli")
		}
		return nil
	}
	if _, _, err := net.SplitHostPort(a.Sunucu); err != nil {
		return fmt.Errorf("eposta.sunucu %q: host:port biçiminde olmalı", a.Sunucu)
	}
	if _, err := mail.ParseAddress(a.Gonderen); err != nil {
		return fmt.Errorf("eposta.gonderen %q geçersiz", a.Gonderen)
	}
	return nil
}

// Ek is an attachment.
type Ek struct {
	Ad, Tur string // dosya adı ve MIME türü
	Veri    []byte
}

// Ileti is one e-mail.
type Ileti struct {
	Alicilar []string
	Konu     string
	Metin    string // düz metin gövde
	Ekler    []Ek
}

// Gonderici sends messages. Dial is replaced in tests.
type Gonderici struct {
	Ayar    Ayar
	Timeout time.Duration
	// TLS is used for STARTTLS and port 465; nil means the system roots.
	TLS *tls.Config
	Now func() time.Time
}

func (g *Gonderici) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Gonder sends m.
func (g *Gonderici) Gonder(m Ileti) error {
	a := g.Ayar
	if !a.Tanimli() {
		return errors.New("eposta tanımlı değil (eposta.sunucu, eposta.gonderen)")
	}
	if len(m.Alicilar) == 0 {
		return errors.New("alıcı yok")
	}
	for _, r := range m.Alicilar {
		if _, err := mail.ParseAddress(r); err != nil {
			return fmt.Errorf("alıcı %q geçersiz", r)
		}
	}
	body, err := g.olustur(m)
	if err != nil {
		return err
	}
	host, port, _ := net.SplitHostPort(a.Sunucu)
	timeout := g.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	tlsCfg := g.TLS
	if tlsCfg == nil {
		tlsCfg = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	}

	var conn net.Conn
	if port == "465" {
		conn, err = tls.DialWithDialer(&net.Dialer{Timeout: timeout}, "tcp", a.Sunucu, tlsCfg)
	} else {
		conn, err = net.DialTimeout("tcp", a.Sunucu, timeout)
	}
	if err != nil {
		return fmt.Errorf("SMTP sunucusuna bağlanılamadı: %w", err)
	}
	conn.SetDeadline(time.Now().Add(timeout))
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if port != "465" {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsCfg); err != nil {
				return fmt.Errorf("STARTTLS: %w", err)
			}
		} else if !yerel(host) {
			return errors.New("SMTP sunucusu STARTTLS desteklemiyor; şifresiz bağlantıyla gönderilmez")
		}
	}
	if user := os.Getenv(a.KullaniciEnv); a.KullaniciEnv != "" && user != "" {
		auth := smtp.PlainAuth("", user, os.Getenv(a.ParolaEnv), host)
		if err := c.Auth(auth); err != nil {
			return fmt.Errorf("SMTP kimlik doğrulama: %w", err)
		}
	}
	from, _ := mail.ParseAddress(a.Gonderen)
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	for _, r := range m.Alicilar {
		addr, _ := mail.ParseAddress(r)
		if err := c.Rcpt(addr.Address); err != nil {
			return fmt.Errorf("alıcı %s reddedildi: %w", addr.Address, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(body); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func yerel(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// olustur builds the MIME message.
func (g *Gonderici) olustur(m Ileti) ([]byte, error) {
	for _, s := range append([]string{m.Konu, g.Ayar.Gonderen}, m.Alicilar...) {
		if strings.ContainsAny(s, "\r\n") {
			return nil, errors.New("başlıkta satır sonu olamaz")
		}
	}
	var b bytes.Buffer
	hdr := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	hdr("From", g.Ayar.Gonderen)
	hdr("To", strings.Join(m.Alicilar, ", "))
	hdr("Subject", mime.QEncoding.Encode("utf-8", m.Konu))
	hdr("Date", g.now().Format(time.RFC1123Z))
	hdr("Message-ID", "<"+rastgele()+"@kvkk-kalkan>")
	hdr("MIME-Version", "1.0")
	hdr("Auto-Submitted", "auto-generated")
	text := base64Satirlar([]byte(m.Metin))
	if len(m.Ekler) == 0 {
		hdr("Content-Type", `text/plain; charset="utf-8"`)
		hdr("Content-Transfer-Encoding", "base64")
		b.WriteString("\r\n" + text)
		return b.Bytes(), nil
	}
	sinir := "kalkan-" + rastgele()
	hdr("Content-Type", `multipart/mixed; boundary="`+sinir+`"`)
	b.WriteString("\r\n--" + sinir + "\r\n")
	b.WriteString("Content-Type: text/plain; charset=\"utf-8\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" + text)
	for _, e := range m.Ekler {
		if strings.ContainsAny(e.Ad+e.Tur, "\r\n\"") {
			return nil, errors.New("ek adı geçersiz")
		}
		b.WriteString("\r\n--" + sinir + "\r\n")
		fmt.Fprintf(&b, "Content-Type: %s; name=\"%s\"\r\n", e.Tur, e.Ad)
		fmt.Fprintf(&b, "Content-Disposition: attachment; filename=\"%s\"\r\n", e.Ad)
		b.WriteString("Content-Transfer-Encoding: base64\r\n\r\n" + base64Satirlar(e.Veri))
	}
	b.WriteString("\r\n--" + sinir + "--\r\n")
	return b.Bytes(), nil
}

func base64Satirlar(data []byte) string {
	s := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for len(s) > 76 {
		b.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	b.WriteString(s + "\r\n")
	return b.String()
}

func rastgele() string {
	x := make([]byte, 12)
	rand.Read(x)
	return hex.EncodeToString(x)
}
