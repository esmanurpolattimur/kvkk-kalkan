# KVKK Kalkanı ve Microsoft Presidio

Aynı üç Türkçe test seti, aynı puanlama (`kalkan olc`). Presidio 2.2.366, çok dilli spaCy modeli `xx_ent_wiki_sm` 3.8.0 ile ve hazır tanıyıcıları (e-posta, telefon/TR, IBAN, kart, kişi, yer) Türkçe için açılarak çalıştırıldı. Presidio'nun resmi Türkçe modeli ve TCKN/VKN tanıyıcısı yoktur; bu karşılaştırma "kutudan çıktığı gibi" durumu ölçer, özel ayarlanmış bir Presidio kurulumunu değil.

İlk karşılaştırma, setler yazıldıktan hemen sonra, KVKK Kalkanı v0.3.0 ile yapıldı (setler o sürümden önce hiç görülmemişti):

| Set | Araç | Sızıntı | Zor negatiflerde yanlış maskeleme | Kişi adı F1 | TCKN F1 |
|---|---|---:|---:|---:|---:|
| TR-Gerçekçi v1 (116 belge, 141 değer) | **KVKK Kalkanı v0.3.0** | **%12,8** | **3 / 42** | **0,84** | **1,00** |
| | Presidio | %24,1 | 27 / 42 | 0,53 | 0,00 |
| TR-NER-Elle v1 (90 belge, 58 ad) | **KVKK Kalkanı v0.3.0** | %17,2 | **2 / 40** | **0,89** | — |
| | Presidio | **%12,1** | 35 / 40 | 0,60 | — |
| TR-PII-Bench v1 (229 belge, 348 değer) | **KVKK Kalkanı v0.3.0** | **%2,6** | **0 / 54** | **0,97** | **1,00** |
| | Presidio | %21,8 | 25 / 54 | 0,65 | 0,00 |

Ardından bu setlerin hatalarına bakılarak genel kurallar eklendi (tek ad + "bey/hanım", "Cansu'nun", JSON/CSV ad alanları, "… Köprüsü/Bulvarı" gibi kurum adlarını eleme, gizlenmiş e-posta, kart numara aralığı, rol kelimeleri). Güncel sürümle:

| Set | Sızıntı | Zor negatiflerde yanlış maskeleme |
|---|---:|---:|
| TR-Gerçekçi v1 | %2,1 (3 / 141) | 0 / 42 |
| TR-NER-Elle v1 | %10,3 (6 / 58) | 0 / 40 |
| TR-PII-Bench v1 | %2,3 (8 / 348) | 0 / 54 |

**Bu ikinci tablo iyimserdir:** kurallar bu setlerin hatalarını görerek yazıldı, setler artık "görülmüş"tür. Tarafsız karşılaştırma ilk tablodur.

- **Presidio'nun güçlü yanı:** ad sızıntısı. Büyük harfle başlayan hemen her şeyi kişi ya da yer sayar; bu yüzden TR-NER-Elle'de daha az ad kaçırır. Bedeli, zor negatif belgelerin %64-88'inde yanlış maskeleme: "Saygılarımla", "Talep", "Ekim", sokak adları kişi olarak işaretlenir.
- **TCKN ve VKN:** Presidio'da Türkiye'ye özgü tanıyıcı yok; sızıntı farkının büyük kısmı buradan gelir.
- Presidio'nun `LOCATION` bulguları adres sayıldı. Bunlar çıkarılırsa yanlış maskeleme düşer (TR-Gerçekçi 22/42), sızıntı artar (%30,7).

## Dürüstlük notu

- TR-Gerçekçi v1 ve TR-NER-Elle v1, KVKK Kalkanı'nı geliştiren ekip tarafından yazıldı. Detektöre bakılmadan yazıldılar ama aynı ekibin Türkçe sezgisini taşırlar.
- TR-Gerçekçi v1'de, karşılaştırma sırasında bir etiket eksiği bulundu (`muhasebe@…` adresi etiketlenmemişti) ve iki araç için de düzeltildi.
- TR-PII-Bench v1 detektörle birlikte geliştirildi; KVKK Kalkanı'nın oradaki sayıları iyimserdir.

## Yeniden üretmek

```bash
pip install presidio-analyzer==2.2.366
pip install https://github.com/explosion/spacy-models/releases/download/xx_ent_wiki_sm-3.8.0/xx_ent_wiki_sm-3.8.0-py3-none-any.whl
python bench/presidio/calistir.py bench/veri/tr-gercekci-v1.tsv > presidio.jsonl
go run ./cmd/kalkan olc -tahmin presidio.jsonl bench/veri/tr-gercekci-v1.tsv
```

Presidio'nun bu karşılaştırmadaki çıktıları `bench/presidio/sonuc/` altındadır; kurulum yapmadan puanlanabilir.
