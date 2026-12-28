# Q13 hukuk kapısı — kapı belgesi — TASLAK (Q13 S8)

> 🔴 **TASLAKTIR. HUKUKİ GÖRÜŞ DEĞİLDİR. YAYIMLANMAZ.** **Kapı KAPALIDIR.** Bu belge kapıyı açmaz, hiçbir şeyi onaylamaz ve hiçbir
> anahtarı doldurmaz. Belgeyi okumanın tek amacı, `main`'den önce neyin hazır olduğunu, neyin beklediğini ve kimin karar vereceğini tek
> yerde görmektir.
>
> **Ölçüm tabanı (2026-12-27):** ortak dal `claude/ecstatic-goodall-u9wq6y` @ `caae65bc` (Q13 S1, S2, S3, S4, S6, S6b, S7; son migration
> 00187). `main` @ `95392f9e` (son migration 00117). Parti 27 (`q13-batch-27`) S5'i (`q13-s5-business-eraser` @ `16bb33b8`), `.invalid`
> alıcı kuralını (`q13-mail-invalid-recipient` @ `a26e19da`) ve bu belgeyi ortak dala alır; migration eklemez.

Eşlik eden belgeler: kişisel veri envanteri `docs/legal/data-inventory-draft.md`, operatör runbook'u
`docs/legal/erasure-runbook-draft.md`, eski binary okuması `deploy/README.md` *"Eski binary yeni şemada — Q13 (00181–00189)"*, ekran
metinleri `docs/plan/q13-approved-texts.md`.

## 1. Kapının maddeleri

| # | Madde | Durum | Kim karar verir / yapar | Kaynak |
|---|---|---|---|---|
| G1 | Avukatın Q13 cevabı (K-A ve K-D dahil, §2'deki sorular) | **bekliyor** | avukat | `docs/plan/open-questions.md` Q13; `docs/plan/m16-mobil.md` *"Hukuk cevaplarının etkisi"* |
| G2 | `main` için ayrı, tarihli KULLANICI sözü | **bekliyor** | KULLANICI | `deploy/README.md` *"Q13 hukuk kapısı"* |
| G3 | Üretim deploy onayı (`production` ortamının onaycısı) | **bekliyor** | KULLANICI; ajan asla onaylamaz | CLAUDE.md §10; `deploy/README.md` *"Dağıtım onayı"* |
| G4 | Kod: S1, S2, S3, S4, S6, S6b, S7 | **hazır** (ortak dalda) | — | `docs/plan/state.md` Q13-S1 … parti 26 |
| G5 | Kod: S5, işletme silicisi | **hazır** (parti 27, `16bb33b8`; iki göz ve odaklı delta ONAY); anahtar `TAPPA_BUSINESS_ERASURE` kapalı, açılışı ayrı KULLANICI sözü | — | `q13-s5-business-eraser`; `docs/plan/state.md` parti 27 |
| G6 | Ekran metinlerinin onayı | **hazır** (sayılan metinler): KULLANICI 2026-12-27'de bekleyenlerin hepsini onayladı; 0 bekliyor. M16-55'in sahip bölümü sayılmadı (§4) | KULLANICI (verildi) | `docs/plan/q13-approved-texts.md` |
| G7 | Kişisel veri envanteri (Q13 + M17, tablo başına) | **taslak hazır** (S8); BİLİNMİYOR hücreleri S5 ve avukatla dolar | avukat okur | `docs/legal/data-inventory-draft.md` |
| G8 | Operatör runbook'u, ortak dalın davranışıyla hizalı | **taslak hazır** (S8); S5 bölümü parti 27'de yazıldı | — | `docs/legal/erasure-runbook-draft.md` |
| G9 | Eski binary × yeni şema (00181–00187), dosya dosya | **yazıldı** (kod okuması, ölçülmedi) | — | README *"Eski binary yeni şemada — Q13"* |
| G10 | Geri alma provası 00181–00189'u kapsıyor | **00181–00188 hazır** (prova dalında): 00181–00188 provada uygulandı; 00188'in E5(3)'ü koşu `52286322500`'de (`1712f76e`) ölçüldü, `eb4615e8`'de koşu `52292919737` yine yeşil. **00189** (parti 28) provaya girdi: 4. adımdan önce üretimin ops rolü varsayılan yetkisi konur, sonra iki sütunun geri tutulması ve öteki sütunların okunması ölçülür; ölçüldüğü koşu `q13-batch-28b`'nin ucunun `m17-rollback-drill`'deki ilk koşusudur (kimliği parti 28 raporunda). Operatör yüzeyi (E6) provanın dışında, adlı bedel | koordinatör (prova dalı; onay 2026-12-28) | §3; README *"Eski binary yeni şemada — Q13"* |
| G11 | Reset ailesinin zamanlama testleri `main`'e gidecek uçta 3 ayrı koşuda yeşil | **bekliyor** (parti 25'in `main` koşulu) | koordinatör ölçer | `docs/plan/state.md` parti 25 |
| G12 | Gizlilik politikası yayımlanmış ve saklama süresiyle hakları söylüyor (GDPR md. 13(2)(a), (b)) | **bekliyor**: üretimde *"not published yet"* (son ölçüm 2026-11-04; sonra yeniden ölçülmedi) | avukat → KULLANICI (operatörün yasal yayını) | `docs/plan/state.md`, aktivasyon 1. adım notu; `docs/legal/privacy-draft.md` |
| G13 | `TAPPA_RETENTION_DAYS`'in değeri | **boş** (kapalı) | avukat süreyi verir, KULLANICI yazar (§2 soru 4) | README *"Q13 hukuk kapısı"* |
| G14 | Ops rollerinin canlı daraltması (`scoped-access.sql`'in yeniden koşusu: `confirm_to`, `transaction_voids.reason`) | **ertelendi** (betiğin koşusu); parti 28'in 00189'u yalnız aynı deploy'un iki **yeni** tablosunda iki sütunu iki ops rolünden geri tutar, var olan hiçbir yetkiyi değiştirmez (koordinatör kararı, 2026-12-28) | KULLANICI | `docs/plan/state.md` Q13-S2 satırı; envanterin ops notu |
| G15 | ADR 0051 §2.9'un `.invalid` alıcı kuralı | **hazır** (parti 27, `q13-mail-invalid-recipient` @ `a26e19da`; CI 52146350761 yeşil, güvenlik gözü ONAY) | — | ADR 0051 §2.9 m. 9 sonu; `internal/mail/compose.go` |

**Sayılar (2026-12-28, parti 28 ile).** 15 madde: 8'i hazır ya da yazıldı (G4, G5, G6, G7, G8, G9, G10, G15), 7'si bekliyor,
ertelendi ya da kapalı (G1, G2, G3, G11, G12, G13, G14). Kapı ancak 15'i birlikte kapanınca açılabilir, ve o zaman da yalnız G2'nin sözüyle.

## 2. Açık sorular — kim karar verir

İstenen altı soru:

1. **K6 satırı: `NULL` mu, silme mi?** S6 ve S7 alanları `NULL`'a çeker, satırı bırakır, çünkü `tappa_app`'in DELETE yetkisi yoktur.
   İşletme silmesinde (S5) satırın ne olacağı açıktır (`00187:22-23`). **Karar:** avukat (`NULL` yeterli mi); sonra KULLANICI.
   Silme seçilirse yolun kendi yetkisi ve `personalPlaces`'e bilinçli bir satır gerekir.
2. **`confirm_to` talep satırında mı kalır?** Silinecek kişinin düz adresi talep anında yazılır. Onay e-postası başarıyla gidince ya da
   iptalde `NULL` olur. En çok 5 deneme yapılır ve adres en çok 30 gün durur (ADR 0051 §2.9 m. 10). Üretimde migration'dan sonra ops
   rolleri bu sütunu okur, `scoped-access.sql` yeniden koşana dek (G14). **Karar:** avukat (30 gün ve düz metin kabul mü); KULLANICI
   (canlı ops daraltması).
3. **Bağlı satırlar kimlik üzerinden takma adlı mı kalır?** Üç durum var:
   - Kimlik tarafında `identity_erase_member` `admin_users.identity_id`'yi tarih için bırakır. Kimliği yalnız başka bağlı üyeliği yoksa
     anonimleştirir (`TestIdentityErase00186_AnIdentityWithAnotherLinkIsKept`). Başka bir işletmede üyeliği süren kişinin silinmiş
     satırı, o kimlik üzerinden yeniden bağlanabilir kalır.
   - İşletme silmesi `employees.admin_user_id` bağını kesmez (`00187:20-21`).
   - Kart anonimleştirmesi (S6) `admin_users`'a dokunmaz (Q13 U2): kişi aynı zamanda panel üyesiyse adı ve adresi üyelik satırında kalır.

   **Karar:** avukat (takma adlılık yeterli mi); sonra KULLANICI.
4. **Saklama gün sayısı.** `TAPPA_RETENTION_DAYS` (1–36500) boştur; kuru sayım süre seçmez. **Karar:** avukat süreyi verir, KULLANICI
   tarihli sözle yazar. Otomatik işin işletme listesi (`TAPPA_RETENTION_AUTO_TENANTS`) işletme başına ayrı bir KULLANICI sözüdür.
5. **`TAPPA_RETENTION_YEARS`'in sonraki sürümde kaldırılması.** S7'den beri okunmaz, ama `main`'in binary'si onu açılışta ister
   (`main:internal/config/config.go:500`). Manifestte bir sürüm daha durur. **Karar:** KULLANICI; geri dönüş hedefi onu artık istemediği
   sürümde (deploy kararı).
6. **Silinen işletmenin son döneminin faturası.** ADR 0051 §2.9 m. 9: *"askıdaki işletmenin faturası ayrıca M16-61'de ölçülür — fark
   varsa kart durur"*. **Ölçüldü (S5):** silinen ayda arşivlenen aktif personel faturalanır, sonraki ay 0
   (`TestBusinessEraserDB_BillingCountsTheArchivedStaffInTheErasureMonthAndNoneAfter`). **Karar: KULLANICI 2026-12-27'de verdi —
   normal faturala; kod değişmez** (ADR 0051 §11).

Repoda zaten açık olan, aynı hukuk turundaki sorular:

7. **K-A biçimi:** talep, 30 gün, anonimleştirme ve onay e-postası yeterli mi? — avukat (`docs/plan/m16-mobil.md`).
8. **K-D:** adsız kayıt delil midir? Ekleme-yalnız `site_punches` (ad) ve `punch_events` (ref, kod) adı taşımaya devam eder. — avukat;
   *"adlar da gitmeli"* derse KULLANICI (§4.3'ü bozmadan, ayrı bir izdüşüm).
9. **İsimsiz mesai kaydının süre sonunda silinmesi.** Buna kanıt sütunlarıyla (`source_ip`, GPS) yeniden tanımlama ve serbest metin
   notları da dahildir (`transactions.note`, `transaction_reviews.note`, `punch_claim_decisions.note`, `transaction_voids.reason`).
   S6 ve S7 bunları kapatmaz. — avukat.
10. **İzin türü ve ret gerekçesi** (`leave_records.type_code`, `leave_steps.reason`; sağlığa yakın, GDPR md. 9): süre ve biçim. — avukat.
11. **Geri dönüşte yeniden tanımlama** (README, 00181'in adlı bedeli). `main`'in binary'si anonim satıra yeniden bir
    **adres** ya da **entegrasyon referansı** yazabilir; adı yazamaz (`/v1`'in ad yazması arşivli satırı reddeder). `cb45e35f` hedefinde
    panelin `Rename`'i **adı da** yazabilir. Seçenekler: (a) adlı bedel olarak kabul et, geri dönmeden önce işaretli satırları say; (b) her rol için bu yazmayı
    reddeden ileri bir migration yaz (şema değişikliği, ADR ister). — KULLANICI.
    **Karar: (b) seçildi** (koordinatör onayı, kullanıcının yetkisiyle, 2026-12-28). **00188** (dal `q13-anon-belt-00188`; `main`'de değil,
    üretime uygulanmadı) anonim satırda adres ve referans yazmasını her rolde 23514 `employees_anonymised_identifiers_stay_cleared` ile
    reddeder; temizleme, aynı değer ve satırın kendi `'deleted-<id>'` yer tutucusu geçer (ADR 0051 §12, README *"Eski binary yeni şemada —
    Q13"*). `cb45e35f` hedefinde `Rename`'in yazdığı **ad** bu kemerin dışındadır. Eski binary'nin iki yazmaya 500 verdiği ve sayfa başlığını
    (*"We could not save that"*) çizdiği provada ölçüldü (koşu `52286322500` (`1712f76e`)); sayfanın öteki satırları okunmadı.

## 3. Geri alma provası — 00181–00189 kapsamı

**Güncelleme (2026-12-28):** genişletme sonradan koştu ve 00181–00187'yi uyguladı: koşular `52149782440` (`71a2bae3`), `52150964192` (`144888f6`), `52157292074` (`1ed0030b`), `52162298996` (`618a3d13`)
(çiftler `gh run view <id> --json headSha` ile okundu). E5(3) (betiğin numarası) eski binary'nin anonim satıra yazmasını ölçtü: e-posta 1,
referans 1; ad, personel kodu ve kişisel alanlarda 0 değişiklik (`/v1`'in ad yolu koşulmadı; ulaşılamazlığı eski ağaç okumasıdır,
`52150964192`'den beri). **00188** parti 28'de provaya girdi ve ölçüldü: koşu `52286322500` (`1712f76e`) — E5(3)'ün iki yazması 500, 23514
`employees_anonymised_identifiers_stay_cleared`, 0 yazılan sütun. **00189** parti 28'de provaya girdi (G10): betik eski veritabanına
`deploy/db/scoped-access.sql`'in `ALTER DEFAULT PRIVILEGES` satırını koyar, yeni ağacın migration'larından sonra iki ops rolünün
`transaction_voids.reason` ve `business_deletion_requests.confirm_to`'da yetkisiz olduğunu, öteki sütunları okuduğunu ve varsayılan
yetkinin başka bir yeni tabloya ulaştığını sorar. Aşağıdaki bulgu 2026-12-27'nin ölçümüdür ve tarihî kayıt olarak durur.

**Bulgu (2026-12-27): kapsamıyor.** Ölçüm 2026-12-27'de yapıldı: workflow ve betik `m17-rollback-drill` dalından okundu.

- **Ağaç.** `.github/workflows/rollback-drill.yml` yalnız `workflow_dispatch` ile ve `m17-rollback-drill` dalına push'ta koşar. Betik
  (`scripts/rollback-drill.sh`) ve workflow ortak dalda **yoktur**. Prova dalının tabanı `5def2ecf`'tir; dalın son migration'ı 00180'dir
  (`git ls-tree`). Son yeşil koşu `52095381362` `f92db592`'dedir. Bu yüzden *"yeni ağaç"* adımı (betiğin 4. adımı) 00118–00180'i uygular;
  00181–00187 hiçbir koşuda uygulanmadı.
- **Eski binary.** `main` (`ROLLBACK_OLD_SHA` = `95392f9e`, `ROLLBACK_OLD_LAST` = 117). Q13 için doğru hedef budur (README,
  *"Geri dönüş hedefi"*). Betik ortam dosyasına `TAPPA_RETENTION_YEARS=2` yazar; genişletmede bu korunmalıdır (§2 soru 5).
- **Yeni binary'nin koyduğu satırlar** (betiğin 5. adımı) yalnız 00176, 00178 ve 00180'in aktörsüz satırlarıdır, bir de yeni kapsamlı
  bir OAuth izni. Q13'ün hiçbir satır türü yoktur: işaretli kişi, parola ya da link, `password` kökenli davet, silme talebi, silinmiş
  üyelik ya da `'erasure'` ile arşivlenmiş bağlı satır.
- **Ön koşullar** (6. adım) yalnız Faz A, D ve F'nin README bloklarını keser. Q13 için README'de blok yoktur.
- **Eski binary'nin yazmaları** (8. adım) bir davet kabulü, bir parola sıfırlama ve bir çıkış dokunuşudur. Anonim bir satıra yazmayı
  denemez; README'nin adlı bedeli (§2 soru 11) ölçülmedi.
- **Operatör yüzeyi** provada hiç yoktur (betiğin başlığı *"WHAT IT DOES NOT PROVE"*). `op_reinstate_tenant`'ın sessiz no-op'u
  yalnız DB testinde ölçülür (`TestBusinessDeletion_ReinstateIsASilentNoOpWhileApproved`); eski binary'nin ekranının o çağrıya verdiği
  cevap ölçülmedi.

**Önerilen genişletme.** Hepsi prova dalında olur. `ci.yml`'e ve `deploy.yml`'e dokunmaz. `rollback-drill.yml` de değişmez, çünkü
tetikleyicisi ve adımları yeter. Onay bekler.

- **E1.** Prova dalı ortak dalın ucunu gerçek merge ile alır (rebase yok). S5 inince yeniden alır. Beklenen: *"applied N migrations
  above 117 (00118..00187)"*.
- **E2.** 5. adıma, sahip rolüyle ve ürün yazarlarının sütun biçiminde, şu satırlar eklenir:
  - (a) arşivli bir kişiyi `AnonymiseEmployee` ile `AnonymiseEmployeePersonalDetails`'in biçiminde işaretlemek; ya da ortama
    `TAPPA_RETENTION_DAYS` verip kartın gerçek `POST`'unu yapmak (yalnız provanın dev ortamı);
  - (b) bir işletmede `staff_password_signin = true`, bir `employee_passwords` satırı (özet pgcrypto'nun `crypt(…, gen_salt('bf', 4))`'ü)
    ile bir harcanmış ve bir canlı `employee_password_links` satırı;
  - (c) `origin = 'password'` bir davet (ortak dalda yazarı yoktur, M16-52);
  - (d) ikinci bir sentetik işletmede bir açık ve bir onaylı `business_deletion_requests` satırı, onaylı olanın işletmesi
    `customer_request` ile askıda;
  - (e) S5 inince silicinin gerçek yoluyla bir silinmiş işletme: `admin.erased`, `'erasure'` ile arşivlenmiş bağlı satır.
- **E3.** README'ye Q13 için iki salt-okuma sayım bloğu yazılır ve prova onları keser: işaretli satır sayısı (`anonymised_at IS NOT NULL`)
  ve onaylı-açık talep sayısı. Bloklar `BEGIN READ ONLY`, rol bekçisi ve `ROLLBACK` taşır, Faz F'nin sayımı gibi. Bugün yazılmadı,
  çünkü prova onları kesmeden yazılırsa denetlenmemiş SQL olur.
- **E4.** 7. adımın sayfa listesi şunları ister: anonim kişinin kartı (200, `ERROR` yok), askıdaki işletmenin panel cevabı (eski
  sürümün askı sayfası) ve silinmiş üyenin yönetici listesindeki satırı (E2 (e)'den sonra).
- **E5.** 8. adıma eski binary'nin iki yazması eklenir (numaralar önerinin kendisidir; uygulanan betikte (1) *"WRITE 4"*'ün 3. kısmı,
  E5(3), (2) *"WRITE 5"*'tir — bundan sonra her belge betiğin numarasını kullanır):
  - (1) anonim satıra e-posta yazmak. 00188'siz ağaçta sonuç 200 ve satırın yeniden adreslenmesidir; prova bunu bir **ROLLBACK
    BEDELİ** olarak basar ve sayar (ölçüldü: e-posta 1, referans 1; koşular yukarıda). §2 soru 11 (b) seçildi (00188). **Parti 28'de yapıldı; ölçüldüğü prova koşusu `52286322500` (`1712f76e`):**
    E5(3)'ün beklentisi *"500 + 23514 `employees_anonymised_identifiers_stay_cleared`, 0 yazma"*dır (betiğin *"WRITE 4"*'ü, `e5_refused`);
    geçen bir yazma provayı düşürür. Eski iki cümle — README'nin prova bölümündeki *"şemanın hiçbir kemeri bu yazmayı durdurmaz"* ve
    betiğin *"no belt of the new schema stops it"*'i — değiştirildi. Davet iptali bedeli adlı bedel olarak kalır.
  - (2) yeni bir davet. Satır `origin = 'employer'` okumalıdır.
- **E6.** Operatör yüzeyi provanın dışında kalır ve README'de adlı bedel olarak durur. İstenirse ayrı bir iş olarak eklenir.

## 4. Ekran metinleri — onay durumu

Kaynak `docs/plan/q13-approved-texts.md`. Metin onayı `main` ya da canlı için söz **değildir**.

| Parça | Onaylı | Bekleyen | Kim |
|---|---|---|---|
| S6, kartın anonimleştirme sayfası (`web/templates/pages/anonymise.go`) | 26 metin, olduğu gibi (*"tappa metinleri evet"*, 2026-12-26) ve *"role"* sözcüğü (*"role evet"*); `AnonymiseConnectedNote`'un yerine A seçeneği (güvenlik deltası MEDIUM-1; *"metinler"* EVET, 2026-12-27), kod parti 27'de A'yı taşır. **Çıkış maskesi: KULLANICI 2026-12-27'de karar verdi — A, maske yok** (avukatın 5(c) cevabı yeniden açabilir). B seçilmedi | — | KULLANICI (verildi) |
| S2, operatörün iptal kutusu | *"Cancel this deletion request"* (*"tappa metinleri evet"*, 2026-12-26; koordinatörün o karara dair mesajı etiketi adıyla anar). `q13-approved-texts.md:78-79` doğru; `docs/plan/state.md`'nin M16-55 ve Q13-S2 satırları buna göre düzeltildi | — | KULLANICI (verildi) |
| S2, kutusuz iptalin ret cümlesi (`internal/handler/operator/render.go:594`) | 1 cümle (`problemDeletionCancelUnconfirmed.Message`, *"Cancelling a deletion request can lift … Nothing was changed."*; *"metinler"* EVET, 2026-12-27); başlığı var olan *"The box was not ticked"*'i kullanır | — | KULLANICI (verildi) |
| S7, saklama sayfası (`web/templates/pages/retention.go`) | 25 metin: 9 sabit, 3 açıklama cümlesi, 3 cümle, 6 biçimli cümlenin 10 biçimi, tekil `RetentionRemaining(1)` dahil (*"metinler"* EVET, 2026-12-27); S6'dan aynen alınanlar | — | KULLANICI (verildi) |
| S5, işletme silicisi (`internal/domain/tenant/businesserase.go`, `ErasedName`) | 1 metin: *"Deleted person"* (*"metinler"* EVET, 2026-12-27) | — | KULLANICI (verildi) |
| M16-55, sahibin silme sayfasının sahip bölümü (K-A + K-D) | — | bayrağın arkasında; Q13 ve avukat onayına bağlı. Sayısı bu listede yok: **BİLİNMİYOR** | avukat → KULLANICI |

**Sayılar (2026-12-27, KULLANICI cevabından sonra).** 56 onay kaydı: 2026-12-26'nın 28'i (S6'nın 26 metni, *"role"*, S2'nin iptal
etiketi) ve 2026-12-27'nin 28'i (S7'nin 25 metni, S2'nin ret cümlesi, S6'nın A seçeneği, S5'in *"Deleted person"*'ı). Kodda duran
onaylı metin 55'tir: S6'nın eski `AnonymiseConnectedNote` cümlesi A ile değişti ve yalnız kayıt olarak durur. 0 çelişkili, 0 bekliyor;
B seçilmedi. M16-55'in sahip metni (K-A + K-D) sayılmadı ve avukatı bekler. Kural: sonradan giren her sözcük, KULLANICI cevap verene dek
`q13-approved-texts.md`'de *"AWAITING USER APPROVAL"* olarak ayrı yazılır.
