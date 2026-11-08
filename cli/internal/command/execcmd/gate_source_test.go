package execcmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"mint/internal/execstate"
	"mint/internal/statehome"
	"mint/internal/unitstore"
)

func TestRunReviewRejectsSourceChangeWhileGatesRun(t *testing.T) {
	for _, mode := range []string{"legacy", "replay"} {
		t.Run(mode, func(t *testing.T) {
			root, flags := reviewUnit(t)
			cmd := exec.Command("git", "add", "app.go")
			cmd.Dir = root
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("track source: %v\n%s", err, out)
			}
			gate := `printf 'package app\nvar X = 3\n' > app.go`
			if mode == "replay" {
				// Model a maker editing the original source during replay gates.
				gate = `printf 'package app\nvar X = 3\n' > "$MINT_GATE_SOURCE_ROOT/app.go"`
			}
			t.Setenv("MINT_GATE_SOURCE_ROOT", root)
			spec := `<task><scope><can-modify>app.go</can-modify></scope><gates>tests: ` + gate + `</gates><reviews>security</reviews></task>`
			if err := statehome.Write(unitstore.SpecPath(root, "unit", "001"), []byte(spec)); err != nil {
				t.Fatal(err)
			}
			state, ok := execstate.Read(root, "unit", "001", "a1")
			if !ok {
				t.Fatal("missing attempt")
			}
			if mode == "legacy" {
				state.BaselineTree, state.BaselineRef, state.BaselineCommit = nil, nil, nil
				if err := statehome.WriteJSON(execstate.Path(root, "unit", "001", "a1"), state); err != nil {
					t.Fatal(err)
				}
			}
			marker := filepath.Join(t.TempDir(), "review-ran")
			t.Setenv("MINT_REVIEW_MARKER", marker)
			args := []string{"run-review", "unit", "001", "security", "--", `printf ran > "$MINT_REVIEW_MARKER"; printf 'PASS: checked\n'`}
			var out, stderr bytes.Buffer
			code, err := Run(root, args, flags, &out, &stderr)
			const want = "source changed while gates ran; rerun once the worktree is quiet"
			if code != 1 || err == nil || err.Error() != want || out.Len() != 0 {
				t.Fatalf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
			}
			state, ok = execstate.Read(root, "unit", "001", "a1")
			if !ok || len(state.Reviews) != 0 || state.CompletedAt != nil || state.Gates["tests"] != "pass" {
				t.Fatalf("attempt after source change: %#v", state)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("reviewer ran against changed source: %v", err)
			}
			if source, err := os.ReadFile(filepath.Join(root, "app.go")); err != nil || string(source) != "package app\nvar X = 3\n" {
				t.Fatalf("gate did not change tracked source: %q err=%v", source, err)
			}
		})
	}
}
