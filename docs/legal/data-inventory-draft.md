# Kişisel veri envanteri — TASLAK (M16-63, Q13 hazırlığı)

> 🔴 **TASLAKTIR. HUKUKİ GÖRÜŞ DEĞİLDİR. YAYIMLANMAZ, HİÇBİR SAYFADAN BAĞLANTI VERİLMEZ.**
> Süreler `[N: …]` yer tutucusudur ve **boş kalır**: Q13'ün hukuk turu cevaplanana dek hiçbir süre yazılmaz
> (`docs/plan/open-questions.md` Q13). "Önerilen işlem" bir öneridir; üretimde bugün **hiçbir kod** bu tablodaki işlemleri yapmaz —
> kişi anonimleştirmesi yalnız `q13-s6-anonymise` dalında yazıldı (Q13 S6; `TAPPA_RETENTION_DAYS` kapalıyken görünmez), saklama
> işi yazılmadı, işletme silmesi M16-61'dedir.
>
> **İki ayrı işlem, iki ayrı yer tutucu ad.** *Kişi anonimleştirmesi* (Q13 S6, işletme hizmetteyken tek bir arşivli kişi):
> `full_name` → `Anonymised person`. *İşletme silmesi* (M16-61, ADR 0051 §2.9): `Deleted person`. Bu tablonun "kişi ayrıldıktan
> sonra" sütunu birincisini, "işletme silmesinde" sütunu ikincisini anlatır.

**Ne için.** ADR 0051 §2.9 madde 9'un envanteri yalnız **işletme silmesini** (K-A) anlatır ve M17'den önce yazıldı. Bu taslak onu iki
yönde genişletir: (1) M17'nin kişisel tabloları — `employee_personal_details` ve çalışan kartı sütunları (00123, 00124) ile izin
tabloları (00144); (2) **kişi başına** işlem — çalışan ayrıldıktan sonra, işletme hizmette kalırken. Her satır şemadan okundu
(migration dosyası adıyla); kimlik doğrulama, davet ve API tabloları ADR 0051 §2.9 madde 9'daki gibidir ve burada yinelenmez.

**Bugün (ölçüldü, 2026-12-24):** aşağıdaki her satır **süresiz** saklanır. `TAPPA_RETENTION_YEARS` açılışta okunur ve aralığı
denetlenir (`internal/config/config.go` `RetentionYears`) ama hiçbir şey uygulamaz: hiçbir ekran ya da akış onu kullanmaz, hiçbir kod
onunla kayıt silmez; değeri bir geliştirme yer tutucusudur (`.env.example`). Yedekler 30 gün (`scripts/pg-backup-ship.sh`), log'lar 15 gün (Q28 b) sonra düşer.

**Ayrılmış kişi** (M16-63'ün tanımı): `employees.status = 'deactivated'` ve `termination_date` dolu (00137 ayrılışta damgalar).
**Tarihsiz arşiv:** `status = 'deactivated'` ve `termination_date IS NULL` — 00137'den önce arşivlenen herkes (00124 geri doldurmadı);
tarih uydurulmaz, ayrı sayılır, nasıl ele alınacağına M16-61 (kişi için Q13 kart A) karar verir.

| Veri sınıfı | Tablo · sütun (migration) | Önerilen işlem — kişi ayrıldıktan sonra | İşletme silmesinde | Süre |
|---|---|---|---|---|
| Kimlik (sicil alanları) | `employee_personal_details.id_card_number`, `birth_date`, `gender`, `address` (00123); `employees.full_name`, `first_name`, `last_name` (00003, 00037) | `NULL`; `full_name` → `Anonymised person` (anonimleştirme, Q13 S6; satır kalır, kayıtların yabancı anahtarı) | ADR 0051 §2.9 m. 9 (`employees`); 00123 satırları M16-61'in kapsamında | `[N: sicil alanları]` |
| Kimlik (sicil dışı) | `employee_personal_details.passport_number`, `nationality`, `phone_primary`, `phone_secondary`, `nickname`, `greeting_language` (00123) | `NULL`; `greetings_enabled` varsayılanına | M16-61 | `[N: sicil dışı]` |
| İletişim ve iş kimliği | `employees.email`, `employee_code`, `role`, `external_ref` (00003, 00037) | `NULL` (`external_ref` ADR 0051 §2.9 m. 9'un kuralıyla) | ADR 0051 §2.9 m. 9 | `[N: sicil dışı]` |
| İstihdam | `employees.hire_date`, `termination_date`, `employment_type`, `registration_status`, `fixed_hours`, `standard_hours_per_day`, `position_id`, `company_label_id`, `default_pay_type` (00124); `employee_pay_periods` (00123) | kalır — kişisel değer değil, ücret hesabının girdisi; kişiye bağı anonim satır üzerinden | kalır | `[N: ücret kaydı]` |
| Panel bağı | `employees.admin_user_id` (00129) | `NULL` (ADR 0037 §7; 00135'in yetki koşuluyla) | ADR 0051 §2.9 m. 9 (`admin_users`) | anonimleştirmeyle |
| Mesai kaydı | `transactions` (00005): `occurred_at`, `type`, `verdict`, `trust`, `sun_valid` | **silinmez** (§4.3); kişi bağı anonim satıra | kalır | `[N: mesai kaydı]` |
| Mesai kanıtı | `transactions.source_ip`, `gps_lat`, `gps_lng`, `ip_match`, `gps_match` (00005) | **silinmez** (§4.3); yeniden tanımlama riski hukuk sorusudur | kalır | `[N: mesai kaydı]` |
| Serbest metin (yönetici) | `transactions.note`, `transaction_reviews.note` (00005); `punch_claim_decisions.note` (00068) | silinmez (ekleme-yalnız); hukuk sorusu | kalır | `[N: mesai kaydı]` |
| İzin kaydı | `leave_records` (00144): `type_code`, `start_date`, `end_date`, `born_status`, `origin`, `location_id`, `department_id` | izin yılının bitiminden sonra silme ya da anonimleştirme; anlaşmazlık sürerken beklenir. Tablo **append-only** (`tappa_forbid_mutation`): yol bekçinin bilinçli istisnasını ister (kullanıcı kararı) | M16-61'in kapsamında | `[N: izin]` |
| İzin türü (sağlığa yakın) | `leave_records.type_code` — hastalık, doğum (GDPR md. 9) | izin kaydıyla aynı ya da önce; biçim hukuk sorusu | M16-61 | `[N: izin]` |
| Serbest metin (ret gerekçesi) | `leave_steps.reason` (00144) | boşaltılır (sağlık bilgisi içerebilir); append-only istisnası | M16-61 | `[N: izin]` |
| İzin adımı | `leave_steps` (00144): `step`, `created_by`, `created_at` | izin kaydıyla | M16-61 | `[N: izin]` |
| Dış akış ve holding izdüşümü | `site_punches.employee_name`, `employee_ref`, `employee_code` (00046); `punch_events.employee_ref`, `employee_code` (00048) — adı yalnız `site_punches` taşır | kalır — ekleme-yalnız (K-D; hukuk sorusu). **Adlı bedel (Q13 S6):** anonimleştirme bunlara dokunmaz — ad, kişinin eş işletmenin sahalarında çalıştığı vardiyaların `site_punches` satırlarında; ref ve kod `punch_events`'te ve bağlı bir sisteme (`/v1`, webhook, RMS) zaten gitmiş her şeyde kalır. Onay sayfası bunu yalnız doğru olduğu kişide iki koşullu cümleyle söyler (kişinin eş sahada bir holding kaydı; kişinin akış olaylarında referans ya da kod, ya da işletmede bir bağlı sistemin bugün ya da geçmişte varlığı) | kalır (K-D) | `[N: mesai kaydı]` |
| Denetim izi | `audit_log` | kalır — kişisel alan **değeri** taşımaz, yalnız alan adı (ADR 0052 K6) | kalır | — |

**Açık.** Süreler (`[N: …]`) ve her "hukuk sorusu" işareti Q13'ün hukuk turundadır. Kart A (kişi anonimleştirmesi) ve kart B (saklama
işi) bu tablodan yazılır; yazıldıklarında `personalPlaces` (`internal/domain/tenant/personaldetails_scan_test.go`) ve `leavePlaces`
(`internal/db/leave_test.go`) ayrılmış silme yerlerine kendi dosyalarını adlarıyla yazar.
