package leave

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestEntitlementDetail_CarriesNoTypeAndNoReason (M17-26; M17-25's hand-off: the leave.entitlement_added and
// leave.entitlement_deleted rows are scanned too): the allowance rows' detail is the closed set -- the two ids and the
// self stamp -- and, marshalled, names no leave type and no reason (leakedLeave, trailDetail's own scan). The days are
// not in it either (M17-25 card correction 8). The internal/db scan holds every leave audit writer to its closed type.
func TestEntitlementDetail_CarriesNoTypeAndNoReason(t *testing.T) {
	var got []string
	ty := reflect.TypeFor[entitlementDetail]()
	for i := range ty.NumField() {
		got = append(got, strings.Split(ty.Field(i).Tag.Get("json"), ",")[0])
	}
	slices.Sort(got)
	if want := []string{"employee_id", "entitlement_id", "self_decided"}; !slices.Equal(got, want) {
		t.Errorf("the allowance detail's fields are %v, want %v", got, want)
	}
	b, err := json.Marshal(entitlementDetail{EntitlementID: uuid.NewString(), EmployeeID: uuid.NewString(), SelfDecided: true})
	if err != nil {
		t.Fatal(err)
	}
	if bad := leakedLeave(string(b)); bad != "" {
		t.Errorf("the allowance detail %s carries %q", b, bad)
	}
	for _, action := range []string{ActionEntitlementAdded, ActionEntitlementDeleted} {
		if bad := leakedLeave(action); bad != "" {
			t.Errorf("the action %q names %q", action, bad)
		}
	}
}
