# ADR 0054 — RMS ↔ Taptime veri sahipliği ve Faz F (M17)

- **Durum:** **Kabul edildi (2026-12-24, kullanıcı, koordinatör aracılığıyla).** Kullanıcının cevabı: *"Hepsi önerildiği gibi"* — her maddede öneri seçildi; maddeler
  aşağıda **KARAR** olarak yazılıdır. Q79 (D1–D6) kapandı. Canlıya çıkış, `main`'e birleştirme ve her işletme anahtarının açılması
  ayrı birer kullanıcı sözü ister; bu kabul onları vermez.
- **Tarih:** 2026-12-24 (taslak ve kabul) · **Plan:** [m17-ik.md](../plan/m17-ik.md) Faz F (M17-42 … M17-48) · **Dal:** `m17-42-decisions`
- **Üst karar:** [ADR 0052](0052-ik-modulu.md) açık konu 1. K1–K6'yı ve Ç1–Ç7'yi değiştirmez. Numara 2026-12-24'te bütün uzak dallarda
  ölçüldü: son ADR `0053`.
- **Kaynaklar:** HR-REF §5.1–§5.4. Belgeler repoda yoktur (depo public); seçenekler Tappa'nın gereksinimi olarak yeniden yazılır, bölüm
  numarasıyla anılır.
- **İlgili:** CLAUDE.md §4.3, §4.5, §4.6, §5, §7, §9 · ADR 0028 (K-6, §4, §8) · 0032 · 0045 · 0047 · 0053 · Q75, Q79.

---

## 1. Bağlam

Bugün (v1) RMS kayıt sistemidir, Taptime dokunuş kaynağıdır: birimler ve çalışanlar `/v1` ile RMS'ten gelir, dokunuşlar `/v1/punches`
akışıyla RMS'e gider, düzeltmeler (manuel kayıt, eksik saat talebi) yalnız RMS'te yapılır ve Taptime'daki düzeltme akışa girmez
(ADR 0028 K-6). M17'nin A–E fazları Taptime'a kendi vardiya planını, iznini, çalışılan saatini ve fazla mesaisini verdi. İki sistemi
birlikte kullanan bir işletmede her veri türünün **tek bir sahibi** olmalıdır; öteki okur. Kaynak belge kararı açık bırakır (HR-REF §5.2,
§5.4).

**Kapsam:** kararlar yalnız **RMS'e bağlı işletmeye** uygulanır. RMS'siz işletme Taptime'ın İK'sını bugünkü gibi kullanır. Bağlı
işletmenin işareti (işletme ayarı mı, `/v1` anahtarının özelliği mi) M17-42'nin kartında ölçülüp seçilir.

## 2. Kararlar

Karar dışı iki cevap aynı günden: departman RMS'ten gelmez, yalnız şube gelir (tek sayfanın 10. sorusu, (a)); bağlı işletmeye
duyuru metnini biz yazarız, yayından önce kullanıcı onaylar (11. soru, (a)). Yerleri M17-43 ve M17-46'nın kartlarıdır.

### D1 — Veri türü başına sahip

**KARAR (2026-12-24, kullanıcı, koordinatör aracılığıyla): (B).** Seçenekler: (A) RMS hepsine sahip, Taptime yalnız dokunuş · (B) bölünmüş · (C) Taptime İK'ya sahip.
Seçilen: (B).

| Veri | Sahip | Öteki sistem |
|---|---|---|
| Çalışan kaydı ve birim ataması | RMS | Taptime `/v1` ile alır (M17-43) |
| Lokasyon / birim | RMS | Taptime alır (bugünkü `PUT /v1/locations`) |
| Vardiya planı | RMS | Taptime salt okur gösterir (D5, M17-44) |
| İzin isteği | Taptime (çalışanın isteği, müdürün onayı) | onaylı izin RMS'e (D2, M17-45) |
| Eksik saat talebi ve düzeltme | Taptime | düzeltilmiş kayıt RMS'e (D3, M17-46) |
| Çalışılan saat ve fazla mesai | RMS | Taptime'ın sayfaları bilgi amaçlı (D4) |
| Hafta kilidi | RMS | Taptime'a itilir (D6, M17-47) |

Gerekçe: Taptime'ın talep kartı (M15) ve izin yolu (M17 Faz C) çalışanın telefonda kullandığı yüzeylerdir; RMS'in doğrulanmış hesabı
yerinde kalır; (C)'nin göçü en büyüğüdür.

### D2 — Çalışan izni Taptime'dan ister mi

**KARAR (2026-12-24, kullanıcı, koordinatör aracılığıyla): (a).** (a) evet, onaylı izin RMS'e akar · (b) hayır. Seçilen: (a). Çalışan yüzeyine yeni bir ekran
demektir: tap ve sonuç ekranına eklenmez (CLAUDE.md §9); ekranın yeri ve metni ayrıca kullanıcıya sorulur.

> **Not — Tipin `/v1`'deki görünürlüğü (2026-12-25, koordinatör, U7; varsayılan):** `GET /v1/leave` yalnız `class`'ı
> (`rest | unpaid | paid`) döndürür, tip, gerekçe, not ve belge telde yoktur; sınıf SQL'de hesaplanır. Log yalnız kapalı
> hata sınıfını taşır; bir kapı reddi çıplak `gate`'tir. Tipin açılması 30 Aralık'ın kullanıcı seçeneğidir; önerilen biçim
> (S7 USER cevabına bağlı): ayrı kapsam, sahibin yeniden onayı. M17-20'nin kapalı liste taraması tek dosya istisnasıyla
> bilerek genişler (`internal/handler/api/leave.go`; M17-45, migration 00175).

### D3 — Eksik punch nerede düzeltilir

**KARAR (2026-12-24, kullanıcı, koordinatör aracılığıyla): (a), sevk hazır olana dek (c) geçici işletme ayarıyla.** (a) Taptime (talep + müdür onayı, akışla RMS'e) · (b) yalnız RMS · (c) işletme ayarı.
Seçilen: (a); M17-46'nın akışı inene dek (c) geçici ayar.

### D4 — Eşleştirme ve hesabın yetkilisi

**KARAR (2026-12-24, kullanıcı, koordinatör aracılığıyla): (a).** (a) RMS'in rakamı yetkilidir, Taptime'ın Work Hours ve Overtime sayfaları bağlı işletmede bilgi
amaçlıdır · (b) iki sistem aynı eşleme ve iş günü tanımıyla hesaplar, fark ölçülür. Seçilen: (a) — tek hesaplayan sistem (HR-REF §5.3/3).

### D5 — Vardiyanın görünürlüğü

**KARAR (2026-12-24, kullanıcı, koordinatör aracılığıyla): (a).** (a) RMS'ten salt okur itme · (b) Taptime'da düzenlenebilir. Seçilen: (a); bağlı işletmede
replace-day yazma yolu kapanır.

> **Not (2026-12-26, M17-44b; kullanıcı cevapları S1 (a), S2 ve S3, koordinatör aracılığıyla).** D5'in *"itme"*si
> `PUT /v1/employees/{ref}/shifts`'tir (kapsam `shifts:write`, migration 00177; onay cümlesi USER onaylı, bekleyen listede değil):
> bağlı sistem bir kişinin bir birimdeki tek haftalık günlerini replace-day olarak yazar, satırlar `source = 'api'` ve yazarsız doğar
> (00178). Bağlı işletmede panelin vardiya yazması kapanır; gün etiketleri ve izin Taptime'da kalır, izinli güne vardiya yazılmaz
> (`leave_on_day`). Planın haftası Pazartesi 00:00'da kilitlenir, `/v1` için de (`plan_week_begun`). Her başarılı yazma `audit_log`'a
> `shift_plan.replaced` yazar. `/v1` yüzeyi gün etiketlerinin kapalı alanıdır (Q94): yazarına `internal/domain/shifts`'i import
> etmeden, `internal/planwire`'ın tipleri (komut, kapalı ret ve arıza sınıfları) ve tüketici tarafı bir arayüzle ulaşır; tel paketi
> de kapalı alandır.

### D6 — Kilit yayılımı

**KARAR (2026-12-24, kullanıcı, koordinatör aracılığıyla): (a).** (a) RMS'in kilidi Taptime'daki panel yazmalarını durdurur; kilitli haftaya gelen geç dokunuş
**yazılır** ve `flag` ile kuyruğa düşer (CLAUDE.md §4.6) · (b) hayır. Seçilen: (a). Kilit M17-31'in hafta kilidi yolunda uygulanır;
tap karar motoruna girerse §5'in tablosu, `TestDecide_` vakası ve bu ADR'ye not gerekir — kart ölçüp seçer.

> **Not (2026-12-26, M17-47; kullanıcı kararı U6 "evet", koordinatör aracılığıyla).** Kilit karar motoruna **politika motorunun
> dışında tek bir adım** olarak girer (`internal/domain/tap/weeklock.go`, `lockedWeekReview`): RMS'ine bağlı ve parity anahtarı
> açık işletmede, kişinin ev biriminin dokunuş günündeki ya da önceki gündeki haftası kilitliyse ve motorun sonucu `ok` ise
> sonuç `flag`'dir — kilidin kaynağı (`work_week_locks.source`) sorulmaz: birim-haftanın en yeni olayı `lock` ise, işletme
> bağlanmadan önce panelden konmuş kilit de sayılır (eğilim daha çok incelemedir); kayıt yazılır ve kuyruğa düşer (CLAUDE.md §4.6). Başka hiçbir sonuç değişmez — `reject` (işletmenin `deny`'ı
> dahil), `ignored` (debounce önce gelir), `redirect` ve `flag` aynen kalır. Guardrail **değildir**: guardrail terminaldir, kanıt
> notlarını düşürür ve işletmenin `deny`'ını `flag`'e çevirirdi (K2). Korunan: `MatchedSid`, `Layer`, politika sürümü,
> `policy_context` (motorun girdisi; adım onun dışındadır), motorun notları ve güven puanı; kayıt notuna kilidin cümlesi eklenir
> (USER-approved 2026-12-26 (text page)). Adlandırılmış bedel: izde kural `allow` derken kayıt `flag`'dir; açıklaması nottadır. Okuma
> `checkin`'in karar işleminde, kişi kilidinin altında, işverenin bağlamında ve bir savepoint'tedir; düşerse sonuç motorunkidir
> ve kayıt yazılır. Birim anahtarı alınmaz, hata yükselten kemer fonksiyonu çağrılmaz, kilit beklemesi 5 sn ile sınırlıdır (bir
> migration'ın ACCESS EXCLUSIVE'i; 55P03 de düşen okumadır). Dokunuş yolu parity anahtarını yalnız bu adım için sorar, yön için asla
> (ADR 0052 K1'in bekçisi `TestParityKey_OnlyTheClosedListAsks`'e adlı istisna); okumadan sonra commit eden kilit M17-31'in
> geç sayacının işidir. Testler: `TestDecide_LockedWeekFlagsAnOkTapAndKeepsTheEngineTrail`,
> `TestDecide_LockedWeekChangesNoOtherOutcome`, `TestDecide_TheWeekLockFacts`,
> `TestCheckinDB_TheWeekLockStepReadsTheEmployersWeek`, `TestCheckinDB_AFailedWeekReadKeepsTheVerdictAndTheRecord`.

### K-6 — Düzeltmeler akışa girer mi (ADR 0028)

**KARAR (2026-12-24, kullanıcı, koordinatör aracılığıyla): iptal (a′) — aynı akışta aynı kaydın 2. sürümü; manuel kayıt (b) — ayrı okuma ucu (soru 11b (a2)).** (a) manuel kayıt, iptal ve onaylar `/v1` akışına sürüm numarasıyla girer · (b) ayrı uç, akış
değişmez. Seçilen: (a), ADR 0028'e tarihli notla. M17-46'nın ölçümünden sonra (2026-12-24) karar ikiye ayrılır: iptal (a)'yla
akışa girer; manuel kayıt (onaylanan eksik saat talebi dahil) (b)'yle ayrı bir okuma ucundan okunur, çünkü kapalı `channel`'da
değeri yoktur ve Q38 bu noktada korunur (M17-46'nın soru 11b'si, (a2) seçildi). İptal aynı akışta aynı kaydın 2. sürümüdür
(soru 11, (a′) seçildi; rehberin tekilleştirme kuralı yüzünden ayrı alan seçeneği iptali düşürür). Akış işletme başına bir anahtarın arkasındadır, varsayılan
kapalı (`dc kararı` 2026-12-24). `punch_events`'in yazar listesi kapalıdır (CLAUDE.md §4.3) ve **değişmez**:
iptal de bu listeden yazılır, `punch_feed` artık `transaction_voids`'tan da tetiklenir (00168). Yeni tetiklenme ve yazarın
okuma yetkisi kullanıcı onayı ister; kullanıcı ikisini açıkça onayladı (2026-12-24, kullanıcı, koordinatör aracılığıyla). 00168'in
yetkisi tam olarak şudur: `tappa_feedwriter`'a `punch_events`'te sütun düzeyi `SELECT` (`seq`, `status`, `recorded_at` ve
`created_at` hariç her sütun), `punch_events`'te `INSERT (version, status)` ve `tenants.feed_corrections_from`'da `SELECT`.
Anahtarın kendisi (sütun, CHECK'i `tenants_feed_corrections_need_rms` ve yazarı `op_set_feed_corrections`) M17-42'nin 00166'sındadır. Holding kaydı iptal edilemez, holding akışı değişmez. Düzeltme yeni
olaydır; eski olay değişmez.

### Q75 — Çalışan kodunun sahibi

**KARAR (2026-12-24, kullanıcı, koordinatör aracılığıyla): (a).** (a) kodu RMS verir ve tekilliğini RMS korur, Taptime olduğu gibi saklar · (b) Taptime tekil
anahtar koyar (kapalı hata koduna yeni kod: v1 sözleşme değişikliği). Seçilen: (a), M17-02'nin sayısı gelene dek; sayı gelince yeniden açılabilir.

## 3. Her seçenekte geçerli gereksinimler

- Kararlı dış anahtarlar, idempotent upsert, silme yerine pasifleştirme (HR-REF §5.3/1; ADR 0028 §8).
- Zaman: UTC an + lokasyonun saat dilimi; iş tarihi düz `YYYY-MM-DD` (HR-REF §5.3/5; CLAUDE.md §6).
- Tek iş günü tanımı: iki sistem hesaplıyorsa aynı kesim, geçmişi ve istisnası; D4 (a) ile yalnız RMS hesaplar (HR-REF §5.3/3).
- İzin ve gün tipi sözlüğü birebir: `leaverules.Codes()` (HR-REF §5.3/8).
- `/v1` alanları yalnız eklemeli; rehber EN/TR birlikte değişir (ADR 0028 §8, docs/api).
- Kişisel alanlar `/v1`'e çıkmaz (CLAUDE.md §7, `personaldetails_scan_test.go`).

## 4. Faz F kartlarına etkisi

> **Not — 2026-12-25: §4 ve §5'in D1'e hizalanması** (koordinatörün onayı, 2026-12-25).
> **D1 değişmez** (yukarıdaki tablo ve D2–D6 aynen geçerlidir). Bu iki tablonun beş satırı, D1'in Taptime'a verdiği iki veri
> türünde RMS'in Taptime'a **yazmasını** iş olarak bırakıyordu: izin isteği (D1 *"İzin isteği \| Taptime"*) ile karar ve iptal
> (D1 *"Eksik saat talebi ve düzeltme \| Taptime"*). Bu satırlar D1'e hizalandı; eski metin üstü çizili olarak yerinde durur:
> - §4'ün M17-45 satırı ve §5'in `origin` satırı: **M17-45 onaylı iznin okumasıdır** (Taptime → RMS; kapsam (ad önerisi `leave:read`, ad ve onay cümlesi kullanıcı onayına bağlı)); RMS izin
>   isteği yazmaz, `leave_records.origin`'e `api` eklenmez.
> - §4'ün M17-47 satırı ve §5'in talep onayı ve iptal yazma satırları: **M17-47 yalnız kilit yayılımıdır** (D6: RMS'in hafta kilidi
>   Taptime'a itilir; kapsam (ad önerisi `weeks:write`, ad ve onay cümlesi kullanıcı onayına bağlı); kilitli haftaya geç dokunuş yazılır ve `flag` olur). Onay, ret ve iptal Taptime'da kalır.
> - RMS'in izin isteği, karar (onay/ret) ve iptal **yazması D1'in dışındadır** ve hiçbir kart onu kapsamaz. 30 Aralık kullanıcı
>   paketinde yalnız bilgi satırıdır: *"RMS'in izin isteği, karar ve iptal yazması (U1–U3)"*. Kullanıcıya soru olarak
>   **sorulmaz**: D1 bu üçünü zaten cevaplar (koordinatörün kararı, 2026-12-25). Bir gün istenirse D1'in iki satırı değişir; bunun
>   için yeni, tarihli bir kullanıcı kararı gerekir.

| Kart | Gereken cevap | Not |
|---|---|---|
| M17-42 | D1 | bu ADR ve Faz F'nin ayrıntılı kartları; kod yok |
| M17-43 `/v1` çalışan alanları | D1, Q75 | birim yazması M17-08'in tarihli atamasını yazar |
| M17-46 düzeltmelerin akışı | D3, K-6 | ADR 0028 notu |
| M17-45 `/v1` izin | D2 | ~~`leave_records.origin` CHECK'ine `api`~~ — **2026-12-25:** onaylı iznin okuması; kapsam (ad önerisi `leave:read`, ad ve onay cümlesi kullanıcı onayına bağlı); RMS istek yazmaz (yukarıdaki not) |
| M17-44 `/v1` vardiya | D5 | (a) ise yalnız okuma |
| M17-44b `/v1` plan yazması | D5 | **2026-12-26:** bağlı sistemin replace-day'i, kapsam `shifts:write` (00177, 00178; D5'in notu) |
| M17-47 ~~onay/ret ve~~ kilit | ~~D4,~~ D6 | §4.6: geç dokunuş `flag` — **2026-12-25:** yalnız kilit yayılımı; kapsam (ad önerisi `weeks:write`, ad ve onay cümlesi kullanıcı onayına bağlı); onay, ret ve iptal Taptime'da (yukarıdaki not) |
| M17-48 kapanış | — | büyük koşu bir kez |
| M17-54 panelin bağlı alanları | D1 (kullanıcı U8, 2026-12-26) | bağlı işletmede ref'li satırın `/v1`'in yazdığı alanları (istihdam alanları, ödeme tipi, ref'li başka şubeye taşıma, ref'li şubenin adı) panelde salt okur; Go kapıları + 00179'un DB kemeri (00132 kalıbı, yalnız `tappa_app`, `/v1` kaynağı ve migration geçer). Adlandırılmış bedeller: işaret yarışı (`FOR SHARE` yok — işaretten hemen önceki tek yazma geçer), `employee_unit_assignments` kemersiz (taşımanın profil satırı kemerlidir), sahip rolünün elle yazması kemersiz. Metin tek sabitte, USER-approved 2026-12-26 (text page) (U8-b) |

## 5. A–E'den devir (M17-41 satır 13'ün okuması, 2026-12-24)

A–E kartlarının Faz F'ye bıraktığı maddeler. ✓ = bu taslakta yeri var; ✗ = yeri yok, M17-42 kartlara dağıtır (öneri sütunu).

| Madde | Kaynak | Bu taslakta | Önerilen yer |
|---|---|---|---|
| ~~`leave_records.origin`'e `api` (CHECK genişler)~~ | M17-20 | ~~✓ §4 M17-45~~ | ~~M17-45~~ — **2026-12-25:** kalktı; M17-45 okumadır, RMS izin isteği yazmaz (D1 *"İzin isteği \| Taptime"*, §4'ün notu; RMS'in yazması D1'in dışındadır; istenirse yeni, tarihli bir kullanıcı kararı ister) |
| Düzeltmeler akışta (K-6) | ADR 0052, ADR 0028 | ✓ K-6 | M17-46 |
| Çalışan kodu (Q75) | M17-05 | ✓ Q75 | M17-43 |
| ~~Talep onayı `/v1`'den~~ | M17-33 | ~~✓ §4 M17-47~~ | ~~M17-47~~ — **2026-12-25:** kalktı; talep kararı Taptime'da (D1, §4'ün notu; `/v1` kararı D1'in dışındadır; istenirse yeni, tarihli bir kullanıcı kararı ister) |
| `/v1` birim yazması tarihli atamayı yazar (sonraki Pazartesi) | M17-08 | ✓ §4 M17-43 (yalnız ilk yarı) | M17-43 |
| …ve birim kilidini `LockEmployeeForAPI`'den önce alır; `source = 'api'` satırı `tappa.admin_actor_source = 'api'`'ye bağlayan tetikleyici kolu ve `source` sütun yetkisi | M17-08 (güvenlik denetimi), M17-31 | ✗ | M17-43 (güvenlik sınırı: bu ADR'ye not) |
| Tipin `/v1`'deki görünürlüğü ve log kuralı (tip ve gerekçe loglanmaz); M17-20'nin kapalı liste taraması bilerek genişler | M17-20, Faz C devir notu: *"Faz F ADR'sinin konusudur"* | ✓ (D2'nin notu, 2026-12-25) | bu ADR (D2'nin yanına karar) + M17-45 |
| Pasif çalışana `active:true` = yeni satır (K-25); API'nin yönettiği satır panelden arşivden çıkarılmaz | ADR 0052, M17-07 | ✗ (§3 yalnız "pasifleştirme") | D1'in sonucu; M17-43 |
| Ad normalizasyonu `/v1` yazmalarında | M17-05, M17-06 | ✗ | M17-43 (D1 (B)'de RMS'in adı olduğu gibi saklanır mı) |
| ~~`/v1` iptal **yazma** ucu (aynı domain fonksiyonu)~~ | M17-29 | ✗ (K-6 yalnız okumayı kapsar) | ~~M17-47~~ — **2026-12-25:** kalktı; iptal Taptime'da, RMS v2 olayını okur (K-6; §4'ün notu; `/v1` iptali D1'in dışındadır; istenirse yeni, tarihli bir kullanıcı kararı ister) |
| `/v1`'in fazla mesai ucu | M17-38, M17-39, M17-40 *Kapsam dışı* | ✗ | D4 (a)'da bağlı işletme için gereksiz; bağsız işletme için ayrı soru |
| Bordro ihracı | M17-40 *Kapsam dışı* | ✗ | D4 (a)'da RMS'in işi; kart açılmaz ya da ayrı soru |
| Kişi kümesini çağırandan alan altı sorgunun yeni çağıranı kümeyi görünüme göre süzer (`ListOvertimePeople`, `ListOvertimePayPeriods`, `ListOvertimeRowUnits`, `ListOvertimeRowVenues`, `ListBusinessDayRowsOfPeople`, `ListLockedHomeWeeks`) | M17-41 güvenlik denetimi | ✗ | §3'e gereksinim; `/v1`'in her yeni okuyucusu |
| M17-43'ün kaldıracağı iki adlandırılmış bedel: `/v1`'in yerleştirdiği kişinin iznini yalnız merkez görür (M17-22); birim ataması olmayan kişinin Overtime satırını şube görmez, yalnız merkez (M17-40 seçim 4) | M17-22, M17-40 | ✗ | M17-43'ün kabulü (iki bedelin kalktığını bir test ölçer) |

## 6. Bedeller (kabul edilen kararların)

- Bağlı işletmede Taptime'ın vardiya düzenleme ve saat hesabı ekranları salt okur ya da bilgi amaçlı olur; iki tür işletme için iki
  davranış bakımı gerekir.
- RMS tarafında akışın sürümlü düzeltme olaylarını okuyan bir uyarlama gerekir (K-6, iptal); manuel kayıt için ayrı okuma ucunu okuyan ikinci bir uyarlama (K-6 (b), soru 11b (a2)).
- D2 (a) çalışanın gördüğü yeni bir ekrandır; metni ve yeri ayrı bir §9 kararıdır.
