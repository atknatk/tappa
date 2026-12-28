# ADR 0045 — İsteğe bağlı native personel uygulaması ve NFC'siz telefonlar

- **Durum:** Kabul edildi (2026-11-14) — kullanıcı, **olduğu gibi** (M16-01; aşağıdaki *"Kabul notu"*). Önerildi:
  2026-11-13.
- **Tarih:** 2026-11-13 · **Dal:** `plan/m16-mobil` (yalnız belge) · **Plan:** [docs/plan/m16-mobil.md](../plan/m16-mobil.md)
- **Karar veren:** kullanıcı (ürün sahibi), 2026-11-12/13. Kullanıcının **açık** kararları yalnız beş tanedir ve bu
  belge onları kaydeder, yeniden tartışmaz: (1) native uygulama **isteğe bağlı**, tarayıcı akışı kalır; (2) **tamamen
  native** — Swift/SwiftUI, Kotlin/Compose, Node içeren yol (RN/Expo) dışarıda; (3) NFC'siz telefon için **statik ve
  canlı QR birlikte**; (4) NFC'siz aktivasyon **canlı QR varsa onunla, yoksa müdür onayıyla**; (5) **attestation Faz E'de
  yalnız rapor**. Geri kalan her şey — mekanizmalar, adlar, yerler, retler, faz sırası — **plan önerisidir**:
  *(Plan önerisi — kullanıcı 2026-11-12'de planı gördü ve yazılmasını onayladı, ayrıca karar vermedi; M16-01'de ADR kabulüyle kesinleşir.)* Bölümlerde *"karar"* ya da *"plan önerisi"* diye ayrıca işaretlidir. **2026-11-14'ten beri plan önerileri de
  karardır** — ADR olduğu gibi kabul edildi; işaretler tarih için yerinde bırakıldı — **açık bir soruya bağlı maddeler
  hariç** (Q35–Q42; bkz. *Kabul notu* md. 1).
- **İlgili:** ADR 0001 (stack) · ADR 0004 (policy motoru; §8 *kanal sunucudan türetilir*) · ADR 0005 (kabul edilen
  riskler; risk 1 / A4 buddy punching) · ADR 0006 (debounce sunucu zamanı) · ADR 0017 (Android encode rölesi — repodaki
  ilk Kotlin/Gradle açılımı) · ADR 0026 (aktivasyon ilk NFC dokunuşunda; **Bedel 3**) · ADR 0032 (iş günü, tahmini yön) ·
  ADR 0038 (`transactions` INSERT sütun listesi) · CLAUDE.md §1, §4.1–§4.7, §5, §9 · open-questions A1–A4, P6, Q11, Q15, Q16.
- **Atıf kuralı:** `file:line` atıfları `origin/main` `70e8a016`'ya göredir; **Okundu** = dosyadan okundu, çalıştırılmadı.
  **Doğrula** = bu belgeyi yazan doğrulayamadı; ilgili kart ölçer ve sonucu buraya not olarak yazar.

---

## 1. Bağlam — neden şimdi

Bugünkü akışın dört ölçülmüş ya da kayıtlı boşluğu var; dördü de tarayıcının yapamadığı bir şeyden doğuyor:

1. **iPhone 7–X gerçek NFC kanıtı veremiyor (P6).** Bu telefonlar plaketi arka planda okumaz; çalışan kalıcı olarak
   statik QR'a düşer, `base:qr-requires-ip` gereği mekânın Wi-Fi'ına bağlı değilse **her gün `flag`** üretir
   (open-questions P6, M5-08 kartı). Bu telefonlar Core NFC ile **ön planda** NDEF okuyabilir — ama yalnız bir
   uygulama içinden.
2. **NFC'siz telefon aktive olamıyor (ADR 0026 Bedel 3).** Aktivasyon yalnız gerçek NFC dokunuşunda tamamlanır;
   QR fiziksel dokunuş kanıtı taşımadığı için bilinçli olarak dışarıda. ADR 0026 çözümü *"ayrı bir ürün kararı"* diye
   bıraktı (`docs/adr/0026-aktivasyon-ilk-nfc-dokunusunda.md:92-94`).
3. **"Kim" kanıtı bir taşıyıcı (bearer) çereze dayanıyor.** `tappa_session` (`internal/session/cookie.go:33`,
   `Max-Age` ~1 yıl, `:43`) kopyalanabilir; iOS Safari ITP altında ömrü **ölçülmedi** (Q11, açık).
4. **Web sahte konumu göremiyor (A3).** GPS-only `ok` bir beyandır; Q16 bunu bilerek kabul etti.

Uygulama bu dördüne de dokunur; ama ürünün vaadi *"uygulama kurulumu yok"*tur (CLAUDE.md giriş paragrafı,
handoff §1). Kullanıcının kararı bu gerilimi **isteğe bağlılıkla** çözer.

## 2. Karar

### 2.1 Uygulama isteğe bağlıdır ve eklemelidir

- **Karar (kullanıcı):** native uygulama isteğe bağlıdır; tarayıcı akışı **değişmez ve tam desteklenir**. Uygulamasız
  bir çalışan bugünkü her şeyi yapar.
- Bu alt bölümün aşağıdaki **üç maddesinin üçü de plan önerisidir** *(kullanıcı 2026-11-12'de planı gördü ve
  yazılmasını onayladı, ayrıca karar vermedi; M16-01'de ADR kabulüyle kesinleşir)*:
- **(Plan önerisi) Aynı plaket, aynı URL.** Plaketin NDEF kaydı `TAPPA_BASE_URL` + `/t` taşır (`internal/handler/tap.go:282`,
  `PlaqueTapBase` `:290`; üretimde `https://taptime.mt` — `deploy/k8s/43-redirect-ingress.yaml:7`). Uygulama kuruluysa
  bu URL iOS Universal Link / Android App Link ile uygulamayı açar; değilse tarayıcıyı. Plaket yeniden kodlanmaz.
- **(Plan önerisi) Sunucu otoriterdir.** Aynı `tap.Decide` + policy motoru karar verir; uygulama ek kanıt taşıyan ince bir
  istemcidir, karar vermez, SUN doğrulamaz, yön hesaplamaz.
- **(Plan önerisi) Çalışan tap ekranı kuralları uygulamada da geçerlidir** (CLAUDE.md §9): tek ekran, tek düğme (M15'in sayılı
  *"Not right?"* istisnasıyla), onay ekranında düğme yok, tenant markasının sayılı slotları. Uygulama ekranları tarayıcı
  ekranlarının **eşidir**; bir farklılık §9 sorusudur.

### 2.2 Stack: tamamen native

- **Karar (kullanıcı):** iOS **Swift + SwiftUI**, Android **Kotlin + Jetpack Compose**; React Native / Expo dışarıda —
  Node ister, CLAUDE.md §1 Node'u yasaklar.
- Bu alt bölümün geri kalanı **plan önerisidir** *(Plan önerisi — kullanıcı 2026-11-12'de planı gördü ve yazılmasını onayladı, ayrıca karar vermedi; M16-01'de ADR kabulüyle kesinleşir.)*
- **Reddedilenler (öneri):** Flutter / Kotlin Multiplatform —
  NFC, App Attest ve Play Integrity yine native köprü ister, uygulama küçüktür; ortak katmanın kazancı ikinci bir
  toolchain'in bedelini karşılamaz.
- **Yer:** bu repoda `mobile/ios/` ve `mobile/android/`. İkisi de Go modülünün **dışında**dır (`go build ./...`
  görmez). Repodaki mevcut `android/` dizini **başka bir uygulamadır** — ADR 0017'nin plaket encode rölesi
  (`android/README.md`, paket `mt.taptime.relay`) — ve yerinde kalır; taşımak M16'nın parçası değildir.
- **Üçüncü parti SDK yok:** Firebase, analitik, çökme raporlama SDK'sı yok. Her bağımlılık CLAUDE.md §1 gereği önce
  sorulur; aday sorular open-questions **Q36** (mobil) ve **Q37** (Go tarafı).
- Kotlin/Gradle zinciri repoda ADR 0017 ile **tek bir dizin için** açılmıştı (`android/settings.gradle.kts` başlık
  yorumu). Bu ADR onu `mobile/android/`'e, Swift/Xcode zincirini `mobile/ios/`'a genişletir; kabulü CLAUDE.md §1'e
  bir satır olarak girer (M16-01).

### 2.3 Kimlik: dışa aktarılamayan cihaz anahtarı, taşıyıcı token yok

Bu alt bölüm **plan önerisidir** *(Plan önerisi — kullanıcı 2026-11-12'de planı gördü ve yazılmasını onayladı, ayrıca karar vermedi; M16-01'de ADR kabulüyle kesinleşir.)*

- Uygulama aktivasyonda bir **P-256 anahtar çifti** üretir: iOS Secure Enclave, Android Keystore (StrongBox varsa
  orada). Özel anahtar **cihazdan çıkamaz**; sunucu yalnız açık anahtarı saklar (`app_devices`, §6 beşlisiyle).
- **Uygulamada taşıyıcı token yoktur.** Etkin bir cihazın her durum değiştiren isteği, sunucunun verdiği **tek
  kullanımlık nonce** dahil bir kanonik metin üzerinden imzalanır. Kopyalanan bir istek ya da çalınan bir dosya ikinci
  bir istek üretemez. **İki istisna, tekrar korumalarıyla:**
  - *bağla* (`activate/bind`) henüz bir cihaz satırı yokken gelir; nonce `device_id`'ye bağlı olduğu için alamaz.
    Tekrarı davetin kuralı karşılar: onay + bağ sunucuda saklanır ve sonraki bir bağ öncekini **taşır**, eski bağla
    tamamlama reddedilir ve hiçbir şey tüketilmez (ADR 0026 *"Güvenlik değerlendirmesi"*, ilk madde).
  - *tamamla* (`activate/complete`) bağlı ama etkin olmayan cihazdan gelir; etkin olmayan cihaza nonce verilmez. Tekrar
    koruması SUN'un atomik `ctr`'ıdır — aynı okuma `sun.Verify`'dan ikinci kez geçemez (CLAUDE.md §4.4,
    `internal/sun`) — ve davetin tek ifadeli tüketimidir; imza bağlı anahtarla. **Canlı QR'la tamamlama (Faz D,
    M16-23) bu varyantta `ctr` yoktur:** koruma yalnız davetin tek ifadeli tüketimidir; canlı QR token'ı **tek
    kullanımlık değildir** (~20 sn içinde herkes okuyabilir).
  (Öneri: kanonik metin = yöntem, yol, gövde özeti, nonce, cihaz kimliği; nonce kısa ömürlü, tek ifadeli atomik
  tüketim — `ctr`'ın disiplini, CLAUDE.md §4.4'ün şekli: `UPDATE … WHERE consumed_at IS NULL … RETURNING`, 0 satır →
  ret.)
- **Anahtar erişim denetimi biyometri içermez** (§4.1, §3'te ayrıntı): iOS'ta `kSecAttrAccessibleWhenUnlockedThisDeviceOnly`
  izinli; `.biometryAny`, `.biometryCurrentSet`, `.userPresence` yasak. Android'de `setUserAuthenticationRequired`
  yasak. Telefonun ekran kilidi bizim katmanımız değildir; kilidi açık telefon anahtarı kullanabilir.
- **Tenant bilinmeden çözümleme.** İmzalı istek geldiğinde tenant henüz bilinmez ve FORCE RLS altında `tappa_app`
  `app_devices`'ı göremez. Cihaz kimliğinin (ve Faz D'de ekran oturumunun, eşleşme kodunun) çözümü `00003`'ün
  `resolve_session_by_token_hash` desenindeki dar bir SECURITY DEFINER fonksiyonudur: sahibi `tappa_resolver`, en çok 1
  satır, sütun düzeyi GRANT, `SET search_path = pg_catalog, pg_temp`. Tenant çözüldükten sonra her şey `SET LOCAL
  app.tenant_id` altında normal sorgudur.
- **Aktivasyon iki adımdır:** *bağla* (davet kodu + onay + açık anahtar; ADR 0026'nın onay POST'u gibi tüketmez, cihazı
  etkinleştirmez) ve *tamamla* (bağlı anahtarla imzalı, ilk gerçek NFC okumasının SUN URL'si): `CompleteByTap`'in sırası —
  aynı tenant'ta aktif plaket → `sun.Verify` (atomik `ctr`, §4.4) → tek ifadeli tüketim. `transactions` satırı yazmaz.
- **Doğrulama ayrı bir pakette** yaşar (öneri: `internal/appdevice`). CLAUDE.md §3'ün `internal/sun` için *"Kriptografi
  SADECE burada"* cümlesi *"plaket kriptografisi"*ye daraltılır (M16-01): cihaz imzası (ECDSA) ve canlı QR token imzası
  plaket kriptografisi değildir, kendi paketlerinde yaşar. `internal/session` dokunulmaz: paket başlığı
  *"no device probing, no attestation"* der (`internal/session/manager.go:18-22`) ve o söz tarayıcı oturumu için
  doğru kalır.
- **Cihaz çözümlemesi oturumun gerçeklerini döndürür, karar vermez** (`internal/session/manager.go:8-16`'nın kuralı
  aynen): iptal edilmiş cihaz **§5 satır 3'ün ikizidir** — 401 / yeniden aktivasyon, **kayıt yok**, tarayıcının
  *"a signed-out phone tapped"* uyarısının eşi (`internal/handler/tap.go:441-462`, `internal/domain/checkin/checkin.go:79`, `:548` (`OutcomeActivation`));
  deaktive bir çalışanın cihazı ise iptal edilmemiştir, çözülür ve satır 4'ü `employees.status` +
  `sys:employee-deactivated` üretir (`reject` + kayıt + güvenlik uyarısı).
- **Kişi başına tek "kim" kimlik bilgisi — karar (kullanıcı, 2026-11-14, Q40 (a)).** ADR 0026'nın *"ikinci cihaz ilkinin yerini alır"* kuralı
  (`internal/handler/activate.go:1068-1077`) uygulamaya genişler: uygulama aktivasyonu tarayıcı oturumlarını, tarayıcı
  aktivasyonu uygulama cihazlarını iptal eder; **deaktivasyon hiçbirini iptal etmez** (2026-08-07). Davet linki
  (`/activate`) uygulamaya **bağlanmaz**: tarayıcıda açılır, uygulama aktivasyonu kendi ekranından davet **kodunu** alır.

  > **Değişiklik (kullanıcı kararı, 2026-12-11 — Q40'ın ikinci yarısı).** Davet linki artık uygulamaya **bağlanır**.
  > - **Ne bağlanır:** Universal Link / App Link olan yalnız tam `/activate` yoludur. `/activate/...` altındaki
  >   onay ve toplama yolları tarayıcıda kalır.
  > - **Uygulama kurulu telefonda:** Link uygulamanın aktivasyon sihirbazını açar, linkin "Set up this phone"a
  >   yapıştırılmasıyla aynı şekilde.
  > - **Uygulama yoksa:** Tarayıcı aktivasyonu aynen kalır.
  >
  > **Gerekçe:** Apple 5.6 reddi. Canlı kayıtlar inceleyicinin notlardaki linki uygulamaya hiç taşıyamadığını
  > gösterdi (`docs/store/app-store.md`, *Rejected again*).
  >
  > **Bedel:** Uygulaması kurulu bir çalışan aynı linkle tarayıcıda değil uygulamada kurulur. Tarayıcıyı isteyen
  > linki Safari'de açmayı seçer.
  >
  > **Değişmeyenler:** Q40'ın ilk yarısı aynen kalır: kişi başına tek "kim", iki aktivasyon birbirini iptal eder.
  > Android'in listesi manifest'tir ve `/activate` filtresi uygulamanın yolu işlediği build ile gelir.
  >
  > **Aktive telefonda davet linki** (kullanıcı kararı, aynı gün): Uygulama sihirbazı **açmaz**, linki
  > tarayıcıya verir; tarayıcı web sihirbazını açar, yani davranış değişiklikten öncekinin aynısıdır.
  > - iOS bunu `SystemBrowser` ile yapar. iOS'un, uygulamanın kendi Universal Link'ini Safari'de açtığı
  >   **henüz cihazda ölçülmedi** (M16-18). iOS linki uygulamaya geri verirse uygulamanın döngü koruması
  >   linki ikinci kez göndermez; o durumda Safari hiç açılmaz ve bu karar karşılanmamış olur.
  > - Android bunu `CATEGORY_APP_BROWSER` seçicisiyle yapar.
  > - Cihaz, kayıt ve ekran değişmez; sunucuya istek gitmez; yeni metin yoktur.
  > - Anahtarı okunamayan telefon (kayıt var ama imzalayamıyor) aktivasyon ekranındaki telefon sayılır:
  >   link sihirbazı açar. Yeni aktivasyon tamamlanana dek hiçbir şey değişmez.
  >
  > **Kodsuz `/activate` adresi davet değildir** (bağımsız denetim, aynı gün): Web sihirbazının kendi
  > adresleri (`?step=2`, `?step=3`, `?cookiecheck=…`, `?from=…`, çıplak `/activate`) tarayıcıda kalmalı.
  > - **Sunucu:** AASA ve assetlinks bileşeni `{"/":"/activate","?":{"code":"?*"}}`'dir. iOS 15+ ve
  >   Android 15+ kodsuz adresi uygulamaya hiç vermez.
  > - **Android ≤14:** manifest sorguya göre süzemez. Chrome, `/activate/approval`'dan
  >   `/activate?step=3`'e dönüşü uygulamaya verebilir; bu yüzden iki uygulama da kodsuz adresi her
  >   durumda tarayıcıya geri verir. Sihirbaza, bağa ve açık onay isteğine dokunmaz.
  > - **Kodlu ama okunamayan link:** aktive olmamış telefonda yapıştırmanın *"That isn't an activation link…"* uyarısını alır; aktive telefonda tarayıcıya gider.
  >
  > **Gerekçe:** Sihirbazdan çalışan tap ekranlarına dönüş yolu yoktur. Sihirbaz açıkken yapılan bir plaket
  > dokunuşu da giriş yerine yeni aktivasyonu tamamlayıp çalışan cihazı kapatabilirdi.

  > **M16-07 uygulama notu (2026-11-14).** Ölçülen şekil: iki yarı da davetin **tüketildiği transaction'dadır** — geri
  > alınan bir aktivasyon hiçbir şeyi iptal etmez. Tarayıcı yarısı: `invite.Manager.Activate` tüketimden sonra aynı
  > transaction'da `RevokeAppDevicesForEmployee`'yi koşar (sayısı `activation.completed` satırının
  > `app_devices_revoked`'ında). Uygulama yarısı: `invite.Manager.ActivateDevice` tek transaction'da tüketir, kişinin
  > tarayıcı oturumlarını (`RevokeSessionsForEmployee`) ve eski uygulama cihazlarını iptal eder, sonra yeni cihazı
  > `CreateAppDevice` ile **etkin** doğurur; `app_devices_key_digest_key` 23505'i bütün transaction'ı geri alır
  > (`new_key_required`, davet harcanmaz). Bağ (`bind`) davetin var olan `consent_binding_hash`'ine yazılır — migration
  > gerekmedi: bağ değeri, sunucunun çektiği 256 bitlik meydan okuma + aktivasyon kimliği + açık anahtardan türetilen
  > 43 karakterlik bir değerdir (`appdevice.ActivationBinding`), tamamlamanın imzası o meydan okuma üzerindedir
  > (`appdevice.VerifyActivation` — `CreateAppDevice`'tan önceki sahiplik kanıtı). Testler:
  > `TestAppDB_OneWhoCredentialPerPerson`, `TestAppDB_ARegisteredKeyAsksForANewKeyAndSpendsNothing`.
- **İptal yolları tarayıcınınkilerin aynısıdır:** panelin *"telefonlarını çıkar"* eylemi (T59,
  `internal/handler/employeeactions.go:690`) ve tek cihaz iptali (M16-26 — yeni bir yazma yolu) uygulama cihazını
  kapatır; **ikisi de deaktive bir kişide reddedilir** (`tenant.ErrSignOutDeactivated`,
  `internal/domain/tenant/staffsignout.go:103`, ve onun ikizi). **Deaktivasyon
  hiçbir şeyi iptal etmez** — kullanıcı kararı 2026-08-07 (`db/queries/sessions.sql:85` *"DEACTIVATION MUST NOT CALL
  THIS"*, `internal/domain/tenant/staff.go:40-43`, `internal/handler/employeeactions.go:563-567`); T59 deaktive bir
  kişinin telefon çıkışını da reddeder (`ErrSignOutDeactivated`, `:661`). Sebep: deaktive kişinin dokunuşu satır 4'e
  ulaşmalı ve **kaydedilmelidir**; iptal onu satır 3'ün kayıtsız yoluna iterdi (§4.6). Handoff §2'nin *"offboarding:
  tek tık → oturum o saniye ölür"* cümlesi bu karardan önce yazılmıştır: deaktivasyonun etkisi oturumun ölmesi değil,
  sonraki her dokunuşun **reddedilip kaydedilmesidir** — uygulamada da.
- **Tel sözleşmesinin sürümlemesi (ana oturum kararı, 2026-11-14, M16-07).** `/app/v1` gövdeleri **katı** çözülür
  (bilinmeyen alan 400). Kural: **sunucu, yeni bir alan gönderen her uygulama sürümünden önce sevk edilir**; sözleşme
  tablosu `docs/plan/m16-mobil.md` M16-07'nin *"Tel sözleşmesi"* bloğundadır.
- Bu, Q11'i **uygulama kullanıcıları için** çözer (çerez yok); tarayıcı kullanıcıları için Q11 açık kalır.
- **Buddy punching değişmez** (ADR 0005 risk 1, A4): telefonunu arkadaşına veren çalışan yine geçer. Cihaz anahtarı
  oturumun *kopyalanmasını* durdurur, telefonun *devredilmesini* değil.

### 2.4 Uygulamanın eklediği kanıt

Bu alt bölüm **plan önerisidir** *(Plan önerisi — kullanıcı 2026-11-12'de planı gördü ve yazılmasını onayladı, ayrıca karar vermedi; M16-01'de ADR kabulüyle kesinleşir.)*

- **iOS Core NFC ön plan okuma.** iPhone 7–X'te uygulamanın tek düğmesi bir NDEF okuma oturumu açar; çipin yazdığı
  URL (taze `ctr` + CMAC) olduğu gibi sunucuya gider → `channel='nfc'`, gerçek SUN kanıtı. P6 bu telefonlar için
  kapanır. iPhone XS ve sonrası arka planda okur ve Universal Link uygulamayı açar (**doğrula**: arka plan okumanın
  bildirimi kurulu uygulamayı açıyor mu — gerçek cihazda, M16-17).
- **Sahte konum bildirimi.** Android `Location.isMock()` (API 31+; öncesinde `isFromMockProvider()`) → bağlam anahtarı.
  Öneri: iOS 15+ `CLLocation.sourceInformation.isSimulatedBySoftware` aynı anahtara (**doğrula**, M16-17).
  Bu bir **istemci beyanıdır** (GPS'in kendisi gibi): *pozitif* bir bildirim kuralı sıkılaştırır; bildirimin
  **yokluğu hiçbir şey kanıtlamaz**.
- **Yeni baseline (öneri adı):** `base:mock-location-review` — sahte konum bildirildi → `review` (`flag`), tenant
  değiştirebilir. Kullanıcının çalışma adı `base:mock-location-flag`'di; mevcut adlandırma etkiyi `-review` son ekiyle
  söyler (`base:ctr-gap-review`, `base:gps-conflict-review` — `internal/policy/baseline.go:214-215`). Kabulde
  kesinleşir.
- **`transactions.client`** (`browser` | `app`): yeni, yalnız INSERT edilen sütun; değişmezlik (§4.3) bozulmaz,
  tarihsel satırlar NULL kalır, geri doldurma yok. Değer **sunucudan türetilir** — hangi uç noktanın isteği
  kabul ettiği (`/api/checkin` → `browser`, `/app/v1` → `app`); gövde, başlık ya da user-agent okunmaz (ADR 0004 §8'in
  kanal kuralıyla aynı ilke, `internal/domain/tap/types.go:57`).
  Şema (M16-04, 00109/00110): değer kümesine **bir** CHECK (`client IS NULL OR client IN ('browser','app')`, NULL'u
  kabul eder) + manuel satırın client taşımadığına **bir** CHECK (`channel <> 'manual' OR client IS NULL`); tap
  kanalında `client`'ı **zorunlu kılan CHECK yoktur** — rollout penceresinde eski ikilinin her dokunuşunu 23514 ile
  reddedip kaybettirirdi (§4.6). Yeni tap satırının dolu olduğunun kanıtı Go testlerindedir.
- **Policy bağlamı:** `Client` ve `MockLocation` `tap.Input`'a ve `policy_context`'e girer; tenant bunlarla kural
  yazabilir. **Güven puanı formülü değişmez** (`20 + 50 + 30`).

### 2.5 NFC'siz telefonlar: statik QR **ve** canlı QR

**Karar (kullanıcı):** statik QR ve canlı QR birlikte desteklenir. Biçimleri (ekran sayfası, ~20 sn token, varsayılan
politika, kanal adı) ve aşağıdaki retler **plan önerisidir** *(Plan önerisi — kullanıcı 2026-11-12'de planı gördü ve yazılmasını onayladı, ayrıca karar vermedi; M16-01'de ADR kabulüyle kesinleşir.)*

- **Statik QR** bugünkü `channel='qr'`dır; `base:qr-requires-ip` varsayılanı değişmez. Tarayıcı kamerasıyla ya da
  uygulamayla okunur.
- **Canlı QR** (`channel='qr_live'`, yeni kanal değeri): Go ikilisinin sunduğu bir **ekran sayfası** — mekândaki
  herhangi bir tablet ya da eski telefonda açılır, **uygulama gerekmez**; panelden bir lokasyona eşlenir; sunucunun
  imzaladığı, kısa ömürlü (~20 sn) dönen bir token gösterir. Lokasyon başına **isteğe bağlı** açılır.
  - İmza anahtarı yalnız sunucudadır; ekran cihazı sır taşımaz, yalnız eşlenmiş bir ekran oturumu taşır (öneri).
    Ekran kişisel veri göstermez (ad yok, liste yok).
  - **Varsayılan politika:** `qr_live` + (IP **veya** GPS) → `ok`; ikisi de yok → `flag`. **Okundu:** bu sonuç mevcut
    baseline'dan zaten çıkar — `base:ip-or-gps-ok` ve `base:gps-only-allow` kanal koşulu taşımaz, `base:qr-requires-ip`
    yalnız `channel == "qr"`'de eşleşir (`StringEquals`, `internal/policy/baseline.go:307-309`), `base:no-evidence-review`
    geriye kalanı `review`'a çeker. Yani canlı QR için **yeni baseline belgesi gerekmeyebilir**; M16-21 bunu
    `TestDecide_` vakalarıyla ölçer.
  - **Kişi başına debounce geçerlidir** (§5 satır 5); sayaç yoktur, debounce bu kanalda da tek frendir — **kanallar
    arası** ve **sunucu saatiyle** (ADR 0006): `SecondsSinceLastRecordedTap` bugün `channel IN ('nfc', 'qr')` ile
    süzer (`db/queries/transactions.sql:317`), `qr_live` oraya girmelidir.
  - **Plaketsiz tap.** Motor her çözülmüş tap'te bir plaket varsayar (`internal/domain/tap/types.go:471-473`); §5 satır 1,
    lokasyon/tenant çözümü (`resolve_tag_by_uid`), holding dokunuşunun site sütunları ve `/v1` `tagId`'si de öyle.
    `qr_live`'da lokasyon ve tenant token'dan, `00004`'ün `resolve_tag_by_uid`'inin eşi olan dar bir SECURITY DEFINER çözümleyiciyle türer (holding'de başka tenant'ın ekran satırını okuyabilmeli; iptal ekran satırındadır, token'da değil); iptal edilmiş ekran satır 1'in eşidir; token tenant'ı oturum
    tenant'ıyla eşleşmelidir. **Holding dokunuşu canlı QR'a kapalıdır** (Q43, kullanıcı kararı 2026-11-14): KM çalışanı
    KF'nin canlı QR ekranını okursa dokunuş **reddedilir ama kaydı yazılır** (§4.6); ret satırı site sütunlarını taşır,
    yani site tenant'ı (KF) `site_punches`'ta bugünkü plaket holding retleri gibi `refused` satırını görür (K-1h: sonucu
    görür, sebebi değil); ADR 0027 değişmez; `site_punches.channel` CHECK'i `qr_live` için M16-19'da genişler. İleride
    açmak kullanıcı onayı + ADR 0027 §2 değişikliği ister (CLAUDE.md §4.5'in holding definer kuralı). Ayrıntı M16-21.
  - **Süre dolmuş / imzası bozuk token'ın sonucu** açık soru (Q39).
  - `/v1` punch akışındaki karşılığı açık soru (Q38).

  > **Kullanıcı kararı (2026-11-19, M16-21) — yukarıdaki "IP **veya** GPS → `ok`" cümlesinin GPS yarısı
  > geçersizdir.** M16-20 güvenlik denetiminin ORTA-1'i: kopyalanmış bir ekran çerezi (ya da aktarılan
  > bir kod) + sahte GPS evden `ok` alırdı. Karar: **canlı QR + yalnız GPS → `flag`**, statik QR'ın
  > `base:qr-requires-ip` kuralıyla aynı ve aynı biçimde tenant'ın değiştirebildiği bir baseline.
  >
  > **M16-21 uygulama notu (2026-11-19).** Ölçülen ve seçilen:
  > (1) **Baseline: ayrı belge `base:live-qr-requires-ip` (SEÇİM).** `base:qr-requires-ip`'i iki kanala
  > genişletmek **değişiklik** olurdu ve değişiklik mevcut bir işletmeye ulaşmaz (saklı sürüm 1 durur,
  > kabul adımı yok — `BaselineVersion`'ın 2026-10-18 paragrafı); yani karar bugün kurulu her işletmede
  > açık kalırdı. **Ekleme** bir sonraki dokunuşta materialise olur (Bedel 10). `BaselineVersion`
  > 2026-11-19, `BaselineChange{Added}`, özet pinli. Tenant kapatabilir ya da tek mekânda ezebilir.
  > (2) **Dört guardrail** (11 → 15), hepsi alarm veren guardrail'lerin **arkasında** (ADR 0007'nin
  > yerleşim kuralı yeni istisna istemedi): `sys:live-qr-unverified` (6, deny — Q39 a; anahtar yoksa da
  > reddeder), `sys:screen-not-active` (7, deny — satır 1'in eşi; yalnız `active` geçer),
  > `sys:cross-tenant-live-qr` (12, deny — Q43 b; site sütunları dolu yazılır), `sys:live-qr-expired`
  > (13, review — Q39 b; ADR 0027'nin review guardrail'inden sonra ikinci adlı istisna).
  > (3) **Üç bağlam anahtarı** (26 → 29; ADR 0004 §8'in kapalı sözlüğü): `tap:tokenVerified`,
  > `tap:tokenOverdueSeconds` (token'ın kendi bitişinden sonra sunucunun onu **ilk gördüğü** an — sayfanın
  > imzalı basım damgası), `screen:status`. Hepsi sunucu türevli; yalnız `qr_live`'da bulunur. Plaket
  > anahtarları (`tag:status`, `tag:locationId`) canlı QR'da **yoktur**; `location:id` ekranın lokasyonudur
  > (mekân bazlı tenant kuralları canlı QR'a da uygulanır).
  > (4) **Ağ payı 10 sn (SEÇİM, kodda ölçülerek):** ekran bir sonraki kodu bitişten 3 sn önce ister ve süresi
  > geçmiş kodu gizler, yani en geç bitişte kaybolur; geri kalan pay kameranın tanıması + kişinin bildirime
  > basması + mobil ağdır. Gerçek cihaz değeri M16-24'ün turu. (5) **`sys:tap-freshness` canlı QR'a
  > uygulanır (SEÇİM):** kayıt basışta zamanlanır, token okuma anını kanıtlar; tazelik olmadan 09:00'da
  > okunan kod 15 dk'lık bağlam ömrü boyunca başka yerden basılabilirdi. Statik QR muaf kalır (anı yok).
  > (6) **Kanıt sözleşmesi:** token yalnız `GET /q`'da açılır; imzalı tap bağlamının ikinci düzeni
  > (`version 2`) ekran kimliğini, doğrulama sonucunu ve token bitişini taşır — token'ın kendisini değil.
  > (7) **`/v1`:** `channel: qr` + `qrKind: static|live` (statik QR olayına da eklenir; NFC olayında alan
  > **yoktur** — NFC gövdesinin baytları ve imzaları değişmedi), canlı QR'da `tagId: null`.
  > (8) **Kabul edilen bedel — v2 bağlamı tek kullanımlık değildir (M16-21 güvenlik denetimi R4/R6).** `GET /q`'nun
  > bastığı imzalı bağlam, statik QR'ınki gibi, oturuma bağlıdır ama harcanmaz: tazelik penceresi
  > (`TAPPA_FRESHNESS_SECONDS`, gönderilen 180 sn) içinde aynı sayfadan 60 sn'lik debounce aralıklarıyla **birden çok
  > kayıt** yazılabilir — her biri kayıtlıdır (§4.6), kişinin kendi adınadır ve aynı kanıtla karar verilir. NFC'yi
  > bundan sayaç korur; QR kanallarında sayaç yoktur ve tek fren kişi başına debounce'tur (CLAUDE.md §5). Bağlamı tek
  > kullanımlık yapmak sunucuda bir harcama tablosu ister; statik QR ile aynı davranış olduğu için kabul edildi.
- **Reddedilenler (plan önerisi):** BLE beacon (donanım ister ve arka plan izleme ayartması §4.2'ye değer) · Wi-Fi SSID/BSSID
  (konum izni ister, IP kanıtı zaten aynı şeyi söyler) · paylaşılan kiosk + PIN (buddy punching'i kolaylaştırır —
  telefon artık kişinin değil mekânındır).

### 2.6 NFC'siz aktivasyon — ADR 0026 Bedel 3 kalkar

**Karar (kullanıcı):** canlı QR ekranı varsa onunla, yoksa müdür onayıyla. Müdür onayı yolu yalnız ekran **yokken**
sunulur (sunucu kapısı, M16-23). Eşleşme kodu ve tablo biçimi plan önerisidir.

- Lokasyonda canlı QR ekranı varsa: onaylı (bağlı) aktivasyonu olan tarayıcı ya da uygulama canlı QR'ı okur →
  aktivasyon tamamlanır. `CompleteByTap`'in sırası korunur, `sun.Verify`'ın yerini canlı token doğrulaması alır.
- Yoksa: **müdür onayı.** Çalışan sihirbazın son adımında *"telefonum plakete dokunamıyor"* yolunu seçer; panelde
  bekleyen cihaz listesi açılır; müdür onaylar; onay `audit_log` yazar. Öneri: telefonda ve panelde aynı kısa
  **eşleşme kodu** — müdür kodu karşısındaki kişinin ekranında görür.
- ADR 0026'nın denetimleri aynen: davet geçerli, onay + bağ tek ifadede tüketilir, plaket/ekran **davetle aynı
  tenant'ta** ve aktif, çalışan aktif. Bu dokunuş da `transactions` satırı yazmaz.
- Faz D yayına çıkınca ADR 0026'ya bir not düşülür: Bedel 3 **iptal edilir ama silinmez** (ADR 0005'in append
  kuralının ruhu).

### 2.7 Attestation — yalnız kanıt ve rapor (Faz E)

**Karar (kullanıcı):** yalnız kanıt + rapor, karar vermez. `policy_context` dışında tutulması ve kayıt biçimi plan
önerisidir.

- App Attest (iOS) / Play Integrity (Android) sonucu **kaydedilir** (öneri: `device_attested`) ve raporda görünür
  (M6-11 tarzı oranlar: uygulama / tarayıcı / attested / sahte konum).
- **Güven puanını ve verdict'i değiştirmez.** Bu yüzden `policy_context`'e **girmez**: girerse tenant onunla kural
  yazabilir ve onu karar verici yapar. Karar verici yapmak ayrı bir ADR'dir.

### 2.8 Çevrimdışı kuyruk — ertelendi

**Plan önerisi** *(Plan önerisi — kullanıcı 2026-11-12'de planı gördü ve yazılmasını onayladı, ayrıca karar vermedi; M16-01'de ADR kabulüyle kesinleşir.)* §4.6 ve ADR 0038 (yazılma anı veritabanınındır) gereği: kuyruktan gelen dokunuş sunucu saatini alır, bir gecikme
eşiğinin ötesinde `flag`'lenir (bugünkü `base:queued-window`, 120 sn — `internal/policy/baseline.go:229`). M16'nın
sonrasına bırakıldı (M9-01 ile birlikte düşünülür).

### 2.9 Fazlar (plan önerisi)

0 Karar · A Sunucu temeli · B Android MVP · C iOS MVP (B ve C, A'dan sonra paralel worktree'lerde) · D NFC'siz ·
E Kanıt + rapor · F Yayın + pilot · Sonra (çevrimdışı kuyruk, konumsuz unutulan çıkış bildirimi, *"saatlerim"*
ekranı). Kartlar: [m16-mobil.md](../plan/m16-mobil.md).

## 3. Kırmızı çizgiler — madde madde

| § | Uygulamada ne demek | Mekanik kapı (M16-02) |
|---|---|---|
| **4.1** biyometri | `LocalAuthentication` / `LAContext` yok; `BiometricPrompt` / `androidx.biometric` yok; anahtar erişim denetiminde biyometri ya da kullanıcı varlığı bayrağı yok; Face ID kullanım açıklaması yok | `redline-check.sh` R1 `mobile/`'ı da tarar, platform kalıplarıyla |
| **4.2** GPS yalnız tap anında | iOS: yalnız *When-In-Use* izni, tek seferlik konum; `UIBackgroundModes` içinde `location` yok, *Always* izni yok, bölge izleme yok. Android: `ACCESS_BACKGROUND_LOCATION` yok, `location` tipli ön plan servisi yok, sürekli güncelleme isteği yok, geofence yok | R2 `mobile/`'ı da tarar; Android'de **birleştirilmiş** manifest de denetlenir (kütüphane izni sızdırabilir) |
| **4.3** `transactions` değişmez | yeni sütunlar yalnız INSERT; `client` ve sonraki kanıt sütunları tarihsel satırda NULL; `Down` dolu satırda reddeder (M15 deseni) | mevcut R3 |
| **4.4** atomik `ctr` | değişmez — SUN sunucuda `sun.Verify` ile doğrulanır; nonce tüketimi de tek ifadeli | mevcut R4 + nonce için eşzamanlılık testi |
| **4.5** tenant izolasyonu | `app_devices`, nonce ve ekran tabloları §6 beşlisiyle (tenant_id, ENABLE + FORCE RLS, politika, indeks, GRANT) | mevcut R5 |
| **4.6** kayıt kaybolmaz | uygulama yolu ile tarayıcı yolu aynı `Record`'a iner; `qr_live` ve `client` kayıt yazan her okuyucuya (rapor, akış, liste) girer | kanal envanteri (M16-19) |
| **4.7** AES anahtarı repoda yok | uygulama hiçbir plaket anahtarı taşımaz, SUN'u doğrulamaz; canlı QR imza anahtarı yalnız sunucu sırrıdır; mağaza imza anahtarları repoda yok | R7 / R7d `mobile/`'ı da tarar |
| **§7 log** | uygulama ve sunucu log'u (hata mesajı ve `audit_log` `detail`'i dahil) cihaz imzası, istek nonce'u, canlı QR token'ı, ekran eşleşme kodu, ekran oturumu çerezi, canlı QR imza anahtarı, müdür onayı eşleşme kodu, tam koordinat, davet kodu, e-posta yazmaz — CLAUDE.md §7 listesi M16-01'de genişler | R7 kalıpları Swift/Kotlin log çağrılarına genişler |

## 4. Bedeller

1. **İki yeni kod tabanı ve iki mağaza süreci, tek kişilik ekip** (roadmap risk tablosu). Her işletim sistemi
   sürümü ve mağaza politikası değişikliği bakım ister.
2. **Mağaza bağımlılığı.** Apple ve Google hesabı, inceleme, gizlilik etiketleri; inceleme bir sürümü reddedebilir ya
   da geciktirebilir. İnceleme bir demo hesabı ister (aktive bir çalışan + plaketsiz çalışabilen bir yol).
3. **Buddy punching çözülmez** (ADR 0005 risk 1). Cihaz anahtarı kopyalamayı durdurur, devretmeyi değil.
4. **Sahte konum bildirimi yalnız dürüst istemciyi yakalar.** Değiştirilmiş bir APK ya da konum sahteleyen bir
   araç bildirmeyebilir; attestation (Faz E) bunu yalnız **raporlar**.
5. **Canlı QR aktarılabilir.** ~20 sn içinde bir fotoğraf ya da görüntülü arama ekranı uzaktaki birine taşır.
   Varsayılan politika IP **veya** GPS ister; uzaktaki kişi mekânın IP'sini taşımaz ama GPS sahteleyebilir (A3) →
   `ok` olabilir. Aynı ailenin iki kalıcı biçimi: **kopyalanan ekran oturumu çerezi ya da yanlış eşlenmiş bir ekran**
   aktarmayı kalıcı yapar (ekran her yerde açılabilir); **canlı QR'ın fotoğrafını bir davetliye iletmek** NFC'siz
   aktivasyonu uzaktan tamamlatır (M16-23). Seçenek olarak ekran oturumunu lokasyonun IP aralığına bağlamak (M16-20
   ölçer). Kabul edilen riskler olarak ADR 0005'e eklenir (append kuralı; aktarma M16-21, iki kalıcı biçim M16-29;
   `TestADR0005_TheRiskCountMatchesTheTable` sayıyı tabloyla eşler).
6. **Kanal sözlüğünü genişletmek geniş bir yüzeydir — ölçüldü (okundu, `70e8a016`).** `nfc|qr|manual` kapalı
   sözlüğü 10 migration'da (`00005`, `00043`, `00044`, `00046`, `00048`, `00049`, `00050`, `00067`, `00068`, `00095`),
   2 sorgu dosyasında (`transactions.sql`, `daycutoff.sql`) ve Go'da hem `nfc`/`qr`'yi sayan hem `manual`'ı dışlayan
   biçimlerde yazılı. Go'da bugün bilinen pozitif karşılaştırmalar (her biri `qr_live`'ı dışarıda bırakır):
   `internal/domain/checkin/checkin.go:1688` (`feedEligible`), `:1751` (`BusinessDayStart`), `:1815`, `:1869`
   (`shiftColumns`), `:1899` (`directionSourceColumn`); `internal/domain/tap/directionsource.go:43`;
   `internal/handler/tapcontext.go:388` (imzalı tap bağlamını `nfc`/`qr` dışında **reddeder**);
   `internal/handler/claimqueue.go:615`; `internal/handler/tap.go:645`; `internal/sandbox/simulate.go:118`, `:353`;
   `internal/policy/guardrails.go:396`, `:479`, `:586`; `internal/policy/baseline.go` (`channelQR`). `manual`'ı dışlayan
   biçimler (`checkin.go:1154`, `:1777`, `:1796`; `daycutoff.sql:73`; `00068:336`) `qr_live`'ı sessizce kabul eder ya da
   (`:1154`, plaketsiz istek) reddeder. **Bu liste bir başlangıçtır, eksiksizlik kanıtı değildir** — üç plan denetimi
   üç kez yeni bir biçim buldu. Kanıt M16-21'in parite matrisidir: `qr_live` aynı kanıtla `qr`'nin yazdığı her şeyi
   yazmalıdır (holding'de yazdığı şey ret satırıdır — Q43 kapalı); amacı, bilinen yapısal farkları ve karşılaştırmanın tanımı M16-21'dedir. İkisi sessiz kayıp üretir: akış tetikleyicisi
   `NEW.channel NOT IN ('nfc', 'qr')` satırını atlar (`00067:193`) ve Go aynası `feedEligible` aynı şeyi söyler
   (`internal/domain/checkin/checkin.go:1687-1689`); `/v1` şeması kanalı `enum: [nfc, qr]` diye kapatır
   (`internal/handler/api/openapi.yaml:1105`, `:1170`). Ayrıca `sys:tap-freshness` ve `sys:sun-invalid` yalnız NFC'de
   koşar (`internal/policy/guardrails.go:396`, `:479`). Debounce'un sunucu saati bacağı `SecondsSinceLastRecordedTap`
   de `channel IN ('nfc', 'qr')` ile süzer (`db/queries/transactions.sql:317`): `qr_live` girmezse geriye tarihlenmiş
   bir canlı QR dokunuşu debounce'u **sessizce** atlar. Motor da her tap'te bir plaket varsayar
   (`internal/domain/tap/types.go:471-473`). Faz D bu listeyi M16-19'da yazar ve M16-21'in parite testiyle sınar.
7. **Müdür onaylı aktivasyon fiziksel dokunuş kanıtı taşımaz.** Sosyal mühendisliğe açıktır (davet linki başkasının
   elinde); eşleşme kodu ve `audit_log` bunu daraltır, kapatmaz. Kimliği müdür doğrular.
8. **Kurulu uygulama plaket URL'sini yakalar.** Uygulama bozuk ya da eskiyse çalışanın tarayıcıya düşmesi bir
   işletim sistemi hareketi ister (iOS'ta uzun basma). Uygulama bir *"tarayıcıda aç"* çıkışı sunmalıdır — bu ekran
   bir §9 sorusudur.
9. **"No app" cümleleri.** Landing sloganı (`web/templates/pages/landing.templ:136`) ve *"No app to install"*
   iddiaları (`productview.go:291`, `forproductionview.go:330`, davet e-postası `email/letter.go:68`) uygulama isteğe
   bağlı olduğu için **doğru kalır**, ama konumlanma sorusu kullanıcınındır (Q42).
10. **Yeni baseline belgesi var olan tenant'lara onaysız girer.** Okundu: tap yolu eksik baseline belgelerini ilk
    dokunuşta yazar (`internal/domain/checkin/policyset.go:422` `assembleBaseline` → `:529` `materialise`); M7-03'ün
    *"duyur → kabul et"* akışı yoktur (`internal/policy/baseline.go:50-111`). `base:mock-location-review` yalnız
    uygulamanın gönderdiği bir anahtarda eşleştiği için uygulamasız tenant'ta hiçbir sonucu değiştirmez; yine de
    `BaselineVersion` artar ve `BaselineChanges` bir duyuru taşır (`TestBaseline_ContentIsPinnedToItsStamp` bunu
    zorlar).

    > **M16-06 uygulama notu (2026-11-14) — karar (d), ana oturum.** Ölçüldü: panelin yetki okuması
    > (`checkin.Service.StoredSet`) *hepsi ya da hiç* olduğu için, eklenen bir belge var olan her işletmede sahibin
    > `policy:edit`'ini ve müdür davetini **bir sonraki dokunuşa kadar** reddettiriyordu (9 belgeli işletmede
    > `StoredSet` 0 baseline politikası döndü). Karar: panelin sahip kapısı (`tenant.PolicyAuthority` →
    > `checkin.Service.PanelSet`) önce eksik belgeleri **tap yolunun aynı materialiser'ıyla** (`materialise` — aynı
    > ifadeler, aynı türetilmiş kimlikler, T121'in hedefsiz `ON CONFLICT`'i) yazar, sonra `stored()` ile cevaplar.
    > Sınırlar: **yalnız saklı bir baseline'ı zaten olan** tenant'ta, **yalnız eksik** belgeler; müdür
    > `sys:policy-edit-owner-only` guardrail aşamasında, **hiçbir okuma ve yazmadan önce** reddedilir; **hiçbir şeyi
    > saklı olmayan** tenant provisioning görmez — M6-09'un *"panel materialise etmez"* kararı korunur
    > (`docs/plan/m6-dashboard.md:5643`). Yazılan, bir sonraki dokunuşun yazacağı satırların aynısıdır; değişen
    > yalnız an. Testler: `TestPolicySetDB_TheOwnerOfAnExistingBusinessIsNotLockedOutByAnAddedRule`,
    > `TestPolicySetDB_PanelSetProvisionsNobody`, `TestPolicySetDB_PanelAndTapCompletingTheBaselineTogetherWriteItOnce`,
    > `TestPolicySetDB_AManagersQuestionWritesNothing`.
11. **Cihaz anahtarı kaybolur.** Telefon sıfırlama, yeni telefon ya da yedekten geri yükleme anahtarı taşımaz
    (bilinçli: *ThisDeviceOnly*). Çalışan yeniden aktive olur (yeni davet ya da müdür onayı).
12. **Attestation dışa bağımlıdır.** App Attest Apple'a, Play Integrity Google'a bağlıdır; Play Integrity için
    sunucuda Google'a çağrı yerine yerel doğrulama tercih edilir (Q37). Kanıttan öte değeri yoktur (§2.7).
13. **İki Android dizini.** `android/` (röle) ve `mobile/android/` (personel uygulaması) ayrı Gradle build'leridir;
    karışıklık bedeli dizin haritası ve README ile ödenir.
14. **İmzalı okuma 60 sn içinde tekrarlanabilir** (M16-07, `internal/appdevice/read.go`). Ele geçirilmiş bir okuma
    (`/me`, `tap/start`, `/nonce`) pencere içinde yeniden gönderilebilir; döndürdüğü şey cihazın kendi adı/markası, cihaza
    bağlı bir tap bağlamı ya da kullanmak için yine anahtar isteyen bir nonce'tur. Tekrar, gerçek cihazın oran sınırı
    kovasını harcayabilir. Bunun için TLS trafiğini yakalamak gerekir; kabul edildi.

## 5. Okunanlar ve doğrulanacaklar

**Okundu (`70e8a016`):** yukarıdaki her `file:line` · `transactions` INSERT'i sütun listesidir (ADR 0038) → yeni
sütun yeni bir sütun GRANT'ı ister · `redline-check.sh` `SRC` listesi `mobile/`'ı içermez (`scripts/redline-check.sh:33`),
B1 marka kuralı `android/app/src/main`'i tarar (`:2530`) · CI hiçbir mobil derleme koşmaz (`.github/workflows/*.yml`'de
`gradle`/`xcode` yok) · son migration `00099`, son ADR `0043` (`0040` numarası hiç kullanılmamış). **Yeniden numaralandırma (2026-11-14):** `origin/main` birleşmesiyle (`ca8b94d4`) `main`'e e-posta değiştirme ADR'si 0044 (T173) ve migration 00100–00103 girdi; bu belge 0044'ten **0045**'e taşındı, M16 migration'ları 00104'ten başlar (plan, *"Migration ve ADR numaraları"*). **İkinci yeniden numaralandırma (2026-11-18):** ikinci `origin/main` birleşmesiyle (`d28014d6`) `main`'in OAuth migration'ları 00104–00107 (issue #37, ADR 0047; canlıda) ve ADR 0046/0047 girdi; M16'nın uygulanmamış üç migration'ı **00108–00110**'a taşındı (içerik ve sıra aynı), bu belgenin numarası 0045 kalır.

**Doğrula (ilgili kart ölçer):** iPhone XS+ arka plan okumasının Universal Link ile kurulu uygulamayı açması (M16-17) ·
Android NFC dağıtımının `NDEF_DISCOVERED` filtresiyle uygulamayı tarayıcıdan önce seçmesi (M16-13) · iOS sahte konum
bayrağının gerçek davranışı (M16-17) · iPhone 7'nin desteklediği son iOS sürümü → dağıtım hedefi (M16-15) · bu makinede
Xcode sürümü ve iOS derlemesinin mümkünlüğü (M16-15) · Play Integrity yanıtının yerel doğrulanabilirliği (M16-25).

## 6. Kabul

M16-01'de: kullanıcı onayı, Q35–Q42'nin cevapları (ya da hangi kartı blokladıklarının yazılması), durum satırı
*Kabul edildi (TARİH)*.

### Kabul notu (2026-11-14, kullanıcı kararları)

1. **ADR 0045 olduğu gibi kabul edildi.** Bu belgede *"plan önerisi"* diye işaretli maddeler bu kabulle karardır;
   ayrıca adı geçenler: BLE beacon, Wi-Fi SSID/BSSID ve paylaşılan kiosk + PIN reddi (§2.5); Flutter / KMP reddi,
   `mobile/ios/` + `mobile/android/` yeri ve üçüncü parti SDK yokluğu (§2.2).
   **İstisna:** açık bir soruya bağlı maddeler (Q35–Q42; ör. §2.3'ün tek kimlik bilgisi maddesi → Q40) o soru
   cevaplanana kadar öneri kalır. (Q40 2026-11-14'te **(a)** cevaplandı; §2.3'ün maddesi artık karardır — M16-07.) Holding `qr_live` Q43'ün cevabıyla (2026-11-14) karardır: kapalı, site sütunları dolu. Önerilen adlar (ör. `base:mock-location-review`, `/app/v1`
   uç noktaları) kartlarda yine yapıcının ölçümüyle kesinleşir.
2. **Dal `plan/m16-mobil` push edildi; `main`'e birleştirilmedi.**
3. **Sıra:** Faz 0'dan sonra **A → B + C paralel** (ayrı worktree'ler), ardından **D, E, F**.
4. **Ön koşullar:** Apple Developer ve Google Play hesapları **hazır**; uygulamalar **Everva Bilişim** hesaplarından
   yayımlanır. Apple Team ID henüz bilinmiyor — **kullanıcıdan alınacak** (M16-08, M16-15). Paket/bundle kimliği açık
   kalır (Q35). Test cihazları ve personel telefon envanteri (M8-07) **hazır diye bildirilmedi** — açık.
5. Açık sorular Q35–Q42 bu kabulde **cevaplanmadı**; M16-01 denetiminde eklenen **Q43 aynı gün cevaplandı** (kapalı, site
   sütunları dolu — §2.5); her biri blokladığı kartla `open-questions.md`'de *"açık —
   bloklar M16-xx"* durumundadır. Q42 açık olduğu için `docs/handoff.md`'nin sloganı ve *"app-less akış"* cümleleri
   değişmedi (M16-01 kartının kuralı).

## Faz A uygulandı (2026-11-18, M16-10)

Faz A'nın (M16-02 … M16-09) sunucu yüzeyi kodda, dal `plan/m16-mobil`'de; `main`'e alınmadı. Bu ADR'nin normatif
metni değişmedi; kart başına sapmalar ve ölçümler kartların tarihli *"Kart düzeltmesi"* / *"Uygulama notu"*
bloklarındadır ([m16-mobil.md](../plan/m16-mobil.md)) — aşağıdaki liste onların özeti, yeni bir ölçüm değildir
(yeni ölçüm yalnız son maddedeki uçtan uca testtir).

**Migration'lar: 00108–00110.** 00108 `app_devices` + `app_request_nonces` + çözümleyici (M16-03) → 00109
`transactions.client` + iki `NOT VALID` CHECK (M16-04) → 00110 iki CHECK'in `VALIDATE`'i (M16-04). Yazıldıklarında
00104–00106 idiler; `main`'in canlıdaki OAuth migration'ları 00104–00107'yi aldığı için **ikinci kez**
numaralandılar (`8c0b4a36`, içerik ve sıra aynı; ilk yeniden numaralandırma 2026-11-14, §5). M16-07 bağ için
migration istemedi (00107 kullanılmadı). Sıra kısıtı `state.md`'dedir: 00108, 00109/00110'dan önce ya da onunla
birlikte `main`'e ulaşır.

**Kart zinciri** (`state.md` defteri; plan/durum commit'leri hariç):

| Kart | Commit'ler |
|---|---|
| M16-02 | `dc71d79c` · `407d9c3f` · `5f845abc` |
| M16-03 (00108) | `007bad76` · `f46f619d` · `e0106956` (merge `cac2be3d`) |
| M16-04 (00109, 00110) | `e15be4a0` · `cfdb2aee` (merge `2b13ae9b`) |
| M16-05 | `28cef5e1` · `dfcf5345` · `dc335edf` · `803ef966` |
| M16-06 | `f49c58c0` · `6cb876b6` · `caf8d2d6` · `14d518f9` |
| M16-07 | `29c018dc` · `709966a7` · `9c21c5b4` · `6bd81ee5` · `0fea5832` (merge `b175ac76`) |
| M16-08 | `fc04f789` · `d7a8a21d` |
| M16-09 | `9a14f415` · `abcfac8e` · `6dc8d7e7` |
| `main` birleşmesi | `2d79609c` · `8c0b4a36` · `d2bc1763` · `6634be5b` |
| M16-10 | `cb18ef3c` · bu not |

**ADR metninden sapmalar (kartların kaydı):**
- **§2.3 kanonik metin** altı satırdır ve bir **alan ayırma önekiyle** başlar (`tappa-app-request-v1`; imzalı okuma
  `tappa-app-read-v1`); yol kablodaki yoldur, **sorgu dizesi reddedilir**. İmza ECDSA P-256 / SHA-256, ASN.1 DER;
  **yüksek S kabul edilir** (Secure Enclave ve Keystore normalize etmez; tekrar koruması nonce'tur). Nonce 32 bayt,
  ömrü 60 sn; cihaz başına en çok 8 canlı nonce, aşılınca **en eskisi düşer** (istek reddedilmez) — kilitsiz şekil
  mutasyonla ölçüldü: 32 eşzamanlı verişte 20–21 canlı nonce (M16-05, M16-07).
- **§2.3 "bağlı ama etkin olmayan cihaz"** bir tablo durumu değildir: bağ davette durur (`consent_binding_hash`, ADR
  0026 deseni), cihaz satırı aktivasyonun **sonunda, etkin** doğar (M16-03). Tamamlamanın sırası `CompleteByTap`'inkidir,
  önüne bir **ilerletmeyen bağ ön kontrolü** girdi — imzalayabilen ama bağlanmamış bir anahtar plaketin sayacını
  harcamaz (M16-07 inceleme turu).
- **§2.3 anahtar sütunu** `key_digest` adını aldı (*"parmak izi"*nin İngilizcesi R1'in biyometri tetikleyicisidir;
  ilk taslak 11 satırla R1 FAIL verdi — M16-03); açık anahtar SPKI değil **ham 65 baytlık sıkıştırılmamış nokta**.
- **§2.3 uç noktalar:** kartta olmayan `POST /app/v1/activate/lookup` eklendi (onaydan önce veri sorumlusu, GDPR
  Art. 13); okumalar (`/me`, `tap/start`, `nonce`) nonce yerine imzalı `App-Timestamp` taşır, pencere ±60 sn. Gövdeler
  katı çözülür (bilinmeyen alan 400; `encoding/json` alan adlarını büyük/küçük harfe duyarsız eşler — ölçüldü). Tel
  sözleşmesi M16-07'nin bloğundadır.
- **§2.3 iptal edilmiş cihazın uyarı satırı** M16-07'nin handler'ındadır ve **tenant ile çalışanı taşımaz** (yalnız kanal
  ve sunulan kimliğin SHA-256'sının ilk 16 hex'i): kimlik o anda imzası doğrulanmamış bir başlıktır (ana oturum kararı,
  2026-11-14 — M16-09'un ilk metnini değiştirdi). Tarayıcı ikizi tenant/çalışan taşımaya devam eder.
- **§2.3 telefon çıkışı** oturumları, cihazları (+ canlı nonce'ları) ve `audit_log` satırını tek transaction'da kapatır;
  40P01'de bütün transaction en çok 3 kez yeniden denenir (M16-09).
- **§3 R1** Google'ın `"sha256_cert_fingerprints"` anahtarına çarptı (38 satır FAIL, ölçüldü); muafiyet tırnaklı
  anahtara ve iki dosyaya bağlı (ADR 0012'nin M16-08 eki). Android'in yol listesi `assetlinks.json`'da değil
  manifesttedir; Ingress değişmedi (YAML'ın statik okuması, **canlıda ölçülmedi**). İki env de canlıda **boş**.
- **Bedel 10** karar (d) ile kapandı: panel eksik baseline belgesini de tamamlar (M16-06; yukarıdaki not).

**`main` birleşmesinin ana oturum düzeltmeleri (2026-11-18):**
- `d2bc1763` — R7'nin mobil log kolu (`R7M`) artık `scripts/`'i taramaz: kalıp Swift/Kotlin/Go çağrı şekilleri için
  yazılmıştı, `main`'in `scripts/sandbox-local-oauth.sh`'indeki gömülü Python `print(`'i aynı şekle düştü; o satır
  token'ın yalnız ilk 11 karakterini (`tt_<kind>_<env>_` öneki, sır değil) yazar. **Sınır:** `scripts/`'teki
  gömülü Python `print(`'ini başka hiçbir R7 kolu görmez (genel kol yalnız Go'nun `slog|log|fmt` çağrıları); bugün
  orada R7M'e düşen tek satır o önek satırıdır (M16-10 güvenlik merceği ölçtü). Kapsamı yola ve satıra bağlı bir
  muafiyetle geri açmak backlog T323.
- `6634be5b` — `TRUNCATE tenants CASCADE` yoklamasının kilit beklemesi 25 → 20 ms: `main`'in OAuth tabloları ve
  00108'in iki tablosu kapanışı 40 ilişkiye çıkardı, 40 × 25 ms = 1 sn `deadlock_timeout`'a ulaştı ve kapı yorumunun
  öngördüğü gibi kırmızıya döndü (CI koşusu 44256973388); 20 ms 50 ilişkiye kadar tutar.

**Uçtan uca kanıt (M16-10, `cb18ef3c`).** `TestM16DB_TheAppSurfaceSignedEndToEnd`
(`internal/handler/m16_e2e_db_test.go`): uygulamasız, gerçek Postgres'e karşı, iki router tek işletme (tap + `/app/v1`
yüzeyi ve panel). Sahte istemci her telefon için taze bir P-256 anahtarıyla, M16-05 vektörlerinin sabitlediği kanonik
metinleri imzalar (vektörlerin sabit anahtarı kullanılamaz: `key_digest` silinemeyen satırlarda global UNIQUE, ikinci
koşu `new_key_required` alırdı). İşletmenin `transactions` sayısı her adımdan sonra ölçüldü (yerel özel DB, 2026-11-18):

| Adım | Satır |
|---|---|
| fikstür | 0 |
| aktivasyon (lookup → bind → complete, ilk gerçek NFC okuması) | 0 |
| `tap/start` | 0 |
| nonce'lu `tap` → `ok`, `nfc`, `client='app'` | 1 |
| hemen tekrar → `ignored` (§5 satır 5, kayıtlı), `client='app'` | 2 |
| panelin *"Sign out their phones"*'u (cihaz iptal, iz satırı `app_devices_revoked: 1`) | 2 |
| tutulan `tap`, yeni `tap/start`, nonce, `/me` → dördü de 401 boş gövde (satır 3'ün ikizi) + uyarı satırı | 2 |
| ayrı kişinin uygulama aktivasyonu | 2 |
| panelden deaktivasyon (cihaz **iptal edilmedi**) | 2 |
| deaktive kişinin dokunuşu → `reject`, `sys:employee-deactivated`, `client='app'`, bir güvenlik uyarısı | 3 |
| tarayıcı `GET /t` (gerçek okuma) | 3 |
| tarayıcı `POST /api/checkin` → `ok`, `client='browser'` | 4 |
| panelin manuel kaydı, inceleme adımı | 4 |
| panelin manuel kaydı → `channel='manual'`, `entered_by` = owner, `client IS NULL` | 5 |

Harness'in debounce'u bilerek 120 sn'dir (sevk edilen 60 sn değil — `tap_db_test.go` `harnessDebounce`); tekrar hemen
gönderildiği için iki pencerenin de içindedir. Fazın büyük testleri (tam `-race`, `go test ./...`, `make check`,
`make audit`) bu notun commit'inde CI'da koşar; sonuç ve Faz A'nın `done`'ı `state.md`'ye ana oturumca yazılır.

## Faz B/C aktivasyonu: kararlar (2026-11-18, M16-12 + M16-16)

**Ana oturum kararı — yazılım anahtarı reddedilir.** iOS Secure Enclave yoksa, Android Keystore'un bildirdiği seviye
`software` ise uygulama aktivasyona girmez (*"This iPhone/phone can't be set up"*); üretilen anahtar silinir, bind'e
gidilmez. Gerekçe: §2.3'ün *"dışa aktarılamayan donanım anahtarı"* vaadi iki platformda aynı kuraldır; Android 8+
cihazların hemen hepsi TEE taşır. Seviye Android'de yalnız uygulama tercihlerinde tutulur, sunucuya gitmez; sunucunun
bunu öğrenmesi M16-25 attestation'ıdır. (API 31+'da `SECURITY_LEVEL_UNKNOWN` bugün kabul edilir — M16-13 devri.)

**Ana oturum kararı — telefondaki kayıt sunucu cevabıyla silinmez.** İki 401 (saat düzeltmeli yeniden denemeden sonra)
*"This phone was signed out"* gösterir ve yeniden aktivasyon yolunu açar; kaydın üzerine yalnız yeni bir başarılı
aktivasyon yazar. Gerekçe: sunucu tarafında tek bir hata (ör. RLS/GRANT gerilemesinin `ErrUnknownDevice` → 401'i) aksi
halde bütün telefonların anahtarını geri dönüşsüz silerdi; tarayıcı çerezi de bu durumda silinmez. Güvenlik kaybı yok:
iptal edilmiş anahtarı sunucu zaten reddeder. Tek silme: anahtar platform deposunda artık yoksa (kalıcı durum).

**Kullanıcı kararları (2026-11-18, §9 gereği soruldu):**
- Uygulamanın aktivasyon sihirbazında tarayıcıda olmayan düğmeler **kalır**: iOS *"Scan the plaque"* (Core NFC ancak
  kendi sayfasıyla okur; sayfa ekran açılınca kendiliğinden gelir, düğme yalnız sayfa kapanınca görünür), Welcome'da
  *Back*, sorun ekranlarında *Try again* / *Start again* — uygulamada tarayıcının geri/yenile düğmesi yoktur. Accent
  §9'un slotunda kalır: 1. ve 2. adımların birincil düğmesi; 3. adımın *"Scan the plaque"*'i tarayıcıda karşılığı olmayan bir
  uygulama düğmesidir, sayılı slot değildir ve Taptime yeşilidir (ekranın işaretleri accent varken yine ink).
- Gizlilik cümlesi uygulamada *"No finger scans, no face, no voice."* — R1 `mobile/` altında muafiyetsizdir; vaat
  aynıdır, tarama gevşetilmez.
- **Kabul edilmiş risk — paylaşılan telefon.** Bir telefonun Safari'sinde X'in oturumu varken Y aynı telefonda uygulamayı
  aktive ederse, `/t` Universal/App Link olduğu için X'in plaket dokunuşları Y'nin uygulamasını açar; tarayıcının
  *"This phone belongs to someone else"* uyarısını uygulama gösteremez (Safari çerezini görmez). Hafifletme: uygulamanın
  tap ekranı (M16-17, M16-13) dokunuştan önce kimin adına kaydedileceğini açıkça gösterir. Paylaşılan telefon nadir bir
  durumdur; Q40 (a) tarayıcı oturumunu yalnız **aynı kişinin** aktivasyonunda kapatır.

## Faz B/C tap ekranı: kararlar ve bedeller (2026-11-18, M16-13 + M16-17)

- **Kullanıcı kararı (§9, Bedel 8):** *"Open in browser"* yalnız hata ekranlarında. **Ana oturum daraltması:** basış gönderildikten sonra cevap gelmezse gösterilmez — ilk basış kaydedildiyse aynı URL'nin tarayıcıdan ikinci gönderimi §5 satır 2'nin kayıtlı reject'ini yazar ve 60 sn debounce'u başlatır; ekran *"may not have been recorded"* der, *Try again* hiçbir şeyi yeniden göndermez. Tarayıcıya açılan URL ham URL değil, `baseURL + /t + doğrulanmış sorgu`dur.
- **Sahte konum bayrağı yalnız `true` ve bir koordinatla gider** (iki platform). `decide.go` nil olmayan her değeri değişmez `transactions` satırına yazar; `false` gönderilseydi istemcinin *"sahte değil"* beyanı kalıcı ve kural yazılabilir bir kanıt olurdu (§2.4: yokluk hiçbir şeyi kanıtlamaz).
- **Uygulama yaklaşık konumu göndermez** (iOS Precise Location kapalı; Android yalnız basıştan sonraki taze fix — önbellek reddedilince 8 sn içinde bir taze istek, API 26–30'da GPS + network yarışı). Tarayıcıdan **katıdır** (`tap.js` yaklaşık konumu da gönderir, sunucu `acc` okumaz): yaklaşık bir koordinat IP eşleşmesiyle `base:gps-conflict-review`'a haksız düşürebilir ya da IP yokken şans eseri 150 m içine düşüp sahte bir `ok` verebilirdi. Konumsuz basış satır 6'yı IP ile sağlayabilir, sağlamazsa satır 7 `flag` — kayıt yine yazılır (§4.6).
- **Bedel — Android NDEF filtresi doğrulanamaz.** `autoVerify` yalnız VIEW filtresine işler; başka bir uygulama aynı `https://taptime.mt/t` NDEF filtresini tanımlarsa NFC dağıtımı seçici gösterir ve seçilen uygulama harcanmamış SUN'u alır. Uygulama hiç kurulu değilken bu zaten böyleydi (kötüleşmez). `assetlinks.json` boşken (bugün canlıda — `TAPPA_ANDROID_CERT_SHA256` uygulama `/t`'yi karşılayana dek boş) App Link doğrulanmaz: Android 12+ linki tarayıcıya verir, 8–11 seçici gösterir.
- **Bedel — bekletilen bildirim.** XS+'ın arka plan okuma bildirimi geç açılırsa ya da iki bildirim ters sırayla açılırsa harcanmış bir URL uygulamaya ulaşır; `tap/start` sayaca bakmadığı için ekran normal düğmeyi çizer, basılırsa §5 satır 2'nin kayıtlı reject'i yazılır ve debounce başlar. Tarayıcının `GET /t`'siyle aynıdır; M16-18 ölçer.
- Logo ve M15 talep kartı uygulamada yok: ikisi de `/app/v1` tel sözleşmesine bir yol/alan ister (logo için eş işletme `?tag=` ayrımı dahil) — ayrı kart.

## Not — ADR 0051 (2026-11-25, M16-50)

§2.3 **değişmez**: uygulamada taşıyıcı token yoktur; parolayla giriş oturum ya da cihaz yaratmaz, yalnız bir aktivasyon daveti basar — cihaz ilk dokunuşta doğar.

## M17-32 notu (2026-12-22): Saatlerim tek yolun okuyucusudur

Uygulamanın ve tarayıcının *"My hours"*ı (`ledger.Reader.OwnHours`) panel raporuyla aynı yoldan okur: anahtarı açık işletmede parity
(M17-32), kapalı işletmede zincir. Hafta parity'de `workweek`'in yerel gece yarılarıdır; iş günü çıkarılamayan kayıt *"total is
incomplete"* notuyla söylenir (`OwnWeek.Unbucketed`, `Complete()` onu sayar). Tap ve sonuç ekranları değişmez.
