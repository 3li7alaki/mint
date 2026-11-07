package execcmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"mint/internal/execstate"
)

func TestRunReviewRecordsExactCommandDigest(t *testing.T) {
	for _, commandArgs := range [][]string{
		{"printf 'PASS: ok\\n'"},
		{"printf", "'PASS: ok\\n'", "", ";", ": audit"},
	} {
		command := strings.Join(commandArgs, " ")
		t.Run(command, func(t *testing.T) {
			root, flags := reviewUnit(t)
			args := append([]string{"run-review", "unit", "001", "security", "--"}, commandArgs...)
			var out, stderr bytes.Buffer
			code, err := Run(root, args, flags, &out, &stderr)
			if err != nil || code != 0 {
				t.Fatalf("code=%d err=%v out=%s stderr=%s", code, err, &out, &stderr)
			}
			var printed execstate.State
			if err := json.Unmarshal(out.Bytes(), &printed); err != nil {
				t.Fatal(err)
			}
			stored, ok := execstate.Read(root, "unit", "001", "a1")
			if !ok {
				t.Fatal("missing attempt")
			}
			want := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(command)))
			if printed.Reviews["security"].CommandDigest != want || stored.Reviews["security"].CommandDigest != want {
				t.Fatalf("printed=%#v stored=%#v want=%q", printed.Reviews["security"], stored.Reviews["security"], want)
			}
		})
	}
}
