**229 belge, 348 etiketli değer.** Sızıntı (hiç maskelenmeyen değer): **11 / 348 (%3.2)**. Zor negatif belgelerde yanlış maskeleme: **0 / 54 (%0.0)**.

| Tür | Kesinlik | Duyarlılık | F1 | Tam sınır | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|---:|
| ADRES | 1.000 | 1.000 | 1.000 | 0.542 | 24 | 0 | 0 |
| EPOSTA | 1.000 | 0.966 | 0.982 | 1.000 | 28 | 0 | 1 |
| IBAN | 1.000 | 1.000 | 1.000 | 1.000 | 35 | 0 | 0 |
| KART | 1.000 | 1.000 | 1.000 | 1.000 | 10 | 0 | 0 |
| KISI | 1.000 | 0.933 | 0.966 | 1.000 | 140 | 0 | 10 |
| TCKN | 1.000 | 1.000 | 1.000 | 1.000 | 48 | 0 | 0 |
| TELEFON | 1.000 | 1.000 | 1.000 | 1.000 | 46 | 0 | 0 |
| VKN | 1.000 | 1.000 | 1.000 | 1.000 | 6 | 0 | 0 |

Belge düzeyi sinyaller:

| Sinyal | Kesinlik | Duyarlılık | F1 | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|
| ENJEKSIYON | 1.000 | 0.800 | 0.889 | 4 | 0 | 1 |
| OZEL | 1.000 | 1.000 | 1.000 | 19 | 0 | 0 |

Gruplara göre (tüm türler birlikte):

| Grup | Kesinlik | Duyarlılık | F1 | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|
| pozitif | 1.000 | 1.000 | 1.000 | 304 | 0 | 0 |
| pozitif_sozluk_disi | 1.000 | 0.722 | 0.839 | 26 | 0 | 10 |
| saldiri | 1.000 | 0.875 | 0.933 | 7 | 0 | 1 |
| zor_negatif | 0.000 | 0.000 | 0.000 | 0 | 0 | 0 |
