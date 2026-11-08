package snapshot

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitEnvDisablesCommitGraphAndPreservesInheritedConfig(t *testing.T) {
	for _, inherited := range []string{"unset", "empty", "zero", "unrelated", "commitGraph"} {
		t.Run(inherited, func(t *testing.T) {
			root := ancestryRepo(t)
			gitRun(t, root, "config", "core.commitGraph", "true")
			switch inherited {
			case "unset":
				if err := os.Unsetenv("GIT_CONFIG_COUNT"); err != nil {
					t.Fatal(err)
				}
			case "empty":
				t.Setenv("GIT_CONFIG_COUNT", "")
			case "unrelated", "commitGraph":
				t.Setenv("GIT_CONFIG_COUNT", "1")
				key, value := "mint.inherited", "kept"
				if inherited == "commitGraph" {
					key, value = "core.commitGraph", "true"
				}
				t.Setenv("GIT_CONFIG_KEY_0", key)
				t.Setenv("GIT_CONFIG_VALUE_0", value)
			}
			if got := graftGit(t, root, "config", "--get", "core.commitGraph"); got != "true" {
				t.Fatalf("fixture commitGraph=%q", got)
			}
			if got := ancestryProtectedGit(t, root, "config", "--get", "core.commitGraph"); got != "false" {
				t.Fatalf("GitEnv core.commitGraph=%q, want false", got)
			}
			if inherited == "unrelated" {
				if got := ancestryProtectedGit(t, root, "config", "--get", "mint.inherited"); got != "kept" {
					t.Fatalf("inherited config lost: %q", got)
				}
			}
		})
	}
}

func TestGitEnvPreservesGitRejectionOfInvalidConfigCount(t *testing.T) {
	for _, count := range []string{"invalid", "-1"} {
		t.Run(count, func(t *testing.T) {
			root := ancestryRepo(t)
			t.Setenv("GIT_CONFIG_COUNT", count)
			cmd := exec.Command("git", "config", "--get", "core.commitGraph")
			cmd.Dir = root
			cmd.Env = GitEnv()
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "GIT_CONFIG_COUNT") {
				t.Fatalf("GitEnv masked invalid inherited count: output=%q err=%v", out, err)
			}
		})
	}
}

func TestResolveBaselineIgnoresSharedAndInheritedShallowFile(t *testing.T) {
	root := ancestryRepo(t)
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
	write(t, filepath.Join(root, "gate.txt"), "main changed\n")
	gitRun(t, root, "commit", "-qam", "advance main")
	lane := filepath.Join(t.TempDir(), "lane")
	gitRun(t, root, "worktree", "add", "-q", lane, "lane")
	wantTree, wantBase, _, err := ResolveBaseline(lane, "main")
	if err != nil {
		t.Fatal(err)
	}
	common := graftGit(t, lane, "rev-parse", "--path-format=absolute", "--git-common-dir")
	shallow := filepath.Join(common, "shallow")
	write(t, shallow, laneTip+"\n")
	for _, inherited := range []bool{false, true} {
		name := "shared default"
		if inherited {
			name = "inherited path"
		}
		t.Run(name, func(t *testing.T) {
			if inherited {
				t.Setenv("GIT_SHALLOW_FILE", shallow)
			}
			if got := graftGit(t, lane, "rev-parse", "--is-shallow-repository"); got != "true" {
				t.Fatalf("shallow fixture inactive: %q", got)
			}
			cmd := exec.Command("git", "merge-base", "HEAD", "main")
			cmd.Dir = lane
			if out, err := cmd.Output(); err == nil || len(out) != 0 {
				t.Fatalf("shallow fixture did not cut ancestry: output=%q err=%v", out, err)
			}
			if got := ancestryProtectedGit(t, lane, "rev-parse", "--is-shallow-repository"); got != "false" {
				t.Fatalf("GitEnv still reads shallow file: %q", got)
			}
			tree, base, target, err := ResolveBaseline(lane, "main")
			if err != nil || tree != wantTree || base != wantBase || target != "main" {
				t.Fatalf("shallow baseline: tree=%s base=%s target=%s err=%v; want tree=%s base=%s", tree, base, target, err, wantTree, wantBase)
			}
		})
	}
}

func ancestryRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_COUNT", "0")
	t.Setenv("GIT_CONFIG_PARAMETERS", "")
	t.Setenv("GIT_SHALLOW_FILE", "")
	if err := os.Unsetenv("GIT_SHALLOW_FILE"); err != nil {
		t.Fatal(err)
	}
	return newRepo(t)
}

func ancestryProtectedGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	cmd.Env = GitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v with GitEnv: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
