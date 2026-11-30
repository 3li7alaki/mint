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
		if code, err := Run(root, Flags{Yes: yes}, &out); err != nil || code != 0 || out.String() != "nothing to clean\n" {
			t.Fatalf("yes=%v code=%d err=%v output=%q", yes, code, err, &out)
		}
		if got := cleanGit(t, root, "rev-parse", ref); got != commit {
			t.Fatal("clean deleted initializing baseline")
		}
		if _, err := os.Stat(unitstore.AttemptLockPath(root, "unit", "001", "a1")); err != nil {
			t.Fatalf("clean removed a held lock: %v", err)
		}
	}
	unlock()
	var out bytes.Buffer
	if code, err := Run(root, Flags{Yes: true}, &out); err != nil || code != 0 || !strings.Contains(out.String(), "removed 1 stale baseline ref(s)") {
		t.Fatalf("released lock: code=%d err=%v output=%q", code, err, &out)
	}
}

// A lock file a dead process left behind (saqr p3, 2026-11-21) no longer blocks writers:
// flock is released by the kernel, so the leftover file is just reopened and locked.
func TestLeftoverLockFileDoesNotBlockWriters(t *testing.T) {
	root := cleanRepo(t)
	cleanAttempt(t, root, "a1")
	lock := unitstore.AttemptLockPath(root, "unit", "001", "a1")
	if err := statehome.Write(lock, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := execstate.SetStatus(root, "unit", "001", "budget-exhausted", "a1", nil); err != nil {
		t.Fatalf("leftover lock blocked a writer: %v", err)
	}
	var out bytes.Buffer
	if code, err := Run(root, Flags{Yes: true}, &out); err != nil || code != 0 {
		t.Fatalf("clean: code=%d err=%v output=%q", code, err, &out)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("clean removed a lock file: %v", err)
	}
}
