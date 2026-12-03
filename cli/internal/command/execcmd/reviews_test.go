package execcmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/execstate"
)

func planned(lens, ref, command string) string {
	return fmt.Sprintf(`{"lens":%q,"executor":"r","vendor":"anthropic","model":"m","locality":"local","executionRef":%q,"timeout":"20s","command":%q}`, lens, ref, command)
}

func writePlan(t *testing.T, reviews ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(path, []byte(`{"schemaVersion":1,"reviews":[`+strings.Join(reviews, ",")+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunReviewsRunsGatesOnceAndReviewersTogether(t *testing.T) {
	marks := t.TempDir()
	gateRuns := filepath.Join(marks, "gates")
	root, flags := reviewUnit(t, "echo run &gt;&gt; "+gateRuns)
	// Each reviewer waits for the other's mark, so run one after the other neither can pass.
	meet := func(me, other, say string) string {
		return fmt.Sprintf("touch %[1]s/%[2]s; i=0; while [ ! -e %[1]s/%[3]s ]; do i=$((i+1)); [ $i -gt 100 ] && exit 9; sleep 0.1; done; echo '%[4]s'", marks, me, other, say)
	}
	plan := writePlan(t, planned("security", "s", meet("a", "b", "PASS: fine")), planned("adversarial", "x", meet("b", "a", "FAIL: broken")))
	var out, stderr bytes.Buffer
	code, err := Run(root, []string{"run-reviews", "unit", "001", plan}, flags, &out, &stderr)
	if err != nil || code != 1 {
		t.Fatalf("code=%d err=%v stderr=%s", code, err, &stderr)
	}
	if body, _ := os.ReadFile(gateRuns); string(body) != "run\n" {
		t.Fatalf("gates ran %q, want once", body)
	}
	state, _ := execstate.Read(root, "unit", "001", "a1")
	if state.Reviews["security"].Verdict != "passed" || state.Reviews["adversarial"].Verdict != "failed" || len(state.ReviewRounds) != 2 {
		t.Fatalf("state=%#v stderr=%s", state, &stderr)
	}
	if state.Reviews["security"].Provenance.ExecutionRef != "s" || state.Reviews["adversarial"].Provenance.ExecutionRef != "x" {
		t.Fatalf("provenance mixed up: %#v", state.Reviews)
	}
	if want := "security: passed: fine\nadversarial: failed: broken\n"; stderr.String() != want {
		t.Fatalf("stderr=%q want %q", &stderr, want)
	}
}

func TestRunReviewsStartsNoReviewerOnRedGates(t *testing.T) {
	root, flags := reviewUnit(t, "false")
	mark := filepath.Join(t.TempDir(), "started")
	var out, stderr bytes.Buffer
	code, err := Run(root, []string{"run-reviews", "unit", "001", writePlan(t, planned("security", "s", "touch "+mark+"; echo 'PASS: ok'"))}, flags, &out, &stderr)
	if err != nil || code != 1 || !strings.Contains(stderr.String(), "no reviewer was started") {
		t.Fatalf("code=%d err=%v stderr=%s", code, err, &stderr)
	}
	if _, err := os.Stat(mark); !os.IsNotExist(err) {
		t.Fatal("reviewer started on red gates")
	}
	if state, _ := execstate.Read(root, "unit", "001", "a1"); len(state.ReviewRounds) != 0 {
		t.Fatalf("recorded a review that never ran: %#v", state.ReviewRounds)
	}
}

func TestRunReviewsRejectsBadPlansBeforeGates(t *testing.T) {
	ok := planned("security", "s", "echo 'PASS: ok'")
	for name, reviews := range map[string][]string{
		"empty":         {},
		"same lens":     {ok, ok},
		"lens case":     {ok, planned("Security", "s2", "true")},
		"blank lens":    {ok, planned(" ", "s2", "true")},
		"path lens":     {planned("../x", "s", "true")},
		"no command":    {planned("security", "s", " ")},
		"no provenance": {`{"lens":"security","command":"true"}`},
		"unknown field": {strings.Replace(ok, `"lens"`, `"cmd":"x","lens"`, 1)},
		"bad timeout":   {strings.Replace(ok, "20s", "-1s", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			gateRuns := filepath.Join(t.TempDir(), "gates")
			root, flags := reviewUnit(t, "touch "+gateRuns)
			var out, stderr bytes.Buffer
			if code, err := Run(root, []string{"run-reviews", "unit", "001", writePlan(t, reviews...)}, flags, &out, &stderr); err == nil || code != 1 {
				t.Fatalf("accepted: code=%d err=%v", code, err)
			}
			if _, err := os.Stat(gateRuns); !os.IsNotExist(err) {
				t.Fatal("gates ran for a bad plan")
			}
		})
	}
}

// The maker in reviewUnit is openai, and its spec requires security.
func TestSameVendorSafetyReviewerIsRefusedBeforeGates(t *testing.T) {
	for name, tc := range map[string]struct {
		lens, vendor string
		refused      bool
	}{
		"same vendor":                {"security", "openai", true},
		"same vendor, other case":    {"security", "OpenAI", true},
		"other vendor":               {"security", "anthropic", false},
		"lens the spec does not ask": {"data-loss", "openai", false},
		"not a safety lens":          {"adversarial", "openai", false},
	} {
		t.Run(name, func(t *testing.T) {
			review := strings.Replace(planned(tc.lens, "s", "echo 'PASS: ok'"), "anthropic", tc.vendor, 1)
			for _, command := range []string{"run-review", "run-reviews"} {
				gateRuns := filepath.Join(t.TempDir(), "gates")
				root, flags := reviewUnit(t, "touch "+gateRuns)
				flags.Vendor = tc.vendor
				args := []string{"run-review", "unit", "001", tc.lens, "--", "echo 'PASS: ok'"}
				if command == "run-reviews" {
					args = []string{"run-reviews", "unit", "001", writePlan(t, review)}
				}
				var out, stderr bytes.Buffer
				code, err := Run(root, args, flags, &out, &stderr)
				_, statErr := os.Stat(gateRuns)
				if refused := err != nil && strings.Contains(err.Error(), "different model vendor"); refused != tc.refused || (code != 0) != tc.refused || os.IsNotExist(statErr) != tc.refused {
					t.Fatalf("%s: code=%d err=%v gates=%v stderr=%s", command, code, err, statErr, &stderr)
				}
			}
		})
	}
}
