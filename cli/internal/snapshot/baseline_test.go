package snapshot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPinBaselineSurvivesGCAndNeverOverwrites(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("GIT_DEFAULT_HASH", format)
			root := newRepo(t)
			write(t, filepath.Join(root, "baseline.txt"), "baseline\n")
			tree, err := CaptureTree(root)
			if err != nil {
				t.Fatal(err)
			}
			ref := "refs/mint/baselines/0123456789abcdef/unit/001/a1"
			commit, err := PinBaseline(root, ref, tree)
			if err != nil {
				t.Fatal(err)
			}
			gitRun(t, root, "gc", "--prune=now")
			if err := EnsureBaseline(root, tree, ""); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(root, "baseline.txt"), "replacement\n")
			other, err := CaptureTree(root)
			if err != nil {
				t.Fatal(err)
			}
			for _, replacement := range []string{tree, other} {
				if _, err := PinBaseline(root, ref, replacement); err == nil {
					t.Fatal("existing ref accepted")
				}
				got, err := git(root, "rev-parse", ref)
				if err != nil || strings.TrimSpace(got) != commit {
					t.Fatalf("ref changed: got=%q want=%q err=%v", got, commit, err)
				}
			}
		})
	}
}

func TestPinBaselineDeterministicAcrossClones(t *testing.T) {
	root := portableRepo(t)
	var want string
	for i, name := range []string{"first", "second"} {
		clone := filepath.Join(t.TempDir(), name)
		gitRun(t, root, "clone", "-q", "--no-local", root, clone)
		gitRun(t, clone, "config", "commit.gpgSign", "true")
		if i == 1 {
			gitRun(t, clone, "config", "i18n.commitEncoding", "ISO-8859-1")
		}
		t.Setenv("GIT_AUTHOR_NAME", name)
		t.Setenv("GIT_AUTHOR_EMAIL", name+"@example.com")
		t.Setenv("GIT_COMMITTER_NAME", name)
		t.Setenv("GIT_COMMITTER_EMAIL", name+"@example.com")
		t.Setenv("GIT_AUTHOR_DATE", "2026-11-02T00:00:00Z")
		t.Setenv("GIT_COMMITTER_DATE", "2026-11-02T00:00:00Z")
		tree, err := CaptureTree(clone)
		if err != nil {
			t.Fatal(err)
		}
		commit, err := PinBaseline(clone, "refs/mint/baselines/test/001/a1", tree)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			want = commit
		} else if commit != want {
			t.Fatalf("commit=%s want=%s", commit, want)
		}
		body, err := git(clone, "cat-file", "commit", commit)
		wantBody := "tree " + tree + "\nauthor mint <mint@invalid> 0 +0000\ncommitter mint <mint@invalid> 0 +0000\n\nmint baseline\n"
		if err != nil || body != wantBody {
			t.Fatalf("commit body=%q want=%q err=%v", body, wantBody, err)
		}
	}
}

func TestEnsureBaselineFetchesPublishedRef(t *testing.T) {
	a := portableRepo(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	gitRun(t, a, "init", "--bare", "-q", remote)
	gitRun(t, a, "remote", "add", "origin", remote)
	gitRun(t, a, "push", "-q", "origin", "HEAD:refs/heads/main")
	b := filepath.Join(t.TempDir(), "clone-b")
	gitRun(t, a, "clone", "-q", "-b", "main", remote, b)
	write(t, filepath.Join(a, "baseline-only.txt"), "absent in clone B\n")
	tree, err := CaptureTree(a)
	if err != nil {
		t.Fatal(err)
	}
	ref := "refs/mint/baselines/0123456789abcdef/unit/001/a1"
	commit, err := PinBaseline(a, ref, tree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := git(b, "cat-file", "-e", tree+"^{tree}"); err == nil {
		t.Fatal("baseline already present in clone B")
	}
	for _, baselineRef := range []string{"", ref} {
		err := EnsureBaseline(b, tree, baselineRef)
		if err == nil || !strings.Contains(err.Error(), "ref \""+baselineRef+"\"") ||
			!strings.Contains(err.Error(), "git push origin 'refs/mint/baselines/*:refs/mint/baselines/*'") {
			t.Fatalf("missing recovery guidance: %v", err)
		}
	}
	gitRun(t, a, "push", "-q", "origin", ref+":"+ref)
	if err := EnsureBaseline(b, tree, ref); err != nil {
		t.Fatal(err)
	}
	got, err := git(b, "rev-parse", ref)
	if err != nil || strings.TrimSpace(got) != commit {
		t.Fatalf("fetched ref=%q want=%q err=%v", got, commit, err)
	}
	if err := EnsureBaseline(b, strings.Repeat("0", len(tree)), ref); err == nil {
		t.Fatal("fetch succeeded without the requested tree")
	}
	gitRun(t, b, "remote", "remove", "origin")
	if err := EnsureBaseline(b, tree, ref); err != nil {
		t.Fatalf("local baseline should need no remote: %v", err)
	}
}

func TestBaselineRejectsInvalidRef(t *testing.T) {
	root := newRepo(t)
	tree, err := CaptureTree(root)
	if err != nil {
		t.Fatal(err)
	}
	ref := "refs/mint/baselines/invalid..name"
	if _, err := PinBaseline(root, ref, tree); err == nil || !strings.Contains(err.Error(), "Invalid baseline ref") {
		t.Fatalf("invalid ref accepted: %v", err)
	}
	if err := EnsureBaseline(root, strings.Repeat("0", len(tree)), ref); err == nil || !strings.Contains(err.Error(), "Invalid baseline ref") {
		t.Fatalf("invalid fetch ref accepted: %v", err)
	}
}

func TestBaselineRejectsRefsOutsideNamespace(t *testing.T) {
	root := newRepo(t)
	gitRun(t, root, "commit", "--allow-empty", "-qm", "base")
	origin := filepath.Join(t.TempDir(), "origin.git")
	gitRun(t, root, "init", "--bare", "-q", origin)
	gitRun(t, root, "remote", "add", "origin", origin)
	refs := []string{"refs/heads/x", "refs/mint/other/x"}
	for _, ref := range refs {
		gitRun(t, root, "push", "-q", "origin", "HEAD:"+ref)
	}
	gitRun(t, root, "commit", "--allow-empty", "-qm", "unpushed")
	local, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	local = strings.TrimSpace(local)
	tree, err := CaptureTree(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range refs {
		gitRun(t, root, "update-ref", ref, local)
		t.Run(ref, func(t *testing.T) {
			if _, err := PinBaseline(root, ref, tree); err == nil || !strings.Contains(err.Error(), "must start with") {
				t.Errorf("out-of-namespace pin ref accepted: %v", err)
			}
			for _, baseline := range []string{strings.Repeat("0", len(tree)), tree} {
				if err := EnsureBaseline(root, baseline, ref); err == nil || !strings.Contains(err.Error(), "must start with") {
					t.Errorf("out-of-namespace fetch ref accepted: %v", err)
				}
			}
			got, err := git(root, "rev-parse", ref)
			if err != nil || strings.TrimSpace(got) != local {
				t.Fatalf("local ref changed: got=%q want=%q err=%v", got, local, err)
			}
			if _, err := os.Stat(filepath.Join(root, ".git", "FETCH_HEAD")); !os.IsNotExist(err) {
				t.Fatalf("rejected ref ran fetch: %v", err)
			}
		})
	}
}
