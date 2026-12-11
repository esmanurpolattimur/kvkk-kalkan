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
let gun = Number(localStorage.getItem("kalkan.gun") ?? 30);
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
  if (!r.ok) throw new Error((await r.text()).trim() || r.statusText);
  return r.json();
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

async function genelYukle() {
  let o;
  try {
    o = await api("ozet?gun=" + gun);
  } catch (e) {
    durum(false);
    return;
  }
  durum(true, o.surum);
  for (const b of document.querySelectorAll(".seg button")) b.setAttribute("aria-pressed", String(Number(b.dataset.gun) === gun));
  $("g-eyebrow").textContent = donemYazi(gun);

  if (!o.denetim) {
    $("g-baslik").textContent = "Denetim kaydı kapalı.";
    clear($("g-alt"), "Sayılar denetim kaydından gelir. Politikada ", el("span", { class: "mono", text: "denetim.dosya" }), " ayarını açın.");
    $("g-bos").hidden = true; $("g-dolu").hidden = true;
    return;
  }
  const bos = o.bos || !o.kayit;
  $("g-bos").hidden = !bos;
  $("g-dolu").hidden = bos;
  $("g-adres").textContent = location.host;
  if (bos) {
    $("g-baslik").textContent = "Kalkan hazır, ilk isteği bekliyor.";
    $("g-alt").textContent = "";
    return;
  }

  $("g-eyebrow").textContent = [donemYazi(gun), fmt(o.kayit) + " istek", o.oturum ? fmt(o.oturum) + " oturum" : ""].filter(Boolean).join(" · ");
  const k = kovalar(o.turler);
  const bulutaGiden = k.kisiselMask + k.kisiselOpen;
  if (k.kisiselMask > 0) {
    $("g-baslik").textContent = `${fmt(k.kisiselMask)} kişisel veri modele ulaşmadan maskelendi.`;
  } else if (o.bulgu > 0) {
    $("g-baslik").textContent = `${fmt(o.bulgu)} hassas değer bulundu.`;
  } else {
    $("g-baslik").textContent = `${fmt(o.kayit)} istek tarandı, kişisel veri bulunmadı.`;
  }
  const alt = [];
  if (bulutaGiden) alt.push(`Buluta giden kişisel verinin ${oran(k.kisiselMask, bulutaGiden)}'i maskelendi. `);
  if (k.kisiselOpen) alt.push(el("span", { class: "bad", text: `${fmt(k.kisiselOpen)} değer maskelenmeden buluta gitti.` }));
  else if (bulutaGiden) alt.push("Maskelenmeden buluta giden kişisel veri yok.");
  clear($("g-alt"), alt);

  // yığılmış çubuk
  const parts = [
    ["mask", "Maskelendi, buluta gitti", k.mask],
    ["local", "Yerel modelde işlendi", k.local],
    ["block", "Engellendi", k.block],
    ["open", "Maskelenmeden buluta gitti", k.open],
  ];
  const total = parts.reduce((s, p) => s + p[2], 0);
  const bar = $("g-bar");
  bar.classList.toggle("none", !total);
  bar.setAttribute("aria-label", parts.map((p) => `${p[1]}: ${fmt(p[2])}`).join(", "));
  clear(bar, parts.filter((p) => p[2] > 0).map((p) => {
    const d = el("div", { class: "c-" + p[0] });
    d.style.flex = `${p[2]} 1 0`;
    return d;
  }));
  clear($("g-legend"), parts.map((p) =>
    el("div", { class: p[0] === "open" && p[2] > 0 ? "bad" : "" },
      el("div", { class: "k" }, el("span", { class: "sw c-" + p[0] }), p[1]),
      el("div", { class: "v", text: fmt(p[2]) }))));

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

async function politikaYukle() {
  try {
    politika = await api("politika");
  } catch (e) {
    durum(false);
    hataGoster("Politika okunamadı: " + e.message);
    return;
  }
  durum(true, politika.surum);
  clear($("p-kurallar"), Object.keys(KATEGORI).map((c) => {
    const a = politika.kategoriler[c];
    return el("tr", null,
      el("th", { scope: "row" }, el("div", { class: "res-strong", text: KATEGORI[c][0] }), el("div", { class: "muted small", text: KATEGORI[c][1] })),
      el("td", null, el("span", { class: "act" }, el("span", { class: "dot " + ({ maskele: "c-mask", engelle: "c-block", yerel: "c-local", uyar: "c-open" }[a] || "") }), EYLEM[a] || a)));
  }));
  const rota = (ad, r) => el("div", { class: "row" },
    el("div", null, el("div", { class: "name", text: ad }), el("div", { class: "sub", text: r.yerel ? `Özel nitelikli veri → ${r.yerel}` : "Yerel hedef yok: özel nitelikli veri engellenir" })),
    el("div", { class: "mono", text: r.varsayilan || "—" }));
  clear($("p-rotalar"),
    rota("OpenAI uyumlu (/v1/chat/completions)", politika.openai),
    rota("Anthropic (/v1/messages)", politika.anthropic),
    el("div", { class: "row" }, el("div", null, el("div", { class: "name", text: "Yerel modelde maskeleme" }), el("div", { class: "sub", text: "yerelde_maskele" })), el("div", { text: politika.yerelde_maskele ? "Açık" : "Kapalı" })),
    el("div", { class: "row" }, el("div", null, el("div", { class: "name", text: "Denetim kaydı" }), el("div", { class: "sub", text: "HMAC zincirli, değer yazılmaz" })), el("div", { class: "mono", text: politika.denetim || "kapalı" })));
  clear($("p-hedefler"), politika.hedefler.map((h) =>
    el("div", { class: "row" },
      el("div", null, el("div", { class: "name", text: h.Ad }), el("div", { class: "sub mono", text: h.URL })),
      el("div", { class: h.Tur === "yerel" ? "res-strong" : "muted", text: (h.Tur === "yerel" ? "Yerel" : "Bulut") + (h.API === "anthropic" ? " · Anthropic" : "") }))));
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
  if (t === "rapor") raporYukle();
  if (t === "dene" && !$("d-metin").value) $("d-metin").value = ORNEK;
}

document.addEventListener("DOMContentLoaded", async () => {
  for (const b of document.querySelectorAll(".seg button")) {
    b.addEventListener("click", () => {
      gun = Number(b.dataset.gun);
      localStorage.setItem("kalkan.gun", String(gun));
      genelYukle();
    });
  }
  $("d-form").addEventListener("submit", dene);
  $("d-ornek").addEventListener("click", () => { $("d-metin").value = ORNEK; dene(); });
  $("r-gun").addEventListener("change", raporYukle);
  for (const r of document.querySelectorAll("input[name=bicim]")) r.addEventListener("change", raporYukle);
  window.addEventListener("hashchange", goster);
  await politikaYukle();
  goster();
});
