package receipt

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"mint/internal/floor"
	"mint/internal/snapshot"
)

func TestBaselineProvenanceIsOptionalAndPortable(t *testing.T) {
	root := repo(t)
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	source, err := snapshot.Capture(root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, withTarget := range []bool{false, true} {
		attempt := "legacy"
		input := floor.Input{Verdict: map[string]any{"executor": "test", "vendor": "other", "model": "test", "locality": "local", "executionRef": "checker"}}
		if withTarget {
			attempt = "target"
			input.BaseCommit, input.Target = "base-commit", "origin/main"
		}
		record, err := New(NewOptions{Slug: "unit", SpecID: "001", AttemptID: attempt, Terminal: "done-verified", Snapshot: source, Result: floor.Result{Pass: true}, Input: input, IssuedAt: time.Unix(1, 0)})
		if err != nil {
			t.Fatal(err)
		}
		path, err := Store(root, record)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"baseCommit", "target"} {
			if _, present := fields[name]; present != withTarget {
				t.Fatalf("%s presence=%v want %v", name, present, withTarget)
			}
		}
		loaded, err := Read(path)
		if err != nil || loaded.BaseCommit != input.BaseCommit || loaded.Target != input.Target {
			t.Fatalf("loaded=%#v err=%v", loaded, err)
		}
		if validation := Validate(root, loaded); !validation.Valid || !validation.Current {
			t.Fatalf("validation=%#v", validation)
		}
	}
}
