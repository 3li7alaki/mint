package execstate

import (
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/snapshot"
	"mint/internal/statehome"
	"mint/internal/unitstore"
)

func TestInitPinsDistinctRefsForLinkedWorktrees(t *testing.T) {
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	baselineGit(t, root, "init", "-q")
	baselineGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "base")
	linked := filepath.Join(t.TempDir(), "linked")
	baselineGit(t, root, "worktree", "add", "-qb", "linked", linked)
	maker := &Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
	var refs []string
	for _, worktree := range []string{root, linked} {
		writeBaselineSpec(t, worktree)
		state, err := Init(worktree, "unit", "001", "a1", maker)
		if err != nil {
			t.Fatal(err)
		}
		state, ok := Read(worktree, "unit", "001", "a1")
		if !ok || state.BaselineRef == nil || state.BaselineCommit == nil || state.BaselineTree == nil {
			t.Fatalf("missing baseline state: %#v", state)
		}
		id := strings.TrimPrefix(statehome.Resolve(worktree).WorktreeID, "sha256:")
		prefix := "refs/mint/baselines/" + id[:16] + "/unit/001/a1/"
		suffix := strings.TrimPrefix(*state.BaselineRef, prefix)
		if _, err := hex.DecodeString(suffix); err != nil || len(suffix) != 16 || suffix != strings.ToLower(suffix) {
			t.Fatalf("ref=%q want=%q followed by 16 lowercase hex characters", *state.BaselineRef, prefix)
		}
		want := *state.BaselineRef
		if got := baselineGit(t, worktree, "rev-parse", want); got != *state.BaselineCommit {
			t.Fatalf("commit=%q want=%q", got, *state.BaselineCommit)
		}
		if got := baselineGit(t, worktree, "rev-parse", want+"^{tree}"); got != *state.BaselineTree {
			t.Fatalf("tree=%q want=%q", got, *state.BaselineTree)
		}
		refs = append(refs, want)
	}
	if refs[0] == refs[1] {
		t.Fatal("linked worktrees used the same baseline ref")
	}
	for _, ref := range refs {
		baselineGit(t, root, "show-ref", "--verify", ref)
	}
}

func TestInitPinFailureWritesNoAttempt(t *testing.T) {
	for _, attemptID := range []string{"existing", "invalid..name"} {
		t.Run(attemptID, func(t *testing.T) {
			t.Setenv("MINT_STATE_HOME", t.TempDir())
			t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			root := t.TempDir()
			baselineGit(t, root, "init", "-q")
			writeBaselineSpec(t, root)
			if attemptID == "existing" {
				tree, err := snapshot.CaptureTree(root)
				if err != nil {
					t.Fatal(err)
				}
				id := strings.TrimPrefix(statehome.Resolve(root).WorktreeID, "sha256:")
				ref := "refs/mint/baselines/" + id[:16] + "/unit/001/" + attemptID
				if _, err := snapshot.PinBaseline(root, ref, tree); err != nil {
					t.Fatal(err)
				}
			}
			maker := &Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
			if _, err := Init(root, "unit", "001", attemptID, maker); err == nil || !strings.Contains(err.Error(), "Pin baseline tree") {
				t.Fatalf("pin failure not returned: %v", err)
			}
			if _, err := os.Stat(Path(root, "unit", "001", attemptID)); !os.IsNotExist(err) {
				t.Fatalf("failed init wrote attempt: %v", err)
			}
		})
	}
}

func TestInitWriteFailureRemovesBaselineRef(t *testing.T) {
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	baselineGit(t, root, "init", "-q")
	writeBaselineSpec(t, root)
	path := Path(root, "unit", "001", "a1")
	// A directory permits the attempt lock but makes the exclusive state write fail.
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	maker := &Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
	_, err := Init(root, "unit", "001", "a1", maker)
	var writeErr *os.PathError
	if !errors.As(err, &writeErr) || writeErr.Op != "open" || writeErr.Path != path || !os.IsExist(err) {
		t.Fatalf("original write error not returned: %v", err)
	}
	if refs := baselineGit(t, root, "for-each-ref", "--format=%(refname)", "refs/mint/baselines/"); refs != "" {
		t.Fatalf("failed init left baseline refs: %s", refs)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(root, "unit", "001", "a1", maker); err != nil {
		t.Fatalf("retry after write failure: %v", err)
	}
}

func writeBaselineSpec(t *testing.T, root string) {
	t.Helper()
	path := unitstore.SpecPath(root, "unit", "001")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("<task/>"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func baselineGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
