package speccmd

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"testing"

	"mint/internal/specschema"
)

func TestNewJSONReportsRecordedTarget(t *testing.T) {
	for _, kind := range []string{"default", "explicit", "no default"} {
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
			git("init", "-qb", "main")
			git("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "base")
			git("update-ref", "refs/remotes/origin/main", "HEAD")
			git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
			git("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "unpushed main")
			git("checkout", "-qb", "lane")
			flags, want := Flags{}, "main"
			if kind == "explicit" {
				flags.Target, want = "origin/main", "origin/main"
			}
			if kind == "no default" {
				git("branch", "-D", "main")
				git("update-ref", "-d", "refs/remotes/origin/main")
				want = ""
			}
			var out, stderr bytes.Buffer
			if code, err := Run(root, []string{"new", "Target unit"}, flags, &out, &stderr); err != nil || code != 0 {
				t.Fatalf("code=%d err=%v stderr=%s", code, err, &stderr)
			}
			var result map[string]json.RawMessage
			if err := json.Unmarshal(out.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			target, present := result["target"]
			if present != (want != "") {
				t.Fatalf("target present=%v want %v: %s", present, want != "", &out)
			}
			if present && string(target) != `"`+want+`"` {
				t.Fatalf("target=%s want %q", target, want)
			}
			var specPath string
			if err := json.Unmarshal(result["specPath"], &specPath); err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(specPath)
			if err != nil {
				t.Fatal(err)
			}
			if got := specschema.ResolveTarget(string(body)); got != want {
				t.Fatalf("recorded target=%q want %q", got, want)
			}
		})
	}
}
