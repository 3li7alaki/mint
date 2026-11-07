package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"mint/internal/execstate"
	"mint/internal/receipt"
	"mint/internal/statehome"
	"mint/internal/unitstore"
)

func TestMainInitBaselineReceipt(t *testing.T) {
	bin := buildBin(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, dirty := range []bool{false, true} {
		t.Run(fmt.Sprintf("dirty=%v", dirty), func(t *testing.T) {
			t.Setenv("MINT_STATE_HOME", t.TempDir())
			root := t.TempDir()
			run := func(name string, args ...string) []byte {
				t.Helper()
				cmd := exec.Command(name, args...)
				cmd.Dir = root
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%s %v: %v\n%s", name, args, err, out)
				}
				return out
			}
			write := func(contents string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, "app.txt"), []byte(contents), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			run("git", "init", "-q")
			write("committed\n")
			run("git", "add", ".")
			run("git", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "base")
			spec := `<task><scope><can-modify>app.txt</can-modify></scope><acceptance>WHEN app.txt changes, THE system SHALL review it</acceptance><gates>tests: true</gates></task>`
			if err := statehome.Write(unitstore.SpecPath(root, "unit", "001"), []byte(spec)); err != nil {
				t.Fatal(err)
			}
			args := []string{"exec", "init", "unit", "001", "--attempt", "a1", "--executor", "test", "--vendor", "openai", "--model", "test", "--locality", "local", "--execution-ref", "maker"}
			if dirty {
				write("preexisting work\n")
				args = append(args, "--allow-dirty-baseline")
			}
			printed := run(bin, args...)
			state, ok := execstate.Read(root, "unit", "001", "a1")
			if !ok || state.BaselineDirty != dirty || bytes.Contains(printed, []byte(`"baselineDirty": true`)) != dirty {
				t.Fatalf("init state=%#v output=%s", state, printed)
			}
			write("reviewed work\n")
			out := run(bin, "done", "unit", "001", "--attempt", "a1", "--json", "--checker", "printf 'ALLOW: checked app.txt\\n'", "--checker-executor", "test", "--checker-vendor", "other", "--checker-model", "test", "--checker-locality", "local", "--checker-execution-ref", "checker")
			var result struct {
				Receipt     receipt.Record
				ReceiptPath string
			}
			if err := json.Unmarshal(out, &result); err != nil {
				t.Fatal(err)
			}
			record, err := receipt.Read(result.ReceiptPath)
			if err != nil || record.BaselineDirty != dirty || result.Receipt.BaselineDirty != dirty {
				t.Fatalf("receipt=%#v err=%v output=%s", record, err, out)
			}
			data, err := os.ReadFile(result.ReceiptPath)
			if err != nil || bytes.Contains(data, []byte(`"baselineDirty"`)) != dirty {
				t.Fatalf("receipt field presence: %s err=%v", data, err)
			}
			run(bin, "receipt", "verify", result.ReceiptPath, "--json")
		})
	}
}
