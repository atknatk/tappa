# Açık sorular ve bulgular

İki bölüm: **kötüye kullanım bulguları** (A/Y — plan denetiminde çıktı, çoğu
göreve dönüştü) ve **açık sorular** (Q — karar bekliyor).

**Cevaplanınca:** durumu `cevaplandı` yap, kararı tek cümleyle yaz, kalıcı sonucu
varsa bir ADR'ye veya ilgili görev kartına taşı.

Sahip: **A** = Atakan (ürün/ticari/hukuki karar) · **C** = Claude (teknik öneri
hazırlar, onay A'da).

---

## Bölüm 1 — Kötüye kullanım bulguları

2026-07-24 denetiminde çıkanlar: *"personel gerçekten geldi mi, gerçekten çıktı
mı"* sorusunu kimin nasıl atlatabileceği.

### Ciddi açıklar

| # | Bulgu | Sömürü | Durum |
|---|---|---|---|
| **A1** | **URL biriktirme.** `GET /t` sayacı ilerletmez (doğru UX kararı), çip ise her okumada `ctr`'ı artırır. SUN payload'ında zaman yok → URL "dokunuş oldu"yu kanıtlar, "**şu an** oldu"yu değil. | **Uçak modunda** plakete 10 kez dokun — çip `ctr`'ı artırır, URL adres çubuğunda görünür, istek sunucuya hiç ulaşmaz. Ertesi gün evden URL'yi aç → `GET` *o an* kaydedilir → 5 sn sonra POST → tazelik penceresi içinde → geçer. Düşük trafikli plakette çalışır (yoğunda biriktirilenler başkasının tap'iyle ölür). | ⚠️ **ÇÖZÜLMEDİ — kabul edilen risk.** İlk işaretlemem yanlıştı: [M5-10](m5-tap-akisi.md) tazelik penceresi *farklı* bir tehdidi kapatıyor. Azaltma (Q21): `tap:ctrGap` + `base:ctr-gap-review` politikası, kaynak kapsamlı. Kayıt: ADR 0005 ([M3-09](m3-policy-motoru.md)) |
| **A2** | **QR + sahte GPS.** QR statiktir, fotoğraflanır, süresiz geçerlidir. Karar tablosu QR'da "IP **veya** GPS" istiyor. | Hiç işyerine gelmeden `ok` + APPROVED. NFC'de en azından bir kez fiziksel dokunuş gerekiyor; QR'da o bile yok. | ✅ **Q15 cevaplandı:** `base:qr-requires-ip` — QR'da IP zorunlu, GPS yetmez |
| **A3** | **GPS sahtelenebilir.** Mock location Android'de root gerektirmiyor. GPS-only tap → `ok`, trust 50, APPROVED damgası. | Web'de konum doğrulaması yok; attestation uygulama kurulumu ister, bu da app-less vaadine aykırı. GPS yolunda "oradaydı" kanıt değil **beyan**. | ✅ **Q16 cevaplandı:** `base:gps-only-allow` tenant anahtarı, varsayılan `ok` + [M6-11](m6-dashboard.md) oran raporu |
| **A4** | **Buddy punching çözülmüyor.** Maria telefonunu Joseph'e verir → dört kanıtın dördü de geçer, trust 100, APPROVED. | Yerine geçtiğimiz parmak izi sisteminin **çözdüğü** tek şey. handoff §2 bu üstünlüğü hiç anmıyor; müşteri ilk demoda soracak. | ✅ **Q19 cevaplandı:** kabul edilen risk (ADR 0005, [M3-09](m3-policy-motoru.md)) + tespit sinyali [M6-11](m6-dashboard.md) |

### Yapısal boşluklar

| # | Bulgu | Durum |
|---|---|---|
| **Y1** | **Çapraz lokasyon tap'i tanımsız.** Maria St Julians'a kayıtlı, Hamrun'da basıyor (zincirde normal). Geç kalma hangi vardiyaya göre — profil mi, tap edilen lokasyon mu? Yanlış seçim her gün yanlış "geç kaldı" üretir. | ✅ **Q17 cevaplandı:** tap edilen lokasyonun vardiyası + not; departman vardiyası yine ezer |
| **Y2** | **Çapraz tenant tap'i tanımsız.** İlk kapanışım yüzeyseldi: `sys:no-session`'a bağlamak yetmiyor, çünkü **oturum araması tenant kapsamlı olamaz** — tag UID de çerez de tenant taşımıyor, tenant tam da o iki aramanın sonucu. `token_hash` global UNIQUE olduğu için arama **başarılı olur** ve elde `Employee{KM}` + `Tag{KF}` kalır. | ✅ Yeniden çözüldü: `sys:tenant-mismatch` guardrail'i (sıra 1, [M3-05](m3-policy-motoru.md)) + M1-01 ADR'sine **tenant çözümleme istisnası** (madde 7) + `db/queries/resolve.sql` ayrımı ([M1-08](m1-veri-katmani.md)) · **M11 güncellemesi (2026-10-11):** aynı **holding**'deki iki tenant arasında çapraz dokunuş artık **tanımlıdır** — kayıt işverende (oturumun tenant'ı), plaketin tenant'ı yalnız kapalı bir izdüşüm (`site_punches`) görür, `sys:tenant-mismatch` yalnız holding dışı tenant için eşleşir; tenant sınırı yalnız kapalı `holding_*` listesinde aşılır ([ADR 0027](../adr/0027-holding-ve-capraz-tenant-dokunusu.md)). Holding dışı tenant için yukarıdaki çözüm aynen geçerlidir |
| **Y3** | **FLAGGED onayı `transactions`'a ikinci satır yazıyor** → tablo anlamı bulanıklaşıyor, saat toplamı şişebilir. | ✅ **Q20 cevaplandı:** ayrı `transaction_reviews` tablosu ([M1-06](m1-veri-katmani.md), [M6-04](m6-dashboard.md)) |
| **Y4** | **IP kanıtı pratikte çalışmayabilir.** IP 50 puan (GPS'in 30'undan fazla) ama şartı: telefon **mekânın WiFi'ında** olmalı. Planda "çalışan WiFi'a bağlanır" adımı hiç yoktu. Misafir WiFi ayrıca binanın dışını da kapsar. | ✅ **Q14 cevaplandı:** onboarding'e WiFi adımı ([M5-02](m5-tap-akisi.md)), pilotta oran ölçümü ([M8-06](m8-deploy-pilot.md)) |
| **Y5** | **Unutulan çıkış için politika yok.** Otomatik kapatma var mı, açık gün kaç saat sayılır? Restoranda haftalık olay. | ✅ **Q18 cevaplandı:** otomatik kapatma YOK; açık kayıtlar anomali listesinde, müdür manuel çıkış girer |
| **Y6** | **Oran sınırı §4.6 ile çelişiyordu** ("aşımda kayıt yazılmaz"). | ✅ Düzeltildi — [M5-03](m5-tap-akisi.md): sınır meşru tap'in değemeyeceği kadar geniş, aşanlar `audit_log`'a |
| **Y7** | **Çevrimdışı kuyrukta `occurred_at` sınırsız** — istemci istediği saati iddia edebilir. | ✅ `base:queued-window` politikası olarak [M3-06](m3-policy-motoru.md)'da |

### İkinci denetim — dış göz (2026-07-24)

Plan üç bağımsız ajana okutuldu (tutarlılık · güvenlik · pratiklik). Yukarıdaki
A/Y maddelerine ek olarak çıkanlar ve nereye işlendikleri:

| # | Bulgu | Durum |
|---|---|---|
| **K1** | `occurred_at` istemciden geliyor ve hiçbir guardrail sınırlamıyor. Zaman dört kanıtın **hiçbirinde** yok; yani mesai kaydının en önemli alanı tek doğrulanmamış girdi. Sınırı yalnız `base:queued-window`'a bırakmak yetmez — o baseline, tenant kapatabilir. | ✅ `sys:occurred-at-bound` guardrail'i (sıra 5) + `tap:occurredAtSkewSeconds` anahtarı + [M5-05](m5-tap-akisi.md) |
| **K2** | Motor yetkilendirmeye de bakıyor ama varsayılan `review` → **fail-open**. `policy:edit` için "review" anlamsız; yeni tenant'ta hiç yetki politikası bağlı olmadığı için herkes politika düzenleyebilir. Guardrail listesinde motoru koruyan tek satır yoktu. | ✅ Eylem ad alanına göre **iki varsayılan** (`tap:*` → `review`, diğerleri → `deny`) + `sys:policy-edit-owner-only`, `sys:no-self-review` guardrail'leri |
| **K3** | Tenant çözümlemesi RLS bağlamından **önce** gelmek zorunda; "her erişim `WithTenant`" kuralıyla çelişiyor. Çözülmezse ya bypass eklenir ya tap hiç çalışmaz. | ✅ M1-01 ADR madde 7 (dar, adlandırılmış, testli istisna) |
| **Y-B** | `ignore` effect'i tenant'a açıktı ve öncelik sırasında hiç yoktu. *"22:00'den sonra `ignore`"* politikası gece vardiyasını sessizce ödenmez kılardı — §4.6'nın aynadaki hâli. | ✅ `ignore`/`redirect` **yalnız guardrail**; doğrulama tenant/baseline belgesinde reddediyor; öncelik `deny > ignore > review > allow` |
| **Y-C** | `transaction_reviews`'a kısıt yoktu: tekrar onay, `ok` kayda "rejected" yazıp saat silme, kendini onaylama. Q20 `transactions`'ı korudu ama etkin durumu sınırsız değiştirilebilir kıldı. | ✅ `UNIQUE (transaction_id)` + yalnız `verdict='flag'` hedefi + `reviewer_id <> employee_id` ([M1-06](m1-veri-katmani.md)) **Not (2026-12-14, ADR 0037 T148-6):** `reviewer_id <> employee_id` iki ayrı kimlik uzayını karşılaştırdığı için hiç tutmuyordu. Öz-karar bugün sahibin kurduğu bağla (`employees.admin_user_id`) ve bağlı girişte uygulanır (M17-49…M17-51); bağlanmamış giriş kapsanmaz. |
| **Y-D** | **Müdür kimlik basabiliyor:** davet kodu panelde görünüyor → sahte profil → kendi telefonunun ikinci profilinde aktivasyon → her gün trust 100. Buddy punching değil: çalışan hiç yok, iş birliği gerekmiyor. | ⚠️ Kabul edilen risk (ADR 0005) + tespit sinyali [M6-11](m6-dashboard.md) + Q02 çözülünce kod çalışanın kendi kanalına ([M5-02](m5-tap-akisi.md)) **Not (2026-12-14, ADR 0037 §5):** M6-11'in tespit sinyalleri 2026-08-12'de düştü (`m6-dashboard.md`), yani satırdaki hafifletme bugün yok. Kabul edilen risk ADR 0005'teki haliyle durur. Yöneticinin kendi kaydına kararı Y-D'nin değil ADR 0037'nin konusudur. |
| **Y-E** | **Mekânda bırakılmış proxy:** WiFi'da prizde duran ucuz telefon + VPN → evden gelen tap'in kaynak IP'si mekânın IP'si → `ok`, trust 70. GPS-only oranında **görünmez**, tersine kayıtlar "en güvenilir" görünür. | ⚠️ Kabul edilen risk (ADR 0005) + `tap:gpsConflict` anahtarı + `base:gps-conflict-review` + [M6-11](m6-dashboard.md) metriği |
| **Y-F** | Sekiz guardrail arasında **sıra tanımsızdı** — §5'in normatif "ilk eşleşen kazanır" garantisi M3'e taşınırken düşmüş. Yanlış sıra: bilgi sızıntısı, müdüre push seli, replay penceresi. | ✅ M3-05'te 1→10 **normatif sıralı liste** + M3-08'de sıra testi |
| **Y-G** | §5 satır 1–2, satır 3'ten önce geldiği için **oturumsuz reject kaydı** yazılmak zorunda; `employee_id` NOT NULL varsayımıyla INSERT patlar → §4.6 tam da var oluş senaryosunda ihlal. | ✅ `employee_id`/`location_id`/`department_id` nullable + CHECK ([M1-06](m1-veri-katmani.md)) |
| **Y-İ** | `practice` (ve `channel`) istemci gövdesinden geliyordu. `practice=true` ile çıkış kaydını zincirden düşürüp 3 saati 11 saat göstermek mümkün. | ✅ İkisi de **sunucuda türetilir** ([M4-06](m4-tap-motoru.md)) |
| **Y-J** | Policy motoru için nicel sınır yoktu; tek VPS'te tek process — 200 belge × 500 ifade yazan bir tenant tüm tenant'lar için servisi durdurabilirdi. | ✅ M3-03'e belge/ifade/kota sınırları; M9-06 simülatörü aralık sınırlı ve arka planda |
| **Y-K** | "En kısıtlayıcı kazanır" + kaynak kapsamı birlikte **dar istisna yazmayı imkânsız** kılıyordu; müşterinin tek gevşetme yolu korumayı 9 şubede birden kapatmaktı. | ✅ **Spesifik kaynak, genel kaynağı ezer** ([M3-04](m3-policy-motoru.md)) |
| **Y-L** | `TAPPA_GPS_RADIUS_M` ve `TAPPA_DEBOUNCE_SECONDS` yalnız `> 0` kontrolünden geçiyor. `=20000000` tek satırla tüm parkta *proof of place*'i sessizce kapatır. | ✅ M3-05 kabul kriteri: config guardrail'in ilan ettiği **aynı sabitlerden** okur, aralık dışı → başlangıçta hata |
| **P1** | Yasal metinler (GDPR Art. 13, DPA, gizlilik, imprint) planda **hiç yoktu**. | ✅ Q23 — dağıtıldı + [M8-06](m8-deploy-pilot.md) pilot kapısı |
| **P2** | Admin kullanıcı şeması yoktu; M6-01 gizlice bir migration taşıyordu. | ✅ Yeni görev [M1-11](m1-veri-katmani.md) |
| **P3** | Tahsilat hiçbir yerde yoktu — "MVP dışı" listesinde bile. | ✅ Q24 — yeni görev [M6-12](m6-dashboard.md) + roadmap kapsam dışı notu |
| **P4** | Üretim tenant'ını kimin kuracağı tanımsızdı; seed açıkça sahte. | ✅ Yeni görev [M8-07](m8-deploy-pilot.md) |
| **P5** | Simülatör mevcut şemayla çalışamaz: bağlam anahtarları `transactions`'a yazılmıyor. | ✅ `policy_context jsonb` ([M3-07](m3-policy-motoru.md)), **1. günden** yazılır |
| **P6** | iPhone X ve öncesi arka planda NFC okuyamaz → kalıcı QR → Q15 gereği IP zorunlu → her gün flag. | ✅ [M5-08](m5-tap-akisi.md) notu + [M8-07](m8-deploy-pilot.md) telefon envanteri |
| **P7** | `router.go`'daki "bounded by cfg.TrustedProxies" yorumu **bugün yanlıştı** (chi RealIP koşulsuz güvenir). | ✅ Kod yorumu düzeltildi ([internal/httpx/router.go](../../internal/httpx/router.go)) |
| **P8** | Mekanik tutarsızlıklar: ctr eşiği iki yerde farklı · mermaid'de M2→M4 kenarı yok · "8 tablo" · M6 "dört sekme" · `sys:no-session` effect'i · kırık çapa · UID örnekleri 8 hane · `K_sdmfilekey`/`K_sdmfileread` · CLAUDE.md "üçünden biri" · state.md'de çift paragraf. | ✅ Hepsi düzeltildi |
| **P9** | Kalanlar: `Makefile` `seed` hedefi `psql` istiyor ama ön koşullarda yok · `govulncheck@latest` pinleme ilkesiyle çelişiyor · `sqlc.yaml`'daki `inet` override'ı skaler, Q07 dizi istiyor · `redline-check.sh` R5 beş unsurdan yalnız dördünü tarıyor. | ⏳ **Q25** |

> **Neden çoğu "politika" oldu:** bu kararların doğru cevabı müşteriden müşteriye
> değişiyor. Statik IP'si olmayan bir tesiste "GPS yetmez" demek sistemi
> kullanılamaz kılar; kamera altında çalışan bir zincirde ise doğru karardır.
> [Policy motoru](m3-policy-motoru.md) bu yüzden var — kararı koda gömmek yerine
> müşteriye veriyoruz, ama **kırmızı çizgileri guardrail katmanıyla kilitleyerek**.

---

## Bölüm 2 — Açık sorular

| ID | Soru | Bloklar | Sahip | Durum |
|---|---|---|---|---|
| Q02 | **E-posta sağlayıcısı.** Davet linki, şifre sıfırlama, rapor gönderimi buna bağlı. Postmark / Resend / SES / kendi SMTP. AB bölgesi ve GDPR işleme sözleşmesi şart. | M5-02, M7-04 | A | **AWS SES `eu-central-1`, SMTP + `net/smtp`** (2026-10-03) — aşağı bak |
| Q03 | **Admin şifre hash'i.** stdlib'de uygun KDF yok. Öneri: `golang.org/x/crypto/bcrypt` veya `argon2id`. CLAUDE.md §1 gereği yeni bağımlılık onay ister. | M6-01 | C→A | **bcrypt** (2026-07-26) — aşağı bak |
| Q05 | **SDM mirroring modu.** Plain (UID + ctr açık) mı, şifreli PICC data mı? Karar ADR 0003 olacak. | M2-01 | C→A | **plain** (2026-07-26) — aşağı bak |
| Q06 | **Etiket anahtar stratejisi.** Plaket başına rastgele mi, master'dan UID ile türetilmiş mi? Türetme encode'u kolaylaştırır ama master sızarsa tüm park düşer. | M2-01/M2-05 | C→A | **plaket-başına rastgele** (2026-07-26) — aşağı bak |
| Q07 | **`locations.static_ips` tipi.** `inet[]` (tek IP = /32) mi `cidr[]` (aralık) mi? Müşteri ISS'i /29 blok verirse aralık gerekir. | M1-03 | A | **cidr[]** (2026-07-25) — aşağı bak |
| Q08 | **Domain + marka tescili.** `tappa.mt` / `tappa.io` alınmadı, EUIPO taraması yapılmadı. SUN URL'sinde geçiyor. | M8-05, M5-01 (ölçüm), M8-02 | A | açık |
| Q09 | **VIES doğrulaması MVP'de zorunlu mu?** Servis sık kesilir. Öneri: format zorunlu + VIES "en iyi çaba", başarısızsa `vat_verified=false` ve panelde uyarı. | M7-02 | C→A | açık |
| Q10 | **Etiket tedarikçisi ve encode akışı.** Ölçekte encode'lu tedarikçi mi, kendimiz mi? Anahtar teslimi ve döndürme nasıl? | M0 (sipariş), M8-05 | A | **kendimiz encode ederiz** (2026-08-19) — aşağı bak. ⚠️ **Aracın kendisi hâlâ seçilmedi** ve seçim kullanıcının (§1). |
| Q11 | **iOS Safari çerez ömrü.** Oturum 1 yıl hedefleniyor; Safari ITP altında gerçek bir iPhone'da NFC → Safari akışıyla **ölçülmeli**. "Telefon seni tanır" vaadi buna dayanıyor. **M5-01 (`a71e1b2`) kodu tamamlandı ve bunu BLOKLAMIYOR:** sunucu tarafı ölçümden bağımsız (`Set-Cookie`, `httpOnly`, `SameSite=Lax`, `Max-Age=31536000`) ve sonuç kod tasarımını değiştirmez, o yüzden kabul kriteri olamaz (kart düzeltmesi, 2026-07-31). Ölçülecek olan: **sunucunun yazdığı httpOnly** çerez ITP altında 1 yıl yaşıyor mu (7 günlük kırpma JS ile yazılan çerezlere ait — doğrulanması gereken bu ayrım). Gerçek cihaz turu M8-05'te. | hiçbir şeyi bloklamıyor (bilgi: M8-05) | C | **açık — kullanıcı ölçümü bekliyor** |
| Q12 | **Barındırma.** VPS sağlayıcı ve managed Postgres, AB bölgesi, yedek politikası, ~€30-50 bütçe. | M8-02 | A | açık |
| Q13 | **GDPR silme talebi × immutable `transactions`.** Öneri: `employees` üzerinde anonimleştir, `transactions` korunur — hukuki onay ister. Saklama süresi de burada. | M8-06, **M16-55 (owner metni — bayrak arkasında), M16-58, M16-61** (Faz H — K-A'nın kapısı; K-D'nin *"adsız kayıt delil midir?"* sorusu aynı hukuk turunda) | A | açık. **Not (2026-12-10, M17-05):** yeni kişisel veri tablosu `employee_personal_details` (00123; kimlik kartı ve pasaport numarası, doğum tarihi, cinsiyet, uyruk, adres, telefonlar, takma ad, tebrik dili ve bayrağı — ADR 0052 K6) bu sorunun anonimleştirmesine girmeden üretime çıkmaz (M17-05'in sevk kapısı; M17-11 denetler). Anonimleştirme yolu yazıldığında tabloyu kapsar: satırın alanları NULL'a (tebrik bayrağı varsayılanına) çekilir ya da satır silinir — `tappa_app`'in DELETE'i yoktur, yol kendi yetkisini taşır; pozitif izin listesinde (`internal/domain/tenant` `personaldetails_scan_test.go`) adıyla ayrılmış bir yeri vardır. **Not (2026-12-14, ADR 0037 §7, T148-6):** anonimleştirmede `employees.admin_user_id` NULL'lanır. 00135'ten beri bağı değiştiren ifadeyi, işareti işletmenin oturum alabilen bir sahibi olmayan işlem yazamaz. Anonimleştirme yolu ya o işareti taşır ya da `deploy/README.md`'nin M17-51 bakım yolunu izler. **Not (2026-12-21, M17-20):** iki yeni kişisel tablo `leave_records` ve `leave_steps` (00144; izin tipi — hastalık, doğum — sağlık verisine yakındır, GDPR md. 9; ret gerekçesi serbest metindir) bu sorunun anonimleştirmesine girmeden üretime çıkmaz (M17-05'in sevk kapısı, `deploy/README.md`). İki tablo append-only'dir (`tappa_forbid_mutation`, her rol; `tappa_app`'in UPDATE ve DELETE'i yoktur): anonimleştirme yolu ya kendi yetkisini ve bekçinin bilinçli istisnasını taşır ya da kişinin bağını (`employee_id`) değil adını anonimleştirir — karar bu sorunun hukuk turundadır. Pozitif izin listesinde (`internal/db/leave_test.go`, `leavePlaces`) yolun dosyası yazıldığında adıyla yer alır. **Not (2026-12-22, Faz D açılışı, Q95):** reddedilen iznin serbest metin gerekçesinin (`leave_steps.reason`) saklama süresi öteki izin verileriyle aynı hukuk turundadır; Q95 (a) onu kaydın yazarına, merkeze ve sahibe gösterir, saklanma süresini değiştirmez. |
| Q28 | **Uyarı hedefi ve log saklama süresi.** M8-03 altı sinyali log'dan **hesaplanabilir** kıldı (olay adları ve eşikler yazılı, testle pinli) ama **hiçbir teslimat kanalı yok**: bir eşik aşıldığında kimse haberdar olmuyor. İki karar birlikte: **(a)** uyarı nereye gidecek — kümedeki mevcut SigNoz kurulumu mu, e-posta mı (Q02'ye bağlanır), başka bir şey mi; **(b)** log'lar ne kadar saklanacak — bugün node'da bir **süre** değil bir **boyut** var (10Mi × 5) ve gerçek üst sınır *"bir sonraki deploy"*, ⚠️ ve `tappa` namespace'i işletmediğimiz bir SigNoz toplayıcısına **rıza verilmeden** dahil edilmiş durumda, TTL'i **doğrulanamadı**. 🔴 GDPR bağı gerçek: log satırları IP ve çalışan id'si taşır, ve Q13'ün silme akışı `employees` üzerinde bir UPDATE'tir — **log'a ulaşmaz**. ⚠️ Bu soru M8-03'ten **önce yoktu** ve yokluğu ölçülerek bulundu: kart *"teslimat Q12'ye bağlı"* diyordu, oysa Q12 **barındırma** sorusudur (2. tur denetimi, 2026-08-19). | M8-06 (pilot kapısı) · M8-03 kriter 3-4 | A | ✅ **(a) CEVAPLANDI (2026-10-09/11, kullanıcı):** healthchecks.io — uptime heartbeat + gece yedeği (T116) ve SigNoz'un yedi log kuralı → `tappa-signals` (T118, `588f1e1`); Telegram + e-posta. **(b) CEVAPLANDI (2026-10-14, kullanıcı): log'lar 15 gün** — SigNoz'un ölçülen TTL'i, değiştirilmedi; aşağı bak. |
| Q30 | **Gün dönümü değerleri, canlıya çıkmadan önce (M15 Faz A).** Varsayılan 05:00 (ADR 0032 §A.2; kademe işletme → şube (profil) → departman → kişi) KF'ye uyar (10:00–22:00, Rusty Bar 18:00–02:00 — çakışma yok) ama seed'deki **KM** departmanlarıyla çakışıyor: *KM Pastry & Bakery* 04:00–12:00 (05:00 vardiyanın içinde → 12:05 çıkışı `in` olur), *KM Meat Production* 05:00–13:00 (04:50'de gelen önceki iş gününe düşer) (`test/fixtures/seed.sql:195-211`). Faz A ayarsız sevk edilirse KM'de zinciri **bugünkünden kötü** bozar; üretimdeki vardiyalar seed'den farklı olabilir. **Öneri:** KF işletme kesimi **05:00**; KM işletme kesimi **23:00** (KM'nin bütün departmanları 04:00–17:00 arasında, payıyla 03:00–19:00 — ayar ekranının önerisi de bu aralığın dışını önerir); deploy'dan önce M15-08'in salt okunur çakışma raporu üretimde koşar, çakışan her değer onunla birlikte onaylanır. | M15-08 (deploy) | A | **cevaplandı (2026-10-21)** — KF işletme kesimi 05:00, KM 23:00; yayından önce Account'taki çakışma kontrolü üretimde yeniden bakılır. Pilot olmayan iki canlı tenant: varsayılan 05:00, çakışırsa owner panelinin her ekranında `PanelNotice` ve owner kendisi ayarlar (M15-08 adım 3a). ADR 0032 *Kabul notu* |
| Q31 | **`/v1` punch akışı: düzeltilmiş yön ve onaylı talepler (M15 Faz B/C × M11) — Faz B'nin sevk kapısı.** (a) Çalışanın seçtiği yön akışa **işaretsiz** gider (`punch_events.direction` = `transactions.type`, K-40; akış canlı — `00048`–`00052`); dış sistem (KF-RMS / KM-ERP) kendi eşlemesini yapıyorsa ADR 0032 §A.6'nın *"çıkış yalnız kendi iş gününün girişini kapatır"* koruması orada yoktur. (b) Onaylı talep `channel='manual'` satır yazar ve akışa **hiç girmez** (`punch_events_channel CHECK (channel IN ('nfc','qr'))`, K-6). **Öneri:** (a) canlıda aktif API anahtarı ya da webhook'u olan bir tenant varsa **evet** — eklemeli, isteğe bağlı `directionSource` alanı (v1 ile geriye uyumlu) M15-13 kartıyla **Faz B ile birlikte**; M15-11 Q31 cevaplanmadan `main`'e girmez; (b) K-6 aynen — panel bunu API'li tenant'a bir cümleyle söyler. | M15-11 (sevk), M15-13 | A | **cevaplandı (2026-10-21)** — evet — `directionSource: auto\|employee` (isteğe bağlı, v1 ile geriye uyumlu), M15-13 ile Faz B birlikte (koşulsuz); onaylı talepler akışa girmez (K-6) |
| Q32 | **Talep sonucunun çalışana bildirimi (M15 Faz C).** Müdür bir talebi onaylar ya da reddeder; çalışan sonucu **M9-05'e (çalışan self-service saat görünümü, todo) kadar göremez** — e-posta yok, M9-02'nin push'u yöneticiye yöneliktir, ve sonuç ekranına her ekleme CLAUDE.md §9 sorusudur. (Önceki gerekçe *"onay sonraki dokunuşun yönünü düzeltir"* yanlıştı: onaylanan manuel satır geçmişteki çifti kapatır, sonraki dokunuşun yönü zaten iş günü kuralıyla doğrudur.) **Öneri:** M15'te **bildirim yok**; reddedilen talep müdürle konuşulur; pilotta talep edilirse ayrı bir §9 kararıyla ya da M9-05'in parçası olarak. | — (M15'i bloklamaz) | A | **cevaplandı (2026-10-21)** — M15'te bildirim yok; çalışan sonucu M9-05 ile görür; pilotta istenirse ayrı karar |
| Q33 | **Sonuç ekranı başlığının kelimesi (M15 Faz B, §9).** Tap düğmesi *"Clock in / Clock out"* diyecek; sonuç başlığı bugün *"Tapped in / Tapped out"* (`web/templates/pages/view.go:389-399`, testler ve golden'larla pinli), talep kartı *"you clocked in"*. Üç yüzeyde iki fiil. Başlığı değiştirmek sonuç ekranının metnidir — CLAUDE.md §9 sorusu. **Öneri:** başlık **"Clocked in / Clocked out"** (tek fiil; golden'lar bilinçli yeniden üretilir) ve çalışana görünen notlar insan dilinde (*"You chose Clock out."*, *"Your previous clock-in has no clock-out."*; kayıt notları ayrı kalır — ADR 0032 §B.4). *Hayır* ise kelime ayrılığı kabul edilmiş bir sınırdır. | M15-12 | A | **cevaplandı (2026-10-21)** — sonuç başlığı "Clocked in / Clocked out"; çalışana görünen notlar insan dilinde (ADR 0032 §B.4); golden'lar bilinçli yeniden üretilir (M15-12) |
| Q34 | **E-posta değiştirme M14'ün içinde mi (ADR 0031 K-15, bulgu 12)?** M14'te e-posta global tekildir (K-1) ve kimliğe aittir; `admin_users.email` bir aynadır (K-14). Var olan kimliğin adresini değiştirmek mevcut parola + yeni adresin doğrulanması + eski adrese bildirim + çakışmada aynı *"gelen kutunu kontrol et"* + aynanın bütün işletmelerde definer ile güncellenmesini ister. (a) M14'ün dışında, kendi kartı ve kararıyla; (b) M14'e ek kart. **Öneri: (a)** — ADR 0031 (a)'yı varsayar. | M14-01 | A | **cevaplandı (2026-10-22, kullanıcı): (a)** — e-posta değiştirme M14'ün dışında; kendi kartı ve kararıyla gelir (backlog **T173**). ADR 0031 §13 K-15 |
| Q35 | **Uygulamanın adı ve paket / bundle kimliği (M16, ADR 0045).** Kullanıcıya görünen marka *Taptime* (redline B1); mevcut encode rölesi `mt.taptime.relay` paketini kullanıyor (`android/README.md`). Personel uygulaması için mağaza adı, Android paket adı ve iOS bundle kimliği gerekir; paket adı ve bundle kimliği **yayından sonra değiştirilemez**, ve ikisi `/.well-known` dosyalarına yazılır. **Öneri:** mağaza adı *"Taptime"* (kullanılabilirlik mağazada kontrol edilir), paket ve bundle `mt.taptime.app`; röle adı değişmez. **Not (2026-11-14, kullanıcı):** uygulamalar **Everva Bilişim**'in Apple Developer ve Google Play hesaplarından yayımlanır; kimlik sorusu yine açık (öneri değişmedi), Apple Team ID kullanıcıdan alınacak. | M16-08, M16-11, M16-15 | A |  **cevaplandı (2026-11-14, kullanıcı): öneri** — mağaza adı *Taptime*, paket ve bundle `mt.taptime.app`; röle `mt.taptime.relay` değişmez; yayıncı Everva Bilişim; Apple Team ID kullanıcıdan alınacak (M16-08 config'ten okur) |
| Q36 | **Mobil bağımlılıklar ve CI (M16, CLAUDE.md §1).** (a) **Compose artefakt kümesi:** kullanıcı Jetpack Compose'u seçti; hangi artefaktlar — öneri: Compose BOM + `ui` + `foundation` + `activity-compose`, **`material3` yok** (marka bileşenleri elle, `tappa-brand`), `androidx.lifecycle` yalnız gerekirse. (b) **Play Integrity istemci kütüphanesi** (`com.google.android.play:integrity`, Faz E) — Google Play hizmetlerine bağlanır; öneri: Faz E'de, yalnız bu. (c) **Uygulama içi QR okuma:** ML Kit · ZXing · hiçbiri — öneri: **hiçbiri** (sistem kamerası QR'ı okur, App Link / Universal Link uygulamayı açar; iOS'ta gerekirse AVFoundation platformdan). (d) **CI:** bugün hiçbir mobil derleme CI'da koşmuyor; öneri: Android JVM testleri Linux runner'da CI'a girer, iOS derlemesi yerelde (macOS runner maliyeti). iOS'ta Swift Package / CocoaPods yok. | M16-11, M16-15, M16-22, M16-25 | C→A |  **cevaplandı (2026-11-14, kullanıcı): öneri** — (a) Compose BOM + `ui` + `foundation` + `activity-compose`, `material3` yok; (b) Play Integrity yalnız Faz E'de; (c) uygulama içi QR kütüphanesi yok; (d) Android JVM testleri CI'da, iOS yerelde |
| Q37 | **Go tarafında attestation bağımlılığı (M16 Faz E).** App Attest nesnesi CBOR'dur; Play Integrity yanıtı şifreli/imzalı bir JWT'dir. (a) CBOR: `fxamacker/cbor` gibi bir kütüphane mi, yalnız App Attest'in kullandığı alt kümeyi okuyan elle yazılmış küçük bir çözücü mü (stdlib + test vektörleri) — öneri: **elle yazılmış alt küme**, Apple'ın örnek nesneleriyle bilinen cevap testleri. (b) Play Integrity: Google'ın sunucu API'sine çağrı (servis hesabı, ağ, Google'a veri) mı, Play Console'dan indirilen anahtarlarla **yerel** çözme/doğrulama mı — öneri: **yerel** (stdlib AES-GCM + ECDSA; AES key-wrap küçüktür ve RFC 3394 vektörleriyle sınanır). **Doğrula:** yerel doğrulamanın Play Integrity'de bugün hâlâ desteklendiği. | M16-25 | C→A | açık — bloklar M16-25 |
| Q38 | **`qr_live` ve `/v1` punch akışı (M16 Faz D × M11).** Akış tetikleyicisi `NEW.channel NOT IN ('nfc', 'qr')` satırını atlar (`00067:193`, Go aynası `feedEligible` `internal/domain/checkin/checkin.go:1687`), `/v1` şeması kanalı `enum: [nfc, qr]` diye kapatır (`internal/handler/api/openapi.yaml:1105`, `:1170`). Hiçbir şey yapılmazsa canlı QR dokunuşları dış sisteme (KF-RMS / KM-ERP) **sessizce hiç gitmez**. (a) akışa girer, `channel: qr` olarak, ve isteğe bağlı eklemeli bir alan (`qrKind: static\|live`) taşır — v1 ile geriye uyumlu, Q31'in `directionSource` emsali; (b) yeni enum değeri `qr_live` — katı istemcileri kırar; (c) akışa girmez. **Öneri: (a).** Ayrıca **`tagId`:** canlı QR dokunuşunun plaketi yoktur; şema alanı zaten `["string", "null"]` ve açıklaması *"The plaque touched (also for a QR punch)"* der (`openapi.yaml:1130-1133`). Öneri: `qr_live` olayında `tagId: null`, açıklamaya *"null for a live QR punch: there is no plaque"* eklenir — dış sistemin `tagId`'yi zorunlu sayıp saymadığı KF-RMS / KM-ERP için sorulur. | M16-19, M16-21 | A | **cevaplandı (2026-11-19, kullanıcı): (a)** — `qr_live` akışa `channel: qr` olarak girer, isteğe bağlı eklemeli `qrKind: static\|live` alanı taşır (v1 geriye uyumlu); `tagId` canlı QR olayında `null`, açıklamaya *"null for a live QR punch: there is no plaque"* |
| Q39 | **Süresi dolmuş ya da imzası bozuk canlı QR token'ı (M16 Faz D, §4.6).** (a) İmza bozuk → `reject` (yeni guardrail; §5 satır 2'nin eşi: sahtecilik denemesi, kayıt yazılır); (b) imza geçerli ama pencere dolmuş (fotoğraflanmış canlı QR) → `flag` + not (en fazla statik QR kadar kanıt; kayıt yazılır, onay kuyruğu); (c) ikisi de yalnız *"ekranı yeniden okut"* sayfası, kayıt yok. **Öneri: (a) + (b)** — (c) kimliği bilinen bir kişinin denemesini kayıtsız bırakır. Pencere ~20 sn + ağ payı; pay değeri M16-21'de ölçülür. | M16-19, M16-21 | A | **cevaplandı (2026-11-19, kullanıcı): (a) + (b)** — imza bozuk → `reject` (yeni guardrail, kayıt yazılır); imza geçerli, pencere dolmuş → `flag` + not (kayıt yazılır, onay kuyruğu); pay değeri M16-21'de ölçülür |
| Q40 | **Tarayıcı oturumu ile uygulama cihazı bir arada yaşar mı (M16, ADR 0026 md. 3).** Bugün ikinci cihazın aktivasyonu öncekileri iptal eder (`internal/handler/activate.go:1068-1077`). (a) Kişi başına **tek** "kim" kimlik bilgisi: uygulama aktivasyonu tarayıcı oturumlarını, tarayıcı aktivasyonu uygulama cihazlarını iptal eder; (b) ikisi birlikte yaşar (aynı telefonda uygulama + tarayıcı). **Öneri: (a)** — müdürün *"telefonlarını çıkar"*ı tek bir şeyi kapatır (deaktivasyon ise hiçbirini iptal etmez — kullanıcı kararı 2026-08-07, `db/queries/sessions.sql:85`), iki cihaz sinyali okunur kalır; bedeli: uygulamaya geçen çalışan yeni bir davet ister (müdür yeniden gönderir). Ayrıca öneri: davet linki (`/activate`) Universal Link'e **bağlanmaz** (M16-08) — tarayıcı aktivasyonu uygulama kurulu diye değişmez. | M16-07, M16-08, M16-12, M16-16 | A |  **cevaplandı (2026-11-14, kullanıcı): (a)** — kişi başına tek "kim" kimlik bilgisi (uygulama aktivasyonu tarayıcı oturumlarını, tarayıcı aktivasyonu uygulama cihazlarını iptal eder; deaktivasyon hiçbirini iptal etmez); `/activate` Universal Link'e bağlanmaz |
| Q41 | **Eski iPhone'un (7–X) uygulama tap ekranı — CLAUDE.md §9.** Bu telefonlar plaketi yalnız uygulama içinden, bir düğmeyle başlayan Core NFC oturumuyla okur. (a) Ekran tarayıcı tap ekranının **aynısı** (ad, *"Clock in"* / *"Clock out"* — tahmin `GET /app/v1/me`'den; iş günü kademesi profil şubesine bağlı olduğu için (ADR 0032 K1) plaketsiz hesaplanabilir — ve *"Not right? …"*); basılan düğme NFC okumayı başlatır, okuma bitince dokunuş o yönle gönderilir — **tek ekran, tek düğme korunur**; (b) önce *"Scan"* düğmesi, okumadan sonra tarayıcıdaki tap ekranı — iki basış. **Öneri: (a).** **Doğrula:** tahminin plaketsiz hesaplanması M15'in tahmin kapısıyla birebir aynı sonucu veriyor mu (M16-07). | M16-17 | A |  **cevaplandı (2026-11-14, kullanıcı): (a)** — tarayıcı tap ekranının aynısı, düğme Core NFC okumayı başlatır; tek ekran, tek düğme |
| Q42 | **"No app" cümleleri ve konumlanma (M16 Faz F).** Landing sloganı *"No app. No device. No fingerprints. Just tap."* (`web/templates/pages/landing.templ:136`; `internal/handler/marketing_test.go:1553` sabitler), *"No app to install"* iddiaları (`web/templates/pages/productview.go:291`, `forproductionview.go:330`, olgu `FactTapPageNeedsNoApp`), davet e-postası (`web/templates/email/letter.go:68`) ve handoff §1/§3'ün *"app-less akış"* farkı. Uygulama isteğe bağlı olduğu için cümleler **doğru kalır**. **Öneri:** hepsi kalır; uygulama yalnız mağaza sayfasında ve bir SSS satırında *"optional — for phones that can't tap, or if you prefer an app"* diye anılır; handoff'a bir cümle (M16-01). | M16-01 (handoff), M16-27 | A | açık — bloklar M16-27 (M16-01 handoff'un sloganına ve *"app-less akış"* cümlelerine bu yüzden dokunmadı, 2026-11-14) |
| Q43 | **Holding dokunuşu canlı QR'a açık mı (M16 Faz D × ADR 0027)?** Statik QR'ın holding kuralı (`sys:cross-tenant-qr-site-ip`, K-1g) bir KM çalışanının KF plaketinin QR'ını okumasına izin verir: site IP'si eşleşirse `ok`, eşleşmezse `flag`. Canlı QR'da aynı durum (KM çalışanı KF'nin canlı QR ekranında) ya (a) **açık** — statik QR'ın kuralı aynen uygulanır; holding definer'ının kapsamı değişir, bu CLAUDE.md §4.5 gereği **kullanıcı onayı + ADR 0027 §2 değişikliği** ister ve o değişiklik M16-21'in teslimidir; ya da (b) **kapalı** — holding `qr_live` reddedilir, kayıt yazılır (§4.6), akışa olay girmez. (b)'de ayrıca seçilecek: `holding_feed` (`00067:357-363`) site sütunları dolu **her** reddi kanala bakmadan `site_punches`'a `refused` olarak yazar; yani ret satırı site sütunlarını taşırsa site tenant'ı reddedilen `qr_live` denemesini görür ve `site_punches.channel` CHECK'i (`00046:137`) genişlemelidir; taşımazsa site hiçbir şey görmez. **Önerinin bu yarısı: site sütunları dolu yazılır** — site, statik plaketteki holding retleri gibi reddi görür (K-1h: sonucu görür, sebebi değil) ve M16-21'in kapalı dal hücresi (`site_punches` `outcome='refused'`, CHECK hatasız) tam bunu ölçer. **Öneri: (b) kapalı** — canlı QR'ın amacı NFC'siz telefonun **kendi işletmesinde** kanıt vermesidir; holding açılımı ayrı bir ihtiyaçla istenirse sonra açılır, ve kapalı başlamak definer'ı genişletmez. Bu soru M16-01 denetiminde (güvenlik merceği, 2026-11-14) eklendi. | M16-19, M16-21 | A | **cevaplandı (2026-11-14, kullanıcı): (b) kapalı, site sütunları dolu** — holding `qr_live` reddedilir, kaydı yazılır (§4.6); site tenant'ı (ör. KF) `refused` satırını bugünkü plaket holding retleri gibi görür (K-1h: sonuç, sebep değil); ADR 0027 değişmez; `site_punches.channel` CHECK'i `qr_live` için M16-19'da genişler. ADR 0045 §2.5 |
| Q44 | **E-postayla giriş linkinin ömrü (M16 Faz G, [ADR 0049](../adr/0049-calisanin-e-postayla-girisi.md) §2.3).** Gönderilen şey **taze bir davettir** (denetim turunda daraltıldı: kısa kod ve uygulamaya bağlı ayrı link Faz G dışı — *Sonra*). Kod 256 bittir (`internal/invite/code.go:55`, `codeBytes = 32`), yalnız HMAC'i saklanır, tek kullanımlıktır; tamamlanma `Lookup`'tan geçer ve süresi dolmuş kodu reddeder (`internal/invite/manager.go:493-494`). Kişi linki çoğu zaman evde ister, plakete işte dokunur. Seçenekler (her biri `IssueParams.TTL` ile, `minTTL` 1 sa … `maxTTL` 30 gün arasında — `manager.go:133-135`; kod değişikliği yok): **(a) 24 saat** — e-posta *"works for 24 hours"* der; ertesi günün vardiyasını kapsar; **(b) 12 saat** — aynı metin *"12 hours"*; akşam istenen link ertesi öğleden sonraki vardiyaya yetmeyebilir; **(c) 1 saat** — e-posta ve uygulama ekranı *"Request this at your workplace, then tap the plaque within an hour"* der. **Ele geçirme analizi:** süre yalnız **posta kutusunu ele geçirmiş** birinin penceresini uzatır; o kişi yine işverenin plaketine fiziksel dokunmak zorundadır (ADR 0049 §3) ve müdürün e-postayla gönderdiği davet bugün **7 gün** yaşar (`defaultTTL`, `manager.go:133`) — 24 saat bugünkünden dardır; bekleme süresi (7 günde bir) ve owner bildirimi süreden bağımsızdır. **Öneri: (a) 24 saat.** M16-40 *"bir gece sonra tamamla"* vakasını ölçer. | M16-34, M16-35 | A | **cevaplandı (2026-11-19, kullanıcı): (a)** — giriş linki 24 saat (`IssueParams.TTL`); M16-35, M16-40 |
| Q45 | **Tarayıcı da e-postayla girişi alır mı (M16 Faz G, ADR 0049 §2.5)?** (a) **evet, Faz G'de** — M16-36'nın tarayıcı maddesi: `POST /activate/email` (ana host, form alanı `email`), M16-35'in çekirdeğini çağırır, sihirbazın Origin denetimi (çağrı yeri `internal/handler/activate.go:626`, tanım `:1874`) + sel tavanı + giriş kaynak kovası, tek sabit sayfa, 250 ms taban; giriş noktası *"not set up"* sayfası (§9). **Başlama kapısı (denetim M6):** canlı *"Finish setup"* vakasının teşhis logu (`455fc561`, 2026-11-17 vakası) en az iki haftalık veriyle okunur (kullanıcı ya da ana oturum, salt okuma); vakaların nedeni onay ile dokunuşun **farklı tarayıcılarda** olmasıysa (a) yapılmaz ve (b)'ye düşer — e-postadaki link de posta uygulamasının iç tarayıcısında açılır ve aynı uyuşmazlığı üretirdi. (b) **yalnız uygulama**; tarayıcı girişi Faz G dışı ayrı kart. **İki seçenekte de** e-postayla basılmış davet **tarayıcıda tamamlanabilir** (Q45 yalnız **isteği** sınırlar): link aynı telefonda tarayıcıyı açar, ADR 0026'nın sihirbazı tamamlar ve owner uyarısı ile panel sinyali iki yolda da çalışır (`consume`, ADR 0049 §2.6). **Öneri: (b)** — uygulamanın mağaza ihtiyacı (2.1(a)) yalnız uygulama yarısını ister; tarayıcı yarısı canlı bir aktivasyon hatasıyla etkileşir ve önce o hata ölçülmeli. | M16-34, M16-36 | A | **cevaplandı (2026-11-19, kullanıcı): (b)** — istek yalnız uygulamada; tarayıcı isteği Faz G dışı ayrı kart; tamamlanma tarayıcıda da olur |
| Q46 | **Uygulama içi hesap silme talebi işverene nasıl iletilir (M16 Faz G, M16-37)?** Talep anında kişinin oturumları ve cihazları kapanır (deaktive kişide kapanmaz); `transactions` değişmez (§4.3); veri sorumlusu işverendir; anonimleştirme Q13'tedir. (a) **panel:** `audit_log` satırı (`employee.deletion_requested`) + çalışan kartında *"Asked to delete their account on <date>"* + M6-11 anomali ekranında son 90 günün listesi — e-posta yok. (b) **panel + owner e-postası:** (a)'nın hepsi ve M16-35'in owner uyarı yolundan bir e-posta — giriş çıkış kutusundan **değil**, istek handler'ında commit'ten sonra **`Breaker.SendExempt`** ile (kesicide sayılır, asla reddedilmez; owner başına günde 20, bellekte `httpx.Limiter.TryCharge`); konu ve gövde M16-37'de yazılı. (Ayrı talep tablosu + panelde *"silme talepleri"* kuyruğu Faz G dışıdır — Q13'ün akışıyla ayrı kart; *Sonra*.) **Öneri: (b)** — GDPR Art. 12(3)'ün bir aylık süresi işverenin talebi **gerçekten** öğrenmesini ister; gönderim yolu M16-35'te zaten kurulur. | M16-37, M16-41 | A | **cevaplandı (2026-11-19, kullanıcı): (b)** — panel (audit satırı, çalışan kartı, anomali listesi) + owner e-postası (`SendExempt`, arka plan işi); M16-37 |
| Q47 | **App Review: inceleyici aktivasyonu nasıl tamamlar (M16 Faz G, M16-39)?** Statik QR aktivasyonu **tamamlamaz** (CLAUDE.md §5; uygulama `complete`'i *"yalnız NFC"*, M16-07); NFC'siz yollar M16-23'tür. İnceleyiciye notta demo işletmenin **manager** rolünde panel girişi verilir (owner değil). **Düzeltme (ikinci denetim):** davet politika motorundan geçmez; personel ekleme ve davet gönderme rol sınamaz (`internal/handler/dashboard.go:433-434`, `employeeactions.go:220-283`, `:396-450`) — manager da keyfî adreslere DKIM imzalı davet gönderebilir (50/sa), deaktive edebilir (geri alınamaz), `flag` onaylayabilir, manuel kayıt ve rapor alabilir; bu, M16-39'un adlandırılmış bedelidir (her incelemeden sonra kadro denetimi + parola değişimi). M16-23'ün onayı ve M16-20'nin eşlemesi manager'a açık mı — iki kart söylemez; M16-39 ölçer ve sonucuna göre yol seçer (ikisi de kapalıysa owner girişi kullanıcıya sorulur). (a) **müdür onayı, inceleyicinin kendisiyle:** uygulamada *"My phone can't tap"* → panelde eşleşme koduyla onay (M16-23). Öz-onay kuralı bir **karşılaştırmadır** — onaylayanın kimliği (`admin_users.identity_id`, ADR 0031) çalışanın kayıtlı adresinin kimliğiyle aynıysa ret; demo düzeninde adresler farklıdır. M16-23 kuralı başka biçimde yazdıysa ve demo düzenini engelliyorsa (c)'ye düşülür. (c) **canlı QR:** inceleyici panelde kendi tarayıcısında bir canlı QR ekranı eşler (M16-20) ve uygulamayla okur. (Nöbetle onay ve Apple'dan onaylı demo modu çıkarıldı — ilki inceleme saati belirsiz olduğu için güvenilmez, ikincisi kullanıcı kararı 3 ile reddedildi.) **Öneri: (a), (c) notta yedek yol.** Panel parolası her incelemeden sonra değiştirilir; M16-23 lokasyonda aktif canlı QR ekranı varken müdür onayını sunmadığından (c)'den kalan ekran her incelemeden sonra eşlemeden çıkarılır. | M16-39 | A | **cevaplandı (2026-11-19, kullanıcı): (a)** — manager girişiyle müdür onayı (M16-23), (c) canlı QR notta yedek; M16-39 |
| Q48 | **Saatlerim'in varsayılanı — var olan ve yeni işletmeler (M16 Faz G, M16-30).** Pencere bütün haftalardır (1 · 2 · 4 · 13). Üç seçeneğin DDL'i M16-30'da birebir yazılıdır: (a) **herkes kapalı** (opt-in) — `ADD COLUMN staff_hours_weeks smallint` varsayılansız, her satır NULL; (b) **yeni işletmeler açık (2 hafta), var olanlar kapalı** — varsayılansız `ADD COLUMN`, ardından ayrı ifadeyle `SET DEFAULT 2`; (c) **herkes açık (2 hafta)** — `ADD COLUMN … DEFAULT 2` (PG11+'da var olan satırlar 2 okur); canlı işletmelerin çalışanları owner'ın haberi olmadan saatlerini (ve kararı bekleyen `flag`'leri) görmeye başlar. **GDPR Art. 15 notu:** çalışanın kendi kayıtlarına erişim hakkı bu ayardan bağımsızdır — ayar bir kolaylık yüzeyidir, yasal kanal değil (panel metni bunu söyler). **App Review notu:** her seçenekte *"Taptime Demo"*da açıktır (4.2; M16-39). **Öneri: (a)** — canlı müşterilerde çalışanın gördüğü yüzey owner'ın kararı olmadan genişlemez (2026-11-02 kararı çalışan ekranlarını bilerek sadeleştirmişti); bedeli: owner açmadıkça 4.2 kazanımı o işletmede görünmez. | M16-30 | A | **cevaplandı (2026-11-19, kullanıcı): (a)** — herkes kapalı, `staff_hours_weeks` varsayılansız (NULL); demo işletmede owner açar; M16-30 |
| Q49 | **İşletme e-postayla girişi kapatabilir mi (M16 Faz G, ADR 0049 §2.7; denetim H4 (3))?** Env `TAPPA_EMAIL_SIGNIN_TENANTS` (ana oturum kararı, denetim H3) **hangi işletmelerin** listede olduğunu söyler; bu soru işletmenin **kendi** seçimidir. (a) **owner ayarı, varsayılan kapalı:** 00118'de `tenants.email_signin boolean NOT NULL DEFAULT false` + `GRANT UPDATE (email_signin)`; Account ekranında owner aç/kapa (M16-30'un kontrol deseni, `audit_log` `tenant.email_signin_updated` aynı transaction'da), panel metni (anlamı) *"Let staff with an email on file set up a new phone themselves. You'll get an email each time."*; uç yalnız env listesinde **ve** ayarı açık işletmede basar; test: kapalı işletmenin adresi → 202, 0 davet. (b) **owner ayarı yok:** yalnız env listesi; bir işletme listeye kullanıcının kararıyla, config PR'ıyla girer/çıkar. **Öneri: (a)** — kapıyı veri sorumlusu tutar ve ele geçirme riski (ADR 0049 §3) onun personeline aittir; env listesi rollout kapısı olarak kalır. | M16-34, M16-35 | A | **cevaplandı (2026-11-19, kullanıcı): (a)** — owner ayarı `tenants.email_signin`, varsayılan kapalı; env listesi rollout kapısı olarak kalır; M16-35 |
| Q50 | **Uygulamadan eksik yarı talebi: giriş yeri, K4, tarayıcı eşi, geriye bakış, müdür kararının görünürlüğü (M16 Faz G ekleri, M16-43/M16-44; ADR 0050).** Bugün talep **yalnız** tarayıcının sonuç ekranındaki karttır (`internal/handler/claim.go:117-151`, `POST /api/claim` `:298-395`); kart oturuma bağlı imzalı bağlamla çapayı ve türü taşır ve K4 (kullanıcı kararı: aynı eksik yarı en çok **iki kez** sorulur — ADR 0032 `:11`, `:631-646`) **yalnız** o bağlamla uygulanır (`:791`). Uygulama aynı `claim.Service.Submit`'i çağırır (pencere, ön dolgu, `MaxBackdate`, kilit, tek talep aynen). 30 günde üretimde 12 talep (denetim; M16-42 yeniden ölçer). **Bu soru M16-33'ün §9 adımından önce sorulur** (cevabı oranın mockup'ına girer). **(1) Giriş:** (a) ana ekranda *"Missing times"* — yalnız `/me` `missingTimes > 0` iken, Saatlerim ayarından **bağımsız** (Saatlerim açıksa `claimable` açık kaydın satırından da); (b) yalnız Saatlerim'in açık kayıt satırından — Saatlerim kapalı işletmede uygulamadan talep yok; (c) her zaman görünen ayrı ekran (boşken *"Nothing to send"*). **(2) K4:** (a) bu girişe **uygulanmaz** — K4 sonuç ekranının *sorma* sınırıdır; kişinin kendi açtığı liste sorma değildir. **Ama K4'ün dolaylı koruması açıkça kurulur** (denetim Y1): K4'te çıkış talebinin ilk gösterimi çapadan **sonraki** kayıttır (`internal/domain/claim/chain.go:385-392`), yani bugünün hâlâ açık girişi hiç sorulmaz; uygulamada bu koruma yoktu — `Chain.Missing` ardı gelmeyen girişe `KindOut` (`:146-155`), `WindowOf` boş olmayan pencere (`:240-256`) verir ve 09:00 girişine 12:00'de onaylanan talep kişi işteyken bir manuel `out` yazardı, 18:00 dokunuşu yeni bir `in` olurdu (M15'in kapattığı zincir tersinmesi). Kural: bir çıkış çapası yalnız ardında yönlü kayıt varsa ya da `tap.PredictDirection` onu artık kapatmıyorsa (önceki iş günü ya da 18 sa bayat) talep kabul eder — `Open` listelemez, `Submit` kilit altında reddeder (`still_open`); tarayıcı yolu etkilenmez (M16-43, ADR 0050 (i)). (b) uygulanır — liste yalnız iki gösterimi henüz bitmemiş çapaları içerir (`Chain.Shown`, `:379`); ertesi günün ikinci dokunuşundan sonra uygulamadan da talep yok. **(3) Tarayıcı eşi:** (a) yalnız uygulama (Q45 (b) emsali; tarayıcı Saatlerim'i M16-32 salt okuma kalır, eşi *Sonra*); (b) tarayıcıya da form — **ayrı kart**, numara açılınca, M16-43'ten ve M16-32'nin sevkinden sonra (*Sonra* listesinde tanımlı). **(4) Geriye bakış:** (a) 7 gün; (b) 14 gün; (c) 90 gün (`manual.MaxBackdate`, `internal/domain/manual/manual.go:218`). **(5) Saatlerim kapalıyken gönderilen talebin durumu:** bugün hiçbir çalışan ekranı müdürün kararını ya da `approved_at`'i göstermez. (a) yalnız *"Sent"* (karar görünmez); (b) karar (*Approved* / *Not approved*) görünür, onaylanan **saat** yalnız Saatlerim açıkken; (c) karar ve saat her zaman. **Öneri: (1) (a), (2) (a) + koruma, (3) (a), (4) (a), (5) (b)** — talep kartı tarayıcıda Saatlerim ayarından bağımsızdır (sonuç ekranında herkes görür), uygulama aynı kuralı izler; K4'ün amacı dayatmamaktır ve kötüye kullanımın sınırı pencere + müdür onayı + bant dışı onay adımıdır (ADR 0032 §C.4), hâlâ açık giriş ise koruma kuralıyla dışarıda; 7 gün haftalık okumaya yeter; (5) talebin cevabı kişinin kendi isteğinin cevabıdır, onaylanan saat bir kayıttır ve owner'ın Saatlerim kararına (Q48) tabidir. Bedel (2) (a): tarayıcı kullanıcısıyla uygulama kullanıcısı arasında bir giriş farkı. | M16-42, M16-33, M16-43, M16-44 | A | **cevaplandı (2026-11-19, kullanıcı): öneri** — (1)(a) ana ekranda, Saatlerim'den bağımsız · (2)(a) K4 uygulanmaz ama hâlâ açık girişe talep yok (`still_open`) · (3)(a) yalnız uygulama · (4)(a) 7 gün · (5)(b) karar görünür, onaylanan saat yalnız Saatlerim açıkken |
| Q51 | **"Hâlâ içeridesin" hatırlatması: an, vardiyasız giriş, işletme ayarı, izin anı (M16 Faz G ekleri, M16-45/M16-46).** Telefonun **yerel** bildirimi; sunucu push'u yok, konum yok (§4.2); an sunucudan (`/me` `presence.remindAt`). **Denetimde ölçüldü** (denetçi B, 2026-11-19, üretimde salt okuma, yalnız sayım; bu belgeyi yazan doğrulamadı; M16-42 (1) yeniden ölçer): 13 lokasyonun ve 6 departmanın **hiçbirinde** vardiya yok; son 30 günün 75 girişinin 59'u `shift_source='none'`, 16'sı NULL, vardiyalı **0**; 30 günde 12 talep; demo işletmede de vardiya yok. Yani vardiyaya bağlı bir hatırlatma bugün **hiç** düşmez. **(1) Vardiya varken an:** (a) vardiya bitişi + 30 dk; (b) bitiş + 2 sa (`tenant.CutoffBandAfter`, `internal/domain/tenant/daycutoff.go:46`); (c) bitiş + 15 dk. Vardiya yalnız owner onu *"gerçek vardiya"* diye işaretlediyse kullanılır (Q52 (2) (c)) — mekân vardiyası bir açılış penceresi olabilir. **(2) Vardiyasız giriş** (bugün girişlerin tamamı): (a) hatırlatma **kurulmaz** — özellik bugün hiç çalışmaz; (b) girişten **sabit 10 saat** sonra (`inSince + 10 sa`; 8 saatlik bir vardiya + mola + pay — denetimin kapalı çift süreleri: < 6 sa 19 · 6–8 sa 7 · 8–10 sa 18 · 10–12 sa 0 · 12–18 sa 1, yani 10 saat süre olarak KF gerçeğiyle çelişmez), metin vardiya söylemez: *"Still at work?"* / *"You clocked in at 09:00. If you've finished, remember to clock out."*; (c) owner'ın seçtiği N; **(d) iş günü kırpması** — (a)/(b)'nin anı, açık girişin kapanabileceği son anın (`staleAt` = `tap.OpenUntil` = `min(iş gününün sonu, inSince + 18 sa)`, `PredictDirection`'ın `LeftOpen` verdiği an) **30 dk öncesine** kırpılır; kırpılmış an girişten 1 saatten kısa sonraysa hatırlatma yok. **İş günü sınırı denetimde ölçüldü** (N1, tenant kesimiyle; M16-42 yeniden ölçer): `inSince + 10 sa` iş günü sonunu 05:00 kesimli işletmelerde 31 girişin 13'ünde, 23:00 kesimli işletmede 44 girişin 7'sinde **aşar** — (d)'siz bu girişlerde *"clock out"* hatırlatması bir dokunuşun artık **giriş** yazacağı anda düşer. (d)'nin seçeneği: kırpmak (öneri) ya da sınırı aşan hatırlatmayı **hiç kurmamak** (`remindAt ≥ staleAt` → null) — ikincisi akşam girişlerinin üçte birinden fazlasında özelliği sessizce kapatır. **Kırpmanın bedeli:** kırpılan an kişi hâlâ çalışırken düşebilir — denetimde ölçüldü (M16-42 yeniden ölçer): kırpılan 20 hatırlatmanın 1'i gerçek çıkıştan **önce** düşerdi (kırpmasız 10 saat kuralında bu sayı 4 + 1). Kesimi vardiyanın ortasına düşen bir işletmede bu **her akşam** olur; orada sorun kesim ayarıdır (ADR 0032 §A.7'nin bandı) ve hatırlatma bunu düzeltemez — metin koşullu olduğu için yanlış bir şey iddia etmez. **Bağlantı (adlandırıldı):** hatırlatmayı vardiyaya bağlamak için owner'ın vardiya **girmesi** gerekir; vardiya girmek ayrıca geç kalma raporunu, talep ön dolgusunu (K3) ve müdür onayının bandını (ADR 0032 §C.4) açar — owner bunu yalnız hatırlatma için yapmamalı. **(3) İşletme kapatabilir mi:** (a) hayır — bildirim telefonla sahibi arasındadır, sunucu yeni veri üretmez (`/me` kişiye zaten kendi durumunu söyler); kişi kendisi açar/kapatır; **sunucudan kapatma yolu** yalnız `remindAt`'i null döndüren bir sürümdür (kurulu bildirim bir sonraki senkronda silinir, senkronlanmayan telefonda bir kez daha düşer); (b) evet — owner ayarı `tenants.staff_reminders` (migration **00121**, açık doğar), panel metni (anlamı) *"Let the Taptime app remind staff who may have forgotten to clock out. Reminders stay on the phone; Taptime sends nothing."* (§9: panel kontrolü), `/me` `remindersAllowed`; kapalıyken `remindAt` null, uygulama bekleyeni siler ve Ayarlar satırı *"Your workplace has turned reminders off."* der. **(4) İzin anı:** (a) Ayarlar'da *"Remind me to clock out"* aç/kapa, **varsayılan kapalı**, izin açılırken istenir; (b) aktivasyondan sonra ana ekranda bir kerelik soru; tap, sonuç ve aktivasyon ekranları ikisinde de dışarıda (CLAUDE.md §9). **Öneri: (1) (a), (2) (b) 10 saat + (d) iş günü kırpması (30 dk önce; 1 saatten erken ise yok), (3) (a), (4) (a)** — (2) önceki öneri (a) idi; ölçüm onu boş bir özellik yapıyor ve vardiya girmeyi zorlamak geç kalma ile talep bandını yan etki olarak açardı; sabit 10 saat bir vardiya **uydurmaz** (metin vardiya söylemez, girişin saatini söyler) ve gecikmiş bir bildirim bile doğru kalır. (d): iş gününün sonu bir dokunuşun girişi kapatabileceği son andır; hatırlatmanın değeri tam o andan öncedir (sonrasında unutulan çıkış yalnız talep ya da müdürle düzelir) — kırpma özelliği ölçülen akşam girişlerinde **açık tutar**, kurmamak onları kaybeder. (1) kişi henüz mekândayken plakete dönebilir; (3) işletmenin verisi ya da kararı değişmez, metin koşulludur ve çalışmayı bitirmeye çağırmaz; (4) §9 yüzeylerine dokunmaz — bedeli düşük keşfedilebilirlik. Tarayıcıdan çıkıştan sonra bildirim yine düşer (push yok) ve Android'de bildirim **bir saate kadar** gecikebilir — M16-46'da adlandırıldı, M16-40 eşikle ölçer. | M16-42, M16-45, M16-46 | A | **cevaplandı (2026-11-19, kullanıcı): öneri** — (1)(a) vardiya bitişi + 30 dk, yalnız owner vardiyayı işaretlediyse · (2)(b) vardiyasız girişte `inSince + 10 sa` + (2)(d) iş günü bitmeden 30 dk önceye kırpılır, girişten 1 sa'ten erkense kurulmaz · (3)(a) işletme ayarı yok · (4)(a) Ayarlar'da açılır, varsayılan kapalı |
| Q52 | **Vardiyam: ne gösterilir ve kim açar (M16 Faz G ekleri, M16-45/M16-48).** **Okundu:** vardiya `locations` ve `departments`'ta günlük duvar saatidir (`db/migrations/00002_create_locations_departments.sql:32-34`, `:79-81`), haftanın günü yoktur ve **roster tablosu yoktur** (`git grep -n -i -E 'create table [a-z_]*(roster\|schedule\|rota\|shift)' -- db/migrations` → 0); ürün kişinin izin günlerini bilmez. Örnek veride KF mekân vardiyası 10:00–22:00 (`test/fixtures/seed.sql:174`) — bir açılış penceresi. **Denetimde ölçüldü** (denetçi B, 2026-11-19, üretimde salt okuma, yalnız sayım; bu belgeyi yazan doğrulamadı; M16-42 (1) yeniden ölçer): 13 lokasyonun ve 6 departmanın **hiçbirinde** vardiya yok; son 30 günün 75 girişinin 59'u `shift_source='none'`, 16'sı NULL, vardiyalı **0**; 30 günde 12 talep; demo işletmede de vardiya yok. **(1) Ne:** (a) *"olağan vardiya"* — departman vardiyası, yoksa **profil** lokasyonununki (dokunuş yok; §5'in *"dokunulan lokasyon"* kuralı geç kalmanındır), tarih yok; içerideyken bugünün **dondurulmuş** bitişi; (b) *"sıradaki vardiya"* — tel alanı `"shift.next": {"date":"YYYY-MM-DD","start":"HH:MM","end":"HH:MM"}` = olağan vardiyanın `now`'dan sonraki ilk başlangıcı; izin gününde **yanlıştır** (roster yok), metin *"Next shift (if you're working): …"* diye çekince taşımak zorunda kalır; (c) özellik bir roster gelene kadar ertelenir (yeni tablo, panel, ADR) — o durumda M16-48 kurulmaz, M16-45'in `shift` alanı ve 00120 yoktur, M16-39'un notunda vardiyam adımı ve M16-40'ın turunda vardiyam adımı düşer (hatırlatma yine Q51 (2)'yle çalışır). **(2) Kim açar:** (a) ayar yok, her zaman; (b) Saatlerim ayarıyla aynı (`staff_hours_weeks` dolu iken); (c) **ayrı owner ayarı** `tenants.staff_shift_visible`, varsayılan kapalı (migration **00120**) — anlamı *"bu vardiyalar personelin gerçek vardiyasıdır"*: vardiyam satırını **ve** hatırlatmanın vardiyaya bağlanmasını, bildirimin ve kilit ekranının vardiya saatini açar. **Öneri: (1) (a), (2) (c)** — mekân vardiyası çoğu zaman bir açılış penceresidir ve kişiye *"your shift"* diye gösterilir ya da hatırlatmanın anı yapılırsa yanlıştır; değerlerin gerçek vardiya olup olmadığını yalnız owner bilir; (2) (b) iki ayrı soruyu (kayıt görünürlüğü, vardiya doğruluğu) tek düğmeye bağlardı. Bedel: bugün üretimde vardiya yok — owner hem vardiya girip hem işaretlemedikçe özellik görünmez (demo işletmeye gerçek bir vardiya girilir — M16-40). | M16-42, M16-45, M16-48 | A | **cevaplandı (2026-11-19, kullanıcı): öneri** — (1)(a) "Usual shift" · (2)(c) ayrı owner anahtarı (`staff_shift_visible`, 00120) |
| Q53 | **Kilit ekranında "içeride" sayacı: açma, içerik, tarayıcıdan çıkıştan sonra, Android'de kapatma (M16 Faz G ekleri, M16-47).** iOS ActivityKit Live Activity (yerel başlatma, push yok; `Activity.request(attributes:content:pushType:)` ve `ActivityContent` **iOS 16.2+** — denetçinin Apple belgesi okuması; uygulamanın dağıtım hedefi 15.0, `mobile/ios/Taptime.xcodeproj/project.pbxproj:354`; yeni Widget Extension hedefi); Android süren bildirim + kronometre, **foreground service yok**. Sayaç yalnız sunucunun `inSince`'inden türer. **Sabit (seçenek değil):** iOS 15–16.1'deki telefonlar (iPhone 7 dahil) sayaç görmez — iOS'ta süren bildirim yoktur ve anlık bir yerel bildirim sayaç değildir (önceki (3) (b) bu yüzden çıkarıldı). Apple sınırı: bir Live Activity en çok 8 saat etkin, sonra kilit ekranında en çok 4 saat (toplam 12); `staleDate` kaldırmaz, `isStale` yapar. **(1) Açma:** (a) Ayarlar'da aç/kapa, varsayılan kapalı; (b) varsayılan açık (iOS'ta yine sistemin izni). **(2) Kilit ekranı içeriği:** (a) *"Clocked in"* + sayaç (+ yalnız owner vardiyayı işaretlediyse *"Shift ends 17:00"*); işletme, mekân ve ad **yok**; (b) işletme adı da. **(3) Tarayıcıdan çıkıştan sonra** (sunucu haber veremez): (a) sayaç `showUntil` = `min(hatırlatma anı + 2 sa, staleAt)`'e kadar — `staleAt` = `tap.OpenUntil` = `min(iş gününün sonu, inSince + 18 sa)` (N1), yani vardiyasız girişte en çok `inSince + 12 sa` ve **asla iş gününün sonundan sonra değil** (denetimde ölçüldü, tenant kesimiyle: sınırsız 12 saat 23 girişte, 18 saat 75 girişin 69'unda iş günü sonunu aşıyordu — sonrasında kişi motor için içeride değildir; M16-42 yeniden ölçer), iOS'ta sonra bayat görünüm *"Open Taptime to check"* (sayaçsız) sistem sınırına kadar, Android'de `setTimeoutAfter(showUntil)` ile kalkar; (b) `staleAt`'e kadar (iş günü sonu ya da 18 sa). Bedel her ikisinde: arada kilit ekranı yanlışlıkla *"Clocked in"* der; Android 8–13'te süren bildirim kaydırılamaz, 14+'ta yalnız kilit açıkken kaydırılır ve *"Clear all"* kapatmaz (denetimin okuması, doğrula). **(4) Android 14+'ta kaydırılarak kapatılan sayaç:** (a) aynı giriş boyunca geri gelmez; (b) her senkronda geri gelir. **Öneri: (1) (a), (2) (a), (3) (a), (4) (a)** — kilit ekranını telefonun yanındaki herkes görür; kişinin kapattığı bir şeyi geri getirmek onun kararını çiğner; (3) (a) yanlış *"Clocked in"* süresini en çok 12 saate ve iş günü sonuna indirir, bayat hâli dürüstçe söyler. | M16-42, M16-47 | A | **cevaplandı (2026-11-19, kullanıcı): öneri** — (1)(a) Ayarlar'da açılır, varsayılan kapalı · (2)(a) kilit ekranında işletme/mekân/ad yok · (3)(a) `showUntil` + bayat görünüm, asla iş günü sonundan sonra · (4)(a) kaydırılan sayaç aynı giriş boyunca geri gelmez |
| Q54 | **Dil: hangi diller, kim çevirir, nasıl seçilir, tarayıcı da mı, ne zaman (M16 Faz G ekleri, M16-49).** **Ölçüldü:** iOS metinleri düz Swift dizgeleri (`mobile/ios/Taptime/TapCopy.swift`, `ActivationCopy.swift`), Android `res/values/strings.xml`, parite `IosCopyTest` literal'lerden; sunucu uygulamaya metin değil veri gönderir (`internal/handler/apptap.go:278-287`) — uygulama sunucuya dokunmadan çevrilebilir; tarayıcıda i18n yok (`web/templates/layout/base.templ:131` `lang="en"`; tek emsal API rehberinin dil başına yolu, ADR 0030). **İki CLAUDE.md cümlesi değişmek zorunda** (kullanıcı onayı): §7 kullanıcıya görünen metni Türkçe/İngilizce'yle sınırlar (`CLAUDE.md:528-529`); §9 *"Uygulama ekranları"* tap ve sonuç ekranının tarayıcıyla **"aynı metin"** olmasını ister (`CLAUDE.md:571`) — yalnız uygulamayı çevirmek bunu bozar. Sözcükler bu soruyla onaylanır, M16-49'da uygulanır (öneri metinler M16-49 madde 2'de). **KF/KM kadrosunun dilleri ölçülmedi** (M8-07 envanteri dil sormaz — doğrula). **(1) Hangi diller:** (a) pilotta KF/KM müdürlerinin adlandırdığı en çok 2–3 dil, her biri bir onaycıyla; (b) kullanıcının şimdi adlandırdığı sabit liste; (c) yalnız İngilizce (M16-49 *Sonra*). **(2) Çeviri kaynağı:** (a) makine taslağı + anadili konuşan bir onaycı satır satır (adı repoya yazılmaz); (b) profesyonel çeviri; (c) yalnız makine. **(3) Seçim:** (a) telefonun dili (iOS'un ve Android 13+'ün uygulama başına dil ayarı dahil — platformun ekranı, uygulamada seçici yok); (b) uygulama içi dil seçici — yeni bir §9 yüzeyi (Ayarlar'da bir satır + dil listesi ekranı; mockup ve AskUserQuestion M16-49'un ilk adımında), seçim cihazda bir bayrak; (c) işletme varsayılanı — migration **00122** (`tenants.staff_language`, NULL = telefonun dili), owner kontrolü ve `/me`'ye `"language"`; telefon dili listede değilse işletmeninki. **(4) Tarayıcı tap ekranı:** (a) hayır, yalnız uygulama — tarayıcı *Sonra*; (b) evet — **ayrı kart**, numara açılınca, M16-49'dan sonra (`Accept-Language`, templ metin kataloğu, `<html lang>`, §9 onayı ve golden'lar dil başına — *Sonra* listesinde tanımlı). **(5) Zaman:** (a) Faz G'de, yayından önce — onaycılar M16-48 bitene kadar hazırsa; (b) yayından sonra ayrı kart — M16-40'ı da M16-42'yi de bloklamaz. **Öneri: (1) (a), (2) (a), (3) (a), (4) (a), (5) (a) — onaycı zamanında yoksa (b)'ye düşer** — kullanıcı eki Faz G'de istedi; ama makine çevirisini onaysız tap ekranına koymak §9'un ruhuna aykırıdır ve mağaza yayını bir çevirmeni beklememelidir. Hukuki metin (gizlilik bildirimi) çevrilmez. | M16-42, M16-49 | A | **cevaplandı (2026-11-19, kullanıcı): öneri** — (1)(a) pilot müdürlerinin 2–3 dili (liste M16-49 ön koşulu, ayrıca sorulur) · (2)(a) makine taslağı + anadili onaycısı · (3)(a) telefonun dili · (4)(a) tarayıcı tap ekranı çevrilmez · (5)(a), onaycı zamanında yoksa (b) yayından sonra |
| Q55 | **App Review: inceleyici plaketsiz nasıl bağlanır (M16 Faz H, [ADR 0051](../adr/0051-magaza-uyumu-parolayla-giris.md) §2.7)?** Q47'yi yeniden açar: Faz H kullanıcı kararı 6 inceleyiciye yalnız demo bir **çalışanın** e-postası + parolasını verir; Q47 (a) ise ayrıca bir manager panel girişi varsayıyordu. **Ölçüldü (`828ce9b1`):** statik QR aktivasyonu tamamlamaz — uygulama *"NFC only"* (`internal/handler/appactivate.go:249`, `:324-327`), tarayıcı aynı (`activate.go:978`); NFC'siz yollar canlı QR ve müdür onayıdır (M16-23; `internal/invite/approval.go:317`). (a) **Q47 (a) korunur:** notta ayrıca manager girişi; inceleyici *"My phone can't tap"* der ve panelde kendisi onaylar — kod değişikliği yok; bedel: M16-39'un manager yetkileri (keyfî adreslere DKIM imzalı davet, geri alınamaz deaktivasyon, onay, manuel kayıt), iki cihazlı akış (panel bir bilgisayarda), daha çok adım = 2.1 *"incelenemedi"* riski. (b) **Operatörün işaretlediği inceleme işletmesinde statik QR bağlar:** bayrak **kendi tenant kapsamlı tablosunda**, `store_review_flags` (tenant başına tek açık bayrak; `tappa_app` yalnız okur; `tappa_opdefiner`'a yalnız bu tabloda yetki — `tenants`'a sütun yok, ADR 0021'in `tenants` *"ASLA"* hücresi değişmez, yalnız *"Tutar"* hücresine tablo eklenir; numara commit anında), yalnız `op_set_store_review` ile (`void`, `operator_audit_log` türü `tenant_store_review_set`); bağ yalnız davetin işletmesi = plaketin işletmesi ve işaretliyken kabul edilir, koruma davetin tek ifadeli tüketimi + tüketimde kardeş davetlerin iptalidir (ADR 0051 §2.4.5); sonraki QR dokunuşu yine `flag`. Bedel: *"QR aktive etmez"* kuralına operatör bayrağına bağlı bir istisna (CLAUDE.md §5 cümlesi), bir migration + iki tamamlama yolunda parite testi; işaretli işletmede QR fotoğrafı + bir demo kimliği = yeni bir bağ (yalnız demo verisi). Kazanç: inceleyici tek telefonla, yalnız çalışan kimliği ve QR ekiyle uçtan uca yürür. (c) **Canlı QR (M16-20):** ekran eşlemesi panel girişi ister → (a)'nın bedeli + ekranın açık tutulması. (d) Kullanıcının nöbetle onayı — Q47'de reddedildi (inceleme saati belirsiz). **Öneri: (b)**; (b) reddedilirse (a). | M16-50, M16-56, M16-57, M16-59 | A | **cevaplandı (2026-11-25, kullanıcı): (b) — operatörün işaretlediği inceleme işletmesinde statik QR, bayrak `store_review_flags`'te; M16-56 açılır** — ADR 0051 Kabul notu. **İnceltme (2026-11-25, koordinatör, güvenlik merceği R2.4):** bayrak en çok 14 gün (`expires_at`) ve yalnız ≤ 5 aktif çalışanlı işletmede bağlar — *"yalnız demo verisi"* bedeli yapısal |
| Q56 | **Parolayla giriş hangi işletmelerde açık ve varsayılanı ne (M16 Faz H, ADR 0051 §2.8)?** ADR 0049 §2.7 + Q49 (a) iki kapı koymuştu: env UUID listesi (boş = kapalı) ve owner ayarı (herkes kapalı). Fark: Faz H'de işletme **uygulamadan** da kaydolur; personeli uygulamada giriş yapamazsa akış kırılır, ve her yeni işletme için bir config PR'ı (= deploy) ölçeklenmez. (a) **ADR 0049 §2.7 aynen:** env UUID listesi + owner ayarı herkes için kapalı — en dar; bedel: her yeni işletme bir deploy ve bir ayar ister. (b) **env `TAPPA_STAFF_PASSWORD_TENANTS` (boş / UUID listesi / `*`) + owner ayarı `tenants.staff_password_signin`: var olan işletmeler kapalı, bu özellikten sonra kaydolanlar açık doğar** (`signup.Provision` yazar); açılış iki config PR'ıyla (önce yalnız demo, M16-59'dan sonra `*`) — KF/KM'nin güvenlik sınırı sessizce değişmez, yeni işletme ayar aramaz. (c) herkes açık, owner kapatabilir — KF/KM'nin sınırı onaysız değişir. (d) yalnız env, owner ayarı yok — işletme kapatamaz (Q49 (a)'nın reddettiği). Her dalda: açılış işletme işletme, `*` taban ölçümünden sonra; KF/KM'de ayar kapalıyken uygulama 401/404'ü *"Have an invitation code?"* metniyle karşılar ve mağaza üretimi KF/KM owner kararını bekler (denetim B-O3, B-O4, B-O6). **Öneri: (b).** | M16-50, M16-51, M16-52, M16-57, M16-59 | A | **cevaplandı (2026-11-25, kullanıcı): (b) — env `TAPPA_STAFF_PASSWORD_TENANTS` + owner ayarı; var olan işletmeler kapalı, yeniler açık doğar** — ADR 0051 Kabul notu |
| Q57 | **İşletme hesabını silme talebinin giriş yeri (M16 Faz H, ADR 0051 §2.9).** **Etkisi kullanıcı kararıyla sabit (K-A, 2026-11-25):** talep 30 gün içinde tamamlanır; operatör onaylar ve askıya alır, owner'ların + çalışanların kişisel verisini uygulama (`tappa_app`, tenant bağlamında) anonimleştirir; giriş-çıkış ve fatura kayıtları yasal saklama için kalır; sayfa süreyi ve kalanları söyler; tamamlanınca onay e-postası; talep tek yönlüdür, iptal yalnız operatörün `op_cancel_business_deletion`'ı (denetim B-O8). Açık kalan **giriş yeri:** (a) **tek web sayfası** `/account-deletion` (iki bölüm: çalışan yolu + owner formu — Play'in tek URL alanı, denetim B-O11), uygulamada uygulama içi tarayıcıda `?client=app`; owner kanıtı yeni `adminauth.Manager.ProveOwnership` (oturum açmaz; panel girişinin işi ve bütçeleri); **kanıttan sonra ek doğrulama yok** (Apple: e-posta/destek akışı istenmez). (b) yerel form + imzasız yeni `/app/v1/business/delete` ucu — ikinci bir panel parolası yüzeyi, Play için yine sayfa. (c) yerel form yalnız adres, onay linki e-postayla — Apple'ın *"should not require … send an email"* cümlesine ters düşebilir (M16-50 okur). Apple'ın talep + 30 gün biçimini kabul ettiği **ölçülmedi** — M16-50 okur ve uymuyorsa M16-55/M16-61 başlamaz. **Öneri: (a).** | M16-50, M16-53, M16-55, M16-58, M16-61 | A | **cevaplandı (2026-11-25, kullanıcı): (a) — tek sayfa `/account-deletion` (çalışan bölümü + owner formu), `ProveOwnership`, kanıttan sonra ek doğrulama yok** — ADR 0051 Kabul notu |
| Q58 | **Android'de uygulama içi tarayıcı (M16 Faz H, ADR 0051 §2.6; CLAUDE.md §1 bağımlılık kuralı)?** iOS'ta `SFSafariViewController` sistem çerçevesidir (SafariServices) — bağımlılık değil. Android'de Custom Tabs'in resmî yolu `androidx.browser` kütüphanesidir. (a) **`androidx.browser`** — yeni bağımlılık (Q36 (a)'nın listesinde yok), en az kod, oturum ve renk API'si; (b) **kütüphanesiz Custom Tabs niyeti** — `ACTION_VIEW` + Custom Tabs oturum ekstrası adıyla (protokol niyet ekstralarıdır; hangi tarayıcıların tanıdığı **ölçülmedi**), tanıyan tarayıcı yoksa sistem tarayıcısı; (c) **sistem tarayıcısı** (`ACTION_VIEW`) — kullanıcı kararı 1'in *"uygulama içi"* sözünden sapar, kişi uygulamadan çıkar. **Öneri: (b)** — niyet ekstrası `android.support.customtabs.extra.SESSION`, destek `queryIntentServices("android.support.customtabs.action.CustomTabsService")` + `<queries>`, yedeği (c); (b) cihaz turunda (M16-59) tutmazsa (a) kullanıcıya sorulur. | M16-53 | C→A | **cevaplandı (2026-11-25, kullanıcı): (b) — kütüphanesiz Custom Tabs, destek yoksa sistem tarayıcısı** — ADR 0051 Kabul notu |
| Q59 | **Davetli (`invited`) çalışan parola belirleyebilir mi (M16 Faz H, ADR 0051 §2.3.2)?** ADR 0049'un kullanıcı kararı (2026-11-18) *"yalnız kayıtlı e-postası olan **aktif** çalışanlar"*dı; parolalı girişte yeni çalışanın ilk yolu (piyasa deseni: davet e-postası → parola → uygulamada giriş) davetlidir. **Ölçüldü:** `employees.status = 'active'`'i yalnız davet tüketimi yazar (`db/queries/invites.sql:72-97`) — parolalı giriş de bir davet basıp tükettiği için bu değişmez korunur (ADR 0051 §2.4.4). (a) **yalnız aktif** — davetli kişi müdürün davet koduyla başlar, parolayı aktive olduktan sonra belirler; (b) **aktif + işverenin canlı (kullanılmamış, iptal edilmemiş, süresi dolmamış) davetini taşıyan davetli** — işverenin *"bu kişi gelsin"* kararı canlıyken; davetsiz `invited` satır (müdür daveti iptal etmiş) hiçbir şey almaz; (c) aktif + her davetli — iptal edilmiş bir davetin kişisi kendini aktive edebilirdi. Bedel (b): parolalı giriş, `IssueAndDeliver`'ın değişmeyen kuralıyla işverenin bekleyen davetini emekliye ayırır; davetli kişi 24 saatlik parola davetini tamamlamazsa müdürden yeni davet ister (ADR 0051 §2.4.4, bedel 12). **Öneri: (b).** | M16-50, M16-51, M16-52 | A | **cevaplandı (2026-11-25, kullanıcı): (b) — aktif çalışan + işverenin canlı davetini taşıyan davetli** — ADR 0051 Kabul notu |
| Q60 | **M17 — K1 yorumu: 5 dk süzgecinin out→in istisnası ve gün modalının görüntü eşleştirmesi hangi yönü okur?** (plan [m17-ik.md](m17-ik.md) *Açık sorular* #1; [ADR 0052](../adr/0052-ik-modulu.md) K1, açık konu 13) | M17-27, M17-35 | A | **cevaplandı (2026-12-09, kullanıcı): kaydedilen yön** (`transactions.type`, çalışanın seçimi dahil) — ADR 0052 Kabul notu |
| Q61 | **M17 — K2 yorumları: kademe = kişinin varsayılanı; kesim dakika çözünürlüklü** (#2; ADR 0052 K2) | M17-28 | A | **cevaplandı (2026-12-09, kullanıcı): onaylandı; kademe tarihli** (Q67) — ADR 0052 Kabul notu |
| Q62 | **M17 — K3 alt kararı: arşivden çıkarmada eski bağlar ve API'nin yönettiği satır** (#3; ADR 0052 K3) | M17-07 | A | **cevaplandı (2026-12-09, kullanıcı): oturum, cihaz, davet, aktivasyon isteği ve personel parolası aynı işlemde iptal, durum `invited`; `external_ref` dolu satır panelden arşivden çıkarılamaz; API de arşivden çıkarmaz — K-25'e göre yeniden işe alım yeni satır açar** — ADR 0052 Kabul notu |
| Q63 | **M17 — Roster PDF'i için kütüphane: bağımlılık mı, elle yazılmış asgari bir PDF yazıcısı mı?** (#4; [ADR 0052](../adr/0052-ik-modulu.md) K5, açık konu 2). CLAUDE.md §1 gereği yeni bağımlılık ayrıca sorulur. (a) bir PDF kütüphanesi (yeni bağımlılık; §1 satırı M17-18'de); (b) elle asgari PDF yazıcısı (stdlib). Öneri yok — M17-18 iki yolun maliyetini ölçüp sorar. XLSX stdlib ile yazılır, soru değildir. | M17-18, M17-36 (kişi PDF'i) | A | **cevaplandı (2026-12-20): (b)** — stdlib ile elle asgari PDF yazıcısı; yeni bağımlılık yok |
| Q64 | **M17 — Talep kartının (ADR 0032 Faz C) parity'deki koşulu** (#5; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 3). Kartın çapası bugün yön zincirinden gelir; parity'de "açık" olan, tek sayılı iş gününün son punch'ıdır ve kaydedilen yönü parity rolüyle çelişebilir. (a) Kart yalnız açık punch'ın kaydedilen yönü parity rolüyle uyuşuyorsa (`in` → *"çıkış eksik"*) ya da gün tek punch'lı ve yönü `out`'sa (*"giriş eksik"*) çıkar; öteki durumlarda gün müdürün inceleme paneline kalır. (b) Kart her tek sayılı günde, kaydedilen yönden bağımsız *"çıkış eksik"* sorar (bedel: bir `out` kaydının ardından *"ne zaman çıktın?"* sorusu). (Plan M17-33 seçim 2, 2026-12-22 Faz D açılışı.) **Öneri (a).** Çalışanın sonuç ekranını değiştirdiği için CLAUDE.md §9 gereği sorulur. | M17-33, M17-37 | A | açık — bloklar M17-33, M17-37 |
| Q65 | **M17 — Bağlı merkez yöneticisinin holding eş mekânındaki kendi manuel kaydı** (#6; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 16) | M17-49, M17-50 | A | **cevaplandı (2026-12-09, kullanıcı): (a) giremez** — sahip ya da başka bir merkez yöneticisi girer; ADR 0037 §13 notu — ADR 0052 Kabul notu |
| Q66 | **M17 — Şube müdürünün onayladığı talep ve çalışanın ekranı** (#7; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 17) | M17-50 | A | **cevaplandı (2026-12-09, kullanıcı): (a) şube onaylayamaz** — yalnız reddeder ya da merkeze bırakır; ekran değişmez — ADR 0052 Kabul notu |
| Q67 | **M17 — Kademe değişikliği geçmişi yeniden kovalar mı?** (#8; [ADR 0052](../adr/0052-ik-modulu.md) K2, açık konu 4) | M17-28 | A | **cevaplandı (2026-12-09, kullanıcı): kademe tarihli** — işletme, şube, departman değişikliği "bu günden itibaren"; geçmiş günler ve kilitli haftalar kaymaz — ADR 0052 Kabul notu |
| Q68 | **M17 — Şube kapsamlı yönetici departmanları görür mü?** (#9; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 5). Tappa'da departman hep bir şubenin altındadır. (a) şubesinin altındaki departmanları görür; (b) görmez. **Öneri: (a).** | M17-04 | A | açık — bloklamaz: M17-04 öneriyle ilerler; cevap farklı gelirse kart tarihli blokla değişir |
| Q69 | **M17 — Resmi tatil haftalık yükümlülükten düşülsün mü?** (#10; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 6). Bir işletme ayarı olur; soru varsayılandır. (a) düşülür; (b) düşülmez (referans uygulamada düşülmüyor). Öneri yok. | M17-24, M17-38 | A | **cevaplandı (2026-12-21, kullanıcı): (a) düşülür** — işletme ayarı, varsayılanı düşmek |
| Q70 | **M17 — Hastalık içindeki dinlenme günü ve izinli güne sonradan gelen dokunuş** (#11; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 7). Dokunuş her durumda yazılır (CLAUDE.md §4.6), izin kaydı kalır. **Öneri:** grid'de punch izni geçer ve gün bir inceleme uyarısı taşır. | M17-22 | A | **cevaplandı (2026-12-21, kullanıcı): öneri** — grid'de punch izni geçer, gün inceleme uyarısı taşır; dokunuş ve izin kaydı kalır |
| Q71 | **Roster'a göre geç kalma** (#12; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 8). Kişinin o günkü planı geç kalma için daha doğru bir kaynaktır; CLAUDE.md §5 *"Geç kalma"* ve ADR 0042 değişikliği ister. **M17 dışı.** | — | A | açık — M17 dışı, karar bekliyor (M17'de geç kalma değişmez) |
| Q72 | **Personelin uygulamada vardiyasını ve iznini görmesi, uygulamadan izin istemesi** (#13; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 9; CLAUDE.md §9, ADR 0050). **M17 dışı.** | — | A | açık — M17 dışı, karar bekliyor |
| Q73 | **M17 — Parity yayın anahtarının biçimi** (#14; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 10, §6). (a) global zaman anahtarı; (b) işletme listesi (env, Q56 emsali); (c) işletme ayarı. **Öneri: (b).** Seçenekler ve bedeller [m17-ik.md](m17-ik.md) *Yayın stratejisi*'nde. *Not (2026-12-22):* (b)'de listenin değeri repoya yazılmaz — depo herkese açıktır; değer bir k8s Secret'ından ya da GitHub `production` ortamından gelir, `deploy/k8s/05-config.yaml`'a girmez (plan FD-1, M17-32; [ADR 0053](../adr/0053-calisilan-saat-kilidi-ve-parity-yayini.md) §2.6). | M17-32, M17-37 | A | **cevaplandı — (b), koordinatör kararı 2026-12-22** (kullanıcının verdiği yetkiyle; kullanıcı bilgilendirilir ve kararı yeniden açabilir). İşletme listesi env/Secret'tan gelir (`TAPPA_PARITY_TENANTS`), adım adım açılır; değer repoya yazılmaz. M17-32'nin kapısı kalktı. |
| Q74 | **M17 — `/v1/timesheets` alanlarının parity'deki anlamı** (#15; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 11). `openEntries`, `checkInMissing`, `awaitingMinutes` zincir kavramlarıdır (ADR 0046 §3); v1 alan silmez. **Öneri:** alanlar kalır, anlamları parity'de yeniden tanımlanır ve rehbere iki dilde yazılır. | M17-32 | A | **cevaplandı — alanlar kalır, parity anlamları rehberde iki dilde yazılır; koordinatör kararı 2026-12-22** (kullanıcının verdiği yetkiyle; kullanıcı bilgilendirilir ve kararı yeniden açabilir). M17-32'nin kapısı kalktı. |
| Q75 | **M17 — Çalışan kodunun tekilliği ve otomatik üretimi** (#16; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 12). Bugün `employee_code` yalnız bir etikettir; tekillik `/v1` upsert'lerini etkileyebilir. (a) tekillik şimdi; (b) kısmi (partial) tekillik; (c) ertelenir. Öneri M17-02'nin sayısıyla yazılır. | M17-05 | A | **cevaplandı (2026-12-10, kullanıcı): (c) ertelenir** — M17-05'te kod indeksi de sayaç da yok. Gerekçe (M17-05 ölçümü, M17-02'nin üretim sayısı yok — kullanıcı kararı 2026-12-10): bugün kodu yalnız `/v1` yazar (`CreateEmployeeFromAPI`, `UpdateEmployeeNamesFromAPI`); (a) yeniden işe alımı kırar (yeni satır, eski satır kodu tutar — ADR 0010/K-25); (b) v1 sözleşmesinin kapalı hata kodu listesini ve davranışını değiştirir, üretim migration'ı tekrar varsa düşer ve bu ölçülemiyor. **Yeniden açılır:** panel kodu yazmaya başladığında (M17-06) ya da Faz F'de (Q79 — kodun sahibi kim), M17-02'nin sayısıyla. M17-04'ün #23 tek tip cevabının kod yarısı o zamana dek boştur |
| Q76 | **M17 — Şube yöneticisinin iptali için dört göz** (#17; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 14, Ç3). Parity'de iptal saati artırabilir. (a) belgenin dediği: şube anında iptal eder (varsayılan); (b) şubenin iptali bekleyen bir öneri olur, merkez onaylar. Öneri: (a), soru açık. **Bağlam (2026-12-22, Faz D açılışının üçüncü göz turu):** iki seçenekten bağımsız olarak bekleyen bir `flag` satırının iptali, `ActPunchVoid`'e ek olarak o satırın sınıfının karar eylemini ister (`ActTapFlagDecide` / `ActManualFlagDecide`; plan M17-29 seçim 12) — aksi hâlde şube, karar veremediği bir manuel `flag`'i iptal ederek reddetmiş olurdu. Bu soru onu değiştirmez; yalnız onaylı ya da `ok` satırın şube iptalini sorar. Kart (a) ile yazılır, Q76 cevaplanmadan birleşmez. | M17-29 | A | **cevaplandı — (a), koordinatör kararı 2026-12-22** (kullanıcının verdiği yetkiyle; kullanıcı bilgilendirilir ve kararı yeniden açabilir). Şubenin iptali anında geçerlidir; iptal satırı kimin (`voided_by`), ne zaman (`created_at`, yalnız veritabanının varsayılanı — CLAUDE.md §6) ve neden (`reason`) iptal ettiğini taşır (00147). M17-29'un kapısı kalktı. |
| Q77 | **M17 — Yıllık hakkın oranlanması** (#18; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 15). Belge açıkça karar verilmesini ve arayüz metninin gerçek kurala uymasını ister. (a) oranlama yok (yıl sonuna göre); (b) oranlama. **Öneri: (a).** | M17-21 | A | **cevaplandı (2026-12-21, kullanıcı): (a) oranlama yok** (yıl sonuna göre); arayüz metni bu kurala uyar |
| Q78 | **M17 — Dönemli ödeme tipinin çakışmazlığı: `btree_gist` eklentisi mi, kod ve tetikleyici mi?** (#19; plan M17-05). (a) aralık dışlama kısıtı — yeni eklenti, `privCatalogAllowed`'a bilinçli satır (CLAUDE.md §6); (b) kod ve tetikleyici. Öneri yok — M17-05 iki yolu ölçüp sorar. | M17-05 | C→A | **cevaplandı (2026-12-10, kullanıcı): (a)** — `employee_pay_periods_no_overlap` `EXCLUDE USING gist (tenant_id WITH =, employee_id WITH =, daterange(start_date, end_date, '[]') WITH &&)`; `btree_gist` migration'ın oluşturduğu ilk eklenti (`00123`; CLAUDE.md §1 bağımlılık + §6 eklenti kuralı — kullanıcı bu cevapla onayladı); `privCatalogAllowed`'a tek bilinçli satır (`extension btree_gist schema=public`); Down eklentiyi tablodan sonra düşürür. Ölçüm (M17-05 1. faz): kısıt REPEATABLE READ'de de tutar, danışma kilitli tetikleyici tutmaz. Yazıcı yine ad önekli kişi başına danışma kilidi alır (`'pay-periods:'||tenant||':'||employee`) ki hesapladığı bitişler doğru olsun; garanti kısıttır; 23P01 adıyla `ErrPayPeriodOverlap`'tır, asla 500 değil |
| Q79 | **M17 — RMS ↔ Taptime veri sahipliği (D1–D6)** (#20; [ADR 0052](../adr/0052-ik-modulu.md) açık konu 1). Kaynak belge de açık bırakıyor; Faz F başında ayrı bir ADR'ye bağlanır. | Faz F (M17-42…M17-48) | A | açık — bloklar Faz F; A–E bloklu değil |
| Q80 | **M17 — Holding satırı (`site_*` dolu) iptal edilebilir mi?** (#21; [ADR 0052](../adr/0052-ik-modulu.md) Ç3) | M17-29 | A | **cevaplandı (2026-12-09, kullanıcı): M17'de iptal edilemez** — ADR 0052 Kabul notu |
| Q81 | **M17 — Group sekmesi şube kapsamlı yöneticiye** (#22; [ADR 0052](../adr/0052-ik-modulu.md) §5.2) | M17-04 | A | **cevaplandı (2026-12-09, kullanıcı): (a) gizlenir** — sahip ve merkez GRP-1'deki gibi görür — ADR 0052 Kabul notu |
| Q82 | **M17 — Tekil anahtar çakışmasının bedeli** (#23; [ADR 0052](../adr/0052-ik-modulu.md) §5.5) | M17-04 | A | **cevaplandı (2026-12-09, kullanıcı): kabul** — tek tip cevap + değersiz audit satırı + aktör başına oran sınırı — ADR 0052 Kabul notu |
| Q83 | **M17 — Yöneticiyken manuel kayıt girmiş ve sonra işletmenin tek sahibi kalmış kişi (başka onaylayıcı yok), kendi girdiği bu kayda karar verebilir mi?** (plan [m17-ik.md](m17-ik.md) *Açık sorular* #24; [ADR 0052](../adr/0052-ik-modulu.md) Ç2) | M17-50 | A | **cevaplandı (2026-12-09, kullanıcı): evet, `self_reviewed_own_entry` damgalı** — istisna **yalnız** karar anında kayda karar verebilecek başka uygun onaylayıcı (yazandan başka aktif sahip ya da kipi `all` olan aktif yönetici) yokken geçerli; varsa dört göz aynen — ADR 0052 Kabul notu |
| Q84 | **M17 — ADR 0048'in `scoped-access.sql`'i kapsam tablosunun yazma yetkilerini `tappa_readwrite`'a kopyalar mı?** (plan [m17-ik.md](m17-ik.md) *Açık sorular* #25; M17-03 ikinci denetim turu, 2026-12-10). `state.md`'nin M16 Faz A canlı notu (2026-11-18): üretimde `scoped-access.sql`'in yeniden koşusu yeni tablolarda `tappa_readwrite`'a `tappa_app`'ın sütun yetkilerinin kopyasını verdi (ölçüldü). Betik 00122'den sonra da böyle davranırsa bu BYPASSRLS insan rolü `admin_user_scopes`'ta INSERT ve DELETE ile `admin_users`'ta `UPDATE (scope_mode)` alır: kip ve kapsam, sahiplerin yüklemi (`resolve_admin_owners_by_tenant`) ve `audit_log` satırı olmadan yazılabilir. 00122'nin Up kontrolü iki ops rolünü bilerek sınamaz (okuma amaçlıdır — [ADR 0052](../adr/0052-ik-modulu.md) *"M17-03 uygulama notu"* madde 4); betik migration'lardan sonra koştuğu için bu yetkiyi zaten hiçbir migration görmez. M17-05'in kip/kapsam tetikleyicisi bunu kapatmaz: aktör işareti bir atıftır, kimlik doğrulama değil (M17-05, `00097` emsali) ve silme yolu tetikleyicinin dışındadır. Betik ve ADR 0048 bu dalda yok; **doğrulanamadı**. (a) `scoped-access.sql` bu yetkileri kopyalamaz — kalıcı istisna (operatör kapısı; M17-05'in kişisel tablo istisnasının emsali) — **öneri**; (b) ADR 0048'in insan erişimi modeli olarak kabul edilir — **adlandırılmış bedel:** BYPASSRLS bir insan rolü kip ve kapsamı sahip yüklemi ve iz olmadan yazabilir. | M17-04 | A | **cevaplandı (a)** — kullanıcı kararı 2026-12-14: `scoped-access.sql` bu yetkileri `tappa_readwrite`'a kopyalamaz (kalıcı istisna). Orkestratör ölçümü (`origin/ops/tappa-scoped-access` `3385743e`, `deploy/db/scoped-access.sql`): betik `tappa_app`'ın INSERT/DELETE ve sütun UPDATE yetkilerini döngüyle kopyalar, bugünkü hâliyle `admin_user_scopes` INSERT/DELETE ile `admin_users (scope_mode)` UPDATE'ini — ve aynı sınıftan `employees (admin_user_id)` UPDATE'ini (M17-51'in bağı) — verir. Betiğin değişikliği o dalda ve üretimdeki yeniden koşu/ölçüm kullanıcıdadır; M17-04 bunu bekleyen ops adımı olarak yazar. **Orkestratör genişletmesi (2026-12-14, M17-04 birinci denetim turu):** kullanıcının (a)'sı dört yetkiyi saydı; listeye aynı genişleme sınıfından `admin_users (role)` UPDATE'i eklendi (birini `owner` yapmak onu `all` yapar) ve ölçüm ona da uzatıldı (`deploy/README.md`, *"Bekleyen ops adımı — Q84"*). |
| Q85 | **M17 — Şube yöneticisi düzenlediği kişinin başka şubedeki vardiyalarını görür mü?** (plan [m17-ik.md](m17-ik.md) *Açık sorular* #26; [ADR 0052](../adr/0052-ik-modulu.md) Ç1). Kaynak iki görünümde de *"başka şubelerde de planlı"* bloğunu gösterir; Ç1 şubenin yalnız kendi şubesini gördüğünü söyler. Öneri (a): gösterir — yalnız düzenlenen kişi, görüntülenen hafta ve hedef birimde plan yetkisi varken; tarih, birim adı, saat ya da etiket. (b): birim ve saat adlandırılmaz. Cevaba dek M17-14'ün 409 cümlesi (b) gibi yazılır. | M17-14, M17-17 | A | **cevaplandı (2026-12-20): (a)** — dar gösterim: yalnız düzenlenen kişi, görüntülenen hafta; tarih, birim adı, saat ya da etiket |
| Q86 | **M17 — Shifts sayfasının §9 palet istisnası renkleri** (plan #27; ADR 0052 K4). Öneri: altı etiket rozeti açık zemin + koyu metin (Tailwind 100/800 çiftleri; değerler planda), ziyaretçi etiketi `#B45309`; çalışılan vardiya, toplamlar ve düğmeler Tappa paletinde. Her çift WCAG AA kapısından geçer. CLAUDE.md §9 cümlesi de kullanıcı onayıdır. | M17-16 | A | **cevaplandı (2026-12-20): öneri** — Tailwind 100/800 çiftleri + ziyaretçi `#B45309`; WCAG AA'yı geçmeyen çift sessizce değiştirilmez, sorulur; §9 cümlesinin metni M17-16'da yine kullanıcıya gösterilir. **§9 cümlesi kullanıcı onaylı (2026-12-21, M17-16):** on üç değer, `hrLabel` bloğu, yalnız İK şablonları (bugün `pages/shifts.templ`) |
| Q87 | **M17 — PDF'e gömülecek Unicode yazı tipi** (plan #28; açık konu 2). Maltaca harfler PDF'in standart kodlamasında yok, depodaki `woff2` gömülemez. Öneri: Space Grotesk / IBM Plex Mono'nun OFL lisanslı TTF dosyaları lisans metniyle gömülü varlık olarak eklenir. Q63 ile birlikte cevaplanır. | M17-18, M17-36 | A | **cevaplandı (2026-12-20): öneri** — Space Grotesk / IBM Plex Mono OFL TTF + lisans metni gömülü varlık |
| Q88 | **M17 — Faz B'nin CLAUDE.md §3 satırları** (plan #29; ADR 0052 §5.2): `internal/domain/shiftplan/`, `internal/domain/shifts/`, Q63 (b) ise `internal/pdf/`. Öneri: metin kart commit'inde önerilir, kullanıcı onaylar, ayrı `docs(claude)` commit'i. | M17-13, M17-14, M17-18 | A | **öneri uygulandı (2026-12-20, orkestratör; kullanıcıya sorulmadı — usul sorusu)** — metin kart commit'inde önerilir, onaylanınca ayrı `docs(claude)` commit'i |
| Q89 | **M17 — Tatil kredisinin kapsamı** (plan [m17-ik.md](m17-ik.md) *Açık sorular* #30; ADR 0052 açık konu 6; Q69 (a)'nın alt sorusu). Q69 tatilin haftalık yükümlülükten düşüleceğini söyledi; hangi tatilin, kime düşüleceği açık. (a) kişi o gün istihdamdayken haftanın her ücretli (`paid`) tatili bir izin günü düşürür; aynı gün izinliyse bir kez sayılır. (b) yalnız Pazartesi–Cumartesi'ye düşen tatiller. (c) yalnız kişinin o gün planlı vardiyası varken. **Öneri: (a)** — kural plandan bağımsız kalır ve tatil listesinin `paid` bayrağı (in-lieu günleri dahil) tek ayar olur. | M17-38 (M17-24 ayar metnini öneriyle yazar) | A | **cevaplandı (2026-12-21, kullanıcı): (a)** — kişi o gün istihdamdayken haftanın her ücretli tatili bir izin günü düşürür; aynı gün izinliyse bir kez sayılır |
| Q90 | **M17 — Şube yöneticisinin işaretlediği izin merkezin onayını bekler mi?** (plan #31; ADR 0052 Ç1, Ç2, Ç4). Belge tip başına `requires_approval` taşır ve altı tipin hepsi onaysızdır; matris ise `leave.decide`'ı yalnız merkeze verir. (a) belgenin kuralı: her kayıt tipin ayarıyla doğar (ön ayarla `approved`). (b) şube yöneticisinin kredi veren tiplerdeki (`annual`, `sick`, `maternity`, `unpaid`) gerçek izni ve planlı etiket onayı `pending` doğar, merkez karar verir; dinlenme tipleri, planlı etiketler ve merkezin yazmaları etkilenmez; kaydı yazan ona karar veremez (Q83'ün sahip istisnasıyla). **Öneri: (b)** — Ç2/Q66'nın deseni (şube krediyi tek başına vermez) ve matrisin `leave.decide`'ına anlam verir. Bedel: merkezin iş yükü; onaylanana dek kredi yok. | M17-22 (doğuş durumu) | A | **cevaplandı (2026-12-21, kullanıcı): (b)** — şubenin kredi veren tiplerdeki (`annual`, `sick`, `maternity`, `unpaid`) izni `pending` doğar, merkez karar verir; dinlenme tipleri ve merkezin yazmaları etkilenmez |
| Q91 | **M17 — Faz C'nin CLAUDE.md satırları** (plan #32; ADR 0052 K6, §5.2): §3'e `internal/domain/leaverules/` (saf izin kuralları) ve `internal/domain/leave/` (yazma yolu, okuyucular); §7'nin *asla loglanmaz* listesine *"ret gerekçesi ve kişinin izin tipi — hata mesajı ve `audit_log` `detail`'i dahil; audit yalnız kimlik ve geçişi taşır"*; §6'nın tenant kapsamsız tablo listesi değişmez. Öneri: metin kart commit'inde önerilir, kullanıcı onaylar, ayrı `docs(claude)` commit'i (Q88 emsali). | M17-26 | A | **öneri uygulandı (2026-12-21, orkestratör; usul sorusu — Q88 emsali)** — metin kart commit'inde önerilir, onaylanınca ayrı `docs(claude)` commit'i |
| Q92 | **M17 — Punch'lı izin günü neyi sayar?** (plan [m17-ik.md](m17-ik.md) *Açık sorular* #33; ADR 0052 açık konu 7, Ç4; Q70'in kredi yarısı). Q70 grid'de punch'ın izni geçtiğini, punch'ın da izin kaydının da kaldığını söyledi; o günün izin kredisi ve hakkı açık. (a) izin kredi vermez ve hak tüketmez (yıllık sayaç, hastalık ve doğum kademeleri); yalnız çalışılan saat sayılır; izin kaydı, yönetici izni iptal edene ya da punch'ı düzeltene dek uyarıyla kalır. (b) ikisi de sayılır: izin kredisi + çalışılan saat, hak tüketilir (kaynağın davranışı). **Öneri: (a)** — aynı gün iki kez ödenmez ve hak, kişinin çalıştığı bir günde erimez; kayıt silinmediği için yönetici kararını sonra verir. Punch kümesi M17-27'nin sayılabilir kümesidir (bekleyen `flag` saymaz) ve sayılan dönemin tamamını kapsar; planlama ve gerçek taraf aynı kümeyi okur, böylece yıllık tek sayaç iki ekranda aynı kalır. | M17-21 (sayaçlar; kritik yol), M17-22, M17-17 (rozetler), M17-23 (planlama kapısı, LL-12), M17-25, M17-27, M17-34, M17-38 | A | **cevaplandı (2026-12-21, kullanıcı): (a)** — dokunuşlu izin gününde izin kredi vermez ve haktan düşmez, yalnız çalışılan saat sayılır; izin kaydı uyarıyla kalır, müdür düzeltir |
| Q93 | **M17 — Hastalığın içindeki dinlenme günü** (plan [m17-ik.md](m17-ik.md) *Açık sorular* #34; ADR 0052 açık konu 7; Q70'in ikinci yarısı). Kaynak bunu açık bir politika sorusu olarak bırakır (HR-REF §3.2.3): işaretlenen dinlenme günü hastalık hakkı tüketir mi. (a) işaretlenen her hastalık günü kademe sayar (gün kümesi modeli; kaynağın davranışı); panel tek gün yazdığı için bir Pazar ancak işaretlenirse sayılır. (b) bir hastalık günü kademe ancak kişinin o gün planlı bir vardiyası varsa sayar; yoksa saymaz, kayıt yine kalır ve gün "dinlenme günü" işaretiyle görünür. "Planlı" üç kaynaktan okunur: (1) hastalık etiketini Shifts'te yazan birim için, etiket yazılmadan hemen önceki plan — etiket o birimin o günkü vardiyalarını siler ve silinen vardiyalar plan günlüğünde etiketin kaydına bağlı "kaldırıldı" satırları olarak kalır; (2) kişinin başka birimlerdeki o günkü güncel vardiyaları; (3) hastalık Work Hours'tan girildiyse (plana dokunmaz) bütün birimlerdeki o günkü güncel vardiyalar. Uygulanabilir, ama bedelleri var: iki zaman tabanı karışır (etiketin birimi yazıldığı ana, öteki birimler okunduğu ana bakar), bu yüzden başka bir birimde sonradan eklenen ya da silinen bir vardiya geçmiş bir hastalık gününün sayılıp sayılmadığını ve sonraki günlerin ücret kademesini geriye dönük değiştirir; Weekly Off'un yerine yazılan hastalık günü sayılmaz; ve Shifts'i hiç kullanmayan bir işletmede hiçbir hastalık günü kademe saymaz, yani hastalık limiti fiilen işlemez. **Öneri: (a)** — kural plandan bağımsız kalır ve LL vakalarıyla birebir uyar; yönetici dinlenme gününü işaretlemeyerek (b)'nin istediği sonucu zaten alır. | M17-21, M17-22, M17-23 (LL-14), M17-38 | A | **cevaplandı (2026-12-21, kullanıcı): (a)** — işaretli her hastalık günü kademe sayar (15 tam + 36 yarım ücretli gün sayacından düşer) |
| Q94 | **M17 — *"Share with team"* PDF'i hastalık ve doğum iznini adıyla basar mı?** (plan [m17-ik.md](m17-ik.md) M17-18 kart düzeltmesi madde 16; M17-20'nin görünürlük tablosu, *Dışa aktarım* satırı). Haftalık plan PDF'inin paylaşım varyantı ekiple dağıtılmak içindir; bugün Sick ve Maternity etiketlerini adıyla basar — GDPR md. 9 verisi (sağlıkla ilgili), dağıtılan bir dosyada. Toplamlı varyant ve ekran aynı görünüm kuralıyla (yalnız görünümdeki kayıt) adı gösterir. (a) iki varyant da adı basar (bugünkü davranış). (b) yalnız paylaşım varyantında Sick ve Maternity nötr *"Leave"* basılır; toplamlı varyant ve ekran değişmez (etiket sözcükleri varyantın kendi tablosudur, `scheduleVariant.labels`; değişiklik tek satırdır). **Öneri: (b)** — dağıtılan dosyada sağlık verisi en aza iner, ekip kişinin o gün çalışmadığını yine görür. | M17-19 (kapanmadan önce karara bağlanmalı) | A | **karara bağlandı — (b), kullanıcı kararı 2026-12-21.** Karar seçeneğin metninden geniştir: yalnız Sick ve Maternity değil, paylaşım varyantında dört izin etiketinin dördü de (Annual, Unpaid, Sick, Maternity) tek sözcük *"Leave"* basar; iki dinlenme etiketi (Weekly Off, Day Off) adıyla kalır — planın dinlenme günüdür, izin değil (M17-20'nin dinlenme sınıfı; ADR 0052 M17-17 notu). Toplamlı varyant ve ekran değişmez. Uygulama `shareLabelWords` (`internal/handler/shiftspdf.go`), test `TestShiftsPDF_TheShareCopyNamesNoLeave`; öteki ekip yüzeylerinin taraması M17-18 kart düzeltmesi madde 16'da |
| Q95 | **M17 — Reddedilen iznin gerekçesini (`leave_steps.reason`) kim görür?** (plan [m17-ik.md](m17-ik.md) *Açık sorular* #36; M17-25 kart düzeltmesi madde 12 ve devir notu; ADR 0052'nin *"Faz C kapandı"* notu, madde 10). Gerekçe merkezin reddinde yazılır, bugün hiçbir ekran okumaz. (a) kaydı yazan (şube yöneticisi; kayıt hâlâ onun görünümündeyse — M17-20'nin *"bir kaydın görünümü"*), merkez ve sahip; karar verenle aynı görünüm kuralı; hastalık, doğum ve ücretsiz izin kapısının tipli cümleleri şubeden yine `leave.RefusalFor` ile saklanır. (b) (a) + çalışanın kendisi, bir çalışan yüzeyi olduğunda (Q72). (c) yalnız merkez ve sahip. **Öneri: (a)** — reddin nedenini, kaydı yazıp reddi alan kişi bilmeli; şube zaten tipi görür (kendi yazdığı kayıt). | M17-35 (gün modalının izin bölümü), M17-36 (çalışan kartının yıllık geçmişi — M17-25'in listesi; seçim 13) | A | **cevaplandı — (a), koordinatör kararı 2026-12-22** (kullanıcının verdiği yetkiyle; kullanıcı bilgilendirilir ve kararı yeniden açabilir). Kaydın yazarı (doğuşun ya da `submitted` adımının yazarı; kayıt onun görünümündeyse), merkez ve sahip görür. `RefusalFor` değişmez: şube tipli kapı cümlesini hiçbir zaman görmez. Gerekçe loglanmaz ve `audit_log` `detail`'ine girmez (Q91). Okuyucu `internal/domain/leave`'in görünüm tanımından geçer. Saklama süresi Q13'ün hukuk turundadır. |
| Q96 | **M17 — Faz D'nin CLAUDE.md satırları (usul)** (plan #37; ADR 0052 §5.2, ADR 0053 §3.4). Adaylar: §3'e Faz D'nin yeni paketleri; §5'in iş günü (M17-28), iptal (M17-29), hafta kilidi (M17-31), parity ve tek hesap yolu ile unutulan giriş/çıkış (M17-32), talep kartı (M17-33) paragrafları; §7'nin *asla loglanmaz* listesine iptal gerekçesi ve manuel ret notu. Öneri: metin her kartın commit'inde önerilir, kullanıcı onaylar, ayrı `docs(claude)` commit'iyle yazılır (Q88, Q91 emsali) | M17-28, M17-29, M17-31, M17-32, M17-33, M17-37 | C→A | **öneri uygulandı (2026-12-22, orkestratör; usul sorusu — Q88, Q91 emsali)** |
| Q97 | **M17 — Work Hours grid'inin renkleri (CLAUDE.md §9).** (plan [m17-ik.md](m17-ik.md) *Açık sorular* #38; M17-34 *Tuzaklar*.) Kaynak çalışılan saat çipini mavi, başka lokasyondaki saatin kutusunu kesikli mavi, inceleme halkasını mor çizer (PAGES §B.5.3–§B.5.4); Tappa paletinde mavi ve mor yoktur. **Önceki karar:** [ADR 0052](../adr/0052-ik-modulu.md) K4 (kullanıcı, 2026-12-09) inceleme halkasının, bekleyen işaretinin ve elsewhere kutusunun belgenin renk kodlamasını İK yüzeyleri için sayılı bir §9 istisnasıyla taşıdığını söyler; renkler bir WCAG kapısından geçer, renk tek başına anlam taşımaz. Açık kalan yalnız iki noktaydı: kapıyı geçen somut değerler ve K4'ün anmadığı çalışılan saat çipi. (a) K4'ü uygula: M17-16'nın `hrLabel` istisnası kaynağın renk aileleriyle, WCAG'ı geçen tonlarda büyür; `internal/brand/labels_test.go` emsaliyle bir WCAG testi; çip palette kalır. (b) K4'ü geri al: yalnız palet; ADR 0052 değişir. **Cevap: (a).** | M17-34 (değerler, WCAG testi; CLAUDE.md §9'un İK etiketi istisnası paragrafı kart birleşirken ayrı `docs(claude)` commit'iyle — Q96 usulü) | A | **cevaplandı (2026-12-22, koordinatör)** — K4 (kullanıcı kararı 2026-12-09) uygulanır; tonlar WCAG'a göre ayarlanır; çalışılan saat çipi palette kalır. Kullanıcıya ayrıca soru sorulmadı: rengin ilkesi K4'te verilmişti, açık olan yalnız onun uygulamasıydı. |
| Q98 | **M17 — Departman biriminin Work Hours'u hangi punch'ları sayar?** (plan #39; M17-31 seçim 4, M17-34 seçim 5.) Kaynak yalnız şube alanını anlatır (HR-REF §4.1.1, §4.3.6); Tappa'da birim `(lokasyon, departman)`'dır ve punch'ın `department_id`'si dokunuş anında profilden damgalanır. (a) Punch birimin kapsamındadır ⇔ alanı birimin lokasyonu **ve** kişinin punch haftasının Pazartesi'sindeki ev birimi o birimdir; ev birimi o lokasyonda değilse lokasyonun kendi birimi (`department_id` NULL) — hafta kilidinin birimiyle aynı soru (`UnitsOn`). (b) Punch'ın kendi `department_id` damgası (değişmez, ama profilden okunur ve taşımada Pazartesi'yi beklemez). (c) Departman birimi lokasyonun bütün punch'larını sayar (her departman grid'i lokasyonun herkesini ziyaretçi çizer). **Öneri (a):** kilit, grid ve dışa aktarım tek birim kuralını okur. | M17-31 (fonksiyonun doğduğu kart: `workhours.UnitOf`), M17-34 | C→A | **cevaplandı — (a), koordinatör kararı 2026-12-22** (kullanıcının verdiği yetkiyle; kullanıcı bilgilendirilir ve kararı yeniden açabilir). Kilit, grid ve dışa aktarım tek birim kuralını okur (`workhours.UnitOf`). |
| Q99 | **M17 — Şube yöneticisi, ev kişisinin kapsamı dışındaki lokasyonda çalıştığı saatten ne görür?** (plan #40; M17-34 seçim 10, M17-35, M17-36.) (a) Kaynak gibi: dakika, lokasyon adı ve o punch'ların satırları (gün modalının elsewhere kipi). (b) Dakika ve lokasyon adı; punch satırları yok, gün modalı liste yerine bir cümle çizer. (c) Hiçbiri (kutu yok; şubenin gördüğü toplam bordro toplamını vermez). **Öneri (b):** bugünkü rapor şubeye yalnız kapsamındaki lokasyonun punch'larını gösterir (`db/queries/anomalies.sql`'in kapsam yüklemi); dakika ve ad, ziyaretçinin ev biriminin adı gibi, kapsamın sınırlı alanıdır. | M17-34, M17-35, M17-36 | C→A | **cevaplandı — (b), koordinatör kararı 2026-12-22** (kullanıcının verdiği yetkiyle; kişisel veri için en dar görünüm; kullanıcı bilgilendirilir ve kararı yeniden açabilir). Şube dakika ve lokasyon adını görür; punch satırları ve çiftlerin saatleri yok — grid, gün modalı, kart tablosu ve kişi XLSX/PDF'i aynı maskeyi uygular. |
| Q100 | **M17 — Kademenin şube/departman düzeyi neyden okunur?** (plan [m17-ik.md](m17-ik.md) *Açık sorular* #41; M17-28 seçim 4, FD-13, Faz D *Liste düzeltmesi* 6; [ADR 0053](../adr/0053-calisilan-saat-kilidi-ve-parity-yayini.md) §3.3.) İş gününün başlangıç saati kademeyle çözülür: istisna › kişi › departman › şube › işletme ([ADR 0052](../adr/0052-ik-modulu.md) K2). Şube ve departman düzeyi kişinin hangi şubesinden ve departmanından okunur? (a) **O günün birim ataması** (`employee_unit_assignments`, tarihli; `UnitsOn`). Bedel: profil taşımada hemen, atama sonraki Pazartesi'den değişir; taşıma ile Pazartesi arasındaki dokunuşlar eski birimin kesimini okur, bugün yeni profilinkini okuyor — taşıma haftasında dokunuş anının sonucu bugünden ayrılabilir. (b) **Profil** (`employees.location_id`, `department_id`; tarihsiz). Bedel: bir taşımadan sonra geçmiş günler yeni şubenin kesimiyle yeniden kovalanır; K2'nin *"geçmiş günler kaymaz"* kuralına aykırıdır (kilitli haftayı görüntü korur, kilitsiz geçmiş haftaların rakamı değişir). **Öneri: (a)** — bedeli tek haftaya ve yalnız kesimleri farklı iki birim arasındaki taşımaya sınırlıdır; (b)'ninki bütün geçmişe yayılır. (a), K2'nin kademe sırasındaki *"profil şubesi"* ve CLAUDE.md §5'in *"çalışanın profil şubesi"* ifadelerinden adlandırılmış bir ayrılmadır; §5'in cümlesi Q96 usulüyle güncellenir. (a)'da ilk birim satırından önceki gün ilk yazılan satırı okur (ileri tarihli işe giriş, M17-28 incelemesi B5); artık yalnız ürünün artık üretmediği konumsuz departmanlı eski satır kalır. | M17-28 (birleşme kapısı; kart (a) ile yazılır) | C→A | **cevaplandı (kullanıcı, 2026-12-22) — (a).** O günün birim ataması; geçmiş günler kaymaz. M17-28 ve M17-31 birleşebilir. |

## Cevaplananlar

### Q28 (b) — Uygulama log'ları 15 gün saklanır (2026-10-14)

**Karar (kullanıcı, 2026-10-14):** uygulama log'larının saklama süresi **15 gün**. Seçenekler
7, 15 ve 30 gündü; kullanıcı 15'i seçti. Bu, SigNoz'un bugünkü değeridir — **SigNoz'da hiçbir
şey değiştirilmedi.** (`Q28 (a)` — uyarı hedefi — 2026-10-09/11'de cevaplandı; tablo satırı.)

**Ölçüm (orkestratör, 2026-10-14):**
- SigNoz (v0.131, `signoz.everva.com.tr`, kümede, ~20 uygulamayla **paylaşılan**)
  `GET /api/v2/settings/ttl?type=logs` → `default_ttl_days: 15`, `cold_storage_ttl_days: -1`
  (soğuk katman yok). Traces ve metrics de 15.
- TTL **SigNoz genelidir**; ölçülen sürümde `tappa`'ya özel bir ayar görülmedi.
- Node'da kubelet konteyner log'unu 10Mi × 5 tutar ve pod değişince (deploy) siler.
- Log satırları IP, `employee_id`, `tenant_id`, `request_id` taşır; e-posta, token ve anahtar
  taşımaz (CLAUDE.md §7).

**Gerekçe:** GDPR veri en aza indirme — log kişisel veri taşır ve Q13'ün silme akışı
(`employees` üzerinde UPDATE) ona **ulaşmaz**, yani kısa süre doğrudan daha az iz demektir;
toplayıcıdaki iz süre dolunca kendiliğinden silinir (≤ 15 gün; node kopyası için aşağıdaki sınır). İki hafta bir uyarının olay incelemesi
için yeterli (`Q28 (a)`'nın kuralları dakikalar içinde ateşler). Paylaşılan SigNoz'un ayarı
değişmiyor — tappa için başka 20 uygulamanın saklamasını değiştirmek gerekmedi.

**Sınırlar:**
- **TTL SigNoz genelidir.** Biri SigNoz'un TTL'ini değiştirirse tappa'nın süresi de değişir
  ve bu repodan **pinlenemez**; tek bekçi operatörün periyodik, salt-okur kontrolüdür
  (deploy/README.md adım 10 (f)'nin sonu, eylem `log-retention-signoz`; beklenen 15).
- **Node log'unun üst sınırı bir süre DEĞİLDİR.** kubelet konteyner log'unu süreye göre
  değil boyuta göre (10Mi × 5 = 50 MiB) döndürür; log, pod değişene (deploy) ya da 50 MiB
  dolana kadar yaşar. Deploy seyrekse ve hacim düşükse node kopyası **15 günü aşabilir**
  (deploy/README.md sınır 24). Çare (uygulanmadı): kubelet'te `containerLogMaxAge` gibi bir
  süre ayarı yok, bu yüzden ya düzenli deploy ya da en geç 15 günde bir rollout.
- **Yedekler log içermez** (okunarak doğrulandı): `scripts/pg-backup.sh` yalnız
  `pg_dump --format=plain` koşar; `scripts/pg-backup-ship.sh` R2'ye (14 gün kilit) yalnız o
  `.sql.gz`'yi ve manifestini gönderir. Veritabanının **kendi** IP sütunu
  (`transactions.source_ip`) yedektedir — o log değil kayıttır ve Q13 / `TAPPA_RETENTION_YEARS`
  kapsamındadır.
- **Yayın:** gizlilik metni (`/legal/privacy`, bugün yer tutucu) bu sayıyı henüz söylemiyor;
  taslak `docs/legal/privacy-draft.md` hazır, yayın kullanıcıda (T117, `docs/backlog.md`).

**Normatif metin:** deploy/README.md *"Gözlemlenebilirlik"* → *"Politika"* 2–3 · sınır 24 ·
adım 10 (f)'nin sonundaki salt-okur kontrol.

### Q02 — E-posta sağlayıcısı: AWS SES (`eu-central-1`), SMTP arayüzü + stdlib `net/smtp` (2026-10-03)

**Karar:** İşlemsel e-posta AWS SES üzerinden, bölge `eu-central-1`, SMTP arayüzüyle gönderilir
— port 587, STARTTLS zorunlu (ilan edilmezse gönderim yok), TLS ≥ 1.2; istemci stdlib
`net/smtp` (yeni Go bağımlılığı yok). Gönderen sabit `Taptime <no-reply@taptime.mt>`, MAIL FROM
alan adı `mail.taptime.mt`. M10 e-posta kararları K1–K8 ve K10–K13 *"önerisiyle uygulanır"*
(m10 §6).

**EM-K9 — kullanıcı kararı (2026-10-03), birebir:** *"hayir sahte birsey eklemene gerek yok
ses'e baglariz direkt"*. Yerel posta yakalayıcı (Mailpit) yok; geliştirmede e-posta
gönderilmez (`none`/`panel` modları kalır); taşıyıcı Go testlerindeki sahte SMTP sunucusuyla
doğrulanır, sonra doğrudan SES'e (önce sandbox) bağlanılır. Prod'da özel kök sertifika havuzu
yasaktır (ADR 0022 §2).

**Gerekçe (ADR 0022 *Elenen seçenekler*):** SMTP + `net/smtp` sıfır yeni modülle aynı kod
yolunu test içi sahte sunucuda koşturur. SES v2 HTTP + elle SigV4: imza protokolü ve sunucu
saati bağımlılığı bizde, test yolu yalnız SES. `aws-sdk-go-v2`: ölçüldü, yalnız `sesv2` ile 6,
kimlik zinciriyle 15 modül (`go.mod` bugün 10) ve CLAUDE.md §1 onayı. Postmark / Resend / kendi
SMTP ölçerek karşılaştırılmadı; seçim K7.

**Kapsam:** davet linki (EM-6, EM-7 — gönderim senkron, kod basılmadan önce adres kontrolü),
şifre sıfırlama (EM-5 — gönderim istek yolundan çıkar), "parolanız değişti" bildirimi (EM-9).
**Rapor gönderimi kapsam dışı** (m10 §7). Q02'nin cevabı adres **doğrulamasını** getirmez
(signup e-posta doğrulaması EM-11, ADR 0013 (c)). ADR 0005 Y-D **daralır, kapanmaz** (EM-7 ile;
tek kutu N hayali çalışana yeter, iz adres düzenlenene dek). *"AB bölgesi ve GDPR işleme
sözleşmesi"*: bölge `eu-central-1`; AWS'nin alt işleyici olarak gizlilik politikasına ve DPA
listesine eklenmesi kullanıcının dış adımıdır (m10 §4 adım 12) — hesaptaki işleme sözleşmesi
ölçülmedi.

**Bugün:** davranış değişmedi — `TAPPA_RESET_DELIVERY=none`, davet panel kanalı
(`ManagerVisibleChannel`); taşıyıcı EM-2…EM-5'te gelir, açılış bir ConfigMap değişikliği ve
deploy kararıdır.

**Bloke ettikleri:** M5-02'nin "kod çalışanın kendi kanalına" adımı → EM-7 · M7-04'ün sevk
edilen yapılandırmada ölü üç kriteri → EM-5 (gerçek SMTP'ye karşı yeniden koşu) · M7-07 →
EM-12 (EM-7'ye bağlı, kendi ADR'si).

**Normatif metin:** [ADR 0022](../adr/0022-islemsel-eposta.md) · [ADR 0005](../adr/0005-kabul-edilen-riskler.md)
§5'in 2026-10-03 ek notu · [ADR 0015](../adr/0015-sifirlama-tokeni-tek-gecislik-yetkidir.md)
durum notu · [m10-platform.md](m10-platform.md) §4, §6.

### Q29 — M10 white-label: tap ekranı markası (§9) ve akış sırası (2026-09-24, 2026-10-02)

**Kararlar (kullanıcı):**
- **D-C (2026-09-24):** tap ekranında tenant logosu + tap butonu tenant'ın vurgu renginde
  (accent); sonuç ekranında yalnız logo.
- **K-2a (2026-10-02, AskUserQuestion):** logosu olmayan ama accent seçmiş tenant'ın tap ekranında
  başlıktaki `taptime` **ink** olur (porcelain üstünde 14,32:1) — ekranda tek vurgu rengi kalır.
- **K-2b (2026-10-02, AskUserQuestion):** logo yükleyen tenant'ın tap ve sonuç ekranında üstte
  logo, altında küçük **"taptime · punchless"** co-brand satırı (bugünkü büyük yeşil `taptime`'ın
  yerine). Böylece K3 (co-brand) kullanıcı onaylı.
- **Sıra (2026-10-02, orkestratör önerisi — otonomi kuralı; raporlandı, itiraz yok):**
  A1 → White-label (WL-0..WL-10) → SES (EM-1..EM-8 + WL-11) → A2. Gerekçe: kullanıcı SES'in dış
  adımlarını sonraya bıraktı ve paralel ilerleme istedi.

**Kapsam:** D-C + K-2a + K-2b tap/sonuç ekranındaki marka değişikliklerinin TAMAMI; bunların
dışındaki her tap ekranı değişikliği (§9) yeniden sorulur (ADR 0023 §7). Önerisiyle uygulanan
öteki white-label kararları (K1 tek accent + WCAG kapısı, K4 panelde 4 px şerit, K5 PNG/JPEG,
K6 aktivasyon Taptime + işveren adı, K7 Postgres bytea, K8 e-postada faz 1 yalnız ad) değişmedi.

**Normatif metin:** [ADR 0023](../adr/0023-tenant-markasi-ve-arayuz-kurali.md) (tenant markası ve
arayüz kuralı) · [ADR 0024](../adr/0024-kullanici-yukledigi-gorsel.md) (kullanıcı yüklediği görsel) ·
[m10-platform.md](m10-platform.md) §2, §5, §6.

### Q05 — SDM mirroring modu: plain (2026-07-26)

**Karar:** NTAG 424 DNA **plain SDM mirroring** — tap URL'si UID + ctr'yi **açık**
taşır (`?tag=<uid>&ctr=<ctr>&cmac=<mac>`). Şifreli PICC data terk edildi. ADR 0003
(M2-01) normatif yazar.

**Gerekçe:** UID zaten fiziksel plakette basılı ve sistem onu **public** kabul ediyor
(`resolve_tag_by_uid`, uid tap URL'sinde). Şifreli PICC'in mahremiyet kazancı bu yüzden
düşük; buna karşılık PICC'i çözmek için **paylaşılan bir meta-read anahtarı** gerekir
(uid bilinmeden çözülemez → Q06'nın "plaket-başına rastgele"siyle çelişir, tek-nokta
risk). Plain mod basit ayrıştırma + paylaşılan anahtar yok; güvenlik CMAC (proof of
moment) + monoton ctr (replay) 'den gelir. Kullanıcı plain'i seçti.

**Etkilenen:** [M2-01](m2-sun.md) ADR 0003 · [M2-03](m2-sun.md) URL ayrıştırma
(`tag`/`ctr`/`cmac` parametreleri, 7-byte UID hex / 3-byte ctr big-endian / 8-byte cmac) ·
[M2-04](m2-sun.md) (SV2 = `3C C3 00 01 00 80 || UID(7) || SDMReadCtr(3)`).

🔴 **Sayacın SV2'deki bayt sırası: LSB-first — URL'nin taşıdığının TERSİ** (M2-08, 2026-08-19).
Bu satır 2026-07-26'dan beri `|| ctr` diyordu ve **sırayı hiç söylemiyordu**; aynı belirsizlik
`.claude/skills/tappa-sun/SKILL.md`'de de vardı ve ikisi birlikte, `internal/sun`'a dokunan her
ajanın okuduğu iki kaynağı da sessiz bıraktı — sevk edilmiş bir kusur tam buradan doğdu.
Normatif kaynak: NXP AN12196 rev. 1.8 s.10 (§4.3 tablo 2 adım 4 `SDMReadCtr = 010000 (LSB
first)`; §4.4.1 aynı UID için URL'de `ctr=000001`). ADR 0003 md. 6'nın eki ve
`internal/sun/an12196_kat_test.go` bunu artık belgeden transkribe edilmiş vektörle çiviliyor.

### Q10 — Encode akışı: kendimiz encode ederiz (2026-08-19)

**Karar:** plaketleri **Tappa encode eder**; tedarikçiden encode'lu etiket alınmaz.

**Gerekçe — Q06'nın kendisi.** Tedarikçi encode ederse park geneli anahtarları **tedarikçi
bilir**; bu, Q06'nın açıkça reddettiği tek-nokta riskinin bir kat yukarı taşınmış hâlidir
(*"master sızarsa tüm park düşer"*). Ayrıca ADR 0003 md. 3 anahtarın `crypto/rand` ile
üretilmesini, md. 4 `TAPPA_TAG_KEK` altında sarmalanmasını şart koşuyor — üçüncü bir tarafın
ürettiği anahtar `tags.aes_key_ref`'e **hiç** giremez, yani o plaket üründe kullanılamaz.
Kullanıcının 2026-08-08 kararı zaten bunu söylüyordu (`cmd/tappa/main.go`, `NewPlaques`
yorumu: *"Tappa encodes the plaque and loads the row; the panel only binds it"*), bu satır onu
Q10'a bağlıyor. Bu **orkestratör kararıdır** ve kullanıcıya gerekçesiyle raporlandı.

⚠️ **AÇIK KALAN YARIM: aracın kendisi.** Encode için ya kendi Go yazıcımız (yeni PC/SC
bağımlılığı — **§1 gereği kullanıcı onayı ister**) ya da üçüncü parti bir yazıcı + bizim
yükleyicimiz gerekiyor; ikincisi düz anahtarı süreç dışına çıkarır ve **ADR 0003 md. 5'in
açık cümlesini ihlal eder** (*"Düz anahtar bu adımdan sonra hiçbir yerde kalıcılaşmaz"*), yani
bir ADR tadili olmadan seçilemez. İki şekil ve bilgi dereceleri `deploy/README.md` →
*Plaket encode* bölümünde **karar önerisi** olarak duruyor; **maliyetler ölçülmedi**.

**Etkilenen:** [M8-05](m8-deploy-pilot.md) FAZ A (runbook, karar yazıldı) ve FAZ B (araç +
fiziksel çip) · [M0](m0-bootstrap.md) sipariş kalemi.

### Q06 — Etiket anahtar stratejisi: plaket-başına rastgele (2026-07-26)

**Karar:** her plaket için **bağımsız rastgele AES-128 anahtarı** (K_SDMFileRead);
`TAPPA_TAG_KEK` ile sarmalanıp `tags.aes_key_ref`'te (bytea) saklanır. Master'dan
UID-türetme terk edildi.

**Gerekçe:** izolasyon — bir anahtar sızarsa **yalnız o plaket** düşer (§4.7 ruhu).
Master-türetme encode'u kolaylaştırır ama **master sızarsa tüm park düşer** (Q06 notunun
açıkça uyardığı kabul edilemez tek-nokta risk; güvenlik ürünü için uygun değil). Şema
zaten per-tag `aes_key_ref` taşıyor; encode runbook (M8-05) her tag'in anahtarını üretip
sarmalar.

**Etkilenen:** [M2-01](m2-sun.md) ADR 0003 (anahtar üretimi + KEK sarmalama byte düzeni) ·
[M2-05](m2-sun.md) Wrap/Unwrap (AES-GCM, TAPPA_TAG_KEK) · [M8-05](m8-deploy-pilot.md) encode
runbook (per-tag rastgele üretim). Plain SDM (Q05) ile tutarlı: per-tag anahtar plain modda
sorunsuz (paylaşılan meta-anahtar gerekmez).

### Q03 — Admin şifre hash'i: bcrypt (2026-07-26)

**Karar:** admin şifreleri **`golang.org/x/crypto/bcrypt`** ile hash'lenir.
`password_hash text` (`$2a$…` biçimi). argon2id terk edildi.

**Gerekçe:** bcrypt olgun, basit ve doğru uygulaması en kolay (`GenerateFromPassword`/
`CompareHashAndPassword` hazır, cost-tunable). argon2id modern/memory-hard (OWASP #1) ama
param tuning + `$argon2id$…` hash-string encoding'i elle yazılır → daha fazla kod ve param
tuzağı. Bu ölçekte (tek VPS, panel girişi) bcrypt yeterli ve daha az tuzaklı; §1 "stdlib >
küçük kütüphane" ethos'uyla uyumlu.

**Bağımlılık (§1):** `golang.org/x/crypto` (bcrypt alt paketi). **M1-11'de EKLENMEZ** —
migration KDF-agnostiktir (`password_hash text` her iki KDF'i de tutar). Bağımlılık, hashing
kodu yazılırken **M6-01** (admin auth) ve **M7-04** (şifre sıfırlama) 'te eklenir (§1 "gerektiğinde
ekle" ruhu). Not: bcrypt 72-byte parola sınırı — M6-01/M7-04 uzun parolayı reddeder ya da SHA-256
ön-hash uygular; kararı o kodda.

**Etkilenen:** [M1-11](m1-veri-katmani.md) (`password_hash text NOT NULL`, KDF-agnostik) ·
[M6-01](m6-dashboard.md) (bcrypt hashing + x/crypto dep) · [M7-04](m7-portal.md) (sıfırlama).

### Q07 — `locations.static_ips` tipi `cidr[]` (2026-07-25)

**Karar:** `locations.static_ips` **`cidr[]`**. `inet[]` terk edildi.

**Gerekçe:** `cidr[]` hem tek IP'yi (`/32` olarak) hem ISS bloğunu (`/29` gibi) tek
tiple ifade eder; proof-of-place eşleşmesi **içerme** operatörüyle yapılır:
`@src::inet <<= ANY(static_ips)` — tek IP ve blok ikisi de çalışır. `inet[]` yalnız
tek adres tutabilir; ISS blok verirse her adresi tek tek yazmak gerekir (kırılgan).
Kullanıcı `cidr[]`'i seçti.

**Etkilenen:**
- [M1-03](m1-veri-katmani.md): `locations.static_ips cidr[]`.
- **Q25(c)** ([M1-03](m1-veri-katmani.md)): `sqlc.yaml`'a `cidr[]` override'ı eklenir.
  sqlc v1.28 + pgx/v5 `cidr`i `netip.Prefix`e, `cidr[]`i `[]netip.Prefix`e eşler;
  override gerekiyorsa tam yol `net/netip.Prefix` (mevcut `inet → net/netip.Addr`
  satırının kardeşi). Eklenirse [M0-04](m0-bootstrap.md) override tablosu da
  güncellenir ("sabit olan sayı değil, listedir").
- Eşleşme sorgusu (M1-08 `GetLocationByIP`): `@src::inet <<= ANY(static_ips)`.

### Q27 — RLS politikaları `NULLIF` sarmalayıcısı kullanır (2026-07-24)

**Karar:** her tenant politikası
`NULLIF(current_setting('app.tenant_id', true), '')::uuid` yazar. Çıplak biçim
**terk edildi**. Biçim ADR 0002'de normatif olarak yazılacak
([M1-01](m1-veri-katmani.md)).

**Ölçülen olgu (M0-03, üç ajan tarafından bağımsız üretildi).** `app.tenant_id`
GUC'una bir kez **yazıldıktan** sonra bağlantıda asla `NULL`'a dönmez, `''` olur.
`ROLLBACK`, `RESET app.tenant_id` ve `DISCARD ALL` üçü de `''` bırakır; yalnız
**yeni bağlantı** `NULL`'a döndürür. Tetikleyici **yazmadır** — yalnız *okumak*
placeholder yaratmaz: taze bir bağlantıda üç ardışık bağlamsız sorgu üçünde de
`NULL` / 0 satır / hatasız geçti.

> ⚠️ Bu maddenin ilk hâli "bağlantının **ikinci ve sonraki kullanımlarında** hata
> fırlatır" diyordu. **Yanlıştı** ve 3. tur denetiminde ölçümle çürütüldü; tetikleyici
> kullanım sayısı değil ilk yazmadır. Metin düzeltildi.

**Sonucu:** çıplak `current_setting('app.tenant_id', true)::uuid` GUC'a hiç
yazılmamış bağlantıda `NULL` → 0 satır verir, **yazılmış** bir bağlantıda
`ERROR: invalid input syntax for type uuid: ""` fırlatır. `pgxpool` altında
unutulan bir `SET LOCAL` bu yüzden **bağlantı geçmişine göre iki farklı** davranır
— taze bağlantıya karşı yazılmış test geçer, üretim patlar.

**Gerekçe:** güvenlik açığı değildi (iki yol da fail-closed, sızıntı yok) ama
belirsizdi ve belirsizlik testi yalancı yapar. `NULLIF` her iki durumda `NULL`
üretir; uçtan uca ölçüldü (aynı bağlantıda tenant A → 1 satır, commit sonrası
bağlamsız → 0, tenant B → 1, hata yok).

**Bedeli açıkça:** `NULLIF` unutulan `SET LOCAL`'i **sessizce** 0 satıra çevirir —
çıplak biçimin gürültülü hatası bir bug'ı daha çabuk yakalardı. Telafi
[M1-07](m1-veri-katmani.md)'ye yazıldı: tenant kapsamlı transaction sarmalayıcısı
`SET LOCAL`'i **kendisi** kurar ve bağlam kurulmadan sorgu çalıştırmayı **API
olarak imkânsız** kılar. Yani koruma politikadan değil giriş noktasından gelir.

**Etkilenen:** CLAUDE.md §6 (çıplak biçimi tek doğru gibi yazıyordu — güncellendi) ·
[M1-01](m1-veri-katmani.md) ADR 0002 · [M1-02](m1-veri-katmani.md)…M1-06 her
politika · [M1-07](m1-veri-katmani.md) sarmalayıcı · [M1-09](m1-veri-katmani.md)
vaka 3 (artık koşulsuz "0 satır, hata değil").

### Q25 — Üç araç düzeltmesi M0-07'ye, dördüncüsü M1-03'e (2026-07-24)

**Karar:** (a), (b), (d) **evet**, [M0-07](m0-bootstrap.md) kapsamında. (c) Q07'ye
bağlı olduğu için [M1-03](m1-veri-katmani.md)'e bırakıldı.

- **(a)** `Makefile:seed` yerel `psql` gerektiriyordu → `docker compose exec -T db psql`
  ile yazılır. Dış bağımlılık kalkar, CI'da da çalışır.
- **(b)** `govulncheck@latest` **pinlenir**. Gerekçe: pinsiz hâlde kod değişmeden
  tarama sonucu değişebilir ve CI bir sabah kendiliğinden kırmızıya döner; sürüm
  yükseltmesi bilinçli bir commit olmalı.
- **(d)** `scripts/redline-check.sh` R5 genişletilir: RLS politikasının yanında
  `tenant_id NOT NULL`, `tenant_id` indeksi ve GRANT de taranır. Böylece CLAUDE.md
  §6'nın "beşinden biri eksikse migration eksiktir" kuralı **mekanik** hale gelir —
  M1'in her migration'ında işe yarar.
- **(c)** `sqlc.yaml`'a `inet[]`/`cidr[]` override'ı: Q07 (`locations.static_ips`
  tipi) kararlanmadan yazılamaz. M1-03'te Q07 ile birlikte. Eklenirse
  [M0-04](m0-bootstrap.md)'ün override tablosu da güncellenmek zorundadır
  ("sabit olan sayı değil, listedir").


### Q26 — Toolchain yükseltildi, mimari arm64'e geçiyor (2026-07-24)

**Karar:** Go **1.26.5** kuruldu (kullanıcı eylemi, oturum dışında yapıldı) ve
yerel toolchain **native arm64**'e geçirilecek.
**Ölçüm:** `govulncheck ./...` artık **"No vulnerabilities found"** — dört stdlib
açığının dördü de kapandı. [M0-07](m0-bootstrap.md)'nin **Bulgu 2'si kendiliğinden
düştü**; kartta kalan tek iş **Bulgu 1** (staticcheck SA1019 → `middleware.RealIP`
router'dan çıkarılır).
**Mimari:** yükseltme Rosetta'yı kaldırmadı — `go version` → `darwin/amd64`, makine
`arm64`, `.tools/tailwindcss` ise arm64 native (repo karma mimari). Karar: **arm64
Go'ya geçilecek**, M0-07 kapsamında. Doğruluğu etkilemiyordu (üretim ikilisi zaten
`linux/amd64` çapraz derlenecek), kazanç yerel derleme/test hızı. Geçişte build
cache ve pinli CLI önbellekleri (`templ`, `sqlc`, `goose`) bir kez baştan derlenir —
ilk `make gen` uzun sürer, bozukluk değil.
**Kalan:** Q25 (b) — `govulncheck@latest` hâlâ pinsiz; tarama sonucu kod
değişmeden değişebilir, CI bir sabah kendiliğinden kırmızıya dönebilir.

### Q04 — DB testleri yerel Postgres'e karşı koşar (2026-07-24)

**Karar:** (a) — testler `make up`'ın ayağa kaldırdığı Postgres'e bağlanır.
CI'da da **`make up` (compose)** koşar, `services: postgres:17` bloğu **değil**.

> **Düzeltme (2026-07-24, M0-06 uygulaması sırasında).** Bu satır önce
> "CI'da `services: postgres:17` + `scripts/db-init/*.sql` uygulanır" diyordu;
> **infeasible.** GitHub Actions `services:` konteynerleri checkout'tan **önce**
> başlar, dolayısıyla repo'daki `scripts/db-init/01-roles.sql`'i (→ `tappa_app`
> rolü, `pgcrypto`/`citext`) hiç uygulayamaz — RLS testinin dayandığı rol ayrımı
> hiç kurulmazdı. CI bu yüzden checkout'tan **sonra** `make up` koşar; init SQL'i
> Postgres entrypoint uygular ve yerel dev'le birebir olur. Kararın **özü
> değişmedi** ("yerel Postgres, testcontainers değil"); yalnız CI'da nasıl ayağa
> kalktığı düzeltildi. Sevk edilen iş akışı: [.github/workflows/ci.yml](../../.github/workflows/ci.yml).
**Gerekçe:** `testcontainers-go` yeni ve ağır bir bağımlılık zinciri getirirdi
(docker API istemcisi + testify) — CLAUDE.md §1 "stdlib > küçük kütüphane >
framework". RLS izolasyonunu test etmek için tek kullanımlık konteyner gerekmiyor;
gereken şey **gerçek** Postgres ve **gerçek** rol ayrımı, ikisi de `make up` ile var.
**Bedeli açıkça:** testler paylaşılan bir DB'ye yazar → [M1-09](m1-veri-katmani.md)
her testin kendi tenant'ıyla çalışmasını ve temizlemesini **kendisi** garanti etmek
zorunda. `make up` unutulursa DB testleri patlar; hata mesajı bunu açıkça söylemeli
("Postgres'e bağlanılamadı — `make up` çalıştırdın mı?"), sessizce **atlanmamalı**.
**Etkilenen kartlar:** [M0-06](m0-bootstrap.md) (CI'da Postgres servisi),
[M1-09](m1-veri-katmani.md).

### Q01 — `tenants.timezone` + lokasyon override'ı (2026-07-24)

**Karar:** `tenants.timezone text NOT NULL DEFAULT 'Europe/Malta'`; bir lokasyon
farklı zaman dilimindeyse `locations.timezone` (nullable) **ezer**. Çözüm sırası:
lokasyon → tenant.
**Gerekçe:** vardiya `10:00–22:00` bir **duvar saati**dir, mutlak an değil; hangi
duvarda olduğu yazılı olmazsa geç kalma hesabı anlamsızdır. Lokasyon override'ı
şimdi bir sütun, sonra bir migration — aynı firmanın farklı ülkedeki şubesi
MVP'de yok ama alan bugün eklenirse bedeli sıfır.
**Değişmeyen:** DB'de her şey `timestamptz` **UTC** (CLAUDE.md §6). Zaman dilimi
yalnız **render** ve **vardiya çözümü** için kullanılır; `transactions.occurred_at`
asla yerel saatte saklanmaz.
**Dikkat:** vardiya çözümünde kullanılacak zaman dilimi, çalışanın profilindeki
lokasyonun değil **tap edilen** lokasyonun zaman dilimidir — CLAUDE.md §5 ve
[Q17](#q17--çapraz-lokasyonda-tap-edilen-lokasyonun-vardiyası-2026-07-24) ile aynı
mantık.
**Etkilenen kartlar:** [M1-02](m1-veri-katmani.md) (tenants),
[M1-03](m1-veri-katmani.md) (locations), [M4-05](m4-tap-motoru.md) (vardiya ve
geç kalma).

### Q21 — A1 azaltması politikaya bırakıldı (2026-07-24)

**Karar:** `tap:ctrGap` bağlam anahtarı + `base:ctr-gap-review` baseline
politikası, **kaynak kapsamlı**. Yoğun şubede (KF St Julians) tenant kapatır,
düşük trafikli yerde (Rusty Bar, HQ, hafta sonu) açık kalır.
**Gerekçe:** URL biriktirme zaten yalnız düşük trafikte işe yarıyor — biriktirilen
URL'ler başkasının tap'iyle ölüyor. Her yerde sıkı eşik, plakete dokunup basmayan
meşru kullanıcıyı da flag'lerdi.
**Dürüst kalan taraf:** bu **çözüm değil, sinyal**. A1 ADR 0005'te kabul edilen
risk olarak yazılı. Eski "> 1000 → flag" eşiği kaldırıldı (biriktirme ~10'luk
boşluk üretir).

### Q22 — M3 v1 kapsamı daraltıldı (2026-07-24)

**Karar:** Motor mimarisi korunuyor; v1'de guardrail + baseline + **form** UI.
Ham JSON editörü → [M9-07](m9-sonrasi.md), simülatör → [M9-06](m9-sonrasi.md).
**Gerekçe:** Dış denetim haklı — iki müşteri için tam yüzey pilotu geciktirir ve
M4'ü genel amaçlı bir motorun doğruluğuna rehin eder. Daraltma pilotu ~8-10 görev
öne çekiyor, mimari kaybı yok.
**Kritik şart:** `policy_context jsonb` (M3-07) **1. günden** yazılır — simülatör
sonra gelse de geçmiş yeniden üretilemez.

### Q23 — Yasal metinler dağıtıldı + pilot kapısı (2026-07-24)

**Karar:** Aydınlatma metni → [M5-02](m5-tap-akisi.md); gizlilik/şartlar/imprint
→ [M7-01](m7-portal.md); DPA + saklama → [M8-02](m8-deploy-pilot.md). Ayrıca
[M8-06](m8-deploy-pilot.md)'ya **yedi maddelik pilot kapısı**: hepsi ✓ olmadan
pilot başlamaz.

> **Güncelleme (2026-08-20, M8-05 FAZ B1 tur 1).** Kapı **altıydı, yedi oldu**:
> yedinci madde *"duvara çıkan hiçbir plakette uygulama anahtarı 0 fabrika
> varsayılanında değil"* — kararın kendisi
> [ADR 0017](../adr/0017-encode-rolesi-ve-yarim-yazma-kurtarmasi.md) **§5.0**'da,
> onu bugün sevk edilemez kılan **şema ön koşulu** ise **§6 md.5**'te.
> ⚠️ Bu satır **bir denetim bulgusudur, bir güncelleme değil**: kart
> yediye çıkarıldığında burası *"altı"* kaldı ve o hâliyle pilot, anahtar 0
> kutusu işaretlenmeden **"kapı tam" ilan edilebiliyordu** — yani yeni madde
> tam olarak engellemek için var olduğu şeyi engellemiyordu. Kapının **sayısı
> iki dosyada duruyor**; yetkili olan [m8-deploy-pilot.md](m8-deploy-pilot.md)
> → M8-06'daki **listenin kendisidir**, bu cümle değil.
**Gerekçe:** "BioTime'ın GDPR yükünden kurtulun" diye satılan ürünün kendi
pilotunda aydınlatma metni olmadan çalışması ana satış argümanını çürütür.

### Q24 — Tahsilat elle, sayım otomatik (2026-07-24)

**Karar:** Otomatik ödeme **MVP dışı** (roadmap'e yazıldı). Yeni görev
[M6-12](m6-dashboard.md): aylık faturalanabilir çalışan sayımı + fatura taslağı
+ founding offer'ın 3. ay uyarısı. Gönderim ve tahsilat elle.
**Gerekçe:** İki müşteri için ödeme sağlayıcısı ağır; ama sayım otomatik olmazsa
çalışan sayısı ay içinde değişince faturalanacak rakam tartışmalı olur.

### Q14 — Çalışanlar mekânın WiFi'ına bağlanacak (2026-07-24)

**Karar:** Aktivasyon akışına "mekânın WiFi'ına bağlan" adımı eklenir; pilotta
IP eşleşme **oranı** ölçülür.
**Sonuç:** [M5-02](m5-tap-akisi.md) davet/aktivasyon akışına adım eklendi ·
[M8-06](m8-deploy-pilot.md) pilotta oran ölçümü · IP kanıtı (50 puan) gerçek
bir yol olarak korunuyor.
**Not:** Misafir WiFi teras/kaldırımı da kapsayabilir — IP tek başına "bina
içinde" demek değil. Trust ağırlıkları pilot ölçümünden sonra gözden geçirilecek.

### Q15 — QR kanalında IP zorunlu (2026-07-24)

**Karar:** QR'da `ok` yalnız **IP eşleşmesiyle** verilir; GPS-only QR → `flag`.
**Gerekçe:** QR statiktir, fotoğraflanır, süresiz geçerlidir ve SUN taşımaz —
hiçbir fiziksel dokunuş kanıtı yok. Tek gerçek kanıt mekânın ağında olmak kalır.
**Sonuç:** `base:qr-requires-ip` baseline politikası ([M3-06](m3-policy-motoru.md)) ·
[M5-08](m5-tap-akisi.md) · CLAUDE.md §5 QR maddesi güncellendi. Tenant isterse
politikayı değiştirebilir.

### Q16 — GPS-only: tenant anahtarı, varsayılan `ok` (2026-07-24)

**Karar:** NFC'de GPS-only tap baseline'da `ok` + trust 50 + `verified via GPS`
notu. Tenant tek anahtarla `flag`'e çekebilir.
**Gerekçe:** Mock location gerçek bir risk ama GPS-only'yi baştan `flag` yapmak,
WiFi'a bağlanmayan çalışanların bulunduğu tenant'ta onay kuyruğunu her gün
şişirir. Kararı müşteriye vermek policy motorunun varlık sebebi.
**Sonuç:** `base:gps-only-allow` (anahtarlanabilir) ([M3-06](m3-policy-motoru.md)) ·
GPS-only oranı [M6-11](m6-dashboard.md) anomali raporunda zorunlu metrik.
**Not (2026-10-18, T125 — [ADR 0029](../adr/0029-not-etkisi-capraz-sube-karar-vermez.md)):**
*"tek anahtarla `flag`'e çekebilir"* başka şubede **tutmuyordu**: anahtar kapatılınca başka
şubedeki GPS-only dokunuş `base:cross-location-note`'un `allow`'una yakalanıp `ok` oluyordu.
O ifade artık `note` etkili (karar vermez); `2026-10-18` baseline'ında anahtar her şubede
aynı sonucu verir. Bu baseline'ı **önceden** almış tenant'larda saklı `allow` kabul edilene
— bugün: o kural kapatılana — kadar durur; kurallar ekranı bunu o kuralda duyurur.

### Q17 — Çapraz lokasyonda tap edilen lokasyonun vardiyası (2026-07-24)

**Karar:** Kayıt ve vardiya **tap edilen** lokasyondan çözülür; departman
vardiyası (çalışanın profilinden) varsa yine onu ezer. Tap lokasyonu profil
lokasyonundan farklıysa nota işlenir ve raporda ayrı görünür.
**Gerekçe:** Zincirde şube değişimi normal; çalışan o gün fiilen orada. Profil
lokasyonuna göre hesaplamak St Julians (10:00) personeline Paceville'de (11:00)
her gün haksız "geç kaldı" damgası vururdu.
**Sonuç:** `base:cross-location-note` ([M3-06](m3-policy-motoru.md)) ·
[M4-05](m4-tap-motoru.md) vardiya çözümü · CLAUDE.md §5 güncellendi.
**Not (2026-10-18, T125 — [ADR 0029](../adr/0029-not-etkisi-capraz-sube-karar-vermez.md)):**
*"nota işlenir"* artık harfiyen: ifade **`note`** etkili — karar vermez, kaydın notuna
cümlesini ekler (`"<kural>; <başka şube>; <yön>"`). Başka şubedeki dokunuşun sonucu aynı
kanıtın ev şubesindeki sonucudur. *"Raporda ayrı görünür"* nota değil `policy_context`'teki
`employee:crossLocation` olgusuna bağlıdır, değişmedi. (Eski `allow`, varsayılan baseline'da
hiç kazanmıyordu; yalnız bir kanıt kuralı kapatılınca kazanıp sonucu gevşetiyordu.)

### Q18 — Unutulan çıkışta otomatik kapatma yok (2026-07-24)

**Karar:** Sistem hiçbir çıkış kaydı **üretmez**. Açık kalan kayıtlar raporda
anomali olarak listelenir; müdür manuel çıkış girer (`channel='manual'`,
`entered_by`).
**Gerekçe:** Sistemin uydurduğu saat, mesai kaydını hukuki delil olmaktan
çıkarır. Kayıt her zaman bir insanın beyanına dayanır.
**Sonuç — dikkat:** Açık kayıtlar **saat toplamına girmez**; rapor bunları ayrı
"open / needs action" bölümünde gösterir ve toplamın eksik olduğunu açıkça
söyler. Sessizce 0 saat sayılırsa bordro eksik çıkar.
**Nerede:** [M6-07](m6-dashboard.md) raporlar · [M6-08](m6-dashboard.md) manuel
kayıt · [M6-11](m6-dashboard.md) anomali listesi · [M4-04](m4-tap-motoru.md)
yön tayini (çok eski açık giriş davranışı).

### Q19 — Buddy punching: kabul edilen risk + tespit (2026-07-24)

**Karar:** Ürün buddy punching'i **önlemiyor** ve bunu yazılı olarak kabul
ediyoruz. ADR 0005 yazılacak ([M3-09](m3-policy-motoru.md)), satış cevabı
hazırlanacak, [M6-11](m6-dashboard.md)'e tespit sinyali eklenecek.
**Satış cevabının çekirdeği:** 1 oturum = 1 çalışan (bir telefon iki kişiyi
basamaz — karta göre daha zor) · plaket kamera görüş alanında · telefonun ekran
kilidi gönülsüz devri engeller · eş-zamanlı tap çiftleri raporlanır.
**Dürüst kalan taraf:** gönüllü iş birliğini hiçbiri durdurmaz. Parmak izi
sisteminin çözdüğü tek şey buydu; karşılığında enrollment, cihaz arızası, ıslak
el ve GDPR yükünden kurtuluyoruz.

### Q20 — Onaylar ayrı `transaction_reviews` tablosunda (2026-07-24)

**Karar:** FLAGGED onay/ret kararı `transactions`'a **yazılmaz**; append-only
`transaction_reviews` tablosuna yazılır, rapor JOIN ile son durumu okur.
**Gerekçe:** `transactions` yalnız tap kaydı kalır — anlamı net, saat toplamı
şişmez, §4.3 immutability doğal olarak korunur.
**Sonuç:** [M1-06](m1-veri-katmani.md) şemaya eklendi · [M6-04](m6-dashboard.md)
onay kuyruğu buna göre yazılacak · **Y3 kapandı**.
