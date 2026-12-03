package execcmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mint/internal/execstate"
	"mint/internal/floor"
	"mint/internal/snapshot"
	"mint/internal/unitstore"
)

func TestRecordReviewIsDeclaredAndCannotSatisfyRequiredLens(t *testing.T) {
	root, flags := reviewUnit(t)
	var out, stderr bytes.Buffer
	code, err := Run(root, []string{"record-review", "unit", "001", "security", "passed"}, flags, &out, &stderr)
	if err != nil || code != 0 || !strings.Contains(stderr.String(), "declared") || !strings.Contains(stderr.String(), "will not satisfy") {
		t.Fatalf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
	}
	var state execstate.State
	if err := json.Unmarshal(out.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Reviews["security"].Observed || !bytes.Contains(out.Bytes(), []byte(`"observed": false`)) {
		t.Fatalf("declared review looks observed: %s", &out)
	}
	input := reviewInput(t, root)
	if c := floor.Enforce(input).Clauses[0]; c.Pass || c.Reason == nil || !strings.Contains(*c.Reason, "declared, not observed") {
		t.Fatalf("declared cross-vendor review satisfied lens: %#v", c)
	}
}

func TestRunReviewEvidenceAndRequiredLens(t *testing.T) {
	for _, tc := range []struct {
		name, command, verdict string
	}{
		{"pass", "printf '\nPASS: ok\nfull report\n'; printf 'diagnostic\n' >&2", "passed"},
		{"fail", "printf 'FAIL: x\n'", "failed"},
		{"fail nonzero", "printf 'FAIL: x\n'; exit 1", "failed"},
		{"malformed", "printf 'looks good\nPASS: too late\n'", "no-verdict"},
		{"no reason", "printf 'PASS: \n'", "no-verdict"},
		{"case sensitive", "printf 'pass: ok\n'", "no-verdict"},
		{"empty", "printf '\n  \n'", "no-verdict"},
		{"stderr only", "printf 'PASS: ok\n' >&2", "no-verdict"},
		{"nonzero", "printf 'PASS: ok\n'; exit 7", "no-verdict"},
		{"timeout", "sleep 30 & wait", "no-verdict"},
		{"oversized", "printf 'PASS: ok\n'; head -c 1048576 /dev/zero", "no-verdict"},
		{"unbounded", "printf 'PASS: ok\n'; cat /dev/zero", "no-verdict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, flags := reviewUnit(t)
			flags.Timeout = time.Second
			before, err := snapshot.Capture(root, "")
			if err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			start := time.Now()
			code, err := Run(root, []string{"run-review", "unit", "001", "security", "--", tc.command}, flags, &out, &stderr)
			pass := tc.verdict == "passed"
			if err != nil || (code == 0) != pass || (tc.verdict == "no-verdict") != strings.HasPrefix(stderr.String(), "no verdict: ") {
				t.Fatalf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
			}
			if time.Since(start) > 5*time.Second {
				t.Fatal("review did not stop within bounded time")
			}
			state, ok := execstate.Read(root, "unit", "001", "a1")
			if !ok {
				t.Fatal("missing attempt")
			}
			review := state.Reviews["security"]
			body, err := os.ReadFile(execstate.ReviewLogPath(root, "unit", "001", "a1", "security"))
			if err != nil {
				t.Fatal(err)
			}
			if !review.Observed || review.SourceDigest != before.Digest || review.OutputDigest != fmt.Sprintf("sha256:%x", sha256.Sum256(body)) || review.Verdict != tc.verdict {
				t.Fatalf("review=%#v, log length=%d", review, len(body))
			}
			if pass && string(body) != "\nPASS: ok\nfull report\ndiagnostic\n" {
				t.Fatalf("full output missing: %q", body)
			}
			// BuildInput reruns gates, which must not erase the review's output log.
			input := reviewInput(t, root)
			if c := floor.Enforce(input).Clauses[0]; c.Pass != pass {
				t.Fatalf("required lens result=%#v, want pass=%v", c, pass)
			}
			if again, err := os.ReadFile(execstate.ReviewLogPath(root, "unit", "001", "a1", "security")); err != nil || !bytes.Equal(again, body) {
				t.Fatalf("gate rerun lost review log: %v", err)
			}
		})
	}
}

// Reviews keeps the latest verdict per lens; every round, its log included, must survive it.
func TestRunReviewKeepsEveryRound(t *testing.T) {
	root, flags := reviewUnit(t)
	// A log a crashed run left behind keeps its bytes.
	orphan := filepath.Join(filepath.Dir(execstate.ReviewLogPath(root, "unit", "001", "a1", "security")), "round-002.log")
	if err := os.MkdirAll(filepath.Dir(orphan), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphan, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"printf 'FAIL: first\n'", "true", "printf 'PASS: third\n'"} {
		var out, stderr bytes.Buffer
		if _, err := Run(root, []string{"run-review", "unit", "001", "security", "--", command}, flags, &out, &stderr); err != nil {
			t.Fatal(err)
		}
	}
	if body, err := os.ReadFile(orphan); err != nil || string(body) != "orphan" {
		t.Fatalf("orphan round log overwritten: %q %v", body, err)
	}
	state, _ := execstate.Read(root, "unit", "001", "a1")
	var verdicts []string
	for _, round := range state.ReviewRounds {
		verdicts = append(verdicts, round.Verdict)
		body, err := os.ReadFile(filepath.Join(filepath.Dir(execstate.ReviewLogPath(root, "unit", "001", "a1", "security")), round.Log))
		if err != nil || round.OutputDigest != fmt.Sprintf("sha256:%x", sha256.Sum256(body)) || round.StartedAt > round.FinishedAt {
			t.Fatalf("round %#v: %v", round, err)
		}
	}
	if got := strings.Join(verdicts, ","); got != "failed,no-verdict,passed" || state.Reviews["security"].Verdict != "passed" {
		t.Fatalf("rounds=%s latest=%s", got, state.Reviews["security"].Verdict)
	}
}

func TestRunReviewReceivesCheckerPayloadAndRejectsSourceChanges(t *testing.T) {
	root, flags := reviewUnit(t)
	path := filepath.Join(t.TempDir(), "payload.json")
	t.Setenv("MINT_REVIEW_INPUT", path)
	var out, stderr bytes.Buffer
	code, err := Run(root, []string{"run-review", "unit", "001", "security", "--", `cat > "$MINT_REVIEW_INPUT"; printf 'PASS: ok\n'`}, flags, &out, &stderr)
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		SchemaVersion int            `json:"schemaVersion"`
		Spec          string         `json:"spec"`
		ChangedFiles  []string       `json:"changedFiles"`
		Patch         string         `json:"patch"`
		Gates         map[string]any `json:"gates"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.SchemaVersion != 1 || !strings.Contains(payload.Spec, "<reviews>security</reviews>") || strings.Join(payload.ChangedFiles, ",") != "app.go" || !strings.Contains(payload.Patch, "+var X = 2") || payload.Gates["ok"] != true || payload.Gates["mode"] != "replay" {
		t.Fatalf("payload=%s err=%v", body, err)
	}
	if err := os.WriteFile(filepath.Join(root, "app.go"), []byte("package app\nvar X = 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := floor.Enforce(reviewInput(t, root)).Clauses[0]; c.Pass || c.Reason == nil || !strings.Contains(*c.Reason, "source changed") {
		t.Fatalf("stale review satisfied floor: %#v", c)
	}
}

func TestRunReviewRejectsInvalidRequestsBeforeExecution(t *testing.T) {
	for _, kind := range []string{"missing separator", "missing command", "blank command", "unsafe lens", "missing provenance", "negative timeout", "terminal"} {
		t.Run(kind, func(t *testing.T) {
			root, flags := reviewUnit(t)
			marker := filepath.Join(t.TempDir(), "ran")
			t.Setenv("MINT_REVIEW_MARKER", marker)
			args := []string{"run-review", "unit", "001", "security", "--", `touch "$MINT_REVIEW_MARKER"`}
			switch kind {
			case "missing separator":
				args = append(args[:4], args[5:]...)
			case "missing command":
				args = args[:5]
			case "blank command":
				args[5] = " "
			case "unsafe lens":
				args[3] = "../../outside"
			case "missing provenance":
				flags.Vendor = ""
			case "negative timeout":
				flags.Timeout = -time.Second
			case "terminal":
				if _, err := execstate.SetStatus(root, "unit", "001", "external-stop", "a1", nil); err != nil {
					t.Fatal(err)
				}
			}
			var out, stderr bytes.Buffer
			if code, err := Run(root, args, flags, &out, &stderr); code == 0 && err == nil {
				t.Fatalf("invalid request succeeded: %s", &out)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("invalid request ran command: %v", err)
			}
		})
	}
}

func reviewInput(t *testing.T, root string) floor.Input {
	t.Helper()
	input, err := floor.BuildInput(root, floor.BuildOptions{Slug: "unit", SpecID: "001", AttemptID: "a1", SpecPath: unitstore.SpecPath(root, "unit", "001"), TerminalState: "done-verified"})
	if err != nil {
		t.Fatal(err)
	}
	input.Verdict = map[string]any{"accepted": true, "executor": "reviewer", "vendor": "anthropic", "model": "test", "locality": "local", "executionRef": "checker"}
	return input
}

func reviewUnit(t *testing.T, gateOverride ...string) (string, Flags) {
	t.Helper()
	t.Setenv("MINT_STATE_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("MINT_VENDOR", "")
	root := t.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	cmd = exec.Command("git", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "base")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
	path := unitstore.SpecPath(root, "unit", "001")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	gate := "true"
	if len(gateOverride) > 0 {
		gate = gateOverride[0]
	}
	if err := os.WriteFile(path, []byte(`<task><scope><can-modify>app.go</can-modify></scope><gates>tests: `+gate+`</gates><reviews>security</reviews></task>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := execstate.Init(root, "unit", "001", "a1", &execstate.Maker{Executor: "codex", Vendor: "openai", Model: "test", Locality: "local", ExecutionRef: "maker"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app.go"), []byte("package app\nvar X = 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, Flags{Attempt: "a1", Executor: "reviewer", Vendor: "anthropic", Model: "test", Locality: "local", ExecutionRef: "review-1"}
}
