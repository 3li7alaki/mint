package snapshot

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveBaselineIgnoresSharedGrafts(t *testing.T) {
	root := newRepo(t)
	t.Setenv("GIT_NO_REPLACE_OBJECTS", "1")
	t.Setenv("GIT_GRAFT_FILE", filepath.Join(t.TempDir(), "absent-grafts"))
	gitRun(t, root, "symbolic-ref", "HEAD", "refs/heads/main")
	write(t, filepath.Join(root, "gate.txt"), "original\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "base")
	gitRun(t, root, "checkout", "-qb", "lane")
	write(t, filepath.Join(root, "lane.txt"), "lane\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "lane")
	laneTip := graftGit(t, root, "rev-parse", "HEAD")
	gitRun(t, root, "checkout", "-q", "main")
	write(t, filepath.Join(root, "gate.txt"), "changed on main\n")
	gitRun(t, root, "commit", "-qam", "advance main")
	mainTip := graftGit(t, root, "rev-parse", "HEAD")
	lane := filepath.Join(t.TempDir(), "lane")
	gitRun(t, root, "worktree", "add", "-q", lane, "lane")
	wantTree, wantBase, _, err := ResolveBaseline(lane, "main")
	if err != nil {
		t.Fatal(err)
	}
	common := graftGit(t, lane, "rev-parse", "--path-format=absolute", "--git-common-dir")
	grafts := filepath.Join(common, "info", "grafts")
	write(t, grafts, laneTip+" "+mainTip+"\n")
	for _, name := range []string{"shared default", "inherited path"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GIT_GRAFT_FILE", grafts)
			if name == "shared default" {
				if err := os.Unsetenv("GIT_GRAFT_FILE"); err != nil {
					t.Fatal(err)
				}
			}
			if got := graftGit(t, lane, "merge-base", "HEAD", "main"); got != mainTip || got == wantBase {
				t.Fatalf("graft did not rewrite merge-base with replacements disabled: got %s want %s", got, mainTip)
			}
			tree, base, target, err := ResolveBaseline(lane, "main")
			if err != nil || tree != wantTree || base != wantBase || target != "main" {
				t.Fatalf("grafted baseline: tree=%s base=%s target=%s err=%v; want tree=%s base=%s", tree, base, target, err, wantTree, wantBase)
			}
		})
	}
}

func graftGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}
