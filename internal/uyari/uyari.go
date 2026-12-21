// Package uyari sends the Ekip edition's leak alerts. Every audit record
// is classified as it is written; events are collected for a minute and
// sent as one message by e-mail, Slack and Teams. Alerts carry only the
// time, target, event kind and the policy's reason (data kinds such as
// TCKN): never a value, not even a fingerprint.
package uyari

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/audit"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/eposta"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/lisans"
	"github.com/esmanurpolattimur/kvkk-kalkan/internal/policy"
)

// Olay kinds.
const (
	Engel      = "engel"      // istek engellendi
	Acik       = "acik"       // kişisel veri buluta maskelenmeden gitti
	Enjeksiyon = "enjeksiyon" // prompt injection uyarısı
)

// Olay is one alert event.
type Olay struct {
	Zaman time.Time
	Tur   string
	Hedef string
	Ayrin string
}

// Siniflandir returns the alert events in a record.
func Siniflandir(r audit.Record, targets map[string]string) []Olay {
	if r.Eylem == audit.PolicyChange || r.Eylem == audit.Recovery {
		return nil
	}
	var out []Olay
	if r.Eylem == "engellendi" {
		out = append(out, Olay{r.Zaman, Engel, r.Hedef, r.Gerekce})
	}
	kind := audit.ReportOptions{Targets: targets}.TargetKind(r.Hedef)
	open := 0
	if r.Eylem != "engellendi" && kind == "bulut" {
		for _, f := range r.Bulgular {
			if (f.Kategori == "kisisel" || f.Kategori == "ozel_nitelikli") && !f.Maskelendi {
				open++
			}
		}
	}
	if open > 0 {
		out = append(out, Olay{r.Zaman, Acik, r.Hedef, fmt.Sprintf("%d kişisel veri maskelenmeden gitti", open)})
	}
	for _, w := range r.Uyarilar {
		if strings.HasPrefix(w, "ENJEKSIYON") {
			out = append(out, Olay{r.Zaman, Enjeksiyon, r.Hedef, strings.TrimPrefix(strings.TrimPrefix(w, "ENJEKSIYON"), ":")})
			break
		}
	}
	return out
}

// Dagitici collects events and sends them.
type Dagitici struct {
	Policy  func() *policy.Policy
	License *lisans.Lisans
	Log     *slog.Logger
	// Aralik is how long events are collected before sending (default 1 min).
	Aralik time.Duration
	// Client posts to webhooks; Eposta sends mail. Tests replace them.
	Client *http.Client
	Eposta func(eposta.Ayar) interface{ Gonder(eposta.Ileti) error }
	Now    func() time.Time

	mu       sync.Mutex
	bekleyen []Olay
	atilan   int
	uyarildi bool
}

// MaxBekleyen bounds the queue; further events are counted, not kept.
const MaxBekleyen = 1000

// maxSatir is how many events one message lists.
const maxSatir = 20

func (d *Dagitici) log() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.Default()
}

func (d *Dagitici) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// Kaydet is the audit log hook. It never blocks the request.
func (d *Dagitici) Kaydet(r audit.Record) {
	p := d.Policy()
	if !p.Uyari.Etkin() {
		return
	}
	targets := map[string]string{}
	for n, t := range p.Hedefler {
		targets[n] = t.Tur
	}
	var keep []Olay
	for _, o := range Siniflandir(r, targets) {
		if len(p.Uyari.Olaylar) == 0 || slices.Contains(p.Uyari.Olaylar, o.Tur) {
			keep = append(keep, o)
		}
	}
	if len(keep) == 0 {
		return
	}
	d.mu.Lock()
	for _, o := range keep {
		if len(d.bekleyen) < MaxBekleyen {
			d.bekleyen = append(d.bekleyen, o)
		} else {
			d.atilan++
		}
	}
	d.mu.Unlock()
}

// Calis sends collected events every Aralik until ctx ends, then once more.
func (d *Dagitici) Calis(ctx context.Context) {
	every := d.Aralik
	if every == 0 {
		every = time.Minute
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			d.Gonder()
			return
		case <-t.C:
			d.Gonder()
		}
	}
}

// Gonder sends what has been collected, if anything.
func (d *Dagitici) Gonder() error {
	d.mu.Lock()
	olaylar, atilan := d.bekleyen, d.atilan
	d.bekleyen, d.atilan = nil, 0
	d.mu.Unlock()
	if len(olaylar) == 0 {
		return nil
	}
	p := d.Policy()
	if !d.License.Var(lisans.UyariKanallari, d.now()) {
		if !d.uyarildi {
			d.uyarildi = true
			d.log().Warn("sızıntı uyarıları Ekip/Kurumsal lisans gerektirir; gönderilmiyor")
		}
		return nil
	}
	konu, metin := Mesaj(olaylar, atilan)
	var errs []error
	u := p.Uyari
	if len(u.Alicilar) > 0 {
		g := d.Eposta
		if g == nil {
			g = func(a eposta.Ayar) interface{ Gonder(eposta.Ileti) error } { return &eposta.Gonderici{Ayar: a} }
		}
		if err := g(p.Eposta).Gonder(eposta.Ileti{Alicilar: u.Alicilar, Konu: konu, Metin: metin}); err != nil {
			errs = append(errs, fmt.Errorf("e-posta: %w", err))
		}
	}
	if u.SlackWebhookEnv != "" {
		if err := d.post(os.Getenv(u.SlackWebhookEnv), map[string]any{"text": "*" + konu + "*\n" + metin}); err != nil {
			errs = append(errs, fmt.Errorf("Slack: %w", err))
		}
	}
	if u.TeamsWebhookEnv != "" {
		card := map[string]any{"type": "message", "attachments": []any{map[string]any{
			"contentType": "application/vnd.microsoft.card.adaptive",
			"content": map[string]any{"$schema": "http://adaptivecards.io/schemas/adaptive-card.json", "type": "AdaptiveCard", "version": "1.4",
				"body": []any{
					map[string]any{"type": "TextBlock", "text": konu, "weight": "Bolder", "wrap": true},
					map[string]any{"type": "TextBlock", "text": metin, "wrap": true, "fontType": "Monospace"},
				}},
		}}}
		if err := d.post(os.Getenv(u.TeamsWebhookEnv), card); err != nil {
			errs = append(errs, fmt.Errorf("Teams: %w", err))
		}
	}
	err := errors.Join(errs...)
	if err != nil {
		d.log().Error("uyarı gönderilemedi", "olay", len(olaylar), "hata", err)
	}
	return err
}

func (d *Dagitici) post(hook string, body any) error {
	if hook == "" {
		return errors.New("webhook adresi ortam değişkeninde yok")
	}
	u, err := url.Parse(hook)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		// Yerel deneme sunucusu dışında yalnız HTTPS.
		if err != nil || u.Scheme != "http" || !strings.HasPrefix(u.Host, "127.0.0.1:") {
			return errors.New("webhook adresi https:// ile başlamalı")
		}
	}
	b, _ := json.Marshal(body)
	c := d.Client
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := c.Post(hook, "application/json", bytes.NewReader(b))
	if err != nil {
		// Hata metni adresi (gizli belirteç) içerebilir; yalnız türü yazılır.
		var ue *url.Error
		if errors.As(err, &ue) {
			return fmt.Errorf("istek başarısız: %v", ue.Err)
		}
		return errors.New("istek başarısız")
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

var turAdi = map[string]string{Engel: "ENGEL", Acik: "MASKESİZ", Enjeksiyon: "ENJEKSİYON"}

// Mesaj builds the subject and text for a batch of events.
func Mesaj(olaylar []Olay, atilan int) (konu, metin string) {
	say := map[string]int{}
	for _, o := range olaylar {
		say[o.Tur]++
	}
	var parts []string
	for _, t := range []string{Acik, Engel, Enjeksiyon} {
		if say[t] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", say[t], strings.ToLower(turAdi[t])))
		}
	}
	konu = "KVKK Kalkanı uyarısı: " + strings.Join(parts, ", ")
	var b strings.Builder
	for i, o := range olaylar {
		if i == maxSatir {
			fmt.Fprintf(&b, "… ve %d olay daha (panelde Uyarılar)\n", len(olaylar)-maxSatir)
			break
		}
		fmt.Fprintf(&b, "%s  %-10s  %-10s  %s\n", o.Zaman.Local().Format("02.01 15:04:05"), turAdi[o.Tur], o.Hedef, strings.TrimSpace(o.Ayrin))
	}
	if atilan > 0 {
		fmt.Fprintf(&b, "Kuyruk doldu: %d olay daha oldu, listelenmedi.\n", atilan)
	}
	b.WriteString("\nUyarılar değer içermez. Ayrıntı panelde ve denetim kaydında.")
	return konu, b.String()
}
