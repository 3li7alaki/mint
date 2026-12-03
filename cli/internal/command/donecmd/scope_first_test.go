package donecmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/execstate"
	"mint/internal/notelist"
)

func TestDoneRefusesOutOfScopeBeforeGatesAndChecker(t *testing.T) {
	marks := t.TempDir()
	gate, checked := filepath.Join(marks, "gate"), filepath.Join(marks, "checked")
	root := checkerUnit(t, false, "touch "+gate)
	flags := Flags{CheckerExecutor: "claude", CheckerVendor: "anthropic", CheckerModel: "m", CheckerLocality: "local", CheckerExecutionRef: "check"}
	if err := os.WriteFile(filepath.Join(root, "stray.go"), []byte("package stray\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	flags.Checker, flags.JSON = "touch "+checked+"; echo 'ALLOW: fine'", true
	var out, stderr bytes.Buffer
	code, err := Run(root, []string{"unit", "001"}, flags, &out, &stderr)
	if err != nil || code != 1 {
		t.Fatalf("code=%d err=%v stderr=%s", code, err, &stderr)
	}
	var report struct {
		Pass    bool  `json:"pass"`
		Failed  []int `json:"failed"`
		Clauses []struct {
			Clause int     `json:"clause"`
			Reason *string `json:"reason"`
		} `json:"clauses"`
		ReceiptPath string `json:"receiptPath"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Pass || report.ReceiptPath != "" || len(report.Failed) != 1 || report.Failed[0] != 5 || len(report.Clauses) != 1 ||
		!strings.Contains(*report.Clauses[0].Reason, "stray.go") || !strings.Contains(*report.Clauses[0].Reason, "gates and checker were not run") {
		t.Fatalf("report=%s", &out)
	}
	for _, mark := range []string{gate, checked} {
		if _, err := os.Stat(mark); !os.IsNotExist(err) {
			t.Fatalf("%s ran for an out-of-scope diff", mark)
		}
	}
	if state, _ := execstate.Read(root, "unit", "001", "a1"); state.Status != "running" {
		t.Fatalf("status=%s", state.Status)
	}
	if body, err := notelist.Body(root, failNoteTopic("unit", "001")); err != nil || !strings.Contains(body, "stray.go") {
		t.Fatalf("refusal not noted: %q", body)
	}
	// Back in scope, done runs the gates again: the early check never replaces them.
	if err := os.Remove(filepath.Join(root, "stray.go")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(root, []string{"unit", "001"}, flags, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	for _, mark := range []string{gate, checked} {
		if _, err := os.Stat(mark); err != nil {
			t.Fatalf("%s did not run for an in-scope diff", mark)
		}
	}
}
