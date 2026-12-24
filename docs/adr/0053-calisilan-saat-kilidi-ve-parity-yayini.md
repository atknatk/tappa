# ADR 0053 — Çalışılan saatin hafta kilidi, anlık görüntüsü ve parity yayın anahtarı (M17 Faz D)

- **Durum:** **Kabul edildi (2026-12-22)** — koordinatör, kullanıcının verdiği yetkiyle; kullanıcı bilgilendirilir ve kararı yeniden
  açabilir. Önerildi: 2026-12-22. Aynı gün cevaplanan sorular: Q73 (b) — anahtar env/Secret işletme listesidir (`TAPPA_PARITY_TENANTS`),
  adım adım açılır, değer repoya yazılmaz; Q74 — `/v1/timesheets` alanları kalır, parity anlamları rehberde iki dilde yazılır; Q76 (a) —
  şube anında iptal eder. M17-29'dan itibaren kartların kabul kapısı kalktı.
- **Tarih:** 2026-12-22 · **Plan:** [m17-ik.md](../plan/m17-ik.md) Faz D · **Dal:** açılış `m17-fazd-open`, kartlar M17 dalında
- **Üst karar:** [ADR 0052](0052-ik-modulu.md). Bu ADR onun **Ç5**'ini (hafta kilidi, anlık görüntü, kilit öncesi liste) ve **§6**'sını
  (yayın) uygular; K1–K6'yı ve Ç1–Ç7'yi değiştirmez. ADR 0052 §5.5 *"Faz ADR'leri"* ve plan *"Migration ve ADR numaraları"* bu ADR'yi
  Faz D'nin kendi ADR'si olarak öngörür (numara 2026-12-22'de bütün yerel ve uzak dallarda ölçüldü: son ADR `0052`).
- **Kaynaklar:** HR-REF §4.1.4, §4.4.4, §4.6, §4.7/10, §4.7/13 · PAGES §B.6, §B.12, §B.13, §B.14/1–2. Belgeler repoda yoktur (depo
  public); kurallar Tappa'nın gereksinimi olarak yeniden yazılır, bölüm numarasıyla anılır.
- **İlgili:** CLAUDE.md §4.3, §4.5, §4.6, §5, §6, §7 · ADR 0006 · 0009 · 0025 · 0027 · 0032 · 0037 · 0046 · 0048 · M15-05'in kilit
  değişmezi · Q64, Q73, Q74, Q76, Q96.
- **Atıf kuralı:** `file:line` atıfları `bd3146a9`'a göredir. Ölçümler kartlarındır; bu ADR ölçmez.

---

## 1. Bağlam

ADR 0052 Ç5 üç şey ister: birim × ISO hafta başına elle konan bir kilit; kilit anında rakamların dondurulduğu bir görüntü; kilitten önce
gösterilen bir liste. Ayrıca kilidin **tap yolunu hiçbir zaman bekletmemesini** ve kilitli haftaya gelen dokunuşun yazılmasını (CLAUDE.md
§4.6). Kaynağın kilidi bir satırdır, açmak satırı siler ve rakamları dondurmaz (HR-REF §4.4.4); kaynak bunun bir eksik olduğunu kendisi
söyler ve görüntüyü önerir (§4.7/13, PAGES §B.14/1).

ADR 0052 §6 parity'ye geçişin işletme başına tek bir anahtarla olmasını ve bütün okuyucuların anahtarı aynı fonksiyondan sormasını
öngörür, biçimini açık bırakır (açık konu 10 = Q73).

Bu ADR, bunların Tappa'daki **depolama ve kilit sınırı** kararlarıdır: hangi tablolar, hangi satırlar, hangi advisory kilit, hangi sıra,
hangi yazmalar. Bunlar yeni bir güvenlik sınırıdır (eşzamanlılık ve tap yolunun bekleyememesi), bu yüzden ayrı ADR'dir.

## 2. Karar

### 2.1 Kilit bir olay kaydıdır

- Kilit **append-only bir olay tablosudur**: işletme, birim (`location_id`, isteğe bağlı `department_id` — ADR 0052'nin M17-08 uygulama
  notundaki birim çifti), `week_start` (Pazartesi olduğu DB'de denetlenir), olay (`lock` | `unlock`), aktör (`NOT NULL`,
  `(aktör, tenant_id) → admin_users` bileşik FK), an (yalnız DB varsayılanı `clock_timestamp()`; `tappa_app` yazamaz).
- Birim-haftanın durumu **en yeni olaydır** (an, eşitlikte id). Açmak satır silmez; bir `unlock` olayı yazar (ADR 0009 deseni; kim, ne
  zaman açtı geçmişte kalır).
- Kilitli haftayı kilitlemek ya da açık haftayı açmak **satır yazmaz** (kaynağın *"idempotent"*i, HR-REF §4.6).
- **Her hafta kilitlenebilir**, bitmemiş ve gelecek haftalar dahil (ADR 0052 Ç5, kullanıcı onaylı 2026-12-09).
- Kilitlemek ve açmak yalnız merkezindir (`permission.ActWeekLock`; sahip ve kipi `all` olan yönetici). Kural iki katmandadır: rota
  sınıfı ve domain'in kapısı. DB kemeri aktörü ister (00127 biçimi).
- Kilit kişiyi **ev birimiyle** bağlar: kişinin haftanın Pazartesi'sindeki atanmış birimi (`UnitsOn`, M17-08) kilitliyse o kişinin o
  haftadaki işleri kilitlidir. Ziyaretçi satırı görüntülenen birimin kilidiyle salt okur olmaz; ev birimi başka bir birimin grid'inde de
  salt okurdur (PAGES §B.6). Birimsiz kişi kilitten etkilenmez (HR-REF §4.4.4).
- Bir punch'ın haftası **okuma anı iş günüdür** (M17-28'in çözücüsü): Pazartesi 03:00 çıkışı önceki haftadır.

### 2.2 Anlık görüntü yalnız sayı taşır

- Her `lock` olayı aynı işlemde birimin görünümünün bir **görüntüsünü** yazar: append-only çocuk satırları, kilit olayına bağlı.
- Görüntünün içeriği:
  - kişi × gün: birimin kapsamındaki çalışılan dakika (scoped); ev satırında elsewhere dakikası;
  - kişi × hafta: haftanın toplamı ve görüntünün okuduğu ham satır sayısı (`rows_seen`, §2.3'ün girdisi).
- Faz D'de izin kredisi yoktur (Q92 (a); kredi M17-38'in), bu yüzden Faz D görüntüsü kredi veren izin günü sayısı **taşımaz**; Faz E
  (M17-38) onu tipsiz bir sayı sütunu olarak ekler.
- Görüntü **izin tipini, ret ya da iptal gerekçesini, adı, kodu taşımaz.** Gerekçe: izin tipi sağlık verisine yakındır (ADR 0052'nin
  M17-20 uygulama notu); görüntüde tipin olması onu kişisel veri kapısına (M16-61, Q13) ve ops rollerinin geri alma listesine sokardı.
  Faz E'nin eklediği kredi sayısı da tipi bilmeden kilitli haftanın Fixed'ini dondurmaya yeter.
- Kredi sayısı, planlı dakika ve Fixed / Overtime sütunları Faz E'nindir (M17-38, M17-39). Faz E görüntüye sütun ekler; Faz D'de alınmış bir görüntüde
  o sütunlar yoktur ve okuyucu onları *"kilitten önce hesaplanmamış"* diye gösterir — sessizce canlı rakama düşmez.
- **Kilitli haftanın tek kuralı.** Kilitli birim-hafta açılana dek grid, dışa aktarım ve kişi kartının tablosu **rakamları görüntüden
  okur.** Görüntüde olmayan ama kilitten sonra ham satırı gelen kişi (kilitten sonra kadroya giren, ilk punch'ı geç gelen ziyaretçi) canlı
  rakamla, *"kilitten sonra"* işaretiyle çizilir ve **kilitli toplama girmez**: grid'in footer'ı ve dosyanın *Total*'ı kilit anının
  toplamıdır; dosya böyle kişileri tablonun altında ayrı bir bölümde verir. Kişi kartının tablosu kilitli haftanın günlerini görüntünün
  kişi × gün satırından okur. Canlı kalanlar (PAGES §B.6 ve HR-REF §4.4.4'ün
  *"canlı göstergeler"*i): satırın kilit bayrağı; köşe rozetleri (ham ve bekleyen sayı, ≠ 2/4); inceleme uyarıları ve Q70 işareti; izin
  rozetleri; gün modalının punch listesi; geç kayıt sayacı (§2.3).
- Yeniden kilitlemek yeni bir görüntüdür; eskisi tabloda kalır, okunan en yeni `lock` olayınınkidir.

### 2.3 Geç kayıt görünür

- Kilitli bir birim-hafta için sayaç **kişi başına** toplanır: Σ max(0, canlı ham satır(p) − `rows_seen`(p)); görüntüde olmayan bir
  kişinin birime düşen bütün ham satırları geçtir. Görüntü kişi başına bir `rows_seen` sayısı taşır: punch satırları tek ifadede okunur
  ve `rows_seen` o ifadenin kişi başına satır sayısıdır. Ham küme sayılabilir kümenin tanımındaki ham kümedir (plan FD-10): her kanal,
  bekleyen ve reddedilmiş `flag` dahil; `reject`, `ignored`, practice ve iptal edilmiş satır sayılmaz (saate hiç girmeyen satır
  *"geç kayıt"* sayılmaz). Kapsam, kişi kümesi ve punch'ın birimi grid'in tek fonksiyonudur (plan M17-31 seçim 4).
- *"`created_at`'i kilit olayından sonra"* ölçütü **elendi** (plan M17-31 ölçtü): bir dokunuşun `created_at`'i işleminin başlangıcıdır
  (`now()`). Kilidin okumasından önce başlayıp sonra commit eden bir dokunuş ne görüntüye ne sayaca girerdi. `transactions` değişmez,
  iptal satır silmez ve ev kişisinin haftasını değiştirebilecek her yazma kilitlidir; fark bu yüzden tam olarak görüntüden sonra gelen
  satırlardır. **Ziyaretçinin iki kenarı (adlandırılmış bedel, §3.3):** ziyaretçinin satırı kendi (kilitsiz) ev biriminin iş günü
  yazmasıyla haftaya girebilir (sahte bir geç kayıt sayılır) ya da haftadan çıkabilir (kişi başına alt sınır negatif farkı keser, ama
  aynı kişinin gerçek bir geç kaydını maskeleyebilir).
- Sayı canlı hesaplanır. Bant ve dışa aktarım *"N records arrived after the lock"* der (metin M17-31'de, panel dilidir). Sayı satır,
  kişi adı ya da saat taşımaz.
- Gerekçe ADR 0052 Ç5'tir: kilit hiçbir hafta için *"artık kayıt gelmez"* demek değildir (çevrimdışı kuyruk 72 sa, holding dokunuşu,
  onaylanan talep); dürüst olan sayıyı göstermektir.

### 2.4 Birim kilidi ve kilit sırası

- **Anahtar.** Birim başına ad önekli bir advisory kilit:
  `hashtextextended('hr-unit:' || tenant || ':' || location || ':' || coalesce(department::text, '-'), 0)`. Tap'in öneksiz kişi
  anahtarıyla (`"<tenant>:<employee>"`, `db/queries/transactions.sql` `LockEmployeeForTap`), `'shift-plan:'` ve `'leave:'` ad
  alanlarıyla çakışmaz.
- **Yazma.** Kilit kontrolü yapan her yazma (§2.5), etkilediği **her** birimin anahtarını **paylaşımlı** alır
  (`pg_advisory_xact_lock_shared`), birim anahtarının bayt sırasıyla (`tenant.Unit.Key()`), işlemin **ilk ifadesi** olarak —
  `Actor.Mark`'tan, kişi kilidinden, herhangi bir INSERT, UPDATE ya da `FOR …` okumasından önce. Kontrol ve yazma aynı işlemdedir.
  Birimi bilmek için gereken düz (kilitsiz) okuma anahtardan önce yapılabilir; anahtardan sonra yeniden okunur ve değiştiyse yazma
  yeniden denenir ya da reddedilir (kart seçer). Anahtarları alan fonksiyon kilitli birim-haftaların kümesini **döndürür, reddetmez**:
  her yazar reddi kendi ifşa adımında uygular (kapsamdan sonra; kapsam dışı satır kilitli haftada da var olmayan satırla aynı cevabı
  alır); DB kemeri INSERT'te yine reddeder ve INSERT bütün Go denetimlerinden sonradır. Anahtar beklemesinin süre sınırı yalnız anahtarları alan ifadeye uygulanır ve sonra
  geri alınır; sonraki beklemelerin sınırı değişmez ve onların zaman aşımı *"biri haftayı kilitliyor"* diye adlandırılmaz.
- **Kilitlemek / açmak** aynı anahtarı **özel** alır. Bu işlem hiçbir kişi kilidi, `FOR UPDATE` / `FOR NO KEY UPDATE`, feed sayacı ya
  da tap'in kilit envanterindeki (plan M17-31) hiçbir kilitle çakışan kilit almaz; görüntüyü kilitsiz okur (MVCC). Böylece
  *tap → kişi kilidi → birim kilidi* zinciri oluşmaz ve **tap hiçbir birim kilidini beklemez.**
- **Sıra:** birim anahtarları → `'shift-plan:'` (yalnız plan yazmaları; §2.5'e göre onlar birim anahtarı almaz) → `'leave:'` →
  `'punch-decision:'` → tap'in kişi kilidi (manuel ve talep yolu) → satır kilitleri. Talep onayı kişi kilidini bugün `manual.Recorder.Within`
  içinde ilk ifade olarak alır; `Within`'e kilitten **önce** çağrılan bir kanca eklenir ve birim anahtarları ile çapanın `'punch-decision:'`
  anahtarı orada alınır (plan M17-31 seçim 9). `'punch-decision:'` kayıt başına bir anahtardır
  (`'punch-decision:' || tenant || ':' || transaction_id`). İptal, inceleme kararı ve talep onayı onu alır; böylece aynı kayıt üzerinde
  iptal ile onay birbirinin yokluğunu okuyup ikisi birden commit edemez (yazma çarpıklığı). Tap bu ad alanını hiç almaz. Toplu
  iptalde anahtarlar transaction id'nin bayt sırasıyla alınır (plan M17-29). Birden çok kişiye yazan işlem her ad alanının bütün anahtarlarını bir arada,
  kendi sırasıyla alır (ADR 0052'nin M17-15 uygulama notu, madde 1).
- **Değişen değişmez (adlandırılmış).** M15-05'in manuel kayıt ve talep yolundaki *"kişi kilidi işlemin ilk ifadesi"* değişmezi
  değişir: birim anahtarı ondan önce gelir. O değişmezin gerekçesi aynı kişinin satırlarının `created_at` sırasıdır (düzeltme ile
  dokunuşun sınıflandırması); birim anahtarı kişi kilidinden önce alındığında da kişi kilidi `created_at`'i belirleyen INSERT'ten önce
  kalır. Plan M17-31 bunu yeniden ölçer ve testle sabitler.
- **DB kemeri.** Her yazma yolunun tablosunda bir tetikleyici kilidi yeniden sorar: anahtarı `pg_try_advisory_xact_lock_shared` ile
  **beklemeden** dener (alamazsa — biri kilitliyor — reddeder) ve en yeni olayı okur (kilitliyse reddeder). Tetikleyici iş günü
  çözücüsünü SQL'de kopyalamaz. Go tarafı anahtarları alan ifadede kontrol ettiği birim-haftaları işlem yerel bir ayarla
  (`tappa.hr_unit_weeks`) bildirir; tetikleyici satırın birim-haftasının iki aday haftadan (takvim haftası ve bir önceki) birine
  düşüp bildirilmiş olduğunu doğrular. Ayarı ürün kodunda yalnız kilidin tek fonksiyonu yazar (plan M17-31; redline kuralı). İş günü
  geçmişi ve kademe yazmalarında, erim sınırlı olsa da, kemer kabadır: etkilenen birimlerin (kişi düzeyinde *D−1'in haftasından*
  itibaren her Pazartesi'nin ev birimi — geçmiş, bugünkü ve gelecek atamalar; kademede o kademenin bütün birimleri) *D−1'in haftası*
  ve sonrasındaki **her** kilitli birim-haftası bildirilmiş olmalıdır ve Go aynı kümeyi denetler; istisna tablosu kesin kümeyle; erimin gerçekte değmediği bir kilitli hafta da yazmayı reddeder (adlandırılmış aşırı ret, §3.3). Kemerin
  yardımcı fonksiyonu `SECURITY INVOKER`'dır; definer eklenmez. `transactions`'taki
  tetikleyici tanımda `WHEN (NEW.channel = 'manual')` taşır: tap INSERT'i tetikleyici fonksiyonuna hiç girmez (ADR 0052 Ç5).
- **Ölçü** (plan M17-31'in testleri): kilit özel tutulurken (1) eşzamanlı `nfc` / `qr` / `qr_live` INSERT'i, (2) aynı kişide bekleyen
  bir manuel yazma varken gelen dokunuş, (3) bir yönetici yazması birim kilidini beklerken aynı kişinin `employees` satırına gelen
  dokunuş, (4) bir onay birim kilidini beklerken aynı işletmenin — holding'de sahanın da — `ok` dokunuşu sınırlı sürede commit eder;
  55P03 yoktur.
- **Bedel:** bir birimde kilitleme ve açma, o birimin eşzamanlı yönetici yazmalarını görüntünün yazıldığı süre kadar bekletir.

### 2.5 Kilidin durdurduğu ve durdurmadığı yazmalar

- **Durdurur** (ADR 0052 Ç5'in listesi ve Tappa'nın ekleri): manuel kayıt; dokunuş ve manuel `flag` kararı; talep onayı ve reddi;
  iptal (tekil; toplu iptalde kilitli haftanın punch'ı satır başına *"failed"*, kalanı yazılır — HR-REF §4.2.3); izin `Mark`,
  `Confirm`, bekleyen ya da onaylı kaydın `Cancel`'ı, `Decide` (çok günlü kayıt hafta sınırını aşabilir: aralığın her haftası
  denetlenir); iş günü geçmişi, istisnası ve kademe yazmaları (**erimin tamamı**: bir sonraki kırılma noktasına dek, açıksa bütün
  gelecek haftalar — ADR 0052 K2); birim ataması yazan `Staff.Move` (atamanın Pazartesi'sinin haftası; eski ve yeni birim).
- **Durdurmaz:**
  - **tap yazmaları** — hiçbir kanal (CLAUDE.md §4.6);
  - **plan yazmaları** — replace-day'in dilim ve etiket kolu, haftayı kopyala, şablon uygulama. Work Hours kilidi planı kilitlemez
    (HR-REF §2.2); planın kendi zaman kilidi vardır (ADR 0052'nin M17-12 uygulama notu). Plan kökenli izin kaydı kredi vermez (Ç4) ve
    gerçeğe dönüşmesi (`Confirm`) kilitli haftada reddedilir. Bu yüzden plan yazmaları birim anahtarını **almaz**; plandaki M17-20
    kartının 4. seçimindeki *"M17-31'in birim kilidi gelince ikisinden önce o alınır"* cümlesi yalnız M17-22'nin izin yazarları içindir
    (plan Faz D *Liste düzeltmesi*). Kilit her haftaya, gelecek haftaya da konabildiği için DB kemeri de plan yazmasını geçirir: plan
    kökenli kayıt (`origin='shift_plan'`) ve `plan_entry_id`'li adım kemere girmez (plan M17-31 seçim 8);
  - **planlı kaydın iptali** (*Remove*; güncel durumu hâlâ `planned` olan kayıt — `Confirm` edilmiş kayıt değil) — kayıt plan etiketidir, kredi vermez; kilitli haftada reddedilen onu gerçeğe çeviren `Confirm`'dur;
  - **kişinin ilk atama satırı** (`Staff.Add`) — işe giriş haftası kilitli olsa da yazılır; ilk satır geçmiş haftaların hiçbir çözümünü
    değiştirmez ve kilitli haftanın görüntüsü kişiyi içermez (plan M17-31 seçim 12);
  - **yapılandırma** — İK ayarları, tatiller, izin tipleri, kontrat saati. Bunlar kilitli haftanın **canlı** rakamını değiştirebilirdi;
    görüntü onları korur (§2.2). Tatil yazmalarının kilidi durdurmaması bu yüzdendir.
- Kilitli haftadaki bekleyen kayıt (dokunuş `flag`'i, manuel `flag`, izin, talep) kilit açılana dek kuyrukta bekler.

### 2.6 Parity yayın anahtarı — karar Q73 (b) (2026-12-22)

- Bütün okuyucular anahtarı **tek fonksiyondan** sorar (ADR 0052 §6): panel raporu, anomali, CSV, `/v1/timesheets`, Saatlerim
  (tarayıcı ve uygulama), Work Hours, Overtime. Fonksiyon yapı alanı olarak enjekte edilir (CLAUDE.md §7); paket düzeyinde durum yoktur.
- **İptal anahtardan bağımsız görünür** (M17-29 güvenlik incelemesi, 2026-12-22): bir işletme listeden çıkarılırsa yeni iptal doğmaz,
  ama var olan iptal fişte görünür kalır.
- **Karar — Q73 (b) (2026-12-22):** env işletme listesi (`TAPPA_PARITY_TENANTS`; UUID listesi; bozuk değer başlangıçta reddedilir —
  `internal/config`'in kuralı; boş = hiçbir işletme). Biçim Q56'nın M16 Faz H için önerdiği işletme listesidir; o anahtarın kodu bu dalda yoktur, yani bu deponun ilk işletme
  listesi anahtarı olur — okuma ve doğrulama kalıbı bugünkü `TAPPA_BUSINESS_DAY_FROM`'unkidir (`internal/config`). Her açılış bir config değişikliğidir,
  yani bir deploy; dört işletme için ucuzdur ve pilot işletmeleri ayrı açar. **Değer repoya yazılmaz:** depo herkese açıktır ve işletme
  kimlikleri müşteri izidir; listenin değeri bir k8s Secret'ından ya da GitHub `production` ortamından gelir, `deploy/k8s/05-config.yaml`'a
  girmez (plan M17-32).
- Elenen öneriler Q73'ün (a) global zaman anahtarı (herkesin geçmişi aynı anda değişir) ve (c) işletme ayarıdır (operatörse ADR 0021'in
  `op_*` listesi genişler; sahipse duyuru sahibin olur).
- Anahtar kapalı işletmede: Work Hours sayfası çizilmez; iptal ve kilit **yazılamaz** (yalnız gizlenmez, domain reddeder); okuyucuların
  çıktısı bayt bayt bugünküdür. Anahtar açık işletmede saat parity ile okunur.
- Anahtarın fonksiyonu ilk tüketicisiyle (plan M17-29) doğar; Q73 başka bir biçim seçerse yalnız fonksiyonun gövdesi değişir (M17-32).
  Anahtarı soranlar kapalı bir listedir (plan M17-32 seçim 1: okuma yolunun seçicisi, iptal kapısı, kilitleme ve açma, Work Hours'un
  sekmesi ve rotaları, gün modalının rotaları, dışa aktarım rotaları, çalışan kartının Work Hours bölümü, manuel diyaloğun iki rotası);
  tap yolu anahtarı sormaz. Yazarların birim anahtarı (`Hold`) anahtardan bağımsız koşar ve listede değildir.
- **Geri dönüşün zorunlu adımı.** Anahtar listeden çıkınca kilit açılamaz (sayfa yok, açma reddedilir), ama yazarlar ve DB kemerleri
  kilitli haftayı reddetmeyi sürdürür — o haftaların bekleyen kayıtlarına bir daha karar verilemezdi. Bu yüzden bir işletme listeden
  çıkmadan önce, anahtar hâlâ açıkken merkez bütün kilitli haftaları açar (sıradan `unlock` olayları, `audit_log`'lu); işletmenin en yeni
  olayı `lock` olan birim-hafta sayısını okuyan bir ölçüm sorgusu **0** okumadan liste değişmez. Adım atlanırsa kurtarma: işletme listeye
  yeniden eklenir, haftalar açılır, sorgu 0 okur, işletme yeniden çıkarılır. Adım `deploy/README.md`'nin Faz D kontrol listesindedir
  (plan M17-37).
- **Açılış günü:** panel duyurusu ve entegrasyon rehberine iki dilde not; rehber notu dış tüketicilere en az bir bordro dönemi önceden
  verilir. Metinler kullanıcının onayıdır (plan M17-37). Liste bütün işletmeleri kapsayınca anahtar ve zincir okuyucusu birlikte
  kaldırılır (numarasız sonraki kart).

## 3. Sonuçlar

### 3.1 Kırmızı çizgiler

| Çizgi | Etki |
|---|---|
| §4.3 | `transactions`'a dokunulmaz. Kilit olayları ve görüntü append-only'dir (`*_no_mutation`, `*_no_truncate`, `truncateTargets`). |
| §4.5 | Her yeni tablo §6'nın beşlisiyle doğar; `REVOKE ALL … FROM tappa_app` + yalnız INSERT ve SELECT (sütun listesiyle); yeni tenant kapsamsız tablo, `op_*`, `holding_*`, `identity_*` ya da definer yoktur. |
| §4.6 | Tap hiçbir birim kilidini beklemez (§2.4'ün dört ölçüsü); kilitli haftaya gelen dokunuş yazılır ve geç kayıt sayacında görünür. |
| §4.1, §4.2, §4.4, §4.7 | Değişmez. |

### 3.2 Kişisel veri

Görüntü kişi kimliği ve dakika taşır; izin tipi ve gerekçe taşımaz (§2.2). `transactions`'ın kendisi gibi kişisel veri kapısının
(M16-61, Q13) kapsadığı yeni bir kategori değildir; işletme silmesi (M16-61) Faz D'nin yeni tablolarını adıyla siler: `work_week_locks`, `work_week_lock_days`, `work_week_lock_people`,
`transaction_voids` ve M17-28'in üç iş günü tablosu (kişi geçmişi, istisna, kademe geçmişi; adları kartındır). Ops insan rollerinden
(`tappa_readonly`, `tappa_readwrite`) geri alınmaları gerekmez; plan M17-31 bunu yeniden sınar.

### 3.3 Bedeller

- **Kilit rakamı canlı haftadan ayırır.** Kilitli haftada bir kontrat ya da ayar değişikliği gridi değiştirmez; açılıp yeniden
  kilitlenince değişir. Bu, görüntünün amacıdır.
- **Plan kilitli haftada da yazılabilir.** Bir Work Hours kilidi geleceğe konduysa plan yine değişir; plan kredi vermediği için rakam
  değişmez.
- **Kilitleme yönetici yazmalarını kısa süre bekletir** (§2.4).
- **M15-05'in değişmezi değişir** (§2.4).
- **Faz D görüntüsünde kredi, Fixed ve Overtime yoktur** (§2.2): Faz E'den önce kilitlenen bir hafta, Faz E geldiğinde yeniden
  kilitlenmeden o sütunları donmuş göstermez.
- **Ziyaretçinin geç kayıt kenarları** (§2.3): kilitsiz bir ev biriminin iş günü yazması ziyaretçinin satırını kilitli haftaya sokabilir
  ya da çıkarabilir; sayaç bir sahte geç kayıt gösterebilir ya da bir gerçeğini maskeleyebilir.
- **İş günü yazmasında aşırı ret** (§2.4): kaba kemer, erimin değmediği ama `D−1` haftasından sonraki kilitli bir haftayı da sayar.
- **Dokunuş anı iptali görmez.** Yön zinciri ve varlık okuyucuları (`GetLastOpenTransaction`, `tap.PredictDirection`, `presence.go`,
  Pass'in şeridi) iptal tablosunu okumaz: iptal edilmiş bir `in` dokunuş anında açık sayılır ve sonraki dokunuş *"Clock out"* tahmin
  edilir. Çalışan *"Not right? …"* ile yönü değiştirebilir; kayıt yazılır, saat parity ile okunur. Tap yoluna dokunmak kullanıcının önceden
  onayını ister; Faz D değiştirmez (plan M17-29 seçim 13). Düzeltmesi ayrı kart **M17-52**'dir ve kullanıcının onayına bağlıdır
  (**onay geldi: (a), 2026-12-22**, koordinatörün aktardığı kullanıcı kararı; kart yapımda — birleşince bu bedel kapanır, kapanış notu
  M17-37'nindir). O kart
  gelene dek uygulamanın *"hâlâ içeridesin"* hatırlatması (ADR 0050 (ii)) da iptal edilmiş girişe göre kurulur; yayın duyurusu bunu söyler
  (plan M17-37).
  **USER kararı (2026-12-22): Q109 = (a); üretime çıkış ayrı kapı.** M17-52 yazılır: dokunuş anının okuyucuları iptal edilmiş kaydı
  saymaz, iptal olmayan işletmede sonuç birebir aynıdır. Bu bedel M17-52 birleşince kapanır; `main`'e ve üretime çıkış ayrı bir karardır. Karar iki kez teyit edildi: ikincisi 2026-12-22 13:12Z (*"Hepsi evet"*; kapsam aynı, `main`'e birleştirme yok).
- **Kademenin şube ve departman düzeyi günün birim atamasından okunur** (plan M17-28 seçim 4). **USER kararı (2026-12-22): Q100 = (a)** — o günün birim ataması; geçmiş günler kaymaz. M17-28 ve M17-31 birleşebilir. ADR 0052 K2'nin
  kademe sırası *"profil şubesi"* der, CLAUDE.md §5'in iş günü paragrafı *"çalışanın profil şubesi"*'ni anar. Profil tarihsizdir; ondan
  okumak bir taşımadan sonra geçmiş günleri yeni şubenin kesimiyle yeniden kovalardı ve K2'nin *"geçmiş günler kaymaz"* kuralını bozardı.
  Bu ADR iki metinden bilerek ayrılır: okuma günün birim atamasıdır (`UnitsOn`). Bedel: taşıma ile sonraki Pazartesi arasındaki
  dokunuşlar eski birimin kesimini okur, yani dokunuş anının sonucu bugünden ayrılabilir. Q100 (b) seçilirse ayrılma geri alınır ve K2'nin
  kuralı taşımada adlandırılmış bir istisna olur. §5'in cümlesi Q96 usulüyle güncellenir. İlk birim satırından önceki bir gün ilk yazılan
  satırı okur (ileri tarihli işe giriş; ADR 0052 M17-28 notu §7); kalan tek artık ürünün artık üretmediği konumsuz departmanlı eski
  satırdır.
- **Geri dönüş bir adım ister** (§2.6): kilitler açılmadan anahtar kapatılırsa kilitli haftalar takılır; kurtarma anahtarı geri açmaktır.

### 3.4 Etkilenen belgeler

- **ADR 0052:** Ç5'in gövdesi değişmez; M17-31'in uygulama notu bu ADR'ye bağlanır. Plandaki M17-20 kartının kilit sırası cümlesi §2.5'le
  okunur (plan Faz D *Liste düzeltmesi*).
- **CLAUDE.md:** §5'e kilit paragrafı ve §3'e yeni paketler — metin kart commit'inde önerilir, kullanıcı onaylar, ayrı `docs(claude)`
  commit'i (Q96).
- **ADR 0009:** kilit ve görüntü onun deseniyle geri alınmaz; açma bir olaydır.
- **ADR 0025:** kilit ve açma yeni panel yazmalarıdır, `mountWriting`'in ana grubundadır (askıda reddedilir).

## 4. Açık konular

1. **Q73** — yayın anahtarının biçimi (§2.6). **Cevaplandı (2026-12-22): (b)**, env/Secret işletme listesi.
2. **Q74** — `/v1/timesheets` alanlarının parity anlamı. **Cevaplandı (2026-12-22):** alanlar kalır, anlamlar rehberde iki dilde.
3. **Q64** — talep kartının parity koşulu (§9). **(a), cevaplandı (kullanıcı, 2026-12-22).** Üretim teyidi alındı: özellik üretimde kapalı kalır (parity listesi boş); açılması ayrıca sorulur. Plan M17-33; üretim kapısı M17-37. M17-33'ün hazırlığında açılan Q101–Q108 cevaplandı (2026-12-22, önerilerin hepsi).
4. **Q76** — şube yöneticisinin iptaline dört göz. **Cevaplandı (2026-12-22): (a)**, şube anında iptal eder.
5. **Q100** — kademenin şube/departman düzeyi neyden okunur (§3.3). Plan M17-28. **Cevaplandı (kullanıcı, 2026-12-22) — (a).**

## 5. Elenen alternatifler

| Alternatif | Neden elendi |
|---|---|
| Kaynağın biçimi: kilit satırı, açmak satırı siler | §4.3'ün ruhu ve ADR 0009: kim, ne zaman açtı kaybolur |
| Görüntüsüz kilit | HR-REF §4.7/13'ün kendi dersi; kilit rakamı dondurmazdı |
| Görüntüde izin tipi | sağlık verisi görüntüye girer, kişisel veri kapısı ve ops rolleri listesi genişler |
| Hafta başına anahtar | K2'nin açık uçlu erimi sonsuz sayıda anahtar isterdi (ADR 0052 Ç5) |
| Kilit satırına `FOR SHARE` | ilk kilit bir INSERT'tir; satır yokken hiçbir şeyi korumaz (phantom) |
| Plan yazmalarının da birim anahtarını alması | Work Hours kilidi planı kilitlemez (HR-REF §2.2); plan yollarına beşinci bir kilit eklerdi, bir şey korumazdı |
| Kilit tap'i de durdurur ya da işaretler | CLAUDE.md §4.6 |

## M17-32 notu (2026-12-22): anahtarın biçimi kesinleşti

Q73 (b): anahtar `TAPPA_PARITY_TENANTS` env işletme listesidir (`internal/config/parity.go`; küçük harfli UUID'ler, virgülle; bozuk
değer başlangıçta panic; boş = hiçbiri). Değer repoya yazılmaz: bir k8s Secret'ından ya da GitHub `production` ortamından gelir;
`deploy/`, `.github/` ve `.env.example` değer taşımaz (`TestParityKey_TheValueIsNotInTheRepository`). Anahtarı soranlar kapalı listedir
(M17-29'un iptal kapısı, M17-32'nin yol seçicisi; sonraki kartlar kendi satırlarını ekler).

## Faz E notu (M17-38, M17-39; 2026-12-24): kilit görüntüsünün Faz E sütunları — Kabul edildi

**Kabul edildi** — kullanıcı kararı 2026-12-24 07:05Z, koordinatör iletti: T7 (a), T10 (a) ve M17-38 seçim 15'in önerdiği görüntü
şeması (sütunlar, `figures_version`, Down'ların reddi). Uygulama `m17-t7-t10-snapshot` dalında: migration 00163 (M17-38 seçim 10) ve
00164 (M17-39 seçim 6). Aşağıdaki *"Okuma"* maddesi ve kredi dakikasının taşınmaması kabulün parçası değildir: kodun kart seçimleridir
(`m17-ik.md` M17-38, *"Kodun kart seçimleri (T7, T10)"*).

- **Sütunlar** (`work_week_lock_people`, hepsi NULL'lanabilir; eski kilitlerin satırları NULL kalır):
  - 00163: `figures_version`, `worked_minutes` (kapsamsız tam koşu, eş mekân dahil), `unbucketed`, `credit_days`, `owed_minutes`
    (donmuş yükümlülük = ev satırının Fixed'i, T7 (a)), `overtime_applies` (donmuş uygunluk biti, ev ve ziyaretçi satırında, T10 (a));
  - 00164: `planned_minutes` (her satırda, ziyaretçi dahil; 0 = plan yok). Overtime saklanmaz: donmuş kapsamlı dakika eksi donmuş Fixed.
- **`figures_version`** "bu satır Faz E öncesi mi?" sorusunun tek cevabıdır: NULL = Faz D görüntüsü, `1` = 00163'ün sütunları, `2` =
  00164'ün sütunu da. Freezer `2` yazar. Okuyucu sütunun varlığını sürümden okur, NULL'un anlamını tahmin etmez. **T8 (a)** (kullanıcı
  kararı 2026-12-24 07:05Z, koordinatör iletti) §2.2'nin *"canlı rakama düşmez"* kuralını Faz D satırında tamamlar: Faz D kilidinin haftası
  motorda `NotComputed`'tır (`overtime.Input.PreLock`), Overtime sayfasında *"Not computed when the week was locked"* der ve ayın neti
  *"—"* olur (haftayı açıp yeniden kilitlemeyi söyleyen cümleyle); Work Hours'ta görüntünün tuttuğu kişinin Faz E hücreleri aynı cümleyi
  yazar (sürüm `1`'de yalnız Planned ve Difference). Kilitten sonra gelen kişi canlıdır.
- **§3.2'nin Faz E cümlesi:** görüntü artık kişi kimliği ve dakikadan fazlasını taşır — sayılar (kredi günü, kovaya düşmeyen punch,
  planlı dakika) ve türetilmiş bir uygunluk biti (aylık ödeme + tam zamanlı + kontrat). İzin tipi, gerekçe, ödeme tipinin kendisi ve ad yine
  taşınmaz. Kredinin dakikası da taşınmaz: donmuş yükümlülük ondan zaten düşülmüştür; Overtime sayfasının kilitli hafta ipucu kredi
  **gününü** yazar.
- **Okuma:** Overtime okuyucusunun hafta kaynağı üretimde `grid.SnapshotWeeks`'tir: kişinin ev birim-haftasının en yeni olayı bir kilitse ve
  satırı Faz E ise hafta görüntüden puanlanır (`overtime.Input.Locked`); haftanın bitip bitmediği ve istihdam penceresi canlıdır. Work
  Hours'un kilitli kolu Fixed'i, uygunluğu ve Planned'i aynı satırdan okur; kilitten sonra gelen kişi canlıdır.
- **Kilidin gecikmesi — ölçülmedi** (kodun notu, kabulün parçası değildir): freezer ayın okumasını kilidin işleminin içinde koşar, kilit
  o okuma kadar uzar ve bu süre ölçülmedi.
- **Geri dönüş adımı** (§2.6, §3.3): Faz E görüntüsü olan bir veritabanında 00163'ün Down'u, sürüm `2` satırı olan bir veritabanında
  00164'ün Down'u 55000 ile **kalıcı olarak** reddeder; ikisi de superuser ya da BYPASSRLS olmayan rolü 42501 ile reddeder. Görüntü
  append-only'dir; kilit açmak ve anahtarı geri açmak satırı kaldırmaz. Geri dönüş ileri bir migration ya da sütunları yerinde bırakan bir
  kod geri alımıdır, hiçbir zaman Down değildir (`deploy/README.md`). Bu, §3.3'ün *"geri dönüş bir adım ister"*'inin Faz E eşidir.
