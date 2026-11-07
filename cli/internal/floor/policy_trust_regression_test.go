package floor

import (
	"strings"
	"testing"
)

func TestVendorDiversityWaiverRequiresMintChecker(t *testing.T) {
	for _, source := range []string{"declared", "checker"} {
		for _, ran := range []bool{false, true} {
			input := passingInput()
			input.Patch = unifiedPatch(input.ChangedFiles[0], "const t = authToken(req)")
			input.CheckerRan = ran
			input.Verdict["source"] = source
			input.Verdict["vendorDiversityWaived"] = true
			input.Verdict["vendorDiversityReason"] = "only one model vendor is configured on this box"
			if !IsSafetyTier(input) {
				t.Fatal("fixture must infer the safety tier")
			}
			if got := vendorDiversityWaived(input); got != ran {
				t.Errorf("source=%q CheckerRan=%v: waived=%v", source, ran, got)
			}
			if got := clauseMakerChecker(input); got.pass != ran {
				t.Errorf("source=%q CheckerRan=%v: maker/checker=%#v", source, ran, got)
			}
		}
	}
}

func TestDocsOnlyStillRequiresDeclaredReview(t *testing.T) {
	for _, file := range []string{"AGENTS.md", "testdata/input.txt", "docs/guide.md"} {
		t.Run(file, func(t *testing.T) {
			input := passingInput()
			input.Spec = strings.Replace(specWith(file), "</task>", "<reviews>security</reviews></task>", 1)
			input.ChangedFiles = []string{file}
			input.RequiredReviews = []string{"security"}
			got := clauseResult(t, Enforce(input), 1)
			if got.Pass || !strings.Contains(reason(got), "security (not run)") {
				t.Fatalf("docs-only change bypassed declared review: %#v", got)
			}
			input.Reviews = reviewMap("security", "passed", "codex", "reviewer")
			if got := clauseResult(t, Enforce(input), 1); !got.Pass {
				t.Fatalf("observed independent review did not satisfy docs policy: %#v", got)
			}
		})
	}
}
