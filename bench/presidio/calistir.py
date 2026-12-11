"""Microsoft Presidio'yu KVKK Kalkanı test setlerinde çalıştırır.

Kurulum (ayrı bir sanal ortamda):
    pip install presidio-analyzer==2.2.366
    pip install https://github.com/explosion/spacy-models/releases/download/xx_ent_wiki_sm-3.8.0/xx_ent_wiki_sm-3.8.0-py3-none-any.whl

Kullanım:
    python bench/presidio/calistir.py bench/veri/tr-gercekci-v1.tsv > presidio.jsonl
    go run ./cmd/kalkan olc -tahmin presidio.jsonl bench/veri/tr-gercekci-v1.tsv

Presidio'nun resmi Türkçe modeli olmadığı için çok dilli spaCy modeli
(xx_ent_wiki_sm) ve Presidio'nun hazır tanıyıcıları "tr" dili için açılır.
Türkiye'ye özgü TCKN ve VKN tanıyıcısı Presidio'da yoktur.
"""
import json
import re
import sys

from presidio_analyzer import AnalyzerEngine, RecognizerRegistry
from presidio_analyzer.nlp_engine import NlpEngineProvider
from presidio_analyzer.predefined_recognizers import (
    CreditCardRecognizer, EmailRecognizer, IbanRecognizer, PhoneRecognizer, SpacyRecognizer)

TUR = {"PERSON": "KISI", "EMAIL_ADDRESS": "EPOSTA", "PHONE_NUMBER": "TELEFON",
       "IBAN_CODE": "IBAN", "CREDIT_CARD": "KART", "LOCATION": "ADRES"}
ETIKET = re.compile(r"\[\[([A-Z]+)\|(.*?)\]\]")


def metin(s):
    return ETIKET.sub(lambda m: m.group(2), s)


def motor():
    nlp = NlpEngineProvider(nlp_configuration={
        "nlp_engine_name": "spacy",
        "models": [{"lang_code": "tr", "model_name": "xx_ent_wiki_sm"}],
    }).create_engine()
    reg = RecognizerRegistry(supported_languages=["tr"])
    for r in (CreditCardRecognizer(supported_language="tr"), EmailRecognizer(supported_language="tr"),
              IbanRecognizer(supported_language="tr"),
              PhoneRecognizer(supported_language="tr", supported_regions=("TR",)),
              SpacyRecognizer(supported_language="tr", supported_entities=["PERSON", "LOCATION"])):
        reg.add_recognizer(r)
    return AnalyzerEngine(nlp_engine=nlp, registry=reg, supported_languages=["tr"])


def main():
    eng = motor()
    for yol in sys.argv[1:]:
        for satir in open(yol, encoding="utf-8"):
            satir = satir.rstrip("\n")
            if not satir or satir.startswith("#"):
                continue
            _, _, kimlik, ham = satir.split("\t", 3)
            t = metin(ham)
            bayt = [len(t[:i].encode("utf-8")) for i in range(len(t) + 1)]
            bulgular = [{"tur": TUR[r.entity_type], "bas": bayt[r.start], "son": bayt[r.end]}
                        for r in eng.analyze(text=t, language="tr") if r.entity_type in TUR]
            print(json.dumps({"id": kimlik, "bulgular": bulgular}, ensure_ascii=False))


if __name__ == "__main__":
    main()
