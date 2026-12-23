# M17-37 — Faz D yayın notu ve rehber notu (taslak)

> **Durum: taslak. Duyuru metni de rehber metni de kullanıcının onayıdır** (M17-37 *Kapsam — parity yayını*, madde 2).
> - Bu metinler ürüne (panel) ve rehbere (`docs/api/`) **yazılmadı**. Onaylanan metin ayrı bir commit'le girer.
> - `{…}` yer tutucuları işletme başına açılış kararıyla dolar (Q73 (b)).
> - Kartın D1 ve D2 taslakları (2026-12-22) bu notun parçasıdır: D1 aşağıdaki duyurunun 1. bölümüdür, D2 rehber notunun 1. maddesidir.

Kime ve ne zaman: parity anahtarı açılan işletmenin **sahibine ve merkez yöneticilerine**, panelde bir kez, açılış günü. Panel
İngilizcedir; Türkçe çeviri onay içindir. Rehber notu `/v1/timesheets` tüketicilerine **en az bir bordro dönemi önce** verilir.

---

## 1. Panel duyurusu (EN, kullanıcı onayı bekler)

> **Work hours are now counted by punch order**
>
> From {date}, hours at {business} are counted by punch order within each business day: the first punch pairs with the second,
> the third with the fourth, whichever button was pressed; two punches less than 5 minutes apart count once. Past weeks are read the
> same way, so totals you have seen before can change. A voided punch is left out of the count, so voiding a punch can now raise a
> day's hours as well as lower them. Pending requests for a missing clock-in or clock-out are checked again against the new count when
> you decide them.
>
> **What's new**
>
> - **Work Hours.** A new tab shows a unit's week: each person's hours per day and the week's total, hours worked at your other venues
>   (*Elsewhere*), and visitors from other units. Head office sees every unit; a branch manager sees their own branches.
> - **The day.** Press a day to see its punches, its planned shift and when the work day starts. From there you can add a manual
>   record, accept a suggested check-in for a missing one, decide records that are waiting, and void a wrong punch.
> - **Manual records.** A record head office adds for someone else counts at once; head office can choose *Send it for review instead*
>   to have someone else decide it. A record you add for yourself, when your panel login is linked to your own employee row, waits for
>   another approver. A record a branch manager adds waits for head office.
> - **Voiding.** A wrong punch is no longer deleted. You void it with a reason, and the record's history shows who voided it and why.
>   A voided punch counts no time. A void can't be undone: to correct it, add a manual record. A record at a partner business's venue
>   can't be voided.
> - **When the day starts.** Head office can change when a work day starts, from a day onwards or for one day only (for example, a
>   one-off night shift).
> - **Locking a week.** Head office can lock a unit's week once it has been checked. Before locking you see what is still open, and
>   you can lock anyway. A locked week keeps its figures in Work Hours and its exports, and no one can change that week's records,
>   leave, start of day or unit assignments in the panel until it is unlocked. Taps still record as usual.
> - **Excel export.** Work Hours exports a week, or any date range, as a spreadsheet: one row per person with daily hours, the total
>   and an empty signature column, ready to print.

**Yalnız M17-52 birleşmediyse** eklenecek cümle (kartın D1'i):

> One thing still follows the old count: at the moment of a tap, a voided clock-in is still read as open, so the tap screen suggests
> "Clock out" and the app's "Still at work?" reminder follows that clock-in.

## 2. Panel duyurusu (TR çeviri, onay için)

> **Çalışma saatleri artık punch sırasıyla sayılıyor**
>
> {tarih} itibarıyla {işletme}'de saatler her iş günü içinde punch sırasıyla sayılıyor: hangi düğmeye basılmış olursa olsun birinci
> punch ikinciyle, üçüncü dördüncüyle eşleşir; aralarında 5 dakikadan az olan iki punch bir kez sayılır. Geçmiş haftalar da aynı
> biçimde okunur, yani daha önce gördüğünüz toplamlar değişebilir. İptal edilen punch sayıma girmez; bu yüzden bir punch'ı iptal
> etmek günün saatini düşürebileceği gibi artık artırabilir de. Eksik giriş ya da çıkış için bekleyen talepler, karar verdiğinizde yeni
> sayıma göre yeniden değerlendirilir.
>
> **Yenilikler**
>
> - **Work Hours.** Yeni sekme bir birimin haftasını gösterir: her kişinin günlük saatleri ve haftalık toplamı, diğer şubelerinizde
>   çalışılan saatler (*Elsewhere*) ve başka birimlerden gelen ziyaretçiler. Merkez her birimi, şube müdürü kendi şubelerini görür.
> - **Gün.** Bir güne basınca punch'ları, planlı vardiyası ve iş gününün başladığı saat görünür. Oradan manuel kayıt ekleyebilir, eksik
>   giriş için önerilen saati kabul edebilir, bekleyen kayıtlara karar verebilir ve yanlış bir punch'ı iptal edebilirsiniz.
> - **Manuel kayıtlar.** Merkezin başkası için eklediği kayıt hemen sayılır; merkez *Send it for review instead* ile kararı başka
>   birine bırakabilir. Panel girişiniz kendi çalışan satırınıza bağlıysa kendiniz için eklediğiniz kayıt başka bir onaylayıcıyı bekler.
>   Şube müdürünün eklediği kayıt merkezi bekler.
> - **İptal.** Yanlış punch artık silinmez; gerekçesiyle iptal edilir ve kaydın geçmişi kimin, neden iptal ettiğini gösterir. İptal
>   edilen punch saat saymaz. İptal geri alınamaz; düzeltmek için manuel kayıt eklenir. Ortak işletmenin mekânındaki kayıt iptal
>   edilemez.
> - **Günün başlangıcı.** Merkez iş gününün başladığı saati bir günden itibaren ya da yalnız bir gün için (ör. tek seferlik gece
>   vardiyası) değiştirebilir.
> - **Hafta kilidi.** Merkez kontrol edilmiş bir birim-haftayı kilitleyebilir. Kilitlemeden önce hâlâ açık olanları görürsünüz, yine
>   de kilitleyebilirsiniz. Kilitli hafta Work Hours'ta ve dışa aktarımlarında rakamlarını korur; kilit açılana dek o haftanın
>   kayıtları, izinleri, gün başlangıcı ve birim atamaları panelde değiştirilemez. Dokunuşlar her zamanki gibi kaydedilir.
> - **Excel dışa aktarımı.** Work Hours bir haftayı ya da herhangi bir tarih aralığını tablo olarak verir: kişi başına bir satır,
>   günlük saatler, toplam ve boş bir imza sütunu; yazdırmaya hazır.

*M17-52 birleşmediyse eklenecek cümlenin çevirisi:* "Bir şey hâlâ eski sayımı izliyor: dokunuş anında iptal edilmiş bir giriş açık
sayılır; bu yüzden tap ekranı *"Clock out"* önerir ve uygulamanın *"Hâlâ işte misin?"* hatırlatması o girişe göre kurulur."

## 3. Duyurunun olguları

| Cümle | Olgu |
|---|---|
| Punch sırası, iş günü, 5 dk | M17-27 (DD-01…04), ADR 0052 K1/K2; rehber §9.4 aynı kuralı yazar |
| Geçmiş haftalar değişir | ADR 0053 §2.6 (anahtar açılınca bütün dönemler) |
| İptal saati artırabilir | Ç3'ün bedeli, M17-32 seçim 4 |
| Talepler yeniden değerlendirilir | M17-33 seçim 6 |
| Work Hours: merkez her birim, şube kendi şubeleri | `permission.ActWorkHours` (merkez ya da kapsam içi); M17-34 |
| Gün: manuel kayıt, önerilen giriş, karar, iptal | M17-35 (gün modalı: *Add a manual record*, *Accept the suggested check-in at …*, *Void*) |
| Manuel kayıt: merkezinki hemen, şubeninki bekler; bağlı yöneticinin kendi kaydı bekler; *Send it for review instead* yalnız onaylayıcıya | `permission.ActManualPunchAdd` (`ManualOK` / `ManualFlag`), ADR 0052 Ç2; ADR 0037 (bağlı yöneticinin kendi elle girişi `flag`, `manual/verdict.go`); gün modalı düğmeyi yalnız `Approver`'a çizer (`workday.templ`); CLAUDE.md §5 *"Manuel kayıt"* |
| İptal gerekçeli, geçmişte görünür, geri alınamaz, eş mekânda yok | M17-29 seçim 10 (*"Voided by {ad} · {saat} — {gerekçe}"*), *Kapsam dışı* (geri alma yok), `permission.ActPunchVoid` (eş mekân reddi, kullanıcı kararı 2026-12-09) |
| Günün başlangıcı: merkez, günden itibaren ya da tek gün | `permission.ActBusinessDayWrite` (yalnız merkez); gün modalı *From this day onwards* / *Only this day* |
| Kilit: merkez, açık kalanlar listesi, rakamları dondurur, panel yazmalarını reddeder, dokunuşu değil | ADR 0053 §2.1 (yalnız merkez; her hafta), §2.2 (grid, dışa aktarım, kişi kartı görüntüden okur); M17-31 (*Still open in this week — you can lock it anyway*; tap yolu kilidi beklemez); 00161 (birim ataması: `employee_unit_assignments_hr_week_is_open`) |
| Excel: hafta ya da aralık, kişi satırı, toplam, imza sütunu | M17-36 (sütunlar *Employee Name* · günler · *Total Hours* · *Signature*; alfabetik; *Custom* aralık) |

---

## 4. Rehber notu: Faz D `/v1` entegratörüne ne değiştirir

Ölçüm (`m17-37-seedrun` `898f7ead` üstünde). `/v1`'de **yeni uç, alan ya da hata kodu yok**. Değişen üç şey var; üçü de yalnız anahtarı
açılan işletmede geçerli.

1. **`/v1/timesheets`'in anlamları.**
   - Bugünkü hâl: anlamlar §9.4'te iki dilde yazılı (M17-32, Q74).
   - Eksik olan yalnız tarih: kartın D2'si (aşağıda).
2. **İptal, akışta görünmez.** Bir müdürün iptal ettiği punch `/v1/punches`'ta ve webhook'ta `valid` olarak kalır; `/v1/timesheets` onu
   hiçbir rakama katmaz (§9.4).
   - Kanıt: 00147 akış tablosuna (`punch_events`) ve tetikleyicilerine dokunmaz; M17-29 seçim 11 bunu Faz F'ye dek adlandırılmış bedel
     olarak yazar.
   - Bugünkü rehber bunu söylemiyor, tersine okunabilecek bir cümle taşıyor: §6.3'ün `status` satırında *"no punch is cancelled"* /
     *"hiçbir punch iptal edilmez"*, özet madde 3'te *"`voided` is never produced"*. Anahtarı açık işletmede bir müdür punch iptal
     edebilir, yani *"no punch is cancelled"* artık doğru değildir.
3. **Hafta kilidi `/v1`'i dondurmaz.**
   - Kilitli haftanın rakamlarını yalnız panelin Work Hours ekranları, dışa aktarımları ve kişi kartının tablosu görüntüden okur
     (ADR 0053 §2.2). `/v1/timesheets` kayıtları her zaman olduğu gibi okur. Kilitli haftaya kilitten sonra düşen bir dokunuş (tap yolu
     kilidi beklemez, M17-31) `/v1` rakamını değiştirir, kilitli Work Hours rakamını değiştirmez.
   - Kilit hiçbir `/v1` çağrısını reddetmez. Kilidin reddettiği yazmalar manuel kayıt ve kararı, iptal, izin, gün başlangıcı ve birim
     atamasıdır (00161, `employee_unit_assignments_hr_week_is_open`); hepsi paneldedir. `/v1`'in çalışan PUT'u (`PutEmployeeTx`) birim, lokasyon ya da kesim yazmaz.

**Değişmeyenler** (rehber metni gerekmez):
- gün modalı ve Excel dışa aktarımı (yalnız panel);
- manuel kayıt akışa girmez (yeni değil: §6.1);
- `/v1` yazma uçları;
- hata kodu listesi.

### Rehber metni taslakları (EN + TR birlikte, kullanıcı onayı bekler)

Rehberin iki dili **birlikte** değişir: yapı ve sayı eşlik testleri iki dosyayı birlikte okur. Onaylanan metin tek commit'te iki dosyaya
yazılır. Rehberdeki her iddia bir teste bağlıdır; 2. madde için bu bağ henüz yok. Onaylanan commit bir test de ekler: iptal edilen
punch'ın akış olayı kalır ve `status` `valid` kalır.

- **R1 (= D2) — §9.4'ün başına:**
  - EN: *The first businesses move on {date}. Each is told at least one pay period before; ask the business which period is its first.*
  - TR: *İlk işletmeler {tarih} tarihinde geçer. Her biri en az bir bordro dönemi önceden bildirilir; ilk dönemini işletmeye sorun.*
- **R2 — §6.3 `status` satırı, özet madde 3 ve §9.4'ün iptal maddesi:**
  - §6.3, EN: *Always `valid` in v1: a punch a manager voids stays `valid` here, and `voided` is never produced. `/v1/timesheets` leaves a
    voided punch out ([9.4](#timesheets-parity)).*
  - §6.3, TR: *v1'de her zaman `valid`: müdürün iptal ettiği punch burada `valid` kalır ve `voided` hiç üretilmez. `/v1/timesheets`
    iptal edilen punch'ı saymaz ([9.4](#timesheets-parity)).*
  - Özet madde 3, EN: *In v1 `version` is always `1`, and `voided` is never produced — a punch a manager voids keeps its event as
    `valid`; `/v1/timesheets` leaves it out.* TR aynı anlamla.
  - §9.4'ün mevcut iptal maddesine ek, EN: *A voided record that had entered the feed stays there as `valid`, in `/v1/punches` and the
    webhook.* TR: *Akışa girmiş bir kayıt iptal edilirse `/v1/punches`'ta ve webhook'ta `valid` olarak kalır.* (Olay yalnız `ok` bir dokunuşta
    ya da bir `flag`'in onayında yazılır — 00112 `punch_feed`; bekleyen bir `flag` ve manuel kayıt akışa girmemiştir.)
  - §6.1'e ek (onay), EN: *A manual record never enters `/v1/punches` or the webhook, whether it counts at once or is approved after
    review; a flagged tap still enters the feed once it is approved, as before.* TR: *Manuel kayıt, hemen sayılsa da incelemeden sonra
    onaylansa da `/v1/punches`'a ve webhook'a hiç girmez; onaylanan bir `flag` dokunuşu ise eskisi gibi akışa girer.*
- **R3 — §9.4'e yeni madde:**
  - EN: *A business can lock a week in its panel. The lock freezes the panel's figures for that week, not this endpoint's: a tap that
    lands in a locked week afterwards still changes its figures here.*
  - TR: *Bir işletme panelinde bir haftayı kilitleyebilir. Kilit o haftanın panel rakamlarını dondurur, bu ucunkini değil: kilitli
    haftaya sonradan düşen bir dokunuş buradaki rakamı yine değiştirir.*
  - Not: kilit manuel kaydı, kararı, iptali, birim atamasını ve gün kesimi değişikliğini panelde reddeder; bu yüzden cümle yalnız dokunuşu anar. Onaylanan
    commit bir test ekler: kilitli haftaya düşen dokunuş `/v1/timesheets` rakamını değiştirir.

Rehber herkese açıktır: hangi işletmenin ne zaman geçtiği orada adlandırılmaz (kartın D2 notu).

---

## 5. Kullanıcının onayına

1. Panel duyurusu (§1, İngilizce metin), M17-52 cümlesi dahil ya da hariç.
2. Rehber notları R1, R2, R3 (§4). R2 ve R3 kartın D2'sinin ötesindedir: Faz D'nin `/v1`'e iki görünür etkisini yazar.
3. Açılış tarihi ve ilk işletmeler (`{date}`, `{business}`): Q73 (b)'nin açılış kararı.
