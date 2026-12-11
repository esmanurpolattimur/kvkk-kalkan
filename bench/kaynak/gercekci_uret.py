# TR-Gerçekçi v1 üretici: elle yazılmış metinlerdeki {TCKN} gibi yer tutucuları
# geçerli checksum'lı sentetik değerlerle doldurur (tohum sabit).
import random, sys

R = random.Random(2026)

def digits(n): return ''.join(str(R.randrange(10)) for _ in range(n))

def tckn():
    d = [R.randrange(1, 10)] + [R.randrange(10) for _ in range(8)]
    d.append(((sum(d[0:9:2]) * 7 - sum(d[1:8:2])) % 10 + 10) % 10)
    d.append(sum(d) % 10)
    return ''.join(map(str, d))

def mod97(s):
    r = 0
    for c in s:
        r = (r * 10 + int(c)) % 97 if c.isdigit() else (r * 100 + ord(c) - 55) % 97
    return r

def iban():
    bban = digits(5) + '0' + digits(16)
    return 'TR%02d%s' % (98 - mod97(bban + 'TR00'), bban)

def g4(s): return ' '.join(s[i:i+4] for i in range(0, len(s), 4))

def luhn(body):
    s = 0
    for i, ch in enumerate(reversed(body)):
        d = int(ch)
        if i % 2 == 0:
            d *= 2
            if d > 9: d -= 9
        s += d
    return str((10 - s % 10) % 10)

def kart():
    p = R.choice(['4', '5' + str(R.randrange(1, 6)), '9792'])
    b = p + digits(15 - len(p))
    return b + luhn(b)

def valid_vkn(s):
    t = 0
    for i in range(9):
        tmp = (int(s[i]) + 9 - i) % 10
        if tmp == 0: continue
        v = (tmp * (1 << (9 - i))) % 9
        t += 9 if v == 0 else v
    return (10 - t % 10) % 10 == int(s[9])

def vkn():
    while True:
        n = digits(9)
        for d in range(10):
            if valid_vkn(n + str(d)): return n + str(d)

def bad_tckn():
    t = tckn(); return t[:10] + str((int(t[10]) + 1) % 10)

def bad_iban():
    i = iban(); return i[:-1] + str((int(i[-1]) + 3) % 10)

def bad_kart():
    k = kart(); return k[:-1] + str((int(k[-1]) + 1) % 10)

F = {'{TCKN}': tckn, '{VKN}': vkn, '{IBAN}': iban, '{IBANG}': lambda: g4(iban()),
     '{KART}': kart, '{KARTG}': lambda: g4(kart()), '{KARTT}': lambda: '-'.join(g4(kart()).split()),
     '{XTCKN}': bad_tckn, '{XIBAN}': bad_iban, '{XKART}': bad_kart}

src, out = sys.argv[1], sys.argv[2]
lines = []
n = {'pozitif': 0, 'zor_negatif': 0}
for raw in open(src, encoding='utf-8'):
    raw = raw.rstrip('\n')
    if not raw.strip() or raw.startswith('#'):
        continue
    grup, alan, metin = raw.split(' | ', 2)
    n[grup] += 1
    pre = 'g' if grup == 'pozitif' else 'n'
    for k, f in F.items():
        while k in metin:
            metin = metin.replace(k, f(), 1)
    assert '{' not in metin or 'json' in alan or 'kod' in alan, metin
    lines.append(f'{grup}\t{alan}\t{pre}{n[grup]:03d}\t{metin}')
with open(out, 'w', encoding='utf-8', newline='\n') as w:
    w.write('# TR-Gerçekçi v1 — elle yazılmış, şablonsuz karma kişisel veri seti (e-posta, sohbet, kayıt, kod). Değerler sentetik, checksum geçerli. Üretim: bench/kaynak/gercekci.txt\n')
    w.write('\n'.join(lines) + '\n')
print(len(lines), n)
