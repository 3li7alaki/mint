package floor

import "testing"

func TestSafetyReviewerConflictOnlyForRequiredSafetyLenses(t *testing.T) {
	const spec = `<task><reviews>security, adversarial</reviews></task>`
	for _, tc := range []struct {
		lens, vendor string
		conflict     bool
	}{
		{"security", "openai", true},
		{"security", "anthropic", false},
		{"adversarial", "openai", false}, // required, but another execution of one vendor may review it
		{"data-loss", "openai", false},   // a safety lens this spec does not require
	} {
		if got := SafetyReviewerConflict(spec, "openai", tc.lens, tc.vendor); (got != "") != tc.conflict {
			t.Fatalf("%+v: %q", tc, got)
		}
	}
}
