package floor

import (
	"strings"
	"testing"

	"mint/internal/execstate"
)

func TestTypedPassingCrossVendorReviewCannotSatisfyRequiredLens(t *testing.T) {
	input := passingInput()
	input.RequiredReviews = []string{"security"}
	input.Reviews = reviewMap("security", "passed", "codex", "reviewer")
	review := input.Reviews["security"]
	review.Observed = false
	input.Reviews["security"] = review
	got := missingDeclaredReviews(input)
	if !strings.Contains(got, "security (declared, not observed)") {
		t.Fatalf("typed-in cross-vendor review satisfied required lens: %q", got)
	}
}

func TestRequiredReviewObservationAndCheckerAttestations(t *testing.T) {
	for _, tc := range []struct {
		name, lens string
		change     func(*Input)
		want       string
	}{
		{"observed", "security", func(i *Input) {
			i.Reviews = reviewMap("security", "passed", "codex", "reviewer")
		}, ""},
		{"stale", "security", func(i *Input) {
			i.Reviews = reviewMap("security", "passed", "codex", "reviewer")
			i.SourceDigest = "sha256:new"
		}, "source changed"},
		{"missing source", "security", func(i *Input) {
			i.Reviews = reviewMap("security", "passed", "codex", "reviewer")
			i.SourceDigest = "sha256:current"
			r := i.Reviews["security"]
			r.SourceDigest = ""
			i.Reviews["security"] = r
		}, "source changed"},
		{"checker lens", "security", func(i *Input) {
			i.CheckerRan = true
			i.Verdict["attestations"] = map[string]string{"security": "checked boundary inputs"}
		}, ""},
		{"decoded checker lens", "security", func(i *Input) {
			i.CheckerRan = true
			i.Verdict["attestations"] = map[string]any{"security": "checked boundary inputs"}
		}, ""},
		{"declared checker lens", "security", func(i *Input) {
			i.Verdict["source"] = "declared"
			i.Verdict["attestations"] = map[string]string{"security": "checked boundary inputs"}
		}, "not run"},
		{"same vendor checker lens", "security", func(i *Input) {
			i.CheckerRan = true
			i.Verdict["vendor"] = i.MakerVendor
			i.Verdict["attestations"] = map[string]string{"security": "checked boundary inputs"}
		}, "different model vendor"},
		{"maker checker lens", "quality", func(i *Input) {
			i.CheckerRan = true
			i.Verdict["vendor"] = i.MakerVendor
			i.Verdict["executionRef"] = i.MakerExecutionRef
			i.Verdict["attestations"] = map[string]string{"quality": "checked result"}
		}, "maker's own execution"},
		{"invalid checker provenance", "security", func(i *Input) {
			i.CheckerRan = true
			delete(i.Verdict, "vendor")
			i.Verdict["attestations"] = map[string]string{"security": "checked boundary inputs"}
		}, "invalid reviewer provenance"},
		{"blank attestation", "security", func(i *Input) {
			i.CheckerRan = true
			i.Verdict["attestations"] = map[string]string{"security": "  "}
		}, "not run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := passingInput()
			input.SourceDigest = "sha256:current"
			input.RequiredReviews = []string{tc.lens}
			input.Verdict["source"] = "checker"
			input.Verdict["vendor"] = "openai"
			tc.change(&input)
			got := missingDeclaredReviews(input)
			if (tc.want == "" && got != "") || (tc.want != "" && !strings.Contains(got, tc.want)) {
				t.Fatalf("missing reviews=%q, want %q", got, tc.want)
			}
		})
	}
	for _, lens := range []string{"adversarial", "safety", "tampering"} {
		t.Run("legacy "+lens, func(t *testing.T) {
			input := passingInput()
			input.CheckerRan = true
			input.RequiredReviews = []string{lens}
			input.Verdict["source"] = "checker"
			input.Verdict["vendor"] = "openai"
			input.Verdict[lens+"Reviewed"] = true
			if got := missingDeclaredReviews(input); got != "" {
				t.Fatal(got)
			}
		})
	}
}

func TestObservedReviewStillRequiresIndependentProvenance(t *testing.T) {
	input := passingInput()
	input.RequiredReviews = []string{"quality"}
	input.Reviews = map[string]execstate.Review{"quality": {Observed: true, Verdict: "passed"}}
	if got := missingDeclaredReviews(input); !strings.Contains(got, "invalid reviewer provenance") {
		t.Fatalf("missing provenance passed: %q", got)
	}
}
