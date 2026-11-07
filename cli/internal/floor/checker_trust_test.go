package floor

import (
	"strings"
	"testing"
)

func TestCheckerAttestationRequiresMintExecution(t *testing.T) {
	for _, source := range []string{"checker", "external"} {
		for _, ran := range []bool{false, true} {
			input := passingInput()
			input.RequiredReviews = []string{"security"}
			input.CheckerRan = ran
			input.Verdict["source"] = source
			input.Verdict["vendor"] = "openai"
			input.Verdict["attestations"] = map[string]any{"security": "ok"}
			got := missingDeclaredReviews(input)
			if (ran && got != "") || (!ran && !strings.Contains(got, "security (not run)")) {
				t.Fatalf("source=%q CheckerRan=%v: missing reviews=%q", source, ran, got)
			}
		}
	}
}
