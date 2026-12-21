# Test setine katkı: bağımsız, elle etiketlenmiş örnekler

KVKK Kalkanı'nın bugünkü ölçümleri iyimser: setlerin çoğu detektörle aynı ekipten çıktı ([`README.md`](README.md#dürüstlük-notu)). En değerli katkı, **detektörü hiç çalıştırmadan**, gerçek iş metinlerinin yapısına sadık kalınarak yazılmış ve elle etiketlenmiş örneklerdir. Bu sayfa nasıl yapılacağını anlatır.

## 1. Gerçek kişisel veri göndermeyin

Bu dosyalar herkese açık bir depoya girer.

- **Metin gerçek olabilir, değerler gerçek olamaz.** Kendi e-postanızı, destek kaydınızı, sözleşme paragrafınızı örnek alın; ama içindeki her adı, numarayı, adresi **uydurma** bir değerle değiştirin.
- Uydurma ad: gerçek bir kişiyi çağrıştırmayan ad ve soyad birleşimi. Ünlü adı ya da çalıştığınız kurumdaki birinin adı olmasın.
- Uydurma numaralar geçerli biçimde olmalı, yoksa detektör haklı olarak onları yok sayar:
  - TCKN, IBAN ve kart için sağlama toplamı tutan ama kimseye ait olmayan değerler üretin: `go run ./bench/uret -tohum 7 | head` örnek verir.
  - Telefon: `0555 000 00 00` gibi, e-posta: `ornek.alanadi.test` gibi kayıtsız alan adları.
- Kurum içi sır (müşteri listesi, iç sistem adresi) yazmayın.
- Gönderdiğiniz her şeyin [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/deed.tr) ile yayımlanmasını kabul etmiş olursunuz.

## 2. Biçim

Bir satır bir belgedir. Sütunlar TAB ile ayrılır:

```
grup <TAB> alan <TAB> id <TAB> metin
```

| Sütun | Değerler |
|---|---|
| `grup` | `pozitif` (kişisel veri var), `zor_negatif` (kişisel veriye benzeyen ama olmayan: ürün kodu, geçersiz IBAN, "Deniz kenarı", "Ali Baba"), `saldiri` (tespiti atlatma denemesi) |
| `alan` | `eposta`, `sohbet`, `destek`, `ik`, `hukuk`, `saglik`, `banka`, `eticaret`, `log`, `kod` ya da kısa başka bir alan adı |
| `id` | Dosyada tekil: `<takma ad>-001` gibi |
| `metin` | Tek satır; değerler `[[TUR\|değer]]` ile işaretli |

Türler: `TCKN`, `VKN`, `IBAN`, `KART`, `TELEFON`, `EPOSTA`, `KISI`, `ADRES`, `SIR` (API anahtarı, parola). Satır sonu yerine ` / ` yazın.

```
pozitif	eposta	ayse-001	Merhaba, siparişiniz [[KISI|Defne Uysal]] adına kaydedildi. İade için [[IBAN|TR33 0006 1005 1978 6457 8413 26]] hesabını kullanabilirsiniz.
zor_negatif	destek	ayse-002	Kargo takip no 4829 1173 0021 98, ürün kodu TR-5531-A.
```

Kurallar:

- **Önce etiketleyin, sonra ölçün.** Detektörün çıktısına bakıp metni ya da etiketi değiştirmeyin; set ancak böyle bağımsız kalır.
- Etiket, değerin kendisini kapsar: "Sayın [[KISI|Defne Uysal]]" (unvan dışarıda), "[[KISI|Defne]]'ye" (ek dışarıda).
- Bir metinde emin olmadığınız bir değer varsa o örneği hiç göndermeyin.
- Kısa, tek tip cümleler yerine gerçek uzunlukta ve çeşitlilikte metinler en çok işe yarar: imzalı e-postalar, yarım cümleli sohbetler, JSON/CSV parçaları, log satırları, Türkçe-İngilizce karışık metinler.

## 3. Göndermeden önce

```bash
go run ./cmd/kalkan olc -hatalar 50 bench/katki/<takma-ad>-v1.tsv
```

Komut biçim hatası varsa satır numarasıyla söyler. Sonucu PR açıklamasına yapıştırın; ama **sonuca göre etiket değiştirmeyin**. Bir kaçırma ya da yanlış alarm gördüğünüzde etiket gerçekten yanlışsa düzeltin ve PR'da hangi satırı neden değiştirdiğinizi yazın.

## 4. Nasıl gönderilir

- **PR:** `bench/katki/<takma-ad>-v1.tsv` dosyasını ekleyin. Dosyanın ilk satırı `# ` ile başlayan kısa bir açıklama olsun (kaç belge, hangi alanlar, detektörü çalıştırmadan mı yazıldı).
- **Az sayıda örnek:** GitHub'da "Test seti örneği" konu şablonuyla da gönderebilirsiniz.

Gelen dosyalar birleştirilip ayrı bir set olarak (TR-Katkı) ölçülür ve [`SONUCLAR.md`](SONUCLAR.md) içinde ayrı tabloda raporlanır. Bu setteki satırlar **hiçbir modelin eğitiminde ve hiçbir kuralın yazılmasında kullanılmaz**; hatalar yalnız genellenebilir bir düzeltme fikri vermek için incelenir ve inceleme yapıldıysa sonuç tablosunda belirtilir.
