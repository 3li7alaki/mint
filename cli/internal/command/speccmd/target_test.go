package speccmd

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"mint/internal/specschema"
)

func TestNewRecordsTargetBranch(t *testing.T) {
	for _, kind := range []string{"origin HEAD", "main before master", "master", "explicit", "no default", "outside git"} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv("MINT_STATE_HOME", t.TempDir())
			t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			root := t.TempDir()
			git := func(args ...string) {
				t.Helper()
				cmd := exec.Command("git", args...)
				cmd.Dir = root
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v: %s", args, err, out)
				}
			}
			want := ""
			flags := Flags{}
			if kind != "outside git" {
				git("init", "-qb", "lane")
				git("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "base")
			}
			if kind == "master" || kind == "main before master" || kind == "origin HEAD" {
				git("branch", "master")
				want = "master"
			}
			if kind == "main before master" || kind == "origin HEAD" {
				git("branch", "main")
				want = "main"
			}
			if kind == "origin HEAD" {
				git("update-ref", "refs/remotes/origin/trunk", "HEAD")
				git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
				want = "origin/trunk"
			}
			if kind == "explicit" {
				flags.Target, want = "release/topic&fix", "release/topic&fix"
			}
			result, err := New(root, "Target unit", flags)
			if err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(result.SpecPath)
			if err != nil {
				t.Fatal(err)
			}
			if got := specschema.ResolveTarget(string(body)); got != want {
				t.Fatalf("target=%q want %q: %s", got, want, body)
			}
			if want == "" && strings.Contains(string(body), "<target>") {
				t.Fatalf("unresolved target serialized: %s", body)
			}
		})
	}
}
