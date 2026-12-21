# kisi.ner

Gömülü kişi adı modeli (ortalamalı algılayıcı, `internal/ner`).

- **Eğitim verisi:**
  - [BTX24/turkish-privacy-pii-ner](https://huggingface.co/datasets/BTX24/turkish-privacy-pii-ner) `train.jsonl`, yalnız `private_person` etiketleri. Lisans **CC-BY-4.0**; veri sentetiktir, gerçek kişilere ait değildir.
  - [turkish-nlp-suite/turkish-wikiNER](https://huggingface.co/datasets/turkish-nlp-suite/turkish-wikiNER) **train** bölümü (rev `99df1dd`), yalnız `PERSON` etiketleri. Lisans **CC BY-SA 4.0**; gerçek Vikipedi cümleleri.
- Eğitimde ayrıca, sabit tohumla üretilmiş ek örnekler (kurum/yer/başlık negatifleri, adın cümlede rastgele konuma yerleştirilmesi) kullanılır; bkz. `internal/ner/egit`.
- **Kullanılmayan veriler:** turkish-wikiNER test bölümü (`bench/veri/dis-wikiner-tr-test.tsv`), TR-PII-Bench, TR-NER-Elle, TR-Gerçekçi ve neonredact-tr eğitimde kullanılmaz.
- **Eşikler** (`internal/detect/model.go`: `ModelMargin`, `ModelSingleMargin`, `ModelFirstMargin`) wikiNER train bölümünden ayrılan %10 doğrulama payında seçildi; bu pay eğitimde kullanılmaz.
- `../sozluk/yaygin.txt` aynı iki veriden türetilir: küçük harfle en az 3 kez geçen, hiç ad olarak etiketlenmemiş ve büyük harfli kullanımı %10'u aşmayan sözcükler (cümle başları sayılmaz).
- **Lisans:** bu model ve `yaygin.txt`, BY-SA verisinden türetildiği için **CC BY-SA 4.0** ile lisanslıdır. Reponun geri kalanı MIT'dir.

Yeniden üretmek için `python bench/kaynak/egitim_verisi.py <klasör>` iki veriyi indirir ve JSONL biçimine (`{"text": ..., "label": [{"category": "private_person", "start": ..., "end": ...}]}`, karakter konumları) getirilir:

```bash
# btx-train.jsonl: BTX24 train.jsonl (sha256 ön eki ed954698d0cc09a8)
# wikiner-train.jsonl: turkish-wikiNER train bölümünün aynı biçime çevrilmiş hali (17.967 cümle)
go run ./internal/ner/egit -veri btx-train.jsonl -ek wikiner-train.jsonl \
  -ek-dogrulama wikiner-dogrulama.tsv -negatif 60000 -cikti internal/detect/model/kisi.ner
```

`-ek-dogrulama` ile yazılan dosya `kalkan olc` ile ölçülerek eşikler ayarlanır.
