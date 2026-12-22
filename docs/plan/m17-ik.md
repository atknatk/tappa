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
   uyarısını üretir. Yorum kullanıcı onaylıdır (2026-12-09): kaydedilen yön (`transactions.type`, çalışanın seçimi dahil)
   okunur. Saat için tek hesap yolu vardır; varlık okuyucuları adlandırılmış istisnadır.
2. **K2 iş günü:** okuma anında çözülür. Kişi başına geçmiş + tek gün istisnası. Kilit erimi kuralı uygulanır. Kullanıcı
   onaylı (2026-12-09): kademe = kişinin varsayılanı ve **tarihlidir** (işletme, şube ve departman değişikliği *"bu günden
   itibaren"* kırılma noktasıdır; geçmiş günler ve kilitli haftalar kaymaz); kesim dakika çözünürlüklüdür.
3. **K3 arşiv:** arşivden çıkarma vardır. Alt karar (kullanıcı kararı 2026-12-09): oturum, cihaz, bekleyen davet, aktivasyon
   isteği ve personel parolası aynı işlemde iptal; durum `invited`. API'nin yönettiği satır panelden arşivden çıkarılamaz; API de arşivden çıkarmaz — K-25'e göre yeniden işe alım yeni satır açar.
4. **K4 rozet renkleri:** belgedeki gibi. CLAUDE.md §9'a İK yüzeyleri için sayılı istisna gelir.
5. **K5 dışa aktarım:** PDF sunucuda üretilir (kütüphane ayrıca sorulur); XLSX stdlib ile.
6. **K6 kişisel veri:** belgedeki gibi tutulur; CLAUDE.md §7 log yasağına eklenir.

**M17-01'in cevapları (kullanıcı kararı 2026-12-09)** — ADR 0052 *Kabul notu*. Kartlar bunları da yeniden tartışmaz:

- **Holding'de öz manuel kayıt yok** (*Açık sorular* #6 → (a)): bağlı merkez yöneticisi eş mekânda kendi kaydını giremez (bağlı
  sahibi kapsamaz); kendi işletmesinde ADR 0037 aynen (`flag`).
- **Şube talebi onaylayamaz** (#7 → (a)): yalnız reddeder ya da merkeze bırakır; çalışanın ekranı değişmez.
- **Group sekmesi şube kapsamlı yöneticiye çizilmez** (#22 → (a)).
- **Tekil anahtar çakışmasının bedeli kabul** (#23): tek tip cevap + değersiz audit satırı + aktör başına oran sınırı.
- Kullanıcı onaylı: kapsam ve kip yönetimi yalnız sahibin; sahibin `self_reviewed_own_entry` istisnası — **yalnız** başka uygun
  onaylayıcı (yazandan başka aktif sahip ya da kipi `all` olan aktif yönetici) yokken (#24); holding satırı iptal
  edilemez (#21); geç kayıt sayacı (her hafta kilitlenebilir).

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
  - **Punch yazmalarının tek kuralı (ADR 0052 Ç1).** Manuel kayıt, iptal, `flag` kararı ve talep reddi için iki koşul birlikte
    gerekir: çalışanın punch'ın iş günü haftasının Pazartesi'sindeki birim ataması kapsamdadır **ve** punch'ın lokasyonu
    kapsamdadır.
    - Manuel kayıtta seçilebilen lokasyonlar kapsamla sınırlıdır.
    - Eş mekân satırına (`location_id` NULL) yalnız merkez dokunur.
    - Faz D'den önce (M17-28 gelene dek) punch'ın iş günü, satırın `business_day_start`'ından okunur; o yoksa işletme
      dilimindeki takvim gününden.
  - **ADR 0037'nin öz-karar kuralı** matrisin üstündedir. Bağlı yönetici kendi kaydına karar veremez, onu iptal edemez, kendi iş
    günü geçmişine, istisnasına ya da kesimine yazamaz, kendi kart alanlarını (`fixed_hours`, `standard_hours_per_day` — kullanıcı
    kararı 2026-12-12 —, ödeme tipi, istihdam tipi, kayıt durumu, `hire_date`, `termination_date`) değiştiremez.
    - Kural her yerde **iki katmanda** zorlanır: alan kapısı ve DB tetikleyicisi (ADR 0037 §4).
    - Sahip `self_decided` damgasıyla geçer.
    - Holding eş mekânında bağlı merkez yöneticisi (sahip değil) kendi manuel kaydını hiç giremez (kullanıcı kararı
      2026-12-09); iki katman, M17-49 ve M17-50.
  - **Talep onayı yalnız sahip ve merkezin** (kullanıcı kararı 2026-12-09); şube kapsamlı yönetici yalnız reddeder ya da bırakır.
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
  > **Not (2026-12-10, orkestratör kararı).** Faz A'nın ADR'si **ADR 0052**'dir: Ç1 (kapsam ve izin matrisi, kullanıcı onaylı) ve
  > içindeki tarihli *"M17-03 uygulama notu (2026-12-10)"*. Faz A'nın sonraki kartları (M17-49, M17-50, M17-51, M17-04 … M17-11)
  > uygulama kararlarını ADR 0052'ye tarihli not olarak ekler; ayrı bir Faz A ADR'si açılmaz. Faz D ve Faz F kendi ADR'lerini bu
  > kurala göre açar.
  > **Not (2026-12-22, Faz D açılışı).** Faz D'nin ADR'si **ADR 0053**'tür (*Kabul edildi, 2026-12-22*): hafta kilidi, anlık görüntü, birim kilidi ve
  > yayın anahtarı. Numara bütün dallarda ölçüldü.
- **Migration:** `main`'in son migration'ı **00117**. M16 Faz H planı (`m16-mobil.md` *"Migration ve ADR numaraları"*)
  **00118–00121**'i ayırmış durumda, ayrıca commit anında numara alacak iki kart var (M16-61, koşullu M16-56).
  - Bu yüzden M17'nin migration'larına burada **numara verilmez**. Aşağıdaki tablo içerik önerisidir.
  - Her kart açılırken bütün dalların son numarası **yeniden ölçülür**:
    `for b in $(git for-each-ref --format='%(refname:short)' refs/heads refs/remotes); do git ls-tree -r --name-only $b -- db/migrations; done | sort -u | tail -3`.
  - Depo goose'u `-allow-missing` olmadan koşar; yürütme sırası numara sırasıdır.
- **Q numaraları:** M17'nin soruları `open-questions.md`'de **Q60–Q83**'tür (M17-01, 2026-12-09); *Açık sorular* #N = Q(59+N).
  **Q84** = #25 (2026-12-10, M17-03 ikinci denetim turu). **Q85–Q88** = #26–#29 (2026-12-20, Faz B planı). **Q89–Q91** = #30–#32 (2026-12-21, Faz C planı). **Q92–Q93** = #33–#34 (2026-12-21, Faz C planının üçüncü göz turu). **Q94** = #35 (2026-12-21, M17-18). **Q95–Q100** = #36–#41 (2026-12-22, Faz D açılışı ve üçüncü göz turu).

> **Kart düzeltmesi (2026-12-10, M17-03 uygulaması sırasında).** M17-03'ün migration'ı **`00122_scope_managers_to_locations.sql`**
> (ölçüm: bütün yerel ve uzak dallarda son dosya `00117`; M16 Faz H **00118–00121**'i ayırmış — kullanılmadı). **Sıra kısıtı:**
> depo goose'u `-allow-missing` olmadan koşar. M17 Faz A M16 Faz H'den **önce** `main`'e girerse veritabanı 00122'de olur ve
> Faz H'nin 00118–00121'i sonradan uygulanamaz → birleştirme anında Faz H'nin (ya da M17'nin) dosyaları yeniden numaralanır.
> Commit anında numara alacak M16-61 ve koşullu M16-56 da aynı ölçümü yapar. Aşağıdaki tablonun M17-03 satırı nesil sayacına
> göre güncellendi (`scope_epoch` → `scope_gen bigint NOT NULL DEFAULT 0`; M17-03 kartının düzeltmesi); `Down` tabloda
> yazıldığı gibidir (`locations` kipli satır ya da kapsam satırı varken reddeder; 2026-12-10 denetiminden beri ayrıca süper
> kullanıcı ya da BYPASSRLS olmayan bir koşucuyu en başta reddeder).

| Kart | İçerik (öneri) | `Down` |
|---|---|---|
| M17-03 | `admin_users.scope_mode` (`all` \| `locations`, `NOT NULL DEFAULT 'all'`; mevcut satırlar `all`) ve `scope_gen` (`bigint NOT NULL DEFAULT 0`, nesil sayacı — M17-03 kart düzeltmesi); `tappa_app`'e `SELECT (scope_mode, scope_gen)`, `UPDATE (scope_mode)`; `CHECK (role <> 'owner' OR scope_mode = 'all')`; `BEFORE INSERT OR UPDATE OF role, unlinked_at, scope_mode` tetikleyicisi: sahibe `all`, canlanan yöneticiye `locations` + yeni nesil, `all` → `locations` geçişinde yeni nesil; kapsam tablosu (`admin_users` satırı × lokasyon × nesil, satırın neslini tetikleyici yazar, lokasyon FK `ON DELETE RESTRICT`; `created_at` yalnız DB varsayılanı `clock_timestamp()`, INSERT yetkisinin dışında). Kimlik tanımcısına yetki verilmez. "Son satır" tetikleyicisi yoktur | `locations` kipli satır ya da kapsam satırı varsa reddeder |
| M17-04 | `ALTER TABLE admin_users ALTER COLUMN scope_mode SET DEFAULT 'locations'` (şube yöneticisinin doğabildiği kartta) | varsayılanı `all`'a döndürür; durumdan ve `unlinked_at`'ten bağımsız herhangi bir `locations` kipli satır varken reddeder. Bu bir **kemerdir**: `Down` mevcut satırları değiştirmez, sızıntının kaynağı eski binary'dir (kontrol M17-11'in binary geri alma ön koşulu) |
| M17-49 | ADR 0037 T148-1: `employees.admin_user_id` (sıcak tablo başına ayrı dosya, FK `NOT VALID`/`VALIDATE`, `CONCURRENTLY` indeks), bağ izi tetikleyicileri, karar tetikleyicileri (`transaction_reviews`, `punch_claim_decisions`, `transactions` manuel `BEFORE INSERT … WHEN (NEW.channel = 'manual')`). Manuel tetikleyici, yazanın kipi `locations` ise `ok`'u da, `site_tenant_id IS NOT NULL` satırı da (`flag` olsa bile) reddeder; bağlı merkez yöneticinin (`role = 'manager'`; bağlı sahip değil) kendi `site_tenant_id IS NOT NULL` manuel satırını her kipte reddeder (*Açık sorular* #6 → (a), kullanıcı kararı 2026-12-09); `site_tenant_id IS NOT NULL AND verdict = 'flag'` olan her satırı reddeder (türetme: holding'de beklemeye gönderme yok). Öz-kart kemeri: `employees`'te iki tetikleyici (INSERT ve UPDATE ayrı), ödeme dönemi tablosunda bağı fonksiyon arar | öneri (ADR 0037'de yazılı değil): bağ varken reddeder |
| M17-50 | `tappa_check_transaction_review`'ın yeni tanımı. Manuel satırda üç kural: karar veren `role='owner'` ya da `scope_mode='all'` olmalı; dört göz (`entered_by ≠ reviewer_id`); tek istisna: yazan sahipse ve başka uygun onaylayıcı (başka bir `resolve_admin_owners_by_tenant` sahibi ya da aktif `all` yönetici) yoksa karar verebilir (`self_reviewed_own_entry` — kullanıcı kararı, 2026-12-09). `tappa_check_punch_claim_decision`'ın yeni tanımı: talep onayında karar veren `role='owner'` ya da `scope_mode='all'` olmalı; ret her kipte (#7 → (a), kullanıcı kararı 2026-12-09) | önceki tanımları birebir geri koyar |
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
  - **Faz A'nın kapıları açıldı (kullanıcı kararı 2026-12-09, M17-01).** *Açık sorular* #6 ve #7 (Faz A'nın başlama kapısı),
    #3 (M17-07'nin başlama kapısı), #22 ve #23 (M17-04'ün sevk kapıları) cevaplandı. Faz A'da başlama kapısı
    kalmadı; kartlar cevapları uygular (aşağıda her kartın kapsamında). Kart içi kullanıcı soruları sürer: Q78 (`btree_gist`,
    M17-05 — **cevaplandı 2026-12-10: (a)**), CLAUDE.md §5 *"Manuel kayıt"* cümlesi (M17-50), CLAUDE.md §9 GRP-1 cümlesi (M17-04).
  - M17-49 ve M17-50 tek sevktir. Backlog T148 satırı orkestratörce
    *"M17-49…M17-51'e taşındı"* diye güncellenir.
- **İş günü yayın anahtarı kalıcı açık** (`TAPPA_BUSINESS_DAY_FROM`, ADR 0052 K2). Bugün öyle; değişirse Faz D durur.
- **PDF bağımlılık sorusu** (ADR 0052 açık konu 2) M17-18'den önce cevaplanır.
- **Faz B'nin iç sırası (2026-12-20, Faz B planı):** M17-12 → M17-13 → M17-14 → M17-16 → (C: M17-20…M17-23) → M17-15 → M17-17
  → M17-18 → M17-19. Günün etiketi izin kaydında olduğu için (Faz B *Liste düzeltmesi* 1) M17-15, M17-17, M17-18 ve M17-19
  M17-23'ü bekler. Kullanıcı soruları: Q85 (M17-14'ün 409 cümlesi ve M17-17'nin *"başka şubeler"* bloğu), Q86 (M17-16'nın
  renkleri), Q63 (M17-18), Q87 (yazı tipi dosyası, M17-18), Q88 (CLAUDE.md §3 satırları, M17-13/M17-14).
- **Faz C'nin iç sırası (2026-12-21, Faz C planı):** M17-20 ∥ M17-21 → M17-22 → M17-23 → (Faz B: M17-15 → M17-17 → M17-18 →
  M17-19) → M17-24 → M17-25 → M17-26.
  - Cevaplananlar (2026-12-21): Q69, Q70, Q77, Q89 (a), Q90 (b), Q92 (a), Q93 (a); Q91 usulle uygulandı.
    - **Q92 (a)** (punch'lı izin günü; M17-21'in sayaçları, M17-22'nin kapı girdisi, M17-17'nin rozetleri, M17-23'ün planlama kapısı,
      M17-25'in sayacı, Faz D'nin uyarısı ve M17-38'in kredisi): punch'lı gün izin kredisi vermez ve hak tüketmez.
    - **Q93 (a)** (hastalıkta dinlenme günü; M17-21, M17-22, M17-23'ün LL-14'ü, M17-38): işaretli her hastalık günü kademe sayar.
  - Faz C'nin açık kullanıcı sorusu kalmadı.
- **Talep kartı sorusu** (açık konu 3, §9) M17-33'ten ve parity yayınından (M17-37) önce cevaplanır.
- **Faz D'nin iç sırası (2026-12-22, Faz D açılışı):** (M17-27 ∥ M17-28) → M17-29 → M17-32 → (M17-31 ∥ M17-33) → M17-34 →
  (M17-35 ∥ M17-36) → M17-30 → M17-37. Gerekçe Faz D *Liste düzeltmesi* 7'dedir. Açık sorular: Q64 (a) cevaplandı (kullanıcı, 2026-12-22; üretim teyidi alındı — özellik üretimde kapalı kalır, parity listesi boş; açılması ayrıca sorulur) (M17-33, M17-37). Q100 (a) kullanıcı kararıdır (2026-12-22; M17-28, M17-31). Cevaplananlar (koordinatör, kullanıcının yetkisiyle, 2026-12-22): Q101–Q108 (M17-33; önerilerin hepsi), Q73 (b),
  Q74 (alanlar kalır, anlamlar rehberde), Q76 (a), ADR 0053 kabul edildi; Q95 (a) (M17-35, M17-36), Q97 — K4 uygulanır
  (M17-34), Q98 (a) (M17-31, M17-34), Q99 (b) (M17-34, M17-35, M17-36). M17-52 (dokunuş anının iptali görmesi) Faz D sırasının
  dışındadır ve kullanıcının onayını bekler.
- **Q13 / işletme silmesi (M16-61):** kişisel veri tablosu (M17-05) silme ve anonimleştirme yollarına girmeden üretime çıkmaz
  (M17-05 kabul kriteri).
- **M16 Faz H'nin migration numaraları:** yukarıda.

## Riskler

| Risk | Etki | Azaltma |
|---|---|---|
| Parity geçişi geçmiş haftaların rakamlarını da değiştirir | müşteri ve bordro tüketicisi (KF-RMS, issue #36'nın bordro hesaplayıcısı) sayıların "kendiliğinden" değiştiğini görür | işletme başına anahtar; açılıştan önce gölge ölçüm; panel duyurusu; rehber notu en az bir dönem önceden (M17-32, M17-37) |
| Kapsam kesişen bir değişikliktir; atlanan tek bir handler başka şubenin verisini sızdırır | §4.5'in tenant içi karşılığı: kişisel veri ve saat sızar | rota envanteri testi: sınıflandırılmamış rota kırmızı (M17-04); süzgeç sorguda, sınırdan önce |
| Kişisel veri log'a, audit'e, CSV'ye ya da `/v1`'e sızar | GDPR; depo public | ayrı dar yetkili tablo; §7 metni; tap yolu ve `/v1` sorguları tabloyu anmaz (tarama testi); audit yalnız alan adı (M17-05) |
| Kademe düzenlemesi kilitli haftaları sessizce yeniden kovalar | kilidin anlamı çöker | kademe tarihlidir (kullanıcı kararı 2026-12-09, ADR 0052 K2): değişiklik *"bu günden itibaren"* kırılma noktası, geçmiş kaymaz; erim kontrolü kademe yazmalarına da uygulanır (M17-28) |
| Şube yöneticisi, manuel `flag` yazıcısından önce doğar | şube yöneticisi `ok` yazar, "şube ekler, merkez onaylar" boşa çıkar | M17-49…M17-51 M17-04'ten önce (Faz A); M17-49 ve M17-50 tek sevk; varsayılan `locations` M17-04'te |
| İptal parity'de saati artırır | şube yöneticisi bir molayı iptal ederek saati büyütebilir | belge gereği anında iptal; dört göz alternatifi açık soru (ADR 0052 açık konu 14); iptal `audit_log`'da ve geçmiş görünümünde; öz-iptal reddi |
| Kapsam satırının yokluğu "her şey" okunur ya da canlanan yönetici eski kapsamla döner | şube yöneticisi merkez olur | açık kip `all` \| `locations` (`locations` + sıfır satır = hiçbir şey); canlanmada `locations` + yeni nesil (`scope_gen`, M17-03 kart düzeltmesi); lokasyon FK `RESTRICT`; kapsam okuma hatası 503 (M17-03, M17-04) |
| Holding manuel satırının kararı sahaya sızar | sahanın `site_punches`'ında işverenin kararı | şube yöneticisi holding manuel satırı yazmaz; bağlı merkez yöneticisi kendi holding kaydını giremez (*Açık sorular* #6 → (a), kullanıcı kararı 2026-12-09); holding'de beklemeye gönderme yok (türetme — ADR 0052 Ç2 ve tabandaki açık konu 16 bağı) — bekleyen holding manuel satırı doğmaz; iki katman (M17-49, M17-50) |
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

**Faz A'nın yürütme sırası:** M17-03 → M17-05 → M17-09 → M17-08 → M17-10 → M17-49 → M17-50 → M17-51 → M17-04 → M17-07 →
M17-06 → M17-11. Kullanıcı kapı sorularını 2026-12-09'da cevapladı (M17-01); sırada başlama kapısı kalmadı, yalnız kart
bağımlılıkları var. Kart içi kullanıcı soruları sürer: Q78 (`btree_gist`, M17-05), CLAUDE.md §5 *"Manuel kayıt"* cümlesi
(M17-50), CLAUDE.md §9 GRP-1 cümlesi (M17-04). Gerekçeler:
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

**Uygulama (2026-12-09).** Kullanıcı açık soruları cevapladı; cevaplar ADR 0052'nin *Kabul notu*nda, bu dosyanın *Açık sorular*
tablosunda ve `open-questions.md`'de (Q60–Q83) yazılı. ADR 0037'nin sonuna tarihli not düşüldü (§13).

**Kapsam ve değişen metinler.**

| Dosya | Bugün | Olacak | Kim |
|---|---|---|---|
| `docs/adr/0052-ik-modulu.md` | — | *Kabul edildi (2026-12-09)*; *Kabul notu* — kullanıcı kararları (2026-12-09) | bu kart (yazıldı) |
| `docs/adr/0037-yonetici-kendi-kaydina-karar-veremez.md` | — | §13 tarihli not: #6 (a) ve dar `self_reviewed_own_entry` istisnası (gövde değişmez) | orkestratörün talimatıyla bu kart (2026-12-09) |
| `docs/handoff.md` §3, konumlanma satırı | *"Bordro/izin/vardiya planlama MVP'de YOK."* | ücret hesabı yok; İK modülü (saat olarak) M17'de, ADR 0052'ye atıf | bu kart (yazıldı) |
| `docs/plan/roadmap.md` kilometre taşı tablosu | M17 satırı yok | M17 satırı: İK modülü, bu dosyaya bağlantı, 51 kart (plan) | orkestratör (yazıldı) |
| `docs/plan/roadmap.md` *"MVP kapsamı dışında"* (`:110-115`) | *"bordro hesabı · izin/tatil yönetimi · vardiya planlama (scheduling)"* | *"bordro hesabı (ücret tutarı; …)"*; izin ve vardiya planlama *"(→ M17)"* işaretiyle güncellendi | orkestratör (yazıldı) |
| `docs/plan/open-questions.md` | — | Q60–Q83: bu dosyanın *Açık sorular* tablosundaki her satır (#N → Q(59+N)); cevaplananlar *"cevaplandı (2026-12-09, kullanıcı)"*, açık kalanlar *"açık — bloklar M17-xx"* | orkestratörün talimatıyla bu kart (2026-12-09) |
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
| §9 *"Panelin 'Group' sekmesi"* (GRP-1) — sekme şube kapsamlı yöneticiye çizilmez (#22 → (a), kullanıcı kararı 2026-12-09) | M17-04 |
| §1 — PDF bağımlılığı (seçilirse) | M17-18 |

**Kabul kriterleri — durum (2026-12-09, M17-01 uygulaması).** ✓ = karşılandı; ⏳ = orkestratörün işi, `state.md`'ye yazılır.
- ✓ ADR 0052'nin durum satırı *Kabul edildi (2026-12-09)*.
- ✓ K1 yorumu, K2'nin iki yorumu ve K3 alt kararı kullanıcıya soruldu ve cevaplandı. Cevap ADR 0052'ye tarihli bir *"Kabul
  notu"* olarak yazıldı. Cevaplanmayan teyit kalmadı.
- ✓ Bu dosyanın *Açık sorular* tablosundaki her satır bir Q numarası taşıyor (Q60–Q83, `open-questions.md`). Cevaplananlar
  *"cevaplandı (2026-12-09)"*; açık kalanların blokladığı kart ya da *"bloklamaz"* yazılı. Açık konu 8 ve 9 *"M17 dışı, karar
  bekliyor"* diye numaralı (Q71, Q72).
- ✓ #6 ve #7 kullanıcıya soruldu ve cevaplandı: ikisi de (a). M17-49 açılabilir.
- ✓ Etiketli orkestratör önerileri kullanıcıya gösterildi ve **onaylandı**; ADR 0052'de ve bu dosyada *"kullanıcı onaylı
  (2026-12-09)"* diye işaretlendi: sahibin `self_reviewed_own_entry` istisnası **kullanıcının sorusunun kapsamına daraltılarak**
  (#24: yalnız başka uygun onaylayıcı yokken); holding satırının iptal edilemezliği (#21);
  geç kayıt sayacı; Group sekmesi (#22 → gizlenir); kapsam ve kip yönetiminin yalnız sahibe ait olması; tekil anahtar
  çakışmasının bedeli (#23 → kabul).
- ✓ Faz A'da başlama kapısı kalmadı; kartlar bağımlılıklarıyla yürür. Kart içi kullanıcı soruları sürer: Q78 (`btree_gist`,
  M17-05), CLAUDE.md §5 *"Manuel kayıt"* cümlesi (M17-50), CLAUDE.md §9 GRP-1 cümlesi (M17-04).
- ✓ Handoff (yazıldı). ✓ Roadmap (orkestratör yazdı: M17 satırı; *"MVP kapsamı dışında"* listesinde *"(→ M17)"* işaretleri).
- ✓ Diff'te CLAUDE.md değişikliği yok.
- ✓ `go test -run 'TestEveryNamedTestExists' ./cmd/tappa/` yeşil; `bash scripts/redline-check.sh` temiz (uygulama turunun
  doğrulaması).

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
- Üretim verisine yalnız **üretim sınırının içinde** erişilir: salt okuma yetkili bir kimlik ya da kümenin içinde geri yüklenmiş
  geçici bir kopya.
  - Üretim yedeğini küme dışında (geliştirici makinesi, CI) geri yüklemek bir **kişisel veri kopyasıdır** ve yapılmaz.
  - `make restore-check` sentetik seed kullanır (`Makefile:124-131`); bu ölçümün aracı değildir.
  - **Gölge ölçüm (6.) de sınırın içinde toplanır:** kümede bir Job ya da sunucuda SQL ile. Satırlar sınırdan çıkmaz, dışarı
    yalnız toplanmış sayılar çıkar. Geçici gölge uygulaması bu yüzden satırları dışarı çeken bir istemci değil, sınırın içinde
    koşan bir sorgu ya da iştir.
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

> **Kart düzeltmesi (2026-12-10, M17-03 uygulaması sırasında).** M17-02 ertelendi — kullanıcı kararı 2026-12-10: bu oturumdan üretime erişim yok; ölçüm Faz A main'e gitmeden önce kullanıcı tarafında koşulur. Tasarım sayıdan bağımsızdır: mevcut yönetici satırları göçte all (bugünkü davranış).

> **Kart düzeltmesi (2026-12-10, M17-03 uygulaması sırasında) — uygulamanın kart metninden ayrıldığı yerler.**
> - **Nesil sayacı seçildi** (kartın "Kart zaman damgası ile nesil sayacı arasında seçer"i): `admin_users.scope_epoch
>   timestamptz` yerine `admin_users.scope_gen bigint NOT NULL DEFAULT 0` (+ `CHECK (scope_gen >= 0)`). Tetikleyici nesli
>   canlanmada ve `all` → `locations` geçişinde bir artırır, başka hiçbir yazmada değiştirmez. Kapsam satırı nesli bir
>   `BEFORE INSERT` tetikleyicisiyle (`admin_user_scopes_take_the_generation`, INVOKER) yöneticinin satırından alır;
>   `admin_user_scopes.scope_gen` `tappa_app`'in INSERT yetkisinin dışındadır. Tek okuyucu (`ReadAdminScope`) yalnız
>   `s.scope_gen = u.scope_gen` satırlarını sayar. Gerekçe: saat geri sıçradığında eski satırlar yeni epoch'un ardına düşüp
>   yeniden sayılabilirdi (fail-open); aynı mikrosaniyedeki iki `clock_timestamp()` da sıra testini bulanıklaştırırdı.
>   Aşağıda "`scope_epoch`" geçen her yer `scope_gen` okunur; `created_at` yine yalnız DB varsayılanıdır
>   (`clock_timestamp()`, INSERT yetkisinin dışında) ama artık bir güvenlik kararının girdisi değildir. ADR 0052 Ç1'e tarihli
>   not düşüldü.
> - **Tekillik nesli de sayar:** `UNIQUE (tenant_id, admin_user_id, location_id, scope_gen)`. Kartın üç sütunlu UNIQUE'i,
>   canlanmadan ya da yeniden şube yapılmadan sonra aynı lokasyonun yeniden verilmesini eski nesildeki (sayılmayan) satırla
>   çakıştırırdı.
> - **Kapsam satırı yalnız yöneticiye:** üretim tetikleyicisi sahip hedefli satırı da reddeder (`restrict_violation`);
>   "owner kapsam satırı taşımaz" DB'de de durur.
> - **Üç yazma sqlc değil, `internal/db/adminscope.go`'da ham SQL'dir** (`SetAdminScopeMode`, `InsertAdminScopeRow`,
>   `DeleteAdminScopeRows`): yüklem `resolve_admin_owners_by_tenant`'ı çağırır ve hiçbir sqlc ifadesi bir `resolve_*`
>   tanımcısını anamaz (`cmd/tappa` `TestResolverAccess_NoSqlcQueryNamesADefiner`); emsal `db.SignInOwners`. Okuyucu
>   `db/queries/adminscopes.sql`'dedir. Kapalı liste taraması (`TestAdminScope_EveryStatementNamingTheScopeIsListed`) iki
>   kaynağı birlikte okur: tabloyu anan ya da `scope_mode` yazan her sqlc ifadesi ve her üretim Go dizesi listededir
>   (okuyucu + üç yazma; silme de listededir), yazmalar yüklemi taşır, hiçbiri `unlinked_at` anmaz. Silmenin yüklemi de
>   aynıdır (daraltır ama kapsam yönetimi sahibin işidir).
> - **Ürünün INSERT'i yönetici `all` iken reddeder** (`u.scope_mode = 'locations'` yüklemi): ters sıra ürün yolunda sessizce
>   düşmez, sıfır satırla geri döner. Nesil mekanizması ham bir INSERT'te de ters sırayı düşürür (iki vaka da testli).
> - **Sıra cümlesi koda uyduruldu** (`state.md` devri): `adminauth.Scopes.Set` sırası = sahiplerin kilidi
>   (`LockActiveAdminOwners`) → aktör kilitli sahiplerde mi → hedef satırın kilidi (`LockAdminMember`) → mevcut kapsam
>   (`ReadScope`) → **önce kip**, sonra hedefin bütün kapsam satırlarının silinmesi, sonra yeni satırlar (her yazmanın kendi
>   yüklemi çözümleyiciyi kilitlerden **sonra** okur) → geri okuma + tek `audit_log` satırı
>   (`admin.membership.scope_changed`). Değişmez: çözümleyici kilitten sonra (`TestScopes_TheOwnersAreReadAfterTheirLock`).
>   Arayüz ve uç bu kartta yoktur; M17-04 `Scopes.Set`'i çağırır.
> - **"Seçenek" tetikleyicisi seçilmedi.** Aktör işareti M17-05'indir ve henüz yoktur; bu kartta kip ve kapsam yazmalarının
>   yetkisi yazmanın kendi yüklemindedir ve kapalı liste taramasıyla tek yola bağlıdır. M17-05/M17-49 onu açarsa `state.md`
>   devrindeki koşullar geçerlidir: yalnız `UPDATE` ve `OLD.scope_mode = 'locations'` (çözümleyicinin `EXECUTE`'u tanımcıda
>   yok — tanımcı yolu ve kayıt INSERT'i kırılmasın), tanımcı, kayıt, davet ve yeniden bağlama yollarıyla test.
>   *(Koşullu "açarsa" geçersiz — aşağıdaki denetim turu düzeltmesi, orkestratör kararı 2026-12-10: tetikleyici isteğe bağlı
>   değildir, sahibi M17-05'tir.)*
> - **Rol yükselmesinde kapsam temizliği `adminauth.Memberships.Change`'dedir** (handler değil): `MakeOwner` hedef
>   yöneticiyse rol yazmasından **önce** aynı işlemde `DeleteAdminScopeRows` koşar; tetikleyici rolle birlikte `all` yazar.
>   Kapsamı olan yöneticinin terfi satırı biten kapsamı (`scope_mode_from`, `scope_locations_from`, `scope_rows_removed`)
>   taşır; merkez yöneticinin terfi satırı M17-03'ten önceki haliyle bayt bayt aynıdır.
> - **503:** `Verify` kapsamı `TouchAdminSession`'dan hemen sonra aynı işlemde okur; okuma hatası `ErrScopeUnavailable`'dır
>   (neden metin olarak taşınır, sarılmaz: `pgx.ErrNoRows` nedeni "oturum yok" okunmasın). Panel kapısı (`requireLogin`) ve
>   giriş sayfası onu 503 + mevcut okuma hatası sayfasıyla (`problemPanelUnavailable`) karşılar; sıradan bir oturum okuma
>   hatası bugünkü gibi girişe yönlenir.
> - **Lokasyon silme cümlesi:** kapsam anahtarı (`admin_user_scopes_location_fk`) `tenant.ErrVenueInManagerScope`'a ve kendi
>   sözcüğüne (`venue-in-scope`, *"A manager's location scope still names this venue…"*) çevrilir; yarışın *"something was
>   added"* cümlesi bu durum için yanlıştı. Kapsam satırları (her nesil) anahtarı tutar; `adminauth.Scopes.Set` (M17-04'ün
>   kapsam yazması) her çağrıda hedefin bütün satırlarını — her nesil — silip yeniden yazar, görünen kapsam aynı olsa bile;
>   eski nesil satırı silindiyse bu bir değişikliktir ve iz bırakır (denetim turu, aşağıda).
> - **Matris paketi `internal/permission`'dır** (saf; `Decide(actor, act, target) → Decision`). Tablo hücreleri aynen; iki
>   kesinleştirme: *"Ödeme tipi oku"* şube yöneticisi için kendi şubesindedir (kapsam her okumada uygulanır; hücredeki ✓
>   "tip gizlenmez" demektir); *"Punch iptali"* eş mekân satırında herkese ✗ (holding satırı M17'de iptal edilemez —
>   kullanıcı onaylı 2026-12-09, M17-29).
> - **`internal/db/triggerexecute_test.go` değişmedi:** o dosya T138'in dokuz fonksiyonudur. Yeni iki tetikleyici
>   fonksiyonunun `EXECUTE`'u `m11schema_test.go`'nun matrisinde ve `TestAdminScope_TheTriggerFunctionsAreTheOwnersAlone`'da
>   (T138'in biçimi) sabitlenir.
> - **CLAUDE.md §3 satırı yapıcı tarafından yazılmadı** (alt ajan CLAUDE.md'yi değiştirmez; önerilen satır rapordadır,
>   orkestratör/kullanıcı aynı commit'e koyar).

> **Kart düzeltmesi (2026-12-10, M17-03 denetim turu).**
> - **00122'nin son yetki kontrolü adlı rollere bakar, "tappa_app dışındaki her role" değil.** Üretimde ADR 0048'in iki
>   BYPASSRLS insan rolü (`tappa_readonly`, `tappa_readwrite`; ADR 0051 §1 madde 15) tablo düzeyi `SELECT` ve her yeni tabloya
>   `SELECT` veren varsayılan ACL taşır; eski biçim Up'ı orada reddederdi (denetçi ölçtü). Kontrol artık `tappa_app`'in bütün
>   maddelerini aynen, ayrıca `PUBLIC`, `tappa_resolver`, `tappa_identitydefiner`, `tappa_holdingdefiner` ve `tappa_feedwriter`'ı
>   sınar (00107/00108/00111/00115 emsali). İki ops rolünün okuması amaçlıdır: tablo da iki sütun da kişisel veri taşımaz, yani
>   "Kişisel veri" mirası (yalnız kişisel veri tabloları için REVOKE) uygulanmaz. Operatörün iki rolü dosyada adlandırılmaz
>   (adlandıran migration opAtVersion için operatör migration'ıdır); erişimleri `m11schema_test.go` matrisi ve
>   `privcatalog_test.go` ile sabittir. Test: `TestAdminScope00122_TheUpRunsBesideTheOpsRoles`.
> - **Down'ın genişletme kontrolü kör bir koşucuyu reddeder** (00082'nin bekçisi): süper kullanıcı ya da BYPASSRLS olmayan bir
>   koşucu FORCE RLS altında iki `EXISTS`'te de 0 satır görür ve dolu bir kapsamı düşürürdü; artık `insufficient_privilege` ile
>   en başta reddedilir. Test: `TestAdminScope00122_TheDownRefusesARunnerThatCannotSeeEveryRow`.
> - **`Scopes.Set` eski nesil satırlarını da temizler:** canlanma nesli ilerletir ama eski satırlar lokasyonun RESTRICT anahtarını
>   tutmaya devam eder; görünen kapsamla aynı bir istek artık silme + yeniden yazma yolunu koşar, eski nesil satırı silindiyse tek
>   normal iz satırını (`rows_removed` ile) yazar, silinmediyse `ErrMemberUnchanged` döner ve hiçbir şey değişmez. Test:
>   `TestScopes_ASetClearsTheRowsOfAnEarlierGeneration`.
> - **Kapalı liste taraması genişledi:** `scope_mode` sözcüğünü taşıyan her üretim dizesi (iki parçaya bölünmüş bir `UPDATE`'in
>   yarısı, `Sprintf`'e verilen sütun adı) ve her sqlc ifadesi, listedeki yazmalar ve tek okuyucu dışında kırmızıdır; kontrol
>   vakaları testin içindedir.
> - **Faz A'nın ADR'si ADR 0052'dir — orkestratör kararı (2026-12-10).** Planın kuralı (*"Migration ve ADR numaraları"* →
>   *"Faz ADR'leri"*) kapsamı ve izin matrisini getiren fazın kendi ADR'siyle başlamasını ister; önceki yapıcı Faz A'yı bu kuraldan
>   kendi yetkisiyle muaf tutmuştu. Karar: Faz A'nın ADR'si ADR 0052'dir (Ç1, kullanıcı onaylı) ve bu kartın uygulama kararları ADR
>   0052'nin içinde tarihli **"M17-03 uygulama notu (2026-12-10)"** olarak durur (ADR 0027 GRP-1, ADR 0028 API-2, ADR 0031 M14-16b
>   emsali; Ç1'deki nesil notu oraya birleşti). Faz A'nın sonraki kartları notlarını oraya ekler; Faz D ve Faz F kendi ADR'lerini açar.
> - **Kip/kapsam tetikleyicisinin sahibi M17-05'tir — orkestratör kararı (2026-12-10).** Yukarıdaki düzeltmenin *"M17-05/M17-49 onu
>   açarsa…"* koşulu bu kararla geçersizdir: tetikleyici isteğe bağlı değildir; M17-05'in kabul kriteridir (aktör işaretini ve öz-kart
>   tetikleyici kalıbını M17-05 kurar ve M17-04'ten önce koşar), M17-04'ün ön koşuludur; M17-49'un notu M17-05'i gösterir.

> **Kart düzeltmesi (2026-12-10, M17-03 ikinci denetim turu).**
> - **Kapalı liste taraması sağlamlaştı** (`internal/db/adminscope_test.go`): dizeler `dosya:satır:sütun` anahtarlı bir dilimde
>   toplanır (eski haritada aynı satırdaki ikinci dize ya da başka paketteki aynı adlı sabit birincisini eziyordu); bir dize yalnız
>   `internal/db/adminscope.go`'da **ve** listedeki adla bir yazmadır; sabit dize birleştirmeleri (`"scope_" + "mode"` dahil) bütün
>   olarak da taranır; tarama `internal/` ve `cmd/`'ye ek olarak `web/` ve `docs/`'u yürür (ölçüm: `go list -deps ./cmd/...`
>   bu dört dizinin paketlerini adlar; `test/`'i `cmd/` altındaki hiçbir binary import etmez). Kontroller ve mutasyonlar testin yorumundadır.
> - **00122'nin Up kontrolünün daraltılmış yarısı** (`PUBLIC` + ürünün dört rolü) eksik fiilleri de sınar (kapsam tablosunda
>   TRUNCATE, REFERENCES, TRIGGER; iki sütunda INSERT ve REFERENCES) ve olumsuz testini aldı:
>   `TestAdminScope00122_TheUpRefusesAProductRoleOrPublicThatReachesTheScope` (adlı rollerin `EXISTS`'i, `PUBLIC`'in tablo maddesi
>   ve `PUBLIC`'in sütun maddesi ayrı ayrı körleştirilince kırmızı; `PUBLIC` vakalarında dört rol yeniden adlandırılır ve fiil
>   `tappa_app` maddelerinin sınamadığı SELECT'tir). Ops rolleri muafiyeti aynen; `scoped-access.sql`'in yazma yetkileri sorusu
>   Q84'tedir (açık, M17-04'ü bloklar).
> - **Zaten var olan kapsamı isteyen reddedilmiş aktör ya da sahip hedef `ErrScopeRefused` alır**, `ErrMemberUnchanged` değil
>   (`Set` silmeyi her çağrıda koşar): `TestScopes_TheDatabaseRefusesWhatTheMatrixWouldRefuse`'a iki vaka.
> - **Üçüncü tur (2026-12-10):** M17-05'in kip/kapsam tetikleyicisi şartnamesi rol yolunu kapsayacak biçimde düzeltildi
>   (`admin_users` kolu `AFTER UPDATE … WHEN (OLD.scope_mode = 'locations' AND NEW.scope_mode = 'all')`, sütun listesiz — yükselt-indir
>   aklaması; INSERT kolu `created_by = aktör` de ister; `tappa.admin_actor` redline kuralı sıkılaştı); M17-04'ün devri iddiasını
>   şartnameyle sınırladı, indirmenin kipi sorusunu ve taramanın `web/`'deki etkisini aldı. Up kontrolünün testinde `PUBLIC` sütun
>   vakası SELECT'e döndü (INSERT'i önce `tappa_app` maddesi cevaplıyordu — ölçüldü), ret mesajı kontrolün kendi cümlesiyle
>   eşleşir, test `asCanCreateRoles` taşır. Tarama aynı dosyadaki dize sabitlerini de katlar (`asFold`; katlanmayanlar yorumunda).
>   ADR 0052 uygulama notu madde 2 tetikleyicinin kapsamıyla sınırlandı.
> - **Dördüncü tur (2026-12-10, yalnız metin):** M17-05'in `admin_users` kolu ikinci koşulu aldı — `NEW.id` aktörse reddeder
>   (sahip kümesi ifadeden sonra okunduğu için `locations` yöneticisi kendi işaretiyle kendini yükseltip geçerdi); testleri
>   (öz-yükseltme, aktör + hedef tek ifadede, koşulsuz mutasyon), kalan sınır (aynı işlemde kolun görmediği bir rol yazmasıyla
>   sahip olmuş aktör — rol yazmasının kendi kapısının işi) ve M17-05'in ölçüp seçeceği `WHEN` genişletme seçeneği yazıldı;
>   bakım yolu adlandırıldı (`tappa_owner` aynı işlemde `DISABLE`/`ENABLE TRIGGER`, testler `session_replication_role`) ve
>   M17-04'ün ops çıkışı ona bağlandı. M17-04'ün devri düzeltildi: rol yolunu bugün yalnız `Memberships.Change`'in Go kontrolü
>   korur, `SetAdminMemberRole` sahip yüklemi taşımaz ve taramadan kaçar. ADR 0052 uygulama notu madde 2'ye *"aktör hedef değildir"*
>   ve işaretin atıf olduğu (Q84) eklendi; `asFold` yorumu adla çözülen tanımlayıcının kaçırabileceği hâlleri, 00122'nin yorumu
>   testin sınadığı fiilleri doğru söyler.
> - **Beşinci tur (2026-12-10, orkestratör, yalnız metin):** tek koşullu eski tarifi taşıyan iki yer (bu kartın *"Seçenek"*
>   maddesi, M17-49'un devri) M17-05'in iki koşuluna bağlandı; kalan sınıra *"aynı ifadede"* hâli ve testine *"aktör de
>   `locations` kipindeyken"* eklendi; bakım yolu işaretsiz yazmaların tamamını sayar ve her birine yolunu verir (elle blok ve
>   M17-05'in üstündeki Down: `DISABLE`/`ENABLE TRIGGER` + commit'ten önce `tgenabled` kontrolü; testlerde DELETE/UPDATE:
>   `replica`; kapsam satırı INSERT fikstürleri: aktör işareti, çünkü `replica` nesil tetikleyicisini de kapatır).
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
  - **Kip tetikleyicisi:** `BEFORE INSERT OR UPDATE OF role, unlinked_at, scope_mode`. Ayrıca
    `CHECK (role <> 'owner' OR scope_mode = 'all')`.
    - `NEW.role = 'owner'` ise `scope_mode := 'all'`. INSERT dalı kapsam satırı silmez. Rol `owner`'a yükselince (UPDATE) kapsam
      satırları aynı işlemde handler tarafından silinir.
    - **Canlanma:** `OLD.unlinked_at IS NOT NULL AND NEW.unlinked_at IS NULL AND NEW.role = 'manager'` ise
      `scope_mode := 'locations'` ve `scope_epoch := clock_timestamp()`.
    - `all` → `locations` geçişinde de `scope_epoch := clock_timestamp()`. Böylece eski kapsam satırları yeniden şube
      yapılan bir merkez yöneticisine dönmez.
    - Kapsam okuması **tek bir okuyucudadır** ve yalnız `created_at >= scope_epoch` olan kapsam satırlarını sayar. Tabloyu anan
      her SQL ifadesi bir tarama testiyle bu okuyucuya bağlanır.
    - **Sıra: aynı işlemde önce kip, sonra kapsam satırları.** `all` → `locations` yazması epoch'u `clock_timestamp()`'e
      ilerletir. Kapsam satırları kipten önce yazılırsa `created_at`'leri epoch'tan küçük kalır ve sessizce düşer (ölçüldü).
      Yöneticiler sayfasının (M17-04) yazması da bu sıradadır; testi var.
    - **Saat geri sıçraması:** `clock_timestamp()` geri giderse (NTP) eski kapsam satırları yeni epoch'tan büyük kalıp yeniden
      sayılabilir; bu fail-open bir yoldur. Öneri: tetikleyicinin artırdığı monoton bir nesil sayacı (`admin_users.scope_gen`;
      kapsam satırı INSERT anında satırın güncel neslini DB'den alır, okuyucu yalnız güncel nesli sayar). Kart zaman damgası ile
      nesil sayacı arasında seçer ve gerekçesini yazar.
    - Gerekçe: kimlik tanımcısı satırı yerinde canlandırır ve SET listesi kipi anmaz. İki canlanma yolu var:
      - davet kabulü (`db/migrations/00085_end_panel_sessions_after_twelve_hours.sql:766-778`);
      - reddedilmiş bağın yeniden kurulması: `identity_relink_refused` (`db/migrations/00072_set_identity_passwords_and_link_legacy_rows.sql:944`,
        UPDATE `:1027-1029`), çağıranı `internal/db/identityaccount.go:36`.
    - Kimlik çözme (`identity_unlink_backfilled`, `00102:705`) canlandırmaz, **çözer**: `unlinked_at = now()` (UPDATE
      `:815-817`).
    - **00102'nin `check_violation` dalı** (`:818-829`): fonksiyon tanımadığı bir CHECK'in adını yakalayınca satırı `disabled`
      yapar. Yeni `CHECK (role <> 'owner' OR scope_mode = 'all')` o listede yoktur. Çözme yolunda tetiklenirse sahibin satırı
      sessizce *disabled* olurdu; tetikleyici sahibe her yazmada `all` yazdığı için tetiklenmemelidir. Kabul kriteri bunu ölçer.
    - Eski kapsamla dönmemeleri, tanımcıya DELETE ya da sütun yetkisi vermeden sağlanır: `NEW`'i değiştirmek yetki istemez ve
      ADR 0031'in matrisi genişlemez.
    - `scope_epoch`'u `tappa_app`'in okuyabilmesi tenant'ın kendi audit'inin söylediğinden fazlasını söylemez. Tanımcı yolları
      canlanmayı zaten o tenant'ın `audit_log`'una yazar: `00072:1033-1035` (`admin.membership.relinked`) ve `00085:807-809`
      (`admin.invite.accepted`). Çözme de yazılır: `00102:838-840` (`admin.membership.unlinked`).
    - **Adlandırılmış bedeller:**
      - pencere içinde bağı çözüp yeniden kurmak bir şube yöneticisini **boş kapsama** düşürür; sahip kapsamı yeniden kurar;
      - aynı yol bağlı bir **merkez** yöneticiyi de boş `locations`'a düşürür: canlanma kolu önceki kipe bakmaz. Sahip kipi
        yeniden `all` yapar (genişletme, yalnız sahip);
      - `SetAdminMemberStatus` (`db/queries/adminmembers.sql:43-50`) ile yeniden etkinleştirme eski kipi geri getirir. Bunu
        yalnız sahip yapar (`internal/adminauth/membership.go:228-229`).
    - Kart iki yolun SET listesini ve hangi sütunun canlanmayı gösterdiğini ölçer. Gerekirse tetikleyicinin sütun listesine
      `identity_id` ya da `status` eklenir.
    - Sahibin bir sahibi yönetici yapmaya indirmesi (*"Make manager"*) kipi değiştirmez; açık bir eylemdir.
  - Yeni tenant tablosu, öneri adı `admin_user_scopes`: `tenant_id`, `admin_user_id`, `location_id`, `created_by` (`NOT NULL`,
    bileşik FK), `created_at`.
    - `created_at` **yalnız DB varsayılanıdır**: `DEFAULT clock_timestamp()`. `tappa_app`'in INSERT sütun yetkisi onu içermez
      (CLAUDE.md §6; emsal `00017:385-417`). Epoch karşılaştırması bu yüzden uygulamanın yazdığı bir değere dayanmaz.
    - Bileşik FK'ler `(admin_user_id, tenant_id)` ve `(location_id, tenant_id)`. Lokasyon FK'si **`ON DELETE RESTRICT`**: kapsamı
      olan bir şube, kapsam kaldırılmadan silinemez.
    - `UNIQUE (tenant_id, admin_user_id, location_id)`.
    - §6 beşlisi. `tappa_app`'e SELECT, INSERT ve DELETE; UPDATE yok.
  - Kapsam yapılandırmadır, kanıt değildir. Her değişiklik `audit_log`'a yazılır.
- **Satırın yokluğu yetki değildir (ADR 0052 Ç1).**
  - `locations` kipinde, kapsam satırı **sıfır** olan yönetici hiçbir kapsamlı veriyi görmez. Bu yasal ve fail-closed bir
    durumdur; "son satır" tetikleyicisi yoktur.
  - `owner` hep `all` kipindedir ve kapsam satırı taşımaz.
  - **Kip ve kapsam yönetimi yalnız sahibindir** (*kullanıcı onaylı (2026-12-09); mevcut kuralı korur*: üyeliği genişletmek bugün
    yalnız sahibe açık, `internal/adminauth/membership.go:228-229`, `internal/handler/dashboard.go:309-316` *"both WIDEN"*).
  - Kapsam satırı INSERT'i ve her `scope_mode` yazması aktör yetkisini **kendi DB yükleminde** taşır (`SetOwnAdminPassword`
    emsali, `db/queries/admins.sql:384`). Yüklemin üç koşulu: aktör **oturum alabilen bir sahiptir**, yani
    `aktör ∈ resolve_admin_owners_by_tenant(@tenant_id)` (`db/migrations/00081_*.sql:97-123`, sahibi `tappa_resolver`;
    `tappa_app`'e `EXECUTE` `:129`; CLAUDE.md §4.5(3)'ün kapalı listesinde); hedef aktörün kendisi değildir; hedef sahip
    değildir.
    - Desen `Memberships.Change`'indir (`internal/adminauth/membership.go:35-43`, `:242-245`, `db.SignInOwners`): önce
      sahiplerin kilidi (`LockActiveAdminOwners`, `:224`), **sonra** çözümleyicinin okuması, sonra hedef satır. Kilitli bir
      satırda bağ çözme ya da yeniden bağlama işlem bitene kadar olamaz; okuma bu yüzden kilitten sonradır. Kip genişletmesi
      (`locations` → `all`) ile sahibin düşürülmesi böylece yarışmaz.
    - **`tappa_app` `unlinked_at`'i okuyamaz** (ADR 0031 R16; `00069:248-250`; `internal/db/privcatalog_test.go:317`;
      `db/queries/adminmembers.sql:6-7`). `role = 'owner' AND status = 'active'` tek başına bağı reddedilmiş bir sahibi de
      sayardı (backlog T171/T179'un dersi). `tappa_app`'e bu sütunu vermek kullanıcı onayı + ADR 0031 değişikliği ister;
      **yapılmaz**. "Bağı çözülmemiş" yalnız çözümleyiciden okunur.
    - Kapalı liste taraması: `admin_user_scopes`'a INSERT eden ve `scope_mode` yazan her sqlc ifadesi kapalı bir listededir;
      listede olmayan bir yazma kırmızıdır (M17-05'in pozitif listesinin eşi). Tarama ayrıca bu ifadelerin hiçbirinin
      `unlinked_at` anmadığını sınar.
    - **Seçenek (kart seçer)** *(geçersiz — biçim ve koşullar M17-05'in kabul kriterindedir; `admin_users` kolu ayrıca aktörün
      hedefin kendisi olmamasını ister):* aktör işareti (M17-05) geldiğinde kip tetikleyicisi `locations` → `all` geçişini ve kapsam
      satırı INSERT'ini aktör `resolve_admin_owners_by_tenant` kümesinde değilse reddeder. Bu, öz-kart kemerinin (M17-49)
      simetriğidir. Tetikleyici `SECURITY INVOKER`'dır ve panel yazmasında `tappa_app` olarak koşar; gövdesi `admin_users`'ı
      `unlinked_at` ile **sorgulayamaz** (ölçüldü, aşağıda), bu yüzden kümeyi çözümleyiciden alır. Kart seçmezse gerekçesini
      yazar.
    - **Tetikleyicide `OLD`/`NEW.unlinked_at` serbesttir** (ölçüldü, Postgres 16, geçici bir kümede): `unlinked_at`'te `SELECT`
      yetkisi olmayan bir rolün `UPDATE`'i `BEFORE UPDATE OF role, unlinked_at, …` tetikleyicisini koşturuyor ve `SECURITY
      INVOKER` gövde `OLD.unlinked_at`/`NEW.unlinked_at`'i okuyabiliyor: bunlar satır değeridir, sütun yetkisi istemez. Aynı
      rolle koşan bir INVOKER gövdesinin `SELECT … FROM admin_users WHERE unlinked_at IS NULL` sorgusu ise *"permission denied"*
      veriyor. Kip tetikleyicisinin canlanma kolu yalnız satır değerini okur; geçerlidir.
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
| Yönetici kapsamı ve kipi | ✓ (kendisi ve başka bir sahip hariç) | ✗ (*kullanıcı onaylı (2026-12-09); mevcut kuralı korur*: genişletme yalnız sahibin) | ✗ |
| Vardiya oku | ✓ | ✓ | kendi şubesi |
| Vardiya planla, şablon, haftayı kopyala | ✓ | ✓ | kendi şubesi |
| Kapak vardiyası için başka şubeden kişi arama | ✓ | ✓ | vardiya planlama yetkisiyle (HR-REF §1.2.11 istisnası); sonuç yalnız ad, kod ve departman adı |
| İzin oku / işaretle / iptal | ✓ | ✓ | kendi şubesi |
| İzin onay ve ret; izin tipi, hak, tatil yönetimi | ✓ | ✓ | ✗ |
| Manuel punch ekle | ✓ (`ok`) | ✓ (`ok`) | kendi şubesi (`flag`, Ç2) |
| Holding eş mekânında manuel punch | ✓ (`ok`) | ✓ (`ok`); bağlı merkez yöneticinin **kendi** kaydı ✗ (#6 → (a), kullanıcı kararı 2026-12-09); beklemeye gönderme yok (türetme — ADR 0052 Ç2 ve tabandaki açık konu 16 bağı) | ✗ (kesin, Ç2) |
| **Dokunuş `flag` kararı** (`nfc`, `qr`, `qr_live`) | ✓ | ✓ | kendi şubesi (bugünkü yetki, kapsamla daraltılmış — Tappa eki, kart teyit eder) |
| **Manuel `flag` kararı** (`manual`) | ✓ (yazanı değilse; kendi yazdığına **yalnız** başka uygun onaylayıcı yokken: `self_reviewed_own_entry` — kullanıcı kararı 2026-12-09, #24) | ✓ (yazanı değilse — dört göz) | ✗ |
| **Talep onay ve ret** | ✓ (onay manuel satırı `ok`) | ✓ (`ok`) | ret: kendi şubesi (kesin). **Onay ✗** (#7 → (a), kullanıcı kararı 2026-12-09): merkeze bırakır |
| Punch iptali | ✓ | ✓ | kendi şubesi, anında (HR-REF §4.6; dört göz alternatifi açık soru) |
| Hafta kilidi | ✓ | ✓ | ✗ |
| İş günü geçmişi ve istisnası; **iş günü kademesi** (`locations`, `departments`, `employees.day_cutoff`) | ✓ | ✓ | ✗ (salt okunur; HR-REF §4.6 *"HR settings editors (head office)"*) |
| **Mekân kanıtı** (statik IP aralıkları, GPS ve yarıçap, Wi-Fi) | ✓ | ✓ | ✗ (ev IP'siyle §5 satır 6'da `ok` üretmesin; `locationactions.go:109`'da bugün rol kapısı yok — ADR 0037 §8) |
| **Plaket işlemleri** (montaj, değiştirme, sökme, kayıp/emekli) | ✓ | ✓ | ✗ |
| **Canlı QR ekranı** ekleme ve kaldırma | ✓ | ✓ | ✗ |
| Lokasyon ve departman oluşturma, adlandırma, silme | ✓ | ✓ | ✗ |
| Bağlı yöneticinin **kendi** kart alanları (`fixed_hours`, `standard_hours_per_day` — kullanıcı kararı 2026-12-12 —, ödeme tipi dönemleri, istihdam tipi, kayıt durumu, `hire_date`, `termination_date`, kendi `day_cutoff`'u) | sahip: ✓ (`self_decided`) | ✗ (ADR 0037 kalıbı; fazla mesai, uygunluk ve yeniden kovalama doğurur) | ✗ |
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
- **Canlanan yönetici eski kapsamla dönmez.** İki canlanma vakası:
  - göç öncesi `refused`/`unlinked` bir `manager` satırı davet kabulüyle (`00085:766-778`) canlandırılıyor;
  - göç sonrası kimlik çözme (`identity_unlink_backfilled`, `00102`) ve ardından `identity_relink_refused` (`00072:944`) ile
    yeniden bağlama (bağlı bir **merkez** yöneticiyle de: o da boş `locations`'a düşüyor).

  İkisinde de satır `locations` kipine ve yeni bir `scope_epoch`'a dönüyor; eski kapsam satırları sayılmıyor, okuma boş.
- **Üçüncü vaka, canlanma değil:** `all` → `locations` geçişi. Epoch ilerliyor, önceki kapsam satırları sayılmıyor. Aynı işlemde
  önce kip, sonra yeni kapsam satırı yazılınca yeni satır sayılıyor; ters sırada sayılmıyor (sıra testi).
- Mutasyonlar (her biri testi kırmızıya döndürüyor): tetikleyicinin `unlinked_at` kolunu kaldırmak; tetikleyicinin
  `all` → `locations` epoch kolunu kaldırmak; okumanın `scope_epoch` (ya da seçilen nesil sayacı) yüklemini kaldırmak.
- **Sahibin bağ çözmesi *unlinked* bırakır, *disabled* değil.** Yeni CHECK altında bir sahip `identity_unlink_backfilled` ile
  bağını çözünce satır `unlinked_at` dolu ve `status` değişmemiş kalıyor; 00102'nin `check_violation` dalına (`:818-829`)
  düşmüyor (gerçek Postgres testi).
- Yeni bir `owner` satırı tetikleyiciyle `all`. INSERT dalı kapsam satırı silmiyor. Göç öncesi satırlar `all`. (Yeni `manager`
  satırının `locations` doğması M17-04'ün kabul kriteridir; varsayılan orada değişir. **M17-03 ile M17-04 arasında doğan yönetici
  satırları M17-04'ten sonra da `all` kalır**; M17-04 bunları dönüştürmez.)
- `admin_user_scopes.created_at`'i uygulamanın yazamadığı (`has_column_privilege`) ve `CHECK (role <> 'owner' OR
  scope_mode = 'all')`'nın reddettiği ölçüldü.
- Kapsam ve kip yazan ifadeler `tappa_app` olarak koşuyor ve aktör `resolve_admin_owners_by_tenant` kümesinde değilse sıfır
  satır dönüyor: sahip olmayan aktör, pasif sahip, **bağı reddedilmiş sahip** (`role = 'owner'`, `status = 'active'`,
  `unlinked_at` dolu), aktörün kendisi ve sahip hedef. Her biri için olumlu kontrol var. Mutasyon: üyeliği çözümleyici yerine
  `role`/`status`'tan okumak, bağı reddedilmiş sahip vakasını kırmızıya döndürüyor. Küme sahiplerin kilidinden sonra okunuyor.
- Kapalı liste taraması var: listeye girmemiş bir yazma ifadesi eklemek ve listedeki bir ifadenin `unlinked_at` anması testi
  kırmızıya döndürüyor. `privCatalogAllowed`'da `tappa_app`'in `admin_users` sütunları `unlinked_at`'siz kalıyor.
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

> **Uygulama (2026-12-12).** Migration'lar **00129–00133** (ölçüm: `git ls-remote --heads origin` 172 dal; yerelde eksik iki uç —
> `aasa-invite-link`, `m16-store` — çekildi; bu dal dışındaki en yüksek dosya `00121`, bu dalda `00128`). Dosyalar:
> `00129_link_manager_logins_to_employees.sql` (sütun + `NOT VALID` anahtar), `00130_validate_the_manager_link.sql` (`VALIDATE`),
> `00131_index_the_manager_link.sql` (`NO TRANSACTION`, `CONCURRENTLY`, kısmi indeks `(tenant_id, admin_user_id) WHERE admin_user_id
> IS NOT NULL`), `00132_trail_the_manager_link_and_belt_the_own_card.sql` (bağ izi + öz-kart kemeri), `00133_refuse_self_decisions.sql`
> (iki karar tetikleyicisinin yeni gövdesi + manuel tetikleyici); `internal/policy` (T148-2), `internal/domain/tenant/daycutoff.go`
> (işaret), `internal/handler/daycutoff.go`; testler `internal/db/managerlink_test.go`, `internal/domain/tenant/owncard_db_test.go`.
> Kararlar ve sapmalar, gerekçesiyle:
> - **🔴 Kullanıcı kararı 2026-12-12 — `standard_hours_per_day` korunan listede.** M17-05'in listesine `employees.standard_hours_per_day`
>   eklendi: `fixed_hours` 0 iken izin gününün değeri (`workweek.Contract.LeaveDayMinutes`, `internal/domain/workweek/contract.go`)
>   ona düşer, yani bağlı yöneticinin kendi izin günü değerini değiştirmesi olurdu. `default_pay_type` listede **değildir** (kararın
>   kendisi). 00132 sütunu kemerin `UPDATE OF` listesine ve "gerçekten değişti" denetimine (UPDATE'te `IS DISTINCT FROM OLD`,
>   INSERT'te doğduğu 8'den farklı) ekler; tek yazarı `SetEmployeeEmployment`'tır (`Staff.withCard`, işaretli; yeniden sayıldı:
>   seed, `/v1`, tap/aktivasyon ve fikstürler yazmaz). Testler: `TestOwnCardBelt00132_ALinkedManagerCannotChangeTheirOwnFields`
>   (`mlProtected`: UPDATE ve INSERT), `…_OnlyAReallyChangedFieldCounts`, `…_TheStandardDayIsInTheUpdateOfList` (sütunu listeden
>   çıkaran mutant ısırır) ve mutasyon setinde "gerçekten değişti" denetiminden çıkaran mutant.
> - **Sütunun yetkisi.** `tappa_app`'ın `employees`'teki tablo düzeyi SELECT/INSERT/UPDATE'i (`00003`) yeni sütunu kapsar; PostgreSQL'de
>   sütun düzeyi REVOKE tablo düzeyi yetkiyi daraltamaz ve daraltmak `employees`'in yetkilerini sütun listesine çevirmek olurdu — ADR
>   0037 §4 bunu (definer ve sütun listesi) reddetti (Tehdit 1'e karşı kazanç yok). 00129'un Up'ı `tappa_app`'ın üç fiilini ve PUBLIC ile
>   ürünün dört tanımcı/yazar rolünün sütuna hiç erişmediğini sınar. Bugün hiçbir ürün ifadesi sütunu yazmaz; iki pinli yazar (sahibin bağ
>   ifadesi, `CreateEmployee`'de taşıma) ve tarama testi M17-51'indir.
> - **Bağ izi.** Tek fonksiyon (`employees_record_the_manager_link`), iki tetikleyici (`employees_manager_link_born`: `AFTER INSERT … WHEN
>   (NEW.admin_user_id IS NOT NULL)`; `employees_manager_link_changed`: `AFTER UPDATE OF admin_user_id … WHEN (OLD … IS DISTINCT FROM
>   NEW …)`); `audit_log` satırı `action = 'employee.manager_link_changed'`, `target` = çalışan id'si, `detail = {"from", "to"}`,
>   `actor_id` NULL. Satırı `tappa_app` silemez/değiştiremez (42501), sahibi `audit_log`'un append-only tetikleyicisi reddeder.
> - **Karar tetikleyicileri (00133).** `tappa_check_transaction_review` ve `tappa_check_punch_claim_decision` aynı imza ve tetikleyiciyle
>   yeniden tanımlandı; 00005/00068'in sahte kimlikte tutan maddeleri olduğu gibi kaldı. Bağlı yöneticinin kendi kaydına kararı (onay ve
>   ret) reddedilir; mesajlar alanın bugünkü eşleme öneklerini taşır. Alanda bugün: bağlı yöneticinin öz-incelemesinin reddi
>   (`self-review forbidden …`) → `ErrSelfReview`, öz-talebinin **reddinin** reddi (`… the decider is the claimant …`) →
>   `ErrSelfDecision` — ikisi kendi cümlesini verir. **Talep onayının** reddi (onay önce manuel satırını yazar ve onu manuel tetikleyici
>   reddeder: bağlı yöneticinin kendisininkini `manual_record_self_ok`, şube yöneticisininkini `manual_record_ok_writer`), manuel
>   INSERT'in bütün retleri ve manuel kayda incelemenin reddi (`manual_review_needs_head_office`) **M17-50'ye kadar 500'dür**. Manuel
>   satıra karar **aktif** (`status = 'active'`) bir sahip ya da aktif `all` kipli yönetici ister (`CONSTRAINT
>   manual_review_needs_head_office`; yönetici satırına çözülmeyen, rolü NULL ya da pasif karar veren de reddedilir — fail-closed;
>   `TestSelfDecisions00133_ABranchManagerDecidesNoManualRecord`, mutasyon setinde "aktif" koşulunu çıkaran mutant). Tap kaydının
>   incelemesi değişmez: karar verenin üyeliğini ve durumunu okumaz (M17-50'nin devri). Şube yöneticisinin başkasının talebini
>   **reddi** bugün geçer (kayıt yazılmaz, fonksiyon kip okumaz) — M17-50.
> - **Manuel tetikleyici** (`transactions_manual_names_its_writer`, `BEFORE INSERT … WHEN (NEW.channel = 'manual')`): kollar sırasıyla
>   ve her biri `CONSTRAINT` adıyla — `manual_record_writer` (`entered_by` bu işletmenin **aktif** yönetici satırı değil: yok, başka
>   işletmenin, pasif, NULL), `manual_record_self_site`, `manual_record_branch_site`, `manual_record_site_pending`,
>   `manual_record_ok_writer`, `manual_record_self_ok`. Kollar örtüşür (ör. eş mekânda öz `flag`'i hem `self_site` hem `site_pending`
>   reddederdi); kart her kolu istediği için sıra özelden genele kuruldu ve her test reddi koluna adıyla bağlar, böylece kartın adlandırdığı
>   mutasyonlar (holding kolu, holding `flag` kolu) başka bir kol aynı satırı reddetse de kırmızıya döner. Tap kanalları fonksiyona girmez:
>   gövdesi her şeyi reddeden bir fonksiyonla değiştirildiğinde `nfc`, `qr`, `qr_live` satırı yine yazılır (ölçüldü). `WHEN` bir gün
>   kaybolursa fonksiyon manuel olmayan satırı **atlar, reddetmez** (§4.6: kayıt kaybolmaz; `TestSelfDecisions00133_WithoutItsWhenATapIsStillWritten`
>   tetikleyiciyi `WHEN`'siz yeniden kurup ölçer, ilk turun reddeden bekçisi mutant olarak ısırır).
> - **Öz-kart kemeri (00132).** `employees_belt_the_own_card`: `employees_own_card_on_insert` (`BEFORE INSERT … WHEN (NEW.admin_user_id
>   IS NOT NULL)`) ve `employees_own_card_on_update` (`BEFORE UPDATE OF fixed_hours, standard_hours_per_day, employment_type,
>   registration_status, hire_date, termination_date, day_cutoff … WHEN (OLD.admin_user_id IS NOT NULL OR NEW.admin_user_id IS NOT
>   NULL)`). Fonksiyon önce yalnız
>   **gerçekten değişen** korunan alana bakar (UPDATE'te `IS DISTINCT FROM OLD`, INSERT'te sütunun doğduğu değerden farklı); değişen
>   yoksa geçirir. Sonra fail-closed: işaret de kaynak da yoksa, ikisi birlikteyse, kaynak `api`/`migration` dışındaysa, aktör `NEW.tenant_id`'de
>   `status = 'active'` bir yönetici satırına çözülmüyorsa ve aktör `OLD`'un ya da `NEW`'in bağlı girişi olup sahip değilse 42501.
>   `employee_pay_periods_belt_the_own_card`: `BEFORE INSERT OR UPDATE`, her yazmada aynı fail-closed kurallar; bağ ve aktörün rolü tek
>   ifadede `FOR SHARE OF e` ile okunur; aktör `NEW.tenant_id`'ye bağlıdır (C'nin bağlamında C'nin sahibiyle KM'nin kişisine yazılan
>   dönem reddedilir — `TestOwnCardBelt00132_ThePayPeriodsAreBeltedForEveryWriter`; bağı bağlama çeviren mutant ısırır). DELETE kolu yok (`tappa_app`'ın DELETE yetkisi yok). Kaynak iki değeri kabul eder: `/v1`
>   koşucusunun `api`'si ve migration'ların `migration`'ı; bilinmeyen değer reddedilir.
> - **Yazarlar yeniden sayıldı (ölçüldü).** Korunan sütunu yazan ürün ifadeleri: `SetEmployeeEmployment` (`db/queries/employeecard.sql`;
>   `Staff.withCard` işaretli) ve `SetEmployeeDayCutoff` (`employees.sql`; **artık işaretli**: `SetCutoffCommand.Actor`, kişi düzeyinde
>   işlemin ilk ifadesi `Actor.Mark`, aktör komutun işletmesi ve `ActorID`'si değilse `ErrNoCardActor`; diğer düzeyler korunan alan yazmaz
>   ve aktör istemez). Panel oturumun doğrulanmış aktörünü geçirir (`internal/handler/daycutoff.go`, `Actor: id.Admin.Actor()`):
>   `TestBusinessDayDB_APersonsCutoffIsWrittenWithTheSessionsActor` gerçek oturumla sahibin kendi bağlı satırına kişi düzeyinde yazar
>   (iz satırı oturumun yöneticisini adlandırır); satır çıkarılınca basış 500'dür. `ErrNoCardActor` eşlenmedi (500 sorun sayfası —
>   doğrulanmış oturumda olamaz). `termination_date`'in yazarı yok (M17-07). `CreateEmployee`/`CreateEmployeeFromAPI` korunan sütun ve bağ yazmaz
>   (bağsız → `WHEN` yanlış). Tap ve aktivasyon yolu: `status`/`activated_at` (`invites.sql`'in aktivasyonu, kilidi `invitequeue.sql`'in
>   `FOR SHARE`'i), deaktivasyon, taşıma, adres, dış referans, `/v1` upsert'ü — hiçbiri korunan sütun değil; kemer fonksiyonu her şeyi
>   reddedecek şekilde değiştirildiğinde de geçtikleri ölçüldü (aktivasyon ürünün kendi ifadesiyle: `store.ConsumeInviteAndActivate`
>   onaylı bir davette `tappa_app` olarak koşar, yani SET listesinin bir gün korunan bir sütunu yazması bu testi kırmızıya çevirir). Ödeme dönemi: yalnız `Staff.SetPayType`'ın üç ifadesi (işaretli); `/v1`,
>   sandbox, seed ve migration yazmaz. Tanımcılar `employees`'e yazmaz. `test/fixtures/daycutoff.go`'nun yazdığı test çalışanı bağsızdır.
> - **Seed.** Ölçüldü: seed bağ, ödeme dönemi ve korunan alan yazmaz; kemerin `WHEN`'i seed'in `employees` INSERT'lerini dışarıda tutar.
>   Seçilen yol **seed'lenmiş sahibin aktörüdür** (kemer onu sıradan bir sahip gibi okur, özel kol gerekmez) ve bugün kurulacak bir şeyi
>   yoktur; seçilmeyen yol (R5d'de adıyla bir seed istisnası) yoktur. `TestSeed_WritesNoLinkNoPayPeriodAndNoProtectedField` seed'in bu
>   hâlini pinler: seed bir gün bunlardan birini yazarsa test kırmızıdır (kemer de reddeder) ve yol o gün kurulur.
> - **Bakım yolu.** Redline R5d kaynak işaretini yalnız `/v1` koşucusuna ve migration'lara bırakır; runbook onu adlandıramaz. Elle düzeltme
>   00126'nın yolunu izler: tek işlemde tek tetikleyiciyi kapat, yaz, aç, commit'ten önce `tgenabled = 'O'` ölç (`deploy/README.md`,
>   *"M17-49"*; `TestOwnCardBelt00132_TheMaintenancePathDisablesOneTriggerAndChecksItIsBack`). `ALTER TABLE … DISABLE TRIGGER` commit'e
>   dek SHARE ROW EXCLUSIVE alır (ölçüldü: okuma, `FOR SHARE`, `FOR KEY SHARE` geçer; `UPDATE` bekler); runbook'un iki cümlesi (bu
>   kartın ve 00126'nın bölümü) ACCESS EXCLUSIVE diyordu, düzeltildi.
> - **T148-2.** `policy.Context.SubjectEmployeeID` → `SubjectAdminID` (kaydın çalışan satırının bağlı olduğu giriş; aynı id uzayı).
>   `sys:no-self-review` yalnız `ReviewerID == SubjectAdminID` iken ve rol (`actor:role`) `owner` değilken ateşler; rol yoksa ya da
>   string değilse ateşler (fail-closed). Guardrail sayısı ve `sys:` sınıfı aynı; Rules ekranının planlı basamağı M17-51'e (T148-6) kalır.
> - **🔴 Sapma — `self_decided` damgası bu kartta yazılmadı.** Kabul listesindeki *"bağlı sahibin kendi eş mekân manuel kaydı `ok` doğuyor
>   ve audit `detail`'i `self_decided: true` taşıyor"* maddesinin DB yarısı (kayıt `ok` geçer) ölçüldü
>   (`TestSelfDecisions00133_HoldingManualRecords`). Damga ise alanın iz satırının `detail`'idir (ADR 0037 §4 tablosu, §10 T148-3:
>   *"`review`, `claim`, `manual`: … `self_decided`"*); doğrudan ifade iz satırı yazmaz, tetikleyiciye ikinci bir audit yazarı eklemek
>   M17-50'nin alan satırıyla ikiz satır doğururdu. M17-50'nin kabul kriteri aynı maddeyi alan katmanında taşır (aşağıdaki devir).
> - **Bağ yokken davranış.** Tek görünür fark: her manuel satırın `entered_by`'ı bu işletmenin aktif yönetici satırı olmalı (ürün yolu
>   zaten böyle yazar). Başka paketlerin test fikstürleri buna göre düzeltildi (manuel satır aktif bir sahip adlandırır; eş mekânda
>   `flag` manuel satırı artık doğmaz — `TestSitePunches_OutcomeMappingIsTotal`'ın iki manuel `flag` hücresi reddi bekler,
>   `TestHoldingCheck_ChannelRules` CHECK'leri kapıyla birlikte manuel tetikleyiciyi de kapatarak ölçer); eski Down'ları HEAD'de tek
>   başına koşan testler (00064, 00124) önce 00132'nin Down'ını koşar (kemerin `UPDATE OF` listesi o sütunlara bağlıdır); kimlik
>   yürüyüşleri bağları işlem içinde kenara alır (`managerLinkSetAsideSQL`); `aiLaterSkips`'e 00131 (ve `admin_user_id` sütun adına
>   adlandırılmış istisna), `opAtVersionSkips`'e 00129–00133.
>
> **Devir — M17-50'ye.** (1) Hata eşleme constraint adlarıyla: manuel tetikleyicinin altı adı ve `manual_review_needs_head_office` bugün
> 500'dür; talep onayının manuel satırındaki ret de. (2) `self_decided: true` damgası (sahibin üç yolda kendi kaydı) alan iz satırına
> yazılır. (3) Dört göz ve talep onayının sahip/merkez kemeri 00133'ün gövdelerinin üstüne `CREATE OR REPLACE` ile yazılır; manuel
> tetikleyicinin sonraki tanımı da orada. (4) **Deploy'dan önce:** canlanan ve yeniden davet edilen yöneticiler `scope_mode =
> 'locations'` olur (00122'nin tetikleyicisi, `unlinked_at` NOT NULL → NULL: 00072, 00077, 00085'in yolları) ve kapsam satırı olmadan
> doğar; onların sıradan manuel girişi (`ok`) `manual_record_ok_writer`'a, talep onayı da onayın manuel satırında aynı kola takılır —
> **bugün 500**. M17-50 bunu deploy'dan önce cümleye ya da `flag` yoluna çevirir. (5) Şube yöneticisinin başkasının talebini **reddi**
> bugün geçer (kayıt yok; talep fonksiyonu kip okumaz) — kartın #7 → (a) kuralı. (6) **Tap kaydının incelemesi** karar verenin üyeliğini
> ve durumunu okumaz (yalnız manuel kayıt kolu `status = 'active'` ve NULL rolü reddeder): M17-50'nin `CREATE OR REPLACE`'i **her**
> inceleme için `a.status = 'active'` + NULL rol reddi ekler; `reviewer_id`'ye `admin_users (id, tenant_id)` bileşik anahtarı ayrıca
> düşünülür (backlog adayı; tarihsel satırlar `NOT VALID` + ayrı `VALIDATE` ister).
> **Devir — M17-51'e.** Bağın iki yazarı `tappa_app`'ın tablo düzeyi yetkisiyle yazar; eklemede taşıma korunan alan yazmadığı için kemerden
> geçer (ölçüldü); bağın aktörlü audit satırını uygulama ayrıca yazar (DB satırı `actor_id` NULL). (a) **Kabul edilmiş bedel (ADR 0037
> §5):** "bağı çöz → düzenle/karar ver → yeniden bağla" dizisi kemerden ve bütün denetimlerden geçer (bağsız satır kemere girmez;
> her adım ayrı ifadedir) — bağ ekranının sahip kapısı ve iz satırı onu görünür kılar, DB engellemez. (b) Bağın yazarlarını süzen tarama
> testi **ilk bağ yazarıyla birlikte ya da ondan önce** gelir. (c) **Öneri (karar M17-51'in):** 00126 biçiminde bir DB kemeri —
> `BEFORE UPDATE OF admin_user_id` tetikleyicisi, aktör `NEW.tenant_id`'nin aktif bir sahibine (`resolve_admin_owners_by_tenant`)
> çözülmüyorsa reddeder; eklemede taşıma (`CreateEmployee`'nin bağlı doğurduğu satır) serbest kalır. **Devir — M17-06/M17-28/M17-07'ye.**
> Kart alanlarının ve kişinin gün dönümünün alan kapısı onlarındır; bugün kemerin reddi (42501) bu yollarda 500'dür. M17-07'nin
> `termination_date` yazımı SET listesinde olmalıdır (`UPDATE OF` başka bir BEFORE tetikleyicisinin değiştirdiği sütunu görmez).

> **Devir notu (2026-12-10, M17-03 denetiminden; orkestratör kararıyla düzeltildi, 2026-12-10).** Öz-kart kemerinin simetriği olan
> kip/kapsam tetikleyicisi (aktör `resolve_admin_owners_by_tenant` kümesinde değilse — `admin_users` kolunda ayrıca aktör hedefin
> kendisiyse — `locations` → `all` ve kapsam satırı INSERT'i reddedilir) **bu kartta yazılmaz; sahibi M17-05'tir** (orkestratör kararı 2026-12-10: aktör işaretini M17-05 kurar ve M17-05
> M17-04'ten önce koşar). Koşulları ve testleri M17-05'in kabul kriterindedir.
>
> **Not (2026-12-10, M17-05 denetim turu 1) — öz-kart kemerinin yazarları ve tetikleyicinin şekli.**
> - **Korunan bir sütunun her yazarı `Actor.Mark`'ı çağırır** (işlemin ilk ifadesi; `internal/adminauth/actor.go`). Kart yazmaları
>   çağırır (`Staff.withCard`, `internal/domain/tenant/employeecard.go`). Kişinin gün dönümü yazarı **henüz çağırmaz**:
>   `internal/domain/tenant/daycutoff.go:1292` → `SetEmployeeDayCutoff` (`db/queries/employees.sql:1382-1386`); `employees.day_cutoff`
>   M17-05'in korunan listesindedir, bu kart onu işaretli yapar. M17-07'nin `termination_date` yazarı işaretler. Kart, tetikleyiciyi
>   kurmadan önce korunan sütunların bütün yazarlarını yeniden sayar.
> - **Tetikleyici "işaret yok"u asla sistem yazması diye okumaz** (yukarıdaki fail-closed kural): işaretsiz bir yazar reddedilir;
>   meşru sistem yazarı ya `tappa.admin_actor_source`'u kurar (`/v1` koşucusu, migration) ya da adlandırılmış bir istisnadır.
> - **Aktörü `NEW.tenant_id`'ye bağlar**, `00126` gibi (`resolve_admin_owners_by_tenant(NEW.tenant_id)`; yönetici satırı `tenant_id =
>   NEW.tenant_id` ile çözülür). İşaret tenant taşımaz; `Actor.Mark` tenant bağlamını yalnız yazdığı anda sınar ve `db.WithTenantIn`
>   işaretli bir işlemin içinde `app.tenant_id`'yi değiştirebilir — `current_setting('app.tenant_id')`'ye güvenen bir gövde başka
>   işletmenin aktörünü kabul ederdi.
> - **`OLD`/`NEW` `IS DISTINCT FROM` ile karşılaştırılır.** `SetEmployeeEmployment` her kayıtta bütün kart sütunlarını yeniden yazar;
>   `BEFORE UPDATE OF <korunan sütunlar>` yazılan her sütunda koşar, değişmese de. Fonksiyon yalnız gerçekten değişen korunan sütunda
>   reddeder (ya da yazar yalnız değişen sütunları yazar); yoksa yalnız `position_id`'yi düzenleyen bağlı bir yönetici reddedilir.

- **Bağımlılık:** M17-01, M17-03 (kip sütunu), M17-05 (öz-kart alanları ve aktör işareti). #6 ve #7 cevaplandı (2026-12-09);
  kapı yok. M17-50 ile **aynı deploy'da** çıkar (ADR 0037 §10: bağlar varken T148-3 öncesine
  dönmek elle girişi 500'e düşürür).
- **Kırmızı çizgi:** §4.3 (`transactions`, `transaction_reviews`, `punch_claim_decisions` satırları değişmez; yalnız tetikleyiciler),
  §4.5, §4.6, §6 (sıcak tablo)
- **Araç:** agent `tappa-db-migrator` · agent `tappa-security-auditor` · **Mercek: iki**
- **Commit:** `feat(db): link a manager login to their employee row and refuse self-decisions`

**Amaç.** ADR 0037'nin kabul edilmiş ama yazılmamış bağını ve DB engelini, şube yöneticisi doğmadan önce kurmak. Backlog T148'in
T148-1 ve T148-2'si bu karta taşındı.

**Kapsam.** ADR 0037 §4 ve §10'un T148-1 ile T148-2 satırları. Bu kartın bilinçli ekleri (aşağıda **M17 eki**): M17'nin kip
sütununu okuyan iki kemer, holding öz-kayıt reddi (#6) ve holding `flag` reddi (türetme).
- **#6'nın cevabı (kullanıcı kararı 2026-12-09): (a) giremez.** Bağlı **merkez yöneticisi** (`role = 'manager'`) holding eş
  mekânında (`site_tenant_id IS NOT NULL`) kendi manuel kaydını **hiç** yazamaz, `flag` olarak da. Bu kesin bir kuraldır ve iki
  katmanda durur: alan kapısı (M17-50) ve bu kartın manuel tetikleyicisi. Kendi işletmesinde ADR 0037 aynen: öz manuel giriş
  `flag` doğar.
  - **Bağlı sahibi kapsamaz.** Kullanıcının sorusu *"merkez yöneticisi"*ni sordu. Bağlı sahibin kendi eş mekân kaydı ADR 0037
    §4 gereği `ok` doğar ve audit `detail`'i `self_decided: true` taşır; bekleyen satır doğmadığı için sahaya karar sızmaz.
- **Aynı sevk:** bu kartın manuel tetikleyicisi bağlı yöneticinin kendi işletmesindeki öz `ok`'unu reddeder. M17-50'nin `flag`
  yazıcısı olmadan sevk edilirse o öz-kayıt da reddedilir; orada kural `flag`'dir, bu da bir sapma olur. Bu yüzden iki kart tek
  sevktir.
- `employees.admin_user_id uuid NULL`, bileşik FK `(admin_user_id, tenant_id) → admin_users (id, tenant_id)`,
  `ON DELETE RESTRICT`.
  - Sıcak tablo başına ayrı dosya, ifade başına `lock_timeout`.
  - FK `NOT VALID` eklenir, `VALIDATE` ayrı işlemdedir. İndeks `CONCURRENTLY` kurulur (`00070` deseni).
- **Bağ izi:** iki tetikleyici, `AFTER INSERT … WHEN (NEW.admin_user_id IS NOT NULL)` ve
  `AFTER UPDATE OF admin_user_id … WHEN (OLD … IS DISTINCT FROM NEW …)`. `audit_log`'a `actor_id` NULL yazarlar.
- **Karar tetikleyicileri:**
  - `tappa_check_transaction_review` (`00005:324`) ve `tappa_check_punch_claim_decision` (`00068`) bağlı yöneticinin kendi
    kaydına kararını reddeder.
  - `transactions`'a `BEFORE INSERT … WHEN (NEW.channel = 'manual')` eklenir: bağlı yönetici (`role = 'manager'`) kendi
    satırına `ok` yazamaz; kendi satırı `site_tenant_id IS NOT NULL` ise `flag` de yazamaz (#6 → (a)). Bağlı sahip iki durumda
    da geçer (`ok`, `self_decided`).
  - Tap yolu bu tetikleyiciyi çalıştırmaz: `WHEN` tanımdadır, tap INSERT'i fonksiyona girmez.
  - **M17 eki — DB kemeri** (ADR 0037 §4'ün *"alan kapısı ve tetikleyici"* deseni, ADR 0052 Ç2):
    - manuel tetikleyici, yazanın (`entered_by` → `admin_users`) kipi `locations` ise `ok`'u da reddeder: şube yöneticisinin
      satırı yalnız `flag` olabilir;
    - aynı tetikleyici, `site_tenant_id IS NOT NULL AND verdict = 'flag'` olan **her** manuel satırı reddeder: holding'de
      beklemeye gönderme yoktur (*türetme — ADR 0052 Ç2 ve tabandaki açık konu 16 bağı*). Böylece *"bekleyen holding manuel
      satırı doğmaz"* iddiası alan kapısında ve DB'de durur;
    - aynı tetikleyici, yazanın kipi `locations` iken `site_tenant_id IS NOT NULL` olan satırı **`flag` olsa da** reddeder.
      Böylece şube yöneticisinin holding manuel kaydı yasağı iki katmanda durur (`00112:349-355`, `:404-408`);
    - `tappa_check_transaction_review` manuel satırda karar verenden `role = 'owner'` **ya da** `scope_mode = 'all'` ister.
    - Kanal ayrımı ve dört göz M17-50'dedir; aynı tetikleyicinin sonraki tanımı orada yazılır.
  - **M17 eki — öz-kart kemeri:** `employees`'te **iki** tetikleyici ve ödeme dönemi tablosunda bir tetikleyici; korunan
    sütunlar M17-05'in öz-kart sütunlarıdır ve `standard_hours_per_day` (kullanıcı kararı 2026-12-12).
    - Aktörü M17-05'in işlem yerel işaretinden okur. Aktör bağlı yöneticinin kendi satırıysa ve aktör sahip değilse reddeder.
    - Ret koşulları (fail-closed):
      - aktör de işaret de yoksa;
      - ikisi **birlikte** kuruluysa;
      - aktör bu tenant'ta aktif bir yönetici satırına çözülmüyorsa. "Aktif" `status = 'active'`'tir; `tappa_app` olarak koşan
        INVOKER gövde `unlinked_at`'i sorgulayamaz (M17-03'ün ölçümü). Oturumu olan aktörün bağı zaten çözülmemiştir.
    - **Neden iki tetikleyici (ölçüldü):** tek bir `BEFORE INSERT OR UPDATE OF … WHEN (… OLD …)` tanımı hata verir (*"INSERT
      trigger's WHEN condition cannot reference OLD values"*). `WHEN`'de alt sorgu da yasaktır.
      - INSERT tetikleyicisi: `BEFORE INSERT … WHEN (NEW.admin_user_id IS NOT NULL)`.
      - UPDATE tetikleyicisi: `BEFORE UPDATE OF <korunan sütunlar> … WHEN (OLD.admin_user_id IS NOT NULL OR
        NEW.admin_user_id IS NOT NULL)`. Fonksiyon aktörü hem `OLD.admin_user_id`'ye hem `NEW.admin_user_id`'ye karşı sınar.
        Böylece "bağı çöz + korunan alanı düzenle" tek ifadede yapılınca da boşluk kalmaz.
      - Bağsız satırda iki `WHEN` de yanlıştır; seed, sandbox ve işçi INSERT'leri `employees`'te reddedilmez.
    - **Ödeme dönemi tablosunda `admin_user_id` yoktur;** `WHEN` kısayolu orada kurulamaz. Bağı fonksiyon `employees`'ten arar
      ve her yazmada koşar. Bu yüzden orada seed/sandbox muafiyeti tutmaz; fail-closed kural her yazara uygulanır. Yazarlar ve
      işaretleri (M17-05'in redline kuralıyla aynı liste; kart ölçer):
      - panel: aktör (`tappa.admin_actor`);
      - `/v1` koşucusu ve migration'lar: işaret (`tappa.admin_actor_source`);
      - sandbox: `/v1` yazma koşucusunun tek bağlantısında koşar (CLAUDE.md §3, `internal/sandbox`), işareti oradan alır; ayrı
        bir istisnası yoktur;
      - seed (`scripts/seed.sh`, `test/fixtures/seed.sql`): ya seed'lenmiş bir sahibin aktörünü kurar ya da redline kuralında
        adıyla bir istisna olur. Kart birini seçer; seçilmeyen yol yoktur.
    - **Tap yolu ve korunan sütunlar.** Tap yolu `employees`'e yazar: aktivasyon dokunuşu daveti tüketirken `status` ve
      `activated_at`'i yazar (`db/queries/invites.sql:251-253`; kilidi `db/queries/invitequeue.sql:148`). Korunan sütunlara
      dokunmaz, bu yüzden `UPDATE OF <korunan sütunlar>` tetikleyicisi o yolda koşmaz. Kart tap ve aktivasyon yollarının
      `employees` yazmalarını yeniden sayar; korunan bir sütuna yazan çıkarsa kart durur.
    - Bu **attribution değil, kemerdir**: `00097`'nin GUC'u yalnız atıftır (*"attribution, not authentication"*); burada eksik ya
      da çelişkili işaret yazmayı durdurur. Kemer yine bir binary hatasına karşıdır, ele geçirilmiş `tappa_app`'e karşı değil
      (ADR 0037 §5).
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
    reddediliyor; `ok` yalnız sahip ya da `all` kipli yazanda geçiyor;
  - `locations` kipli bir yazanın `site_tenant_id IS NOT NULL` manuel INSERT'i `flag` olsa da reddediliyor;
  - öz-kart kemeri: bağlı yöneticinin kendi korunan alanına INSERT ve UPDATE reddediliyor; "bağı çöz + düzenle" tek ifadede de
    reddediliyor (`OLD` kolu); bağsız satırda işaretsiz `employees` INSERT'i geçiyor; ödeme dönemi tablosunda işaretsiz yazma
    reddediliyor; aktivasyon dokunuşunun `employees` yazması tetikleyiciye girmiyor;
  - **holding öz-kaydı (#6 → (a)):** bağlı bir merkez yöneticinin (`role = 'manager'`, `all` kipli) kendi `site_tenant_id IS
    NOT NULL` manuel INSERT'i `ok` da `flag` de reddediliyor; aynı yöneticinin başkası için eş mekân kaydı `ok` geçiyor; kendi
    işletmesindeki öz kaydı `flag` geçiyor. Mutasyon: tetikleyicinin holding kolunu kaldırmak testi kırmızıya döndürüyor;
  - **olumlu kontrol — bağlı sahip:** bağlı sahibin kendi eş mekân manuel kaydı `ok` doğuyor ve audit `detail`'i
    `self_decided: true` taşıyor (holding öz-kayıt reddi yalnız merkez yönetici içindir);
  - **holding `flag` reddi:** `site_tenant_id IS NOT NULL AND verdict = 'flag'` olan her manuel INSERT, yazan sahip olsa da,
    reddediliyor. Mutasyon: bu kolu kaldırmak testi kırmızıya döndürüyor.

  Her biri için alan kapısı atlanarak (doğrudan ifadeyle) ölçüldü.
- ADR 0037 §10 kabul kriteri **7**'nin adlandırdığı testler (tap motoru, uç durum ve panelin politika motorunu çağırmadığı
  testleri) değişmeden yeşil; tap ve sonuç ekranlarında diff yok.

**D testleri.** —

**Tuzaklar.**
- ADR 0037 §10 bu kartın uygulanmasını ister. Kart ADR 0037'nin kendi kalıbını genişletmez. Ekleri: M17'nin kip kemeri, holding
  öz-kayıt reddi (#6, yalnız merkez yönetici) ve holding `flag` reddi (türetme). Kalıbın genişlemesi M17-50'nindir. Holding'deki öz manuel kaydın reddi #6'nın cevabıdır (kullanıcı kararı 2026-12-09) ve ADR 0037 §9
  soru 2 (a)'nın holding alt kümesinde kullanıcı onaylı, daha sıkı bir sapmadır (ADR 0037 §13).
- `employees` sıcak tablodur ve tap yolu her dokunuşta okur. ALTER'lar `lock_timeout = '1s'` ile başlar. Manuel tetikleyici yalnız
  manuel kanalda, öz-kart tetikleyicileri yalnız bağlı satırda ve korunan sütunlarda koşar.

## M17-50 — Manuel `flag` yazıcıları, kanal ayrımı, dört göz ve talep onayı (ADR 0037 T148-3 + Ç2)

> **Devir notu (2026-12-12, M17-49'dan).** DB kemeri yerinde (00133): manuel tetikleyicinin retleri `CONSTRAINT` adlarıyla
> (`manual_record_writer`, `manual_record_self_site`, `manual_record_branch_site`, `manual_record_site_pending`,
> `manual_record_ok_writer`, `manual_record_self_ok`) ve inceleme tetikleyicisinin manuel kemeri `manual_review_needs_head_office` —
> bugün alanda eşlenmez (500; talep onayının manuel satırındaki ret de); **hata eşleme bu karttadır** ve adla yapılır. Bağlı yöneticinin
> öz-incelemesi `self-review forbidden …`, öz-talep reddi `… the decider is the claimant …` önekini taşır: bugünkü eşleme onları
> `ErrSelfReview` / `ErrSelfDecision`'a düşürür. **Deploy'dan önce kapatılacak üç açık** (M17-49'un devri, ayrıntısı orada):
> (a) canlanan ve yeniden davet edilen yöneticiler `scope_mode = 'locations'` olur (00122; 00072/00077/00085'in `unlinked_at = NULL`
> yolları) — sıradan manuel girişleri `manual_record_ok_writer`'a, talep onayları onayın manuel satırında aynı kola takılır, bugün
> 500; bu kart onları cümleye ya da `flag` yoluna çevirir. (b) Şube yöneticisinin talep **reddi** bugün geçer. (c) Tap kaydının
> incelemesi karar verenin üyeliğini ve durumunu okumaz: bu kartın `CREATE OR REPLACE`'i her inceleme için `a.status = 'active'` + NULL
> rol reddi ekler; `reviewer_id`'ye bileşik anahtar ayrıca düşünülür (backlog).
> **`self_decided: true` damgası DB'de yazılmaz**: sahibin üç yolda kendi kaydının iz satırına bu kart yazar (M17-49'un kabul listesindeki
> holding maddesinin damga yarısı buraya taşındı). Dört göz ve talep onayının sahip/merkez kemeri 00133'ün gövdelerinin üstüne yeni bir
> migration'da `CREATE OR REPLACE` ile yazılır; 00133'ün Down'ı 00005/00068 gövdelerine döner. Manuel satırın `entered_by`'ı her zaman
> aktif bir yönetici satırıdır (tetikleyici aksini reddeder); eş mekânda `flag` manuel satır DB'de doğmaz.

- **Bağımlılık:** M17-03 (matris), M17-49 (aynı deploy)
- **Kırmızı çizgi:** §4.3, §4.5, §4.6 (bekleyen manuel kayıt kaybolmaz, kuyrukta bekler), §5 (*"Manuel kayıt"*)
- **Araç:** yapıcı · agent `tappa-security-auditor` · **Mercek: iki**
- **Commit:** `feat(manual): write a manager's unapproved entry as flagged and split the review queue by channel`

**Amaç.** "Şube ekler, merkez onaylar" kuralını (ADR 0052 Ç2) şube yöneticisi doğmadan önce, veri ve alan katmanında kurmak.

**Kapsam.**
- **Yazıcılar** (T148-3): `InsertManualTransaction` (`db/queries/transactions.sql:488`) ve `InsertManualTransactionAtAnchor`
  (`:639`) `flag` yazabilir hâle gelir. `verdict` kuralı tek bir saf fonksiyondur:
  - **pozitif kural:** `ok` ⇔ hepsi birlikte:
    - `entered_by` aktif (`status = 'active'`; `unlinked_at` okunmaz, R16) bir yönetici satırına çözülür;
    - yazan sahiptir ya da kipi `all`'dır, yani matriste *"manuel punch onayı"* yetkisi vardır;
    - satır bağlı yöneticinin kendi kaydı değildir (eş mekânda öz-kayıt zaten reddedilir, #6 → (a));
    - yazan *"beklemeye gönder"*i seçmemiştir.
  - Bunlardan biri tutmazsa `flag`; `entered_by` çözülmezse ret. DB kemeri M17-49'dadır.
  - Beklemeye gönderme bir parametredir (PAGES §B.14/5'in isteğe bağlı otomatik onayı). Onay yetkisi olan kişi *"Save"* yerine
    *"Save for review"*ı seçebilir; arayüz M17-30'da.
  - Sahibin kendi kaydı `ok` doğar ve audit `detail`'ine `self_decided: true` yazılır (ADR 0037 §4).
- **Holding manuel satırı** (`InsertManualSiteTransaction`, `:609`):
  - **Kesin:** şube yöneticisi (kip `locations`) eş mekânda manuel kayıt yazamaz, alan kapısı reddeder. Sahip ve merkez
    yöneticinin satırı bugünkü gibi `ok` doğar. Bu ADR 0037 ile çelişmez.
  - **Bağlı merkez yöneticinin eş mekândaki kendi kaydı — kullanıcı kararı 2026-12-09 (#6 → (a), ADR 0052 açık konu 16):
    girilemez.** Kaydı sahip ya da başka bir merkez yöneticisi girer. Kural yalnız bağlı **merkez yöneticisi** (`role =
    'manager'`) içindir; bağlı sahibin kendi eş mekân kaydı ADR 0037 §4 gereği `ok` + `self_decided` doğar.
    - Alan kapısı `InsertManualSiteTransaction`'dan önce reddeder: hedef çalışan yazanın bağlı satırıysa açık bir cümle döner,
      kayıt yazılmaz, tek bir ret audit satırı kalır (ADR 0037 §4'ün ret izi). DB kemeri M17-49'un manuel tetikleyicisidir.
    - Gerekçe: bekleyen bir holding manuel satırının kararı `site_punches`'a yansırdı (`00112:404-408`). Bu yolla holding'e
      hiçbir şey sızmaz; `00112`'ye ve ADR 0027'ye dokunulmaz.
    - ADR 0037 §9 soru 2 (a)'nın holding alt kümesinde kullanıcı onaylı, daha sıkı bir sapmadır; ADR 0037'nin §13 notu bunu
      kaydeder. §10'un T148-3 satırı `InsertManualSiteTransaction`'ı bir `flag` yazıcısı sayıyordu; M17'de bu ifade `flag`
      yazmaz.
    - **Holding'de *"beklemeye gönder"* yoktur.** Eş mekân satırı her zaman `ok` doğar (sahip ya da merkez yazar). Bekleyen bir
      holding manuel satırı doğsaydı kararı sahaya yansırdı (*türetme — ADR 0052 Ç2 ve tabandaki açık konu 16 bağı*; kullanıcıya
      ayrıca sorulmadı). DB kemeri M17-49'un manuel tetikleyicisindeki `site_tenant_id IS NOT NULL AND verdict = 'flag'` reddidir.
- **Talep kararı — kullanıcı kararı 2026-12-09 (#7 → (a), ADR 0052 açık konu 17): şube onaylayamaz.**
  - Şube kapsamlı yönetici kendi şubesindeki talebi yalnız **reddeder** (ret kesindir, bugünkü gibi) ya da merkeze **bırakır**.
    Onay eylemi ona çizilmez; POST gelirse alan kapısı açık bir cümleyle reddeder ve hiçbir şey yazılmaz.
  - Onayı yalnız sahip ve merkez (`all`) verir. Onayın yazdığı manuel satır bugünkü gibi `ok` doğar; şube onayından doğan
    `flag` manuel satırı **yoktur**.
  - Çalışanın ekranı değişmez (`internal/domain/claim/open.go:36-41`, `:128-131`; `internal/handler/myhours.go:71-75`). ADR
    0050'ye ve CLAUDE.md §9'a dokunulmaz.
  - **Merkeze bırakmak:** yeni bir veri durumu gerekmiyorsa talep merkezin kuyruğunda bekler; şube yöneticisi bir şey yazmaz.
    Kart, kuyruğun merkezde talebi nasıl gösterdiğini ölçer. Görünür bir *"iletildi"* işareti gerekirse kart onu tasarlar; şema
    değişikliği gerekiyorsa (ör. yeni bir sütun ya da olay satırı) adıyla yazar ve önce sorar.
  - Matris: *"talep onayı"* yalnız sahip ve merkez; *"talep reddi"* kapsamlı. Talep kararının DB kemeri: `tappa_check_punch_claim_decision`
    (`00068`) onay kararında karar verenden `role = 'owner'` ya da `scope_mode = 'all'` ister; ret her kipte geçer.
    - Bu bir **tasarım ekidir** (kullanıcı yalnız *"şube onaylayamaz"* dedi). M17-49'un manuel tetikleyicisiyle örtüşür: talep
      onayının yazdığı manuel satırın `entered_by`'ı karar verendir (`db/migrations/00068_*.sql:224-225`, ADR 0032 §C.4), bu
      yüzden `locations` kipli birinin `ok` onay satırı manuel tetikleyicide de reddedilir.
- **Kanal ayrımı SQL'de:**
  - **Kuyruk.** `ListFlaggedForReview` (`db/queries/reviews.sql:116-135`) bir kanal sınıfı parametresi alır: dokunuş (`nfc`, `qr`,
    `qr_live`), manuel ya da ikisi. Handler sınıfı matristen verir. Kapsam süzgeci M17-04'te eklenir.
  - **Sayaç.** `CountPendingFlagged` (`:55`) aynı sınıfı alır.
  - **Karar ifadesi.** `InsertTransactionReview` (`:195-201`) manuel satırda yalnız çağıranın manuel karar yetkisi varken eşleşir.
    Yetki matristen gelen bir parametredir; yoksa sıfır satır döner ve açık bir ret gösterilir.
  - **Dört göz (kemer).** `tappa_check_transaction_review` manuel satırda `NEW.reviewer_id IS DISTINCT FROM t.entered_by` ister.
    İkisi de `admin_users` kimliği olduğu için aynı uzaydadır. Böylece yazdığı satıra sonradan merkez yetkisi alan biri de karar
    veremez.
    - **Tek, dar istisna — kullanıcı kararı 2026-12-09 (ADR 0052 Ç2).** Karar veren kendi yazdığı satıra **yalnız** şu iki koşul
      birlikte tutunca karar verebilir:
      1. karar veren `role = 'owner'`dır;
      2. karar anında **başka uygun onaylayıcı yoktur**. Uygun onaylayıcı, karar verenden (yazandan) başka bir kişidir ve iki
         türü vardır: `resolve_admin_owners_by_tenant(@tenant_id)` kümesindeki bir sahip (oturum alabilen sahip, 00081) ya
         da `role = 'manager' AND status = 'active' AND scope_mode = 'all'` olan bir yönetici satırı.

      Başka uygun onaylayıcı varsa dört göz aynen geçerlidir; sahip de kendi yazdığına karar veremez. Kullanıcıya sorulan
      durum budur: kişi yöneticiyken kayıt girdi, sonra işletmenin tek onaylayıcısı kaldı.
    - **İki katman.** Alan kapısı uygun onaylayıcı kümesini okur ve kararı reddeder ya da geçirir. DB kemeri de aynı koşulu sınar:
      `tappa_check_transaction_review` (`SECURITY INVOKER`, `tappa_app` olarak koşar) kümeyi `tappa_app`'in okuyabildiği
      sütunlardan (`role`, `status`, `scope_mode`) ve `resolve_admin_owners_by_tenant`'tan kurar. `unlinked_at` okunmaz
      (ADR 0031 R16; M17-03'ün ölçümü: INVOKER gövde onu sorgulayamaz). Küme sahiplerin kilidinden sonra okunur (M17-03'ün
      sırası). Kart eşzamanlı bir `all` yükseltmesi ya da ikinci sahip yarışını ölçer.
    - **Adlandırılmış bedel:** `tappa_app` `unlinked_at`'i okuyamadığı için bağı reddedilmiş bir `all` yönetici satırı uygun
      onaylayıcı sayılır ve istisnayı kapatır. Çare: sahip o satırı devre dışı bırakır; istisna açılır. Sahipler
      çözümleyiciden okunduğu için bağı reddedilmiş bir sahip sayılmaz.

      > **Kart düzeltmesi (2026-12-13, M17-50 uygulaması sırasında).** Uygun onaylayıcı kümesindeki `all` kipli yönetici,
      > **kaydın kişisine bağlı** yönetici olamaz: `employees.admin_user_id` o yöneticiyi gösteriyorsa ADR 0037 §4'ün öz-karar
      > kuralı (00133'ün bağ maddesi) onu o kayda karar vermekten zaten men eder, yani o kayıt için onaylayıcı değildir; onu
      > sayan küme istisnayı, kimsenin karar veremediği bir kayıtta kapatırdı. İki katmanda da süzgeç aynıdır:
      > `NOT EXISTS (SELECT 1 FROM employees e WHERE e.id = <kaydın employee_id'si> AND e.tenant_id = NEW.tenant_id AND
      > e.admin_user_id = m.id)` (00134'te `m.id IS DISTINCT FROM v_link` — bağ, kişi `FOR SHARE` tutularak aynı ifadede okunur;
      > alanda `ListOtherActiveManagers`'ın `employee_id` parametresi). **Kaydın kişisine bağlı sahip kümede kalır:** sahip kendi
      > kaydına `self_decided` damgasıyla karar verebilir (ADR 0037 §4'ün sahip varsayılanı), yani o kayıt için gerçek bir
      > onaylayıcıdır; onu düşürmek, kayda karar verebilecek ikinci bir kişi varken yazanın kendi kaydına karar vermesine izin
      > verir — dört gözü daraltır. Ölçüm: `internal/db/foureyes_test.go` `TestFourEyes00134_TheOwnersNarrowException` (iki yeni
      > alt vaka) ve mutasyon seti; `internal/domain/review/review_db_test.go`
      > `TestReviewDB_TheRecordsOwnPersonsLoginIsNoOtherApprover`. Kaynak: güvenlik merceğinin R6 notu, orkestratör kararı.
    - Audit `detail`'ine **ayrı bir damga** düşer: `self_reviewed_own_entry: true`. ADR 0037'nin *"kendi kaydına karar"*
      damgası `self_decided`'dır ve iki olgu ayrı damgalanır.
    - Gerekçe: yasak, tek onaylayıcının yazdığı satırı sonsuza dek kararsız bırakırdı. Başka onaylayıcı varken bu gerekçe yoktur.
    - M17-49'un kemeri (karar veren `owner` ya da `all`) bu tetikleyicide birlikte durur.
- **Hata eşleme** (ADR 0037 §10 T148-3): tetikleyicinin yeni mesajları 500 değil, ayrı cümlelerle eşlenir. Atıflar
  `internal/domain/manual/manual.go`, `internal/domain/claim/decide.go`, `internal/handler/review.go`, `claimqueue.go`; yapıcı
  satırları yeniden okur.
- **CLAUDE.md §5 *"Manuel kayıt"* bu kartta değişir.** Değişecek içerik:
  - onay yetkisi olmayanın satırı ya da beklemeye gönderilen satır `flag` doğar;
  - bağlı yöneticinin kendi elle girişi `flag` doğar (ADR 0037);
  - manuel `flag`'e onu yazan karar veremez; başka uygun onaylayıcı yokken yalnız sahip `self_reviewed_own_entry` damgasıyla
    verebilir;
  - şube yöneticisi holding manuel kaydı yazmaz; bağlı merkez yöneticisi eş mekânda kendi kaydını giremez (#6 → (a), kullanıcı kararı
    2026-12-09).
  - **Önerilen cümle** (kullanıcıya sorulur): *"Bir yöneticinin elle girdiği kayıt, onay yetkisi yoksa ya da incelemeye
    gönderilmişse `flag` doğar ve başka bir yetkilinin kuyruğuna düşer; panel hesabı kendi çalışan satırına bağlı yöneticinin
    kendi elle girişi de `flag` doğar (ADR 0037). Manuel `flag`'e onu yazan karar veremez; kayda karar verebilecek başka
    bir sahip ya da merkez yönetici yoksa sahip `self_reviewed_own_entry` damgasıyla verebilir. Şube yöneticisi eş mekânda manuel kayıt yazmaz; bağlı merkez yöneticisi eş mekânda kendi kaydını giremez."*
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
- **Talep (#7 → (a)):** kapsamlı yöneticinin talep onayı alan kapısında ve `tappa_check_punch_claim_decision`'da reddediliyor,
  hiçbir şey yazılmıyor; reddi geçiyor ve kesin; sahip ve merkezin onayı `ok` manuel satır yazıyor. Çalışanın uygulama ve
  tarayıcı metinlerinde diff yok. Her biri için olumlu kontrol var.
- **Holding (#6 → (a)):**
  - şube yöneticisinin eş mekân manuel kaydı reddediliyor;
  - bağlı merkez yöneticinin kendi eş mekân kaydı alan kapısında ve tetikleyicide reddediliyor (`ok` da `flag` de); kayıt yazılmıyor,
    tek ret audit satırı kalıyor; başkası için girdiği eş mekân kaydı `ok` geçiyor;
  - **olumlu kontrol:** bağlı sahibin kendi eş mekân kaydı `ok` doğuyor, audit `detail`'i `self_decided: true`;
  - eş mekânda *"beklemeye gönder"* çizilmiyor ve parametre reddediliyor;
  - `site_punches`'a bekleyen bir manuel satırın kararı hiç düşmüyor (ölçüldü).
- **Dört gözün dar sahip istisnası** (#24) alan katmanında ve alan kapısı atlanarak doğrudan ifadeyle (tetikleyici) ölçüldü:
  - **olumlu:** yöneticiyken manuel `flag` yazmış ve şimdi işletmenin tek onaylayıcısı olan sahip (başka sahip yok, aktif `all`
    yönetici yok) kendi kaydına karar veriyor; audit `detail`'i `self_reviewed_own_entry: true` taşıyor;
  - **olumsuz:** aynı kayıtta ikinci bir oturum alabilen sahip **ya da** aktif `all` kipli bir yönetici varken sahibin kendi
    kaydına kararı iki katmanda da reddediliyor; diğer onaylayıcının kararı geçiyor;
  - bağı reddedilmiş (oturum alamayan) ikinci bir sahip istisnayı kapatmıyor; bağı reddedilmiş bir `all` yönetici kapatıyor ve
    sahip onu devre dışı bırakınca istisna açılıyor (adlandırılmış bedel);
  - merkez yönetici kendi yazdığına hiçbir durumda karar veremiyor.
  - Mutasyon: "başka uygun onaylayıcı yok" koşulunu tetikleyiciden kaldırmak olumsuz vakayı kırmızıya döndürüyor.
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
- Talep onayının yeniden doğrulaması (ADR 0032 §C.3 — yeni çift gerçekten kapatır mı) değişmez. Talep onayının verdict'i de
  değişmez (`ok`); değişen yalnız onayı kimin verebildiğidir (#7 → (a)).
- Akış: manuel satırlar `punch_events`'e girmez (K-6). Bu kart onu değiştirmez.

## M17-51 — Bağ ekranı ve ADR 0037'nin kapanışı (T148-4/6)

> **Devir notu (2026-12-12, M17-49'dan).** `employees.admin_user_id` `tappa_app`'ın tablo düzeyi yetkisiyle yazılır (sütun listesi yok —
> ADR 0037 §4); bugün hiçbir ürün ifadesi yazmaz, **iki pinli yazar ve tarama testi bu karttadır**. Her değişim DB'de bir `audit_log` satırı
> bırakır (`employee.manager_link_changed`, `detail = {"from","to"}`, `actor_id` NULL); aktörlü satırı uygulama ayrıca yazar. Eklemede
> taşıma (yeni satır bağlı doğar, korunan alan yazılmaz) öz-kart kemerinden geçer (ölçüldü: `TestOwnCardBelt00132_ALinkedManagerCannotChangeTheirOwnFields`'in
> son kontrolü). Bağlı yöneticinin "bağı çöz + korunan alanı düzenle"si tek ifadede reddedilir; yalnız bağı çözmek korunan yazma değildir —
> bağ ekranının sahip kapısı bu karttadır. Kısmi indeks `employees_tenant_admin_user_idx (tenant_id, admin_user_id) WHERE admin_user_id IS
> NOT NULL` "bu girişe bağlı satır" okumalarına hizmet eder. **Kabul edilmiş bedel (ADR 0037 §5):** ayrı ifadelerle "bağı çöz →
> düzenle/karar ver → yeniden bağla" kemerden ve bütün denetimlerden geçer. **Tarama testi ilk bağ yazarıyla birlikte ya da ondan önce**
> gelir. **Öneri (karar bu kartın):** 00126 biçiminde DB kemeri — `BEFORE UPDATE OF admin_user_id`, aktör `NEW.tenant_id`'nin aktif bir
> sahibine (`resolve_admin_owners_by_tenant`) çözülmüyorsa ret; eklemede taşıma serbest.

> **Devir notu (2026-12-13, M17-50'den).** Bağ, dört gözün dar sahip istisnasının da kaldıracıdır: kaydın kişisine bağlı `all`
> yönetici onaylayıcı sayılmaz (M17-50'nin 2026-12-13 kart düzeltmesi), yani `employees.admin_user_id`'yi ona yazmak sahibin kendi
> manuel `flag`'ine kararını açar (güvenlik merceği ölçtü; ADR 0052 M17-50 notu (g)). Bu yüzden bu kartın bağ yazarı: (1) işlemin **ilk
> ifadesi** olarak `Actor.Mark`'ı çağırır, böylece 00132'nin `employee.manager_link_changed` satırı ve aktörlü satır yazarı adlandırır
> (ham yazmada `actor_id` NULL'dur); (2) ADR 0052 M17-50 notu (c)'deki kilit sırasına uyar — inceleme tetikleyicisi önce kaydın kişisini
> (`employees FOR SHARE`), sonra sahip satırlarını (`FOR SHARE`) kilitler; sahip kilidini alıp sonra `employees.admin_user_id` yazan bir
> yazar bu sırayı ters kurarsa bir karar ile bağ yazması arasında 40P01 doğar.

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
  2. kanal ayrımı ve dört göz, sahibin `self_reviewed_own_entry` istisnası yalnız başka uygun onaylayıcı yokken (kullanıcı
     kararı 2026-12-09, #24;
     M17-49, M17-50);
  3. talep kararı: şube kapsamlı yönetici talebi onaylamaz, yalnız reddeder ya da merkeze bırakır (M17-50; #7 → (a), kullanıcı
     kararı 2026-12-09);
  4. iptal (M17-29);
  5. kişi düzeyinde iş günü yazması (M17-28);
  6. izin kararı (M17-22);
  7. bağlı yöneticinin kendi kart alanlarını yazamaması: `fixed_hours`, `standard_hours_per_day` (kullanıcı kararı 2026-12-12),
     ödeme tipi dönemleri, istihdam tipi, kayıt durumu, `hire_date`, `termination_date` ve kendi `employees.day_cutoff`'u (M17-05,
     M17-06, M17-28; kemer M17-49). Gerekçe: bunlar fazla mesaiyi, uygunluğu, izin gününün değerini ya da geçmişin yeniden
     kovalanmasını değiştirir.

  Holding öz-kaydı sapması (#6 → (a)) ADR 0037'nin §13 notunda zaten yazılı (M17-01, 2026-12-09); bu kartın notu ona atıf
  yapar, tekrar etmez.

**Kabul kriterleri.** ADR 0037 §10'un T148-4 ve T148-6 test sütunları. ADR 0037 §10'un kabul kriterlerinden bu kart **4**'ün
ifade yarısını (iki pinli yazıcı) ve **6**'yı karşılar. Kriter 6: Rules cümlesi davranışla aynıdır; `Match`'i bağlı yönetici,
bağlı sahip ve bağsız hesapla koşan pin testi.
- Gerçek HTTP: sahip kapısı, 403 + iz, üç POST'un bağlı yöneticide kapanması, askıda bağ kurma.
- Taşıma ve seçim kuralı (`deactivated_at` `NULLS LAST`); API'nin bağı taşımaması.
- İki yazıcı tarama testi.
- `TestEveryNamedTestExists` yeşil.

**D testleri.** —

> **Kart düzeltmesi (2026-12-14, yapıcı; kartın ve ADR 0037'nin önerisinden dört dar sapma).**
> 1. **Bağı çözmek askıda kapalıdır.** Kart yalnız askıda bağ kurmayı ister. Çözmek kararı genişletir, bu yüzden istisna
>    listesine girmez (ADR 0025'in M17-51 notu).
> 2. **Pasif bir satıra bağ kurulmaz** (`ErrAlreadyDeactivated`). *"Bağlı değil"* aktif satır üzerinden hesaplandığı için pasif
>    satıra bağ bir şey korumaz. Taşıma zaten en yeni pasif satırın bağını alır. Pasif satırın bağını çözmek açıktır.
> 3. **"Invite as manager" matrisin `manager.link` hücresinden de geçer** (`mayInvite` ∧ `mayLink`). ADR 0037 §10 yalnız
>    `mayInvite`'i adlandırır. Davet edenin bağ kuramayacağı bir bağın davetini çizmemek daraltmadır.
> 4. **Band The Pass'te çizilir**, karar yetkisi olan okuyucuya (`mayDecideManual`). Kart yeri adlandırmıyordu.
>
> **Kart düzeltmesi (2026-12-14, denetimin 1. turu; orkestratör kararı).**
> 5. **Bağ basışı bağ taşımaz.** Askıda açık rota (madde 1) başka girişe bağlı bir satırı yeniden bağlarken eski bağı
>    çözüyordu — askının durdurduğu genişleme. Artık yalnız bağsız satır bağlanır; bağlı satır `ErrRowAlreadyLinked`
>    (`problem=link-linked`, *"Unlink them first"*) alır ve onay ekranı bağ düğmesi yerine eski girişin çözme düğmesini çizer.
>    Değiştirmek = çöz (askıda kapalı) + bağla. Kartın *"onay ekranı satırın başka girişe bağlıysa onu gösterir"* cümlesi bu
>    uyarıya dönüştü. **2. tur:** bağ basışı hiç çözmez — domain'de `Link` ve `Unlink` ayrı yöntemlerdir, `Link` sıfır uuid'i
>    `ErrUnknownMember` sayar ve NULL yazamaz; handler sıfır uuid'i `problem=unreadable` ile geri çevirir (askıda açık rotadan
>    `member_id=00000000-…` ile çözme ölçülmüştü).
> 6. **Hedef aktif üyeliktir.** Devre dışı giriş seçim, onay ve basışta `ErrUnknownMember` alır (devre dışı "tuzak" girişe
>    bağlamak madde 5'in ikinci yoluydu).
> 7. **00135'in INSERT kolu.** İlk sürümde INSERT serbestti (taşıma orada olduğu için). Artık
>    `employees_the_born_link_needs_an_owner_or_the_carry` (`BEFORE INSERT`, `WHEN NEW.admin_user_id IS NOT NULL`) bağlı doğan
>    satırı yalnız DB'nin kendisinin hesapladığı taşımaya eşitse ya da aktör oturum alabilen bir sahipse kabul eder. Test
>    fikstürlerinin bağlı doğan satırları sahibi aktör olarak işaretler.
> 8. **Tarama bir sözcük ağıdır.** İlk tarama yapısaldı (`SET admin_user_id`, INSERT sütun listesi) ve rakamlı takma adı, SET'teki
>    alt sorguyu, `ON CONFLICT`'i, MERGE'ü, tırnaklı tabloyu kaçırıyordu. Artık `employees`'e yazan ve `admin_user_id`'yi anan her
>    ifade iki yazardan biri ya da dosyalanmış bir okuyucu olmalıdır; sütun listesiz `INSERT INTO employees` reddedilir. Her biçim
>    testte bir CONTROL vakasıdır.
>
> **Kart düzeltmesi (2026-12-14, denetimin 2. turu; orkestratör kararı).**
> 9. **00135'in adres karşılaştırması citext'tir** (`OPERATOR(public.=)`). Çıplak `=` fonksiyonun `search_path`'inde
>    büyük/küçük harfe duyarlıydı; yöneticinin eklemesi yalnız harfleri farklı adreste reddediliyordu. Taşıma testleri artık
>    yönetici aktörüyle de koşar; uyuşmazlık panelde cümledir (`ErrBornLinkRefused`).
> 10. **Tarama yorumları ayıklar**, boşluksuz tırnaklı tabloyu ve `U&"`'yu yakalar; üretim Go'sunda `employees`'e yazan her
>     dizgi dosyalanmalıdır (bugün sıfır).
> 11. **Kilit sırası davranışla sabittir (bir yarısı):** `Staff.afterLinkMarked` test penceresi gerçek `Link`'i aktör
>     işaretinden sonra, hiçbir kilitten önce durdurur; sahibin oturumu kişiyi tutar, bağ onun arkasında bekler ve sahibin
>     kendi kararı sahip satırlarını ister. Bağ çalışan satırından önce bir sahip satırı kilitlerse 40P01 — test bunu
>     kanıtlar (3. tur). Çalışan satırından sonraki kilitler ölçülmez; bugün orada, yazmanın FK denetiminin hedef `admin_users` satırına aldığı `FOR KEY SHARE` dışında kilit yoktur.

**Tuzaklar.**
- Bağ sahibin kararıdır, otomatik bağ yoktur (ADR 0037 §9 soru 3). Kapsamlı yönetici bağ kuramaz (matris).
- Rules ekranının guardrail sayısı ve *"cannot be switched off"* cümleleri ADR 0037 §10 T148-6'nın listesiyle doğrulanır.

## M17-04 — Kapsamın panelin her yüzeyine uygulanması

> **Devir notu (2026-12-14, M17-51'den).**
> - **`permission.ActManagerLink`** (`manager.link`) vardır ve yalnız sahibe açıktır. Handler kapısı `mayLink`'tir
>   (`internal/handler/managerlink.go`: `mayInvite` ∧ matris). Bağ ekranı ve iki basış zaten sahip-yalnızdır, kapsamın onlara
>   ekleyeceği bir süzgeç yok.
> - **Band kapsamı okumaz.** `CountAwaitingAnotherDecider` (`db/queries/managerlinks.sql`) işletmenin bütün kişilerini sayar.
>   Bugün okuyucusu yalnız `mayDecideManual`'dır (sahip ya da `all` yönetici). Kapsamlı bir okuyucuya açılırsa sayım kapsamla
>   süzülür.
> - **Seçim listesi** (`ListLinkCandidates`) ve **Managers'ın bağ satırları** (`ListLinkedEmployees`) da kapsamsızdır. İkisinin
>   tek okuyucusu sahiptir.

> **Devir notu (2026-12-10, M17-03 denetiminden).**
> - **Kapsam güvenlik sınırı olmadan önce DB düzeyinde sahip kontrolü:** M17-03'ün "Seçenek" olarak bıraktığı INVOKER
>   tetikleyicisi bu karttan önce (M17-05'in aktör işaretiyle) eklenir. **Sahibi M17-05'tir** (orkestratör kararı 2026-12-10);
>   biçimi ve testleri M17-05'in kabul kriterindedir, burada yalnız ne kapsadığı: iki **genişletme** yolu — satırın son hâlinde
>   `locations` → `all` (kip yazmasıyla da rol yükseltmesiyle de) ve kapsam satırı INSERT'i — aktör işareti
>   `resolve_admin_owners_by_tenant` kümesinde değilse (ve `admin_users` kolunda aktör hedefin kendisiyse) reddedilir. Daraltan
>   yollar (kapsam satırı DELETE'i, `all` → `locations`) kapsamı dışındadır; onları yalnız yazmanın kendi yüklemi ve kapalı liste
>   taraması bağlar. İşaret bir atıftır, kimlik doğrulama değil. **Bugün** (M17-03 dördüncü denetim turunda düzeltildi):
>   - kip yazması (`SetAdminScopeMode`) ve kapsam satırı INSERT'i (`InsertAdminScopeRow`) kendi sahip yüklemleri ve kapalı liste
>     taramasıyla korunur;
>   - **rol yolu bunların hiçbiriyle korunmaz:** `SetAdminMemberRole` (`db/queries/adminmembers.sql:51-60`) sahip yüklemi taşımaz
>     ve tarama onu görmez (ne kapsam tablosunu ne `scope_mode`'u anar). Rol yükseltmesini yalnız `Memberships.Change`'in Go'daki
>     sahip kontrolü (`internal/adminauth/membership.go:225-229`) korur; o yolda yönetici hedef için ayrıca rol yazmasından önce
>     koşan `DeleteAdminScopeRows`'un yüklemi (`membership.go:306`). `tappa_app` `UPDATE (role)` tutar; **rol yazan yeni bir
>     ifade taramadan kaçar.**
>
>   Sonuç değişmez: tetikleyici bu karttan önce gelir. Aşağıdaki *Bağımlılık*'ta açık ön koşul.
> - **Karar bu karta (M17-03 üçüncü denetim turu; karar verilmedi):** sahibin bir sahibi yöneticiye indirmesi (*"Make manager"*)
>   bugün kipi değiştirmez (`all` kalır). Bu kartın varsayılan değişikliğiyle birlikte (ADR 0052 Ç1: *"göçten sonra yeni yönetici
>   `locations` doğar"*) indirmenin `locations` ve yeni bir nesil yazıp yazmayacağı burada sorulur ve kararlaştırılır.
> - **Kapalı liste taraması `web/` ve `docs/`'u da yürür** (M17-03 ikinci denetim turu): bir templ form alanı adında, bir struct ya
>   da JSON etiketinde ya da üretilmiş templ Go'sunda geçen çıplak `scope_mode` sözcüğü `TestAdminScope_EveryStatementNamingTheScopeIsListed`'i
>   kırmızıya döndürür. Bu kartın yapıcısı meşru kullanımları taramanın listesine bilinçli ekler ya da başka adlar seçer.
> - **Ops yetkisi — Q84 (cevaplandı (a), kullanıcı kararı 2026-12-14: betik bu yazma yetkilerini — ve aynı sınıftan `employees (admin_user_id)` UPDATE'ini — kopyalamaz; betiğin değişikliği `ops/tappa-scoped-access` dalında ve üretimdeki ölçüm kullanıcıdadır; bu kart onu bekleyen ops adımı olarak `deploy/README.md`'ye yazar):** _Önceki metin:_ ADR 0048'in `scoped-access.sql`'i yeniden koşulunca
>   `tappa_app`'in yazma yetkilerini `tappa_readwrite`'a kopyalıyorsa bu BYPASSRLS insan rolü kapsam satırı ekleyip silebilir ve
>   `scope_mode` yazabilir — sahip yüklemi ve iz olmadan. Kapsam güvenlik sınırı olmadan önce Q84 cevaplanır.
> - **Aktör tek anlık görüntüden:** `Verify` rolü (`TouchAdminSession`) ve kapsamı (`ReadAdminScope`) READ COMMITTED altında iki
>   ifadeyle okur. Bugün güvenlidir — (sahip, `locations`) matriste `kindNone`'dır, (yönetici, `all`) sahipten dardır — ama
>   matris uygulanınca `ReadAdminScope` `u.role`'ü de döndürsün ki aktör tek ifadeden gelsin.
> - **Yalnız eski nesil satırı kalan şube** silinirken de *"A manager's location scope still names this venue"* görünür; bu
>   kartın arayüzü onu eyleme dönüştürmeli (yöneticiyi adlandırmak ya da `Scopes.Set` ile eski satırları temizletmek).
> - **Ops:** dağıtımdan sonra denenen bir Down, yalnız reddedilmiş bir yönetici canlandı diye (tetikleyici `locations` yazar)
>   reddedebilir; elle çıkış yolu o satırları `all` yapmaktır — M17-03 öncesi davranış. M17-05'in kolu yerine oturduktan sonra bu
>   işaretsiz yazma reddedilir; yol M17-05'in kabul kriterindeki *"Bakım yolu"*dur (`tappa_owner` aynı işlemde kolu
>   `DISABLE TRIGGER` / `ENABLE TRIGGER` ile kapatıp açar).
>
> **Devir notu (2026-12-10, M17-05 denetim turu 1) — `00126`'nın kapsamı dışında kalan iki işaretsiz `tappa_app` yazması.** Kollar
> yalnız iki genişletme yolunu bağlar (`locations` → `all` ya da rol yükseltmesi olan `UPDATE`, ve kapsam satırı `INSERT`'i). Şu iki
> yazma `tappa_app`'in yetkisiyle mümkündür, işaret istemez ve hiçbir tetikleyici onları sahibe bağlamaz; bu kart kapsamı güvenlik sınırı
> yapmadan önce onları adıyla değerlendirir (yetkiler M17-05'te değişmedi):
> - **`INSERT admin_users … role = 'owner'`:** `tappa_app` `INSERT (id, tenant_id, full_name, email, password_hash, role, status)` tutar
>   (`privCatalogAllowed`); `admin_users_scope_mode_follows_role` (`00122`) yeni sahip satırına `'all'` yazar. Bugün bu ifadeyi taşıyan
>   tek sorgu `CreateAdminUser`'dır (`db/queries/admins.sql:344`) ve üründe çağıranı yoktur; satır `INSERT`'tir, kollar `UPDATE`'tir.
> - **`UPDATE status` devre dışı → aktif, bir sahip ya da `all` kipli yönetici satırında:** `Memberships.Change`'in `MemberEnable` kolu
>   (`internal/adminauth/membership.go`, `SetAdminMemberStatus`). Sahip kontrolü yalnız Go'dadır (`LockActiveAdminOwners`); ifadenin
>   kendi sahip yüklemi yoktur ve kolun `WHEN`'i `status`'u okumaz. Yol işareti yine kurar (`Change` her eylemde işaretler), ama bir
>   tetikleyici onu okumaz.

> **Devir notu (2026-12-12, M17-10'dan).**
> - **Seçim yoksa boş liste, testli.** `adminauth.Preferences.Unit` `Selected == false` döndürdüğünde (çok lokasyonlu şube
>   yöneticisi, kapsamı boş yönetici) şube seçicisine bağlı her kapsamlı liste boştur; bu kart bunu bir testle gösterir (M17-10'un
>   3. kabul kriterinin *"boş okuma"* yarısı tüketicinindir). Sıfır `Unit` `uuid.Nil` taşır ve kapalı başarısız olur; bir sayfa onu
>   asla "süzgeç yok" diye okumaz.
> - **Rol ve kapsamın kaynağı (M17-10 güvenlik merceği, N1).** `memberOf` matris aktörünü dışa açık `Resolved.Role` ve
>   `Resolved.Scope`'tan kurar; üyelik ise mühürlü `Actor`'dan gelir. Sayfanın kapsam süzgecini bağlayan bu kart, rol ve kapsamın
>   `Actor`'ın yanında mühürlenip mühürlenmeyeceğine karar verir — sayfa süzgeci ve tercihler tek kaynaktan okusun. Bugün hiçbir
>   ürün kodu bu iki alanı atamaz.

> **Kart düzeltmesi (2026-12-14, yapıcı).** Karttan sapan ya da kartın açık bıraktığı yerler; kararlar ve ölçümler. Ayrıntı:
> ADR 0052 *"M17-04 uygulama notu"*.
> - **Okumaların punch kuralı (R1) yazmalarınkinden basit.** Okuma, punch'ın lokasyonu **ve** kişinin **bugünkü** profil şubesi
>   kapsamdaysa görünür (sorgu içinde `EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id …)`). M17-08'in o
>   haftaki birimini sorgu içinde çözmek her okuyucuya `workweek.Resolve`'un SQL ikizini koyardı (ikinci temsil — kartın *Tuzaklar*'ı).
>   Yazmalar birimi okur (`tenant.PunchTargetAt`); birim satırı yoksa profil şubesine düşer (M17-08 öncesi kişi). `public.` öneki
>   testlerin TEMP gölge tablosuna (`rollhomes_db_test`) karşı, `@tenant_id` §4.5'in alt sorguyu da okuyan kemer taramasına karşı.
> - **Golden'lar (denetim turu 1'den sonra).** Yeni golden'lar kartın dediği gibi **değişiklik öncesi ağaçtan** üretildi (HEAD'in ayrı
>   bir worktree'si; çalışma ağacına dokunulmadı): sahip ve merkezin kişi listesi, onay ve talep kuyruğu, manuel kayıt formu ve
>   lokasyonlar sayfası bayt bayt eskisidir (`TestScopeGolden_OwnerAndHeadOfficeAnswerAsBeforeTheCard`); şube yöneticisinin kabuğu
>   (seçici dahil) kendi golden'ıdır (`TestScopeChrome_TheBranchManagersChromeIsTheGolden`). Şube görünümünün handler → okuyucu
>   bağı gerçek router üstünde, görünümü kaydeden sahtelerle ölçülür (`TestBranchView_EverySectionReadsTheSelectedBranch`,
>   `TestBranchView_AnotherBranchsThingsAreAnsweredAsAbsent`, `TestBranchView_TheHeadOfficeTabsAreHeadOffices`); merkez kontrolleri şube
>   yöneticisine çizilmez (`TestBranchControls_ABranchManagerIsDrawnNoHeadOfficeControl`). Davranış testleri
>   (`TestScopeFilterDB_EveryReadOfTheViewIsFilteredBeforeItsLimit`, `TestScopeFilterDB_EveryCounterFollowsThePunchRule`,
>   `TestVenuesAndPlaquesDB_TheScreensFollowTheView`) golden'ların **yanında** durur, yerinde değil.
> - **Kapsam okuması düşerse yazma 503'tür** (`adminauth.ScopeUnavailable`; `TestWriteFailed_AScopeReadOutageIsA503`,
>   `TestStaffDB_AScopeThatCannotBeReadIsUnavailable`): kesinti kullanıcının hatası değildir, *"nothing was written"* cümlesi aynıdır.
> - **Başka şubenin kararlı kaydı da yoktur.** Talep kararında kapsam *"zaten karar verilmiş"*ten **önce** bakılır, inceleme ve talep
>   bandı kaydı görünümden okur (`GetTransactionReviewInView`, `InspectIn`): bir şube yöneticisi başka şubenin talep ya da kayıt
>   kimliğinden onun var olduğunu, karar verildiğini ya da sonucunu öğrenemez (`TestDecideDB_AnotherBranchsClaimIsUnknown`,
>   `TestClaimQueue_AnotherBranchsClaimIsReadNowhere`). Uyarı satırının plaket sayısı şube görünümünde okunmaz; son dokunuş şeridi
>   (`ListLastTapsForEmployees`) punch kuralını taşır.
> - **Çakışma bütçesi yalnız şube yöneticisinde.** Tek tip cümle herkesin; değersiz audit satırı ve aktör başına bütçe (saatte 20,
>   `collisionLimit`) yalnız şube yöneticisinin — merkez her kişiyi zaten görür (`TestCollision_OneAnswerAValuelessRowAndABudget`).
> - **Telefon onayının eylemi** matriste ayrı bir eylem değildir: kişi okuması (`ActEmployeeRead`, kişinin profil şubesi), işlem içinde.
> - **Kayıtta olmayan satırın yolu şube yöneticisine kapalı.** Lokasyon, departman ve plaketin by-id geri dönüş okuması (`venueByID`,
>   `departmentByID`, `plaqueByUID`) şube yöneticisi için hiç koşmaz: listede olmayan satır *"yok"*tur, süzgeç by-id yoldan delinmez.
> - **Kararlar (brief'teki öneriyle):** departmanlar şubenin altındakiler (`ListPanelDepartments` `d.location_id`); şube yöneticisi
>   yönetici davet etmez ve kimseyi sahip yapamaz (Managers'ın bütün yazmaları sınıf 1); *"Make manager"* `all` bırakır
>   (`TestMemberships_MakeManagerKeepsAll`); migration 00136.
> - **Devir kararları.** M17-03 denetimi: aktör tek anlık görüntüden (`Verify` rolü `ReadActor`'dan alır); kapalı liste taramasına
>   yeni sözcük eklenmedi — form alanı `mode`'dur. M17-10 N1: rol ve kapsam `Actor`'a mühürlenmedi (`Resolved`'u ürün kodunda yalnız
>   `Verify` üretir; sayfa ve yazma aynı satırı okur). M17-05'in iki işaretsiz yazması (sahip `INSERT`'i, `MemberEnable`)
>   değerlendirildi, olduğu gibi kaldı — ikisi de bir yöneticinin kapsamını genişletmez (ADR notu, kalıntı (d)). Seçim yoksa boş liste
>   testlidir (`TestViewOf_TheSelectedBranchInsideTheScopeOrNothing`). **M17-51'in devri:** band (`CountAwaitingAnotherDecider`),
>   aday listesi (`ListLinkCandidates`) ve bağ satırları (`ListLinkedEmployees`) **kapsamsız kalır**; okuyucuları sahip ya da `all`
>   yöneticidir (sınıf 1 rotalar ve `mayDecideManual`).
> - **Eski nesil kapsam satırı şubenin silinmesini artık durdurmaz (M17-03 devri, denetim turu 1).** Sahibin şube silmesi, önce o
>   şubeyi adlandıran **eski nesil** satırları (yöneticinin güncel `scope_gen`'inden küçük ya da kipi `all` olan) siler —
>   `db.DeleteStaleAdminScopeRowsAt`, `adminscope.go`'nun dördüncü yazarı; yüklemi sahip ve hedef≠aktör, iz `audit_log`'da
>   (`stale_scope_rows`). Güncel nesil satırı silmeyi yine reddeder ve cümle eyleme dönüktür (yöneticinin kapsamı Managers'ta).
>   `TestVenues_AnEarlierGenerationsScopeRowGoesWithTheVenue`.
> - **00136 Down kemeri** giriş yapamayan satırda da tutar (pasif ya da bağı koparılmış `locations` üyeliği tek başına reddettirir).
> - **Q84 → (a):** bekleyen ops adımı `deploy/README.md` → *"M17-04 — kapsam panelin her yüzeyinde (00136)"*. Orkestratör
>   genişletmesi (2026-12-14): `admin_users (role)` UPDATE'i de kopyalanmaz (ADR 0052 M17-04 notu, madde 8).
> - **Denetim turu 2 (2026-12-14).**
>   - *Rota sınıfları çivili:* sınıf 1'in GET ve POST kümesi testte harfiyen ikinci kez yazılı ve envanterle eşit olmalı
>     (`TestScopeGate_TheHeadOfficeRoutesArePinned`) — test router'ının bağlamadığı canlı QR ve Managers yazmalarının sınıfı da.
>   - *Her süzgeç ısırır:* kalan okuyucular iki durumla (başka şubenin kaydı; başka şubenin kişisinin bu şubedeki kaydı) ölçülür
>     (`TestScopeFilterDB_EveryOtherReadHasBothCases`, `TestScopeFilterDB_TheRollTheClaimsAndTheirBadgeFollowTheView`);
>     `InspectIn`'in iki yarısı `TestInspectDB_AClaimOutsideTheViewIsUnknown`'da; holding okumaları (Partners, `site_*` satırları,
>     sayaç boşluğu ve kayıp plaket uyarıları) yalnız merkezde (`TestHoldingReads_AreHeadOfficesAlone`); inceleme kararının iki
>     yarısı (punch'ın lokasyonu, kişinin haftalık birimi) `TestReviewDB_BothHalvesOfTheBranchRule`'da.
>     `ListLastTapsForEmployees`'ın kişi yarısını düşüren mutant eşdeğerdir: okuyucuya yalnız görünümün listesindeki kişilerin
>     kimlikleri verilir (`lastTaps`); yarı kemer olarak kalır.
>   - *"Rules" sekmesi* şube yöneticisine çizilmez (`PanelSection.HeadOfficeOnly`; *"Group"* sekmesi ise başka yoldan gizlidir —
>     kabuk şube yöneticisi için grup üyeliğini hiç sormaz, `chrome()`); şube kabuğunun golden'ı
>     yeniden basıldı, sahip ve merkezinki aynıdır (`TestScopeChrome_TheBranchManagersChromeIsTheGolden`,
>     `TestScopeGolden_OwnerAndHeadOfficeAnswerAsBeforeTheCard`).
>   - *Mekân formunun yanı:* şube yöneticisine *"Add a department"* ve departman düzenleme bağları artık çizilmez (`locationsShell`
>     kaynağında; `TestBranchControls_ABranchManagerIsDrawnNoHeadOfficeControl`). Turun bıraktığı kalıntı (adresle açılan form)
>     denetim turu 3'te kapandı (aşağıda).
>   - *Davet:* üç yolun üçü de basım işlemine kişi kapısını verir (`IssueParams.Gate`) ve kapsam okuması düşüp hiçbir şey
>     basılmadıysa 503'tür (`inviteFailed`; `TestInvite_TheScopeGateAndItsOutage`). 503 artık telefon çıkışı ve manuel kayıtta da
>     testlidir (`TestWriteFailed_AScopeReadOutageIsA503`).
>   - *Plaketin "last seen"i* punch kuralını taşır (`ListTagLastSeen` PUNCH biçiminde); şube görünümü eş tenant'ın izdüşümünü
>     (`ListSiteTagLastSeen`) hiç okumaz (`TestPlaquesDB_LastSeenFollowsThePunchRule`, `TestSitePunches_LastSeenIgnoresDeclaredTime`).
>   - *Talep odağının komşuları:* şube görünümünde görünmeyen bir komşu kayıt yalnız *"another record"* diye çizilir — saat, yön,
>     kanal yok (`claim.Event.Hidden`). *Denetim turu 5 bunu kaldırdı:* komşular görünümün zincirinden seçilir
>     (`TestInspectDB_ABranchsNeighboursAreTheViewsOwn`).
>   - *Q84 ölçümü genişledi:* `admin_user_scopes` UPDATE'i (tablo ya da sütun), `admin_users (scope_gen)` UPDATE'i ve iki rolün
>     `tappa_app`'e ya da `tappa_owner`'a üyeliği (`pg_has_role … 'MEMBER'`; mirassız üyelik `has_*_privilege`'i false bırakır ama
>     `SET ROLE` her yetkiyi verir) — `deploy/README.md`.
> - **Denetim turu 3 (2026-12-15).**
>   - *Talep penceresi kâhin değildir:* şube yöneticisinin onay POST'u, düzenleme ve onay adımı hiçbir şey okumadan önce tek
>     cevapla (`?problem=head-office`) reddedilir — `at` pencerenin içinde de dışında da, talep hangi şubenin olursa olsun
>     (`TestClaimQueue_AnotherBranchsClaimIsReadNowhere`). Önceden düzenlemenin içeride/dışarıda cevabı pencerenin sınırını, yani
>     gizli komşunun saatini dakikasına dek aratıyordu. Kemer: şube görünümünde bir komşu gizliyse `InspectIn` pencere vermez,
>     *"outside the window"* ve *"already resolved"* durumları *pending* okunur (şube yalnız reddeder; ret durumu okumaz) ve odak
>     formun önerdiği saati söylemez (`claim.Inspection.NeighbourHidden`; `TestInspectDB_AHiddenRecordSettlesNothingTheViewSays`).
>     Eş mekândaki komşu da gizlidir; `!PeerVenue` 00043'ün CHECK'inin arkasında bir kemerdir ve
>     kendi saf testiyle ısırır (`TestTargetShown_APeersVenueIsNeverTheBranchs`). *Denetim turu 4 ve 5 bunu genişletti:* durum her şube görünümünde talebin
>     kendi satırındandır, komşular görünümün zincirindendir, öneri şube görünümünde hiç söylenmez
>     (`claim.Inspection.BranchView`; `TestClaimFocus_ABranchViewHidesTheOffer`, `TestInspectDB_APeersVenueNeighbourIsNotTheBranchs`).
>   - *Mekân ve departman formları merkezindir:* dört form da (mekân düzenleme, yeni mekân, yeni departman, departman düzenleme)
>     şube yöneticisine adresle açılsa bile çizilmez; her böyle adrese tek cümle (*"Venues and departments are head office's"*) ve
>     iş günü kartı hiç okunmaz — onun incelemesi işletmenin tamamını okuyup başka şubenin mekân adını ve vardiya bandını
>     söylüyordu (`TestBranchView_TheVenueAndDepartmentFormsAreHeadOffices`). Önceki turun kalıntısı yoktur. `departmentByID`'nin
>     kendi kapısı artık bu kapının arkasında bir kemerdir (tek başına mutantı eşdeğer; ikisi birlikte ısırır).
>   - *Seçenekler görünümün:* filtrelerin, ekleme formunun ve kartın mekân/departman seçenekleri
>     (`TestScopeFilterDB_TheFilterOptionsFollowTheView`); listede olmayan departman ve plaketin by-id okuması ile manuel formun eş
>     mekânları (`TestBranchView_AnotherBranchsThingsAreAnsweredAsAbsent`).
>   - *Q84:* `admin_users (role)` INSERT'i de kopyalanmaz (`owner` yazılan satır `all` doğar, 00126'nın kolu yalnız UPDATE'i
>     görür); üyelik, adlı iki rolle değil, `pg_auth_members` zincirinin her halkasının yetkisiyle ölçülür (`tappa_identitydefiner`
>     de `role` INSERT'i taşır) — `deploy/README.md`.
> - **Denetim turu 4 (2026-12-15).**
>   - *Zincir görünümündür:* Odd shapes'in üç okuyucusu (`ListOpenCheckIns`, `CountMaskedOpenCheckIns`,
>     `ListCheckoutsWithoutCheckIn`) satırı kişinin sonraki/önceki kaydıyla eşlerken artık yalnız görünümün gösterdiği kayıtları
>     okur: `scope_all` yanlışken LATERAL'deki komşu, maskeleme sorgusunun alıştırma dokunuşu ve iş gününün girişi de aynı yer
>     yüklemini taşır (rapor zaten böyle eşliyordu). Önceden başka şubedeki gizli bir çıkış görünen girişi *"Still open"*'dan
>     düşürüyordu; şube yöneticisinin kendi manuel girişleriyle (flag doğar) gizli kaydın saati dakikasına dek aranabiliyordu.
>     Merkez ve sahip için yüklem `true OR …`'dur, çıktı değişmez. Şube aynı kişinin üç biçimini (gizli kapatan çıkış, gizli
>     giriş, hiçbir şey) aynı okur, merkez farkı okur (`TestScopeFilterDB_OddShapesPairInsideTheView`). Kişinin yalnız yer
>     yüklemi gerekir: zincirdeki kayıtlar zaten tek kişinindir ve kişi listelenen satırın punch yüklemiyle görünümdedir.
>   - *"On the floor now" da görünümün zinciriyle sayar* (orkestratör kararı): `CountOnTheFloorByVenue` kişinin son girişini ve
>     onu bitiren çıkışı (alıştırma çıkışı dahil) yalnız görünümün kayıtlarından alır; şube dört biçimi (gizli kapatan çıkış,
>     gizli giriş, gizli alıştırma çıkışı, hiçbir şey) aynı sayar, merkez farkı sayar
>     (`TestScopeFilterDB_TheFloorPairsInsideTheView`). **Adlandırılmış bedel:** başka şubede çıkış yapan kişi, giriş
>     `tap.StaleOpenIn` (18 sa) yaşına gelene dek bu şubenin "on the floor" sayımında görünür — şube yöneticisi başka şubenin
>     kaydını hiçbir yoldan öğrenmez.
>   - *Plan ölçüsü (2026-12-15, generic plan, EXPLAIN (ANALYZE, BUFFERS), 40 kişi × iki yıl):* merkez yolunda dört okuyucu da
>     önce/sonra aynı tamponu ve aynı indeksleri okur (açık girişler 1320, maskeleme 191, girişi eksik çıkışlar 2267, floor 263);
>     generic planda `scope_all` parametre olduğu için `($n OR location_id = ANY(…))` zincir taramasında süzgeç olarak kalır ama
>     hiçbir satır elemez; custom plan onu katlar. Şube yolunda `transactions` üzerinde sıralı tarama yoktur; en kötü biçim
>     (evi A olan, iki yılı B'de geçen kişinin A'daki tek çıkışı) zincir taramasına kişinin geçmişini okutur: 1070 → 1222 tampon.
>     `TestChainLookups_ReadTheirPartialIndexes`'in "zincir taramasında süzgeç yok" kuralı yalnız generic planda ve yalnız bu
>     yüklem için gevşetildi (`chainScopeOnly`); custom planda kural aynen durur.
>   - *Şube görünümünde talep durumu zincirden gelmez:* herhangi bir şube görünümünde `InspectIn` pencere vermez ve durumu
>     talebin kendi satırından okur: karar verilmişse *decided*, talep edilen an `manual.MaxBackdate`'ten eskiyse *expired*, değilse
>     *pending*. Önceden (a) `evaluate` pencereyi süreden önce sınadığı için 90 günden eski talep gizli komşuya göre *expired* ya da
>     *outside the window* okunuyordu; (b) `Chain.Missing` → `dayHasIn` iş gününün komşu olmayan gizli bir girişini de okuyup
>     durumu *resolved* yapıyordu (`NeighbourHidden` yanlışken). Şube yalnız reddeder; ret durumu okumaz. Üç biçim (gizli After
>     talep edilen andan önce 16:00 — merkez *outside the window*, şube *pending*; aynısı 100 gün önce — şube *expired*; komşu
>     olmayan gizli giriş — merkez *resolved*, şube *pending*) ve karar verilmiş talep
>     (`TestInspectDB_ABranchsStateIsTheClaimsOwn`). Before/After'ın *"another record"* gösterimi ve odağın teklif cümlesi
>     değişmedi.
>   - *Şubenin reddi:* kendi şubesinin talebinde ret `Decide`'a ulaşır ve kaydedilir (`?done=rejected`); başka şubenin talebinde
>     cevap var olmayan bir talebinkiyle aynıdır (`TestClaimQueue_AnotherBranchsClaimIsReadNowhere`).
> - **Denetim turu 5 (2026-12-15).**
>   - *Odd shapes'in plaket satırı görünümün punch'larıdır:* `ListAnomalyPlaques` ve `ListAnomalyPlaqueJumps` punch biçiminde (kapsamlı
>     ifade sayısı 34 — `ListPunchClaimChain` ile birlikte). Satırın kayıt ve boşluk sayıları, en büyük boşluk, sıçrama (`JumpAt`,
>     sayaçlar) ve ondan önceki okuma (`JumpPreviousAt`) yalnız görünümün kayıtlarından gelir; önceki okuma görünümün değilse ekran
>     *"önceki okuma kayıtta yok"* der. Üç biçim (başka şubenin kişisi okuma ile sıçrama arasında; plaket B'nin duvarındayken alınmış
>     okuma; başka şubenin kişisinin aynı boşlukla daha büyük sayaçlı okuması) şubede kayıtla ve kayıtsız aynıdır, merkez farkı okur
>     (`TestScopeFilterDB_APlaqueRowIsTheViewsPunches`). **Adlandırılmış bedel:** yalnız başka şubenin kişisinin açığa çıkardığı bir
>     boşluğu merkez görür, şube görmez. Plaket listede yine mekânıyla durur; şubenin kendi punch'ında boşluk yoksa satır şubeye
>     çizilmez.
>   - *Talep odağının komşuları görünümün zincirindendir:* şube görünümünde `InspectIn` zinciri görünümde yeniden okur
>     (`ListPunchClaimChain` yer yükleminde; kişi zaten görünümdedir) ve Before/After en yakın gösterilen kayıttır; *"another record"*,
>     `Event.Hidden` ve `NeighbourHidden` kalktı, yerine `BranchView` (pencere yok, durum talebin kendi satırı, öneri söylenmez).
>     Önceden maskeli komşu, şube yöneticisinin kendi manuel girişleri (flag doğar) arasındaki yeriyle gizli kaydın saatini doğrusal
>     olarak daraltmaya açıktı. Zincirin saatleri dışındaki tek "önceki kayıt" da görünümündür. Başka şubenin kayıtlarıyla ve
>     kayıtsız aynı komşular, merkez gizli komşuyu okur (`TestInspectDB_ABranchsNeighboursAreTheViewsOwn`,
>     `TestInspectDB_APeersVenueNeighbourIsNotTheBranchs`, `TestClaimFocus_ABranchViewHidesTheOffer`).
>   - *Kalıntı (kod değişmedi):* yön ve *"previous check-in left open (no checkout recorded)"* notu dokunuş anında bütün zincirden
>     hesaplanıp değişmez kayıtta donar; görünür girişsiz görünür bir çıkış ya da o not başka şubedeki açık bir girişin varlığını söyler,
>     aranabilir değildir (ADR 0052, M17-04 notu, kalıntı (e)).
>   - *İki şubeli görünüm:* Odd shapes ve "on the floor" testleri bir A+C görünümünde A'daki girişin C'deki çıkışla eşlendiğini de
>     sınar (`TestScopeFilterDB_OddShapesPairInsideTheView`, `TestScopeFilterDB_TheFloorPairsInsideTheView`).
>   - *Plan ölçüsü (generic plan, EXPLAIN (ANALYZE, BUFFERS)):* merkez yolunda `ListAnomalyPlaques` 77 → 77,
>     `ListAnomalyPlaqueJumps` 94 → 94, `ListPunchClaimChain` 16 → 16 tampon, aynı indeksler; şube yolunda `transactions` üzerinde
>     sıralı tarama yok.
>   - *Şube görünümü bütün zinciri okumaz (tur 5 eki):* odağın durumu talebin kendi satırından, komşuları görünümün zincirinden
>     geldiği için `InspectIn` şube görünümünde `evaluate`'i değil yalnız zincirsiz yarısını (`assessAnchor`: kişi, çapa,
>     değerlendirme) çağırır; bütün işletmenin zinciri okunmaz. Zincir okumasının satır sınırına (`errChainTooLong`) şubede yalnız
>     görünümün kendi kayıtları ulaşır: yalnız başka şubenin kayıtlarıyla sınırı dolduran kişide merkez hata alır, şube odağı normal
>     okur (`TestInspectDB_HiddenRecordsReachNoLimitOfTheBranchs`). Karar verilmiş talepte şube de merkez gibi komşu okumaz.
>   - *Bilinen özellik (kod değişmedi):* `TestScopeFilter_TheGoFieldsAreAViewsOwnMethods` bir çağrının `ScopeAll`/`ScopeLocations`
>     alanlarını hiç doldurmamasını yakalamaz; doldurulmamış alanların sıfır değeri boş bir şube görünümü okur, yani hata kapalı
>     yöne düşer (fazla değil eksik gösterir).
> - **Denetim turu 6 (2026-12-15).** Gerçekçi sayaç ilerlemesiyle (gerçek `AdvanceTagCounter`) ölçülen iki sızıntı:
>   - *"Chip reads" görünümün okumalarıdır:* plaket listesi, şubenin mekân ayrıntısı ve plaket kartı (hepsi `Plaques.Screen`'den)
>     `tags.last_ctr`'ı basıyordu; o, başka şubenin kişisinin her kabul edilen okumasıyla ilerler — sayfayı yenileyen şube yöneticisi
>     gizli bir dokunuşun olduğunu ve tam sayacını öğrenirdi. Şube görünümünde sayaç görünümün doğrulanmış (SUN geçerli) okumalarının
>     en büyük `ctr`'ıdır (`ListTagLastSeen`'in `view_ctr`'ı, aynı punch yüklemi); hiç yoksa 0 — hiç okunmamış plaketin bastığı, yani
>     "gizli okuma var" ile "hiç yok" ayrışmaz. Merkez `last_ctr`'ı aynen basar. Başka bir şube erişimli sayaç yüzeyi yok: The Pass'in
>     plaket kartı sayaç basmaz, montaj/değişim/söküm ve kodlama formları merkezindir (sınıf 1), plaket çizimi sayaç taşımaz
>     (`TestPlaquesDB_ABranchsChipReadsAreItsOwnReads`: başka şubenin kişisinin iki okumasıyla şubenin ekranı aynen kalır, merkezinki
>     ilerler; şubenin kendi reddedilmiş okumasının sayacı sayaç değildir).
>   - *Sıçramanın "from"u görünümün kendi sayacıdır:* tur 5'in punch süzgeci yetmedi — görünür kaydın `tap:ctrGap`'i dokunuş anında
>     plaketin son kabul edilmiş okumasına göre donar, o da gizli olabilir; "from" = to − gap − 1 gizli okumanın tam sayacıydı
>     (*"#95 → #101"*). Şube görünümü artık `ListAnomalyPlaquesInView`'u okur: boşluk, görünümün aynı plaketteki bir önceki
>     doğrulanmış okumasından (sayaca göre `lag`, önceki okuma haftadan `CounterJumpLookback` geriye kadar) hesaplanır; gizli okuma
>     kimsenin göndermediği sayfa gibi görünür, "from" görünümün kendi önceki okumasıdır (saatinin ne zaman basıldığı tur 8'de
>     merkezin kuralına bağlandı). Merkez yolu
>     (`ListAnomalyPlaques`, `ListAnomalyPlaqueJumps`, `readPlaqueJumps`, holding birleştirmesi) aynen; iki ifadedeki punch yüklemi
>     artık yalnız kemerdir. Kapsamlı ifade sayısı 35. Tur 5'in "moved" biçiminde şube artık satır görmez (görünümün o plakette
>     önceki okuması yok); `TestScopeFilterDB_APlaqueRowIsTheViewsPunches` güvenlik turunun biçimini (*frozen*), haftadan önceki
>     okumayı (*early*) ve şubenin reddedilmiş okumasını da sınar.
>   - *Kalıntı (e) genişledi (kod değişmedi):* kayıt notunun sayaç boşluğu cümlesi, debounce'un `ignored` satırı ve *"direction chosen
>     by employee"* de dokunuş anında bütün kayıttan donar (ADR 0052, M17-04 notu, kalıntı (e)).
>   - *Test açıkları:* komşu satırlarının basımı yeniden sabitlendi (`TestClaimFocus_TheNeighboursArePrinted`: yön, an, kanal; yoksa
>     *"none"*); karar verilmiş talep iki görünümde de komşu okumaz (`TestInspectDB_ABranchsStateIsTheClaimsOwn`).
>     `gateDecider`'ın kullanılmayan `anchor` parametresi kalktı.
>   - *Plan ölçüsü (generic plan, EXPLAIN (ANALYZE, BUFFERS), 40 kişi × iki yıl):* merkez yolunda `ListAnomalyPlaques` 77,
>     `ListAnomalyPlaqueJumps` 94 tampon (tur 5'le aynı, ifade metni değişmedi); `ListTagLastSeen` önce/sonra aynı plan ve tampon
>     (2486). Şube yolunda `ListAnomalyPlaquesInView` 501 tampon, `transactions` üzerinde sıralı tarama yok
>     (`transactions_tenant_occurred_idx`; tur 5'te şubenin iki okuması 78 + 96 idi — bedel, önceki okumanın 31 günlük geri bakışı).
>- **Denetim turu 7 (2026-12-15).** Güvenlik ONAY (yalnız kalıntı metni); üçüncü göz şube plaket satırının doğruluğunda KIRMIZI:
>   - *Hangi okumanın boşluk olduğunu donmuş boşluk söyler:* `ListAnomalyPlaquesInView` sayacın bu işletmenin defterine satır
>     yazmayan ilerlemelerini (aktivasyon dokunuşu — her yeni çalışan şubeye sahte bir 1 okumalık boşluk verirdi —, holding eşinin
>     okuması) eksik sayfa sayıyordu. Artık bir okuma yalnız donmuş `tap:ctrGap`'i > 0 ise boşluktur (merkezin sıçrama saydığı yer);
>     değeri, "from"u ve önceki okumanın saati görünümün kendi önceki okumasından (`lag`) gelir. Bu, kalıntı (e)'nin ötesinde bilgi
>     vermez: donmuş boşluğun biti şubeye verdict (`base:ctr-gap-review`), kayıt notu, kuyruk ve The Pass sayısıyla zaten ulaşıyor.
>     **Adlandırılmış:** satırlar donmuş boşlukla kapılanır (kalıntı (e)); boşluk değeri görünümden gelir (başka şubelerin okumalarını
>     da kimin olduğunu söylemeden içerir); bu şubede montajdan sonraki ilk okuma ve geri bakıştan eski önceki okuma şubeye satır
>     vermez (merkezin satırı durur). Önceki okumanın saati yalnız sıçramanınkinden sonra değilse basılır (beyan edilen saatler ters
>     olabilir; merkezin aramasındaki sınır). `TestScopeFilterDB_APlaqueRowIsTheViewsPunches`'a *activated* (iki görünüm okuması
>     arasında aktivasyon: iki görünümde de satır yok) ve *beyond* (önceki okuma 40 gün geride: şubede satır yok, merkezde var)
>     eklendi; her mekânı kapsayan görünümün testi (tur 8'de dürüstleşip `TestScopeFilterDB_AWholeViewDiffersFromHeadOfficeOnlyWhereNamed` oldu) `locations` yöneticisinin satırlarını
>     merkezinkilerle karşılaştırır (düz, önceki hafta, debounce `ignored` + reddedilmiş, eşit en büyük boşluk — yüksek sayaç kazanır,
>     ters beyan saati, A ile C arasında taşınan plaket).
>   - *Şubenin "Chip reads"i ayrı ifadedir:* tur 6'nın `view_ctr`'ı `ListTagLastSeen`'e ikinci bir toplam ekleyip merkezin
>     sıralamasını diske taşırıyordu. Sayaç artık yalnız şube kolunun çağırdığı `ListTagViewCounters`'tadır; `ListTagLastSeen` tur 6
>     öncesi metnine döndü. Kapsamlı ifade sayısı 36, sqlc ifade sayısı 371, `tags.sql` 12 ifade.
>   - *Kalıntı (e) tamamlandı:* donmuş sayaç boşluğu görünür kaydın verdict'ini `base:ctr-gap-review` ile de belirler (onay kuyruğu,
>     The Pass sayısı, `CountAnomalySignals`, `ListAnomalyPeople`, `ListAnomalyPolicySids`); SUN geçerliliği de son kabul edilmiş
>     okumaya göre donar (sonraki gizli bir okuma görünür, açık bir sayfanın kaydını REJECTED yapabilir — §4.4'ün sonucu); "aranabilir
>     değildir" → "panelin yazmalarıyla aranabilir değildir" (şubenin kendi personelinin dokunuşları onu yeniden örnekler).
>   - *Odd shapes'in plaket kartı cümlesi şube görünümünde:* *"A gap means reads this view doesn't show — another branch's record, or
>     a read that never became a check-in."* Merkezin cümlesi değişmedi (altın dosyalar bayt bayt aynı;
>     `TestBranchView_ThePlaqueGapSentenceIsTheViews`).
>   - *Plan ölçüsü (generic plan, EXPLAIN (ANALYZE, BUFFERS), `work_mem` 4MB, çok tenant'lı geçici tablo: 13 işletme × 3 mekân × 40
>     kişi, ölçülen işletme iki yıl, öteki on iki bir yıl):* `ListTagLastSeen` merkez — tur 6 metni 2632 tampon + 279 geçici, sıralama
>     diskte (2232 kB), 63,9 ms; şimdiki metin 2632 tampon, bellekte sıralama, 42,0 ms; şube 2642 tampon, 33,7 ms.
>     `ListTagViewCounters` şube 2642 tampon, bellekte sıralama, 35,4 ms (merkez kolu çağırmaz). `ListAnomalyPlaquesInView` şube 4757
>     tampon, 3,8 ms, `transactions` üzerinde sıralı tarama yok (`(tenant_id, occurred_at)` indeksi). Hiçbirinde sıralı tarama yok.
>- **Denetim turu 8 (2026-12-15).** Güvenlik ve üçüncü göz KIRMIZI:
>   - *Donmuş boşluk yalnız satırın varlığını söyler (güvenlik, seçenek a):* tur 7'nin okuma başına kapısı, `base:ctr-gap-review`
>     kapalıyken (ya da eşitlikte başka bir kural kazanınca) verdict ve not biti taşımazken, hangi görünür okumanın sıçrama seçildiğiyle
>     gizli kabul edilmiş bir okumanın R#111'den mi R#120'den mi önce olduğunu söylüyordu (W1/W2). Artık satır yalnız görünümün o hafta
>     o mekândaki okumalarından biri donmuş `tap:ctrGap` > 0 taşıyorsa (ve görünümün bir boşluk değeri > 0 ise) durur; boşluk sayısı, en
>     büyük boşluk, seçilen sıçrama, "from" ve önceki saat tur 6'daki gibi yalnız görünümün `lag`'ındandır. Bu turun kapısı satırın
>     var olma bitini plaket-hafta başına koyuyordu; tur 9 bunun kişi-hafta bitinden (`ListAnomalyPeople.counter_gaps`,
>     `CountAnomalySignals` — kalıntı (e)) ince olduğunu, yani yeni bilgi taşıdığını gösterdi ve kapıyı kişinin bitine taşıdı (aşağıda).
>     `TestScopeFilterDB_WhereAHiddenReadSatIsNotShown` (W1/W2: şubenin satırı aynı, merkezinki farklı). Güvenlik turunun yerelleştirme probe'u (depoda değil) yeni kodda: şubenin W1 ve W2 sayfaları bayt bayt
>     aynı; W0'dan farkı yalnız kişi düzeyindeki sayımlar (`CountAnomalySignals`, `ListAnomalyPeople` — kalıntı (e)).
>   - *Her mekânı kapsayan görünümün farkları adlandırıldı (üçüncü göz):* test dürüstleşti ve adı değişti —
>     `TestScopeFilterDB_AWholeViewDiffersFromHeadOfficeOnlyWhereNamed`: eşit biçimlerde (düz, önceki hafta, `ignored` + reddedilmiş,
>     eşit en büyük boşluk, ters saat, *inverted3*, eşit beyan saati, taşınan plaket, yalnız aktivasyon) eşitlik; *actgap* (aktivasyon
>     şubede eksik sayfa: 5 boşluk #250'den saatiyle, merkezde 4 #251'den *"not on record"*), *actgap2* (seçilen sıçrama farklı),
>     *firstthen* (montajdan sonraki ilk okuma sayılmaz: 1 boşluk, merkezde 2), *firstonly* (şubede satır yok) adlandırılmış farkı
>     birebir sınar. Ek ad: ev şubesi olmayan kişinin (K-14) okuması hiçbir görünümde değildir, onun okuması da şubenin değerinde eksik
>     sayfadır (üçüncü gözün *nobranch* biçimi).
>   - *Önceki okumanın saati merkezin kuralıdır:* görünümün okumaları arasında sıçramadan önceki (beyan saati sıçramanınkinden sonra
>     olmayan, eşit saat dahil; eşitlikte yüksek sayaç) en son doğrulanmış okuma "from" ise saati basılır, değilse *"not on record"*
>     (ifadede merkezin `placed` araması, Go'da `PreviousCtr == JumpFrom`). Tur 7'deki `<=` saat sınırı yerine geçti; ADR artık "aynı
>     sınır" demiyor. *sametime* (X05) ve *inverted3* sınanır.
>   - *Merkezin "Last seen"i HEAD'inki:* `ListTagLastSeen` 0adbb591'deki metnine birebir döndü (kapsamsız, HashAggregate);
>     şubenin son görülmesi (punch kuralı) `view_ctr`'la birlikte `ListTagViewCounters`'tadır ve şube yalnız onu okur. Merkezin plaket
>     ekranı HEAD'in okumalarıyla aynıdır. Kapsamlı ifade sayısı 35 (`ListTagLastSeen` listeden çıktı).
>   - *Test açıkları:* `TestPlaquesDB_ABranchsChipReadsAreItsOwnReads`'e plaket başka mekândayken alınmış okuma (X09) ve SUN
>     geçerliliği bilinmeyen (NULL) satır (X17) eklendi.
>   - *Mutasyonlar (hepsi kırmızı):* satır kapısı kalktı / değer kapısı geri geldi (tur 7) / görünüm boşluğu şartı kalktı / donmuş
>     `>= 0`; M04, M06, M10; önceki-okuma aramasında `<`, sayaca göre sıra, kapsamsız; Go'da sayaç eşitliği kalktı;
>     `ListTagViewCounters`'ta SUN süzgeci yok, `IS NOT FALSE`, yer yüklemi yok, kişi yüklemi yok; şube kolu sayaçsız. Aramadaki
>     `@lookback_from` sınırını düşüren mutant eşdeğerdir (geri birleştirmedeki aynı sınır satırı yine düşürür; sınır plan içindir).
>   - *Plan ölçüsü (generic plan, EXPLAIN (ANALYZE, BUFFERS), `work_mem` 4MB, 13 işletme × 3 mekân × 40 kişi; ölçülen işletmede 58 400
>     ve 116 800 plaketli satır, öteki on iki bir yıl; birer koşu):* `ListTagLastSeen` merkez HEAD = şimdi (metin aynı) — 58k: 2632
>     tampon, HashAggregate, sıralama yok; 117k: 5259 tampon, HashAggregate. `ListTagViewCounters` şube — 58k: 2642 tampon,
>     GroupAggregate, bellekte sıralama (1658 kB); 117k: 5269 tampon, bellekte (3145 kB). `ListAnomalyPlaquesInView` şube — 58k: 23 323
>     tampon, 25,6 ms; 117k: 24 950 tampon, 23,8 ms (tur 7'de 4757 — fark, önceki okuma aramasının `placed` CTE'si satır içine
>     açıldığı için sıçrama başına değil birleştirmedeki her punch satırı başına koşmasıdır; tur 9'da `MATERIALIZED`). Hiçbirinde sıralı
>     tarama yok. Süreler tek koşu ve makineye bağlı (ölçüm sırasında mutasyon koşusu da çalışıyordu); tekrar eden şekil ve tampondur.
>- **Denetim turu 9 (2026-12-15).** Güvenlik ve üçüncü göz KIRMIZI, aynı noktada:
>   - *Satırın kapısı kişinin bitidir (orkestratör kararı, seçenek a):* tur 8'in `HAVING count(*) FILTER (WHERE p.frozen) > 0`'ı
>     plaket başınaydı ve kalıntı (e)'nin kişi-hafta bitinden inceydi: görünür bir kişi (R) bir haftada iki plaket okuyunca, satırı
>     hangi plaketin aldığı gizli kabul edilmiş bir okumanın hangi plakette olduğunu söylüyordu (güvenlik probe'u X/Y: farkı yalnız
>     `/admin/anomalies`). Artık satır yalnız o plaket/mekân/haftada görünüm boşluğu > 0 olan bir okuma, görünümün o haftaki punch'ları
>     arasında donmuş `tap:ctrGap` > 0 taşıyan bir kişiye aitse durur (`gapped` CTE'si `ListAnomalyPeople`'ın `counter_gaps` > 0
>     yüklemiyle yazıldı — işletme, pencere, kişi, CASE koruması, kapsam; eşitliği tur 10'da test sabitledi; `IN` ile tek bir hash'li
>     geçiş). Satırın var olma biti
>     böylece şubenin zaten okuduğu kişi bitinin ve görünümün kendi okumalarının fonksiyonudur (50 satır sınırı: tur 10);
>     `anomalies.sql`'in başlığı, ADR 13(i) ve
>     kalıntı (e) bunu söyler. **Adlandırılmış bedel (13(i)):** aynı kişinin o hafta başka yerde donmuş boşluğu varsa bir plaketteki
>     aktivasyon/satırsız okuma gürültüsü şubeye merkezin listelemediği bir satır verir. Yeni test
>     `TestScopeFilterDB_ThePersonsBitPlacesNoHiddenRead` (X/Y: şubenin iki plaket satırı aynı, merkezinkiler farklı).
>     `TestScopeFilterDB_APlaqueRowIsTheViewsPunches`: *activated* artık şubede satır (1 boşluk, #500 → #502, 08:00), merkezde yok;
>     yeni *quiet* (görünümde donmuş boşluğu olmayan kişinin aktivasyon gürültüsü; o kişinin görünüm dışı mekândaki donmuş okuması bit
>     sayılmaz) iki yanda da satırsız. `TestScopeFilterDB_AWholeViewDiffersFromHeadOfficeOnlyWhereNamed`: *actonly* donmuş boşluğu
>     olmayan ikinci kişiye geçti (eşit, satırsız), *actnoise* adlandırılmış fark (merkez yok, görünüm 1 boşluk #500'den saatiyle).
>   - *`placed AS MATERIALIZED`:* satır içine açılan CTE'nin bağıntılı önceki okuma araması her punch satırı başına koşuyordu.
>     Önceki ifade "merkezinkiyle aynı biçimdeki arama" diyordu; doğrusu: kural merkezinkidir (beyan saati sıçramanınkine eşit ya da
>     daha erken en son doğrulanmış okuma, eşitlikte yüksek sayaç), çalışma biçimi değil — merkezin `ListAnomalyPlaqueJumps`'ı aramayı
>     sıçrama başına koşar, şubenin ifadesi artık da öyle (`MATERIALIZED`, plan: aramanın döngü sayısı sıçrama sayısıdır).
>   - *Test açıkları:* *sametie* (#1000 ve #1001 ikisi 09:00'da, sıçrama #1005 → 09:00 basılır; E04b), *replayed* (#1400'ün SUN'u
>     geçersiz tekrarı 09:00'da, sıçrama #1404 → 08:00 basılır, tekrarınki değil; E06c), *malformed* (anlık görüntüsü olmayan ve
>     `tap:ctrGap`'i dize olan okumalar donmuş değildir → satır yok; E08) — üçü de her mekânı kapsayan görünümün eşit biçimleri.
>     E11: `ListTagViewCounters.last_seen` merkezin `ListTagLastSeen`'inin anlamıdır — görünümün her tür son punch'ı (reddedilmiş ve
>     doğrulanmamış okuma dahil); yalnız `view_ctr` doğrulanmış okumalardır. `TestPlaquesDB_ABranchsChipReadsAreItsOwnReads` bunu
>     sınar (şube ve merkez: 2 saat önceki reddedilmiş okuma, 3 saat önceki doğrulanmış değil); `tags.sql` ve ADR 13(i) yazar.
>   - *Mutasyonlar (`mut9`, hepsi kırmızı):* plaket başına donmuş kapı geri (tur 8) / kişi biti kalktı / görünüm boşluğu şartı kalktı /
>     `gapped` kapsamsız / bozuk anlık görüntü donmuş (E08) / `gapped`'te `>= 0` / eşit saatte sayaca göre artan sıra (E04b) / aramada
>     SUN süzgeci yok (E06c) / `last_seen` yalnız doğrulanmış (E11). `MATERIALIZED`'ı kaldıran mutant eşdeğerdir (sonuç aynı, yalnız
>     plan). Probe'lar yeni kodda (depoda değil): güvenlik turunun iki plaketli probe'unda şubenin X ve Y sayfaları bayt bayt aynı
>     (merkezinkiler farklı); tur 8'in yerelleştirme probe'unda W1 ve W2 bayt bayt aynı, W0'dan farkı yalnız kişi düzeyindeki sayımlar.
>   - *Plan ölçüsü (generic plan, EXPLAIN (ANALYZE, BUFFERS), `work_mem` 4MB, 13 işletme × 3 mekân × 40 kişi; ölçülen işletmede 58 400
>     ve 116 800 plaketli satır; seyrek biçim: aynı işletmede ek bir plaket, görünümün önceki okuması 30 gün önce + haftada 300 okuma;
>     ikişer koşu):* `ListAnomalyPlaquesInView` şube — yoğun 58k: 6955 tampon, 3,9–5,0 ms; yoğun 117k: 1841 tampon, 4,6–5,2 ms; seyrek
>     58k: 11 513 tampon, 7,8–10,3 ms; seyrek 117k: 3542 tampon, 8,7–9,5 ms. Denetim (aynı metin, `placed` satır içinde): 26 827 / 53 177 /
>     1 004 929 / 136 045 tampon, 9–356 ms. `transactions` üzerinde sıralı tarama yok (tek sıralı tarama 39 satırlık `locations`'ta).
>     `gapped` ilk biçimde bağıntılı `EXISTS` idi ve punch satırı başına koştu (seyrek 58k'da 22 115 tampon); `IN` ile tek hash'li
>     geçiştir. `ListTagViewCounters` ve `ListTagLastSeen`'in SQL'i değişmedi (yalnız yorum). `TestStoreSurface_IsTheOneRecorded`'ın
>     envanterinde `ListAnomalyPlaquesInViewParams`'ın alanları aynı, yalnız `FromAt` öne geçti (kapının CTE'si pencereyi ilk okur;
>     zararsız, anahtar taşımaz).
>- **Denetim turu 10 (2026-12-15).** Güvenlik ONAY; üçüncü göz KIRMIZI (test sabitlemesi + bir belge doğruluğu), kod doğru:
>   - *`gapped` = People'ın biti, testle:* `TestScopeFilterDB_ThePlaqueGateIsThePeopleBit` — her kişinin bir yoklama plaketi (görünüm
>     boşluğu 4, donmuş boşluk yok) ve başka bir plakette en çok bir donmuş boşluğu: hafta içinde `ok` / `ignored` / `reject` / SUN'u
>     doğrulanmamış `flag` / practice → satır durur; haftadan önce (lookback içinde) / haftadan sonra / −3 anlık görüntü / hiç → satır
>     yok; ortak plakette boşluk > 0 okuması bitsiz Y'nin, bitli Z'nin okumasının görünüm boşluğu yok → satır yok (tek okumalı
>     `HAVING`). Her yoklama plaketi için doğrudan eşdeğerlik: şube görünümünde listelenmesi ⇔ o kişinin People satırında
>     `counter_gaps` > 0 (liste sınırın altında: `MorePeople` yanlış). Practice satırını People sayar, kapı da sayar.
>   - *Mutasyonlar:* üçüncü gözün yaşayanları G1 (pencere alt sınırı lookback), G2 (üst sınır yok), G4 (practice dışı), G6 (yalnız SUN
>     geçerli), G7 (yalnız `ok`/`flag`), G9 (`<> 0`), H2 (`HAVING` ikiye bölünmüş) artık kırmızı. Yaşayan ve eşdeğer: G3 (`employee_id
>     IS NOT NULL` yok — NULL hiçbir `punched` kişisiyle eşleşmez), G11 (`gapped`'te ev şubesi yüklemi yok — evi görünümde olmayan kişi
>     `punched`'ta hiç yoktur), G12 (`coalesce(…, true)` — şube görünümünde `punched`'ın kişisi hep doludur), G5 (yalnız plaketli
>     satırlar — görünümün mekânında plaketsiz donmuş boşluklu satır doğmaz: boşluk yalnız NFC sayacından, holding eşinin plaketsiz
>     satırının `location_id`'si görünümde değildir), M1 (`MATERIALIZED` yok — yalnız plan).
>   - *50 satır sınırı adlandırıldı* (SQL başlığı, ADR 13(i), kalıntı (e)): `gapped`'in sınırı yok, People listesi en çok 50 kişi
>     gösterir (sayfa *"This list is shortened"* der); sınırın ötesinde plaket satırı listelenmeyen bir kişinin hafta bitini
>     söyleyebilir — kalıntı (e)'yle aynı kişi × hafta türü, daha ince değil. "Birebir/tam olarak" ifadeleri testin kanıtladığına indi.

- **Bağımlılık:** M17-03, M17-05 (probation eklemesi), M17-08, M17-10 (seçili şube orada saklanır), **M17-49, M17-50, M17-51**.
  #22 (Group sekmesi) ve #23 (tekil anahtar çakışmasının bedeli) cevaplandı (kullanıcı kararı 2026-12-09); sevk kapısı yok.
  Şube yöneticisi bu kartta doğar; o anda `ok` yazamaz, manuel `flag`'e karar veremez ve talep onaylayamaz (M17-49'un kemeri ve
  M17-50).
  - **Ön koşul (orkestratör kararı 2026-12-10): M17-05'in kip/kapsam tetikleyicisi yerinde.** Kapsam bu kartta bir güvenlik sınırı
    olur; ondan önce M17-05'in kabul kriterindeki INVOKER tetikleyicisi (iki genişletme yolu: satırın son hâlinde `locations` →
    `all` ve kapsam satırı INSERT'i) uygulanmış ve testli olmalıdır. Q84 (ops yetkisi) da cevaplanmış olmalıdır.
  - **Varsayılan bu kartın migration'ında değişir:** `ALTER COLUMN scope_mode SET DEFAULT 'locations'`. Göçten sonra kimlik
    tanımcısının yazdığı yeni `manager` satırı kapsamsız ve `locations` kipinde doğar (M17-03'ün gerekçesi).
  - **Kişi düzeyi okuma ve davet:** kişinin şubesi bugünkü profil `location_id`'sidir (HR-REF §1.2.11'in "şubesi" güncel
    değerdir). Taşıma, düzenleme ve deaktivasyon şube yöneticisine kapalıdır (aşağıda).
  - **Punch yazmaları** (manuel kayıt, `flag` kararı ve talep reddi) *"miras kısıtlar"*daki tek kurala uyar: o haftanın birim ataması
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
  - **Adlandırılmış bedel:** işletme geneli tekil anahtarlarda bu kural tutmaz. Başka şubedeki bir kişinin e-postası (K-24'ün
    23505'i) ya da çalışan kodu (*Açık sorular* #16) çakışma cevabıyla varlığını sızdırır.
  - Tek tip bir cevap — *"bu değer işletmede kullanılıyor"* — şubeyi söylemez ama varlığı saklamaz: adresi bilen bir şube
    yöneticisine 23505, o kişinin işletmede (başka bir şubede) çalıştığını doğrular. **Kullanıcı bu bedeli kabul etti**
    (#23, kullanıcı kararı 2026-12-09; ADR 0052 §5.5).
  - Kart üçünü birlikte kurar: tek tip cevap; değeri taşımayan bir audit satırı (yalnız alan adı ve aktör); aktör başına oran
    sınırı, böylece adres denemeyle taranamaz.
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
  - Yalnız sahip bir yöneticinin kipini ve kapsamını kurar ya da kaldırır (`audit_log`; M17-03'ün DB yüklemi). Merkez ve şube
    yöneticisi kimsenin kapsamını değiştiremez.
  - **Kapsamı kurulmamış yönetici** (göçten sonra doğan, `locations` kipli ve satırsız; M17-03) bu sayfada *"kapsam yok — hiçbir
    şubeyi göremez"* diye işaretlenir. Sahip bunu görür ve bir dokunuşla şube atar ya da kipi `all` yapar.
  - Kipi `locations`'a çeviren ve kapsam kuran tek yazma **aynı işlemde önce kipi, sonra kapsam satırlarını** yazar
    (M17-03'ün nesil sırası — `scope_gen`, M17-03 kart düzeltmesi); ters sırada kapsam satırları sayılmazdı (ürün yazması
    yönetici `all` iken satırı zaten reddeder).
- **Kapsam okuma hatası:** her kapsamlı yolda 503; hiçbir hata `all`'a düşmez (M17-03).
- **Seçili şube.** Birden çok kapsamı olan yönetici için panel başlığında bir şube seçici olur. Seçim M17-10'da saklanır.
- **Departmanlar:** ADR 0052 açık konu 5'in cevabına göre. Öneri: kapsamlı yönetici, şubesinin altındaki departmanları görür.
- **Group sekmesi (holding; `internal/handler/dashboard.go:93`, bugün iki rol) — kullanıcı kararı 2026-12-09 (#22 → (a)):
  şube kapsamlı yöneticiye çizilmez.** Sahip ve merkez yönetici (`all`) sekmeyi GRP-1'deki gibi görür. Rota da sınıf 1'dir
  (*yalnız sahip veya merkez*): şube yöneticisinin isteği hiçbir grup verisi okumadan, sınıf 1 rotalarının ortak **ret**
  cevabıyla biter (rota envanterinin tek cevabı; boş durum değil). Üye olmayana verilen *"No group"* metni şube yöneticisine
  gösterilmez; o metin holding'siz işletmenin cevabıdır ve şube yöneticisine grubun varlığı hakkında bir şey söylemez.
  - **CLAUDE.md §9 GRP-1 cümlesi bu kartta değişir.** Bugünkü parça: *"Yalnız **canlı** bir holding üyesine çizilir (owner ve
    manager), **salt-okur**: …"*. **Önerilen metin:** *"Yalnız **canlı** bir holding üyesine çizilir (owner ve merkez yönetici —
    kipi `all`; şube kapsamlı yöneticiye çizilmez, kullanıcı kararı 2026-12-09, ADR 0052), **salt-okur**: …"*. Cümlenin geri
    kalanı aynen kalır. Yazılan metin **kullanıcının onayladığı metindir** (§5'in *"Manuel kayıt"* cümlesi gibi); orkestratör
    önerilen metni kullanıcıya sorar, onaysız yazılmaz, kart onay gelene dek `done` olmaz.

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
    yazamıyor — her biri için sahip ve merkezde olumlu kontrol var. (Arşivden çıkarma testi M17-07'de.)
- **Group sekmesi (#22 → (a)):** şube kapsamlı yöneticiye çizilmiyor; rotası veri okumadan sınıf 1'in ret cevabını veriyor ve
  *"No group"* metnini göstermiyor (gerçek HTTP). Sahip ve merkezde olumlu kontrol: sekme GRP-1'deki gibi çiziliyor. CLAUDE.md
  §9 GRP-1 cümlesi **kullanıcının onayladığı metinle** aynı commit'te; holding'siz işletmenin panel sayfaları bayt bayt aynı.
- Kip ve kapsam yazması aynı işlemde önce kipi, sonra kapsamı yazıyor; yeni kapsam satırı okumada sayılıyor (testli).
- **Tekil anahtar çakışması (#23, bedel kabul):** e-posta ya da çalışan kodu çakışması tek tip cevap veriyor; audit satırında
  değer yok; aktör başına oran sınırı ölçüldü (sınırı aşan deneme reddediliyor).
  > **Not (2026-12-10, M17-05 — Q75 → (c) ertelendi, kullanıcı kararı).** Çalışan kodunun tekil anahtarı yoktur; bu kriterin **kod
  > yarısı bir kod anahtarı doğana dek boştur** (yalnız e-posta, K-24'ün 23505'i, uygulanır). Kod anahtarı M17-06'da ya da Faz F'de
  > (Q79) doğarsa bu yarı o kartta aynı üç parçayla (tek tip cevap, değersiz audit, aktör başına oran) kurulur.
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
- **Boş dizi tuzağı taraması:** kapsam yüklemi boş diziyi "süzgeç yok" sayan kalıpları içermiyor (`cardinality(…) = 0 OR`,
  `<> ALL` ve benzeri); tarama testi bunları kırmızı sayıyor. Boş kapsam her zaman boş sonuç demektir.
- **Down kemeri:** bu kartın migration'ının `Down`'ı, durumdan ve `unlinked_at`'ten bağımsız herhangi bir `locations` kipli satır
  varken reddeder (yüklem yalnız `scope_mode = 'locations'`; migration sahibiyle koşar, `tappa_app` yüklemi değildir). Bu bir **kemerdir, kontrol değil**: `Down` yalnız varsayılanı `all`'a döndürür, mevcut satırları değiştirmez;
  sızıntının kaynağı kapsamı bilmeyen eski binary'dir. Kontrol M17-11'in binary geri alma ön koşuludur.

**D testleri.** —

**Tuzaklar.**
- **Bir okuyucunun ikinci kopyası.** Rapor ve anomali okuyucuları `internal/domain/ledger`'dadır. Kapsam bir parametre olarak
  girer; ikinci bir okuyucu yazılmaz (`roster.go`'nun *"second representation"* gerekçesi).
- **Holding.** Eş personelin işverendeki satırları `site_*` sütunlarıyla işverende durur (ADR 0027 §9). Kapsam **işverenin** kendi
  lokasyonlarıyla çalışır; eş mekân kapsam dışıdır ve bir okuyucu daha gerektirmez.
- `Make owner` ve davetler: kapsamlı yönetici kimseyi sahip yapamaz. Yönetici davet edip edemeyeceği matristedir (öneri: hayır).
- Bu kart CLAUDE.md §5'i değiştirmez. §9'un GRP-1 cümlesini #22'nin cevabıyla (gizlenir) değiştirir; metni kart önerir, yazılan
  metin kullanıcının onayladığı metindir.

## M17-05 — Çalışan kartı şeması: istihdam ve kişisel alanlar, sözlükler, dönemli ödeme tipi

> **Devir notu (2026-12-10, M17-03 denetiminden).** Aktör işareti (`tappa.admin_actor`) M17-03'ün bıraktığı kip/kapsam
> tetikleyicisinin de girdisidir; M17-04 kapsamı güvenlik sınırı yapmadan önce o tetikleyici bu işaretle yazılır (M17-04'ün devir
> notu). İşaretin kuralı onu da kapsasın: `admin_users` ve `admin_user_scopes` yazmaları panel işlem sarmalayıcısında koşar.
> **Orkestratör kararı (2026-12-10): tetikleyicinin sahibi bu karttır** — işareti ve öz-kart tetikleyici kalıbını bu kart kurar ve
> M17-04'ten önce koşar. Kabul kriteri aşağıda (*"Kip/kapsam tetikleyicisi"*).

> **Kararlar (2026-12-10, M17-05 1. fazın ölçümünden sonra).**
> - **Q78 → (a), kullanıcı kararı:** dönemli ödeme tipinin çakışmazlığı `EXCLUDE USING gist (tenant_id WITH =, employee_id WITH =,
>   daterange(start_date, end_date, '[]') WITH &&)` (`employee_pay_periods_no_overlap`) ile; `btree_gist` migration'ın oluşturduğu ilk
>   eklenti (CLAUDE.md §1 bağımlılık ve §6 eklenti kuralı — kullanıcı bu cevapla onayladı). Ölçüm (1. faz, PG16): kısıt REPEATABLE
>   READ'de de iki eşzamanlı çakışan yazmanın ikincisini 23P01 ile reddeder; danışma kilitli bir tetikleyici REPEATABLE READ'de ikisini de
>   commit ettirir. `privCatalogAllowed`'a tek bilinçli satır (`extension btree_gist schema=public`; eklenti üyesi fonksiyonlar ve
>   operatörler katalog testlerinde ve yedek envanterlerinde zaten okunmaz). Down eklentiyi tablodan sonra düşürür. Yazıcı yine ad önekli
>   kişi başına danışma kilidi alır (`'pay-periods:'||tenant||':'||employee`, tap yolunun öneksiz anahtarı asla) ki hesapladığı bitişler
>   doğru olsun; garanti kısıttır; 23P01 adıyla `ErrPayPeriodOverlap`'tır, 500 değil.
> - **Q75 → (c) ertelenir, kullanıcı kararı:** M17-05'te çalışan kodu indeksi de sayacı da yok. M17-02'nin üretim sayısı yok (kullanıcı
>   kararı 2026-12-10: üretime erişim yok). Bugün kodu yalnız `/v1` yazar; (a) yeniden işe alımı kırar, (b) v1 sözleşmesinin kapalı hata
>   kodu listesini değiştirir ve üretim migration'ı tekrar varsa düşer. Yeniden açılış yeri: M17-06 (panel kodu yazmaya başlarsa) ve Faz F
>   (Q79), M17-02'nin sayısıyla. M17-04'ün #23 tek tip cevabının kod yarısı o zamana dek boştur (M17-04'e tarihli not).
> - **Kip/kapsam tetikleyicisinin `WHEN` genişletmesi → evet, orkestratör kararı:** `admin_users` kolu `WHEN ((OLD.scope_mode =
>   'locations' AND NEW.scope_mode = 'all') OR (OLD.role <> 'owner' AND NEW.role = 'owner'))`, aynı iki koşulla. Ölçüm (1. faz): `role`'ü
>   UPDATE ile yazan tek yol `SetAdminMemberRole` (`Memberships.Change`, sahip aktör, hedef aktör değil); hiçbir `op_*` ve `identity_*`
>   `UPDATE (role)` taşımaz; hiçbir migration rol yazmaz. Genişletme iki adlandırılmış kalan sınırı da kapatır (`all` kipli yöneticinin
>   kendi rol yazması; aktörü ve hedefi birlikte yükselten tek ifade — aktörün satırı `NEW.id` koşuluyla reddedilir).
>
> **Uygulama (2026-12-10).** Migration'lar **00123–00126** (ölçüm: bütün yerel ve uzak dallarda son dosya 00122; M16 Faz H
> **00118–00121**'i kullanıyor — `00121` `m16-55-business-deletion`'da). **Yeniden numaralandırma kaydı:** depo goose'u
> `-allow-missing` olmadan koşar; M17 Faz A M16 Faz H'den önce `main`'e girerse Faz H'nin 00118–00121'i sonradan uygulanamaz → birleştirme
> anında dosyalar yeniden numaralanır (M17-03'ün kart düzeltmesiyle aynı kısıt).
> - `00123_add_the_employee_card_tables.sql`: `btree_gist`, `positions`, `company_labels`, `employment_type_labels`,
>   `employee_personal_details`, `employee_pay_periods` (RLS beşlisi; dar GRANT'lar; kişisel tabloda iki ops rolüne ayrı ayrı `DO` bloğu;
>   son kontrol `tappa_app`'in, PUBLIC'in, ürünün dört rolünün ve iki ops rolünün erişimini ölçer). Down satır varken reddeder.
> - `00124_add_the_employee_card_columns.sql`: `employees`'e dokuz sütun, CHECK ve FK'ler `NOT VALID`, ilk ifade `lock_timeout`. Down dolu
>   değer varken reddeder. `00125_validate_the_employee_card_columns.sql`: sekiz `VALIDATE`; Down `NOT VALID` hâline döner.
> - `00126_bind_scope_widening_to_the_actor.sql`: iki INVOKER kol (`admin_users_widening_needs_an_owner`, `admin_user_scopes_need_an_owner`).
> - **Aktör işareti:** `internal/adminauth/actor.go` — `Actor` (dışa açık alanı ve kurucusu yok; yalnız `Verify` `Resolved.Actor()`'a
>   koyar) ve tek yardımcı `Actor.Mark` (`set_config('tappa.admin_actor', $2::text, true)`, yalnız işlemin tenant bağlamı aktörün işletmesiyse
>   yazar). `Memberships.Change` ve `Scopes.Set` artık `(ctx, actor Actor, memberID, …)` alır ve işareti işlemin ilk ifadesi olarak kurar
>   (handler `id.Admin.Actor()` verir); kart yazmaları (`internal/domain/tenant`) tüketici tarafında `CardActor` arayüzünü alır ve aynı
>   şekilde işaretler. `/v1` yazma koşucusu (`internal/apikey/writes.go`) `set_config('tappa.admin_actor_source', 'api', true)` kurar.
>   Redline **R5d** (`scripts/redline-check.sh`) kuralı R5c'nin kapsamında uygular; iki istisnası (`db/migrations/` yalnız okur, `_test.go`)
>   pin testinde birer vakadır (`TestRedline_R5d_TheActorMarkerIsTheOneHelpers`). `tappa.admin_actor_source` `R5B_SET_CONFIG`'e gerekçesiyle
>   eklendi. Seed ne işareti ne aktörü kullanır (admin satırı yalnız INSERT eder; kol UPDATE'tir): üçüncü istisna gerekmedi — M17-49'un
>   yazar listesi seed bir kart alanı yazarsa yeniden bakar.
> - **Bakım yolu, sayılmış:** testlerde `adminScopeSetAsideSQL` ve `scope_db_test.go`'nun temizliği `session_replication_role = replica`
>   (yalnız o iki ifade); `internal/db/adminscope_test.go`'daki ürün yazmaları (`asSetMode`/`asInsert`/`asDelete`) ve ham kapsam satırı
>   fikstürleri işaret + tenant ayarıyla; `adminscope_test.go`'daki dal yöneticisi yükseltmesi (`follows_role` sınanıyor) işaret + tenant
>   ayarıyla, sahip aktörle; `group_db_test.go`'nun ve `membership_db_test.go`'nun sahipliğe geri döndürmesi replica ile (`follows_role`
>   sınanmıyor); `00122`'nin Down testleri önce `00126`'nın Down'ını koşar (kolun `WHEN`'i `scope_mode`'a bağlı). Elle yol
>   `deploy/README.md`'de (*"M17-05 — çalışan kartı (00123–00126)"*). İki paket dışı test (`internal/apikey/creator_db_test.go`,
>   `internal/handler/apikeys_db_test.go`) üyelik yazmalarını panel yolunun kendi sqlc ifadeleriyle (`SetAdminMemberRole`,
>   `SetAdminMemberStatus`) yapar, yükseltmede sahip işaretiyle: doğrulanmış oturumları yok, konuları API anahtarıdır. T174'ün uçtan uca
>   iğnesi (panel düğmesiyle devre dışı bırakılan sahibin anahtarı çalışmaya devam eder) gerçek oturum ve basışla
>   `internal/handler/adminmembers_db_test.go`'dadır (`TestAdminMembersDB_ADisabledOwnersAPIKeyKeepsWorking`).
>
> **Denetim turu 1 (2026-12-10) — kartın metninden ayrılan ve taşınan yerler.**
> - **İşaret üç yolda kurulur, "her panel yazmasında" değil.** Kabul kriteri *"Panel işlem sarmalayıcısı her yazma işleminde aktörü …
>   kurar"* der. Uygulamada tek bir panel işlem sarmalayıcısı yoktur (panel yazmaları her domain paketinin kendi `WithTenant` çağrısında
>   koşar) ve işareti bugün yalnız `00126`'nın iki kolu okur. İşaret bu yüzden onu okuyan ya da okuyacak yazmaların yolunda kurulur:
>   `Memberships.Change` ve `Scopes.Set` (kolların konusu) ve kart yazmaları (`Staff.withCard` — M17-49'un öz-kart kemerinin konusu).
>   Panelin başka hiçbir yazması işaret kurmaz; onu okuyan bir tetikleyici doğduğunda yazarları önce sayılır ve işaretlenir. Korunan
>   sütunların bugün işaretsiz kalan yazarı adıyla M17-49'un tarihli notundadır (kişinin gün dönümü).
> - **Ad normalizasyonu (HR-REF §1.2.1 (3)) M17-06'ya taşındı.** Kuralı yalnız panelin İK formlarına uygulanır (yukarıdaki kapsam
>   cümlesi) ve bu kartın formu yoktur; `/v1` yazmaları Faz F'ye kadar değişmez. M17-06'ya tarihli not.
> - **Denetimin düzeltmeleri:** kişisel tablonun pozitif izin listesi paket içi çağıranları da kapatır (`/v1` okuyucuları —
>   `apiread.go`, `staffapi.go`, `punchfeed.go`, `venueapi.go`, `apibusiness.go` — yasak listede); `PersonalDetails`'in `LogValue`'su ve
>   `MarshalJSON`'u yalnız dolu alanların **adlarını** basar (üretimin log'u JSON'dur — `slog`'un JSON işleyicisi ve `json.Marshal`
>   `String`'i okumaz); geçersiz UTF-8 alanı adlandırarak reddedilir (Postgres 22021'in mesajı baytları taşırdı); `hire_date` 1900–9999
>   aralığında; 22003 sütunları adlandırır; R5d satır değil geçiş sayar ve migration yorumlarını okumaz (bir fonksiyonun `SET
>   tappa.admin_actor` cümlesi ve `SET LOCAL` reddedilir); `00126`'nın Up'ı işareti ya da kaynağını adlandıran bir rol ya da veritabanı
>   varsayılanını (`ALTER ROLE` / `ALTER DATABASE … SET`) reddeder — böyle bir varsayılan kolu fail-open yapardı
>   (`TestScopeArms00126_TheUpRefusesAStandingMarker`); `Actor{` bileşik literali yalnız `Verify`'da, `markActorSQL` yalnız `Mark`'ta
>   (`internal/adminauth/actor_shape_test.go`); `/v1` kaynak işaretinin davranış testi
>   (`TestWrites_EveryWriteNamesItsSourceForItsTransactionAlone`).
> - **Denetim turu 2 (2026-12-10):** R5d migration satırını yorumuyla birlikte okur (`--`'dan kesmek bir dizenin içindeki `--`'da
>   kesiyordu; bir migration yorumu aktörü yalnız okuma biçiminde anar); yeni **R5e**: ürün kodunda (R5c'nin kapsamı, migration'lar ve
>   `_test.go` hariç) her `set_config(` adını tek bir düz dize sabitiyle ve kapalı listeden alır (`R5E_SET_CONFIG`; parçalardan kurulan ad
>   R5c'ye ve R5d'ye görünmüyordu); izin listesi taraması her `PersonalDetails`/`SetPersonalDetails` seçimini okur (yöntem değeri dahil);
>   aktör şekli taraması `markActorSQL`'in değerini alan bir sabiti, alan alan kurulan, adresinden yazılan ve ikiz yapıdan dönüştürülen
>   `Actor`'ı yakalar.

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
- `db/migrations/<yeni>` (kip/kapsam tetikleyicisi — orkestratör kararı 2026-12-10)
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
- **Öz-kart alanları (ADR 0037 kalıbı).** Bağlı yönetici kendi çalışan satırında şu alanları yazamaz: `fixed_hours`,
  `standard_hours_per_day`, ödeme tipi dönemleri, istihdam tipi, kayıt durumu, `hire_date`, `termination_date`,
  `employees.day_cutoff`.
  - `standard_hours_per_day` listeye **kullanıcı kararıyla (2026-12-12)** M17-49'da eklendi: `fixed_hours` 0 iken izin gününün
    değeri (`workweek.Contract.LeaveDayMinutes`) ona düşer. `default_pay_type` listede değildir.
  - `hire_date` ve `termination_date` da listededir: istihdam penceresi kısmi haftayı, kısmi hafta "kesinti yok"u, o da fazla
    mesaiyi belirler.
  - Bu kart alanları ve **aktör işaretini** kurar.
    - Panel işlem sarmalayıcısı her yazma işleminde aktörü `set_config('tappa.admin_actor', …, true)` ile işlem yerel kurar.
      Emsal `00097`'nin `tappa.plan_changed_by`'ı (`:44-48`, `:171`; *"attribution, not authentication"*).
    - API ve migration açık bir işaret kurar (ör. `tappa.admin_actor_source`). İşaret yalnız `/v1` yazma koşucusunda ve
      migration'larda kurulur.
    - Okuma `NULLIF(current_setting(…, true), '')` iledir (CLAUDE.md §6).
    - Yeni GUC adları için R5c benzeri bir redline kuralı: `tappa.admin_actor` Go kaynağında yalnız `set_config(…, true)` içinde
      ve tek bir Go yardımcısında geçer; `tappa.admin_actor_source` yalnız `/v1` koşucusunda ve `db/migrations/`'ta geçer. R5b
      yalnız migration'lara baktığı için (`scripts/redline-check.sh:1385`, `R5B_SET_CONFIG`) yeni kural Go kaynağını da tarar.
      Migration'ın kuracağı ad `R5B_SET_CONFIG` listesine gerekçesiyle eklenir.
      **Sıkılaştırma (2026-12-10, M17-03 üçüncü denetim turu):**
      - **Kapsam R5c'nin bütün kapsamıdır** (`R5C_SCOPE`: `SRC` — `db/queries` dahil — ve kök `Makefile`), yalnız Go değil; desen
        R5c'ninki gibi biçime değil ada bakar (harf duyarsız; tırnaklı ve boşluklu yazılış). Bir sqlc ifadesi işareti kuramaz.
      - **Üçüncü argüman metinde `true` literalidir**, bağlama parametresi değil: kural `set_config('tappa.admin_actor', …, true)`
        metnini ister; `$n` olsaydı bir çağrı `false` geçip işareti oturum düzeyinde bırakabilir, havuzdaki bağlantıyı kirletirdi.
      - **Tek yardımcı doğrulanmış oturum öznesini alır** (`Verify`'dan geçmiş oturumun tipi), çıplak bir `uuid` değil: işareti
        kuran kod, oturumu doğrulanmamış bir kimliği aktör yapamaz.
    - **Kuralın istisnaları:** `db/migrations/`'taki tetikleyici gövdesi `tappa.admin_actor`'ı `current_setting` ile **okur**
      (yazmaz); `_test.go` dosyaları işareti ve aktörü kurabilir (fail-closed testleri bunu ister). Kural yalnız bu iki
      istisnayı tanır; ikisi de kuralın kendi testinde birer vakadır.
    - **Sandbox ve seed:** sandbox `/v1` yazma koşucusunda koşar ve işareti oradan alır, ayrı istisnası yoktur. Seed ya aktörü
      kullanır ya da üçüncü, adlandırılmış bir istisna olur (`test/fixtures/seed.sql`); seçim M17-49'un yazar listesiyle aynıdır.
  - **Kemer tetikleyicileri M17-49'dadır:** bağ orada doğar. Aktör de işaret de yoksa tetikleyici **reddeder** (fail-closed).
  - Sahip `self_decided` damgasıyla yazabilir. Tetikleyiciler sıcak tablo kuralına uyar; `employees`'te yalnız bağlı satırda ve bu
    sütunlar değiştiğinde koşar (`UPDATE OF …`, M17-49'un iki tetikleyicisi). Tap yolu `employees`'te yalnız `status` ve
    `activated_at`'i yazar (aktivasyon dokunuşu, `db/queries/invites.sql:251-253`); korunan sütunlara dokunmaz.
- **Kip/kapsam tetikleyicisi (orkestratör kararı 2026-12-10; M17-03'ün bıraktığı, M17-04'ün ön koşulu; M17-03 üçüncü denetim
  turunda düzeltildi).** Bu kart aktör işaretiyle birlikte **INVOKER** tetikleyici fonksiyonları yazar: sahibi `tappa_owner`,
  `SET search_path = pg_catalog, pg_temp`, `REVOKE ALL … FROM PUBLIC`, `EXECUTE` yalnız sahipte (T138 biçimi; `m11schema_test.go`
  matrisi ve `privCatalogAllowed`). Aktör `tappa.admin_actor`'dan okunur (`NULLIF(current_setting('tappa.admin_actor', true), '')`);
  işaret yoksa ya da boşsa tetikleyici reddeder (fail-closed).
  - **`admin_users` kolu:** `AFTER UPDATE ON admin_users FOR EACH ROW WHEN (OLD.scope_mode = 'locations' AND NEW.scope_mode =
    'all')` — **sütun listesi yok.** İki koşulla reddeder (ürün yazmasının yüklemindeki iki aktör koşulunun eşi,
    `internal/db/adminscope.go`): aktör `resolve_admin_owners_by_tenant(NEW.tenant_id)` kümesinde değilse **ya da `NEW.id` aktörse**
    (M17-03 dördüncü denetim turu).
    - *Neden ikinci koşul:* `AFTER` kolu sahip kümesini ifadeden **sonraki** durumdan okur. İşareti kendisi olan `locations`
      yöneticisi M kendini yükseltirse (`SET role = 'owner'`) `follows_role` `'all'` yazar, `WHEN` tutar ve çözümleyici M'yi artık
      aktif bir sahip olarak döndürür — ilk koşul tek başına geçerdi. İkinci koşul meşru bir yolu kırmaz: `OLD.scope_mode =
      'locations'` olan satır asla sahip değildir (`admin_users_owner_scope_is_all`), yani bir sahip kendi satırında bu kolu
      tetiklemez; aktörün kendi satırını da içeren çok satırlı bir ifade bütünüyle reddedilir.
    - *Kalan sınır (adlandırılmış):* sahip kümesi ifadeden sonra okunduğu için, aynı işlemde daha önce **ya da aynı ifadede** bu
      kolun görmediği bir yazmayla sahip olmuş bir aktör geçer — ör. `all` kipli bir merkez yöneticinin kendi rol yazması (`WHEN`
      tutmaz), ya da onun satırını `locations` kipli hedefin satırıyla birlikte yükselten tek bir ifade (aktörün satırında `WHEN`
      tutmaz; hedefin satırında çözümleyici aktörü ifadeden sonraki hâliyle sahip görür). Bu, rol
      yazmasının kendi kapısının işidir, bu tetikleyicinin değil: `SetAdminMemberRole`'ün (`db/queries/adminmembers.sql:51-60`) sahip
      yüklemi yoktur; bugün rol yükseltmesini yalnız `Memberships.Change`'in Go'daki sahip kontrolü
      (`internal/adminauth/membership.go:225-229`) korur.
    - *Seçenek — bu kart ölçer ve seçer (burada karar verilmedi):* `WHEN`'i `(OLD.scope_mode = 'locations' AND NEW.scope_mode =
      'all') OR (OLD.role <> 'owner' AND NEW.role = 'owner')` olarak genişletmek, aynı iki koşulla. Kimlik tanımcılarında
      `UPDATE (role)` yoktur (`00085:762-763`); ama `role` yazan her `op_*` yolu önce ölçülmelidir — işaretsiz bir operatör akışı
      reddedilirdi.
    - *Neden `AFTER` ve sütunsuz:* `UPDATE OF scope_mode` yalnız sütun ifadenin SET listesindeyse ateşler; bir `BEFORE`
      tetikleyicisinin `NEW`'e yaptığı değişiklik sayılmaz. 00122'nin `admin_users_scope_mode_follows_role`'ü `SET role = 'owner'`
      ifadesinde `NEW.scope_mode := 'all'` yazar, yani sütun listeli bir kol rol yolunu hiç görmezdi: `locations` yöneticisini
      sahip yapmak (kip `all` olur, kol susar) ve geri yönetici yapmak (`follows_role`'ün ELSE kolu `all`'u korur) kapsamı
      aklardı. `BEFORE` tetikleyicileri de ad sırasıyla koşar, `follows_role`'den önce koşan bir `BEFORE` kol `NEW`'in son hâlini
      görmezdi. `AFTER` satırın son hâlini görür, ad sırasından bağımsızdır; `WHEN` çözümleyiciyi kipi `locations` → `all`
      çevirmeyen her `admin_users` yazmasından (parola, durum, giriş izleri) ve kimlik tanımcılarının yazmalarından uzak tutar
      (onlarda koşul tutmaz; çözümleyicinin `EXECUTE`'u tanımcıda yoktur).
  - **`admin_user_scopes` kolu:** her `INSERT` satırında, aktör `resolve_admin_owners_by_tenant(NEW.tenant_id)` kümesinde değilse
    **ya da `NEW.created_by` aktör değilse** reddeder.
  - **Kapsamı dışında kalanlar:** kapsam satırı `DELETE`'i ve `all` → `locations` geçişi yalnız daraltır; onları yine yalnız
    yazmanın kendi yüklemi ve M17-03'ün kapalı liste taraması bağlar.
  - Kimlik tanımcısının canlandırma yolu (davet kabulü `00085`, `identity_relink_refused` `00072`; kipi `locations` yazar) ve M17-03'ün
    kip tetikleyicisinin (`admin_users_scope_mode_follows_role`) kolları dokunulmadan kalır.
  - **Bakım yolu (adlandırılır):** tetikleyiciler süper kullanıcı ve `tappa_owner` için de koşar. Kol yerine oturunca işaretsiz
    yazmalar reddedilir — ör. M17-04'ün ops çıkışı (*"o satırları `all` yapmak"*, Down'dan önce), testlerin `adminScopeSetAsideSQL`'i
    (`internal/db/adminscope_test.go`), `internal/adminauth/scope_db_test.go`'nun temizliğindeki ve `internal/db/adminscope_test.go`'daki
    ham `SET scope_mode = 'all'` yazmaları ve aynı dosyadaki ham `INSERT INTO admin_user_scopes` fikstürleri (kart açılırken yeniden
    sayılır). Bu kart her birinin yolunu yazar:
    - **elle koşulan blok ya da M17-05'in üstünde kalan, genişleten bir Down** (ör. M17-04'ün Down'ından önceki elle çıkış —
      o Down'ın kendisi satır yazmaz, `locations` satırı varken reddeder): `tappa_owner` aynı işlemde
      `ALTER TABLE … DISABLE TRIGGER <kol>` koşar, yazar, `ENABLE TRIGGER <kol>` ile geri açar ve commit'ten önce
      `pg_trigger.tgenabled = 'O'` değilse `RAISE` eder (`deploy/README.md`'ye adım, kendi `lock_timeout`'uyla). M17-05'in altındaki
      Down'lar goose'ta kol düşürüldükten sonra koşar; onlara yol gerekmez;
    - **testlerde DELETE + UPDATE** (`adminScopeSetAsideSQL`, temizlikteki `SET scope_mode = 'all'`): diğer testler gibi
      `SET LOCAL session_replication_role = replica` (`internal/db/activationrequests_test.go` emsali);
    - **testlerde kapsam satırı INSERT fikstürleri:** aktör işaretini **ve** `set_config('app.tenant_id', <tenant>, true)`'yu
      birlikte kurar (kuralın `_test.go` istisnası; `resolve_admin_owners_by_tenant` bağlamın tenant'ı dışında satır döndürmez,
      00081:108-110), `created_by` işaretteki oturum alabilen sahiptir — ya da fikstür işaretle `tappa_app` olarak koşar. `replica` burada işe
      yaramaz: nesil tetikleyicisini de kapatır ve `scope_gen` `NOT NULL`, varsayılansızdır, yani INSERT düşer.
  - **Testler** (gerçek Postgres, `tappa_app` olarak):
    - her kol için ret (işaretsiz, boş işaret, yönetici aktör) ve olumlu kontrol (sahip aktör);
    - **rol yolu:** `locations` kipli bir yöneticinin yalnız rol yazmasıyla (`SET role = 'owner'`) yükseltilmesi işaretsiz ve
      yönetici işaretiyle reddediliyor, sahip işaretiyle geçiyor;
    - **öz-yükseltme:** `locations` kipli yönetici M kendi işaretiyle kendini yükseltemiyor; aktör M de `locations` kipindeyken aktörü
      ve hedefi birlikte yükselten tek bir ifade reddediliyor (`all` kipli aktör kalan sınırdır, yukarıda); `NEW.id` koşulunu kaldıran mutasyon testi kırmızıya döndürüyor;
    - **aklama dizisi:** yükselt-sonra-indir (`role = 'owner'`, ardından `role = 'manager'`) sahip olmayan bir işaretle ilk adımda
      reddediliyor; satır `locations` kipinde kalıyor;
    - `created_by` aktörden farklı bir kapsam satırı sahip işaretiyle bile reddediliyor;
    - tanımcı, davet, yeniden bağlama ve kayıt yollarının ve sıradan `admin_users` yazmalarının (parola, durum) etkilenmediği;
    - **her kol ve her koşul için bir mutasyon** (kolu ya da koşulu kaldırmak testi kırmızıya döndürür; `AFTER` yerine
      `BEFORE UPDATE OF scope_mode` yazmak rol yolu testini kırmızıya döndürür).
  - Tetikleyici yerinde ve testliyken M17-03'ün kapalı liste taraması (`TestAdminScope_EveryStatementNamingTheScopeIsListed`) kalır;
    iki genişletme yolunda tek koruma olmaktan çıkar. İşaret bir atıftır, kimlik doğrulama değil (00097 emsali): işareti kendisi
    kurabilen bir rol bir sahibin id'sini yazabilir (Q84).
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

> **Devir notu (2026-12-14, M17-04'ten).** Kartın ve dizinin her okuması isteğin görünümünü (`permission.View`, handler'da
> `viewOrUnavailable`) sorgunun içinde, `LIMIT`'ten önce taşır; yüklem üç kanonik biçimden biridir ve yeni ifade
> `internal/db/scopefilter_test.go`'nun `scopedStatements` listesine bilinçli eklenir. Yeni rotalar envantere yazılır (kart okuması
> kapsamlı, düzenleme sınıf 1). Çalışan kodu için bir tekil anahtar doğarsa çakışması M17-04'ün üç parçasıyla kurulur (tek tip cümle,
> değersiz `employee.unique_key_collision` satırı — alan adı `external_ref` —, aktör başına bütçe `collisions`).

> **Not (2026-12-10, M17-05 — Q75 burada yeniden açılır).** Çalışan kodunun tekilliği ve otomatik üretimi (Q75) M17-05'te **ertelendi**
> (kullanıcı kararı 2026-12-10, (c)): indeks de sayaç da yok, kodu bugün yalnız `/v1` yazar. Bu kart panelde kodu yazdıran bir alan ya da
> sayaç getirirse Q75 **önce** yeniden sorulur, M17-02'nin üretim sayısıyla (işletme içi tekrar ve NULL sayısı); (a) tekillik yeniden işe
> alımı kırar (ADR 0010/K-25 — eski satır kodu tutar), (b) kısmi tekillik `/v1` sözleşmesinin kapalı hata kodu listesini değiştirir.
> Kişisel alanların okuma ve yazma girişi `Staff.PersonalDetails` / `Staff.SetPersonalDetails`'tır; kart handler'ı pozitif izin
> listesinde (`internal/domain/tenant/personaldetails_scan_test.go`, `personalPlaces`) adıyla ayrılmış yerdedir — yazıldığında dosyası
> ve fonksiyonu oraya yazılır. Dizinin doğum günü sayacı da aynı listede ayrılmıştır (değer değil yalnız sayı).
>
> **Not (2026-12-10, M17-05 denetim turu 1).**
> - **Ad normalizasyonu (HR-REF §1.2.1 (3)) bu karttadır** — M17-05'ten taşındı: M17-05'in formu yoktu ve kural yalnız panelin İK
>   formlarına uygulanır. `/v1` yazmaları Faz F'ye kadar değişmez (v1 sözleşmesi); normalizasyon panelin ekleme ve düzenleme formlarının
>   sınırında (handler) ya da kart yazmasının domain'inde yapılır, `/v1`'in `Staff.PutEmployeeTx`'ine dokunmadan, ve iki yolun farkı testle sabitlenir.
> - **Kart handler'ı bağlandığında** handler paketinde `var _ tenant.CardActor = adminauth.Actor{}` yazılır: `CardActor` tüketici
>   tarafındadır (`internal/domain/tenant/employeecard.go`) ve `tenant` `adminauth`'u import edemez; derleme zamanı iddiası iki tipin
>   ayrışmasını yakalar. Bugün `adminauth.Actor`'ı `CardActor` yapan tek ürün tipi olarak ad taraması tutar
>   (`internal/adminauth/actor_shape_test.go`).

- **Bağımlılık:** M17-04, M17-05, M17-07 (arşiv düğmeleri), M17-08 (birim geçmişi paneli). #3, #22 ve #23 cevaplandı
  (2026-12-09); kullanıcı kapısı yok.
- **Kırmızı çizgi:** §4.5 (kapsam), §7 (kişisel veri ekranda yalnız yetkiliye)
- **Araç:** yapıcı · skill `tappa-brand` · **Mercek: iki**
- **Commit:** `feat(panel): show and edit the employee card`

**Amaç.** Kişi kartını, düzenleme ve ekleme formlarını ve dizini panelde kurmak. Şube yöneticisinin kısıtlı ekleme formu da
buna dahildir.

**Kapsam.**
- **Kart sayfası** (HR-REF §1.3.2):
  - başlık (ad, durum rozeti, `kod · şirket · pozisyon`);
  - kişisel bilgiler;
  - istihdam bilgileri (işten çıkış tarihi arşivliyse; işten çıkış tarihi dahil son çalışma günüdür, etiket *son çalışma günü* —
    M17-07'nin devir notu, 2026-12-11);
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
  - bağlı yönetici kendi kartında `fixed_hours`, standart gün saati (`standard_hours_per_day`, kullanıcı kararı 2026-12-12),
    ödeme tipi, istihdam tipi, kayıt durumu, işe giriş ve çıkış tarihi ve kendi iş günü kesimi alanlarını düzenleyemiyor. Form alanları salt okunur, POST reddediliyor; M17-49'un tetikleyicisi ikinci katman.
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

> **Kart düzeltmesi (2026-12-19, M17-06 yapıcısı — orkestratör kararları).**
> 1. **Çalışan kodu (Q75) yalnız gösterilir.** Kartın başlığı `kod · şirket · pozisyon` satırında kodu okur; panelde kodu yazan alan da
>    sayaç da yoktur, bu yüzden Q75 yeniden açılmadı (kodu bugün de yalnız `/v1` yazar).
> 2. **Arşiv ve arşivden çıkarma kartta kendi işini yapmaz; M17-07'nin akışlarına gider.** Karar **tek bir dikiş** bileşenindedir
>    (handler'da `cardArchive`, şablonda `cardArchiveControls`): kayıttaki kişiye *Archive* — People kartının pasifleştirme onayı
>    (`confirm=deactivate`, M17-07'nin son çalışma günü alanıyla); arşivli kişiye *Bring them back* — M17-07'nin onay kapısı
>    (`confirm=unarchive`); `external_ref`'li arşivli satıra hiçbiri (onu entegrasyonu geri getirir); şube yöneticisine hiçbiri (sınıf 1).
>    Arşivli kartta istihdam panelinde *Last working day* durur. Handler ve onay kapısı M17-07'nindir, kopyalanmadı
>    (`TestEmployeeCard_TheArchiveSeamIsOneComponent`).
> 3. **Kimlik kartı ve pasaport numarası şube yöneticisine gizlidir.** Kaynağın şube detay modalı belirsiz bir *"ID"* satırı listeler ve
>    pasaportu hiç listelemez; ikisi de gizlendi (kart sayfası `cardPersonalLines`, şube görünümünde iki satır yok). Şube yöneticisi
>    düzenleme sayfasını hiç açmaz (sınıf 1).
> 4. **Golden'lar:** değişen golden yok. Kart servisi isteğe bağlı bir panel seçeneğidir (`handler.EmployeeCard`); golden'ların fake'leri
>    onu bağlamaz, bu yüzden People sayfası bayt bayt aynıdır. Bağlı hali yeni testler sabitler (`internal/handler/employeecard_test.go`).
>    Tap, sonuç ve aktivasyon ekranlarına dokunulmadı.
>
> **Kart düzeltmesi (2026-12-19, M17-06 yapıcısı — adlandırılmış bedeller).**
> - **Ad normalizasyonu her sözcüğü ve tireden sonraki her parçayı büyük harfle başlatır** (`panelNameCase`, yalnız panelin ekleme ve
>   yeniden adlandırma yolu; `/v1` adı gönderildiği gibi saklar — `TestPanelName_IsNormalisedAndTheAPIsIsNot`). Tek ad alanı vardır,
>   soyad kuralı yoktur: *"McDonald"* → *"Mcdonald"* olur; büyük harfli soyad biçimi yoktur.
> - **Dizinin ödeme tipi süzgeci** yürürlükteki tipi veritabanının `current_date`'iyle (UTC) okur; işletme dilimiyle gün dönümü arasında
>   birkaç saat önceki günün tipi okunabilir.
> - **Durum süzgecinin *Active* / *Archived*'ı yaşam döngüsüne eşlenir:** arşivli = `deactivated`; *Invited* ayrı kalır.
> - **Listenin sütunları değişmedi;** dizin süzgeçleri, sayaç kartları ve satırdaki *Open card* düğmesi eklendi.
> - **Kayıt durumunun *probation*'da gizlenmesi** CSS `:has()` kuralıdır; desteklemeyen tarayıcıda alan görünür kalır, sunucu yine temizler
>   (`TestEmployeeCard_TheProbationCrossRuleIsTheServers`).
> - **`employeecardpersonal.go`'nun üst düzey bildirimleri** (`<top>`) kişisel alan izin listesindedir (`personalPlaces`): sözcük
>   tabloları ve arayüz orada.
> - **Kendi kartında koruma:** form alanları salt okunur, handler 403 verir; domain ayrıca reddetmez — reddi 00132'nin kemeri yapar ve
>   domain onu `ErrOwnCardField` olarak adlandırır (PostgreSQL 42501 zincirde kalır; M17-49'un kemer testi bunu ister). Sahibin kendi
>   korumalı değişikliği iz satırında `self_decided` taşır.
> - **Doğum günü sayacı** işletme diliminde bugünden itibaren 7 gündür; artık yılı olmayan yılda 29 Şubat doğumluları 28 Şubat'ta sayılır.
>   Sayı döner, değer dönmez.
> - **Şube yöneticisinin ekleme formu** pozisyon (ya da rol), cinsiyet, doğum tarihi, cep telefonu, e-posta ve işe giriş tarihini zorunlu
>   tutar (`ErrBranchAddField`, alan adıyla); ilk birim satırı işe giriş haftasının Pazartesi'sinden başlar.

> **Kart düzeltmesi (2026-12-19, M17-06 tur 2 — denetim bulguları; kullanıcının "önerilen seçenek" yetkisiyle orkestratör kararları).**
> - **Birim geçmişi ve son etkinlikler görünümü sorgunun içinde taşır.** `ListEmployeeUnitHistory` tüm zaman çizelgesini döndürür ama
>   görünümün göstermediği şubenin satırını **maskeler** (kanonik PLACE yüklemiyle `in_view` false, şube ve departman adı boş); ekran onu
>   *"Another branch"* ve yalnız tarihiyle çizer. `ListEmployeeCardActivity` satırları yalnız kişi görünümdeyken okur (ev şubesi
>   üzerinden EXISTS). Akışın yazdırdığı detay şube, departman ya da kişi adı taşımaz (tip ve tarih, saat, alan **adları**). İkisi
>   `scopedStatements`'ta; etkinlik K-14 okuyucu listesinde. `ListEmployeePayPeriods` M17-05'in ifadesidir ve yazarıyla paylaşılır:
>   **sıra korumalı** olarak adlandırıldı — `Staff.Card`'da yalnız `GetEmployeeCardInView` cevap verdikten sonra, aynı işlemde
>   okunur; çağıranlar kapalı listedir ve hiçbir handler `Staff.PayPeriods`'u çağırmaz (`TestCardReads_TheOrderProtectedReadsFollowTheViewRead`).
> - **`default_pay_type`'ın anlamı geri alındı (M17-05'teki gibi):** yalnız yeni dönem kaydının varsayılanıdır. Dizinin ödeme tipi
>   süzgeci ona düşmez — dönemi olmayan kişi hiçbir ödeme tipiyle eşleşmez. Kart *"No pay type period yet."* der ve varsayılanı
>   *"Default for new periods"* olarak gösterir; *"the default pay type applies"* cümlesi kalktı.
> - **İş günü başlangıcı kartta salt okunur durur:** kişinin etkin kesimi ve kaynağı (`DayCutoffs.Person`, People kartının bloğunun
>   okuduğu değer); değiştirme People kartındaki mevcut iş günü bloğunda kalır, kart oraya bağlantı verir (yalnız değiştirebilene).
>   Bağlı yöneticinin kendi kesim değişikliğini 00132'nin kemeri reddeder; domain onu `ownCardBelt` ile `ErrOwnCardField` diye adlandırır,
>   blok 500 yerine *"own-card"* cümlesini gösterir (`TestBusinessDay_ALinkedManagersOwnCutoffIsRefusedWithASentence`).
> - **Bayat form yalnız değiştirdiğini yazar.** İstihdam formu çizildiği değerleri (`was_*`) taşır; `UpdateEmployment` yalnız
>   gönderilenle çizilen arasında farklı olan alanları, kilit altındaki satırın üstüne uygular — sayfa çizildikten sonra başka bir
>   yazarın değiştirdiği alan (ör. B'nin pozisyonu) korunur (`TestCardDB_TheFormWritesOnlyWhatItChanged`). Kişisel formda
>   gönderilmeyen alan temizlenmez; işaret kutusu gizli bir *"off"* ile gönderilir.
> - **Sözlük 500'ü aşarsa** kartın kendi pozisyonu ve şirket etiketi seçenekler arasında kartın kendi adıyla durur; kaydet sessizce NULL
>   göndermez.
> - **Ekleme izi** kartın eklemede kurduğu alanların **adlarını** taşır (`card_fields`: işe giriş, pozisyon, istihdam tipi, kişisel
>   alan adları); değer asla.
> - **Arama kapsamı (kaynaktan sapma):** ad, çalışan kodu, rol ve **pozisyon sözlüğünün adı** aranır (pozisyon bu turda eklendi).
>   **E-posta aranmaz:** arama terimi GET ile URL'de taşınır; bir e-posta adresi URL'de tarayıcı geçmişine ve vekil sunucu loglarına
>   düşer (§7, ADR 0022 §10 — e-posta loglanmaz). Adlandırılmış bedel.
> - **Bağlı golden:** kart servisi bağlı People sayfası (süzgeçler, sayaç kartları, *Open card*) sahip için `testdata/m1706/`'da tutulur.
>   Golden'lar CI'da üretilir (yerelde test koşulmaz): dosya yoksa test sayfayı gzip+base64 tek satır basar ve düşer; dosya o satırdan
>   yazılıp görünür bir değişiklikle commit edilir. `testdata/m1704/`'ün bağlanmamış golden'ları değişmedi.

> **Kart düzeltmesi (2026-12-20, M17-06 tur 3 — üçüncü göz ve güvenlik bulguları).**
> - **Kartın iş günü satırı kartın kendi işleminde okunur:** `Staff.Card`, görünüm içi okumadan sonra aynı işlemde `personCutoffTx`'i
>   (DayCutoffs.Person'ın gövdesi) çağırır ve `Card.BusinessDay`'i doldurur; kart sayfası `DayCutoffs.Person`'ı çağırmaz. Sıra korumalı
>   okuyucuların adlı listesi ikiye çıktı (`ListEmployeePayPeriods`, `personCutoffTx`), her biri çağrıldığı yerlerle
>   (`TestCardReads_TheOrderProtectedReadsFollowTheViewRead`). People kartının bloğunun `DayCutoffs.Person` okuması M17-04'ün handler
>   sırasıdır (görünüm içi `Staff.Person`'dan sonra) ve listede adıyla durur.
> - **Kişisel form da yalnız değiştirdiğini yazar:** form çizildiği değerleri (`was_*`, on bir alan) taşır; `UpdatePersonalDetails`
>   yalnız gönderilenle çizilen arasında farklı olan alanları kilit altındaki satırın üstüne uygular
>   (`TestCardDB_ThePersonalFormWritesOnlyWhatItChanged`). Gizli alanlar düzenleme sayfasının zaten gösterdiği değerleri tekrarlar
>   (yalnız merkez; şube yöneticisi kişisel formu almaz); log'a ya da ize değer gitmez. `UpdatePersonalDetails` ve ortak yazar
>   `writePersonal` K6 izin listesine adıyla eklendi.
> - **Öz-kart reddi her yazarda adıyla ölçülür:** `ownCardRefused` 42501'in yanında `ErrOwnCardField`'i de ister (`ownCardBelt` düşerse
>   dört yazarın dördü de kırmızı, kişinin kesimi dahil). Birim geçmişinin maskesi departman adını da ölçer (görünüm dışında boş,
>   merkezde dolu).

## M17-07 — Arşiv ve arşivden çıkarma (ADR 0010 değişikliği)

> **Devir notu (2026-12-14, M17-04'ten).** Arşivden çıkarma bir **sınıf 1** yazmadır (sahip ya da merkez). Rotası
> `internal/handler/scope.go`'nun `routeScopes`'unda `scopeHeadOffice` olarak yazılır; yazılmazsa herkese 500'dür ve
> `TestRouteInventory_EveryPanelRouteIsInExactlyOneClass` kırmızıdır. Kartın *"arşivden çıkarma testi"* (M17-04'ün kabul kriterinden
> devredilen) şube yöneticisinin kendi şubesindeki kişide de 403 aldığını ve sahip/merkezde geçtiğini gösterir
> (`TestScopeGate_EveryHeadOfficeWriteRefusesABranchManagerOnItsOwnBranch` rotayı envanterden kendiliğinden yürür).

> **Devir notu (2026-12-11, M17-09 denetiminden).** `termination_date` dahil son çalışma günüdür (HR-REF §1.2.3'ün predikatı ancak
> böyle okununca *"dönemde en az bir gün istihdamda"* olur). Bu kartın yazarı `termination_date ≥ hire_date`'i doğrular: ters bir
> pencerede `workweek.Employment.Employed` hiçbir gün görmez ama belgenin birebir predikatı `InPayroll` arşivlenmiş kişiyi bordroya
> dahil eder (ölçüldü: giriş 09-10, çıkış 09-09, Eylül → dahil); 00124'te bu CHECK yoktur. M17-06'nın formu alanı *"son çalışma günü"*
> diye adlandırır.

> **Kart düzeltmesi (2026-12-15, yapıcı; orkestratör kararları).** Karttan sapan ya da kartın açık bıraktığı yerler, kararlar ve ölçümler.
> Migration'lar **`00137_archive_dates_the_leaving.sql`**, **`00138_bill_a_returned_person_over_their_first_period.sql`** (madde 8),
> **`00139_mark_a_returned_person_for_good.sql`**, **`00140_show_the_operator_every_returned_person.sql`** (madde 8a) ve
> **`00141_a_return_from_the_archive_carries_the_mark.sql`** (madde 8b).
> Ayrıntı ADR 0010'un ve ADR 0052'nin M17-07 notlarında.
> 1. **Tuzaklar / `UPDATE OF` → seçenek 1** (orkestratör kararı). Güvenlik ağı (`employees_archive_safety_net`, `BEFORE UPDATE OF
>    status`, `WHEN` yalnız `deactivated`'ın iki geçişi) bağlı satırda 00132'nin aktör kuralını aynı işlemde uygular; aktivasyon
>    (`invited → active`) girmez. Öz-deaktivasyon ve öz-arşivden-çıkarma doğrudan ifadeyle denendi
>    (`TestArchiveSafetyNet00137_ASelfDeactivationByDirectStatementIsRefused`, `_TheCheckIsFailClosedOnALinkedRow`). Bunun bir sonucu:
>    işaretsiz bağlı deaktivasyon artık 00137'de reddedilir. `TestOwnCardBelt00132_AnUnlinkedRowAndTheTapPathNeverEnterIt` bunu söyler;
>    ürün yazarları (`staff.go` ve `/v1`'in `staffapi.go`'su) zaten işaretlidir.
> 2. **Çıkış `invited`'a zorlanır** (23514, `employees_unarchive_returns_to_invited`). Kartın *"başka bir yol `deactivated`'ı bugün terk
>    etmez"* cümlesi böylece DB'de bir kural olur. `staffdeletion_db_test.go`'nun yeniden etkinleştirmesi iki ifadeye bölündü
>    (`invited`, sonra `active`).
> 3. **Ölçüm — kuyruk (madde 7).** `invite_requests` işçisi kod basmadan önce yalnız kişinin durumuna bakar, yani silinmeyen istek arşivden
>    çıkarmadan sonra `invited` kişiye kod basardı. Karar (orkestratör): aynı iptal uygulanır; `DeleteInviteRequest` `:execrows` oldu ve
>    sayı izde (`invite_requests_removed`).
> 4. **Ölçüm — parola tabloları (madde 8).** `employee_passwords` / `employee_password_links` hiçbir migration'da yok (M16 Faz H `main`'de
>    değil). Karar (orkestratör): kart bunu not eder; M16-51'e *"M17-07'den devir"* satırı düştü. Bu yüzden *"eski parola giriş açmıyor"*
>    kabul kriteri M16-51'in işidir.
> 5. **Onay** deaktivasyonun sunucu kapısıdır, eylemi `confirmActionUnarchive`'dir. Envanterde `replayWritesAfterAnUndo` sınıfındadır;
>    yeniden basılan değer `not-archived` alır.
> 6. **#3b.** `external_ref` dolu satırda düğme yerine *"Your connected system manages this person. To bring them back, add them again
>    there."* çizilir; uyarı adımı değer basmaz; POST `unarchive-external-ref` alır. İki 23505 (`employees_tenant_email_key`,
>    `employees_tenant_external_ref_key`) **kısıt adıyla** tanınır (orkestratör kararı) ve birer cümle olur.
> 7. **Arşivin tarihi.** Panel formu *"Last working day"*: varsayılan ve tavan işletme diliminde bugündür; gelecek tarih ve işe girişten önceki
>    tarih reddedilir (devir notu). `SetEmployment` da var olan çıkış tarihinden sonraki işe girişi reddeder. Arşiv komutu
>    doğrulanmış aktörü taşır (`termination_date` korunan alandır).
> 8. **Faturalama damgaları korunur — kullanıcı kararı 2026-12-17 (seçenek 1).** İlk sürüm damgaları temizliyordu. Tam koşu (2026-12-15)
>    üç olgu testini kırdı: kişi çalıştığı dondurulmamış aylardan düşüyordu ve `/pricing`'in *"geçmiş ay değişmez"* olgusu çöküyordu.
>    Artık `UnarchiveEmployee` damgalara dokunmaz. **00138** yalnız `tappa_employee_is_billable`'ı değiştirir: *"geri gelen"* satır
>    (`deactivated_at` dolu; durum `invited`, ya da `activated_at` ile `active`) ilk dönemi üzerinden faturalanır; imza ya da yetki
>    değişmez. Olgu türetmesi (`pricing_facts_test.go`) tek bir sonraki tanıma izin verir: 00016'nın gövdesi artı bu genişleme. Kart,
>    geri gelen kişide *"Active since"* yazmaz.
>    **Kullanıcı kararı 2026-12-19 (güvenlik bulgusu D1, *"Operatöre görünsün"*):** geri gelen kişi uyuşmayan sayımından çıkarılmaz; kişi
>    panelin önizlemesinde ve kapanışında ve `op_read_tenant_billing`'de (00140'tan beri işaretle birlikte, madde 8a) `unstamped_employees`'te kalır.
>    Kaldıraç: sahip, personeli arşivle → arşivden çıkar ile faturalamadan çıkarabilir; operatör geri gelen her kişiyi T328'e dek `unstamped_employees`'te kalıcı olarak görür, ikinci bir arşivden sonra da. Ölçüm: `returned_db_test.go`'nun üç testi (kapanış kopyası dahil) ve
>    `TestOpReadTenantBilling_EveryMonthIsTheTenantsOwnFigure`.
> 8a. **Kalıcı işaret — kullanıcı kararı 2026-12-19 (güvenlik turu 2, bulgu ORTA: *"Kalıcı işaret"*).** Yeniden arşivlenen satır,
>    iki damga da `COALESCE`'li olduğu için damgalarıyla yine uyuşuyor ve üç uyuşmayan sayımından da düşüyordu (denetçi: 3 → 3 → 4 →
>    4 → 3). İkinci dönem faturalanmadığı hâlde, ikinci arşivden sonra kapatılan aylar iz taşımıyordu. **00139** `employees.returned_at`'i
>    ekler: yalnız `UnarchiveEmployee` yazar (`COALESCE(returned_at, now())`, ilk an korunur), hiç silinmez. `employees_keep_the_returned_mark`
>    tetikleyicisi her rolde reddeder (23514): işaretli satır eklemek, işareti değiştirmek ya da silmek, arşivden çıkarma geçişi
>    dışında ya da işlemin anı dışında yazmak. Down, işaretli satır varken 55000 ile reddeder. Uyuşmayan sayımı *"uyuşmazlık ya da
>    `returned_at IS NOT NULL`"* olur: panelin önizlemesi ve kapanışı (`billing.sql`) ve **00140**'ın `op_read_tenant_billing` gövdesi
>    (md5 bekçisi 00098'e karşı, Down birebir geri koyar; definer'a yalnız bu sütunda SELECT). `tappa_employee_is_billable` (00138)
>    aynen kalır. Sütun `/v1` ve panel okuyucularına görünmez (hiçbir sorgu seçmez; `store.Employee` dönen bir sorgu yok). Ölçüm:
>    `TestBillingDB_ASecondArchiveKeepsAReturnedPersonVisible` (denetçinin sırası, Mart–Mayıs kapatılır),
>    `TestBillingDB_TheReturnedMarkIsWrittenOnceAndKept`, `TestBillingDB_TheReturnedMarkCannotBeClearedOrForged` (`tappa_app` ve sahip),
>    `TestOpReadTenantBilling_EveryMonthIsTheTenantsOwnFigure` (yeniden arşivlenen satır). Mutantlar yazıldı, yerelde koşulmadı
>    (kullanıcı kuralı 2026-12-19: makineyi testle yükleme; CI koşar).
> 8b. **İşaretin öbür yönü — güvenlik turu 3 (ORTA).** 00139'un UPDATE bekçisi yalnız `returned_at` değiştiğinde koşar. Sütunu
>    adlandırmayan bir `SET status = 'invited'` (deploy/README'nin eski elle geri alma örneği) arşivden işaretsiz çıkıyordu; ikinci
>    arşiv kişiyi yine gizlerdi. **00141** ayrı bir tetikleyici kurar: `employees_was_returned_when_leaving_the_archive`, `BEFORE
>    UPDATE OF status`, `WHEN (OLD.status = 'deactivated' AND NEW.status IS DISTINCT FROM 'deactivated' AND NEW.returned_at IS
>    NULL)`, 23514 `employees_leaving_the_archive_needs_the_returned_mark`. 00137'nin ağına konmadı: bağlı satırın bakım yolu o
>    ağı kapatır. README'nin elle geri alma örneği işareti yazar; elle arşiv örneği `deactivated_at`'i `COALESCE` ile yazar.
>    Testlerin dört doğrudan geri alma ifadesi (`archivesafetynet_test.go`, `invites_test.go`, `staffdeletion_db_test.go`) işareti
>    yazar. Ölçüm (yazıldı, yerelde koşulmadı — kullanıcı kuralı 2026-12-19): `TestBillingDB_TheReturnedMarkCannotBeClearedOrForged`
>    (işaretsiz çıkış, `tappa_app` ve sahip; etkin satırda sahte geri dönüş — üçüncü göz B2), `triggerexecute_test.go`'nun vakası.
>    Panelin ve operatörün *"floor"* cümleleri iki tür kaydı da doğru anlatacak biçimde yeniden yazıldı (`internal/handler/billing.go`,
>    `web/templates/operatorpages/billing.templ`). ADR 0021'in OP-12 md. 9 ve L1'ine `returned_at` notu düşüldü.
> 9. **Arşivden çıkarma deadlock'ta yeniden denenir** (40P01; telefon çıkışının deseni, `signOutAttempts`).
> 10. **Yeniden pinlenenler.** Kartın *"Asks first. It cannot be undone afterwards."* satırı *"Asks first, and asks for their last working
>    day."* oldu (dokuz golden, `TestRosterActions_ThePanelModeCardIsPinned`'in dört sha256'sı, adıyla).
>
> **Adlandırılmış bedeller.**
> - Onay değeri formun tarihini bağlamaz.
> - TTL içinde, araya yeni bir arşiv girmişse yeniden basılan arşivden çıkarma değeri yeniden harcanır. Her harcama tam ve izlidir.
> - Geri gelen kişinin yeni çalışma dönemi, yaşam döngüsü olay tablosu gelene dek faturalanmaz (T328; müşteri lehine).
> - **Kaldıraç:** sahip, personeli arşivle → arşivden çıkar ile faturalamadan çıkarabilir; operatör geri gelen her kişiyi T328'e dek `unstamped_employees`'te kalıcı olarak görür, ikinci bir arşivden sonra da.
> - Yeniden arşivlenen kişinin kartı *"Deactivated on"* satırında ilk ayrılış tarihini gösterir.
> - Ağ INSERT'i kapsamaz; hiçbir ürün ifadesi `deactivated` satır eklemez.
> - `/v1` deaktivasyonu tarih vermez, ağ bugünü damgalar. API'nin gelecekteki `hire_date`'i pencereyi ters çevirebilir; M17-06'nın formu
>   gelene dek böyle.
> - Gelecekteki bir işe giriş tarihi, tarih değişene dek panel arşivini reddeder.
> - Gelecekteki son çalışma günü reddedilir.
> - Arşivden çıkarma iptal eder ama deaktivasyon hâlâ etmez (ADR 0010 §1 aynen).

- **Bağımlılık:** M17-03, M17-05 (`termination_date`), M17-49 (öz-karar), M17-04 (şube yöneticisinin varlığı). #3a ve #3b
  cevaplandı (kullanıcı kararı 2026-12-09); kapı yok.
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
- **Arşivden çıkarma — kullanıcı kararı 2026-12-09 (#3a: hepsi iptal).** Yeni yazma eylemi; matriste *"arşivden çıkar"*
  (sahip ve merkez yönetici). Aşağıdaki iptallerin **hepsi** aynı işlemde yapılır; durum `invited`'dır ve kişi yeni bir
  aktivasyonla gelir. Onay deaktivasyonla aynı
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
- **API'nin yönettiği satır — kullanıcı kararı 2026-12-09 (#3b: panelden çıkarılamaz).** `external_ref` dolu bir satır panelden
  arşivden çıkarılmaz; panel o satırda *"arşivden çıkar"* sunmaz (düğme çizilmez), POST açık bir cümleyle reddedilir. API de
  arşivden çıkarmaz: K-25'e göre yeniden işe alım aynı ref'le yeni satır açar. Gerekçe:
  - K-25'e göre entegre sistem aynı ref'le yeni satır açar.
  - `employees_tenant_external_ref_key` (`00037:112-114`, `WHERE status <> 'deactivated'`) aynı ref'li aktif bir satırla
    çakışır (23505).
  - Dış sistem sonraki itişte kişiyi yeniden pasifleştirir (HR-REF §5.1).
  Panel bir yoldan `external_ref` dolu satırı yine de `deactivated`'dan çıkarmaya kalkarsa (ör. bir hata), çakışma 23505'i
  adıyla tanınır ve açık bir cümle olur, 500 değil.
- **ADR 0037 (M17-49):** bağlı yönetici kendi bağlı satırını arşivden çıkaramaz.
- **ADR 0026'ya not** (bu kartta): arşivden çıkarılan kişi `invited`'a döner ve aktivasyon akışından yeniden geçer; akış değişmez.

**Dokunulan dosyalar.** `db/migrations/<yeni>` (tetikleyici), `db/queries/employees.sql` (yeni ifade; başlıktaki üç ifadelik
liste dördüncüyle güncellenir), `internal/domain/tenant/staff.go`, `internal/handler/employeeactions.go`,
`internal/handler/deactivateconfirm.go`, `web/templates/*` (kart ve onay ekranı), `db/queries/invites.sql`,
`db/queries/activationrequests.sql`, `db/queries/sessions.sql`, `db/queries/appdevices.sql` (mevcut ifadeler yeniden kullanılır),
`docs/adr/0010-deaktivasyon-tek-yonlu.md` ve `docs/adr/0026-aktivasyon-ilk-nfc-dokunusunda.md` (notlar).
*Yapımda eklenenler (2026-12-19, üçüncü göz B4):* `db/migrations/00137_archive_dates_the_leaving.sql`,
`00138_bill_a_returned_person_over_their_first_period.sql`, `00139_mark_a_returned_person_for_good.sql`,
`00140_show_the_operator_every_returned_person.sql`, `00141_a_return_from_the_archive_carries_the_mark.sql`,
`db/queries/billing.sql` (iki sayım), `db/queries/invitequeue.sql`
(`DeleteInviteRequest` `:execrows`), `internal/domain/tenant/unarchive.go`, `employeecard.go`, `staffapi.go`,
`internal/domain/billing/billing.go` (yorum), `internal/handler/employees.go`, `scope.go`, `dashboard.go`, `fetchsite.go` (yorum),
`web/templates/components/roster.templ`, `rosterview.go`, `deploy/README.md`, `docs/adr/0052-ik-modulu.md`, `docs/plan/m16-mobil.md`,
`docs/backlog.md` (T328).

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
- **#3b:** `external_ref` dolu satırda *"arşivden çıkar"* çizilmiyor ve POST açık bir cümleyle reddediliyor; hiçbir şey
  yazılmıyor. `employees_tenant_external_ref_key` çakışması 23505'le adından tanınıyor, 500 değil (kemer).
- **#3a:** arşivden çıkarma oturumları, uygulama cihazlarını, bekleyen davetleri, aktivasyon isteklerini ve (varsa) personel
  parolasını aynı işlemde iptal ediyor; işlem yarıda düşünce hiçbiri iptal edilmiş kalmıyor (tek işlem testi).
- ADR 0051'in parola tabloları `main`'deyse, arşivden çıkarılan kişinin eski parolası ve canlı linkleri artık giriş açmıyor.
- Güvenlik ağı tetikleyicisi iki yönde ölçüldü. Tetikleyici fonksiyonunda `EXECUTE` yalnız sahipte
  (`internal/db/triggerexecute_test.go`).
- `audit_log` satırında ad, e-posta ve token yok.

**D testleri.** —

**Tuzaklar.**
- **Alt karar kullanıcı kararıdır** (#3a, #3b; 2026-12-09). Kart onu yeniden tartışmaz; ADR 0010'un notu bu iki cevabı yazar.
- `MoveEmployee`'nin *"status'e dokunmaz"* gerekçesi (`employees.sql:772-780`) korunur: durumu yalnız ilgili ifade yazar.
- Bordroya dahil olma kuralı (HR-REF §1.2.3) grid'lerin işidir. Saf predikatı M17-09'dadır.
- **`UPDATE OF` başka bir BEFORE tetikleyicisinin değiştirdiği sütunu görmez.** Sütun listeli tetikleyici yalnız ifadenin SET
  listesindeki sütunlarla koşar. Güvenlik ağı `termination_date`'i SET listesine girmeden damgalarsa (`SET status =
  'deactivated'`), M17-49'un öz-kart tetikleyicisi (`UPDATE OF termination_date, …`) koşmaz. Öz-deaktivasyonun DB kemeri o yolda
  yoktur. Kart iki yoldan birini seçer ve yazar:
  - güvenlik ağı aynı tetikleyicide öz-kart kontrolünü yapar (aktör işaretini okur, bağlı yöneticinin kendi satırını reddeder);
  - ya da bu yolda alan kapısı tek katmandır ve adlandırılmış bir bedel olarak yazılır.

  İki yolda da bir test öz-deaktivasyonu doğrudan ifadeyle dener.

## M17-08 — Birim modeli ve tarihli birim ataması (geri doldurmalı)

> **Kart düzeltmesi (2026-12-11, M17-08 uygulaması sırasında) — M17-02 ertelendi.** Kart M17-02'nin 2. ve 3. ölçümüne
> bağlıdır; kullanıcı M17-02'yi erteledi (2026-12-10: bu oturumdan üretime erişim yok; ölçüm Faz A `main`'e gitmeden önce
> kullanıcı tarafında koşulur — M17-03'ün düzeltmesiyle aynı karar).
> - **Geri doldurma yalnız başlangıç satırını yazar.** Lokasyonu dolu her çalışana (aktif, davetli, deaktive) bugünkü
>   biriminden, satırın `created_at` haftasının Pazartesi'sinden (işletme diliminde) tek bir `backfill` satırı. `audit_log`'daki
>   `employee.moved` geçmişinden ara satır **kurulmaz**: kurmayı gerekçelendirecek 3. ölçüm yok. Aşağıdaki *"M17-02'nin 3.
>   ölçümü … gösterirse"* maddesi bu yüzden bu kartta uygulanmadı.
> - **Sonraki bir kart ne yapabilir, ne yapamaz.** M17-02'nin ölçümleri geçmişin geri kurulmaya değer olduğunu gösterirse ara
>   satırları sonraki bir kart ekler. Append-only buna izin verir, sınırlarıyla:
>   - **Yapabilir:** başlangıç satırından *önceki* ya da onunla *aynı* Pazartesi'ye tarihli satır **eklemek** (yasak olan yalnız
>     UPDATE, DELETE ve TRUNCATE). Çözücü önce başlangıca, eşitlikte en yeni `created_at`'e bakar: başlangıç satırıyla aynı
>     Pazartesi'ye sonradan yazılan satır onu **geçer**, `employee.moved` satırlarından hesaplanan ara satırlar kendi
>     Pazartesi'lerinden geçerli olur. Geçmiş, başlangıç satırına dokunmadan yeniden kurulabilir.
>   - **Yapamaz:** başlangıç satırını silmek ya da değiştirmek (tabloda kalır, yalnız sıralamayla geçilir); kurulan satırın
>     `created_at`'ini seçmek (veritabanının `clock_timestamp()`'i). Bu yüzden kişinin ilk **panel** satırıyla aynı ya da ondan
>     sonraki bir Pazartesi'ye tarihli kurulan satır, gerçek bir taşımayı (panel satırını) **ezer**: kurulum, kişinin ilk panel
>     satırından önceki Pazartesi'lerle sınırlıdır. Kurulan satırlar `backfill` kaynağıyla da yazılamaz (kişi başına tek
>     başlangıç satırı, `employee_unit_assignments_one_backfill_key`); kart üçüncü bir kaynak değeri (`source` CHECK'inin
>     değişikliği; yazarı yok, `(source = 'panel') = (created_by IS NOT NULL)` aynen) ve kendi `Down` kuralını açar. M17-31'in kilitli
>     haftaları varsa geçmiş bir haftanın birimini değiştirmek kilit görüntüsüyle çelişir: kart M17-31'den önce koşar ya da
>     kilitli haftalara dokunmaz. Taşımanın Pazartesi'si `audit_log.at`'ten işletme diliminde hesaplanır (M17-08 öncesi
>     `employee.moved` satırlarında `unit_from` yoktur; sonrakilerde vardır).
> - **Eksik sayılarla başka karar verilmedi.** 2. ölçümün birimsiz sayısı (`location_id IS NULL`) üretim olmadan bilinemez:
>   migration koşarken NOTICE ile basar (*"… employee(s) without a home venue (API-managed, K-14) stay without a unit"*). Seed'de
>   ölçüldü (2026-12-11, migration'dan sonra yüklenen ve migration'dan önce yüklenip geri doldurulan iki yol aynı sonucu verdi):
>   **Kebab Factory** 25 çalışan → 25 başlangıç satırı, hepsi lokasyon birimi (departman yok), birimsiz 0; **Kebab Manufacturing**
>   11 çalışan → 11 satır (10 departman birimi, 1 lokasyon birimi — departmansız Joseph Buttigieg), birimsiz 0.

> **Uygulama (2026-12-11).** Migration **`00127_date_every_employees_home_unit.sql`** (ölçüm: `git ls-remote --heads origin`'in
> 171 dalının hepsi getirildi, bütün yerel ve uzak dallarda son dosya 00126; M16 Faz H 00118–00121'i kullanıyor). **Yeniden
> numaralandırma kaydı:** M17-03/M17-05'teki kısıtın aynısı — goose `-allow-missing`siz koşar; M17 Faz A M16 Faz H'den önce
> `main`'e girerse Faz H'nin 00118–00121'i sonradan uygulanamaz, birleştirmede dosyalar yeniden numaralanır.
> - **Tablo `employee_unit_assignments`:** `id`, `tenant_id`, `employee_id`, `location_id` (NOT NULL), `department_id`,
>   `effective_from date`, `source` (`panel` \| `backfill`, varsayılan `panel`), `created_by`, `created_at` (`clock_timestamp()`:
>   bir çözücü girdisi, aynı işlemdeki iki satırı da sıralar). CHECK'ler `employee_unit_assignments_from_a_monday`
>   (`isfinite(effective_from) AND EXTRACT(ISODOW …) = 1` — `infinity`'nin ISODOW'u NULL'dır ve NULL bir CHECK geçerdi; denetim
>   turu 1), `employee_unit_assignments_source_known`, `employee_unit_assignments_panel_rows_name_a_writer`
>   (`(source = 'panel') = (created_by IS NOT NULL)`); bileşik FK'ler çalışana, lokasyona, departmana (MATCH SIMPLE) ve
>   `(created_by, tenant_id) → admin_users`, hepsi `ON DELETE RESTRICT`; `(tenant_id, employee_id, effective_from)` indeksi ve
>   kişi başına tek başlangıç satırı (`employee_unit_assignments_one_backfill_key`, kısmi UNIQUE). §6 beşlisi; `tappa_app`'e
>   SELECT (her sütun) ve INSERT (altı sütun — `id`, `source`, `created_at` hariç: uygulamanın yazdığı her satır panel
>   satırıdır), UPDATE/DELETE yok. Append-only: `tappa_forbid_mutation` satır (UPDATE/DELETE, owner dahil) ve TRUNCATE
>   tetikleyicisi; tablo `appendonly_truncate_test.go`'nun `truncateTargets`'ında, `redline-check.sh`'in `APPEND_ONLY`'sinde ve
>   `pg-restore-verify.sh`'in `trunc_tables`'ında (on üçüncü). İki ops rolüne geri alma yok (kişisel veri değil — M17-03 emsali).
> - **Aktör (`created_by`) — en küçük doğru yol.** İki yazarın (`Staff.Add`, `Staff.Move`) bugüne dek doğrulanmış aktörü yoktu:
>   komutlar yalnız audit için çıplak bir `ActorID uuid` taşıyordu. Komutlar `Actor CardActor` alanını aldı (M17-05'in tüketici
>   tarafı arayüzü; üretimde `adminauth.Actor`, handler `id.Admin.Actor()` verir); `ActorID` audit satırı için kalır ve ikisi aynı
>   admin olmak zorundadır, değilse `ErrNoCardActor` ve hiçbir şey yazılmaz. İşlemin ilk ifadesi `Actor.Mark`'tır (kilit almaz);
>   `created_by = Actor.AdminUserID()`. DB kemeri `employee_unit_assignments_name_the_actor` (AFTER INSERT … `WHEN (NEW.source =
>   'panel')`, `RETURN NULL`, INVOKER, `EXECUTE` yalnız sahipte): panel satırının yazarı işlemin işaretli aktörü değilse 42501 — owner
>   için de (00126'nın kollarının deseni). AFTER (denetim turu 1): satırı saklandığı hâliyle, bütün BEFORE tetikleyicilerinden sonra
>   okur; adına göre ondan sonra sıralanan bir BEFORE tetikleyicisi `created_by`'ı kontrolü geçtikten sonra değiştiremez. Up,
>   işareti adlandıran rol/veritabanı varsayılanını 00126 gibi reddeder. Çıplak uuid yolu açılmadı; R5d ve
>   aktör şekli taraması değişmedi. Seed ve `restore-chain.sql` işaret kuramaz (R5d) — onların satırları `backfill`'dir.
> - **Pazartesi.** İşletme dilimindeki bugün (`GetTenantClock`; sunucu saati `Staff.now`): `Add` → `workweek.HireWeek(Date{},
>   bugün)` (ekleme formunda işe giriş tarihi yok → bu haftanın Pazartesi'si), `Move` → `workweek.TransferWeek(bugün)`. Dilim
>   yüklenemezse `ErrNoUnitDay`: append-only bir tarih UTC tahminiyle yazılmaz. Geri doldurma aynı kuralı SQL'de yazar
>   (`date_trunc('week', created_at AT TIME ZONE timezone)::date`); test SQL'in cevabını `workweek.WeekAt` ile karşılaştırır.
>   Taşıma, birim değişince (çift karşılaştırması; aynı yerleşim zaten `ErrSamePlacement`) ya da lokasyonsuz bir satıra ilk kez
>   lokasyon verilince satır yazar; audit `detail`'i `unit_from`'u taşır (eklemede ve taşımada).
> - **Çözücü — tek fonksiyon.** `Staff.UnitsOn(ctx, tenant, gün)`: `ListEmployeeUnitAssignmentsUpTo` (gün ≤ satırlar) +
>   `ResolveUnits` (kişi başına `workweek.Resolve` — kural tek yerde, SQL'de ikinci kopyası yok). `WeekUnits` Pazartesi'yi,
>   `MonthUnits` `Month.Last()`'i seçer. M17-09'un adlandırılmış bedeli (06-29'dan geçerli taşıma bütün Haziran'ı taşır) testte bir
>   satırdır.
> - **Silme reddi.** 00127'nin RESTRICT anahtarları adlarıyla `tenant.ErrVenueInUnitHistory` / `ErrDepartmentInUnitHistory`'ye
>   çevrilir; panel sözcükleri `venue-in-history` / `department-in-history`, başlık *"It is in someone's history"*, cümle
>   *"Someone's placement history names it, so nothing was removed. A venue or department that somebody was placed in is kept,
>   even when nobody works there any more."* Ekranın sayımı geçmişi okumaz (M17-03'ün kapsam reddi emsali): kontrol sunulur, basış
>   kendi cümlesiyle reddedilir, 500 değil.
> - **`Down`** panel satırı varken 55000 ile reddeder; koşucu süper kullanıcı ya da BYPASSRLS değilse en başta 42501 (00082'nin
>   bekçisi; Up'ta da: kör bir koşucu hiçbir çalışanı görmez ve kapsama sorgusunu boş geçerdi). Yürüyüşler panel satırlarını
>   aynı işlemde kenara koyar (`unitSetAsideSQL`; `aiLaterMigrations`), operatör yürüyüşü dosyayı atlar (`opAtVersionSkips`).
> - **Kilit ölçümü (PostgreSQL 16, 2026-12-11).** Geri doldurma `employees`'ten yalnız okur (ACCESS SHARE), ama CREATE TABLE'ın
>   dört bileşik anahtarı ebeveynlerine — `employees`, `locations`, `departments`, `admin_users` (ve `tenants`) — commit'e dek
>   SHARE ROW EXCLUSIVE alır (pg_locks ile ölçüldü). Bu, o tabloların yazarlarını (aktivasyonun `UPDATE employees`'i, panel
>   taşıması, giriş damgası) işlem boyunca bekletir; dokunuşun `FOR KEY SHARE`'ini bekletmez (ölçüldü: aynı anda `FOR KEY SHARE`
>   geçti, `UPDATE employees` 500 ms `lock_timeout`'la 55P03 aldı). Süre = Up'ın süresi: seed boyunda (36 çalışan) 13–20 ms;
>   geliştirme veritabanında (4 022 çalışan, 743'ü lokasyonlu) 31 ms; 50 036 sentetik çalışanla 1,1 sn (fsync kapalı; üretimde
>   daha uzun olabilir). İlk ifade `lock_timeout = '1s'`. Down DROP ile altı tabloya ACCESS EXCLUSIVE alır, tek LOCK ifadesiyle
>   önce. Üretimin süresi üretim olmadan bilinemez; runbook (*"M17-08"*) onu Job log'undan okur.
> - **Testler.** `internal/db/unitassignment_test.go`: `TestUnitAssignments00127_TheFiveAndTheReach`,
>   `TestRLS_EmployeeUnitAssignments_TenantIsolation` (filtresiz), `TestUnitAssignments00127_RowsAreAppendOnlyForEveryRole`,
>   `TestUnitAssignments00127_TheChecksAndTheKeys`, `TestUnitAssignments00127_APanelRowNamesTheTransactionsActor`,
>   `TestUnitAssignments00127_AUnitSeenInHistoryIsNotDeleted`, `TestUnitAssignments00127_OpensWithASecondsLockTimeout`,
>   `TestUnitAssignments00127_TheBackfillAndTheDown` (aktif/davetli/deaktive, iki dilim, UTC'de Pazar olan Malta Pazartesi'si,
>   birimsiz API satırı, kapsama sorgusu = 0, Down reddi), `TestUnitAssignments00127_TheUpRefusesWhatItCannotStandBeside` (denetim
>   turu 1: Up'ın dört reddi — tablo zaten var; aktörü ya da kaynağını adlandıran rol/veritabanı varsayılanı, büyük harfli dahil;
>   `tappa_app`'in `UPDATE (effective_from)`'u ve bir ürün rolünün varsayılan ACL'den gelen SELECT'i; geri doldurmadan sonra
>   satırsız kalan bir çalışan — ve KONTROL). `internal/domain/tenant`: `TestUnitsDB_AddDatesTheFirstUnitFromTheHireWeeksMonday`,
>   `TestUnitsDB_AMoveDatesTheNewUnitFromTheNextMonday` (Çarşamba 2026-12-02 → 2026-12-07),
>   `TestUnitsDB_AVenuelessPersonsFirstMoveCountsFromTheNextMonday` (K-14: ilk taşıma ilk satırı sonraki Pazartesi'den yazar),
>   `TestUnitsDB_ARefusedMoveWritesNoUnitRow`,
>   `TestUnitsDB_TheResolverReadsTheWeekAndTheMonth`, `TestUnitsDB_AUnitInTheHistoryIsNotDeleted`,
>   `TestResolveUnits_TheLatestStartThenTheNewestRowThenTheLargestID`, `TestUnit_KeyIsTheDepartmentElseTheVenue`,
>   `TestSameUnit_ThePairAndNoVenue`. `internal/handler`: `TestVenueRemoval_AUnitInSomeonesHistoryIsItsOwnSentence`.
> - **Envanter kayıtları.** `cmd/tappa/storekeyshape_test.go`: adlı sorgu sayısı 351 → 353 ve iki sorgunun imzası `storeSurface`'te
>   (ikisi de ad, bayt ya da özet döndürmez; tanımcı çağırmaz). `internal/db/m11schema_test.go`: `InsertEmployeeUnitAssignment`
>   `employeeLocationReaders`'ta — çalışanın ev lokasyonunu satıra kopyalar, lokasyonsuz (K-14) çalışana satır yazmaz (sıfır satır:
>   birimsiz, tahmin edilmiş bir lokasyon asla); tablo ve tetikleyici fonksiyonu matriste. `privcatalog_test.go` (dört satır),
>   `appendonly_truncate_test.go`, `scriptguards_test.go`, `redline-check.sh`, `pg-restore-verify.sh` (on üç tablo),
>   `operatorplaques_test.go` (`opAtVersionSkips`), `adminidentity_test.go` (`aiLaterMigrations`), `identitypassword_test.go`
>   (`laterDownLocks`).
> - **Seed.** `seed.sql` migration'lardan sonra koştuğu için kendi çalışanlarına aynı başlangıç satırını aynı biçimde yazar
>   (`backfill`, idempotent); `restore-chain.sql` on üçüncü append-only tabloya bir satır koyar.
> - **Devir notları.**
>   - **M17-31 (hafta kilidi):** `Staff.Move`'un bugünkü sırası `Actor.Mark` (kilit yok) → `GetPanelEmployeeForAction` (düz okuma)
>     → `MoveEmployee` (satır kilidi) → `InsertEmployeeUnitAssignment`. Eski ve yeni birimin advisory kilidi (paylaşımlı, birim
>     kimliği sırasıyla) işlemin **ilk kilidi** olur — kişi kilidinden ve `MoveEmployee`'nin satır kilidinden önce; eski birimi
>     bilmek için düz okuma kilitten önce kalabilir, kilitten sonra yeniden okunur. `Staff.Add`'in ilk satırı da bir birimin
>     haftasını değiştirir (bu haftanın Pazartesi'si — kilitli olabilir): M17-31 eklemenin kilit davranışını da seçer.
>     (a) **Geriye tarihli panel satırı.** Hafta kilidi geçmişe dayanmadan önce, `effective_from`'u **bu haftanın Pazartesi'sinden
>     önce** olan bir panel satırı reddedilmelidir (DB'de, işletme diliminde): geriye tarihli bir satır hiçbir UPDATE olmadan geçmiş
>     haftaların çözümünü değiştirir. Bugünün yazarları yalnız bu ya da sonraki Pazartesi'yi yazar; kural bu kartta DB'de yoktur.
>     M17-06'nın olası daha erken işe giriş satırı (aşağıda) bu kuralla karşılaşır; iki kart birlikte karar verir.
>     (b) **Departman lokasyonun altındadır** kuralı bir DB anahtarıyla değil, yazarın sorgusunda tutulur
>     (`InsertEmployeeUnitAssignment` çifti `MoveEmployee`/`CreateEmployee`'nin az önce doğruladığı `employees` satırından kopyalar
>     — `employees`'in aynası): kilit birimi çiftten okuyan bir yazar bunu bilmelidir.
>   - **M17-43 (`/v1`):** `/v1` lokasyon yazarsa atamayı da yazar (sonraki Pazartesi, `InsertEmployeeUnitAssignment`'ın biçimi) ve
>     birim kilidini ilk ifade olarak, `LockEmployeeForAPI`'nin `FOR UPDATE`'inden önce alır. `/v1` yazmasının doğrulanmış panel
>     aktörü yoktur: panel satırı yazamaz (tetikleyici); kart üçüncü bir kaynak (`api`) ve yazarsız satır kuralını açar. Bunun iki
>     yarısı vardır: `tappa_app`'e `source` sütununda INSERT yetkisi **ve** `source = 'api'`'yi `tappa.admin_actor_source = 'api'`'ye
>     bağlayan bir tetikleyici kolu (yazmayı `/v1` koşucusunun işaretine bağlar). Kol olmadan panel yolu da yazarsız `api` satırı
>     yazabilir. **Üçüncü parça (M17-08 güvenlik denetimi, 2026-12-12):** `source` sütun yetkisi `tappa_app`'e `source = 'backfill'`
>     yazmayı da açar — CHECK yazarsız `backfill`'i kabul eder ve `one_backfill_key` çalışan başına birine izin verir; panelden
>     eklenen her çalışanın `backfill` satırı yoktur, yani uygulama onlar için herhangi bir sonlu Pazartesi'ye (geçmiş dahil)
>     migration yazmış gibi duran yazarsız bir başlangıç satırı yazabilir ve geçmiş haftaları sessizce değiştirir. Kart ya
>     `source = 'backfill'`'i sahip dışında reddeden bir kol ekler (aynı AFTER biçimi) ya da `source` yetkisini hiç vermez ve
>     sütunun varsayılanını işarete bağlar (`CASE WHEN current_setting('tappa.admin_actor_source', true) = 'api' THEN 'api' ELSE
>     'panel' END`); hangisi olduğunu kart seçer ve testler.
>   - **M17-28 (iş günü):** profil (`employees.location_id`) taşımada **hemen**, atama **sonraki Pazartesi'den** değişir; iki değer
>     bir haftaya dek farklı olabilir (`TestUnitsDB_AMoveDatesTheNewUnitFromTheNextMonday` ikisini birlikte ölçer). Kademenin hangisini
>     okuyacağı M17-28'in kararıdır.
>   - **M17-06 (kart ekranları):** taşıma yardım metni (*"from next Monday"*) ve birim geçmişi paneli; tek okuyucu bugün çözücüdür.
>     Kart sonradan ilk satırdan önceki bir `hire_date` yazarsa aradaki haftalar birimsizdir: daha erken bir satır **eklemek**
>     append-only'ye uygundur (çözücü onu yalnız sonraki satıra dek okur) — karar M17-06'nın.
>   - **Dağıtım penceresi:** migration rollout'tan önce koşar; o pencerede eski pod'un eklediği kişi başlangıç satırsız kalır ve
>     eski pod'un taşıması atama yazmaz. Runbook geri doldurma ifadesini (aynı metin, `NOT EXISTS`'li) rollout'tan **hemen sonra**
>     yeniden koşturur. Eski pod'un eklediği kişiyi yeni pod yeniden koşudan önce taşırsa, kişinin ilk satırı taşımanın
>     Pazartesi'sidir ve o Pazartesi'ye dek birimsizdir; yeniden koşu onu atlar (`NOT EXISTS`) — runbook bunları salt okuma bir
>     sayımla gösterir (en erken satırı kendi `created_at` Pazartesi'sinden sonra başlayanlar). Pencere içindeki taşıma elle
>     düzeltilmez, kişinin bir sonraki taşıması ya da M17-06'nın ekranı onu kapatır (adlandırılmış bedel).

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
  `effective_from` (`date`, CHECK: ISO Pazartesi), `source` (`panel` \| `backfill`), `created_by`, `created_at`.
  - `CHECK ((source = 'panel') = (created_by IS NOT NULL))`; `created_by` `(created_by, tenant_id) → admin_users` bileşik FK
    taşır. Miras kısıtlardaki aktör sütunu kuralının adlandırılmış istisnası geri doldurma satırıdır; aktörü yoktur.
  - Bileşik FK'ler; birimler `ON DELETE RESTRICT` (geçmişte görünen birim silinemez — HR-REF §1.1.3).
  - Append-only (`00021` deseni). `(tenant_id, employee_id, effective_from)` indeksi.
- **Çözücü:** X günündeki birim = `effective_from ≤ X` olanların en büyüğü. Eşitlikte en yeni `created_at`, sonra en büyük `id`
  (M17-09'un çözücüsü).
  - Grid'ler `X = haftanın Pazartesi`'si ile okur.
  - **Aylık atama** (Overtime sayfası, M17-40) `X = ayın son günü` ile okur. Bu, cari ay için de geçerlidir: ay içinde
    sonraki bir tarihli taşıma bütün ayı taşır (HR-REF §1.2.5).
    *(M17-09 notu, 2026-12-11: Perşembe kuralında ayın son takvim günü bir sonraki ayın haftasına düşebilir — 2026-06-30
    Temmuz'un 06-29 haftasındadır. Belgenin kuralı uygulanır (kullanıcı kararı 2026-12-09: belge geçerlidir): 06-29 tarihli bir
    taşıma, Haziran'ın sahiplendiği haftaların hepsi eski birimde geçtiği hâlde bütün Haziran'ı taşır. Adlandırılmış bedel; test
    bu vakayı bir satır olarak taşır.)*
  - Çözücü iki okumayı da aynı fonksiyondan verir ve ikisi de testlidir.
- **Yazanlar.**
  - `CreateEmployee` (`employees.sql:860`) aynı işlemde ilk atamayı yazar: işe giriş haftasının Pazartesi'si, yoksa bu haftanın
    Pazartesi'si (HR-REF §1.2.1 (4)).
  - `MoveEmployee` (`:772`) birim değişince sonraki Pazartesi'den geçerli bir atama yazar (HR-REF §1.2.2). Aynı birim ya da
    NULL'a çekme satır yazmaz.
  - **Hafta kilidiyle ilişkisi:** yeni bir atama, gelecekteki bir haftanın kilit birimini değiştirir. Taşıma eski ve yeni birimin
    advisory kilidini paylaşımlı alır (M17-31'in sırası: birim kilitleri işlemin **ilk ifadesidir**, kişi kilidinden ve
    `MoveEmployee`'nin satır kilidinden önce; M17-31 gelene dek bu kilit yoktur). Sonraki Pazartesi henüz kilitlenmemiş bir haftadır ve bu phantom etkisini sınırlar. Kart bunu M17-31'e not olarak
    devreder.
  - `/v1` bugün çalışanın lokasyonunu yazmaz (K-14; `/v1/employees`'te lokasyon alanı yok). Bu yüzden `api` kaynağı yoktur.
    `/v1` bir gün lokasyon yazarsa atamayı da yazmalıdır; bu not M17-43'e devredilir. O yazma da birim kilidini ilk ifade
    olarak, `LockEmployeeForAPI`'nin `FOR UPDATE`'inden (`db/queries/employees.sql:1132-1146`) önce alır.
- **Geri doldurma.**
  - Lokasyonu dolu **her** çalışana (aktif, davetli ve deaktive dahil — HR-REF §2.12/12) bugünkü birimiyle bir başlangıç satırı
    yazılır. Başlangıç, satırın `created_at` haftasının Pazartesi'sidir (işletme diliminde).
  - M17-02'nin 3. ölçümü `employee.moved` geçmişinin geri kurulmaya değer olduğunu gösterirse, kart denetim izinden ara
    satırları da kurar ve gerekçesini yazar.
  - Lokasyonu NULL çalışanlar (K-14) **birimsiz** kalır ve sayılır. Birimsizler kilitlerden etkilenmez (HR-REF §4.4.4).
- **Kapsama sorgusu** migration'ın sonunda ve testte koşar: lokasyonu dolu olup ataması olmayan çalışan = 0.

**Dokunulan dosyalar ve tablolar.** `db/migrations/<yeni>`, `db/queries/employees.sql` (`CreateEmployee`, `MoveEmployee` ve
çözücü sorgusu), `internal/domain/tenant` (taşıma ekranındaki yardım metni M17-06'da), `internal/db/appendonly_truncate_test.go`,
`internal/db/privcatalog_test.go`. (`internal/domain/tenant/staffapi.go`'ya dokunulmaz: `/v1` lokasyon yazmaz.)

**Kabul kriterleri.**
- Tablo §6 beşlisiyle ve append-only doğdu: UPDATE ve DELETE `tappa_app`'te yok, satır tetikleyicisi owner'ı da reddediyor,
  TRUNCATE tetikleyicisi var. Filtresiz RLS testi var.
- `effective_from` Pazartesi olmayan bir değeri DB'de reddediyor. `CHECK ((source = 'panel') = (created_by IS NOT NULL))` ve
  `created_by`'ın bileşik FK'si ölçüldü.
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

> **Faz A güvenlik denetimi (2026-12-20).** Bağlı yönetici kendi satırını **taşıyamaz** (ADR 0037 öz-karar kuralı, arşiv ve
> arşivden çıkarmayla aynı: `Staff.Move` → `refuseOwnLinkedRow`, `ErrOwnLinkedRow`, panel cümlesi `own-linked-row-move`); taşıma
> kendi iş gününü, geç kalma vardiyasını ve tarihli ev birimini değiştirirdi. Sahip taşır. Testler:
> `TestManagerLinkDB_ALinkedManagerDoesNotMoveTheirOwnRow`, `TestEmployeeActions_EveryRefusalIsASentence` (ADR 0052 M17-49 notu
> madde 9).

## M17-09 — Hafta, ay ve kontrat yardımcıları (saf)

> **Uygulama (2026-12-10).** Paket **`internal/domain/workweek`** (kartın önerisi). Ad paketin birimidir: çalışma haftası
> (Pazartesi–Pazar); ay haftaların kümesidir, plan kilidi haftanındır, kontrat haftalıktır, izin günleri bir haftanın ya da ayın
> penceresine açılır. Saf: kapanışı yalnız standart kütüphane (`go list -deps`; kalıcı test
> `TestWorkweek_LinksOnlyTheStandardLibrary`, pozitif kontrolü `internal/db`'nin pgx'i). Kapsam **%100**. D testleri: PW-01…04
> `TestMonth_PayrollWeeksAndReadWindow`, PW-05 `TestEmployment_WeeksOfAMonth`, PW-06 `TestWeekAt_PayrollWeekStart`, PW-07
> `TestLeaveDays_ClipsAndCountsADayOnce`, SL-01…05 `TestWeek_PlanLock`, LR-01…03 `TestContract_LeaveMinutes`, OT-06'nın eşiği
> `TestCentiHours_Minutes`; DST `TestWeek_DSTWeeks` ve `TestStartOfDay_DSTDays`. Vaka kimlikleri satır adıdır; çok parçalı bir
> vaka (LR-01'in dört üçlüsü, PW-04'ün iki ayı, PW-05'in iki senaryosu, PW-07'nin (a)/(b)'si) tek satırın parçalarıdır.
> - **API.** `Date` (değer türü: `Valid`, `Weekday`, `AddDays`, `Compare`/`Before`/`After`, `Zero`, `String`), `ParseDate`
>   (hatası girdiyi yankılamaz — tarih doğum tarihi olabilir, CLAUDE.md §7), `DateIn` (anın işletme dilimindeki günü),
>   `StartOfDay` (günün ilk anı), `Range` (iki ucu dahil). `Week` (yalnız Pazartesi'yle kurulur): `WeekOf`, `WeekAt`, `HireWeek`
>   (işe giriş haftası, yoksa bugünün), `TransferWeek` (sonraki Pazartesi), `Monday`/`Sunday`/`Days`/`Next`/`Prev`/`Range`/
>   `Contains`, `OwningMonth` (Perşembe kuralı), `LockInstant`, `Locked` (`now ≥ kilit anı`). `Month`: `MonthOf` (takvim ayı),
>   `First`/`Last`/`Next`/`Prev`/`Range`, `Weeks`, `ReadWindow`. `Employment` (`Employed`, `CountsDeficit`, `InPayroll`),
>   `SumByWeek`, `LeaveDays`. `Effective` + `Resolve[T]` (genel çözücü). `CentiHours` (`ParseCentiHours`, `Minutes`),
>   `Contract` (`WeeklyThreshold`, `LeaveDayMinutes`, `LeaveMinutes`), `DefaultLeaveDivisor` (6), `DefaultStandardDay` (8 sa).
> - **`Date` kararı — taşıma gerekti, en küçüğüyle.** `ledger.Date` taşınmadan yeniden kullanılamadı: `internal/domain/ledger`
>   pgx'i, `internal/db`'yi ve `internal/store`'u bağlar (`go list -deps ./internal/domain/ledger`), kabul kriterinin *"DB import
>   etmiyor"*unu kırardı. Tür, `Zero` ve `String` **değişmeden** `workweek.Date`'e taşındı; `ledger.Date` bir takma addır
>   (`type Date = workweek.Date`), `ledger.ParseDate` yerinde. Hiçbir çağıran değişmedi. İki test dosyası değişti:
>   `anomaly_test.go`'nun reflect izin listesi türü artık `workweek.Date` adıyla görür; `report_test.go`'nun yedi anahtarsız
>   `Date{…}` sabiti anahtarlı yazıldı (`go vet`'in *composites* denetimi türü artık başka paketin türü sayar).
> - **Kararlar ve kart düzeltmeleri.**
>   - **Kilit anı gece yarısında saat değiştiren dilimde de doğru.** `StartOfDay`, `time.Date`'in 00:00 cevabını sınar ve günün ilk
>     anı değilse iki günü ikiye bölerek arar. Ölçüldü: `America/Sao_Paulo` 2018-11-04 ve `America/Havana` 2026-03-08 önceki günün
>     23:00'ünü, `Asia/Amman` 2021-10-29 ikinci gece yarısını döndürür; `Asia/Tehran` 2021-03-22 bir Pazartesi'dir (kilit
>     2021-03-21T20:30Z). Malta'da saat 02:00/03:00'te değiştiği için cevap hep yerel 00:00'dır.
>   - **İşten çıkış tarihi son çalışılan gündür (dahil)** — HR-REF §1.2.3 predikatının (`terminationDate ≥ start`) okuması.
>     Tersine dönmüş pencere (çıkış < giriş) hiçbir haftada istihdam değildir. `InPayroll` belgenin predikatıdır, kelimesi kelimesine.
>   - **Sıfır değer "yok"tur.** `Contract.Weekly ≤ 0` kontrat yok, `StandardDay ≤ 0` standart gün yok (LR'nin *null*'u); bölen
>     `< 1` ise varsayılan 6. Tappa'da `standard_hours_per_day` `NOT NULL DEFAULT 8` olduğu için standart günün *null*'u şemada
>     oluşmaz; vaka saf fonksiyonun girdisi olarak test edilir. Sıfır uçlu `Range` gün tutmaz.
>   - **Yuvarlama tamsayıdır**, belgenin float'ı değil: dakika `(c×60+50)/100` hiçbir zaman tam yarıma düşmez; izin günü
>     `(c×60+50·n)/(100·n)` düşebilir (40,05 sa → 400,5 → **401**) ve yarım yukarı yuvarlanır; önce gün, sonra çarpım (3 gün →
>     1203, `round(1201,5)` değil). Belgenin bütün vakalarında float ile aynı sonucu verir (ölçüldü).
>   - **Ölçüm — OT-06'nın gerekçesi doğrudan çarpımda oluşmuyor.** 40,10 × 60 IEEE-754 double'da **tam 2406**'dır (Go ve JS,
>     ölçüldü); belgenin ve bu kartın *Tuzaklar*'ındaki 2406,0000000000005 doğrudan çarpımın sonucu değildir (referansın başka bir
>     yolu olmalı). Beklenen değer (2406) değişmez. Toz başka değerlerde gerçektir (8,20 × 60 = 491,99999999999994), kural aynen
>     geçerli. Belge düzeltilmedi; rapor edildi.
>   - **PW-07'nin penceresi takvim ayıdır.** *"window July 2026"* 31 gün bekler, yani 07-01…07-31 — PW-01'in okuma penceresi
>     (06-29 → 08-02) değil; o pencerede aynı talep 35 gündür (testte ayrı satır). `LeaveDays` pencereden bağımsızdır; haftalık
>     krediyi hesaplayan çağıran (M17-38) haftayı ya da okuma penceresini verir, takvim ayını değil. Belgeyle çelişki değil, M17-38'e not.
>   - **Aylık ev biriminin günü (M17-40'a not).** HR-REF §1.2.5 ve M17-08 aylık atamayı **ayın son takvim gününde** okur
>     (`Month.Last`). Perşembe kuralında o gün sonraki ayın haftasında olabilir: 2026-06-30, Temmuz'un 06-29 haftasındadır. 06-29'dan
>     geçerli bir taşıma bütün Haziran'ı yeni birime taşır, oysa Haziran'ın sahiplendiği haftaların (06-01…06-28) hepsi eski
>     birimdedir. Belgenin kuralı uygulanır — M17-08'in notunda adlandırılmış bedel; M17-40 onu taşır.
>   - **`payperiods.go`'da çözücü yok:** yalnız yazma planlayıcısı (`planPayType`) var ve yorumu okumayı bu karta bırakır — çoğaltma
>     yok, dosyaya dokunulmadı. Ödeme dönemi tarihleri gece yarısı UTC `time.Time`'dır (`civilDay`); okuyucuyu bağlayan kart
>     (M17-38'in uygunluğu) `workweek.DateIn(…, time.UTC)` ve `Resolve` ile okur.
>   - **`ledger.WeekOf`** (rapor haftası) Pazartesi'yi kendisi, gece yarısı `time.Date` ile hesaplar: Malta'da doğru, gece yarısında
>     saat değiştiren dilimlerde pencere kayar (ölçüldü: America/Sao_Paulo 2018-11-04 ve America/Havana 2026-03-08'de `From`
>     Pazartesi 23:00 — 23 saat geç). Tek hesap yolu geçişi (M17-32) onu `workweek`'e bağlayabilir; bu kart dokunmadı.
> - **CLAUDE.md §3 satırı:** yapıcı yazmadı; orkestratör kullanıcı onayıyla (2026-12-11) aynı commit'e ekledi.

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
- `fixed_hours × 60`'ı float'la hesaplamak hata üretir: `8.20 × 60` float64'te 491.99999999999994'tür (ölçüldü). OT-06'nın kendi
  örneği (2406,0000000000005) float64 çarpımında tekrarlanmaz — 40.10 × 60 tam 2406 çıkar; kural yine geçerlidir. Tamsayı
  yüzde-saat zorunludur.
- **Gölge karşılaştırma uyarısı (M17-09 denetimi):** izin günü değeri planın kuralıyla `(c×60+300)/600` (n = 6), yarımda yukarı
  yuvarlar; referans sistemin float `round(x/6×60)`'ından yalnız tam yarımlarda ayrılır (numeric(6,2)'nin 100.000 yarım değerinden 11.696'sı;
  ör. 41,05 sa → burada 411, referansta 410). Planın kuralı bağlayıcıdır; zincir↔referans gölge farkı bu satırları ayrıca sayar.
- İzin günü değerinin bölenini sabit 6 yazmak işletme ayarını (Ç7, Faz C) kapatır. Bölen parametredir.

## M17-10 — Yönetici tercihleri (seçili birim, sütun görünürlüğü)

> **Uygulama (2026-12-12).** Migration **`00128_remember_manager_preferences.sql`** (ölçüm: `git ls-remote --heads origin`'in
> 171 dalı yerelde; bayat iki dal — `main`, `m16-store` — getirildi; bütün yerel ve uzak dallarda son dosya 00127; M16 Faz H
> 00118–00121'i kullanıyor). **Yeniden numaralandırma kaydı:** M17-03/M17-05/M17-08'deki kısıtın aynısı — goose `-allow-missing`siz
> koşar; M17 Faz A M16 Faz H'den önce `main`'e girerse Faz H'nin 00118–00121'i sonradan uygulanamaz, birleştirmede dosyalar yeniden
> numaralanır.
> - **Tablo `admin_preferences`:** `tenant_id`, `admin_user_id`, `key`, `value jsonb`, `updated_at`. Kartın
>   `UNIQUE (tenant_id, admin_user_id, key)`'i **birincil anahtardır** (`admin_preferences_pkey`; `tenant_id` önde — §6'nın indeksi,
>   yazmanın `ON CONFLICT` hedefi). CHECK'ler: `admin_preferences_key_known` (kapalı beş anahtar), `admin_preferences_value_is_an_object`
>   (`jsonb_typeof = 'object'`), `admin_preferences_value_small` (`octet_length(value::text) <= 2048` — jsonb'nin saklanan boyutu değil:
>   TOAST sıkıştırması onu sıkıştırılmış baytların sınırı yapardı; mutasyonla ölçüldü). Bileşik FK `(admin_user_id, tenant_id) →
>   admin_users` **`ON DELETE RESTRICT`**: `admin_users`'a giden her anahtar gibi; üyelik satırı bugün silinmez (bağı çözülür ya da
>   pasifleşir), bir gün silen yol (işletme silmesi, M16-61/Q13) bu tabloyu adıyla anar — sessiz `CASCADE` yok. Birim bir FK değil,
>   değerin içinde bir id'dir: tercih geçmiş değildir, lokasyon silinmesini durdurmaz; silinmiş birim okuyucuda "geçersiz" sayılır.
>   §6 beşlisi; `tappa_app`'e SELECT (her sütun), INSERT (dört sütun, `updated_at` hariç), **`UPDATE (value)`** — kartın
>   `UPDATE (value, updated_at)`'inden dar: `updated_at`'in tek yazarı veritabanıdır (`DEFAULT clock_timestamp()` ve `BEFORE INSERT OR
>   UPDATE` tetikleyicisi `admin_preferences_stamp_updated_at`, INVOKER, `EXECUTE` yalnız sahipte). Hiçbir güvenlik ya da saklama
>   kararı onu okumaz (CLAUDE.md §6'nın kuralı bunu istemez); dar yetki bir tetikleyiciye mal olur ve sütun tek şey söyler. DELETE yok
>   (tercih değiştirilir, silinmez). Ürünün diğer rolleri ve PUBLIC erişemez (Up'ın son kontrolü adlı rolleri sınar); üretimin iki ops
>   rolü okuyabilir — kişisel veri yok (00122'nin gerekçesi). **Bu iddia Go yazıcısı tablonun tek yazarı kaldıkça tutar** (güvenlik
>   merceği N3, 2026-12-12): DB yalnız anahtar kümesini, nesne tipini ve boyutu zorlar; değerin biçimini değil. `Down` tabloyu düşürür
>   (yapılandırma, kanıt değil), kilitleri önce alır.
> - **Sorgular** (`db/queries/adminpreferences.sql`): `ReadAdminPreference`, `WriteAdminPreference` (tek ifadeli `INSERT … ON CONFLICT
>   … DO UPDATE SET value`; `DO UPDATE`'in `WHERE`'i üyeliği yeniden adlandırır — kuşak), `ListPanelUnits` (işletmenin birimleri panelin
>   **tek** sırasında: lokasyon adı, id — `ListPanelLocations`'ın sırası; her lokasyonun kendi birimi departmanlarından önce,
>   departmanlar adı, id ve **lokasyonlarının altında gruplu** (`ListPanelDepartments` lokasyon id'sini sıralamaz: aynı adlı iki
>   lokasyonun departmanları orada karışır, burada karışmaz); iki `UNION ALL` kolu parantezli, çünkü §4.5 kuşağının `WHERE` okuyucusu parantezsiz ilk kolun
>   cümlesini `UNION`'a taşıyordu — ölçüldü). Kapsamlı bir liste **değildir**; okuyucu her satırı matristen geçirir.
> - **Okuyucu `internal/adminauth/preferences.go`'dadır** (kart *"adminauth ya da tercih paketi"* diyor): üyelik `Resolved`'ın
>   `Actor`'ından okunur (yalnız `Verify` yapar; elle kurulmuş `Resolved` → `ErrNoActor`), kapsam `Verify`'ın okuduğu `Resolved.Scope`'tur
>   ve adminauth'un §4.5 kuşağı (`query_test.go`) yeni sorguları kendiliğinden tarar. **Kapsamla kesişme matristir:** saklı birim yalnız
>   `permission.Decide` anahtarın okumasını o birimin lokasyonunda bugün izin verirse sunulur (`shifts.unit` → `shift.read`,
>   `workhours.unit` → `workhours.read`, `panel.branch` → `employee.read`); aksi hâlde hata vermeden varsayılana düşer. **Varsayılan:**
>   tek lokasyonlu şube yöneticisi → o lokasyonun kendi birimi; çok lokasyonlu → **seçim yok** (`UnitChoice.Selected = false`: her kapsamlı
>   okuma boş, seçici açılır — kapsamın ilk lokasyonu asla); merkez ve sahip → `ListPanelUnits`'in ilk satırı (ilk lokasyonun kendi
>   birimi). Varsayılan da matristen geçer, yani hiçbir zaman kapsam dışı değildir; bilinmeyen rol/kip, kapsamı boş şube yöneticisi,
>   birimi olmayan işletme → seçim yok. `panel.branch` aynı kurala yalnız lokasyonlar üzerinde uyar (şube bir lokasyondur); merkezin onu
>   okuyup okumayacağı M17-04'ündür. **Tercih yetki değildir:** okuyucu hiçbir okumayı açmaz; sayfa her istekte kapsamla süzer (M17-04).
> - **Değer biçimleri** (Go'da doğrulanır, DB yalnız nesne ve boyut): birim `{"location": id}` ya da `{"location": id, "department": id}`
>   (M17-08'in çifti; `panel.branch`'te departman yok); sütunlar `{"columns": {"<ad>": true|false, …}}` — en çok 32 ad, her biri
>   `^[a-z][a-z0-9_]{0,31}$`. Haritanın anmadığı sütun ızgaranın varsayılanını korur; **sütun sözlüğü ızgaranındır** (M17-16, M17-34),
>   bu kart yalnız biçimi sabitler. Okuma **tam** eşleşir: alan adları birebir (`location`, yalnız birim anahtarlarında isteğe bağlı
>   `department`, `columns` — `encoding/json`'un büyük/küçük harf duyarsız eşleşmesi kullanılmaz), her id kanonik küçük harfli uuid
>   metni (`uuid.Parse(s).String() == s`; `urn:uuid:`, süslü parantez, büyük harf okunmaz), her sütun değeri bir JSON boolean'ı (`null`
>   false değildir); bilinmeyen alan, fazladan veri ya da bunların dışındaki her biçim "saklı değer yok" sayılır (denetim düzeltmesi,
>   2026-12-12). Yinelenen anahtar okuyucuya ulaşmaz: jsonb saklarken sonuncuyu tutar. Yazıcı
>   (`SetUnit`) okuyucunun sunmayacağı birimi — kapsam dışı, başka işletmenin, artık olmayan — **tek cevapla** reddeder
>   (`ErrPreferenceRefused`; cevap kapsam dışı birimin varlığını söylemez) ve hiçbir şey yazmaz.
> - **Aktör işareti ve audit yok:** yazma, çağıranın kendi satırında tek ifadedir ve bu tablo için işareti okuyan tetikleyici yoktur
>   (okuyanı olmayan işaret hiçbir şeyi bağlamaz — M17-05 notu); tercih kimsenin verisini değiştirmez, `audit_log` satırı yazılmaz.
> - **Arayüz bu kartta yok.** "Dokunulan dosyalar"daki `internal/handler/*` (seçici ve sütun menüsü) tüketici kartlarındadır:
>   M17-04 (`panel.branch` — başlıktaki şube seçici), M17-16 (`shifts.unit`, `shifts.columns`), M17-34 (`workhours.unit`,
>   `workhours.columns`). Bu kartın tüketicisi olmayan bir ekran kurmak, sözlüğü ve kapsam süzgecini (M17-04) önceden varsaymak olurdu.
> - **Testler.** `internal/db/adminpreferences_test.go`: `TestAdminPreferences00128_TheFiveAndTheReach`,
>   `TestRLS_AdminPreferences_TenantIsolation` (filtresiz; `WITH CHECK` `RETURNING`'siz bir INSERT'le tek başına ölçülür),
>   `TestAdminPreferences00128_TheKeySetAndTheSizeAreTheDatabases` (kapalı küme dışı anahtar, 2 049 baytlık ve 100 011 baytlık değer,
>   nesne olmayan değer — olumlu kontroller: beş anahtar, tam 2 048 bayt, Go yazıcısının en geniş değeri),
>   `TestAdminPreferences00128_TheAppWritesTheValueAloneAndTheClockIsTheDatabases`,
>   `TestAdminPreferences00128_TheMemberIsOfTheRowsBusinessAndIsKept`, `TestAdminPreferences00128_OpensWithASecondsLockTimeout`,
>   `TestAdminPreferences00128_TheDownAndTheUp`. `internal/adminauth`: `TestChooseUnit_TheStoredUnitWhileTheMatrixAllowsItElseTheScopesDefault`,
>   `TestChooseUnit_ABranchIsAVenue`, `TestUnitKeys_EachHasTheReadItsPageMakes`, `TestPreferenceKeys_AreThe00128CheckExactly`,
>   `TestUnitValue_OnlyTheShapeTheWriterWritesIsRead`, `TestColumnsValue_AShortListOfShortNames`,
>   `TestPreferences_ARequestWithoutAVerifiedActorOrAKnownKeyIsRefusedBeforeTheDatabase` ve gerçek Postgres:
>   `TestPreferencesDB_ANarrowedScopeFallsBackAndNeverOffersTheOldChoice` (kabul kriteri: {L1, L2} → saklı L2 departmanı; {L1} → L1;
>   {L1, L3} → seçim yok; L2 geri → saklı seçim; kapsam satırı yok → seçim yok; satır hiç değişmez), `TestPreferencesDB_TheDefaults`,
>   `TestPreferencesDB_TheWriterRefusesWhatTheReaderWouldNotOffer`, `TestPreferencesDB_OneMembershipsChoiceIsItsOwn`.
> - **Envanter kayıtları.** `cmd/tappa/storekeyshape_test.go`: sorgu dosyası 36 → 37, üretilmiş dosya 37 → 38, adlı sorgu 353 → 356, üç
>   imza `storeSurface`'te (`ReadAdminPreference` üyenin kendi jsonb değerini bayt olarak döndürür — anahtar ya da özet değil; hiçbiri
>   tanımcı çağırmaz). `internal/db`: `privCatalogAllowed` (beş satır), `m11schema_test.go` (tablo ve fonksiyon), `operatorplaques_test.go`
>   (`opAtVersionSkips[128]`), `identitypassword_test.go` (`laterDownLocks`), `rls_test.go` (yorum). `employeeLocationReaders`'a girmez
>   (sorgular `employees`'i anmaz). `internal/config/secretfields_test.go`: `keyFieldExemptions`'a üç satır — sqlc'nin `Key` alanları
>   (`store.AdminPreference`, `ReadAdminPreferenceParams`, `WriteAdminPreferenceParams`) kapalı kümeden bir tercih **adıdır**, sır değil
>   (kartın sütun adı `key` korundu).
> - **Devir notları.**
>   - **M17-04:** başlıktaki şube seçici `Preferences.Unit(ctx, resolved, PrefPanelBranch)` okur; okuma hatası kapsam okuma hatası gibi
>     503'tür; `Selected = false` her kapsamlı listeyi boş yapar. Tercih yazan uç (`SetUnit`/`SetColumns`) yeni bir panel yazmasıdır:
>     ADR 0025'e göre `mountWriting`'in ana grubundadır (askıda reddedilir); istisna listesini genişletmek kullanıcıya sorulur.
>   - **M17-16 / M17-34:** seçicinin gösterdiği birim listesi kapsamla **sorguda** süzülür (M17-04'ün kuralı); `ListPanelUnits` süzülmemiş
>     listedir ve çizilmez. Sütun adları ızgaranın sözlüğüdür; bu kartın biçimine (≤ 32 ad, `^[a-z][a-z0-9_]{0,31}$`) uyar.
>   - **M16-61 / Q13 (işletme silmesi):** `admin_preferences` satırları `admin_users`'ı `RESTRICT` ile tutar; silme yolu onları adıyla siler.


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
- **Varsayılanın tanımı.** Saklı değer geçersizse varsayılan şöyledir:
  - kapsamı tek lokasyon olan şube yöneticisinde o lokasyondur;
  - birden çok kapsamı olanda **seçim yoktur**, yani M17-03'e göre her kapsamlı okuma boştur ve seçici açılır;
  - merkez ve sahipte ilk birimdir.

  Varsayılan hiçbir zaman kapsam dışı bir birim değildir.

**Dokunulan dosyalar ve tablolar.**
- `db/migrations/<yeni>_remember_manager_preferences.sql`
- `db/queries/adminpreferences.sql` (yeni; okuma + `ON CONFLICT … DO UPDATE` ile tek ifadeli yazma)
- `internal/adminauth` ya da tercih paketi (kapsamla kesişen okuma)
- `internal/handler/*` (birim seçicisi ve sütun menüsü; kullanıcıları M17-04, M17-16 ve M17-34'te)
- `internal/db/privcatalog_test.go`

**Kabul kriterleri.**
- §6 beşlisi, dar `GRANT`, filtresiz RLS testi, `privCatalogAllowed`.
- Kapalı anahtar kümesi dışındaki bir anahtar ve boyut sınırını aşan değer DB'de reddediliyor.
- Kapsamı daralan yöneticinin saklı birimi okunduğunda kapsam dışıysa okuyucu yukarıdaki varsayılana düşüyor: tek kapsamda o
  lokasyon, çok kapsamda seçim yok ve boş okuma (testli).

**D testleri.** —

**Tuzaklar.**
- Tercih bir yetki değildir. Saklı bir birim hiçbir okumayı açmaz; kapsam her istekte M17-04'ün süzgecinden geçer.

## M17-11 — Faz A kapanışı

- **Bağımlılık:** M17-03 … M17-10, M17-49, M17-50, M17-51
- **Kırmızı çizgi:** hepsi (faz diff'i)
- **Araç:** yapıcı + agent `tappa-security-auditor` (faz diff'inin tamamı) · **Mercek: iki**
- **Commit:** `chore(m17): close phase A`

> **Devir notu (2026-12-14, M17-04'ten).**
> - **Binary geri almanın ön koşulu.** 00136'nın Down'ı bir kemerdir (herhangi bir `locations` satırı varken 55000); asıl kontrol
>   buradadır: M17-04 öncesi bir binary'ye dönmeden önce `SELECT count(*) FROM admin_users WHERE scope_mode = 'locations'` sıfır
>   olmalıdır (eski binary kapsamı bilmez ve şube yöneticisine bütün işletmeyi gösterir). Çıkış yolu `deploy/README.md`'nin M17-04
>   bölümündedir.
> - **Q84 ölçümü** (`deploy/README.md` → M17-04, bekleyen ops adımı) canlıya çıkıştan önce yapılmış olmalı.
> - **Golden'lar:** M17-04 yeni golden eklemedi (kart düzeltmesi 2026-12-14); bu kartın *"M17-04'ün eklediği golden'lar"* maddesi
>   şube görünümünün davranış testleriyle okunur.
> - **Yapılmadı (M17-04'ten):** eski nesil kapsam satırı yüzünden silinemeyen şubede ekran yöneticiyi adlandırmıyor.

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
  - Kriter 1'in eş mekân kolu #6'nın cevabıyla karşılanır (kullanıcı kararı 2026-12-09: (a) — bağlı yöneticinin eş mekân öz
    kaydı girilemez; ADR 0037 §13). #3, #6, #7, #22 ve #23 cevaplandı; kapanış bu cevapların her birinin kendi kartında
    uygulandığını denetler (M17-07, M17-49, M17-50, M17-04).
  - Backlog T148 satırı orkestratörce kapatılır.
- **Kişisel veri sevk kapısı:** kişisel tablo silme ve anonimleştirme yollarına girmeden (M16-61 ve Q13; M16-61 bugün `todo` —
  `m16-mobil.md`) üretime çıkmaz. M17-05'in kabul kriteri denetlendi; değilse Faz A `main`'e birleştirilmez.
- CLAUDE.md §3 (yeni paketler) ve §7 (kişisel veri) güncel. §6'nın tenant kapsamsız tablo listesi değişmedi (doğrulandı).
- Migration'lar yalnız genişletiyor. Eski ikili yeni şemada çalışıyor; expand/contract notu `deploy/README.md`'ye.
- **Binary geri alma ön koşulu** (`deploy/README.md`, bu kart yazar). Eski binary kapsamı bilmez ve şube yöneticisine her şeyi
  gösterir. Bu yüzden M17-04'ün altına geri dönmeden önce:
  - **her** `locations` kipli satır sayılır, durumdan ve `unlinked_at`'ten bağımsız (yüklem yalnız `scope_mode = 'locations'`,
    runbook'un sorgusu). Devre dışı ya da bağı çözülmüş bir satır da
    eski binary altında yeniden etkinleştirilip ya da canlandırılıp her şeyi gören bir yöneticiye dönebilir;
  - her satır için **tek çare**: devre dışı bırak + oturumlarını iptal et + o tenant'ın `audit_log`'una bir satır. `all`'a
    dönüştürmek çare değildir: bir genişletmedir ve kip yönetimi yalnız sahibindir;
  - bu yöneticiler ileri deploy'a kadar yeniden etkinleştirilmez.

  M17-04'ün `Down` reddi bu ön koşulun **kemeridir**, kendisi değil (M17-04).
  - **Adlandırılmış limit:** *"yeniden etkinleştirilmez"* eski binary altında zorlanmaz. Sahip eski arayüzden *Enable* diyebilir.
    Davet kabulü reddedilmiş bir satırı `active` yapar (`00085:766-778`); M17-03'ün tetikleyicisi şemada durduğu için satır
    `locations` olur, ama eski binary kipi okumaz. Bu operasyonel bir kuraldır. Runbook bunu yazar: geri alma süresince hiçbir
    işletmede yönetici daveti yok, yönetici etkinleştirme yok.
- **Ops rollerinin üyelikleri (M17-05 denetim turu 1, 2026-12-10):** Faz A `main`'e birleştirilmeden önce üretimde `tappa_readonly` ve
  `tappa_readwrite`'ın rol üyelikleri (`pg_auth_members`; ör. `pg_read_all_data`, `pg_write_all_data`) ölçülür. `00123`'ün son kontrolü
  `has_table_privilege` ile üyelik yoluyla gelen yetkiyi de sayar ve kişisel tabloda bu rollere bir yetki kalırsa reddeder; böyle bir üyelik
  deploy'un migration adımını durdurur. Üyelik varsa birleştirmeden önce kullanıcıya sorulur (üyeliği kaldırmak ADR 0048/0051'in operatör
  kapısıdır).
- `state.md` M17 satırı: *"Faz A bitti"* (orkestratör).

> **Kart düzeltmesi (2026-12-19, M17-11 hazırlık geçişi).** Yukarıdaki devir notunun *"M17-04 yeni golden eklemedi"* maddesi
> eskidi: M17-04 2026-12-15'te `internal/handler/testdata/m1704/` altına 12 golden ekledi
> (`TestScopeGolden_OwnerAndHeadOfficeAnswerAsBeforeTheCard`, `internal/handler/scopegolden_test.go`). Golden'lar `0adbb591`
> ağacından yazıldı. Sahip ve merkez yönetici için beş bölüm: kişi listesi, kişi kartı, onay kuyruğu, talep kuyruğu, manuel form ve
> Locations. M17-07 iki kart golden'ında adlandırılmış tek bir düzeltme yaptı. Aşağıdaki golden maddesi bu golden'larla okunur.

### Kapanış — M17-11

> **Hazırlık geçişi (2026-12-19, M17-06 birleşmeden önce).** Kullanıcı kuralı (2026-12-19): bu makinede test, build, vet, redline,
> DB kabı ve `TAPPA_PRIVCATALOG_DUMP` koşulmaz. Ölçüm isteyen maddeler **CI koşusundan** doldurulur. Okuyarak yapılabilenler okunarak
> yapıldı.
>
> **Kapanış geçişi (2026-12-20, M17-06 birleşmiş, HEAD `af65689b`).** Yer tutucular CI koşusu **50564282850**'den dolduruldu; günlük
> `gh run view 50564282850 --log` ile okundu ve grep'lendi. **Kanıtın sınırı (adlandırılmış):** CI `go test`'i `-v`'siz koşar, yani
> günlükte yalnız paket satırları vardır (`ok <paket> <süre>`), tek tek test adları ve `SKIP` satırları yoktur. Aşağıda bir testin
> *"geçti"* sayılması üç olguya dayanır: (1) test kodda adıyla var (bu geçişte her ad arandı); (2) paketi CI'da `ok`; (3) testin
> kodda okunan her atlama yolu CI'nın kurduğu bir ortama bağlı (`DATABASE_URL`, `DATABASE_MIGRATE_URL`, `make css`, `make seed` —
> dördü de koşuda var). Bir testin atlanmadığı günlükten değil, bu okumadan çıkar.

**1. Büyük koşu (bir kez, birleşik dalda).** CI koşusu **50564282850** — https://github.com/atknatk/tappa/actions/runs/50564282850 ·
commit `af65689b` · `push` · sonuç **success** · süre **27 dk 49 sn** (01:19:54 → 01:47:43 UTC, 2026-12-20). İki iş: `check` (27 dk 25 sn,
success) ve `android` (2 dk 17 sn, success). `check` işinin `.github/workflows/ci.yml`'deki `make` hedefleri sırayla: `make tools`,
`make css`, `make up`, `make migrate` (*"goose: successfully migrated database to version: 141"*), `make seed`, **`make check`**,
`make check-sandbox`, `make restore-check`, **`make audit`**.
- `go test -race ./...` — `make check`'in `test` hedefi koştu: `go test -race -count=1 -timeout=30m ./...`. Sonuç **54 paket `ok`,
  6 paket `[no test files]`, 0 `FAIL`** (günlükte `FAIL` geçmiyor). Uzun paketler: `internal/db` 701.857s, `internal/handler` 572.152s,
  `cmd/tappa` 270.534s.
- `make check` — `fmt` (`gofmt -w -s` + `templ fmt`: *"count=76 errors=0 changed=0"*) → `gen` (`templ generate`, `sqlc generate`) →
  `lint` (`go vet ./...`, `staticcheck@2025.1.1`) → `test` → `git diff --exit-code`; *"gen/fmt ciktisi commit edilmemis"* satırı
  günlükte yok, yani üretilen dosyalar commit'liydi. Adım 01:21:37 → 01:42:18 (~20 dk 41 sn).
- `make check-sandbox` — `-tags sandbox` ile vet + staticcheck ve beş paket `ok` (`internal/config`, `internal/oauth`,
  `internal/sandbox`, `cmd/tappa`, `cmd/tappa/scripttest`).
- `make restore-check` — *"restore-chain: [12 s] PASS: backup -> B YOLU restore -> counter step -> pg-restore-verify.sh exit 0"*.
- `make audit` — govulncheck: *"No vulnerabilities found."* / *"Your code is affected by 0 vulnerabilities."* (içe aktarılan
  paketlerde 2, modüllerde 4 açık var, kod onları çağırmıyor). Son satır: *"audit: govulncheck exit=0 - redline-check exit=0"*.
- `bash scripts/redline-check.sh` — ayrı bir CI adımı **yoktur**; `make audit`'in içinde `./scripts/redline-check.sh` olarak koştu.
  Betik temiz kurallarda sessizdir, yalnız `WARN` ve `FAIL` basar. Günlükte **hiç `FAIL` yok**; `WARN` satırları muafiyet bildirimleri:
  R1 (yola sınırlı muafiyet, ADR 0012), R4 (Go tarafında sayaç karşılaştırması, bilgi), R5 (tenant kapsamsız tabloların muafiyetleri;
  listede Faz A tablosu yok), R5b (00058'in Down politikası; statik DDL'i pinli migration'lar, listede Faz A'dan yalnız `00123`, *"revoke×2"*),
  R7, R7d. R2, R3, R5c, R5d, R6, R7b, R7c, R7K ve marka taraması **B1** (`Tappa` kullanıcı metninde) satır basmadı, yani temiz. Kapanış
  satırı: *"mekanik tarama temiz. (kanit degil — derin denetim icin tappa-security-auditor)"*.
- `android` işi: personel uygulaması ve röle JVM testleri, her `testsuite`'te `failures="0" errors="0"`.

**2. `privCatalogAllowed` (T137).** Döküm (`TAPPA_PRIVCATALOG_DUMP=1`) **koşulmadı** ve koşulmayacak (kullanıcı kuralı). **Yerine geçen
kanıt (adlandırılmış ikame):** `internal/db`'nin `TestPrivCatalog_TheWholeCatalogueIsTheAllowlist` testi etkin kataloğu (her rolün
ilişki, tablo, sütun, dizi, fonksiyon ve şema yetkisi, RLS anahtarları) `privCatalogAllowed` ile **satır satır eşitlik** olarak
karşılaştırır; fazla ya da eksik her satır `t.Errorf`'tur. CI'da atlanamaz: `opOwnerDSN` yalnız `DATABASE_MIGRATE_URL` yoksa atlar (CI'da
set), `privCatalogPremise` dar kurulmuş DB'de `CI` ortam değişkeni doluyken `Skipf` değil `Fatalf` verir (GitHub Actions `CI=true`
koyar). `internal/db` paketi `ok` (701.857s) → test geçti → **etkin katalog listeye eşittir**. Bu bir dökümü okumanın yerini tutar,
çünkü listenin kendisi dökümden alınmış ve satır satır okunmuş metindir; eksik kalan yalnız *"dökümün kendisinin bu koşuda basılması"*dır.
Faz A'nın listeye eklediği satırlar (`git diff 14ce6593..HEAD -- internal/db/privcatalog_test.go`, satır satır okundu; hepsi bilinçli ve
listenin başlık yorumunda migration'ıyla adlandırılmış):
- **8 tablo** (`rel … rls=enable,force`, hepsi `tappa_owner`'ın): `admin_user_scopes` (00122), `positions`, `company_labels`,
  `employment_type_labels`, `employee_personal_details`, `employee_pay_periods` (00123), `employee_unit_assignments` (00127),
  `admin_preferences` (00128). Sütun yetkileri yalnız `tappa_app`'a; `employee_personal_details`'te başka rol yok (K6);
  `employee_unit_assignments`'ta UPDATE/DELETE yok (yalnız ekleme); tablo düzeyi `DELETE` yalnız `admin_user_scopes`, `company_labels`,
  `positions`'ta.
- **14 fonksiyon** (hepsi `definer=false execute=-`, tetikleyici fonksiyonu): `admin_user_scopes_take_the_generation`,
  `admin_users_scope_mode_follows_role` (00122); `admin_user_scopes_need_an_owner`, `admin_users_widening_needs_an_owner` (00126);
  `employee_unit_assignments_name_the_actor` (00127); `admin_preferences_stamp_updated_at` (00128);
  `employees_record_the_manager_link`, `employees_belt_the_own_card`, `employee_pay_periods_belt_the_own_card` (00132);
  `tappa_check_manual_transaction` (00133); `employees_the_link_needs_an_owner` (00135); `employees_archive_safety_net` (00137);
  `employees_keep_the_returned_mark` (00139); `employees_require_the_returned_mark` (00141). Sayım **doğru**: 14 fonksiyon, 8 tablo
  (her adın `CREATE FUNCTION`/`CREATE TABLE`'ı tek migration'da bulundu).
- **1 eklenti:** `extension btree_gist schema=public` (00123, Q78 (a)).
- **Değişen 2 satır:** `admin_users` `tappa_app` SELECT'ine `scope_mode,scope_gen`, UPDATE'ine `scope_mode` (00122);
  `employees` `tappa_opdefiner` SELECT'ine `returned_at` (00140).
- Gövdesi değişen dört fonksiyon (`tappa_check_transaction_review`, `tappa_check_punch_claim_decision`, `tappa_employee_is_billable`,
  `op_read_tenant_billing`) yeni satır getirmez; Faz A dizi yaratmaz (okundu, hazırlık geçişi).

**3. Golden'lar (sahibi tek, yöneticisiz işletme).** Dört golden test dosyasında `Skip` yok (grep'lendi), yani atlama yolları yok;
paketleri CI'da `ok`.
- Holdingless: `TestHoldinglessPanels_AreByteIdenticalToTheGolden` (`web/templates/pages/holdingless_golden_test.go`; paket `ok` 1.048s)
  ve `TestHoldinglessViews_AreByteIdenticalToTheGolden` (`internal/handler/holdingless_view_golden_test.go`; paket `ok` 572.152s) — geçti.
- M17-04: `TestScopeGolden_OwnerAndHeadOfficeAnswerAsBeforeTheCard` (`internal/handler/scopegolden_test.go`) — geçti. On iki golden
  (`internal/handler/testdata/m1704/`, beş bölüm × sahip/merkez + kart × sahip/merkez) `18fbca50`'de (M17-04) doğdu. O günden beri
  **yalnız** `3dcb3a51` (M17-07) onlara dokundu: `card-owner.html` ve `card-headoffice.html`, birer satır (dosyalar tek satırdır). Bu
  değişiklik test başlığında adlandırılmıştır: *"ONE NAMED EDIT SINCE (M17-07, 2026-12-15)"* — deaktivasyon cümlesi *"Asks first. It
  cannot be undone afterwards."* → *"Asks first, and asks for their last working day."*, ölçülen fark tam 5 bayt. Öteki on golden
  `18fbca50`'den beri bayt bayt aynı (`git log 3dcb3a51..HEAD -- internal/handler/testdata/m1704` boş).
- M17-06: `TestCardGolden_ThePeoplePageWithTheCardWired` (`internal/handler/cardgolden_test.go`) — geçti. İki golden
  (`testdata/m1706/people-wired-owner.html`, `card-wired-owner.html`) CI'nın bastığı satırdan `110667e4`'te commit'lendi; golden eksikse
  test atlamaz, kırmızıdır.
- ✅ **M17-06'ya not — çözüldü.** M17-06 m1704 golden'larına **hiç dokunmadı** (`259c9c0a`, `728c9618`, `110667e4`, `db7ff013`'ün hiçbiri
  `testdata/m1704`'ü değiştirmez; `728c9618` yalnız `scopegolden_test.go`'ya seçenek alan bir yardımcı ekledi, `scopeGoldenPanelWith`).
  Kartın kişi listesi ve kişi kartı bağlanmamış hâliyle m1704'te aynen durur, bağlanmış hâli m1706'nın ayrı golden'ıdır. Yeniden
  üretilen golden yok.
- Golden'ı olmayan sayfa için "aynı" yazılmaz.

**4. Rota envanteri.** `TestRouteInventory_EveryPanelRouteIsInExactlyOneClass` (`cmd/tappa/approuter_test.go:787`) — geçti (paket
`cmd/tappa` `ok` 270.534s; testin tek erken çıkışı bir `Fatal` öncülüdür, atlama yok). M17-06'nın rotaları ve sınıfları
(`internal/handler/scope.go` → `routeScopes`):

| Rota | Yöntem | Sınıf |
|---|---|---|
| `/admin/employees/card` (`employeeCardHref`) | GET | `scoped` — görünümdeki kişi |
| `/admin/employees/card/edit` (`employeeCardEditHref`) | GET | `head-office` |
| `/admin/employees/lists` (`employeeListsHref`) | GET + POST | `head-office` |
| `/admin/employees/card/name`, `/employment`, `/personal`, `/pay-type` | POST | `head-office` |

M17-07'nin `/admin/employees/unarchive`'i de `head-office` POST'tur. Sınıflanmamış rota herkese 500'dür, yani testin yeşili Faz A'nın
eklediği her rotanın sınıflandığını söyler.

**5. ADR 0037 §10 kabul kriterleri — eşleme doğrulandı (okunarak, 2026-12-19; CI ile, 2026-12-20).** Kartlar M17-49 (`4c072d96`;
00129–00133), M17-50 (`b2473ed8` + CLAUDE.md `5c1c87a3`; 00134) ve M17-51 (`54a2a025`; 00135). Aşağıdaki her test adı kodda var (bu
geçişte yeniden arandı; `TestManagerLinkOwner00135_*` beş test). Testlerin paketleri CI'da `ok`: `internal/db`, `internal/domain/review`,
`internal/domain/claim`, `internal/domain/manual`, `internal/domain/tenant`, `internal/handler`, `internal/domain/tap`,
`internal/domain/ledger`. DB testlerinin bu dosyalarda okunan tek atlama yolu `DATABASE_URL`/`DATABASE_MIGRATE_URL` eksikliğidir (CI'da
ikisi de set).

| §10 | Kriter | Kart | Testler (dosya) |
|---|---|---|---|
| 1 | Bağlı yönetici iki karar yolunda reddedilir, elle girişi `flag`; alan katmanı ve tetikleyici | M17-49 (tetikleyici) + M17-50 (alan) | tetikleyici: `TestSelfDecisions00133_ThreePathsTwoRolesLinkedAndUnlinked` (`internal/db/managerlink_test.go`); alan: `TestReviewDB_ALinkedManagerDecidesNoRecordOfTheirOwn`, `TestReviewDB_TheRecordsOwnPersonsLoginIsNoOtherApprover` (`internal/domain/review`), `TestDecideDB_TheSelfDecisionCheckFiresOnlyOnAForgedIdentity` (`internal/domain/claim`), `TestManualVerdictDB_HeadOfficeWritesOkTheRestWaits` (`internal/domain/manual`). Eş mekân kolu #6 → (a): `TestSelfDecisions00133_HoldingManualRecords`, `TestManualVerdictDB_APartnerVenueIsOkOrNothing` |
| 2 | Bağlı sahip üç yolda geçer, `self_decided: true` | M17-50 | `self_decided` damgası üç dosyada: `internal/domain/review/review_db_test.go`, `internal/domain/manual/verdict_db_test.go`, `internal/domain/claim/headoffice_db_test.go` (`TestDecideDB_ALinkedOwnerDecidesTheirOwnClaimStamped`); sahibin dar istisnası (#24): `TestFourEyes00134_TheOwnersNarrowException`, `TestReviewDB_TheOwnersNarrowExceptionIsStamped` |
| 3 | Bağsız hesabın davranışı aynı | M17-49 | `TestSelfDecisions00133_ThreePathsTwoRolesLinkedAndUnlinked`, `TestOwnCardBelt00132_AnUnlinkedRowAndTheTapPathNeverEnterIt` (`internal/db/managerlink_test.go`); `TestSeed_WritesNoLinkNoPayPeriodAndNoProtectedField` |
| 4 | Bağı yalnız iki pinli ifade yazar; her değişim DB izi bırakır | M17-49 (iz, 00132) + M17-51 (iki yazıcı, 00135) | `TestManagerLink_TheTwoWritersAreTheOnlyOnes`, `TestManagerLinkOwner00135_*` (`internal/db/managerlinkowner_test.go`); iz: `employees_manager_link_born` / `_changed` (`managerlink_test.go`) |
| 5 | Reddedilen deneme kayıt yazmadan tek audit satırı | M17-50 | `TestReviewDB_TheDatabasesRefusalIsTrailedToo`, `TestManualVerdictDB_TheTriggersRefusalIsMappedAndTrailedAsTheDatabases`, `TestManualVerdictDB_PreviewTrailsAnOwnRecordRefusal`, `TestDecideDB_ALinkWrittenAfterTheGateIsStillRefusedAndTrailed` |
| 6 | Rules cümlesi davranışla aynı | M17-51 | `TestRulesScreen_TheSelfReviewSentenceIsWhatMatchDoes` (`internal/domain/tenant`), `TestRulesScreen_EveryRungDrawsItsPromiseAndNoneIsPlanned`, `TestManagersForm_TheLinkSentenceIsInTheFormAndNowhereElse` (`internal/handler`) |
| 7 | Tap motoru, uç durum ve panelin politika motorunu çağırmadığı testler değişmez | M17-49'un adlandırdıkları + bu kartın tam koşusu | `TestDecide_DirectionNilForNonRecordVerdicts` (`internal/domain/tap`, `ok` 85.261s), `TestEndpointState_NeverPaysAVerdictItDoesNotKNOW` (`internal/domain/ledger`, `ok` 51.405s), `TestPanel_CallsThePolicyEngineNowhere` (`internal/handler`, `ok` 572.152s) — CI koşusu 50564282850, `af65689b`, **success**; üçü de DB'siz, atlama yolu yok |

- Kullanıcı cevaplarının uygulandığı kartlar (okundu): #3 → M17-07, #6 → M17-49/M17-50 (ADR 0037 §13), #7 → M17-50,
  #22 → M17-04, #23 → M17-04.
- **T148:** `docs/backlog.md`'de 2026-12-14'te kapatılmış (ADR 0037 §14). Yeni bir işlem gerekmedi.

**6. Kişisel veri sevk kapısı — KAPALI (2026-12-19 okundu, 2026-12-20 yeniden okundu).** M16-61 `todo` (`state.md`, `m16-mobil.md`).
Hiçbir dalda migration'ı yok: bütün uzak dallarda `identity_erase_member` yalnız `m16-55-business-deletion`'ın 00121'inde bir yorumda
geçiyor. Q13 açık. M17-05'in kabul kriteri yerinde (`employee_personal_details` sevk kapısının arkasında; Q13 ve M16-61 kartında tarihli
notlar). **Faz A `main`'e birleştirilmez.**

**7. CLAUDE.md.**
- §6'nın tenant kapsamsız tablo paragrafı `origin/main` ile bayt bayt aynı. Faz A'nın 8 tablosunun hepsi `tenant_id` taşır;
  `scripts/redline-check.sh`'a yeni muafiyet eklenmedi (CI'daki R5 `WARN` listesinde Faz A tablosu yok).
- §3'te Faz A'nın iki yeni paketi var (`internal/permission`, `internal/domain/workweek`). Hazırlık geçişinin adını saydığı dört dosya
  artık §3'te: `internal/domain/tenant/managerlink.go` (M17-51), `internal/domain/tenant/unarchive.go` (M17-07),
  `internal/domain/manual/verdict.go` (M17-50) ve `internal/adminauth/scope.go` (M17-03) — `ea0cec04` ekledi; `af65689b` `VerdictFor`
  satırını düzeltti (aktif üyeliği olmayan yazar `flag` değil ret: `ErrWriterUnresolved`). M17-06'nın satırları (`internal/handler`'da
  `employeecard.go` ve `employeecardpersonal.go`, `internal/domain/tenant`'ta `card.go`) M17-06'nın kendi commit'i `728c9618`'dedir
  (`git blame`), bu iki commit'te değil.
- §7'nin kişisel alan listesi artık ADR 0052 K6'nın *"bu alanlar"*ının tamamı: kimlik kartı ve pasaport numarası, doğum tarihi, cinsiyet,
  uyruk, adres, telefonlar, **takma ad, tebrik dili ve tebrik bayrağı** (`ea0cec04`; K6'nın kayıtlı kararını uygular). Redline R7K'nın
  tetikleyici kümesi `greetings_?enabled`'ı tarar (`R7K_TRIGGERS`, aynı commit).
- ✅ **Gözlem — çözüldü.** Hazırlık geçişinin *"ADR 0052 K6'nın bu alanlar'ı takma adı, tebrik dilini ve bayrağını da sayar; bu üçü §7'de
  yok"* gözlemi `ea0cec04`'le kapandı: üçü §7'de ve R7K'da. Kullanıcıya soru gerekmedi, çünkü karar K6'da zaten kayıtlıydı.

**8. Migration'lar yalnız genişletiyor — sonuç (okundu).** Ayrıntı: `deploy/README.md` → *"M17-11 — Faz A"*. Hiçbir Up sütun
düşürmüyor ya da daraltmıyor; var olan sütuna `NOT NULL` eklemiyor; `tappa_app`'ın var olan yetkisini almıyor (CI'daki katalog eşitliği,
madde 2, bunu yetki düzeyinde de doğrular: değişen iki satır yalnız genişler). Eski binary yeni şemada çalışıyor. **Adlandırılmış
istisnalar:**
- **00136** (DEFAULT `locations`) ve **00122**'nin canlanma kuralı: güvenlik — geri alma ön koşulu.
- **00126:** eski binary'nin *Make owner*'ı her işletmede reddedilir.
- **00137** ve **00132:** bağlı satırın arşivi ve kişi düzeyinde `day_cutoff` reddedilir.
- **00133/00134:** bazı manuel kayıt ve kararlar reddedilir, eski binary'de 500.
- **00122/00127'nin RESTRICT'leri:** şube ve departman silmesi *"in use"* olur.
- **00127/00135:** geri alma süresince birim geçmişi ve bağ taşıması boşluğu.

Hepsi kapalı başarısızlıktır, yani sızıntı değildir; 00136 ve 00122 bunun dışındadır. **Mekanik bir geri alma engeli yok.** Şema geri
alınmaz (Down'lar veriye göre reddeder); geri dönüş binary'nindir.

**9. Binary geri alma ön koşulu — yazıldı ve faz denetiminde genişledi.** `deploy/README.md` → *"🔴 Binary geri alma ön koşulu"*: her
`locations` satırının sayımı; tek çare (devre dışı + oturum iptali + `audit_log`); doğrulama; ileri deploy'a kadar yeniden etkinleştirme
yok; adlandırılmış limit ve operasyonel kural. M17-04 ve M17-05 bölümlerindeki eski *"`all` yapmak"* çıkışı kaldırıldı.
- **Bekleyen yönetici davetleri de iptal edilir (`ea0cec04`, faz denetiminin ORTA bulgusu).** Geri almadan önce yollanmış bir davet 7 gün
  geçerlidir ve eski binary altında kabul edilebilir; satır `locations` doğar ama eski binary kipi okumaz. Ön koşul artık
  `role = 'manager' AND used_at IS NULL AND cancelled_at IS NULL AND expires_at > now()` davetlerini iptal eder (tenant başına bir
  `admin.invite.cancelled` satırı) ve doğrulamada üçüncü bir sayı olarak sıfırlarını ister. `af65689b`: blok `lock_timeout` ya da
  kilitlenmeyle (40P01) düşerse işlem bütünüyle geri alınmıştır, aynı blok yeniden koşulur.
- **`Staff.Move` bağlı yöneticinin kendi satırını reddeder (`ea0cec04`, faz denetiminin ORTA bulgusu).** `refuseOwnLinkedRow` →
  `ErrOwnLinkedRow`, panel cümlesi `own-linked-row-move` (500 değil); arşiv ve arşivden çıkarmayla aynı öz-karar kuralı (ADR 0052 M17-49
  notu madde 9). Sahip taşır.
- Ops SQL'i **ölçülmedi** (bu geçiş DB koşmadı). İlk kullanımdan önce geliştirme ya da kopya DB'de geri alınan bir işlemde denenir —
  kullanıcıda (aşağıdaki kapanış notu).

**10. Ops rollerinin üyelikleri — kullanıcıda.** Sorgu `deploy/README.md`'de (özyinelemeli `pg_auth_members`; `INHERIT FALSE`
halkaları da). Üretim ölçümü yapılmadı (bu oturumdan üretime erişim yok); `main` öncesi kullanıcı adımıdır.

**11. Faz kapanış güvenlik denetimi (2026-12-20) — ONAY.** `tappa-security-auditor` faz diff'inin tamamında (`14ce6593..HEAD`):
**KRİTİK yok, YÜKSEK yok.** İki ORTA bulgu `ea0cec04`'te düzeltildi: (1) binary geri alma ön koşulu bekleyen yönetici davetlerini
kapsamıyordu; (2) bağlı yönetici kendi satırını taşıyabiliyordu (`Staff.Move`). Üç DÜŞÜK bulgu da `ea0cec04`'te düzeltildi (commit
mesajından okunan adlarıyla): (a) kart sayfasının görünümsüz kişisel alan ve adres okumaları adlı sıra korumalı okuyuculardır ve bir
handler AST testi her çağrıyı görünümdeki `Card` ya da `Person` okumasına bağlar; (b) eklemenin işe giriş tarihi (`SetNewEmployeeHire`)
00132'nin öz-kart reddini `ErrOwnCardField` olarak adlandırır, ekleme formu cümleyle cevaplar (500 değil); (c) §7'nin kişisel alan
listesi takma adı, tebrik dilini ve bayrağını sayar, R7K `greetings_enabled`'ı tarar. **Üçüncü göz:** RED → `af65689b`'den sonra **ONAY**
(`af65689b`: şube yöneticisinin ekleme formundaki öz-kart reddi yalnız sahibi adlandıran ayrı bir cümle alır — onun eklemesi zorunlu
işe giriş tarihiyle deneme süresinde doğar, *"boş bırak"* çare değildir; `createEmployeeError`'ın öz-kart kolu çivilendi; §3'ün
`VerdictFor` satırı düzeltildi; geri alma bloğunun yeniden koşma notu). **Yan ürün — sıfırlama durması (T329), CI kırmızısı yüzünden
bulundu:** `3aee6182` + `7107fada` — bütçesi bitmiş bir alım sınırı artık yalnız havuz doluyken keser; iptal edilmiş alımın yeniden
bakması durur; kalan zamanlama bedeli ADR 0022'de ve T329'da adlandırıldı. Bu koşuda `internal/adminauth` (`ok` 197.049s) ve
`internal/handler` (`ok`) yeşil; T329'un CI doğrulaması bu koşudur. Denetim raporlarının kendisi depoda değildir; bulguların adları
commit mesajlarından ve ADR 0052'nin M17-49 notu madde 9'dan okundu.

#### `main` öncesi kontrol listesi — Faz A

`deploy/README.md`'deki listenin aynısıdır. Hepsi işaretlenmeden birleştirme yok.

- [ ] M17-02'nin üretim ölçümü (salt okuma, yalnız sayı).
- [ ] Q84: `scoped-access.sql` (sekiz kapsam yetkisi dışlanır + kişisel tablonun kalıcı istisnası; `ops/tappa-scoped-access` ucu
      `3385743e` ikisini de taşımıyor) ve üretimde M17-04'ün üç sorgusu.
- [ ] Ops rollerinin üyelikleri: özyinelemeli sorgu 0 satır.
- [ ] Kişisel veri kapısı: M16-61 ve Q13 `employee_personal_details`'i kapsıyor (bugün **kapalı**).
- [ ] Binary geri alma ön koşulu deploy'u yapacak kişide hazır (bekleyen davetlerin iptali dahil); deploy günü yönetici daveti yok.
- [ ] Migration numaraları: M16 Faz H 00118–00121'i ayırmış. `-allow-missing` yok: Faz H önce gider ya da dosyaları 00142+'ya
      yeniden numaralanır. M16-61 ve M16-56 numarayı commit anında ölçer.
- [x] Birleşik dalda (M17-06 dahil) CI yeşil — koşu 50564282850 (`af65689b`); bu bloğun yer tutucuları dolduruldu.
- [ ] Deploy günü: 00138 sorgusu (0) önce, M17-08 kapsama sorgusu rollout'tan hemen sonra.

**Orkestratöre kalan — kapandı (2026-12-20).** Yer tutucular dolduruldu (1–5, 9, 10; 10'un üretim ölçümü kullanıcıda). Faz diff'i
`tappa-security-auditor`'dan geçti (madde 11). ADR 0052'ye *"Faz A kapandı"* notu yazıldı. M17-04'ün *"yapılmadı"* maddesi backlog'da
**T330**. `state.md` güncellendi.

> **Faz A kapanış notu — üretim (2026-12-20).** Faz A kodda bitti ve CI'da yeşil (50564282850), ama **`main`'e birleştirilmez:
> kişisel veri sevk kapısı kapalıdır** (M16-61 `todo`, Q13 açık; `employee_personal_details` silme ve anonimleştirme yollarına girmeden
> üretime çıkmaz). Birleştirme bir deploy kararıdır ve kullanıcınındır. Kapı açılsa bile `main`'den önce kullanıcıya ait adımlar:
> 1. **M17-02'nin üretim ölçümü** — salt okuma, yalnız sayı (ertelendi, kullanıcı kararı 2026-12-10).
> 2. **Q84 ölçümü** — `ops/tappa-scoped-access` dalındaki `scoped-access.sql` değişikliği (kapsam/kip yazma yetkileri ve
>    `employees (admin_user_id)` UPDATE'i `tappa_readwrite`'a kopyalanmaz; kişisel tablonun kalıcı istisnası) ve üretimde M17-04'ün üç
>    sorgusu (`deploy/README.md` → M17-04).
> 3. **Ops rollerinin üyelikleri** — `tappa_readonly` / `tappa_readwrite` için özyinelemeli `pg_auth_members` sorgusu 0 satır olmalı;
>    satır varsa 00123'ün son kontrolü deploy'un migration adımını durdurur ve birleştirmeden önce kullanıcıya sorulur.
> 4. **Binary geri alma ön koşulu** — `deploy/README.md` → *"🔴 Binary geri alma ön koşulu"* deploy'u yapacak kişide hazır; ops SQL'i
>    bir kopya DB'de geri alınan işlemde bir kez denenmiş; deploy günü yönetici daveti yok.
> 5. **Migration numaraları** — ölçüldü (2026-12-20): `origin/main` 00117'de biter; bu dal 00117'den 00122'ye atlar (00122–00141);
>    M16 Faz H 00118–00121'i ayırmıştır (`m16-mobil.md` migration tablosu: M16-51 → 00118, 00119, 00120; M16-55 → 00121) ve
>    `origin/m16-55-business-deletion` dördünü de taşır (`origin/m16-51-staff-password`, `m16-52-password-signin`, `m16-store` ilk üçünü).
>    goose `-allow-missing`'siz koşar: Faz A önce giderse Faz H'nin dosyaları 00142+'ya yeniden numaralanır; Faz H önce giderse sıra
>    kendiliğinden tutar. `state.md`'nin M17-03 kaydı aynı kuralı yazar.

---

# Faz B — Vardiya planı (kart listesi; ayrıntı faz başında)

> **Ayrıntı yazıldı (2026-12-20).** Kartlar tablonun ve *Liste düzeltmesi*'nin altındadır; tablo kapsamı ve D testlerinin yerini
> sabitlemeye devam eder, ayrıntıyla çelişirse kart geçerlidir. Bu bölümün `file:line` atıfları **`82ff3e3b`**'ye (Faz A kapanışı)
> göredir; yapıcı kendi turunda yeniden okur. Okunan kaynak bölümleri: HR-REF §0.1, §0.3, §1.1.3–§1.1.4, §1.2.5, §1.2.11,
> §2.1–§2.12, §3.0–§3.1, §3.3.1–§3.3.4; PAGES giriş, §A.1–§A.14, §B.8.4–§B.8.5, §D.6–§D.8.
>
> Ayrıntılı kartlar Faz B açılırken yazılır. Kartlar Faz A'nın ölçümleriyle düzeltilebilir. Aşağıdaki liste kapsamı ve kabul
> testlerinin yerini sabitler.

| Kart | Başlık | Kapsam (tek satır) | Kaynak | D testleri | Mercek |
|---|---|---|---|---|---|
| M17-12 | Şema: roster satırları, şablonlar, vardiya günlüğü | somut gün satırları (tarih, `HH:MM`, birim **zorunlu**, bölünmüş vardiya = birden çok satır, değiştirilen gün satırları silinir ya da işaretlenir — kart seçer); birimde tekil adlı haftalık şablon; ebeveyn/çocuk günlüğü (`audit_log` mu ayrı tablo mu kart seçer); izin etiketleri izin kaydındadır (Ç4) | HR-REF §2.1, §2.2, §2.10, §2.12/1; PAGES §A.12 | — | iki |
| M17-13 | Saf vardiya matematiği | süre (mola düşümü yok, gece yarısını aşan +1440), sınırı **dahil** çakışma, planlı günler, çok birimli kontrat dağıtımı (önce ev birimi, sonra sabit sıra) | HR-REF §2.4 (*Overlap rule*, *Duration*), §2.6 (*Effect*), §2.7; PAGES §A.13 | SH-01…11, PD-01…05, PA-01…06 | tek |
| M17-14 | Replace-day yazımı, tek satır yazmaları ve plan kilidi zorlaması | bütün tarihler için bütün doğrulamalar önce, tek işlem; sahiplik (yalnız hedef birimin satırları değişir); çapraz birim çakışması (409); kendi segmentleri çakışmaz; plan kilidi (403, yöneticiler dahil); tam zamanlıya haftalık izin ≤ 2 ve Day Off yok; günlük; **tek satır oluştur / yalnız saat düzenle / sil** de aynı doğrulamalardan ve aynı günlükten geçer (HR-REF §2.4 *Other write operations*); kapsam: hedef birim kapsamda olmalı | HR-REF §2.4, §2.5, §2.6 (*Employment-type gating*), §2.12/2, §2.12/4–5 | SH-12…16 · SL (zorlama) | iki |
| M17-15 | Şablonlar ve haftayı kopyala | replace-day'in toplu tekrarı; `force`/çakışma tarihleri akışı; created/updated/skipped; aynı doğrulamalar ve günlük; kaynak haftanın üyeliği tarihli atamadan; bölünmüş vardiya ve etiket korunur | HR-REF §2.10, §2.12/6; PAGES §A.7.3–§A.7.5 | — | iki |
| M17-16 | Shifts sayfası (masaüstü) + CLAUDE.md §9 palet istisnası | birim seçici (tercih, M17-10), hafta gezintisi, grid (hücre önceliği, ziyaretçi etiketi), sütun menüsü, footer, kilit bandı ve tıklanamaz hücre, klavye erişimi; **vardiya günlüğü görünümü** (tarih aralığı, kullanıcı, tür süzgeçleri; matriste *"audit oku"* — HR-REF §2.11); §9 istisnası, `TestBrand_NoOffPaletteColourInAnySource` ve `TestPalette_TheGoCopyEqualsTailwindConfig` bilinçli güncellenir, WCAG kapısı — belgedeki bir renk kapıdan geçmezse **sessizce değiştirilmez**, kullanıcıya sorulur (ADR 0052 K4); skill `tappa-brand` | PAGES §A.2–§A.6, §A.8, §A.14; HR-REF §2.9, §2.11 | (PA görünümü M17-13'ten) | iki |
| M17-17 | Shift Edit ve Add Employee modalları; şube (mobil) görünümü | gün tipi düğmeleri ve kapıları (C'nin kapı fonksiyonu), *"Apply to these days"*, *"Also scheduled at other branches"* (iki görünümde de — PAGES §A.14/4), alt sayfa ve 44 px hedefler; **kapak vardiyası araması** en çok 20 sonuç, ızgaradakiler hariç, sonuç **yalnız ad, kod ve departman adı** taşır, kişisel veri tablosuna ve kişi kartına yetki açmaz (aranan kişinin kartı yine M17-04'ün kapsamıyla korunur) — **bağımlılık M17-21, M17-23** | PAGES §A.7.1–§A.7.2, §A.10–§A.11; HR-REF §1.2.11, §2.9 | — | iki |
| M17-18 | Roster PDF'i (sunucu) | toplamlı ve toplamsız iki varyant, A4 yatay, 19 karakteri aşan adların kısaltılması ve çakışınca tam ada dönüş, ücret yok — **blok: ADR 0052 açık konu 2 (bağımlılık sorusu)**; seçilirse CLAUDE.md §1 bu kartta | PAGES §A.9 | — | tek |
| M17-19 | Faz B kapanışı | büyük testler bir kez, `make check`/`make audit`, güvenlik denetimi faz diff'inde | — | — | iki |

> **Devir notu (2026-12-12, M17-10'dan) — M17-16.** Birim seçici `adminauth.Preferences.Unit(…, PrefShiftsUnit)` okur. `Selected ==
> false` iken grid boştur ve seçici açıktır; kart bunu bir testle gösterir (M17-10'un 3. kabul kriterinin *"boş okuma"* yarısı). Sıfır
> `Unit` `uuid.Nil` taşır ve kapalı başarısız olur. Seçicinin gösterdiği birimler kapsamla sorguda süzülür; `ListPanelUnits` süzülmemiş
> listedir.

> **Liste düzeltmesi (2026-12-20, Faz B planı).** Tablo bu blokla okunur.
> 1. **Günün etiketi vardiya tablosunda değil, izin kaydındadır — altısı da.** Ç4 roster'daki izin etiketini aynı izin kaydının planlı
>    durumu yapar. Kaynağın tek modelinde Weekly Off ve Day Off da birer izin tipidir: HR-REF §3.1.1'in tip listesi onları taşır, Work
>    Hours'un hızlı izni altı etiketin altısını da izin kaydı olarak yazar (HR-REF §3.3.1, PAGES §B.8.4), M17-20'nin tip sınıfı da
>    *dinlenme*yi taşır. Bu yüzden M17-12'nin vardiya tablosu **yalnız çalışılan dilimleri** tutar; `offType` sütunu yoktur (aynı
>    olgunun iki deposu olmasın — HR-REF §0.3/6, §3.0). Sonuçları:
>    - **M17-14** çalışılan dilimleri yazar ve günü boşaltır. Replace-day'in **etiket kolu** **M17-23**'e geçer: etiketi yazmak ve o
>      birimin dilimlerini kaldırmak, HR-REF §2.6'nın istihdam tipi kapısı (tam zamanlıya haftalık izin ≤ 2 ve Day Off yok; tam
>      zamanlı olmayana yalnız Day Off), yıllık planlama sınırı ve hastalık/doğum sınırı. Kapı fonksiyonu M17-21'in, planlı izin
>      yazması M17-22'nin işidir. M17-23 M17-14'ün doğrulama sırasını, işlemini ve günlüğünü kullanır.
>    - SH-16'nın *Weekly Off* biçimi M17-23'te koşar. M17-14 aynı sahiplik kuralını birimin kendi hücresini yeniden yazarak ve
>      boşaltarak ölçer.
>    - **M17-15** (*etiket korunur*) ve **M17-18** (PDF'te etiket) M17-23'ü bekler. **M17-16** etiket hücresini tüketici tarafı bir
>      okuyucu arayüzünden çizer; veriyi M17-23 bağlar.
> 2. **Yürütme sırası:** M17-12 → M17-13 → M17-14 → M17-16 → (Faz C: M17-20 → M17-21 → M17-22 → M17-23) → M17-15 → M17-17 →
>    M17-18 (Q63 cevaplanınca) → M17-19. M17-19 M17-23'ü de bekler. Faz C'nin kalanı (M17-24, M17-25, M17-26) Faz B kapanışından
>    sonra yürüyebilir.
> 3. **Faz ADR'si açılmaz.** Faz B yeni bir güvenlik sınırı getirmez. Şema kararları ADR 0052'ye tarihli *"M17-12 uygulama notu"*
>    olarak eklenir. Bu, Faz A'nın 2026-12-10 kuralıdır; ayrı ADR'yi Faz D ve Faz F açar.
> 4. **Tek yazma yolu.** Kaynağın üç ek işlemi (tek satır oluştur, yalnız saat düzenle, sil) ayrı uç olarak açılmaz. Arayüzde
>    tüketicileri yoktur: hücre düzenleyicisi de kapak modalı da replace-day yazar (PAGES §A.7.1, §A.7.2). HR-REF §2.4 de hepsinin
>    aynı doğrulamadan geçmesini önerir. Domain bunları tek tarihli bir replace-day olarak ifade eder (M17-14).

## M17-12 — Şema: vardiya satırları, şablonlar, vardiya günlüğü

- **Bağımlılık:** M17-08 (birim çifti, tarihli atama), M17-09 (`workweek`, kilit anı). Faz C'ye bağlı değil.
- **Kırmızı çizgi:** §4.3 deseni (append-only plan ve günlük; `transactions`'a dokunulmaz), §4.5, §6 (beşli, `arwd` kuralı, aktör
  sütunu, zaman sütunu). §4.6'ya değmez: tap yolu bu tablolara girmez.
- **Araç:** agent `tappa-db-migrator` · **Mercek: iki**
- **Commit:** `feat(db): store the shift plan, its templates and its log`

**Amaç.** Kartın üç işi var:
- bir birimin haftalık planını somut gün satırları olarak saklamak (HR-REF §2.1);
- birim içinde adlı haftalık şablonları tutmak;
- her plan yazmasının ebeveyn/çocuk günlüğünü tutmak (HR-REF §2.2).

Yazma kuralları M17-14'ün, matematik M17-13'ün, ekran M17-16'nın işidir. Bu kart şemayı, üç DB kemerini (aktör, plan kilidi,
günlüğün tutarlılığı) ve canlı satırı okumanın tek biçimini kurar.

**Kart seçimleri.** Önerilen seçenek uygulandı (kullanıcının kuralı); gerekçe ve bedel her birinde.
1. **Değiştirilen gün satırı silinmez, işaretlenir. İşaret, vardiya günlüğünün `removed` çocuk satırıdır.**
   - Seçenekler: (a) DELETE; (b) satırda `deleted_at` (UPDATE); (c) ayrı bir append-only kaldırma tablosu; (d) kaldırma =
     günlüğün çocuk satırı. **Seçilen: (d).**
   - Gerekçe:
     - Plan satırı da günlük de append-only kalır; `tappa_app`'te UPDATE ve DELETE yoktur. Bu, `employee_unit_assignments`'ın
       (00127) ve Ç3'ün iptal tablosunun desenidir.
     - Kaldırma, adlandırdığı satıra FK ile bağlı bir günlük satırıdır. Bu yüzden günlüksüz bir kaldırma olamaz. (c)'de kaldırma ile
       günlük iki ayrı yazmadır ve birbirinden ayrışabilir.
     - Kaynağın *"geçmiş ve denetim kalır"* ilkesi (HR-REF §0.3/4; §2.2'nin *soft delete*'i) birebir karşılanır.
     - Plan kilidinin DB kemeri yalnız INSERT'e bağlanır, çünkü UPDATE yolu yoktur.
   - Bedel:
     - Her okuyucu canlı satırı *"`removed` çocuğu olmayan satır"* diye okur (anti-join).
     - Günlük yalnız bir iz değil, durumun parçasıdır; hiçbir zaman budanamaz.
     - Azaltma: tek okuma biçimi ve bir tarama testi (kabul kriterleri).
   - **Kaynaktan sapma (adlandırılmış).** HR-REF §2.2 günlük yazma hatasının yutulmasını ve yazmayı asla bozmamasını ister.
     Tappa'da günlük aynı işlemdedir ve kaldırmanın kendisidir; yazılamazsa plan yazması da düşer (CLAUDE.md §7: *"Sessizce yutma
     yok"*).
2. **Vardiya günlüğü `audit_log` değil, ayrı bir append-only tablodur (`shift_log`).**
   - Gerekçe. `audit_log`'da bunların hiçbiri kurulamaz:
     - ebeveyn sütunu yoktur;
     - `actor_id` FK'sizdir (`db/migrations/00005_create_transactions_audit_reviews.sql:212-215`);
     - `target` metindir (`:220-222`);
     - dolayısıyla ebeveyn/çocuk yapısı (HR-REF §2.2), satıra FK (seçim 1) ve miras kısıtın *"yeni aktör sütunu `NOT NULL` +
       bileşik FK"* kuralı orada yoktur.
   - Günlük görünümünün süzgeçleri (tarih aralığı, kullanıcı, tür — HR-REF §2.2, §2.11) indeksli sütun ister.
   - Bir toplu yazma yüzlerce çocuk satırı üretir; bunlar `audit_log`'u şişirmez.
   - Şablon kaydetme ve silme vardiya satırına dokunmaz. İkisi `audit_log`'a birer satır yazar: `shift_template.saved` ve
     `shift_template.deleted`. `detail` yalnız id ve dilim sayısını taşır; şablon adını taşımaz.
3. **Vardiya tablosu yalnız çalışılan dilimleri tutar** (*Liste düzeltmesi* 1).
   - `off_type` sütunu yoktur.
   - Şablon dilimleri etiketi **kod** olarak taşır. Şablon bir anlık görüntüdür, olgu değildir; HR-REF §2.10 etiketin korunmasını
     ister.
   - Kodlar kaynağın izin tipi kodlarıdır: `weekly_off`, `day_off`, `annual`, `unpaid`, `sick`, `maternity` (HR-REF §3.1.1).
     Roster'ın kısa adları (`weekly`, `dayoff`) kullanılmaz.
4. **Saat `time`'dır, dakika çözünürlüklü; sentinel yoktur.**
   - Emsal: `locations.shift_start` / `shift_end` (`db/migrations/00002_create_locations_departments.sql:32-33`).
   - CHECK'ler:
     - saniye sıfırdır;
     - değer `< '24:00'`'dır (`time` 24:00'ü kabul eder);
     - `start_time <> end_time`. Kaynakta bunu yalnız arayüz reddeder (HR-REF §2.4 *Duration*); Tappa sunucuda da reddeder
       (HR-REF §0.3/3).
   - Gece yarısını aşan dilim (`end < start`) başladığı tarihte durur.
   - 15 dakikalık adım girdinin kuralıdır (PAGES §A.7.1); şema onu zorlamaz.
5. **Birim, M17-08'in çiftidir:** `(location_id NOT NULL, department_id NULL)`.
   - Departmanın o lokasyonun altında olması DB anahtarıyla değil, yazarın sorgusunda tutulur. Bu, M17-08 devir notu (b)'nin
     emsalidir: `INSERT … SELECT` çifti `departments`'tan doğrular; uyuşmazlık sıfır satır yazar.
   - Gerekçe: `departments`'a yeni bir tekil anahtar, tap yolunun bir FK ebeveynine dokunurdu.
   - Bedel: sahip ya da ops bağlantısı uyumsuz bir çift yazabilir.
6. **İki kemer (aktör, plan kilidi) yalnız `tappa_app` oturumunu bağlar; append-only her rolü bağlar.**
   - Aktör kemeri 00127'nin `employee_unit_assignments_name_the_actor` desenidir. Kemerler `current_user <> 'tappa_app'` iken
     hiçbir şey yapmaz.
   - Gerekçe:
     - seed (skill `tappa-seed`; demo haftası bu haftadır ve kilitlidir) ve Faz D/E'nin geçmiş hafta fikstürleri sahip olarak yazar;
     - sahip aktör işaretini kuramaz (R5d, `scripts/redline-check.sh:2292-2313`);
     - sahip her tetikleyiciyi zaten kapatabilir.
   - Bu, 00127'nin *"owner için de"* kararından **adlandırılmış bir sapmadır**. `tappa_forbid_mutation` her rolü bağlamaya devam
     eder.
   - Bedel: sahip bağlantısı kilitli bir haftaya plan yazabilir.
7. **Şablon silmesi yumuşaktır** (`deleted_by`; kaynağın *soft delete*'i, HR-REF §2.2).
   - Ad tekilliği yalnız canlı şablonlar arasındadır ve büyük/küçük harf duyarsızdır; listede ayırt edilemeyen iki ad olmaz.
   - Şablon dilimleri değişmez bir anlık görüntüdür: yalnız SELECT ve INSERT verilir. Tetikleyici yoktur, çünkü şablon kanıt değil
     yapılandırmadır.
8. **Satır günlüksüz doğamaz.**
   - `planned_shifts`'te `DEFERRABLE INITIALLY DEFERRED` bir kısıt tetikleyicisi, commit anında satırın `created` çocuğunu arar;
     yoksa işlem düşer.
   - Bedel: bir kısıt tetikleyicisi. Kazanç: günlük yalnız kaldırmayı değil, her satırı kapsar.

**Kapsam.**
- **Migration.**
  - Numara açılışta ölçülür: bütün yerel ve uzak dalların son dosyası. Bugün bu dalda son dosya `00141`, aday `00142`.
  - M17-03'ün sıra kısıtı aynen geçerlidir: goose `-allow-missing`'siz koşar; M16 Faz H birleştirmede yeniden numaralanır.
  - Tek dosyadır ve ilk ifadesi `SET LOCAL lock_timeout = '1s'`'dir.
  - Yeni tablolar sıcak değildir. Ama bileşik anahtarlar ebeveynlerine (`employees`, `locations`, `departments`, `admin_users`,
    `tenants`) commit'e dek SHARE ROW EXCLUSIVE alır (M17-08'in ölçümü). Geri doldurma olmadığı için süre kısadır.
  - Up'ın bekçileri 00127'deki gibidir: tablolar zaten varsa ya da bir rol/veritabanı varsayılanı aktör işaretini adlandırıyorsa
    reddeder.
- **`planned_shifts`.** Bir satır, çalışılan bir dilimdir.
  - Sütunlar: `id`, `tenant_id`, `employee_id`, `location_id` (NOT NULL), `department_id`, `work_date date` (`isfinite`),
    `start_time time`, `end_time time`, `created_by uuid NOT NULL`, `created_at timestamptz DEFAULT clock_timestamp()`.
  - Bileşik FK'ler (`(…, tenant_id)`): çalışana, lokasyona, departmana (MATCH SIMPLE) ve `admin_users`'a; hepsi `ON DELETE
    RESTRICT`.
  - İndeksler:
    - `(tenant_id, location_id, work_date)` — birim × hafta okuması;
    - `(tenant_id, employee_id, work_date)` — kişinin günü (çapraz birim çakışması, *"başka şubelerde"*).
  - Tekillik yoktur: aynı gün birden çok satır meşrudur (bölünmüş vardiya, iki birim — HR-REF §2.2).
  - `tappa_app`: SELECT (her sütun) ve INSERT (sekiz sütun; `id` ve `created_at` hariç). UPDATE ve DELETE yok.
- **`shift_log`** (append-only).
  - Sütunlar:
    - `id`, `tenant_id`;
    - `parent_id`: kendi tablosuna bileşik FK; ebeveynde NULL;
    - `kind`: ebeveyn `replace_days` | `copy_week` | `apply_template`, çocuk `created` | `removed`;
    - `location_id`, `department_id`: girdinin birimi;
    - `shift_id`: çocukta dolu; `planned_shifts`'e bileşik FK, RESTRICT;
    - `template_id`: yalnız `apply_template`'te;
    - `source_monday date`: yalnız `copy_week`'te; Pazartesi CHECK'i;
    - `created_by NOT NULL`, `created_at`.
  - CHECK'ler:
    - `(parent_id IS NULL) = (kind IN (ebeveyn türleri))`;
    - `(shift_id IS NOT NULL) = (kind IN ('created', 'removed'))`;
    - `template_id` ve `source_monday` yalnız kendi türlerinde dolu.
  - Kısmi tekiller: satır başına tek `created` ve tek `removed` (`(tenant_id, shift_id) WHERE kind = …`). İkincisi canlı okumanın
    anti-join indeksidir.
  - **Çocuğun kemeri** (AFTER INSERT, satır başına, `WHEN (NEW.parent_id IS NOT NULL)`; kart düzeltmesine bakın) dört şeyi denetler:
    - ebeveyn bir ebeveyn türüdür;
    - ebeveyn aynı tenant'tadır;
    - ebeveyn aynı yazarındır (`created_by`);
    - çocuğun birimi hem ebeveynin hem satırın birimidir.

    Bir birimin yazması yalnız kendi satırlarını kaldırır (HR-REF §2.12/2). Bu yüzden her günlük girdisi tek bir birime aittir;
    M17-16'nın günlük görünümü kapsamı birimden okur.
  - Ebeveynin iletisi (HR-REF §2.2'nin *"Bulk upsert of N day(s)"*'i) saklanmaz; okumada çocuklardan kurulur.
  - `tappa_app`: SELECT ve INSERT (`id` ve `created_at` hariç). UPDATE ve DELETE yok.
- **`shift_templates`.**
  - Sütunlar: `id`, `tenant_id`, `location_id`, `department_id`, `name` (1–120 karakter, kırpılmış; CHECK), `source_monday date`
    (kaydedildiği hafta; PAGES §A.14/10'un *"hangi haftadan"*'ı), `created_by NOT NULL`, `created_at`, `deleted_by`, `deleted_at`.
  - `CHECK ((deleted_by IS NULL) = (deleted_at IS NULL))`.
  - `deleted_at`'in tek yazarı bir tetikleyicidir: `deleted_by` NULL'dan bir değere geçince `clock_timestamp()` yazar. Başka her
    UPDATE ve ikinci bir silme reddedilir (CLAUDE.md §6'nın *"uygulama yazmaz"* kuralının ruhu).
  - Tekil indeks: `(tenant_id, location_id, department_id, lower(name)) NULLS NOT DISTINCT WHERE deleted_at IS NULL`. PG15+ ister;
    depo PG17'de koşar (`m17-devir.md` §4).
  - `tappa_app`: SELECT, INSERT (`deleted_*`, `id`, `created_at` hariç) ve `UPDATE (deleted_by)`. DELETE yok.
- **`shift_template_slots`.**
  - Sütunlar: `id`, `tenant_id`, `template_id` (bileşik FK RESTRICT), `employee_id` (bileşik FK RESTRICT), `day_offset smallint`
    (0–6, Pazartesi 0), `start_time`, `end_time`, `off_code`.
  - CHECK: ya iki saat dolu ve farklıdır (seçim 4'ün saat CHECK'leriyle) ya da `off_code` doludur ve iki saat NULL'dır. `off_code`
    kapalı altı koddan biridir.
  - `tappa_app`: SELECT ve INSERT.
  - `off_code`'lu dilimi M17-15 ancak M17-23'ten sonra yazar.
- **Dört tablonun ortakları.**
  - §6 beşlisi: `tenant_id`; ENABLE ve FORCE RLS; `NULLIF(current_setting('app.tenant_id', true), '')::uuid` politikası;
    `tenant_id` önde indeks; `REVOKE ALL … FROM tappa_app` ve açık sütun GRANT'leri.
  - Her yeni fonksiyonda `REVOKE ALL ON FUNCTION … FROM PUBLIC`; tetikleyici fonksiyonlarında `EXECUTE` yalnız sahipte.
- **Append-only aile** (`planned_shifts` ve `shift_log`).
  - `tappa_forbid_mutation` satır tetikleyicisi (UPDATE ve DELETE, her rol) ve `*_no_truncate`.
  - İki tablo üç listeye girer:
    - `internal/db/appendonly_truncate_test.go:88`'deki `truncateTargets`'a — `planned_shifts` CASCADE ile, çünkü `shift_log`
      onun FK çocuğudur;
    - `scripts/redline-check.sh:1116`'daki `APPEND_ONLY`'ye;
    - `scripts/pg-restore-verify.sh:569`'daki `trunc_tables`'a (on dördüncü ve on beşinci tablo).
  - `test/fixtures/restore-chain.sql` her append-only tabloya bir satır koyar (M17-08 emsali); bu kart iki satır ekler.
- **Aktör kemeri** (`planned_shifts`, `shift_log`, `shift_templates`).
  - AFTER INSERT, `RETURN NULL`, INVOKER; 00127'nin biçimi.
  - Satırın `created_by`'ı `current_setting('tappa.admin_actor', true)` değilse 42501. Yalnız `tappa_app` oturumunda geçerlidir
    (seçim 6).
  - `shift_templates`'in silmesinde aynı kemer `deleted_by`'ı okur.
- **Plan kilidi kemeri** (AFTER INSERT, satır başına: `planned_shifts` ve `shift_log`'un `removed` çocuğu; 00143'ten beri commit'te bir
  kez daha — kart düzeltmesine bakın).
  - Satırın `work_date`'inin haftası kilitliyse reddeder; çocukta adlandırdığı satırın `work_date`'i okunur.
  - Kilit anı: haftanın Pazartesi'si 00:00, `tenants.timezone`'da. Kilitli ⇔ `clock_timestamp() >= kilit anı` (HR-REF §2.5;
    `workweek.Week.Locked`, `internal/domain/workweek/week.go:84-86`).
  - Yalnız `tappa_app` oturumunda geçerlidir (seçim 6).
  - SQLSTATE `TS001`, kısıt adı `shift_plan_week_is_open`; M17-14 onu `ErrWeekLocked`'a çevirir.
  - Bu bir **kemerdir**: kural Go'dadır (M17-14), tetikleyici aynı yasağı DB'de tutar.
  - `tappa_app`'in `tenants.timezone`'u okuma yetkisi **doğrula** (`GetTenantClock`, `db/queries/tenants.sql:21`).
- **Canlı satırın tek biçimi.**
  - Plan okuyan her sqlc sorgusu `planned_shifts`'i `NOT EXISTS (SELECT 1 FROM shift_log … kind = 'removed' AND shift_id = s.id)`
    ile okur.
  - Bu kart okuyucu yazmaz (ilki M17-14'te), ama biçimi bir tarama testine bağlar: `db/queries`'de `planned_shifts`'i FROM ya da
    JOIN'de anan her ifade ya kaldırma anti-join'ini taşır ya da yazar listesinde adıyla durur.
  - Görünüm (view) seçilmedi. Görünüm yeni bir katalog nesnesi sınıfı getirir (`security_invoker`, RLS, `privCatalogAllowed`) ve
    redline'ın tablo varsayımlarına dokunur; tarama testi daha dardır.
- **Silme reddi.**
  - Plan, şablon ya da günlük satırının adlandırdığı lokasyon ve departman silinemez (RESTRICT).
  - Bugünkü silme yolları M17-08'in `ErrVenueInUnitHistory` desenindedir (`internal/domain/tenant/venue.go:878`, `:930` →
    `internal/handler/locationactions.go:683-687`, `:764`). Yeni anahtar adları kendi hatasına ve kendi cümlesine çevrilir; 500
    dönmez.
  - Öneri: panel sözcükleri `venue-in-shift-plan` / `department-in-shift-plan`, başlık *"It is in a shift plan"*.
  - Çalışan satırı zaten silinmez (arşivlenir).
- **Kişisel veri yok.** K6'nın alanları bu tablolarda yoktur, bu yüzden iki ops rolünden geri alma yapılmaz (M17-03 ve M17-08
  emsali). Şablon adı yöneticinin serbest metnidir; `audit_log` `detail`'ine girmez.
- **Holding.** Plan işletme içidir. Eş mekân bir birim değildir ve eş tenant'ın kişisi planlanamaz; bileşik FK'ler aynı tenant'ı
  zorlar. ADR 0027'ye dokunulmaz.
- **`Down`.**
  - Koşucu süper kullanıcı ya da BYPASSRLS değilse en başta 42501 (00082 ve 00127'nin bekçisi).
  - Dört tablodan birinde satır varsa 55000.
  - Değilse tabloları ve fonksiyonları düşürür; kilitleri önce, tek bir LOCK ifadesiyle alır.
  - Yürüyüş testleri:
    - satırları aynı işlemde kenara koyar (`unitSetAsideSQL`'in deseni, `internal/db/unitassignment_test.go:32`; `aiLaterMigrations`,
      `internal/db/adminidentity_test.go:855`);
    - operatör yürüyüşü dosyayı atlar (`opAtVersionSkips`, `internal/db/operatorplaques_test.go:122`);
    - `laterDownLocks` yeni Down'ın kilitlerini tanır (`internal/db/identitypassword_test.go:2141`).
- **Seed.** Bu kart plan yazmaz; yazarı M17-14'tür. Demo haftası M17-16'da gelir ve sahip olarak yazılır (seçim 6).
- **ADR 0052'ye** *"M17-12 uygulama notu"* eklenir (*Liste düzeltmesi* 3).

> **Kart düzeltmesi (2026-12-20, yapıcı).** Uygulamanın kart metninden ayrıldığı ve kartın açık bıraktığı yerler; ayrıntı ADR 0052
> *"M17-12 uygulama notu"* (madde 3, 5, 6, 12).
> - **Kemerler AFTER ROW tetikleyicisidir, BEFORE değil** (çocuğun kemeri ve plan kilidi kemeri; aktör kemeri kartta zaten AFTER).
>   AFTER tetikleyicisi satırı saklandığı hâliyle, her BEFORE tetikleyicisinden, her CHECK ve NOT NULL'dan ve politikanın WITH CHECK'inden
>   sonra okur: adı sonra sıralanan bir BEFORE tetikleyicisi tarihi, birimi ya da yazarı denetimin arkasından değiştiremez (00127'nin 1.
>   denetim turunun dersi). Ret etkisi aynıdır: işlem düşer. `RETURN NULL`.
> - **Kilidin SQLSTATE'i `TS001`'dir** (`TF001` emsali); `RAISE … USING CONSTRAINT = 'shift_plan_week_is_open'` ile kısıt adını taşır.
>   M17-14 ikisini birlikte `ErrWeekLocked`'a çevirir.
> - **Kilit anı `tappa_local_day_start(date, text)`'tir** — `workweek.StartOfDay`'in SQL'i (yerel gece yarısı günün ilk anıysa o, değilse
>   ±48 saatte tam saniyeler üzerinde ikiye bölme). STABLE, STRICT, INVOKER, `search_path` sabit. **`tappa_app`'e `EXECUTE` verilir**,
>   çünkü INVOKER kilit tetikleyicisi onu yazarın rolüyle çağırır (PUBLIC'ten geri alınır). Düz `AT TIME ZONE` tekrarlanan gece yarısında
>   iki anın geç olanını verir (Amman 2021-10-29, Havana 2024-11-03 — ölçüldü). Kemer kuraldan gevşek olurdu, bu yüzden seçilmedi ve kart
>   durmadı. Tuzaklar'daki *"Var olmayan gece yarısı"* böyle kapandı.
> - **`probeLockTimeout`'un ilişki sayısı ölçülmedi.** Testin sayıyı yazdığı `t.Logf` CI'ın `-v`'siz `go test`'inde basılmaz. Kapı (66
>   ilişki sınırı) yeşil, yani sayı sınırın altındadır. Tahmin (ölçü değil): 00142'den sonra ~54. 00143 tablo eklemez.
> - **Güvenlik denetiminin ikinci turu: `00143_hold_the_plan_lock_at_commit.sql`** (00142 uygulanmış, değişmez):
>   - plan kilidi **commit'te yeniden ölçülür**: aynı fonksiyona bağlı iki `DEFERRABLE INITIALLY DEFERRED` kısıt tetikleyicisi
>     (`planned_shifts_week_is_still_open`, `shift_log_week_is_still_open`). INSERT anındaki kalır; commit'teki ret `Commit`'in hatası
>     olarak gelir;
>   - anahtarların başvuran yanına sekiz indeks (şablonlara koşulsuz `(tenant_id, location_id)`; departman, yazar, `deleted_by`, şablon
>     diliminin çalışanı). Günlüğün satır ve şablon anahtarları adıyla indekssiz kalır;
>   - dört tablonun RLS'ini ve etkin yetkilerini migration anında geri okuyan öz denetim (00123 ve 00127'nin biçimi; 55000).
> - **Ertelenmiş olay ve TRUNCATE.** Aynı işlemde satır yazılmış, ertelenmiş kısıt tetikleyicili tablo TRUNCATE tetikleyicisinden önce
>   55006 ile reddedilir (CI 50573423613'te ölçüldü). Test önce `SET CONSTRAINTS ALL IMMEDIATE` der.
> - **Kabul kriterine eklenen vaka:** geçen haftanın satırını da `tappa_app` kaldıramaz (TS001).

**Dokunulan dosyalar ve tablolar.**
- `db/migrations/<yeni>_plan_shifts_per_unit.sql`
- `internal/db/`: yeni test dosyası; ayrıca `privcatalog_test.go:316`, `appendonly_truncate_test.go`, `m11schema_test.go`,
  `operatorplaques_test.go`, `adminidentity_test.go`, `identitypassword_test.go`
- `cmd/tappa/scriptguards_test.go`
- `scripts/redline-check.sh`, `scripts/pg-restore-verify.sh`, `test/fixtures/restore-chain.sql`
- silme cümlesi: `internal/domain/tenant/venue.go`, `internal/handler/locationactions.go`
- `docs/adr/0052-ik-modulu.md`, `deploy/README.md` (kilit ölçümü)

**Kabul kriterleri.**
- **Beşli ve yetkiler.**
  - Dört tablo §6 beşlisiyle doğdu.
  - Filtresiz RLS izolasyon testi dört tabloda da var: A'nın bağlantısı B'nin satırını görmüyor.
  - `tappa_app`'in etkin yetkileri yukarıdaki sütun listeleriyle birebir (katalog testi). `privCatalogAllowed` satır satır,
    `TAPPA_PRIVCATALOG_DUMP=1` dökümünden yazıldı.
- **Append-only.**
  - `planned_shifts` ve `shift_log`'da UPDATE ve DELETE her rolde, sahip dahil, reddediliyor.
  - TRUNCATE, CASCADE dahil, reddediliyor.
  - `truncateTargets`, `APPEND_ONLY` ve `trunc_tables`'ın üçü de iki tabloyu adlandırıyor (`TestAppendOnlyTablesAreNamedByBothScripts`
    yeşil).
- **CHECK'ler** negatif vakalarla ölçüldü ve her birinin pozitif kontrolü var:
  - saniyeli saat, `24:00`, `start = end`;
  - sonsuz tarih;
  - `kind` ile `parent_id` / `shift_id` uyumsuzluğu;
  - hem saatli hem kodlu şablon dilimi; kapalı küme dışı kod;
  - 121 karakterli ve boşlukla başlayan şablon adı.
- **Aktör kemeri.**
  - `tappa_app` oturumunda işaretsiz satır ve başka bir yöneticiyi adlandıran satır 42501 alıyor.
  - Sahip oturumunda işaretsiz satır kabul ediliyor. Seçim 6'nın iki yarısı da testli.
- **Plan kilidi kemeri.**
  - `tappa_app` geçen haftaya ve bu haftaya satır ekleyemiyor ve kaldıramıyor; gelecek haftaya ekleyebiliyor.
  - Kilit anı `Europe/Malta`'da yaz ve kış için Go'nun `Week.LockInstant`'ıyla aynı (SL-02 ve SL-03'ün değerleri). SQL'in anı bir
    testte Go'nunkiyle karşılaştırılıyor.
  - Gece yarısı saat değiştiren bir dilimde (`America/Sao_Paulo` 2018-11-04, M17-09'un ölçtüğü gün) iki cevap ölçülüp yazılıyor.
    SQL'in anı Go'nunkinden **geç olamaz**: kemer kuraldan gevşek olmaz. Geçse kart durur ve sorar.
- **Çocuğun kemeri.**
  - Reddedilenler: başka birimin satırını kaldıran çocuk; başka yazarın ebeveynine bağlanan çocuk; ebeveyn türü olmayan bir satıra
    bağlanan çocuk.
  - Aynı satırın ikinci `removed`'ı 23505 alıyor.
- **Kısıt tetikleyicisi:** `created` çocuğu olmadan commit edilen plan satırı reddediliyor.
- **Tarama testi:** `db/queries`'de canlı satır biçimini taşımayan bir `planned_shifts` okuması kırmızı. Pozitif kontrol: bilerek
  biçimsiz yazılmış bir sorgu metni testte yakalanıyor.
- **Silme reddi:** plan satırının adlandırdığı lokasyonu ve departmanı silmek kendi cümlesiyle reddediliyor (handler testi; 500
  değil).
- **`Down`:** satır varken 55000, kör koşucuda 42501; yürüyüşler yeşil.
- **Kilit ölçümü:** migration'ın aldığı kilitler `pg_locks` ile okundu ve `deploy/README.md`'ye bir satır yazıldı (M17-08'in
  biçimi). Dokunuşun `FOR KEY SHARE`'i beklemiyor.

**D testleri.** — Şema kartıdır. SH-16 (b)'nin yerine geçen *"birim zorunlu"* vakası buradadır: `location_id` NULL satır 23502
alır.

**Tuzaklar.**
- **İki farklı "vardiya".** `locations` ve `departments`'taki `shift_start` / `shift_end` (`00002:32-33`, `:79-80`) **geç kalma
  bandıdır** (CLAUDE.md §5, ADR 0042), vardiya planı değil. Plan geç kalmayı beslemez (ADR 0052 açık konu 8). Adlar karışmasın diye
  yeni tablolar `planned_shifts` ve `shift_*`'dır.
- **"Roster" adı dolu.** Panelde *roster* bugün kişi listesidir (`internal/handler/rosterview.go`,
  `web/templates/components/roster.templ`). Yeni kod bu adı kullanmaz.
- **İki sessiz kabul.** `time` 24:00'ü kabul eder. `EXTRACT(ISODOW …)` sonsuz tarihte NULL döner ve NULL bir CHECK geçer (00127'nin
  ölçümü). CHECK'ler `isfinite` ile başlar.
- **Var olmayan gece yarısı.** Kilit anı SQL'de `(pazartesi::timestamp AT TIME ZONE tz)` ile kurulursa, var olmayan yerel gece
  yarısında Postgres'in cevabı Go'nun `StartOfDay`'inden (`internal/domain/workweek/date.go:140-160`) farklı olabilir. Kabul
  kriteri bunu ölçer.
- **`probeLockTimeout`.** `m17-devir.md` §5'e göre bu sabit kapanıştaki ilişki sayısından türetilmiyor ve 66 ilişkide kırılır. Bu
  kart dört tablo ve indekslerini ekler. Sayı **ölçülmedi** (kart düzeltmesine bakın); kapı CI'da yeşil.
- **Ham sayım yanlıştır.** `planned_shifts` kaldırılmış satırları da taşır; canlı biçim olmadan yapılan bir `count(*)` yanlış sayar
  (M17-16'nın footer'ı).

## M17-13 — Saf vardiya matematiği

- **Bağımlılık:** M17-09 (`Date`, `Week`, `Range`, `Contract`). M17-12 ile paralel yazılabilir.
- **Kırmızı çizgi:** — Saf pakettir; §6'nın *"float yok"* kuralı geçerli.
- **Araç:** yapıcı · **Mercek: tek**
- **Commit:** `feat(shiftplan): add the pure shift arithmetic`

**Amaç.** Shifts grid'inin ve plan yazmasının bütün aritmetiğini tek bir saf pakette toplamak: süre, çakışma, planlı günler, grid
sayıları ve çok birimli kontrat dağıtımı.
- Öneri adı `internal/domain/shiftplan`.
- DB'li yazma yolu M17-14'ün ayrı paketindedir. Emsal `internal/domain/tap` (saf) ile `internal/domain/checkin` (DB) ayrımıdır.
- CLAUDE.md §3 satırı aynı commit'te yazılır; metni kullanıcı onaylar (M17-09 emsali).

**Kapsam.**
- **Saat ayrıştırma.**
  - Gün içi dakika türü (0–1439) ve `HH:MM` ayrıştırıcısı: iki hane, saat 00–23, dakika 00–59.
  - Bozuk girdi hata döndürür ve değeri 0'dır. SH-01'in *"bozuk → 0"*'ı kaynağın NaN korumasıdır; Tappa bozuk girdiyi sınırda
    reddeder (CLAUDE.md §7).
  - Hata girdiyi yankılamaz.
- **Süre** (HR-REF §2.4 *Duration*, §2.12/8).
  - `end − start`; negatifse +1440.
  - `start = end` → 0 (SH-06). Yazma bunu zaten reddeder (M17-12'nin CHECK'i, M17-14).
  - Bitiş 00:00, 1440 olarak okunur (SH-04).
  - Mola düşülmez.
- **Aralık ve çakışma.**
  - Aralık `[start, end']`'dir; gece yarısını aşan dilimde `end' = end + 1440`.
  - Çakışma `a.start ≤ b.end ∧ b.start ≤ a.end`'dir; sınır **dahildir** (SH-08).
  - Karşılaştırma yalnız aynı `work_date`'in dilimleri arasındadır; ertesi günün erken dilimi kaydırılmaz (SH-11).
  - Çakışma dakikası `max(0, min(bitişler) − max(başlangıçlar))`'dır. SH-07'ye göre değen dilimler 0 dakika çakışır; SH-08'e göre
    yine de çakışma sayılırlar.
  - Yazma yolunun iki sorusu ayrı saf fonksiyonlardır: bir dilim kümesinin kendi içinde çakışması ve bir dilimin başka birimin
    satırlarıyla çakışması (M17-14 çağırır).
  - **Kart seçimi.** HR-REF §2.12/7'nin *"gece dilimini ertesi günün erken dilimiyle de karşılaştır"* önerisi uygulanmaz. SH-11'in
    beklenen değeri bunu sabitler; kaynağın testi öneriden önce gelir. Adlandırılmış bedel: Pazartesi 22:00–02:00 ile Salı 01:00–05:00
    çakışma sayılmaz.
- **Planlı günler (PD).**
  - Girdi:
    - kişinin çalışılan dilimleri, her biri kendi birimiyle;
    - gün etiketleri: tarih ve sınıf (ücretli izin | dinlenme/ücretsiz);
    - pencere: `workweek.Range`, iki ucu dahil.
  - Çıktı, gün başına: toplam dakika, birim başına dakika, ücretli izin günü mü, etiketli ve çalışılmayan gün mü.
  - Gece dilimi başladığı güne yazılır.
  - Etiket sınıfları M17-20'nin tip sınıfından gelir. Bu paket yalnız iki sınıfı bilir.
- **Grid sayıları** (HR-REF §2.7).
  - Birim başına: `plannedMinutes`; `plannedDays` (> 0 dakikalı gün); `annualLeaveDays` ve `paidLeaveDays` (farklı tarih sayısı).
  - Footer: kişi sayısı; çalışılan dilim sayısı (etiket dilim değildir); kişi başı ortalama = toplam ÷ kişi. Ortalama tamsayıdır ve
    yarımda yukarı yuvarlanır; planı olmayan kişi de sayılır (PAGES §A.4).
- **Kontrat dağıtımı (PA)** (HR-REF §2.7).
  - `contract = Contract.WeeklyThreshold()` ve `leaveDay = Contract.LeaveDayMinutes(divisor)` (M17-09;
    `internal/domain/workweek/contract.go:71`, `:86`).
  - `budget = max(0, contract − paidLeaveDays(bütün birimler) × leaveDay)`.
  - Sıra: önce ev birimi, sonra öteki birimler, birim anahtarının uuid bayt sırasıyla. Anahtar `Unit.Key()`'dir
    (`internal/domain/tenant/units.go:55`); sıra `workweek.Resolve`'unkiyle aynıdır.
  - Her birimde `fixed = min(budget, planned)`, `OT = planned − fixed`; ardından `budget` `fixed` kadar azalır.
  - Kontrat yoksa `fixed = planned` ve `OT = 0`.
  - Bölen bir parametredir (Ç7). Varsayılanı `workweek.DefaultLeaveDivisor`'dır; işletme ayarı M17-24'te gelir.
  - Ev birimi o hafta planda yoksa sıra yalnız öteki birimlerdir. Birimsiz kişinin (K-14) ev birimi yoktur.
  - Paket birimi bir anahtar (`[16]byte`) olarak alır ve `tenant` paketini import etmez.
- **Biçim.** Ekran için `{h}h {m}m` (PAGES §A.4), PDF için `{h} h {m} m` (§A.9): iki yazıcı, bir sayı.

**Kabul kriterleri.**
- **Satırlar.** SH-01…11, PD-01…05 ve PA-01…06'nın her vakası tablo bazlı testte bir satırdır ve satır adı vaka kimliğini taşır (ör.
  `name: "SH-08 back-to-back"`). Çok parçalı bir vaka tek satırın parçalarıdır (M17-09 emsali): SH-02'nin üç dilimi, PD-02'nin (a) ve
  (b)'si, PD-05'in işaretleri.
- **PD-05'in penceresi.** Kaynak *"09-15'ten sonra, 09-30 dahil"* der. `Range` iki ucu dahil olduğu için vaka `Range{09-16, 09-30}`
  ile yazılır; beklenen küme aynıdır ({09-17}) ve 09-15 ile 10-01 işaretleri düşer.
- **PD-03 Tappa'da oluşmaz.** Birim zorunludur (M17-12), silinmiş birimi RESTRICT önler. Vakanın kalan anlamı test edilir:
  - dilimin birimi kendi birimidir; kişinin ev birimi dilim için hiç okunmaz;
  - sıfır anahtarlı dilim hata verir; sessizce ev birimine düşmez.
- **Kaynağın kuralı.** PA-04 ve PA-05 *(rule)* vakalarıdır (kaynağın testi değil, kuralı); beklenen değerler kaynaktaki gibidir.
- **Saflık.**
  - Paket DB ve HTTP import etmiyor. `go list -deps` testiyle ölçülür (`TestWorkweek_LinksOnlyTheStandardLibrary`'nin biçimi).
  - Kapsam %90+.
  - Float yok: dakikalar tamsayıdır, kontrat `CentiHours`'tur.

**D testleri — her vakanın sabitlediği.**
- **SH-01** saat ayrıştırma: `00:00` / `08:30` / `13:45` / `23:59` → 0 / 510 / 825 / 1439; `abc`, boş ve `12` bozuktur.
- **SH-02** gündüz dilimleri: 09–17 → 480, 06–14:30 → 510, 10:45–11:15 → 30.
- **SH-03** gece dilimleri: 22–06 → 480, 16:30–00:30 → 480, 22–02 → 240.
- **SH-04** gece yarısında biten: 16–00 → 480, 20–00 → 240 (00:00 = 1440).
- **SH-05** 23:59'da biten: 18–23:59 → 359; gece yarısına yuvarlanmaz.
- **SH-06** sıfır uzunluk: 09:15–09:15 → 0.
- **SH-07** çakışma dakikası: 09–14 ile 12–17 → 120; 08–18 ile 10–14 → 240; 09–12 ile 13–17 → 0; 09–12 ile 12–15 → 0.
- **SH-08** uç uca iki dilim (10–17 ile 17–23) çakışır.
- **SH-09** arada boşluk olan iki dilim (10–16 ile 17–23) çakışmaz.
- **SH-10** kısmi örtüşme (09–14 ile 12–17) ve kapsama (08–18 ile 10–14) ikisi de çakışır.
- **SH-11** gece dilimi 20–02 ([1200, 1560]): 22–23 ile çakışır, 03–05 ile çakışmaz; 03:00 ertesi güne kaydırılmaz.
- **PD-01** tek dilim 10–18 @A → gün 480 dakika, A'da.
- **PD-02** (a) 18–02 → 480, başladığı günde; (b) 10–14 @A + 18–21 @B → tek gün, 420 = 240 @A + 180 @B.
- **PD-03** uyarlanmış (yukarıda).
- **PD-04** ücretli etiket (yıllık, hastalık, doğum) → 0 çalışılan dakika; gün ücretli izin günüdür, izin günü sayılmaz.
- **PD-05** dinlenme ya da ücretsiz etiket (Weekly Off, Day Off, Unpaid) → 0 dakika, ücretli değil; yalnız penceredeki tarih kalır.
- **PA-01** 48 sa kontrat, ev biriminde 2700 dk plan, 1 hastalık günü → fixed 2400, OT 300, izin 480.
- **PA-02** PA-01'in yıllık izinli hâli → aynı sonuç; her ücretli tip aynı sayılır.
- **PA-03** `annualLeaveDays` = 1, `paidLeaveDays` = 0 → fixed 2700, OT 0, izin 0; bütçeyi yalnız ücretli gün sayısı keser.
- **PA-04** iki birim: A (ev) 1080 → fixed 1080, OT 0; B 1980 → fixed 1800, OT 180. Fazla mesai planlayan birime düşer.
- **PA-05** PA-04 + B'de 1 yıllık gün → bütçe 2400; A 1080 / 0; B 1320 / 660, izin 480.
- **PA-06** kontrat 0, plan 2700 → fixed 2700, OT 0; kontrat yoksa fazla mesai kavramı da yoktur.

**Tuzaklar.**
- `fixed_hours` `numeric(6,2)`'dir; `× 60` float'la hesaplanmaz (M17-09).
- Footer ortalaması kaldırılmış satırı saymaz; okuyucu yalnız canlı satır verir.
- PA-03 tek modelde (Ç4) oluşmaz, çünkü yıllık izin hep ücretlidir; vaka saf girdi olarak test edilir.
- Pazar 22:00–02:00 dilimi Pazar'ın haftasındadır (başladığı gün), Pazartesi'nin kilidine girmez.

> **Kart düzeltmesi (2026-12-20, M17-13 uygulaması sırasında) — uygulamanın kart metninden ayrıldığı yerler.**
> 1. **İzin sayıları kişinindir, birimin değil.** Kart *"Birim başına: … `annualLeaveDays` ve `paidLeaveDays`"* der; ama Tappa'da
>    bir günün etiketi izin kaydınındır (00142'nin başlığı, *Liste düzeltmesi* 1: `planned_shifts`'te etiket sütunu yok) ve birim
>    taşımaz. Bu yüzden `Mark`'ın birimi yoktur; `PersonWeek` birim başına `PlannedMinutes` / `PlannedDays` / `Shifts`, kişi başına
>    `AnnualLeaveDays` / `PaidLeaveDays` taşır. Bütçe zaten *"bütün birimlerin"* ücretli gününü okuduğu için PA-05'in sonucu
>    değişmez; kaynağın *"Branch B'de 1 yıllık gün"*ü kişinin bir yıllık günü olarak yazıldı.
> 2. **`Mark.Annual`.** `annualLeaveDays`'i saymak için etiketin yıllık izin olduğunu bilmek gerekir; paket iki sınıfı
>    (`PaidLeave`, `RestOrUnpaid`) bilmeye devam eder, yıllık olduğu ayrı bir bayraktır (tipin sınıfı gibi M17-20'den gelir). Ç4
>    gereği yıllık izin hep ücretlidir: `Annual` ve `RestOrUnpaid` birlikte gelen etiket `ErrNotAMark`'tır (M17-13 ikinci tur).
>    PA-03'ün *"ücretli sayısı olmayan yıllık sayı"*sı etiketlerden doğmaz; `Allocate`'e verilen saf bir `PersonWeek` girdisidir.
> 3. **Yazma yolunun iki sorusu** `FirstOverlap(segments)` (birimleri okumaz; SH-14) ve `Clash(slice, existing)`'tir: `Clash`
>    dilimin **kendi biriminin** satırını hiç çakışma saymaz (SH-15 — hücre kendi satırlarını değiştirir) ve başka tarihi
>    karşılaştırmaz (SH-11). M17-14 sahiplik ayrımını ayrıca yapmak zorunda kalmaz.
> 4. **Kontratsız izin değeri.** `Allocation.Leave` kontrat yokken de `Contract.LeaveMinutes`'ın değeridir (standart gün, yoksa
>    8 sa — LR-02/LR-03); `Budget` yine `max(0, 0 − Leave) = 0`'dır ve dağıtım `fixed = planned`'dır. Formül tek koldan uygulanır.
> 5. **Ek kapı.** *"Float yok"* `go list -deps`'e ek olarak kaynak taramasıyla da ölçülür (`TestShiftplan_HasNoFloat`: `float32`,
>    `float64` adı ya da kayan noktalı sabit yok; pozitif kontrollü).

## M17-14 — Replace-day yazımı ve plan kilidi zorlaması

- **Bağımlılık:** M17-12, M17-13, M17-04 (kapsam, rota envanteri), M17-08 (tarihli birim), M17-05 (istihdam penceresi)
- **Kırmızı çizgi:** §4.5 (kapsamın tenant içi karşılığı, Ç1), §6, ADR 0025. §4.6'ya değmez: tap yolu bu yazmaya girmez.
- **Araç:** yapıcı + agent `tappa-db-migrator` (sorgular) · **Mercek: iki**
- **Commit:** `feat(shifts): replace a unit's days under the plan lock`

**Amaç.** Planın tek yazma yolunu kurmak: bir kişinin bir birimdeki bir ya da birkaç gününü tek işlemde, günlüğüyle yeniden yazmak.
Bütün doğrulamalar bütün tarihler için yazmadan önce koşar (HR-REF §2.4, §2.12/4).

**Kapsam.**
- **Komut.** `{kişi, birim (lokasyon, departman), tarihler, dilimler}`.
  - Tarihler: 1–7 tane, farklı ve aynı ISO haftasında.
  - Dilimler: 0–8 tane, her biri `HH:MM–HH:MM`.
  - Etiket alanı yoktur (*Liste düzeltmesi* 1; M17-23 ekler).
  - **Kart seçimi.** Tarihler tek haftadır, çünkü tek tüketici modalın yedi gün düğmesidir (PAGES §A.7.1); toplu yazma M17-15'in
    yoludur. Dilim sayısı dış girdi olduğu için sınırlıdır (CLAUDE.md §7).
- **Sıra.** Her adım bütün tarihler için koşar ve hiçbir şey yazılmadan önce biter.
  0. **Sınır.** Biçim; tarih ve saat ayrıştırma (M17-13); `start ≠ end`. İhlal 400'dür; cümle *"Each shift must have different start
     and end times"*dır (PAGES §A.7.1).
  1. **İşlem ve kilitler.**
     - İlk ifade `Actor.Mark`'tır (`internal/adminauth/actor.go:59`).
     - Ardından kişi başına bir **vardiya kilidi** alınır:
       `pg_advisory_xact_lock(hashtextextended('shift-plan:' || tenant || ':' || employee, 0))`.
     - Bu, dokunuşun kişi kilidinden (`db/queries/transactions.sql:233`, öneksiz anahtar) ayrı bir ad alanıdır. Plan yazması hiçbir
       dokunuşu bekletmez, dokunuş da planı beklemez.
     - Gerekçe: aynı kişiye iki birimden gelen eşzamanlı iki yazma, kilit olmadan çapraz birim çakışmasını ikisi de görmeden
       geçebilirdi (oku-sonra-yaz).
  2. **Kapsam.**
     - `adminauth.ReadActor` aynı işlemde okunur (`internal/adminauth/scope.go:58`).
     - Karar `permission.Decide(actor, ActShiftPlan, Target{Locations: [birimin lokasyonu]})`'dır
       (`internal/permission/permission.go:221`).
     - Kapsam dışı birim, var olmayan birimle aynı cevabı alır (M17-04 notu 4): tek tip ret, kayıt yok, audit yok.
     - Kişi işletmenin herhangi bir kişisi olabilir; kapak vardiyası budur (HR-REF §2.1). Ret cümlesi kişi hakkında bilgi taşımaz.
  3. **Kilit.**
     - Bir tarihin haftası kilitliyse 403: *"The schedule for the week of YYYY-MM-DD is locked…"* (HR-REF §2.5; cümlenin kalanını kart
       yazar).
     - Kural yöneticileri de bağlar ve istisnası yoktur (Ç7).
     - Saat sunucunundur (`Staff.now` deseni), dilim işletmenindir (`GetTenantClock`).
     - DB kemeri M17-12'dedir; kemerin reddi de aynı hataya çevrilir. Uygulama ile veritabanının saati arasındaki kayma sınırda
       kemeri kazandırabilir; sonuç yine 403'tür.
  4. **Kendi dilimleri.** Kaydın dilimleri birbiriyle çakışırsa 409: *"Shift rows overlap each other…"* (SH-14).
  5. **Kişi.**
     - Kişi işletmede vardır ve arşivli değildir (`deactivated` değil).
     - Her tarih istihdam penceresindedir: alanlar doluysa `hire_date ≤ tarih ≤ termination_date` (`workweek.Employment`).
     - **Kart seçimi.** Kaynak burada sessiz. Kural HR-REF §2.3'ün *"active"*'inden ve §2.12/12'nin istihdam tarihi süzgecinden
       türetildi: ayrılmış kişiye plan yazılmaz.
     - **Sıra bir ifşa kuralıdır (2. tur, 2026-12-20).** Kişiyi bilmeyi gerektirmeyen her ret (kilit, kendi dilimleri) kişiden önce
       gelir. Aktörün `ActEmployeeRead` ile okuyamadığı kişi (başka şubenin kapak kişisi; ev şubesi profil lokasyonudur) için arşivli,
       istihdam dışı ve var olmayan kişi **tek, tarihsiz** cevaptır (404); okuyabildiği kişiye tarih söylenir (409).
  6. **Sahiplik ve çapraz birim.**
     - Her tarih için kişinin bütün canlı satırları okunur, bütün birimlerde.
     - Bir satır bu hücrenindir ⇔ birimi hedef çifttir. Başka birimin satırı korunur.
     - Yeni bir dilim başka birimin bir satırıyla çakışırsa 409 (SH-12).
     - Cümlenin öteki birimi ve saatini adlandırıp adlandırmayacağı *Açık sorular* #26'nın (Q85) cevabıdır. Cevaba dek cümle
       birimi ve saati **adlandırmaz**: *"This employee already has a shift at another unit at that time on <date>."* Dar seçenek
       budur; cevap gelince genişler.
  7. **Yazma.**
     - Bir ebeveyn yazılır (`replace_days`).
     - Her tarih için hücrenin canlı satırları kaldırılır (`removed` çocuğu).
     - Her dilim bir satır ve bir `created` çocuğu olur.
     - Dilim yoksa gün boşalır, yani plansız kalır.
- **Tek satırlık işlemler** (oluştur, yalnız saat düzenle, sil).
  - Ayrı uç yoktur (*Liste düzeltmesi* 4).
  - Her biri tek tarihli bir replace-day'dir: hücrenin canlı satırları, artı yeni, değişmiş ya da eksik dilim.
  - Bedel: iki sekmeden aynı hücreye eşzamanlı iki kayıtta ikincisi birincisini yeniden yazar. Kilit ikisini sıraya koyar;
    kaynakla aynıdır.
- **Öz-plan.** Bağlı yöneticinin kendi vardiyasını planlaması reddedilmez.
  - **Kart seçimi.** ADR 0037'nin öz-karar listesi (ADR 0052 §5.3'teki yedi madde) planı saymaz.
  - Plan brüttür; saati, kararı, fazla mesaiyi ya da iş gününü değiştirmez ve geç kalmayı beslemez (açık konu 8).
  - Etiket (planlı izin) M17-23'te izin kararının kuralına bağlıdır.
- **Uç.**
  - Panel POST'udur ve `mountWriting`'in ana grubundadır (ADR 0025): askıdaki işletmede reddedilir. İstisna listesi genişlemez.
  - M17-04'ün rota envanterinde *kapsamlı* sınıftadır (`internal/handler/scope.go:85`).
  - Origin denetimi `ProtectWriting`'dedir (`internal/handler/adminlogin.go:987`).
  - Cevap bir HTMX parçasıdır. Hata metinleri bu kartta, modalın kırmızı yuvası M17-17'dedir.
- **Okuyucu.** Canlı satırların tek sorgu ailesi (M17-12'nin biçimi): birim × hafta ve kişi × gün (bütün birimler).

> **Devir notu (2026-12-20, M17-12'nin güvenlik denetiminden — D4).** DB, departmanın o lokasyonun altında olmasını **hiçbir rol için**
> tutmaz: `planned_shifts`, `shift_log` ve `shift_templates`'in lokasyon ve departman anahtarları ayrı ayrı tenant içidir
> (`00142_plan_shifts_per_unit.sql:22-25`; `departments`'a yeni bir tekil anahtar dokunuş yolunun bir ebeveynine dokunurdu). Bu kartın
> yazarı birim çiftini yazmadan önce `departments`'tan doğrular (`departments.location_id = birimin lokasyonu`, aynı tenant) ve uyuşmayan
> çifti 400 ile reddeder; bir test uyuşmayan çiftin hiçbir satır yazmadığını ölçer. Commit'teki kilit reddi (00143) `Commit`'in hatası
> olarak gelir; yazar onu da `ErrWeekLocked`'a çevirir. ADR 0052 *"M17-12 uygulama notu"* madde 12 ve bedel (b).

> **Kart düzeltmesi (2026-12-20, yapıcı).**
> - **Vektörlerin tarihleri.** SH-12'nin 2026-06-01'i, SH-16'nın 2026-06-02'si ve SL-04'ün *"kabul"*ü DB'ye karşı kartın tarihleriyle
>   koşamaz: 00142/00143'ün kemerleri veritabanının kendi saatini (`clock_timestamp()`) okur, hiçbir test onu oynatamaz ve o hafta
>   kilitlidir. DB testleri vektörleri **iki hafta sonrasının aynı gününe** taşır (vektörün içeriği saatler ve birimlerdir). SL'nin
>   kelimesi kelimesine anları (SL-04 21:59:59Z, SL-05'in iki anı, SL-03 kış) saf testte Go kapısında (`TestLockedWeek_SL`) ve — ret
>   oldukları yerde — uçtan uca koşar (Go kapısı yazmadan önce reddeder; hiçbir şey yazılmaz). SL-04'ün kabul biçimi uçtan uca, iki
>   hafta sonrasının kilit anından bir saniye önceye enjekte edilen saatle koşar. *"DB kemeri"* satırı: servisin saati 2020'de, tarih
>   2020-06-17 — Go kapısı geçirir, 00142'nin INSERT tetikleyicisi `tappa_app`'te reddeder, cevap aynı `ErrWeekLocked`. Commit'teki ret
>   (D4'ün ikinci yarısı) sahip bağlantısında yazılıp `tappa_app` olarak commit edilen bir test veritabanı sarmalayıcısıyla ölçülür.
> - **SH-16 (a).** A'nın 10–14'ü B'nin 11–19'uyla SH-12'nin kuralıyla çakışır: 409'dur ve B'nin satırı canlı kalır. Kabul edilen bir
>   A yazması için çakışmayan 07–10 eklendi; A hücresini boşaltınca da B'nin satırı canlı kalır. Üç durumda da B canlıdır.
> - **Bütün tarihler önce.** *"Yalnız yedincisi kilitli"* biçimi yoktur: yedi tarih tek haftadır, kilit haftanındır. Yerine: yedincinin
>   çakışması ve yedincinin istihdam dışı olması (çıkış tarihi Cumartesi) — ikisinde de hiçbir tarih yazılmaz.
> - **409 cümlesi.** Q85 (a) ile cevaplandı (2026-12-20): cümle tarihi, öteki birimin adını (*Venue · Department*) ve saatini adlandırır;
>   yalnız düzenlenen kişi, yazılan haftanın tarihleri, ve yalnız kapsam hedef birime izin verdikten sonra.
> - **Uyuşmayan çift ve kapsam.** Karar hedefi birimin lokasyonu ve uyuşmayan çiftte departmanın lokasyonudur: şube yöneticisi kapsamı
>   dışındaki departman hakkında bir şey öğrenmez (404, var olmayan birimin cevabı); kapsam ikisine izin verirse 400. Kemer
>   `InsertPlannedShift`'in kendisindedir (`INSERT … SELECT … WHERE` — uyuşmayan çift satır yazmaz).
> - **İstihdam dışı gün** 409'dur (kart statüsünü yazmamıştı; çakışmanın ailesidir: komut geçerli, plan kişinin durumuyla çatışıyor).
>   Arşivli ve başka işletmenin kişisi 404'tür.
> - **Redline kodu R5f'dir** (devir (a); R5e zaten `set_config` adlarının kuralı). 00143 testinin kilit ölçümü (devir (c)) dördün
>   değil, 00142'nin dokuz Down tablosunun dışını ölçer: test dokuzu baştan ACCESS EXCLUSIVE tutar ve `pg_locks` o modlarda yeni bir
>   kilidi gösteremez. Ölçüm genişletilmedi, yorum ve mesajlar düzeltildi.
> - **CLAUDE.md §3 satırı** aynı commit'te önerildi (Q88; kullanıcı onaylar).
>
> **Kart düzeltmesi (2026-12-20, yapıcı — 2. tur, iki merceğin bulguları; sıra kararı orkestratörün, önerilen seçenek).**
> - **Sıra değişti:** sınır → mark → kişi kilidi (sunucu saati kilitten sonra okunur) → kapsam + çift → **plan kilidi** → **kendi
>   dilimleri** → kişi / istihdam → çapraz birim → yazma. İlk sıra (kişi kilitten önce) bir kâhindi: şube yöneticisi başka şubenin
>   kişisinin uuid'iyle kendi biriminde, kilitli geçmiş tarihlerle ya da bilerek çakışan dilimlerle (hiçbir şey yazılmaz) ikili arama
>   yaparak o kişinin işe giriş ve çıkış tarihini ve arşivli olup olmadığını okuyabilirdi (Ç1; `permission.go`'nun *"yalnız ad, kod
>   ve departman adı"*'na aykırı).
> - **Okunamayan kişiye tek cevap:** aktörün `ActEmployeeRead` kapsamında olmayan kişi (ev şubesi profil lokasyonudur,
>   `tenant.PersonInScopeTx`'in kuralı) için arşivli, istihdam dışı ve var olmayan kişi aynı 404 ve aynı cümledir, tarih yoktur.
>   Kapsamdaki kişi bugünkü tarihli cümleyi alır. Test: `TestReplaceDaysDB_ACoverPersonIsNotRead`.
> - **Kalan bedel (adlandırılmış):** kapsam dışı kişiye **başarılı** bir yazma kişinin var, aktif ve o gün istihdamda olduğunu
>   gösterir — ama gerçek bir plan satırı ve yöneticinin kimliğiyle bir `shift_log` girdisi bırakır, yani izlidir.
> - **Go kapısı kendi başına ölçülür:** iki hafta sonrasının haftası (DB kabul eder), servis saati o haftanın kilit anında ve bir
>   dakika sonrasında → `ErrWeekLocked`. Kapı silinirse, `s.now()` yerine `time.Now()` ya da işletme dilimi yerine UTC kullanılırsa
>   kırmızıdır.
> - **Uyuşmayan çiftli satır çakışmadan kaçmaz:** yazarın "başka birim" saydığı satırın çakışma anahtarı hiçbir zaman hedefin anahtarı
>   olmaz (`otherKey`; departmanı hedefinkiyle aynı olan uyuşmayan satır lokasyonuyla anahtarlanır). Test:
>   `TestReplaceDaysDB_AMismatchedRowStillClashes`.
> - **Çakışma cümlesinin izi (Q85) için `audit_log` satırı yazılmadı:** 409 bir okuma cevabıdır ve reddedilen yazma hiçbir satır
>   bırakmaz (kartın kuralı); iz istenirse ayrı bir karardır.

**Kabul kriterleri.**
- **SH-12…16** DB'ye karşı tablo testinde koşar; satır adları vaka kimliğidir.
- **SL zorlaması** enjekte saatle, `Europe/Malta`'da:
  - SL-04: 06-17 tarihli dilim, şimdi 2026-06-14T21:59:59Z → kabul.
  - SL-05: şimdi 2026-06-14T22:00:00Z ve 2026-06-17T12:00Z; tarihler 06-15, 06-17 ve 06-21 → 403, hiçbir şey yazılmadı.
  - Kış anı (SL-03) ayrı bir satırdır.
  - DB kemeri: Go kontrolünü atlayan bir yazma (test yolu) `tappa_app`'te tetikleyiciden reddediliyor ve aynı hataya çevriliyor.
- **Bütün tarihler önce.** Yedi tarihli bir kayıtta yalnız yedincisi çakışıyor ya da kilitli → hiçbir tarih yazılmıyor (HR-REF
  §2.12/4).
- **Kapsam.**
  - Şube yöneticisi kapsam dışı birime yazamıyor; cevap var olmayan birimin cevabıyla aynı.
  - Kapsam okunamazsa 503 (`writeFailed`).
  - Kapsamı boş yönetici hiçbir birime yazamıyor.
  - Merkez ve sahip her birime yazabiliyor.
- **Eşzamanlılık** (`-race`).
  - Aynı kişiye iki birimden eşzamanlı ve birbiriyle çakışan iki kayıt: N goroutine'de tam olarak biri yazılıyor.
  - Plan yazması sürerken aynı kişinin dokunuşu sınırlı sürede commit ediyor; kilit ad alanları ayrı.
- **Günlük.** Her başarılı kayıt bir ebeveyn ve kaldırılan ya da yazılan her satır için birer çocuk bırakıyor. Reddedilen kayıt hiçbir
  satır bırakmıyor.
- **Kişi.** Arşivli kişiye ve istihdam penceresi dışındaki bir güne yazma reddediliyor.
- **Uç.** Askıdaki işletmede POST reddediliyor; rota envanteri yeni rotayı sınıflandırıyor.

**D testleri — her vakanın sabitlediği.**
- **SH-12** A'da 17–23 var; B 2026-06-01'e 10–17 kaydeder → 409. Hiçbir şey yazılmaz, A'nın satırı yerinde kalır.
- **SH-13** aynı başlangıç; B 10–16 kaydeder → kabul. Kişinin o gün iki satırı olur.
- **SH-14** tek kayıtta 10–15 ve 14–18 → ret; hiçbir şey yazılmaz.
- **SH-15** A'da 08–16 var; A 09–17 kaydeder → tek satır 09–17 kalır, eskisi `removed`.
- **SH-16 (a)** ev birimi A; 2026-06-02'de B'de 11–19 kapak vardiyası var. A kendi hücresine 10–14 kaydeder, ayrıca hücresini
  boşaltır → B'nin satırı iki durumda da canlı kalır. *Weekly Off* biçimi M17-23'tedir. **(b)** uygulanmaz, çünkü birim zorunludur
  (M17-12'nin 23502 vakası).
- **SL-04, SL-05** zorlamada, yukarıdaki gibi. SL-01…05'in saf hâli M17-09'da koşar (`TestWeek_PlanLock`).

**Tuzaklar.**
- **Hafta kilidi bu yazmaya girmez.** M17-31'in *"birim kilidi ilk ifade"* kuralı Work Hours kilidi içindir. İş saati kilidi planı
  kilitlemez (HR-REF §2.2); bu kart o anahtarı almaz.
- **Kaldırma bir INSERT'tir.** Satırı silen bir sorgu yazılmaz.
- **Sızıntı.** 409 cümlesi öteki birimin adını taşırsa, Q85 cevaplanmadan kapsam dışı veri görünür.
- **Profil ile plan ayrıdır.** `MoveEmployee` profil şubesini hemen değiştirir; grid üyeliği tarihli atamadandır (M17-08). Bir
  satırın birimi her zaman satırın kendisindedir, kişinin profilinden türetilmez (HR-REF §2.12/2).

## M17-15 — Şablonlar ve haftayı kopyala

- **Bağımlılık:** M17-14, **M17-23** (etiket kolu — *Liste düzeltmesi* 1)
- **Kırmızı çizgi:** §4.5, §6, ADR 0025
- **Araç:** yapıcı · **Mercek: iki**
- **Commit:** `feat(shifts): copy a week and apply a template`

**Amaç.** Haftayı kopyalamayı ve şablon uygulamayı replace-day'in toplu tekrarı olarak kurmak. Sonuç, haftayı elle düzenleyicide
yeniden girmekle anlamca aynı olmalıdır (HR-REF §2.10, §2.12/6).

**Kapsam.**
- **Şablon kaydet.**
  - Birimin haftasının canlı satırları ve etiketleri dilimlere çevrilir: `day_offset`, saat ya da `off_code`.
  - Ad 1–120 karakterdir, kırpılır ve birimin canlı şablonları arasında tekildir; çakışma 409'dur.
  - Kilitli bir haftadan kaydetmek serbesttir (HR-REF §2.5).
  - Boş haftadan şablon kaydı 400'dür. **Kart seçimi:** sıfır dilimli bir şablon hiçbir şey uygulamaz.
- **Şablon listesi.** Ad, dilim sayısı, kaynak haftası ve çalışılan/etiket dilimi ayrımı (PAGES §A.14/10). Önizleme yapılmaz
  (adlandırılmış).
- **Şablon sil.** Yumuşak silmedir; `audit_log`'a tek satır yazar.
- **Haftayı kopyala ve şablon uygula.**
  - Komutlar: `{birim, kaynak Pazartesi, hedef Pazartesi, mod}` ve `{şablon, hedef Pazartesi, mod}`.
  - Modlar:
    - `check` (varsayılan): bu birimde hedef günlerden birinde kişinin satırı ya da etiketi varsa hiçbir şey yazılmaz;
      `conflictDates` döner;
    - `overwrite`: hedef günler yeniden yazılır;
    - `skip`: çakışan günler atlanır, kalanlar yazılır. PAGES §A.14/11'in önerisidir ve uygulandı.
  - Sonuç: `created` / `updated` / `skipped` ve `conflictDates`. Öneri: tarih başına kişi listesi de döner.
- **Kaynak haftanın üyeliği** tarihli atamadandır (HR-REF §2.10, §2.3): kaynak Pazartesi'deki ev kadrosu, artı o birimde satırı
  olan kapak kişileri.
  - Dilimler (kişi, gün) başına gruplanır ve her gün replace-day'in kuralıyla yazılır; bölünmüş vardiya korunur.
  - Etiket aynı etiket olarak varır, asla `00:00–00:00` çalışılmış bir satır olarak değil (M17-23'ün yazması).
- **Doğrulamalar** replace-day'inkilerdir: kendi çakışma, çapraz birim, kilit (hedef haftanın Pazartesi'si) ve etiket sınırları
  (M17-23).
  - Bu birimdeki bir çakışma `check`'te çatışma sayılır.
  - Çapraz birim çakışması, kilit ya da etiket sınırı ise **bütün işlemi** düşürür ve ilk ihlali kişi ve tarihle adlandırır.
  - **Kart seçimi.** HR-REF §2.12/4: yarım yazılmış hafta kalmaz. Kısmi başarı yalnız bu birimdeki çatışmanın `skip`'idir.
- Kaynakta olup hedef haftada istihdamda olmayan ya da arşivli kişinin günleri `skipped` sayılır.
- Boş kaynak hafta ya da boş şablon 400'dür.
- Her işlem tek işlemdir ve tek ebeveyn yazar (`copy_week` / `apply_template`); her satır için bir çocuk.
- **Yetki.** Hedef birimde `ActShiftPlan`. Kopyalanan kişiler arasında başka şubeden kapak kişileri olabilir; yazma birimin kapsamına
  bağlıdır, kişiye değil (M17-14).
- **Büyüklük.** Seed'de ve 300 kişilik sentetik bir birimde tek işlemin süresi ölçülür ve kartın altına yazılır.
- **Uç.** `mountWriting`'in ana grubu ve rota envanteri (M17-14 gibi).

> **Devir notu (2026-12-20, M17-12'nin güvenlik denetiminden — D5).** Şablonun *"dondurulmuş anlık görüntü"* olması DB'de tutulmaz.
> `tappa_app` var olan ya da silinmiş bir şablona dilim ekleyebilir (`shift_template_slots`'ta yalnız INSERT ve tenant içi şablon
> anahtarı var); bir `apply_template` ebeveyni başka birimin şablonunu adlandırabilir (`shift_log.template_id` yalnız tenant içi anahtar).
> Bu kartın yazarı üçünü de tutar ve her birini bir testle bağlar:
> - dilimler yalnız şablonu doğuran işlemde yazılır; var olan bir şablona sonradan dilim eklenmez;
> - silinmiş şablon uygulanmaz ve ona dilim yazılmaz;
> - `apply_template` ebeveyni yalnız kendi biriminin (`location_id`, `department_id`) canlı şablonunu adlandırır.
>
> ADR 0052 *"M17-12 uygulama notu"* bedel (e).

> **Devir (M17-16 → M17-15)** (2026-12-21). Shifts sayfası bu kartın iki düğmesini çizmedi; yerleri ve verisi hazırdır:
> - **Copy to next** ve **Apply template** düğmeleri grid'in araç çubuğunda (`web/templates/pages/shifts.templ`, `shiftsToolbar`) bu kartın
>   uçlarıyla gelir. Yalnız `CanPlan` (`ActShiftPlan`) varken çizilir.
> - **Kilitli haftanın ipucu.** Kilitli haftada Apply template kapalıdır ve nedenini ipucunda söyler (PAGES §A.5). Copy to next kaynak
>   haftanın değil **sonraki haftanın** kilidini ölçer: `shifts.Grid.NextLocked` hazırdır (`TestGridDB_TheLockIsTheServersClock`).
> - **Demo seed.** M17-16 seed yazmadı. Plan yazması `tappa_app` + aktör işareti ister (00142); seed bu kartın kopyalama ucuyla bir
>   birimin bu ve gelecek haftasını sahip olarak yazar (M17-12'nin seçimi 6, skill `tappa-seed`).

**Kabul kriterleri.**
- Bölünmüş vardiyalı, etiketli ve kapak kişili bir hafta kopyalanınca hedef hafta kaynakla dilim dilim aynı; etiketler etiket olarak
  geliyor.
- `check` çakışmada hiçbir şey yazmıyor ve tarihleri dönüyor; `overwrite` yazıyor; `skip` yalnız çakışmasız günleri yazıyor; üç
  sayı doğru.
- Başka birimin satırı hiçbir modda değişmiyor.
- Hedef hafta kilitliyse 403. *Copy to next* bir sonraki haftanın kilidini ölçer (HR-REF §2.5).
- Kaynak üyeliği: kaynak haftadan sonra başka birime taşınan kişinin kaynak satırları kopyalanıyor (o haftanın Pazartesi'sindeki
  atamaya göre).
- Bir çapraz birim çakışması işlemi bütünüyle düşürüyor; ne satır ne günlük kalıyor.
- Şablon adı tekilliği büyük/küçük harf duyarsız; silinmiş bir şablonun adı yeniden kullanılabiliyor.
- Kopyalama ve uygulama, elle düzenlemenin günlüğünü yazıyor: ebeveyn ve çocuklar.

**D testleri.** —

**Tuzaklar.**
- Kaynak hafta kilitli olabilir; kilitli haftayı okumak serbesttir.
- Şablon dilimi artık istihdamda olmayan bir kişiyi adlandırabilir; o kişinin günleri `skipped` sayılır.

> **İleri not (2026-12-21, Faz C planı; üçüncü göz Y2c, D8) — etiketler kopyada ve şablonda.** Bu kartın *"etiketler dilime çevrilir"*
> cümlesi M17-23'ün devriyle daralır:
> - **Şablon** yalnız dinlenme etiketlerini (`weekly_off`, `day_off`) saklar. 00144 `shift_template_slots`'a bunu zorlayan bir CHECK ekler
>   (M17-20). Yıllık, ücretsiz, hastalık ve doğum etiketleri atlanır ve sonuç raporunda sayılır (yalnız tam görünümdeki kişiler için).
> - **Kopyala** etiketleri yalnız tam görünümdeki kişiler için okur ve yazar.
> - Kapak kişisi için sabit bir cümle yazılır, sayı yazılmaz.
> - Kilitler önce bütün `'shift-plan:'`, sonra bütün `'leave:'` anahtarlarıdır, kişi uuid'inin bayt sırasıyla.
>
> Ayrıntı M17-23'ün 8. seçimindedir.

> **Kart düzeltmesi (2026-12-21, M17-15 yapıcısı).** Uygulamanın kart metninden ayrıldığı ve kartın açık bıraktığı yerler:
> 1. **Migration yok.** 00142'nin tabloları, 00144'ün `off_code` CHECK'i ve etiket kolu yeterli. Yeni sorgular `db/queries/shifts.sql`'de
>    (`InsertCopyWeekEntry`, `InsertApplyTemplateEntry` — birimi şablondan ifadenin içinde okur —, `ListLiveUnitShiftsOnDays`,
>    `GetLiveShiftTemplate`, `LockLiveShiftTemplate` (`FOR SHARE`: uygulama sürerken silme bekler), `ListShiftTemplateSlots`,
>    `ListLiveShiftTemplates`, `InsertShiftTemplate`, `InsertShiftTemplateSlot`, `DeleteShiftTemplate`).
> 2. **Sıra** (`internal/domain/shifts/bulk.go` paket yorumu): sınır → işaret + aktör → kaynak (birim kapsamda, `ActShiftPlan`; kapsam
>    dışı birim = olmayan birim, kapsam dışı birimin şablonu = olmayan şablon; boş kaynak 400) → bütün `'shift-plan:'` sonra bütün `'leave:'`
>    kilitleri (uuid bayt sırası), sunucu saati onlardan sonra → hedef haftanın kilidi (403) → kaynağın kendi dilimleri (SH-14) → kişiler
>    (yazılamayan gün `skipped`) → çatışmalar → kişi ve içerik grubu başına replace-day'in kendi adımları (`planDays`, `writeDays`; M17-14'ün
>    `ReplaceDays`'i bu iki parçaya ayrıldı, davranışı değişmedi).
> 3. **Çatışma** = hedef günde kişinin bu birimdeki canlı satırı ya da canlı **planlı** etiketi (bir replace-day'in kaldıracağı şey).
>    Artık yalnız planlı olmayan etiket (onaya gönderilmiş ya da onaylanmış) çatışma değildir: etiket kolu ona 409 verir ve bütün
>    işlem düşer; dilim kolu onu korur.
>    `updated` üzerine yazılan çatışma günlerini sayar (içerik aynı olsa da).
> 4. **Kaynağın kişileri grid'in satırlarıdır:** kaynak Pazartesi'deki ev kadrosu ve o hafta birimde **satırı** olanlar. Birimde yalnız
>    etiketi olan (satırı olmayan) kapak kişisi kaynakta yoktur — grid de onu çizmez.
> 5. **Tam görünüm** = kişinin ev birimi `ActLeaveMark` kapsamında; kopyada kaynağın **ve** hedefin Pazartesi'sinde, uygulamada hedefin,
>    kayıtta kaynağın Pazartesi'sinde. Sabit cümle (`LabelsWithheld`) kaynağın kişilerinden biri tam görünümde değilse **etiketi olsun
>    olmasın** yazılır: yalnız etiketi olana yazmak etiketin varlığını söylerdi.
> 6. **Aynı birimde dilim ve etiket aynı gündeyse** (gerçek izne dönmüş etiket dilimini korur) dilim kazanır — grid'in hücre önceliği
>    (M17-23 seçim 5). Bir kişinin aynı içerikli günleri tek replace-day'dir; ret `BulkError`'dır: kişinin adı ve ihlalin kendi tarihi
>    (çakışma, istihdam), yoksa grubun ilk tarihi. Mesajı adı taşımaz.
> 7. **Tembel ebeveyn.** Ebeveyn ilk yazılan grupta doğar; hiçbir gün yazılmazsa (hepsi `skip`) ebeveyn yoktur, sayfa *"No shifts
>    touched."* der.
> 8. **Kişi kontrolleri** (yok, arşivli, istihdam dışı) ret değil `skipped`'dir ve `ActEmployeeRead` sorulmaz. **Adlandırılmış bedel:**
>    kapak kişisi kapsam dışındayken arşivli olduğu ya da istihdamı bittiği `skipped` sayısından çıkarılabilir; kart sayıyı istediği için kabul edildi.
> 9. **Şablon kaydı ve silmesi** tek `audit_log` satırı yazar (`shift_template.saved` / `.deleted`); `detail` kimlikleri ve dilim
>    sayısını taşır, **adı taşımaz** (yöneticinin serbest metni). Kopya ve uygulama audit yazmaz: kayıtları `shift_log`'dur.
> 10. **Arayüz.** Sayfa betiksizdir: araçlar `<details>` menüsü ve formdur, cevap sonuç sayfasıdır (`AdminShiftsBulk`); çatışma sayfası aynı
>     basışı `mode=overwrite` ve `mode=skip` ile yeniden gönderen iki form taşır. *Copy to next* yalnız sonraki haftaya kopyalar (uç her
>     kaynak/hedef çiftini alır); *Apply template* gösterilen haftaya uygular. Silme onay penceresi yoktur (betik yok); yumuşak silmedir.
> 11. **Bir günde 8'den çok dilim** (yalnız sahibin elle yazdığı bir kaynakta olabilir) replace-day'in sınırıyla `ErrInvalid`'dir ve
>     işlemi düşürür.
> 12. **Büyüklük.** `TestCopyWeekDB_ThreeHundredPeople` 300 kişi × 5 gün (1800 satır) tek kopyayı CI'da `-race` altında 60 sn sınırına
>     bağlar; izin yarısı bağlıyken (`FullView`, `UnitLabels`, `LockPerson`, `PlanDays`) aynı ölçüyü
>     `TestBulkDB_ThreeHundredPeopleWithTheLeaveHalf` 120 sn sınırıyla koşar (ikinci tur). CI `-v` koşmadığı için tam süre görünmez;
>     kesin rakam ve seed ölçümü M17-19'a devirdir (madde 19).
> 13. **Demo seed yazılmadı** (M17-16'nın devri): M17-19'a devirdir (madde 19) — seed kopyalama ucunu sahip olarak çağırmalı.
>
> **İkinci tur (2026-12-21, iki denetçinin bulguları).** Kod değişmedi; eksik olan test ve belgeydi.
> 14. **Kilit sırası kabul testi** (M17-23 devri madde 11; `internal/domain/leave/bulk_lock_db_test.go`, gerçek Postgres, `-race`).
>     (a) Deterministik: başka bir işlem büyük uuid'li kişinin `'shift-plan:'` anahtarını tutarken kopya bekler; beklerken `pg_locks`
>     kopyanın küçük uuid'in `'shift-plan:'` anahtarını tuttuğunu ve **hiçbir** `'leave:'` anahtarını tutmadığını gösterir. (b) Kopya ve
>     replace-day aynı kişiler üstünde eşzamanlı (8 tur). (c) Kopya ve çok kişili `Decide`, ID'ler ters uuid sırasında (8 tur); çok
>     kişili `Decide`, tek kişilik `Confirm`'u kapsar (`Confirm` yalnız bir `'leave:'` anahtarı alır, döngü kuramaz). Üçünde de ikisi
>     biter, 40P01 yok, yarım durum yok (her kişinin hedef günü tek yazarın içeriğidir; karar iki kaydı da onaylar).
> 15. **Haftalık kotayı işlemin önceki grupları görür.** Gruplar kişinin günlerinde ilk görünüş sırasıyla yazılır (`groupsOf`); kapı
>     aynı işlemde okur. `TestBulkDB_TheWeeklyCapSeesTheTransactionsEarlierGroups`: hedefte kota dolu (Salı, Çarşamba Weekly Off),
>     overwrite önce Salı'nın dilimini yazar (Salı'nın etiketi biter), sonraki Weekly Off grubu (Çarşamba, Cumartesi) kotaya sığar.
> 16. **Kilit tablosu sınırı (adlandırılmış).** N kişilik bir kopya ya da uygulama tek işlemde 2N advisory kilidi tutar
>     (`'shift-plan:'` + `'leave:'`) ve birkaç ilişki kilidi. Paylaşılan kilit tablosu `max_locks_per_transaction ×
>     (max_connections + max_prepared_transactions)` yuvadır (varsayılan 64 × 100 = 6400); tek işlem ortalamayı aşabilir, tablo
>     dolarsa 53200 (*out of shared memory*) ve **bütün yazma düşer** — yarım durum yoktur. Kilit tablosu paylaşılır; dolduğunda
>     eşzamanlı başka işlemler de 53200 alabilir. Kişi başına üst sınır konmadı: birimin kadrosu sınırdır ve 300 kişi 600 kilittir.
>     Bir birim binlerce kişiye çıkarsa sınır (ya da parçalı yazma) yeniden açılır.
> 17. **Adlandırılmış bedeller.** (a) `heldDays`, kapak kişisinin **bu birimdeki** canlı planlı etiketini çatışma olarak adlandırır,
>     tipsiz: çatışma sayfası şubeye kişinin adını ve tarihi verir, tipini vermez. Şube o etiketi grid'de görmüyorsa günün birimin
>     planında bir şey taşıdığını öğrenir. M17-23 bedel (e)'nin uzantısıdır (etiketin sahibi birimdir; overwrite onu dilim kolunun
>     iptaliyle yerinden eder, denetlenir). (b) `overwrite` yalnız kaynağın içerik taşıdığı (kişi, gün) çiftlerini yeniden yazar;
>     kaynakta boş günlerde hedefteki satırlar ve etiketler **kalır**. Overwrite *"hedefi kaynağa eşitle"* değildir; kaynağın
>     yazdıklarında hedefin eskisini değiştirir. (c) Madde 8'in bedeli ADR 0052'nin M17-15 notunda da adlandırıldı.
> 18. **`UnitLabels` kendi kapsamını taşımaz.** Birimin verilen kişilerinin canlı etiketlerini okur; süzgeç çağıranındır (kopya ve
>     şablon kaydı onu yalnız `FullView`'un tam görünüm dediği kişilerle çağırır; hedef haftanın `heldDays` okuması herkesi verir ve
>     yalnız tipsiz planlı biti okur — madde 17 (a)). **M17-18 onu yeniden kullanmaz** — mobil/özet
>     görünüm kendi görünüm sorusunu sormalıdır; aksi halde kapak kişisinin tipi sızar.
> 19. **Devir (M17-15 → M17-19), adıyla.** Madde 12 (kopya süresinin seed üstünde ölçülüp kesin rakamın kartın altına yazılması) ve
>     madde 13 (demo seed'in kopyalama ucunu sahip olarak çağırması). M17-19 kartının devir bloğuna yazıldı.
> 20. **Küçük testler.** Kilitli hafta + açık sonraki hafta araçları (`TestShiftBulk_TheToolsOnThePage`); kapak kişisinin Sick'i
>     şubenin kaydında sayılmaz (`TestBulkDB_ATemplateKeepsTheRestLabels`); tarihli üyelik (`TestBulkDB_TheSourcesPeopleAreTheSourceMondaysHomes`:
>     kaynak Pazartesi'sinde A'da olan ayrılanın etiketi kopyalanır, hedef Pazartesi'sinde A'ya gelenin etiketi kopyalanmaz — hedef
>     Pazartesi'sine kayan bir okuma iki yönde de kırmızıdır).

> **M17-23'ten devir notu (2026-12-21; M17-23 kart düzeltmesi madde 11).** Kopya ve şablon etiket kolunu replace-day'in izin yarısından
> geçirir: her hedef için `PlanDays` → `WritePlan` **sırayla** çağrılır, böylece haftalık tavan ve sayaçlar işlemdeki önceki yazmaları
> görür. Kilitler: önce bütün kişilerin `'shift-plan:'` anahtarları, sonra bütün `'leave:'` anahtarları, ikisi de kişi uuid'inin bayt
> sırasıyla. Kabul testi: kopya ↔ replace-day ↔ `Confirm` eşzamanlılığı (kilitlenme yok, her yazar kendi cevabını alır).

## M17-16 — Shifts sayfası (masaüstü) + CLAUDE.md §9 palet istisnası

- **Bağımlılık:** M17-13, M17-14, M17-10 (tercih), M17-04 (kapsam). Etiket verisi M17-23'ten gelir; arayüzü bu karttadır.
- **Kırmızı çizgi:** §4.5 (görünümün kapsamı), §9 (palet istisnası — K4; kullanıcının onayladığı metin)
- **Araç:** yapıcı + skill `tappa-brand` · **Mercek: iki**
- **Commit:** `feat(panel): draw the Shifts page`

**Amaç.** Panelde bir birimin haftalık planını gösteren Shifts sekmesini kurmak: grid, gezinti, sütun menüsü, kilidin görünümü ve
vardiya günlüğü.

**Kapsam.**
- **Sekme ve rota.**
  - Yeni panel sekmesi *"Shifts"* (`pages.PanelTab`, `web/templates/pages/adminview.go:212` çevresi).
  - Rota envanterinde kapsamlı sınıftadır. Okuma, birimin lokasyonunda `ActShiftRead` ister.
  - URL haftayı taşır (`?unit=…&week=YYYY-MM-DD`; PAGES §A.14/8'in önerisi). Tarih Pazartesi'ye çekilir; anlamlı aralığın dışındaki
    değer sınırda 400 alır (CLAUDE.md §7).
- **Birim seçici.**
  - `adminauth.Preferences.Unit(…, PrefShiftsUnit)` okur (`internal/adminauth/preferences.go:58`; devir notu yukarıda).
  - `Selected = false` iken boş durum *"Select a unit"* çizilir ve seçici açık kalır (testli).
  - Seçicinin birimleri kapsamla **sorguda** süzülür. `ListPanelUnits` (`db/queries/adminpreferences.sql:38`) süzülmemiştir ve
    çizilmez.
  - **Kart seçimi.** Kaynağın *Branches* / *Departments* grupları (PAGES §A.3) Tappa'da lokasyon başına gruptur: grup başlığı
    lokasyonun adı, ilk seçenek lokasyonun kendi birimi, altında departmanları (`ListPanelUnits`'in sırası). Tappa'da departman hep
    bir lokasyonun altındadır.
- **Hafta gezintisi.** *Last / This / Next Week*, ‹ ›, aralık etiketi (*"15 Jun — 21 Jun"*, en-GB) ve Pazartesi'ye çeken tarih
  seçici. Hafta saklanmaz; URL'dedir.
- **Satır kümesi** sunucudadır (HR-REF §2.3).
  - Ev kadrosu: Pazartesi'deki tarihli atama (`Staff.WeekUnits`, `internal/domain/tenant/units.go:129`) ile o haftanın istihdam
    penceresinin kesişimi. Süzgeç aktiflik değil, istihdam tarihleridir (HR-REF §2.12/12).
  - Ziyaretçiler: bu birimde o hafta canlı satırı olan öteki kişiler.
  - Sıra `full_name`, eşitlikte id.
- **Kişi hücresi.**
  - Baş harfler, ad; altında pozisyon ya da kod.
  - Ziyaretçiye `· <ev birimi>` etiketi eklenir.
  - **Kart seçimi.** Kapsamlı yönetici, ev birimi kapsamı dışındaki bir ziyaretçiyi yalnız M17-03'ün sınırlı alanlarıyla görür: ad,
    kod, ev biriminin adı. Pozisyon gösterilmez (`LimitedFields` emsali, `internal/permission/permission.go:246`).
- **Hücre önceliği** (PAGES §A.4).
  - Etiket varsa → tek rozet.
  - Çalışılan satırlar varsa → başlangıca göre sıralı `HH:MM - HH:MM` çipleri ve günlük toplam.
  - Satır yoksa → *"Not planned"*. PAGES §A.14/6'nın önerisi uygulandı: plansız hücre *Day Off* etiketiyle karışmaz.
  - Gece dilimi başladığı günde, saklandığı gibi yazılır.
- **Sütunlar.**
  - Gün sütunları ve **Planned Hours** (gizlenemez).
  - Fixed Hours ve Overtime, sütun menüsüyle açılıp kapanır (`PrefShiftsColumns`). Sütun adları ızgaranın sözlüğüdür (`fixed_hours`,
    `overtime`) ve M17-10'un biçimine uyar.
  - Fixed ve Overtime sunucuda, M17-13'ün dağıtımından hesaplanır. Work Hours'la birleşmeleri M17-39'dadır.
  - **M17-13'ten devir (2026-12-20).** `shiftplan.Allocate` iki ayrı "Fixed" verir: `Allocation.Budget` kişinin haftalık
    yükümlülüğüdür (`max(0, contract − paidLeaveDays × leaveDay)`, HR-REF §2.7'nin *Fixed Hours* formülü, birimden bağımsız);
    `UnitShare.Fixed` bütçenin **bu birime** düşen payıdır (önce ev birimi). Birim grid'inin Fixed sütunu hangisini gösterdiğini
    **açıkça** seçer ve kartta yazar; footer'ın Fixed toplamı da aynı seçimi kullanır. Overtime yalnız `UnitShare.Overtime`'dır.
  - Kontratsız kişide Fixed ve Overtime *"—"* gösterir. PAGES §A.14/9'un önerisi uygulandı.
  - Ücret sütunu yoktur (Ç6).
- **Kart seçimi — iki görünüm, tek panel.**
  - Kaynağın *back-office* / *branch app* ayrımı Tappa'da kipten okunur.
  - Kipi `locations` olan yönetici haftalık sütunu *"Sum"* olarak görür; Fixed, Overtime ve sütun menüsü yoktur (PAGES §A.10,
    §A.11).
  - Sahip ve merkez *Planned Hours* ile Fixed ve Overtime'ı görür.
  - Yerleşim (44 px hedefler, kaydırma ipucu, sabit ad sütunu) kipten değil ekran genişliğinden okunur (M17-17).
- **Footer.** *"N employees · M shifts"*, *"Avg per employee"*, Planned toplamı, açık sütunların toplamı. Zebra ve gün başına toplam
  satırı eklenir; PAGES §A.14/7'nin önerisi uygulandı.
- **Kilit görünümü** (PAGES §A.5, §A.14/2). Kilit sunucuda ve işletme diliminde değerlendirilir.
  - Kilitli haftada bant *"This week's plan is locked"* ve aralık etiketinin yanında kilit işareti çizilir.
  - Hücre tıklanmaz: düğme değildir, imleç etkileşimsizdir.
  - *Apply template* ve *Add Employee* kapalıdır; nedeni ipucundadır.
  - *Copy to next* bir sonraki haftanın kilidini ölçer.
- **Erişilebilirlik** (PAGES §A.5, §A.14/3). Hücreler klavyeyle ulaşılan düğmelerdir; erişilebilir adları *"Edit <name>, Mon 15
  Jun"* biçimindedir. Sütun menüsü menü semantiği taşır.
- **Hücre düzenleyicisi yetkiye bağlıdır.** `ActShiftPlan` yoksa hücre düğme değildir (PAGES §A.1, §A.14/5). Bugünkü matriste okuyan
  her rol planlayabilir; kural yine de yazılır.
- **Durumlar** (PAGES §A.6): birim yok, çalışan yok (*"No employees in this unit"*), hata (*"Failed to load shift schedule"* ve
  *Retry*). Sayfa sunucuda çizildiği için iskelet gerekmez.
- **Vardiya günlüğü görünümü** (HR-REF §2.2, §2.11).
  - Süzgeçler: tarih aralığı, kullanıcı, tür. Varsayılan son 100 girdidir; ebeveyn satırı çocuklarını açar.
  - **Kart seçimi.** Matriste yeni bir *"audit oku"* eylemi açılmaz. Her girdi tek bir birime aittir (M17-12), bu yüzden görünüm
    `ActShiftRead`'in birim kapsamıyla, sorguda süzülür.
  - Kullanıcı sütunu yöneticinin adını taşır; e-posta yoktur (CLAUDE.md §7).
- **§9 palet istisnası** (K4).
  - CLAUDE.md §9'a sayılı bir istisna cümlesi yazılır. Metin **kullanıcının onayladığı metindir** (ADR 0052 §5.2).
  - Renkler *Açık sorular* #27'nin (Q86) cevabıyla gelir.
  - Her renk ADR 0023'ün WCAG kapısından geçer: metin ile zemin AA'dır (4,5:1). Kapının oranı `internal/brand/accent.go:170`'teki
    `contrastRatio`'dur; ya dışa açılır ya da test aynı paketten koşar.
  - Kapıdan geçmeyen bir belge rengi **sessizce değiştirilmez**; kullanıcıya sorulur.
  - `TestBrand_NoOffPaletteColourInAnySource` (`internal/handler/dashboard_test.go:1129`) ve
    `TestPalette_TheGoCopyEqualsTailwindConfig` (`internal/brand/accent_test.go:198`) bilinçli güncellenir. İstisna renkleri ayrı ve
    adlı bir token kümesinde durur; dokuz tokenlık palet değişmez. Tarama o kümeye yalnız İK yüzeylerinin dosyalarında izin verir.
  - Renk tek başına anlam taşımaz: rozet her zaman etiket metnini yazar (K4).
- **Etiket hücresi.** Rozet bileşeni ve renkleri bu karttadır. Veri M17-23'ün okuyucusundan gelir; bu kartta okuyucu tüketici tarafı
  bir arayüzdür. M17-23 gelene dek etiket verisi yoktur; şablon testi sahte bir okuyucuyla çizer.
- **Demo.** Seed bir birim için bu haftanın ve gelecek haftanın planını sahip olarak yazar (M17-12'nin seçimi 6; skill `tappa-seed`).

**Kabul kriterleri.**
- **Satır kümesi.**
  - Taşınan kişi taşıma haftasından önce eski, o haftadan itibaren yeni birimde görünüyor (M17-08'in Pazartesi'si).
  - Ayrılmış kişi geçmiş haftada görünüyor, ayrıldığı haftadan sonra görünmüyor.
  - Ziyaretçi etiketli.
- **Hücre önceliği:** üç durumun her biri şablon testinde; plansız hücre *"Not planned"* yazıyor.
- **PA görünümü:** PA-04 ve PA-05'in girdileriyle kurulan bir haftada iki birimin Fixed ve Overtime hücreleri beklenen değerleri
  gösteriyor (uçtan uca, DB'ye karşı).
- **Kip:** kipi `locations` olan yöneticide *"Sum"* var; Fixed, Overtime ve sütun menüsü yok. Merkezde var. Sütun tercihi saklanıyor;
  kapsamlı görünümde okunmuyor.
- **Seçici ve kapsam.** `Selected = false` iken boş durum ve açık seçici. Seçici kapsam dışı birimi listelemiyor. Kapsam dışı bir
  `?unit=` var olmayan birimle aynı cevabı alıyor.
- **Kilit.** Kilitli haftada hücreler düğme değil ve bant var. Açık haftada hücre düğmesi klavyeyle odaklanıyor.
- **Günlük.** Süzgeçler çalışıyor; şube yöneticisi kapsam dışı birimin girdisini görmüyor.
- **WCAG ve palet.** İstisna renklerinin her çifti ≥ 4,5:1 (test). İki palet testi bilinçli güncellendi; istisna kümesinin dışındaki
  yeni bir renk yine kırmızı.
- **Golden'lar (adlandırılmış istisna).** Yeni sekme panelin gezinme listesine girer. Bu yüzden panel kabuğu golden'ı
  (`internal/handler/panelbrand_golden_test.go`, sekme başına kabuk) **yalnız bu sekme kadar** değişir; fark kartın altına yazılır.
  Reports ve Anomalies'in holdingless golden'ları bayt bayt aynı kalıyor. Sevk notundaki *"golden'ı olan yüzeyler aynı kalır"*
  sözünün tek istisnası budur.

**D testleri.** — PA'nın görünümü M17-13'ün değerlerini taşır.

**Tuzaklar.**
- **Tercih yetki değildir.** Saklı birim hiçbir okumayı açmaz (M17-10).
- **Ham sayım yanlıştır.** Footer'ın dilim sayısı yalnız canlı satırları sayar (M17-12).
- **Sınırlı alanlar.** Ziyaretçinin ev birimi kapsam dışındaysa onun kişi kartına bağlantı çizilmez; kartı M17-04'ün kapsamı korur.


> **Kart düzeltmesi (2026-12-21, yapıcı)**
> - **Sekmenin kapısı.** Sekme `PanelSection.ShiftsOnly` + `PanelChrome.Shifts` ile (Group'un `GroupOnly` emsali) yalnız grid okuyucusu
>   bağlıyken çizilir. Bu yüzden okuyucusuz kurulan her test kabuğu ve panel kabuğu golden'ı bayt bayt aynı kalır. Kabul kriterindeki
>   *"golden yalnız bu sekme kadar değişir"* istisnasına gerek kalmadı. Fark `TestPanelChrome_TheShiftsTabIsTheOnlyDifference`'ta
>   ölçülür: okuyucu bağlıyken kabuk yalnız bu sekmenin yan ve sayfa bağlantısı kadar değişir.
> - **Sütun menüsü** `<details>` + onay kutularından oluşan bir formdur (POST `/admin/shifts/columns`). Betik yasağı yüzünden ARIA menü
>   rolleri (ok tuşu gezintisi ister) taşımaz. Klavye: Tab, Space, Enter.
> - **Çizilmeyen düğmeler.** *Apply template*, *Add Employee* ve *Copy to next* bu kartta çizilmedi: uçları M17-15 (kopyala, şablon)
>   ve M17-17'nin (modal) işidir. Kilidin ipucu ve *Copy to next*'in sonraki hafta ölçümü o düğmelerle gelir; `Grid.NextLocked` hazırdır.
>   Hücre düğmesi (`data-employee`, `data-day`) düzenleyiciyi M17-17'de açar.
> - **Fixed = `UnitShare.Fixed`**, `Allocation.Budget` değil. Gerekçe: birimin satırı her zaman Planned = Fixed + Overtime okunur, ve
>   PA-04 iki birimde 1080/0 ile 1800/180 verir. Footer'ın Fixed ve Overtime toplamları yalnız kontratlı kişileri toplar.
> - **Seçici** üyeliğin kapsamıyla (`ViewAll` ya da `ViewOf(kapsam)`) süzülür, başlıktaki şube seçimiyle değil; günlük de. Saklı birim
>   yalnız matris bugün izin verirse sunulur (M17-10). Gerekçe ve başlık şubesi seçilmemiş yöneticinin gördüğü: ADR 0052 *"M17-16
>   uygulama notu"* madde 1. Seçicinin grupları lokasyon id'sine göredir (iki lokasyon aynı adı taşıyabilir).
> - **Sınırlı ziyaretçi** (2. tur, güvenlik denetimi): gün etiketi ve kontrat hesabı yoktur; id'si etiket okuyucusuna gitmez
>   (`TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract`). `Grid` görünümünün göstermediği birimi `ErrInvalid` ile reddeder.
> - **Footer:** her satırı *"—"* olan (kontrat çizilmeyen) Fixed ve Overtime sütununun toplamı *"—"*'dir, *"0h 0m"* değil (kaynak §A.4).
> - **Kişi kartı bağlantısı** yalnız kişinin profil lokasyonu isteğin görünümündeyse çizilir: kartın kendi kapsamı profil lokasyonunu
>   okur (M17-04). Ziyaretçinin ev birimi kapsam dışındaysa satır sınırlıdır: pozisyon ve bağlantı yoktur.
> - **İzin günü böleni** varsayılandır (`workweek.DefaultLeaveDivisor`): işletme ayarı henüz yok (Ç7).
> - **Günlük.** Varsayılan aralık 2000-01-01 → bugün (işletme diliminde) ve en yeni 100 girdidir. Görünüm üyeliğin kapsamıdır; bozuk
>   süzgeç değeri 400 değildir: bırakılır, sayfa yalnız bırakılan süzgeç(ler)i adlandırır, öteki süzgeçler uygulanır (adlandırılmış
>   sapma; ADR 0052 *"M17-16 uygulama notu"* madde 4). Kullanıcı süzgecinin seçenekleri yalnız görünümdeki girdilerin yazarlarıdır.
> - **Hata** *"Failed to load shift schedule"* + *Retry*, 503 ile döner.
> - **Etiket okuyucusu** `shifts.Labels` tüketici arayüzüdür (`shifts.WithLabels`). `cmd/tappa` henüz bir okuyucu bağlamaz; M17-23
>   bağlar. O güne dek hücreler etiket çizmez. Şablon testi ve DB testi (PA-05) sahte okuyucuyla çizer.
> - **Demo seed** bu kartta yazılmadı (adlandırılmış bedel): plan yazması `tappa_app` + aktör işareti ister (00142). Seed'in sahibe
>   yazdırması M17-15'in kopyalama ucuyla birlikte gelir (M17-15 kartındaki devir bloğu).
> - **İK etiket renkleri** `tailwind.config.js`'in `colors` dışındaki `hrLabel` bloğundadır ve hiçbir yardımcı sınıf üretmez. Yalnız
>   `input.css`'in `theme()` okumaları kullanır (`TestBrand_TheHRLabelExceptionStaysInItsSlots`). Dokuz tokenlık palet değişmedi
>   (`TestPalette_TheGoCopyEqualsTailwindConfig`, `TestHRLabels_TheGoCopyEqualsTailwindConfig`). Ölçülen oranlar:
>   - Weekly Off 13,35:1 · Annual 6,78:1 · Unpaid 6,68:1 · Day Off 6,59:1 · Sick 6,38:1 · Maternity 6,71:1.
>   - Ziyaretçi `#B45309`: paper'da 4,93:1, zebra'da (porcelain/50) 4,63:1. Porcelain'de 4,36:1 ile geçmez; bu yüzden porcelain zemin
>     olarak kullanılmaz, test bunu kontrol olarak tutar.

> **İleri not (2026-12-21, Faz C planı; üçüncü göz D7) — hücre önceliği.** Bu kartın şablonu hücreyi PAGES §A.4'ün sırasıyla çizer:
> etiket › dilimler › *"Not planned"* (`web/templates/pages/shifts.templ:218-241`). M17-23 sırayı **birimin kendi dilimleri › kişinin
> etiketi › "Not planned"** yapar. Gerekçe: etiket Tappa'da kişinin izin kaydıdır, birimin satırı değil. Eski sıra SH-16'nın *Weekly
> Off* biçiminde B biriminin hücresini A'nın etiketiyle örterdi. Sapma ADR 0052'ye *"M17-23 uygulama notu"* olarak yazılır; şablonun
> yorumu aynı commit'te güncellenir ve bu kartın şablon testleri bilerek değişir.
>
> **Uygulandı (2026-12-21, M17-23).** Şablon yeni sırayı çiziyor ve yorumu ADR 0052'nin *"M17-23 uygulama notu"*nu anıyor.
> `TestShifts_TheCellsFollowThePriority` bilerek değişti: aynı günde birimin dilimi ve kişinin etiketi olan hücre artık dilimi çiziyor
> (eskiden yalnız rozeti). `cmd/tappa` okuyucuyu bağlıyor (`shifts.WithLabels`); hücreler gerçek etiketleri çiziyor.

## M17-17 — Shift Edit ve Add Employee modalları; dar ekran görünümü

- **Bağımlılık:** M17-16, M17-14, **M17-21** (kapı fonksiyonu), **M17-23** (etiket kolu). *"Başka şubeler"* bloğu Q85'i bekler.
- **Kırmızı çizgi:** §4.5 (kapak araması — Ç1'in sınırlı alanları), §9 (palet istisnası M17-16'dan)
- **Araç:** yapıcı + skill `tappa-brand` · **Mercek: iki**
- **Commit:** `feat(panel): edit a day and add a cover shift`

**Amaç.** Hücre düzenleyicisini ve kapak vardiyası modalını kurmak, ikisini dar ekrana uyarlamak (PAGES §A.7.1, §A.7.2, §A.10).

**Kapsam.**
- **Shift Edit modalı** (PAGES §A.7.1).
  - Başlık *"Edit Shift — <name>"*. Bölüm etiketi seçim yokken *"Shift rows"*, etiket seçiliyken *"Day type"*.
  - **Altı gün tipi düğmesi.**
    - Sıra: Weekly Off, Annual, Unpaid, Day Off, Sick, Maternity.
    - Her biri ≥ 44 px; dar ekranda 2, tabletten itibaren 3 sütun.
    - Seçili düğmeye yeniden basmak seçimi kaldırır.
    - Kapalı düğme nedenini hem ipucunda hem ekran okuyucu açıklamasında taşır. Neden cümleleri kaynağın yedi cümlesidir.
    - **Etkin düğme hiç kapanmaz**, böylece etiket her zaman kaldırılabilir.
    - Kapılar `internal/domain/leave`'in tek orkestrasyonu (`readFacts` + `gate` + `needOf`, `Planning` bağlamı; ret `RefusalFor`'dan)dan gelir; ikinci bir kural kopyası yazılmaz. Doğrudan bir `leaverules.Gate` çağrısı
      `annualYears`'ın yıl bölmesini atlar. Sunucu aynı kuralı M17-23'te zorlar (HR-REF §0.3/3; M17-23 kart düzeltmesi madde 10).
  - **Sayaç rozetleri** yalnız tam zamanlı kişide.
    - **Hastalık ve doğum izni rozetleri yalnız merkez görünümünde çizilir** (M17-22 devri; `permission.HeadOffice`). Yıllık rozet
      iki görünümde de çizilir (M17-22'nin adlandırılmış bedeli).
    - Yıllık: `used/allowance`. Tek sayaçtır (M17-23'ün uyarlaması); ipucu *"planned or used"* der.
    - Hastalık: `used/(full+half)`. Doğum: `→ DD/MM` ya da `Used`.
    - Tonlar: kalan ≤ 0 kırmızı, ≤ 3 amber; renkler M17-16'nın kümesinden.
  - **Etiket seçiliyken.** Bilgi kutusu görünür; saat satırları ve *Add Shift Row* gizlenir. Etiketli günden saate dönüşte satır
    08:00 → 16:00 önerilir, asla 00:00 (PAGES §A.7.1'in gereksinimi).
  - **Saat satırları.** 15 dakikalık adım, gece serbest, satır silme, *Add Shift Row*. Satır kalmayınca ipucu görünür ve kayıt günü
    boşaltır.
  - **Apply to these days.** Haftanın yedi günü; tıklanan gün seçili gelir. Kayıt tek bir replace-day çağrısıdır.
  - **İstemci doğrulaması** (betik varsa; yoksa sunucu yakalar): *"Select at least one day"*, haftalık izin ≤ 2, `start ≠ end`.
  - **Sunucu hataları** aynı kırmızı yuvada görünür; yedek cümle *"Failed to save shift"*. Modal açık kalır.
  - **"Also scheduled at other branches this week"** iki görünümde de çizilir (PAGES §A.14/4), Q85'in cevabına göre. Öneri (a)
    cevaplanırsa: tarih, öteki birimin adı, saat ya da etiket; yalnız düzenlenen kişi ve yalnız görüntülenen hafta.
- **Add Employee (kapak) modalı** (PAGES §A.7.2).
  - **Arama.**
    - Ad, kod ve departman adında büyük/küçük harf duyarsız *contains*.
    - Yazmadan liste gelmez; en çok 20 sonuç; ızgaradaki kişiler hariç.
    - Sonuç **yalnız ad, kod ve departman adı** taşır (`ActCoverSearch` → `LimitedFields`,
      `internal/permission/permission.go:246-255`).
    - Arama kişisel veri tablosunu (`employee_personal_details`) ve kişi kartını okumaz. Kart M17-04'ün kapsamıyla korunur.
    - Girdi 1–64 karakterdir; LIKE'ın `%` ve `_` kaçışı **doğrula**.
  - Günler önceden seçili gelmez.
  - **Etiket yoktur:** kapak yalnız çalışılan dilimdir. Boş satır listesi kaydedilemez.
  - Doğrulama sırası kaynaktaki gibidir.
- **Dar ekran** (PAGES §A.10).
  - Modal alt sayfa olur; boyu dinamik görünüm yüksekliğidir.
  - Saat girdisi 16 px'tir (iOS'un yakınlaştırmasını önler). Düğmeler tam genişliktir.
  - Kaydırma ipucu ve sabit, kompakt bir ad sütunu vardır (§A.10'un önerisi).
  - Dar ekranda araç çubuğunda yalnız *Export PDF* ve *Add Employee* durur.
- **Modal kabuğu** (PAGES §A.7). Esc, arka plan ve × kapatır; odak tuzağı vardır; sayfa kaydırması kilitlenir. Betik panelin mevcut
  HTMX ve betik kurallarıyla yazılır: yeni bağımlılık yok, Node yok (CLAUDE.md §1).
- **Bildirim.** Tarayıcı `alert`'i kullanılmaz; sonuçlar ve hatalar sayfa içi bildirimdir (PAGES §A.14/1).
- **Uçlar.** Arama ve kayıt rota envanterinde; kayıt `mountWriting`'in ana grubunda.

> **Devir (M17-16 → M17-17)** (2026-12-21). Shifts sayfasının bu karta bıraktıkları:
> - **Hücre düzenleyicisi.** Açık haftada ve `CanPlan` iken her hücre `<button type="button" class="shift-press">`'tir: erişilebilir adı
>   *"Edit <ad>, Mon 15 Jun"*, `data-employee` ve `data-day` (ISO) taşır. Bugün bir şey açmaz. Düzenleyici bu düğmeden açılır ve
>   M17-14'ün replace-day ucuna (`internal/handler/shiftwrite.go`) yazar.
> - **Add Employee** düğmesi araç çubuğunda bu kartın modalıyla gelir (yalnız `CanPlan`).
> - **Kilitli haftanın ipucu.** Kilitli haftada hücre düğme değildir (`shift-still`) ve bant çizilir; Add Employee kapalıdır ve nedenini
>   ipucunda söyler (PAGES §A.5).
> - **İsteğe bağlı (güvenlik denetiminin notu):** hücre içeriğini düğmenin adına `aria-describedby` ile bağlamak (çipler ve etiket
>   ekran okuyucuda düğmeden ayrı okunuyor). M17-16'da yapılmadı.

**Kabul kriterleri.**
- **Kapı tablosu.** HR-REF §3.3.2'nin her hücresi bir test satırıdır: tam zamanlı ve tam zamanlı olmayan × altı düğme. Etkin düğme
  her durumda açık.
- **Sunucu da reddeder.** İstemcinin kapattığı bir etiket, form elle gönderilince sunucuda ayrıca reddediliyor.
- **Kapak araması.**
  - Kapsamlı yöneticide sonuç yalnız üç alanı taşıyor. HTML ve cevap gövdesi taranır: pozisyon, e-posta ve kişisel alan yok.
  - 21. sonuç dönmüyor; ızgaradaki kişi dönmüyor.
  - Kapak kaydı kişiyi ızgarada ziyaretçi olarak çiziyor.
- **Dönüş.** Etiketten saate dönüş 08:00–16:00 öneriyor.
- **Klavye.** Modal klavyeyle kullanılabiliyor: açılışta odak ilk kontrolde, Esc kapatıyor.
- **Dar ekran.** Dokunma hedefleri ≥ 44 px; derlenmiş CSS'te ölçülür.

**D testleri.** — LG vakaları M17-21'dedir.

**Tuzaklar.**
- **Kapak araması işletmenin bütün kişilerini sayar.** Bu, HR-REF §1.2.11'in istisnasıdır ve M17-03'ün matrisinde sınırlı alanlarla
  kabul edildi. Arama sonucu kişinin kartına ya da kişisel verisine kapı açmaz.
- **Etiket seçiliyken saatler gönderilmez.** Gönderilirse sunucu onları yok sayar (HR-REF §2.4 *Replace day*).

> **M17-22'den devir notu (2026-12-21).** Modalın etiket rozetleri ve sayaçları M17-22'nin kapattığı biti yeniden açmaz: şube görünümlü okuyucu (görünümü `all` olmayan: `permission.HeadOffice` yanlış) hastalık limiti, doğum izni limiti ve ücretsiz izin kilidinin tipli cümlesini hiçbir zaman görmez; aynı bilgiyi taşıyan bir rozet, devre dışı seçenek ya da sayı da şubeye çizilmez. Şubeye gösterilen ya da döndürülen her kapı nedeni — düğme, rozet, modal, hızlı izin bileşeni — tek fonksiyondan geçer: `leave.RefusalFor(who, reason)` (M17-22 kart düzeltmesi madde 13). Hastalık ve doğum izni rozetleri yalnız merkez görünümünde çizilir; bu kartın gövdesi de bunu söylemelidir (kart yazılırken gövdeye taşınır).

> **Kart düzeltmesi (2026-12-21, yapıcı)**
> 1. **Tek kapı ve sayaç okuyucusu.** Düğmeler ve rozetler `leave.(*Service).EditorLeave` / `DayTypes`'tan gelir
>    (`internal/domain/leave/editor.go`): read.go'nun `readFacts` + `gate` + altı kodun `needOf` birleşimi; kapalı her neden
>    `RefusalFor`'dan geçer; rozetler `leaverules`'un `AnnualBadge` / `SickBadge` / `MaternityBadge`'i, aynı `FactsFor` üstünde (Q92 (a)'nın
>    Punched kümesi dahil). İkinci bir kural kopyası yoktur. **M17-25 bu okuyucuyu olduğu gibi kullanmaz** (ikinci tur): `DayTypes`
>    sayaçları yalnız günün Pazartesi ev birimi okuyucunun `ActLeaveMark` görünümündeyse okur; kart ise profil şubesiyle ve
>    `ActLeaveRead` ile açılır. M17-25 aynı `readFacts` ve `AnnualFor` üstünde, kapıyı kartın kendi görünümüyle kuran kardeş bir dışa
>    açık sayaç yazar (M17-25'in devir notu).
> 2. **Şubeye saklanan neden açık çizilir.** `RefusalFor`'un şubeden sakladığı neden (hastalık limiti, doğum limiti, ücretsiz izin
>    kilidi) için düğme açık çizilir; kapalı bir düğme limiti ele verirdi. Sunucu kayıtta nötr cümleyle reddeder (M17-23'ün
>    adlandırılmış bedeli (d)).
> 3. **Görünüm dışındaki kayıt** (koordinatörün 2026-12-21 notu; M17-23'ün `DayLabels` düzeltmesiyle aynı kural, kaydın bütün
>    günlerinde `inView`). Günün etkin kaydı görünüm dışındaysa: `Active`/`Current` boş, o kodun düğmesi "etkin kod hep açık" kuralıyla
>    değil, öteki kodlar gibi **rozetlerin saydığı aynı olgularla** taze işaret olarak sorulur (açık düğme tipi ele verirdi). İkinci tur
>    (güvenlik MEDIUM): ilk sürüm kodu o kayıt **çıkarılmış** olgularla soruyordu; tam yıllık hakta rozet 14/14 derken *Annual* açık
>    çiziliyor ve gizli çok haftalık yıllık izni ele veriyordu. Şimdi düğme ve rozet aynı kümeyi okur
>    (`TestDayTypes_AHiddenRecordIsAskedOverTheBadgesFacts`). Haftalık izin sayısının istemci kontrolü yalnız görünümdeki kayıtları okur. *"Also scheduled at other branches"* bloğunda öteki birimin etiketi yalnız kayıt görünümdeyse tipli, değilse
>    *"Day marked"* (Q85 (a)).
> 4. **Kapak kişisi** (Pazartesi'deki ev birimi okuyucunun `ActLeaveMark` görünümü dışında): altı düğme kapalı, nedensiz; tek cümle
>    (*"You can't mark this day for a person from another branch."* — etiket kolunun 403 cümlesi); hiçbir sayaç okunmaz, rozet yok.
> 5. **`GetLeavePerson`**: kilitsiz kişi okuması (`db/queries/leave.sql`). Düzenleyici bir okumadır, yazmanın kişi kilidinin arkasında
>    beklemez; cevabı tavsiyedir — etiket kolu kilidi alır ve kapıyı yeniden sorar.
> 6. **Kapak araması ızgaradaki herkesi dışlar**: Pazartesi ev birimi bu birim olan herkes (istihdam penceresinden bağımsız) ve
>    birimde haftada canlı satırı olan herkes. Arşivli (`deactivated`) kişi sunulmaz (yazma reddederdi). *Departman* kişinin profil
>    departmanının adıdır (`employees.department_id`). Desen `\`, `%`, `_` kaçışlıdır ve sorgu `ESCAPE '\'` taşır.
> 7. **İkinci betikli panel sayfası.** Shifts sayfası `PanelShellWithScript` + `renderScripted` ile **yalnız** açık haftada, birim
>    seçili, üye planlayabiliyor ve düzenleyici bağlıyken htmx'i ve `web/static/js/shifts.js`'i yükler; kilitli hafta, birimsiz sayfa ve
>    düzenleyicisiz kurulum betiksiz ve genişletilmemiş politikada kalır. `TestPanelScreens_ScriptsAndPolicyAgreeAndReachNoThirdParty`'nin
>    sayısı 1 kalır (korpusu okuyucu bağlamaz); Shifts'in kendi karşılığı `TestShiftsPage_ScriptsAndPolicyAgree`'dedir.
> 8. **Yeni şablon** `pages/shiftedit.templ` `hrLabelTemplates`'e (gün tipi düğmeleri aynı altı rozeti çizer) ve `panelTemplates`'e
>    bilinçli eklendi. CLAUDE.md §9'un *"bugün `pages/shifts.templ`"* cümlesi bunu henüz anmıyor (CLAUDE.md'ye yapıcı dokunmadı).
> 9. **Adlandırılmış bedel: betiksiz yedek yoktur.** Düzenleyici ve *Add Employee* bir `<dialog>`'dur ve betik onları açar; betik
>    yüklenmezse (engellenmiş, eski tarayıcı) hücre düğmesi ve *Add Employee* hiçbir şey açmaz ve sayfa planı yalnız okunur gösterir.
>    Sunucu her kaydı yine kendisi doğrular; kayıt kaybolmaz.
> 10. **Dar ekran araç çubuğu.** *Export PDF* henüz yok (M17-18). Telefonda birim seçici, hafta çipleri ve *Add Employee* kalır;
>     *"Week of"* formu ve sütun menüsü gizlenir. Ad sütunu yatay kaydırmada sabittir (zebra satırında aynı ton).
> 11. **Hücre içeriğinin `aria-describedby` bağı** (M17-16'nın isteğe bağlı notu) yapılmadı; hücre düğmesi `aria-haspopup="dialog"`
>     taşır.
> 12. **Boş gün** düzenleyicide tek 08:00–16:00 satırıyla açılır; kaydedilirse o dilim planlanır. Satır silinip boş kaydedilirse gün
>     boşalır.
> 13. **Adlandırılmış bedel: betiğin iki yarısı testsizdir.** Klavye yarısı (ilk denetime odak, Escape ile kapanış, açanın odağına dönüş) ve
>     *etiketten dönüş* (aynı tipe ikinci basış saat satırlarına döner, boşsa bir 08:00–16:00 satırı ekler) yalnız `shifts.js`'te
>     yaşar. JS test koşucusu Node ister (CLAUDE.md §1, yasak). Sunucu tarafı aynı kuralları yine denetler: yazma kolu etiket ile dilimi
>     birlikte reddeder, aynı uçlar ve haftalık izin tavanı kayıtta yeniden sorulur.
> 14. **Adlandırılmış bedel: haftalık izin tavanı görünüm dışını sayar** (ikinci tur, güvenlik LOW; ADR 0052 M17-17 notu 3). Kapı
>     kişinin bütün haftalık izinlerini sayar; istemcinin listesi (`WeeklyOffs`) yalnız görünümdekileri. Kısa bir listenin yanında kapalı
>     *Weekly Off*, başka bir birimde haftalık izin olduğunu söyler. Haftalık izin sağlık verisi değildir; kod değişmedi.
> 15. **Yıllık rozetin ipucu** *"Planned or used this year"*tır (M17-21 seçimi 5; tek sayaç planlı etiketleri de sayar).
> 16. **`EditorLeave` birimi denetlemez.** `Unit` dolu çağrıldığında birimin okuyucunun olduğunu sormaz; çağıran sorar (Shifts handler'ı
>     birimde `ActShiftPlan`'ı önce karar verir). `DayTypes` var olmayan ya da arşivli kişiye `ErrUnknownPerson`, görünüm dışındakine
>     kapalı + nil der: kişiyi önce kapılamayan bir çağıranda bu fark bir varlık kâhinidir (grid'in `ErrUnknownPerson`'ı önce gelir).
> 17. **Testler (ikinci tur).** Kapının koşullu hücreleri `dayTypesOf` üstünden (tavan dolu, yıllık bitti → Unpaid açık, hastalık ve
>     doğum limiti dolu; her durumda günün kendi etiketi açık; şubede saklı limit açık): `TestDayTypes_TheConditionalCells`. Q92 (a)'nın
>     okuma yarısı Postgres'te: `TestEditorDB_APunchedDayIsNotCounted` (rozet = `AnnualFor`; punch okuması düşerse kırmızı). Q85 (a)'nın
>     sınırı iki yarıda da: önceki haftanın Pazarı ve sonraki haftanın Pazartesi'si çizilmez (`TestEditorDB_TheOtherUnitsAreTheWeeksOwn`,
>     `TestEditorDB_TheCellAndTheOtherUnits`). Kapak aramasının alanları yansımayla sabit (`TestCoverSearch_ThreeFieldsOnly`) ve cevap
>     gövdesi taranır. Görünüm dışı kaydın tipini boş bırakan totolojik birim testi silindi; o dal Postgres'te sınanır
>     (`TestEditorDB_ACoverFromAnotherBranch`).
> 18. **CI düzeltmesi (birinci turun koşusu).** `GetLeavePerson` profil lokasyonunu okumaz (editör onu hiç kullanmıyordu; görünüm tarihli
>     birimindir, kişinin kapsamı gridin sorusudur) — K-14 ağına düşmez. Sorgu envanteri 423 → 425. Gün seçicinin gizli onay kutusu
>     `accent-tappa-green` taşır; kapalı gün tipi `opacity-50` yerine kendi tonuyla (`text-ink/70`, kesikli kenar) çizilir.

> **Devir notu (2026-12-21, M17-17'den) — M17-18.** *Export PDF* düğmesi telefonda da görünür kalır: `.shift-wide` sınıfını
> **taşımamalıdır** (o sınıf dar ekranda gizlenir — M17-17'nin *"Week of"* formu ve sütun menüsü). Araç çubuğunda *Add Employee*'nin
> yanına konur.

> **M17-23'ten devir notu (2026-12-21; M17-23 kart düzeltmesi madde 10).** Planlama kapısı ve sayaç okuyucusu bu kartın işidir:
> `readFacts` + `gate` + `needOf`'un tek orkestrasyonunu dışa açar, ret `RefusalFor`'dan geçer; M17-25 aynı okuyucuyu kullanır
> (rozet = kart sayacı). İkinci bir kural kopyası yazılmaz: `leaverules.Gate`'i doğrudan çağırmak planlama tarafının yıl bölmesini
> (`annualYears`; 29 Aralık – 2 Ocak haftası) atlar.

## M17-18 — Haftalık plan PDF'i (sunucu)

- **Bağımlılık:** M17-16, M17-23 (etiketler), **Q63 — blok** (ADR 0052 açık konu 2)
- **Kırmızı çizgi:** §1 (bağımlılık; Q63'ün cevabına göre), §9 (rapor başlığı; skill `tappa-brand`)
- **Araç:** yapıcı + skill `tappa-brand` · **Mercek: tek**
- **Commit:** `feat(shifts): export the weekly schedule as PDF`

**Amaç.** Birim × hafta planını sunucuda iki varyantlı bir PDF olarak üretmek (PAGES §A.9).

**Kapsam.**
- **Dosya.** Birim × hafta, sunucuda üretilir. Ad `schedule_<pazartesi>.pdf` (toplamlı) ya da `schedule_<pazartesi>_share.pdf`
  (toplamsız).
- **Sayfa.**
  - A4 yatay; ortalanmış tek tablo; 8 pt.
  - Başlık *"{Unit} Weekly Employee Schedule (2026/06/15 - 2026/06/21)"*.
  - Başlık satırı *"Employee"*, *"Monday (15/06)"* …
- **Satırlar.** Satır kümesi ve sırası grid'inkidir: M17-16'nın okuyucusu kullanılır, ikinci bir okuyucu yazılmaz.
- **Ad kısaltma.**
  - 19 karakteri aşan ad *"ilk ad + ilk soyad"* olur. İki kısaltma çakışırsa ikisi de tam ada döner.
  - **Kart seçimi.** Tappa'da tek bir `full_name` vardır (`db/migrations/00003_create_employees_sessions.sql:41`); adı soyadından
    ayıran alan yoktur. Kısaltma ilk ve son sözcüktür. Bedel: iki soyadlı adlarda ikinci soyad kalır.
- **Hücreler.**
  - Çalışılan dilimler satır satır yazılır.
  - Etiket italik ve tek nötr renktedir.
  - Plansız gün *"Not planned"* yazar (M17-16'nın sözcüğü; kaynağın *"Day Off"*'u değil), italik açık gri.
  - Renkler paletten gelir (`ink`, `line`); baskıda istisna gerekmez.
- **Varyantlar.**
  - Toplamlı: kalın *Total Hours* sütunu (*"40 h 0 m"*) ve *Daily Total* satırı (gün toplamları ve genel toplam).
  - Toplamsız: ikisi de yoktur; gün sütunları geniştir.
- **İçerik sınırı.** Ücret yok (Ç6); kişisel veri yok, yalnız ad.
- **Yetki.** Birimde `ActShiftRead`. Kaynakta okuma yetkisi olan herkes indirebilir (HR-REF §2.11). Rota envanterine girer.
- **Yazı tipi.**
  - Maltaca harfler (ċ, ġ, ħ, ż) WinAnsi kodlamasında yoktur; gömülü bir Unicode yazı tipi gerekir.
  - Depoda yalnız `woff2` dosyaları var (`web/static/fonts/`). Bunlar PDF'e gömülemez, çünkü Brotli ister ve Brotli stdlib'de yoktur.
  - Bu yüzden OFL lisanslı bir TTF dosyası depoya eklenir; hangisi olduğu Q87'dir (Q63 ile birlikte cevaplanır).
- **Q63'e göre.**
  - (b) seçilirse paket öneri adı `internal/pdf`'tir: yalnız stdlib, akış sıkıştırması `compress/zlib`. CLAUDE.md §3 satırı bu
    kartta.
  - (a) seçilirse CLAUDE.md §1 satırı bu kartta ve govulncheck temiz.
- M17-36'nın kişi PDF'i aynı yazıcıyı kullanır.

**Kabul kriterleri.**
- İki varyant üretiliyor.
- PDF yapısal olarak geçerli: test dosyayı ayrıştırıp çapraz başvuru tablosunun ofsetlerini ölçüyor.
- Ad kısaltma tablo testinde: 19 karakter olduğu gibi kalıyor, 20 karakter kısalıyor; çakışmada iki tam ad.
- Maltaca harfli bir ad metin çıkarımında aynen okunuyor (ToUnicode).
- Toplamlı varyantın sayıları grid'in Planned ve günlük toplamlarıyla aynı; ikisi de aynı M17-13 fonksiyonunu kullanıyor.
- Hiçbir varyantta ücret ya da kontrat alanı yok.
- Kapsam dışı birim, var olmayan birimle aynı cevabı alıyor.

**D testleri.** —

> **Kart düzeltmesi (2026-12-21, yapıcı)**
> 1. **Görünüm dışı etiket tipsiz değil, hiç basılmaz.** PDF ızgaranın okuyucusunu kullanır (`shifts.Grid`); M17-23'ün düzeltmesinden
>    (`713808da`) beri `leave.DayLabels` okuyanın görünümünü alır ve görünüm dışındaki kaydı hiç döndürmez. Hücre o gün birimin
>    dilimlerini ya da *"Not planned"*ı basar, ızgara sayfasının çizdiğinin aynısı. M17-20 tablosundaki *"görünüm dışı etiket PDF'te
>    tipsiz"* satırı bu daha dar sonuçla karşılanır: tip de varlık da basılmaz. İkinci okuyucu yazılmadı.
> 2. **İtalik eğik çizimdir.** Space Grotesk'in italiği yoktur; etiket ve *"Not planned"* düz yüzün eğik metin matrisiyle (0,2 eğim)
>    basılır. İtalik dosyası gömülmez.
> 3. **Renkler.** Metin `ink`; başlık satırı ve *Daily Total* satırı `porcelain` zemin; çizgiler `line`. Etiket `ink`'in %70'i
>    (`#5B645E`), *"Not planned"* %50'si (`#8A918C`), beyaz üstünde: skill'in kuralı, token'ın opaklığı, yeni renk yok.
> 4. **Yazı tipleri ve bedeli.** `internal/pdf/fonts/`: Space Grotesk 2.000 Regular/Bold ve IBM Plex Mono 2.005 Regular/Bold, OFL
>    metinleriyle, değiştirilmeden (kaynak, sürüm ve sha256 README'de). İkiliye **578 632 bayt** ekler. PDF'e yalnız çizilen glifler
>    gömülür (alt küme, glif kimlikleri aynı, bileşik glifin parçaları dahil), `compress/zlib` ile.
> 5. **Genel toplam footer'ın Planned'ıdır** (`shiftplan.FooterOf`), gün satırının toplamı değil: ızgaranın kendi sayısı.
> 6. **Denetim satırı yok, Sec-Fetch kapısı yok.** Saat CSV'sinin aksine dosya bordro değildir ve kart iz istemez; `audit_log`'a
>    yazmadığı için `fetchsite.go`'nun "mint eden GET" listesine girmez.
> 7. **Ad dışında kişi verisi yok.** Ziyaretçi de yalnız adıyla basılır: ızgaranın *"Visitor · {ev birimi}"* satırı, kod ve pozisyon
>    basılmaz.
> 8. **Sayfalama.** Satır sığmazsa yeni sayfa; başlık ve başlık satırı her sayfada, birden çok sayfada *"Page n of m"*. Ad sütunu en
>    geniş ada göre 90–170 pt; daha uzun ad sütunda satır kırar. Kerning yoktur.
>    **Adlandırılmış bedel — Latin dışı adlar:** iki aile Latin ve Latin Extended'i kapsar (Maltaca dahil); Arapça, Kiril, CJK gibi
>    yazılardaki bir ad `.notdef` kutularıyla basılır ve metin çıkarımında düşer. Ek bir yazı tipi ailesi bir kullanıcı kararıdır.
> 9. **Rota ve menü.** `GET /admin/shifts/pdf?unit=&week=&variant=totals|share`; hafta yoksa bu hafta, bilinmeyen varyant 400.
>    Araç çubuğunda *Export PDF* menüsü (iki bağlantı, kaynağın alt satırlarıyla) **telefonda da görünür** (PAGES §A.10, M17-17'nin
>    devri): `shift-wide` taşımaz; `TestShiftsPDF_ThePhoneKeepsTheExportMenu` menünün sınıflarını `input.css`'in telefon bloğunun
>    gizlediği seçicilerle karşılaştırır. Okuma yetkisi olan herkes iki varyantı da indirir (HR-REF §2.11). Izgara sayfanın
>    görünümüyle (`shiftsScope`) okunur; `CardView` boş bırakılır, çünkü yalnız kart bağlantısına karar verir ve dosyada bağlantı yoktur.
> 10. **Commit'ler.** Yazıcı ayrı (`feat(pdf): add a stdlib PDF writer with embedded font subsets`), bağlama kartın commit'i, sonra
>     denetim düzeltmeleri.
> 11. **Testler.** `internal/pdf`: `TestPDF_TheCrossReferenceOffsetsAreMeasured`, `TestPDF_AMalteseNameExtractsAsItself`,
>     `TestPDF_TheSubsetKeepsOnlyTheDrawnGlyphs`; panel: `TestShortNames`, `TestShiftsPDF_TheTwoVariants`,
>     `TestShiftsPDF_TheTotalsAreTheGrids`, `TestShiftsPDF_NoPayNoContractNoPersonalData`, `TestShiftsPDF_AMalteseNameExtractsAsItself`,
>     `TestShiftsPDF_AUnitOutsideTheScopeIsAMissingUnit`. Okuyucu `internal/pdf/pdftest` yazıcıdan bağımsız ayrıştırır.
> 12. **CLAUDE.md §3 satırı** (Q88 usulü: ayrı `docs(claude)` commit'iyle, onaydan sonra): *"`internal/pdf/` — stdlib PDF yazıcısı
>     (M17-18, Q63 (b)): sayfa, metin, dikdörtgen, çizgi; TrueType yazı tipi Type0/Identity-H alt kümesi + ToUnicode (Maltaca metin
>     çıkarımı), akışlar `compress/zlib`; tamsayı uzunluk (pt/1000), saat yok, bayt-kararlı çıktı. Vardiyayı ve kişiyi bilmez — M17-18'in
>     haftalık planı ve M17-36'nın kişi PDF'i üstüne kurar. `fonts/`: Space Grotesk + IBM Plex Mono OFL TTF, lisans metinleriyle;
>     `pdftest/`: yalnız testlerin okuyucusu (xref ofsetleri, ToUnicode)."*
> 13. **Alt küme bütün bir yazı tipidir.** `glyf`/`loca` yeniden yazılır; `head`, `hhea`, `maxp`, `hmtx`, ipucu programları ve `cmap`,
>     `OS/2`, `post`, `name` değişmeden taşınır: kendi okuyucumuz ve görüntüleyicinin motoru kabul eder, PostScript adı dosyadadır
>     (`TestPDF_TheSubsetKeepsOnlyTheDrawnGlyphs` alt kümeyi ayrıştırır, eşlemeyi ve adı sınar).
> 14. **Yazı tipi girdi sınırları.** Her ofset sınır denetimlidir; bir cmap'in eşlediği karakter sayısı (grup ya da segment toplamı)
>     okunmadan önce 2^18 ile sınırlıdır (`TestParseFace_BoundsTheCharactersACmapMaps`). Yazı tipleri bugün yalnız gömülü dosyalardır.
> 15. **Yazı tipleri bir kez ayrıştırılır.** `NewAdminAuth` dört yüzü bir kez ayrıştırır ve dışa aktarıma enjekte eder; `pdf.Face`
>     salt okunurdur, her dosya kendi `Document`'ına kaydeder.
> 16. **Paylaşım varyantının etiket adları (Q94 → (b), kullanıcı kararı 2026-12-21).** *"Share with team"* dosyası ekiple dağıtılır;
>     izin tipi sağlık verisine yakındır (GDPR md. 9). Dört izin etiketi — ücretli ve ücretsiz sınıf: Annual, Unpaid, Sick, Maternity —
>     tek sözcük *"Leave"* basar (`shareLabelWords`). **Weekly Off ve Day Off adıyla kalır:** ikisi planın dinlenme günüdür, kişinin
>     izni değil (M17-20'nin dinlenme sınıfı; şablonun sakladığı yalnız bu ikisidir, 00144; ADR 0052 M17-17 notu: *"haftalık izin
>     sağlık verisi değildir"*), ve ekibin plan kopyası kimin hangi gün dinlendiğini söylemelidir. Toplamlı varyant ve ekran her adı
>     basar. Testler `TestShiftsPDF_TheShareCopyNamesNoLeave` (ToUnicode ile geri okuma: dört ad yok, hücrelerinde *"Leave"*, iki
>     dinlenme adı ve yöneticinin dosyasında altı ad), `TestShiftsPDF_TheShareCopyIsTheSameBytesWhateverTheLeave` (dört izin
>     etiketinden hangisi olursa olsun paylaşım dosyası bayt bayt aynı: başlık, alt küme etiketi, `/W` ve ToUnicode yan kanalı
>     kalmaz; kontrol: yöneticinin dosyası Sick ile Annual arasında farklı) ve `TestShiftsPDF_TheShareTableCoversTheClosedSet`
>     (kapalı kümenin her etiketinin paylaşım sözcüğü var; dinlenme kümesi `leaverules.ClassOf`'tan türer).
>     **Öteki ekip yüzeyleri (tarama 2026-12-21): sızıntı yok.** Paylaşım linki, ICS ya da ekip takvimi yoktur; e-postalar (davet,
>     parola, adres) izin taşımaz; tap/sonuç/aktivasyon/canlı QR ekranları, `/app/v1` ve iki mobil uygulama, `/v1` + OAuth + sandbox,
>     webhook ve akış tetikleyicileri (00067, 00112; izinden önce), holding ve operatör yüzeyleri izin okumaz — ADR 0052'nin pozitif
>     listesi (`TestLeave00144_EveryLeaveNamingIsOnTheClosedList`, `internal/db/leave_test.go`) bunu tablo, paket ve tür adıyla
>     sınar. Log ve `audit_log` `detail`'i tip ve gerekçe taşımaz (M17-22). M17'de çalışanın izne dair yüzeyi yoktur (Q72).
>     **Taramanın bulduğu boşluk kapandı:** pozitif liste etiketi izin adını hiç anmadan — `shifts.LabelKind`, `shiftLabelWords` /
>     `shareLabelWords`, `shifts.Grid*` ya da `internal/domain/shifts` importu üzerinden — alan kodu görmüyordu. Bu adlar panelin
>     (`internal/handler/shift*.go`, `internal/domain/shifts`) olduğu için izin listesine girmez; yalnız kapalı alanlarda
>     (`leaveNeverHere`: tap, uygulama, `/v1`, webhook, operatör, holding ve posta — `internal/mail`, `internal/invite`, davet,
>     sıfırlama, adres, sahip bildirimi ve kayıt onayı mektupları …) reddedilir (`leaveLabelName`). İki import deseni de (izin ve
>     shifts) alt paketi ve ham dizgi (ters tırnak) sınırlayıcısını yakalar. Kontrol aynen (gerçek ağaç
>     sıfır bulgu); anti-vacuity adların Shifts handler'larında eşleştiğini ölçer; mutasyon seti tap, `/v1`, webhook, operatör ve
>     uygulamaya birer ekim yapar (`TestLeave00144_TheAllowListCatchesTheShapesTheCardNames`).
> 17. **Devirler.**
>     - **M17-36'ya:** `wrapText`, `fitRow`, `drawRow` ve yazı tipi kaydı bugün `internal/handler/shiftspdf.go`'dadır; kişi PDF'inden
>       önce `internal/pdf`'e (genel tablo düzeni) taşınır. Yazıcıda görsel/logo desteği yoktur. Latin dışı adların `.notdef` bedeli
>       (madde 8) kişi PDF'inde de geçerlidir. Güvenlik denetiminin LOW-1'i buraya devredildi: `internal/pdf`'in (ve `fonts/`'un)
>       yalnız stdlib'e bağlı kaldığını bir `go list -deps` testiyle sabitlemek (workweek ve shiftplan emsali); tablo yardımcıları
>       taşındığında aynı sınırın içinde kalır.
>     - **M17-19'a:** gerçek görüntüleyicilerde (Preview, Acrobat, pdf.js) açılış ve Maltaca metin seçimi; telefonda araç çubuğunun
>       *Export PDF* menüsüyle elle denetimi.
> 18. **Adlandırılmış bedel — `post` tablosu.** Alt küme `post`'u değişmeden taşır (madde 13); iki ailenin `post`'u sürüm 2'dir ve
>     glif adlarını taşır: her PDF'e yaklaşık 19 KB glif adı ekler. İleride `post` 3.0'a (glif adsız) indirilebilir.

## M17-19 — Faz B kapanışı

- **Bağımlılık:** M17-12 … M17-18, M17-23 (etiket kolu)
- **Kırmızı çizgi:** hepsi (faz diff'i)
- **Araç:** yapıcı + agent `tappa-security-auditor` (faz diff'inin tamamı) · **Mercek: iki**
- **Commit:** `chore(m17): close phase B`

**Amaç.** Faz B'nin tek seferlik büyük doğrulaması ve kapanış notu.

**Kabul kriterleri.**
- **Büyük koşu, bir kez.** Tam `go test -race ./...`, `make check`, `make check-sandbox`, `make audit`, `make restore-check` ve
  `bash scripts/redline-check.sh` CI'da bir kez koştu. Gerçek çıktılar ve koşu numarası kartın altında.
- **Katalog.** `TAPPA_PRIVCATALOG_DUMP=1` dökümü satır satır okundu. Faz B'nin her tablosu, fonksiyonu ve yetkisi bilinçli olarak
  `privCatalogAllowed`'da.
- **Append-only aile.** On beş tablo (on üç + `planned_shifts`, `shift_log`) üç yerde adlandırılıyor. `pg-restore-verify.sh` ve
  restore zinciri yeşil.
- **Rotalar.** Rota envanteri Faz B'nin her rotasını sınıflandırıyor. Askıdaki işletmede her plan yazması reddediliyor.
- **Plan kilidi uçtan uca.** Kilitli haftaya hiçbir yazma yolu ulaşamıyor: replace-day, kopyala, uygula, etiket. Go kapısı ve DB
  kemeri ayrı ayrı ölçüldü.
- **Tap yolu değişmedi.**
  - `internal/domain/tap` ve `internal/domain/checkin` diff'i boş.
  - Plan tabloları tap yolunun hiçbir sorgusunda geçmiyor (tarama).
  - Kişi kilidinin anahtarı değişmedi.
- **Golden'lar.** Holdingless Reports ve Anomalies golden'ları bayt bayt aynı. Panel kabuğu golden'ı yalnız Shifts sekmesi kadar
  değişti (M17-16'nın adlandırılmış istisnası).
- **CLAUDE.md.** §3 (yeni paketler) ve §9 (palet istisnası) kullanıcının onayladığı metinle yazıldı. §6'nın tenant kapsamsız tablo
  listesi değişmedi (doğrulandı).
- **Belgeler.** ADR 0052'ye *"Faz B kapandı"* notu yazıldı; `state.md` ve `m17-devir.md` güncellendi.
- **Geri alma.** Migration'lar yalnız genişletiyor. Eski binary yeni şemada çalışıyor (yeni tabloları bilmez); geri alma ön koşulu
  gerekip gerekmediği **doğrula**. Expand/contract notu `deploy/README.md`'ye yazıldı.
- **Migration numaraları.** M16 Faz H'ye karşı sıra yeniden ölçüldü (Faz A kapanışının 5. maddesi).
- **Sevk.** Faz B `main`'e alınmaz. Faz A'nın kişisel veri kapısı (M16-61, Q13) ve sırası aynen geçerlidir.

> **Devir (M17-15 → M17-19)** (2026-12-21, M17-15 kart düzeltmesi madde 19). (1) **Kopya süresi** (madde 12): 300 kişilik bir
> kopyanın süresi seed üstünde ölçülür ve kesin rakam kartın altına yazılır (CI `-v` koşmaz; iki büyüklük testi yalnız sınır
> koyar). (2) **Demo seed** (madde 13): seed kopyalama ucunu **sahip olarak** çağırır (bir haftayı sonrakine kopyalar ve bir şablon
> uygular); elle `planned_shifts`/`shift_log` yazmaz.

**D testleri.** —

> **Kapanış (2026-12-21, M17-19 yapıcısı; dal `m17-19-work`, `44b18107`'in üstünde).** M17-12 … M17-18 ve M17-23 ortak dalda.
> **Faz B'nin koşulu, Q94 (b)'nin `q94-work` dalının ortak dala alınması, sağlandı** (`15168d9c`'de alındı; aşağıda). Her madde kabul kriterinin sırasıyla:
>
> | Kriter | Durum | Kanıt / kalan |
> |---|---|---|
> | Büyük koşu | **bu commit'in koşusu** | CI'ın `check` işi tek koşuda `make check` (`go test -race -timeout=30m ./...` dahil), `make check-sandbox`, `make restore-check` ve `make audit`'i (govulncheck + `redline-check.sh`) koşar. Koşu numarası ve sonucu koordinatörün `state.md` kaydındadır (bu satır koşudan önce yazıldı). |
> | Katalog | **okundu** | `TestPrivCatalog_TheWholeCatalogueIsTheAllowlist` canlı kataloğu `privCatalogAllowed` ile **eşitlik** olarak karşılaştırır (fazla satır da eksik satır da kırmızı); yeşil bir CI koşusunda liste dökümün kendisidir, `ci.yml`'e dump adımı gerekmez. Faz B'nin satırları okundu (2026-12-21): on tablonun hepsi `rls=enable,force`, sahibi `tappa_owner`; `tappa_app` append-only dördünde (`planned_shifts`, `shift_log`, `leave_records`, `leave_steps`) yalnız INSERT + SELECT; UPDATE yalnız yumuşak silme ve ayar sütunlarında (`shift_templates.deleted_by`, `annual_leave_entitlements.deleted_by`, `public_holidays` ad/tür/ücret/`deleted_by`, `hr_settings`, `leave_types`); hiçbir tabloda DELETE yok; `created_at`/`deleted_at` yazılamaz; on beş tetikleyici fonksiyonu yalnız sahibinde (`execute=-`); `tappa_app`'ın çağırdığı tek yeni fonksiyon `tappa_local_day_start(date,text)`; başka hiçbir rolün Faz B tablosunda satırı yok; definer yok. İsteğe bağlı el dökümü kullanıcı adımı 4'tedir. |
> | Append-only aile | **kart düzeltmesi + CI** | Aile **on yedi** tablodur: on üç + `planned_shifts`, `shift_log` (M17-12) + `leave_records`, `leave_steps` (M17-20). Üç yer: migration'lar, `pg-restore-verify.sh`'nin `trunc_tables`'ı, `redline-check.sh`'nin `APPEND_ONLY`'si (`TestAppendOnlyTablesAreNamedByBothScripts`). Restore zinciri büyük koşuda. |
> | Rotalar | **CI** | `internal/handler/phaseb_test.go`: `TestPhaseB_EveryPlanWriteIsRefusedWhileSuspended` (envanterden sayılan on bir plan yazması — Shifts'in yedi POST'u ve iznin dördü —, iki rol, askının kendi cümlesi; kontrol: askısız işletme) ve `TestPhaseB_EveryPlanWriteIsClassified`. M17-17'nin iki ve M17-18'in bir rotası GET'tir (düzenleyici, kapak araması, PDF); sayı `44b18107`'de yeniden okundu: on bir. |
> | Plan kilidi uçtan uca | **CI (etiket kolu kısmi)** | replace-day: `TestReplaceDaysDB_TheLock` (Go kapısı ve DB kemeri ayrı). Kopya: Go kapısı `TestCopyWeekDB_TheLocks`, DB kemeri tek başına `TestPhaseBDB_TheCopyMeetsTheDatabaseBeltAlone`. Uygulama: `TestPhaseBDB_TheTemplateMeetsBothRefusals`. Etiket kolu: Go kapısı `TestPlanDB_TheOrder`, kemer SQL düzeyinde `internal/db/leave_test.go` (00144'ün `shift_plan` kaydı), TS001 eşlemesi `command_test.go`. **Adlandırılmış boşluk:** etiket kolunun DB kemeri kol üzerinden uçtan uca ölçülmedi — `shifts.Service`'in saati dışa açık değil, leave paketi onu kuramaz; ürün koduna test için saat seçeneği eklenmedi. |
> | Tap yolu | **ölçüldü + CI** | `git diff 82ff3e3b 44b18107 -- internal/domain/tap internal/domain/checkin internal/sun`, tap handler'ları (`tap.go`, `tapcontext.go`, `checkin.go`, `apptap.go`, `livetap.go`) ve `db/queries/transactions.sql`: **boş**. `internal/domain/shifts/phaseb_test.go`: `TestPhaseB_TheTapPathKnowsNoPlan` (plan tablosu, plan paketi importu, plan tablosu adlandıran ya da plan/izin kişi kilidini alan store çağrısı yok) ve `TestPhaseB_ThePersonsTapLockIsUnchanged`; iki kilidin birbirini beklemediği `TestReplaceDaysDB_ATapDoesNotWaitForThePlan`. |
> | Golden'lar | **ölçüldü + CI** | `82ff3e3b..44b18107` arasında golden dosyalarından yalnız `panelbrand_golden_test.go` değişti (M17-16'nın Shifts sekmesi atlaması); sekmenin baytlarını `TestPanelChrome_TheShiftsTabIsTheOnlyDifference` tutar. `TestHoldinglessPanels_AreByteIdenticalToTheGolden` ve `TestHoldinglessViews_AreByteIdenticalToTheGolden`'ın sabitleri değişmedi. |
> | CLAUDE.md | **yazıldı (koordinatör, `44b18107`)** | §3'ün shifts/leave/pdf satırları ve §6'nın çok kişili kilit sırası kullanıcının onayladığı metinle yazıldı. §6'nın tenant kapsamsız tablo listesi değişmedi: Faz B'nin on tablosunun hepsi `tenant_id`'lidir. Bu kartın tek önerisi (§2 komutlar) aşağıda. |
> | Belgeler | **yazıldı** | ADR 0052 *"Faz B kapandı"* notu; `deploy/README.md` *"M17-19 — Faz B"* bölümü. `state.md` ve `m17-devir.md` koordinatörün. |
> | Geri alma | **doğrulandı (okunarak)** | Faz B yalnız genişletir; eski binary için tek etki, plan ya da izin kaydı adlandıran şube/departman silmesinin *"in use"* olmasıdır. Yeni geri alma ön koşulu yok; Faz A'nınki (00136) aynen geçerlidir. Ayrıntı `deploy/README.md`. |
> | Migration numaraları | **ölçüldü** | 2026-12-21, bütün uzak dallar (iki kez; ikincisi `44b18107`'den sonra): `main` 00117, M16 Faz H 00118–00121, M17 00122–00144; hiçbir dal 00144'ü aşmıyor, çakışma yok. Kural `deploy/README.md`'de. |
> | Sevk | — | Faz B `main`'e alınmadı. |
>
> **M17-15'ten devir, kapandı.** (1) **Kopya süresi:** iki büyüklük testi (`TestCopyWeekDB_ThreeHundredPeople` 60 sn,
> `TestBulkDB_ThreeHundredPeopleWithTheLeaveHalf` 120 sn) sınırı CI'da tutar ve ölçülen süreyi CI işinin özetine yazar
> (`GITHUB_STEP_SUMMARY`; geçen paket CI'da log basmaz). Kopya süresi: 300 kişi, CI sınırı 120 sn içinde geçti (run 50910752751
> deneme 2); kesin rakam o koşunun Summary sekmesinde, iki `M17-15 size` satırı. (2) **Demo seed:**
> `make seed-shifts` (`internal/domain/shifts/planseed_db_test.go`, `planseed` etiketi): KF St Julians'ın aktif kadrosu bu haftadan
> sonraki üç hafta için planlanır — ilk hafta replace-day, ondan şablon, ikinci hafta **kopya** (süresi basılır), üçüncü hafta
> şablondan; hepsi sahip olarak, planın kendi yazmalarıyla. Yalnız dev veritabanı (`TAPPA_ENV=dev`, loopback DSN, dev seed); dolu bir
> haftayı reddeder; hiçbir satırı elle yazmaz. Gün etiketi planlanmaz: dev seed'in kişileri istihdam tipi taşımaz ve etiket kolu tipsiz
> kişiye etiket vermez. `make lint` dosyayı etiketiyle derler (`go vet -tags planseed`); CI onu koşmaz.
>
> **Kapanışın koşulu — Q94 (b), `q94-work` — sağlandı.** Kullanıcı Q94'ü (b) olarak cevapladı (2026-12-21): *"Share with team"* PDF'i
> dört izin etiketini (Annual, Unpaid, Sick, Maternity) nötr *"Leave"* basar, Weekly Off ve Day Off adıyla kalır; toplamlı varyant ve
> ekran değişmez. Değişiklik M17-18'in yapıcısının ayrı dalında (`q94-work`) yazıldı ve ortak dala alındı (`15168d9c`); kapanış
> geçerlidir. Bu dal (`m17-19-work`) PDF koduna dokunmaz.
>
> **Erken açılmış yetki (güvenlik denetimi, LOW).** 00144'ün ayar yetkileri M17-24'ün yazarlarına erken açıldı: `tappa_app`'ın
> `leave_types`, `hr_settings`, `annual_leave_entitlements` ve `public_holidays` üzerindeki INSERT/UPDATE'inin Faz B'de yazarı yok;
> yazarları M17-24 getirir.
>
> **Kullanıcı adımları (`main`'den önce).**
> 1. ~~**`q94-work`'ün ortak dala alınması**~~ (Q94 (b); yukarıda) — kapanışın koşulu; sağlandı (`15168d9c`'de alındı).
> 2. **PDF'in elle denetimi** (M17-18 kart düzeltmesi madde 17): haftalık plan PDF'ini Preview, Acrobat ve pdf.js'te aç; Maltaca
>    metni (ġ, ħ, ż, għ) seç ve kopyala — doğru harfler gelmeli; telefonda araç çubuğunun *Export PDF* menüsünü dene.
> 3. **`scoped-access.sql` istisnası** (`deploy/README.md` *"M17-20"*, ADR 0048): betiğe `leave_records` ve `leave_steps` için kalıcı
>    istisna; üretimde `has_table_privilege` ile ölç.
> 4. **İsteğe bağlı katalog dökümü:** `TAPPA_PRIVCATALOG_DUMP=1 go test -run TestPrivCatalog_ ./internal/db -v` (geliştirme DB'sinde) —
>    yeşil CI eşitliği zaten kanıtlar; döküm göz okuması içindir.
> 5. **Demo seed'i bir kez koş** (isteğe bağlı): `make seed-shifts`; kopyanın süresi çıktının son satırındadır.
> 6. Faz A'nın kişisel veri kapısı (M16-61, Q13) ve binary geri alma ön koşulu (00136) aynen geçerlidir.
>
> **CLAUDE.md önerisi (kullanıcı onaylı; `docs(claude): list make seed-shifts` ile `make migrate seed` satırından sonra yazıldı).** §2'nin komut listesine:
> *"`make seed-shifts   # KF St Julians'ın sonraki üç haftalık planı (yalnız dev, make seed'den sonra; planın kendi yazmalarıyla, sahip olarak)`"*.

# Faz C — İzin (kart listesi; ayrıntı faz başında)

> **Ayrıntı yazıldı (2026-12-21).** Kartlar tablonun, *Liste düzeltmesi*'nin ve Faz B'den gelen devir notunun altındadır; tablo
> kapsamı ve D testlerinin yerini sabitlemeye devam eder, ayrıntıyla çelişirse kart geçerlidir. Bu bölümün `file:line` atıfları
> **`043593ee`**'ye göredir; yapıcı kendi turunda yeniden okur. Okunan kaynak bölümleri: HR-REF §1.1.8, §1.2.9, §2.6, §3.0–§3.4;
> PAGES §A.7.1, §B.8.4, §D.9, §D.10 (LR satırları).
>
> **Bağlayıcı kullanıcı cevapları (2026-12-21).**
> - **Q77 (a):** oranlama yok. Yıllık hak yıl sonuna göre çözülür; arayüz metni bu kurala uyar (M17-21, M17-25).
> - **Q70:** Work Hours grid'inde punch izni geçer ve gün bir inceleme uyarısı taşır; punch da izin kaydı da kalır (M17-22; uyarı
>   Faz D'de). Bıraktığı iki soru sonradan cevaplandı: punch'lı izin gününün kredisi ve hakkı (**Q92 (a)**) ve hastalığın içindeki
>   dinlenme günü (**Q93 (a)**).
> - **Q69 (a):** resmi tatil haftalık yükümlülükten düşülür. Bu bir işletme ayarıdır ve varsayılanı düşmektir (M17-20, M17-24;
>   tüketicisi M17-38).
>
> **Faz C'nin soruları.**
> - **Cevaplananlar (2026-12-21):**
>   - **Q89 (a):** tatil kredisi kişi istihdamdayken haftanın her ücretli tatiline uygulanır; aynı gün izinliyse bir kez sayılır
>     (M17-38).
>   - **Q90 (b):** şube yöneticisinin kredi veren tiplerdeki gerçek izni ve planlı etiket onayı `pending` doğar ve merkez karar verir
>     (M17-22).
>   - **Q91:** usulle uygulandı; CLAUDE.md metni ayrı bir `docs(claude)` commit'iyle yazılır (M17-26).
>   - **Q92 (a):** punch'lı bir izin günü izin kredisi vermez ve hiçbir sayaçtan (yıllık sayaç, hastalık ve doğum kademeleri) düşmez;
>     o gün yalnız çalışılan saat sayılır. İzin kaydı uyarıyla kalır, yönetici düzeltir. Bağlı kartlarda kural *"Q92 (a), kullanıcı
>     kararı 2026-12-21"* diye anılır.
>   - **Q93 (a):** işaretli her hastalık günü kademe sayar (15 tam + 36 yarım ücretli gün sayacından düşer); plandan bağımsızdır.
>     Bağlı kartlarda *"Q93 (a), kullanıcı kararı 2026-12-21"* diye anılır.
> - Q76 (şube yöneticisinin iptalinde dört göz) Faz C'ye değmez: o soru punch iptalinindir (M17-29). İzindeki karşılığı Q90'dır.
>
> **Migration.** Faz C'nin tek migration'ı M17-20'dedir; aday **`00144`**. Ölçüm (2026-12-21): bütün yerel ve uzak dallarda son dosya
> `00143`. M17-03'ün sıra kısıtı aynen geçerlidir: goose `-allow-missing`'siz koşar; M17, M16 Faz H'den önce `main`'e girerse Faz H'nin
> 00118–00121'i **M17'nin son dosyasından sonraya** yeniden numaralanır (bugün o son dosya Faz C'nin `00144`'üdür; Faz D–F eklendikçe kayar) (Faz A kapanış notu, madde 5). Numara kart açılırken yeniden ölçülür. Güvenlik denetimi
> commit anında ek bir kemer isterse (00143 emsali) sıradaki numara alınır; uygulanmış dosya değişmez.
>
> **Faz ADR'si açılmaz** (Faz B *Liste düzeltmesi* 3'ün kuralı). Şema ve kişisel veri kararları ADR 0052'ye tarihli *"M17-20 uygulama
> notu"* olarak eklenir. İzin tipinin görünürlüğü yeni bir güvenlik sınırı değildir: Ç1'in kapsamını ve K6'nın ops rolü geri alma
> desenini yeni tablolara uygular.

| Kart | Başlık | Kapsam (tek satır) | Kaynak | D testleri | Mercek |
|---|---|---|---|---|---|
| M17-20 | Şema: izin tipleri, izin kayıtları (tek model), yıllık hak, resmi tatiller, İK ayarları | tip sınıfı (ücretli / yarım ücretli / ücretsiz / dinlenme), limit dönemi (takvim yılı / dönem), onay ve ek gereği; kayıt durumları planlı / bekleyen / onaylı / reddedilmiş / iptal (karar ve iptal append-only, ADR 0009 deseni — kart ölçer); tarihli yıllık hak; tatil tenant tablosunda (işletme, tarih, ad, tür); İK parametreleri ayrı tenant tablosunda (`internal/policy` değil — Ç7); **Malta ön ayarı bir Go sabitidir** (tatil listesi ve izin tipi varsayılanları; *"yılı tohumla"* onu işletmenin kendi satırlarına yazar). Global bir ön ayar tablosu dördüncü bir tenant kapsamsız tablo olurdu ve CLAUDE.md §6 bunu yasaklar | HR-REF §1.1.8, §1.2.9, §3.1.1–§3.1.7 | — | iki |
| M17-21 | Saf izin kuralları | kademeler türetilir, saklanmaz; `blocked` ≠ `nextTier`; geriye tarihli gün sonrakileri yeniden kademelendirir; görüntü penceresine kırpılmaz; yıllık sayaç (yıl sonuna göre; **oranlama ADR 0052 açık konu 15'in cevabına göre**, varsayılan öneri oranlama yok; arayüz metni gerçek kurala uyar — HR-REF §3.4/13); kapı tablosu ve gerekçe öncelikleri | HR-REF §3.2.1, §3.2.3, §3.3.2, §3.4/2–4, §3.4/10, §3.4/13 | LG-01…06, LL-01…11 | tek |
| M17-22 | İzin yazma yolu | oluşturma kurallarının sırası; yaşam döngüsü; toplu onay ve ret kısmi başarılı (kapsam ihlali bütün partiyi düşürür); kilit (çok günlü kayıt hafta sınırını aşabilir); punch'ı olan güne izin yok; ADR 0037 öz-karar; ADR 0052 açık konu 7 | HR-REF §3.2.4, §3.2.5, §3.2.10, §3.3.7, §3.4/11, §3.4/16, §3.4/18 | — | iki |
| M17-23 | Roster ↔ izin bağlantısı (tek model) | roster etiketi = planlı izin kaydı; planlı ve bekleyen kayıt kredi vermez, yalnız onaylı verir; Shifts'in planlama bütçesi (PA) planlı + onaylı ücretli günleri kullanır; **tek sayaç** — PAGES §A.7.1 ve §B.8.4'ün rozetleri aynı sayıyı gösterir, ipucu metni *"planlanan ya da kullanılan"* diye uyarlanır; LL-12'nin yıllık planlama sınırı tek sayaca uygulanır | HR-REF §2.6, §3.0, §3.2.1, §3.2.7, §3.4/1, §3.4/9; PAGES §A.7.1, §B.8.4 | LL-12…14 (uyarlanmış) | iki |
| M17-24 | Resmi tatiller ve İK ayarları ekranı | tatil ekleme, düzenleme ve silme; *"yılı tohumla"* (idempotent, Malta ön ayarı); tatil kredisi ayarı (ADR 0052 açık konu 6); bölen, haftalık izin üst sınırı, eşikler | HR-REF §3.1.5, §3.2.9, §3.4/14 | — | tek |
| M17-25 | İzin ekranları | çalışan kartında yıllık izin paneli (geçmiş, *"Current"*); şube izin sekmesi; gün modalının izin bileşeni (Faz D'de yerleşir) ve rozetleri — **bağımlılık M17-16** (CLAUDE.md §9 palet istisnası orada yazılır; rozet renkleri ondan önce çizilmez) | HR-REF §3.3.1, §3.3.5, §3.3.6; PAGES §B.8.4 | (LG görünümü) | iki |
| M17-26 | Faz C kapanışı | büyük testler bir kez, `make check`/`make audit`, güvenlik denetimi | — | — | iki |

> **Liste düzeltmesi (2026-12-21, Faz C planı).** Tablo bu blokla okunur.
> 1. **Tip sınıfı ve limit dönemi kodun işlevidir, sütun değil.** Tip kümesi kapalı altı koddur (Faz B'den gelen devir notu). Her
>    kuralın anahtarı koddur (HR-REF §3.1.1, §3.4/6).
>    - Sınıf: `annual`, `sick`, `maternity` → ücretli; `unpaid` → ücretsiz; `weekly_off`, `day_off` → dinlenme.
>    - Limit dönemi: `sick` takvim yılı, `maternity` dönem; ötekiler sınırsız.
>    - *Yarım ücretli* bir tip sınıfı değildir; `sick`'in türetilen kademesidir (HR-REF §3.2.3, §3.2.7).
>    - İşletme sınıfı ve dönemi değiştiremez. Değiştirebildiği yalnız sayılardır: tam ve yarım ücretli gün sayısı, onay gereği, tipin
>      açık olması. Bunlar Ç7'nin *"parametre"*sidir.
> 2. **Kaynağın öteki beş tipi yoktur** (paternity, marriage, bereavement, special parental bereavement, other); kaynakta da arayüzleri
>    yoktur (HR-REF §3.1.1). Şunlar da yoktur:
>    - ek (attachment): dosya yükleme altyapısı yok ve altı tipin hiçbiri ek istemez;
>    - saat defteri (`LeaveBalance`) ve yıl sonu devri (ADR 0052 §3);
>    - kaydın `totalHours`'u: bir izin gününün değeri tek yerden, kontrattan hesaplanır (HR-REF §3.4/7, M17-09);
>    - kaydın serbest metin `reason`'ı: tek serbest metin ret gerekçesidir.
> 3. **Shifts'in planlama bütçesi planlı + bekleyen + onaylı ücretli günleri kullanır**, tablodaki *"planlı + onaylı"* değil. Bekleyen
>    bir kayıt, onaya gönderilmiş planlı bir etiket olabilir; bütçeden düşmesi plan grid'inde o günü izinsiz gösterirdi. *"Yalnız onaylı
>    kredi verir"* kuralı (Ç4) Work Hours'un ve fazla mesainindir; plan bir planlama görünümüdür.
> 4. **Hücre önceliği değişir** (M17-16'ya düzeltme; M17-23'te yapılır). Etiket kişinindir, dilim birimin. Bir birimin hücresinde
>    **kendi dilimi** etiketten önce gelir; etiket ancak o birimin o gün dilimi yoksa rozet olarak çizilir. Aksi hâlde SH-16'nın *Weekly
>    Off* biçiminde B'nin hücresi A'nın etiketiyle örtülürdü.
> 5. **Gerçek iznin arayüzü Faz D'dedir.** Work Hours'un gün modalı (M17-35) henüz yoktur. Bu yüzden hızlı izin bileşeni M17-25'te
>    kurulur ve şablon testiyle sınanır; yerleşimi M17-35'tedir. Faz C sonunda gerçek izin (Work Hours kökenli) servis ve uç düzeyinde
>    vardır ve testlidir; planlı izin Shifts'ten yazılır.
> 6. **Yürütme sırası:** M17-20 ∥ M17-21 → M17-22 → M17-23 → (Faz B: M17-15 → M17-17 → M17-18 → M17-19) → M17-24 → M17-25 → M17-26.
>    - M17-21 saftır ve M17-20 ile paralel yazılır (M17-12 / M17-13 emsali).
>    - Q90 (b), Q92 (a) ve Q93 (a) cevaplandı; M17-22'nin kritik yolunda kullanıcı sorusu kalmadı.
>    - **Q92 (a)** M17-21'in sayaç girdisini (punch'lı günler) ve M17-22'nin Q70 davranışını belirler; iki kart yalnız (a)'yı yazar.
>    - **Q93 (a)** M17-21'in hastalık kademesini belirler: işaretli her gün sayar, planlı günler kümesi yoktur.
>    - M17-24 ve M17-25 Faz B kapanışından sonra yürür. M17-24 yalnız M17-20'yi ve M17-21'in Malta ön ayarını ister; M17-25 M17-22'yi,
>      M17-23'ü ve M17-16'nın palet istisnasını ister.

> **Devir notu (2026-12-20, Faz B planından) — M17-20, M17-21, M17-22, M17-23.** Günün altı etiketi (Weekly Off, Day Off, Annual,
> Unpaid, Sick, Maternity) vardiya tablosunda değil, izin kaydındadır (Faz B *Liste düzeltmesi* 1). Sonuçları:
> - M17-20'nin tip kümesi altı kodun altısını da taşır (`weekly_off`, `day_off`, `annual`, `unpaid`, `sick`, `maternity`); şablon
>   dilimlerinin `off_code`'u (M17-12) bu kümenin kapalı kopyasıdır ve tip kümesi değişirse ikisi aynı commit'te değişir.
> - M17-21'in kapı fonksiyonu HR-REF §2.6'nın istihdam tipi kapısını da taşır (tam zamanlıya haftalık izin ≤ 2, Day Off yok; tam
>   zamanlı olmayana yalnız Day Off); M17-17'nin düğmeleri ve M17-23'ün sunucu zorlaması aynı fonksiyonu çağırır.
> - M17-23 replace-day'in **etiket kolunu** yazar: M17-14'ün doğrulama sırası, kişinin vardiya kilidi, plan kilidi ve `shift_log`
>   ebeveyni aynen; etiket o birimin hücresindeki dilimleri kaldırır, başka birimin satırına dokunmaz (SH-16'nın *Weekly Off*
>   biçimi burada). Kilitli haftanın etiketi de reddedilir. Plan etiketinin `shift_log`'da çocuk satırı yoktur (`shift_id`
>   satıra bağlıdır); iz izin kaydının kendi geçmişindedir — M17-23 günlük görünümünün etiketi nasıl göstereceğini seçer.
> - M17-16 etiket hücresini tüketici tarafı bir okuyucu arayüzünden çizer; M17-23 o arayüzü bağlar.

## M17-20 — Şema: izin tipleri, izin kayıtları (tek model), yıllık hak, resmi tatiller, İK ayarları

- **Bağımlılık:** M17-05 (istihdam tipi ve penceresi), M17-08 (tarihli birim), M17-12 (`shift_log`, `tappa_local_day_start`, plan kilidi
  kemeri), M17-49 (`employees.admin_user_id` bağı). M17-21 ile paralel yazılabilir.
- **Kırmızı çizgi:** §4.3 deseni (append-only kayıt ve geçişler; `transactions`'a dokunulmaz), §4.5, §6 (beşli, `arwd` kuralı, aktör
  sütunu, zaman sütunu), §7 (yeni bir kişisel veri sınıfı). §4.6'ya değmez: tap yolu bu tablolara girmez ve hiçbir izin kilidini beklemez.
- **Araç:** agent `tappa-db-migrator` · **Mercek: iki**
- **Commit:** `feat(db): record leave in one model`

**Amaç.** İznin tek modelini (Ç4) ve onun parametrelerini (Ç7) saklamak:
- kişinin bir ya da birkaç günlük izin kaydı ve kaydın yaşam döngüsü (planlı → bekleyen → onaylı; reddedilmiş; iptal), ADR 0009'un
  deseniyle;
- işletmenin altı izin tipinin sayıları;
- kişinin tarihli yıllık izin hakkı (HR-REF §1.1.8);
- işletmenin resmi tatilleri (HR-REF §3.1.5);
- işletmenin İK ayarları: bölen, haftalık izin üst sınırı, yıllık varsayılan, rozet eşiği, tatil kredisi.

Saf kurallar M17-21'in, yazma yolu M17-22'nin, plan bağı M17-23'ün, ekranlar M17-24 ve M17-25'in işidir. Bu kart şemayı, kemerleri,
canlı kaydın tek okuma biçimini ve kişisel veri kararını kurar.

**Kart seçimleri.** Önerilen seçenek uygulandı (kullanıcının kuralı); gerekçe ve bedel her birinde.
1. **Kayıt da geçişleri de append-only'dir; güncel durum okumada türetilir** (`leave_records` + `leave_steps`).
   - Seçenekler: (a) kayıtta değişen bir `status` sütunu (sütun UPDATE'i, ileri yönlü geçiş tetikleyicisi ve bir geçmiş tablosu);
     (b) append-only kayıt + append-only geçiş satırları (ADR 0009: `UNIQUE` + REVOKE + `tappa_forbid_mutation`). **Seçilen: (b).**
   - Gerekçe: ADR 0052 §5.3 izin kararlarını ADR 0009'un deseniyle geri alınamaz kılar; tablonun satırı da *"karar ve iptal
     append-only — kart ölçer"* der. Bir karar ya da iptal bir satırdır ve hiçbir rol onu değiştiremez. Desen `transaction_reviews`
     (00005) ve `shift_log`'unkidir (00142).
   - Bedel:
     - her okuyucu güncel durumu geçişlerden kurar (tek okuma biçimi ve tarama testi; M17-12'nin anti-join emsali);
     - *"kişinin bir gününde tek canlı kayıt"* bir dışlama kısıtıyla ifade edilemez, çünkü canlılık satırın üstünde durmaz. Kural
       kişi kilidi ve commit anı kemeriyle tutulur (seçim 4).
   - (a)'nın dışlama kısıtı (`btree_gist` 00123'ten beri var) yarışa karşı daha güçlüdür. Seçilmedi: durum sütununun UPDATE'i kararı
     değişebilir bir hücre yapar ve ADR 0009'un *"ikinci karar var olamaz"*ı bir tetikleyicinin doğruluğuna kalırdı.
2. **Geçiş kümesi.**
   - Doğuş durumu `planned` | `pending` | `approved`.
   - Geçişler: `submitted` (planned → pending); `approved` (planned ya da pending → approved); `rejected` (pending → rejected, gerekçe
     zorunlu); `cancelled` (planned, pending ya da approved → cancelled).
   - Her geçiş kayıt başına en çok bir kez yazılır (`UNIQUE (tenant_id, record_id, step)`). `rejected` ve `cancelled` son durumdur.
   - Kaynağın *"yalnız bekleyen kayıt düzenlenir"*i (HR-REF §3.2.5) yoktur: düzenleme = iptal + yeni kayıt (adlandırılmış).
   - Onaylı kayıt geri alınmaz; iptal onu kapatır. ADR 0009'un *"telafi yolu yok"* sonucunun izindeki karşılığı iptaldir, ikinci bir
     karar satırı değil.
3. **Planlı kayıt yalnız plandan doğar ve tek günlüktür.**
   - `origin` = `shift_plan` | `work_hours`. Faz F `api`'yi ekleyebilir; o gün CHECK genişler (M17-45).
   - Dört eşdeğerlik CHECK'tir: `origin = 'shift_plan'` ⇔ doğuş `planned` ⇔ birim çifti ve `plan_entry_id` dolu ⇔ `start_date =
     end_date`.
   - Plan kökenli kaydın birimi onu yazan birimdir, yani hücrenin sahibi (HR-REF §2.12/2). `plan_entry_id` onu yazan `shift_log`
     ebeveynidir; M17-23'ün günlük görünümü buradan okur. Böylece `shift_log`'a yeni bir çocuk türü gerekmez (00142 uygulanmıştır ve
     değişmez).
   - Work Hours kökenli kayıt bir aralık taşıyabilir: `start_date ≤ end_date`, en çok 366 gün. Panel tek gün yazar (HR-REF §3.1.2);
     aralık Faz F ve testler içindir (HR-REF §3.4/10: gün sayılır, kayıt değil).
4. **"Kişinin bir gününde tek canlı kayıt" iki katmanda tutulur.**
   - **Kural Go'dadır** (M17-22, M17-23). Her izin yazması kişinin **izin kilidini** alır:
     `pg_advisory_xact_lock(hashtextextended('leave:' || tenant || ':' || employee, 0))`. Çakışmayı kilit altında okur.
     - Ad alanı dokunuşun öneksiz kişi kilidinden (`db/queries/transactions.sql:233`) ve `'shift-plan:'`'dan ayrıdır.
     - Plan yazması ikisini de alır; sıra `'shift-plan:'` → `'leave:'`. M17-31'in birim anahtarı yalnız M17-22'nin izin
       yazarlarında (Mark, Confirm, gerçek iznin Cancel'ı, Decide) ikisinden önce alınır; plan yazmaları birim anahtarı almaz ve
       `'shift-plan:'`/`'leave:'` tutarken birim anahtarı beklemez — sıra döngüsüz kalır (M17-31'in kart düzeltmesi, ADR 0053 §2.5).
   - **Kemer:** `leave_records`'ta `DEFERRABLE INITIALLY DEFERRED` bir kısıt tetikleyicisi commit anında aynı kilidi alır. Kişinin bu
     kayıtla örtüşen başka bir canlı kaydı varsa reddeder: SQLSTATE `TL001`, kısıt adı `leave_one_live_record_a_day` (`TS001` emsali).
   - **Adlandırılmış sınır:** kemer READ COMMITTED'da tutar. REPEATABLE READ'de anlık görüntü kilitten önce alınır ve kemer eşzamanlı
     yazmayı göremez (M17-05'in ölçümü, Q78). Uygulamanın her işlemi READ COMMITTED'dır (`WithTenant`). Garanti Go'nun kilididir;
     kemer kilidi atlayan bir yazarı yakalar.
5. **Durum makinesi kemeri.** `leave_steps`'te bir BEFORE INSERT tetikleyicisi:
   - önce kişinin izin kilidini alır (kişiyi kaydın satırından okur);
   - sonra kaydın doğuşunu ve önceki geçişlerini okur ve yeni geçişi seçim 2'nin tablosuna karşı sınar; uymayan geçiş `TL002`;
   - `NEW`'i değiştirmez. Satırı AFTER kemerleri (aktör, plan kilidi, plan bağı, seçim 6 ve 11) saklandığı hâliyle okur (M17-12'nin kart düzeltmesi).
6. **Öz-karar kemeri** (ADR 0037; ADR 0052 §5.3 madde 6, *"izin kararı"*).
   - **Reddedilen:** kişinin `employees.admin_user_id`'si yazanın kendisiyse ve yazanın rolü `owner` değilse her **gerçek** izin
     yazması:
     - `leave_records`'ta `planned` olmayan doğuş;
     - `leave_steps`'te `submitted`, `approved`, `rejected` ve planlı olmayan bir kaydın `cancelled`'ı;
     - `annual_leave_entitlements`'ta INSERT ve `deleted_by` yazması.

     SQLSTATE 42501, kısıt adı `leave_not_on_own_row`.
   - **Serbest:** bağlı yöneticinin **kendi planlı etiketi** ve planlı bir kaydın iptali. Gerekçe M17-14'ün öz-plan seçimidir: plan
     brüttür ve kredi vermez (Ç4). Kendi planlı iznini onaylamak ya da gerçek izin girmek ise kararın ve saatin kendisidir.
   - Sahip geçer; `self_decided` damgası audit `detail`'indedir (M17-22).
   - Biçim 00132'nin `employees_belt_the_own_card` ve 00133'ün `tappa_check_transaction_review` kemerlerinindir: bağ, tetikleyicinin
     içinde kişinin `employees.admin_user_id`'sinden okunur ve yazanın rolü `admin_users`'tan okunur (ölçüldü `043593ee`).
   - Yıllık hak, ADR 0037 notunun 7. maddesindeki kart alanları listesinde yoktu. Kemere alınması bir **türetmedir**: gerekçesi madde
     7'ninkiyle aynıdır (yıllık sayacı, dolayısıyla kapıları değiştirir). Kullanıcıya ayrıca sorulmadı.
7. **Kemerler yalnız `tappa_app` oturumunu bağlar; append-only her rolü bağlar** (M17-12'nin seçim 6'sı aynen).
   - Aktör kemeri 00127 ve 00142'nin biçimidir: AFTER INSERT, `RETURN NULL`; satırın yazarı `tappa.admin_actor` değilse 42501.
   - Gerekçe aynıdır: seed ve Faz D/E fikstürleri sahip olarak yazar; sahip aktör işaretini kuramaz (R5d).
8. **Plan kökenli satırlar plan kilidine bağlıdır.**
   - `origin = 'shift_plan'` kaydı ve `plan_entry_id`'li `cancelled` geçişi, günün haftası kilitliyse reddedilir.
   - İki ölçü baştan birlikte gelir (00142 ve 00143'ün dersi): INSERT anında bir AFTER satır tetikleyicisi ve commit anında ertelenmiş
     bir kısıt tetikleyicisi.
   - Kilit anı `tappa_local_day_start`'tır. SQLSTATE `TS001`, kısıt adı `shift_plan_week_is_open`; M17-23 aynı hatayı `ErrWeekLocked`'a
     çevirir.
   - Work Hours kökenli yazmalar plan kilidine girmez, çünkü gerçek izin geçmiş günlere de yazılır. Onların kilidi Work Hours'un hafta
     kilididir (M17-31, Faz D).
9. **Tip ve ayar satırları işletmenindir; Malta ön ayarı bir Go sabitidir.**
   - Global bir ön ayar tablosu yoktur: dördüncü bir tenant kapsamsız tablo olurdu ve CLAUDE.md §6 bunu yasaklar. Ön ayar
     `leaverules`'ın sabitidir (M17-21).
   - Satırların yazarı bir **materialiser**'dır. İşletmenin ilk izin yazmasında ya da İK ayarları ekranındaki ilk kayıtta (hangisi önce
     gelirse) altı tip satırı ve ayar satırı ön ayardan, aynı işlemde `INSERT … ON CONFLICT DO NOTHING` ile yazılır. Emsal ADR 0045
     Bedel 10'un materialiser'ıdır.
   - Satır yoksa okuyucu ön ayarı döndürür. Satırın yokluğu bir yetki değil, bir değerdir.
   - **Yazma sırası sabittir** (üçüncü göz D8): önce altı tip satırı `leaverules`'ın kapalı kod sırasıyla, sonra `hr_settings`.
     - İki işlem aynı işletmeyi aynı anda materialise ederse ikincisi birincinin commit edilmemiş satırını tekil indekste bekler, sonra
       `DO NOTHING` olur. Aynı sıra kilitlenmeyi önler.
     - Materialiser kişi kilidinden sonra koşar (M17-22). Ayar ekranının kaydı (M17-24) kişi kilidi almaz, bu yüzden döngü oluşmaz.
     - Kabul kriteri: iki eşzamanlı ilk yazma, iki farklı kişi için, deadlock'suz ve tek satır kümesiyle bitiyor.
   - DB sütunlarının varsayılanı yoktur: değerin tek kaynağı Go'dur, iki kopya olmaz.
   - Bedel: ilk izin yazmasından önce ön ayar bir sürümde değişirse işletmenin ekranındaki sayı değişir; o ana dek o sayıyla verilmiş bir
     karar yoktur. İlk yazmadan sonra sayılar işletmenin satırlarındadır ve ön ayar değişikliği onlara ulaşmaz. Bir test ön ayarın her
     değerini sabitler; değiştirmek bir ürün kararıdır.
10. **Tatil ve ayar yapılandırmadır, kanıt değil.**
    - Tatil satırı yumuşak silinir; adı, türü ve `paid`'i düzenlenebilir; tarihi değişmez (silinir ve yeniden eklenir). İz
      `audit_log`'dadır (M17-24).
    - Ayarlar tarihsizdir. Bedel: bölen ya da bir tatil değişince kilitli olmayan geçmiş haftaların rakamı da değişir (Shifts'in PA'sı
      bugün, M17-38'in tatil kredisi Faz E'de). Kilitli haftaları Faz D'nin görüntüsü korur (Ç5). Ekran bunu uyarır (M17-24).

11. **Q90 (b)'nin DB kemerleri** (ikinci tur Y2; 00133 ve 00134'ün emsali). Go kapısı (M17-22 seçim 4, 7) birinci katmandır; bu üç kemer
    onu atlayan bir yazarı yakalar.
    - Yazarın rolü, kipi ve durumu tetikleyicide **tek ifadeyle** okunur: `admin_users`'ın `role`, `scope_mode`, `status`'u. Okuma kişinin
      satırı `FOR SHARE` tutulurken yapılır (00133'ün okuması).
      - Bu kilit **bilerek** tutulur (dördüncü tur O3): bağın ve rolün tek ifadelik okuması bir milisaniyelik beklemeden önce gelir.
      - Kilit commit'e dek durur. Bedeli (aktivasyon bekler, dokunuş beklemez) kabul kriterlerindeki **Kilit ölçümü**nde adlandırılır
        ve ölçülür.
    - **Zaman: AFTER INSERT, satır başına, `RETURN NULL`** (dördüncü tur D1).
      - Seçim 5 ve 7 ile ve M17-12'nin kart düzeltmesiyle tutarlıdır: kemer satırı saklandığı hâliyle okur. Kendisinden sonra koşan bir
        BEFORE tetikleyicisi `NEW`'i değiştirip denetlenen değeri boşa çıkaramaz.
      - AFTER'ı engelleyen bir şey yoktur. Kemerler yalnız okur ve reddeder, `NEW`'i değiştirmez.
        - Emsallerin BEFORE'u bir ihtiyaç değil, bir mirastır. 00134 yalnız 00005 ve 00068'in BEFORE tetikleyicilerinin gövdesini yeniden
          tanımlar. 00133 de onları yeniden tanımlar; tek yeni tetikleyicisi (`tappa_check_manual_transaction`) aynı biçimi izler.
        - Yeni tablolarda bu bağ yoktur.
      - AFTER satır tetikleyicileri bütün BEFORE tetikleyicilerinden sonra koşar. Bu yüzden `leave_steps`'te seçim 5'in durum makinesi
        izin kilidini çoktan almıştır ve dört göz kümesi o kilidin altında okunur.
      - PostgreSQL aynı anın tetikleyicilerini **ada göre** sıralar, bu yüzden sıra adlara bırakılmaz. Bağ (seçim 6) → kip → üyelik → dört
        göz, tablo başına **tek** bir AFTER fonksiyonunun içinde bu sırayla yazılır. Kısıt adları ayrı kalır.
      - Aktör kemeri (seçim 7) kendi tetikleyicisidir. Adı onu karar kemerinden önce koşturacak biçimde seçilir.
    - Kemerler yalnız `tappa_app` oturumunu bağlar (seçim 7). Ret `23514` (`check_violation`) ve adlandırılmış bir `CONSTRAINT`'tir; ret
      satırı kimlik taşımaz. Domain retleri kısıt adıyla cümlelere eşler (`leaveRefusal`, M17-50'nin `manualRefusal`'ı emsal).
    - Kredi veren tipler: `annual`, `sick`, `maternity`, `unpaid`.

    | # | Kemer | Nerede | Kısıt adı | Cümle (M17-22) |
    |---|---|---|---|---|
    | 1 | `locations` kipindeki bir yazar kredi veren bir tipte `approved` doğuran bir kayıt yazamaz ve kredi veren bir tipin planlı kaydını `approved`'a geçiremez. `pending` doğuş ve `submitted` geçişi serbesttir. | `leave_records` AFTER INSERT (doğuş) ve `leave_steps` AFTER INSERT (`approved` geçişi, kaydın doğuşu `planned`) | `leave_approval_needs_head_office` | *"Head office approves this leave — it was sent for approval."* (Go yolu bu durumu `pending`'e çevirir; cümle yalnız kemer bir atlamayı yakalarsa görünür) |
    | 2 | Bekleyen bir kaydın kararını (`approved` ya da `rejected`, önceki durum `pending`) yalnız **aktif** bir sahip ya da kipi `all` olan **aktif** bir yönetici yazar. Her karar aktif bir üyelik ister. | `leave_steps` AFTER INSERT | `leave_decision_needs_head_office`; üyelik için `leave_decision_needs_active_decider` | *"Only head office can decide pending leave."* / *"Your login can't decide leave in this business."* |
    | 3 | **Dört göz:** bekleyen kaydın yazanı ona karar veremez. **Yazan, kaydı `pending`'e koyan aktördür** (dördüncü tur O1): kayıt `pending` doğduysa doğuşun `created_by`'ı, değilse `submitted` geçişinin aktörü. Seçim 2 her geçişi kayıt başına bir kez yazdığı ve `submitted` yalnız `planned`'dan çıktığı için yazan tektir. Planlı etiketi yalnız planlayan yazan **değildir**: planlı etiket brüttür, karar değildir (seçim 6'nın gerekçesi). **Tek dar istisna:** karar veren bir **sahiptir** ve karar anında başka bir uygun onaylayıcı yoktur. Uygun onaylayıcı, bu kayda kemerlerin karar izni vereceği biridir: oturum alabilen bir sahip (`resolve_admin_owners_by_tenant`, 00081) ya da kipi `all` olan aktif bir yönetici. Kaydın kişisinin bağlı login'i sayılmaz. Karar veren de kaydın yazanı da kümeden **dışlanır**: yalnız karar vereni dışlamak yetmez, çünkü karar veremeyen biri istisnayı kapatıp kaydı kilitli bırakırdı. Küme 00134'teki gibi **sahiplerin kilidinden sonra** okunur: işletmenin aktif sahip satırları `FOR SHARE`, id sırasıyla. İstisna yalnız kaydın kendi işletmesinin bağlamında alınır (`app.tenant_id = NEW.tenant_id`); boş cevap *"başka onaylayıcı yok"* sayılmaz (kapalı başarısız). | `leave_steps` AFTER INSERT | `leave_decision_four_eyes` | *"You wrote this leave, so someone else decides it."* |

    - İstisnanın damgası (`self_reviewed_own_entry`) domain'in audit satırıdır, kemerin değil (00134'ün notu).
    - Bağlı yöneticinin kendi satırı kemeri (seçim 6, `leave_not_on_own_row`) bunlardan ayrı bir kısıttır ve aynı AFTER fonksiyonunda önce koşar.
    - Sıra 00134'ünkidir: bağ → kip → üyelik → dört göz.

**Kapsam.**
- **Migration.**
  - Tek dosya, aday `00144_record_leave_in_one_model.sql`; numara açılışta ölçülür.
  - İlk ifadesi `SET LOCAL lock_timeout = '1s'`'dir.
  - Yeni tablolar sıcak değildir. Bileşik anahtarlar ebeveynlerine (`employees`, `locations`, `departments`, `admin_users`, `tenants`,
    `shift_log`) commit'e dek SHARE ROW EXCLUSIVE alır (M17-08'in ölçümü); geri doldurma olmadığı için süre kısadır.
  - Up'ın bekçileri 00127 ve 00142'deki gibidir: tablolar zaten varsa ya da bir rol veya veritabanı varsayılanı aktör işaretini
    adlandırıyorsa reddeder.
- **`leave_records`** (append-only). Bir satır, kişinin bir ya da birkaç günlük iznidir.
  - Sütunlar: `id`, `tenant_id`, `employee_id`, `type_code`, `start_date`, `end_date`, `born_status`, `origin`, `location_id`,
    `department_id`, `plan_entry_id`, `created_by uuid NOT NULL`, `created_at timestamptz DEFAULT clock_timestamp()`.
  - CHECK'ler:
    - `type_code` kapalı altı koddan biridir;
    - iki tarih `isfinite`'tir; `end_date >= start_date`; `end_date - start_date <= 365`;
    - `born_status` ve `origin` kapalı kümelerdir;
    - seçim 3'ün dört eşdeğerliği;
    - `department_id IS NULL OR location_id IS NOT NULL`.
  - Bileşik FK'ler (`(…, tenant_id)`, `ON DELETE RESTRICT`): çalışana, lokasyona, departmana (MATCH SIMPLE), `shift_log`'a
    (`plan_entry_id`) ve `admin_users`'a (`created_by`).
  - İndeksler:
    - `(tenant_id, employee_id, start_date)`: kişinin aralığı (çakışma, sayaçlar, kademeler);
    - `(tenant_id, plan_entry_id)`: plan günlüğü;
    - anahtarların başvuran yanı (00143'ün dersi): lokasyon, departman, yazar.
  - `tappa_app`: SELECT (her sütun), INSERT (`id` ve `created_at` hariç). UPDATE ve DELETE yok.
- **`leave_steps`** (append-only). Bir satır, kaydın bir geçişidir.
  - Sütunlar: `id`, `tenant_id`, `record_id`, `step`, `reason text`, `plan_entry_id`, `created_by NOT NULL`, `created_at`.
  - CHECK'ler:
    - `step` kapalı dörtlüdür;
    - `(reason IS NOT NULL) = (step = 'rejected')`; gerekçe 1–1000 karakter ve kırpılmıştır (HR-REF §3.2.5);
    - `plan_entry_id IS NULL OR step = 'cancelled'`.
  - `UNIQUE (tenant_id, record_id, step)`.
  - Bileşik FK'ler (RESTRICT): kayda, `shift_log`'a, `admin_users`'a.
  - İndeksler: `(tenant_id, record_id)` tekilin önü; `(tenant_id, plan_entry_id)`; yazar.
  - `tappa_app`: SELECT, INSERT (`id` ve `created_at` hariç).
- **Plan bağı kemeri** (`leave_records` ve `leave_steps`; AFTER INSERT, `WHEN (NEW.plan_entry_id IS NOT NULL)`). M17-12'nin çocuk
  kemerinin emsalidir. Denetlenenler:
  - adlandırılan `shift_log` satırı bir ebeveyn türüdür (`replace_days`, `copy_week`, `apply_template`);
  - aynı tenant'tadır ve aynı yazarındır;
  - ebeveynin birimi kaydın birimidir. Geçişte bu, kaydın birimi demektir: bir birimin plan yazması yalnız **kendi** etiketini
    kaldırır (HR-REF §2.12/2).
- **`leave_types`** (yapılandırma; işletme başına altı satır).
  - Sütunlar: `tenant_id`, `code`, `requires_approval boolean NOT NULL`, `active boolean NOT NULL`, `full_pay_days smallint`,
    `half_pay_days smallint`. PK `(tenant_id, code)`.
  - CHECK'ler: `code` kapalı altıdır; `(full_pay_days IS NOT NULL AND half_pay_days IS NOT NULL) = (code IN ('sick', 'maternity'))`;
    iki sayı 0–366.
  - `tappa_app`: SELECT; INSERT (materialiser); `UPDATE (requires_approval, active, full_pay_days, half_pay_days)`. DELETE yok.
- **`hr_settings`** (işletme başına tek satır).
  - Sütunlar: `tenant_id` (PK), `leave_divisor smallint` (1–7), `weekly_off_cap smallint` (0–7), `annual_default_days smallint`
    (0–366), `badge_amber_days smallint` (0–366), `holiday_credit boolean`. Hepsi `NOT NULL` ve varsayılansızdır (seçim 9).
  - `tappa_app`: SELECT; INSERT; `UPDATE` beş değer sütununda. DELETE yok.
- **`annual_leave_entitlements`** (HR-REF §1.1.8, §3.1.4).
  - Sütunlar: `id`, `tenant_id`, `employee_id`, `days smallint` (0–366), `effective_from date` (`isfinite`), `created_by NOT NULL`,
    `created_at`, `deleted_by`, `deleted_at`.
  - `CHECK ((deleted_by IS NULL) = (deleted_at IS NULL))`. `deleted_at`'in tek yazarı bir tetikleyicidir; başka her UPDATE ve ikinci
    bir silme reddedilir (`shift_templates`'in emsali, M17-12 seçim 7).
  - İndeks `(tenant_id, employee_id, effective_from)` (kaynağın önerisi); yazar ve silen.
  - `tappa_app`: SELECT; INSERT (`id`, `created_at`, `deleted_*` hariç); `UPDATE (deleted_by)`. DELETE yok.
- **`public_holidays`** (HR-REF §3.1.5).
  - Sütunlar: `id`, `tenant_id`, `holiday_date date` (`isfinite`), `name` (1–100 karakter, kırpılmış), `kind`, `paid boolean NOT
    NULL`, `created_by NOT NULL`, `created_at`, `deleted_by`, `deleted_at`.
  - `kind` ∈ `national` | `religious` | `public` | `in_lieu`; yalnız görüntü içindir, hiçbir kural okumaz. `paid` tatilin tatil
    kredisine girip girmediğidir (M17-38).
  - Tekil indeks `(tenant_id, holiday_date) WHERE deleted_at IS NULL`. Ülke sütunu yoktur: tablo işletmenindir.
  - Bir tetikleyici `holiday_date`'in, `tenant_id`'nin ve `created_*`'ın değişmesini reddeder; `deleted_at`'i yalnız o yazar.
  - `tappa_app`: SELECT; INSERT; `UPDATE (name, kind, paid, deleted_by)`. DELETE yok.
- **Altı tablonun ortakları.**
  - §6 beşlisi: `tenant_id`; ENABLE ve FORCE RLS; `NULLIF(current_setting('app.tenant_id', true), '')::uuid` politikası; `tenant_id`
    önde indeks; `REVOKE ALL … FROM tappa_app` ve açık sütun GRANT'leri.
  - Her yeni fonksiyonda `REVOKE ALL ON FUNCTION … FROM PUBLIC`; tetikleyici fonksiyonlarında `EXECUTE` yalnız sahipte.
  - Migration anında RLS'i ve etkin yetkileri geri okuyan öz denetim (00123, 00127 ve 00143'ün biçimi; 55000).
- **Append-only aile** (`leave_records`, `leave_steps`).
  - `tappa_forbid_mutation` satır tetikleyicisi (UPDATE ve DELETE, her rol) ve `*_no_truncate`.
  - İki tablo üç listeye girer: `internal/db/appendonly_truncate_test.go`'daki `truncateTargets` (`leave_records` CASCADE ile, çünkü
    `leave_steps` onun FK çocuğudur), `scripts/redline-check.sh`'deki `APPEND_ONLY` ve `scripts/pg-restore-verify.sh`'deki
    `trunc_tables` (on altıncı ve on yedinci tablo).
  - `test/fixtures/restore-chain.sql` iki satır ekler (M17-08 emsali).
- **Aktör kemeri:** `leave_records`, `leave_steps`, `annual_leave_entitlements` (`created_by`; silmede `deleted_by`), `public_holidays`
  (aynı ikisi). Tip ve ayar satırlarının aktör sütunu yoktur; izleri `audit_log`'dadır (M17-24).
- **Canlı kaydın tek biçimi.**
  - İzin okuyan her sqlc sorgusu canlılığı aynı ifadeyle kurar: kaydın `rejected` ya da `cancelled` geçişi yoktur (anti-join). Güncel
    durum doğuş ile `submitted` ve `approved` geçişlerinden türetilir.
  - Bu kart okuyucu yazmaz (ilki M17-22'de), ama biçimi bir tarama testine bağlar: `db/queries`'de `leave_records`'u FROM ya da JOIN'de
    anan her ifade ya canlılık biçimini taşır ya da yazar/geçmiş listesinde adıyla durur (M17-12 emsali).
- **Şablon dilimleri yalnız dinlenme etiketi taşır** (üçüncü göz Y2c; kart kararı).
  - Sorun: `shift_template_slots` kişiye bağlıdır (`employee_id`, 00142) ve `off_code` CHECK'i altı kodun altısını kabul eder. Haftadan
    kaydedilen bir şablon (M17-15) kişinin hastalık ya da doğum etiketini kalıcı bir şablon satırına kopyalardı. O satır izin kaydı iptal
    edilince de kalır ve görünürlük tablosunun dışında durur.
  - Karar: 00144, `shift_template_slots`'a ikinci bir CHECK ekler: `off_code IS NULL OR off_code IN ('weekly_off', 'day_off')`.
  - Ücretli ve ücretsiz etiketler (`annual`, `unpaid`, `sick`, `maternity`) şablona girmez. Her hafta tekrarlanan bir yıllık izin
    zaten anlamsızdır; kişiye bağlı sağlık verisi de bir şablonda durmamalıdır.
  - M17-15 şablon kaydında bu etiketleri atlar ve sonucu raporlar; ayrıntı M17-23'ün devrindedir.
  - Bugün `off_code`'lu satır yoktur (M17-12: M17-15 onları ancak M17-23'ten sonra yazar). Up'ın bekçisi, CHECK'i karşılamayan bir
    satır varsa 55000 ile reddeder, yani CHECK doğrulanarak eklenir. Tablo sıcak değildir; ACCESS EXCLUSIVE kısadır. Down CHECK'i
    düşürür.
  - Faz B'nin devir notu *"`off_code` tip kümesinin kapalı kopyasıdır"* der. Artık şablonun kümesi tipin **alt kümesidir**: tip kümesi
    değişirse ikisi yine aynı commit'te gözden geçirilir.
- **Silme reddi.** Bir izin kaydının adlandırdığı lokasyon ve departman silinemez (RESTRICT). Silme yolları M17-08 ve M17-12'nin
  desenine kendi hatası ve cümlesiyle eklenir; 500 dönmez. Öneri panel sözcükleri `venue-in-leave` / `department-in-leave`.
- **Kişisel veri — izin tipinin görünürlüğü** (kart kararı; ADR 0052 K6'nın genişlemesi, *"M17-20 uygulama notu"*na yazılır).
  - **Sınıf.** Kişinin izin tipi, özellikle hastalık ve doğum, sağlık verisine yakındır (GDPR md. 9'un sınırı). Ret gerekçesi serbest
    metindir. Yıllık hak, tatil ve ayarlar sağlık verisi değildir.
  - **Bir kaydın görünümü — tek tanım** (üçüncü göz Y1, 2026-12-21). Bu tanımı her okuyucu ve her tekil arama kullanır: Cancel, Confirm
    ve Decide araması, plan günlüğü, kart bölümü, bekleyen blok, grid, Faz D'nin uyarısı.
    1. Kayıt id'siyle ya da kişi ve tarih aralığıyla RLS altında okunur. Sorgu açık `tenant_id` süzgecini taşır (§4.5); birim süzgeci
       taşımaz.
    2. Kaydın **her günü** için kişinin o günün haftasının Pazartesi'sindeki ev birimi Go'da çözülür.
       - **Satırlar bir kez ve bütünüyle okunur** (ikinci tur D1, dördüncü tur O2). Görünüm `as_of` süzgeci taşımaz.
         - Neden: kaydın bütün günleri kişinin ilk satırından önceyse `effective_from <= @as_of` süzgeci boş küme döndürür. Kişi o zaman
           yanlışlıkla satırsız sayılır ve en erken satır kuralı hiç uygulanmaz. M17-08'in `…UpTo` sorguları bu yüzden kullanılmaz.
         - M17-22 iki sorgu ekler (`db/queries/employees.sql`). İkisi de M17-08'in ikizlerinin süzgeçsiz hâlidir:
           - `ListPersonUnitAssignments`: tek kişinin bütün satırları;
           - `ListUnitAssignmentsOfPeople`: `employee_id = ANY(@employee_ids)` kişilerinin bütün satırları (grid haftası, plan günlüğü).
         - İkisi de açık `tenant_id` yüklemini taşır, `employee_unit_assignments_tenant_employee_from_idx`'e biner ve `effective_from,
           created_at, id` sırasıyla döner. Aynı işlemde okunur.
       - Her Pazartesi bellekte çözülür: satırlar `effective_from ≤ Pazartesi`ye bellekte süzülür ve M17-08'in tek kuralına verilir
         (`tenant.ResolveUnits` → `workweek.Resolve`). Gün başına `UnitsOn` sorgusu yoktur.
       - **Kişinin ilk satırından önceki günler** (ikinci tur Y1) kişinin bütün okumadaki **en erken** satırına çözülür: en küçük `effective_from`, sonra
         en yeni `created_at`, sonra en büyük `id`; Resolve'un sırası. Profil şubesine düşülmez.
         - Bu gün aralığı gerçek bir aralıktır. 00127, konumu olan her kişiye tek satır yazdı ve satır kişinin satırının oluştuğu haftanın
           Pazartesi'sinden başlar. O Pazartesi'den önceye yazılan gerçek izin (geriye tarihli Work Hours kaydı) bu kuralla çözülür.
         - Profil şubesi **bugünün** değeridir. Kişi sonra taşınırsa geçmiş kaydı yeni şubeye açardı; R2-Y1'in sızıntısı budur.
       - **Hiç satırı olmayan kişi**, yani bütün okuması boş dönen, `/v1`'in yerleştirdiği kişi (`PUT /v1/staff`; `internal/domain/tenant/punchscope.go:76-78`),
         **kapalı başarısız olur**. Kaydı `locations` kipindeki her yönetici için görünüm dışıdır (aynı 404, listede yok). Sahip ve `all`
         kipindeki merkez görür, çünkü onların kararı birime bakmaz.
         - Punch yazmasının profil düşüşünden (`PunchTargetAt`, `punchscope.go:75-89`) bilerek ayrılır. Orada reddetmek bir çıkmaz
           sokaktı, çünkü punch'ı ancak şube onaylar. İzinde merkez her zaman kayda ulaşır ve kayıt sağlık verisine yakındır.
         - **Adlandırılmış bedel:** M17-43 `/v1`'in birim yazmasını tarihli atamaya bağlayana dek, `/v1`'in yerleştirdiği kişinin izni
           yalnız merkezce görülür ve yazılır. Şube yöneticisi o kişiye izin işaretleyemez (403) ve kaydını göremez.
    3. Her günün ev birimi `permission.Decide(actor, ActLeaveRead | ActLeaveMark, …)`'e sorulur. Bütün günler geçerse kayıt **tam
       görünümdedir**; bir gün bile geçmezse görünüm dışıdır.
    4. Görünüm dışındaki kayıt tekil aramada **var olmayan kayıtla aynı 404**'ü alır. Listede hiç görünmez; sayılmaz ve yerine
       *"gizli"* bir satır da çizilmez.

    **Neden bu tanım, profil şubesi değil.** M17-04 R1'in iki yarısı vardır:
    - **Okuma** bugünkü profil şubesini SQL'de okur. Ama o kural bir punch içindir ve punch'ın **kendi lokasyonu** da kapsamda
      olmalıdır. Work Hours kökenli izin kaydının lokasyonu yoktur; profil şubesine tek başına bakmak, bir transferden sonra kişinin eski
      şubedeki hastalık kayıtlarını yeni şubeye geriye dönük açardı.
    - **Yazma** tarihli birimi Go'da çözer (`PunchTargetAt`). R1'in reddettiği şey `Resolve`'un SQL ikiziydi (ikinci temsil); bu tanım
      onu kurmaz.

    Grid'in sınırlı görünüm kuralı da Pazartesi'nin ev birimidir (M17-16, `limitedIn`). Böylece grid, yazma yolu ve okumalar tek
    tanımda birleşir.

    Yazma anında ev birimini kayda damgalamak seçilmedi. Çözücüsü bugün de tek olan bir olguyu ikinci kez saklardı; birim çifti zaten
    yalnız plan kökenli kayıtta, sahibini adlandırmak için vardır (seçim 3).

    **Bedel:** süzgeç Go'dadır, sorguda değil (HR-REF §3.4/12'nin *"sınırdan önce süz"* kuralı). Bu yüzden bu tanımı kullanan hiçbir
    okuyucu süzgeçten önce bir satır sınırı (LIMIT) uygulamaz. Listeler doğal olarak sınırlıdır: bir kişinin bir yılı, bir haftanın
    kişileri, bir günlük ebeveyni. Sınır gereken tek liste bekleyen blok yalnız merkezindir ve merkezin görünümü `all`'dur. Tarama
    testi: bu okuyucuların sorgularında `LIMIT` yok; pozitif kontrol olarak `LIMIT`'li bir sahte sorgu yakalanır.
  - **Kim neyi görür** (görünüm = yukarıdaki tanım).

    | Okuyan | Görür | Kabul testi (adı kartın yapıcısınındır) |
    |---|---|---|
    | Sahip, merkez (`all`) | her kaydı, her tipi, ret gerekçeleri dahil | — |
    | Şube yöneticisi | yalnız görünümdeki kayıtları, her tipiyle | M17-22: başka şubedeki eski hastalık kaydı Cancel'da 404; transfer sonrası kartta görünmüyor |
    | Sınırlı görünüm (başka şubenin ziyaretçisi, kapak araması) | hiçbir kaydı ve hiçbir tipi; kişinin id'si okuyucuya gitmez | `TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract` (M17-16; M17-23 gerçek okuyucuyla yeniden koşar) |
    | Çalışan kartı (M17-25) | kart profil şubesiyle açılır (M17-06). İzin bölümü yalnız görünümdeki **yıllık** kayıtları listeler (HR-REF §3.3.6). Yıllık sayaç kişinin bütün yılından hesaplanır, çünkü kapı da aynı sayıyı söyler (adlandırılmış: sayı görünüm dışı yıllık günleri de içerir; yıllık izin sağlık verisi değildir). Hastalık ve doğum kartta hiç çizilmez | M17-25: görünüm dışı yıllık kayıt listede yok, sayaçta var |
    | Plan günlüğü (M17-23) | etiket satırının tipini yalnız kayıt görünümdeyse; değilse *"Day label changed"* | M17-23: aynı satır, iki okuyan, iki metin |
    | M17-17'nin *"Also scheduled at other branches"* bloğu (Q85 (a)) | başka birimin etiketini yalnız kayıt görünümdeyse tipiyle; değilse tipsiz *"Day marked at {unit}"*. Sınırlı görünümdeki kişinin (kapak kişisi) etiketi böylece tipsiz kalır | M17-17: kapak kişisinin ev şubesindeki hastalık etiketi blokta tipsiz |
    | Şablonlar (`shift_template_slots.off_code`, M17-15) | yalnız dinlenme etiketleri saklanır (`weekly_off`, `day_off`); 00144 CHECK'i daraltır (aşağıda). Kişiye bağlı bir hastalık ya da doğum etiketi şablona hiç girmez | M17-20: `sick` `off_code`'lu dilim 23514; M17-15: şablon kaydı ücretli ve ücretsiz etiketleri atlıyor ve raporluyor |
    | Faz D'nin *"leave on a day with punches"* uyarısı (M17-27, M17-34) | yalnız kayıt görünümdeyse. Görünüm dışında uyarı **hiç** çizilmez; genel bir metin de çizilmez, çünkü kaydın varlığını söylerdi | M17-34: görünüm dışı kaydın punch'lı günü uyarısız; pozitif kontrol olarak görünümdeki aynı gün uyarılı |
    | Operatör (`op_*`), holding (`holding_*`), `/v1` (sandbox dahil), akış, tap yolu | hiçbir şeyi. Tablolar bu yolların sorgularında geçmez; kapalı liste taraması `TestPersonalDetails_EveryNamingIsOnTheClosedList`'in biçimidir. `/v1`'in izni Faz F'dedir (M17-45) | M17-20: tarama, pozitif kontrollü |
    | Ops insan rolleri (`tappa_readonly`, `tappa_readwrite`) | hiçbir şeyi. `leave_records` ve `leave_steps`'ten aynı migration'da geri alınırlar: ADR 0051'in her rolü ayrı sınayan `DO` bloğu, 00123'ün biçimi, rol üyeliği üzerinden de. `scoped-access.sql`'e kalıcı istisna o daldadır; değişiklik ve üretim ölçümü kullanıcıdadır (M17-05, Q84 emsali). `shift_template_slots` geri alınmaz, çünkü daralan CHECK'ten sonra sağlık verisine yakın tip taşımaz; kapalı küme bir gün genişlerse geri alma aynı commit'te gelir. Bedel: ops bir izin sorununu panelden okur | M17-20: iki tablo, iki rol, üyelik üzerinden |
    | Çalışanın kendisi | M17'de yüzey yok (Q72) | — |
    | Dışa aktarım (PDF, XLSX; M17-18, M17-36) | etiketin adını yalnız görünümdeki kayıtta; gerekçeyi asla. Görünüm dışı kayıt hiç basılmaz (M17-18: `DayLabels` onu döndürmez). Ekiple paylaşılan kopya dört izin etiketini *"Leave"* basar, Weekly Off ve Day Off adıyla (Q94 (b)) | M17-23: `TestPlanDB_ARecordOutOfViewIsNotDrawn` (görünüm dışı kayıt `DayLabels`'tan dönmez; M17-18'in PDF'i ızgaranın okuyucusunu kullanır); M17-18: `TestShiftsPDF_TheShareCopyNamesNoLeave` |

  - **Log kuralı** (CLAUDE.md §7'ye; Q91 usulle uygulandı: metin kart commit'inde önerilir, ayrı `docs(claude)` commit'iyle yazılır).
    - Ret gerekçesi hiçbir log'a, hata mesajına ve `audit_log` `detail`'ine girmez.
    - Log satırı ve audit `detail`'i kişinin izin **tipini** taşımaz; yalnız kayıt kimliğini, geçişin adını ve kapalı hata sınıfını
      taşır. Gerekçe: `audit_log` ops rollerine açıktır; tip oraya düşerse iki tablonun geri alınması boşa çıkar.
    - **Kullanıcıya dönen cümle** tipi yalnız kayıt okuyanın görünümündeyse adlandırabilir; kapı cümleleri ve çakışma cümleleri bu
      koşulu her zaman sağlar, çünkü yazma yolu kişiyi o günler için görünümde ister. Bu cümleler hiçbir yerde loglanmaz: handler
      loglarken yalnız sentinel'in sınıfını yazar. Hatalar sentinel değerlerdir ve girdiyi yankılamaz.
  - **Sevk kapısı.** İki tablo kişisel veri tablosudur. İşletme silmesi ve anonimleştirme (M16-61, Q13) onları kapsamadan üretime
    çıkmaz; M17-05'in kapısına eklenir.
- **Holding.** İzin işletme içidir. Eş tenant'ın kişisine izin yazılamaz (bileşik FK'ler aynı tenant'ı zorlar) ve eş mekân izni
  görmez. ADR 0027'ye dokunulmaz.
- **`Down`.**
  - Koşucu süper kullanıcı ya da BYPASSRLS değilse en başta 42501 (00082 ve 00127'nin bekçisi).
  - Altı tablodan birinde satır varsa 55000.
  - Değilse tabloları ve fonksiyonları düşürür; kilitleri önce, tek bir LOCK ifadesiyle alır.
  - Yürüyüş testleri M17-12'nin listesine eklenir: `unitSetAsideSQL` deseni, operatör yürüyüşünün `opAtVersionSkips`'i ve
    `laterDownLocks`.
- **`probeLockTimeout`.** Faz C altı tenant tablosu ekler. `TRUNCATE tenants CASCADE` kapanışının ilişki sayısı 66'yı geçerse sabit
  kırılır (`m17-devir.md` §5). M17-12'nin tahmini 00142'den sonra ~54'tü; 00144'ten sonra ~60 beklenir (tahmin, ölçü değil). Kart sayıyı
  CI'da ölçer: `t.Logf` `-v`'siz basılmaz, bu yüzden sayı testin hata mesajına ya da kendi sınır denetimine yazılır. 60'ı aşıyorsa
  `m17-devir.md` §5'in backlog maddesi bu kartta uygulanır: sabit ilişki sayısından türetilir.
- **ADR 0052'ye** *"M17-20 uygulama notu"*: tek model şeması, seçimler 1–10, görünürlük tablosu, log kuralı.

**Dokunulan dosyalar ve tablolar.**
- `db/migrations/<yeni>_record_leave_in_one_model.sql`; ayrıca `shift_template_slots`'a dinlenme etiketi CHECK'i (aynı dosya)
- `internal/db/`: yeni test dosyası; ayrıca `privcatalog_test.go`, `appendonly_truncate_test.go`, `m11schema_test.go`,
  `operatorplaques_test.go`, `adminidentity_test.go`, `identitypassword_test.go`
- `cmd/tappa/scriptguards_test.go`
- `scripts/redline-check.sh`, `scripts/pg-restore-verify.sh`, `test/fixtures/restore-chain.sql`
- silme cümlesi: `internal/domain/tenant/venue.go`, `internal/handler/locationactions.go`
- `docs/adr/0052-ik-modulu.md`, `deploy/README.md` (kilit ölçümü; ops rolü istisnası bekleyen adım olarak)

**Kabul kriterleri.**
- **Beşli ve yetkiler.**
  - Altı tablo §6 beşlisiyle doğdu; filtresiz RLS izolasyon testi altısında da var.
  - `tappa_app`'in etkin yetkileri yukarıdaki listelerle birebir (katalog testi). `privCatalogAllowed` satır satır,
    `TAPPA_PRIVCATALOG_DUMP=1` dökümünden yazıldı.
- **Ops rolleri.** Rol varken `tappa_readonly` ve `tappa_readwrite`'ın iki izin tablosunda hiçbir yetkisi yok, bir rol üyeliği üzerinden
  de; rol yokken blok bir şey yapmıyor.
- **Append-only.** İki tabloda UPDATE, DELETE ve TRUNCATE (CASCADE dahil) her rolde, sahip dahil, reddediliyor.
  `TestAppendOnlyTablesAreNamedByBothScripts` yeşil.
- **CHECK'ler** negatif vakalarla ölçüldü ve her birinin pozitif kontrolü var:
  - kapalı küme dışı tip kodu; ters aralık; 367 günlük aralık; sonsuz tarih;
  - iki günlük plan kaydı; birimsiz plan kaydı; `work_hours` kökenli `planned` kayıt;
  - gerekçesiz ret; gerekçeli onay; 1001 karakterli ve boşlukla başlayan gerekçe;
  - sınırlı tipte NULL gün sayısı, sınırsız tipte dolu gün sayısı;
  - 101 karakterli tatil adı.
- **Durum makinesi.** Her izinli geçiş kabul ediliyor. İzinsiz geçişler `TL002` alıyor: `rejected`'tan sonra `approved`, `approved`'dan
  sonra `submitted`, `cancelled`'dan sonra her şey, `planned` kayda `rejected`. Aynı geçişin ikincisi 23505.
- **Tek canlı kayıt.**
  - Kilidi atlayan iki işlem aynı günü yazınca ikincinin commit'i `TL001` alıyor.
  - Reddedilmiş ya da iptal edilmiş bir kayıtla örtüşen yeni kayıt kabul ediliyor.
  - Eşzamanlılık testi (`-race`): aynı kişi ve gün için N goroutine'de tam olarak biri commit ediyor.
- **Öz-karar.** Bağlı yöneticinin kendi satırına gerçek izin, `submitted`, onay, ret, gerçek iznin iptali ve yıllık hak yazması 42501
  alıyor. Kendi planlı etiketi ve planlı bir kaydın iptali kabul ediliyor. Sahibin kendi satırına yazması kabul ediliyor.
- **Aktör kemeri.** `tappa_app` oturumunda işaretsiz satır ve başka bir yöneticiyi adlandıran satır 42501 alıyor; sahip oturumunda
  işaretsiz satır kabul ediliyor.
- **Plan kilidi.** `tappa_app` geçen haftaya ve bu haftaya plan kaydı ve plandan iptal yazamıyor; gelecek haftaya yazabiliyor. Geçmiş
  günlü Work Hours kaydı kabul ediliyor. Commit anındaki ret de ölçülüyor (00143'ün testi emsali; `SET CONSTRAINTS ALL IMMEDIATE`
  tuzağı M17-12'nin kart düzeltmesinde).
- **Plan bağı.** Başka birimin, başka yazarın ya da çocuk türündeki bir `shift_log` satırına bağlanan kayıt ve geçiş reddediliyor.
- **Tarama.**
  - `db/queries`'de canlılık biçimini taşımayan bir `leave_records` okuması kırmızı; pozitif kontrol: bilerek biçimsiz yazılmış bir
    sorgu metni testte yakalanıyor.
  - Tap yolu, `/v1`, akış ve sandbox dosyaları iki izin tablosunu anmıyor (kapalı liste, pozitif kontrollü).
- **Silme reddi:** izin kaydının adlandırdığı lokasyonu ve departmanı silmek kendi cümlesiyle reddediliyor (handler testi; 500 değil).
- **`Down`:** satır varken 55000, kör koşucuda 42501; yürüyüşler yeşil.
- **Kilit ölçümü** (üçüncü göz D4; M17-08'in ölçüm biçimi). Migration'ın aldığı kilitler `pg_locks` ile okundu ve
  `deploy/README.md`'ye bir satır yazıldı.
  - Bileşik anahtarlar `employees`'e commit'e dek SHARE ROW EXCLUSIVE alır. Bu yüzden **aktivasyon dokunuşunun daveti tüketen
    `UPDATE employees`'i** (`db/queries/invites.sql:251-253`; satır kilidi `FOR NO KEY UPDATE`) migration'ın commit'ini bekler.
  - Ölçüm, M17-08'inkiyle aynı biçimde: Up açıkken o UPDATE 500 ms `lock_timeout`'la 55P03 alıyor, dokunuşun `FOR KEY SHARE`'i aynı anda
    geçiyor. Süre Up'ın süresidir ve geri doldurma yoktur. Bekleyen tek şey aktivasyondur ve aktivasyon kayıt yazmaz (§4.6'nın
    dışında); bedel M17-08'deki gibi adlandırılır.
  - **İzin işleminin kişi kilidi** (dördüncü tur O3).
    - M17-22'nin Go'daki kişi okuması kilitsizdir: düz bir SELECT, `FOR …` yok.
    - Kemerler (seçim 6, 11) kişinin satırını 00133'teki gibi `FOR SHARE` okur ve bu kilit **commit'e dek** durur.
    - **Adlandırılmış bedel:**
      - Süren bir izin işleminin kişisinde aktivasyonun `UPDATE employees`'i (`FOR NO KEY UPDATE`) o işlemin commit'ini bekler. Panelin
        kart yazarları da bekler.
      - Süre izin işleminin süresidir. `Mark` ve Confirm tek kişiliktir. Toplu Decide en çok 100 kaydı tek işlemde yazar ve kilitleri
        sonuna dek tutar.
      - Aktivasyon kayıt yazmaz (§4.6'nın dışında). Bedel M17-08'deki gibi adlandırılır.
    - **Dokunuş beklemez.**
      - Dokunuşun `employees`'e tek satır erişimi `transactions_employee_fk`'nin `FOR KEY SHARE`'idir
        (`db/migrations/00005_create_transactions_audit_reviews.sql:156-158`). Bu `FOR SHARE` ile çakışmaz.
      - Kişi kilidi advisory'dir ve `'leave:'`'dan ayrı bir ad alanındadır (`db/queries/transactions.sql:233`).
      - Tap yolunda `UPDATE employees` yoktur (ölçüldü `2f1c8f28`). `db/queries/` altındaki on iki `UPDATE employees` sorgusunu panel ve
        `/v1` domain'i (`internal/domain/tenant`) ile aktivasyon (`ConsumeInviteAndActivate`, `internal/invite/manager.go:960`) çağırır;
        `internal/domain/tap` ve `internal/domain/checkin` hiçbirini çağırmaz.
    - **Ölçüm** (M17-08'in biçimi). Bir izin işlemi açıkken (kemer ateşlenmiş, commit yok):
      - aktivasyonun UPDATE'i 500 ms `lock_timeout`'la 55P03 alıyor ve izin işleminin commit'inden sonra geçiyor;
      - dokunuşun `transactions` INSERT'i aynı anda beklemeden commit ediyor.

      Pozitif kontrol: kemerin `FOR SHARE`'i kaldırılınca UPDATE beklemiyor.
- **Q90 (b) kemerleri** (ikinci tur Y2). Her biri Go kapısı atlanarak, doğrudan `tappa_app` INSERT'iyle ölçülür ve kısıt adıyla
  doğrulanır; her retin pozitif kontrolü var.
  1. `locations` kipindeki bir yazarın `approved` doğan yıllık, hastalık, doğum ve ücretsiz kaydı ile kredi veren planlı kaydın
     `approved` geçişi `leave_approval_needs_head_office` alıyor. Aynı yazarın `pending` doğuşu, `submitted` geçişi ve `approved` doğan
     Weekly Off'u kabul ediliyor.
  2. `locations` kipindeki yöneticinin bekleyen bir kayda `approved` ve `rejected`'ı `leave_decision_needs_head_office` alıyor.
     Pasifleştirilmiş bir merkez yöneticisi `leave_decision_needs_active_decider` alıyor. Aktif sahip ve `all` kipindeki yönetici kabul
     ediliyor.
  3. Dört göz:
     - kaydı yazan merkez yöneticisinin kararı `leave_decision_four_eyes` alıyor;
     - başka bir merkez yöneticisi kabul ediliyor;
     - tek onaylayıcı sahip kendi kaydına karar verebiliyor;
     - ikinci bir aktif sahip ya da `all` kipli yönetici varken veremiyor;
     - kaydın kişisinin bağlı login'i kümeye sayılmıyor;
     - **yazan, kaydı `pending`'e koyandır** (dördüncü tur O1). Sahip O bir planlı etiket yazar; merkez yöneticisi A onu onaylatır
       (`submitted`) ve kayıt `pending` olur. Yazan A'dır:
       - A'nın kararı `leave_decision_four_eyes` alıyor;
       - O'nun kararı istisnasız ve damgasız kabul ediliyor, çünkü O yazan değildir.

       Aynı kurulumda A şube yöneticisiyse A'nın kararı önce `leave_decision_needs_head_office` alıyor. O'nun kararı yine kabul ediliyor:
       planlayan kişi kayıtta karar verebilecek tek kişi olsa da kayıt kilitlenmiyor;
     - küme karar vereni ve yazanı dışlıyor. Sahip O bir kaydı `pending` doğurur:
       - öteki tek aday kaydın kişisinin bağlı login'iyse ya da pasif bir yöneticiyse O'nun kararı `self_reviewed_own_entry` ile
         geçiyor;
       - aktif ve `all` kipli bir A varken O'nun kararı `leave_decision_four_eyes` alıyor;
     - eşzamanlılık: bir sahip kararı ile bir yöneticinin `all`'a genişletilmesi, sahiplerin kilidinde sıraya giriyor ve ikinci commit
       ilkini görüyor (00134'ün testi emsal).
- **Kemerlerin zamanı** (dördüncü tur D1). Katalog testi dört kemerin ve seçim 6'nın AFTER INSERT satır tetikleyicisi olduğunu
  (`pg_trigger.tgtype`) ve aktör kemerinin adıyla önce koştuğunu okur. Hem aktör hem bağ kuralını ihlal eden bir yazma aktör retini
  (42501) alıyor; yalnız bağı ihlal eden yazma `leave_not_on_own_row` alıyor.
- **Şablon CHECK'i:** `sick`, `maternity`, `annual` ve `unpaid` `off_code`'lu dilim 23514 alıyor; `weekly_off` ve `day_off` kabul
  ediliyor. Bekçi, karşılamayan bir satırla Up'ı 55000 ile reddediyor. Down CHECK'i düşürüyor.

**D testleri.** — Şema kartıdır.

**Tuzaklar.**
- **Doğuş güncel durum değildir.** `born_status`'u durum diye okuyan bir sorgu iptal edilmiş kaydı canlı sayar. Tek okuma biçimi ve
  tarama testi bunun içindir.
- **Doğum dönemi takvim yılı değildir.** Dönem bir sütun değil, kodun işlevidir (M17-21). `sick`'in kuralını `maternity`'ye uygulayan bir
  okuyucu yanlış kademeler.
- **İki "izin".** `internal/permission`'ın yetkisi ile bu kartın izni (leave) Türkçede aynı sözcüktür. Kod adları İngilizcedir
  (`leave_*`, `Act*`); yorumlar karıştırmasın.
- **`EXTRACT(ISODOW …)` sonsuz tarihte NULL döner** ve NULL bir CHECK geçer (00127'nin ölçümü). CHECK'ler `isfinite` ile başlar.
- **`probeLockTimeout`** (yukarıda).

> **Kart düzeltmesi (2026-12-21, yapıcı)** — uygulamanın kart metninden ayrıldığı yerler (ADR 0052 "M17-20 uygulama notu"):
>
> 1. **`leave_records_plan_is_one_day` bir içermedir** (`origin <> 'shift_plan' OR start_date = end_date`), eşdeğerlik değil: tek
>    günlük Work Hours kaydı geçerlidir.
> 2. **`leave_types_days_on_limited_types` sütun başınadır:** iki sayının her biri ayrı ayrı yalnız hastalık ve doğum izninde doludur
>    (kartın tek koşulundan sıkı).
> 3. **Dört gözün kümesinde bağlı sahip kalır;** yalnız kişinin bağlı **yöneticisi** dışarıda bırakılır (00134'ün biçimi).
> 4. **Yaşam döngüsü bilinmeyen adımı CHECK'e bırakır:** BEFORE tetikleyici CHECK'ten önce koştuğu için tanınmayan ya da NULL adım
>    `NEW` döner; `leave_steps_step_known` ve NOT NULL onu adıyla reddeder.
> 5. **`ErrVenueInLeave` / `ErrDepartmentInLeave` eşlemesi sentetik `PgError` ile birim testlidir** (`leavekeys_test.go`): plan
>    kaydının birimi aynı zamanda `shift_log` ebeveyninin birimidir; DB'de hangi RESTRICT anahtarının önce cevap vereceği kataloğun
>    sırasıdır, ikisi de "silinmedi" cümlesine gider.
> 6. **Kişi kilidinin ölçümü** dokunuşun `transactions` INSERT'i yerine onun yabancı anahtarının aldığı kilidi (`FOR KEY SHARE`) ve
>    aktivasyonun `UPDATE`'inin aldığı satır kilidini (`FOR NO KEY UPDATE`) ölçer; dünya commit edilir ve geride kalır (depodaki öteki
>    commit'li testler gibi; Down yürüyüşleri satırları kenara alır). **Vekil ölçümün sınırı:** `transactions`'a ileride `employees`'i
>    kilitleyen bir tetikleyici eklenirse bu ölçüm onu görmez.
> 7. **`TRUNCATE` kapanış sınırı 60'tır** (`m1720ClosureBound`, kartın ölçümü; 66'ya karşı). Ölçülen sayı `tenantsClosureRelations`'ta
>    yazılıdır (60) ve kapanışa bir tablo ekleyen migration onu günceller.
> 8. **`*_deleted_together` CHECK'i bir arka kemerdir:** iki stamp tetikleyicisi onu ulaşılmaz kılar.
> 9. **Aktör kemeri tatilin yeniden adlandırılmasını bağlamaz** (`AFTER … UPDATE OF deleted_by`); izi M17-24'ün audit satırıdır.
>
> **Kart düzeltmesi (2026-12-21, yapıcı — 2. tur: güvenlik denetimi ve üçüncü göz).** 00144 **yerinde düzenlendi** (00127 emsali:
> dosya yalnız dalda, `main`'de değil; yalnız CI ve geliştirme uyguladı; ilk sürümü uygulamış yerel veritabanı `make db-reset` ister).
>
> 10. **Commit anındaki iki kemer bağlamı sorar** (güvenlik ORTA 1): RLS'e bağlı rolün commit anındaki `app.tenant_id`'si satırın
>     işletmesi değilse 42501 `leave_checked_in_its_own_business`. INSERT anındaki kemerler bunu istemez: INSERT anındaki okuyucular
>     boş okumada reddeder (fail closed); ADR 0052'nin notu gerekçeyi yazar.
> 11. **Doğuşta `approved` kaydın yazarı etkin üyeliktir** (güvenlik DÜŞÜK): `leave_decision_needs_active_decider`, her tipte.
> 12. **Kapalı yüzey taraması pozitif izin listesidir** (güvenlik ORTA 2; `TestPersonalDetails_EveryNamingIsOnTheClosedList`'in biçimi,
>     dosya düzeyinde): ürün Go'sunda tabloları, onların sqlc ifadelerini, bir izin domain paketini ya da bir izin kaydının Go tipini
>     adlandıran ya da izin domain'inin iki okuma girişini (`.PersonLeave`, `.PeopleLeave` — tüketici arayüzünden çağrı, §7) çağıran
>     her dosya `leavePlaces`'te olmalıdır (M17-22'nin sekiz dosyası gerekçeleriyle listede: `internal/domain/leave`'in altı
>     dosyası, `internal/handler/leave.go`, `cmd/tappa/main.go`); liste kapalı alanlara (tap, aktivasyon, canlı QR, `/v1`, akış,
>     operatör, holding, defter; çalışanın kendi yüzeyleri — personel uygulaması, My hours, talep kartı ve talep domain'i, Q72)
>     giremez; 00144'ten başka migration tabloları adlandıramaz (`punch_feed`/`holding_feed` ve definer gövdeleri dahil). Mutasyon seti her şekli yakalar. Sınırı: çalışma anında parçalardan kurulan bir ad kaçar.
> 13. **00142'nin altı kodlu CHECK'i** (`shift_template_slots_off_code_known`) katalogdan ayrıca sabitlenir: 00144'ün dar CHECK'i ad
>     sırasıyla önce cevap verir.

## M17-21 — Saf izin kuralları

- **Bağımlılık:** M17-09 (`workweek.Date`, `Range`, `LeaveDays`, `Resolve`, `Employment`). M17-20 ile paralel yazılır: paket şemayı
  bilmez, kod adları M17-20'nin kapalı kümesidir ve aynı commit'te değişir.
  - **Q92 (a), kullanıcı kararı 2026-12-21** (punch'lı izin günü): seçim 2'nin sayaç girdisi.
  - **Q93 (a), kullanıcı kararı 2026-12-21** (hastalığın içindeki dinlenme günü): seçim 4'ün hastalık kademesi.
- **Kırmızı çizgi:** — (saf paket; DB, HTTP, saat ve saat dilimi yok). §6'nın *float yok* kuralı.
- **Araç:** — · **Mercek: tek**
- **Commit:** `feat(leaverules): derive leave tiers, the annual counter and the gate`

**Amaç.** İznin bütün kurallarını tek saf pakette, tablo bazlı testlerle kanıtlamak. Kurallar şunlardır:
- tip sınıfı;
- hastalık ve doğum kademeleri (tam ücretli → yarım ücretli → limit);
- yıllık hak ve tek yıllık sayaç;
- istihdam tipi kapısı ve gerekçe öncelikleri;
- rozet tonları;
- Malta ön ayarı.

Yazma yolu (M17-22, M17-23) ve ekranlar (M17-17, M17-24, M17-25) bu paketi çağırır; kendi kopyalarını yazmazlar. Kaynakta istemci ve
sunucu aynı kuralı iki kez yazmıştı (HR-REF §3.2.3'ün notu, §3.4/3); Tappa'da tek yazar sunucudur.

**Kart seçimleri.**
1. **Paket `internal/domain/leaverules`'dır.**
   - Yalnız stdlib ve `workweek`'i import eder (`go list -deps` testi, `TestWorkweek_LinksOnlyTheStandardLibrary`'nin emsali). `tenant`,
     `shiftplan` ve `store`'u bilmez.
   - `shiftplan.MarkClass` eşlemesi `shiftplan`'ın tarafındadır. `shiftplan` bugün yalnız stdlib + `workweek` import eder ve `leaverules`'ı
     eklemek bir bağımlılık kenarıdır; bu yüzden eşleme M17-23'ün okuyucusunda, koddan sınıfa giden küçük bir tabloyla durur.
     Tablonun `leaverules.ClassOf`'la uyumu bir testle sabitlenir.
   - Kaynak taraması `float32` / `float64` / `math.` adlarını reddeder (`TestShiftplan_HasNoFloat`'ın emsali). Kapsam hedefi %90+.
2. **Gün kümesi modeli.**
   - Her kural kişinin canlı kayıtlarını **günlere** açar: bir gün bir kez sayılır, kayıt sayılmaz (HR-REF §3.4/10).
     `workweek.LeaveDays`'in kuralı budur.
   - Girdi bir kayıt dilimidir: kod, başlangıç, bitiş, durum. Okuyucu M17-22'dedir ve yalnız canlı kayıtları verir.
   - Sayaçların durum süzgeci bir parametredir:
     - **planlama tarafı** planlı, bekleyen ve onaylı kayıtları sayar (Shifts, LL-14'ün *includePlanned*'ı);
     - **gerçek taraf** bekleyen ve onaylıyı sayar (Work Hours, LL-14'ün ikinci yarısı).
   - Gerçek taraf kaynağın *"submitted + approved"*ıdır (HR-REF §3.2.1); planlı etiket gerçek tarafın sayacına girmez.
   - **Punch'lı günler — Q92 (a), kullanıcı kararı 2026-12-21.** Her sayaç (yıllık tek sayaç, hastalık ve doğum kademeleri) ikinci bir girdi alır:
     kişinin sayılabilir punch'ı olan günlerin kümesi, `Punched`.
     - Küme M17-27'nin sayılabilir kümesidir: `ok`, onaylı `flag`, onaylı manuel. Bekleyen ve reddedilmiş `flag` girmez. M17-22'nin 409
       kümesinden farkı o kartın seçim 2'sinin 7. adımındadır.
     - **Kural:** `Punched` içindeki bir izin günü hiçbir sayaca girmez. Hak ve kademe tüketmez, sonraki günlerin kademesini de
       itmez. Kayıt canlı kalır ve günlerde *"punched"* işareti taşır. Kaynak günü her sayaçta sayardı; Tappa bunu bilerek yapmaz.
     - **Kümenin kapsamı** (ikinci tur O1): kişinin **sayılan dönemin tamamındaki** punch'lı günleri. Yıllık ve hastalık için takvim
       yılı, doğum için dönem. Yalnız yazılan haftanın günleri değildir.
       - **İki bağlamda da aynıdır:** planlama (Shifts rozeti, LL-12'nin yıllık planlama sınırı; M17-17, M17-23) ve gerçek taraf (kart
         sayacı, Work Hours; M17-22, M17-25, M17-35).
       - Gerekçe: yıllık sayaç tektir (seçim 5). Geçmiş bir haftanın onaylanmamış planlı etiketi de punch'lı olabilir. Bağlamlardan biri
         onu düşüp öteki düşmeseydi iki ekran iki sayı gösterirdi.
       - Okuma M17-22'nin `read.go`'sundadır: kişi × dönem, `transactions_tenant_employee_occurred_idx`.
3. **Kademeler türetilir, saklanmaz** (HR-REF §3.2.3, §3.4/2–4; LL-03, LL-09, LL-10).
   - Dönemin bütün işaretli günleri tarih sırasıyla dizilir ve tekilleştirilir; kademe her okumada yeniden hesaplanır. Geriye tarihli
     bir gün ya da iptal sonraki günlerin kademesini kaydırır. Sayım görüntü penceresine kırpılmaz; dönemin bütün kayıtları girer.
   - Sonuç `Usage{FullUsed, HalfUsed, NextTier, Blocked, PeriodStart, PeriodEnd}`'dir (kaynağın kullanım sorgusunun alanları,
     HR-REF §3.2.3).
   - **`Blocked` ≠ `NextTier == none`** (LL-09, LG-05 (c)). `Blocked`, *"bu günleri eklemek herhangi bir ücretli kademenin dışına düşen gün
     sayısını artırır mı"* sorusudur. Kendisi tam ücretli kademeye düşen geriye tarihli bir gün, daha sonraki bir günü limitin dışına
     itebilir; o zaman da blokludur. Zaten işaretli bir gün yeniden sorulursa iki kez sayılmaz (LL-10). Arayüz ve sunucu `Blocked`'a
     bakar; yarım ücretli kademeye düşmek serbesttir (LG-04).
4. **Dönem ve kademe koddan gelir.**
   - **Hastalık: takvim yılı.** Yılın işaretli günleri tarih sırasıyla sayılır: ilk `full` gün (varsayılan 15) tam ücretli, sonraki `half`
     gün (varsayılan 36) yarım ücretli, kalanı `none`. Her 1 Ocak'ta sıfırlanır, hastalık sürse de (LL-01, LL-02, LL-04).
   - **Hastalığın içindeki dinlenme günü — Q93 (a), kullanıcı kararı 2026-12-21.** İşaretlenen her hastalık günü kademe sayar (gün kümesi modeli); plan
     okunmaz, sayacın planlı günler girdisi yoktur. LL-01…11 bu kuralla yazılmıştır. Yönetici bir dinlenme gününü saydırmak istemiyorsa
     onu işaretlemez.
   - **Doğum: dönem.**
     - Bir dönemi o dönemin ilk işaretli günü açar.
     - Tam ücretli kademe günlerle değil, **takvim günleriyle** ölçülür: ilk günden başlayarak `full` takvim günü (varsayılan 98). Yalnız
       iş günlerini işaretlemek dönemi uzatmaz (LL-05, LL-06).
     - Dönem sonu ile ilk günün bir yıl sonrası arasında işaretlenen günler `none`'dır. İlk günün bir yıl sonrası ya da daha sonrası yeni
       bir dönem açar (LL-07).
     - Dönemin ilk gününden önceye tarihli bir doğum günü dönemin başını kaydırırdı; bu yüzden blokludur (LL-11 (f)).
     - Dönemler kayıtlardan zincirlenir; hiçbir yerde saklanmaz (HR-REF §3.1.7, §3.2.3).
   - **Kart seçimi: 29 Şubat'ta başlayan bir dönem, sonraki yılın 1 Mart'ında yenilenir.** Kaynak bu durumu yazmıyor. Seçim
     `time.Date`'in normalleştirmesiyle aynı sonucu verir ve bir test vakasıyla sabitlenir.
   - Doğumun `half` değeri 0'dır; ayar ekranı onu düzenlenebilir gösterir ama yarım kademesiz bir dönem de geçerlidir.
   - Dönemin sonu kademe sayımının sınırıdır ve rozetin *"→ DD/MM"*'sidir (seçim 7).
5. **Yıllık hak** (HR-REF §1.1.8, §1.2.9; Q77 (a)).
   - **Hak:** istihdam tipi `full_time` ise kişinin tarihli hakkı. Hak, yılın 31 Aralık'ında `workweek.Resolve` ile çözülür (en geç
     başlayan satır; yumuşak silinmiş satırlar çözüme girmez). Satır yoksa hak işletmenin `annual_default_days`'idir.
   - `full_time` değilse (part-time, probation, boş) hak **0**'dır.
   - **Oranlama yoktur** (Q77 (a)). Yıl ortasında işe girene de yılın bütün hakkı verilir; yıl ortasında değişen hak yılın tamamına
     uygulanır.
   - **Tek sayaç.** Değer, kişinin yıl içindeki **farklı** canlı yıllık izin günlerinin sayısıdır: planlı + bekleyen + onaylı. Aynı gün
     iki kez sayılmaz. `Punched` günleri düşülür (seçim 2; Q92 (a)). Kural `used + new ≤ allowance`'tır; yeniden işaretlenen gün sayaca yeniden eklenmez.
   - Kaynağın iki sayacı (Shifts'te planlı + onaylı, Work Hours'ta submitted + approved; HR-REF §2.6, §3.3.6) Tappa'da tektir. Bu tek
     modelin sonucudur (Ç4): plan etiketi zaten bir izin kaydıdır. M17-17 ve M17-25 rozeti aynı sayıyı gösterir; ipucu metni *"planned or
     used"*dır.
   - **Kayıt başlangıç yılına aittir.** Yıl sınırını aşan bir kayıt (Work Hours kökenli aralık) yıllık sayaçta başlangıç yılında sayılır.
     Hastalık kademesinin günleri ise her gün kendi yılında sayılır (seçim 4).
     - Gerekçe: kaynağın yıllık sorgusu başlangıç tarihine bakar (HR-REF §3.2.1).
     - Bedel: 31 Aralık – 2 Ocak yıllık kaydının üç günü de ilk yılın hakkından düşer. Panel tek günlük kayıt yazdığı için bu yalnız
       API ve testlerde oluşur.
6. **Kapı** (`Gate`; HR-REF §2.6'nın tablosu, §3.3.2, §3.3.4).
   - Bir kişi, bir gün ve bir bağlam için altı kodun her birine `{Enabled, Reason}` döndürür.
   - **Gerekçe önceliği** (ilk uyan kazanır; kaynak sırası, §3.3.2):
     1. hafta kilitli (Work Hours; M17-31 bağlar, o güne dek hep yanlış);
     2. günün punch'ı var (yalnız gerçek taraf; Shifts'te yok);
     3. tip işletmede kapalı;
     4. istihdam tipi kapısı;
     5. limit ya da üst sınır.
   - **İstihdam tipi kapısı.**
     - Tam zamanlı: Weekly Off, Annual, Unpaid, Sick ve Maternity; Day Off yok.
     - Tam zamanlı değil (part-time, probation): yalnız Day Off. Sick ve Maternity de kapalıdır; kaynağın tablosu budur (HR-REF §2.6).
     - **Boş istihdam tipi:** altı kodun hepsi kapalı, kendi gerekçesiyle (*"Set the employment type on the employee card first."*). Kaynak
       tanımsız tipi tam zamanlı değil diye okur; Tappa'da tip M17-05'ten beri boş olabilir. Day Off'u açmak ilk sayfa ziyaretinde
       yanlış bir sınıf verirdi.
   - **Haftalık izin üst sınırı** (`weekly_off_cap`, varsayılan 2): kişinin o ISO haftasındaki Weekly Off günleri **bütün birimler
     üzerinden** sayılır (kaynakta da birimden bağımsızdır, HR-REF §2.6).
   - **Ücretsiz izin**, yıllık hak bittiğinde (`used ≥ allowance`) ya da hastalık veya doğum limiti blokluyken açılır (HR-REF §2.6).
     Yalnız tam zamanlıda.
   - **Günün etkin etiketi hiçbir zaman kapalı gösterilmez**, böylece kaldırılabilir (HR-REF §3.3.2). Kapı kaldırmayı engellemez; boş
     istihdam tipinde de etkin etiket kaldırılabilir (adlandırılmış: kaldırma bir yazmadır, kapı yeni bir işareti sorar).
   - Kapının iki bağlamı vardır (`Planning` | `Actual`). İkisi aynı kuralı çağırır, değişen yalnız seçim 2'nin süzgeci ve öncelik 1–2'dir.
7. **Rozetler** (HR-REF §3.3.1; PAGES §A.7.1, §B.8.4; LG-06). Rozetler yalnız tam zamanlı kişide çizilir.
   - **Yıllık:** metin `used/allowance`. Ton: `remaining ≤ 0` kırmızı, `remaining ≤ badge_amber_days` (varsayılan 3) kehribar, değilse
     nötr.
   - **Hastalık:** metin `used/(full+half)`; ipucu tam ve yarım ücretli kullanımı ayrı söyler. Ton `NextTier`'den: `full` nötr, `half`
     kehribar, `none` ya da `Blocked` kırmızı. Gün yarım ücretli kademedeyse kehribar *"half pay"* uyarısı çizilir; `full`'da
     çizilmez.
   - **Doğum:** dönemden önce rozet yok; dönem açıkken *"→ DD/MM"* (dönem sonu); blokluyken *"Used"*.
   - Paket metni değil, **değeri ve tonu** döndürür. Metni ve rengi şablon basar: ton paletin saffron'u ve tomato'sudur, etiketin
     kendi rozeti M17-16'nın istisnasındaki çifttir. Yeni renk yoktur (M17-25).
8. **Malta ön ayarı bir Go sabitidir** (M17-20 seçim 9).
   - Altı tip: hepsi açık, hiçbiri onay istemez (kaynağın varsayılanı, HR-REF §3.1.1). Şube yöneticisinin kredi veren izni yine `pending` doğar (Q90 (b), M17-22). Hastalık 15
     tam + 36 yarım ücretli gün, doğum 98 + 0.
   - Ayarlar: bölen 6, haftalık izin üst sınırı 2, yıllık varsayılan 14 gün, kehribar eşiği 3, tatil kredisi açık (Q69 (a)).
   - `MaltaHolidays(year)` yılın tatillerini döndürür: ad, tür, `paid=true`. On dört tarihtir; Kutsal Cuma (Good Friday) Paskalya'dan
     hesaplanır. Algoritma Gauss/Meeus'un Gregoryen biçimidir, tamsayıyla; vakalar 2026-04-03 ve 2027-03-26.
   - Türler görüntü içindir:
     - ulusal: 31 Mart, 7 Haziran, 8 Eylül, 21 Eylül, 13 Aralık;
     - resmi: 1 Ocak, 1 Mayıs;
     - kalanı dinî: 10 Şubat, 19 Mart, Kutsal Cuma, 29 Haziran, 15 Ağustos, 8 Aralık, 25 Aralık.
   - Adlar İngilizcedir ve kaynaktaki metin kopyalanmaz. Yıl aralığı 2000–2100'dür (M17-24'ün sınırı).
   - Bir test her sabiti değeriyle sabitler; değiştirmek bir ürün kararıdır.

**Kapsam.**
- `internal/domain/leaverules/`:
  - `codes.go`: kapalı altı kod, `ClassOf`, `Annual`, limit dönemi;
  - `tiers.go`: kademeler, `Usage`, `Blocked`;
  - `annual.go`: hak ve tek sayaç;
  - `gate.go`: kapı ve gerekçe öncelikleri;
  - `badge.go`: değer ve ton;
  - `preset.go`: Malta ön ayarı ve `MaltaHolidays`;
  - her biri için tablo bazlı test, `deps_test.go`, `nofloat_test.go`.
- Ayarların Go türü (`Settings`) ve tip satırının türü (`TypeConfig`) buradadır. M17-20'nin satırları onlara okunur; satır yoksa ön
  ayar döner.
- **Bölen** burada değildir: `workweek.Contract.LeaveDayMinutes(divisor)` zaten parametre alır (M17-09). Ayar M17-24'te yazılır,
  M17-23 grid'e bağlar.

**Dokunulan dosyalar ve tablolar.** `internal/domain/leaverules/` (yeni). DB yok.

**Kabul kriterleri.**
- LG-01…06 ve LL-01…11 tablo bazlı testin satırlarıdır; satır adı vaka kimliğini taşır (*Kabul testleri eşlemesi*).
  - LL-09 (geriye tarihli tam ücretli gün yine bloklu) ve LL-10 (işaretli gün iki kez sayılmaz) ayrı satırlardır; LG-05 (c) kapıda
    aynı kuralı ölçer.
  - Görüntü penceresine kırpmayan sayım bir vakayla ölçülür: pencere dışındaki gün kademeyi değiştirir (LL-11 (a), (b)).
- Doğum dönemi: LL-05, LL-06, LL-07 ve LL-11 (c)–(f); ek kart vakası 29 Şubat → 1 Mart.
- Yıllık:
  - tam zamanlı + tarihli hak (yıl ortasında değişen hak, 31 Aralık'taki değer);
  - tam zamanlı + hak satırı yok → işletme varsayılanı;
  - part-time, probation ve boş tip → 0;
  - oranlama yok: Temmuz'da işe giren tam zamanlı tam hakkı alır (Q77 (a));
  - aynı gün iki kez sayılmaz;
  - yıl sınırını aşan kayıt başlangıç yılında sayılır.
- Kapı:
  - her istihdam tipi × altı kod (boş tip dahil);
  - gerekçe önceliği: aynı günde iki gerekçe varken yalnız yüksek öncelikli olan döner;
  - etkin etiket kapalı gösterilmez;
  - haftalık üst sınır başka birimin Weekly Off'unu sayar;
  - ücretsiz iznin iki açılış koşulu ayrı ayrı.
- Rozet: yıllığın üç ton sınırı (`remaining` = eşik + 1, eşik, 0); hastalığın üç tonu ve yarım ücret uyarısı (LG-06); doğumun üç
  biçimi; tam zamanlı olmayanda rozet yok.
- Ön ayar: her değer sabit; `MaltaHolidays(2026)` ve `(2027)` on dört tarihi ve Kutsal Cuma'yı veriyor; 2000 ve 2100 sınırları.
- **Q92 (a) vakaları** (kullanıcı kararı 2026-12-21):
  - Bir hastalık günü ve aynı günün punch'ı: `FullUsed` bir eksik ve sonraki gün bir kademe geri.
  - Bir yıllık gün ve aynı günün punch'ı: `used` bir eksik.
  - Bekleyen `flag`'li gün `Punched` değildir (küme okuyucunundur; paket verilen kümeyi kullanır).
- **Q93 (a) vakası** (kullanıcı kararı 2026-12-21): plansız bir Pazar'ın hastalık işareti sayılır ve sonraki günleri bir kademe iter.
- `go list -deps` yalnız stdlib + `workweek`; float taraması pozitif kontrollü; kapsam %90+.

**D testleri.** LG-01…06, LL-01…11.

**Tuzaklar.**
- **İki sayaç yazmak.** Kaynağın Shifts ve Work Hours sayaçları farklıdır (HR-REF §3.3.6). Tappa'da yıllık sayaç tektir; kademe ve
  limit sayaçlarının iki süzgeci vardır (seçim 2). İkisini karıştıran bir test LL-14'ü yanlış geçirir.
- **Kaynağın istemci kopyası.** PAGES §A.7.1'in istemci hesabı ile HR-REF §3.2.3'ün sunucu hesabı farklı yerlerde kırpar. Tappa'nın tek
  yazarı sunucudur; vakalar sunucunun beklenen değerleriyle yazılır.
- **`time.Time` değil `workweek.Date`.** Gün aritmetiği `Date` ile yapılır; saat dilimi bu paketin dışındadır.

> **Kart düzeltmesi (2026-12-21, yapıcı)**
> - **Kapı iki adımdır.** `Gate(Facts)` saf karardır; `FactsFor(Input)` olguları kayıtlardan, `Punched`'tan, haktan, tip satırlarından ve
>   ayarlardan türetir. LG-01…06 `Facts`'i doğrudan verir (vakalar kullanım durumu olarak yazılmıştır); `FactsFor` uçtan uca ayrı
>   vakalarla sınanır. `DayPunched` (öncelik 2) M17-22'nin 409 kümesidir, `Punched` ise M17-27'nin sayılabilir kümesi; ikisi ayrı girdidir.
> - **Gerekçe bir anahtardır, cümle değil** (`Reason`, `String()` sabit anahtar verir). Boş istihdam tipinin cümlesi dahil bütün
>   metinler ekranın ve yazma yolunun işidir (M17-17, M17-22, M17-25); kaynak metni kopyalanmaz.
> - **`Usage` iki alan fazladır:** `Code` ve `NoneUsed`. Doğum rozetinin *"dönemden önce rozet yok"* kuralı, günün döneminde işaretli
>   gün olup olmadığını `FullUsed + HalfUsed + NoneUsed`'dan okur.
> - **Doğumun *"Used"* rozeti kırmızıdır** (kart tonu söylemiyor; `Blocked` ile hastalığın kırmızısı aynı anlamdadır).
> - **Sorulan gün `Punched`'tan düşülmez.** Q92 (a) var olan kayıtların sayımıdır. Punch'lı bir güne yeni izin gerçek tarafta öncelik 2
>   ile kapalıdır ve M17-22'de 409'dur; planlamada plan kilidi geçmiş haftayı kapatır.
> - **Çok günlü sorular için iki ek fonksiyon** (M17-23'ün *"Apply to these days"*'i): `Blocks(code, limit, marked, adding)` ve
>   `WeeklyOffsFit(side, records, adding, cap)`; yıllık için `AnnualUsage.Fits(adding)`.
> - **Commit kapsamı** kullanıcının brief'iyle `feat(leave): derive the leave rules`'dur (kartın önerisi `feat(leaverules): …` idi).

## M17-22 — İzin yazma yolu

- **Bağımlılık:** M17-20 (şema), M17-21 (kurallar), M17-04 (kapsam kapısı ve görünüm), M17-08 (`ResolveUnits`; görünümün iki süzgeçsiz birim sorgusu bu kartta doğar, M17-20 görünüm tanımı), M17-49 (bağlı yönetici),
  Q90 (b) (doğuş durumu; cevaplandı 2026-12-21). **Q92 (a)** (seçim 8) ve **Q93 (a)** (seçim 9), kullanıcı kararı 2026-12-21: ikisi de
  kapının girdisidir, kural M17-21'dedir.
- **Kırmızı çizgi:** §4.3 (izin kaydı append-only; `transactions`'a yazılmaz ve dokunulmaz), §4.5 (kapsam sorgunun içinde), §4.6
  (tap yolu izin kilidini beklemez), §7 (log kuralı, M17-20).
- **Araç:** — · **Mercek: iki**
- **Commit:** `feat(leave): mark, confirm, decide and cancel leave in one model`

**Amaç.** Tek modelin yazma yolunu kurmak: gerçek izni işaretleme, planlı etiketi onaylama, bekleyen kaydı onaylama ya da reddetme
(tekil ve toplu), iptal. Kaynağın oluşturma kuralları (HR-REF §3.2.4), yaşam döngüsü (§3.2.5), kapıların sunucuda zorlanması (§3.2.4'ün
notu, §3.4/11) ve şube yalıtımı (§3.3.7) burada uygulanır. Plan tarafının yazması (etiket kolu) M17-23'tedir ve bu kartın okuyucularını
ve kapılarını paylaşır.

**Kart seçimleri.**
1. **Dört işlem, bir paket** (`internal/domain/leave`).
   - `Mark`: Work Hours kökenli yeni kayıt. Domain bir aralık alır (en çok 366 gün); panel tek gün gönderir (HR-REF §3.3.1).
   - `Confirm`: planlı etiketi gerçek izne çevirir. Geçiş `approved` ya da `submitted`'dır (seçim 7). Kayıt aynı kalır; plan ile gerçek
     arasında ikinci bir kayıt doğmaz (Ç4).
   - `Decide`: bekleyen kayıtlara onay ya da ret; tekil ve toplu.
   - `Cancel`: planlı, bekleyen ya da onaylı kaydın iptali. Kaynağın *"Remove"*'udur.
   - Düzenleme yoktur: iptal + yeni kayıt (M17-20 seçim 2).
   - **Kayıt araması tektir** (`lookup`; Confirm, Cancel ve Decide kullanır). Kayıt id ile RLS altında, kilitsiz okunur. Sonra M17-20'nin
     *"bir kaydın görünümü"* tanımı uygulanır: kişinin birim satırları bir kez okunur, her günün Pazartesi ev birimi bellekte çözülür ve
     `Decide`'a sorulur. Var olmayan ve
     görünüm dışı kayıt aynı 404'ü alır (üçüncü göz Y1).
2. **`Mark`'ın sırası bir ifşa kuralıdır** (M17-14'ün kuralı: kişiyi bilmeyi gerektirmeyen ret önce).
   1. **Sınır:** kod kapalı altıdan biri; tarihler geçerli ve `isfinite`; aralık ≤ 366 gün. Dışı 400.
   2. **`Actor.Mark`** işlemin ilk ifadesidir (aktör kemeri onu ister). Sonra kişinin izin kilidi (`'leave:'` ad alanı), sonra
      sunucunun saati. M17-31 gelince birim kilidi `Actor.Mark`'tan da önce, ilk ifade olur (Faz D devir notu).
   3. **İşletmenin tip satırı:** tip kapalıysa 400 (*"This leave type is turned off."*, HR-REF §3.3.1). Satır yoksa ön ayar okunur ve
      materialiser aynı işlemde, sabit sırayla yazar (M17-20 seçim 9).
   4. **Kişi** (M17-14'ün cevapları).
      - `ActEmployeeRead` ile okunamayan kişi (profil lokasyonu kapsam dışında) için var olmayan, arşivli ve istihdam dışı kişi aynı,
        tek ve tarihsiz 404'tür.
      - Okunabilen kişide arşivli kişi 409 alır (*"This person is archived."*). İstihdam dışı bir gün de 409'dur ve tarihi söyler, çünkü
        okuyan tarihi zaten görebilir.
      - Go'daki okuma kilitsizdir: düz bir SELECT, `FOR …` yok (üçüncü göz D4). DB kemerleri (M17-20 seçim 6, 11) ise kişinin satırını
        `FOR SHARE` okur ve commit'e dek tutar (dördüncü tur O3).
        - Bu yüzden süren bir `Mark`'ın kişisinde aktivasyonun `UPDATE employees`'i commit'i bekler. Adlandırılmış bedel M17-20'nin
          Kilit ölçümündedir.
        - Dokunuş beklemez: `employees`'e yalnız FK'nin `FOR KEY SHARE`'iyle dokunur ve `UPDATE employees` yazmaz.
   5. **Günlerin görünümü.** Yeni kaydın görünümü M17-20'nin tanımıdır: aralığın her günü için `ActLeaveMark`, o günün Pazartesi ev
      birimine karşı. Herhangi bir gün dışarıdaysa 403, tek ve tarihsiz cümleyle: *"You can't record leave for this person on these
      dates."* Kart birim geçmişini maskeli gösterir (M17-06); cevap maskeyi delmez.
   6. **ADR 0037:** bağlı yöneticinin kendi satırı reddedilir (*"You can't record your own leave."*). Sahip geçer ve `self_decided`
      damgası audit `detail`'ine yazılır. DB kemeri aynı kuralı tutar (M17-20 seçim 6).
   7. **Günün punch'ı varsa 409** (HR-REF §3.2.4, §3.4/11, §3.4/18; *"This day has punches, so it can't be marked as leave."*).
      - **Sayılan satırlar** (üçüncü göz O4):
        - verdict `ok`;
        - verdict `flag`, bekleyen ya da onaylı;
        - `practice` olmayan;
        - her kanal, manuel ve holding dokunuşu dahil.
      - **Sayılmayanlar:**
        - reddedilmiş `flag` (`transaction_reviews.outcome = 'rejected'`): yönetici onu saymamaya karar vermiştir; o güne izin
          girilebilmelidir;
        - `reject` ve `ignored`;
        - M17-29'un iptal ettiği punch (Faz D devir notu).
      - **M17-27'nin sayılabilir kümesinden farkı:** bekleyen `flag` burada sayılır, orada sayılmaz. Bekleyen bir dokunuş onaylanabilir;
        o güne izin yazmak Q70'in durumunu bilerek doğururdu. Q92 (a)'nın `Punched` kümesi ise M17-27'ninkidir (M17-21 seçim 2): kredi ve
        hak yalnız sayılan çalışmayla değişir.
      - **Günün belirlenmesi:** `business_day_start` doluysa onun tarihi, değilse `occurred_at`'in işletme dilimindeki tarihi.
      - **Adlandırılmış bedel** (üçüncü göz O2). Sorgu kişinin **bütün** punch'larını okur, okuyanın görünümü dışındaki şubelerdeki ve
        holding eş mekânındaki punch'lar dahil. 409 böylece *"bu kişinin bu gün bir yerde punch'ı var"* bilgisini verir.
        - Daraltılmadı: görünür punch'larla sınırlamak, kişinin başka şubede çalıştığı güne izin yazdırır ve Q70'in durumunu bilerek
          doğururdu.
        - Sızan bilgi asgaridir: kişi okuyanın tam görünümündedir (adım 5) ve kendi personelidir. Cevap lokasyon, saat, tenant ya da sayı
          taşımaz. Faz D'nin ev birimi grid'i (M17-34) aynı günü *"elsewhere"* kutusuyla zaten gösterir.
        - Test: 409'un gövdesi punch kapsam içinde, kapsam dışında ya da holding eş mekânında olduğunda bayt bayt aynı.
      - Okuma dokunuşun kişi kilidini **almaz**. Kontrol ile commit arasına bir dokunuş girebilir; bu Q70'in durumudur (seçim 8) ve
        kayıt yine yazılır (§4.6).
   8. **Çakışma:** kişinin aralıkla örtüşen herhangi bir canlı kaydı varsa 409 (HR-REF §3.2.4 madde 8). Planlı etiket de canlı kayıttır.
      - **Cümle örtüşen kaydı tipiyle yalnız o kayıt okuyanın görünümündeyse adlandırır** (ikinci tur D2):
        *"This day already has {label}: confirm or remove it first."*
      - Değilse tipsiz bir cümle döner: *"This day already has leave recorded: it has to be removed first."*
      - Adım 5 yalnız **yeni** kaydın günlerini görünümde ister. Örtüşen kayıt bir aralık olabilir (Work Hours kökenli) ve öteki günleri
        okuyanın görünümü dışında kalabilir. Görünüm, M17-20'nin tanımıyla örtüşen kaydın bütün günlerine bakar. Cümle loglanmaz.
   9. **Kapılar** (M17-21 `Gate`, `Actual` bağlamı): istihdam tipi, haftalık izin üst sınırı, yıllık tek sayaç, hastalık ve doğum limiti
      (gerçek taraf: bekleyen + onaylı), ücretsiz iznin açılma koşulu. `Punched` kümesi Q92 (a)'ya göre (M17-21 seçim 2). Ret 400'dür;
      cümleler kaynağın anlamını kendi sözcüklerimizle söyler, kaynak metni kopyalanmaz.
   10. **Yazma:** kayıt, doğuş geçişi (seçim 7) ve `audit_log`; hepsi tek işlemde.
3. **`Confirm`'un sırası** (üçüncü göz O3; aynı ifşa kuralı).
   1. **Sınır:** id bir uuid. Dışı 400.
   2. **`Actor.Mark`.**
   3. **Arama** (seçim 1): kayıt yoksa ya da görünümde değilse 404. Görünüm `ActLeaveMark` ile sorulur.
   4. **İzin kilidi** (kişi kayıttan bilinir), sonra sunucunun saati. Kayıt kilit altında yeniden okunur ve hâlâ canlı ve planlı
      olmalıdır: doğuşu `planned`, geçişi yok. Değilse 409 (*"This day label was already confirmed or removed."*). Durum ancak görünümdeki
      okuyana söylenir.
   5. **Tip açık mı:** kapalıysa 400. Tip kaydın tipidir, bu yüzden arama ondan önce gelir.
   6. **Kişi:** arşivli 409; istihdam dışı gün 409 ve tarihli. Kayıt görünümde olduğu için okuyan kişiyi bilir; M17-14'ün *"okuyabildiği
      kişiye tarih söylenir"* kuralı.
   7. **ADR 0037:** bağlı yöneticinin kendi planlı etiketini onaylaması reddedilir; sahip `self_decided`.
   8. **Günün punch'ı** (adım 2.7'nin kümesi ve bedeli).
   9. **Çakışma, kaydın kendisi hariç:** aynı günde başka bir canlı kayıt varsa 409. Bir günde tek canlı kayıt kuralıyla bu ancak kemeri
      atlayan bir yazarla oluşur; kontrol yine yazılır.
   10. **Kapılar** (`Actual` bağlamı).
       - Kaydın günü yıllık tek sayaçta zaten sayılıdır (planlı), bu yüzden yıllık kapı onu yeni gün diye **ikinci kez saymaz**.
       - Hastalık ve doğum limitinin gerçek tarafı planlıyı saymaz. Bu yüzden onay, günü gerçek tarafa **yeni** gün olarak ekler ve limit
         ona göre sınanır.
   11. **Yazma:** doğuş durumu kuralıyla (seçim 7) `approved` ya da `submitted` geçişi ve `audit_log` (`leave.confirmed`).
4. **`Decide`** (yalnız `ActLeaveDecide`, yani sahip ve merkez; HR-REF §3.2.5).
   - Tekil ya da toplu; partide en çok 100 id. Sınırdaki doğrulamalar: tekrar eden id, boş parti, ret için gerekçe (1–1000). Dışı 400.
   - Her id seçim 1'in aramasından geçer. **Var olmayan ya da görünüm dışındaki bir id bütün partiyi düşürür**; cevap tek ve aynıdır
     (404). Böylece parti, bir id'nin var olup olmadığının ya da başka bir şubede olup olmadığının kâhini olamaz.
     - Kaynağın *"kapsam ihlali bütün partiyi düşürür"* kuralı budur (HR-REF §3.2.5); *"yok"* da aynı sınıfa alınır.
     - `ActLeaveDecide` bugün yalnız `all` kipine açıktır ve kapsam ihlali oluşmaz. Kural yine yazılır ve testlidir, çünkü matris
       değişirse bir sızıntı olurdu.
   - Görünür kayıtların her biri kendi savepoint'inde denenir: kısmi başarı serbesttir (`succeeded[]`, `failed[{id, reason}]`).
     - Kapalı başarısızlık sınıfları:
       - `not_pending`;
       - `own_row` (ADR 0037);
       - `written_by_you` (aşağıda);
       - `limit`: onay limiti aşarsa; kademeler yeniden okunur;
       - `employment`: kişi artık istihdam dışı.
     - Kilitler kişi sırasıyla alınır (uuid bayt sırası), id sırasıyla değil; böylece iki toplu karar kilitlenmez.
   - **Kaydı yazan ona karar veremez** (Q90 (b)'nin parçası, kullanıcı onaylı 2026-12-21; manuel `flag`'in kuralı, M17-50 ve Q83).
     *Yazan*, kaydı `pending`'e koyan aktördür (dördüncü tur O1): `pending` doğan kayıtta doğuşun `created_by`'ı, değilse `submitted`
     geçişinin aktörü. Planlı etiketi yalnız planlayan yazan değildir (planlı etiket brüttür, karar değildir).
     - İşletmede ona karar verebilecek başka bir sahip ya da kipi `all` olan yönetici yoksa sahip `self_reviewed_own_entry` damgasıyla
       karar verir. Küme karar vereni ve kaydın yazanını dışlar; bağlı login de sayılmaz (M17-20 seçim 11, satır 3).
     - **DB kemerleri** (M17-20 seçim 11): `leave_decision_needs_head_office`, `leave_decision_needs_active_decider`,
       `leave_decision_four_eyes`; Go'nun `Mark`'ı için `leave_approval_needs_head_office`. `leaveRefusal` kısıt adını sentinel'e
       (`written_by_you`, …) ve kemer tablosundaki cümleye eşler. Go kapısı doğru çalıştığında kemer hiç ateşlenmez; kabul kriterleri onu
       Go'yu atlayarak ölçer.
     - **Kuralın ısırdığı yer** (üçüncü göz D1). Şubenin yazdığı bekleyen kayıtta kural zaten matristen gelir: şube yöneticisinin
       `ActLeaveDecide`'ı yoktur. Kural, bekleyen kaydı **merkezin ya da sahibin** yazdığı yerde iş görür. Bu, tipin `requires_approval`'ı
       açıkken olur (M17-24 ekranı açar): o zaman yazan merkez yöneticisi kendi kaydını onaylayamaz, dört göz gerekir.
5. **`Cancel`** (`ActLeaveMark`; HR-REF §3.2.5, §3.3.7).
   - Sıra: sınır → `Actor.Mark` → arama (seçim 1; görünüm dışı 404) → izin kilidi ve kilit altında yeniden okuma (kayıt canlı mı) →
     ADR 0037.
   - Punch, çakışma, kapı ve istihdam kontrolü yoktur. Ayrılmış bir kişinin onaylı izni de iptal edilebilir.
   - Planlı etiketin iptali plan tarafından da yapılır (M17-23). İki yolun geçişi aynıdır; plan yolunun geçişi `plan_entry_id` taşır.
   - Onaylı gerçek iznin iptali kredisini kaldırır. Faz D'de kilitli haftada reddedilir (HR-REF §3.2.10, §3.4/16; M17-31).
6. **Kademe ve sayaç yeniden okuması kilit altındadır.** Kapılar kişinin izin kilidi alındıktan sonra, aynı işlemin okumasıyla hesaplanır.
   İki eşzamanlı `Mark` aynı limiti birlikte aşamaz. İki yazma da aynı kilidi aldığı için geriye tarihli bir günün sonrakileri itmesi de
   ölçülür (LL-09'un sunucu karşılığı).
7. **Doğuş durumu `BirthStatus(actor, type)`'tır** (Q90 (b), kullanıcı kararı 2026-12-21).
   - **Kredi veren tipler** (`annual`, `sick`, `maternity`, `unpaid`):
     - şube yöneticisinin gerçek izni (`Mark`) ve planlı etiket onayı (`Confirm`) `pending` doğar ve merkez karar verir;
     - sahip ve merkez yazdığında tipin `requires_approval`'ı geçerlidir. Ön ayarda kapalıdır, yani `approved`.
   - **Dinlenme tipleri** (`weekly_off`, `day_off`): herkes için tipin `requires_approval`'ı geçerlidir; ön ayarda `approved`.
   - Planlı etiket (M17-23) her durumda `planned` doğar; Q90 onu etkilemez.
   - Bekleyen kayıt kredi vermez (Ç4) ve gerçek tarafın limit sayacında sayılır (M17-21 seçim 2).
   - Fonksiyon saftır; aktörün rolü ve kipi `Actor`'dan gelir. Tablo testi: rol × kip × tip × işlem.
8. **Q70: sonradan gelen punch kaydı silmez** (kullanıcı kararı, 2026-12-21).
   - İzinli güne gelen dokunuş sıradan bir dokunuştur; tap yolu izin tablolarını okumaz ve izin kilidini almaz (§4.6).
   - İzin kaydı da kalır, ta ki bir yönetici izni iptal edene ya da punch'ı düzeltene dek.
   - **Q92 (a), kullanıcı kararı 2026-12-21:** punch'lı izin günü hak ve kademe tüketmez (M17-21 seçim 2) ve kredi vermez (M17-38). Sayaçlar M17-21'den
     okunur; bu kartın payı kapıların `Punched` girdisidir: kapı okumaya kişinin **sayılan dönemin tamamındaki** (yıl ya da doğum
     dönemi) sayılabilir punch günlerini ekler. Kabul kriterlerinde *"Q92 (a)"* satırı vardır.
   - Work Hours grid'inde punch izni geçer ve gün bir inceleme uyarısı taşır (M17-27, M17-34; Faz D devir notu).
   - Bir DB testi, izinli güne gelen dokunuşun izin kilidi tutulurken beklemeden commit ettiğini ölçer.
9. **Hastalığın içindeki dinlenme günü: Q93 (a), kullanıcı kararı 2026-12-21.** Kural M17-21'dedir (seçim 4): işaretli her hastalık günü kademe sayar. Bu kart
   kapıya planlı günler kümesi vermez; plan okunmaz.
10. **Kilit sırası.** M17-31 gelince sıra birim kilidi → `'shift-plan:'` → `'leave:'`'tir. Faz C'de birim kilidi yoktur.
    - Birden çok kişiye yazan işlemler (toplu karar; M17-15'in kopyala ve şablonu) önce bütün `'shift-plan:'` anahtarlarını, sonra bütün
      `'leave:'` anahtarlarını kişi uuid'inin bayt sırasıyla alır.
    - Tap'in hiçbir kilidi bu iki ad alanında değildir. Hiçbir izin yazması dokunuşun kişi kilidini, `tags`'i ya da feed sayaçlarını
      almaz.
11. **Audit ve log** (M17-20'nin kişisel veri kararı).
    - `audit_log` eylemleri: `leave.marked`, `leave.confirmed`, `leave.approved`, `leave.rejected`, `leave.cancelled`.
    - `detail` yalnız kayıt kimliğini, kişi kimliğini, geçişi, kökeni ve gerekiyorsa `self_decided` ya da `self_reviewed_own_entry`'yi
      taşır. **Tipi ve gerekçeyi taşımaz.**
    - Hatalar sentinel değerlerdir (`ErrPunchesOnDay`, `ErrOverlap`, `ErrGate{Reason}`, …) ve girdiyi yankılamaz. Kullanıcı cümlesi tipi
      adlandırabilir (M17-20'nin log kuralı); handler o cümleyi loglamaz, yalnız sentinel'in sınıfını yazar.
12. **İK ayarlarının okuyucusu bu kartta doğar** (üçüncü göz D8).
    - `leave/settings.go`: tip satırları ve `hr_settings`; satır yoksa ön ayar. Materialiser de buradadır.
    - M17-23 böleni ondan okur. M17-24 yazarları ve ekranı ekler, okuyucuyu değiştirmez.

**Kapsam.**
- `internal/domain/leave/`:
  - `leave.go`: `Mark`, `Confirm`, `Cancel`;
  - `decide.go`: tekil ve toplu karar;
  - `birth.go`: `BirthStatus`;
  - `read.go`: kişinin canlı kayıtları; yıl, dönem ve hafta pencereleri; `leaverules`'ın girdisi (Q92 (a)'nın `Punched`'ı);
  - `view.go`: *"bir kaydın görünümü"* (M17-20) ve `lookup`; bütün okuyucular buradan geçer;
  - `settings.go`: İK ayarlarının okuyucusu ve materialiser (seçim 12).
- `db/queries/leave.sql`:
  - yazarlar ve canlı okuyucular (M17-20'nin tek okuma biçimi);
  - günün punch'ı (yukarıdaki sayılan satırlar ve gün tanımı; penceresi gün ± 1 takvim günü; indeks `transactions_tenant_employee_occurred_idx`, 00005);
  - kayıt araması id ile, RLS altında ve açık `tenant_id` süzgeciyle; birim süzgeci yoktur, görünüm Go'dadır (M17-20'nin tanımı ve
    bedeli: bu sorgularda `LIMIT` yok).
- **Panel uçları** (`internal/handler/leave.go`):
  - `POST /leave` (mark), `POST /leave/{id}/confirm`, `POST /leave/{id}/cancel`: `scoped` sınıfı;
  - `POST /leave/decide` (tekil ve toplu): `head-office` sınıfı;
  - dördü de askıda reddedilir (`ProtectWriting`, ADR 0025); rota envanterine (`panelRouteScopes`) eklenir.
  - Uçların arayüzü Faz C'de yoktur. Gün modalı M17-35'tedir, bekleyen izin bloğu M17-25'tedir; uçlar handler testleriyle sınanır.
  - Yol adları yapıcının seçimidir; panel yönlendiricisinin desenine uyar.
- **Holding:** izin işletme içidir. Eş tenant'ın kişisi yazılamaz (FK). Holding dokunuşu ise işverenin kaydıdır ve günün punch'ı olarak
  sayılır.

**Dokunulan dosyalar ve tablolar.** `internal/domain/leave/` (yeni), `db/queries/leave.sql` (yeni), `internal/store/` (üretim),
`internal/handler/leave.go` (yeni), `internal/handler/scope.go` (envanter), `internal/handler/dashboard.go` (panel rotalarının bağlandığı yer; ölçüldü `043593ee`),
`cmd/tappa` (bağlama). Tablolar: M17-20'nin altısı; okuma `transactions`, `employees`, `employee_unit_assignments`.

**Kabul kriterleri.**
- **`Mark`'ın sırası.** Her adım tek başına ölçülür. Pozitif kontrolü olan testler (ifşa kuralı):
  - var olmayan kişi ile kapsam dışı profili olan kişi aynı 404'ü alıyor; aralığı sınırı aşan istek kişi okunmadan 400 alıyor;
  - kapalı tip kişi okunmadan 400 alıyor;
  - okunabilen arşivli kişi 409, istihdam dışı gün 409 ve tarihli;
  - kişisi okunabilen ama bir günün ev birimi kapsam dışında olan istek 403 alıyor ve gövde tarih taşımıyor.
- **`Confirm`'un sırası** (üçüncü göz O3):
  - var olmayan ve görünüm dışı kayıt aynı 404'ü alıyor;
  - zaten onaylanmış ya da iptal edilmiş etiket 409;
  - kaydın kendisi çakışma sayılmıyor;
  - yıllık kapı kaydın gününü ikinci kez saymıyor, hastalık limiti onu yeni gün sayıyor;
  - arşivli kişi 409.
- **Görünüm** (üçüncü göz Y1). Transferden sonra yeni şubenin yöneticisi kişinin eski şubedeki hastalık kaydını Cancel'da, Confirm'da ve
  okuyucularda göremiyor (404 ve yok); eski şubenin yöneticisi o kaydı görüyor.
- **Görünüm, ilk satırdan önce** (ikinci tur Y1).
  - Kurulum: kişinin ilk satırı X'te ve bir Pazartesi'den başlıyor; o Pazartesi'den önceki bir güne merkez bir hastalık kaydı yazıyor;
    sonra panel kişiyi Y'ye taşıyor.
  - Beklenen: Y'nin yöneticisi kaydı Cancel'da 404 ve okuyucularda yok olarak görüyor; X'in yöneticisi görüyor.
  - Pozitif kontrol: aynı kurulumda tanım profil şubesine düşseydi Y görürdü; test o ikizi bir sahte çözücüyle koşar ve kırmızı görür.
  - Bu vakada `as_of` süzgeçli bir okuma boş küme döndürür ve X'i de dışarıda bırakırdı. Görünümün süzgeçsiz okuması bunun içindir.
- **Satırsız kişi**, bütün okumayla karar verilir (dördüncü tur O2).
  - `/v1`'in yerleştirdiği, hiç birim satırı olmayan kişinin kaydı şube yöneticisine 404 ve listede yok; merkez ve sahip görüyor.
  - Şube yöneticisinin `Mark`'ı 403.
  - Pozitif kontrol: ilk satırı kaydın son Pazartesi'sinden **sonra** başlayan kişi satırsız sayılmıyor. Kayıt en erken satırına
    çözülüyor ve o birimin şube yöneticisi görüyor. `as_of` süzgeçli bir okuma bu kişiyi satırsız sayardı.
- **Tek okuma.** Bir kaydın görünümü kişinin bütün satırlarını tek sorguyla ve `as_of` süzgeci olmadan okuyor
  (`ListPersonUnitAssignments`; çok kişili okuyucuda `ListUnitAssignmentsOfPeople`).
  - Test: aralıklı bir kayıt için sorgu sayacı 1; bir grid haftası için de 1.
- **Punch** (üçüncü göz O4, O2).
  - Günün `ok`, bekleyen `flag`, onaylı `flag` ve manuel satırı 409 veriyor.
  - Reddedilmiş `flag`, `reject`, `ignored` ve `practice` vermiyor.
  - `business_day_start`'ı önceki takvim gününde olan gece çıkışı o güne sayılıyor; NULL'lı satır işletme dilimindeki takvim gününe.
  - 409'un gövdesi, punch okuyanın kapsamında, kapsam dışında ya da holding eş mekânında olduğunda bayt bayt aynı.
- **Çakışma.** Planlı etiketle, bekleyen ve onaylı kayıtla 409. Cümle örtüşen kaydı yalnız görünümdeyse adlandırıyor; günlerinin biri
  okuyanın görünümü dışında kalan bir aralık kaydında tipsiz cümle dönüyor (ikinci tur D2). Reddedilmiş ve iptal edilmiş kayıtla
  kabul.
- **Kapılar.** Her istihdam tipi; haftalık üst sınır (başka birimin Weekly Off'u sayılıyor); yıllık tek sayaç (planlı etiket sayılıyor);
  hastalık limiti (bekleyen + onaylı; planlı sayılmıyor); geriye tarihli gün (LL-09'un sunucu karşılığı); ücretsiz iznin iki koşulu.
- **Doğuş (Q90 (b)).** Tablo testi rol × kip × tip × işlem:
  - şube yöneticisinin yıllık, hastalık, doğum ve ücretsiz izni ile bunların onayı `pending`;
  - şubenin Weekly Off ve Day Off'u `approved`;
  - merkezin ve sahibin yazması tipin ayarıyla `approved`; `requires_approval` açık tipte `pending`.
- **Eşzamanlılık** (`-race`). Aynı kişiye aynı günü yazan N istekte tam olarak biri başarılı. Aynı limitin son gününü isteyen iki istekte
  tam olarak biri başarılı. İki ilk yazma, iki farklı kişi için, materialiser'da deadlock'suz.
- **Decide.**
  - Görünür bekleyen kayıtlarda kısmi başarı; her başarısızlık sınıfının bir vakası.
  - Bir var olmayan id ve bir başka tenant'ın id'si bütün partiyi aynı 404 ile düşürüyor. Görünüm dışı id de aynı cevabı veriyor; testte
    matris geçici olarak geniş bir sahte aktörle kurulur.
  - Şube yöneticisi 403 alıyor (rota sınıfı); tekrar eden id 400; 101 id 400.
  - `written_by_you` (üçüncü göz D1): `requires_approval` açık tipte bir merkez yöneticisinin bekleyen kaydını kendisi onaylayamıyor.
    Başka bir merkez yöneticisi onaylıyor. Tek onaylayıcı sahipse onay `self_reviewed_own_entry` damgasıyla geçiyor.
  - Yazan, kaydı `pending`'e koyandır (dördüncü tur O1). Sahip O bir planlı etiket yazar; A onu onaylatır ve kayıt `pending` olur.
    - A'nın kararı `written_by_you` alıyor.
    - O'nun kararı damgasız geçiyor; audit satırında `self_reviewed_own_entry` yok.
- **Cancel.** Üç durumdan iptal; ikinci iptal `not_pending` değil, kendi cevabını alıyor (kayıt artık canlı değil); görünüm dışı kayıt
  404; ayrılmış kişinin onaylı izni iptal edilebiliyor.
- **ADR 0037.** Bağlı yöneticinin kendi satırı için işaretleme, onaylama ve gerçek iznin iptali reddediliyor; DB kemeri Go kapısı
  atlanınca da reddediyor. Sahip kabul ediliyor ve audit satırı `self_decided` taşıyor.
- **Q70.** İzinli güne gelen dokunuş, kişinin izin kilidi tutulurken sınırlı sürede commit ediyor ve 55P03 yok. Kayıt ve geçişleri
  değişmiyor.
- **Kişi satırının kilidi** (üçüncü göz D4, dördüncü tur O3). Go'daki kişi okuması kilit almıyor; kemerin `FOR SHARE`'i commit'e dek
  duruyor. Bir `Mark` commit edilmeden açıkken:
  - dokunuşun `FOR KEY SHARE`'i beklemiyor ve dokunuş commit ediyor;
  - aktivasyonun `UPDATE employees`'i bekliyor: 500 ms `lock_timeout`'la 55P03, `Mark`'ın commit'inden sonra geçiyor.

  Bu, M17-20'nin adlandırılmış bedelidir.
- **Q92 (a), kullanıcı kararı 2026-12-21.** Onaylı bir hastalık günü ve sonradan gelen sayılabilir punch: aynı kişinin sonraki hastalık işaretinde limit
  kapısı o günü saymıyor. Kayıt canlı.
- **Q93 (a), kullanıcı kararı 2026-12-21.** Plansız bir Pazar'ın hastalık işareti limitte sayılıyor.
- **Log ve audit.** Bir tarama testi `audit_log` `detail`'inin tip kodu ve gerekçe anahtarı taşımadığını ölçer. Pozitif kontrol: tipi
  yazan bir sahte yazar yakalanıyor. Handler log'u kullanıcı cümlesini taşımıyor.
- **Rota envanteri.** Dört uç sınıflı. Askıda dördü de reddediliyor.

**D testleri.** — (LG ve LL M17-21'de; LL-12…14 M17-23'te.)

**Tuzaklar.**
- **Gerçek taraf ve planlama tarafı.** Yıllık sayaç tektir, kademe süzgeci iki tanedir (M17-21 seçim 2). Gerçek izin kapısına planlı
  etiketi saymak, plan edilmiş bir hastalık gününü gerçek limitten düşürür.
- **Kademe okuması kırpılmaz.** Kademe okuması görüntü penceresiyle değil, dönemin bütün günleriyle yapılır.
- **Punch okumasının günü.** Takvim günü UTC değildir. İşletme diliminde ve `business_day_start` önceliğiyle bulunur (HR-REF §3.4/17'nin
  uyarısı).
- **Bayt sırası.** Toplu kararda kilitler id sırasıyla alınırsa iki parti birbirini kilitleyebilir; sıra kişi kimliğidir.

> **Kart düzeltmesi (2026-12-21, yapıcı).** Uygulamanın kart metninden ayrıldığı ve kartın açık bıraktığı yerler.
>
> 1. **Yol adları** (kart yapıcıya bıraktı): `POST /admin/leave` (mark), `/admin/leave/confirm`, `/admin/leave/cancel` (`scoped`),
>    `/admin/leave/decide` (`head-office`). Kayıt id'si yol parametresi değil form alanıdır (`record`; kararda tekrarlanır): panelin
>    hiçbir rotası yol parametresi taşımaz. Dördü `mountWriting`'in ana grubundadır (askıda 403).
> 2. **Sunucunun saati okunmaz** (adım 2'nin *"sonra sunucunun saati"*'): Faz C'de onu okuyan kural yoktur (haftalık kilit M17-31'in).
>    M17-31 kilit kontrolünü eklerken saati kilitten sonra okur.
> 3. **Okunamayan kişide günlerin görünümü 404'tür** (adım 5): `ActEmployeeRead` ile okunamayan kişi için görünüm dışı gün de var olmayan
>    kişiyle aynı tek 404'ü alır; 403 (*"You can't record leave for this person on these dates."*) yalnız okunabilen kişiye döner. Böylece
>    kabul kriterinin *"var olmayan kişi ile kapsam dışı profili olan kişi aynı 404'ü alıyor"* satırı adım 5'ten önce de korunur.
> 4. **Kararın ön kapısı** aktörün kendi kapsamıyla sorulur (`ActLeaveDecide`, hedef aktörün şubeleri; merkez için hedef önemsizdir);
>    kayıt başına cevap aramanındır. Matris paketin `matrix` alanından okunur (üretimde `permission.Decide`); kabul kriterinin *"geniş sahte
>    aktör"* testi onu genişletir (`TestDecideDB/an_out-of-view_id...`).
> 5. **`limit` sınıfı** onayda kapının yeniden okumasının **her** reddidir (tip kapandı, istihdam tipi, limit, haftalık üst sınır, yıllık
>    sayaç); `employment` yalnız istihdam penceresidir.
> 6. **Kapılar çok günlüdür:** her gün için `Gate` (`Actual`), ardından aralığın tamamı için `AnnualFor(başlangıç yılı).Fits`, `Blocks`
>    ve `WeeklyOffsFit`. `Punched` penceresi ilk günün yılının 1 Ocak'ından (daha erken bir doğum kaydı varsa onun başından) son günün
>    ertesi yılının 31 Aralık'ına kadardır; kişinin canlı kayıtları bütün geçmişiyle okunur.
> 7. **Materialiser** sınırsız tiplerin gün sayılarını NULL yazar (00144'ün `leave_types_days_on_limited_types`; `leaverules` 0 tutar) ve
>    `preset.go`'nun yorumu M17-22'yi adlandırır. Okuyucu NULL'u 0 okur.
> 8. **Gerekçe sınırda doğrulanır** (kırpılmış, 1–1000 karakter, NUL'suz geçerli UTF-8), böylece hiçbir girdi CHECK'e ulaşmaz;
>    `PgError.Detail` (başarısız satırı, tipi ve gerekçeyi taşır) hiçbir yerde okunmaz (`TestLeave_NoCodeReadsAPgErrorsDetail`).
> 9. **Kişi okuyucusu** (`PersonLeave`) çok kişili okuyucunun tek kişilik halidir ve `ListUnitAssignmentsOfPeople`'ı bir kez okur;
>    arama (`lookup`) `ListPersonUnitAssignments`'ı bir kez okur. Sorgu sayacı üçünü de ölçer: kişi okuyucusu, ızgara haftası, bir
>    Confirm ve bir Cancel birim satırlarını birer kez okur (`TestViewDB/one_read_of_the_unit_rows`; ikinci tur D4).
> 10. **Holding eş mekânındaki punch:** sorgu lokasyon, saha, holding ya da kapsam yüklemi taşımaz, bu yüzden eş mekân satırı aynı
>     satırdır. Bunu yapısal olarak sorgu metninin taraması ölçer (`TestListLeavePunches_ReadsEveryVenue`, daraltan bir sorguyu yakalayan
>     kontrolüyle); DB testi kapsam içi ve kapsam dışı lokasyonu ölçer. Bu pakette holding fikstürü yoktur (adlandırılmış).
> 11. **Q70 ve kişi satırı kilidi** testleri izin kilidini ve kemerin `FOR SHARE`'ini açık bir `tappa_app` işleminde tutar; dokunuş satırı
>     sahip bağlantısından yazılır (bu paket tap yolunu çağırmaz), 2 sn `lock_timeout` sınırıyla.
> 12. **Sahibin kendi satırı:** sahibin kendi kaydına kararı ve iptali de `self_decided` damgasını taşır (ADR 0037).
>
> **İkinci tur (2026-12-21, güvenlik ve üçüncü göz; koordinatörün kararı).**
>
> 13. **Kapı cümlesi veriden bağımsızdır (üçüncü tur).** Kapılar kişinin canlı kayıtlarını görünüm süzgeci olmadan sayar (sayaç tektir);
>     süzülen sayım değil, cümledir. Görünümü `all` olmayan her okuyucu (`permission.HeadOffice` yanlış: şube yöneticisi, şubesiz
>     yönetici) hastalık limiti, doğum izni limiti ve ücretsiz izin kilidinde **her zaman** tek, nötr cümleyi alır: *"This leave can't be
>     recorded here. Ask head office."* (`ErrGateWithheld`; tip, sayı, tarih ya da kalan hak yok; log sınıfı yine `gate`). Seçim yalnız
>     aktörü okur, kişinin kayıtlarını okumaz. İkinci turun ilk biçimi nötr cümleyi yalnız görünüm dışı bir kayıt sayıldığında
>     veriyordu; temiz bir günde tek bir `unpaid` isteği böylece *"bu kişinin başka şubede hastalık ya da doğum izni kaydı var mı"*
>     sorusunu cevaplıyordu (M17-20'nin görünürlük tablosu, bir kaydın var olduğunu söyleyen genel metni yasaklar). Yıllık sayaç ve öteki
>     nedenler tipli kalır. Sahip ve merkez tipli cümleleri alır. Testler: `TestRefusalFor` (rol × neden) ve `TestMarkDB_GateWithheld`
>     (şube, görünüm dışı kaydı olan, görünümdeki kaydı olan ve izni olmayan kişide bayt bayt aynı cevabı alır; veriye bağlı bir mutasyon
>     bu eşitliği bozar).
> 14. **Panel tek gün gönderir.** Panelin mark ucu `through` yoksa ya da `from`'a eşitse kabul eder; aralık, tekrarlanan `from` ya da
>     `through` 400'dür ve girdiyi yankılamaz. Kural domain'de de uygulanır (üçüncü tur sertleştirmesi): `Mark`, merkez olmayan
>     (`permission.HeadOffice` yanlış) her okuyucunun aralığını kişiye dair hiçbir şey okunmadan `ErrInvalid` ile reddeder; aralığı
>     yalnız merkez işaretler (`MarkCmd`'nin yorumu, `TestMarkDB_ABranchMarksOneDay`). Bu, küçülen aralıkla limit sorgulamayı hem kapıda
>     hem domain'de kapatır.
> 15. **Adlandırılmış bedeller — şubenin cümleleri.** (a) Şube, görebildiği kayıtlar için bile hastalık, doğum izni ve ücretsiz izin
>     kapısının tipli cümlesini hiçbir zaman görmez (madde 13). (b) Dönemde hastalık ya da doğum izni limitinin dolup dolmadığı şubeye
>     çoğu durumda bedavaya söylenir: reddedilen bir hastalık ya da doğum izni işareti "evet" der, yıllık izni kalan kişide reddedilen bir
>     `unpaid` işareti "hayır" der; ret kayıt yazmaz, yalnız bir `class=gate` log satırı bırakır. Yalnız kabul edilen bir işaret kayıt
>     bırakır (`leave.marked` audit satırı). Limitin uygulanması bunu doğal kılar; gizli bir kaydın yol açtığı reddi merkez için `pending`
>     yazmak bir ürün kararıdır, kullanıcıya soruldu ve cevap bekleniyor; cevap gelene dek (a) geçerlidir. İkisi de ADR 0052'nin M17-22
>     uygulama notunda adlandırılmıştır.
> 16. **Adlandırılmış bedel — zamanlama sınıfı.** Var olmayan kişi ile okunamayan kişi, ve aramada var olmayan kayıt ile görünüm dışı kayıt
>     aynı durum ve gövdeyi alır, ama işin süresi farklı olabilir (okunabilen satır kilit ve birim okuması yapar). Bu yalnız bilgi
>     amaçlıdır; M17-14'ün emsalidir.
> 17. **Sıranın sabitlenmesi (üçüncü göz Y1).** Punch 409'u ve çakışma adım 4–5'ten sonra gelir; bunu iki DB vakası sabitler: kapsam dışı
>     profilli, o gün punch'ı ve canlı kaydı olan kişi tek 404'ü alır; okunabilen ama günü görünüm dışı olan, o gün punch'ı olan kişi 403
>     alır (`TestMarkDB_PunchesAfterThePersonAndTheView`). `otherApprover` kendi başına ölçülür; sahibin, başka onaylayan varken kendi
>     kaydına kararı Go kapısında, kemere ulaşmadan reddedilir (adım INSERT'i sayılır: 0; `TestOtherApproverDB`, üçüncü göz Y2).
> 18. **M17-31'e devir.** Sunucunun saati kişinin `'leave:'` kilidinden **sonra** okunur (madde 2); M17-31'in hafta kilidi kontrolü bu
>     sırayı korur.

## M17-23 — Roster ↔ izin bağlantısı (tek model)

- **Bağımlılık:** M17-14 (replace-day), M17-16 (grid, `shifts.Labels`), M17-20, M17-21, M17-22 (okuyucular, kapılar, kilit).
  **Q92 (a), kullanıcı kararı 2026-12-21:** planlama kapısının `Punched` girdisi (adım 10). **Q93 (a), kullanıcı kararı 2026-12-21:** LL-14'ün hastalık limiti
  işaretli her günü sayar; planlı günler kümesi yoktur.
- **Kırmızı çizgi:** §4.3 deseni (izin kaydı ve `shift_log` append-only), §4.5, §7 (plan günlüğünde izin tipi).
- **Araç:** — · **Mercek: iki**
- **Commit:** `feat(shifts): write day labels as planned leave`

**Amaç.** Plan etiketini tek modelin planlı izin kaydı olarak yazmak ve okumak (Ç4; HR-REF §3.0, §3.4/1). Kapsam:
- replace-day'in **etiket kolu**;
- etiketin kendi birimindeki dilimlerle ve başka birimlerin satırlarıyla ilişkisi (SH-16);
- planlama tarafının kapıları (LL-12…14);
- M17-16'nın etiket okuyucusunun bağlanması;
- grid'in hücre önceliğinin düzeltilmesi;
- grid'e işletmenin böleninin verilmesi;
- plan günlüğünde etiket satırları.

Kaynakta plan etiketi ile gerçek izin iki ayrı sistemdi ve sayaçları birbirini güncellemiyordu (HR-REF §2.6, §3.3.6). Tappa'da etiket
`origin = 'shift_plan'`, doğuşu `planned` olan bir izin kaydıdır ve gerçek izne dönüşmesi aynı kaydın bir geçişidir (M17-22 `Confirm`).

**Kart seçimleri.**
1. **Etiket kolu replace-day'in bir alanıdır** (`ReplaceDays.Label`). Ayrı bir uç yoktur.
   - Bir istek ya etiket ya dilim taşır. İkisi birlikte 400'dür.
     - Kart seçimi. Kaynağın editörü etiket seçilince saatleri kapatır (HR-REF §3.3.4); istemcinin ikisini birlikte göndermesi bir hatadır
       ve sessizce düşürülmez.
   - **Etiket kolu**, kişinin seçilen her gününde (1–7 gün, tek ISO haftası; M17-14'ün sınırları) şunları yapar:
     - kendi birimindeki canlı dilimleri kaldırır (`removed` çocukları);
     - kendi birimindeki farklı türden canlı planlı etiketi iptal eder;
     - yeni planlı kaydı yazar.

     Aynı türden canlı planlı etiket zaten varsa o gün *"unchanged"* sayılır ve yeni kayıt yazılmaz.
   - **Dilim kolu** (M17-14'ün yazdığı yol, boş dilim listesi dahil) seçilen günlerde kendi biriminin canlı planlı etiketini de iptal eder.
     Kaynağın *"aynı etikete yeniden basmak saatlere döner"*i budur (HR-REF §3.3.4).
   - Etiket başka birimin dilimlerine dokunmaz. Kişinin aynı gün başka birimdeki canlı dilimi etiketin önünde durmaz ve yerinde kalır:
     SH-16'nın *Weekly Off* biçimi, B'nin satırı canlı. Etiket kişinindir, dilim birimin; çift sayım plan bütçesinde değil, birimin
     hücresinde çözülür (seçim 5).
2. **Bir günde tek canlı kayıt** (M17-20 seçim 4).
   - Kişinin seçilen bir gününde **başka bir birimin** planlı etiketi varsa etiket kolu 409 alır. Cümle Q85 (a) ile o birimi, tarihi ve
     etiketi adlandırır: *"{date} already has {label} at {unit}."* (üçüncü göz D2: *"day off"* yalnız bir etiketin adıdır, bütün
     etiketlerin değil).
     - Etiket yalnız örtüşen kayıt okuyanın görünümündeyse adlandırılır; değilse *"{date} is already marked at {unit}."* (M17-22'nin
       çakışma kuralı, ikinci tur D2). Başka birimin planlı etiketi tek günlüktür ve adım 7 o günü görünümde istediği için pratikte hep
       adlandırılır. Kural yine tek yerde yazılır. Cümle loglanmaz.
   - O günde Work Hours kökenli bir kayıt varsa etiket kolu 409 alır: *"This day already has leave recorded in Work Hours."*
   - Dilim kolu hiçbir etiketle çakışmaz. Başka birimin etiketi ya da gerçek izin günü dilim yazmayı engellemez (SH-16 ve kaynağın plan
     modeli). Bedel: onaylı izinli bir güne planlanmış dilim grid'de çizilir. Work Hours'ta ise punch izni geçer (Q70, M17-34).
3. **Sıra M17-14'ünkidir; iki adım eklenir** (ifşa kuralı aynen).
   1. **Sınır:** kod kapalı altıdan biri; etiket ve dilim birlikte değil. Dışı 400.
   2. **`Actor.Mark`** → `'shift-plan:'` kilidi → `'leave:'` kilidi → sunucunun saati. İzin kilidi dilim kolunda da alınır, çünkü o kol
      da bir etiketi iptal edebilir. M17-31 gelince birim kilidi en başa geçer.
   3. Kapsam yazma içinde (`ActShiftPlan`; kapsam dışı birim = var olmayan birim) ve birim çifti.
   4. Plan kilidi: bütün tarihler, Go kapısı, `ErrWeekLocked`. 00144'ün iki kemerinin reddi de aynı hataya çevrilir (M17-20 seçim 8).
   5. Kendi dilimleri.
   6. Kişi (M17-14'ün tek, tarihsiz cevabı).
   7. **Yalnız etiket kolu, tam görünüm.** Seçilen her günde `ActLeaveMark`, kişinin o haftanın Pazartesi'sindeki ev birimine karşı
      sorulur. Değilse 403: *"You can't mark this day for a person from another branch."*
      - Kapak kişisine (ev birimi başka şubede) başka şubeden etiket yazılamaz. Etiket kişinin izin kaydıdır ve kişinin görünürlük
        sınıfı M17-20'nin tablosundadır.
      - Kapak kişisinin dilimleri ise yazılabilir; M17-14 bunu ölçtü (`TestReplaceDaysDB_ACoverPersonIsNotRead`).
   8. **Yalnız etiket kolu, ADR 0037.** Bağlı yöneticinin kendi planlı etiketi **reddedilmez** (M17-20 seçim 6, M17-14'ün öz-plan
      seçimi): plan brüttür ve kredi vermez. Kendi etiketini gerçek izne çevirmesi (`Confirm`) M17-22'de reddedilir.
   9. Seçim 2'nin çakışmaları (409).
   10. **Planlama kapıları** (M17-21 `Gate`, `Planning` bağlamı). Ret 400'dür; cümleler kaynağın anlamını kendi sözcüklerimizle söyler (HR-REF §3.3.4; kaynak metni kopyalanmaz):
       - istihdam tipi;
       - haftalık izin üst sınırı: başka günler + seçilen günler, bütün birimler;
       - tip kapalı;
       - **yıllık planlama sınırı tek sayaca uygulanır:** `used + seçilen yeni gün ≤ allowance`. Cümle yıl için planlanabilecek en çok
         günü ve planlanmış sayıyı söyler (LL-12). Hak yalnız `annual` için okunur (LL-13). Seçilen günler yıl sınırını aşıyorsa
         (ör. 28 Aralık – 3 Ocak haftası) kart onları yıla göre böler ve `AnnualUsage.Fits`'i her yılın kendi sayacıyla ayrı çağırır;
         `Fits` günlerin yılına bakmaz (M17-21 üçüncü göz notu);
       - hastalık ve doğum limiti, planlı + bekleyen + onaylı (LL-14 (a), (b)). Dinlenme ve ücretsiz etiketlerde limit okunmaz
         (LL-14 (c)).

       Günün punch kontrolü (409) yoktur: plan kilidi açık hafta bugünden sonradır ve dokunuş henüz olamaz.

       **Q92 (a), kullanıcı kararı 2026-12-21:** planlama kapısının sayaçları da kişinin sayılan dönemdeki `Punched` kümesini okur (M17-21 seçim 2;
       ikinci tur O1). Geçmiş bir haftanın punch'lı planlı etiketi yıllık tek sayaçta iki bağlamda da aynı biçimde düşer. Kabul
       kriteri: punch'lı geçmiş bir yıllık etiket LL-12'nin sınırını bir gün genişletiyor.
   11. Dilim kolunda çapraz birim çakışması (M17-14 aynen).
   12. **Yazma.** `shift_log` ebeveyni (`replace_days`), kaldırılan dilimlerin `removed` çocukları, yeni planlı kayıtlar
       (`plan_entry_id` = ebeveyn, birim = isteğin birimi), iptallerin `cancelled` geçişleri (`plan_entry_id` = ebeveyn) ve
       `audit_log` (`leave.marked` / `leave.cancelled`, `origin = shift_plan`). Hepsi tek işlemde.
       - Yalnız etiket değiştiren bir istek çocuksuz bir ebeveyn yazar. 00142 bunu kabul eder ve iz, kaydın `plan_entry_id`'sindedir.
4. **Okuyucu** (`leave.Labels`, `shifts.Labels`'ı karşılar; `cmd/tappa` `shifts.WithLabels` ile bağlar).
   - Kişilerin, hafta aralığındaki canlı kayıtlarını (planlı + bekleyen + onaylı, iki köken) günlere açar ve kodu
     `LabelKind`/`MarkClass`/`Annual`'a eşler.
   - Eşleme tek tablodur ve M17-21'in `ClassOf`'uyla bir testle uyumludur. `LabelKinds()` kümesi M17-20'nin kod kümesine eşittir (aynı
     commit'te değişir; Faz B devir notu).
   - Sınırlı görünümdeki kişilerin id'leri okuyucuya bugün de gitmez (`grid.go:293-300`). Okuyucu ayrıca kendi sorgusunda kapsamı
     uygulamaz, çünkü kişi listesini kapsamlı çağıran verir. Bu bir sözleşmedir ve
     `TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract` onu tutar.
   - Plan bütçesi (PA) etiketlerden gelir (`grid.go`'nun `marks`'ı). Ücretli canlı kayıtları sayar (*Liste düzeltmesi* 3).
5. **Hücre önceliği değişir** (*Liste düzeltmesi* 4).
   - Bugünkü şablon önce etiketi, sonra dilimleri, en son *"Not planned"*'ı çizer (`web/templates/pages/shifts.templ:219-241`; PAGES
     §A.4'ün önceliği).
   - Yeni öncelik: **birimin kendi dilimleri › kişinin etiketi › "Not planned"**. Kaynakta etiket birimin satırındaydı; Tappa'da
     kişinindir. Eski öncelik SH-16'nın B hücresini A'nın etiketiyle örterdi.
   - Değişen yalnız gövdenin sırasıdır; rozet bileşeni, renkler ve metin M17-16'nındır.
   - **Kaydı** (üçüncü göz D7):
     - sapma ADR 0052'ye *"M17-23 uygulama notu"* olarak yazılır: kaynağın önceliği, Tappa'nınki, gerekçe (etiketin sahibi kişidir),
       SH-16;
     - şablondaki *"PAGES §A.4's priority"* yorumu (`web/templates/pages/shifts.templ:218-219`) yeni sırayı ve notu anar;
     - M17-16 kartında bir ileri not bu karta gösterir.
6. **Bölen grid'e bağlanır.** `GridQuery.Divisor` bugün panelden kurulmaz ve `workweek.DefaultLeaveDivisor`'a düşer
   (`internal/domain/shifts/grid.go:155`). Handler işletmenin `hr_settings.leave_divisor`'ını okur (satır yoksa ön ayar) ve verir. Ayar
   ekranı M17-24'tedir.
7. **Plan günlüğü** (`shifts.Log`).
   - Ebeveynin satırına, `plan_entry_id`'si onu adlandıran izin kayıtları ve geçişler eklenir: *"Marked {label}"* / *"Removed {label}"*.
   - **Tip yalnız kayıt okuyanın görünümündeyse yazılır** (M17-20'nin *"bir kaydın görünümü"*: kaydın gününün Pazartesi ev birimi,
     `ActLeaveRead`). Değilse satır *"Day label changed"* der. Günlük kişiyi zaten adlandırır; tipi şube dışından gizlemek sağlık
     verisine yakın sınıfı korur.
   - Günlük süzgeci (`LogFilter`) değişmez.
8. **Faz B'nin bekleyen kartlarına teslim edilenler.**
   - **M17-15** (kopyala ve şablon; üçüncü göz Y2c, D8):
     - **Kopyala** etiketi bu kartın koluyla, aynı kapı ve sırayla yazar. Kaynak haftanın etiketleri yalnız **tam görünümdeki** kişiler
       için okunur ve kopyalanır. Kapak kişisinin etiketi okunmaz; M17-16'nın sınırlı görünüm kuralı.
     - **Şablon kaydı** yalnız dinlenme etiketlerini (`weekly_off`, `day_off`) dilime çevirir; 00144'ün CHECK'i bunu zorlar (M17-20). Yıllık,
       ücretsiz, hastalık ve doğum etiketleri atlanır.
     - **Sonuç raporu.** Sonuç bir `labelsSkipped` sayısı ve şu cümleyi taşır: *"Templates keep Weekly Off and Day Off only; other day
       labels were not saved."* Sayı yalnız tam görünümdeki kişilerin atlanan etiketlerini sayar. Kapak kişisi için tek bir sabit cümle
       yazılır, sayı yazılmaz: *"Day labels are copied only for people whose home is in your branches."* Sayı varlığı söylerdi.
     - **Şablon uygulama** dinlenme etiketlerini bu kartın koluyla yazar. Şablonun kişisi artık tam görünümde değilse o kişinin etiket
       dilimi atlanır ve aynı sabit cümle raporlanır.
     - **Kilit sırası** (M17-22 seçim 10): işlem önce bütün kişilerin `'shift-plan:'` anahtarlarını, sonra bütün `'leave:'` anahtarlarını
       kişi uuid'inin bayt sırasıyla alır. Tek kişilik replace-day bunun özel hâlidir; böylece kopyala ile eşzamanlı bir replace-day ya da
       toplu karar kilitlenmez.
     - Doğrulama bu kartın kapılarıdır. Bir ihlal bütün işlemi düşürür (M17-15'in seçimi).
   - **M17-17** (üçüncü göz Y2b):
     - Gün tipi düğmeleri `internal/domain/leave`'in tek orkestrasyonu (`readFacts` + `gate` + `needOf`, `Planning` bağlamı; ret `RefusalFor`'dan)nu çağırır; ikinci bir kural kopyası yazılmaz. Doğrudan bir
       `leaverules.Gate` çağrısı `annualYears`'ın yıl bölmesini atlar (kart düzeltmesi madde 10). Yıllık rozeti tek sayacı gösterir;
       ipucu *"planned or used"*. Hastalık ve doğum rozetlerinin değeri bu kartın okuyucusundan gelir.
     - **Q92 (a), kullanıcı kararı 2026-12-21:** rozetler `Punched` kümesiyle hesaplanır (yukarıdaki 10. adım); rozet ile kart sayacı (M17-25) aynı
       sayıyı gösterir. Kabul kriteri bu eşitliktir.
     - *"Also scheduled at other branches"* bloğu (Q85 (a)) başka birimin etiketini yalnız kayıt okuyanın görünümündeyse tipiyle çizer;
       değilse tipsiz *"Day marked at {unit}"*. Düzenlenen kişi bir kapak kişisiyse (ev şubesi görünüm dışında) bütün etiketleri tipsizdir.
     - Kabul kriteri: kapak kişisinin ev şubesindeki hastalık etiketi blokta tipsiz; aynı kişi için merkez tipi görüyor.
   - **M17-18:** PDF etiketin adını yalnız görünümdeki kayıtta basar; görünüm dışı kayıt hiç basılmaz, çünkü ızgaranın okuyucusu
     (`DayLabels`, `713808da`) onu döndürmez (M17-20'nin tablosu; M17-18 kart düzeltmesi 1).
   - **M17-19:** Faz B kapanışı etiketleri ve bu üç devri kapsar.

**Kapsam.**
- **`internal/domain/shifts`:**
  - `command.go`: `Label` alanı, ayrıştırma ve sınır;
  - `replace.go`: etiket kolu, dilim kolunun etiket iptali, iki ek adım;
  - `grid.go`: `Log`'un etiket satırları.
- **`internal/domain/leave`:** okuyucu (`labels.go`); planlama kapısının girdileri (`read.go`'nun planlama penceresi).
- **`db/queries`:**
  - `shifts.sql`: replace-day'in izin okuması (kişinin seçilen günlerdeki canlı kayıtları, birimiyle);
  - `leave.sql`: hafta aralığında etiketler; `plan_entry_id`'ye göre günlük satırları.
- **`internal/handler/shiftwrite.go`:** etiket alanı ve hata cümleleri.
- **`internal/handler/shifts.go`:** bölen.
- **`web/templates/pages/shifts.templ`:** hücre önceliği ve `:218-219`'daki öncelik yorumu.
- **`docs/adr/0052-ik-modulu.md`:** *"M17-23 uygulama notu"* (hücre önceliği sapması; plan günlüğünün tip kuralı).
- **`cmd/tappa`:** `WithLabels`.

**Dokunulan dosyalar ve tablolar.** Yukarıdakiler, artı `internal/store/` (üretim) ve `*_templ.go`. Tablolar: `leave_records`,
`leave_steps`, `shift_log`, `planned_shifts`, `annual_leave_entitlements`, `leave_types`, `hr_settings`.

**Kabul kriterleri.**
- **LL-12…14** tablo bazlı DB testinin satırlarıdır, tek modele uyarlanmış:
  - LL-12: hak 0 → 400, hak okundu;
  - LL-13: hastalık ve doğum kabul, yıllık hak okunmadı (sayılmış bir okuyucuyla);
  - LL-14: limit planlı + gerçek birlikte; dinlenme etiketinde limit okunmadı.
- **SH-16 *Weekly Off* biçimi.** A'nın etiketi A'nın dilimini kaldırıyor, B'nin aynı günkü dilimi canlı kalıyor. B'nin grid hücresi kendi
  dilimini çiziyor, A'nın hücresi rozeti.
- **Etiket iptali.**
  - Dilim kolu ve boş dilim listesi kendi biriminin etiketini iptal ediyor.
  - Aynı tür *"unchanged"*: yeni kayıt yok, ebeveyn yazılıyor.
  - Farklı tür: iptal + yeni kayıt, ikisi aynı ebeveyne bağlı.
- **Çakışma.** Başka birimin etiketi → 409, cümle etiketi, birimi ve tarihi adlandırıyor. Work Hours kaydı → 409. Dilim kolu
  iki durumda da kabul.
- **Kilit.** Kilitli haftaya etiket ve etiket iptali reddediliyor (Go kapısı). Kemerin commit anı reddi de `ErrWeekLocked`'a çevriliyor.
- **Kapsam.**
  - Kapak kişisine başka şubeden etiket 403. Aynı kişiye dilim kabul ediliyor (M17-14'ün testi yeşil kalıyor).
  - Kapsam dışı birim, var olmayan birimle aynı cevabı veriyor.
- **ADR 0037.** Bağlı yöneticinin kendi planlı etiketi kabul ediliyor; aynı kaydın `Confirm`'u M17-22'de reddediliyor.
- **Okuyucu.**
  - Canlı kayıtların günleri doğru sınıfla dönüyor; iptal edilmiş ve reddedilmiş kayıt dönmüyor; Work Hours kökenli onaylı izin de
    etiket olarak dönüyor.
  - `LabelKinds()` kümesi kod kümesine eşit.
  - `TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract` yeşil, artık gerçek okuyucuyla.
- **Hücre önceliği:** üç durumun şablon testi. M17-16'nın şablon testleri bilerek güncellendi ve fark gerekçesiyle yazıldı. ADR 0052
  notu ve şablon yorumu yazıldı.
- **Çakışma cümlesi:** başka birimin etiketi 409'u etiketi, birimi ve tarihi adlandırıyor; handler log'u cümleyi taşımıyor.
- **Bölen:** 7'ye ayarlanmış işletmede bir izin gününün PA kesintisi `fixed/7`; PA-01'in bölenli eşi: 48 sa kontrat, bölen 7 → kesinti 411 dk, `workweek`'in yuvarlama kuralıyla.
- **Günlük:** tam görünümde tip yazılıyor, sınırlı görünümde *"Day label changed"* yazılıyor (pozitif kontrol: aynı satır iki okuyanla).
- **Eşzamanlılık** (`-race`). Aynı kişinin aynı gününe iki birimden eşzamanlı etiket: tam olarak biri yazılıyor, öteki 409. İki basışı
  kişinin `'shift-plan:'` kilidi sıraya koyar (önce alınır); `'leave:'` kilidi iki kolu M17-22'nin yazarlarına karşı sıraya koyar (kart
  düzeltmesi madde 12).

**D testleri.** LL-12…14 (uyarlanmış); SH-16 (a) *Weekly Off*.

**Tuzaklar.**
- **Etiket birim değildir.** Kayıt birimi taşır, ama yalnız sahibini bilmek için (kim kaldırabilir). Okuyucu kişinin etiketini bütün
  birimlerin grid'ine verir; hücre önceliği bunun içindir.
- **İki kilit, bir sıra.** `'shift-plan:'` önce, `'leave:'` sonra. M17-22'nin yazarları yalnız `'leave:'` alır. Ters sıra bir kilitlenme
  doğurur.
- **Kapı bağlamı.** Planlama bağlamı planlı kayıtları sayar, gerçek bağlam saymaz (M17-21 seçim 2). Etiket kolu gerçek bağlamı çağırırsa
  LL-14 (b) yanlış geçer.

> **M17-22'den devir notu (2026-12-21).** Sayaçların ve `Punched` kümesinin dışa açık bir okuyucusu henüz yoktur: `readFacts`
> `internal/domain/leave`'in paket içi fonksiyonudur. Etiket kolunun kapısı bir okuyucu ister; M17-23 onu ya dışa açar ya da kendi
> çağrısını `leave` paketinin içine koyar. Etiket kolu aynı kuralı uygular: şube görünümlü okuyucu (görünümü `all` olmayan: `permission.HeadOffice` yanlış) hastalık limiti, doğum izni limiti ve ücretsiz izin kilidinin tipli cümlesini hiçbir zaman görmez. Şubeye gösterilen ya da döndürülen her kapı nedeni — düğme, rozet, modal, hızlı izin bileşeni — tek fonksiyondan geçer: `leave.RefusalFor(who, reason)` (M17-22 kart düzeltmesi madde 13).

> **Kart düzeltmesi (2026-12-21, yapıcı).** Uygulamanın kart metninden ayrıldığı ve kartın açık bıraktığı yerler; gerekçe ADR 0052
> *"M17-23 uygulama notu"*.
>
> 1. **İzin yarısı `internal/domain/leave`'de.** Kart replace-day'in izin okumasını `db/queries/shifts.sql`'e koyuyordu. Sayaçlar,
>    kaydın görünümü ve 00144'ün retleri leave paketinin olduğu için çağrı oradadır (M17-22 devir notunun ikinci yolu): shifts
>    `LeavePlan` tüketici arayüzünü tanımlar, leave karşılar (`plan.go`). Kişinin canlı kayıtları var olan `ListLivePersonLeave` ile,
>    grid'in etiketleri var olan `ListLivePeopleLeave` ile okunur. Yeni sorgular `leave.sql`'dedir: `InsertPlanLeave`,
>    `InsertPlanLeaveCancel`, `GetLeaveUnitName` ve plan günlüğünün iki geçmiş okuması (`ListPlanLeaveMarkedInEntries`,
>    `ListPlanLeaveEndedInEntries`; ikisi de `leaveRecordReaders`'ta, çünkü günlük geçmiştir ve canlılık süzgeci taşımaz).
> 2. **Adım 9'un sınıflaması.** Aynı birimin aynı türden canlı *planlı* etiketi *"unchanged"*, farklı türden olanı iptal + yeni kayıt.
>    Aynı birimin **onaylanmış** bir etiketi (M17-22 `Confirm`'u görmüş) artık gerçek izindir: etiket kolu onu iptal etmez, gerçek izin
>    409'unu alır. Dilim kolu da yalnız canlı planlı etiketleri iptal eder.
>    **409 cümlesi nötrdür** (ikinci tur). `Confirm`'u görmüş ama henüz onaylanmamış (pending) bir etiket de artık planlı değildir ve
>    aynı 409'a düşer; kartın *"This day already has leave recorded in Work Hours."* cümlesi onda yanlıştı. Cümle: *"This day already
>    has leave that is approved or waiting for approval."* Work Hours kaydını ve gönderilmiş etiketi ayırt etmez
>    (`TestPlanDB_OneLiveRecordADay`'in gönderilmiş etiket satırı, `TestShiftWrite_TheRealLeaveSentenceIsNeutral`).
> 3. **LL-13'ün okuması koda göre** (`needOf`). Yıllık ve ücretsiz izin hak satırlarını okur; ücretsiz iznin açılması yıllık kullanımı
>    ister (M17-21), bu yüzden kartın *"hak yalnız annual için okunur"*u ücretsiz izinde geçerli değildir. Hastalık ve doğum yalnız
>    punch'ları okur (Q92 (a)); dinlenme etiketleri ikisini de okumaz. Bir test her kodun okuduklarını sorgu sayacıyla ölçer.
> 4. **Yıllık ret tiplidir ve sayı taşır** (`AnnualPlanError`: yıl, hak, kullanılan). Cümle: *"Annual leave can be planned for at most
>    {n} days in {year}, and {m} are already planned or used."* Öteki kapı nedenleri M17-22'nin cümleleri ve `leave.RefusalFor`'dur
>    (koordinatörün 2026-12-21 düzeltmesi, `4a3229aa`: seçim yalnız aktörü okur).
> 5. **Bölen yalnız merkezin grid'inde okunur.** Şube grid'i bölüştürme yapmaz (*"Sum"*), bölene ihtiyacı yoktur. Okuma düşerse sayfa
>    503 + *Retry* verir. Okuyucu `leave.Service.LeaveDivisor`'dır; handler onu `panelDivisor` arayüzüyle tanır (`HRDivisor` seçeneği).
> 6. **Plan günlüğünün özeti** etiket satırı varsa *"· N day label(s)"* ekler; aksi hâlde yalnız etiket değiştiren bir girdi
>    *"0 added · 0 removed"* derdi.
> 7. **Hata kuyruğu saf bir fonksiyondur** (`writeRefusal`, ikinci tur R3). Önce `weekLockedFrom`'u, sonra leave'in `Refusal`'ını
>    sorar. `TestWriteRefusal_ThePlanLockComesFirst` her hatayı çeviren sahte bir `Refusal`'la ölçer: TS001 INSERT'te de commit'te de
>    yine `ErrWeekLocked`'dır ve haftayı adlandırır; başka her hata leave yarısınındır. Sıra ters çevrilirse sahte yarı TS001'i yutar:
>    mutasyon gerekçesi. İki kısıt adının tek `ErrWeekLocked`'a çevrilmesini M17-14'ün `TestWeekLockedFrom_EitherBeltIsTheSameAnswer`'ı
>    tutar; kemerin commit anı reddi için ayrı bir DB testi yoktur.
> 8. **Adlandırılmış bedeller.** (a) Onaylı izinli bir güne planlanmış dilim grid'de çizilir (kart seçimi 2). (b) Okuyucunun iki
>    süzgeci vardır (ikinci tur, güvenlik): kişi listesini kapsamlı çağıran verir (`TestPlanDB_ALimitedVisitorCarriesNoLabel`) **ve**
>    okuyucu bir kaydı yalnız bütün günlerinde görünümdeyse çizer (M17-20'nin *"bir kaydın görünümü"*: `DayLabels` görünümü alır,
>    kişilerin birim satırlarını bir kez okur; görünüm dışı kayıt hiç çizilmez). Geçen hafta B'de olup bu Pazartesi A'ya taşınan kişinin
>    iki haftaya yayılan kaydı A'nın şube grid'ine çizilmez, merkezinkine tipli çizilir (`TestPlanDB_ARecordOutOfViewIsNotDrawn`).
>    (c) Yıllık sayaç şubeye tiplidir (M17-22 madde 1).
>    (d) **Çok günlük hastalık ya da doğum etiketiyle yoklama** (M17-22'nin üçüncü gözü; koordinatör kararı 2026-12-21: bedel olarak
>    adlandırılır, etiket kolu kısıtlanmaz, çünkü bir haftalık hastalık izni gerçek bir kullanımdır). Şubeye dönük, 1–7 günlük bir
>    hastalık ya da doğum etiketi, kalan hakkı 7 günün altında kayıt bırakmadan yoklayabilir: aralığı 7 günden 1'e daraltan şube,
>    reddedilen denemelerden kalan hakkın k'dan az olup olmadığını öğrenir. Kabul edilen her deneme denetlenen bir planlı etiket yazar;
>    retler `leave.RefusalFor`'dan geçer (şubeye nötr). Etiket kolu `Mark`'ı çağırmaz (kendi planlama yolu), bu yüzden `Mark`'ın şube
>    aktörüne aralığı reddetmesi (M17-22'nin izleyen işi) onu etkilemez.
>    (e) **Dilim kolu, şubenin yazamadığı ve tipini göremediği bir planlı etiketi iptal edebilir** (güvenlik LOW, ikinci tur). Örnek:
>    merkezin, şubenin birimindeki bir kapak kişisine koyduğu hastalık etiketi. Kart seçimi 1'in sonucudur: etiketin sahibi birimdir ve
>    birimin kendi dilimi onu yerinden eder. İptal denetlenir (`audit_log`, `cancelled`); şube tipini öğrenmez, günlüğü *"Day label
>    changed"* der.
>    (f) **Gerçek izin 409'u görünüm dışı kaydı da söyler** (güvenlik LOW, üçüncü tur). Etiket kolunun gerçek izin 409'u, grid'in
>    *"Not planned"* çizdiği görünüm dışı bir kayıtta da döner: şube o günde bir kayıt olduğunu öğrenir, tipini değil. M17-22
>    `Mark`'ının tipsiz çakışmasıyla (D2) aynı düzeydedir.
> 9. **İki okuyucu çağıranın işleminde okur.** M17-16'nın `shifts.Labels` arayüzü ve yeni `shifts.LogLabels` `tx pgx.Tx` alır. Grid
>    ve günlük okuyucuyu kendi işlemlerinin içinden çağırır; okuyucu ikinci bir bağlantı açsaydı, eşzamanlı istekler havuzu
>    tükettiğinde her istek bir bağlantıyı tutup ikincisini beklerdi. `LeavePlan` aynı biçimdedir.
> 10. **M17-17 ve M17-25'e devir.** Planlama kapısı ve sayaç okuyucusu M17-17'nin işidir: `readFacts` + `gate` + `needOf`'un tek
>     orkestrasyonunu dışa açar, `RefusalFor`'dan geçer; M17-25 aynı okuyucuyu kullanır (rozet = kart sayacı). İkinci bir kural kopyası
>     yazılmaz.
> 11. **M17-15'e devir** (kopyala ve şablon). Kopya her hedef için `PlanDays` → `WritePlan`'ı **sırayla** çağırır, böylece haftalık
>     tavan ve sayaçlar işlemdeki önceki yazmaları görür. Kilitler: önce bütün `'shift-plan:'` kilitleri, sonra bütün `'leave:'`
>     kilitleri (bir yazma hiçbir zaman `'leave:'` tutarken `'shift-plan:'` beklemez). Kabul testi: kopya ↔ replace-day ↔ `Confirm`
>     eşzamanlılığı.
> 12. **Kilitlerin testleri** (ikinci tur R2). `TestPlanDB_TwoUnitsLabelOneDay`'in iki basışını kişinin `'shift-plan:'` kilidi sıraya
>     koyar (önce alınır); kabul kriterindeki *"İzin kilidi iki planı sıraya koyuyor"* öncülü bu yüzden yanlıştı ve düzeltildi.
>     `'leave:'`'in işi iki kolu M17-22'nin yazarlarına (yalnız `'leave:'` alırlar) karşı sıraya koymaktır. İki test tutar:
>     `TestPlanDB_TheSliceArmWaitsForTheLeaveLock` (ayrı bir işlem anahtarı tutarken dilim kolu bekler, bırakılınca yazar) ve
>     `TestPlanDB_TheLabelArmAndMarkRace` (etiket kolu ile `Mark` aynı güne yarışır; kaybeden kilit altında kazananın kaydını okur ve
>     kendi cevabını verir — basış `ErrRealLeaveOnDay`, `Mark` tipli `*OverlapError` —, 00144'ün TL001 kemerine düşmez). İkincisi
>     **pozitif kanıttır, mutasyon testi değildir**: etiket kolu `'leave:'`'i iki kez alır (`ReplaceDays` → `LockPerson`, `PlanDays` →
>     `lockPerson`) ve 00144'ün kemerleri INSERT'te yeniden alır; tek bir kaldırma kemere ulaşmaz. Dilim kolunda kilidi yalnız
>     `ReplaceDays` alır, ilk testin mutasyonu o yüzden geçerlidir.
> 13. **Yılın sayacı saf testle** (ikinci tur R1). `TestAnnualYears_ThePlanningSideSplitsByYear` ve
>     `TestGate_ThePlanningAnnualCounterIsPerYear`: 29 Aralık – 2 Ocak; planlama tarafı günleri yıla böler ve her yılın sayacı yalnız
>     kendi günlerini sorar, ret o yılı ve sayacını adlandırır; gerçek taraf beş günü başlangıç yılına sorar (kontrol).

## M17-24 — Resmi tatiller ve İK ayarları ekranı

- **Bağımlılık:** M17-20 (tablolar), M17-21 (Malta ön ayarı, `MaltaHolidays`), M17-22 (ayar okuyucusu ve materialiser), M17-04
  (`head-office` rota sınıfı).
  Faz B kapanışından sonra yürür (*Liste düzeltmesi* 6).
- **Kırmızı çizgi:** §4.5; tasarım için skill `tappa-brand` (palet içi; yeni renk yok).
- **Araç:** skill `tappa-brand` · **Mercek: tek**
- **Commit:** `feat(panel): manage public holidays and HR settings`

**Amaç.** İşletmenin İK parametrelerini düzenlemek (Ç7):
- resmi tatiller: ekleme, düzenleme, silme ve *"Seed Malta holidays for YYYY"* (HR-REF §3.2.9);
- altı izin tipinin sayıları: açık mı, onay gereği, hastalık ve doğumun tam ve yarım ücretli gün sayısı;
- genel ayarlar: bölen, haftalık izin üst sınırı, yıllık varsayılan, rozet eşiği, tatil kredisi (Q69 (a); kapsamı Q89).

**Kart seçimleri.**
1. **Yalnız merkez** (`ActLeaveSettings`; rota sınıfı `head-office`). Şube yöneticisi sayfayı görmez; rota 403 verir. Okuma da
   merkezindir. Tatiller ve sayılar şubeden gizli değildir; ama ilk sürümde bu sayfa bir ayar ekranıdır. Şube rakamları rozetlerden görür.
2. **Tatil tohumlama idempotenttir** (HR-REF §3.2.9).
   - Seçilen yıl için `MaltaHolidays(year)`'in, işletmede canlı satırı olmayan her tarihini yazar ve kaç satır eklendiğini söyler:
     *"Added N holidays for YYYY."* Hepsi varsa *"All Malta holidays for YYYY are already in the list."*
   - Var olan satırın adını, türünü ya da `paid`'ini değiştirmez; silinmiş bir tatil yeniden tohumlanınca geri gelir (adlandırılmış).
   - Yıl aralığı 2000–2100'dür, dışı 400. Kaynak yalnız iki yıl taşıyordu (HR-REF §3.2.9); Tappa her yılı hesaplar.
3. **Tatil düzenleme.** Ad (1–100), tür ve `paid` düzenlenir. Tarih değişmez: silinir ve yeniden eklenir (M17-20 seçim 10). Aynı tarihte
   ikinci canlı satır 409 alır.
4. **Tip ayarları.**
   - Bir tipi kapatmak var olan kayıtları değiştirmez; yalnız yeni işaretlemeyi kapatır (M17-21 kapısı, öncelik 3).
   - Hastalık ve doğumun sayıları 0–366'dır. Değişiklik kademeleri her okumada yeniden hesaplatır, geçmiş günler dahil (M17-21 seçim 3).
     Ekran bunu söyler: *"Changing these numbers re-tiers every day already marked, back to the start of the period."*
   - **Otomatik onaya geçiş** (HR-REF §3.4/15): bir tipin onay gereği kapatılınca var olan bekleyen kayıtlar bekleyen kalır. Ekran
     sayılarını söyler ve bekleyen izin bloğuna bağlanır (M17-25). Kart seçimi: toplu bir otomatik onay yazılmaz. Karar bir kişinin
     kararıdır (ADR 0009) ve bir ayarın yan etkisi olmamalıdır.
5. **Genel ayarlar ve uyarı.**
   - Ayarlar tarihsizdir (M17-20 seçim 10). Ekran şunu söyler: *"Changes apply to every week that isn't locked, including past weeks."*
     Faz D'den önce kilitli hafta yoktur; cümle Faz D'de değişmez.
   - **Tatil kredisi** bir onay kutusudur, varsayılanı açık (Q69 (a)). Etiketin metni Q89 (a)'nın kuralını söyler (kullanıcı kararı,
     2026-12-21): *"Count public holidays against the weekly contract: each paid holiday in the week, while the person is employed,
     reduces the hours owed by one leave day — once, even if the day is also leave."* Tüketicisi M17-38'dir; Faz C'de hiçbir rakam okumaz. Ekran bunu söylemez, çünkü Faz E aynı sürümde gelmeyebilir; metin
     M17-38'de yeniden okunur.
6. **Kaydetme materialiser'dır.** İlk kayıt altı tip satırını ve ayar satırını ön ayardan yazar, sonra değişikliği uygular; ikisi aynı
   işlemde (M17-20 seçim 9).
7. **İz.** `audit_log` eylemleri: `hr.holiday_added`, `hr.holiday_changed`, `hr.holiday_removed`, `hr.holidays_seeded` (yıl ve sayı),
   `hr.settings_changed` ve `hr.leave_type_changed`. `detail`'de yalnız değişen alanların adı bulunur. Tatil adı da `detail`'e girmez,
   tarihi girer. Tatil kişisel veri değildir; kural, `detail`'in ad taşımaması emsalidir.

**Kapsam.**
- `internal/domain/leave/settings.go`'ya yazarlar (üçüncü göz D8): ayar ve tip kaydı, tatil yazarları, tohumlama. Okuyucu ve
  materialiser M17-22'de doğdu; bu kart onları değiştirmez.
- `db/queries/hrsettings.sql`.
- `internal/handler/hrsettings.go` ve `web/templates/pages/hrsettings.templ`.
- Panel sekmesi: İK ayarları, merkezin *Settings* altında. Sekme kümesinin değişimi `TestPanelChrome_TheShiftsTabIsTheOnlyDifference`'ın
  emsaliyle ölçülür; Faz B'nin kuralı korunur, yalnız merkez görünümüne bir giriş eklenir.
- Rota envanteri: `head-office`; askıda reddedilir.

**Dokunulan dosyalar ve tablolar.** Yukarıdakiler, artı `internal/store/` ve `*_templ.go`. Tablolar: `public_holidays`, `leave_types`,
`hr_settings`.

**Kabul kriterleri.**
- **Tohumlama:** iki kez koşunca ikincisi 0 ekliyor. Bir tatil silinince yeniden tohumlama yalnız onu ekliyor. 2026 için on dört tarih ve
  Kutsal Cuma 2026-04-03. 1999 ve 2101 400.
- **Tatil:** aynı tarihte ikinci canlı satır 409; tarih değiştirme isteği reddediliyor (alan yok, kemer var); silinen satır listede yok.
- **Ayarlar:**
  - sınırlar (bölen 0 ve 8, üst sınır 8, gün sayısı 367) 400;
  - ilk kayıt yedi satırı tek işlemde yazıyor;
  - kayıtsız işletmede ekran ön ayarı gösteriyor ve hiçbir şey yazmıyor.
- **Otomatik onaya geçiş:** bekleyen kayıtlar bekleyen kalıyor; sayı ekranda.
- **Yetki:** şube yöneticisine 403; askıda POST'lar reddediliyor.
- **Audit:** `detail` alan adı taşıyor, değer ve tatil adı taşımıyor (tarama testi).
- **Holding'siz işletme:** panel sayfaları bayt bayt aynı (`TestHoldinglessPanels_AreByteIdenticalToTheGolden`); İK sekmesi yalnız
  merkezin ayar görünümünde.

**D testleri.** —

**Tuzaklar.**
- **Tatil günü saat dilimine bağlı değildir.** `holiday_date` bir `date`'tir ve `workweek.Date` olarak okunur. `timestamptz`'ye çevirmek
  Malta'da bir gün kaydırabilir (HR-REF §3.4/17).
- **Silinmiş tatilin tekil indeksi.** Tekil indeks yalnız canlı satırlardadır (M17-20). Tohumlama `ON CONFLICT` hedefini o kısmi indekse
  yazar.

> **Kart düzeltmesi (2026-12-21, M17-24 yapıcısı).** Karttan sapan ya da kartın açık bıraktığı yerler:
> 1. **"Settings" sekmesi yok; giriş, Account'un yanında bir alt satır.** Panelde *Settings* adlı bir sekme yoktur. İK ayarları
>    `PanelSections`'a **altbilgi** (Footer) satırı olarak, Account'tan hemen sonra girer (*"HR settings"*, `/admin/hr`): altbilgi
>    satırı numarasızdır, üstteki satırları yeniden numaralamaz. Çizim iki bitle sınırlıdır: `HeadOfficeOnly` (şube yöneticisine
>    çizilmez) ve Shifts'in `ShiftsOnly` emsali olan `HROnly` (`PanelChrome.HR`, servis bağlıyken). Bit kapalıyken kabuk M17-24
>    öncesiyle bayt bayt aynıdır, yani `TestHoldinglessPanels_AreByteIdenticalToTheGolden` ve öteki golden'lar **değişmeden** yeşildir.
>    Sekmenin kendi baytlarını `TestPanelChrome_TheHRTabIsTheOnlyDifference` ölçer (iki bağlantı; şube yöneticisinin kabuğu servisle de
>    aynı). Yeni ikon `components.IconHR` palet dışı renk taşımaz.
> 2. **Tatil yazarları ayrı dosyada.** Tip ve ayar yazarları, sayfa okuması ve bekleyen sayımı `settings.go`'dadır; tatil yazarları ve
>    tohumlama `internal/domain/leave/holidays.go`'dadır (`leavePlaces`'ta adlı). Okuyucu ve materialiser değişmedi.
> 3. **Tohumlama satır başına bir ifadedir.** sqlc çok argümanlı `unnest`'i tanımıyor. Yıl, tek işlemde on dört
>    `SeedPublicHoliday` ifadesi olarak yazılır. Her ifadenin `ON CONFLICT` hedefi kısmi indekstir, yüklemi de dahil
>    (`TestHRSettingsQueries_TheirShape`). Hiçbir şey eklemeyen tohumlama `audit_log` satırı da yazmaz.
> 4. **Tatil tarihi de 2000–2100 aralığındadır.** Ekleme formunun tarihi, tohumlamanın yıl sınırıyla aynı aralıktadır (dışı 400).
>    Kart yalnız tohumlamanın sınırını söylüyordu.
> 5. **Tarih değiştirme isteği 400'dür.** Düzenleme formunda tarih alanı yoktur. `date` taşıyan bir düzenleme isteği domain'e
>    gitmeden reddedilir. Kemerler: `HolidayEdit`'te tarih yoktur, sorgu tarihi `SET` etmez, `tappa_app`'ın sütunda UPDATE yetkisi
>    yoktur ve 00144'ün tetikleyicisi her rol için reddeder (`TestHolidayEditDB`).
> 6. **Otomatik onaya geçişin bağlantısı M17-25'te.** Bekleyen izin bloğu henüz yok. Ekran, tip başına bekleyen sayıyı (*"N requests
>    waiting for a decision"*) ve onayı kapatan kaydın sonucunu (*"N requests still wait for a decision."*) söyler. Bloğa bağlantı
>    M17-25'le gelir. Sayım (`CountPendingLeaveByType`) yalnız merkezin okumasıdır: merkezin görünümü birime bakmaz (view.go), bu
>    yüzden işletme çapındaki sayı görünümün tam kendisidir.
> 7. **Değişmeyen kayıt hiçbir şey yazmaz.** Kayıt değişiklik getirmiyorsa (`ErrUnchanged`) işlem geri alınır, ilk kayıtta
>    materialiser'ın yazdığı satırlarla birlikte. Ekran *"Nothing changed."* der. Bu, kayıtsız işletmede ön ayarı aynen kaydetmenin
>    satır doğurmadığının da ölçüsüdür (`TestHRSettingsDB`).
> 8. **İz hedefi.** Tatilde hedef tatilin id'sidir; tipte kodu (`sick` …); ayarda `hr_settings`; tohumlamada yıldır. `detail` yalnız
>    `fields` (alan adları), `date`, `year` ve `added` taşır (`TestSettingsTrail_CarriesNamesNotValues`, `TestHRTrailDB`).
>
> **Kart düzeltmesi (2026-12-21, M17-24 ikinci tur; güvenlik ONAY + iki LOW, üçüncü göz).**
> 9. **Yönlendirme sayı taşımaz.** Tip kaydının yönlendirmesi yalnız kapalı bir kelime taşır (`kept=yes`). *"N requests still wait"*
>    sayısı sayfanın kendi okumasıdır (`HRPage.Pending`), yani uydurulmuş bir bağlantı işletmede olmayan bir sayı çizemez.
>    Tohumlamanın sayısı geri okunamaz, bu yüzden yönlendirmede kalır, ama sayfa onu az önce okuduğu listeyle sınar. `live`, yılın Malta
>    tarihlerinden canlı listede olanların sayısıdır; elle eklenmiş başka bir günün tatili onu büyütmez. *"All … already in the list"*
>    yalnız her Malta tarihi canlıyken çizilir, *"Added k"* yalnız `k ≤ live` iken. Başka her yönlendirmede tohumlama cümlesi çizilmez
>    (güvenlik 3. tur; `TestHRSettings_ThePageSaysWhatTheCardSays`).
> 10. **Adlandırılmış bedel: veritabanında merkez kemeri yok** (güvenlik LOW; migration eklenmedi). `hr_settings`, `leave_types` ve
>     `public_holidays` yazmalarının "yalnız merkez" kuralı Go'dadır. Kural iki kattadır: rota sınıfı (`scopeHeadOffice`) ve domain'in
>     `settingsWriter`'ı (`Actor.Mark`'tan sonra `ActLeaveSettings`, `TestHRSettingsHeadOfficeDB`). `leave_records` üzerindeki
>     Q90 kemerleri gibi bir DB kuralı yoktur. 00144'ün aktör kemeri yazanın işaretli olmasını ister, rolünü değil: `tappa_app`
>     bağlantısıyla işaretli bir şube yöneticisi bu tablolara yazabilir. Yazamamasını sağlayan tek şey Go kodudur. ADR 0052'nin
>     M17-24 notu aynı bedeli yazar.
> 11. **"Bugün" enjekte edilir.** `HRPage`'in yılı `Service.now`'dan gelir (`nil` → `time.Now`). Saat, işletmenin diliminde okunur.
> 12. **Ret cümleleri.** Ayrıştırılamayan bir id'yle silme isteği 400 alır ve kendi cümlesini taşır: *"That holiday could not be read. Nothing was
>     removed; reload the page and try again."* Var olmayan tatil yine 404 ve *"no longer on the list"*. Ekleme formu görüntülenen
>     yılı gizli alanla taşır; 409 ve 400 sayfayı o yıla geri getirir.
> 13. **Ölçümler.** Bekleyen sayımın `submitted` kolu ölçülür, reddedilen, iptal edilen ve onaylanan kayıtların sayılmadığı da
>     (`TestPendingByTypeDB`). Şube yöneticisinin dört yazarı da reddedilir (`TestHRSettingsHeadOfficeDB`). Kayıtsız işletmenin
>     ekranı ön ayarın sayılarını çizer (`TestHRSettings_AnUnsavedBusinessSeesThePresetNumbers`).
> 14. **Entegrasyon (M17-25'ten sonra).** Tip satırının bekleyen sayısı, inceleme sayfasındaki bekleyen izin bloğuna giden bir
>     bağlantıdır (`/admin/review#leave-pending`). İki kart aynı merkez reddini ayrı ayrı adlandırmıştı. Tek sentinel kaldı:
>     `ErrSettingsHeadOffice` (`entitlements.go`), `ActLeaveSettings`'in tek reddi. Adlandırılmış sorgu pini 441'dir (425 + M17-25'in 5'i
>     + bu kartın 11'i).

## M17-25 — İzin ekranları

- **Bağımlılık:** M17-22 (yazma yolu ve uçlar), M17-23 (okuyucu), M17-21 (rozetler, kapı), M17-16 (CLAUDE.md §9 palet istisnası,
  rozet çiftleri), M17-06 (çalışan kartı). Faz B kapanışından sonra yürür.
- **Kırmızı çizgi:** §7 (izin tipinin görünürlüğü, M17-20); §9 (palet istisnası yalnız İK şablonlarında).
- **Araç:** skill `tappa-brand` · **Mercek: iki**
- **Commit:** `feat(panel): show annual leave on the card and decide pending leave`

**Amaç.** Faz C'nin panel yüzleri:
1. **Çalışan kartında yıllık izin bölümü** (HR-REF §3.3.5, §3.3.6).
2. **Hızlı izin bileşeni:** gün modalının izin düğmeleri, rozetleri ve kapı gerekçeleri (HR-REF §3.3.1; PAGES §B.8.4). Bileşen burada
   kurulur, yerleşimi M17-35'tedir.
3. **Bekleyen izin bloğu:** toplu onay ve ret (HR-REF §3.2.5).

**Kart seçimleri.**
1. **Kart bölümü, iki görünüm.** Kart kişinin profil şubesiyle açılır (M17-06). Bölümün kayıt listesi ise M17-20'nin *"bir kaydın
   görünümü"* tanımıyla süzülür (üçüncü göz Y1).
   - **Merkez** (`ActLeaveSettings`):
     - güncel hak (*"N days / year"*), *"Effective from …"* ve geçmiş liste; ilk canlı satır *"Current"* etiketini taşır;
     - ekleme (gün sayısı ≥ 0 tamsayı; etkin tarih zorunlu, varsayılanı bugün) ve satır silme (yumuşak);
     - hak satırı yoksa metin işletmenin varsayılanını söyler.
   - **Şube** (`ActLeaveRead`): salt-okur.
     - Bu yılın ilerlemesi `used / allowance` ve *"N days remaining"*.
     - Kişinin **görünümdeki yıllık** kayıtları. Durum rozetleri palet renklerindedir: bekleyen saffron, onaylı tappa-green, reddedilmiş
       tomato, iptal ink/porcelain. Kaynağın şube sekmesi de yalnız yıllıktır (HR-REF §3.3.6).
     - Sayaç kişinin bütün yılından hesaplanır, görünüm dışı yıllık günler dahil. Kapı aynı sayıyı söyler (M17-22); yıllık izin
       sağlık verisi değildir. Bu adlandırılmış bir bedeldir (M17-20'nin tablosu).
   - **Hastalık ve doğum kartta hiç çizilmez:** ne liste ne sayaç. Sayaçları gün düzenleyicilerinin rozetlerindedir; orada da yalnız
     kişi o gün tam görünümdeyken (M17-17, M17-35).
   - **Q77 (a) metni.**
     - Tam zamanlıda: *"The allowance applies to the whole year — it is not prorated for joiners or leavers."*
     - Tam zamanlı olmayanda: *"Annual leave applies to full-time staff only — this person's allowance is 0."* Kaynağın *"prorated"*
       sözcüğü kullanılmaz (HR-REF §3.4/13).
     - İstihdam tipi boşsa: *"Set the employment type to see the annual allowance."*
   - Yıllık sayaç tek sayaçtır ve planlı etiketleri sayar. İpucu *"Planned or used this year"*.
   - **Q92 (a), kullanıcı kararı 2026-12-21:** punch'lı yıllık günler sayaca girmez ve listede *"Punched"* işaretiyle çizilir. Kabul kriteri aşağıda.
2. **Hızlı izin bileşeni** (`web/templates/components/leavequick.templ`).
   - Girdi bir görünüm modelidir: altı düğme, her biri `{Enabled, Reason}` (M17-21 `Gate`, `Actual` bağlamı); rozetler (değer ve ton);
     etkin kayıt (tip ve durum); yarım ücret uyarısı.
   - Etkin kayıt varken *"Remove"* gösterilir; yoksa düğmeler. Etkin kayıt bekleyense rozeti ⏳ taşır.
   - Gerekçeler kaynağın önceliğiyle tek satırda ` · ` ile birleşir. Tam zamanlıya kalıcı *"Day Off yok"* gerekçesi tekrarlanmaz
     (HR-REF §3.3.1).
   - Bir tık tek günlük bir `Mark` POST'udur (M17-22 ucu). Şube yöneticisinin kredi veren işareti bekleyen doğar (Q90 (b)); bileşen
     sonucu *"Sent to head office for approval."* diye söyler.
   - Bileşen bu kartta şablon testleriyle sınanır (altı düğme × durumlar). Gün modalı yoktur, bu yüzden **Faz D'ye dek gerçek iznin
     panelde bir arayüzü yoktur** (*Liste düzeltmesi* 5; adlandırılmış).
3. **Bekleyen izin bloğu** (`web/templates/components/leavepending.templ`).
   - Merkezin inceleme sayfasında, onay kuyruğunun yanında, yalnız bekleyen izin varken çizilir.
   - Q90 (b) ile şube yöneticisinin her kredi veren izni buraya düşer. Bekleyen izni olmayan işletmenin sayfası bayt bayt aynı kalır
     (golden).
   - Satır başına kişi, tarih ya da aralık, tip, yazan ve doğuşun kökeni (*"Work Hours"* ya da *"Confirmed from the plan"*). Seçili
     satırlar için *"Approve"* ve *"Reject…"*; ret gerekçe ister (1–1000).
   - Sonuç kısmi başarıyı satır başına söyler (`failed` sınıflarının cümleleri; `written_by_you` dahil).
   - Blok yalnız merkezindir ve merkezin görünümü `all`'dur. Okuyucu yine M17-20'nin görünüm fonksiyonundan geçer (tek tanım); satır
     sınırı merkezin `all` görünümünde süzgeçten sonra uygulanır.
4. **Palet istisnası** (üçüncü göz D3).
   - Altı etiketin rozet renkleri M17-16'nın sayılı çiftleridir (CLAUDE.md §9; `tailwind.config.js`'in `hrLabel` bloğu).
   - İstisnanın şablon listesi `hrLabelTemplates`'tir: `internal/handler/dashboard_test.go:1175`, bugün `pages/shifts.templ` ve
     `pages/shiftedit.templ` (M17-17).
     Liste dosya bazındadır; listedeki şablonun her yerinde rozet sınıfı serbesttir.
     - Bu yüzden çalışan kartının şablonu (`pages/employeecard.templ`) listeye **eklenmez**: bütün kartı istisnaya açardı.
     - Etiket rozeti taşıyan izin parçaları kendi bileşen dosyalarındadır ve listeye yalnız onlar eklenir: `components/leavequick.templ`
       ve `components/leavepending.templ`.
     - Kart bölümü etiket rozeti taşımaz (yalnız yıllık, durum rozetleri paletten). Bölüm ayrı bir dosyadadır
       (`components/leavecard.templ`) ve listeye girmez.
   - **Sayaç rozetlerinin tonu istisnada değildir** (ölçüldü `043593ee`: `hrLabel` yalnız altı etiket çiftini ve ziyaretçi yazısını
     taşır). Tonlar paletten gelir: nötr ink/porcelain, kehribar saffron, kırmızı tomato. Yeni renk eklenmez, istisna genişlemez.

**Kapsam.**
- Bileşenler: `web/templates/components/leavecard.templ`, `leavequick.templ`, `leavepending.templ`. Çalışan kartının ve inceleme
  sayfasının şablonları yalnız bileşeni çağırır.
- Handler'lar:
  - kart bölümü `internal/handler/employeecard.go`'nun görünüm okumasına eklenir (Faz A'nın kart kuralı), okuyucusu M17-22'nin `view.go`'su;
  - hak ekleme ve silme uçları;
  - inceleme bloğu.
- Hak yazarları: `internal/domain/leave/entitlements.go` (ekleme ve yumuşak silme; aktör kemeri ve öz-karar kemeri M17-20'de).
- Rota envanteri: hak yazmaları `head-office`, kart bölümü `scoped`, inceleme bloğu `head-office`; yazmalar askıda reddedilir.

**Dokunulan dosyalar ve tablolar.** Yukarıdakiler, artı `internal/handler/dashboard_test.go` (`hrLabelTemplates`), `internal/store/` ve
`*_templ.go`.

**Kabul kriterleri.**
- **Kart bölümü.**
  - Merkezde geçmiş liste ve *"Current"*; ekleme ve silme; negatif gün ve eksik tarih 400.
  - Şubede salt-okur ve yalnız görünümdeki yıllık kayıtlar.
  - Görünüm dışı yıllık kayıt (transfer öncesi şube) listede yok, sayaçta var.
  - Aynı kişinin hastalık kaydı şube görünümünde de merkez görünümünde de kartta yok.
  - Üç Q77 metni, istihdam tipine göre (tam zamanlı, tam zamanlı olmayan, boş).
  - **Q92 (a), kullanıcı kararı 2026-12-21:** punch'lı yıllık gün sayaçta yok ve işaretli.
- **Hızlı izin bileşeni:**
  - LG görünümü: LG-01…06'nın beklenen düğme durumları ve gerekçeleri bileşenin şablon testinde çiziliyor, M17-21'in değerleriyle;
  - etkin kayıt varken *"Remove"*, bekleyense ⏳;
  - gerekçe önceliği;
  - şubenin kredi veren işaretinde *"Sent to head office for approval."*
- **Bekleyen blok.**
  - Yokken çizilmiyor ve sayfa bayt bayt aynı (golden).
  - Varken toplu onay ve ret; kısmi başarı cümleleri; gerekçesiz ret 400; şube yöneticisi bloğu görmüyor.
- **Palet.**
  - `TestBrand_TheHRLabelExceptionStaysInItsSlots`, `TestHRLabels_TheGoCopyEqualsTailwindConfig` ve
    `TestBrand_NoOffPaletteColourInAnySource` yeşil.
  - `hrLabelTemplates` tam olarak dört şablon: `pages/shifts.templ`, `pages/shiftedit.templ` (M17-17) ve iki izin bileşeni.
  - Pozitif kontrol: kart şablonuna bir rozet sınıfı yazınca test kırmızı.
- **ADR 0037:** bağlı yönetici kendi kartında hak ekleyemiyor (Go kapısı ve DB kemeri).

**D testleri.** (LG görünümü.)

**Tuzaklar.**
- **İki görünüm, bir kart.** Kart profil şubesiyle açılır (M17-06), kayıt listesi kaydın görünümüyle süzülür (M17-20). İkisini
  karıştıran bir sorgu, transferden sonra eski şubenin kayıtlarını yeni şubeye açar.
- **Sahte okuyucu.** Bileşen testleri sahte görünüm modeliyle çizer; bir DB testi gerçek okuyucunun aynı modeli ürettiğini ölçer.

> **M17-22'den devir notu (2026-12-21).**
> - Sayaçların ve `Punched` kümesinin dışa açık bir okuyucusu henüz yoktur (`readFacts` paket içidir); kalan hak ve limit göstergeleri bir
>   okuyucu ister.
> - Bekleyen kaydın cümlesi iki yerde farklıdır: M17-22'nin panel ucu *"Saved. It is waiting for head office's approval."* der, bu kartın
>   metni *"Sent to head office for approval."* der. Biri diğerine uyar; bu kart ekranı kurarken seçer ve ikisini tek sabite bağlar.
> - Rozetler, sayaçlar ve kalan hak göstergeleri M17-22'nin kapattığı biti yeniden açmaz: şube görünümlü okuyucu (görünümü `all` olmayan: `permission.HeadOffice` yanlış) hastalık limiti, doğum izni limiti ve ücretsiz izin kilidinin tipli cümlesini hiçbir zaman görmez; aynı
>   bilgiyi taşıyan bir rozet ya da sayı da şubeye çizilmez. Şubeye gösterilen ya da döndürülen her kapı nedeni — düğme, rozet, modal, hızlı izin bileşeni — tek fonksiyondan geçer: `leave.RefusalFor(who, reason)` (M17-22 kart düzeltmesi madde 13).

> **M17-23'ten devir notu (2026-12-21; M17-23 kart düzeltmesi madde 10).** Kart sayacı M17-17'nin dışa açtığı okuyucudan gelir
> (`readFacts` + `gate` + `needOf`'un tek orkestrasyonu, ret `RefusalFor`'dan); rozet ile kart sayacı aynı sayıdır. İkinci bir kural
> kopyası yazılmaz.

> **Devir notu (2026-12-21, M17-17'den) — M17-25.**
> - **Kart sayacı `DayTypes` değildir.** `leave.DayTypes` / `EditorLeave` sayaçları yalnız günün Pazartesi ev birimi okuyucunun
>   `ActLeaveMark` görünümündeyse okur (kapak kişisi kapalı + rozetsiz). Kart profil şubesiyle ve `ActLeaveRead` ile açılır. M17-25,
>   `internal/domain/leave/editor.go`'nun yanına aynı `readFacts` (`editorNeed()`'in okuması: haklar + Q92 (a)'nın punch'ları) ve
>   `leaverules.AnnualFor` / `SickBadge` / `MaternityBadge` üstünde, kapıyı kartın kendi görünümüyle kuran **kardeş** bir dışa açık sayaç
>   yazar; kuralın ikinci kopyası yazılmaz. Hastalık ve doğum sayacı yalnız merkeze (M17-17 ile aynı).
> - **Varlık kâhini.** `DayTypes` var olmayan ya da arşivli kişiye `ErrUnknownPerson`, görünüm dışındakine kapalı + nil der. Kart kişiyi
>   **önce** kendi kapsamıyla kapılar (M17-04'ün kartı); kapılamamış bir çağrı bu farkı göstermemeli.
> - **Görünüm dışı kayıt** düğme ve rozette aynı olgularla sorulur (M17-17 Kart düzeltmesi 3); kart aynı kuralı izler.
> - `hrLabelTemplates` artık dört şablondur (kabul kriteri güncellendi).

> **Kart düzeltmesi (2026-12-21, M17-25 yapıcısı).** Uygulamanın kart metninden ayrıldığı ve kartın açık bıraktığı yerler:
> 1. **`hrLabelTemplates` dört şablondur, üç değil:** `pages/shifts.templ`, `pages/shiftedit.templ` (M17-17 ekledi) ve iki izin bileşeni
>    (`components/leavequick.templ`, `components/leavepending.templ`). Kartın yıllık bölümü (`components/leavecard.templ`) ve kart sayfası
>    listede **yoktur**; durum çipleri paletindir (`.leave-chip--*`). Pozitif kontrol iki kart şablonunu da ayrı ayrı ölçer.
> 2. **Kart sayacı `DayTypes` değildir (M17-17 denetimi).** `DayTypes` sayacı yalnız günün Pazartesi ev birimi okuyucunun `ActLeaveMark`
>    görünümündeyse okur; taşınmadan hemen sonra yeni şubenin kartı boş sayaç gösterirdi. Kart kendi kapısıyla açılır: önce kişi
>    (`ActLeaveRead`, profil şubesi; yoksa ya da görünüm dışıysa tek cevap `ErrUnknownPerson` — oracle yok), sonra aynı `readFacts`
>    (bütün girdiler, Q92 (a)'nın `Punched` kümesi) üstünde `leaverules.AnnualFor` + `AnnualBadge` (`card.go` → `annualBadgeOf`) —
>    `FactsFor`'un Annual'ının aynısı, yani rozetle aynı sayı (`TestAnnualCardDB_TheCounterIsTheEditorsBadge`). `editor.go`'ya ve
>    `dayTypesOf`'a dokunulmadı.
> 3. **Hızlı bileşenin okuyucusu `leave.QuickLeave`'dir** (`quick.go`): `DayTypes` (Actual tarafı) + etkin kaydın id'si ve durumu
>    (`PersonLeave`, aynı `ActLeaveRead` görünümü) — *"Remove"* kaydı adlandırır, bekleyende ⏳. İkinci bir kural kopyası yoktur.
>    **Çağıran kapsam kontrolünü önce geçer** (M17-35'in rotası/ızgarası); `DayTypes`'ın `ErrUnknownPerson` / kapalı-ve-boş ayrımı ancak
>    bu kontrolden sonra görünür.
> 4. **"Current" = Q77 (a)'nın çözümü:** yılın 31 Aralık'ında `workweek.Resolve`'un seçtiği satır (sayacın tavanı). Liste en yeniden
>    eskiye, çözümün kendi sırasıyla (effective_from, created_at, id).
> 5. **Merkez de sayacı ve listeyi görür** (kart yalnız şubeye salt-okur görünüm diyordu); merkezin farkı geçmiş, form ve silmedir.
> 6. **Bekleyen blok betiksiz tek formdur;** cevabı karar POST'unun kendisinin çizdiği inceleme sayfasıdır (`view=pending`) — sonuç
>    adreste taşınmaz (sayfanın kendi kuralı). **Adlandırılmış bedel:** tarayıcıda yenileme formu yeniden gönderir; ikinci karar
>    satır başına *"already decided"* sınıfıyla cevaplanır, hiçbir şey iki kez yazılmaz. Onayda ret kutusunun metni düşürülür (tek form).
> 7. **Bekleyen cümle tek sabittir:** `components.LeaveSentForApproval` = *"Sent to head office for approval."*; M17-22'nin işaret ve
>    onaya-gönderme cevapları da onu söyler.
> 8. **Hak izinin `audit_log` satırı gün sayısını taşımaz:** `entitlement_id`, `employee_id`, sahipte `self_decided` — yalnız id'ler.
> 9. **Arşivli kişinin hakkı değişmez** (`ErrArchived`, 409); bağlı yöneticinin kendi kartında form yerine tek cümle durur.
> 10. **Sorgular:** `GetLeaveCardPerson` (kilitsiz; profil şubesi yalnız kartın `ActLeaveRead` kapısı için — M17-17
>     `GetLeavePerson`'dan şubeyi kaldırdı, kart onu kendi sorgusuyla okur; `employeeLocationReaders`'a K-14 kuralıyla),
>     `ListPersonAnnualHistory` (canlılık süzgeci yok — reddedilen ve iptal edilen kayıt durum çipiyle listelenir;
>     `leaveRecordReaders`'a adıyla), `ListPendingLeave` (LIMIT yok; görünüm Go'da, sınır görünümden sonra), `InsertAnnualEntitlement`,
>     `DeleteAnnualEntitlement` (leave.sql'in tek UPDATE'i: yalnız `deleted_by`; `TestLeaveQueries_CarryTheirOwnTenantPredicate`
>     onu adıyla ve biçimiyle tanır). Envanter 425 → 430 (M17-17'nin 423 → 425'inin üstüne).
> 11. **Adlandırılmış bedel (D1):** ADR 0037'nin Go kapısı ile 00144'ün kemeri testte birbirinden ayırt edilemez — ikisi de `ErrOwnRow`'a
>     eşlenir. `TestEntitlementDB_ALinkedManagersOwnAllowance` kemeri Go kapısını atlayarak ayrıca ölçer; Go kapısının ölçümü ise
>     kemerin varlığında yalnız sonucu (ret, satır yok) görür, hangisinin reddettiğini değil.
> 12. **Ret gerekçesi bugün hiçbir okuyucuya gösterilmez** (`leave_steps.reason` yazılır, okunmaz); blok etiketi bu yüzden yalnız
>     *"Why"*tır. Gerekçeyi kimin göreceği Faz D'nin sorusudur (aşağıdaki devir).
> 13. Sayacın ipucu kartın metnidir: *"Planned or used this year"* (sayacın yılı bugünün yılıdır).
> 14. **Bekleyen blok inceleme sayfasına bir Go bileşeniyle girer (`spikeHead`, `web/templates/pages/reviewview.go`).** templ her
>     düğümün çevresine ayırıcı bir boşluk yazar — hiçbir şey çizmeyen bir `if` ve bir yorum satırı da; `review.templ`'deki koşullu
>     blok, blok yokken bile sayfayı bir bayt uzatıp bayt-aynılık golden'larını kırıyordu
>     (`TestPendingBlock_NothingPendingIsThePageItWas`, `TestScopeGolden_OwnerAndHeadOfficeAnswerAsBeforeTheCard`). `spikeHead`
>     önce `SpikeQueues`'u çizer; yalnız `LeavePending.Shown` doğruysa bir boşluk yazıp bloğu çizer (emsal: `adminview.go`'nun
>     `templ.ComponentFunc`'u). Blok yokken `review_templ.go` tabandan tek satırla ayrılır ve sayfa bayt bayt aynıdır. Görünüm
>     işaretçi değil değerdir (`ReviewView.LeavePending` + `Shown`): §4.7'nin görünüm taraması işaretçiyi okumaz; aynı tarama
>     `code` sözcüğünü reddettiği için satırın izin tipi alanı `Kind`'dır.

> **M17-25'ten devir notu (2026-12-21).**
> - **M17-26 (Faz C kapanışı):**
>   - Kart golden'ı: çalışan kartı her işletmede yeni bir bölüm taşır (`id="card-annual"`); m1704 ve m1706 golden'ları `LeaveScreens`
>     bağlanmadan çizilir, bu yüzden bayt-aynı kaldı. Bağlı kartın golden'ı yoktur; bölüm handler testleriyle sınanır
>     (`TestLeaveCard_ThroughTheCardPage`).
>   - İki yeni POST rotası: `/admin/employees/card/annual` ve `/annual/delete` (`scopeHeadOffice`, `mountWriting`'in ana grubu, askıda
>     reddedilir).
>   - `audit_log`'un `leave.entitlement_added` / `leave.entitlement_deleted` satırları yalnız id taşır (`entitlement_id`, `employee_id`,
>     sahipte `self_decided`); kapanış taraması bu iki eylemi de kapsar.
>   - Kart düzeltmesi 6'nın bedeli: bekleyen bloğun cevabı POST'un kendisidir; tarayıcı yenilemesi formu yeniden gönderir (ikinci
>     karar satır başına sınıf cümlesiyle cevaplanır, iki kez yazılmaz).
> - **M17-24:** bekleyen izin bloğunun sabit çapası `id="leave-pending"`'dir (inceleme sayfasında, yalnız merkeze ve yalnız bekleyen izin
>   varken çizilir); bağlantı `/admin/review#leave-pending`.
> - **Faz D:** reddedilen iznin gerekçesini (`leave_steps.reason`) kim görür — kaydı yazan şube yöneticisi mi, kişi mi, ikisi de mi —
>   karar ister; bugün hiçbir ekran okumaz.

> **M17-24'ten devir notu (2026-12-21).**
> - İK ayarlarının tip satırı tip başına bekleyen sayıyı çizer: *"N requests waiting for a decision"*
>   (`web/templates/pages/hrsettingsview.go` `hrPendingLine`). Onayı kapatan kaydın cümlesi *"N requests still wait for a decision."*
>   dir (`internal/handler/hrsettings.go` `hrDoneSentence`, `case "type"`). Sayı sayfanın okumasıdır (`HRPage.Pending`,
>   `CountPendingLeaveByType`); yönlendirme yalnız `kept=yes` taşır.
> - Bekleyen izin bloğu bu kartla doğar. M17-24, M17-25'ten sonra entegre olurken tip satırının sayısını bloğun çapasına bağladı:
>   `/admin/review#leave-pending` (`hrPendingHref`; `TestHRSettings_ThePendingCountLeadsToThePendingBlock` bağlantıyı ve
>   `components/leavepending.templ`'deki `id="leave-pending"`'i birlikte ölçer). Blok tipe süzülmez; bağlantı bloğun tamamına gider.

## M17-26 — Faz C kapanışı

- **Bağımlılık:** M17-20 … M17-25.
- **Kırmızı çizgi:** hepsi (güvenlik denetimi).
- **Araç:** agent `tappa-security-auditor` · **Mercek: iki**
- **Commit:** `docs(plan): close M17 phase C`

**Kapsam.**
- **Büyük testler bir kez, CI'da** (kullanıcının kuralı, 2026-12-19): tam `-race`, mutasyon seti, `make check`, `make audit`,
  `make check-sandbox`, `make restore-check`. Yerelde yalnız hedefli testler ve saniyelik kapılar.
- **Katalog:** `privCatalogAllowed` dökümden satır satır; altı tablonun etkin yetkisi kartlarla birebir. Ops rollerinin iki izin
  tablosunda yetkisi yok.
- **Append-only aile:** on yedi tablo üç listede; `TestAppendOnlyTablesAreNamedByBothScripts` yeşil.
- **Rota envanteri:** Faz C'nin her rotası sınıflı (sınıflanmamış rota herkese 500).
- **Tarama:** tap yolu, `/v1`, akış, operatör ve sandbox iki izin tablosunu anmıyor. `audit_log` `detail`'i tip ve gerekçe taşımıyor.
- **Goldenlar:** holding'siz ve izinsiz işletmenin panel sayfaları bayt bayt aynı (`TestHoldinglessPanels_AreByteIdenticalToTheGolden`,
  `TestHoldinglessViews_AreByteIdenticalToTheGolden`). Değişen yalnız Shifts'in hücre önceliği (M17-23) ve merkezin İK ayarları girişidir
  (M17-24); ikisi de gerekçeli.
- **`probeLockTimeout`:** M17-20'nin ölçtüğü ilişki sayısı ve gerekiyorsa türetilmiş sabit.
- **Migration numarası:** M16 Faz H'ye karşı yeniden ölçüldü (Faz A kapanışının 5. maddesi); `00144` hâlâ sıradaki mi.
- **Geri alma:** `Down` satırsız veritabanında temiz; satırlı veritabanında 55000. Uygulanmış migration'lar değişmedi.
- **Q92 (a) ve Q93 (a)** (kullanıcı kararı 2026-12-21) her kartta uygulanmış: plan metninde ve testlerde (b) kolu kalmıyor (tarama).
- **Görünüm tanımı:** her izin okuyucusu M17-22'nin `view.go`'sundan geçiyor (tarama; pozitif kontrol: doğrudan `store` çağıran bir sahte
  okuyucu yakalanıyor) ve bu okuyucuların sorgularında `LIMIT` yok.
- **Şablon CHECK'i:** `shift_template_slots`'ta dinlenme dışı `off_code` yok (M17-20).
- **ADR 0052:** *"Faz C kapandı"* notu; Q89–Q93'ün durumu; M17-23'ün hücre önceliği notu yazılmış.
- **CLAUDE.md:** Q91 usulle uygulandı (2026-12-21). Metin kart commit'lerinde önerildi; onaylanan metin ayrı bir `docs(claude)` commit'iyle
  yazılır (Q88 emsali).
- **Sevk:** Faz C `main`'e alınmaz. Kişisel veri kapısı (M16-61, Q13) iki izin tablosunu kapsar.
- **Devir:** Faz D ve E'nin devir notları (aşağıda) yeniden okunur; kapanışta yerini bulmayan bir madde kapanış notuna yazılır.

> **Kapanış hazırlığı (2026-12-21, yapıcı — birleşmemiş kartlara bağlı olmayan maddeler).**
> 1. **Görünüm tanımı:** `internal/db/leaveview_test.go` → `TestLeaveView_EveryReaderAsksTheOneDefinition`, **işlev düzeyinde** (go/ast;
>    üçüncü göz N1, güvenlik LOW-1). `leave_records`'u okuyan bir sqlc ifadesini, `readFacts`'i ya da `getRecord`'u çağıran her işlev
>    `internal/domain/leave`'dedir ve `view.go`'nun tanımını kendisi sorar (`inView`, `lookup`, `viewShows`); dışarıda her okuma kırmızıdır.
>    İstisna tek değildir: kapalı istisna listesi gerekçeli yedi işlevdir — iki sayılan okuma (kapıların olguları `read.go`'nun
>    `readFacts`'i; merkezin tip başına bekleyen sayısı `settings.go`'nun `pendingByType`'ı, yalnız merkez, `ActLeaveSettings`), tek kaydı
>    okuyan ilkel `getRecord` (her çağıranı taranır), çağıranın kapıladığı üç okuyucu (`decideOne`: `Decide` önce her id'yi `lookup`'tan
>    geçirir; `UnitLabels`: shifts'in toplu okuması yalnız `FullView`'un tuttuğu kişileri verir, `internal/domain/shifts/bulk.go`;
>    `heldDays`'in hedef hafta okuması (`bulk.go:677`) kişileri süzmez ve yalnız planlı biti okur — M17-15'in 17 (a) maddesinin adlandırılmış bedeli;
>    `endedBySlices`: plan kolunun kendi birimi) ve kartın kendi kapısı (`AnnualCard`: kişinin profil şubesi üzerinden `ActLeaveRead`,
>    M17-25). Bir kaydın Pazartesi'lerini yalnız `view.go` ve `labels.go`'nun
>    `viewShows`'u yürür. Pozitif kontroller: görünümsüz bir izin okuyucusu, **görünümü başka bir işlevde soran dosyaya** konmuş görünümsüz
>    okuyucu, izin ifadesi çağıran bir handler, görünümsüz `readFacts` ve `getRecord` çağrısı, ikinci bir Pazartesi yürüyüşü, bayat girdiler.
>    Adlandırılmış bedel: çağıranın kapıladığı bir okuyucunun çağıranları taranmaz; gerekçe çağıranı adlandırır. `LIMIT` yarısı M17-20'nin
>    `TestLeave00144_EveryLeaveReadIsLiveAndUnlimited`'indedir.
> 2. **Q92 (a) / Q93 (a):** `internal/db/leavedecisions_test.go` → `TestLeaveDecisions_OnlyTheAArmRemains`. Plan, ADR'ler ve bütün Go
>    dosyaları (testler dahil) (b) kolunu seçim olarak anmaz; kol yalnız soru kaydında (`open-questions.md`, plan tablosunun 33. ve 34.
>    satırları) kalır. (a) kolunu sabitleyen dört test adıyla aranır.
> 3. **Rota envanteri:** her rota zaten iki yürüyüşle kendiliğinden sınanır (cmd/tappa `TestRouteInventory_EveryPanelRouteIsInExactlyOneClass`,
>    `TestSuspensionRoutes_EveryPanelWriteIsGatedOrANamedException`). Aradaki dikiş — yalnız bir seçenekle bağlanan yazma, askı yürüyüşünün
>    görmediği — `internal/handler/routewalk_test.go` → `TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk` ile kapandı:
>    envanterdeki her yazma seçeneksiz panelde sunulur ya da adıyla bir dağıtım seçeneğidir (bugün yalnız canlı QR'ın iki yazması). Sonraki
>    kartın rotası listesiz kapsanır.
> 4. **İzin tabloları yasak alanlarda:** M17-20'nin taraması (`TestLeave00144_EveryLeaveNamingIsOnTheClosedList`) zaten tap yolunu,
>    `/v1`'i, akışı, operatörü ve sandbox paketini kapsıyordu; `cmd/tappa/sandbox.go` ve `nosandbox.go` kapalı alana, operatör, sandbox ve
>    webhook teslimi boşluk-karşıtı okumalara eklendi. `audit_log` `detail`'i: `TestLeaveTrail_EveryWriterHasAClosedDetail` — izin alanı
>    denetim satırını yalnız kapalı listedeki üç yazarla yazar, her biri kendi kapalı ayrıntı tipiyle: `leave.go`'nun `record`'u
>    (`trailDetail`, `TestTrailDetail_CarriesNoTypeAndNoReason`), M17-25'in `entitlementTrail`'i (`entitlementDetail`, yalnız id'ler —
>    `TestEntitlementDetail_CarriesNoTypeAndNoReason`) ve M17-24'ün `trailSettings`'i (`settingsTrail`, alan adları —
>    `TestSettingsTrail_CarriesNamesNotValues`). `hr.leave_type_changed`'in Target'ı düzenlenen tipi adlandırır: işletmenin kataloğudur,
>    kimsenin izni değildir.
> 5. **`probeLockTimeout`:** türetilmiş sabit gerekmiyor. Kapanış 60 ilişki ölçüldü (`tenantsClosureRelations`), 60 × 15 ms = 900 ms <
>    1 s; kalan Faz C kartları (M17-24, M17-25) yeni tenant tablosu eklemez. Kapı 60'ın üstünde adıyla düşer ve o gün sabit türetilir.
>
> **Kapanış (2026-12-21, yapıcı; M17-24 ve M17-25 birleştikten sonra, `1d222d1d` üstünde).** Ayrıntı ADR 0052 *"Faz C kapandı"*
> notundadır.
> 6. **Katalog:** 00144'ün altı tablosunun ve 00142'nin dördünün `privCatalogAllowed` satırları migration'ların GRANT'leriyle sütun sütun
>    aynı (okundu; eşitliği CI'ın katalog testi ölçer). Ops rolleri iki izin tablosuna ulaşmaz: `TestLeave00144_TheOpsRolesReachNoLeave`.
> 7. **Append-only aile:** on yedi tablo, üç listede (migration'lardan türeyen küme, `pg-restore-verify.sh`, `redline-check.sh`) aynı;
>    Faz B ve C'nin dördü içinde.
> 8. **Migration numarası:** Faz C yalnız 00144'ü kullanır; `origin/main` 00117'de, çakışma yok; birleşme tabanından bu yana yalnız
>    eklemeler (uygulanmış migration değişmedi). M16 Faz H'nin 00118–00121'i `deploy/README.md`'nin maddesidir: Faz H'nin dosyaları
>    gerekirse 00160+'ya (madde güncellendi).
> 9. **Geri alma:** `TestLeave00144_TheDown` (satırsız temiz, satırlı 55000, `tappa_app` 42501, Up yeniden). Yalnız `leave_steps` satırı
>    olan vaka yok, çünkü o satır `leave_records` olmadan var olamaz (FK).
> 10. **Şablon CHECK'i:** `shift_template_slots_off_code_is_a_rest_label` (00144), `TestLeave00144_ATemplateKeepsTheRestLabelsAlone`.
> 11. **Goldenlar:** Faz C'de golden verisi değişmedi; holding'siz panel goldenları bayt aynı. Golden'ın dışında çizilen gerekçeli
>     değişiklikler: Shifts'in hücre önceliği (M17-23), İK ayarları sekmesi (M17-24, `HROnly`), kartın yıllık izin bölümü ve bekleyen blok
>     (M17-25; bağlı kartın golden'ı yok).
> 12. **M17-25'in devri:** iki POST rotası (`/admin/employees/card/annual`, `/annual/delete`) `scopeHeadOffice` ve `mountWriting`'de;
>     envanter kontrolü (madde 3) onları listesiz kapsar. Hak satırlarının ayrıntısı taranır (madde 4). Yenilemenin bedeli (bekleyen
>     bloğun cevabı POST'tur, yenileme formu yeniden gönderir; ikinci karar sınıf cümlesiyle cevaplanır, iki kez yazılmaz) adlandırılmış
>     bedel olarak kalır.
> 13. **M17-24'ün devri:** tip satırının bekleyen sayısı bloğun çapasına bağlı (`TestHRSettings_ThePendingCountLeadsToThePendingBlock`);
>     tatil bölümünün uyarısı M17-38'in maddesidir.
> 14. **Kişisel veri kapısı:** kapalı; `deploy/README.md`'nin maddesi iki izin tablosunu ve hak satırlarını (`annual_leave_entitlements`)
>     adlandırır.
> 15. **Devir:** Faz D ve E'nin notları yeniden okundu; her madde bir kartta. Yerini bulmayan tek madde reddedilen iznin gerekçesini kimin
>     göreceğidir (`leave_steps.reason`, M17-25'in devri): Faz D'nin başında soru olarak açılır.
>
> **Kapanışa kalan:** büyük testler kapanış koşusunda (CI), `tappa-security-auditor` denetimi (koordinatör), CLAUDE.md'nin onaylı metninin
> ayrı `docs(claude)` commit'i (Q91) ve `scoped-access.sql`'in izin istisnası (kullanıcı adımı).

**D testleri.** —

# Faz D — Work Hours ve tek hesap yolu (kart listesi; ayrıntı faz başında)

> **Ayrıntı yazıldı (2026-12-22, Faz D açılışı).** Kartlar tablonun, *Liste düzeltmesi*'nin ve devir notlarının altındadır; tablo
> kapsamı ve D testlerinin yerini sabitlemeye devam eder, ayrıntıyla çelişirse kart geçerlidir. Bu bölümün `file:line` atıfları
> **`bd3146a9`**'a göredir; yapıcı kendi turunda yeniden okur. Okunan kaynak bölümleri: HR-REF §1.1.6, §1.2.6, §1.3.2/7, §1.5,
> §2.2, §4.1–§4.7, §5.1, §5.3; PAGES §B.1–§B.14, §D.1–§D.5, §D.12.
>
> **Faz D'nin ADR'si: [ADR 0053](../adr/0053-calisilan-saat-kilidi-ve-parity-yayini.md) — *Kabul edildi* (2026-12-22; aynı gün önerildi).** Hafta kilidinin
> deposu (append-only olay), anlık görüntü (yalnız sayı; izin tipi ve gerekçe yok), geç kayıt sayacı, birim advisory kilidi ve kilit
> sırası, kilidin durdurduğu ve durdurmadığı yazmalar, yayın anahtarı (Q73 (b), cevaplandı 2026-12-22). Numara 2026-12-22'de bütün yerel ve uzak
> dallarda ölçüldü (son ADR `0052`). M17-27 ve M17-28 kabulü beklemez (M17-28 yalnız ADR 0053 §2.4'ün sırasına uyar); M17-29'dan
> itibaren kartların bu kabul kapısı 2026-12-22'de kalktı. Kart düzeyindeki uygulama kararları (iptal tablosu, iş günü tabloları) ADR 0052'ye tarihli
> *"M17-NN uygulama notu"* olarak eklenir; kilit ve yayın kararları ADR 0053'e.
>
> **Bağlayıcı cevaplar.**
> - **Q95 (a), koordinatör kararı 2026-12-22** (kullanıcının verdiği yetkiyle; kullanıcı bilgilendirilir ve kararı yeniden açabilir):
>   reddedilen iznin gerekçesini (`leave_steps.reason`) kaydın yazarı (kayıt onun görünümündeyse), merkez ve sahip görür; `RefusalFor`
>   değişmez. Uygulayan kart M17-35.
> - **Q96:** usulle uygulandı — Faz D'nin CLAUDE.md metni kart commit'lerinde önerilir, onaylanan metin ayrı `docs(claude)` commit'iyle
>   yazılır (Q88, Q91 emsali).
> - Faz C'den gelenler aynen bağlar: **Q70** (punch izni geçer, gün uyarı taşır), **Q92 (a)** (punch'lı izin günü kredi vermez; kredi
>   M17-38'in), **Q93 (a)**, **Q90 (b)**.
>
> **Faz D'nin açık soruları** (`open-questions.md`): **Q64** (talep kartının parity koşulu, §9) → M17-33 ve yayın (M17-37) — **(a), cevaplandı (kullanıcı, 2026-12-22; üretim teyidi alındı — özellik üretimde kapalı kalır, parity listesi boş; açılması ayrıca sorulur)**;
> **Q100** (kademenin şube/departman düzeyi neyden okunur; öneri (a) günün birim ataması; üçüncü göz turunda doğdu) → M17-28; M17-33'ün
> hazırlığında açılan **Q101–Q108** cevaplandı (koordinatör, 2026-12-22, kullanıcının verdiği yetkiyle; önerilerin hepsi). **Cevaplandı (2026-12-22, koordinatör, kullanıcının verdiği yetkiyle):** **Q73 (b)**
> (yayın anahtarı env/Secret işletme listesi, `TAPPA_PARITY_TENANTS`) → M17-32; **Q74** (`/v1/timesheets` alanları kalır, parity
> anlamları rehberde iki dilde) → M17-32; **Q76 (a)** (şube anında iptal eder) → M17-29. Açılışta doğan üç soru aynı gün cevaplandı
> (koordinatör, kullanıcının verdiği yetkiyle, 2026-12-22; kullanıcı bilgilendirilir ve yeniden açabilir): **Q97** — ADR 0052 K4
> (kullanıcı kararı 2026-12-09) uygulanır, tonlar WCAG'a göre ayarlanır, çalışılan saat çipi palette kalır → M17-34; **Q98 (a)**
> (departman biriminin punch kümesi) → M17-31 (fonksiyonun doğduğu kart), M17-34; **Q99 (b)** (şube kapsam dışı lokasyonun dakikasını ve
> adını görür, punch satırını görmez — kişisel veri için en dar görünüm) → M17-34, M17-35, M17-36. Açık sorular öneriyle kayıtlıdır ve
> kartlar önerilen varsayılanla yazılır. Başlama kapısı yoktur: M17-27 ve M17-28 hiçbir soruyu beklemez. **Birleşme kapıları** ayrıdır:
> bir kart önerilen varsayılanla yazılabilir ama sorusu cevaplanmadan birleşmez — Q100 → M17-28; Q64 (a) cevaplandı (kullanıcı, 2026-12-22; üretim teyidi alındı — özellik üretimde kapalı kalır, parity listesi boş; açılması ayrıca sorulur) → M17-33 ortak dala birleşebilir, üretim kapısı M17-37'dedir.
>
> **Migration.** Faz D'nin migration'ları M17-28 (iş günü tabloları + sıcak tablo dosyaları), M17-29 (iptal tablosu) ve M17-31 (kilit
> olayları ve görüntü + yazma yollarının kilit kemerleri) kartlarındadır; adaylar **`00160`'ten** başlar. Ölçüm (2026-12-22): bütün yerel
> ve uzak dallarda son dosya `00144`. M17-03'ün sıra kısıtı aynen geçerlidir; M16 Faz H M17'nin son dosyasından sonraya yeniden
> numaralanır. Numara her kart açılırken yeniden ölçülür; kartlar numara vermez.
>
> **Test adı kuralı.** Bu bölüm yalnız var olan testleri adlandırır; yeni testler tarif edilir, adlarını yapıcı koyar.
>
> **Kartlar arası kararlar (FD-1 … FD-21; kartlar bunlara `FD-n` ile atıf yapar).**
> - **FD-1 — yayın anahtarı.** Tek fonksiyon (ör. `parity.On(tenant)`), yapı alanıyla enjekte; ilk tüketicisi M17-29. Biçim Q73'ün
>   önerisiyle (b): env işletme listesi (ad önerisi `TAPPA_PARITY_TENANTS`; bozuk değer açılışta panic, boş = hiçbiri); M17-32 kesinleştirir.
>   Listenin değeri repoya yazılmaz (depo herkese açıktır; işletme kimlikleri müşteri izidir): ilk değer ve sonraki her değişiklik bir k8s
>   Secret'ından ya da GitHub `production` ortamından gelir, `deploy/k8s/05-config.yaml`'a girmez.
>   Anahtarı kapalı işletmede Work Hours çizilmez, iptal ve kilit yazılmaz, okuyucular bayt bayt bugünkü gibidir (ADR 0053 §2.6).
> - **FD-2 — kilit deposu.** Append-only olay: birim (`location_id`, NULL'lanabilir `department_id`), `week_start` (Pazartesi CHECK'i),
>   `lock`|`unlock`, aktör `NOT NULL` + bileşik FK, `created_at` yalnız DB varsayılanı. Durum en yeni olaydır; kilitliyi kilitlemek ve
>   açığı açmak satır yazmaz. Her hafta kilitlenebilir, gelecek dahil. Yalnız merkez (`ActWeekLock`). (ADR 0053 §2.1)
> - **FD-3 — görüntü.** Kilit olayının aynı işlemde yazılan çocuk satırları, yalnız sayı: kişi × gün birimin dakikası ve ev satırında
>   elsewhere dakikası; kişi × hafta toplam ve okunan ham satır sayısı (`rows_seen`). İzin tipi, gerekçe, ad, kod yok. Kredi veren izin
>   günü sayısı, planlı dakika ve Fixed/Overtime Faz D görüntüsünde **yoktur**; Faz E ekler (M17-38, M17-39). **Kilitli haftanın tek
>   kuralı:** rakamlar görüntüden; görüntüde olmayan ama geç satırı olan kişi canlı rakamla, *"kilitten sonra"* işaretiyle çizilir ve
>   footer toplamına girmez; dışa aktarım aynı kuralla (görüntünün satırları + geç kayıt satırı); kişi kartının tablosu kilitli haftanın
>   günlerini görüntüden okur. Kilit bayrağı, rozetler, izin rozetleri, modal listesi ve geç kayıt sayacı canlı. Yeniden kilit yeni
>   görüntüdür. (ADR 0053 §2.2)
> - **FD-4 — geç kayıt sayacı.** Kişi başına: Σ max(0, canlı ham satır(p) − `rows_seen`(p)), görüntünün kişileri üzerinden, FD-10'un ham
>   kümesiyle; görüntüde olmayan kişinin bütün ham satırları geçtir. Metin *"N records arrived after the lock"*; sayı satır adlandırmaz.
>   Ziyaretçinin iki kenarı adlandırılmış bedeldir: haftaya giren satır sahte bir geç kayıt sayılır, çıkan satır gerçek bir geç kaydı
>   maskeleyebilir. İlk taslağın *"`created_at` kilitten sonra"* ölçütü yarışlıdır ve elendi (M17-31 seçim 5, ADR 0053 §2.3).
> - **FD-5 — birim anahtarı ve sıra.** `hashtextextended('hr-unit:' || tenant || ':' || location || ':' || coalesce(department::text,
>   '-'), 0)`; yazarlar paylaşımlı, `tenant.Unit.Key()` bayt sırasıyla, işlemin ilk ifadesi olarak (`Actor.Mark`'tan önce); kilitleyen
>   özel alır ve tap'in envanteriyle çakışan hiçbir kilit almaz. Sıra: birim anahtarları → `'leave:'` → `'punch-decision:'` →
>   `LockEmployeeForTap` → satır kilitleri (`'shift-plan:'` yalnız plan yazmalarında ve onlar birim anahtarı almaz). M15-05'in *"kişi
>   kilidi ilk ifade"* değişmezi manuel ve talep yolunda değişir — adlandırılmış, M17-31 yeniden ölçer. Tap anahtara girmez. (ADR 0053 §2.4)
> - **FD-6 — kilidin durdurduğu yazmalar.** Manuel kayıt; dokunuş ve manuel `flag` kararı; talep onayı ve reddi; iptal; izin `Mark`,
>   `Confirm`, bekleyen ya da onaylı kaydın `Cancel`'ı, `Decide`; iş günü yazmaları (erimin tamamı); `Staff.Move`. DB kemeri beklemeden
>   reddeder; `transactions`'ınki `WHEN (NEW.channel = 'manual')`, `leave_records`'unki `WHEN (NEW.origin <> 'shift_plan')` taşır,
>   `leave_steps`'inki `plan_entry_id`'si dolu adımı ve **güncel durumu hâlâ `planned`** olan kaydın (`born_status = 'planned'` ve
>   `submitted` ya da `approved` adımı yok) iptal adımını geçirir; `Confirm` edilmiş planlı kayıt kemere girer. **Plan yazmaları kilidi kontrol etmez
>   ve birim anahtarını almaz** (*Liste düzeltmesi* 1). **Durdurulmayan iki yazma daha (2026-12-22):** planlı kaydın `Cancel`'ı (*"Remove"*;
>   kayıt plan etiketidir, kredi vermez; kilitli haftada reddedilen onu gerçeğe çeviren `Confirm`'dur) ve `Staff.Add` (kişinin ilk atama
>   satırı; geçmiş haftaların hiçbir çözümünü değiştirmez — M17-31 seçim 12). Her hafta kilitlenebildiği için (gelecek hafta dahil) bu
>   ayrım gereklidir. (ADR 0053 §2.5)
> - **FD-7 — punch'ın haftası ve birimi.** Hafta okuma anı iş gününün (M17-28) ISO haftasıdır; kilit birimi kişinin o Pazartesi'deki ev
>   birimidir (`UnitsOn`). Birimsiz kişi kilitten etkilenmez.
> - **FD-8 — iptal.** `transaction_voids`: kayıt başına tek satır, gerekçe zorunlu (sınırda doğrulanır, loglanmaz; audit `detail`'i yalnız
>   kimlik), `voided_by` `NOT NULL` + bileşik FK, `created_at` DB varsayılanı. Kemerler: holding satırı, öz-iptal, aktör, kilit. Toplu
>   iptalde var olmayan ya da kapsam dışı id bütün partiyi aynı 404 ile düşürür; kilitli haftadaki satır satır başına *"failed"*. Q76'nın
>   varsayılanı (a).
> - **FD-9 — manuel ret notu.** `transaction_reviews.note`, isteğe bağlı; kaydın geçmişinde görünür, loglanmaz, audit `detail`'ine girmez.
> - **FD-10 — sayılabilir küme.** İptal edilmemiş; `ok` dokunuş, onaylı `flag`, `ok` ya da onaylı manuel; practice değil. Bekleyen ve
>   reddedilmiş listelenir ve ham sayıya girer, hesaba girmez. `reject`, `ignored`, practice ve iptal edilmiş ham sayıya da girmez.
> - **FD-11 — Q70 işareti.** Çağıran gün başına *"okuyanın görünümünde canlı bir izin kaydı var"* bitini verir; motor bit ∧ sayılabilir
>   punch > 0 iken işaret üretir. Görünüm dışı kayıtta bit gelmez (Y2a). Q92 (a): kredi M17-38'in.
> - **FD-12 — `Awaiting`.** İş günü başına parity(sayılabilir ∪ bekleyen) − parity(sayılabilir), alt sınır 0.
> - **FD-13 — iş günü tabloları.** Append-only, yalnız başlangıç taşıyan satırlar; aynı güne yeni satır çözücünün kuralıyla kazanır;
>   istisnanın kaldırılması kesimi NULL bir satırdır; değer aynıysa yazılmaz. Kademe düzeyleri tarihlidir, geçişte bugünkü değerle
>   başlangıç satırı alır ve *"bu günden itibaren"* yazılır; kişi geçmişi geçmiş bir günden başlayabilir (erim kilitle denetlenir). Şube
>   ve departman düzeyi o günün birim atamasından — varsayılan (a), Q100'e bağlı (*Liste düzeltmesi* 6). Fail-soft.
> - **FD-14 — Q95 (a).** Reddedilen iznin gerekçesini kaydın yazarı (kayıt görünümündeyken), merkez ve sahip görür; okuma `view.go`'nun
>   tek tanımından; `RefusalFor` değişmez; loglanmaz. Gösterildiği yerler: M17-35'in izin bölümü (seçim 7) ve çalışan kartının yıllık geçmişi (M17-36 seçim 13).
> - **FD-15 — Work Hours rotası.** Kapsamlı sınıf (`ActWorkHours`); kilit düğmesi yalnız merkeze; şube aynı paneli sabit sütunlarla, sayfa
>   düzeyi kilit bandıyla ve salt okur *"Day starts at"* ile görür.
> - **FD-16 — XLSX şubeye açık** (*Liste düzeltmesi* 5); filtresiz bütün personel dışa aktarımı M17'de yok.
> - **FD-17 — Faz E sütunları** (*Liste düzeltmesi* 4).
> - **FD-18 — migration numaraları** kart açılırken ölçülür; kartlar *"aday"* der (yukarıda *Migration*). **Sıra notu (2026-12-22):**
>   M17-29'un 00147'si M17-28'den **önce** birleşir (M17-28 Q100'ü bekler); M17-28'in migration'ları birleşme anında var olan en yüksek
>   numaranın üstüne yeniden numaralanır.
> - **FD-19 — holding.** Alan `coalesce(location_id, site_location_id)`; eş mekânın adı yalnız `holding_site_locations` ile; holding satırı
>   iptal edilemez.
> - **FD-20 — CLAUDE.md satırları** Q96'nın usulüyle.
> - **FD-21 — yürütme sırası** (*Liste düzeltmesi* 7).

| Kart | Başlık | Kapsam (tek satır) | Kaynak | D testleri | Mercek |
|---|---|---|---|---|---|
| M17-27 | Parity motoru (saf) | ±24 sa genişletilmiş okuma; sayılabilir küme (`ok` + onaylı `flag` + `ok`/onaylı manuel; bekleyen, reddedilen ve iptal edilen hesaba girmez — iptal edilen gün listesinde de görünmez, Ç3; `reject`, `ignored` ve practice hiç girmez); 5 dk süzgeci ve out→in istisnası (**durum = kaydedilen yön**, `transactions.type`, çalışanın seçimi dahil; ADR 0052 K1 yorumu, kullanıcı onaylı 2026-12-09); parity; çapraz alan (**alan = `coalesce(location_id, site_location_id)`**, ikisi de yoksa boş — ADR 0052 K1); iki uyarı; ham ve bekleyen sayılar; yalnız bekleyen olan gün için boş kova; Tappa'nın `Awaiting` tanımı parity'de (öneri: sayılabilir ∪ bekleyen kümesinin parity'si eksi sayılabilir kümenin parity'si, alt sınır 0) | HR-REF §4.2.2, §4.3.2–§4.3.4, §4.7/1, §4.7/7–8 | DD-01…04, WH-01…17, RW-01…12 | iki |
| M17-28 | İş günü geçmişi ve istisnası; dokunuş anı çözücüsü | şema; yazım (yerinde güncelleme, bölme, değer zaten aynıysa yazmama, ters aralık yok); çözücü (istisna › geçmiş › kademe); erim hesabı; **kademe tarihlidir** (kullanıcı kararı 2026-12-09, ADR 0052 K2): işletme, şube ve departman düzeyindeki `day_cutoff` değişikliği *"bu günden itibaren"* tarihli bir kırılma noktası olarak saklanır — **kademe düzeylerinin de tarihli geçmiş tabloları** bu kartın şemasıdır; geçişte her düzeye bugünkü değeriyle bir başlangıç satırı; geçmiş günler ve kilitli haftalar kaymaz, kademe yazmasının kilit kontrolü erimi kapsar; dakika çözünürlüğü korunur; kişi düzeyindeki `employees.day_cutoff`'un kişi geçmişiyle ilişkisini kart yazar; kademenin atamadan mı profilden mi okunduğu M17-08 tuzağıdır; **iki tablo tap yolunda okunur → sıcak tablo kuralı** (`lock_timeout`, ayrı dosyalar); **fail-soft korunur**: okunamayan ya da bozuk değer "iş günü yok" sayılır, uydurulmuş bir kesim değil (`internal/domain/checkin/checkin.go:1712-1717`'nin deseni); `tappa_app` ile koşan bir checkin DB testi eksik GRANT'i yakalar; **öz-yazma iki katmanda reddedilir**: bağlı yönetici kendi satırına geçmiş/istisna yazamaz, kendi `employees.day_cutoff`'unu değiştiremez — alan kapısı **ve** iki tabloda birer `BEFORE INSERT` tetikleyicisi (ADR 0037 §4'ün deseni, ADR 0052 Ç3), sahip `self_decided`; yazma yalnız sahip ve merkeze açık (M17-03); kilit erimi M17-31 gelince; tap motorunun yön kuralı aynı çözücüyü okur, geçmiş ve istisna yokken sonuç bugünküyle aynı; CLAUDE.md §5 iş günü paragrafı | HR-REF §1.1.6, §1.2.6, §4.1.3, §4.3.1, §4.6, §1.5/4–5, §4.7/2–4 | BD-01…05, SDH-01…09 | iki |
| M17-29 | İptal kaydı | append-only tablo (kayıt başına tek satır, gerekçe zorunlu, `voided_by` `NOT NULL` + `admin_users`'a bileşik FK, ne zaman); tekil ve toplu iptal; **toplu iptalde kapsam dışı ya da başka tenant'ın id'si "yok"tan ayırt edilemez** (aynı "failed" sınıfı) ya da **bütün parti düşer** — kart birini seçer, ikisinde de varlık sızmaz; kilitli haftadaki punch "failed"; `audit_log`; **öz-iptal iki katmanda reddedilir** (alan kapısı + iptal tablosunda `BEFORE INSERT` tetikleyicisi, ADR 0037 §4; sahip `self_decided`); **holding satırı iptal edilemez** — iptal tetikleyicisi `site_tenant_id IS NOT NULL` satırı reddeder (`site_punches` append-only, tek yazarı `holding_feed`, `00112`; *kullanıcı onaylı (2026-12-09)*); **bekleyen `flag` satırının iptali** onu kuyruktan düşürür, iptal edilmiş satır onaylanamaz (karar ifadesi ve tetikleyici iptal edilmiş satırda sıfır satır ya da ret); iptal edilen punch gün modalının listesinde görünmez, geçmiş ve audit görünümünde görünür (Ç3); **bedel:** iptal parity'de saati artırabilir (ADR 0052 Ç3) — testte bir vaka; dört göz alternatifi *Açık sorular* #17; CLAUDE.md §5 *"Manuel kayıt"*ın iptal cümlesi | HR-REF §4.1.1, §4.2.2, §4.2.3, §4.6; PAGES §B.8.7, §B.14/6 | — | iki |
| M17-30 | Gün modalında manuel kayıt, onay ve ret arayüzü | *(sınır: Liste düzeltmesi 8 — diyalog, Approve/Reject ve önerinin Accept'i bu kartta; iptal ve önerinin hesabı M17-35'te)* **kural M17-50'dedir** (onay yetkisi olmayanın satırı `flag`, dört göz, holding); bu kart yalnız arayüzü taşır: *autoApprove* seçeneği onay yetkisi olana (PAGES §B.14/5; düğme *"Save for review"* → *"Save"*), lokasyon formdan ve **yalnız kapsam içinden** seçilir (bugün profil şubesi, `transactions.sql:596`), kilit iş gününün haftasından okunur (Pazartesi 03:00 çıkışı önceki haftadır), gece ipucu, onay ve ret düğmeleri (dokunuş ve manuel `flag` ayrı yetkiyle); `MaxBackdate` (90 gün, `manual.go:218`) kalır | HR-REF §4.2.3; PAGES §B.8.7, §B.9, §B.14/5 | — | iki |
| M17-31 | Hafta kilidi, anlık görüntü, kilit öncesi liste | birim × ISO hafta; kilit ve açma olayları append-only (kart ölçer); kilit anında görüntü; yeniden kilit yeniden dondurur; **geç kayıt sayacı** *"kilitten sonra N kayıt geldi"*, her hafta kilitlenebilir (*kullanıcı onaylı (2026-12-09)*); **phantom'suz TOCTOU:** kilit birim başına advisory kilide bağlanır — kilit kontrolü yapan her yazma etkilediği her birimin `(tenant, birim)` anahtarını paylaşımlı alır (birim kimliği sırasıyla), kilitleme/açma özel alır, K2'nin açık uçlu erimi erimdeki bütün ev birimlerinin anahtarını alır; **kilit sırası (değişmez değişikliği, adlandırılmış) — ölçü:** birim kilidini bekleyen hiçbir işlem o anda tap'in alacağı **herhangi** bir kilitle çakışan bir kilit tutmaz; **somut kural:** kilit kontrolü yapan her yazma (manuel kayıt, onay ve ret, talep kararı, iptal, izin, iş günü geçmişi, `MoveEmployee`, ileride `/v1`'in atama yazması) birim kilidini işlemin **ilk ifadesi** olarak alır — herhangi bir INSERT, UPDATE ya da `FOR …` okumasından önce; **tap'in aldığı kilitlerin envanteri** (kart yeniden ölçer ve eksiği ekler): kişi kilidi (`LockEmployeeForTap`, `internal/domain/manual/manual.go:817-829`, `internal/domain/claim/decide.go:279`); `tags` `FOR UPDATE` (`AdvanceTagCounter`, `db/queries/tags.sql:33-38`); feed sayaçları, kendi ve saha (`00049:15-17`; `transaction_reviews` INSERT'inin AFTER tetikleyicileri `transaction_reviews_punch_feed` `00049:330` ve `transaction_reviews_holding_feed` `00046:387` aynı sayaçları kilitler — sayaç kilidini tutan bir onay birim kilidini bekleyemez); `holding_site_gate`'in üyelik satırları (`FOR SHARE`, `internal/domain/checkin/checkin.go:1894`, `:1918`); sahanın `tenants` satırı (`KEY SHARE`); `transactions`'ın her FK ebeveyni üzerinde `FOR KEY SHARE` (`tags` `00005:153-155`, `employees` `00005:156-158`, `locations` `00005:159-161`, `departments` `00005:162-164`, `policy_versions` `00008:127-129`, `tenants` `00005:51`); aktivasyon dokunuşunun `employees` üzerindeki `FOR NO KEY UPDATE`'i (daveti tüketen `UPDATE employees`, `db/queries/invites.sql:251-253`); dolayısıyla bu satırlarda `FOR NO KEY UPDATE`'ten güçlü her kilit (ör. `LockEmployeeForAPI`'nin `FOR UPDATE`'i, `db/queries/employees.sql:1132-1146`) — bu, manuel ve talep yolunda M15-05'in *"kişi kilidi ilk ifade"* değişmezini değiştirir; o değişmezin gerekçesi `created_at` sırasıdır (düzeltme ile dokunuşun sınıflandırması), kart bunu yeniden ölçer ve yazar; haftayı kilitleyen işlem hiçbir kişi kilidi ve envanterdeki kilitlerle çakışan hiçbir kilit almaz, böylece tap → kişi kilidi → birim kilidi zinciri oluşmaz; DB tetikleyicisi kemeri `pg_try_advisory_xact_lock_shared` ile **beklemeden** reddeder ve tanımda **`WHEN (NEW.channel = 'manual')`** taşır; **test "beklemez"i ölçer:** kilit (özel) tutulurken sınırlı sürede commit eden dokunuşlar: (1) eşzamanlı `nfc`/`qr`/`qr_live` INSERT'i; (2) **aynı kişi için bekleyen bir manuel yazma varken** gelen dokunuş; (3) bir yönetici yazması birim kilidini beklerken aynı kişinin `employees` satırına gelen dokunuş; (4) bir **onay** birim kilidini beklerken aynı tenant'ın — holding'de sahanın da — `ok` dokunuşu (feed sayacı ve holding kapısı yolu); dördünde de dokunuş sınırlı sürede commit ediyor ve 55P03 yok (§4.6); **anahtar biçimi:** birim anahtarı ad önekli (ör. `'hr_unit:' || tenant || ':' || unit`) ya da iki tamsayılı `pg_advisory_xact_lock(int4, int4)` biçimindedir, `LockEmployeeForTap`'in öneksiz `"<tenant>:<employee>"` biçimiyle (`db/queries/transactions.sql:233`) çakışmaz; kilidi durduran yazmalar (Ç5'in listesi); `MoveEmployee`'nin birim kilidi (M17-08'in notu); kilit çalışanın Pazartesi itibarıyla **ev biriminin** kilididir; kilit öncesi liste | HR-REF §4.1.4, §4.4.4, §4.7/13; PAGES §B.6, §B.14/1–2 | SDH-10 | iki |
| M17-32 | Tek hesap yolu geçişi + CLAUDE.md §5 | panel raporu, anomali, CSV, `/v1/timesheets` (+ rehberin iki dili; ADR 0052 açık konu 11) ve `OwnHours` tek fonksiyondan, işletme başına anahtarla; anahtar kapalıyken çıktı bayt bayt aynı; **yönle kalan varlık okuyucuları adlandırılır ve ölçülür** (`internal/domain/ledger/floor.go`, `internal/domain/tenant/presence.go` — ADR 0052 K1): parity "açık" ile zincir "içeride" arasındaki fark sayılır, gerekirse ayrı soru; ADR 0011, 0032, 0045 ve 0046'ya notlar; yayın anahtarının biçimi kullanıcıya sorulur (aşağıda); M17-09 notu: `ledger.WeekOf` Pazartesi'yi gece yarısı `time.Date` ile kurar — gece yarısı saat değiştiren dilimlerde pencere kayar (ölçüldü: America/Sao_Paulo 2018-11-04 ve America/Havana 2026-03-08'de `From` Pazartesi 23:00, 23 saat geç; Malta'da doğru), `workweek.WeekAt`'e geçer | HR-REF §4.7/10; ADR 0052 K1, §6 | (WH ve RW uçtan uca) | iki |
| M17-33 | Talep kartı parity'de | ADR 0052 açık konu 3'ün cevabına göre çapa ve gösterim koşulu; ADR 0032 Faz C ve ADR 0050 K-1 (uygulama girişi) aynı çapayı kullanır; CLAUDE.md §5 ve gerekirse §9 | ADR 0032 §C.1, §C.3 | — | iki |
| M17-34 | Work Hours grid'i | satır kümesi (Pazartesi itibarıyla ev kadrosu ∪ dokunanlar, istihdam süzgeci); hücre önceliği (punch izni geçer; planlı izin işaretli); köşe rozeti (bekleyen › ≠2/4 › normal); inceleme halkası; elsewhere kutusu (eş mekân adı yalnız mevcut `holding_site_locations` ile); footer; zebra; sütun menüsü; kilit düğmesi ve bandı; şube görünümü (görüntülenen birim kapsamda olmalı; ziyaretçi satırı yalnız bu birimin punch'larıyla görünür — HR-REF §4.3.6); sıralama toplam azalan, eşitlikte ad; sunucunun döndürdüğü görünüm modeli PAGES §B.11'in alanlarını karşılar (satır, gün hücresi, uyarı, izin, planlı vardiya, kilit) | HR-REF §4.3.5–§4.3.7, §4.5.1, §4.5.3; PAGES §B.2–§B.6, §B.10, §B.11, §B.13, §B.14/7–8 | EW-01…05 | iki |
| M17-35 | Gün modalı ve manuel punch diyaloğu | çerçeve; *"Day starts at"* (iki uç sunucudan; *yalnız bu gün* / *bu günden itibaren* seçimi — PAGES §B.14/4); inceleme paneli; izin bileşeni (M17-25); planlı vardiyalar; elsewhere modu; punch listesi (gösterim eşlemesi yönle, hesap parity ile); iptal; önerilen girişin hesabı ve gösterimi (onay, ret, önerinin Accept'i ve diyaloğun alanları M17-30 — *Liste düzeltmesi* 8); diyalog işletme diliminde saat alır (PAGES §B.14/9) | HR-REF §4.5.2; PAGES §B.8, §B.9, §B.14/9 | SC-01…07 | iki |
| M17-36 | XLSX dışa aktarım, özel aralık ve çalışan kartının Work Hours tablosu | stdlib (`archive/zip` + `encoding/xml`); tek sayfa, birim adlı; günlük sütunlar, toplam, imza sütunu; alfabetik; dondurulmuş başlık ve ad sütunu; ücret sütunu yok; **çalışan kartının Work Hours tablosu** (HR-REF §1.3.2/7: tarih aralığı, varsayılan son 30 gün; iş günü, çiftler, saat, alan, ilerleme, gün modalına bağlantı; Excel aynı yazıcıyla; kişi **PDF**'i M17-18'in kütüphane kararına bağlı) | PAGES §B.7; HR-REF §1.3.2/7 | — | tek |
| M17-37 | Faz D kapanışı ve parity yayını | büyük testler bir kez; işletme başına gölge ölçüm (M17-02'nin yöntemi); duyuru ve rehber notu; işletme başına açılış (kullanıcı kararı); bütün işletmeler geçince zincir okuyucusunun kaldırılması ayrı ve sonraki bir karttır | ADR 0052 §6 | — | iki |
| M17-52 | Dokunuş anının okuyucuları iptali görür (kullanıcı onayına bağlı) | `GetLastOpenTransaction` (dolayısıyla `tap.PredictDirection`), `presence.go`, Pass'in şeridi (`tapeAt`, `checkoutChain`) ve gerekiyorsa talebin `ClassifyCheckout` zinciri M17-29'un iptal anti-join'ini okur; tap yoluna dokunduğu için kapı kullanıcının onayıdır (CLAUDE.md §5, §9); ADR 0053 §3.3'ün bedelini kapatır | ADR 0053 §3.3 | — | iki |

> **Liste düzeltmesi (2026-12-22, Faz D açılışı).** Tablo bu blokla okunur.
> 1. **Plan yazmaları Work Hours kilidine girmez** (HR-REF §2.2; M17-14 *Tuzaklar*; ADR 0053 §2.5). Replace-day'in dilim ve etiket kolu,
>    haftayı kopyala ve şablon uygulama birim anahtarını almaz ve Work Hours kilidiyle reddedilmez. M17-20 seçim 4'ün *"M17-31'in birim
>    kilidi gelince ikisinden önce o alınır"* cümlesi ve M17-22 seçim 10'un sırası yalnız M17-22'nin izin yazarları (`Mark`, `Confirm`,
>    `Cancel`, `Decide`) içindir: birim anahtarları → `'leave:'`. Plan hiçbir zaman `'shift-plan:'` ya da `'leave:'` tutarken birim
>    anahtarı beklemez; sıra döngüsüzdür.
> 2. **Anlık görüntü yalnız sayı taşır** (ADR 0053 §2.2): izin tipi ve gerekçe yoktur. Faz C devir notunun *"anlık görüntü onaylı
>    izinleri ve kredilerini dondurur"*u Faz E'nindir: Faz D'de kredi yoktur (Q92 (a), kredi M17-38'in), bu yüzden Faz D görüntüsü
>    izin kredisi taşımaz; M17-38 görüntüye kredi veren onaylı izin günlerinin **sayısını** sütun olarak ekler.
> 3. **Yayın anahtarının fonksiyonu M17-29'da doğar** (ilk tüketicisi), biçimi Q73'ün önerisiyle; M17-32 biçimi kesinleştirir (ADR 0053
>    §2.6). Tablonun *"anahtarı kapalı işletmede iptal ve kilit yazılamaz"*ı (geçiş sırası, adım 3) böylece M17-29'dan itibaren tutar.
> 4. **Fixed / Overtime / Planned / Difference sütunları Faz E'nindir** (M17-39). Faz D grid'i Total taşır; sütun menüsü M17-39'la gelir.
> 5. **XLSX şubeye de açıktır** (M17-36): matris (`ActWorkHours`, Ç1) şubeye kendi biriminin dışa aktarımını verir (HR-REF §4.6); PAGES
>    §B.13 vermez. Matris geçerlidir; fark adlandırılmış sapmadır.
> 6. **Kademenin şube ve departman düzeyi o günün birim atamasından okunur** — varsayılan (a), Q100'e bağlı; Q100 → M17-28 birleşme
>    kapısıdır (M17-28 seçim 4; M17-08'in devir notu). Profil tarihli değildir; ondan
>    okumak bir taşımadan sonra geçmiş günleri kovalardı (K2). Taşıma haftasında dokunuş anının sonucu bugünden ayrılabilir — adlandırılmış
>    sapma, M17-28'de testli. ADR 0052 K2'nin *"profil şubesi"* ve CLAUDE.md §5'in *"çalışanın profil şubesi"* ifadelerinden ayrılma
>    ADR 0053 §3.3'te adlandırılır.
> 7. **Yürütme sırası (en çok iki işçi, ayrı worktree'ler):** (1) **M17-27 ∥ M17-28** · (2) M17-29 · (3) M17-32 · (4) **M17-31 ∥ M17-33** ·
>    (5) M17-34 · (6) **M17-35 ∥ M17-36** · (7) M17-30 · (8) M17-37.
>    - M17-27 saftır, DB ve HTTP bilmez; M17-28 tap yolunu değiştirir. Tek ortak paket `internal/domain/workweek/`'tür (gün-başına-kesim
>      kovalama fonksiyonu). Onu **yalnız M17-28** yazar, ilk commit'i olarak (saf ve küçük), ve o commit önce birleşir; M17-27 `workweek`'e
>      yazmaz, o commit'in üstüne yeniden taban alır ve fonksiyonu çağırır. Öteki dosyaları kesişmez (M17-12 / M17-13 emsali).
>    - M17-29 sayılabilir kümenin iptal kolunu ister (M17-27'nin girdisi). M17-32 motoru (M17-27), çözücüyü (M17-28) ve iptali (M17-29)
>      okuyuculara bağlar.
>    - M17-31 görüntüde tek hesap yolunun sonucunu dondurur, bu yüzden M17-32'den sonradır; M17-33 Q64'ün cevabını bekler. İkisi
>      `internal/domain/claim/decide.go`'yu paylaşır: M17-31'in oradaki değişikliği (`Hold` ve `Within`'in kilitten önceki kancası) önce
>      birleşir, M17-33 `decide.go`'ya dokunmadan önce onun üstüne yeniden taban alır. Öteki dosyaları kesişmez.
>    - M17-34 kilidi ve görüntüyü çizer (M17-31'den sonra). M17-35 grid'den açılır; M17-36'nın ilk commit'i `internal/pdf` taşımasıdır ve
>      gün modalıyla kesişmez. M17-36'nın üçüncü commit'i (kart tablosu, modalın `person` kipi) M17-35 birleştikten sonra gelir; ilk iki
>      commit paraleldir.
>    - **M17-35 ile M17-36'nın ortak dosyaları ve taban alma sırası (M17-35 önce birleşir):** `internal/handler/scope.go` (rota envanteri),
>      `db/queries/workhours.sql` ve üretilen `internal/store/`, anahtarı soranların kapalı listesi (M17-32 seçim 1'in taraması) ve
>      `hrLabelTemplates` (`internal/handler/dashboard_test.go`). M17-36'nın ikinci ve üçüncü commit'i bu dosyalara dokunmadan önce M17-35'in
>      birleşmiş haline yeniden taban alır; `make gen` taban almadan sonra yeniden koşar (üretilen dosya elle birleştirilmez).
>    - M17-30'un manuel diyaloğu ve karar düğmeleri M17-35'in modal çerçevesine yerleşir.
>    - M17-37 hepsinden sonra; parity'nin işletme başına açılışı kullanıcının deploy kararıdır.
>    - M17-52 (dokunuş anının okuyucuları iptali görür) bu sıranın dışındadır: tap yoluna dokunur ve kullanıcının onayını bekler. Onay
>      gelirse M17-29'dan sonra yazılabilir; yayını beklemez, yayın da onu beklemez (bedeli M17-37'nin duyurusunda söylenir).
> 8. **M17-30 ile M17-35'in sınırı.** Tablo iki karta da onay/ret der. Seçim: M17-35 çerçeveyi, listeyi, **iptali** (çöp kutusu ve zorunlu
>    gerekçe), önerilen girişin **hesabını ve gösterimini**, diyalog değişimini ve `+ Add manual` yuvasını kurar; M17-30 manuel diyaloğu,
>    Approve/Reject'i ve önerinin *Accept*'ini doldurur. Tablonun iki satırı bu blokla okunur.
> 9. **Dördüncü varlık okuyucusu.** ADR 0052 K1'in yönle kalan okuyucuları `floor.go` ve `presence.go`'dur; Pass'in saatlik şeridi
>    (`internal/domain/ledger/tape.go`) da zinciri yürür ve listede yoktur. M17-32 onu adlandırır ve ADR 0052'ye tarihli not düşer.
> 10. **Kilit sırasına kayıt anahtarı eklendi.** İptal ile onay aynı kayıt üzerinde yarışmasın diye ikisi de (ve talep onayı) kayıt başına
>     bir `'punch-decision:'` anahtarı alır; yeri `'leave:'`'den sonra, tap kişi kilidinden önce (M17-29 seçim 4, ADR 0053 §2.4).
> 11. **Geç kayıt sayacının tanımı** canlı satır sayısı eksi görüntünün okuduğu satır sayısıdır; *"`created_at` kilitten sonra"* yarışlıdır
>     (M17-31 seçim 5, ADR 0053 §2.3, FD-4); kişi başına alt sınırla toplanır.
> 12. **M17-31'in tablo satırındaki atıflar eskidir** (`bd3146a9`'da yeniden ölçüldü): anahtar öneki `'hr_unit:'` değil `'hr-unit:'`dir
>     (ADR 0053 §2.4); `manual.go:817-829`, `claim/decide.go:279`, `00049:15-17` ve `employees.sql:1132-1146` yerine kartın envanter
>     tablosu geçerlidir (`LockEmployeeForAPI` `employees.sql:1274-1288`); satırın *"birim kimliği sırasıyla"*sı birim anahtarının
>     `Unit.Key()` bayt sırasıdır (M17-31 seçim 6).
> 13. **Satır kümesi ve *"punch'ın birimi"* tek fonksiyondur ve M17-31'de doğar** (Q98 (a); M17-31 seçim 4). Görüntü onu dondurur; grid
>     (M17-34), dışa aktarım (M17-36) ve geç kayıt sayacı aynı fonksiyonu okur. Tablonun M17-34 satırındaki *"satır kümesi"* bu
>     fonksiyonun tüketimidir.
> 14. **Geri dönüşte açık kilit kalmaz** (ADR 0053 §2.6; M17-37). Bir işletme anahtar listesinden çıkmadan önce, anahtar hâlâ açıkken
>     merkez bütün kilitli haftaları açar; ölçüm sorgusu 0 okumadan liste değişmez.

> **Devir notu (2026-12-12, M17-10'dan) — M17-34.** Birim seçici `adminauth.Preferences.Unit(…, PrefWorkHoursUnit)` okur. `Selected ==
> false` iken grid boştur ve seçici açıktır; kart bunu bir testle gösterir (M17-10'un 3. kabul kriterinin *"boş okuma"* yarısı). Sıfır
> `Unit` `uuid.Nil` taşır ve kapalı başarısız olur. Seçicinin gösterdiği birimler kapsamla sorguda süzülür.

> **Devir notu (2026-12-21, Faz C planından) — M17-27, M17-29, M17-31, M17-34, M17-35.**
> - **M17-27:** parity motoru izni saatten okumaz. Q70'in inceleme uyarısı motorun çıktısına bir işaret olarak eklenir: günün canlı bir
>   izin kaydı **ve** sayılabilir bir punch'ı var.
>   - **Görünüm** (üçüncü göz Y2a): işaret yalnız kayıt okuyanın görünümündeyse üretilir (M17-20'nin *"bir kaydın görünümü"*). Görünüm
>     dışında işaret **hiç** yoktur: ne tip ne genel bir *"leave on a day with punches"* metni, çünkü ikisi de kaydın varlığını söylerdi.
>     O gün sınırlı görünümde yalnız punch'lar çizilir. Kabul kriteri M17-34'tedir.
>   - Kayıtların ikisi de kalır (M17-22 seçim 8).
>   - **Q92 (a), kullanıcı kararı 2026-12-21:** o gün parity'de yalnız çalışılan saat sayılır ve izin kredisi yoktur. Motor saftır; kredi M17-38'den
>     gelir ve bu kart yalnız işareti üretir.
> - **M17-29:** iptal edilen punch M17-22'nin *"günün punch'ı"* sayımına girmez; sorgu iptal tablosunu anti-join'le dışlar.
>   - Toplu iptalin kapsam seçimi için M17-22'nin biçimi bir emsaldir: var olmayan ya da görünüm dışı id bütün partiyi aynı 404 ile
>     düşürür. Bağlayıcı değildir; kart kendi seçimini yazar.
>   - Q76 izne değmez (Faz C başlığı).
> - **M17-31:** izin yazmaları Ç5'in kilit listesindedir.
>   - Birim kilidi `Actor.Mark`'tan önce, **ilk ifade** olarak alınır. Sıra: birim kilidi → `'shift-plan:'` → `'leave:'`.
>   - Aralıklı bir kayıt, aralığın her haftası için kişinin o haftanın Pazartesi'sindeki ev biriminin kilidini paylaşımlı alır (birim
>     kimliği sırasıyla).
>   - Work Hours'un hafta kilidi kişiye bağlıdır (ev birimi). Bu yüzden ret M17-22'nin 4. adımından (kişi) sonra gelir. Kilitli
>     haftada `Mark`, `Confirm`, onaylı ya da bekleyen kaydın `Cancel`'ı ve `Decide` reddedilir (HR-REF §3.2.10, §3.4/16). Kapının 1.
>     önceliği (*"Week is locked"*, M17-21) burada bağlanır.
>   - Plan kökenli kayıtlar zaten plan kilidindedir. *(Notun ilk hali Work Hours kilidinin yalnız geçmiş haftayı kapattığını
>     varsayıyordu. Düzeltme, 2026-12-22, Faz D üçüncü göz:)* her hafta kilitlenebilir, gelecek hafta dahil (M17-31). Plan yazması
>     (`origin='shift_plan'` kayıt, `plan_entry_id`'li adım) kilitli haftada da yazılır ve DB kemeri onu geçirir (M17-31 seçim 8, FD-6);
>     planlı kaydın *Remove*'u da yazılır; `Confirm` reddedilir.
>   - Kilit öncesi liste şunları sayar: haftanın bekleyen izinleri, onaylanmamış planlı etiketleri (plan bitti ama gerçek izne
>     çevrilmedi) ve punch'ı olan izin günleri (Q70).
>   - Anlık görüntü onaylı izinleri ve kredilerini dondurur.
>   - Tatil yazmaları kilidi durdurmaz; kilitli haftayı görüntü korur. Bu bir öneridir: bir tatilin silinmesi kilitli bir haftanın
>     rakamını değiştirmemelidir. Kart Ç5'in listesine karşı ölçer ve seçer.
> - **M17-34:** hücrede punch izni geçer (Q70). İzin günü punch'lıysa inceleme halkası çizilir.
>   - Bekleyen izin ⏳ ile çizilir. İptal edilmiş ve reddedilmiş izin çizilmez.
>   - Haftanın kredisi yalnız **onaylı** ücretli kayıtlardan ve `unpaid`'dendir (HR-REF §3.2.8). `weekly_off` ve `day_off` hiçbir zaman
>     kredi vermez.
>   - Tip görünürlüğü M17-20'nin tablosundadır. Ziyaretçi satırının izni çizilmez (M17-16 emsali).
>   - Kabul kriteri (Y2a): görünüm dışı bir kaydın punch'lı günü uyarısız ve izinsiz çiziliyor. Pozitif kontrol: aynı gün, kayıt
>     görünümdeyken uyarılı.
> - **M17-35:** gün modalı M17-25'in hızlı izin bileşenini yerleştirir (`Actual` bağlamı; kapının 1. ve 2. öncelikleri).
>   - Planlı etiketin günü *"Planned: {label}"* gösterir ve iki düğme taşır: *"Confirm"* (M17-22 `Confirm`) ve *"Remove"*.
>   - Punch'lı günde bir yardım metni günün neden işaretlenemediğini ve ne yapılacağını söyler (HR-REF §3.3.1'in anlamı, kendi metnimizle).

> **Devir notu (2026-12-21, M17-17'den) — M17-35.**
> - Gün modalı kilitli haftada M17-17'nin cümlesini kullanır (*"This week's plan is locked."*, `shiftEditLocked`) ya da kendi kilit
>   nedenini adlandırır; Remove ve ⏳ için kaydın **id**'si ve durumu (planlı / bekleyen / onaylı) gerekir — `EditorLeave` bunları
>   döndürmez (yalnız kod), M17-35 okuyucuyu genişletir ya da kendi okumasını yazar.
> - `EditorLeave`'e `Unit` dolu çağrı birimin okuyucunun olduğunu **denetlemez**; çağıran önce karar verir (Shifts'te `ActShiftPlan`).
>   Gün modalı da birimi ve kişiyi önce kendi kapsamıyla kapılar.
> - **D4.** Bir test `QuickLeave`'in `Actual` tarafını okuduğunu sabitler: ör. punch'lı bir günde bütün düğmeler `ReasonPunched` ile
>   kapalıdır (`Planning` tarafını okuyan bir bileşen o günü açık çizerdi).

> **Devir notu (2026-12-21, M17-22'den) — M17-35.** Gün modalının hızlı izin bileşeni ve izin düğmeleri M17-22'nin kapattığı biti yeniden
> açmaz: şube görünümlü okuyucu (görünümü `all` olmayan: `permission.HeadOffice` yanlış) hastalık limiti, doğum izni limiti ve ücretsiz izin kilidinin tipli cümlesini hiçbir zaman görmez. Şubeye gösterilen ya da döndürülen her kapı nedeni — düğme, rozet, modal, hızlı izin bileşeni — tek fonksiyondan geçer: `leave.RefusalFor(who, reason)` (M17-22 kart düzeltmesi madde 13). Şubeye bakan çağıran tek gün gönderir; aralık yalnız merkez kapsamlı ya da sonraki
> çağıranlardan alınır (M17-22 kart düzeltmesi madde 14).

> **M17-18'den devir notu (2026-12-21; M17-18 kart düzeltmesi madde 17) — M17-36.**
> - **Önce taşıma.** M17-36'nın kendi işinden önce tablo düzeni `internal/pdf`'e taşınır; ilk commit salt taşımadır ve çıktının
>   sha256'sı bir testte sabitlenir (taşıma baytı değiştirmez):
>   - `internal/pdf/fonts`: `Load` / `Register` (`Faces`, `Fonts`) — bugün `loadScheduleFaces` / `scheduleFonts`;
>   - `internal/pdf/table.go`: `Wrap`, `Fit`, `DrawRow`, `DrawGrid`, `Paginate`, `Sum` ve bir `TableStyle` (dolgu, satır adımı, taban
>     çizgisi, çizgi) — bugün `wrapText`, `fitRow`, `drawRow`, `sumLengths` ve `schedulePDF`'in gövdesi.
> - Palet ve plana özgü parçalar (başlık, gün başlığı, hücre, varyant, ad kısaltma) handler'da kalır.
> - Logo/görsel desteği ayrı bir commit'tir.
> - Latin dışı adların `.notdef` bedeli (M17-18 kart düzeltmesi madde 8) kişi PDF'inde de geçerlidir.

> **Devir notu (2026-12-21, M17-25'ten) — M17-35.**
> - **Yerleşim:** gün modalı `components.LeaveQuick`'i `leave.QuickLeave`'in görünüm modeliyle (`leaveQuickView`) çizer; bileşenin
>   `data-leave-result` alanı `hx-target`'tır.
> - **Kabul kriteri (güvenlik):** rota sınıfı ve kişi kapısı `QuickLeave`'den **önce** gelir; kapsam dışı kişi ile var olmayan kişi aynı
>   404'ü alır (`DayTypes`'ın `ErrUnknownPerson` / kapalı-ve-boş ayrımı bir varlık kâhini olmamalı).
> - ⏳ ekran okuyucuda *"(waiting for head office)"* metniyle okunur (görsel işaret `aria-hidden`); bu metin korunur.
> - **Kilitli hafta:** bugün *"Remove"* her etkin kayıtta çizilir ve yazma yolu reddeder. Haftanın kilidi (M17-31) geldiğinde
>   `QuickLeave`'e bir `Locked` alanı eklenir ve *"Remove"* kilitli haftada kapalı çizilir.
>   *Düzeltme (2026-12-22, Faz D üçüncü göz):* kapalı çizilen yalnız bekleyen ya da onaylı **gerçek** kaydın *Remove*'udur. Planlı kaydın
>   *Remove*'u kilitli haftada da açıktır (kilit onu durdurmaz, kemer geçirir — FD-6, M17-31 seçim 8); `Confirm` kapalıdır.

## M17-27 — Parity motoru (saf)

- **Bağımlılık:** M17-09 (`workweek.Date`, `Range`). M17-28 ile **paralel** yazılır: motor iş günü kesimini bir argüman (gün başına
  çözülmüş kesim) olarak alır, çözücüyü bilmez. M17-20'nin görünüm tanımı motorun dışındadır (Q70 biti çağırandan gelir).
  - **Q60 (kullanıcı kararı 2026-12-09):** out→in istisnasının ve görüntü eşleştirmesinin yönü **kaydedilen yöndür**
    (`transactions.type`, çalışanın seçimi dahil; ADR 0052 K1).
  - **Q70 ve Q92 (a) (kullanıcı kararları 2026-12-21):** motor izni saatten okumaz; yalnız işareti üretir, kredi yoktur (seçim 9).
- **Kırmızı çizgi:** — (saf paket; DB, HTTP, saat ve "şimdi" yok, saat dilimi argümandır). §6'nın *float yok* kuralı. CLAUDE.md §4.6:
  motor hiçbir kaydı düşürmez; 5 dk süzgeci **hesaptan** düşürür, ham sayı ve liste kalır (ADR 0052 §5.1).
- **Araç:** — · **Mercek: iki** (hesap motoru; Faz D'nin doğruluk çekirdeği)
- **Commit:** `feat(parity): pair a business day's punches by index parity`

**Amaç.** ADR 0052 K1'in eşleştirmesini — ±24 sa okunmuş punch'ların iş gününe kovalanması, 5 dk tekrar süzgeci (out→in istisnasıyla),
index parity çiftlemesi, çapraz alan genişletmesi, iki inceleme uyarısı, ham ve bekleyen sayılar, yalnız bekleyeni olan gün için boş
kova ve `Awaiting` — tek saf pakette, PAGES §D.2–§D.4'ün vakalarıyla kanıtlamak. Hiçbir okuyucu bu kartta motoru kullanmaz; davranış
değişmez (m17-ik *"Faz D, sırayla"* madde 1). Tek hesap yolu M17-32'de onu bağlar; Work Hours (M17-34), gün modalı (M17-35), kilit
görüntüsü (M17-31), XLSX (M17-36) ve fazla mesai (M17-38) aynı fonksiyonu çağırır, kendi kopyalarını yazmaz (HR-REF §4.7/10).

Atıflar `bd3146a9`'a göredir; yapıcı kendi turunda yeniden okur.

**Kart seçimleri.**
1. **Paket `internal/domain/parity`'dir** (ad önerisi; yapıcı değiştirebilir, CLAUDE.md §3 satırı Q96'nın usulüyle önerilir).
   - Yalnız stdlib ve `workweek`'i import eder; `go list -deps` testi `TestShiftplan_LinksOnlyTheStandardLibraryAndWorkweek`'in
     (`internal/domain/shiftplan/shiftplan_test.go:58`) emsalidir. `tap`, `ledger`, `store`, `tenant`, `leave` bilinmez.
   - Kaynak taraması `TestShiftplan_HasNoFloat`'ın (`shiftplan_test.go:122`) biçimidir: `float32`/`float64` adı, float sabiti, `math`
     ve `math/big` importu, `strconv.*Float*` reddedilir; pozitif kontrol aynı okuyucuyla. Kapsam hedefi **%90+** (CLAUDE.md §8).
   - Bugünkü zincir motoru (`internal/domain/ledger/report.go:1025` `accumulate`, `:742` `events`) **değişmez**; iki algoritma geçiş
     boyunca kodda birlikte durur (ADR 0052 §5.5). Bu kart `ledger`'a dokunmaz.
2. **Girdi motorun kendi türüdür, `store` satırı değil.** Punch başına: kimlik (`[16]byte`), an (`time.Time`, UTC; okuyucu bugünkü
   raporun okuduğu `occurred_at`'i verir — `db/queries/transactions.sql:1532`), alan (`[16]byte`, sıfır = alansız), kaydedilen yön
   (`In` | `Out` | yok), yön kaynağı (`Auto` | `Employee` | yok — `direction_source`, M15 öncesi ve manuel satırlarda NULL), sınıf.
   - **Sınıf** üç değerdir ve okuyucunun (M17-32) işidir; motor kümeyi yeniden kurmaz (karar FD-10):
     - `Counted`: iptal edilmemiş `ok` dokunuş; onaylı `flag`; `ok` ya da onaylı manuel;
     - `Pending`: bekleyen `flag` (dokunuş ya da manuel);
     - `Listed`: reddedilmiş `flag` — listede ve ham sayıda, hesapta yok.
   - `reject`, `ignored`, practice ve iptal edilmiş satır motora **hiç verilmez** (ham sayıya da girmez; iptal edilen geçmişte görünür,
     gün listesinde görünmez — Ç3). Bu bir okuyucu sözleşmesidir; motor tarafında belgeli, M17-32'de testli.
   - **Alan** = `coalesce(location_id, site_location_id)` (ADR 0052 K1); ikisi de yoksa sıfır. Hesabı okuyucu yapar; motor yalnız
     kimliği karşılaştırır, adı hiç görmez (HR-REF §1.5/6).
   - **Yön ayrıştırma** kapalıdır: `ParseDirection` yalnız `in`/`out`'u tanır, başka her değer (NULL dahil) "yön yok"tur. RW-04 ve
     RW-05'in NULL ve tanınmayan yönü Tappa'nın sayılabilir satırında oluşmaz (m17-ik *Kabul testleri eşlemesi*); vaka satırları
     ayrıştırıcı üzerinden motorun girdisi olarak yazılır (RW-05 (b)'nin tanınmayan değeri ayrıştırıcıya verilen bir dizedir).
3. **Kovalama: punch'ın kendi takvim gününün kesimi** (HR-REF §4.3.1; PAGES §D.1'in kuralı).
   - Motor gün başına çözülmüş kesimi bir fonksiyon olarak alır: `workweek.Date → (kesim, ok)` ve işletmenin `*time.Location`'ı.
     Kesim duvar saatidir, dakika çözünürlüklü (`time.Duration`, `[0, 24 sa)`), tam saat değil (ADR 0052 K2'nin üst kümesi).
   - Kural: yerel tarih D, yerel duvar saati ≥ H(D) ise iş günü D, değilse D−1. İş günü D'nin penceresi `[D @ H(D), D+1 @ H(D+1))`;
     iki ucu da çağıranın verdiği aynı fonksiyondan çözülür, hiçbir uç varsayılandan doldurulmaz (HR-REF §4.7/2).
   - **Kural tek yerdedir.** Kovalama fonksiyonu M17-28'in `workweek`'e koyduğu gün-başına-kesim kuralıdır (M17-28 seçim 6); motor onu
     çağırır, kendi kopyasını yazmaz. Fonksiyonu **yalnız M17-28** yazar (ilk commit'i, önce birleşir); bu kart `workweek`'e yazmaz ve o
     commit'in üstüne yeniden taban alır (*Liste düzeltmesi* 7). Böylece ikinci bir kural doğmaz ve iki kart aynı dosyaya yazmaz.
   - **Kesimi çözülemeyen punch** (`ok` yanlış: bozuk değer, yüklenemeyen dilim) uydurulmuş bir kesime düşmez, takvim gününe de
     düşmez: çıktının `Unbucketed` sayısına girer ve hiçbir kovaya yazılmaz (fail-soft deseni `internal/domain/checkin/checkin.go:1712-1717`).
     Okuyucu bu sayıyı "toplam eksik" diye söyler (M17-32 seçim 7 ve kabul kriteri; grid'de M17-34'ün sayfa durumu).
4. **Okuma penceresi ve kova sınırları** (HR-REF §4.3.2 adım 1, 5, 7).
   - Okuyucu aralığı ±24 sa genişletilmiş okur; motor bütün punch'ları kovalar, **istenen tarih aralığının** (`workweek.Range`) dışında
     kalan kovaları atar. Sınır çağıranın kastettiği takvim tarihidir; bir `…T23:59:59Z` anı yerel saate çevrilerek sınır kurulmaz
     (HR-REF §4.7/5) — girdi zaten `Date`'tir.
   - `HasPunchInRange`: üç sınıftan herhangi birinin (FD-10'un ham kümesi) iş günü aralıktaysa doğru (ziyaretçi satırının hayalet satır
     olmaması için; M17-31'in satır kümesi fonksiyonu okur, grid ve dışa aktarım onu o fonksiyondan alır).
5. **Ham sayılar süzgeçten önce** (§4.3.2 adım 2): gün başına `Raw` = üç sınıfın hepsi, `Pending` = `Pending` sınıfı. Köşe rozeti
   (≠2/4, bekleyen önceliği) bunlardan M17-34'te çizilir; motor rozeti değil sayıları verir.
6. **5 dk tekrar süzgeci** (§4.3.2 adım 3; PAGES §D.2 DD satırları; HR-REF §4.7/7).
   - Yalnız `Counted` punch'lar, (an, kimlik bayt sırası) sırasıyla. Eşit anlı iki punch'ın sırası kimliktir — bugünkü defter
     okumasının sırasıyla aynı (`transactions.sql:124`'ün yorumu: *occurred_at then id*); sonuç girdi sırasından bağımsızdır.
   - Bir punch, **son tutulan** punch'tan 5 dk'dan az sonra geliyorsa düşer; tam 5:00 tutulur (kaynağın `<` karşılaştırması).
   - **Tek istisna:** son tutulan punch'ın kaydedilen yönü `Out`, yenisininki `In` ise yeni punch tutulur (DD-01). Yön yoksa
     istisna yoktur (DD-04). Çalışanın seçtiği yön de istisnaya girer (Q60): *"Not right? Clock in"* ile yazılmış bir `in`, 5 dk içindeki
     önceki `out`'tan sonra tutulur — bir vaka.
   - Süzgeç kova başına mı, kişinin bütün akışında mı? **Kaynakta kovalamadan önce** (adım 3'ten sonra adım 4) kişinin aralıktaki
     bütün sayılabilir punch'larına uygulanır. Kart bunu korur: süzgeç kovalamadan önce, kişinin bütün okunan akışında koşar. Gece
     yarısını değil iş günü sınırını aşan iki yakın punch'tan ikincisi bu yüzden düşebilir; bu kaynağın davranışıdır ve bir vakadır.
7. **Çiftleme ve çapraz alan** (§4.3.3; PAGES §D.3 WH satırları; HR-REF §4.7/1, §4.7/8).
   - Kova içinde tutulan punch'lar sırayla (0,1), (2,3)… çiftlenir; tek kalan son punch açık çifttir, 0 dk. Çift süresi
     `(out − in + 30 sn) / 1 dk` tamsayı bölmesidir (pozitifte yarım yukarı; çiftler sıralı olduğu için negatif süre oluşmaz).
     Asgari/azami süre, mola düşümü, çift tavanı yoktur.
   - Önce parity çiftleri kurulur; iki ucu da **dolu ve farklı** alanlı bir çiftin **önüne** 0 dk'lık (in→in) bir çift eklenir. Sonraki
     rolleri kaydırmaz; gün toplamı parity çiftlerinin toplamıdır. Alansız uç genişletmez (WH-14, WH-15). WH-16 kaynağın sayısal
     örneğidir: genişletmeyi sonraya koymak 1141 dk verirdi — vaka bu yanlış biçimi de mutasyon olarak yakalar.
   - Çıktının çifti genişletme çiftini bir bayrakla ayırır (`Expansion`); M17-34 ve M17-35 onu çizmez ya da ayrı çizer, ama toplamı
     hiçbir zaman değiştirmez.
8. **İki inceleme uyarısı** (§4.3.4; PAGES §D.4 RW satırları; ADR 0052 K1).
   - Rol tutulan punch'ın kova içindeki sıra numarasından gelir: çift → `in`, tek → `out`; genişletme rolleri kaydırmaz (RW-09).
   - `parity_mismatch`: kaydedilen yön `In`/`Out` ve rolden farklı. Yön yoksa uyarı yok (RW-04, RW-05).
   - `employee_direction`: yön kaynağı `Employee` — rol uyuşsa ya da yön yok olsa da (RW-06).
   - Çıktı sırası: an, sonra tür (`parity_mismatch` önce). Genişletmede yeniden kullanılan punch bir kez raporlanır (RW-08).
   - Uyarı hesabı **hiçbir zaman** değiştirmez; bir test aynı günü uyarılı ve uyarısız (yönleri silinmiş) koşar, toplamlar eşit.
   - Uyarı punch'ın kimliğini, anını, rolünü, yönünü ve kaynağını taşır (PAGES §B.11'in `PunchReviewWarning` alanları); adı taşımaz.
9. **Q70 işareti — görünüm kuralı (Y2a; Faz C devir notu).**
   - Motor izni bilmez. Çağıran gün başına tek bir bit verir: *"bu gün, okuyanın görünümünde canlı bir izin kaydı var"* (M17-20'nin
     *"bir kaydın görünümü"*; okuyucu M17-34/M17-35'in, `internal/domain/leave`'in `view.go` tanımından).
   - Motor, bit doğru **ve** günün en az bir `Counted` punch'ı varken günün `LeaveOnPunchedDay` işaretini üretir. Bit yoksa işaret
     yoktur. Görünüm dışı bir kayıt için bit **hiç gelmez**; bu yüzden motorun çıktısında ne tip ne genel bir *"leave on a day with
     punches"* izi kalır (M17-20 görünürlük tablosunun Faz D satırı). Kabul kriterinin ekran yarısı M17-34'tedir.
   - **Q92 (a):** o gün parity yalnız çalışılan saati sayar; motor izin kredisi hesaplamaz, çıktıda kredi alanı yoktur. Kredi M17-38'in.
   - Bekleyen (`Pending`) punch bit için sayılmaz: Q92 (a)'nın `Punched` kümesi bu kartın `Counted` kümesidir (M17-21 seçim 2).
10. **Yalnız bekleyeni olan gün için boş kova** (§4.3.2 adım 6): `Counted` punch'ı olmayan ama `Pending` ya da `Listed` punch'ı olan
    iş günü 0 dk'lık, sayıları dolu bir kova olarak döner (onaylayanın tek işareti). Hiç punch'ı olmayan gün kova üretmez.
11. **`Awaiting`** (karar FD-12; Q74'ün girdisi): iş günü başına `parity(Counted ∪ Pending) − parity(Counted)`, alt sınır 0. İki küme
    **ayrı ayrı** süzülür ve çiftlenir (bekleyen bir punch süzgecin hangi punch'ı tuttuğunu değiştirebilir). Tanım parity'nin
    sonucudur, zincirin `awaitingMinutes`'i değildir; `/v1` alanının anlamı Q74'ündür (M17-32).
12. **Görüntü eşleştirmesi ayrı bir saf fonksiyondur** (K1'in ikinci okuma yeri; PAGES §B.8.7 — gün modalı M17-35). Kaydedilen yöne
    göre çiftler: `in` kendinden sonraki ilk `out`'la, eşsiz `in` ve eşsiz `out` ayrı satırda. Yalnız **gösterimdir**; hesap ve toplam
    parity'dendir. Gün modalı kendi kopyasını yazmaz.
13. **Çıktı** (PAGES §B.11'in `WorkDayCell` ve uyarı alanlarını karşılar): iş günü başına tarih, çiftler (giriş/çıkış kimliği ve anı,
    alan, dakika, `Expansion`), `TotalMinutes`, `Raw`, `Pending`, uyarılar, `Awaiting`, `LeaveOnPunchedDay`, o günün çiftlerindeki
    alanların kümesi (elsewhere kutusunun girdisi, M17-34); ayrıca `Unbucketed` ve `HasPunchInRange`. Kova başına kesim (pencerenin iki
    ucu) da döner — gün modalının *"Day starts at"*'ı aynı çözümden okur (M17-35).
14. **Kapsamlı görünüm motorun işi değildir.** Şube görünümü (HR-REF §4.3.2 adım 1, §4.3.5) punch'ları alana göre **motordan önce**
    süzer; elsewhere = süzülmemiş toplam − süzülmüş toplam, iki motor koşusundan (M17-34). Süzgecin 5 dk süzgecinden **önce** olması
    kaynağın sırasıdır ve EW değişmezleri (kapsamlı + elsewhere = süzülmemiş) buna dayanır; motor bunu belgeler, uygulaması M17-34'tedir.

**Kapsam.**
- `internal/domain/parity/` (yeni): `punch.go` (girdi, sınıf, yön ve kaynak ayrıştırma), `filter.go` (5 dk süzgeci), `pair.go`
  (çiftleme, genişletme), `warn.go` (uyarılar), `day.go` (kovalama, aralık, boş kova, ham sayılar, Q70 işareti, `Awaiting`),
  `display.go` (görüntü eşleştirmesi); her biri için tablo bazlı test, `deps_test.go`, `nofloat_test.go`.
- Kovalama fonksiyonu `workweek`'tedir ve M17-28'in ilk commit'indedir (seçim 3); bu kart onu çağırır.

**Dokunulan dosyalar ve tablolar.** `internal/domain/parity/` (yeni). `internal/domain/workweek/`'e dokunulmaz (kovalama fonksiyonu
M17-28'in ilk commit'indedir; *Liste düzeltmesi* 7). DB yok, `ledger` yok.

**Kabul kriterleri.**
- **PAGES §D vakaları tablo testlerinin satırlarıdır**; satır adı vaka kimliğini taşır (`name: "WH-06 single switch"`):
  - DD-01…04 (süzgeç); DD-04 yönsüz girdidir;
  - WH-01…16 (çiftleme ve genişletme); WH-16'nın 330 dk'sı, genişletmeyi sonraya koyan bir mutasyonda düşüyor;
  - **WH-17 ve üç değişmez:** sabit tohumlu bir üreteçle en az 2000 rastgele gün (0–9 punch, alanlar A, B, C ya da yok): hiçbir çift
    negatif değil; gün toplamı düz parity çiftlerinin toplamı; çıktı = her çapraz alan çiftinin önüne 0 dk'lık çift eklenmiş parity
    çiftleri; tek alanlı günde çıktı düz parity'nin aynısı. Üreteç float kullanmaz (tamsayı dakikalar);
  - RW-01…12 (uyarılar), çıktı sırası dahil (RW-07, RW-12).
- Süzgeç sınırı: 4:59 düşüyor, 5:00 tutuluyor; istisna yalnız `Out`→`In`'de; çalışanın seçtiği `In` istisnaya giriyor (Q60).
- Kovalama: BD-01…05'in kuralı motorun kovasında da aynı sonucu veriyor (aynı `workweek` fonksiyonu; vakaların asıl yeri M17-28);
  H değişen iki gün arasında pencere 24 sa değil (HR-REF §4.3.1 örneği: Pazar H=4, Pazartesi H=12 → Pazartesi 10:00 Pazar'ın);
  kesimi çözülemeyen punch `Unbucketed`'a gidiyor, hiçbir kovaya değil.
- Aralık: aralık dışı kovalar atılıyor; ±24 sa genişletilmiş girdinin kenar punch'ı doğru iş gününe düşüyor (gece vardiyası
  Pazar → Pazartesi 03:00 çıkışı Pazar'ın).
- Boş kova: yalnız `Pending` punch'ı olan gün 0 dk, `Pending` = n; yalnız `Listed` olan gün 0 dk, `Raw` = n, `Pending` = 0.
- `Awaiting`: bekleyen bir çıkış açık çifti kapatırsa fark pozitif; bekleyen punch süzgeçle düşerse 0; hiçbir durumda negatif değil.
- **Q70 / Y2a:** bit + `Counted` punch → işaret; bit + yalnız `Pending` punch → işaret yok; bit yok + punch → işaret yok. Çıktıda izin
  tipi ya da kredi alanı yok (tip sistemiyle; tarama gerekmez).
- Uyarılar toplamı değiştirmiyor (seçim 8'in eşitlik testi, yön alanını değiştiren mutasyonla).
- Görüntü eşleştirmesi: eşsiz `in` ve `out` ayrı satırda; toplamı parity'ninkine **eşit olmayan** bir gün vakası (görüntü ≠ hesap,
  K1).
- `go list -deps` yalnız stdlib + `workweek`; float taraması pozitif kontrollü; kapsam %90+.

**D testleri.** DD-01…04, WH-01…17, RW-01…12.

**Tuzaklar.**
- **Parity'yi "düzeltmek".** Yönle çiftleyen bir kısayol makul görünen saat üretir ve inceleme işaretini gizler (HR-REF §4.3.3,
  §4.7/1). Görüntü eşleştirmesi (seçim 12) hesaba hiçbir zaman sızmaz.
- **Genişletmenin yeri.** Çiftten sonra eklemek parity'yi kaydırır (WH-16, §4.7/8).
- **Süzgecin ölçüsü önceki *tutulan* punch'tır**, önceki punch değil (DD-02); kümedeki ilk punch hep kalır.
- **Kovalama iki kopya.** Dokunuş anı (tap) ile okuma anı (parity) iki ayrı kural yazarsa tahmin edilen yön ve okunan kova farklı
  günlere bakar (ADR 0052 K2). Kural tek fonksiyondur (seçim 3).
- **`ledger.Date` / `workweek.Date`.** Gün aritmetiği `Date` ile; gece yarısına kurulmuş `time.Time` kullanılmaz (M17-09; `ledger.WeekOf`'un
  ölçülmüş DST kayması M17-32'nindir).
- **Eşit an.** Aynı saniyedeki iki punch'ın sırası kimliktir; sıralamayı haritadan ya da girdi sırasından almak sonucu belirsiz yapar
  (WH-05 sırasız girdi vakası, karıştırılmış girdiyle tekrar).

**Kapsam dışı.**
- Okuyucunun SQL'i, sayılabilir kümenin sorgusu ve tek hesap yolunun bağlanması (M17-32); anahtar (FD-1).
- İş günü çözücüsü, geçmiş, istisna ve kademe (M17-28) — motor yalnız çözülmüş kesimi alır.
- Elsewhere, satır kümesi, kilit, rozet çizimi (M17-34); gün modalı ve önerilen giriş (M17-35, SC vakaları).
- İzin kredisi, Fixed/Overtime (M17-38, M17-39); talep kartının çapası (M17-33, Q64).
- ND-01…05 (uygulanmaz, ADR 0052 §3) ve ±60 sn doğal anahtar.

**Devir notu (M17-27 güvenlik denetimi B3, 2026-12-22).** Bir okuyucunun kişi satırı kümesi `Result.HasPunchInRange || Result.Unbucketed > 0`'dır: yalnız
kovaya düşmeyen punch'ı olan kişi gün taşımaz ama satırı vardır ve toplamın eksik olduğunu söyler. M17-31 (görüntü), M17-32 (tek yol) ve
M17-34 (Work Hours) bu kuralla okur; yalnız `HasPunchInRange`'e bakmak kişiyi sessizce düşürür (§4.6).

## M17-28 — İş günü geçmişi ve istisnası; tarihli kademe; dokunuş anı çözücüsü

- **Bağımlılık:** M17-08 (`employee_unit_assignments`, `UnitsOn`), M17-09 (`workweek.Resolve`, `Date`), M17-49 (öz-kart kemeri
  00132, bağ), M17-03/M17-04 (`ActBusinessDayWrite`, rota sınıfı). M17-27 ile paralel; kovalama fonksiyonunu paylaşırlar (seçim 6).
  - **Q61 ve Q67 (kullanıcı kararları 2026-12-09):** kademe = kişinin varsayılanı ve **tarihlidir**; dakika çözünürlüğü korunur.
  - Hafta kilidi (SDH-10) **M17-31**'dedir; bu kart erimi hesaplar ve yazma yolunda kilidin takılacağı yeri bırakır.
  - **Q100 birleşme kapısıdır** (kademenin şube/departman düzeyi neyden okunur): kart önerilen (a) — o günün birim ataması — ile yazılır,
    Q100 cevaplanmadan birleşmez (seçim 4). **USER kararı (2026-12-22): Q100 = (a)** — o günün birim ataması; geçmiş günler kaymaz. M17-28 ve M17-31 birleşebilir. Kapı açıldı.
  - **İlk commit** saf `workweek` kovalama fonksiyonudur (seçim 6) ve önce birleşir; M17-27 onun üstüne yeniden taban alır (*Liste
    düzeltmesi* 7). İlk commit (saf `workweek` kovalama fonksiyonu) Q100'den bağımsızdır ve kapıdan muaftır; kapı seçim 4'ün okumasını
    taşıyan commit'lere uygulanır. Böylece M17-27 Q100'ü beklemez.
- **Kırmızı çizgi:** §4.3 (`transactions`'a dokunulmaz; `business_day_start` yazılmaya devam eder), §4.5 ve §6 (üç yeni tenant tablosu),
  §4.6 (dokunuş yolu fail-soft; okunamayan kesim kaydı düşürmez), §5 (iş günü paragrafı; yön kuralı aynı çözücüden).
- **Araç:** agent `tappa-db-migrator` (şema + RLS + sqlc + izolasyon testi) · **Mercek: iki** (şema, dokunuş yolu, öz-karar kemeri)
- **Commit:** `feat(businessday): date the business day per person and per tier`

**M17-32'den devir (2026-12-22, üçüncü göz B6).** Parity yolunun kesimi bugünkü çözümdür: `readCutoffs` (`ListPeopleDayCutoffs`) kişi
başına tek bir süre okur ve `cutoffOf` onu her güne aynı verir. Bu kart tarihli çözücüyü kurduğunda `readCutoffs` o çözücüye taşınır ve
`cutoffOf` gün başına olur (`workweek.CutoffOf` imzası zaten gün alır); `ledger.ParityDays`'in imzası değişmez. M17-37'nin kapısı: bu kart
birleşmeden hiçbir işletmenin parity anahtarı açılmaz.

**M17-33'ten devir (2026-12-22, M17-32 üçüncü göz yeniden denetimi).** Talep kartının parity günü kesimini **başka bir kaynaktan** okur
(ölçüldü, `m17-33-work`): `readPerson` `GetEmployeeForTap`'in `effective_day_cutoff`'unu `tap.SwitchedDayCutoff` ile yayın anahtarından
(`TAPPA_BUSINESS_DAY_FROM`, sunucunun şimdisinde) geçirir (`internal/domain/claim/claim.go:273`) ve o tek süreyi her güne verir
(`claim.go:439-445`); `ledger`'in `readCutoffs`'u `ListPeopleDayCutoffs`'u okur ve anahtara bakmaz. Bugün ikisinin ifadesi aynı
coalesce'tir (kişi, departman, profil şubesi, işletme); fark kaynak ve anahtar kapısıdır. Bu kart tarihli çözücüyü kurduğunda **ikisi
aynı değişiklikte** o çözücüye taşınır — talebin çapası ile raporun günü bir kişinin bir gününü iki ayrı kesimle kovalamaz. (Üçüncü göz
33'ün `ClaimClass`'ını meşru bir varyant saydı; bu not sınıfı değil, kesimin kaynağını devreder.)

**Amaç.** ADR 0052 K2'yi kurmak: kişi başına tarihli **geçmiş** ve **tek gün istisnası**, kademe düzeylerinin (işletme, şube,
departman) **tarihli** geçmişi, tek çözücü (istisna › kişi geçmişi › kademe › sistem varsayılanı) ve bir düzenlemenin **erimi**. Dokunuş
anının yön kuralı (ADR 0032 §A.1) ve okuma anı kovalaması (M17-27, M17-32) **aynı** çözücüyü okur; böylece tahmin edilen yön ile
okunan kova aynı iş gününe bakar. Geçmiş ve istisna yokken dokunuşun sonucu bugünküyle **aynıdır** (bir adlandırılmış istisna: seçim 7).

Atıflar `bd3146a9`'a göredir; yapıcı kendi turunda yeniden okur.

**Bugün (okundu).**
- Kesim tek bir SQL `coalesce`'tir: kişi → departman → **profil** şubesi → işletme (`db/queries/employees.sql:234-264`,
  `GetEmployeeForTap`'in `effective_day_cutoff`'u). Sütunlar 00064'tedir (`db/migrations/00064_add_the_business_day.sql:68-87`,
  dakika CHECK'leri, `tenants.day_cutoff NOT NULL DEFAULT '05:00'`).
- Tek bir kesim değeri motora girer (`internal/domain/tap/types.go:365` `DayCutoff`), anahtar `tap.SwitchedDayCutoff`'tur
  (`internal/domain/tap/businessdayswitch.go:27`); pencere `BusinessDayStart` / `NextBusinessDayStart`'tır (`decide.go:846`, `:859`;
  sonraki gün `+26 sa` ile bulunur, ADR 0032 §A.3).
- Bozuk değer "iş günü yok"tur, uydurulmuş 05:00 değil (`internal/domain/checkin/checkin.go:1712-1717`).
- Aynı çözümü okuyan üç yol: dokunuş (`checkin.go:1715`), tap ekranının tahmini (`internal/domain/tenant/tapprediction.go:67-73`),
  talep (`internal/domain/claim/claim.go:263`).
- Yazarlar M15-02'nin dört setter'ıdır (`SetTenantDayCutoff`, `SetLocationDayCutoff`, `SetDepartmentDayCutoff`, `SetEmployeeDayCutoff`;
  `db/queries/tenants.sql:229`, `locations.sql:491`, `departments.sql:183`, `employees.sql:1514`), domain'i `DayCutoffs.Set`
  (`internal/domain/tenant/daycutoff.go:1264`; kişi düzeyinde `Actor.Mark` önce — 00132'nin öz-kart kemeri `employees.day_cutoff`'u
  korur, `db/migrations/00132_trail_the_manager_link_and_belt_the_own_card.sql:170`). Rota `/admin/business-day` merkezin sınıfındadır
  (`internal/handler/scope.go:161`).
- Yayın anahtarı üretimde 2026-10-22'den beri açıktır (`deploy/k8s/05-config.yaml:206`); ADR 0052 K2'nin ön koşulu.

**Kart seçimleri.**
1. **Üç yeni tablo, üçü de append-only** (karar FD-13; 00021'in deseni: REVOKE UPDATE/DELETE + satır tetikleyicisi + `*_no_truncate`).
   - **Kişi geçmişi:** işletme, kişi, `effective_from` (tarih), kesim (`time`, **NULL = kademeye dön**), kaynak (`backfill` | `panel`),
     `created_by`, `created_at`. Satır yalnız başlangıç taşır ve bir sonraki kırılmaya dek geçerlidir; bitiş tarihi yoktur, bu yüzden
     **ters aralık oluşamaz** (HR-REF §1.5/4'ün sorunu yapı gereği yoktur).
   - **İstisna:** işletme, kişi, gün, kesim (`time`, **NULL = istisna geri çekildi**, mezar taşı), `created_by`, `created_at`. Bir gün
     için en yeni satır geçerlidir (kaynağın *"upsert"*'ünün append-only karşılığı).
   - **Kademe geçmişi:** işletme, düzey (`tenant` | `location` | `department`), düzeyin kimliği (düzey başına ayrı, nullable FK sütunu
     + "tam biri dolu" CHECK; FK'ler `ON DELETE RESTRICT`), `effective_from`, kesim (`tenant` düzeyinde NOT NULL; şube ve departmanda
     NULL = devral), kaynak, `created_by`, `created_at`.
   - Kesim sütunlarında 00064'ün dakika CHECK'i aynen (`date_part('second', …) = 0 AND … < '24:00'`).
   - `(source = 'panel') = (created_by IS NOT NULL)` ve `created_by`'ın `(created_by, tenant_id) → admin_users` bileşik FK'si
     (M17-08'in 00127 deseni; m17-ik *"Her kartın miras aldığı kısıtlar"*). `created_at` yalnız DB varsayılanı `clock_timestamp()`,
     INSERT yetkisinin dışında.
   - Tablo ve kısıt adları yapıcınındır.
2. **"Yerinde güncelleme" bir INSERT'tir** (adlandırılmış eşdeğerlik; HR-REF §1.2.6, §4.7/3). Aynı `effective_from`'a yeni bir satır
   yazılır ve çözücünün kuralıyla (en geç başlangıç, eşitlikte en yeni `created_at`, sonra en büyük kimlik — `workweek.Resolve`,
   `internal/domain/workweek/resolve.go:31`) kazanır. Kaynağın *"bölme"*si de yapı gereğidir: D'den itibaren yazılan satır, D'yi kapsayan
   önceki satırı D−1'de bitirmiş sayılır ve bir sonraki kırılmayı geçmez (SDH-08).
   - SDH-05'in *"tam olarak 1 satır"* beklentisi **etkin** satıra uyarlanır: o başlangıç gününde çözücünün gördüğü tek bir değer vardır;
     tabloda eski satır iz olarak kalır. Bu, vakanın Tappa biçimidir ve satır adında söylenir.
   - **Değer zaten aynıysa yazılmaz** (SDH-06): karşılaştırma **kişi katmanının kendi değeriyle**dir (geçmişin o güne verdiği değer, NULL
     = devral), son çözülmüş değerle değil. Açıkça 05:00 seçmek ile devralınmış 05:00 farklı durumlardır: ilki kademe değişince
     kaymaz. SDH-06'nın biçimi (satır [5], 5 yaz → yazma yok) aynen geçer.
3. **Çözücü tektir ve Go'dadır** (ADR 0052 K2; HR-REF §1.2.6, §4.1.3).
   - Gün D için: D'nin en yeni istisna satırı (NULL değilse) › kişi geçmişinin D'deki değeri (NULL değilse) › kademe: departman ›
     şube › işletme, her biri **kendi tarihli geçmişinin D'deki değeri** › sistem varsayılanı. İşletme düzeyi her zaman doludur
     (başlangıç satırı + NOT NULL); sistem varsayılanına pratikte inilmez, ama çözücü onu adlandırır (SDH-03'ün ikinci yarısı).
   - Her tarihli okuma `workweek.Resolve`'dur; SQL yalnız satırları **daraltır** (yerel tarih d için d−1…d+3'ü kapsayan sınırlı bir
     okuma), kazananı seçmez. *Düzeltme (2026-12-22, ölçüldü — `workweek.BusinessDayAt`, `businessday.go`):* pencerenin sağ ucu
     `min(D+1 @ H(D+1), D+2 @ H(D+2))`'dir ve D, d+1'e kadar çıkabilir, yani fonksiyon d−1…d+3'ün kesimini sorar; D−1…D+1'e
     daraltılmış bir okuma kesimden sonraki her dokunuşu sessizce *"iş günü yok"*a düşürürdü. Dokunuş yolunun okuması bu yüzden
     en az d−1…d+3'ü kapsar. Bir DB testi SQL daraltmasıyla Go çözümünün her seed kişisi ve her gün için aynı değeri verdiğini ölçer (daraltmanın bir
     satırı kaçırması bir mutasyondur).
   - Çözücü değerle birlikte **kaynağını** da döndürür (istisna / kişi / departman / şube / işletme): gün modalının *"Day starts at"*
     ipucu ve iş günü ayarları ekranının *"devralıyor"* cümlesi bunu okur.
4. **Kademenin şube ve departmanı kişinin o günkü birim atamasıdır, profil değil** (karar FD-13; M17-08 devir notu — *"kademenin hangisini
   okuyacağı M17-28'in kararıdır"*). **Varsayılan (a), Q100'e bağlı** (birleşme kapısı). **USER kararı (2026-12-22): Q100 = (a)** — o günün birim ataması; geçmiş günler kaymaz. M17-28 ve M17-31 birleşebilir. Bu, ADR 0052 K2'nin kademe sırasındaki
   *"profil şubesi"* ve CLAUDE.md §5'in iş günü paragrafındaki *"çalışanın profil şubesi"* ifadesinden adlandırılmış bir ayrılmadır (ADR
   0053 §3.3); §5'in yeni cümlesi Q96 usulüyle önerilir. Q100 (b) seçilirse okuma profile döner ve bu seçimin taşıma sapması kalkar,
   yerine K2'nin *"geçmiş günler kaymaz"* kuralı taşımada adlandırılmış bir istisna olur.
   - Gerekçe K2'nin kendisidir: *"geçmiş günler kaymaz"*. Profil (`employees.location_id`, `department_id`) tarihsizdir; taşımadan sonra
     geçmiş bir günü profille çözmek o günü yeni şubenin kesimiyle yeniden kovalardı. Atama tarihlidir (`UnitsOn`,
     `internal/domain/tenant/units.go:96`; çözücü `ResolveUnits`, `:80`).
   - Okuma D gününün atamasıdır (atamalar Pazartesi'den geçerlidir; `workweek.Resolve` D'de en geç başlayanı verir). Ataması olmayan kişi
     (K-14, API'nin yönettiği, lokasyonsuz) bugünkü gibi şube ve departman düzeyini atlar.
   - **Adlandırılmış sapma — taşıma haftası.** Profil taşımada hemen, atama sonraki Pazartesi'den değişir
     (`TestUnitsDB_AMoveDatesTheNewUnitFromTheNextMonday`). Eski ve yeni şubenin kesimleri farklıysa, taşıma ile Pazartesi arasındaki
     günlerde dokunuş artık **eski** birimin kesimini okur (bugün yeni profilinkini okuyordu). Bu, *"geçmiş ve istisna yokken sonuç
     bugünküyle aynı"* kuralının tek istisnasıdır. Bir DB testi bunu ölçer: Çarşamba taşıması, iki şubede farklı kesim; Perşembe'nin
     dokunuşu eski şubenin kesimiyle, sonraki Pazartesi'ninki yenisiyle kovalanıyor; profille aynı olan atamada sonuç bugünküyle aynı.
   - `TestDayCutoffDB_ABranchCutoffReachesItsUnitPeopleAsFromTheBranch` bugün profil anlamını sabitler; kart onu **bilerek** atama
     anlamına çevirir (profil = atama iken değer aynıdır, vaka adı değişir) ve gerekçeyi testin yorumuna yazar.
5. **Geçiş: her düzeye bugünkü değeriyle başlangıç satırı** (ADR 0052 K2; HR-REF §1.5/7).
   - Migration her işletmeye (`tenants.day_cutoff`), `day_cutoff`'u dolu her şubeye ve departmana ve `employees.day_cutoff`'u dolu her
     kişiye `backfill` kaynaklı bir başlangıç satırı yazar. Başlangıç günü, işletmenin oluşturulduğu gündür (işletme diliminde); hiçbir
     punch ondan önce değildir. Bir kapsama sorgusu migration'ın sonunda ve testte koşar: dolu bir sütunun başlangıç satırı olmaması = 0.
   - NULL sütun satır yazmaz (satırın yokluğu "devral"dır); böylece hiç kesimi olmamış bir şubenin silinmesi bu tablolar yüzünden
     reddedilmez.
   - Geçiş anında hiçbir geçmiş hafta yeniden kovalanmaz: başlangıç satırları bugünkü `coalesce`'in aynı değerini üretir (seçim 4'ün
     taşıma sapması dışında). Kabul kriteri: migration'dan önce ve sonra her seed kişisinin son 8 haftalık dokunuşlarının çözülmüş kesimi
     aynı (sapma vakası hariç).
   - **Kişi düzeyi:** `employees.day_cutoff` kişinin kademedeki kendi değeriydi; geçişten sonra kişinin tarihli değeri kişi
     geçmişidir. Sütun **okunmaz**; yazarı (`SetEmployeeDayCutoff`) yalnız ayna olarak kalır (seçim 8).
6. **Kovalama kuralı tek fonksiyondur ve `workweek`'tedir** (M17-27 ile paylaşılır).
   - İmza: an, işletmenin `*time.Location`'ı ve gün başına kesim fonksiyonu → iş günü (`Date`) ve pencerenin iki ucu, ya da *"çözülemez"*.
     Kural HR-REF §4.3.1'inkidir: punch'ın **kendi takvim gününün** kesimi.
   - Dokunuş yolu aynı fonksiyonu çağırır: `tap.DayCutoff` gün başına kesim taşıyacak biçimde genişler (değer + kişinin o çevredeki gün
     kesimleri ya da bir arama). Geçmiş, istisna ve tarihli kademe yokken her gün aynı değeri döndürür ve `BusinessDayStart`'ın sonucu
     **bayt bayt aynıdır**.
   - **`NextBusinessDayStart`'ın `+26 sa` kuralı (ADR 0032 §A.3) değişken kesimde geçersizdir:** H(D)=00:00 ve H(D+1)=23:00'te iş günü
     ~47 sa'dir, `+26 sa` onu ortadan böler. Pencerenin sağ ucu doğrudan `D+1 @ H(D+1)`'den kurulur (HR-REF §4.3.1). Sabit kesimde iki
     kural aynı anı verir; mevcut DST taraması (`TestDecide_BusinessDayBoundaryHoldsInEveryZoneEveryCutoffEveryFiveMinutes`) ve ölçülmüş
     anlar (`TestDecide_BusinessDayPinsTheMeasuredInstants`) değişmeden geçer. ADR 0032 §A.3'e tarihli not.
   - Çözülemeyen kesim (`TestDecide_BusinessDayUnresolvableCutoffIsNoBusinessDay`) aynen *"iş günü yok"*tur.
7. **Dokunuş anı aynı çözücüyü okur; fail-soft korunur** (ADR 0052 K2 *"Dokunuş anı aynı çözücüyü kullanır"*; ADR 0032 §A.1).
   - Üç okuyucu (dokunuş `checkin.go`, tahmin `tapprediction.go`, talep `claim.go`) yeni okumayı **aynı sorgudan** alır; kesim yine
     `tap.SwitchedDayCutoff`'tan (tek kapı) geçer. Kişinin kademesi yine **işverenin** bağlamında çözülür — eş mekân plaketinde de
     (`TestHoldingTap_TheBusinessDayIsTheEmployersOnThePeersPlaque`; ADR 0027 §7).
   - Bozuk ya da çözülemeyen değer *"iş günü yok"* sayılır (`checkin.go:1712-1717`'nin deseni); uydurulmuş bir kesim yazılmaz. Sorgu
     hatası bugünkü `GetEmployeeForTap` hatası gibi davranır (yeni bir hata yolu açılmaz); okuma mümkünse bugünkü sorguyla aynı ifadede
     ya da aynı işlemde yapılır.
   - `transactions.business_day_start` yazılmaya devam eder: motorun o an kullandığı değerin kanıtıdır (§4.3). Okuma onu kova olarak
     kullanmaz (M17-32).
   - **Kanıt:** `TestDecide_` önekli bütün tablo testleri değişmeden geçer; tap golden'ları (`TestUnbrandedScreens_AreByteIdenticalToTheGolden`,
     `TestClaimScreens_AreByteIdenticalToTheGolden`) değişmez; yeni vakalar eklenir (istisna, geçmiş, tarihli kademe, seçim 4'ün sapması).
     `tappa_app` ile koşan bir checkin DB testi üç tablonun eksik GRANT'ini yakalar (sahip bağlantısıyla koşan test yakalamaz).
   - Holding kuralı, yön tahmini (`tap.PredictDirection`, `decide.go:694`), çalışanın düzeltmesi (ADR 0032 Faz B) ve
     `punch_events.direction` aynen kalır (ADR 0052 K1).
8. **Yazma yolu** (HR-REF §1.2.6, §4.6; ADR 0052 Ç1: yalnız merkez, `ActBusinessDayWrite`).
   - **Kişi geçmişi:** *"D'den itibaren"*. D geçmiş bir gün ya da bugün olabilir (gün modalı geçmiş bir günü düzeltir, M17-35); **gelecek
     yok** (gelecekteki tek gece vardiyası için istisna vardır). Erim kilit kontrolüne girer (seçim 9).
   - **İstisna:** yalnız D günü; geçmiş, bugün ya da gelecek. Geri çekme mezar taşı satırıdır.
   - **Kademe (işletme, şube, departman):** *"bu günden itibaren"* — `effective_from` = bugün (işletme diliminde); geçmiş tarih yok
     (kullanıcı kararı 2026-12-09: geçmiş günler kaymaz). M15-07'nin ayar ekranı (`/admin/business-day`, `DayCutoffs.Set`/`Review`)
     aynı akışla kalır; değişen yazdığı yer **ve okuduğu kişi dünyası**dır: ekranın yükleyicileri bugün kişinin şube ve departmanını
     profilden okur — `load` (`internal/domain/tenant/daycutoff.go:549`), `heirsOf` (`:849`), `Review` (`:934`) ve taşıma önizlemesi
     `Move` (`:1151`). Seçim 4'le aynı kural bu dördüne de uygulanır: kişinin o günkü birim ataması. Aksi hâlde ekranın *"devralıyor"*
     cümlesi, çakışma sayısı ve önizleme çözücüden ve erimden ayrışır. Kabul kriteri: ekranın devralan sayısı ile erimin kişi kümesi aynı
     fikstürde eşit (taşıma haftası vakası dahil).
   - **Ayna** (adlandırılmış; binary geri alma ön koşulu): her yazma aynı işlemde mevcut sütunu (`tenants`/`locations`/`departments`/
     `employees.day_cutoff`) **bugün geçerli değere** eşitler. Çözücü sütunu okumaz; ayna yalnız eski binary'nin geri dönüşü içindir (eski
     binary bugünün değerini görür, geçmişi ve istisnayı görmez). Bir DB testi her yazmadan sonra ayna = çözücünün bugünkü değeri
     eşitliğini ölçer. Kişi geçmişinin geçmiş tarihli satırı aynayı yalnız bugüne değdiğinde değiştirir.
   - **Sıra:** sınır → *(M17-31: birim anahtarları, işlemin ilk ifadesi)* → `Actor.Mark` → kişi ya da düzey okuması → ADR 0037 → erim
     → yazma + ayna + `audit_log`. Erim kontrolü M17-31'de bu sıraya takılır; bu kart adımı ve fonksiyonu bırakır, o güne dek kilitli hafta
     yoktur. Ret cümlesi kilitli birim-haftayı adlandırır, ör. *"Week of 2 Nov at {unit} is locked."* — Go yolu da DB kemeri de aynı
     cümleyi verir (kemer ilk kilitli birim-haftayı hatanın `DETAIL`'ine kimlikle koyar; M17-31 seçim 11).
   - Audit `detail`'i düzeyi, konunun kimliğini, `effective_from`'u ya da günü ve eski/yeni kesimi taşır (kesim kişisel veri değildir);
     sahipte `self_decided`.
   - Panel uçları (kişi geçmişi, istisna ve geri çekme) `mountWriting`'in ana grubundadır (askıda reddedilir, ADR 0025) ve merkezin
     sınıfındadır (`scopeHeadOffice`). Bu kart ekran **çizmez**: gün modalının editörü M17-35'tedir; çalışan kartındaki mevcut kişi
     kesimi alanı kişi geçmişine *"bugünden itibaren"* yazar.
9. **Erim** (HR-REF §1.2.6, §1.5/5; PAGES §D.1 SDH-09; ADR 0052 K2 *"Düzenleme geçmişi yeniden kovalar"*). Saf bir fonksiyon:
   - kişi geçmişi D'den itibaren → `[D, sonraki kırılma − 1]`, sonraki kırılma yoksa açık uçlu (SDH-09 (a) ve (b) aynen);
   - kademe yazması → aynı kural, ama erim o kademeden **devralan** her kişinin (kademeyi o gün okuyan) gününe uygulanır;
   - istisna → yalnız D;
   - **D−1 haftası:** yeni H(D) eski H(D)'den büyükse D'nin erken punch'ları D−1'in iş gününe kayar (HR-REF §1.5/5). Kilit kontrolü
     haftalar kümesine D−1'in haftasını da ekler. `Reach` fonksiyonu SDH-09'un beklediği aralığı verir; D−1 eki kilit kontrolünün
     ayrı adımıdır (vakalar ikisini ayrı ölçer).
   - Erim kilit kontrolü için ISO haftalar ve o haftaların Pazartesi ev birimleri kümesine çevrilir (M17-31'in girdisi; birimsiz kişi
     kilitten etkilenmez — HR-REF §4.4.4).
10. **Öz-yazma iki katmanda reddedilir** (ADR 0037 §4; ADR 0052 Ç3; M17-49 devir notu).
    - **Alan kapısı:** bağlı yönetici kendi satırına kişi geçmişi ya da istisna yazamaz, kendi kademe değerini (kişi düzeyi) değiştiremez
      (`refuseOwnLinkedRow` / `ActOwnCardFields` deseni; bugün kemerin 42501'i bu yolda 500'dü — M17-49 notu: alan kapısı bu kartındır).
    - **DB kemeri:** kişi geçmişi ve istisna tablolarında birer `BEFORE INSERT` tetikleyicisi; kişinin `employees.admin_user_id`'si
      yazarın kendisiyse ve yazarın rolü `owner` değilse 42501 (00132 ve 00144'ün `leave_not_on_own_row` biçimi). Sahip geçer;
      `self_decided` audit `detail`'inde.
    - Kademe tablosu kişi taşımaz; bağlı bir merkez yöneticisinin kendi departmanının kesimini değiştirmesi bugün de mümkündür ve ADR
      0037 §7 listesinde değildir — adlandırılmış bedel, değişmez.
11. **Aktör kemeri** 00127/00142/00144'ün biçimidir: AFTER INSERT, satırın `created_by`'ı `tappa.admin_actor` değilse 42501; yalnız
    `tappa_app` oturumunu bağlar (seed ve Faz D/E fikstürleri sahip olarak yazar; R5d). Append-only her rolü bağlar.

**Kapsam.**
- Migration'lar (aday **00160…**, kart açılırken bütün dallarda ölçülür; karar FD-18). **Kart düzeltmesi (2026-12-22, koordinatör):** migration **00160** (`00160_date_the_business_day.sql`, tek dosya). İlk yazım 00160'ti; M17-28 Q100'ü beklediği için M17-29 (00147) ve M17-31 (00161+) ondan önce birleşir, numara aralıklı bir boşluğa alındı. Numara birleştirme anında bütün dallarda yeniden ölçülür.
  - üç tablo (§6 beşlisi, append-only, kemerler, `REVOKE ALL … FROM tappa_app` + `GRANT SELECT` ve sütun listeli `INSERT`; UPDATE yok),
    `SET LOCAL lock_timeout` ile (FK ebeveynleri `tenants`, `employees`, `locations`, `departments`, `admin_users` — `employees` sıcak
    tablodur; 00144'ün adlandırılmış bedeli (2) emsali);
  - geri doldurma ve kapsama sorgusu;
  - dokunuş yolu artık `employee_unit_assignments`'ı da okur (seçim 4); bu tablo da tap yolunun okumasına girer. Okumanın indeksi
    M17-08'de vardır (yapıcı ölçer); yoksa ayrı dosya + `CONCURRENTLY`. M17-31'in bu tabloya ve bu kartın tablolarına koyacağı kemer
    tetikleyicisinin migration'ı da `Down`'u da (`DROP TRIGGER` ACCESS EXCLUSIVE alır) kendi `lock_timeout`'unu taşır (M17-31 seçim 8);
  - dokunuş yolunda okunan indeksler (kişi × `effective_from`, kişi × gün, düzey × konu × `effective_from`) **tabloyla aynı dosyada**
    yaratılabilir: tablolar yenidir ve boştur. Sıcak tabloya (`employees`, `transactions`) indeks eklenmez; gerekirse ayrı dosya +
    `CONCURRENTLY` (CLAUDE.md §6).
- `db/queries/`: çözücünün daraltılmış okuması (dokunuş yolu için tek ifade ya da aynı işlem), panel okumaları, üç INSERT, ayna
  güncellemeleri (mevcut setter'lar).
- `internal/domain/workweek/`: kovalama fonksiyonu (seçim 6) ve BD vakaları.
- Yeni saf çözücü + erim (paket `internal/domain/businessday` önerisi; yalnız stdlib + `workweek`; `go list -deps` ve float taraması).
- `internal/domain/tap/` (`DayCutoff`'un gün başına biçimi, sağ uç), `internal/domain/checkin/`, `internal/domain/tenant/`
  (`tapprediction.go`, `daycutoff.go` yazarları), `internal/domain/claim/` (okuma), `internal/handler/` (uçlar, rota envanteri).
- Envanter kayıtları (M17-08'in listesi emsal): `internal/db/privcatalog_test.go` (`privCatalogAllowed`), `appendonly_truncate_test.go`
  (`truncateTargets`), `cmd/tappa/scriptguards_test.go`, `scripts/redline-check.sh`, `scripts/pg-restore-verify.sh`, `m11schema_test.go`,
  `operatorplaques_test.go`, `identitypassword_test.go` (`laterDownLocks`), `cmd/tappa/storekeyshape_test.go`; `TRUNCATE tenants CASCADE`
  kapanışı 60 → 63 ilişki (66 sınırına yaklaşır: `probeLockTimeout` 63 × 15 ms = 945 ms < 1 s; m17-devir backlog maddesi). Sınırı
  M17-29 (64) değil M17-31 (67) aşar; sabitin türetilmesi M17-31'in kapsamındadır.
- ADR 0052'ye *"M17-28 uygulama notu"*; ADR 0032 §A.1, §A.2, §A.3, §A.5, §A.7'ye tarihli notlar (ADR 0052 §5.3'ün ADR 0032 satırı).
- **CLAUDE.md §5 iş günü paragrafı** (*"İş günü takvim günü DEĞİLDİR"*): *"geçmiş + istisna; kademe kişinin varsayılanı ve tarihli;
  şube ve departman kişinin o günkü biriminden; dokunuş anı aynı çözücüden"* — metni yapıcı kart commit'inde önerir, kullanıcı onaylar,
  ayrı `docs(claude)` commit'iyle yazılır (Q96, Q88/Q91 emsali). Okuma yarısı (parity kovası) M17-32'dedir (ADR 0052 §5.2).

**Dokunulan dosyalar ve tablolar.** `db/migrations/<yeni>` (üç tablo + geri doldurma), `db/queries/employees.sql`, `daycutoff.sql`,
`tenants.sql`, `locations.sql`, `departments.sql`, `internal/store` (üretim), `internal/domain/workweek/`, yeni çözücü paketi,
`internal/domain/tap/{types.go,decide.go,businessdayswitch.go}`, `internal/domain/checkin/checkin.go`, `internal/domain/tenant/
{tapprediction.go,daycutoff.go}`, `internal/domain/claim/claim.go`, `internal/handler/{daycutoff.go,employeecard.go,scope.go}`,
`internal/db/*_test.go` envanterleri, ADR 0052, ADR 0032. `transactions` ve append-only izdüşümler (`punch_events`, `site_punches`)
dokunulmaz.

**Kabul kriterleri.**
- **Saf vakalar tablo testinin satırlarıdır:** BD-01…05 (`workweek`'in kovalama fonksiyonu; BD-05 akşam kesimi; dakikalı kesim ek
  vakası 05:30), SDH-01…09 (çözücü ve erim; SDH-01'in ters satırı Tappa'da oluşamaz — satır, çözücüye verilen bitişli bir `Effective`
  ile `workweek.Resolve`'un ters aralığı yok saymasını ölçer; SDH-05'in Tappa biçimi seçim 2'de). SDH-10 M17-31'dedir.
- Değişken kesim: H(D) ≠ H(D+1) iken pencere 24 sa değil ve sağ uç `D+1 @ H(D+1)`; H(D)=00:00, H(D+1)=23:00 vakası `+26 sa`'lik
  eski kuralın yanlış sonucunu mutasyonla yakalıyor.
- Şema: üç tablo §6 beşlisiyle; filtresiz RLS izolasyon testi; append-only (UPDATE/DELETE `tappa_app`'te yok, satır tetikleyicisi
  sahibi de reddediyor, TRUNCATE tetikleyicisi var); `privCatalogAllowed` dökümden satır satır; etkin yetki sütun sütun kartla aynı.
- Kemerler: aktör (işaretsiz `tappa_app` yazması 42501; sahip bağlantısı geçer); öz-yazma (bağlı yöneticinin kendi kişi geçmişi ve
  istisnası 42501, Go kapısı atlanarak ölçülür; sahip geçer, `self_decided`); dakika CHECK'i; `source`/`created_by` CHECK'i; FK RESTRICT.
- Geri doldurma: kapsama sorgusu 0; migration'dan önce ve sonra seed kişilerinin son 8 haftalık dokunuşlarının çözülmüş kesimi aynı.
- Dokunuş yolu: `TestDecide_` tabloları değişmeden yeşil; tap ve talep golden'ları bayt bayt aynı; yeni vakalar: istisnalı gün,
  geçmiş kırılması, tarihli kademe (dünkü dokunuş eski değerle, bugünkü yeniyle), çözülemeyen kesim *"iş günü yok"*; seçim 4'ün taşıma
  sapması DB testiyle ölçüldü; `tappa_app` ile koşan checkin DB testi yeşil.
- Tahmin ve talep aynı çözümü okuyor: aynı kişi ve an için tap ekranının tahmini, kaydın yönü ve talep penceresi aynı iş gününe bakıyor
  (bir DB testi üçünü birlikte ölçer).
- Yazma: SDH-06'nın yazmama kuralı DB'de (satır sayısı değişmez); kademe yazması geçmiş tarihi reddediyor; kişi geçmişi gelecek tarihi
  reddediyor; ayna eşitliği her yazmadan sonra; audit `detail`'inde kişisel veri yok; uçlar askıda 403, şube yöneticisine 403 (matris),
  sınıflanmamış rota yok.
- Erim: SDH-09 (a) ve (b); kademe yazmasında devralanların erimi; D−1 haftası eki (H yükselince var, düşünce yok).
- `Down`: `backfill` dışında satır varken reddediyor; satırsız temiz; `tappa_app` ile 42501. Uygulanmış migration değişmedi.
- Ops rolleri: tablolar kişisel veri taşımaz (kesim ve tarih); ADR 0048'in `scoped-access.sql`'i onları sıradan tablo gibi kapsar
  (yeni tablo sonrası yeniden koşu kullanıcı adımı, `deploy/README.md`). Kişisel veri kapısı (M16-61, Q13) genişlemez.

**D testleri.** BD-01…05, SDH-01…09.

**Tuzaklar.**
- **Profil ile atama.** Kademeyi profilden okumak geçmiş günleri taşımadan sonra yeniden kovalar (seçim 4); atamadan okumak taşıma
  haftasında bugünden farklı sonuç verir — sapma adlandırılmış ve testlidir, gizlenmez.
- **`+26 sa`.** Değişken kesimde sağ ucu toplamayla bulmak pencereyi böler (seçim 6).
- **Tek değer varsayımı.** `tap.DayCutoff` bugün tek değerdir; D−1 ve D+1'in kesimini de taşımayan bir genişletme gece vardiyasının
  çıkışını yanlış güne koyar. Pencerenin iki ucunu sunucu çözer (HR-REF §4.7/2); istemciye uç bırakılmaz (gün modalı M17-35).
- **"Yerinde güncelleme"yi UPDATE ile yazmak** append-only'yi ve izi bozar; aynı başlangıca yeni satır yeterlidir (seçim 2).
- **Fail-soft'un sınırı.** Bozuk değer *"iş günü yok"*tur; sorgu hatası değildir. Yeni okuma yeni bir hata yolu açarsa dokunuş
  yazılamaz (§4.6) — okuma bugünkü okumayla aynı ifadede ya da işlemde kalır.
- **Eksik GRANT** yalnız `tappa_app` ile koşan testte görünür (sahip bağlantısı RLS'i ve yetkiyi atlar).
- **DST.** Değişken kesimde pencere 1 dk'ya kadar kısalabilir (H(D)=23:59, H(D+1)=00:00) ve bahar ileri sarmasında kenar vakası
  oluşur; `BusinessDayStart`'ın tekrarlanan duvar saatini erken ana çözme kuralı (`decide.go:840` yorumu) aynen uygulanır, kenar bir
  vakayla sabitlenir.

**Devir notu (yeniden inceleme, 2026-12-22).** M17-08'in artığı, kod yok: ileri tarihli işe girişten önce taşınan kişi (işe giriş
satırı A, sonradan yazılan taşıma satırı B daha erken başlar) işe giriş günü A'ya geri döner — işe giriş satırı o gün başlar ve
`workweek.Resolve`'da kazanır. `UnitOn`'un ilk yazılan kuralı yalnız her başlangıçtan önceki günleri korur; işe giriş satırını taşıma
anında kapatmak `Move`/`TransferWeek`'in (M17-08) işidir.

**Kapsam dışı.**
- Hafta kilidi ve SDH-10'un reddi (M17-31; bu kart erimi ve takılma yerini bırakır).
- Okuma anının kovası, raporların geçişi ve §5'in parity paragrafı (M17-32).
- Gün modalının *"Day starts at"* editörü ve *"yalnız bu gün / bu günden itibaren"* seçimi (M17-35; PAGES §B.8.2, §B.14/4).
- `transactions.business_day_start`'ın anlamının değişmesi (yazılmaya devam eder; okumada kova değildir — M17-32).
- Kademe ayarlarının yetki modelinin değişmesi (yalnız merkez, M17-03'ten beri); alan devri ve DST düzeltmesi (ADR 0052 §3).

## M17-29 — İptal kaydı

- **Bağımlılık:** M17-27 (sayılabilir küme; iptal edilen satır hesaba da ham sayıya da girmez — FD-10), M17-28 (okuma anı iş günü:
  punch'ın haftası), M17-04 (kapsam kapısı, `PunchTargetAt`), M17-49 (bağlı yönetici), M17-50 (`manualRefusal` emsali), M17-22
  (toplu yazma emsali, `MaxBatch`). **Q76 birleşme kapısı kalktı:** cevaplandı (a) — şube anında iptal eder (koordinatör, kullanıcının yetkisiyle,
  2026-12-22); iptal satırı kimi, zamanı ve gerekçeyi taşır. ADR 0053 kabul edildi (2026-12-22). Yayın anahtarının ilk tüketicisi
  (FD-1): fonksiyon bu kartta doğar, biçimi Q73'ündür (M17-32 kesinleştirir).
- **Kırmızı çizgi:** §4.3 (`transactions`'a dokunulmaz; iptal ayrı append-only tablodur), §4.5 (kapsam yazmanın içinde; toplu partide
  varlık sızmaz), §4.6 (iptal edilen kayıt kaybolmaz — geçmişte görünür), §7 (gerekçe loglanmaz).
- **Araç:** `tappa-db-migrator` · **Mercek: iki**
- **Commit:** `feat(punch): void a record with a reason, one row per record`

**Amaç.** Kaynağın *"punch silme"*sini (HR-REF §4.1.1, §4.2.2, §4.2.3; PAGES §B.8.7, §B.14/6) Tappa'nın değişmezlik kuralı içinde
kurmak: iptal, kaydın yanına yazılan ikinci bir append-only satırdır; kayıt `transactions`'ta kalır, hesaptan ve gün listesinden düşer,
geçmiş ve audit görünümünde gerekçesiyle durur (ADR 0052 Ç3). Bu kart domain'i, şemayı, kemerleri ve panel uçlarını taşır; gün
modalındaki çöp kutusu düğmesi M17-35'indir (Faz D *Liste düzeltmesi* 8).

**Kart seçimleri.**

1. **Tablo `transaction_voids`** (aday migration numarası kart açılırken ölçülür — FD-18): `id uuid` (DB varsayılanı), `tenant_id`,
   `transaction_id`, `reason text NOT NULL`, `voided_by uuid NOT NULL`, `created_at timestamptz NOT NULL DEFAULT now()`. Kayıt başına
   tek satır: `UNIQUE (tenant_id, transaction_id)`. Bileşik FK'ler: `(transaction_id, tenant_id) → transactions (id, tenant_id)`
   (`transaction_reviews`'ın `00005:282` emsali), `(voided_by, tenant_id) → admin_users (id, tenant_id)`. Gerekçe CHECK'leri leave
   emsalinin biçimidir (`00144` `leave_steps_reason_*`): kırpılmış, 1–500 karakter (inceleme notunun tavanı `maxReviewNote` ile aynı
   — ikisi de punch geçmişinde yan yana basılır). §6'nın beşlisi, `REVOKE ALL`, yalnız `SELECT` ve sütun listeli `INSERT`
   (`created_at` hariç — §6'nın *"karar sütununu uygulama yazmaz"* kuralı), 00021 deseni (`*_no_mutation` + `*_no_truncate`),
   append-only ailesinin üç listesi (`truncateTargets`, `scripts/pg-restore-verify.sh`, `scripts/redline-check.sh` —
   `TestAppendOnlyTablesAreNamedByBothScripts`), `privCatalogAllowed`'a bilinçli satırlar.
2. **Kemer: `BEFORE INSERT` tetikleyicisi** (fonksiyon `REVOKE ALL … FROM PUBLIC`, `EXECUTE` yalnız sahipte). Sırayla reddeder:
   (a) `voided_by` işlemin işaretli aktörü değil (`tappa.admin_actor`, `Actor.Mark`; 00127/00132 deseni); (b) satır bu tenant'ta yok;
   (c) **holding satırı** — `site_tenant_id IS NOT NULL` (kullanıcı onaylı 2026-12-09; `site_punches`'a yansımazdı, ADR 0052 Ç3);
   (d) iptal edilemez satır — `verdict` `reject` ya da `ignored`, ya da `practice` (zaten ham sayıya girmez, iptalin anlamı yok);
   (e) **öz-iptal** — satırın kişisi `voided_by` üyeliğine bağlıysa (`employees.admin_user_id`) ve üyelik sahip değilse ret; kişi
   satırı `FOR SHARE OF e` ile, üyelikle tek ifadede okunur (00133'ün okuması); sahip `self_decided` ile geçer (ADR 0037 §4);
   (f) yazarın aktif üyeliği yok. Kemer adları Go'da kapalı bir eşlemeyle domain hatalarına döner (`manualRefusal`'ın emsali);
   eşlenmeyen bir ad 503'tür, metni loglanmaz. Kilit kemeri bu tetikleyiciye M17-31'de eklenir.
3. **Sıra (ifşa kuralı):** sınır (id biçimi, gerekçe biçimi, parti boyu) → yayın anahtarı → (M17-31: birim anahtarları) →
   `Actor.Mark` → kaydın kendi `'punch-decision:'` anahtarı (aşağıda 4) → satırın okunması ve kapsamı yazmanın içinde
   (`ActPunchVoid`, hedef `PunchTargetAt` ile: punch'ın lokasyonu ve kişinin o haftaki birimi; `PeerVenue` matriste zaten ret) —
   kapsam dışı satır **var olmayan satırla aynı** 404 → iptal edilemez sınıflar (holding, `reject`/`ignored`/practice, zaten iptal
   edilmiş) → **bekleyen `flag`'in karar yetkisi** (seçim 12) → öz-iptal → (M17-31: kilit) → INSERT + `audit_log`. Kişiyi bilmeyi gerektirmeyen ret kişiyi bilmeyi gerektirenden önce
   gelir; holding satırının reddi kapsam kontrolünden **sonradır** (kapsam dışındaki bir eş mekân satırı da 404'tür). Kilit adımı
   `worklock.Hold`'un döndürdüğü kümeyi okur (M17-31 seçim 6); kapsam dışı satır kilitli haftada da 404'tür.
4. **İptal ile karar yarışır, ikisi de aynı anahtarı alır.** `transaction_reviews` INSERT'i ve iptal INSERT'i birbirinin yokluğunu
   okur; ikisi aynı anda commit ederse ikisi de geçerdi (yazma çarpıklığı). Her ikisi `pg_advisory_xact_lock(hashtextextended(
   'punch-decision:' || tenant || ':' || transaction_id, 0))` alır (iptal, inceleme kararı ve talep onayının çapası). Tap bu ad alanını
   hiç almaz. Toplu iptalde anahtarlar transaction id'nin bayt sırasıyla alınır. M17-31'in birim anahtarlarından **sonra**, tap kişi
   kilidinden **önce** durur (ADR 0053 §2.4'ün sırasındaki halka).
5. **İptal edilmiş satır karar alamaz.** `InsertTransactionReview`'ın `INSERT … SELECT`'ine `NOT EXISTS (transaction_voids …)` eklenir
   (sıfır satır → `review.ErrNotReviewable`'ın yeni bir alt sınıfı *"voided"*); `tappa_check_transaction_review`'ın yeni tanımı iptal
   edilmiş satırı reddeder (iki katman). **Talep onayı** çapası iptal edilmişse reddedilir (*"The record this claim answers was
   voided."*), talep reddedilebilir kalır; onay yolunda iptal okuması `'punch-decision:'` anahtarının altındadır.
6. **Bekleyen `flag` kuyruktan düşer.** Bekleyen kaydı okuyan her sorgu (bugün `CountPendingFlagged` `reviews.sql:55`,
   `ListFlaggedForReview` `:102`, `ReadReviewTarget` `:255` ve yapıcının taramasıyla bulunan diğerleri — ör. `transactions.sql`
   `:976`, `:1608`) iptal anti-join'i taşır. Tarama bir test olur: `t.verdict = 'flag'` okuyan her adlı sorgu ya anti-join taşır ya
   kapalı bir istisna listesindedir (geçmiş görünümü).
7. **Toplu iptal: kapsam dışı ya da yok → bütün parti aynı 404** (FD-8; M17-22 emsali — tablo satırının iki seçeneğinden ikincisi).
   Gerekçe: partide *"failed"* sınıfı bir id'nin var olduğunu ama kapsam dışında olduğunu ayırt etmeye yarardı. Var olan ve kapsam
   içindeki satırlar için satır başına sonuç: `voided` · `failed: week locked` (M17-31) · `failed: already voided` · `failed: not
   voidable` (holding, `reject`/`ignored`/practice) · `failed: own record`. Kısmi başarı tek işlemdedir (HR-REF §4.2.3): her satırın
   ret sınıfı INSERT'ten önce okunur, yalnız geçenler yazılır; kemer yine de reddederse (yarış) bütün işlem geri alınır ve 409 *"Some
   records changed while you were voiding them. Nothing was voided."* döner. Parti tavanı `leave.MaxBatch` (100); yinelenen id 400.
8. **Uçlar.** Tek POST rotası (`…/voids`, kapsamlı sınıf, `mountWriting`'in ana grubu — askıda reddedilir, ADR 0025); form alanı `id`
   (tekrarlı) ve `reason`. Tek id = tekil anlam (ret, hata cümlesiyle 409/404); birden çok id = parti sonucu. Faz D'de toplu iptalin
   arayüzü yoktur (kaynakta da yok — PAGES'ta yalnız tekil çöp kutusu); uç domain ve handler testleriyle kanıtlanır, Faz F'nin
   `/v1`'i aynı domain fonksiyonunu çağırır.
9. **Anahtar kapalıyken** (FD-1) rota 404 döner ve domain `ErrNotAvailable` ile reddeder; bugünkü hiçbir okuyucunun çıktısı değişmez
   (iptal satırı doğamaz).
10. **Geçmiş görünümü.** İptal Transactions bölümünün fişinde (`docketFragmentPath`'in fişi) kaydın altında tek satırdır: *"Voided by
    {ad} · {yerel saat} — {gerekçe}"*; yeni kaşe damgası **yoktur** (panel kaşeleri değişmez — CLAUDE.md §9), satır paletin `ink`
    ve `tomato` tonlarındadır. Gerekçe yalnız punch'ı görebilen okuyucuya basılır (fişin kendi kapsam kuralı). Gün modalının listesi
    iptal edilmiş satırı göstermez (M17-35'in sorgusu, FD-10).
11. **Eski okuyucular bu kartta değişmez.** Rapor, anomali, CSV ve `/v1/timesheets` iptali M17-32'nin tek yolundan öğrenir; o güne dek
    anahtar üretimde boştur (M17-37 açar). `/v1/punches` ve webhook akışı iptali Faz F'ye dek göstermez (ADR 0052, ADR 0028 notu;
    adlandırılmış). M17-22'nin izin kapısındaki *"günün punch'ı"* sayımı bu kartta anti-join alır (M17-22 devir notu).
12. **Bekleyen `flag`'i iptal etmek onun kararını vermektir.** İptal bekleyen satırı kuyruktan düşürür (seçim 6); sonucu bir reddin
    sonucudur. Bu yüzden bekleyen `flag` satırının iptali `ActPunchVoid`'e **ek olarak** satırın sınıfının karar eylemini ister:
    dokunuş `flag`'i için `ActTapFlagDecide`, manuel `flag` için `ActManualFlagDecide` (dört göz ve sahip istisnası dahil, M17-50 —
    `review`'ın kapısıyla aynı fonksiyon). Aksi hâlde manuel `flag`'e karar veremeyen şube, başkasının bekleyen manuel kaydını iptal ederek
    yetkisi olmayan bir ret verirdi (Ç2'nin dört gözü dolanılırdı). Ret cümlesi kararınkiyle aynıdır; toplu iptalde satır başına
    `failed: needs a decision` sınıfıdır (kapsam içindeki satır olduğu için varlık sızmaz). Onaylı ya da `ok` satırın iptali yalnız
    `ActPunchVoid` ister. Q76'nın sorusu (şubenin iptaline dört göz) bunun üstündedir ve onu değiştirmez.
13. **Dokunuş anının okuyucuları iptali görmez (adlandırılmış bedel).** Yön zinciri ve varlık okuyucuları — `GetLastOpenTransaction`
    (`db/queries/transactions.sql:16`), `tap.PredictDirection`, `presence.go`, Pass'in şeridi (`tape.go`) — iptal tablosunu okumaz:
    iptal edilmiş bir `in` dokunuş anında hâlâ açık sayılır ve sonraki dokunuş *"Clock out"* tahmin edilir. Çalışan *"Not right? …"* ile
    yönü değiştirebilir (ADR 0032 §B.3); kayıt yazılır, saat parity ile okunur. Tap yoluna dokunmak kullanıcının önceden onayını ister
    (CLAUDE.md §5, §9); Faz D değiştirmez, ADR 0053 §3.3'te yazılıdır. Düzeltmesi ayrı kart **M17-52**'dir (kullanıcının onayına bağlı).

**Kapsam.** Migration (tablo, tetikleyiciler, `tappa_check_transaction_review`'ın yeni tanımı); `db/queries/voids.sql` (yeni);
`internal/domain/void/` (yeni paket: `Void`, `VoidMany`, sınır ayrıştırıcısı, kemer eşlemesi); `review` ve `claim` yollarına
`'punch-decision:'` anahtarı ve iptal okuması; bekleyen kuyruk sorgularının anti-join'i; panel ucu; fişte geçmiş satırı; yayın
anahtarı fonksiyonu (`internal/config` + enjekte edilen tek fonksiyon); ADR 0052'ye *"M17-29 uygulama notu"*.

**Dokunulan dosyalar ve tablolar.** `db/migrations/` (yeni), `db/queries/voids.sql`, `db/queries/reviews.sql`,
`db/queries/punchclaims.sql`, `db/queries/leave.sql` (anti-join), `internal/store/` (üretim), `internal/domain/void/`,
`internal/domain/review/review.go`, `internal/domain/claim/decide.go`, `internal/handler/` (yeni uç + `scope.go` envanteri),
`web/templates/components/` (fiş satırı), `internal/db/privcatalog_test.go`, `internal/db/appendonly_truncate_test.go`,
`scripts/pg-restore-verify.sh`, `scripts/redline-check.sh`, `cmd/tappa/storekeyshape_test.go`; tablo `transaction_voids` (yeni),
`transactions` ve `transaction_reviews` (okunur, dokunulmaz).

**Kabul kriterleri.**

- Tablo §6'nın beşlisiyle doğar; filtresiz RLS testi A'nın bağlantısının B'nin iptalini görmediğini ölçer; katalog matrisi
  `INSERT`'in sütun listesini (`created_at` yok) ve UPDATE/DELETE yokluğunu ölçer (`TestPrivCatalog_TheWholeCatalogueIsTheAllowlist`).
- Kayıt başına ikinci iptal `UNIQUE` ile reddedilir ve domain bunu `already voided` olarak adlandırır; satır sayısı 1 kalır.
- Gerekçe: sınırda kırpılır (M17-29 incelemesi, seçenek (a), 2026-12-22; domain'in `checkReason`'ı bekçi kalır: kırpılmamış
  gerekçe domain'de `ErrInvalid`); kırpıldıktan sonra boş, NUL içeren, geçersiz UTF-8 ve 501 karakter sınırda 400'dür; hiçbiri CHECK'e ulaşmaz
  (CHECK'in `Detail`'i satırı taşırdı); hata metni girdiyi yankılamaz.
- Holding satırı Go'da ve tetikleyicide reddedilir (tetikleyici testi owner bağlantısıyla doğrudan INSERT dener); kapsam dışı eş mekân
  satırı 404'tür.
- Öz-iptal: bağlı şube ve merkez yöneticisi kendi kaydını iptal edemez (alan kapısı ve tetikleyici; `TestReviewDB_ALinkedManagerDecidesNoRecordOfTheirOwn`'un
  iptal karşılığı yeni test); bağlı sahip iptal eder ve satırın `audit_log`'u `self_decided` taşır.
- Bekleyen bir `flag` iptal edilince kuyruk sayısı bir azalır ve kayıt kuyruk listesinden düşer; iptal edilmiş satıra inceleme kararı
  (Go ve owner bağlantısıyla doğrudan INSERT) reddedilir; çapası iptal edilmiş talebin onayı reddedilir, reddi yazılır.
- Eşzamanlılık: aynı kayda aynı anda bir onay ve bir iptal **seri** olur (`'punch-decision:'` anahtarı; `-race`; N tekrarlı): iptal
  önce gelirse onay `ErrVoided`/`ErrAnchorVoided` ile reddedilir; onay önce gelirse onaylı kaydın iptali seçim 12 gereği meşrudur ve ikisi
  de yazılır. *"Tam olarak biri yazılır"* değildir (M17-29 güvenlik incelemesi, 2026-12-22).
- Karar yetkisi (seçim 12): şube yöneticisi başkasının bekleyen manuel `flag`'ini iptal edemez (kararla aynı ret, satır yazılmaz);
  merkez edebilir; bekleyen dokunuş `flag`'ini `ActTapFlagDecide`'ı olan şube iptal eder; onaylı satırın iptali yalnız `ActPunchVoid`
  ister. Bir tablo testi her rol × satır sınıfı × verdict için iptal kapısı ile karar kapısının aynı cevabı verdiğini ölçer (yeni test).
- Toplu: kapsam dışı ya da başka tenant'ın id'si partide → bütün parti 404, hiçbir satır yazılmaz, cevap gövdesi ve süresi *"yok"*la
  aynı sınıftadır; karışık parti (geçerli + zaten iptal + holding + öz) → satır başına doğru sınıf, yalnız geçerliler yazılır.
- **Bedel testi (ADR 0052 Ç3):** 08:00 / 12:00 / 12:30 / 17:00'da 12:00 ve 12:30 iptal → M17-27'nin motoru 510 dk'dan 540 dk'ya;
  08:00 / 12:00 / 13:00'da 12:00 iptal → 4 sa + açık çiftten 5 sa'e. Test bu kartın kendi okumasıyla kurulur: fikstürün satırları ve
  `voids.sql`'in iptal kümesi (bu kartta doğar) okunur, iptal edilenler düşülür ve kalan M17-27'nin saf motoruna verilir. M17-32'nin
  sayılabilir küme okuyucusu bu kartta yoktur; aynı vaka M17-32'nin kabulünde o okuyucudan uçtan uca yinelenir.
- Log ve `audit_log` `detail`'i yalnız iptal ve kayıt kimliklerini taşır; gerekçe hiçbir log satırında yoktur (log yakalama testi,
  gerekçede bir işaret dizgisi arar).
- Anahtar kapalı işletmede rota 404, domain reddi; holding'siz panellerin altını bayt bayt aynı
  (`TestHoldinglessViews_AreByteIdenticalToTheGolden`, `TestHoldinglessPanels_AreByteIdenticalToTheGolden`).
- Yeni rota envanterde kapsamlı sınıfta ve askı yürüyüşünde (`TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk`).
- Fişin geçmiş satırı: gerekçe şablon kaçışıyla basılır (`<script>` içeren gerekçe metin olarak), punch'ı göremeyen okuyucuya fiş zaten
  çizilmez.
- CLAUDE.md önerisi commit gövdesinde (Q96 usulü): §5 *"Manuel kayıt"* paragrafına iptal cümlesi; §7 *"Asla loglanmaz"*a iptal
  gerekçesi; §3'e `internal/domain/void/`.

**D testleri.** —

**Tuzaklar.**

- `created_at`'i uygulama yazarsa iptalin zamanı istemci beyanı olur; sütun `INSERT` yetkisinin dışındadır.
- `UNIQUE (transaction_id)` tek başına başka tenant'ın id'siyle çakışmayı 23505 olarak sızdırabilir; anahtar `(tenant_id,
  transaction_id)`'dir ve FK zaten tenant'ı taşır.
- Holding satırının reddini kapsam kontrolünden önce yapmak kapsam dışı bir eş mekân satırının varlığını söyler.
- İptal edilmiş satırın incelemesi önceden yazılmışsa (onaylı `flag` sonra iptal) inceleme satırı kalır; sayılabilir küme iptali önce
  okur (FD-10) — okuyucular `transaction_reviews`'a bakıp *"onaylı"* demeden önce iptali sorar.
- `'punch-decision:'` anahtarını inceleme yoluna eklemek bugünkü review akışına bir ifade ekler; review sayfası holding'siz golden'ı
  çıktıyı değil yolu değiştirdiği için yeşil kalmalıdır.
- Faz F'ye dek dış sistem iptali görmez: dış entegrasyona giden `/v1` akışında iptal edilmiş kayıt durur. Bu ADR 0052'nin adlandırdığı bedeldir;
  duyuru metni M17-37'nindir.

**Kapsam dışı.** İptalin geri alınması (yoktur; düzeltme yeni manuel kayıttır); holding satırının iptali (ADR 0027 değişikliği ister);
gün modalındaki çöp kutusu düğmesi (M17-35); eski okuyucuların iptali sayması (M17-32); `/v1` iptal ucu ve akışa yansıma (Faz F);
Q76 (b)'nin öneri akışı (seçilirse kart yeniden açılır).

## M17-30 — Gün modalında manuel kayıt, onay ve ret arayüzü

- **Bağımlılık:** M17-35 (gün modalının çerçevesi, punch listesi, satırların denetim yuvaları), M17-31 (kilit durumu ve
  `worklock.Hold`), M17-28 (iş gününün başlangıç saati, iki uç), M17-50 (manuel verdict kuralı ve
  `Entry.HoldForReview` — *"today no form posts it"*, `manual.go:421-424`). ADR 0053 kabul edilmiş olmalı.
- **Kırmızı çizgi:** §4.6 (onay yetkisi olmayanın satırı `flag` yazılır, sessiz onay yok), §4.5 (lokasyon yalnız kapsam içinden),
  §7 (inceleme notu ve iptal gerekçesi loglanmaz), §9 (palet; tap ekranına dokunulmaz).
- **Araç:** `tappa-brand` · **Mercek: iki**
- **Commit:** `feat(workhours): enter, approve and reject records in the day modal`

**Amaç.** Gün modalının kayıt yazan ve karar veren denetimlerini kurmak: manuel kayıt diyaloğu (PAGES §B.9), bekleyen kaydın onayı ve
reddi, önerilen girişin *Accept*'i (PAGES §B.8.7, §B.8.8, §B.14/5, §B.14/6). İptal ve önerinin hesabı M17-35'tedir. **Kural bu kartta
değildir:** verdict M17-50'nin, kilit M17-31'in; bu kart yalnız onları çağıran arayüzü ve iki yeni yazma rotasını taşır.

**Kart seçimleri.**

1. **M17-35 ile sınır (Faz D *Liste düzeltmesi* 8).** M17-35 çerçeveyi, listeyi, iptali (çöp kutusu), önerilen girişin hesabını ve
   `role="status"` satırını, diyalog değişimini ve `+ Add manual` yuvasını kurar. Bu kart yuvaları doldurur: manuel diyalog, onay/ret
   düğmeleri ve önerinin *Accept*'i. Öneri satırı yalnız ekleme yetkisi olana çizilir (M17-35 kabul kriteri 13); *Accept* gelene dek
   satır bilgi taşır, yazma taşımaz. **Düzeltme (2026-12-22, M17-35 son kapısı):** gün modalı ↔ manuel diyalog değişimi (PAGES §B.9,
   üst üste değil) bu kartta; M17-35 yuvayı bağlantı olarak bıraktı (`web/templates/components/workday.templ:77-79`).
2. **Diyalog tek adımlıdır.** Transactions bölümünün iki adımlı formu (`manualEntryHref` → `manualRecordHref`) **değişmez** ve eş
   mekân kaydının tek yolu olarak kalır. Diyalog yeni bir kapsamlı POST rotasıdır (Work Hours'un kökü altında, M17-34), aynı
   `manual.Recorder.Record`'u çağırır; aynı dakikada aynı yazarın ikinci beyanı domain'in bugünkü cevabını alır.
3. **Lokasyon formdan ve yalnız kapsam içinden.** Varsayılan: gridin biriminin lokasyonu, elsewhere modunda o satırın lokasyonu.
   Merkez işletmenin bütün aktif lokasyonlarından seçer; şube yöneticisi kapsamındakilerden (tek lokasyonsa salt okur kutu — PAGES
   §B.9'un şube davranışı). Seçim yazmanın içinde yeniden denetlenir (`PunchTargetAt`, `ActManualPunchAdd`); kapsam dışı lokasyon
   var olmayan lokasyonla aynı 404. Yeni sorgu (`InsertManualTransactionAtVenue`): lokasyon parametreden, tenant içinde ve aktif;
   departman tap yolunun başka şubedeki dokunuşta yazdığı kuralla (yapıcı ölçer, aynısını uygular — çift tutarsız yazılmaz). Bugünkü
   `InsertManualTransaction`'ın profil kuralı (`transactions.sql:550-613`) eski form için aynen kalır. **Eş mekân diyalogda yoktur**
   (FD-19'un elsewhere kutusu eş mekânı adlandırsa da): eş mekân kaydı Transactions formunda, bugünkü kapısıyla.
4. **Onay yetkisine göre iki görünüm (PAGES §B.14/5).** Onay yetkisi olan (sahip, `all` kipli yönetici — `ActManualPunchAdd`'in
   `ManualOK`'u) düğmeyi *"Save"* görür; altında işaretsiz bir kutu *"Send it for review instead"* (`HoldForReview`). Yetkisi olmayan
   (şube) *"Save for review"* görür, kutu çizilmez ve bilgi kutusu *"A manual entry counts once someone with approval rights approves
   it."* (kendi metnimiz) der. Görünüm `manual.Recorder.Preview`'un verdict'inden okunur; düğme metni ile yazılan verdict aynı fonksiyondan gelir.
   Bağlı yöneticinin kendi satırı için (M17-50: `flag`) yetkili de *"Save for review"* görür.
5. **Saat ve gece ipucu.** Tip iki düğmeli (varsayılan *Check In*), saat `HH:MM` 24 sa, varsayılan `09:00`, **işletme diliminde
   duvar saati** (PAGES §B.14/9). Saat, günün başlangıç saatinden (M17-28'in çözücüsü, modalın *"Day starts at"*ının değeri) küçükse
   kayıt ertesi takvim gününe yazılır ve etiketin yanında *"→ 3 Nov"* belirir (polite live region; ekran okuyucu metni tam tarih).
   Sunucu ipucuna güvenmez: anı (iş günü, duvar saati, dilim) kendisi kurar ve M17-28'in çözücüsüyle **geri okur**; an o iş gününe
   düşmüyorsa (başlangıç saati iki gün arasında değişmiş) 422 *"That time doesn't fall in this work day."* Var olmayan duvar saati
   (DST boşluğu) 400'dür; çift anlamlı saat (geri alma) eski formun çevirisiyle aynı seçimi yapar — aynı fonksiyon.
6. **Kilit iş gününün haftasından.** Kaydın haftası okuma anı iş günündendir (FD-7): `Mon 03:00` çıkışı, başlangıç 05:00 iken Pazar'ın
   iş günüdür ve **önceki** haftanın kilidine bakar. Kilit birimi kişinin o Pazartesi'deki ev birimidir (elsewhere satırında da). Kilitli
   haftada `+ Add manual`, onay, ret ve *Accept* çizilmez (PAGES §B.8.7 *"hidden when locked"*; çöp kutusu M17-35'in kuralıyla); M17-25'in QuickLeave'i
   `Locked` alanını taşır; bekleyen ya da onaylı gerçek kaydın *"Remove"*'u ve `Confirm` devre dışı çizilir, planlı kaydın *"Remove"*'u
   açık kalır (M17-25 devir notunun 2026-12-22 düzeltmesi; FD-6; M17-35 seçim 6). Sunucu yine reddeder (yarış): *"This week is locked.
   Unlock it in Work Hours first."* (merkez) / *"This week is locked. Ask head office to unlock it."* (şube).
7. **Onay ve ret.** Yalnız bekleyen satırda. Dokunuş `flag`'i `ActTapFlagDecide`, manuel `flag` `ActManualFlagDecide` ile; görünürlük
   yazmanın kapısıyla **tek tanımdan** sorulur: `review.(*Reviewer).Decidable` (`internal/domain/review/review.go`) — yazmanın
   kendisinin kuru koşusu (`decide(…, ask=true)`, aynı işlemde kapı + kilit + karar satırı okuması, sonra geri alma); matris + dört göz +
   sahip istisnası `otherApprover` + kilit tek yerden. Matris bayrağı handler'ın `mayDecideManual`'ıdır (`internal/handler/review.go:532`),
   kayıt başına kapı sorusu `review.Check`'tir; modal başına bir çağrı, kimlikler toplu. (Kartın ilk metni `review.MayDecide` diyordu;
   öyle bir fonksiyon yoktur, 2026-12-22 düzeltmesi.) Kendi manuel kaydında onay düğmesi çizilmez; sahip başka onaylayıcı yoksa çizilir ve karar
   `self_reviewed_own_entry` taşır. *✓ Approve* tek tık; *✕ Reject* yerinde isteğe bağlı bir not alanı açar (PAGES §B.14/6) ve
   *Reject* | *Cancel*. Not `transaction_reviews.note`'tur (FD-9), bugünkü `reviewNote`'un sınırı ve kırpma cümlesiyle; loglanmaz,
   `audit_log` `detail`'ine girmez. İkisi bir aradayken diğeri devre dışı. Yeni rota `review.Reviewer.Record`'u çağırır; review
   sayfasının rotası ve çıktısı değişmez.
8. **İptal bu kartta değildir.** Çöp kutusu, zorunlu gerekçe ve onay kipi M17-35'in seçim 11'idir; bu kart yalnız iki onay kipinin
   (ret notu ve iptal gerekçesi) aynı anda açık olmamasını sağlar: biri açıkken öteki devre dışı.
9. **Önerilen girişin Accept'i (PAGES §B.8.8).** Aday M17-35'in saf fonksiyonundandır (SC-01…07). *Accept* diyaloğun yolundan geçer
   (yetkiliye `ok`, şubeye `flag`); lokasyon çıkışın lokasyonu, yoksa modalın birimi; kapsam dışı lokasyon önerilmez ve postalanırsa 404.
10. **Yenileme.** Her başarılı yazma bir HTMX olayı (`HX-Trigger: workhours:changed`) döner; liste, grid satırı, izin listeleri ve
    kullanım sayaçları onu dinler (M17-34/M17-35). **Düzeltme (2026-12-22, üçüncü göz N1, ölçüldü):** bugün olayın dinleyicisi
    yoktur; yenileme cevabın gövdesinden (modal), grid satırının ve gridin footer'ının (*Day total*, `work-hours-foot`) OOB
    şablonlarından gelir — her modal yazması (iptal dahil) üçünü birlikte taşır (`d7fde199`,
    `TestWorkDayManual_EveryModalWriteRefreshesTheFooter`). Olay, ileride dinleyecek bileşenler için yayınlanır; başarısız yazma onu taşımaz. Modal açık kalır; toplam, kilit bayrağı ve inceleme uyarıları yenilenen satırdan.
    Hata: listenin altında tek kırmızı satır (`role="alert"`), sonraki eylemde temizlenir; metinler kapalı bir cümle kümesidir —
    sunucu iç hatası asla yankılanmaz (kaynağın *"verbatim"*inden bilinçli sapma).
11. **Dar ekran.** Şubenin telefonunda diyalog alt sayfa, düğmeler tam genişlik ve alt alta, saat alanı 16 px (iOS yakınlaştırmaz).

**Kapsam.** İki yeni POST rotası (manuel kayıt; onay/ret); diyalog ve denetim şablonları; önerinin *Accept*'i;
`InsertManualTransactionAtVenue`; `review.(*Reviewer).Decidable`; anın geri okunması.

**Dokunulan dosyalar ve tablolar.** `internal/handler/` (Work Hours modal uçları, `scope.go`), `web/templates/pages/` ve
`components/` (diyalog, satır denetimleri), `internal/domain/manual/` (yeni giriş: lokasyonlu kayıt), `internal/domain/review/`
(`Decidable`), `db/queries/transactions.sql`, `internal/store/` (üretim),
`cmd/tappa/storekeyshape_test.go`; tablolar `transactions`, `transaction_reviews` (yazılır, mevcut yazarlardan).

**Domain parçaları (teslim, 2026-12-22 — arayüzden önce, `m17-30-work`).** Arayüz M17-35'in modalına ve M17-34'ün gridine bağlıdır;
domain yarısı onlardan bağımsız teslim edildi:

- `review.(*Reviewer).Decidable` — seçim 7'nin tek tanımı (yukarıda); `TestReviewDB_TheQuestionIsTheDecisionsAnswer`.
- `manual.(*Recorder).Preview` M17-50'den hazırdır (seçim 4): bağlı yöneticinin kendi satırı `Writer.OwnRecord` ile `flag`.
  Kabul 2'nin tablosu `TestManualAtVenueDB_PreviewForetellsTheWrittenVerdict`.
- Seçim 3: `Entry.AtVenue` + `InsertManualTransactionAtVenue` (lokasyon parametreden, tenant içinde ve `active`; departman kişinin —
  ölçüldü: dokunuş yolu başka şubedeki dokunuşta da `emp.DepartmentID` yazar, `internal/domain/checkin/checkin.go`). Şube
  yöneticisinin kapsamı dışındaki lokasyon, var olmayan, başka işletmenin ve pasif lokasyon aynı `manual.ErrVenue` (aynı metin, satır ve
  audit yok); lokasyon sorusu kişiyi bilmeyi gerektirmediği için kişinin birim yarısından önce sorulur. Eski formun profil kuralı değişmez.
  `TestManualAtVenueDB_TheChosenVenueIsTheRecords`.
- Seçim 5: `manual.WorkDayInstant` (saf) ve `(*Recorder).WorkDayInstant` (M17-28'in okuyucusu `dayread.Read` + `Facts.CutoffOf`):
  başlangıçtan küçük saat ertesi takvim günü, an `workweek.BusinessDayAt` ile geri okunur — başka güne düşerse `ErrNotInWorkDay` (422),
  DST boşluğu `ErrNoSuchWallClock` (400), çözülemeyen başlangıç `ErrWorkDayUnresolved`. Duvar saati çevirisi tek fonksiyondur
  (`manual.WallClock`, `time.ParseInLocation`): eski form da onu çağırır, geri almadaki çift anlamlı saat iki yolda aynı ana düşer.
  `Entry.WorkDay` doluyken yazma anı kişinin kilidi altında **yeniden** okur (başlangıç arada değişirse `ErrNotInWorkDay`, satır yok).
  `TestWorkDayInstant_TheCardsCases`, `TestWallClock_SaysWhetherTheWallClockExists`, `TestManualAtVenueDB_TheInstantIsReadBackIntoTheWorkDay`.
- Kabul 2'nin tablosu altı satırdır (rol × kip × bağ: sahip, merkez yönetici, şube yöneticisi; her biri düz kişiyle ve kendi bağlı
  kişisiyle) × kutu kapalı/açık; Preview = Record = beklenen, ikisi reddederse aynı hata, koşu `ok`'u ve `flag`'i birlikte görür. Bağlı
  **sahibin** kendi kaydı `ok`'tur ve `self_decided` damgalıdır (ADR 0037 §4, `VerdictFor`); `flag` yalnız bağlı **yöneticinin** kendi
  kaydıdır (kabul 1).
- **Arayüzle birlikte açık kalan kabul maddeleri** (kart `done` **değildir**; domain yarısı teslim, kart arayüzle kapanır): rotalar ve
  FD-1'in 404'ü; askı yürüyüşü (askıda yazmaların reddi); kilitli haftada hiçbir denetimin çizilmemesi; ret notunun log ve audit
  taramaları; önerilen girişin *Accept*'i; `tappa-brand` denetimi; CLAUDE.md §7 önerisi (Q96 usulü).
- **Arayüz yarısı (2026-12-22, `m17-30-ui`; son kapı onayı bekleniyor — kart onaya dek `done` değildir).** Açık maddelerin bağları:
  rotalar ve FD-1 → `TestWorkDayManual_FD1OffIsA404AndNoWrite`, `TestWorkDayManual_TheRoutesAreInTheInventory`; askı →
  `TestWorkDayManual_TheWritesStopWhileSuspended` ve `TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk`; kilitli hafta →
  `TestWorkDayManual_ALockedWeekDrawsNoWriteAndRefusesIt`, `TestWorkDayManualDB_TheLockedWeeksMondayNight`; ret notu →
  `TestWorkDayManual_TheRejectNoteIsNeverLogged`, `TestWorkDayManualDB_TheRejectNoteIsKeptAndNeverLeaks`; *Accept* →
  `TestWorkDayManualDB_AcceptTheNightShift`; düğme metni = verdict → `TestWorkDayManualDB_TheButtonSaysTheVerdictTheDialogWrites`;
  lokasyon → `TestWorkDayManualDB_AVenueOutOfReachIsOne404AndNoRow` (yalnız **aktif** lokasyon sunulur:
  `ListActiveVenuesAmong`, `TestWorkDayManual_OnlyActiveVenuesAreOffered`); `Decidable` = yazma kapısı →
  `TestWorkDayManualDB_TheDrawnDecisionIsTheWrittenOne`; diyalog değişimi (seçim 1) →
  `TestWorkDayManual_TheDialogReplacesTheModalAndComesBack`. Modalın soruları (`void.Voidable`, `review.Decidable`) birim anahtarı
  almaz (`worklock.Peek`; M17-35 son kapısının güvenlik LOW'u; `TestWeekLockDB_TheQuestionWaitsOnNoLocker`,
  `TestLockOrder_PeekIsOnlyAQuestionsHolder`). §7 önerisi `71515316`'nın gövdesindedir. İlk mercek turunun düzeltmeleri:
  *Accept* yalnız önerinin kendi anını yazar — gün başlangıcından önce başlayan planlı dilimde *Accept* çizilmez, sahte POST 409
  ile satır ve audit yazmaz (`TestWorkDayManualDB_AcceptNeverMovesTheSuggestion`); diyalog kaydının kapsamı iş gününün haftasından
  okunur (`TestWorkDayManualDB_TheScopeReadsTheWorkDaysWeek`); her modal yazması gridin footer'ını da tazeler (seçim 10).
  Son kapı sonrası: öneri yalnız iş gününün penceresindeki dilimden doğar — başlangıcı H(D)'den önce ya da H(D+1)'de/sonra olan
  dilim önerilmez, yani kabul edilemeyen öneri hiç gösterilmez (`workhours.SuggestCheckIns`'in `length`'i;
  `TestSuggestCheckIns_OnlyTheWorkDaysWindow`, `TestSuggestions_StayInsideTheWorkDaysWindow`); `workDayAcceptable` derin savunma
  olarak kalır. Kabul 11: `tappa-brand` → `TestBrand_NoOffPaletteColourInAnySource`,
  `TestPanelScreens_TouchTargetClassesReserve44px`; odak sırası diyalog değişimi testinin odak kancalarıyla
  (`TestWorkDayManual_TheDialogReplacesTheModalAndComesBack`).

**Kabul kriterleri.**

- Merkez varsayılanla kaydeder → satır `ok`; kutuyu işaretler → `flag`; şube → `flag` ve bilgi kutusu; bağlı yöneticinin kendi satırı
  → `flag` (`TestManualVerdictDB_HeadOfficeWritesOkTheRestWaits` aynı kalır; diyalog yolu için eşi yeni test).
- Düğme metni ile yazılan verdict her rol × kip × bağ kombinasyonunda aynıdır (tablo testi Preview ile Record'u karşılaştırır).
- Şube yöneticisinin kapsamı dışındaki lokasyonu postalaması → 404, satır yok; başka tenant'ın lokasyonu → aynı 404; pasif lokasyon
  → 404.
- Gece ipucu: başlangıç 05:00, iş günü Pzt 2 Kas, saat 02:30 → an Sal 3 Kas 02:30 yerel, iş günü Pzt; başlangıç saatinin iki gün
  arasında değiştiği vakada 422; DST boşluğunda 400.
- Kilit: Pzt 03:00 çıkışı (başlangıç 05:00) önceki hafta kilitliyken reddedilir, Pzt 06:00 girişi aynı durumda yazılır; kilitli
  haftada denetimler çizilmez ve doğrudan POST reddedilir.
- Onay/ret görünürlüğü `Decidable` ile yazmanın kapısı arasında fark yok (her satır sınıfı için tablo testi); kendi kaydında onay
  çizilmez; tek sahip kendi kaydını onaylar ve damga yazılır.
- Ret notu kaydın geçmişinde görünür, log yakalama testinde yoktur; `audit_log` `detail`'i notu taşımaz.
- Önerinin *Accept*'i: 18:00–02:00 dilimi ve 01:30 çıkışında yazılan an iş gününe düşer; yetkiliye `ok`, şubeye `flag`; kapsam dışı
  lokasyonun postalanması 404 ve satır yok.
- Anahtar kapalı işletmede iki yeni POST rotası 404 döner ve hiçbir satır yazmaz (FD-1; rotalar anahtarı soranların kapalı listesindedir,
  M17-32 seçim 1).
- Rotalar kapsamlı sınıfta, askı yürüyüşünde (`TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk`); Transactions bölümünün
  formu ve review sayfası bayt bayt aynı (`TestHoldinglessViews_AreByteIdenticalToTheGolden`).
- `tappa-brand`: denetimler paletin içinde (onay `tappa-green`, iptal onayı `tomato`, ret çerçeveli), hedef boyutları ve odak sırası;
  rozetler kelime taşır (renk tek başına anlam taşımaz).
- CLAUDE.md önerisi (Q96): §7'ye inceleme notu (ret gerekçesi) *"asla loglanmaz"* listesine.

**D testleri.** —

**Tuzaklar.**

- `MaxBackdate` (90 gün, `manual.go:218`) kalır; modal 90 günden eski bir güne açılabilir (grid geçmişe gider) — o günde
  `+ Add manual` çizilmez, sunucu `ErrTooOld`'u *"That's more than 90 days ago."* der.
- İş günü yanıltır: diyaloğun tarihi takvim günü değil iş günüdür; anı takvim gününden kurmak gece kaydını bir gün kaydırır.
- Görünürlük ile yazma ayrı tanımdan okunursa *"ölü düğme"* ya da gizli yetki doğar — tek tanım şarttır.
- Modal satırı elsewhere modundayken kilit modalın biriminin değil **kişinin ev biriminin**dir.
- HTMX olayı bir yazma başarısız olduğunda tetiklenmez; aksi hâlde liste yanlış durumla yenilenir.
- Not alanının kırpılması sessiz olmamalı: bugünkü kırpma cümlesi modalda da basılır.

**Kapsam dışı.** Verdict kuralları (M17-50), iptal domain'i (M17-29) ve arayüzü (M17-35), kilit (M17-31), modal çerçevesi, listenin
okuması ve önerinin hesabı (M17-35),
talep kartı (M17-33), eş mekân manuel kaydı (Transactions formu, değişmez), toplu onay/ret ve toplu iptalin arayüzü.

## M17-31 — Hafta kilidi, anlık görüntü, kilit öncesi liste, birim advisory kilidi ve kilit envanteri

- **Bağımlılık:** M17-32 (görüntü tek hesap yolunun sonucunu dondurur — FD-21), M17-27 (motor), M17-28 (okuma anı iş günü; iş günü
  yazarları ve tabloları), M17-29 (iptal tablosu ve kemeri), M17-22 (izin yazarları), M17-08 (`UnitsOn`, `Staff.Move`/`Add`),
  M17-10 (`workhours.unit` tercihi), ADR 0053 (*Kabul edilmiş* olmalı). Q98 cevaplandı: (a) (koordinatör, kullanıcının yetkisiyle, 2026-12-22; seçim 4). D testi SDH-10.
  M17-33 ile paralel koşar; `internal/domain/claim/decide.go`'daki değişikliği (`Hold`, kanca) M17-33'ten **önce** birleşir (*Liste
  düzeltmesi* 7).
- **Birleştirme sırası (kart düzeltmesi, 2026-12-22, koordinatör):** M17-31 M17-28'den **sonra** birleşir — `CutoffCheck`'in DB yarısı M17-28'in üç iş günü tablosuna kemer koyar. Migration'lar **00161** (`lock_a_units_week`) ve **00162** (`hold_a_manual_record_to_its_week`), M17-28'in 00160'ından sonra; FD-18'in yeniden ölçümü birleştirme anında yapılır.
- **Kırmızı çizgi:** §4.6 (kilitli haftaya gelen dokunuş yazılır; tap hiçbir birim kilidini beklemez), §4.3 (kilit ve görüntü
  append-only; açma silmez), §4.5, §4.4 (tap'in kilit envanteri değişmez).
- **Araç:** `tappa-db-migrator`, `tappa-security-auditor` · **Mercek: iki**
- **Commit:** `feat(workhours): lock a unit's week with a snapshot, behind a unit advisory lock`

**M17-32'den devir (2026-12-22, üçüncü göz B1).** Anlık görüntünün dakikaları tek yoldan gelir: `ledger.ParityDays(punches []ledger.ParityPunch, cutoffs map[uuid.UUID]workweek.CutoffOf, rng workweek.Range, zone *time.Location, leave func(uuid.UUID, workweek.Date) bool) (map[uuid.UUID]parity.Result, error)`, sınıf
`ledger.CountableClass(verdict, review)` (FD-10), anahtar sorusu `(*ledger.Reader).UsesParity(tenantID)`. `parity.Compute`'u doğrudan
çağırmaz; anahtarı soran yeni okuyucu `TestParityKey_OnlyTheClosedListAsks`'in kapalı listesine kendi commit'inde bir satır ekler.

**Amaç.** Kaynağın hafta kilidini (HR-REF §4.1.4, §4.4.4, §4.7/13; PAGES §B.6, §B.14/1–2) ADR 0052 Ç5 ve ADR 0053 §2 içinde kurmak:
birim × ISO hafta kilidi bir olaydır; kilit anında rakamlar dondurulur; kilitten sonra gelen kayıt sayılır ve söylenir; kilidi
durduran her yazma kilitle **phantom'suz** sıralanır ve tap bu sıralamanın hiçbir halkasını beklemez.

**Kart seçimleri.**

1. **Paket `internal/domain/worklock/`** (yeni): `Lock`, `Unlock`, `State`, `PreLock` (kilit öncesi liste), `Hold` (yazarların birim
   anahtarı + bildirim), `LateCount`. Kilitlemek ve açmak `ActWeekLock` (yalnız merkez), anahtar kapalıyken `ErrNotAvailable` (FD-1).
   Satır kümesi ve punch'ın birimi bu kartta doğan **`internal/domain/workhours/`** paketindedir (`rows.go`; seçim 4) — M17-34, M17-35 ve
   M17-36 aynı pakete ekler.
2. **Olay tablosu `work_week_locks`** (FD-2): `id`, `tenant_id`, `location_id`, `department_id` (NULL — M17-08'in çifti),
   `week_start date` (Pazartesi CHECK'i), `action` (`lock`|`unlock` CHECK), `actor_id NOT NULL` + `(actor_id, tenant_id) →
   admin_users`, `created_at DEFAULT clock_timestamp()`, `tx_id xid8 DEFAULT pg_current_xact_id()` (çocuk kemeri için). Durum =
   `(tenant, birim, hafta)`'nın en yeni olayı (`created_at DESC, id DESC`); aynı birimin iki olayı eşzamanlı yazılamaz (özel anahtar),
   bu yüzden sıra kesindir. İdempotent: kilitli haftayı kilitlemek, açık haftayı açmak satır yazmaz, 200 + *"Already locked."*. Her
   hafta kilitlenebilir, gelecek dahil. Birim çifti `departments`'tan doğrulanır (yazarın sorgusunda — M17-08 (b)).
3. **Görüntü iki çocuk tablosu** (FD-3), yalnız sayı: `work_week_lock_days` (`tenant_id`, `lock_id`, `employee_id`, `work_date`,
   `unit_minutes`, `elsewhere_minutes`) ve `work_week_lock_people` (`tenant_id`, `lock_id`, `employee_id`, `total_minutes`, `rows_seen`,
   `home bool`); `tenant_id` §6'nın beşlisi içindir ve `(lock_id, tenant_id) → work_week_locks` bileşik FK'sini taşır. Kredi veren izin
   günü sayısı Faz D görüntüsünde **yoktur** (Faz D'de kredi yok, Q92 (a)); M17-38 sütunu NULL'lanabilir ekler. Ad, kod, izin tipi, gerekçe **yoktur** → sağlık verisi ve K6 alanı taşımaz. Kemer: çocuk yalnız ebeveyni **bu
   işlemde** yazılmış bir `lock` olayına bağlanır (`tx_id = pg_current_xact_id()`) — görüntüye sonradan satır eklenemez. Çocukların
   `employee_id`'si **FK'siz**dir: FK `employees` üzerinde `FOR KEY SHARE` alırdı; bir `FOR UPDATE` yazarı (ör. `LockEmployeeForAPI`)
   onu beklerken o satıra gelen dokunuş da arkasında sıraya girerdi (aşağıda envanter). Bütünlük kilit işleminin kendi okumasıdır
   (`transaction_reviews.reviewer_id`'nin FK'siz emsali). Faz E (M17-38, M17-39) kredi, planlı ve Fixed/Overtime sütunlarını
   NULL'lanabilir ekler.
4. **Satır kümesi ve punch'ın birimi tek fonksiyondur ve bu kartta doğar** (Q98 (a); *Liste düzeltmesi* 13). `workhours.Rows(unit,
   week)` ve onun kullandığı `workhours.UnitOf(punch)` grid'in (M17-34), dışa aktarımın (M17-36), görüntünün ve geç kayıt sayacının
   tek kaynağıdır; ikinci bir kopya yazılmaz.
   - **Punch'ın birimi:** punch U biriminindir ⇔ alanı (`coalesce(location_id, site_location_id)`, FD-19) U'nun lokasyonudur **ve**
     kişinin punch haftasının Pazartesi'sindeki ev birimi (`UnitsOn`, FD-7) U'dur. Kişinin o Pazartesi'deki ev birimi bu lokasyonda
     değilse (ya da kişi birimsizse) punch lokasyonun kendi birimine (`department_id` NULL) düşer. Punch'ın `department_id` damgası
     okunmaz (profilden gelir, M17-08 tuzağı). Bu yüzden ziyaretçi yalnız lokasyon düzeyindeki birimde vardır; bir departman biriminde
     ziyaretçi satırı olmaz.
   - **Satır kümesi:** U'nun Pazartesi itibarıyla ev kadrosu ∩ istihdam penceresi (M17-09) ∪ haftada U'ya düşen ham satırı olan kişiler
     (ziyaretçi, `home=false`). Ham küme FD-10'undur: `reject`, `ignored`, practice ve iptal edilmiş satır ne üyeliğe ne sayıma girer;
     bekleyen ve reddedilmiş `flag` girer.
   - Rakamlar M17-32'nin tek yolundan; punch satırları **tek ifadede** okunur ve `rows_seen` aynı ifadenin kişi başına ham satır sayısıdır
     (ev kişisi: haftanın bütün ham satırları, her alan — elsewhere dahil; ziyaretçi: U'ya düşen ham satırları).
5. **Geç kayıt sayacı (FD-4, ADR 0053 §2.3).** İlk taslağın *"`created_at` > kilit olayı"* ölçütü yarışlıdır: dokunuşun `created_at`'i
   işleminin **başlangıcı**dır (`now()`), kilidin okumasından önce başlayıp sonra commit eden dokunuş ne görüntüde ne sayaçta olurdu.
   Seçim: sayaç **kişi başına** toplanır — Σ max(0, canlı ham satır(p) − `rows_seen`(p)), görüntünün kişileri üzerinden, aynı kapsam
   (seçim 4) ve FD-10'un ham kümesiyle; görüntüde olmayan bir kişinin U'ya düşen bütün ham satırları geçtir. `transactions` değişmez,
   iptal satır silmez (iptal edilen satır ham kümeden düşer ama iptal kilitlidir) ve ev kişisinin haftasını değiştirebilecek her yazma
   kilitlidir; ev kişisi için fark tam olarak *"görüntüden sonra gelen satır"*dır. **Ziyaretçinin iki kenarı (adlandırılmış bedel):**
   ziyaretçinin satırı kendi (kilitsiz) ev biriminin iş günü yazmasıyla haftaya **girebilir** — sahte bir geç kayıt sayılır — ya da
   haftadan **çıkabilir** — kişi başına alt sınır bu yüzden vardır, ama aynı kişinin gerçek bir geç kaydını maskeleyebilir. Metin
   *"N records arrived after the lock"* (banner M17-34, dışa aktarım M17-36). Sayı satır adlandırmaz. `reject`/`ignored` satırlar ham
   kümede olmadığı için sayılmaz.
6. **Birim anahtarı ve bildirim (FD-5).** `worklock.Hold(ctx, tx, []UnitWeek)` işlemin **ilk ifadesidir**: birimleri `Unit.Key()`
   bayt sırasıyla tekilleştirir, tek ifadede her birim için
   `pg_advisory_xact_lock_shared(hashtextextended('hr-unit:' || tenant || ':' || location || ':' || coalesce(department::text, '-'), 0))`
   alır ve aynı ifadede `set_config('tappa.hr_unit_weeks', …, true)` ile kontrol ettiği birim-haftaları bildirir. Sonra kilit durumunu
   okur ve **kilitli birim-haftaların kümesini döndürür; reddetmez.** Reddi her yazar kendi ifşa adımında uygular (seçim 9): iptal
   kapsamdan, iptal edilemez sınıflardan ve öz-iptalden sonra (M17-29 seçim 3); toplu iptal satır başına `failed: week locked`, kalanlar
   yazılır; izin kişi adımından sonra. Kapsam dışı bir satır kilitli haftada da var olmayan satırla aynı 404'ü alır — kilit kişiyi
   bilmeyi gerektirir ve kapsamdan önce söylenmez. DB kemeri INSERT'te yine reddeder; INSERT bütün Go denetimlerinden sonradır, yani kemerin
   reddi yalnız Go'yu atlayan ya da yarışta kalan yazmaya düşer. Ayarı ürün kodunda **yalnız** bu fonksiyon yazar (redline'a R5d'nin eşi
   bir kural). `Hold` anahtardan bağımsız koşar (anahtarı sormaz; kilitli hafta yoksa küme boştur).
   Writer'ın birim kümesini bilmesi için gereken düz okuma `Hold`'dan önce yapılabilir; `Hold`'dan sonra yeniden okunur, değiştiyse
   işlem bir kez baştan denenir, yine değişirse 409 *"This person's unit changed while saving. Try again."* (ADR 0053 §2.4'ün
   *"kart seçer"*i). `Hold`'un beklemesi 5 sn ile sınırlıdır ve **yalnız `Hold`'un ifadesine** uygulanır: `Hold` önceki değeri okur,
   `set_config('lock_timeout', '5s', true)` ile kurar ve anahtarlardan sonra önceki değere geri döndürür — sonraki beklemeler
   (`LockEmployeeForTap`, `'leave:'`, 00133/00144'ün `FOR SHARE`'i) bugünkü sınırlarıyla kalır. Yalnız `Hold` ifadesinden gelen 55P03
   503 *"Someone is locking this week. Try again in a moment."*'e eşlenir; başka bir ifadenin 55P03'ü bugünkü cevabını korur. Bir test
   `Hold`'dan sonraki bir beklemenin 5 sn'ye bağlanmadığını ölçer.
7. **DB kemeri — bildirimi doğrular, Go çözücüsünü SQL'de yinelemez.** Okuma anı iş günü M17-28'in Go çözücüsüdür (kademe, yayın
   anahtarı, fail-soft); SQL'de ikinci bir kopyası ayrışırdı. Kemer fonksiyonu `tappa_hr_week_open(tenant, employee, anchor
   timestamptz | date)`: (a) satırın **aday** haftaları — yerel takvim gününün ve bir önceki günün haftası (iş günü en çok bir gün
   geridedir); (b) bildirim varsa: bildirilen birim-hafta adaylardan biri olmalı ve birim kişinin o Pazartesi'deki ev birimi olmalı
   (`employee_unit_assignments`, `workweek.Resolve`'un sırası SQL'de: en geç `effective_from`, sonra `created_at`, sonra `id`); (c)
   bildirim yoksa (fikstür, unutulmuş yazar) **iki adayın** ikisi de açık olmalı — ürün yazarı her zaman bildirir (tarama testi), yani
   bu kolun aşırı reddi yalnız bildirmeyen yazara düşer; (d) her denetlenen birim için `pg_try_advisory_xact_lock_shared` —
   **beklemez**, alamazsa (biri kilitliyor) ret; (e) en yeni olay `lock` ise ret. Kalıntı (adlandırılmış): Go yanlış adayı seçerse
   (Pazartesi sınırı) kemer onu yakalamaz; çözücünün kendi testleri ve M17-28'in SDH vakaları bunu taşır. Ret `ERRCODE
   'object_not_in_prerequisite_state'` + kapalı ad (`week_locked`), Go'da `ErrWeekLocked`'a eşlenir (00143'ün emsali).
   **Birimsiz kişi** (denetlenen Pazartesi'de ataması yok; FD-7) iki kolda da geçer: bildirimli kolda (b) soracak ev birimi yoktur,
   bildirimsiz kolda (c) birimsiz kişinin denetlenecek birim-haftası boş kümedir. Kilit onu etkilemez (HR-REF §4.4.4); iki kolun da
   birimsiz kişide geçtiğini birer vaka ölçer.
   **İş günü tablolarında kemer kabadır** (seçim 11): açık uçlu erim sonraki kırılmayı ve devralanları bilmeyi, yani çözücüyü SQL'de
   kopyalamayı isterdi. Kemer bunun yerine şunu doğrular: etkilenen birimlerin (kişi düzeyinde *D−1'in haftasından* itibaren **her**
   Pazartesi'nin ev birimi — geçmiş, bugünkü ve gelecek atamalarıyla; kademe düzeyinde o kademenin bütün birimleri) `week_start` ≥ *D−1'in haftası* olan **her** kilitli birim-haftası bildirilen
   kümede ve bildirilen her birim-hafta açık. Bildirilmemiş kilitli bir birim-hafta → ret. Bedel (adlandırılmış aşırı ret): erimin
   gerçekte değmediği, sonraki bir kırılmanın ardındaki kilitli hafta da yazmayı reddeder; Go yolu aynı kaba kümeyi bildirir, böylece
   iki katman aynı cevabı verir. **İstisna tablosu** (tek gün) kaba kemerin dışındadır ve kesin kemerle denetlenir: D'nin haftası, D
   Pazartesi ise D−1'in haftası da; birim o Pazartesi(ler)in ev birimi.
8. **Kemerin tabloları** (her biri `BEFORE INSERT`; `transactions`'ınki `WHEN (NEW.channel = 'manual')` taşır — tap INSERT'i
   fonksiyona hiç girmez, ADR 0052 Ç5): `transactions`; `transaction_reviews` (incelenen satırın haftası); `punch_claim_decisions`
   (çapanın haftası); `transaction_voids`; `leave_records` (kaydın her gününün haftası; tanım `WHEN (NEW.origin <> 'shift_plan')` taşır —
   plan etiketi kemere hiç girmez); `leave_steps` (kaydın her gününün haftası; iki adım geçer: `plan_entry_id`'si dolu adım — planın
   etiketi bitiren `cancelled` adımı, `00144:215` — ve `born_status = 'planned'` **olup `submitted` ya da `approved` adımı olmayan**
   (güncel durumu hâlâ `planned`) kaydın `cancelled` adımı, yani planlı kaydın *Remove*'u; ikisi de FD-6'da değildir). `born_status`
   değişmez ve `Confirm` aynı kayda `submitted`/`approved` adımı ekler; bu yüzden muafiyet doğuşa değil güncel duruma bakar: tetikleyici
   `NOT EXISTS (… leave_steps … step IN ('submitted', 'approved'))` ile okur — `stateFrom`'un kuralı (`internal/domain/leave/leave.go:696`;
   adım varsa doğuş durumu değildir). Go yolu da aynı durumdan okur (`Cancel` güncel durumu `stateFrom`'dan alır; onaylanmış ya da
   bekleyen kaydın iptali FD-6'dadır), böylece bu vakada da iki katman aynı cevabı verir. `employee_unit_assignments`
   (satırın `effective_from` haftası, eski ve yeni birim); M17-28'in iş günü tabloları (erim — seçim 11). `transactions` ve
   `employees`'e dokunan tetikleyici **ayrı bir migration dosyasındadır**, ilk ifadesi `SET LOCAL lock_timeout = '1s'` (00133'ün
   deseni; sıcak tablo kuralı §6). `employee_unit_assignments` ve M17-28'in tabloları da dokunuş yolunda okunur (M17-28 seçim 4):
   onlara tetikleyici koyan migration da, `Down`'u da (`DROP TRIGGER` ACCESS EXCLUSIVE alır) kendi `lock_timeout`'unu taşır.
   **`employee_unit_assignments`'ta (b) kuralının istisnası:** satır kişinin ev birimini değiştirdiği için *"bildirilen birim o
   Pazartesi'nin ev birimidir"* sorusu iki birime bakar — **eski birim** çözücüden (yeni satırdan önceki etkin atama, `effective_from`
   haftasında), **yeni birim** `NEW` satırından; ikisi de bildirilmiş ve açık olmalıdır. Kişinin **ilk** satırı (aynı kişinin önceki
   atama satırı yok — `Staff.Add`) kemeri geçer (seçim 12, FD-6).
   **`tappa_hr_week_open`'ın yetkisi:** tetikleyici fonksiyonu yazan rolün yetkisiyle koşar ve yardımcıyı çağırır; yardımcı bu yüzden
   `SECURITY INVOKER`'dır (definer yok — §4.5'in istisna listesi genişlemez), `REVOKE ALL … FROM PUBLIC` ve yalnız `tappa_app`'e
   `EXECUTE` (yalnız RLS'li tabloları, işletmenin bağlamında okur). Tetikleyici fonksiyonlarının kendisinde `EXECUTE` §6'daki gibi
   yalnız sahiptedir. İkisi `privCatalogAllowed`'a bilinçli satır olarak girer.
9. **Yazarlar ve anahtar kümeleri** (FD-6; her biri `Hold` ile başlar, sonra `Actor.Mark`; `Hold`'un döndürdüğü kilitli küme her
   yazarın aşağıda adı geçen adımında `ErrWeekLocked`'a çevrilir — öncesinde değil):
   - manuel kayıt (`manual.Recorder.Within` — `Hold` her denemenin içinde, `r.lock`'tan önce; eski form ve M17-30'un diyaloğu):
     kaydın haftası, ret kapsam ve verdict denetiminden sonra; talep kararı (ret talebin kapsam kapısından sonra): çapanın haftası (onayda yazılan satırın haftası farklıysa o da). `Within` bugün kişi kilidini
     ilk ifade olarak alır (`manual.go:849`); bu kart ona **kilitten önce** çağrılan bir kanca ekler. Talep onayı o kancada sırayla birim
     anahtarlarını (`Hold`) ve çapanın `'punch-decision:'` anahtarını (M17-29 seçim 4) alır, sonra `Within` kişi kilidini alır — ADR
     0053 §2.4'ün sırası. Kanca olmadan `'punch-decision:'` kişi kilidinden sonra kalırdı;
   - dokunuş ve manuel `flag` kararı (`review.Reviewer.Record`): satırın haftası, ret satırın kapsamından sonra;
   - iptal, tekil ve toplu (M17-29): her satırın haftası; ret M17-29 seçim 3'ün kilit adımında; toplu iptalde kilitli satır `failed: week
     locked`, kalanlar yazılır;
   - izin `Mark`, `Confirm`, bekleyen ya da onaylı kaydın `Cancel`'ı, `Decide`: kaydın her gününün Pazartesi ev birimi (çok günlü
     kayıt hafta sınırını aşabilir); sıra birim anahtarları → `Actor.Mark` → `'leave:'` → sunucu saati → okumalar (M17-22'nin 2. ve
     18. kart düzeltmeleri korunur); kapı önceliği 1 *"Week is locked"* (M17-21) burada bağlanır ve kişi adımından sonra gelir (kilit
     kişiye bağlıdır — M17-22 devir notu);
   - iş günü geçmişi, istisnası ve kademe yazmaları: erimin bütün birim-haftaları (seçim 11), ret M17-28 seçim 8'in erim adımında;
   - `Staff.Move`: sonraki Pazartesi'nin haftası, eski ve yeni birim; ret kişinin kapsam kapısından sonra. `Staff.Add` kilidi denetlemez
     ve `Hold` çağırmaz (seçim 12).
   **Plan yazmaları** (replace-day dilim ve etiket kolu, kopyala, şablon) `Hold` çağırmaz ve kilidi denetlemez (HR-REF §2.2;
   M17-14'ün *Tuzaklar*'ı; ADR 0053 §2.5) — aşağıdaki kart düzeltmesi. **Planlı kaydın `Cancel`'ı** (*Remove*) da kilidi denetlemez:
   kayıt plan etiketidir, kredi vermez; kilitli haftada reddedilen onu gerçeğe çeviren `Confirm`'dur. `Cancel`'ın kilit adımı kaydın
   durumunu okuduktan sonra yalnız bekleyen ya da onaylı kayıtta koşar.
10. **Kilitleme işlemi.** `SET LOCAL lock_timeout = '5s'` → **tek** birim anahtarı **özel** (`pg_advisory_xact_lock`) → `Actor.Mark`
    → durum okuması (idempotent kısa devre) → görüntünün okumaları (düz `SELECT`'ler; satır kilidi, kişi kilidi, feed sayacı yok) →
    olay INSERT'i → çocuk INSERT'leri → `audit_log` (`week.locked`, detay: birim ve hafta kimlikleri, kişi sayısı). Tek anahtar
    aldığı için döngü kuramaz: yazarlar yalnız paylaşımlı alır, kilitleyen tek bir özel alır. Açma: aynı anahtar özel, olay, audit;
    görüntü yazmaz. Kilitleyen beklerken sonradan gelen paylaşımlı istekler onun arkasında sıraya girer (Postgres kuyruğu; açlık yok)
    — bedel ADR 0053 §3.3.
11. **İş günü yazmalarının erimi (SDH-09/10'un Tappa uyarlaması).** *"Bu günden itibaren"* D tarihinden bir sonraki kırılmaya dek (açıksa
    bütün gelecek), artı **D Pazartesi ise D−1'in haftası**: D'nin başlangıç saatini değiştirmek D'nin erken saatlerindeki punch'ı
    D−1'e (önceki haftaya) taşıyabilir — kaynağın vakası bunu saymaz. Erim yalnız yazmanın **anlamını** belirler (hangi günlerin
    kesimi değişir). **Denetlenen küme** ise seçim 7'nin kaba kümesidir; Go'nun bildirdiği ve reddettiği küme de odur, erim sınırlı olsa
    da: kişi düzeyinde *D−1'in haftasından* itibaren **her** Pazartesi'nin ev birimi (geçmiş, bugünkü ve gelecek atamalar); departman
    kademesi o `(lokasyon, departman)` birimi; şube kademesi o lokasyonun bütün birimleri; işletme kademesi işletmenin bütün birimleri —
    hepsinde `week_start` ≥ *D−1'in haftası*. Bu kümede kilitli tek birim-hafta → bütün yazma reddedilir, hiçbir şey yazılmaz (SDH-10);
    iki katman aynı cevabı verir. İstisna tablosu kesin kümeyle denetlenir (seçim 7). **Ret cümlesi kilitli birim-haftayı adlandırır:**
    *"Week of 2 Nov at {unit} is locked."* Go yolu ilk kilitli birim-haftayı (`week_start`, sonra `Unit.Key()` bayt sırası) adlandırır;
    DB kemeri aynı birim-haftanın `week_start`'ını ve birim kimliğini hatanın `DETAIL`'ine koyar (kişisel veri değil; ad yok), Go adı
    okur ve aynı cümleyi kurar (M17-28 seçim 8).
12. **Geriye tarihli atama (M17-08 devir notu (a)).** `employee_unit_assignments`'a panel satırı `effective_from` bu haftanın
    Pazartesi'sinden (işletme diliminde) önceyse DB reddeder; tek istisna kişinin **ilk** satırıdır (`Staff.Add`, işe giriş haftası —
    M17-06'nın geriye tarihli işe girişi). İlk satır geçmiş haftaların hiçbir başka kişisinin çözümünü değiştirmez; kendi kişisinin
    geçmiş haftaları kilitliyse görüntü onları zaten dondurmuştur. **Kilitli hafta muafiyeti (FD-6, 2026-12-22):** `Staff.Add`'in ilk
    satırı haftası kilitli olsa da yazılır; ret yoktur. Kilitli haftanın görüntüsü kişiyi içermez. Kişinin o haftaya düşen sonraki
    yönetici yazmaları (manuel giriş, izin) kendi kilit kurallarıyla reddedilir; dokunuşu yazılır ve geç kayıt sayacında görünür (FD-4).
    Kemer ilk satırı tanır: aynı kişinin önceki atama satırı yoksa geçer (seçim 8).
13. **Kilit öncesi liste (PAGES §B.14/1–2) — tek tanım; M17-34 bunu çizer.** Kilit düğmesi önce bir onay fragmanı açar. Haftanın birimi
    için sayılanlar, bu sırayla: (1) bekleyen dokunuş ve manuel `flag` (bekleyen punch'lar); (2) bekleyen talep; (3) bekleyen izin;
    (4) onaylanmamış planlı etiket (plan bitti, gerçeğe dönmedi); (5) punch'lı izin günü (Q70 işareti, M17-27); (6) inceleme uyarılı gün
    (`parity_mismatch`, `employee_direction`; M17-27 seçim 8); (7) ham sayısı 2'den ve 4'ten farklı gün (köşe rozetinin ≠ 2/4 tonu);
    (8) punch'ı olmayan ev kadrosu. Her biri kişi adıyla değil sayıyla; sayıların hepsi sıfırsa *"Nothing is open."* Açık konuyla kilitlemek serbesttir (kaynak ve B.14/1); *Lock week* | *Cancel*.
    Liste görünümden okunur (merkezin görünümü `all`). Açma tek adımdır (PAGES §B.6'nın davranışı); sonuç satırı *"Unlocked. The
    figures are live again."*. Düğme, ipuçları, satır bayrağı ve banner M17-34'ündür; bu kart fragmanı ve iki POST'u taşır.
    *Teslim düzeltmesi (2026-12-22, üçüncü göz B5):* fragman, kilit/açma POST rotaları ve `cmd/tappa/main.go` kablolaması
    (`worklock.New`, `CountLeave`) bu dalda **yoktur; M17-34'te teslim edildi** (`internal/handler/workhours.go`,
    `internal/handler/weeklock.go`, `main.go:1009-1014`, ölçüldü `origin/m17-34-work`). Bu kartın domain'i (`PreLock`, `Lock`,
    `Unlock`, `StateOf`) onların tek okuyucusudur.
14. **Kilitli hafta neyi dondurur, neyi canlı tutar** (FD-3, ADR 0053 §2.2'nin tek kuralı): grid, dışa aktarım ve kişi kartının
    tablosunun rakamları görüntüden; görüntüde olmayan ama geç satırı olan kişi canlı rakamla, *"kilitten sonra"* işaretiyle çizilir ve
    footer toplamına girmez; satırın kilit bayrağı, rozetler, izin rozetleri, gün modalının listesi ve geç sayaç canlı. Bu kart okuyucuyu
    (`worklock.Figures`: görüntünün satırları + geç kişiler ayrı listede) verir; M17-34 ve M17-36 onu çizer. Yeniden kilit yeni görüntüdür; okunan, en yeni `lock`
    olayınınkidir. Yapılandırma yazmaları (tatil, izin tipi, kontrat, İK ayarları) kilidi durdurmaz; görüntü onlardan korur (ADR 0053
    §2.5) — devir notunun *"kart ölçer"* önerisi bu ADR cümlesiyle kapanır.

**Kart düzeltmesi (bu kartın commit'inde, M17-20).** M17-20 seçim 4'ün *"M17-31'in birim kilidi gelince ikisinden önce o alınır"*
cümlesi yalnız M17-22'nin izin yazarları içindir; plan yazmaları (`'shift-plan:'`) birim anahtarı almaz. Sıra yine döngüsüzdür: plan
hiçbir zaman `'shift-plan:'`/`'leave:'` tutarken birim anahtarı beklemez (ADR 0053 §2.5).

**M15-05 değişmezinin yeniden ölçümü.** Manuel ve talep yolunda kişi kilidi artık işlemin ilk ifadesi değildir: `Hold` → `Actor.Mark`
→ `LockEmployeeForTap` → `AnyRecordWrittenSinceThisTransactionBegan`. Değişmezin gerekçesi `created_at` sırasıdır; kişi kilidi hâlâ
INSERT'ten öncedir, ama birim anahtarını beklemek işlemin başlangıcını (`now()`) dokunuştan **daha** erkene çeker — üçüncü sıranın
(*"düzeltme önce başladı, dokunuş önce kilitledi"*) olasılığı artar. Yeniden deneme (`retriesAfterATap`, `manual.go:512`) bunu zaten
yakalar ve yeni deneme `Hold`'u yeniden alır (hafta bu arada kilitlendiyse yazarın kilit adımı reddeder). Test: birim anahtarı özel tutulurken başlayan bir düzeltme ile
aynı kişinin çıkış dokunuşu → dokunuş önce yazılır, düzeltme yeniden dener ve `(e)` olarak sınıflanır
(`TestManualRecord_RetriesACorrectionThatBeganBeforeATap` ve `TestCheckoutParity_ACorrectionTypedThroughTheRecorderIsTheSurplus`
yeşil kalır; birim anahtarlı eşi yeni test).

**Tap'in kilit envanteri (`bd3146a9`'da yeniden ölçüldü; yapıcı kendi turunda yeniden okur).** Ölçü: birim anahtarını bekleyen hiçbir
işlem o anda aşağıdakilerden biriyle çakışan bir kilit tutmaz — `Hold` ilk ifade olduğu için bekleyen yazar hiçbir şey tutmaz.

| Tap'in aldığı kilit | Yer |
|---|---|
| kişi advisory kilidi (öneksiz `"<tenant>:<employee>"`) | `db/queries/transactions.sql:189-233` (`LockEmployeeForTap`); aynı anahtarı manuel yol `manual.go:849` (`Recorder.lock`) ve talep yolu `claim/decide.go:386` (`Recorder.Within`) alır |
| plaket satırı `FOR UPDATE` | `db/queries/tags.sql:5-38` (`AdvanceTagCounter`, `:37`) |
| feed sayaçları, kendi ve saha (`INSERT … ON CONFLICT DO UPDATE`) | `00049:304-305`, holding kolu `00049:342-345`; tetikleyiciler `transactions_punch_feed` `00049:325`, `transaction_reviews_punch_feed` `00049:330`, `transactions_holding_feed` `00046:382`, `transaction_reviews_holding_feed` `00046:387` (holding_feed'in gövdesi 00049'da) — bir onayın INSERT'i aynı sayaçları kilitler, o yüzden onay birim anahtarını sayaçtan **önce** alır |
| holding kapısının iki üyelik satırı `FOR SHARE` (`lock_timeout` 2 sn) | tetikleyici `00043:394`, kip `00043:324`, `:350`; açıklama `internal/domain/checkin/checkin.go:1894` |
| sahanın `tenants` satırı `KEY SHARE` | `checkin.go:1918` |
| `transactions`'ın FK ebeveynleri `FOR KEY SHARE` | `tenants` `00005:51`, `tags` `00005:154-155`, `employees` `00005:157-158`, `locations` `00005:160-161`, `departments` `00005:163-164`, `policy_versions` `00008:129`; holding dokunuşunun saha ebeveynleri `locations` (`transactions_site_location_fk`) ve `tags` (`transactions_site_tag_fk`) `00043:129-132`, `00044:39-41` (doğrulandı 2026-12-22) |
| aktivasyonun `employees` güncellemesi (`FOR NO KEY UPDATE`) | `db/queries/invites.sql:251-253` |
| uygulama cihazı satırı `FOR SHARE` | `db/queries/appdevices.sql:118`, `:160` |

Bu satırlarda envanterle **çakışan** yazar kilitleri (birim anahtarından sonra alınmaları şart): `employees` `FOR UPDATE` —
`LockEmployeeForEmailChange` `employees.sql:1120-1147`, `LockEmployeeForAPI` `:1274-1288` (eski atıf `:1132-1146` artık e-posta
değişikliğinin sorgusudur); `FOR NO KEY UPDATE` — `LockEmployeeForExternalRefChange` `:1174-1189` (aktivasyonla çakışır); `employees`
`FOR SHARE` (aktivasyonun `FOR NO KEY UPDATE`'iyle çakışır) — 00133'ün manuel kemeri `00133:160`, 00134'ün karar kemeri `00134:137`,
`:172`, 00144'ün izin kemerleri `00144:677`, `:760`, `:803`, `:905` (`TestLeave00144_ALeaveWriteHoldsThePersonRowUntilItsCommit`);
`MoveEmployee`'nin satır kilidi. Plan kilidinin kemerleri (`00142`, `00143:67`, `:71` — `planned_shifts_week_is_still_open`,
`shift_log_week_is_still_open`) tap'e dokunmaz ve birim anahtarıyla aynı işlemde bulunmaz (plan `Hold` çağırmaz). Kilitleyen işlem
bunların hiçbirini almaz; aldığı tek FK kilidi `admin_users` (aktör) ve `locations`/`departments` (birim) üzerinde `KEY SHARE`'dir —
tap'in aynı ebeveynlerdeki `KEY SHARE`'iyle uyumlu; bu ebeveynlerde `FOR UPDATE` alan bir yazar varsa yapıcı ölçer ve adlandırır.
Anahtar biçimi `'hr-unit:'` önekiyle tap'in öneksiz, `'shift-plan:'`, `'leave:'`, `'punch-decision:'` (M17-29), `'invite-limits:'`,
`'deletion-request:'` ve `'sandbox-plaque:'` anahtarlarından ayrıdır; çarpışma yalnız fazladan sıralama doğurur (kilitleyen tek anahtar
alır, döngü yok).

**Kapsam.** Migration'lar (olay ve görüntü tabloları + çocuk kemeri; `tappa_hr_week_open`; kemer tetikleyicileri — `transactions`'ınki
ayrı dosyada; atama satırının geriye tarih kuralı); `db/queries/worklock.sql`; `internal/domain/worklock/`; yazarlara `Hold`
(manuel, talep, inceleme, iptal, izin, iş günü, `Staff.Move`/`Add`); `Within`'in kilitten önceki kancası; `internal/domain/workhours/`
(`Rows`, `UnitOf`); kilit/açma POST'ları ve onay fragmanı; redline kuralı; `probeLockTimeout`'un türetilmesi (`TRUNCATE tenants
CASCADE` bu kartla 67 ilişkiye çıkar — Faz C'de 60, M17-28 +3, M17-29 +1, bu kart +3, çocukların `tenants` FK'si dahil; 67 × 15 ms
= 1005 ms, bir saniyenin üstü; sabit ilişki sayısından türetilir, `internal/db/appendonly_truncate_test.go:159`);
ADR 0052'ye *"M17-31 uygulama notu"*, ADR 0053'e envanter notu (sayacın tanımı ve `'punch-decision:'` halkası açılışta §2.3 ve §2.4'e yazıldı).

**Dokunulan dosyalar ve tablolar.** `db/migrations/` (yeni, en az iki dosya), `db/queries/worklock.sql`, `internal/store/` (üretim),
`internal/domain/worklock/`, `internal/domain/workhours/rows.go`, `internal/domain/manual/manual.go`, `internal/domain/claim/decide.go`, `internal/domain/review/review.go`,
`internal/domain/void/`, `internal/domain/leave/` (`leave.go` — paket yorumunun kilit paragrafındaki *"M17-31's unit lock will come
before both"* cümlesi (`internal/domain/leave/leave.go:37`) gerçek sırayla yeniden yazılır: birim anahtarı izin yazarlarında `'leave:'`'den
önce gelir, plan yazması birim anahtarı almaz —, `decide.go`), `internal/domain/tenant/staff.go`, M17-28'in iş günü
yazarları, `internal/handler/` (uçlar, `scope.go`: kilit/açma ve fragman `scopeHeadOffice`'ta), `web/templates/` (fragman),
`scripts/redline-check.sh`, `scripts/pg-restore-verify.sh`, `internal/db/privcatalog_test.go`, `internal/db/appendonly_truncate_test.go`;
tablolar `work_week_locks`, `work_week_lock_days`, `work_week_lock_people` (yeni), kemer taşıyanlar yukarıda.

**Adlandırılmış seçimler (2026-12-22, üçüncü göz turu; koordinatör kararı).**

- **İstihdam penceresi dışında ham satırı olan kişi ziyaretçidir** (`home=false`): satır kümesinin birleşimi harfiyen okunur — pencere
  yalnız ev kadrosunu daraltır, haftada U'ya düşen ham satırı olan herkes satırdır. Kayıt asla kaybolmaz (§4.6); pencere dışı bir
  satır gridde görünür ve müdürün kararına kalır. `TestWorkHoursRowsDB_TheRowSetIsTheCardsDefinition` (vaka 3) bunu sabitler.
- **`Move`'un kapsamı yalnız rota kapısıdır (merkez); domain'de ikinci kontrol yok.** `Staff.Move` şube kapsamını kendisi sormaz; rota
  `scopeHeadOffice` sınıfındadır (`internal/handler/scope.go`). Domain kontrolü derinlemesine savunma olurdu — M17-37'nin yayın kapısı
  listesinde açık LOW olarak kayıtlıdır.

**Kabul kriterleri.**

- Üç tablo §6'nın beşlisi, append-only deseni ve üç liste ile (`TestAppendOnlyTablesAreNamedByBothScripts`,
  `TestPrivCatalog_TheWholeCatalogueIsTheAllowlist`); filtresiz RLS testi; `created_at` ve `tx_id` `INSERT` yetkisinin dışında.
- Kilit → olay + görüntü; ikinci kilit satır yazmaz; açma → olay, görüntü tabloda kalır; yeniden kilit yeni görüntü ve okunan en
  yenisi; başka bir işlemde görüntüye çocuk eklemek kemerce reddedilir.
- Görüntü: kilit anının dakikaları görüntü sütunlarından doğrudan okunarak ölçülür; kilitten sonra gelen bir dokunuş canlı okumayı
  değiştirir, görüntü satırlarını değiştirmez; açıp yeniden kilitleyince yeni görüntü onu içerir. Görüntü tablolarında kredi, tip, ad ve
  gerekçe sütunu yoktur (katalog testi sütunları sayar).
- Satır kümesi (seçim 4): departman biriminde ziyaretçi satırı yok; başka departmanın kişisinin o lokasyondaki punch'ı lokasyon
  biriminde ziyaretçi; taşıma haftasında punch Pazartesi'deki birimin; `reject`/`ignored`/practice/iptal edilmiş satır ne üyelik ne
  `rows_seen` doğurur; aynı fonksiyon grid'e ve görüntüye aynı kümeyi veriyor (bir DB testi ikisini aynı fikstürde karşılaştırır).
- Geç sayaç: kilitli haftaya gelen dokunuş yazılır, sayaç 1 artar; görüntü okuması sırasında başlayıp sonra commit eden dokunuş da
  sayılır (yarış testi; `created_at` ölçütünün kaçırdığı vaka); bir kişinin satırı haftadan çıkıp başka bir kişiye geç satır gelince
  sayaç 1'dir, 0 değil (kişi başına alt sınır); görüntüde olmayan kişinin geç satırları sayılır; `reject` satır sayılmaz.
- `probeLockTimeout` türetilmiş sabitle yeşil; 67 ilişkiyle sabit 15 ms kırmızı veriyordu (mutasyon).
- Kilitli haftada her durdurulan yazar reddedilir ve hiçbir şey yazmaz: manuel (iki giriş), dokunuş ve manuel `flag` kararı, talep
  onayı ve reddi, tekil iptal, toplu iptalde satır başına `failed: week locked`, izin `Mark`/`Confirm`/`Cancel` (bekleyen ya da
  onaylı)/`Decide` (hafta sınırını aşan kayıt dahil), iş günü yazmaları (SDH-10; ret cümlesi birim-haftayı adlandırır, Go ve DB kemeri
  aynı cümle), `Staff.Move` (eski ya da yeni birim kilitli). Kilitli haftada **kapsam dışı** satır ya da kişi var olmayanla aynı 404'ü alır (iptal, inceleme kararı, izin, `Staff.Move`);
  kilit cevabı yalnız kapsamdaki hedefe verilir. Plan yazmaları kilitli Work Hours haftasında **yazılır** (`TestReplaceDaysDB_TheLock` yalnız plan kilidini ölçmeye devam
  eder; Work Hours kilidi için eşi yeni test). **Kilitli haftada yazılanlar (E1, yeni test):** bir plan etiketi (`origin='shift_plan'` kayıt
  ve `plan_entry_id`'li bitiş adımı) ve planlı kaydın *Remove*'u yazılır; aynı kaydın `Confirm`'u `ErrWeekLocked` ile reddedilir ve
  satır yazmaz. `Staff.Add` işe giriş haftası kilitliyken yazılır ve görüntü değişmez. Owner bağlantısıyla doğrudan INSERT aynı ayrımı
  kemerde de veriyor (plan kökenli kayıt geçer, `work_hours` kökenli kayıt reddedilir). **Muafiyetin sınırı (E1′):** planlı bir kayıt
  hafta açıkken `Confirm` edilir (kilitli haftada `Confirm` zaten reddedilir), sonra hafta kilitlenir; owner bağlantısıyla aynı kayda
  doğrudan bir `cancelled` adımı INSERT'i kemerde reddedilir; pozitif kontrol: aynı INSERT `Confirm` edilmemiş planlı kayıtta geçer. Go'nun `Cancel`'ı iki vakada da
  kemerle aynı cevabı verir.
- Kemer bağımsız kanıt: owner bağlantısıyla `Hold`'suz manuel INSERT kilitli haftada reddedilir; kilitleyen özel anahtarı tutarken
  `Hold`'suz INSERT **beklemeden** reddedilir; bildirilen birim-hafta aday değilse ya da ev birimi değilse reddedilir; tap kanallarında
  fonksiyon hiç çağrılmaz (sayaçla ölçülür).
- Pazartesi sınırı: başlangıç 05:00, önceki hafta kilitli → Pzt 03:00 manuel reddedilir, Pzt 06:00 yazılır (bildirimli yol);
  bildirimsiz kol ikisini de reddeder (adlandırılmış aşırı ret).
- Erim: D Pazartesi, başlangıç 05→08 kişi geçmişi yazması, önceki hafta kilitli → ret (D−1 kuralı); işletme kademesi yazması, herhangi
  bir birimin gelecekteki kilitli haftası → ret; D−1'in haftasından önceki kilit → yazılır; erimin değmediği ama sonraki bir
  kırılmanın ardındaki kilitli hafta → ret (kaba kemerin adlandırılmış aşırı reddi, seçim 7).
- Geriye tarihli panel ataması reddedilir; kişinin ilk satırı geriye tarihli yazılır (kilitli değilse).
- **"Beklemez" (ADR 0053 §2.4'ün ölçüsü)** — kilitleyen özel anahtarı test boyunca tutarken, sınırlı sürede (≤ 2 sn) ve 55P03'süz
  commit eder: (1) eşzamanlı `nfc`, `qr` ve `qr_live` INSERT'leri; (2) aynı kişi için birim anahtarını bekleyen bir manuel yazma
  varken o kişinin dokunuşu; (3) bir yönetici yazması (`Staff.Move`) birim anahtarını beklerken aynı kişinin `employees` satırına gelen
  dokunuş ve aktivasyon dokunuşu; (4) bir onay birim anahtarını beklerken aynı işletmenin — holding'de sahanın da — `ok` dokunuşu
  (feed sayacı ve holding kapısı yolu). Her test bekleyen yazarın gerçekten beklediğini (`pg_locks`) ve kilit bırakılınca onun da
  yazdığını ölçer.
- M15-05: yukarıdaki yeniden ölçüm testi; mevcut üç test (`TestManualRecord_TakesThePersonsTapLockSoACorrectionIsNeverAnOrphan`,
  `TestManualRecord_RetriesACorrectionThatBeganBeforeATap`, `TestManualRecord_WritesTheCorrectionAfterItsLastRetry`) yeşil.
- Talep onayı: `'punch-decision:'` kişi kilidinden önce alınıyor (ifade kaydı); onay ile iptal aynı çapada yarışınca biri yazılır.
- Kilit sırası taraması: `Hold` çağıran her yazarın işleminde `Hold`'dan önce INSERT, UPDATE ya da `FOR …` yoktur (ifade kaydı ile
  test; mutasyon: `Actor.Mark`'ı öne almak kırmızı); ürün kodunda `tappa.hr_unit_weeks`'i yalnız `worklock` yazar (redline).
- Kilit/açma rotaları (M17-34'te teslim edildi — madde 13'ün teslim düzeltmesi) `scopeHeadOffice`'ta (`TestScopeGate_TheHeadOfficeRoutesArePinned`,
  `TestScopeGate_EveryHeadOfficeWriteRefusesABranchManagerOnItsOwnBranch`) ve askı yürüyüşünde; anahtar kapalı işletmede 404.
- Kilit öncesi liste her sayıyı görünümden okur ve kişi adı basmaz; sıfır sayılar *"Nothing is open."*.
- `tappa-security-auditor` diff denetimi: §4.4–§4.6; envanter tablosu yapıcının ölçümüyle güncel.
- CLAUDE.md önerisi (Q96): §5'e kilit paragrafı (tap kilidi beklemez; kemer `WHEN manual`), §3'e `internal/domain/worklock/`.

**D testleri.** SDH-10 (erimde kilitli hafta → ret, hiçbir şey yazılmaz). SDH-09'un iki erimi M17-28'in çözücü testlerindedir; bu kart
onları kilit kontrolüne bağlar ve D−1 kuralını ekler.

**Tuzaklar.**

- REPEATABLE READ'e geçmek görüntüyü bozar: anlık görüntü ilk ifadede — anahtar beklemesinden **önce** — alınır ve beklerken commit
  eden yazmaları görmez. Kilit işlemi READ COMMITTED kalır; punch okuması tek ifadedir.
- `Hold` `Within`'in dışında kalırsa yeniden deneme anahtarsız koşar; her denemenin ilk ifadesi olmalıdır.
- Kilitleyen işleme bir kişi kilidi ya da `FOR …` eklemek (ör. *"kişiyi sabitleyelim"*) tap → kişi → birim zincirini kurar; tarama
  testi kilitleyen işlemi de kaydeder.
- Görüntü çocuklarına `employees` FK'si eklemek envanterin `KEY SHARE`'ini `FOR UPDATE` yazarlarıyla aynı kuyruğa sokar (seçim 3).
- Bildirimsiz kolun aşırı reddi fikstürlerde Pazartesi vakalarını kırabilir; fikstür ya `Hold`'u çağırır ya kilit yazmaz.
- `effective_from` kuralı (seçim 12) seed'in geriye dönük satırlarına çarpabilir: seed ilk satırları yazar (istisna); başka geriye
  tarihli seed satırı varsa yapıcı ölçer.
- Toplu iptalde kilit `failed`'ı bir partide birim anahtarlarının **hepsi** alındıktan sonra okunur; satır satır anahtar almak sırayı
  bozar.
- Açma görüntüyü silmez; *"açık hafta"*yı okuyan sorgu en yeni olayın `unlock` olduğunu sorar, görüntünün yokluğunu değil.

**Kapsam dışı.** Kilit düğmesi, ipuçları, satır bayrağı ve banner (M17-34); dışa aktarımın görüntüyü okuması ve geç sayaç satırı
(M17-36); görüntünün planlı/Fixed/Overtime sütunları (M17-39); `/v1`'in atama yazmasının `Hold`'u (M17-43, bu kartın kuralıyla:
`LockEmployeeForAPI`'den önce); şube için kilit (matris vermez); plan kilidi (M17-12, ayrı mekanizma).

## M17-32 — Tek hesap yolu geçişi + CLAUDE.md §5

- **Bağımlılık:** M17-27 (saf parity motoru), M17-28 (okuma anı iş günü çözücüsü), M17-29 (iptal tablosu ve anahtarın tek
  fonksiyonu — FD-1). **Q73 ve Q74'ün kapısı kalktı** (koordinatör, kullanıcının yetkisiyle, 2026-12-22): Q73 (b) env/Secret işletme
  listesi; Q74 alanlar kalır, parity anlamları rehberde iki dilde yazılır. M17-31'den **önce** koşar (görüntü bu kartın tek yolunun sonucunu dondurur — FD-21). ADR 0053 kabul
  edildi (2026-12-22).
- **Kırmızı çizgi:** §4.3 (parity bir okumadır; `transactions`'a, `business_day_start`'a ve dışa bakan izdüşümlere dokunulmaz),
  §4.5 (sorgular açık `tenant_id` yüklemi taşır; kapsam süzgeci sorgunun içinde), §4.6 (5 dk süzgeci hesaptan düşürür, kayıttan
  değil; açık çift görünür kalır), §6 (float yok; sınır ifadeleri çıplak parametre).
- **Araç:** — · **Mercek: iki** (saat hesabının tek yolu; dış sözleşme `/v1`)
- **Commit:** `feat(ledger): read hours through one path behind the parity key` (+ ayrı `docs(claude): …` — Q96 usulü)

**Amaç.** Saat üreten her okuyucuyu tek bir fonksiyona bağlamak ve o fonksiyonun algoritmayı işletme başına **tek bir yerde**
seçmesini sağlamak (ADR 0052 K1, §6; HR-REF §4.7/10). Anahtarı kapalı işletmede çıktı bugünküyle **bayt bayt aynıdır**; anahtarı
açık işletmede saat M17-27'nin parity motorundan ve M17-28'in okuma anı iş gününden gelir. Kod bir süre iki algoritmayı birlikte
taşır, ama bir işletme her an yalnız birini görür (ADR 0052 §5.5 *"İki algoritma"*).

**Bugünün saat okuyucuları (ölçüldü, `bd3146a9`).** Saat toplayan tek gövde `accumulate`'tir (`internal/domain/ledger/report.go:1025`);
yön zincirini `checkoutChain` yürür (`internal/domain/ledger/checkout.go:35`, `:63` → `tap.ClassifyCheckout`). Çağıranlar:

| Okuyucu | Giriş | Gövde |
|---|---|---|
| Panel raporu (Reports) | `internal/handler/reports.go:170` → `Reader.Hours` (`report.go:502`) | `events` (`:742`) + `accumulate` (`:575`) |
| Rapor CSV'si | `internal/handler/reportscsv.go:194` → `Reader.Hours` | aynı |
| `/v1/timesheets` | `internal/handler/api/timesheets.go:246` → `Reader.Timesheet` (`timesheet.go:138`) | `accumulate` (`timesheet.go:198`) |
| Saatlerim — tarayıcı | `internal/handler/myhours.go:111` → `Reader.OwnHours` (`ownhours.go:92`) | `ListWorkedShiftEventsForEmployee` (`db/queries/transactions.sql:1521`) + `accumulate` (`ownhours.go:179`) |
| Saatlerim — uygulama | `internal/handler/apphours.go:190` → `Reader.OwnHours` | aynı |
| Anomali ekranı (Odd shapes) | `internal/handler/anomalies.go:205` → `Reader.Anomalies` (`anomaly.go:517`) | zincirin SQL tanımı: `ListOpenCheckIns` (`db/queries/anomalies.sql:817`, `anomaly.go:739`), `ListCheckoutsWithoutCheckIn` (`anomalies.sql:1050`, `anomaly.go:766`) |
| Pass'in *"left open"* kutusu | `floor.go:96` → `leftOpenAt` (`anomaly.go:1180`) | `ListOpenCheckIns` — anomalinin tanımı (`anomaly.go:1153`'ün yorumu) |

Satır kaynağı `ListWorkedShiftEvents`'tir (`db/queries/transactions.sql:995`); `ReportEventCap` ve `truncated` tabanı ADR 0046 §3'ündür.

**Yönle kalan varlık okuyucuları (ölçüldü; ADR 0052 K1'in adlandırılmış istisnası).** Saat toplamı üretmezler, tek yolun dışındadır:
- Pass'in *"on the floor now"*ı: `floorAt` (`internal/domain/ledger/floor.go:122`) → `CountOnTheFloorByVenue` (`transactions.sql:1396`);
- **Pass'in saatlik şeridi (tape): `tapeAt` (`internal/domain/ledger/tape.go:108`), zinciri `checkoutChain` ile yürür (`tape.go:194`).
  ADR 0052 K1'in listesinde yoktur** — bu kart onu dördüncü varlık okuyucusu olarak adlandırır (ADR 0052'ye tarihli not);
- uygulamanın içeride durumu ve *"hâlâ içeridesin"*: `internal/domain/tenant/presence.go:68` → `GetLastOpenTransaction` (`transactions.sql:16`);
- tap ekranının tahmini: `tap.PredictDirection`; dokunuş anının yön çözümü `ClassifyCheckout`'u kullanmaya devam eder
  (`internal/domain/tap/decide.go:795`, `:964`).
- Talep kartının çapası (`internal/domain/claim/chain.go:116-128`) bu kartın değil, M17-33'ündür.

**Kart seçimleri.**
1. **Anahtarı yalnız bir fonksiyon sorar.** M17-29'un getirdiği tek fonksiyon (FD-1; ör. `parity.On(tenant)`) `ledger.Reader`'a yapı
   alanı olarak enjekte edilir (CLAUDE.md §7; paket düzeyi durum yok). `Reader` her istekte **bir kez**, işlemin başında yolu seçer
   (`zincir` | `parity`) ve o isteğin bütün okumaları aynı yoldan gider. Okuyucuların hiçbiri anahtarı kendisi sormaz.
   - Bir go/ast taraması anahtar fonksiyonunu çağıran işlevleri listeler. **Kapalı liste adıyla:** bu kartın yol seçicisi
     (`ledger.Reader`); M17-29'un iptal kapısı (`void`); M17-31'in `Lock`/`Unlock`'u (`worklock`; `Hold` anahtardan bağımsız koşar ve listede
     değildir — geri dönüşte de kilitli haftayı bildirir); M17-34'ün Work Hours sekmesi
     ve rotası; M17-35'in modal rotaları (GET ve iki gün başlangıcı POST'u); M17-36'nın dışa aktarım rotaları (birim XLSX, kişi XLSX,
     kişi PDF) ve kart bölümü; M17-30'un iki POST rotası. Her kart kendi satırını listeye kendi commit'inde ekler. Tap yolu (`checkin`)
     listede **yoktur**: dokunuş anı anahtarı sormaz. Pozitif kontrol: anahtarı doğrudan soran sahte bir okuyucu yakalanır.
   - **Biçim Q73 (b)'dir (cevaplandı 2026-12-22).** Env işletme listesidir (`TAPPA_PARITY_TENANTS`). Not (M17-29 üçüncü göz):
     `TestPackaging_EverySecretConfigReadsIsInjectedByTheManifest` yalnız `config.go`'yu taradığı için `parity.go`'daki adı görmez;
     değerin repoda olmadığını M17-32'nin `deploy/` tarama testi ölçer. Biçim: UUID listesi, bozuk değer başlangıçta panic
     (`internal/config`'in kuralı; emsal `EnvBusinessDayFrom`, `internal/config/config.go:663`), boş = hiçbiri. Bir işletme listesi
     sır değildir; `namedKeys()`'e (`config.go:1370`) girmez. **Q56'nın env listesi emsali bu dalda yoktur** (M16 Faz H yazılmadı;
     uzak dalların hiçbirinde `internal/config` altında bir işletme listesi yok — ölçüldü), yani bu okuyucu deponun ilk işletme listesi
     anahtarıdır. Kullanıcı (a) ya da (c)'yi seçerse yalnız fonksiyonun gövdesi değişir; (c) operatörün açtığı bir ayarsa ADR 0021'in
     `op_*` listesi genişler ve kullanıcı onayı ister.
   - **Değer repoya yazılmaz.** Depo herkese açıktır ve işletme kimlikleri müşteri izidir: listenin ilk değeri ve sonraki her değişikliği
     bir k8s Secret'ından ya da GitHub `production` ortamından gelir (`deploy.yml` secret'ları adım düzeyinde okur, CLAUDE.md §10);
     `deploy/k8s/05-config.yaml`'a girmez. Bir tarama testi `deploy/` altında bu anahtarın değer taşımadığını ölçer.
2. **Tek hesap fonksiyonu.** Parity yolu kişi × aralık için tek bir fonksiyondur: satırları okur, iş gününü M17-28'in çözücüsüyle
   kovalar, M17-27'nin motorunu koşar ve gün kovalarını döndürür. Rapor, CSV, `/v1`, Saatlerim, anomali ve *"left open"* aynı
   fonksiyondan, kendi biçimlerine çevirerek okur; Work Hours (M17-34) ve Overtime (Faz E) da onu okuyacaktır. İkinci bir parity
   kopyası yoktur.
3. **Sayılabilir küme (FD-10) tek sorgudadır.** Yeni sqlc sorgusu (`db/queries/transactions.sql`; adını yapıcı koyar) kişi × aralık
   satırlarını **±24 sa genişletilmiş** okur (HR-REF §4.3.2/1): kanal, kaydedilen yön (`type`), `direction_source`, verdict, inceleme
   sonucu, `location_id`, `site_location_id`, `entered_by`, `practice`. Süzgeç sorgudadır:
   - iptal edilmiş satır **anti-join** ile düşer (M17-29'un `transaction_voids`'u; ne hesaba ne ham sayıya girer — Ç3);
   - `reject`, `ignored` ve practice hiç gelmez;
   - bekleyen ve reddedilmiş `flag` gelir, motor onları ham ve bekleyen sayıya koyar, hesaba koymaz.
   - Kapsam süzgeci (`scope_all` + `scope_locations`, `internal/permission/view.go`) sorgunun içindedir ve sınırdan önce uygulanır.
   - Okuma sınırı `ReportEventCap` desenidir; aşan kişi `truncated` tabanıyla döner (ADR 0046 §3), eksik satırla toplam üretilmez.
   - Sınır ifadeleri çıplak parametredir (CLAUDE.md §6, API-8 ölçümü).
   - **Bu kapsam yüklemi raporun, CSV'nin ve `/v1`'in girişidir; Work Hours'unki değildir.** Yüklem (`db/queries/anomalies.sql:158`'in
     deseni: punch'ın lokasyonu **ve** kişinin profil şubesi kapsamda) Work Hours'ta ziyaretçi satırlarını (profili başka şubede) ve ev
     kişisinin kapsam dışı lokasyondaki dakikasını (elsewhere, Q99 (b)) düşürürdü. Work Hours'un okuyucusu ayrı, kapsamlı bir giriştir
     (M17-34 seçim 4'ün tek kuralı): kapı *birim görünümde* (`ActWorkHours`) + *kişi `workhours.Rows`'ta*; punch'lar `UnitOf`
     kuralıyla okunur. İki giriş aynı motoru ve aynı FD-10 süzgecini çağırır; farklı olan yalnız kişi ve punch kümesinin kapısıdır.
4. **İptal iki yolda da aynı tanımdır.** Zincir yolunun sorguları da (`ListWorkedShiftEvents`, `ListWorkedShiftEventsForEmployee`,
   `ListOpenCheckIns`, `ListCheckoutsWithoutCheckIn`) iptal edilmiş satırı aynı anti-join'le dışlar. Anahtarı kapalı işletme iptal
   yazamaz (FD-1), yani o işletmelerde sonuç değişmez; gerekçe M17-37'nin geri dönüşüdür: parity'den zincire dönen bir işletmede iptal
   edilen punch saate **geri gelmemelidir**. Bedel: zincir sorgularının metni değişir; bayt-aynılık golden'larla yine ölçülür.
5. **İş günü okuma anında çözülür** (ADR 0052 K2). Parity yolu `business_day_start`'ı kova olarak okumaz; manuel ve M15 öncesi satırlar
   da aynı çözücüyle kovalanır. Zincir yolu bugünkü gibi `business_day_start`'ı okur (anahtar kapalı = değişiklik yok).
   Aralık sınırları kullanıcının kastettiği takvim tarihinden kurulur (HR-REF §4.3.2/5, §4.7/5); aralık dışındaki kovalar düşer.
6. **Q70 biti yalnız Work Hours içindir** (FD-11). Motorun *"bu gün okuyanın görünümünde canlı bir izin kaydı var"* girdisi çağıranın
   işidir ve yalnız izin görünümünden (`internal/domain/leave`'in `view.go`'su; tüketici tarafı arayüz) gelir. Rapor, CSV, `/v1`,
   Saatlerim ve anomali bu biti **vermez**: `/v1`, akış ve tap yolu izin tablolarını anmaz
   (`TestLeave00144_EveryLeaveNamingIsOnTheClosedList`), ledger da onları okumaz. Kart tek fonksiyonun bit girdisini yalnız
   tanımlar; ilk çağıranı M17-34'tür.
7. **Çıktı eşlemesi (Q74 cevaplandı, 2026-12-22: alanlar kalır, anlamlar rehberde iki dilde).** v1 alan silmez (ADR 0028 §8); anlamlar parity'de şöyle okunur:
   - `workedMinutes` / gün `workedMinutes`: iş gününün parity toplamı (eski *"o gün başlayan vardiyalar"* yerine iş gününe ait çiftler);
   - `openEntries`: sayılabilir punch sayısı tek olan ve açık punch'ın kaydedilen yönü `in` olan iş günleri; gün `open`'ı aynı;
   - `checkInMissing`: tek sayılı ve açık punch'ın kaydedilen yönü `out` olan iş günleri; gün `checkInMissing`'i aynı. İkisi bugünkü gibi
     ayrıktır ve toplamları açık çiftli gün sayısıdır; `complete`'in kuralı (açık ya da eksik yok, bekleyen yok, `truncated` değil)
     değişmez;
   - `awaitingMinutes`: FD-12 — parity(sayılabilir ∪ bekleyen) − parity(sayılabilir), alt sınır 0, iş günü başına;
   - `shifts`: iki ucu dolu, 0 dk olmayan parity çiftleri; `manualShifts`: bir ucu manuel olanlar (çapraz alan genişletmesinin 0 dk
     çifti sayılmaz);
   - **Zincirin altı çıkış sınıfı ve `Totals.TooLong` parity'de yoktur** (HR-REF §4.3.3: azami süre yok). Rapor ve anomali ekranında
     bu sayaçlar anahtar açıkken çizilmez; *"Odd shapes"* listeleri yukarıdaki ikiye iner. `StartedEarlier` dikişi parity'de iş gününün
     aralığa aitliğiyle çözülür (genişletilmiş okuma).
   - Panel raporu yeni bir inceleme sayacı gösterir mi (`parity_mismatch`, `employee_direction`): hayır — iki uyarı Work Hours'un
     işidir (M17-34, M17-35); rapor saat ve açık gün sayar.
   - **Kovaya düşmeyen punch** (M17-27'nin `Unbucketed`'ı — kesimi çözülemeyen satır) sessizce düşmez: rapor, CSV ve Saatlerim kişinin
     toplamının eksik olduğunu söyler (bugünkü *"toplam eksik"* cümlesinin yanında, kendi sayısıyla); `/v1/timesheets`'te kişi
     `complete: false` olur. Grid'de M17-34'ün sayfa durumu aynı sayıyı söyler.
8. **`ledger.WeekOf` `workweek`'e bağlanır** (M17-09 notu). `report.go:667`'nin Pazartesi'yi gece yarısı `time.Date` ile kurması gece
   yarısında saat değiştiren dilimlerde pencereyi 23 saat kaydırır (M17-09 ölçtü: America/Sao_Paulo 2018-11-04, America/Havana
   2026-03-08). Parity yolu hafta ve aralığı `workweek.WeekAt` / `workweek.Date` ile kurar. **Zincir yolunda düzeltme de anahtarlıdır**:
   anahtar kapalı işletmede `WeekOf` bugünkü gibi kalır (bayt-aynılık); Malta'da iki sonuç aynıdır, fark bir testle iki dilimde ölçülür.
9. **Varlık ↔ parity farkı sayılır, düzeltilmez.** Bir kişi parity'de *"açık"* ama zincirde *"içeride değil"* görünebilir (ADR 0052 K1).
   Kart bu farkı sayan saf bir fonksiyon ve seed üzerinde bir ölçüm yazar (aynı an, aynı kişiler: zincirin *"içeride"* kümesi ile
   parity'nin bugünkü açık çiftli kişileri). Üretim sayısı M17-37'nin gölge ölçümündedir. Fark anlamlıysa varlığı parity'ye bağlamak
   **ayrı bir soru** olarak açılır; bu kart varlık okuyucularına dokunmaz.
10. **Holding.** Eş mekân satırı işverenin kişisidir; alan `coalesce(location_id, site_location_id)` (FD-19). Sahanın raporu eş personelin
    dokunuşlarını **süresiz** listeler (CLAUDE.md §9) — saat üretmez, bu kartın dışındadır. K-39'un kanıt gizleme kuralları ve
    `TestEvidenceReaders_EveryOneIsClassified`'ın envanteri değişmez; yeni sorgu o envantere sınıfıyla girer.

**Kapsam.**
- Yol seçici ve tek parity fonksiyonu (`internal/domain/ledger`; parity motoru M17-27'nin paketinden çağrılır).
- Yeni sayılabilir küme sorgusu; zincir sorgularına iptal anti-join'i (seçim 4).
- Okuyucuların bağlanması: `Hours` (rapor + CSV), `Timesheet`, `OwnHours`, `Anomalies` ve `leftOpenAt`.
- `internal/handler/api/openapi.yaml` (`:779-801`'in anlatımı, şemaların açıklamaları `:1581-1646`) ve rehberin **iki dili birlikte**
  (`docs/api/integration-guide.md` `:998-1042` ve `.tr.md`'nin karşılığı): parity'ye geçmiş işletme için anlamlar, geçiş anında geçmiş
  rakamların değiştiği, geçişin bir dönem önceden bildirildiği (tarihi M17-37 koyar). Örnekler gerçek handler'lardan basılır.
- ADR notları (tarihli): **0011** (*"düzeltme yalnız kısaltır"* parity'ye geçen işletmede düşer: yanlış punch iptal edilir, doğrusu manuel
  eklenir — ADR 0052 §5.3); **0032** (§A.5'in donması saat hesabında düşer, sütun yazılmaya devam eder; §A.6'nın altı sınıfı saat
  hesabında düşer, `resolveDirection` kalır; Faz C'nin çapası M17-33'e); **0045** (Saatlerim tek yolun okuyucusudur); **0046** (uç,
  sözleşme ve *"tek algoritma"* kalır, algoritma parity olur; alan anlamları Q74'ün cevabı); **0053** (anahtarın biçimi Q73'ün
  cevabıyla kesinleşir); **0052** (tape dördüncü varlık okuyucusu; seçim 4'ün iptal tanımı).
- **CLAUDE.md §5** (Q96 usulü: metin bu kartın commit'inde önerilir, kullanıcı onaylar, ayrı `docs(claude)` commit'iyle yazılır):
  *"Yön (in/out)"*'un son cümlesi (rapor zinciri yerine parity + okuma anı iş günü; yön eşleştirmeyi belirlemez, yalnız 5 dk
  istisnasında, gün modalının görüntü eşleştirmesinde ve iki uyarıda okunur; varlık okuyucuları — tape dahil — yönle kalır);
  *"Unutulan çıkış"* / *"Unutulan giriş"* (açık kayıt = parity'nin açık çifti; altı sınıf saat hesabında yok; talep kartı cümlesi
  M17-33'te). Metin **anahtarlıdır**: emsal ADR 0032 §A.8 ve §5'in *"İş günü kuralı yalnız yayın anahtarı … etkinken uygulanır"*
  cümlesi.

**Dokunulan dosyalar ve tablolar.** `internal/domain/ledger/` (`report.go`, `timesheet.go`, `ownhours.go`, `anomaly.go`, yeni yol
dosyası), `db/queries/transactions.sql`, `db/queries/anomalies.sql`, `internal/store/` (`make gen`), `internal/handler/api/openapi.yaml`,
`docs/api/integration-guide.md` + `.tr.md`, `cmd/tappa` (wiring), `internal/config` (Q73 (b) seçildi, 2026-12-22; anahtarın okuyucusu M17-29'da
doğdu, burada biçim kesinleşir), `docs/adr/0011…`, `0032…`, `0045…`, `0046…`, `0052…`, `0053…`. Tablo yok; migration yok.

**Kabul kriterleri.**
- **Anahtar kapalıyken bayt bayt aynı:** `TestHoldinglessPanels_AreByteIdenticalToTheGolden`, `TestHoldinglessViews_AreByteIdenticalToTheGolden`
  ve `TestTimesheets_TheWeekIsThePanelReportsWeek` değişmeden yeşil; Saatlerim'in ve anomali ekranının mevcut testleri değişmeden yeşil.
  Ayrıca bir test aynı fikstürü anahtar kapalı ve açık okur: kapalı çıktı bugünkü gövdeyle aynı, açık çıktı parity'nin beklenen değeri.
- **Kovaya düşmeyen punch:** kesimi bozuk bir kişinin punch'ı raporda *"toplam eksik"* diye söyleniyor, `/v1`'de `complete: false`;
  hiçbir okuyucu onu sessizce düşürmüyor.
- **Tek yol:** anahtarı yalnız seçim 1'in kapalı listesi soruyor (go/ast taraması, pozitif kontrollü); `accumulate`'i
  parity yolunda hiçbir okuyucu çağırmıyor; aynı fikstürde rapor, CSV, `/v1` ve Saatlerim aynı kişi-gün dakikasını veriyor (dört okuyucu,
  tek beklenen değer).
- **Sayılabilir küme:** iptal edilmiş satır iki yolda da ne hesapta ne ham sayıda; bekleyen `flag` ham ve bekleyen sayıda, hesapta değil;
  reddedilmiş `flag` ham sayıda, bekleyende değil; practice, `reject`, `ignored` hiçbir sayıda değil. Her biri ayrı vaka, mutasyonla
  (süzgeç kaldırılınca kırmızı). M17-29'un bedel vakası (iptal saati artırır: 510 → 540 dk; 4 sa → 5 sa) burada bu kartın sayılabilir
  küme okuyucusundan uçtan uca yinelenir.
- **Genişletilmiş okuma:** Pazar 22:00 giriş, Pazartesi 03:00 çıkış (kesim 05:00) Pazar'ın iş gününde ve haftanın içinde; aralığın
  ilk gününden önceki akşamın çıkışı aralığa girmiyor.
- **Okuma anı iş günü:** `business_day_start`'ı farklı olan bir satır parity yolunda çözücünün gününe kovalanıyor; zincir yolunda
  değişmiyor.
- **Q74 eşlemesi** (Q74 cevaplandı, 2026-12-22): `openEntries` ve `checkInMissing` ayrık, toplamları açık çiftli gün sayısı; `awaitingMinutes`
  FD-12'nin tanımı (bekleyen bir manuel çıkış açık bir günü kapatırsa sayı o çiftin dakikası); `shifts` 0 dk genişletme çiftini saymıyor.
  OpenAPI ve rehber örnekleri gerçek handler'lardan basılıyor; `TestGuide_TheTwoLanguagesAreOneDocument` yeşil; sözleşme farkı sayacı
  bilinçli güncellendi (`TestGuide_CarriesAll32ContractDifferences`: sayı otuz bire otuz ikinci madde eklenerek yazıldı).
- **Varlık okuyucuları değişmedi:** `floorAt`, `tapeAt`, `presence.go`, `PredictDirection` ve `decide.go:795`'in diff'i boş; fark ölçümü
  (`presenceGapAt`, ürün dosyası `presencegap.go`) seed'de koşar ve sayıyı CI logunda basar (`TestPresenceGap_MeasuredOnTheFixture`);
  M17-37 sayıyı logdan okur (üçüncü göz B6).
- **`WeekOf`:** Sao Paulo ve Havana'nın ölçülen günlerinde parity yolunun haftası yerel Pazartesi gece yarısından başlıyor; anahtar
  kapalıyken zincir yolunun haftası bugünkü değer.
- **Kapsam:** kapsam dışı lokasyonun punch'ı şube okuyucusunun parity çıktısında yok; sorgu süzgeci sınırdan önce (bir vaka, mutasyonla).
- **ADR notları** ve §5 metni önerildi; §5 kullanıcı onayından sonra ayrı commit'te.

**D testleri.** WH ve RW **uçtan uca**: M17-27'nin saf vakalarından seçilmiş birkaçı (WH-04 çapraz alan, WH-14 boş alan, RW-xx bir uyarı
vakası) gerçek Postgres'te, tek yol üzerinden; satır adları vaka kimliğini taşır.

**Tuzaklar.**
- **Bayt-aynılığı yalnız golden'lı yüzey kanıtlar.** Golden'ı olmayan okuyucular (Saatlerim, anomali) için "aynı" mevcut testlerin
  değişmeden geçmesi ve kapalı/açık ikiz vakasıdır; kart bunu adlandırır, iddia etmez.
- **`/v1` tüketicisi rakamın değiştiğini görür.** Geçmiş haftalar da yeniden okunur (ADR 0052 §5.5); rehber notu en az bir bordro
  dönemi önceden (M17-37). Alan anlamı Q74 cevaplanmadan yazılmaz.
- **Zincir sorgusunun metni değişince plan değişir.** İptal anti-join'i `ListWorkedShiftEvents`'in planını etkileyebilir; API-8'in
  ölçümü (çıplak parametre) yeniden yapılır, `EXPLAIN` seed'de okunur.
- **İki dil birlikte değişir**; parite testleri yapıyı ve sayıları sayar.
- **Anahtarı ikinci bir yerde sormak** iki algoritmayı aynı sayfada gösterir (ADR 0052 §6). Tarama bunun içindir.
- **`ownhours.go`'nun claim satırları** (`ownClaim`, `:251`) talep durumunu okur, saat değil; M17-33'ün çapası değişse de bu kart onlara
  dokunmaz.

**Kapsam dışı.** Work Hours grid'i ve görünüm modeli (M17-34); talep kartının çapası (M17-33); varlık okuyucularını parity'ye bağlamak
(ayrı soru, ölçüme bağlı); zincir okuyucusunun kaldırılması (*Sonra*); Fixed/Overtime (Faz E); işletmelerin anahtarının açılması
(M17-37, kullanıcı kararı).

## M17-33 — Talep kartı parity'de

- **Bağımlılık:** M17-32 (tek yol, anahtar); M17-31'in `internal/domain/claim/decide.go` değişikliği (`Hold`, `Within`'in kancası) —
  bu kart `decide.go`'ya dokunmadan önce onun üstüne yeniden taban alır (*Liste düzeltmesi* 7). **Q64 (a) cevaplandı (kullanıcı, 2026-12-22; üretim teyidi alındı — özellik üretimde kapalı kalır, parity listesi boş; açılması ayrıca sorulur)**: ortak dal kapısı kalktı, üretim kapısı M17-37'de; Q101–Q108 (kartın hazırlığında açıldı, *Açık sorular* #42–#49) cevaplandı (koordinatör, 2026-12-22, kullanıcının verdiği yetkiyle; önerilerin hepsi) (Q64 için: ADR 0052 açık konu 3; CLAUDE.md §9 — sonuç ekranının ne zaman
  soru sorduğunu değiştirir): kart Q64'ün önerisi (a) ile yazılır ve Q64 cevaplanmadan birleşmez (Faz D başlığının kuralı);
  **hiçbir işletmenin anahtarı Q64'ten önce açılmaz** (M17-37). ADR 0053 kabul edilmiş olmalı.
- **Kırmızı çizgi:** §4.6 (talep kayıt değildir; saati yalnız onayın manuel satırı yazar), §9 (sonuç ekranı kutsal; metin değişmez).
- **Araç:** — · **Mercek: iki** (çalışanın sonuç ekranı ve uygulamanın talep yüzeyi; kararın yeniden doğrulaması)
- **Commit:** `feat(claim): anchor the claim card on the parity day`

**M17-32'den devir (2026-12-22, üçüncü göz B1).** Çapanın günü tek yoldan gelir: `ledger.ParityDays(punches []ledger.ParityPunch, cutoffs map[uuid.UUID]workweek.CutoffOf, rng workweek.Range, zone *time.Location, leave func(uuid.UUID, workweek.Date) bool) (map[uuid.UUID]parity.Result, error)` ve
`ledger.CountableClass`; talep kümesi (Q107 (b): bekleyen dokunulmuş sayılır) sınıf eşlemesinin adlandırılmış bir varyantıdır, ikinci bir
kopya değil. Kendi `parity.Compute` çağrısı ve sınıf eşlemesi kalkar.

**Amaç.** Eksik yarı talebinin (ADR 0032 Faz C) **çapasını** parity'ye geçen işletmede parity'nin açık çiftinden okumak. Bugün çapa yön
zincirindendir: `claim.Chain.ClassOf` ve `Missing` (`internal/domain/claim/chain.go:116-128`, `:140`) `tap.ClassifyCheckout`'la sınıflar.
Parity'de *"açık"* olan, tek sayılı bir iş gününün son punch'ıdır ve onun kaydedilen yönü parity rolüyle çelişebilir. Zincirle çıkan bir
kart, parity'nin *"tamam"* dediği bir gün için soru sorabilir ya da tersi olur (m17-ik *Geçiş sırası* 5).

**Çapayı okuyan yüzeyler (ölçüldü, `bd3146a9`).** Hepsi aynı `claim.Service`'tir; çapa tek yerde değişir:
- tarayıcının sonuç ekranı kartı: `internal/handler/claim.go:121` → `Service.Offer` (`internal/domain/claim/offer.go:39`);
- uygulamanın talep listesi (ADR 0050 K-1): `internal/handler/appclaims.go:146`, `:306` → `Service.Open` (`open.go:56`);
- gönderim ve kişinin kilidi altında yeniden doğrulama: `Service.Submit` (`submit.go:69`);
- müdürün kararındaki yeniden değerlendirme: `evaluate` (`internal/domain/claim/decide.go:123`);
- pencere (ADR 0032 §C.3): `Chain.WindowOf` (`chain.go:251`), zincirin okunduğu yer `readChain` / `chainAround` (`claim.go:331`, `:361`);
- anomali ekranının bekleyen talep işareti (`markPendingClaims`, `internal/domain/ledger/anomaly.go:1076`) çapanın kimliğini okur, sınıfı
  değil.

**Kart seçimleri.**
1. **Çapanın tek sorusu bir fonksiyondur ve yolu M17-32'nin seçicisinden alır.** Anahtar kapalı işletmede `Chain.ClassOf` / `Missing`
   bugünkü gibidir ve sonuç ekranı bayt bayt aynıdır. Anahtar açıkken aynı soru parity'nin gün kovasından cevaplanır; `Offer`, `Open`,
   `Submit` ve `evaluate` aynı fonksiyonu çağırır (ikinci kopya yok). `claim.Service` anahtarı kendisi sormaz; seçici enjekte edilir.
2. **Q64'ün önerisinin parity dilindeki hâli** (ADR 0052 açık konu 3). Tek sayılı bir günde açık punch'ın parity rolü her zaman `in`'dir
   (son indeks çifttir). Bu yüzden öneri şuna iner:
   - (i) gün tek sayılı ve açık punch'ın kaydedilen yönü `in` → *"çıkış eksik"* kartı (*"What time did you leave?"*);
   - (ii) gün tek punch'lı ve kaydedilen yönü `out` → *"giriş eksik"* kartı (çıkışı adlandıran cümle ve *"What time did you come in?"*);
   - (iii) öteki her durum (üç ya da daha çok punch'lı tek sayılı günün açık punch'ı `out`; çift sayılı gün) → kart yok; gün müdürün
     inceleme paneline kalır (M17-34/M17-35'in uyarıları).
   - **Kullanıcının seçebileceği öteki kol:** (b) kart her tek sayılı günde, kaydedilen yönden bağımsız *"çıkış eksik"* sorar. Bedeli:
     çalışan bir `out` kaydının ardından *"ne zaman çıktın?"* sorusunu görür (§9 — sonuç ekranının anlamı). Kart (a)'yı yazar; Q64 (b)
     seçilirse yalnız çapa fonksiyonunun koşulu değişir (seçim 1'in tek fonksiyonu).
3. **K4, gösterim sayısı, metin ve tek düğme değişmez** (CLAUDE.md §9; ADR 0032 §C.1). Değişen yalnız kartın **koşuludur**.
4. **Pencere.** Talebin adlandırabileceği an (ADR 0032 §C.3) parity'de iş gününün iki ucuyla (M17-28'in çözücüsü, sunucuda) ve açık
   punch'ın komşularıyla sınırlanır; gün dışına düşen saat 400'dür. Zincirin `StillClosable` kuralı (`chain.go:173`) parity'de *"bir
   dokunuş şimdi bu günü kapatır mı"* sorusuyla yeniden yazılır: açık gün hâlâ bugünün iş günüyse kart çıkmaz (çalışan dokunabilir).
5. **Onayın yazdığı satır değişmez.** Onay `manual.Recorder.Within` ile tek manuel satır yazar (CLAUDE.md §5); parity'de bu satır günü
   çift sayılıya tamamlar. Şube talebi onaylayamaz (Q66 (a)), ret her kipte; M17-31'in kilidi talep kararını kilitli haftada reddeder
   (FD-6) — bu kart kilide dokunmaz, sırayı M17-31 yazar.
6. **Kararın yeniden değerlendirmesi** (`evaluate`) karar anındaki yolu okur. Talep zincirde açılıp işletme parity'ye geçtikten sonra
   karar verilirse soru parity'ye sorulur; çapa artık talep almıyorsa karar *"no longer applies"* sınıfıyla reddedilir (bugünkü sınıf;
   kart adını ölçer) ve hiçbir satır yazılmaz.
7. **Uygulama (ADR 0050 K-1) ve tarayıcı aynı çapadır.** `Open`'ın K4'süz kuralı (`open.go:7`) aynen kalır.

**Kapsam.** `internal/domain/claim/` (çapa sorusu, pencere, `evaluate`), `internal/domain/ledger` (gün kovasının talep için okunması —
M17-32'nin fonksiyonu), handler'lar yalnız wiring; ADR 0032'ye tarihli not (Faz C'nin çapası parity'de); ADR 0050'ye not (K-1'in çapası);
**CLAUDE.md §5** *"Unutulan çıkış"* / *"Unutulan giriş"*'in talep cümleleri ve gerekirse §9'un talep kartı cümlesi (Q96 usulü; metin
kullanıcının onayıdır).

**Dokunulan dosyalar ve tablolar.** `internal/domain/claim/{chain.go,offer.go,open.go,submit.go,decide.go,claim.go}`,
`internal/domain/ledger/` (yalnız okuma girişi), `cmd/tappa` (wiring), `docs/adr/0032…`, `docs/adr/0050…`. Tablo yok; migration yok.
Şablon yok: kartın metni ve biçimi değişmez.

**Kabul kriterleri.**
- **Anahtar kapalı:** talebin mevcut testleri (`internal/domain/claim/*_test.go`, handler'ın talep kartı testleri, sonuç ekranı
  golden'ları) değişmeden yeşil.
- **Anahtar açık, (a) kolu:** (i), (ii), (iii) birer vaka; ayrıca bir zincir/parity ayrışma vakası: zincirin talep verdiği ama parity'nin
  çift saydığı gün (kart yok) ve tersi (kart var).
- `Offer`, `Open`, `Submit` ve `evaluate` aynı fikstürde aynı cevabı veriyor (dört giriş, tek beklenen değer); biri ikinci kopyaya
  dönerse kırmızı (mutasyon).
- Pencere: iş gününün iki ucu dışındaki saat 400; açık gün bugünün iş günüyse kart yok.
- Karar anında yol değişmişse talep yazmadan reddediliyor (satır sayısı 0).
- Sonuç ekranının metni, düğmesi ve K4'ü değişmedi (şablon diff'i boş).

**D testleri.** — (SC-01…07 müdürün önerilen girişidir, M17-35; çalışanın talebi değildir. İkisi aynı *"giriş eksik"* gününe bakar ama
kuralları ayrıdır: öneri planlı vardiyadan saat önerir, talep çalışana sorar.)

**Tuzaklar.**
- **§9.** Kartın çıkış koşulu sonuç ekranının davranışıdır; Q64 cevaplanmadan uygulama yazılmaz.
- **Çapa ile görüntü eşleştirmesi karışmamalı.** Gün modalının görüntü eşleştirmesi kaydedilen yönle çizer (K1); talebin koşulu ise parity
  günüdür. İkisi aynı gün için farklı *"yetim"* gösterebilir; kart bunu bir vakayla adlandırır.
- **Geçiş anında açık talepler.** Anahtar açıldığında bekleyen talepler zincirle açılmıştır; seçim 6 onları karar anında yeniden sorar.
  Duyuru (M17-37) bunu söyler.

**Kapsam dışı.** Talep kartının metni, tasarımı ve düğmeleri (§9, değişmez); müdürün önerilen girişi (M17-35); personelin uygulamada
talep etmesinin genişletilmesi (Q72, M17 dışı); `/v1` talep onayı (Faz F).

## M17-34 — Work Hours grid'i

**Bağımlılık:** M17-31 (kilit, görüntü, geç kayıt sayacı, kilit öncesi liste), M17-32 (tek hesap yolu okuyucusu ve yayın anahtarı
biçimi), M17-27 (motorun gün kovası, uyarıları, `Awaiting`), M17-28 (okuma anı iş günü), M17-10 (`workhours.unit`), M17-16 (birim
seçicinin emsali), M17-20/M17-23 (izin görünümü, `DayLabels`), ADR 0053 kabul edilmiş olmalı. **Renkler ADR 0052 K4'tür** (kullanıcı
kararı 2026-12-09; Q97 cevaplandı — koordinatör, 2026-12-22): kaynağın renk aileleri WCAG'a göre ayarlanmış tonlarla, çalışılan saat çipi
palette (*Tuzaklar*, Kabul 13). · **Kırmızı çizgi:** §4.3 (okur, yazmaz), §4.5
(kapsam sorguda; RLS), §4.6 (bekleyen ve `flag` satırları ham sayıda görünür, kaybolmaz) · **Araç:** skill `tappa-brand`, agent
`tappa-security-auditor` · **Mercek:** iki · **Commit:** `feat(workhours): draw a unit's week of worked hours`

**M17-32'den devir (2026-12-22, üçüncü göz B1).** Grid'in günleri tek yoldan gelir: `ledger.ParityDays(punches []ledger.ParityPunch, cutoffs map[uuid.UUID]workweek.CutoffOf, rng workweek.Range, zone *time.Location, leave func(uuid.UUID, workweek.Date) bool) (map[uuid.UUID]parity.Result, error)`, sınıf
`ledger.CountableClass`, anahtar `(*ledger.Reader).UsesParity` (kapalı listeye bir satır). İzin bitleri `leave` argümanıyla geçer
(`LeaveInView`); `Days[].Areas` ve `Warnings` motorun çıktısıdır.

**Amaç.** Bir birimin bir ISO haftasında kimin ne kadar çalıştığını, sunucunun hesapladığı rakamlarla, salt okur bir grid olarak çizmek.
Grid merkezin ve şubenin ortak sayfasıdır; hücre gün modalını (M17-35) açar. Faz D'de grid **Total** taşır; Fixed / Overtime / Planned
/ Difference ve sütun menüsü Faz E'dedir (M17-39; *Liste düzeltmesi* madde 4, FD-17).

**Kart seçimleri.**
1. **Rota ve sınıf.** `GET /admin/work-hours` (birim + hafta sorgu parametreleri, Shifts'in `?unit=`/`?week=` biçimi —
   `internal/handler/shifts.go:150-165`) ve birim seçimini saklayan `POST`; ikisi `scopeScoped` (`internal/handler/scope.go:94`, `:134`
   listeleri), karar `ActWorkHours` (`internal/permission/permission.go` eylem listesi). Sayfa yalnız yayın anahtarı açık işletmede vardır
   (FD-1): anahtar kapalıyken rota 404, sekme çizilmez — böylece anahtarsız işletmenin paneli bayt bayt aynı kalır.
2. **Sekme.** `pages.TabWorkHours`, Shifts'in hemen ardından (`web/templates/pages/adminview.go:384`'ün *"operasyonel koşunun son
   satırı"* gerekçesi Work Hours için de geçerli: vardiya sırasında okunur). Sekme anahtar ve okuyucu varken çizilir (`ShiftsOnly`'nin
   deseni).
3. **Birim seçici** Shifts'inkiyle aynı okuyucudan (`shifts.Service.Units`, `internal/domain/shifts/grid.go:160`; kapsam sorgunun
   içinde) ve M17-10'un `PrefWorkHoursUnit` tercihinden (`internal/adminauth/preferences.go:59`; saklı birim yalnız bugün izin
   verilirse sunulur). Kapsam dışı `?unit=` ile var olmayan birim aynı 404 (`problemShiftUnit`'in deseni, `shifts.go:120`, `:199-205`);
   seçilen birim matrise yeniden sorulur (`shifts.go:215-219`'un `ActShiftRead` emsali, burada `ActWorkHours`).
4. **Satır kümesi** (HR-REF §4.3.6) M17-31'in `workhours.Rows`'udur (*Liste düzeltmesi* 13; M17-31 seçim 4): haftanın Pazartesi'sindeki
   tarihli ev kadrosu ∩ istihdam penceresi ∪ haftada bu birime düşen ham satırı (FD-10) olan kişiler. Bu kart kümeyi yeniden kurmaz,
   yalnız çizer. Ev birimi farklı olan satır ziyaretçidir (`shift-visitor` etiketi, `web/static/css/input.css:2314`); ev birimi olmayan
   satır ev sayılır (PAGES §B.5.1).
   **Kapı ve punch kümesi — tek kural (M17-35 ve M17-36 de bunu okur).** Okuyucunun kapısı *birim görünümde* (`ActWorkHours`, seçim 3)
   + *kişi `workhours.Rows`'ta*; punch'lar `UnitOf` kuralıyla okunur (seçim 5). Raporun kapsam yüklemi (`db/queries/anomalies.sql:158`:
   punch'ın lokasyonu **ve** kişinin profil şubesi kapsamda) bu okuyucuda **yoktur**: o yüklem ziyaretçi satırını (profili başka şubede)
   ve ev kişisinin elsewhere dakikasını (Q99 (b)) düşürürdü. Rapor, CSV ve `/v1` okuyucuları yüklemlerini korur (M17-32 seçim 3); Work
   Hours okuyucusu ayrı, kapsamlı bir giriştir. **Adlandırılmış genişleme:** şube, profili kendi kapsamında olmayan bir kişinin bu
   birimdeki punch'larını görür. Emsal M17-16'dır (Shifts'in ziyaretçi satırı ve sınırlı alanları;
   `TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract`); elsewhere yalnız dakika ve ad taşır (Q99 (b)).
5. **Bir punch'ın birimi** M17-31'in `workhours.UnitOf`'udur (Q98 (a), cevaplandı — koordinatör, 2026-12-22; kilit birimiyle aynı soru, FD-7). Sonucu: punch
   birimin lokasyonunda ve kişinin o Pazartesi'deki ev birimi o birimse o birimindir; ev birimi o lokasyonda değilse lokasyonun kendi
   biriminindir (`department_id` NULL). Bu yüzden departman biriminin grid'inde ziyaretçi satırı yoktur; ziyaretçiler lokasyon
   biriminde görünür. Profildeki `department_id` damgası okunmaz (M17-08 tuzağı).
6. **Hücre önceliği** (PAGES §B.5.3; *punch izni geçer*, Q70): (1) birimin dakikası > 0 → süre çipi; (2) 0 dk ve görünümdeki canlı izin
   kaydı günü kapsar → izin rozeti (`DayLabels`'ın etiketi, `internal/domain/leave/labels.go:63`; bekleyen ` ⏳`, iptal ve reddedilmiş
   çizilmez); (3) aksi `—`. Yalnız bekleyen punch'ı olan gün `0h 0m` + dolu köşe rozeti (motorun boş kovası, M17-27 seçim 10).
7. **Köşe rozeti** (PAGES §B.5.3): ham sayı > 0 iken; ton önceliği bekleyen var › ham sayı ≠ 2 ve ≠ 4 › normal. Ham sayı FD-10'un ham
   kümesidir (iptal, `reject`, `ignored`, practice yok). Sayılar sunucudandır; ≠ 2/4 kararı çizimde (PAGES §B.12).
8. **İnceleme halkası:** motorun iki uyarısından (`parity_mismatch`, `employee_direction`) ya da Q70 işaretinden (`leave_on_punched_day`,
   FD-11) biri günde varsa. Q70 işaretini motor yalnız çağıranın *"görünümde canlı kayıt var"* bitiyle üretir (FD-11, Y2a); görünüm dışı
   kaydın punch'lı günü uyarısız ve izinsiz çizilir.
9. **Elsewhere kutusu** (HR-REF §4.3.5, PAGES §B.5.4): yalnız ev satırında, `elsewhere(d) = tam(d) − kapsamlı(d)`, ≤ 0 gün yok; alan
   adları tekilleştirilmiş, sıralı. Eş mekânın adı yalnız `holding_site_locations` ile (`internal/db/holding.go:266`; okuyucu kesilirse
   `ErrHoldingSiteLocationsTruncated`, `:290` → ad yerine *"Elsewhere"*, rakam yine çizilir). Elsewhere dakikası hiçbir toplama girmez.
10. **Şubenin elsewhere'i** (Q99 (b), cevaplandı — koordinatör, 2026-12-22; kişisel veri için en dar görünüm): şube görünümlü okuyucu ev kişisinin kapsam dışı lokasyondaki **dakikasını ve
    lokasyon adını** görür (bugün ziyaretçinin ev birimi adı da şubeye görünür, M17-16 sınırlı alanları); o punch'ların satırlarını
    görmez — gün modalının elsewhere kipi o lokasyon kapsam dışıyken liste yerine bir cümle çizer (M17-35 seçim 9). Gerekçe: bugünkü
    rapor şubeye yalnız kapsam lokasyonundaki punch'ı gösterir (`db/queries/anomalies.sql:158`'in yüklemi). **Kart düzeltmesi
    (2026-12-22, güvenlik merceği):** Q99 (b) yalnız işletmenin kendi lokasyonları; şube görünümünde eş mekân yok (koordinatöre
    bildirildi). Şube görünümü eş mekânın ne dakikasını ne adını taşır (M17-04: şube eş punch'ını okumaz; GRP-1 2026-12-09); kilitli
    haftada görüntünün elsewhere dakikası merkezindir, şube canlı ve kendi mekânlarının kutusunu çizer. Merkez ikisini de tutar.
11. **Ziyaretçi satırı** yalnız bu birimin punch'larıyla çizilir; izin rozeti, Q70 işareti ve elsewhere kutusu taşımaz (M17-16
    emsali; Faz C devir notu). Sınırlı ziyaretçinin (görünüm dışı ev birimi) id'si izin okuyucusuna gitmez (`TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract`'ın kuralı).
12. **Sıralama** Total azalan, eşitlikte ad (panelin ad karşılaştırması), sonra kişi id'si — belirlenimci (PAGES §B.14/7).
13. **Kilit.** Satırın kilit bayrağı kişinin **ev biriminin** o haftaki kilididir (PAGES §B.6, HR-REF §4.3.6); ziyaretçi bu birim kilitli
    diye salt okur olmaz. Merkezde araç çubuğunda *Lock / Locked* düğmesi (`aria-pressed`), basış bir **onay adımı** açar: hafta, birim ve
    M17-31'in kilit öncesi listesi (tek tanımı M17-31 seçim 13'tedir; bu kart onu çizer, kendi listesini yazmaz — PAGES §B.14/1–2). Onaylanınca M17-31'in kilit/açma yazması. Şubeye düğme çizilmez (FD-15),
    sayfa düzeyinde kilit bandı çizilir (PAGES §B.14/8). Kilitli haftada bant geç kayıt sayacını söyler (FD-4).
14. **Görüntüden okuma** (ADR 0053 §2.2'nin tek kuralı; M17-31'in `worklock.Figures`'ı). Kilitli haftada grid'in dakika rakamları
    (kapsamlı dakika, elsewhere dakikası, satır ve footer toplamları) görüntüden okunur; rozetler, inceleme halkası, izin rozetleri ve
    kilit bayrağı canlıdır (FD-3). Görüntüde olmayan ama geç satırı olan kişi canlı hesapla çizilir, satırda *"not in the locked figures"*
    işareti taşır ve **footer toplamına girmez** (footer kilit anının toplamıdır); geç kayıt bandı bu kişilerin satırlarını da sayar.
15. **Kovaya düşmeyen punch** (M17-27'nin `Unbucketed`'ı; M17-32 seçim 7): haftada kesimi çözülemeyen satır varsa sayfa üstünde tek
    bir durum satırı *"{N} records couldn't be placed in a work day — the totals are incomplete."* (kendi metnimiz) çizilir; rakamlar
    yine çizilir.
16. **Rakamlar sunucudan, toplamlar çizimde değil handler'da.** PAGES §B.12 footer toplamını istemciye bırakır; Tappa'da betik
    hesap yapmaz (shifts.js'in ilkesi, `web/static/js/shifts.js:9-13`): günlük footer ve genel toplam görünüm modelinde toplanır.

**Kapsam.**
- Yeni domain okuması (M17-31'de doğan `internal/domain/workhours` paketine, saf olmayan okuyucu; satır kümesi ve punch'ın birimi
  `Rows`/`UnitOf`'tan, aritmetiği M17-27'nin motorundan ve M17-32'nin okuyucusundan
  alır, ikinci eşleştirme yazmaz). Girdi: tenant, birim, hafta, görünüm (`permission.View`), okuyucu aktör. Çıktı PAGES §B.11'in
  alanlarını karşılar: satır (kişi, kod, ad, pozisyon, ev birimi adı, ziyaretçi bitı, kilit bayrağı, gün hücreleri, toplam, elsewhere
  günleri ve toplamı), gün hücresi (tarih, dakika, ham sayı, bekleyen sayı, uyarılar, izin etiketi), birim-hafta kilidi (aktör adı,
  an), geç kayıt sayısı. Planlı vardiya ve kontrat alanları Faz E'de eklenir.
- Okumalar tek okuma işleminde (izin okuyucusu `DayLabels` grid'in kendi işleminde — `grid.go:133-139`'un gerekçesi: ikinci bağlantı
  havuzu aç bırakır).
- Okuma sınırı: ±24 sa genişletilmiş pencere (HR-REF §4.3.2) ve satır tavanı `ledger.ReportEventCap` (`internal/domain/ledger/report.go:128`);
  aşılırsa grid kısmi rakam çizmez, *"too many records to draw this week"* hata durumu (503 değil, açıklayan 200) — rakamın eksik olduğunu
  söylemeyen bir grid §4.6'nın ruhuna aykırıdır.
- Sayfa durumları PAGES §B.4 sırasıyla: birim seçilmedi (seçici açık, grid boş — M17-10 devir notu), hata (*Try again*), boş birim, kısmi
  hata (izin okunamadı: rozetler eksik cümlesi; Faz D'de Fixed/Overtime yok, cümle yalnız rozetleri anar), kilitli hafta.
- Dar ekran (PAGES §B.2): araç çubuğu alt alta, yatay kaydırma ve *"Scroll sideways for the other days"* ipucu (kendi metnimiz), ad sütunu yalnız masaüstünde
  yapışkan, dokunma hedefleri ≥ 44 px.
- Erişilebilirlik (PAGES §B.10): her hücre gerçek `<button>` (ad, gün, değer, *"{n} to review"*); dekoratif işaretler `aria-hidden` +
  ekran okuyucu metni; bant `role="alert"` değil `role="status"` (sayfa yüklemesinde okunur, eylem hatası değildir).
- Hücre `hx-get` ile M17-35'in gün modalını getirir; M17-35 gelene dek hücre düğme değildir (kart sırası (5) → (6); M17-35 düğmeyi açar).

**Dokunulan dosyalar ve tablolar.** `internal/domain/workhours/*` (paket M17-31'de doğar — `rows.go`; bu kart grid okuyucusunu ekler) ·
`internal/handler/workhours.go` (yeni) · `internal/handler/scope.go`
(envanter) · `web/templates/pages/workhours.templ` (yeni) + görünüm modeli · `web/templates/pages/adminview.go` (sekme) · `web/static/css/input.css`
(çip, rozet, halka, elsewhere kutusu) · `tailwind.config.js` (`hrLabel` bloğu), `internal/brand/labels.go` ve yeni WCAG testi (K4) ·
`internal/handler/dashboard_test.go:1217` (`hrLabelTemplates`'e `pages/workhours.templ` **bilinçli**
eklenir — izin rozetleri) · `db/queries/workhours.sql` (yeni; kadro, punch penceresi, kilit ve görüntü okumaları) · `cmd/tappa` wiring. Yazılan
tablo yok; migration yok.

**Kabul kriterleri.**
1. Anahtar kapalı işletmede rota 404, sekme yok; panel sayfaları anahtarsız işletme için bayt bayt aynı
   (`TestScopeGolden_OwnerAndHeadOfficeAnswerAsBeforeTheCard`, `TestHoldinglessViews_AreByteIdenticalToTheGolden` yeşil kalır).
2. Rota envanterde `scopeScoped`; kapsam dışı birim ve var olmayan birim aynı 404 gövdesi; matris `ActWorkHours`'u reddeden aktöre 404.
3. `Selected == false` iken grid boş, seçici açık (M17-10 devir notu; bir test).
4. Satır kümesi M17-31'in fonksiyonundan: Pazartesi'deki ev kadrosu ∪ birime düşen ham satırı olanlar; istihdam dışı kişi yok; punch'sız
   ziyaretçi yok; departman biriminde ziyaretçi yok; taşıma haftasında kişi Pazartesi'deki biriminde. **Kapı kuralı (seçim 4, yeni
   test):** aynı fikstürde şubenin U grid'i merkezin U grid'iyle Q99 (b)'nin alanları dışında aynıdır (satırlar, rakamlar, ziyaretçiler;
   fark yalnız elsewhere kutusunun gün modalına açtığı listededir); profili kapsam dışı ziyaretçinin satırı şubede de çizilir; ziyaretçinin
   gün modalı yalnız U'nun punch'larını listeler (M17-35 Kabul 1).
5. EW-01…05 (PAGES §D.5) motorun ve okuyucunun çıktısında birebir; EW-04'te kapsamlı + elsewhere = tam toplam.
6. Hücre önceliği: punch'lı izin günü süre çipi + inceleme halkası (kayıt görünümdeyken). **Y2a:** aynı gün, kayıt görünüm dışındayken
   (başka şubenin kaydı, şube okuyucusu) hücre uyarısız ve rozetsiz; pozitif kontrol: kayıt görünüme girince uyarılı.
7. Bekleyen izin ⏳ ile; iptal ve reddedilmiş izin çizilmez; ziyaretçi satırı izin rozeti taşımaz.
8. Köşe rozetinin üç tonu ve önceliği; yalnız bekleyenli gün `0h 0m` + dolu rozet.
9. Elsewhere: eş mekân adı yalnız `holding_site_locations`'tan; okuyucu kesilince ad *"Elsewhere"*, rakam aynı. Şube okuyucusu kapsam dışı
   lokasyonun dakikasını ve adını görür, punch satırını görmez (Q99 (b)).
10. Sıralama Total azalan, ad, id — iki koşuda aynı.
11. Kilitli hafta: rakamlar görüntüden (canlı veri değiştirildikten sonra grid kilit anının rakamını çizer); rozetler canlı; bant geç kayıt
    sayısını söyler; ziyaretçi satırı kendi ev biriminin kilidini taşır; görüntüde olmayan geç kişi işaretli çizilir ve footer toplamı
    değişmez. Kovaya düşmeyen punch'lı haftada durum satırı sayıyla çizilir.
12. Kilit düğmesi yalnız merkezde; onay adımı kilit öncesi listeyi çizer; şubede düğme yok, bant var.
13. Renk (K4): inceleme halkası, bekleyen işareti ve elsewhere kutusunun yeni değerleri `hrLabel` bloğunda ve Go kopyasında
    (`internal/brand/labels.go`); her değer kendi zemininde WCAG AA'yı geçiyor (metin ≥ 4,5:1, metin dışı işaret ≥ 3:1). Yeni test
    `internal/brand/labels_test.go`'nun deseniyle yazılır (`TestHRLabels_EveryPairReachesAA`, `TestHRLabels_TheGoCopyEqualsTailwindConfig`
    emsali: Go kopyası config'e eşit, sapma kırmızı). Çalışılan saat çipi ve öteki yeni sınıflar palette
    (`TestBrand_NoOffPaletteColourInAnySource`, `TestPalette_TheGoCopyEqualsTailwindConfig`); istisna değerleri yalnız `hrLabelTemplates`'teki
    şablonlarda (`TestBrand_TheHRLabelExceptionStaysInItsSlots`). CLAUDE.md §9'un İK etiketi istisnası paragrafı bu işaretlerle büyür: metin
    kart commit'inde önerilir, kart birleşirken ayrı bir `docs(claude)` commit'iyle yazılır (Q96 usulü).
14. Okuma tavanı aşılınca grid rakam çizmez, nedenini söyler.

**D testleri.** EW-01…05 (PAGES §D.5). WH/RW vakaları M17-27'nin; bu kart onları uçtan uca grid'de bir kez daha koşmaz, yalnız EW'yi ve
Y2a'yı DB'li okuyucuda koşar.

**Tuzaklar.**
- Kapsamlı toplam, kapsamlı punch kümesinin **kendi** parity'sidir (EW-04: çapraz şube çifti her kapsamlı görünümde 0 dk'lık açık
  çifttir); tam kümenin çiftlerini birime göre süzmek EW-04'ü bozar.
- Elsewhere'in ±24 sa genişletmesi tam kümede yapılır; kapsamlı kümeyi genişletip tam kümeyi genişletmemek negatif fark üretir (EW-03 (b)).
- Hücrenin `Worked` değeri modalın footer'ının değeridir (PAGES §B.8.1): modal grid satırını yeniden okur, kendi toplamını hesaplamaz.
- İzin bitinin görünüm sorusu `view.go`'nun tek tanımından geçer (`TestLeaveView_EveryReaderAsksTheOneDefinition`); grid kendi görünüm
  süzgecini yazmaz.
- Görüntü okuması ile canlı okuma aynı işlemde: kilit bayrağı canlı, rakam görüntüden; ikisini ayrı işlemde okumak kilit anında yarış
  penceresi açar (açılmış hafta, görüntü rakamı).
- `PrefWorkHoursColumns` (`preferences.go:69`) Faz D'de okunmaz — menü M17-39'la gelir; boşta duran tercih zararsızdır.
- **Renkler K4'tür** (ADR 0052 K4, kullanıcı kararı 2026-12-09; Q97 cevaplandı — koordinatör, 2026-12-22). Kaynak inceleme halkasını
  mor, elsewhere kutusunu kesikli mavi çizer (PAGES §B.5.3–§B.5.4); palette ikisi de yoktur. K4 bu işaretlerin — inceleme halkası,
  bekleyen işareti (köşe rozetinin bekleyen tonu), elsewhere kutusu — kaynağın renk ailesini İK yüzeylerine özgü sayılı bir §9
  istisnasıyla taşımasını zaten karara bağlamıştır. Bu kart onu uygular: M17-16'nın `hrLabel` istisnası bu işaretlerle büyür
  (`tailwind.config.js`'te `colors`'ın dışındaki blok; yalnız `input.css`'in kuralları okur; yalnız `hrLabelTemplates`'teki şablonlar).
  Tonlar **WCAG'a göre ayarlanır**: kaynağın değeri kendi zemininde kapıyı geçmiyorsa aynı ailenin koyu tonu alınır; kesin değerleri
  yapıcı seçer, Kabul 13'ün testi sabitler. **Çalışılan saat çipi K4'ün kapsamında değildir ve palette kalır** (`shift-chip`'in yeşil
  tonu, `input.css:2321`). Tonlar Q97'nindir (koordinatör onayı, 2026-12-22): inceleme halkası içi boş mor `#7C3AED`; bekleyen
  rozet dolu koyu amber `#B45309` daire, beyaz `#FFFFFF` rakam; tuhaf sayı rozeti (ham kayıt 2 ya da 4 değil) 2 px koyu amber çerçeve,
  kâğıt içi, mürekkep rakam; elsewhere kutusu kesikli mavi `#1D4ED8` çerçeve ve aynı mavi yazı, içi hep kâğıt; normal rozet palettedir
  (mürekkep/%70 rakam, 1 px `line` çerçeve). Amber yazı rengi olarak yalnız ziyaretçi etiketidir ve yalnız kâğıt ya da zebra zeminde durur,
  çipin açık yeşilinde asla (4,17:1). Renk tek başına anlam taşımaz: elsewhere kutusunda hep lokasyon
  adı ya da *"Elsewhere"* yazar, halkanın ekran okuyucu metni *"{n} to review"*'dur, bekleyen işaretinin kelimesi vardır. CLAUDE.md §9
  metni Kabul 13'ün usulüyle güncellenir.

**Adlandırılmış seçim: punch izni yener** (Q70; koordinatör, 2026-12-22). Bütün kayıtları bekleyen bir izin günü izin rozetinden
önce `0h 0m` çizer: bir kayıt var ve bekliyor; kaydı olmayan izin günü rozeti çizer
(`TestWorkHours_AnAllPendingDayDrawsItsEmptyBucketBeforeTheLeaveBadge`).

**Kapsam dışı.** Fixed / Overtime / Planned / Difference ve sütun menüsü (M17-39); Week/Custom anahtarı ve dışa aktarım (M17-36); gün modalı
(M17-35); manuel kayıt ve karar düğmeleri (M17-30); ücret sütunları (M17'de yok); isme ya da *"needs review"*a göre sıralama seçeneği
(PAGES §B.14/7'nin isteğe bağlı yarısı).

## M17-35 — Gün modalı ve manuel punch diyaloğunun çerçevesi

**Bağımlılık:** M17-34 (hücre, satırın canlı değeri, kilit bayrağı), M17-29 (iptal yazması), M17-28 (iş günü yazmaları ve çözücü), M17-31
(kilit), M17-25 (`components.LeaveQuick`, `leave.QuickLeave`), M17-22 (`Mark`, `Confirm`, `Cancel`), M17-17 (diyalog betiği ve
`shiftEditLocked`), ADR 0053 kabul edilmiş olmalı. · **Kırmızı çizgi:** §4.3 (iptal yeni satırdır; düzenleme yok), §4.5, §4.6 (reddedilmiş ve bekleyen satır listede
görünür) · **Araç:** skill `tappa-brand`, agent `tappa-security-auditor` · **Mercek:** iki · **Commit:**
`feat(workhours): open a person's work day in a dialog`

**Amaç.** Grid'in bir hücresinden kişinin o **iş gününü** açmak: punch'ları (görüntü eşleştirmesiyle), uyarıları, izin bileşenini, planlı
vardiyaları, gün başlangıcını ve iptali tek diyalogda; manuel kayıt diyaloğunun yerleşeceği çerçeveyi hazırlamak (içi M17-30).

**Kart seçimleri.**
1. **İş bölümü (tablo çelişkisinin çözümü; Faz D *Liste düzeltmesi* 8).** Faz D tablosu M17-35'e *"onay, ret ve iptal; önerilen giriş"* der, M17-30'a *"onay ve ret
   düğmeleri"*. Seçim: **iptal** (M17-29'un yazması) ve önerilen girişin **hesabı ve gösterimi** bu kartta; **Approve / Reject**
   düğmeleri, önerinin **Accept** düğmesi (manuel yazma; lokasyon çıkışın lokasyonu — M17-30 seçim 9)
   ve manuel diyaloğun alanları M17-30'da. Bu kart diyalog değişimini (gün modalı ↔ manuel diyalog, üst üste değil — PAGES §B.9), footer'ın
   *"+ Add manual"* yuvasını ve tek hata satırını kurar; M17-30 yuvaları doldurur.
   **Düzeltme (2026-12-22, son kapı):** diyalog değişimi kurulmadı; `+ Add manual` mevcut manuel kayıt sayfasına bağlantıdır;
   değişim M17-30'un (M17-30 seçim 1).
2. **Rota.** `GET /admin/work-hours/day` (kişi, iş günü, birim, kip: `unit` | `elsewhere`), `scopeScoped`. Sıra bir ifşa kuralıdır: rota
   sınıfı → birim kapsamda ve `ActWorkHours` → kişi o birimin o haftaki satır kümesinde (M17-31'in `workhours.Rows`'u, seçim 4) → okumalar. Kapsam dışı
   kişi, satır kümesinde olmayan kişi ve var olmayan kişi **aynı 404** (M17-25 devir notu: `DayTypes`'ın `ErrUnknownPerson` ayrımı varlık
   kâhini olmamalı). Kart ekranından açılış (M17-36) birim yerine kişinin kendi kapısını (kart rotasının görünümü) kullanır; kip `person`.
   **Punch listesi M17-34 seçim 4'ün tek kuralıyla okunur:** `unit` kipinde liste `UnitOf`'la U'ya düşen punch'lardır (ziyaretçide yalnız
   U'nunkiler) ve raporun kapsam yüklemi (`db/queries/anomalies.sql:158`) okunmaz; `elsewhere` kipinde kapsam dışı lokasyon Q99 (b)
   ile (seçim 9).
3. **Pencere sunucudan.** Başlık iş gününün uzun biçimi; pencerenin iki ucu M17-28'in çözücüsünden (`H(D)` ve `H(D+1)`), istemci pencere
   hesaplamaz (PAGES §B.8.2). Grid'in geçirdiği saat yalnız ilk boyama tahminidir, modal onu kullanmaz.
4. **"Day starts at".** Merkezde (`ActBusinessDayWrite`) kalem → satır içi editör, iki seçim: *"only this day"* (istisna) ve *"from this day
   onwards"* (kişi geçmişine kırılma) — PAGES §B.14/4, HR-REF §4.7/4. Şubede salt okur hap + pencere ipucu (*"This work day runs from … to …
   the next day"*, FD-15). Yazma rotaları `scopeHeadOffice` (iki POST), M17-28'in domain'ine gider; bağlı yöneticinin kendi satırı M17-28'in
   kemeriyle reddedilir ve cümlesi aynen çizilir; kilitli hafta erim kontrolünün cümlesiyle reddedilir.
5. **İnceleme paneli** (PAGES §B.8.3) kendi kelimelerimizle: kaç punch incelemede, saatin sırayla hesaplandığı ve kendiliğinden
   değişmediği, sütunların kaydedilen yönü izlediği; birim kipinde *"yalnız bu birimin punch'larına göre"* cümlesi. Q70 işareti
   (`leave_on_punched_day`) burada da yalnız kayıt görünümdeyse (Y2a). Elsewhere kipinde panel yok.
6. **İzin bölümü** = `components.LeaveQuick` + `leaveQuickView` (`internal/handler/leavescreens.go:388`), `leave.QuickLeave`'in `Actual`
   tarafı (`internal/domain/leave/quick.go:35-57`); bileşenin `data-leave-result` alanı `hx-target`'tır
   (`web/templates/components/leavequick.templ:78-85`). ⏳'nin ekran okuyucu metni *"(waiting for head office)"* korunur (`:75`).
   - **Planlı etiket:** *"Planned: {label}"* + *"Confirm"* (M17-22 `Confirm`) + *"Remove"*.
   - **Punch'lı gün:** bütün düğmeler `ReasonPunched` ile kapalı (D4 devir testi) ve altında kendi metnimizle bir yardım cümlesi: gün
     punch'lı olduğu için izin işaretlenemez; punch'lar yanlışsa önce iptal edilir.
   - **Kilit:** `QuickLeave`'e `Locked` alanı eklenir (M17-25 devir notu ve 2026-12-22 düzeltmesi); kilitli haftada *Confirm*, altı
     düğme ve bekleyen ya da onaylı **gerçek** kaydın *Remove*'u kapalı, neden olarak modalın kilit cümlesi. **Planlı kaydın *Remove*'u
     açık kalır:** kayıt plan etiketidir, kilit onu durdurmaz (FD-6; M17-31 seçim 8'in kemeri geçirir).
   - **Kaydın id'si ve durumu (M17-17 devir notunun cevabı).** `EditorLeave` genişlemez, çünkü gerek yoktur: M17-25'in `QuickLeave`'i
     günün canlı kaydının id'sini ve durumunu (planlı / bekleyen / onaylı) zaten döndürür (`internal/domain/leave/quick.go:24-29`; okuma
     `PersonLeave`, `view.go`'nun tek tanımı). `EditorLeave` Shifts editörünün okuyucusudur (`internal/handler/shiftedit.go:299`) ve
     modal onu çağırmaz; ona ikinci bir id alanı eklemek aynı olgunun iki okuyucusunu doğururdu.
   - **Şube:** tek gün gönderir (M17-22 madde 14); her kapı nedeni `leave.RefusalFor`'dan geçer (`internal/domain/leave/view.go:192-197`).
7. **Reddedilen kaydın gerekçesi (Q95 (a), koordinatör kararı 2026-12-22).** Günün reddedilmiş kaydı varsa bölüm onu salt okur bir
   satırla gösterir: tip (görünüm kuralıyla), *"Rejected"* ve gerekçe — gerekçe yalnız okuyan kaydın yazarıysa (doğuşun ya da `submitted`
   adımının yazarı ve kayıt hâlâ onun görünümünde), merkez ya da sahipse. Okuma `view.go`'nun tek tanımından geçen yeni bir okuyucudur;
   `TestLeaveView_EveryReaderAsksTheOneDefinition`'ın kapalı listesi bilinçli genişler. Gerekçe loglanmaz, audit `detail`'ine girmez,
   hata metnine girmez. `RefusalFor` değişmez: şube tipli kapı cümlesini hiçbir zaman görmez.
8. **Planlı vardiyalar** (PAGES §B.8.5): kişinin o tarihteki canlı planlı dilimleri, **her birimden**, `HH:MM → HH:MM · {birim}`; etiket
   satırı etiketin adıyla çizilir (`00:00 → 00:00` değil). Başka birimin dilimi/etiketi M17-17'nin *"Also scheduled"* kuralıyla: etiket tipi
   yalnız kayıt görünümdeyse, değilse *"Day marked at {unit}"* (ADR 0052 görünürlük tablosu, Q85 (a)).
9. **Elsewhere kipi** (PAGES §B.8.6): kişi o gün tek bir başka lokasyonda çalıştıysa liste o lokasyona kapsamlanır, birden çoksa
   kapsamsızdır; kesikli bant (*"Worked at {lokasyon}"* + *"bu saat oranın Work Hours'unda sayılır"*); footer elsewhere dakikası; inceleme
   paneli yok; izin bölümü kişinin gününe yazar. **Kapsam dışı lokasyon** (Q99 (b)): şube okuyucusuna liste çizilmez, yerine *"These
   punches are on {lokasyon}'s Work Hours."* cümlesi; dakika ve ad görünür. Eş mekân satırı K-39'un kuralıyla: kanıt yok, adı yalnız
   `holding_site_locations`'tan.
10. **Punch listesi** (PAGES §B.8.7): **görüntü eşleştirmesi kaydedilen yönle** (`in` yeni satır açar, açık satır boş çıkışla yayılır;
    `out` açık satırı kapatır ya da boş girişli kendi satırı olur), **saat parity ile** (motor; ADR 0052 K1). Boş taraf *"Missing check
    in"* / *"Missing check out"*. Her taraf: yön çipi, `HH:MM` işletme diliminde (PAGES §B.14/9; tarayıcının dilimi asla), alan adı,
    `⚠ Manual`, onay etiketi (bekleyen/onaylı/reddedilmiş; dokunuşta onay etiketi yalnız `flag` ise), kanal çipi. Bekleyen satır
    saffron tonu, reddedilmiş satır soluk (listede, hesapta değil — FD-10). İptal edilmiş satır listede yoktur (Ç3); geçmişte görünür.
11. **İptal** (M17-29): her satırda çöp kutusu → yerinde *Confirm / Cancel* + **zorunlu gerekçe** alanı (FD-8; sınırda kırpılır, uzunluk
    sınırı ve NUL'suz UTF-8 M17-29'un), aynı anda tek satır onay kipinde. Yetki ve kemerler M17-29'un: eş mekân satırında düğme yok
    (`ActPunchVoid` reddi, FD-19), bağlı yöneticinin kendi satırında ret cümlesi, kilitli haftada düğme kapalı. Gerekçe loglanmaz.
    **Düğmenin görünürlüğü iptal kapısının tek fonksiyonundan okunur** (devir notu, 2026-12-22: M17-29 bu soruyu **henüz dışa açmadı** —
    `void` paketinde yalnız yazma yolu var; soruyu bu kart `void` paketinde dışa açar, kapının sırasını yeniden yazmadan; `review.Check` emsali —
    kararın sorusu `review.(*Reviewer).Decidable`'dır (M17-30 seçim 7, `m17-30-work`; eski `review.MayDecide` adı yoktur) ve
    handler'daki manuel karar biti `mayDecideManual`'dır (`internal/handler/review.go:532`)): matris, holding, iptal edilemez sınıf, öz-iptal, kilit ve bekleyen `flag`'in karar kuralı (M17-29 seçim 12)
    dahil. Çizilen her düğme yazılabilir, çizilmeyen her iptal yazmada da reddedilir — ölü düğme yok (tablo testi iki cevabı karşılaştırır).
12. **Önerilen giriş** (PAGES §B.8.8, §D.12): çıkışı olan girişsiz her görüntü satırı için planlı vardiyalardan aday — etiket satırları
    hariç, çıkıştan **önce** başlayan en geç başlangıç, eşitlikte çıkıştan önce/aynı anda biten, sonra çıkışa en yakın biten; her vardiya en
    çok bir kez; zaman iş günü başlangıcından itibaren dakika (gece vardiyası). Saf fonksiyon, SC-01…07 tablo testli; alan çıkışın alanı.
    Bu kart öneriyi `role="status"` satırı olarak çizer; *Accept* M17-30'un.
13. **Yenileme.** Her yazmadan sonra (iptal, izin, gün başlangıcı) modal açık kalır; liste, satır ve izin bölümü yeniden okunur, footer
    *"Worked"* ve kilit bayrağı yenilenen grid satırından okunur (PAGES §B.8.7 son madde) — HTMX ile grid satırı ve modal gövdesi
    birlikte değiştirilir.
14. **Kabuk.** M17-17'nin diyalog betiği (`web/static/js/shifts.js:1-13`'ün ilkeleri: native `<dialog>` + `showModal`, Esc doğal, metin
    yalnız sunucudan, `script-src 'self'`) genişletilir ya da aynı ilkelerle `workhours.js` yazılır; sayfa betikliyse `renderScripted`
    (`internal/handler/adminlogin.go:2262`, `AdminAuth`'un metodu; `shifts.go:283` yalnız çağrısıdır). Telefonda alt sayfa (`dvh`), footer düğmeleri eşit genişlik, hedefler ≥ 44 px.
15. **Kilit cümlesi.** Kendi cümlesi: merkez *"This week is locked for payroll — view only. Unlock it on Work Hours to make changes."*,
    şube *"This week is locked for payroll — view only."*. `shiftEditLocked` (`internal/handler/shiftedit.go:87`) planın kilidini söyler
    ve burada **kullanılmaz** (iki kilit ayrı; HR-REF §2.2).

**Domain parçaları (2026-12-22, `m17-35-work`, `m17-32-work` üstünde; UI M17-34'ün grid'i gelince):**
- **İptalin sorusu** `void.Voidable(ctx, actor, ids) ([]Row, error)`: yazmanın kendi `run`'ı, aynı sıra ve aynı karar
  anahtarları, INSERT'ten önce durur; hiçbir şey yazmaz, ret izi bırakmaz, log yazmaz, işlem geri alınır. `ClassVoided` =
  *"iptal geçer"*. Hatalar `VoidMany`'ninkidir (anahtar kapalı `ErrNotAvailable`; görünüm dışı ya da bilinmeyen tek id bütün
  soruyu düşürür → modal yalnız kendi listelediği satırları sorar). Tablo testi `TestVoidDB_TheQuestionIsTheWritesAnswer` iki
  cevabı karşılaştırır. **Hafta kilidi:** 32'nin `void`'unda kilit adımı yok; M17-31'in `void.go`'su onu öz-kayıt
  kontrolünden sonra, aynı döngüye ekler — 31 ile birleşince adım `Voidable`'a kendiliğinden girer (ikinci kopya yok); birleşme
  `run`'ın imzasında (`single bool` → `mode runMode`) çakışır, çözümü 31'in kilit adımını `mode`'lu `run`'a taşımaktır.
  **UI notu (üçüncü göz, 2026-12-22):** kapsam dışı bir ziyaretçinin satırları `Voidable`'dan `ErrUnknownRecord` alır — arayüz bunu
  hata değil *"iptal düğmesi yok"* okur ve soruyu (kişi, hafta) grubu başına sorar (bir grubun 404'ü öteki grupların düğmesini
  düşürmez). **31 birleşince:** `TestVoidDB_TheQuestionIsTheWritesAnswer`'a kilitli hafta şekli eklenir (Kabul 10) — soru
  `ClassWeekLocked` der, iptal `ErrWeekLocked` ile reddeder; aynı birleşmede uçtan uca bir vaka: kilitli haftada `Mark` 00161'in izin
  tetikleyicisiyle reddedilir, planlı etiketin *Remove*'u geçer (güvenlik LOW).
- **Kilit** `QuickLeave(ctx, actor, employeeID, day, locked bool)`: kilit bayrağı **çağıranındır** (grid satırından; bu paket
  kilit okumaz). `Locked` her yeni işaretlemeyi `ReasonWeekLocked` ile kapatır (etkin kod hariç; işaretlenemeyen gün değişmez);
  `ConfirmOpen()` planlı kayıtta ve kilitsiz haftada; `RemoveOpen()` kilitsiz haftada ya da planlı kayıtta.
- **Gerekçe okuyucusu** `leave.RejectedLeave(ctx, actor, employeeID, range) ([]Rejected, error)` (`view.go`; sorgu
  `ListPersonRejectedLeave`, canlılık istisnası `leaveRecordReaders`'ta adlı): görünüm dışı kayıt yok; gerekçe yalnız doğuşun ya
  da `submitted` adımının yazarına ve merkeze/sahibe (`reasonShown`).
- **Başka birimin günlük etiketi (seçim 8; UI turunun incelemesi, 2026-12-22):** okuyucu vardır ve dışa açıktır —
  `leave.(*Service).EditorLeave`, `EditorQuery.Unit` dolu çağrıldığında `Others`'u (`otherLabels`) verir: kişinin başka
  birimlerdeki canlı planlı etiketleri, birim adıyla; `Code` yalnız kayıt `inView(ActLeaveRead)` ise dolu (`view.go`'nun tek
  tanımı). Modal onu kendi kapısından sonra, `QuickLeave` gibi, modalın birimiyle ve `leaverules.Actual` tarafıyla çağırır;
  `Others`'tan yalnız modalın gününü alır; tür doluysa İK etiket rozetini (K4) ve birimi, değilse *"Day marked at {unit}"*
  basar. Görünümdeki başka birim etiketi günün etkin kaydıdır, bir kez çizilir. Hata izin bölümünün tek cümlesidir, ikinci
  bir 404 değil. Seçim 6'daki *"modal onu çağırmaz"* kaydın kimliği ve durumu içindir, bir yasak değil.

**Kapsam.** Modal okuyucusu (domain): kişi × iş günü penceresi (iki uç), görüntü eşleştirmesi, punch başına uyarılar, planlı dilimler, Q70
biti, birim ya da elsewhere kapsamı, kilit bayrağı; önerilen giriş fonksiyonu; reddedilen kaydın gerekçe okuyucusu (leave paketi);
`QuickLeave.Locked`; dört rota (modal GET, iptal POST'unun modal sarmalayıcısı M17-29 rotası değilse, iki gün başlangıcı POST'u); şablon
ve betik.

**Dokunulan dosyalar ve tablolar.** `internal/domain/workhours/day.go`, `suggest.go` (yeni) · `internal/domain/leave/quick.go`
(`Locked`), yeni gerekçe okuyucusu (`view.go`'nun tanımıyla) · `internal/handler/workhoursday.go` (yeni), `scope.go` (envanter) ·
`web/templates/components/workday.templ` (yeni; `hrLabelTemplates`'e bilinçli — izin rozeti ve planlı etiket çizer),
`components/leavequick.templ` (kilit) · `web/static/js/` · `internal/db/leaveview_test.go` (kapalı liste). Yazılan tablo yok; migration yok.

**Kabul kriterleri.**
1. Rota sınıfı ve kişi kapısı `QuickLeave`'den önce; kapsam dışı, satır kümesi dışı ve var olmayan kişi bayt bayt aynı 404. Kapı
   M17-34 seçim 4'ün kuralıdır: profili kapsam dışı ziyaretçinin modalı şubeye de açılır ve yalnız U'nun punch'larını listeler.
2. Pencere iki ucuyla sunucudan; `H(D) ≠ H(D+1)` olan günde (kesim değişimi) liste doğru uçlarla.
3. Gün başlangıcı: merkez iki seçimi yazar, şube salt okur; bağlı yöneticinin kendi satırı ve kilitli erim ret cümlesiyle; yazma rotaları
   `scopeHeadOffice` ve askıda reddedilir (`TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk`'ın yürüyüşünde).
4. İzin bileşeni `Actual` tarafını okur: punch'lı günde bütün düğmeler `ReasonPunched` ile kapalı ve yardım cümlesi var (D4 devir testi).
5. Planlı etiket günü *"Planned: {label}"* + Confirm + Remove. Kilitli haftada Confirm ve altı düğme kapalı; planlı kaydın Remove'u
   açık ve basışı kaydı iptal ediyor (kemer geçirir). Bekleyen ya da onaylı gerçek kaydın Remove'u kilitli haftada kapalı; yarışta sunucu
   `ErrWeekLocked` ile reddediyor ve satır yazmıyor.
6. Şube okuyucusu hastalık/doğum/ücretsiz kilidinin tipli cümlesini hiçbir yolda görmez (`TestRefusalFor`'un kuralı bu bileşende).
7. Q95 (a): reddedilen kaydın gerekçesini kaydın yazarı (kayıt görünümündeyken), merkez ve sahip görür; başka bir şube yöneticisi ve
   kaydı görünümünden çıkmış yazar görmez; gerekçe log ve audit `detail`'inde yok (mutasyonlu tarama).
8. Görüntü eşleştirmesi yönle, *Worked* parity ile; uyarılı günde ikisinin ayrıştığı bir vaka çizilir ve panel cümlesi görünür.
9. İptal edilmiş satır listede yok; bekleyen ve reddedilmiş satır listede, reddedilmiş soluk.
10. İptal: gerekçesiz basış sınırda reddedilir; eş mekân satırında düğme yok; kilitli haftada kapalı.
11. Elsewhere kipi: tek lokasyonda kapsamlı, çok lokasyonda kapsamsız; kapsam dışı lokasyonda şubeye liste yok, cümle var.
12. Saatler işletme diliminde (tarayıcı dilimi farklı bir istekle aynı çıktı).
13. SC-01…07 tablo testli; öneri satırı yalnız ekleme yetkisi olan, kilitsiz ve alanı çözülebilen günde.
14. Yazmadan sonra grid satırı ve modal birlikte yenilenir; footer *Worked* yenilenen satırın değeri.
    **Not (son kapı, üçüncü göz):** modal tek kişinin haftasını okur, okuma tavanına gridden (birimin bütün satırları) daha geç
    ulaşır. Gridin tavanı aştığı (`TooMany`, rakam yok) bir haftada modal tavanın altında kalıp liste ve rakam çizebilir; tavanın
    üstünde *"satır gridin satırıdır"* geçerli değildir — orada karşılaştırılacak grid rakamı yoktur.
15. **M17-36'ya taşındı (5d3c8733).** `person` kipi (M17-36'nın kart tablosunun girişi) bu kartta kurulmadı; metni ve kabulü
    M17-36'nın üçüncü commit'inin kapsamındadır (M17-36 seçim 9).
16. Renkler K4'le: elsewhere bandı ve inceleme işaretleri M17-34'ün `hrLabel` değerlerini okur (WCAG testi orada), yeni değer eklemez;
    öteki sınıflar palette; istisna değerleri yalnız `hrLabelTemplates`'teki şablonlarda (`TestBrand_TheHRLabelExceptionStaysInItsSlots`).

**D testleri.** SC-01…07 (PAGES §D.12).

**Tuzaklar.**
- Başlık iş günüdür, punch'ların takvim günü değil: 02:30 çıkışı Pazartesi iş gününün listesindedir.
- `EditorLeave`'e `Unit` dolu çağrı birimin okuyucunun olduğunu denetlemez (M17-17 devir notu); modal birimi ve kişiyi önce kendi kapısıyla
  kapılar.
- Önerinin karşılaştırması iş günü başlangıcından dakikadır; duvar saatiyle karşılaştırmak SC-06/07'yi bozar. 00:00 bitiş 1440'tır
  (`shiftplan`'ın kuralı).
- Elsewhere kipinin izin bölümü kişinin gününe yazar; izin birim başına değildir — ama kapı ve görünüm yine okuyanındır.
- Görüntü eşleştirmesi saati hesaplamaz; satır süresi çizilirse parity'den gelmelidir, yoksa uyarılı günde iki farklı toplam görünür.
- Kilit bayrağı satırdan (ev birimi), sayfadan değil; satır yoksa sayfanın kilidine düşülür (PAGES §B.6).

**Kapsam dışı.** Manuel diyaloğun alanları, *autoApprove*, Approve/Reject, önerinin Accept'i (M17-30); toplu iptal arayüzü (M17-29'un
rotası, ayrı ekran); kişinin bütün geçmiş punch'ları (M17-36'nın kart tablosu); izin aralığı yazması (merkez ekranları, M17-25).

## M17-36 — XLSX dışa aktarım, özel aralık ve çalışan kartının Work Hours tablosu

**Bağımlılık:** M17-34 (grid okuyucusu), M17-31 (satır kümesi ve birim kuralı — `workhours.Rows`/`UnitOf`; kilit ve görüntü), M17-32 (tek hesap yolu), M17-35 (kart
tablosundan gün modalı — yalnız üçüncü commit için; *Liste düzeltmesi* 7; `person` kipi bu kartın üçüncü commit'inde kurulur —
M17-35 Kabul 15'ten taşındı, 5d3c8733), M17-18 (`internal/pdf` ve tablo düzeni),
ADR 0053 kabul edilmiş olmalı. · **Kırmızı çizgi:** §4.5 (kapsam sorguda), §4.3 (okur)
· **Araç:** skill `tappa-brand` (dosya başlığı, PDF) · **Mercek:** tek (+ dosya yazımı için `tappa-security-auditor` diff denetimi)
· **Commit'ler:** (1) `refactor(pdf): move the table layout out of the shifts export` (salt taşıma), (2) `feat(workhours): export a unit's
hours as a spreadsheet`, (3) `feat(employees): show a person's work days on the card`; logo/görsel gerekirse ayrı bir commit.

**Amaç.** Birimin bir haftasını ya da serbest bir aralığını imzalı çıktıya uygun bir XLSX olarak vermek; kişinin son günlerini çalışan
kartında aynı rakamlarla göstermek.

**Kart seçimleri.**
1. **Önce taşıma** (M17-18 devir notu, kart düzeltmesi madde 17). İlk commit davranış değiştirmez: `loadScheduleFaces` / `scheduleFonts`
   (`internal/handler/shiftspdf.go:276`, `:289`) → `internal/pdf/fonts`'ta `Load` / `Register`; `wrapText`, `fitRow`, `drawRow`,
   `sumLengths` (`:495`, `:462`, `:479`, `:530`) ve `schedulePDF`'in (`:336`) tablo gövdesi → `internal/pdf/table.go`'da `Wrap`, `Fit`,
   `DrawRow`, `DrawGrid`, `Paginate`, `Sum` + `TableStyle`. Palet ve plana özgü parçalar (başlık, gün başlığı, hücre, varyant, ad kısaltma)
   handler'da kalır. Taşımadan önce Shifts PDF'inin iki varyantının bir sabit fikstürle sha256'sı bir testte sabitlenir; taşıma sonrası aynı
   (`TestPDF_TheSameDrawingIsTheSameBytes` belirlenimciliği zaten ölçer; yeni test baytı taşımanın iki yanında karşılaştırır).
2. **XLSX stdlib** (`archive/zip` + `encoding/xml`; yeni bağımlılık yok). Asgari parça seti: `[Content_Types].xml`, `_rels/.rels`,
   `xl/workbook.xml`, `xl/_rels/workbook.xml.rels`, `xl/styles.xml`, `xl/worksheets/sheet1.xml`; dizgiler **satır içi**
   (`t="inlineStr"`), formül yok — hücre `=` ile başlasa da formül olmaz (CSV enjeksiyonunun XLSX'teki karşılığı yapı gereği kapalı;
   bir testle). Zip girdileri sabit sırada ve sabit zaman damgasıyla → aynı girdi aynı bayt.
3. **Biçim** (PAGES §B.7): tek sayfa, adı birimin adı (Excel'in 31 karakter sınırı ve yasak `[]:*?/\` karakterleri temizlenir; boş kalırsa
   *"Work hours"*); sütunlar *Employee Name* | aralığın her takvim günü (`Mon 02 Nov`) | *Total Hours* | *Signature* (boş). Ücret sütunu
   yok. Hücreler `{h}h {m}m` ya da `—` (`shiftplan`'ın yazıcısı); bütün hücreler çerçeveli ve ortalı, satır yüksekliği tek; başlık satırı ve ad
   sütunu dondurulmuş (`pane` `xSplit=1 ySplit=1`). Satırlar **alfabetik** (grid'in Total sırası değil).
4. **Dosya adı** `work-hours_{birim-slug}_{başlangıç}_{bitiş}.xlsx`; slug ASCII `[a-z0-9-]`, boşsa `unit`. `Content-Disposition`
   `attachment` + RFC 6266 `filename*`; birim adı başlığa ham girmez.
5. **Satır kümesi ve rakam** M17-31'de doğan `workhours.Rows`/`UnitOf`'tan ve grid'in okuyucusundan (M17-34): aralığın her haftası için o haftanın Pazartesi kadrosu ∪ dokunanlar, istihdam
   süzgeci aralıkta; hücre birimin **kapsamlı** dakikası (elsewhere dışa aktarıma girmez). Kapı ve punch kümesi M17-34 seçim 4'ün tek
   kuralıdır: birim görünümde (`ActWorkHours`) + kişi `Rows`'ta, punch'lar `UnitOf`'la; raporun kapsam yüklemi okunmaz. Kilitli haftanın günleri görüntüden (FD-3, ADR
   0053 §2.2'nin tek kuralı; M17-31'in görüntüsü — `worklock.Snapshot`, satırları `SnapshotPerson` ve `SnapshotDay`; yazarı `Freezer`
   arayüzü, üretim uygulaması tek yolun sonucunu (`ledger.ParityDays`) dondurur); aralık kilitli bir haftayı kısmen kesse de o günler
   görüntüden okunur. **Adres düzeltmesi (2026-12-22, üçüncü göz):** kart eskiden `worklock.Figures`'ı anıyordu; o ad yoktur ve
   okuyucu 31'den gelmez. Görüntünün okuyucusu M17-34'ün `grid` paketindeki `lockOf` + `ListWeekLockDays`'tir
   (`internal/domain/workhours/grid/lock.go:36`, dışa açık değil); bu kart onu dışa açar (ör. `grid.(*Service).Snapshot`) ya da
   `worklock`'a taşır, ikincisini yazmaz.
   Görüntüde olmayan ama geç satırı olan kişi dosyada **ayrı bir bölümde**, tablonun altında *"After the lock"* başlığıyla canlı rakamla
   yer alır ve *Total* satırına girmez; tablonun kendisi kilit anının rakamıdır. Kilitli hafta varsa tablonun altında, tablodan bir boş satırla ayrılmış not
   satırları: *"Week of 2 Nov is locked; 3 records arrived after the lock."* (FD-4). Kilitli olmayan haftada yalnız bekleyen punch'lar
   yüzünden eksik rakam varsa not *"Pending records are not counted."* Aralıkta kovaya düşmeyen punch varsa (M17-27'nin `Unbucketed`'ı;
   M17-32 seçim 7) bir not satırı daha: *"{N} records couldn't be placed in a work day — the totals are incomplete."* (M17-34'ün
   cümlesi).
6. **Yetki** (FD-16): `ActWorkHours` — merkez her birimi, şube kendi kapsamındaki birimi dışa aktarır (HR-REF §4.6). PAGES §B.13 şubeye
   dışa aktarım vermez; matris (Ç1, kullanıcı onaylı) geçerlidir — adlandırılmış sapma. Şube de *Week* ve *Custom* kiplerini görür.
7. **Özel aralık** (PAGES §B.7): *Week / Custom* anahtarı; *Custom*'da gezgin yerine *Start date* — *End date* (varsayılan bu hafta),
   kilit düğmesi ve bandı gizli, grid alanı *"Choose the dates, then export."* boş durumu (kendi metnimiz) — serbest aralık grid'i sürmez. Sınır: başlangıç ≤
   bitiş, aralık **en çok 62 gün**, ikisi de anlamlı tarih aralığında (CLAUDE.md §7: dışı 400). Okuma tavanı `ledger.ReportEventCap`
   (`internal/domain/ledger/report.go:128`); aşılırsa dosya **üretilmez**, açıklayan hata (yarım rakamlı imza çıktısı olmaz).
8. **Rota** `GET /admin/work-hours/export.xlsx` (birim, başlangıç, bitiş), `scopeScoped`; kapsam dışı ve var olmayan birim M17-34'ün aynı
   404'ü. Anahtar kapalıyken 404 (FD-1).
9. **Kart tablosu** (HR-REF §1.3.2/7). Çalışan kartında yıllık izin bölümünden sonra (`web/templates/pages/employeecard.templ:104-106`'nın
   ardına) *Work hours* bölümü: tarih aralığı (varsayılan son 30 gün, işletmenin bugününden), satır başına bir **iş günü** — `#`, iş günü
   (+ *"Start {HH:MM}"*, inceleme işareti), parity çiftleri (giriş–çıkış saatleri), günün saati, alan(lar), ilerleme, *View*. Satırlar
   kişinin **bütün** punch'larından (kapsamsız, `person` kipi), ham sayısı > 0 olan günler; 0 dk'lık gün `0h 0m` (kaynağın *"Day Off"*
   yazısı kullanılmaz — izin günü izin bölümlerinindir). Footer toplam dakika; aralıkta kovaya düşmeyen punch varsa footer'ın altında
   aynı *"… couldn't be placed in a work day …"* cümlesi sayıyla. Kilitli haftaya düşen günde günün dakikası kişinin ev
   biriminin görüntüsünden okunur (kişi × gün satırı; birim ve elsewhere dakikalarının toplamı) ve satır kilit işaretini taşır; çiftler
   ve saatler canlı listeden (gün modalının listesi gibi). Görüntüde olmayan kilitli gün canlı rakamla ve *"after the lock"* işaretiyle.
   **`person` kipi bu commit'te kurulur** (M17-35 Kabul 15'ten taşındı, 5d3c8733): gün modalının `person` kipi kişiyi kart rotasının
   görünümüyle kapılar (birim yok); görünüm dışı kişi ve var olmayan kişi aynı 404; kişinin bütün alanlarındaki punch'lar listelenir,
   şube okuyucusu için kapsam dışı lokasyonun punch'ları liste yerine cümleyle (Q99 (b)); yazma denetimleri her satırda o satırın kendi
   kapsam ve kilit kuralıyla.
   Listelenen bekleyen bir kayda `person` kipinde onay/ret **bilinçli olarak** açıktır: karar satırın kendisine aittir, kapsamı o
   satırın kendi kuralıyla denetlenir (adlandırılmış not: kilit bugün modalın okuduğu ev biriminin haftasından gelir, satır başına
   kilitten katıdır). Kipin kapattığı yalnız ekleme yoludur (seçim 12): diyaloğun GET'i ve her POST'u (Save ya da önerinin Accept'i,
   okunur ya da okunmaz) hiçbir okumadan önce kartın 404'ünü alır (`TestWorkDayPerson_TheWritesAnswerTheCardsOne404`).
10. **İlerleme** kaynakta sabit 480 dk = %100'dür; Tappa'da kişinin `standard_hours_per_day`'i (M17-05) payda olur, sıfır ya da yoksa
    ilerleme çizilmez (sabit 8 sa kontratsız kişiyi yanlış gösterirdi — adlandırılmış sapma). Görsel %100'de kesilir.
11. **Kart tablosunun görünümü.** Kart rotası yalnız görünümdeki kişiye açılır (`internal/handler/employeecard.go:51`,
    `internal/domain/tenant/card.go:178`). Şube okuyucusu için kapsam dışı lokasyondaki gün Q99 (b) ile: dakika ve lokasyon adı görünür,
    çiftlerin saatleri ve *View* yoktur. Eş mekân satırı K-39'la (kanıt yok), adı yalnız `holding_site_locations`'tan.
12. **Kart dışa aktarımı.** *Excel* aynı XLSX yazıcısıyla (tek kişi, satırlar iş günleri, sütunlar tablonunkiler — ilerleme hariç).
    Kişi **PDF**'i `internal/pdf/table.go` ile (taşıma sonrası); Latin dışı adların `.notdef` bedeli (M17-18 kart düzeltmesi madde 8)
    burada da geçerlidir ve PDF'in altında söylenmez, belgede adlandırılır. *Add transaction* bu kartta yok (M17-30 devir notu). Şube
    okuyucusu için kapsam dışı lokasyonun günü iki dosyada da seçim 11'in maskesiyle yazılır (Q99 (b)): dakika ve lokasyon adı var,
    çiftlerin saatleri yok.
13. **Yıllık geçmişte reddedilen kaydın gerekçesi (Q95 (a), FD-14).** Kart zaten `employeecard.templ`'e dokunur. M17-25'in yıllık geçmiş
    listesi (`leave.AnnualCard`, `internal/domain/leave/card.go:101`; satırlar `ListPersonAnnualHistory`, `db/queries/leave.sql:278`;
    bileşen `web/templates/components/leavecard.templ`) reddedilmiş satırda gerekçeyi gösterir. Okuma M17-35 seçim 7'nin okuyucusudur,
    `view.go`'nun tek tanımından geçer; `TestLeaveView_EveryReaderAsksTheOneDefinition`'ın kapalı listesi bilinçli genişler (M17-35 zaten
    genişlettiyse aynı satır yeniden kullanılır). Gerekçe yalnız okuyan kaydın yazarıysa (doğuşun ya da `submitted` adımının yazarı ve kayıt
    hâlâ onun görünümünde), merkez ya da sahipse görünür; başka bir şube yöneticisi satırı tip ve *"Rejected"* ile, gerekçesiz görür.
    Şubenin tipli kapı cümleleri `leave.RefusalFor`'dan geçer (değişmez). Gerekçe loglanmaz, audit `detail`'ine ve hata metnine girmez.

**Kapsam.** `internal/pdf` taşıması; `internal/xlsx` (yeni, saf: satırlar + biçim → bayt; DB bilmez) ya da `internal/workhours/xlsx.go` —
öneri ayrı saf paket (iki tüketici: birim ve kişi); birim dışa aktarım okuyucusu (M17-31'in `Rows`/`UnitOf`'unu ve M17-34'ün grid okuyucusunu aralığa açar); kişi iş günü
okuyucusu (aralık, kapsamsız, görünüm kuralıyla); üç rota (birim XLSX, kişi XLSX, kişi PDF) ve kart bölümü.

**Dokunulan dosyalar ve tablolar.** `internal/pdf/fonts/*`, `internal/pdf/table.go` (yeni) · `internal/handler/shiftspdf.go` (taşımadan
sonra ince) · `internal/xlsx/*` (yeni) · `internal/domain/workhours/export.go`, `person.go` (yeni) · `internal/handler/workhoursexport.go`
(yeni), `employeecard.go`, `scope.go` · `web/templates/pages/workhours.templ` (*Week/Custom*), `employeecard.templ` · `db/queries/workhours.sql`
· Q95 (a) (seçim 13): `internal/domain/leave/card.go` (reddedilmiş satırın gerekçesi), `internal/domain/leave/view.go` (M17-35'in gerekçe
okuyucusu; yoksa bu kart ekler), `db/queries/leave.sql` (`ListPersonAnnualHistory`'ye gerekçe ya da ayrı okuma) + `internal/store/`,
`internal/handler/leavescreens.go` (kartın görünüm modeli), `web/templates/components/leavecard.templ`, `internal/db/leaveview_test.go`
(kapalı liste). Yazılan tablo yok; migration yok.

**Kabul kriterleri.**
1. Taşıma commit'i: Shifts PDF'inin iki varyantının sha256'sı taşımadan önce ve sonra aynı; `TestShiftsPDF_TheTwoVariants`,
   `TestShiftsPDF_TheShareCopyNamesNoLeave`, `TestShiftsPDF_AMalteseNameExtractsAsItself` değişmeden yeşil; taşıma commit'i yalnız taşır.
2. Üretilen XLSX'in parçaları geçerli XML (her parça `encoding/xml` ile geri okunur); dosya LibreOffice/Excel'de açılır (yapıcı bir kez
   elle doğrular, raporda söyler); aynı girdi aynı bayt.
3. Sayfa adı temizliği ve 31 sınırı; dosya adı slug'ı ASCII; kontrol karakterli ad bozuk XML üretmez; `=` ile başlayan ad formül değil.
4. Sütunlar, alfabetik sıra, dondurulmuş başlık ve ad sütunu, *Signature* boş; ücret yok.
5. Hücre rakamları aynı hafta için grid'in kapsamlı dakikasıyla birebir; elsewhere dosyada yok.
6. Kilitli hafta görüntüden; canlı veri sonradan değişince dosya kilit anının rakamını taşır ve geç kayıt notunu yazar; görüntüde olmayan
   geç kişi ayrı bölümde ve *Total*'a girmiyor; kart tablosunun kilitli günü görüntünün dakikasını gösteriyor. Kesimi bozuk bir kişinin punch'ı aralıktayken XLSX'in not
   satırı ve kart tablosunun footer'ı kovaya düşmeyen punch sayısını cümleyle söylüyor; sayı motorun `Unbucketed`'ıyla aynı.
7. Şube kendi birimini dışa aktarır, kapsam dışı birim 404; anahtar kapalı işletmede 404.
8. Aralık sınırları: başlangıç > bitiş, 62 günü aşan aralık ve anlamsız tarih 400; okuma tavanı aşılınca dosya yok, açıklayan cevap.
9. Kart tablosu: son 30 gün varsayılanı işletme diliminde; iş günü (takvim günü değil) satırı; parity çiftleri; ilerleme `standard_hours_per_day`'den,
   sıfırsa yok; *View* M17-35'in modalını `person` kipinde açar — kip bu kartın üçüncü commit'inde kurulur ve seçim 9'un `person`
   paragrafının her cümlesi (görünüm kapısı, aynı 404, bütün alanların punch'ları, şubeye Q99 (b) cümlesi, satır başına kapsam ve
   kilit) bir testle bağlanır.
10. Şube okuyucusu kartta kapsam dışı lokasyonun gününü dakika + adla görür, saatleri ve *View*'u görmez.
11. Kart sayfası tablo eklendikten sonra izin bölümüyle birlikte çizilir (`TestLeaveCard_ThroughTheCardPage` yeşil kalır).
12. Kişi PDF'i Latin genişletilmiş adı kendisi olarak çıkarır (`TestPDF_AMalteseNameExtractsAsItself`'in yöntemi).
13. Q99 (b) — kişi XLSX'i ve PDF'i: şube okuyucusu için kapsam dışı lokasyonun günü kart tablosuyla aynı maskeyle yazılır (dakika ve
    lokasyon adı var, çiftlerin saatleri yok); merkez için saatler var. Dosyanın açılmış metninde kapsam dışı punch saati geçmiyor
    (tarama, pozitif kontrollü: merkezin dosyasında aynı saat var).
14. Q95 (a) — yıllık geçmiş (seçim 13): reddedilen kaydın gerekçesini kaydın yazarı (kayıt görünümündeyken), merkez ve sahip görür;
    başka bir şube yöneticisi ve kaydı görünümünden çıkmış yazar görmez; şube tipli kapı cümlesini görmez (`RefusalFor`); gerekçe log ve
    audit `detail`'inde yok (M17-35 Kabul 7'nin mutasyonlu taraması bu yolu da okur).
15. Kapı kuralı: birim dışa aktarımının satırları ve rakamları aynı hafta için şubenin ve merkezin grid'iyle aynı (M17-34 Kabul 4'ün
    fikstürü); ziyaretçinin hücresi yalnız U'nun punch'larından.

**D testleri.** — (rakamlar M17-27/M17-32'nin vakalarından; bu kart biçimi test eder).

**Tuzaklar.**
- `encoding/xml`'in `EscapeText`'i XML 1.0'da geçersiz karakteri U+FFFD'ye çevirir; yazıcı dizgileri kendi birleştirirse bu koruma
  kaybolur — her metin aynı kaçış yolundan geçer.
- Zip'in `Modified` alanı boş bırakılırsa `archive/zip` şimdiki zamanı yazmaz ama başlık alanları sürüme göre değişebilir; belirlenimcilik
  bir testle sabitlenir.
- Aralık birden çok haftayı keser: kadro ve ziyaretçi bitı hafta başına değişebilir; satır kümesi birleşimdir, bir kişi tek satırdır.
- Dışa aktarım ve grid aynı hafta için iki ayrı okuma yaparsa aradaki punch iki farklı rakam doğurur; ikisi de tek fonksiyondan ama ayrı
  isteklerde — fark beklenen ve kabul edilen bir durumdur (kilitli haftada yoktur, görüntü sabittir).
- Kart tablosu kapsamsızdır ama görünümsüz değildir: kapsam dışı lokasyonun punch saatleri şubeye bu yoldan sızmamalı (Q99).
- PDF'te tablo düzenini taşırken handler'a kalan palet sabitlerinin `TestPalette_TheGoCopyEqualsTailwindConfig`'in okuduğu Go kopyasından
  gelmesi korunur.

**Kapsam dışı.** Filtresiz bütün personel dışa aktarımı (FD-16); ücret sütunları; kart tablosundan manuel kayıt (*Add transaction*, M17-30);
CSV biçimi (raporların CSV'si ayrı, ADR 0046); grid'in Fixed/Overtime sütunlarının dosyaya girmesi (M17-39 ekler).

**İlerleme.** M17-36 birim yarısı `b5db38ab`: Kabul 3–8, 15. Açık: Kabul 2'nin elle açılışı (bu makinede LibreOffice/Excel yok, ölçüldü) ve kart tablosu ile kişi XLSX/PDF'i (Kabul 9–14). Kişi yarısı (`feat(employees): show a person's work days on the card`): kart tablosu, kişi XLSX'i ve PDF'i, *View* sütunu ve yıllık geçmişin red gerekçesi olmadan (Kabul 9–12'nin geri kalanı). Üçüncü commit (M17-35 `b37cd283` birleştikten sonra): gün modalının `person` kipi (`grid/personday.go`, `workDayPersonGate` — kart rotasının görünümü, birim yok, görünüm dışı ve var olmayan kişi kartın tek 404'ü; bütün mekânların punch'ları; şubeye kapsam dışı mekân cümleyle; her kaydın kutusu void'in kendi cevabı), kartın *View* sütunu ve yıllık geçmişte Q95 (a) gerekçesi (`RejectedLeave`, `cardRejectedReasons`) — Kabul 9 ve 14. Adlandırılmış seçimler: *View* kart sayfasında betiksiz bağlantıdır (modalın betiksiz sayfası, aynı adres ve kapı); `person` kipinde ekleme bağlantısı ve öneri yok (kartta *Add transaction* yok, seçim 12), öteki birimlerin etiketleri (`EditorLeave`) okunmaz — kipin birimi yok, günün kaydı `QuickLeave`'den; *View* yalnız `person` kipinin bir kaydını listelediği günde (`PersonDay.Viewable`; gizli çiftin uçları sayılmaz). Mercek turu (`fd82132c`): şubede bir ucu kapsam dışı mekânda olan çift — kartın kuralı — bütün olarak gizlenir, dakikası o mekânın cümlesine gider (güvenlik MEDIUM: punch punch gizlemek *Worked*'ten çıkarımla gizli ucun saatini veriyordu); kipin kapıdan sonraki 404'leri de kartın 404'üdür. Adlandırılmış seçimler: şube okuyucusunun kilitli günü kilidin birim dakikası + canlı elsewhere'dir (grid'in kuralı; şube eş mekân punch'ı okumaz, görüntünün elsewhere'i eş mekânın dakikasını taşır); kapsam dışı mekânın çiftleri günde tek satıra katlanır — *"Times not shown · {dakika}"*, saat yok, açık çift bilgisi yok, kaç çift olduğu yok; şubenin *"to review"* / *"pending"* sayıları yalnız görünümdeki kayıtlardan (güvenlik LOW, `61924f59`; Q99 (b): ad ve dakika); işletme dilimi olmayan kart ve kişi dosyası 500 (gün modalının kuralı, UTC'ye düşmez); kilitli haftada canlı punch'ı kalmamış görüntü günü listelenir; kart aralığı da en çok 62 gündür; kartın inceleme işareti motorun uyarılarıdır (Q70'in izin biti okunmaz — izin etiketleri M17-35'in okuyucusundan geçer).

## M17-37 — Faz D kapanışı ve parity yayını

- **Bağımlılık:** M17-27 … M17-36. **Q64, Q73 ve Q74 cevaplanmış olmalı** (Q73/Q74 M17-32'nin, Q64 M17-33'ün kapısıdır; yayın üçünü de
  ister). Q76'nın cevabı M17-29'da uygulanmış olmalı.
- **Kırmızı çizgi:** hepsi (güvenlik denetimi); §4.5 ve §7 gölge ölçümün üretim sınırında kalması için.
- **Araç:** agent `tappa-security-auditor` · **Mercek: iki**
- **Commit:** `docs(plan): close M17 phase D` (yayın adımları ayrı, kullanıcı kararıyla; her işletmenin açılışı bir config değişikliğidir)

**Kapsam — kapanış (M17-26'nın biçimi).**
- **Büyük testler bir kez, CI'da** (kullanıcının kuralı, 2026-12-19): tam `-race`, mutasyon seti, `make check`, `make audit`,
  `make check-sandbox`, `make restore-check`. Yerelde yalnız hedefli testler ve saniyelik kapılar.
- **Katalog:** `privCatalogAllowed` dökümden satır satır (`TAPPA_PRIVCATALOG_DUMP=1`); Faz D'nin tablolarının (iptal, kilit olayları,
  görüntü, iş günü geçmişi/istisnası, kademe geçmişleri) etkin yetkisi kartlarla birebir: append-only olanlarda `tappa_app` yalnız INSERT
  + SELECT, hiçbir yerde DELETE yok, UPDATE yalnız sütun listesiyle; tetikleyici fonksiyonları yalnız sahibinde
  (`TestPrivCatalog_TheWholeCatalogueIsTheAllowlist`).
- **Append-only aile:** Faz D'nin append-only tabloları üç listede (`TestAppendOnlyTablesAreNamedByBothScripts`); `truncateTargets` ve
  `probeLockTimeout`'un ilişki sayısı (Faz C'de 60; sınır 66 — devir notu §5): sabit M17-31'de türetildi, kapanış Faz D'nin son
  ilişki sayısıyla yeniden okur.
- **Rota envanteri:** Faz D'nin her rotası sınıflı (`TestRouteInventory_EveryPanelRouteIsInExactlyOneClass`); her yazma askı yürüyüşünde
  (`TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk`).
- **Tap yolu:** Faz D'nin tap yolu diff'i yalnız M17-28'in çözücüsüdür; tap'in kilit envanteri değişmedi, hiçbir tap yazması birim
  anahtarını almıyor (M17-31'in ölçümleri; Faz B emsali `TestPhaseB_TheTapPathKnowsNoPlan`, `TestPhaseB_ThePersonsTapLockIsUnchanged`).
  `TestDecide_` önekli tablo testleri değişmeden geçiyor; tap golden'ları aynı.
- **Taramalar:** anahtarı yalnız M17-32 seçim 1'in kapalı listesi soruyor (tap yolu listede yok); izin tablolarını yalnız kapalı liste anıyor
  (`TestLeave00144_EveryLeaveNamingIsOnTheClosedList`; Q95 okuyucusu `TestLeaveView_EveryReaderAsksTheOneDefinition`'ın listesinde);
  iptal gerekçesi, manuel ret notu ve izin ret gerekçesi log'da ve `audit_log` `detail`'inde yok; `TestEvidenceReaders_EveryOneIsClassified`
  yeni sorguları sınıflıyor.
- **Goldenlar:** anahtarı kapalı, holding'siz işletmenin panel sayfaları bayt bayt aynı (`TestHoldinglessPanels_AreByteIdenticalToTheGolden`,
  `TestHoldinglessViews_AreByteIdenticalToTheGolden`, `TestTimesheets_TheWeekIsThePanelReportsWeek`); değişen tek krom anahtarı açık
  işletmenin Work Hours sekmesidir (gerekçeli).
- **Migration numarası** M16 Faz H'ye ve bütün uzak dallara karşı yeniden ölçüldü (Faz A kapanışının 5. maddesi); Faz H'nin dosyaları
  M17'nin son dosyasından sonraya.
- **Geri alma:** her Faz D migration'ının `Down`'u satırsız veritabanında temiz, satırlı veritabanında 55000, `tappa_app`'le 42501;
  sıcak tablo dosyaları ayrı ve `lock_timeout`'lu; uygulanmış migration değişmedi.
- **ADR 0053:** durum; kullanıcı kabul ettiyse *"Kabul edildi"* + kabul notu, Faz D'nin uygulama notları; ADR 0052'ye *"Faz D kapandı"*
  notu; Q64, Q73, Q74, Q76, Q95–Q100'ün durumu; M17-52'nin durumu (kullanıcı onayı).
- **Koordinatörün cevapladığı sorular:** kullanıcıya Q95, Q97, Q98 ve Q99'un koordinatör tarafından (kullanıcının verdiği yetkiyle)
  cevaplandığı bildirildi; bildirimin tarihi ve kullanıcının yeniden açtığı soru varsa onun yeni cevabı kapanış notuna yazılır.
- **CLAUDE.md:** Q96 usulüyle önerilen bütün satırlar (§3, §5, §7) ayrı `docs(claude)` commit'leriyle yazılmış ya da açık olarak kayıtlı.
- **Devir:** Faz E'nin devir notları yeniden okunur; yerini bulmayan madde kapanış notuna yazılır.
- **Parity motorunun kapsamı** (M17-27 kartı %90+ ister; CI bugün ölçmez — üçüncü göz notu 2, 2026-12-22): `go test -cover
  ./internal/domain/parity` CI'da bir kez ölçülür ve sonuç `state.md`'ye yazılır; yerelde koşulmaz.

**Kapanışın yerel ön okuması (2026-12-22, `m17-37-close`, 00162'ye kadar göç etmiş geçici veritabanı).** Kapanışın yerelde okunabilen
satırları hedefli koşuyla okundu; büyük testler yine CI'da bir kez koşar.
- **Katalog:** `TestPrivCatalog_TheWholeCatalogueIsTheAllowlist` yeşil (atlanmadı: taze hacim üretimin `arwd`'ini kurar).
- **Append-only aile ve ilişki sayısı:** `TestAppendOnlyTablesAreNamedByBothScripts` yeşil; `tenants`'ın kapanışı **67** ilişki, sabit
  `tenantsClosureRelations` aynı (67 × 11 ms = 737 ms < 1 s; `TestAppendOnly_TruncateProbeCannotOutwaitTheDeadlockDetector`).
- **Rota envanteri ve askı:** `TestRouteInventory_EveryPanelRouteIsInExactlyOneClass`, `TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk`
  yeşil; `TestEvidenceReaders_EveryOneIsClassified`, holding'siz golden'lar ve `TestPhaseB_` yeşil.
- **Geri alma:** 00147 (`TestVoids00147_TheDown`) ve 00160 (`TestBusinessDay00160_TheBackfillAndTheDown`) üç durumu da ölçüyordu.
  **İki boşluk kapandı:** 00161'in `Down`'u `tappa_app`'le hiç koşulmamıştı — `TestWeekLock00161_TheDown` artık koşturuyor, cevap koşucu
  kemerinin 42501'i (kemersiz mutant: `permission denied for table work_week_locks`, kırmızı); 00162'nin `Down`'unun kendi testi yoktu —
  `TestWeekLock00162_TheDown`: satır tutmadığı için 55000 durumu yok (yalnız kemer), `tappa_app`'le 42501 ve kemer kalır, koşunca gider,
  Up aynı tetikleyiciyi karakter karakter geri getirir.
- **Kalanlar CI'ındır ya da kullanıcınındır:** tam `-race`, mutasyon seti, `make check`/`audit`/`check-sandbox`/`restore-check`, parity
  kapsamı (`go test -cover ./internal/domain/parity`) ve ADR 0053 durumu.
- **Faz E devir notları okundu (2026-12-22):** Faz D'nin Faz E'ye bıraktığı dört madde (görüntü sütunları, tek hesap fonksiyonu, sütun
  menüsü, XLSX sütunları) yeri olmadığı için Faz E bölümüne *"Faz D'den devir notu"* olarak yazıldı; geri kalanı (Q92'nin kredisi,
  Fixed/Overtime/Planned/Difference) M17-38 ve M17-39'un satırlarında ya da Faz C'nin devir notunda zaten duruyor.

**Kapsam — parity yayını (ADR 0052 §6; *Yayın stratejisi*).** Sıra: gölge ölçüm → duyuru ve rehber notu → işletme başına açılış.
1. **Gölge ölçüm, işletme başına, üretim sınırının içinde.** M17-02'nin 6. ölçümü (ertelendi, kullanıcı kararı 2026-12-10) burada koşar,
   aynı yöntemle: son 8 haftada her işletmenin kaç kişi-gününde zincir ile parity farklı dakika verir; dağılım 0 / ≤15 / ≤60 / >60 dk.
   Ek iki sayı: varlık ↔ parity farkı (M17-32 seçim 9) ve parity'de `parity_mismatch` / `employee_direction` uyarılı gün sayısı.
   - Varlık ↔ parity farkının sayısı **CI'dan gelmez** (ölçüldü, CI 50998035488, `b756eecf`; 2026-12-22'de atılabilir bir veritabanında da
     0 satır, test atladı): seed hiç kayıt yazmaz (`test/fixtures/seed.sql`'de `INSERT INTO transactions` yok, `scripts/seed.sh` de yazmaz;
     `make seed-timesheets` CI'da koşmaz ve kendi işletmesini doldurur), CI'daki Kebab Factory satırları paket sırasına bağlı başka
     testlerin satırlarıdır. `TestPresenceGap_MeasuredOnTheFixture` (`internal/domain/ledger`) bu yüzden kayıt yoksa atlar, varsa 24
     saatlik anda `ledger.MeasurePresenceGap`'i koşup `t.Logf` ile basar; Kebab Factory'nin geçmişini taşıyan bir geliştirici
     veritabanında tek başına koşusu yerel bir okumadır. **Sayının kaynağı ölçüm komutudur:** `cmd/presencegap` aynı fonksiyonu işletme
     başına READ ONLY bir işlemde saatlik anlarda koşar ve yalnız sayı basar; üretimdeki koşusu gölge ölçümün parçasıdır ve kullanıcı/ops
     adımıdır (`deploy/README.md` → *"M17-37 — varlık ↔ parity farkı ölçümü"*). SQL karşılığı yoktur: parity tarafı motorun cevabıdır.
   - **Şekil denetimi (seed, sayı değil):** atılabilir veritabanında `make seed` + `make simulate-day` sonrası Kebab Factory, 24 saatlik an:
     içeride 15, parity açık 7, yalnız içeride 15, yalnız parity 7, kesilme yok; en kötü an içeride 1 / parity açık 7. İki küme hiçbir
     anda örtüşmedi ve ikisi de açıklandı:
     - **Yalnız parity 7 simülasyonun artefaktıdır:** `simulate-day` yedi kişinin girişini ve çıkışını bir dakika arayla yazar; parity'nin
       5 dk tekrar süzgeci (`parity.RepeatWindow`) çıkışı düşürür ve girişi açık tutar. Üretimde 5 dk içinde giriş-çıkış aynı farkı verir,
       ama seed'deki büyüklük bir şey söylemez.
     - **Yalnız içeride 15 yapısaldır:** zincirin sorgusu verdict'e nötrdür, parity'nin açık çiftleri yalnız sayılan punch'lardan çıkar;
       iki `flag` giriş (biri manuel, biri gece vardiyası) 7 + 8 anda zincirde içeride, parity'de açık değildir.
     Planlar (auto_explain, generic plan, 24 an): `ListCountablePunches` 24 çağrı / 10,8 ms / üst maliyet ≤ 38,97 / ≤ 133 buffer ·
     `ListBusinessDayRows` 240 / 20,1 ms / ≤ 65,53 / ≤ 11 · `GetLastOpenTransaction` 177 / 5,1 ms / ≤ 45,50 / ≤ 14. Seed 22 satırdır;
     ölçek maliyeti değildir.
   - **`EXPLAIN` yeniden ölçümü** (M17-32 tuzağı, adlandırılmış bedel): M17-32 yerelde veritabanı koşmadı; `ListCountablePunches`'ın
     ve iptal anti-join'i eklenmiş `ListWorkedShiftEvents`'in planı (çıplak parametre, API-8 yöntemi) seed'de bu kartta okunur ve
     sorguların başlığına yazılır.
   - **`ledger.ParityCutoffs` kişi başına bir ifadedir** (M17-28'in tek yola devri, M17-34 B2; adlandırılmış DÜŞÜK): büyük işletme
     ölçeğinde Hours'un (haftanın bütün kişileri) ve `/v1`'in (`/v1/timesheet` sayfası) gecikmesi ölçülür; bütçeyi aşarsa tek ifadelik
     toplu okuma (`dayread`'in kişi listesi biçimi) bu kartın kararıdır.
     **Ölçüldü (2026-12-22, `m17-37-close`; karar (a), koordinatörün üretim dışı seçimler için verilmiş yetkisiyle: toplu okuma şimdi
     yazılmaz).** Yöntem: yerel geçici veritabanı (00162'ye kadar göç etmiş), go1.26.12, **ağ gecikmesi yok**; her kişiye bir tarihli
     birim satırı ve haftanın beş gününe giriş/çıkış; parity açık; ısınmadan sonra beş koşunun **medyanı**. Ölçen test commit edilmedi.

     | Kişi | `ParityCutoffs` tek başına | Hours (tüm görünüm) | `/v1` timesheet sayfası (en çok 1000 kişi) |
     |---|---|---|---|
     | 100 | 84 ms | 106 ms | 118 ms |
     | 300 | 275 ms | 333 ms | 336 ms |
     | 1000 | 996 ms | 1,10 sn | 1,17 sn |
     | 2000 | 1,77 sn | 1,93 sn | 1,13 sn (sayfa 1000 kişide kesilir) |

     Okuma: kişi başına yaklaşık **0,9 ms** ve doğrusal; Hours okumasının %79–92'si bu fonksiyondur. Hours'un sınırı isteğin
     30 sn'lik bağlamıdır (`middleware.Timeout(RequestTimeout)`, `internal/httpx/router.go:32`, `:91`); kişi başı ~0,9 ms ile bu ~30 000
     kişiye denk gelir ve sayfa o noktaya kadar sessizce yavaşlar. `/v1` sayfası 1000 kişiyle
     sınırlı olduğundan yaklaşık **1,2 sn**'de tavan yapar; `APIReadTimeout`'un 5 sn'si ifade başınadır ve kişi başı ifadeler onun çok
     altındadır. **Adlandırılmış bedel:** gecikme kişi sayısıyla doğrusal büyür ve üretimde her ifadeye küme içi ağ gecikmesi eklenir
     (ölçülmedi). Bugünkü işletmelerin bu ölçeğin çok altında olduğu **ölçülmedi** — hiçbir işletmenin kişisi sayılmadı.
     **Yeniden bakma tetiği:** 300 kişiyi aşan ilk işletmenin anahtarı açılmadan önce ölçüm küme gecikmesiyle yeniden koşulur ve
     `dayread`'de tek ifadelik toplu okumaya (kişi listesi biçimi) karar verilir.
   - Ölçüm kümenin içinde (Job ya da sunucuda SQL/ikili) koşar; dışarı yalnız toplanmış sayılar çıkar. Satır, ad, e-posta, kod ya da
     kimlik repoya, log'a ya da rapora girmez. Üretim yedeği küme dışında geri yüklenmez (kişisel veri kopyası).
   - Bu oturumdan üretime erişim yoktur: **koşu kullanıcı adımıdır**; kart koşacak ikiliyi/sorguyu ve okuma talimatını hazırlar,
     kullanıcı sayıları getirir. Sayılar tarihli tabloyla bu kartın altına yazılır.
2. **Duyuru metni** (panel, anahtarı açılan işletmenin sahibine ve merkezine; *"records are now counted by punch order …"* taslağı)
   ve **rehber notu** (iki dil, `/v1/timesheets` tüketicilerine en az bir bordro dönemi önceden; M17-32'nin anlam bölümüne tarih) —
   ikisinin de metni **kullanıcının onayıdır**. Duyuru geçmiş haftaların rakamlarının değiştiğini, iptalin artık saati artırabildiğini
   (Ç3'ün bedeli) ve bekleyen taleplerin yeniden değerlendirildiğini (M17-33 seçim 6) söyler. M17-52 birleşmediyse duyuru bir cümle
   daha taşır: iptal edilmiş bir giriş dokunuş anında hâlâ açık sayılır — tap ekranı *"Clock out"* tahmin eder ve uygulamanın *"hâlâ
   içeridesin"* hatırlatması (ADR 0050 (ii)) o girişe göre kurulur; düzeltme M17-52'dedir.
3. **İşletme başına açılış bir kullanıcı kararıdır** ve Q73 (b)'de bir config değişikliğidir, yani bir deploy (`main`'e birleştirme
   kullanıcının deploy kararıdır, CLAUDE.md §10). Öneri: önce pilot işletmeler, gölge sayıları okunduktan sonra.
   - **Manifest bağlantısı bu kartın üretim adımıdır** (M17-32 üçüncü göz B6): `TAPPA_PARITY_TENANTS` bugün hiçbir manifestte yoktur;
     M17-32 `deploy/k8s`'e dokunmadı. Değer bir k8s Secret'tan (ya da GitHub `production` ortamından) deployment'ın env'ine bağlanır, değer
     repoya yazılmaz (`TestParityKey_TheValueIsNotInTheRepository`); bağlantı ve ilk değer tek bir kullanıcı onaylı değişikliktir.
4. **Geri dönüş.** İşletmeyi listeden çıkarmak zincir okumasına döndürür. İptal edilmiş punch'lar iki yolda da sayılmaz (M17-32 seçim 4).
   **Zorunlu adım — önce kilitler açılır** (ADR 0053 §2.6): anahtar listeden çıkınca kilit açılamaz (Work Hours 404, `Unlock`
   `ErrNotAvailable`), ama yazarların kilit adımı (`Hold`'un döndürdüğü küme) ve DB kemerleri kilitli haftayı reddetmeyi sürdürür; o haftaların bekleyen `flag`'i, talebi, izni ve
   manuel girişi bir daha yazılamazdı. Bu yüzden:
   - anahtar hâlâ açıkken merkez işletmenin bütün kilitli haftalarını açar (sıradan `unlock` olayları; `audit_log`'da `week.unlocked`);
   - bir ölçüm sorgusu (işletmenin en yeni olayı `lock` olan birim-haftalarının sayısı) **0** okur; sorgu ve okuma talimatı bu kartta
     hazırlanır, koşu kullanıcı adımıdır;
   - ancak ondan sonra env listesi değişir.
   Adım atlanırsa **kurtarma:** işletme listeye yeniden eklenir, haftalar açılır, sorgu 0 okur, işletme yeniden çıkarılır. Kalan bedel
   (adlandırılmış): kilit ve görüntü tabloları kalır ama zincir okuyucusu onları okumaz; geri dönen işletmenin geçmiş haftaları zincirle
   okunur ve eski görüntülerden ayrışabilir; Work Hours sayfası anahtarla birlikte kaybolur.
5. **Zincir okuyucusunun kaldırılması** bütün işletmeler geçtikten sonra ayrı ve sonraki bir karttır (*Sonra*; anahtar ve `accumulate`'in
   saat yolu birlikte). Dokunuş anının `resolveDirection`'ı ve varlık okuyucuları kalır.

**`main` kapıları (Faz D).** Faz A–C'nin kapıları aynen geçerlidir: kişisel veri kapısı (M16-61, Q13 — izin tabloları, hak satırları;
Q95'in gerekçe saklaması Q13'ün hukuk turundadır), `scoped-access.sql` istisnaları (Faz D'nin yeni tabloları kişisel veri taşımıyorsa
istisna gerekmez — kart ölçer ve yazar; görüntü izin tipi taşımaz, ADR 0053; **00147 `transaction_voids` bilinçli bir duruştur:** kişisel
veri değil, ADR 0048'in betiği onu sıradan tablo gibi kapsar, istisna eklenmez, kod değişmez — yeni tablo sonrası yeniden koşu kullanıcı adımı), binary geri alma ön koşulu (00136 ve Faz D'nin yenileri),
M16 Faz H migration sırası, M17-02 ölçümü, ops rol üyelikleri, **Q64'ün kullanıcı teyidi** (Q64 (a) cevaplandı (kullanıcı, 2026-12-22; üretim teyidi alındı — özellik üretimde kapalı kalır, parity listesi boş; açılması ayrıca sorulur); M17-33'ün davranışı
parity anahtarının arkasındadır, üretimde liste boştur — teyit gelmeden hiçbir işletme listeye girmez; teyit (a)'yı değiştirirse geri alma
M17-33'ün tek commit'idir, `git revert`). **Hiçbir işletmenin anahtarı** Q64'ün kullanıcı teyidi gelmeden, gölge ölçüm
okunmadan ve **M17-28 birleşmeden** açılmaz (M17-32'nin kesimi bugünkü çözümdür; tarihli kesim M17-28'in — M17-32 üçüncü göz B6).

**Yayın kapısı kontrol listesi (M17-37 hazırlığı, 2026-12-22).** Bir işletmenin anahtarı ancak bütün satırlar **kapalı** okununca açılır;
her satırın kanıtı ve sahibi yanındadır. Kaynak: Faz D kartları (M17-28, M17-31, M17-32, M17-33, M17-52) ve ADR 0053 (§2.6 anahtar ve geri
dönüş, §3.3 bedeller). Durum sütunu bu listenin yazıldığı günündür; kapanış her satırı yeniden okur.

| # | Kapı | Kapanış koşulu ve kanıtı | Sahibi | Durum (2026-12-22, ikinci okuma) |
|---|---|---|---|---|
| 1 | **Anahtar kapalı, liste boş** | Üretimin `TAPPA_PARITY_TENANTS`'ı boş (hiçbir manifestte yok; değer repoda yok — `TestParityKey_TheValueIsNotInTheRepository`). Anahtarı yalnız kapalı liste sorar (`TestParityKey_OnlyTheClosedListAsks`, `TestParitySwitch_EveryAskerIsOnTheClosedList`; `internal/domain/ledger/parityaskers_test.go` — `parityAskers` M17-32'de boş, `claimParityAskers` M17-33'te talebin iki sorusu, Work Hours okuyucuları M17-34 ile girer). Kapı 2–9, 12 ve 13 kapanana dek liste boş kalır. | koordinatör (tarama CI'da) | açık — liste boş, beklenen durum |
| 2 | **M17-28 birleşmeden hiçbir işletme açılmaz** | Parity yolunun kesimi tarihli çözücüden (M17-28'in `readCutoffs` devri — M17-28 kartı *"M17-32'den devir"*): `ledger.readCutoffs` `dayread`'e taşınmış, `cutoffOf` gün başına; `main`'e birleşme kullanıcının deploy kararıdır. | yapıcı (taşıma) · kullanıcı (birleşme) | **kod yarısı kapandı** — `ledger.readCutoffs` `ParityCutoffs`'u (kişi başına `dayread.Read`, gün başına `facts.CutoffOf()`) çağırır; M17-34 paylaşılan dalda (`bae589b1`). `main`'e birleşme kullanıcının deploy kararıdır (açık) |
| 3 | **Varlık ↔ parity farkının sayısı** | Üretimin sayısı `cmd/presencegap`'in gölge ölçüm Job'undan (madde 1; `deploy/README.md` → *"M17-37 — varlık ↔ parity farkı ölçümü"*); CI'da seed kaydı yok, test atlar (yukarıdaki madde); seed'in şekil denetimi yazıldı (sayı değil). Sayı tarihli tabloda. | kullanıcı/ops (Job) · yapıcı (tablo) | açık — komut hazır, üretim sayısı yok |
| 4 | **`EXPLAIN` yeniden ölçümü** | `ListCountablePunches` ve iptal anti-join'li `ListWorkedShiftEvents`'in planı seed'de, çıplak parametreyle (API-8 yöntemi), sorguların başlığında. Not: anti-join zincir aramalarının planını değiştirdi; `TestChainLookups_ReadTheirPartialIndexes` ve `TestChainGuarded_ReadsTheVoidAntiJoinsPlans` (`b756eecf`) kısmi indekslerin hâlâ okunduğunu CI'da ölçer. | yapıcı | **ölçüldü** (2026-12-22, `8b44d456`): iki sorgunun genel planı çıplak parametreyle, başlıklarında tarihli; ölçüm M17-33'ün geçici test veritabanında. **Seed yarısı da ölçüldü** (2026-12-22, `m17-37-seedexplain`): eski 500'ün sebebi ortamdı — veritabanı `seed.sql`'le yüklenmiş, `scripts/seed.sh`'in 2. adımı (seedkeys) koşmamıştı; `m17-37-seedcheck` (`7f3c71d0`) bunu ilk dokunuştan önce adıyla reddeder. seedkeys'ten sonra seed günü simüle edildi; iki sorgu seed'de (`tappa_app`, işletme bağlamı, `ANALYZE` sonrası; KF 106 satır, pencere 78 döndürür, iptal ve inceleme yok) genel ve özel planla okundu: genel planda ikisi de `transactions_tenant_occurred_idx` + `employees` bir kez hash'lenir (Hash Right Join), öteki üç birleşim ve anti-join satır başına + Sort (~1,2 ms), özel planda Seq Scan + hash birleşimleri + bir kez Materialize edilen iptal tarafı (~0,5–0,6 ms). `ListWorkedShiftEvents` seed'de `transactions_tenant_employee_directed_idx`'i **okumaz** (78 satırı sıralar); geçici veritabanının 24 000 satırlık okuması ölçeğin kaydıdır, seed'inki yalnız biçimin. Ayrıntı sorguların başlığında |
| 5 | **Manifest bağlantısı** | `TAPPA_PARITY_TENANTS` bir k8s Secret'tan (ya da GitHub `production` ortamından) deployment env'ine bağlı; bağlantı ve ilk değer tek, kullanıcı onaylı değişiklik; değer repoya girmez. | kullanıcı (onay) · yapıcı (manifest) | açık — `deploy/k8s`'e dokunulmadı |
| 6 | **Q64 kullanıcı onayı** | Talep kartının parity koşulu: (a) paylaşılan dalda uygulandı (M17-33), **üretime kullanıcı onaylamadan çıkmaz**; onay `open-questions.md`'de tarihli. Çalışanın sonuç ekranını değiştirdiği için CLAUDE.md §9 gereği sorulur. | kullanıcı | **kapandı** — cevaplandı (kullanıcı, 2026-12-22) — (a); üretim teyidi alındı, özellik üretimde kapalı kalır (kapı 10) |
| 7 | **Q100** | Kademenin şube/departman düzeyi o günün birim atamasından (öneri (a)) — M17-28'in birleşme kapısı; CLAUDE.md §5 cümlesi Q96 usulüyle güncellenir. | kullanıcı | **kapandı** — (a), 2026-12-22 (koordinatörün aktardığı karar); M17-28 ve M17-31 birleşebilir |
| 8 | **Talebin kesim devri** | Talebin parity günü ile raporun günü aynı kesimden: `claim.readPerson`'ın `effective_day_cutoff` + `tap.SwitchedDayCutoff` kaynağı ve `ledger.readCutoffs` tarihli çözücüye **aynı değişiklikte** taşınır (M17-28 kartı *"M17-33'ten devir"*, `m17-33-work`). Dokunuş anı tarafı zaten `dayread.Cutoff`'tur (`claim.go`, `dayread.Claim`). | yapıcı (M17-28 ile) | **kapandı** — `m17-33-cutoff` (`605bc5b5` + `f4e329e2`): `readParity` kesimi `ledger.ParityCutoffs`'tan gün başına okur; `TestParityClaimDB_TheClaimsDayIsTheReportsDay` düzeltmesiz kırmızı ölçüldü; iki mercek ONAY; FF zincirinde 36'dan sonra (`0d167b9d`) |
| 9 | **M17-52 — dokunuş anının okuyucuları** | Birleştiyse iptal edilmiş `in` açık sayılmaz; birleşmediyse duyuru madde 2'nin ek cümlesini taşır (tap ekranı *"Clock out"* tahmin eder, uygulamanın hatırlatması o girişe göre kurulur). Kart tap yoluna dokunduğu için **kullanıcı onayı** kapıdır; yayın onu beklemez. | kullanıcı (onay) · yapıcı | **kapandı** — kullanıcı onayı (a) (2026-12-22, koordinatörün aktardığı karar); M17-52' paylaşılan dalda (`c7bfd20a`, baş `d08b2415`'te; ölçüldü 2026-12-22). Duyurunun koşullu ek cümlesi (D1, *"M17-52 birleşmediyse"*) kullanılmaz |
| 10 | **Parity'nin üretimde açılması** | Parity'nin üretimde açılması ayrıca kullanıcıya sorulur: kapı 1–9, 12 ve 13 kapandıktan sonra ilk işletmenin `TAPPA_PARITY_TENANTS`'a girmesi ayrı, tarihli bir kullanıcı kararıdır (Q64'ün üretim teyidi özelliği kapalı tutar, açmaz). | kullanıcı | açık — sorulmadı |
| 11 | **`Staff.Move`'un domain kapsam kontrolü** (LOW) | `Move`'un kapsamı bugün yalnız rota kapısıdır (`scopeHeadOffice`, `internal/handler/scope.go`); domain'de ikinci kontrol yok (M17-31 kartının adlandırılmış seçimi). Derinlemesine savunma: `Staff.Move` işlemin içinde aktörün merkez olduğunu sorar (`permission.HeadOffice`), değilse rotanın cevabıyla aynı ret; bir domain testi şube yöneticisinin `Move`'unu reddeder. Yayını bloklamaz. | yapıcı | **yapıldı** (`9d7920ac`, `m17-37-prep`): `Staff.Move` üyeliği kendi işleminde okur ve `permission.HeadOffice`'i sorar, kişiyi okumadan önce; şube yöneticisi `ErrHeadOfficeOnly`, hiçbir şey yazılmaz; panel rotanın 403'ünü verir. `TestStaffMove_ABranchManagerIsRefusedInTheDomain` ve `TestEmployeeMove_TheDomainsHeadOfficeRefusalIsTheRoutes` kontrolsüz kırmızı ölçüldü. Güvenlik ONAY (iki LOW düzeltildi); üçüncü göz RED (runbook sayımının yanlış 0'ı, MEDIUM) → ikinci tur: sayım bloğu rol ve işletme kemeriyle, test kontrolü kişiyi okumadan önce bağlar (bilinmeyen kişi, aynı yerleşim, kapsamı dolu şube yöneticisi) → iki mercek ONAY (`353050ff`); son tur (bağlı şube yöneticisinin kendi satırı, sunucu logu cümlesi) `b22eb749`, koordinatörün denetimi OK. **Kapandı** — paylaşılan dala inmesi FF zincirindedir (satır 12) |
| 12 | **Faz D kartlarının birleşmesi** | Her kartın üçüncü göz ve güvenlik onayı ve yeşil CI'ı, sonra paylaşılan dala birleşmesi; `main`'e geçiş kullanıcının deploy kararıdır (CLAUDE.md §10). | koordinatör · kullanıcı (`main`) | açık — paylaşılan dalda (baş `d6d75e03`, ölçüldü 2026-12-22) M17-27, 28, 29, 30 (arayüz `2a68b76f`, kanarya `d08b2415`), 31, 32, 33'', 34, 35''' (`d0becc0b`), 36 (`baa60553`), 33'ün kesim devri (`0d167b9d`), 52' (`c7bfd20a`) ve CLAUDE.md partisi (`d6d75e03`). FF zincirinde kalan: M17-37 hazırlığı `1cc15e6a` → gölge ölçüm aracı `03af7a31` → kapanışın ön okuması (`m17-37-close`). `main`'e geçiş kullanıcının deploy kararıdır |
| 13 | **M17-36 Kabul 2 — dosyanın elle açılışı** | Kabul 2: üretilen XLSX LibreOffice/Excel'de açılır (kart: *"yapıcı bir kez elle doğrular"*) — birim dosyası ve kişi dosyası. Bu makinede elektronik tablo uygulaması yok (ölçüldü), bu yüzden **kullanıcı adımıdır**; sonuç tarihli olarak M17-36 kartına yazılır. | kullanıcı (açılış) · yapıcı (kayıt) | açık — açılmadı |

Satırların hiçbiri kapanmadan bir işletme açılırsa geri dönüş madde 4'ün zorunlu sırasıdır (önce kilitler açılır, ölçüm sorgusu 0, sonra
liste — ADR 0053 §2.6).

**CLAUDE.md taslakları — toplu inceleme için (M17-37 kapanışı, Q96 usulü; 2026-12-22).** Bu bir çalışma notudur: metinler CLAUDE.md'ye
**yazılmadı**. Koordinatör hepsini tek partide inceler; onaylanan her metin, kartı paylaşılan dala birleşirken ayrı bir `docs(claude)`
commit'iyle yazılır. Kapanışta bu not silinir ve yerine tek satır kalır (hangi commit hangi metni yazdı). Her taslağın olguları,
yazıldığı anda kartın dalında ölçüldü (dal ve SHA yanında). Kart birleşmeden önce değişirse metin birleşmede yeniden okunur.

- **T1 — §3, `internal/domain/claim/` girdisinin sonuna (M17-33; `m17-33-work` `b3720cd8`, kesim devri `m17-33-cutoff` `0d167b9d`).**
  > Parity günü (M17-33): `paritychain.go` (`ParityDays`); anahtarı (`TAPPA_PARITY_TENANTS`) dört giriş sorar — `Offer`, `Open`,
  > `Submit`, `evaluate` — ve yalnız `parityFor` üzerinden (`TestParityKey_TheClaimAsksInTheFourEntryPoints`); okuma `readParity`:
  > `ListCountablePunches`, küme Q107 (b)'nin (`ledger.ClaimClass`), görünüm bütün işletme.
- **T2 — §5, *"Unutulan çıkış"* maddesinin talep cümlelerinden sonra (M17-33; aynı dal).**
  > Anahtarı açık işletmede (M17-32) talep kartı parity gününe bakar (M17-33, Q64 (a)). Çapa, tek sayılı bir parity gününün açık
  > punch'ıdır: çıkış eksikse açık `in`, giriş eksikse günün tek `out`'u. K4, gösterim sayısı, metin ve tek düğme değişmez. K4 zincirin
  > kuralıdır ve gününü okuma anında, kişinin kesimiyle okur (Q102 (a)). Tekrar süzgecinin günden düşürdüğü punch talebin kümesinde
  > kalır ve K4 onu sayar. `business_day_start`'sız çapa kart almaz (Q103 (a)). Pencere çapanın iş günüdür, çapanın 5 dk dilimi
  > hariç; 18 sa sınırı yoktur. Hâlâ bugünün gününde açık olan giriş, çıkış talebine konu olmaz (Q108 (b)). Onay, talebin satırı
  > kümeye eklenince gün çift sayılı oluyorsa kapatır (Q104 (a)). Bekleyen talep karar anında yeniden yargılanır; artık geçerli
  > değilse onay satır yazmaz, ret yine karar verir. Anahtarı kapalı işletmede zincir aynen.
  > Talebin parity günü raporun günüdür: kesimi `ledger.ParityCutoffs`'tan, M17-28'in tarihli çözücüsüyle gün başına okunur
  > (`readParity`, M17-37 kapı 8).
  Not (ikinci okuma, 2026-12-22): kapı 8 `m17-33-cutoff`'ta kapandı (`f4e329e2`, `TestParityClaimDB_TheClaimsDayIsTheReportsDay`);
  yukarıdaki son cümle o kapanışın metnidir. K4'ün *"kişinin kesimiyle"* ifadesi zincirin kuralıdır (dokunuş anı, `dayread.Cutoff`) ve
  aynen kalır.
- **T3 — §3, `internal/domain/shifts/` girdisinden sonra, yeni iki girdi ve bir paket (M17-31'in `rows.go`'su, M17-34, M17-35, M17-36;
  `m17-36-export` `a4120167`, 34' ve 35' içinde).** 5d3c8733'ün önerisi (gün modalı) ikinci girdinin içine alındı.
  > ```
  > internal/domain/workhours/  Work Hours sayfasının domain'i (M17-31…M17-36, ADR 0052/0053). `rows.go` (M17-31): birim haftasının
  >                       üyeliği. Bir punch'ın birimi `UnitOf`'tur: Pazartesi'deki ev birimi bu mekândaysa o birim, değilse
  >                       mekânın kendi birimi; ziyaretçi yalnız mekân biriminde görünür. Haftası okuma anındaki iş günüdür
  >                       (M17-28). Satır kümesi: ev kadrosu ∩ istihdam penceresi ∪ o birime düşen ham satırı olanlar. Bu
  >                       dosya rakam hesaplamaz. Gün modalının ve kişi görünümünün tipleri `day.go` ve `person.go`'da; dışa
  >                       aktarım `export.go`, öneri `suggest.go`.
  > internal/domain/workhours/grid/  grid'in okuyucusu (M17-34). Tek hesap yolunu (`ledger`) ve hafta kilidini (`worklock`) çağırdığı
  >                       için ayrı pakettir; panelin altında onu kimse import etmez. Birimin haftası bir kez okunur
  >                       (`readWeek`). Görüntü satırla tek yardımcıda buluşur: `frozen()`, görünümün tek ayrımıdır; şube
  >                       görünümü dondurulmuş elsewhere dakikasını okumaz (Q99 (b)). Gün modalı (M17-35, `day.go`) aynı
  >                       okumanın bir kişiye süzülmüşüdür; penceresi H(D)..H(D+1), liste `UnitOf`'la, şubenin göremediği mekân
  >                       bir cümle. Kişi görünümü (M17-36, `person.go`, `personday.go`) kartın kendi okumasıdır, kartın
  >                       görünümünde, bütün birimlerin punch'larıyla. Şube görünümünde görünüm dışı mekânın çiftleri tek
  >                       *"Times not shown · {süre}"* satırına katlanır; bir ucu dışarıda olan çift bütünüyle gizlenir;
  >                       inceleme ve bekleyen sayıları yalnız görünümdeki kayıtlardandır. Dışa aktarımın (`export.go`) tavanı
  >                       dosyanın tamamı için `ledger.ReportEventCap`'tir; sayaç `readWeek`'in içindedir.
  > internal/xlsx/        tek sayfalı XLSX yazıcı (M17-36 seçim 2), yalnız stdlib (`archive/zip` + `encoding/xml`): her metin
  >                       inline string, formül yok. Veritabanı okumaz, rakam hesaplamaz.
  > ```
- **T4 — §3, `internal/handler/` girdisinin sonuna (M17-34, M17-35, M17-36, M17-30; dallar yukarıdaki gibi, M17-30 `m17-30-ui`
  `2a68b76f`, M17-36 `m17-36-export` `baa60553`).**
  > Work Hours (M17-34…M17-36, M17-30): `workhours.go` (grid, kilit ve açma), `workhoursday.go` (gün modalı; kipleri `unit`,
  > `elsewhere`, `person`; `person` kipi kartın kapısıdır, kartın görünümünde), `workhoursexport.go` (birim dosyası, en çok 62 gün),
  > `workhoursperson.go` (kartın Work Hours tablosu, kişinin XLSX ve PDF dosyası). Gün modalının manuel diyaloğu, onayı ve reddi
  > M17-30'undur: `/admin/work-hours/day/manual`, `/admin/work-hours/day/decide`; iki yazma da `mountWriting`'dedir. Diyalog yalnız
  > aktif mekânları sunar. `person` kipinde ekleme yoktur (M17-36 seçim 12): diyaloğun GET'i ve her POST'u kapıdan hemen sonra, hiçbir
  > okumadan önce kartın 404'ünü verir; listelenen bekleyen kayda onay/ret açıktır (`TestWorkDayPerson_TheWritesAnswerTheCardsOne404`). Kurallar domain'lerde kalır: verdict `manual.Recorder`'ın (`Preview`), kararın kapısı
  > `review.(*Reviewer).Decidable`'ın (`Record`'un kendi yolu, INSERT'ten önce durur, hiçbir şey yazmaz), kilit domain'lerin. Anahtarı
  > kapalı işletmede her Work Hours rotası (kartın iki dosyası dahil) yönlendiricinin kendi 404'ünü verir; sekme ve kartın Work Hours
  > tablosu çizilmez.
- **T5 — §9, *"İK etiketlerinin palet istisnası"* paragrafı (M17-34 Kabul 13; M17-35'in iki işareti; aynı dal).** Değişen cümleler:
  > … ve ziyaretçi etiketinin yazısı `#B45309`'dur. Work Hours grid'inin beş işareti de bu istisnadadır (M17-34, ADR 0052 K4, Q97):
  > inceleme halkası `#7C3AED`, bekleyen noktanın zemini `#B45309` ve rakamı `#FFFFFF`, tek sayılı rozetin çerçevesi `#B45309`,
  > elsewhere kutusu `#1D4ED8`. Bu on sekiz değer (altı çift, ziyaretçi yazısı ve grid'in beş işareti) paletin dışında sayılı bir
  > istisnadır … yalnız İK şablonlarında kullanılır (`hrLabelTemplates`: `pages/shifts.templ`, `pages/shiftedit.templ`,
  > `components/leavequick.templ`, `components/leavepending.templ`, `pages/workhours.templ`, `components/workday.templ`; gün modalı
  > grid'in iki işaretini, `wh-elsewhere` ve `wh-ring`'i, yeni değer okumadan kullanır; yenisi bilinçli eklenir). Grid'in işaretleri
  > çizildikleri her zeminde AA'yı geçer: yazı 4,5:1, yazı olmayan işaret 3:1 (`TestHRLabels_TheWorkHoursMarksReachAAOnTheirGrounds`).
  > Amber yazı olarak yalnız ziyaretçi etiketinde ve yalnız paper ile zebra zemininde durur. Renk tek başına anlam taşımaz: elsewhere
  > kutusunda hep mekân adı ya da *"Elsewhere"* yazar; halkanın ekran okuyucu metni *"{n} to review"*'dur; bekleyen işaretinin
  > kelimesi vardır. Çalışılan saat çipi ve köşe rozetinin öteki iki tonu paletin içindedir.
  Not: bugünkü metin *"bugün `pages/shifts.templ`"* der; listede beş dosya daha var. Cümle bu yüzden
  M17-34'ten bağımsız olarak da eskidir.
- **T6 — §7, *"Asla loglanmaz"* listesine, izin ret gerekçesinden önce (M17-30 kartının önerisi; `m17-30-ui` `777fccc1`).**
  > manuel kaydın ret notu (M17-30; gün modalının *Reject* notu ve inceleme kuyruğununki — hata mesajı ve `audit_log` `detail`'i dahil);
  Bugünkü §7 metni ret notunu anmıyor (ölçüldü, `c5d14a72`). 71515316'nın mesajı notun log'a ve `detail`'e gitmediğini söylüyor.
  Bağlayan testler (ikinci okuma, 2026-12-22, kanarya `13e3117d`'de adları okundu): gün modalı için
  `TestWorkDayManualDB_TheRejectNoteIsKeptAndNeverLeaks`, inceleme kuyruğu için `TestReviewDecision_AReadableFormNeverLogsItsNote`
  (kanaryanın kendi commit'i `42292c38`) ve `TestReviewDecision_AMalformedFormNeverLogsWhatWasSubmitted`; kuyruğun audit `detail`
  yarısı `TestReviewDB_ADecisionWritesTwoRowsAndChangesNoTransaction`.
- **T7 — §5 (M17-30).** §5'te gün modalının manuel kaydı için yeni cümle **gerekmez**. Mekânı seçilen kayıt (`Entry.AtVenue`) §5'in
  *"Manuel kayıt"* maddesinin kurallarını değiştirmez: verdict, öz-karar ve eş mekân aynıdır. 001bd6ee'nin mesajı da
  Transactions formunun profil kuralının değişmediğini söylüyor. Öneri: §5 dokunulmaz; T4'ün cümlesi yeter.

**Duyuru ve rehber notu taslakları — kullanıcı onayı için (M17-37 yayın madde 2; 2026-12-22).** Metinler ürüne ve rehbere
**yazılmadı**; onaylanan metin ayrı bir commit'le girer. `{…}` yer tutucuları açılış kararıyla doldurulur. Her cümlenin olgusu yanında.

- **D1 — panel duyurusu** (anahtarı açılan işletmenin sahibine ve merkezine; panel metni İngilizcedir):
  > **Work hours are now counted by punch order**
  > From {date}, hours at {business} are counted by punch order within each business day: the first punch pairs with the second,
  > the third with the fourth, whichever button was pressed; two punches less than 5 minutes apart count once. Past weeks are read the same way, so totals you have seen before can
  > change. A voided punch is left out of the count, so voiding a punch can now raise a day's hours as well as lower them. Pending
  > requests for a missing clock-in or clock-out are checked again against the new count when you decide them.
  Olgular: punch sırası ve iş günü (M17-27, ADR 0052 K1/K2); 5 dk süzgeci (M17-27 DD-01…04; rehber §9.4 aynı cümleyi taşır —
  üçüncü göz, 2026-12-22); geçmiş haftalar (ADR 0053 §2.6, anahtar açılınca bütün dönemler);
  iptalin saati artırabilmesi (Ç3'ün bedeli, M17-32 seçim 4); talebin karar anında yeniden yargılanması (M17-33 seçim 6).
  **M17-52 birleşmediyse** eklenecek cümle:
  > One thing still follows the old count: at the moment of a tap, a voided clock-in is still read as open, so the tap screen
  > suggests "Clock out" and the app's "still clocked in" reminder follows that clock-in.
- **D2 — rehber notu** (`docs/api/integration-guide.md` §9.4'ün başına, iki dilde birlikte; eşlik testleri iki dili birlikte okur):
  > The first businesses move on {date}. Each is told at least one pay period before; ask the business which period is its first.
  TR (`integration-guide.tr.md`'nin aynı bölümü):
  > İlk işletmeler {tarih} tarihinde geçer. Her biri en az bir bordro dönemi önceden bildirilir; ilk dönemini işletmeye sorun.
  Not: rehber herkese açıktır; hangi işletmenin ne zaman geçtiği orada adlandırılmaz. §9.4'ün anlam bölümü M17-32'de yazıldı ve
  değişmez; not yalnız tarihi ekler.

**Bu partinin dışında.** M17-28'in, M17-31'in ve M17-32'nin CLAUDE.md metinleri paylaşılan dalda yok (ölçüldü, `c5d14a72`). Koordinatörün yerel `docs(claude)` commit'lerinde yazılı (`e4bd0dae`, `dbd12ce7`; FF zincirini bozmasın diye bekletiliyor). Burada taslakları yok; T1–T7 onlarla birlikte tek parti incelenir.

**Kabul kriterleri.**
- Kapanış maddelerinin her biri CI koşusuyla ya da adlandırılmış testle kanıtlı; koşu numarası `state.md`'de.
- Güvenlik denetimi (iki mercek) ONAY; bulgular düzeltildi ve yeniden denetlendi.
- Gölge ölçümün yöntemi ve araçları hazır; sayılar geldiyse tarihli tabloda, gelmediyse kullanıcı adımı olarak kayıtlı.
- Duyuru ve rehber notu taslakları kullanıcıya sunuldu; onaylanan metin commit'te.
- `deploy/README.md`'ye *"M17-37 — Faz D"* kontrol listesi: anahtarın biçimi ve açılış adımı, **geri dönüşün zorunlu adımı** (kilitleri
  aç → ölçüm sorgusu 0 → listeyi değiştir; atlanırsa kurtarma sırası), geri dönüş bedeli, `main` kapıları.
- Geri dönüş provası bir DB testinde: anahtarı açık işletmede kilitli hafta → açma → ölçüm sorgusu 0 → anahtar kapalı → bekleyen `flag`'e
  karar yazılabiliyor; açmadan anahtar kapatılınca aynı karar `ErrWeekLocked` (adlandırılmış davranışın kanıtı).

**D testleri.** — (Faz D'nin bütün D vakaları kendi kartlarında; kapanış onları tam takımda bir kez koşar.)

**Tuzaklar.**
- **Gölge ölçüm doğruluk kanıtı değildir.** Büyüklük içindir; motorun doğruluğu M17-27'nin vakalarıdır (M17-02 *Tuzaklar*).
- **Ölçüm kimliği yazamamalıdır.** Sahip rolüyle koşan sorgu RLS'i atlar; sayım için kabul edilebilir, yazma için değil.
- **Duyurusuz açılış** bordro tüketicisine rakamın *"kendiliğinden"* değiştiğini gösterir (m17-ik *Riskler*). Rehber notu bir dönem önce.
- **Komutlar `;` ile zincirlenmez;** her adımın çıktısı ayrı okunur.

**Kapsam dışı.** Zincir okuyucusunun kaldırılması (*Sonra*); varlığın parity'ye bağlanması (ölçüme bağlı ayrı soru); Faz E'nin sütunları;
`main`'e birleştirme ve deploy (kullanıcı).

## M17-52 — Dokunuş anının okuyucuları iptali görür

> **USER kararı (2026-12-22): Q109 = (a); üretime çıkış ayrı kapı.** Kullanıcının onayı geldi: iptal edilmiş kayıt yön zincirinden
> düşer; iptal olmayan işletmede sonuç birebir aynıdır ve bunu bir test kanıtlar. Kod yazılabilir; `main`'e ve üretime çıkış ayrı bir
> karardır.
> Karar iki kez teyit edildi: ikincisi 2026-12-22 13:12Z (*"Hepsi evet"*; kapsam aynı, `main`'e birleştirme yok).
> Talep kuyruğunda değişen tek şey (M17-52, üçüncü göz): çapası sonradan iptal edilen bekleyen talep artık `StateResolved` okunur (*"no longer applies"*), onayı yine `ErrAnchorVoided` ile reddedilir (`TestInspectDB_APendingClaimOnAVoidedAnchorNoLongerApplies`).

- **Bağımlılık:** M17-29 (`transaction_voids` ve iptal anti-join'i). **Kullanıcının onayı kapıdır:** kart tap yoluna dokunur (CLAUDE.md
  §5'in yön kuralı ve §9 — tap ekranının tahmin ettiği düğme değişebilir); onay gelmeden yazılmaz. Faz D'nin sırasının dışındadır
  (*Liste düzeltmesi* 7): yayını (M17-37) beklemez, yayın da onu beklemez. ADR 0053 §3.3'ün *"dokunuş anı iptali görmez"* bedelini kapatır
  (M17-29 seçim 13).
- **Kırmızı çizgi:** §4.3 (iptal tablosu okunur; `transactions`'a dokunulmaz), §4.4 (sayaç ilerletmesi değişmez), §4.6 (dokunuş yine
  yazılır; okuma hatası dokunuşu düşürmez — fail-soft), §5 (yön hesaptır, politika değildir), §9 (tap ekranının metni değişmez).
- **Araç:** agent `tappa-security-auditor`, skill `tappa-sun` (tap yolunun sırası) · **Mercek: iki** (yön ve tahmin; kilit envanteri ve
  fail-soft)
- **Commit:** `feat(tap): let the tap moment's readers skip a voided punch`

**Amaç.** İptal edilmiş bir punch'ı dokunuş anının okuyucuları da saymasın: iptal edilmiş bir `in` artık açık giriş değildir, sonraki
dokunuş *"Clock in"* tahmin edilir ve `in` yazılır; varlık ve Pass'in şeridi o kişiyi içeride göstermez.

**Kart seçimleri.**
1. **Kapsam: dört okuyucu, tek süzgeç.**
   - Yön ve tahmin: `GetLastOpenTransaction` (`db/queries/transactions.sql:16`) — dokunuş yolu ve `tap.PredictDirection`
     (`internal/domain/tap/decide.go:694`) bu sorgudan beslenir; motor saftır ve değişmez, değişen girdisidir.
   - Varlık: `internal/domain/tenant/presence.go`'nun okuduğu açık giriş.
   - Pass'in şeridi: `internal/domain/ledger/tape.go` (`tapeAt`, `:108`; `checkoutChain`, `:194`).
   - Talebin sınıflaması: `tap.ClassifyCheckout` (`decide.go:964`) zinciri `internal/domain/claim/chain.go`'dan alır; zincirin
     sorgusu iptal edilmiş satırı okuyorsa aynı süzgeç uygulanır, okumuyorsa kart bunu ölçer ve yazar.
   Süzgeç M17-29'un anti-join'idir; ikinci bir tanım yazılmaz.
2. **Kilit envanteri değişmez.** Anti-join `transaction_voids`'u düz okur (satır kilidi yok); tap'in kilit envanterine hiçbir şey eklenmez
   ve M17-31'in *"tap beklemez"* ölçüleri aynen geçer.
3. **Sıcak yol.** Okuma `GetLastOpenTransaction`'ın aynı ifadesindedir (ek tur yok). Gereken indeks ayrı bir migration dosyasındadır
   (sıcak tablo kuralı, §6; kendi `lock_timeout`'u).
4. **Fail-soft.** İptal okuması bugünkü sorgunun parçasıdır; hata bugünkü sorgu hatasıyla aynı yoldan gider, yeni bir hata yolu açılmaz.
5. **Anahtarsız koşar.** Anahtar kapalı işletmede iptal yazılamaz (FD-1), yani tablo o işletmede boştur ve sonuç bayt bayt aynıdır. Tap
   yolu anahtarı sormaz; M17-32 seçim 1'in kapalı listesi değişmez.
6. **Metin değişmez.** Tap ekranının düğmeleri, sonuç ekranı ve uygulamanın ekranları aynı kalır; değişen yalnız tahminin girdisidir.
7. **Holding.** Holding satırı iptal edilemez (FD-19); eş mekân yolunda süzgeç boş kümedir.

**Kapsam.** Sorgu değişiklikleri, gerekiyorsa indeks migration'ı, `make gen`; ADR 0053 §3.3'e kapanış notu; CLAUDE.md §5'in yön
paragrafına önerilen cümle (Q96 usulü, ayrı `docs(claude)` commit'i).

**Dokunulan dosyalar ve tablolar.** `db/queries/transactions.sql` ve şeridin sorgusu, `internal/store/` (üretim),
`internal/domain/tenant/presence.go`, `internal/domain/ledger/tape.go`, ölçüme bağlı olarak `internal/domain/claim/chain.go` ve
`internal/domain/checkin/checkin.go`, `db/migrations/` (indeks, ayrı dosya). Yazılan tablo yok.

**Kabul kriterleri.**
- İptal edilmiş `in`'den sonraki dokunuş `in` tahmin ediliyor ve `in` yazılıyor; iptalsiz aynı fikstürde `out` (pozitif kontrol).
- Varlık ve Pass'in şeridi iptal edilmiş `in`'i açık saymıyor.
- Anahtar kapalı ve iptalsiz işletmede tap golden'ları ve `TestDecide_` önekli testler değişmeden yeşil;
  `TestPhaseB_ThePersonsTapLockIsUnchanged` yeşil.
- M17-31'in dört *"tap beklemez"* vakası yeşil.
- Talebin sınıflaması iptal edilmiş satırı okuyorsa, iptal edilmiş `in`'in ardından kart açılmıyor; okumuyorsa ölçüm raporda.

**D testleri.** —

**Tuzaklar.**
- İptal ile dokunuş yarışırsa, iptal commit etmeden okunan dokunuş eski yönü alır. Kabul edilen yarıştır: kayıt yazılır, saat parity ile
  okunur.
- `PredictDirection` saftır; süzgeç sorgudadır. Süzgeci motora taşımak `TestDecide_` tablolarını değiştirirdi.

**Kapsam dışı.** Zincir okuyucusunun kaldırılması (*Sonra*); varlığın parity'ye bağlanması.

# Faz E — Fazla mesai (kart listesi; ayrıntı faz başında)

| Kart | Başlık | Kapsam (tek satır) | Kaynak | D testleri | Mercek |
|---|---|---|---|---|---|
| M17-38 | Fazla mesai motoru (saf, sunucu) | haftalık bakiye (eşik, kredi tavanı, kısmi istihdam haftasında kesinti yok); aylık netleştirme; uygunluk (dönemli ödeme tipi aylık + tam zamanlı + kontrat saati > 0); istisnalar (`no_punches`, `no_fixed_hours`); bitmemiş hafta netlenmez; tatil kredisi ayarı; M17-09 notu: izin günleri haftaya ya da ayın `ReadWindow`'una açılır, takvim ayına değil (PW-07'nin penceresi takvim ayıdır; `ReadWindow` aynı istekte 35 gün verir) ve uygunluk okuması `payperiods.go`'nun gece yarısı UTC `civilDay`'ini `workweek.DateIn(…, time.UTC)` + `Resolve` ile okur; kişi kümesi için M17-40'ın notu | HR-REF §3.2.7, §4.4.1–§4.4.3, §4.7/11–12, §4.7/15 | OT-01…09, MN-01…11 | iki |
| M17-39 | Work Hours ve Shifts'in Fixed / Overtime / Planned / Difference sütunları aynı fonksiyondan | ev satırı (çalışılan − Fixed, işaretli) ve ziyaretçi satırı (bütün saat); Planned birimin planından; Shifts grid'inin Fixed ve Overtime'ı sunucuya taşınır (PAGES §A.13'ün önerisi) | HR-REF §4.3.7; PAGES §A.13, §B.5.2, §B.12, §B.14/3 | GC-01…04 | iki |
| M17-40 | Overtime sayfası | ay adımlayıcı; hafta hücreleri (*week not over*, *started or left mid-week*, *—*, izin satırı); Month Net; uygunsuz satırlar ve nedenleri; şube ve merkez; satırın ev birimi **ayın son günündeki** atamadır (M17-08'in aylık okuması, HR-REF §1.2.5; M17-09 notu: o gün sonraki ayın haftasında olabilir — M17-08'deki adlandırılmış bedel); kişi kümesi (`InPayroll`) takvim ayı yerine ayın `ReadWindow`'u üzerinde sorulmazsa sınır haftasının fazla mesaisi hiçbir ayda sayılmaz (M17-09 denetimi ölçtü: 2026-06-30 çıkış, 08-01 giriş) — kart belgeye karşı ölçer ve seçer, bordro ihracı (§1.2.3) takvim ayında kalır; önbellek anahtarı şube + ay | HR-REF §1.2.5, §4.5.3; PAGES §C.1–§C.8 | — | iki |
| M17-41 | Faz E kapanışı | büyük testler bir kez, `make check`/`make audit`, güvenlik denetimi | — | — | iki |

## M17-38 — Fazla mesai motoru (saf, sunucu)

- **Bağımlılık:** Faz D kapanışı (M17-37). M17-09 (`workweek`: hafta, Perşembe kuralıyla ay, `ReadWindow`, `Employment`, `Contract`,
  `Resolve`), M17-21 (`leaverules.ClassOf`), M17-20/M17-22 (izin modelinin onaylı kayıtları), M17-24 (`hr_settings.leave_divisor`,
  `holiday_credit`, `public_holidays`), M17-31 (kilit görüntüsü ve `worklock.Freezer`), M17-32 (`ledger.ParityDays`, tek hesap yolu),
  M17-34 (Work Hours grid'i: okuyucunun evi, seçim 1).
  - Kullanıcı kararları: **Q69 (a)** (tatil kredisi işletme ayarı, varsayılan açık), **Q89 (a)** (her ücretli tatil, istihdamdayken, aynı
    gün izinliyse bir kez), **Q92 (a)** (punch'lı onaylı izin günü kredi vermez), **Q93 (a)** (işaretli her hastalık günü kademe sayar).
  - Taslağın açık soruları aşağıda **T1–T11**'dir (koordinatöre; numara verilince Q'ya çevrilir). Cevaplanmadan yapıcıya verilmez.
- **Kırmızı çizgi:** §6 *float yok* (dakika tamsayıdır; `workweek.CentiHours`). §4.6: motor hiçbir kaydı düşürmez, yalnız sayar. §4.5:
  okuyucu tek tenant bağlamında, açık `tenant_id` yüklemiyle. §7 log: izin tipi, gerekçe ve kişi adı loglanmaz; çıktı tipi taşımaz
  (ADR 0053 §2.2'nin sağlık verisi kuralı, K6).
- **Araç:** `tappa-db-migrator` (görüntü sütunları) · **Mercek: iki** (hesap motoru; Faz E'nin doğruluk çekirdeği) + `tappa-security-auditor`
- **Commit:** `feat(overtime): balance a week and net a month on the server`

**Amaç.** Kaynağın haftalık bakiyesini ve aylık netleştirmesini (HR-REF §3.2.7, §4.4.1–§4.4.3, §4.7/10–12, §4.7/15; PAGES §D.10) tek
saf pakette ve onu çağıran **tek** sunucu fonksiyonunda kurmak; OT-01…09 ve MN-01…11 ile kanıtlamak. Bu kartta hiçbir ekran rakamı
çizmez. Work Hours'un Fixed/Overtime sütunları (M17-39) ve Overtime sayfası (M17-40) aynı fonksiyonu çağırır, kopyasını yazmaz
(HR-REF §4.7/10; Faz D'den devir notu *"Tek hesap fonksiyonu"*).

Atıflar `1cc15e6a`'ya göredir; yapıcı kendi turunda yeniden okur.

**Kart seçimleri.**
1. **İki katman; okuyucu grid'in servisindedir, kredi tüketici arayüzünden gelir.**
   - **Saf paket** `internal/domain/overtime`'dır (ad önerisi). Yalnız stdlib ve `workweek`'i import eder. `go list -deps` testi
     `TestShiftplan_LinksOnlyTheStandardLibraryAndWorkweek`'in emsalidir; float taraması `TestShiftplan_HasNoFloat`'ın biçimidir. Kapsam
     hedefi **%90+**. Saat dilimi ve "şimdi" argümandır.
   - **Okuyucu `(*grid.Service).Overtime`'dır** (`internal/domain/workhours/grid`, ad önerisi). Kişi kümesi + ay (ya da hafta) alır; kişi ×
     hafta bakiyesini ve ay netini verir.
   - **Neden `workhours` değil — ölçüldü (`go list -deps`, `1cc15e6a`):**
     - `internal/domain/leave` zaten `workhours`'u ve `worklock`'u import eder. `workhours`'ta izin okuyan bir okuyucu döngü olurdu.
     - `grid` `leave`'i import etmez, `leave` de `grid`'i. `grid` izni bugün `shifts.Labels` tüketici arayüzünden alır
       (`internal/domain/shifts/grid.go:136`, `service.go` `New`).
     - Kredi de aynı biçimde gelir: `grid`'de tanımlı bir **tüketici arayüzü**. Ad önerisi `grid.Credits`; tek metodu işlemin
       `*store.Queries`'ini alır, freezer kilidin işleminde okuyabilsin diye.
     - Arayüzün tek üreticisi `internal/domain/leave/credit.go`'dur (yeni). Kablolama `cmd/tappa`'dadır. CLAUDE.md §7: arayüz tüketici
       tarafında.
     - `internal/db/leave_test.go` `leavePlaces` (`:1864`) `credit.go`'yu bilinçli satırla alır.
   - **Tek yol taraması.** `overtime.Week` ve `overtime.Month`'u ürün kodunda yalnız okuyucu çağırır.
     - Emsal `internal/domain/claim/paritychain_test.go:500-508`: AST, `ledger.ParityDays` sayacı, `parity.Compute` reddi.
     - Bu taban üstünde ikinci emsal `TestPresenceGap_CalledOnlyByTheMeasurement`'tır, `m17-37-measure` dalında; ortak başa o dal
       birleşince gelir.
     - İç içe checkout atlanır (T218 (a)); pozitif kontrol vardır. M17-39 ve M17-40 okuyucuyu çağırır.
   - **CLAUDE.md §3 satırı** Q96'nın usulüyle önerilir, ayrı bir `docs(claude)` commit'iyle. Öneri:
     `internal/domain/overtime/  fazla mesai motorunun saf aritmetiği (M17-38, ADR 0052): haftalık bakiye (eşik, kredi tavanı, kısmi
     istihdam haftasında açık yok), Perşembe kuralıyla ay neti, uygunluk ve nedenleri; yalnız stdlib + workweek, float yok. Tek
     çağıranı Work Hours'un okuyucusudur (grid.Service.Overtime); kredi leave'in tüketici arayüzünden gelir.`
2. **Parity yayın anahtarı** (ADR 0053 §2.6; Work Hours'un emsali). Kart seçimidir, soru değildir.
   - İşletmenin anahtarı kapalıyken okuyucu `ErrNotAvailable` döner ve hiçbir rakam vermez; zincir motorunun bir fazla mesai rakamı yoktur.
   - Okuyucunun anahtarı `grid.New`'e enjekte edilen fonksiyondur (alan; paket düzeyinde durum yok).
   - `internal/domain/ledger/parityaskers_test.go:20` `parityAskers`'a kendi satırını aynı değişiklikte ekler (ör. *"grid.New's on:
     overtime is the parity path's (ErrNotAvailable while the business's key is off)"*). Listede olmayan sorucu kırmızıdır.
3. **Haftanın girdisi motorun kendi türüdür:**
   - eşik (`Contract.WeeklyThreshold`), izin günü değeri (`Contract.LeaveDayMinutes(divisor)`), kredi günü sayısı, çalışılan dakika;
   - `Employed`, `CountsDeficit`, `Finished`, uygunluk.
   - Hesap HR-REF §4.4.2'nin anlamıdır, kendi sözümüzle (paketin alanları `Credit`, `Owed`, `Overtime`, `Deficit`, `Balance`):
     - kredi: kredi günü sayısı çarpı gün değeri, eşiği aşmaz;
     - yükümlülük: eşikten kredinin düşülmüşü;
     - fazla: çalışılan dakikanın yükümlülüğü aştığı kısım, aşmıyorsa 0;
     - eksik: hafta eksik sayıyorsa (`CountsDeficit`) yükümlülüğün çalışılanı aştığı kısım, saymıyorsa 0;
     - bakiye: fazla eksi eksik, işaretli.
   - Değer önce yuvarlanır, sonra çarpılır (`Contract.LeaveMinutes`; M17-09 notu).
4. **Ay neti** (HR-REF §4.4.3): yalnız bitmiş ve istihdam içindeki haftaların `balance` toplamı. `overtime = max(0, Σ)`,
   `deficit = max(0, −Σ)`; ikisinden en çok biri sıfırdan büyük. Ayın haftaları `Month.Weeks()`'tir (Perşembe kuralı).
   - Bitmemiş hafta toplama girmez ve *"week not over"* durumunu taşır (HR-REF §4.7/12).
   - Tamamen istihdam dışı hafta *"—"*dir (`Employed` yanlış).
   - Kısmi hafta *"started or left mid-week"*dir (`CountsDeficit` yanlış; OT-08, MN-07).
5. **Çıktı** (MN-06 ve OT-04 kredi bekler).
   - Kişi × hafta: durum, `worked`, `owed`, tavanlanmış haftalık `credit` dakikası, kredi günü sayısı, `OT`, `deficit`, `balance`, eksik
     işareti.
   - Ay: net OT, net deficit, Σ `credit` dakikası, uygunluk ve nedeni.
   - İzin tipi, gerekçe, punch satırı yoktur (seçim 13).
6. **Çalışılan dakika tek yoldandır.**
   - Okuyucu kişinin haftasını `ledger.ParityDays` ile, haftanın iş günleri üzerinden okur. Punch'ın haftası **iş günüdür**: Pazartesi
     03:00 çıkışı önceki haftadır (HR-REF §4.4.4). Haftanın dakikası `Day.TotalMinutes`'ların toplamıdır.
   - Koşu **tam** (kapsamsız) koşudur: kişinin bütün lokasyonları ve eş mekân satırları (HR-REF §4.4.2: bütün şubeler; grid'in ev
     satırındaki `full` koşusunun emsali, `grid/figures.go:130`). Görünüm ve eş mekân için **T6**'ya bakın.
   - İzleyicinin görünümü yalnız **kişi kümesini** süzer, dakikayı değil.
   - Kovaya düşmeyen punch (`Unbucketed > 0`) haftayı *eksik* işaretler (M17-32 seçim 7'nin kuralı); rakam yine verilir.
   - `ParityDays`'in `leave` argümanı okuyucunun **kendi** kredi kümesinin izin günleridir (seçim 7'nin onaylı, `Rest` olmayan günleri;
     T4 (b)'de ücretli tatil de). `Day.LeaveOnPunchedDay` o günü krediden düşürür (Q92 (a)). Grid'in görünüme süzülmüş `homeLeave`'i
     (`figures.go:125`) bu koşuya verilmez.
7. **Kredi günleri** — onaylı izin ∪ ücretli tatil, tarih kümesi olarak; bir gün bir kez sayılır.
   - **İzin:** tek modelin yalnız **onaylı** kayıtları; bekleyen ve planlı hiçbir şey kredi etmez (Ç4; HR-REF §3.4/9). Hangi görünümle
     okunduğu **T9**'dur.
   - **Gün sınıfı** `leaverules.ClassOf`'tur: `Rest` (weekly off, day off) **hiç** kredi etmez; `UnpaidLeave` ve `PaidLeave` her
     kademesiyle **tam bir gün** eder.
     - Ölçüldü: HR-REF §3.2.7'nin üç sınıfının birleşimi (`paid` = tam kademe; `halfPaid` = yarım; `unpaid` = `unpaid` + `none` kademe)
       bütün kademeleri kapsar. Kredi kademeye bakmaz; okuyucu M17-21'in `Usage`'ını çağırmaz.
     - **Faz C devir notundan adlandırılmış sapma:** not *"Kademe M17-21'in `Usage`'ından gelir"* der. Bu kart kademeyi okumaz, çünkü
       sonuç kademeden bağımsızdır. Q93 (a) kademe sayacının kuralıdır, krediyi değiştirmez.
     - OT-09 ve bir `none` kademeli hastalık vakası bunu ölçer.
   - **Q92 (a):** günde en az bir `Counted` punch varsa o günün izni kredi vermez. Sinyal seçim 6'nın `LeaveOnPunchedDay`'idir (aynı
     küme, M17-21 seçim 2); ikinci bir "punch'lı gün" tanımı yazılmaz.
   - **Tatil** yalnız `hr_settings.holiday_credit` açıkken sayılır (Q69 (a), Q89 (a)).
     - Kaynak `public_holidays`'in `paid` ve `deleted_at IS NULL` satırlarıdır (00144:289).
     - Canlı tatil tarih başına tektir (`public_holidays_live_date_key`, 00144:304).
     - Rest etiketli güne ya da hafta sonuna düşen tatil de kredi eder (Q89 (a): *"her ücretli tatil"*).
     - Punch'lı tatil için **T4**'e bakın.
   - Kredi günleri istihdam penceresine kırpılır. Bu Q89'un *"istihdamdayken"*'idir; izin için de aynı kırpma uygulanır. Pencere dışı
     onaylı gün oluşmamalıdır, ama okuyucu ona güvenmez.
   - Bölen `hr_settings.leave_divisor`'dır; satır yoksa ön ayarınkidir (`leave.Service.LeaveDivisor`, `Settings` üzerinden; M17-23
     seçim 6'nın okuyucusu). Arayüzün üreticisi bölen ve tatil kümesini de aynı çağrıda verir; okuyucu `hr_settings`'e ikinci bir
     okumayla gitmez.
8. **Uygunluk** (HR-REF §1.2.4, MN-10, MN-11): dönemli ödeme tipi `monthly` **ve** istihdam tipi `full_time` **ve** `fixed_hours > 0`.
   - Ödeme dönemi `workweek.DateIn(…, time.UTC)` + `Resolve` ile okunur (M17-09 notu).
     - Hangi günde okunduğu **T1**'dir.
     - Dönem satırı olmayan kişi **T11**'dir.
     - `probation` ve boş tip **T2**'dir; neden listesi **T3**'tür.
   - `no_punches` istisnası (MN-11 (a)): ayın okuma penceresinde (`Month.ReadWindow`) motora verilen **hiçbir** punch'ı olmayan kişiye
     açık verilmez.
     - "Punch var" = `HasPunchInRange || Unbucketed > 0` (B3'ün satır kuralı).
     - `Pending` ve `Listed` de sayar; yalnız bekleyen punch'ı olan kişi ofis personeli değildir.
   - `no_fixed_hours` (MN-11 (b)): OT 0, açık 0, neden adlı.
9. **Bitmiş hafta** **T5**'e bağlıdır. "Şimdi" çağırandan gelir; saf motor onu bilmez.
10. **Kilit görüntüsüne sütunlar** (Faz D'den devir notu *"Kilit görüntüsünün sütunları"*; ADR 0053 §2.2).
    - Görüntü append-only'dir. Sütunlar `work_week_lock_people`'a **NULL'lanabilir** eklenir; eski kilitlerin satırları NULL kalır.
    - Tek bir sütun *"Faz E öncesi"* der: **`figures_version smallint`**.
      - NULL = Faz D görüntüsü. Okuyucu onun Faz E alanlarını *"kilitten önce hesaplanmamış"* gösterir, canlı rakama düşmez (ADR 0053
        §2.2); ay netine etkisi **T8**'dir.
      - `1` = bu kartın sütunları yazıldı. M17-39 kendi sütunlarıyla CHECK'i `2`'ye genişletir.
      - Okuyucu sütunun varlığını sürümden okur, NULL'un anlamını tahmin etmez.
    - **Bu kartın sütunları** (T7 ve T10'un cevabına göre):
      - `worked_minutes bigint`: ev satırında tam koşunun haftalık toplamı (seçim 11).
      - `unbucketed integer`: ev satırında kovaya düşmeyen punch sayısı; kilitli haftanın *eksik* işareti budur.
      - `credit_days smallint`: ev satırında kredi günü sayısı. Tip değil, **sayıdır**; tip, gerekçe ve ad girmez.
      - T7 (a) ise `owed_minutes bigint`: donmuş yükümlülük, M17-39'un ev satırı Fixed'i.
      - T10 (a) ise `overtime_applies boolean`: donmuş uygunluk; ev **ve** ziyaretçi satırında, çünkü ziyaretçinin Overtime'ı da uygunluğa
        bakar (GC-03, M17-39).
    - **CHECK'ler, adlarıyla** (T7 (a) + T10 (a) için; öteki dallarda ilgili sütun yoktur):
      - `…_version_known`: `figures_version IS NULL OR figures_version IN (1)`.
      - `…_pre_phase_e`: `figures_version IS NULL` ⇒ bu kartın bütün sütunları NULL.
      - `…_home_frozen`: sürüm dolu ∧ `home` ⇒ `worked_minutes`, `unbucketed`, `credit_days`, `overtime_applies` NOT NULL.
      - `…_owed_iff_applies`: sürüm dolu ∧ `home` ⇒ (`owed_minutes IS NOT NULL` ⇔ `overtime_applies`). Uygunsuzda `owed` NULL'dur.
      - `…_visitor_has_no_week`: `NOT home` ⇒ `worked_minutes`, `unbucketed`, `credit_days`, `owed_minutes` NULL; sürüm dolu ise
        `overtime_applies` NOT NULL.
      - `…_ranges`: `credit_days BETWEEN 0 AND 7`, `worked_minutes >= 0`, `unbucketed >= 0`, `owed_minutes >= 0`.
      - T10 (b) ise `overtime_applies` yoktur. `owed_minutes` her ev satırında yazılır (kontratsızda 0), NULL yalnız *"Faz E öncesi"*
        demektir.
    - **Freezer** (`grid.Service.Freeze`, `figures.go:172`) bugün izin okumaz (`:171`'in yorumu). Bu kartla kredi sayısını okuyucunun
      **kendi** kredi fonksiyonundan alır: aynı `grid.Credits`, kilidin işleminin `q`'suyla. İkinci bir kredi hesabı yazılmaz (Kabul 6).
    - **§6:**
      - Sütun düzeyinde `GRANT INSERT (…)` ve `GRANT SELECT (…)`.
      - Matrisler güncellenir: `internal/db/m11schema_test.go:494` (`work_week_lock_people`'ın `Select`/`Insert`'i) ve
        `internal/db/privcatalog_test.go:568-569` (iki `column work_week_lock_people tappa_app …` satırı). `privCatalogAllowed` bilinçli.
    - **Down, donmuş rakamı düşürür; bu yüzden iki koruma taşır** (00161'in emsali):
      - **Rol koruması:** çalışan rol superuser ya da BYPASSRLS değilse `insufficient_privilege` (42501) ile reddeder (00161'in Down'u,
        ~836-841). Aksi hâlde FORCE RLS altında satır görmeyen bir rol satırları görmeden sütunları düşürürdü.
      - **Satır koruması:** `work_week_lock_people`'da `figures_version IS NOT NULL` bir satır varsa `object_not_in_prerequisite_state`
        (55000) ile reddeder: *"… holds Phase E figures; going down would lose them. Nothing was changed."*
      - **Satır koruması kalıcıdır.** Görüntü append-only'dir (`work_week_lock_people_no_mutation` / `_no_truncate`, 00161:199-204). Kilit
        açmak yalnız bir `unlock` olayı yazar, satır silmez. Anahtarı geri açmak da satırı kaldırmaz. İlk Faz E görüntüsünden sonra Down
        hiç geçmez.
      - Ret yoksa (satırsız veritabanı) sütunlar düşer. Down testi `lockForDowns` ile ve geri alınan işlemde koşar (attnum notu).
      - `deploy/README.md`'ye bir not eklenir: ilk Faz E görüntüsünden sonra geri dönüş **Down değildir**. Ya ileri bir migration'dır ya da
        sütunları yerinde bırakan bir kod geri alımıdır; eski kod NULL'lanabilir sütunları okumaz ve yazmaz.
11. **Kilitli haftanın bakiyesi** görüntüden okunur (**T7**).
    - Çalışılan dakika `worked_minutes`'tır: kilit anının tam koşusu.
    - **Neden gün satırlarından değil — ölçüldü:** freezer gün satırına `elsewhere = max(full − unit, 0)` yazar (`figures.go:199`). Bir
      kilitli günün `unit + elsewhere` toplamı bu yüzden `max(full, unit)`'tir. Kapsamlı koşu tam koşudan büyük olduğunda (HR-REF §4.7/9:
      kapsamlı görünüm çapraz birim çiftini sayamaz) bu toplam canlı tam koşudan sapar. Ayrı bir sütun sapmayı kapatır; günlerin toplamını
      okumak adlandırılmış bir bedel olurdu.
    - *Eksik* işareti `unbucketed > 0`'dır.
    - Görüntüde olmayan kişi canlı ve *"kilitten sonra"* işaretlidir (ADR 0053 §2.2'nin tek kuralı).
    - Kilitten sonraki geç punch kilitli rakama girmez; geç kayıt sayısı M17-31'in sayacıdır.
12. **İK ayarlarının tatil uyarısı** (M17-24'ten devir notu).
    - Kredi bu kartta görüntüye, yani kilitli rakama girer. Tatil ekleme, düzenleme (`paid`), silme ve tohumlama bu yüzden kilitsiz
      geçmiş haftaları değiştirir.
    - `hrHolidays` genel ayarların cümlesini taşır: *"Changes apply to every week that isn't locked, including past weeks."* Cümle yalnız
      işletmenin parity anahtarı açıkken çizilir; anahtarı kapalı işletmede tatil hiçbir sayıyı beslemez. Handler (`*AdminAuth`'un yöntemi,
      `internal/handler/hrsettings.go`) var olan `a.workHoursOn(tenantID)`'yu çağırır; yeni bir `.UsesParity` kullanımı ve `parityAskers`
      satırı yoktur. Bir test iki hâli ölçer.
    - Q69/Q89 etiketinin *"Faz E aynı sürümde gelmeyebilir"* gerekçesi de bu kartta kapanır.
13. **Çıktı tipsizdir.** Overtime sayfasının izin ipucu (HR-REF §4.5.3) M17-40'ın konusudur ve tip gösterip göstermemesi o kartın kişisel
    veri kararıdır.
14. **Aynı tarihte iki ön ayar tatili** (M17-24 kapanış bulgusu; 2051, 2056).
    - Canlı tatil tarih başına tek olduğundan (00144:304) kredi etkilenmez.
    - Tohumlama cümlesinin *"Added k"* sayısı ayrı tarihlerle sayılır (`internal/handler/hrsettings.go`).
    - Ön ayar (`leaverules/preset.go`) değişmez: ikinci kayıt bugünkü gibi `ON CONFLICT` ile atlanır.

15. **ADR 0053'ün Faz E notu.** Bu kartın görüntü sütunları §2.2'nin *"tipsiz bir sayı sütunu"*nun ötesine geçer. ADR 0053'e bir
    *"Faz E notu (M17-38)"* yazılır; not şunları kapsar:
    - **Sütun listesi:** `figures_version`, `worked_minutes` (kapsamsız, eş mekân dahil), `unbucketed`, `credit_days`; T7 (a)'da
      `owed_minutes`, T10 (a)'da `overtime_applies`.
    - **`figures_version`'ın anlamı:** NULL = Faz D görüntüsü, `1` = M17-38'in sütunları. Okuyucu sütunun varlığını sürümden okur.
    - **§3.2'nin yeni cümlesi:** görüntü artık kişi kimliği ve dakikadan fazlasını taşır. Sayılar (kredi günü, kovaya düşmeyen punch) ve
      T10 (a)'da türetilmiş bir uygunluk biti (aylık + tam zamanlı + kontratlı) eklenir. İzin tipi, gerekçe, ödeme tipinin kendisi ve ad
      yine taşınmaz.
    - **Geri dönüş adımı** (§2.6, §3.3): Faz E görüntüsü olan bir veritabanında M17-38'in Down'u 55000 ile **kalıcı olarak** reddeder.
      Görüntü append-only'dir; kilit açmak ve anahtarı geri açmak satırı kaldırmaz. Geri dönüş ileri bir migration ya da sütunları yerinde
      bırakan bir kod geri alımıdır, hiçbir zaman Down değildir. Bu, §3.3'ün *"geri dönüş bir adım ister"*'inin Faz E eşidir.
    - M17-39 aynı nota `planned_minutes`'ı ve sürüm `2`'yi ekler.
    - ADR'nin kabulü kullanıcınındır; not *"öneri"* olarak yazılır (T23, M17-41).

**Kapsam.**
- Saf motor ve tek okuyucu.
- Kredi arayüzü ve `leave/credit.go`.
- Anahtar sorusu.
- Görüntünün sütunları, CHECK'leri ve Down koruması; freezer'ın yazması.
- Tatil uyarısı ve tohum sayacı düzeltmesi.
- CLAUDE.md §3 önerisi.
- ADR 0053'ün Faz E notu (seçim 15).

**Dokunulan dosyalar ve tablolar.**
- `internal/domain/overtime/` (yeni).
- `internal/domain/workhours/grid/`: `service.go` (`New`'in iki yeni alanı, okuyucu), `figures.go` (freezer).
- `internal/domain/leave/credit.go` (yeni), `internal/db/leave_test.go` (`leavePlaces`).
- `cmd/tappa` (kablolama), `internal/domain/ledger/parityaskers_test.go`.
- `db/migrations/00163_*` (numara yapıcının turunda).
- `db/queries/worklock.sql`: `InsertWorkWeekLockPerson` ve `ListWeekLockPeople` sütunları. Onaylı izin ve tatil okuması için `leave`'in
  sorguları (`db/queries/leave.sql`, `hrsettings.sql`).
- `internal/db/m11schema_test.go`, `internal/db/privcatalog_test.go`.
- `web/templates/pages/hrsettings.templ`, `internal/handler/hrsettings.go`.
- `deploy/README.md` (Down notu).
- `docs/adr/0053-calisilan-saat-kilidi-ve-parity-yayini.md` (Faz E notu, seçim 15).
- `ledger`'a dokunulmaz (yalnız çağrılır); tap yoluna dokunulmaz.

**Kabul kriterleri.**
1. OT-01…09 ve MN-01…11 tablo testleri saf motorda yeşil; her vaka adıyla. Çıktının `credit` dakikası OT-04 ve MN-06'nın sütunudur.
2. Kredi, DB'li testlerle:
   - onaylı annual, sick (üç kademe), maternity ve unpaid günü tam gün kredi eder;
   - weekly off ve day off hiç kredi etmez; bekleyen ve planlı kayıt da etmez;
   - punch'lı izin günü kredi etmez (Q92 (a));
   - tatil ayarı açıkken tatil kredi eder, kapalıyken etmez;
   - tatil + izin aynı günde bir kez sayılır;
   - weekly off ya da day off etiketli güne düşen ücretli tatil bir gün kredi eder (Q89 (a));
   - silinmiş tatil kredi etmez;
   - istihdam dışı gün kredi etmez.
3. Uygunluk: T1–T3 ve T11'in cevabı vakalarla; `no_punches` ve `no_fixed_hours` MN-11'le.
4. Bitmemiş hafta nete girmez ve durumunu taşır (T5'in sınırı iki taraftan ölçülür).
5. Tek yol:
   - ürün kodunda `overtime.Week`/`Month`'u yalnız okuyucu çağırır (tarama, pozitif kontrol);
   - çalışılan dakika yalnız `ledger.ParityDays`'ten gelir; okuyucu `parity.Compute`'u çağırmaz.
6. Freezer `credit_days`'i okuyucunun kredi fonksiyonundan alır. Bir test aynı haftada canlı okuyucunun ve görüntünün kredi sayısını
   karşılaştırır.
7. Görüntü:
   - yeni kilit, CHECK'lerin istediği sütunları yazar; her CHECK bir ret vakasıyla ölçülür;
   - eski kilidin `figures_version` NULL'u *"kilitten önce hesaplanmamış"* okunur, sıfır değil;
   - T7 ve T8'in cevabı test edilir;
   - Down, Faz E satırı varken 55000 ile reddeder, `tappa_app`'le 42501 verir ve satırsız veritabanında temiz düşer.
8. Kilitli hafta:
   - bakiye görüntüden okunur;
   - kilitten sonraki punch kilitli bakiyeyi değiştirmez;
   - T7 (a)'da kontrat değişikliği de, T10 (a)'da uygunluk değişikliği de değiştirmez;
   - `worked_minutes`, `max(full, unit)` toplamından farklı olduğu bir vakada canlı tam koşuya eşittir.
9. Anahtar: kapalı işletmede okuyucu `ErrNotAvailable` verir; `parityAskers` satırı vardır (listede olmayan sorucu kırmızı).
10. RLS: okuyucu başka tenant'ın izin, tatil, punch ve görüntüsünü görmez. Sütunlar yeni tablo değildir; var olan RLS testi sütunları
    kapsar.
11. Log ve çıktı: tip, gerekçe, ad yok (tarama ya da test).
12. Plan maliyeti tohumda ölçülür ve karta yazılır: bir şubenin ayı için kişi sayısı, sorgu sayısı, süre. Emsal M17-37'nin
    `ParityCutoffs` ölçümüdür.
13. `make gen`, gofmt/vet/staticcheck (`GOTOOLCHAIN=go1.26.12`), redline; büyük testler CI'da bir kez.

**D testleri.** OT-01…09, MN-01…11 (LR-01…03 M17-09'dadır; GC-01…04 M17-39'undur).

**Tuzaklar.**
- Kaynağın eski *"kredi tavanı"* formülü açıkları şişiriyordu (HR-REF §4.4.2): tavan haftanın eşiğidir, ay değil. Boş kredi başka
  haftaya taşınmaz (MN-05).
- `weekly_off`/`day_off` hiçbir yapılandırmada kredi etmez (HR-REF §4.7/11); `unpaid` eder.
- `fixed_hours = 0` ya da boş istihdam tipi fazla mesaiyi sessizce kapatır (HR-REF §4.7/15). Neden **adlı** döner; uyarı paneli
  M17-40'ındır.
- Takvim günü ile iş günü karışmaz: izin ve tatil takvim tarihidir, dakika iş günüdür; Q92'nin sinyali iş gününün `Counted` punch'ıdır.
- Gece yarısı UTC ödeme dönemi tarihleri `DateIn(…, time.UTC)` ile okunur, işletme dilimiyle değil (M17-09 notu).
- Okuyucuyu `workhours`'a koymak döngüdür (seçim 1). Derleyici yakalar, ama kart yerini baştan söyler.

**Kapsam dışı.**
- Work Hours ve Shifts'in Fixed/Overtime/Planned/Difference sütunları, sütun menüsü (`PrefWorkHoursColumns`) ve XLSX'in Fixed/Overtime
  sütunları (M17-39; Faz D'den devir notu).
- Overtime sayfası ve kişi kümesi (`InPayroll` takvim ayı mı `ReadWindow` mu — M17-40'ın notu; okuyucu verilen kişiyi puanlar, kümeyi
  seçmez), uyarı paneli ve önbellek (M17-40).
- Fazla mesai çarpanı ve tatil çarpanı (HR-REF §3.2.9 (b); ücret kapsam dışı, Ç6).
- `/v1` (Faz F).

**Bedeller (adlandırılmış).**
- **Tarihsiz kart alanları.** İstihdam tipi ve `fixed_hours` tarihsizdir (M17-05; yalnız ödeme tipi dönemlidir). Ay ortasında değişmeleri
  her **kilitsiz** haftayı, geçmiş haftalar dahil, yeniden yazar. Kilitli haftayı yalnız T7 (a) ve T10 (a) korur.
- T10 (b) seçilirse ödeme tipi ve istihdam tipi kilitten sonra değişince kilitli haftanın uygunluğu canlı okunur.
- T6 (a) seçilirse şube görünümü eş mekân dakikasını içeren bir neti görür (döküm yok).
- T9 (a) seçilirse şube, görünümü dışında kalan bir izin kaydının **sayısını** Fixed'in düşüşünden çıkarabilir (tip yok, kayıt yok).

**Açık sorular (taslak — koordinatöre, kullanıcıya).**
- **T1 — Uygunluk hangi günün ödeme tipiyle okunur?**
  - (a) Her haftanın Pazartesi'si (**öneri**): hafta puanlanan birimdir ve ev biriminin Pazartesi kuralıyla aynıdır; ay ortası geçişte
    haftalar doğru bölünür.
  - (b) Ayın son günü: satır başına tek uygunluk (M17-40'ın aylık ev birimi gibi), ama 15'inde aylığa geçen kişinin ayı bütünüyle değişir.
  - (c) Haftanın herhangi bir günü `monthly` ise.
- **T2 — `probation` ve boş istihdam tipi.**
  - (a) Tam zamanlı değil → uygunsuz, adlı nedenle (**öneri**). Faz C emsali: yıllık hak 0, yalnız Day Off.
  - (b) `probation` tam zamanlı sayılır (aylık + kontrat saati varsa).
- **T3 — Neden listesi (kapalı küme).**
  - (a) `hourly`, `daily`, `no_pay_type` (dönem yok; T11), `not_full_time` (part-time/probation/boş), `no_fixed_hours`; istisna `no_punches`
    (**öneri**).
  - (b) Kaynağın üçü (`hourly`, `daily`, `no_fixed_hours`); kısmi zamanlı nedensiz kalır (MN-10 onu istisna olarak işaretlemez).
- **T4 — Punch'lı ücretli tatil kredi verir mi?**
  - (a) Evet (**öneri**): Q89 (a)'nın harfi; tatil hak edilmiş bir gündür, o gün çalışılan saat fazla mesaiye gider.
  - (b) Hayır: Q92 (a) gibi, o gün yalnız çalışılan saat sayılır.
- **T5 — Hafta ne zaman biter?**
  - (a) Kaynağın kuralı: Pazar takvim günü dün ya da daha önce.
  - (b) Kişinin Pazar **iş günü** bittiğinde, yani Pazartesi'nin kesiminde (ör. 05:00) (**öneri**). (a)'da Pazar gece vardiyası Pazartesi
    00:00–05:00 arasında açık çift (0 dk) olarak sahte açık üretir.
- **T6 — Çalışılan dakika ve görünüm.**
  - (a) Bütün lokasyonlar ve eş mekân; şube görünümü aynı neti görür, dökümü görmez (**öneri**: tek sayı, HR-REF §4.7/10). Bedel: Q99
    (b)/GRP-1'in eş mekân sınırına bir sayı sızar.
  - (b) Şube görünümünde eş mekân dakikası düşülür: aynı kişi için iki ayrı fazla mesai. Kilitli haftada bu, görüntüye ayrı ve donmuş bir
    eş mekân dakikası sütunu ister: freezer `ViewAll`'la okur (`figures.go:179`), `worked_minutes` eş mekânı içerir ve şubenin kesintisi
    ondan geri hesaplanamaz.
  - (c) Eş mekân dakikası olan kişinin neti şubeye *"—"* gösterilir.
- **T7 — Kilitli hafta Overtime'da nasıl okunur?**
  - (a) Görüntüden (**öneri**; HR-REF §4.4.4, §4.7/13). M17-38 `worked_minutes`, `unbucketed`, `credit_days` **ve** `owed_minutes`'ı (donmuş
    yükümlülük = M17-39'un ev satırı Fixed'i) ekler; kontrat değişikliği kilitli haftayı oynatmaz.
  - (b) Devir notunun harfi: M17-38 yalnız `credit_days` (ve seçim 11'in `worked_minutes`/`unbucketed`'ı) ekler. Yükümlülük canlı kontrat ×
    donmuş kredidir; M17-39 Fixed'i ekleyince ona geçer.
  - (c) Overtime kilidi okumaz, hep canlıdır; grid ile sayfa kilitli haftada ayrışır.
- **T8 — Faz E öncesi kilitlenmiş hafta (`figures_version` NULL) ayın netinde.**
  - (a) Hafta *"kilitten önce hesaplanmamış"*; Month Net *"—"* ve *"haftayı yeniden kilitleyin"* cümlesi (**öneri**: bordroya eksik net
    gitmez).
  - (b) Net o hafta olmadan hesaplanır, *"eksik"* işaretiyle.
  - Canlıya düşmek ADR 0053 §2.2'ce kapalıdır.
- **T9 — Kredinin izni hangi görünümle okunur?** `leave/view.go:3-23` ve Y2a'ya göre her izin okuyucusu görünümü geçirir.
  - (a) Görünümsüz: kayıt RLS + açık `tenant_id` ile okunur, birim süzgeci yoktur; kişi başına tek sayı çıkar (**öneri**).
    - Gerekçe: Fixed kişinin yükümlülüğüdür. Görünümle okunursa, birim değiştiren kişinin haftaları kapsayan bir kaydı şubenin görünümünden
      düşer (kayıt ancak **her** günü görünümdeyse görünür) ve şube yanlış Fixed görür.
    - Freezer zaten `ViewAll`'la okur (`figures.go:179`).
    - Bedel: Y2a'nın ötesine bir **sayı** sızar. Kart `view.go`'nun başlığına bu okuyucuyu adlandırılmış istisna olarak yazar.
  - (b) İzleyicinin görünümüyle: aynı kişi için iki rakam çıkar (merkez ve şube), görüntü (ViewAll) ile şubenin canlısı ayrışır.
- **T10 — Uygunluk kilitte donar mı?**
  - (a) Evet (**öneri**: kilitli haftanın bütün rakamları aynı anda donar, M17-39'un ziyaretçi Overtime'ı da aynı biti okur).
    `overtime_applies` M17-38'in migration'ında, `owed_minutes`'ın yanında doğar; seçim 10'un CHECK'leri.
  - (b) Hayır, canlı okunur. `owed_minutes` her ev satırına yazılır; NULL yalnız *"Faz E öncesi"*. Bedel: kilitten sonra ödeme tipi ya da
    istihdam tipi değişirse kilitli hafta *"—"*ye döner ya da sayı kazanır.
- **T11 — Ödeme dönemi satırı olmayan kişi.**
  - (a) `no_pay_type` nedeniyle uygunsuz (**öneri**). HR-REF §1.2.4: hesap dönemin ödeme tipini okur; `default_pay_type` yalnız yeni dönem
    kaydının varsayılanıdır (M17-05).
  - (b) `employees.default_pay_type`'a düşülür. Varsayılan `hourly` olduğundan çoğu kişi yine uygunsuz kalır, ama aylık varsayılanlı biri
    dönemsiz sayı alır.

## M17-39 — Work Hours'un Fixed / Overtime / Planned / Difference sütunları, sütun menüsü ve XLSX

- **Bağımlılık:** M17-38 (okuyucu, `overtime` paketi, görüntünün `credit_days`'i), M17-34 (Work Hours grid'i), M17-36 (XLSX), M17-16
  (Shifts'in planlı dakikası ve `Split`'i), M17-10 (sütun tercihi).
  - Bu kart M17-38'in **taslak** okuyucusunun üstüne yazıldı. T1–T11'in cevabı gerektiren yerlerde dal açıktır ("T7 (a) ise …, değilse
    …"). Yeni sorular **T12–T16** aşağıda. Hiçbiri cevaplanmadan yapıcıya verilmez.
- **Kırmızı çizgi:** §6 *float yok*. §4.5: sütun tercihi üyeliğin kendi satırıdır (00128); kapsam M17-04'ün. K6 ve ADR 0053 §2.2: görüntüye
  tip ve ad girmez; Fixed'in arkasındaki izin günleri yalnız **sayıdır**.
- **Araç:** `tappa-brand` (sütunlar, ipuçları, negatif değer rengi), `tappa-db-migrator` (görüntü sütunları) · **Mercek: iki** +
  `tappa-security-auditor`
- **Commit:** `feat(workhours): draw Fixed, Overtime, Planned and Difference from the overtime reader`

**Amaç.** Work Hours grid'ine kaynağın dört toplam sütununu (HR-REF §4.3.7; PAGES §B.5.2, §B.5.5, §B.12, §B.13, §B.14/3; GC-01…04)
eklemek. Fixed ve Overtime M17-38'in **aynı** fonksiyonundan (`grid.Service.Overtime`) okunur; istemcide ve şablonda aritmetik yoktur (HR-REF §4.7/10). Sütun menüsü
(`PrefWorkHoursColumns`), kilit görüntüsünün eksik sütunları ve XLSX'in Fixed/Overtime'ı aynı kartta gelir (Faz D'den devir notu, üç
madde). Shifts'in Fixed/Overtime'ı **zaten sunucudadır** (ölçüldü: `internal/domain/shifts/grid.go` `Split`, M17-16;
`shiftplan.Allocate`'in `UnitShare`'i). Kartın satırındaki *"Shifts'in Fixed ve Overtime'ı sunucuya taşınır"* bu yüzden yapılmış
sayılır; Shifts'e kalan iş iki Fixed'in anlamıdır (**T12**).

Atıflar `1cc15e6a`'ya göredir; yapıcı kendi turunda yeniden okur.

**Kart seçimleri.**
1. **Fixed ev satırındadır ve M17-38'in `owed`'udur.** `owed` = eşik − min(kredi günü × gün değeri, eşik); kredi M17-38 seçim 7'dir
   (onaylı izin `unpaid` dahil, `Rest` hariç, Q92 (a), tatil Q89 (a)). Şablon ve handler `Contract.WeeklyThreshold` /
   `LeaveMinutes`'ı çağırmaz; kaynak taraması bunu ölçer (pozitif kontrol: okuyucu çağırır).
   - Uygunluk M17-38 seçim 8'in kapısıdır (T1–T3, T11). Uygunsuz kişide Fixed ve Overtime *"—"*dir (GC-03, MN-10 ile aynı kapı).
   - T2 (a) ise `probation` ve boş tip *"—"*; T2 (b) ise `probation` aylık ve kontrat saatli olduğunda sayı alır.
2. **Overtime işaretlidir ve birime göredir** (HR-REF §4.3.7, GC-01, GC-02).
   - Ev satırı: `kapsamlı dakika − Fixed`.
   - Ziyaretçi satırı: `kapsamlı dakika`. Fixed *"—"*, çünkü kontrat evde doldurulur.
   - Bir kişinin birim satırlarının toplamı `toplam çalışılan − Fixed`'dir. Bu, M17-38'in haftalık `balance`'ı ile **yalnız** hafta bitmiş
     ve tam istihdamdaysa aynıdır. Aradaki fark **T13**'dur; grid netlemez (HR-REF §4.7/9), doğru aylık rakam Overtime sayfasınındır
     (M17-40).
   - *"Kapsamlı dakika"* M17-34'ün satır toplamıdır (`Total`); yeni bir okuma yazılmaz.
   - Sınırlı ziyaretçi (ev birimi izleyicinin görünümü dışında) **T14**'dir.
3. **Planned ve Difference** (PAGES §B.5.2; GC-04).
   - Planned, kişinin **bu birimdeki** haftalık planlı dakikasıdır: Shifts grid'inin *Planned Hours*'u ile aynı toplam
     (`shiftplan.PlannedDays` + `Summarize(...).Of(birim)`, `internal/domain/shifts/grid.go`). 0 ya da plan yoksa *"—"*.
   - **Tek yol, kart seçimi.** Bugün `shifts`'te işlemin `q`'sunu alan dışa açık bir planlı dakika okuyucusu **yoktur** (ölçüldü):
     `shifts.Service.Grid` kendi `WithTenant`'ını açar (`shifts/grid.go:272`), `peopleWeek` (`:525`) dışa kapalıdır. Kart `shifts`'e dışa
     açık, `q` alan bir fonksiyon ekler (ad önerisi `shifts.PlannedMinutes(ctx, q, tenantID, unit, week, people)`).
     - `shifts.Grid` kendi planlı dakikasını ondan okur (iç yeniden düzenleme, davranış değişmez; Shifts'in grid testleri aynen geçer).
     - `workhours/grid` hem canlı grid'de hem freezer'da onu çağırır.
     - Böylece iki grid aynı fonksiyonu okur ve `workhours/grid` `shiftplan.Summarize`'ı kendisi çağırmaz (Kabul 3). Kilitli haftada görüntünün `planned_minutes`'ı okunur (seçim 6).
   - Difference `Total − Planned`'dir, işaretlidir; plan yoksa *"—"*.
   - Planlı dakika ücret ya da kişisel veri değildir. Plan kilitli haftada da yazılabilir (ADR 0053 §2.2).
4. **Biçim ve footer** (PAGES §B.5.2, §B.5.5).
   - Süreler `{h}h {m}m` biçimindedir (`shiftplan.FormatScreen`); işaretli değer `+`/`-` taşır, `0h 0m` işaretsizdir.
   - Negatif değer `tomato` ile yazılır (palet içi, CLAUDE.md §9); renk tek başına anlam taşımaz, eksi işareti her zaman yazılır.
   - Footer'da her toplam sütunu boş olmayan değerlerin toplamıdır; hepsi boşsa *"—"*; işaret korunur. Sınırlı satırların değeri
     footer'a da girmez.
5. **Sütun menüsü** (`PrefWorkHoursColumns`; PAGES §B.5.5).
   - Sözlük ızgaranındır ve Shifts'in adlarıyla aynı biçimdedir: `fixed_hours`, `overtime`, `planned_hours`, `difference` (M17-16'nın
     `fixed_hours`/`overtime` emsali). Grid yalnız kendi adlarını okur; saklı haritadaki başka bir ad etkisizdir (`decodeColumns` adı süzmez, yalnız biçimi doğrular); saklanmamış tercih **hepsi görünür**
     demektir (kaynağın varsayılanı).
   - Yazma `SetColumns` ile, Shifts handler'ının yolu (`internal/handler/shifts.go:575`) emsaldir.
   - Menü yalnız sahip ve merkez yöneticiye çizilir (`all` kipi). Şube görünümü **T16**'tür. Tercih yetki değildir; gizli sütunun
     verisi de sunucuda hesaplanmaz.
6. **Kilit görüntüsü** (Faz D'den devir notu; ADR 0053 §2.2'nin tek kuralı: kilitli haftada rakamlar görüntüden).
   - Overtime **saklanmaz**: donmuş kapsamlı dakika ile donmuş Fixed'den türetilir. Aynı rakamın iki kopyası ayrışabilirdi.
   - **"Bu satır Faz E öncesi mi?" sorusunun tek cevabı** M17-38'in `figures_version`'ıdır (M17-38 seçim 10).
     - NULL = Faz D görüntüsü: bütün Faz E hücreleri *"Not computed when the week was locked"* der.
     - `1` = yalnız M17-38'in sütunları var; Planned ve Difference *"Not computed when the week was locked"* der. T7 (a) ise Fixed ve
       Overtime donmuştur (`owed_minutes`). T7 (b) ise Fixed **canlı kontrat × donmuş kredi**dir (`credit_days`), Overtime ondan türer.
     - `2` = bu kartın sütunları da yazıldı.
     - Bu kart CHECK'i `IN (1, 2)`'ye genişletir; freezer bundan sonra `2` yazar.
   - **Sütunlar:**
     - `planned_minutes bigint` **her** satırda, ziyaretçi dahil; 0 = plan yok.
     - T7 (a) ise Fixed M17-38'in `owed_minutes`'ıdır; bu kart başka Fixed sütunu eklemez.
     - T7 (b) ise bu kart ev satırına `fixed_minutes bigint` ekler ve 00164 kendi CHECK'ini getirir: `…_fixed_iff_applies` (sürüm `2` ∧
       `home` ⇒ (`fixed_minutes IS NOT NULL` ⇔ `overtime_applies`); T10 (b)'de sürüm `2` ∧ `home` ⇒ `fixed_minutes IS NOT NULL`). 00163'ün
       CHECK'leri değişmez; uygulanmış migration düzenlenmez.
   - **Ziyaretçi satırının uygunluğu** (T10, M17-38): T10 (a) ise ziyaretçi `overtime_applies` taşır (`true`/`false`), çünkü ziyaretçi
     Overtime'ı GC-03'ün kapısına bakar. T10 (b) ise canlı okunur.
   - **CHECK'ler, adlarıyla** (M17-38'in CHECK'lerine eklenir):
     - `…_version_known`: `figures_version IN (1, 2)` (NULL dahil).
     - `…_planned_from_v2`: `figures_version = 2` ⇔ `planned_minutes IS NOT NULL`. NULL ve `1` satırında `planned_minutes` NULL'dur, yani
       *"applies NULL ⇒ Fixed ve Planned NULL"* sürümle zorlanır.
     - `…_visitor_has_no_fixed`: `NOT home` ⇒ Fixed sütunu (T7'ye göre `owed_minutes` ya da `fixed_minutes`) NULL.
     - `…_planned_range`: `planned_minutes >= 0`.
   - **Freezer'ın Planned'i** kilidin işleminin `q`'suyla, seçim 3'ün yeni `shifts.PlannedMinutes`'ından gelir. `grid` `shifts`'i zaten
     import eder (`service.go:22`); döngü yoktur (ölçüldü).
   - Kilitten sonraki plan değişikliği Planned'i ve Difference'ı oynatmaz. Bu, ADR 0053 §2.2'nin *"plan kredi vermediği için rakam
     değişmez"* cümlesinin Faz E karşılığıdır.
   - **§6:**
     - Sütun düzeyi `GRANT INSERT (…)` ve `GRANT SELECT (…)`.
     - Matrisler: `internal/db/m11schema_test.go:494` ve `internal/db/privcatalog_test.go:568-569`; `privCatalogAllowed` bilinçli.
     - Down testi `lockForDowns` ile.
   - **Down:** M17-38'in iki koruması gibi: superuser ya da BYPASSRLS değilse 42501; `figures_version = 2` bir satır varsa 55000, kalıcı
     olarak. `deploy/README.md`'deki M17-38 notu sürüm `2` için de geçerlidir: ilk sürüm `2` görüntüsünden sonra geri dönüş ileri bir
     migration ya da sütunları bırakan bir kod geri alımıdır, Down değildir.
7. **İpuçları, kaynağın tanımıyla.** Kopyalar öneridir, `tappa-brand` okunarak kesinleşir.
   - Fixed Hours, işletmenin `holiday_credit` ayarına göre:
     - açıkken: *"Weekly contract, less approved leave and paid public holidays. Home unit only."*;
     - kapalıyken: *"Weekly contract, less approved leave. Home unit only."*
     - Ayar okuyucunun kredi çağrısından gelir (M17-38 seçim 7), ikinci bir okuma yazılmaz.
   - Overtime: *"Weekly, before netting: this unit's hours less Fixed Hours, and every hour a visitor works here. The month is netted on the Overtime page."*
   - T12 (a) seçilirse Shifts'in Fixed ipucu ayrı anlamını söyler (seçim 8).
8. **Shifts** (**T12**).
   - (a) seçilirse Shifts'in hesabı değişmez; yalnız Fixed ve Overtime başlıklarına ipucu eklenir: *"Planned against the weekly contract,
     less paid leave in the plan, home unit first."* Work Hours'un Fixed'i ile farkı ipucunda söylenir.
   - (b) ya da (c) seçilirse `shiftplan.Allocate`'in bütçe girdisi değişir. O değişiklik M17-16/M17-23'ün ölçülmüş davranışını oynatır ve
     ayrı commit'tir.
9. **XLSX** (**T15**).
   - Sütunlar M17-36'nın `workHoursSheet`'ine eklenir.
   - Dosyanın kilitli/geç kayıt bölümleri aynı kuralla çalışır: *"After the lock"* satırları canlı rakamla, kilitli toplama girmeden.
   - Sütun testleri `internal/handler/workhoursexport_test.go` `TestWorkHoursSheet_TheLayout`'ta genişler; XLSX'in bayt sabiti yoktur
     (ölçüldü, 2026-12-22).
10. **Plan maliyeti.** Grid isteği haftanın kişileri için M17-38'in okuyucusunu bir kez çağırır; kişi başına sorgu yoktur. Tohumda bir
    birimin haftası ölçülür ve karta yazılır (M17-37'nin `ParityCutoffs` ölçümü emsal).

**Kapsam.** Dört sütun ve footer'ları; sütun menüsü ve tercihi; görüntünün `planned_minutes`'ı (ve T7 (b)'de `fixed_minutes`'ı),
`figures_version` `2` ve freezer'ın yazması; `shifts.PlannedMinutes`; ADR 0053'ün Faz E notuna `planned_minutes` ve sürüm `2`; XLSX'in sütunları (T15'e göre); Shifts ipuçları (T12'ye göre).

**Dokunulan dosyalar ve tablolar.**
- `internal/domain/workhours/grid/` (`service.go` Grid, `figures.go` Freeze, `export.go`), `internal/domain/workhours/` (satır türü).
- `internal/handler/workhours*.go`, `web/templates/pages/workhours.templ` (+ `workhoursview.go`).
- `internal/domain/shifts/grid.go` (ya da yeni bir `shifts` dosyası): `PlannedMinutes` ve `Grid`'in ona geçişi.
- `docs/adr/0053-calisilan-saat-kilidi-ve-parity-yayini.md` (M17-38'in Faz E notuna ikinci sürüm).
- `db/migrations/00164_*` (aday; M17-38'in 00163'ünden sonra; Down koruması), `db/queries/worklock.sql`.
- `internal/db/m11schema_test.go`, `internal/db/privcatalog_test.go`.
- `deploy/README.md` (M17-38'in geri dönüş notuna sürüm `2`). T12 (a)'da `web/templates/pages/shifts.templ` yalnız ipucu.
- Ledger'a, parity'ye ve tap yoluna dokunulmaz.

**Kabul kriterleri.**
1. GC-01…04 DB'li testlerle: ev satırı +120 / −480; ziyaretçi +600, Fixed *"—"*; hourly, daily, kontratsız ve part-time *"—"*; bir kredi
   günüyle Fixed 2400, Difference +120, plansız *"—"*.
2. Q92 (a) ve tatil vakası: punch'lı izin günü Fixed'i düşürmez; tatil ayarı açıkken düşürür (M17-38'in vakalarını grid üstünden bir
   kez daha).
3. Tek yol taraması:
   - grid, handler ve şablon kontrat/kredi aritmetiğini çağırmaz; Fixed yalnız M17-38'in okuyucusundan gelir;
   - `internal/domain/workhours/grid` ve Work Hours handler'ları `shiftplan.PlannedDays`/`Summarize`'ı çağırmaz; Planned yalnız
     `shifts.PlannedMinutes`'tan gelir;
   - `shifts.Grid`'in kendisi de onu çağırır (pozitif kontrol).
4. Footer: boş değerler toplanmaz; hepsi boşsa *"—"*; işaret korunur; sınırlı satır katılmaz.
5. Sütun menüsü:
   - saklanmamış tercih hepsini gösterir;
   - saklanan tercih gizler ve geri getirir;
   - bilinmeyen ad yok sayılır;
   - menü yalnız `all` kipinde çizilir;
   - şubenin sütun seti T16'nın cevabıdır.
6. Görüntü:
   - yeni kilit `figures_version = 2` ve `planned_minutes`'ı (T7 (b)'de `fixed_minutes`'ı) yazar;
   - her adlı CHECK bir ret vakasıyla ölçülür;
   - `figures_version` NULL ve `1` satırları kendi hücrelerinde *"Not computed when the week was locked"* der, sıfır ya da canlı rakam değil;
   - ziyaretçinin uygunluğu T10'a göre okunur;
   - Down, `2` satırı varken 55000 ile reddeder;
   - kilitten sonra plan ya da kontrat değişikliği kilitli rakamları oynatmaz (T7 (a)'da kontrat dahil).
7. T13, T14, T15 ve T12'nin cevapları vakalarla.
8. Erişilebilirlik: menü düğmesinin `aria-label`'ı *"Choose columns"*; işaretli değerlerin eksisi metindir.
9. `make gen`, `make css`, gofmt/vet/staticcheck (`GOTOOLCHAIN=go1.26.12`), redline. Büyük testler CI'da bir kez.

**D testleri.** GC-01…04.

**Tuzaklar.**
- Kaynağın grid'i krediyi istemcide, aylık hesaptan ayrı yapıyordu ve iki rakam ayrışıyordu (HR-REF §4.7/10, PAGES §B.12). Burada
  Fixed'in tek yazarı M17-38'in okuyucusudur.
- Kaynağın grid'i punch'lı izin gününü de kredilendirir (HR-REF §4.3.7). Tappa'da Q92 (a) geçer.
- Shifts'in Fixed'i ile Work Hours'un Fixed'i aynı adı taşır ama farklı soruyu cevaplar (Faz C devir notu). İpucu olmadan kullanıcı
  ikisini karşılaştırır.
- Ziyaretçi satırında Fixed *"—"*dir, 0 değil: 0 bir kontrat iddiası olurdu.

**Kapsam dışı.**
- Overtime sayfası, ay neti, uyarı paneli (M17-40).
- Ücret sütunları (Ç6; kaynağın beş ücret sütunu).
- Work Hours'un mobil yerleşimi: M17-34'ün kuralı aynen; yeni sütunlar dar ekranda yatay kayar.
- `/v1` (Faz F).

**Bedeller (adlandırılmış).**
- Grid'in birim satırları netlemez. Haftalık işaretli değer ile ayın neti farklı rakamlardır (kaynağın kendi kuralı, HR-REF §4.4.3 notu).
- T12 (a) seçilirse aynı adlı iki sütun iki anlam taşır; ipucu onları adlandırır.

**Açık sorular (taslak — koordinatöre, kullanıcıya).**
- **T12 — İki "Fixed" (Faz C devir notu).**
  - Shifts'in Fixed'i planlama bütçesidir: yalnız ücretli tipler (annual, sick, maternity) düşer, planlı ve bekleyen izin de sayılır, pay
    önce ev birimine.
  - Work Hours'un Fixed'i yükümlülüktür: onaylı izin, `unpaid` dahil, tatil Q89.
  - (a) Farkı koru; iki sütunun ipucu kendi anlamını söylesin (**öneri**: biri plan, biri sonuç; kaynak ikisini ayrı tanımlıyor ve M17-16
    ölçülmüş davranışı korunur).
  - (b) İkisi Work Hours'un kuralına insin: Shifts bütçesi yalnız onaylı izinle ve `unpaid`'le düşer; planlı ve bekleyen izin artık
    planlamayı rahatlatmaz.
  - (c) İkisi Shifts'in kuralına insin: Work Hours'ta `unpaid` krediyi kaybeder. OT-07 ve HR-REF §4.7/11 ile çelişir.
- **T13 — Motorun tam puanlamadığı haftada (bitmemiş hafta, kısmi istihdam) grid ne gösterir?**
  - (a) Kaynağın kuralı: işaretli, birim başına ham değer her zaman; hücrede *"week not over"* / *"started or left mid-week"* işareti (ipucu) (**öneri**: grid
    çalışma görünümüdür, netlemez; doğru rakam Overtime sayfasınındır).
  - (b) Motorun durumu değerin yerine geçer: bitmemiş haftada Overtime *"week not over"*, kısmi haftada ev satırının negatifi 0'a kırpılır.
    Birim satırlarının toplamı o zaman `toplam − Fixed`'i tutmaz.
- **T14 — Sınırlı ziyaretçinin (ev birimi izleyicinin görünümü dışında) Overtime'ı.**
  - (a) *"—"*: kontrat ve uygunluk okunmaz. Bugünkü kural budur: Shifts'te `TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract` (`internal/domain/shifts/grid_db_test.go`), Work Hours'ta M17-34 seçim 11 aynı kuralı izler (**öneri**: Q99
    (b)'nin en dar görünümü; bedel: şube o ziyaretçinin fazla mesaisini görmez, merkez görür).
  - (b) Uygunsa kapsamlı dakika, değilse *"—"*. Şubeye bir bit sızar: kişi aylık ve tam zamanlıdır.
  - (c) Uygunluğa bakmadan kapsamlı dakika. Saatlik bir kişi için yanlış bir fazla mesai rakamı çizer.
- **T15 — XLSX Fixed/Overtime taşır mı?** Kaynağın dosyası (PAGES §B.7) taşımaz: imza için bir kadro listesidir.
  - (a) Week kipindeki dosya Total'dan sonra Fixed Hours ve Overtime'ı taşır; Custom aralık taşımaz, çünkü serbest aralık haftalık değildir
    (B.7'nin kendi gerekçesi) (**öneri**).
  - (b) Week kipinde dosya kullanıcının sütun tercihini izler (Planned/Difference dahil).
  - (c) Taşımaz; dosya kaynağın kadrosu kalır, devir notu *"alınmadı"* diye kapanır.
- **T16 — Şube görünümünün sütunları.**
  - (a) Kaynağın PAGES §B.13'ü: Total, Fixed, Overtime sabit, menü yok; Planned/Difference yok (**öneri**: fazla mesai şubenin işi; Overtime
    sayfası da şubeye açık).
  - (b) Merkezle aynı, menü dahil.
  - (c) Shifts'teki gibi (M17-16, PAGES §A.10): şubede Fixed/Overtime yok.
  - Not: (a) seçilirse şube Work Hours'ta Fixed görür, Shifts'te görmez. Kaynak da böyle; adlandırılmış sapma değil, kaynağın ayrımı.

## M17-40 — Overtime sayfası

- **Bağımlılık:** M17-38 (okuyucu `grid.Service.Overtime`: kişi × hafta bakiyesi, ay neti, kredi dakikası, uygunluk ve nedenleri), M17-39 (Work Hours'a bağlantı, sütun
  ipuçlarının dili), M17-04 (şube seçici, `permission.View`), M17-08 (ayın son gününün ev birimi), M17-09 (`Month.Weeks`, `ReadWindow`,
  `InPayroll`).
  - Taslak M17-38/M17-39'un üstüne yazıldı; T-cevabı gereken yerlerde dal açıktır. Yeni sorular **T17–T20**.
- **Kırmızı çizgi:** §4.5 (görünüm sorgunun içinde, M17-04); K6 ve M17-20: izin tipi sayfaya çıkmaz (**T17**); §6 *float yok*. Sayfa
  hiçbir şey yazmaz (GET; askı kapısının açık sınıfı).
- **Araç:** `tappa-brand` (sayfa, hücre durumları, negatif rengi, dar ekran) · **Mercek: iki** + `tappa-security-auditor`
- **Commit:** `feat(overtime): show a month's weekly balances and net per person`

**Amaç.** Kaynağın aylık Overtime sayfasını (PAGES §C.1–§C.8; HR-REF §1.2.5, §4.4, §4.5.3) panelin bir sekmesi olarak kurmak. Sayfa
yalnız sunucunun rakamlarını çizer: haftalık işaretli bakiye ve ayın neti M17-38'in **tek** okuyucusundan gelir. İstemcide ve şablonda
hesap yoktur, footer toplamı dahil (sunucu toplar).

Atıflar `1cc15e6a`'ya göredir; yapıcı kendi turunda yeniden okur.

**Kart seçimleri.**
1. **Rota ve kapı.**
   - Sekme bir **anahtar bölümüdür**, `PanelSections` satırı değildir. Gerekçe `web/templates/pages/adminview.go:475-479`'un yorumudur:
     anahtarı kapalı işletmelerde 404 dönen bir satır, `PanelSections` üstünde koşan *"her satır 200 ve krom"* testlerini kırardı.
     - `pages.TabOvertime`, `/admin/overtime` (ad önerisi), `pages.SwitchSections`'ta (`:481-490`) Work Hours'tan **sonra** durur.
     - `switchSectionAfter`'da (`:493`) `TabOvertime: TabShifts`'tir. `navSections` (`:496-507`) anahtar bölümlerini dilim sırasıyla
       Shifts'in arkasına dizer; Overtime böylece Work Hours'un ardından çizilir. `After = TabWorkHours` hiç çizilmezdi, çünkü Work
       Hours bir `PanelSections` satırı değildir.
     - Bölüm `WorkHoursOnly: true` taşır (`:326-329`, `admin.templ:802`'nin süzgeci). Aynı okuyucuya ve aynı anahtara bağlıdır; ayrı bir
       `OvertimeOnly` bayrağı gerekmez.
     - Rota `mountSections`'ta elle bağlanır (`internal/handler/dashboard.go:119`'un Work Hours emsali); href `mustSectionHref` ile
       okunur.
   - Kapsam envanterinde sınıf 2'dir (`scopeScoped`, `internal/handler/scope.go`). Matrisin eylemi `ActWorkHours`'tır; adı zaten
     *"the Work Hours export and the Overtime page"* der (`internal/permission/permission.go:99`).
   - İşletmenin parity anahtarı kapalıyken rota 404 döner. Emsal Work Hours sayfası ve dışa aktarımıdır (`workHoursOn`,
     `internal/handler/workhours.go:166`). Gerekçe: fazla mesai yalnız parity'den okunur, zincir motorunun bir fazla mesai rakamı yoktur.
     - Okuyucunun kendi `ErrNotAvailable`'ı (M17-38 seçim 2) ikinci kemerdir; handler önce anahtarı sorar.
     - Handler'ın anahtarı `cmd/tappa`'nın kablolamasından gelir (`WorkHoursDeps.On`'un emsali, ör. `OvertimeDeps.On`). Bu bir
       `.UsesParity` kullanımıdır, bu yüzden `internal/domain/ledger/parityaskers_test.go:20` aynı değişiklikte kendi satırını alır.
   - Sayfa GET'tir, askıda da okunur (okuma sınıfı).
2. **Görünüm ve şube.**
   - Sayfa M17-04'ün şube seçicisini ve `permission.View`'ı kullanır; ayrı bir birim seçicisi yoktur.
   - Kaynağın *"branch"*'i Tappa'da lokasyondur. Satırın ev biriminin lokasyonu görünümdeyse satır çizilir.
   - Merkezin işletmenin tamamını seçmesi **T19**'dır.
   - Önbellek yoktur; her istek hesaplar. Kaynağın *"branch + month"* önbellek anahtarı istemci önbelleği içindir; sunucu çizimli
     sayfada eski şubenin satırı zaten görünmez. Plan maliyeti ölçülür (seçim 11); yavaşsa önbellek ayrı bir karardır (geçersizleme:
     geç punch, izin kararı, kilit).
3. **Satır kümesi** — M17-09'un ölçtüğü sınır vakası burada seçilir (kartın satırı *"belgeye karşı ölçer ve seçer"* der).
   - Satır = ayın **sahiplendiği haftalardan** (`Month.Weeks()`) en az birinde `Employed` olan kişi.
   - Bunun üstüne `InPayroll(ilk Pazartesi … son Pazar, active)` da sağlanmalı. Arşivli ve çıkış tarihi yazılmamış kişi böylece sonsuza
     dek satır olmaz; `Employed` `active`'i bilmez.
   - Takvim ayının `InPayroll`'u kullanılmaz. M17-09'un ölçtüğü iki yarı (ikisi de test edilir):
     - **2026-06-30 çıkış:** kişi Haziran'ın bütün haftalarında (06-01 … 06-22 Pazartesileri) istihdamdadır, yani Haziran satırıdır. 06-29
       haftası Temmuz'undur, bu yüzden kişi **Temmuz satırı da**dır ve o hafta Temmuz'un netine girer, Haziran'ınkine değil. Takvim ayının
       `InPayroll(Temmuz)`'u kişiyi düşürürdü ve 06-29 haftasının fazla mesaisi hiçbir ayda sayılmazdı.
     - **2026-08-01 giriş:** Temmuz'un son haftası 07-27 … 08-02'dir. Kişi o haftada istihdamdadır, yani **Temmuz satırıdır**; takvim
       ayının `InPayroll(Temmuz)`'u düşürürdü.
   - **HR-REF §4.4.1'in harfinden adlandırılmış sapma.** Kaynak *"ayın herhangi bir gününde istihdam edilen herkes"* der. Bu kart ayın
     sahiplendiği haftalardan okur: yalnız 06-30'da istihdam edilen kişi Haziran satırı **değildir** (o gün Temmuz'un haftasındadır),
     Temmuz satırıdır. Gerekçe: satırın puanladığı haftalar ayın haftalarıdır; o kişinin Haziran'da puanlanacak haftası yoktur.
   - Bordro ihracı (HR-REF §1.2.3) takvim ayında kalır. Bu sayfa bordro ihracı değildir.
   - Uygunsuz kişi de satırdır: hafta sütunları tek hücrede birleşir, hücrede *"—"* ve nedeni (seçim 6).
4. **Satırın ev birimi ayın son günündeki atamadır** (`Month.Last`, M17-08'in aylık okuması, HR-REF §1.2.5). Bedel M17-08'in notundadır:
   ayın son günü sonraki ayın haftasında olabilir, o hafta başlayan bir taşıma bütün ayı yeni birime taşır. Bu kart bedeli taşır ve bir
   test onu ölçer. Satırın kişi hücresi `{kod} · {ev birimi}` yazar.
   - **Birim ataması olmayan kişi** (`/v1`'in yerleştirdiği, `punchscope.go`): ev birimi yoktur. Şube görünümünde **kapalı kalır** (satır
     çizilmez), yalnız merkez görür ve ev birimi hücresi *"—"* yazar. Bu, M17-08'in ve `leave/view.go`'nun adlandırılmış bedelinin bu
     sayfadaki karşılığıdır; M17-43 `/v1`'in birim yazmasını tarihli geçmişe bağlayınca kalkar. Bir test ölçer.
5. **Hafta hücresi** (PAGES §C.4; ilk eşleşen kazanır).
   - İstihdam dışı ya da veri yok: *"—"*.
   - Bitmemiş hafta: *"week not over"*. T5 (a) ise kural Pazar takvim gününün bitişidir; T5 (b) ise kişinin Pazar iş gününün bitişi.
   - Aksi hâlde işaretli bakiye `+2h 5m` / `-1h 30m` / `0h 0m`:
     - negatif `tomato` ve metin eksisi; 0 soluk; tabular rakam;
     - altında kredi satırı (**T17**);
     - kısmi istihdam haftasında *"started or left mid-week"*.
   - Kilitli hafta okuyucunun cevabıdır (T7, T10). Faz E öncesi kilit (`figures_version` NULL) T8'e göre: T8 (a) ise hücre *"Not computed when the week was
     locked"* der ve Month Net *"—"* olur; T8 (b) ise net o hafta olmadan hesaplanır ve *"incomplete"* işareti taşır.
   - Hücre ipucu çalışılanı, yükümlülüğü ve krediyi kendi sözlerimizle yazar (*"{w} worked, {d} due, {c} leave credit"*; PAGES §C.8/2'nin anlamı). Değerler okuyucunun `worked`, `owed` ve tavanlanmış `credit`
     dakikasıdır (M17-38 seçim 5); `credit` T9 (a)'da görünümsüzdür. Branch görünümünde
     `worked` T6'ya göre eş mekân dakikasını içerir (T6 (a)) ya da içermez.
   - Hücre bağlantısı kişinin ev biriminin o haftasını Work Hours'ta açar (PAGES §C.8/1). Ev birimi görünüm dışıysa bağlantı yoktur.
6. **Uygunsuzluk ve istisna** (PAGES §C.4, §C.8/3; T3'e bağlı).
   - T3 (a) ise *"Not eligible — paid hourly"*, *"Not eligible — paid daily"*, *"Not eligible — no pay type"* (T11 (a)),
     *"Not eligible — not full time"*, *"Not eligible — no contract hours"*.
   - T3 (b) ise yalnız üç neden (saatlik, günlük, kontrat saati yok); kısmi zamanlı nedensiz *"Not eligible"*.
   - `no_punches` istisnası satırda adlandırılır: Month Net hücresinin altında *"no punches — no deduction"*.
7. **Month Net** (HR-REF §4.4.3).
   - İşaretli net, kalın; negatif `tomato`; ikisi de 0 ise *"—"*.
   - Footer ve özet kutucuğu **T20**'dir.
   - Para sütunları (*Payable*, özet kutucuğunun parası) yoktur (Ç6).
8. **Metinler** (öneri; `tappa-brand` okunarak kesinleşir).
   - Giriş (kendi metnimiz; anlamı PAGES §C'nin giriş cümlesinindir): *"Overtime in {Month Year} at {branch}, for staff with weekly
     contract hours. Approved leave reduces the hours a week is due, and the month is netted: each person shows overtime or a
     deduction, not both."*
   - Pencere notu: ayın haftalarının tarih aralığını, saatlerin hangi şubelerden sayıldığını ve bitmemiş ayda haftanın ne zaman
     sayıldığını söyler. Metni T6'nın (bütün şubeler ya da şubenin görünümü) ve T5'in cevabıyla yazılır. Kaynağın bordro ekranına
     göndermesi alınmaz; Tappa'da bordro ekranı yok.
   - Netlenmediği hatırlatılır: Work Hours'un Overtime sütunu (M17-39 seçim 7) haftalık ve birim başınadır, bu sayfa net (PAGES §C.7).
9. **Kontroller ve durumlar.**
   - Ay adımlayıcısı `‹ ›` (aria *"Earlier month"* / *"Later month"*), etiket *"Payroll month"*. Varsayılan işletme diliminde bu ay;
     saklanmaz (kaynak). Sorgu parametresi `?month=YYYY-MM`.
   - Ay sınırı: geçersiz biçim ya da 2000-01 … 2099-12 dışı → 400 (CLAUDE.md §7). Emsal Work Hours'un hafta sınırıdır
     (`problemWorkHoursWeek`: *"between 2000 and 2099"*). Gelecek ay izinlidir;
     bütün haftaları *"week not over"*.
   - HTMX: adımlayıcı tabloyu değiştirir. Hata durumu *"Couldn't load overtime"* + *Retry*; boş durum *"No one at {branch} is on fixed
     weekly hours in {Month Year}."*. Kaynağın iskelet yüklemesi sunucu çizimde gerekmez.
   - Dar ekran: yatay kaydırma bölgesi (`role="region"`, aria *"Overtime, week by week"*), yapışkan ad sütunu, *"← Swipe to see all
     weeks →"* ipucu (M17-17'nin kuralları). Zebra yoktur (kaynak).
   - Sıra: net fazla mesai azalan, sonra ad, sonra kişi id'si (belirlenimci; PAGES §B.14/7'nin emsali).
10. **Birden çok birim satırı** (PAGES §C.4: kişi bu ay birden çok birimde punch'ladıysa kehribar satır).
    - Adlar yalnız işletmenin **kendi** lokasyonlarıdır.
    - Şube görünümünde eş mekân adı yazılmaz (M17-34 seçim 10, GRP-1 2026-12-09). Merkezde eş mekân `holding_site_locations` ile
      adlandırılır; okuyucu kesilirse *"Elsewhere"*.
11. **Plan maliyeti.** Tohumda en büyük şubenin bir ayı ölçülür: kişi sayısı, sorgu sayısı, süre. Okuyucu bir kez çağrılır; kişi başına
    sorgu yoktur. M17-37'nin `ParityCutoffs` ölçeği emsal.
12. **Veri kalitesi uyarısı** (PAGES §C.8/4, HR-REF §4.7/15) **T18**'e bağlı.
13. **CLAUDE.md §3 satırı** Q96'nın usulüyle, ayrı bir `docs(claude)` commit'iyle önerilir (M17-06 ve M17-34'ün handler satırları emsal).
    Öneri, `internal/handler/` maddesinin altına:
    `Overtime sayfası (M17-40): overtime.go — ayın haftalık bakiyeleri ve neti grid.Service.Overtime'dan, satır kümesi ayın
    sahiplendiği haftalardan; anahtar bölümü (SwitchSections, WorkHoursOnly), parity anahtarı kapalıyken 404; hesap yok.`

**Kapsam.** Sekme ve rota; satır kümesi; hafta ve ay hücreleri; uygunsuzluk ve istisna metinleri; footer ve özet; adımlayıcı; durumlar;
Work Hours bağlantısı; T18'e göre uyarı.

**Dokunulan dosyalar ve tablolar.**
- `internal/handler/overtime.go` (yeni), `internal/handler/scope.go` (envanter satırı), `internal/httpx` / `cmd/tappa`'nın rota bağlaması.
- `web/templates/pages/overtime.templ` (yeni), panel sekme listesi.
- `internal/domain/workhours/grid/` (okuyucunun ay çağrısı ve satır kümesi; M17-38'in `grid.Service.Overtime`'ı).
- `web/templates/pages/adminview.go` (`SwitchSections`, `switchSectionAfter`), `internal/handler/dashboard.go` (`mountSections`),
  `internal/domain/ledger/parityaskers_test.go` (asker satırı).
- Yeni tablo ve migration yoktur.

**Kabul kriterleri.**
1. HR-REF §4.4.5'in uçtan uca örneği:
   - Kasım 2026'nın dört haftası ve Month Net örneğin kendi sonuçlarıyla birebir çıkar (rakamlar örnektedir, burada tekrarlanmaz);
   - ayın 25'inde bakıldığında dördüncü hafta *"week not over"* olur ve net değişmez.
   - DB'li fikstürle. Fikstürün ihtiyaçları (örneğin kendisinden):
     - kişinin kesimi 06:00 (Salı 01:30 çıkışı Salı'ya kovalanır);
     - Çarşamba'nın unutulan çıkışı şubenin manuel girişidir ve merkez onaylar (bekleyen hâli 0 dk sayar);
     - Perşembe aynı işletmenin B şubesindedir (çalışılan dakika kapsamsızdır);
     - Cuma onaylı annual izin (kredi 8 sa), Pazar weekly off (kredi yok);
     - "şimdi" enjekte edilir: ay sonrası bir an ve 25 Kasım.
2. Satır kümesi:
   - 2026-06-30 çıkış: kişi hem Haziran hem Temmuz satırıdır; 06-29 haftası Temmuz'un netine girer, Haziran'ınkine değil;
   - 2026-08-01 giriş: kişi Temmuz satırıdır (07-27 … 08-02 haftası);
   - yalnız 06-30'da istihdam edilen kişi Haziran satırı değildir, Temmuz satırıdır (seçim 3'ün sapması);
   - arşivli ve çıkış tarihsiz kişi satır değildir;
   - ay ortası çıkış ayda kalır;
   - birim ataması olmayan kişi şube görünümünde satır değildir, merkezde satırdır.
3. Ev birimi: ayın son günündeki atama; M17-08'in bedel vakası test edilir.
4. Kapsam:
   - şube görünümü yalnız kendi lokasyonlarının ev kişilerini görür;
   - başka şubenin `?month` isteği o şubenin satırlarını vermez;
   - görünüm dışı lokasyon seçimi M17-04'ün cevabını alır.
   - Eş mekân adı şubeye yazılmaz.
5. Uygunsuzluk metinleri T3'e, kredi satırı T17'ye, footer T20'ye, uyarı T18'e göre; her biri bir vaka.
6. Kilitli hafta okuyucunun cevabını çizer; Faz E öncesi kilit T8'e göre.
7. Parity anahtarı kapalı işletmede rota 404; açık işletmede 200. `parityAskers` satırı vardır.
8. Ay parametresi: bozuk ve aralık dışı 400; gelecek ay 200 ve hepsi *"week not over"*.
9. Tek yol taraması (M17-38 Kabul 5) bu handler'ı kapsar: handler bakiye ve net hesaplamaz, footer dahil.
10. Erişilebilirlik:
    - adımlayıcının aria adları;
    - canlı bölge (*polite*) ay etiketinde;
    - kaydırma bölgesinin adı;
    - negatifin metin eksisi.
11. Log: kişi adı, izin tipi, dakika değerleri loglanmaz; hata yalnız sınıfıyla.
12. `make gen`, `make css`, gofmt/vet/staticcheck (`GOTOOLCHAIN=go1.26.12`), redline; büyük testler CI'da bir kez.

**D testleri.** — (kaynağın sayfa vakaları HR-REF §4.4.5 ve PAGES §C.4'ün hücre tablosudur; OT/MN M17-38'indir).

**Tuzaklar.**
- Takvim ayı ile ayın sahiplendiği haftalar farklıdır (Perşembe kuralı). Satır kümesi haftalardan okunur, bordro takvim ayından (seçim 3).
- Bitmemiş hafta nete girerse cari ay şişkin açık gösterir (HR-REF §4.7/12).
- Kaynağın özet kutucuğu satırların işaretli netini toplar; bir kişinin fazla mesaisi başkasının açığını siler (T20).
- Branch görünümünün dakikası kapsamsızdır (T6). Sayfa bunu pencere notunda söyler, aksi hâlde şube Work Hours toplamıyla karşılaştırır.

**Kapsam dışı.**
- Para sütunları ve fazla mesai çarpanı (Ç6).
- Bordro ihracı (Faz F, M17-42…).
- Önbellek (seçim 2).
- `/v1`'in fazla mesai ucu (Faz F).
- Overtime'ın XLSX/PDF'i (kaynakta yok).

**Bedeller (adlandırılmış).**
- Ayın son günü kuralı (seçim 4, M17-08'in bedeli).
- Satır kümesi HR-REF §4.4.1'in harfinden sapar (seçim 3): yalnız ayın sahiplenmediği bir günde istihdam edilen kişi o ayın satırı olmaz.
- Birim ataması olmayan kişiyi yalnız merkez görür (seçim 4).
- Önbelleksiz hesap (seçim 2): büyük şubede istek süresi ölçümle bağlanır.

**Açık sorular (taslak — koordinatöre, kullanıcıya).**
- **T17 — Hafta hücresinin kredi satırı.** Kaynak *"{n} leave day(s) · {u} unpaid · {h} half-paid"* yazar; *half-paid* yalnız hastalıkta
  oluşur.
  - (a) Yalnız toplam: *"{n} credit day(s)"* (izin ve tatil birlikte, tipsiz) (**öneri**: *half-paid* hastalığı söyler, K6; kilit görüntüsü de
    tipsizdir (ADR 0053 §2.2), kilitli haftada döküm zaten verilemez).
  - (b) Kaynağın dökümü (unpaid, half-paid), yalnız kilitsiz haftada.
  - (c) Satır yok; ipucunda yalnız `credit` dakikası.
- **T18 — Veri kalitesi uyarısı** (PAGES §C.8/4; HR-REF §4.7/15: eksik kontrat ya da tip fazla mesaiyi sessizce kapatır).
  - (a) Bu kartta, tablonun üstünde: görünümdeki ev kişilerinden aylık ödeme tipli olup kontrat saati 0 olan, istihdam tipi boş olan ya da
    ödeme dönemi olmayanların sayısı ve kartlarına bağlantı. *"Şube N gündür punch göndermiyor"* uyarısı backlog'a (**öneri**).
  - (b) İki uyarı birden; N kullanıcı belirler.
  - (c) Uyarı yok; backlog.
- **T19 — Merkezin görünümü.**
  - (a) M17-04'ün şube seçicisi aynen: merkez işletmenin tamamını da seçebilir; satırlar bütün işletmenin ev kişileri, ev birimi sütunda
    (**öneri**: View mekanizması zaten var, ayrı kod yok).
  - (b) Kaynaktaki gibi her seferinde tek şube; *"All"* bu sayfada kapalı.
- **T20 — Özet kutucuğu ve footer toplamı.**
  - Kaynak satırların işaretli netini toplar: bir kişinin +5 sa'i ötekinin −5 sa'ini siler, kutucuk 0 der.
  - (a) İki toplam: *"Overtime {+Xh}"* ve *"Deductions {−Yh}"* (kişi başına net zaten tek işaretlidir); footer da iki sütun (**öneri**:
    bordro için anlamlı olan ikisidir).
  - (b) Kaynağın tek işaretli toplamı.
  - (c) Toplam yok.

## M17-41 — Faz E kapanışı

- **Bağımlılık:** M17-38 … M17-40 birleşmiş; T1–T20 cevaplanmış ve kartlarda uygulanmış.
- **Kırmızı çizgi:** hepsi (güvenlik denetimi).
- **Araç:** agent `tappa-security-auditor` · **Mercek: iki**
- **Commit:** `docs(plan): close M17 phase E`

**İnce kart.** Bu kart M17-37'nin kapanış biçimini Faz E'ye uygular. Yeni kapsamı yalnız üç karardır (T21–T23). Gerisi ya kontrol
listesidir ya da önceki T'lerin cevabına bağlıdır; bağlı maddeler adlarıyla işaretlidir, cevap gelmeden yazılmaz.

Atıflar `1cc15e6a`'ya göredir; yapıcı kendi turunda yeniden okur.

**Kapsam — kapanış (M17-37'nin biçimi).**
- **Büyük testler bir kez, CI'da** (kullanıcının kuralı, 2026-12-19): tam `-race`, mutasyon seti, `make check`, `make audit`,
  `make check-sandbox`, `make restore-check`. Yerelde yalnız hedefli testler ve saniyelik kapılar.
- **Katalog:** `privCatalogAllowed` dökümden satır satır okunur (`TAPPA_PRIVCATALOG_DUMP=1`, `TestPrivCatalog_TheWholeCatalogueIsTheAllowlist`).
  `work_week_lock_people`'ın Faz E sütunlarında `tappa_app` yalnız sütun düzeyi INSERT + SELECT taşır (M17-38 seçim 10, M17-39 seçim 6).
- **Rota envanteri:** Overtime sayfası sınıflıdır (`TestRouteInventory_EveryPanelRouteIsInExactlyOneClass`). Faz E yeni yazma rotası
  açmaz, yalnız sütun tercihinin yazması vardır (M17-39 seçim 5) ve o da askı yürüyüşündedir
  (`TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk`).
- **Tek yol:**
  - `overtime.Week`/`Month`'u yalnız `grid.Service.Overtime` çağırır (M17-38 Kabul 5).
  - Fixed'in tek yazarı odur (M17-39 Kabul 3); Overtime sayfası hesap yapmaz (M17-40 Kabul 9).
  - `parityAskers` Faz E'nin satırlarını taşır (M17-38 seçim 2, M17-40 seçim 1); tatil uyarısı var olan `workHoursOn`'u kullanır, satır almaz (M17-38 seçim 12).
- **Tap yolu:** Faz E tap yoluna dokunmaz. `TestDecide_` önekli tablo testleri ve tap golden'ları değişmeden geçer.
- **Goldenlar:** holding'siz golden yalnız iki sayfa tutar, `reports.golden` ve `anomalies.golden`
  (`web/templates/pages/holdingless_golden_test.go`). **Bayt bayt aynılık yalnız bu ikisi için** iddia edilir.
  - Faz E bu iki sayfaya dokunmaz.
  - Anahtarı **açık** işletmede değişenler: Work Hours'un sütunları (M17-39), Overtime sekmesi (M17-40), İK ayarlarının tatil uyarısı (M17-38
    seçim 12, anahtara bağlı).
  - Anahtarı **kapalı** işletmede de değişen: Shifts. T12 (a)'da Fixed/Overtime başlıklarının ipucu değişir; T12 (b)/(c)'de rakamları
    değişir. Shifts parity'ye bağlı değildir. Ölçüsü Shifts'in kendi grid ve şablon testleridir (`internal/domain/shifts/grid_db_test.go`,
    `web/templates/pages/shifts.templ`'in testleri), golden değil.
  - Her değişiklik gerekçelidir.
- **Kapsam ölçümü:** `go test -cover ./internal/domain/overtime` CI'da bir kez koşar (%90+, M17-38 seçim 1); sonuç `state.md`'ye yazılır.
- **Geri alma:** M17-38 ve M17-39 migration'larının `Down`'u satırsız veritabanında temizdir, `tappa_app`'le 42501 verir, Faz E görüntüsü
  olan veritabanında 55000 verir. 55000 **kalıcıdır**: görüntü append-only'dir, kilit açmak satır silmez. İlk Faz E görüntüsünden sonra geri
  dönüş ileri bir migration ya da sütunları bırakan bir kod geri alımıdır. `deploy/README.md` notu bunu söyler.
- **Migration numarası** M16 Faz H'ye ve bütün uzak dallara karşı yeniden ölçülür (Faz A kapanışının 5. maddesi).
- **CLAUDE.md:** Q96 usulüyle önerilen satırlar ayrı `docs(claude)` commit'leriyle yazılmıştır ya da açık olarak kayıtlıdır: M17-38
  seçim 1'in `internal/domain/overtime/` satırı ve M17-40 seçim 13'ün `overtime.go` satırı. Bir T cevabı §9'u değiştirdiyse o da
  adlandırılır; T17'nin kredi satırı panelin bir hücresidir, tap ekranı değildir.
- **Plan maliyeti:** M17-38 Kabul 12'nin, M17-39 seçim 10'un ve M17-40 seçim 11'in tohum ölçümleri tek tabloda okunur. Bir ölçüm bütçeyi
  aşarsa üretim ölçeğinde bir ölçüm kullanıcı adımı olur (M17-37'nin salt-okur komut emsali); aşmıyorsa bu madde kapanır.
- **Devir:** Faz F'nin devir notları yeniden okunur (M17-45'in `/v1` izni dahil); yerini bulmayan madde kapanış notuna yazılır.

**T cevaplarına bağlı maddeler (cevapsız yazılmaz).**
- **T7 / T10:** kilitli hafta dondurmasının kapanış ölçümü (görüntü ↔ canlı karşılaştırma) seçilen sütun setiyle yazılır.
- **T8:** Faz E öncesi kilitlerin sayısı ve yeniden kilitleme adımı T22'ye bağlanır.
- **T17:** kredi satırı tipliyse (b) kişisel veri taraması genişler; (a) ise tarama değişmez.
- **T18:** uyarı paneli seçildiyse (a, b) onun kapanış satırı.
- **T12:** Shifts'in anahtarı kapalı işletmede de değişen yüzü (yukarıdaki *Goldenlar*): (a) yalnız ipucu, (b)/(c) bütçe ve rakamlar.

**Kapsam — yayın.**
1. **Yayın biçimi** (**T21**). Overtime yalnız parity'den okur (M17-38 seçim 2). Faz E'yi açık işletmede görünür kılan, M17-37'nin
   işletme başına parity anahtarıdır.
2. **Faz E öncesi kilitler** (**T22**, T8'e bağlı). Kapanış, üretimde `figures_version` NULL olan kilitli birim-hafta **sayısını**
   kullanıcı adımı olarak okur. Satır, ad ve kimlik okunmaz; yalnız işletme başına sayı okunur.
3. **Duyuru** (panel, anahtarı açık işletmenin sahibine ve merkezine).
   - Fixed'in, Overtime sütununun ve Overtime sayfasının anlamını söyler.
   - Tatil kredisinin varsayılan açık olduğunu söyler (Q69 (a)), yani Fixed'in tatil haftalarında düştüğünü.
   - T22'nin cevabına göre yeniden kilitleme cümlesini taşır.
   - Metin **kullanıcının onayıdır**.

**ADR.** ADR 0053'ün Faz E notu M17-38 seçim 15'te ve M17-39'da *"öneri"* olarak yazılır; kapanış onu kullanıcının kabulüyle
*"Kabul edildi"*ye çevirir. Hesap kararlarının (T1–T20) nerede kayıtlı duracağı **T23**'tür.

**Açık sorular (taslak — koordinatöre, kullanıcıya).**
- **T21 — Faz E'nin yayını.**
  - (a) Ayrı anahtar yok. Faz E, işletmenin parity anahtarıyla birlikte görünür; anahtarı zaten açık olan işletmede birleşme anında görünür,
    önce duyuru gider (**öneri**). Faz E kendi başına bir hesap değiştirmez, parity'nin üstüne sütun ekler. İkinci anahtar Q73'ün
    env/Secret listesini ikiye katlar.
  - (b) Q73 (b) biçiminde ikinci, işletme başına bir Faz E listesi: pilot işletmelerde önce.
- **T22 — Faz E öncesi kilitlenmiş haftalar.**
  - (a) Olduğu gibi kalır. Sayfa *"kilitten önce hesaplanmamış"* der (T8). Duyuru merkezin istediği haftaları açıp yeniden kilitleyebileceğini
    söyler; kapanış sayıyı okur (**öneri**). Kilit insan kararıdır, aktörü vardır (`actor_id`).
  - (b) Bir bakım betiği bu haftaları sistem aktörüyle yeniden kilitler. Kilit olayı aktörsüz doğamaz; kilitten sonra değişmiş rakamları
    da sessizce dondurur.
  - (c) Faz E açılmadan önce bütün kilitlerin açılması istenir.
- **T23 — Faz E'nin hesap kararları nerede kayıtlı durur?** Görüntünün şeması ADR 0053'ün Faz E notundadır (M17-38 seçim 15). Motorun ve
  sayfanın kararları (T1–T20'nin cevapları) da kayıt ister (CLAUDE.md §10).
  - (a) ADR 0052'ye *"Faz E kapandı"* notu (**öneri**). Önceki fazların emsalidir; fazla mesai ADR 0052'nin kendi konusudur (Ç-serisi ve
    K-serisi).
  - (b) Yeni bir ADR 0054: fazla mesai motoru; ADR 0053'ün notu ona atıf yapar.

> **Devir notu (2026-12-21, Faz C planından) — M17-38, M17-39, M17-45.**
> - **M17-38:** haftalık yükümlülüğün izin kesintisi tek modelin **onaylı** kayıtlarındandır. Bekleyen ve planlı kayıt hiçbir şey kredi
>   etmez (Ç4; HR-REF §3.4/9).
>   - Gün sınıfları HR-REF §3.2.7'nindir: ücretli tipler ve sınırlı tiplerin tam ücretli kademesi; hastalığın yarım ücretli kademesi;
>     `unpaid` ve sınırlı tiplerin `none` kademesi. Yarım ücretli ve ücretsiz gün de yükümlülüğü **tam** bir gün düşürür (§3.4/8).
>     Kademe M17-21'in `Usage`'ından gelir.
>   - **Tatil kredisi** `hr_settings.holiday_credit` açıkken (Q69 (a), varsayılan açık) `public_holidays`'in `paid` satırlarından gelir.
>     Kapsam **Q89 (a)**'dır (kullanıcı kararı, 2026-12-21): kişi istihdamdayken haftanın her ücretli tatili bir izin günü düşürür; aynı
>     gün izinliyse bir kez.
>   - Kesinti `min(…, yükümlülük)` ile sınırlıdır (HR-REF §3.2.7). Bölen `hr_settings.leave_divisor`'dır.
>   - **Q93 (a), kullanıcı kararı 2026-12-21:** hastalığın yarım ücretli ve `none` kademeleri M17-21'in `Usage`'ından gelir; işaretli her gün sayar.
>   - **Q92 (a), kullanıcı kararı 2026-12-21** (Q70'in kredi yarısı): punch'lı onaylı izin günü kredi vermez ve yalnız çalışılan saat sayılır. Punch
>     kümesi M17-27'nin sayılabilir kümesidir. Kartın OT vakası bunu ölçer.
> - **M17-39:** iki *Fixed* aynı fonksiyondan gelir, ama iki kesinti kaynağın kendisinde farklıdır.
>   - Shifts'in planlama bütçesi yalnız ücretli tiplerle düşer (`annual`, `sick`, `maternity`; HR-REF §2.6, PD-05). Work Hours'un
>     yükümlülüğü ücretli tiplerle **ve** `unpaid`'le düşer (§3.2.7, OT-07).
>   - Kart farkı ya korur ve iki sütunun ipucunda adlandırır ya da tek kurala indirir (kullanıcı kararı olabilir). GC vakaları bu farkı
>     ölçer.
>   - Shifts'in bütçesi planlı + bekleyen + onaylı kayıtları sayar (*Liste düzeltmesi* 3); Work Hours yalnız onaylıyı.
> - **M17-45:** `/v1` izni M17-20'nin görünürlük tablosunu açar. `leave_records.origin`'in CHECK'i `api`'yi ekler. Tipin `/v1`'deki
>   görünürlüğü ve log kuralı (tip ve gerekçe loglanmaz) Faz F ADR'sinin konusudur (Q79). Kapalı liste taraması (M17-20) bilerek
>   genişletilir.

> **Faz D'den devir notu (2026-12-22, M17-37 kapanışının okuması) — M17-38, M17-39, M17-40.** Faz D kartlarının Faz E'ye bıraktığı ve
> yukarıdaki satırlarda ya da notlarda yeri olmayan dört madde; her biri kaynağının cümlesiyle.
> - **Kilit görüntüsünün sütunları** (M17-31 madde 3, 00161): `work_week_lock_days` / `work_week_lock_people` bugün yalnız sayı taşır.
>   M17-38 kredi veren izin günü sayısını, M17-39 planlı ve Fixed/Overtime sütunlarını **NULL'lanabilir** ekler; görüntü append-only'dir
>   ve çocuk yalnız aynı işlemde yazılmış `lock` olayına bağlanır, yani eski kilitlerin satırları NULL kalır — Faz E okuyucusu NULL'u
>   *"kilitlendiğinde yoktu"* diye okur, sıfır diye değil. Ad, kod, izin tipi, gerekçe yine girmez (sağlık verisi, K6).
> - **Tek hesap fonksiyonu** (M17-32 madde 2): Overtime (M17-38, M17-40) parity'yi Work Hours gibi `ledger`'in tek yolundan okur;
>   ikinci bir parity kopyası yazılmaz (HR-REF §4.7/10).
> - **Sütun menüsü** (M17-34): `PrefWorkHoursColumns` (`internal/adminauth/preferences.go`) Faz D'de okunmaz; menüyü ve tercihin
>   okunmasını M17-39 getirir.
> - **XLSX** (M17-36 *Kapsam dışı*): grid'in Fixed/Overtime sütunlarının dışa aktarılan dosyaya girmesi M17-39'undur; dışa aktarımın sütun
>   testleri (`internal/handler/workhoursexport_test.go`) o kartta genişler (XLSX'in bayt sabiti yoktur — ölçüldü, 2026-12-22).

> **M17-24'ten devir notu (2026-12-21) — M17-38.** İK ayarlarının metni M17-38'de yeniden okunur.
> - Genel ayarlar bugün *"Changes apply to every week that isn't locked, including past weeks."* der.
> - Tatil bölümü bugün bu cümleyi taşımaz, çünkü henüz hiçbir sayıyı beslemez.
> - Tatiller tatil kredisiyle bir sayı beslediğinde, tatil ekleme, düzenleme (`paid`), silme ve tohumlama da kilitsiz geçmiş haftaları
>   değiştirir. O zaman tatil bölümü de aynı uyarıyı taşır (`web/templates/pages/hrsettings.templ` `hrHolidays`). Bir test uyarıyı
>   ölçer.
> - **Aynı tarihte iki ön ayar tatili (2026-12-21, M17-24 kapanışında bulundu; bugün etkisi yok).** 2051 ve 2056'da Kutsal Cuma
>   31 Mart'a (Freedom Day) düşer: `leaverules.MaltaHolidays` aynı tarih için iki kayıt döndürür. Tohumlama ikincisini `ON CONFLICT`
>   ile atlar (en çok 13 satır), ama `internal/handler/hrsettings.go`'nun tohumlama cümlesi `live`'ı kayıt başına sayar ve
>   *"Added k"* sınırı bir fazla kalır. Düzeltme: `live`'ı ayrı tarihlerle saymak ya da ön ayarı tekilleştirmek
>   (`internal/domain/leaverules/preset.go`). Tatil kredisi (Q89: aynı gün bir kez) de tarih kümesini okur.

# Faz F — Entegrasyon (kart listesi; ADR 0052 açık konu 1'e — D1–D6 — bloke)

> **Not (2026-12-10, M17-05).** Q75 (çalışan kodunun tekilliği ve otomatik üretimi) M17-05'te ertelendi (kullanıcı kararı, (c)); Faz F'nin
> veri sahipliği kararı (Q79, M17-42) kodun sahibini (RMS mi Taptime mı) belirleyince Q75 burada yeniden açılır, M17-02'nin sayısıyla. Bir
> kod anahtarı `/v1` PUT'larının davranışını değiştirir (bugün kabul edilen bir PUT reddedilir; kapalı hata kodu listesine yeni bir kod) —
> v1 sözleşme değişikliği olarak M17-43'te yazılır.

| Kart | Başlık | Kapsam (tek satır) | Kaynak | D testleri | Mercek |
|---|---|---|---|---|---|
| M17-42 | Veri sahipliği kararları ve Faz F ADR'si | veri türü başına sahip (A/B/C), personelin uygulamadan izin istemesi, eksik punch'ın düzeltildiği yer, eşleştirme uyumu, vardiyanın görünürlüğü, kilit yayılımı — kullanıcı kararı | HR-REF §5.2–§5.4 (D1–D6) | — | iki |
| M17-43 | `/v1`: çalışanın birim, istihdam ve ödeme tipi alanları | v1'e eklemeli alanlar (ileri uyum kuralı, ADR 0028 §8); `/v1` birim ya da lokasyon yazarsa M17-08'in tarihli atamasını da yazar (sonraki Pazartesi; M17-08'in notu) ve birim kilidini ilk ifade olarak, `LockEmployeeForAPI`'nin `FOR UPDATE`'inden önce alır (M17-31'in sırası); idempotent upsert, iki dilli rehber | HR-REF §5.3/1 | — | iki |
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
| SH-12…16 | §D.6 | M17-14 | evet; SH-16 (b) *"birimsiz eski satır"* Tappa'da oluşmaz (birim zorunlu doğar, HR-REF §2.12/1). Vaka (a) uygulanır; (b)'nin yerine birim zorunluluğu testi gelir. **Düzeltme (2026-12-20, Faz B planı):** SH-16 (a)'nın *Weekly Off* biçimi M17-23'te koşar (etiket izin kaydındadır — Faz B *Liste düzeltmesi* 1); M17-14 aynı kuralı birimin kendi hücresini yeniden yazarak ve boşaltarak ölçer; (b)'nin 23502 vakası M17-12'dedir. |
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
formlar eklenir. Manuel kaydın verdict kuralı Faz A'da değişir (M17-50).
- Sahip ve merkez yönetici için sonuç yine `ok`. İstisna: bağlı bir merkez yöneticinin **kendi** kaydı ADR 0037 gereği `flag`
  doğar; eş mekândaki kendi kaydı hiç girilemez (#6 → (a), kullanıcı kararı 2026-12-09).
- Onay yetkisi olmayan aktör için sonuç `flag`.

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
7. **M17-37 (yayın).** Sırası: gölge ölçüm → duyuru ve rehber notu (rehber en az bir bordro dönemi önce) → işletme başına açılış
   (M17-37'nin sırası; 2026-12-22 düzeltmesi). Bütün işletmeler geçince zincir okuyucusu (`accumulate`'in
   saat yolu) ayrı bir kartta kaldırılır. Dokunuş anı yön çözümünün (`resolveDirection`) `ClassifyCheckout` kullanımı (`internal/domain/tap/decide.go:795`) kalır.

**Tap ekranı ve kayıt:** yön, tahmin, çalışanın düzeltmesi (ADR 0032 Faz B), `business_day_start` ve `punch_events.direction`
aynen kalır (ADR 0052 K1).

## Yayın stratejisi — öneri, karar değil (M17-32'de sorulur)

| Seçenek | Anlamı | Bedel |
|---|---|---|
| (a) Global zaman anahtarı (`TAPPA_BUSINESS_DAY_FROM` biçimi) | bütün işletmeler aynı anda geçer | herkesin geçmiş rakamı aynı anda değişir; tek pod'da bir yazım hatası herkesi etkiler |
| **(b) İşletme listesi** (env; biçim Q56'nın M16 Faz H önerisidir, kodu bu dalda yoktur — ADR 0053 §2.6) | her işletme ayrı açılır; önce pilot işletmeler | her açılış bir config değişikliği, yani bir deploy; dört işletme için ucuz |
| (c) İşletme ayarı | sahip Account'ta ya da operatör açar | operatörse ADR 0021'in `op_*` listesi genişler (kullanıcı onayı); sahipse sahibin kendi duyurusu olur |

**Öneri (b).**
- Anahtar tek bir fonksiyonda okunur ve soranların kapalı listesine (M17-32 seçim 1) yapı alanı olarak enjekte edilir (CLAUDE.md §7);
  paket düzeyinde durum yoktur. Tap yolu (`checkin.Service`) anahtarı sormaz (2026-12-22 düzeltmesi; M17-37'nin tap yolu kuralı).
- Biçim hatası başlangıçta reddedilir (`internal/config`'in kuralı).
- Liste bütün işletmeleri kapsayınca anahtar ve zincir okuyucusu birlikte kaldırılır.
- **Açılış günü:** panel duyurusu (*"records are now counted by punch order …"*, metin M17-37'de) ve entegrasyon rehberi notu.
  Rehber notu, `/v1/timesheets` tüketicilerine en az bir bordro dönemi önceden verilir.

## Açık sorular

Bu tablodaki *"#N"* bu tablonun sırasıdır; `open-questions.md`'deki karşılığı **Q(59+N)**'dir (Q60–Q83, M17-01 2026-12-09'da
açtı; Q84 = #25, M17-03 ikinci denetim turu 2026-12-10'da açtı). Kartlar soruya *"*Açık sorular* #N"* diye atıf yapmaya devam eder; Q karşılığı ikinci sütundadır. Kullanıcı 2026-12-09'da
cevapladıkları *"cevaplandı"* diye işaretlidir; açık kalanların blokladığı kart son sütundadır.

| # | Q | Soru | ADR 0052 | Durum · bloklar |
|---|---|---|---|---|
| 1 | Q60 | K1 yorumunun teyidi: 5 dk istisnası ve görüntü eşleştirmesi hangi yönü okur | §2.1 K1 · açık konu 13 | **cevaplandı (2026-12-09, kullanıcı): kaydedilen yön** (`transactions.type`, çalışanın seçimi dahil) — M17-27, M17-35 bloklu değil |
| 2 | Q61 | K2 yorumlarının teyidi: kademe = kişinin varsayılanı; dakika çözünürlüğü | §2.1 K2 | **cevaplandı (2026-12-09, kullanıcı): onaylandı; kademe tarihli** (#8 ile birlikte) — M17-28 |
| 3 | Q62 | K3 alt kararı: (a) arşivden çıkarmada iptaller; (b) API'nin yönettiği satır panelden arşivden çıkarılır mı | §2.1 K3 | **cevaplandı (2026-12-09, kullanıcı): (3a) hepsi iptal, durum `invited`; (3b) panelden arşivden çıkarılamaz; API de arşivden çıkarmaz — K-25'e göre yeniden işe alım yeni satır açar** — M17-07 |
| 4 | Q63 | PDF kütüphanesi (bağımlılık mı, elle mi) | açık konu 2 | **cevaplandı (2026-12-20): (b)** — stdlib ile elle asgari PDF yazıcısı, yeni bağımlılık yok — M17-18, M17-36 |
| 5 | Q64 | Talep kartının parity'deki koşulu (§9) | açık konu 3 | **(a) cevaplandı (kullanıcı, 2026-12-22; üretim teyidi alındı — özellik üretimde kapalı kalır, parity listesi boş; açılması ayrıca sorulur)** — M17-33, M17-37 |
| 6 | Q65 | Bağlı merkez yöneticisinin holding eş mekânındaki kendi manuel kaydı | açık konu 16 | **cevaplandı (2026-12-09, kullanıcı): (a) giremez** — kaydı sahip ya da başka bir merkez yöneticisi girer; ADR 0037'ye tarihli not — M17-49, M17-50 |
| 7 | Q66 | Şube müdürünün onayladığı talep ve çalışanın ekranı | açık konu 17 | **cevaplandı (2026-12-09, kullanıcı): (a) şube onaylayamaz** — yalnız reddeder ya da merkeze bırakır; ekran değişmez — M17-50 |
| 8 | Q67 | Kademe değişikliği ve geçmiş | açık konu 4 | **cevaplandı (2026-12-09, kullanıcı): kademe tarihli** — işletme, şube, departman değişikliği *"bu günden itibaren"*; geçmiş ve kilitli haftalar kaymaz — M17-28 (şema) |
| 9 | Q68 | Şube yöneticisi departmanları görür mü (öneri: evet, şubesinin altındakileri) | açık konu 5 | açık — **bloklamaz**: M17-04 öneriyle ilerler; cevap farklı gelirse kart tarihli blokla değişir |
| 10 | Q69 | Resmi tatil kredisi varsayılanı | açık konu 6 | **cevaplandı (2026-12-21, kullanıcı): (a) düşülür** — işletme ayarı, varsayılanı düşmek (M17-20, M17-24); kapsamı #30 (Q89) — M17-38 |
| 11 | Q70 | Hastalıkta dinlenme günü; izinli güne gelen dokunuş | açık konu 7 | **cevaplandı (2026-12-21, kullanıcı): grid'de punch izni geçer, gün inceleme uyarısı taşır; punch da izin kaydı da kalır** — M17-22 (seçim 7, 8), uyarı M17-27/M17-34 |
| 12 | Q71 | Roster'a göre geç kalma (CLAUDE.md §5, ADR 0042) — **M17 dışı, karar bekliyor** | açık konu 8 | açık — bloklamaz (M17'de geç kalma değişmez) |
| 13 | Q72 | Personelin uygulamada vardiyasını ve iznini görmesi, izin istemesi (§9, ADR 0050) — **M17 dışı, karar bekliyor** | açık konu 9 | açık — bloklamaz (M17 dışı) |
| 14 | Q73 | Yayın anahtarının biçimi | açık konu 10 | **cevaplandı (2026-12-22, koordinatör, kullanıcının yetkisiyle): (b) env/Secret işletme listesi, adım adım açılır** — kullanıcı bilgilendirilir, yeniden açabilir — M17-32 |
| 15 | Q74 | `/v1/timesheets` alanlarının parity anlamı | açık konu 11 | **cevaplandı (2026-12-22, koordinatör, kullanıcının yetkisiyle): alanlar kalır, anlamlar rehberde iki dilde** — kullanıcı bilgilendirilir, yeniden açabilir — M17-32 |
| 16 | Q75 | Çalışan kodu tekilliği (M17-02'nin sayısıyla öneri) | açık konu 12 | **cevaplandı (2026-12-10, kullanıcı): (c) ertelenir** — M17-05'te indeks ve sayaç yok; M17-06 ve Faz F'de (Q79) M17-02'nin sayısıyla yeniden açılır |
| 17 | Q76 | **Şube yöneticisinin iptali için dört göz:** belge anında iptal veriyor (varsayılan). Alternatif: bekleyen öneri olsun, merkez onaylasın. Gerekçe: parity'de iptal saati artırabilir | açık konu 14 | **cevaplandı (2026-12-22, koordinatör, kullanıcının yetkisiyle): (a) şube anında iptal eder; iptal kimi, zamanı ve gerekçeyi taşır** — kullanıcı bilgilendirilir, yeniden açabilir — M17-29 |
| 18 | Q77 | Yıllık hakkın oranlanması (belge açıkça karar verilmesini istiyor; öneri: oranlama yok) | açık konu 15 | **cevaplandı (2026-12-21, kullanıcı): (a) oranlama yok** — hak yıl sonuna göre, arayüz metni buna uyar — M17-21, M17-25 |
| 19 | Q78 | Dönemli ödeme tipi için `btree_gist` eklentisi mi, kod ve tetikleyici mi | — (M17-05) | **cevaplandı (2026-12-10, kullanıcı): (a)** — `EXCLUDE USING gist` + `btree_gist` (00123) |
| 20 | Q79 | RMS ↔ Taptime veri sahipliği (D1–D6) | açık konu 1 | açık — Faz F |
| 21 | Q80 | Holding satırı (`site_*` dolu) iptal edilebilir mi | Ç3 | **cevaplandı (2026-12-09, kullanıcı): M17'de iptal edilemez** (öneri onaylandı) — M17-29 |
| 22 | Q81 | Group sekmesi şube kapsamlı yöneticiye | §5.2 (§9 satırı) | **cevaplandı (2026-12-09, kullanıcı): (a) gizlenir** — sahip ve merkez GRP-1'deki gibi görür; §9 cümlesi M17-04'te |
| 23 | Q82 | Tekil anahtar çakışmasının bedeli (adlandırılmış bedel) | Ç1 · §5.5 | **cevaplandı (2026-12-09, kullanıcı): kabul** — tek tip cevap + değersiz audit satırı + aktör başına oran sınırı — M17-04 |
| 24 | Q83 | Yöneticiyken kendi girdiği manuel kayda, sonra işletmenin tek onaylayıcısı kalan sahip karar verebilir mi | Ç2 | **cevaplandı (2026-12-09, kullanıcı): evet, `self_reviewed_own_entry` damgalı** — **yalnız** karar anında başka uygun onaylayıcı (yazandan başka aktif sahip ya da kipi `all` olan aktif yönetici) yokken; varsa dört göz aynen — M17-50 |
| 25 | Q84 | ADR 0048'in `scoped-access.sql`'i kapsam tablosunun yazma yetkilerini `tappa_readwrite`'a kopyalar mı (M17-03 ikinci denetim turu, 2026-12-10); öneri (a): kopyalamaz — operatör kapısı | Ç1 (M17-03 uygulama notu, madde 4) | **cevaplandı (2026-12-14, kullanıcı): (a)** — M17-04 done; betik değişikliği ve üretim koşusu kullanıcıda (`state.md`) |
| 26 | Q85 | Şube yöneticisi bir kişiyi düzenlerken o kişinin **başka şubedeki** vardiyalarını görür mü (M17-17'nin *"Also scheduled at other branches"* bloğu ve M17-14'ün 409 cümlesi; Faz B planı, 2026-12-20). Kaynak iki görünümde de gösterir (PAGES §A.14/4); Ç1 ise şubenin yalnız kendi şubesini gördüğünü söyler. Öneri (a): gösterir — yalnız düzenlenen kişi, yalnız görüntülenen hafta, yalnız hedef birimde `shift.plan` varken; tarih, öteki birimin adı, saat ya da etiket (çakışmayı çözmek için gereken asgari bilgi). (b): yalnız *"başka bir birimde vardiyası var"*, birim ve saat adlandırılmaz | Ç1 | **cevaplandı (2026-12-20): (a)** — **M17-14** cümleyi (a) ile yazdı (tarih, birim adı, saat); **M17-17** açık |
| 27 | Q86 | Shifts sayfasının §9 palet istisnasının renkleri (K4; Faz B planı, 2026-12-20). Öneri: altı etiket rozeti için açık zemin + koyu metin çiftleri — Weekly Off `#F1F5F9`/`#1E293B`, Annual `#D1FAE5`/`#065F46`, Unpaid `#FFE4E6`/`#9F1239`, Day Off `#E0F2FE`/`#075985`, Sick `#FFEDD5`/`#9A3412`, Maternity `#FCE7F3`/`#9D174D`; ziyaretçi etiketi metni `#B45309`. Çalışılan vardiya çipi, toplamlar, düğmeler ve kilit bandı Tappa paletinde kalır. Her çift WCAG kapısından (≥ 4,5:1) geçer; geçmeyen sessizce değiştirilmez. CLAUDE.md §9 istisna cümlesinin metni de kullanıcının onayıdır | K4 | **cevaplandı (2026-12-20): öneri**; §9 cümlesi kullanıcı onaylı (2026-12-21, M17-16) — M17-16 kapandı |
| 28 | Q87 | M17-18'in PDF'ine gömülecek Unicode yazı tipi (Faz B planı, 2026-12-20). Maltaca harfler (ċ ġ ħ ż) PDF'in standart kodlamasında yoktur; depodaki `woff2` dosyaları gömülemez (Brotli stdlib'de yok). Öneri: markanın yazı tiplerinin (Space Grotesk / IBM Plex Mono — ikisi de OFL) TTF dosyaları `internal/` altına gömülü varlık olarak eklenir, lisans metniyle. Q63 (b) ile birlikte cevaplanır; Q63 (a) seçilirse de yazı tipi gerekir | açık konu 2 | **cevaplandı (2026-12-20): öneri** — Space Grotesk / IBM Plex Mono OFL TTF + lisans metni gömülü varlık — M17-18 |
| 29 | Q88 | Faz B'nin CLAUDE.md §3 satırları (Faz B planı, 2026-12-20): `internal/domain/shiftplan/` (saf vardiya matematiği), `internal/domain/shifts/` (replace-day, kopyala, şablon; plan kilidi), M17-18'de `internal/pdf/` (Q63 (b) ise); §6'nın tenant kapsamsız tablo listesi değişmez. Öneri: metin yapıcının kart commit'inde önerilir, kullanıcı onaylar, ayrı `docs(claude)` commit'iyle yazılır (M17-09 emsali) | §5.2 | **öneri uygulandı (2026-12-20, orkestratör; usul sorusu)** — metin kart commit'inde önerilir, onaylanınca ayrı `docs(claude)` commit'i — M17-13, M17-14, M17-18 |
| 30 | Q89 | **Tatil kredisinin kapsamı** (Faz C planı, 2026-12-21; Q69 (a)'nın alt sorusu). (a) kişi istihdamdayken haftanın her `paid` tatili bir izin günü düşürür; aynı gün izinliyse bir kez sayılır — **öneri**; (b) yalnız Pazartesi–Cumartesi tatilleri; (c) yalnız kişinin o gün planlı vardiyası varken | açık konu 6 | **cevaplandı (2026-12-21, kullanıcı): (a)** — M17-38; M17-24 ayarın metnini (a) ile yazar |
| 31 | Q90 | **Şube yöneticisinin işaretlediği izin merkezin onayını bekler mi** (Faz C planı, 2026-12-21). (a) belgenin kuralı: tip başına `requires_approval`, altı tipin ön ayarı onaysız — her kayıt `approved` doğar; (b) şube yöneticisinin kredi veren tiplerdeki (`annual`, `sick`, `maternity`, `unpaid`) gerçek izni ve planlı etiket onayı `pending` doğar, merkez karar verir; dinlenme tipleri ve planlı etiketler etkilenmez; kaydı yazan karar veremez (Q83'ün istisnasıyla) — **öneri** (Ç2/Q66'nın deseni; matrisin `leave.decide`'ına anlam verir). Bedel (b): merkezin iş yükü; onaylanana dek kredi yok | Ç1, Ç2, Ç4 | **cevaplandı (2026-12-21, kullanıcı): (b)** — M17-22 (`BirthStatus`, seçim 7), M17-25 (bekleyen blok) |
| 32 | Q91 | Faz C'nin CLAUDE.md satırları (Faz C planı, 2026-12-21): §3'e `internal/domain/leaverules/` ve `internal/domain/leave/`; §7'ye *"ret gerekçesi ve kişinin izin tipi loglanmaz; audit yalnız kimlik ve geçişi taşır"*; §6'nın tenant kapsamsız tablo listesi değişmez. Öneri: metin kart commit'inde önerilir, kullanıcı onaylar, ayrı `docs(claude)` commit'iyle yazılır (Q88 emsali) | K6 · §5.2 | **öneri uygulandı (2026-12-21, orkestratör; usul sorusu — Q88 emsali)** — M17-26 |
| 33 | Q92 | **Punch'lı izin günü neyi sayar** (Q70'in kredi yarısı; üçüncü göz, 2026-12-21). Q70 punch'ın izni grid'de geçtiğini ve iki kaydın kaldığını söyledi; günün kredisi ve hakkı açık. (a) **öneri:** izin kredi vermez ve hak tüketmez; yalnız çalışılan saat sayılır; izin kaydı yönetici izni iptal edene ya da punch'ı düzeltene dek uyarıyla kalır. (b) ikisi de sayılır: izin kredisi + çalışılan saat, hak tüketilir | açık konu 7 · Ç4 | **cevaplandı (2026-12-21, kullanıcı): (a)** — punch'lı gün izin kredisi vermez ve haktan düşmez; yalnız çalışılan saat sayılır, kayıt uyarıyla kalır — M17-21 (sayaçların `Punched` girdisi, sayılan dönemin tamamı), M17-22 (kapı girdisi), M17-17 (rozetler), M17-23 (planlama kapısı, LL-12), M17-25 (kart sayacı), M17-27/M17-34 (uyarı), M17-38 (kredi) |
| 34 | Q93 | **Hastalığın içindeki dinlenme günü** (Q70'in ikinci yarısı; kaynakta açık politika sorusu, HR-REF §3.2.3). (a) **öneri:** işaretlenen her hastalık günü kademe sayar (gün kümesi modeli, kaynağın davranışı; panel tek gün yazar, dinlenme günü ancak işaretlenirse sayılır). (b) bir hastalık günü kademe ancak kişinin o gün planlı bir vardiyası varsa sayar; yoksa saymaz, kayıt yine kalır ve gün "dinlenme günü" işaretiyle görünür. "Planlı" üç kaynaktan okunur: (1) hastalık etiketini Shifts'te yazan birim için, etiket yazılmadan hemen önceki plan — etiket o birimin o günkü vardiyalarını siler ve silinen vardiyalar plan günlüğünde etiketin kaydına bağlı "kaldırıldı" satırları olarak kalır; (2) kişinin başka birimlerdeki o günkü güncel vardiyaları; (3) hastalık Work Hours'tan girildiyse (plana dokunmaz) bütün birimlerdeki o günkü güncel vardiyalar. Uygulanabilir, ama bedelleri var: iki zaman tabanı karışır (etiketin birimi yazıldığı ana, öteki birimler okunduğu ana bakar), bu yüzden başka bir birimde sonradan eklenen ya da silinen bir vardiya geçmiş bir hastalık gününün sayılıp sayılmadığını ve sonraki günlerin ücret kademesini geriye dönük değiştirir; Weekly Off'un yerine yazılan hastalık günü sayılmaz; ve Shifts'i hiç kullanmayan bir işletmede hiçbir hastalık günü kademe saymaz, yani hastalık limiti fiilen işlemez. | açık konu 7 | **cevaplandı (2026-12-21, kullanıcı): (a)** — işaretli her hastalık günü kademe sayar (15 tam + 36 yarım ücretli gün sayacından düşer) — M17-21 (hastalık kademesi), M17-22 (kapı girdisi), M17-23 (LL-14), M17-38 (kredi kademeleri) |
| 35 | Q94 | *"Share with team"* PDF'i hastalık ve doğum iznini adıyla basar mı (M17-18 kart düzeltmesi madde 16) | Ç4 · K6 | **cevaplandı (2026-12-21, kullanıcı): (b)** — paylaşım kopyası dört izin etiketini *"Leave"* basar; dinlenme etiketleri adıyla — M17-18 |
| 36 | Q95 | **Reddedilen iznin gerekçesini kim görür** (`leave_steps.reason`; M17-25 kart düzeltmesi madde 12). (a) kaydın yazarı (kayıt onun görünümündeyse), merkez ve sahip; `RefusalFor` değişmez; (b) (a) + çalışan, bir çalışan yüzeyi olduğunda; (c) yalnız merkez ve sahip | K6 · Ç1 | **cevaplandı (2026-12-22, koordinatör, kullanıcının yetkisiyle): (a)** — kullanıcı bilgilendirilir, yeniden açabilir — M17-35, M17-36 |
| 37 | Q96 | Faz D'nin CLAUDE.md satırları (usul; Q88, Q91 emsali) | §5.2 · ADR 0053 §3.4 | **öneri uygulandı (2026-12-22, orkestratör; usul sorusu)** — M17-28, M17-29, M17-31, M17-32, M17-33, M17-37 |
| 38 | Q97 | **Work Hours grid'inin renkleri** (CLAUDE.md §9; M17-34). ADR 0052 K4 (kullanıcı, 2026-12-09) halkanın, bekleyen işaretinin ve elsewhere kutusunun kaynağın renklerini sayılı bir §9 istisnasıyla taşıdığını zaten söyler; açık olan WCAG'ı geçen değerler ve K4'ün anmadığı saat çipiydi. (a) K4'ü uygula — `hrLabel` istisnası kaynağın renk aileleriyle, WCAG'ı geçen tonlarda büyür, WCAG testi, çip palette; (b) K4'ü geri al — yalnız palet, ADR 0052 değişir | §9 · K4 | **cevaplandı (2026-12-22, koordinatör): K4 (kullanıcı kararı 2026-12-09) uygulanır; tonlar WCAG'a göre ayarlanır; çalışılan saat çipi palette kalır** — M17-34 (değerler ve WCAG testi; CLAUDE.md §9 metni kart birleşirken ayrı `docs(claude)` commit'iyle) |
| 39 | Q98 | Departman biriminin Work Hours'u hangi punch'ları sayar (M17-31 seçim 4 — fonksiyon orada doğar; M17-34 seçim 5). (a) alan = birimin lokasyonu ∧ Pazartesi'deki ev birimi; (b) punch'ın `department_id` damgası; (c) lokasyonun bütün punch'ları | K1 · M17-08 | **cevaplandı (2026-12-22, koordinatör, kullanıcının yetkisiyle): (a)** — kullanıcı bilgilendirilir, yeniden açabilir — M17-31, M17-34 |
| 40 | Q99 | Şube, ev kişisinin kapsam dışı lokasyondaki saatinden ne görür (M17-34 seçim 10). (a) dakika, ad ve punch satırları; (b) dakika ve ad, satır yok; (c) hiçbiri | Ç1 | **cevaplandı (2026-12-22, koordinatör, kullanıcının yetkisiyle): (b)** — kişisel veri için en dar görünüm; kullanıcı bilgilendirilir, yeniden açabilir — M17-34, M17-35, M17-36 |
| 41 | Q100 | **Kademenin şube/departman düzeyi neyden okunur?** (M17-28 seçim 4, FD-13, *Liste düzeltmesi* 6; üçüncü göz, 2026-12-22). (a) o günün birim ataması — bedel: taşıma haftasında dokunuş anının sonucu bugünden ayrılır; (b) profil — bedel: taşımadan sonra geçmiş günler yeniden kovalanır, K2'nin *"geçmiş günler kaymaz"*'ına aykırı | K2 · M17-08 | **cevaplandı (kullanıcı, 2026-12-22) — (a)**; o günün birim ataması, geçmiş günler kaymaz; M17-28 ve M17-31 birleşebilir — M17-28 |
| 42 | Q101 | **Talebin parity günü hangi işlemde okunur?** (M17-33 seçim 1, 4, 6; 2026-12-22). kendi işleminde (a) · ledger'ın ayrı okuması (b) | K1 · açık konu 3 | **cevaplandı — (a)** (koordinatör, 2026-12-22, kullanıcının verdiği yetkiyle) — M17-33 |
| 43 | Q102 | **K4 hangi iş gününde sayılır?** (M17-33 seçim 3; 2026-12-22). okuma anındaki gün (a) · donmuş `business_day_start` (b) | K1 · açık konu 3 | **cevaplandı — (a)** (koordinatör, 2026-12-22, kullanıcının verdiği yetkiyle) — M17-33 |
| 44 | Q103 | **İş günü olmayan (manuel ya da M15 öncesi) açık punch kart alır mı?** (M17-33 seçim 2; 2026-12-22). Ü-Y2 kalır (a) · manuel çapa da kart alır (b) | K1 · açık konu 3 | **cevaplandı — (a)** (koordinatör, 2026-12-22, kullanıcının verdiği yetkiyle) — M17-33 |
| 45 | Q104 | **Onayın ikinci kontrolü (`Closes`) parity'de neyi sınar?** (M17-33 seçim 5, 6; 2026-12-22). parity'de yeniden koşu (a) · zincirin `Closes`'u (b) | K1 · açık konu 3 | **cevaplandı — (a)** (koordinatör, 2026-12-22, kullanıcının verdiği yetkiyle) — M17-33 |
| 46 | Q105 | **Bir sonuç ekranında iki aday çapa varsa hangisi sorulur?** (M17-33 seçim 3; 2026-12-22). bugünkü sıra (a) · türden bağımsız en taze (b) | K1 · açık konu 3 | **cevaplandı — (a)** (koordinatör, 2026-12-22, kullanıcının verdiği yetkiyle) — M17-33 |
| 47 | Q106 | **Kuyruğun odağı (`InspectIn`) parity'de neyi gösterir?** (M17-33 seçim 6; 2026-12-22). komşular zincirden (a) · parity günüyle sınırlı (b) | K1 · açık konu 3 | **cevaplandı — (a)** (koordinatör, 2026-12-22, kullanıcının verdiği yetkiyle) — M17-33 |
| 48 | Q107 | **Talebin tek sayılı günü hangi punch'lardan sayılır?** (M17-33 seçim 2 (kartın yazmadığı; hazırlıkta bulundu); 2026-12-22). yalnız sayılan (a) · sayılan ∪ bekleyen (b) · her yönlü kayıt (c) | K1 · açık konu 3 | **cevaplandı — (b)** (koordinatör, 2026-12-22, kullanıcının verdiği yetkiyle) — M17-33 |
| 49 | Q108 | ***"Açık gün hâlâ bugünse kart yok"* giriş talebine de uygulanır mı?** (M17-33 seçim 4 (kartın iki seçimi çelişir; hazırlıkta bulundu); 2026-12-22). iki türe (a) · yalnız çıkış talebine (b) | K1 · açık konu 3 | **cevaplandı — (b)** (koordinatör, 2026-12-22, kullanıcının verdiği yetkiyle) — M17-33 |

Kullanıcı ayrıca şunları onayladı (2026-12-09; ADR 0052 *Kabul notu*): kapsam ve kip yönetimi yalnız sahibin; geç kayıt
sayacı (*"kilitten sonra N kayıt geldi"*, her hafta kilitlenebilir). Sahip istisnası #24'tedir.

## Sonra (numarasız — kart açılınca sıradaki numarayı alır)

- **Zincir okuyucusunun kaldırılması:** bütün işletmeler parity'ye geçince.
- **Roster'a göre geç kalma:** ADR 0052 açık konu 8; CLAUDE.md §5 ve ADR 0042 değişikliği, kullanıcı kararı.
- **Personelin uygulamada vardiyasını ve iznini görmesi; izin talebi:** açık konu 9; §9 ve ADR 0050.
- **İşletmenin izin matrisini düzenlemesi:** `internal/policy`; Ç1'in dışı.
- **Doğum günü tebriği gönderimi:** ADR 0052 K6.
