.DEFAULT_GOAL := help
SHELL := /bin/bash
# NOT: .ONESHELL kullanilmaz — macOS'un GNU Make 3.81'i onu sessizce yok sayar
# ve cok satirli tarifler beklenmedik sekilde bolunur. Cok adimli is scripts/
# altina yazilir.

MODULE      := github.com/atknatk/tappa
BIN         := bin/tappa
BIN_SANDBOX := bin/tappa-sandbox
TOOLS       := .tools
TAILWIND    := $(TOOLS)/tailwindcss

# Pinlenmis tool surumleri — surum yukseltmesi bilincli bir commit olmali.
TAILWIND_VERSION    := v3.4.17
GOOSE_VERSION       := v3.24.1
SQLC_VERSION        := v1.28.0
TEMPL_VERSION       := v0.3.833
GOVULNCHECK_VERSION := v1.6.0

GOOSE       := go run github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION)
SQLC        := go run github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
TEMPL       := go run github.com/a-h/templ/cmd/templ@$(TEMPL_VERSION)
GOVULNCHECK := go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)

# Seed fixture yolu — CI veya tek seferlik bir sondaj baska dosya verebilir.
SEED_FILE ?= test/fixtures/seed.sql

# 🔴 COMPOSE HEDEFI SABITLENIR, VARSAYILMAZ. Asagidaki `-include .env` + ciplak
# `export` ikilisi, gelistiricinin kabugundaki ve .env'deki HER degiskeni bu
# dosyanin calistirdigi her komuta tasir — COMPOSE_FILE ve COMPOSE_PROJECT_NAME
# dahil. Olculdu (bkz. scripts/db-reset.sh basligi): sabitlenmemis bicimde
# COMPOSE_FILE baska bir dosyayi, COMPOSE_PROJECT_NAME baska bir projeyi secebilir
# (`project=evil`, `volumes=['decoy-data']`) ve mutlak bir COMPOSE_FILE `cd`'yi de
# yok sayar. Buradaki hedefler icin patlama yaricapi olculdu ve DUSUK: `up`/`down`
# volume SILMEZ (olculdu: `docker compose down` yabanci decoy volume'u sag
# birakti), en kotu hal yabanci bir projenin konteynerlerini durdurmak. Yine de
# duzeltmesi iki bayrak, ve `seed` hedefi ayni sizintiyla YABANCI BIR VERITABANINA
# YAZABILIR — bu yuzden scripts/seed.sh de ayni cifti kullanir.
# Oncelik: `-f`/`-p` bayraklari > COMPOSE_FILE/COMPOSE_PROJECT_NAME > dosyadaki
# `name:` > dizin adi. `tappa` tahmin degil — docker-compose.yml onu declare eder.
COMPOSE := docker compose -f docker-compose.yml -p tappa

-include .env
export

## help: bu listeyi goster
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## //' | awk -F':' '{printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

# ---------------------------------------------------------------- toolchain --
## tools: Node'suz tailwind ikilisini indir (tek seferlik)
tools: $(TAILWIND)
$(TAILWIND):
	./scripts/get-tailwind.sh $(TAILWIND_VERSION) $(TAILWIND)

# ------------------------------------------------------------------ codegen --
## gen: templ + sqlc kod uretimi (kaynak degistiyse HER ZAMAN calistir)
gen: templ sqlc

## templ: .templ -> _templ.go
templ:
	$(TEMPL) generate

## sqlc: db/queries/*.sql -> internal/store (tip guvenli Go)
sqlc:
	$(SQLC) generate

## css: tailwind derle (Node YOK)
css: $(TAILWIND)
	$(TAILWIND) -i web/static/css/input.css -o web/static/css/app.css --minify

# --------------------------------------------------------------------- dev --
## up: postgres'i ayaga kaldir
# The wait goes over TCP (-h 127.0.0.1, which the image's pg_hba trusts) because on a
# fresh volume the entrypoint runs scripts/db-init against a TEMPORARY server that
# listens only on the unix socket (listen_addresses=''), then stops it and starts the
# real one. A socket pg_isready answers "ready" for that temporary server: measured
# 2026-10-13 on fresh volumes, the next socket psql failed 5 of 8 times (database not
# yet created, role not yet created, server shutting down), and CI run 38132539511 hit
# the socket gone. TCP opens only on the real server.
up:
	$(COMPOSE) up -d db
	@until $(COMPOSE) exec -T db pg_isready -h 127.0.0.1 -U tappa_owner -d tappa >/dev/null 2>&1; do sleep 1; done
	@echo "postgres hazir"

## down: dev servislerini durdur
down:
	$(COMPOSE) down

## dev: gen + css + calistir
dev: gen css
	go run ./cmd/tappa

## build: tek binary (static gomulu)
build: gen css
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BIN) ./cmd/tappa

## build-sandbox: sandbox ikilisi (-tags sandbox; ADR 0028 §11) — yalniz TAPPA_ENV=sandbox ile baslar
# `build` ile ayni tarif, tek farki -tags sandbox ve ayri cikti: internal/sandbox (POST
# /v1/sandbox/taps) yalniz bu ikilide vardir (cmd/tappa TestPackaging_ProdBuildHasNoSandboxPackage /
# TestPackaging_SandboxBuildHasIt). Dockerfile'in app-sandbox hedefi bunu kosar; prod imaji (`app`)
# hic kosmaz. Ayri $(BIN_SANDBOX): yerelde prod ikilisinin ustune yazmasin.
build-sandbox: gen css
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -tags sandbox -o $(BIN_SANDBOX) ./cmd/tappa

# ---------------------------------------------------------------- database --
## migrate: bekleyen migration'lari uygula
migrate:
	$(GOOSE) -dir db/migrations postgres "$(DATABASE_MIGRATE_URL)" up

## migrate-down: son migration'i geri al
migrate-down:
	$(GOOSE) -dir db/migrations postgres "$(DATABASE_MIGRATE_URL)" down

## migrate-status: migration durumu
migrate-status:
	$(GOOSE) -dir db/migrations postgres "$(DATABASE_MIGRATE_URL)" status

## migrate-new: yeni migration olustur — make migrate-new name=add_foo
migrate-new:
	@test -n "$(name)" || { echo "kullanim: make migrate-new name=add_foo"; exit 1; }
	$(GOOSE) -dir db/migrations -s create $(name) sql

## restore-check: yedek -> geri yukleme -> dogrulama zinciri (T215) — kendi konteynerlerinde, dev DB'ye dokunmaz
# scripts/restore-chain-check.sh: kendi kaynak konteyneri (scripts/db-init + goose + seed +
# test/fixtures/restore-chain.sql) -> gercek scripts/pg-backup.sh -> deploy/README.md 9(d)'nin
# bloklari runbook'tan KESILIP kosulur ((d2) hedef, (d3) B2+B3, (d3b) sayac adimi, (d4)
# pg-restore-verify.sh, (d5) temizlik). Docker ister; `make up`in veritabanini kullanmaz, bu
# yuzden `require-db-env` yok. CI'da `make check`ten SONRA ayri adim (ci.yml gerekcesi orada).
restore-check:
	GOOSE="$(GOOSE)" ./scripts/restore-chain-check.sh

## migrate-prod-roles-check: migration'lar uretimin rol duzeninde (00117'ye dek superuser, sonra NOSUPERUSER BYPASSRLS) — kendi konteynerinde
# scripts/migrate-prod-roles-check.sh; `make up`in veritabanina dokunmaz. CI'da ayri adim.
migrate-prod-roles-check:
	GOOSE="$(GOOSE)" ./scripts/migrate-prod-roles-check.sh

## migrate-prod-roles-variants: ayni duzende on-goose koruyucusunun kaniti ve A varyanti (ADMIN bir kez, her kosuda acilip kapanan pencere)
migrate-prod-roles-variants:
	GOOSE="$(GOOSE)" ./scripts/migrate-prod-roles-check.sh variants

## migrate-prod-roles-opsblocks: ops'un A varyanti icin dort SQL blogu (scripts/ops-a-blocks/, sha256 pinli), uretimin bugunku durumunda, sira 1-2-3-4-1
migrate-prod-roles-opsblocks:
	GOOSE="$(GOOSE)" ./scripts/migrate-prod-roles-check.sh opsblocks

## seed: KF + KM demo verisini yukle (bkz. skill tappa-seed)
# psql konteynerden calisir — host'ta psql aranmaz (bkz. scripts/seed.sh).
seed:
	./scripts/seed.sh "$(SEED_FILE)"

## db-reset: SIFIRDAN kur — TUM VERIYI SILER (yerel compose veritabani)
# 🔴 `goose reset` DEGIL — VE BU BIR HATA DUZELTMESIDIR (backlog T22, 2026-08-19).
# Olculdu: `goose reset` bitmiyor. 00013'un Down'i 00004'un uc degerli
# tags_status_check'ini ve location_id NOT NULL'unu geri kuruyor, biriken
# gelistirme verisi ikisini de ihlal ediyor (unassigned plaketler; stokta
# kaybolmus plaketler). 00013 bunu kendi Down basliginda 2026-08-09'da ongormus.
# Uygulanmis migration DEGISTIRILEMEZ (§6) ve YENI bir migration da kurtaramaz:
# `goose reset` Down'lari yeniden eskiye dogru yuruyor, yani 00013 yine sirada.
# Bu yuzden hedef artik migration'lardan GECMIYOR — konteyneri ve VOLUME'u silip
# db-init'i yeniden kosturuyor. Gerekce, elenen iki alternatif ve olcumleri:
# scripts/db-reset.sh dosya basligi.
#
# 🔴 RISK YOK OLMADI, YER DEGISTIRDI — VE BU YORUMUN ILK HALI BUNU YANLIS
# SOYLUYORDU ("Simdi gosterecek bir dize yok"). OLCULDU 2026-08-19: script'in
# eski hali, repo dizininden ve repo'nun kendi docker-compose.yml'ini HIC ACMADAN,
# yalnizca ortamdan devralinan COMPOSE_FILE ile YABANCI bir compose projesinin
# veri volume'unu sildi. `goose reset`'in tehlikesi bir baglanti dizesiydi; bunun
# tehlikesi compose'un ortam yapilandirmasi (COMPOSE_FILE, COMPOSE_PROJECT_NAME,
# DOCKER_HOST, DOCKER_CONTEXT) — ve YUKARIDAKI `-include .env` + `export` ikilisi
# bu degiskenlerin hepsini bu hedefe tasiyan yoldur. Script artik hedefini
# `-f docker-compose.yml -p tappa` ile sabitliyor ve yerel olmayan bir docker
# daemon'inda CALISMAYI REDDEDIYOR. Olcum ve iki sondaj: scripts/db-reset.sh basligi.
#
# ⚠️ SAYILMIS LIMIT — BU HEDEF ONAY SORMUYOR, ve bu bilincli bir tercih.
# Tartildi: bir onay istemi yalnizca TTY'de anlamlidir, `[ -t 0 ]` ile korunan bir
# istem ise gozetimsiz kosumlarda (CI, ajan, `make db-reset` iceren bir zincir)
# sessizce atlanir — yani kazanin geri alinamaz oldugu tam da o kosumda hicbir sey
# yapmaz. "Bazen sorar" bir guvenlik siniri degil, guven duygusudur. Bunun yerine
# koruma YAPISAL: hedef sabitlenmis (yukari), daemon yerel olmak zorunda, ve script
# silmeden once hangi proje/dosya/daemon'i hedefledigini TEK degiskenden basiyor.
# Kalan risk: dogru makinede, dogru projede, yanlis komutu yazmak.
db-reset:
	./scripts/db-reset.sh
	$(MAKE) migrate seed

## simulate-day: KF St Julians'ta bir gun uret (skill tappa-seed, M5-09)
# Kayitlari KARAR MOTORU uretir: gercek HTTP, gercek router, gercek Postgres.
# `make seed` yapilmis olmali; degilse test SKIP eder ve sebebini soyler.
# ~32 sn surer — bunun ~31 sn'si BEKLEMEDIR (ADR 0026'ten beri tek bekleme; once
# ~62 sn idi): ADR 0006 debounce'u sunucu saatiyle
# olcer, yani ayni kisinin ardisik tap'leri gercek zaman ister (gerekce:
# internal/handler/seedflow_db_test.go, seedDebounce).
simulate-day:
	go test -race -count=1 -v -run TestSeedDB_ADayAtKFStJulians ./internal/handler

## seed-timesheets: Malta Calculator Test Ltd -- bir haftalik kayit, karar motorundan (API-14, ADR 0046)
# Yalniz dev ya da sandbox veritabani (TAPPA_ENV + loopback DSN + veritabaninin kendisi; ayrinti
# internal/domain/checkin/timesheetseed_db_test.go). Build tag'in arkasinda: `make test`/`make check`
# onu ne derler ne kosar. ~10 dk surer -- ADR 0006'nin veritabani saatine gore 60 sn'si her kisinin
# ardisik dokunuslari arasinda gercek zamanda beklenir. Bir veritabaninda bir kez kosar (kayit
# degismez, §4.3); dolu bir isletmeyi reddeder. TAPPA_TIMESHEET_SEED_TENANT=<id>: sandbox panelinden
# acilmis bir test isletmesini doldurur. Kullanim: deploy/README.md "Sandbox (API-11)".
seed-timesheets: require-db-env
	go test -tags timesheetseed -count=1 -timeout=30m -v -run '^TestSeedDB_MaltaCalculatorTestWeek$$' ./internal/domain/checkin

## seed-shifts: KF St Julians -- uc haftalik vardiya plani, planin kendi yazmalariyla, sahip olarak (M17-19)
# Yalniz dev veritabani (TAPPA_ENV=dev + loopback DSN + dev seed'i; ayrinti internal/domain/shifts/planseed_db_test.go).
# Build tag'in arkasinda: `make test` onu kosmaz, `make lint` derler. Ilk hafta replace-day, ondan sablon, ikinci hafta
# kopya (suresi basilir -- M17-15 madde 12), ucuncu hafta sablondan. Bir pencere bir kez planlanir; dolu haftayi reddeder.
seed-shifts: require-db-env
	go test -tags planseed -count=1 -timeout=10m -v -run '^TestSeedDB_KFStJuliansPlan$$' ./internal/domain/shifts

## sandbox-local: yerel sandbox -- yeni veritabani + yetkiler + migration + .sandbox-local/<db>.env (API-14)
# Yalniz loopback; var olan veritabanini ya da env dosyasini reddeder (hicbir sey silinmez). Anahtarlar
# taze uretilir, hicbiri basilmaz. Tarif: deploy/README.md "Sandbox (API-11)" §9.
SANDBOX_DB   ?= tappa_sbx_local
SANDBOX_PORT ?= 8090
sandbox-local: require-db-env
	APP_DSN="$$DATABASE_URL" OWNER_DSN="$$DATABASE_MIGRATE_URL" SANDBOX_DB="$(SANDBOX_DB)" SANDBOX_PORT="$(SANDBOX_PORT)" \
	  GOOSE="$(GOOSE)" ./scripts/sandbox-local.sh

## sandbox-local-run: sandbox ikilisini derle ve .sandbox-local/<db>.env ile on planda calistir
sandbox-local-run: build-sandbox
	@test -f .sandbox-local/$(SANDBOX_DB).env || { echo "no .sandbox-local/$(SANDBOX_DB).env -- run make sandbox-local SANDBOX_DB=$(SANDBOX_DB) first"; exit 1; }
	set -a; . ./.sandbox-local/$(SANDBOX_DB).env; set +a; exec ./$(BIN_SANDBOX)

## sandbox-local-flow: yerel sandbox'ta isletme kaydi + operator + API'yi acma + tt_test_ anahtari (curl ile; sirlar .sandbox-local/<db>.secrets/)
sandbox-local-flow:
	SANDBOX_DB="$(SANDBOX_DB)" ./scripts/sandbox-local-flow.sh

## sandbox-local-oauth: yerel sandbox'ta OAuth uctan uca (issue #37): operator test uygulamasini kaydeder (loopback donus), owner onaylar, kod -> token (Basic + PKCE), /v1/business + /v1/timesheets, refresh, revoke
# sandbox-local-flow'dan (ve haftanin seed'inden) sonra kosar; sirlar .sandbox-local/<db>.secrets/oauth-<n>/'da, hicbiri basilmaz.
# Tarif: deploy/README.md "Sandbox (API-11)" §10.
sandbox-local-oauth:
	SANDBOX_DB="$(SANDBOX_DB)" ./scripts/sandbox-local-oauth.sh flow

## sandbox-local-app: yerel sandbox'ta operator ekranindan BIR uygulama kaydi; client_id + secret yalniz SANDBOX_APP_OUT dosyasina (600)
# Kullanim: make sandbox-local-app SANDBOX_DB=<db> SANDBOX_APP_NAME="Malta Calculator" \
#   SANDBOX_APP_REDIRECT=https://maltacalculator.com/api/integrations/taptime/callback SANDBOX_APP_OUT=<yeni dosya>
sandbox-local-app:
	SANDBOX_DB="$(SANDBOX_DB)" SANDBOX_APP_NAME="$(SANDBOX_APP_NAME)" SANDBOX_APP_REDIRECT="$(SANDBOX_APP_REDIRECT)" \
	  SANDBOX_APP_SCOPES="$(or $(SANDBOX_APP_SCOPES),timesheets:read employees:read employees:write)" SANDBOX_APP_OUT="$(SANDBOX_APP_OUT)" \
	  ./scripts/sandbox-local-oauth.sh register

## sandbox-local-seed: yerel sandbox'taki bir test isletmesine haftalik kaydi yaz (seed-timesheets, TAPPA_ENV=sandbox)
sandbox-local-seed:
	@test -f .sandbox-local/$(SANDBOX_DB).env || { echo "no .sandbox-local/$(SANDBOX_DB).env -- run make sandbox-local SANDBOX_DB=$(SANDBOX_DB) first"; exit 1; }
	set -a; . ./.sandbox-local/$(SANDBOX_DB).env; set +a; export DATABASE_MIGRATE_URL="$$SANDBOX_OWNER_DSN"; \
	  go test -tags timesheetseed -count=1 -timeout=30m -v -run '^TestSeedDB_MaltaCalculatorTestWeek$$' ./internal/domain/checkin

# ------------------------------------------------------------------ android --
# Plaket encode rolesi (android/, M8-05 FAZ B3): Go modulunun DISINDA ayri bir Gradle
# derlemesi. `check`in PARCASI DEGIL -- Go CI'i onu derlemez; redline-check'in SRC
# listesi ise M16-02'den beri onu TARAR (android/README.md). Zincir: SISTEM Gradle'i (agacta wrapper JAR yok, repo ikili
# tasimaz) + JDK 21 + ANDROID_HOME altindaki SDK. Tam surumler: android/README.md.
#
# JAVA_HOME ACIKCA VERILIR, VARSAYILMAZ. Olculdu: JAVA_HOME'suz `gradle` bu makinede
# Homebrew'un openjdk@25'ini seciyor; zincir 21 ile olculdu, 25 ile degil.
# Bellek dar: android/gradle.properties daemon'i -Xmx2g ile sinirlar ve paralel
# derlemeyi kapatir. Derleme sirasinda `make test` kosturma.
ANDROID_HOME      ?= /usr/local/share/android-commandlinetools
ANDROID_JAVA_HOME ?= /usr/local/opt/openjdk@21
GRADLE            ?= gradle
ANDROID_ENV       := JAVA_HOME=$(ANDROID_JAVA_HOME) ANDROID_HOME=$(ANDROID_HOME)

## android: relay APK'sini derle (assembleDebug) ve adb'ye bagli telefona kur
android:
	cd android && $(ANDROID_ENV) $(GRADLE) --console=plain assembleDebug
	adb install -r android/app/build/outputs/apk/debug/app-debug.apk

## android-test: relay JVM testleri -- donanim gerekmez (sahte sunucu + sahte cip)
android-test:
	cd android && $(ANDROID_ENV) $(GRADLE) --console=plain testDebugUnitTest

# ---------------------------------------------------------------- mobile ios --
# Taptime iOS personel uygulamasi (ADR 0045, M16-15). Xcode ister; CI'da kosmaz (Q36 d).
# Apple hesabina dokunmaz: simulator yerel imzali, cihaz derlemesi imzasiz. Adimlar ve
# derlenmis Info.plist olcumu scripts/mobile-ios-test.sh'de.
IOS_DERIVED_DATA ?= mobile/ios/build

## mobile-ios-test: iOS uygulamasi -- simulator birim testi + imzasiz cihaz derlemesi + derlenmis Info.plist olcumu
mobile-ios-test:
	IOS_DERIVED_DATA=$(IOS_DERIVED_DATA) scripts/mobile-ios-test.sh

.PHONY: mobile-ios-test

# ----------------------------------------------------------- mobile-android --
# Personel uygulamasi (mobile/android/, ADR 0045, M16-11): rolenin (android/) YANINDA ayri
# bir Gradle derlemesi, ayni zincir ve ayni ANDROID_ENV (JDK 21 + ANDROID_HOME, sistem
# Gradle'i, wrapper JAR yok). `check`in PARCASI DEGIL; redline-check mobile/'i SRC'sine alir.
# Surumler ve debugRuntimeClasspath dokumu: mobile/android/README.md.
# Kurulum `make android`in deseni, tek farkla: bagli cihaz yoksa APK derlenir ve yolu
# yazilir (derleme yine yesil) -- iskelet cihazsiz da dogrulanir.
MOBILE_ANDROID_APK := mobile/android/app/build/outputs/apk/debug/app-debug.apk

## mobile-android: personel uygulamasinin APK'sini derle (assembleDebug); adb'de cihaz varsa kur
mobile-android:
	cd mobile/android && $(ANDROID_ENV) $(GRADLE) --console=plain assembleDebug
	@if adb get-state >/dev/null 2>&1; then adb install -r $(MOBILE_ANDROID_APK); \
	  else echo "mobile-android: no adb device -- APK at $(MOBILE_ANDROID_APK)"; fi

## mobile-android-test: personel uygulamasinin JVM testleri (birlesik manifest izin olcumu dahil)
mobile-android-test:
	cd mobile/android && $(ANDROID_ENV) $(GRADLE) --console=plain testDebugUnitTest

.PHONY: mobile-android mobile-android-test

# ------------------------------------------------------------------- kalite --
# 🔴 DB ORTAMI YOKSA BU HEDEFLER KOSMAZ — ESKIDEN SESSIZCE YARIM KOSUYORDU
# (M8-04 F1..F8 turu, 2026-08-19). Olculdu, `-v` ile: env YOKKEN yuzlerce test
# SKIP ediyor ve `go test` yine exit 0 donuyor; `.env` ile SKIP SIFIR.
#
# ⚠️ BURAYA RUN/SKIP SAYILARI YAZILMIYOR, VE BU BIR DERSIN UYGULAMASIDIR. Onceki
# hali dort tane kesin sayi tasiyordu ve DORDU DE AYNI AGACTA bayatladi: sayilar
# olculdukten SONRA test eklendi ve yeniden olculmedi (yazili 3 659/507 · 4 027/0,
# ayni agacta gercek 3 671/510 · 4 043/0). Hicbir kapi o sayilari korumuyordu.
# Kural: bir sayi ya MEKANIK OLARAK BAGLANIR (ratchet/test), ya TARIHIYLE yazilir,
# ya SILINIR. Burada karari tasiyan olgu "sifirdan cok"tur, basamaklari degil, ve
# guncel degeri iki komut uretiyor:
#   env yok  ->  go test -count=1 -v ./... | grep -cE '^[[:space:]]*--- SKIP'
#   .env ile ->  make test  (bu kapi zaten env'siz kosmayi reddediyor)
#
# ⚠️ `^--- SKIP` YAZMAK ALT TESTLERI SAYMIYOR, VE FARK KUCUK DEGIL. `go test -v`
# alt test satirlarini GIRINTILI yazar; capasiz desen yalnizca ust duzey
# fonksiyonlari yakalar. Olculdu (2026-08-20, ayni agac): `^--- SKIP` -> 469,
# girintiyi de kabul eden desen -> 516, yani 47 atlanmis alt test gorunmuyordu.
# Ustteki desen duzeltildi; sayilar burada TARIHLIDIR, hedef degil.
#
# Asagida ADI gecen dort test, sayinin yerine gecen BAGLI olgudur: bir ad
# aranabilir, bir sayi aranamaz.
#
# Atlananlar susturulabilir testler DEGIL: §4.4'un tek calisma-ani kaniti
# (TestAdvanceCounter_ConcurrentRaceExactlyOneWinner), capraz-tenant tap reddi
# (TestCheckinDB_ForeignTenantTapIsRefusedAndWritesNOTHING), append-only kaniti
# (TestAuditLog_IsAppendOnlyForTheApp) ve panel giris atlatmasi
# (TestAuthenticate_RefusesTheCrossTenantBypass) bunlarin arasindaydi. Yani
# `make test` §4'un yarisini kosmadan exit 0 veriyordu.
#
# --- NEDEN "SKIP -> FAIL" DEGIL DE BU (olculerek secildi) --------------------
# Iki secenek vardi. (a) her DB testinin `t.Skip`ini `t.Fatal` yapmak: 32 yardimci
# fonksiyona dokunur, ve daha kotusu, Postgres'i GERCEKTEN olmayan bir ortamda
# (taze klon, Docker'siz makine) "uygulanamaz"i "basarisiz"a cevirir -- cikis yolu
# olmayan bir kirmizi. (b) REPONUN KENDI KAPISININ kor kalmasini engellemek:
# CLAUDE.md §2 `make test`i "hicbir sey atlanmaz" diye tanimlar ve `make check` onu
# kosar; kor olan dongu tam olarak buydu. (b) tek yerde durur, mesaji cozumu
# soyler, ve ciplak `go test ./...` yolunu ACIK BIRAKIR -- o yol SKIP satirlarini
# yazdirir, yani gelistiriciyi yanlis yonlendirmez.
#
# ⚠️ CI'DA BU KAPI ZATEN KAPALIYDI ve oyle kaliyor: ci.yml ikisini de env olarak
# veriyor, `make up/migrate/seed` kosuyor. Degisen yalnizca YEREL dongu.
#
# `-include .env` + `export` (dosyanin basi) bu degiskenleri buraya tasiyan yoldur;
# yani `.env` varsa kapi hicbir sey yapmaz.
require-db-env:
	@test -n "$$DATABASE_URL" && test -n "$$DATABASE_MIGRATE_URL" || { \
	  echo ""; \
	  echo "  DATABASE_URL ve/veya DATABASE_MIGRATE_URL yok — bu hedef KOSMAYACAK."; \
	  echo "  Sebep: veritabani testleri SESSIZCE atlanir ve go test yine exit 0 verir."; \
	  echo "  Kac tanesi:  go test -count=1 -v ./... | grep -cE '^[[:space:]]*--- SKIP'"; \
	  echo "  Atlananlar ARASINDA su dort test var — TARIFI degil ADI yaziliyor,"; \
	  echo "  cunku bir tarif aranamaz ve bir ad aranabilir:"; \
	  echo "    TestAdvanceCounter_ConcurrentRaceExactlyOneWinner        (4.4 yaris)"; \
	  echo "    TestCheckinDB_ForeignTenantTapIsRefusedAndWritesNOTHING  (4.5 capraz-tenant)"; \
	  echo "    TestAuditLog_IsAppendOnlyForTheApp                       (4.3 append-only)"; \
	  echo "    TestAuthenticate_RefusesTheCrossTenantBypass             (4.5 panel girisi)"; \
	  echo "  Yani yesil bir cikti, denetlenmemis bir kirmizi cizgidir."; \
	  echo ""; \
	  echo "  Cozum:  make up && make migrate && make seed   (ve .env.example -> .env)"; \
	  echo "  Yalniz DB'siz testler icin:  go test -race ./...  (SKIP satirlarini OKU)"; \
	  echo ""; \
	  exit 1; }

## test: tum testler + yaris dedektoru (CI bunu kosar — hicbir sey atlanmaz)
# -timeout=20m is written out because go's default (10m) is what turned CI red on
# a54459d (run 37637141518, 2026-10-07): internal/handler/operator panicked at 600.04 s
# with no test hung -- its 130 sequential tests simply summed past the limit (the three
# green runs before were 484.3-486.3 s; OP-12B added 22 tests, 77 s of them locally,
# where the whole package takes 496 s at a54459d, which puts CI at ~575-610 s). The limit applies to
# each package's test binary on its own, so it is sized against the slowest package, not
# the suite: 1200 s is ~2x that package, room for roughly five more OP-12B-sized additions
# (OP-14C's included) before it bites again, while a real hang still ends in go's
# goroutine dump naming the test. It has an upper bound too: the dump only reaches the
# log if go's alarm fires before the CI job's timeout-minutes, which ci.yml sizes from
# this value. test-short is not a CI path and keeps go's default; cover says below why it does not.
# cmd/tappa TestCITimeouts_TheJobOutlastsEveryGoAlarm reads these values and ci.yml's together.
# 20m -> 30m (2026-10-21): the slowest package is now cmd/tappa, not operator. On the
# runner it measured 686 s and 1092 s on two green runs (39552149529, 39515681171) and
# crossed 1200 s twice in a row on main at e3c91c6 (run 39554900143, both attempts) with
# no test hung -- the dump shows the parallel tests waiting, TestEveryNamedTestExists
# running. 1800 s is ~1.6x the slowest green run; the next bump should split the package.
# check-sandbox keeps 20m: its cmd/tappa run is ~1 min (the script tests are skipped).
#
# RACE_OPT_OUT (T190): -race instruments every package of this repository and every dependency,
# except these two, whose own loops were most of what the detector cost. Measured on CI, per-test
# with -json and a CPU profile of internal/handler (run 41739040505, nothing changed): ~80 % of the
# package's 1078 CPU seconds inside the race runtime, regexp 16 % and blowfish 10 % of it attributed
# before counting their share of that runtime. regexp is the source scanners' (the fact tests re-read
# the migrations through a regexp per case), blowfish is bcrypt's key schedule (locally one cost-12
# comparison 6.46 s under -race, 0.47 s with blowfish out, 0.30 s without -race). The same commit
# with this line (run 41746424472): `make check` 25:11 -> 10:17, internal/handler 1073 -> 333 s,
# internal/db 915 -> 403 s, internal/handler/operator 796 -> 151 s, internal/operatorauth 456 -> 43 s,
# the same 11398 tests and 8 skips.
# WHAT IS GIVEN UP, EXACTLY: a race inside those two packages' own memory accesses, or on a []byte
# handed to regexp while another goroutine writes it, is not reported. Neither package shares mutable
# state with its callers (regexp's pool is sync.Pool, which keeps its own annotations; a blowfish
# cipher is per comparison), and every line of this repository stays instrumented.
# GOFLAGS RATHER THAN -gcflags ON THE go test LINE: tests run `go list -export` of their own build
# (raceBuild) and must land in the same cache, or each rebuilds the tree. check-sandbox does not take
# it: its test step is ~1 min without (run 41746424472), and GOFLAGS would also reach its go vet and
# go run lines. Bare `go test -race` is untouched, and that is what the test comments' "~11 s under
# -race" mean. cmd/tappa
# TestMakeTest_TheRaceOptOutIsAClosedList keeps this list these two.
# HOW IT WORKS, AND IT IS NOT DOCUMENTED: go build puts its own -race first and the per-package
# flags after it, so the compiler sees `-race -race=false` and the last one wins (measured with
# go build -n, the same on go1.26.10, go1.26.11, go1.26.12 and go1.27.1). Check it again on a toolchain bump (the T180
# day). A change can only show as slower runs or a red build, never as a silently weaker detector:
# -race stays on every other package whatever this line does.
RACE_OPT_OUT := -gcflags=golang.org/x/crypto/blowfish=-race=false -gcflags=regexp/...=-race=false
test test-short cover: export GOFLAGS += $(RACE_OPT_OUT)
test: require-db-env
	go test -race -count=1 -timeout=30m ./...

## check-sandbox: sandbox derlemesi (-tags sandbox; ADR 0028 §11) — vet + staticcheck tum agac, test etikete bagli paketler
# NEDEN TUM SUIT DEGIL: etiket yalniz SANDBOX_TEST_PKGS'teki paketlerin derlemesini degistirir —
# //go:build sandbox ya da !sandbox tasiyan her dosya bu paketlerdedir (internal/config'in derleme
# gercegi, cmd/tappa'nin iki yarisi) ve internal/sandbox yalniz sandbox ikilisinde vardir. Geri kalan
# her paket iki derlemede BAYT BAYT ayni koddur; onlari ikinci kez kosmak bilgi degil sure ekler
# (olcum: ADR 0028 "API-11 uygulama notu"). vet ve staticcheck ise TUM agaci etiketle derler: etiketli
# bir dosyanin kirdigi her import burada gorunur. cmd/tappa TestCI_RunsVetAndTestWithTheSandboxTag
# listeyi agactan yeniden hesaplar: etiketli dosyasi olup burada olmayan bir paket kirmizidir.
# Issue #37: internal/oauth's build_*.go (the environment word, the loopback redirect rule).
SANDBOX_TEST_PKGS := ./internal/config/... ./internal/oauth/... ./internal/sandbox/... ./cmd/tappa/...
# SANDBOX_SKIP (T139): cmd/tappa'nin script testleri (redline, secret-scan, pre-push -- T185'ten beri
# ayri paket cmd/tappa/scripttest, ./cmd/tappa/... kapsar --; heartbeat, backup) dosya okur ve bash kosar; etiket yalniz Go derlemesini degistirir, okuduklari bayt ayni.
# Ikinci kosu bilgi degil sure: CI 39204779143'te bu adim 11:37 (T137'den once 3:05). `make check`
# onlari etiketsiz koser. cmd/tappa TestSandboxSkip_SkipsOnlyTestsTheTagCannotChange her eslesen
# testin etiketin degistirdigi hicbir seye (main'in kodu, etiketli test dosyasi, modulun paketleri)
# ulasmadigini kaynaktan kanitlar; eslesen tek bir istisna kirmizidir.
SANDBOX_SKIP := ^Test(Redline|SecretScan|PrePush|Heartbeat|BackupShip)_|^TestEveryNamedTestExists
check-sandbox: require-db-env
	go vet -tags sandbox ./...
	go run honnef.co/go/tools/cmd/staticcheck@2025.1.1 -tags sandbox ./...
	go test -race -count=1 -timeout=20m -tags sandbox -skip '$(SANDBOX_SKIP)' $(SANDBOX_TEST_PKGS)

## test-short: gelistirici ic dongusu — SIMULE EDILEN GUN + BCRYPT ORNEKLEMI atlanir
# NEDEN IKI HEDEF VAR. Olculdu (-race -count=1, tek makine). Sayilar ARALIKTIR;
# makine yukuyle oynayan tek sey uyku DISINDAKI her seydir:
# ⚠️ ASAGIDAKI SAYILAR DUVAR SAATIDIR (/usr/bin/time -p, ucer kosu), PAKET
# SURELERININ TOPLAMI DEGIL. Bu ayrim onemli: bu blok bir sure "~300 sn" diyordu ve
# o rakam `go test` ciktisindaki paket surelerinin TOPLAMIYDI (ayni agacta 254,5 sn)
# — paketler paralel kostugu icin duvar saati bunun yarisindan az. Bagimsiz bir
# ⚠️ VE HER SAYI BIR YUK KOSULUYLA BIRLIKTE YAZILIR. Dar, tek makineden alinmis
# bir bant bu repoda UC KEZ yanlis cikti: bagimsiz denetciler ayni hedefte
# 92-112 sn, 115,73 sn ve 120,6/149,3/145,6 sn olctu. Sebep makine durumu, kod
# degil — bu yuzden bant artik IKI kosulda olculuyor ve kosul da yaziliyor.
#   make test        113-115 sn BOS MAKINE   (bes kosu: 113,3 / 113,4 / 113,8 /
#                                             114,7 / 114,9)
#                    120-121 sn 4 CEKIRDEK MESGUL (iki kosu: 120,5 / 121,1)
#                    bagimsiz olcumler: 92-112 · 115,7 · 120,6-149,3
#                    236-242 sn YEDI YABANCI KONTEYNER CALISIRKEN — 🔴 BU SATIR
#                       BANDIN KENDI KURALININ IHLALINDEN DOGDU. Bagimsiz bir
#                       denetci 238,26 sn olctu ve bu sayi 92-150 bandina HIC
#                       uymuyordu; kural ("her sayi bir yuk kosuluyla yazilir")
#                       yazilmisti ama bu kosul yazilmamisti. Yeniden olculdu
#                       (2026-08-19, 16 cekirdek, load avg 2,55, ayni anda 9
#                       konteyner calisiyor — 7'si bu repoya AIT DEGIL):
#                         make test ................. 242,40 sn
#                         go test -race -v ./... .... 236,61 sn
#                       ve ucu de ayni yerde: 236-242.
#                    ⚠️ SEBEP YENI IS DEGIL, OLCULDU: 00021'in testlerinin hepsi
#                       0,04-0,30 sn. Yuk DB'ye biniyor — ayni kosumda .env'siz
#                       (yani DB testleri atlanarak) 90,88 sn, bos makinede
#                       DB'li tam kosum 113-115 sn, yuklu makinede 236-242 sn.
#                       Yani buyuyen sey CPU'da gecen sure degil, Postgres'e
#                       gidip gelen testlerin suresi; yabanci konteynerler ayni
#                       docker daemon'ini paylasiyor.
#                    -> makine durumuna gore 92-242 sn araliginda gorulur;
#                       bant bir HEDEF degil, bir gozlem kaydidir.
#                                   84,7-138 sn idi; M6-01 B fazi bcrypt getirdi.
#                                   Gunun ~31 sn'si time.Sleep'tir (ADR 0026
#                                   oncesi ~62 sn; practice turu kalkinca ilk
#                                   bekleme de kalkti): ADR 0006
#                                   debounce'u SUNUCU saatiyle olcer, yani ayni
#                                   kisinin ardisik tap'leri gercek zaman ister ve
#                                   sikistirilamaz. (Gun testi tek basina
#                                   62,9-64,3 sn idi; 2026-10-04: 31,2 sn.)
#   make test-short  51-74 sn GOZLENEN ARALIK — bant bir HEDEF degil, `make test`
#                    icin oldugu gibi bir GOZLEM KAYDIDIR. Yuk arttikca dogrusal
#                    buyuyor ve makine durumu tek degiskendir:
#                      bos makine       50,9 / 51,4 / 51,9 sn
#                      4 cekirdek mesgul 54,9 / 57,0 / 57,0 sn
#                      8 cekirdek mesgul 73,6 sn
#                      bagimsiz denetci  69,9 / 70,6 / 74,2 sn  (8-cekirdek koluyla
#                                                                birebir ortusuyor)
#                    ⚠️ Bu sayi bu gorevde UC KEZ dar yazildi ve UC KEZ tutmadi
#                    (37-41 -> 50-57 -> 55-62). Dorduncusunu yazmamak icin artik
#                    tek bir dar bant degil GOZLENEN ARALIK yaziliyor.
#                    156 sn idi; M6-01 B fazi once 37-41 sn'ye indirdi, sonra
#                    kendi denetim turlari geri ekledi. 14. turda 66-67 sn'ye
#                    cikmisti; iki degisiklik geri getirdi: (a) flood tablosu
#                    artik adres butcesini ROTA BASINA degil BIR KEZ yakiyor
#                    (tavan 200 -> 3000 oldugu icin ~15000 istek ~3000'e indi),
#                    (b) sahte-DB'li ve KANITLAMAYAN unlookupable testi silindi
#                    (~10,7 sn, yerine gercek Postgres'li ikizi).
#
# ⚠️ -short SUITTE TAM DORT SKIP URETIR, ve dordu de burada ADIYLA sayilir. Sayiyi
# dogrulayan komut: `GOFLAGS=-v make test-short | grep -c -- "--- SKIP:"` -> 4.
# (ORTAM BICIMI: `make test-short GOFLAGS=-v` komut satiri degiskenidir, RACE_OPT_OUT'un
# `+=`'ini ezer ve o kosu yalnizca yavaslar. Olculdu: ortam bicimi ekler, komut satiri duser.)
# Besinci bir skip eklenirse bu yorum da guncellenmelidir (M5-09'da bu blok
# uc zamanlama sayisini tasiyordu; ayni standart).
# 🔴 BU SAYI "UC" DIYORDU VE YANLISTI — M8-01'de olculdu (2026-08-15): dorduncu
# skip TestAuthenticate_TimingDoesNotCountTheCandidates'ti, yani listede adi HIC
# gecmeyen bir test. M8-01'in getirdigi bir skip YOK (yeni testlerin hicbiri
# testing.Short okumuyor); sayi zaten bayatti. Ayni sinifin ikinci vakasi: bu blok
# "iki yapisal test" derken de yanlisti ve o da duzeltilmisti.
#   1. TestSeedDB_ADayAtKFStJulians (internal/handler/day_db_test.go) — simule
#      edilen gun; ~31 sn'si gercek time.Sleep (ADR 0026 oncesi ~62).
#   2. TestAuthenticate_TimingIsFlat (internal/adminauth/manager_timing_test.go) —
#      YALNIZ bcrypt DUVAR SAATI ORNEKLEMI (5 kol x N cost-12 karsilastirma).
#   3. TestPanelE2E_TimingIsFlatOverHTTP (internal/handler/adminlogin_db_test.go) —
#      ayni olcumun HTTP + gercek Postgres uzerindeki ikizi (4 hucre x 2 giris).
#      2. ve 3. M6-01 B fazinda eklendi; -race altinda bir cost-12 karsilastirma
#      ~11 sn.
#      🔴 YUKUMLULUK 2 ATLANMIYOR — ve bu cumle bir sure YANLISTI, o yuzden
#      simdi UC yapisal test sayiyor, iki degil. -short'ta kosanlar:
#        a. TestAuthenticate_DummyIsReallyRun            (kukla KOSUYOR)
#        b. TestCost_MatchesTheDummyDigest
#           + TestSeedDigests_UseTheDeclaredCost         (DOGRU COST'ta)
#        c. TestAuthenticate_OverLongPasswordStillPaysBcrypt
#           (>72 BAYTLIK parola + BILINEN aday da tam bedeli oduyor)
#      ⚠️ (c) 8. turda EKLENDI ve eksikligi bir guvenlik denetcisi olctu: 6. tur
#      53x'lik bir zamanlama kehanetini kapatti ama onu YALNIZ duvar saati
#      testleriyle pinledi ve ayni turda ikisini de -short'tan cikardi. Denetci
#      duzeltmeyi geri cevirip `go test -short ./...` kostu: 14/14 YESIL, delik
#      ACIKKEN. Urun korumasizdi degil (commit kapisi tuttu) ama ic dongu kordu ve
#      bu blok tersini soyluyordu. (c) cost-4 fixture kullanir: durust
#      karsilastirma ~1,4 ms, bozuk dal ~66 ns -> dort buyukluk mertebesi pay,
#      duvar saati ornegi GEREKMEZ.
#      Atlanan yalnizca ISTATISTIKSEL ornektir; (a)-(c) olcum degil TAM kontrol.
#   4. TestAuthenticate_TimingDoesNotCountTheCandidates
#      (internal/adminauth/manager_timing_test.go) — 2.'nin COK ADAYLI kolu: her
#      kol sekiz cost-12 karsilastirma oduyor, yani ayni duvar saati ornegi. Bu
#      satir M8-01'de EKLENDI cunku test vardi ve listede yoktu (yukaridaki
#      duzeltme notu).
#   t.Parallel()     ELENDI         paketin tum ust duzey testlerine eklendi;
#                                   art arda UC kosu, UC FARKLI testte kirmizi.
#                                   Koku tek: bu testler AYNI seed'li plakete
#                                   dokunuyor ve her tap last_ctr+1 okuyor, yani
#                                   paralel kosuda sayaci baskasi ilerletince tap
#                                   REPLAY sayilip reddediliyor. Biri §4.4
#                                   (kirmizi cizgi) testini OLMAYAN bir ihlalle
#                                   kizartti — yanlis alarm ureten bir kurulum.
# VARSAYILAN DEGISMEDI: CI hala `make check` -> `make test` kosar. Bu repoda
# "atlanan bir test gecmis sayilmaz" yazili bir derstir (M5-06 md.4: CI `make
# css` kosmadigi icin iki test DAIMA skip ediyordu). -short yalnizca ELDE, ic
# donguda kullanilir; zincirin gercekten kosuldugu yer `make test`tir.
test-short: require-db-env
	go test -race -count=1 -short ./...

## cover: kapsam raporu
# -timeout is test's, for test's reason: the same suite with the same flags (RACE_OPT_OUT) and coverage
# on top. Go's default 10m is below one package already: internal/db took 629.4 s under `make test` on
# the runner (run 42205205628), without coverage.
cover: require-db-env
	go test -race -coverprofile=coverage.out -timeout=30m ./...
	go tool cover -func=coverage.out | tail -1

## lint: vet + staticcheck
# The second vet compiles the plan seed behind its build tag (make seed-shifts) in CI; nothing runs it there.
lint:
	go vet ./...
	go vet -tags planseed ./internal/domain/shifts
	go run honnef.co/go/tools/cmd/staticcheck@2025.1.1 ./...

## fmt: gofmt + templ fmt
fmt:
	gofmt -w -s $$(find . -name '*.go' -not -name '*_templ.go' -not -path './.tools/*' -not -path './.claude/*')
	$(TEMPL) fmt .

## check: CI'nin calistirdigi her sey
# SIRA OLCULDU, VARSAYILMADI (2026-08-07, kullanici karari; M6-04 9. tur):
#   fmt -> gen   `templ fmt` .templ KAYNAGINI bicimlendirir. Once bicimlendirip
#                SONRA uretmek, uretilen dosyanin daima commit'lenen kaynakla
#                eslesmesini saglar; ters sirada bicimlendirme kaynagi uretimden
#                sonra degistirebilir ve _templ.go bayat kalir.
#   gen -> test  bayat uretimle test kosulmasin diye.
#   Olculdu: sqlc ciktisi zaten `gofmt -s` temiz (gofmt -l -s internal/store/ -> bos).
#   ⚠️ BU BLOK BIR SURE "ve `templ fmt` bugun hicbir .templ'i degistirmiyor, yani bu
#   sira bugun ek bir fark uretmiyor" DIYORDU. 2026-08-12'de yanlis cikti: M6-09 faz
#   B'nin policies.templ'i `templ fmt` ile degisiyordu (changed=1), yani `check`
#   kaynagi degistirip son adimda kendi degisikligine takiliyordu. Sira DOGRU oldugu
#   icin tutuyor -- fmt once kosuyor, uretim ondan sonra -- ama "bugun fark
#   uretmiyor" bir GOZLEMDI ve bayatladi. Yazilmasi gereken kalici cumle: bu sira
#   formatlayicinin kaynagi degistirdigi durumda DA dogru sonucu verir; degistirdigi
#   gun `git diff --exit-code` haber verir, ki 2026-08-12'de tam olarak bu oldu.
#
# NEDEN `gen` BURADA (M6-04 9. tur, KAPSAM GENISLEMESI, kullanici karari 2026-08-07):
# `check` bugune kadar `gen` KOSMUYORDU, ama son adimi "uretilen dosyalar commit
# edilmis mi" diye kontrol ediyordu -- yani hicbir zaman uretmeden dogruluyordu.
# Olculdu: bir .templ degistirilip `make gen` atlanirsa, bayat bir _templ.go ile
# `make check` VE CI yesil kaliyordu ve urun eski markup'i render ediyordu.
# MALIYET OLCULDU -- VE ILK SAYIM YANILTICIYDI, o yuzden kosuluyla birlikte yazili:
#   make gen, sicak onbellek, ayni oturumda   3,34 sn (bir kez) · 9,39 / 13,75 / 14,89 sn (uc kosu)
#   make fmt gen, soguk onbellek              27,86 sn
# Fark araclarin kendisidir: templ ve sqlc `go run <mod>@surum` ile kosuyor, yani
# Go'nun derleme onbellegi bosaldiginda ikililer yeniden derleniyor. Ilk raporlanan
# 3,34 sn EN SICAK okumaydi ve tek basina yanilticiydi; planlanacak sayi ~10-15 sn.
# Cikti DETERMINISTIK (iki ardisik kosunun birlesik shasum'i ayni) ve temiz agacta
# ek diff yok -- yani `git diff --exit-code` sahte kirmizi vermiyor (olculdu).
check: fmt gen lint test
	@git diff --exit-code || { echo "gen/fmt ciktisi commit edilmemis"; exit 1; }

## audit: guvenlik denetimi — IKI TARAMA DA KOSAR, ikisinin de cikisi raporlanir
# 🔴 IKI TARAMA BIRBIRINDEN BAGIMSIZ KOSAR, VE BU BIR HATA DUZELTMESIDIR (2026-08-14).
# Onceki hali iki ayri recipe satiriydi; make bir satir sifirdan farkli donunce DURUR,
# yani govulncheck kirmiziyken `./scripts/redline-check.sh` HIC KOSMUYORDU. Olculdu:
# `make audit` exit 2, ve ciktinin tamaminda "redline"/"mekanik tarama" gecmiyor (0
# esleme) -- kirmizi cizgi taramasinin sonucu hicbir yerde yok.
#
# BUNU TEHLIKELI YAPAN SEY BILINEN KIRMIZI: govulncheck bugun T31 yuzunden zaten
# kirmizi (go1.26.5 -> 1.26.6, kullanicinin isi). "make audit zaten kirmizi"
# aliskanligi, ikinci taramanin hic calismadigini gizliyordu -- yani bir guvenlik
# aginin sessizce kapali olmasi, agin kendisinden daha buyuk bir sorun.
#
# TEK SHELL, IKI CIKIS, BIRLESIK SONUC. Recursive make yerine tek recipe secildi:
# `$(MAKE)` cagrisi her tarama icin bir alt-make surecidir ve `-` onekiyle yazilan
# `-$(GOVULNCHECK)` sonucu YUTAR (make yalnizca uyarir), yani ikisi de raporlanan
# bir cikis vermez. Burada iki cikis da degiskene alinir, ikisi de BASILIR, ve
# recipe ikisinden biri sifir degilse basarisiz olur -- bilgi kaybi yok.
#
# Tek tarama ayri kosulacaksa: `./scripts/redline-check.sh` (tek basina exit 0
# vermeli) ya da `$(GOVULNCHECK) ./...`.
#
# 🔴 VE OZET SATIRI "ATLANDI"YI "TEMIZ"DEN AYIRIR (2026-08-14). Ilk hali yalnizca
# cikis kodunu basiyordu; rg kurulu degilken redline-check `exit 0` verdigi icin
# ozet "redline-check exit=0" diyor ve make yesil doniyordu -- yani KOSMAYAN bir
# taramayi TEMIZ gibi raporluyordu, ustelik basligi "iki tarama da kosar" diyen bir
# hedefte. Script artik o durumda 2 donuyor ve burada AYRI bir kelimeyle basiliyor.
audit:
	@vuln=0; red=0; \
	echo "--- govulncheck ---"; $(GOVULNCHECK) ./... || vuln=$$?; \
	echo "--- redline-check ---"; ./scripts/redline-check.sh || red=$$?; \
	redword="exit=$$red"; \
	if [ $$red -eq 2 ]; then redword="SKIPPED(scan could not run) exit=2"; fi; \
	echo ""; \
	echo "audit: govulncheck exit=$$vuln - redline-check $$redword"; \
	test $$vuln -eq 0 && test $$red -eq 0

## hooks: git kancalarini bu depoya bagla (pre-push = R7d sir taramasi) — klon basina bir kez
# 🔴 M10 F0-5 (Olay A-0): depo PUBLIC, yani push bir yayindir; CI'daki R7d sizintiyi
# ancak push'tan SONRA gorur. scripts/git-hooks/pre-push ayni desenleri
# (scripts/secretscan.sh) gonderilecek araligin EKLENEN satirlarina yayindan ONCE
# uygular. core.hooksPath depo-yerel bir ayardir ve klonla gelmez; bu yuzden hedef.
# ⚠️ SAYILMIS SINIR: yol CALISMA AGACINA goredir. Kancayi tasimayan eski bir commit
# checkout edilip oradan push edilirse git kancayi BULAMAZ ve push'u sessizce gecirir;
# `git push --no-verify` de atlar. Ikinci ag CI'daki redline-check R7d'dir.
# ⚠️ PUSH'U UZAGIN ADIYLA YAP (olculdu, 3. tur). Kanca araligi `--remotes=<ad>` ile
# hesaplar: `git push -u origin <dal>` origin/* izleme ref'lerinin zaten tasidigi
# gecmisi disarida birakir. URL ile ya da yeni bir uzaga ilk push'ta izleme ref'i
# yoktur, aralik TUM gecmistir ve gecmisteki Olay A-0 satirlari yuzunden kanca exit 1
# verir — o durumda gecmis gercekten yayinlanacaktir. Dogru yol: uzagi adla ekle,
# `git fetch <ad>`, sonra `git push -u <ad> <dal>`. Izleme ref'leri bayatsa once fetch.
hooks:
	git config core.hooksPath scripts/git-hooks
	@echo "hooks: core.hooksPath=$$(git config --get core.hooksPath)"

.PHONY: help tools gen templ sqlc css up down dev build build-sandbox check-sandbox migrate migrate-down \
        migrate-status migrate-new seed restore-check migrate-prod-roles-check migrate-prod-roles-variants migrate-prod-roles-opsblocks db-reset simulate-day seed-timesheets sandbox-local sandbox-local-run sandbox-local-flow sandbox-local-oauth sandbox-local-app sandbox-local-seed test test-short \
        cover lint fmt check audit hooks require-db-env android android-test
