# ADR 0048 — Değişiklik taslağı: db1'e erişim yolu, roller, süre ve iz

- **Durum:** **TASLAK — uygulanmadı, kabul edilmedi.** KULLANICI ve ops için yazıldı (2026-12-28). Bu belge hiçbir
  şeyi değiştirmez: ne kümeye, ne db1'e, ne de bir manifeste dokunur. Aşağıda adı geçen eski satırlar da **bu değişiklikte
  düzenlenmedi**; yalnız yerleri ve önerilen düzeltmeleri yazıldı (§5).
- **Kaynak:** yalnız bu deponun metni (manifestler, `deploy/README.md`, betikler, migration'lar, ADR 0048). Kümede,
  db1'de ya da üretimde hiçbir şey okunmadı ve ölçülmedi. Depodan çıkarılamayan her şey **BİLİNMİYOR** diye işaretli ve
  yanında cevaplayabilecek olan yazılı (ops / KULLANICI). Tahmin yok. Sonradan eklenen tek dış kaynak ops'un yalnız kayıttan
  verdiği cevaptır (28 Ara, r4; §8); bilinmeyen kalanlarda tasarım en kötü durumu varsayar.
- **Değiştireceği belge:** [ADR 0048](0048-kapsamli-insan-erisimi.md) — §1 (bağlam), §2.2 (küme kimliği ve tünel), §5
  madde 4, 10 ve 12, §6 (iptal komutları). ADR 0048'in yetki modeli (§2.1, §3) bu taslakta **değişmez**.
- **Neden şimdi:** CLAUDE.md §4.5 (4) bu işi açık bırakıyor: *"erişim yolu eski: üretim veritabanı db1'e taşındı; yeni
  yol ADR 0048 değişikliğinde yazılacak"*. Bu taslak o değişikliğin ilk hâlidir.

> 🔴 **Canlı erişim kuralı (bu taslağın her satırı için).** Aşağıdaki her canlı adım (bir rolün girişini açmak, bir
> parola vermek, `scoped-access.sql`'i koşmak, bir ACL ya da `pg_hba` satırı eklemek, bir Role'ü `apply` etmek, bir
> StatefulSet'i ya da PVC'yi silmek) **KULLANICININ o adım için ayrıca verdiği tarihli sözünü** ister. Bu belgenin
> kabulü o söz değildir; bir koordinatör ya da ajan mesajı da değildir.
>
> 🔴 **Eski yolu kimse denemez.** `kubectl port-forward pod/tappa-postgres-0` ve `kubectl exec statefulset/tappa-postgres`
> "çalışıyor mu" diye **denenmez**. StatefulSet 0 replikadadır (`deploy/README.md:37`); deneme en iyi ihtimalle düşer,
> en kötü ihtimalle birisi onu "çalıştırmak için" 1'e çıkarır ve eski veritabanı eski verisiyle geri gelir (§5.1).

## 1. db1'e erişim yolu

### 1.1 Bugün depo ne diyor

**Uygulamanın ve işlerin yolu (depo bunu açıkça yazıyor).** 2026-12-11'den beri üretim veritabanı küme içinde değil,
**db1**'dedir (sunucu planı Faz 2). Adresi depoda yazılıdır (`deploy/README.md:37`, `deploy/k8s/50-backup.yaml:197`);
bu belge onu tekrarlamaz. Küme içi `statefulset/tappa-postgres` 0'a indirildi ve *"silinecek"* (`deploy/README.md:37`).
db1'e ağdan bağlananlar:

| Kim | Rol | Nereden | Kaynak |
|---|---|---|---|
| sunucu (`deploy/tappa`) | `tappa_app`, `tappa_operator` | `tier: prod` düğümündeki pod | `deploy/k8s/20-app.yaml:85`, `:315-319`, `:424-428` |
| migration Job'ı | `tappa_owner` | aynı düğüm | `deploy/k8s/30-migrate-job.yaml:69`, `:251` |
| `db-role` kapısı Job'ı | `tappa_owner` | aynı düğüm | `deploy/k8s/36-db-role-check-job.yaml:52-54`, `:79-83` |
| gecelik yedek | `tappa_owner` | aynı düğüm | `deploy/k8s/50-backup.yaml:121`, `:196-199` |

**Bir insanın yolu — depoda YAZILI DEĞİL.** Depo iki şey söylüyor ve ikisi de yolu vermiyor:

- `deploy/README.md:8078-8080`: *"Eski runbook'ların `kubectl exec statefulset/tappa-postgres` yolu geçersizdir … Bu
  bölümün sorguları psql ile `tappa_owner` olarak koşulur; bağlantı yolu kullanıcınındır."*
- CLAUDE.md §4.5 (4): yol eski, yenisi bu değişiklikte yazılacak.

ADR 0048'in yazdığı yol (2026-11-17) şuydu: tailnet → küme API'si (`https://10.43.0.1:443`) → `tappa-viewer` token'ı →
`kubectl port-forward pod/tappa-postgres-0 15432:5432` → `localhost:15432` → `tappa_readonly` / `tappa_readwrite`
(`deploy/README.md:3627`, `:3639`; `deploy/k8s/02-viewer-rbac.yaml:94-117`). O pod artık yok. Yani **bugün depoya göre
bir insanın `tappa_readonly` / `tappa_readwrite` ile db1'e ulaştığı tanımlı bir yol yoktur**; `tappa_owner` ile ulaşılan
yol da yazılı değildir. Bu cümle **depo** hakkındadır, canlı hakkında değil: tasarım tersini varsayar (§8, B1, B3, B5–B7) —
iki rol db1'de girişi açık durur, Tappa için yazılı olmayan bir insan yolu vardır ve eski küme içi veritabanına bir tünel
bugün açılabilir.

**ops cevabı, 28 Ara (r4), yalnız kayıttan:** ops db1'e SSH ile, iş başına açılıp kapanan bir tünelle ulaşır; tüneli
kapatmak bir çalışma kuralıdır, teknik bir süre sınırı değildir. Kalan her şey (Tappa'da insanların yolu, canlı `pg_hba`,
iki rolün db1'deki durumu, ops SQL'ini kimin koştuğu) BİLİNMİYOR'dur ve §8'de en kötü durumuyla varsayılır.

### 1.2 Önerilen yol

Üç seçenek. Hepsi ADR 0048'in yetki modelini (§2.1, §3) aynen korur; değişen yalnız **tünel**dir.

| | A — tailnet'ten doğrudan db1 | B — `ns/tappa`'da adlı tek bir aktarıcı pod | C — db1'e SSH tüneli |
|---|---|---|---|
| yol | alıcı → tailnet → db1'in Postgres portu; Tailscale ACL'i yalnız o host:port'a | alıcı → `tappa-viewer` ile `port-forward pod/<aktarıcı>` → aktarıcı → db1 | alıcı → SSH → db1 → yerel port |
| küme kimliği | `tappa-viewer` yalnız görüntüleme + log (port-forward kuralı **kalkar**) | `tappa-viewer` + port-forward, `resourceNames` yeni pod | gerekmez |
| iptal | NOLOGIN + `pg_terminate_backend` + ACL satırının silinmesi | NOLOGIN + `pg_terminate_backend` + token Secret'ı (ADR 0048 §6'nın sırası) | NOLOGIN + SSH anahtarının alınması |
| yeni bileşen | yok (ACL ve `pg_hba` satırı) | yeni pod + imaj (bağımlılık kararı, CLAUDE.md §1) + NetworkPolicy | yok |
| `db-role` kapısı | oturumlar loopback'ten **gelmez**; istisna yeniden yazılır (§1.3) | oturumlar aktarıcının pod adresinden gelir; istisna yeniden yazılır | oturumlar db1'in loopback'inden gelir; bugünkü istisna kendiliğinden tutar |
| ek risk | ACL geniş yazılırsa db1'in başka portları açılır (ADR 0048 §5 madde 9'un eşi) | pod üreten yeni bir nesne; aktarıcı yanlış hedeflenirse başka bir şeye tünel | **işletim sistemi erişimi**: db1'de kabuk, veri dizini, sunucu log'u — ADR 0048'in "yalnız tappa, dar pencere" isteğiyle çelişir |

**Öneri: A**, iki koşulla: (1) ops, tailnet'ten db1'in Postgres portuna yalnız o portu açan bir rota olup olmadığını
söyler (BİLİNMİYOR; ops cevabına göre tailnet rota tanımı db1'in adresini doğrudan açmaz, **ama hedefi db1 olan bir küme
servisi** vardır ve onun üzerinden dolaylı bir yol olabilir — tasarım ulaşılabilir varsayar, §8 B7; bu belge *"db1
tailnet'te değil"* demez); (2) KULLANICI, alıcının ACL grant'ını yalnız `<db1>:<postgres portu>/tcp` ile sınırlar (ADR 0048
§5 madde 9'un dersi: rota tüm alt ağı duyuruyorsa daraltan ACL'dir). Gerekçe: yeni pod ve imaj yok; `tappa-viewer`
daha da daralır (port-forward fiili kalkar, Role'de hiçbir tünel kalmaz); iptalin gerçek kolu zaten veritabanı tarafıdır
(ADR 0048 §6 adım 1–2 — token silmek kurulmuş tüneli kesmiyordu). A'nın ön koşulları tutmazsa **B**; C önerilmez.

A'da `db.env` (`deploy/README.md:3626-3631`) `PGHOST=localhost`, `PGPORT=15432` yerine db1'in adını ve portunu taşır;
değer depoya yazılmaz, teslim dosyasında kalır (ADR 0048 §2.2'nin kalıbı).

### 1.3 Ops SQL'inin (ve `scoped-access.sql`'in) yolu

`deploy/db/scoped-access.sql:5-8` ve `deploy/README.md:3446-3452`, `:3587-3592`, `:3604-3610`, `:3663-3671` hâlâ
`kubectl exec -i statefulset/tappa-postgres -- … psql -U tappa_owner` der. Öneri: bu komutlar yola bağımsız hâle gelir —
girdi aynı kalır (`01-roles.sql`'in SCOPED ACCESS ROLES bloğu + `scoped-access.sql`, tek `psql -X -q -v ON_ERROR_STOP=1 -1
-f -`), bağlantı `tappa_owner` olarak ops'un db1 yolundan (`deploy/README.md:8078-8080`'in cümlesi). Parola argüman olmaz
(`36-db-role-check-job.yaml:84-92`'nin kuralı). ops cevabına göre o yol SSH ile, iş başına açılıp kapanan bir tüneldir
(yalnız kayıttan); ops SQL'ini bugün kimin koştuğu BİLİNMİYOR'dur ve tasarım birinin `tappa_owner` (süper kullanıcı) olarak
koştuğunu varsayar (§8 B4, B14).

### 1.4 `db-role` kapısının istisnası

`deploy/k8s/36-db-role-check-job.yaml:164` iki insan rolünü **yalnız loopback'ten** (`127.0.0.1`, `::1`) kabul eder.
Gerekçesi tünelin veritabanı pod'unun içinde bitmesiydi (`scripts/verify-deployment.sh:472-482`). db1'de loopback
"db1'in kendisinde açılmış oturum" demektir. Seçeneğe göre:

- **A / B:** insan oturumu loopback'ten gelmez → açık bir insan oturumu varken deploy'un kapısı **düşer** (kapalı yön,
  gürültülü). İki çıkış: (i) istisnayı ops'un verdiği adlı kaynak aralığına daraltmak; (ii) istisnayı kaldırıp kuralı
  *"deploy'dan önce insan oturumu kapatılır"* yapmak. **Öneri: (ii)** — daha dar, yeni bir adres sabiti istemez;
  bedeli bir deploy'un yeniden koşturulmasıdır.
- **C:** istisna olduğu gibi tutar.

## 2. Roller

### 2.1 Tablo

Satır numaraları bu dalın ağacına göredir. "db1'de" sütunu depodan okunamaz.

| Rol | Nitelik (depoya göre) | Kim verir | Kim kullanır | Kaynak | db1'de |
|---|---|---|---|---|---|
| `tappa_owner` | **SUPERUSER** — eski StatefulSet'te initdb'nin bootstrap kullanıcısı (`POSTGRES_USER`); tablo sahibi | initdb (eski pod) | migration Job'ı, `db-role` Job'ı, gecelik yedek, ops SQL'i, `cmd/opadmin`, `cmd/rotatekek` | `deploy/k8s/10-postgres.yaml:121-122`; `scripts/db-init/01-roles.sql:13-15`; `deploy/k8s/30-migrate-job.yaml:251`; `deploy/k8s/50-backup.yaml:198-199` | **BİLİNMİYOR** (ops); varsayım: SUPERUSER, rolleri kimin yarattığı bilinmez (§8 B4) |
| `tappa_app` | NOLOGIN NOBYPASSRLS NOSUPERUSER NOCREATEDB NOCREATEROLE; girişi ayrı betik açar | `01-roles.sql`; giriş: `deploy/k8s/postgres-init/02-app-password.sh` (eski pod, ilk açılış) | sunucu (`DATABASE_URL`) | `scripts/db-init/01-roles.sql:67`; `deploy/k8s/20-app.yaml:315-319` | **BİLİNMİYOR** (ops): girişi kim, nasıl açtı |
| `tappa_resolver` | NOLOGIN **BYPASSRLS** NOSUPERUSER | `01-roles.sql` | kimse bağlanmaz; `resolve_*` fonksiyonlarının sahibi | `scripts/db-init/01-roles.sql:72` | BİLİNMİYOR (ops) |
| `tappa_operator` | NOLOGIN NOSUPERUSER **NOBYPASSRLS** (`ALTER` her koşuda indirger, LOGIN'e dokunmaz) | `01-roles.sql`; giriş: operatör, `\password` | sunucunun operatör havuzu (`TAPPA_OPERATOR_DATABASE_URL`) | `scripts/db-init/01-roles.sql:111`, `:118`; `deploy/README.md:4505`; `deploy/k8s/20-app.yaml:424-428` | BİLİNMİYOR (ops) |
| `tappa_opdefiner` | NOLOGIN **BYPASSRLS** NOSUPERUSER | `01-roles.sql` | kimse bağlanmaz; `op_*` sahibi | `scripts/db-init/01-roles.sql:114`, `:119` | BİLİNMİYOR (ops) |
| `tappa_holdingdefiner` | NOLOGIN **BYPASSRLS** NOSUPERUSER | `01-roles.sql` | kimse bağlanmaz; `holding_*` ve holding tetikleyicileri | `scripts/db-init/01-roles.sql:150`, `:154` | BİLİNMİYOR (ops) |
| `tappa_feedwriter` | NOLOGIN **NOBYPASSRLS** NOSUPERUSER | `01-roles.sql` | kimse bağlanmaz; `punch_feed` tetikleyicisi | `scripts/db-init/01-roles.sql:182`, `:186` | BİLİNMİYOR (ops) |
| `tappa_identitydefiner` | NOLOGIN **BYPASSRLS** NOSUPERUSER | `01-roles.sql` | kimse bağlanmaz; `identity_*` | `scripts/db-init/01-roles.sql:219`, `:223` | BİLİNMİYOR (ops) |
| `tappa_readonly` | NOLOGIN (doğuşta) NOSUPERUSER **BYPASSRLS** NOCREATEDB NOCREATEROLE NOREPLICATION; `default_transaction_read_only = on` | rol: `01-roles.sql`; yetki: `deploy/db/scoped-access.sql`; giriş: operatör, `\password` | bir insan | `scripts/db-init/01-roles.sql:263`, `:270`, `:272`; `deploy/db/scoped-access.sql:297-298`, `:499-506`; `deploy/README.md:3587` | **BİLİNMİYOR** (ops); varsayım: var, LOGIN açık (§8 B3) |
| `tappa_readwrite` | aynı, READ ONLY olmadan | aynı | bir insan | `scripts/db-init/01-roles.sql:266`, `:271`; `deploy/db/scoped-access.sql:326`, `:347`, `:373` | **BİLİNMİYOR** (ops); varsayım: var, LOGIN açık (§8 B3) |

Notlar:

- **Migration'lar rol yaratmaz ve rol niteliği değiştirmez.** `db/migrations/*.sql`'de `CREATE ROLE` / `ALTER ROLE`
  ifadesi yok; adın geçtiği her yer bir hata metnidir (ör. `00147_void_a_record.sql:58` — `ALTER ROLE … SET` ile kalıcı
  aktör işaretini reddeden kontrol).
- **BYPASSRLS** olanlar: `tappa_resolver`, `tappa_opdefiner`, `tappa_holdingdefiner`, `tappa_identitydefiner`,
  `tappa_readonly`, `tappa_readwrite`. **SUPERUSER**: yalnız `tappa_owner` (depoya göre, eski pod'da). **NOBYPASSRLS**
  (açıkça): `tappa_app`, `tappa_operator`, `tappa_feedwriter`.
- **Geliştirme:** `scripts/db-init/02-dev-only-password.sh:39-40` `tappa_app` ve `tappa_operator`'a sabit dev parolasıyla
  giriş açar ve üretimde açılışta reddeder; `03-dev-production-default-acl.sql` yalnız taze dev/CI hacmindedir. İki insan
  rolü geliştirmede NOLOGIN, parolasız ve tablo yetkisizdir (ADR 0048 §2.1).

### 2.2 Küme kimlikleri (insan erişimine değenler)

| Kimlik | Ne verir | Kim uygular | Kaynak |
|---|---|---|---|
| `tappa-viewer` (SA + Role + RoleBinding, `ns/tappa`) | get/list/watch, `pods/log`, `pods/portforward` yalnız `tappa-postgres-0` | operatör, cluster-admin ile | `deploy/k8s/02-viewer-rbac.yaml:61-117` |
| `tappa-viewer-token` (Secret) | iptal edilebilir token | operatör | `deploy/k8s/viewer/tappa-viewer-token.yaml` |
| `github-deployer` | deploy; `pods/exec` 2026-12-11'de kalktı | operatör, bir kez | `deploy/k8s/01-rbac.yaml:177-191` |
| `tappa-db-access` (Secret) | iki insan rolünün parolası; `tappa-viewer` okuyamaz | operatör | `deploy/README.md:3562-3576` |

**BİLİNMİYOR (ops):** `02-viewer-rbac.yaml` ve token Secret'ı kümede hâlâ uygulanmış mı. Varsayım: ikisi de uygulanmış
durur (§8 B5, B6).

## 3. Süre sınırı ve iz

### 3.1 Süre

Depoda **yükseltilmiş erişim için süre sınırı yoktur**:

- İki rolde `VALID UNTIL` yok (depoda hiçbir yerde yok); giriş açıldığında NOLOGIN'e dönene kadar açık kalır.
- `tappa-viewer-token` bilerek süresiz bir `service-account-token` Secret'ıdır; TokenRequest token'ı geri alınamadığı için
  seçilmedi (ADR 0048 §2.2; `tappa-viewer-token.yaml:5-15`).
- Oturum süresi, boşta kalma zaman aşımı (`idle_session_timeout`, `statement_timeout`) iki rol için ayarlanmamış.

**Öneri (KULLANICI kararı):** erişim "ver → kullan → kapat" olur — giriş istek başına açılır, işi bitince §6'nın
adımlarıyla kapanır; ek olarak `ALTER ROLE … VALID UNTIL '<tarih>'` parola süresini sınırlar (yeni bir yetki değildir,
yalnız girişin bitişidir). Ayrıca `idle_session_timeout` iki rolde rol düzeyinde konabilir. İkisi de canlı değişikliktir
ve ayrı söz ister. db1'deki PostgreSQL sürümü ops cevabına göre **17**'dir (yalnız kayıttan: akış replikasının kaydı ve
kurulum betiği), yani öneri durur; rol düzeyinde kabulü yine uygulama anında görülür (ADR 0048 §5 madde 12'de
`log_connections` rol düzeyinde reddedilmişti — aynı türden bir sürpriz olabilir).

### 3.2 Her kullanımı ne kaydeder

| Kayıt | İnsan rolünün oturumunu kaydeder mi | Kaynak / durum |
|---|---|---|
| `operator_audit_log` | **Hayır.** Yalnız `op_*` çağrılarını yazar; iki rol hiçbir SECURITY DEFINER'ı çalıştıramaz (`scoped-access.sql`'in son koşulu 6). | `deploy/db/scoped-access.sql:623-634` |
| `audit_log` | **Hayır.** Uygulamanın Go yolları yazar; `tappa_readwrite`'ın doğrudan yazması bir satır bırakmaz (tablo tetikleyicileri şekli denetler, iz yazmaz). | ADR 0048 §5 madde 12 |
| Postgres bağlantı log'u | Eski pod'da **hayır** (ölçüldü: PG17 rol düzeyinde `log_connections`'ı reddetti). db1'de sunucu genelinde **açık** (ops cevabı, yalnız kayıttan: bir günlük bağlantı dökümü bu kayıttan çıkarılmış); satırın rolü adlandırdığına güvenilmez (B9, önek). | ADR 0048 §5 madde 12; §8 B9 |
| Postgres hata log'u | Eski pod'da yalnız **reddedilen** ifadeler, `log_min_error_statement = error` ile; satır rol adını taşımıyordu (`log_line_prefix`). db1'de ayrıca **1 saniyeden uzun süren sorgular metniyle** yazılıyordu (ops cevabı, kayıttan) — hata olmasa da elle yazılmış bir psql sorgusunun metni log'a düşebilir; önek BİLİNMİYOR, varsayım: rolü yazmaz. | ADR 0048 §5 madde 10, 12; §8 B9 |
| Log'un toplanması | Eski pod'un log'u SigNoz'a gidiyordu (`/var/log/pods`). db1'in log'u **db1'in kendi diskindedir** (ops cevabı, kayıttan); eski log'lar döndürülmüyordu (kayda göre 7,9 GB). Toplanıyor mu, kim okuyor: BİLİNMİYOR; varsayım: toplanmaz, okuyucusu geniştir. | ADR 0048 §5 madde 12; §8 B9 |
| `pg_stat_activity` | Anlık (`usename`, `client_addr`, `backend_start`); saklanmaz. | ADR 0048 §5 madde 12 |
| Kubernetes audit log'u | Depoda audit politikası yok; API sunucusunun port-forward / log isteklerini kaydedip kaydetmediği **BİLİNMİYOR** (ops); varsayım: **kapalı**, port-forward iz bırakmaz. Seçenek A'da veritabanı oturumu API sunucusundan hiç geçmez. | §8 B10 |
| Tailscale log'u | Seçenek A'da bağlantının tek ağ kaydı olabilir; açık mı, saklama süresi: **BİLİNMİYOR** (ops); varsayım: yoktur. | §8 B11 |
| Kimin elinde | ADR 0048'in kendisi ve teslimin kaydı; başka kayıt yok. | ADR 0048 §5 madde 3, `deploy/README.md:3690-3692` |

**Sonuç:** bugün ve seçenek A/B'de, `tappa_readwrite`'ın yazdığı bir satır uygulamanınkinden ayırt edilemez. Bir oturumun
açılışı db1'in kendi diskindeki bağlantı log'una düşer (ops cevabı, kayıttan), ama o kayda iz olarak güvenilmez: kimin
okuduğu, ne kadar saklandığı ve satırın rolü adlandırıp adlandırmadığı BİLİNMİYOR'dur (B9). Aynı log, 1 saniyeyi aşan
elle yazılmış sorgunun metnini taşıyabildiği için bir iz değil, bir **kişisel veri açığıdır** (B9). Bunu değiştirmek (sunucu geneli bağlantı log'u, `pgaudit`) ayrı bir
karardır ve §7'nin log kuralına (e-posta, kişisel alanlar asla loglanmaz) dokunur — ADR 0048 §5 madde 12'nin gerekçesi
aynen geçerli.

## 4. Bilinen boşluklar

### 4.1 Q13 migration'larından sonra iki sütun ops'a açık doğar

`ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner … GRANT SELECT ON TABLES TO tappa_readonly, tappa_readwrite`
(`deploy/db/scoped-access.sql:499-500`) yeni tabloya **oluşturulduğu anda** tablo düzeyi SELECT verir. İki migration
sütunu kendisi geri almaz (`00147_void_a_record.sql` ve `00185_create_business_deletion_requests.sql`'de iki rolün adı
geçmez). Geri alan tek yer betiğin kendisidir (`deploy/db/scoped-access.sql:95-106`, `:441-465`). Dolayısıyla migration
üretimde koştuktan sonra, betik yeniden koşana dek:

- `transaction_voids.reason` (00147): serbest metin iptal gerekçesi iki role **okunur**;
- `business_deletion_requests.confirm_to` (00185): düz e-posta adresi iki role **okunur**;
- `business_deletion_requests.completed_at`'in UPDATE'i `tappa_readwrite`'a **yalnız betik koşarsa kopyalanır** — koşmadıkça
  yeni tabloda yazma yoktur (kapalı yön); betik koşarsa aynı koşuda geri alınır (`:463-465`, son koşul 12).

Betiğin bu koşusu canlı bir yetki daraltmasıdır ve **KULLANICI onu erteledi** (`docs/legal/q13-gate-draft.md:32`, G14;
`docs/legal/data-inventory-draft.md:36-39`). Ertelendiği sürece boşluk **adlandırılmış bir bedeldir**. Öneri: Q13
migration'larını üretime götüren deploy'un aynı gününde, deploy'dan hemen sonra betik koşar — o koşu KULLANICIYA ayrı
bir satır olarak sorulur (`deploy/README.md`, *"M17'nin kişisel tabloları ve kapsam sınırı"*). Daha kapalı bir seçenek:
00147 ve 00185'in arkasından gelen **yeni** bir migration iki sütunu iki rolden açıkça geri alır (rol yoksa atlayarak);
bu, ADR 0048 §2.1'in *"migration değil"* ilkesiyle çelişmez çünkü yalnız **daraltır** — ama R5b'nin ve
`privCatalogAllowed`'ın okuması gerekir. Hangisi: soru 4.

### 4.2 `tappa_readwrite` adressiz bir silme talebi yazabilir

`tappa_app`'ın INSERT'i `(id, tenant_id, requested_by, requested_at, confirm_to)`'dur
(`00185_create_business_deletion_requests.sql:259`). Betik bunu kopyalar ve `confirm_to`'yu çıkarır
(`deploy/db/scoped-access.sql:457`), yani `tappa_readwrite`'ta `INSERT (id, tenant_id, requested_by, requested_at)` kalır.
`confirm_to` boş bırakılabilir (`00185:136`, NOT NULL değil; şekil CHECK'i `NULL`'a izin verir, `:151-152`). Sonuç: BYPASSRLS
ile **herhangi bir işletme için**, o işletmenin bir `admin_users` satırını `requested_by` göstererek (FK, `:140-141`)
**adressiz** bir açık silme talebi yazılabilir. Bu bir hata değil, ADR 0048 §3'ün kopya tasarımının doğal sonucudur
(*"`tappa_app`'ın yazabildiği her şey, RLS'siz"*), ama bedelleri sayılı olmalı:

- uygulamanın talep yolunun yazdığı `audit_log` satırı yazılmaz (doğrudan INSERT, ADR 0048 §5 madde 12);
- tek açık talep indeksi (`00185:158`) işletmenin sahibinin gerçek talebini 23505 ile engeller;
- onay e-postası gidecek bir adres yoktur;
- talebin onayı yine operatörün `op_*` yolundan geçer ve `operator_audit_log`'a yazılır — yani silme kendiliğinden
  ilerlemez. Operatör ekranı adressiz talebi bugün **ayırt etmez** (kod okuması, ölçülmedi — §8 B12).

Seçenekler: (a) olduğu gibi bırak, ADR 0048 §5'e sayılı sınır olarak yaz; (b) betikte `business_deletion_requests`'in
INSERT'ini `tappa_readwrite`'tan tümüyle geri al (`completed_at` UPDATE'i gibi adlı bir istisna; yeni bir son koşul).
**Öneri: (b)** — bir insanın silme talebi açması için bir neden depoda yazılı değil, ve kapalı yön ucuzdur. Karar: soru 5.

## 5. Eski yerler (bu değişiklikte düzenlenmedi)

Görevdeki satır numaraları eski bir ağaçtandı; aşağıdakiler bu dalın güncel numaralarıdır.

1. **`deploy/k8s/10-postgres.yaml:59`** — `replicas: 1`. Canlı StatefulSet 0'dadır ve dosya hiçbir deploy yolunda değildir
   (`deploy/README.md:37`, `:110`). Eski olan: dosya canlıdan farklı bir durumu ilan ediyor; elle `apply` eski veritabanını
   geri getirir. 🔴 Ek risk: eski PVC hâlâ duruyorsa (BİLİNMİYOR, ops; tasarım **duruyor ve veri taşıyor** varsayar, §8 B5) o veritabanı 2026-12-11'e kadarki kişisel veriyi
   ve 2026-11-17'de girişi açılmış iki insan rolünü taşır; madde 2'deki port-forward kuralıyla birlikte, ölçeklenen bir
   pod `tappa-viewer`'a eski veriye bir tünel verir. **Düzeltme:** ops StatefulSet'i ve PVC'yi sildikten sonra dosya
   ağaçtan kalkar (yedeği alınmış ve doğrulanmış olarak; README'nin *"silinecek"* cümlesi). O zamana dek `replicas: 0`
   ve başlığa *"tarihsel; uygulama"* notu. Silme canlıdır, KULLANICI sözü ister (soru 2).
2. **`deploy/k8s/02-viewer-rbac.yaml:12-13`** (*"port-forward to ONE pod: tappa-postgres-0"*), **`:94-96`** (tünel
   komutu), **`:109-117`** (`resourceNames: ["tappa-postgres-0"]`). Eski olan: hedef pod yok. Pod 0 replikadayken
   tünel açılmaz, ama tasarım StatefulSet'in, verili PVC'nin, bu kuralın ve token Secret'ının durduğunu varsayar (§8 B5,
   B6): pod ölçeklenirse 2026-12-11 öncesi veriye bir tünel bugün açılabilir. Bu bir **açık yol** sayılır, kural
   **kalmamalı**. **Düzeltme:** seçenek A'da
   `pods/portforward` kuralı ve yorumları tümüyle kalkar; B'de `resourceNames` aktarıcı pod'un adına döner. Role'ün
   yeniden `apply`'ı cluster-admin ile operatörün işidir ve KULLANICI sözü ister.
3. **`deploy/db/scoped-access.sql:5-8`** (koşu komutu: `kubectl … exec -i statefulset/tappa-postgres … psql -U
   tappa_owner`) ve **`:19-22`** (*"tappa-postgres-0, AGE 93d"* — init betiğine karşı gerekçenin ölçümü eski pod'a ait).
   **Düzeltme:** komut §1.3'teki yola bağımsız biçime döner; `:19-22`'nin gerekçesi doğru kalır (dolu bir veri dizinine
   init betiği ulaşmaz) ama ölçüm *"2026-11-17, eski küme içi pod"* diye tarihlenir ve db1 için yeniden ölçülmediği yazılır.
4. **`deploy/README.md`**:
   - **`:31`** (tablo satırı: *"port-forward yalnız `tappa-postgres-0`"*) → seçeneğe göre yeniden yazılır;
   - **`:3392`** (bölüm girişi: *"`tappa-postgres-0`'a port-forward, ve o tünelden iki veritabanı rolü"*) → yeni yol;
   - **`:3627`** ve **`:3639`** (`db.env`'in yorumu ve kullanım komutu: `port-forward pod/tappa-postgres-0 15432:5432`) →
     seçenek A'da tünel komutu kalkar, `db.env` db1'in adını ve portunu taşır;
   - aynı bölümde ayrıca **`:3446-3452`**, **`:3587-3592`**, **`:3604-3610`**, **`:3663-3671`** (`kubectl exec
     statefulset/tappa-postgres`) → §1.3'ün biçimi;
   - **`:3687-3688`** (B YOLU, taze küme) — db1'de geri yükleme yolu bu taslağın kapsamı dışında; yazılı bir yöntem
     bilinmiyor (ops cevabı: db1 pgBackRest ile yedekleniyor, yerel ve S3; §8 B13).
5. **`scripts/verify-deployment.sh:472-482`** (gerekçe paragrafı). Eski olan iki cümle: *"A port-forward ends inside the
   database pod's own network namespace, so the server sees those sessions from LOOPBACK"* (pod yok) ve *"The server pod
   reaches the database over the pod network (10.42.0.0/16)"* (sunucu artık db1'e düğüm ağından ulaşır). **Düzeltme:**
   paragraf §1.4'ün kararına göre yeniden yazılır; istisnanın kendisi `deploy/k8s/36-db-role-check-job.yaml:164`'tedir
   ve aynı değişiklikte döner (`cmd/tappa/dbrolecheck_test.go` iki dosyayı birbirine bağlar).
6. **Görevin listesinde olmayan, aynı türden:** CLAUDE.md §4.5 (4) (*"yalnız `tappa-viewer` kimliğinin `tappa-postgres-0`'a
   port-forward'u üzerinden ulaşılır"*); ADR 0048 §1, §2.2, §5 madde 4 (`localhost:15432`), madde 10 (*"Viewer Postgres
   pod'unun log'unu okur"* — db1'de pod log'u yok; yeni okuyucu BİLİNMİYOR), madde 12 (SigNoz'un pod log'u toplaması) ve
   §6'nın komutları. CLAUDE.md değişikliği KULLANICI onayı ister (§4.5 metni).

## 6. İptal — yeni yolda

ADR 0048 §6'nın sırası değişmez, araç değişir: (1) `ALTER ROLE tappa_readonly NOLOGIN; ALTER ROLE tappa_readwrite
NOLOGIN;` (2) `pg_terminate_backend(pid, 5000)` + `still_connected = 0` okuması — ikisi `tappa_owner` olarak ops'un db1
yolundan (§1.3); (3) seçenek A'da alıcının ACL satırı silinir (KULLANICI), B'de token Secret'ı silinir. Rolleri DROP
etmek yine önerilmez (ADR 0048 §2.1). **BİLİNMİYOR (ops):** Tailscale ACL değişikliğinin mevcut bir bağlantıyı
kesip kesmediği — ölçülmeden *"anında kapanır"* yazılmaz (ADR 0048'in token dersi). Varsayım: kesmez; kesen adım (1)–(2)'dir
(§8 B11).

## 7. Açık sorular

Her biri: kime, soru, öneri. ops'un 28 Aralık cevabından sonra 1, 2, 3, 7 ve 8'in kayıttan bilinen kısmı ve her
bilinmeyenin en kötü durum varsayımı §8'dedir; tasarım o varsayımlarla yürür, cevap için canlı okuma istemez.

1. **(ops)** Bugün db1'e bir insan nasıl ulaşıyor, ve `tappa_readonly` / `tappa_readwrite` db1'de var mı, girişleri açık
   mı? — **Öneri:** cevap gelene dek iki rolün girişi kapalı sayılır ve hiçbir yol denenmez; açıksa §6'nın (1)–(2)'si
   KULLANICI sözüyle koşulur.
2. **(ops → KULLANICI)** Eski `statefulset/tappa-postgres` ve PVC'si kümede duruyor mu? — **Öneri:** doğrulanmış son
   yedekten sonra ikisi silinir, `10-postgres.yaml` ağaçtan kalkar, aynı değişiklikte `02-viewer-rbac.yaml`'ın
   port-forward kuralı kalkar (§5 madde 1–2). Silme KULLANICI sözü ister.
3. **(ops, sonra KULLANICI)** Yol hangisi: A, B ya da C? — **Öneri: A** (§1.2), ops tailnet'ten db1'in yalnız Postgres
   portuna bir rota olduğunu ve `pg_hba`'nın iki rolü yalnız o kaynaktan kabul edebileceğini söylerse; değilse B.
4. **(KULLANICI)** Q13'ün iki sütunu (§4.1): betik deploy günü mü koşar, yoksa daraltan bir migration mı gelir? —
   **Öneri:** betik, Q13 migration'larını götüren deploy'dan hemen sonra, aynı gün; o koşu ayrı satır olarak sorulur.
   Erteleme sürecekse daraltan migration, çünkü boşluğu deploy anında kapatır.
5. **(KULLANICI)** `tappa_readwrite`'ın adressiz silme talebi (§4.2): bırak mı, geri al mı? — **Öneri:** geri al (b).
6. **(KULLANICI)** Süre sınırı (§3.1): giriş istek başına mı açılsın, `VALID UNTIL` ve `idle_session_timeout` konsun mu? —
   **Öneri:** evet, ikisi de; değerler KULLANICININ, sürüm uyumu ops'un ölçümüyle.
7. **(ops)** db1'in Postgres log'u nereye yazılıyor, toplanıyor mu, kim okuyabiliyor, `log_line_prefix` ve
   `log_min_error_statement` ne? — **Öneri:** cevap gelmeden psql'de literal kişisel veri yazma kuralı (ADR 0048 §5 madde
   10) aynen geçerli; log toplanıyorsa ADR 0048 §5 madde 12'nin SigNoz cümlesi db1'e göre yeniden yazılır.
8. **(ops)** Kubernetes API sunucusunun audit log'u açık mı? — **Öneri:** seçenek A'da veritabanı oturumu için önemsizdir;
   B seçilirse port-forward isteklerinin kaydı olarak sorulur.
9. **(KULLANICI)** `db-role` kapısının istisnası (§1.4): adlı kaynak aralığı mı, istisnasız kural mı? — **Öneri:**
   istisnasız (*"deploy'dan önce insan oturumu kapatılır"*).
10. **(KULLANICI)** CLAUDE.md §4.5 (4)'ün yol cümlesi bu kararlardan sonra yeniden yazılsın mı? — **Öneri:** evet, ADR
    0048'in değişikliğiyle aynı commit'te; o metin KULLANICI onayı ister.

## 8. BİLİNMİYOR listesi (tek yerde) — ops cevabı ve en kötü durum

**Kaynak:** ops cevabı, 28 Ara (r4), yalnız kayıttan. ops kümeye ve db1'e bakmadı, hiçbir şey denemedi; kayıtların tarihi
satırdadır ve bugünkü hâli göstermez. **Kural** (koordinatör, KULLANICI adına, 2026-12-28): BİLİNMİYOR kalan her satırda
tasarım **en kötü durumu varsayar**; canlı bir okuma istemez. Son sütun varsayımın tasarıma tek satırlık sonucudur; yeni
bir kural eklemez, bu taslağın önerilerini adlar. "ops #" ops'un soru kâğıdındaki numaradır.

| # | ops # | Bilinmeyen | ops cevabı (kayıttan) | Varsayım | Tasarıma sonucu |
|---|---|---|---|---|---|
| B1 | 5 | Bir insanın bugün db1'e ulaştığı yol | ops SSH ile girer, iş başına açılıp kapanan tünel; kapatmak çalışma kuralı, teknik sınır değil. Tappa'ya özel yol, kişi ya da grup yazılı değil | Tappa için bir insan yolu **vardır** | Değişiklik *"bugün yol yok"*a dayanmaz (§1.1); iptal yoldan bağımsız veritabanı tarafıdır (§6 (1)–(2)). |
| B2 | 3 | db1'in `pg_hba`'sı | İlk kurulumda rol ya da veritabanına göre daraltma yoktu; TLS'i zorunlu kılan kural yok; daraltma önerilmiş, uygulanmamıştı; canlı kural betikten farklı olabilir (8f) | Daraltma yok, TLS yok, elle eklenmiş daha geniş bir kural olabilir | A'nın `pg_hba` satırı tek kural sayılmaz; ön koşulu (§1.2 (1), soru 3) bugün sağlanmış sayılmaz, TLS'siz bağlantı adlandırılmış bedeldir. |
| B3 | 2 | `tappa_readonly` / `tappa_readwrite` db1'de var mı, LOGIN mi | İki ad 7–8 Aralık'taki üretim yedeğinde geçiyordu; db1'e gelip gelmedikleri yazılı değil | İkisi de **var, LOGIN açık** | §6'nın (1)–(2)'si bir olasılık değil bugünkü ilk adımdır (soru 1'in önerisi); §2.1'in "db1'de" sütunu bu varsayımı yazar. |
| B4 | 4 | `tappa_owner` süper kullanıcı mı, rolleri kim yarattı | Rolleri ops'un açtığına dair kayıt yok. 8 Aralık kaydı: yeni tablolarda `tappa_app` kendiliğinden değiştirme ve silme yetkisi alıyordu; düzeltildi mi yazılı değil; iki insan rolü için yazılı değil | `tappa_owner` **SUPERUSER**; yaratan bilinmez; aynı varsayılan iki insan rolüne de uygulanır | §4.1'in boşluğu yalnız okuma değil, yeni tablolarda **yazma** da sayılır; değişiklik varsayılan yetkinin yalnız SELECT olduğuna güvenmez (soru 4'ün iki seçeneği aynen). |
| B5 | 1a, 1b | Eski StatefulSet ve PVC kümede duruyor mu | BİLİNMİYOR | İkisi de durur, PVC'de veri vardır | 2026-12-11 öncesi veriye tünel bugün açılabilir: açık yol; §5 madde 1'in silmesi (soru 2) değişikliğin parçasıdır, temizlik değil. |
| B6 | 1c, 1d | `02-viewer-rbac.yaml`'ın port-forward kuralı ve token Secret'ı uygulanmış mı | BİLİNMİYOR | İkisi de uygulanmış durur | §5 madde 2'nin kuralı **açık yol** sayılır; A'da kalkar, B'de yeni pod'a döner (soru 2). |
| B7 | 7 | Tailnet'ten db1'e rota | Tailnet rota tanımı yalnız kümenin servis ağını açar, db1'in adresini açmaz; **ama hedefi db1 olan bir küme servisi** tanımlı (elle uygulanır); servis canlıysa ve ACL izin veriyorsa ona ulaşılabilir | Tailnet'ten db1'e dolaylı yoldan **ulaşılabilir** | Bu belge *"db1 tailnet'te değil"* demez; o servis değişiklikte kapatılır ya da adlanır, A'nın ACL daraltması (§1.2 (2)) onu da kapsar. |
| B8 | 12 | db1'deki PostgreSQL sürümü | **17** (akış replikasının kaydı; kurulum betiği de 17 kurar) | — (cevaplandı) | §3.1'in `VALID UNTIL` / `idle_session_timeout` önerisi durur (soru 6). |
| B9 | 8a–8f | db1'in Postgres log ayarları, yeri, toplanması, okuyucuları | 8a log db1'in kendi diskinde · 8b, 8c, 8d BİLİNMİYOR · 8e 1 saniyeyi aşan sorgular metniyle yazılıyordu; eski log'lar döndürülmüyordu (7,9 GB) · 8f bağlantı kaydı **açık** | 8b toplanmaz · 8c okuyucusu geniştir · 8d önek rolü yazmaz | ADR 0048 §5 madde 10'un *"psql'de literal kişisel veri yok"* kuralı gevşemez (soru 7'nin önerisi); eski log'lar adlandırılmış kişisel veri açığıdır; bağlantı log'u iz sayılmaz (§3.2). |
| B10 | 9 | Kubernetes API audit log'u | BİLİNMİYOR | **Kapalı**: port-forward iz bırakmaz | Seçenek B'nin tünelinin kaydı yoktur, §3.2 bunu yazar (soru 8). |
| B11 | — | Tailscale bağlantı log'u; ACL değişikliğinin açık bağlantıyı kesip kesmediği | ops cevabında yok | Log yoktur; ACL değişikliği açık bağlantıyı **kesmez** | §6'da kesen adım (1)–(2)'dir; ACL silmesi kesme sayılmaz. |
| B12 | 11 | Operatör ekranının adressiz silme talebini ayırt edip etmediği | — (geliştiricinin) | — (cevaplandı: **HAYIR**, aşağıda) | §4.2'nin bedeli bugün ekranda görünmez; düzeltme ayrı değişiklik. |
| B13 | 10 | db1'de geri yükleme yolu | db1'in ana veritabanı pgBackRest ile yedekleniyordu (yerel ve S3); yazılı bir geri yükleme yöntemi bilinmiyor (adı geri yükleme olan tek belge açılmadı) | db1 için yazılı geri yükleme yöntemi **yoktur** | §5 madde 4'ün B YOLU bu taslağın dışında kalır; değişiklik bir db1 geri yükleme yoluna dayanmaz. |
| B14 | 6 | Ops SQL'inin db1'e bugünkü yolu | BİLİNMİYOR (ops kayıtlarında `tappa_owner` ile koşulmuş sorgu yok; bu kullanılmadığını göstermez) | Biri ops SQL'ini `tappa_owner` olarak koşar | §1.3'ün koşusu süper kullanıcı oturumudur; `scoped-access.sql` ve §6'nın adımları o yoldan, ayrı sözle. |

**ops'un ADR için üç noktası** (aynen alındı): (1) **log'a kişisel veri düşebilir** — elle yazılmış ve 1 saniyeyi aşan bir
sorgunun metni db1'in log'unda kalabilir, eski log'lar silinmiyordu (B9); (2) **ops'un db1'deki hesabı yetkisizdir** — B2,
B3, B4 ve B9'un bilinmeyenlerini ops kendi başına ölçemez, db1'de yetkili bir kişi ve ayrı söz gerekir; (3) **dolaylı yol**
— hedefi db1 olan küme servisi ayrıca denetlenmelidir (B7).

**Açılmayan kayıtlar.** ops konuya doğrudan değen **üç** kaydı işaretli oldukları için açmadı; B1–B7'nin bir kısmının cevabı
onlarda olabilir (ops'un 2–7. soruları: B1–B4, B7, B14). Üçü de BİLİNMİYOR sayılır; adları bu belgeye yazılmaz.

**B12'nin cevabı (geliştirici, kod okuması — ölçülmedi, 2026-12-28).** Operatör ekranı (`/operator/deletions`) adressiz
bir talebi **ayırt etmez**: liste satırın durumunu `confirm_pending` (`confirm_to IS NOT NULL`) ve `confirm_attempts`'tan
seçer (`internal/handler/operator/deletions.go:303-314`, `internal/db/operatordeletion.go:77-84`); *"Completed, confirmation
not sent"* yalnız adres hâlâ duruyorken, *"confirmation failed"* yalnız 5 denemede çıkar, adressiz açık talep hiçbir işaret
taşımaz ve adressiz tamamlanmış talep düz *"Completed <tarih>"* okunur. Düzeltme 2026-12-28'de ayrı, küçük bir değişiklik
olarak kararlaştırıldı (dal `op-deletion-no-address`); Parti 28'e girmez.

**Koordinatörün iki düzeltmesi (2026-12-28).** (1) Parola karşılaştırma sorusu kaldırıldı (§1.1, §2.2, B3): sırlar
okunmaz, bu yüzden bir parolanın verilenle aynı olup olmadığı bu taslağın sorusu değildir. (2) B11 KULLANICI'dan alındı
(§6'daki aynı BİLİNMİYOR ile birlikte ops'a yazıldı).
