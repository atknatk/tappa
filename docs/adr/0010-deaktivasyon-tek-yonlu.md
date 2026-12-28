# ADR 0010 — Deaktivasyon tek yönlüdür, ve oturumu bilerek İPTAL ETMEZ

- **Durum:** kabul edildi; **§2 M17-07'de değişti** (2026-12-15: ürün içinde arşivden çıkarma var — aşağıdaki *"M17-07 notu"*)
- **Tarih:** 2026-08-07
- **Karar veren:** iki ayrı kullanıcı kararı, ikisi de aynı gün.
  (1) *"Deaktivasyon `RevokeSessionsForEmployee`'yi çağırmaz"* — M6-05 A fazının
  ölçtüğü kart/kod çelişkisi üzerine (kart düzeltildi, kod kazandı).
  (2) Bu ADR, **geri alınamazlığın** kaydıdır: M6-05 B fazı deaktivasyonu sevk
  ederken ürün içinde bir *reactivate* yolu **yazmadı**, ve bunu hiçbir dosya
  söylemiyordu — ADR 0009'un tam olarak aynı sınıfı.
- **Etkilenen:** [`db/queries/employees.sql`](../../db/queries/employees.sql) ·
  [`db/queries/invites.sql`](../../db/queries/invites.sql) ·
  [`db/queries/sessions.sql`](../../db/queries/sessions.sql) ·
  [`internal/domain/tenant/staff.go`](../../internal/domain/tenant/staff.go) ·
  [`internal/handler/employeeactions.go`](../../internal/handler/employeeactions.go)
- **Migration YOK.** Şema 00003'ten beri aynı; değişen, o şemanın hangi
  geçişlerini ürünün **sunduğu**.

---

## Karar — iki parça

### 1. Deaktivasyon yalnız `employees.status` yazar; oturum iptal EDİLMEZ

Müdür "Deactivate" dediğinde tek bir alan değişir (`status = 'deactivated'` +
`deactivated_at`). Çalışanın telefonundaki oturum **canlı kalır**.

**Sonraki tap yine de `reject`'tir** — ve bunu sağlayan `sys:employee-deactivated`
guardrail'idir, oturumun ölümü değil. §5 satır 4 o tap'in **reddedilmesini**,
**kaydedilmesini** ve **güvenlik uyarısı üretmesini** ister; üçünü birden veren dal
budur.

**Neden iptal etmiyoruz** (gerekçe `db/queries/sessions.sql`'de,
`RevokeSessionsForEmployee` başlığının altında yazılı): iptal, sonucu
değiştirmez ama kişiyi **sonucun kesin olduğu** daldan, doğruluğu **her çağıranın
dikkatine bağlı** olan *"revoked session"* dalına taşır — orada bariz kısa yolu
seçen bir çağıran **hiç kayıt yazmaz**, ki bu §4.6 ihlalidir. Bedava değil, riskli.

`revoked_at` iki işini korur: **kayıp/çalıntı telefon** ve **ikinci aktivasyon**.

**Ölçüldü** (`TestEmployeeActionsDB_DeactivationMakesTheNextTapARejectThatIsRECORDED`,
gerçek Postgres + gerçek HTTP): aktif çalışan tap eder → kayıt yazılır (pozitif
kontrol) · panel deaktive eder → **canlı oturum sayısı 1'de kalır** · aynı telefon
yeniden tap eder → `verdict='reject'`, `matched_sid='sys:employee-deactivated'`,
**+1 kayıt**, **+1 `tap.security_alert`**. Mutasyon: deaktivasyona bir oturum iptali
eklendi → test **KIRMIZI** (`0 live session(s) after deactivation, want 1`).

### 2. Ürünün içinde geri dönüş YOKTUR

Deaktive edilmiş biri **ürün içinde** yeniden çalıştırılamaz. Bu, üç ayrı
kasıtlı boşluğun kesişimidir:

| Mekanizma | Ne yapar | Nerede |
|---|---|---|
| *reactivate* sorgusu **yok** | üretilen `Querier` böyle bir geçiş sunmaz | `db/queries/employees.sql` (üç `UPDATE employees`'in hiçbiri `'active'` yazmaz — o değeri yalnız aktivasyon yazar) |
| davet **reddedilir** | `ConsumeInviteAndActivate` `status IN ('invited','active')` ister | `db/queries/invites.sql` (EXISTS + dış `status IN`) |
| panelde davet butonu **kapalı** | `Person.Invitable()` false → buton yerine cümle | `internal/domain/tenant/staff.go`, `web/templates/components/roster.templ` |

İkincisi bir **kaza değil, savunma**: bir davetle yeniden aktifleştirme,
müdür-onaylı deaktivasyonun **etrafından dolaşan** bir yetki yükseltme yolu olurdu
(`invites.sql` bunu adıyla yazıyor). Üçüncüsü o kuralın ekrandaki yüzüdür.

## Sonuç — ve neden yazılması gerekti

**Yanlışlıkla "Deactivate"e basan müdürün kararı ürün içinde kalıcıdır.** Çare, o
kişiyi **yeni bir çalışan kaydı** olarak eklemektir; eski kaydı ve eski işlemleri
olduğu yerde kalır (§4.3/§4.6: hiçbir satır silinmez, kimse listeden düşmez).

⚠️ **ADR 0009 ile FARKI, çünkü ikisi aynı sanılabilir.** 0009'da geri alınamazlık
**yapısaldır** — `UNIQUE` + `REVOKE UPDATE/DELETE` + trigger, `tappa_owner` bile
yazamıyor. Burada geri alınamazlık **ürün yüzeyindedir**: şema `status`'ü geri
yazmaya izin verir (`tappa_app` `employees` üzerinde tablo-geneli `UPDATE`
tutar, 00003) ve bir migration ya da DBA müdahalesi bunu yapabilir. Yani:

| | ADR 0009 (`transaction_reviews`) | ADR 0010 (`employees.status`) |
|---|---|---|
| Ürün içinde geri alınabilir mi | hayır | hayır |
| Veritabanı seviyesinde mümkün mü | **hayır** (trigger owner'ı da reddeder) | **evet** (yetki var, sorgu yok) |
| Geri almanın audit izi | **yok** | yine **yok** (izi yazacak kod yok) |

Bu ayrım küçük görünüyor ama yön değiştiriyor: 0009'un çaresi bir **şema
değişikliği**, buranınki bir **ürün kararı** — yani *reactivate* istenirse, o
kendi kartıyla, kendi audit satırıyla ve kendi denetim turlarıyla gelir. Bugün
**alınmadı**, ve alınmama sebebi yukarıdaki ikinci satırdır: davet yolunun
kapalılığı bir güvenlik özelliğidir, ve onu açmadan bir *reactivate* yazmak
"yalnız durumu geri çevir" gibi görünen bir yetki yükseltme yüzeyi üretir.

## Ekranda ne yazıyor

Yıkıcı aksiyon **iki adımlıdır** ve ilk adım bir cümledir (script YOK, düz bir
`GET` linki — sunucunun zorlayamadığı bir tarayıcı diyaloğu onay değildir):

> Deactivating <ad> stops their taps from being accepted. Tappa has no way to undo
> it: bringing them back means adding them again as a new person, and their old
> records stay where they are.

Onaydan sonraki bant da **yapılmayanı** söyler — telefonun oturumda kaldığını —
çünkü telefonun öldüğünü sanan müdür onu izlemeyi bırakır.

## ✅ Onay adımı SUNUCUDA ZORLANIYOR (kullanıcı kararı, 2026-08-08)

Bu ADR'nin ilk hâlindeki *"iki adımlı onay"* cümlesi **ekran hakkında** doğruydu ve
**sunucu hakkında değildi**. Güvenlik denetimi ölçtü: onay GET'i **hiç istenmeden**
`POST /admin/employees/deactivate` → **303**, `status='deactivated'`. Yani bu ADR'nin
konusu olan **geri alınamaz** aksiyon, uyarı **hiç görülmeden** tek istekle
tetiklenebiliyordu — riski üreten şey iki mekanizmanın **çarpımıydı**.

**Kullanıcı kararı: zorla.** Onay ekranı, sunucunun kendi sırrından türetilmiş bir
anahtar altında **HMAC'lenmiş** bir değer üretir; değer **çalışana VE panel
oturumuna** bağlıdır ve **sunucu saatine** göre dolar
(`internal/handler/deactivateconfirm.go`; pencere TTL 10 dk **+ 1 dk** ileri-saat
toleransı = **11 dk**). Handler bu değer olmadan **hiçbir şey yazmaz**.

🔴 **TEK-ATIMLIKLIK TUTULMUYOR — ve bu ADR'nin ilk hâli tutulduğunu YAZIYORDU.**
Değer sunucuda hiçbir durum bırakmıyor; çerezi temizleyen `Set-Cookie … Max-Age=-1`
istemciye bir **rica**dır. Denetçi her POST öncesi çerezi yeniden basan bir istemciyle
**tek bir onayı üç kez** harcadı. ⚠️ Bunu daha önce yakalayamamamızın sebebi de
kaydedilmeli: replay testi `browser` yardımcısı üzerinden koşuyordu ve **o yardımcı
çerez silmeyi uyguluyordu** — yani assertion sunucunun değil, **test istemcisinin
işbirliğinin** ölçümüydü.

**Kapatılmadı, SAYILDI — gerekçesi ölçüm:** sunucu tarafı defter bir tablo/sütun
(altyapı) ister ve kazanç **sıfır** ölçüldü. Aynı aktör tek bir GET ile taze onay
üretebiliyor, ve **ikinci ve sonraki harcamalar hiçbir şey yazmıyor**:
`DeactivateEmployee`'nin kendi `status <> 'deactivated'` yüklemine çarpıp
`ErrAlreadyDeactivated` dönüyorlar — ikinci `employees` yazımı yok, ikinci
`audit_log` satırı yok, `deactivated_at` damgası **oynamıyor** (ölçüldü). Kırılan şey
veri değil, **iddiaydı**.

⚠️ **İLK SÜRÜM ZORLAMIYORDU VE BU ADR ONU "ZORLUYOR" DİYE KAYDETMİŞTİ.** O sürüm
anahtarsız bir *double-submit çerez*ti; bir denetçi kendi çerezini basıp yankılayarak
onay ekranını **hiç görmeden** birini deaktive etti (303, `status='deactivated'`).
Yorum *"logincontext.go'nun şekli"* diyordu — şekil mekanizma değildir: o dosyanın
güvencesi **anahtardan** gelir. Kalıbın **on parçası** sayılarak kopyalandı.

⚠️ **KAZANÇ KÜÇÜKTÜR ve öyle yazılmalı:** bu kapının karşısındaki aktör panelin kendi
oturumlu müdürüdür ve zaten GET-sonra-POST yapabilir. Satın alınan şey **garanti**:
yazmaya ulaşmak, sunucunun uyarıyı **o kişi için, o oturumda, on dakika içinde**
render ettiği anlamına gelir. CSRF koruması **değildir** (onu `ProtectWriting` yapar).

**İki yeni başarısızlık modu, ikisi de ekranda:** onaysız/süresi geçmiş →
*"Deactivating somebody needs the warning screen first…"* · başka kişiye bağlı onay
(ikinci sekme) → *"This browser is in the middle of confirming a different person…"*.
**Reddedilen dalda DB'de hiçbir şey kalmaz**: ne `employees` değişir, ne `audit_log`
satırı yazılır (§4.6 — ölçüldü).

Kapı, **imza**, **oturum bağlaması**, **süre** ve **ileri-saat toleransı** ayrı ayrı
mutasyonla kanıtlandı; denetçinin sekiz saldırısı + forge saldırısı bir tabloda
koşuluyor (`TestEmployeeDeactivate_TheConfirmationCannotBeForged`,
`TestEmployeeDeactivate_TheConfirmationStepIsENFORCED`,
`TestAdminConfirm_IsBoundAndExpires`), hepsi pozitif kontrollü.
⚠️ **Bu listede "tek-atımlık" YOK ve olmamalı** — ilk sürümü onu da sayıyordu, ve o
özellik tutulmuyor (yukarıdaki blok). Tutulmayanı ölçen testler:
`TestEmployeeDeactivate_TheOneShotDependsOnTheClient` ve
`TestPanelEmployeesDB_ARepeatedConfirmationWritesOnlyOnce`; ikisi de bir gün defter
eklenirse **kendilerinin silinmesini** ve bu paragrafın düzeltilmesini söylüyor.
**Ne satın almıyor:** uyarının **okunduğunu** kanıtlamıyor, ve CSRF koruması değil
(onu `ProtectWriting` zaten yapıyor).

## Kabul edilen riskler / limitler

1. **Şema hâlâ izin veriyor.** `employees.status` sütun-seviyesi bir CHECK ile
   tek yönlü yapılmadı; yapmak bir **migration** ve bir trigger ister (00003
   uygulanmış ve değiştirilemez, CLAUDE.md §6). Alınmadı, **sayıldı**.
2. **`UPDATE employees` artık üç yerde.** Eskiden bir yerdeydi ve o
   greplenebilirlik bilinçliydi; üçü de `db/queries/employees.sql`'in başlığında
   komutuyla birlikte listeli, ve **hiçbiri diğerinin yazdığı değeri yazmıyor**.
3. ✅ **Onay adımı artık zorlanıyor** (yukarıdaki bölüm) — bu satır bir limit
   olmaktan çıktı. **Kalan iki dar cümle:** (a) kapı uyarının **sunulduğunu** garanti
   eder, **okunduğunu** etmez; (b) **tek-atımlıklık istemciye bağlıdır** — çerezi
   yeniden basan bir istemci aynı onayı pencere boyunca harcayabilir; zararsızlığı
   `status <> 'deactivated'` yüklemi sağlar, kapı değil.
4. **"Sonraki tap reject" iddiası guardrail'e bağlı.** Guardrail sırası değişirse
   (ADR 0007) bu cümle yeniden ölçülmelidir; bugün ölçen test yukarıda adıyla
   yazılı ve pozitif kontrolü var.

## M11 notu (2026-10-11) — API pasifleştirmesi (K-25) ve pasif satırın e-postası (K-24)

Kararın iki parçası değişmez (deaktivasyon oturumu iptal etmez; ürün içinde geri dönüş yoktur).
M11'in etkisi ([ADR 0028](0028-dis-api-anahtar-akis-webhook.md)):

- **Sapma — iki adımlı onay API'de YOKTUR (K-25, kullanıcı kararı 2026-10-10).** `DELETE
  /v1/employees/{ref}` ve `PUT {active:false}` anında pasifleştirir; yukarıdaki *"Onay adımı SUNUCUDA
  ZORLANIYOR"* bölümü **panel** için aynen geçerlidir. Onayın yerini **anahtar başına saatlik bütçe**
  alır (varsayılan 20; son bir saatin audit satırlarından, anahtar başına advisory kilit altında; kilit
  + sayım + pasifleştirme + audit tek işlemde; aşımda 429 + owner uyarısı +
  `api.deactivation_budget_exceeded`) — ADR 0028 §12. Gerekçe: bir entegrasyon sistemi uyarı ekranı
  göremez; geri alınamaz eylemin API'deki freni sunulan uyarı değil, **sayılan** bütçedir. Bedel: sızmış
  bir anahtar saatte en çok 20 kişiyi geri alınamaz biçimde pasifleştirebilir; owner'ın birden çok
  anahtarı bütçeyi çarpar.
- **Yeniden işe alım API'de de "yeni kayıt"tır:** pasif çalışana `active:true` → yeni satır, yeni
  `employee.id`, aynı `externalRef` (plan §2 madde 9); eski kayıt ve işlemleri yerinde — bu ADR'nin
  *"Sonuç"*undaki çare.
- **K-24'ün yan etkisi — pasif satır e-postasını bırakır.** E-posta tekilliği `(tenant_id, email)
  WHERE email IS NOT NULL AND status <> 'deactivated'` olur (kısıt adı `employees_tenant_email_key`
  korunur — kod çakışmayı adıyla tanıyor). Bugün pasif satır adresini tutuyor; aynı kişiyi aynı adresle
  *"yeni çalışan"* olarak eklemek kısıta çarpıyor. M11'den sonra eklenebilir. Bu, bu ADR'nin *"yeni
  kayıt"* çaresiyle **uyumludur** ve bir geri dönüş yolu **açmaz**: davet yine yalnız yeni satıra gider,
  eski satırın `status`'ü yazılmaz (§2 tablosunun *"davet reddedilir"* satırı değişmez).
- **Kabul edilen risk 4** (guardrail sırasına bağlılık): M11 sıraya `sys:cross-tenant-qr-site-ip`'i
  (#9) ekler ([ADR 0007](0007-guardrail-sirasi-ve-guvenlik-uyarisi.md) notu); `sys:employee-deactivated`
  (#5) önde kalır, ölçen test aynen geçerli.

## T59 notu (2026-11-09) — panelden "Sign out their phones"

Kararın iki parçası değişmez. `revoked_at`'in **kayıp/çalıntı telefon** işi (yukarıda §1) artık
panelden yapılabiliyor (kullanıcı kararı, 2026-11-08): kişinin kartındaki *"Signed in"* hücresinde
*"Sign out their phones"* → uyarı (sayıyla) → *"Yes, sign them out"*. `tenant.Staff.SignOutPhones`
tek işlemde kişiyi okur, `RevokeSessionsForEmployee`'yi (tek UPDATE, `revoked_at IS NULL`) çalıştırır
ve en az bir oturum iptal edildiyse `employee.phones_signed_out` audit satırını yazar (actor + yalnız
`sessions_revoked` sayısı; oturum kimliği, token ya da hash yok). Onay deaktivasyonun kapısıdır
(`confirmActionSignOutPhones`); yetki deaktivasyonunki (owner ve manager).

- **Deaktive kişi REDDEDİLİR** (`tenant.ErrSignOutDeactivated`) — bu ADR'nin §1'i yüzünden:
  deaktive kişinin oturumu, denemesi §5 satır 4'te **kaydedilsin** diye canlı tutulur; iptal onu
  kayıt yazmayan satır 3'e taşırdı. Kart düğmeyi o kişiye göstermez, sunucu ayrıca reddeder.
  *"Önce çıkış, sonra deaktivasyon"* sırası reddedilmez: telefon artık tanımlı değildir, kayıtsız
  satır 3 doğru sonuçtur.
- **Sonraki dokunuş:** iptal edilmiş oturum `GET /t` ve `POST /api/checkin`'de
  `/activate?from=signedout`'a gider, `transactions` satırı yazılmaz, audit satırı yazılmaz, sayaç
  harcanmaz; iz olarak tek bir WARN log satırı kalır (`tenant_id`, `employee_id`, `channel`; plaket
  uid'i, GPS, çerez, hash yok — 2026-11-09, güvenlik denetimi DÜŞÜK-1) (ölçüldü:
  `TestTapDB_ASignedOutPhoneGoesToActivationAndWritesNothing`). İniş sayfası iki sebebi (ikinci
  aktivasyon ve müdürün çıkışı) ayırmaz: *"This phone is no longer signed in to Taptime, so it can't
  record time."* / *"Ask your manager for a new activation link."* (kullanıcı kararı, 2026-11-09, §9).
  Geri dönüş yeni aktivasyon linkidir; onay bandı bunu söyler ve kartın davet bölümünü gösterir.
- **İkinci savunma sunucuda:** yeniden basılan onay çerezi, onaydan sonra (TTL içinde) yeni bir oturum
  açılmadıysa hiçbir şey iptal etmez, audit satırı yazmaz, `problem=no-phones` döner (ölçüldü:
  `TestPanelSignOutDB_TheConfirmedPostRevokesEverySessionAndTrailsTheCount`). TTL içinde yeni bir oturum
  açıldıysa onu da iptal eder — aynı kişi, aynı yönetici, kendi audit satırıyla.
- **İptal veritabanında da tek yönlü (2026-11-09, migration 00099, güvenlik denetimi ORTA-2):**
  `sessions_revocation_one_way` tetikleyicisi damgalanmış `revoked_at`'in değişmesini (NULL'a dönüş
  dahil) ve ilk damganın geriye ya da ileriye tarihlenmesini 23001 ile reddeder; önceden tappa_app'in
  tablo düzeyindeki UPDATE'i iptal edilmiş bir oturumu canlandırabiliyordu (şeritte ölçüldü). Aynı
  migration tappa_app'in UPDATE'ini `(last_used_at, revoked_at)`'e daraltır (00011'in admin_sessions
  deseni): `token_hash` artık yazılamaz, yani çalınmış çerezin hash'i iptal edilmiş satırdan çekilip
  canlı bir satıra konamaz (42501). INSERT tablo düzeyinde kalır; çalınmış hash'in yeniden eklenmesini
  iptal edilmiş satır durdukça `sessions_token_hash_key` (UNIQUE) durdurur (23505), ve o satır artık
  yerinden oynatılamaz (DELETE 00003'ten beri yok, `token_hash` UPDATE'i yok).
- **Askıda açık (2026-11-09, kullanıcı kararı):** ADR 0025 §3'ün istisna listesinde, ADR 0025'in T59 notu.

## Not — ADR 0051 (2026-11-25, M16-50)

- *"Listedeki ve parolalı girişi açık işletmelerde imzası çıkmış telefonun dokunuşu bir `tap.signed_out_phone` satırı yazar — ADR 0051, M16-52."*
- **Adlandırılmış istisna (kullanıcı onayı, 2026-11-25):** *"Bir işletmenin silinmesi tamamlanınca (ADR 0051, M16-61) personelinin tarayıcı oturumları ve uygulama cihazları
  iptal edilir; bu, deaktivasyonun hiçbir şeyi iptal etmediği kuralının tek adlandırılmış istisnasıdır. Sonraki dokunuş iptal edilmiş oturum dalına düşer, kayıt ve uyarı
  yazmaz."*
- **İkinci adlandırılmış istisna — arşivden çıkarma (M17-07, 2026-12-15; ADR 0052 K3, kullanıcı kararı 2026-12-09):** arşivden
  çıkarma bir deaktivasyon değildir, ama deaktive kişinin oturumlarını ve uygulama cihazlarını iptal eden ikinci yoldur. Yukarıdaki
  cümle işletme silmesi için olduğu gibi kalır; deaktivasyonun kendisi hâlâ hiçbir şeyi iptal etmez (aşağıdaki not, §1).

## M17-07 notu (2026-12-15) — arşiv ve arşivden çıkarma (ADR 0052 K3)

**§2 değişti.** Ürünün içinde geri dönüş vardır: arşivlenmiş (`deactivated`) kişi panelden *"Bring them back"* ile geri gelir
(`POST /admin/employees/unarchive`, `tenant.Staff.Unarchive`). Yetki sahip ve merkez yöneticidir (rota envanterinde sınıf 1;
şube yöneticisine düğme çizilmez, POST `scopeGate`'te reddedilir). Onay deaktivasyonun sunucu kapısıdır
(`confirmActionUnarchive`: imza, oturum, kişi, **eylem** ve süre bağı). İz `employee.unarchived`'dır; aktör ve yalnız iptal
**sayıları** yazılır, ad, e-posta ya da token yazılmaz. *"Sonuç"* bölümündeki *"kararı ürün içinde kalıcıdır"* ve karşılaştırma
tablosunun ADR 0010 sütunu artık tarihseldir. §2'nin tablosundaki üç savunma ise yerinde durur:
- *reactivate* sorgusu hâlâ yoktur. `UnarchiveEmployee` `'invited'` yazar, `'active'`i hâlâ yalnız davet tüketimi yazar (Q59).
- Deaktive satıra davet hâlâ reddedilir (`ConsumeInviteAndActivate`). Davet ancak arşivden çıkarmadan sonra kabul edilir.
- Panelde deaktive kişiye davet düğmesi hâlâ kapalıdır. Arşivden çıkarılan kişi `invited` olunca açılır.

**Alt karar (#3a, kullanıcı kararı 2026-12-09: hepsi iptal).** Arşivden çıkarma tek işlemde, satırın `deactivated` yüklemli
UPDATE'iyle başlayarak şunları yapar:
1. `status = 'invited'` yazar ve `termination_date`'i NULL yapar. Faturalama damgaları (`activated_at`, `deactivated_at`)
   **olduğu gibi kalır** (kullanıcı kararı 2026-12-17, seçenek 1; aşağıdaki *"Faturalama"* paragrafı).
2. Tarayıcı oturumlarını iptal eder (`RevokeSessionsForEmployee`).
3. Uygulama cihazlarını iptal eder (`RevokeAppDevicesForEmployee`).
4. Bekleyen davetleri iptal eder (`CancelPendingInvitesForEmployee`). Davete bağlı onay bağları (ADR 0026) bununla ölür.
5. Her iptal edilen davetin açık müdür onayı isteğini geri çeker (`WithdrawOpenActivationRequests`).
6. Kuyruktaki davet isteğini siler (`DeleteInviteRequest`, K-17).
7. İzi yazar.

İzin yazılamaması bütün işlemi geri alır. Kuyruk için ölçüm: işçi kodu basmadan önce yalnız kişinin `status`'üne bakar, yani
silinmeyen bir istek arşivden çıkarmadan sonra `invited` kişiye kod basardı.

**Onaylanmış ama toplanmamış** istek kapanmaz (geri çekme yalnız `decision IS NULL` olanı kapatır). Toplama davetin tüketildiği
işlemde koşar ve iptal edilmiş davet tüketilemez, bu yüzden toplama düşer. Bu bağımlılık testle pinlidir:
`TestNFCLessDB_AnApprovedUncollectedRequestDiesWithTheUnarchive`. ADR 0051'in parola tabloları bu kart yazılırken `main`'de değildi;
iptal adımı M16-51'e devredildi (plan M16-51'in *"M17-07'den devir"* satırı).

**#3b (kullanıcı kararı 2026-12-09).** `external_ref` dolu satır panelden arşivden çıkarılmaz. Düğme yerine bir cümle çizilir, POST
`ErrUnarchiveExternalRef` ile reddedilir ve hiçbir şey yazılmaz. API de arşivden çıkarmaz: K-25'e göre yeniden işe alım aynı ref'le
yeni satırdır ve Faz F'ye kadar aynen kalır. Kemer: `employees_tenant_email_key` ve `employees_tenant_external_ref_key` 23505'leri
**kısıt adıyla** tanınır ve birer cümle olur, 500 değil. E-posta çakışması da böyle (*"Somebody else in this business uses their email
address now."*).

**§1 aynen kalır.** Deaktivasyon hâlâ hiçbir şeyi iptal etmez; arşivlenmiş kişinin dokunuşu `reject` + kayıt + güvenlik uyarısıdır.
`TestEmployeeActionsDB_DeactivationMakesTheNextTapARejectThatIsRECORDED`'in iddiaları değişmedi; yalnız komuta doğrulanmış aktör
eklendi. Arşiv artık son çalışma gününü de yazar:
- Formdaki tarih verilir; yoksa işletme diliminde bugün yazılır.
- Gelecek tarih ve işe girişten önceki tarih reddedilir.
- **Güvenlik ağı** 00137'dir (`employees_archive_safety_net`). `deactivated`'a giren satır tarih yoksa bugünü alır, çıkan satırın
  tarihi temizlenir ve çıkışın hedefi `invited` olmak zorundadır (23514).
- Bağlı satırın bu iki geçişinde 00132'nin öz-kart kuralı da burada uygulanır. `UPDATE OF` yalnız SET listesini gördüğü için 00132
  damgalanan tarihi görmez.

**Faturalama — kullanıcı kararı 2026-12-17 (seçenek 1: damgalar korunur).** 00016 kişiyi durumu damgalarıyla uyuşuyorsa ve
`[activated_at, deactivated_at)` ay ile kesişiyorsa sayar. 00016'nın kendi yorumu bu sınırı adlandırır: geri dönüş yolu eklenirse iki
damga birden çok aralığı anlatamaz. Ölçüm (M17-07 tam koşusu, 2026-12-15):
- Damgaları temizleyen arşivden çıkarma, kişiyi çalıştığı her dondurulmamış aydan düşürüyordu. `/pricing`'in *"a past month does not
  change"* olgusunu da kırıyordu (damganın tek yazarı `COALESCE(…, now())`).
- Damgaları koruyup başka bir şey değiştirmemek de satırı uyuşmayan sayar: aynı aylardan çıkar, `unstamped_employees`'e girer.

Karar: `UnarchiveEmployee` damgalara dokunmaz. 00138 yalnız `tappa_employee_is_billable`'ı değiştirir: *"geri gelen"* biçim
(`deactivated_at` dolu; durum `invited`, ya da `activated_at` ile `active`) ilk dönemi üzerinden faturalanır. Panelin
önizlemesi ve kapanışı ile operatörün okuması bu fonksiyonu çağırır.

**Kaldıraç — kullanıcı kararı 2026-12-19 (güvenlik bulgusu D1: *"Operatöre görünsün"*).** Bu yol bir kaldıraç açar: **sahip, personeli arşivle → arşivden çıkar ile faturalamadan çıkarabilir; operatör geri gelen her kişiyi T328'e dek `unstamped_employees`'te kalıcı olarak görür, ikinci bir arşivden sonra da**.
Bu yüzden geri gelen kişi uyuşmayan sayımından **çıkarılmaz**: geri gelen satırın durumu damgalarıyla uyuşmaz ve `unstamped_employees`'te kalır
(panelin önizlemesi ve kapanışı, `op_read_tenant_billing`). İmza değişmez.

**Kalıcı işaret — kullanıcı kararı 2026-12-19 (M17-07 güvenlik turu 2, bulgu ORTA: *"Kalıcı işaret"*).** Uyuşmazlık tek başına
yetmiyordu. İki damga da `COALESCE` ile yazıldığı için yeniden arşivlenen satır yine uyuşur ve üç sayımdan da düşer (denetçinin
ölçümü: deaktive → geri al → etkinleş → deaktive boyunca uyuşmayan 3 → 3 → 4 → 4 → 3). İkinci çalışma dönemi faturalanmamış olur;
ikinci arşivden sonra kapatılan aylar da hiç iz taşımaz. Karar:
- **00139**, `employees.returned_at`'i ekler. Onu yalnız `UnarchiveEmployee` yazar (`COALESCE(returned_at, now())`), yani ilk anı
  korunur. Bir tetikleyici (`employees_keep_the_returned_mark`) işaretin değişmesini, silinmesini, arşivden çıkarma geçişi dışında
  ya da başka bir anla yazılmasını ve işaretli satır eklenmesini her rolde reddeder (23514).
- **00141** (güvenlik turu 3) öbür yönü kapatır. 00139'un bekçisi yalnız sütun değişince koşar; sütunu adlandırmayan bir
  `SET status = 'invited'` arşivden işaretsiz çıkabiliyordu (deploy/README'nin eski bakım örneği de öyleydi). Ayrı bir tetikleyici
  (`employees_was_returned_when_leaving_the_archive`) `deactivated`'dan işaretsiz çıkışı her rolde 23514 ile reddeder. 00137'nin
  ağına konmadı, çünkü bağlı satırın bakım yolu o ağı kapatır.
- Uyuşmayan sayımı artık *"durum damgalarla uyuşmuyor **ya da** `returned_at IS NOT NULL`"*dır: panelin önizlemesinde ve
  kapanışında (`db/queries/billing.sql`) ve **00140**'ın `op_read_tenant_billing` gövdesinde. 00140, `tappa_opdefiner`'a yalnız bu
  sütunda SELECT verir.
- Faturalama değişmez: 00138'in `tappa_employee_is_billable`'ı yine ilk dönemi faturalar. Kalıcı çözüm T328'dir.
- Sütun `/v1` ve panel okuyucularına görünmez: hiçbir sorgu onu seçmez; okuyucusu iki sayım ve operatörün okumasıdır.

Ölçüm:
- `TestBillingDB_AReturnedPersonKeepsTheMonthsTheyWorked`: Ocak–Mart sayılır, Haziran'dan sonrası sayılmaz; geri geldikten sonra her
  ay uyuşmayan 1.
- `TestBillingDB_AClosedMonthFreezesAReturnedPerson`: dondurulan Ocak'ta kişi sayısı 1, `unstamped_employees` 1.
- `TestBillingDB_AReturnedPersonWhoNeverActivatedIsNeverBilledButIsVisible`.
- `TestOpReadTenantBilling_EveryMonthIsTheTenantsOwnFigure`: iki yol birbirine eşit; geri gelen üç satır ve yeniden arşivlenen bir
  satır (yalnız işaretiyle) uyuşmayan sayılır.
- `TestBillingDB_ASecondArchiveKeepsAReturnedPersonVisible`: denetçinin sırası. Mart–Mayıs kapatılır; her dondurulan ayda
  `unstamped_employees` tam 1, açık ayın önizlemesinde 1.
- `TestBillingDB_TheReturnedMarkIsWrittenOnceAndKept`, `TestBillingDB_TheReturnedMarkCannotBeClearedOrForged` (`tappa_app` ve tablo
  sahibi; işaretsiz çıkış ve etkin satırda sahte geri dönüş dahil).

**T59 notu aynen kalır.** Deaktive kişi için *"Sign out their phones"* reddedilir (`ErrSignOutDeactivated`). Arşivden çıkarmanın
iptali o kuralın istisnası değildir, kişiyi `invited`'a döndüren işlemin parçasıdır.

**Ekran.** Uyarı artık *"Tappa has no way to undo it"* demez: *"Deactivating <ad> stops their taps from being accepted. Their old
records stay where they are. Bringing them back later needs a new activation link."* Arşivden çıkarmanın uyarısı: *"Bringing <ad>
back signs their phones out and cancels every activation link they were sent. To record time again they need a new activation link.
Their old records stay where they are."*

**Ölçüldü** (gerçek Postgres + gerçek HTTP, `TestUnarchiveE2E_TheOldPhoneAndTheOldLinksAreDeadAndANewLinkActivates`):
- arşivlenmiş kişinin dokunuşu `reject` olarak kaydedilir;
- arşivden çıkarmadan sonra eski telefonun dokunuşu aktivasyona gider ve `transactions` satırı yazmaz;
- eski davet kodu onay adımını açmaz ve eski aktivasyon bağı etkinleştirmez;
- yeni link etkinleştirir ve kişi `active` olur.

**Adlandırılmış bedeller.**
- Onay değeri formda gönderilen son çalışma gününü bağlamaz. Tarih, uyarıyı okuyan yöneticinin kendi formudur; sunucu yine sınar.
- TTL içinde yeniden basılan arşivden çıkarma değeri, araya yeni bir arşiv girmişse yeniden harcanabilir (§*"Kabul edilen riskler"*
  3 (b)'nin eşi). Her harcama yine kendi iziyle tam işlemdir.
- Geri gelen kişinin **yeni** çalışma dönemi, bir yaşam döngüsü olay tablosu gelene dek faturalanmaz (T328). Hata müşteri lehinedir.
- **Kaldıraç:** sahip, personeli arşivle → arşivden çıkar ile faturalamadan çıkarabilir; operatör geri gelen her kişiyi T328'e dek `unstamped_employees`'te kalıcı olarak görür, ikinci bir arşivden sonra da. Sahibin kendi panelinde de uyuşmayan sayısı görünür.
- İşaretin bekçileri (00139, 00141) ve güvenlik ağı (00137) tetikleyicidir: **tablonun sahibi ya da bir süper kullanıcı** onları
  `ALTER TABLE … DISABLE TRIGGER` ile kapatabilir. `tappa_app` tablonun sahibi değildir, kapatamaz. Bekçiler unutkan bir yazara ve
  yanlış bir elle onarıma karşı kemerdir, sahip yetkisine karşı değil. (00139 ile 00141'in başlıkları yalnız süper kullanıcıyı
  anar; dosyalar uygulanmış olduğu için orada düzeltilmedi.)
- Geri gelip yeniden etkinleşen kişinin kartında *"Active since"* satırı yazılmaz (eski tarih yanlış olurdu). Yeniden arşivlenirse
  *"Deactivated on"* ilk ayrılış tarihini gösterir. Güncel son çalışma günü kartın istihdam alanındadır (`termination_date`).
- Güvenlik ağı INSERT'i kapsamaz. Hiçbir ürün ifadesi `deactivated` satır eklemez.
- `/v1` deaktivasyonu tarih vermez, ağ bugünü damgalar. API'nin `hire_date`'i gelecekteyse pencere ters olabilir (M17-06'nın formu
  gelene dek).
- Gelecekteki bir işe giriş tarihi, tarih değişene dek panel arşivini reddeder (`termination-before-hire`).
