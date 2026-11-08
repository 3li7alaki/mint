package snapshot

import (
	"strings"
	"testing"
)

func TestDefaultTargetClosestForkPoint(t *testing.T) {
	for _, kind := range []string{"local ahead", "equal", "lane from origin", "explicit origin", "tag main"} {
		t.Run(kind, func(t *testing.T) {
			root := newRepo(t)
			gitRun(t, root, "symbolic-ref", "HEAD", "refs/heads/main")
			gitRun(t, root, "commit", "--allow-empty", "-qm", "shared base")
			gitRun(t, root, "update-ref", "refs/remotes/origin/main", "HEAD")
			gitRun(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
			if kind != "equal" {
				gitRun(t, root, "commit", "--allow-empty", "-qm", "unpushed main")
			}
			wantTarget, wantRef := "main", "refs/heads/main"
			if kind == "equal" || kind == "explicit origin" {
				wantTarget, wantRef = "origin/main", "refs/remotes/origin/main"
			}
			if kind == "lane from origin" {
				gitRun(t, root, "checkout", "-qb", "remote-work", "refs/remotes/origin/main")
				gitRun(t, root, "commit", "--allow-empty", "-qm", "remote advance")
				gitRun(t, root, "update-ref", "refs/remotes/origin/main", "HEAD")
				wantTarget, wantRef = "origin/main", "refs/remotes/origin/main"
			}
			base, err := git(root, "rev-parse", wantRef)
			if err != nil {
				t.Fatal(err)
			}
			laneRef := "refs/heads/main"
			if kind == "lane from origin" {
				laneRef = "refs/remotes/origin/main"
			}
			gitRun(t, root, "checkout", "-qb", "lane", laneRef)
			gitRun(t, root, "commit", "--allow-empty", "-qm", "lane work")
			if kind == "tag main" {
				gitRun(t, root, "tag", "main")
			}
			target := ""
			if kind == "explicit origin" {
				target = "origin/main"
			} else if got := DefaultTarget(root); got != wantTarget {
				t.Fatalf("default target=%q want %q", got, wantTarget)
			}
			_, gotBase, gotTarget, err := ResolveBaseline(root, target)
			if err != nil || gotBase != strings.TrimSpace(base) || gotTarget != wantTarget {
				t.Fatalf("base=%q target=%q err=%v; want base=%q target=%q", gotBase, gotTarget, err, strings.TrimSpace(base), wantTarget)
			}
		})
	}
}

func TestDefaultTargetUnbornKeepsCandidateOrder(t *testing.T) {
	root := newRepo(t)
	gitRun(t, root, "symbolic-ref", "HEAD", "refs/heads/main")
	gitRun(t, root, "commit", "--allow-empty", "-qm", "base")
	gitRun(t, root, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitRun(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	gitRun(t, root, "commit", "--allow-empty", "-qm", "unpushed main")
	gitRun(t, root, "checkout", "--orphan", "unborn")
	if got := DefaultTarget(root); got != "origin/main" {
		t.Fatalf("unborn default target=%q want origin/main", got)
	}
}

func TestDefaultTargetUnrelatedHistories(t *testing.T) {
	for _, kind := range []string{"no merge base", "incomparable fork points", "master dominates both"} {
		t.Run(kind, func(t *testing.T) {
			root := newRepo(t)
			gitRun(t, root, "symbolic-ref", "HEAD", "refs/heads/main")
			gitRun(t, root, "commit", "--allow-empty", "-qm", "local root")
			gitRun(t, root, "checkout", "--orphan", "remote-work")
			gitRun(t, root, "commit", "--allow-empty", "-qm", "remote root")
			gitRun(t, root, "update-ref", "refs/remotes/origin/main", "HEAD")
			gitRun(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
			gitRun(t, root, "checkout", "-qb", "lane", "refs/heads/main")
			if kind != "no merge base" {
				gitRun(t, root, "merge", "--allow-unrelated-histories", "--no-ff", "-qm", "join histories", "refs/remotes/origin/main")
			}
			want := "origin/main"
			if kind == "master dominates both" {
				gitRun(t, root, "branch", "master")
				gitRun(t, root, "commit", "--allow-empty", "-qm", "lane work")
				want = "master"
			}
			if got := DefaultTarget(root); got != want {
				t.Fatalf("default target=%q want %q", got, want)
			}
		})
	}
}
