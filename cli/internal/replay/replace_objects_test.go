package replay

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareIgnoresProtectedBlobReplacement(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_NO_REPLACE_OBJECTS", "")
	if err := os.Unsetenv("GIT_NO_REPLACE_OBJECTS"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_REPLACE_REF_BASE", "refs/replace/")
	t.Setenv("GIT_GRAFT_FILE", filepath.Join(t.TempDir(), "absent-grafts"))
	root := t.TempDir()
	run(t, root, "init", "-q")
	const path = "protected_test.go"
	const original = "package gate\n// Original protected assertions.\n"
	const weakened = "package gate\n// Assertions removed.\n"
	write(t, root, path, original)
	run(t, root, "add", ".")
	run(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "base")
	baseline := strings.TrimSpace(run(t, root, "rev-parse", "HEAD^{tree}"))
	blob := strings.TrimSpace(run(t, root, "rev-parse", "HEAD:"+path))
	write(t, root, path, weakened)
	replacement := strings.TrimSpace(run(t, root, "hash-object", "-w", path))
	run(t, root, "replace", blob, replacement)
	if got := run(t, root, "cat-file", "blob", blob); got != weakened {
		t.Fatalf("replacement fixture inactive: got %q", got)
	}

	worktree, err := Prepare(root, baseline, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := worktree.Close(); err != nil {
			t.Error(err)
		}
	})
	if len(worktree.Reverted) != 1 || worktree.Reverted[0] != path {
		t.Fatalf("protected path not reverted: %v", worktree.Reverted)
	}
	body, err := os.ReadFile(filepath.Join(worktree.Dir, path))
	if err != nil || string(body) != original {
		t.Fatalf("replayed protected content=%q want %q err=%v", body, original, err)
	}
	body, err = os.ReadFile(filepath.Join(root, path))
	if err != nil || string(body) != weakened {
		t.Fatalf("maker content=%q want %q err=%v", body, weakened, err)
	}
}
