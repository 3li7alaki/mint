package execstate

import (
	"testing"

	"mint/internal/statehome"
	"mint/internal/unitstore"
)

func TestInitUsesExplicitSpecTarget(t *testing.T) {
	root, maker := baselineRepo(t)
	baselineGit(t, root, "add", ".")
	baselineGit(t, root, "commit", "-qm", "base")
	base := baselineGit(t, root, "rev-parse", "HEAD")
	baselineGit(t, root, "branch", "-m", "trunk")
	baselineGit(t, root, "checkout", "-qb", "lane")
	baselineGit(t, root, "commit", "--allow-empty", "-qm", "lane")
	if err := statehome.Write(unitstore.SpecPath(root, "unit", "001"), []byte(`<task><!-- <target>wrong</target> --><target>trunk</target></task>`)); err != nil {
		t.Fatal(err)
	}
	state, err := Init(root, "unit", "001", "a1", maker)
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := Read(root, "unit", "001", "a1")
	if !ok || state.BaseCommit != base || stored.BaseCommit != base || stored.Target != "trunk" {
		t.Fatalf("state=%#v stored=%#v", state, stored)
	}
}

func TestInitUnbornPreservesExplicitTargetWithoutResolvingIt(t *testing.T) {
	root, maker := baselineRepo(t)
	if err := statehome.Write(unitstore.SpecPath(root, "unit", "001"), []byte(`<task><target>future</target></task>`)); err != nil {
		t.Fatal(err)
	}
	state, err := Init(root, "unit", "001", "a1", maker)
	if err != nil {
		t.Fatal(err)
	}
	if state.BaseCommit != "" || state.Target != "future" {
		t.Fatalf("unborn provenance=%#v", state)
	}
}
