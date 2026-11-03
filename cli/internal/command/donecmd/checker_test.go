package donecmd

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mint/internal/receipt"
	"mint/internal/snapshot"
	"mint/internal/statehome"
	"mint/internal/unitstore"
)

func TestDoneCheckerAndReceiptRecordTreeStages(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, withPrepare := range []bool{false, true} {
		name, wantGate := "no prepare", "2"
		if withPrepare {
			name, wantGate = "protected and prepared", "3"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			inputPath := filepath.Join(dir, "checker.json")
			t.Setenv("MINT_TREE_CHECKER_INPUT", inputPath)
			t.Setenv("MINT_TREE_GATE", filepath.Join(dir, "gate-ran"))
			root := checkerUnit(t, withPrepare, `grep -q 'X = `+wantGate+`' app.go && touch "$MINT_TREE_GATE"`)
			if withPrepare {
				path := unitstore.SpecPath(root, "unit", "001")
				body, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				body = []byte(strings.Replace(string(body), "<gates>", `<prepare>printf 'package app\nvar X = 3\n' > app.go</prepare><gates>`, 1))
				if err := statehome.Write(path, body); err != nil {
					t.Fatal(err)
				}
			}
			candidate, err := snapshot.CaptureTree(root)
			if err != nil {
				t.Fatal(err)
			}
			flags := checkerFlags(`cat > "$MINT_TREE_CHECKER_INPUT"; test -f "$MINT_TREE_GATE" && printf 'ALLOW: checked trees\nATTEST tampering: reviewed protected edit\n'`)
			var out, stderr bytes.Buffer
			code, err := Run(root, []string{"unit", "001"}, flags, &out, &stderr)
			if err != nil || code != 0 {
				t.Fatalf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
			}
			paths := receipt.List(root, "unit", "001")
			if len(paths) != 1 {
				t.Fatalf("receipts=%v", paths)
			}
			record, err := receipt.Read(paths[0])
			if err != nil {
				t.Fatal(err)
			}
			evidence := record.Evidence
			if evidence.CandidateTree != candidate || evidence.GradedTree == "" || evidence.PrepareChangedSources != withPrepare {
				t.Fatalf("evidence=%#v candidate=%q", evidence, candidate)
			}
			if withPrepare {
				if evidence.GradedTree == candidate || evidence.PreparedTree == "" || evidence.PreparedTree == evidence.GradedTree || evidence.PreparedTree == candidate {
					t.Fatalf("three distinct trees missing: %#v", evidence)
				}
				for tree, want := range map[string]string{candidate: "2", evidence.GradedTree: "1", evidence.PreparedTree: "3"} {
					cmd := exec.Command("git", "show", tree+":app.go")
					cmd.Dir = root
					body, err := cmd.CombinedOutput()
					if err != nil || string(body) != "package app\nvar X = "+want+"\n" {
						t.Fatalf("tree %s content=%q err=%v", tree, body, err)
					}
				}
			} else if evidence.GradedTree != candidate || evidence.PreparedTree != "" {
				t.Fatalf("unprepared trees=%#v", evidence)
			}
			body, err := os.ReadFile(inputPath)
			if err != nil {
				t.Fatal(err)
			}
			var payload struct {
				Gates map[string]any `json:"gates"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatal(err)
			}
			body, err = json.Marshal(evidence)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(body, &fields); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"candidateTree", "gradedTree", "preparedTree", "prepareChangedSources"} {
				if got, want := payload.Gates[name], fields[name]; !reflect.DeepEqual(got, want) {
					t.Fatalf("checker %s=%v receipt=%v", name, got, want)
				}
			}
			if !receipt.Validate(root, record).Current {
				t.Fatal("prepare changed the maker's source snapshot")
			}
		})
	}
}
