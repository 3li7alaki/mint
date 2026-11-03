package snapshot

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBaselinePinAndDeleteRejectNamespaceLookalikes(t *testing.T) {
	for _, ref := range []string{"refs/heads/x", "refs/mint/other/x", "refs/mint/baselines-evil/x", "refs/mint/baselinesx", "refs/mint/baselines"} {
		t.Run(ref, func(t *testing.T) {
			root := newRepo(t)
			gitRun(t, root, "commit", "--allow-empty", "-qm", "base")
			commit, err := git(root, "rev-parse", "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			commit = strings.TrimSpace(commit)
			gitRun(t, root, "update-ref", ref, commit)
			tree, err := CaptureTree(root)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := PinBaseline(root, ref, tree); err == nil || !strings.Contains(err.Error(), "must start with") {
				t.Fatalf("pin accepted outside namespace: %v", err)
			}
			if err := DeleteBaselineRef(root, ref, commit); err == nil || !strings.Contains(err.Error(), "must start with") {
				t.Fatalf("delete accepted outside namespace: %v", err)
			}
			if got, err := git(root, "rev-parse", ref); err != nil || strings.TrimSpace(got) != commit {
				t.Fatalf("outside ref changed: %q, %v", got, err)
			}
		})
	}
}

func TestDeleteBaselineRefGuardsOldValue(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("GIT_DEFAULT_HASH", format)
			root := newRepo(t)
			tree, err := CaptureTree(root)
			if err != nil {
				t.Fatal(err)
			}
			ref := BaselineRefPrefix + "0123456789abcdef/unit/001/a1/0123456789abcdef"
			commit, err := PinBaseline(root, ref, tree)
			if err != nil {
				t.Fatal(err)
			}
			for _, wrong := range []string{"", strings.Repeat("f", len(commit)), "--no-deref"} {
				if err := DeleteBaselineRef(root, ref, wrong); err == nil {
					t.Fatalf("unguarded deletion accepted with old value %q", wrong)
				}
				if got, err := git(root, "rev-parse", ref); err != nil || strings.TrimSpace(got) != commit {
					t.Fatalf("guarded ref changed: %q, %v", got, err)
				}
			}
			remote := filepath.Join(t.TempDir(), "origin.git")
			gitRun(t, root, "clone", "--mirror", "-q", root, remote)
			if err := DeleteBaselineRef(root, ref, commit); err != nil {
				t.Fatal(err)
			}
			if _, err := git(root, "show-ref", "--verify", ref); err == nil {
				t.Fatal("baseline ref survived deletion")
			}
			if got, err := git(remote, "rev-parse", ref); err != nil || strings.TrimSpace(got) != commit {
				t.Fatalf("remote copy changed: %q, %v", got, err)
			}
		})
	}
}

func TestDeleteBaselineRefDoesNotFollowSymbolicRefs(t *testing.T) {
	root := newRepo(t)
	gitRun(t, root, "commit", "--allow-empty", "-qm", "base")
	commit, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	commit = strings.TrimSpace(commit)
	ref := BaselineRefPrefix + "0123456789abcdef/unit/001/a1/0123456789abcdef"
	gitRun(t, root, "update-ref", "refs/heads/keep", commit)
	gitRun(t, root, "symbolic-ref", ref, "refs/heads/keep")
	if err := DeleteBaselineRef(root, ref, commit); err != nil {
		t.Fatal(err)
	}
	if got, err := git(root, "rev-parse", "refs/heads/keep"); err != nil || strings.TrimSpace(got) != commit {
		t.Fatalf("deletion followed symbolic ref outside namespace: %q, %v", got, err)
	}
	if _, err := git(root, "symbolic-ref", "-q", ref); err == nil {
		t.Fatal("symbolic baseline ref survived deletion")
	}
}

func TestPinBaselineSeparatesStderrFromCommitID(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "warning"
		if fail {
			name = "failure"
		}
		t.Run(name, func(t *testing.T) {
			root := newRepo(t)
			tree, err := CaptureTree(root)
			if err != nil {
				t.Fatal(err)
			}
			realGit, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			shim := t.TempDir()
			write(t, filepath.Join(shim, "git"), `#!/bin/sh
for arg in "$@"; do
    if [ "$arg" = "commit-tree" ]; then
        echo 'test commit-tree diagnostic' >&2
        if [ "$MINT_TEST_COMMIT_FAIL" = 1 ]; then exit 1; fi
        break
    fi
done
exec "$MINT_TEST_REAL_GIT" "$@"
`)
			if err := os.Chmod(filepath.Join(shim, "git"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("MINT_TEST_REAL_GIT", realGit)
			t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("MINT_TEST_COMMIT_FAIL", "0")
			if fail {
				t.Setenv("MINT_TEST_COMMIT_FAIL", "1")
			}
			ref := BaselineRefPrefix + "0123456789abcdef/unit/001/a1/0123456789abcdef"
			commit, err := PinBaseline(root, ref, tree)
			if fail {
				if err == nil || !strings.Contains(err.Error(), "test commit-tree diagnostic") {
					t.Fatalf("commit-tree stderr missing from error: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, err := git(root, "rev-parse", ref); err != nil || strings.TrimSpace(got) != commit {
				t.Fatalf("warning corrupted commit ID %q: %q, %v", commit, got, err)
			}
		})
	}
}
