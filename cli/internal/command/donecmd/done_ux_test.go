package donecmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mint/internal/execstate"
	"mint/internal/floor"
	"mint/internal/unitstore"
)

func TestDoneCheckerDiagnostics(t *testing.T) {
	for _, jsonMode := range []bool{false, true} {
		t.Run(fmt.Sprintf("json=%v", jsonMode), func(t *testing.T) {
			t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			root := checkerUnit(t, false, "true")
			var body strings.Builder
			body.WriteString("BLOCK: missing regression test\n")
			for i := 2; i <= 25; i++ {
				fmt.Fprintf(&body, "detail %02d\n", i)
			}
			body.WriteString(strings.Repeat("x", 70<<10) + "\n")
			script := filepath.Join(t.TempDir(), "checker.sh")
			if err := os.WriteFile(script, []byte("#!/bin/sh\ncat <<'OUTPUT'\n"+body.String()+"OUTPUT\nprintf 'stderr detail\\n' >&2\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			flags := checkerFlags(script)
			flags.JSON = jsonMode
			var out, stderr bytes.Buffer
			code, err := Run(root, []string{"unit", "001"}, flags, &out, &stderr)
			if err != nil || code != 1 {
				t.Fatalf("code=%d err=%v stdout=%s stderr=%s", code, err, &out, &stderr)
			}
			logPath := filepath.Join(unitstore.GateLogDir(root, "unit", "001", "a1"), "checker.log")
			logged, err := os.ReadFile(logPath)
			want := body.String() + "stderr detail\n"
			if err != nil || string(logged) != want {
				t.Fatalf("checker log: bytes=%d want=%d err=%v", len(logged), len(want), err)
			}
			info, err := os.Stat(logPath)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("checker log must be private: info=%v err=%v", info, err)
			}
			if jsonMode {
				var response struct{ CheckerLog, CheckerOutput string }
				if err := json.Unmarshal(out.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				if response.CheckerLog != logPath || response.CheckerOutput != want[:64<<10] {
					t.Fatalf("checkerLog=%q checkerOutput bytes=%d", response.CheckerLog, len(response.CheckerOutput))
				}
			} else {
				_, shown, found := strings.Cut(stderr.String(), "checker said:\n")
				wantLines := strings.Join(strings.SplitN(want, "\n", 21)[:20], "\n") + "\n"
				if !found || shown != wantLines {
					t.Fatalf("checker preview=%q want=%q", shown, wantLines)
				}
			}
		})
	}
}

func TestCheckerMultilineAndArbitraryAttestations(t *testing.T) {
	command := `printf 'ALLOW: checked\nATTEST safety:\n- checked trust\n- checked boundaries\n\nignored paragraph\nATTEST performance: measured runtime\nATTEST empty:\nATTEST adversarial:\nATTEST tampering:\n\nnot a reason\n'; printf 'ATTEST safety: stderr spoof\n' >&2`
	got := runChecker(t.TempDir(), command, execstate.Provenance{}, time.Second, floor.Input{})
	want := map[string]string{"safety": "- checked trust - checked boundaries", "performance": "measured runtime"}
	if !reflect.DeepEqual(got["attestations"], want) || got["safetyReviewed"] != true || got["safetyReason"] != want["safety"] {
		t.Fatalf("verdict=%v", got)
	}
	warnings := []string{
		"ATTEST empty had no reason; put it on the same line",
		"ATTEST adversarial had no reason; put it on the same line",
		"ATTEST tampering had no reason; put it on the same line",
	}
	if !reflect.DeepEqual(got["checkerWarnings"], warnings) {
		t.Fatalf("warnings=%v want=%v", got["checkerWarnings"], warnings)
	}
	if got["adversarialReviewed"] != nil || got["tamperingReviewed"] != nil {
		t.Fatalf("empty attestation accepted: %v", got)
	}
}

func TestDoneCheckerWarnings(t *testing.T) {
	for _, jsonMode := range []bool{false, true} {
		t.Run(fmt.Sprintf("json=%v", jsonMode), func(t *testing.T) {
			t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			root := checkerUnit(t, false, "true")
			flags := checkerFlags(`printf 'ALLOW: checked\nATTEST performance:\n'`)
			flags.JSON = jsonMode
			var out, stderr bytes.Buffer
			code, err := Run(root, []string{"unit", "001"}, flags, &out, &stderr)
			if err != nil || code != 0 {
				t.Fatalf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
			}
			want := "ATTEST performance had no reason; put it on the same line"
			if jsonMode {
				var response struct{ CheckerWarnings []string }
				if err := json.Unmarshal(out.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(response.CheckerWarnings, []string{want}) {
					t.Fatalf("warnings=%v", response.CheckerWarnings)
				}
			} else if !strings.Contains(stderr.String(), want) {
				t.Fatalf("stderr=%s", &stderr)
			}
		})
	}
}

func TestDoneCheckerPreflightBeforeGateLogs(t *testing.T) {
	for _, name := range []string{"missing execution ref", "not executable", "missing path", "directory", "quoted path"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			marker := filepath.Join(t.TempDir(), "gate-ran")
			t.Setenv("MINT_PREFLIGHT_GATE", marker)
			root := checkerUnit(t, false, `touch "$MINT_PREFLIGHT_GATE"`)
			path := filepath.Join(root, "checker.sh")
			if name == "quoted path" {
				path = filepath.Join(root, "checker with space.sh")
			}
			if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf 'ALLOW: checked\\n'\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			flags := checkerFlags(path)
			want := path
			switch name {
			case "missing execution ref":
				flags.CheckerExecutionRef = ""
				want = "--checker-execution-ref"
			case "missing path":
				flags.Checker = path + "-missing"
				want = flags.Checker
			case "directory":
				flags.Checker, want = root, root
			case "quoted path":
				flags.Checker = "'" + path + "' --argument"
			}
			var out, stderr bytes.Buffer
			code, err := Run(root, []string{"unit", "001"}, flags, &out, &stderr)
			if code != 1 || err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
			}
			for _, absent := range []string{marker, unitstore.GateLogDir(root, "unit", "001", "a1")} {
				if _, err := os.Stat(absent); !os.IsNotExist(err) {
					t.Fatalf("preflight ran verify: %s: %v", absent, err)
				}
			}
		})
	}
}

func TestCheckerCommandPath(t *testing.T) {
	for _, tc := range []struct{ command, want string }{
		{" ./checker --flag", "./checker"},
		{"'./checker with space' --flag", "./checker with space"},
		{`"./checker with space" --flag`, "./checker with space"},
		{`./checker\ with\ space --flag`, "./checker with space"},
		{`./check"er"; echo done`, "./checker"},
		{`"./check\er"`, `./check\er`},
		{`"./check\"er"`, `./check"er`},
		{`"$CHECKER_DIR/checker"`, ""},
		{`'./$checker'`, "./$checker"},
		{`./check*`, ""},
		{`~/checker`, ""},
		{`INPUT=/tmp/input ./checker`, ""},
		{`./checker=name`, "./checker=name"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			if got := checkerCommandPath(tc.command); got != tc.want {
				t.Fatalf("path=%q want=%q", got, tc.want)
			}
		})
	}
}

func TestCheckerCapturesFailedOutput(t *testing.T) {
	var output bytes.Buffer
	got := runChecker(t.TempDir(), `printf 'partial stdout'; printf 'stderr detail\n' >&2; exit 7`, execstate.Provenance{}, time.Second, floor.Input{}, &output)
	if got["accepted"] != false || output.String() != "partial stdout\nstderr detail\n" {
		t.Fatalf("verdict=%v output=%q", got, &output)
	}
}
