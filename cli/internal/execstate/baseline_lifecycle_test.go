package execstate

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"mint/internal/snapshot"
	"mint/internal/statehome"
)

func TestInitRandomizesRefsAcrossRepositories(t *testing.T) {
	_, first := newBaselineAttempt(t)
	_, second := newBaselineAttempt(t)
	a := strings.Split(strings.TrimPrefix(*first.BaselineRef, snapshot.BaselineRefPrefix), "/")
	b := strings.Split(strings.TrimPrefix(*second.BaselineRef, snapshot.BaselineRefPrefix), "/")
	if len(a) != 5 || len(b) != 5 || a[4] == b[4] || *first.BaselineRef == *second.BaselineRef {
		t.Fatalf("baseline refs lack distinct random suffixes: %q, %q", *first.BaselineRef, *second.BaselineRef)
	}
}

func TestInitAfterManualStateRemovalKeepsOldRef(t *testing.T) {
	root, first := newBaselineAttempt(t)
	if err := os.Remove(Path(root, "unit", "001", "a1")); err != nil {
		t.Fatal(err)
	}
	second, err := Init(root, "unit", "001", "a1", first.Maker)
	if err != nil {
		t.Fatal(err)
	}
	if *first.BaselineRef == *second.BaselineRef {
		t.Fatal("re-init reused the leftover baseline ref")
	}
	for _, state := range []*State{first, second} {
		if got := baselineGit(t, root, "rev-parse", *state.BaselineRef); got != *state.BaselineCommit {
			t.Fatalf("baseline ref changed: %q", got)
		}
	}
}

func TestSetTerminalStatusDeletesBaselineAndPreservesEvidence(t *testing.T) {
	for _, status := range []string{"done-verified", "budget-exhausted", "stuck-escalated", "external-stop"} {
		t.Run(status, func(t *testing.T) {
			root, initial := newBaselineAttempt(t)
			if _, err := SetStatus(root, "unit", "001", status, "a1", nil); err != nil {
				t.Fatal(err)
			}
			state, ok := Read(root, "unit", "001", "a1")
			if !ok || state.Status != status || state.CompletedAt == nil || state.BaselineRef == nil ||
				*state.BaselineRef != *initial.BaselineRef || *state.BaselineCommit != *initial.BaselineCommit {
				t.Fatalf("terminal state unreadable or changed: %#v", state)
			}
			assertBaselineMissing(t, root, *initial.BaselineRef)
			before, err := os.ReadFile(Path(root, "unit", "001", "a1"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := SetStatus(root, "unit", "001", status, "a1", nil); err != nil {
				t.Fatalf("repeated terminal status: %v", err)
			}
			after, err := os.ReadFile(Path(root, "unit", "001", "a1"))
			if err != nil || string(before) != string(after) {
				t.Fatalf("repeated status rewrote evidence: %v", err)
			}
			if _, err := SetStatus(root, "unit", "001", "running", "a1", nil); err == nil {
				t.Fatal("terminal attempt returned to running")
			}
			if _, err := RecordGate(root, "unit", "001", "tests", "pass", "a1"); err == nil {
				t.Fatal("terminal evidence was mutable")
			}
		})
	}
}

func TestSetStatusToleratesMissingLegacyAndGuardedRefs(t *testing.T) {
	for _, mode := range []string{"missing", "legacy", "wrong-commit", "outside-namespace", "running"} {
		t.Run(mode, func(t *testing.T) {
			root, state := newBaselineAttempt(t)
			ref, commit := *state.BaselineRef, *state.BaselineCommit
			status := "external-stop"
			switch mode {
			case "missing", "legacy":
				if err := snapshot.DeleteBaselineRef(root, ref, commit); err != nil {
					t.Fatal(err)
				}
				if mode == "legacy" {
					state.BaselineRef, state.BaselineCommit = nil, nil
				}
			case "wrong-commit":
				wrong := strings.Repeat("f", len(commit))
				state.BaselineCommit = &wrong
			case "outside-namespace":
				ref = "refs/heads/keep"
				baselineGit(t, root, "update-ref", ref, commit)
				state.BaselineRef = &ref
			case "running":
				status = "running"
			}
			if err := statehome.WriteJSON(Path(root, "unit", "001", "a1"), state); err != nil {
				t.Fatal(err)
			}
			if _, err := SetStatus(root, "unit", "001", status, "a1", nil); err != nil {
				t.Fatal(err)
			}
			if got, ok := Read(root, "unit", "001", "a1"); !ok || got.Status != status {
				t.Fatalf("status was not persisted: %#v", got)
			}
			if mode == "missing" || mode == "legacy" {
				assertBaselineMissing(t, root, ref)
			} else if got := baselineGit(t, root, "rev-parse", ref); got != commit {
				t.Fatalf("ref changed: %q want %q", got, commit)
			}
		})
	}
}

func newBaselineAttempt(t *testing.T) (string, *State) {
	t.Helper()
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	baselineGit(t, root, "init", "-q")
	writeBaselineSpec(t, root)
	maker := &Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
	state, err := Init(root, "unit", "001", "a1", maker)
	if err != nil {
		t.Fatal(err)
	}
	return root, state
}

func assertBaselineMissing(t *testing.T, root, ref string) {
	t.Helper()
	cmd := exec.Command("git", "show-ref", "--verify", "--quiet", ref)
	cmd.Dir = root
	if err := cmd.Run(); err == nil {
		t.Fatalf("baseline ref still exists: %s", ref)
	} else if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
		t.Fatalf("check missing ref: %v", err)
	}
}
