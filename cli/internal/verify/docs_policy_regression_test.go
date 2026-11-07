package verify

import (
	"os"
	"path/filepath"
	"testing"

	"mint/internal/execstate"
	"mint/internal/statehome"
	"mint/internal/unitstore"
)

func TestDocsOnlyRunsDeclaredGates(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, legacy := range []bool{false, true} {
		mode := "replay"
		if legacy {
			mode = "in-place"
		}
		for _, file := range []string{"AGENTS.md", "testdata/input.txt", "docs/guide.md"} {
			for _, status := range []string{"pass", "fail"} {
				t.Run(mode+"/"+file+"/"+status, func(t *testing.T) {
					root := repo(t)
					t.Setenv("MINT_STATE_HOME", t.TempDir())
					command := "printf 'policy ran\\n'"
					if status == "fail" {
						command += "; false"
					}
					spec := unitstore.SpecPath(root, "unit", "001")
					write(t, spec, "<task><gates>policy: "+command+"</gates></task>")
					maker := &execstate.Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
					state, err := execstate.Init(root, "unit", "001", "a1", maker)
					if err != nil {
						t.Fatal(err)
					}
					if legacy {
						state.BaselineTree = nil
						if err := statehome.WriteJSON(execstate.Path(root, "unit", "001", "a1"), state); err != nil {
							t.Fatal(err)
						}
					}
					write(t, filepath.Join(root, file), "changed documentation\n")
					result := Run(root, "unit", "001", "a1", spec)
					if result.Error != "" || result.Tier != "full" || result.Mode != mode || !result.Declared || result.OK != (status == "pass") || result.Results["policy"] != status {
						t.Fatalf("result=%#v", result)
					}
					body, err := os.ReadFile(result.Logs["policy"])
					if err != nil || string(body) != "policy ran\n" {
						t.Fatalf("gate output=%q err=%v", body, err)
					}
					state, ok := execstate.Read(root, "unit", "001", "a1")
					if !ok || state.Gates["tier"] != "full" || state.Gates["policy"] != status {
						t.Fatalf("recorded state=%#v", state)
					}
				})
			}
		}
	}
}

func TestDocsOnlyWithoutDeclaredGatesStillSkips(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, gates := range []string{"", "<gates> \n </gates>"} {
		t.Run(gates, func(t *testing.T) {
			root := repo(t)
			t.Setenv("MINT_STATE_HOME", t.TempDir())
			spec := unitstore.SpecPath(root, "unit", "001")
			write(t, spec, "<task>"+gates+"</task>")
			maker := &execstate.Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
			if _, err := execstate.Init(root, "unit", "001", "a1", maker); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(root, "README.md"), "changed documentation\n")
			result := Run(root, "unit", "001", "a1", spec)
			if result.Error != "" || !result.OK || result.Tier != "skip" || !result.Declared || len(result.Results) != 0 {
				t.Fatalf("result=%#v", result)
			}
			if _, err := os.Stat(unitstore.GateLogDir(root, "unit", "001", "a1")); !os.IsNotExist(err) {
				t.Fatalf("gate logs exist without declared gates: %v", err)
			}
		})
	}
}
