package donecmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mint/internal/command/execcmd"
	"mint/internal/command/speccmd"
	"mint/internal/command/verifycmd"
	"mint/internal/execstate"
	"mint/internal/receipt"
	"mint/internal/statehome"
	"mint/internal/unitstore"
	"mint/internal/verify"
)

const frozenSpecError = "the unit's spec changed after attempt a1 started; specs are frozen once an attempt starts, so create a new unit (or a new attempt, if the change was made before work began)"

func TestSpecSetRefusesRunningAttempt(t *testing.T) {
	root, spec, maker := freezeUnit(t)
	if _, err := execstate.Init(root, "unit", "001", "a1", maker); err != nil {
		t.Fatal(err)
	}
	if _, err := execstate.SetStatus(root, "unit", "001", "external-stop", "a1", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := execstate.Init(root, "unit", "001", "a2", maker); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{spec, filepath.Join(t.TempDir(), "alias.xml")} {
		if path != spec {
			if err := os.Symlink(spec, path); err != nil {
				t.Fatal(err)
			}
		}
		_, err := speccmd.Set(root, path, speccmd.Flags{Scope: "**"})
		if err == nil || !strings.Contains(err.Error(), "a2") || !strings.Contains(err.Error(), "mint spec new") {
			t.Errorf("set path=%s err=%v", path, err)
		}
	}
	after, err := os.ReadFile(spec)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("refused set changed spec: %s err=%v", after, err)
	}
}

func TestFrozenSpecRejectsGradingBeforeCommands(t *testing.T) {
	for _, command := range []string{"done", "done override", "verify", "verify override", "verify override json", "run-review"} {
		t.Run(command, func(t *testing.T) {
			root, spec, maker := freezeUnit(t)
			if _, err := execstate.Init(root, "unit", "001", "a1", maker); err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(spec)
			if err != nil {
				t.Fatal(err)
			}
			gradingSpec := spec
			if strings.Contains(command, "override") {
				gradingSpec = filepath.Join(t.TempDir(), "other.xml")
			}
			if err := statehome.Write(gradingSpec, []byte(strings.Replace(string(body), "<can-modify>app.go", "<can-modify>**", 1))); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			var code int
			switch {
			case strings.HasPrefix(command, "done"):
				flags := checkerFlags(`touch "$MINT_FREEZE_COMMAND"; printf 'ALLOW: checked\n'`)
				flags.Spec = gradingSpec
				code, err = Run(root, []string{"unit", "001"}, flags, &out, &stderr)
			case strings.HasPrefix(command, "verify"):
				flags := verifycmd.Flags{Attempt: "a1", Spec: gradingSpec, JSON: strings.HasSuffix(command, "json")}
				code, err = verifycmd.Run(root, []string{"unit", "001"}, flags, &out)
				if flags.JSON {
					var result verify.Result
					if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Error != frozenSpecError {
						t.Fatalf("json=%s err=%v", &out, err)
					}
				}
			case command == "run-review":
				flags := execcmd.Flags{Attempt: "a1", Executor: "reviewer", Vendor: "zai", Model: "glm", Locality: "remote", ExecutionRef: "review"}
				code, err = execcmd.Run(root, []string{"run-review", "unit", "001", "quality", "--", `touch "$MINT_FREEZE_COMMAND"; printf 'PASS: checked\n'`}, flags, &out, &stderr)
			}
			message := out.String() + stderr.String() + fmt.Sprint(err)
			if code != 1 || (!strings.HasSuffix(command, "json") && !strings.Contains(message, frozenSpecError)) {
				t.Errorf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
			}
			for _, name := range []string{"MINT_FREEZE_GATE", "MINT_FREEZE_COMMAND"} {
				if _, err := os.Stat(os.Getenv(name)); !os.IsNotExist(err) {
					t.Errorf("%s ran: %v", name, err)
				}
			}
			if paths := receipt.List(root, "unit", "001"); len(paths) != 0 {
				t.Errorf("changed spec issued receipts: %v", paths)
			}
			if state, ok := execstate.Read(root, "unit", "001", "a1"); !ok || len(state.Gates) != 0 || len(state.Reviews) != 0 || state.Status != "running" {
				t.Errorf("changed spec updated evidence: %#v", state)
			}
		})
	}
}

func TestSpecEditsBeforeAttemptAndLegacyAttempt(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprintf("legacy=%v", legacy), func(t *testing.T) {
			root, spec, maker := freezeUnit(t)
			if _, err := speccmd.Set(root, spec, speccmd.Flags{Scope: "app.go,README.md"}); err != nil {
				t.Fatal(err)
			}
			// A terminal attempt must not prevent editing before the next attempt.
			if _, err := execstate.Init(root, "unit", "001", "old", maker); err != nil {
				t.Fatal(err)
			}
			if _, err := execstate.SetStatus(root, "unit", "001", "external-stop", "old", nil); err != nil {
				t.Fatal(err)
			}
			if _, err := speccmd.Set(root, spec, speccmd.Flags{Scope: "**"}); err != nil {
				t.Fatal(err)
			}
			if _, err := execstate.Init(root, "unit", "001", "a1", maker); err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(spec)
			if err != nil {
				t.Fatal(err)
			}
			wantDigest := fmt.Sprintf("sha256:%x", sha256.Sum256(body))
			statePath := execstate.Path(root, "unit", "001", "a1")
			stateBytes, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatal(err)
			}
			var state map[string]any
			if err := json.Unmarshal(stateBytes, &state); err != nil {
				t.Fatal(err)
			}
			if !legacy && state["specDigest"] != wantDigest {
				t.Errorf("attempt specDigest=%v want=%s", state["specDigest"], wantDigest)
			}
			if legacy {
				delete(state, "specDigest")
				if err := statehome.WriteJSON(statePath, state); err != nil {
					t.Fatal(err)
				}
				if err := statehome.Write(spec, append(body, '\n')); err != nil {
					t.Fatal(err)
				}
			}
			// Different paths with identical bytes remain valid for frozen attempts.
			other := filepath.Join(t.TempDir(), "same.xml")
			if err := statehome.Write(other, body); err != nil {
				t.Fatal(err)
			}
			if code, err := verifycmd.Run(root, []string{"unit", "001"}, verifycmd.Flags{Attempt: "a1", Spec: other}, &bytes.Buffer{}); err != nil || code != 0 {
				t.Fatalf("verify identical bytes: code=%d err=%v", code, err)
			}
			if err := os.WriteFile(filepath.Join(root, "app.go"), []byte("package app\nvar X = 2\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			if code, err := Run(root, []string{"unit", "001"}, checkerFlags(`printf 'ALLOW: checked\n'`), &out, &stderr); err != nil || code != 0 {
				t.Fatalf("done code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
			}
			paths := receipt.List(root, "unit", "001")
			if len(paths) != 1 {
				t.Fatalf("receipts=%v", paths)
			}
			record, err := receipt.Read(paths[0])
			if err != nil || !receipt.Validate(root, record).Current {
				t.Fatalf("receipt invalid: %#v err=%v", record, err)
			}
			encoded, err := os.ReadFile(paths[0])
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatal(err)
			}
			if digest, exists := fields["specDigest"]; (!legacy && digest != wantDigest) || (legacy && exists) {
				t.Fatalf("receipt specDigest=%v exists=%v legacy=%v", digest, exists, legacy)
			}
		})
	}
}

func freezeUnit(t *testing.T) (string, string, *execstate.Maker) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	t.Setenv("MINT_FREEZE_GATE", filepath.Join(t.TempDir(), "gate"))
	t.Setenv("MINT_FREEZE_COMMAND", filepath.Join(t.TempDir(), "command"))
	root := doneRepo(t)
	spec := unitstore.SpecPath(root, "unit", "001")
	xml := `<task><id>001</id><title>Frozen spec</title><goal>Change app</goal><scope><can-modify>app.go</can-modify></scope><steps>Change app.go</steps><acceptance>WHEN x, THE system SHALL y</acceptance><commit>fix: change app</commit><gates>tests: touch '` + os.Getenv("MINT_FREEZE_GATE") + `'</gates></task>`
	if err := statehome.Write(spec, []byte(xml)); err != nil {
		t.Fatal(err)
	}
	return root, spec, &execstate.Maker{Executor: "codex", Vendor: "openai", Model: "gpt", Locality: "remote", ExecutionRef: "maker"}
}
