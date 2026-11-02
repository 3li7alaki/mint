package snapshot

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCaptureStableAcrossCommitAndChangesWithSource(t *testing.T) {
	root := newRepo(t)
	write(t, filepath.Join(root, "app.txt"), "one\n")
	gitRun(t, root, "add", "app.txt")
	before := capture(t, root)
	gitRun(t, root, "commit", "-m", "add app")
	afterCommit := capture(t, root)
	if before.Digest != afterCommit.Digest {
		t.Fatalf("content-identical commit changed digest: %s != %s", before.Digest, afterCommit.Digest)
	}
	write(t, filepath.Join(root, "app.txt"), "two\n")
	afterChange := capture(t, root)
	if before.Digest == afterChange.Digest {
		t.Fatal("source change did not change digest")
	}
}

func TestCaptureDeletionStableAcrossCommit(t *testing.T) {
	root := newRepo(t)
	write(t, filepath.Join(root, "keep.txt"), "keep\n")
	write(t, filepath.Join(root, "remove.txt"), "remove\n")
	gitRun(t, root, "add", "keep.txt", "remove.txt")
	gitRun(t, root, "commit", "-m", "base")
	if err := os.Remove(filepath.Join(root, "remove.txt")); err != nil {
		t.Fatal(err)
	}
	before := capture(t, root)
	gitRun(t, root, "add", "-u")
	gitRun(t, root, "commit", "-m", "remove file")
	after := capture(t, root)
	if before.Digest != after.Digest {
		t.Fatalf("reviewed deletion changed digest on commit: %s != %s", before.Digest, after.Digest)
	}
}

func TestCaptureIncludesAllRelevantUntrackedSource(t *testing.T) {
	root := newRepo(t)
	write(t, filepath.Join(root, "tracked.txt"), "tracked\n")
	gitRun(t, root, "add", "tracked.txt")
	first := capture(t, root)
	write(t, filepath.Join(root, "untracked.txt"), "new\n")
	second := capture(t, root)
	if first.Digest == second.Digest {
		t.Fatal("untracked source was not included")
	}
	write(t, filepath.Join(root, ".mint", "receipts", "local.json"), "evidence\n")
	third := capture(t, root)
	if second.Digest == third.Digest {
		t.Fatal("repository-local .mint content was incorrectly excluded")
	}
}

func TestCaptureWorksFromLinkedWorktree(t *testing.T) {
	root := newRepo(t)
	write(t, filepath.Join(root, "app.txt"), "one\n")
	gitRun(t, root, "add", "app.txt")
	gitRun(t, root, "commit", "-m", "base")
	worktree := filepath.Join(t.TempDir(), "linked")
	gitRun(t, root, "worktree", "add", "-b", "feature", worktree)
	// Capture canonicalizes, and on macOS t.TempDir() hands back a /var symlink
	// into /private/var, so the expectation has to be resolved too.
	want, err := filepath.EvalSymlinks(worktree)
	if err != nil {
		t.Fatal(err)
	}
	source := capture(t, worktree)
	if source.WorktreeRoot != want {
		t.Fatalf("worktreeRoot=%q want %q", source.WorktreeRoot, want)
	}
	if source.CommonGitDir == "" || source.CommonGitDir == filepath.Join(want, ".git") {
		t.Fatalf("commonGitDir not resolved for linked worktree: %q", source.CommonGitDir)
	}
}

func TestCaptureDigestPortableAcrossClonesAndWorktrees(t *testing.T) {
	root := portableRepo(t)
	clone := filepath.Join(t.TempDir(), "clone")
	gitRun(t, root, "clone", "--quiet", root, clone)
	worktree := filepath.Join(t.TempDir(), "linked")
	gitRun(t, root, "worktree", "add", "-b", "feature", worktree)
	for _, path := range []string{clone, worktree} {
		write(t, filepath.Join(path, "untracked.txt"), "untracked\n")
	}
	want := capture(t, root)
	if got := capture(t, clone); got.RepositoryID == want.RepositoryID {
		t.Fatal("distinct clones share a local repository ID")
	}
	if got := capture(t, worktree); got.RepositoryID != want.RepositoryID {
		t.Fatal("linked worktree lost its shared local repository ID")
	}
	for _, tc := range []struct{ name, root string }{{"original", root}, {"clone", clone}, {"linked", worktree}} {
		t.Run(tc.name, func(t *testing.T) {
			if got := capture(t, tc.root); got.Digest != want.Digest {
				t.Fatalf("identical source digest = %s, want %s", got.Digest, want.Digest)
			}
			for _, body := range []string{"ignored\n", "changed\n"} {
				write(t, filepath.Join(tc.root, "ignored.txt"), body)
				if got := capture(t, tc.root); got.Digest != want.Digest {
					t.Fatal("ignored file changed digest")
				}
			}
			write(t, filepath.Join(tc.root, "tracked.txt"), "Tracked\n")
			if got := capture(t, tc.root); got.Digest == want.Digest {
				t.Fatal("one-byte source change did not change digest")
			}
		})
	}
}

func TestCaptureV2DigestGolden(t *testing.T) {
	source := capture(t, portableRepo(t))
	const want = "sha256:d20fa86db3ca0229e3b9434282d3ce194821922c8bb3b8ea7b8b1254e1171511"
	if source.Version != 2 || source.FileCount != 5 || source.Digest != want {
		t.Fatalf("v2 snapshot = %#v, want digest %s with 5 files", source, want)
	}
}

func portableRepo(t *testing.T) string {
	t.Helper()
	root := newRepo(t)
	write(t, filepath.Join(root, ".gitignore"), "ignored.txt\n")
	write(t, filepath.Join(root, "tracked.txt"), "tracked\n")
	write(t, filepath.Join(root, "run.sh"), "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(filepath.Join(root, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("tracked.txt", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "base")
	write(t, filepath.Join(root, "untracked.txt"), "untracked\n")
	return root
}

func capture(t *testing.T, root string) Source {
	t.Helper()
	source, err := Capture(root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func newRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	gitRun(t, root, "init", "-q")
	gitRun(t, root, "config", "user.email", "test@example.com")
	gitRun(t, root, "config", "user.name", "Test")
	return root
}

func gitRun(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
