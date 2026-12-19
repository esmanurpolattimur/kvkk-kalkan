"""Dış kaynaklı iki Türkçe seti TR-PII-Bench biçimine dönüştürür.

  python bench/kaynak/dis_setler.py

Hugging Face'ten sabit sürümleri indirir ve şunları yazar:

  bench/veri/dis-wikiner-tr-test.tsv   turkish-nlp-suite/turkish-wikiNER, test bölümü (1000 cümle)
                                       Gerçek Vikipedi cümleleri. Yalnız PERSON -> KISI. Lisans CC BY-SA 4.0
  bench/veri/dis-neonredact-tr.tsv     neondijital/neonredact-tr, her 10. satır (1000 metin)
                                       Sentetik, başka bir ekipten. Lisans CC BY 4.0

Yalnız standart kütüphane kullanır.
"""

import json
import os
import urllib.request

KOK = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "veri")

WIKI = "turkish-nlp-suite/turkish-wikiNER"
WIKI_REV = "99df1dd7f5a01d39cd5903e51e361d708cb2a5a6"
NEON = "neondijital/neonredact-tr"
NEON_REV = "6f20104603fd93895e3f75976aadf03cf25d7780"

# neonredact etiketi -> Kalkan türü. Listede olmayanlar (KURUM_ADI, MESLEK,
# AKRABALIK, PLAKA, DOGUM_TARIHI, TARAF_SIFATI) Kalkan'ın kapsamı dışında
# olduğu için etiketsiz bırakılır.
NEON_TUR = {
    "TC_KIMLIK": "TCKN",
    "VERGI_NO": "VKN",
    "IBAN": "IBAN",
    "KART_NO": "KART",
    "CEP_TELEFON": "TELEFON",
    "SABIT_TELEFON": "TELEFON",
    "EPOSTA": "EPOSTA",
    "KISI_ADI": "KISI",
    "ADRES": "ADRES",
    "SAGLIK_DURUMU": "OZEL",  # belge düzeyinde puanlanır
}

# Bitişik yazılan noktalama: önündeki boşluk kaldırılır.
BITISIK_ONCE = set(".,;:!?)]}%'’")
BITISIK_SONRA = set("([{")


def getir(url):
    with urllib.request.urlopen(url, timeout=60) as r:
        return r.read().decode("utf-8")


def temiz(s):
    # Biçimi bozabilecek karakterler: sekme, satır sonu, etiket ayıracı.
    s = s.replace("\t", " ").replace("\r", " ").replace("\n", " ")
    return s.replace("[[", "[ [").replace("]]", "] ]")


def etiketle(metin, araliklar):
    """araliklar: (bas, son, tur); çakışanlardan ilk gelen kalır."""
    araliklar = sorted(araliklar, key=lambda a: (a[0], -(a[1] - a[0])))
    out, son = [], 0
    for bas, bit, tur in araliklar:
        if bas < son or bit <= bas:
            continue
        deger = metin[bas:bit]
        if "|" in deger or "]" in deger:
            continue
        out.append(temiz(metin[son:bas]))
        out.append("[[%s|%s]]" % (tur, temiz(deger)))
        son = bit
    out.append(temiz(metin[son:]))
    return "".join(out)


def wikiner():
    etiketler = getir(f"https://huggingface.co/datasets/{WIKI}/resolve/{WIKI_REV}/tags.lst").split()
    satirlar = []
    for ofs in range(0, 1000, 100):
        d = json.loads(getir(
            "https://datasets-server.huggingface.co/rows?dataset=" + WIKI +
            f"&config=default&split=test&offset={ofs}&length=100"))
        satirlar += [r["row"] for r in d["rows"]]
    out = []
    for i, r in enumerate(satirlar, 1):
        metin, araliklar, kisi = "", [], None
        for tok, t in zip(r["tokens"], r["tags"]):
            etiket = etiketler[t]
            if metin and not (tok[0] in BITISIK_ONCE or metin[-1] in BITISIK_SONRA):
                metin += " "
            bas = len(metin)
            metin += tok
            if etiket == "B-PERSON" or (etiket == "I-PERSON" and kisi is None):
                if kisi:
                    araliklar.append((kisi[0], kisi[1], "KISI"))
                kisi = [bas, len(metin)]
            elif etiket == "I-PERSON":
                kisi[1] = len(metin)
            else:
                if kisi:
                    araliklar.append((kisi[0], kisi[1], "KISI"))
                kisi = None
        if kisi:
            araliklar.append((kisi[0], kisi[1], "KISI"))
        grup = "pozitif" if araliklar else "zor_negatif"
        out.append(f"{grup}\tvikipedi\tw{i:04d}\t{etiketle(metin, araliklar)}")
    return out


def neonredact():
    satirlar = getir(f"https://huggingface.co/datasets/{NEON}/resolve/{NEON_REV}/data/train.jsonl").splitlines()
    out = []
    for i, satir in enumerate(satirlar):
        if i % 10:
            continue
        r = json.loads(satir)
        araliklar = [(e["start"], e["end"], NEON_TUR[e["label"]])
                     for e in r["entities"] if e["label"] in NEON_TUR]
        grup = "pozitif" if any(a[2] != "OZEL" for a in araliklar) else "zor_negatif"
        out.append(f"{grup}\tbelge\tn{i:05d}\t{etiketle(r['text'], araliklar)}")
    return out


def yaz(ad, baslik, satirlar):
    yol = os.path.join(KOK, ad)
    with open(yol, "w", encoding="utf-8", newline="\n") as f:
        f.write("# " + baslik + "\n")
        f.write("\n".join(satirlar) + "\n")
    print(f"{ad}: {len(satirlar)} satır")


if __name__ == "__main__":
    yaz("dis-wikiner-tr-test.tsv",
        f"Dış set: {WIKI} (rev {WIKI_REV[:7]}) test bölümü. Gerçek Vikipedi cümleleri; "
        "yalnız PERSON -> KISI. Lisans CC BY-SA 4.0. Üretim: bench/kaynak/dis_setler.py",
        wikiner())
    yaz("dis-neonredact-tr.tsv",
        f"Dış set: {NEON} (rev {NEON_REV[:7]}), her 10. satır. Sentetik, başka bir ekipten; "
        "kapsam dışı etiketler kaldırıldı. Lisans CC BY 4.0. Üretim: bench/kaynak/dis_setler.py",
        neonredact())
