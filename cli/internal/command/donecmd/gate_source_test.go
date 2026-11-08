package donecmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/execstate"
	"mint/internal/receipt"
	"mint/internal/statehome"
)

func TestDoneRejectsSourceChangeWhileGatesRun(t *testing.T) {
	for _, mode := range []string{"legacy", "replay"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			gate := `printf 'package app\nvar X = 3\n' > app.go`
			if mode == "replay" {
				// Model a maker editing the original source during replay gates.
				gate = `printf 'package app\nvar X = 3\n' > "$MINT_GATE_SOURCE_ROOT/app.go"`
			}
			root := checkerUnit(t, false, gate)
			t.Setenv("MINT_GATE_SOURCE_ROOT", root)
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
			marker := filepath.Join(t.TempDir(), "checker-ran")
			t.Setenv("MINT_CHECKER_MARKER", marker)
			flags := checkerFlags(`printf ran > "$MINT_CHECKER_MARKER"; printf 'ALLOW: checked\n'`)
			var out, stderr bytes.Buffer
			code, err := Run(root, []string{"unit", "001"}, flags, &out, &stderr)
			const want = "source changed while gates ran; rerun once the worktree is quiet"
			if code != 1 || err != nil || strings.TrimSpace(stderr.String()) != want || out.Len() != 0 {
				t.Fatalf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
			}
			if paths := receipt.List(root, "unit", "001"); len(paths) != 0 {
				t.Fatalf("source change issued receipts: %v", paths)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("checker ran against changed source: %v", err)
			}
			state, ok = execstate.Read(root, "unit", "001", "a1")
			if !ok || state.CompletedAt != nil || state.Gates["tests"] != "pass" {
				t.Fatalf("attempt after source change: %#v", state)
			}
			if source, err := os.ReadFile(filepath.Join(root, "app.go")); err != nil || string(source) != "package app\nvar X = 3\n" {
				t.Fatalf("gate did not change tracked source: %q err=%v", source, err)
			}
		})
	}
}
