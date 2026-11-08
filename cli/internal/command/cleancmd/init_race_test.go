package cleancmd

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"mint/internal/execstate"
	"mint/internal/snapshot"
	"mint/internal/statehome"
	"mint/internal/unitstore"
)

func TestCleanSkipsBaselineWhileInitHoldsAttemptLock(t *testing.T) {
	root := cleanRepo(t)
	unlock, err := execstate.TryLockAttempt(root, "unit", "001", "a1")
	if err != nil || unlock == nil {
		t.Fatalf("lock=%v err=%v", unlock != nil, err)
	}
	defer unlock()
	tree, err := snapshot.CaptureTree(root)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimPrefix(statehome.Resolve(root).WorktreeID, "sha256:")
	ref := snapshot.BaselineRefPrefix + id[:16] + "/unit/001/a1/0123456789abcdef"
	commit, err := snapshot.PinBaseline(root, ref, tree)
	if err != nil {
		t.Fatal(err)
	}
	// This is init's window between pinning its ref and writing attempt state.
	for _, yes := range []bool{false, true} {
		var out bytes.Buffer
		ending := "re-run with --yes after confirming no mint process is writing this worktree\n"
		if yes {
			ending = "removed 1 orphanable state file(s)\n"
		}
		want := "1 orphanable lock file(s) and 0 incomplete completion claim(s) in this worktree state\n" + ending
		if code, err := Run(root, Flags{Yes: yes}, &out); err != nil || code != 0 || out.String() != want {
			t.Fatalf("yes=%v code=%d err=%v output=%q", yes, code, err, &out)
		}
		if got := cleanGit(t, root, "rev-parse", ref); got != commit {
			t.Fatal("clean deleted initializing baseline")
		}
		if _, err := os.Stat(unitstore.AttemptLockPath(root, "unit", "001", "a1")); (yes && !os.IsNotExist(err)) || (!yes && err != nil) {
			t.Fatalf("unexpected lock status: yes=%v err=%v", yes, err)
		}
	}
	unlock()
	var out bytes.Buffer
	if code, err := Run(root, Flags{Yes: true}, &out); err != nil || code != 0 || !strings.Contains(out.String(), "removed 1 stale baseline ref(s)") {
		t.Fatalf("released lock: code=%d err=%v output=%q", code, err, &out)
	}
}

func TestCleanRemovesStaleLockWithLiveBaseline(t *testing.T) {
	root := cleanRepo(t)
	state := cleanAttempt(t, root, "a1")
	lock := unitstore.AttemptLockPath(root, "unit", "001", "a1")
	if err := statehome.Write(lock, nil); err != nil {
		t.Fatal(err)
	}
	for _, yes := range []bool{false, true} {
		var out bytes.Buffer
		ending := "re-run with --yes after confirming no mint process is writing this worktree\n"
		if yes {
			ending = "removed 1 orphanable state file(s)\n"
		}
		want := "1 orphanable lock file(s) and 0 incomplete completion claim(s) in this worktree state\n" + ending
		if code, err := Run(root, Flags{Yes: yes}, &out); err != nil || code != 0 || out.String() != want {
			t.Fatalf("yes=%v code=%d err=%v output=%q", yes, code, err, &out)
		}
		if _, err := os.Stat(lock); (yes && !os.IsNotExist(err)) || (!yes && err != nil) {
			t.Fatalf("unexpected lock status: yes=%v err=%v", yes, err)
		}
		if got := cleanGit(t, root, "rev-parse", *state.BaselineRef); got != *state.BaselineCommit {
			t.Fatal("clean deleted live baseline")
		}
	}
	var out bytes.Buffer
	if code, err := Run(root, Flags{Yes: true}, &out); err != nil || code != 0 || out.String() != "nothing to clean\n" {
		t.Fatalf("repeat clean: code=%d err=%v output=%q", code, err, &out)
	}
	if got := cleanGit(t, root, "rev-parse", *state.BaselineRef); got != *state.BaselineCommit {
		t.Fatal("clean deleted live baseline after removing stale lock")
	}
}
