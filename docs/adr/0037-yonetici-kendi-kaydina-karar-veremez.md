# ADR 0037 — Yönetici kendi kaydına karar veremez: panel hesabını çalışan satırına bağlamak

- **Durum:** **Kabul edildi (2026-11-07).** Kullanıcı §9'daki üç soruda önerileri seçti; sahip muafiyeti bildirildi, itiraz yok. **T148-0 uygulandı (2026-11-07); T148-1…T148-4 ve T148-6 M17-49…M17-51'de uygulandı (2026-12-12…2026-12-14) — §14.** Şart: **bağ ve engel, ilk saat basan yöneticiden önce çıkar** (§9 soru 1).
- **Tarih:** 2026-11-06 (kabul 2026-11-07) · **Backlog:** T148
- **İlgili:** ADR 0004 (Y-C) · ADR 0005 (Y-D) · ADR 0010 · ADR 0027 (K-1a) · ADR 0031 · ADR 0032 (G-O1) · ADR 0036 · CLAUDE.md §4.3, §4.5, §4.6, §5
- **Atıflar** `origin/m14-identity` `ffbf1808`'e göredir. **Ölçüldü** = geçici Postgres, goose 87, `tappa_app`, 2026-11-06. **Kod okundu** = çalıştırılmadı. **(incelemede)** = bulgu incelemeden geldi, atıfı doğrulandı, ölçülmedi.

## Özet

Bir yönetici bugün kendi işaretli kaydını onaylayabilir, kendi saat talebini onaylayabilir ve kendi saatini onaysız elle girebilir. Koruma üç yerde yazılı ama çalışmıyor: farklı tablolardan gelen iki id'yi karşılaştırıyor.

**Canlıda bugün yönetici yok.** Dört işletmenin dördünde bir sahip, sıfır yönetici var. Yani açık henüz kullanılamıyor, ama davet yüzeyi açık (`TAPPA_ADMIN_IDENTITY=on`) ve yönetici tek basışla doğar. Bu yüzden asıl soru *ne yapılacağı* kadar *ne zaman* yapılacağıdır; erteleme dürüst bir seçenektir.

**Öneri:**
1. Rules ekranındaki yanlış vaat düzeltildi (T148-0).
2. İlk saat basan yöneticiden önce, sahibin kurduğu bir bağ gelir: `employees.admin_user_id`.
3. Bağlı yönetici kendi kaydına karar veremez; kendi elle girişi işaretli yazılır ve başka yetkiliye düşer.
4. Bağlı sahip kendi kaydına karar verir, audit'e damgalanır.

Koruma yalnız **bağlı** hesapta çalışır. Bağ kurulmamışsa hiçbir şey değişmez.

## 1. Sorun

### 1.1 Koruma neden ölü

Kaydın sahibi `employees.id`, karar veren `admin_users.id`. Aynı kişide bile eşit değiller; aralarında sütun, FK ya da sorgu yok.

| Yer | Karşılaştırma | Bugün |
|---|---|---|
| `db/migrations/00005_create_transactions_audit_reviews.sql:354` | `NEW.reviewer_id = v_employee_id` | Tutmaz |
| `db/migrations/00068_create_punch_claims_and_their_decisions.sql:313` | `NEW.decided_by = v_employee` | Tutmaz (`:268-271` kendisi söyler) |
| `internal/domain/claim/decide.go:292` | `d.DecidedBy == c.EmployeeID` | Yalnız sahte satırla (`TestDecideDB_TheSelfDecisionCheckFiresOnlyOnAForgedIdentity`) |
| `internal/policy/guardrails.go:610-621` | `ReviewerID == SubjectEmployeeID` | Koşmaz; alanları yalnız bir sentetik yoklama doldurur (`internal/domain/tenant/rulebook.go:933`), panel motoru çağırmaz (`TestPanel_CallsThePolicyEngineNowhere`) |

Müşteriye görünen **Rules ekranı** T148-0'a kadar *"nobody approves their own record"* diyordu. LP-07 bunu public sayfalardan kaldırmış, panelde bırakmıştı. **M14 boşluğu kapatmadı:** ADR 0031 yalnız yönetici satırlarını bağlar (`:124`, *"Çalışan kimliği … etkilenmez"*).

### 1.2 Kim neyi yapabiliyor

| Yol | Rol kapısı | Yönetici kendi kaydına | Saate etkisi |
|---|---|---|---|
| İşaretli kayıt (`internal/handler/dashboard.go:186`) | Yok | **Ölçüldü: yazıldı** | Sayılır (`internal/domain/ledger/report.go:819-832`) |
| Saat talebi (`internal/handler/claimqueue.go:248`, `:56`) | Yok | Kod okundu: aynı boşluk | Manuel satır yazar (`decide.go:333-341`) |
| **Elle kayıt** (`dashboard.go:409`) | Yok | **Ölçüldü: `ok` yazıldı, onay yok** | Hemen sayılır (`db/queries/transactions.sql:473-489`) |
| Rapor düzeltmesi | Ayrı yol yok | Düzeltme yeni manuel satırdır (`internal/domain/manual/manual.go:89-112`) | Manuelle aynı |
| Dış API (`internal/handler/api/surface.go:192-197`) | Sahibin anahtarı | Saat yazan uç yok | Yok |

Yalnız onay yollarını kapatmak işe yaramaz: engellenen yönetici aynı saati elle yazar. Aynı vitrin argümanı §6'daki atlatma için de geçerlidir.

**Tehdit:** asıl tehdit ücreti ödeyen sahibe karşı kendi saatini şişiren yönetici. Sahibin kendi kaydında aldatılan biri yok.

### 1.3 Canlı sonuç (orkestratör ölçtü, 2026-11-06)

Sorgular `216e6533`'teki ADR §10'da; yalnız sayı döner.

| Ölçü | Sonuç |
|---|---|
| İşletme | 4 (Creekville'de kadro yok) |
| Sahip / yönetici | Her birinde 1 / 0 |
| Kadro | 2, 0, 8, 22 |
| Yetkiliyle aynı adresli çalışan / yalnız aynı adlı | 0 / 0 |
| Adrese göre öz-karar | 0 |
| `transaction_reviews` / `punch_claim_decisions` / manuel satır | 17 / 0 / 0 |
| Bekleyen işaretli / bunların yetkilinin kendi kaydı olanı | 3 / 0 |

KF ve KM'nin aynı kişiye ait olması bu ölçümden gelmez; kaynağı `db/migrations/00011_add_admin_resolution.sql:22-23`.

Sayılar çok küçük. **"0 öz-karar" davranış kanıtı değildir, yapısaldır:** yönetici yok, ve hiçbir yetkili adres ya da adla kadroda görünmüyor.

## 2. Piyasa ve sahip varsayılanı

Araştırma 2026-11-06.

| Ürün | Bulunan | Kaynağın gücü |
|---|---|---|
| [PayHero](https://support.payhero.co.nz/en/articles/11956580-timesheet-approval) | *"Team managers are not able to approve their own time"*; admin ya da üst yönetici onaylar | Sayfa okundu |
| [Tempo](https://help.tempo.io/kb/latest/can-i-approve-my-own-timesheet) | Onay izni olanlar *"cannot approve their own timesheets"*; başkası onaylar. Proje zaman çizelgesi ürünü | Sayfa okundu |
| [When I Work](https://help.wheniwork.com/articles/role-permissions-reference/) | Supervisor için kutucuk: *"Approve button for their own timesheet"*; üst roller için söz yok | Sayfa okundu |
| [Roubler](https://support.roubler.com/hc/en-us/articles/31309756452249-Prevention-of-Managers-Approving-own-Timesheets) | Varsayılan: yönetici kendi kaydını onaylayamaz; istisna izinle | 403, arama özeti |
| [Deputy](https://help.deputy.com/hc/en-au/articles/13841429485967-Approve-Timesheets-and-Export-Timesheets-Permissions) | Rol izni; izni yoksa [Approve yerine Update görür](https://help.deputy.com/hc/en-au/articles/4689553875471-Approving-timesheets) | 403, arama özeti |
| Homebase, ADP, Gusto | Yöneticinin kendi kaydı hakkında kaynak **bulamadım** | Yok |

**Okuma:** yönetici engeli için kaynak güçlü. "Üst yetkili serbest" için kaynak zayıf; bunu piyasaya dayandırmıyorum.

**Sahip varsayılanı, soru değil, bildirim:** bağlı sahip kendi kaydına karar verebilir. Gerekçe piyasa değil, **ikinci kişinin olmaması**: 4/4 işletme tek sahipli; düz yasak sahibin işaretli kaydını çözülemez bırakır (§4.6'nın lafzı korunur, işlevi bozulur). Damga, tek sahipte kendi kendini etiketlemedir: bağı kuran da etiketlenen de aynı kişi. Delil gerekçesi (§4.3) bu yüzden zayıftır; damga yalnız iki sahipli işletmede öteki sahibe bir şey söyler. **Bu muafiyet, ADR 0004 Y-C'nin kararını daraltır:** Rules metni T148-0'a kadar *"nobody"* diyordu, `open-questions.md:51` istisnasız yazar. Soru olarak sorulmaz, ama bildirilirken bu daralma açıkça söylenir.

## 3. Seçenekler

İlk soru *aynı kişiyi nasıl biliriz*. (`admin_users.employee_id` eledim: sıcak tablonun sütun düzeyi yetkilerini genişletir, bir yöneticiye tek satır bağlar. "Engel yok, yalnız damga" eledim: asıl tehdidi kapatmaz ve yine bağa muhtaçtır.)

| | **A′** `employees.admin_user_id` | **B** `employees.admin_identity_id` | **C** e-posta eşitliği | **Erteleme** (yalnız T148-0) |
|---|---|---|---|---|
| Kapatır | Bağlı yöneticinin üç yolu | Aynı + işletmeler arası tanıma (gereksiz: kayıt ve karar hep aynı tenant, ADR 0027 K-1a) | Aynı adreslileri | Hiçbirini; yalnız yanlış vaadi |
| Açık | Eşlenmemiş hesap, hesap paylaşımı, ikinci satır | Aynı + `identity_id` NULL satırlar | Adres boş ya da farklıysa açık. Aynı adres yalnız API (`internal/domain/tenant/staffapi.go:439`) ve çalışan davet e-postasında reddedilir (`internal/invite/email.go:447`); yönetici daveti (`internal/adminauth/admininvite.go:273`) ve panel eklemesi bakmaz. Canlıdaki 0, yönetici olmamasının sonucu | Hepsi, ilk yönetici gelince |
| §4.5 metni | Değişmez | **Değişir**: kullanıcı onayı + ADR 0031 | Değişmez | Değişmez |
| Veri | Sütun + bileşik FK; geçmiş satıra dokunmaz | Kapsamsız tabloya FK; kişi anahtarı çalışan tablosuna iner | Yok | Yok |
| Yanlış sonuç | Yanlış bağ (§8) | Yanlış bağ | Ortak posta kutusu | Yok |
| Maliyet | Orta | Yüksek | Düşük, ama zayıf kanıt | Çok düşük |

**Öneri A′.** C kapı olamaz: adres boş, farklı ya da ortak olabilir. Adres önerisi ise terfide değerlidir: kadrodaki Mia aynı adresle yönetici yapılabilir, ve o zaman Managers satırı sahibe bağ önerebilir. Karar yine sahibindir.

## 4. Önerilen karar

**Bağ.** `employees.admin_user_id uuid NULL`, bileşik FK `(admin_user_id, tenant_id) → admin_users (id, tenant_id)`, `ON DELETE RESTRICT`. Çapraz tenant bağı FK reddeder (ölçüldü). **Bağı iki ifade yazar:** sahibin bağ ifadesi (`a.mayInvite` kapısı, `internal/handler/admininvites.go:168`) ve eklemede taşıma (`CreateEmployee`, `db/queries/employees.sql:930`; §6). Ekleme her yöneticiye açıktır, ama taşıma yeni bağ yaratmaz, sahibin kurduğunu kopyalar. Tarama testi tam bu iki ifadeyi pinler. Bağ kurmak daraltır, K-26 zinciriyle askıda da geçer; çözmek durur (`internal/handler/adminmembers.go:31-36`). Definer ve sütun listesi önermiyorum: Tehdit 1'e karşı kazanç yok, §4.5'e yeni istisna olur.

**Onay ekranı.** İki tarafın adı ve adresi, ve *"bu bağ doğruysa bu kişi geçmişte N kez kendi kaydına karar vermiş"*. İki aktif satır aynı yöneticiye bağlanınca uyarı.

| Karar veren | Bağlı, kendi kaydı | Sonuç |
|---|---|---|
| Yönetici | İşaretli kayıt, saat talebi | **Red** (onay ve ret). Kayıt kuyrukta kalır; sahip ya da başka yönetici karar verir |
| Yönetici | Elle giriş | **`flag` yazılır** (soru 2), kuyruğa düşer |
| Sahip | Üç yol | **İzin**, `self_decided: true` audit `detail`'inde |
| Herhangi biri | Başkasının kaydı | Bugünkü gibi |
| Herhangi biri | **Bağsız hesap** | Bugünkü gibi; kalan riskin kendisi |

**Guardrail.** `sys:no-self-review` `sys:` sınıfında kalır (emsal `sys:policy-edit-owner-only`, ADR 0004:160-164), sayı 11 kalır. Yalnız karar yollarında koşar; `Match` bağlı yöneticiyi ve rolü okur, rol yoksa reddeder. `Context.SubjectEmployeeID` yeniden adlandırılır. Elle giriş guardrail değildir: alan kuralı + tetikleyici.

**Rules ekranı dürüstlüğü.** Kapatma düğmesi yok, ama bağsız hesapta guardrail ateşlemez ve bağ sahibin elindedir; `Make owner` da aynı sonucu verir (`dashboard.go:281`). Ekran *"bağlı hesap"* diye konuşur, *"nobody"* demez.

**Tetikleyiciler.** `tappa_check_transaction_review` ve `tappa_check_punch_claim_decision` değişir; `transactions`'a `BEFORE INSERT … WHEN (NEW.channel = 'manual')` eklenir: bağlı yönetici `ok` yazamaz, tap yolu bu tetikleyiciyi çalıştırmaz. `SECURITY INVOKER` açıkça yazılır (ölçüldü: `prosecdef=f`, `tappa_app` `role` okuyor). **TOCTOU:** READ COMMITTED altında rol ve bağ tek ifadede, çalışan satırına `FOR SHARE OF e`. Rol değişimiyle yarış açıkça kabul edilir: iki eylem de sahibin.

**Bağ izi.** İki tetikleyici eski ve yeni değeri `audit_log`'a yazar, `actor_id` NULL (ölçüldü: sütun nullable, `tappa_app` sütun düzeyi yazar, silemez): `AFTER UPDATE OF admin_user_id … WHEN (OLD.admin_user_id IS DISTINCT FROM NEW.admin_user_id)` ve `AFTER INSERT … WHEN (NEW.admin_user_id IS NOT NULL)`. Tek bir `INSERT OR UPDATE` olamaz: PostgreSQL `WHEN`'de `OLD`'u reddeder (ölçüldü, 17). Aktörlü satırı uygulama ayrıca yazar.

**Ret izi.** Kararın içinde reddedip audit yazmak çalışmaz: hata işlemi geri alır (`internal/db/tenant.go:74-76`; `RecordTx` aynı işlemde, `internal/domain/review/review.go:168-170`, `manual.go:281-283`). Geri almadan **sonra** kendi işleminde `audit.Record` (`internal/audit/audit.go:83`; emsal `internal/handler/employeeemail.go:43`). İki ret yolu aynı sonuca iner: alan kapısı ve tetikleyici. `detail`: `employee_id`, yön, `occurred_at`, yol. Not metni yok.

**İlk sürümde rapor etiketi yok (eski T148-5 çıktı).** Yalnız audit `detail`. "Kendi kaydı" rapor satırı ve CSV çıkarıldı: tek sahipte kendi kendini etiketler, yanlış bağda geçmişe haksız suçlama yazar, ve CSV'nin `entered_by` duvarıyla çelişir (`internal/handler/reportscsv.go:32-44`).

**Bekleyen kayıt görünür.** Kuyrukta kendi kaydında düğme yerine *"başka bir yetkili karar verecek"*. Panel ana sayfasına *"N kaydı siz karar vermelisiniz"* bandı öneriyorum. Bekleyen saat CSV'de *Hours awaiting a decision* satırındadır (`reportscsv.go:796`). Geç kalan elle düzeltmenin sınırı 90 gündür (`manual.go:218`). Maaş etkisi hukuki görüş değildir.

## 5. Güvence: neye karşı, neye karşı değil

ADR 0036'nın biçimiyle; "yetki değişmez" bir artı değildir.

| | **Tehdit 1:** `tappa_app` olarak keyfî SQL yürüten süreç | **Tehdit 2:** binary hatası (kapı unutulur) |
|---|---|---|
| Bağ | `UPDATE employees SET admin_user_id = NULL` yapabilir (tablo düzeyi `00003:105`) | İki yazan sqlc ifadesi tarama testiyle pinli (§4) |
| Rol | `UPDATE admin_users SET role='owner'` yapabilir (`00017:380`, ölçüldü) | Değişmez |
| Kimlik | `reviewer_id`, `entered_by` FK'siz, keyfî id yazar (ölçüldü) | Oturumdan gelir |
| Tetikleyici | **Engel değil** | **Engel:** doğru id ile unutulmuş kapıyı reddeder |
| İz | Bağ değişimi `audit_log`'da kalır, silemez. Rol değişimi izsiz | Tam |

Sonuç: bu tasarım iş kuralıdır ve hataya karşı kemerdir; ele geçirilmiş bir uygulama kimliğine karşı güvence değildir. Public metinde güvence diye yazılmaz.

## 6. Atlatma ve çaresi

**Üç POST (incelemede, kod okundu, ölçülmedi):** bağlı yönetici kendi satırını deaktive eder (deaktivasyon her yöneticiye açık: `employeeemail.go:25`, `dashboard.go:193`), aynı ad ve adresle yeni satır açar (`db/migrations/00037_add_external_refs_and_the_invite_queue.sql:103-105`, `IsAdministratorAddress` yalnız API), elle saat yazar (`transactions.sql:473-489`). Bağ eski satırda kalır.

**Y-D altında kabul edilmiş sayılamaz:** Y-D'nin M6-11 sinyalleri 2026-08-12'de düştü (`docs/plan/m6-dashboard.md:6604-6608`, `:6704`); `docs/plan/open-questions.md:52` bayat.

**Çare:**
- Yönetici kendi bağlı satırını deaktive edemez; sahip edebilir.
- Yönetici panelde bir yetkilinin adresiyle satır ekleyemez; farklı ya da boş adresle ekleyebilir.
- Sahibin kurduğu bağ, aynı adresle panelden açılan yeni satıra taşınır. Bu otomatik bağ değildir: yalnız kısıtlar. Aynı adreste birden çok pasif bağlı satır varsa en yeni `deactivated_at`'lı satırın bağı alınır, eşitlikte en büyük `id`.
- API taşımaz (`CreateEmployeeFromAPI`, `employees.sql:1153`): anahtarları yalnız sahip verir, yetkili adresi orada 422'dir. API'den yeniden açılan satır bağsız başlar; sahip bağlar.

Bağ yeniden işe alımı kendiliğinden kapsamaz: yeni satır (ADR 0010:191) farklı ya da boş adresle bağsız başlar. **Yönetici farklı ya da boş adresle yeni satır ekleyebilir; bu kalan risktir.** Hareket izli olur, kapanmaz.

## 7. Kırmızı çizgiler ve kişisel veri

- **§4.1, §4.2:** biyometri ve GPS yok.
- **§4.3:** `transactions`, `transaction_reviews`, `punch_claim_decisions` satırları ve sütunları değişmez.
- **§4.5:** metin değişmez; tenant içi, definer yok.
- **§4.6:** tap kaydı kuyrukta kalır; elle beyan kaybolmaz (soru 2).
- **§5:** tablo ve `tap.Decide` değişmez. "Manuel kayıt" maddesine bir cümle: kullanıcı onayı gerekir.
- **GDPR (hukuki görüş değil):** yeni veri kategorisi yok, kullanıcıdan alan toplanmaz. Yeni olan tek şey iki kaydın aynı kişi olduğu olgusu. Yalnız o işletmenin panelinde; operatör, holding, akış rolleri sütunu okuyamaz (ölçüldü). Q13 anonimleştirmesinde bağ NULL'lanır (`open-questions.md:92`'ye not). Gizlilik metni kontrol edilmedi.

## 8. Kalan risk

- **Eşlenmemiş hesap, en büyüğü.** Sahip bağ kurmazsa koruma o hesapta yok.
- **Yanlış bağ.** Gerçek satır korumasız kalır, yanlış kişi engellenir. Onay ekranı azaltır, kapatmaz.
- **İki yöneticinin birbirini onaylaması.** Kapatılmaz; audit görür.
- **Farklı ya da boş adresle ikinci satır** (§6). **Hesap paylaşımı:** hiçbir seçenek kapatmaz.
- **Mekân ağı (incelemede, kod okundu, ölçülmedi):** `saveVenue`'da rol kapısı yok (`internal/handler/locationactions.go:109`). Yönetici kendi IP'sini ekler, fotoğraflanmış QR'la evden `ok` alır. Ayrı karar; T148'i bloke etmez.
- **Yokluktaki sahip.** Başka yetkili yoksa yöneticinin işaretli saati sahip bakana dek saate girmez.
- **`reviewer_id` ve `entered_by` FK'siz** (`00006_create_admin_users.sql:217-223`, ölçüldü): ayrı backlog adayı.

## 9. Kullanıcı kararları (2026-11-07)

Kararlar: **1 (a), 2 (a), 3 (a).** Sahip muafiyeti (§2) bildirildi, itiraz yok. Aşağıda sorular, sorulduğu haliyle durur.

**1. Koruma ne zaman çıksın?** Yanına: yakında saat basan bir vardiya müdürü atanacak mı? Takip davet formundaki uyarıya ve bu cevaba dayanır: "ilk saat basan yöneticiden önce" tarihini tutan mekanik bir kapı yok; bu (a) için de geçerli.
- **(a) Seçildi.** Metin düzeltmesi hemen; bağ ve engel ilk saat basan yöneticiden önce.
- (b) Hepsi hemen. Canlıda korunacak kimse yokken iş yapılır.
- (c) Talep gelene dek yalnız metin. En ucuz; yönetici tek basışla doğar.

**2. Yönetici kendi saatini elle girince ne olsun?**
- **(a) Seçildi.** İşaretli yazılsın, başka yetkiliye düşsün. Beyan kaybolmaz, §4.6 ile aynı desen. Ölçüldü, **yalnız okuma tarafı ve tek şekil** (`ok` giriş + elle konmuş `flag` `manual` çıkış): kuyrukta görünür; beklerken 8 sa *awaiting*, onayda 8 sa *worked*, retle 8 sa *refused*. Yazma yolu yok: bugün `flag` yazan ifade yok (`internal/domain/manual/manual.go:45-48`); T148-3'ün işi. Bu seçeneği üstün kılan hiç dokunulmamış vardiya **ölçülmedi** (§12). Akışa düşmez (`TestPunches_NoManualNoRejected`). `db/queries/transactions.sql:399-408`'in iki gerekçesi var: ilki (*onaylayacak kişi yazanın kendisi*) burada geçersiz, çünkü tetikleyici yazanı reddeder ve son sahip düşürülemez (`internal/adminauth/membership.go:249-251`). İkincisi (Q18: toplam onaya kadar eksik kalır) **durur**: bağlı yönetici için bilerek kabul edilen bedel.
- (b) Reddedilsin. Dürüst cümleyle: saat talebi yalnız dokunuşun eksik yarısı içindir (`internal/domain/claim/claim.go:1-4`), kart sonuç ekranında çıkar, iki gösterim (`internal/domain/claim/offer.go:26-32`), kayıt başına bir hak, ret kesin (`00068:114-115`); hiç dokunulmamış vardiya, yanlış saat, reddedilmiş talep kapsam dışı; canlıda hiç karar üretmedi.
- (c) Serbest, yalnız görünür. Diğer iki kapının anlamı kalmaz.

**3. Bağ nasıl kurulsun?**
- **(a) Çalışan satırında "Invite as manager" davet formunu önceden doldurur; kabulden sonra satır bağlanana kadar Managers'ta "bağlı değil" görünür; kapatma cevabı yok; otomatik bağ yok. Seçildi.** Bağı sahip kabulden sonra ayrıca kurar. Kadroda olmayan yönetici hep "bağlı değil" görünür: NULL bağ "cevap yok" ile "kadroda değil"i ayıramaz, bu bedel kabul edilir.
- (b) Yalnız Managers sayfası. En sade, en çok unutulan.
- (c) Bağ davete taşınır, davet formunda zorunlu cevap. En güçlüsü; ama `admin_invites`'ta çalışan sütunu yok (`db/migrations/00077_invite_administrators.sql:139-155`), sütun ve kabul fonksiyonu M14 matrisine dokunur ve §7'deki "definer yok" düşer.

(a)'da davet çalışan id'si **taşımaz**. Ad çakışmaz: "Make manager" bugün sahibi yöneticiye indiren düğmedir (`internal/handler/dashboard.go:422`, `web/templates/pages/admininvites.templ:149`).

## 10. Plan

Yalnız genişletme. Migration Job rollout'tan önce koşar (ADR 0031 §2); bütün bağlar NULL iken davranış bugünküyle aynıdır. **İki deploy yeter:** T148-1, sonra T148-2/3/4. Geri dönüş: bağlar varken T148-3 öncesine dönülürse elle giriş 500 verir (`manual.go:831-838`, site kolu `:888-891`).

| Kart | İş | Test |
|---|---|---|
| **T148-0** | Karardan bağımsız, ayrı dalda, migration yok. Rules metni + davet formu cümlesi (§11) | Çizim testi: motor cümlesi ve iki etiket bu guardrail'de yok |
| **T148-1** | Sıcak tablo başına ayrı dosya, ifade başına `lock_timeout`, FK `NOT VALID` ve `VALIDATE` ayrı işlemlerde, `CONCURRENTLY` indeks (`00070` deseni), bağ izinin iki tetikleyicisi, üç karar tetikleyicisi, `EXECUTE` yalnız sahipte (`00061`), Down dolu | Gerçek Postgres, `tappa_app`: üç yol × iki rol × bağlı/bağsız, onay ve ret ayrı; RLS (filtresiz); çapraz FK; tap kanalı tetiklemez; bağ izi; `internal/db/triggerexecute_test.go:142-145` güncellenir |
| **T148-2** | Guardrail: alan adı, rol, fail-closed | Tablo: yönetici/kendi, sahip/kendi, rol yok, farklı kişi, bağ yok; `TestGuardrails_SelfReviewOnlyWhenSamePerson`, `TestGuardrailGuards_ReCheckedWhenTheShippedSetChanges` güncellenir |
| **T148-3** | `review`, `claim`, `manual`: bağı oku, karar; ret izi; `self_decided`; **`flag` yazıcıları** (soru 2 (a) ise): `InsertManualTransaction`, `InsertManualTransactionAtAnchor`, `InsertManualSiteTransaction`; `manual.go:45-48` yorumu güncellenir; **hata eşleme** (claim tetikleyicisinin yeni mesajı `ErrRefused`'a düşer: `decide.go:393-396`; manuelde eşleme yok, 500: `manual.go:831-838`, `:888-891`; ayrı cümleler `internal/handler/review.go:475-482`, `claimqueue.go:479-481`) | Ret izi **iki yolda**: alan kapısı ve tetikleyici; kayıt yazılmaz, tek audit satırı; §12'deki `flag` şekilleri; `TestDecideDB_TheSelfDecisionCheckFiresOnlyOnAForgedIdentity` gerçek bağa çevrilir |
| **T148-4** | Bağ ekranı (soru 3), onay ekranı, §6 çareleri, band. Taşımanın `deactivated_at` sıralaması `NULLS LAST`. "Bağlı değil" **aktif** satır üzerinden hesaplanır: yalnız pasif satıra bağlı yönetici bağlı görünmez. "Invite as manager" yalnız `mayInvite`'e çizilir; URL adres taşımaz: çalışan id'si gider, ad ve adresi sunucu okur. skill `tappa-brand` | Gerçek HTTP: sahip kapısı, 403 + iz, üç POST'un bağlı yöneticide kapanması, askıda bağ kurma; taşıma, seçim kuralı, API'nin taşımaması; iki yazıcı tarama testi |
| **T148-6** | CLAUDE.md §5 (onaylı metin), ADR 0004 ve 0032 notları, ADR 0031 `:124` notu, `docs/plan/m3-policy-motoru.md:331`, `:355`, `open-questions.md:51`, `:52`, `:92`, kod yorumları, T148 kapanışı. *"Nobody can decide"* yasağı kalır. Koruma çıkınca doğrulanır: `web/templates/pages/securityview.go:657` *"of the eleven guardrails"* ve `web/templates/pages/productview.go:370` *"cannot be switched off"*; bugün self-review vaadi vermiyorlar, ama *eleven* planlı basamağı sayıyor | `TestEveryNamedTestExists`, `TestSecurityPage_SaysNoneOfTheRefusedPhrasings` |

**Kabul kriterleri**
1. Bağlı yönetici iki karar yolunda reddedilir, elle girişi `flag` olur: alan katmanı ve o atlanınca tetikleyici.
2. Bağlı sahip üç yolda geçer; audit `detail`'inde `self_decided: true`.
3. Bağsız hesabın davranışı bugünküyle aynıdır.
4. Bağı yalnız iki pinli ifade yazar (sahibin ifadesi, eklemede taşıma); her değişim veritabanı izi bırakır.
5. Reddedilen deneme, kayıt yazılmadan tek audit satırı bırakır.
6. Rules cümlesi davranışla aynıdır: `Match`'i bağlı yönetici, bağlı sahip ve bağsız hesapla koşan pin testine bağlanır.
7. `tap.Decide` testleri (`TestDecide_DirectionNilForNonRecordVerdicts` ve ailesi), `TestEndpointState_NeverPaysAVerdictItDoesNotKNOW`, `TestPanel_CallsThePolicyEngineNowhere`, tap ve sonuç ekranları değişmez.

## 11. T148-0 (uygulandı, 2026-11-07)

Migration yok. Tap, sonuç ve aktivasyon ekranına dokunulmadı. Satırlar uygulanmış hale göredir.

- **Planlı basamak:** `internal/domain/tenant/rulebook.go` `guardrailRules` ve `guardrailWhen` metinleri, `guardrailStage` (`tenant.Guardrail.Stage`). T148-2 ve T148-3 guardrail'i koşturunca girdi ve metinler kalkar.
- **When:** *Planned: a manager decides their own record*
- **Rule:** *Not enforced yet. Taptime does not yet know which manager login belongs to which employee, so someone who is both can decide their own flagged record or type their own hours. Each decision is recorded with who made it.*
- **Çizilmez** (`web/templates/pages/policies.templ`, `g.Stage == ""` kapıları): bu basamakta sonuç etiketi, *Cannot be switched off* ve motor cümlesi. `internal/policy/guardrails.go`'daki Reason değişmedi: yalnız motor cümlesinde çizilirdi.
- **Sayfa girişi**, *"each of them is a promise"*den sonra tek cümle: *The last one below is still planned: it is not enforced yet, so it is not yet one of these promises.*
- **Panel özeti** (`internal/handler/policies.go`): yalnız `Stage == ""` olanları sayar: *10 guarantees · 1 planned · …*. İlk sürüm 11 diyordu ve giriş cümlesini yalanlıyordu. `tenant.Guardrail` sayısı 11 kalır.
- **Managers davet formu** (`web/templates/pages/admininvites.templ`, `managersInviteForm`), `md:basis-full` ile tek cümle: *A manager can currently decide their own flagged record and type their own hours.*
- **Pinler:** T148-0'ın dört pini T148-6'da (M17-51) planlı basamakla birlikte kalktı; yerlerine geçenler §14'tedir.

## 12. Ölçülmedi

Atlatma zinciri ve mekân ağı (kod okundu) · `punch_claim_decisions` tetikleyicisinin yeni hali · **`flag` + `manual`:** giriş satırı, hiç dokunulmamış vardiya (giriş + çıkış manuel; soru 2 (a)'yı üstün kılan durum), `CorrectionsOnlyShorten` düzeltme şekli (`manual.go:89-112`), yazma yolu, peer mekânı kolu · `ALTER`'ların canlı kilit süresi · guardrail değişikliği ve ekranlar · When I Work üst rolleri, Homebase, ADP, Gusto.

Prototip (geçici DB, depoya girmedi): bağlı yönetici onay, ret ve kendi manueli reddedildi; sahip üçünde geçti; bağsız hesap geçti; yöneticinin başkasına kararı geçti. Tetikleyicide `flag`'e izin veren kol (soru 2'nin önerisi) denenmedi: prototip o manueli düz reddediyordu. Tek şekilli `flag` + `manual` çıkışı gerçek `ledger.Reader` ile okundu (satır doğrudan yazıldı); deneme testi silindi.

## 13. Not — M17'nin kullanıcı kararları (2026-12-09)

Bu not gövdeyi değiştirmez. Kararlar [ADR 0052](0052-ik-modulu.md)'nin kabul notundadır; uygulaması plan
[m17-ik.md](../plan/m17-ik.md) M17-49…M17-51'dedir (T148-1…T148-4/6 oraya taşındı).

- **§9 soru 2 (a)'nın holding alt kümesinde daha sıkı bir sapma — kullanıcı onaylı.** Panel hesabı kendi çalışan satırına bağlı
  bir **merkez yöneticisi** (`role = 'manager'`), bir holding ortağının mekânında (`site_*` dolu satır) kendi manuel kaydını
  **giremez**; o kaydı sahip ya da başka bir merkez yöneticisi girer. Bağlı **sahibi** kapsamaz (kullanıcının sorusu merkez
  yöneticisini sordu): sahibin kendi eş mekân kaydı §4 gereği `ok` doğar ve `self_decided: true` taşır. Gerekçe: bekleyen bir holding manuel satırının kararı sahanın `site_punches`'ına yansır
  (`00112:404-408`); bu yolla holding'e hiçbir şey sızmaz ve ADR 0027'ye dokunulmaz. Kendi işletmesinde soru 2 (a) **aynen**
  uygulanır: öz manuel giriş `flag` doğar. Holding'de beklemeye gönderme de yoktur (türetme, ADR 0052 Ç2). Ret iki katmandadır:
  alan kapısı ve manuel tetikleyici (M17-49, M17-50).
- **Sahibin kendi yazdığı manuel `flag`'e kararı — kullanıcı kararı, dar.** M17'nin dört göz kuralı (manuel `flag`'e onu yazan
  karar veremez) tek bir istisna tanır: karar veren sahiptir ve karar anında kayda karar verebilecek **başka uygun onaylayıcı
  yoktur** (yazandan başka aktif sahip ya da kipi `all` olan aktif yönetici). Kullanıcıya sorulan durum budur: kişi
  yöneticiyken kaydı girdi, sonra işletmenin tek onaylayıcısı kaldı. Başka uygun onaylayıcı varsa dört göz aynen geçerlidir.
  Audit `detail`'i `self_reviewed_own_entry: true` taşır; bu, §4'ün tablosundaki (`:111`) `self_decided` damgasından ayrı bir
  damgadır. Gerekçe §2'nin sahip varsayılanıyla aynıdır (M17-50).
- **Şube kapsamlı yönetici talebi onaylayamaz** (ADR 0052 açık konu 17 → (a)). Yalnız reddeder ya da merkeze bırakır; öz-karar
  kuralı bunun üstünde aynen durur.
- Kalıbın M17'deki genişlemesini (manuel onay, kanal ayrımı, iptal, kişi düzeyinde iş günü yazması, izin kararı, öz-kart
  alanları) anlatan not M17-51'de yazılır.
- **M17-49 (2026-12-12): T148-1 ve T148-2 uygulandı** — migration 00129–00133 ve `sys:no-self-review`'ın alan adı ile rolü. Bu not
  gövdeyi değiştirmez; uygulamanın kararları ADR 0052'nin *"M17-49 uygulama notu"*ndadır. Tek sapma: `self_decided` damgası §10'un
  T148-3 satırındaki gibi alan katmanındadır (M17-50), tetikleyicide değil. Öz-kart alanlarına `standard_hours_per_day` kullanıcı
  kararıyla (2026-12-12) eklendi (ADR 0052 notu madde 4) — kalıbın kapsamıdır, bu ADR'den sapma değil. "Bağı çöz → karar ver → yeniden
  bağla" dizisi §5'in kabul edilmiş bedeli olarak kalır (ADR 0052 notu madde 8).
- **M17-50 (2026-12-13): T148-3 uygulandı** — migration 00134, `internal/domain/manual`'ın saf `VerdictFor`'u, inceleme ve talep
  kararının alan kapıları; kararlar ADR 0052'nin *"M17-50 uygulama notu"*ndadır. §10'un T148-3 satırı `InsertManualSiteTransaction`'ı
  bir `flag` yazıcısı sayıyordu; M17'de bu ifade **geçersizdir**: holding'de *"beklemeye gönder"* yoktur, eş mekân manuel satırı her
  zaman `ok` doğar (sahip ya da merkez yazar) ve `flag` eş mekân satırını M17-49'un manuel tetikleyicisi reddeder
  (`manual_record_site_pending`). Bağlı merkez yöneticisinin eş mekândaki kendi kaydı (yukarıdaki ilk madde) alan kapısında ve
  tetikleyicide reddedilir; ret izi bırakır.

## 14. Not — T148-4 ve T148-6 uygulandı; kalıbın M17'deki genişlemesi (2026-12-14, M17-51)

Bu not gövdeyi değiştirmez. Holding öz-kaydı sapması (#6 → (a)) §13'ün ilk maddesindedir; burada tekrarlanmaz.

**T148-4 — bağ ekranı (§9 soru 3 (a)).**
- Bağı yalnız sahip kurar ve çözer. Managers sayfasında her üyenin altında *"Linked to …"* ya da *"Not linked"* yazar,
  `?view=not-linked` bağlı olmayanları listeler. *"Bağlı değil"* **aktif** satır üzerinden hesaplanır: yalnız pasif satıra bağlı
  giriş bağlı görünmez. Seçim ekranı (`/admin/account/managers/link?member=…`) adayları listeler. Onay ekranı iki tarafın adını ve
  adresini, satırın başka girişe bağlıysa onu ve *"bu bağ doğruysa N kez kendi kaydına karar vermiş"* sayısını gösterir. Sayım,
  kişinin kayıtlarına bu girişin verdiği inceleme kararları ile talep kararlarıdır. Kayıt *"Yes, this employee is this person"*
  işaretiyle yazılır. Matrisin `manager.link` eylemi yalnız sahibe açıktır (`internal/permission`); kapsamlı ya da merkez
  yönetici 403 alır ve her ret bir `employee.manager_link_refused` satırı bırakır.
- *"Invite as manager"* çalışan kartında yalnız bağ kurabilen sahibe çizilir: `mayInvite` ve matris. URL yalnız çalışan id'sini
  taşır; formu sunucu satırın adı ve adresiyle doldurur.
- **Askı (ADR 0025):** bağ kurmak yöneticinin kendi kararını **daraltır**, bu yüzden askıda açık yazmalar grubundadır (K-26'nın
  savunma gerekçesi). Bağı çözmek genişletir ve askıda reddedilir.
- **Bağ basışı bağ taşımaz** (denetimin 1. ve 2. turu): `Link` yalnız bağsız satırı bağlar ve hiçbir zaman NULL yazmaz (sıfır uuid `ErrUnknownMember`; çözme ayrı `Unlink` yöntemidir, askıda kapalı rotadan); başka girişe bağlı satırda
  `ErrRowAlreadyLinked` (`problem=link-linked`) döner. Değiştirmek = önce çöz, sonra bağla. Onay ekranı böyle bir satırda bağ
  düğmesini çizmez; *"X is linked to this employee. Unlink them first"* cümlesini ve X'in çözme düğmesini çizer. Hedef bu işletmenin
  **aktif** üyeliğidir: devre dışı giriş seçim, onay ve basışta `ErrUnknownMember` alır. Gerekçe: askıda açık rotadan yapılan
  "yeniden bağla" eski bağı çözüyordu (ADR 0025'in M17-51 notu).
- **§6 çareleri:**
  - Bağlı ve sahip olmayan yönetici kendi bağlı satırını deaktive edemez (`problem=own-linked-row` ve ret satırı); sahip edebilir.
  - Sahip olmayan bir yönetici, bu işletmenin bir panel girişinin adresiyle satır ekleyemez (formda cümle ve ret satırı); sahip
    ekleyebilir.
  - Panelin eklemesinde (`CreateEmployee`) taşıma: aynı adresli pasif ve bağlı satırların en yeni `deactivated_at`'lısının bağı
    alınır (`NULLS LAST`); eşitlikte en büyük `id`. API taşımaz (`CreateEmployeeFromAPI`).
- **Band:** The Pass'te karar yetkisi olan okuyucuya *"N records you must decide"* çizilir. N, başka bir yönetici girişine bağlı
  kişilerin bekleyen kayıtları ile talepleridir.
- **Yazarlar:** bağı yalnız iki pinli ifade yazar: `SetEmployeeManagerLink` (sahibin ifadesi) ve `CreateEmployee` (taşıma). Pin
  testi `TestManagerLink_TheTwoWritersAreTheOnlyOnes`'tır. Bağ yazarı işlemin ilk ifadesinde `Actor.Mark`'ı çağırır. Sonra
  çalışan satırını kilitler (`FOR NO KEY UPDATE`); sahip satırlarını kilitlemez. Bu, ADR 0052 M17-50 notu (c)'nin sırasıdır:
  önce `employees`, sonra sahipler.
- **DB kemeri (migration 00135, M17-49'un önerisi):** tek INVOKER fonksiyon, iki tetikleyici. Kaynak işareti (`api`,
  `migration`) her iki kolda önce reddedilir.
  - `BEFORE UPDATE OF admin_user_id` (`WHEN` değer değişiyorsa): işaret `resolve_admin_owners_by_tenant(NEW.tenant_id)`
    kümesinde değilse `23514` `manager_link_needs_an_owner`.
  - `BEFORE INSERT` (`WHEN NEW.admin_user_id IS NOT NULL`, denetimin 1. turu): bağlı doğan satır ya **taşımadır** — DB taşımayı
    `CreateEmployee`'nin kuralıyla kendisi hesaplar (aynı işletme, aynı adres, pasif ve bağlı satırların
    `deactivated_at DESC NULLS LAST, id DESC` ilki) ve `NEW.admin_user_id` ona eşitse kabul eder, aktör kim olursa olsun — ya da
    oturum alabilen bir sahibin işidir. Başka her bağlı doğum aynı kısıtla reddedilir. Taşıma okuması kilit almaz (M17-50 notu
    (c)'nin sırası korunur). Adres `OPERATOR(public.=)` ile citext olarak karşılaştırılır: fonksiyonun `search_path`'i
    `pg_catalog` olduğundan çıplak `=` büyük/küçük harfe duyarlı `text = text`'e düşüyordu ve yöneticinin eklemesi, yalnız
    harfleri farklı bir adreste reddediliyordu (2. turda ölçüldü). İki taşımanın uyumu davranışla sabittir: taşıma vakaları
    sahip **ve** yönetici aktörüyle koşar (`TestManagerLinkDB_TheCarryFollowsTheNewestDeactivatedRow`). Uyuşmazlık olursa
    panel 500 değil cümle gösterir (`ErrBornLinkRefused`).
  - `tappa_app`'ın `COPY FROM`'u tetikleyiciye hiç ulaşmaz: RLS onu `0A000` ile reddeder (ölçüldü).
  - Bakım yolu `deploy/README.md`'dedir (*"M17-51"*). Pin testleri: `TestManagerLinkOwner00135_OnlyAnOwnerWhoCanSignInChangesALink`,
    `TestManagerLinkOwner00135_ARowBornLinkedIsTheCarryOrAnOwners`, `TestManagerLinkOwner00135_OnlyAChangedLinkEntersIt`; yarış:
    `TestManagerLinkOwner00135_ALinkRacesAManagersDecision` (iki sırada da 40P01 yok; iki sonucu sabitler, sırayı değil) ve
    kilit sırası: `TestManagerLinkDB_ADecisionHoldingThePersonDoesNotDeadlockTheLink`. Gerçek `Link` aktörü işaretledikten
    hemen sonra, **hiçbir kilitten önce** durdurulur (`Staff.afterLinkMarked`, `beforeBudget` gibi bir test penceresi). Bu
    pencerede sahibin oturumu kişinin satırını FOR SHARE tutar; bağ onun arkasında bloke olunca (`pg_blocking_pids`) aynı
    oturum sahibin kendi manuel `flag` kararını yazar (00134'ün istisnası, sahipler FOR SHARE). Kanıtladığı: bağın çalışan
    satırından **önce** aldığı kilitler arasında sahip satırı yoktur. Sahip satırlarını çalışan satırından önce kilitleyen
    mutasyon (FOR NO KEY UPDATE ya da FOR UPDATE; kanca yerinde) 40P01 verir. Çalışan satırından sonraki kilitleri bu test
    ölçmez; bugün o noktadan sonra bağ yazarı, yazmanın FK denetiminin hedef `admin_users` satırına aldığı `FOR KEY SHARE` dışında kilit almaz.
- **Tarama bir sözcük ağıdır** (denetimin 1. turu): `employees`'e yazan her ifade (UPDATE, INSERT, MERGE, COPY; her takma ad,
  tırnak, şema, `ON CONFLICT`, veri değiştiren CTE) `admin_user_id`'yi anıyorsa iki yazardan biri ya da elle dosyalanmış bir
  okuyucu (`mloLinkReaders`, bugün boş) olmak zorundadır. Sütun listesiz her `INSERT INTO employees` reddedilir. 2. tur:
  ifade yorumları (`--`, iç içe `/* */`) dizgi değişmezlerine dokunmadan boşlukla değiştirilerek okunur; tırnaklı tablo
  boşluksuz da yakalanır; `U&"` (Unicode kaçışlı ad) her ifadede reddedilir. Üretim Go dizgileri daha sert ağdan geçer:
  `employees`'e yazan (UPDATE/INSERT/MERGE/COPY/DELETE) **her** dizgi elle dosyalanmış olmalıdır (`mloGoEmployeeWriters`,
  bugün boş) — sütun adı ayrı bir değişmezde olsa da (`Sprintf`).
- **Gerçek HTTP pinleri:** `TestManagerLinkDB_TheOwnerLinksFromTheConfirmationAndUnlinks`,
  `TestManagerLinkDB_AManagerIs403AndLeavesATrail`, `TestManagerLinkDB_TheThreePressesAreClosedForALinkedManager`,
  `TestManagerLinkDB_WhileSuspendedLinkingPassesAndUnlinkingIsStopped`, `TestManagerLinkDB_InviteAsManagerAndTheBand`,
  `TestManagerLinkDB_ADisabledLoginCannotBeTheTarget`, `TestManagerLinkDB_TheConfirmationCountsTheSelfDecisions` (N=2 ve iz
  satırının `self_decisions`'ı), `TestManagerLinkDB_TheConfirmationsWarnings`, `TestManagerLinkDB_TheInvitationGateRefusesTheLinkToo`.
  Taşıma ve API: `TestManagerLinkDB_TheCarryFollowsTheNewestDeactivatedRow`, `TestManagerLinkDB_TheAPIDoesNotCarry`.

**T148-6 — kapanış.**
- Rules ekranının planlı basamağı kalktı: `tenant.Guardrail.Stage`, `GuardrailPlanned` ve giriş cümlesi silindi. Her basamak artık
  sonuç etiketini, *Cannot be switched off*'u ve motor cümlesini çizer. Panel özeti bütün guardrail'leri sayar.
- `sys:no-self-review`'ın cümlesi motorun yaptığını söyler: bağlı yönetici kendi kaydına ve talebine karar veremez, bağlanmamış
  giriş kapsanmaz, sahip kendisininkine karar verebilir ve iz bunu söyler. Davet formunun cümlesi:
  *"Until you link a manager's sign-in to their employee record, they can decide their own flagged records."*
- **Pinler:**
  - `TestRulesScreen_TheSelfReviewSentenceIsWhatMatchDoes`: `Match`'i bağlı yönetici, bağlı sahip ve bağsız hesapla koşar
    (§10 kriter 6).
  - `TestRulesScreen_EveryRungDrawsItsPromiseAndNoneIsPlanned`.
  - `TestManagersForm_TheLinkSentenceIsInTheFormAndNowhereElse`.
- *"Nobody can decide"* yasağı kalır. Güvenlik sayfası `sys:no-self-review`'ı anlatmaz (§5). CLAUDE.md §5 bu kartta
  değişmedi: metni M17-50'de kullanıcı onayıyla yazıldı.
- T148 kapandı.

**Kalıbın M17'deki genişlemesi** (ADR 0052; uygulayan kart parantez içinde). Her yerde iki katman vardır: alan kapısı ve DB
tetikleyicisi (§4). Sahibin kendisininki `self_decided` ile damgalanır.
1. **Manuel onay ve beklemeye gönderme** (M17-50, uygulandı): onay yetkisi olmayanın ve *"beklemeye gönder"*in satırı `flag`
   doğar. Bağlı yöneticinin kendi elle girişi de `flag` doğar.
2. **Kanal ayrımı ve dört göz** (M17-49, M17-50, uygulandı): manuel `flag`'e onu yazan karar veremez. Sahibin
   `self_reviewed_own_entry` istisnası yalnız başka uygun onaylayıcı yokken geçerlidir (kullanıcı kararı 2026-12-09, #24; §13).
3. **Talep kararı** (M17-50, uygulandı): şube kapsamlı yönetici talebi onaylamaz; yalnız reddeder ya da merkeze bırakır (#7 →
   (a), kullanıcı kararı 2026-12-09).
4. **İptal** (M17-29, kartında, uygulanmadı): bağlı yönetici kendi kaydını iptal edemez.
5. **Kişi düzeyinde iş günü yazması** (M17-28, kartında, uygulanmadı): bağlı yönetici kendi satırına geçmiş ya da istisna yazamaz.
   Kendi `employees.day_cutoff`'u bugün öz-kart kemerindedir (M17-49).
6. **İzin kararı** (M17-22, kartında, uygulanmadı): bağlı yönetici kendi iznine karar veremez.
7. **Kendi kart alanları** (M17-05, M17-06, M17-28; kemer M17-49, uygulandı): bağlı yönetici şu alanları yazamaz:
   - `fixed_hours`;
   - `standard_hours_per_day` (kullanıcı kararı 2026-12-12);
   - ödeme tipi dönemleri;
   - istihdam tipi;
   - kayıt durumu;
   - `hire_date`, `termination_date`;
   - kendi `employees.day_cutoff`'u.

   Gerekçe: bunlar fazla mesaiyi, uygunluğu, izin gününün değerini ya da geçmişin yeniden kovalanmasını değiştirir.

**Kalan risk** (§8 aynen; ölçülmedi, kod okundu):
- Bağın NULL olması *"cevap yok"* ile *"kadroda değil"*i ayıramaz.
- Yönetici farklı ya da boş adresle ikinci bir satır ekleyebilir.
- *"Bağı çöz, karar ver, yeniden bağla"* dizisi §5'in bedelidir. M17-51'de bağı yalnız sahip çözer, yani dizi yalnız sahibin
  elindedir.

## 15. Not — §10'un kabul kriterleri Faz A kapanışında (2026-12-19, M17-11)

Bu not gövdeyi değiştirmez. §10'un yedi kabul kriteri M17-49 (`4c072d96`), M17-50 (`b2473ed8`) ve M17-51 (`54a2a025`) ile eşlendi.
Eşleme ve test adları [m17-ik.md](../plan/m17-ik.md) → *M17-11 → Kapanış*, madde 5'tedir. Bütün adlar kodda bulundu. Yeşil
oldukları Faz A'nın tek büyük CI koşusundan okunur (kriter 7). T148 backlog'da 2026-12-14'ten beri kapalı.

**§10'un geri dönüş cümlesi Faz A'da genişledi.** Bağlar varken önceki binary'ye dönülürse yalnız elle giriş 500 vermez.
- Bağlı satırın arşivi (00137) ve kişi düzeyinde `day_cutoff`'u (00132) 42501 ile reddedilir.
- *Make owner* (00126) her işletmede reddedilir.
- Eski binary bağı taşımaz: geri alma süresince yeniden eklenen bağlı yöneticinin satırı bağsız doğar (00135).

Hepsi kapalı başarısızlıktır, yani sızıntı değildir. Ayrıntı: `deploy/README.md` → *"M17-11 — Faz A"*.

## 16. Not — Q13-S4: işletme silicisinin adlı kaynağı, onaylanmış talebe bağlı (2026-12-27, kullanıcı kararı U3)

Bu not gövdeyi değiştirmez. Kullanıcı U3'ü 2026-12-26'da *"önerildiği gibi"* onayladı: dar ve talebe bağlı.

**Sorun.** Bağlı bir çalışan satırının (`employees.admin_user_id`, 00129) arşivini bugün üç yazar yapabilir: doğrulanmış panel aktörü
(`adminauth.Actor.Mark`), `/v1` yazma koşucusunun `'api'` kaynağı ve migration'lar (`'migration'`). İşletme silicisinin (Q13-S5,
M16-61'in envanteri, ADR 0051 §2.9 madde 9) aktörü yoktur, ama bağlı satırları da arşivlemek zorundadır. Bu satırlar
`status → 'deactivated'` olur, kişisel sütunları boşaltılır.

**Karar.** `'api'` ve `'migration'`'dan sonra üçüncü adlı kaynak `'erasure'`'dır. Ürün kodunda kaynak işaretinin ikinci yazarıdır.
- **Tek yazar.** `internal/domain/tenant/erasuresource.go` → `MarkErasureSource(ctx, tx, requestID)` kaynağı kurar. Yalnız talep
  id'si alır. Talep işlemin tenant bağlamında okunur, `FOR UPDATE` ile kilitlenir, onaylanmış ve ne tamamlanmış ne iptal edilmiş
  olmalıdır; yalnız o zaman kaynak işlem-yerel kurulur. Bulunamazsa `ErrNoOpenErasure` döner ve hiçbir şey kurulmaz. Redline R5d
  bu dosyayı adıyla, tek biçimde (`'erasure'`) ve tek kez izinler. Koşucu `'erasure'`, silici `'api'` yazamaz.
- **Kemer kararı veritabanında verir, Go'ya güvenmez (00187).** İki kemer kaynağı yalnız iki koşulla kabul eder. Birincisi:
  satırın **kendi** işletmesinin (`NEW.tenant_id`) onaylanmış, açık bir `business_deletion_requests` satırı vardır; kemer bunu
  yazar olarak, RLS altında, `FOR SHARE` ile okur. İkincisi: yazma bağlı satırın **arşividir**.
  - 00137'nin arşiv denetimi yalnız arşive girişi kabul eder; arşivden dönüş reddedilir.
  - 00132'nin öz-kart kemeri `INSERT`'i ve arşive girmeyen statüyü reddeder. Korunan alanlardan yalnız `termination_date` değişebilir
    (ağın damgaladığı ya da ifadenin verdiği tarih).
  - Ret 42501'dir; cümle kemerin kendisinindir ve id taşımaz.
- **Genişlemeyenler.** Silicinin yazma kümesinin uğramadığı ya da uğramaması gereken her okuyucu olduğu gibi kalır:
  - 00135'in bağ kolu her kaynağı reddeder, `'erasure'` dahil. Envanter bağı çözmez.
  - 00179'un bağlı sistem kemerleri yalnız `'api'` ve `'migration'`'ı geçirir. Ödeme dönemi kemeri `'erasure'`'ı bilinmeyen kaynak sayar.
  - Yalnız aktörü okuyan kemerler (00126, 00127, 00142/00178, 00144/00180, 00147, 00160, 00161/00176) `'erasure'`'da aktör yok der.
  - Elle kaydın denetimi (00133) `entered_by`'ı okur, işareti okumaz. `transactions` her rol için ekleme-yalnızdır.
  - `employee_personal_details`'ı hiçbir işaret kemeri okumaz. O satırların boşaltılması ya da silinmesi hukukçu sorusudur ve bu
    dalda değildir.
- **Sıra.** Silici talebini (`completed_at`) **en son** tamamlar. Ondan sonra kol, aynı işlemin sonraki arşivlerini reddeder.

**Güvence sınırı (§5).** Bu da bir **atıftır**, kimlik doğrulama değildir. Unutkan binary'ye karşı bir kemerdir (Tehdit 2).
Ele geçirilmiş bir `tappa_app` işareti kendisi kurabilir (Tehdit 1). Ancak kol, işletmenin operatörce onaylanmış açık talebi
olmadan hiçbir şey açmaz; kurulan işaret de yalnız arşivi açar.

**Geri alma.** 00187'nin Down'ı 00132'nin ve 00137'nin gövdelerini birebir geri koyar ve reddetmez. Ondan sonra çalışan bir silici
42501 alır, hiçbir şey yazmaz ve talep açık kalır. Bu kapalı başarısızlıktır.

Testler: `TestErasure00187_AnApprovedOpenRequestLetsTheArchivePass`, `TestErasure00187_OnlyAnApprovedOpenRequestOfTheRowsBusinessCounts`,
`TestErasure00187_TheSourceOpensNothingButTheArchive`, `TestErasure00187_TheOtherMarkersStayFailClosed`,
`TestErasure00187_EveryArmHasAProbeThatBites`, `TestErasure00187_TheUpGuardsAndTheDownGivesBack`,
`TestMarkErasureSourceDB_OnlyAnApprovedOpenRequestOfThisBusinessSetsIt`, `TestMarkErasureSourceDB_TheLockOrdersItWithACancellation`,
`TestRedline_R5d_TheActorMarkerIsTheOneHelpers`.
