# Tappa — Çalışma Kuralları

> **Tappa** — "Punchless time & attendance." NFC tabanlı, cihazsız mesai takip SaaS'ı.
> NFC etiketi çalışanın cebinde değil **duvarda**: her lokasyon girişine pasif bir
> plaket (NTAG 424 DNA) monte edilir. Çalışan kendi telefonunu değdirir → tarayıcı
> açılır (uygulama kurulumu **gerekmez**; isteğe bağlı native uygulama aynı URL'yi açar — ADR 0045) → kalıcı
> oturumdan tanınır → tek butonla check-in/out.
>
> Ürün/pazar/marka detayı: **[docs/handoff.md](docs/handoff.md)** — kararların gerekçesi orada.
> Bu dosya *nasıl çalışacağımızı* anlatır, *ne inşa ettiğimizi* değil.

---

## 1. Stack — sabit, tartışmaya kapalı

| Katman | Seçim | Gerekçe |
|---|---|---|
| Dil | **Go 1.26** | tek binary, statik deploy |
| Router | **chi** (stdlib `net/http` üstüne) | framework kilidi yok, `http.Handler` uyumlu |
| DB sürücü | **pgx/v5** (pool) | Postgres'e en yakın, `database/sql` katmanı yok |
| Sorgu | **sqlc** — SQL yazılır, Go üretilir | ORM YOK; RLS ve atomik `ctr` update'i birebir kontrol |
| Migration | **goose** (`db/migrations/*.sql`) | düz SQL, geri alınabilir |
| HTML | **templ** (tip güvenli) + **HTMX** | tek binary, SPA yok |
| CSS | **Tailwind standalone CLI** | **Node YOK** — `.tools/tailwindcss` ikilisi |
| Deploy | tek VPS (AB bölgesi) + managed Postgres | mikroservis YOK |
| Mobil (isteğe bağlı) | **iOS Swift/SwiftUI · Android Kotlin/Jetpack Compose** — `mobile/ios/`, `mobile/android/` (M16-15 / M16-11'de doğar), Go modülü dışında | tarayıcı akışının yerine geçmez; üçüncü parti SDK yok (Firebase, analitik, çökme SDK'sı yok), her bağımlılık önce sorulur (ADR 0045) |
| Encode rölesi | Android Kotlin — `android/`, Go modülü dışında ayrı Gradle build | plaket kodlama aracı; Kotlin/Gradle zincirinin ilk açılımı (ADR 0017) |

**Node/npm/node_modules bu repoda ASLA yer almaz.** Bir çözüm Node gerektiriyorsa, o
çözüm yanlış çözümdür — alternatif ara veya sor. Mobil derlemeler de Node'suzdur (React Native / Expo bu
yüzden reddedildi, ADR 0045).

Yeni bağımlılık eklemeden önce sor. `stdlib > küçük kütüphane > framework`.

## 2. Komutlar

```bash
make up            # postgres ayağa kalkar
make migrate seed  # şema + KF/KM demo verisi
make seed-shifts   # KF St Julians'ın sonraki üç haftalık planı (yalnız dev, make seed'den sonra; planın kendi yazmalarıyla, sahip olarak)
make dev           # gen + css + çalıştır → localhost:8080
make gen           # templ + sqlc üretimi   ← .templ veya .sql değişince ZORUNLU
make test          # go test -race ./...
make check         # fmt + lint + test (CI'nin çalıştırdığı)
make audit         # govulncheck + kırmızı çizgi + marka (B1: kullanıcı metninde `Tappa`) taraması
make build-sandbox # sandbox sunucusu (-tags sandbox; Dockerfile hedefi app-sandbox)
make check-sandbox # -tags sandbox ile vet + staticcheck + etiketin değiştirdiği paketlerin testi
make restore-check # yedek → geri yükleme → doğrulama zinciri (docker; dev DB'ye dokunmaz)
```

`.templ` veya `db/queries/*.sql` düzenledikten sonra `make gen` çalıştırmadan
"derlemiyor" deme. Üretilen dosyalar (`*_templ.go`, `internal/store/*.go`)
**elle düzenlenmez**, ama commit **edilir**.

## 3. Dizin haritası — nereye ne yazılır

```
cmd/tappa/            main; wiring ve graceful shutdown. İş mantığı YOK. Servis
                      edilen yönlendiricinin tek kompozisyonu `appRouter`.
cmd/presencegap/      salt okuma ölçüm komutu (M17-37): varlık ↔ parity farkını işletme başına sayar
                      (`ledger.MeasurePresenceGap`). Dağıtılan imajda yok (`make build` ve Dockerfile'ın `app` aşaması
                      yalnız `cmd/tappa`'yı taşır). `config`'ten yalnız `TAPPA_ENV` ve `DATABASE_URL`'i yükler
                      (`config.LoadDatabase`; `DATABASE_MIGRATE_URL`'i yalnız eşitlik reddi için okur); işletme başına tek
                      `WithTenant` işlemi, ilk okumadan önce READ ONLY; stdout'a yalnız sayı basar, işletmeleri sırayla anar;
                      işletme kimliği ve serbest metin ne stdout'a ne stderr'e geri basılır (bozuk bayrak sabit bir satır
                      alır). Runbook: `deploy/README.md` → *"M17-37 — varlık ↔ parity farkı ölçümü"*; kümede koşmak
                      kullanıcı/ops adımıdır.
internal/config/      env okuma + doğrulama. Eksik zorunlu env = başlangıçta panic.
internal/httpx/       router, middleware (request id, tenant, auth, real-ip, rate limit)
internal/handler/     HTTP handler + DTO. Kural: parse → domain çağır → render.
                      Handler içinde iş kuralı veya SQL YOK. Askı kapısı (ADR 0025):
                      `suspension.go`, `ProtectWriting`'in son halkası; askıda açık
                      yazmalar `mountWriting`'in adlı kardeş grubunda; webhook sınıfları
                      `endpoints.OpenWhileSuspended`'dan. /v1'in kapısı `api/suspension.go`.
                      Kapsam (M17-04, ADR 0052 Ç1): `scope.go` — rota envanteri (`panelRouteScopes`, üç sınıf;
                      sınıflanmamış rota herkese 500), `scopeGate`, isteğin görünümü (`viewOf`), şube seçici;
                      yazmada kapsam okuması düşerse 503 (`writeFailed`).
                      Çalışan kartı ekranları (M17-06): `employeecard.go` — kart (görünümde okuma), düzenleme, sözlükler,
                      dizin süzgeç ve sayaçları; kişisel alanların tek handler dosyası `employeecardpersonal.go`.
                      Overtime duyurusu (T21): `announcement.go` — Overtime yayınının panel kabuğundaki duyurusu ve kapatma POST'u
                      (`/admin/announcements/overtime/dismiss`); metin `pages/announcement.templ`'dedir, kapatma üyeliğin
                      `announce.overtime` tercihidir (00165).
                      Bekleyen blok yokken inceleme sayfası bayt bayt aynıdır: blok `pages.spikeHead` (Go bileşeni) içinde yalnız
                      `LeavePending.Shown` iken, kendi ayırıcı boşluğuyla çizilir.
                      Panelin rota envanterindeki (`panelRouteScopes`) her yazma seçeneksiz panelde sunulur — `mountWriting`'in iki
                      grubundan birinde (askının durdurduğu ana grup ya da askıdan muaf adlı kardeş grup), dağıtım seçeneğine bağlı
                      olmadan; kimlik yüzeylerinin `mountGated`'i seçenek sayılmaz, panelin kipidir ve yürüyüş bayrağın iki hâlini de
                      koşar —, böylece askı yürüyüşüne girer; yalnız bir dağıtım seçeneğiyle bağlanan yazma `routewalk_test.go`'nun
                      `optionOnlyWrites`'ında gerekçesiyle adlanır — bugün canlı QR'ın iki yazması (M17-26). `/v1`, OAuth token
                      uçları, operatör, dokunuş ve aktivasyon yazmaları bu envanterde değildir.
                      Work Hours (M17-34…M17-36, M17-30): `workhours.go` (grid, kilit ve açma), `workhoursday.go` (gün modalı;
                      kipleri `unit`, `elsewhere`, `person`; `person` kipi kartın kapısıdır, kartın görünümünde, *Add* sunmaz;
                      o kipte diyaloğun okuması ve her yazması kapıdan hemen sonra kartın tek 404'üdür —
                      `TestWorkDay_TheAddIsTheDialogOutsideThePersonMode`, `TestWorkDayPerson_TheWritesAnswerTheCardsOne404`),
                      `workhoursexport.go` (birim dosyası, en çok 62 gün — `MaxExportDays`), `workhoursperson.go` (kartın Work
                      Hours tablosu, kişinin XLSX ve PDF dosyası; aralık en çok 62 gün — `MaxPersonDays`), `workdaymanual.go`
                      (M17-30: gün modalının manuel diyaloğu, *Accept*, onayı ve reddi — `/admin/work-hours/day/manual`,
                      `/admin/work-hours/day/decide`; iki yazma da `mountWriting`'dedir). Diyalog yalnız aktif mekânları sunar;
                      *Accept* yalnız önerinin kendi anını yazar, sunucunun yeniden okuduğu günde o öneri yoksa 409 ve hiçbir
                      şey yazmaz (`workDaySuggested`). Her modal yazması kişinin grid satırını ve grid'in footer'ını
                      out-of-band yeniden çizer (yazma başına bir grid okuması); `HX-Trigger: workhours:changed`'i yalnız
                      manuel diyaloğun ve kararın başarılı yazması taşır — iptal ve iş günü başlangıcı yazmaları taşımaz
                      (iptal, manuel kayıt ve karar için `TestWorkDayManual_EveryModalWriteRefreshesTheFooter`; başlangıç yazmasını
                      test sabitlemez).
                      Kurallar domain'lerde kalır: verdict `manual.Recorder`'ın (`Preview`), kararın kapısı
                      `review.(*Reviewer).Decidable`'ın (`Record`'un kendi yolu, INSERT'ten önce durur, hiçbir şey yazmaz;
                      kilidi `worklock.Peek` ile anahtarsız sorar), kilit domain'lerin. Anahtarı kapalı işletmede her Work Hours
                      rotası (kartın iki dosyası dahil) yönlendiricinin kendi 404'ünü verir; sekme ve kartın Work Hours tablosu
                      çizilmez.
                      Grid'in dört toplam sütunu (M17-39: Fixed Hours, Overtime, Planned Hours, Difference) ve sütun menüsü
                      `workhours.go`'dadır (`workhours.columns` tercihi; menünün yazması `POST /admin/work-hours/columns`);
                      çiftin ikisi de gizliyse okunmaz. Tek bir Pazartesi–Pazar haftalık dosya Fixed Hours ve Overtime'ı taşır
                      (`workhours.OneWeek`).
                      Overtime sayfası (M17-40): `overtime.go` (`/admin/overtime`, sekme `pages.TabOvertime`) — görünümdeki
                      kişilerin bir bordro ayı, her haftanın işaretli bakiyesi ve ayın sonucu, salt okur. Satırlar
                      `tenant.Staff.OvertimeRows`'tan (görünüm ifadenin içinde, ev birimi ayın son günündeki), her rakam
                      `grid.Service.Overtime`'ındır; handler toplamaz, netlemez. Anahtarı kapalı işletmede rotalar
                      yönlendiricinin 404'üdür ve sekme çizilmez.
internal/handler/operator/  platform operatörü yüzeyi (/operator, ayrı host); müşteri
                      paneli bu paketi import etmez. DB'si db.OperatorDB (ADR 0020/0021).
                      Askı ekranı (OP-15C, ADR 0025 §5) genel bakışta.
                      RMS işaretleri (M17-42, 00166) genel bakışta, `tenantrms.go`: `tenants.rms_connected_at`'in tek
                      yazarı `op_set_rms_connected`; akış düzeltme anahtarı `tenants.feed_corrections_from`'unki
                      `op_set_feed_corrections` (M17-46, 00168: açıkken iptal akışa aynı punch'ın sürüm 2 olayıdır).
internal/policy/      ⭐ policy motoru. Guardrail (kapatılamaz) + baseline +
                      tenant politikaları; effect döndürür, kayıt yazmaz.
                      Saf fonksiyon. Detay: docs/plan/m3-policy-motoru.md
internal/domain/tap/  ⭐ tap karar motoru. §5 buranın spec'i. Saf fonksiyon,
                      DB/HTTP bilmez → tablo bazlı testlerle kanıtlanır.
internal/domain/tenant/  tenant/lokasyon/departman/çalışan iş kuralları; dış API'nin yazma işleri
                      (`PutVenueTx`, `staffapi.go`) ve punch akışının okuma ucu (`PunchFeed`, M11 API-7);
                      çalışan kartı (M17-05): istihdam alanları ve sözlükler `employeecard.go`, dönemli ödeme tipi
                      `payperiods.go`, kişisel alanlar yalnız `employeepersonal.go` (kapalı liste:
                      `personaldetails_scan_test.go`; `/v1` okuyucuları onu çağırmaz); kart ekranlarının domain'i
                      (M17-06) `card.go` — görünümde kart okuması (birim geçmişi maskeli), yeniden adlandırma, dizin
                      sayaçları, öz-kart kuralı; çalışanın tarihli ev birimi
                      (M17-08): `units.go` — birim `(location_id, department_id)`, yalnız ekleme alan
                      `employee_unit_assignments`; yazarlar `Add` (işe giriş haftasının Pazartesi'si; tarih yoksa bu
                      haftanınki — M17-06) ve `Move` (birim değişince sonraki Pazartesi), işletme diliminde, doğrulanmış aktörü
                      işaretleyerek; tek çözücü `UnitsOn` (`workweek.Resolve`; hafta Pazartesi'de, ay son günde okunur);
                      punch yazmasının kapsam hedefi `punchscope.go` (M17-04: `PunchTarget` — punch'ın lokasyonu ve
                      kişinin o haftaki birimi; `PersonInScopeTx` — kişi yazmalarının işlem içi kontrolü);
                      panel girişi ↔ çalışan satırı bağı `managerlink.go` (M17-49/M17-51, ADR 0037; 00129, 00135) —
                      sahibin Link/Unlink'i, bağlı yöneticinin kendi satırını arşivleme/geri getirme/taşıma reddi
                      (`refuseOwnLinkedRow`), yönetici adresiyle ekleme reddi; arşivden dönüş `unarchive.go` (M17-07) —
                      yalnız merkez, tek işlemde `invited`'a dönüş, eski bağların (oturum, cihaz, davet, onay isteği)
                      iptali ve kalıcı `returned_at` işareti (00139); işletme silicisinin kaynağı `erasuresource.go`
                      (Q13-S4, U3; 00187) — `MarkErasureSource(ctx, tx, talep id)`: talebi işlemin tenant'ında `FOR UPDATE`
                      ile yeniden okur, yalnız onaylanmış ve açık talepte `'erasure'` kaynağını işlem yerel kurar;
                      tarihli iş günü yazarları (M17-28)
                      `daycutoffhistory.go` — kişinin *"bu günden itibaren"* geçmişi (bugün ya da geçmiş bir gün),
                      tek günlük istisna ve geri çekilmesi, her kademe `Set`'inin bugünden tarihli satırı; sıra:
                      `Actor.Mark` → kişi kilidi → öz-satır kuralı (ADR 0037) → kilit kancası (`LockCheck`) → satır +
                      00064 sütununun aynası + `audit_log`, tek işlem; hafta kilidinin ortak dili `unitweek.go` (M17-31) —
                      `UnitWeek`, `HeldWrite` (kümeyi önce okur, `Hold`'dan sonra yeniden okur; küme kaydıysa bir kez
                      yeniden, ikincide `ErrUnitChanged`), `InScope`, `WeekBelt` (kemerin DETAIL'ini `ErrWeekLocked`'a
                      çevirir) ve tüketici arayüzü `WeekHolder` (`tenant` `worklock`'u import edemez);
                      `/v1`'in istihdam yazması `employmentapi.go` (M17-43, 00167): `PUT`/`GET /v1/employees/{ref}/employment`
                      — ev birimi ve tarihli birim satırı, istihdam alanları, tarihli ödeme tipi, `/v1` koşucusunun işleminde
                      (`apikey.Writes`); yalnız RMS işaretli işletmede (`EmploymentOpen`); `terminationDate`'i yazmaz (tek
                      yazarı arşiv). Akış anahtarının okuyucusu `feedcorrections.go` (`ledger.CorrectionsSwitch`'in eşi)
internal/domain/void/  kaydın iptali (M17-29, ADR 0052 Ç3): kayıt `transactions`'ta değişmeden kalır; iptal ayrı, yalnız
                      ekleme alan bir `transaction_voids` satırıdır (00147; kayıt başına bir, gerekçe zorunlu — sınırda
                      kırpılır, 1–500 karakter). Tekil `Void`, toplu `VoidMany` (en çok 100). Kaydın `'punch-decision:'`
                      anahtarını iptal, inceleme kararı (`review.Record`) ve talep onayı alır (talep reddi almaz). Bekleyen
                      `flag`'in iptali kararın kendi kapısını sorar (`review.Check`). Görünüm dışı kayıt var olmayanla aynı
                      404'tür; toplu iptalde böyle bir id bütün partiyi düşürür. Yazma `TAPPA_PARITY_TENANTS`'in arkasındadır
                      (kapalı işletmede rota 404); fişin iptal satırı (`Voids`) anahtardan bağımsız okunur.
internal/domain/businessday/  tarihli iş gününün saf çözücüsü ve erimi (M17-28, ADR 0052 K2): bir günün kesimi tek günlük
                      istisna › kişinin tarihli geçmişi › departman › şube › işletme › 05:00 (`SystemDefault`); her kademe
                      kendi tarihli geçmişinden, her tarihli okuma `workweek.Resolve`'dur. Şube ve departman kişinin o günkü
                      biriminden (Q100 (a)); ilk birim satırından önceki gün ilk yazılan satırı okur (en küçük `created_at`,
                      sonra en küçük id). Erim `reach.go`'da (`HistoryReach`, `ExceptionReach`, `LockReach`). Saf: yalnız
                      stdlib + `workweek` (`go list -deps` testi), float yok; anahtarlar `[16]byte`.
internal/domain/dayread/  tarihli iş gününün DB okuması (M17-28): tek daraltılmış ifade (`ListBusinessDayRows`) →
                      `businessday`'in olguları → dokunuş yolunun kesimi (`Cutoff`). Dokunuş, tap ekranının tahmini ve talep
                      bunu çağırır (tek cevap); okuma çağıranın işlemindedir. Günün olgularını (`Read`) ayrıca tek hesabın
                      kesimi (`ledger.ParityCutoffs`), birim × haftanın satır kümesi (`workhours.Rows`), punch'ın haftası
                      (`tenant.RecordDay`), kesim yazarının kilit sorusu (`daycutoffhistory.go`) ve manuel kaydın iş günü anı
                      (`manual.(*Recorder).WorkDayInstant`, M17-30) okur. Pencereler: `Tap` (±4 gün), `Claim` (400 gün
                      geri — daha eski çapa iş günü çözmez, adlandırılmış bedel). Çözülemeyen değer *"iş günü yok"*tur,
                      uydurulmuş bir kesim değil.
internal/domain/workhours/  Work Hours sayfasının domain'i (M17-31…M17-36, M17-30; ADR 0052/0053). `rows.go` (M17-31 seçim 4): bir
                      birim × ISO haftanın satır kümesi — `Rows`: birimin Pazartesi'deki ev kadrosu ∩ istihdam penceresi ∪ o
                      birimde ham satırı olanlar (ziyaretçi; yalnız mekân biriminde görünür). Bir punch'ın birimi `UnitOf`'tur:
                      kişinin o Pazartesi'deki ev birimi bu mekândaysa o birim, değilse mekânın kendi birimi. Punch'ın haftası
                      okuma anı iş günündür (M17-28). `reject`/`ignored`/practice/iptal edilmiş satır ne üyelik ne `rows_seen`
                      doğurur. Bu dosya rakam hesaplamaz; haftanın ortak okuması `ReadWeek`'tir. Grid'in, gün modalının ve kişi
                      görünümünün tipleri `grid.go`, `day.go` ve `person.go`'da; dışa aktarımınki `export.go`; giriş önerisi
                      `suggest.go` (M17-30: saf, yalnız iş gününün penceresi içindeki dilim).
internal/domain/workhours/grid/  grid'in okuyucusu (M17-34). Tek hesap yolunu (`ledger`) ve hafta kilidini (`worklock`) çağırır ve
                      kilidin `Freezer`'ıdır; `worklock` `workhours`'u import ettiği için ayrı pakettir (döngü). Ürün kodunda
                      onu yalnız `cmd/tappa` bağlar. Bir istekte birimin haftası bir kez okunur (`readWeek`, `ReadWeek`'in
                      üstünde). Kilitli haftanın görüntüsü satıra tek yerde, `frozen()`'da uygulanır (grid ve gün modalı);
                      görüntünün elsewhere dakikasını yalnız merkez görünümü okur (Q99 (b)). Gün modalı (M17-35, `day.go`) aynı
                      okumanın bir kişiye süzülmüşüdür; penceresi H(D)..H(D+1), liste `UnitOf`'la, şubenin göremediği mekân bir
                      cümle. Kişi görünümü (M17-36, `person.go`, `personday.go`) kartın kendi okumasıdır, kartın görünümünde,
                      bütün birimlerin punch'larıyla. Şube görünümünde görünüm dışı mekânın çiftleri tek *"Times not shown ·
                      {süre}"* satırına katlanır; bir ucu dışarıda olan çift de dakikasıyla o satıra katlanır (saat yok);
                      inceleme ve bekleyen sayıları yalnız görünümdeki kayıtlardandır. Dışa aktarımın (`export.go`) tavanı
                      dosyanın tamamı için `ledger.ReportEventCap`'tir; sayaç `readWeek`'in içindedir.
                      Fazla mesai okuyucusu (M17-38, `overtime.go`): bir kişi kümesinin ayı tek işlemde; dakika yalnız
                      `ParityDays`'ten, kredi `Credits` tüketici arayüzünden (üreticisi `leave/credit.go`). Açık cevaplar
                      çağırandandır — T5 `WeekOver` (`workweek.WeekOverRule`) ve sorulduğu an `Now`, T6 `Partners`, T9 `CreditView`; boş bırakılanı `ErrInvalid`, hiçbiri
                      varsayılan değildir —; kilitli haftanın kaynağı `WeekSource`'tur (`grid/snapshotweeks.go`: `SnapshotWeeks`; donmuş rakam
                      sütunları `work_week_lock_people`'dadır, 00163 ve 00164). Anahtar kapalı işletmede `ErrNotAvailable`.
                      Grid'in Fixed ve Overtime'ı (M17-39, `weekovertime.go`) o okuyucunun haftasıdır, satırın Overtime'ı
                      kendi toplamı eksi Fixed; Planned ve Difference (`weekplanned.go`) `shifts.PlannedMinutes`'tandır.
internal/domain/overtime/  fazla mesai motorunun saf aritmetiği (M17-38, ADR 0052): haftalık bakiye (eşik, kredi tavanı, kısmi
                      istihdam haftasında açık yok), Perşembe kuralıyla ay neti, uygunluk ve nedenleri; yalnız stdlib +
                      `workweek`, float yok. Ürün kodunda tek çağıranı Work Hours'un okuyucusudur (`grid.Service.Overtime`;
                      kapalı liste `TestOvertime_OnlyTheReaderCallsTheEngine`).
internal/xlsx/        tek sayfalı XLSX yazıcı (M17-36 seçim 2), yalnız stdlib (`archive/zip` + `encoding/xml`): her metin
                      inline string, formül yok. Veritabanı okumaz, rakam hesaplamaz.
internal/domain/worklock/  hafta kilidi (M17-31, ADR 0053 §2.1–§2.5): `Hold` (durdurulan yazmanın ilk ifadesi: birim
                      anahtarları paylaşımlı, `Unit.Key()` bayt sırasıyla, ve aynı ifadede `tappa.hr_unit_weeks` beyanı;
                      bekleme 5 sn'ye bağlı, sonra eski `lock_timeout` geri konur; 55P03 → `ErrUnitBusy`; reddetmez, kilitli
                      kümeyi döndürür), `Peek` (yalnız soruların tutucusu, M17-35: aynı `WeekHolder`, anahtar almaz, beyan
                      yazmaz, işlenmiş kilit durumunu `LockedOf` ile okur — `void.Voidable` ve `review.Decidable`;
                      `TestLockOrder_PeekIsOnlyAQuestionsHolder`), `Lock`/`Unlock` (yalnız merkez; sıra: bekleme sınırı
                      (5 sn) → birim anahtarı **özel** → `Actor.Mark` → matris (`ActWeekLock`) → birim → en yeni olay; olay +
                      görüntü + iz satırı tek işlem; ikinci kilit `ErrAlreadyLocked`, kilitsiz haftayı açmak `ErrNotLocked`,
                      ikisi de yazmaz), `StateOf` (durum ve geç sayaç), `PreLock` (kilit öncesi liste; izin sayıları
                      `leave.(*Service).WeekOpen`'dan, gün sayıları Work Hours grid'inden; `CountLeave` ya da `CountDays`
                      bağlı değilse `ErrNotAvailable`), `CutoffCheck` (iş günü yazmalarının kaba kümesi). Görüntünün
                      rakamları `Freezer` dikişinden — üretimde Work Hours grid okuyucusu, yani sayfanın çizdiği rakamlar
                      (M17-34); yoksa `Lock` = `ErrNotAvailable`. `tappa.hr_unit_weeks`'i ürün kodunda yalnız bu paket yazar
                      (redline R5g). Plaket kriptografisi değil, tap yolu bu paketi anmaz (`lockorder_test.go`).
internal/domain/workweek/  İK'nın takvim ve kontrat aritmetiği (M17-09, ADR 0052): `Date` değer türü (`ledger.Date` onun
                      takma adıdır), Pazartesi–Pazar haftası (bir anın haftası işletme diliminde), plan kilidi anı (DST'ye
                      duyarlı), Perşembe kuralıyla ay ve okuma penceresi, istihdam penceresi ve bordro predikatı, izin
                      günlerinin pencereye açılması, genel etkin tarihli çözücü (`Resolve`: en geç başlayan; eşitlikte en yeni
                      `created_at`, sonra en büyük `id` (uuid bayt sırası); ters aralık yok sayılır), kontrat (yüzde-saat,
                      izin günü değeri — bölen parametre, varsayılan 6 —, haftalık eşik). Saf: yalnız stdlib (`go list -deps`
                      testi), float yok, saat dilimi ve "şimdi" argümandır.
internal/domain/shiftplan/  vardiya planının saf aritmetiği (M17-13, ADR 0052): `HH:MM` ayrıştırma (`Clock`; bozuk girdi
                      sınırda hata, 0'a düşmez), dilim süresi (gece yarısını aşan +1440, 00:00 bitiş 1440, mola düşülmez),
                      çakışma (sınır dahil; yalnız aynı `work_date` — gece dilimi ertesi günün erken dilimiyle karşılaştırılmaz,
                      SH-11) ve yazma yolunun iki sorusu (`FirstOverlap`, `Clash`), planlı günler (dilim başladığı güne ve kendi
                      birimine; etiketin iki sınıfı, birimi yok), grid ve footer sayıları, kontrat dağıtımı (`Allocate`: önce ev
                      birimi, sonra birim anahtarının uuid bayt sırası; `workweek.Contract`, bölen parametre), `{h}h {m}m` /
                      `{h} h {m} m` yazıcıları. Saf: yalnız stdlib + `workweek` (`go list -deps` testi), float yok (kaynak
                      taraması); birimi `[16]byte` anahtar (`tenant.Unit.Key()`) olarak alır, `tenant`'ı import etmez. DB'li
                      yazma yolu M17-14'ün ayrı paketindedir.
internal/domain/shifts/  vardiya planının yazma yolu (M17-14, ADR 0052; M17-15 kopyala ve şablon ekler): replace-day — bir kişinin
                      bir birimdeki 1–7 gününü (tek ISO haftası) 0–8 dilimle tek işlemde yeniden yazar; tek satırlık işlemler
                      tek tarihli replace-day'dir. Sıra bir ifşa kuralıdır (kişiyi bilmeyi gerektirmeyen ret önce): sınır →
                      `Actor.Mark` → kişinin `'shift-plan:'` ad alanlı kilidi (dokunuşunkinden ayrı; sunucu saati ondan sonra) →
                      kapsam yazma içinde (`ActShiftPlan`; kapsam dışı birim = var olmayan birim) ve birim çifti `departments`'tan
                      → plan kilidi (Go kapısı; 00142 INSERT ve 00143 commit kemerinin reddi aynı `ErrWeekLocked`) → kendi
                      dilimleri → kişi (arşivli değil, istihdam penceresi; `ActEmployeeRead` ile (profil lokasyonu
                      üzerinden) okunamayan kişiye var olmayan, arşivli ve istihdam dışı için tek, tarihsiz cevap) → çapraz birim çakışması (`shiftplan.Clash`; başka birim sayılan satır hep sayılır; 409
                      cümlesi Q85 (a)) → ebeveyn + `removed`/`created` çocukları. Çift kemeri `InsertPlannedShift`'in içindedir
                      (uyuşmayan çift satır yazmaz). Bütün tarihler yazmadan önce denetlenir; UPDATE/DELETE yok. Canlı okumalar
                      (birim × hafta, kişi × gün) `db/queries/shifts.sql`'dedir. Panel ucu `internal/handler/shiftwrite.go`
                      (kapsamlı sınıf, askıda reddedilir).
                      Kopya ve şablon (M17-15) `bulk.go`/`templates.go`'dadır: kopya ve uygulama tek işlemde, tek ebeveyn altında kişi
                      × içerik grubu başına replace-day'in kendi adımlarını (`planDays`, `writeDays`; etiket kolu dahil, aynı kapı ve
                      sıra) koşar; tek ihlal bütün işlemi düşürür (tek kısmi başarı `skip` kipidir), kişi kontrolleri (yok, arşivli,
                      istihdam dışı) ret değil `skipped`'dir. Kaynağın etiketi yalnız tam görünümdeki kişininkidir (`leave.FullView`);
                      `UnitLabels` kendi kapsamını taşımaz, başka okuyucu onu yeniden kullanmaz. Plan ve günlük append-only;
                      yukarıdaki "UPDATE/DELETE yok" replace-day'indir, paketin tek UPDATE'i şablonun yumuşak silmesidir
                      (`DeleteShiftTemplate`, `deleted_by`, 00142; `queries_test.go`'da adlandırılmış istisna). Şablonun adı audit
                      `detail`'ine girmez. Panel ucu `internal/handler/shiftbulk.go`.
                      Shifts sayfasının okumaları (M17-16) `grid.go`: seçicinin birimleri (görünüm sorgunun içinde), birimin
                      haftası — satırlar Pazartesi'deki tarihli birim ∩ istihdam penceresi + o birimde canlı satırı olan
                      ziyaretçiler; Fixed sütunu `UnitShare.Fixed`'dir (birimin payı, `Allocation.Budget` değil) —, etiket
                      okuyucusu tüketici arayüzüdür (`Labels`, M17-23 bağlar) ve plan günlüğü. Sayfa `internal/handler/shifts.go`;
                      haftalık plan PDF'i `internal/handler/shiftspdf.go` (M17-18).
                      Planlı dakikanın tek yolu `planned.go`'dur (M17-39, `PlannedMinutes`): birimin haftasının canlı plan
                      satırları ve kişi başına planlı dakika, çağıranın işleminde; Shifts grid'inin hücreleri ve Planned Hours'u
                      ile Work Hours'un Planned sütunu ondandır.
                      Plan etiketi (M17-23, ADR 0052 Ç4) replace-day'in etiket koludur (`ReplaceDays.Label`); izinle ilgili yarıyı
                      yalnız tüketici arayüzü `LeavePlan`'la tanır (`LockPerson` → `PlanDays` → `WritePlan`, `Refusal`; leave shifts'i
                      import eder, tersi olmaz). İki kol da kişinin `'shift-plan:'` kilidinden sonra `'leave:'` kilidini alır (sıra
                      §6'dadır). Hata kuyruğu `writeRefusal`'dır: TS001 her zaman `ErrWeekLocked`, leave'in `Refusal`'ı ancak ondan
                      sonra sorulur. `Labels` ve `LogLabels` çağıranın işleminde (`tx`) okur, ikinci bağlantı açmaz. Grid okuyucuya
                      yalnız tam çizilen kişileri verir; okuyucu bir kaydı yalnız bütün günlerinde görünümdeyse çizer (M17-20'nin "bir
                      kaydın görünümü"; görünüm dışı kayıt hiç çizilmez). Hücre önceliği: birimin dilimleri › kişinin etiketi › *"Not
                      planned"*.
                      Hücre düzenleyicisi ve kapak araması (M17-17) `editor.go`: düzenleyici yalnız ızgaranın çizdiği kişiyi açar
                      (`ActShiftPlan`'lı birimde; değilse `ErrUnknownPerson`), kilitli haftada yoktur; birimin o haftaki dilimlerini
                      ve kişinin aynı haftadaki başka birim satırlarını taşır (Q85 (a): tarih, birim adı, saat). Kapak araması
                      (`ActCoverSearch`, `LimitedFields`) işletmenin bütün kişilerinden yalnız ad, kod ve departman adını döner —
                      ızgaradakiler ve arşivliler hariç, en çok 20, `LIKE` kaçışlı (`ESCAPE '\'`); kişisel veri tablosunu ve kartı
                      okumaz. Panel ucu `internal/handler/shiftedit.go` (iki kapsamlı okuma).
internal/domain/leave/  izin yazma yolu ve okuyucuları (M17-22, ADR 0052 Ç4; 00144): `Mark` / `Confirm` / `Cancel` / `Decide`.
                      Sıra ifşa kuralıdır. Mark: sınır → `Actor.Mark` → izin kilidi (§6) → tip (satırı yoksa preset aynı
                      işlemde yazılır, `settings.go`; kapalı tip kişiden önce 400) → kişi (`ActEmployeeRead` ile okunamayana
                      var olmayan, arşivli, istihdam dışı ve görünüm dışı gün tek, tarihsiz 404) → günlerin görünümü
                      (okunabilen kişide tarihsiz 403) → ADR 0037 → günün punch'ı (409; reddedilmemiş `flag` dahil, her
                      lokasyon ve eş mekân; cevapta lokasyon/saat/sayı yok) → çakışma (tip yalnız örtüşen kayıt bütünüyle
                      görünümdeyse adlandırılır) → kapılar (`leaverules`, `Actual`; sayımlar görünümle süzülmez, `Punched`
                      sayılabilir küme, Q92 (a)) → kayıt + `audit_log`. Kapı nedeni okuyana tek fonksiyondan döner:
                      `RefusalFor(who, reason)` — yalnız aktörü ve nedeni okur; merkez olmayan her okuyucu
                      (`permission.HeadOffice` yanlış) hastalık limiti, doğum izni limiti ve ücretsiz izin kilidinde her zaman
                      `ErrGateWithheld`'i (tek nötr cümle) alır, yıllık sayaç ve öteki nedenler tipli kalır; şubeye çizilen ya
                      da döndürülen her kapı nedeni (düğme, rozet, modal) bu fonksiyondan geçer. Confirm/Cancel/Decide kaydı
                      tek aramadan bulur (`lookup`: var olmayan ve görünüm dışı kayıt aynı 404), sonra kilit altında yeniden
                      okur. Görünümün tek tanımı `view.go`'dur ve her izin okuyucusu (`PersonLeave`, `PeopleLeave`) ondan
                      geçer: kaydın her Pazartesi'si kişinin `as_of`'suz okunan birim satırlarından çözülür
                      (`ListPersonUnitAssignments` / `ListUnitAssignmentsOfPeople`); ilk satırdan önce en eski satır, profil
                      değil; satırsız kişi yalnız sahip ve merkez görünümünde. Toplu karar (≤ 100): bilinmeyen ya da görünüm
                      dışı tek id partiyi aynı 404 ile düşürür; kişi kilitleri uuid bayt sırasıyla, kayıt başına savepoint,
                      kapalı sınıflar `not_pending` / `own_row` / `written_by_you` / `limit` / `employment`; sahibin kendi
                      kaydına kararı başka onaylayan varken Go'da, kemerden önce reddedilir. 00144'ün kemer reddi kısıt adıyla
                      sentinel'e eşlenir (`leaveRefusal`); log ve audit §7. Panel ucu `internal/handler/leave.go`:
                      `/admin/leave` tek gün alır (aralık 400; `Mark` da merkez olmayan aktörün aralığını kişiye dair her
                      okumadan önce reddeder), `/confirm`, `/cancel` `scoped`; `/decide` `head-office`; dördü askıda reddedilir.
                      Roster etiketinin izin yarısı (M17-23) `plan.go`'dadır, yani `shifts.LeavePlan`'ın gövdesi: etiketin görünümü
                      (`ActLeaveMark`, her günün Pazartesi ev birimi) → günde tek canlı kayıt (aynı birimin aynı tipli planlı etiketi
                      değişmez, farklı tipi iptal edilip yeniden işaretlenir; başka birimin planlı etiketi birimi ve tarihi, tipini
                      ise yalnız görünümdeyse adlandıran 409'dur; planlı olmayan her kayıt tek nötr 409 alır) → `Planning` tarafının
                      kapıları (yıllık sayaç takvim yılı başına; retler `RefusalFor`'dan geçer). Grid'in etiketleri (`DayLabels`) ve
                      plan günlüğünün satırları `labels.go`'dadır; ikisi de çağıranın işleminde ve `view.go`'nun tek görünüm tanımıyla
                      okur.
                      Shifts düzenleyicisinin gün tipleri ve rozetleri `editor.go`'dadır (`EditorLeave` / `DayTypes`; kilitsiz,
                      tavsiye niteliğinde okuma — etiket kolu kilit altında yeniden sorar): `readFacts` + `gate` + `needOf`'un tek
                      birleşimi, kapalı her neden `RefusalFor`'dan geçer, şubeden saklanan neden açık çizilir; günün Pazartesi ev
                      birimi `ActLeaveMark` dışındaysa altı düğme kapalıdır ve hiçbir sayaç okunmaz; hastalık ve doğum rozetleri
                      yalnız merkezde; görünüm dışı kayıt tiplenmez (etkin sayılmaz, kodu rozetlerin olgularıyla taze işaret gibi
                      sorulur; başka birimin etiketi *"Day marked"*); haftalık izin tavanı görünüm dışını da sayar (adlandırılmış
                      bedel). `EditorLeave` birimi ve kişiyi kapılamaz, çağıran kapılar. Kart sayacı bu okuyucu değildir (M17-25'in
                      kardeş sayacı).
                      İzin ekranlarının domain'i (M17-25): `card.go` — kartın yıllık bölümü: kişi önce `ActLeaveRead` ile profil
                      şubesinden (`GetLeaveCardPerson`, kilitsiz; kartın kapısının tek okuyucusu, `GetLeavePerson` şubeyi taşımaz;
                      yoksa ya da görünüm dışıysa tek `ErrUnknownPerson`; şubesiz kişi yalnız merkezin, K-14); liste yalnız `annual`
                      ve yalnız görünümdeki kayıtlar (`view.go`, tarihli birim — profil şubesi değil), her durumda (reddedilen ve
                      iptal dahil, durum çipiyle); sayaç kişinin bütün yılıdır — `readFacts` + `leaverules.AnnualFor` + `AnnualBadge`,
                      editörün yıllık rozetiyle aynı sayı, `DayTypes` değil; punch'lı gün sayılmaz ve listede işaretlenir (Q92 (a));
                      hastalık ve doğum kartta hiç çizilmez; *"Current"* yılın 31 Aralık'ında `workweek.Resolve`'un seçtiği satırdır.
                      `entitlements.go` — yıllık hakkın iki yazarı (ekleme: 0–366 tam gün + zorunlu etkin tarih; yumuşak silme: yalnız
                      `deleted_by`): `Actor.Mark` → `ActLeaveSettings` → kişinin izin kilidi → arşivli 409 → ADR 0037 (Go kapısı +
                      00144 kemeri; sahibin kendi satırı `self_decided`); `audit_log` satırı gün sayısını taşımaz. `pending.go` —
                      merkezin bekleyen listesi (`ListPendingLeave` LIMIT'siz; görünüm Go'da, `MaxBatch` sınırı görünümden sonra).
                      `quick.go` — hızlı izin bileşeninin okuyucusu (`DayTypes`, `Actual` + etkin kaydın id'si ve durumu; M17-35
                      yerleştirir); çağıran kapsam kontrolünü önce geçer. Bekleyen doğan ya da bekleyene onaylanan kaydın tek cümlesi
                      `components.LeaveSentForApproval`'dır.
                      İK ayarları (M17-24): `settings.go`'nun yazarları — `SaveSettings` (bölen 1–7, haftalık izin üst sınırı 0–7,
                      yıllık varsayılan ve rozet eşiği 0–366, tatil kredisi) ve `SaveLeaveType` (açık, onay gereği; tam ve yarım
                      ücretli gün yalnız hastalık ve doğumda, 0–366); ilk kayıt materialiser'dır (ön ayarın yedi satırı aynı işlemde),
                      değişiklik getirmeyen kayıt `ErrUnchanged` ile geri alınır ve hiçbir satır bırakmaz; onayı kapatmak bekleyen
                      kaydı karara bağlamaz. `HRPage` okur, yazmaz (kayıtsız işletmeye ön ayar; "bugün" `Service.now`'dan, `nil` →
                      `time.Now`, işletmenin diliminde) ve tip başına bekleyen sayıyı okur (`CountPendingLeaveByType`, yalnız merkez).
                      Tatiller `holidays.go`: ekleme, ad/tür/`paid` düzenleme (tarih hiçbir katmanda değişmez — silinip yeniden
                      eklenir), yumuşak silme ve *"Seed Malta holidays for YYYY"* (`MaltaHolidays`; kısmi tekil indekse `ON CONFLICT …
                      WHERE deleted_at IS NULL DO NOTHING`, idempotent, canlı satıra dokunmaz); tarih ve yıl 2000–2100; aynı günde
                      ikinci canlı tatil 409. Her yazar `Actor.Mark` → `ActLeaveSettings` (yalnız merkez). Adlandırılmış bedel: bu üç
                      tablonun "yalnız merkez" kuralı veritabanında değil, Go'dadır (rota sınıfı + `settingsWriter`; 00144'ün aktör
                      kemeri rolü değil işareti ister) — bu tablolara yazan yeni bir yol `settingsWriter`'dan geçer (ADR 0052 M17-24
                      notu). Audit `hr.*`: hedef tatil id'si, tip kodu, `hr_settings` ya da yıl; `detail` yalnız alan adları, tarih,
                      yıl ve eklenen sayı — değer ve tatil adı yok. Panel ucu `internal/handler/hrsettings.go`: `/admin/hr` ve altı
                      POST'u `head-office`, POST'lar askıda reddedilir; yönlendirme bekleyen sayıyı taşımaz (`kept=yes`, sayı sayfanın
                      okuması) ve bekleyen sayı `/admin/review#leave-pending`'e bağlanır; tohumlama cümlesi sayfanın okuduğu listeyle
                      sınanır — yılın canlı Malta tarihleri (`live`): *"All … already"* yalnız hepsi canlıyken, *"Added k"* yalnız `k
                      ≤ live` iken, başka her yönlendirmede cümle yok; sekme Account'un yanında altbilgi satırıdır (`HROnly` +
                      `HeadOfficeOnly`).
                      Kapanış taramaları (M17-26): izin kaydı okuyan her işlev (`leave_records`'u okuyan bir sqlc ifadesini,
                      `readFacts`'i ya da `getRecord`'u çağıran) bu pakettedir ve `view.go`'nun tanımını kendisi sorar (`inView`,
                      `lookup`, `viewShows`); sormayan okuyucu `internal/db/leaveview_test.go`'nun gerekçeli kapalı listesindedir
                      (`leaveUnviewedReaders`, işlev düzeyinde) ve oraya bilinçli eklenir; bir kaydın Pazartesi'lerini yalnız `view.go`
                      ve `labels.go` yürür. Paket `audit_log`'a yalnız üç yazarla yazar, her biri kapalı ayrıntı tipini `Detail: d`
                      olarak: `record` (`trailDetail`), `entitlementTrail` (`entitlementDetail`), `trailSettings` (`settingsTrail`);
                      yeni bir `audit.Event` `leaveTrailWriters`'a bilinçli eklenir.
internal/domain/leaverules/  izin kurallarının saf paketi (M17-21, ADR 0052): kapalı altı kod ve sınıfı (`ClassOf`); hastalık
                      (takvim yılı) ve doğum (dönem, takvim günü; 29 Şubat'ta başlayan dönem 1 Mart'ta yenilenir) kademeleri — her
                      okumada bütün işaretli günlerden türetilir, saklanmaz, görüntü penceresine kırpılmaz; `Blocked` ≠ `NextTier`
                      (`Blocks`); tek yıllık sayaç (planlı + bekleyen + onaylı, kayıt başlangıç yılına; hak 31 Aralık'ta
                      `workweek.Resolve` ile, tam zamanlı değilse 0, oranlama yok — Q77 (a)); punch'lı izin günü hiçbir sayaca girmez
                      (Q92 (a); `Punched` kümesini okuyucu verir — M17-22, M17-27'nin sayılabilir kümesi), işaretli her hastalık günü
                      sayar (Q93 (a)); kapı (`Gate`/`FactsFor`: gerekçe önceliği, gerekçe bir anahtardır, cümle değil; istihdam tipi
                      kapısı, boş tipte altısı kapalı; etkin etiket kapalı gösterilmez; haftalık üst sınır bütün birimlerde; çok günlü
                      sorular `WeeklyOffsFit`, `AnnualUsage.Fits` — sayaç tek yılındır, çağıran yıla böler); rozetlerin değeri ve tonu
                      (metin ve renk şablonda); Malta ön ayarı (`PresetTypes`, `PresetSettings`, `MaltaHolidays` 2000–2100, Kutsal
                      Cuma tamsayı Meeus). Saf: yalnız stdlib + `workweek` (`go list -deps` testi), float yok (kaynak taraması), saat
                      ve saat dilimi yok; `shiftplan`'ın sınıf eşlemesi M17-23'tedir.
internal/domain/parity/  Work Hours'un saf parity motoru (M17-27, ADR 0052
                      K1): ±24 sa okunmuş punch'ları iş gününe `workweek.BusinessDayAt` ile
                      kovalar (kuralın kopyası yok; çözülemeyen kesim `Unbucketed`), 5 dk tekrar
                      süzgeci (ölçü önceki tutulan punch; tek istisna kaydedilen yön out→in)
                      kovalamadan önce kişinin bütün okumasında, kova içinde index parity
                      çiftleri ve iki ucu dolu ve farklı alanlı çiftin önüne 0 dk genişletme;
                      iki inceleme uyarısı (hesabı değiştirmez), ham ve bekleyen sayılar, yalnız
                      bekleyen ya da reddedilmiş punch'ı olan güne boş kova, `Awaiting`, Q70
                      işareti (çağıranın görünüm biti ∧ sayılabilir punch; kredi yok); görüntü
                      eşleştirmesi (`Display`) yalnız gösterimdir. Sınıf (Counted | Pending |
                      Listed) okuyucunundur (M17-32). Saf: yalnız stdlib + `workweek` (`go list
                      -deps` testi), float yok, saat okumaz (kaynak taraması).
internal/domain/ledger/paritypath.go  saatin tek hesap yolu (M17-32, ADR 0052 K1/K2, ADR 0053 §2.6): yayın anahtarı
                      `TAPPA_PARITY_TENANTS` (işletme listesi, `config.ParitySwitch`) açık işletmede `Hours`, `Timesheet`
                      (CSV ve `/v1/timesheets` dahil), `OwnHours` (My hours), `Anomalies` ve The Pass'in kartları
                      (`passWidgets`) saati zincirden değil parity'den okur. Anahtarı istekte bir kez `(*Reader).UsesParity`
                      sorar; ledger'da soranlar bu beşidir ve anahtarın kendisi yalnız `Reader.UseParity`'ye, talebin
                      `claim.Service.UseParity`'sine (M17-33) ve `void.New`'e verilir (`TestParityKey_OnlyTheClosedListAsks`);
                      ledger dışındaki her `.UsesParity` kullanımı `parityaskers_test.go`'nun kapalı listesindedir (bugün iki:
                      hafta kilidi `worklock.New` ve Work Hours sayfası `WorkHoursDeps.On`; talebin `parityFor`'u kendi listesinde,
                      `claimParityAskers`; `TestParitySwitch_EveryAskerIsOnTheClosedList`).
                      Sayılabilir okuma tek ifadedir (`db/queries/parity.sql`: `ListCountablePunches`; `/v1` sayfalaması
                      `ListCountablePeople`): iptal anti-join'i, practice yok, yönsüz verdict (`reject`/`ignored`) yok, kapsam
                      LIMIT'ten önce, aralık iki yandan 24 sa genişletilmiş. Tek hesap dışa açıktır — `ParityDays`,
                      `CountableClass` (FD-10: `ok` ve onaylı `flag` sayılır, bekleyen `flag` bekler, reddedilen listelenir),
                      `ParityPunch` —; ürün kodunda `parity.Compute`'un tek çağıranı `ParityDays`'tir. Kesim tarihli iş günüdür
                      (`ParityCutoffs`, M17-34: kişi listesine tek ifadede `dayread.ReadPeople` — M17-28'in `dayread.Read`'inin eşi —,
                      gün başına — istisna › kişi geçmişi › departman › şube › işletme › 05:00, şube ve departman o günün birim
                      atamasından —, aralığın iki gün öncesinden dört gün sonrasına; `TAPPA_BUSINESS_DAY_FROM`'a bakmaz); Hours,
                      Timesheet, CSV, `/v1`, Work Hours grid'i ve hafta kilidinin anlık görüntüsü bu fonksiyonu okur (grid aynı okumayı
                      `ReadWeek`'te bir kez yapar; kişi başına ifade yok — `m17-batch-bdrows`). `presencegap.go` varlık ↔ parity
                      farkının ölçümüdür, hiçbir istek çağırmaz.
                      Dokunuş anının ve sunumun okuyucuları (`floorAt`, `tapeAt`, uygulamanın sunumu, `tap.PredictDirection`,
                      `decide.go`) anahtarı sormaz, kaydedilen yönde kalır.
internal/domain/claim/  eksik yarı talebi (ADR 0032 Faz C): çapa durumu okuyucunun sınıfından
                      (tap.ClassifyCheckout), pencere, ön dolgu, K4, bant; gönderim ve karar kişi
                      kilidi altında, karar manual.Recorder.Within ile tek işlem. Talep kayıt
                      değildir; saat yalnız onayın manuel satırıyla doğar. Parity günü (M17-33): `paritychain.go`
                      (`ParityDays`); anahtarı (`TAPPA_PARITY_TENANTS`) dört giriş sorar — `Offer`, `Open`, `Submit`,
                      `evaluate` — ve yalnız `parityFor` üzerinden (`TestParityKey_TheClaimAsksInTheFourEntryPoints`); okuma
                      `readParity`: `ListCountablePunches`, küme Q107 (b)'nin (`ledger.ClaimClass`), görünüm bütün işletme;
                      günün kesimi `ledger.ParityCutoffs`'tan, gün başına (raporun fonksiyonu;
                      `TestParityClaimDB_TheClaimsDayIsTheReportsDay`), kişinin bugünkü kesimi yalnız kapıdır.
internal/domain/manual/verdict.go  manuel kaydın verdict'i (M17-50, ADR 0052 Ç2, ADR 0037): yazarın kendi işlemde
                      okunan üyeliğinin saf fonksiyonu (`VerdictFor`). Yazar bu işletmenin aktif üyeliği değilse ret
                      (`ErrWriterUnresolved`, kayıt yok); aktif üyelikte `ok` ⇔ matrisin manuel onay yetkisi (sahip ya
                      da `all` kipli yönetici) + bağlı yöneticinin kendi kaydı değil + incelemeye gönderilmedi, değilse
                      `flag`; eş mekânda `flag` yerine ret (`PartnerGate`). 00133'ün kemer adları aynı hatalara eşlenir
                      (`manualRefusal`).
internal/sun/         NTAG 424 DNA SDM doğrulama: AES-CMAC + ctr. **Plaket** kriptografisi
                      (AES-CMAC, SUN, `ctr`) SADECE burada. Skill: `tappa-sun`
internal/session/     oturum token üretimi/doğrulama (hash saklanır, token değil)
internal/appdevice/   native uygulama isteğinin "kim"i (ADR 0045 §2.3): cihaz açık anahtarı
                      (ham P-256 noktası, eğri üstünde doğrulanır), sunucu nonce'u ver/tüket,
                      ECDSA P-256 imza doğrulaması. Plaket kriptografisi DEĞİL. Karar vermez,
                      log yazmaz. Kanonik metin vektörleri: test/fixtures/appdevice_vectors.json
internal/liveqr/      canlı QR ekranı (ADR 0045 §2.5, M16-20): eşleşme kodu (65 bit), ekran oturumu
                      çerezi ve dönen QR token'ı; üçü tek `TAPPA_LIVE_QR_KEY`'den etiketle türeyen
                      anahtarlarla (HMAC-SHA256). Plaket kriptografisi DEĞİL. Karar vermez, log yazmaz.
internal/adminauth/   panel yöneticisinin kimliği ve oturumu (ADR 0031); kimlik tablolarına
                      yalnız `identity_*` / `resolve_identity_*` ile gider. Panel yazmasının aktör işareti
                      (`tappa.admin_actor`) ürün kodunda yalnız `actor.go`'nun `Actor.Mark`'ından kurulur; `Actor`'ı
                      yalnız `Verify` üretir (M17-05, redline R5d; `_test.go` R5d'nin istisnasıdır).
                      Korunan kart alanlarının (`fixed_hours`, `standard_hours_per_day`, `employment_type`,
                      `registration_status`, `hire_date`, `termination_date`, kişinin `day_cutoff`'u, ödeme dönemleri)
                      her yazarı işlemin ilk ifadesi olarak `Actor.Mark`'ı çağırır; 00132'nin öz-kart kemeri işaretsiz
                      yazmayı reddeder ve bağlı yöneticinin kendi satırını korur (M17-49). Aktörsüz adlı yazarlar `/v1`
                      koşucusu (`'api'`), migration'lar ve işletme silicisidir (`'erasure'`; Q13-S4, 00187): silici
                      yalnız bağlı satırın arşivini (`termination_date` dahil) yazar, yalnız satırın işletmesinin
                      onaylanmış, açık silme talebi varken; kemer talebi kendisi okur.
                      `preferences.go`: üyeliğin kendi tercihleri (M17-10, 00128) — seçili birim, seçili şube, sütun
                      görünürlüğü; saklı birim yalnız izin matrisi bugün izin verirse sunulur, değilse varsayılan (tek
                      lokasyon → o; çok lokasyon → seçim yok; merkez/sahip → ilk birim). Tercih yetki değildir; üyelik
                      yalnız `Verify`'ın `Actor`'ından.
                      `scope.go`: üyeliğin şube kapsamı (M17-03, ADR 0052 Ç1; 00122) — sahip hep `all`, yönetici `all`
                      ya da `locations` (güncel nesildeki şubeler; boş liste "hiçbir şey"); `Verify` her istekte bir kez
                      okur, okunamazsa 503 (`ErrScopeUnavailable`), asla "hepsi". Tek yazar `Scopes.Set`: yalnız sahip,
                      bir yöneticide (kendisinde ya da başka sahipte değil); DB her yazmanın yükleminde yeniden söyler.
internal/permission/  panelin sabit izin matrisi (M17-03, ADR 0052 Ç1): saf `Decide(actor, act, target) → Decision`;
                      rol × kip (`all`|`locations`) × kapsam × eylem; kapalı eylem kümesi, kişi başına ek yetki yok.
                      DB/HTTP bilmez; bilinmeyen rol/kip/eylem ve kapsam dışı hedef reddedilir. Handler'lara
                      uygulanması M17-04'ün; ADR 0037 öz-karar kuralı matrisin üstündedir (M17-49). `view.go`:
                      okumanın görünümü (`View`: hepsi ya da seçili şube; boş görünüm boş liste) — sorgular
                      `scope_all` + `scope_locations` olarak taşır, süzgeç sorgunun içindedir.
internal/operatorauth/ platform operatörü kimliği (ADR 0020): parola, TOTP, oturum,
                      çerez, limiter. Tenant kapsamsız; DB'ye yalnız op_* ile gider.
internal/store/       sqlc ÜRETİMİ — elle dokunma
internal/geo/         haversine, GPS yarıçap kontrolü
internal/brand/       tenant markasının çekirdeği (ADR 0023/0024): accent WCAG kapısı
                      (ParseAccent, Check, Suggest), tema gövdesi, logo kapısı (Normalize:
                      PNG/JPEG, decode'dan önce sınır, yeniden kodlama; bir decode semaforu
                      taşır). DB, log, sır yok.
internal/netx/        adres aralığı aritmetiği (bir liste yer kanıtı olamayacak
                      kadar geniş mi). Saf: `net/netip` + `math/big`, başka hiçbir
                      şey — bu yüzden hem tenant hem tap ondan çağırabilir.
internal/apiguide/    entegrasyon rehberinin (docs/api/*.md) goldmark ile HTML'e çevrimi (ADR 0030; `/docs/api`,
                      `/docs/api/tr`): ham HTML kapalı, link süzgeci renderer'ın yazdığı hedefe göre, süreç başına bir kez.
internal/qrcode/      QR kodlayıcı (ISO/IEC 18004, byte modu, sürüm 1-40), yalnız stdlib — operatör kayıt QR'ı (ADR 0020 §3).
internal/pdf/         stdlib PDF yazıcısı (M17-18, Q63 (b); yeni bağımlılık yok): sayfa (A4 dikey/yatay), metin (eğik = kesme
                      matrisi), dolu dikdörtgen, çizgi; TrueType (`glyf`) yazı tipi Type0/CIDFontType2 Identity-H **alt kümesi** —
                      yalnız çizilen glifler ve bileşik parçaları, glif kimlikleri aynı; `glyf`/`loca` yeniden yazılır, `cmap`,
                      `OS/2`, `post`, `name` ve ipucu tabloları değişmeden taşınır — + ToUnicode (Maltaca metin çıkarımı); CFF
                      reddedilir; yazı tipi bir girdidir: her ofset sınır denetimli, bir cmap'in eşlediği karakter toplamı okunmadan
                      önce 2^18 ile sınırlı. `Face` `ParseFace`'ten sonra değişmez ve eşzamanlı kullanıma güvenlidir: panel dört yüzü
                      `NewAdminAuth`'ta bir kez ayrıştırır, her dosya kendi `Document`'ına kaydeder. Akışlar `compress/zlib`; uzunluk
                      tamsayıdır (`Length`, pt/1000, float yok); saat yok, aynı çizim aynı bayt. Vardiyayı ve kişiyi bilmez — üstüne
                      M17-18'in haftalık planı (`internal/handler/shiftspdf.go`) ve M17-36'nın kişi PDF'i kurar. `fonts/`: Space
                      Grotesk + IBM Plex Mono OFL 1.1 TTF, değiştirilmemiş; lisans metinleri yanında, köken ve sha256 `README.md`'de
                      (Q87; ikiliye ~579 KB). `pdftest/`: yalnız testlerin okuyucusu — yazıcıdan bağımsız ayrıştırır, xref ofsetlerini
                      ölçer, metni ToUnicode'dan çıkarır; ürün kodu import etmez.
internal/apikey/      dış API anahtarı (M11 API-3): üretim, biçim kontrolü, HMAC; çözümleyicinin
                      taşıdığı olguyu (iptal, API erişimi) değerlendirir; owner paneli eylemleri.
                      Anahtar her yazdırma yolunda yer tutucu basar; log yok (ADR 0028 §3).
                      Idempotency çalıştırıcısı da buradadır (`Writes`: tek işlem — talep → iş →
                      sonuç; ADR 0028 §8). `/v1` yazma koşucusu (`Writes`) ürün kodunda `tappa.admin_actor_source`'u
                      `'api'` olarak (işlem yerel) kuran tek yazardır; ikinci ve son ürün yazarı işletme silicisinin
                      `tenant.MarkErasureSource`'udur (`'erasure'`; Q13-S4, 00187); migration'lar dışında başka yazarı
                      yoktur (M17-05, redline R5d).
internal/handler/api/ /v1 yüzeyi (M11 API-4), ayrı host `TAPPA_API_HOST` — isteğe bağlı, yoksa
                      `/v1` her host'ta 404: iki yönlü host kapısı, kimlik zinciri, JSON hata,
                      64 KiB sınırı, askı kontrol noktası, openapi.yaml. Müşteri paneli import
                      etmez, o da paneli import etmez (ADR 0028 §13). Uçların işi panelin domain'inden
                      geçer (ör. `PUT /v1/locations` → `tenant.Venues`); API kanıt (IP/GPS) yazmaz.
                      OAuth erişim token'ı da (ADR 0047 §8): rota başına kapsam (`scope.go`), eş süzgeci.
                      Faz F okumaları (ADR 0054; askıda açık, yazmaz): `GET /v1/shifts` (`shifts.go`, M17-44; kapısız,
                      bağlı işletmede `authoritative: false`), `GET /v1/leave` (`leave.go`, M17-45; tip değil sınıf; RMS
                      işareti yoksa 404), `GET /v1/manual-records` (`manualrecords.go`, M17-53; akış anahtarı kapalıysa
                      404). Dönem okumaları `internal/domain/ledger`'da (`shifts.go`, `manualrecords.go`), izninki
                      `leave.Service.ApprovedForAPI`; kapsamları bekleyen listededir (`internal/oauth`).
internal/oauth/       "Connected apps" yetkilendirme sunucusunun çekirdeği (ADR 0047): dört sır değerinin
                      biçimi ve HMAC'i, PKCE, bekleyen istek çerezi, onay/kod takası/refresh/revoke ve
                      /v1 token çözümlemesi; değerler her yazdırma yolunda yer tutucu basar.
internal/handler/oauthapi/  `POST /oauth/token`, `/oauth/revoke` ve `GET /oauth/authorize` ön kapısı —
                      ana host'ta, panel zincirinin dışında; çerez okumaz (ADR 0047 §3, §5).
internal/invite/      davet basımı ve gönderimi; K-17 davet kuyruğu işçisi (M11 API-6 — `invite_requests`,
                      kira 60 sn, kod **gönderim anında** basılır, kuyrukta kod yok; `webhook.Worker`'ın işi).
                      K-22 kapısını, kesiciyi ve tavanları basımdan **önce** okur; istek en çok 72 sa bekler.
internal/webhook/     K-19'un süreç içi "işi olan tenant'lar" kümesi ve işçi iskeleti (M11 API-4)
                      — tenant'lar arası tarama YOK; uç nokta ve mühürlü imza anahtarı API-9'da,
                      teslim (kira, geri çekilme) API-10'da (ADR 0028 §6). İmza (`X-Taptime-Signature:
                      sha256=…`) ve `tt_whsec_` anahtarı burada (`signing.go`). Tenant başına **tek**
                      bekleyen zamanlayıcı (en erken vade kalır) — çağrı sayısıyla büyümez.
internal/webhook/delivery/  K-19'un teslim işi (M11 API-10): kira (`FOR UPDATE SKIP LOCKED`, 60 sn),
                      HTTP işlem DIŞINDA, sonuç kira eşleşmesine koşullu; geri çekilme 1/5/30 dk ·
                      2/6 sa → `dead`; kapalı kapıda teslim bekler, ölmez; tur süre bütçeli (`RunBudget`).
                      `delivered`/`dead` satırları 90 gün sonra işletmenin turunda silinir (T130; bekleyen asla).
internal/punchwire/   punch olayının tel biçimi — `/v1/punches` öğesi ve webhook gövdesi aynı DTO.
internal/webhook/endpoints/  sahibin tek uç noktası (M11 API-9): adres kuralı, `TAPPA_WEBHOOK_KEK` ile
                      mühürlü anahtar (bir kez gösterilir), ping, ping + "yeniden gönder" kovası
                      (`audit_log`'dan, saatte 10), teslim günlüğü ve "yeniden gönder" (API-10). Ayrı paket: `internal/webhook`
                      DB okumaz.
internal/egress/      SSRF-güvenli giden HTTP istemcisi (M11 API-9): dial anında izin listesi (IANA
                      kaydı birebir + düğüm/ingress listesi), Proxy nil, yönlendirme yok, 10 sn, gövde
                      okunmaz; sonuç yalnız kapalı sınıf + durum. Egress açıkken tek savunma (ADR 0028 §7).
internal/sandbox/     sandbox simülasyonu (M11 API-11): `POST /v1/sandbox/taps` gerçek dokunuş yolundan
                      (SUN + atomik ctr + `tap.Decide`), `/v1` yazma koşucusunun TEK bağlantısında;
                      sanal plaket yalnız `0053…` UID'li. YALNIZ `cmd/tappa/sandbox.go` (`//go:build
                      sandbox`) import eder; ikizi `nosandbox.go` — prod derlemesinde yoktur (ADR 0028 §11).
internal/db/virtualtags.go  sanal plaket izin listesi: sandbox'ta her çözümleme ve her eklemede gerçek
                      NXP UID'si (`0x04…`) reddedilir; prod/dev'de kapalı (ADR 0028 §11).
internal/db/adminscope.go  kip ve kapsam yazmaları (ham SQL; yüklem `resolve_admin_owners_by_tenant` + hedef≠aktör + hedef
                      yönetici); tek okuyucu `db/queries/adminscopes.sql` → `ReadAdminScope` (yalnız güncel nesil).
                      Dördüncü yazar `DeleteStaleAdminScopeRowsAt` (M17-04): sahibin şube silmesinden önce yalnız
                      sayılmayan satırları siler — eski nesil (`scope_gen` < yöneticininki) **ya da** kipi `all` olan
                      yöneticinin her satırı (okuyucu satırı yalnız `locations`'ta sayar; `all`→`locations` nesli artırır).
deploy/sandbox/       sandbox manifestleri — UYGULANMADI (alan adı yok); adımlar deploy/README.md.
  — aşağıdakiler HENÜZ YOK, M11'de doğacak (ADR 0027/0028) —
internal/db/holding.go  kapalı listedeki holding_* çağrıları, elle ve tipli (resolve.go
                      emsali); ayrı bir holding paketi yok (ADR 0027 §2).
internal/domain/ledger/site.go  işverenin okuyucularında eş mekân satırını adlandırır ve
                      fişte/kuyrukta K-39'u uygular (ADR 0027 §9; kapsam aşağıda §9).
internal/db/feedtimeouts.go  olay yazan tetikleyicilerin (punch akışı) takılı yazıcı zaman
                      aşımları; açılışta bir kez okunur (ADR 0028 §5).
db/migrations/        goose SQL. Uygulanmış migration DEĞİŞTİRİLMEZ, yenisi yazılır.
db/migrations/00144   izin tek model (M17-20, ADR 0052 Ç4): `leave_records` ve `leave_steps` — ikisi de append-only (durum
                      doğuş ve adımlardan türer; canlı = reddedilmemiş ve iptal edilmemiş) —, `leave_types`, `hr_settings`
                      (varsayılanı yok — değer Go preset'inden), `annual_leave_entitlements`, `public_holidays`. Her okuyucu
                      canlılık anti-join'ini taşır (adlandırılmış istisna: kimlikle arama `GetLeaveRecord`) ve hiçbiri LIMIT
                      taşımaz. İki kayıt tablosunu, onların sqlc ifadelerini, bir izin domain paketini ya da bir izin kaydının Go
                      tipini adlandıran her ürün Go dosyası `internal/db/leave_test.go`'nun `leavePlaces` izin listesindedir; liste
                      kapalı alanlara (tap, aktivasyon, canlı QR, `/v1` (sandbox dahil: `internal/sandbox/` ve `cmd/tappa`'nın
                      `sandbox.go` / `nosandbox.go` ikizi, M17-26), akış, operatör, holding, defter) giremez ve 00144'ten başka
                      migration iki tabloyu anmaz.
db/queries/           sqlc kaynak SQL
web/templates/        .templ dosyaları
web/static/           css/img/js — Go binary'sine embed edilir
android/              plaket encode rölesi (ADR 0017) — personel uygulaması DEĞİL; Go modülü dışında ayrı Gradle build
mobile/ios/           isteğe bağlı personel uygulaması, Swift/SwiftUI (ADR 0045); Go modülü dışında
                      (M16-15'te doğar)
mobile/android/       isteğe bağlı personel uygulaması, Kotlin/Compose (ADR 0045); Go modülü dışında,
                      `android/`'den ayrı build (M16-11'de doğar)
deploy/k8s/42-api-ingress.yaml  `api.taptime.mt` → yalnız `/v1` (M11 API-13a); `TAPPA_API_HOST` (05-config) ile
                      **aynı değişiklikte** gelir, rollout beklemesinden **sonra** uygulanır, DNS-only.
docs/adr/             mimari kararlar (NNNN-baslik.md)
docs/api/             dış entegratörün rehberi (M11 API-12): `integration-guide.md` (EN, asıl) + `.tr.md` (TR);
                      `apidocs` paketiyle gömülü, `/v1/guide.md` ve `/v1/guide.tr.md` kimliksiz. İki dil
                      **birlikte** değişir (yapısal + sayı eşlik testi); her iddia bir teste bağlı, örnekler
                      gerçek handler'lardan basılır; gerçek sır/IP/e-posta yazılmaz (gizlilik taraması).
test/fixtures/        seed.sql + test vektörleri
```

## 4. Kırmızı çizgiler — ihlal edilemez

Bunlar tercih değil, ürünün varlık sebebi. Bir görev bunlardan birini ihlal
ediyorsa **dur ve sor**, sessizce uygulama.

1. **Biyometrik veri asla toplanmaz/saklanmaz.** Parmak izi, yüz, ses — hiçbiri.
   Telefonun kendi ekran kilidi bizim katmanımız değildir; ondan veri almayız. Uygulamada
   biyometri API'si ve biyometrik anahtar erişim denetimi yoktur (ADR 0045 §3).
2. **GPS yalnızca tap anında okunur.** Arka plan konum, sürekli takip, geofence
   izleme YOK. Bu hem GDPR gereği hem satış argümanı. Uygulamada arka plan konum izni ve
   modu da yoktur (ADR 0045 §3).
3. **`transactions` immutable.** UPDATE/DELETE yok. Düzeltme = yeni kayıt +
   `audit_log`. Mesai kaydı hukuki delil olabilir. Dışa bakan izdüşümleri de append-only'dir:
   `punch_events` (ADR 0028 §4) ve `site_punches` (ADR 0027 §9). `site_punches`'ı yalnız `holding_feed`
   yazar; `punch_events`'i iki tetikleyici (`holding_feed`, `punch_feed`) ve `00050` geri doldurması
   yazar — üçü dışında yazan yoktur. İptal de bu listeden yazılır: `punch_feed` `transaction_voids`'tan da tetiklenir ve
   işletmenin düzeltme anahtarı açıkken iptal, aynı punch'ın `version` 2, `status = 'voided'` olayıdır; bunun için
   `tappa_feedwriter` `punch_events`'i okur (SELECT) (sütun düzeyi; tam liste ADR 0054 K-6) (kullanıcı kararı 2026-12-24, ADR 0054 K-6). Holding kaydı iptal
   edilemez; holding akışı değişmez. `00050` yeniden koşulabilir (yalnız olayı olmayan punch'ı
   yazar); planı istatistiğe değil sorgunun metnine bağlıdır (`TestFeedBackfill_ThePlanIsTheTexts`). `punch_events.direction` (`in`/`out`) işverenin
   `transactions.type`'ıdır; onay olayı ana kaydın yönünü taşır (K-40, kullanıcı kararı 2026-10-14).
4. **`ctr` kontrolü atomik.** Oku-sonra-yaz replay açığıdır. Tek ifadede:
   `UPDATE tags SET last_ctr=$2 WHERE uid=$1 AND last_ctr < $2 RETURNING …`
   Etkilenen satır 0 ise → REJECT. Bunu asla transaction dışı iki adıma bölme.
   Holding'deki ikinci kopya `holding_advance_tag_counter` (ADR 0027 §2) aynı tek ifade
   kalıbıdır (`FOR UPDATE` + katı `<`); SQL düzeyindeki yarış testi ikisini birlikte koşar.
   `make audit`'in R4'ü sayaç yazmasını ifade olarak okur (çok satırlı, takma adlı; `_test.go`
   hariç), ama kanıt değildir — garanti katı yüklem, `tags_counter_monotonic` tetikleyicisi ve
   yarış testleridir.
5. **Tenant izolasyonu her katmanda.** Her tabloda `tenant_id`, her tabloda RLS
   politikası, uygulama `tappa_app` rolüyle bağlanır (NOBYPASSRLS, tablo sahibi
   değil). Sorgularda ayrıca açık `tenant_id` filtresi — kuşak+kemer.
   **Bilinçli istisnalar dört tanedir** — tenant sınırını aşmanın yalnız bu dört yolu var (üçü
   uygulamanın, dördüncüsü bir insanın):
   **(1) `op_*`** (ADR 0021) — platform operatörünün SECURITY DEFINER fonksiyonları;
   `tappa_operator` yalnız onları çağırır, tenant verisine her erişim
   `operator_audit_log`'da iz bırakır; operatör kimliği ayrıdır ve tenant kapsamsızdır
   (ADR 0020). **(2) Aynı holding'deki tenant'lar arası dokunuş ve görünürlük** (ADR 0027)
   — yalnız ADR 0027 §2'deki **kapalı** `holding_*` fonksiyon listesi ve holding
   tetikleyicileri (`tappa_holdingdefiner`); holding üyeliğini yalnız `op_*` yazar; holding
   dışı bir tenant bu yüzeye hiçbir yoldan erişemez (tek, sınırlı istisna: bir üyelik bittikten
   sonraki 60 sn — K-29'un çıkış penceresi — içinde toleranslı kollardan yazılan satırlar **iki
   yönde de** karşı tarafın izdüşümüne ve akışına düşer: çıkandan kalana, kalandan çıkana), eş bir
   tenant holding dışı bir tenant'ın anahtarını (plaket uid'i, lokasyon id'si) veremez. Saha
   görünürlüğü `site_punches` izdüşümüdür (append-only); onu yalnız `holding_feed` tetikleyicisi
   yazar, sahanın okumaları sıradan RLS'li sorgulardır. Bu üç istisnanın dışında kalan dış akış
   yazıcısı `tappa_feedwriter`'dır (NOLOGIN, **NOBYPASSRLS**, üyesiz; ADR 0028 §4): kendi-tenant
   olay tetikleyicisinin sahibidir, tenant sınırını aşmaz; holding punch'ının iki olayını holding
   tetikleyicisi yazar (K-31). Bir işlem tek bir sayaç kümesine olay yazar — sayaç kilit sırası
   buna dayanır ve kural mekaniktir: kümenin dışında olay yazan ikinci satır kilitten önce
   `SQLSTATE TF001` ile reddedilir (ADR 0028, API-2 uygulama notu). İşareti
   (`tappa.feed_counters`) önceden yazan bir işlem kontrolü atlatır ve başka tenant çiftlerinin
   holding dokunuşlarını 40P01'e sürükler — o kayıt yazılmaz; ürün kodunda bu ayarı yazan yol
   yoktur ve redline R5c adı `db/migrations/` dışında reddeder. **Listeye
   fonksiyon eklemek, bir fonksiyonun dönüş sütunlarını ya da definer'ın sütun matrisini
   genişletmek, `holding_peer`'e kip **ya da imza** eklemek (T124'ün küme biçimi `holding_peer(a, mod)`
   kullanıcı onaylı, 2026-10-19; GRP-1'in `holding_group()` okuyucusu, `holding_peer(a)` kadro biçimi ve
   definer'a `holdings (id, name)` kullanıcı onaylı, 2026-10-20) ya da bir kipin süzgecini veya zaman kuralını
   gevşetmek kullanıcı onayı + ADR 0027 değişikliği ister** (ADR 0027 §2; testler: ADR 0027
   §2'deki imza katalog testi ve sütun matrisi testi).
   **(3) Panel yöneticisinin kimliği** (ADR 0031) — bir kişi tek kimlikle birden çok işletmeye üye
   olur. Kişi verisi tenant kapsamsız beş tabloda durur (`admin_identities`, `admin_identity_resets`,
   `admin_identity_verifications`, `admin_signup_claims`, `admin_identity_events`); `tappa_app`'ın
   bunlarda hiçbir yetkisi yoktur; `admin_users.identity_id` / `linked_via` / `linked_at` /
   `unlinked_at`'i yazamaz, `linked_via` / `linked_at` / `unlinked_at`'i okuyamaz. Erişim yalnız ADR 0031 §5.2'deki **kapalı** `identity_*`
   listesiyle (sahibi `tappa_identitydefiner`: NOLOGIN, BYPASSRLS, NOSUPERUSER, üyesiz, varsayılan
   yetkisi yok, yalnız sütun düzeyi GRANT) ve salt okuma `resolve_identity_*` / `resolve_admin_invite_*`
   / `resolve_signup_claim_*` çözümleyicileriyle (`tappa_resolver`, ADR 0002 md.7) ve işletmenin kendi
   bağlamında oturum alabilen owner'larının yalnız id'lerini veren `resolve_admin_owners_by_tenant`'la
   (`tappa_resolver`, ADR 0031 §5.2'nin M14-16b notu) olur. Kimliği yazan
   her fonksiyon kimliği bir **sırdan** bulur (canlı oturum, sıfırlama/davet/kayıt/doğrulama token'ı; e-posta değişikliğinin geri alma linki;
   `identity_link_by_email` doğrulama token'ı **ve** aynı kimliğin canlı oturumuyla);
   adlandırılmış beş istisna `identity_open_session` (Go tipiyle bağlı, 00011 YÜKÜMLÜLÜK 5'in
   karşılığı), geçici `identity_create_for_signup` (kendi transaction'ında yazılmış tek satır; M14-17'den
   sonra kalkar), `identity_record_failed_login` (yalnız `admin_identity_events`, kimlik kovasıyla
   sınırlı), `identity_claim_signup`'ın parola kolu (Go tipiyle bağlı — parolayı Go doğrular; yalnız
   aktif üyeliği olmayan kimliğe, kayıt taslağının token'ıyla ve taslağın adresindeki kimliğe yazar) ve `identity_erase_member` ve `identity_erase_tenant_invites` (yalnız işletmenin kendi bağlamında, o işletmede onaylanmış ve açık bir silme talebi varken ve yalnız o işletmenin satırları için; Go tipiyle bağlı silici çağırır). Bu kuralın dışında kalan üç bakım yazarının uygulama yolu yoktur: `identity_reconcile()`
   (`EXECUTE` yalnız `tappa_owner`'da; M14-06b'nin migration'ı ve M14-19'dan önce runbook çağırır,
   contract B'de düşer), M14-06'nın backfill migration'ı (`tappa_owner`, ADR 0031 §5.8) ve M14-19'un
   migration'ı (`tappa_owner`; yalnız bayrak kapalıyken açılmış onay pencerelerinin `confirm_open_until`'i,
   ADR 0031 §5.8, §8 adım 5); bunların ve adlandırılmış beş istisnanın dışında kimliği ya da
   `admin_users`'ın bağ sütunlarını (`identity_id`, `linked_via`, `linked_at`, `unlinked_at`) sırsız yazan
   yoktur. Kimlik yazmayan ama sırra da
   anahtarlı olmayan yazarlar adıyla şunlardır:
   `identity_open_signup_claim` (yalnız taslak satırı, oranla sınırlı), `identity_open_reset` (yalnız bir
   sıfırlama linki + bir `reset_requested` olayı; kimlik başına tek canlı link, EM-7C), `identity_open_row_session` (yalnız tek satırlık panel oturumu; satırın kilidi altında güncel digest + aktif + reddedilmemiş üyelik, Go tipiyle bağlı — ADR 0036) ve iki sabit periyotlu süpürme. BYPASSRLS gövdelerinde tenant tablosuna dokunan **her** ifade açık bir `tenant_id` yüklemi
   taşır. Bir tenant'a yazan her fonksiyon o tenant'ın `audit_log`'una yazar; satır karşı tenant'ı,
   kişinin üyelik sayısını ve `identity_id`'yi anmaz; bir istek her an tek tenant bağlamında koşar.
   `tappa_app`'ın `admin_users.identity_id`'yi okuması (geçiş oran kovası) adlandırılmış bir kalıntıdır ve
   ADR 0031 §5.1'deki tarama testleriyle sınırlıdır. `tappa_operator` ve `tappa_opdefiner` hiçbir
   `identity_*` / `resolve_identity_*` fonksiyonunu çalıştıramaz ve kimlik tablolarında yetki taşımaz.
   **Listeye fonksiyon eklemek, dönüş sütunlarını, definer'ın sütun matrisini ya da `tappa_app`'ın veya
   `tappa_resolver`'ın kimlik sütunlarındaki ve tablolarındaki yetkilerini genişletmek kullanıcı onayı +
   ADR 0031 değişikliği ister** (testler: ADR 0031 §5.2'deki imza katalog testi ve sütun matrisi testi;
   yetkiler: ADR 0031 §5.1, §5.2).
   **(4) Bir insanın doğrudan veritabanı erişimi** (ADR 0048, kullanıcı kararı 2026-11-17) —
   `tappa_readonly` ve `tappa_readwrite`: BYPASSRLS (tüm tenant'lar), NOSUPERUSER, üyesiz, hiçbir
   tablonun sahibi değil, `op_*`/`holding_*`/`identity_*`/`resolve_*` dahil hiçbir SECURITY DEFINER
   fonksiyonu çalıştıramaz. Yalnız üretimde, operatörün bant dışı uyguladığı
   `deploy/db/scoped-access.sql` ile yetki alır (geliştirmede rol var, yetki yok); yalnız `tappa`'ya
   bağlanır ve yalnız `tappa-viewer` kimliğinin `tappa-postgres-0`'a port-forward'u üzerinden ulaşılır
   (`deploy/k8s/02-viewer-rbac.yaml`) (erişim yolu eski: üretim veritabanı db1'e taşındı; yeni yol ADR 0048
   değişikliğinde yazılacak). İkisi de her tabloyu okur (geri tutulan liste hariç: `deploy/db/scoped-access.sql`); `tappa_readwrite`'ın yazma yetkisi
   **`tappa_app`'ın kendi INSERT/UPDATE/DELETE'inin kopyasıdır** (tablo ve sütun düzeyinde, dosyanın her
   koşusunda) — definer'ların tabloları (`feed_counters`, `holding*`, `platform_*`, `oauth_clients`,
   `operator_read_tickets`, `admin_identities`) ve append-only tablolarda UPDATE/DELETE kapalı kalır
   (§4.3, §4.6); `tags`'te ayrıca anahtar sütunları, INSERT, DELETE ve `last_ctr` UPDATE kapalıdır
   (§4.4, §4.7); BYPASSRLS'nin ekleyeceği iki şey de çıkarılır: hiçbir tabloda `id`/`tenant_id`
   UPDATE'i yok, RESTRICTIVE politikanın daralttığı fiil (`oauth_codes`/`oauth_tokens`/
   `webhook_deliveries` DELETE) yok. Yazdıkları satır düzeyinde iz bırakmaz (ADR 0048 §5 madde 12). Uygulama **asla** bu rollerle bağlanmaz (`verify-deployment.sh
   db-role` onları yalnız loopback'ten kabul eder). Yetkiyi genişletmek kullanıcı onayı + ADR 0048
   değişikliği ister.
6. **Kayıt asla kaybolmaz.** Kanıt yetersizse REJECT edip atma: kaydı yaz,
   `verdict='flag'` ver, müdür onay kuyruğuna düşür. Sessiz onay da yok: *"sessiz onay"*, sistemin kendi
   başına asla onaylamaması demektir; kayıt `flag` yazılır ve müdürün kuyruğunda bekler. Kullanıcının
   2026-11-02 kararından beri çalışanın sonuç ekranı onay beklediğini **söylemez** (adlandırılmış, kabul
   edilmiş bedel: müdür karar verene dek kişi saatin sayıldığını sanabilir — ADR 0023).
   Holding dokunuşunun site satırı ve olay yazan her satır checkin'de savepoint içinde yazılır ve
   **yalnız tap yolunda**, yalnız kapının (`holding_site_gate`), izdüşümün (`holding_feed`) ya da
   akışın (`punch_feed`) 55P03'ünde **bir kez** yeniden denenir; iki beklemeden (> ~4 sn) uzun bir
   kilit adlandırılmış bedeldir (ADR 0027 §13 madde 16, 18, 23). Sahanın `tags`/`locations` satırlarını `transactions`'ın kendi anahtarları
   bekler — orada süre sınırı yoktur, sınır isteğin zaman aşımıdır. Bu tablolara dokunan migration
   ve el işi kendi `lock_timeout`'unu koyar (`deploy/README.md`).
7. **NTAG AES anahtarları repoda yer almaz.** DB'de KEK ile sarmalanmış saklanır
   (`tags.aes_key_ref`), log'a asla yazılmaz. Test vektörleri ayrı ve sahte.

`make audit` bu maddeleri mekanik olarak tarar; geçmesi ihlal olmadığını kanıtlamaz.

## 5. Tap karar motoru — spec

Bu bölüm `internal/domain/tap` **ve** `internal/policy` baseline'ı için normatif
metindir. Kod bundan sapıyorsa kod yanlıştır.

Kararlar kod içi `if` zinciri değil, **policy motorundan** gelir:
**satır 1–5 guardrail** (`sys:*`, kodda gömülü, hiçbir müşteri kapatamaz) ·
**satır 6–7 baseline** (`base:*`, tenant değiştirebilir). Hiçbir **karar veren** politika
eşleşmezse sonuç `flag`'dir — sessiz onay imkânsız (§4.6); `note` etkisi karar değildir (ADR 0029). `tap.Decide` bağlamı
kurar ve dönen effect'i uygular; yön, trust ve geç kalma **hesaptır**, politika
değildir.

**Dört kanıt:** SUN = *şu an fiziksel dokunuş* · oturum çerezi ya da uygulama cihaz anahtarı (ADR 0045) = *kim* ·
statik IP = *nerede* · GPS = *yedek nerede*.

Kanıt **anlamıyla** tanımlıdır, biçimiyle değil: bir lokasyonun kayıtlı adres
aralıkları **bir mekânın ağının olabileceğinden geniş** ise o liste *"nerede"*
hakkında hiçbir şey söylemez, bu yüzden **IP eşleşmesi sayılmaz**. Ama satır 6
bir **AYRIK**tır (*"IP eşleşti **veya** GPS < 150 m"*), dolayısıyla düşen yalnız
**IP yarısıdır** ve sonucu kanal ile GPS belirler — dört şeklin dördü de ölçüldü
(2026-08-20; liste `{0.0.0.0/1, 128.0.0.0/1}`, kaynak `203.0.113.7`):
**NFC + GPS eşleşmesi** satır 6'yı GPS yarısıyla **sağlar** → `ok`, `trust=50`,
not *"verified via GPS only"* (`base:gps-only-allow`) · **NFC + GPS yok** →
satır 7 → `flag`, `trust=20` (`base:no-evidence-review`) · **QR + GPS eşleşmesi**
→ GPS tek başına yetmez (§5'in kendi QR cümlesi) → `flag`
(`base:qr-requires-ip`) · **QR + GPS yok** → `flag` (`base:no-evidence-review`).
**Dördünde de kayıt yazılır** (§4.6). Ölçü **büyüklüktür**,
kapsama değil: aile başına en çok **bir ISP tahsisinin iki katı** — IPv4'te bir `/7`
(2^25 adres), IPv6'da bir `/31` (2^97). *"Dışarıda bir şey bırakıyor mu"* diye sormak
üç turda üç kez aşıldı, çünkü bir uzayı **isim sayarak** tanımlıyordu: `10.0.0.0/8`
tümleyeni kapatıldıktan sonra `25.0.0.0/8` tümleyeni (tek hane farkla) ve
`192.0.2.0/24` tümleyeni (24 satır, dışarıda kalan blok hiç yönlendirilmez) hâlâ
kabul ediliyordu. Kural **yazma** tarafında (mekân kaydedilemez) ve **okuma**
tarafında (böyle bir liste kanıt sayılmaz) aynı fonksiyonla uygulanır; okuma tarafı
gerekli çünkü `transactions` **değişmezdir** (§4.3) — yazma kapısı geçmişte
kaydedilmiş bir aralığı düzeltemez. (`internal/netx`, backlog T40.)

**Karar sırası — ilk eşleşen kazanır:**

| # | Koşul | Sonuç |
|---|---|---|
| 1 | Etiket `lost` veya `retired` | `reject` |
| 2 | SUN geçersiz (CMAC uyuşmuyor **veya** `ctr` artmadı) | `reject` |
| 3 | Oturum yok / geçersiz | aktivasyon sayfası (kayıt yok); onaylı aktivasyon bekleyen tarayıcıda **aktivasyon dokunuşu** (kayıt yok, ADR 0026); uygulamada iptal edilmiş cihaz → 401, kayıt yok (ADR 0045 §2.3) |
| 4 | Çalışan `deactivated` | `reject` + denemeyi logla + güvenlik uyarısı |
| 5 | Aynı **kişi** 60 sn içinde tekrar | `ignored` |
| 6 | IP eşleşti **veya** GPS < 150 m | `ok` (IP yoksa not: `verified via GPS`; uygulama sahte konum bildirdiyse `flag` — `base:mock-location-review`) |
| 7 | ikisi de yok | `flag` — kayıt alınır, onay kuyruğuna düşer |

**Holding (ADR 0027) — tablonun numaraları değişmez, iki ek kural.** Tablonun önünde §4.5'in
uygulaması olan `sys:tenant-mismatch` durur (guardrail listesinde #1): plaketin tenant'ı oturumunkinden
farklıysa `redirect`, **hiçbir** tenant'a kayıt yok — **ama yalnız iki tenant aynı holding'de eş
değilse** (`TagTenantID ≠ SessionTenantID ∧ ¬SameHolding`). Eşse dokunuş bir **holding
dokunuşudur**: kayıt **işverende** (oturumun tenant'ı) yazılır, `site_*` sütunları plaketin
tenant'ını adlandırır; karar **işverenin** politikalarıyla verilir (sahanın lokasyon istisnaları
uygulanmaz); debounce (satır 5) ve yön zinciri işverendedir ve iki tenant'ın plaketlerini birlikte
kapsar. `SameHolding` bir sunucu olgusudur (sayaç ilerletmesinin sonucu ya da katı
`holding_tap_site`), motor onu hesaplamaz. **Yeni guardrail `sys:cross-tenant-qr-site-ip` (K-1g):**
kanal `qr` ∧ holding dokunuşu ∧ **saha IP'si eşleşmedi** → `flag`; yeri `sys:person-debounce`'tan
(satır 5) **hemen sonra**, baseline'dan (satır 6–7) önce; işveren onu ne gevşetebilir ne `deny`'e
sıkılaştırabilir. **Aktivasyon** (satır 3) yalnız davetin **kendi** tenant'ının plaketinde
tamamlanır — ADR 0026 değişmez; canlı oturumlu ve aktivasyonu bekleyen bir tarayıcıda eş tenant'ın
plaketi aktivasyonu değil holding dokunuşunu üretir (K-35). **Sayaç atlaması** (`ctr_gap`)
holding NFC dokunuşunda ilerletme ifadesinin içinde hesaplanır ve işverenin `base:ctr-gap-review`'ı
onu tek-tenant'taki anlamıyla uygular (kullanıcı kararı K-1i, 2026-10-14).

**Kilitli hafta — politika motorunun dışındaki tek adım (M17-47, ADR 0054 D6; kullanıcı kararı U6, 2026-12-26).** Tablonun
numaraları ve guardrail listesi değişmez. `tap.Decide` etkiyi verdict'e çevirdikten **sonra** tek bir adım koşar
(`internal/domain/tap/weeklock.go`): RMS'ine bağlı ve parity anahtarı açık işletmede kişinin **ev biriminin** dokunuş günündeki
ya da önceki gündeki haftası kilitliyse (kilidin kaynağı sorulmaz: işletme bağlanmadan önce panelden konmuş kilit de sayılır —
eğilim daha çok incelemedir) ve sonuç `ok` ise sonuç `flag`'dir — kayıt yazılır, kuyruğa düşer (§4.6). Başka hiçbir
sonuç değişmez: `reject` (işletmenin `deny`'ı dahil), `ignored` (satır 5 önce gelir), `redirect` ve `flag` aynen kalır; kanal fark
etmez. Guardrail değildir (guardrail terminal olur, kanıt notlarını düşürür, `deny`'ı `flag`'e çevirirdi). `MatchedSid`, `Layer`,
politika sürümü, `policy_context`, motorun notları ve güven puanı korunur; kayıt notuna *"Week locked; decide after it is
unlocked."* eklenir (USER-approved 2026-12-26 (text page); adlandırılmış bedel: izde kural
`allow`, kayıt `flag`). Ev birimi olmayan hafta
kilitsizdir; lokasyonun haftası okunmaz; holding dokunuşunda işverenin bağlantısı, anahtarı ve ev birimi geçerlidir. Okuma
`checkin`'de, kişi kilidinin altında, bir savepoint'te düz bir okumadır (birim anahtarı yok, hata yükselten kemer fonksiyonu
yok, kilit beklemesi 5 sn ile sınırlı); düşerse sonuç motorunkidir ve kayıt yazılır. Anahtar kapalıyken okuma yoktur ve davranış
değişmez; dokunuş yolu anahtarı yalnız bu adım için sorar, yön için asla (`TestParityKey_OnlyTheClosedListAsks`'in adlı istisnası). Vakalar
`TestDecide_LockedWeekFlagsAnOkTapAndKeepsTheEngineTrail`, `TestDecide_LockedWeekChangesNoOtherOutcome`,
`TestDecide_TheWeekLockFacts`.

- **Debounce KİŞİ bazlıdır, etiket bazlı değil.** Sıra halinde farklı kişiler
  aynı plakete art arda dokunabilmeli.
- **Debounce'un "60 sn"si SUNUCU zamanıdır** (ADR 0006, 2026-08-01). Mesafe iki
  ölçünün **küçüğüdür**: istemcinin beyan ettiği `occurred_at` farkı **ve**
  veritabanının hesapladığı kayıt yaşı (`clock_timestamp() − created_at`, yalnız
  tap kanalları; `manual` öncül muaf — müdürün yazdığı satır dokunuş değildir).
  Yalnız beyana bakmak dört ayrı şekilde aşılabiliyordu (ölçüldü): geriye tarihleme ·
  öncülü seçme (`ORDER BY occurred_at`) · ileri tarihleme (negatif mesafe guardrail'i
  kapatıyordu) · eşzamanlılık. Sonuncusu için karar + kayıt **kişi başına advisory
  kilit** altında tek transaction'da koşar. **QR'da bu tek frendir** — sayaç yok.
- **Güven puanı:** `20 (taban) + 50 (IP eşleşti) + 30 (GPS eşleşti)`.
- **Sahte konum** (`base:mock-location-review`, ADR 0045 §2.4): isteğe bağlı uygulama, işletim sisteminin konumu sahte bir sağlayıcıdan geldi dediğini bildirirse (`tap:mockLocation`), satır 6 sağlansa bile — IP ya da GPS eşleşse de — sonuç `flag`'dir; kayıt yazılır (§4.6). Bu bir **istemci beyanıdır** (GPS'in kendisi gibi): yalnız aleyhe okunur, *"sahte değil"* bildirimi de bildirimin yokluğu da hiçbir şey kanıtlamaz. Tarayıcı bunu okuyamaz ve anahtarı taşımaz; eksik anahtar eşleşmez, yani tarayıcı yolunun her sonucu aynen kalır (`TestDecide_MockLocationAbsentLeavesEveryOutcomeAsItWas`, `TestDecide_MockLocationReported`). Baseline'dır, tenant değiştirebilir; güven puanını değiştirmez. `tap:client` (`browser` | `app`) isteği kabul eden uç noktadan, sunucuda türetilir ve tek başına sonucu değiştirmez (`TestDecide_ClientAloneChangesNoOutcome`). Yeni belge var olan işletmeye onaysız girer: ilk dokunuşta ya da bir sahibin paneldeki ilk yetki sorusunda (müdürün sorusu yazmadan reddedilir), hangisi önce gelirse; ikisi de aynı materialiser'ı kullanır ve hiçbir şeyi saklı olmayan işletmeyi panel kurmaz (ADR 0045 Bedel 10).
- **Yön (in/out):** kişinin **son açık girişi** (dokunuşun anında açık olan), bu dokunuşun
  **iş günü başlangıcından önce değilse** ve `StaleOpenIn`'den (18 sa) yeniyse bu dokunuş onu
  kapatır (`out`); değilse bu dokunuş `in`'dir ve eski giriş *"çıkış eksik"* anomalisi olarak
  kalır (notla) — hata tek iş gününe hapsolur. **İş günü takvim günü DEĞİLDİR:** gün dönümü
  saatinde (yerel duvar saati) başlar; tenant saat diliminde ve dokunuşun **beyan edilen**
  anında hesaplanır (ADR 0032). **Kesim tarihlidir** (M17-28, ADR 0052 K2): bir günün kesimi tek
  günlük **istisna** › kişinin tarihli **geçmişi** › departman › şube › işletme › 05:00 sırasıyla
  çözülür; her kademe kendi tarihli geçmişinden okunur (`employee_day_cutoff_exceptions`,
  `employee_day_cutoff_history`, `day_cutoff_tier_history`; 00160). Şube ve departman çalışanın
  **o günkü birim atamasıdır** (`employee_unit_assignments`), profil değil — kullanıcı kararı
  Q100 (a), 2026-12-22, ADR 0053 §3.3; ilk birim satırından önceki gün ilk yazılan satırı okur.
  Kademe değişikliği bugünden geçerlidir, taşıma birimi sonraki Pazartesi'den değiştirir: geçmiş
  günler ne kademe değişikliğiyle ne taşımayla kayar. Kişi geçmişi bugünden ya da geçmiş bir
  günden, istisna tek bir güne yazılır; ikisi de kilitli haftaya değemez (*Hafta kilidi*, aşağıda).
  Çözücü saftır (`internal/domain/businessday`); dokunuş, tap ekranının tahmini ve talep aynı
  okumayı kullanır (`dayread.Cutoff`); çözülemeyen değer *"iş günü yok"*tur, uydurulmuş bir kesim
  değil. 00064'ün kesim sütunları bugünkü değerin aynasıdır ve okunmaz. Rusty Bar 18:00–02:00 vardiyasında 05:00
  dönümüyle 02:00 çıkışı akşamın girişini kapatır; dönümü kesen bir gece vardiyası (fabrika
  22:00–06:00) departman override'ı ister — ayar ekranı uyarır. Yön **hesaptır**, politika
  değildir. İptal edilmiş kayıt (`transaction_voids`) yön zincirinde yoktur (M17-52, Q109 (a), kullanıcı kararı
  2026-12-22): iptal edilmiş giriş açık giriş değildir, iptal edilmiş çıkış bir girişi kapatmaz; motor (`tap.Decide`,
  `tap.PredictDirection`) değişmez, değişen yalnız girdisidir — iptal yoksa her cevap aynıdır; verdict, güven puanı ve
  kural da aynıdır (`TestRecordDB_AVoidedRecordIsNotInTheDirectionChain`). İş günü kuralı yalnız yayın anahtarı `TAPPA_BUSINESS_DAY_FROM` etkinken
  (sunucunun saati ≥ değer) uygulanır; anahtar yokken yalnız 18 sa kuralı geçerlidir
  (ADR 0032 §A.8).
  Çalışan tap ekranında tahmini yönü değiştirebilir (ADR 0032 §B.3): iki düğme de açık
  bir yön gönderir, motor kilit altında kendi yönü D'yi hesaplar (`tap.PredictDirection`
  — `GET /t`'nin tahmini aynı fonksiyondur) ve kayıt istenen yöndür.
  `direction_source='employee'` ⇔ kaydedilen yön ≠ D (D'ye eşit istek `auto`); verdict,
  güven puanı ve politika bağlamı değişmez, geç kalma kaydedilen yöne göre ölçülür,
  `reject`/`ignored` isteği düşürür; kayıt notu *"direction chosen by employee"*; çalışanın
  sonuç ekranı not basmaz (kullanıcı §9 kararı, 2026-11-02). İstek yalnız iş günü varken
  uygulanır — yayın anahtarı etkin **ve** kesim çözülebilir; yoksa düşer, kayıt D'dir
  (§B.5). İstek form alanı `want`'tır: çözülebilen bir form gövdesinde `want`'ın hiçbir
  değeri 400 değildir; çelişen ya da tanınmayan değer *"istek yok"* sayılır ve değeri
  loglanmadan uyarılır (ADR 0032 §B.3). Rapor bir çıkışı yalnız kendi iş gününün ve 18 saatin içindeki
  girişle eşler; iş günü anı olmayan satırlar (manuel ve M15 öncesi) yalnız 18 sa
  kuralıyla eşlenir.
  **Parity anahtarı açık işletmede** (`TAPPA_PARITY_TENANTS`, M17-32; ADR 0052 K1) saat raporun zincirinden değil parity'den ve
  okuma anının iş gününden gelir (`internal/domain/ledger/paritypath.go`; bu iş günü `TAPPA_BUSINESS_DAY_FROM`'a bakmaz): bir
  çıkışı hangi girişin kapattığına yön karar vermez, iş günü içindeki sıra karar verir. Kaydedilen yön yalnız dört yerde okunur —
  5 dk tekrar süzgecinin tek istisnası (out→in), görüntü eşleştirmesi (`Display`, yalnız gösterim), `parity_mismatch` uyarısı
  (`employee_direction` uyarısı `direction_source`'u okur) ve açık bir parity gününün *"checkout missing"* ile *"check-in missing"*
  listelerine ayrılması (Q74) —; geç kalma yine kaydedilen `in` ile, kendi vardiyasına göre ölçülür. Dokunuş anının (yön tahmini
  dahil) ve sunumun okuyucuları (The Pass'in tape'i dahil) kaydedilen yönde kalır.
- **Geç kalma** çalışanın KENDİ vardiyasına göre: departman vardiyası varsa o,
  yoksa **tap edilen** lokasyonun vardiyası (profildeki lokasyon değil — zincirde
  şube değişimi normaldir). Farklı şubede tap nota işlenir, raporda ayrı görünür.
  `base:cross-location-note` bir **not**tur (`note` etkisi, ADR 0029): karar vermez, başka şubedeki
  dokunuş aynı kanıtın ev şubesindeki sonucunu alır; cümle kayıt notuna gider, çalışanın sonuç
  ekranına **gitmez** (kullanıcı kararı 2026-10-19; 2026-11-02'den beri o ekran hiçbir not basmaz). 2026-07-26 baseline'ını saklayan tenant'larda
  eski `allow` durur; o etkinken panel bir kanıt kuralının kapatılmasını reddeder (T125).
- **Unutulan çıkış:** sistem çıkış kaydı **üretmez**. Açık kayıt anomali olarak
  listelenir, müdür manuel girer. Açık kayıtlar saat toplamına **girmez** ve
  raporda toplamın eksik olduğu açıkça söylenir. Çalışan eksik saati **talep**
  edebilir (ADR 0032 Faz C): sonuç ekranında tek kart (*"What time did you leave?"*;
  yalnız `business_day_start` dolu çapa, en çok iki gösterim — K4). Talep kayıt
  **değildir** (`punch_claims`); saati yalnız müdürün onayı yazar — manuel kaydın tek
  yazarından bir `channel='manual'` satırı. Gönderilmeyen ya da reddedilen talepte
  açık kayıt listede kalır.
  Parity anahtarı açık işletmede açık kayıt parity'nin açık çiftidir (iş gününün eşi olmayan son punch'ı) ve kaydedilen yönü `in`
  ise bu listededir; ADR 0032 §A.6'nın altı sınıfı (`ClassifyCheckout`) saat hesabında kullanılmaz — dokunuş anının yön çözümü onu
  kullanmaya devam eder. Kesimi çözülemeyen punch hiçbir güne girmez (`Unbucketed`); rapor, CSV ve My hours toplamın eksik
  olduğunu söyler, `/v1` `complete: false` döner.
  Anahtarı açık işletmede talep kartı parity gününe bakar (M17-33, Q64 (a)). Çapa, tek sayılı bir parity gününün açık
  punch'ıdır: çıkış eksikse açık `in`, giriş eksikse günün tek `out`'u. K4, gösterim sayısı, metin ve tek düğme değişmez. K4
  zincirin kuralıdır ve gününü okuma anında, M17-28'in tarihli çözücüsüyle gün başına okur (`ledger.ParityCutoffs`, raporun
  fonksiyonu; Q102 (a)). Tekrar süzgecinin günden düşürdüğü punch talebin kümesinde kalır ve K4 onu sayar.
  `business_day_start`'sız çapa kart almaz (Q103 (a)). Pencere çapanın iş günüdür, çapanın 5 dk dilimi hariç; 18 sa sınırı
  yoktur. Hâlâ bugünün gününde açık olan giriş, çıkış talebine konu olmaz (Q108 (b)). Onay, talebin satırı kümeye eklenince
  gün çift sayılı oluyor **ve** çapa ile yeni satır aynı çiftin iki ucuysa kapatır (Q104 (a)). Bekleyen talep karar anında
  yeniden yargılanır; artık geçerli değilse onay satır yazmaz, ret yine karar verir. Anahtarı kapalı işletmede zincir aynen.
- **Unutulan giriş:** sistem giriş üretmez. Kapatacağı açık bir girişi olmayan çıkış
  (önceki kaydı bir çıkış, daha önceki bir iş gününün girişi ya da hiçbir şey; ADR 0032
  §A.6 (b), (c); yalnız `business_day_start` dolu satırlar) saate girmez,
  `Totals.OutWithoutIn`'de sayılır, Odd shapes *Check-in missing* listesine düşer ve
  raporda toplamın eksik olduğu söylenir. İş günü dönem başından önce başladıysa rapor onu
  `StartedEarlier` dikişinde sayar, liste yine gösterir. Düzeltmenin fazla çıkışı (e) ve
  S'siz satır (d) yetim değildir. Çalışan eksik girişi de talep edebilir (çıkışı adlandıran
  cümle — *"You clocked out at 12:00 but there's no clock-in."* — ve *"What time did you
  come in?"*; aynı kart ve aynı kurallar); onaylanırsa müdürün manuel girişi o çıkışı
  kapatır.
  Parity anahtarı açık işletmede bu liste açık çiftinin punch'ı `out` kaydedilmiş iş günleridir (*Check-in missing*, Q74);
  `StartedEarlier` dikişi ve *"Closed too late to be a shift"* yoktur (parity gününün azami süresi yoktur, okuma iki yandan
  24 sa genişletilir).
- **QR kanalı** (`channel='qr'`): SUN yok → **IP zorunlu**, GPS tek başına yetmez
  → `flag`. QR fotoğraflanır ve süresiz geçerlidir; fiziksel dokunuş kanıtı yok.
  Baseline politikası `base:qr-requires-ip`, tenant değiştirebilir.
  **Canlı QR** (`channel='qr_live'`, ADR 0045 §2.5, M16-21): mekândaki ekranın ~20 sn'de bir
  dönen, sunucu imzalı kodu; plaket yok, sayaç yok. Kanal **token'dan** türer (`GET /q`
  token'ı açar; istek alanından değil). Statik QR'ın kuralı aynen: **IP zorunlu**, GPS tek
  başına → `flag` (`base:live-qr-requires-ip` — kullanıcı kararı 2026-11-19, ayrı belge ki
  mevcut işletmelere de ulaşsın; tenant değiştirebilir). Dört guardrail, hepsi kayıt yazar:
  imza/biçim tutmuyor ya da ekran o lokasyonda yok → `reject` (`sys:live-qr-unverified`,
  Q39 a) · ekran kaldırılmış ya da lokasyon pasif → `reject` (`sys:screen-not-active`,
  satır 1'in eşi) · holding ekranı → `reject`, site sütunları dolu (`sys:cross-tenant-live-qr`,
  Q43 b) · token ömrü + 10 sn ağ payı geçmiş → `flag` + not (`sys:live-qr-expired`, Q39 b).
  `sys:tap-freshness` canlı QR'a da uygulanır (kod bir anı kanıtlar, kayıt basışta zamanlanır).
  Debounce kişi başına ve kanallar arasıdır — sayaç olmadığı için tek fren; aynı token'ı
  okuyan iki kişi ikisi de kayıt. Satırda `tag_uid`/`ctr` NULL, `location_id` ekranın
  lokasyonu, `sun_valid` false. `/v1`'de `channel: qr` + `qrKind: live`, `tagId: null` (Q38 a).
- **Aktivasyon dokunuşu** (practice tap'in yerini aldı — ADR 0026): davet linki bir
  sihirbaz açar; onay POST'u yalnız onayı kaydeder ve bu tarayıcıya bağlar (daveti
  tüketmez, oturum vermez). Aktivasyon, o tarayıcıdan gelen ilk **gerçek NFC**
  dokunuşunda tamamlanır: **ilerletmeyen** ön kontrol (işverenin — aynı tenant —
  **aktif**, monte bir plaketi) → `sun.Verify` (önce CMAC, sonra atomik `ctr`) → kemer
  (Verify'ın çözdüğü hâlâ o plaket) → tek ifadeli tüketim → oturum. **Uygulama yolu**
  (ADR 0045 §2.3) aynı sıradır: `/app/v1/activate/bind` onayı tarayıcı yerine cihazın
  her aktivasyonda yeni ürettiği, dışa aktarılamayan **donanım** anahtarına bağlar
  (iOS Secure Enclave, Android Keystore; yazılım anahtarı reddedilir; kullanıcı
  doğrulaması yok — §4.1) — tüketmez, cihaz doğurmaz; `activate/complete` ilk gerçek
  NFC okumasını bağlı anahtarın imzasıyla taşır: sahiplik kanıtı → ön kontrol →
  ilerletmeyen **bağ** kontrolü → `sun.Verify` → tek transaction'da tüketim + kişinin
  tarayıcı oturumlarının ve eski uygulama cihazlarının iptali + cihazın doğuşu. İki
  yolda da bu dokunuş **`transactions` satırı yazmaz**; sonraki dokunuş sıradan check-in'dir. Yeni kayıt `practice=true`
  olmaz; tarihsel practice satırları saate sayılmaz ve yön zincirine girmez (ADR 0008).
  **NFC'siz yollar** (M16-23, ADR 0026 Bedel 3 iptal): aynı onay bağından sonra kanıt
  (1) **canlı QR** olabilir — `GET /q` (tarayıcı) ya da `activate/complete`'in `liveQR` alanı
  (uygulama), aynı sıra, `sun.Verify`'ın yerinde token doğrulaması: imza → ekran satırı →
  davetle **aynı tenant**, hizmette (iptal yok, lokasyon aktif) → pencere (`TokenLifetime` + ağ
  payı, ölçü anı *şimdi*) → tüketim; basılı QR yine aktive edemez — ya da (2) **müdür onayı**:
  yalnız çalışanın profil şubesinde (yoksa işletmenin hiçbir yerinde) çalışan canlı QR ekranı
  **yoksa** (sunucu reddeder), 6 haneli kodlu, 15 dk ömürlü istek (`activation_requests`) →
  panelde onay/ret (tek yön, `audit_log`; kendi telefonuna onay yok) → tüketim + onayın toplanması
  tek transaction: tarayıcıda `POST /activate/approval/collect`'te (*Check now* ya da onayı gören
  sayfa betiği), uygulamada onaylı isteği okuyan `approval/status` çağrısında. İkisi de
  **`transactions` yazmaz**.
- **Manuel kayıt:** `channel='manual'` + `entered_by` dolu; raporlarda ayrı görünür. Bir yöneticinin elle girdiği kayıt, onay yetkisi yoksa ya da incelemeye
  gönderilmişse `flag` doğar ve başka bir yetkilinin kuyruğuna düşer. Panel hesabı kendi çalışan satırına bağlı
  yöneticinin kendi elle girişi de `flag` doğar (ADR 0037). Manuel `flag`'e onu yazan karar veremez; kayda karar
  verebilecek başka bir sahip ya da merkez yönetici yoksa sahip `self_reviewed_own_entry` damgasıyla karar verebilir.
  Şube yöneticisi eş mekânda manuel kayıt yazmaz; bağlı merkez yöneticisi eş mekânda kendi kaydını giremez.
  Kayıt değiştirilmez, iptal edilir (M17-29, ADR 0052 Ç3): iptal kaydın yanına yazılan kendi satırıdır
  (`transaction_voids`) — kim (panel yazmasında işlemin doğrulanmış aktörü, 00147'nin kemeri), ne zaman (`created_at`,
  yalnız veritabanının varsayılanı) ve neden (gerekçe). İptal edilmiş kayıt bekleyen `flag` kuyruğundan ve sayaçlarından
  düşer (`TestVoidReaders_EveryFlagReaderDropsAVoidedRecord`) ve karar almaz: incelemesi reddedilir, çapası iptal edilmiş
  talep kuyrukta kalır ve yalnız reddedilebilir; Transactions geçmişinde iptal satırıyla durur. Bekleyen bir `flag`'i
  iptal etmek onun kararını vermektir: iptal kararın yetkisini de ister. Bağlı yöneticinin kendi kaydını ve yazarın kendi
  girdiği bekleyen manuel kaydı iptali reddedilir; her ret gerekçesiz tek bir `record.void_refused` satırı bırakır (ADR 0037
  §10 ölçüt 5). Bağlı sahip kendi kaydını iptal edebilir (`self_decided`). Holding satırı, `reject`/`ignored` ve practice
  satırı iptal edilmez. Saat okuyucuları iptal edilmiş kaydı
  anahtardan bağımsız okumaz (M17-32): zincirin altı ifadesi (`ListWorkedShiftEvents`, `ListWorkedShiftEventsForEmployee`,
  `ListTimesheetShiftEvents`, `ListOpenCheckIns`, `ListCheckoutsWithoutCheckIn`, `CountMaskedOpenCheckIns`) ve parity'nin
  sayılabilir okuması iptal anti-join'ini taşır — rapor, anomali, CSV, `/v1` ve My hours. Dokunuş anının ve sunumun okuyucuları
  da onu okumaz (M17-52): `GetLastOpenTransaction` (dokunuşun ve tahminin açık girişi; app home'un varlık bilgisi de ondandır),
  The Pass'in `CountOnTheFloorByVenue`'su ve talebin zinciri `ListPunchClaimChain`. Talebin çapa okuması (`GetPunchClaimAnchor`)
  iptal edilmiş çapayı okumaya devam eder; onayın reddi ayrı bir iptal okumasıdır (`IsTransactionVoided`, değerlendirmeden
  önce → `ErrAnchorVoided`). Debounce (§5 satır 5) iptali görmez: iptal
  edilmiş bir dokunuş 60 sn içinde yine frendir.
- **Hafta kilidi** (Work Hours, M17-31, ADR 0053 §2): merkez bir birimin (`(location_id, department_id)`)
  ISO haftasını kilitler. Kilit append-only bir **olaydır** (`work_week_locks`, `lock` | `unlock`; durum en
  yeni olaydır) ve aynı işlemde yalnız sayılardan oluşan bir **görüntü** dondurur (`work_week_lock_days`,
  `work_week_lock_people`; ad, tip, gerekçe yok; satırları kendi kilit işlemine mühürlü). Açma görüntüyü
  silmez. Kilitleyen ve açan birimin advisory anahtarını (`'hr-unit:'||tenant||':'||lokasyon||':'||departman`
  ya da `-`) **özel** alır (en çok 5 sn, aşılırsa `ErrUnitBusy`); kişi kilidi ve `FOR …` almaz. Kilit **yalnız
  merkezindir** (`permission.ActWeekLock`; 00161'in `work_week_lock_needs_head_office` kemeri).
  Kilidin durdurduğu her yazma — manuel kayıt, inceleme kararı, talep onayı ve reddi, iptal, izin
  `Mark`/`Confirm`/gerçek iznin `Cancel`'ı/`Decide`, `Staff.Move` — `worklock.Hold` ile birim anahtarlarını
  **paylaşımlı** ve işlemin **ilk ifadesi** olarak alır (`tenant.HeldWrite`; manuel kayıt ve talep kararında aynı
  kalıbın `manual.(*Recorder).WithinWeeks`'i: aktör işaretinden ve kişi kilidinden önce; `tenant.InScope` şube
  yöneticisinin kapsamı dışındaki birimin anahtarını almaz — adlandırılmış istisna `Staff.Move`, rotada yalnız
  merkezin) ve aynı ifadede
  denetlediği birim-haftaları beyan eder (`tappa.hr_unit_weeks`; yalnız `worklock` yazar — redline R5g).
  Kilitli haftadaki yazma reddedilir ve hiçbir şey yazmaz (`ErrWeekLocked`, panelde 409; kilitleyen anahtarı
  tutuyorsa 503; toplu yazarlarda satır başına — iptalde `failed: week locked`, izin `Decide`'da
  `FailWeekLocked`). Yazmanın sorusu (`void.Voidable`, `review.Decidable` — sayfanın GET'i) aynı yolu
  `worklock.Peek` ile koşar: anahtar almaz, beyan yazmaz, işlenmiş kilit durumunu okur; basışta yazma yeniden
  yargılar (`TestLockOrder_PeekIsOnlyAQuestionsHolder`, M17-35). Kapsam dışı hedef yine var olmayanla aynı 404'ü alır. **Dokunuş beklemez ve
  reddedilmez** (§4.6): tap yolu birim anahtarı almaz, 00162'nin `transactions` kemeri
  `WHEN (NEW.channel = 'manual')` taşır. Kilitli haftaya gelen dokunuş yazılır ve **geç sayaca** düşer:
  kişi başına max(0, canlı ham satır − görüntünün `rows_seen`'i) toplamı, artı görüntüde olmayan kişinin
  satırları. Kilit kişinin o Pazartesi'deki **ev biriminin** kilididir; punch'ın haftası okuma anı iş gününün
  haftasıdır (05:00 kesimde Pazartesi 03:00 önceki haftadır). DB kemeri (00161, SECURITY INVOKER,
  `tappa_hr_week_open` ailesi) her durdurulan tabloda BEFORE INSERT'tir: birim anahtarını **beklemeden**
  dener (alamazsa reddeder) ve en yeni olayı okur. Beyan etmeyen yazarda punch'ın iki aday haftasının ikisini
  de denetler (adlandırılmış aşırı ret). İş günü yazmaları (M17-28) Go'da anahtar almaz (adlandırılmış sapma):
  `worklock.CutoffCheck` ve kemer D−1'in haftasından itibaren kaba kümeyi reddeder — kişide o Pazartesi'nin
  ve sonraki birimleri, departmanda kendi birimi, şubede lokasyonun bütün birimleri, işletmede hepsi;
  istisnada kendi haftası, gün Pazartesi ise önceki hafta da. Durdurulmayanlar: plan yazmaları ve plan
  etiketleri (`leave_records` `WHEN origin <> 'shift_plan'`), planlı etiketin *Remove*'u, `Staff.Add` (kişinin
  ilk birim satırı). İlk satır dışındaki panel birim satırı bu haftanın Pazartesi'sinden önceye tarihlenemez
  (`unit_assignment_not_backdated`). Yeni bir durdurulan yazma hem `HeldWrite`'tan geçer hem 00161 kalıbında
  bir kemer alır; envanter `internal/domain/worklock/lockorder_test.go`'dadır.
- **API'nin açtığı lokasyon** (`PUT /v1/locations`, M11) kanıtsız doğar: panelden IP/GPS tanımlanana
  kadar dokunuşları satır 7'ye (`flag`) düşer, kayıt yine yazılır. Lokasyonun `active` etiketi karar
  motoruna girmez (K-20).

Bu tablodaki her satırın — ve yukarıdaki iki holding kuralının — adı `TestDecide_...` ile
başlayan bir test durumu olmalı.

## 6. Veritabanı kuralları

- Her yeni tablo şunlarla doğar: `tenant_id uuid NOT NULL`, `ENABLE ROW LEVEL SECURITY`,
  `FORCE ROW LEVEL SECURITY`, `tenant_id` üzerinde politika, `tenant_id` üzerinde indeks.
  Beşinden biri eksikse migration eksiktir (GRANT dahil; bkz. docs/plan/m1-veri-katmani.md).
- **Tenant kapsamsız tablo** (yalnız platform operatörü — ADR 0020/0021 —, holding
  üyeliği: `holdings`, `holding_members`, yazarı yalnız `op_*` — ADR 0027 — ve panel
  yöneticisinin kimliği: `admin_identities`, `admin_identity_resets`,
  `admin_identity_verifications`, `admin_signup_claims`, `admin_identity_events`, yazarı
  yalnız `identity_*` — ADR 0031 — ve OAuth uygulama kaydı: `oauth_clients`, yazarı
  yalnız `op_*` — ADR 0047): R5
  muafiyetiyle **görünür** (`scripts/redline-check.sh`), `tappa_app`'tan **açık**
  `REVOKE ALL` (dev/prod varsayılan yetkileri yeni tabloya yetki verir — ölçüldü),
  `ENABLE` **ve** `FORCE ROW LEVEL SECURITY` birlikte (`scripts/pg-restore-verify.sh`
  ikisinin sayısı farklıysa geri yüklemeyi reddeder). Tenant verisi olmayan bir sütunun
  adı `tenant_id` **olmaz** — R5 ve RLS testleri tabloyu o addan tenant tablosu sayar.
- **`arwd` varsayılanına güvenilmez** (M11'de kondu, **kalıcıdır** — her yeni tablo ve
  fonksiyon; ADR 0028 §1). Üretimde
  `pg_default_acl` yeni tabloyu `tappa_app`'e dört fiille (`arwd`) doğurur; eskiden taze CI'da
  `ar` idi ve CI fazla yetkiyi göremiyordu. Bu yüzden her yeni tabloda `REVOKE ALL … FROM tappa_app` + yalnız
  gereken fiil ve **sütunlara** açık `GRANT`; **UPDATE hep sütun listesiyle** (tablo düzeyi
  UPDATE sütun kısıtını ezer). Her yeni fonksiyonda `REVOKE ALL ON FUNCTION … FROM PUBLIC`;
  tetikleyici fonksiyonlarında `EXECUTE` yalnız sahipte. Taze hacimde (dev ve CI)
  `scripts/db-init/03-dev-production-default-acl.sql` üretimin `arwd`'ini kurar; katalog testi
  tablo × fiil × sütunu matrisle karşılaştırır ve dar kurulmuş DB'de CI'da düşer, yerelde atlanır
  (eski hacim → `make db-reset`).
- Tenant bağlamı bağlantı başına `SET LOCAL app.tenant_id` ile verilir; politikalar
  **`NULLIF(current_setting('app.tenant_id', true), '')::uuid`** okur. `SET LOCAL` →
  transaction dışında sızmaz. Havuzdan alınan bağlantıda `SET` (LOCAL'siz) **kullanma**.
  `NULLIF` şart, süs değil: GUC'a bir kez **yazıldıktan** sonra bağlantıda `NULL`'a
  dönmez, `''` kalır (`ROLLBACK`/`RESET`/`DISCARD ALL` üçü de) — çıplak cast o
  bağlantıda `NULL` değil **hata** verir, yani davranış bağlantı geçmişine bağlı olur.
  Ölçüm ve gerekçe: docs/plan/open-questions.md → Q27, ADR 0002.
- **Paralel paketlerle paylaşılan test DB'sinde** REPEATABLE READ test işleminin anlık görüntüsü kilitlerden
  önce alınır: `DELETE` paralel paketlerin sonradan commit ettiği satırları görmez, FK ise güncel satırı okur
  (23503 — API-10, CI'da ölçüldü). Savepoint'te geri alınan temizlik `TRUNCATE` ile yapılır (gereken
  `*_no_truncate` tetikleyicileri savepoint içinde kapatılıp açılır); paylaşılan dev DB'sinde değil.
- **İzolasyon testi ile üretim sorgusu farklı şekiller ister.** Üretim sorguları
  §4.5 gereği açık `tenant_id` filtresi taşımak **zorunda**; RLS izolasyon testi
  ise taşımamalı — filtre varsa 0 satırın sebebi RLS değil `WHERE`'dir ve test RLS
  kapalıyken de yeşil kalır (ölçüldü). İkisi çelişki değil, farklı iş.
- **`audit_log.at` yalnız veritabanının `DEFAULT now()`'ıdır:** `tappa_app`'in INSERT'i sütun listesidir,
  `at` hariç (00053, ADR 0028 API-6). K-25 pasifleştirme bütçesi o sütundan sayılır; `at`'i yazması
  gereken bir test bunu owner bağlantısıyla yapar.
- Manuel satırın (`channel='manual'`) `entered_by`'ı satırın işletmesinin **aktif** bir `admin_users` satırıdır;
  00133'ün tetikleyicisi aksini reddeder — test fikstürleri de bir yazar adlandırır. `employees.admin_user_id` (00129)
  panel girişini aynı kişinin çalışan satırına bağlar; her değişimi DB tetikleyicisi `audit_log`'a yazar.
- Kişinin izin kilidi `pg_advisory_xact_lock(hashtextextended('leave:' || tenant || ':' || employee, 0))`'dır — `'leave:'` ad
  alanı, dokunuşun öneksiz kişi kilidinden ve `'shift-plan:'` kilidinden ayrıdır; ikisini alan yazma önce `'shift-plan:'`,
  sonra `'leave:'` alır. İzin kemerleri: append-only, yaşam döngüsü (TL002), günde tek canlı kayıt (TL001, commit'te; yalnız
  READ COMMITTED'da tutar) ve plan girdisi her rolü bağlar; aktör, öz satır, Q90 (b) ve plan kilidi (TS001, INSERT'te ve
  commit'te) yalnız `tappa_app`'i. Commit anındaki kemerler bağlam satırın işletmesi değilse 42501
  `leave_checked_in_its_own_business` ile reddeder (TL001 RLS'e bağlı her rolde, plan kilidinin commit ikizi `tappa_app`'te;
  RLS'i aşan rol denetlenmez). Kemerler kişinin `employees` satırını commit'e dek `FOR SHARE` tutar: aynı kişinin aktivasyonu
  bekler, dokunuş beklemez.
- Birden çok kişiye yazan bir işlem önce bütün `'shift-plan:'` anahtarlarını, sonra bütün `'leave:'` anahtarlarını alır, her
  biri kişi uuid'inin bayt sırasıyla; replace-day bunun tek kişilik hâlidir, M17-22'nin yazarları (`Decide` dahil) yalnız
  `'leave:'` alır, aynı sırayla — hiçbir yazar `'leave:'` tutarken `'shift-plan:'` beklemez
  (`internal/domain/leave/bulk_lock_db_test.go`). N kişilik yazma 2N advisory kilidi tutar; kilit tablosu paylaşılır
  (`max_locks_per_transaction × (max_connections + max_prepared_transactions)`) ve dolarsa 53200 döner: bu yazma bütünüyle
  düşer, eşzamanlı başka işlemler de düşebilir (M17-15 kart madde 16).
- Zaman: DB'de her şey `timestamptz`, **UTC**. Yerel saate çevirme sadece render
  katmanında. Gece vardiyası bug'larının kaynağı budur.
- Para/saat hesabı `float` ile yapılmaz.
- Bir güvenlik ya da saklama kararının okuduğu zaman sütununu uygulama **yazmaz**; tek yazarı
  tetikleyici ya da varsayılandır (`audit_log.at`, `webhook_deliveries.settled_at` — T130).
- Toplu silmede parti sınırı `WITH … AS MATERIALIZED (… LIMIT n FOR UPDATE SKIP LOCKED) DELETE … USING`
  ile kurulur: `id IN (SELECT … LIMIT n …)` alt sorgu yeniden tarandığında n'yi aşar (T130'da ölçüldü: 105/100).
- Migration geri alınabilir olmalı (`-- +goose Down` dolu).
- Kalıcı bir goose Down/Up döngüsü `tenants` gibi bir tabloda düşürülmüş sütun (`attnum`)
  tüketir (1600 sınırı); mutasyonlar sütun düşürmeden ya da geri alınan işlemde koşulur.
  Bir Down'ı doğrudan koşan test önce `lockForDowns` alır — Down'ın `lock_timeout`'u
  paralel paketlerin yazarlarına takılıp sahte kırmızı verir (OP-15A, 2026-10-20).
- **Eklenti migration'da kurulur** (`scripts/db-init` yalnız boş veri dizininde koşar; var olan bir veritabanına (üretim
  dahil) bir daha ulaşmaz — `deploy.yml` `01-roles.sql`'i üretimin init betiği olarak bağlar); ilki `btree_gist` (00123, Q78
  kullanıcı kararı). Yeni bir eklenti bağımlılık kararıdır (§1) ve `privCatalogAllowed`'a bilinçli satır ister.
- Yeni bir tablo, fonksiyon, dizi, şema, eklenti, rol ya da yetki `internal/db/privcatalog_test.go`'daki
  `privCatalogAllowed` listesine **bilinçli** eklenir (liste katalogdan dökülür — `TAPPA_PRIVCATALOG_DUMP=1` —
  ve satır satır okunur). Redline metni okur; bu test migration'lardan sonraki **etkin** yetkiyi okur (T137).
- Yeni sorgu = `db/queries/*.sql` + `make sqlc`. Handler içine ham SQL yazılmaz.
- **Sıcak bir tabloya** (ör. `employees`) indeks, Down yürüyüşüne giren bir migration'a değil **ayrı bir
  migration dosyasına** konur — o Down tabloya ACCESS EXCLUSIVE alır ve paralel testleri kilitler
  (API-8, 00056); kendi `lock_timeout`'unu taşır, büyük tabloda `CONCURRENTLY` (`deploy/README.md`).
- API sorgularında sayfa/aralık **sınır ifadeleri çıplak parametredir**: `coalesce(@x, …)` gibi bir
  ifade genel planda indeks koşulu olmaktan çıkıp süzgece döner (API-8 ölçümü: 0,8 ms → 90 ms).

## 7. Go kod kuralları

- Hata sarmalama: `fmt.Errorf("checkin: %w", err)`. Sessizce yutma yok; `_ = err` yok.
- Handler'lar `context.Context` taşır ve iptal eder. Global state, `init()` sihri yok.
- Bağımlılıklar açıkça enjekte edilir (struct alanı), paket seviyesi singleton yok.
- Arayüz **tüketici** tarafında tanımlanır, üretici tarafında değil.
- Log: `log/slog`, yapılandırılmış. **Asla loglanmaz:** oturum token'ı, CMAC,
  AES anahtarı, davet kodu, e-posta adresi (ADR 0022 §10), tam GPS koordinatı; çalışan kartının kişisel alanları —
  kimlik kartı numarası, pasaport numarası, doğum tarihi, cinsiyet, uyruk, adres, telefon numaraları, takma ad, tebrik dili
  ve tebrik bayrağı (ADR 0052 K6 — hata mesajı ve `audit_log` `detail`'i dahil; audit satırı değişen alanın yalnız adını
  taşır); iptal gerekçesi (M17-29 — hata mesajı ve `audit_log` `detail`'i dahil: `record.voided` yalnız iptalin kimliğini ve
  `self_decided`'ı, `record.void_refused` yalnız kaydın kimliğini ve kapalı sınıf sözcüğünü — `own_record` | `own_entry` —
  taşır); bir kararın notu (`transaction_reviews.note`; inceleme kuyruğu ve gün modalı, onay ya da ret — M17-30) ve talep kararının
  notu (`punch_claim_decisions.note`) — ikisinde de hata mesajı ve `audit_log` `detail`'i dahil: audit satırı notun kendisini
  değil, yalnız `has_note`'u taşır; izin ret gerekçesi ve kişinin izin tipi (ADR 0052 M17-20 — hata mesajı ve `audit_log` `detail`'i dahil; audit
  `detail`'i yalnız kayıt ve kişi kimliğini, geçişi, kökeni ve gerekiyorsa `self_decided` / `self_reviewed_own_entry` damgasını
  taşır, log yalnız kimliği ve kapalı hata sınıfını; `PgError.Detail` okunmaz ve loglanmaz — CHECK'in DETAIL'i satırı, tipi ve
  gerekçeyi taşır; yıllık hak satırının audit `detail`'i yalnız hakkın ve kişinin kimliğini ve gerekiyorsa `self_decided`'ı taşır
  (gün sayısı yok), İK ayarlarınınki yalnız alan adlarını (değer değil), tatilin tarihini, tohumlamanın yılını ve eklenen sayıyı —
  `hr.leave_type_changed` satırının hedefi düzenlenen tipin kodudur: işletmenin kataloğu, kimsenin izni değil; üç yazarın kapalı
  listesi §3 `internal/domain/leave/`'dedir, M17-26); operatör tarafında okuma bileti,
  TOTP kodu ve sırrı, enrollment token'ı (ADR 0020/0021 — hata mesajı ve audit
  `detail`'i dahil); dış API tarafında API anahtarı ve hash'i, `Authorization` başlığı,
  webhook imza anahtarı (`tt_whsec_` önekli), webhook URL'si (host'u ve yolu dahil) ve
  `*url.Error` metni (Go o metinde URL'yi taşır — ADR 0028 §3, §6; bunlarda da hata mesajı ve
  audit `detail`'i dahil); uygulama ve canlı QR tarafında cihaz imzası, istek nonce'u, canlı QR
  token'ı, ekran eşleşme kodu, ekran oturumu çerezi, canlı QR imza anahtarı ve müdür onayı eşleşme
  kodu (ADR 0045 §3 — hata mesajı ve `audit_log` `detail`'i dahil); OAuth tarafında client secret,
  yetki kodu, erişim ve refresh token'ı ve hash'leri, `code_verifier`, `state`, `Authorization`
  başlığı (Basic ve Bearer), bekleyen istek çerezinin değeri ve `rd` (ADR 0047 §7.4 — hata mesajı
  ve audit `detail`'i dahil).
- Webhook log ve audit satırları yalnız uç nokta/teslim **kimliği**, kapalı **hata sınıfı** ve **durum kodu**
  taşır — uzak sunucunun yanıt metni de saklanmaz (ADR 0028 §6).
- Env anahtarları (`namedKeys()`) **çift çift** birbirinden farklı olmak zorundadır — iki anahtarın
  eşitliği açılışı reddeder (ADR 0028 §3; bütün çiftler, yalnız operatör çiftleri değil).
- Dış girdi handler sınırında doğrulanır; domain katmanı zaten geçerli veri görür.
  İstemcinin taşıdığı zaman damgası ya da sayı (imleç alanları dahil) sorguya gitmeden **anlamlı
  aralığa** sınanır, dışı 400: pgx int64 ↔ `timestamptz` dönüşümünde uçlar sessizce sarar (200 + yanlış
  cevap), Postgres aralığını aşan değer 22008 → 503 olur (API-8, O-1).
- Yorumlar *neden*i anlatır. Kodun ne yaptığını tekrar eden yorum yazma.
- Ortam kapısı `cfg.IsHardened()` (prod ∨ sandbox) sorar; `IsProd` yoktur. Ürün kodunda derleme
  kısıtı yalnız sandbox ayrımının dört dosyasında — yenisi karar ister (`TestProductCode_CarriesNoBuildConstraint`).
- Türkçe karakter kodda yok: identifier, log, hata mesajı, commit → İngilizce.
  Kullanıcıya görünen metinler ve bu repodaki dokümanlar Türkçe/İngilizce olabilir.

## 8. Test kuralları

- `internal/domain/tap` ve `internal/sun` için kapsam hedefi **%90+**. Bunlar ürünün
  doğruluk çekirdeği.
- Tablo bazlı testler (`tests := []struct{name string; …}`), her karar satırı için bir vaka.
- `internal/sun` testleri **bilinen cevap vektörleriyle** çalışır: geçerli imza,
  sayaç tekrarı, sayaç geriye gitmesi, yanlış anahtar, bozuk hex.
- Replay koruması için gerçek eşzamanlılık testi: aynı `(tag, ctr)` ile N goroutine →
  tam olarak **1** başarılı. `-race` ile.
- DB testleri gerçek Postgres'e karşı (testcontainers veya `make up`), sahte değil —
  RLS'i sahte veritabanı test edemez.
- **RLS testi zorunlu:** A tenant'ının bağlantısı B tenant'ının satırını görmemeli.
- Test yardımcısı adlarında biyometri sözcükleri (`fingerprint` …) redline R1'i kırar —
  `trace` gibi bir ad kullan. Çapraz yüzey E2E'leri (operatör → panel / `/v1`) operatör
  paketinin `newLegalE2E`'sinde koşar (geliştirmede `tappa_operator` NOLOGIN).

## 9. Arayüz & marka

Detay ve token'lar: **skill `tappa-brand`** (UI'a dokunmadan önce oku).

Özet: paletin dışına çıkma (`ink #152219`, `porcelain #EDF0EA`, `tappa-green #1F5C41`,
`saffron #D98E2B`, `tomato #BE3D2A`, `paper #FFFDF4`); Space Grotesk (display) +
IBM Plex Mono (veri). İmza motif **mutfak adisyonu (kitchen docket)** — işlem kayıtları
perforeli fiş kartı, APPROVED/FLAGGED/REJECTED hafif eğik kaşe damgası.

**İK etiketlerinin palet istisnası (M17-16 — ADR 0052 K4, kullanıcı kararı Q86, 2026-12-20).** Shifts sayfası altı gün etiketini açık zemin / koyu yazı rozetiyle çizer — Weekly Off `#F1F5F9`/`#1E293B`, Annual `#D1FAE5`/`#065F46`, Unpaid `#FFE4E6`/`#9F1239`, Day Off `#E0F2FE`/`#075985`, Sick `#FFEDD5`/`#9A3412`, Maternity `#FCE7F3`/`#9D174D` — ve ziyaretçi etiketinin yazısı `#B45309`'dur. Work Hours grid'inin dört işaretinin beş değeri de bu istisnadadır (M17-34; Q97, koordinatörün 2026-12-22 cevabı: kullanıcının K4 kararının — 2026-12-09 — uygulaması, kullanıcıya ayrıca sorulmadı): inceleme halkası `#7C3AED`, bekleyen noktanın zemini `#B45309` ve rakamı `#FFFFFF`, tek sayılı rozetin çerçevesi `#B45309`, elsewhere kutusu `#1D4ED8`. Bu on sekiz değer (altı çift, ziyaretçi yazısı ve grid'in beş değeri) paletin dışında sayılı bir istisnadır: `tailwind.config.js`'te `colors`'ın dışındaki `hrLabel` bloğunda durur (hiçbir yardımcı sınıf üretmez), yalnız `input.css`'in rozet, ziyaretçi ve grid işareti kuralları (`wh-ring`, `wh-corner--pending`, `wh-corner--odd`, `wh-elsewhere`) okur, yalnız İK şablonlarında kullanılır (`hrLabelTemplates`: bugün `pages/shifts.templ`, `pages/shiftedit.templ`, `components/leavequick.templ`, `components/leavepending.templ`, `pages/workhours.templ` ve `components/workday.templ`; gün modalı grid'in iki işaretini, `wh-elsewhere` ve `wh-ring`'i, yeni değer okumadan kullanır; yenisi bilinçli eklenir); her çift WCAG AA'yı (≥ 4,5:1) geçer, ziyaretçi etiketi yalnız paper ve zebra (paper üstünde porcelain/50) zeminde durur (`internal/brand/labels_test.go`). Grid'in işaretleri çizildikleri her zeminde AA'yı geçer: yazı 4,5:1, yazı olmayan işaret 3:1 (`TestHRLabels_TheWorkHoursMarksReachAAOnTheirGrounds`); amber yazı olarak yalnız ziyaretçi etiketinde durur. Renk tek başına anlam taşımaz: rozet kelimesini her zaman yazar, elsewhere kutusunda hep mekân adı ya da *"Elsewhere"* yazar, halkanın ekran okuyucu metni *"{n} to review"*'dur, bekleyen işaretinin kelimesi vardır. Çalışılan vardiya, toplamlar, düğmeler, kilit bandı, çalışılan saat çipi ve köşe rozetinin normal tonu paletin içindedir. Başka her renk yine önce sorulur.

**Ekiple paylaşılan dosyada izin tek sözcüktür (Q94 (b), kullanıcı kararı 2026-12-21).** Haftalık plan PDF'inin *"Share with team"* kopyası dört izin etiketini (Annual, Unpaid, Sick, Maternity) tek sözcük *"Leave"* basar; Weekly Off ve Day Off planın dinlenme günüdür, adıyla kalır. Yöneticinin (toplamlı) kopyası ve Shifts ekranı altı etiketin hepsini adıyla basar — yalnız okuyucunun görünümündeki kayıtta (ADR 0052 görünürlük tablosu). Sözcükler `shareLabelWords`'tedir (`internal/handler/shiftspdf.go`); kapalı kümeye eklenen her etiketin paylaşım sözcüğü olmak zorundadır (`TestShiftsPDF_TheShareTableCoversTheClosedSet`). Ekibe giden yeni bir yüzey (paylaşım linki, takvim, e-posta, bildirim) aynı kuralla doğar; izin tipini çalışana gösteren her yüzey önce sorulur.

Çalışan tap ekranı kutsaldır: **tek ekran, tek buton, sıfır öğrenme**. Onay ekranında
buton YOK (talep kartı dışında) — "All done — you can close this page." Bir sonraki işlem zaten yeni fiziksel
dokunuş gerektirir. Bu ekrana özellik eklemek istiyorsan önce sor.
Sayılı istisnalar (kullanıcı §9 kararı, 2026-10-21 — ADR 0032): tek birincil düğme tahmini
yönü söyler (*"Clock in"* / *"Clock out"*; tahmin kapısı kapalıyken eskisi gibi *"Tap"*) ve
altında küçük bir *"Not right? …"* düğmesi vardır (aynı formun ikinci gönderimi, accent'siz);
onay ekranının başlığı *"Clocked in"* / *"Clocked out"*'tur. Onay ekranının tek düğmeli
istisnası **talep kartıdır** (ADR 0032 §C.1, M15-17): kayıt yarısı eksik bir çapa
bıraktıysa docket ile kapanış cümlesi arasında soru, saat alanı ve *"Send to my manager"*
(palet düğmesi, accent yok, betik yok); atlama düğmesi yok (*"You can skip this."*);
kapanış cümlesi kartın altında (`flag`'te yalnız *"You can close this page."*; 2026-11-02'den beri onay ekranı damga, puan, not ve onay cümlesi taşımaz). Başka her
değişiklik yine önce sorulur.

**Tenant markası (M10 white-label — ADR 0023/0024, skill `tappa-brand` → "Tenant slotları").** İşletme sayılı slotları boyar: bir logo (tap ekranı, sonuç ekranı, Account önizlemesi ve aktivasyon ailesinde — sihirbazın üç adımı, "Activation complete", "already set up" — tek şekil: ortalanmış 56 px yuva, altında co-brand satırı yok (kullanıcı §9 kararları, 2026-11-02); aktivasyon ailesinde **yalnız VIES-doğrulanmış** işletmede; panelde 32 px + co-brand) ve tek bir accent. Accent'in ürün yüzeyinde boyadığı CSS slotları iki tanedir: tap düğmesinin zemini (tap ekranı ve aktivasyon sihirbazının 1. ve 2. adımlarının birincil düğmesi) ve panelin 4 px şeridi (editörün renk seçicisi kendi rengini gösterir — ADR 0023 §2); accent WCAG kapısından geçer; accent varken sihirbazın öteki yeşil işaretleri (ilerleme çubuğu, hazırlık adımının 01/02'si) ink olur. **Çalışanın sonuç ekranı kaşe damgası, güven puanı ve kural notu taşımaz** (kullanıcı §9 kararı, 2026-11-02: docket'te mekân, başlık, saat; ardından kapanış cümlesi — `flag` onaydan söz etmez, §4.6 kayıttadır ve kuyruktadır); bunlar panelde aynen durur. Panelin kaşe damgaları, durum→renk eşlemesi, docket, sonuç ekranının renkleri, aktivasyonun problem ve onay ekranları ve bekleme ekranının plaket çizimi değişmez; sonuç ekranında accent yoktur. Bu, "paletin dışına çıkma" ve tap ekranı kuralına kullanıcının §9 kararlarıyla (D-C; K-2a, K-2b, K-2b'nin yerini alan 2026-11-02 kararı; aktivasyon ailesi 2026-10-09 — ADR 0023 WL-13 notu ve 2026-11-02 notları) verilmiş sayılı istisnadır — tap/sonuç/aktivasyon ekranlarındaki başka her değişiklik yine önce sorulur. Marka taklidi kabul edilmiş bir risktir (ADR 0005, risk 9).

**Uygulama ekranları (ADR 0045, M16-13/M16-17).** iOS ve Android personel uygulamasının tap ve sonuç ekranları tarayıcınınkilerin eşidir: aynı sıra, aynı metin (*"page"* → *"the app"*: *"All done — you can close the app."*), aynı tek düğme ve tahmin varken *"Not right? …"*; iki platform tek metin listesini paylaşır (Android `IosCopyTest`). Kişinin adı dokunuş kaydedilmeden önce ekranın en büyük metnidir (paylaşılan telefon riskinin hafifletmesi). Sonuç ekranının ve aktivasyonun *"Activation complete"* ekranının tek düğmesi *"Go to Today"*'dir — personel ana ekranına (Today sekmesi) götürür, kapanış cümlesi aynen kalır; müdür onayı bekleme ekranında, istek açıkken, paneli (`/admin/employees`) sistem tarayıcısında açan *"Are you the manager? Approve it on this phone"* bağlantısı vardır (kullanıcı §9 kararları, 2026-12-11 — Apple 5.6 reddi: inceleyici onayı hiç veremedi, ana ekranlar yalnız uygulamaya geri dönünce açılıyordu). Accent yalnız tap düğmesindedir (bu üçü accent slotu değildir); uygulamada logo henüz yoktur. Tarayıcıda olmayan düğmeler kullanıcının §9 kararlarıdır (2026-11-18): *"Try again"* hiçbir şeyi yeniden göndermez; *"Open in browser"* yalnız plaket URL'si kesin harcanmamışken ve uygulama devam edemediğinde (kurulmamış, oturum kapalı, basıştan **önce** ulaşılamıyor) — basıştan sonra cevap gelmezse yoktur; *"Start again"* / *"Set up this phone"* aktivasyona götürür; iPhone 7–X'te tap düğmesi Core NFC okuma sayfasını açar (Q41 a). Aktivasyon sihirbazındaki uygulama düğmeleri (iOS *"Scan the plaque"*, *Back*) sayılı accent slotu değildir. Plaketin basılı QR'ı (`/t`) ve mekân ekranının canlı QR'ı (`/q`, M16-22) sistem kamerasıyla okunur, Universal Link / App Link ile aynı tap ekranını açar — uygulama içi okuyucu, kamera izni ve yeni metin yoktur. Davet linki (yalnız tam `/activate` ve boş olmayan `?code=` ile; altındaki onay yolları ve sihirbazın kodsuz sayfaları değil — onları iki uygulama da tarayıcıya geri verir) 2026-12-11'den beri Universal Link / App Link'tir: uygulama kurulu ama aktive olmamış telefonda aktivasyon sihirbazını, link "Set up this phone"a yapıştırılmış gibi açar; zaten aktive telefonda linki tarayıcıya verir (eski davranış: web sihirbazı; cihaz ve ekran değişmez) (kullanıcı kararları — Q40'ın ikinci yarısı değişti, ADR 0045 §2.3 notu). Bu ekranlarda başka her değişiklik yine önce sorulur.

**Holding plaketinde marka plaketin tenant'ınındır (M11 — ADR 0027 §10, kullanıcı kararı K-1c).** Bir holding dokunuşunda (KM çalışanı KF plaketinde) tap ekranı **KF'nin** logosunu ve accent'ini, sonuç ekranı **KF'nin** logosunu taşır — oturumun tenant'ınınkini değil; logo yalnız VIES-doğrulanmış saha tenant'ında ve `holding_logo` ile. Slotlar, sayılı istisna ve sonuç ekranında accent olmaması aynen geçerlidir; değişen yalnız markanın **sahibidir**. Aktivasyon ailesi değişmez (aktivasyon yalnız kendi tenant'ının plaketinde — ADR 0026). **Saha ve işveren panelinde holding (API-1c — ADR 0027 §9):** sahanın raporu eş personelin dokunuşlarını **süresiz** listeler (süre işverende). İşverenin panelinde eş mekân satırı (K-39) için gösterilmeyenler: fişte ve onay kuyruğunda güven puanı, IP/GPS işaretleri ve **kanıt anlatan kuralın notu** (sid'e göre kapalı küme: `base:`/`own:` × `ip-or-gps-ok`, `gps-only-allow`, `no-evidence-review`, `qr-requires-ip`, `gps-conflict-review`, ve `sys:cross-tenant-qr-site-ip`) — yerine *"Decided by your rules at a partner venue — evidence is not shown."*; manuel kaydın notu ve kanıt dışı notlar (kayıp plaket, sayaç boşluğu, farklı şube, yön) korunur — kural önceliği üzerinden kalan artık ADR 0027 §13 madde 5 (e). Anomali ekranında eş satırları hiçbir kanıt sayısına girmez; kural dağılımında tek, adsız ve **hep sonda** duran bir kovadır (eş satırları kural sorgusuna girmez). Okuyucuların envanteri `TestEvidenceReaders_EveryOneIsClassified`'tadır; holding'siz işletmenin rapor ve anomali sayfası bayt bayt aynıdır (şablon: `TestHoldinglessPanels_AreByteIdenticalToTheGolden`, handler: `TestHoldinglessViews_AreByteIdenticalToTheGolden`). Verdict kaşesi, `NoteIsTenants` etiketi ve kural önceliği adlandırılmış artıktır (ADR 0027 §13 madde 5).

**Panelin "Group" sekmesi (M11 GRP-1 — ADR 0027 GRP-1 notu, kullanıcı kararı 2026-10-19).** Yalnız **canlı** bir holding üyesine çizilir (owner ve merkez yönetici — kipi `all`; şube kapsamlı yöneticiye çizilmez, kullanıcı kararı 2026-12-09, ADR 0052), **salt-okur**: grup adı, canlı üyelerin adı/şirket kodu/katılma tarihi, son 30 günde bu işletmenin plaketlerindeki grup dokunuşları (Reports'un okuyucusu — neden, GPS, IP, not, e-posta asla) ve kendi personelinin eş mekân kayıt **sayısı**. Ayrılmış üye görünmez; üye olmayana rota "No group" boş durumunu verir. Holding'in yönetimi operatördedir; holding'siz işletmenin panel sayfaları bayt bayt aynıdır.

## 10. Çalışma şekli

- **Ana oturum iş yapmaz, organize eder.** Her görev bir alt ajana (model `opus`)
  yaptırılır; ardından **ayrı** bir üçüncü göz ajanı kabul kriterlerini denetler.
  Bulgu varsa düzelttirilip **yeniden** denetlenir. Onay gelmeden görev `done`
  olmaz ve sonrakine geçilmez. Ayrıntı:
  [docs/plan/README.md → Çalışma modu](docs/plan/README.md).
- **Oturuma [docs/plan/state.md](docs/plan/state.md) ile başla** — sıradaki görev,
  blokeler ve sağlık kontrolü orada. Protokolün tamamı: skill `tappa-next`.
- Görev başlarken ilgili bölümü oku (`docs/handoff.md` ürün, bu dosya kural,
  `docs/plan/m*-*.md` görevin spec'i).
- İş bitince **`docs/plan/state.md`'yi güncelle** (ledger + "ŞU AN" + oturum notu).
  Atlanırsa bir sonraki oturum yanlış yerden başlar.
- Küçük ve odaklı değişiklik; ilgisiz refactor'ü aynı commit'e karıştırma.
- Şema, karar motoru veya güvenlik sınırı değiştiyse **ADR yaz** (`docs/adr/NNNN-*.md`).
- İş bitince `make check` çalıştır. Kırmızıysa iş bitmemiştir.
- **Büyük testler yalnız FAZ SONUNDA** (kullanıcı kuralı, 2026-10-08, 2026-10-09'da
  yinelendi: *"her adımda test yapıp çok zaman kaybetme"*). Tur içinde yalnız değişen
  testler `-run` ile, ve saniyelik kapılar (`gofmt`, build, redline). Tam `-race`,
  `go test ./...`, tüm mutasyon seti ve `make check` bir görevde **bir kez** koşar:
  commit'ten önceki son doğrulamada. Her yapıcı ve denetçi brief'ine bu yazılır.
  CI her push'ta zaten tam koşar.
- Commit: `type(scope): özet` — `feat(tap): reject retired tags`. İngilizce, emir kipi.
- **Küme API'si (`:6443`) internete kapalıdır; erişim yalnız tailnet'ten** (kullanıcı kararı, 2026-10-17). Deploy
  `tailscale/github-action` ile tailnet'e `tag:ci` olarak, Tailscale OAuth client'ıyla (her koşuda tek kullanımlık
  ephemeral anahtar — OPS-2) katılır ve API'ye subnet router üzerinden `https://10.43.0.1:443`
  ile, dar yetkili `github-deployer` kimliğiyle gider (T134). Tailscale operatörünün `*.ts.net` API proxy'si kimliği
  taklit eder — deploy kimliği için **kullanılmaz**. `ci.yml`'in birinci-parti action kuralının tek istisnası bu action'dır
  ve tam commit SHA'sıyla pinlidir.
- **Deploy yalnız bu deponun `main`'ine yapılan push'un yeşil `ci` koşusundan ya da `main` seçilerek elle
  koşturmadan başlar** (T140, 2026-10-19): `deploy.yml` işinin `if:`'i ve checkout'tan önceki ilk kapı adımı aynı
  kuralı ölçer (`workflow_run.event == push`, kaynak depo bu depo, `head_branch == main`; kapı harfe duyarlı).
  Deploy secret'ları **yalnız** GitHub `production` ortamındadır (yalnız `main` dal kuralı) ve **adım düzeyinde**
  okunur — depo düzeyinde deploy secret'ı tutulmaz, iş düzeyi `env:`'de `secrets.*` olmaz. İmajlar private Harbor'dadır
  (`registry.everva.com.tr/tappa`); küme `harbor-pull` ile çeker, derlemenin taban imajı Harbor'ın Docker Hub
  proxy'sinden digest'le gelir (OPS-2). Kimliksiz çekme reddedilmelidir — deploy bunu ölçer.
- **Deploy kullanıcının elle onayını bekler; onayı yalnız kullanıcı tarayıcıda verir** (kullanıcı kararı,
  2026-12-26). `production` ortamında `required_reviewers` kuralı vardır, onaycı kullanıcının GitHub hesabıdır;
  `deploy.yml`'in tek işi (`deploy`) bu ortamda koştuğu için derleme, migration ve rollout dahil hepsi onayı bekler.
  Yereldeki `gh` oturumu **onaycı hesabın kendisidir**: bu yüzden hiçbir oturum, alt ajan ya da betik bir dağıtımı
  onaylamaz (`pending_deployments` API'si, Actions'taki *Approve*) ve yönetici geçişini (*admin bypass*) kullanmaz.
  Kuralın canlı denemesi canlıya istek açarak yapılmaz. Yönetici geçişi **kapalıdır** (`can_admins_bypass=false`,
  kullanıcı kararı 2026-12-26: depo sahibi de onaysız geçemez) — **acil geri dönüş dahil**, `deploy.yml`'den geçen her
  dağıtım kullanıcının tarayıcıdaki onayını bekler. Onay beklerken ne yapılacağı: `deploy/README.md`, *"Dağıtım onayı"*.
- **Yeni bir host'u uygulamaya yönlendiren Ingress, deploy'da rollout beklemesinden SONRA uygulanır** —
  önce uygulanırsa ad, ilk deploy'da o host'u tanımayan eski pod'lara gider (T119, M11 API-13a ölçtü).
- **İş feature dalında yapılır** (kullanıcı kararı, 2026-09-09 — bu, *"doğrudan
  `main`'de çalışılır"* diyen 2026-07-24 kararının **yerini alır**). Gerekçe
  ölçüldü: **`main` üretime deploy eder.** `.github/workflows/deploy.yml`
  `workflow_run … branches: [main]` ile bağlı, yani `main`'e atılan her commit
  CI yeşilse deploy işini başlatır ve kullanıcı onaylayınca **canlıya çıkar** (onay kuralı 2026-12-26'dan beri);
  oysa `ci.yml` `on: push` ile **her dalda** koşar.
  Dal bu yüzden bedava: tam CI doğrulaması verir, deploy riski vermez.
  Kullanıcı istemedikçe **`main`'e birleştirme** — birleştirme bir deploy
  kararıdır, kod kararı değil. Dal push'u serbest, `main` push'u değil.
  (M0 `m0-bootstrap`'ta yapıldı; M1–M8 doğrudan `main`'de; landing yeniden
  tasarımından itibaren yeniden dalda.)
- Emin değilsen sor — özellikle §4 kırmızı çizgilere değen her şeyde.

## 11. Ajanlar & skill'ler

| Ne zaman | Araç |
|---|---|
| Oturum başı/sonu, "sırada ne var", "kaldığımız yerden devam" | skill `tappa-next` |
| Karar kuralı, tenant'a göre değişen davranış, "bunu müşteri ayarlasın" | `internal/policy` — [docs/plan/m3-policy-motoru.md](docs/plan/m3-policy-motoru.md) |
| Güvenlik/kırmızı çizgi denetimi (diff üstünde) | agent `tappa-security-auditor` |
| Yeni tablo/sorgu: migration + RLS + sqlc + test | agent `tappa-db-migrator` |
| Herhangi bir UI/templ/Tailwind işi | skill `tappa-brand` |
| NTAG 424 DNA / SUN / CMAC / ctr | skill `tappa-sun` |
| Demo veri, fixture, "bir günü simüle et" | skill `tappa-seed` |
| iOS / Android personel uygulaması | `mobile/README.md` (Faz B/C'de doğar) + [ADR 0045](docs/adr/0045-istege-bagli-native-uygulama.md) |

## 12. Durum

**Canlı durum tek yerdedir: [docs/plan/state.md](docs/plan/state.md).** Bu dosyaya
durum yazma — çelişirler.

Plan sistemi [docs/plan/](docs/plan/) altında: [roadmap](docs/plan/roadmap.md)
(M0–M9: 83 görev; M10'un görevleri [m10-platform.md](docs/plan/m10-platform.md)'de; sıralama gerekçesi) · `m*-*.md` görev kartları ·
[state.md](docs/plan/state.md) (nerede kaldık) ·
[open-questions.md](docs/plan/open-questions.md) (karara bağlanmamışlar).
Nasıl çalıştığı: [docs/plan/README.md](docs/plan/README.md).

⚠️ [docs/handoff.md](docs/handoff.md) §10 yol haritası **Admin Dashboard'u 1.
sıraya** koyar; bu bilinçli olarak değiştirildi (dashboard M6). Gerekçe:
[roadmap.md](docs/plan/roadmap.md#neden-dashboard-1-değil-6-sırada). Handoff'un
ürün içeriği geçerli, değişen yalnızca sıra.
