package execstate

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/snapshot"
)

func TestInitRejectsUncommittedBaseline(t *testing.T) {
	for _, kind := range []string{"modified", "staged", "deleted", "untracked", "unborn"} {
		t.Run(kind, func(t *testing.T) {
			root, maker := dirtyBaselineRepo(t)
			path := filepath.Join(root, "work.txt")
			if kind != "unborn" {
				baselineGit(t, root, "add", ".")
				baselineGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "base")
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
			state, err := Init(root, "unit", "001", "a1", maker)
			if err == nil || state != nil {
				t.Fatalf("dirty baseline accepted: state=%#v err=%v", state, err)
			}
			if !strings.Contains(err.Error(), filepath.Base(path)) || !strings.Contains(err.Error(), "commit or stash them, or pass --allow-dirty-baseline if this work is meant to be the baseline") {
				t.Fatalf("missing path or remedy: %v", err)
			}
			if _, err := os.Stat(Path(root, "unit", "001", "a1")); !os.IsNotExist(err) {
				t.Fatalf("rejected init wrote attempt state: %v", err)
			}
			if refs := baselineGit(t, root, "for-each-ref", "--format=%(refname)", "refs/mint/baselines/"); refs != "" {
				t.Fatalf("rejected init left baseline refs: %s", refs)
			}
		})
	}
}

func TestInitCleanBaselineIgnoresUntrackedIgnoredFiles(t *testing.T) {
	for _, allowDirty := range []bool{false, true} {
		t.Run(fmt.Sprintf("allowDirty=%v", allowDirty), func(t *testing.T) {
			root, maker := dirtyBaselineRepo(t)
			if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored.txt\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			baselineGit(t, root, "add", ".")
			baselineGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "base")
			if err := os.WriteFile(filepath.Join(root, "ignored.txt"), []byte("ignored\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			state, err := Init(root, "unit", "001", "a1", maker, InitOptions{AllowDirtyBaseline: allowDirty})
			if err != nil {
				t.Fatal(err)
			}
			if state.BaselineTree == nil || *state.BaselineTree != baselineGit(t, root, "rev-parse", "HEAD^{tree}") || state.BaselineDirty {
				t.Fatalf("clean baseline differs from HEAD: %#v", state)
			}
			data, err := os.ReadFile(Path(root, "unit", "001", "a1"))
			if err != nil || bytes.Contains(data, []byte(`"baselineDirty"`)) {
				t.Fatalf("clean state must omit baselineDirty: %s err=%v", data, err)
			}
		})
	}
}

func TestInitAllowsExplicitDirtyBaseline(t *testing.T) {
	root, maker := dirtyBaselineRepo(t)
	want, err := snapshot.CaptureTree(root)
	if err != nil {
		t.Fatal(err)
	}
	state, err := Init(root, "unit", "001", "a1", maker, InitOptions{AllowDirtyBaseline: true})
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := Read(root, "unit", "001", "a1")
	if !ok || !state.BaselineDirty || !stored.BaselineDirty || stored.BaselineTree == nil || *stored.BaselineTree != want {
		t.Fatalf("dirty baseline evidence missing: state=%#v stored=%#v", state, stored)
	}
	data, err := os.ReadFile(Path(root, "unit", "001", "a1"))
	if err != nil || !bytes.Contains(data, []byte(`"baselineDirty": true`)) {
		t.Fatalf("dirty state must record baselineDirty: %s err=%v", data, err)
	}
}

func TestInitLimitsDirtyBaselinePaths(t *testing.T) {
	root, maker := dirtyBaselineRepo(t)
	if err := os.Remove(filepath.Join(root, "work.txt")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		path := filepath.Join(root, fmt.Sprintf("dirty-%02d.txt", i))
		if err := os.WriteFile(path, []byte("dirty\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, err := Init(root, "unit", "001", "a1", maker)
	if err == nil {
		t.Fatal("dirty baseline accepted")
	}
	for i := 0; i < 12; i++ {
		path := fmt.Sprintf("dirty-%02d.txt", i)
		if strings.Contains(err.Error(), path) != (i < 10) {
			t.Fatalf("wrong reported paths: %v", err)
		}
	}
	if !strings.Contains(err.Error(), "and 2 more") {
		t.Fatalf("missing omitted path count: %v", err)
	}
}

func TestInitEmptyUnbornBaseline(t *testing.T) {
	root, maker := dirtyBaselineRepo(t)
	if err := os.Remove(filepath.Join(root, "work.txt")); err != nil {
		t.Fatal(err)
	}
	state, err := Init(root, "unit", "001", "a1", maker)
	if err != nil {
		t.Fatal(err)
	}
	if state.BaselineDirty || state.BaselineTree == nil || *state.BaselineTree != baselineGit(t, root, "mktree") {
		t.Fatalf("unborn baseline is not empty: %#v", state)
	}
}

func dirtyBaselineRepo(t *testing.T) (string, *Maker) {
	t.Helper()
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	baselineGit(t, root, "init", "-q")
	writeBaselineSpec(t, root)
	if err := os.WriteFile(filepath.Join(root, "work.txt"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, &Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
}
