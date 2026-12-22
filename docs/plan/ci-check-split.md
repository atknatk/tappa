# CI-SPLIT — `check` işini iki paralel işe bölmek (öneri kartı)

> **Durum:** uygulandı, dal `ci-split-work` (2026-12-22; P2 + P3 entegrasyon dalından birleştirildi). İş akışı farkı ve
> testlerin farkı denetçi onayı bekler; ölçüm kriteri (madde 4: üç yeşil koşu, medyan) ilk koşuyla başlar. Canlı durum yalnız
> [state.md](state.md)'dedir. Uygulama notu: `gates`'in limiti 40 dk (`2:00 + ~8:00 + 20:00 + ~3:00 = ~33:00`); `check`
> 55'te kaldı (yalnız `make check`: 38:15); Go sürümü iş akışı düzeyinde `GO_VERSION`'da (madde 3'ün seçeneği).
>
> **Bağımlılık:** CI verimliliği P2 (android değişiklik kapısı) ve P3 (Go önbelleği) önce entegre edilir; bu kartın ölçümü
> sıcak önbellek üstünde yapılır, aksi hâlde iki iş de soğuk derlemeyi iki kez öder.

## Neden

Ölçüm (2026-12-20/21, 24 saatte 48 `ci` koşusu; başarılı koşular): `check` ortalama 29,4 dk, bunun 22,1 dk'sı `make check`, 3,8 dk'sı
`make check-sandbox`, 1,7 dk'sı `make audit`, 0,2–0,3 dk'sı `make restore-check`; kurulum (checkout, Go, rg/awk, Tailwind + CSS,
Postgres, migrate, seed) ~2–2,5 dk. Bu adımlar tek işte **sırayla** koşar; `make check`'ten sonraki ~6 dk paralel koşabilir.

Kuyruk süresi ~0'dır (ölçüldü). Depo public; standart runner dakikası faturalanmaz (hesabın faturalama sayfasıyla doğrulanır). Asıl
maliyet **duvar süresidir**: her ajan ve entegrasyon adımı bir yeşil koşuyu bekler.

## Bölüm

İki iş, aynı iş akışında (`name: ci`), aynı tetik ve aynı `concurrency`:

| İş | Adımlar (bugünkü adlarıyla) |
|---|---|
| **`check`** (ad korunur) | Checkout · Set up Go + Go önbelleği (P3'ün restore/save'i) · Install ripgrep and three awks · Fetch Tailwind CLI (`make tools`) · Build the stylesheet (`make css`) · Pre-pull Postgres · Start Postgres (`make up`) · Apply the schema (`make migrate`) · Load the demo fixture (`make seed`) · **`make check`** (fmt + üretilen dosya kontrolü + vet + staticcheck + `go test -race`) |
| **`gates`** (yeni) | Checkout · Set up Go + Go önbelleği · Install ripgrep and three awks · `make tools` + `make css` (sandbox derlemesi `web/static/css/app.css`'i gömer; dosya commit edilmez) · Pre-pull Postgres · `make up` · `make migrate` (`check-sandbox` `require-db-env` ister; seed gerekip gerekmediği uygulamada ölçülür) · **`make check-sandbox`** · **`make restore-check`** (docker; kendi iki konteyneri, `make up`'a dokunmaz) · **`make audit`** (govulncheck + redline) |
| `android` | değişmez (P2'nin kapısıyla) |

- `make audit` bugün `if: ${{ !cancelled() }}` ile `make check` kırmızıyken de koşar (sır kapısı test durumuna bağlı değildir, M10
  F0-5). Ayrı işte bu kendiliğinden korunur; `gates` içinde adımlar arasındaki `!cancelled()` korumaları aynen kalır.
- Önbellek: iki iş aynı anahtarı okur. Kaydetmeyi yalnız `check` yapar (ikisi aynı anda aynı anahtara yazmaya çalışmasın; ikincisi
  "already exists" uyarısı verirdi).

## Değişmesi gereken testler ve metinler

1. **`cmd/tappa/citimeout_test.go` → `TestCITimeouts_TheJobOutlastsEveryGoAlarm`** (ve `parseCITimeouts` / `ciTimeoutViolations`).
   Bugün `ciJobTimeoutRE` (dört boşluklu `timeout-minutes:`) `ci.yml`'de **tam bir** satır ister ("want the one job's") ve mutasyon
   tablosunda *"a second job's limit"* satırı ikinci bir iş limitini açıkça reddeder. Yeni biçim: Go koşan her işin (`check`,
   `gates`) **kendi** tek limiti vardır ve test limiti iş adına göre okur:
   - `check`'in limiti `make test`'in `-timeout`'u (30 dk) + `make check`'ten önceki kurulum + en yavaş paketin çevresi üstünde;
     bugünkü toplam yorumu (`# N:15 at worst for make check, + ~8:00 for the sandbox step = ~M:15, under J.`) sandbox payını
     kaybeder.
   - `gates`'in limiti `make check-sandbox`'ın `-timeout`'u (20 dk) + sandbox adımının sıradan süresi + kurulum + audit ve
     restore-check payı üstünde, kendi toplam yorumuyla.
   - Mutasyon tablosu her iki iş için satır taşır (limit kaldırıldı, Go alarmının altına indirildi, toplam yorumu bayatladı); "bir
     işte ikinci limit" ve "`make restore-check` dışında adım limiti" retleri kalır (restore-check adımı `gates`'e taşınır).
   - Sabitler (`ciAroundTheSlowestPackage`, `ciSandboxStepOrdinary`, `ciBeforeMakeCheck`, `ciMakeCheckOrdinary`) işe göre ayrılır.
   - `android` işinin yorumu (*"NO timeout-minutes KEY: cmd/tappa's CI-timeout test allows exactly one"*) "Go koşan iş başına bir"
     olarak düzeltilir; android yine limitsizdir.
2. **`cmd/tappa/sandboxbuild_test.go` → `TestCI_RunsVetAndTestWithTheSandboxTag`.** `make check` ve `make check-sandbox`'ı adım
   sayısıyla arıyor (1'er). Sayım aynı kalır; test ayrıca hangi işte durduklarını sabitler (`make check` → `check`, `make
   check-sandbox` → `gates`).
3. **`cmd/tappa/deployregistry_test.go` → `TestPackaging_TheBuildPullsItsBaseImageThroughHarborByDigest`.** `go-version:
   "<sürüm>"` satırının `ci.yml`'de **tam bir kez** geçmesini ister (testlerin koştuğu Go = imajın derlendiği Go). İki Go işi iki
   `setup-go` demektir. Seçenek: sürüm iş akışı düzeyinde tek bir `env` değerinde durur ve her `setup-go` onu okur; test o tek satırı
   ve her `setup-go`'nun ondan okuduğunu sınar. Kural (tek karar noktası) korunur, biçimi değişir.
4. **`scripts/redline-check.sh`** (~1736. satır): `ci.yml`'nin sırasını anlatan yorum (`make up -> migrate -> seed -> check -> audit`)
   iki işe göre yeniden yazılır.
5. `ci.yml` başlığı ve `concurrency` yorumu iki işi anar.

## Zorunlu check adları ve deploy kapısı

- **Ölçüldü (2026-12-21):** `main`'de branch protection **yok** (`GET …/branches/main/protection` → 404); tek ruleset bir etiket
  kuralıdır (T140); yani bugün GitHub'da zorunlu bir status check adı yoktur. Kapı iki yerdedir: `deploy.yml`'nin `workflow_run`'ı
  `ci` **iş akışının** `conclusion == success`'ine bakar (iş adına değil) ve koordinatörün "yeşilsiz birleştirme yok" kuralı. İki işten
  biri kırmızıysa `ci` kırmızıdır; bölüm kapıyı değiştirmez. `deploy.yml`'ye dokunulmaz.
- Test işi **`check` adını korur**: koşuları `jobs[] | select(.name=="check")` ile okuyan yoklama betikleri ve önceki ölçümler
  karşılaştırılabilir kalır. Yeni iş `gates`.
- İleride branch protection açılırsa zorunlu check'ler **`check`, `gates`, `android`** olur (üçü de her koşuda rapor verir; P2'nin
  kapısı işi değil adımları atlar).

## Beklenen tasarruf

- Duvar süresi: bugün ~29 dk → `check` ≈ kurulum ~2,5 + `make check` ~22 ≈ **~24–25 dk**; `gates` ≈ kurulum ~3 + sandbox 3,8 +
  restore 0,3 + audit 1,7 ≈ ~9 dk, paralel. **Kazanç ~4–5 dk/koşu (~%15–17).**
- İş-dakikası: +~3 dk/koşu (ikinci kurulum + ikinci Postgres).
- Asıl büyük kazanç sonraki adımdadır (ayrı kart, ölçümden sonra): `go test`'in kritik yolu `internal/db`'dir (628–974 sn); onu ayrı
  bir işe almak `check`'i ~15 dk'ya indirir. Bu kart onu yapmaz.

## Riskler

- **Eşzamanlı iş sınırı.** Koşu başına iş sayısı 2 → 3. Bugün 6–7 koşu aynı anda (her ajanın kendi dalı) → 18–21 iş; Free plan
  sınırı 20 eşzamanlı iştir (hesabın planıyla doğrulanır). Sınır aşılırsa iş kuyruğa girer ve kazanç kuyrukta kaybolur. Ölçülür.
- **İki Postgres, iki kurulum:** flake yüzeyi (Docker Hub aynası, `make up`) iki katına çıkar.
- **Gizli bağımlılık:** `make check-sandbox` ya da `make audit` bugün `make check`'in ürettiği bir şeye (templ/sqlc çıktısı, CSS,
  derleme önbelleği) dayanıyorsa ayrı işte kırılır. `gates` kendi `make css`'ini koşar; templ ve sqlc çıktıları commit edilir. İlk
  koşu bunu ölçer.
- **Testlerin yeniden yazımı:** üç test (yukarıda) ve onların mutasyon satırları; yanlış genelleme bir kapıyı sessizce gevşetebilir —
  denetçi önce testlerin farkını okur.

## Kabul kriterleri

1. `ci.yml`'de üç iş: `check`, `gates`, `android`. Bugünkü `check`'in her adımı iki işten **tam birinde** durur; yalnız kurulum
   adımları (checkout, Go + önbellek, rg/awk, Tailwind + CSS, Postgres) ikisinde de vardır. Adım listesi farkı kartın tablosuna eşittir.
2. Yukarıdaki üç test yeni biçimi sınar ve mutasyon satırları iki iş için de kırmızı verir; `android` limitsiz kalır.
3. `deploy.yml` değişmez; `deploy*` testleri ve sır yerleşimi kuralı (`secrets.*` yalnız adımın kendi `env:`'inde) yeşil; yalnız
   birinci parti action'lar, mevcut pin kuralıyla.
4. Kendi dalında **üç yeşil koşu**: duvar süresinin medyanı ve iş-dakikası raporlanır; bugünkü taban (P2+P3 entegre edildikten sonraki
   paylaşılan dal koşuları) ile karşılaştırılır. Medyan kazanç < 3 dk ise kart kapanmaz, geri alınır.
5. Bilerek kırmızı yapılmış bir `make audit` (dalda, tek koşuluk deneme) `ci`'yi kırmızı yapar ve `check` yeşilken de raporlanır.
6. Rehber metinleri güncel: `ci.yml` başlığı, `android` işinin yorumu, `redline-check.sh`'nin sıra yorumu.

### Ölçüm kaydı (2026-12-22)

- **Madde 4 (süre):** dalın ilk yeşil koşusu `8aa17453`, koşu **50968977163**: duvar süresi **20 dk**; iş süreleri `check` 20 dk,
  `gates` 8 dk, `android` 2 dk. Taban (P2+P3 entegre edildikten sonraki paylaşılan dal koşuları) medyanı **27,6 dk**. Madde 4'ün üç
  yeşil koşu medyanı için iki koşu daha gerekir; bu kayıt yalnız birini ölçer.
- **Madde 5 (bilerek kırmızı denetim):** tek koşuluk deneme dalı `ci-split-redtrial`, `f25c3a52` (`internal/zzredtrial/doc.go`'da
  R1'i tetikleyen bir sözcük; `8aa17453`'ün üstünde), koşu **50979018024**: `gates` = **failure**, `check` = **success**, `android` =
  **success**, koşunun sonucu **failure** — `deploy.yml`'in `workflow_run` kapısı başarılı `ci` ister, yani deploy başlayamaz. Kırmızı
  denetim `check` yeşilken de `ci`'yi kırmızı yapıyor; madde 5 sağlandı. Deneme dalı silindi; kodu `ci-split-work`'e girmedi.
