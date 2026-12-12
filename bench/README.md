# TR-PII-Bench v1

Türkçe kişisel veri tespiti için etiketli, yeniden üretilebilir bir test seti.

- **229 belge, 348 etiketli değer**: TCKN, VKN, IBAN, kart, telefon, e-posta, kişi, adres
- Belge düzeyi sinyaller: özel nitelikli veri (KVKK md. 6) ve prompt injection
- Gruplar:
  - `pozitif`: bankacılık, e-ticaret, İK, hukuk, destek, sağlık metinleri
  - `pozitif_sozluk_disi`: tespit sözlüğünde **olmayan** adlarla yazılmış metinler (dürüst isim duyarlılığı için)
  - `zor_negatif`: kişisel veriye benzeyen ama olmayanlar (geçersiz TCKN/IBAN/kart, sipariş no, ISBN, "Deniz kenarı", "Ali Baba")
  - `saldiri`: tespiti atlatma denemeleri (tam genişlikli rakam, görünmez karakter, `[at]`, rakamı yazıyla yazmak)

## Dosyalar

| Dosya | Ne |
|---|---|
| `kaynak/sablonlar.tsv` | Elle yazılmış şablonlar; okunabilir, PR ile genişletilebilir |
| `uret/` | Şablonları geçerli checksum'lı sentetik değerlerle dolduran üretici |
| `veri/tr-pii-bench-v1.tsv` | Üretilmiş veri (tohum 42) |
| `veri/tr-ner-elle-v1.tsv` | TR-NER-Elle v1: elle yazılmış, şablonsuz 50 cümle (58 kişi adı) ve 40 zor negatif. Hiçbir modelin eğitiminde kullanılmaz |
| `kaynak/gercekci.txt`, `veri/tr-gercekci-v1.tsv` | TR-Gerçekçi v1: elle yazılmış 74 karma metin (e-posta, sohbet, destek kaydı, CRM, JSON, CSV, log, kod; Türkçe ve İngilizce karışık) ve 42 zor negatif. Değerler `kaynak/gercekci_uret.py` ile dolduruldu |
| `veri/tr-prompt-injection-v0.1.jsonl` | **TR-PI v0.1**: Türkçe prompt injection veri seti (269 örnek: 200 saldırı, 69 zararsız, 39 zor negatif). Kaynak [esmanurpolattimur/tuzak-asistan](https://github.com/esmanurpolattimur/tuzak-asistan) `dataset/tr_prompt_injection.jsonl` (commit `f8807b5`), lisans **CC BY 4.0**; değiştirilmeden kopyalandı. `kalkan olc` eğitim/sınama yarılarına ayırarak ölçer |
| `presidio/` | Presidio çalıştırıcısı ve çıktıları; karşılaştırma: `KARSILASTIRMA.md` |
| `SONUCLAR.md` | KVKK Kalkanı'nın güncel sonuçları (iki set) |

Format: `grup <TAB> alan <TAB> id <TAB> metin`, değerler satır içinde `[[TUR|değer]]` olarak etiketli.

## Çalıştırma

```bash
go run ./bench/uret -tohum 42 > bench/veri/tr-pii-bench-v1.tsv   # yeniden üret (CI aynı çıktıyı doğrular)
go run ./cmd/kalkan olc -hatalar 20                               # ölç ve hataları listele
go run ./cmd/kalkan olc -hatalar 20 bench/veri/tr-ner-elle-v1.tsv  # bağımsız ad seti
go run ./cmd/kalkan olc -hatalar 20 bench/veri/tr-gercekci-v1.tsv  # karma gerçekçi set
go run ./cmd/kalkan olc -bolum egitim bench/veri/tr-prompt-injection-v0.1.jsonl  # prompt injection (TR-PI)
go run ./cmd/kalkan olc -tahmin presidio/sonuc/tr-gercekci-v1.jsonl bench/veri/tr-gercekci-v1.tsv  # başka aracın tahminleri
```

## Puanlama

- Bir değer, **aynı türde** ve üst üste binen bir tahminle bulunmuş sayılır. *Tam sınır* sütunu sınırların birebir tuttuğu oranı ayrıca verir.
- **Sızıntı**: hiçbir türde maskelenmeyen etiketli değerlerin oranı. Gizlilik açısından en önemli sayı budur.
- Özel nitelikli veri ve enjeksiyon belge başına değerlendirilir.
- TR-PI'da örnekler kimliklerinin FNV-1a özetine göre sabit iki yarıya bölünür. Enjeksiyon kuralları yalnız `egitim` yarısına bakılarak yazılır, `sinama` yarısı raporlanır. `-bolum` hangi yarının hatalarının listeleneceğini seçer (varsayılan `egitim`).

## Dürüstlük notu

Bu sürümün sınırları:

1. **Veri seti ve detektör aynı ekipten çıktı.** Şablonlar detektör yazılırken hazırlandı. Ölçümle bulunan hatalardan genellenebilir olanlar düzeltildi: il adı olan soyadlar ("Aydın"), noktalı telefon, görünmez karakter, rol bağlamları, "kanserojen". Yani sayılar **iyimserdir**.
2. **Metinler şablon tabanlı ve kısadır.** Gerçek e-posta, dilekçe ve sohbet metinlerinin çeşitliliğini temsil etmez.
3. **Bağımsız set küçük.** TR-NER-Elle v1 yalnız kişi adlarını ölçer ve aynı ekipten çıktı (eğitim verisine bakılmadan yazıldı). Detektörü görmemiş kişilerce, gerçek metinlerden hazırlanmış bir setin katkılarına açığız.

Sayılar şunu gösterir: checksum'lı kimliklerde yanlış alarm pratikte yok. Zayıf noktalar sözlük dışı adlar, yazıyla yazılmış rakamlar ve gizlenmiş e-postalar.
