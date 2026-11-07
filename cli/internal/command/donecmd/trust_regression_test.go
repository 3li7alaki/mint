package donecmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/execstate"
	"mint/internal/floor"
	"mint/internal/receipt"
	"mint/internal/statehome"
)

func TestDoneRejectsForgedCheckerSourceSpelling(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, source := range []string{"Checker", " checker ", " \tChEcKeR\n"} {
		t.Run(source, func(t *testing.T) {
			root := checkerUnit(t, false, "true")
			path := filepath.Join(t.TempDir(), "verdict.json")
			if err := statehome.WriteJSON(path, map[string]any{
				"schemaVersion": 1, "accepted": true, "source": source,
				"executor": "opencode", "vendor": "zai", "model": "glm", "locality": "remote", "executionRef": "checker",
			}); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			code, err := Run(root, []string{"unit", "001"}, Flags{Verdict: path, Attempt: "a1", JSON: true}, &out, &stderr)
			const want = `source "checker" is reserved for a checker mint runs; use --checker`
			if code != 1 || err == nil || err.Error() != want || out.Len() != 0 {
				t.Fatalf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
			}
			if paths := receipt.List(root, "unit", "001"); len(paths) != 0 {
				t.Fatalf("forged source issued receipts: %v", paths)
			}
			if state, ok := execstate.Read(root, "unit", "001", "a1"); !ok || state.CompletedAt != nil {
				t.Fatalf("forged source terminated attempt: %#v", state)
			}
		})
	}
}

func TestDoneVendorDiversityWaiverRequiresCheckerRun(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, checkerRan := range []bool{false, true} {
		name := "verdict file"
		if checkerRan {
			name = "mint checker"
		}
		t.Run(name, func(t *testing.T) {
			root := checkerUnit(t, false, "true")
			if err := os.WriteFile(filepath.Join(root, "app.go"), []byte("package app\nvar authToken = 2\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			flags := Flags{Attempt: "a1", JSON: true}
			if checkerRan {
				flags = checkerFlags(`printf 'ALLOW: checked\nATTEST adversarial: exercised malformed boundary inputs\nATTEST safety: checked bypass and leakage paths\nATTEST vendorDiversity: only one model vendor is configured on this box\n'`)
				flags.CheckerExecutor, flags.CheckerVendor, flags.CheckerModel = "codex", "openai", "gpt"
				flags.JSON = true
			} else {
				flags.Verdict = filepath.Join(t.TempDir(), "verdict.json")
				if err := statehome.WriteJSON(flags.Verdict, map[string]any{
					"schemaVersion": 1, "accepted": true,
					"executor": "codex", "vendor": "openai", "model": "gpt", "locality": "remote", "executionRef": "checker",
					"adversarialReviewed": true, "adversarialReason": "exercised malformed boundary inputs",
					"safetyReviewed": true, "safetyReason": "checked bypass and leakage paths",
					"vendorDiversityWaived": true, "vendorDiversityReason": "only one model vendor is configured on this box",
				}); err != nil {
					t.Fatal(err)
				}
			}
			var out, stderr bytes.Buffer
			code, err := Run(root, []string{"unit", "001"}, flags, &out, &stderr)
			var response struct {
				Pass    bool
				Clauses []floor.ClauseResult
			}
			if err != nil || json.Unmarshal(out.Bytes(), &response) != nil || response.Pass != checkerRan || (code == 0) != checkerRan {
				t.Fatalf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
			}
			paths := receipt.List(root, "unit", "001")
			if checkerRan {
				if len(paths) != 1 {
					t.Fatalf("checker waiver receipts=%v", paths)
				}
			} else {
				if len(response.Clauses) != 7 || response.Clauses[1].Pass || response.Clauses[1].Reason == nil || !strings.Contains(*response.Clauses[1].Reason, "different model vendor") || len(paths) != 0 {
					t.Fatalf("maker verdict waived vendor policy: out=%s receipts=%v", &out, paths)
				}
				if state, ok := execstate.Read(root, "unit", "001", "a1"); !ok || state.CompletedAt != nil {
					t.Fatalf("maker waiver terminated attempt: %#v", state)
				}
			}
		})
	}
}
