package execcmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"mint/internal/execstate"
	"mint/internal/floor"
	"mint/internal/proc"
	"mint/internal/unitstore"
)

const defaultReviewTimeout = 15 * time.Minute // Match the acceptance checker's review budget.

// runReviewer runs one reviewer and records what it said as an observed review.
func runReviewer(root, slug, specID, attemptID, sourceDigest string, stdin []byte, reviewer execstate.Provenance, lens, command string, timeout time.Duration) (*execstate.State, string, string, error) {
	started := time.Now()
	out, diagnostics, exceeded, timedOut, runErr := proc.RunCommand(root, command, stdin, timeout)
	// A reviewer that never said PASS or FAIL (crash, timeout, refusal, empty output) is recorded
	// as no-verdict, not failed: saqr lost five rounds to infra failures that looked like FAILs.
	verdict, reason, said := "no-verdict", "malformed review first line: expected PASS: <reason> or FAIL: <reason>", ""
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		decision, detail, valid := strings.Cut(line, ": ")
		if valid && strings.TrimSpace(detail) != "" && (decision == "PASS" || decision == "FAIL") {
			said, reason = decision, strings.TrimSpace(detail)
		}
		break
	}
	switch {
	case said == "FAIL":
		verdict = "failed"
	case timedOut:
		reason = fmt.Sprintf("review timed out after %s", timeout)
	case exceeded:
		reason = "review stdout exceeded 1 MiB"
	case runErr != nil:
		reason = fmt.Sprintf("review command failed: %v", runErr)
	case said == "PASS":
		verdict = "passed"
	}
	if verdict == "no-verdict" {
		reason = "no verdict: " + reason
	}
	if len(out) > 0 && len(diagnostics) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	state, err := execstate.RecordObservedReview(root, slug, specID, lens, verdict, attemptID, &reviewer, append(out, diagnostics...), sourceDigest, command, started)
	return state, verdict, reason, err
}

func refuseDoomedReviewer(root, slug, specID string, state *execstate.State, lens, vendor string) error {
	if state.Maker == nil {
		return nil
	}
	spec, err := os.ReadFile(unitstore.SpecPath(root, slug, specID))
	if err != nil {
		return err
	}
	if reason := floor.SafetyReviewerConflict(string(spec), state.Maker.Vendor, lens, vendor); reason != "" {
		return fmt.Errorf("%s", reason)
	}
	return nil
}

type reviewPlan struct {
	SchemaVersion int             `json:"schemaVersion"`
	Reviews       []plannedReview `json:"reviews"`
}

type plannedReview struct {
	Lens string `json:"lens"`
	execstate.Provenance
	Timeout string `json:"timeout"`
	Command string `json:"command"`
	timeout time.Duration
}

const runReviewsUsage = "Usage: mint exec run-reviews <slug> <spec-id> <plan.json> [--attempt <id>] [--timeout <duration>]"

// readReviewPlan rejects the whole plan on any error: a typo must not cost a gate run or leave
// half a round recorded.
func readReviewPlan(path string, fallback time.Duration) ([]plannedReview, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var plan reviewPlan
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&plan); err != nil {
		return nil, fmt.Errorf("review plan: %w", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("review plan: one JSON object expected")
	}
	if plan.SchemaVersion != 1 || len(plan.Reviews) == 0 {
		return nil, fmt.Errorf("review plan: schemaVersion 1 and at least one review are required")
	}
	seen := map[string]bool{}
	for i := range plan.Reviews {
		review := &plan.Reviews[i]
		// Reviews holds one verdict per lens, so a second reviewer of a lens would hide the first.
		// Case-insensitive filesystems give two spellings one log file.
		key := strings.ToLower(review.Lens)
		if strings.TrimSpace(review.Lens) == "" || !execstate.IsLiteralSegment(review.Lens) || seen[key] {
			return nil, fmt.Errorf("review plan: lens %q must be a literal path segment, listed once", review.Lens)
		}
		seen[key] = true
		if strings.TrimSpace(review.Command) == "" {
			return nil, fmt.Errorf("review plan: %s: command is required", review.Lens)
		}
		if review.Provenance, err = execstate.ValidateProvenance(review.Provenance); err != nil {
			return nil, fmt.Errorf("review plan: %s: provenance: %w", review.Lens, err)
		}
		if review.timeout = fallback; review.Timeout != "" {
			if review.timeout, err = time.ParseDuration(review.Timeout); err != nil || review.timeout <= 0 {
				return nil, fmt.Errorf("review plan: %s: timeout must be a positive Go duration", review.Lens)
			}
		}
	}
	return plan.Reviews, nil
}

// runReviews runs the gates once, then every planned reviewer at the same time. Red gates start
// no reviewer: the code has to change anyway, and that stales any review of it.
func runReviews(root string, args []string, flags Flags, stdout, stderr io.Writer) (int, error) {
	if len(args) != 3 {
		return 1, fmt.Errorf(runReviewsUsage)
	}
	slug, specID := args[0], args[1]
	if !execstate.IsLiteralSegment(slug) || !execstate.IsLiteralSegment(specID) {
		return 1, fmt.Errorf("slug and spec-id must be literal path segments")
	}
	if flags.Timeout < 0 {
		return 1, fmt.Errorf("--timeout must be positive")
	}
	if flags.Timeout == 0 {
		flags.Timeout = defaultReviewTimeout
	}
	plan, err := readReviewPlan(args[2], flags.Timeout)
	if err != nil {
		return 1, err
	}
	attemptID, err := resolveAttemptID(root, slug, specID, flags.Attempt)
	if err != nil {
		return 1, err
	}
	state, ok := execstate.Read(root, slug, specID, attemptID)
	if !ok || state.CompletedAt != nil {
		return 1, fmt.Errorf("review requires an existing non-terminal attempt")
	}
	for _, review := range plan {
		if err := refuseDoomedReviewer(root, slug, specID, state, review.Lens, review.Vendor); err != nil {
			return 1, err
		}
	}
	input, err := floor.BuildInput(root, floor.BuildOptions{
		Slug: slug, SpecID: specID, AttemptID: attemptID, SpecPath: unitstore.SpecPath(root, slug, specID),
	})
	if err != nil {
		return 1, err
	}
	if input.Gates == nil || !input.Gates.OK {
		fmt.Fprintln(stderr, "gates are not green, so no reviewer was started; run mint verify to see why")
		return 1, nil
	}
	stdin, err := floor.ReviewPayload(input)
	if err != nil {
		return 1, err
	}
	lines, errs, passed := make([]string, len(plan)), make([]error, len(plan)), make([]bool, len(plan))
	var wait sync.WaitGroup
	for i := range plan {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			review := plan[i]
			_, verdict, reason, err := runReviewer(root, slug, specID, attemptID, input.SourceDigest, stdin, review.Provenance, review.Lens, review.Command, review.timeout)
			lines[i], errs[i], passed[i] = fmt.Sprintf("%s: %s: %s", review.Lens, verdict, reason), err, verdict == "passed"
		}(i)
	}
	wait.Wait()
	code := 0
	for i := range plan {
		if errs[i] != nil {
			lines[i] = fmt.Sprintf("%s: not recorded: %v", plan[i].Lens, errs[i])
		}
		if errs[i] != nil || !passed[i] {
			code = 1
		}
		fmt.Fprintln(stderr, lines[i])
	}
	if state, ok = execstate.Read(root, slug, specID, attemptID); !ok {
		return 1, fmt.Errorf("attempt state disappeared while reviews ran")
	}
	if printed, err := printJSON(stdout, state); err != nil {
		return printed, err
	}
	return code, nil
}
