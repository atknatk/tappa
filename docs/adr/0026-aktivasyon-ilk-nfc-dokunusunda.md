# ADR 0026 — Aktivasyon ilk NFC dokunuşunda tamamlanır; practice tap kalkar

- **Durum:** kabul edildi
- **Tarih:** 2026-10-04
- **Karar veren:** kullanıcı (ürün sahibi). Kararlar: aktivasyon yalnız fiziksel
  NFC dokunuşunda tamamlanır · işverenin **herhangi bir** aktif plaketi yeter ·
  aktivasyon çerezi **davetin süresi bitene kadar** yaşar · practice tap'in yerini
  aktivasyon dokunuşu alır.
- **Etkilenen:** migration `00035_add_consent_to_employee_invites.sql` *(2026-10-09 düzeltmesi, M10
  WL-13: bu satır yeniden temellendirmeden önceki adı, `00030`, yazıyordu; dosya `00035` — aşağıdaki
  *"Numara ve birleştirme"*)* ·
  [`db/queries/invites.sql`](../../db/queries/invites.sql) ·
  [`internal/invite`](../../internal/invite) (`RecordConsent`, `Binding`,
  `Activate(code, binding)`, `ErrConsentMissing`) ·
  [`internal/handler/activate.go`](../../internal/handler/activate.go)
  (`Submit`, `Pending`, `CompleteByTap`, `finishActivation`, `Status`) ·
  [`internal/handler/tap.go`](../../internal/handler/tap.go) ·
  [`internal/handler/cookies.go`](../../internal/handler/cookies.go) ·
  [`internal/domain/tap/decide.go`](../../internal/domain/tap/decide.go) ·
  `web/templates/pages/activate.templ` · `web/static/js/activate.js`
- **İlgili:** ADR 0003 (SDM/SUN) · ADR 0008 (practice satırı ve yön zinciri — tarihsel
  satırlar için geçerli kalır) · ADR 0010 · CLAUDE.md §4.4, §4.5, §4.6, §5, §9

---

## Neden bir ADR

Oturum **verme sınırı** değişti: oturum artık bir form POST'unda değil, bir
GET'te (plaketin açtığı `/t`) doğuyor; ve §5'in "Practice tap" kuralı kalktı.
İkisi de CLAUDE.md §10'un "güvenlik sınırı / karar motoru değişti → ADR" maddesi.

## Karar

1. **Davet linki bir sihirbaz açar** (`GET /activate?step=1..4`, JS'siz çalışır):
   hoş geldin · gizlilik bildirimi + onay kutusu (tek form) · hazırlan (Wi-Fi,
   "bu tarayıcıda kal") · "şimdi plakete dokun" bekleme ekranı.
2. **Onay POST'u (`/api/activate`) hiçbir şey TÜKETMEZ ve oturum VERMEZ.** Davete
   `consented_at` + `consent_binding_hash` yazar (`RecordInviteConsent`); bağ
   (binding), yalnız bu tarayıcının HttpOnly aktivasyon çerezinde duran 256-bit
   rastgele bir değerin HMAC'idir. Çerez `<csrf>.<code>.<binding>` olur.
3. **İlk gerçek NFC dokunuşu aktivasyonu tamamlar.** `GET /t`, tarayıcıda onaylı
   (bağlı) bir aktivasyon varsa isteği `Activation.CompleteByTap`'e verir — oturum
   olsun olmasın (onay adımı başka çalışanın oturumunu devralmayı zaten açıkça
   onaylattı). Sıra: davet hâlâ geçerli mi → kanal NFC mi (QR aktive edemez) →
   **ilerletmeyen ön kontrol** (`PreviewWithoutReplayProtection`): plaket **davetle
   aynı tenant'ta**, `active` ve duvarda mı — değilse HİÇBİR sayaç ilerlemeden ret
   (denetim R5) → **`sun.Verify`** (önce CMAC, sonra atomik `ctr`, §4.4) →
   `ConsumeInviteAndActivate`
   (onay **ve** bağ artık bu tek ifadenin WHERE'inde) → ikinci cihazsa önce iptal,
   sonra oturum → çerez değişimi → `activation.completed` (plaketin uid'i ve
   lokasyonu ile). Bu dokunuş **`transactions` satırı yazmaz** (§5 satır 3 gibi:
   yoklama değil).
4. **Practice tap kalkar.** `Decide` artık `Practice` set etmez. Kolon ve tarihsel
   satırlar kalır (§4.3 değişmezlik; ADR 0008'in "practice satırı açık girişi
   saklamaz" kuralı tarihsel satırlar için yürürlükte).
5. **Aktivasyon çerezi davetin `expires_at`'ine kadar yaşar** (üst sınır 30 gün).
6. **`GET /activate/complete`** başarı sayfası; **`GET /activate/status`** (`waiting|done|none`, no-store, kendi oran bütçesi):
   bekleme sekmesi (`activate.js`) aktivasyonun diğer sekmede bittiğini görür.
   `done` yalnız aktivasyon dokunuşunun bıraktığı `tappa_activated` işaret çerezi
   (15 dk, değeri verilen oturumun id'si) tarayıcının canlı oturumunu adlandırıyorsa
   döner; başka bir canlı oturum (devredilen telefon) `none`'dır.
7. **İniş metinleri:** oturumsuz bir dokunuş `/activate?from=tap`'e gider ve linki
   **bu tarayıcıda** açması söylenir (uygulama-içi tarayıcı vakası; link hâlâ
   geçerli). Kurulu bir telefon `/activate`'i yeniler ya da harcanmış linkini açarsa
   "This phone is already set up" görür. Canlı oturumlu telefonda QR taraması
   bekleyen aktivasyona rağmen sıradan check-in kalır (yalnız NFC devralır, R6).
8. Aktivasyon ekranları tap CSP'sini + `connect-src 'self'` taşır.
9. `/activate/tour` ve `/activate/done` kaldırıldı.

## Güvenlik değerlendirmesi

- **Ekilmiş çerez (cookies.go ölçü 3) aktive edemez.** Siteler arası bir GET
  kurbanın tarayıcısına bir **kod** ekleyebilir ama **bağ** ekleyemez: bağ yalnız
  CSRF jetonu doğrulanmış onay POST'unda üretilir. Bağsız çerez "bekleyen" sayılmaz,
  dokunuş §5 satır 3'e (sihirbaza) düşer. Bağ sunucuda saklandığı için başka bir
  tarayıcıdan verilen sonraki onay onu **taşır**; eski tarayıcının dokunuşu
  `ErrConsentMissing` ile reddedilir ve hiçbir şey tüketilmez.
- **Replay:** aktivasyon dokunuşu `sun.Verify`'ın kendisidir; aynı `(tag, ctr)` ile
  N eşzamanlı istek → tam 1 ilerletme, aynı davetle N farklı geçerli dokunuş → tam 1
  oturum (tek ifadeli tüketim). İkisi de `-race` ile test altında.
- **Tenant:** yalnız davetin tenant'ına ait aktif plaket kabul edilir ve bu,
  **sayaç ilerlemeden önce** ilerletmeyen ön kontrolde sınanır — B tenant'ının
  plaketine dokunan A davetlisi B'nin `last_ctr`'ını oynatamaz. Yabancı tenant'ın
  uid'i bu tenant'ın audit izine **yazılmaz**. Bilinmeyen uid, yabancı plaket ve
  sahte imza **aynı ekranı ve durum kodunu** alır (§4.7, kehanet yok).
- **Bedel 1 — GET ile durum değişimi.** `/t` artık (yalnız bağlı tarayıcıda) sayaç
  ilerletir ve oturum verir. Plaket URL'si zaten tek kullanımlıktır (sayaç), ön-
  getirme (prefetch) en kötü ihtimalle o dokunuşu harcar; çalışan yeniden dokunur.
- **Bedel 2 — çerez günlerce yaşar.** Kilitsiz bırakılmış ortak bir telefonda
  bekleyen bir aktivasyon kalabilir; tamamlamak yine de işverenin plaketine fiziksel
  dokunuş ister ve başarıda çerez silinir.
- **Bedel 3 — QR ile aktivasyon YOK.** Arka planda NFC okuyamayan telefonlar (iPhone
  X ve öncesi) bugün aktive **olamaz**. QR fiziksel dokunuş kanıtı taşımadığı için
  bilinçli; çözüm (ör. müdür onaylı aktivasyon) ayrı bir ürün kararıdır.
  > **İPTAL EDİLDİ (2026-11-20, M16-23; madde silinmez, tarih için kalır).** NFC'siz telefon
  > artık iki yoldan aktive olur; **basılı (statik) QR hâlâ aktive edemez** (`CompleteByTap`'in
  > *"needs touch"* reddi aynen):
  > (1) **Canlı QR** — onaylı (bağlı) aktivasyonu olan tarayıcı `GET /q`'da, uygulama
  > `POST /app/v1/activate/complete`'in `liveQR` alanıyla, davetle **aynı tenant'ın** hizmetteki
  > (iptal yok, lokasyon aktif) bir ekranının penceresi içindeki (`TokenLifetime` +
  > `policy.LiveQRNetworkGraceSeconds`, aktivasyonda ölçü anı *şimdi*dir — sayfa yok) token'ını
  > okur: `CompleteByTap`'in sırası, `sun.Verify`'ın yerinde token doğrulaması
  > (`Activation.CompleteByLiveQR`, `liveQRActivationRefusal` — iki istemcinin tek kuralı).
  > (2) **Müdür onayı** — davetin çalışanının profil şubesinde (profil şubesi yoksa işletmenin
  > hiçbir yerinde) **çalışan** bir canlı QR ekranı yoksa sihirbaz *"My phone can't tap"* sunar;
  > istek bu tarayıcının/anahtarın onay bağına bağlı, 6 haneli eşleşme kodlu, 15 dk ömürlü bir
  > `activation_requests` satırıdır (00115); müdür panelde onaylar ya da reddeder (tek yön,
  > `audit_log`'da aktörüyle; kod hiçbir log'a ve `detail`'e girmez); tüketim ve onayın toplanması
  > **tek transaction'dır** (`invite.ActivateApproved` / `ActivateDeviceApproved`) — tarayıcıda
  > `POST /activate/approval/collect`'te, uygulamada onaylı isteği okuyan `approval/status`
  > çağrısında. Ekranlı lokasyonda istek **sunucuda** reddedilir (`ErrScreenAvailable`). "Çalışan
  > ekran" son 20 dk'da kod istemiş ekrandır; `last_seen_at` en fazla 10 dk'da bir damgalandığından
  > **kapatılan bir tablet kapıyı ancak son damgasından 10–20 dk sonra açar** (o arada istek
  > `screen_available` alır). Yönetici kendi telefonunu onaylayamaz (adres eşitliği, ADR 0037'nin
  > ruhu; sahip muafiyeti yok — telefonun başka yolu var). **Sınırı:** kural yalnız yazılı adresleri
  > karşılaştırır — yöneticinin hesabında adres yoksa, çalışanın adresi boşsa ya da ikisi farklıysa
  > (aynı kişi iki adresle) yakalamaz (ADR 0037 §3 seçenek C'nin adlandırılmış zayıflığı;
  > `employees.admin_user_id` bağı — A′ — gelince güçlenir).
  > **Kabul edilen bedel — daveti verenin onayı (kullanıcı kararı, 2026-11-20; ADR 0037'ye bağlı).**
  > Daveti veren yönetici linki kendi telefonunda açıp *"My phone can't tap"* diyebilir ve açılan isteği
  > kendisi onaylayabilir: o telefon plakete gitmeden aktive olur. Kazandığı yalnız aktivasyondur —
  > sonraki her check-in yine kanıt ister (§5 satır 6–7: IP ya da GPS; ikisi de yoksa `flag`, onay
  > kuyruğu). İz kalır: davet ve onay `audit_log`'da **aynı aktörle** görünür (`invite.code_shown_to_manager`
  > / `invite.code_emailed` satırının ve `activation.approved` satırının `actor_id`'si), yani ADR 0037'nin
  > denetim sinyali bu yolda da okunabilir. Kural eklenmedi, çünkü canlıdaki dört işletmenin dördü tek
  > sahiplidir ve bütün davetleri sahip verir: *"daveti veren onaylayamaz"* kuralı ekransız bir işletmede
  > müdür onayı yolunu tümden kapatırdı. (Ölçüm, M16-23 düzeltme turu: daveti vereni okumak için
  > migration gerekmiyordu — `audit_log_invite_delivery_idx` kapsar; engel ürün kararıdır, teknik değil.)
  > İkisi de `transactions` satırı yazmaz; her red `activation.failed` satırıdır (§4.6). Bedeli: canlı
  > QR'ın ~20 sn'lik penceresinde fotoğrafı anında iletilen kod, onay vermiş başka bir telefonu
  > o pencerede aktive edebilir (ADR 0045 §2.5'in check-in için kabul ettiği maruziyet; davet tek
  > kişilik ve tek tüketimlik). Testler: `TestNFCLessDB_*`, `TestAppNFCLessDB_*`,
  > `TestLiveQRActivationRefusal_IsTheOneRuleForBothReaders` (`internal/handler`), `internal/db`
  > `TestActivationRequestsCatalog`, `TestRLS_ActivationRequests_TenantIsolation`.

## Test edilenler (adlarıyla)

`TestSubmit_RecordsConsentAndIssuesNoSession` · `TestTap_CompletesAConsentedActivation` ·
`TestTap_RefusalsActivateNothing` · `TestTap_WithoutConsentIsNotPending` ·
`TestE2E_ActivationFlow` · `TestE2E_ReplayedSUNCannotActivate` ·
`TestE2E_ConcurrentActivatingTapsProduceExactlyOneSession` ·
`TestE2E_ForeignTenantPlaqueCannotActivate` · `TestE2E_DeadPlaqueCannotActivate` ·
`TestE2E_ExpiredInvitationCannotActivate` · `TestE2E_ConsentWithoutATapActivatesNothing` ·
`TestE2E_SecondDeviceRevokesTheFirst` · `TestStatus_ReportsTheStateWithoutNamingAnybody` ·
`TestConsumeInvite_RequiresConsentFromTheSameBinding` ·
`TestDecide_FirstTapAfterActivationIsNotPractice` · `TestDecide_NoNewRecordIsEverPractice`.

**Not — SDM MAC üretimi.** E2E testleri gerçek MAC'li URL ister. 2026-10-07'den
beri bu üretim `internal/sun/mint.go`'da (`MintTapPath`, AN12196 KAT'ına sabit,
`mint_test.go`); `internal/handler/sunurl_test.go` artık onu çağırır, test tarafındaki
ikinci kopya kalktı.

## Denetim 2. tur düzeltmeleri (2026-10-04)

- **Başarı kendi sayfasında:** aktivasyon dokunuşu `/t?…` adresinde onay
  göstermez; `303 → /activate/complete` (`tappa_activated` işaretiyle kapılı,
  yenilemede aynı). Eski hâl, yenilemede harcanmış sayacı butonlu tap sayfası olarak
  açıyordu; buton yalnız `sys:sun-invalid` reddi yazıp gerçek dokunuşu 60 sn
  debounce'a sokuyordu. **Yapılmayan (§5'e dokunduğu için):** canlı oturumla
  harcanmış bir sayacın önizlemesinde butonsuz sayfa göstermek — bugün o buton
  §4.6 gereği kaydedilen bir reddi üretiyor; davranışı değiştirmek ayrı karar.
- **İşaret temizliği:** link açmak ve onay vermek eski `tappa_activated`'ı siler;
  bu tarayıcıda başka bir aktivasyon çerezi varken `status` asla `done` demez.
- **Dürüst inişler:** iptal edilmiş oturumla dokunuş `/activate?from=signedout`
  ("This phone was signed out"); `from=tap` metni linkin hâlâ geçerli olduğunu vaat
  etmez.
- **Hizmet dışı plaket** de aynı genel reddi alır (durumu imzadan önce bilinir).
- **Deaktive çalışanın canlı oturumu** bekleyen aktivasyona rağmen sıradan tap
  sayfasında kalır → §5 satır 4 kaydı + güvenlik uyarısı. **Bedeli:** ayrılmış bir
  çalışanın oturumunu taşıyan telefonu yeni çalışana DOKUNUŞLA devretmek mümkün
  değil — yeni çalışan başka bir tarayıcıda kurmalı ya da çerezler silinmeli. Ürün
  kararı bekliyor.

## Numara ve birleştirme (çözüldü, 2026-10-09)

Bu iş önce migration 00026, sonra 00030 ve ADR 0020, sonra 0025 olarak yazıldı;
`m10-a1` (00026–00034, ADR 0020–0025) `main`'e birleşince dal `origin/main`'in
üstüne yeniden temellendirildi ve son numaralar **migration 00035**, **ADR 0026**
oldu. Goose sırası artık düz (34 → 35); `-allow-missing` gerekmez.

## Geliştirme aracı (2026-10-07)

Masaüstü tarayıcı plakete dokunamaz; aktivasyon ise yalnız gerçek NFC dokunuşunda
tamamlanır. **`POST /dev/simulate-tap`** doğrulamayı ATLAMAZ: bekleyen aktivasyonun
(yoksa canlı oturumun) işverenine ait aktif, duvardaki bir plaketi seçer (çalışanın
kendi lokasyonu öncelikli; isteğe bağlı `tag`), `Verifier.MintNextTapForDevelopment`
ile **`last_ctr+1`** okumasının URL'sini KEK'le açılan plaket anahtarıyla üretir
(`internal/sun/mint.go`; anahtar ve MAC loglanmaz, anahtar `Zero`'lanır) ve tarayıcıyı
`/t?…`'ye 303'ler. Sonrası gerçek dokunuşla aynıdır: `CompleteByTap` → `sun.Verify` →
atomik ilerletme; canlı oturumla sıradan tap sayfası.

**Kapı — dört kat:** (1) `cmd/tappa/main.go` aracı yalnız `handler.DevToolsEnabled(cfg)`
iken kurar ve router'a ekler; (2) `DevTap.Mount` aksi hâlde hiç rota kaydetmez;
(3) `DevTap.Simulate` her istekte yeniden 404 verir; (4) `internal/sun` yalnız
`Verifier.WithDevelopmentMinting(cfg)` ile yapılmış bir kopyada basar — `NewVerifier`
varsayılanı `ErrDevMintingDisabled` döner. `DevToolsEnabled` = **açık
`TAPPA_DEV_TOOLS=1`** (güvenlik denetimi: ortam ve base URL'in ikisi de VARSAYILANLI,
yani yokluk açmamalı; `config.Load` bayrak `TAPPA_ENV=dev` dışında verilirse süreci
BAŞLATMAZ) **VE** `TAPPA_ENV=dev` **VE** loopback `TAPPA_BASE_URL`. Bayrak yalnız
`.env.example`'da belgelenir, deploy manifestlerinde yok. Origin kontrolü loopback
eşdeğerlerini (localhost ↔ 127.0.0.1, aynı şema ve port) kabul eder. Üretim (`deploy/k8s`:
`TAPPA_ENV=prod`, `https://taptime.mt`) iki koşulu da sağlamaz. Form `Origin`
(yoksa `Sec-Fetch-Site: same-origin`) ister. Ekranlardaki kesikli **DEV ONLY** şeridi
yalnız `EnableDevTools` çağrılmış (ve kapıyı geçen) bir dağıtımda görünür: bekleme
ekranı (yeni sekme), `/activate/complete`, "already set up", sonuç sayfası. Tap
sayfasında yok. Testler: `TestDevToolsEnabled_IsDevOnALoopbackAddressOnly`,
`TestDevTap_DoesNotExistOutsideDevelopment`, `TestDevStrip_OnlyOnADevelopmentDeployment`,
`TestDevTapDB_ASimulatedTapActivatesThroughTheRealPath`.

## Kısaltma notu (2026-11-02, kullanıcının §9 kararı)

Karar 1'in dört adımı **üçe** indi (`GET /activate?step=1..3`): (1) hoş geldin + gizlilik bildirimi +
tek düğme *"Agree and continue"* (tek form) · (2) hazırlan · (3) bekleme ekranı. **Onay kutusu
kalktı:** `consent=yes` değeri düğmenin üzerindedir (gizli alan değil), yani sunucunun değişmeyen
denetimi yine birinin düğmeye bastığını ölçer; değersiz POST yine reddedilir, iz bırakır (`failAttempt`)
ve hiçbir şey kaydetmez. Başka çalışanın oturumunu devralma kutusu **kalır** (`required`): okuma
metni değil, güvenlik denetimidir; uyarılar düğmenin üstünde, bir kez görünür. Bildirim üç kısa
maddedir ve şunları korur: ne kaydedilir, ne amaçla (*"{işveren} uses Taptime to record your
shifts"*), ne kadar saklanır, sorumlu (işveren), işleyen (Taptime), erişim/düzeltme yolu (müdür). **Bu,
Art. 13'ün tamamını karşıladığı iddiası değildir:** hukuki dayanak ne eski ne yeni bildirimde yazılıdır
ve metin hukuk incelemesini bekler. Metinde *"controller"* yerine *"responsible"* yazar; bu, hukuk
incelemesine bırakılmış bir sade dil tercihidir. Onaysız ziyaret her adımda 1'e kısılır; aralık
dışı numara (eski `?step=4` bağlantısı) `/activate` gibi davranır. Şema, `invite.RecordConsent`,
denetim eylemi ve bağlama **değişmedi** — yalnız arayüz hareketi değişti. Tek aktivasyonun bütçe
maliyeti 8 → 7 istek; hiçbir sınır değişmedi (`ratelimit.go`). Başlık için ADR 0023'ün 2026-11-02 notu.
Testler: `TestWizardStep_ClampsAndStaleLinksAreSafe`, `TestWizard_TheAgreeButtonIsTheOnlyForm`,
`TestWizard_TheNoticeKeepsItsFacts`, `TestWizard_TheWarningsSitAboveTheAgreeButtonOnce`,
`TestSubmit_ConsentIsRequired`. Yukarıdaki Karar 1 metni tarihsel olarak yerinde bırakıldı.

## Kısa bildirim ve şartlar penceresi notu (2026-11-03, kullanıcının §9 kararı)

Kullanıcı: *"activasyon icin step 1 sayfasini daha anlasilir ve basit yaparmiyiz daha kisa bir aciklama ve
sartlari kabul ettigi asamada yazinin ustune bir link ile acilir bir pop up orada ise gpdr detayi gibi
detaylari kullanim sozlesmesi vs."* 1. adım artık tek
kısa paneldir (liste ve alt başlık yok); düğmenin hemen üstünde *"By continuing, you agree to the **terms and
privacy details.**"* bağlantısı vardır. 2026-11-02 notunun *"üç kısa madde"*si buraya taşındı ve genişledi:
pencere (*"Terms and privacy"*) sorumlu, kaydedilenler, çerez, amaç, süre, haklar ve `/legal/privacy` +
`/legal/terms` bağlantılarını (yeni sekme) taşır. **Hâlâ Art. 13'ün tamamını karşıladığı iddiası değildir;**
hukuki dayanak yazılı değildir, metin hukuk incelemesini bekler.

**Mekanizma betik değildir:** 1. adım betik yüklemez, sihirbaz betiksiz çalışır. Pencere CSS `:target`'tır
(`#terms`, `.terms-sheet`, sunucuda çizilir, formun dışında). Aç/kapa bir parça gezinmesidir: sayfa yeniden
yüklenmez, devralma kutusu işaretini korur, adrese kod değil yalnız parça eklenir. *Close* `#terms-open`'a
(açan bağlantıya) gider, çıplak `#`'e değil: odak bağlantıya döner ve kısa telefonda düğme ekrandan kaçmaz.
Pencere açıkken sihirbazın öteki çocukları `visibility:hidden` olur (sekme sırası ve erişilebilirlik ağacı;
`:has` desteklemeyen tarayıcıda arkada erişilebilir kalırlar); accent almaz. Odak tuzağı yoktur.

**Metin düzeltmesi (ölçüldü):** *"as set by your employer"* düştü, cümle *"Kept for {N} years."*tir. Süre
`TAPPA_RETENTION_YEARS` dağıtım ayarıdır; hiçbir işletme onu değiştiremez, yani cümle yanlıştı ve aynı ekrandaki
yapılandırma bildirimiyle de çelişiyordu. Bu sayı için **saklama süresini uygulayan bir silme akışı da yoktur**
(Q13 açık); ekran süreyi söyler, kod onu henüz uygulamaz.

**Metin düzeltmesi (denetim, aynı gün):** *"Nothing is recorded between taps."* düştü, yerine *"Your location is
never tracked between taps."* geldi: dokunuşlar arasında kayıt doğabilir (manuel kayıt, `punch_claims`). Konum artık
*"if your phone shares it"* diye koşulludur: reddedilir, alınamaz ya da betik kapalıysa kayıtta konum yoktur
(`web/static/js/tap.js`). Panel ve pencere aynı cümleleri taşır.

**Bu sürüm üretime çıkmamalı, karar alınmış değildir:** as of 2026-11-03 https://taptime.mt/legal/privacy ve /legal/terms üretimde hâlâ *"not published yet / nothing on this page is in force"* bloğunu gösteriyor (curl ile okundu) ve /legal/terms Taptime ile abone olan kuruluş arasındaki sözleşmeyi anlatıyor; çalışan onun tarafı değil. Dolayısıyla 1. adımın şartlar bağlantısı, metinler
yayınlanana ve *"you agree to the terms"* ifadesini bir hukukçu netleştirene dek üretime ulaşmamalı. *"Kept for N
years"* ve silme hakkının arkasında henüz kod yoktur (Q13); ikisi de M8-06 pilot kapısının mevcut Q13 maddesine bağlıdır.
Dal `main`'e birleşirse deploy olur (CLAUDE.md §10), kapı birleştirmeden önce okunur.

**Süre ve haklar pencereden kalktı (aynı gün, kullanıcının ikinci §9 kararı):** *"term and privacy popup i icin
verilerin ne kadar tutuldugu bilgisini vermeyelim ve your right kismina gerek yok full documents icin de daha fazla
bilgi icin buralari ziyaret edebilirsiniz gibi bir ibare kullanabiliriz"*. Pencerede artık sorumlu, kaydedilenler,
amaç ve *"For more information, visit:"* + iki bağlantı vardır; *"How long"*, yapılandırma bildirimi, *"Your rights"*
ve *"Full documents"* başlığı yoktur. Bu notun ve 2026-11-02 notunun süre ve haklardan söz eden cümleleri o günün
ekranını anlatır, tarihsel olarak yerinde kalır; bu notun yukarıdaki *"Kept for N years"* cümlesi artık ekrandaki bir
cümleyi anlatmaz, Q13'ün gerçek boşluğu (silme kodu ve silme aracı yok) açık kalır. 2026-11-02 notu bildirimin
*"ne kadar saklanır"*ı koruduğunu, M5-02 kartı içeriğin *"mesai kaydının ne kadar saklandığı (Q13)"*nı taşıdığını
yazıyordu: **bu karar o ikisinden sapar.** Sihirbaz artık saklama süresi ve hak beyanı **vermiyor**; bunları bağlantının arkasındaki yayınlanmış gizlilik politikası taşımak zorunda (GDPR Art. 13(2)(a), (b)) ve pilot kapısı bunu yayından **önce** doğrulamalı. Karar alınmış değildir: bugün o politika üretimde yayında değil. `ActivateView.RetentionYears` ve `ShowConfigNotice` son okuyucularını
yitirdiği için silindi; bildirimi pinleyen test konusuz kaldığı için silindi; `TAPPA_RETENTION_YEARS`
yapılandırmada zorunlu ve aynı aralıkta kalır, ürün kodunda okuyanı yoktur.

Şema, `invite.RecordConsent`, denetim eylemi, bağlama ve sunucunun `consent=yes` denetimi **değişmedi**; 2. ve 3.
adım, logo ve devralma mantığı değişmedi. Testler: `TestWizard_TheNoticeKeepsItsFacts`,
`TestWizard_TheTermsLinkSitsDirectlyAboveTheButton`, `TestWizard_TheTermsSheetIsOutsideTheFormAndNeedsNoScript`,
`TestCompiledCSS_TheTermsSheetOpensOnTargetAndReserves44px`, `TestCompiledCSS_TheTermsSheetStaysModalDimmedAndOnPalette`,
`TestWizard_EveryStepPointsOnlyAtItsOwnFlow`.

## M11 notu (2026-10-11) — değişmez; K-1b, K-35

Bu ADR **değişmez.** Kullanıcı kararı **K-2** (2026-10-09): aktivasyon dokunuşu punch değildir —
dış API'de de ilk punch ikinci dokunuştur ([ADR 0028](0028-dis-api-anahtar-akis-webhook.md); plan §2
madde 1). Holding ([ADR 0027](0027-holding-ve-capraz-tenant-dokunusu.md)) iki şeyi adlandırır:

- **K-1b (kullanıcı kararı, 2026-10-10):** aktivasyon yalnız **davetin tenant'ının** aktif plaketinde
  tamamlanır — aynı holding'deki eş tenant'ın plaketi de aktivasyon için *"yabancı plaket"*tir;
  ilerletmeyen ön kontrol (`PreviewWithoutReplayProtection`) onu sayaç ilerlemeden reddeder
  (*"Güvenlik değerlendirmesi"*nin *"Tenant"* maddesi aynen). Bedeli: yalnız KF'de çalışan bir KM
  çalışanı da ilk kez bir **KM** plaketine dokunmalıdır.
- **K-35:** canlı oturumu **ve** bekleyen (bağlı) bir aktivasyonu olan tarayıcıda, plaketin tenant'ı
  davetinkinden **farklı** ve oturumun **eşiyse**, dokunuş bir aktivasyon hatası değil sıradan bir
  holding dokunuşudur (`internal/handler/tap.go:369-385` aksi hâlde onu yabancı plaket aktivasyon
  hatasına çevirirdi); plaketin tenant'ı davetinkiyle aynıysa aktivasyon yine tamamlanır (Karar 3).
  Oturumsuz tarayıcıda değişiklik yoktur.
- QR ile aktivasyon yine yoktur (Bedel 3) — çapraz QR da aktive edemez. *(2026-11-20, M16-23: basılı
  QR için hâlâ doğru; canlı QR davetin **kendi** işletmesinin ekranıyla aktive eder — bir eşin ya da
  yabancının ekranı reddedilir, `foreign_tenant_screen`.)*

## Çerez denetimi notu (2026-11-11, kullanıcının §9 kararı)

**Ölçülen olay (üretim log'u + DB, 2026-11-11, Kebab Manufacturing).** A çalışanının daveti çalıştı:
`GET /activate?code=… 303` → `GET /activate 200` (markalı sihirbaz `/brand/theme/…` ve `/activate/logo/…`
yükledi) → `POST /api/activate` → dokunuş → tamam. B çalışanı **başka bir telefonda** geçerli bağlantıları
defalarca açtı: her seferinde `GET /activate?code=… 303` → `GET /activate 200`, ama **hiç** tema/logo isteği ve
**hiç** `POST /api/activate` yok. `?code=` dalındaki 303 yalnız `startActivation`'dan gelir ve o yanıt aktivasyon
çerezini yazar; markasız 200 ise çerezsiz `/activate`'in cevabıdır (`problemNoLink`, *"Ask your manager to send it
again"*). Okumamız: B'nin tarayıcısı çerezi yönlendirilen GET'te geri göndermedi. **Hangi tarayıcı olduğu
bilinmiyor** (user-agent log'lanmıyordu); bir e-posta uygulamasının iç tarayıcısı ya da çerezi kapalı bir tarayıcı
olabilir, ölçülmedi. Ekranın tavsiyesi müdüre daveti iki kez yeniden gönderttirdi; her yeniden gönderim öncekini
iptal ettiği için B'nin eski bağlantıları sonra *"This link can't be used"* gösterdi.

**Karar.** `startActivation` artık `/activate?cookiecheck=<unix saniye>`'ye yönlendirir (`cookieCheckURL`). İşaret
veri değildir: kod ve sır taşımaz, yalnız çerezi yazan yanıtın **sunucu** saatini taşır. `landWithoutLink` sırası
korunur — canlı oturum yine önce *"already set up"* alır, `from=tap` / `from=signedout` değişmez — ve **işaret taze,
çerez yoksa** `problemNoLink` yerine yeni `problemCookieLost` çizilir (aynı `pages.Problem` şablonu, yeni bileşen yok,
markasız). **Taze** = en çok 2 dakika eski, sunucu saatinin en çok 30 sn önünde (`cookieCheckMaxAge`,
`cookieCheckSkew`; denetim bulgusu 2): eski, bozuk ya da gelecekten bir işaret — eski bir sekmenin yenilenmesi, yer
imi, elle yazılmış URL — eskisi gibi `problemNoLink` alır, çünkü *"your link still works"* yalnız geçerli bir
bağlantının çerezi az önce yazdığı anda doğrudur. Metin (kullanıcının §9 onayıyla, denetim sonrası):

- *"Open your activation link in your browser"*
- *"This window can't finish setup — it didn't keep what setup needs."*
- *"Go back to the message your workplace sent and copy the link from there — this page's address won't work. Paste
  it into your phone's main browser (for example Chrome or Safari) and follow the steps there. Your link still works —
  you don't need a new one. Already there? Allow cookies for this site and open the link again."*

Kişi **mesaja** geri gönderilir, bu sayfaya değil: bu ekranda adres çubuğu `/activate?cookiecheck=…` tutar ve iç
tarayıcıların *"Open in Chrome/Safari"* düğmesi **o** adresi açar; çerezi hiç almamış bir tarayıcıda o adres
çalışamaz. (İlk sürümün metni *"Open this link in your browser"* / *"Copy the link your workplace sent you and paste
it into Chrome or Safari…"* idi.)

İşaret **ve** çerez varsa sayfa, işaretin yaşına bakmadan, bir kez daha çıplak `/activate`'e 303 verir: işaret adres
çubuğunda kalmamalı. Bedeli tek aktivasyonda bir istek (7 → 8, logolu işletmede 8 → 9); hiçbir sınır değişmedi (`ratelimit.go`; tavan 600). İşareti iki
çağıran da taşır (`Page`'in `?code=` gelişi ve `Continue`'nun onaylı devralması — ikisi de o yanıtta çerezi yazar);
`Submit`'in `?step=2` yönlendirmesi taşımaz, çünkü o istek çerez **geldiği** için koştu.

**Log.** Dal bir INFO satırı yazar: `"activation cookie did not return"`. Anlamı **"taze işaret çerezsiz geldi"**dir;
tek başına bu tarayıcının kendisine verilen bir çerezi düşürdüğünü **kanıtlamaz**: iç tarayıcının *"Open in
Chrome/Safari"* devri işaretli URL'yi çerezi hiç almamış bir tarayıcıya taşır ve o istek de buraya, çoğunlukla
`embedded_browser=false` ile düşer (denetim bulgusu 1b). Alanlar `ip`, `device` (`coarseDevice`'ın
kapalı sözlüğü, ör. *"Android Chrome"*) ve `embedded_browser` (bool: Android WebView'in `; wv)` imi ya da
iPhone/iPad'de `Safari/` jetonunun yokluğu — `embeddedBrowser`). User-agent'ın kendisi, kod ve çerez yazılmaz
(§7, §4.1). Satır bilinmeyen bütçesiyle sınırlıdır (`anonFail` gibi), çünkü işaret herkese açık bir URL'dir.

Testler: `TestPage_CookieCheck`, `TestPage_CookieLostScreenSaysTheLinkStillWorks`,
`TestPage_CookieLostIsLoggedCoarsely`, `TestPage_CookieLostLogIsBounded`, `TestEmbeddedBrowser`; `TestPage_ValidCodeMovesIntoCookieAndRedirects`
artık işaretli `Location` bekler, `TestNoLogLineEverCarriesTheCode` yeni dalı da tarar.

**Not (2026-11-17) — hangi tarayıcı onay verdi, hangisine dokunuldu.** Ölçülen: bir çalışanın iPhone'unda altı
`activation.consented` satırı ve altı `GET /t` → `/activate?from=tap` → *"Finish setup in this browser"* gösterimi;
onay veren sekmeler bu arada `/activate/status`'u yoklamaya devam etti. Hangi tarayıcıların işe karıştığı
**ölçülmedi** — iki taraf da tarayıcıyı adlandırmıyordu; iç posta tarayıcısı ya da gizli sekme yalnız bir
varsayımdır. İki ek, davranışı ve metni değiştirmeden: (1) `?from=tap` dalı aynı sözlük ve aynı bilinmeyen
bütçesiyle bir INFO satırı yazar, `"activation tap reached a browser without a consented activation"` (`ip`,
`device`, `embedded_browser`; bütçe aşılınca tek WARN, `at=activate_from_tap`); (2) `activation.consented`
detayı `device` ve `embedded_browser` taşır (ikincisi bu satırda **açıkça** `false` da yazılır; öteki aktivasyon
satırlarının biçimi değişmez). User-agent'ın kendisi yine yazılmaz. **Okuma tuzağı:** (1)'in satırı yalnız tarayıcıda okunabilir **hiç**
aktivasyon çerezi yokken yazılır; onaysız bir çerez taşıyan tarayıcı `?from=tap`'te sihirbazı görür ve satır
yazmaz — yani satırın **yokluğu**, dokunuşun onay veren tarayıcıya ulaştığı anlamına gelmez. Kurulu (oturumu canlı)
telefon da *"already set up"* görür ve satır yazmaz. Testler: `TestPage_FinishHereTapIsLoggedCoarsely`,
`TestPage_FinishHereLogIsBounded`, `TestPage_FinishHereSetUpPhoneIsNotLogged`,
`TestSubmit_ConsentNamesTheBrowser`; `TestTap_CompletesAConsentedActivation` ve `TestFailures_AreAudited` öteki
satırlarda `embedded_browser` olmadığını sabitler.

## Not — ADR 0051 (2026-11-25, M16-50)

Uygulamada e-posta + parolayla giriş bir aktivasyon daveti (`origin='password'`, 24 sa) basar; **tamamlanma değişmez** — plaket, canlı QR ya da müdür onayı. Q55 (b) seçildiği
için operatörün işaretlediği inceleme işletmesinde (`store_review_flags`) basılı statik QR da tamamlar; başka hiçbir işletmede QR aktive etmez (M16-56). Her tüketim kişinin
öteki bekleyen davetlerini iptal eder (ADR 0051 §2.4.5).

## M17-07 notu (2026-12-15) — arşivden çıkarma (ADR 0052 K3)

Akış değişmez. Arşivden çıkarılan kişi `invited`'a döner ve bu ADR'nin aktivasyonundan yeniden geçer: onay bağı ile ilk gerçek NFC
dokunuşu, canlı QR ya da müdür onayı. Arşivden çıkarma aynı işlemde kişinin bekleyen davetlerini iptal eder, yani eski onay bağları
ölür. Açık müdür onayı istekleri geri çekilir. Onaylanmış ama toplanmamış istek davet iptaliyle toplanamaz. Eski telefonun oturumu ve
uygulama cihazı da iptal edilir, bu yüzden o telefonun sonraki dokunuşu kayıt yazmadan aktivasyona gider (ADR 0010 T59 notunun dalı).
Ölçüldü: `TestUnarchiveE2E_TheOldPhoneAndTheOldLinksAreDeadAndANewLinkActivates`, eski bağ etkinleştirmez, yeni link etkinleştirir.
Ayrıca `TestNFCLessDB_AnApprovedUncollectedRequestDiesWithTheUnarchive`. Ayrıntı ADR 0010'un M17-07 notunda.
