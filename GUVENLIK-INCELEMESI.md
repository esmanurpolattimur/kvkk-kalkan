# Bağımsız güvenlik incelemesi: kapsam belgesi

Bu belge, KVKK Kalkanı'nı satışa çıkmadan önce inceleyecek dış güvenlik ekibine verilmek için yazıldı. Teklif istemek ve çalışmayı başlatmak için yeterli bilgiyi içerir.

## 1. Ürün

KVKK Kalkanı, uygulamalarla yapay zekâ modelleri (OpenAI, Anthropic, yerel modeller) arasına giren açık kaynak bir ağ geçididir. İstekteki kişisel veriyi (TCKN, IBAN, ad soyad…) `[TCKN_1]` gibi etiketlerle değiştirir, modelin cevabında etiketleri geri koyar ve her isteği HMAC zincirli bir denetim kaydına yazar. Go ile yazılmış tek bir ikilidir; müşterinin kendi altyapısında çalışır.

- Kaynak: https://github.com/esmanurpolattimur/kvkk-kalkan (MIT)
- İncelenecek sürüm: `[SÜRÜM ETİKETİ / COMMIT]`
- Dil ve boyut: Go 1.26, tek dış bağımlılık `gopkg.in/yaml.v3`, test dışı yaklaşık 9.400 satır

## 2. Kapsam

| Bileşen | Kod | Saldırı yüzeyi |
|---|---|---|
| Ağ geçidi (OpenAI ve Anthropic uyumlu) | `internal/proxy` | `/v1/chat/completions`, `/v1/messages`, `/v1/embeddings`, streaming; `X-Kalkan-Anahtar`, `X-Kalkan-Oturum` |
| Tespit ve maskeleme | `internal/detect`, `internal/ner`, `internal/vault` | Atlatma (kodlama, bölme, Unicode), yanlış eşleşme |
| Araç çağrısı geri çözme | `internal/proxy`, `internal/mcpwrap` | Dolaylı prompt injection ile veri sızdırma |
| MCP sarmalayıcı | `internal/mcpwrap` | JSON-RPC toplu mesaj, hata ve bildirim yolları, `tools/list` |
| Şifreli kasa | `internal/vault`, `internal/anahtar` | AES-256-GCM, parola türetme, oturum yalıtımı |
| Denetim kaydı | `internal/audit` | HMAC zinciri, sondan silme, yarım satır |
| Web paneli | `internal/panel` | Basic Auth, CSRF, Host denetimi, TLS zorunluluğu, hız sınırı |
| Lisans | `internal/lisans` | Ed25519 imza doğrulama |
| Dağıtım | `Dockerfile`, `compose.yaml`, `.github/workflows`, `.goreleaser.yaml` | Konteyner sıkılaştırma, tedarik zinciri, imzalı sürüm |

Kapsam dışı: `docs/` altındaki statik site, üçüncü taraf model sağlayıcılarının kendisi, hizmet dışı bırakma (yük testi ayrıca konuşulabilir).

## 3. Tehdit modeli

Saldırgan türleri:

1. **Aynı ağ geçidini kullanan başka bir istemci:** başka bir kullanıcının maskelenmiş değerini geri almaya çalışır.
2. **Modelin okuduğu içeriği kontrol eden biri** (web sayfası, e-posta, belge, MCP sunucusu): modeli araç çağrısıyla gerçek değeri dışarı yollamaya yönlendirir.
3. **Kötü niyetli ya da ele geçirilmiş MCP sunucusu:** maskelemeyi atlatan mesaj biçimleri ya da zehirli araç açıklamaları gönderir.
4. **Ağdaki saldırgan:** panele ya da ağ geçidine yetkisiz erişir.
5. **Sunucuya dosya erişimi olan iç kişi:** denetim kaydını iz bırakmadan değiştirir ya da kasa içeriğini okur.

Korunması gereken varlıklar: kişisel verinin modele ulaşmaması, token↔değer eşleşmesinin gizliliği, denetim kaydının bütünlüğü, API anahtarları.

## 4. Önceki iç denetim

19 Aralık 2026'daki iç denetimde 24 bulgu (2 P0, 7 P1, 9 P2, 6 P3) çıktı; hepsi kapatıldı ve çoğu için saldırı testi eklendi. İnceleyen ekibin bu düzeltmelerin yeterliliğini özellikle sınaması isteniyor:

| ID | Konu | Test |
|---|---|---|
| KK-01 | Oturum yalıtımı istemci kontrollüydü | `internal/proxy/p0_test.go` |
| KK-02 | Araç argümanları koşulsuz geri çözülüyordu | `internal/proxy/p0_test.go` |
| KK-03, KK-12 | MCP atlatmaları, `tools/list` taranmıyordu | `internal/mcpwrap/mcpwrap_test.go` |
| KK-04 | `/v1` uçlarında kimlik doğrulama yoktu | `internal/proxy/p1_test.go` |
| KK-05, KK-10, KK-11 | Denetim zinciri anahtarsızdı; yazılamayan kayıt; fsync | `internal/audit`, `internal/proxy/p2_test.go` |
| KK-08 | Yanıt boyutu sınırsızdı | `internal/proxy/p1_test.go` |
| KK-13, KK-14 | Görsel/PDF/ses; taranmayan OpenAI uçları | `internal/proxy/p2_test.go` |
| KK-15 | Base64 ve çok dilli enjeksiyon | `internal/detect/detect_test.go` |
| KK-16 | Tedarik zinciri | `.github/workflows` |
| KK-18 | Panelde TLS'siz parola, kilit | `internal/panel/panel_test.go` |

Bilinen sınırlar (bulgu değil, belgelenmiş): tespit kural ve küçük model tabanlıdır, her kişisel veriyi yakalamaz (bağımsız sette kişi adı duyarlılığı `bench/SONUCLAR.md`'de); prompt injection tespiti yalnız uyarı içindir.

## 5. Beklenen çalışma

- Kaynak kod incelemesi (white-box) ve çalışan ağ geçidine karşı test
- Ölçüt: OWASP ASVS 4.0 düzey 2'nin uygulanabilir bölümleri ve OWASP LLM Top 10 (özellikle LLM01 prompt injection, LLM02 hassas bilgi ifşası, LLM06 aşırı yetki)
- Süre tahmini: `[GÜN, ör. 5–8 adam/gün]`

## 6. Test ortamı

Ekip kendi makinesinde kurar; gerçek API anahtarı gerekmez. Sahte bir model sunucusu `cmd/kalkan/main_test.go` içindeki `fakeModel` örneğiyle kolayca yazılır.

```bash
go install github.com/esmanurpolattimur/kvkk-kalkan/cmd/kalkan@[SÜRÜM]
KALKAN_PAROLA='en az 12 karakterlik parola' kalkan baslat -yapilandirma kalkan.yaml
go test -race ./...    # mevcut saldırı testleri
```

Gerçek kişisel veri kullanılmamalı; geçerli ama uydurma değerler: TCKN `10000000146`, IBAN `TR330006100519786457841326`.

## 7. Teslimatlar

1. Bulgu raporu: her bulgu için önem (CVSS 3.1), etki, yeniden üretme adımları, öneri
2. Yönetici özeti
3. Düzeltmelerden sonra yeniden test ve kapanış yazısı (yayınlanabilir özet dahil)

## 8. İletişim ve kurallar

- İletişim: polattimuresmanur@gmail.com
- Bulgular rapor teslim edilip düzeltilene kadar gizli tutulur; bildirim kuralları `SECURITY.md`'deki gibidir.
- Çalışma, taraflar arasında imzalanacak gizlilik sözleşmesi ve hizmet sözleşmesiyle yürütülür.
