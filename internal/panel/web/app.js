// KVKK Kalkanı paneli. Bütün metinler textContent ile yazılır; kayıttan
// gelen hiçbir şey HTML olarak yorumlanmaz.
"use strict";

const TUR = {
  KISI: "Kişi adı", TCKN: "TC kimlik", VKN: "Vergi no", IBAN: "IBAN", KART: "Kart",
  TELEFON: "Telefon", EPOSTA: "E-posta", ADRES: "Adres", SIR: "Sır / anahtar",
  OZEL: "Özel nitelikli", ENJEKSIYON: "Prompt enjeksiyonu",
};
const KATEGORI = {
  kisisel: ["Kişisel veri", "Ad, TC kimlik, VKN, IBAN, kart, telefon, e-posta, adres"],
  ozel_nitelikli: ["Özel nitelikli veri", "Sağlık, din, siyasi görüş… (KVKK md. 6)"],
  sir: ["Sır ve anahtar", "API anahtarı, parola, özel anahtar"],
  enjeksiyon: ["Prompt enjeksiyonu", "Araç çıktılarındaki talimatlar"],
};
const EYLEM = {
  maskele: "Maskele", engelle: "Engelle", yerel: "Yerel modele yönlendir",
  uyar: "Gönder, uyarı kaydet", izin: "Olduğu gibi gönder",
};
const AYRINTI = {
  model: "Gömülü ad modeli", sozluk: "Ad sözlüğü", unvan: "Unvandan sonra gelen ad",
  hitap: "Hitaptan önce gelen ad", ek: "Kesme işaretli ek", selam: "Selamlamadan sonra",
  ile: "“ile” bağlacı", kisaltma: "Ad ve soyadı baş harfi", alan: "Ad alanı (Ad: …)",
  gizlenmis: "Gizlenmiş yazım", luhn: "Luhn doğrulaması", mod97: "MOD-97 doğrulaması",
};
const KURAL = {
  TCKN: "Kontrol basamakları geçerli", VKN: "Kontrol basamağı geçerli", IBAN: "MOD-97 doğrulaması geçerli",
  KART: "Luhn doğrulaması geçerli", TELEFON: "Telefon biçimi", EPOSTA: "E-posta biçimi",
};
const ORNEK = "Sayın Ayşe Demir, TC 10000000146, IBAN TR33 0006 1005 1978 6457 8413 26 hesabına iade onaylansın mı? " +
  "Dosyayı Doruk Tezcan hazırladı; sorular için doruk.tezcan [at] ornek.com.tr adresine yazabilirsiniz.";

const $ = (id) => document.getElementById(id);
const fmt = (n) => Number(n || 0).toLocaleString("tr-TR");
function el(tag, props, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k === "class") e.className = v;
    else if (k === "text") e.textContent = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v === true ? "" : v);
  }
  for (const c of kids.flat()) if (c != null && c !== false) e.append(c.nodeType ? c : document.createTextNode(String(c)));
  return e;
}
const clear = (node, ...kids) => { node.replaceChildren(...kids.flat().filter(Boolean)); return node; };

let politika = null;
const ARALIK = {
  s4: ["saat=4", "Son 4 saat", true], s12: ["saat=12", "Son 12 saat", true], s24: ["saat=24", "Son 24 saat", true],
  g7: ["gun=7", "Son 7 gün", false], g30: ["gun=30", "Son 30 gün", false], all: ["gun=0", "Tüm kayıt", false],
};
let aralik = ARALIK[localStorage.getItem("kalkan.aralik")] ? localStorage.getItem("kalkan.aralik") : "g7";
let sonOzet = null;
const suzgec = JSON.parse(localStorage.getItem("kalkan.suzgec") || '{"acik":true,"engel":true,"enjeksiyon":true}');
let poll = null;

function hataGoster(msg) {
  const t = $("hata");
  t.textContent = msg;
  t.hidden = false;
  clearTimeout(hataGoster.t);
  hataGoster.t = setTimeout(() => (t.hidden = true), 5000);
}

async function api(path, opts) {
  const r = await fetch("api/" + path, opts);
  // Tek oturum açma (Kurumsal): oturum yoksa ya da süresi dolduysa girişe.
  if (r.status === 401 && r.headers.get("X-Kalkan-SSO") === "giris") {
    location.href = "sso/giris";
    throw new Error("oturum açılıyor…");
  }
  if (!r.ok) throw new Error((await r.text()).trim() || r.statusText);
  return r.json();
}

// Lisans durumu sürüm yazısının yanında görünür.
function lisansYazi(l) {
  if (!l) return "";
  if (l.doldu) return " · lisans süresi doldu (Topluluk)";
  if (l.paket === "topluluk") return " · Topluluk";
  return " · " + l.ad + (l.yakinda ? " · " + l.kalan_gun + " gün kaldı" : "");
}

// Kullanıcı girişi açıksa (Ekip) kim olduğun sürüm yazısının yanında görünür.
let ben = null;
async function benYukle() {
  try {
    ben = await api("ben");
  } catch (e) {
    ben = null;
  }
}
async function cikisYap() {
  await fetch("sso/cikis", { method: "POST", headers: { "X-Kalkan-Panel": "1" } });
  location.href = "sso/giris";
}
function benYazi() {
  $("cikis").hidden = !(ben && ben.sso);
  if (!ben || !ben.kullanicilar) return "";
  return " · " + ben.ad + " (" + (ben.rol === "yonetici" ? "yönetici" : "izleyici") + ")";
}

function durum(ok, surum) {
  const d = $("durum");
  d.classList.toggle("ok", ok);
  d.classList.toggle("bad", !ok);
  $("durum-yazi").textContent = ok ? "Ağ geçidi çalışıyor" : "Ağ geçidine ulaşılamıyor";
  if (surum) $("surum").textContent = surum;
}

function hedefTuru(ad) {
  if (ad.startsWith("mcp:")) return "MCP aracı";
  const h = politika?.hedefler?.find((t) => t.Ad === ad);
  if (!h) return "tanımsız";
  return h.Tur === "yerel" ? "Yerel" : "Bulut";
}

function donemYazi(g) {
  return { 1: "Bugün", 7: "Son 7 gün", 30: "Son 30 gün" }[g] || (g ? `Son ${g} gün` : "Tüm kayıt");
}

// Bulunan değerleri dört kovaya ayırır (enjeksiyon sinyalleri hariç).
function kovalar(turler) {
  const k = { mask: 0, local: 0, block: 0, open: 0, kisiselMask: 0, kisiselOpen: 0 };
  for (const t of turler || []) {
    if (t.Kategori === "enjeksiyon") continue;
    k.mask += t.Maskelenen; k.local += t.YereleAcik; k.block += t.Engellenen; k.open += t.BulutaAcik;
    if (t.Kategori === "kisisel" || t.Kategori === "ozel_nitelikli") {
      k.kisiselMask += t.Maskelenen; k.kisiselOpen += t.BulutaAcik;
    }
  }
  return k;
}

function oran(a, b) {
  if (!b) return "%100";
  const p = (a / b) * 100;
  const s = p >= 99.95 && a < b ? "99,9" : p.toLocaleString("tr-TR", { maximumFractionDigits: 1 });
  return "%" + s;
}

function zaman(iso) {
  const d = new Date(iso);
  const now = new Date();
  const saat = d.toLocaleTimeString("tr-TR", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  if (d.toDateString() === now.toDateString()) return saat;
  return d.toLocaleDateString("tr-TR", { day: "2-digit", month: "2-digit" }) + " " + saat.slice(0, 5);
}

/* ---------- Genel bakış ---------- */

const SVGNS = "http://www.w3.org/2000/svg";
// Dilim başına yığılmış sütunlar çizer. seriler: [[alan, renk], ...]
function grafik(kutu, dilimler, seriler, etiket) {
  const W = 480, H = 96, n = dilimler.length || 1, gap = 3;
  const bw = (W - gap * (n - 1)) / n;
  const top = Math.max(1, ...dilimler.map((d) => seriler.reduce((s, [k]) => s + d[k], 0)));
  const svg = document.createElementNS(SVGNS, "svg");
  svg.setAttribute("viewBox", `0 0 ${W} ${H}`);
  svg.setAttribute("preserveAspectRatio", "none");
  svg.setAttribute("role", "img");
  svg.setAttribute("aria-label", etiket);
  const base = document.createElementNS(SVGNS, "rect");
  Object.entries({ x: 0, y: H - 1, width: W, height: 1, fill: "#D8D8D4" }).forEach(([k, v]) => base.setAttribute(k, v));
  svg.append(base);
  dilimler.forEach((d, i) => {
    let y = H - 1;
    for (const [k, renk] of seriler) {
      if (!d[k]) continue;
      const h = Math.max(2, (d[k] / top) * (H - 6));
      y -= h;
      const r = document.createElementNS(SVGNS, "rect");
      Object.entries({ x: i * (bw + gap), y, width: bw, height: h, rx: 1.5, fill: renk }).forEach(([a, v]) => r.setAttribute(a, v));
      const t = document.createElementNS(SVGNS, "title");
      t.textContent = `${new Date(d.bas).toLocaleString("tr-TR", { dateStyle: "short", timeStyle: "short" })}: ${fmt(d[k])}`;
      r.append(t);
      svg.append(r);
    }
  });
  clear(kutu, svg);
}

function metrikler(kutu, liste) {
  clear(kutu, liste.map(([ad, deger, renk, kotu]) =>
    el("div", { class: "metric" + (kotu && deger ? " bad" : "") },
      el("div", { class: "k" }, renk && el("span", { class: "sw", style: null }), ad),
      el("div", { class: "v", text: fmt(deger) }))));
  [...kutu.querySelectorAll(".sw")].forEach((sw, i) => (sw.style.background = liste[i][2]));
}

async function genelYukle() {
  let o;
  try {
    o = await api("ozet?" + ARALIK[aralik][0]);
  } catch (e) {
    durum(false);
    return;
  }
  sonOzet = o;
  if (ben === null) await benYukle();
  durum(true, (o.surum || "") + lisansYazi(o.lisans) + benYazi());
  for (const b of document.querySelectorAll("[data-aralik]")) b.setAttribute("aria-pressed", String(b.dataset.aralik === aralik));
  $("g-eyebrow").textContent = ARALIK[aralik][1];
  kurulumCiz();
  uyarilarCiz();
  gecitlerYukle();

  if (!o.denetim) {
    $("g-baslik").textContent = "Denetim kaydı kapalı.";
    clear($("g-alt"), "Sayılar denetim kaydından gelir. Politikada ", el("span", { class: "mono", text: "denetim.dosya" }), " ayarını açın.");
    $("g-bos").hidden = true; $("g-dolu").hidden = true;
    return;
  }
  const bos = o.bos || !o.kayit;
  $("g-bos").hidden = !bos;
  $("g-dolu").hidden = bos;
  if (bos) {
    $("g-baslik").textContent = o.toplam_kayit ? "Bu aralıkta istek yok." : "Kalkan hazır, ilk isteği bekliyor.";
    $("g-alt").textContent = "";
    return;
  }

  $("g-eyebrow").textContent = [ARALIK[aralik][1], fmt(o.kayit) + " istek", o.oturum ? fmt(o.oturum) + " oturum" : ""].filter(Boolean).join(" · ");
  const k = kovalar(o.turler);
  const bulutaGiden = k.kisiselMask + k.kisiselOpen;
  if (k.kisiselMask > 0) $("g-baslik").textContent = `${fmt(k.kisiselMask)} kişisel veri modele ulaşmadan maskelendi.`;
  else if (o.bulgu > 0) $("g-baslik").textContent = `${fmt(o.bulgu)} hassas değer bulundu.`;
  else $("g-baslik").textContent = `${fmt(o.kayit)} istek tarandı, kişisel veri bulunmadı.`;
  const alt = [];
  if (bulutaGiden) alt.push(`Buluta giden kişisel verinin ${oran(k.kisiselMask, bulutaGiden)}'i maskelendi. `);
  if (k.kisiselOpen) alt.push(el("span", { class: "bad", text: `${fmt(k.kisiselOpen)} değer maskelenmeden buluta gitti.` }));
  else if (bulutaGiden) alt.push("Maskelenmeden buluta giden kişisel veri yok.");
  clear($("g-alt"), alt);

  // grafikler
  const kisa = ARALIK[aralik][2];
  const bas = o.dilimler?.[0]?.bas;
  for (const ax of document.querySelectorAll(".g-ax-bas")) {
    ax.textContent = bas ? new Date(bas).toLocaleString("tr-TR", kisa ? { hour: "2-digit", minute: "2-digit" } : { day: "numeric", month: "short" }) : "";
  }
  const dil = (o.dilimler || []).map((d) => ({ ...d, gecen: d.istek - d.engellenen }));
  const engel = dil.reduce((t, d) => t + d.engellenen, 0);
  metrikler($("g-m-istek"), [["Geçen", o.kayit - engel, "#FF5A1F"], ["Engellenen", engel, "#121316"]]);
  grafik($("g-ch-istek"), dil, [["gecen", "#FF5A1F"], ["engellenen", "#121316"]], "Zamana göre istekler");
  metrikler($("g-m-veri"), [["Maskelenen", k.mask, "#FF5A1F"], ["Maskelenmeden gitti", k.open, "#B3261E", true]]);
  grafik($("g-ch-veri"), dil, [["maskelenen", "#FF5A1F"], ["acik", "#B3261E"]], "Zamana göre maskelenen ve maskelenmeden giden veri");

  // türler
  const turler = (o.turler || []).filter((t) => t.Kategori !== "enjeksiyon").slice(0, 8);
  const top = Math.max(1, ...turler.map((t) => t.Toplam));
  clear($("g-turler"), turler.length ? turler.map((t) => {
    const fill = el("div", { class: "fill" });
    fill.style.width = Math.max(2, Math.round((t.Toplam / top) * 100)) + "%";
    return el("div", { class: "bar" }, el("div", { text: TUR[t.Tur] || t.Tur }), el("div", { class: "track" }, fill), el("div", { class: "n", text: fmt(t.Toplam) }));
  }) : el("p", { class: "none", text: "Bu dönemde bulgu yok." }));

  // hedefler
  clear($("g-hedefler"), (o.hedefler || []).slice(0, 6).map((h) =>
    el("div", { class: "row" },
      el("div", null, el("div", { class: "name", text: h.Ad }), el("div", { class: "sub", text: hedefTuru(h.Ad) })),
      el("div", { class: "muted", text: fmt(h.Sayi) + " istek" }))));

  const z = o.zincir || {};
  const zc = $("g-zincir");
  zc.className = "chain " + (z.Saglam ? "ok" : "bad");
  clear(zc, z.Saglam
    ? [el("b", { text: "Kayıt zinciri sağlam" }), ` · ${fmt(z.Dogrulanan)} kayıt doğrulandı`]
    : [el("b", { text: "Kayıt zinciri bozuk" }), " · " + (z.Hata || "")]);

  // son istekler
  const rows = (o.son || []).map((r) => {
    if (r.eylem === "politika_degisti") {
      return el("tr", null,
        el("td", { class: "when", text: zaman(r.zaman) }),
        el("td", null, el("div", { class: "res-strong", text: "Panel" }), el("div", { class: "muted small", text: "Politika" })),
        el("td", { class: "muted", text: r.gerekce || "" }),
        el("td", null, el("div", { class: "res-strong", text: "Politika değişti" })));
    }
    const chips = r.bulgular.map((b) => {
      const name = TUR[b.tur] || b.tur;
      const all = b.maskelenen === b.sayi;
      const cls = all ? "chip" : (b.kategori === "kisisel" || b.kategori === "ozel_nitelikli") && r.acik && r.hedef_turu !== "yerel" ? "chip bad" : "chip plain";
      return el("span", { class: cls, text: name + (b.sayi > 1 ? " ×" + b.sayi : "") });
    });
    const maskeli = r.bulgular.reduce((s, b) => s + b.maskelenen, 0);
    let sonuc;
    if (r.eylem === "engellendi") sonuc = el("div", null, el("div", { class: "res-strong", text: "Engellendi" }), r.gerekce && el("div", { class: "muted small", text: r.gerekce }));
    else if (r.acik) sonuc = el("div", { class: "res-bad", text: `${r.acik} maskelenmeden gitti` });
    else if (r.hedef_turu === "yerel") sonuc = el("div", { text: "Yerel modelde işlendi" });
    else if (maskeli) sonuc = el("div", { text: `${maskeli} maskelendi` });
    else sonuc = el("div", { class: "muted", text: r.bulgular.length ? "Olduğu gibi gitti" : "Temiz" });
    if (r.uyarilar?.length) sonuc.append(el("div", { class: "muted small", text: "Uyarı: " + r.uyarilar.join(", ") }));
    return el("tr", null,
      el("td", { class: "when", text: zaman(r.zaman) }),
      el("td", null, el("div", { class: "res-strong", text: r.hedef || "—" }), el("div", { class: "muted small", text: hedefTuru(r.hedef || "") })),
      el("td", null, chips.length ? el("div", { class: "chips" }, chips) : el("span", { class: "muted", text: "Bulgu yok" })),
      el("td", null, sonuc));
  });
  clear($("g-son"), rows.length ? rows : el("tr", { class: "empty-row" }, el("td", { colspan: "4", text: "Bu dönemde istek yok." })));
}

/* ---------- Kurulum ve uyarılar ---------- */

function kurulumAdimi() {
  if (!sonOzet?.toplam_kayit) return 2;
  if (!localStorage.getItem("kalkan.politikaGoruldu")) return 3;
  if (!localStorage.getItem("kalkan.raporIndi")) return 4;
  return 5;
}

function kod(etiket, metin) {
  const b = el("button", { type: "button", class: "copy", text: "Kopyala" });
  b.addEventListener("click", async () => {
    try { await navigator.clipboard.writeText(metin); b.textContent = "Kopyalandı"; } catch { b.textContent = "Kopyalanamadı"; }
    setTimeout(() => (b.textContent = "Kopyala"), 1800);
  });
  return el("div", { class: "code" }, el("span", { class: "lbl-c", text: etiket }), metin, b);
}

function kurulumCiz() {
  const adim = kurulumAdimi();
  const atla = Number(localStorage.getItem("kalkan.kurulumAtla") || 0);
  const kutu = $("g-kurulum");
  kutu.hidden = adim > 4 || atla >= adim;
  if (kutu.hidden) return;
  const adres = `http://${location.host}`;
  const icerik = {
    2: ["Uygulamanı bağla", [
      el("p", { text: "Uygulamanın yapay zekâ adresini Kalkan'a çevir. İlk istek geçtiğinde bu adım kendiliğinden tamamlanır." }),
      kod("OpenAI uyumlu (Python)", `OpenAI(base_url="${adres}/v1")`),
      kod("Claude Code", `ANTHROPIC_BASE_URL=${adres} claude`),
    ]],
    3: ["Politikayı gözden geçir", [
      el("p", { text: "Her veri türü için ne yapılacağını kontrol et. Varsayılan ayarlar KVKK için güvenli başlangıç noktasıdır." }),
      el("a", { href: "#politika", class: "btn small-btn", text: "Politikayı aç" }),
    ]],
    4: ["İlk denetim raporunu indir", [
      el("p", { text: "Denetçiye ya da veri sorumlusuna verilebilecek raporu bir kez indirip içeriğine bak." }),
      el("a", { href: "#rapor", class: "btn small-btn", text: "Rapor sayfasına git" }),
    ]],
  }[adim];
  $("k-baslik").textContent = icerik[0];
  $("k-adim").textContent = `Adım ${adim} / 4`;
  clear($("k-ilerleme"), [1, 2, 3, 4].map((i) => el("span", { class: i < adim ? "done" : i === adim ? "now" : "" })));
  clear($("k-govde"), icerik[1]);
}

const UYARI = {
  acik: ["Maskelenmeden gitti", "ic-acik", "!"],
  engel: ["Engellendi", "ic-engel", "×"],
  enjeksiyon: ["Enjeksiyon uyarısı", "ic-enj", "⚑"],
};

function uyarilarCiz() {
  const o = sonOzet;
  const sayilar = o?.uyari_sayilari || {};
  for (const b of document.querySelectorAll("[data-say]")) b.textContent = fmt(sayilar[b.dataset.say] || 0);
  const liste = (o?.uyarilar || []).filter((u) => suzgec[u.tur] !== false);
  $("u-sayi").textContent = fmt(Object.keys(UYARI).filter((t) => suzgec[t] !== false).reduce((s, t) => s + (sayilar[t] || 0), 0));
  clear($("u-liste"), liste.length ? liste.slice(0, 12).map((u) => el("div", { class: "u-item" },
    el("span", { class: "ic " + UYARI[u.tur][1], "aria-hidden": "true", text: UYARI[u.tur][2] }),
    el("div", null,
      el("div", { class: "t1", text: UYARI[u.tur][0] }),
      el("div", { class: "t2", text: [zaman(u.zaman), u.hedef, u.aciklama].filter(Boolean).join(" · ") })))) :
    el("div", { class: "u-empty" }, el("b", { text: "Her şey yolunda" }), el("span", { text: "Bu aralıkta seçili türde uyarı yok." })));
}

/* ---------- Metin dene ---------- */

function onizle(v) {
  const r = [...v];
  if (r.length <= 4) return "•".repeat(r.length);
  const keep = r.length > 12 ? 3 : 2;
  return r.slice(0, keep).join("") + "•".repeat(r.length - 2 * keep) + r.slice(-keep).join("");
}

function sec(no) {
  for (const n of document.querySelectorAll("#v-dene [data-no]")) {
    const on = n.dataset.no === String(no);
    if (n.tagName === "BUTTON") n.setAttribute("aria-pressed", String(on));
    else n.classList.toggle("on", on);
  }
}

async function dene(ev) {
  ev?.preventDefault();
  const metin = $("d-metin").value;
  if (!metin.trim()) { $("d-metin").focus(); return; }
  let o;
  try {
    o = await api("dene", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Kalkan-Panel": "1" },
      body: JSON.stringify({ metin, rota: $("d-rota").value }),
    });
  } catch (e) {
    hataGoster("Taranamadı: " + e.message);
    return;
  }
  $("d-sonuc").hidden = false;
  const bulgular = o.orijinal.filter((s) => s.tur);
  const tokenOf = {};
  for (const s of o.maskeli || []) if (s.no) tokenOf[s.no] = s.token || "";
  const maskeSayi = Object.values(tokenOf).filter(Boolean).length;

  const pill = $("d-karar");
  let cls, yazi;
  if (o.engellendi) { cls = "block"; yazi = "İstek engellenir"; }
  else if (o.hedef_turu === "yerel") { cls = "ok"; yazi = "Yerel modele yönlendirilir"; }
  else if (maskeSayi) { cls = "mask"; yazi = `${maskeSayi} değer maskelenir`; }
  else if (bulgular.length) { cls = "bad"; yazi = "Maskelenmeden gider"; }
  else { cls = "ok"; yazi = "Kişisel veri bulunmadı"; }
  pill.className = "pill " + cls;
  pill.textContent = yazi;
  const meta = [`Hedef: ${o.hedef || "—"}`, `${o.sure_ms.toLocaleString("tr-TR", { maximumFractionDigits: 1 })} ms`];
  if (o.gerekce) meta.push(o.gerekce);
  if (o.uyarilar.length) meta.push("Uyarı: " + o.uyarilar.join(", "));
  $("d-meta").textContent = meta.join(" · ");

  const span = (s, masked) => {
    if (!s.tur) return document.createTextNode(s.metin);
    const k = s.tur === "OZEL" ? " k-ozel" : s.tur === "ENJEKSIYON" ? " k-enj" : "";
    const e = el("span", { class: (masked && s.token ? "tok" : "f") + k, "data-no": s.no, title: TUR[s.tur] || s.tur, text: s.metin });
    e.addEventListener("click", () => sec(s.no));
    return e;
  };
  clear($("d-orijinal"), o.orijinal.map((s) => span(s, false)));
  clear($("d-maskeli"), o.engellendi
    ? el("span", { class: "blocked", text: "Hiçbir şey gönderilmez. " + (o.gerekce || "") })
    : o.hedef_turu === "yerel"
      ? (o.maskeli || []).map((s) => span(s, true)).concat(el("span", { class: "blocked", text: "\n(Yerel modele gider; buluta çıkmaz.)" }))
      : (o.maskeli || []).map((s) => span(s, true)));

  clear($("d-bulgular"), bulgular.length ? bulgular.map((s) => {
    const tok = tokenOf[s.no];
    let durumYazi = tok || (o.engellendi ? "engellendi" : s.tur === "OZEL" || s.tur === "ENJEKSIYON" ? "belge sinyali" : o.hedef_turu === "yerel" ? "yerelde kalır" : "maskelenmedi");
    const notMasked = !tok && !o.engellendi && o.hedef_turu !== "yerel" && s.tur !== "ENJEKSIYON";
    return el("button", { type: "button", class: "find", "data-no": s.no, "aria-pressed": "false", onclick: () => sec(s.no) },
      el("span", { class: "top-line" }, el("span", { class: "tk" + (notMasked ? " not" : ""), text: durumYazi }), el("span", { class: "kind", text: TUR[s.tur] || s.tur })),
      el("span", { class: "how", text: AYRINTI[s.ayrinti] || (s.ayrinti ? s.ayrinti.replaceAll("_", " ") : KURAL[s.tur] || "Kural") }),
      el("span", { class: "val", text: onizle(s.metin) }));
  }) : el("p", { class: "none", text: "Bu metinde kişisel veri, sır ya da enjeksiyon bulunmadı." }));
  if (bulgular.length) sec(bulgular[0].no);
}

/* ---------- Politika ---------- */

const HAZIR = {
  kvkk: { kisisel: "maskele", ozel_nitelikli: "yerel", sir: "engelle", enjeksiyon: "uyar", yerelde_maskele: false },
  siki: { kisisel: "maskele", ozel_nitelikli: "engelle", sir: "engelle", enjeksiyon: "engelle", yerelde_maskele: true },
  izle: { kisisel: "uyar", ozel_nitelikli: "uyar", sir: "uyar", enjeksiyon: "uyar", yerelde_maskele: false },
};
// [risk mi, açıklama]
function etki(c, a) {
  const yerelYok = !politika.openai.yerel || !politika.anthropic.yerel;
  const t = {
    kisisel: { izin: [1, "Kişisel veri olduğu gibi buluta gider ve kayda işlenmez."], uyar: [1, "Kişisel veri maskelenmeden buluta gider; yalnız kayda işlenir."],
      engelle: [0, "Kişisel veri içeren her istek reddedilir."], yerel: [0, "Kişisel veri içeren istekler yerel modele gider."], maskele: [0, "Değerler belirteçle değiştirilir, yanıtta geri yerleştirilir."] },
    ozel_nitelikli: { izin: [1, "KVKK md. 6 verisi buluta gider."], uyar: [1, "KVKK md. 6 verisi buluta gider; yalnız kayda işlenir."],
      engelle: [0, "Özel nitelikli veri içeren istekler reddedilir."], yerel: [0, "İstek yerel modele gider, buluta çıkmaz." + (yerelYok ? " Yerel hedefi olmayan API'de istek engellenir." : "")] },
    sir: { izin: [1, "API anahtarları ve parolalar buluta gider."], uyar: [1, "Sırlar buluta gider; yalnız kayda işlenir."], maskele: [0, "Sır belirteçle değiştirilip gider."],
      engelle: [0, "Sır içeren istekler reddedilir."], yerel: [0, "Sır içeren istekler yerel modele gider."] },
    enjeksiyon: { izin: [1, "Enjeksiyon girişimleri işaretlenmez."], uyar: [0, "İstek gider; modele ve kayda uyarı eklenir."],
      engelle: [0, "Talimat içeren araç çıktıları reddedilir."], yerel: [0, "Şüpheli istekler yerel modele gider."] },
  };
  return t[c]?.[a] || [0, ""];
}

let taslak = null;
function farklar() {
  const out = [];
  for (const c of Object.keys(KATEGORI)) {
    if (taslak.kategoriler[c] !== politika.kategoriler[c]) out.push([c, politika.kategoriler[c], taslak.kategoriler[c]]);
  }
  if (taslak.yerelde_maskele !== politika.yerelde_maskele) out.push(["yerelde_maskele", politika.yerelde_maskele, taslak.yerelde_maskele]);
  return out;
}
function farkYazi(f) {
  if (f[0] === "yerelde_maskele") return "Yerelde maskeleme: " + (f[2] ? "açık" : "kapalı");
  return `${KATEGORI[f[0]][0]}: ${EYLEM[f[1]] || f[1]} → ${EYLEM[f[2]] || f[2]}`;
}

function politikaCiz() {
  const edit = politika.duzenlenebilir;
  $("p-aciklama").textContent = edit
    ? `Değişiklikler kaydedildiği anda yürürlüğe girer, ${politika.dosya || "yapılandırma"} dosyasına yazılır ve denetim kaydına işlenir.`
    : ben && ben.kullanicilar && ben.rol !== "yonetici"
      ? "İzleyici rolündesiniz: politikayı görebilir, değiştiremezsiniz. Değişiklik için yönetici rolünde bir kullanıcıyla girin."
      : "Bu modda politika yalnız görüntülenir.";
  $("p-hazir-kutu").hidden = !edit;
  $("p-yerelde").disabled = !edit;
  $("p-yerelde").checked = taslak.yerelde_maskele;

  clear($("p-kurallar"), Object.keys(KATEGORI).map((c) => {
    const a = taslak.kategoriler[c];
    const [risk, aciklama] = etki(c, a);
    const sel = el("select", { "aria-label": KATEGORI[c][0], disabled: !edit });
    for (const o of politika.izinli[c] || [a]) sel.append(el("option", { value: o, text: EYLEM[o] || o }));
    sel.value = a;
    sel.addEventListener("change", () => { taslak.kategoriler[c] = sel.value; $("p-hazir").value = ""; politikaCiz(); });
    return el("tr", { class: a !== politika.kategoriler[c] ? "changed" : "" },
      el("th", { scope: "row" }, el("div", { class: "res-strong", text: KATEGORI[c][0] }), el("div", { class: "muted small", text: KATEGORI[c][1] })),
      el("td", null, sel, aciklama && el("div", { class: risk ? "risk" : "hint", text: aciklama })));
  }));

  const f = farklar();
  $("p-bar").hidden = !f.length;
  $("p-bar-baslik").textContent = f.length === 1 ? "1 kaydedilmemiş değişiklik" : `${f.length} kaydedilmemiş değişiklik`;
  $("p-bar-ayrinti").textContent = f.map(farkYazi).join(" · ");

  const rota = (ad, r) => el("div", { class: "row" },
    el("div", null, el("div", { class: "name", text: ad }), el("div", { class: "sub", text: r.yerel ? `Yerel hedef: ${r.yerel}` : "Yerel hedef yok" })),
    el("div", { class: "mono", text: r.varsayilan || "—" }));
  clear($("p-rotalar"),
    rota("OpenAI uyumlu", politika.openai),
    rota("Anthropic", politika.anthropic),
    el("div", { class: "row" }, el("div", null, el("div", { class: "name", text: "Denetim kaydı" }), el("div", { class: "sub", text: "HMAC zincirli, değer yazılmaz" })), el("div", { class: "mono", text: politika.denetim || "kapalı" })));
  const oz = politika.ozel_kurallar || [];
  $("p-ozel-kutu").hidden = !oz.length;
  $("p-ozel-not").textContent = politika.ozel_etkin
    ? "Kategorisinin eylemi uygulanır. Kurallar politika dosyasında değiştirilir."
    : "Kurumsal lisans gerektirir; şu an çalışmıyor.";
  clear($("p-ozel"), oz.map((k) => el("div", { class: "row" },
    el("div", null, el("div", { class: "name mono", text: k.ad }), el("div", { class: "sub", text: k.bicim })),
    el("div", { class: "muted", text: (KATEGORI[k.kategori] || [k.kategori])[0] }))));
  clear($("p-hedefler"), politika.hedefler.map((h) =>
    el("div", { class: "row" },
      el("div", null, el("div", { class: "name", text: h.Ad }), el("div", { class: "sub mono", text: h.URL })),
      el("div", { class: h.Tur === "yerel" ? "res-strong" : "muted", text: (h.Tur === "yerel" ? "Yerel" : "Bulut") + (h.API === "anthropic" ? " · Anthropic" : "") }))));
}

function taslakSifirla() {
  taslak = { kategoriler: { ...politika.kategoriler }, yerelde_maskele: politika.yerelde_maskele };
  $("p-hazir").value = "";
}

async function politikaKaydet() {
  const f = farklar();
  if (!f.length) return;
  const riskler = f.filter((x) => x[0] !== "yerelde_maskele" && etki(x[0], x[2])[0]);
  if (riskler.length && !confirm("Bu değişiklik korumayı zayıflatır:\n\n" + riskler.map((x) => "• " + farkYazi(x) + "\n  " + etki(x[0], x[2])[1]).join("\n") + "\n\nYine de uygulansın mı?")) return;
  const btn = $("p-kaydet");
  btn.disabled = true;
  try {
    politika = await api("politika", {
      method: "PUT",
      headers: { "Content-Type": "application/json", "X-Kalkan-Panel": "1" },
      body: JSON.stringify(taslak),
    });
    taslakSifirla();
    politikaCiz();
    bilgi("Kaydedildi ve uygulandı" + (politika.dosya ? ` (${politika.dosya})` : ""));
  } catch (e) {
    hataGoster("Kaydedilemedi: " + e.message);
  } finally {
    btn.disabled = false;
  }
}

function bilgi(msg) {
  hataGoster(msg);
  $("hata").classList.add("ok");
  setTimeout(() => $("hata").classList.remove("ok"), 5000);
}

async function politikaYukle() {
  try {
    politika = await api("politika");
  } catch (e) {
    durum(false);
    hataGoster("Politika okunamadı: " + e.message);
    return;
  }
  durum(true, politika.surum);
  if (!taslak || !farklar().length) taslakSifirla();
  politikaCiz();
}

/* ---------- Ağ geçitleri (Ekip) ---------- */

let gecitZamani = 0, gecitAralik = "";
async function gecitlerYukle() {
  // Uzak ağ geçitleri 30 saniyede bir sorulur; dönem değişince hemen.
  if (Date.now() - gecitZamani < 30000 && gecitAralik === aralik) return;
  gecitZamani = Date.now(); gecitAralik = aralik;
  let a;
  try { a = await api("gecitler?" + ARALIK[aralik][0]); } catch (e) { return; }
  $("g-gecit-kart").hidden = !a.etkin;
  if (!a.etkin) return;
  clear($("g-gecit"), a.gecitler.map((g) => {
    const ok = g.durum === "tamam";
    const durumYazi = ok ? (g.zincir_saglam ? "Çalışıyor" : "Zincir sorunlu") : (g.hata || "Hata");
    return el("tr", null,
      el("th", { scope: "row", class: "l", title: g.url || "", text: g.ad }),
      el("td", { text: ok ? fmt(g.kayit) : "–" }), el("td", { text: ok ? fmt(g.maskelenen) : "–" }),
      el("td", { text: ok ? fmt(g.engellenen) : "–" }),
      el("td", { class: ok && g.buluta_acik ? "bad" : "", text: ok ? fmt(g.buluta_acik) : "–" }),
      el("td", { class: "l" }, el("span", { class: "pill " + (ok && g.zincir_saglam ? "ok" : "bad"), text: durumYazi })));
  }));
}

/* ---------- Rapor ---------- */

async function raporYukle() {
  const g = Number($("r-gun").value);
  const b = document.querySelector("input[name=bicim]:checked").value;
  $("r-indir").href = `api/rapor?gun=${g}&bicim=${b}`;
  let o;
  try { o = await api("ozet?gun=" + g); } catch (e) { hataGoster("Özet okunamadı: " + e.message); return; }
  $("r-donem").textContent = donemYazi(g) + "\nKVKK Kalkanı " + (o.surum || "");
  $("r-indir").toggleAttribute("aria-disabled", !o.denetim);
  $("r-verbis").href = `api/verbis?gun=${g}`;
  $("r-verbis").hidden = $("r-verbis-not").hidden = !(o.verbis && o.denetim);
  if (!o.denetim || o.bos || !o.kayit) {
    $("r-ozet").textContent = o.denetim ? "Bu dönemde kayıt yok." : "Denetim kaydı kapalı.";
    clear($("r-tablo")); clear($("r-toplam")); $("r-zincir").textContent = "";
    return;
  }
  const k = kovalar(o.turler);
  const bulutaGiden = k.kisiselMask + k.kisiselOpen;
  $("r-ozet").textContent = `Dönemde ${o.oturum ? fmt(o.oturum) + " oturumda " : ""}${fmt(o.kayit)} istek yapay zekâ modellerine iletildi ya da engellendi. ` +
    `İsteklerde ${fmt(o.bulgu)} bulgu tespit edildi.` +
    (bulutaGiden ? ` Buluta giden kişisel verinin ${oran(k.kisiselMask, bulutaGiden)}'i maskelendi.` : "") +
    (o.ozel_bulutta ? ` ${fmt(o.ozel_bulutta)} özel nitelikli veri buluta gitti.` : " Özel nitelikli veri buluta gönderilmedi.");
  const sum = { Toplam: 0, Maskelenen: 0, Engellenen: 0, YereleAcik: 0, BulutaAcik: 0 };
  clear($("r-tablo"), o.turler.map((t) => {
    for (const f in sum) sum[f] += t[f];
    return el("tr", null, el("th", { scope: "row", text: TUR[t.Tur] || t.Tur }),
      el("td", { text: fmt(t.Toplam) }), el("td", { text: fmt(t.Maskelenen) }), el("td", { text: fmt(t.Engellenen) }),
      el("td", { text: fmt(t.YereleAcik) }), el("td", { class: t.BulutaAcik && t.Kategori !== "enjeksiyon" ? "bad" : "", text: fmt(t.BulutaAcik) }));
  }));
  clear($("r-toplam"), el("tr", null, el("th", { scope: "row", text: "Toplam" }),
    ...["Toplam", "Maskelenen", "Engellenen", "YereleAcik", "BulutaAcik"].map((f) => el("td", { text: fmt(sum[f]) }))));
  const z = o.zincir;
  $("r-zincir").textContent = z.Saglam
    ? `${fmt(z.Dogrulanan)} kaydın hash zinciri doğrulandı; silinmiş ya da değiştirilmiş kayıt yok. Gerçek değerler kayıtta tutulmaz, yalnız parmak izleri saklanır.`
    : `Zincir doğrulanamadı: ${z.Hata}. ${fmt(z.Dogrulanan)} / ${fmt(z.Toplam)} kayıt sağlam.`;
}

// Ekip: dönem sonunda arşive yazılan raporlar.
async function arsivYukle() {
  let a;
  try { a = await api("arsiv"); } catch (e) { $("r-arsiv-kutu").hidden = true; return; }
  $("r-arsiv-kutu").hidden = !a.etkin;
  if (!a.etkin) return;
  $("r-arsiv-not").textContent = `${a.siklik === "haftalik" ? "Her hafta" : "Her ay"} otomatik üretilir, ${a.ay} ay saklanır.`;
  const donemler = new Map();
  for (const f of a.dosyalar) {
    if (!donemler.has(f.donem)) donemler.set(f.donem, []);
    donemler.get(f.donem).push(f);
  }
  if (!donemler.size) {
    clear($("r-arsiv"), el("li", { class: "muted small", text: "Henüz arşivlenmiş rapor yok; ilk rapor dönem bitince yazılır." }));
    return;
  }
  clear($("r-arsiv"), [...donemler].map(([d, fs]) => el("li", null,
    el("span", { class: "mono", text: d + " " }),
    ...fs.map((f) => el("a", { class: "lnk small", href: "api/arsiv/" + encodeURIComponent(f.ad), text: " " + f.bicim.toUpperCase() })))));
}

/* ---------- Yönlendirme ---------- */

function goster() {
  const tab = (location.hash.slice(1) || "genel").split("?")[0];
  const known = ["genel", "dene", "politika", "rapor"];
  const t = known.includes(tab) ? tab : "genel";
  for (const v of known) $("v-" + v).hidden = v !== t;
  for (const a of document.querySelectorAll(".tabs a")) {
    if (a.dataset.tab === t) a.setAttribute("aria-current", "page"); else a.removeAttribute("aria-current");
  }
  clearInterval(poll);
  if (t === "genel") { genelYukle(); poll = setInterval(genelYukle, 5000); }
  if (t === "rapor") { raporYukle(); arsivYukle(); }
  if (t === "politika") { politikaYukle(); localStorage.setItem("kalkan.politikaGoruldu", "1"); }
  if (t === "dene" && !$("d-metin").value) $("d-metin").value = ORNEK;
  if (t === "dene" && location.hash.includes("?ornek")) { $("d-metin").value = ORNEK; dene(); }
}

document.addEventListener("DOMContentLoaded", async () => {
  for (const b of document.querySelectorAll("[data-aralik]")) {
    b.addEventListener("click", () => {
      aralik = b.dataset.aralik;
      localStorage.setItem("kalkan.aralik", aralik);
      genelYukle();
    });
  }
  $("cikis").addEventListener("click", cikisYap);
  $("k-atla").addEventListener("click", () => { localStorage.setItem("kalkan.kurulumAtla", String(kurulumAdimi())); kurulumCiz(); });
  $("u-suzgec").addEventListener("click", (e) => {
    e.stopPropagation();
    const ac = $("u-pop").hidden;
    $("u-pop").hidden = !ac;
    $("u-suzgec").setAttribute("aria-expanded", String(ac));
  });
  $("u-pop").addEventListener("click", (e) => e.stopPropagation());
  document.addEventListener("click", () => { $("u-pop").hidden = true; $("u-suzgec").setAttribute("aria-expanded", "false"); });
  document.addEventListener("keydown", (e) => { if (e.key === "Escape" && !$("u-pop").hidden) { $("u-pop").hidden = true; $("u-suzgec").setAttribute("aria-expanded", "false"); $("u-suzgec").focus(); } });
  for (const c of document.querySelectorAll("#u-pop input")) {
    c.checked = suzgec[c.dataset.tur] !== false;
    c.addEventListener("change", () => { suzgec[c.dataset.tur] = c.checked; localStorage.setItem("kalkan.suzgec", JSON.stringify(suzgec)); uyarilarCiz(); });
  }
  $("r-indir").addEventListener("click", () => localStorage.setItem("kalkan.raporIndi", "1"));
  $("d-form").addEventListener("submit", dene);
  $("d-ornek").addEventListener("click", () => { $("d-metin").value = ORNEK; dene(); });
  $("r-gun").addEventListener("change", raporYukle);
  $("p-yerelde").addEventListener("change", (e) => { taslak.yerelde_maskele = e.target.checked; $("p-hazir").value = ""; politikaCiz(); });
  $("p-hazir").addEventListener("change", (e) => {
    const h = HAZIR[e.target.value];
    if (!h) return;
    for (const c of Object.keys(KATEGORI)) if ((politika.izinli[c] || []).includes(h[c])) taslak.kategoriler[c] = h[c];
    taslak.yerelde_maskele = h.yerelde_maskele;
    politikaCiz();
  });
  $("p-geri").addEventListener("click", () => { taslakSifirla(); politikaCiz(); });
  $("p-kaydet").addEventListener("click", politikaKaydet);
  window.addEventListener("beforeunload", (e) => { if (taslak && politika && farklar().length) e.preventDefault(); });
  for (const r of document.querySelectorAll("input[name=bicim]")) r.addEventListener("change", raporYukle);
  window.addEventListener("hashchange", goster);
  await politikaYukle();
  goster();
});
