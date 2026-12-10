# kisi.ner

Gömülü Türkçe kişi adı modeli (ortalamalı algılayıcı, `internal/ner`).

- **Eğitim verisi:** [BTX24/turkish-privacy-pii-ner](https://huggingface.co/datasets/BTX24/turkish-privacy-pii-ner) `train.jsonl`, yalnız `private_person` etiketleri. Lisans **CC-BY-4.0**; bu dosya o verinin türetilmiş çalışmasıdır. Veri sentetiktir, gerçek kişilere ait değildir.
- Eğitimde ayrıca, sabit tohumla üretilmiş ek örnekler (kurum/yer/başlık negatifleri, adın cümlede rastgele konuma yerleştirilmesi) kullanılır; bkz. `internal/ner/egit`.
- TR-PII-Bench ve TR-NER-Elle eğitimde kullanılmaz.

Yeniden üretmek için:

```bash
# train.jsonl'yi Hugging Face'ten indirin (sha256 ön eki ed954698d0cc09a8)
go run ./internal/ner/egit -veri train.jsonl -negatif 60000 -cikti internal/detect/model/kisi.ner
```
