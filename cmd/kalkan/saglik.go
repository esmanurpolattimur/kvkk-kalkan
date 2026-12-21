package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// runHealth asks a running gateway for GET /saglik. The container image has
// no shell or curl, so Docker's HEALTHCHECK runs this subcommand. It sends
// no data and needs no access key.
func runHealth(args []string) error {
	fs := flag.NewFlagSet("saglik", flag.ExitOnError)
	addr := fs.String("adres", "127.0.0.1:8787", "ağ geçidinin adresi")
	useTLS := fs.Bool("https", false, "ağ geçidi -tls-sertifika ile HTTPS sunuyorsa")
	timeout := fs.Duration("zaman-asimi", 3*time.Second, "en uzun bekleme")
	fs.Parse(args)
	scheme := "http"
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil // HTTP_PROXY tanımlıysa bile yerel adrese doğrudan bağlan
	if *useTLS {
		scheme = "https"
		// Yalnız ayakta mı diye bakılır, veri gönderilmez; kendinden imzalı
		// sertifikalar da kabul edilir.
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	c := &http.Client{Timeout: *timeout, Transport: tr}
	resp, err := c.Get(scheme + "://" + *addr + "/saglik")
	if err != nil {
		return fmt.Errorf("ağ geçidine ulaşılamadı: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ağ geçidi sağlıksız: HTTP %d", resp.StatusCode)
	}
	if strings.TrimSpace(string(body)) != "tamam" {
		return errors.New("beklenmeyen /saglik cevabı")
	}
	fmt.Println("tamam")
	return nil
}
