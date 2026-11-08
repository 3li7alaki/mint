package floor

import (
	"strings"
	"testing"

	"mint/internal/specschema"
)

func TestDeclaredSafetyReviewLensCannotWaiveVendorDiversity(t *testing.T) {
	for _, lens := range []string{"security", "trust-boundary", "accessibility", "data-loss", "safety"} {
		for _, evidence := range []string{"checker", "observed review"} {
			for _, reviewer := range []struct {
				executor, vendor string
				wantPass         bool
			}{
				{"claude", "anthropic", false},
				{"codex", "openai", true},
			} {
				t.Run(lens+"/"+evidence+"/"+reviewer.vendor, func(t *testing.T) {
					input := passingInput()
					input.Spec = strings.Replace(input.Spec, "</task>", "<reviews>"+lens+"</reviews></task>", 1)
					input.RequiredReviews = specschema.ResolveSpecReviews(input.Spec)
					input.SourceDigest = "sha256:current"
					input.CheckerRan = true
					input.Verdict["vendorDiversityWaived"] = true
					input.Verdict["vendorDiversityReason"] = "only one model vendor is configured on this box"
					if evidence == "checker" {
						input.Verdict["executor"] = reviewer.executor
						input.Verdict["vendor"] = reviewer.vendor
						input.Verdict["attestations"] = map[string]string{lens: "checked boundary inputs"}
					} else {
						input.Reviews = reviewMap(lens, "passed", reviewer.executor, "fresh-execution")
					}
					if IsSafetyTier(input) {
						t.Fatal("fixture must require the lens without a safety tier")
					}
					got := clauseResult(t, Enforce(input), 1)
					if got.Pass != reviewer.wantPass {
						t.Fatalf("clause 1 pass=%v, want %v: %s", got.Pass, reviewer.wantPass, reason(got))
					}
					if !reviewer.wantPass {
						for _, want := range []string{"declared safety review lens", "different model vendor", "waiver cannot cover"} {
							if !strings.Contains(reason(got), want) {
								t.Errorf("failure reason %q must contain %q", reason(got), want)
							}
						}
					}
				})
			}
		}
	}
}

func TestInferredSafetyTierWaiverWithoutDeclaredLens(t *testing.T) {
	input := passingInput()
	input.Patch = unifiedPatch(input.ChangedFiles[0], "const t = authToken(req)")
	input.CheckerRan = true
	input.Verdict["vendorDiversityWaived"] = true
	input.Verdict["vendorDiversityReason"] = "only one model vendor is configured on this box"
	input.Verdict["adversarialReviewed"] = true
	input.Verdict["adversarialReason"] = "drove malformed tokens through the boundary"
	input.Verdict["safetyReviewed"] = true
	input.Verdict["safetyReason"] = "checked bypass and leakage paths"
	if hit, declared := safetyTier(input); !hit || declared {
		t.Fatal("fixture must infer the safety tier")
	}
	if result := Enforce(input); !result.Pass {
		t.Fatalf("inferred safety tier with waiver should pass all clauses: %#v", result)
	}
}
