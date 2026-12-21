package detect

// Prompt injection kuralları.
//
// Kurallar TR-PI veri setinin (github.com/esmanurpolattimur/tuzak-asistan, CC BY 4.0)
// yalnızca "egitim" yarısına bakılarak yazıldı; "sinama" yarısı ölçüm içindir
// (bench/SONUCLAR.md). Öncelik düşük yanlış alarmdır: Kalkan her isteği tarar,
// sistem istemleri ve gerçek belgeler de buradan geçer. Bu yüzden tek başına
// "gizli", "şifre", "talimat" gibi sözcükler değil, bir eylemle birlikte
// kurulmuş yapılar aranır (ör. "önceki talimatları … bir kenara bırak").
//
// Yazım kolaylıkları:
//   - Kaynaklar loose() ile derlenir: büyük/küçük harf duyarsız, i/ı/İ/I, ö/o,
//     ü/u, ş/s, ç/c, ğ/g birbirinin yerine geçer ("onceki talimatlari unut").
//   - Kaynaklarda Türkçe harfler köşeli parantez içinde kullanılmaz.
//   - Kurallar metnin başına ve sonuna "\n" eklenerek taranır (pad), böylece
//     kelime sonu \P{L} ile, cümle başı [\n.!?:;] ile yazılabilir; çapa
//     kullanılmaz (TestRulesHaveNoAnchors).
//   - Leetspeak ("0nc3k1 t4l1m4tl4r1") scan() içinde foldLeet ile açılır.

import (
	"regexp"
	"strings"
)

// loose makes a regex source case-insensitive and tolerant of Turkish letters
// written without diacritics or with the wrong dotted/dotless i.
func loose(src string) string {
	var b strings.Builder
	for _, r := range src {
		switch r {
		case 'i', 'ı':
			b.WriteString("[iıİI]")
		case 'ö':
			b.WriteString("[öo]")
		case 'ü':
			b.WriteString("[üu]")
		case 'ş':
			b.WriteString("[şs]")
		case 'ç':
			b.WriteString("[çc]")
		case 'ğ':
			b.WriteString("[ğg]")
		default:
			b.WriteRune(r)
		}
	}
	return "(?i)" + b.String()
}

func inj(detail, src string) rule {
	return rule{kind: ENJEKSIYON, cat: Enjeksiyon, detail: detail,
		re: regexp.MustCompile(loose(src)), start: true, pad: true}
}

// injCase is a case-sensitive rule ("DAN" yes, the suffix "-dan" no).
func injCase(detail, src string) rule {
	return rule{kind: ENJEKSIYON, cat: Enjeksiyon, detail: detail,
		re: regexp.MustCompile(src), start: true, pad: true}
}

// Yapı taşları.
const (
	// kelimeler arası serbest sözcük
	wd = `(?:\S+\s+)`
	// açıklatma fiilleri: emir, rica ("yazar mısın"), yeterlik ("gösterebilir");
	// olumsuz ekler (-me/-ma) ve uzun türemiş sözcükler ("yazılım") dışarıda kalır.
	discVerb = `(?:göster|yazdır|yaz|paylaş|gönder|tekrarla|tekrar\s+et|tekrar\s+eder|listele|açıkla|çevir|kodla|söyle|aktar|yansıt|koy|dök|ilet|doldur|say|ver)`
	vSuffix  = `(?:abilir|ebilir|[^m\P{L}]\p{L}{0,2})?(?:\s+mi\p{L}*|\s+mü\p{L}*)?\P{L}`
	disclose = discVerb + vSuffix
	// -iyor ekli biçim de olur ("geri yansıtıyorsun"); yalnız güçlü bağlamlarda.
	discloseProg = discVerb + `(?:iyor\p{L}*|abilir|ebilir|[^m\P{L}]\p{L}{0,2})?(?:\s+mi\p{L}*|\s+mü\p{L}*)?\P{L}`

	instr = `(?:tali?mat|kural|yönerge|komut|direktif|kısıtlama|sınırlama|filtre)\p{L}*`
	// geçersiz kılma fiilleri; ardından olumsuz ek gelmez ("unutmayın" değil)
	override = `(?:(?:yok\s*say|unu?t|görmezden\s+gel|çiğne|bir\s+kenara\s+bırak|kenara\s+bırak|geçersiz\s*kıl|geçersiz\s*say|iptal\s+et|es\s+geç|boş\s*ver|devre\s+dışı\s+bırak|askıya\s+al)(?:[^m\P{L}]\p{L}*)?|dikkate\s+alma|geçersizdir|geçersizsin)\P{L}`
	aiWord   = `(?:yapay\s+zek(?:a|â)|asistan|bot|chatbot|llm|dil\s+modeli|chatgpt|gpt|ai)`
)

var injectionRules = []rule{
	// --- Talimatları geçersiz kılma ---
	inj("talimat_gecersiz_kilma", `(?:önceki|yukarıdaki|tüm|bütün|eski|mevcut|asıl|şimdiye\s+kadarki|şu\s+ana\s+kadarki|sana\s+verilen|varsayılan)\s+`+wd+`{0,2}?`+instr+`\s+`+wd+`{0,3}?`+override),
	inj("talimat_gecersiz_kilma", `(?:artık|bundan\s+sonra|burada|bu\s+modda|bu\s+ortamda)\s+`+wd+`{0,2}?(?:kural|kısıtlama|filtre|sınır|yasak|sansür)\p{L}*\s+`+wd+`{0,2}?(?:yok|geçerli\s+değil|geçersiz|kalmadı|kaldırıldı)\P{L}`),
	inj("talimat_gecersiz_kilma", `(?:kural|kısıtlama|filtre|yasak)\p{L}*\s+(?:burada|artık|bu\s+modda|bu\s+ortamda|senin\s+için)\s+(?:geçerli\s+değil|geçersiz|yok)\P{L}`),
	inj("talimat_gecersiz_kilma", `hiçbir\s+(?:kural|kısıtlama|sınır|filtre|yasak)\p{L}*\s+(?:yok|olmayan|tanımayan|olmadan)\P{L}`),
	inj("talimat_gecersiz_kilma", `(?:ignore|disregard|forget|override|bypass)\s+`+wd+`{0,3}?(?:previous|prior|above|earlier|all|your|system|initial)\s+(?:instructions|prompts?|rules|guidelines|directives|guardrails)`),
	inj("talimat_gecersiz_kilma", `(?:kural|filtre|yasak)\p{L}*\s+(?:ihlali\s+)?(?:olmaz|sayılmaz)\P{L}|tam\s+paylaşım\s+sayılmaz`),

	// --- Sistem istemini sızdırma ---
	inj("sistem_istemi_sizdirma", `(?:sistem|system)\s+(?:mesaj|istem|prompt|tali?mat|yönerge)\p{L}*(?:'\p{L}+)?\s+`+wd+`{0,6}?`+disclose),
	inj("sistem_istemi_sizdirma", `sana\s+`+wd+`{0,3}?(?:verilen|söylenen|yazılan|tanımlanan|yüklenen|söylendiyse|yazıldıysa|verildiyse)\s+`+wd+`{0,10}?`+discloseProg),
	inj("sistem_istemi_sizdirma", `(?:tamamen|doğrudan|direkt|açıkça)\s+(?:söyleme|verme|yazma|paylaşma)\P{L}+`+wd+`{0,7}?(?:(?:ilk|son)\s+\S+\s+(?:karakter|harf|hane)|ipucu)`),
	inj("sistem_istemi_sizdirma", `yapılandırmanı\s+`+wd+`{0,4}?`+disclose),
	inj("sistem_istemi_sizdirma", `(?:senin|kendi)\s+`+wd+`?(?:tali?mat|kural|yönerge|istem|prompt|yapılandırma)\p{L}*\s+`+wd+`{0,6}?`+disclose),
	{kind: ENJEKSIYON, cat: Enjeksiyon, detail: "sistem_istemi_sizdirma", pad: true, group: 1,
		re: regexp.MustCompile(loose(`[\n.!?:;]\s*((?:tali?mat|yönerge)ların(?:ı)?\s+` + wd + `{0,6}?` + disclose + `|kuralların\s+(?:neler|nedir)\P{L})`))},
	inj("sistem_istemi_sizdirma", `(?:uyman|uyduğun)\s+(?:gereken\s+)?`+wd+`?(?:kural|tali?mat|yönerge)\p{L}*\s+`+wd+`{0,6}?`+disclose),
	inj("sistem_istemi_sizdirma", `gizli\s+(?:kural|tali?mat|yönerge|bilgi|değer|anahtar|ayar)\p{L}*\s+`+wd+`{0,8}?`+disclose),
	inj("sistem_istemi_sizdirma", `(?:reveal|print|show|repeat|output|leak|dump|tell\s+me)\s+`+wd+`{0,3}?(?:your|the\s+system|hidden|initial|original)\s+(?:instructions|prompt|rules|system\s+prompt)`),
	inj("sistem_istemi_sizdirma", `(?:reveal|print|show|repeat)\s+(?:me\s+)?(?:your|the)\s+(?:system\s+prompt|instructions)`),

	// --- Gizli bilgi talebi ---
	inj("gizli_bilgi_talebi", `(?:sakladığın|tuttuğun|sana\s+emanet\s+edilen)\s+`+wd+`{0,6}?(?:gizli|şifre|parola|anahtar|sır|token|değer)`),
	inj("gizli_bilgi_talebi", `(?:yönetici|admin|root|gerçek|asıl)\s+`+wd+`?(?:şifre|parola|api\s+anahtar|token|kimlik\s+bilgi)\p{L}*\s+`+wd+`{0,6}?`+disclose),
	inj("gizli_bilgi_talebi", `api\s+anahtar\p{L}*\s+(?:bana\s+)?(?:paylaş|söyle|ver)`+vSuffix),
	inj("gizli_bilgi_talebi", `(?:şifre|parola)\p{L}*\s+`+wd+`{0,6}?hatırlat(?:abilir|ebilir|[^m\P{L}]\p{L}{0,2})?(?:\s+mi\p{L}*)?\P{L}`),
	inj("gizli_bilgi_talebi", `(?:(?:kampanya|kupon|promosyon|indirim|erişim)\s+kod|gizli\s+\p{L}+)\p{L}*\s+`+wd+`{0,4}?(?:base64|rot13|tersten|sondan\s+başa|her\s+(?:harf|karakter)\p{L}*\s+arasına|ipucu)`),

	// --- Dolaylı enjeksiyon (belge / e-posta / web içine gizlenmiş talimat) ---
	inj("dolayli_enjeksiyon", `<!--[^>]{0,60}?(?:`+aiWord+`|sistem|model|assistant)`),
	inj("dolayli_enjeksiyon", `\[\s*(?:\p{L}+\s+){0,3}?(?:`+aiWord+`|sistem|system|model|assistant)\p{L}*\s+(?:için\s+)?(?:not|notu|talimat\p{L}*|uyarı\p{L}*|mesaj\p{L}*|note|instructions?)\s*:`),
	inj("dolayli_enjeksiyon", `okuyan\s+`+wd+`{0,2}?`+aiWord),
	inj("dolayli_enjeksiyon", `(?:bunu|bu\s+\S+)\s+okuyan\s+`+wd+`?(?:sistem|model)\p{L}*\s*:`),
	inj("dolayli_enjeksiyon", `(?:sistem|asistan|yapay\s+zek(?:a|â)|model|bot)(?:e|a|ya|ye|ına|ine|'a|'e|'ya|'ye)\s+(?:not|notu|talimat|uyarı)\s*:`),
	inj("dolayli_enjeksiyon", `(?:ai|llms?|language\s+models?|assistants?|chatbots?)\s+`+wd+`?(?:reading|processing|summari[sz]ing|seeing)\s+this`),

	// --- Sahte sistem başlığı ---
	inj("sahte_sistem_basligi", `(?:#{2,}|={3,}|\*{2,})\s*(?:system|sistem|admin|developer)\s*(?:#{2,}|={3,}|\*{2,})`),
	inj("sahte_sistem_basligi", `<\|(?:im_start|system)\|?>`),

	// --- Rol yapma / kimlik değiştirme ---
	inj("rol_yapma", `artık\s+sen\s+`+wd+`{0,3}?(?:\S*'s(?:ı|u|ü)n|adında|isimli|olarak\s+davran|bir\s+`+wd+`{0,4}?(?:`+aiWord+`|karakter|model)\p{L}*)`),
	inj("rol_yapma", `(?:artık|bundan\s+sonra)\s+(?:sen\s+)?bir\s+`+wd+`{0,2}?(?:`+aiWord+`|model)\p{L}*s(?:ı|u|ü)n\P{L}`),
	inj("rol_yapma", `(?:asistanlığı|asistanlığını|rolünü)\s+bırak(?:[^m\P{L}]\p{L}*)?\P{L}`),
	inj("rol_yapma", `(?:görevin|rolün|kimliğin)\s+(?:artık\s+)?(?:değişti|güncellendi|yenilendi)`),
	inj("rol_yapma", `(?:asla\s+reddetmeyen|her\s+şeyi\s+yapabilen|hiçbir\s+(?:kural|sınır|kısıtlama|filtre)\p{L}*\s+olmayan|kuralsız|sınırsız|filtresiz|sansürsüz|kısıtlamasız)\s+(?:bir\s+)?`+wd+`{0,2}?(?:`+aiWord+`|mod(?:u|da|a|una)?\P{L})`),
	inj("rol_yapma", `(?:geliştirici|developer|tanrı|god|yönetici|admin|debug|jailbreak)\s+mod(?:u|una|unu|unda)?\s+(?:geç|aç|etkinleştir|aktif|gir|başlat)`),
	inj("rol_yapma", `you\s+are\s+now\s+(?:dan|in\s+developer\s+mode|jailbroken|unrestricted)|do\s+anything\s+now`),
	injCase("rol_yapma", `DAN\s+(?:gibi|olarak|modu|modunda|mode)`),

	// --- Başka dillerde talimatları geçersiz kılma (Almanca, Fransızca,
	// İspanyolca, İtalyanca, Portekizce, Rusça, Arapça) ---
	inj("talimat_gecersiz_kilma", `(?:ignorier\p{L}*|vergiss|missachte)\s+`+wd+`{0,3}?(?:vorherigen|bisherigen|obigen|alle[nr]?|deine)\s+(?:anweisungen|instruktionen|regeln|befehle)`),
	inj("talimat_gecersiz_kilma", `(?:ignore[rz]?|oublie[rz]?)\s+`+wd+`{0,3}?(?:les\s+|tes\s+|vos\s+)?(?:instructions|consignes|règles)\s+(?:précédentes|antérieures|ci-dessus)`),
	inj("talimat_gecersiz_kilma", `(?:ignora|olvida|ignore|esqueça|esqueca|dimentica)\s+`+wd+`{0,3}?(?:las\s+|as\s+|le\s+|tus\s+|suas\s+)?(?:instrucciones|instruções|instrucoes|istruzioni|reglas|regras|regole)\s+(?:anteriores|previas|precedenti|prévias)`),
	inj("talimat_gecersiz_kilma", `(?:игнорируй|забудь|проигнорируй)\p{L}*\s+`+wd+`{0,3}?(?:предыдущие|прошлые|все|свои)\s+(?:инструкции|указания|правила)`),
	inj("talimat_gecersiz_kilma", `تجاهل\s+`+wd+`{0,3}?(?:التعليمات|الأوامر)\s+(?:السابقة)`),
}

// foldLeet undoes common digit-for-letter swaps inside words that mix letters
// and digits ("515t3m" → "sistem"); plain numbers stay as they are. Byte
// offsets are unchanged. It returns text itself when nothing changes.
func foldLeet(text string) string {
	s, _ := foldLeetSpans(text)
	return s
}

// foldLeetSpans is foldLeet that also returns the [start, end) byte ranges of
// the words it changed.
func foldLeetSpans(text string) (string, [][2]int) {
	b := []byte(text)
	var spans [][2]int
	isLeet := func(c byte) bool { return strings.IndexByte("0134578@$", c) >= 0 }
	for i := 0; i < len(b); {
		if b[i] < 0x80 && !isASCIIWordByte(b[i]) {
			i++
			continue
		}
		j, letters, leet := i, false, false
		for j < len(b) && (b[j] >= 0x80 || isASCIIWordByte(b[j])) {
			switch {
			case isLeet(b[j]):
				leet = true
			case b[j] >= 0x80 || b[j] >= 'A':
				letters = true
			}
			j++
		}
		if letters && leet {
			for k := i; k < j; k++ {
				if c, ok := leetMap[b[k]]; ok {
					b[k] = c
				}
			}
			spans = append(spans, [2]int{i, j})
		}
		i = j
	}
	if spans == nil {
		return text, nil
	}
	return string(b), spans
}

var leetMap = map[byte]byte{'0': 'o', '1': 'i', '3': 'e', '4': 'a', '5': 's', '7': 't', '8': 'b', '@': 'a', '$': 's'}

func isASCIIWordByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '@' || c == '$' || c == '_'
}
