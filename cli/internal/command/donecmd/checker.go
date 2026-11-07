package donecmd

import (
	"fmt"
	"io"
	"strings"
	"time"

	"mint/internal/execstate"
	"mint/internal/floor"
	"mint/internal/proc"
)

// A full review of a large diff by a high-effort model routinely takes several minutes.
const DefaultCheckerTimeout = 15 * time.Minute

func runChecker(root, command string, provenance execstate.Provenance, timeout time.Duration, input floor.Input, output ...io.Writer) map[string]any {
	verdict := map[string]any{
		"schemaVersion": 1, "accepted": false, "source": "checker",
		"executor": provenance.Executor, "vendor": provenance.Vendor,
		"model": provenance.Model, "locality": provenance.Locality,
		"executionRef": provenance.ExecutionRef,
	}
	fail := func(reason string) map[string]any {
		verdict["checkerReason"] = reason
		return verdict
	}
	stdin, err := floor.ReviewPayload(input)
	if err != nil {
		return fail(fmt.Sprintf("checker input: %v", err))
	}
	stdout, stderr, exceeded, timedOut, err := proc.RunCommand(root, command, stdin, timeout)
	for _, dst := range output {
		_, _ = io.WriteString(dst, string(stdout))
		if len(stdout) > 0 && len(stderr) > 0 && !strings.HasSuffix(string(stdout), "\n") {
			_, _ = io.WriteString(dst, "\n")
		}
		_, _ = io.WriteString(dst, string(stderr))
	}
	if timedOut {
		return fail(fmt.Sprintf("checker timed out after %s", timeout))
	}
	if exceeded {
		return fail("checker stdout exceeded 1 MiB")
	}
	if err != nil {
		reason := fmt.Sprintf("checker failed: %v", err)
		if detail := strings.TrimSpace(string(stderr)); detail != "" {
			reason += ": " + detail
		}
		return fail(reason)
	}
	first := true
	attestations := map[string]string{}
	lines := strings.Split(string(stdout), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if first {
			first = false
			decision, reason, ok := strings.Cut(line, ": ")
			reason = strings.TrimSpace(reason)
			if !ok || (decision != "ALLOW" && decision != "BLOCK") || reason == "" {
				return fail("malformed checker first line: expected ALLOW: <reason> or BLOCK: <reason>")
			}
			verdict["accepted"] = decision == "ALLOW"
			verdict["checkerReason"] = reason
			continue
		}
		if !strings.HasPrefix(line, "ATTEST ") {
			continue
		}
		name, reason, ok := strings.Cut(strings.TrimPrefix(line, "ATTEST "), ":")
		name = strings.TrimSpace(name)
		reason = strings.TrimSpace(reason)
		if !ok || name == "" {
			continue
		}
		if reason == "" {
			var continuation []string
			for i+1 < len(lines) {
				next := strings.TrimSpace(lines[i+1])
				if next == "" || strings.HasPrefix(next, "ATTEST ") {
					break
				}
				continuation = append(continuation, next)
				i++
			}
			reason = strings.Join(continuation, " ")
		}
		if reason == "" {
			warnings, _ := verdict["checkerWarnings"].([]string)
			verdict["checkerWarnings"] = append(warnings, fmt.Sprintf("ATTEST %s had no reason; put it on the same line", name))
			continue
		}
		// vendorDiversity is a waiver, not a review lens, so it must never satisfy a declared review.
		if name != "vendorDiversity" {
			attestations[name] = reason
			verdict["attestations"] = attestations
		}
		switch name {
		case "adversarial", "safety", "tampering":
			verdict[name+"Reviewed"] = true
			verdict[name+"Reason"] = reason
		case "vendorDiversity":
			verdict["vendorDiversityWaived"] = true
			verdict["vendorDiversityReason"] = reason
		}
	}
	if first {
		return fail("checker produced empty output")
	}
	return verdict
}

// Resolve only a literal shell word; expansions must remain the shell's responsibility.
func checkerCommandPath(command string) string {
	var word strings.Builder
	var quote rune
	escaped := false
	for _, c := range strings.TrimLeft(command, " \t\n") {
		switch {
		case escaped:
			if quote == '"' && !strings.ContainsRune("$`\"\\\n", c) {
				word.WriteRune('\\')
			}
			if c != '\n' {
				word.WriteRune(c)
			}
			escaped = false
		case c == '\\' && quote != '\'':
			escaped = true
		case c == quote:
			quote = 0
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case quote == 0 && strings.ContainsRune(" \t\n;&|<>()", c):
			return word.String()
		case quote == 0 && (strings.ContainsRune("*?[~", c) || (c == '=' && !strings.Contains(word.String(), "/"))):
			return ""
		case quote != '\'' && strings.ContainsRune("$`", c):
			return ""
		default:
			word.WriteRune(c)
		}
	}
	return word.String()
}
