package formats

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixtureRoot = "../../../formats/fixtures"

var validators = map[string]func([]byte) []Problem{
	"unit-manifest-v0": ValidateManifest,
	"claim-v0":         ValidateClaim,
	"dsse-envelope-v0": ValidateEnvelope,
	"receipt-v0":       ValidateStatement,
}

func TestFixtures(t *testing.T) {
	for _, class := range []string{"valid", "invalid"} {
		counts := map[string]int{}
		err := filepath.WalkDir(filepath.Join(fixtureRoot, class), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || filepath.Ext(path) != ".json" {
				return nil
			}
			format, label, _ := strings.Cut(entry.Name(), "--")
			validate, ok := validators[format]
			if !ok {
				return nil
			}
			counts[format]++
			t.Run(class+"/"+entry.Name(), func(t *testing.T) {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				problems := validate(data)
				if class == "valid" {
					if len(problems) != 0 {
						t.Fatalf("valid fixture: %+v", problems)
					}
					return
				}
				rule, _, _ := strings.Cut(label, "-")
				for _, p := range problems {
					if p.Rule == rule {
						return
					}
				}
				t.Fatalf("want %s problem, got %+v", rule, problems)
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		for format := range validators {
			if counts[format] == 0 {
				t.Errorf("no %s fixtures for %s", class, format)
			}
		}
	}
}

func fixture(t *testing.T, format string) []byte {
	t.Helper()
	name := map[string]string{
		"unit-manifest-v0": "unit-manifest-v0--judged-full.json",
		"claim-v0":         "claim-v0--qualified-subject.json",
		"dsse-envelope-v0": "dsse-envelope-v0--multiple-signatures.json",
		"receipt-v0":       "receipt-v0--passed-full.json",
	}[format]
	data, err := os.ReadFile(filepath.Join(fixtureRoot, "valid", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func wantProblem(t *testing.T, problems []Problem, rule, path string) {
	t.Helper()
	for _, p := range problems {
		if p.Rule == rule && p.Path == path && p.Msg != "" {
			return
		}
	}
	t.Fatalf("want %s at %q with a message, got %+v", rule, path, problems)
}

func TestStrictDecode(t *testing.T) {
	for format, validate := range validators {
		base := string(fixture(t, format))
		field, escaped := "kind", `k\u0069nd`
		if format == "dsse-envelope-v0" {
			field, escaped = "payloadType", `payl\u006fadType`
		} else if format == "receipt-v0" {
			field, escaped = "_type", `_t\u0079pe`
		}
		for _, tc := range []struct{ name, data, path string }{
			{"empty", "", ""}, {"malformed", `{"kind":`, ""},
			{"null", "null", ""}, {"array", "[]", ""}, {"string", `"claim"`, ""},
			{"number", "1", ""}, {"boolean", "true", ""},
			{"trailing-object", base + " {}", ""}, {"trailing-scalar", base + " null", ""},
			{"trailing-garbage", base + " garbage", ""},
			{"duplicate", strings.Replace(base, `"`+field+`":`, `"`+field+`":"ignored","`+field+`":`, 1), "/" + field},
			{"escaped-duplicate", strings.Replace(base, `"`+field+`":`, `"`+escaped+`":"ignored","`+field+`":`, 1), "/" + field},
		} {
			t.Run(format+"/"+tc.name, func(t *testing.T) {
				wantProblem(t, validate([]byte(tc.data)), "r1", tc.path)
			})
		}
		if got := validate([]byte(base + " \n\t\r")); len(got) != 0 {
			t.Errorf("%s trailing whitespace: %+v", format, got)
		}
	}
	for _, tc := range []struct{ format, field, path string }{
		{"unit-manifest-v0", "path", "/acceptance/0/fit/reference/path"},
		{"claim-v0", "agent", "/holder/agent"},
		{"dsse-envelope-v0", "sig", "/signatures/0/sig"},
		{"receipt-v0", "executor", "/predicate/reviews/0/reviewer/executor"},
	} {
		t.Run(tc.format+"/nested-duplicate", func(t *testing.T) {
			data := strings.Replace(string(fixture(t, tc.format)), `"`+tc.field+`":`, `"`+tc.field+`":"ignored","`+tc.field+`":`, 1)
			wantProblem(t, validators[tc.format]([]byte(data)), "r1", tc.path)
		})
	}
}

func TestInputLimits(t *testing.T) {
	for format, validate := range validators {
		base := string(fixture(t, format))
		path := map[string]string{
			"unit-manifest-v0": "/goal", "claim-v0": "/id", "dsse-envelope-v0": "/signatures/0/keyid",
			"receipt-v0": "/predicate/maker/executor",
		}[format]
		withString := string(change(t, []byte(base), path, "invalid-utf8", false))
		for _, tc := range []struct {
			name, data string
			valid      bool
		}{
			{"invalid-utf8", strings.Replace(withString, "invalid-utf8", "\xff", 1), false},
			{"replacement-character", strings.Replace(withString, "invalid-utf8", "\ufffd", 1), true},
			{"at-document-limit", base + strings.Repeat(" ", MaxDocumentBytes-len(base)), true},
			{"oversized", base + strings.Repeat(" ", MaxDocumentBytes-len(base)+1), false},
		} {
			t.Run(format+"/"+tc.name, func(t *testing.T) {
				problems := validate([]byte(tc.data))
				if tc.valid {
					if len(problems) != 0 {
						t.Fatalf("valid document: %+v", problems)
					}
				} else {
					wantProblem(t, problems, "r1", "")
				}
			})
		}
	}
}

func TestNumberLimits(t *testing.T) {
	// digit is the constant's valid value (0 for schemaVersion and contractVersion in v0, 1 for the rest),
	// so each over-long literal is rejected by length rather than by value.
	for _, tc := range []struct{ format, path, rule, digit string }{
		{"unit-manifest-v0", "/schemaVersion", "r6", "0"},
		{"unit-manifest-v0", "/contractVersion", "r7", "0"},
		{"claim-v0", "/schemaVersion", "r2", "0"},
		{"claim-v0", "/fencingToken", "r5", "1"},
		{"receipt-v0", "/predicate/gates/0/durationMs", "r3", "1"},
		{"receipt-v0", "/predicate/signals/humanMinutes", "r3", "1"},
		{"receipt-v0", "/predicate/signals/gateBounces", "r3", "1"},
		{"receipt-v0", "/predicate/signals/gateCacheHits", "r3", "1"},
		{"receipt-v0", "/predicate/signals/interpreterDisagreements", "r3", "1"},
	} {
		for _, literal := range []string{
			tc.digit + "." + strings.Repeat("0", 30),
			tc.digit + "." + strings.Repeat("0", 31),
			tc.digit + "e" + strings.Repeat("0", 31),
		} {
			t.Run(tc.format+tc.path+"/"+literal, func(t *testing.T) {
				data := change(t, fixture(t, tc.format), tc.path, json.Number(literal), false)
				problems := validators[tc.format](data)
				if len(literal) <= MaxNumberLen {
					if len(problems) != 0 {
						t.Fatalf("valid document: %+v", problems)
					}
				} else {
					wantProblem(t, problems, tc.rule, tc.path)
				}
			})
		}
	}
}

// change updates one JSON pointer, or removes that field when remove is true.
func change(t *testing.T, data []byte, path string, value any, remove bool) []byte {
	t.Helper()
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	parent := doc
	for _, part := range parts[:len(parts)-1] {
		if m, ok := parent.(map[string]any); ok {
			parent = m[part]
		} else {
			// Test pointers only enter the first fixture item.
			if part != "0" {
				t.Fatalf("unsupported test index %q", part)
			}
			parent = parent.([]any)[0]
		}
	}
	key := strings.ReplaceAll(strings.ReplaceAll(parts[len(parts)-1], "~1", "/"), "~0", "~")
	if a, ok := parent.([]any); ok {
		if key != "0" || remove {
			t.Fatalf("unsupported test array change %q", path)
		}
		a[0] = value
	} else {
		m := parent.(map[string]any)
		if remove {
			delete(m, key)
		} else {
			m[key] = value
		}
	}
	result, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestObjectBoundaries(t *testing.T) {
	for format, paths := range map[string][]string{
		"unit-manifest-v0": {"", "/acceptance/0", "/acceptance/0/fit", "/acceptance/0/fit/reference", "/requirements/0", "/gates/0"},
		"claim-v0":         {"", "/holder"},
		"dsse-envelope-v0": {"", "/signatures/0"},
		"receipt-v0": {"", "/subject/0", "/subject/0/digest", "/predicate", "/predicate/unit",
			"/predicate/attempt", "/predicate/prepare", "/predicate/requirements/0", "/predicate/gates/0",
			"/predicate/reviews/0", "/predicate/reviews/0/reviewer", "/predicate/maker", "/predicate/checker",
			"/predicate/floor", "/predicate/signals"},
	} {
		base := fixture(t, format)
		for _, path := range paths {
			t.Run(format+path+"/unknown", func(t *testing.T) {
				at := path + "/extra~1~0field"
				wantProblem(t, validators[format](change(t, base, at, true, false)), "r1", at)
			})
		}
	}
	for _, tc := range []struct{ format, path string }{
		{"unit-manifest-v0", "/goal"}, {"unit-manifest-v0", "/gates"},
		{"unit-manifest-v0", "/acceptance/0/fit/reference/path"}, {"claim-v0", "/holder/host"},
		{"dsse-envelope-v0", "/payload"},
		{"receipt-v0", "/predicate"}, {"receipt-v0", "/subject/0/digest/sha256"},
		{"receipt-v0", "/predicate/signals/humanMinutes"}, {"receipt-v0", "/predicate/maker/executionRef"},
	} {
		t.Run(tc.format+tc.path+"/required", func(t *testing.T) {
			wantProblem(t, validators[tc.format](change(t, fixture(t, tc.format), tc.path, nil, true)), "r1", tc.path)
		})
	}
}

func TestAdditionalRules(t *testing.T) {
	const manifest = "unit-manifest-v0"
	const claim = "claim-v0"
	for _, tc := range []struct {
		format, path, rule string
		value              any
	}{
		{manifest, "/gates", "r9", []any{map[string]any{"name": "tests", "command": "go test"}, map[string]any{"name": "tests", "command": "go vet"}}},
		{manifest, "/acceptance", "r3", []any{}},
		{manifest, "/goal", "r3", ""}, {manifest, "/goal", "", " \n"},
		{manifest, "/id", "r2", "input//reject"}, {manifest, "/id", "r2", "input\n"},
		{manifest, "/reviews", "r2", []any{"review/lens"}},
		{manifest, "/acceptance/0/id", "r2", "not/a-slug"},
		{manifest, "/acceptance/0/fit/reference/digest", "r2", "sha256:" + strings.Repeat("A", 64)},
		{manifest, "/acceptance/0/fit/reference/path", "", ""},
		{manifest, "/prepare", "", ""}, {manifest, "/closure", "", []any{}},
		{manifest, "/protected", "", []any{}}, {manifest, "/reviews", "", []any{}},
		{manifest, "/requirements", "", []any{}}, {manifest, "/gates", "", []any{}},
		{manifest, "/schemaVersion", "", json.Number("0.0")},
		{manifest, "/contractVersion", "", json.Number("0e-1")},
		{manifest, "/schemaVersion", "r6", json.Number("1")},
		{manifest, "/schemaVersion", "r6", json.Number("-0")},
		{manifest, "/contractVersion", "r7", json.Number("1")},
		{manifest, "/prepare", "r1", nil}, {manifest, "/acceptance/0/fit/reference", "r1", nil},
		{manifest, "/requirements", "r1", nil}, {manifest, "/scope", "r1", "src/**"},
		{manifest, "/acceptance", "r1", []any{false}},
		{manifest, "/scope", "r1", []any{nil}}, {manifest, "/gates", "r1", []any{1}},
		{claim, "/holder", "r1", nil}, {claim, "/id", "r1", 123},
		{claim, "/fencingToken", "r1", "1"}, {claim, "/fencingToken", "r1", nil},
		{claim, "/scope", "r3", []any{""}},
		{claim, "/subject", "r3", "Input"}, {claim, "/id", "", "any claim id!"},
		{claim, "/issuedAt", "", "2026-11-02T12:00:00.123456789Z"},
		{claim, "/issuedAt", "", "2026-11-02t12:00:00z"},
		{claim, "/issuedAt", "r4", "2026-11-02T12:00:00,1Z"},
		{claim, "/issuedAt", "r4", "2026-11-02T1:00:00Z"},
		{claim, "/issuedAt", "r4", "2026-11-02T12:00:00+24:00"},
		{claim, "/issuedAt", "r4", "2026-11-02T12:00:00+00:60"},
		{claim, "/expiresAt", "", "2020-01-01T00:00:00Z"},
		{claim, "/schemaVersion", "", json.Number("0e0")},
		{claim, "/schemaVersion", "r2", json.Number("1")},
		{claim, "/fencingToken", "", json.Number("9007199254740991")},
		{claim, "/fencingToken", "r5", json.Number("9007199254740992")},
		{claim, "/fencingToken", "r5", json.Number("9007199254740993")},
		{claim, "/fencingToken", "", json.Number("90071992547409910e-1")},
		{claim, "/fencingToken", "r5", json.Number("9007199254740992.0")},
		{claim, "/fencingToken", "", json.Number("1.5e1")},
		{claim, "/fencingToken", "r5", json.Number("1e1000")},
		{claim, "/fencingToken", "r5", json.Number("1e2147483648")},
		{claim, "/fencingToken", "r5", json.Number("9007199254740993.1")},
		{claim, "/fencingToken", "r5", json.Number("0.99999999999999999")},
		{claim, "/fencingToken", "r5", json.Number("15e-1")},
		{claim, "/fencingToken", "r5", json.Number("-1")},
	} {
		t.Run(tc.format+tc.path+"/"+tc.rule, func(t *testing.T) {
			problems := validators[tc.format](change(t, fixture(t, tc.format), tc.path, tc.value, false))
			if tc.rule == "" {
				if len(problems) != 0 {
					t.Fatalf("valid document: %+v", problems)
				}
				return
			}
			path := tc.path
			if tc.rule == "r9" {
				path = "/gates/1/name"
			} else if tc.path == "/scope" && (tc.rule == "r1" || tc.rule == "r3") {
				if _, ok := tc.value.([]any); ok {
					path += "/0"
				}
			} else if tc.path == "/reviews" || (tc.path == "/gates" && tc.rule == "r1") || (tc.path == "/acceptance" && tc.rule == "r1") {
				path += "/0"
			}
			wantProblem(t, problems, tc.rule, path)
		})
	}
}
