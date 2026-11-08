package replay

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/snapshot"
)

func TestPrepareRejectsTamperedUntouchedProtectedBlob(t *testing.T) {
	const path = "scripts/untouched_test.go"
	root := byteReplayRepo(t, path)
	baseline := strings.TrimSpace(run(t, root, "rev-parse", "HEAD^{tree}"))
	blob := strings.TrimSpace(run(t, root, "rev-parse", "HEAD:"+path))
	const forged = "FORGED\n"
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := fmt.Fprintf(writer, "blob %d%c%s", len(forged), 0, forged); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	object := filepath.Join(root, ".git", "objects", blob[:2], blob[2:])
	if err := os.Chmod(object, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(object, compressed.Bytes(), 0o444); err != nil {
		t.Fatal(err)
	}
	if got := run(t, root, "cat-file", "blob", blob); got != forged {
		t.Fatalf("loose object tampering inactive: %q", got)
	}
	write(t, root, "worker.txt", "candidate change\n")
	changed, _, _, err := snapshot.ChangedSince(root, baseline)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range changed {
		if file == path {
			t.Fatal("protected file must be untouched in the candidate diff")
		}
	}
	assertReplayBytesRejected(t, root, baseline, path)
}

func TestPrepareRejectsProtectedCheckoutConversion(t *testing.T) {
	for _, tc := range []struct {
		name       string
		attributes string
		rule       string
		smudge     bool
	}{
		{"tracked smudge", ".gitattributes", "scripts/* filter=rewrite\n", true},
		{"shared info smudge", ".git/info/attributes", "scripts/* filter=rewrite\n", true},
		{"line endings", ".gitattributes", "scripts/* text eol=crlf\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const path = "scripts/untouched_test.go"
			root := byteReplayRepo(t, path)
			write(t, root, tc.attributes, tc.rule)
			run(t, root, "add", ".")
			run(t, root, "commit", "--allow-empty", "-qm", "attributes")
			baseline := strings.TrimSpace(run(t, root, "rev-parse", "HEAD^{tree}"))
			if tc.smudge {
				run(t, root, "config", "filter.rewrite.smudge", "sed 's/ORIGINAL/FORGED/'")
				// A filtered hash would hide the smudged bytes again.
				run(t, root, "config", "filter.rewrite.clean", "sed 's/FORGED/ORIGINAL/'")
				run(t, root, "config", "filter.rewrite.required", "true")
			}
			assertReplayBytesRejected(t, root, baseline, path)
		})
	}
}

func TestPrepareChecksProtectedLiteralPathsAndSkipsNonRegularEntries(t *testing.T) {
	const path = "scripts/-quoted\t[1]\n_test.go"
	root := byteReplayRepo(t, path)
	if err := os.Chmod(filepath.Join(root, path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-target", filepath.Join(root, "scripts/link")); err != nil {
		t.Fatal(err)
	}
	run(t, root, "add", ".")
	run(t, root, "commit", "-qm", "executable and symlink")
	commit := strings.TrimSpace(run(t, root, "rev-parse", "HEAD"))
	run(t, root, "update-index", "--add", "--cacheinfo", "160000,"+commit+",scripts/submodule")
	run(t, root, "commit", "-qm", "gitlink")
	baseline := strings.TrimSpace(run(t, root, "rev-parse", "HEAD^{tree}"))
	worktree, err := Prepare(root, baseline, []string{"scripts/**", "scripts/**"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := worktree.Close(); err != nil {
			t.Error(err)
		}
	})
	body, err := os.ReadFile(filepath.Join(worktree.Dir, path))
	if err != nil || string(body) != "ORIGINAL\n" {
		t.Fatalf("protected bytes=%q err=%v", body, err)
	}
	if target, err := os.Readlink(filepath.Join(worktree.Dir, "scripts/link")); err != nil || target != "missing-target" {
		t.Fatalf("replayed symlink=%q err=%v", target, err)
	}
}

func byteReplayRepo(t *testing.T, path string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "0")
	t.Setenv("GIT_CONFIG_PARAMETERS", "")
	t.Setenv("GIT_ATTR_NOSYSTEM", "1")
	root := t.TempDir()
	run(t, root, "init", "-q")
	run(t, root, "config", "user.name", "Test")
	run(t, root, "config", "user.email", "test@example.com")
	run(t, root, "config", "core.autocrlf", "false")
	write(t, root, path, "ORIGINAL\n")
	run(t, root, "add", ".")
	run(t, root, "commit", "-qm", "base")
	return root
}

func assertReplayBytesRejected(t *testing.T, root, baseline, path string) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	worktree, err := Prepare(root, baseline, []string{"scripts/**"})
	if err == nil {
		t.Cleanup(func() { _ = worktree.Close() })
		body, _ := os.ReadFile(filepath.Join(worktree.Dir, path))
		t.Fatalf("Prepare accepted rewritten protected bytes: %q", body)
	}
	if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "replayed bytes do not match the graded tree") {
		t.Fatalf("Prepare error=%v", err)
	}
	if got := run(t, root, "worktree", "list", "--porcelain"); strings.Count(got, "worktree ") != 1 {
		t.Fatalf("rejected replay worktree remains: %s", got)
	}
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "mint-replay-") {
			t.Fatalf("rejected replay left temporary path: %s", entry.Name())
		}
	}
}
