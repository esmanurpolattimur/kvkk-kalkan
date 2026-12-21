# Güvenlik açığı bildirimi

KVKK Kalkanı kişisel veriyi korumak için var; bu yüzden güvenlik açıklarını öncelikle ele alıyoruz.

## Nasıl bildirilir

**Açığı herkese açık bir GitHub konusu (issue) olarak açmayın.** Şu iki yoldan birini kullanın:

1. GitHub'da depo sayfasındaki **Security → Report a vulnerability** (özel bildirim).
2. E-posta: polattimuresmanur@gmail.com, konu satırı `[GÜVENLİK] kısa başlık`.

Bildirimde mümkünse şunlar olsun: etkilenen sürüm (`kalkan surum`), kullanılan politika ayarları, adım adım yeniden üretme, beklenen ve gerçekleşen sonuç. **Gerçek kişisel veri göndermeyin**; geçerli ama uydurma değerler kullanın (ör. TCKN `10000000146`).

## Ne bekleyebilirsiniz

| Adım | Süre |
|---|---|
| Alındı bildirimi | 3 iş günü |
| İlk değerlendirme ve önem derecesi | 10 iş günü |
| Kritik ve yüksek açıklarda düzeltme | 30 gün içinde hedeflenir |

Düzeltme yayınlanınca sürüm notlarında ve GitHub güvenlik duyurusunda (advisory) bildireni, isterse adıyla anarız. Açık, düzeltme yayınlanana kadar ya da bildirimden 90 gün sonrasına kadar (hangisi önceyse) gizli tutulmalıdır.

## Kapsam

Kapsamda: `kalkan` ikilisi ve Docker imajı (ağ geçidi, MCP sarmalayıcı, panel, kasa, denetim kaydı, lisans doğrulama), bu depodaki CI ve sürüm süreci.

Özellikle önemsediklerimiz:

- Maskelenmesi gereken bir değerin modele ya da üçüncü kişiye ulaşması
- Bir oturumun ya da istemcinin başka birinin token↔değer eşleşmesini geri alabilmesi
- Denetim kaydının fark edilmeden değiştirilebilmesi ya da silinebilmesi
- Erişim anahtarı, panel parolası veya TLS kurallarının atlatılması
- Lisans imzasının atlatılması

Kapsam dışı: tespit kurallarının tek tek kaçırdığı ya da fazladan yakaladığı değerler (bunlar için normal konu açın; ölçümler `bench/SONUCLAR.md`'de), hizmet dışı bırakma için aşırı yük göndermek, sosyal mühendislik, `docs/` altındaki statik tanıtım sitesi.

## Desteklenen sürümler

Güvenlik düzeltmeleri yalnız en son sürüme yapılır.
