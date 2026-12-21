"""Ad modelinin eğitim verisini indirir ve egit biçimine çevirir.

Kullanım: python bench/kaynak/egitim_verisi.py <cikti-klasoru>
Çıktı: btx-train.jsonl (BTX24, CC-BY-4.0) ve wikiner-train.jsonl (turkish-wikiNER train, CC BY-SA 4.0).
Test bölümleri indirilmez; bkz. internal/detect/model/README.md."""
import json, sys, os, urllib.request, hashlib
out = sys.argv[1]
import time, urllib.error
def getir(url):
    for i in range(8):
        try:
            with urllib.request.urlopen(url, timeout=120) as r:
                return r.read()
        except urllib.error.HTTPError as e:
            if e.code != 429: raise
            time.sleep(5 * (i + 1))
    raise SystemExit("429")
BTX = "https://huggingface.co/datasets/BTX24/turkish-privacy-pii-ner/resolve/main/train.jsonl"
bp = os.path.join(out, "btx-train.jsonl")
b = open(bp, "rb").read() if os.path.exists(bp) else getir(BTX)
open(bp, "wb").write(b)
print("btx", len(b), hashlib.sha256(b).hexdigest()[:16])
WIKI = "turkish-nlp-suite/turkish-wikiNER"; REV = "99df1dd7f5a01d39cd5903e51e361d708cb2a5a6"
tags = getir(f"https://huggingface.co/datasets/{WIKI}/resolve/{REV}/tags.lst").decode().split()
BO = set(".,;:!?)]}%'’"); BS = set("([{")
rows = []
for ofs in range(0, 17967, 100):
    d = json.loads(getir(f"https://datasets-server.huggingface.co/rows?dataset={WIKI}&config=default&split=train&offset={ofs}&length=100"))
    time.sleep(0.5)
    rows += [r["row"] for r in d["rows"]]
with open(os.path.join(out, "wikiner-train.jsonl"), "w", encoding="utf-8") as f:
    for r in rows:
        text, spans, cur = "", [], None
        for tok, t in zip(r["tokens"], r["tags"]):
            e = tags[t]
            if text and not (tok[0] in BO or text[-1] in BS):
                text += " "
            s = len(text); text += tok
            if e == "B-PERSON" or (e == "I-PERSON" and cur is None):
                if cur: spans.append(cur)
                cur = [s, len(text)]
            elif e == "I-PERSON":
                cur[1] = len(text)
            else:
                if cur: spans.append(cur)
                cur = None
        if cur: spans.append(cur)
        f.write(json.dumps({"text": text, "label": [{"category": "private_person", "start": a, "end": b} for a, b in spans]}, ensure_ascii=False) + "\n")
print("wikiner", len(rows))
