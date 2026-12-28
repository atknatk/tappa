# Kişisel veri envanteri — TASLAK (M16-63, Q13 hazırlığı; Q13 S8 ile güncellendi)

> 🔴 **TASLAKTIR. HUKUKİ GÖRÜŞ DEĞİLDİR. YAYIMLANMAZ, HİÇBİR SAYFADAN BAĞLANTI VERİLMEZ.**
> Süreler `[N: …]` yer tutucusudur ve **boş kalır**: Q13'ün hukuk turu cevaplanana dek hiçbir süre yazılmaz
> (`docs/plan/open-questions.md` Q13). Kapı **kapalıdır**; kapının belgesi `docs/legal/q13-gate-draft.md`'dir.
>
> **Ölçüm tabanı (2026-12-27):** ortak dal `caae65bc`. Her hücre migration dosyasından ya da koddan okundu: sorgu adı, dosya ve
> satırla. Bilinmeyen hücreye **BİLİNMİYOR** yazıldı. Üretimde bugün **hiçbir** işlem koşmaz. `main` (`95392f9e`) bu tabloların
> hiçbirine Q13 kodu taşımaz, `TAPPA_RETENTION_DAYS` üretimde boştur ve boşken S6 ile S7'nin rotaları 404'tür.

## Üç işlem ve durumları

| İşlem | Ne zaman | Kod | Durum |
|---|---|---|---|
| **S6 — kişi anonimleştirmesi (kart)** | sahip, arşivli **tek** kişi, adı yazarak | `internal/domain/tenant/anonymise.go`, `db/queries/anonymise.sql` (00181) | ortak dalda |
| **S6b — uygulama parolası** | S6'nın aynı işlemi | `DeleteEmployeePasswordForUnarchive`, `DeleteStaffPasswordLinksForAnonymise` (00182'nin tabloları) | ortak dalda (`03f9fed5`) |
| **S7 — saklama süresini geçenler** | sahibin basışı (en çok 100 kişi) ya da otomatik iş | `internal/domain/tenant/retention.go`, `LockRetentionBatch` | ortak dalda (`caae65bc`) |
| **S3 / S4 — işletme silmesinin kimlik tarafı ve `'erasure'` kaynağı** | silicinin içinden | 00186 (`identity_erase_member`, `identity_erase_tenant_invites`), 00187 (`MarkErasureSource`) | ortak dalda; **tek başına çağrılmaz**: çağıranı S5'tir |
| **S5 — işletme silicisi** | operatör onayından sonra | `q13-s5-business-eraser` @ `16bb33b8` | **parti 27'de ortak dala alınıyor** (anahtar `TAPPA_BUSINESS_ERASURE` kapalı; davranışı `docs/legal/erasure-runbook-draft.md` §4). Aşağıdaki S5 sütunu hâlâ ADR 0051 §2.9 madde 9'un **hedef** envanteridir; kodun ölçümüyle hizalanması ayrı bir iştir |

**S7, S6'nın yazmasının kendisidir.** S7 her kişi için kartın yazmasını (`anonymisePerson`) çağırır. Bu yüzden aşağıdaki "S6 / S7"
sütunu ikisi için aynıdır; fark yalnız **kimin** seçildiğindedir:

- arşivli ve işaretsiz, `termination_date` dolu ve işletmenin bugününden `TAPPA_RETENTION_DAYS` gün önceden eski
  (`db/queries/anonymise.sql`, `LockRetentionBatch`: `termination_date < @cutoff`);
- **tarihsiz arşiv** (`termination_date IS NULL`, 00137'den önce arşivlenenler) S7'ye hiç girmez; yalnız kartın düğmesiyle
  tek tek anonimleşir (Q13 U7);
- otomatik iş panel girişine bağlı satırı (`admin_user_id` dolu) **almaz** (`include_linked false`); o satır sahibin basışına
  kalır. Askıdaki işletme atlanır.

**Placeholder adları.** S6 / S7: `full_name` → `Anonymised person`. S5 (hedef): `Deleted person` (ADR 0051 §2.9 m. 9).

**Okuyucu kısaltmaları.** **app**: `tappa_app`, RLS altında yalnız kendi işletmesi. **ops**: ADR 0048'in `tappa_readonly` ve
`tappa_readwrite` rolleri (BYPASSRLS, yalnız üretimde, `deploy/db/scoped-access.sql`). Geri tutulan liste o dosyanın başındadır
(satır 75–106). **Panel**: izin matrisinin eylemi (`internal/permission/permission.go:72-101`). **/v1**: dış API.
**ops notu:** ADR 0048'in varsayılan yetkisi yeni tabloyu ops rollerine **oluşturulduğu anda** verir (00182'nin başlığı). Bir
migration tabloyu açıkça geri almadıkça (00123, 00144 ve 00182 alır) ops onu okur. Geri tutulan **sütunlar**
(`transaction_voids.reason`, `business_deletion_requests.confirm_to`) yalnız `scoped-access.sql` yeniden koşunca geri alınır. O koşu
canlı bir yetki daraltmasıdır ve KULLANICI onu erteledi (`docs/plan/state.md`, Q13-S2 satırı). Yani üretimde migration'dan sonra iki
sütun ops'a açık doğar.

## Envanter

| Tablo · sütun (migration) | Ne tutar | Kim okur | S6 kart · S7 süre (ortak dalda) | S5 işletme silmesi — hedef (ADR 0051 §2.9 m. 9; kod inmedi) | Ne kalır, neden | Süre |
|---|---|---|---|---|---|---|
| `employees.full_name`, `first_name`, `last_name` (00003, 00037) | kişinin adı | app; ops okur; panel `employee.read`; `/v1/employees` | `full_name` → `Anonymised person`; ikisi `NULL` (`AnonymiseEmployee`) | `Deleted person`; ikisi `NULL` | satır kalır: her kaydın yabancı anahtarı (`employee_id`) | `[N: sicil alanları]` |
| `employees.email`, `employee_code`, `role`, `external_ref` (00003, 00037) | adres, personel kodu, rol, entegrasyon referansı | app; ops okur; panel `employee.read`; `/v1` (ref ve kod) | `NULL`; mekânsız satırda `external_ref` → `deleted-<id>` (00037'nin `employees_home_or_external_ref`'i) | aynı kural | — | `[N: sicil dışı]` |
| `employees.admin_user_id` (00129) | panel girişine bağ (ADR 0037) | app; ops okur | `NULL` (00135'in sahip kolu, aktör işaretiyle). Otomatik iş bağlı satırı almaz | **bağ kesilmez** (`00187:20-21`); `admin_users` satırı ayrıca silinir (aşağıda) | S5'te bağ kalır: aşağıdaki açık soru 3 | anonimleştirmeyle |
| `employees` istihdam: `hire_date`, `termination_date`, `employment_type`, `registration_status`, `fixed_hours`, `standard_hours_per_day`, `position_id`, `company_label_id`, `default_pay_type` (00124); `day_cutoff` (00064) | ücret hesabının girdileri | app; ops okur; panel `employee.read` (ödeme tipi `paytype.read`); `/v1/employees/{ref}/employment` | **dokunulmaz** (`anonymise.sql`'in ifade listesinde yok) | `status` → `deactivated` (`DeactivateEmployee`); ötekiler BİLİNMİYOR | kalır: kişisel değer değil, kayıtların ücret anlamı; kişiye bağı anonim satırdan geçer | `[N: ücret kaydı]` |
| `employees` durum: `status`, `deactivated_at`, `returned_at` (00139), `anonymised_at` (00181), `app_signin_revoked_at` (00182) | arşiv, dönüş ve anonimleştirme anları; uygulama girişinin iptali | app; ops okur | `anonymised_at` = işlemin `now()`'u, **bir kez** (00181'in tetikleyicisi her rol için değiştirmeyi reddeder); satır arşivde kalır (CHECK) | `deactivated` | işaret kalıcıdır: anonimleştirmenin tek izi. `app_signin_revoked_at`'in ortak dalda yazarı yok (M16-52 inmedi) | — |
| `employee_personal_details` K6: `nickname`, `gender`, `birth_date`, `nationality`, `id_card_number`, `passport_number`, `address`, `phone_primary`, `phone_secondary`, `greeting_language`, `greetings_enabled` (00123) | kimlik ve iletişim | app (kapalı yazar listesi `personalPlaces`); **ops okumaz** (00123 geri alır); panel kişisel alanlar (`internal/handler/employeecardpersonal.go`); `/v1` okumaz | her alan `NULL`, `greetings_enabled` varsayılanına (`true`). **Satır kalır**: `tappa_app`'in DELETE'i yok (`AnonymiseEmployeePersonalDetails`) | **BİLİNMİYOR**: `NULL` mu silme mi avukatın sorusu (`00187:22-23`) | boş satır kalır (açık soru 1) | `[N: sicil alanları]` / `[N: sicil dışı]` |
| `employee_pay_periods` (00123): `pay_type`, `start_date`, `end_date` | ödeme tipinin dönemleri | app; ops okur; panel `paytype.read` | dokunulmaz | BİLİNMİYOR (ADR envanterinde yok) | kalır: ücret girdisi, doğrudan tanımlayıcı yok | `[N: ücret kaydı]` |
| `employee_unit_assignments` (00127): birim, `effective_from`, `created_by` | kişinin tarihli ev birimi | app; ops okur | dokunulmaz | BİLİNMİYOR | kalır: id, tarih, birim | `[N: ücret kaydı]` |
| `employee_passwords` (00182): `digest`, `set_email`, `set_at` | uygulama parolasının bcrypt özeti, kurulduğu adres | app (özet hariç); `tappa_resolver` özeti okur (giriş); **ops okumaz** (00182 geri alır) | **satır silinir** (S6b, `DeleteEmployeePasswordForUnarchive`) | satırlar silinir | — | — |
| `employee_password_links` (00182): `token_hash`, `link_email`, zamanlar | e-postayla giden parola linki | app; **ops okumaz** | **her satır silinir**: canlı, harcanmış, iptal ya da süresi dolmuş (`DeleteStaffPasswordLinksForAnonymise`). İptal yetmez, çünkü satır `link_email` taşır | satırlar silinir | — | — |
| `employee_invites` (00009; `origin` 00182): `code_hash`, zamanlar | çalışan davetleri | app; ops okur | bekleyenler iptal (`CancelPendingInvitesForEmployee`); satırlar kalır | bekleyenler iptal | kalır: adres taşımaz (sütun listesi 00009); kod özeti iptalle ölür | BİLİNMİYOR |
| `invite_requests` (00037) | davet kuyruğu | app; ops okur | **silinir** (`DeleteInviteRequest`) | silinir | — | — |
| `sessions` (00003): `token_hash`, `device_info`, zamanlar | tarayıcı oturumları | app; ops okur | iptal (`RevokeSessionsForEmployee`); satır kalır | iptal | `device_info` kalır (sunucunun kaba etiketi; ADR 0051 m. 9 onu envanterden çıkardı) | BİLİNMİYOR |
| `app_devices` (00108): `public_key`, `platform`, `device_label` | uygulama cihazları | app; ops okur | iptal (`RevokeAppDevicesForEmployee`); satır kalır | iptal; `device_label` kalır | açık anahtar ve etiket kalır | BİLİNMİYOR |
| `activation_requests` (00115): `pairing_code`, `binding_hash`, karar | müdür onaylı aktivasyon istekleri | app; ops okur | açıklar geri çekilir (`WithdrawOpenActivationRequests`); satırlar kalır | iptal işareti | kalır | BİLİNMİYOR |
| `transactions` (00005): `occurred_at`, `type`, `verdict`, `trust`, `sun_valid`; kanıt: `source_ip`, `gps_lat`, `gps_lng`, `ip_match`, `gps_match`; `note` | mesai kaydı ve kanıtı | app; ops okur; panel kayıt ekranları (eylem BİLİNMİYOR); `/v1/punches` | **dokunulmaz** (§4.3) | kalır | **silinmez**: değişmez kayıt, hukuki delil (CLAUDE.md §4.3). Kişiye bağı anonim satırdan geçer. Kanıtla yeniden tanımlama ve serbest metin avukatın sorusudur (açık soru 9) | `[N: mesai kaydı]` |
| `transaction_reviews.note` (00005), `punch_claims` (00068: `claimed_at`, `kind`), `punch_claim_decisions.note` (00068) | onay kararları, eksik yarı talebi, serbest metin | app; ops okur | dokunulmaz | kalır (ADR: *"hukukçu sorusu"*) | ekleme-yalnız | `[N: mesai kaydı]` |
| `transaction_voids` (00147): `reason`, `voided_by` | kaydın iptali ve serbest metin gerekçesi | app; ops: tablo okunur, `reason` yalnız `scoped-access.sql` yeniden koşunca geri alınır (yukarıdaki ops notu) | dokunulmaz | BİLİNMİYOR | ekleme-yalnız; gerekçe serbest metindir | `[N: mesai kaydı]` |
| `planned_shifts`, `shift_log` (00142; `source` 00178) | planlı vardiyalar ve plan günlüğü | app; ops okur; panel `shift.read` (`internal/handler/shifts.go:214`); `/v1/shifts` (`shifts:read`) | dokunulmaz | BİLİNMİYOR | kalır: id, tarih, saat | `[N: ücret kaydı]` |
| `leave_records` (00144; `requester_link` 00180): `type_code`, `start_date`, `end_date`, `born_status`, `origin` | izin kaydı. Tür hastalık ya da doğum olabilir (GDPR md. 9) | app; **ops okumaz** (00144 geri alır); panel `leave.read`; `/v1/leave` (`leave:read`) | **dokunulmaz** (append-only, `tappa_forbid_mutation`) | BİLİNMİYOR (ADR: M16-61'in kapsamında) | kalır: izin kaydı, alınan iznin delili. Biçimi ve süresi avukatın sorusudur (açık soru 10) | `[N: izin]` |
| `leave_steps` (00144): `step`, `reason`, `created_by` | izin adımları; ret gerekçesi serbest metin | app; **ops okumaz**; panel `leave.read` (gerekçe Q95 (a)) | dokunulmaz (append-only) | BİLİNMİYOR | kalır; gerekçe sağlık bilgisi içerebilir | `[N: izin]` |
| `annual_leave_entitlements` (00144): `days`, `effective_from` | yıllık izin hakkı | app; ops okur | dokunulmaz | BİLİNMİYOR | kalır | `[N: izin]` |
| `employee_day_cutoff_history`, `employee_day_cutoff_exceptions` (00160) | kişinin gün dönümü geçmişi | app; ops okur | dokunulmaz | BİLİNMİYOR | kalır: saat ve tarih | `[N: ücret kaydı]` |
| `work_week_lock_people` (00161; sütunlar 00163, 00164) | kilitli haftanın kişi başı anlık görüntüsü (dakika, sayı) | app; ops okur | dokunulmaz | BİLİNMİYOR | kalır: kilitli haftanın delili | `[N: ücret kaydı]` |
| `site_punches.employee_name`, `employee_ref`, `employee_code` (00046); `punch_events.employee_ref`, `employee_code` (00048) | holding izdüşümü (adı yalnız `site_punches` taşır) ve dış akış | sahanın app'i; ops okur; `/v1/punches`, webhook | **dokunulmaz**. Onay sayfası bunu kişi başına iki koşullu cümleyle söyler (`GetPersonAnonymiseCosts`, `GetTenantEverConnected`) | kalır (K-D) | ekleme-yalnız (§4.3). Bağlı sisteme gitmiş olan da orada kalır | `[N: mesai kaydı]` |
| `admin_users` (00006; kimlik bağı 00069): `full_name`, `email`, `password_hash`, `status`, `identity_id`, `unlinked_at` | panel üyeliği | app (`linked_via`, `linked_at`, `unlinked_at`'i okumaz; bağ sütunlarını yazmaz — CLAUDE.md §4.5 (3)); ops okur (`password_hash` dahil: ops her tabloyu okur, `scoped-access.sql:26`) | **dokunulmaz** (Q13 U2). Anonimleştirilen kişi aynı zamanda panel üyesiyse adı ve adresi üyelik satırında kalır. Bağ `employees` tarafında kesilir | `identity_erase_member` (00186, ortak dalda): `email` → `deleted-<id>@deleted.invalid`, rastgele özet, `disabled`, `unlinked_at`; ardından app `full_name` → `Deleted person`. **`identity_id` kalır** (tarih) | S6'da üyelik satırı kalır; S5'te `identity_id` kalır (açık soru 3) | BİLİNMİYOR |
| `admin_identities`, `admin_identity_resets`, `admin_identity_verifications` (00069, 00072) | tek kimlik (ADR 0031) | yalnız `identity_*` tanımcısı yazar; app'in yetkisi yok; **ops okur** (`scoped-access.sql:26`, `:42`: okur, yazamaz) | dokunulmaz | kimliğin **başka bağlı üyeliği yoksa** adres → `deleted-<identity id>@deleted.invalid`, rastgele özet; canlı sıfırlama ve doğrulama `cancelled_at` (DELETE yok) | başka bağlı üyeliği olan kimlik kalır (`TestIdentityErase00186_AnIdentityWithAnotherLinkIsKept`). | BİLİNMİYOR |
| `admin_invites` (00077): `email`, `full_name` | yönetici davetleri | app; ops okur | dokunulmaz | `identity_erase_tenant_invites` (00186): her satır `deleted-<invite id>@deleted.invalid`, `Deleted person`; bekleyenler iptal | — | BİLİNMİYOR |
| `admin_identity_events` (00072): `identity_id`, `event`, `detail` (kapalı anahtarlar `tenant`, `scope`), `created_at` | kimliğin güvenlik olayları (giriş hatası, sıfırlama isteği …) | yalnız `identity_*` tanımcısı yazar; app'in yetkisi yok; ops okur | dokunulmaz | dokunulmaz: ADR 0051 §2.9 m. 8, satırların `detail`'de işletmeyi 90 gün taşıdığını ve silme metninin bunu söylediğini yazar | `identity_sweep_events` 90 günden eski satırları siler (`00072:1202`, `:1218`; `00103:55`); tek silme yolu odur | 90 gün |
| `admin_sessions` (00006): `token_hash`, `last_used_at`, `revoked_at` | panel oturumları | app; ops okur | dokunulmaz (`admin_users` gibi, Q13 U2) | her üyelik için `identity_erase_member`'den **sonra** `RevokeAdminSessionsForAdmin` (iptal; ADR m. 9) | satırlar iptalle kalır | BİLİNMİYOR |
| `password_resets` (00006): `admin_user_id`, `token_hash`, zamanlar | yöneticinin eski (kimlik öncesi) sıfırlama linkleri | app; ops okur | dokunulmaz | iptal işareti; yetkiyi S5 ölçer (ADR m. 9) | kalır; adres taşımaz (sütun listesi 00006) | BİLİNMİYOR |
| `admin_signup_claims` (00078): `email`, `draft` (`full_name`, `business_name`, `vat_number`, …), `password_hash` | kayıt taslağı; `tenant_id`'si yoktur | yalnız `identity_*` tanımcıları yazar, `resolve_signup_claim_*` okur; app'in tabloda yetkisi yok; ops okur | dokunulmaz | **envanterin dışında** (ADR 0051 §2.9 m. 9: `tenant_id`'si yok) | `identity_sweep_signup_claims` süresi dolmuş ve kullanılmış taslakları siler (`00078:410-430`); işletme doğduktan sonra taslak kullanılmıştır ve süpürülür | süpürmeye dek |
| `admin_user_scopes` (00122), `admin_preferences` (00128) | yöneticinin kapsamı ve tercihleri | app; ops okur | dokunulmaz | BİLİNMİYOR (ADR envanterinde yok) | kalır: kişisel değer yok (`scoped-access.sql:86-95`) | — |
| `business_deletion_requests` (00185): `requested_by`, `confirm_to`, `confirm_attempts`, damgalar | işletmenin silme talebi; `confirm_to` silinecek kişinin **düz** adresi | app; `tappa_opdefiner` (operatör okuması adresi döndürmez, yalnız `confirm_pending`); ops: tablo okunur, `confirm_to` yalnız `scoped-access.sql` yeniden koşunca geri alınır | — | ADR 0051 §2.9 m. 10: onay e-postası başarıyla gidince `NULL`; iptalde tetikleyici `NULL`'a çeker; en çok 5 deneme; en çok 30 gün durur | talep satırı kalır: silmenin koştuğunun kaydı (00185'in Down'ı açık ya da tamamlanmış talepte reddeder) | `confirm_to` ≤ 30 gün (açık soru 2) |
| `audit_log` (00005) | denetim izi | app; ops okur | tek `employee.anonymised` satırı: yalnız alan **adları** ve sayılar (ADR 0052 K6). S7 her kişiye bir satır, basışa bir özet satırı yazar (yalnız sayılar) | `admin.erased`, `admin.invites.erased` (00186); `detail` boş | kalır. Kişi adı ya da adresi taşıyan bir `detail` alanı bulunmadı (`internal/` json etiketi taraması `full_name\|name\|email`, 2026-12-27; `account.go`'nun `name_before/after`'ı işletmenin adıdır). Tarama kanıt değildir | — |
| yedekler, log'lar | — | — | — | — | yedek 30 gün (`scripts/pg-backup-ship.sh`), log 15 gün (Q28 b) sonra düşer. Anonimleştirilmiş kişi o süre boyunca yedekte adıyla durur | 30 gün / 15 gün |

## Açık

- Süreler (`[N: …]`) ve her **BİLİNMİYOR** hücresi Q13'ün hukuk turundadır ya da S5 inince ölçülür. Soruların tek listesi ve kimin karar
  vereceği `docs/legal/q13-gate-draft.md` §2'dedir.
- Ayrılmış silme yerleri: `personalPlaces` (`internal/domain/tenant/personaldetails_scan_test.go`) ve `leavePlaces`
  (`internal/db/leave_test.go`). Bir yol bu tablolara yazdığında dosyası adıyla oraya girer.
