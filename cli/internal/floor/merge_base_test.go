package floor

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mint/internal/execstate"
	"mint/internal/unitstore"
)

func TestBuildInputIncludesLaneCommitsBeforeInit(t *testing.T) {
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	inputGit(t, root, "init", "-qb", "main")
	inputGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "base")
	inputGit(t, root, "checkout", "-qb", "lane")
	inputWrite(t, filepath.Join(root, "app.go"), "package app // committed lane work\n")
	inputGit(t, root, "add", ".")
	inputGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "lane")
	spec := unitstore.SpecPath(root, "unit", "001")
	inputWrite(t, spec, `<task><scope><can-modify>app.go</can-modify></scope><target>main</target><gates>tests: true</gates></task>`)
	maker := &execstate.Maker{Executor: "codex", Vendor: "openai", Model: "test", Locality: "local", ExecutionRef: "maker"}
	state, err := execstate.Init(root, "unit", "001", "a1", maker)
	if err != nil {
		t.Fatal(err)
	}
	input, err := BuildInput(root, BuildOptions{SpecPath: spec, Slug: "unit", SpecID: "001", AttemptID: "a1"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(input.ChangedFiles, []string{"app.go"}) || !strings.Contains(input.Patch, "+package app // committed lane work") {
		t.Fatalf("files=%v patch=%q", input.ChangedFiles, input.Patch)
	}
	if input.BaseCommit != state.BaseCommit || input.Target != "main" {
		t.Fatalf("provenance=%#v", input)
	}
}

func TestLegacyDiffIgnoresReplaceObjects(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	inputGit(t, root, "init", "-qb", "main")
	inputWrite(t, filepath.Join(root, "app.go"), "package app // original\n")
	inputGit(t, root, "add", ".")
	inputGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "base")
	inputGit(t, root, "checkout", "-qb", "replacement")
	inputWrite(t, filepath.Join(root, "app.go"), "package app // candidate\n")
	inputGit(t, root, "add", ".")
	inputGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "replacement")
	inputGit(t, root, "checkout", "-q", "main")
	inputGit(t, root, "replace", "HEAD", "replacement")
	inputWrite(t, filepath.Join(root, "app.go"), "package app // candidate\n")
	files, err := changedFilePaths(root, "HEAD")
	if err != nil || !reflect.DeepEqual(files, []string{"app.go"}) {
		t.Fatalf("files=%v err=%v", files, err)
	}
	patch, err := changedPatch(root, "HEAD")
	if err != nil || !strings.Contains(patch, "-package app // original") || !strings.Contains(patch, "+package app // candidate") {
		t.Fatalf("patch=%q err=%v", patch, err)
	}
}
