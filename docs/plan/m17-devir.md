# M17 devir notu — işi başka bir oturumda sürdürmek

> **Tarih:** 2026-12-13. Canlı durum yalnız [state.md](state.md)'dedir; bu not devralan oturumun ilk saatini kısaltır,
> durumu tekrar etmez. Plan: [m17-ik.md](m17-ik.md) · kararlar: [ADR 0052](../adr/0052-ik-modulu.md) · açık sorular:
> [open-questions.md](open-questions.md) (Q60–Q84).

## 1. Kaynak belgeler repoda YOK — önce bunlar

- İki belge: **HR-REF** (*HR Processes Reference*, §0–§5) ve **PAGES** (*Shifts & Work Hours Pages — Build Spec*, §A–§D).
  Kartlar onlara bölüm numarasıyla atıf yapar (*"HR-REF §4.7/10"*, *"PAGES §A.13"*); kabul vakaları PAGES §D'nin kimlikleridir
  (`SH-01`, `WH-06` …).
- Kullanıcı ikisini devralan makineye **checkout'un dışına** koyar (ör. ev dizininde ayrı bir klasör). Depo **public**:
  belgeler commit edilmez, metinleri repoya yapıştırılmaz, müşteri adı yazılmaz. Testler yalnız vaka kimliği ve değer taşır.
- Faz A'nın kartları tam yazıldı; **Faz B–F'de yalnız kart listesi var** (ID, başlık, tek satır kapsam, kaynak bölümleri,
  D testleri). Her fazın ilk işi listeyi bu belgelerle ayrıntılı kartlara çevirmektir — belgeler olmadan yapılamaz.

## 2. Nerede kaldık (2026-12-13)

- Dal: **`claude/ecstatic-goodall-u9wq6y`**. `main`'e birleştirme yok: `main` üretime deploy eder ve birleştirme kullanıcının
  deploy kararıdır (CLAUDE.md §10).
- **Faz A** (14 kart): done 01, 03, 05, 08, 09, 10, 49, 50, 51 (2026-12-14), 04 (2026-12-15), 07 (2026-12-19), 06 ve 11 (2026-12-20) · deferred 02 · **Faz A bitti** (CI 50564282850; `main`'e alınmadı: kişisel veri kapısı, M16-61/Q13). Sıradaki: **Faz B — M17-12**.
- **Faz B** (8 kart + M17-23'ün etiket kolu): **Faz B bitti** (2026-12-21, M17-19; CI 50925793356 `72076967`'de yeşil; `main`'e
  alınmadı — Faz A'nın kapısı ve kullanıcı adımları `state.md`'de). Sıradaki: **Faz C'nin kapanışı — M17-26**, sonra Faz D.
- **Faz C** (7 kart): **Faz C bitti** (2026-12-22, M17-26; CI 50938315880 `1f14b855`'te yeşil; `main`'e alınmadı — aynı kapı ve
  kullanıcı adımları `state.md`'de). Sıradaki: **Faz D** — açılışta kartlar ayrıntılanır ve Faz D'nin ADR'si açılır; ilk kart
  **M17-27** (parity motoru, saf); başta açılan soru: reddedilen iznin gerekçesini (`leave_steps.reason`) kim görür.
- **Yayın engeli (kalktı, 2026-12-14):** M17-49 ile M17-50 aynı deploy'da çıkar — ikisi de bu dalda done.
- **Bloklayanlar:**
  - ~~Q84 (ops kararı) → M17-04~~ cevaplandı (a), M17-04 done; betik değişikliği `ops-scoped-leave-work` @ `d29b36d5`'te yapıldı (2026-12-22, birleştirilmedi); üretim koşusu (önce Q84'ün dört genişletmesine onay) ve ölçümü kullanıcıda;
  - M17-02 (üretimde salt okuma ölçümü; kullanıcı koşar) → Faz A `main`'den önce;
  - Q79 (veri sahipliği D1–D6) → Faz F; Q63 → M17-18; Q64 → M17-33/37; Q69 → M17-24/38; Q70 → M17-22; Q73, Q74 → M17-32;
    Q76 → M17-29; Q77 → M17-21. Q68 bloklamaz (M17-04 öneriyle ilerler). Q71, Q72 M17 dışı.
- Fazlar ve kart sayıları: A 14 · B vardiya planı 8 · C izin 7 · D Work Hours ve tek hesap yolu 11 · E fazla mesai 4 ·
  F entegrasyon 7 (toplam 51).

## 3. Çalışma şekli — özet

Asıl metin: CLAUDE.md §10, [README.md → Çalışma modu](README.md), skill `tappa-next`.

- Ana oturum iş yapmaz, organize eder. Kart başına: yapıcı alt ajan (`opus`) → ayrı **üçüncü göz** kabul kriterlerini denetler →
  kartın *Mercek* sütunu **iki** ise ayrıca `tappa-security-auditor` → bulgular düzeltilir → **yeniden** denetim → onay →
  commit (`type(scope): özet`, İngilizce) + push → `state.md` (ŞU AN satırı, ledger, oturum notu).
- Kullanıcıya sorular **AskUserQuestion** ile. Kart ile kaynak belge çelişirse belge geçerlidir; CLAUDE.md §4'e değiyorsa dur ve sor.
- CLAUDE.md yalnız kullanıcı onayıyla değişir; yapıcının önerdiği satır kullanıcıya sorulur, ayrı `docs(claude): …` commit'i olur.
- Tam `-race` takımı kart başına **bir kez**, commit'ten önce; turlarda yalnız değişen testler (`-run`) ve saniyelik kapılar
  (gofmt, build, `scripts/redline-check.sh`). CI her push'ta tamını koşar.
- Faz başında: kart listesini ayrıntılı karta çevir (Faz A kartları örnektir), önceki fazın ölçümleriyle düzelt, düzeltmeyi
  tarihli blokla yaz; ADR 0052'nin K1–K6 kararlarını ve Ç1–Ç7'yi koru.

## 4. Bu oturumdan dersler

- **Migration numarası:** seçmeden önce bütün uzak dalların en yüksek dosyasını ölç (`git ls-remote --heads origin`, eksik uçları
  çek). Bu dal 00133'tedir.
- **Kod üretimi:** şema bir tablonun sütununu değiştirdiğinde de `internal/store/models.go` değişir — `make gen` ve `sqlc diff`
  çıkışı 0 olmalı (M17-49'da atlandı, denetim yakaladı). sqlc'nin wasm derlemesi bir ortamda panikledi; o durumda
  `CGO_ENABLED=1 go build -tags pgquery_cgo` ile derlenmiş sqlc kullanılır.
- **PostgreSQL sürümü:** tam takım PG17 ister (`make up`, `postgres:17-alpine`). PG16'da bilinen ortam kırmızıları: `MAINTAIN`
  yetkisi (`TestPrivCatalog_*`, `TestTriggerExecute00061_*`), düşürülmüş sütun ACL'i (`TestTransactions00088_*`), 00032'nin PG17
  koruması (`TestOperator00032_*`).
- **Paralel denetim:** her denetçi kendi geçici kümesini ve kendi portunu kullanır; `pg_ctl start` başarısızsa durur, başka bir
  dinleyiciye betik koşmaz (M17-10 olayı). Mutasyonlar `go test -overlay` ile ya da yalnız denetçinin DB'sinde yapılır ve hash
  kontrolüyle geri alınır; izlenen dosya değişmez.
- **Denetimin en çok yakaladığı:** kabul maddesini "ölçen" testin mutasyonda yeşil kalması. Yapıcı brief'i her yeni kontrol için
  bir mutasyon ister; denetçi brief'i en az birkaçını kendisi dener.

## 5. Kartlara yazılmamış küçük işler (backlog)

- ~~`internal/db/appendonly_truncate_test.go`'nun `probeLockTimeout`'u kapanıştaki ilişki sayısından türetilmeli (66 ilişkide
  yeniden kırılır; M17 her yeni tenant tablosuyla yaklaşır).~~
  **Kapandı (2026-12-25, M17-48 S7):** sabit artık ölçülmüş kapanıştan türer (`tenantsClosureRelations`), bayat sayıda kapı düşer ve sayıyı
  adlandırır — `internal/db/appendonly_truncate_test.go:176-193`.
- Havuz açılışında `tappa.admin_actor` ve `tappa.admin_actor_source`'un taze bağlantıda boş olduğu ölçülmeli (rol ya da DB
  düzeyinde sonradan konan bir varsayılan öz-kart kemerini açar).
  → `docs/backlog.md` **T334** (2026-12-25, M17-48 S7).
- Ödeme dönemi kemerinin "satır başka kişiye taşındı" kolu ve `FOR SHARE` kilidi testte pinli değil (yalnız sahip/bakım yolu ulaşır).
  → `docs/backlog.md` **T335** (2026-12-25, M17-48 S7).
