package cleancmd

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/execstate"
	"mint/internal/snapshot"
	"mint/internal/statehome"
	"mint/internal/unitstore"
)

func TestCleanPrunesOnlyStaleBaselineRefs(t *testing.T) {
	root := cleanRepo(t)
	live := filepath.Join(t.TempDir(), "live\n\"linked")
	gone := filepath.Join(t.TempDir(), "gone")
	cleanGit(t, root, "worktree", "add", "-qb", "live", live)
	cleanGit(t, root, "worktree", "add", "-qb", "gone", gone)
	running := cleanAttempt(t, root, "running")
	linked := cleanAttempt(t, live, "running")
	removed := cleanAttempt(t, gone, "running")
	cleanGit(t, root, "worktree", "remove", gone)
	terminal := cleanAttempt(t, root, "terminal")
	if _, err := execstate.SetStatus(root, "unit", "001", "external-stop", "terminal", nil); err != nil {
		t.Fatal(err)
	}
	// Restore the pin to model a cleanup failure after the terminal write.
	cleanGit(t, root, "update-ref", *terminal.BaselineRef, *terminal.BaselineCommit)
	unknown := cleanAttempt(t, root, "unknown")
	if err := os.Remove(execstate.Path(root, "unit", "001", "unknown")); err != nil {
		t.Fatal(err)
	}
	mismatch := *running.BaselineRef + "-leftover"
	foreign := snapshot.BaselineRefPrefix + "ffffffffffffffff/unit/001/foreign/0123456789abcdef"
	unparseable := snapshot.BaselineRefPrefix + "legacy/unit/001/a1"
	outside := "refs/mint/other/keep"
	for _, ref := range []string{mismatch, foreign, unparseable, outside} {
		cleanGit(t, root, "update-ref", ref, *running.BaselineCommit)
	}
	stale := []string{*removed.BaselineRef, *terminal.BaselineRef, *unknown.BaselineRef, mismatch, foreign}
	kept := []string{*running.BaselineRef, *linked.BaselineRef, unparseable, outside}
	before := cleanGit(t, root, "for-each-ref", "--format=%(refname) %(objectname)")
	report := "5 stale baseline ref(s)\n1 unparseable baseline ref(s) (left untouched)\n"
	var out bytes.Buffer
	if code, err := Run(root, Flags{}, &out); err != nil || code != 0 {
		t.Fatalf("dry run: code=%d err=%v", code, err)
	}
	if want := report + "re-run with --yes after confirming no mint process is writing this worktree\n"; out.String() != want {
		t.Fatalf("dry run output=%q want=%q", out.String(), want)
	}
	if after := cleanGit(t, root, "for-each-ref", "--format=%(refname) %(objectname)"); before != after {
		t.Fatalf("dry run changed refs: before=%q after=%q", before, after)
	}
	out.Reset()
	if code, err := Run(root, Flags{Yes: true}, &out); err != nil || code != 0 {
		t.Fatalf("clean --yes: code=%d err=%v", code, err)
	}
	if want := report + "removed 5 stale baseline ref(s)\n"; out.String() != want {
		t.Fatalf("clean output=%q want=%q", out.String(), want)
	}
	for _, ref := range stale {
		cmd := exec.Command("git", "show-ref", "--verify", "--quiet", ref)
		cmd.Dir = root
		if err := cmd.Run(); err == nil {
			t.Errorf("stale ref survived: %s", ref)
		} else if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
			t.Fatalf("check stale ref: %v", err)
		}
	}
	for _, ref := range kept {
		if got := cleanGit(t, root, "rev-parse", ref); got != *running.BaselineCommit {
			t.Errorf("kept ref changed: %s=%s", ref, got)
		}
	}
	for _, worktree := range []string{root, live} {
		if state, ok := execstate.Read(worktree, "unit", "001", "running"); !ok || state.Status != "running" {
			t.Fatalf("running state changed: %#v", state)
		}
	}
	out.Reset()
	if code, err := Run(root, Flags{Yes: true}, &out); err != nil || code != 0 {
		t.Fatalf("repeat clean: code=%d err=%v", code, err)
	}
	if want := "1 unparseable baseline ref(s) (left untouched)\n"; out.String() != want {
		t.Fatalf("repeat clean output=%q want=%q", out.String(), want)
	}
}

func TestCleanPreservesExistingStateOutput(t *testing.T) {
	root := cleanRepo(t)
	dir := statehome.Resolve(root).Dir
	lock := filepath.Join(dir, "attempts", "orphan.lock")
	claim := filepath.Join(dir, "receipts", "orphan.completed")
	for _, path := range []string{lock, claim} {
		if err := statehome.Write(path, []byte("missing-receipt\n")); err != nil {
			t.Fatal(err)
		}
	}
	report := "1 incomplete completion claim(s) in this worktree state\n"
	for _, yes := range []bool{false, true} {
		t.Run(fmt.Sprintf("yes=%v", yes), func(t *testing.T) {
			var out bytes.Buffer
			if code, err := Run(root, Flags{Yes: yes}, &out); err != nil || code != 0 {
				t.Fatalf("clean: code=%d err=%v", code, err)
			}
			ending := "re-run with --yes after confirming no mint process is writing this worktree\n"
			if yes {
				ending = "removed 1 incomplete completion claim(s)\n"
			}
			if want := report + ending; out.String() != want {
				t.Fatalf("output=%q want=%q", out.String(), want)
			}
			if _, err := os.Stat(claim); (yes && !os.IsNotExist(err)) || (!yes && err != nil) {
				t.Fatalf("unexpected claim status: %v", err)
			}
			// Lock files are flock-held and never removed, or a live waiter and a newcomer split the lock.
			if _, err := os.Stat(lock); err != nil {
				t.Fatalf("clean removed a lock file: %v", err)
			}
		})
	}
}

func TestCleanNothingToCleanWithNoStaleRefs(t *testing.T) {
	root := cleanRepo(t)
	for _, running := range []bool{false, true} {
		if running {
			cleanAttempt(t, root, "running")
		}
		for _, yes := range []bool{false, true} {
			var out bytes.Buffer
			if code, err := Run(root, Flags{Yes: yes}, &out); err != nil || code != 0 {
				t.Fatalf("clean: code=%d err=%v", code, err)
			}
			if out.String() != "nothing to clean\n" {
				t.Fatalf("output=%q", out.String())
			}
		}
	}
}

func cleanRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	cleanGit(t, root, "init", "-q")
	cleanGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "base")
	return root
}

func cleanAttempt(t *testing.T, root, id string) *execstate.State {
	t.Helper()
	if err := statehome.Write(unitstore.SpecPath(root, "unit", "001"), []byte("<task/>")); err != nil {
		t.Fatal(err)
	}
	maker := &execstate.Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
	state, err := execstate.Init(root, "unit", "001", id, maker)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func cleanGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
