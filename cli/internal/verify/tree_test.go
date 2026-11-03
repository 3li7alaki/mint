package verify

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/execstate"
	"mint/internal/snapshot"
	"mint/internal/statehome"
	"mint/internal/unitstore"
)

func TestRunRecordsTreeStages(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, tc := range []struct {
		name, prepare, gate     string
		changed, failed, legacy bool
	}{
		{name: "no prepare"},
		{name: "ignored output", prepare: `printf generated > local.env`, gate: `test -f local.env`},
		{name: "tracked rewrite", prepare: `printf 'package app\n// PREPARED\n' > app.go`, gate: `grep -q PREPARED app.go`, changed: true},
		{name: "untracked output", prepare: `printf generated > generated.txt`, gate: `test -f generated.txt`, changed: true},
		{name: "gate rewrite", prepare: `true`, gate: `printf 'gate rewrite\n' > app.go`},
		{name: "failed prepare", prepare: `printf 'partial rewrite\n' > app.go; false`, changed: true, failed: true},
		{name: "legacy", prepare: `false`, legacy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := repo(t)
			t.Setenv("MINT_STATE_HOME", t.TempDir())
			marker := filepath.Join(t.TempDir(), "gate-ran")
			t.Setenv("MINT_TREE_GATE", marker)
			spec := unitstore.SpecPath(root, "unit", "001")
			prepare := ""
			if tc.prepare != "" {
				prepare = "<prepare>" + tc.prepare + "</prepare>"
			}
			gate := tc.gate
			if gate == "" {
				gate = `grep -q CANDIDATE app.go`
			}
			write(t, spec, `<task>`+prepare+`<gates>tests: `+gate+` && printf ran > "$MINT_TREE_GATE"</gates></task>`)
			maker := &execstate.Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
			state, err := execstate.Init(root, "unit", "001", "a1", maker)
			if err != nil {
				t.Fatal(err)
			}
			if tc.legacy {
				state.BaselineTree, state.BaselineRef, state.BaselineCommit = nil, nil, nil
				if err := statehome.WriteJSON(execstate.Path(root, "unit", "001", "a1"), state); err != nil {
					t.Fatal(err)
				}
			}
			write(t, filepath.Join(root, "app.go"), "package app\n// CANDIDATE\n")
			candidate, err := snapshot.CaptureTree(root)
			if err != nil {
				t.Fatal(err)
			}
			result := Run(root, "unit", "001", "a1", spec)
			if result.Error != "" || result.OK == tc.failed || result.PrepareFailed != tc.failed {
				t.Fatalf("result=%#v", result)
			}
			body, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(body, &fields); err != nil {
				t.Fatal(err)
			}
			if tc.legacy {
				for _, name := range []string{"candidateTree", "gradedTree", "preparedTree", "prepareChangedSources"} {
					if _, exists := fields[name]; exists {
						t.Fatalf("legacy field %s in %s", name, body)
					}
				}
			} else {
				if result.CandidateTree != candidate || result.GradedTree != candidate {
					t.Fatalf("tree identity=%#v want %q", result, candidate)
				}
				if tc.prepare == "" {
					if _, exists := fields["preparedTree"]; exists || result.PreparedTree != "" {
						t.Fatalf("unexpected prepared tree: %s", body)
					}
				} else if result.PreparedTree == "" || (result.PreparedTree != result.GradedTree) != tc.changed {
					t.Fatalf("prepared identity=%#v", result)
				}
				_, changed := fields["prepareChangedSources"]
				if result.PrepareChangedSources != tc.changed || changed != tc.changed {
					t.Fatalf("changed sources=%s want %v", body, tc.changed)
				}
			}
			_, err = os.Stat(marker)
			if tc.failed && !os.IsNotExist(err) || !tc.failed && err != nil {
				t.Fatalf("gate marker: %v", err)
			}
			if !tc.legacy {
				body, err := os.ReadFile(filepath.Join(root, "app.go"))
				if err != nil || !strings.Contains(string(body), "CANDIDATE") {
					t.Fatalf("maker source=%q err=%v", body, err)
				}
			}
		})
	}
}
