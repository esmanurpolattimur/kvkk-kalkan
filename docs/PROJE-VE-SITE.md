# KVKK Kalkanı: proje ve tanıtım sitesi

*Son güncelleme: 19 Aralık 2026 · sürüm v0.9.0*

Bu belge KVKK Kalkanı'nın ne olduğunu, nasıl çalıştığını, nasıl ölçüldüğünü, nasıl satılacağını ve tanıtım sitesinin nasıl kurulduğunu tek yerde anlatır. Kurulum komutlarının ayrıntısı için [README](../README.md), ölçüm tabloları için [`bench/SONUCLAR.md`](../bench/SONUCLAR.md) kaynak alınmalıdır.

---

## 1. Kısaca

KVKK Kalkanı, bir uygulama ile ChatGPT, Claude ya da yerel bir dil modeli arasına giren açık kaynak bir **güvenlik ağ geçididir**.

- İstekteki kişisel veriyi (TC kimlik, IBAN, ad soyad, telefon, adres…) yakalar.
- Bu değerleri `[KISI_1]`, `[TCKN_1]` gibi etiketlerle değiştirip modele öyle gönderir.
- Modelin cevabındaki etiketleri gerçek değerlerle geri değiştirir.
- Her isteği değiştirilemez bir denetim kaydına yazar.

Sonuçta model kişisel veriyi hiç görmez, kullanıcı ise eksiksiz bir cevap alır.

| | |
|---|---|
| Depo | [github.com/esmanurpolattimur/kvkk-kalkan](https://github.com/esmanurpolattimur/kvkk-kalkan) |
| Lisans | MIT (Topluluk sürümü, ticari kullanım dahil) |
| Dil | Go 1.26, tek dış bağımlılık `gopkg.in/yaml.v3` |
| Dağıtım | Windows, macOS, Linux (amd64 ve arm64) için tek dosya; Docker imajı |
| Son sürüm | v0.9.0 |

---

## 2. Çözdüğü sorun

Şirketler yapay zekâ araçlarını müşteri yazışmalarında, destek kayıtlarında, sözleşmelerde ve kodda kullanıyor. Bu metinler kişisel veri içeriyor. Bulut modeline gönderilen her istek, KVKK açısından kişisel verinin **yurt dışına aktarılması** anlamına gelebilir. Sağlık, din, ceza kaydı gibi **özel nitelikli veriler** (KVKK md. 6) için risk daha da yüksek.

Mevcut araçların Türkçe için üç eksiği var:

1. **Türk kimliklerini tanımıyorlar.** Microsoft Presidio gibi yaygın araçlarda TCKN ve VKN tanıyıcısı yok. Rastgele 11 haneli sayıları kimlik sanıyor ya da gerçek kimlikleri kaçırıyorlar.
2. **Türkçe dilbilgisini bilmiyorlar.** "Demir'in", "Ayşe Hanım", "Ali'ye" gibi ekli ve hitaplı adlarda sınırı yanlış çiziyorlar. Büyük harfle başlayan her kelimeyi kişi sanıyorlar.
3. **Veriyi silip cevabı bozuyorlar.** Maskelenen değer geri konmadığı için model "[REDACTED] adına iade" gibi işe yaramaz cevaplar üretiyor.

KVKK Kalkanı bu üç noktayı hedef alıyor.

---

## 3. Nasıl çalışır

```
Uygulama ──istek──▶ KVKK Kalkanı ──maskeli istek──▶ Model (bulut ya da yerel)
   ▲                  │  1. tespit                        │
   │                  │  2. politika kararı               │
   │                  │  3. maskele / yönlendir / engelle │
   │                  │  4. denetim kaydı                 │
   └──gerçek cevap────┘◀───────maskeli cevap──────────────┘
                       5. etiketleri geri koy
```

Örnek:

| Aşama | Metin |
|---|---|
| Kullanıcı yazar | Sayın Ayşe Demir, TC 10000000146, IBAN TR33… iadeyi onaylayın. |
| Model görür | Sayın `[KISI_1]`, TC `[TCKN_1]`, IBAN `[IBAN_1]` iadeyi onaylayın. |
| Model yazar | `[KISI_1]` adına `[IBAN_1]` hesabına iade onaylandı. |
| Kullanıcıya döner | Ayşe Demir adına TR33… hesabına iade onaylandı. |

Uygulamanın kodunda yalnızca API adresi değişir; Kalkan OpenAI ve Anthropic API'lerini aynı biçimde konuşur.

---

## 4. Bileşenler

### 4.1 Tespit motoru (`internal/detect`)

| Tür | Nasıl doğrulanır |
|---|---|
| TC kimlik no | Resmî kontrol basamakları (10. ve 11. hane) |
| Vergi kimlik no | Resmî algoritma, bağlam ister ("Vergi No") |
| IBAN | ISO 13616 mod-97 |
| Kredi kartı | Luhn algoritması |
| Telefon | Türk mobil ve sabit hat biçimleri |
| E-posta | Biçim; `[at]`, boşluklu yazım gibi gizlemeler de |
| Adres | Mahalle, cadde/sokak, posta kodu, `İlçe/İl`; parçalar tek etikette birleşir |
| Kişi adı | Hitap ve unvan (`Sayın`, `Hanım/Bey`), gömülü ad/soyad sözlüğü ve gömülü istatistiksel model |
| Sır | Anthropic, OpenAI, AWS, GitHub, Google, Slack anahtarları; JWT; özel anahtar blokları; `şifre: …` |
| Özel nitelikli veri | Sağlık, din, siyasi görüş, cinsel yaşam, ceza, biyometrik, genetik (belge düzeyinde sinyal) |
| Prompt injection | Türkçe ve İngilizce talimat geçersiz kılma, sistem istemi sızdırma, dolaylı talimat, rol yapma |

Önemli tasarım kararları:

- **Checksum'dan geçmeyen sayı maskelenmez.** Sipariş numarası, ISBN, fatura no gibi 11 haneli sayılar yanlış alarm üretmez.
- **Sözcük olan adlar** ("Deniz", "Umut") yalnız bilinen bir soyadıyla birlikte kişi sayılır. "Deniz kenarı" maskelenmez.
- **Kişi adı modeli** saf Go ile yazılmış küçük bir algılayıcıdır (52 KB, ikili dosyaya gömülü). İnternet, GPU ya da ek çalışma zamanı gerektirmez.
- **Hız:** regex'lerin hangi harfle başlayabileceği ve hangi sabit parçayı içermek zorunda olduğu önceden çıkarılır. 1 MB karışık içerik 0,74 saniyede taranır; tipik bir istek milisaniyenin altında.

### 4.2 Geri alınabilir maskeleme ve kasa (`internal/vault`)

- Aynı değer aynı oturumda hep aynı etiketi alır. Model "`[KISI_1]` ile `[KISI_2]`" arasındaki ilişkiyi korur.
- Akış (streaming) cevaplarında parçalara bölünmüş etiketler (`[TC` + `KN_1]`) birleştirilip geri çevrilir.
- Etiket ↔ değer eşleşmesi varsayılan olarak **yalnız bellekte** tutulur. İstenirse diske **AES-256-GCM** ile şifreli yazılır; anahtarı silmek tüm kopyaları okunamaz yapar (kripto-imha).

### 4.3 Politika (`internal/policy`)

Her veri kategorisi için bir eylem seçilir:

```yaml
kategoriler:
  kisisel: maskele          # TCKN, IBAN, kart, telefon, e-posta, isim, adres
  sir: engelle              # API anahtarları, parolalar
  ozel_nitelikli: yerel     # KVKK md. 6 verisi buluta çıkmaz
  enjeksiyon: uyar
```

Eylemler: `izin`, `maskele`, `engelle`, `yerel`, `uyar`. Politika panelden yeniden başlatmadan değiştirilebilir ve her değişiklik denetim kaydına işlenir.

### 4.4 Yerel modele yönlendirme

Özel nitelikli veri içeren istek buluta gönderilmez; Ollama, vLLM gibi şirket içindeki bir modele yönlendirilir. Yerel hedef tanımlı değilse istek engellenir.

### 4.5 Denetim kaydı ve rapor (`internal/audit`)

- Her istek, bir önceki satırın hash'ini taşıyan bir satır olarak `kalkan-denetim.jsonl` dosyasına yazılır. Bir satır silinir ya da değiştirilirse zincir kırılır ve `kalkan denetim dogrula` bunu gösterir.
- Ham kişisel veri yazılmaz; yalnız **HMAC parmak izi** saklanır. `kalkan denetim ara 10000000146` komutu bu değerin ne zaman hangi modele gittiğini bulur, ama kayıttan değer geri okunamaz.
- `kalkan denetim rapor` Markdown, HTML (yazdır → PDF) ve CSV rapor üretir. Raporda zincir durumu, veri türü başına maskelenen / engellenen / yerele ve buluta giden sayılar, enjeksiyon uyarıları ve günlük döküm bulunur.

### 4.6 Web paneli (`internal/panel`)

Program çalışınca `http://127.0.0.1:8787/panel/` adresinde açılır. Ayrı kurulum gerektirmez; dosyalar programın içine gömülüdür.

| Sayfa | İçerik |
|---|---|
| Genel bakış | Zaman aralığı seçimi (4 saat → tümü), istek ve bulunan veri grafikleri, veri türleri, hedefler, kayıt zinciri durumu, son istekler, süzülebilir uyarılar, 4 adımlı kurulum rehberi |
| Metin dene | Yazılan metin ile modelin göreceği maskeli metni yan yana gösterir; her bulgu için gerekçe ("Kontrol basamakları geçerli") |
| Politika | Veri türüne göre eylem seçimi, hazır ayarlar, yönlendirme ve hedef listesi |
| Denetim raporu | Dönem seçip rapor indirme |

Güvenlik:

- Sıkı içerik güvenlik politikası (CSP): dış kaynak yok, satır içi stil yok.
- Yalnız aynı bilgisayardan erişim, ya da `KALKAN_PANEL_PAROLA` ile HTTP Basic kimlik doğrulama.
- Üst çubukta lisans durumu görünür (Topluluk / Ekip / "N gün kaldı").

Panelin görünümü tanıtım sitesiyle aynı tasarım dilindedir (bkz. bölüm 9.2).

### 4.7 Claude Code ve MCP (`internal/proxy`, `internal/mcpwrap`)

- Anthropic Messages API desteği sayesinde Claude Code doğrudan Kalkan üzerinden çalışır; araç çağrıları ve akış dahil.
- `kalkan mcp-sar` bir MCP sunucusunu sarmalar: aracın döndürdüğü sonuçtaki kişisel veriyi maskeler, modelin araca gönderdiği argümanlardaki etiketleri gerçek değere çevirir. Böylece model müşterinin kim olduğunu bilmeden e-postayı doğru kişiye gönderebilir.
- Araç çıktılarına gizlenmiş talimatlar (dolaylı prompt injection) işaretlenir.

### 4.8 Taşınabilir kullanım ve Docker (`internal/anahtar`)

- Klasör USB belleğe alınıp taşınabilir. `KALKAN_PAROLA` verilirse anahtarlar paroladan **PBKDF2** ile türetilir ve diske yazılmaz.
- Docker imajı root olmayan kullanıcıyla, salt okunur dosya sistemiyle çalışır: `docker compose up -d`.

### 4.9 Lisans (`internal/lisans`, `cmd/kalkan-lisans`)

- Topluluk sürümü lisans istemez.
- Ekip ve Kurumsal müşterilere imzalı bir `kalkan.lisans` dosyası gönderilir. Dosya **Ed25519** ile imzalıdır; program imzayı içine gömülü açık anahtarla **internete bağlanmadan** doğrular.
- Dosyada şirket adı, paket, ağ geçidi sayısı ve bitiş tarihi yazar. Tek harfi değişen dosya reddedilir.
- Süre dolarsa ücretli özellikler kapanır, **koruma hiç durmaz**. Bitişe 30 gün kala program ve panel uyarır.
- Lisans dosyalarını yalnız satıcı, kendi bilgisayarındaki özel anahtarla `kalkan-lisans imzala` komutuyla üretir. Özel anahtar repoda değildir ve dağıtılmaz.

---

## 5. Kriptografi özeti

| Amaç | Yöntem |
|---|---|
| Kasa şifreleme | AES-256-GCM, her yazımda rastgele nonce |
| Paroladan anahtar | PBKDF2 |
| Denetim kaydı bütünlüğü | Hash zinciri |
| Kayıtta değer yerine iz | HMAC |
| Lisans | Ed25519 imza, çevrimdışı doğrulama |
| Kimlik doğrulama | TCKN, VKN algoritmaları; IBAN mod-97; kart Luhn |

---

## 6. Ölçümler

Tüm setler ve ölçüm kodu açıktır (`bench/`). Çalıştırma: `go run ./cmd/kalkan olc`.

### 6.1 Kendi setlerimiz

| Set | İçerik | Sızıntı | Zor negatifte yanlış alarm |
|---|---|---:|---:|
| TR-PII-Bench v1 | 229 şablon belge, 348 değer | %2,3 | 0 / 54 |
| TR-Gerçekçi v1 | 74 elle yazılmış karma metin (e-posta, sohbet, CRM, JSON, log, kod) | %2,1 | 0 / 42 |
| TR-NER-Elle v1 | 50 elle yazılmış cümle, 58 kişi adı | — | — |
| TR-PI v0.1 | 269 Türkçe prompt injection örneği | sınama yarısında kesinlik 1,00, duyarlılık 0,64 | %0 |

**Bu sayılar iyimserdir:** setler detektörle birlikte aynı ekipte hazırlandı.

### 6.2 Presidio ile karşılaştırma

Aynı setler, aynı puanlama, Kalkan v0.3.0 setleri görmeden ölçüldü:

| Set | Kalkan sızıntı | Presidio sızıntı | Kalkan yanlış alarm | Presidio yanlış alarm |
|---|---:|---:|---:|---:|
| TR-Gerçekçi v1 | %12,8 | %24,1 | 3 / 42 | 27 / 42 |
| TR-PII-Bench v1 | %2,6 | %21,8 | 0 / 54 | 25 / 54 |

### 6.3 Dış setler (bizim hazırlamadığımız)

| Set | İçerik | Sızıntı | Öne çıkan |
|---|---|---:|---|
| turkish-wikiNER test | Gerçek Vikipedi cümleleri, 654 kişi adı | %82,0 | Kişi adı duyarlılığı 0,18 |
| neonredact-tr (1000 belge) | Başka ekibin sentetik iş belgeleri, 2010 değer | %13,8 | TCKN, IBAN, kart, e-posta, telefonun tamamı bulundu; kişi adı 0,92 |

Vikipedi seti gerçek bir zayıflığı gösterir: tek kelimelik ve yabancı adlar bulunmuyor. neonredact-tr'deki kayıpların çoğu setin kendisinden kaynaklanır (VKN'lerin yalnız 11/83'ü geçerli, tek başına il adları adres sayılmış).

---

## 7. Kurulum ve kullanım

```bash
# 1. Programı indir: github.com/esmanurpolattimur/kvkk-kalkan/releases/latest
# 2. Çalıştır
kalkan baslat -yapilandirma kalkan.ornek.yaml
# 3. Uygulamada API adresini değiştir
#    OpenAI uyumlu:  base_url="http://127.0.0.1:8787/v1"
#    Claude Code:    ANTHROPIC_BASE_URL=http://127.0.0.1:8787 claude
# 4. Paneli aç
#    http://127.0.0.1:8787/panel/
```

Diğer komutlar:

| Komut | Ne yapar |
|---|---|
| `kalkan tara` | Bir metni tarar, modelin göreceğini gösterir |
| `kalkan mcp-sar` | Bir MCP sunucusunu sarmalar |
| `kalkan denetim dogrula / ara / rapor` | Denetim kaydı işlemleri |
| `kalkan kasa durum / sil / imha` | Şifreli kasa işlemleri |
| `kalkan olc` | Test setlerinde ölçüm |
| `kalkan lisans` | Lisans durumunu gösterir |

---

## 8. Mimari

```
cmd/kalkan          CLI: baslat, tara, mcp-sar, kasa, denetim, olc, lisans
cmd/kalkan-lisans   lisans üretme aracı (yalnız satıcı kullanır, dağıtılmaz)
internal/detect     tespit motoru + Türkçe ad/soyad/il sözlükleri
internal/ner        gömülü istatistiksel ad tanıyıcı
internal/vault      geri alınabilir maskeleme, streaming, şifreli kasa
internal/policy     YAML politika ve karar
internal/audit      hash zincirli denetim kaydı ve rapor
internal/proxy      OpenAI ve Anthropic uyumlu ağ geçidi (JSON + SSE)
internal/mcpwrap    MCP sarmalayıcı (stdio JSON-RPC)
internal/panel      gömülü web paneli (/panel/)
internal/anahtar    paroladan anahtar türetme (PBKDF2)
internal/lisans     Ed25519 imzalı lisans dosyası
internal/bench      ölçüm motoru
bench/              test setleri, üreticiler, sonuçlar
docs/               README görselleri ve tanıtım sitesi (index.html)
```

Sürekli entegrasyon (GitHub Actions) her gönderimde şunları yapar:

- Ubuntu ve Windows'ta `go vet` ve yarış denetimli testler.
- Test setlerinin yeniden üretilebilirliğini doğrular.
- Bütün setlerde ölçümü çalıştırıp sonucu özete yazar.
- GoReleaser yapılandırmasını dener.
- Docker imajını derler.

---

## 9. Tanıtım sitesi

### 9.1 Amaç ve durum

Site, ürünü yöneticilere ve geliştiricilere tek sayfada anlatır: ne yaptığını, nasıl ölçüldüğünü, ne kadara mal olduğunu.

| | |
|---|---|
| Kaynak tasarım | Design tuvalindeki `SiteBlueprint` çalışma alanı |
| Tek sayfalık sürüm | claude.ai üzerinde özel bir sayfa (yalnız sahibi görebilir) |
| Repodaki kopya | `docs/index.html` |
| Yayın | **Şu an yayında değil.** GitHub Pages 18 Aralık'ta açıldı, bazı düğmeler çalışmadığı için kapatıldı. Düğmeler sonradan düzeltildi; yeniden yayına almak sahibinin kararına bağlı. |

### 9.2 Tasarım dili ("blueprint")

Bir siber güvenlik açılış sayfası referans alınarak teknik çizim havasında tasarlandı.

| Öğe | Seçim |
|---|---|
| Zemin | Açık kâğıt grisi `#F6F6F4`, ince nokta deseni |
| Çerçeveler | Kesikli gri kenarlık, köşelerde turuncu açı işaretleri |
| Vurgu rengi | Turuncu `#FF5A1F` |
| Koyu bölümler | `#111111` üstünde soluk nokta deseni |
| Yazı | Başlıklar ve gövde **Inter Tight**; etiketler, kod, sayılar **JetBrains Mono** |
| Başlıklar | Büyük harf, sıkı harf aralığı; ikinci satır gri ("Türkçe metinde / ölçüldü, yayınlandı") |
| Küçük başlıklar | `// gözden kaçan veri` gibi kod yorumu biçiminde |
| Çizimler | İzometrik, yarım ton (halftone) noktalı katmanlar; ortada turuncu kalkan |
| Köşeler | Yuvarlatma yok |

Web paneli de aynı renklere, kesikli çerçevelere ve köşe işaretlerine geçirildi. Böylece siteden indirip açan kişi aynı ürünü görür.

### 9.3 Bölümler (yukarıdan aşağı)

1. **Üst çubuk:** "Kalkan." logosu; Ana sayfa, Nasıl çalışır, Ölçümler, Fiyatlar, Belgeler bağlantıları; "Ücretsiz indir" düğmesi.
2. **Giriş:**
   - Sürüm rozeti: `// v0.9.0 · açık kaynak · Türkçe öncelikli`.
   - Başlık: "Kişisel veri yapay zekâya ulaşmadan maskelenir".
   - Kısa açıklama, "Ücretsiz indir" düğmesi ve `docker compose up -d` kutusu.
   - Altında izometrik çizim: ortadaki kalkan katmanının çevresinde altı parça (Tespit, Politika, Denetim kaydı, Şifreli kasa, Web paneli, MCP ve Claude Code).
3. **Ölçümler:** dört kart.
   - `<1 ms` tarama süresi (kadran çizimi).
   - %12,8 gözden kaçan veri, Presidio %24,1 (çubuklar).
   - "1 dosya": kurulum yok, USB'de taşınır.
   - 3/42 yanlış alarm, Presidio 27/42.
4. **Nasıl çalışır** (koyu bölüm): solda altı katman sekmesi, sağda seçilen katmanın çizimi, açıklaması, örnek kodu ve README'ye giden düğmesi.
   - Kişisel veri tespiti
   - Geri alınabilir maskeleme
   - Yerel modele yönlendirme
   - Değiştirilemez denetim kaydı
   - Web paneli
   - Taşınabilir ve Docker
5. **Web paneli:** "Web paneli / programın içinde". Panelin gerçek ekran görüntüleri: büyük Genel bakış, altında Metin dene ve Politika.
6. **Türkçe için tasarlandı:** dört kartlı akordeon; tıklanan kart açılır, diğerleri dikey şeride döner.
   - Türk kimlikleri
   - Türkçe ekler
   - Ajanlar ve araçlar (MCP)
   - Size göre politika
7. **Daha güçlü bir yaklaşım:** üç sütun ("Önce maskele", "Hızlı ve görünmez", "Açık kanıt"), her biri izometrik katman çizimiyle.
8. **Fiyatlar:** "Koruma ücretsiz / yönetim ücretli"; üç paket (bölüm 10). Altında not: fiyatlar KDV hariç ve TL; Ekip 14 gün ücretsiz denenir, kredi kartı gerekmez; fiyat kullanıcı başı değil ağ geçidi başıdır.
9. **Karşılaştırma tablosu:** dört grup (Koruma, Kurulum, Denetim, Ekip ve destek), 18 özellik, üç paket sütunu.
10. **Sık sorulan sorular:** altı soru, açılıp kapanır.
    - Topluluk gerçekten ücretsiz mi?
    - Verilerimiz size gelir mi?
    - KVKK uyumunu sağlar mı?
    - Hangi modellerle çalışır?
    - Anahtarlar nerede saklanır?
    - Gecikme ne kadar?
11. **Kapanış çağrısı** (koyu): "İlk maskelenen veriyi beş dakikada görün", "Ücretsiz indir" ve "Satışla görüşün" düğmeleri, yanında örnek terminal çıktısı.
12. **Alt bilgi:** "KVKK uyumunu garanti etmez; uyuma yardımcı olan teknik bir önlemdir" uyarısı ve üç bağlantı sütunu (Ürün, Belgeler, Yasal).

### 9.4 Bağlantılar

Sitedeki her düğme gerçek bir bağlantıdır; 24 hedefin tamamı tek tek denendi.

| Düğme | Hedef |
|---|---|
| Ücretsiz indir | GitHub son sürüm sayfası |
| Belgeler, katman ve kart düğmeleri | README'deki ilgili başlık (ör. `#politika`, `#web-paneli`) |
| Ekip → "14 gün ücretsiz dene" | GitHub'da "Ekip sürümü denemesi" başlıklı yeni konu |
| Kurumsal ve kapanış → "Satışla görüşün" | GitHub'da "Kurumsal görüşme" başlıklı yeni konu |
| Alt bilgi | Sürüm notları, hızlı başlangıç, Docker, MCP, sınırlar, şifreleme, MIT lisansı |

Satış ve deneme talepleri şimdilik GitHub konuları üzerinden geliyor. Şirket e-postası ya da form kurulunca bu iki bağlantı değiştirilmeli.

### 9.5 Teknik yapı

- Tasarım, Design tuvalinde bileşen biçiminde (`.dc.html`) tutulur.
- Küçük bir Python betiği bu kaynağı tek bir HTML dosyasına çevirir. Dosyanın içinde:
  - sayfanın şablonu;
  - sekmeleri, akordeonu ve SSS'yi çalıştıran durum mantığı;
  - şablonu çizen yaklaşık 30 satırlık bir oluşturucu.
- Derleme aracı, çatı (framework) ya da paket yoktur. Dışarıdan yalnız Google Fonts yüklenir.
- Panel görselleri `img/` klasöründen göreli yolla gelir; GitHub Pages'te `docs/img/` aynı dosyaları sunar.
- Hareket azaltma tercihi olan kullanıcılarda yumuşak kaydırma kapanır.
- Düğmelerde klavye odağı turuncu çerçeveyle görünür. Sekmeler `role="tab"`, SSS düğmeleri `aria-expanded` taşır.

---

## 10. İş modeli ve fiyatlar

Model: **koruma ücretsiz, yönetim ücretli** (open core). Maskeleme, politika, denetim kaydı, rapor, panel ve Docker her zaman MIT lisanslı ve ücretsiz kalır. Ücretli paketler ekip yönetimi, merkezi görünürlük ve destek ekler.

| | Topluluk | Ekip | Kurumsal |
|---|---|---|---|
| Kimin için | Geliştiriciler, küçük ekipler | Birden çok ekibin yapay zekâ kullandığı şirketler | Bankalar, sağlık kuruluşları, kamu |
| Fiyat | ₺0 | ₺4.900 / ağ geçidi / ay (yıllık ödemede ₺3.900 / ay) | Özel teklif |
| Ek olarak | — | Panel kullanıcıları ve roller, birden çok ağ geçidi tek panel, rapor e-postası, Slack/Teams/e-posta uyarıları, 1 yıllık rapor arşivi, e-posta desteği | Tek oturum açma (SAML, OIDC), VERBİS dışa aktarımı, kuruma özel kurallar ve sözlükler, kurum içi kurulum ve eğitim, SLA, atanmış mühendis |

Fiyatlandırma gerekçesi:

- Kullanıcı başı değil **ağ geçidi başı** fiyat. Şirket büyüdükçe fatura kişi sayısıyla şişmez, satın alma kararı kolaylaşır.
- Kurumsal için sabit fiyat yerine özel teklif. Bankacılık ve sağlıkta kapsam (kurulum, eğitim, SLA) müşteriye göre çok değişiyor. Önceki taslakta ₺390.000/yıl'dan başlayan bir taban fiyat vardı.

Teslimat:

1. **Ürün:** herkes aynı programı indirir.
2. **Lisans:** ücretli müşteriye imzalı `kalkan.lisans` dosyası gönderilir (bölüm 4.9).
3. **Yasal ve ödeme:** fatura kesebilen bir şirket, satış sözleşmesi ve ödeme altyapısı gerekiyor (henüz kurulmadı).
4. **Destek:** Ekip için e-posta, Kurumsal için SLA'lı destek.

> Not: Fiyatlar taslaktır. Ekip paketindeki özelliklerin bir kısmı (panel kullanıcıları, çoklu ağ geçidi, rapor e-postası, uyarı kanalları, arşiv) lisans sisteminde tanımlı ama henüz geliştirilmedi.

---

## 11. Sınırlar

- KVKK Kalkanı **KVKK uyumunu garanti etmez**; uyuma yardımcı olan teknik bir önlemdir. Hukuki değerlendirme yine gerekir.
- Tek kelimelik ve yabancı kişi adları çoğu zaman bulunmaz (Vikipedi setinde duyarlılık 0,18).
- Özel nitelikli veri anahtar kelimeyle sinyallenir; bilinçli olarak temkinlidir ve yanlış alarm verebilir.
- Tek başına il adı ("İzmir'de yaşıyor") adres olarak maskelenmez.
- Kendi test setlerimizdeki sayılar iyimserdir; gerçek iş metinlerinden, bağımsız etiketlenmiş bir set henüz yok.

---

## 12. Sıradaki işler

- [ ] Gerçek iş metinlerinden, dışarıdan katkıyla etiketlenmiş test seti (katkı şablonu; TLNER yazarlarından izin)
- [ ] Tek kelimelik ve yabancı adlar için daha iyi tespit (yanlış alarmı artırmadan)
- [ ] Ekip paketi özellikleri: panel kullanıcıları, çoklu ağ geçidi, rapor e-postası, uyarı kanalları
- [ ] Şirket, sözleşme ve ödeme altyapısı
- [ ] Satış ve deneme bağlantılarının GitHub konuları yerine e-posta ya da forma taşınması
- [ ] Tanıtım sitesinin yeniden yayına alınması
