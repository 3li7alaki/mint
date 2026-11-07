package cleancmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanOutsideRepository(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	root := t.TempDir()
	for _, yes := range []bool{false, true} {
		var out bytes.Buffer
		code, err := Run(root, Flags{Yes: yes}, &out)
		if err != nil || code != 0 || out.String() != "nothing to clean\n" {
			t.Fatalf("yes=%v code=%d err=%v out=%q", yes, code, err, &out)
		}
	}
}

func TestCleanReportsGitStderr(t *testing.T) {
	for _, name := range []string{"bad config", "missing HEAD"} {
		t.Run(name, func(t *testing.T) {
			root := cleanRepo(t)
			want := "bad config line"
			if name == "bad config" {
				if err := os.WriteFile(filepath.Join(root, ".git", "config"), []byte("[broken\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Remove(filepath.Join(root, ".git", "HEAD")); err != nil {
					t.Fatal(err)
				}
				want = "not a git repository"
				root = filepath.Join(root, "nested")
				if err := os.Mkdir(root, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			code, err := Run(root, Flags{}, &out)
			if code != 1 || err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "exit status 128") {
				t.Fatalf("code=%d err=%v out=%q", code, err, &out)
			}
		})
	}
}
