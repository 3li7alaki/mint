package replay

import (
	"os"
	"strings"
	"testing"

	"mint/internal/snapshot"
)

func TestPrepareRecordsCandidateAndGradedTrees(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, protected := range []bool{false, true} {
		name := "unprotected"
		if protected {
			name = "protected"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			run(t, root, "init", "-q")
			write(t, root, ".gitignore", "ignored.txt\n")
			write(t, root, "gate.txt", "HEAD\n")
			run(t, root, "add", ".")
			run(t, root, "-c", "user.name=Test", "-c", "user.email=t@example.com", "commit", "-qm", "base")
			write(t, root, "gate.txt", "BASELINE\n")
			baseline, err := snapshot.CaptureTree(root)
			if err != nil {
				t.Fatal(err)
			}
			write(t, root, "gate.txt", "CANDIDATE\n")
			write(t, root, "new.txt", "untracked\n")
			write(t, root, "ignored.txt", "ignored\n")
			candidate, err := snapshot.CaptureTree(root)
			if err != nil {
				t.Fatal(err)
			}
			var paths []string
			if protected {
				paths = []string{"gate.txt"}
			}
			worktree, err := Prepare(root, baseline, paths)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := worktree.Close(); err != nil {
					t.Error(err)
				}
			})
			graded, err := snapshot.CaptureTree(worktree.Dir)
			if err != nil {
				t.Fatal(err)
			}
			if worktree.CandidateTree != candidate || worktree.GradedTree != graded || (candidate != graded) != protected {
				t.Fatalf("worktree=%#v candidate=%q graded=%q", worktree, candidate, graded)
			}
			want := "CANDIDATE\n"
			if protected {
				want = "BASELINE\n"
			}
			if got := run(t, root, "show", graded+":gate.txt"); got != want {
				t.Fatalf("graded content=%q want %q", got, want)
			}
			if got := run(t, root, "show", candidate+":gate.txt"); got != "CANDIDATE\n" {
				t.Fatalf("candidate content=%q", got)
			}
			if got := run(t, root, "show", graded+":new.txt"); got != "untracked\n" {
				t.Fatalf("untracked content=%q", got)
			}
			if got := run(t, root, "ls-tree", "-r", "--name-only", candidate); strings.Contains(got, "ignored.txt") {
				t.Fatalf("ignored output in candidate tree: %s", got)
			}
		})
	}
}
