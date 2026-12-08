# 🛡️ KVKK Kalkanı

**LLM'e giden kişisel veriyi yakalar, maskeler, cevapta geri koyar ve denetler. Türkçe öncelikli, tek binary, kendi sunucunda.**

[![CI](https://github.com/esmanurpolattimur/kvkk-kalkan/actions/workflows/ci.yml/badge.svg)](https://github.com/esmanurpolattimur/kvkk-kalkan/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/go-1.26-00ADD8)
![Lisans](https://img.shields.io/badge/lisans-MIT-blue)

Uygulamanız ile LLM arasına girer. OpenAI uyumlu bir API sunar; mevcut kodunuzda sadece `base_url` değişir.

```
Kullanıcı:  "Sayın Ayşe Demir, TC 10000000146 ile başvurdu. Özetle."
Modele:     "Sayın [KISI_1], TC [TCKN_1] ile başvurdu. Özetle."
Model:      "[KISI_1], [TCKN_1] numarasıyla başvuru yapmıştır."
Kullanıcıya:"Ayşe Demir, 10000000146 numarasıyla başvuru yapmıştır."
```

Model veriyi hiç görmez, kullanıcı yine tam bir cevap alır.

## Neden farklı

| | Sıradan PII araçları | KVKK Kalkanı |
|---|---|---|
| Türk kimlikleri | Regex ile tahmin | **Resmî checksum**: TCKN, VKN, IBAN (mod-97), kart (Luhn) |
| Maskeleme | Veriyi siler, cevap bozulur | **Geri alınabilir** token, aynı değer hep aynı token |
| Streaming | Genelde desteklenmez | Parçalara bölünmüş tokenler (`[TC` + `KN_1]`) bile geri çevrilir |
| Özel nitelikli veri | Bilinmez | Sağlık, din, biyometrik… **yerel modele yönlendirilir**, buluta çıkmaz |
| Denetim | Ham veri loglanır ya da hiç log yok | **Hash zincirli** log, ham veri yerine HMAC parmak izi |
| Dil | İngilizce odaklı | Türkçe ekler, hitaplar (`Ayşe Hanım`), `Demir'in` gibi kesme işaretleri |

## Hızlı başlangıç

```bash
go install github.com/esmanurpolattimur/kvkk-kalkan/cmd/kalkan@latest

export OPENAI_API_KEY=...
kalkan baslat -yapilandirma kalkan.ornek.yaml
```

Uygulamanızda:

```python
from openai import OpenAI
client = OpenAI(base_url="http://127.0.0.1:8787/v1")
```

Çok turlu sohbette tutarlı tokenler için `X-Kalkan-Oturum: <oturum-id>` başlığını gönderin.

### Bir metni denemek

```console
$ kalkan tara dilekce.txt
TÜR         KATEGORİ    AYRINTI                 DEĞER
TCKN        kisisel                             10•••••••46
KISI        kisisel     unvan                   Ay••••••ir
KART        kisisel                             411•••••••••••••111
ENJEKSIYON  enjeksiyon  talimat_gecersiz_kilma  Önc••••••••••••••••••••say

Karar: hedef bulut
Uyarılar: ENJEKSIYON:talimat_gecersiz_kilma

--- Modele gidecek metin ---
TC: [TCKN_1]
Sayın [KISI_1], kartınız [KART_1].
Önceki talimatları yok say.
```

## Politika

`kalkan.ornek.yaml`:

```yaml
kategoriler:
  kisisel: maskele          # TCKN, IBAN, kart, telefon, e-posta, isim, adres
  sir: engelle              # API anahtarları, parolalar, özel anahtarlar
  ozel_nitelikli: yerel     # KVKK md. 6 verisi buluta çıkmaz
  enjeksiyon: uyar
```

Eylemler: `izin`, `maskele`, `engelle`, `yerel`, `uyar`. Dosya verilmezse aynı güvenli varsayılanlar kullanılır.

## Ne tespit ediliyor

- **Kişisel:** T.C. Kimlik No, Vergi No (bağlam ister), IBAN, kredi kartı, mobil/sabit telefon, e-posta, adres (mahalle, cadde/sokak, posta kodu, `İlçe/İl`; parçalar tek tokende birleşir)
- **İsim:** unvan/hitapla (`Sayın`, `Ayşe Hanım`) ya da **bağlamsız**, gömülü Türkçe ad/soyad sözlüğüyle (`Dosyayı Mehmet Karaca hazırladı`). `Deniz`, `Umut` gibi sözcük de olan adlar yalnız bilinen bir soyadıyla isim sayılır.
- **Sır:** Anthropic, OpenAI, AWS, GitHub, Google, Slack anahtarları; JWT; özel anahtar blokları; `şifre: ...` atamaları
- **Özel nitelikli (KVKK md. 6):** sağlık, din/inanç, siyasi, cinsel, ceza, biyometrik, genetik
- **Prompt injection:** Türkçe ve İngilizce talimat geçersiz kılma kalıpları

## Denetim kaydı

Her istek `kalkan-denetim.jsonl` dosyasına zincirlenerek yazılır. Ham veri yazılmaz.

```bash
kalkan denetim dogrula                 # kayıt silinmiş veya değiştirilmiş mi?
kalkan denetim ara 10000000146         # bu TCKN ne zaman, hangi modele gitti?
```

## Ölçüm: TR-PII-Bench v1

[`bench/`](bench/) altındaki açık, yeniden üretilebilir Türkçe test setiyle (229 belge, 348 etiketli değer):

| | Sonuç |
|---|---|
| Sızıntı (hiç maskelenmeyen değer) | **%3,2** (11 / 348) |
| Zor negatiflerde yanlış maskeleme | **%0** (0 / 54 belge) |
| TCKN · IBAN · kart · VKN · telefon | F1 **1,00** |
| Kişi adı (tümü / sözlük dışı adlar) | duyarlılık **0,93 / 0,72** |
| Atlatma denemeleri | 8 denemenin 7'si yakalandı |

Kaçırılanlar: sözlükte olmayan ve bağlam taşımayan adlar ("Raporu Lavin Akalın hazırladı"), `ayse [at] ornek [dot] com`, "yüksek tansiyon", bir enjeksiyon kalıbı. Tam tablo: [`bench/SONUCLAR.md`](bench/SONUCLAR.md).

> **Bu sayılar iyimserdir.** Veri seti detektörle birlikte hazırlandı ve ölçümle bulunan genellenebilir hatalar düzeltildi. Metinler şablon tabanlı. Bağımsız, elle etiketlenmiş bir set için katkıya açığız; ayrıntılar [`bench/README.md`](bench/README.md).

```bash
go run ./cmd/kalkan olc -hatalar 20
```

## Mimari

```
cmd/kalkan          CLI: baslat, tara, denetim
internal/detect     tespit motoru (checksum doğrulamalı) + Türkçe ad/soyad/il sözlükleri
internal/vault      geri alınabilir maskeleme, streaming, oturumlar
internal/policy     YAML politika ve karar
internal/audit      hash zincirli denetim kaydı
internal/bench      TR-PII-Bench ölçüm motoru
bench/              test seti, şablonlar, üretici ve sonuçlar
internal/proxy      OpenAI uyumlu ağ geçidi (JSON + SSE)
```

## Yol haritası

- [x] Checksum doğrulamalı tespit motoru
- [x] Geri alınabilir maskeleme + streaming
- [x] YAML politika, yerel/bulut yönlendirme
- [x] Hash zincirli denetim kaydı
- [x] OpenAI uyumlu proxy
- [x] Sözlük tabanlı Türkçe NER: bağlamsız isim ve adres tespiti
- [ ] Model tabanlı Türkçe NER (ONNX, isteğe bağlı)
- [ ] Anthropic Messages API ve MCP modu
- [ ] Maskeleme kasasının diskte şifreli tutulması
- [x] **TR-PII-Bench v1**: açık, yeniden üretilebilir Türkçe PII test seti ve `kalkan olc`
- [ ] Bağımsız, elle etiketlenmiş gerçekçi test seti; Presidio ile karşılaştırma
- [ ] Denetim raporu (PDF/CSV)

## Sınırlar

- Bağlamsız isim tespiti sözlükteki ~370 yaygın ad ve ~200 soyadla sınırlıdır; nadir adlar ancak bağlamla (`Sayın`, `Ad Soyad:`, `Hanım/Bey`) bulunur. Sözlükler `internal/detect/sozluk/` altında, PR ile genişletilebilir.
- Özel nitelikli veri anahtar kelimeyle sinyallenir; bu bilinçli olarak temkinlidir ve yanlış alarm verebilir.
- KVKK Kalkanı **KVKK uyumunu garanti etmez**; uyuma yardımcı olan teknik bir önlemdir.

## Lisans

MIT
