# Tappa — yol haritası

Kilometre taşları, sıraları ve **neden bu sırada** oldukları. Görev detayı için
milestone dosyalarına, nerede olduğumuz için [state.md](state.md)'ye bak.

## Kilometre taşları

| # | Ad | Amaç | Çıktı | Görev |
|---|---|---|---|---|
| **M0** | [Bootstrap](m0-bootstrap.md) | Zemini çalışır hale getir | `.env`, bağımlılıklar, ayakta Postgres, ilk commit, CI, yeşil `make check` | 7 |
| **M1** | [Veri katmanı](m1-veri-katmani.md) | Şema + tenant izolasyonu | 10 tablo, RLS, sqlc, seed, izolasyon testi | 11 |
| **M2** | [SUN doğrulama](m2-sun.md) | *Proof of moment* | `internal/sun`, atomik ctr, test vektörleri | 7 |
| **M3** | [Policy motoru](m3-policy-motoru.md) | Kuralları müşteriye aç, kırmızı çizgiyi kilitle | `internal/policy`, guardrail + baseline, açıklanabilir karar | 9 |
| **M4** | [Tap karar motoru](m4-tap-motoru.md) | Ürünün doğruluk çekirdeği | `internal/domain/tap`, §5'in her satırı testli | 7 |
| **M5** | [Tap akışı](m5-tap-akisi.md) | Çalışanın gördüğü ürün | aktivasyon → `GET /t` → `POST /api/checkin` → onay | 10 |
| **M6** | [Admin dashboard](m6-dashboard.md) | Müdürün gördüğü ürün | Transactions · Employees · Locations & Tags · Reports · **Policies** | 12 |
| **M7** | [Portal & signup](m7-portal.md) | Kendi kendine kayıt | landing, 3 adımlı sihirbaz, VAT, tenant provisioning | 5 |
| **M8** | [Deploy & pilot](m8-deploy-pilot.md) | Sahaya çıkış | VPS + managed PG, encode runbook, KF St Julians pilotu | 7 |
| **M9** | [Sonrası](m9-sonrasi.md) | Pilot sonrası | çevrimdışı kuyruk, push, CSV import, marka editörü | 7 |
| **M10** | [Platform](m10-platform.md) | Operatör yüzeyi, işlemsel e-posta, tenant markası | platform operatörü (ADR 0020/0021, `op_*`), AWS SES e-posta (ADR 0022), white-label (ADR 0023/0024) | m10'da |
| **M11** | [Entegrasyon API'si](m11-entegrasyon-api.md) | Dış İK/ERP sistemlerinin (KF-RMS, KM-ERP) Tappa'ya bağlanması | tenant API anahtarı, `/v1` (lokasyon/çalışan upsert, imleçli punch akışı, rehber), imzalı webhook, sandbox; şirket boyutu (ADR 0027/0028) | 14 (plan) |
| **M12** | [Panel yeniden tasarımı "The Pass"](m12-panel-redesign.md) | Onaylı tasarımın (2026-10-20) panel ekranlarına taşınması — görünüm taşınır, özellik eklenmez (D1) | kabuk kancaları, paylaşılan `Panel*` bileşenleri, D3'ün 13 yeni okuması, 22 ekran kartı (masaüstü + tablet + telefon), gerçek QR'lı plaket çizimi; teslim paketi [docs/design/panel-redesign](../design/panel-redesign/README.md) | 50 |
| **M13** | [Operatör yüzeyi yeniden tasarımı](m13-operator-redesign.md) | Operatör konsolunun (`/operator`) aynı tasarım diline taşınması; kullanıcı kararı OP-1 (2026-10-20): kalıcı gezinme eklenir, `op-*` sınıfları, panelle karıştırılamaz | kabuk + gezinme (testler genişletilir, gevşetilmez), operatöre özel bildirim/sorun bileşenleri, 11 ekran kartı (masaüstü + tablet + telefon), son güvenlik denetimi; teslim paketi [docs/design/operator-redesign](../design/operator-redesign/README.md) | 15 |
| **LP** | [Public site yeniden tasarımı](lp-landing-redesign.md) | Landing'in onaylı tasarıma (2026-10-21) taşınması ve yeni public sayfalar; kullanıcı kararıyla **M13'ten önce** yürütülür; her cümle bir olguya pinli kalır | `.lp` CSS temeli, ortak public kabuk (Signup/Legal/API dahil), `/product` `/pricing` `/security` `/for/restaurants` `/for/production`, public 404, sayfa başına meta + 9 paylaşım görseli; teslim paketi [docs/design/landing-redesign](../design/landing-redesign/README.md) | 15 |
| **M15** | [İş günü ve yön zinciri](m15-is-gunu-ve-yon.md) | Bir kez unutulan çıkışın yön zincirini kalıcı olarak ters çevirmesini durdurmak (kullanıcı raporu + kararları K1–K4, 2026-10-21; [ADR 0032](../adr/0032-is-gunu-ve-yon-zinciri.md)) | **A:** gün dönümü saati (kademe işletme → şube (profil) → departman → kişi, varsayılan 05:00), açık giriş yalnız kendi iş gününde kapanır, tek çıkış sınıflandırması (liste, rapor, talep kapısı), yetim çıkış sayacı, ayar + çakışma uyarısı + öneri · **B:** tap ekranında tahmini yön + *"Not right?"* düzeltmesi (§9), `direction_source`, `/v1` `directionSource` alanı (Q31) · **C:** sonuç ekranında eksik yarı talebi (§9 istisnası, en çok iki kez), `punch_claims`, odaklı müdür onayı. Faz A, M15-08 kapanınca B ve C'yi beklemeden ayrıca canlıya çıkar (K6); B + C toplu geçişle | 19 (plan) |
| **M14** | [Tek kimlik, çok işletme](m14-tek-kimlik.md) | Bir kişi = tek panel kimliği, birden çok işletmeye üyelik; çıkış yapmadan işletme değiştirme (kullanıcı kararı 2026-10-21, [ADR 0031](../adr/0031-tek-kimlik-cok-isletme.md) — kabul edildi; K-13 denetimden sonra (b): §4.5'in üçüncü açık istisnası) | tenant-kapsamsız kimlik tabloları + `admin_users` üyelik olarak kalır, geçiş = yeni tek-tenant oturum, tenant bağlı formlar, kimlik başına sıfırlama, yönetici daveti (M7-07/EM-12), kayıt doğrulaması (EM-11), expand → bayrak → iki adımlı contract | 24 (plan — başlanmadı, kullanıcının "başla"sını bekliyor) |
| **M16** | [Personel mobil uygulaması + NFC'siz telefonlar](m16-mobil.md) | İsteğe bağlı native uygulama (aynı plaket, aynı URL; tarayıcı akışı değişmez) ve NFC'siz telefonlar için canlı QR + müdür onaylı aktivasyon (kullanıcı kararları 2026-11-12/13, [ADR 0045](../adr/0045-istege-bagli-native-uygulama.md) — kabul edildi 2026-11-14) | **0:** ADR kabulü · **A:** `app_devices` + imzalı istek + tek kullanımlık nonce, `/app/v1`, `/.well-known`, `transactions.client`, sahte konum baseline'ı · **B/C:** Android (Kotlin/Compose) ve iOS (Swift/SwiftUI) MVP, paralel; iOS Core NFC ön plan okuma (P6) · **D:** canlı QR ekranı (`qr_live`), NFC'siz aktivasyon (ADR 0026 Bedel 3 kalkar) · **E:** attestation yalnız kanıt + rapor · **F:** gizlilik, mağaza, KF/KM pilotu | 29 (plan onaylı — durum state.md'de) |
| **M17** | [İK modülü](m17-ik.md) | Çalışan kartı, haftalık vardiya planı, izin ve çalışılan saat/fazla mesai — müşterinin referans İK uygulamasının spesifikasyonuyla (kullanıcı kararı 2026-12-09: çatışan altı noktada belgenin dediği geçerli; [ADR 0052](../adr/0052-ik-modulu.md) — kabul edildi) | **0:** kararlar, canlı taban ölçümü · **A:** şubeye bağlı yönetici + izin matrisi, ADR 0037'nin bağı, çalışan kartı (istihdam + kişisel alanlar, dönemli ödeme tipi), arşiv/arşivden çıkarma, tarihli birim ataması · **B:** Shifts (roster, şablonlar, plan kilidi, PDF) · **C:** izin (tek model, kademeler, resmi tatiller) · **D:** Work Hours ve tek hesap yolu (index parity, okumada çözülen iş günü, append-only iptal, hafta kilidi, XLSX) · **E:** fazla mesai (haftalık bakiye, aylık netleştirme, Overtime sayfası) · **F:** `/v1` entegrasyonu (veri sahipliği kararlarına bağlı) | 51 (plan — durum state.md'de) |

M14 (kimlik, ADR 0031) ve M15 (iş günü, ADR 0032) ayrı dallarda; migration numaraları her kart açılırken `main`'in o anki son numarasından ayrılır (M15 00064–00068'i kullanır, kural [m15-is-gunu-ve-yon.md](m15-is-gunu-ve-yon.md) *"Migration ve ADR numaraları"*).

M0–M9 toplam **83 görev**; M10'un görev listesi ve durumu [m10-platform.md](m10-platform.md) ile [state.md](state.md)'de (1'i ertelendi: M6-10 → M9-06; M5-11 M5-09 denetiminde bulunan §5 ihlali için 2026-08-02'de eklendi).

## Bağımlılık zinciri

```mermaid
graph LR
  M0[M0 Bootstrap] --> M1[M1 Veri katmanı]
  M1 --> M2[M2 SUN]
  M1 --> M3[M3 Policy motoru]
  M2 --> M4[M4 Tap motoru]
  M3 --> M4
  M2 --> M5[M5 Tap akışı]
  M4 --> M5
  M3 --> M6[M6 Dashboard]
  M5 --> M6
  M6 --> M7[M7 Portal]
  M5 --> M8[M8 Deploy & pilot]
  M6 --> M8
  M8 --> M9[M9 Sonrası]
```

M2 ve M3 birbirinden bağımsızdır — M1 bittikten sonra paralel yürüyebilir.
M4 hem M3'ün hem M2'nin üstünde durur: kararlar artık kod içi `if` zinciri değil
policy motorundan gelen effect'lerdir (M3), ve M4-02 girdi tipleri `sun.Result`
şekline bağlıdır (M2-07).

## Neden policy motoru M3'te — tap motorundan önce

Tappa tek firmayla başlıyor ama **çok tenant'lı satılacak**. Her müşterinin
gerçeği farklı: birinin statik IP'si var, diğerinin yok; biri QR'a güveniyor,
diğeri güvenmiyor; birinin şubeleri arasında personel dolaşıyor, diğerinin tek
tesisi var.

Bu farkları koda `if tenant == …` diye yazmak ya da her karar için boolean ayar
sütunu açmak iki şekilde çöker: (1) her yeni müşteri kod değişikliği ister,
(2) ayarlar birbirine karışınca hangi kuralın neden kazandığı açıklanamaz hale
gelir — mesai kaydı hukuki delil olabilecekken bu kabul edilemez.

Motor **tap motorundan önce** gelir, çünkü `tap.Decide` onun üstünde yazılacak.
Sonradan takılan bir policy katmanı, önce yazılmış `if` zincirini yeniden yazmak
demektir.

## Neden dashboard 1. değil 6. sırada

[docs/handoff.md](../handoff.md) §10 yol haritası **1. madde olarak Admin
Dashboard** diyor. Bu bilinçli olarak değiştirildi; sıfır hafızalı bir ajan
handoff'u okuyup "dashboard önce" sonucuna varmasın diye gerekçe burada:

- Handoff'un yol haritası, dashboard'un **backend'siz statik HTML mockup** olduğu
  döneme aitti ([ADR 0001](../adr/0001-stack-secimi.md) ile stack Go + templ oldu).
  Artık dashboard gerçek tablolardan okuyor: şemadan önce yazılırsa iki kez yazılır.
- Ürünü öldürebilecek iki şey temelde: **ctr replay açığı** (§4.4) ve **tenant
  sızıntısı** (§4.5). İkisi de M1–M2'de çözülür.
- [CLAUDE.md](../../CLAUDE.md) §8, `internal/domain/tap` ve `internal/sun` için
  **%90+ kapsam** istiyor. Bu çekirdek, üstüne ekran koymadan önce kanıtlanmalı.
- Dashboard **gerçek KF/KM verisiyle** açılıyor (M1-10 seed) — mockup aşaması
  atlanmış oluyor. Üstelik artık policy ekranını da taşıyor (M6-09/10/11).

Handoff'un ürün içeriği (hangi sekmeler, ne gösterecek) aynen geçerli; değişen
yalnızca sıra.

## Riskler

| Risk | Etki | Azaltma |
|---|---|---|
| SDM CMAC hesabı ilk denemede tutmaz (kısaltılmış MAC tuzağı) | M2 uzar | Önce RFC 4493 vektörleriyle CMAC'i kanıtla, sonra SDM katmanını ekle (M2-02 → M2-04) |
| Gerçek NTAG 424 etiketleri gelmeden doğrulama sahte kalır | M2 "yeşil" görünüp sahada patlar | Test vektörleri + en az bir **fiziksel** etiketle uçtan uca doğrulama (M8-05) |
| Policy motoru fazla genel → kimse kullanamaz | M6-09 rafta kalır | Sık kullanılan kurallar **form** olarak sunulur, ham JSON ileri kullanıcıya; M6-10 simülatörü sonucu önceden gösterir |
| Müşteri politikayla kendini güvensiz hale getirir | Ürün itibarı | Guardrail katmanı gevşetilemez (M3-05), özellik testiyle kanıtlanır (M3-08) |
| **Buddy punching çözülmüyor** — telefonunu veren çalışan | Parmak izine göre gerileme; müşteri ilk demoda sorar | Kabul edilen risk + yazılı satış cevabı + tespit sinyali (M6-11 eş-zamanlı tap çiftleri) |
| **GPS sahtelenebilir** — mock location uygulaması | GPS-only tap kanıt değil beyan | Politikayla `flag`'e çekilebilir (M3-06), GPS-only oranı raporlanır (M6-11) |
| **URL biriktirme** — bir kez gel, sonra uzaktan bas | Uzaktan sahte mesai | Tazelik penceresi guardrail'i (M5-10) + POST'suz GET sinyali (M6-11) |
| iOS Safari uzun ömürlü çerezi kısaltırsa oturum ölür | Ürünün "tanınma" vaadi çöker | Q11 — M5-01 öncesi gerçek cihazda ölçülür |
| Statik IP'ler müşteride zamanında hazır olmaz veya çalışan WiFi'a bağlanmaz | *proof of place* zayıflar, `flag` oranı artar | GPS yolu zaten var; pilotta IP eşleşme **oranı ölçülür** (Q14) |
| GDPR silme talebi × immutable transactions | Hukuki | Q13 — saklama/anonimleştirme politikası pilot öncesi netleşir |
| Tek kişilik ekip, geniş kapsam | Takvim | M5 sonunda çalışan akışı uçtan uca biter; M6+ paralel satış demosu yapılabilir |

## MVP kapsamı dışında

Bunlar **bilinçli olarak yok**. Talep gelirse yol haritasına alınır, sessizce
eklenmez:

bordro hesabı (ücret tutarı; M17 yalnız saat ve fazla mesai saati hesaplar) · izin/tatil yönetimi (→ M17) · vardiya planlama (→ M17) · çalışan
self-service saat görünümü (→ M9-05) · mobil uygulama (→ M16, isteğe bağlı) · çoklu dil (arayüz
İngilizce) · karanlık tema · SSO/SAML · muhasebe entegrasyonları (CSV/API ile
dışa aktarım var, entegrasyon yok) · politikaların tenant'lar arası paylaşımı
veya politika market yeri · **otomatik ödeme/abonelik tahsilatı** (Q24: iki
müşteri için fatura elle kesilir; sayım ve taslak M6-12'de otomatik).
