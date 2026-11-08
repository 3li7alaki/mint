package execstate

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mint/internal/snapshot"
	"mint/internal/statehome"
	"mint/internal/unitstore"
)

func TestInitKeepsUncommittedWorkInDiff(t *testing.T) {
	for _, kind := range []string{"modified", "staged", "deleted", "untracked", "unborn"} {
		t.Run(kind, func(t *testing.T) {
			root, maker := baselineRepo(t)
			path := filepath.Join(root, "work.txt")
			if kind != "unborn" {
				baselineGit(t, root, "add", ".")
				baselineGit(t, root, "commit", "-qm", "base")
			}
			if kind == "deleted" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				if kind == "untracked" {
					path = filepath.Join(root, "new.txt")
				}
				if err := os.WriteFile(path, []byte("uncommitted\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "staged" {
				baselineGit(t, root, "add", ".")
			}
			before := baselineGit(t, root, "status", "--porcelain")
			state, err := Init(root, "unit", "001", "a1", maker)
			if err != nil {
				t.Fatal(err)
			}
			files, _, _, err := snapshot.ChangedSince(root, *state.BaselineTree)
			if err != nil || !reflect.DeepEqual(files, []string{filepath.Base(path)}) {
				t.Fatalf("files=%v err=%v", files, err)
			}
			if got := baselineGit(t, root, "status", "--porcelain"); got != before {
				t.Fatalf("index/worktree changed: %q != %q", got, before)
			}
			if kind == "unborn" && (state.BaseCommit != "" || state.Target != "") {
				t.Fatalf("unborn provenance=%#v", state)
			}
		})
	}
}

func TestInitIgnoresUntrackedIgnoredFiles(t *testing.T) {
	root, maker := baselineRepo(t)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored.txt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	baselineGit(t, root, "add", ".")
	baselineGit(t, root, "commit", "-qm", "base")
	if err := os.WriteFile(filepath.Join(root, "ignored.txt"), []byte("ignored\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := Init(root, "unit", "001", "a1", maker)
	if err != nil {
		t.Fatal(err)
	}
	files, _, _, err := snapshot.ChangedSince(root, *state.BaselineTree)
	if err != nil || len(files) != 0 {
		t.Fatalf("ignored files in diff=%v err=%v", files, err)
	}
}

func TestInitEmptyUnbornBaseline(t *testing.T) {
	root, maker := baselineRepo(t)
	if err := os.Remove(filepath.Join(root, "work.txt")); err != nil {
		t.Fatal(err)
	}
	state, err := Init(root, "unit", "001", "a1", maker)
	if err != nil {
		t.Fatal(err)
	}
	if *state.BaselineTree != baselineGit(t, root, "mktree") || state.BaseCommit != "" || state.Target != "" {
		t.Fatalf("unborn baseline=%#v", state)
	}
}

func TestInitAfterRebaseUsesNewMergeBase(t *testing.T) {
	root, maker := baselineRepo(t)
	baselineGit(t, root, "add", ".")
	baselineGit(t, root, "commit", "-qm", "base")
	base := baselineGit(t, root, "rev-parse", "HEAD")
	baselineGit(t, root, "checkout", "-qb", "lane")
	if err := os.WriteFile(filepath.Join(root, "lane.txt"), []byte("lane\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	baselineGit(t, root, "add", ".")
	baselineGit(t, root, "commit", "-qm", "lane")
	first, err := Init(root, "unit", "001", "a1", maker)
	if err != nil {
		t.Fatal(err)
	}
	baselineGit(t, root, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(root, "target.txt"), []byte("target\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	baselineGit(t, root, "add", ".")
	baselineGit(t, root, "commit", "-qm", "target advances")
	next := baselineGit(t, root, "rev-parse", "HEAD")
	baselineGit(t, root, "checkout", "-q", "lane")
	baselineGit(t, root, "rebase", "main")
	second, err := Init(root, "unit", "001", "a2", maker)
	if err != nil {
		t.Fatal(err)
	}
	if first.BaseCommit != base || second.BaseCommit != next || *first.BaselineTree == *second.BaselineTree || second.Target != "main" {
		t.Fatalf("first=%#v second=%#v", first, second)
	}
	stored, _ := Read(root, "unit", "001", "a1")
	if stored.BaseCommit != base {
		t.Fatal("new attempt changed previous baseline")
	}
	files, _, _, err := snapshot.ChangedSince(root, *second.BaselineTree)
	if err != nil || !reflect.DeepEqual(files, []string{"lane.txt"}) {
		t.Fatalf("rebased files=%v err=%v", files, err)
	}
}

func TestInitIgnoresReplaceObjects(t *testing.T) {
	root, maker := baselineRepo(t)
	baselineGit(t, root, "add", ".")
	baselineGit(t, root, "commit", "-qm", "base")
	base := baselineGit(t, root, "rev-parse", "HEAD")
	tree := baselineGit(t, root, "rev-parse", "HEAD^{tree}")
	baselineGit(t, root, "checkout", "-qb", "lane")
	if err := os.WriteFile(filepath.Join(root, "work.txt"), []byte("lane\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	baselineGit(t, root, "add", ".")
	baselineGit(t, root, "commit", "-qm", "lane")
	head := baselineGit(t, root, "rev-parse", "HEAD")
	// Replacing HEAD with its parent would hide all committed lane work.
	baselineGit(t, root, "replace", head, base)
	// Replacing the merge-base tree also must not alter the pinned baseline.
	empty := baselineGit(t, root, "mktree")
	baselineGit(t, root, "replace", tree, empty)
	t.Setenv("GIT_NO_REPLACE_OBJECTS", "0")
	state, err := Init(root, "unit", "001", "a1", maker)
	if err != nil {
		t.Fatal(err)
	}
	if state.BaseCommit != base || *state.BaselineTree != tree {
		t.Fatalf("replacement changed baseline=%#v", state)
	}
	files, patch, _, err := snapshot.ChangedSince(root, *state.BaselineTree)
	if err != nil || !reflect.DeepEqual(files, []string{"work.txt"}) || !strings.Contains(patch, "+lane") {
		t.Fatalf("files=%v patch=%q err=%v", files, patch, err)
	}
}

func TestInitTargetFailuresLeaveNoAttempt(t *testing.T) {
	for _, kind := range []string{"missing default", "missing explicit", "unrelated"} {
		t.Run(kind, func(t *testing.T) {
			root, maker := baselineRepo(t)
			baselineGit(t, root, "add", ".")
			baselineGit(t, root, "commit", "-qm", "base")
			want := "<target>"
			if kind == "missing default" {
				baselineGit(t, root, "branch", "-m", "lane")
			}
			if kind == "missing explicit" {
				if err := statehome.Write(unitstore.SpecPath(root, "unit", "001"), []byte("<task><target>absent</target></task>")); err != nil {
					t.Fatal(err)
				}
				want = `Resolve target "absent"`
			}
			if kind == "unrelated" {
				baselineGit(t, root, "checkout", "--orphan", "lane")
				baselineGit(t, root, "commit", "-qm", "unrelated root")
				want = "No merge-base"
			}
			if _, err := Init(root, "unit", "001", "a1", maker); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error=%v want %s", err, want)
			}
			if _, ok := Read(root, "unit", "001", "a1"); ok {
				t.Fatal("failed init wrote state")
			}
			if refs := baselineGit(t, root, "for-each-ref", "--format=%(refname)", snapshot.BaselineRefPrefix); refs != "" {
				t.Fatalf("failed init left refs=%s", refs)
			}
		})
	}
}

func TestRepeatedTerminalStatusRejectsDifferentCommit(t *testing.T) {
	for _, recorded := range []string{"", "first-commit"} {
		t.Run(recorded, func(t *testing.T) {
			root, maker := baselineRepo(t)
			baselineGit(t, root, "add", ".")
			baselineGit(t, root, "commit", "-qm", "base")
			if _, err := Init(root, "unit", "001", "a1", maker); err != nil {
				t.Fatal(err)
			}
			var commit *string
			if recorded != "" {
				commit = &recorded
			}
			if _, err := SetStatus(root, "unit", "001", "external-stop", "a1", commit); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(Path(root, "unit", "001", "a1"))
			if err != nil {
				t.Fatal(err)
			}
			for _, repeat := range []*string{nil, commit} {
				if _, err := SetStatus(root, "unit", "001", "external-stop", "a1", repeat); err != nil {
					t.Fatal(err)
				}
			}
			other := "second-commit"
			if _, err := SetStatus(root, "unit", "001", "external-stop", "a1", &other); err == nil || !strings.Contains(err.Error(), `"`+recorded+`"`) || !strings.Contains(err.Error(), other) {
				t.Fatalf("error=%v", err)
			}
			after, err := os.ReadFile(Path(root, "unit", "001", "a1"))
			if err != nil || string(before) != string(after) {
				t.Fatal("repeated terminal status changed state")
			}
		})
	}
}

func baselineRepo(t *testing.T) (string, *Maker) {
	t.Helper()
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	baselineGit(t, root, "init", "-qb", "main")
	baselineGit(t, root, "config", "user.name", "Test")
	baselineGit(t, root, "config", "user.email", "test@example.com")
	writeBaselineSpec(t, root)
	if err := os.WriteFile(filepath.Join(root, "work.txt"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, &Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
}
