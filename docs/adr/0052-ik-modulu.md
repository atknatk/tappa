# ADR 0052 — İK modülü (M17): çalışan kartı, vardiya planı, izin, çalışılan saat ve fazla mesai

- **Durum:** **Kabul edildi (2026-12-09).** Karar kullanıcınındır; bu ADR yalnız kaydeder. §2.1'deki altı madde
  kullanıcının açık kararıdır (*"belgenin dediği geçerli"*). §2.2'deki maddelerde belgeye uyulur, çünkü kaynakla çatışmazlar ya
  da Tappa'nın kendi depolamasıyla aynı davranışı verirler.
- **Kabul notu — kullanıcı kararları (2026-12-09, M17-01).** Kullanıcı açık soruları cevapladı. Hepsi kullanıcı kararıdır:
  1. **K1'in yorumu onaylandı:** kaydedilen yön (`transactions.type`, çalışanın seçimi dahil) 5 dk süzgecinin out→in
     istisnasında ve görüntü eşleştirmesinde okunur (açık konu 13 kapandı).
  2. **K2: kademe tarihlidir.** Kademenin değeri kişinin varsayılanıdır. İşletme, şube ve departman düzeyindeki değişiklik *"bu
     günden itibaren"* tarihli bir kırılma noktasıdır; geçmiş günler ve kilitli haftalar kaymaz. Dakika çözünürlüğü korunur
     (açık konu 4 kapandı).
  3. **K3'ün alt kararı onaylandı:** arşivden çıkarma oturumları, uygulama cihazlarını, bekleyen davetleri, aktivasyon
     isteklerini ve personel parolasını aynı işlemde iptal eder; durum `invited`'dır. API'nin yönettiği satır (`external_ref`
     dolu) panelden arşivden çıkarılamaz; API de arşivden çıkarmaz — K-25'e göre yeniden işe alım yeni satır açar.
  4. **Açık konu 16 → (a):** bağlı merkez yöneticisi holding eş mekânında kendi manuel kaydını giremez (Ç2).
  5. **Açık konu 17 → (a):** şube kapsamlı yönetici talebi onaylayamaz; yalnız reddeder ya da merkeze bırakır (Ç1, Ç2).
  6. **Group sekmesi şube kapsamlı yöneticiye gizlenir** (§5.2).
  7. **Tekil anahtar çakışmasının bedeli kabul edildi** (§5.5).
  8. Önceden *"orkestratör önerisi"* etiketli dört madde **onaylandı** ve *"kullanıcı onaylı (2026-12-09)"* diye işaretlendi:
     - kapsam ve kip yönetimi yalnız sahibindir;
     - sahibin `self_reviewed_own_entry` istisnası — **yalnız** karar anında başka uygun onaylayıcı (yazandan başka aktif sahip
       ya da kipi `all` olan aktif yönetici) yokken; varsa dört göz aynen (Ç2);
     - holding satırı M17'de iptal edilemez;
     - geç kayıt sayacı.

  Faz A'nın kapıları (açık konu 16, 17; plan *Açık sorular* #3, #22, #23) bu cevaplarla açıldı. Açık kalanlar §4'te ve
  `docs/plan/open-questions.md`'de Q numarasıyla durur.
- **M17-03 uygulama notu (2026-12-10).** Faz A'nın ADR'si bu ADR'dir: Ç1 ve en sondaki *"M17-03 uygulama notu"*
  (orkestratör kararı 2026-12-10; Faz A'nın sonraki kartları notlarını oraya tarihli ekler). Not kararı değiştirmez; uygulamanın
  keskinleştirdiği yerleri adıyla yazar.
- **M17-05 uygulama notu (2026-12-10).** En sonda: Q78 → (a) (`btree_gist`, kullanıcı kararı), Q75 → (c) ertelendi (kullanıcı
  kararı), kip/kapsam kolunun `WHEN` genişletmesi (orkestratör kararı) ve aktör işaretinin tasarımı.
- **M17-08 uygulama notu (2026-12-11).** En sonda: tarihli birim geçmişi (append-only), yalnız başlangıç satırını yazan geri
  doldurma (M17-02 ertelendi), panel satırını doğrulanmış aktöre bağlayan tetikleyici ve geçmişte görünen birimin silinemezliği.
- **M17-10 uygulama notu (2026-12-12).** En sonda: üyelik başına tercih tablosu, okuyucunun kapsamla kesişmesinin izin matrisi
  olması ve varsayılanın tanımı; tercih bir yetki değildir.
- **M17-49 uygulama notu (2026-12-12).** En sonda: yönetici ↔ çalışan bağı (`employees.admin_user_id`), bağ izi, öz-kart kemeri, öz-karar
  retleri ve manuel satırın DB kemeri (ADR 0037 T148-1/2); `self_decided` damgası M17-50'ye devredildi; **kullanıcı kararı 2026-12-12:**
  `standard_hours_per_day` öz-kart alanları listesine eklendi.
- **M17-04 uygulama notu (2026-12-14).** En sonda: kapsam panelin her yüzeyinde (rota envanteri, sorgu içi süzgeç, yazma içi
  kontrol), yeni yöneticinin `locations` doğması (00136) ve Down kemeri, okumaların punch kuralı, Q84 → (a)'nın bekleyen ops adımı.
- **M17-07 uygulama notu (2026-12-15).** En sonda: K3'ün arşivi (son çalışma günü) ve arşivden çıkarma eylemi, güvenlik ağı (00137) ve
  aynı geçişlerdeki öz-kart kontrolü (`UPDATE OF` tuzağı), alt kararın iptallerinin ölçümü (kuyruk dahil), #3b, orkestratör kararları ve
  faturalama damgalarının korunması (00138, kullanıcı kararı 2026-12-17).
- **M17-12 uygulama notu (2026-12-20).** En sonda: vardiya planının şeması (00142) — satır başına somut gün dilimi, ebeveyn/çocuk
  günlüğü ve kaldırmanın çocuk satırı olması, şablonlar, üç kemer (aktör ve plan kilidi yalnız `tappa_app` oturumunda; append-only,
  çocuğun uyumu ve `created` girdisi her rolde), kilit anının Go'nun `StartOfDay`'iyle aynı kurulması ve adlandırılmış bedeller;
  madde 12: güvenlik denetiminin ikinci turu (00143 — kilit commit'te yeniden ölçülür, anahtar indeksleri, erişimin öz denetimi).
- **M17-14 uygulama notu (2026-12-20).** En sonda: planın yazma yolu (`internal/domain/shifts`) — adımların ifşa kuralı olan sırası, kişinin ad
  alanlı vardiya kilidi, kapsamın yazma içinde okunması ve birim çiftinin doğrulanması (D4), iki kemerin reddinin tek `ErrWeekLocked`'a
  çevrilmesi, Q85 (a)'nın 409 cümlesi, redline R5f (`SET CONSTRAINTS`) ve adlandırılmış bedeller.
- **Faz D'nin ADR'si (2026-12-22).** Ç5'in (hafta kilidi, anlık görüntü, kilit öncesi liste) depolama ve kilit sınırı kararları ve §6'nın
  yayın anahtarı [ADR 0053](0053-calisilan-saat-kilidi-ve-parity-yayini.md)'tedir (*Kabul edildi, 2026-12-22*). Bu ADR'nin K1–K6'sı ve Ç1–Ç7'si
  değişmez; Faz D kartlarının iptal ve iş günü uygulama notları yine bu ADR'nin sonuna eklenir.
- **Faz E notu (2026-12-23).** En sonda: fazla mesai kartlarının (M17-38 … M17-41) cevaplanmış sorularının dayanağı (kullanıcı kararı
  ya da kaynağın bölümü) ve kullanıcı kararı bekleyenler. Faz E'nin kapanışı onu *"Faz E kapandı"* notuna çevirir (T23).
- **Tarih:** 2026-12-09 · **Plan:** [m17-ik.md](../plan/m17-ik.md) · **Dal:** `claude/ecstatic-goodall-u9wq6y` (ADR yazıldığında
  yalnız belge; 2026-12-10'dan beri aynı dalda M17-03'ün kodu da var — en sondaki *"M17-03 uygulama notu"*)
- **Karar veren:** kullanıcı (ürün sahibi), 2026-12-09.
- **Kaynaklar:** müşterinin referans İK uygulamasının (RMS) iki belgesi. İkisi de **repoda yok** ve depo public olduğu için
  kopyalanmadı. Kurallar burada Tappa'nın gereksinimi olarak yeniden ifade edilir ve bölüm numarasıyla anılır:
  - **HR-REF**: *HR Processes Reference* (§0 kavramlar, §1 çalışan kartı, §2 vardiya planı, §3 izin, §4 çalışılan saat ve
    fazla mesai, §5 RMS ↔ Taptime entegrasyonu);
  - **PAGES**: *Shifts & Work Hours Pages — Build Spec* (§A Shifts, §B Work Hours, §C Overtime, §D kabul testleri).
  *"HR-REF §4.7/10"* = §4.7'nin 10. maddesi.
- **İlgili:** CLAUDE.md §1, §3, §4.1–§4.7, §5, §6, §7, §9 · ADR 0008 · 0009 · 0010 · 0011 · 0021 · 0023 · 0025 · 0027 ·
  0028 · 0031 · 0032 · 0037 · 0038 · 0042 · 0045 · 0046 · 0050 · `docs/handoff.md` §3 · `docs/plan/roadmap.md`
  *"MVP kapsamı dışında"* · Q13, Q47, Q52, Q56, Q59.
- **Atıf kuralı:** `file:line` atıfları `main` `14ce659`'e göredir (son migration `00117`). **Okundu** = dosyadan okundu. Bu ADR
  hiçbir şeyi ölçmedi; ölçümler plandaki kartlarındır.

---

## 1. Bağlam

### 1.1 Kapsam tersine dönüyor

Kullanıcı 2026-12-09'da referans uygulamadaki dört İK alanının Tappa'da yapılacağını söyledi: çalışan kartı, haftalık vardiya
planı (roster), izin takibi, çalışılan saat ile fazla mesai. Yöneticilerin her gün kullandığı üç sayfa da (Shifts, Work Hours,
Overtime) yapılacak. Bu karar iki yazılı kapsam cümlesini tersine çevirir:

- `docs/handoff.md` §3: *"Bordro/izin/vardiya planlama MVP'de YOK."* (bu ADR ile güncellendi);
- `docs/plan/roadmap.md:110-115` *"MVP kapsamı dışında"*: *"izin/tatil yönetimi · vardiya planlama (scheduling)"*
  (orkestratör günceller, M17-01).

**Ücret hesabı kapsam dışında kalır** (tutar, bordro pusulası, parasal kesinti). Kaynak da onu kapsam dışı sayar (HR-REF giriş,
*Out of scope*). Tappa saat **sayar**, para hesaplamaz. Konumlanma cümlesinin bordro yarısı (*"bordroyu istediğin sisteme CSV/API
ile ver"*) bu anlamda geçerliliğini korur.

### 1.2 Tappa bugün (okundu)

| Alan | Bugün | Atıf |
|---|---|---|
| Panel rolleri | `owner` ve `manager`. Yönetici şubeye bağlanamaz. Personel ekleme, davet, deaktivasyon, `flag` onayı ve manuel kayıt rol sınamaz | `db/migrations/00006_create_admin_users.sql:66`; Q47'nin düzeltme notu (`docs/plan/open-questions.md:111`) |
| Organizasyon | `locations` + `departments`. Departman hep bir şubenin altındadır | `00002_create_locations_departments.sql:76` |
| Çalışan | ad, kod (etiket, tekil değil), e-posta, unvan (serbest metin), durum, profil şubesi, departman, kişi kesimi, dış referans | `00003_create_employees_sessions.sql:20-60`; `00037_add_external_refs_and_the_invite_queue.sql:59-71`; `00064_add_the_business_day.sql` |
| Pasifleştirme | tek yönlü; oturumu iptal etmez | ADR 0010 |
| Birim geçmişi | yok. Taşıma satırı yerinde günceller | `db/queries/employees.sql:772` (`MoveEmployee`) |
| İş günü | kademe: kişi → departman → profil şubesi → işletme. Dokunuşta hesaplanır, `transactions.business_day_start`'ta donar | ADR 0032 §A.2, §A.5 |
| Eşleştirme | yön zinciri (`ledger.events` + `accumulate`, altı çıkış sınıfı). Panel raporu, `/v1/timesheets` ve Saatlerim tek algoritmayı paylaşır | `internal/domain/ledger/report.go:729`, `:1012`; `timesheet.go`; `ownhours.go:92`; ADR 0032 §A.6; ADR 0046 §1 |
| Manuel kayıt | doğrudan `verdict='ok'`, lokasyon çalışanın profil şubesi; düzeltme yalnız kısaltır | `db/queries/transactions.sql:488-607`; ADR 0011 |
| Onay | karar yalnız `flag` satırına | `00005_create_transactions_audit_reviews.sql:347` |
| Talep | `punch_claims` + kararları; çapa yön zincirinden gelir | ADR 0032 Faz C; `internal/domain/claim/chain.go:128` |
| Vardiya | lokasyon/departman başına tek günlük pencere. Yalnız geç kalma için kullanılır, kayıtta donar | `00002:32`; ADR 0042 |
| Roster, izin, tatil, kontrat saati, hafta kilidi | **yok** | Q52 (`open-questions.md:116`) |
| Dışa aktarım | CSV. PDF/XLSX kütüphanesi yok | `go.mod` |

### 1.3 Yeşil alan

ADR 0037 §1.3'e göre (2026-11-06) canlıda dört işletme var; her birinde bir sahip, sıfır yönetici. Q52'nin ölçümüne göre
(2026-11-19) 13 lokasyonun ve 6 departmanın hiçbirinde vardiya tanımlı değil. Bu yüzden göç riski düşük. Plan M17-02 yeniden ölçer.

---

## 2. Karar

### 2.1 Çatışan altı nokta — kullanıcının kararı: *"belgenin dediği geçerli"*

#### K1 — Eşleştirme index parity'dir ve tek hesap yolu vardır

Kaynak: HR-REF §4.3.2 (adım 3), §4.3.3, §4.3.4, §4.7/1, §4.7/7, §4.7/8, §4.7/10, §0.3/6 · PAGES §D.2 (DD), §D.3 (WH),
§D.4 (RW).

- **Çiftleme.** Bir iş günü kovasındaki sayılabilir punch'lar zamana göre sıralanır ve sıra numarasıyla çiftlenir: (0,1),
  (2,3), …. Tek kalan son punch açık çifttir ve 0 dk sayılır. Her çiftin süresi dakikaya yuvarlanır.
  Asgari ya da azami süre, mola düşümü ve çift başına tavan yoktur.
- **5 dk tekrar süzgeci (çiftlemeden önce).** Son **tutulan** punch'tan 5 dk içinde gelen punch hesaba girmez. Tek istisna:
  önceki tutulan punch'ın durumu `out`, yenisinin durumu `in` ise yeni punch tutulur.
- **Çapraz alan genişletmesi.** Önce parity çiftleri kurulur. İki ucu da dolu ve farklı alanlı bir çiftin önüne 0 dk'lık
  bir çift eklenir. Sonraki çiftlerin rolü kaymaz, gün toplamı parity çiftlerinin toplamıdır.
  - **Alan Tappa'da bir kimliktir**, ad değildir (HR-REF §1.5/6). Kendi mekânındaki satırda alan `location_id`'dir.
  - Holding eş mekânındaki satırda `location_id` NULL'dır (K-30), alan `site_location_id`'dir (ADR 0027 §9).
  - İki alan da yoksa alan boştur ve genişletmeye girmez (WH-14, WH-15).
- **Yön eşleştirmeyi belirlemez; eşleştirmeyi parity belirler.** Kaydedilen yön (`transactions.type`), Tappa'da kaynağın cihaz
  durumunun (`punchState`) karşılığıdır. Saat hesabında yalnız iki yerde okunur:
  1. 5 dk süzgecinin out→in istisnasında;
  2. gün modalının **görüntü** eşleştirmesinde (PAGES §B.8.7; hesap yine parity'dir).

  Ayrıca iki inceleme uyarısını üretir: `parity_mismatch` (kaydedilen yön ≠ parity rolü) ve `employee_direction`
  (`direction_source='employee'`). Uyarılar hesabı **hiçbir zaman** değiştirmez.
  - **Bu bir yorumdur; kullanıcı onayladı (2026-12-09).** Kaynakta iki ayrı alan var: istisnayı ve görüntü eşleştirmesini besleyen
    cihaz durumu (HR-REF §4.1.1 `punchState`, §4.3.3'ün son cümlesi) ve yalnız uyarı üreten Taptime yönü
    (`punchDirection`/`directionSource`, HR-REF §4.1.1, §4.3.4). Tappa'da ikisinin yerine **tek bir alan** vardır.
  - Yorumun sonucu: çalışanın seçtiği yön (ADR 0032 Faz B, `direction_source='employee'`) de istisnaya girer. Örnek: çalışanın
    "Not right? Clock in" seçimiyle yazılmış bir `in`, 5 dk içindeki önceki `out`'tan sonra tutulur.
  - **Elenen alternatif:** istisna, motorun otomatik yönü D'den okunur (ADR 0032 §B.3–§B.4). D saklanmaz ama türetilebilir:
    `direction_source='employee'` ise D kaydedilen yönün tersidir, değilse kaydedilen yöndür. Bu alternatifte çalışanın seçimi
    istisnayı etkilemezdi. Kullanıcı kaydedilen yönü seçti (kullanıcı kararı 2026-12-09; açık konu 13 kapandı).
- **Tek hesap yolu.** Panel raporu, anomali ekranı, CSV, `/v1/timesheets`, Saatlerim (tarayıcı ve uygulama), Work Hours ve
  Overtime **saati** aynı fonksiyondan okur. ADR 0046'nın *"ikinci bir eşleştirme algoritması yok"* ilkesi korunur, yalnız
  algoritma değişir. Geçiş sırasında iki algoritma kodda bir süre birlikte durur. Ama her işletme her an **yalnız birini** görür (§6).
- **Yönle çalışmaya devam eden okuyucular — adlandırılmış.** Şu okuyucular saat değil **o anki varlık** okur ve yönle çalışmaya
  devam eder:
  - Pass ekranının *"on the floor now"*ı (`internal/domain/ledger/floor.go`, `CountOnTheFloorByVenue` —
    `db/queries/transactions.sql:1367`);
  - uygulamanın içeride durumu ve *"hâlâ içeridesin"* hatırlatması (ADR 0050 §2 (ii)–(iii), `internal/domain/tenant/presence.go`,
    `GetLastOpenTransaction` — `transactions.sql:16`);
  - tap ekranının tahmini (`tap.PredictDirection`).

  Bunlar saat toplamı üretmez, bu yüzden tek hesap yolunun dışındadır. Bir kişi parity'de "açık" ama yön zincirinde "içeride
  değil" görünebilir. Plan M17-32 bu farkı ölçer ve gerekirse varlık okumasını da parity'ye bağlamayı ayrı bir soru olarak getirir.
- **Dokunuş anında değişen bir şey yok.** Yön yine dokunuşta hesaplanır ve kaydedilir: tap ekranının tahmini (*"Clock in"* /
  *"Clock out"*), `punch_events.direction` (K-40) ve çalışanın düzeltmesi (ADR 0032 Faz B) aynen kalır.

#### K2 — İş günü okuma anında çözülür

Kaynak: HR-REF §1.1.6, §1.2.6, §4.1.3, §4.3.1, §4.4.4, §1.5/4–5, §4.7/2–4 · PAGES §B.8.2, §B.14/4, §D.1 (BD, SDH).

- **Geçmiş ve istisna.** Kişi başına tarihli bir **geçmiş** tutulur (*"şu günden itibaren"*), ayrıca **tek günlük istisna**.
  Çözüm sırası: istisna › geçmiş › kişinin varsayılanı › sistem varsayılanı. Geçmişte ters aralıklar yok sayılır, en geç
  başlayan kazanır, eşitlikte en yeni `created_at`.
- **Punch'ın iş günü.** Punch'ın **kendi takvim gününün** çözülmüş saatine bakılır. Yerel saat ≥ H(gün) ise iş günü o gündür,
  değilse bir önceki gündür. İş günü D'nin penceresi `[D @ H(D), D+1 @ H(D+1))` olur. Pencerenin **iki ucunu** sunucu çözer,
  istemciye hiçbir uç bırakılmaz.
- **Düzenleme geçmişi yeniden kovalar.** Kilit kontrolü düzenlemenin **tüm erimini** kapsar: bir sonraki kırılma noktasına
  kadar, açıksa sonsuza. Erimde kilitli bir hafta varsa hiçbir şey yazılmaz. Aynı başlangıç gününe yeniden yazmak satırı yerinde
  günceller. Zaten o değere çözülen gün için hiçbir şey yazılmaz.
- **ADR 0032 §A.5'in donması saat hesabı için düşer.** `business_day_start` yazılmaya devam eder, çünkü motorun o an kullandığı
  değerin kanıtıdır (§4.3). Ama okuma onu kova olarak kullanmaz.
- **Tür — yorum; kullanıcı onayladı (2026-12-09).** Belgenin saati 0–23 arası tam bir saattir (HR-REF §1.1.1 `startDayHour`, §1.1.6).
  Tappa'nın kesimi `time` türündedir ve dakika çözünürlüğü taşır (ör. KM 23:00, ama 05:30 da yazılabilir). Geçmiş ve istisna
  aynı türü kullanır. Bu, belgeyle uyumlu bir **üst kümedir**: tam saatli her değer belgeyle aynı sonucu verir (BD-01…05) ve
  kural `yerel saat < H` yerine `yerel duvar saati < kesim` olur. Tam saatle sınırlamak bugünkü dakikalı bir kesimi kırardı.
  Dakika çözünürlüğü korunur.
- **Dokunuş anı aynı çözücüyü kullanır.** ADR 0032 §A.1'in yön kuralı aynı çözücüden okur. Böylece tahmin edilen yön ve okunan
  kova aynı iş gününe bakar.
- **Kademe = kişinin varsayılanı (yorum; kullanıcı onayladı, 2026-12-09).** Tappa'nın bugünkü kademesi (kişi → departman →
  profil şubesi → işletme `day_cutoff`, ADR 0032 §A.2) belgedeki *"kişinin varsayılanı"*nı üretir ve belgenin sırası onun
  üstüne kurulur: istisna › geçmiş › kademe › sistem varsayılanı. İşletme `day_cutoff`'ı `NOT NULL DEFAULT '05:00'` olduğu için
  pratikte sistem varsayılanına inilmez.
- **Kademe tarihlidir (kullanıcı kararı 2026-12-09; açık konu 4 kapandı).** Kademe yalnız okumada ve tek değerle çözülseydi,
  bir kademe değerini değiştirmek o değeri devralan herkesin **geçmiş** punch'larını da yeniden kovalardı. Bu yüzden:
  - işletme, şube ve departman düzeyindeki her değişiklik *"bu günden itibaren"* tarihli bir kırılma noktası olarak kaydedilir;
    kademe düzeylerinin de tarihli bir geçmişi olur;
  - geçmiş günler ve kilitli haftalar kaymaz; kilit kontrolü değişikliğin erimini kapsar (yukarıdaki kural);
  - geçişte her düzeye bugünkü değeriyle bir başlangıç satırı yazılır, böylece geçiş anında hiçbir geçmiş hafta yeniden
    kovalanmaz.

  Şema plan M17-28'dedir.
- **Ön koşul.** M17, iş günü yayın anahtarının (`TAPPA_BUSINESS_DAY_FROM`, ADR 0032 §A.8) kalıcı olarak açık olduğunu varsayar.
  Üretimde bu anahtar 2026-10-22'den beri açıktır (`deploy/k8s/05-config.yaml:206`). Anahtar kapalı bir ortamda Work Hours
  çizilmez.

#### K3 — Arşivden çıkarma vardır

Kaynak: HR-REF §1.2.3, §0.3/4.

- **Arşiv.** Arşiv, bugünkü deaktivasyon (`status='deactivated'`, oturum iptal edilmez — ADR 0010 §1 aynen) ile işten çıkış
  tarihinin birleşimidir. Tarih verilen tarihtir, yoksa işletme diliminde bugündür. Arşivden çıkarma bu tarihi temizler.
  Kalıcılık katmanında bir güvenlik ağı vardır, hangi yoldan olursa olsun aynı işlemde çalışır:
  - durum `deactivated`'a geçer de tarih yoksa bugünün tarihi damgalanır;
  - durum `deactivated`'dan çıkar da tarih varsa temizlenir. Arşivden çıkarma kişiyi `invited`'a döndürür (aşağıdaki alt karar).
- **ADR 0010 değişir.** ADR 0010 §2'nin *"Ürünün içinde geri dönüş YOKTUR"* hükmü bu kararla değişir.
- **Alt karar (kullanıcı kararı 2026-12-09: hepsi iptal).** Yeniden etkinleşen çalışanın eski bağları **canlanmaz**. Arşivden
  çıkarma aynı işlemde şunları iptal eder:
  - tarayıcı oturumları ve uygulama cihazları;
  - bekleyen davetleri ve aktivasyon onay bağlarını;
  - açık müdür onaylı aktivasyon isteklerini. Onaylanmış ama toplanmamış istek davet iptaliyle etkisiz kalır (plan M17-07);
  - ADR 0051'in personel parolasını ve parola linklerini (Faz H bu karttan önce gelirse).

  Durumu `invited`'a döndürür. Kişi yeni bir aktivasyonla geri gelir. Gerekçeler:
  1. ADR 0010 §1 deaktive kişinin oturumunu bilerek canlı tutar ki denemesi §5 satır 4'te kaydedilsin. Arşivden çıkarma o
     oturumu iptal etmezse, belki aylardır başka birinin elinde olan bir telefon sessizce yeniden geçerli olur.
  2. `employees.status='active'` değerini yalnız davet tüketimi yazar (Q59 ölçümü, `db/queries/invites.sql:72-97`).
     `invited`'a dönmek bu değişmezi korur.
  3. ADR 0010'un *"davet reddedilir"* savunması aynen kalır (deaktive satıra davet bir yetki yükseltmesidir). Geri dönüşün tek
     yolu yetkili, iki adımlı, onayı sunucuda zorlanan ve `audit_log`'a yazılan arşivden çıkarma eylemidir. Davet ancak ondan
     sonra kabul edilir.
- **Dış API değişmez.** Pasif çalışana `active:true` göndermek yeni satır açar (ADR 0028 K-25). Bu kural Faz F'ye kadar aynen
  kalır.
- **API'nin yönettiği satır (kullanıcı kararı 2026-12-09).** Dış referansı olan bir satır (`external_ref` dolu) panelden
  **arşivden çıkarılmaz**; panel o satırda *"arşivden çıkar"* sunmaz. API de arşivden çıkarmaz: K-25'e göre yeniden işe alım
  aynı ref'le yeni satır açar. Bu kişinin yaşam döngüsü entegre sisteme aittir ve HR-REF §5.1'e göre dış sistem sonraki itişte
  kişiyi yeniden pasifleştirir. Panelden arşivden çıkarmak iki sistemi çatıştırır ve
  `employees_tenant_external_ref_key` (`00037:112-114`) aynı ref'li aktif bir satırla çakışır. Faz F'nin D1 kararı bunu
  değiştirebilir.

#### K4 — İK grid ve modallarında rozet renkleri belgedeki gibidir

Kaynak: PAGES §A.4, §A.7.1, §B.5.3, §B.5.4, §B.8.4 · HR-REF §2.9, §3.3.3, §3.3.4, §4.5.1.

- İzin ve etiket rozetleri, bekleyen işareti, inceleme halkası ve "elsewhere" kutusu belgenin renk kodlamasını kullanır.
- CLAUDE.md §9'un *"paletin dışına çıkma"* kuralına İK yüzeyleri için **sayılı bir istisna** gelir. Bu yüzeyler: Shifts, Work
  Hours ve Overtime sayfaları, onların modalları, çalışan kartının İK panelleri.
- **Etkilenmeyenler:** tap, sonuç ve aktivasyon ekranları. Panelin kaşe damgaları ve durum→renk eşlemesi de değişmez.
- Renkler bir WCAG kontrast kapısından geçer (ADR 0023'ün accent kapısının deseni). Renk tek başına anlam taşımaz: etiket metni
  her zaman yazılır (PAGES §B.5.3'ün halka/rozet ayrımı da aynı ilkeyi izler).

#### K5 — Roster PDF'i sunucuda üretilir; XLSX stdlib ile yazılır

Kaynak: PAGES §A.9, §B.7 · HR-REF §2.9.

- **PDF.** Kütüphane seçimi (bağımlılık mı, elle yazılmış asgari bir PDF yazıcısı mı) CLAUDE.md §1 gereği **ayrıca sorulur**.
  Bu açık bir sorudur ve plan M17-18'i bloklar.
- **XLSX.** Dosya tek sayfadır; başlık satırı ve ad sütunu dondurulur, bir imza sütunu vardır. `archive/zip` + `encoding/xml`
  ile yazılır, yeni bağımlılık gerekmez.

#### K6 — Kişisel veri belgedeki gibi tutulur

Kaynak: HR-REF §1.1.1, §1.3.2, §1.3.3.

- Çalışan kartına şu alanlar girer: kimlik kartı numarası, pasaport numarası, doğum tarihi, cinsiyet, uyruk, adres, telefonlar,
  takma ad, tebrik dili ve tebrik bayrağı.
- **Tappa'nın ek güvencesi.** Bu alanlar CLAUDE.md §7'nin *"Asla loglanmaz"* listesine eklenir; hata mesajı ve `audit_log`
  `detail`'i de buna dahildir. Audit satırı yalnız değişen alanın **adını** taşır. Öneri: alanlar tap yolunun okuduğu sıcak
  `employees` tablosunda değil, ayrı ve dar yetkili bir tabloda dursun (plan M17-05). Bu bir çatışma değil, bir ektir.
  - O tablo, üretimin BYPASSRLS insan erişimi rollerinden (ADR 0048; bu dalda doğrulanamadı) aynı migration'da geri alınır.
    Desen ADR 0051'in parola tablolarındaki `DO` bloğudur.
  - Tap yolu, `/v1` ve akış sorguları tabloyu hiç anmaz.
- **Tebrik.** Doğum günü tebriği alanları veri olarak tutulur. Gönderme özelliği kaynaklarda tanımlı olmadığı için M17'nin
  dışındadır.

### 2.2 Çatışmasız maddeler — belgeye uyulur

Bu maddeler kaynakla çatışmaz ya da Tappa'nın kendi depolamasıyla aynı davranışı verir.

**Ç1 — Şubeye bağlı yönetici ve izin matrisi.** Kaynak: HR-REF §0.3/7, §1.2.11, §1.4, §2.11, §3.3.7, §4.6, §4.7/14 · PAGES
§A.1, §B.1, §B.13.

- **Kapsam.** Yöneticiye lokasyon kapsamı verilir. Kapsamlı kullanıcı yalnız kendi şubesinin kişilerini ve verisini görür ve
  yazar. Seçili şubesi yoksa **hiçbir şey** görmez, asla "her şey" değil.
- **Kapsam kipi açıktır; satırın yokluğu bir yetki değildir.**
  - `admin_users` satırında açık bir kip durur: `all` (merkez) ya da `locations` (şube).
  - **Göç anında mevcut bütün satırlar `all` olur.** Bu bugünkü davranıştır; ADR 0037 §1.3'e göre canlıda yönetici yoktur.
  - **Göçten sonra yeni bir `manager` satırının varsayılanı `locations`'tır.** Kapsam satırı olmadan doğar, yani hiçbir şey
    görmez (HR-REF §1.2.11: *"never everything"*).
    - Gerekçe: kimlik tanımcısı yönetici satırını bu sütunu anmadan yazar (`00085:784-786`). Varsayılan `all` olsaydı her yeni
      yönetici sessizce merkez doğardı.
    - Varsayılan, şube yöneticisinin ilk kez doğabildiği kartın (plan M17-04) migration'ında `locations`'a çekilir. Kapsam
      handler'lara uygulanmadan DB bir yöneticiyi **varsayılan yoluyla** "şube" saymaz. Tek istisna, aşağıdaki canlanma
      penceresidir. M17-03 ile M17-04 arasında doğan yönetici satırları M17-04'ten sonra da `all` kalır.
    - Bir `BEFORE INSERT OR UPDATE OF role, unlinked_at, scope_mode` tetikleyicisi şunları yapar:
      - `owner` satırına `all` yazar (ayrıca `CHECK (role <> 'owner' OR scope_mode = 'all')`);
      - **canlanan** bir `manager` satırına (`OLD.unlinked_at IS NOT NULL AND NEW.unlinked_at IS NULL`) `locations` ve yeni bir
        `scope_epoch` (`clock_timestamp()`) yazar;
      - `all` → `locations` geçişinde de epoch'u ilerletir.

      `OLD`/`NEW.unlinked_at` satır değeridir ve sütun yetkisi istemez. `tappa_app` `unlinked_at`'i okuyamaz (ADR 0031 R16) ve
      bu değişmez. Ölçüm plan M17-03'tedir. Aynı kart sahibin kip ve kapsam yazmalarını `resolve_admin_owners_by_tenant`'ın
      kümesine bağlar.

      Kapsam okuması tek bir okuyucudadır ve yalnız `created_at >= scope_epoch` olan kapsam satırlarını sayar. Plan M17-03 saat
      geri sıçramasına karşı bir nesil sayacını seçenek olarak taşır; kart onu seçerse bu ADR'ye tarihli bir not düşülür.
      **Not (2026-12-10):** kart nesil sayacını seçti (`admin_users.scope_gen`; kural ve anlam aynı) — en sondaki *"M17-03
      uygulama notu (2026-12-10)"*, madde 1.

      Böylece kimlik tanımcısının satırı yerinde canlandıran iki yol eski kapsamla dönemez:
      - davet kabulü (`00085:766-778`);
      - reddedilmiş bağın yeniden kurulması (`identity_relink_refused`, `00072:944`, UPDATE `:1027-1029`).

      Kimlik çözme (`identity_unlink_backfilled`, UPDATE `00102:815-817`) satırı canlandırmaz, **çözer** (`unlinked_at = now()`).
      Tanımcıya DELETE ya da sütun yetkisi verilmez; `NEW`'i değiştirmek yetki istemez ve ADR 0031'in matrisi genişlemez.
    - **Kapsam ve kip yönetimi yalnız sahibindir** (*kullanıcı onaylı (2026-12-09); mevcut kuralı korur*). Bugün üyeliği genişletmek
      yalnız sahibe açıktır (`internal/adminauth/membership.go:228-229`; `internal/handler/dashboard.go:309-316`, *"both
      WIDEN"*). Merkez yönetici başkasını `all`'a yükseltemez ve kapsam ekleyemez. Yazmanın yüklemi aktörün
      `resolve_admin_owners_by_tenant` kümesinde olmasıdır (00081; CLAUDE.md §4.5(3)'ün kapalı listesi), `unlinked_at` değil.
    - Sahip, kapsamı kurulmamış yöneticiyi Yöneticiler sayfasında *"kapsam yok — hiçbir şubeyi göremez"* diye görür.
  - `locations` kipinde kapsam satırı kalmazsa kullanıcı **hiçbir şey** görmez. Bu yasal ve fail-closed bir durumdur. Son satırın
    silinmesi yetki yükseltmez, çünkü kip `locations` kalır; ayrı bir "son satır" tetikleyicisi gerekmez.
  - **Kapsam okunamazsa 503 döner.** Okuma hatası asla rolden `all`'a düşmez (fail-closed).
  - Kapsamın lokasyon FK'si `ON DELETE RESTRICT`'tir. Bir şubenin silinmesi şube yöneticisini sessizce merkez yapamaz.
  - Plan M17-03 yükseltme yollarını ölçer: son satır, şube silme, canlanma.
- **Merkez.** "Merkez" = sahip + kipi `all` olan yönetici.
- **Punch yazmalarında kapsam anahtarı — tek kural.** Bir punch'a dokunan yazma için iki koşul birlikte gerekir:
  1. çalışanın punch'ın iş günü haftasının Pazartesi'sindeki **birim ataması** kapsamdadır;
  2. punch'ın **lokasyonu** kapsamdadır.

  Bu yazmalar: manuel kayıt, iptal, `flag` kararı, talep reddi (şube talebi onaylamaz). Manuel kayıtta seçilebilen lokasyonlar
  da kapsamla sınırlıdır.
  Eş mekân satırı (`location_id` NULL) kapsamlı yöneticinin hiçbir lokasyonunda değildir, bu yüzden yalnız merkez dokunabilir.
- **Yalnız merkezin yazmaları.** Şube yöneticisi ✗, sahip ve merkez ✓:
  - mekân kanıtı (statik IP aralıkları, GPS ve yarıçap, Wi-Fi);
  - plaket işlemleri (montaj, değiştirme, sökme, kayıp ya da emekli);
  - canlı QR ekranı ekleme ve kaldırma;
  - iş günü kademesinin her düzeyi (`locations`, `departments`, `employees.day_cutoff`) ve iş günü geçmişi ile istisnası;
  - çalışanın taşınması (birim değişikliği), düzenlenmesi, arşivlenmesi (deaktivasyon) ve arşivden çıkarılması.

  Gerekçeler:
  - Mekân kanıtını yazabilen bir yönetici ev IP'sini ekleyip §5 satır 6'da `ok` üretebilir. Bugün `saveVenue`'da rol kapısı
    yoktur (`internal/handler/locationactions.go:109`); ADR 0037 §8 bunu ayrı karara bırakmıştı.
  - Gün başlangıcı belgede de merkezindir (HR-REF §4.6 *"HR settings editors (head office)"*).
  - Belgenin şube uygulamasında düzenleme ve arşiv yoktur (HR-REF §1.3.5'in tablosu, §1.4).
- **Kanal ayrımı.** Matriste dokunuş `flag`'inin kararı ile manuel `flag`'in kararı ayrı eylemlerdir. Ayrım SQL'de taşınır: kuyruk
  sorgusu ve karar ifadesi kanalı ayırır (plan M17-50).
- **Talep kararı — şube onaylayamaz (kullanıcı kararı 2026-12-09, açık konu 17 → (a)).** Şube kapsamlı yönetici kendi
  şubesindeki talebi yalnız **reddeder** (ret kesindir) ya da merkeze **bırakır**. Onayı yalnız sahip ve merkez (`all`) verir;
  onayın yazdığı manuel satır bugünkü gibi `ok` doğar.
  - Çalışanın ekranı değişmez: uygulama *"Approved at …"* (`internal/domain/claim/open.go:36-41`, `:128-131`), tarayıcının
    Saatlerim'i *"Your missing-time request was approved"* (`internal/handler/myhours.go:71-75`) der. Bu metin artık yalnız
    sayılabilir kümeye giren bir satır için çizilir (satır sonradan iptal edilebilir, Ç3). ADR 0050'ye ve CLAUDE.md §9'a
    dokunulmaz.
  - *"Merkeze bırakmak"* yeni bir veri durumu gerektirmezse talep merkezin kuyruğunda bekler. Görünür bir *"iletildi"* işareti
    gerekirse onu plan M17-50 tasarlar; şema değişikliği gerekiyorsa kart onu adlandırır ve önce kullanıcıya sorar.
- **Group sekmesi şube kapsamlı yöneticiye çizilmez** (kullanıcı kararı 2026-12-09). Sahip ve merkez yönetici sekmeyi GRP-1'deki
  gibi görür. CLAUDE.md §9 GRP-1 cümlesi plan M17-04'te bu kararla, kullanıcının onayladığı metinle güncellenir (§5.2).
- **İzin matrisi kapalı ve sabittir.** Matris kodda durur: rol × kapsam × eylem. Kişi başına ek yetki verilmez. Gerekçe
  HR-REF §4.7/14'ün dersidir: ek yetkiler varsa, rolü daraltmak için onları tek tek geri almak gerekir.
- **Süzgeç sorgudadır.** Kapsam süzgeci sorgunun içinde ve satır sınırından önce uygulanır (HR-REF §3.3.7, §3.4/12).
- **Sıra.** Bu bir ön koşul fazıdır (plan Faz A).
- **Tenant'a göre değişmez.** Yetkiler M17'de işletmeye göre ayarlanmaz. Ayarlanabilir yetki istenirse bu ayrı bir karardır
  (`internal/policy`).

**Ç2 — Manuel punch onayı: şube ekler, merkez onaylar.** Kaynak: HR-REF §4.2.2, §4.2.3.

- Tappa'da ADR 0037'nin kalıbıyla kurulur:
  - Onay yetkisi olmayanın yazdığı manuel satır `verdict='flag'` doğar ve karar `transaction_reviews`'a gider. Bugünkü
    tetikleyici `flag` satırına karar kabul ettiği için ek bir şey gerekmez (`00005:347`).
  - Onay yetkisi olanın satırı bugünkü gibi `ok` doğar.
- ADR 0037'nin öz-karar kuralı ikisinin de üstündedir: bağlı yöneticinin kendi işletmesindeki kendi kaydı `flag` doğar (ADR 0037
  §9 soru 2 (a), aynen). Eş mekânda bağlı yönetici kendi kaydını **hiç giremez** (kullanıcı kararı 2026-12-09, açık konu 16 →
  (a); aşağıda).
- **İsteğe bağlı beklemeye gönderme** (PAGES §B.14/5). Onay yetkisi olan kişi *"beklemeye gönder"*i seçebilir; satır `flag` doğar.
  Eş mekânda bu seçenek yoktur (*türetme — bu Ç2 ve tabandaki açık konu 16 bağı*; kullanıcıya ayrıca sorulmadı). Bekleyen bir
  holding manuel satırının kararı sahaya yansırdı (aşağıda); açık konu 16'nın (a) cevabı holding'e hiçbir şey sızmamasını seçti.
- **Pozitif `ok` kuralı.** `ok` ⇔ hepsi birlikte:
  - `entered_by` aktif bir yönetici satırına çözülür;
  - yazan sahiptir ya da kipi `all`'dır;
  - öz-kayıt değildir (eş mekânda öz-kayıt zaten reddedilir);
  - beklemeye gönderilmemiştir.

  `entered_by` çözülmezse yazma reddedilir.
- **Dört göz.** Manuel `flag`'e onu yazan karar veremez (`entered_by ≠ reviewer`). Kural iki katmanda zorlanır: alan ve
  tetikleyici.
  - **Tek, dar bir istisna — kullanıcı kararı 2026-12-09.** Kullanıcıya sorulan durum: kişi yöneticiyken manuel kayıt girdi,
    sonra işletmenin tek onaylayıcısı kaldı. İstisna **yalnız** bu durumdadır:
    - karar veren sahiptir ve kaydı kendisi yazmıştır;
    - karar anında kayda karar verebilecek **başka uygun onaylayıcı yoktur**. Uygun onaylayıcı, yazandan başka bir aktif sahip
      ya da kipi `all` olan aktif bir yöneticidir.

    Bu durumda sahip kendi yazdığı manuel `flag`'e karar verebilir. Audit `detail`'i bu olguyu kendi damgasıyla taşır:
    `self_reviewed_own_entry: true`. Bu, ADR 0037'nin *"kendi kaydına karar"* damgası `self_decided`'dan ayrı bir damgadır.
    **Başka uygun onaylayıcı varsa dört göz kuralı aynen geçerlidir**; sahip de kendi yazdığına karar veremez.
  - Gerekçe: yasak, tek onaylayıcının yazdığı satırı sonsuza dek kararsız bırakırdı; §4.6'nın lafzı korunur ama işlevi
    bozulur. Başka onaylayıcı varken bu gerekçe yoktur.
  - Uygun onaylayıcı kümesi `tappa_app`'in okuyabildiği sütunlardan ve `resolve_admin_owners_by_tenant`'tan kurulur;
    `unlinked_at` okunmaz (ADR 0031 R16). Plan M17-50 kuralı ve DB kemerini yazar.
  - Gerekçe ADR 0037 §2'nin sahip muafiyetiyle aynıdır; damga ayrıdır (`self_reviewed_own_entry`, `self_decided` değil). Tek
    sahipte damga kendi kendini etiketler; ADR 0037 §2 bunu adlandırılmış bir zayıflık olarak kabul etmişti.
- **Holding manuel satırı.**
  - **Kesin olan:** şube yöneticisi (kip `locations`) eş mekânda manuel kayıt yazamaz; yalnız sahip ve merkez yazar. Bu ADR
    0037 ile çelişmez. Sahip ve merkezin satırı bugünkü gibi `ok` doğar.
  - **Bağlı merkez yöneticinin eş mekândaki kendi kaydı — kullanıcı kararı 2026-12-09 (açık konu 16 → (a)): giremez.** Bu kaydı
    sahip ya da başka bir merkez yöneticisi girer. Kural yalnız bağlı **merkez yöneticisi** içindir (kullanıcının sorusu onu
    sordu); bağlı sahibin kendi eş mekân kaydı ADR 0037 §4 gereği `ok` + `self_decided` doğar ve bekleyen satır doğurmaz.
    - Gerekçe: holding izdüşümü manuel satırı `employer_manual` yazar (`00112:355`), eş satıra verilen karar ise `site_punches`'a
      `approved`/`rejected` olarak gider (`00112:404-408`). Bekleyen bir holding manuel satırının kararı sahaya yansırdı. (a)'da
      holding'e hiçbir şey sızmaz ve ADR 0027'ye dokunulmaz.
    - Bu, ADR 0037 §9 soru 2 (a)'nın holding alt kümesinde **kullanıcı onaylı, daha sıkı bir sapmadır**: ADR 0037 bu kaydın
      `flag` doğmasını isterdi (§10'da T148-3'ün `InsertManualSiteTransaction`'ı bir `flag` yazıcısıdır, kabul kriteri 1). ADR
      0037'ye tarihli not düşüldü.
    - İki katmanda zorlanır: alan kapısı ve manuel tetikleyici (plan M17-49, M17-50).
    - Elenen seçenekler: (b) `flag` + `holding_feed`'in karar dalı manuel kanalı atlar (ADR 0027 değişikliği); (c) `flag` + saha
      işverenin kararını görür.
    - Bedel: tek yöneticili bir işletmede o kişinin eş mekân saati sahibe kalır (§5.5).
- Bekleyen manuel satır listelenir ama sayılmaz. Bu, Tappa'nın mevcut `Awaiting` kavramıdır.
- Manuel satırın lokasyonu bugün çalışanın profil şubesidir (`transactions.sql:596`). Çapraz alan genişletmesi (K1) anlam
  taşısın diye seçilebilir olur (PAGES §B.9), ama yalnız kapsam içindeki lokasyonlar arasından (Ç1).
- **Sıra.**
  - ADR 0037'nin bağı ve engeli (T148-1…4) ile bu yazıcı Faz A'da, şube yöneticisinin doğduğu karttan (plan M17-04) önce gelir.
    Böylece onay yetkisi olmayan bir yönetici hiçbir an `ok` yazamaz (plan M17-49…M17-51).
  - Tetikleyici (M17-49) ile `flag` yazıcısı (M17-50) **aynı sevkte** çıkar. Tek başına tetikleyici bağlı yöneticinin kendi
    işletmesindeki öz-kaydını da reddederdi; orada kural `flag`'dir, bu da bir sapma olurdu.

**Ç3 — Punch silme bir iptal kaydıdır.** Kaynak: HR-REF §4.1.1, §4.2.3, §4.4.4.

- **Davranış belgedeki gibidir.**
  - Gerekçe zorunludur ve iptal saate sayılmaz. Kilitli haftada reddedilir. Toplu iptal kısmi başarılıdır.
  - İptal edilmiş punch, belgedeki silinmiş punch gibi gün modalının punch listesinde **görünmez**. Punch'ın geçmiş ve audit
    görünümünde görünür (HR-REF §4.2.2: silinmiş satır sayılmaz).
  - Kayıt `transactions`'ta durur, yani silinmez (§4.3).
- **Depolama `transactions`'a dokunmaz** (CLAUDE.md §4.3). İptal append-only bir tabloya yazılır (`transaction_voids` benzeri):
  kayıt başına tek satır, gerekçe, kim, ne zaman, ayrıca `audit_log`.
- **Öz-karar (ADR 0037).** Bağlı yönetici kendi kaydını iptal edemez. Aynı kural kişi düzeyindeki iş günü geçmişi ve istisnası
  yazmalarına da (K2) uygulanır: bağlı yönetici kendi satırına yazamaz. İki katmanda zorlanır (ADR 0037 §4'ün *"alan kapısı ve
  tetikleyici"* deseni): iptal tablosunda ve iş günü tablolarında birer tetikleyici bağlı yöneticinin öz-yazmasını reddeder.
- **Holding satırı (`site_*` dolu) M17'de iptal edilemez** (*kullanıcı onaylı (2026-12-09)*). İptal
  tetikleyicisi `site_tenant_id IS NOT NULL` olan satırı reddeder.
  - `site_punches` append-only'dir ve tek yazarı `holding_feed` tetikleyicisidir (`00112`). İptal o izdüşüme yansımaz.
  - İptal edilebilseydi işveren ve saha aynı punch için farklı saat görürdü.
  - Holding satırını iptal edilebilir kılmak ADR 0027 değişikliği ve kullanıcı onayı ister. M17 bunu açmaz; düzeltme manuel
    kayıtla yapılır.
- **İptal saati artırabilir — adlandırılmış bedel.** Parity'de bir punch'ı düşürmek sonraki punch'ların rolünü değiştirir.
  Örnekler:

  | Punch'lar | İptal | Önce | Sonra |
  |---|---|---|---|
  | 08:00 / 12:00 / 12:30 / 17:00 | 12:00 ve 12:30 | 510 dk | 540 dk |
  | 08:00 / 12:00 / 13:00 | 12:00 | 4 sa (+ açık çift) | 5 sa |

  Belge iptali şube kullanıcısına anında verir (HR-REF §4.6; PAGES §B.8.7). Bu kullanıcı kararının kapsamındadır ve
  **değiştirilmez**. Dört göz gerekçesiyle bir alternatif açık soru olarak duruyor (açık konu 14): şube yöneticisinin iptali
  bekleyen bir öneri olsun, merkez onaylasın.
- **Geri alma yok.** İptal M17'de geri alınamaz (ADR 0009 deseni). Gerekirse ayrı bir karar konusudur.

**Ç4 — İzin tek modeldir.** Kaynak: HR-REF §3.0, §3.4/1. Uyarlanan sayfalar: PAGES §A.7.1, §B.8.4.

- Roster'daki izin etiketi, aynı izin kaydının **planlı** durumudur.
- Planlı ve bekleyen kayıt saate kredi vermez; yalnız onaylı kayıt verir (HR-REF §3.2.7, §3.4/9, §4.4.2).
- Belge iki ayrı 14 günlük sayaç tanımlar (planlama ve gerçek). Tek modelde bunlar tek sayaca iner ve iki sayfanın rozeti aynı
  sayıyı gösterir. Uyarlama plan M17-23'tedir.
- Eski yasal saat defteri yapılmaz (§3).

**Ç5 — Hafta kilidi, anlık görüntü ve kilit öncesi liste.** Kaynak: HR-REF §4.1.4, §4.4.4, §4.7/13 · PAGES §B.6, §B.14/1–2.

- **Kilit.** Birim × ISO hafta başına elle konur.
- **Anlık görüntü.** Kilit anında birimin rakamları bir görüntüye yazılır; grid ve dışa aktarım kilit açılana kadar onu okur.
  Yeniden kilitlemek yeniden dondurur.
- **Kilit öncesi liste zorunludur:** bekleyen onaylar, olağandışı günler, inceleme uyarıları, punch'ı olmayan ev kadrosu.
- **CLAUDE.md §4.6:** kilitli haftaya gelen dokunuş **yine yazılır**. Kilit yalnız yönetici yazmalarını durdurur: manuel kayıt,
  onay ve ret, iptal, izin işaretleme ve iptali, iş günü geçmişi ve istisnası. Tappa bunlara `flag` ve talep kararlarını da
  ekler. Kilitli haftadaki bekleyen kayıt, kilit açılana kadar kuyrukta bekler.
  - Kilit DB tetikleyicisiyle zorlanırsa, tetikleyici tanımda `WHEN (NEW.channel = 'manual')` taşır. Böylece tap INSERT'i
    tetikleyici fonksiyonuna hiç girmez ve hiçbir kilidi beklemez.
  - Test bunun "geçer"ini değil, "**beklemez**"ini ölçer: kilit tutulurken eşzamanlı bir `nfc`/`qr`/`qr_live` INSERT'i sınırlı
    bir sürede commit eder (plan M17-31).
- **Geç kayıt görünür** (*kullanıcı onaylı (2026-12-09)*). Görüntü ve dışa aktarım, *"kilitten sonra N kayıt geldi"* der.
  - Her hafta kilitlenebilir. Diğer seçenek "yalnız bitmiş hafta kilitlenebilir" idi ve seçilmedi. Bitmiş bir haftaya da geç kayıt düşer:
    çevrimdışı kuyruk 72 saate kadar geriye beyan eder (`sys:occurred-at-bound`), holding dokunuşları ve onaylanan talepler de
    gelir.
  - Yani kilit hiçbir hafta için "artık kayıt gelmez" demek değildir; dürüst olan sayıyı göstermektir.
- **TOCTOU ve phantom.** Append-only bir kilitte ilk kilit bir INSERT'tir. Henüz satır yokken "kilit satırına `FOR SHARE`"
  hiçbir şeyi korumaz (phantom). Bu yüzden kilit bir **satıra değil, birim başına bir advisory kilide** bağlanır:
  - kilit kontrolü yapan her yönetici yazması, etkilediği **her birimin** `(tenant, birim)` anahtarlı advisory kilidini
    **paylaşımlı** alır (`pg_advisory_xact_lock_shared`), kontrolü ve yazmayı aynı işlemde yapar;
  - bir haftayı kilitleyen ya da açan işlem aynı anahtarı **özel** alır.

  Birim başına anahtar, K2'nin açık uçlu erimini de çözer. Bir iş günü geçmişi yazması bütün gelecek haftaları etkileyebilir;
  bu yazma, erim boyunca kişinin ev birimi olan birimlerin (M17-08'in atama geçmişi) hepsinin kilidini paylaşımlı alır. Kilitler
  deadlock olmasın diye birim kimliği sırasıyla alınır. Erimdeki kilitli haftaları tek sorguda arar. Hafta başına bir anahtar
  sonsuz bir erimi kilitleyemezdi.
  - **Kilit sırası:** birim kilidini bekleyen hiçbir işlem, tap'in alacağı **herhangi** bir kilitle çakışan bir kilit tutmaz.
    Bu yüzden kilit kontrolü yapan her yazma birim kilidini işlemin **ilk ifadesi** olarak alır: kişi kilidinden
    (`LockEmployeeForTap`), `tags`, feed sayacı ve holding kapısı kilitlerinden ve `transactions`'ın FK ebeveynlerindeki satır
    kilitlerinden önce. Envanter plan M17-31'dedir. Haftayı kilitleyen işlem bunların hiçbiriyle çakışan bir kilit almaz.
    Böylece tap → kişi kilidi → birim kilidi zinciri oluşmaz ve tap hiçbir birim kilidini beklemez.
    - Bu, manuel kayıt ve talep yolunda M15-05'in *"kişi kilidi ilk ifade"* değişmezinin değişmesidir. Plan M17-31'de
      adlandırılır.
    - DB tetikleyicisi kemeri `pg_try_advisory_xact_lock_shared` ile **beklemeden** reddeder.
  - Bedel: bir birimde kilitleme ve açma, o birimin eşzamanlı yönetici yazmalarını kısa bir süre bekletir.
  - Tap yazmaları bu kilide hiç girmez.

**Ç6 — Ücret tutarı kapsam dışıdır; dönemli ödeme tipi tutarsız tutulur.** Kaynak: HR-REF giriş, §1.1.2, §1.2.4, §4.1.7.
Fazla mesai uygunluğu (aylık + tam zamanlı + haftalık kontrat saati > 0) dönemin ödeme tipinden okunur.

**Ç7 — Belgenin kendi önerileri.** Belge bunları açık bırakmaz, öneri olarak verir; hepsine uyulur:

- Bir izin gününün değeri `kontrat saati / 6`'dır; bölen işletme ayarıdır (HR-REF §3.2.6, §3.4/7).
- *(Yıllık hakkın oranlanması burada değil, açık konu 15'tedir: belge bugünkü davranışı anlatır (§3.2.1, oranlama yok) ama
  §3.4/13 açıkça karar verilmesini ister.)*
- Plan kilidi tamamen zamana bağlıdır ve istisnasızdır (§2.5).
- Work Hours sıralamasında eşitlik ad ile bozulur (PAGES §B.14/7).
- Malta değerleri **işletme ayarı + ön ayar**dır: 14 gün, hastalıkta 15+36 gün, doğumda 98 gün, haftalık izin üst sınırı 2,
  6 günlük hafta, resmi tatiller (HR-REF *Defaults vs mechanisms*).
- Bunlar **parametredir, politika değildir**. `internal/policy`'den geçmezler; emsal ADR 0032'nin *"Yönü politika yapmak"*
  reddidir.

---

## 3. Uygulanmayanlar

| Konu | Kaynak | Gerekçe |
|---|---|---|
| Cihaz ingest dedup'ı (dış punch kimliği, ±60 sn doğal anahtar) | HR-REF §4.2.1, §4.7/6 · PAGES §D.2 ND-01…05 | Tappa kendi kaynağıdır ve tek yazıcısı tap yoludur. Aynı dokunuşun iki kez gelmesini kişi başına 60 sn debounce (sunucu zamanı, ADR 0006) ve atomik `ctr` (§4.4) keser. |
| Karantina (çözülemeyen punch) | §4.1.6, §4.2.1 | Dış ingest yok. Çözülemeyen bir dokunuş zaten §5'in reddi ya da `flag`'idir ve kaydı yazılır. |
| Watermark ve geniş tarama | §4.2.1, §4.7/16 | Senkronizasyon yok. |
| DST saat düzeltmesi | §4.2.5, §4.7/17 | Kaydın anını veritabanı yazar (ADR 0038), cihaz saati yoktur. Düzeltme `transactions`'ı yeniden yazardı (§4.3). |
| Cihaz seri numarası, yükleme zamanı | §4.1.1 | Cihaz yok. |
| Punch sağlayıcı bağı, provisioning, *"Retry provisioning"* | §1.1.9, §1.3.1, §1.4, §1.5/9 | Tappa sağlayıcının kendisidir. |
| **Alan devri** (geçmiş satırların alanını yeniden yazan geri doldurma) | §1.1.7, §1.2.7, §4.1.5, §4.2.4 | Geçmiş satırı yeniden yazar; bu §4.3 kırmızı çizgisidir. Tappa'da yer, her girişe monte edilmiş ve SUN kanıtlı plaketten gelir. Tek cihazın iki şubeye hizmet etmesi durumu Tappa'da oluşmaz. |
| `verifyType` ve biyometrik her alan | §4.1.1 | CLAUDE.md §4.1; redline R1. |
| Ücret sütunları, maaşı gösterme akışı (parolayı yeniden gir, 15 dk) | §1.2.4 · PAGES §A.4, §B.5.2, §C.2–C.3 | Ücret kapsam dışıdır (Ç6). |
| Eski yasal saat defteri ve yıl sonu devri | §3.0, §3.1.3, §3.2.2, §3.4/1 | Kaynağın kendisi kopyalanmamasını öneriyor. Tek model kullanılır (Ç4). |
| Doğum günü tebriği gönderimi | §1.1.1 (alanlar) | Gönderim kaynakta tanımlı değil. Alanlar veri olarak tutulur (K6). |
| Ayrı bir *"Planned Hours"* raporu | §2.12/13 | Kaynağın kendi dersi: Shifts grid'i bu ihtiyacı karşılar. |
| Mola punch durumları (break-in / break-out) | §4.1.1 | Tappa'da yalnız `in`/`out` vardır. Mola parity'de sıradan iki punch'tır (§4.3.3). |

---

## 4. Açık konular

Kullanıcı 4, 13, 16 ve 17'yi 2026-12-09'da cevapladı (kapandı). Her açık konunun `docs/plan/open-questions.md`'deki karşılığı
Q60–Q83 aralığındadır; eşleme plan *Açık sorular* tablosundadır.

1. **RMS ↔ Taptime veri sahipliği** (HR-REF §5.2, §5.4 D1–D6). Belge de açık bırakıyor. Faz F'yi bloklar, A–E'yi bloklamaz.
   Faz F başında ayrı bir ADR'ye bağlanır.
2. ~~**PDF kütüphanesi** (K5). Plan M17-18'i bloklar.~~ **Kapandı (kullanıcı kararı 2026-12-20, Q63 (b) ve Q87):** stdlib ile
   elle yazılmış asgari PDF yazıcısı, yeni bağımlılık yok (`internal/pdf`, akışlar `compress/zlib`); gömülü yazı tipi Space
   Grotesk + IBM Plex Mono OFL TTF, lisans metinleriyle (`internal/pdf/fonts`), PDF'e yalnız çizilen gliflerin alt kümesi ve
   ToUnicode ile. M17-18'de uygulandı; M17-36'nın kişi PDF'i aynı yazıcıyı kullanır.
3. **Talep kartının (ADR 0032 Faz C) parity'deki karşılığı.** Kartın çapası bugün yön zincirinden gelir (`ClassifyCheckout`).
   Parity'de "açık" olan, tek sayılı bir iş gününün son punch'ıdır ve bu punch'ın kaydedilen yönü parity rolüyle çelişebilir.
   - **Öneri:** kart yalnız iki durumda çıkar: açık kalan punch'ın kaydedilen yönü parity rolüyle uyuşuyorsa ya da gün tek
     punch'lıysa. Uyuşmazsa gün müdürün inceleme paneline kalır.
   - Kartın ne zaman çıktığı çalışanın sonuç ekranını değiştirir. Bu yüzden CLAUDE.md §9 gereği kullanıcıya sorulur.
   - Plan M17-33'ü ve parity yayınını (M17-37) bloklar.
4. ~~**Kademe değişikliğinin geçmişi yeniden kovalaması.**~~ **Kapandı — kullanıcı kararı 2026-12-09:** kademe tarihlidir;
   işletme, şube ve departman değişiklikleri *"bu günden itibaren"* kırılma noktasıdır, geçmiş günler ve kilitli haftalar kaymaz
   (K2). Şema plan M17-28'de.
5. **Şube yöneticisi departmanları görür mü?** Tappa'da departman hep bir şubenin altındadır. Belgede ise şubesiz merkez
   departmanı şube kullanıcısına kapalıdır (HR-REF §1.2.11). **Öneri:** kapsamlı yönetici, şubesinin altındaki departmanları
   görür. Plan M17-04.
6. **Resmi tatil haftalık yükümlülükten düşülsün mü?** (HR-REF §3.2.9 (c), §3.4/14, §4.4.2). Bu bir işletme ayarı olur.
   Varsayılanı sorulur; referansta düşülmüyor. Plan M17-24.
7. **Hastalık içindeki dinlenme günü ve izinli güne sonradan gelen dokunuş** (HR-REF §3.2.3'ün açık politika soruları, §3.4/18).
   Tappa'da dokunuş her durumda yazılır (§4.6) ve izin kaydı kalır. **Öneri:** grid'de punch izni geçer ve gün bir inceleme
   uyarısı taşır. Plan M17-22.
8. **Roster'a göre geç kalma.** Kişinin o günkü planı geç kalma için daha doğru bir kaynaktır. Ama bu CLAUDE.md §5 (*"Geç
   kalma"*) ve ADR 0042 değişikliği demektir ve **karar verilmedi**. M17'de geç kalma kuralı değişmez.
9. **Personelin vardiyasını ve iznini uygulamada görmesi, uygulamadan izin istemesi** (HR-REF §5.2 seçenek B; ADR 0050 K-14).
   M17'nin dışındadır; CLAUDE.md §9 ve ADR 0050'nin kararıdır.
10. **Parity yayın stratejisi** (§6). Anahtarın biçimi plan M17-32 ve M17-37'de öneri olarak duruyor, karar değil.
11. **`/v1` alanlarının parity'deki anlamı.** `/v1/timesheets`'in `openEntries`, `checkInMissing` ve `awaitingMinutes` alanları
    zincir kavramlarıdır (ADR 0046 §3). v1 alan silmez; anlamları parity'de yeniden tanımlanır ve rehbere iki dilde yazılır.
    Plan M17-32.
12. **Çalışan kodunun tekilliği ve otomatik üretimi** (HR-REF §1.2.1, §1.5/9). Bugün `employee_code` yalnız bir etikettir
    (`00037:59-70`). Tekillik kısıtı `/v1` upsert'lerini etkileyebilir. M17-02 ölçer, M17-05 karar verir.
13. ~~**5 dk istisnası ve görüntü eşleştirmesi hangi yönü okur?**~~ **Kapandı — kullanıcı kararı 2026-12-09:** kaydedilen yön
    (`transactions.type`, çalışanın seçimi dahil) okunur (K1). Plan M17-27 bloklu değil.
14. **Şube yöneticisinin iptali için dört göz.** Belge şube kullanıcısına anında iptal verir. Parity'de iptal saati artırabilir
    (Ç3'ün bedeli). Alternatif: şube yöneticisinin iptali bekleyen bir öneri olur, merkez onaylar. Varsayılan belgenin dediğidir;
    soru açıktır. Plan M17-29.
15. **Yıllık hakkın oranlanması** (HR-REF §3.2.1, §3.4/13). Belge bugünkü davranışı anlatır (yıl sonuna göre çözülür, oranlama
    yok), ama §3.4/13 bunun **açıkça kararlaştırılmasını** ve arayüz metninin gerçek kurala uymasını ister. Varsayılan öneri:
    oranlama yok. Plan M17-21.
16. ~~**Bağlı yöneticinin eş mekândaki kendi manuel kaydı.**~~ **Kapandı — kullanıcı kararı 2026-12-09: (a) giremez.** Kaydı
    sahip ya da başka bir merkez yöneticisi girer; holding'e hiçbir şey sızmaz, ADR 0027'ye dokunulmaz. Kendi işletmesinde ADR
    0037 aynen uygulanır (öz manuel giriş `flag`). ADR 0037 §9 soru 2 (a)'nın holding alt kümesinde kullanıcı onaylı, daha sıkı
    bir sapmadır; ADR 0037'ye tarihli not düşüldü (Ç2). Elenen: (b) `holding_feed`'in karar dalı manuel kanalı atlar (ADR 0027
    değişikliği); (c) saha işverenin kararını görür.
17. ~~**Şube yöneticisinin onayladığı talep, uygulamada "Approved".**~~ **Kapandı — kullanıcı kararı 2026-12-09: (a) şube
    onaylayamaz.** Şube kapsamlı yönetici talebi yalnız reddeder (ret kesin) ya da merkeze bırakır; onayı yalnız sahip ve merkez
    (`all`) verir. Çalışanın ekranı değişmez (`internal/domain/claim/open.go:36-41`, `:128-131`; `internal/handler/myhours.go:71-75`);
    ADR 0050'ye ve CLAUDE.md §9'a dokunulmaz (Ç1). Elenen: (b) ara durum ekranı (*"sent to head office"*); (c) *"Approved"* deyip
    saati merkeze kadar saymamak.

---

## 5. Sonuçlar ve etkiler

### 5.1 Kırmızı çizgiler (CLAUDE.md §4) — hiçbiri değişmiyor

| Çizgi | Etki ve neden değişmediği |
|---|---|
| **§4.1 biyometri** | Biyometrik alan yok; `verifyType` alınmaz. İK yüzeyleri biyometri okumaz. |
| **§4.2 GPS** | İK hiçbir konum okumaz. "Elsewhere" dokunulan plaketin lokasyonundan gelir, GPS'ten değil. Roster ve izin konumla ilgilenmez. |
| **§4.3 değişmezlik** | `transactions` yine yalnız INSERT alır. Parity bir okumadır. İptal ayrı bir append-only tablodur. Manuel onay `transaction_reviews`'a yazılan bir karar satırıdır. Kilit görüntüsü ayrı bir tablodadır. `business_day_start` değişmez, yalnız artık kova olarak okunmaz. Dışa bakan izdüşümlerin (`punch_events`, `site_punches`) tetikleyicilerine ve yazarlarına dokunulmaz. Holding izdüşümü iki noktada korunur. (1) Holding satırı (`site_*` dolu) M17'de iptal edilemez (Ç3), çünkü iptal `site_punches`'a yansımazdı. (2) Bekleyen bir holding manuel satırının kararı sahaya yansır (`00112:404-408`). Bu yüzden şube yöneticisi holding manuel satırı yazmaz, sahip ve merkezin satırı `ok` doğar. Bağlı merkez yöneticinin kendi holding manuel kaydı yazılamaz (kullanıcı kararı 2026-12-09, açık konu 16 → (a)) ve holding'de beklemeye gönderme yoktur (türetme — Ç2 ve tabandaki açık konu 16 bağı); böylece bekleyen bir holding manuel satırı doğmaz. İptal ve manuel onaylar `punch_events`'e yansımaz (K-6, Faz F). **Neden değişmediği:** belge satırın üstünde dört şey yapar: silme, onay durumu, alan devri, saat düzeltmesi. İlk ikisinin davranışı ayrı bir append-only kayıtla birebir kurulur. Son ikisi Tappa'da gereksizdir ve reddedildi (§3). |
| **§4.4 atomik `ctr`** | Dokunulmaz. |
| **§4.5 tenant izolasyonu** | Her yeni tablo §6'nın beşlisiyle doğar. Yeni tenant kapsamsız tablo yok. Yeni `op_*`, `holding_*`, `identity_*` ya da definer yok. Yönetici kapsamı yetkiyi yalnız **daraltır**. Holding eş mekânının adı (elsewhere kutusu) yalnız ADR 0027 §2'nin kapalı listesindeki mevcut okuyucularla çizilir (ör. `holding_site_locations`); yeni bir okuyucu gerekirse bu ADR yetmez, ADR 0027 değişikliği ve kullanıcı onayı gerekir. Yönetici kapsamı `admin_users` satırına (üyeliğe) bağlanır, kimlik tablolarına değil; bu yüzden ADR 0031'in matrisleri değişmez (plan M17-03 ölçer: `admin_users`'a eklenen kip sütunu kimlik tanımcısına verilmez). Kapsam kipi açıktır; satırın yokluğu yetki vermez. Göçten sonraki yeni yönetici `locations` kipinde ve kapsamsız doğar; kapsam okunamazsa 503 döner (Ç1). Kişisel veri tablosu üretimin BYPASSRLS insan erişimi rollerinden (`tappa_readonly`, `tappa_readwrite` — ADR 0048, bu dalda **doğrulanamadı**) ADR 0051'in `DO` bloğu deseniyle geri alınır (plan M17-05). |
| **§4.6 kayıt kaybolmaz** | Kilitli haftaya gelen dokunuş yazılır; kilit tetikleyicisi tap kanallarını hiç durdurmaz (Ç5). 5 dk süzgeci **hesaptan** düşürür, kaydı değil: punch listede ve ham sayaçta kalır. İptal edilen punch da `transactions`'ta kalır ve geçmiş/audit görünümünde görünür (Ç3). Onay yetkisi olmayanın manuel satırı `flag` yazılır ve kuyrukta bekler. Parity'nin açık çifti 0 dk'dır ve görünür kalır. *"Sessiz onay"* yasağı dokunuş kayıtlarını korur. Yöneticinin bilerek girdiği izin ya da onay yetkisi olanın manuel kaydı ise bir yönetici beyanıdır ve sessiz onay değildir. ADR 0037'nin öz-karar kuralı burada da geçerlidir. |
| **§4.7 sırlar** | Dokunulmaz. Kişisel veri log yasağı CLAUDE.md §7'ye eklenir. |

### 5.2 CLAUDE.md değişiklikleri — her biri onu uygulayan kodla aynı commit'te

| Paragraf | Değişiklik | Kart |
|---|---|---|
| §5 *"Yön (in/out)"*, son cümle (`CLAUDE.md:382-384`) | Rapor zinciri yerine parity + iş günü okuması gelir. Yön eşleştirmeyi belirlemez. Kaydedilen yön yalnız 5 dk süzgecinin out→in istisnasında ve gün modalının görüntü eşleştirmesinde okunur, ayrıca iki inceleme uyarısını üretir (K1; kullanıcı onaylı, 2026-12-09). Varlık okuyucuları (Pass'in *on the floor*'u, uygulamanın içeride durumu) yönle kalır ve adlandırılır | M17-32 |
| §5 *"İş günü takvim günü DEĞİLDİR"* (`:363-371`) | geçmiş + istisna; okuma anında çözüm; kademe = kişinin varsayılanı ve tarihlidir (işletme, şube, departman değişikliği *"bu günden itibaren"*; kullanıcı kararı 2026-12-09) | M17-28 (dokunuş anı) · M17-32 (okuma) |
| §5 *"Unutulan çıkış"* / *"Unutulan giriş"* (`:392-409`) | açık kayıt = parity'nin açık çifti; altı sınıf saat hesabında kullanılmaz; talep kartının koşulu (açık konu 3) | M17-32 · M17-33 |
| §5 *"Manuel kayıt"* (`:452`) | onay yetkisi olmayanın satırı ya da beklemeye gönderilen satır `flag`; bağlı yöneticinin kendi elle girişi `flag` (ADR 0037); manuel `flag`'e yazanı karar veremez; başka uygun onaylayıcı yokken yalnız sahip `self_reviewed_own_entry` damgasıyla verebilir (kullanıcı kararı 2026-12-09); şube yöneticisi holding manuel kaydı yazmaz; bağlı merkez yöneticisi eş mekânda kendi kaydını giremez (kullanıcı kararı 2026-12-09). Bu cümle ADR 0037 §7 ve §10 T148-6 gereği **kullanıcının onayladığı metindir**: karar 2026-12-09'da verildi, cümleyi M17-50 önerir ve onaysız yazılmaz | M17-50 |
| §5 *"Manuel kayıt"* — iptal | iptal tablosu; iptal edilen punch gün listesinde görünmez, geçmişte görünür; bağlı yönetici kendi kaydını iptal edemez | M17-29 |
| §5 *"Geç kalma"* | **değişmez** (açık konu 8) | — |
| §7 *"Asla loglanmaz"* (`:532`) | kişisel veri alanları eklenir | M17-05 |
| §9 *"paletin dışına çıkma"* (`:578`) | İK rozetleri için sayılı istisna | M17-16 |
| §9 *"Panelin 'Group' sekmesi"* (GRP-1, `:602`; *"(owner ve manager)"*, kullanıcı kararı 2026-10-19) | sekme şube kapsamlı yöneticiye **çizilmez**; sahip ve merkez yönetici GRP-1'deki gibi görür (kullanıcı kararı 2026-12-09). Cümleyi M17-04 önerir; yazılan metin **kullanıcının onayladığı metindir**, onaysız yazılmaz | M17-04 |
| §3 dizin haritası | yeni paketler doğdukça eklenir | ilgili kart |
| §1 stack | yalnız PDF için bir bağımlılık seçilirse | M17-18 |
| §6 | tenant kapsamsız tablo listesi değişmez (doğrulanır) | M17-11 |

### 5.3 Etkilenen ADR'ler

- **ADR 0009:** iptal ve izin kararları onun deseniyle geri alınamaz.
- **ADR 0026:** arşivden çıkarılan kişi `invited`'a döner ve ADR 0026'nın aktivasyon akışıyla (onay bağı + ilk gerçek NFC, canlı QR
  ya da müdür onayı) yeniden etkinleşir. Akış değişmez. Eski onay bağları ve açık istekler arşivden çıkarmada iptal edilir (K3).
  Not M17-07'de yazılır.
- **ADR 0010:**
  - §2 değişir (K3); §1 aynen kalır.
  - K3'ün alt kararı not olarak eklenir.
  - K-25 Faz F'ye kadar aynen kalır.
  - Not M17-07'de yazılır.
- **ADR 0011:** parity ve iptal birlikte bu sınırı aşar: yanlış punch iptal edilir, doğrusu manuel eklenir. *"Düzeltme yalnız
  kısaltır"* sınırı parity'ye geçen işletmede geçerliliğini yitirir. Not M17-32'de yazılır.
- **ADR 0025:** yeni İK yazmaları, askıya alınmış işletmede reddedilen ana gruptadır. İstisna listesi genişlemez; bir kart
  genişletmek isterse kullanıcıya sorar.
- **ADR 0027:**
  - Holding satırı M17'de iptal edilemez (Ç3; kullanıcı onaylı, 2026-12-09).
  - **Değişmez.** Bağlı merkez yöneticisi eş mekânda kendi manuel kaydını giremez (kullanıcı kararı 2026-12-09, açık konu 16 →
    (a)). Holding'de beklemeye gönderme yoktur (türetme — Ç2 ve tabandaki açık konu 16 bağı). Bekleyen bir holding manuel
    satırı doğmaz, `holding_feed`'e dokunulmaz.
  - İK tenant içidir. Holding dokunuşu işverenin satırıdır (`site_*` sütunları), Work Hours'ta işverenin kişisi olarak okunur.
  - Eş mekân elsewhere'de yalnız mevcut okuyucularla çizilir (§5.1).
  - Kilit ve birim işverenindir.
- **ADR 0028:** K-6 (manuel kayıtlar akışa girmez) Faz F'ye kadar aynen kalır. Bu sürede iptal ve onaylar `/v1/punches`
  akışına yansımaz ve dış sistem (KF-RMS) onları göremez. HR-REF §5.3/2 Faz F'de ele alınır.
- **ADR 0031:** değişmez; kapsam üyelik satırındadır.
- **ADR 0032:**

  | Bölüm | Etki |
  |---|---|
  | §A.1 (yön kuralı) | dokunuş için aynen, K2'nin çözücüsüyle |
  | §A.2 | kademe = kişinin varsayılanı; kademe düzeyleri tarihli geçmiş taşır (kullanıcı kararı 2026-12-09) |
  | §A.5 | saat hesabındaki donma düşer; sütun yazılmaya devam eder |
  | §A.6 | altı sınıf saat hesabında düşer. Dokunuş anının yön çözümü (`resolveDirection`) `ClassifyCheckout`'u kullanmaya devam eder (`internal/domain/tap/decide.go:795`) |
  | §A.7 | ayar ekranı kalır; geçmiş ve istisna eklenir |
  | §A.8 | anahtar kalıcı olarak açık sayılır |
  | Faz B | aynen; `direction_source='employee'` bir inceleme uyarısı olur |
  | Faz C | çapa açık konu 3'e bağlı |

  Notlar M17-28, M17-32 ve M17-33'te yazılır.
- **ADR 0037:**
  - Kalıp manuel onaya ve izin kararına genişler.
  - T148-1…T148-4 henüz yazılmadı: `employees.admin_user_id` bağı ve manuel `flag` yazıcıları yok, `employees`'te
    `admin_user_id` sütunu da yok.
  - Bunlar M17 **Faz A'ya** alındı: M17-49 (bağ, tetikleyiciler, guardrail — T148-1/2), M17-50 (manuel `flag` yazıcıları ve
    kanal ayrımı — T148-3 + Ç2), M17-51 (bağ ekranı ve ADR 0037 kapanışı — T148-4/6). Üçü de şube yöneticisinin doğduğu
    M17-04'ten önce gelir.
  - Kalıbın M17'deki genişlemesi ADR 0037'ye tarihli bir not olarak yazılır. Notu M17-51 yazar. Not şunları listeler:
    1. manuel onay;
    2. kanal ayrımı ve dört göz (sahibin `self_reviewed_own_entry` istisnası yalnız başka uygun onaylayıcı yokken — kullanıcı
       kararı, 2026-12-09);
    3. talep kararı (şube kapsamlı yönetici talebi onaylamaz, yalnız reddeder ya da merkeze bırakır — kullanıcı kararı 2026-12-09);
    4. iptal;
    5. kişi düzeyinde iş günü yazması;
    6. izin kararı;
    7. bağlı yöneticinin kendi kart alanlarını yazamaması: `fixed_hours`, `standard_hours_per_day` (kullanıcı kararı 2026-12-12),
       ödeme tipi dönemleri, istihdam tipi, kayıt durumu, `hire_date`, `termination_date`, `employees.day_cutoff`. Bunlar fazla
       mesaiyi, uygunluğu, izin gününün değerini ya da geçmişin yeniden kovalanmasını değiştirir.
  - **Açık konu 16 ve 17 cevaplandı (kullanıcı kararı 2026-12-09).** ADR 0037 §10 M17-49…M17-51'e uygulanır. Eş mekândaki öz
    kayıt girilemez (açık konu 16 → (a)); bu, ADR 0037 §9 soru 2 (a)'nın holding alt kümesinde kullanıcı onaylı, daha sıkı bir
    sapmadır. ADR 0037'nin sonuna tarihli not düşüldü (2026-12-09); kalıbın genişlemesini anlatan not yine M17-51'indir.
  - ADR 0037'nin §10'daki kabul kriterlerinin kartlara eşlenmesi plan M17-49…M17-51'dedir.
- **ADR 0042:** geç kalma ve donmuş vardiya aynen kalır. Roster'ın planlı vardiyası ayrı bir okumadır (Work Hours'un
  *Planned Hours*'u) ve geç kalmayı beslemez (açık konu 8).
- **ADR 0045:** uygulamanın Saatlerim'i (`OwnHours`) tek hesap yolunun bir okuyucusudur ve parity geçişinde değişir. Not
  M17-32'de yazılır.
- **ADR 0048** (bu dalda yok, **doğrulanamadı**; `state.md` `origin/ops/tappa-scoped-access`'i anar): BYPASSRLS insan
  erişimi rolleri yeni kişisel veri tablosuna erişemez (K6; plan M17-05).
- **ADR 0051:**
  - Personel parolası ve parola linkleri (`employee_passwords`, `employee_password_links`), Faz H bu karttan önce gelirse,
    arşivden çıkarmada iptal edilir (K3).
  - Kişisel veri tablosunun BYPASSRLS rollerinden geri alınması bu ADR'nin `DO` bloğu desenini izler (ADR 0051 §2.2'nin
    *"Gizli sütunlu tablolar BYPASSRLS rollerinden geri alınır"* maddesi).
  - İşletme silmesi (M16-61) kişisel veriyi kapsamalıdır.
- **ADR 0046:** uç nokta, sözleşme ve "tek algoritma" ilkesi kalır; algoritma parity olur. Alan anlamları açık konu 11'dedir.
- **ADR 0050 (Önerildi):** K-14'ün *"tarih yok, çünkü roster yok"* gerekçesi roster gelince ortadan kalkar. *"Sıradaki vardiya"*
  ayrı bir §9 ve ADR 0050 kararıdır (açık konu 9); M17 bunu değiştirmez.

### 5.4 Ürün belgeleri

- **`docs/handoff.md` §3:** konumlanma satırı bu ADR ile güncellendi.
- **`docs/plan/roadmap.md`:** orkestratör güncelledi (M17-01, 2026-12-09):
  - M17 satırı eklendi.
  - *"MVP kapsamı dışında"* listesinde *"izin/tatil yönetimi"* ve *"vardiya planlama"* *"(→ M17)"* işaretiyle güncellendi.
  - *"bordro hesabı"* ücret tutarı anlamıyla listede kalır.

### 5.5 Bedeller

- **İptal saati artırabilir** (Ç3): parity'de bir punch'ı düşürmek sonraki rolleri değiştirir. Şube yöneticisine belge gereği
  anında iptal verilir. Dört göz alternatifi açık konu 14'tedir.
- **Geçmiş rakamlar değişir.** Parity'ye geçen bir işletmenin geçmiş haftaları da yeniden okunur ve rakamları değişir. Bu bir
  kez duyurulur; öncesinde gölge ölçümle sayılır (plan M17-37).
- **Kademe tarihlidir** (K2; kullanıcı kararı 2026-12-09). Geçmiş kovalanmaz; bedeli kademe düzeyleri için ek tarihli tablolar
  ve geçişte her düzeye bir başlangıç satırıdır (plan M17-28).
- **Holding'de öz manuel kayıt yok** (açık konu 16 → (a), kullanıcı kararı 2026-12-09). Tek yöneticili bir işletmede o kişinin eş
  mekân saatini sahip girer.
- **Şube talebi onaylayamaz** (açık konu 17 → (a), kullanıcı kararı 2026-12-09). Şube yöneticisi talebi kapatamaz; onay merkezin
  iş yüküne eklenir.
- **Tekil anahtar çakışması varlığı doğrular — kullanıcı kabul etti (2026-12-09).** Şube kapsamlı yönetici kendi şubesine kişi
  eklerken e-posta (K-24) ya da çalışan kodu başka şubedeki bir satırla çakışırsa tek tip cevap (*"bu değer işletmede
  kullanılıyor"*) şubeyi söylemez, ama adresi bilen yöneticiye o kişinin işletmede çalıştığını doğrular. Azaltma: değeri
  taşımayan audit satırı ve aktör başına oran sınırı (plan M17-04).
- **Arşivden çıkarma eski bağları canlandırmaz** (K3, kullanıcı kararı 2026-12-09). Kişi her seferinde yeni bir aktivasyondan
  geçer; API'nin yönettiği satır panelden arşivden çıkarılamaz; API de arşivden çıkarmaz — K-25'e göre yeniden işe alım yeni satır açar.
- **İki algoritma.** Geçiş sırasında kodda iki algoritma birlikte durur. Bütün işletmeler geçince zincir okuyucusu kaldırılır.
- **GDPR yükü artar.** Q13'ün anonimleştirmesi ve işletme silmesi (M16-61) yeni kişisel alanları kapsamalıdır.
- **Kesişen değişiklik.** Panelin her yüzeyi yönetici kapsamını uygulamak zorundadır.
- **Hacim büyük.** Plan 51 kart; ölçek M16'ya yakın.
- **Faz ADR'leri.** Bir faz yeni bir güvenlik sınırı ya da şema kararı getirirse (ör. kapsam ve izin matrisi, kilit görüntüsü,
  Faz F'nin veri sahipliği), o faz kendi ADR'siyle başlar. Numara faz açılırken okunur. *(2026-12-10, orkestratör kararı: Faz A'nın
  ADR'si bu ADR'dir — Ç1 ve en sondaki "M17-03 uygulama notu"; Faz D ve Faz F kendi ADR'lerini açar.)*

---

## 6. Yayın (öneri, karar değil)

- **Anahtar.** Parity'ye geçiş işletme başına tek bir anahtarla olur.
- **Tek fonksiyon.** Anahtarı bütün okuyucular aynı tek fonksiyondan sorar: panel raporu, anomali, CSV, `/v1/timesheets`,
  Saatlerim, Work Hours, Overtime. Böylece bir işletmede eski ve yeni sayılar aynı anda görünmez.
- **Açmadan önce:** gölge ölçüm.
- **Açılış günü:** panel duyurusu ve entegrasyon rehberine not. Rehber notu, dış tüketicilere en az bir bordro dönemi önceden
  verilir.
- **Biçim.** Seçenekler ve öneri plan M17-32'de.

---

## 7. Kullanıcının kararıyla elenen alternatifler

| Alternatif | Neden elendi |
|---|---|
| Zincir kalır, Work Hours zinciri okur | K1 |
| Parity yalnız Work Hours'ta (iki algoritma) | K1; ADR 0046; HR-REF §4.7/10 |
| İş günü kayıtta donar, ayrıca bir yeniden atama kaydı | K2 |
| Arşiv tek yönlü kalır, yeniden işe alım yeni satırdır | K3 |
| Rozetler palet tonları ve desenle çizilir | K4 |
| PDF yerine yazdırma sayfası (print CSS) | K5 |
| Asgari kişisel veri (kimlik ve pasaport numarası tutulmaz) | K6 |
| 5 dk istisnası motorun otomatik yönü D'den okunur | K1 yorumu (2026-12-09) |
| Kademe tek değerdir ve okumada çözülür (geçmişi yeniden kovalar) | K2 (2026-12-09) |
| Arşivden çıkarmada eski bağlar canlanır; API satırı panelden canlanır | K3 alt kararı (2026-12-09) |
| Holding'de bağlı yöneticinin öz kaydı `flag` olur (saha kararı görür ya da `holding_feed` değişir) | açık konu 16 (2026-12-09) |
| Şube onaylar; ekran ara durum gösterir ya da *"Approved"* der | açık konu 17 (2026-12-09) |
| Group sekmesi şubeye süzülür ya da GRP-1 aynen kalır | plan *Açık sorular* #22 (2026-12-09) |

---

## M17-03 uygulama notu (2026-12-10)

**Faz A'nın ADR'si bu ADR'dir** (orkestratör kararı 2026-12-10): kapsam ve izin matrisi kararı Ç1'de kayıtlı ve kullanıcı
onaylıdır; uygulamanın kararları bu nottadır. Faz A'nın sonraki kartları (M17-49, M17-50, M17-51, M17-04 … M17-11) kendi tarihli
notlarını buraya ekler; Faz D ve Faz F kendi ADR'lerini açar (plan *"Migration ve ADR numaraları"* → *"Faz ADR'leri"*).
Uygulama: `db/migrations/00122_scope_managers_to_locations.sql`, `db/queries/adminscopes.sql`, `internal/db/adminscope.go`,
`internal/adminauth/scope.go`, `internal/permission`. Kararın gövdesi değişmedi; uygulamanın keskinleştirdiği yerler, adıyla
(ayrıntı ve testler: plan M17-03'ün kart düzeltmeleri):

1. **Zaman damgası yerine nesil sayacı.** `admin_users.scope_epoch timestamptz` yerine `admin_users.scope_gen bigint NOT NULL
   DEFAULT 0` (`CHECK (scope_gen >= 0)`). Kip tetikleyicisi (`admin_users_scope_mode_follows_role`) nesli canlanmada ve `all` →
   `locations` geçişinde bir artırır, başka hiçbir yazmada değiştirmez. Kapsam satırı yazıldığı andaki nesli `BEFORE INSERT`
   tetikleyicisiyle alır (`admin_user_scopes_take_the_generation`; `admin_user_scopes.scope_gen` `tappa_app`'in INSERT
   yetkisinin dışındadır); tek okuyucu (`ReadAdminScope`) yalnız `s.scope_gen = u.scope_gen` satırlarını sayar; tekillik nesli de
   sayar (`UNIQUE (tenant_id, admin_user_id, location_id, scope_gen)`). Gerekçe: saat geri sıçradığında (NTP) eski satırlar yeni
   bir epoch'un ardına düşüp yeniden sayılabilirdi (fail-open); sayacın geri sıçrayacak saati yoktur. Ayrıca aynı mikrosaniyede
   alınan iki `clock_timestamp()` eşit olabilir ve `created_at >= scope_epoch` kipten önce yazılmış bir satırı sayabilirdi, yani
   sıra testi bulanık kalırdı; sayaçta kipten önce yazılan satır eski nesildedir ve hiç sayılmaz
   (`TestAdminScope_AllToLocationsStartsANewGeneration`). Ç1'deki
   *"`created_at >= scope_epoch`"* bu sayaçla okunur; `created_at` yine yalnız DB varsayılanıdır (`clock_timestamp()`) ama bir
   güvenlik kararının girdisi değildir.
2. **Üç yazma ham SQL'dir; yetkileri kendi yüklemlerindedir.** `SetAdminScopeMode`, `InsertAdminScopeRow` ve
   `DeleteAdminScopeRows` (`internal/db/adminscope.go`) `resolve_admin_owners_by_tenant`'ı kendi ifadelerinde çağırır (aktör
   oturum alabilen bir sahiptir, hedef aktörün kendisi değildir, hedef yöneticidir). sqlc değildirler, çünkü hiçbir sqlc ifadesi
   bir `resolve_*` tanımcısını anamaz (`cmd/tappa` `TestResolverAccess_NoSqlcQueryNamesADefiner`; emsal `db.SignInOwners`).
   Çözümleyici sahiplerin kilidinden **sonra** okunur: `adminauth.Scopes.Set` önce `LockActiveAdminOwners`'ı, sonra hedefin
   `LockAdminMember`'ını alır, sonra yazar. `tappa_app`'in `UPDATE (scope_mode)` ve kapsam tablosundaki INSERT ile DELETE
   yetkisini bu üç ifadeye bağlayan bugün yalnız kapalı liste taramasıdır (`internal/db`
   `TestAdminScope_EveryStatementNamingTheScopeIsListed`). M17-05'in kip/kapsam tetikleyicisi (plan M17-05, orkestratör kararı
   2026-12-10) iki **genişletme** yolunu DB'de de bağlayacaktır: kapsam satırı INSERT'i (aktör sahip kümesinde ve `created_by`
   aktör olmalı) ve satırın son hâlinde `locations` → `all`, rol yükseltmesi dahil (aktör sahip kümesinde olmalı **ve hedefin
   kendisi olmamalı** — kol sahip kümesini ifadeden sonra okur, yoksa yönetici kendini yükseltip geçerdi). Aktör işaretten okunur;
   işaret bir atıftır, kimlik doğrulama değil: işareti kendisi kurabilen bir rol bir sahibin id'sini yazabilir (Q84). Kapsam
   satırı DELETE'i ve `all` → `locations` yalnız daraltır ve tetikleyiciden sonra da yalnız yazmanın yüklemi ve taramayla bağlı
   kalır.
3. **Kapsam okunamazsa 503, asla `all`.** `adminauth.Manager.Verify` kapsamı `TouchAdminSession`'dan hemen sonra aynı tenant
   işleminde okur (`ReadScope`); okuma hatası `ErrScopeUnavailable`'dır. Panel kapısı (`requireLogin`) ve giriş sayfası onu 503
   ve okuma hatası sayfasıyla (`problemPanelUnavailable`) karşılar (`internal/handler/adminlogin.go`); `Resolved.Scope` yalnız
   veritabanının döndürdüğü kapsamı taşır.
4. **ADR 0048'in iki ops rolü kapsamı okuyabilir.** Üretimin BYPASSRLS insan rolleri (`tappa_readonly`, `tappa_readwrite`; ADR
   0051 §1 madde 15) `admin_users`'taki tablo düzeyi SELECT'leri ve her yeni tabloya SELECT veren varsayılan ACL'leriyle iki yeni
   sütunu ve kapsam tablosunu okur. Tablo da iki sütun da kişisel veri taşımaz;
   planın REVOKE kuralı (*"Her kartın miras aldığı kısıtlar"* → *"Kişisel veri"*) yalnız kişisel veri tabloları içindir. 00122'nin
   Up'ındaki son kontrol bu yüzden `tappa_app`'in maddelerini, `PUBLIC`'i ve ürünün dört rolünü (`tappa_resolver`,
   `tappa_identitydefiner`, `tappa_holdingdefiner`, `tappa_feedwriter`) sınar, iki ops rolünü sınamaz
   (`TestAdminScope00122_TheUpRunsBesideTheOpsRoles`, `TestAdminScope00122_TheUpRefusesAProductRoleOrPublicThatReachesTheScope`).
   `scoped-access.sql`'in yeniden koşusunun yazma yetkilerini `tappa_readwrite`'a kopyalayıp kopyalamadığı açık sorudur (Q84).
5. **Down kapsamı düşürmez.** Koşucu süper kullanıcı ya da BYPASSRLS değilse (FORCE RLS altında satırları göremez) en başta
   `42501` ile reddeder (00082'nin bekçisi); herhangi bir kapsam satırı ya da `locations` kipli üyelik varken `55000` ile reddeder.
   İkisinde de hiçbir şey değişmez.
6. **Lokasyon anahtarı `ON DELETE RESTRICT`'tir** (`admin_user_scopes_location_fk`; her nesildeki satır anahtarı tutar). Silme yolu
   (`tenant.Venues.DeleteVenue`) bu anahtarın reddini 500 değil `ErrVenueInManagerScope` ve kendi cümlesiyle gösterir.
7. **Sahipliğe yükselme kapsamı aynı işlemde temizler.** `adminauth.Memberships.Change`'in *Make owner* kolu, hedef yöneticiyse
   rol yazmasından önce `DeleteAdminScopeRows`'u koşar; kip tetikleyicisi rolle birlikte `all` yazar. *"Sahip kapsam taşımaz"* DB'de
   de durur: `CHECK (role <> 'owner' OR scope_mode = 'all')` ve kapsam satırı tetikleyicisinin sahip hedefi reddi
   (`restrict_violation`).
8. **`Scopes.Set` eski nesil satırlarını da temizler.** Her çağrı hedefin bütün kapsam satırlarını — her nesli — siler ve isteneni
   yeniden yazar: canlanma nesli ilerletir ama eski satırlar lokasyonun anahtarını tutmaya devam ederdi. Görünen kapsam aynıysa ve
   eski nesil satırı silinmediyse sonuç `ErrMemberUnchanged`'dır (işlem geri alınır), silindiyse tek iz satırı (`rows_removed`).
   Silmenin yüklemi her çağrıda koştuğu için, zaten var olan kapsamı isteyen reddedilmiş bir aktör ya da sahip hedef de
   `ErrScopeRefused` alır (`TestScopes_TheDatabaseRefusesWhatTheMatrixWouldRefuse`).

## M17-05 uygulama notu (2026-12-10)

Uygulama: `db/migrations/00123_add_the_employee_card_tables.sql`, `00124_add_the_employee_card_columns.sql`,
`00125_validate_the_employee_card_columns.sql`, `00126_bind_scope_widening_to_the_actor.sql`, `db/queries/employeecard.sql`,
`internal/domain/tenant/employeecard.go`, `payperiods.go`, `employeepersonal.go`, `internal/adminauth/actor.go`, `internal/apikey/writes.go`,
`scripts/redline-check.sh` (R5d). K6 ve Ç6 değişmedi; uygulamanın kararları:

1. **Dönemli ödeme tipinin çakışmazlığı veritabanının kısıtıdır (Q78 → (a), kullanıcı kararı 2026-12-10).**
   `employee_pay_periods_no_overlap` = `EXCLUDE USING gist (tenant_id WITH =, employee_id WITH =, daterange(start_date, end_date, '[]')
   WITH &&)`; `btree_gist` migration'ın oluşturduğu ilk eklentidir (`00123`; CLAUDE.md §1 ve §6 — kullanıcı onayı bu cevaptır). `'[]'`
   aralığı `[start, end + 1)`'e indirgenir: bir sonraki dönemin ertesi gün başlaması bitişiktir, çakışma değildir. Kısıt her yalıtım
   düzeyinde tutar (REPEATABLE READ'de ölçüldü; `TestEmployeeCard00123_TwoConcurrentOverlappingPeriodsCannotBothCommit`); yazıcı
   (`Staff.SetPayType`) yine ad önekli kişi başına danışma kilidi alır (`'pay-periods:' || tenant || ':' || employee`) ki hesapladığı
   bitişler dönemlerin o anki hâlinden okunsun; kilidi atlayan bir yazıcı 23P01'e çarpar — çakışmaya değil. 23P01 ve tek-başlangıç
   anahtarının 23505'i adlarıyla `ErrPayPeriodOverlap`'tır. Yazım kuralı (aynı başlangıç yerinde; kapsayan dönemler bir gün önce kapanır;
   yeni dönem bir sonrakinin başlangıcından bir gün öncesine kadar ya da açık) `planPayType`'tadır ve tablo bazlı sınanır.
2. **Çalışan kodu tekilliği ertelendi (Q75 → (c), kullanıcı kararı 2026-12-10).** Kod indeksi ve sayaç yoktur; `employees.employee_code`
   `00037`'deki gibi bir etikettir. M17-06'da (panel kodu yazarsa) ve Faz F'de (Q79) M17-02'nin sayısıyla yeniden açılır.
3. **Kişisel alanlar ayrı ve dar bir tablodadır (K6).** `employee_personal_details`: `tappa_app`'e SELECT, INSERT, sütun listeli UPDATE,
   DELETE yok; ürünün diğer rolleri ve PUBLIC erişemez; üretimin iki BYPASSRLS insan rolü (`tappa_readonly`, `tappa_readwrite`) aynı
   migration'da her biri ayrı sınanan `DO` bloğuyla bütün yetkilerinden geri alınır ve migration'ın son kontrolü bu rollerin tabloda bir
   yetkisi kalırsa reddeder. Tabloyu adlandıran kapalı liste `internal/domain/tenant`'ın `personaldetails_scan_test.go`'sundadır (üç
   sqlc ifadesi, `employeepersonal.go`'nun dört fonksiyonu; kart handler'ı, M16-61, Q13 ve doğum günü sayacı adıyla ayrılmış). Audit
   satırı değişen alanların adlarını taşır; `PersonalDetails`'in `String`/`GoString`'i değer basmaz, `LogValue`'su ve `MarshalJSON`'u
   yalnız dolu alanların adlarını basar (üretimin log'u JSON'dur: `slog`'un JSON işleyicisi ve `json.Marshal` `String`'i okumaz —
   denetim turu 1, 2026-12-10); ret alanı adlandırır, değeri değil (geçersiz UTF-8 de: Postgres 22021'in mesajı baytları taşırdı).
   Pozitif izin listesi paket içi çağıranları da kapatır; `/v1` okuyucularının dosyaları yasak listededir.
4. **Aktör işareti (`tappa.admin_actor`).** Bir panel yazması kendi işleminde aktörünü işlem yerel ayara yazar; bir atıftır, kimlik
   doğrulama değil (00097 emsali, Q84). Yazanı üç yolla sınırlıdır: (i) **tip** — `adminauth.Actor`'ın dışa açık alanı ve kurucusu
   yoktur, yalnız `Verify` onu `Resolved`'a koyar (`Resolved.Actor()`); elle kurulmuş bir `Resolved` sıfır aktör taşır ve yazma
   `ErrNoActor` ile reddedilir; (ii) **tek yardımcı** — `Actor.Mark`, `set_config('tappa.admin_actor', $2::text, true)` (üçüncü
   argüman metinde `true`) ve yalnız işlemin tenant bağlamı aktörün işletmesiyse yazar; (iii) **redline R5d** — ad üründe yalnız o
   ifadede bir kez geçer; `tappa.admin_actor_source` yalnız `/v1` yazma koşucusunda (`set_config(…, 'api', true)`) ve migration'larda;
   migration aktörü yalnız okur; `_test.go` iki istisnadan biridir. `Memberships.Change(ctx, actor, memberID, act)` ve `Scopes.Set(ctx,
   actor, memberID, to)` aktörü çıplak bir id yerine alır ve işlemin ilk ifadesi olarak işaretler; işletme aktörün işletmesidir. Kart
   yazmaları `CardActor` arayüzünü (tüketici tarafı) alır ve aynı şekilde işaretler.
   **Kartın metninden sapma (denetim turu 1, 2026-12-10):** M17-05'in kabul kriteri işareti *"panel işlem sarmalayıcısı her yazma
   işleminde"* kurar der; uygulamada işaret **üç yolda** kurulur — `Memberships.Change`, `Scopes.Set` ve kart yazmaları
   (`Staff.withCard`). Gerekçe: tek bir panel işlem sarmalayıcısı yoktur (panel yazmaları her domain paketinin kendi `WithTenant`
   çağrısındadır) ve işareti bugün yalnız `00126`'nın kolları okur; okuyanı olmayan bir işaret hiçbir şeyi bağlamaz. Korunan bir
   sütunun her yazarı M17-49'da `Actor.Mark`'ı çağırır (kişinin gün dönümü yazarı bugün çağırmaz — M17-49'un tarihli notu); bir
   tetikleyici işaretsiz yazmayı sistem yazması diye okumaz ve aktörü `NEW.tenant_id`'ye bağlar (işaret tenant taşımaz). `00126`'nın
   Up'ı işareti ya da kaynağını adlandıran bir rol ya da veritabanı varsayılanını reddeder: `ALTER ROLE … SET tappa.admin_actor` her
   işlemi işaretli başlatır ve kolları fail-open yapardı (`TestScopeArms00126_TheUpRefusesAStandingMarker`).
5. **Kip/kapsam kolları (`00126`; orkestratör kararı 2026-12-10 — genişletme dahil).** INVOKER, sahibi `tappa_owner`, `EXECUTE` yalnız
   sahipte. `admin_users_widening_needs_an_owner`: `AFTER UPDATE`, sütun listesi yok, `WHEN ((OLD.scope_mode = 'locations' AND
   NEW.scope_mode = 'all') OR (OLD.role <> 'owner' AND NEW.role = 'owner'))`; aktör yoksa ya da boşsa, `resolve_admin_owners_by_tenant(NEW.
   tenant_id)` kümesinde değilse ya da `NEW.id` ise 42501. Rol yarısı `role`'ü UPDATE ile yazan tek yolu (`SetAdminMemberRole`) bağlar ve
   M17-03 notunun iki adlandırılmış kalan sınırını kapatır: `all` kipli bir yöneticinin kendi rol yazması ve aktörü ve hedefi birlikte
   yükselten tek ifade. `admin_user_scopes_need_an_owner`: her `INSERT` satırında aktör sahip kümesinde değilse ya da `NEW.created_by`
   aktör değilse 42501. Kapsam satırı DELETE'i ve `all` → `locations` dışarıdadır (yalnız daraltır). Bakım yolu tek kolu kapatıp açar ve
   commit'ten önce `pg_trigger.tgenabled = 'O'`'yu ölçer (`deploy/README.md`).

## M17-08 uygulama notu (2026-12-11)

Uygulama: `db/migrations/00127_date_every_employees_home_unit.sql`, `db/queries/employees.sql` (`InsertEmployeeUnitAssignment`,
`ListEmployeeUnitAssignmentsUpTo`), `internal/domain/tenant/units.go`, `staff.go` (`Add`, `Move`), `venue.go` (silme reddi). Kararın
gövdesi (HR-REF §1.2.1 (4), §1.2.2, §1.2.5, §1.5/7; Ç1'in *"punch'ın iş günü haftasının Pazartesi'sindeki birim ataması"*) değişmedi;
uygulamanın keskinleştirdiği yerler (ayrıntı, ölçümler ve testler: plan M17-08'in tarihli blokları):

1. **Birim = `(location_id, department_id)` çifti; geçmiş append-only.** `employee_unit_assignments` her satırı *"bu Pazartesi'den
   itibaren bu birim"* der (`effective_from` CHECK ile sonlu bir ISO Pazartesi). `tappa_forbid_mutation` UPDATE/DELETE'i owner için
   de, TRUNCATE'i de reddeder: tablo `tappa_forbid_mutation` ailesindendir (on üçüncü tablo; CLAUDE.md §4.3 ise yalnız `transactions`'ı
   ve onun hukuki delil izdüşümlerini kapsar). Birimin satırları `ON DELETE RESTRICT` ile tutulur:
   geçmişte görünen lokasyon ya da departman silinemez (HR-REF §1.1.3); panel bunu kendi cümlesiyle söyler.
2. **Tek çözücü.** Bir gündeki birim `internal/domain/workweek`'in `Resolve`'udur (en geç başlangıç; eşitlikte en yeni `created_at`,
   sonra en büyük `id`) — kişi başına, Go'da, SQL'de ikinci kopyası olmadan. Hafta Pazartesi'sinde, ay son takvim gününde okunur
   (M17-09'un adlandırılmış bedeli: 06-29'dan geçerli taşıma bütün Haziran'ı taşır). `created_at` yalnız veritabanının
   `clock_timestamp()`'idir (uygulama yazamaz).
3. **Yazanlar ve aktör.** İlk satırı ekleme yazar (işe giriş haftasının — formda tarih olmadığı için bu haftanın — Pazartesi'si),
   birim değiştiren taşıma sonraki Pazartesi'den bir satır yazar; ikisi de işletme diliminde ve aynı işlemde. Satırın yazarı
   doğrulanmış panel aktörüdür: komutlar `Actor` (üretimde `adminauth.Actor`) taşır, işlem önce onu işaretler ve
   `employee_unit_assignments_name_the_actor` (AFTER INSERT, satırı saklandığı hâliyle okur) panel satırının `created_by`'ını
   işaretle karşılaştırır (owner için de; M17-05 notu
   madde 4–5'in deseni — işaret bir atıftır, Q84). `tappa_app` `source`'u yazamaz; aktörsüz `backfill` satırını yalnız sahip yazar
   (migration, seed, runbook) — `CHECK ((source = 'panel') = (created_by IS NOT NULL))`.
4. **Geri doldurma yalnız başlangıç satırı** (M17-02 ertelendi, kullanıcı kararı 2026-12-10): lokasyonu dolu her çalışan için
   `created_at` haftasının Pazartesi'sinden bugünkü birim; lokasyonsuz (K-14) çalışan birimsiz kalır ve sayılır; kapsama sorgusu
   migration'ın sonunda 0 değilse migration reddedilir. `employee.moved` geçmişi kurulmadı; sonraki bir kart ekleme yoluyla kurabilir,
   yalnız kişinin ilk panel satırından önceki Pazartesi'lerde (planın kart düzeltmesi sınırları yazar).
5. **`Down`** panel satırı varken reddeder; geri doldurma satırları Up ile yeniden yazılır.

## M17-10 uygulama notu (2026-12-12)

Uygulama: `db/migrations/00128_remember_manager_preferences.sql`, `db/queries/adminpreferences.sql`,
`internal/adminauth/preferences.go`. Ç1'in *"seçili şubesi yoksa hiçbir şey görmez"* cümlesi ve planın M17-10 kartı değişmedi;
uygulamanın keskinleştirdiği yerler (ayrıntı ve testler: plan M17-10'un tarihli bloğu):

1. **Tercih üyeliğe bağlıdır ve bir yetki değildir.** `admin_preferences` satırı bir `admin_users` satırının (bir işletmedeki üyeliğin)
   seçimidir; ADR 0031'in tek kimlikli kişisi iki işletmede iki ayrı takım taşır. Okuyucu saklı birimi yalnız **izin matrisi**
   (`permission.Decide`) anahtarın okumasına — `shifts.unit` → `shift.read`, `workhours.unit` → `workhours.read`, `panel.branch` →
   `employee.read` — o birimin lokasyonunda **bugün** izin verirse sunar; aksi hâlde hata vermeden varsayılana düşer. Kapsamla kesişme
   böylece ayrı bir kural değil, panelin uyguladığı matrisin kendisidir. Okuyucunun cevabı hiçbir okumayı açmaz: sayfa her istekte
   kapsamla süzer (M17-04), daralan bir kapsam eski seçim üzerinden sızmaz.
2. **Varsayılan.** Kapsamı tek lokasyon olan şube yöneticisi → o lokasyonun kendi birimi; birden çok lokasyonlu → **seçim yok** (her
   kapsamlı okuma boş, seçici açılır; Ç1'in *"asla her şey"*i — kapsamın ilk lokasyonu da değil); merkez ve sahip → işletmenin ilk birimi,
   panelin tek sırasında (lokasyon adı, id; lokasyonun kendi birimi departmanlarından önce). Varsayılan da matristen geçer; bilinmeyen rol ya
   da kip, kapsamı boş yönetici ve birimi olmayan işletme seçim almaz.
3. **Üyelik doğrulanmış oturumdandır.** Okuyucu ve yazıcı `Resolved`'ın `Actor`'ını (yalnız `Verify` yapar) okur; istekten üyelik id'si
   alınmaz. Yazıcı okuyucunun sunmayacağı birimi tek bir cevapla (`ErrPreferenceRefused`) reddeder — kapsam dışı, başka işletmenin ya da
   silinmiş birim aynı cevabı alır. Tablo için aktör işareti ve `audit_log` satırı yoktur: işareti okuyan tetikleyici yoktur ve tercih
   kimsenin verisini değiştirmez.
4. **Şema.** Kapalı anahtar kümesi ve değerin boyutu (`octet_length(value::text) <= 2048`, nesne) veritabanındadır; değer biçimi Go'dadır
   (birim: M17-08'in `(location, department)` çifti; sütunlar: ad → görünür haritası, sözlük ızgaranın — M17-16, M17-34). `updated_at`'in
   tek yazarı veritabanıdır (varsayılan ve tetikleyici), `tappa_app` yalnız `value`'yu günceller (kartın `UPDATE (value, updated_at)`'inden
   dar); üyelik anahtarı `ON DELETE RESTRICT`, birim değerin içinde bir id'dir (FK değil: tercih geçmiş değildir, silmeyi durdurmaz).
   Kişisel veri yoktur — tablonun tek yazarı Go yazıcısı kaldıkça (veritabanı yalnız anahtar kümesini, nesne türünü ve boyutu
   sınar); üretimin iki ops rolü geri alınmaz (M17-03 notu madde 4'ün gerekçesi). `Down` tabloyu düşürür.

## M17-49 uygulama notu (2026-12-12)

Uygulama: `db/migrations/00129_link_manager_logins_to_employees.sql`, `00130_validate_the_manager_link.sql`,
`00131_index_the_manager_link.sql`, `00132_trail_the_manager_link_and_belt_the_own_card.sql`, `00133_refuse_self_decisions.sql`,
`internal/policy` (`sys:no-self-review`), `internal/domain/tenant/daycutoff.go`. ADR 0037'nin gövdesi (§4) ve Ç2 değişmedi; uygulamanın
keskinleştirdiği yerler (ayrıntı, ölçümler ve testler: plan M17-49'un tarihli bloğu):

1. **Bağ ve yetkisi.** `employees.admin_user_id uuid NULL`, `(admin_user_id, tenant_id) → admin_users (id, tenant_id) ON DELETE RESTRICT`
   (çapraz tenant bağını anahtar reddeder), `NOT VALID` + ayrı `VALIDATE`, `CONCURRENTLY` kısmi indeks. `tappa_app` sütunu `00003`'ün
   tablo düzeyi yetkisiyle okur ve yazar: sütun düzeyi REVOKE bunu daraltamaz ve ADR 0037 §4 sütun listesini reddetti. Ürünün diğer
   rolleri ve PUBLIC sütuna erişmez (Up sınar). Her değişim `audit_log`'da `actor_id` NULL bir satır bırakır (iki AFTER tetikleyici).
2. **Öz-karar retleri.** İnceleme ve talep kararı tetikleyicileri bağlı yöneticinin (sahip değil) kendi kaydına kararını — onay ve ret —
   reddeder; bağ ve karar verenin üyeliği tek ifadede, çalışan satırı `FOR SHARE` ile okunur. Manuel satıra karar **aktif** bir sahip ya
   da aktif `all` kipli yönetici ister (çözülmeyen, rolü NULL ya da pasif karar veren reddedilir); tap kaydının incelemesi değişmez —
   karar verenin üyeliğini ve durumunu okumaz (M17-50'ye devir). Mesajlar alanın bugünkü eşleme öneklerini taşır: öz-inceleme reddi
   `ErrSelfReview`, öz-talep reddinin reddi `ErrSelfDecision` olur; talep onayının (onayın manuel satırında) ve manuel INSERT'in retleri
   ile manuel kayda incelemenin reddi M17-50'ye kadar 500'dür. Şube yöneticisinin başkasının talebini reddi bugün geçer (M17-50).
3. **Manuel satırın kemeri** (`WHEN (NEW.channel = 'manual')`, tap kanalları fonksiyona girmez — ölçüldü): `entered_by` bu işletmenin
   aktif yönetici satırı olmalı (pozitif kuralın kökü); bağlı yöneticinin öz kaydı eş mekânda hiç (`ok`/`flag`), kendi işletmesinde
   `ok` olarak yazılamaz; `locations` kipli yazan eş mekânda yazamaz ve `ok` yazamaz; eş mekânda `flag` manuel satırı kimse yazamaz.
   Her ret kendi `CONSTRAINT` adını taşır (alan eşlemesi M17-50'de adla yapılır). Bağlı sahip her kolu geçer. `WHEN` kaybolsa da
   fonksiyon manuel olmayan satırı atlar, reddetmez (§4.6). Canlanan ve yeniden davet edilen yöneticiler `locations` kipine düşer
   (00122) ve sıradan `ok` girişleri `manual_record_ok_writer`'a takılır — M17-50 bunu deploy'dan önce kapatır.
4. **Öz-kart kemeri** (Ç'nin *"öz-kart alanları"*, M17-05'in listesi ve **kullanıcı kararı 2026-12-12** ile `standard_hours_per_day`:
   `fixed_hours` 0 iken izin gününün değeri ona düşer — `workweek.Contract.LeaveDayMinutes`; `default_pay_type` listede değil): bağlı
   yönetici kendi `fixed_hours`, `standard_hours_per_day`, `employment_type`, `registration_status`, `hire_date`, `termination_date`,
   `day_cutoff` alanlarını ve ödeme dönemlerini yazamaz; sahip yazar.
   Fail-closed (işaret yok, ikisi birden, bilinmeyen kaynak, aktör `NEW.tenant_id`'de aktif bir yönetici satırı değil). Yalnız gerçekten
   değişen alan sayılır. Aktör işaretinin bir **atıf** olduğu (Q84) ve kemerin ele geçirilmiş `tappa_app`'a değil unutulmuş bir kapıya
   karşı olduğu (ADR 0037 §5) aynen geçerlidir. Kişinin gün dönümü yazarı artık işaretlidir.
5. **Seed** kemerin gördüğü bir yazar değildir (ölçüldü, testle pinli); seçilen yol seed'lenmiş sahibin aktörüdür ve bugün kurulacak bir
   şeyi yoktur; R5d'ye seed istisnası eklenmedi.
6. **`sys:no-self-review` (T148-2).** `Context.SubjectAdminID` (kaydın çalışan satırının bağlı olduğu giriş); `actor:role` sahip değilse ya
   da yoksa ateşler. Guardrail sayısı ve `sys:` sınıfı değişmedi.
7. **Sapma (adlandırılmış).** `self_decided: true` damgası DB'de yazılmaz; alanın iz satırına M17-50 yazar (ADR 0037 §10 T148-3).
8. **Bağın kabul edilmiş bedeli ve M17-51'e öneri.** Ayrı ifadelerle "bağı çöz → düzenle/karar ver → yeniden bağla" kemerden ve bütün
   denetimlerden geçer (ADR 0037 §5'in kabul edilmiş bedeli). Bağ yazarlarının tarama testi ilk bağ yazarıyla birlikte ya da önce gelir;
   00126 biçiminde bir `BEFORE UPDATE OF admin_user_id` kemeri (aktör `NEW.tenant_id`'nin aktif sahibi değilse ret, eklemede taşıma
   serbest) M17-51'e öneri olarak yazıldı; karar onundur.
9. **Taşıma da öz-karardır (M17 Faz A güvenlik denetimi, 2026-12-20; orkestratör kararı).** Bağlı yönetici kendi satırını
   taşıyamaz (`Staff.Move` → `refuseOwnLinkedRow`, arşiv ve arşivden çıkarmayla aynı hata, `ErrOwnLinkedRow`): taşıma kendi iş
   gününü, geç kalmanın ölçüldüğü vardiyayı ve M17-08'in tarihli ev birimini değiştirir. Sahip taşıyabilir. Panel cümlesi
   `own-linked-row-move`. Aynı turda eklemenin işe giriş tarihi (`SetNewEmployeeHire`, taşınan bağ 00135) 00132'nin reddini
   `ErrOwnCardField` olarak adlandırır, 500 değil.


## M17-50 uygulama notu (2026-12-13)

Uygulama: `db/migrations/00134_four_eyes_and_head_office_claim_approval.sql`, `internal/domain/manual/verdict.go` (saf `VerdictFor`,
`PartnerGate`, ret izi), `internal/domain/review`, `internal/domain/claim/decide.go`, `db/queries/reviews.sql` ve `transactions.sql`'in
kanal sınıfı ile `verdict` parametresi. Ç1, Ç2 ve açık konu 17 → (a) değişmedi; uygulamanın keskinleştirdiği yerler (ayrıntı, ölçümler
ve testler: plan M17-50 ve tarihli kart düzeltmesi):

1. **Dört göz ve dar sahip istisnası iki katmanda.** Alan kapısı ve 00134'ün tetikleyicisi aynı kümeyi okur: kayda karar verebilecek,
   yazandan başka bir sahip (`resolve_admin_owners_by_tenant`) ya da aktif, `all` kipli ve **kaydın kişisine bağlı olmayan** bir yönetici
   (kart düzeltmesi 2026-12-13: bağlı yönetici o kayda öz-karar kuralı yüzünden karar veremez, yani onaylayıcı değildir). Kaydın kişisine
   bağlı **sahip** kümede kalır: `self_decided` ile karar verebilir. Tetikleyici kümeyi sahiplerin `FOR SHARE` kilidinden sonra okur;
   `Memberships.Change` ve `Scopes.Set` ile yarışı ölçüldü.
2. **Her karar aktif bir üyeliğin.** İncelemede `review_needs_active_reviewer`, talep kararında — ret dahil —
   `claim_decision_needs_active_decider` (inceleme koluyla simetrik); onayda ayrıca `claim_approval_needs_head_office`.

**Adlandırılmış bedeller ve kalıntılar:**

- **(a) Davet kabulü sahiplerin kilidiyle sıralanmaz.** Yeni bir sahip ya da `all` yönetici doğuran davet kabulü (`AdminInvites.AcceptNew`,
  `AcceptWithSession`) sahip satırlarını kilitlemez; sahibin kendi kaydına istisnayla verdiği karar ile eşzamanlı bir kabul birbirini
  görmeden işleyebilir. Ağırlığı düşüktür (güvenlik merceğinin notu): daveti sahip açar, ve sahip istisnayı meşru yoldan da açabilir
  (diğer onaylayıcıyı devre dışı bırakarak). Bu turda ölçülmedi.
- **(b) Bağı reddedilmiş `all` yönetici istisnayı kapatır.** `tappa_app` `unlinked_at`'i okuyamaz (ADR 0031 R16); çare sahibin o satırı
  devre dışı bırakmasıdır (kartta yazılı; iki katmanda ölçüldü).
- **(c) Kilit sırası.** İnceleme tetikleyicisi önce kaydın kişisini (`employees FOR SHARE`), sonra sahip satırlarını (`FOR SHARE`) kilitler.
  Sahip kilidini alıp sonra `employees.admin_user_id` yazan gelecekteki bir bağ yazarı (M17-51) bu sırayı bilerek seçmelidir; ters sıra
  bir karar ile bağ yazması arasında 40P01 doğurur.
- **(d) Önizleme her POST'ta ret izi yazar.** Panelin inceleme adımındaki `manual.Recorder.Preview` reddettiği her denemeye bir
  `record.entry_refused` satırı bırakır (form `Record`'a hiç ulaşmaz; o satır denemenin tek izidir); aynı formun tekrar tekrar
  gönderilmesi satır sayısını artırır.
- **(e) Şubenin talep onayı reddi iz bırakmaz.** ADR 0037 §4'ün ret izi öz-karar içindir; şube yöneticisinin onay denemesi açık bir
  cümleyle reddedilir, hiçbir şey yazılmaz ve audit satırı da kalmaz (onay düğmesi ona zaten çizilmez).
- **(f) Karar veren işlemin aktörüne bağlı değil.** `reviewer_id` ve `decided_by` alanın verdiği oturum kimliğidir; tetikleyiciler onu
  `tappa.admin_actor` ile karşılaştırmaz. Sonraki kartın işi: backlog T326.
- **(g) Bağ da istisnanın kaldıracıdır.** Kaydın kişisine bağlı `all` yönetici onaylayıcı sayılmadığı için (madde 1),
  `employees.admin_user_id`'yi o yöneticiye yazmak sahibin istisnasını açar. Güvenlik merceği ölçtü (`tappa_app` olarak): sahibin kendi
  manuel `flag`'ine kararı `manual_review_four_eyes` ile reddediliyor; `UPDATE employees SET admin_user_id = <all yönetici>` sonrası aynı
  INSERT geçiyor. Bugün ürün yolu yoktur (00129'dan beri sütuna yazan ürün ifadesi yok; bağ ekranı M17-51'dedir); 00132 bağ değişimine iz
  satırı yazar, ama ham bir yazmada `actor_id` NULL'dur. Sahip aynı sonuca meşru yoldan (diğer onaylayıcının kipini daraltmak ya da onu
  devre dışı bırakmak) zaten ulaşır. M17-51'e devir: bağ yazarı işlemin ilk ifadesi olarak `Actor.Mark`'ı çağırır (iz satırının
  `actor_id`'si dolu) ve (c)'deki kilit sırasına uyar (plan M17-51'in tarihli devir notu).

## M17-04 uygulama notu (2026-12-14)

Uygulama: `db/migrations/00136_a_new_manager_is_born_a_branch_manager.sql`, `internal/handler/scope.go` (rota envanteri, `scopeGate`,
`viewOf`, şube seçici, çakışma bütçesi), `db/queries/*.sql`'in 35 ifadesindeki kapsam yüklemi, `internal/domain/tenant/punchscope.go`
(`PunchTarget`, `PunchTargetAt`, `PersonInScopeTx`) ve punch/kişi yazmalarının işlem içi kontrolü. Ç1 değişmedi; uygulamanın
keskinleştirdiği yerler (ayrıntı ve ölçümler: plan M17-04 ve tarihli kart düzeltmesi):

1. **Rota envanteri tek tablo, üç sınıf.** `panelRouteScopes` her panel rotasını *sahip/merkez*, *kapsamlı* ya da *kapsamdan bağımsız*
   sınıfına yazar; `scopeGate` eşleşen chi desenini okur. Sınıf 1 şube yöneticisine tek bir ret sayfası verir (Group sekmesi dahil;
   *"No group"* değil), sınıflandırılmamış rota **herkese** 500'dür — kusur açık yöne karar vermez. Uygulama genelindeki yürüyüş
   `cmd/tappa`'dadır (`TestRouteInventory_EveryPanelRouteIsInExactlyOneClass`). Yazma zincirlerinde `scopeGate` form bağından sonra,
   askı halkasından **önce** durur — askı halkası ADR 0025 §3'ün dediği gibi son halka kalır
   (`TestSuspensionChain_TheGateIsTheLastRingOfProtectWriting`).
2. **Süzgeç sorgunun içinde, üç biçimden biriyle.** `scope_all` (açık bit) ve `scope_locations` (dizi) yalnız şu biçimlerde geçer: yer
   (`x.location_id = ANY(…)`), mekân (`l.id = ANY(…)`, yalnız `locations l`) ve punch. Boş dizi her zaman boş sonuçtur; tarama testi
   (`TestScopeFilter_EveryScopedQueryUsesTheOnePredicate`) başka her kullanımı kırmızı sayar. Tek adlandırılmış istisna
   `CountPendingPunchClaims`'in açık bite göre plan seçen `CASE`'idir.
3. **Okumaların punch kuralı yazmalarınkinden basittir (R1).** Bir punch, lokasyonu **ve** kişinin **bugünkü** profil şubesi kapsamdaysa
   görünürdür (`EXISTS` `public.employees` üzerinden, alt sorgu kendi `tenant_id = @tenant_id` yüklemiyle — §4.5 kemer taraması alt
   sorguyu da okur). Yazmalar M17-08'in o haftaki birimini okur (`PunchTarget`); birim satırı yoksa profil şubesine düşer. Fark
   adlandırılmış bir kalıntıdır: geçmiş bir haftada şube değiştiren kişinin eski punch'ları bugün yeni şubenin yöneticisine görünmez,
   eski şubeninkine de görünmez — yalnız merkeze. Ev şubesi olmayan kişi (K-14) yalnız merkezindir.
4. **Kapsam dışı hedef = var olmayan hedef.** Her kapsamlı yazma kontrolü kendi işleminde, rolü ve kapsamı tek ifadeden okuyarak
   (`adminauth.ReadActor`) yapar: inceleme `ErrNotReviewable`, talep `ErrUnknownClaim`, manuel kayıt `ErrUnknownEmployee`, telefon
   onayı `ErrUnknownApproval`, ekleme `ErrUnknownPlacement` (kapsamdaki şubede `probation` doğar), davet ve oturum kapatma
   `ErrUnknownEmployee` (davetin basım işleminin ilk adımı `IssueParams.Gate`). Hiçbiri kayıt ya da audit satırı bırakmaz.
   Telefon onayının eylemi matriste ayrı bir eylem değil, kişi okumasıdır (`ActEmployeeRead`, kişinin profil şubesi).
5. **Aktör tek anlık görüntüden.** `Verify` rolü artık oturum satırından değil, kapsamla aynı ifadeden alır (`ReadActor`; M17-03
   denetiminin devri). Rol ve kapsam `Actor`'ın içine mühürlenmedi: `Resolved`'u ürün kodunda yalnız `Verify` üretir ve sayfa
   süzgeci, tercihler ve yazmanın işlem içi kontrolü aynı satırı okur (M17-10 N1'in cevabı).
6. **Varsayılan `locations` (00136); Down bir kemerdir.** Down yalnız DEFAULT'u geri alır ve herhangi bir `locations` satırı varken
   55000 ile reddeder; kontrol binary geri almanın ön koşuludur (M17-11). *"Make manager"* kipi yazmaz ve nesil oynatmaz (kullanıcı
   kararı 2026-12-14; `TestMemberships_MakeManagerKeepsAll`).
7. **Tekil anahtar çakışmasının bedeli (#23, §5.5) yalnız şube yöneticisinde.** Tek tip cümle herkes içindir; değersiz audit satırı
   (`employee.unique_key_collision`, yalnız alan adı ve aktör) ve aktör başına bütçe (saatte 20) yalnız şube yöneticisine uygulanır —
   merkez zaten her kişiyi görür.
8. **Q84 → (a).** `scoped-access.sql` `admin_user_scopes` INSERT'ini (tablo ya da sütun düzeyinde) ve DELETE'ini, `admin_users
   (scope_mode)` ve `employees (admin_user_id)` UPDATE'ini `tappa_readwrite`'a kopyalamaz. **Orkestratör genişletmesi (kullanıcının
   (a)'sının üstüne, 2026-12-14):** `admin_users (role)` UPDATE'i de kopyalanmaz — aynı genişleme sınıfı, birini `owner` yapmak onu
   `all` yapar. Betik `ops/tappa-scoped-access` dalındadır ve bu kart ona dokunmadı; üretimdeki salt okuma ölçümü (sütun düzeyindeki
   INSERT dahil) bekleyen ops adımı olarak `deploy/README.md`'de (*"M17-04 — kapsam panelin her yüzeyinde (00136)"*). 00126'nın kollarının
   DEFINER çözümleyiciyi okuması ve betiğin definer'lara `EXECUTE` vermemesi bugün rastlantısal bir kemerdir; güvence değildir.
9. **Denetim turu 1'in keskinleştirmeleri.** (i) Kapsamı yazmanın içinde okuyan yazmalarda okumanın kesintisi
   (`adminauth.ScopeUnavailable`) 503'tür, başka her hata 500 kalır: çalışan ekleme, telefon onayı, telefonların çıkışı, manuel kayıt,
   inceleme kararı, talep kararı (`writeFailed`) ve davetin üç yolu — yalnız hiçbir şey basılmadıysa (`inviteFailed`, denetim turu 2). (ii) Talep kararı kapsamı *"zaten karar verilmiş"*ten önce okur; inceleme ve talep bandı kaydı görünümden okur
   (`GetTransactionReviewInView`, `claim.InspectIn`) — başka şubenin kimliği hiçbir yolda bir sonuç ya da varlık sızdırmaz. (iii) Uyarı
   satırının plaket sayısı yalnız merkezin görünümünde okunur; son dokunuş şeridi punch kuralını taşır. (iv) Sahibin şube silmesi eski
   nesil kapsam satırlarını önce siler (`db.DeleteStaleAdminScopeRowsAt`, iz `stale_scope_rows`); güncel nesil satırı yine reddeder.
10. **Denetim turu 2'nin keskinleştirmeleri.** (i) Sınıf 1 rotalarının kümesi testte harfiyen çivilidir. (ii) *"Rules"* sekmesi
   şube yöneticisine çizilmez. (iii) Plaketin *"last seen"*i punch kuralını taşır; şube görünümü eş tenant'ın izdüşümünü okumaz.
   (iv) Talep odağında görünümün göstermediği komşu kayıt yalnız *"another record"*dı — denetim turu 5 bunu kaldırdı: şube
   görünümünde komşular görünümün zincirinden seçilir, gösterilmeyen kayıt atlanır (madde 13). (v) Q84 ölçümü `admin_user_scopes` UPDATE'ini,
   `admin_users (scope_gen)` UPDATE'ini ve `tappa_app`/`tappa_owner` üyeliğini (`SET ROLE` yolu) de sorar.
11. **Denetim turu 3'ün keskinleştirmeleri.** (i) Şube yöneticisinin talep onayı, hiçbir şey okunmadan ve `at`'ten bağımsız tek
   cevapla reddedilir; şube görünümünde `InspectIn` pencere vermez ve durumu zincirden değil talebin kendi satırından okur — karar
   verilmişse *decided*, talep edilen an `manual.MaxBackdate`'ten eskiyse *expired*, değilse *pending* (denetim turu 4: gizli komşu
   olmasa da; iş gününün komşu olmayan gizli girişi ve süre sınamasının pencereden sonra gelmesi de durumu belirliyordu).
   (ii) Mekân ve departman formlarının dördü de yalnız merkeze çizilir; şube yöneticisine adresle açılsalar da tek cümle düşer ve iş
   günü kartı okunmaz. (iii) Q84: `admin_users (role)` INSERT'i ve bu yetkileri taşıyan her role (zincirle) üyelik de ölçülür.
12. **Denetim turu 4'ün keskinleştirmesi.** Bir şube görünümünün satırı eşlediği zincir yalnız o görünümün gösterdiği kayıtlardır:
   Odd shapes'in açık girişleri, maskeleme sayımı ve girişi eksik çıkışları komşu kaydı (ve iş gününün girişini, alıştırma
   dokunuşunu) yalnız görünümün mekânlarından okur — raporun eşlemesi gibi; *"on the floor now"* da (`CountOnTheFloorByVenue`)
   kişinin son girişini ve onu bitiren çıkışı yalnız görünümün kayıtlarından alır. Başka şubenin kaydı görünen bir satırı ne
   kapatır ne açar, dolayısıyla o satır üzerinden zamanlanamaz. Merkezin çıktısı ve planı değişmez (ölçü kartta).
   **Adlandırılmış bedel:** başka şubede çıkış yapan kişi, girişi `tap.StaleOpenIn` yaşına gelene dek bu şubenin "on the floor"
   sayımında görünür — şube yöneticisi başka şubenin kaydını öğrenmez.
13. **Denetim turu 5–9'un keskinleştirmeleri.** (i) Odd shapes'in plaket satırı şube görünümünde yalnız görünümün
   punch'larından hesaplanır (`ListAnomalyPlaquesInView`, denetim turları 6–9). **Satırın bütün sayıları görünümün kendi
   sayaçlarındandır:** kayıt ve boşluk sayıları, en büyük boşluk, seçilen sıçrama (en büyük boşluk, eşitlikte yüksek sayaç), "from"u ve
   ondan önceki okumanın saati. Bir okumanın boşluğu, sayacından görünümün aynı plaketteki bir önceki doğrulanmış (SUN geçerli)
   okumasının sayacı ile bir eksiğidir (sayaca göre sıralı; önceki okuma haftanın başından `CounterJumpLookback` geriye kadar aranır).
   Dokunuş anında donan `tap:ctrGap` hiçbir sayıya girmez: o, plaketin son kabul edilmiş okumasına (başka şubenin kişisininki
   olabilir) göre donar; "from" = to − gap − 1 o gizli okumanın tam sayacını verirdi (denetim turu 6 ölçtü), ve donmuş boşluğu taşıyan
   görünür okuma, gizli bir okumanın iki görünür okumanın hangisinden hemen önce olduğunu söylerdi (denetim turu 8 ölçtü:
   `base:ctr-gap-review` kapalıyken verdict ve not bu biti taşımaz). **Satırın var olup olmadığını kişinin donmuş boşluk biti
   söyler** (denetim turu 9): satır yalnız görünümün o hafta o mekândaki okumalarından görünüm boşluğu > 0 olan biri, görünümün o
   haftaki punch'ları arasında en az bir donmuş `tap:ctrGap` > 0 taşıyan bir kişiye aitse durur. O kişi kümesi
   `ListAnomalyPeople` satırı `counter_gaps` > 0 olan kişilerin yüklemiyle yazılır (aynı işletme, pencere, kişi, CASE koruması ve
   kapsam) ve iki kümenin eşitliğini okuma değil test sabitler (denetim turu 10, `TestScopeFilterDB_ThePlaqueGateIsThePeopleBit`:
   her verdict, SUN geçerli ya da değil, practice, pencerenin iki sınırı, ≤ 0 anlık görüntü; boşluk > 0 okumanın kendisi bitli
   kişinin olmalı). Dolayısıyla satırın var olma biti şubenin zaten okuduğu bu kişi-hafta bitinin (kurallar ne karar verirse
   versin — kalıntı (e); `CountAnomalySignals` da taşır) ve görünümün kendi okumalarının fonksiyonudur. **50 satır sınırı:**
   `gapped`'in sınırı yoktur, `ListAnomalyPeople`'ın listesi en çok `AnomalyRowCap` (50) kişi gösterir (sayfa listenin kısaltıldığını
   söyler); sınırın ötesinde bir plaket satırı şubeye sayfanın listelemediği bir kişinin hafta bitini söyleyebilir — kalıntı
   (e)'yle aynı kişi × hafta türünden, hiçbir zaman daha ince değil. Denetim turu 8'in plaket-hafta başına kapısı
   (satır, o plaketteki okumalardan biri donmuş boşluk taşıyorsa) kişinin bitinden inceydi: görünür bir kişi bir haftada iki plaket
   okuduğunda, satırı hangi plaketin aldığı gizli kabul edilmiş bir okumanın hangi plakette olduğunu söylüyordu (denetim turu 9 ölçtü;
   `TestScopeFilterDB_ThePersonsBitPlacesNoHiddenRead`). Donmuş boşluk kapısı hiç olmasa sayaç bu işletmenin defterine satır
   yazmayan okumalarla da ilerlediği için (aktivasyon dokunuşu — ADR 0026 —, holding eşinin okuması) her yeni çalışanın aktivasyonu
   bir eksik sayfa okunurdu. **Adlandırılmış bedel (denetim turu 9):** aynı kişinin o hafta başka bir yerde (başka plakette, başka
   günde) donmuş boşluğu varsa, bir plaketteki aktivasyon ya da satır yazmayan okuma gürültüsü şubeye merkezin listelemediği bir
   satır (tek sayfalık boşluk) verir. Verdict ve not biti yalnız `base:ctr-gap-review` karar verdiğinde taşır. Merkez `ListAnomalyPlaques` + `ListAnomalyPlaqueJumps`'ı (donmuş boşluk) olduğu gibi okur.
   **Adlandırılmış farklar — her mekânı ve her ev şubesini kapsayan bir görünümde bile:** bu işletmede satır yazmayan her kabul
   edilmiş ilerleme (aktivasyon dokunuşu, holding eşinin okuması) ve ev şubesi olmayan kişinin (K-14; hiçbir görünümde değildir)
   okuması şubenin değerinde eksik sayfa sayılır — daha büyük boşluk, daha erken
   "from", merkezin *"not on record"* dediği yerde önceki okumanın saati; seçilen sıçrama da farklı olabilir. Görünümde önceki
   doğrulanmış okuması olmayan donmuş boşluklu okumanın (bu şubede montajdan sonraki ilk okuma ya da önceki okuma
   `CounterJumpLookback`'ten eski) değeri yoktur, sayılmaz; haftada değeri olan başka okuma yoksa şubeye satır düşmez, merkezin satırı
   durur. Şubenin değeri başka şubenin kişilerinin aradaki okumalarını da içerir (kimin olduğunu söylemeden); yalnız başka şubenin
   kişisinin açığa çıkardığı boşluğu merkez görür, şube görmez. **Önceki okumanın saati** merkezin kuralıdır, görünümün okumalarına
   uygulanır: sıçramadan önceki (beyan edilen saati sıçramanınkinden sonra olmayan — eşit saat sayılır —, eşitlikte yüksek sayaçlı)
   en son doğrulanmış okuma "from"un kendisiyse saati basılır, değilse *"not on record"* (beyan edilen saatler sayaç sırasında
   olmayabilir). Plaket listesinin ve kartının *"Last seen"* ve *"Chip reads"* değerleri şube görünümünde yalnız şubenin çağırdığı tek
   ifadedendir (`ListTagViewCounters`, denetim turları 6–9): görünümün son punch'ının saati — merkezin `ListTagLastSeen`'i gibi her tür
   punch, reddedilmiş ya da SUN'u doğrulanmamış okuma dahil — ve görünümün doğrulanmış okumalarının en büyük sayacı,
   hiç yoksa 0 (hiç okunmamış plaketin yazdığı); `tags.last_ctr` başka şubenin kişisinin okumasıyla da ilerler. Merkez
   `ListTagLastSeen`'i (her dokunuş), holding izdüşümünü ve `tags.last_ctr`'ı M17-04 öncesi ifade metni ve planıyla okur.
   (ii) Talep odağının Before/After'ı şube görünümünde görünümün zincirinden seçilir (`ListPunchClaimChain` yer yükleminde):
   gösterilmeyen kayıt atlanır, en yakın gösterilen kayıt komşudur; *"another record"* ve gizli komşu işareti kalktı. Maskeli komşu,
   şubenin kendi yazabildiği iki kayıt (kendi manuel girişleri) arasındaki yeriyle gizli kaydın saatini doğrusal aramaya açıyordu.
   Formun önerdiği saat şube görünümünde hiç söylenmez (öneri, gönderimdeki pencereye, yani bütün zincire bağlıydı). Şube
   görünümü bütün işletmenin zincirini hiç okumaz (durumu talebin satırından, komşuları görünümün zincirinden); zincir okumasının
   satır sınırına şubede yalnız görünümün kendi kayıtları ulaşır.

**Adlandırılmış kalıntılar:** (a) M17-51'in bandı (`CountAwaitingAnotherDecider`), bağ adayları ve Managers'ın bağ satırları kapsamsız
kalır — okuyucuları sahip ya da `all` yöneticidir. (b) İş günü ayarı ekranındaki açık giriş sayımı merkezin okumasıdır (`headOfficeView`);
rotası sınıf 1'dir. (c) Holding eş mekânının satırları yalnız merkezin görünümüne girer. (d) M17-05'in iki işaretsiz `tappa_app` yazması
değerlendirildi ve olduğu gibi bırakıldı: sahip `INSERT`'inin üründe çağıranı yok ve doğan satır sahip satırıdır (bir yöneticinin
kapsamını genişletmez); `MemberEnable` bir üyeliği eski kipine döndürür, genişletmez, ve Go'daki sahip kontrolünün arkasındadır.
(e) Dokunuş anında kişinin ya da plaketin bütün kaydı üzerinden hesaplanıp değişmez `transactions` satırında donan değerler
(`internal/domain/tap`; fişte ve kayıt notunda): yön ve *"previous check-in left open (no checkout recorded)"* notu (görünür girişi
olmayan görünür bir çıkış ya da o not başka şubedeki açık bir girişin varlığını söyler); kayıt notunun sayaç boşluğu cümlesi (boşluk,
plaketin son kabul edilmiş okumasına göre donar — o okuma başka şubenin kişisininki olabilir; aynı donmuş boşluk, `base:ctr-gap-review`
karar verdiğinde görünür kaydın verdict'ini ve notunu da belirler, dolayısıyla onay kuyruğunu, The Pass'in sayısını ve
`ListAnomalyPolicySids`'i; kurallardan bağımsız taşıyıcıları Odd shapes'in `ListAnomalyPeople.counter_gaps`'i ve
`CountAnomalySignals`'ıdır (kişi-hafta başına; şube plaket satırının var olup olmadığı bu kişi bitinin ve görünümün kendi okumalarının
fonksiyonudur — M17-04 notu 13(i); kişi listesinin 50 satır sınırının ötesinde plaket satırı listelenmeyen bir kişinin bu bitini
söyleyebilir, aynı kişi × hafta türünden, daha ince değil)); SUN geçerliliği de aynı biçimde son kabul edilmiş okumaya göre donar (sonraki gizli bir okuma görünür, açık bir
sayfanın kaydını REJECTED yapabilir — §4.4'ün sonucu); debounce'un `ignored` satırı (60 sn
içindeki öncül başka şubedeki bir dokunuş olabilir); *"direction chosen by employee"* (tahmin edilen yön bütün zincirden). Panelin
yazmalarıyla aranabilir değildir (şubenin yazdığı bir kayıt donmuş değeri değiştirmez; şubenin kendi personelinin dokunuşları onu yeniden
örnekler); kod değişmedi (denetim turları 5–10, orkestratör kararı).

## M17-07 uygulama notu (2026-12-15)

Uygulama: `db/migrations/00137_archive_dates_the_leaving.sql`, `00138_bill_a_returned_person_over_their_first_period.sql`,
`00139_mark_a_returned_person_for_good.sql`, `00140_show_the_operator_every_returned_person.sql`,
`00141_a_return_from_the_archive_carries_the_mark.sql`,
`db/queries/employees.sql` (`DeactivateEmployee` tarihi yazar, yeni `UnarchiveEmployee`), `db/queries/billing.sql` (iki sayım),
`db/queries/invitequeue.sql` (`DeleteInviteRequest` `:execrows`), `internal/domain/tenant/staff.go` (arşiv),
`internal/domain/tenant/unarchive.go`, `employeecard.go`, `staffapi.go`, `internal/domain/billing/billing.go` (yorum),
`internal/handler/employeeactions.go`, `internal/handler/deactivateconfirm.go` (`confirmActionUnarchive`), `employees.go`, `scope.go`,
`dashboard.go`, `fetchsite.go` (yorum), kart ve onay ekranı (`web/templates/pages/employees.templ`, `components/roster.templ`,
`components/rosterview.go`), `deploy/README.md`. K3 değişmedi; uygulamanın keskinleştirdiği yerler
(ayrıntı: plan M17-07'nin kart düzeltmesi, ADR 0010'un M17-07 notu):

1. **Arşivin tarihi.** Panel formu *"Last working day"* alanını taşır. Varsayılan ve tavan işletme diliminde bugündür; gelecek tarih
   (`termination-in-future`) ve işe girişten önceki tarih (`termination-before-hire`, M17-09 devir notu) reddedilir. M17-06'nın
   `SetEmployment`'ı da artık var olan bir çıkış tarihinden sonraki işe girişi reddeder. Arşiv komutu doğrulanmış aktörü taşır ve işlemin
   ilk ifadesi olarak `Actor.Mark` çağrılır, çünkü `termination_date` korunan bir kart alanıdır.
2. **Güvenlik ağı (00137) ve `UPDATE OF` tuzağı — orkestratör kararı 2026-12-15, seçenek 1.** Ağ `BEFORE UPDATE OF status` ile
   bağlıdır ve `WHEN`'i yalnız `deactivated`'ın iki geçişini alır. Girişte tarih yoksa işletme diliminde bugün damgalanır; dilim
   okunamazsa 55000 verir, UTC tahmini yapmaz. Çıkışta tarih temizlenir ve hedef `invited` olmak zorundadır (23514,
   `employees_unarchive_returns_to_invited`). Aynı iki geçişte, bağlı satırda 00132'nin aktör kuralını tekrarlar; işaretsiz, çift
   işaretli, bilinmeyen kaynaklı, yabancı aktörlü ve sahip olmayan bağlı yöneticinin kendi satırı reddedilir (42501). Aktivasyon
   (`invited → active`) ağa girmez. Öz-deaktivasyon doğrudan ifadeyle ölçüldü
   (`TestArchiveSafetyNet00137_ASelfDeactivationByDirectStatementIsRefused`).
3. **Alt kararın kuyruk ölçümü — orkestratör kararı.** `invite_requests` işçisi kod basmadan önce yalnız kişinin durumuna bakar,
   yani arşivden çıkarma kuyruktaki isteği siler (`DeleteInviteRequest`, artık `:execrows`; sayı izde). Parola tabloları yoktur;
   adım M16-51'e devredildi.
4. **Onay.** Deaktivasyonun sunucu kapısıdır; eylem bağı ayrıdır, yani bir deaktivasyon değeri arşivden çıkarmaz ve tersi de olmaz.
   İkinci savunma `replayWritesAfterAnUndo` sınıfıdır: yeniden basılan değer `deactivated` yüklemine takılır ve `not-archived` döner.
5. **#3b ve iki anahtar.** `external_ref` dolu satıra düğme çizilmez, uyarı adımı değer basmaz ve alan sunucuda reddedilir.
   `employees_tenant_email_key` ve `employees_tenant_external_ref_key` 23505'leri kısıt adıyla tanınır (orkestratör kararı) ve
   işlem geri alınır.
6. **Askı.** Arşivden çıkarma, askıya alınmış işletmede reddedilen ana yazma grubundadır (ADR 0025; istisna listesi genişlemedi).
7. **Faturalama — kullanıcı kararları 2026-12-17 (seçenek 1) ve 2026-12-19 (güvenlik bulgusu D1, *"Operatöre görünsün"*).**
   Arşivden çıkarma `activated_at`/`deactivated_at`'e dokunmaz; damgaların tek yazarı `COALESCE(…, now())` kalır. 00138 yalnız
   `tappa_employee_is_billable`'ı değiştirir: geri gelen biçim (`deactivated_at` dolu; durum `invited`, ya da `activated_at` ile
   `active`) ilk dönemi üzerinden faturalanır, böylece geçmiş aylar ve `/pricing` olgusu doğru kalır. Geri gelen kişi
   uyuşmayan sayımından **çıkarılmaz**: kişi `unstamped_employees`'te kalır (panelin önizlemesi ve kapanışı, `op_read_tenant_billing`; imza
   değişmez).
   **Kalıcı işaret (kullanıcı kararı 2026-12-19, güvenlik turu 2):** yeniden arşivlenen satır damgalarıyla yine uyuştuğu için
   sayımdan düşüyordu. **00139** `employees.returned_at`'i ekler; onu yalnız `UnarchiveEmployee` yazar (`COALESCE`, ilk an) ve bir
   tetikleyici her rolde değiştirilmesini, silinmesini ve başka yerden yazılmasını reddeder. Uyuşmayan sayımı *"uyuşmazlık ya da
   `returned_at IS NOT NULL`"* olur: panelin iki sayımında ve **00140**'ın `op_read_tenant_billing` gövdesinde (definer'a yalnız bu
   sütunda SELECT). **00141** (güvenlik turu 3) `deactivated`'dan işaretsiz çıkışı ayrı bir tetikleyiciyle reddeder (00139'un bekçisi
   yalnız sütun değişince koşuyordu). Sütun `/v1` ve panel okuyucularına görünmez.
   **Kaldıraç:** sahip, personeli arşivle → arşivden çıkar ile faturalamadan çıkarabilir; operatör geri gelen her kişiyi T328'e dek `unstamped_employees`'te kalıcı olarak görür, ikinci bir arşivden sonra da.
   **Adlandırılmış bedel:** geri gelen kişinin yeni çalışma dönemi, yaşam döngüsü olay tablosu gelene dek faturalanmaz (T328). Hata
   müşteri lehinedir, 00016'nın bilinçli yönü budur.

## Faz A kapandı (2026-12-20, M17-11)

Faz A'nın on dört kartından on üçü kapandı; M17-02 ertelendi (üretim ölçümü kullanıcıda). Migration'lar **00122–00141**, hepsi genişletir; geri
dönüş şemanın değil binary'nindir. CI koşusu 50564282850 (`af65689b`) yeşil: tam `-race` takımı, `make check`, `make check-sandbox`,
`make restore-check`, `make audit` (govulncheck 0, redline temiz) ve etkin yetki kataloğunun `privCatalogAllowed`'a eşitliği. Faz diff'i
(`14ce6593..HEAD`) güvenlik denetiminden ONAY aldı: KRİTİK ve YÜKSEK yok; iki ORTA (geri alma ön koşulunun bekleyen yönetici davetleri,
bağlı yöneticinin kendi satırını taşıması — M17-49 notu madde 9) `ea0cec04`'te düzeldi. **Binary geri alma ön koşulu**
(`deploy/README.md`): M17-04'ün altına dönmeden önce her `locations` satırı devre dışı + oturum iptali + `audit_log`, bekleyen yönetici
davetleri iptal; 00136'nın Down reddi bunun kemeridir. **Faz A `main`'e alınmadı:** kişisel veri sevk kapısı (M16-61, Q13) kapalı;
kapı açılsa da `main` öncesi M17-02, Q84, ops rol üyelikleri ve M16 Faz H ile migration numarası sırası kullanıcı adımlarıdır
(plan M17-11 → *"Faz A kapanış notu"*). Sıradaki: Faz B, M17-12.

## M17-12 uygulama notu (2026-12-20)

Uygulama: `db/migrations/00142_plan_shifts_per_unit.sql`, `internal/domain/tenant/venue.go` (silme reddi),
`internal/handler/locationactions.go`, `web/templates/pages/locations.templ`. Testler: `internal/db/shiftplan_test.go`,
`internal/domain/tenant/shiftplan_db_test.go`, `internal/handler/locations_test.go`. Kararın gövdesi (HR-REF §2; plan M17-12'nin sekiz
seçimi ve Faz B'nin *Liste düzeltmesi*) değişmedi; uygulamanın keskinleştirdiği yerler:

1. **Dört tablo.** `planned_shifts` bir günün bir çalışma dilimidir (çalışan, birim, tarih, başlangıç, bitiş; bir günde birden çok satır
   olabilir — tekillik yok). İzin etiketi plan satırı değildir (izin kaydınındır, *Liste düzeltmesi* 1): `off_type` sütunu yoktur.
   `shift_log` her yazmanın ebeveyn girdisi (`replace_days` | `copy_week` | `apply_template`) ve dokunduğu her satırın çocuğudur
   (`created` | `removed`). `shift_templates` birimin adlı haftalık şablonudur (yumuşak silme, `deleted_by`); `shift_template_slots`
   şablonun dondurulmuş dilimleridir (saatler ya da kapalı altı izin kodundan biri; SELECT ve INSERT, tetikleyici yok). Birim M17-08'in
   çiftidir (`location_id NOT NULL`, `department_id NULL`, MATCH SIMPLE); departmanın o lokasyonun altında olması yazarın sorgusunundur
   (M17-08 devri (b)) — `departments`'a yeni bir tekil anahtar dokunuş yolunun bir ebeveynine dokunurdu.
2. **Kaldırma bir çocuk satırıdır (seçim 1 (d)).** Değiştirilen satır silinmez ya da güncellenmez; `removed` çocuğu onu kaldırır. Canlı
   plan = *"kaldırma çocuğu olmayan satırlar"*; okuyucuların tek biçimi `NOT EXISTS (SELECT 1 FROM shift_log … kind = 'removed' AND
   shift_id = s.id)`'dir ve `db/queries` taraması (`TestShiftPlan00142_EveryPlanReadSkipsTheRemovedRows`, pozitif kontrollü) biçimi
   taşımayan okumayı kırmızı yapar. Satır başına tek `created` ve tek `removed` kısmi tekil indeksle bağlıdır. Günlük durumun parçasıdır,
   budanmaz.
3. **Kemerler AFTER ROW tetikleyicisidir** (kart plan kilidi ve çocuğun kemeri için BEFORE yazmıştı — adlandırılmış sapma). Satırı
   saklandığı hâliyle, her BEFORE tetikleyicisinden ve her CHECK'ten sonra okurlar: adı sonra sıralanan bir BEFORE tetikleyicisi tarihi,
   birimi ya da yazarı denetimin arkasından değiştiremez (00127'nin 1. denetim turu; test: yeniden yazan `zz_` tetikleyicisi). Ret
   etkisi aynıdır: işlem düşer.
4. **Aktör ve plan kilidi yalnız `tappa_app` oturumunda (seçim 6).** Sahip oturumu işaret kuramaz (R5d) ve her tetikleyiciyi kapatabilir;
   tohum ve sonraki fazların geçmiş hafta fikstürleri sahip olarak yazar. Bu 00127'nin *"owner için de"*sinden adlandırılmış bir
   sapmadır. Append-only, çocuğun uyumu ve `created` girdisi her rolü bağlar.
5. **Kilit anı Go'nunkiyle aynı kurulur.** Hafta, Pazartesi'nin `tenants.timezone`'daki ilk anında kilitlenir; kilitli ⇔
   `clock_timestamp() >= an`. An `tappa_local_day_start(date, text)`'tir: `internal/domain/workweek.StartOfDay`'in SQL'i — yerel gece
   yarısı günün ilk anıysa o, değilse çevresindeki 96 saatte tam saniyeler üzerinde ikiye bölme. Düz `pazartesi::timestamp AT TIME ZONE
   tz` atlanan gece yarısında (Sao Paulo 2018-11-04) Go ile aynı cevabı verir, ama **tekrarlanan** gece yarısında (Amman 2021-10-29,
   Havana 2024-11-03) PostgreSQL belirsiz duvar saatini değişiklikten sonraki ofsetle okur ve iki gece yarısının **geç** olanını verir:
   kemer kuraldan gevşek olurdu. Bu yüzden düz biçim seçilmedi; kart durmadı. `TestShiftPlan00142_TheLockInstantIsGos` iki biçimi de
   ölçüp yazar ve SQL anını Go'nunkiyle eşit ister (SL-02, SL-03, M17-09'un DST günleri). Fonksiyon STABLE'dır (tzdata sürümü kuralı
   değiştirir), INVOKER'dır, tablo okumaz; `tappa_app` çalıştırır, çünkü INVOKER kilit tetikleyicisi onu yazar olarak çağırır.
6. **Kilidin SQLSTATE'i `TS001`** (kısıt adı `shift_plan_week_is_open`; `TF001` emsali). M17-14 onu `ErrWeekLocked`'a çevirir. Bir
   `removed` çocuğunda okunan gün, adlandırdığı satırın `work_date`'idir. İşletmenin dilimi ya da satır okunamazsa ret (kapalı başarısız).
7. **Günlük aynı işlemdedir** (HR-REF §2.2'nin günlük hatasını yutmasından adlandırılmış sapma): burada günlük kaldırmanın kendisidir,
   yazılamayan günlük plan yazmasını düşürür (CLAUDE.md §7). `created` girdisi commit'te aranır: `DEFERRABLE INITIALLY DEFERRED` kısıt
   tetikleyicisi (`planned_shifts_carry_a_created_entry`) — depodaki ilk kısıt tetikleyicisi.
8. **Çocuğun uyumu.** Çocuk kendi işletmesinin ve kendi yazarının ebeveyn girdisine bağlanır; çocuğun birimi hem ebeveynin hem satırın
   birimidir. Bir birimin yazması yalnız kendi satırlarını kaldırır (HR-REF §2.12/2); her günlük girdisi tek bir birime aittir, M17-16'nın
   görünümü kapsamı birimden okur.
9. **Şablon.** Silme `deleted_by`'ın NULL'dan bir değere tek geçişidir; `deleted_at`'in tek yazarı tetikleyicidir
   (`clock_timestamp()`); başka her UPDATE ve ikinci silme reddedilir. Canlı ad birim başına harf duyarsız tekildir
   (`NULLS NOT DISTINCT`, PG15+; depo PG17'de). Kaydetme ve silme `audit_log`'a birer satır yazar (`shift_template.saved` /
   `.deleted`) — yazarı M17-15'tir; `detail` kimlikleri ve dilim sayısını taşır, adı asla.
10. **Silme reddi.** Plan, günlük ya da şablon satırının adlandırdığı lokasyon ve departman silinemez (RESTRICT); panel kendi cümlesiyle
    söyler (`venue-in-shift-plan` / `department-in-shift-plan`, başlık *"It is in a shift plan"*), 500 değil.
11. **Kilitler (ölçüldü, `TestShiftPlan00142_TheUpTakesNoLockATapWaitsFor`).** Bileşik anahtarlar `tenants`, `employees`, `locations`,
    `departments` ve `admin_users` üzerinde commit'e dek SHARE ROW EXCLUSIVE alır, var olan hiçbir tabloda daha güçlüsünü değil; dokunuşun
    `FOR KEY SHARE`'i beklemez. Migration satır yazmaz. `deploy/README.md` *"M17-12"*.
12. **Güvenlik denetiminin ikinci turu: `00143_hold_the_plan_lock_at_commit.sql`** (00142 uygulanmış olduğu için değişmez).
    - **Kilit commit'te yeniden ölçülür (D2).** 00142'nin kemeri `clock_timestamp()`'i INSERT anında okur: Pazar 23:59:59'da yazılıp
      Pazartesi 00:00'dan sonra commit edilen bir işlem kilitlenmiş haftaya satır bırakırdı. Aynı fonksiyon
      (`shift_plan_week_is_open()`) iki `DEFERRABLE INITIALLY DEFERRED` kısıt tetikleyicisine daha bağlanır
      (`planned_shifts_week_is_still_open`, `shift_log_week_is_still_open` — `removed` çocuğunda); hafta commit'te bir kez daha ölçülür.
      INSERT anındaki tetikleyiciler erken ve açık reddi verdikleri için kalır. SQLSTATE (`TS001`) ve kısıt adı aynıdır; M17-14 tek
      hatayı çevirir, ama commit'teki ret **`Commit`'in hatası** olarak gelir — yazar onu da `ErrWeekLocked`'a çevirir. Kapsam aynı:
      yalnız `tappa_app` oturumu (seçim 6); ertelenmiş tetikleyici commit anındaki rolle koşar. Saat testin elinde değildir; test
      kilitli haftanın satırını INSERT kemerinin bağlamadığı sahip olarak yazar ve ertelenmiş denetimi `tappa_app` olarak ateşler —
      `SET CONSTRAINTS … IMMEDIATE` ile ve kendi bağlantısında gerçek bir commit ile (`TestShiftPlan00143_TheWeekIsMeasuredAgainAtCommit`).
    - **Anahtarların başvuran yanı indekslidir (D1, D6).** `shift_templates`'e koşulsuz `(tenant_id, location_id)`; plan, günlük ve
      şablonların departman ve yazar anahtarlarına, şablonun `deleted_by`'ına ve şablon diliminin çalışan anahtarına birer
      `(tenant_id, …)` indeksi. Adıyla indekssiz kalan iki anahtar: günlüğün satır anahtarı (plan satırı hiçbir rolde silinmez) ve şablon
      anahtarı (şablon yumuşak silinir; DELETE yetkisi yok). `TestShiftPlan00143_EveryKeyIsIndexed` her anahtarı katalogdan okur.
    - **Erişim migration anında geri okunur (D3; 00123 ve 00127'nin biçimi).** Dört tablo ENABLE ve FORCE RLS'li ve politikalı;
      `tappa_app` 00142'nin erişiminden fazlasını tutmuyor (yalnız `shift_templates.deleted_by` UPDATE; DELETE, TRUNCATE, TRIGGER,
      REFERENCES yok; `id`, `created_at` ve silme sütunlarına INSERT yok); PUBLIC ve ürünün dört öteki rolü (çözümleyici, kimlik definer'ı,
      holding definer'ı, akış yazıcısı) hiçbir şey tutmuyor — rol üyeliği üstünden de. Değilse 55000 ve hiçbir şey değişmez.
    - **Kilitler.** Yalnız dört plan tablosu: indeksler SHARE, kısıt tetikleyicileri SHARE ROW EXCLUSIVE alır; var olan başka tabloya
      dokunulmaz. `Down` dört tabloyu tek LOCK ile alır, tetikleyicileri ve indeksleri düşürür; satır reddi yoktur (00142'ninki durur).
    - **Ertelenmiş olay ve TRUNCATE.** Aynı işlemde satır yazılmış, ertelenmiş kısıt tetikleyicili bir tablo TRUNCATE tetikleyicisinden
      önce 55006 ile reddedilir (*"pending trigger events"*; CI 50573423613'te ölçüldü). Test önce `SET CONSTRAINTS ALL IMMEDIATE` der.

**Adlandırılmış bedeller.** (a) Sahip ya da bir ops bağlantısı kilitli haftaya yazabilir ve aktörsüz satır yazabilir (seçim 6).
(b) Departmanın o lokasyonun altında olmasını DB hiçbir rol için tutmaz (anahtar yok); `tappa_app` de uyuşmayan bir birim yazabilir.
M17-14'ün yazarı çifti `departments`'tan doğrular ve bunu testle bağlar (güvenlik denetimi D4; M17-14 kartının devir notu).
(c) Canlı biçimsiz bir ham `count(*)` kaldırılmış satırları da sayar; tarama yalnız `db/queries`'i okur.
(d) `Down` satır varken reddeder; plan bir yöneticinin kararıdır ve geri yazılamaz.
(e) Şablonun *"dondurulmuş"* olması DB'de tutulmaz (güvenlik denetimi D5): `tappa_app` var olan ya da silinmiş bir şablona dilim
ekleyebilir ve bir `apply_template` ebeveyni başka birimin şablonunu adlandırabilir. M17-15'in yazarı üçünü de tutar ve testle bağlar
(M17-15 kartının devir notu).
(f) Commit'teki kilit reddi işlemin bütününü düşürür ve `Commit`'in hatası olarak gelir; sınırın hemen önünde başlayıp sonrasında biten
bir yazma reddedilir — kemer kuraldan gevşek olmaz, bir saniye sıkı olabilir.

## M17-14 uygulama notu (2026-12-20)

Uygulama: `internal/domain/shifts/` (`shifts.go`, `command.go`, `replace.go`, `read.go`), `db/queries/shifts.sql`,
`internal/handler/shiftwrite.go`, `web/templates/components/shiftwrite.templ`, `cmd/tappa/main.go` (bağlama), `scripts/redline-check.sh`
(R5f). Testler: `internal/domain/shifts/command_test.go` (saf: sınır, SL'nin Go kapısı, istihdam, iki kemerin eşlemesi),
`internal/domain/shifts/replace_db_test.go` (gerçek Postgres, `tappa_app`), `internal/domain/shifts/queries_test.go`,
`internal/handler/shiftwrite_test.go`, `cmd/tappa/scripttest/redline_r5f_test.go`. Migration yok: 00142 ve 00143 yetti.

1. **Sıra bir ifşa kuralıdır ve her adım bütün tarihler için biter** (2. turda değişti — orkestratör kararı, önerilen seçenek): 0
   sınır (biçim, 1–7 farklı ve tek ISO haftalı tarih, 0–8 dilim, `start ≠ end`) işlemden önce; 1 `Actor.Mark`, sonra kişinin kilidi
   ve ancak ondan sonra sunucunun saati; 2 kapsam ve birim çifti; 3 plan kilidi; 4 kendi dilimleri; 5 kişi ve istihdam; 6 sahiplik ve
   çapraz birim; 7 yazma (ebeveyn, her kaldırılan satıra `removed`, her dilime satır ve `created`). Kişiyi bilmeyi gerektirmeyen her
   ret kişiden önce gelir. İlk sıra (kişi kilitten önce) güvenlik merceğinin YÜKSEK bulgusuydu: hiçbir şey yazmayan istekle (kilitli
   tarih, çakışan dilimler) başka şubenin kişisinin istihdam tarihleri ikili aramayla okunabiliyordu. İlk ret işlemi düşürür; hiçbir
   tarih yazılmaz (yedinci tarihin çakışması ve yedinci tarihin istihdam dışı olması testle bağlı). *"Yalnız yedinci kilitli"* biçimi
   yoktur: tarihler tek haftadır ve kilit haftanındır.
2. **Kişinin kilidi ve olguları tek ifadedir** (`LockPlanPerson`, `LockEmployeePayPeriods` biçimi): kişi işletmenin listesinde yoksa
   satır dönmez ve kilit alınmaz. Anahtar `'shift-plan:' || tenant || ':' || employee`'dir; dokunuşun öneksiz anahtarından ayrıdır —
   plan yazması dokunuşu bekletmez (`TestReplaceDaysDB_ATapDoesNotWaitForThePlan`: yazma kilidi tutarken dokunuşun kilidi başka bir
   işlemde sınırlı sürede alınıp commit ediliyor). Aynı kişiye eşzamanlı yazmalar sırayla koşar; ikincisi READ COMMITTED'da birincinin
   commit ettiği satırları görerek karar verir (N=8 birim, tam olarak biri yazılır).
3. **Kapsam ve birim çifti (D4).** Kapsam yazmanın işleminde okunur (`adminauth.ReadActor`; okunamazsa `ErrScopeUnavailable` → 503).
   Birim `GetShiftUnit`'le okunur: lokasyon ve — departman adlandırıldıysa — departmanın gerçekte bağlı olduğu lokasyon. Karar
   `ActShiftPlan` ile, hedef lokasyonlar birimin lokasyonu **ve** uyuşmayan çiftte departmanın lokasyonudur: şube yöneticisi kapsamı
   dışındaki bir departman hakkında hiçbir şey öğrenmez (cevap var olmayan birimin cevabıdır, 404). Kapsam ikisine de izin veriyorsa
   uyuşmayan çift 400'dür. Kemer: `InsertPlannedShift` departmanı lokasyonun altında değilse satır yazmaz (`INSERT … SELECT … WHERE`);
   test uyuşmayan çiftin hiçbir satır ve günlük bırakmadığını ölçer.
4. **Kişi.** Arşivli (`deactivated`) ve başka işletmenin kişisi aynı cevaptır (404). İstihdam penceresi dışındaki ilk tarih 409 ile
   adlandırılır (`hire_date ≤ tarih ≤ termination_date`, alanlar doluysa) — **yalnız aktörün okuyabildiği kişiye**
   (`ActEmployeeRead`, profil lokasyonu üzerinden; `tenant.PersonInScopeTx`'in kuralı). Okuyamadığı kişi (başka şubenin kapak kişisi)
   için arşivli, istihdam dışı ve var olmayan aynı tarihsiz 404'tür (`TestReplaceDaysDB_ACoverPersonIsNotRead`). Kapak vardiyası
   serbesttir: kişi işletmenin herhangi bir kişisidir.
5. **Kilit: Go kapısı ve iki DB kemeri tek cevaptır.** Go kapısı servisin saatini (`Service.now`) ve işletmenin dilimini
   (`GetTenantClock`) okur. INSERT anındaki tetikleyicinin reddi (TS001, `shift_plan_week_is_open`) ve 00143'ün commit'teki reddi
   (`Commit`'in hatası, `db: commit tx: %w` ile sarılı) `errors.As(*pgconn.PgError)` ile kodundan **ya da** kısıt adından tanınır ve
   `WeekLockedError`'a (403, haftayı adlandırır) çevrilir. Commit'teki ret testte sahip bağlantısında yazılıp `tappa_app` olarak commit
   edilen bir işlemle ölçülür (00143'ün kendi testinin biçimi). Go kapısı kendi başına da ölçülür: DB'nin kabul ettiği bir haftada servis
   saati kilit anında ve bir dakika sonrasında (üçüncü gözün bulgusu: geçmiş haftalar onu ayırt etmiyordu).
6. **Q85 (a) cevabı 409 cümlesindedir:** *"This employee already has a shift at <Venue · Department> from HH:MM to HH:MM on
   YYYY-MM-DD."* — yalnız düzenlenen kişi, yalnız yazılan haftanın tarihleri, ve yalnız kapsam hedef birime izin verdikten sonra.
7. **Plan brüttür; öz-plan reddedilmez** (ADR 0037'nin öz-karar listesi planı saymaz). Saati, kararı, iş gününü değiştirmez.
8. **Redline R5f (M17-12'nin 2. güvenlik turunun devri (a)).** `SET CONSTRAINTS` ürün kodunda geçmez (migration, `_test.go` ve `*.md`
   hariç): ertelenmiş plan kilidi denetimini hafta açıkken ateşleyip harcamanın tek yolu budur. Pin:
   `TestRedline_R5f_NoDeferredCheckIsFiredEarly`. Kanıt değildir: parçalardan kurulan metin görünmez.
9. **00143'ün öz denetimi genişletildi (devir (b))**: TRUNCATE, TRIGGER, `id`/`created_at` INSERT'i, `planned_shifts` ve
   `shift_template_slots` UPDATE'i, `tappa_feedwriter`, düşürülmüş politika, kapatılmış RLS ve rol üyeliği üstünden DELETE — her biri
   55000. **Kilit ölçümü (devir (c))**: test 00142'nin dokuz Down tablosunu baştan ACCESS EXCLUSIVE tuttuğu için ölçüm *"dokuzun
   dışında güçlü kilit yok"*tur, *"dördün dışında"* değil; yorum ve mesajlar düzeltildi, dördün iddiası Down'ın metnindedir.
   2. turda kalan kollar da eklendi: PUBLIC'in DELETE, TRUNCATE ve TRIGGER'ı (PUBLIC'in yetkisi `tappa_app`'e de ulaştığı için önce
   `tappa_app` kolu cevap verir), `tappa_identitydefiner` ve `tappa_holdingdefiner`, ve listedeki her `id`/`created_at`/`deleted_by`
   INSERT satırı.
10. **Başka birim sayılan satır çakışmada hep sayılır** (`otherKey`): `Unit.Key()` departman varken yalnız departmandır; departmanı
    hedefinkiyle aynı olan uyuşmayan çiftli satır (00142 bedel (b)) aksi hâlde `shiftplan.Clash`'in "aynı birim" atlamasına düşer ve kişi
    iki kez planlanırdı. Böyle satır lokasyonuyla anahtarlanır (`TestReplaceDaysDB_AMismatchedRowStillClashes`).

**Adlandırılmış bedeller.** (a) SH-12…16 ve SL-04'ün kabulü DB'ye karşı kartın 2026-06 tarihleriyle koşamaz: DB kemeri gerçek saati
okur ve o hafta kilitlidir. Vektörler iki hafta sonrasının aynı gününe taşındı; SL'nin kelimesi kelimesine anları Go kapısında
(`TestLockedWeek_SL`) ve — ret oldukları yerde — uçtan uca koşar. (b) İki sekmeden aynı hücreye eşzamanlı iki kayıtta ikincisi birinciyi
yeniden yazar (kilit sıraya koyar; kaynakla aynı). (c) Sahibin ya da bir ops bağlantısının yazdığı uyuşmayan çiftli bir satır (00142 bedel
(b)) bu yazarla kaldırılamaz — çifti hedef alan yazma 400'dür; o satır her yazmada başka birimin satırı sayılır, korunur ve çakışma ona
karşı ölçülür (departmanı hedefinkiyle aynı olsa da; madde 10) ve 409'da adlandırılır. (d) Uygulama ile DB saati
arasındaki kayma sınırda kemeri kazandırabilir; sonuç yine 403'tür. (e) Kaldırılan satırlar `shift_log`'da kalır; günlük budanmaz. (f) Kapsam dışı kişiye **başarılı** bir yazma kişinin var, aktif ve o gün
istihdamda olduğunu gösterir; ama gerçek bir plan satırı ve yöneticinin kimliğiyle bir `shift_log` girdisi bırakır — izlidir (2. tur).
(g) 409 başka birimin satırını adlandırdığında `audit_log` satırı yazılmaz (reddedilen yazma satır bırakmaz).

## M17-16 uygulama notu (2026-12-21)

Uygulama: `internal/domain/shifts/grid.go`, `internal/handler/shifts.go`, `web/templates/pages/shifts.templ`. Ç1 ve K4'ün gövdesi
değişmedi; uygulamanın keskinleştirdiği yerler (ayrıntı ve testler: plan M17-16'nın tarihli blokları):

1. **Adlandırılmış sapma: Shifts seçicisi ve plan günlüğü başlığın şubesini değil üyeliğin kapsamını okur.** Ç1'in *"seçili şubesi
   yoksa hiçbir şey görmez"* kuralı panelin kişi ve kayıt okumalarında `viewOf`'tur (başlığın şube seçicisi, M17-04). Shifts sayfası
   bunun yerine `ViewAll` (sahip, merkez) ya da `ViewOf(kapsam)` (şube yöneticisi) okur:
   - **Seçici** kapsamdaki her birimi sunar. Sayfanın kendi birim seçimi vardır (M17-10'un `shifts.unit` tercihi, kaynağın PAGES §A.3'ü);
     başlığın şubesi ikinci bir süzgeç olsaydı çok şubeli yönetici bir birimi iki yerde seçmek zorunda kalırdı.
   - **Plan günlüğü** aynı görünümü okur: her girdi tek birime aittir (M17-12), ve yönetici kapsamındaki birimin planını okuyabildiği
     için o birimin günlüğünü de okur.
   - **Başlık şubesi seçilmemiş çok şubeli yönetici ne görür?** Seçici açık gelir ve kapsamdaki birimleri sunar (M17-10'un
     varsayılanı: seçim yok, grid boş). Seçtiği birimin grid'i matris (`ActShiftRead`, birimin lokasyonu) geçtiği için çizilir.
     Ç1'in *"asla her şey"*i korunur: görünüm kapsamdır, işletme değil, ve kapsamı boş yöneticiye hiçbir birim sunulmaz.
   - **Kişi kartına bağlantı** ise `viewOf`'u okur: kartın kendi kapsamı başlığın şubesinden geçer (M17-04). Bu yüzden grid'deki bir
     kişinin bağlantısı, başlıkta onun profil lokasyonu seçili değilse çizilmez.
2. **Sınırlı ziyaretçi** (ev lokasyonu görünümün dışında ya da ev birimi yok): satırı ad, kod ve ev biriminin adıdır
   (`permission.LimitedFields`). Gün etiketi yoktur ve kontrat hesabı (Fixed, Overtime) yapılmaz — etiket kişinin iznidir ve dağıtım
   kontratı ve izin günlerini okur. Kişinin id'si etiket okuyucusuna hiç gitmez (güvenlik denetimi, 2026-12-21). Bu birimdeki planlı
   satırları ve toplamları çizilir: onlar bu birimin planıdır.
3. **`Grid` kendi görünümünü de sınar:** görünümün göstermediği bir birim, okumadan önce `ErrInvalid` ile reddedilir (kuşak + kemer;
   handler birimi aynı görünümle ve matrisle zaten açmıştır).
4. **Günlük süzgeci okunamayınca 400 değildir:** okunamayan süzgeç bırakılır, sayfa yalnız onu adlandırır, öteki süzgeçler uygulanır
   (kartın adlandırılmış sapması).

## M17-20 uygulama notu (2026-12-21)

Uygulama: `db/migrations/00144_record_leave_in_one_model.sql`, testler `internal/db/leave_test.go`. Ç4 (izin tek model) ve Ç7'nin
gövdesi değişmedi; şema şudur:

| Tablo | Ne | Yazılabilen |
|---|---|---|
| `leave_records` | kişinin izin kaydı: tip (altı kod), tarih aralığı (≤ 366 gün), doğuş durumu (`planned`/`pending`/`approved`), köken (`shift_plan`/`work_hours`); plan kaydı tek gün, birimini ve plan girdisini adlandırır | yalnız INSERT (append-only, her rol) |
| `leave_steps` | kaydın yaşam döngüsü: `submitted`, `approved`, `rejected` (gerekçe 1–1000, kırpılmış), `cancelled` (plan iptali girdisini adlandırır) | yalnız INSERT (append-only, her rol) |
| `leave_types` | işletmenin altı tipi: onay gerekir mi, etkin mi; hastalık ve doğum izni tam/yarım ücretli gün sayısı | INSERT, değer sütunlarının UPDATE'i |
| `hr_settings` | bölen (1–7), haftalık izin tavanı, yıllık varsayılan, rozet eşiği, tatil kredisi — varsayılanı yok (değerin tek kaynağı Go'nun Malta preset'i, M17-21/22) | INSERT, değer sütunlarının UPDATE'i |
| `annual_leave_entitlements` | kişinin tarihli yıllık hakkı | INSERT; tek değişiklik silme (`deleted_by`; `deleted_at`'i tetikleyici basar) |
| `public_holidays` | işletmenin resmi tatilleri; gün başına tek canlı tatil | INSERT; ad, tür, ücretli ve silme |

Bir kaydın durumu doğuşu ve adımlarından türer (ret > iptal > onay > bekleme > doğuş); canlı kayıt reddedilmemiş ve iptal edilmemiş
kayıttır. Her okuyucu bu şekli `NOT EXISTS (… leave_steps … step IN ('rejected','cancelled') …)` ile taşır ve LIMIT taşımaz
(görünürlük Go'dadır); `TestLeave00144_EveryLeaveReadIsLiveAndUnlimited` tarar.

**Kemerler.**

| Kemer | Bağladığı | Ret |
|---|---|---|
| append-only (`*_no_mutation`, `*_no_truncate`) | her rol | 23001 |
| yaşam döngüsü (`leave_steps_follow_the_lifecycle`, BEFORE INSERT, kişinin izin kilidi altında) | her rol | TL002 |
| günde tek canlı kayıt (`leave_one_live_record_a_day`, ertelenmiş, kişinin izin kilidi altında) | her rol | TL001 |
| plan girdisi uyar (`leave_plan_entry_fits`: ebeveyn, aynı yazar, aynı birim) | her rol | 23514, üç ad |
| aktör (`leave_names_the_actor`; silmede değişen `deleted_by`) | `tappa_app` | 42501 |
| öz satır (`leave_not_on_own_row`; ADR 0037 — bağlı yönetici kendi satırına gerçek izin yazmaz, kendi planlı etiketi ve planlı kaydın iptali serbest; sahip serbest) | `tappa_app` | 42501 |
| Q90 (b): kip (`leave_approval_needs_head_office`), karar verici (`leave_decision_needs_head_office`, `leave_decision_needs_active_decider`), dört göz (`leave_decision_four_eyes`) | `tappa_app` | 23514 |
| plan kilidi (`shift_plan_week_is_open`, INSERT anında ve commit'te — 00142/00143'ün adı ve SQLSTATE'i) | `tappa_app` | TS001 |

Kişinin izin kilidi `pg_advisory_xact_lock(hashtextextended('leave:' || tenant || ':' || employee, 0))`'dır (`'leave:'` ad alanı;
dokunuşun ve planın kilitlerinden ayrı). Dört gözde yazar kaydı beklemeye koyandır (`pending` doğuşta doğuşun yazarı, aksi halde
`submitted` adımınınki); sahibin dar istisnası (başka sahip ya da etkin merkez yönetici yoksa kendi kaydına karar verir) 00134'ün
biçimidir: sahiplerin satırları `FOR SHARE` alınır, küme yalnız kaydın kendi işletmesinin bağlamında okunur. Kişinin bağlı
**yönetici** girişi sayılmaz; kişiye bağlı bir **sahip** kümede kalır (`TestLeave00144_Q90ALinkedOwnerStaysInTheApproverSet`, mutasyonlu).
Doğuşta `approved` yazılan kayıt da bir karardır: yazarı etkin üyelik olmalıdır (`leave_decision_needs_active_decider`, güvenlik
denetiminin ikinci turu).

**Commit anındaki kemerlerin bağlamı (güvenlik denetiminin ikinci turu).** İki ertelenmiş kemer (günde tek canlı kayıt, plan kilidi)
RLS'ten okur; commit anında `tappa_app`'in bağlamı boş ya da başka işletmeninse (`WithTenantIn` bir işlem içinde bağlamı değiştirir)
okumalar hiçbir şey görmez ve kemer geçerdi. İkisi de başta sorar: RLS'e bağlı rolün `app.tenant_id`'si satırın işletmesi değilse
42501 `leave_checked_in_its_own_business` (fail closed); RLS'i aşan rol her satırı okur. INSERT anındaki kemerlerin (aktör, öz satır,
Q90, plan bağı, yaşam döngüsü, yıllık hak) kendi denetimi gerekmez: INSERT anındaki okuyucular boş okumada reddeder (fail closed) —
göremedikleri kişi, üyelik, kayıt ya da plan girdisi geçirilmez, reddedilir; dört gözün istisnası yalnız satırın kendi işletmesinin
bağlamında okunur. Test `TestLeave00144_TheCommitTimeBeltsReadInTheRowsOwnBusiness` (boş ve değişmiş bağlam,
mutasyonlu).

**Görünürlük** (görünüm = Ç1'in görünümü; kartın tablosu, kabul testleri kartın yapıcılarınındır).

| Okuyan | Görür |
|---|---|
| Sahip, merkez (`all`) | her kaydı, her tipi, ret gerekçeleri dahil |
| Şube yöneticisi | yalnız görünümdeki kayıtları, her tipiyle (M17-22) |
| Sınırlı görünüm (başka şubenin ziyaretçisi, kapak araması) | hiçbir kaydı ve hiçbir tipi; kişinin id'si okuyucuya gitmez (M17-16, M17-23) |
| Çalışan kartı (M17-25) | yalnız görünümdeki **yıllık** kayıtlar; yıllık sayaç kişinin bütün yılından (adlandırılmış); hastalık ve doğum hiç çizilmez |
| Plan günlüğü (M17-23) | etiketin tipi yalnız kayıt görünümdeyse; değilse *"Day label changed"* |
| *"Also scheduled at other branches"* (M17-17, Q85 (a)) | başka birimin etiketi yalnız görünümdeyse tipiyle; değilse *"Day marked at {unit}"* |
| Şablonlar (`shift_template_slots.off_code`) | yalnız `weekly_off` ve `day_off` (00144'ün CHECK'i; `TestLeave00144_ATemplateKeepsTheRestLabelsAlone`) |
| Faz D'nin *"leave on a day with punches"* uyarısı (M17-27, M17-34) | yalnız kayıt görünümdeyse; görünüm dışında hiç çizilmez |
| Operatör (`op_*`), holding (`holding_*`), akış (`punch_feed`, `holding_feed`), tap yolu, aktivasyon, canlı QR, defter (ledger) | hiçbir şeyi — pozitif izin listesi (`TestLeave00144_EveryLeaveNamingIsOnTheClosedList`, mutasyon seti `TestLeave00144_TheAllowListCatchesTheShapesTheCardNames`) |
| `/v1` (M17-45, 2026-12-25) | RMS'ine bağlı işletmede `GET /v1/leave` onaya ulaşmış kaydın `class`'ını (`rest`, `unpaid`, `paid`) görür, tipi görmez; bağsız işletmede ve sandbox'ta (bağlı işaretsiz) hiçbir şeyi (404). Kapalı liste tek dosya istisnasıyla genişler (`internal/handler/api/leave.go`, `leaveOpenedFiles`; `TestLeave_TheItemIsTheContract`) |
| Ops insan rolleri (`tappa_readonly`, `tappa_readwrite`) | `leave_records` ve `leave_steps`'ten hiçbir şeyi (00123'ün DO bloğu, rol üyeliği üzerinden de); öteki dört tablo okunur kalır. `scoped-access.sql` istisnası kullanıcıdadır |
| Çalışanın kendisi | M17'de yüzey yok (Q72) |
| Dışa aktarım (PDF, XLSX; M17-18, M17-36) | etiketin adı yalnız görünümdeki kayıtta; gerekçe asla. Ekiple paylaşılan kopya (*"Share with team"*) dört izin etiketini (Annual, Unpaid, Sick, Maternity) tek sözcük *"Leave"* basar; Weekly Off ve Day Off dinlenme günüdür, adıyla kalır (Q94 (b), kullanıcı kararı 2026-12-21; `TestShiftsPDF_TheShareCopyNamesNoLeave`, `TestShiftsPDF_TheShareCopyIsTheSameBytesWhateverTheLeave`) |

İzin tipi sağlık verisine yakındır (GDPR md. 9). `leave_records` ve `leave_steps` M17-05'in kişisel veri sevk kapısına girer: işletme
silmesi (M16-61) ve Q13'ün anonimleştirmesi onları kapsamadan üretime çıkmaz (`deploy/README.md`, Q13 ve M16-61'in 2026-12-21 notları).

**Log kuralı.** Ret gerekçesi ve kişinin izin tipi loglanmaz ve `audit_log` `detail`'ine girmez (K6'nın uzantısı; yazarı M17-22).

**Adlandırılmış bedeller.** (1) Kayıt kemeri kişinin satırını `FOR SHARE` okur ve commit'e dek tutar: aynı kişinin aktivasyon
`UPDATE employees`'i bekler, dokunuşun anahtar kontrolü (`FOR KEY SHARE`) beklemez (ölçüm `TestLeave00144_ALeaveWriteHoldsThePersonRowUntilItsCommit`).
(2) Up boyunca altı ebeveyn (`tenants`, `employees`, `locations`, `departments`, `admin_users`, `shift_log`) SHARE ROW EXCLUSIVE
tutulur. (3) TL001 REPEATABLE READ altında sınırlıdır: ürün yazarları READ COMMITTED koşar. (4) ADR 0048'in `scoped-access.sql`'i iki
tablo için kalıcı istisna ister — kullanıcının adımı (deploy/README "M17-20"). (5) `TRUNCATE tenants CASCADE` kapanışı ölçüldü: 60
ilişki (`tenantsClosureRelations`; 66 sınırına karşı, `m1720ClosureBound`).

**Uygulamanın kartın metninden ayrıldığı yerler** (kartın "Kart düzeltmesi (2026-12-21, yapıcı)" bloğu):

1. `leave_records_plan_is_one_day` bir içermedir (`origin <> 'shift_plan' OR start_date = end_date`): tek günlük Work Hours kaydı
   geçerlidir.
2. `leave_types_days_on_limited_types` sütun başınadır: iki sayının her biri ayrı ayrı yalnız hastalık ve doğum izninde doludur.
3. Dört gözün kümesinde kişiye bağlı sahip kalır; yalnız kişinin bağlı yöneticisi dışarıda bırakılır (00134'ün biçimi).
4. Yaşam döngüsü tanınmayan ya da NULL adımı CHECK'e bırakır (BEFORE tetikleyici CHECK'ten önce koşar; `leave_steps_step_known` ve
   NOT NULL onu adıyla reddeder).
5. `ErrVenueInLeave` / `ErrDepartmentInLeave` eşlemesi sentetik `PgError` ile birim testlidir: DB'de hangi RESTRICT anahtarının
   (plan kaydının birimi ya da `shift_log` ebeveyninin birimi) önce cevap vereceği kataloğun sırasıdır; ikisi de "silinmedi" cümlesidir.
6. Kişi kilidinin ölçümü dokunuşun `transactions` INSERT'i yerine onun yabancı anahtarının aldığı kilidi (`FOR KEY SHARE`) ve
   aktivasyonun `UPDATE`'inin aldığı satır kilidini (`FOR NO KEY UPDATE`) ölçer. **Sınırı:** `transactions`'a ileride `employees`'i
   kilitleyen bir tetikleyici eklenirse bu ölçüm onu görmez.
7. `TRUNCATE` kapanışının sınırı 60'tır; ölçülen sayı da 60'tır.
8. `*_deleted_together` CHECK'leri arka kemerdir: iki stamp tetikleyicisi onları ulaşılmaz kılar.
9. Aktör kemeri tatilin yeniden adlandırılmasını bağlamaz (`AFTER … UPDATE OF deleted_by`); izi M17-24'ün audit satırıdır.

## M17-22 uygulama notu (2026-12-21)

Uygulama: `internal/domain/leave/` (Mark, Confirm, Cancel, toplu Decide; görünüm `view.go`, kapılar `read.go`, preset `settings.go`),
panel ucu `internal/handler/leave.go`. Kart düzeltmesi M17-22 kartının sonundadır. Merkez olmayan okuyucu tek gün işaretler: `Mark`
aralığı kişiye dair hiçbir şey okunmadan reddeder.

**Kapı cümlesi (güvenlik, ikinci ve üçüncü tur).** Kapılar kişinin canlı kayıtlarını görünüm süzgeci olmadan sayar; süzülen cümledir.
Görünümü `all` olmayan her okuyucu (`permission.HeadOffice` yanlış) hastalık limiti, doğum izni limiti ve ücretsiz izin kilidinde her
zaman tek, nötr cümleyi alır (`ErrGateWithheld`). Seçim yalnız aktörü okur: nötr cümleyi verinin belirlediği ilk biçim bir kaydın
varlığını söylüyordu (üçüncü tur). Panel tek gün gönderir; aralık 400'dür.

**Adlandırılmış bedeller.**
1. Yıllık sayacın reddi tipli kalır: şube, kişinin yıllık hakkının bittiğini öğrenir (kartın görünürlük tablosu).
2. Şube, görebildiği kayıtlar için bile hastalık, doğum izni ve ücretsiz izin kapısının tipli cümlesini hiçbir zaman görmez.
3. Dönemde hastalık ya da doğum izni limitinin dolup dolmadığı şubeye çoğu durumda bedavaya söylenir: reddedilen bir hastalık ya da doğum
   izni işareti "evet" der, yıllık izni kalan kişide reddedilen bir `unpaid` işareti "hayır" der; ret kayıt yazmaz, yalnız bir
   `class=gate` log satırı bırakır. Yalnız kabul edilen bir işaret kayıt bırakır. Limitin uygulanması bunu doğal kılar; gizli bir kaydın
   yol açtığı reddi merkez için `pending` yazmak bir ürün kararıdır, kullanıcıya soruldu ve cevap bekleniyor; cevap gelene dek 2. madde
   geçerlidir.
4. Var olmayan ile okunamayan kişi (ve aramada var olmayan ile görünüm dışı kayıt) aynı cevabı alır, süresi farklı olabilir (M17-14
   emsali; bilgi amaçlı).

Şubeye gösterilen ya da döndürülen her kapı nedeni tek fonksiyondan geçer: `leave.RefusalFor(who, reason)`.

## M17-23 uygulama notu (2026-12-21)

Uygulama: plan etiketi replace-day'in bir koludur (`internal/domain/shifts`, `ReplaceDays.Label`); izinle ilgili yarısı
`internal/domain/leave`'dedir (`plan.go`: kilit, görünüm, çakışma, kapı, yazma; `labels.go`: grid'in etiketleri ve plan günlüğünün
satırları). shifts, leave'i yalnız kendi tüketici arayüzleriyle tanır (`LeavePlan`, `Labels`, `LogLabels`; CLAUDE.md §7). leave
shifts'i import eder, tersi olmaz. Kart düzeltmesi M17-23 kartının sonundadır.

1. **Hücre önceliği (adlandırılmış sapma; PAGES §A.4).** Kaynakta etiket birimin satırındaydı ve hücrede önce etiket, sonra dilimler,
   en son *"Not planned"* çizilirdi. Tappa'da etiket kişinin izin kaydıdır ve okuyucu onu kişinin göründüğü her birimin grid'ine verir.
   Kaynağın sırası, SH-16'nın *Weekly Off* biçiminde B biriminin hâlâ canlı dilimini A'nın etiketiyle örterdi. Tappa'nın sırası:
   **birimin kendi dilimleri › kişinin etiketi › "Not planned"**. Rozet, renk ve metin M17-16'nındır; değişen yalnız gövdenin sırasıdır
   (`web/templates/pages/shifts.templ`, `shiftsCellBody`).
2. **Plan günlüğünün tip kuralı.** Etiket satırı (*"Marked {label}"* / *"Removed {label}"*) tipi yalnız kayıt okuyanın görünümündeyse
   yazar: kaydın gününün Pazartesi ev birimi günlüğün görünümünde (`ActLeaveRead`'in sorusu; M17-20'nin *"bir kaydın görünümü"*).
   Değilse satır *"Day label changed"* der. Seçim kayıt başınadır: satırın kendisi, okuyanın kendi biriminin girdisine aittir ve
   varlığı zaten görünürdür, gizlenen yalnız tiptir. Günlük geçmiştir: sonradan iptal edilen bir etiket, onu yazan girdinin satırı
   olarak kalır.
3. **409'un tipli/tipsiz ayrımı da kayıt başınadır.** Başka birimin etiketiyle çakışma, çakışılan kaydı adlandırır, yani o kaydın
   varlığı reddin kendisidir. Tip yalnız kayıt görünümdeyse yazılır. Bugünkü matriste etiket kolunun 7. adımı (görünüm) ile çakışan
   kaydın görünümü aynı Pazartesi ev birimine bakar, bu yüzden tipsiz biçime pratikte ulaşılmaz. Kural yine yazılıdır ve bir test onu
   genişletilmiş bir matrisle tutar.
4. **Kapı cümlesi M17-22'nin tek kuralıdır** (`leave.RefusalFor`; veriden bağımsız). Şube görünümlü okuyucu hastalık ve doğum
   limitinde ve ücretsiz izin kilidinde nötr cümleyi alır; yıllık sayacın reddi herkese tiplidir ve yılın en çok gününü ve planlanmış
   ya da kullanılmış sayıyı söyler (LL-12; adlandırılmış bedel, M17-22 madde 1).
5. **Kilitler.** Etiket kolu ve dilim kolu önce kişinin `'shift-plan:'` kilidini, sonra `'leave:'` kilidini alır (dilim kolu da bir
   etiketi iptal edebilir). M17-22'nin yazarları yalnız `'leave:'` alır, bu yüzden iki yazar zıt sırada beklemez. İki planı (iki
   birimin aynı güne etiketi) `'shift-plan:'` sıraya koyar; `'leave:'` iki kolu M17-22'nin yazarlarına karşı sıraya koyar.
6. **Bölen.** Shifts sayfası merkezin grid'inde (bölüştürme yalnız orada yapılır) işletmenin `hr_settings.leave_divisor`'ını okur;
   satır yoksa ön ayar. Okuma düşerse sayfa 503 verir: yanlış bölenle bölüştürme eksik değil, yanlış bir sayı olurdu.
7. **Adlandırılmış bedel: çok günlük etiketle yoklama** (koordinatör kararı 2026-12-21; etiket kolu kısıtlanmaz, bir haftalık
   hastalık izni gerçek bir kullanımdır). Şubeye dönük, çok günlük bir hastalık ya da doğum etiketi kalan hakkı 7 günün altında kayıt
   bırakmadan yoklayabilir. Kabul edilen her deneme denetlenen bir planlı etiket yazar. Retler `leave.RefusalFor`'dan geçer ve şubeye
   nötrdür. Etiket kolu `Mark`'ı çağırmaz; `Mark`'ın şube aktörüne aralığı reddetmesi onu etkilemez.
8. **Grid'in etiketleri kaydın görünümüyle çizilir** (ikinci tur, güvenlik). Kişi listesini kapsamlı çağıran verir; okuyucu
   (`DayLabels`) ayrıca bir kaydı yalnız bütün günlerinde görünümdeyse çizer (M17-20'nin *"bir kaydın görünümü"*: dokunduğu her
   Pazartesi kişinin ev birimi). Görünüm dışı kayıt hiç çizilmez, tipsiz de çizilmez: M17-20'nin tablosunda listede görünmez. Bu hafta
   şubede tam çizilen bir kişinin, önceki haftası başka şubede geçen bir kaydı böyle bir kayıttır.
9. **Gerçek izin 409'u nötrdür.** Artık yalnız planlı olmayan her kayıt — Work Hours kaydı, `Confirm`'u görmüş (pending) ya da
   onaylanmış etiket — aynı 409'u alır; cümle onları ayırt etmez: *"This day already has leave that is approved or waiting for
   approval."*
10. **Adlandırılmış bedel: dilim kolunun iptali** (güvenlik LOW). Dilim kolu, birimin kendi canlı planlı etiketini iptal eder; bu,
    şubenin yazamadığı ve tipini göremediği bir etiket olabilir (merkezin, şubenin birimindeki bir kapak kişisine koyduğu hastalık
    etiketi). Kart seçimi 1'in sonucudur (etiketin sahibi birimdir); iptal denetlenir ve şubenin günlüğü tip yazmaz.
11. **Adlandırılmış bedel: gerçek izin 409'u görünüm dışı kaydı da söyler** (güvenlik LOW, üçüncü tur). Etiket kolunun gerçek izin
    409'u (madde 9), grid'in *"Not planned"* çizdiği (madde 8) görünüm dışı bir kayıtta da döner: şube o günde bir kayıt olduğunu
    öğrenir, tipini değil. M17-22 `Mark`'ının tipsiz çakışmasıyla (D2) aynı düzeydedir.

## M17-17 uygulama notu (2026-12-21)

Uygulama: `internal/domain/leave/editor.go` (düzenleyicinin izin yarısı), `internal/domain/shifts/editor.go` (hücre okuması, kapak
araması), `internal/handler/shiftedit.go`, `web/templates/pages/shiftedit.templ`, `web/static/js/shifts.js`. Ç1, Ç2 ve K4'ün gövdesi
değişmedi; ayrıntı ve testler plan M17-17'nin Kart düzeltmesi'ndedir.

1. **Gün tipi düğmeleri ve rozetler tek kapıdır.** `read.go`'nun `readFacts` + `gate` + `needOf`'u; her kapalı neden `RefusalFor`'dan
   geçer, şubeye saklanan neden açık çizilir (yazma nötr reddeder). Hastalık ve doğum rozeti yalnız merkezindir; yıllık rozet M17-22'nin
   adlandırılmış bedelidir.
2. **Görünüm dışı kayıt tip adlandırmaz.** Günün etkin kaydı okuyucunun görünümünde değilse etkin sayılmaz; kodu, rozetlerin saydığı
   aynı olgularla taze işaret gibi sorulur (ikinci tur, güvenlik: kaydı çıkarıp sormak dolu rozetin yanında açık düğme çizip gizli
   yıllık izni ele veriyordu). Öteki birimin etiketi yalnız kayıt görünümdeyse tiplidir, değilse *"Day marked"*.
3. **Adlandırılmış bedel: haftalık izin tavanı** (güvenlik LOW). Tavan kişinin bütün haftalık izinlerini sayar, görünüm dışındakiler
   dahil; istemcinin listesi ise yalnız görünümdekileri. Kısa bir listenin yanında kapalı *Weekly Off*, başka birimde bir haftalık izin
   olduğunu söyler. Haftalık izin sağlık verisi değildir; kapı daraltılmadı (yazma onu yine reddederdi).
4. **Kapak araması** HR-REF §1.2.11'in istisnasıdır: ad, kod, departman adı; ızgaranın kişileri ve arşivliler sunulmaz; en çok 20.

## M17-15 uygulama notu (2026-12-21)

Uygulama: haftayı kopyala ve şablonlar `internal/domain/shifts`'in `bulk.go`'su (kopya, uygulama) ve `templates.go`'sudur (kayıt,
liste, yumuşak silme); panel ucu `internal/handler/shiftbulk.go`. Migration yoktur. Her toplu yazma tek işlemdir ve kişi × içerik
grubu başına replace-day'in kendi adımlarını koşar (etiket kolu dahil, aynı kapı ve sıra); tek ihlal bütün işlemi düşürür. Kart
düzeltmesi M17-15 kartının sonundadır (madde 1–20).

1. **Kilit sırası.** Birden çok kişiye yazan bir işlem önce bütün `'shift-plan:'` anahtarlarını, sonra bütün `'leave:'` anahtarlarını
   alır, her biri kişi uuid'inin bayt sırasıyla. replace-day bunun tek kişilik hâlidir; M17-22'nin yazarları (`Decide` dahil) yalnız
   `'leave:'` alır, aynı sırayla. Hiçbir iki yazar döngüde beklemez (`bulk_lock_db_test.go`: `pg_locks` ölçümü ve iki eşzamanlılık
   testi). N kişilik yazma 2N advisory kilidi tutar; kilit tablosu dolarsa 53200 ve bütün yazma düşer (kart madde 16).
   Kilit tablosu paylaşılır; dolduğunda eşzamanlı başka işlemler de 53200 alabilir.
2. **Etiketler yalnız tam görünümde kopyalanır.** Kaynağın etiketi yalnız kişinin ev birimi `ActLeaveMark` kapsamındaysa okunur
   (`leave.FullView`); değilse sayısız sabit cümle (*"Day labels are copied only for people whose home is in your branches."*).
   Şablon yalnız Weekly Off ve Day Off'u saklar; atlananlar sayılır, ama yalnız tam görünümdeki kişilerinkiler.
3. **Adlandırılmış bedel: `skipped` istihdamı ima edebilir** (kart madde 8). Kişi kontrolleri (yok, arşivli, istihdam dışı) ret değil
   `skipped`'dir ve `ActEmployeeRead` sorulmaz. Kapsam dışı bir kapak kişisinin arşivlendiği ya da istihdamının bittiği, sayının
   beklenenden büyük olmasından çıkarılabilir. Kart sayıyı istediği için kabul edildi.
4. **Adlandırılmış bedel: tipsiz çatışma** (kart madde 17 (a); M17-23 notu madde 10'un uzantısı). Kapak kişisinin bu birimdeki canlı
   planlı etiketi çatışmadır; çatışma sayfası şubeye kişiyi ve tarihi verir, tipi vermez. Şube onu grid'de görmüyorsa günün birimin
   planında bir şey taşıdığını öğrenir; overwrite onu dilim kolunun iptaliyle yerinden eder (denetlenir).
5. **Adlandırılmış bedel: overwrite kısmidir** (kart madde 17 (b)). Yalnız kaynağın içerik taşıdığı (kişi, gün) çiftleri yeniden
   yazılır; kaynakta boş günlerde hedefin satırları ve etiketleri kalır.
6. **Şablonun adı denetime girmez.** `shift_template.saved` / `.deleted` satırının `detail`'i kimlikleri ve dilim sayısını taşır; ad
   yöneticinin serbest metnidir. Kopya ve uygulama audit yazmaz: kayıtları `shift_log`'dur. Tek `UPDATE` şablonun yumuşak silmesidir
   (`DeleteShiftTemplate`, `deleted_by`); adlandırılmış istisna olarak `queries_test.go`'da tutulur.

## M17-24 uygulama notu (2026-12-21)

Uygulama: merkezin İK ayarları ekranı. Ekran `/admin/hr` adresindedir, panelin altbilgi satırıdır (`HROnly` + `HeadOfficeOnly`).
Yazarlar `internal/domain/leave`'dedir: tatiller `holidays.go`'da; tipler, genel ayarlar ve sayfa okuması `settings.go`'da. Handler
`internal/handler/hrsettings.go`'dur. Kart düzeltmesi M17-24 kartının sonundadır.

1. **Adlandırılmış bedel: merkez kuralı yalnız Go'dadır** (güvenlik LOW, 2026-12-21; migration eklenmedi). `hr_settings`,
   `leave_types` ve `public_holidays` yazmalarında veritabanı "yalnız merkez" kuralı taşımaz; 00144'ün kemeri yalnız yazanın işaretli
   aktör olmasını ister. Kural iki kattadır: rota sınıfı (`scopeHeadOffice`) ve domain'in `settingsWriter`'ı (`Actor.Mark`'tan sonra
   `ActLeaveSettings`). `leave_records`'taki Q90 kemerleri bunun tersidir; orada kural veritabanındadır. Bu tablolara yazan yeni bir
   yol `settingsWriter`'dan geçer ya da bu bedeli yeniden açar.
2. **İlk kayıt ön ayarı aynı işlemde yazar.** Değişiklik getirmeyen kayıt işlemi geri alır, materialiser'ın satırlarıyla birlikte.
3. **Tohumlama kısmi indeksi hedefler** (`ON CONFLICT (tenant_id, holiday_date) WHERE deleted_at IS NULL DO NOTHING`), satır başına
   bir ifadeyle. Hiçbir şey eklemeyen tohumlama iz yazmaz.
4. **İz** alan adları, tarih, yıl ve sayı taşır; değer ve tatil adı taşımaz.

## Faz B kapandı (2026-12-21, M17-19)

Faz B'nin kartları (M17-12 … M17-18, etiket kolu M17-23) ortak dalda. Migration'lar **00142–00144**, üçü de yalnız genişletir (on yeni
tablo; var olan tabloya sütun, tetikleyici ya da yetki eklenmez); geri dönüş binary'nindir ve Faz B yeni bir geri alma ön koşulu
doğurmaz — eski binary için tek etki, plan ya da izin kaydı adlandıran şube/departman silmesinin *"in use"* olmasıdır
(`deploy/README.md` *"M17-19 — Faz B"*). Büyük koşu kapanış commit'inin tek CI koşusudur (`make check` — tam `-race` takımı —,
`make check-sandbox`, `make restore-check`, `make audit`); koşu numarası `state.md`'de. Etkin yetki kataloğu `privCatalogAllowed`'a eşittir
(eşitlik testi); Faz B'nin satırları okundu: on tablonun hepsi RLS `enable,force`, `tappa_app` append-only dördünde yalnız INSERT +
SELECT, hiçbir yerde DELETE yok, tetikleyici fonksiyonları yalnız sahibinde. Append-only aile on yedi tablodur ve üç yerde
adlandırılır. Plan kilidi her yazma yolunda Go kapısı ve DB kemeriyle ayrı ölçüldü; etiket kolunun kemeri SQL düzeyinde ölçülür (kol
üzerinden uçtan uca ölçüm adlandırılmış boşluktur: servisin saati leave paketinden kurulamaz). Tap yolunun Faz B diff'i boştur, plan
tabloları tap yolunun hiçbir sorgusunda geçmez ve kişinin dokunuş kilidi değişmedi (`TestPhaseB_*`). Holding'siz golden'lar bayt bayt
aynıdır; panel kabuğu yalnız Shifts sekmesi kadar değişti. Migration numaraları bütün uzak dallarda yeniden ölçüldü: `main` 00117,
M16 Faz H 00118–00121, M17 00122–00144, çakışma yok.

**Koşul — Q94 (b) — sağlandı.** Kullanıcı Q94'ü (b) olarak cevapladı (2026-12-21): *"Share with team"* PDF'i dört izin etiketini
(Annual, Unpaid, Sick, Maternity) nötr *"Leave"* basar; Weekly Off ve Day Off adıyla kalır. Değişiklik ayrı dalda (`q94-work`)
yazıldı ve ortak dala alındı (`15168d9c`); Faz B kapandı. 00144'ün ayar yetkileri
M17-24'ün yazarlarına erken açıldı (`leave_types`, `hr_settings`, `annual_leave_entitlements`, `public_holidays`; Faz B'de yazarları
yok — güvenlik denetimi LOW). **`main`'den önce kullanıcı adımları** (plan M17-19 *"Kapanış"*): PDF'in gerçek görüntüleyicilerde elle
denetimi (Preview, Acrobat, pdf.js, Maltaca metin seçimi, telefonda *Export PDF*); `scoped-access.sql`'in iki izin tablosu istisnası;
Faz A'nın kişisel veri kapısı (M16-61, Q13) ve binary geri alma ön koşulu (00136). **Faz B `main`'e alınmadı.** Sıradaki: Faz C'nin
kapanışı (M17-26; M17-24 ve M17-25 ortak dalda).

## Faz C kapandı (2026-12-21, M17-26)

Faz C'nin altı kartı (M17-20 … M17-25) kapandı; Faz B'nin izne bağlı kartları (M17-15, M17-17, M17-18) aynı dalda onların arasında
birleşti, Faz B'nin kapanışı M17-19'dur. Migration **00144** (M17-20; Faz B 00142–00143), genişletir; `origin/main` 00117'de, çakışma
yok, M16 Faz H'nin sırası `deploy/README.md`'nin maddesidir (Faz H'nin dosyaları gerekirse 00160+'ya). Uygulanmış hiçbir migration
değişmedi (birleşme tabanından bu yana yalnız eklemeler).

1. **Katalog.** 00144'ün altı tablosunun (`leave_records`, `leave_steps`, `leave_types`, `hr_settings`, `annual_leave_entitlements`,
   `public_holidays`) ve 00142'nin dördünün etkin yetkisi `privCatalogAllowed`'la sütun sütun aynı. Ops rollerinin iki izin tablosunda
   yetkisi yok (`TestLeave00144_TheOpsRolesReachNoLeave`); üretimin `scoped-access.sql` istisnası kullanıcı adımıdır.
2. **Append-only aile** on yedi tablo, üç listede aynı (`TestAppendOnlyTablesAreNamedByBothScripts`); Faz B ve C'nin dördü
   (`planned_shifts`, `shift_log`, `leave_records`, `leave_steps`) içinde.
3. **Geri alma.** 00144'ün `Down`'u satırsız veritabanında temiz, satırlı veritabanında 55000, `tappa_app`'le 42501
   (`TestLeave00144_TheDown`); `leave_steps` satırı `leave_records` satırı olmadan var olamaz (FK), tek başına vakası yoktur.
4. **Şablon CHECK'i.** `shift_template_slots`'ta dinlenme dışı `off_code` yok (`shift_template_slots_off_code_is_a_rest_label`,
   `TestLeave00144_ATemplateKeepsTheRestLabelsAlone`).
5. **Taramalar (M17-26).** İzin kaydı okuyan her işlev `view.go`'nun tanımını kendisi sorar (`TestLeaveView_EveryReaderAsksTheOneDefinition`,
   işlev düzeyinde, go/ast; kapalı istisna listesi gerekçeli yedi işlevdir — iki sayılan okuma (kapıların olguları `read.go`'nun
   `readFacts`'i; merkezin tip başına bekleyen sayısı `settings.go`'nun `pendingByType`'ı, yalnız merkez, `ActLeaveSettings`), tek kaydı
   okuyan ilkel `getRecord` (her çağıranı taranır), çağıranın kapıladığı üç okuyucu (`decideOne`: `Decide` önce her id'yi `lookup`'tan
   geçirir; `UnitLabels`: shifts'in toplu okuması yalnız `FullView`'un tuttuğu kişileri verir, `internal/domain/shifts/bulk.go`;
   `heldDays`'in hedef hafta okuması (`bulk.go:677`) kişileri süzmez ve yalnız planlı biti okur — M17-15'in 17 (a) maddesinin adlandırılmış bedeli;
   `endedBySlices`: plan kolunun kendi birimi) ve kartın kendi kapısı (`AnnualCard`: kişinin profil şubesi üzerinden `ActLeaveRead`,
   M17-25)); izin alanının üç denetim yazarı kapalı listededir, her biri kapalı ayrıntı tipini `Detail: d` olarak yazar
   (`TestLeaveTrail_EveryWriterHasAClosedDetail`; hak satırları `TestEntitlementDetail_CarriesNoTypeAndNoReason`); tap yolu, `/v1`, akış,
   operatör ve sandbox iki izin tablosunu anmaz (`TestLeave00144_EveryLeaveNamingIsOnTheClosedList`); envanterdeki her panel yazması askı
   yürüyüşündedir (`TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk`); Q92 (a) ve Q93 (a)'nın (b) kolu soru kaydı dışında
   anılmaz (`TestLeaveDecisions_OnlyTheAArmRemains`).
6. **Goldenlar.** Holding'siz ve izinsiz işletmenin panel sayfaları bayt bayt aynı; Faz C'de golden verisi değişmedi. Değişenler gerekçeli
   ve golden'ın dışında çizilir: Shifts'in hücre önceliği (M17-23 notu, madde 1), merkezin İK ayarları sekmesi (M17-24; İK servisi
   bağlanmadan çizilen krom bayt-aynı, `HROnly`), çalışan kartının yıllık izin bölümü (M17-25; bağlı kartın golden'ı yok, bölüm
   `TestLeaveCard_ThroughTheCardPage`'de) ve inceleme sayfasının bekleyen izin bloğu (M17-25, `spikeHead`; blok yokken sayfa bayt aynı).
7. **`probeLockTimeout`.** Kapanış 60 ilişki (`tenantsClosureRelations`), 60 × 15 ms = 900 ms < 1 s; sabit türetilmedi.
8. **Sorular.** Q89 (a) → M17-24 (ayarın metni), M17-38; Q90 (b) → M17-22, M17-25; Q91 usulle uygulandı (CLAUDE.md metni M17-26'da önerildi, onaylı metin ayrı
   `docs(claude)` commit'iyle yazılır — Q88 emsali); Q92 (a) → M17-21, M17-22, M17-23, M17-17 (okuma yarısı), M17-25 (sayaç), M17-27 (inceleme işareti), M17-34 (hücre),
   M17-38 (kredi); Q93 (a) → M17-21, M17-22, M17-23, M17-38.
9. **Sevk.** Faz C `main`'e alınmaz: kişisel veri kapısı (M16-61, Q13) kapalı ve iki izin tablosunu ve hak satırlarını kapsar.
10. **Devir.** Faz D ve E'nin devir notları yeniden okundu; her madde bir kartta. Yerini bulmayan tek madde: reddedilen iznin gerekçesini
    (`leave_steps.reason`) kimin göreceği — bugün hiçbir ekran okumaz; Faz D'nin başında soru olarak açılır.

Büyük testler kapanış koşusunda bir kez CI'da; koşu ve güvenlik denetiminin sonucu `state.md`'dedir.

## M17-29 uygulama notu (2026-12-22)

Uygulama: migration **00147** (`transaction_voids`, BEFORE INSERT kemeri `transaction_voids_belt`, `tappa_check_transaction_review`'ın
00134 gövdesine eklenen *iptal edilmiş kayda karar yok* kolu), `db/queries/voids.sql`, `internal/domain/void/` (tekli `Void`, toplu
`VoidMany`, fişin okuyucusu `Voids`), panel ucu `internal/handler/voidwrite.go` (`POST /transactions/voids`; ekranı M17-35'in),
yayın anahtarı `internal/config/parity.go` (`TAPPA_PARITY_TENANTS`, FD-1; biçim Q73 (b), cevaplandı 2026-12-22; M17-32 kesinleştirir). `transactions`
değişmez (§4.3): iptal ayrı, yalnız ekleme alan bir satırdır; kayıt başına tek iptal (`transaction_voids_one_per_record`).

**Sıra** (kişiyi bilmeyi gerektirmeyen ret önce): sınır (1–100 kanonik küçük harfli id, gerekçe sınırda kırpılır ve 1–500 karakter; domain
kırpılmamış gerekçeyi yine reddeder) → anahtar →
`Actor.Mark` → kayıtların `'punch-decision:'` anahtarları bayt sırasıyla → yazarın kapsamı → her kayıt okunur ve kapsamlanır (merkez
olmayan için `ActPunchVoid`; kapsam dışı = var olmayan, partide bütün parti 404) → sınıf (eş mekân, `reject`, `ignored`, practice →
iptal edilemez; zaten iptal) → bekleyen `flag`'te kararın kendi kapısı (`review.Check`, seçim 12) → öz kayıt (bağlı yönetici reddedilir,
bağlı sahip geçer ve denetim satırı `self_decided` taşır) → yazma ve satır başına `record.voided` denetim satırı. **Öz kayıt ve dört göz
reddi** (ADR 0037 §10 ölçüt 5) deneme başına bir `record.void_refused` satırı bırakır — denemenin işleminden sonra, kendi işleminde;
`detail` `{record_id, reason: own_record|own_entry, path: "void", layer: "domain"}` (`review.refused`'ın kelimeleri), yazılan gerekçe asla.

**Kilit sırası.** `'punch-decision:'||tenant||':'||kayıt` anahtarını iptal, inceleme (`review.Record`) ve talep onayı (çapanın
anahtarı; `manual.Recorder.WithinFirst` kişi kilidinden önce alır) tutar; iptal ile karar seri olur (yazma çarpıklığı yok).

**Okuyucular.** Bekleyeni sayan ve listeleyen her `flag` okuyucusu iptal edilmiş satırı düşer (`CountPendingFlagged`,
`ListFlaggedForReview`, `CountAwaitingAnotherDecider`, `CountOwnWaiting`, `ListLeavePunches`; `InsertTransactionReview` iptal edilmiş
kayda yazmaz); istisnalar geçmiş görünümüdür (`CountPanelTransactionsByVerdict`, `ListPanelTransactions`; tarama
`TestVoidReaders_EveryFlagReaderDropsAVoidedRecord` — 2026-12-22'den beri parametreli verdict'i ve `transaction_reviews` anti-join'ini de
okur). Fiş iptal satırını **anahtardan bağımsız** çizer (güvenlik incelemesi, MED): var olan bir iptal, işletme anahtar listesinden
çıksa da görünür kalır.

**Adlandırılmış bedeller.**
1. Fişin iptal okuması düşerse sayfa 500 olur (iptal satırı olmayan bir fiş, iptal edilmiş kaydı sayılır gösterirdi;
   `TestVoidWrite_ADocketWhoseVoidsCannotBeReadIs500`).
2. Anahtarın değeri depoya yazılmaz; manifest bağlantısı M17-32'nindir — o zamana dek üretimde anahtar kapalıdır (güvenli varsayılan).
   `TestPackaging_EverySecretConfigReadsIsInjectedByTheManifest` yalnız `config.go`'yu taradığı için adı bugün görmez.
3. `scoped-access.sql` (ADR 0048): 00147 bilinçli bir duruştur — tablo kişisel veri taşımaz, betik onu sıradan tablo gibi kapsar,
   istisna yoktur; yeni tablo sonrası yeniden koşu kullanıcı adımıdır.

(2026-12-22 inceleme turu: eski bedel 1 — kırpılmamış gerekçe 400 — sınırda kırpmayla, eski bedel 2 — ret denetim satırı yazmaz —
`record.void_refused` satırıyla kalktı.)

**Kapanış ve Down yürüyüşü.** `transaction_voids` `TRUNCATE tenants CASCADE` kapanışını 60'tan 61 ilişkiye çıkarır (CI
50974462339); `probeLockTimeout` artık sayıdan türetilir (M17-31'in biçimi: `probeDeadlockTimeout` × 3/4 ÷ `tenantsClosureRelations`,
tam milisaniye — 750 ms / 61 = 12 ms; m17-devir §5). 00147 operatör nesnesi taşımadığı için `opAtVersion` ve holding yürüyüşleri onu geri
almaz (`opAtVersionSkips`); `holdingSetAsideSiteRows`'un `TRUNCATE`'i tabloyu `transactions` ile birlikte boşaltır (savepoint içinde,
koruması kapatılıp açılarak). Down'ın satır varken reddi aynen kalır.

**Bedel testi** (ADR 0052 Ç3) `internal/domain/void/cost_db_test.go`: fikstürün satırları ve `voids.sql`'in iptal kümesi, M17-27'nin saf
motoru; 510 → 540 dk, 4 sa + açık çift → 5 sa. Bu yüzden dal M17-27'nin üstündedir.

**Kapılar kalktı (2026-12-22).** ADR 0053 kabul edildi; Q76 cevaplandı (a) — şube anında iptal eder (koordinatör, kullanıcının
yetkisiyle). Q76'nın şartı 00147'dedir: kim (`voided_by`, NOT NULL, aktörle aynı), ne zaman (`created_at`, yalnız veritabanının
varsayılanı, INSERT yetkisinin dışında) ve neden (`reason`, NOT NULL, 1–500 karakter).

## M17-32 uygulama notu (2026-12-22)

- **Tek yol:** `ledger.Reader` anahtarı istekte bir kez sorar (`UsesParity`; çağıranlar kapalı liste — `Hours`, `Timesheet`,
  `OwnHours`, `Anomalies`, Pass'in widget'ları — `TestParityKey_OnlyTheClosedListAsks`); parity yolu tek hesap fonksiyonudur
  (`ledger.ParityDays`, sınıf `ledger.CountableClass` — FD-10; `computeParity` onu çağırır) ve `accumulate`'i çağırmaz
  (`TestParityPath_CallsNoChainArithmetic`). Paket dışındaki okuyucular (M17-31'in görüntüsü, M17-33'ün çapası, M17-34'ün grid'i) aynı
  üç adı kullanır, `parity.Compute`'u doğrudan çağırmaz (üçüncü göz B1).
- **Anahtarın dağıtımı** taranır (üçüncü göz B3): `internal/config` dışında her `<x>.Parity.On` (argüman, doğrudan çağrı, metot değeri) ve
  her `config.ParitySwitch` anılışı bir satırdır; bugün yalnız `cmd/tappa/main.go`'nun iki bağlantısı (`records.UseParity`, `void.New`).
- **CSV ve anomali parity'de** (B2, B4): dosyanın *Attribution* satırı ekranın iş günü cümlesidir; *Closed too late* ve *Checkouts that
  began earlier* satırları parity dosyasında yoktur (parity gününde ikisi de hesaplanmaz); maskelenmiş açık giriş sayısı parity yolunda
  okunmaz (0); zincirin kopyası iptal edilmiş kaydı dış sorguda ve LATERAL'da dışlar.
- **Sayılabilir küme** tek sorgudadır (`db/queries/parity.sql` `ListCountablePunches`): ±24 sa genişletilmiş, iptal anti-join'i,
  practice ve yönsüz verdict'ler dışarıda, kapsam yüklemi sınırdan önce.
- **K1'in istisnası dördüncü okuyucuyu adlandırır:** Pass'in saatlik şeridi (`tapeAt`) varlık okuyucusudur ve yönle kalır; `floorAt`,
  uygulamanın varlığı ve `PredictDirection` gibi anahtarı sormaz.
- **Seçim 4'ün iptal tanımı:** zincirin beş sorgusu da iptal edilmiş kaydı dışlar.
- **Adlandırılmış bedeller:** kesim bugünkü çözümdü (`ListPeopleDayCutoffs`, M17-28'in tarihli kademesine kadar) — **kapandı:** M17-28'in
  devri `ledger.ParityCutoffs`'tur (tarihli satırlar, `dayread.Read`, D−2…D+4; birleşim sorgusu silindi; kişi başına bir ifade, DÜŞÜK,
  M17-37 ölçer — **kapandı 2026-12-24, `m17-batch-bdrows`:** kişi listesi tek ifadede, `dayread.ReadPeople`; adlandırılmış bedeli:
  `workhours.ReadWeek`'in tek okuması her çağıranda — kilit görüntüsü, gün penceresi ve sütun okumayan şube görünümü dahil — sahibi
  ayın penceresini kapsar; ifade tek, satır sayısı ayla büyür); reddedilmiş dakika
  ikinci bir motor koşusuyla ölçülür (bekleyen ve reddedilmiş punch aynı günde ayrı ölçülür); geç kalma zincirin tanımıyla kalır
  (dönemin anlarındaki her giriş bir varıştır).
- **Varlık ↔ parity farkı:** sayıcı ve ölçüm ürün dosyasındadır (`presencegap.go`: `presenceParityGap`, `presenceGapAt`); istekte
  çağrılmaz. Seed ölçümü CI'da koşar ve sayıyı loga basar (`TestPresenceGap_MeasuredOnTheFixture`); M17-37 sayıyı logdan okur, üretimin
  sayısı gölge ölçümdedir (üçüncü göz B6).
- **Üretim bağlantısı bu kartın değildir** (B6): `TAPPA_PARITY_TENANTS` hiçbir manifestte yoktur, `deploy/k8s` değişmedi; Secret'tan env'e
  bağlantı M17-37'nin üretim adımıdır. Hiçbir işletmenin anahtarı M17-28 birleşmeden açılmaz (kesim bugünkü çözümdür).
- **Adlandırılmış bedel — `EXPLAIN`:** `ListCountablePunches` ve iptal anti-join'li `ListWorkedShiftEvents`'in planı bu kartta ölçülmedi
  (yerel veritabanı koşusu yok); seed'deki okuma M17-37'dedir.

## M17-28 uygulama notu (2026-12-22)

Uygulama: tarihli iş günü (K2). Dalda (`m17-28-work`); kart varsayılanı (a) ile yazıldı. **USER kararı (2026-12-22): Q100 = (a)** — o günün birim ataması; geçmiş günler kaymaz. M17-28 ve M17-31 birleşebilir. Migration **00160** (`deploy/README.md` *"M17-28"*).

1. **Üç append-only tablo, yalnız başlangıç** (FD-13): kişi geçmişi, istisna (NULL = geri çekildi, mezar taşı), kademe geçmişi
   (`tenant` | `location` | `department`; işletme düzeyi NOT NULL). Aynı başlangıca yeni satır `workweek.Resolve`'un kuralıyla kazanır;
   UPDATE yoktur. Aktör kemeri 00144'ün biçimidir (AFTER INSERT, yalnız `tappa_app` oturumu); öz-satır kemeri de **AFTER INSERT**'tir —
   kartın *"BEFORE INSERT"* cümlesinden adlandırılmış sapma: 00144'ün `leave_not_on_own_row` biçimi satırı yazıldığı haliyle okur ve
   aynı 42501'i verir; Go alan kapısı (`lockPerson`, `Set`'te `readOwnCard`) önce reddeder.
2. **Çözücü saftır** (`internal/domain/businessday`: yalnız stdlib + `workweek`, float yok): istisna › kişi geçmişi › departman › şube
   › işletme › 05:00; şube ve departman o günün birim atamasıdır (seçim 4, Q100 (a)). Çözücü 00064 sütunlarını **okumaz**; sütunlar
   aynadır (`Set` her düzeyde, `SetPersonFrom` bugüne değdiğinde). İstisna aynalanmaz — eski binary istisnayı görmez (adlandırılmış).
3. **Kovalama `workweek.BusinessDayAt`'tır** (seçim 6): pencere `[D @ H(D), min(D+1 @ H(D+1), D+2 @ H(D+2)))`; `min`, Santiago'nun gece
   yarısı boşluğunda kesim değişirken pencerelerin çakışmasını önler (ölçüldü). Fonksiyon d−1…d+3'ü sorar; dokunuşun okuması
   (`internal/domain/dayread`, tek ifade `ListBusinessDayRows`) d−4…d+4'tür, talebinki bir yıl geriye (`dayread.Claim`; daha eski
   çapalı talep *"iş günü yok"* — adlandırılmış bedel).
4. **Bayt bayt aynılık bir çöküşle korunur:** okuma penceresinin her günü tek değere çözülürse motora yalnız o değer gider (`Days` nil)
   ve ADR 0032 §A.3'ün sabit kesim algoritması aynen koşar. Ölçüldü: 2026'nın tamamı, 15 dakikada bir, beş bölge ve beş kesim — 876 000
   anda sabit ve gün başına tek değer aynı S ve Next'i verdi.
5. **Yazarlar** (`internal/domain/tenant/daycutoffhistory.go`): `SetPersonFrom` (bugün ya da geçmiş, gelecek yok; kişinin kendi değeri
   zaten buysa yazmaz — SDH-06), `SetException` (geçmiş, bugün, gelecek; geri çekme mezar taşı), `Set` her düzeyde bugünden itibaren
   tarihli satır + ayna + iz (`effective_from`, sahipte `self_decided`). Erim `businessday.HistoryReach` / `ExceptionReach`,
   D−1 eki `LockReach`; kilit kontrolü `DayCutoffs.lockCheck` kancasıdır ve M17-31'e dek nil'dir. Kanca bir `LockAsk` alır
   (incelemenin B1'i): tür (kişi / istisna / kademe), düzey, özne, kademenin şubesi, kişi, ilk gün, erim ve devralanlar. Kişi geçmişi ve
   kademe yazması ilk günün kesimi yükselince D−1'e uzar; istisna yalnız kendi günüdür (seçim 9). Hangi birim-haftaların denetleneceği
   M17-31'indir (seçim 11). Panel uçları
   `/admin/business-day/history`, `/exception`, `/exception/withdraw` — `mountWriting` ana grubu, `scopeHeadOffice`.
6. **Ekranın kişi dünyası** (seçim 8): `load` kişinin şube ve departmanını bugünkü birim atamasından okur; SQL artık şube ve departmana
   göre daraltmaz (`inherits` Go'da karar verir). İncelemenin B2'si ve B4'ü: dünyanın **bütün** değerleri de bugünün tarihli satırlarıdır
   (`ListDayCutoffWorldRows`, tek ifade) — işletmenin, her şubenin ve departmanın kademe geçmişi, kişinin kendi geçmişi; 00064 sütunları
   okunmaz. Ekran, devralanları (`Review.People` ile kilit kancasının `Heirs`'ı tek kümedir), kişi kartı, taşıma önizlemesi ve `Set`'in
   *"değer zaten bu"* karşılaştırması dokunuşla aynı çözücüyü okur; kaymış bir sütun aynı değerle kaydedilince satırını yazar. İstisna
   dünyada bir katman değildir (tek günü taşır; ekran bugünden itibarenki değeri söyler).
7. **Adlandırılmış bedeller.** Taşıma haftası sapması (ADR 0053 §3.3); bir kademe satırının adlandırdığı şube ve departman silinemez
   (RESTRICT); istisna aynalanmaz; talebin bir yıllık penceresi; `TRUNCATE tenants CASCADE` kapanışı 63 (sınır 66); M17-29'un `transaction_voids`'ıyla yığında 64. **İleri tarihli işe
   giriş** (incelemenin B5'i, güvenlik merceğinin ORTA 1'i, seçenek (b)): birimi olmayan bir gün, kişinin daha sonra başlayan bir birim
   satırı varsa **ilk yazılan** satırı okur (`businessday.UnitOn`: en küçük `created_at`, sonra en küçük id; yeniden incelemenin
   güvenlik DÜŞÜK'ü — en erken *başlayan* satır değil: işe girişten önce başlayan, sonradan yazılmış bir taşıma satırı deneme günlerini
   yeniden kovalardı) — gelecek Pazartesi işe giren kişinin bu haftaki dokunuşu yine o birimin şubesini okur, bugünkü profil sonucu geri
   gelir, geçmiş kaymaz (o gün hiç birim çözmüyordu). Kalan tek artık: **konumu olmayan departmanlı eski satır** (profilde `department_id` dolu, `location_id` NULL); 00127
   ona birim yazmadı, çözücü departmanını okumaz (eskiden sütunların birleşimi okurdu). Ürün böyle satır artık üretmez.

## M17-31 uygulama notu (2026-12-22)

Uygulama: hafta kilidinin **DB ve domain yarısı** (dal `m17-31-work`, M17-28 ve M17-29'un üstünde). Migration **00161** (olay
`work_week_locks`, görüntü `work_week_lock_days` / `work_week_lock_people`, kemerler, `tappa_hr_week_open`) ve **00162** (`transactions`
kemeri, ayrı dosya — sıcak tablo kuralı); `deploy/README.md` *"M17-31"*. Sorgular `db/queries/worklock.sql`; paketler
`internal/domain/worklock` (Hold, Lock/Unlock, StateOf, PreLock, CutoffCheck) ve `internal/domain/workhours` (birim × hafta satırları,
`Rows`); ortak dil `internal/domain/tenant/unitweek.go` (`UnitWeek`, `HeldWrite`, `WeekBelt`, tüketici arayüzü `WeekHolder` —
`tenant` `worklock`'u import edemez).

1. **Anahtar ve beyan tek ifadedir** (seçim 6): `Hold` işlemin ilk ifadesidir — `lock_timeout` 5 sn'ye bağlanır, birim anahtarları
   (`'hr-unit:'||tenant||':'||lokasyon||':'||departman|-`) bayt sırasıyla **paylaşımlı** alınır ve aynı ifade `tappa.hr_unit_weeks`'i
   yazar, sonra eski `lock_timeout` geri konur. `Hold` reddetmez; kilitli kümeyi döndürür, yazarın kendi adımı reddeder. 55P03 →
   `ErrUnitBusy` (503). Beyanı yalnız `worklock` yazar (redline **R5g**).
2. **`HeldWrite`**: kümeyi kendi işleminde ön okur, `Hold`'dan sonra yeniden okur; küme kaydıysa bir kez yeniden dener, ikincide
   `ErrUnitChanged` (409). Durdurulan her yazar onunla açılır: manuel (`WithinWeeks`), talep kararı, inceleme, iptal (tekli ve toplu —
   satır sınıfı `failed: week locked`), izin Mark/Confirm/gerçek iznin Cancel'ı/Decide, `Staff.Move`. Hafta adımı kapsamdan (ve ADR
   0037'nin öz-karar kapısından) **sonradır**: kapsam dışı satır yine 404'tür. `Staff.Add` ve plan yazmaları anahtar almaz.
3. **Dokunuş beklemez** (§4.6): 00162 `WHEN (NEW.channel = 'manual')`; tap yolu `worklock`'u, `'hr-unit:'`'ı ve beyanı anmaz (tarama
   `TestLockOrder_TheTapWaitsOnNoUnitKey`). Kilitli haftadaki dokunuş yazılır ve geç sayaca düşer (`StateOf.Late`).
4. **Kilitleme** (seçim 10): yalnız merkez (`permission.ActWeekLock`), işletme anahtarı açık **ve** görüntünün dikişi (`Freezer`) bağlı
   olmalı; aksi `ErrNotAvailable`. Kilitleyen anahtarı **özel** alır (yöneticinin yazmalarını bekler), olay + görüntü + `week.locked`
   iz satırı tek işlemdir; zaten kilitli `ErrAlreadyLocked` (yazmaz). Açma tek adım (`week.unlocked`), görüntü kalır.
5. **İş günü yazarları kaba** (seçim 11): `CutoffCheck` M17-28'in `LockAsk`'ını alır (M17-28 incelemesinin B1'i) ve 00161'in kemeriyle
   aynı kümeyi denetler, D−1 haftasından itibaren ve erimin sonu sınırlamadan: kişi geçmişinde yalnız kişinin kendi birimleri (o Pazartesi
   ev birimi ve sonra taşınacağı birimler), departman kademesinde yalnız o `(lokasyon, departman)` birimi, şube kademesinde o lokasyonun
   birimleri, işletme kademesinde bütün birimler; istisnada kendi gününün haftası ve gün Pazartesi ise önceki hafta, her biri o haftanın
   Pazartesi ev biriminde. *"İşletmenin bütün birimleri"* kolu yalnız işletme kademesindedir. Anahtar almaz (kişi kilidi altında okur) —
   adlandırılmış sapma; kemer aynı kümeyi reddeder.
6. **M17-32'yi bekleyenler:** `Freezer`'ın gerçek rakamları (`TODO(M17-32)`; o zamana dek `Lock` = `ErrNotAvailable`), PreLock'un 5–7.
   maddeleri, `worklock.Figures` okuyucusunun çizimi. Panel cümleleri (inceleme, manuel, talep reddi) M17-34'ündür; bugün erişilemezler
   (kilit olamaz), yalnız `ErrUnitChanged` `writeFailed`'a düşer. **M17-34'te teslim edildi** (2026-12-22, M17-31 üçüncü göz B5): kilit
   öncesi listenin fragmanı, kilit/açma rotaları ve `cmd/tappa/main.go`'nun kablolaması (`worklock.New`, `CountLeave`) — bu dalda
   yoktur; `origin/m17-34-work`'te `internal/handler/workhours.go`, `internal/handler/weeklock.go`, `main.go:1009-1014`.
7. **Adlandırılmış bedeller.** Geriye tarihli birim satırı reddi yalnız `tappa_app` oturumundadır (seed ve fikstür sahip olarak yazar);
   kemerin (c) kolu beyan etmeyen yazarda herhangi bir Pazartesi'de önceki hafta kilitliyse fazladan reddeder (ölçüldü); `RecordDay`
   iş günü satırı yoksa takvim gününe düşer (`TAPPA_BUSINESS_DAY_FROM`'a bakmaz); DETAIL birim id'lerini taşır, kişi taşımaz; birim
   testlerinin saatleri 2054'e kaydırıldı (28 yıllık takvim tekrarı — geriye tarih kemeri); `TRUNCATE tenants CASCADE` kapanışı 67,
   `probeLockTimeout` artık sayıdan türer.

## M17-34 uygulama notu (2026-12-22)

Uygulama: Work Hours grid'i (dal `m17-34-work`, tek commit; yığın M17-32 → M17-28'in birleşmesi → M17-31 → M17-34). Migration
yok; sorgular `db/queries/workhours.sql` (görüntünün günleri, kilitleyenin adı).

1. **Okuyucu ayrı bir pakettir** (`internal/domain/workhours/grid`): tek yolu (`ledger.ParityDays`, `ledger.CountableClass`) ve hafta
   kilidini çağırır; `workhours` ikisinin altındadır (ledger'ın testleri `manual` → `worklock` → `workhours.Rows`'a ulaşır, döngü).
   Grid'in tipleri ve `Rows`/`ReadWeek` `workhours`'ta kalır; panelin altında hiçbir paket `grid`'i import etmez.
2. **Tek okuma, iki koşu** (seçim 4, EW): kişinin ±24 sa genişletilmiş tam kümesi tek ifadedir (`ListCountablePunches`, `ScopeAll` —
   raporun kapsam yüklemi bu okuyucuda yoktur; kapı birim görünümde + kişi `Rows`'ta). Birim koşusu `UnitOf`'un birime düşürdüğü
   punch'lar, tam koşu ev kişisinin hepsi; elsewhere `tam(d) − kapsamlı(d)`, ≤ 0 gün yok. EW-01…05 saf testtir (`grid/elsewhere_test.go`,
   tek yoldan); kesim tek yolun kesimidir (aşağıda madde 6).
3. **Q70 biti yalnız görünümdeki kayıttan** (Y2a): `DayLabels` yalnız görünümdeki kayıtları döndürür; bit `ParityDays`'in `leave`
   argümanıdır ve yalnız ev satırında. `shifts.DayLabel`'a `Pending` eklendi (rozetin ⏳'ı; Shifts sayfası okumaz).
4. **Görüntünün tek hesabı** (ADR 0053 §2.2): `grid.Service` `worklock.Freezer`'dır — M17-31'in `TODO(M17-32)`'si; kilit anının
   rakamı grid'in çizdiği hesaptır. Kilitli haftada dakikalar görüntüden, rozet/halka/izin/kilit bayrağı canlı, aynı işlemde; görüntüde
   olmayan kişi canlı çizilir, işaretlenir ve footer'a girmez. Geç kayıt sayacının kuralı `workhours.Late`'tir (`worklock.LateCount` onu
   çağırır).
5. **Okuma sırası:** izin okuması işlemin son okumasıdır — başarısızlığı rakamları düşürmez (`LabelsFailed`) ve iptal etmiş olabileceği
   işlemde ondan sonra okuma yoktur; hesap bütün okumalardan sonra koşar. Satır tavanı `ledger.ReportEventCap` (aşılınca `TooMany`, rakam
   yok). Eş mekânın adı `holding_site_locations`'tan; kesilirse *"Elsewhere"*.
6. **Tek kesim okuyucusu** (üçüncü göz B2): grid ve görüntü kesimi `ledger.ParityCutoffs`'tan okur — Hours, Timesheet, CSV ve
   `/v1`'in okuduğu tek okuyucu. Okuyucunun kendisi M17-28'in tek yola devridir ve **ayrı commit'tir** (`refactor(ledger)`, M17-32
   notunun kapanan bedeli): bu kartın geri alınması bordro rakamını oynatmaz. Grid'in kanıtı `TestGridDB_B2TheGridAndHoursReadOneCutoff`
   (tarihli 10:00 ≠ birleşimin 05:00'ı; içerideki pozitif kontrol birleşimin kesimiyle saatin bir gün kaydığını gösterir).
7. **Q99 (b): yalnız işletmenin kendi lokasyonları; şube görünümünde eş mekân yok** (koordinatöre bildirildi; M17-04, GRP-1
   2026-12-09). Şube görünümünde tam koşuya eş mekân punch'ı girmez ve eş mekân adları okunmaz; kilitli haftada görüntünün elsewhere
   dakikaları merkezindir (eş mekân dahil), bu yüzden şube görünümü canlı, kendi mekânlarının kutusunu tutar — birim dakikaları
   görüntüden. Merkez ikisini de görüntüden alır (`TestElsewhere_Q99bABranchViewCarriesNoPartnerVenue`,
   `TestFromSnapshot_Q99bALockedWeekKeepsTheBranchsLiveBox`).
8. **Kilit öncesi listenin 5–7'si** grid'in hesabından (`worklock.DayFigures`, tüketici arayüzü; `grid.Service.OpenDays`, listenin
   işleminde, merkezin görünümüyle): punch'lı izin günü, inceleme uyarılı gün, ham sayısı 2'den ve 4'ten farklı ve bekleyeni olmayan gün
   (köşe rozetinin tonu — bekleyen gün (1)'indir). İzin okuması düşerse liste düşer. Onay sekiz maddeyi seçim 13'ün sırasıyla çizer.
9. **Seçim: punch izni yener** (Q70): bütün kayıtları bekleyen bir izin günü izin rozetinden önce `0h 0m` çizer — bir kayıt var ve
   bekliyor (`TestWorkHours_AnAllPendingDayDrawsItsEmptyBucketBeforeTheLeaveBadge`).
10. **Renkler Q97'nin tablosudur:** elsewhere kesikli `#1D4ED8` çerçeve ve yazı (içi hep kâğıt), bekleyen dolu `#B45309` daire ve beyaz
    rakam, tuhaf sayı 2 px `#B45309` çerçeve ve mürekkep rakam, inceleme halkası `#7C3AED`, normal rozet ink/70 ve 1 px `line`; amber
    yazı yalnız ziyaretçi etiketinde, kâğıt ve zebra zemininde. Yazı ≥ 4,5:1, yazı olmayan işaret ≥ 3:1 (`internal/brand/labels_test.go`).
11. **Tek sıralama** okuyucudadır (`sortRows`); sayfa satırları verildiği sırayla çizer. 44 px hedefler şablonda ve testte
    (`TestWorkHours_EveryPressTargetReserves44px`); sınıflandırılamayan kaydı olan satır *"Incomplete"* der.

## Faz E notu (2026-12-23) — fazla mesai kartlarının cevapları ve dayanakları

Plan: [m17-ik.md](../plan/m17-ik.md) M17-38 … M17-41, sorular T1–T23. Onay koordinatörün, kullanıcı adına, yalnız paylaşılan dal için
(2026-12-23); `main`'den önce kullanıcıya gösterilir. Kaynaklar yalnız bölüm numarasıyla anılır, metinleri kopyalanmaz. Her madde: cevap,
dayanak. Dayanağı ne bir kullanıcı kararı ne kaynağın bir bölümü olan öneri bu listeye girmez, kullanıcıya gider.

1. **T1 → (a)** uygunluk haftanın Pazartesi'sindeki ödeme tipiyle. HR-REF §1.2.4 (ödeme tipi dönem başınadır), §1.2.5 (kadro haftası
   Pazartesi'de kurulur; ay sonu kuralı ev birimi içindir), §4.4.2, §4.4.4; Ç1'in Pazartesi kuralı birim atamasıdır, ödeme tipine
   uygulanışı bu geleneğin genişletilmesidir. Ay ortası geçişte ödenen tutarı
   değiştirir; `main`'den önce kullanıcıya söylenir.
2. **T2 → (a)** deneme ve boş istihdam tipi uygunsuz. HR-REF §4.3.7, §1.2.8.
3. **T3 → (a)** kapalı neden listesi (`hourly`, `daily`, `no_pay_type`, `not_full_time`, `no_fixed_hours`; istisna `no_punches`).
   PAGES §C.8/3; HR-REF §4.3.7, §4.4.3, §1.2.4. Adlandırılmış sapma: HR-REF §4.5.3 ve MN-10 kısmi zamanlıya neden yazmaz.
4. **T4 → (a)** punch'lı ücretli tatil kredi verir. **Q89 (a)**, kullanıcı kararı 2026-12-21. Ödenen tutarı değiştirir; `main`'den önce
   kullanıcıya söylenir (`m17-ik.md` M17-38 *Cevaplar*).
5. **T11 → (a)** dönemsiz kişi `no_pay_type`. HR-REF §1.2.4.
6. **T12 → (a)** iki Fixed ayrı kalır, ipuçları adlandırır. HR-REF §2.6 (PD-05), §3.2.7, §4.3.7 (OT-07).
7. **T13 → (a)** grid ham ve işaretli değeri gösterir, bitmemiş ve kısmi haftada ipucu. HR-REF §4.4.3, §4.4.1, §4.4.2.
8. **T15 → (a)** Week dosyası Fixed Hours ve Overtime taşır (Overtime başlığı haftalık ve netlenmemiş olduğunu söyler), Custom taşımaz. HR-REF §4.4.4; PAGES
   §B.7. Adlandırılmış sapma: PAGES §B.7'nin sütun listesi. Ödenen tutarı değiştirmez.
9. **T16 → (a)** şubede Total, Fixed, Overtime sabit. PAGES §B.13; HR-REF §4.5.3.
10. **T18 → (a)** veri kalitesi uyarısı Overtime sayfasında. PAGES §C.8/4; HR-REF §4.7/15. Kart seçimi: kaynağın iki uyarısından biri;
    punch göndermeyen şube uyarısı backlog'da.
11. **T19 → (a)** merkez şube seçicisini işletmenin tamamı seçeneği dahil kullanır. Ç1 (kullanıcı kabulü 2026-12-09); HR-REF §4.6. Adlandırılmış sapma:
    kaynağın tek şube seçimi.
12. **T22 → (a)** Faz E öncesi kilitler kalır, yeniden kilitleme merkezindir. HR-REF §4.4.4; [ADR 0053](0053-calisilan-saat-kilidi-ve-parity-yayini.md).
13. **T23 → (a)** hesap kararları bu ADR'nin notudur. Bu ADR'nin konusu (kullanıcı kabulü 2026-12-09); CLAUDE.md §10.
14. **T7 → (a)** kilitli hafta görüntüden okunur, donmuş yükümlülükle (`owed_minutes`; kontrat değişikliği kilitli haftayı oynatmaz).
    Kullanıcı kararı 2026-12-24 07:05Z, koordinatör iletti; HR-REF §4.4.4, §4.7/13. Uygulama 00163 ve `grid.SnapshotWeeks`.
15. **T10 → (a)** uygunluk kilitte donar (`overtime_applies`, ev ve ziyaretçi satırında). Kullanıcı kararı 2026-12-24 07:05Z, koordinatör
    iletti. Biti kapalı, canlı nedeni olmayan kilitli hafta *"Not eligible — when the week was locked"* der (görüntü neden taşımaz).
16. **ADR 0053'ün Faz E notu** (M17-38 seçim 15) **kabul edildi** — kullanıcı kararı 2026-12-24 07:05Z, koordinatör iletti; not ADR
    0053'ün sonundadır.
17. **T8 → (a)** Faz E öncesi kilitlenmiş hafta (`figures_version` NULL) *"kilitten önce hesaplanmamış"*tır; ayın neti *"—"* ve haftayı
    yeniden kilitlemeyi söyleyen cümle (bordroya eksik net gitmez). Kullanıcı kararı 2026-12-24 07:05Z, koordinatör iletti; ADR 0053
    §2.2 (canlıya düşülmez). Uygulama `m17-t8-prelock` (migration yok).
18. **T21 → (a)** ayrı anahtar yok: Faz E, Work Hours anahtarı açık işletmede görünür; duyuru metni onaylandı. **Kullanıcı kararı
    2026-12-24 (duyuru onay), koordinatör iletti.** Metin İngilizce bloğun aynısıdır (`web/templates/pages/announcement.templ`); son
    paragraf T8 (a) cevabıyla doğrudur; T8'in kaydı `m17-t8-prelock`'ta. Başka bir cevapta metin yeniden onaya gider. Duyuru panel kabuğunun her
    bölümünde, Overtime sayfasının kapısıyla (`overtimeOn`) ve yalnız sahibe ve merkeze (`permission.HeadOffice`; kipi `locations` olan
    yönetici görmez); üyelik kapatana dek. Kapatma üyeliğin kendi tercihidir, yetki değildir: 00128'in tablosunda altıncı anahtar
    `announce.overtime`, değer `{"dismissed": true}` (migration **00165**; 00163–00164 aynı dalda, ondan önce). Tercih yazmaları gibi
    `audit_log` satırı yazmaz. Rota `POST /admin/announcements/overtime/dismiss`, sınıf serbest (sütun menülerinin emsali), ana yazma
    grubunda (askıda reddedilir). Çalışanın tap, sonuç ve aktivasyon ekranlarında yoktur.
19. **T5 → (b)** hafta, kişinin Pazar iş günü bittiğinde biter (ertesi Pazartesi'nin kesiminde). kullanıcı kararı 2026-12-24 07:05Z, koordinatör iletti. Adlandırılmış sapma:
    HR-REF §4.4.1'in takvim Pazar'ı.
20. **T6 → (a)** çalışılan dakika bütün lokasyonları ve eş mekânı sayar; şube görünümü merkezin tek rakamını görür, dökümü görmez.
    kullanıcı kararı 2026-12-24 07:05Z, koordinatör iletti; HR-REF §4.7/10. Adlandırılmış bedel: eş mekân sınırına (Q99 (b), GRP-1) bir süre sızar; adı, günü ve saati sızmaz.
21. **T9 → (a)** kredinin izni görünümsüz okunur, kişi başına tek sayı. kullanıcı kararı 2026-12-24 07:05Z, koordinatör iletti. Adlandırılmış istisna `leave/view.go`'nun
    başlığında; Y2a'nın ötesine bir sayı sızar, kayıt sızmaz.
22. **T14 → (a)** sınırlı ziyaretçinin Fixed ve Overtime'ı şubede *"—"*. kullanıcı kararı 2026-12-24 07:05Z, koordinatör iletti; Q99 (b)'nin en dar görünümü. Bedel: şube o
    ziyaretçinin fazla mesaisini görmez, merkez görür.
    Pazartesi'de ev birimi olmayan ziyaretçi de sınırlıdır (ev birimi görünümde değil). Shifts'in `limitedIn`'i bu ziyaretçiyi merkezde
    de sınırlar (ev birimi yoksa görünüme bakmaz: etiket, kontrat rakamı ve kart bağlantısı yok); Work Hours merkezde kimseyi
    sınırlamaz (`View.All`). Adlandırılmış bedel: kapsamı kişinin profil şubesini tutan şube yöneticisi, sınırlı ziyaretçinin kart
    bağlantısını kaybeder — kart kendi kuralıyla (`tenant.CardOpensIn`) açılırdı, iki sayfa da bağlantıyı sınırlı satıra çizmez.
23. **T17 → (a)** Overtime sayfasının hafta hücresi kredi günlerini tek, tipsiz bir sayı olarak yazar (*"2 credit days"*). kullanıcı kararı
    2026-12-24 07:05Z, koordinatör iletti; K6 (tip sağlık verisi söyler: yarım ücretli gün yalnız hastalıkta). Adlandırılmış sapma: kaynağın
    tipli dökümü.
24. **T20 → (a)** Overtime sayfasının özeti ve alt toplamı iki toplamdır: fazla mesai ve kesinti ayrı, birbirine netlenmez. kullanıcı kararı
    2026-12-24 07:05Z, koordinatör iletti. Adlandırılmış sapma: kaynağın tek işaretli toplamı; dayanağı yalnız kartın gerekçesi (bordro iki
    kalemi ayrı okur).

**Kullanıcı kararı bekleyenler:** yok. T5, T14 ve T20 koordinatörün onay listesindeydi ve oradan çıkarılmıştı (yukarıda
19, 22 ve 24):
- T5'in önerisi HR-REF §4.4.1'in açık takvim Pazar'ından kartın kendi gerekçesiyle sapar (üçüncü göz, 2026-12-23);
- T14'ünki kaynağa değil bir koordinatör kararına (Q99 (b), 2026-12-22) dayanır;
- T20'ninki yalnız kartın kendi gerekçesine dayanır.

## Faz E kapandı (2026-12-24, M17-41) — **kullanıcı kabulü bekleniyor**

> Kapanış koşusu CI 51594669019 (`3f79c9a5`) yeşil. Maddeler CI'da ya da adlı testle kanıtlı; kullanıcının kabulü gelince başlıktaki *"kullanıcı
> kabulü bekleniyor"* düşer ve yukarıdaki *"Faz E notu (2026-12-23)"* bu bölüme yerini bırakır (T23 (a)). Kontrol listesi:
> [m17-ik.md](../plan/m17-ik.md) M17-41.

Faz E'nin üç kartı (M17-38 … M17-40) ve kapanış kartı (M17-41). Migration'lar: M17-38 seçim 10'unki ve M17-39 seçim 6'nınki, ikisi de
genişletir — T7 (a) ve T10 (a) ile 00163 ve 00164 (`m17-t7-t10-snapshot`) ve 00165 (T21'in tercihi); son numara 00165 (bütün uzak dallar, 2026-12-24, yeniden ölçüldü). Uygulanmış hiçbir migration değişmez.

1. **Katalog.** `work_week_lock_people`'ın Faz E sütunlarının etkin yetkisi `privCatalogAllowed`'la sütun sütun aynı: 00163'ün altı ve
   00164'ün bir sütunu, SELECT ve INSERT (`TestWeekLock00163_TheReach`). CI 51594669019'da okundu.
2. **Append-only aile.** Kartların adlandırdığı iki migration yalnız `work_week_lock_people`'a sütun ekler (M17-38 seçim 10, M17-39
   seçim 6); görüntü append-only kalır (`TestAppendOnlyTablesAreNamedByBothScripts`). Faz E yeni tablo açmadı (00162–00165'te `CREATE TABLE` yok); append-only aile yirmi
   dört tablo (`transactions` ve restore-check'in *"the other 23 append-only tables"*'ı), iki betikte aynı.
3. **Geri alma.** İki `Down`: satırsızda temiz, `tappa_app`'le 42501, kendi sürümünün satırı varken kalıcı 55000
   (`TestWeekLock00163_TheDown`, `TestWeekLock00164_TheDown`); `deploy/README.md`'nin M17-38 / M17-39 bölümü. CI 51594669019'da okundu.
4. **Tek yol.** Motor yalnız M17-38'in okuyucusundan çağrılır (`TestOvertime_OnlyTheReaderCallsTheEngine`); Fixed yalnız okuyucudan
   (`TestFixed_ComesFromTheReaderAlone`), plan yalnız `shifts.PlannedMinutes`'tan (`TestPlanned_OnlyShiftsLaysThePlanOut`); Overtime
   sayfasının taraması M17-40'ındır. CI 51594669019'da okundu.
5. **Görünüm.** Şube görünümü Fixed ve Overtime'ı merkezin tek rakamıyla okur (T6 (a), T9 (a)), Planned ve Difference okumaz (T16 (a)
   sabit seti: Total, Fixed, Overtime); sınırlı ziyaretçi *"—"* (T14 (a)). Overtime sayfasında (M17-40) şube okuyucuyu merkezin
   cevaplarıyla çağırır. Eş mekânın adı, günü ve saati şubeye çizilmez (`TestGridDB_ABranchDrawsHeadOfficesFigures`,
   `TestGridDB_ALimitedVisitorsColumnsAreADashInABranch`, `TestOvertime_ABranchGetsHeadOfficesFigure`,
   `TestOvertimeRowsDB_TheVenuesWorkedArms`). CI 51594669019'da okundu.
6. **Goldenlar.** Holding'siz panel sayfaları bayt bayt aynı kalmalıdır (`TestHoldinglessPanels_AreByteIdenticalToTheGolden`,
   `TestHoldinglessViews_AreByteIdenticalToTheGolden`). Shifts'te değişen yalnız ipucu olmalıdır (T12 (a); `TestShifts_TheHeadersSayWhatTheyCount`,
   rakamlar `TestShifts_TheTwoViews`). CI 51594669019'da okundu.
7. **Kapsam.** `internal/domain/overtime` %100,0, `internal/domain/parity` %100,0 (M17-38 seçim 1'in %90+'ı; CI 51594669019'ın kapsam adımı, `continue-on-error`).
8. **Plan maliyeti.** Üç tohum ölçümü, rakamlar CI 51594669019'ın log'unda, adım *"The seed's query plans, printed"*: M17-38 Kabul 12
   38 kişi, 9 ifade, 44 ms, her ifade bir kez gönderildi; M17-39 seçim 10 34 satır, 17 ifade, 65 ms, her ifade bir kez gönderildi; M17-40 seçim 11 merkez satırları 47 satır, 7 ifade, 28 ms; en büyük şube 14 satır, 7 ifade, 8 ms; bütün sayfa durum 200, 16 ifade, 68 ms.
9. **Sorular — cevap ve kaydın yeri.**
   - Cevaplı (yukarıdaki *Faz E notu*, madde numarasıyla): T1 (1), T2 (2), T3 (3), T4 (4), T11 (5), T12 (6), T13 (7), T15 (8), T16 (9),
     T18 (10), T19 (11), T22 (12), T23 (13), T7 (14), T10 (15), T8 (17), T21 (18), T5 (19), T6 (20), T9 (21), T14 (22), T17 (23), T20 (24). Uygulandıkları kartlar: T1–T4, T11 → M17-38; T12, T13, T15, T16 →
     M17-39; T18, T19 → M17-40; T22, T23 → M17-41; T7, T10 → M17-38 ve M17-39 (`m17-t7-t10-snapshot`); T8 → M17-38, M17-39, M17-40
     (`m17-t8-prelock`); T21 → M17-41 (`m17-t21-announce`); T5, T6, T9 → M17-38, M17-39,
     M17-40; T14 → M17-39; T17, T20 → M17-40 (`m17-t17-t20-page`).
   - **Bekleyen:** yok.
   - Her cevap geldiğinde kaydı buraya, dayanağıyla (kullanıcı kararı ya da kaynağın bölümü) girer; dayanaksız öneri girmez.
10. **ADR 0053.** Faz E notu (görüntünün şeması, M17-38 seçim 15) **Kabul edildi** — kullanıcı kararı 2026-12-24 07:05Z, koordinatör
    iletti; not ADR 0053'ün sonundadır (*"Faz E notu (M17-38, M17-39; 2026-12-24)"*).
11. **Yayın.** Biçim T21 (a), duyurunun metni onaylı (kullanıcı kararı 2026-12-24 (duyuru onay), koordinatör iletti; *Faz E notu*
    madde 18); kod `bb42a233` ile indi, migration 00165 — CI 51594669019'da okundu. T22 (a)'nın sayımı (üretimde Faz E öncesi kilitli
    birim-hafta, işletme başına, adsız ve kimliksiz) kullanıcı adımıdır; komut `deploy/README.md`'de, `TestT22CountDB_TheBlockCountsPrePhaseELocksAndNamesNoBusiness` ile
    sınanmış, kendi işleminde 2 sn kilit beklemesi ve 60 sn ifade sınırıyla (`cf05f86c`).
12. **Sevk.** Faz C'nin gerekçesi (kişisel veri kapısı, M16-61, Q13) `main` öncesi yeniden ölçülür (kullanıcı adımı,
    `main-oncesi-adimlar.md`); kapalıysa Faz E de `main`'e alınmaz.
13. **Devir.** Faz F'nin devir notları okundu (2026-12-24): A–E'nin bıraktığı maddeler ADR 0054 taslağının §5'inde (`m17-42-decisions`);
    dokuzunun yeri yoktur ve kartı önerilmiştir, dağıtımı M17-42'nindir.

Büyük testler CI 51594669019'da bir kez koştu. Güvenlik denetimi: Faz D PASS `59501ee7..edeb9b84`, Faz E ONAY `edeb9b84..e94c7186` +
PASS `e94c7186..3f79c9a5` (2026-12-24; bir DÜŞÜK — T22 bloğunda zaman aşımı — bu commit setinde kapandı, `cf05f86c`); sonuçlar `state.md`'de.

## Not — M17-43 (2026-12-24): `/v1` birim satırı yazarı (migration 00167)

- **`employee_unit_assignments.source`'a `api` girdi.** Sütunun varsayılanı `/v1` koşucusunun işaretinden türer
  (`tappa.admin_actor_source = 'api'` → `api`, yoksa `panel`); `tappa_app`'e `source` sütun yetkisi verilmez, panel
  yolu `api` yazamaz, uygulama yazarsız `backfill` yazamaz. 00127'nin CHECK'i (`panel` ⇔ `created_by` dolu)
  değişmeden `api` satırının yazar adlandırmadığını söyler; anahtarın kimliği izdedir (K-23).
- **00161'in kemeri:** sonraki `api` satırları geri tarihlenemez (`source IN ('panel', 'api')`); kişinin **ilk**
  `api` satırı kendi haftasından itibaren, üst sınırsız sınanır (`p_onward`). Yazar ilk satırı istenen başlangıçta
  ya da sonrasında kilitli en geç haftanın ardından gelen Pazartesi'ye kırpar.
- **Kilit sırasının adlı istisnası:** `/v1` koşucusunun işareti, süresi geçmiş satır silmesi ve idempotency talebi
  birim anahtarlarından önce gelir (ADR 0028 §8); envanter testinde adıyla durur. ADR 0054'ün notu, o ADR bu ağaca
  geldiğinde yazılır.

## Faz F kapandı (M17-48) — **kabul edildi — USER 2026-12-26**

> Taslak 2026-12-25; kabul USER 2026-12-26 (M17-48 satır 14). Kapanış koşusu CI 51840300637 (`842f8c98`, ortak dal) yeşil; iki iş koştu, atlanan yok (M17-48 satır 1). Maddeler CI'da ya da adlı testle kanıtlandıkça doldurulur;
> kullanıcının kabulüyle başlıktaki *"taslak — USER kabulü bekler"* düştü. Kontrol listesi: [m17-ik.md](../plan/m17-ik.md) M17-48.

Faz F, D6 hariç: M17-42 (00166), M17-43 (00167), M17-46 (00168), M17-53, M17-47q, M17-44 (00173, 00174) ve M17-45 (00175). M17-47'nin
kodu (00176) ve 30 Aralık cevabına bağlı dört kart (M17-44b, M17-54, M17-55, M17-56) bu kapanışın dışındadır (M17-48 S1, S2). Son
numara 00175 (bütün uzak dallar, 2026-12-25, yeniden ölçüldü). Uygulanmış hiçbir migration değişmez.

1. **Katalog.** Yeşil CI koşusunun katalog testi kanıttır (koordinatör kararı, 2026-12-25): CI 51836150446 (`842f8c98`).
2. **Rota envanteri ve askı.** CI 51836150446.
3. **Tap yolu.** S2'de değişmez; tablolar ve tap goldenları CI 51840300637'de aynen geçti.
4. **Goldenlar.** İki bayt aynılığı testi CI 51840300637'de yeşil.
5. **OAuth kapsamları.** Beş onaylı, beş bekliyor; `weeks:write` M17-47 ile (M17-48, *"Kapsamların durumu"*).
6. **Geri alma.** Down testleri ve gövde zinciri CI 51840300637'de yeşil.
7. **Migration numarası ve deploy.** Ayırma tablosu yeniden ölçüldü; *"Faz F — deploy günü"* 00122–00175'i taşır.
8. **Plan maliyeti ve kapsam.** CI 51840300637'nin günlüğü (M17-48, *"Plan maliyeti"*); `internal/domain/overtime` ve
   `internal/domain/parity` %100,0.
9. **Güvenlik denetimi.** tappa-security-auditor, `3f79c9a5..842f8c98`, ONAY (2026-12-25); bir DÜŞÜK (bekleyen kapsam SQL'de değil
   Go'da: `op_register_oauth_client` ve `op_set_oauth_client_scopes` bekleyen kapsamı SQL'de kabul eder) `m17-pending-sql-pin` (kaynak taraması testi; lens ONAY (yeniden inceleme), parti 14'te; iki DÜŞÜK (Y1, Y2) `m17-pending-sql-pin-2`'de; LOW-2 (tarama kökleri) `m17-pending-sql-pin-3`'te, parti 15).
10. **Kişisel veri.** U7 cevaplanmadı; (b) yürürlükte, tarama değişmedi; U7 tipi açarsa yeniden açılır.
11. **Devir.** T332–T335 (`docs/backlog.md`).
12. **Sevk.** Q13 kapısı kapalı; M17 — Faz F dahil — `main`'e alınmaz. Üretim pilotu ve H1–H4 kullanıcı adımıdır (M17-48 satır 21).

## Not — M17-56 (2026-12-26): çalışanın kendi izin isteği (migration 00180)

- **Kullanıcı kararları (U5, 2026-12-26).** Tarayıcıda My hours'un yanında ayrı bir sayfa (`/me/leave`); yalnız yıllık, ücretsiz
  ve day off istenir (U5-b — hastalık ve doğum sağlık verisidir); ret yalnız *"Not approved"* der, gerekçeyi asla (U5-a);
  uygulama rotası yok (U5-c); işletme askıdayken istek yok (U5-d); isteğin kendi işaret yazarı (U5-e).
- **İstek bir kayıttır.** `leave_records`'a `origin='employee'`: `pending` doğar (§4.6 — türün `requires_approval`'ı ne derse
  desin), yazar adlandırmaz (`created_by` NULL; CHECK: `(origin = 'employee') = (created_by IS NULL)`), türü üçten biridir.
  Karar var olan karar yolundan (Decide) verilir; bekleyen blok `LEFT JOIN` ile yazarsız satırı okur ve *"Requested by the
  employee"* der.
- **İşaret: `tappa.leave_requester` (işlem yerel).** İsteğin işlemi doğrulanmış oturumun kişisinin id'sini yazar; 00180'in
  aktör kemeri `employee` satırını işaretin satırın kişisine eşit olmasına **ve** `tappa.admin_actor`'ın boş olmasına bağlar;
  işaret taşıyan işlemde panel yazması reddedilir. Tek ürün yazarı `internal/domain/leave/request.go`'dur (redline R5d'nin
  devamı; R5e'nin ad listesinde). 00126'nın kuralı: Up, işareti adlandıran rol ya da veritabanı varsayılanını reddeder.
  **`tappa.admin_actor_source` neden genişletilmedi:** 00132, 00135 ve 00137 boş olmayan her kaynak değerini sistem yazarı
  sayar; `'employee'` kaynağı o üç kemeri geçerdi.
- **Dört göz: `requester_link`.** Kişinin panel girişi (ADR 0037) isteğin anında, kişi satırının paylaşımlı kilidi altında
  dondurulur; dört göz canlı bağı değil sütunu okur (sonraki bir Unlink dört gözü kaldırmaz). İstek anında bağı olmayan kişinin
  isteğine her merkez girişi karar verebilir (adlı bedel: kendini o satıra sonradan bağlayan, dört gözsüz karar verir).
- **Yazarın yeri.** Yazar `internal/domain/leave/request.go`'dadır, `internal/handler/myleave/` yalnız HTTP'dir; `leave.Requester`'ı
  ürün kodunda yalnız `myleave` kurar (`TestNewRequester_IsCalledByTheStaffPageAlone`). U5-e'nin "yeni paket" sözünden küçük
  sapma: işaret yazarı yeni bir paket değil, izin domain'inin bir dosyasıdır (koordinatör kararı, 2026-12-26).
- **Linkler.** My hours ile `/me/leave` arasında karşılıklı link vardır (U5 EVET — *"My hours'un yanında ayrı bir sayfa"*; kartın
  *"U5'e bağlıdır"* koşulu); My hours §9'un tap ya da sonuç ekranı değildir.
- **Ufuk.** İstek en çok bugünden 18 ay sonrasına uzanır, bugün işletmenin saat diliminde (koordinatör kararı, 2026-12-26);
  dışarısı geçersiz tarih reddidir (`ErrBeyondHorizon`), kendi cümlesiyle. Kişi başına sınır yoktur.
- **Adlı bedeller.** Tap ve sonuç ekranından bağlantı yok (§9 ekranları bayt bayt aynı).
  Metinler USER-approved 2026-12-26 (text page) (her biri tek adlı sabit, `internal/handler/myleave/texts.go`). 00180, 00176–00179'dan sonra iner
  (`deploy/README.md` ayırma tablosu).
