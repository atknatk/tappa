package adminauth

import "testing"

// TestDecodeDismissed (T21): only the writer's one value is a dismissal -- jsonb's text of it, with or without its space --
// and anything else stored under the key reads as not dismissed, so the announcement is drawn again.
func TestDecodeDismissed(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{"the writer's value", dismissedValue, true},
		{"jsonb's text without the space", `{"dismissed":true}`, true},
		{"false", `{"dismissed": false}`, false},
		{"a string", `{"dismissed": "true"}`, false},
		{"a number", `{"dismissed": 1}`, false},
		{"another field beside it", `{"dismissed": true, "x": 1}`, false},
		{"another casing", `{"Dismissed": true}`, false},
		{"empty", `{}`, false},
		{"not an object", `true`, false},
		{"trailing data", `{"dismissed": true} {}`, false},
	}
	for _, tt := range tests {
		if got := decodeDismissed([]byte(tt.raw)); got != tt.want {
			t.Errorf("%s: decodeDismissed(%s) = %v, want %v", tt.name, tt.raw, got, tt.want)
		}
	}
	if !PrefOvertimeAnnouncement.known() || !PrefFeedCorrectionsAnnouncement.known() || AnnouncementKey("announce.payroll").known() ||
		AnnouncementKey("announce.feed-correction").known() {
		t.Error("the announcement key set is not exactly the overtime and the feed-corrections announcements (00165, 00168)")
	}
}
