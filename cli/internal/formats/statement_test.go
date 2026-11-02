package formats

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStatementVerdict(t *testing.T) {
	base := fixture(t, "receipt-v1")
	empty := change(t, change(t, base, "/predicate/gates", []any{}, false), "/predicate/reviews", []any{}, false)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"failed-with-passing-evidence", change(t, base, "/predicate/verdict", "FAILED", false)},
		{"passed-with-empty-evidence", empty},
		{"passed-with-not-applicable-floor", change(t, empty, "/predicate/floor", map[string]any{
			"completion": "notApplicable", "independence": "notApplicable", "safety": "pass",
			"antiGaming": "notApplicable", "scope": "notApplicable", "termination": "notApplicable",
			"consequentialAction": "notApplicable",
		}, false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if problems := ValidateStatement(tc.data); len(problems) != 0 {
				t.Fatalf("valid Statement: %+v", problems)
			}
		})
	}
	for _, tc := range []struct{ path, value, rule string }{
		{"/predicate/attempt/outcome", "external-stop", "r4"},
		{"/predicate/gates/0/result", "inconclusive", "r5"},
		{"/predicate/reviews/0/result", "fail", "r6"},
		{"/predicate/floor/completion", "fail", "r7"},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			data := change(t, base, tc.path, tc.value, false)
			problems := ValidateStatement(data)
			wantProblem(t, problems, tc.rule, tc.path)
			if len(problems) != 1 {
				t.Fatalf("want only %s, got %+v", tc.rule, problems)
			}
			data = change(t, data, "/predicate/verdict", "FAILED", false)
			if problems := ValidateStatement(data); len(problems) != 0 {
				t.Fatalf("FAILED permits this evidence: %+v", problems)
			}
		})
	}
}

func TestStatementFields(t *testing.T) {
	base := fixture(t, "receipt-v1")
	for _, tc := range []struct {
		path, rule string
		value      any
	}{
		{"/_type", "r1", "https://in-toto.io/Statement/v0.1"},
		{"/predicateType", "r1", "other"},
		{"/subject", "r1", nil}, {"/subject/0", "r1", nil},
		{"/subject", "r2", []any{}},
		{"/subject", "r2", []any{map[string]any{}, map[string]any{}}},
		{"/subject/0/digest/sha256", "r2", "sha256:" + strings.Repeat("a", 64)},
		{"/predicate/receiptId", "r2", "sha256:" + strings.Repeat("A", 64)},
		{"/predicate/repo", "r2", "123E4567-e89b-42d3-a456-426614174000"},
		{"/predicate/base", "r2", strings.Repeat("a", 41)},
		{"/predicate/candidateTree", "r2", strings.Repeat("A", 40)},
		{"/predicate/gradedTree", "r2", strings.Repeat("a", 63)},
		{"/predicate/unit/id", "r2", "unit//name"},
		{"/predicate/attempt/id", "r2", "attempt/name"},
		{"/predicate/requirements/0/id", "r2", "unqualified"},
		{"/predicate/gates/0/name", "r2", "gate/name"},
		{"/predicate/reviews/0/lens", "r2", "review/lens"},
		{"/predicate/checker/keyFingerprint", "r2", "SHA256:" + strings.Repeat("a", 44)},
		{"/predicate/attempt/outcome", "r3", "ongoing"},
		{"/predicate/gates/0/result", "r3", "unknown"},
		{"/predicate/reviews/0/result", "r3", "inconclusive"},
		{"/predicate/maker/locality", "r3", "unknown"},
		{"/predicate/verdict", "r3", "passed"},
		{"/predicate/floor/safety", "r3", "unknown"},
		{"/predicate/issuedAt", "r3", "2026-11-02T12:00:00+24:00"},
		{"/predicate/issuedAt", "r3", "2026-02-30T12:00:00Z"},
		{"/predicate/issuedAt", "r3", "2026-11-02T12:00:00,1Z"},
		{"/predicate/issuedAt", "", "2026-11-02t12:00:00.123456789z"},
		{"/predicate/prepare/allowedByContract", "r1", "true"},
		{"/predicate/vendorDiverse", "r1", 1},
		{"/predicate/prepare", "r1", nil}, {"/predicate/signals", "r1", nil},
		{"/predicate/maker/executor", "", ""},
		{"/predicate/checker/vendor", "", ""},
		{"/predicate/reviews/0/reviewer/executionRef", "", ""},
		{"/predicate/requirements", "", []any{}},
		{"/predicate/receiptId", "", "sha256:" + strings.Repeat("0", 64)},
	} {
		t.Run(tc.path+"/"+tc.rule, func(t *testing.T) {
			problems := ValidateStatement(change(t, base, tc.path, tc.value, false))
			if tc.rule == "" {
				if len(problems) != 0 {
					t.Fatalf("valid Statement: %+v", problems)
				}
			} else {
				wantProblem(t, problems, tc.rule, tc.path)
			}
		})
	}
	for _, path := range []string{"/predicate/prepare", "/predicate/signals"} {
		if problems := ValidateStatement(change(t, base, path, nil, true)); len(problems) != 0 {
			t.Errorf("optional %s: %+v", path, problems)
		}
	}
}

func TestStatementMeasurements(t *testing.T) {
	for _, path := range []string{
		"/predicate/gates/0/durationMs", "/predicate/signals/gateBounces", "/predicate/signals/gateCacheHits",
		"/predicate/signals/interpreterDisagreements", "/predicate/signals/humanMinutes",
	} {
		for _, tc := range []struct {
			literal string
			valid   bool
		}{
			{"0", true}, {"-0.00e-99999999999999999999999", true},
			{"1.5e1", true}, {"9007199254740993", true},
			{"1e999999999999999999999999999999", true},
			{"-1", false}, {"-1e-9999999999999999999999999999", false},
			{"0.99999999999999999", false}, {"1e-99999999999999999999999999999", false},
			{"1.5", false}, {"1e-1", false}, {"100.00e-2", true},
		} {
			t.Run(path+"/"+tc.literal, func(t *testing.T) {
				problems := ValidateStatement(change(t, fixture(t, "receipt-v1"), path, json.Number(tc.literal), false))
				valid := tc.valid || (strings.HasSuffix(path, "/humanMinutes") && !strings.HasPrefix(tc.literal, "-"))
				if valid {
					if len(problems) != 0 {
						t.Fatalf("valid measurement: %+v", problems)
					}
				} else {
					wantProblem(t, problems, "r3", path)
				}
			})
		}
		for _, value := range []any{nil, "0", true} {
			problems := ValidateStatement(change(t, fixture(t, "receipt-v1"), path, value, false))
			if value == nil && strings.HasSuffix(path, "/humanMinutes") {
				if len(problems) != 0 {
					t.Fatalf("nullable measurement: %+v", problems)
				}
			} else {
				wantProblem(t, problems, "r1", path)
			}
		}
	}
}
