# M17 — İK modülü: çalışan kartı, vardiya planı, izin, çalışılan saat ve fazla mesai

> **Durum:** plan, Faz 0. **ADR 0052 kabul edildi (2026-12-09).** Kod yok, `main`'e birleştirilmedi. Canlı durum yalnız
> [state.md](state.md)'dedir; bu dosyaya "yapıldı" yazılmaz.
>
> **Karar belgesi:** [ADR 0052](../adr/0052-ik-modulu.md). Kartlar ADR'nin sözlüğünü kullanır: **K1–K6** kullanıcının altı
> kararı, **Ç1–Ç7** çatışmasız maddeler, *"açık konu N"* = ADR 0052 §4.
>
> **Kaynaklar:** müşterinin referans İK uygulamasının (RMS) iki belgesi — **HR-REF** (*HR Processes Reference*, §0–§5) ve
> **PAGES** (*Shifts & Work Hours Pages — Build Spec*, §A–§D). İkisi de **repoda yok**. Depo public olduğu için kopyalanmaz;
> kartlar kuralları Tappa'nın gereksinimi olarak yeniden yazar ve bölüm numarasıyla anar. *"HR-REF §4.7/10"* = §4.7'nin 10.
> maddesi. Yapıcı belgeyi kullanıcıdan ya da orkestratörden alır, repoya koymaz.
>
> **Atıf kuralı:** kırmızı çizgiler hep **"CLAUDE.md §4.x"** diye anılır. `file:line` atıfları `main` `14ce659`'e göredir; yapıcı
> kendi turunda yeniden okur. **Doğrula** = planı yazan doğrulamadı, kart ölçer.
>
> **Test adı kuralı:** `TestEveryNamedTestExists`, reponun metin dosyalarında geçen her `Test…` adının gerçekten var olmasını
> ister. Bu belge yalnız **var olan** testleri adlandırır. Yeni testler **tarif edilir**, adlarını yapıcı koyar. PAGES §D'nin
> vaka kimlikleri (WH-06 gibi) test adı değildir. Tablo testine satır adı olarak girer (ör. `name: "WH-06 single switch"`).
>
> **Kart numaraları:** ID'ler yeniden kullanılmaz ve yeni kart sıradaki boş numarayı alır (`README.md` *"Görev ID şeması"*).
> 2026-12-09 düzeltme turunda Faz A'ya üç kart eklendi: **M17-49, M17-50, M17-51**. Dosyada ve yürütmede M17-04'ten önce
> dururlar. (Sonraki düzeltme turlarında yeni kart eklenmedi.) M16'da Faz G kartlarının F'den sonra numaralanıp önce yürümesi bunun emsalidir. Faz A'nın yürütme sırası *Kart
> listesi*'ndedir.
>
> **Kart ayrıntısı kuralı:** Faz 0 ve Faz A kartları **tam** yazıldı. Faz B–F için yalnız **kart listesi** var: ID, başlık, tek
> satır kapsam, kaynak bölümleri, D testleri. Ayrıntı her fazın başında yazılır. M16 emsali: Faz G ve H kartları kendi fazlarının
> başında açıldı. Fazın ilk kartı, önceki fazın ölçümleriyle listeyi düzeltebilir; düzeltme tarihli bir blokla yazılır.
>
> **Sevk:** her faz kendi feature dalında biter. `main`'e birleştirme bir **deploy kararıdır** ve kullanıcınındır (CLAUDE.md §10).
> Faz A–C'nin şema ve ekranları, sahipten başka yöneticisi olmayan işletmede **saat ve kayıt davranışını** değiştirmez. Bilinen
> adlandırılmış istisnalar şunlar:
> - M17-08'den sonra geçmişte görünen bir lokasyon ya da departman silinemez;
> - M17-49'dan sonra bağlı bir yöneticinin kendi kaydına kararı reddedilir;
> - M17-07'den sonra arşivden çıkarma vardır.
>
> Panel sayfalarının bayt bayt aynılığı yalnız golden'ı olan yüzeyler için kanıtlıdır. Bugün bunlar:
> - Reports ve Anomalies (`TestHoldinglessPanels_AreByteIdenticalToTheGolden`, `TestHoldinglessViews_AreByteIdenticalToTheGolden`);
> - panel kabuğu (`internal/handler/panelbrand_golden_test.go`, `TestPanelBrand_AnUnbrandedChromeIsTheChromeBeforeWL8`);
> - işlemler ana sayfasının anahtar bütçesi bandı (`internal/handler/testdata/key-budget-golden`, `TestKeyBudgetBanner_AbsentAddsNothing`).
>
> Diğerleri için M17-04'ün yeni golden'ları ve rota envanteri testi gelir. Parity yayını (Faz D sonu) ayrı bir kullanıcı kararıdır.

## Amaç

Tappa bugün giriş-çıkışın tek doğru kaynağıdır ve saati yön zinciriyle sayar. M17 bunun üstüne müşterinin referans İK
uygulamasının dört alanını ve üç sayfasını kurar:

- **çalışan kartı:** istihdam ve kişisel alanlar, dönemli ödeme tipi, arşiv ve arşivden çıkarma, tarihli birim ataması;
- **haftalık vardiya planı:** Shifts sayfası;
- **izin takibi:** tek model;
- **çalışılan saat + fazla mesai:** Work Hours ve Overtime sayfaları; saat hesabı index parity'ye geçer ve tek bir hesap yolundan
  okunur.

Ücret tutarı kapsam dışıdır (ADR 0052 §1.1, Ç6).

## Kaynaklar — alan → bölüm

| Alan | HR-REF | PAGES |
|---|---|---|
| Kavramlar, tasarım ilkeleri | §0.1–§0.3 | giriş (*"what Taptime's data model must support"*) |
| Çalışan kartı, birim, tarihli kayıtlar, yetki | §1.0–§1.5 | — |
| Vardiya planı (roster), şablon, plan kilidi, planlı saat | §2.1–§2.12 | §A.1–§A.14 |
| İzin, hak, kademeler, tatil | §3.0–§3.4 | §A.7.1 (gün tipi), §B.8.4 (hızlı izin) |
| Punch, iş günü, eşleştirme, uyarılar, elsewhere | §4.1–§4.3, §4.5.1–§4.5.2 | §B.1–§B.14 |
| Fazla mesai, hafta/ay, hafta kilidi | §4.4, §4.5.3, §4.6–§4.7 | §B.6, §C.1–§C.8 |
| Entegrasyon ve veri sahipliği | §5.1–§5.4 | giriş (*"How this fits with the RMS integration"*) |
| Kabul testleri | — | §D.1–§D.12 |

## Kullanıcı kararları (2026-12-09) — bağlayıcı

Kararların metni ve kaynakları [ADR 0052](../adr/0052-ik-modulu.md) §2.1'dedir. Kartlar bunları yeniden tartışmaz:

1. **K1 eşleştirme:** index parity, 5 dk süzgeci (out→in istisnasıyla), çapraz alan genişletmesi. Yön eşleştirmeyi
   belirlemez. Kaydedilen yön yalnız out→in istisnasında ve gün modalının görüntü eşleştirmesinde okunur, ayrıca iki inceleme
   uyarısını üretir. Bu yorum teyide açıktır, alternatifi motorun otomatik yönü D'dir (açık konu 13). Saat için tek hesap yolu
   vardır; varlık okuyucuları adlandırılmış istisnadır.
2. **K2 iş günü:** okuma anında çözülür. Kişi başına geçmiş + tek gün istisnası. Kilit erimi kuralı uygulanır. İki yorum
   teyide açık: kademe = kişinin varsayılanı; kesim dakika çözünürlüklüdür (tam saatli belgenin üst kümesi).
3. **K3 arşiv:** arşivden çıkarma vardır. Alt karar (teyide açık): eski oturum, cihaz ve davetler canlanmaz.
4. **K4 rozet renkleri:** belgedeki gibi. CLAUDE.md §9'a İK yüzeyleri için sayılı istisna gelir.
5. **K5 dışa aktarım:** PDF sunucuda üretilir (kütüphane ayrıca sorulur); XLSX stdlib ile.
6. **K6 kişisel veri:** belgedeki gibi tutulur; CLAUDE.md §7 log yasağına eklenir.

Çatışmasız maddeler (Ç1–Ç7) ve uygulanmayanların listesi (ADR 0052 §3) de kartları bağlar. **Özellikle şu üçü:**

- `transactions` satırına UPDATE ve DELETE yok. Silme = iptal tablosu (Ç3). Alan devri ve DST düzeltmesi yok (CLAUDE.md §4.3).
- Kilitli haftaya gelen dokunuş **yazılır** (CLAUDE.md §4.6).
- Biyometrik alan ve `verifyType` yok (CLAUDE.md §4.1).

## Çalışma modu (CLAUDE.md §10) — her kart için

- **Yapıcı + ayrı üçüncü göz.**
  - Her kartı bir yapıcı alt ajan (opus) uygular.
  - İşi yapmayan **ayrı** bir denetçi kabul kriterlerini tek tek doğrular.
  - Bulgu varsa düzeltilir ve **yeni** bir denetçi açılır.
  - **"Mercek: iki"** = ayrıca agent `tappa-security-auditor` koşar (şema, yetki, karar ya da hesap motoru, kişisel veri, güvenlik
    sınırı). **"Mercek: tek"** = yalnız üçüncü göz.
- **Büyük testler yalnız FAZ SONUNDA** (kullanıcı kuralı, 2026-10-08/09: *"her adımda test yapıp çok zaman kaybetme"*).
  - Tur içinde yalnız değişen testler `-run` ile koşar, artı saniyelik kapılar: `gofmt`, build,
    `bash scripts/redline-check.sh`.
  - Tam `-race`, `go test ./...` ve `make check` **faz kapanış kartında bir kez** koşar: M17-11, M17-19, M17-26, M17-37,
    M17-41, M17-48.
  - Bu kural her yapıcı ve denetçi brief'ine yazılır.
- **Her kart kendi commit'inde yeşildir.** Bir kartın kırdığı test o kartta düzeltilir.
- **`make gen`** her `.templ` ve `db/queries/*.sql` değişikliğinden sonra koşar.
- **Dal:** feature dalı. `main`'e birleştirme kullanıcının deploy kararıdır.

## Her kartın miras aldığı kısıtlar

- **CLAUDE.md §4.3.**
  - `transactions`'a yalnız INSERT yapılır.
  - Yeni bir **kanıt** sütunu yalnız INSERT'te yazılır; tarihsel satırlar NULL kalır; geri doldurma yapılmaz.
  - `transactions` ALTER'ları `SET LOCAL lock_timeout = '1s'` ile başlar. CHECK'ler `NOT VALID` eklenir, `VALIDATE` ayrı bir
    migration'dadır (`00044` deseni).
  - Yeni append-only tablolar `00021`'in desenini izler: REVOKE UPDATE/DELETE + satır tetikleyicisi + `*_no_truncate`.
    Tablo `internal/db/appendonly_truncate_test.go`'nun `truncateTargets` listesine eklenir.
- **CLAUDE.md §4.5 ve §6.**
  - Her yeni tablo §6'nın beşlisiyle doğar.
  - `REVOKE ALL … FROM tappa_app` yapılır, sonra yalnız gereken fiil ve sütunlara açık `GRANT` verilir. UPDATE hep sütun
    listesiyle verilir.
  - Her yeni fonksiyonda `REVOKE ALL ON FUNCTION … FROM PUBLIC`.
  - Değişiklik `internal/db/privcatalog_test.go`'daki `privCatalogAllowed`'a **bilinçli** eklenir.
  - RLS izolasyon testi **filtresiz** yazılır.
  - Yeni tenant kapsamsız tablo, `op_*`, `holding_*`, `identity_*` ya da definer **yoktur**. Gerekirse kart durur ve sorar.
- **Sıcak tablo (`employees`, `transactions`).**
  - İndeks ayrı bir migration dosyasına konur ve kendi `lock_timeout`'unu taşır; büyük tabloda `CONCURRENTLY` (`deploy/README.md`).
  - `ADD COLUMN` sabit varsayılanla ya da varsayılansız yapılır (yalnız katalog işlemi). CHECK ve FK `NOT VALID` eklenir,
    `VALIDATE` ayrıca yapılır.
- **Hesap motorları saftır.** Parity, iş günü, hafta/ay, kontrat, izin kademeleri ve fazla mesai DB ve HTTP bilmez. Tablo bazlı
  testlerle kanıtlanır, PAGES §D vakaları birer satırdır. Kapsam hedefi `internal/domain/tap`'inki gibi **%90+** (CLAUDE.md §8).
- **Para ve saat hesabında `float` yok** (CLAUDE.md §6).
  - Kontrat saati `numeric(6,2)` saklanır, Go'da tamsayı yüzde-saate çevrilir.
  - Dakika = `(yüzde-saat × 60 + 50) / 100`, pozitifte yarım yukarı yuvarlanır. Örnek OT-06: 40,10 sa → 2406 dk.
  - Bir izin günü = `(yüzde-saat × 60 + 300) / 600`. Örnekler: 40 sa → 400 dk, 42 sa → 420 dk.
- **Tarihler `YYYY-MM-DD` değer türüdür.**
  - Gece yarısına kurulmuş bir `time.Time` kullanılmaz; mevcut `ledger.Date` yeniden kullanılır.
  - Hafta ve gün mantığı işletmenin diliminde (`tenants.timezone`) çalışır (HR-REF §0.3/2, §2.12/14, §3.4/17).
- **Kapsam her yazmada ve okumada sunucuda uygulanır** (Ç1). Arayüz yalnız gizler ya da kapatır (HR-REF §0.3/3).
  - Kapsam kipi açıktır (`all` | `locations`). Satırın yokluğu yetki vermez.
  - **Punch yazmalarının tek kuralı (ADR 0052 Ç1).** Manuel kayıt, iptal, `flag` kararı ve talep kararı için iki koşul birlikte
    gerekir: çalışanın punch'ın iş günü haftasının Pazartesi'sindeki birim ataması kapsamdadır **ve** punch'ın lokasyonu
    kapsamdadır.
    - Manuel kayıtta seçilebilen lokasyonlar kapsamla sınırlıdır.
    - Eş mekân satırına (`location_id` NULL) yalnız merkez dokunur.
    - Faz D'den önce (M17-28 gelene dek) punch'ın iş günü, satırın `business_day_start`'ından okunur; o yoksa işletme
      dilimindeki takvim gününden.
  - **ADR 0037'nin öz-karar kuralı** matrisin üstündedir. Bağlı yönetici kendi kaydına karar veremez, onu iptal edemez, kendi iş
    günü geçmişine, istisnasına ya da kesimine yazamaz, kendi kart alanlarını (`fixed_hours`, ödeme tipi, istihdam tipi, kayıt
    durumu) değiştiremez.
    - Kural her yerde **iki katmanda** zorlanır: alan kapısı ve DB tetikleyicisi (ADR 0037 §4).
    - Sahip `self_decided` damgasıyla geçer.
  - **Kipin DB kemeri.** Kipi `locations` olan yazanın manuel satırı `ok` olamaz. Manuel `flag`'e yalnız `owner` ya da `all` kipli
    biri karar verir (M17-49).
  - **Yeni aktör sütunları** (`voided_by`, `created_by`, `decided_by` …) `NOT NULL` doğar ve `(…, tenant_id) → admin_users`
    bileşik FK'si taşır. Bugünkü `reviewer_id` ve `entered_by` FK'siz durur (ADR 0037 §8); yenileri bu açığı tekrarlamaz.
  - **Kapsam okunamazsa 503.** Hiçbir hata yolu `all`'a düşmez.
- **Kişisel veri.** Kişisel veri taşıyan her yeni tablo, üretimin BYPASSRLS insan erişimi rollerinden (`tappa_readonly`,
  `tappa_readwrite`) aynı migration'da geri alınır. Yöntem: ADR 0051'in her rolü ayrı sınayan `DO` bloğu ve `scoped-access.sql`'e
  kalıcı istisna. ADR 0048 ve `scoped-access.sql` bu dalda yok, **doğrulanamadı**; blok rol yoksa bir şey yapmaz.
- **CLAUDE.md §7.**
  - Kişisel veri (M17-05'in listesi), oturum ve token değerleri log'a, hata mesajına ve `audit_log` `detail`'ine girmez.
  - Audit satırı değişen alanın **adını** taşır, değerini değil.
- **ADR 0025.** Yeni İK yazmaları `mountWriting`'in ana grubundadır, yani askıdaki işletmede reddedilir. İstisna listesini
  genişletmek kullanıcıya sorulur.
- **Tap, sonuç ve aktivasyon ekranlarına** M17'de **dokunulmaz** (CLAUDE.md §9). Tek aday M17-33'tür ve kullanıcı kararına bağlıdır.
- **Yeni bağımlılık önce sorulur** (CLAUDE.md §1). PDF için bkz. M17-18.

## Migration ve ADR numaraları

- **ADR:** M17'nin karar belgesi **0052**'dir. Ölçüm (`14ce659`, bütün yerel ve uzak dallar): `docs/adr/0052`+ yok; `0050`
  *Önerildi*, `0051` kabul edildi. `0048` hiçbir yerel ya da uzak dalda yok. `state.md` onu `origin/ops/tappa-scoped-access`
  dalında anar; **doğrulanamadı**.
- **Faz ADR'leri:** bir faz yeni bir güvenlik sınırı ya da şema kararı getirirse (ör. Faz A'nın kapsamı ve izin matrisi, Faz D'nin
  kilit görüntüsü ve yayın anahtarı, Faz F'nin veri sahipliği), kendi ADR'siyle başlar. Numara faz açılırken okunur.
- **Migration:** `main`'in son migration'ı **00117**. M16 Faz H planı (`m16-mobil.md` *"Migration ve ADR numaraları"*)
  **00118–00121**'i ayırmış durumda, ayrıca commit anında numara alacak iki kart var (M16-61, koşullu M16-56).
  - Bu yüzden M17'nin migration'larına burada **numara verilmez**. Aşağıdaki tablo içerik önerisidir.
  - Her kart açılırken bütün dalların son numarası **yeniden ölçülür**:
    `for b in $(git for-each-ref --format='%(refname:short)' refs/heads refs/remotes); do git ls-tree -r --name-only $b -- db/migrations; done | sort -u | tail -3`.
  - Depo goose'u `-allow-missing` olmadan koşar; yürütme sırası numara sırasıdır.
- **Q numaraları:** `open-questions.md`'nin son sorusu **Q59**. M17'nin açık soruları orkestratör tarafından **Q60**'tan itibaren
  açılır (M17-01).

| Kart | İçerik (öneri) | `Down` |
|---|---|---|
| M17-03 | `admin_users.scope_mode` (`all` \| `locations`, `NOT NULL DEFAULT 'all'`; mevcut satırlar `all`) ve `scope_epoch` (`NOT NULL DEFAULT '-infinity'`); `tappa_app`'e `SELECT (scope_mode, scope_epoch)`, `UPDATE (scope_mode)`; `BEFORE INSERT OR UPDATE OF role, unlinked_at` tetikleyicisi: sahibe `all`, canlanan yöneticiye `locations` + `scope_epoch`; kapsam tablosu (`admin_users` satırı × lokasyon, lokasyon FK `ON DELETE RESTRICT`). Kimlik tanımcısına yetki verilmez. "Son satır" tetikleyicisi yoktur | `locations` kipli satır ya da kapsam satırı varsa reddeder |
| M17-04 | `ALTER TABLE admin_users ALTER COLUMN scope_mode SET DEFAULT 'locations'` (şube yöneticisinin doğabildiği kartta) | varsayılanı `all`'a döndürür |
| M17-49 | ADR 0037 T148-1: `employees.admin_user_id` (sıcak tablo başına ayrı dosya, FK `NOT VALID`/`VALIDATE`, `CONCURRENTLY` indeks), bağ izi tetikleyicileri, karar tetikleyicileri (`transaction_reviews`, `punch_claim_decisions`, `transactions` manuel `BEFORE INSERT … WHEN (NEW.channel = 'manual')`). Manuel tetikleyici, yazanın kipi `locations` ise `ok`'u da reddeder | öneri (ADR 0037'de yazılı değil): bağ varken reddeder |
| M17-50 | `tappa_check_transaction_review`'ın yeni tanımı. Manuel satırda üç kural: karar veren `role='owner'` ya da `scope_mode='all'` olmalı; dört göz (`entered_by ≠ reviewer_id`); yazan karar verirse yalnız sahip olabilir (`self_decided`) | önceki tanımı birebir geri koyar |
| M17-05 | `employees`'e istihdam sütunları (ayrı dosya, `lock_timeout`, CHECK/FK `NOT VALID`) · kişisel veri tablosu · üç sözlük (pozisyon, şirket etiketi, istihdam tipi etiketi) · dönemli ödeme tipi tablosu · (karara bağlı) çalışan kodu sayacı | dolu değer ya da satır varsa reddeder |
| M17-05 | yukarıdaki CHECK ve FK'lerin `VALIDATE`'i | `NOT VALID` hâline döner |
| M17-07 | durum↔işten çıkış tarihi güvenlik ağı tetikleyicisi (`employees`, `lock_timeout`) | tetikleyiciyi düşürür |
| M17-08 | tarihli birim ataması (append-only) + bütün çalışanlar için başlangıç satırı | geri doldurma dışında satır varsa reddeder |
| M17-10 | yönetici tercihleri | tabloyu düşürür (yapılandırma, kanıt değil) |

## Bağımlılıklar

- **Faz sırası:** 0 → A → B ve C → D → E → F. Ayrıntı:
  - B (vardiya planı) ve C'nin şema ve kural kartları (M17-20…M17-22) A'dan sonra paralel yürüyebilir.
  - B'nin modal kartı (M17-17) C'nin bağlantı kartını (M17-23) bekler.
  - D, A'yı (birim, kapsam), B'yi (planlı vardiya, önerilen giriş) ve C'yi (gün modalındaki izin) bekler. E, C'yi ve D'yi bekler.
  - **F, ADR 0052 açık konu 1'i (D1–D6) bekler.** A–E onu beklemez.
- **ADR 0037'nin T148-1…T148-4'ü** (`employees.admin_user_id` bağı, öz-karar tetikleyicileri, manuel `flag` yazıcıları; backlog
  T148). Bugün yazılmadı: `employees`'te `admin_user_id` sütunu yok, manuel satır hep `'ok'` (`transactions.sql:596`), okundu.
  - **M17 Faz A'ya alındılar:** M17-49 (T148-1/2), M17-50 (T148-3 + Ç2 yazıcısı + kanal ayrımı), M17-51 (T148-4/6).
  - Üçü de **M17-04'ten önce** gelir. Şube yöneticisi M17-04'te doğar ve o anda `ok` yazamaz, manuel `flag`'e karar veremez.
  - Bu yüzden Faz A ile Faz D arasında açık bir pencere kalmaz.
  - ADR 0037 §10'un kart tablosu ve kabul kriterleri bu üç kartta geçerlidir.
  - **Faz A'nın başlama kapısı: *Açık sorular* #6 ve #7** (ADR 0052 açık konu 16, 17). M17-49 ve ona bağlı Faz A kartları iki
    soru cevaplanmadan başlamaz. Cevapsız geçici davranış yazılmaz, kodlanmaz, sevk edilmez.
  - Kapıdan önce yürüyebilenler: M17-03, M17-05, M17-09, M17-08, M17-10.
  - M17-49 ve M17-50 tek sevktir. Backlog T148 satırı orkestratörce
    *"M17-49…M17-51'e taşındı"* diye güncellenir.
- **İş günü yayın anahtarı kalıcı açık** (`TAPPA_BUSINESS_DAY_FROM`, ADR 0052 K2). Bugün öyle; değişirse Faz D durur.
- **PDF bağımlılık sorusu** (ADR 0052 açık konu 2) M17-18'den önce cevaplanır.
- **Talep kartı sorusu** (açık konu 3, §9) M17-33'ten ve parity yayınından (M17-37) önce cevaplanır.
- **Q13 / işletme silmesi (M16-61):** kişisel veri tablosu (M17-05) silme ve anonimleştirme yollarına girmeden üretime çıkmaz
  (M17-05 kabul kriteri).
- **M16 Faz H'nin migration numaraları:** yukarıda.

## Riskler

| Risk | Etki | Azaltma |
|---|---|---|
| Parity geçişi geçmiş haftaların rakamlarını da değiştirir | müşteri ve bordro tüketicisi (KF-RMS, issue #36'nın bordro hesaplayıcısı) sayıların "kendiliğinden" değiştiğini görür | işletme başına anahtar; açılıştan önce gölge ölçüm; panel duyurusu; rehber notu en az bir dönem önceden (M17-32, M17-37) |
| Kapsam kesişen bir değişikliktir; atlanan tek bir handler başka şubenin verisini sızdırır | §4.5'in tenant içi karşılığı: kişisel veri ve saat sızar | rota envanteri testi: sınıflandırılmamış rota kırmızı (M17-04); süzgeç sorguda, sınırdan önce |
| Kişisel veri log'a, audit'e, CSV'ye ya da `/v1`'e sızar | GDPR; depo public | ayrı dar yetkili tablo; §7 metni; tap yolu ve `/v1` sorguları tabloyu anmaz (tarama testi); audit yalnız alan adı (M17-05) |
| Kademe düzenlemesi kilitli haftaları sessizce yeniden kovalar | kilidin anlamı çöker | ADR 0052 açık konu 4; M17-28'in kararı; erim kontrolü kademe yazmalarına da uygulanır |
| Şube yöneticisi, manuel `flag` yazıcısından önce doğar | şube yöneticisi `ok` yazar, "şube ekler, merkez onaylar" boşa çıkar | M17-49…M17-51 M17-04'ten önce (Faz A); M17-49 ve M17-50 tek sevk; varsayılan `locations` M17-04'te |
| İptal parity'de saati artırır | şube yöneticisi bir molayı iptal ederek saati büyütebilir | belge gereği anında iptal; dört göz alternatifi açık soru (ADR 0052 açık konu 14); iptal `audit_log`'da ve geçmiş görünümünde; öz-iptal reddi |
| Kapsam satırının yokluğu "her şey" okunur ya da canlanan yönetici eski kapsamla döner | şube yöneticisi merkez olur | açık kip `all` \| `locations` (`locations` + sıfır satır = hiçbir şey); canlanmada `locations` + `scope_epoch`; lokasyon FK `RESTRICT`; kapsam okuma hatası 503 (M17-03, M17-04) |
| Holding manuel satırının kararı sahaya sızar | sahanın `site_punches`'ında işverenin kararı | şube yöneticisi holding manuel satırı yazmaz (kesin); bağlı merkez yöneticinin kendi holding kaydı kullanıcı kararıdır (*Açık sorular* #6) ve Faz A'nın kapısıdır — cevapsız geçici davranış yok (M17-50) |
| Holding satırının iptali sahaya yansımaz | işveren ve saha farklı saat görür | holding satırı (`site_*` dolu) M17'de iptal edilemez (M17-29) |
| Yeni yönetici merkez doğar | tanımcı kip sütununu anmadan yazar; varsayılan `all` olsaydı her yeni yönetici her şeyi görürdü | göçten sonra varsayılan `locations`, sahip için tetikleyici; "kapsam yok" uyarısı (M17-03, M17-04) |
| Sıcak tablo migration'ı kilitlenir | tap yolu bekler, kayıt zaman aşımına düşer (§4.6) | §6'nın sıcak tablo kuralı; `lock_timeout`; ayrı dosyalar |
| Holding eş mekânının adı için yeni bir okuyucu "gerekir" | §4.5 istisnası genişler (ADR 0027 §2: kullanıcı onayı) | yalnız mevcut kapalı liste (`holding_site_locations`); gerekirse kart durur |
| Palet istisnası palet testlerini kırar ya da kontrastı düşürür | §9 ihlali; erişilebilirlik | M17-16 `TestBrand_NoOffPaletteColourInAnySource` ve `TestPalette_TheGoCopyEqualsTailwindConfig`'i bilinçli günceller; WCAG kapısı |
| Work Hours grid'i büyük işletmede okuma bütçesini aşar | eksik satır yanlış toplamdır | `ReportEventCap` deseni: aşan kişi sayfadan çıkar ya da `truncated` taban olur (ADR 0046 §3); ölçüm M17-34 |
| Hacim | takvim | faz başına kapanış; B, C ve E'nin çoğu yeni ve izole; riskli fazlar A ve D |

## Kart listesi

| Faz | Kart | Başlık | Mercek |
|---|---|---|---|
| 0 | M17-01 | ADR 0052'nin kaydı, handoff ve roadmap metinleri, açık sorular | iki |
| 0 | M17-02 | Canlı taban ölçümü ve zincir↔parity gölge farkı (salt okuma) | iki |
| A | M17-03 | Şubeye bağlı yönetici: kapsam şeması ve izin matrisi | iki |
| A | M17-49 | Yönetici ↔ çalışan bağı ve öz-karar engeli (ADR 0037 T148-1/2) | iki |
| A | M17-50 | Manuel `flag` yazıcıları, kanal ayrımı, dört göz ve talep onayı (ADR 0037 T148-3 + Ç2) | iki |
| A | M17-51 | Bağ ekranı ve ADR 0037'nin kapanışı (T148-4/6) | iki |
| A | M17-04 | Kapsamın panelin her yüzeyine uygulanması | iki |
| A | M17-05 | Çalışan kartı şeması: istihdam ve kişisel alanlar, sözlükler, dönemli ödeme tipi | iki |
| A | M17-06 | Çalışan kartı ekranları ve kişi dizini | iki |
| A | M17-07 | Arşiv ve arşivden çıkarma (ADR 0010 değişikliği) | iki |
| A | M17-08 | Birim modeli ve tarihli birim ataması (geri doldurmalı) | iki |
| A | M17-09 | Hafta, ay ve kontrat yardımcıları (saf) | tek |
| A | M17-10 | Yönetici tercihleri (seçili birim, sütun görünürlüğü) | iki |
| A | M17-11 | Faz A kapanışı | iki |
| B | M17-12 … M17-19 | Vardiya planı — liste aşağıda | — |
| C | M17-20 … M17-26 | İzin — liste aşağıda | — |
| D | M17-27 … M17-37 | Work Hours ve tek hesap yolu — liste aşağıda | — |
| E | M17-38 … M17-41 | Fazla mesai — liste aşağıda | — |
| F | M17-42 … M17-48 | Entegrasyon — liste aşağıda | — |

**Faz A'nın yürütme sırası:** M17-03 → M17-05 → M17-09 → M17-08 → M17-10 → **[kapı: *Açık sorular* #6 ve #7]** → M17-49 →
M17-50 → M17-51 → M17-04 → M17-07 → M17-06 → M17-11. Gerekçeler:
- M17-49, M17-03'ün kip sütununu ve M17-05'in alanlarını okur (öz-kart kemeri M17-49'dadır).
- M17-04 seçili şubeyi M17-10'da saklar; probation eklemesi M17-05'in alanını kullanır.
- M17-07, M17-49'un öz-karar kuralını kullanır.
- M17-06'nın arşiv düğmeleri M17-07'nin, birim geçmişi M17-08'in, kapsamı M17-04'ün. M17-49 ile M17-50 aynı deploy'da çıkar. ADR 0037 §10'a göre bağlar varken T148-3 öncesine dönmek elle
girişi 500'e düşürür.

---

# Faz 0 — Kararlar

## M17-01 — ADR 0052'nin kaydı, handoff ve roadmap metinleri, açık sorular

- **Bağımlılık:** —
- **Kırmızı çizgi:** yok, hiçbiri değişmiyor. ADR 0052 §5.1 bunun analizidir. Etkilenen kurallar: §1, §5, §7, §9 (metinleri
  kendi kartlarında).
- **Araç:** ana oturum; kullanıcı teyidi · **Mercek: iki** (kapsam ve §4 analizi)
- **Commit:** `docs(adr): record the HR module decisions`

**Amaç.** Kapsam tersine dönüşünü ürün belgelerine yazmak. ADR 0052'nin teyide açık dört noktasını kullanıcıya sormak: K1
yorumu, K2'nin iki yorumu, K3 alt kararı. Açık soruları açmak.

**Kapsam ve değişen metinler.**

| Dosya | Bugün | Olacak | Kim |
|---|---|---|---|
| `docs/adr/0052-ik-modulu.md` | — | *Kabul edildi (2026-12-09)* | bu kart (yazıldı) |
| `docs/handoff.md` §3, konumlanma satırı | *"Bordro/izin/vardiya planlama MVP'de YOK."* | ücret hesabı yok; İK modülü (saat olarak) M17'de, ADR 0052'ye atıf | bu kart (yazıldı) |
| `docs/plan/roadmap.md` kilometre taşı tablosu | M17 satırı yok | M17 satırı: İK modülü, bu dosyaya bağlantı, 51 kart (plan) | orkestratör |
| `docs/plan/roadmap.md` *"MVP kapsamı dışında"* (`:110-115`) | *"bordro hesabı · izin/tatil yönetimi · vardiya planlama (scheduling)"* | *"bordro hesabı (ücret; saat hesabı → M17)"*; izin ve vardiya planlama listeden çıkar (→ M17) | orkestratör |
| `docs/plan/open-questions.md` | — | Q60+: bu dosyanın *Açık sorular* tablosundaki her satır (ADR 0052 açık konu 1–17, K1/K2 yorumları ve K3 alt kararının teyidi; açık konu 8 ve 9 M17 dışı ama numaralı) | orkestratör |
| `docs/plan/state.md` | — | M17 satırı ve oturum notu | orkestratör |

**CLAUDE.md bu kartta değişmez.** Her paragraf onu uygulayan kodla aynı commit'te değişir (M15-01 ve M16-01'in deseni). Gerekçe:
CLAUDE.md §5 *"kod bundan sapıyorsa kod yanlıştır"* der. Kodu olmayan bir §5 cümlesi, yazıldığı anda kodu yanlış ilan eder.

| CLAUDE.md paragrafı | Kart |
|---|---|
| §7 *"Asla loglanmaz"* — kişisel veri alanları | M17-05 |
| §3 dizin haritası — yeni paketler | doğduğu kart (M17-03, M17-09, M17-27 …) |
| §9 — İK rozetleri sayılı istisnası | M17-16 |
| §5 — iş günü geçmişi, istisnası ve dokunuş anı çözücüsü | M17-28 |
| §5 — manuel kaydın onayı (`flag` yazıcısı, dört göz, holding) | M17-50 |
| §5 — iptal | M17-29 |
| §5 — parity, tek hesap yolu, unutulan giriş ve çıkışın anlamı | M17-32 |
| §5 — talep kartının koşulu | M17-33 |
| §1 — PDF bağımlılığı (seçilirse) | M17-18 |

**Kabul kriterleri.**
- ADR 0052'nin durum satırı *Kabul edildi (2026-12-09)*.
- K1 yorumu, K2'nin iki yorumu ve K3 alt kararı kullanıcıya soruldu. Cevap ADR 0052'ye tarihli bir *"Kabul notu"* olarak
  yazıldı; cevaplanmayan *"açık — bloklar M17-xx"* diye işaretlendi.
- Bu dosyanın *Açık sorular* tablosundaki her satır (ADR 0052 açık konu 1–17 ve teyitler) bir Q numarası taşıyor; kartı
  blokladığı, kapı olduğu ya da öneriyle ilerlediği yazılı. Açık konu 8 ve 9 *"M17 dışı, karar bekliyor"* diye numaralı.
- #6 ve #7 kullanıcıya tablodaki metinle soruldu; cevap gelmeden M17-49 açılmaz.
- Roadmap ve handoff yukarıdaki tabloya eşit.
- Diff'te CLAUDE.md değişikliği yok.
- `go test -run 'TestEveryNamedTestExists' ./cmd/tappa/` yeşil; `bash scripts/redline-check.sh` temiz.

**Tuzaklar.**
- Depo public: kaynak belgelerden alıntı, müşterinin şirket ya da grup tanımı ve olay hikâyesi yazılmaz.
- Q satırında henüz yazılmamış bir test adı geçmez (`TestEveryNamedTestExists`).

## M17-02 — Canlı taban ölçümü ve zincir↔parity gölge farkı (salt okuma)

- **Bağımlılık:** M17-01
- **Kırmızı çizgi:** §4.5 (üretim verisine erişim), §7 (çıktıda kişisel veri yok)
- **Araç:** ana oturum + yapıcı · **Mercek: iki** (üretim verisine salt okuma erişimi bir güvenlik sınırıdır)
- **Commit:** `docs(plan): measure the HR module's baseline`

**Amaç.** Faz A migration'larının ve Faz D yayınının dayandığı sayıları canlıdan **yalnız sayı** olarak ölçmek.

**Kapsam — ölçülecekler.** Hepsi işletme başına ve yalnız sayı:
1. `admin_users`'ın rol dağılımı. ADR 0037 §1.3'ün sayıları hâlâ geçerli mi: sıfır yönetici varsa kapsamın göçü yoktur.
2. `employees`:
   - durum dağılımı;
   - `location_id IS NULL` sayısı (K-14, API'nin yönettiği; birimsiz kalacaklar, M17-08);
   - `department_id` dolu olanlar;
   - kişi düzeyinde `day_cutoff` dolu olanlar;
   - `employee_code`'un işletme içi tekrar sayısı ve NULL sayısı (açık konu 12);
   - `role` (unvan) metninin farklı değer sayısı (pozisyon sözlüğüne göç, M17-05).
3. `audit_log`'da `employee.moved` satırı sayısı: birim geçmişi denetim izinden geri kurulabilir mi (M17-08).
4. `day_cutoff`'ın şube ve departman düzeyindeki override sayısı (ADR 0052 açık konu 4'ün etki alanı).
5. `transactions`:
   - kanala göre sayı;
   - manuel satır sayısı;
   - bekleyen `flag` sayısı;
   - `punch_claims` ve kararları.
6. **Gölge fark:** son 8 haftada her işletmenin kaç kişi-gününde zincir (bugünkü `accumulate`) ile parity (ADR 0052 K1, bu
   ölçüm için geçici ve repoya girmeyen bir uygulama) farklı dakika verir; fark dağılımı (0, ≤15, ≤60, >60 dk).

**Yöntem.**
- Üretim verisine yalnız salt okuma yetkili bir kimlikle ya da yedekten geri yüklenmiş geçici bir kopyada erişilir (`make
  restore-check` zinciri, dev DB'ye dokunmaz).
- Hangi yolun kullanılabildiği kartta ölçülür. ADR 0048'in salt okuma ölçüm kimliği bu dalda yok ve **doğrulanamadı**.
- **Hiçbir satır, ad, e-posta, kod ya da kimlik değeri repoya, log'a ya da rapora girmez.** Yalnız sayı.
- Geçici gölge uygulaması ve sorgular bittiğinde silinir. Geri yüklenmiş kopya düşürülür.

**Kabul kriterleri.**
- Altı ölçümün sayıları tarihli bir tabloda bu kartın altına yazıldı. Her satır yöntemini ve zamanını taşıyor.
- Açık konu 12 için öneri (tekillik şimdi mi, partial mi, ertelenir mi) sayıyla yazıldı; karar M17-05'in.
- Gölge farkın dağılımı M17-32 ve M17-37'nin yayın önerisine girdi olarak yazıldı.
- Kişisel veri sızıntısı denetimi: çıktı dosyalarında ad, e-posta ve UUID taraması boş.
  `git status` yalnız bu kart dosyasını gösteriyor.

**Tuzaklar.**
- Geri yüklenmiş kopyada `tappa_app` ile değil sahip rolüyle koşan bir sorgu RLS'i atlar. Sayım için bu kabul edilebilir, ama
  ölçüm kimliği **yazamamalıdır**.
- Gölge parity'nin "doğruluğu" kanıtlanmış değildir. Bu ölçüm büyüklük içindir; motorun testi M17-27'nindir.
- Canlı ölçüm komutları `;` ile zincirlenmez; her adımın çıktısı ayrı okunur (`agent-brief.md` zsh ve migration dersleri).

---

# Faz A — Temel

## M17-03 — Şubeye bağlı yönetici: kapsam şeması ve izin matrisi

- **Bağımlılık:** M17-01, M17-02 (1. ölçüm)
- **Kırmızı çizgi:** §4.5, §6 · ADR 0031 (kimlik tabloları değişmez) · ADR 0037
- **Araç:** agent `tappa-db-migrator` (şema) + yapıcı (matris) · **Mercek: iki**
- **Commit:** `feat(adminauth): scope a manager to locations behind a fixed permission matrix`

**Amaç.** Bir panel yöneticisini bir ya da daha çok lokasyona bağlayabilmek. Kimin ne yapabileceğini tek bir saf fonksiyonda,
kodda sabit bir matrisle söylemek.

**Kapsam.**
- **Şema.**
  - `admin_users.scope_mode text NOT NULL DEFAULT 'all'` + `CHECK (scope_mode IN ('all','locations'))` ve
    `admin_users.scope_epoch timestamptz NOT NULL DEFAULT '-infinity'`.
    - Mevcut bütün satırlar `all` olur: bugünkü davranış; canlıda yönetici yok (ADR 0037 §1.3), M17-02 yeniden ölçer. Bu yalnız
      katalog işlemidir.
    - `tappa_app`'e `SELECT (scope_mode, scope_epoch)` ve yalnız `UPDATE (scope_mode)` verilir. `admin_users` bugün sütun düzeyi
      yetkiyle okunur (`00069:248-250`, `00017:379-381`, `:415-417`).
    - **Varsayılan bu kartta `all` kalır.** `SET DEFAULT 'locations'`, şube yöneticisinin ilk kez doğabildiği M17-04'ün
      migration'ındadır. Kapsam handler'lara uygulanmadan DB'nin yeni yöneticiyi "şube" sayıp handler'ın ona her şeyi göstermesi
      bu yolla önlenir.
  - **Kip tetikleyicisi:** `BEFORE INSERT OR UPDATE OF role, unlinked_at`.
    - `NEW.role = 'owner'` ise `scope_mode := 'all'`. INSERT dalı kapsam satırı silmez. Rol `owner`'a yükselince (UPDATE) kapsam
      satırları aynı işlemde handler tarafından silinir.
    - **Canlanma:** `OLD.unlinked_at IS NOT NULL AND NEW.unlinked_at IS NULL AND NEW.role = 'manager'` ise
      `scope_mode := 'locations'` ve `scope_epoch := clock_timestamp()`.
    - Kapsam okuması yalnız `created_at >= scope_epoch` olan kapsam satırlarını sayar.
    - Gerekçe: kimlik tanımcısı satırı yerinde canlandırır ve SET listesi kipi anmaz. İki yol var: davet kabulü
      (`db/migrations/00085_end_panel_sessions_after_twelve_hours.sql:766-778`) ve kimlik çözme (`00102:705`, `:803`,
      `:814-816`). Eski kapsamla dönmemeleri, tanımcıya DELETE ya da sütun yetkisi vermeden sağlanır: `NEW`'i değiştirmek yetki
      istemez ve ADR 0031'in matrisi genişlemez.
    - Kart iki yolun SET listesini ve hangi sütunun canlanmayı gösterdiğini ölçer. Gerekirse tetikleyicinin sütun listesine
      `identity_id` ya da `status` eklenir.
    - Sahibin bir sahibi yönetici yapmaya indirmesi (*"Make manager"*) kipi değiştirmez; açık bir eylemdir.
  - Yeni tenant tablosu, öneri adı `admin_user_scopes`: `tenant_id`, `admin_user_id`, `location_id`, `created_by`, `created_at`.
    - Bileşik FK'ler `(admin_user_id, tenant_id)` ve `(location_id, tenant_id)`. Lokasyon FK'si **`ON DELETE RESTRICT`**: kapsamı
      olan bir şube, kapsam kaldırılmadan silinemez.
    - `UNIQUE (tenant_id, admin_user_id, location_id)`.
    - §6 beşlisi. `tappa_app`'e SELECT, INSERT ve DELETE; UPDATE yok.
  - Kapsam yapılandırmadır, kanıt değildir. Her değişiklik `audit_log`'a yazılır.
- **Satırın yokluğu yetki değildir (ADR 0052 Ç1).**
  - `locations` kipinde, kapsam satırı **sıfır** olan yönetici hiçbir kapsamlı veriyi görmez. Bu yasal ve fail-closed bir
    durumdur; "son satır" tetikleyicisi yoktur.
  - `owner` hep `all` kipindedir ve kapsam satırı taşımaz.
  - `scope_mode = 'all'` yazan ifade aktör yetkisini kendi yükleminde taşır: yazan sahip ya da `all` kipli olmalıdır
    (`SetOwnAdminPassword` emsali, `db/queries/admins.sql:384`).
- **Anlam.** `owner` → kapsamsız. `manager` + `all` → **merkez**; bugünkü bütün yöneticiler böyledir. `manager` + `locations`
  → **şube yöneticisi**.
- **Oturum.**
  - Kip ve kapsam okunamazsa (DB hatası) istek **503** ile biter. Hiçbir hata yolu rolden ya da varsayılandan `all`'a düşmez.
  - `adminauth.Resolved` kipi ve kapsamı taşır. Okuma, oturum çözümlendikten **sonra**, `tappa_app` olarak tenant bağlamında
    sıradan bir RLS'li sorguyla yapılır.
  - `identity_*`, `resolve_identity_*` ya da definer yoktur. Kimlik tablolarına dokunulmaz.
  - Şube yöneticisinin bir **seçili şubesi** vardır (birden çok kapsamdan biri; tercih M17-10'da). Seçim yoksa her kapsamlı
    okuma **boş** döner, asla "her şey" değil (HR-REF §1.2.11).
- **İzin matrisi.** Saf bir fonksiyon: `(rol, kip, kapsam, eylem, hedef) → izin`. Yeni bir pakette ya da `internal/adminauth`
  içinde durur; kart seçer, CLAUDE.md §3 satırı aynı kartta yazılır.
  - Eylem kümesi kapalıdır. Kişi başına ek yetki yoktur (HR-REF §4.7/14). İşletmenin matrisi düzenlemesi M17'de yoktur.
  - Bugünkü owner'a özel kapılar aynen kalır (`mayEditAccount` `internal/handler/accountactions.go:95`, API anahtarları, fatura,
    dış referans, e-posta değişikliği).
  - **Punch yazmalarının hedefi** *"Her kartın miras aldığı kısıtlar"*daki tek kuraldır: çalışanın o haftaki birim ataması
    **ve** punch'ın lokasyonu kapsamda olmalı. M17-08 gelene dek atama yerine profil şubesi okunur.
  - **ADR 0037'nin öz-karar kuralı matrisin üstündedir** (M17-49): "izin var" sonucu bağlı yöneticinin kendi kaydında reddedilir.
  - Başlangıç matrisi kaynağın rol politikasından gelir (HR-REF §1.4, §2.11, §3.3.7, §4.6). Kart kesinleştirir; değişiklik
    tarihli blokla yazılır:

| Eylem | Sahip | Merkez yönetici | Şube yöneticisi |
|---|---|---|---|
| Çalışan oku / kart | ✓ | ✓ | kendi şubesi |
| Çalışan ekle | ✓ | ✓ | kendi şubesi; yalnız *probation*, ekleme formunun alanları zorunlu (HR-REF §1.3.5) |
| Çalışan düzenle, **taşı** (birim değişikliği), arşivle (deaktivasyon), arşivden çıkar | ✓ | ✓ | ✗ (HR-REF §1.3.5'in tablosu, §1.4: şube uygulamasında düzenleme ve arşiv yok) |
| Ödeme tipi oku / yaz | ✓ / ✓ | ✓ / ✓ | ✓ / ✗ (tip her zaman okunur; HR-REF §1.2.4) |
| Sözlükler (pozisyon, şirket, istihdam tipi etiketi) | ✓ | ✓ | ✗ |
| Yönetici kapsamı ve kipi | ✓ | ✓ (sahibe ve kendine değil) | ✗ |
| Vardiya oku | ✓ | ✓ | kendi şubesi |
| Vardiya planla, şablon, haftayı kopyala | ✓ | ✓ | kendi şubesi |
| Kapak vardiyası için başka şubeden kişi arama | ✓ | ✓ | vardiya planlama yetkisiyle (HR-REF §1.2.11 istisnası); sonuç yalnız ad, kod ve departman adı |
| İzin oku / işaretle / iptal | ✓ | ✓ | kendi şubesi |
| İzin onay ve ret; izin tipi, hak, tatil yönetimi | ✓ | ✓ | ✗ |
| Manuel punch ekle | ✓ (`ok`) | ✓ (`ok`) | kendi şubesi (`flag`, Ç2) |
| Holding eş mekânında manuel punch | ✓ (`ok`) | ✓ (`ok`; bağlı yöneticinin **kendi** kaydı *Açık sorular* #6'ya bağlı) | ✗ (kesin, Ç2) |
| **Dokunuş `flag` kararı** (`nfc`, `qr`, `qr_live`) | ✓ | ✓ | kendi şubesi (bugünkü yetki, kapsamla daraltılmış — Tappa eki, kart teyit eder) |
| **Manuel `flag` kararı** (`manual`) | ✓ (kendi yazdığına da: `self_reviewed_own_entry` — *orkestratör önerisi, kullanıcı itiraz edebilir*) | ✓ (yazanı değilse — dört göz) | ✗ |
| **Talep onay ve ret** | ✓ (onay manuel satırı `ok`) | ✓ (`ok`) | ret: kendi şubesi. **Onay: *Açık sorular* #7'nin cevabına bağlı** (seçenek (a) ✗; (b) ve (c) onay manuel satırı `flag` doğurur) |
| Punch iptali | ✓ | ✓ | kendi şubesi, anında (HR-REF §4.6; dört göz alternatifi açık soru) |
| Hafta kilidi | ✓ | ✓ | ✗ |
| İş günü geçmişi ve istisnası; **iş günü kademesi** (`locations`, `departments`, `employees.day_cutoff`) | ✓ | ✓ | ✗ (salt okunur; HR-REF §4.6 *"HR settings editors (head office)"*) |
| **Mekân kanıtı** (statik IP aralıkları, GPS ve yarıçap, Wi-Fi) | ✓ | ✓ | ✗ (ev IP'siyle §5 satır 6'da `ok` üretmesin; `locationactions.go:109`'da bugün rol kapısı yok — ADR 0037 §8) |
| **Plaket işlemleri** (montaj, değiştirme, sökme, kayıp/emekli) | ✓ | ✓ | ✗ |
| **Canlı QR ekranı** ekleme ve kaldırma | ✓ | ✓ | ✗ |
| Lokasyon ve departman oluşturma, adlandırma, silme | ✓ | ✓ | ✗ |
| Bağlı yöneticinin **kendi** kart alanları (`fixed_hours`, ödeme tipi dönemleri, istihdam tipi, kayıt durumu, `hire_date`, `termination_date`, kendi `day_cutoff`'u) | sahip: ✓ (`self_decided`) | ✗ (ADR 0037 kalıbı; fazla mesai, uygunluk ve yeniden kovalama doğurur) | ✗ |
| Work Hours dışa aktarım, Overtime sayfası | ✓ | ✓ | kendi şubesi |

**Dokunulan dosyalar ve tablolar.**
- `db/migrations/<yeni>_scope_managers_to_locations.sql`
- `db/queries/adminmembers.sql` (ya da yeni bir `adminscopes.sql`)
- `internal/adminauth` (`Resolved`)
- matris paketi
- `internal/db/privcatalog_test.go` (`privCatalogAllowed`)
- `internal/db/triggerexecute_test.go` (yeni tetikleyici: `EXECUTE` yalnız sahipte)
- CLAUDE.md §3 (yeni paket)

**Kabul kriterleri.**
- Tablo §6 beşlisiyle doğdu; `REVOKE ALL` + dar `GRANT`; `privCatalogAllowed` güncellendi. Filtresiz RLS izolasyon testi var:
  A tenant'ı B'nin kapsam satırını görmüyor.
- **Son satırı silmek yetki yükseltmez.** `locations` kipli bir yöneticinin son kapsam satırı silinince kip `locations` kalıyor
  ve her kapsamlı okuma boş dönüyor (gerçek Postgres testi).
- **Canlanan yönetici eski kapsamla dönmez.** İki vaka:
  - göç öncesi `refused`/`unlinked` bir `manager` satırı davet kabulüyle (`00085:766-778`) canlandırılıyor;
  - göç sonrası kimlik çözme yolu (`00102`) ve ardından yeniden bağlama.

  İkisinde de satır `locations` kipine ve yeni bir `scope_epoch`'a dönüyor; eski kapsam satırları sayılmıyor, okuma boş.
  Mutasyonlar: tetikleyicinin `unlinked_at` kolunu kaldırmak ya da okumanın `scope_epoch` yüklemini kaldırmak testi kırmızıya
  döndürüyor.
- Yeni bir `owner` satırı tetikleyiciyle `all`. INSERT dalı kapsam satırı silmiyor. Göç öncesi satırlar `all`. (Yeni `manager`
  satırının `locations` doğması M17-04'ün kabul kriteridir; varsayılan orada değişir.)
- **Kapsam okuma hatası 503.** Kip ya da kapsam sorgusu hata verince istek 503 dönüyor, `all` gibi davranmıyor (hata enjeksiyonlu
  test).
- **Şube silinince yönetici merkez olmaz.** Kapsamdaki tek lokasyonu silmek `ON DELETE RESTRICT` ile reddediliyor. Bugünkü silme
  yolu (`internal/handler/locationactions.go`) bunu 500 değil, açık bir cümleyle gösteriyor.
- Owner'a kapsam ya da `locations` kipi yazılamıyor. Rol yükselince kip ve kapsam aynı işlemde temizleniyor. İkisi için ret ve olumlu
  kontrol testi var.
- Matris saf ve tablo bazlı test edildi: her (rol × kip × kapsam durumu × eylem) bir satır, ayrıca hedef lokasyon kapsam içinde
  ve dışında, eş mekân satırı. Mutasyon: bir hücreyi çevirmek testi kırmızıya döndürüyor.
- **Bugünkü davranış değişmedi.** Kanıtlı olanlar bayt bayt aynı:
  - Reports ve Anomalies (`TestHoldinglessPanels_AreByteIdenticalToTheGolden`, `TestHoldinglessViews_AreByteIdenticalToTheGolden`);
  - panel kabuğu (`TestPanelBrand_AnUnbrandedChromeIsTheChromeBeforeWL8`);
  - anahtar bütçesi bandı (`TestKeyBudgetBanner_AbsentAddsNothing`).

  Golden'ı olmayan sayfalar için "aynı" iddiası bu kartta **yazılmaz**; kanıtı M17-04'ün golden'larıdır.
- ADR 0031'in imza katalog ve sütun matrisi testleri yeşil. `admin_users`'a eklenen `scope_mode` sütunu yalnız `tappa_app`'e
  açılıyor; kimlik tanımcısının (`tappa_identitydefiner`) ve çözümleyicilerin matrisi **genişlemiyor**. Matris testi sütunu listede
  görüyorsa bilinçli güncelleniyor; tanımcıya yetki gerekiyorsa kart durup soruyor (CLAUDE.md §4.5(3)).
- Kapsam ve kip değişikliği `audit_log`'a yazıyor (kim, hangi yönetici satırı, eski ve yeni kip, hangi lokasyon id'leri). Ad ve
  e-posta yazılmıyor.
- **Bu kartta şube yöneticisi doğmaz.** Varsayılan `all` kalır. Kip ve kapsam yazan arayüz ya da uç bu kartta açılmaz. Bu
  kartta `locations` kipine yalnız canlanma tetikleyicisi geçirir; kapsam handler'lara uygulanmadığı için canlanan bir yönetici
  M17-04'e kadar eskisi gibi **merkez gibi görür**.
  - Bu pencere adlandırılmış bir bedeldir. Canlıda yönetici yoktur (M17-02 ölçer).
  - M17-04 bu kartla aynı sevke alınırsa pencere kapanır (öneri).

**D testleri.** —

**Tuzaklar.**
- **Kapsam M17-04'e kadar hiçbir handler'a uygulanmaz.** Bu kartla şube yöneticisi yaratılabilseydi, her şeyi gören bir
  "şube yöneticisi" doğardı ve ürün yanlış bir vaat vermiş olurdu (Q47'nin düzeltme notu: bugün yönetici her şeyi yapar).
- `admin_users.role` CHECK'i (`00006:66`) **değişmez**; yeni rol değeri yok. Yeni bir rol değeri ADR 0031'in kimlik yüzeyine ve
  owner sayımına dokunurdu.
- Bir kimlik birden çok işletmenin üyesi olabilir (ADR 0031). Kapsam üyelik satırına (`admin_users`) bağlıdır, kimliğe değil.
- ADR 0037: bağlı yöneticinin öz-karar kuralı (M17-49) matrisin **üstünde** durur. Matris "izin var" dese bile öz-karar reddedilir.
- Canlanma tetikleyicisi tanımcının **iki** yolunu da yakalamalıdır. Yalnız `role` değişikliğine bakan bir tetikleyici
  canlandırmayı görmez (`00085`'in SET listesinde `role` yok).

## M17-49 — Yönetici ↔ çalışan bağı ve öz-karar engeli (ADR 0037 T148-1/2)

- **Bağımlılık:** M17-01, M17-03 (kip sütunu), M17-05 (öz-kart alanları ve aktör işareti), **kapı: *Açık sorular* #6 ve #7**.
  M17-50 ile **aynı deploy'da** çıkar (ADR 0037 §10: bağlar varken T148-3 öncesine
  dönmek elle girişi 500'e düşürür).
- **Kırmızı çizgi:** §4.3 (`transactions`, `transaction_reviews`, `punch_claim_decisions` satırları değişmez; yalnız tetikleyiciler),
  §4.5, §4.6, §6 (sıcak tablo)
- **Araç:** agent `tappa-db-migrator` · agent `tappa-security-auditor` · **Mercek: iki**
- **Commit:** `feat(db): link a manager login to their employee row and refuse self-decisions`

**Amaç.** ADR 0037'nin kabul edilmiş ama yazılmamış bağını ve DB engelini, şube yöneticisi doğmadan önce kurmak. Backlog T148'in
T148-1 ve T148-2'si bu karta taşındı.

**Kapsam.** ADR 0037 §4 ve §10'un T148-1 ile T148-2 satırları. Bu kartın bilinçli eki, M17'nin kip sütununu okuyan iki kemerdir
(aşağıda **M17 eki**).
- **Başlama kapısı: *Açık sorular* #6 ve #7.** Bu kart ve ona bağlı Faz A kartları (M17-50, M17-51, M17-04, M17-07, M17-06,
  M17-11) iki soru cevaplanmadan başlamaz. Cevapsız hiçbir geçici davranış yazılmaz, kodlanmaz, sevk edilmez. Gerekçe: ADR 0037'nin
  öz-kayıt `flag`'i ile holding sızıntısı arasındaki seçim kullanıcınındır.
- **Aynı sevk:** bu kartın manuel tetikleyicisi bağlı yöneticinin öz `ok`'unu reddeder. M17-50'nin `flag` yazıcısı olmadan sevk
  edilirse öz-kayıt her yerde reddedilir; bu da bir sapma olur. Bu yüzden iki kart tek sevktir.
- `employees.admin_user_id uuid NULL`, bileşik FK `(admin_user_id, tenant_id) → admin_users (id, tenant_id)`,
  `ON DELETE RESTRICT`.
  - Sıcak tablo başına ayrı dosya, ifade başına `lock_timeout`.
  - FK `NOT VALID` eklenir, `VALIDATE` ayrı işlemdedir. İndeks `CONCURRENTLY` kurulur (`00070` deseni).
- **Bağ izi:** iki tetikleyici, `AFTER INSERT … WHEN (NEW.admin_user_id IS NOT NULL)` ve
  `AFTER UPDATE OF admin_user_id … WHEN (OLD … IS DISTINCT FROM NEW …)`. `audit_log`'a `actor_id` NULL yazarlar.
- **Karar tetikleyicileri:**
  - `tappa_check_transaction_review` (`00005:324`) ve `tappa_check_punch_claim_decision` (`00068`) bağlı yöneticinin kendi
    kaydına kararını reddeder.
  - `transactions`'a `BEFORE INSERT … WHEN (NEW.channel = 'manual')` eklenir: bağlı yönetici kendi satırına `ok` yazamaz.
  - Tap yolu bu tetikleyiciyi çalıştırmaz: `WHEN` tanımdadır, tap INSERT'i fonksiyona girmez.
  - **M17 eki — DB kemeri** (ADR 0037 §4'ün *"alan kapısı ve tetikleyici"* deseni, ADR 0052 Ç2):
    - manuel tetikleyici, yazanın (`entered_by` → `admin_users`) kipi `locations` ise `ok`'u da reddeder: şube yöneticisinin
      satırı yalnız `flag` olabilir;
    - `tappa_check_transaction_review` manuel satırda karar verenden `role = 'owner'` **ya da** `scope_mode = 'all'` ister.
    - Kanal ayrımı ve dört göz M17-50'dedir; aynı tetikleyicinin sonraki tanımı orada yazılır.
  - **M17 eki — öz-kart kemeri:** `employees` ve ödeme dönemi tablosunda bir `BEFORE INSERT OR UPDATE OF <M17-05'in öz-kart
    sütunları>` tetikleyicisi.
    - Aktörü M17-05'in işlem yerel işaretinden okur. Aktör bağlı yöneticinin kendi satırıysa ve aktör sahip değilse reddeder.
    - Aktör de işaret de yoksa reddeder (fail-closed). Tap yolu `employees`'e yazmaz, bu yüzden tap'e değmez.
  - `SECURITY INVOKER` açıkça yazılır. Rol ve bağ tek ifadede, `FOR SHARE OF e` ile okunur (TOCTOU). `EXECUTE` yalnız sahipte.
- **Guardrail (T148-2):** `sys:no-self-review`'ın alan adı değişir, rolü okur, rol yoksa reddeder (fail-closed).

**Dokunulan dosyalar ve tablolar.** `db/migrations/<yeni>` (birkaç dosya; sıcak tablo kuralı), `internal/policy/guardrails.go`,
`internal/db/triggerexecute_test.go`, `internal/db/privcatalog_test.go`.

**Kabul kriterleri.** ADR 0037 §10'un T148-1 ve T148-2 test sütunları. ADR 0037 §10'un kabul kriterlerinden bu kart **1**'i
(DB katmanı), **3**'ü ve **4**'ü (iz yarısı) karşılar:
- Gerçek Postgres, `tappa_app`: üç yol × iki rol × bağlı/bağsız; onay ve ret ayrı ayrı.
- Filtresiz RLS testi var. Çapraz tenant FK'si reddediliyor.
- Tap kanalı manuel tetikleyiciyi tetiklemiyor (`nfc`, `qr`, `qr_live` ölçüldü).
- Bağ izi `audit_log`'da kalıyor ve silinemiyor.
- Bağsız hesabın davranışı (**sahip ve `all` kipli yönetici için**) bugünküyle aynı.
- M17 eki ölçüldü:
  - `locations` kipli bir yazanın `ok` manuel INSERT'i DB'de reddediliyor; `flag` geçiyor;
  - `locations` kipli bir karar verenin manuel satıra kararı DB'de reddediliyor; `all` kipli ve sahip geçiyor.
  - **Pozitif `ok` kuralı:** `entered_by` aktif bir yönetici satırına çözülmüyorsa (yok, başka tenant'ın, pasif) manuel INSERT
    reddediliyor; `ok` yalnız sahip ya da `all` kipli yazanda geçiyor.

  Her biri için alan kapısı atlanarak (doğrudan ifadeyle) ölçüldü.
- ADR 0037 §10 kabul kriteri **7**'nin adlandırdığı testler (tap motoru, uç durum ve panelin politika motorunu çağırmadığı
  testleri) değişmeden yeşil; tap ve sonuç ekranlarında diff yok.

**D testleri.** —

**Tuzaklar.**
- ADR 0037 §10 bu kartın uygulanmasını ister. Kart ADR 0037'nin kendi kalıbını genişletmez; tek eki M17'nin kip kemeridir. Kalıbın
  genişlemesi M17-50'nindir. Holding'deki öz manuel kaydın biçimi *Açık sorular* #6'nın cevabıdır; kart cevaptan sonra başlar.
- `employees` sıcak tablodur ve tap yolu her dokunuşta okur. ALTER'lar `lock_timeout = '1s'` ile başlar. Tetikleyici yalnız manuel
  kanalda koşar.

## M17-50 — Manuel `flag` yazıcıları, kanal ayrımı, dört göz ve talep onayı (ADR 0037 T148-3 + Ç2)

- **Bağımlılık:** M17-03 (matris), M17-49 (aynı deploy)
- **Kırmızı çizgi:** §4.3, §4.5, §4.6 (bekleyen manuel kayıt kaybolmaz, kuyrukta bekler), §5 (*"Manuel kayıt"*)
- **Araç:** yapıcı · agent `tappa-security-auditor` · **Mercek: iki**
- **Commit:** `feat(manual): write a manager's unapproved entry as flagged and split the review queue by channel`

**Amaç.** "Şube ekler, merkez onaylar" kuralını (ADR 0052 Ç2) şube yöneticisi doğmadan önce, veri ve alan katmanında kurmak.

**Kapsam.**
- **Yazıcılar** (T148-3): `InsertManualTransaction` (`db/queries/transactions.sql:488`) ve `InsertManualTransactionAtAnchor`
  (`:639`) `flag` yazabilir hâle gelir. `verdict` kuralı tek bir saf fonksiyondur:
  - **pozitif kural:** `ok` ⇔ hepsi birlikte:
    - `entered_by` aktif bir yönetici satırına çözülür;
    - yazan sahiptir ya da kipi `all`'dır, yani matriste *"manuel punch onayı"* yetkisi vardır;
    - satır bağlı yöneticinin kendi kaydı değildir (eş mekânda #6'ya göre);
    - yazan *"beklemeye gönder"*i seçmemiştir.
  - Bunlardan biri tutmazsa `flag`; `entered_by` çözülmezse ret. DB kemeri M17-49'dadır.
  - Beklemeye gönderme bir parametredir (PAGES §B.14/5'in isteğe bağlı otomatik onayı). Onay yetkisi olan kişi *"Save"* yerine
    *"Save for review"*ı seçebilir; arayüz M17-30'da.
  - Sahibin kendi kaydı `ok` doğar ve audit `detail`'ine `self_decided: true` yazılır (ADR 0037 §4).
- **Holding manuel satırı** (`InsertManualSiteTransaction`, `:609`):
  - **Kesin:** şube yöneticisi (kip `locations`) eş mekânda manuel kayıt yazamaz, alan kapısı reddeder. Sahip ve merkez
    yöneticinin satırı bugünkü gibi `ok` doğar. Bu ADR 0037 ile çelişmez.
  - **Bloklu — ADR 0052 açık konu 16 (*Açık sorular* #6):** bağlı merkez yöneticinin eş mekândaki **kendi** kaydı.
    - ADR 0037 bu kaydı `flag` ister (§9 soru 2 (a); §10'da T148-3 bu ifadeyi bir `flag` yazıcısı sayar; kabul kriteri 1).
    - Ama bekleyen bir holding manuel satırının kararı `site_punches`'a yansır (`00112:404-408`).
    - Seçenekler: (a) kayıt girilemez; (b) `flag` + `holding_feed`'in karar dalı manuel kanalı atlar (ADR 0027 değişikliği);
      (c) `flag` + saha işverenin kararını görür.
    - **Kapı:** kart #6 cevaplandıktan sonra başlar ve cevabı uygular. Geçici davranış yoktur.
    - Holding'de *"beklemeye gönder"* de #6'ya bağlıdır.
    - Cevap (b) ise holding tetikleyicisi değişir. Bu bir ADR 0027 değişikliğidir ve ayrı bir alt kart açılır. Cevap (a) ya da
      (c) ise `00112`'ye dokunulmaz.
  - DB kemeri: manuel tetikleyici holding satırında `flag`'i #6'nın cevabına göre kurar (M17-49'un tetikleyicisinin sonraki
    tanımı).
- **Talep onayı — bloklu kısım: ADR 0052 açık konu 17 (*Açık sorular* #7).**
  - Tasarım şu: şube yöneticisi kendi şubesindeki talebi onaylayabilir, onayın yazdığı manuel satır `flag` doğar ve merkezin
    kuyruğuna düşer. Talep kararı (`punch_claim_decisions`) şube yöneticisinin adıyla kalır.
  - **Bağımlılık notu:** çalışanın uygulaması ve tarayıcısı onaylı talebi *"Approved at …"* gösterir
    (`internal/domain/claim/open.go:36-41`, `:128-131`; Q50 (5) (b); Android metinleri). Ama saat merkez onaylayana kadar
    sayılmaz; merkez reddederse hiç sayılmaz ve talep tek seferliktir.
  - Bu ADR 0050'ye ve CLAUDE.md §9'a değer. **Kapı:** kart #7 cevaplandıktan sonra başlar ve cevabı uygular. (a)'da şube
    yöneticisi yalnız reddeder ya da iletir; (b)'de ADR 0050 ve CLAUDE.md §9 metni bu kartta ya da bağlı bir kartta değişir;
    (c)'de bedel kartta adlandırılır. Geçici davranış yoktur. Sahip ve merkezin talep onayı bugünkü gibi `ok` yazar.
- **Kanal ayrımı SQL'de:**
  - **Kuyruk.** `ListFlaggedForReview` (`db/queries/reviews.sql:116-135`) bir kanal sınıfı parametresi alır: dokunuş (`nfc`, `qr`,
    `qr_live`), manuel ya da ikisi. Handler sınıfı matristen verir. Kapsam süzgeci M17-04'te eklenir.
  - **Sayaç.** `CountPendingFlagged` (`:55`) aynı sınıfı alır.
  - **Karar ifadesi.** `InsertTransactionReview` (`:195-201`) manuel satırda yalnız çağıranın manuel karar yetkisi varken eşleşir.
    Yetki matristen gelen bir parametredir; yoksa sıfır satır döner ve açık bir ret gösterilir.
  - **Dört göz (kemer).** `tappa_check_transaction_review` manuel satırda `NEW.reviewer_id IS DISTINCT FROM t.entered_by` ister.
    İkisi de `admin_users` kimliği olduğu için aynı uzaydadır. Böylece yazdığı satıra sonradan merkez yetkisi alan biri de karar
    veremez.
    - **Tek istisna sahiptir** (*orkestratör önerisi — kullanıcı itiraz edebilir*). Karar veren `role = 'owner'` ise kendi
      yazdığı satıra karar verebilir.
    - Audit `detail`'ine **ayrı bir damga** düşer: `self_reviewed_own_entry: true`. ADR 0037'nin *"kendi kaydına karar"*
      damgası `self_decided`'dır ve iki olgu ayrı damgalanır.
    - Gerekçe: yazan kişi sonradan işletmenin tek onaylayıcısı olabilir. Yasak o satırı sonsuza dek kararsız bırakırdı; ADR 0037
      §2'nin sahip muafiyeti de aynı gerekçeyi taşır.
    - M17-49'un kemeri (karar veren `owner` ya da `all`) bu tetikleyicide birlikte durur.
- **Hata eşleme** (ADR 0037 §10 T148-3): tetikleyicinin yeni mesajları 500 değil, ayrı cümlelerle eşlenir. Atıflar
  `internal/domain/manual/manual.go`, `internal/domain/claim/decide.go`, `internal/handler/review.go`, `claimqueue.go`; yapıcı
  satırları yeniden okur.
- **CLAUDE.md §5 *"Manuel kayıt"* bu kartta değişir.** Değişecek içerik:
  - onay yetkisi olmayanın satırı ya da beklemeye gönderilen satır `flag` doğar;
  - bağlı yöneticinin kendi elle girişi `flag` doğar (ADR 0037);
  - manuel `flag`'e onu yazan karar veremez; sahip `self_reviewed_own_entry` damgasıyla verebilir;
  - şube yöneticisi holding manuel kaydı yazmaz; bağlı yöneticinin eş mekândaki kendi kaydı #6'nın cevabıdır.
  - Cümle **#6'nın cevabıyla birlikte** yazılır.
  - **Şart:** ADR 0037 §7 (*"'Manuel kayıt' maddesine bir cümle: kullanıcı onayı gerekir"*) ve §10 T148-6 (*"CLAUDE.md §5
    (onaylı metin)"*) gereği cümle **kullanıcının onayladığı metindir**. Orkestratör metni kullanıcıya sorar; onaysız metin
    yazılmaz, kart onay gelene dek `done` olmaz.

**Dokunulan dosyalar.** `db/queries/transactions.sql`, `db/queries/reviews.sql`, `db/migrations/<yeni>` (karar tetikleyicisinin
yeni tanımı), `internal/domain/manual`, `internal/domain/claim`, `internal/domain/review`, `internal/handler/review.go`,
`claimqueue.go`, `manualentry.go`, CLAUDE.md §5.

**Kabul kriterleri.**
- **Bugünkü davranış:** sahip ve `all` kipli yönetici için manuel satır `ok` doğuyor, bugünkü gibi. Holdingless golden'lar aynı.
- Matriste onay yetkisi olmayan bir aktörün manuel satırı `flag` doğuyor, kuyrukta görünüyor, beklerken sayılmıyor (`Awaiting`).
  Onay sayılıyor, ret sayılmıyor. Bu matris testinde bir sahte şube yöneticisi aktörüyle ölçüldü; arayüz M17-04'te.
- Onay yetkisi olan kişi *"beklemeye gönder"*i seçince satır `flag` doğuyor (parametre testi).
- Talep onayı #7'nin cevabını uyguluyor. (b) ya da (c) seçildiyse şube onayı `flag` manuel satır yazıyor ve merkezin onayıyla
  sayılıyor; (a) seçildiyse şube onayı reddediliyor.
- Holding:
  - şube yöneticisinin eş mekân manuel kaydı reddediliyor;
  - bağlı yöneticinin kendi kaydı #6'nın cevabını uyguluyor;
  - `site_punches`'a düşen satırlar cevabın öngördüğü şekilde ölçüldü. (a) ve (b)'de manuel karar sahaya hiç düşmez; (c)'de
    düştüğü ve adlandırıldığı ölçülür.
- Dört gözün sahip istisnası ölçüldü: sahip kendi yazdığı manuel `flag`'e karar veriyor (`self_reviewed_own_entry`); merkez
  yönetici kendi yazdığına karar veremiyor.
- Kanal ayrımı SQL'de:
  - manuel karar yetkisi olmayan çağıranın `InsertTransactionReview`'ı manuel satırda sıfır satır dönüyor;
  - kuyruk sorgusu sınıfa göre süzüyor;
  - dört göz tetikleyicisi yazanın kendi manuel `flag`'ine kararını reddediyor.
  Her biri için olumlu kontrol var.
- Ret izi (ADR 0037 §4): reddedilen deneme kayıt yazmıyor, geri almadan sonra tek bir audit satırı bırakıyor. Bu, ADR 0037 §10
  kabul kriteri **5**'tir.
- Bağlı sahip üç yolda (işaretli kayıt, talep, elle kayıt) geçiyor ve audit `detail`'i `self_decided: true` taşıyor. Bu, ADR 0037
  §10 kabul kriteri **2**'dir. Kriter **1**'in alan katmanı da burada sağlanır.
- CLAUDE.md §5 kullanıcının onayladığı metinle güncellendi; `go test -run 'TestEveryNamedTestExists' ./cmd/tappa/` yeşil.

**D testleri.** —

**Tuzaklar.**
- `InsertManualTransaction`'ın başlığındaki *"verdict = 'ok' IS A DECISION"* gerekçesi (`transactions.sql:517-530`) bu kartta
  bilinçli olarak güncellenir. Q18'in *"toplam onaya kadar eksik kalır"* bedeli onay yetkisi olmayan için kabul edilir
  (ADR 0037 soru 2 (a)).
- Talep onayının yeniden doğrulaması (ADR 0032 §C.3 — yeni çift gerçekten kapatır mı) değişmez; yalnız verdict değişir.
- Akış: manuel satırlar `punch_events`'e girmez (K-6). Bu kart onu değiştirmez.

## M17-51 — Bağ ekranı ve ADR 0037'nin kapanışı (T148-4/6)

- **Bağımlılık:** M17-49, M17-50
- **Kırmızı çizgi:** §4.5, §4.6 · CLAUDE.md §9 değil (panel)
- **Araç:** yapıcı · skill `tappa-brand` · **Mercek: iki**
- **Commit:** `feat(panel): link managers to their employee rows and close ADR 0037`

**Amaç.** Sahibin bağı kurduğu ekranı ve ADR 0037 §6'nın atlatma çarelerini kurmak. ADR 0037'nin kalıbının M17'deki genişlemesini
belgelere yazmak.

**Kapsam.**
- **T148-4** (ADR 0037 §9 soru 3 (a)):
  - Çalışan satırındaki *"Invite as manager"* formu önceden doldurur.
  - Yöneticiler sayfasında *"bağlı değil"* görünümü yer alır; bu, **aktif** satır üzerinden hesaplanır.
  - Onay ekranında iki tarafın adı ve adresi görünür, ayrıca *"bu bağ doğruysa N kez kendi kaydına karar vermiş"* bilgisi.
  - §6 çareleri:
    - bağlı yönetici kendi bağlı satırını deaktive edemez;
    - yetkili adresiyle satır ekleyemez;
    - bağ aynı adresle açılan yeni satıra taşınır.
  - *"N kaydı siz karar vermelisiniz"* bandı.
- **T148-6.** Rules ekranının planlı basamağı (T148-0'ın geçici metni, `internal/domain/tenant/rulebook.go`) kalkar. ADR 0004,
  0031 ve 0032'ye notlar; `open-questions.md`'nin ADR 0037 §10'da adı geçen satırları (orkestratör); kod yorumları.
- **ADR 0037'ye tarihli not** (bu kartta): kalıbın M17'deki genişlemesi. Not şu yedi noktayı listeler:
  1. manuel onay ve beklemeye gönderme (M17-50);
  2. kanal ayrımı ve dört göz, sahibin `self_decided` istisnasıyla (M17-49, M17-50);
  3. talep onayının `flag` doğurması (M17-50; *Açık sorular* #7'nin cevabına bağlı);
  4. iptal (M17-29);
  5. kişi düzeyinde iş günü yazması (M17-28);
  6. izin kararı (M17-22);
  7. bağlı yöneticinin kendi kart alanlarını yazamaması: `fixed_hours`, ödeme tipi dönemleri, istihdam tipi, kayıt durumu,
     `hire_date`, `termination_date` ve kendi `employees.day_cutoff`'u (M17-05, M17-06, M17-28; kemer M17-49). Gerekçe: bunlar fazla mesaiyi, uygunluğu ya da geçmişin yeniden
     kovalanmasını değiştirir.

  Not ayrıca **açık sapma adayını** adlandırır: bağlı yöneticinin eş mekândaki kendi manuel kaydı (ADR 0052 açık konu 16, *Açık sorular* #6).
  Kart #6'nın cevabından sonra başladığı için not cevabı yazar.

**Kabul kriterleri.** ADR 0037 §10'un T148-4 ve T148-6 test sütunları. ADR 0037 §10'un kabul kriterlerinden bu kart **4**'ün
ifade yarısını (iki pinli yazıcı) ve **6**'yı karşılar. Kriter 6: Rules cümlesi davranışla aynıdır; `Match`'i bağlı yönetici,
bağlı sahip ve bağsız hesapla koşan pin testi.
- Gerçek HTTP: sahip kapısı, 403 + iz, üç POST'un bağlı yöneticide kapanması, askıda bağ kurma.
- Taşıma ve seçim kuralı (`deactivated_at` `NULLS LAST`); API'nin bağı taşımaması.
- İki yazıcı tarama testi.
- `TestEveryNamedTestExists` yeşil.

**D testleri.** —

**Tuzaklar.**
- Bağ sahibin kararıdır, otomatik bağ yoktur (ADR 0037 §9 soru 3). Kapsamlı yönetici bağ kuramaz (matris).
- Rules ekranının guardrail sayısı ve *"cannot be switched off"* cümleleri ADR 0037 §10 T148-6'nın listesiyle doğrulanır.

## M17-04 — Kapsamın panelin her yüzeyine uygulanması

- **Bağımlılık:** M17-03, M17-05 (probation eklemesi), M17-08, M17-10 (seçili şube orada saklanır), **M17-49, M17-50, M17-51**.
  Şube yöneticisi bu kartta doğar; o anda `ok` yazamaz ve manuel `flag`'e karar veremez (M17-49'un kemeri ve M17-50).
  - **Varsayılan bu kartın migration'ında değişir:** `ALTER COLUMN scope_mode SET DEFAULT 'locations'`. Göçten sonra kimlik
    tanımcısının yazdığı yeni `manager` satırı kapsamsız ve `locations` kipinde doğar (M17-03'ün gerekçesi).
  - **Kişi düzeyi okuma ve davet:** kişinin şubesi bugünkü profil `location_id`'sidir (HR-REF §1.2.11'in "şubesi" güncel
    değerdir). Taşıma, düzenleme ve deaktivasyon şube yöneticisine kapalıdır (aşağıda).
  - **Punch yazmaları** (manuel kayıt, `flag` ve talep kararı) *"miras kısıtlar"*daki tek kurala uyar: o haftanın birim ataması
    (M17-08) **ve** punch'ın lokasyonu kapsamda olmalı.
- **Kırmızı çizgi:** §4.5 (tenant içi kapsam, kemer), §4.6 (kapsam dışı yazma 500 değil, açık bir ret)
- **Araç:** yapıcı · agent `tappa-security-auditor` · **Mercek: iki**
- **Commit:** `feat(panel): scope a branch manager to their locations`

**Amaç.** Panelin her okuma ve yazma yolunun şube yöneticisine yalnız kendi şubesini göstermesi ve yazdırması. Yöneticiler
sayfasında kapsamın kurulabilmesi.

**Kapsam.**
- **Rota envanteri.** `mountSections`, `mountWriting` ve onun askıda açık kardeş grubu, CSV, canlı QR ve onay yolları
  (`internal/handler/dashboard.go:59`, `:197` ve çevresi). Her rota üç sınıftan birine yazılır:
  1. *yalnız sahip veya merkez*;
  2. *kapsamlı* (hedef lokasyon ya da çalışan kapsamda olmalı);
  3. *kapsamdan bağımsız* — **ölçüt:** rota hiçbir lokasyona ya da kişiye bağlı veri okumaz ve yazmaz. Örnekler: kendi hesabı,
     çıkış, yasal sayfalar. İşletme geneli toplam ya da liste gösteren her rota bu sınıfa giremez; ya sınıf 1'dir ya sınıf 2.

  Sınıflandırılmamış bir rota testte kırmızıdır.
- **Kapsam süzgeci sorgunun içinde**, `LIMIT`'ten önce durur (HR-REF §3.3.7, §3.4/12). Kişi listesi, onay kuyruğu, talep kuyruğu,
  rapor, anomali, CSV, lokasyonlar ve plaketler, canlı QR ekranları ve telefon onayları buna girer.
  - Onay kuyruğu (`ListFlaggedForReview`, `db/queries/reviews.sql:116-135`) M17-50'nin kanal sınıfı parametresini kapsamla
    birlikte taşır.
- **Düzen sayaçları da süzülür.** Panel başlığındaki ve gezintideki sayaçlar (`CountPendingFlagged` — `reviews.sql:55` — ve
  benzerleri: bekleyen talep, bekleyen telefon onayı, anomali rozetleri) kapsamlı yöneticiye yalnız kendi şubesinin ve kendi
  kanal sınıfının sayısını gösterir. Başka şubenin varlığı bir sayaçla da sızmaz.
- **Kapsamlı yazmalar.** Şube yöneticisine açık olan yazmalarda hedefin kapsamda olduğu yazmanın **içinde** sınanır:
  - kendi şubesine çalışan ekleme (*probation*) ve davet;
  - manuel kayıt (`flag`), dokunuş `flag`'i kararı ve talep reddi (punch yazmalarının tek kuralı);
  - kendi şubesinin telefon onayı.

  Kapsam dışı hedef, var olmayan hedefle aynı cevabı alır. Böylece başka şubenin kişisinin varlığı sızmaz.
- **Şube yöneticisine kapalı yazmalar** (M17-03'ün matrisi, ADR 0052 Ç1). Bunlar *"yalnız sahip veya merkez"* sınıfındadır,
  kapsamlı değil:
  - çalışanın taşınması, düzenlenmesi, arşivlenmesi (deaktivasyon) ve arşivden çıkarılması — HR-REF §1.3.5, §1.4;
  - lokasyon ve departman yazmaları, mekân kanıtı (statik IP, GPS, Wi-Fi) — `saveVenue` (`internal/handler/locationactions.go:109`)
    bugün rol sınamaz, bu kart sınar;
  - plaket işlemleri (montaj, değiştirme, sökme);
  - canlı QR ekranı ekleme ve kaldırma;
  - iş günü kademesinin her düzeyi (`internal/handler/daycutoff.go:106` `mayChangeBusinessDay`'in şube, departman ve kişi
    kolu bugün her yöneticiye açık; bu kart onu sahip ve merkeze daraltır).
- **Yöneticiler sayfası.**
  - Sahip ve merkez yönetici bir yöneticinin kipini ve kapsamını kurar ya da kaldırır (`audit_log`). Kapsamlı yönetici başka
    yöneticinin kapsamını değiştiremez.
  - **Kapsamı kurulmamış yönetici** (göçten sonra doğan, `locations` kipli ve satırsız; M17-03) bu sayfada *"kapsam yok — hiçbir
    şubeyi göremez"* diye işaretlenir. Sahip ve merkez yönetici bunu görür ve bir dokunuşla şube atar ya da kipi `all` yapar.
- **Kapsam okuma hatası:** her kapsamlı yolda 503; hiçbir hata `all`'a düşmez (M17-03).
- **Seçili şube.** Birden çok kapsamı olan yönetici için panel başlığında bir şube seçici olur. Seçim M17-10'da saklanır.
- **Departmanlar:** ADR 0052 açık konu 5'in cevabına göre. Öneri: kapsamlı yönetici, şubesinin altındaki departmanları görür.
- **Group sekmesi (holding; `internal/handler/dashboard.go:93`, bugün iki rol):** şube yöneticisine ✗, yalnız sahip ve merkez
  (*orkestratör önerisi — kullanıcı itiraz edebilir*).

**Dokunulan dosyalar.**
- `internal/handler/*` (envanterdeki her handler)
- `db/queries/*.sql` (kapsam yüklemi)
- `internal/domain/ledger` (rapor ve anomali okuyucuları; `query_test.go`'nun açık `tenant_id` taraması aynen geçerli)
- `web/templates/pages/admininvites.templ` (yöneticiler sayfası)
- skill `tappa-brand` (seçici)

**Kabul kriterleri.**
- Rota envanteri testi var: kayıtlı her panel rotası bir sınıfta. Yeni ve sınıfsız bir rota eklemek testi kırmızıya döndürüyor
  (mutasyonla ölçüldü).
- Gerçek HTTP ve gerçek Postgres testleri. Şube yöneticisi:
  - başka şubenin kişisini okuyamıyor, ona manuel kayıt yazamıyor, başka şubenin `flag`'ine karar veremiyor, başka şubenin CSV
    satırını alamıyor — her biri için kendi şubesinde olumlu kontrol var;
  - **kendi şubesinde de** bir kişiyi taşıyamıyor ve deaktive edemiyor; mekân kanıtı, plaket, canlı QR ve iş günü kademesi
    yazamıyor; Group sekmesini göremiyor — her biri için sahip ve merkezde olumlu kontrol var. (Arşivden çıkarma testi M17-07'de.)
- Göçten sonra yazılan yeni bir `manager` satırı `locations` kipinde ve kapsamsız doğuyor; mutasyon: varsayılanı `all`
  bırakmak testi kırmızıya döndürüyor.
- Kapsamı kurulmamış yönetici Yöneticiler sayfasında işaretli; kendi oturumunda her kapsamlı liste boş.
- Kapsam okuma hatası 503 veriyor (hata enjeksiyonlu test).
- Seçili şubesi olmayan kapsamlı yöneticinin her kapsamlı listesi boş.
- Süzgecin `LIMIT`'ten önce olduğu bir testle kanıtlandı: limitten fazla başka şube satırı varken kendi şubesinin satırı yine
  listede.
- Sahip ve merkez yönetici için golden'lar bayt bayt aynı.
  - **Mevcut golden'lar:** Reports ve Anomalies (`TestHoldinglessPanels_AreByteIdenticalToTheGolden`,
    `TestHoldinglessViews_AreByteIdenticalToTheGolden`), panel kabuğu (`internal/handler/panelbrand_golden_test.go`,
    `TestPanelBrand_AnUnbrandedChromeIsTheChromeBeforeWL8`), anahtar bütçesi bandı (`TestKeyBudgetBanner_AbsentAddsNothing`).
  - Panel kabuğu golden'ı başlığı ve sayaç rozetini zaten kapsar. Bu kart onu **genişletir**: kapsamlı yönetici görünümü ve
    süzülmüş sayaçlar yeni satırlar olarak eklenir.
  - **Yeni golden'lar:** kişi listesi, onay kuyruğu, talep kuyruğu, manuel kayıt formu, lokasyonlar. Önce değişiklik öncesi ağaçta
    üretilirler, sonra kartın değişikliği altında aynı kalırlar.
- Kapsamlı yöneticinin sayaçları kendi şubesinin sayısını gösteriyor (testli; başka şubede bekleyen kayıt varken sayaç değişmiyor).
- Kapsam dışı bir yazma ne kayıt, ne audit satırı bırakıyor ve 500 vermiyor.

**D testleri.** —

**Tuzaklar.**
- **Bir okuyucunun ikinci kopyası.** Rapor ve anomali okuyucuları `internal/domain/ledger`'dadır. Kapsam bir parametre olarak
  girer; ikinci bir okuyucu yazılmaz (`roster.go`'nun *"second representation"* gerekçesi).
- **Holding.** Eş personelin işverendeki satırları `site_*` sütunlarıyla işverende durur (ADR 0027 §9). Kapsam **işverenin** kendi
  lokasyonlarıyla çalışır; eş mekân kapsam dışıdır ve bir okuyucu daha gerektirmez.
- `Make owner` ve davetler: kapsamlı yönetici kimseyi sahip yapamaz. Yönetici davet edip edemeyeceği matristedir (öneri: hayır).
- Bu kart CLAUDE.md §5 ya da §9 metnini değiştirmez.

## M17-05 — Çalışan kartı şeması: istihdam ve kişisel alanlar, sözlükler, dönemli ödeme tipi

- **Bağımlılık:** M17-01, M17-02 (2. ölçüm). Öz-kart kemer tetikleyicisi M17-49'da yazılır.
- **Kırmızı çizgi:** §4.1 (biyometrik alan yok), §4.5, §6, §7 (kişisel veri log yasağı)
- **Araç:** agent `tappa-db-migrator` · agent `tappa-security-auditor` · **Mercek: iki**
- **Commit:** `feat(db): add the employee card's employment and personal fields`

**Amaç.** Çalışan kartının verisini kurmak: istihdam alanları, kişisel alanlar (K6), sözlükler ve dönemli ödeme tipi. Ücret
tutarı yoktur (Ç6).

**Kapsam.**
- **İstihdam alanları, `employees`'e** (HR-REF §1.1.1, §1.2.8):

  | Alan | Tür ve kural |
  |---|---|
  | `hire_date` | `date` NULL |
  | `termination_date` | `date` NULL (yazarı M17-07) |
  | `employment_type` | `full_time` \| `part_time` \| `probation`, NULL |
  | `registration_status` | `registered` \| `unregistered`, NULL; çapraz kural: *probation* ⇒ NULL (CHECK) |
  | `fixed_hours` | `numeric(6,2) NOT NULL DEFAULT 0`, ≥ 0 |
  | `standard_hours_per_day` | `numeric(4,2) NOT NULL DEFAULT 8`; yalnız düşüş değeri (HR-REF §2.12/11, §3.4/7) |
  | `position_id` | FK, NULL |
  | `company_label_id` | FK, NULL |
  | `default_pay_type` | `hourly` \| `daily` \| `monthly`, `NOT NULL DEFAULT 'hourly'`; yalnız yeni dönem kaydının varsayılanı |

  - Sıcak tablo kuralına uyulur: dosya başına `lock_timeout`, CHECK ve FK `NOT VALID`, `VALIDATE` ayrı.
  - Kişinin iş günü düşüşü (HR-REF'in `startDayHour`'u) **yeni bir sütun değildir**. Mevcut `employees.day_cutoff` ve onun
    kademesidir (ADR 0052 K2 yorumu).
- **Kişisel alanlar ayrı bir tabloda** (öneri adı `employee_personal_details`; K6): `tenant_id`, `employee_id` (PK, bileşik FK),
  takma ad, cinsiyet (`male` \| `female` \| `other`), doğum tarihi, uyruk (ISO 3166-1 alfa-3, büyük harf, CHECK), kimlik kartı
  numarası, pasaport numarası, adres, iki telefon, tebrik dili, tebrik bayrağı (`NOT NULL DEFAULT true`).
  - Ayrı tablonun gerekçesi: tap yolunun sorguları onu **hiç anmaz**. Sıcak `employees` dar kalır. Yetkisi ve silme yolu ayrı
    sınanır.
  - `tappa_app`'e SELECT, INSERT ve sütun listeli UPDATE verilir. Akış yazıcıları ve holding tanımcıları erişemez.
  - **BYPASSRLS insan erişimi rollerinden geri alınır** (ADR 0051 §2'nin `DO` bloğu deseni). Tabloyu yaratan migration,
    `CREATE TABLE`'dan **sonra**, her rolü ayrı sınar: `IF EXISTS (… rolname = 'tappa_readonly') THEN REVOKE ALL ON
    <kişisel tablo> FROM tappa_readonly; END IF;`, aynısı `tappa_readwrite` için. Geri alınan, bütün yetkilerdir.
    - Gerekçe: `ALTER DEFAULT PRIVILEGES` yeni tabloyu oluştuğu anda bu rollere açar (ADR 0051 §1 madde 15 ve §3'ün güvenlik tablosu).
    - `scoped-access.sql`'e kalıcı bir istisna eklenir ki yeniden koşu yetkiyi geri getirmesin. Bu bir operatör kapısıdır;
      ADR 0048 ve `scoped-access.sql` bu dalda yok, **doğrulanamadı**.
    - Dev'de roller yoktur ve blok bir şey yapmaz.
- **Sözlükler** (HR-REF §1.1.5, §1.2.10): `positions` (işletme içinde tekil ad, `is_active`), `company_labels` (işletme içinde
  tekil kod, ad, `is_active`; "tescilli şirket" yalnız bir etikettir, tenant değildir), `employment_type_labels` (değer + etiket;
  değerler sabit, yalnız etiket düzenlenir).
  - Kullanımdaki sözlük satırı silinemez.
  - `employees.role` (serbest unvan, `00003:47`) kalır. Pozisyon sözlüğüne göç kart kararıdır. Öneri: otomatik göç yok; eski
    metin kartta *"listede yok"* diye görünür.
- **Dönemli ödeme tipi** (öneri adı `employee_pay_periods`; HR-REF §1.1.2, §1.2.4): `tenant_id`, `employee_id`, `pay_type`,
  `start_date`, `end_date` NULL. Tutar sütunu **yok**.
  - **Yazım tek işlemde:**
    - aynı başlangıç varsa yerinde güncellenir;
    - yoksa yeni başlangıcı kapsayan **her** kayıt bir gün öncesinde kapatılır;
    - yeni kayıt bir sonraki kaydın başlangıcından bir gün öncesine kadar sürer ya da açık uçludur;
    - `end < start` asla yazılmaz.
  - **Okuma:** M17-09'un çözücüsü ("en geç başlayan kazanır").
  - Çakışmazlık kısıtı ya kodda ve tetikleyicide ya da bir aralık dışlama kısıtıyla sağlanır. İkincisi `btree_gist` eklentisini
    ister: bu bir **eklenti kararıdır** (CLAUDE.md §6, `privCatalogAllowed`), kart sorar.
- **Çalışan kodu:** ADR 0052 açık konu 12. M17-02'nin sayısına göre tekillik ve işletme başına sayaç (HR-REF §1.2.1, §1.5/9).
  Sayaç gerekiyorsa tek ifadeli atomik bir `UPDATE … RETURNING` olur. `/v1` upsert'lerinin bundan nasıl etkilendiği ölçülür ve
  yazılır.
- **Ad normalizasyonu** (HR-REF §1.2.1 (3)): yalnız panelin İK formlarına uygulanır. `/v1` yazmaları Faz F'ye kadar değişmez
  (v1 sözleşmesi).
- **CLAUDE.md §7 bu kartta değişir.** *"Asla loglanmaz"* listesine eklenir: *kimlik kartı numarası, pasaport numarası, doğum
  tarihi, cinsiyet, uyruk, adres, telefon numaraları (ADR 0052 K6 — hata mesajı ve `audit_log` `detail`'i dahil)*.
- **Silme ve anonimleştirme yolları.**
  - İşletme silmesi (M16-61) ve Q13 anonimleştirmesi o anda varsa yeni tabloyu kapsar.
  - Yoksa `open-questions.md` Q13'e ve M16-61 kartına tarihli bir not düşülür.
  - Kişisel tablo bu iki yol onu kapsamadan üretime çıkmaz.

**Dokunulan dosyalar ve tablolar.**
- `db/migrations/<yeni>` (istihdam sütunları; kişisel tablo; sözlükler; ödeme dönemleri) ve `<yeni>` (`VALIDATE`)
- `db/queries/employees.sql` ve yeni sorgu dosyaları
- `internal/domain/tenant` (yazım kuralları)
- `internal/db/privcatalog_test.go`, `internal/db/appendonly_truncate_test.go` (gerekirse)
- CLAUDE.md §7

**Kabul kriterleri.**
- Her yeni tablo §6 beşlisiyle doğdu; dar `GRANT`; filtresiz RLS testi; `privCatalogAllowed` güncellendi.
- Çapraz kural (*probation* ⇒ kayıt durumu NULL) DB'de reddediyor; olumlu kontrol testi var.
- Ödeme dönemi yazımı tablo bazlı test edildi. HR-REF §1.2.4'ün üç adımlı örneği (A açık → B eklenir → geriye tarihli C eklenir)
  bir vaka, ters aralık asla yazılmıyor, okuma girdi sırasından bağımsız.
- **Pozitif izin listesi testi (tarif).** Kişisel tabloyu anan her sqlc ifadesi ve her Go çağrı yeri kapalı bir listededir:
  yalnız kişi kartının handler'ı ve `internal/domain/tenant`'ın kart yazma ve okuma fonksiyonları. Listenin dışındaki her anma
  kırmızıdır. Liste özellikle şunları **dışarıda** bırakır:
  - tap yolu (`internal/domain/checkin`, `internal/domain/tap`), `/v1` ve akış sorguları;
  - `internal/domain/ledger`'ın okuyucuları;
  - CSV, XLSX ve PDF yazıcıları.

  Mutasyon: CSV yazıcısının ya da bir ledger sorgusunun tabloyu anması testi kırmızıya döndürüyor.
- `DO` bloğu iki rol için ayrı ayrı var. Rolleri olan geçici bir veritabanında migration'dan sonra iki rolün tabloda **hiçbir**
  yetkisi olmadığı ölçüldü (`has_table_privilege`, SELECT/INSERT/UPDATE/DELETE). Rolsüz dev'de blok hatasız geçiyor.
- **Öz-kart alanları (ADR 0037 kalıbı).** Bağlı yönetici kendi çalışan satırında şu alanları yazamaz: `fixed_hours`, ödeme tipi
  dönemleri, istihdam tipi, kayıt durumu, `hire_date`, `termination_date`, `employees.day_cutoff`.
  - `hire_date` ve `termination_date` da listededir: istihdam penceresi kısmi haftayı, kısmi hafta "kesinti yok"u, o da fazla
    mesaiyi belirler.
  - Bu kart alanları ve **aktör işaretini** kurar.
    - Panel işlem sarmalayıcısı her yazma işleminde aktörü `set_config('tappa.admin_actor', …, true)` ile işlem yerel kurar.
      Emsal `00097`'nin `tappa.plan_changed_by`'ı (`:44-48`, `:171`; *"attribution, not authentication"*).
    - API ve migration açık bir işaret kurar (ör. `tappa.admin_actor_source`).
    - Okuma `NULLIF(current_setting(…, true), '')` iledir (CLAUDE.md §6).
    - Yeni GUC adı için R5c benzeri bir redline kuralı: ad yalnız `set_config(…, true)` içinde ve tek bir yardımcıda geçer.
  - **Kemer tetikleyicisi M17-49'dadır:** bağ orada doğar. Aktör de işaret de yoksa tetikleyici **reddeder** (fail-closed).
  - Sahip `self_decided` damgasıyla yazabilir. Tetikleyici sıcak tablo kuralına uyar ve yalnız bu sütunlar değiştiğinde koşar
    (`UPDATE OF …`); tap yolu `employees`'e yazmaz.
- **Pozitif izin listesi silme yollarını da adlandırır:** işletme silmesi (M16-61), Q13 anonimleştirmesi ve dizinin doğum günü
  sayacı (M17-06) listede adıyla durur.
- **Sevk kapısı:** kişisel tablo silme ve anonimleştirme yollarına girmeden (M16-61 ve Q13; M16-61 bugün `todo`, `m16-mobil.md`)
  üretime çıkmaz. Kart bu kapıyı kabul kriteri olarak taşır; M17-11 denetler.
- Kişisel alan değiştiğinde audit `detail`'i yalnız alan adlarını taşıyor (testle). Log'da değer yok: `redline-check` R7'nin
  log kalıplarına yeni alan adları eklenebiliyorsa eklendi, eklenemiyorsa nedeni yazıldı.
- CLAUDE.md §7 güncellendi; `go test -run 'TestEveryNamedTestExists' ./cmd/tappa/` yeşil.
- `Down` dolu değer ya da satır varken reddediyor.

**D testleri.** PW-05'in girdisi olan işe giriş tarihi burada doğar; testi M17-09'dadır.

**Tuzaklar.**
- **Kırmızı çizgi:** biyometrik alan, doğrulama türü sütunu ve redline R1'in tetikleyici sözcükleri (ör. "parmak izi"nin
  İngilizcesi) şema, sorgu ya da test yardımcısı adında geçmez (CLAUDE.md §8).
- Tarihsel çalışan satırları için geri doldurma yapılmaz; yeni alanlar NULL ya da sabit varsayılanla doğar.
- `employees_tenant_email_key` (K-24) bu kartta değişmez.

## M17-06 — Çalışan kartı ekranları ve kişi dizini

- **Bağımlılık:** M17-04, M17-05, M17-07 (arşiv düğmeleri), M17-08 (birim geçmişi paneli)
- **Kırmızı çizgi:** §4.5 (kapsam), §7 (kişisel veri ekranda yalnız yetkiliye)
- **Araç:** yapıcı · skill `tappa-brand` · **Mercek: iki**
- **Commit:** `feat(panel): show and edit the employee card`

**Amaç.** Kişi kartını, düzenleme ve ekleme formlarını ve dizini panelde kurmak. Şube yöneticisinin kısıtlı ekleme formu da
buna dahildir.

**Kapsam.**
- **Kart sayfası** (HR-REF §1.3.2):
  - başlık (ad, durum rozeti, `kod · şirket · pozisyon`);
  - kişisel bilgiler;
  - istihdam bilgileri (işten çıkış tarihi arşivliyse);
  - ödeme tipi paneli (yalnız tip, tutar yok);
  - birim geçmişi (M17-08'den);
  - **son etkinlikler** (HR-REF §1.3.2/8): ödeme tipi kayıtları ve iş günü geçmişi/istisnası olayları, en yeniden eskiye,
    `audit_log`'dan ve tarihli tablolardan. İş günü olayları M17-28'den sonra dolar; bu kart akışı kurar.
  Yıllık izin paneli Faz C'de, Work Hours tablosu Faz D'de eklenir.
- **Düzenleme ve ekleme formları** (HR-REF §1.3.3), sunucu doğrulamalı.
  - Birim değişikliği yardım metniyle gelir: taşıma sonraki Pazartesi geçerlidir (M17-08).
  - Uyruk ve tebrik dili yalnız **değiştiyse** gönderilir.
  - *Probation* seçilince kayıt durumu gizlenir ve temizlenir.
- **Şube yöneticisinin ekleme formu** (HR-REF §1.3.5): istihdam tipi sabit *probation*, birim kendi şubesi, alanlar zorunlu.
- **Dizin** (HR-REF §1.3.1):
  - arama;
  - süzgeçler: birim, durum (*Active* / *Archived* / *All*, sunucuda), ödeme tipi, istihdam;
  - sayaç kartları. *Upcoming birthdays* yalnız sayıdır; tebrik gönderimi yok (ADR 0052 K6).
- **Sözlük ekranları** (HR-REF §1.3.4): pozisyonlar, şirket etiketleri, istihdam tipi etiketleri.
- **Görünürlük:** kişisel alanlar matrisin *"çalışan oku"* yetkisiyle görünür, kapsamlı yöneticiye yalnız kendi şubesinin
  kişisi. Kimlik kartı ve pasaport numarasının şube yöneticisine görünüp görünmeyeceği kaynağın şube detay modalına göredir
  (HR-REF §1.3.5); kart teyit eder.

**Dokunulan dosyalar.** `web/templates/pages/*` (kişi kartı, dizin, sözlükler), `internal/handler/*`, `internal/domain/tenant`,
`web/static/css` (Tailwind standalone).

**Kabul kriterleri.**
- Gerçek HTTP testleri:
  - kapsam dışı kişinin kartı açılmıyor (var olmayanla aynı cevap);
  - şube yöneticisi düzenleme, taşıma ve arşiv düğmelerini görmüyor, POST'u reddediliyor;
  - *probation* çapraz kuralı sunucuda zorlanıyor;
  - bağlı yönetici kendi kartında `fixed_hours`, ödeme tipi, istihdam tipi, kayıt durumu, işe giriş ve çıkış tarihi ve kendi iş
    günü kesimi alanlarını düzenleyemiyor. Form alanları salt okunur, POST reddediliyor; M17-49'un tetikleyicisi ikinci katman.
    Sahip `self_decided` damgasıyla düzenleyebiliyor.
- Dizinin durum süzgeci sunucuda çalışıyor. Sayaçlar süzülmüş kümeden hesaplanıyor.
- Kişisel alanlar HTML'de yalnız yetkili görünümde var. Log ve audit'te değer yok.
- Kişi listesi değişmeyen sayfalarda golden'lar aynı; değişen sayfaların golden'ları bilinçli yeniden üretildi.
- Tap, sonuç ve aktivasyon ekranlarında diff yok.

**D testleri.** —

**Tuzaklar.**
- *"Retry provisioning"* ve sağlayıcı senkron rozetleri **yoktur** (ADR 0052 §3).
- Ücret paneli yoktur. *"Reveal"* akışı yoktur.
- Formun bir alanı başka bir sütunun yabancı anahtarını sessizce geri almasın (HR-REF §1.5/1). Güncelleme yalnız gönderilen
  sütunları yazar; gerçek DB testiyle ölçülür.

## M17-07 — Arşiv ve arşivden çıkarma (ADR 0010 değişikliği)

- **Bağımlılık:** M17-03, M17-05 (`termination_date`), M17-49 (öz-karar), M17-04 (şube yöneticisinin varlığı)
- **Kırmızı çizgi:** §4.5, §4.6 (deaktive kişinin dokunuşu yine kaydedilir — ADR 0010 §1), §5 satır 3–4
- **Araç:** yapıcı · agent `tappa-security-auditor` · **Mercek: iki**
- **Commit:** `feat(employees): archive with a termination date and allow unarchiving`

**Amaç.** Arşivi işten çıkış tarihiyle tamamlamak. ADR 0052 K3'ün arşivden çıkarma eylemini, alt karardaki iptallerle birlikte
kurmak.

**Kapsam.**
- **Arşiv** = bugünkü deaktivasyon akışı. Değişmeyenler: iki adımlı onay sunucuda zorlanır (`internal/handler/deactivateconfirm.go`),
  oturum iptal edilmez (ADR 0010 §1). Eklenen: işten çıkış tarihi alanı (verilen ya da işletme diliminde bugün).
- **Güvenlik ağı tetikleyicisi** (`employees`, sıcak tablo kuralı; HR-REF §1.2.3; ADR 0052 K3 ile aynı metin). Hangi yoldan
  olursa olsun (panel, API) aynı işlemde çalışır:
  - durum `deactivated`'a geçerken tarih yoksa bugün damgalanır;
  - durum `deactivated`'dan çıkarken tarih temizlenir. Arşivden çıkarma `invited`'a döndürür; başka bir yol `deactivated`'ı
    bugün terk etmez.
- **Arşivden çıkarma.** Yeni yazma eylemi; matriste *"arşivden çıkar"* (sahip ve merkez yönetici). Onay deaktivasyonla aynı
  sunucu kapısından geçer. Tek işlemde, çalışan satırı kilitliyken:
  1. `status` `deactivated` → `invited`;
  2. `termination_date` NULL;
  3. `RevokeSessionsForEmployee` (`db/queries/sessions.sql:76`);
  4. `RevokeAppDevicesForEmployee` (`db/queries/appdevices.sql:76`);
  5. `CancelPendingInvitesForEmployee` (`db/queries/invites.sql:330`);
  6. kişinin her açık davetinin `invite_id`'siyle `WithdrawOpenActivationRequests` (`db/queries/activationrequests.sql:32-40`).
     - İfade **davet** anahtarlıdır, kişi anahtarlı değil. Yalnız `decision IS NULL` olan istekleri kapatır.
     - **Onaylanmış ama toplanmamış** bir isteği kapatmaz. Onu etkisiz kılan, 5. adımdaki davet iptalidir: toplama
       (`CollectActivationApproval`, `:72-87`) davetin tüketildiği işlemin içinde koşar, iptal edilmiş davet tüketilemez.
     - Bu bağımlılık bir testle pinlenir: onaylı, toplanmamış istek + arşivden çıkarma → toplama başarısız.
  7. kuyruktaki davet istekleri (`invite_requests`, K-17) için aynı iş — kart ölçer;
  8. ADR 0051'in personel parolası ve parola linkleri (`employee_passwords`, `employee_password_links`), M16 Faz H bu karttan önce
     `main`'e geldiyse: parola silinir ya da iptal edilir, canlı linkler `revoked_at` alır. Gelmediyse kart bunu not eder ve
     M16-51'e bir satır düşer;
  9. `audit_log` `employee.unarchived` (aktör ve yalnız iptal **sayıları**).
- **E-posta çakışması.** Kişinin adresi bu arada başka, pasif olmayan bir satırca kullanılıyorsa arşivden çıkarma açık bir cümleyle
  reddedilir. `employees_tenant_email_key` (K-24) 23505'i adıyla tanınır, işlem geri alınır ve 500 verilmez.
- **ADR 0010'a not** (bu kartta yazılır): §2 değişti; alt karar; §1 aynen; T59 notundaki *"deaktive kişi için Sign out reddedilir"*
  kuralı aynen kalır. Arşivden çıkarmanın iptali bir deaktivasyon değildir. Ama ADR 0051 notundaki *"tek adlandırılmış istisna"*
  cümlesinin yanına bir satırla adlandırılır.
- **API:** pasif çalışana `active:true` = yeni satır (K-25). Faz F'ye kadar aynen kalır ve kartta yazılır.
- **API'nin yönettiği satır (ADR 0052 K3, öneri).** `external_ref` dolu bir satır panelden arşivden çıkarılmaz; düğme çizilmez,
  POST açık bir cümleyle reddedilir. Gerekçe:
  - K-25'e göre entegre sistem aynı ref'le yeni satır açar.
  - `employees_tenant_external_ref_key` (`00037:112-114`, `WHERE status <> 'deactivated'`) aynı ref'li aktif bir satırla
    çakışır (23505).
  - Dış sistem sonraki itişte kişiyi yeniden pasifleştirir (HR-REF §5.1).
  Kullanıcı başka yol seçerse çakışma 23505'i adıyla tanınır ve açık bir cümle olur, 500 değil.
- **ADR 0037 (M17-49):** bağlı yönetici kendi bağlı satırını arşivden çıkaramaz.
- **ADR 0026'ya not** (bu kartta): arşivden çıkarılan kişi `invited`'a döner ve aktivasyon akışından yeniden geçer; akış değişmez.

**Dokunulan dosyalar.** `db/migrations/<yeni>` (tetikleyici), `db/queries/employees.sql` (yeni ifade; başlıktaki üç ifadelik
liste dördüncüyle güncellenir), `internal/domain/tenant/staff.go`, `internal/handler/employeeactions.go`,
`internal/handler/deactivateconfirm.go`, `web/templates/*` (kart ve onay ekranı), `db/queries/invites.sql`,
`db/queries/activationrequests.sql`, `db/queries/sessions.sql`, `db/queries/appdevices.sql` (mevcut ifadeler yeniden kullanılır),
`docs/adr/0010-deaktivasyon-tek-yonlu.md` ve `docs/adr/0026-aktivasyon-ilk-nfc-dokunusunda.md` (notlar).

**Kabul kriterleri.**
- Gerçek Postgres ve gerçek HTTP:
  - arşivden çıkarılan kişinin **eski telefonunun** sonraki dokunuşu aktivasyon dalına düşüyor; `transactions` satırı yazılmıyor
    (ADR 0010 T59 notunun ölçüsü);
  - eski davet kodu ve eski aktivasyon bağı reddediliyor;
  - **yeni** davet kabul ediliyor ve kişi `active` oluyor.
- Deaktive (arşivli) kişinin dokunuşu hâlâ `reject` + kayıt + güvenlik uyarısı. ADR 0010'un ölçen testi değişmeden yeşil.
- Onay kapısı sunucuda zorlanıyor: onaysız POST hiçbir şey yazmıyor. İmza, oturum bağı ve süre için ayrı mutasyonlar kırmızı.
- E-posta çakışmasında hiçbir şey yazılmıyor ve açık bir cümle gösteriliyor.
- Şube yöneticisi (kip `locations`) kendi şubesinde de arşivden çıkaramıyor: düğme çizilmiyor, POST reddediliyor. Sahip ve
  merkezde olumlu kontrol var. (M17-04'ten taşındı.)
- **Onaylanmış ama toplanmamış** bir müdür onaylı aktivasyon isteği arşivden çıkarmadan sonra toplanamıyor; davet iptali bunu
  sağlıyor (testle pinlendi).
- `external_ref` dolu satırda arşivden çıkarma düğmesi çizilmiyor ve POST açık bir cümleyle reddediliyor; hiçbir şey yazılmıyor.
  Kullanıcı başka yol seçtiyse `employees_tenant_external_ref_key` çakışması 23505'le adından tanınıyor, 500 değil.
- ADR 0051'in parola tabloları `main`'deyse, arşivden çıkarılan kişinin eski parolası ve canlı linkleri artık giriş açmıyor.
- Güvenlik ağı tetikleyicisi iki yönde ölçüldü. Tetikleyici fonksiyonunda `EXECUTE` yalnız sahipte
  (`internal/db/triggerexecute_test.go`).
- `audit_log` satırında ad, e-posta ve token yok.

**D testleri.** —

**Tuzaklar.**
- **Alt karar teyide açık** (M17-01). Kullanıcı başka yol seçtiyse kart ona göre düzeltilir, tarihli blokla.
- `MoveEmployee`'nin *"status'e dokunmaz"* gerekçesi (`employees.sql:772-780`) korunur: durumu yalnız ilgili ifade yazar.
- Bordroya dahil olma kuralı (HR-REF §1.2.3) grid'lerin işidir. Saf predikatı M17-09'dadır.

## M17-08 — Birim modeli ve tarihli birim ataması (geri doldurmalı)

- **Bağımlılık:** M17-01, M17-02 (2. ve 3. ölçüm), M17-09 (Pazartesi ve çözücü — paralel yazılabilir, önce birleşir)
- **Kırmızı çizgi:** §4.3 deseni (append-only geçmiş), §4.5, §6
- **Araç:** agent `tappa-db-migrator` · **Mercek: iki**
- **Commit:** `feat(db): date every employee's home unit from a Monday`

**Amaç.** Her haftanın ev kadrosunu tarihli bir atamadan okumak. İlk satırı **bütün** çalışanlara yazmak (HR-REF §1.5/7).

**Kapsam.**
- **Birim.** `(location_id, department_id)` çiftidir.
  - Departman doluysa departman birimi, değilse lokasyon birimidir.
  - Şube aynası Tappa'da doğaldır: birim lokasyonun kendisidir ve ada göre eşleme yoktur (HR-REF §1.2.5, §1.5/6).
  - Departman hep bir şubenin altındadır (`00002:76`). Belgenin *"şubesiz merkez departmanı"* Tappa'da yoktur.
- **Tablo** (öneri adı `employee_unit_assignments`): `tenant_id`, `id`, `employee_id`, `location_id`, `department_id` NULL,
  `effective_from` (`date`, CHECK: ISO Pazartesi), `source` (`panel` \| `api` \| `backfill`), `created_by` NULL, `created_at`.
  - Bileşik FK'ler; birimler `ON DELETE RESTRICT` (geçmişte görünen birim silinemez — HR-REF §1.1.3).
  - Append-only (`00021` deseni). `(tenant_id, employee_id, effective_from)` indeksi.
- **Çözücü:** X günündeki birim = `effective_from ≤ X` olanların en büyüğü. Eşitlikte en yeni `created_at`, sonra en büyük `id`
  (M17-09'un çözücüsü).
  - Grid'ler `X = haftanın Pazartesi`'si ile okur.
  - **Aylık atama** (Overtime sayfası, M17-40) `X = ayın son günü` ile okur. Bu, cari ay için de geçerlidir: ay içinde
    sonraki bir tarihli taşıma bütün ayı taşır (HR-REF §1.2.5).
  - Çözücü iki okumayı da aynı fonksiyondan verir ve ikisi de testlidir.
- **Yazanlar.**
  - `CreateEmployee` (`employees.sql:860`) aynı işlemde ilk atamayı yazar: işe giriş haftasının Pazartesi'si, yoksa bu haftanın
    Pazartesi'si (HR-REF §1.2.1 (4)).
  - `MoveEmployee` (`:772`) birim değişince sonraki Pazartesi'den geçerli bir atama yazar (HR-REF §1.2.2). Aynı birim ya da
    NULL'a çekme satır yazmaz.
  - **Hafta kilidiyle ilişkisi:** yeni bir atama, gelecekteki bir haftanın kilit birimini değiştirir. Taşıma eski ve yeni birimin
    advisory kilidini paylaşımlı alır (M17-31'in sırası: birim kilitleri kişi kilidinden önce; M17-31 gelene dek bu kilit
    yoktur). Sonraki Pazartesi henüz kilitlenmemiş bir haftadır ve bu phantom etkisini sınırlar. Kart bunu M17-31'e not olarak
    devreder.
  - `/v1`'in lokasyon değişikliği de aynı atamayı yazar (`source='api'`). Sözleşme değişmez; v1 alanı eklenmez.
- **Geri doldurma.**
  - Lokasyonu dolu **her** çalışana (aktif, davetli ve deaktive dahil — HR-REF §2.12/12) bugünkü birimiyle bir başlangıç satırı
    yazılır. Başlangıç, satırın `created_at` haftasının Pazartesi'sidir (işletme diliminde).
  - M17-02'nin 3. ölçümü `employee.moved` geçmişinin geri kurulmaya değer olduğunu gösterirse, kart denetim izinden ara
    satırları da kurar ve gerekçesini yazar.
  - Lokasyonu NULL çalışanlar (K-14) **birimsiz** kalır ve sayılır. Birimsizler kilitlerden etkilenmez (HR-REF §4.4.4).
- **Kapsama sorgusu** migration'ın sonunda ve testte koşar: lokasyonu dolu olup ataması olmayan çalışan = 0.

**Dokunulan dosyalar ve tablolar.** `db/migrations/<yeni>`, `db/queries/employees.sql` (`CreateEmployee`, `MoveEmployee` ve
çözücü sorgusu), `internal/domain/tenant` (taşıma ekranındaki yardım metni M17-06'da), `internal/domain/tenant/staffapi.go`
(API yazması), `internal/db/appendonly_truncate_test.go`, `internal/db/privcatalog_test.go`.

**Kabul kriterleri.**
- Tablo §6 beşlisiyle ve append-only doğdu: UPDATE ve DELETE `tappa_app`'te yok, satır tetikleyicisi owner'ı da reddediyor,
  TRUNCATE tetikleyicisi var. Filtresiz RLS testi var.
- `effective_from` Pazartesi olmayan bir değeri DB'de reddediyor.
- Pazartesi işletmenin diliminde hesaplanıyor. UTC'de Pazar olan saat dilimi kenarı bir vakadır (HR-REF §1.5/8, PW-06'nın biçimi).
- Taşımanın sonraki Pazartesi kuralı ve aynı birimde satır yazılmaması testli. Örnek: Çarşamba 2026-12-02 taşıması
  2026-12-07'den geçerli.
- Kapsama sorgusu 0 döndürüyor. Birimsiz sayısı migration notunda yazılı.
- Geçmişte görünen bir birimi silmek reddediliyor. Bugünkü lokasyon ve departman silme yolları
  (`internal/handler/locationactions.go`) bu reddi açık bir cümleyle gösteriyor, 500 değil.
- `Down` geri doldurma dışında satır varken reddediyor.

**D testleri.** — (PW-05 ve PW-06'nın Pazartesi kuralı M17-09'da)

**Tuzaklar.**
- **Profil hemen değişir, atama Pazartesi'den geçerlidir.** Bugünkü `employees.location_id` taşımada **hemen** değişir ve
  dokunuş anının kesim kademesi (profil şubesi, ADR 0032 §A.2) onu okur. Atama ise sonraki Pazartesi'den geçerlidir.
  M17-28'in okuma anı çözücüsü kademeyi atamadan mı profilden mi okuyacağını karara bağlar. Bu kart yalnız iki değerin farklı
  olabildiğini belgeler.
- Departmanı olmayan işletmede (KF) birim = lokasyon; departmanlı işletmede (KM) birim çoğu kişi için departmandır. Seed'i
  ölç (skill `tappa-seed`).
- Geri doldurma sıcak `employees`'ten yalnız okur. Kilit süresi yine ölçülür.

## M17-09 — Hafta, ay ve kontrat yardımcıları (saf)

- **Bağımlılık:** M17-01
- **Kırmızı çizgi:** — (saf; §6'nın *"float yok"* ve *"UTC/yerel"* kuralları)
- **Araç:** yapıcı · **Mercek: tek**
- **Commit:** `feat(workweek): add the week, month and contract helpers`

**Amaç.** Faz A–E'nin bütün takvim ve kontrat aritmetiğini **tek** saf pakette toplamak. Öneri adı `internal/domain/workweek`;
kart seçer, CLAUDE.md §3 satırı aynı kartta.

**Kapsam.**
- **Hafta:** işletme dilimindeki bir anın Pazartesi'si; bir tarihin Pazartesi'si; sonraki Pazartesi (taşıma); işe giriş haftasının
  Pazartesi'si (HR-REF §0.1, §1.5/8).
- **Plan kilidi:** kilit anı = haftanın Pazartesi'si 00:00, işletme diliminde ve DST'ye duyarlı. Kilitli ⇔ `now ≥ kilit anı`
  (HR-REF §2.5).
- **Ay:** Perşembe kuralıyla ayın haftaları ve okuma penceresi (sahiplenilen haftaların ve takvim ayının birleşimi); yıl
  devri (HR-REF §2.8, §4.4.1).
- **İstihdam penceresi:** her hafta için *istihdamda mı* ve *açık kesinti sayılır mı*. Hafta ortasında giriş ya da çıkış varsa
  kesinti sayılmaz (HR-REF §4.4.2). Bordroya dahil olma predikatı da burada (HR-REF §1.2.3).
- **İzin günlerini pencereye açma:** kırpma ve aynı günün tek sayılması (PW-07). Hangi kayıtların sayıldığı çağıranın işidir.
- **Etkin tarihli çözücü** (genel). Tarihli bir kayıt kümesinden X gününde geçerli olanı seçer:
  - ters aralıklar yok sayılır;
  - en geç başlayan kazanır;
  - eşitlikte en yeni `created_at`, sonra `id`.
  Birim, ödeme tipi, iş günü geçmişi ve yıllık hak bunu kullanır (HR-REF §0.3/1, §1.5/2, §1.5/4).
- **Kontrat:** izin günü değeri (bölen parametre, varsayılan 6; kontrat saati yoksa standart gün, o da yoksa 8 sa — LR-03'ün
  kuralı) ve haftalık eşik.
  - Tamsayı aritmetiği kullanılır, *"Her kartın miras aldığı kısıtlar"*daki yuvarlama kuralıyla.
  - Önce gün değeri yuvarlanır, sonra gün sayısıyla çarpılır (PAGES §D.10).

**Dokunulan dosyalar.** Yeni paket. CLAUDE.md §3. Gerekirse `internal/domain/ledger`'ın `Date` türü taşınmadan yeniden
kullanılır; kart taşıma gerekip gerekmediğini ölçer.

**Kabul kriterleri.**
- PAGES §D.11 PW-01…07, §D.7 SL-01…05 ve §D.10 LR-01…03'ün her vakası tablo bazlı testte birer satır. Beklenen değerler
  belgedeki gibi; saat dilimi `Europe/Malta`.
- OT-06'nın eşik kısmı (40,10 sa → 2406 dk) bu paketin yuvarlama testinde bir satır.
- Paket DB ve HTTP import etmiyor (`go list -deps` ile ölçüldü). Kapsam %90+.
- Takvim günü bir değer türü. Gece yarısına kurulmuş `time.Time` dönüşümü yok; DST günü 23 ya da 25 saattir ve ayrı bir vakadır.

**D testleri.** PW-01…07 · SL-01…05 · LR-01…03

**Tuzaklar.**
- Pazartesi'yi UTC'de hesaplamak Pazartesi'nin ilk saatlerini Pazar'a düşürür (PW-06).
- `fixed_hours × 60`'ı float'la hesaplamak 2406,0000000000005 üretir (OT-06'nın kendi örneği). Tamsayı yüzde-saat zorunludur.
- İzin günü değerinin bölenini sabit 6 yazmak işletme ayarını (Ç7, Faz C) kapatır. Bölen parametredir.

## M17-10 — Yönetici tercihleri (seçili birim, sütun görünürlüğü)

- **Bağımlılık:** M17-03
- **Kırmızı çizgi:** §4.5, §6
- **Araç:** agent `tappa-db-migrator` · **Mercek: iki** (yeni tablo)
- **Commit:** `feat(db): remember each manager's unit and columns`

**Amaç.** Seçili birimi ve grid sütun görünürlüğünü sunucuda, kullanıcı başına saklamak. Bu, PAGES §A.14/8 ve §B.5.5'in önerisidir.
PAGES §A.3'ün *"cihaz başına"*sının yerini alır.

**Kapsam.**
- **Tablo** (öneri adı `admin_preferences`): `tenant_id`, `admin_user_id`, `key` (kapalı küme CHECK: `shifts.unit`,
  `shifts.columns`, `workhours.unit`, `workhours.columns`, `panel.branch`), `value` (küçük `jsonb`, boyut CHECK), `updated_at`.
  - `UNIQUE (tenant_id, admin_user_id, key)`.
  - `tappa_app`'e SELECT, INSERT ve `UPDATE (value, updated_at)`.
- Tercih üyelik satırına bağlıdır, yani işletme başınadır (ADR 0031: bir kimlik birden çok işletme).
- **Kapsam dışı değer.** Saklı birim kullanıcının bugünkü kapsamı dışındaysa yok sayılır, hata vermez. Bu, kapsam daraldığında
  eski tercihin bir sızıntı yolu olmamasını sağlar.

**Dokunulan dosyalar ve tablolar.**
- `db/migrations/<yeni>_remember_manager_preferences.sql`
- `db/queries/adminpreferences.sql` (yeni; okuma + `ON CONFLICT … DO UPDATE` ile tek ifadeli yazma)
- `internal/adminauth` ya da tercih paketi (kapsamla kesişen okuma)
- `internal/handler/*` (birim seçicisi ve sütun menüsü; kullanıcıları M17-04, M17-16 ve M17-34'te)
- `internal/db/privcatalog_test.go`

**Kabul kriterleri.**
- §6 beşlisi, dar `GRANT`, filtresiz RLS testi, `privCatalogAllowed`.
- Kapalı anahtar kümesi dışındaki bir anahtar ve boyut sınırını aşan değer DB'de reddediliyor.
- Kapsamı daralan yöneticinin saklı birimi okunduğunda kapsam dışıysa okuyucu varsayılana düşüyor (testli).

**D testleri.** —

**Tuzaklar.**
- Tercih bir yetki değildir. Saklı bir birim hiçbir okumayı açmaz; kapsam her istekte M17-04'ün süzgecinden geçer.

## M17-11 — Faz A kapanışı

- **Bağımlılık:** M17-03 … M17-10, M17-49, M17-50, M17-51
- **Kırmızı çizgi:** hepsi (faz diff'i)
- **Araç:** yapıcı + agent `tappa-security-auditor` (faz diff'inin tamamı) · **Mercek: iki**
- **Commit:** `chore(m17): close phase A`

**Amaç.** Faz A'nın tek seferlik büyük doğrulaması ve canlıya çıkış notu.

**Kabul kriterleri.**
- Tam `go test -race ./...`, `make check`, `make audit` ve `bash scripts/redline-check.sh` bir kez koştu; gerçek çıktıları kartın
  altında.
- `TAPPA_PRIVCATALOG_DUMP=1` dökümü satır satır okundu. Faz A'nın eklediği her tablo, fonksiyon ve yetki bilinçli olarak
  `privCatalogAllowed`'da.
- Sahibi tek olan ve yöneticisi olmayan işletmede, golden'ı olan her sayfa bayt bayt aynı: Reports ve Anomalies'in holdingless
  golden'ları ve M17-04'ün eklediği golden'lar. Golden'ı olmayan bir sayfa için "aynı" yazılmaz.
- Rota envanteri testi (M17-04) Faz A'nın eklediği her rotayı sınıflandırıyor.
- ADR 0037'nin kabul kriterleri (§10) M17-49…M17-51'le sağlandı. Eşleme: 1 → M17-49 + M17-50; 2 → M17-50; 3 → M17-49;
  4 → M17-49 (iz) + M17-51 (iki yazıcı); 5 → M17-50; 6 → M17-51; 7 → M17-49'un kabul kriterindeki adlandırılmış testler ve bu
  kartın tam koşusu.
  - Kriter 1'in eş mekân kolu *Açık sorular* #6'nın cevabıyla karşılanır. **#6 ya da #7 cevapsızsa Faz A kapanmaz**; bu kart
    "açık" yazarak yapılamaz.
  - Backlog T148 satırı orkestratörce kapatılır.
- **Kişisel veri sevk kapısı:** kişisel tablo silme ve anonimleştirme yollarına girmeden (M16-61 ve Q13; M16-61 bugün `todo` —
  `m16-mobil.md`) üretime çıkmaz. M17-05'in kabul kriteri denetlendi; değilse Faz A `main`'e birleştirilmez.
- CLAUDE.md §3 (yeni paketler) ve §7 (kişisel veri) güncel. §6'nın tenant kapsamsız tablo listesi değişmedi (doğrulandı).
- Migration'lar yalnız genişletiyor. Eski ikili yeni şemada çalışıyor; expand/contract notu `deploy/README.md`'ye.
- `state.md` M17 satırı: *"Faz A bitti"* (orkestratör).

---

# Faz B — Vardiya planı (kart listesi; ayrıntı faz başında)

> Ayrıntılı kartlar Faz B açılırken yazılır. Kartlar Faz A'nın ölçümleriyle düzeltilebilir. Aşağıdaki liste kapsamı ve kabul
> testlerinin yerini sabitler.

| Kart | Başlık | Kapsam (tek satır) | Kaynak | D testleri | Mercek |
|---|---|---|---|---|---|
| M17-12 | Şema: roster satırları, şablonlar, vardiya günlüğü | somut gün satırları (tarih, `HH:MM`, birim **zorunlu**, bölünmüş vardiya = birden çok satır, değiştirilen gün satırları silinir ya da işaretlenir — kart seçer); birimde tekil adlı haftalık şablon; ebeveyn/çocuk günlüğü (`audit_log` mu ayrı tablo mu kart seçer); izin etiketleri izin kaydındadır (Ç4) | HR-REF §2.1, §2.2, §2.10, §2.12/1; PAGES §A.12 | — | iki |
| M17-13 | Saf vardiya matematiği | süre (mola düşümü yok, gece yarısını aşan +1440), sınırı **dahil** çakışma, planlı günler, çok birimli kontrat dağıtımı (önce ev birimi, sonra sabit sıra) | HR-REF §2.4 (*Overlap rule*, *Duration*), §2.6 (*Effect*), §2.7; PAGES §A.13 | SH-01…11, PD-01…05, PA-01…06 | tek |
| M17-14 | Replace-day yazımı, tek satır yazmaları ve plan kilidi zorlaması | bütün tarihler için bütün doğrulamalar önce, tek işlem; sahiplik (yalnız hedef birimin satırları değişir); çapraz birim çakışması (409); kendi segmentleri çakışmaz; plan kilidi (403, yöneticiler dahil); tam zamanlıya haftalık izin ≤ 2 ve Day Off yok; günlük; **tek satır oluştur / yalnız saat düzenle / sil** de aynı doğrulamalardan ve aynı günlükten geçer (HR-REF §2.4 *Other write operations*); kapsam: hedef birim kapsamda olmalı | HR-REF §2.4, §2.5, §2.6 (*Employment-type gating*), §2.12/2, §2.12/4–5 | SH-12…16 · SL (zorlama) | iki |
| M17-15 | Şablonlar ve haftayı kopyala | replace-day'in toplu tekrarı; `force`/çakışma tarihleri akışı; created/updated/skipped; aynı doğrulamalar ve günlük; kaynak haftanın üyeliği tarihli atamadan; bölünmüş vardiya ve etiket korunur | HR-REF §2.10, §2.12/6; PAGES §A.7.3–§A.7.5 | — | iki |
| M17-16 | Shifts sayfası (masaüstü) + CLAUDE.md §9 palet istisnası | birim seçici (tercih, M17-10), hafta gezintisi, grid (hücre önceliği, ziyaretçi etiketi), sütun menüsü, footer, kilit bandı ve tıklanamaz hücre, klavye erişimi; **vardiya günlüğü görünümü** (tarih aralığı, kullanıcı, tür süzgeçleri; matriste *"audit oku"* — HR-REF §2.11); §9 istisnası, `TestBrand_NoOffPaletteColourInAnySource` ve `TestPalette_TheGoCopyEqualsTailwindConfig` bilinçli güncellenir, WCAG kapısı; skill `tappa-brand` | PAGES §A.2–§A.6, §A.8, §A.14; HR-REF §2.9, §2.11 | (PA görünümü M17-13'ten) | iki |
| M17-17 | Shift Edit ve Add Employee modalları; şube (mobil) görünümü | gün tipi düğmeleri ve kapıları (C'nin kapı fonksiyonu), *"Apply to these days"*, *"Also scheduled at other branches"* (iki görünümde de — PAGES §A.14/4), alt sayfa ve 44 px hedefler; **kapak vardiyası araması** en çok 20 sonuç, ızgaradakiler hariç, sonuç **yalnız ad, kod ve departman adı** taşır, kişisel veri tablosuna ve kişi kartına yetki açmaz (aranan kişinin kartı yine M17-04'ün kapsamıyla korunur) — **bağımlılık M17-21, M17-23** | PAGES §A.7.1–§A.7.2, §A.10–§A.11; HR-REF §1.2.11, §2.9 | — | iki |
| M17-18 | Roster PDF'i (sunucu) | toplamlı ve toplamsız iki varyant, A4 yatay, 19 karakteri aşan adların kısaltılması ve çakışınca tam ada dönüş, ücret yok — **blok: ADR 0052 açık konu 2 (bağımlılık sorusu)**; seçilirse CLAUDE.md §1 bu kartta | PAGES §A.9 | — | tek |
| M17-19 | Faz B kapanışı | büyük testler bir kez, `make check`/`make audit`, güvenlik denetimi faz diff'inde | — | — | iki |

# Faz C — İzin (kart listesi; ayrıntı faz başında)

| Kart | Başlık | Kapsam (tek satır) | Kaynak | D testleri | Mercek |
|---|---|---|---|---|---|
| M17-20 | Şema: izin tipleri, izin kayıtları (tek model), yıllık hak, resmi tatiller, İK ayarları | tip sınıfı (ücretli / yarım ücretli / ücretsiz / dinlenme), limit dönemi (takvim yılı / dönem), onay ve ek gereği; kayıt durumları planlı / bekleyen / onaylı / reddedilmiş / iptal (karar ve iptal append-only, ADR 0009 deseni — kart ölçer); tarihli yıllık hak; tatil tenant tablosunda (işletme, tarih, ad, tür); İK parametreleri ayrı tenant tablosunda (`internal/policy` değil — Ç7); **Malta ön ayarı bir Go sabitidir** (tatil listesi ve izin tipi varsayılanları; *"yılı tohumla"* onu işletmenin kendi satırlarına yazar). Global bir ön ayar tablosu dördüncü bir tenant kapsamsız tablo olurdu ve CLAUDE.md §6 bunu yasaklar | HR-REF §1.1.8, §1.2.9, §3.1.1–§3.1.7 | — | iki |
| M17-21 | Saf izin kuralları | kademeler türetilir, saklanmaz; `blocked` ≠ `nextTier`; geriye tarihli gün sonrakileri yeniden kademelendirir; görüntü penceresine kırpılmaz; yıllık sayaç (yıl sonuna göre; **oranlama ADR 0052 açık konu 15'in cevabına göre**, varsayılan öneri oranlama yok; arayüz metni gerçek kurala uyar — HR-REF §3.4/13); kapı tablosu ve gerekçe öncelikleri | HR-REF §3.2.1, §3.2.3, §3.3.2, §3.4/2–4, §3.4/10, §3.4/13 | LG-01…06, LL-01…11 | tek |
| M17-22 | İzin yazma yolu | oluşturma kurallarının sırası; yaşam döngüsü; toplu onay ve ret kısmi başarılı (kapsam ihlali bütün partiyi düşürür); kilit (çok günlü kayıt hafta sınırını aşabilir); punch'ı olan güne izin yok; ADR 0037 öz-karar; ADR 0052 açık konu 7 | HR-REF §3.2.4, §3.2.5, §3.2.10, §3.3.7, §3.4/11, §3.4/16, §3.4/18 | — | iki |
| M17-23 | Roster ↔ izin bağlantısı (tek model) | roster etiketi = planlı izin kaydı; planlı ve bekleyen kayıt kredi vermez, yalnız onaylı verir; Shifts'in planlama bütçesi (PA) planlı + onaylı ücretli günleri kullanır; **tek sayaç** — PAGES §A.7.1 ve §B.8.4'ün rozetleri aynı sayıyı gösterir, ipucu metni *"planlanan ya da kullanılan"* diye uyarlanır; LL-12'nin yıllık planlama sınırı tek sayaca uygulanır | HR-REF §2.6, §3.0, §3.2.1, §3.2.7, §3.4/1, §3.4/9; PAGES §A.7.1, §B.8.4 | LL-12…14 (uyarlanmış) | iki |
| M17-24 | Resmi tatiller ve İK ayarları ekranı | tatil ekleme, düzenleme ve silme; *"yılı tohumla"* (idempotent, Malta ön ayarı); tatil kredisi ayarı (ADR 0052 açık konu 6); bölen, haftalık izin üst sınırı, eşikler | HR-REF §3.1.5, §3.2.9, §3.4/14 | — | tek |
| M17-25 | İzin ekranları | çalışan kartında yıllık izin paneli (geçmiş, *"Current"*); şube izin sekmesi; gün modalının izin bileşeni (Faz D'de yerleşir) ve rozetleri — **bağımlılık M17-16** (CLAUDE.md §9 palet istisnası orada yazılır; rozet renkleri ondan önce çizilmez) | HR-REF §3.3.1, §3.3.5, §3.3.6; PAGES §B.8.4 | (LG görünümü) | iki |
| M17-26 | Faz C kapanışı | büyük testler bir kez, `make check`/`make audit`, güvenlik denetimi | — | — | iki |

# Faz D — Work Hours ve tek hesap yolu (kart listesi; ayrıntı faz başında)

| Kart | Başlık | Kapsam (tek satır) | Kaynak | D testleri | Mercek |
|---|---|---|---|---|---|
| M17-27 | Parity motoru (saf) | ±24 sa genişletilmiş okuma; sayılabilir küme (`ok` + onaylı `flag` + `ok`/onaylı manuel; bekleyen, reddedilen ve iptal edilen hesaba girmez — iptal edilen gün listesinde de görünmez, Ç3; `reject`, `ignored` ve practice hiç girmez); 5 dk süzgeci ve out→in istisnası (**durum = kaydedilen yön**, ADR 0052 K1 yorumu; alternatif D — açık konu 13 bu kartı bloklar); parity; çapraz alan (**alan = `coalesce(location_id, site_location_id)`**, ikisi de yoksa boş — ADR 0052 K1); iki uyarı; ham ve bekleyen sayılar; yalnız bekleyen olan gün için boş kova; Tappa'nın `Awaiting` tanımı parity'de (öneri: sayılabilir ∪ bekleyen kümesinin parity'si eksi sayılabilir kümenin parity'si, alt sınır 0) | HR-REF §4.2.2, §4.3.2–§4.3.4, §4.7/1, §4.7/7–8 | DD-01…04, WH-01…17, RW-01…12 | iki |
| M17-28 | İş günü geçmişi ve istisnası; dokunuş anı çözücüsü | şema; yazım (yerinde güncelleme, bölme, değer zaten aynıysa yazmama, ters aralık yok); çözücü (istisna › geçmiş › kademe); erim hesabı; kademe yorumunun kararı (ADR 0052 açık konu 4; kademe atamadan mı profilden mi — M17-08 tuzağı); **iki tablo tap yolunda okunur → sıcak tablo kuralı** (`lock_timeout`, ayrı dosyalar); **fail-soft korunur**: okunamayan ya da bozuk değer "iş günü yok" sayılır, uydurulmuş bir kesim değil (`internal/domain/checkin/checkin.go:1712-1717`'nin deseni); `tappa_app` ile koşan bir checkin DB testi eksik GRANT'i yakalar; **öz-yazma iki katmanda reddedilir**: bağlı yönetici kendi satırına geçmiş/istisna yazamaz, kendi `employees.day_cutoff`'unu değiştiremez — alan kapısı **ve** iki tabloda birer `BEFORE INSERT` tetikleyicisi (ADR 0037 §4'ün deseni, ADR 0052 Ç3), sahip `self_decided`; yazma yalnız sahip ve merkeze açık (M17-03); kilit erimi M17-31 gelince; tap motorunun yön kuralı aynı çözücüyü okur, geçmiş ve istisna yokken sonuç bugünküyle aynı; CLAUDE.md §5 iş günü paragrafı | HR-REF §1.1.6, §1.2.6, §4.1.3, §4.3.1, §4.6, §1.5/4–5, §4.7/2–4 | BD-01…05, SDH-01…09 | iki |
| M17-29 | İptal kaydı | append-only tablo (kayıt başına tek satır, gerekçe zorunlu, `voided_by` `NOT NULL` + `admin_users`'a bileşik FK, ne zaman); tekil ve toplu iptal; **toplu iptalde kapsam dışı ya da başka tenant'ın id'si "yok"tan ayırt edilemez** (aynı "failed" sınıfı) ya da **bütün parti düşer** — kart birini seçer, ikisinde de varlık sızmaz; kilitli haftadaki punch "failed"; `audit_log`; **öz-iptal iki katmanda reddedilir** (alan kapısı + iptal tablosunda `BEFORE INSERT` tetikleyicisi, ADR 0037 §4; sahip `self_decided`); **holding satırı iptal edilemez** — iptal tetikleyicisi `site_tenant_id IS NOT NULL` satırı reddeder (`site_punches` append-only, tek yazarı `holding_feed`, `00112`; *orkestratör önerisi — kullanıcı itiraz edebilir*); **bekleyen `flag` satırının iptali** onu kuyruktan düşürür, iptal edilmiş satır onaylanamaz (karar ifadesi ve tetikleyici iptal edilmiş satırda sıfır satır ya da ret); iptal edilen punch gün modalının listesinde görünmez, geçmiş ve audit görünümünde görünür (Ç3); **bedel:** iptal parity'de saati artırabilir (ADR 0052 Ç3) — testte bir vaka; dört göz alternatifi *Açık sorular* #17; CLAUDE.md §5 *"Manuel kayıt"*ın iptal cümlesi | HR-REF §4.1.1, §4.2.2, §4.2.3, §4.6; PAGES §B.8.7, §B.14/6 | — | iki |
| M17-30 | Gün modalında manuel kayıt, onay ve ret arayüzü | **kural M17-50'dedir** (onay yetkisi olmayanın satırı `flag`, dört göz, holding); bu kart yalnız arayüzü taşır: *autoApprove* seçeneği onay yetkisi olana (PAGES §B.14/5; düğme *"Save for review"* → *"Save"*), lokasyon formdan ve **yalnız kapsam içinden** seçilir (bugün profil şubesi, `transactions.sql:596`), kilit iş gününün haftasından okunur (Pazartesi 03:00 çıkışı önceki haftadır), gece ipucu, onay ve ret düğmeleri (dokunuş ve manuel `flag` ayrı yetkiyle); `MaxBackdate` (90 gün, `manual.go:218`) kalır | HR-REF §4.2.3; PAGES §B.8.7, §B.9, §B.14/5 | — | iki |
| M17-31 | Hafta kilidi, anlık görüntü, kilit öncesi liste | birim × ISO hafta; kilit ve açma olayları append-only (kart ölçer); kilit anında görüntü; yeniden kilit yeniden dondurur; **geç kayıt sayacı** *"kilitten sonra N kayıt geldi"* (*orkestratör önerisi — kullanıcı itiraz edebilir*); **phantom'suz TOCTOU:** kilit birim başına advisory kilide bağlanır — kilit kontrolü yapan her yazma etkilediği her birimin `(tenant, birim)` anahtarını paylaşımlı alır (birim kimliği sırasıyla), kilitleme/açma özel alır, K2'nin açık uçlu erimi erimdeki bütün ev birimlerinin anahtarını alır; **kilit sırası (değişmez değişikliği, adlandırılmış):** birim kilitleri kişi kilidinden (`LockEmployeeForTap`, `internal/domain/manual/manual.go:817-829`, `internal/domain/claim/decide.go:279`) **önce** alınır — bu, manuel ve talep yolunda M15-05'in *"kişi kilidi ilk ifade"* değişmezini değiştirir; o değişmezin gerekçesi `created_at` sırasıdır (düzeltme ile dokunuşun sınıflandırması), kart bunu yeniden ölçer ve yazar; haftayı kilitleyen işlem hiçbir kişi kilidi almaz, böylece tap → kişi kilidi → birim kilidi zinciri oluşmaz; DB tetikleyicisi kemeri `pg_try_advisory_xact_lock_shared` ile **beklemeden** reddeder ve tanımda **`WHEN (NEW.channel = 'manual')`** taşır; **test "beklemez"i ölçer:** kilit (özel) tutulurken (1) eşzamanlı `nfc`/`qr`/`qr_live` INSERT'i ve (2) **aynı kişi için bekleyen bir manuel yazma varken** gelen dokunuş sınırlı sürede commit eder (§4.6); kilidi durduran yazmalar (Ç5'in listesi); `MoveEmployee`'nin birim kilidi (M17-08'in notu); kilit çalışanın Pazartesi itibarıyla **ev biriminin** kilididir; kilit öncesi liste | HR-REF §4.1.4, §4.4.4, §4.7/13; PAGES §B.6, §B.14/1–2 | SDH-10 | iki |
| M17-32 | Tek hesap yolu geçişi + CLAUDE.md §5 | panel raporu, anomali, CSV, `/v1/timesheets` (+ rehberin iki dili; ADR 0052 açık konu 11) ve `OwnHours` tek fonksiyondan, işletme başına anahtarla; anahtar kapalıyken çıktı bayt bayt aynı; **yönle kalan varlık okuyucuları adlandırılır ve ölçülür** (`internal/domain/ledger/floor.go`, `internal/domain/tenant/presence.go` — ADR 0052 K1): parity "açık" ile zincir "içeride" arasındaki fark sayılır, gerekirse ayrı soru; ADR 0011, 0032, 0045 ve 0046'ya notlar; yayın anahtarının biçimi kullanıcıya sorulur (aşağıda) | HR-REF §4.7/10; ADR 0052 K1, §6 | (WH ve RW uçtan uca) | iki |
| M17-33 | Talep kartı parity'de | ADR 0052 açık konu 3'ün cevabına göre çapa ve gösterim koşulu; ADR 0032 Faz C ve ADR 0050 K-1 (uygulama girişi) aynı çapayı kullanır; CLAUDE.md §5 ve gerekirse §9 | ADR 0032 §C.1, §C.3 | — | iki |
| M17-34 | Work Hours grid'i | satır kümesi (Pazartesi itibarıyla ev kadrosu ∪ dokunanlar, istihdam süzgeci); hücre önceliği (punch izni geçer; planlı izin işaretli); köşe rozeti (bekleyen › ≠2/4 › normal); inceleme halkası; elsewhere kutusu (eş mekân adı yalnız mevcut `holding_site_locations` ile); footer; zebra; sütun menüsü; kilit düğmesi ve bandı; şube görünümü (görüntülenen birim kapsamda olmalı; ziyaretçi satırı yalnız bu birimin punch'larıyla görünür — HR-REF §4.3.6); sıralama toplam azalan, eşitlikte ad; sunucunun döndürdüğü görünüm modeli PAGES §B.11'in alanlarını karşılar (satır, gün hücresi, uyarı, izin, planlı vardiya, kilit) | HR-REF §4.3.5–§4.3.7, §4.5.1, §4.5.3; PAGES §B.2–§B.6, §B.10, §B.11, §B.13, §B.14/7–8 | EW-01…05 | iki |
| M17-35 | Gün modalı ve manuel punch diyaloğu | çerçeve; *"Day starts at"* (iki uç sunucudan; *yalnız bu gün* / *bu günden itibaren* seçimi — PAGES §B.14/4); inceleme paneli; izin bileşeni (M17-25); planlı vardiyalar; elsewhere modu; punch listesi (gösterim eşlemesi yönle, hesap parity ile); onay, ret ve iptal; önerilen giriş; diyalog işletme diliminde saat alır (PAGES §B.14/9) | HR-REF §4.5.2; PAGES §B.8, §B.9, §B.14/9 | SC-01…07 | iki |
| M17-36 | XLSX dışa aktarım, özel aralık ve çalışan kartının Work Hours tablosu | stdlib (`archive/zip` + `encoding/xml`); tek sayfa, birim adlı; günlük sütunlar, toplam, imza sütunu; alfabetik; dondurulmuş başlık ve ad sütunu; ücret sütunu yok; **çalışan kartının Work Hours tablosu** (HR-REF §1.3.2/7: tarih aralığı, varsayılan son 30 gün; iş günü, çiftler, saat, alan, ilerleme, gün modalına bağlantı; Excel aynı yazıcıyla; kişi **PDF**'i M17-18'in kütüphane kararına bağlı) | PAGES §B.7; HR-REF §1.3.2/7 | — | tek |
| M17-37 | Faz D kapanışı ve parity yayını | büyük testler bir kez; işletme başına gölge ölçüm (M17-02'nin yöntemi); duyuru ve rehber notu; işletme başına açılış (kullanıcı kararı); bütün işletmeler geçince zincir okuyucusunun kaldırılması ayrı ve sonraki bir karttır | ADR 0052 §6 | — | iki |

# Faz E — Fazla mesai (kart listesi; ayrıntı faz başında)

| Kart | Başlık | Kapsam (tek satır) | Kaynak | D testleri | Mercek |
|---|---|---|---|---|---|
| M17-38 | Fazla mesai motoru (saf, sunucu) | haftalık bakiye (eşik, kredi tavanı, kısmi istihdam haftasında kesinti yok); aylık netleştirme; uygunluk (dönemli ödeme tipi aylık + tam zamanlı + kontrat saati > 0); istisnalar (`no_punches`, `no_fixed_hours`); bitmemiş hafta netlenmez; tatil kredisi ayarı | HR-REF §3.2.7, §4.4.1–§4.4.3, §4.7/11–12, §4.7/15 | OT-01…09, MN-01…11 | iki |
| M17-39 | Work Hours ve Shifts'in Fixed / Overtime / Planned / Difference sütunları aynı fonksiyondan | ev satırı (çalışılan − Fixed, işaretli) ve ziyaretçi satırı (bütün saat); Planned birimin planından; Shifts grid'inin Fixed ve Overtime'ı sunucuya taşınır (PAGES §A.13'ün önerisi) | HR-REF §4.3.7; PAGES §A.13, §B.5.2, §B.12, §B.14/3 | GC-01…04 | iki |
| M17-40 | Overtime sayfası | ay adımlayıcı; hafta hücreleri (*in progress*, *partial*, *—*, izin satırı); Month Net; uygunsuz satırlar ve nedenleri; şube ve merkez; satırın ev birimi **ayın son günündeki** atamadır (M17-08'in aylık okuması, HR-REF §1.2.5); önbellek anahtarı şube + ay | HR-REF §1.2.5, §4.5.3; PAGES §C.1–§C.8 | — | iki |
| M17-41 | Faz E kapanışı | büyük testler bir kez, `make check`/`make audit`, güvenlik denetimi | — | — | iki |

# Faz F — Entegrasyon (kart listesi; ADR 0052 açık konu 1'e — D1–D6 — bloke)

| Kart | Başlık | Kapsam (tek satır) | Kaynak | D testleri | Mercek |
|---|---|---|---|---|---|
| M17-42 | Veri sahipliği kararları ve Faz F ADR'si | veri türü başına sahip (A/B/C), personelin uygulamadan izin istemesi, eksik punch'ın düzeltildiği yer, eşleştirme uyumu, vardiyanın görünürlüğü, kilit yayılımı — kullanıcı kararı | HR-REF §5.2–§5.4 (D1–D6) | — | iki |
| M17-43 | `/v1`: çalışanın birim, istihdam ve ödeme tipi alanları | v1'e eklemeli alanlar (ileri uyum kuralı, ADR 0028 §8); idempotent upsert, iki dilli rehber | HR-REF §5.3/1 | — | iki |
| M17-44 | `/v1`: vardiya okuma (D5'e göre yazma) | birim × hafta okuma; yazma seçilirse replace-day'in aynı doğrulamaları | HR-REF §5.2, §5.4 D5 | — | iki |
| M17-45 | `/v1`: izin | aynı izin sözlüğü ve sınıflar (HR-REF §5.3/8); D2'ye göre oluşturma ve onay | HR-REF §5.3/8, §5.4 D2 | — | iki |
| M17-46 | Düzeltmelerin sürümlü akışı | manuel kayıt, iptal ve onaylar okunabilir olur; ADR 0028 K-6'nın değişikliği (kullanıcı kararı + ADR 0028 notu) | HR-REF §5.3/2 | — | iki |
| M17-47 | API'den onay ve ret; kilit yayılımı | `flag`, talep ve izin için onay ve ret; dış sistemin kilidi Tappa'daki yazmaları durdurur ya da işaretler (D6) | HR-REF §5.3/4, §5.3/6; §5.4 D3, D6 | — | iki |
| M17-48 | Faz F kapanışı ve M17 kapanışı | büyük testler bir kez; KF/KM pilotu; M17'nin kapanış notu | — | — | iki |

---

## Kabul testleri eşlemesi (PAGES §D)

Her vaka tablo bazlı testte bir satırdır ve satır adı vaka kimliğini taşır. Kullanıcı kararlarından sonra DD, WH ve RW
**uygulanır**; uygulanmayan tek grup ND'dir.

| Grup | PAGES | Kart | Uygulanır mı / not |
|---|---|---|---|
| BD-01…05 | §D.1 | M17-28 | evet; Tappa'nın kesimi `time`'dır, tam saatlerle aynı sonucu verir |
| SDH-01…09 | §D.1 | M17-28 | evet; SDH-09 erim hesabıdır (saf) |
| SDH-10 | §D.1 | M17-31 | evet; kilit tablosunu ister |
| DD-01…04 | §D.2 | M17-27 | evet (K1). Out→in istisnasının "durumu" **kaydedilen yöndür** (`transactions.type`, çalışanın seçimi dahil). Bu ADR 0052 K1'in yorumudur; alternatifi motorun otomatik yönü D'dir (açık konu 13, M17-27'yi bloklar). Tappa'nın sayılabilir satırları her zaman yön taşır (yönsüz satırlar `reject`/`ignored`'dır ve sayılmaz). DD-04 (durumsuz) saf motorun girdisi olarak yine test edilir |
| **ND-01…05** | §D.2 | — | **uygulanmaz** (ADR 0052 §3): dış ingest yok. Aynı dokunuşun tekrarını kaynakta kişi başına 60 sn debounce (sunucu zamanı, ADR 0006) ve atomik `ctr` (CLAUDE.md §4.4) keser. Manuel satırın bir dokunuşu "yutması" sorunu doğmaz, çünkü doğal anahtar indeksi yoktur. |
| WH-01…17 | §D.3 | M17-27 | evet (K1); alan = lokasyon kimliği; boş alan = lokasyonsuz satır. WH-17'nin değişmezleri rastgele üretilmiş günlerle ölçülür. |
| RW-01…12 | §D.4 | M17-27 | evet; `direction` = `transactions.type`, `directionSource` = `direction_source` (M15 öncesi ve manuel satırlarda NULL). RW-04 ve RW-05'in NULL ya da tanınmayan yönü Tappa'nın sayılabilir satırında oluşmaz; vakalar saf motorun girdisi olarak test edilir |
| EW-01…05 | §D.5 | M17-34 | evet; EW-04 (burada giriş, başka şubede çıkış) bütün süreyi elsewhere'e yazar |
| SH-01…11 | §D.6 | M17-13 | evet |
| SH-12…16 | §D.6 | M17-14 | evet; SH-16 (b) *"birimsiz eski satır"* Tappa'da oluşmaz (birim zorunlu doğar, HR-REF §2.12/1). Vaka (a) uygulanır; (b)'nin yerine birim zorunluluğu testi gelir. |
| SL-01…05 | §D.7 | M17-09 (saf) · M17-14 (zorlama) | evet; saat dilimi işletmeninki, test vektörleri `Europe/Malta` |
| PD-01…05 | §D.8 | M17-13 | evet; PD-03 *"birimsiz ya da bilinmeyen birim"*: birim zorunlu, silinmiş birim RESTRICT'le oluşmaz. Vakanın kalan anlamı kartta yazılır. |
| PA-01…06 | §D.8 | M17-13 (saf) · M17-39 (sunucu) | evet |
| LG-01…06 | §D.9 | M17-21 | evet |
| LL-01…11 | §D.9 | M17-21 | evet |
| LL-12…14 | §D.9 | M17-23 | evet, **tek modele uyarlanmış**: yıllık planlama sınırı tek sayaçtır (planlı + bekleyen + onaylı) |
| LR-01…03 | §D.10 | M17-09 | evet; bölen işletme ayarı, varsayılan 6 |
| OT-01…09 | §D.10 | M17-38 | evet |
| MN-01…11 | §D.10 | M17-38 | evet |
| GC-01…04 | §D.10 | M17-39 | evet |
| PW-01…07 | §D.11 | M17-09 | evet |
| SC-01…07 | §D.12 | M17-35 | evet |

## Yürürlükteki tap motoruna ve okuyuculara etki — geçiş sırası

**Faz A–C.** Tap motoru (`internal/domain/tap`, `internal/domain/checkin`) ve saat okuyucuları değişmez. Sahibi tek olan
işletmede golden'ı olan yüzeyler bayt bayt aynı kalır: Reports, Anomalies, panel kabuğu, anahtar bütçesi bandı ve M17-04'ün
yeni golden'ları. Yeni sayfalar ve
formlar eklenir. Manuel kaydın verdict kuralı Faz A'da değişir (M17-50). Sahip ve merkez yönetici için sonuç yine `ok`; onay
yetkisi olmayan aktör için `flag`.

**Faz D, sırayla:**

1. **M17-27 (saf motor).** Hiçbir okuyucu onu kullanmaz, davranış değişmez.
2. **M17-28 (çözücü).** Dokunuşun yön hesabı yeni çözücüden okur. Geçmiş ve istisna yokken sonuç **bugünküyle aynıdır**. Kanıt:
   `TestDecide_` önekli tablo testleri değişmeden geçer, tap golden'ları değişmez; yeni vakalar eklenir. CLAUDE.md §5'in iş günü
   paragrafı bu kartta, *"geçmiş ve istisna"* cümlesiyle değişir.
3. **M17-29, M17-30, M17-31.** Yeni tablolar gelir. Yazma arayüzleri Work Hours'un içindedir ve yalnız anahtarı açık işletmede
   görünür.
   - Anahtarı kapalı işletmede iptal ve kilit yazılamaz.
   - Manuel kaydın onay kuralı (Ç2) anahtardan bağımsızdır ve Faz A'dan beri bugünkü manuel ekranında da geçerlidir (M17-50).
     M17-30 yalnız Work Hours'taki arayüzü ekler.
4. **M17-32 (geçiş).** Okuyucular tek fonksiyona bağlanır: panel raporu, anomali, CSV, `/v1/timesheets`, `OwnHours`.
   - Anahtar kapalıyken çıktı bayt bayt aynıdır. Ölçüm: holdingless golden'ları ve `TestTimesheets_TheWeekIsThePanelReportsWeek`.
   - Anahtarı açık işletmede parity ile okunur.
   - CLAUDE.md §5 metni **anahtarlı** yazılır. Emsal ADR 0032 §A.8 ve CLAUDE.md'nin *"İş günü kuralı yalnız yayın anahtarı
     … etkinken uygulanır"* cümlesi: kodu olan, durumu belli bir §5.
5. **M17-33 (talep).** Açık konu 3'ün cevabına göre. Cevap gelmeden anahtar hiçbir işletmede açılmaz. Gerekçe: zincirle çıkan bir
   talep kartı, parity'nin "tamam" dediği bir gün için soru sorabilir ya da tersi olur.
6. **M17-34 … M17-36 (arayüz).** Anahtarlıdır.
7. **M17-37 (yayın).** Sırası: gölge ölçüm → işletme başına açılış → duyuru. Bütün işletmeler geçince zincir okuyucusu (`accumulate`'in
   saat yolu) ayrı bir kartta kaldırılır. Dokunuş anı yön çözümünün (`resolveDirection`) `ClassifyCheckout` kullanımı (`internal/domain/tap/decide.go:795`) kalır.

**Tap ekranı ve kayıt:** yön, tahmin, çalışanın düzeltmesi (ADR 0032 Faz B), `business_day_start` ve `punch_events.direction`
aynen kalır (ADR 0052 K1).

## Yayın stratejisi — öneri, karar değil (M17-32'de sorulur)

| Seçenek | Anlamı | Bedel |
|---|---|---|
| (a) Global zaman anahtarı (`TAPPA_BUSINESS_DAY_FROM` biçimi) | bütün işletmeler aynı anda geçer | herkesin geçmiş rakamı aynı anda değişir; tek pod'da bir yazım hatası herkesi etkiler |
| **(b) İşletme listesi** (env; `TAPPA_STAFF_PASSWORD_TENANTS` emsali, Q56) | her işletme ayrı açılır; önce pilot (KF/KM) | her açılış bir config değişikliği, yani bir deploy; dört işletme için ucuz |
| (c) İşletme ayarı | sahip Account'ta ya da operatör açar | operatörse ADR 0021'in `op_*` listesi genişler (kullanıcı onayı); sahipse sahibin kendi duyurusu olur |

**Öneri (b).**
- Anahtar tek bir fonksiyonda okunur. `ledger.Reader`'a ve `checkin.Service`'e yapı alanı olarak enjekte edilir (CLAUDE.md §7);
  paket düzeyinde durum yoktur.
- Biçim hatası başlangıçta reddedilir (`internal/config`'in kuralı).
- Liste bütün işletmeleri kapsayınca anahtar ve zincir okuyucusu birlikte kaldırılır.
- **Açılış günü:** panel duyurusu (*"records are now counted by punch order …"*, metin M17-37'de) ve entegrasyon rehberi notu.
  Rehber notu, `/v1/timesheets` tüketicilerine en az bir bordro dönemi önceden verilir.

## Açık sorular (orkestratör Q60'tan itibaren açar)

Bu tablodaki *"#N"* yalnız bu tablonun sırasıdır, `open-questions.md`'nin Q numarası değildir. Kartlar soruya *"*Açık sorular* #N"*
diye atıf yapar. Orkestratör satırları Q60'tan başlayarak açınca kartlardaki atıfları Q numarasıyla günceller.

| # | Soru | ADR 0052 | Bloklar |
|---|---|---|---|
| 1 | **K1 yorumunun teyidi:** kaydedilen yön, kaynağın cihaz durumunun karşılığıdır; 5 dk süzgecinin out→in istisnası ve gün modalının görüntü eşleştirmesi onu okur (çalışanın seçimi dahil). Alternatif: motorun otomatik yönü D | §2.1 K1 · açık konu 13 | M17-27, M17-35 |
| 2 | K2 yorumlarının teyidi: kademe = kişinin varsayılanı; kesim dakika çözünürlüklüdür | §2.1 K2 | M17-28 |
| 3 | K3 alt kararının teyidi: arşivden çıkarmada iptaller (oturum, cihaz, davet, istek, parola), `invited`'a dönüş; API'nin yönettiği satır panelden arşivden çıkarılmaz | §2.1 K3 | **bloklamaz** — M17-07 öneriyle ilerler; cevap farklı gelirse kart tarihli blokla değişir |
| 4 | PDF kütüphanesi (bağımlılık mı, elle mi) | açık konu 2 | M17-18, M17-36 (kişi PDF'i) |
| 5 | Talep kartının parity'deki koşulu (§9) | açık konu 3 | M17-33, M17-37 |
| 6 | **Kullanıcıya gidecek soru:** *"Panel hesabı kendi çalışan satırına bağlı bir merkez yöneticisi, bir holding ortağının mekânında kendi saatini elle girerse ne olsun?"* — **(a) giremez:** sahip ya da başka bir merkez yöneticisi girer; holding'e hiçbir şey sızmaz, ADR 0027'ye dokunulmaz; bedel: ADR 0037'den daha sıkı, tek yöneticili işletmede bu saat sahibe kalır. **(b) işaretli yazılır, saha kararı görmez:** ADR 0037 aynen; bedel: holding tetikleyicisi (`holding_feed`) değişir — ADR 0027 değişikliği. **(c) işaretli yazılır, saha kararı görür:** ADR 0037 aynen, kod değişmez; bedel: saha, işverenin bir yöneticisinin kendi kaydına verilen *approved/rejected* kararını görür. Şube yöneticisinin holding manuel yazmaması bu sorudan bağımsız ve kesindir | açık konu 16 | **Faz A kapısı:** M17-49 ve sonrası (M17-50, M17-51, M17-04, M17-07, M17-06, M17-11) başlamaz; geçici davranış yok |
| 7 | **Kullanıcıya gidecek soru:** *"Şube müdürü bir çalışanın unutulan saat talebini onaylarsa saat merkez onaylayana kadar sayılmaz. Çalışanın ekranı bu arada ne desin?"* — bugün uygulama ve tarayıcı *"Approved at …"* der (`internal/domain/claim/open.go:36-41`, `:128-131`; Q50 (5) (b)). **(a) şube müdürü onaylayamaz,** yalnız reddeder ya da merkeze iletir; ekran değişmez; bedel: merkezin iş yükü. **(b) ekran ara bir durum gösterir** (*"sent to head office"*); bedel: ADR 0050 ve CLAUDE.md §9 metin değişikliği, iki platform ve tarayıcı. **(c) bedel olarak kabul:** ekran *"Approved"* der; bedel: çalışan sayılmayan bir saati onaylı sanabilir, merkez reddederse talep hakkı da biter | açık konu 17 | **Faz A kapısı:** #6 ile aynı; geçici davranış yok |
| 8 | Kademe değişikliği ve geçmiş | açık konu 4 | M17-28 |
| 9 | Şube yöneticisi departmanları görür mü (öneri: evet, şubesinin altındakileri) | açık konu 5 | **bloklamaz** — M17-04 öneriyle ilerler; cevap farklı gelirse kart tarihli blokla değişir |
| 10 | Resmi tatil kredisi varsayılanı | açık konu 6 | M17-24, M17-38 |
| 11 | Hastalıkta dinlenme günü; izinli güne gelen dokunuş | açık konu 7 | M17-22 |
| 12 | Roster'a göre geç kalma (CLAUDE.md §5, ADR 0042) — **M17 dışı, karar bekliyor** | açık konu 8 | — (M17'de geç kalma değişmez) |
| 13 | Personelin uygulamada vardiyasını ve iznini görmesi, izin istemesi (§9, ADR 0050) — **M17 dışı, karar bekliyor** | açık konu 9 | — |
| 14 | Yayın anahtarının biçimi | açık konu 10 | M17-32 |
| 15 | `/v1/timesheets` alanlarının parity anlamı | açık konu 11 | M17-32 |
| 16 | Çalışan kodu tekilliği (M17-02'nin sayısıyla öneri) | açık konu 12 | **bloklamaz** — M17-05 öneriyle ilerler; cevap farklı gelirse kart tarihli blokla değişir |
| 17 | **Şube yöneticisinin iptali için dört göz:** belge anında iptal veriyor (varsayılan). Alternatif: bekleyen öneri olsun, merkez onaylasın. Gerekçe: parity'de iptal saati artırabilir | açık konu 14 | M17-29 |
| 18 | Yıllık hakkın oranlanması (belge açıkça karar verilmesini istiyor; öneri: oranlama yok) | açık konu 15 | M17-21 |
| 19 | Dönemli ödeme tipi için `btree_gist` eklentisi mi, kod ve tetikleyici mi | — (M17-05) | M17-05 |
| 20 | RMS ↔ Taptime veri sahipliği (D1–D6) | açık konu 1 | Faz F |

## Sonra (numarasız — kart açılınca sıradaki numarayı alır)

- **Zincir okuyucusunun kaldırılması:** bütün işletmeler parity'ye geçince.
- **Roster'a göre geç kalma:** ADR 0052 açık konu 8; CLAUDE.md §5 ve ADR 0042 değişikliği, kullanıcı kararı.
- **Personelin uygulamada vardiyasını ve iznini görmesi; izin talebi:** açık konu 9; §9 ve ADR 0050.
- **İşletmenin izin matrisini düzenlemesi:** `internal/policy`; Ç1'in dışı.
- **Doğum günü tebriği gönderimi:** ADR 0052 K6.
