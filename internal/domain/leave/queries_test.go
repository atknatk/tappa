package leave

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	leaveQueryHeader  = regexp.MustCompile(`(?m)^--\s*name:\s*([A-Za-z0-9_]+)`)
	leaveLineComment  = regexp.MustCompile(`--[^\n]*`)
	leaveTenantFilter = regexp.MustCompile(`(?i)\btenant_id\s*=\s*@tenant_id\b`)
	leaveWriteVerb    = regexp.MustCompile(`(?i)\b(update|delete|truncate)\b`)
	leaveLimitWord    = regexp.MustCompile(`(?i)\blimit\b`)
)

// leaveLimitedStatement is leave.sql's one statement that may carry a LIMIT (M17-45): /v1's page of approved leave.
// M17-20's "no LIMIT before the filter" is about Go's view filter; /v1's view is the whole business and its filter is
// in the statement, so the bound comes after the filter (internal/db/leave_test.go's leaveLimitedReaders says the same).
const leaveLimitedStatement = "ListApprovedLeaveForAPI"

// leaveLimitFindings is the LIMIT rule over a leave.sql source: a LIMIT in any statement but leaveLimitedStatement is
// a finding, and leaveLimitedStatement without one is a stale exception. Comments are not statements' text. The
// exception is one name, keyed by the statement's name, never by its text.
func leaveLimitFindings(src string) []string {
	var out []string
	heads := leaveQueryHeader.FindAllStringSubmatchIndex(src, -1)
	for i, h := range heads {
		end := len(src)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		name := src[h[2]:h[3]]
		limited := leaveLimitWord.MatchString(leaveLineComment.ReplaceAllString(src[h[1]:end], ""))
		switch {
		case limited && name != leaveLimitedStatement:
			out = append(out, name+" carries a LIMIT")
		case !limited && name == leaveLimitedStatement:
			out = append(out, name+" is the named LIMIT exception but carries none -- the exception is stale")
		}
	}
	return out
}

// TestLeaveQueries_TheOneLimitIsExact (M17-45): the real file has no LIMIT finding; CONTROLs -- a LIMIT planted in
// another statement is red (one finding, by its name), the named statement without its LIMIT is red (stale), and a
// LIMIT written only in a comment is no LIMIT.
func TestLeaveQueries_TheOneLimitIsExact(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "leave.sql"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if !strings.Contains(src, "-- name: "+leaveLimitedStatement+" ") {
		t.Fatalf("PREMISE: leave.sql has no %s", leaveLimitedStatement)
	}
	if got := leaveLimitFindings(src); len(got) != 0 {
		t.Fatalf("the real file: %q", got)
	}
	planted := src + "\n-- name: PlantedLimit :many\nSELECT r.id FROM leave_records r WHERE r.tenant_id = @tenant_id LIMIT 1;\n"
	if got := leaveLimitFindings(planted); len(got) != 1 || !strings.HasPrefix(got[0], "PlantedLimit ") {
		t.Errorf("CONTROL: a LIMIT planted in another statement: %q, want one finding naming PlantedLimit", got)
	}
	stale := "-- name: " + leaveLimitedStatement + " :many\nSELECT r.id FROM leave_records r WHERE r.tenant_id = @tenant_id;\n"
	if got := leaveLimitFindings(stale); len(got) != 1 || !strings.HasPrefix(got[0], leaveLimitedStatement+" ") {
		t.Errorf("CONTROL: the named statement without its LIMIT: %q, want one stale finding", got)
	}
	commented := "-- name: GetLeaveRecord :one\n-- no LIMIT here, a comment\nSELECT r.id FROM leave_records r WHERE r.tenant_id = @tenant_id;\n"
	if got := leaveLimitFindings(commented); len(got) != 0 {
		t.Errorf("CONTROL: a LIMIT in a comment only: %q, want none", got)
	}
}

// TestLeaveQueries_CarryTheirOwnTenantPredicate (CLAUDE.md §4.5, belt and braces): every statement of
// db/queries/leave.sql that reads names the business itself (`tenant_id = @tenant_id`), every INSERT writes the tenant
// column; none updates, deletes or truncates (00144: leave is append-only), and none but leaveLimitedStatement carries a
// LIMIT (M17-20's Bedel: the view is Go's); that one must carry it, so a stale exception is red. The CONTROL: the file
// holds the statements this package calls.
func TestLeaveQueries_CarryTheirOwnTenantPredicate(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "leave.sql"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	heads := leaveQueryHeader.FindAllStringSubmatchIndex(src, -1)
	seen := map[string]bool{}
	for i, h := range heads {
		end := len(src)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		name := src[h[2]:h[3]]
		stmt := leaveLineComment.ReplaceAllString(src[h[1]:end], "")
		seen[name] = true
		if leaveWriteVerb.MatchString(stmt) && !leaveNamedUpdate(name, stmt) {
			t.Errorf("%s updates, deletes or truncates", name)
		}
		if strings.Contains(strings.ToUpper(stmt), "INSERT INTO") {
			if !strings.Contains(stmt, "tenant_id") || !strings.Contains(stmt, "@tenant_id") {
				t.Errorf("%s does not write the tenant column from @tenant_id", name)
			}
			continue
		}
		if !leaveTenantFilter.MatchString(stmt) {
			t.Errorf("%s carries no `tenant_id = @tenant_id` of its own", name)
		}
	}
	for _, f := range leaveLimitFindings(src) {
		t.Error(f)
	}
	for _, want := range []string{"LockLeavePerson", "GetLeaveRecord", "ListLivePersonLeave", "ListLivePeopleLeave",
		"ListLeavePunches", "ListLiveAnnualEntitlements", "ListLeaveTypes", "GetHRSettings", "InsertLeaveTypePreset",
		"InsertHRSettingsPreset", "InsertLeaveRecord", "InsertLeaveStep",
		"GetLeaveCardPerson", "ListPersonAnnualHistory", "ListPendingLeave", "InsertAnnualEntitlement", "DeleteAnnualEntitlement",
		"LockLeaveRequester", "InsertLeaveRequest", "ListOwnLeaveRequests", leaveLimitedStatement} {
		if !seen[want] {
			t.Errorf("CONTROL: leave.sql has no %s", want)
		}
	}
	// The lock's key is the namespaced one 00144's belts take again ('leave:'), never the tap's unprefixed key.
	if !strings.Contains(src, `hashtextextended('leave:' || e.tenant_id::text || ':' || e.id::text, 0)`) {
		t.Error("LockLeavePerson's key is not 'leave:' || tenant || ':' || person")
	}
}

// leaveNamedUpdate is leave.sql's one UPDATE (M17-25): an annual allowance row's soft deletion -- configuration, not a
// leave record -- setting deleted_by alone (deleted_at is 00144's trigger's; tappa_app may update no other column).
func leaveNamedUpdate(name, stmt string) bool {
	if name != "DeleteAnnualEntitlement" {
		return false
	}
	// The statement follows its header's sqlc command word (":one"), which is not part of the SQL.
	body := strings.TrimPrefix(strings.Join(strings.Fields(stmt), " "), ":one ")
	return strings.HasPrefix(body, "UPDATE annual_leave_entitlements SET deleted_by = @deleted_by WHERE ") &&
		strings.Count(strings.ToUpper(body), "UPDATE") == 1 && !strings.Contains(strings.ToUpper(body), "DELETE ") &&
		!strings.Contains(body, "leave_records") && !strings.Contains(body, "leave_steps")
}

// TestLeaveNamedUpdate_IsTheAllowanceSoftDeletionAlone is leaveNamedUpdate's control: another statement's UPDATE, a
// second column, or a leave record are all refused.
func TestLeaveNamedUpdate_IsTheAllowanceSoftDeletionAlone(t *testing.T) {
	good := "UPDATE annual_leave_entitlements\nSET deleted_by = @deleted_by\nWHERE tenant_id = @tenant_id AND id = @id\nRETURNING id;"
	if !leaveNamedUpdate("DeleteAnnualEntitlement", good) {
		t.Error("the soft deletion was refused")
	}
	for _, c := range []struct{ name, stmt string }{
		{"InsertLeaveRecord", good},
		{"DeleteAnnualEntitlement", "UPDATE annual_leave_entitlements SET deleted_by = @deleted_by, days = 0 WHERE tenant_id = @tenant_id;"},
		{"DeleteAnnualEntitlement", "UPDATE leave_records SET deleted_by = @deleted_by WHERE tenant_id = @tenant_id;"},
	} {
		if leaveNamedUpdate(c.name, c.stmt) {
			t.Errorf("CONTROL: %s %q was let through", c.name, c.stmt)
		}
	}
}

// leavePunchesNarrowing is a predicate that would narrow ListLeavePunches by place: a venue, a partner's site, a
// holding, a scope list.
var leavePunchesNarrowing = regexp.MustCompile(`(?i)\b(location_id|location_ids|site_[a-z_]+|holding[a-z_]*|scope_[a-z_]+)\b`)

// TestListLeavePunches_ReadsEveryVenue (step 7, third eye O2 -- replaces the handler's byte comparison of three
// wrapped sentinels): the punch 409 is one answer for a punch in the reader's scope, out of it and at a holding
// partner's venue because the statement cannot tell them apart -- it names no venue, site, holding or scope column at
// all. The CONTROL: the same scan catches a statement that narrows by venue or by site.
func TestListLeavePunches_ReadsEveryVenue(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "leave.sql"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	const head = "-- name: ListLeavePunches"
	start := strings.Index(src, head)
	if start < 0 {
		t.Fatal("PREMISE: leave.sql has no ListLeavePunches")
	}
	stmt := src[start+len(head):]
	if next := leaveQueryHeader.FindStringIndex(stmt); next != nil {
		stmt = stmt[:next[0]]
	}
	stmt = leaveLineComment.ReplaceAllString(stmt, "")
	if !strings.Contains(stmt, "FROM transactions t") || !strings.Contains(stmt, "t.employee_id = @employee_id") {
		t.Fatalf("PREMISE: the statement is not the person's transactions read: %s", stmt)
	}
	if m := leavePunchesNarrowing.FindString(stmt); m != "" {
		t.Errorf("ListLeavePunches narrows by %q: a punch elsewhere would answer differently", m)
	}
	for _, narrowed := range []string{
		stmt + " AND t.location_id = ANY(@scope_locations::uuid[])",
		strings.Replace(stmt, "AND t.practice = false", "AND t.practice = false AND t.site_tenant_id IS NULL", 1),
	} {
		if leavePunchesNarrowing.FindString(narrowed) == "" {
			t.Errorf("CONTROL: a narrowed statement is not caught: %s", narrowed)
		}
	}
}
