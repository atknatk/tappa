# Saklama ve silme — operatör runbook'u — TASLAK (M16-63, Q13 hazırlığı; Q13 S8 ile güncellendi)

> 🔴 **TASLAKTIR. YAYIMLANMAZ, HİÇBİR SAYFADAN BAĞLANTI VERİLMEZ. ÜRETİMDE BUGÜN SİLME YA DA ANONİMLEŞTİRME YOLU YOKTUR.**
> Süreler `[N: …]` yer tutucusudur ve boş kalır (Q13). Aşağıdaki adımlar ortak dalın (`caae65bc`, 2026-12-27; §4'ün silicisi parti 27'yle) kodunu anlatır. O kod
> `main`'de değildir (`95392f9e`), üretimde koşmaz, ve kapı kapalıdır (`docs/legal/q13-gate-draft.md`). Hiçbir adım bir anahtarı ya da
> kapıyı açma izni değildir. Her açılış ayrı, tarihli bir KULLANICI sözüdür.

## 0. Anahtarlar — hepsi boş doğar

| Anahtar | Ne açar | Üretimde | Açan |
|---|---|---|---|
| `TAPPA_RETENTION_DAYS` (Q13 S1) | kartın *"Anonymise"* düğmesi (S6) ve *"Anonymise people past retention"* sayfası (S7). Boşken iki rota da 404'tür | yok (yalnız yorum) | avukatın cevabı **ve** KULLANICI'nın tarihli sözü, birlikte |
| `TAPPA_RETENTION_AUTO_TENANTS` (Q13 S7) | günlük otomatik iş, yalnız listedeki işletmeler için (küçük harf UUID, `*` yok). Yalnız `TAPPA_RETENTION_DAYS` da doluyken koşar | yok | işletme başına ayrı KULLANICI sözü |
| `TAPPA_STAFF_PASSWORD_TENANTS` (M16-51) | çalışanın uygulama parolası ve parola linki; `employee_passwords` ve `employee_password_links` satırları yalnız bununla doğar | boş (`deploy/k8s/05-config.yaml:271`) | KULLANICI (Faz H'nin config PR'ları) |
| `TAPPA_BUSINESS_DELETION` (M16-55) | sahibin *"Delete a business account"* formu (`/account-deletion`) | boş (`deploy/k8s/05-config.yaml:278`) | KULLANICI; ADR 0051'e göre silici üretimde çalışınca |
| `TAPPA_BUSINESS_ERASURE` (Q13 S5, M16-61) | onaylı işletme silmesini **koşturan** silici (§4). Boşken onay askıya alır ve kaydeder, hiçbir şey silinmez; `on` dışındaki değer açılışı durdurur | boş (`deploy/k8s/05-config.yaml:284`) | KULLANICI (kendi config PR'ı; avukatın cevabından sonra) |

`TAPPA_RETENTION_YEARS` Q13 S7'den beri ne zorunludur ne okunur. Üretim manifestinde (`"2"`) bir sürüm daha durur, çünkü geri dönüş
hedefinin binary'si onu açılışta ister (`deploy/README.md`, *"Q13 hukuk kapısı"*).

## 1. Kuru sayım (M16-63 — yalnız sayar, hiçbir şey yazmaz)

- `deploy/README.md`'deki *"Q13 kuru sayımı"* bloğu `tappa_owner` ile koşulur:
  `psql -v ON_ERROR_STOP=1 -v after_days=<gün>`. Çıktı işletme başına yalnız sıra numarası ve sayılardır; ad ve id yoktur.
- `<gün>` bir süre kararı değildir. Sayım yalnız *"bu süre seçilseydi kaç kişiye ve satıra ulaşırdı"* sorusunu cevaplar.
- Tarihsiz arşiv (`termination_date` boş, `deactivated`) ayrı sayılır. S7 o kişilere hiç ulaşmaz (§3); sayım onlara tarih uydurmaz.
- Sonuç kimseye gönderilmez; sayılar kullanıcıya iletilir.

## 2. Hukuk cevabı → süreler

- Q13'ün cevabı gelince her `[N: …]` (sınıflar `docs/legal/data-inventory-draft.md`'de) bir KULLANICI kararıyla doldurulur. Gizlilik
  taslağı (`docs/legal/privacy-draft.md` bölüm 9) aynı sürelerle güncellenir.
- Ürünün uyguladığı tek süre `TAPPA_RETENTION_DAYS`'tir. Metin, o anahtar canlıya çıkmadan yayımlanmaz.

## 3. Kişi anonimleştirmesi — kart (S6, S6b) ve saklama süresi (S7) — ortak dalda

**Kim, ne zaman (S6).** Kişinin kartındaki *"Anonymise"* düğmesini yalnız işletmenin **sahibi** kullanabilir, ve yalnız **arşivlenmiş**
bir kişi için (`employee.anonymise`). Sahip, onay için kişinin adını yazar.
Ad tutmazsa, kişi arşivde değilse ya da zaten anonimse hiçbir şey yazılmaz ve sayfa nedenini söyler.

**Tek işlemde ne olur** (`internal/domain/tenant/anonymise.go`; ifadeler `db/queries/anonymise.sql`):
1. `employees`: `full_name` → `Anonymised person`; `first_name`, `last_name`, `email`, `employee_code` ve `role` `NULL` olur.
   `external_ref` `NULL` olur, mekânsız satırda `deleted-<id>`. `admin_user_id` `NULL` olur. `anonymised_at` = `now()` yazılır.
2. `employee_personal_details`: K6 alanlarının hepsi `NULL`, `greetings_enabled` varsayılanına döner. Satır kalır.
3. Bağlar: oturumlar ve uygulama cihazları iptal edilir, bekleyen davetler iptal edilir, açık aktivasyon istekleri geri çekilir,
   davet kuyruğu satırı silinir.
4. S6b: uygulama parolası (`employee_passwords`) ve parola linklerinin **hepsi** (`employee_password_links`) silinir. Linkler iptal
   edilmez, silinir, çünkü her satır gittiği adresi taşır.
5. `audit_log`: tek `employee.anonymised` satırı yazılır. Yalnız değişen alanların **adlarını** ve sayıları taşır, değer taşımaz.

**Ne kalır.** `transactions`, `punch_events`, `site_punches`, `leave_records` ve `leave_steps` dokunulmaz (CLAUDE.md §4.3). Kişiye
bağları anonim satırdan geçer. `admin_users` da dokunulmaz (Q13 U2): kişi aynı zamanda panel üyesiyse, üyelik satırı adını ve adresini
taşımaya devam eder. Onay sayfası iki koşullu cümleyle söyler: eş işletmenin sahalarındaki holding kaydı adı tutar (`site_punches`) ve
bağlı bir sisteme zaten gitmiş olan orada kalır. Tam liste envanterdedir.

**Geri alınamaz.** `anonymised_at` bir kez yazılır ve hiçbir rol onu değiştiremez ya da silemez (00181'in tetikleyicisi). Anonim satır
arşivde kalır (00181'in CHECK'i) ve arşivden dönemez. Kişi geri gelirse yeni bir kişi olarak eklenir. Anonim satıra panel yazması
yoktur (`tenant.ErrAlreadyAnonymised`).

**Saklama süresini geçenler (S7).** Sahip, People sayfasındaki *"Anonymise people past retention"* ile toplu anonimleştirir. Kapsama
giren kişi arşivli ve işaretsizdir, `termination_date`'i işletmenin bugününden `TAPPA_RETENTION_DAYS` gün önceden eskidir. Sahip,
sayfanın gösterdiği **sayıyı** yazarak onaylar. Sayı kilitten sonra yeniden okunur ve değiştiyse basış reddedilir. Bir basış en çok 100
kişiyi tek işlemde, her birini yukarıdaki S6 yazmasıyla anonimleştirir. Her kişi kendi `audit_log` satırını alır (`trigger:
retention_owner`); basışın ayrıca bir özet satırı vardır, yalnız sayılarla.
- **Tarihsiz arşiv** S7'ye girmez. Sayfa sayısını söyler; bu kişiler kartın düğmesiyle tek tek anonimleşir (Q13 U7).
- **Otomatik iş** yalnız iki anahtar birlikte doluyken günde bir (ve açılışta) koşar. Partileri 100 kişiliktir, aktörsüz ve işaretsizdir
  (`trigger: retention_job`). Panel girişine bağlı satırı **almaz**: o satır sahibin basışına kalır ve özette `linked_left_out` olarak
  sayılır. Askıdaki işletme atlanır.
- **Bir partide hata olursa** o işletmenin turu biter. Log yalnız işletmenin listedeki sırasını ve kapalı hata sınıfını (SQLSTATE)
  yazar. Aynı satır ertesi gün yine düşer ve sahibin basışını da düşürür (503). Çaresi o kişiyi kartından tek tek anonimleştirmek ya da
  operatöre başvurmaktır. Operatörün sinyali o log satırıdır.

**Kapatılmayan:** isimsiz mesai kaydının süre sonunda silinmesi. Bu avukatın sorusudur ve S6 ile S7 onu kapatmaz.

## 4. İşletme silmesi

**Talep ve operatör onayı (M16-55, Q13-S2; 00185) — ortak dalda.**
- Sahip `/account-deletion`'da işletmesinin silinmesini ister. Form yalnız `TAPPA_BUSINESS_DELETION` açıkken çizilir.
- Operatör, *"Deletion requests"* listesinden onaylar ya da iptal eder (`op_approve_business_deletion`, `op_cancel_business_deletion`).
  İki eylem de düğmenin yanındaki kutunun işaretlenmesini ister. Onay, işletme zaten askıda değilse, onu `customer_request` gerekçesiyle askıya alır. İptal
  yalnız talep **onaylanmışsa** askıyı kaldırır, ve yalnız gerekçe hâlâ `customer_request`'ken. 00185'in iki adlı bedeli
  (`00185:953-955`): onaydan **önce** `customer_request` ile askıya alınmış bir işletmenin askısı da kalkar; operatörün onaydan sonra
  **ayrıca** koyduğu bir `customer_request` askısı da kalkar.
- Onaylı ve iptal edilmemiş bir talep varken `op_reinstate_tenant` sessizce hiçbir şey yapmaz (00185'in adlı sapması).
- *"Run the erasure"* (`op_renotify_business_deletion`) uygulamaya yalnız bir id çifti verir. Anahtar (`TAPPA_BUSINESS_ERASURE`)
  kapalıyken bu çiftin karşısında silici **yoktur** (`noErasure`, `internal/handler/operator/deletions.go`). Onaylı talep listede *"approved, not completed"* olarak bekler.

**Kimlik tarafı ve `'erasure'` kaynağı (S3 00186, S4 00187) — ortak dalda, ama tek başına çağrılmaz.**
`identity_erase_member`, `identity_erase_tenant_invites` ve `MarkErasureSource` yalnız onaylı ve açık bir talebin işleminde bir şey
yazar. Öteki her durumda sessizce hiçbir şey yapmazlar. Çağıranları S5'in silicisidir.

**Silici (S5; M16-61) — ortak dalda (parti 27), `main`'de değil; anahtar `TAPPA_BUSINESS_ERASURE` kapalı.** Hedef envanter ADR 0051
§2.9 madde 9'dadır. Sıra (onay → bildirim → silici → `completed_at` → onay e-postası) madde 10'dadır.
- **Silici ne yapar** (ADR 0051 §11): `TAPPA_BUSINESS_ERASURE=on` iken onay ve *"Run the erasure"* talebi süreç içi kuyruğa verir. Silme **tek
  transaction**'dır: yönetici üyelikleri (adres, ad, parola özeti, oturumlar; başka canlı üyeliği olmayan kimlik anonimleşir), çalışan satırları
  (arşiv, tanımlayıcılar, K6 değerleri, telefon oturumları ve cihazları, davetler, açık onay istekleri, uygulama parolası), panel sıfırlama
  linkleri ve davetleri, API anahtarları, bağlı uygulamalar, webhook ve personel parola anahtarı; geri okuma temizse iz satırı ve talebin
  tamamlanması. Mesai kayıtları, akış, izin kayıtları, faturalar ve plaketler (`tags`) **dokunulmaz**.
- **Başarısızlıkta:** hiçbir şey yazılmaz (geri okuma reddi, kilitlenme ya da iptal); talep operatörün listesinde *"Approved, not completed"*
  kalır. Kilitlenme (40P01) ve serileştirme (40001) en çok 5 kez kendiliğinden yeniden denenir; sonrasında *"Run the erasure"* yeniden verir.
- **Üye tavanı — yükseltme:** 20'den fazla yönetici üyelik satırı olan işletme silinmez (her üyelik ~250 ms bcrypt'i kilitler altında). Belirti:
  hata log satırı *"business erasure refused: more membership rows than one erasure erases; nothing was erased, escalate"* (`class=member_cap`)
  ve işletmenin iz satırı `tenant.deletion_refused`. Talep açık ve onaylı kalır; 30 günlük süre işler. Operatör *"Run the erasure"*'a yeniden
  **basmaz** (aynı ret gelir); geliştiriciye yükseltir: tavanı yükseltmek ADR 0051 §11 değişikliğidir.
- Onay e-postası henüz yoktur (hukukçu cevabı bekler); tamamlanan talepte `confirm_to` dolu kalır.

## 5. Bugün bir talep gelirse (üretim, `main`)

- **Çalışanın talebi:** oturumları ve cihazları kapanır, talep işverene iletilir (Q46 b). Veri silinmez ve anonimleşmez: `main`'de
  S6 yoktur.
- **İşletmenin talebi:** M16-55'in talep sayfası `main`'de değildir. Talep operatöre e-postayla gelirse cevap *"silme yolu henüz yok"*
  olur ve kullanıcıya iletilir.

## 6. Geri dönüş

- Anonimleştirme geri alınmaz. Bunun yolu yedekten geri yükleme değildir: yedek 30 günde düşer ve geri yükleme bütün işletmeleri geri
  alır.
- Şema geri alınmaz, geri alınan binary'dir. 00181, 00182, 00185 ve 00186'nın Down'ları kendi verisi varken reddeder
  (`deploy/README.md`, *"Eski binary yeni şemada — Q13 (00181–00187)"*).
- `main`'in binary'sine dönmenin adlı bedelleri aynı bölümdedir. Üç tanedir:
  1. Eski binary anonim satıra yeniden bir adres ya da entegrasyon referansı yazabilir; adı yazamaz. `cb45e35f` hedefinde panelin
     `Rename`'i adı da yazabilir.
  2. Eski binary'nin operatör ekranı, onaylı talebi olan işletmeyi geri açamaz ama açtığını sanır.
  3. Onaylı bir talebin 30 günü işlemeye devam eder.

  Geri dönmeden önce sayılacaklar: işaretli satırlar, onaylı ve açık talepler. Bunlar `docs/legal/q13-gate-draft.md` §3'te öneridir;
  bugün README'de blok yoktur.
