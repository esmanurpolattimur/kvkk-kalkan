# docs/demo.svg üretir: python docs/demo_uret.py
# Akış, kalkan'ın gerçek davranışını gösterir (TCKN 10000000146 ve IBAN checksum'ı geçerli test değerleridir).
from xml.sax.saxutils import escape as e
W, CW = 920, 7.9  # her parça textLength ile sabitlenir: yazı tipi değişse de düzen bozulmaz
rows = [
    ("SEN YAZARSIN", "#94a3b8", [("Sayın ", 0), ("Ayşe Demir", 1), (", TC ", 0), ("10000000146", 1), (", IBAN ", 0), ("TR33 0006 1005 1978 6457 8413 26", 1), (". İadeyi onayla.", 0)],
     "↓ maskelendi: TCKN checksum ✓  IBAN mod-97 ✓"),
    ("MODEL GÖRÜR", "#38bdf8", [("Sayın ", 0), ("[KISI_1]", 2), (", TC ", 0), ("[TCKN_1]", 2), (", IBAN ", 0), ("[IBAN_1]", 2), (". İadeyi onayla.", 0)], None),
    ("MODEL YAZAR", "#38bdf8", [("[KISI_1]", 2), (" adına ", 0), ("[IBAN_1]", 2), (" hesabına iade onaylandı.", 0)],
     "↓ geri kondu (streaming dahil)"),
    ("SANA DÖNER", "#4ade80", [("Ayşe Demir", 1), (" adına ", 0), ("TR33 0006 1005 1978 6457 8413 26", 1), (" hesabına iade onaylandı.", 0)], None),
]
chips = [("Sağlık verisi → yerel model", "#a78bfa"), ("Prompt injection → uyarı", "#fbbf24"),
         ("API anahtarı → engel", "#f87171"), ("Hash zincirli denetim", "#4ade80")]
body, y = [], 66
for lab, col, parts, note in rows:
    body.append(f'<text x="28" y="{y}" fill="{col}" font-size="11" font-weight="700" letter-spacing="1.5">{e(lab)}</text>')
    x, ty = 28.0, y + 24
    for t, k in parts:
        w = len(t) * CW
        fill = {0: "#e2e8f0", 1: "#fecaca", 2: "#e0f2fe"}[k]
        if k:
            bg = "#7f1d1d" if k == 1 else "#075985"
            body.append(f'<rect x="{x-3:.1f}" y="{ty-15}" width="{w+6:.1f}" height="21" rx="4" fill="{bg}" opacity=".65"/>')
        body.append(f'<text x="{x:.1f}" y="{ty}" fill="{fill}" textLength="{w:.1f}" lengthAdjust="spacingAndGlyphs" xml:space="preserve">{e(t)}</text>')
        x += w
    y += 52
    if note:
        body.append(f'<text x="{W-28}" y="{y-4}" fill="#64748b" text-anchor="end" font-size="12">{e(note)}</text>')
        y += 14
body.append(f'<line x1="28" y1="{y-8}" x2="{W-28}" y2="{y-8}" stroke="#1e293b"/>')
x = 28.0
for t, c in chips:
    w = len(t) * 7.0 + 22
    body.append(f'<rect x="{x:.0f}" y="{y+6}" width="{w:.0f}" height="26" rx="13" fill="none" stroke="{c}" opacity=".85"/>'
                f'<text x="{x+11:.0f}" y="{y+24}" fill="{c}" font-size="12" textLength="{w-22:.0f}" lengthAdjust="spacingAndGlyphs">{e(t)}</text>')
    x += w + 10
H = y + 52
head = [f'<svg xmlns="http://www.w3.org/2000/svg" width="{W}" height="{H}" viewBox="0 0 {W} {H}" font-family="ui-monospace,SFMono-Regular,Menlo,Consolas,monospace" font-size="14">',
        '<title>KVKK Kalkanı: kişisel veri modele gitmeden maskelenir, cevapta geri konur</title>',
        f'<rect width="{W}" height="{H}" rx="14" fill="#0f172a"/>',
        '<circle cx="24" cy="22" r="6" fill="#f87171"/><circle cx="44" cy="22" r="6" fill="#fbbf24"/><circle cx="64" cy="22" r="6" fill="#4ade80"/>',
        f'<text x="{W/2}" y="27" fill="#64748b" text-anchor="middle" font-size="13">uygulamanız  →  kalkan  →  LLM (OpenAI · Claude · MCP)</text>']
open("docs/demo.svg", "w", encoding="utf-8", newline="\n").write("\n".join(head + body + ["</svg>\n"]))
