package api

// manualrecords_test.go -- GET /v1/manual-records without a database (M17-53, Kabul 6 and 7): the item's keys are the
// document's, nothing the card keeps off the wire is on it, and the cursor's shape and binding. The read against a real
// database is internal/domain/ledger's manualrecords_db_test.go; the answers and the order of the refusals through the
// shipped surface are the OpenAPI probes (surfaceProbes).

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/ledger"
)

// mrKeys is a JSON object's keys, sorted.
func mrKeys(t *testing.T, v any) []string {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("not an object: %v", v)
	}
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// mrSchemaKeys is a component schema's property names, sorted.
func mrSchemaKeys(t *testing.T, doc *ymap, name string) []string {
	t.Helper()
	props, ok := yat(doc, "components", "schemas", name, "properties")
	if !ok {
		t.Fatalf("the document has no schema %s", name)
	}
	out := slices.Clone(props.(*ymap).keys)
	slices.Sort(out)
	return out
}

// TestManualRecords_TheItemIsTheContract: a record with every field set marshals to exactly the document's ManualRecord
// keys, its employee and location to theirs, and none of the fields the card keeps off the wire is anywhere in it.
func TestManualRecords_TheItemIsTheContract(t *testing.T) {
	ref, code, locRef, name := "E-1042", "1042", "KF-VLT", "Valletta"
	loc := uuid.New()
	at := time.Date(2026, time.November, 2, 9, 0, 0, 0, time.FixedZone("CET", 3600))
	b, err := json.Marshal(manualRecordOf(ledger.ManualRecord{ID: uuid.New(),
		Employee:  ledger.ManualRecordEmployee{ID: uuid.New(), ExternalRef: &ref, EmployeeCode: &code},
		Location:  ledger.ManualRecordLocation{ID: &loc, ExternalRef: &locRef, Name: &name},
		Direction: "in", PunchTime: at, RecordedAt: at.Add(time.Hour), Status: ledger.ManualRejected, FromClaim: true}))
	if err != nil {
		t.Fatal(err)
	}
	var item map[string]any
	if err := json.Unmarshal(b, &item); err != nil {
		t.Fatal(err)
	}
	doc := openAPIDoc(t)
	for _, c := range []struct {
		schema string
		value  any
	}{{"ManualRecord", item}, {"ManualRecordEmployee", item["employee"]}, {"ManualRecordLocation", item["location"]}} {
		if got, want := mrKeys(t, c.value), mrSchemaKeys(t, doc, c.schema); !slices.Equal(got, want) {
			t.Errorf("%s: the wire's keys %v, the document's %v", c.schema, got, want)
		}
	}
	for _, never := range []string{"note", "reason", "enteredBy", "entered_by", "trust", "verdict", "company", "email"} {
		if strings.Contains(string(b), `"`+never+`"`) {
			t.Errorf("the item carries %q: %s", never, b)
		}
	}
	if item["punchTime"] != "2026-11-02T08:00:00Z" || item["status"] != "rejected" || item["fromClaim"] != true ||
		!strings.HasPrefix(item["id"].(string), "pch_") {
		t.Errorf("the item: %s", b)
	}
	// A partner's venue after the membership ended: the id stays, the reference and the name are null.
	b, err = json.Marshal(manualRecordOf(ledger.ManualRecord{ID: uuid.New(), Employee: ledger.ManualRecordEmployee{ID: uuid.New()},
		Location: ledger.ManualRecordLocation{ID: &loc, AtPeer: true}, Direction: "out", Status: ledger.ManualCounted}))
	if err != nil {
		t.Fatal(err)
	}
	if want := `"location":{"id":"loc_` + loc.String() + `","externalRef":null,"name":null}`; !strings.Contains(string(b), want) {
		t.Errorf("an ended partner's venue: %s", b)
	}
}

// TestManualRecords_TheCursorIsCanonicalAndBound: a cursor the handler issues reads back to its position; every other
// spelling of it, a cursor of another business or another range, and an instant no walk of the range can hold are 400.
func TestManualRecords_TheCursorIsCanonicalAndBound(t *testing.T) {
	tenantID, other := uuid.New(), uuid.New()
	from := ledger.Date{Year: 2026, Month: time.November, Day: 2}
	to := ledger.Date{Year: 2026, Month: time.November, Day: 8}
	pos := ledger.ManualRecordsCursor{OccurredAt: time.Date(2026, time.November, 3, 9, 0, 0, 123456000, time.UTC), ID: uuid.New()}
	bind := manualRecordsBinding(tenantID, from, to)
	c := formatManualRecordsCursor(pos, bind)
	got, gotBind, ok := parseManualRecordsCursor(c)
	if !ok || gotBind != bind || !got.OccurredAt.Equal(pos.OccurredAt) || got.ID != pos.ID {
		t.Fatalf("%s read back as %v %s %v", c, got, gotBind, ok)
	}
	micros := strings.Split(strings.TrimPrefix(c, manualRecordsCursorPrefix), "_")[0]
	for name, v := range map[string]string{
		"another prefix":        "tms_" + strings.TrimPrefix(c, manualRecordsCursorPrefix),
		"a leading zero":        manualRecordsCursorPrefix + "0" + strings.TrimPrefix(c, manualRecordsCursorPrefix),
		"an upper-case binding": c[:len(c)-16] + strings.ToUpper(bind),
		"a short binding":       c[:len(c)-1],
		"an upper-case id":      manualRecordsCursorPrefix + micros + "_" + strings.ToUpper(pos.ID.String()) + "_" + bind,
		"an id without hyphens": manualRecordsCursorPrefix + micros + "_" + strings.ReplaceAll(pos.ID.String(), "-", "") + "_" + bind,
		"a fourth part":         c + "_0",
	} {
		if _, _, ok := parseManualRecordsCursor(v); ok {
			t.Errorf("%s (%s) was read", name, v)
		}
	}
	if manualRecordsBinding(other, from, to) == bind || manualRecordsBinding(tenantID, from, from) == bind {
		t.Error("the binding names neither the business nor the range")
	}
	for name, at := range map[string]time.Time{
		"the range's first instant":     time.Date(2026, time.November, 2, 0, 0, 0, 0, time.UTC),
		"a zone fourteen hours ahead":   time.Date(2026, time.November, 1, 10, 0, 0, 0, time.UTC),
		"a zone twelve hours behind":    time.Date(2026, time.November, 9, 11, 59, 0, 0, time.UTC),
		"the slack's last microsecond":  time.Date(2026, time.November, 11, 0, 0, 0, 0, time.UTC).Add(-time.Microsecond),
		"the slack's first microsecond": time.Date(2026, time.October, 31, 0, 0, 0, 0, time.UTC),
	} {
		if !inManualRecordsWalk(at, from, to) {
			t.Errorf("%s (%v) is refused", name, at)
		}
	}
	for name, at := range map[string]time.Time{
		"before the slack": time.Date(2026, time.October, 31, 0, 0, 0, 0, time.UTC).Add(-time.Microsecond),
		"after the slack":  time.Date(2026, time.November, 11, 0, 0, 0, 0, time.UTC),
		"the year 1":       time.Date(1, time.January, 1, 0, 0, 0, 0, time.UTC),
		"far ahead":        time.UnixMicro(1 << 62).UTC(),
	} {
		if inManualRecordsWalk(at, from, to) {
			t.Errorf("%s (%v) is read", name, at)
		}
	}
}

// TestManualRecords_TheQueryChecksTheCursorsBindingAndItsInstantApart: the query string reader refuses a cursor on each
// of its two grounds alone -- the binding of the range it was issued for, and an instant no walk of the range can hold
// -- so dropping either check from manualRecordsQuery turns one case here red. The surface's probe carries a cursor
// that fails both, and could not tell them apart. CONTROL: a cursor right on both counts is read to its position.
func TestManualRecords_TheQueryChecksTheCursorsBindingAndItsInstantApart(t *testing.T) {
	tenantID := uuid.New()
	from := ledger.Date{Year: 2026, Month: time.November, Day: 2}
	to := ledger.Date{Year: 2026, Month: time.November, Day: 8}
	bind := manualRecordsBinding(tenantID, from, to)
	inside := ledger.ManualRecordsCursor{OccurredAt: time.Date(2026, time.November, 3, 9, 0, 0, 0, time.UTC), ID: uuid.New()}
	query := func(cursor string) (manualRecordsRequest, *Problem) {
		r := httptest.NewRequest("GET", "/v1/manual-records?from=2026-11-02&to=2026-11-08&cursor="+cursor, nil)
		return manualRecordsQuery(r, tenantID)
	}
	req, prob := query(formatManualRecordsCursor(inside, bind))
	if prob != nil || req.after == nil || !req.after.OccurredAt.Equal(inside.OccurredAt) || req.after.ID != inside.ID {
		t.Fatalf("CONTROL: a cursor of this range, inside its walk: %+v %v", req.after, prob)
	}
	for name, cursor := range map[string]string{
		"this range's binding, an instant before its walk": formatManualRecordsCursor(
			ledger.ManualRecordsCursor{OccurredAt: time.Date(2026, time.October, 30, 0, 0, 0, 0, time.UTC), ID: inside.ID}, bind),
		"this range's binding, the int64 floor": manualRecordsCursorPrefix + "-9223372036854775808_" + inside.ID.String() + "_" + bind,
		"another range's binding, an instant inside the walk": formatManualRecordsCursor(inside,
			manualRecordsBinding(tenantID, from, ledger.Date{Year: 2026, Month: time.November, Day: 9})),
		"another business's binding, an instant inside the walk": formatManualRecordsCursor(inside,
			manualRecordsBinding(uuid.New(), from, to)),
	} {
		if _, prob := query(cursor); prob != problemManualRecordsCursor {
			t.Errorf("%s (%s): %v, want the cursor's 400", name, cursor, prob)
		}
	}
}
