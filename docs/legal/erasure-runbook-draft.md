# Saklama ve silme — operatör runbook'u — TASLAK (M16-63, Q13 hazırlığı)

> 🔴 **TASLAKTIR. YAYIMLANMAZ, HİÇBİR SAYFADAN BAĞLANTI VERİLMEZ. BUGÜN SİLME YOLU YOKTUR.**
> Süreler `[N: …]` yer tutucusudur ve boş kalır (Q13). Bu belge, Q13'ün hukuk cevabından sonra yazılacak kartların (M16-61 işletme
> silmesi; Q13 kart A kişi anonimleştirmesi, kart B saklama işi) operatör adımlarının iskeletidir; adımlardan hiçbiri bugün koşulamaz,
> yalnız 1. adım (kuru sayım) M16-63 ile gelir.

## 1. Kuru sayım (M16-63 — yalnız sayar, hiçbir şey yazmaz)

- `deploy/README.md`'deki M16-63 kuru sayım bloğu: `tappa_owner` ile, `psql -v ON_ERROR_STOP=1 -v after_days=<gün>`. Çıktı işletme
  başına yalnız sıra numarası ve sayılardır; ad ve id yoktur.
- `<gün>` bir süre kararı değildir: sayım yalnız *"bu süre seçilseydi kaç kişiye ve satıra ulaşırdı"* sorusunu cevaplar.
- Tarihsiz arşiv (`termination_date` boş, `deactivated`) ayrı sayılır; o kişilerin nasıl ele alınacağına silme kartı karar verir —
  sayım onlara tarih uydurmaz.
- Sonuç kimseye gönderilmez; sayılar kullanıcıya iletilir.

## 2. Hukuk cevabı → süreler

- Q13'ün cevabı gelince her `[N: …]` (sınıflar: `docs/legal/data-inventory-draft.md`) bir kullanıcı kararıyla doldurulur; gizlilik
  taslağı (`docs/legal/privacy-draft.md` bölüm 9) aynı sürelerle güncellenir.
- Yayımlanan süre ürünün uyguladığı süredir: metin, saklama işi canlıya çıkmadan yayımlanmaz.

## 3. Kişi anonimleştirmesi ve saklama işi (Q13 kart A ve B — yazılmadı)

- Saklama işi işletme başına bayrakla açılır, varsayılanı kapalıdır; açmak işverenin kararıdır (veri sorumlusu odur).
- Çalışanın silme talebi (Q46) panelde görünür; işveren *"şimdi anonimleştir"* der. Sessiz otomatik silme yoktur.
- Mesai kayıtları silinmez (CLAUDE.md §4.3); yalnız kişiye bağlayan alanlar anonimleşir.

## 4. İşletme silmesi (M16-61 — yazılmadı)

- Talep → operatör onayı → 30 gün içinde silme ya da işverenin seçtiği iade → onay e-postası (ADR 0051 §2.9).
- Bu bölümün adımları M16-61'in runbook'udur; o kart yazılınca buraya değil oraya yazılır ve bu bölüm ona işaret eder.

## 5. Bugün bir talep gelirse

- Çalışanın talebi: oturumları ve cihazları kapanır, talep işverene iletilir (Q46 b); veri silinmez ya da anonimleşmez.
- İşletmenin talebi: M16-55'in talep sayfası `main`'de değildir; talep operatöre e-postayla gelirse cevap *"silme yolu henüz yok"*
  olur ve kullanıcıya iletilir.
