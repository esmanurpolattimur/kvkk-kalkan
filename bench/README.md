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
| `veri/dis-wikiner-tr-test.tsv` | **Dış set, gerçek metin**: [turkish-wikiNER](https://huggingface.co/datasets/turkish-nlp-suite/turkish-wikiNER) test bölümü, 1000 Vikipedi cümlesi (654 kişi adı, 579 kişisiz cümle). Yalnız `PERSON` → `KISI`. Lisans **CC BY-SA 4.0** (bu dosya için; reponun MIT lisansı bu dosyayı kapsamaz) |
| `veri/dis-neonredact-tr.tsv` | **Dış set, başka ekip**: [neonredact-tr](https://huggingface.co/datasets/neondijital/neonredact-tr) her 10. satır, 1000 sentetik belge (2010 değer). Kapsam dışı etiketler kaldırıldı, `SAGLIK_DURUMU` → `OZEL`. Lisans **CC BY 4.0** |
| `kaynak/dis_setler.py` | İki dış seti sabit sürümlerinden indirip bu biçime çeviren betik (`python bench/kaynak/dis_setler.py`) |
| `presidio/` | Presidio çalıştırıcısı ve çıktıları; karşılaştırma: `KARSILASTIRMA.md` |
| `SONUCLAR.md` | KVKK Kalkanı'nın güncel sonuçları (iki set) |

Format: `grup <TAB> alan <TAB> id <TAB> metin`, değerler satır içinde `[[TUR|değer]]` olarak etiketli.

## Çalıştırma

```bash
go run ./bench/uret -tohum 42 > bench/veri/tr-pii-bench-v1.tsv   # yeniden üret (CI aynı çıktıyı doğrular)
go run ./cmd/kalkan olc -hatalar 20                               # ölç ve hataları listele
go run ./cmd/kalkan olc -hatalar 20 bench/veri/tr-ner-elle-v1.tsv  # bağımsız ad seti
go run ./cmd/kalkan olc -hatalar 20 bench/veri/tr-gercekci-v1.tsv  # karma gerçekçi set
go run ./cmd/kalkan olc -hatalar 20 bench/veri/dis-wikiner-tr-test.tsv  # dış set: gerçek Vikipedi cümleleri
go run ./cmd/kalkan olc -hatalar 20 bench/veri/dis-neonredact-tr.tsv    # dış set: başka ekibin sentetik seti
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
3. **Bağımsız set küçük.** TR-NER-Elle v1 yalnız kişi adlarını ölçer ve aynı ekipten çıktı (eğitim verisine bakılmadan yazıldı). Detektörü görmemiş kişilerce, gerçek metinlerden hazırlanmış bir setin katkılarına açığız: nasıl yapılacağı [`KATKI.md`](KATKI.md) dosyasında.
4. **Dış setler bu açığı kısmen kapatır, tamamen değil.** turkish-wikiNER gerçek metindir ama kişileri çoğunlukla yabancı ve tarihî adlardır, tek kelimelik adlar ve grup adları (`Queen`) da `PERSON` sayılmıştır; KVKK açısından tipik bir iş metnini temsil etmez. neonredact-tr iş belgesine benzer ama sentetiktir. İkisi de detektör ilk yazılırken görülmedi. KK-07 düzeltmesinde ad modeli turkish-wikiNER'in train bölümüyle eğitildi ve bu iki setin hatalarına bakılarak genel kurallar eklendi: unvan kısaltmaları (`Dr.`, `Av.`), şirket ekleri (`Ltd.`, `Şti.`, `San.`), eğitim metninde küçük harfle sık geçen sözcükler. Eşikler test bölümünde değil, train bölümünden ayrılan doğrulama payında seçildi. Yine de bu setlerdeki sayılar artık tamamen körlemesine değildir.

Dış setlerden okunması gerekenler:

- neonredact-tr'de VKN duyarlılığı 0,13 görünür: setteki 83 VKN'nin yalnız 11'i resmî kontrol basamağından geçer ve 11'i de bulunur. Gerçek bir VKN her zaman geçer.
- neonredact-tr tek başına il adını (`İzmir'de yaşıyor`) adres sayar; Kalkan bilinçli olarak maskelemez. Adres duyarlılığı bu yüzden 0,55'tir.
- turkish-wikiNER'de kişi adı duyarlılığı 0,18'den 0,61'e çıktı (kesinlik 0,66 → 0,88): model gerçek cümlelerle eğitildi ve yeterince emin olduğu tek kelimelik adları da bulur. Tek kelimelik ve yabancı adların üçte biri hâlâ kaçıyor; kişisiz cümlelerin %4,8'inde yanlış maskeleme var.

Sayılar şunu gösterir: checksum'lı kimliklerde yanlış alarm pratikte yok. Zayıf noktalar sözlük dışı adlar, yazıyla yazılmış rakamlar ve gizlenmiş e-postalar.
