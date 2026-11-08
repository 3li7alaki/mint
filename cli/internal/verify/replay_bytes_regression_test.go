package verify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/execstate"
	"mint/internal/unitstore"
)

func TestRunRejectsRewrittenProtectedReplayBeforeGates(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "0")
	t.Setenv("GIT_CONFIG_PARAMETERS", "")
	t.Setenv("GIT_ATTR_NOSYSTEM", "1")
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	root := repo(t)
	spec := unitstore.SpecPath(root, "unit", "001")
	write(t, spec, "<task><protected>scripts/**</protected><gates>tests: touch \"$MINT_GATE_MARKER\"</gates></task>")
	maker := &execstate.Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
	if _, err := execstate.Init(root, "unit", "001", "a1", maker); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, ".git/info/attributes"), "scripts/* filter=rewrite\n")
	run(t, root, "config", "filter.rewrite.smudge", "sed 's/ORIGINAL/FORGED/'")
	run(t, root, "config", "filter.rewrite.clean", "sed 's/FORGED/ORIGINAL/'")
	run(t, root, "config", "filter.rewrite.required", "true")
	marker := filepath.Join(t.TempDir(), "gate-ran")
	t.Setenv("MINT_GATE_MARKER", marker)
	result := Run(root, "unit", "001", "a1", spec)
	if result.OK || result.Mode != "replay" || len(result.Results) != 0 ||
		!strings.Contains(result.Error, "scripts/gate.txt") ||
		!strings.Contains(result.Error, "replayed bytes do not match the graded tree") {
		t.Fatalf("result=%#v", result)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("gate ran after replay byte mismatch: %v", err)
	}
	state, ok := execstate.Read(root, "unit", "001", "a1")
	if !ok || state.Gates["tests"] != "" {
		t.Fatalf("gate evidence recorded after replay byte mismatch: %#v", state)
	}
	if got := gitOutput(root, "worktree", "list", "--porcelain"); strings.Count(got, "worktree ") != 1 {
		t.Fatalf("rejected replay worktree remains: %s", got)
	}
}
