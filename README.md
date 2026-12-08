# 🛡️ KVKK Kalkanı

Uygulamanız ile LLM arasına giren, Türkçe öncelikli bir KVKK güvenlik ağ geçidi.

> Durum: geliştirme aşamasında. Şu an yalnızca tespit motoru hazır.

## Hazır olan: tespit motoru (`internal/detect`)
- **Checksum ile doğrulanan kimlikler:** T.C. Kimlik No, VKN (bağlam ister), IBAN (mod-97), kredi kartı (Luhn)
- Telefon (mobil/sabit), e-posta, unvan/hitapla geçen isimler (+ tekrar eden geçişler), adres
- **Sırlar:** Anthropic/OpenAI/AWS/GitHub/Google/Slack anahtarları, JWT, özel anahtar, parola atamaları
- **Özel nitelikli veri sinyalleri (KVKK md. 6):** sağlık, din, siyasi, cinsel, ceza, biyometrik, genetik
- **Prompt injection:** Türkçe ve İngilizce kalıplar

## Yol haritası
- [ ] Geri alınabilir maskeleme kasası (`[TCKN_1]` → gerçek değer), streaming desteği
- [ ] YAML politika motoru: maskele / engelle / yerel modele yönlendir / uyar
- [ ] Hash zincirli denetim kaydı (HMAC parmak izi, ham veri yok)
- [ ] OpenAI uyumlu proxy + MCP modu
- [ ] TR-PII-Bench: açık Türkçe PII test seti

## Test
```bash
go test ./...
```

KVKK uyumunu garanti etmez; uyuma yardımcı olmak için tasarlanmıştır.
