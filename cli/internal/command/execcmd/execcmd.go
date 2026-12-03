package execcmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"mint/internal/execstate"
	"mint/internal/floor"
	"mint/internal/proc"
	"mint/internal/unitstore"
)

type Flags struct {
	Attempt      string
	Executor     string
	Vendor       string
	Model        string
	Locality     string
	ExecutionRef string
	ObservedBy   string
	Attestation  string
	Commit       string
	Timeout      time.Duration
}

func Run(root string, args []string, flags Flags, stdout, stderr io.Writer) (int, error) {
	if len(args) == 0 {
		return usage(stdout)
	}
	switch args[0] {
	case "init":
		if len(args) != 3 {
			return 1, fmt.Errorf("Usage: mint exec init <slug> <spec-id> [--attempt <id>] --executor <name> --vendor <name> --model <name> --locality <local|remote> [--execution-ref <ref>]")
		}
		attemptID, err := newAttemptID(flags.Attempt)
		if err != nil {
			return 1, err
		}
		maker := provenance(flags, attemptID)
		state, err := execstate.Init(root, args[1], args[2], attemptID, &maker)
		if err != nil {
			return 1, err
		}
		return printJSON(stdout, state)

	case "record-gate":
		if len(args) != 5 {
			return 1, fmt.Errorf("Usage: mint exec record-gate <slug> <spec-id> <gate> <pass|fail|skip> --attempt <id>")
		}
		attemptID, err := resolveAttemptID(root, args[1], args[2], flags.Attempt)
		if err != nil {
			return 1, err
		}
		state, err := execstate.RecordGate(root, args[1], args[2], args[3], args[4], attemptID)
		if err != nil {
			return 1, err
		}
		return printJSON(stdout, state)

	case "run-review":
		if len(args) < 6 || args[4] != "--" || strings.TrimSpace(strings.Join(args[5:], " ")) == "" {
			return 1, fmt.Errorf("Usage: mint exec run-review <slug> <spec-id> <lens> [--timeout <duration>] -- <command...>")
		}
		if !execstate.IsLiteralSegment(args[1]) || !execstate.IsLiteralSegment(args[2]) || !execstate.IsLiteralSegment(args[3]) {
			return 1, fmt.Errorf("slug, spec-id and lens must be literal path segments")
		}
		if flags.Timeout < 0 {
			return 1, fmt.Errorf("--timeout must be positive")
		}
		if flags.Timeout == 0 {
			flags.Timeout = 15 * time.Minute // Match the acceptance checker's review budget.
		}
		attemptID, err := resolveAttemptID(root, args[1], args[2], flags.Attempt)
		if err != nil {
			return 1, err
		}
		reviewer, err := execstate.ValidateProvenance(provenance(flags, ""))
		if err != nil {
			return 1, fmt.Errorf("review provenance: %w", err)
		}
		state, ok := execstate.Read(root, args[1], args[2], attemptID)
		if !ok || state.CompletedAt != nil {
			return 1, fmt.Errorf("review requires an existing non-terminal attempt")
		}
		input, err := floor.BuildInput(root, floor.BuildOptions{
			Slug: args[1], SpecID: args[2], AttemptID: attemptID, SpecPath: unitstore.SpecPath(root, args[1], args[2]),
		})
		if err != nil {
			return 1, err
		}
		stdin, err := floor.ReviewPayload(input)
		if err != nil {
			return 1, err
		}
		command := strings.Join(args[5:], " ")
		started := time.Now()
		out, diagnostics, exceeded, timedOut, runErr := proc.RunCommand(root, command, stdin, flags.Timeout)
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
			reason = fmt.Sprintf("review timed out after %s", flags.Timeout)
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
		state, err = execstate.RecordObservedReview(root, args[1], args[2], args[3], verdict, attemptID, &reviewer, append(out, diagnostics...), input.SourceDigest, command, started)
		if err != nil {
			return 1, err
		}
		code, err := printJSON(stdout, state)
		if verdict != "passed" {
			fmt.Fprintln(stderr, reason)
			code = 1
		}
		return code, err

	case "record-review":
		if len(args) != 5 {
			return 1, fmt.Errorf("Usage: mint exec record-review <slug> <spec-id> <lens> <passed|failed> --attempt <id> --executor <name> --vendor <name> --model <name> --locality <local|remote> --execution-ref <ref>")
		}
		attemptID, err := resolveAttemptID(root, args[1], args[2], flags.Attempt)
		if err != nil {
			return 1, err
		}
		reviewer := provenance(flags, "")
		state, err := execstate.RecordReview(root, args[1], args[2], args[3], args[4], attemptID, &reviewer)
		if err != nil {
			return 1, err
		}
		fmt.Fprintln(stderr, "Review recorded as declared; it will not satisfy a required review lens.")
		return printJSON(stdout, state)

	case "set-status":
		if len(args) != 4 {
			return 1, fmt.Errorf("Usage: mint exec set-status <slug> <spec-id> <state> --attempt <id> [--commit <hash>]")
		}
		attemptID, err := resolveAttemptID(root, args[1], args[2], flags.Attempt)
		if err != nil {
			return 1, err
		}
		var commit *string
		if flags.Commit != "" {
			commit = &flags.Commit
		}
		state, err := execstate.SetStatus(root, args[1], args[2], args[3], attemptID, commit)
		if err != nil {
			return 1, err
		}
		return printJSON(stdout, state)

	case "show":
		if len(args) != 3 {
			return 1, fmt.Errorf("Usage: mint exec show <slug> <spec-id> [--attempt <id>]")
		}
		attemptID, err := resolveAttemptID(root, args[1], args[2], flags.Attempt)
		if err != nil {
			return 1, err
		}
		state, ok := execstate.Read(root, args[1], args[2], attemptID)
		if !ok {
			fmt.Fprintf(stderr, "attempt %s not found\n", attemptID)
			return 1, nil
		}
		return printJSON(stdout, state)
	default:
		return usage(stdout)
	}
}

func ResolveAttemptID(root, slug, specID, explicit string) (string, error) {
	return resolveAttemptID(root, slug, specID, explicit)
}

func resolveAttemptID(root, slug, specID, explicit string) (string, error) {
	if id := strings.TrimSpace(explicit); id != "" {
		if !execstate.IsLiteralSegment(id) {
			return "", fmt.Errorf("invalid attempt %q", id)
		}
		return id, nil
	}
	attempts := execstate.Attempts(root, slug, specID)
	if len(attempts) == 1 {
		return attempts[0], nil
	}
	if len(attempts) == 0 {
		return "", fmt.Errorf("no attempt for %s/%s; run mint exec init", slug, specID)
	}
	return "", fmt.Errorf("multiple attempts exist for %s/%s (%s); pass --attempt <id>", slug, specID, strings.Join(attempts, ", "))
}

func newAttemptID(explicit string) (string, error) {
	if id := strings.TrimSpace(explicit); id != "" {
		if !execstate.IsLiteralSegment(id) {
			return "", fmt.Errorf("invalid attempt %q", id)
		}
		return id, nil
	}
	return unitstore.GenerateAttemptID(time.Now())
}

func provenance(flags Flags, fallbackRef string) execstate.Provenance {
	return execstate.Provenance{
		Executor:     first(flags.Executor, os.Getenv("MINT_EXECUTOR")),
		Vendor:       first(flags.Vendor, os.Getenv("MINT_VENDOR")),
		Model:        first(flags.Model, os.Getenv("MINT_MODEL")),
		Locality:     first(flags.Locality, os.Getenv("MINT_LOCALITY")),
		ExecutionRef: first(flags.ExecutionRef, os.Getenv("MINT_EXECUTION_REF"), fallbackRef),
		ObservedBy:   flags.ObservedBy,
		Attestation:  flags.Attestation,
	}
}

func first(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func printJSON(stdout io.Writer, value any) (int, error) {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return 1, err
	}
	_, err = fmt.Fprintln(stdout, string(b))
	return 0, err
}

func usage(stdout io.Writer) (int, error) {
	fmt.Fprintln(stdout, "Usage: mint exec init|record-gate|run-review|record-review|set-status|show ...")
	return 1, nil
}
