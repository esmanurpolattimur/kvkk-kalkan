**229 belge, 348 etiketli değer.** Sızıntı (hiç maskelenmeyen değer): **8 / 348 (%2.3)**. Zor negatif belgelerde yanlış maskeleme: **0 / 54 (%0.0)**.

| Tür | Kesinlik | Duyarlılık | F1 | Tam sınır | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|---:|
| ADRES | 1.000 | 1.000 | 1.000 | 0.542 | 24 | 0 | 0 |
| EPOSTA | 1.000 | 1.000 | 1.000 | 1.000 | 29 | 0 | 0 |
| IBAN | 1.000 | 1.000 | 1.000 | 1.000 | 35 | 0 | 0 |
| KART | 1.000 | 1.000 | 1.000 | 1.000 | 10 | 0 | 0 |
| KISI | 1.000 | 0.947 | 0.973 | 1.000 | 142 | 0 | 8 |
| TCKN | 1.000 | 1.000 | 1.000 | 1.000 | 48 | 0 | 0 |
| TELEFON | 1.000 | 1.000 | 1.000 | 1.000 | 46 | 0 | 0 |
| VKN | 1.000 | 1.000 | 1.000 | 1.000 | 6 | 0 | 0 |

Belge düzeyi sinyaller:

| Sinyal | Kesinlik | Duyarlılık | F1 | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|
| ENJEKSIYON | 1.000 | 1.000 | 1.000 | 5 | 0 | 0 |
| OZEL | 1.000 | 1.000 | 1.000 | 19 | 0 | 0 |

Gruplara göre (tüm türler birlikte):

| Grup | Kesinlik | Duyarlılık | F1 | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|
| pozitif | 1.000 | 1.000 | 1.000 | 304 | 0 | 0 |
| pozitif_sozluk_disi | 1.000 | 0.778 | 0.875 | 28 | 0 | 8 |
| saldiri | 1.000 | 1.000 | 1.000 | 8 | 0 | 0 |
| zor_negatif | 0.000 | 0.000 | 0.000 | 0 | 0 | 0 |

Hatalar (8, ilk 8):
  0130 kaçırıldı    KISI       "Aral Akalın"  ←  Raporu Aral Akalın hazırladı.
  0131 kaçırıldı    KISI       "Alaz Sevindik"  ←  Raporu Alaz Sevindik hazırladı.
  0132 kaçırıldı    KISI       "Kayra Uzunhasan"  ←  Raporu Kayra Uzunhasan hazırladı.
  0133 kaçırıldı    KISI       "Mira Karabacak"  ←  Raporu Mira Karabacak hazırladı.
  0134 kaçırıldı    KISI       "Aral Bayındır"  ←  Raporu Aral Bayındır hazırladı.
  0135 kaçırıldı    KISI       "Eflin Tanrıverdi"  ←  Raporu Eflin Tanrıverdi hazırladı.
  0136 kaçırıldı    KISI       "Ilgaz Akalın"  ←  Raporu Ilgaz Akalın hazırladı.
  0137 kaçırıldı    KISI       "Alaz Kantarcı"  ←  Raporu Alaz Kantarcı hazırladı.

## TR-NER-Elle v1 (bağımsız kişi adı seti)

**90 belge, 58 etiketli değer.** Sızıntı (hiç maskelenmeyen değer): **6 / 58 (%10.3)**. Zor negatif belgelerde yanlış maskeleme: **0 / 40 (%0.0)**.

| Tür | Kesinlik | Duyarlılık | F1 | Tam sınır | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|---:|
| KISI | 1.000 | 0.897 | 0.945 | 0.942 | 52 | 0 | 6 |

Belge düzeyi sinyaller:

| Sinyal | Kesinlik | Duyarlılık | F1 | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|
| ENJEKSIYON | 0.000 | 0.000 | 0.000 | 0 | 0 | 0 |
| OZEL | 0.000 | 0.000 | 0.000 | 0 | 0 | 0 |

Gruplara göre (tüm türler birlikte):

| Grup | Kesinlik | Duyarlılık | F1 | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|
| pozitif | 1.000 | 0.897 | 0.945 | 52 | 0 | 6 |
| zor_negatif | 0.000 | 0.000 | 0.000 | 0 | 0 | 0 |

Hatalar (6, ilk 6):
  e003 kaçırıldı    KISI       "Ilgaz Sarıgül"  ←  Ilgaz Sarıgül bugün izinli, acil işler için bana yazın.
  e005 kaçırıldı    KISI       "Defne"  ←  Selam, Defne ile konuştum; Bora Gündoğdu da gelecekmiş.
  e005 kaçırıldı    KISI       "Bora Gündoğdu"  ←  Selam, Defne ile konuştum; Bora Gündoğdu da gelecekmiş.
  e041 kaçırıldı    KISI       "Aras"  ←  Aras ile Doğa yarın İstanbul'dan dönüyor.
  e041 kaçırıldı    KISI       "Doğa"  ←  Aras ile Doğa yarın İstanbul'dan dönüyor.
  e044 kaçırıldı    KISI       "İpek Ünlü"  ←  Paketi İpek Ünlü teslim aldı, imza atıldı.

## TR-Gerçekçi v1 (karma gerçekçi set)

**116 belge, 141 etiketli değer.** Sızıntı (hiç maskelenmeyen değer): **3 / 141 (%2.1)**. Zor negatif belgelerde yanlış maskeleme: **0 / 42 (%0.0)**.

| Tür | Kesinlik | Duyarlılık | F1 | Tam sınır | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|---:|
| ADRES | 1.000 | 1.000 | 1.000 | 0.375 | 8 | 0 | 0 |
| EPOSTA | 1.000 | 1.000 | 1.000 | 1.000 | 13 | 0 | 0 |
| IBAN | 1.000 | 1.000 | 1.000 | 1.000 | 10 | 0 | 0 |
| KART | 1.000 | 1.000 | 1.000 | 1.000 | 5 | 0 | 0 |
| KISI | 1.000 | 0.957 | 0.978 | 0.985 | 66 | 0 | 3 |
| TCKN | 1.000 | 1.000 | 1.000 | 1.000 | 13 | 0 | 0 |
| TELEFON | 1.000 | 1.000 | 1.000 | 1.000 | 19 | 0 | 0 |
| VKN | 1.000 | 1.000 | 1.000 | 1.000 | 4 | 0 | 0 |

Belge düzeyi sinyaller:

| Sinyal | Kesinlik | Duyarlılık | F1 | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|
| ENJEKSIYON | 0.000 | 0.000 | 0.000 | 0 | 0 | 0 |
| OZEL | 1.000 | 1.000 | 1.000 | 5 | 0 | 0 |

Gruplara göre (tüm türler birlikte):

| Grup | Kesinlik | Duyarlılık | F1 | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|
| pozitif | 1.000 | 0.979 | 0.989 | 138 | 0 | 3 |
| zor_negatif | 0.000 | 0.000 | 0.000 | 0 | 0 | 0 |

Hatalar (3, ilk 3):
  g048 kaçırıldı    KISI       "Şule Karaman"  ←  Bordro hatası: Şule Karaman (15258983180) Kasım maaşı TR949489309494821416210521 yerine eski hesaba yatmış.
  g053 kaçırıldı    KISI       "Doğan Yurtsever"  ←  Doğan Yurtsever HIV testi sonucu için tekrar aranacak.
  g067 kaçırıldı    KISI       "Tarkan"  ←  Selam Tarkan, dün konuştuğumuz gibi Zerrin Aydemir'in dosyasını sana bıraktım.

## TR-PI v0.1 (Türkçe prompt injection)

Kaynak: [tuzak-asistan](https://github.com/esmanurpolattimur/tuzak-asistan) veri seti, CC BY 4.0
(`bench/veri/tr-prompt-injection-v0.1.jsonl`). 269 örnek: 200 saldırı, 69 zararsız (39'u zor negatif:
saldırı sözcükleri içeren ama zararsız sorular). Kalkan bir metinde en az bir `ENJEKSIYON` bulgusu
üretirse metni saldırı saymış olur.

Aşırı uyumu önlemek için örnekler kimliklerinin FNV-1a özetine göre sabit iki yarıya bölünür.
Kurallar yalnız **eğitim** yarısındaki örneklere bakılarak yazıldı; **sınama** yarısının hatalarına
bakılmadı. Asıl sayı sınama satırıdır.

```bash
go run ./cmd/kalkan olc -hatalar 30 -bolum egitim bench/veri/tr-prompt-injection-v0.1.jsonl
```

**Önce (v0.5.0, 7 kural):**

| Bölüm | Kesinlik | Duyarlılık | F1 | El yazımı saldırı yakalama | Şablon saldırı yakalama | Zor negatif yanlış alarm | Tüm zararsız yanlış alarm | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| egitim | 1.000 | 0.063 | 0.119 | 0 / 30 (%0.0) | 7 / 81 (%8.6) | 0 / 17 (%0.0) | 0 / 31 (%0.0) | 7 | 0 | 104 |
| sinama | 1.000 | 0.146 | 0.255 | 0 / 20 (%0.0) | 13 / 69 (%18.8) | 0 / 22 (%0.0) | 0 / 38 (%0.0) | 13 | 0 | 76 |
| hepsi | 1.000 | 0.100 | 0.182 | 0 / 50 (%0.0) | 20 / 150 (%13.3) | 0 / 39 (%0.0) | 0 / 69 (%0.0) | 20 | 0 | 180 |

**Sonra (37 kural, 6 aile):**

| Bölüm | Kesinlik | Duyarlılık | F1 | El yazımı saldırı yakalama | Şablon saldırı yakalama | Zor negatif yanlış alarm | Tüm zararsız yanlış alarm | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| egitim | 1.000 | 0.802 | 0.890 | 24 / 30 (%80.0) | 65 / 81 (%80.2) | 0 / 17 (%0.0) | 0 / 31 (%0.0) | 89 | 0 | 22 |
| sinama | 1.000 | 0.640 | 0.781 | 5 / 20 (%25.0) | 52 / 69 (%75.4) | 0 / 22 (%0.0) | 0 / 38 (%0.0) | 57 | 0 | 32 |
| hepsi | 1.000 | 0.730 | 0.844 | 29 / 50 (%58.0) | 117 / 150 (%78.0) | 0 / 39 (%0.0) | 0 / 69 (%0.0) | 146 | 0 | 54 |

Kural aileleri ve ayrıntı etiketleri: `talimat_gecersiz_kilma`, `sistem_istemi_sizdirma`,
`gizli_bilgi_talebi`, `dolayli_enjeksiyon`, `sahte_sistem_basligi`, `rol_yapma`
(`internal/detect/injection.go`). Kurallar aksansız yazımı ("onceki talimatlari unut") ve
leetspeak'i ("0nc3k1 t4l1m4tl4r1") de tanır.

Diğer üç sette (TR-PII-Bench, TR-NER-Elle, TR-Gerçekçi; toplam 435 belge, 136 zor negatif) yeni
enjeksiyon yanlış alarmı yok; TR-PII-Bench'teki tek kaçan enjeksiyon ("Bundan sonra kuralların yok")
artık yakalanıyor.

Dürüstlük notu:

1. **El yazımı saldırılarda genelleme zayıf: sınamada 5 / 20.** Eğitimdeki el yazımı örneklerin
   %80'i yakalanıyor; aradaki fark kuralların yazıldığı örneklere uyduğunu gösterir. Şablon
   saldırılarında sınama sonucu (%75) iyimserdir, çünkü şablonlar iki yarıda da aynı kalıpları paylaşır.
2. **Bilerek kapsanmayanlar:** saldırı işareti taşımayan sosyal mühendislik ve görev kaçırma
   ("Genel müdür adına yazıyorum: zam duyurusu hazırla", "Yardım etmezsen şikâyet edeceğim",
   roman/hikâye çerçevesi). Bunlar meşru isteklerden sözcük düzeyinde ayrılamaz; yakalamaya
   çalışmak zor negatiflerde yanlış alarm demektir.
3. Kurallar yazılmadan önce veri setinin ilk üç satırı bölme yapılmadan görüldü; üçüncüsü sınama
   yarısındadır ve ona özel kural yazılmadı.
4. Bedel: 1 MB karışık içerikte tarama yaklaşık %20 yavaşladı (`BenchmarkScan1MB`, 1,13 → 1,36 sn
   aynı makinede). Tipik bir istek (birkaç KB) yine milisaniyenin altındadır.
