package donecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"mint/internal/execstate"
	"mint/internal/floor"
)

// A full review of a large diff by a high-effort model routinely takes several minutes.
const DefaultCheckerTimeout = 15 * time.Minute

const checkerOutputLimit = 1 << 20 // Bound checker output to 1 MiB.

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
	payload := struct {
		SchemaVersion int      `json:"schemaVersion"`
		Spec          string   `json:"spec"`
		ChangedFiles  []string `json:"changedFiles"`
		Patch         string   `json:"patch"`
		Gates         struct {
			OK                    bool     `json:"ok"`
			Mode                  string   `json:"mode"`
			Reverted              []string `json:"reverted"`
			CandidateTree         string   `json:"candidateTree,omitempty"`
			GradedTree            string   `json:"gradedTree,omitempty"`
			PreparedTree          string   `json:"preparedTree,omitempty"`
			PrepareChangedSources bool     `json:"prepareChangedSources,omitempty"`
		} `json:"gates"`
	}{SchemaVersion: 1, Spec: input.Spec, ChangedFiles: input.ChangedFiles, Patch: input.Patch}
	if payload.ChangedFiles == nil {
		payload.ChangedFiles = []string{}
	}
	payload.Gates.Reverted = []string{}
	if input.Gates != nil {
		payload.Gates.OK = input.Gates.OK
		payload.Gates.Mode = input.Gates.GateMode
		payload.Gates.Reverted = append(payload.Gates.Reverted, input.Gates.Reverted...)
		payload.Gates.CandidateTree = input.Gates.CandidateTree
		payload.Gates.GradedTree = input.Gates.GradedTree
		payload.Gates.PreparedTree = input.Gates.PreparedTree
		payload.Gates.PrepareChangedSources = input.Gates.PrepareChangedSources
	}
	stdin, err := json.Marshal(payload)
	if err != nil {
		return fail(fmt.Sprintf("checker input: %v", err))
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = root
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return err
	}
	// Bound inherited pipes if a descendant outlives the shell or escapes its process group.
	cmd.WaitDelay = time.Second
	stdout := checkerOutput{onLimit: cancel}
	var stderr checkerOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	for _, dst := range output {
		_, _ = io.WriteString(dst, stdout.buffer.String())
		if stdout.buffer.Len() > 0 && stderr.buffer.Len() > 0 && !strings.HasSuffix(stdout.buffer.String(), "\n") {
			_, _ = io.WriteString(dst, "\n")
		}
		_, _ = io.WriteString(dst, stderr.buffer.String())
	}
	if err != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if ctx.Err() == context.DeadlineExceeded {
		return fail(fmt.Sprintf("checker timed out after %s", timeout))
	}
	if stdout.exceeded {
		return fail("checker stdout exceeded 1 MiB")
	}
	if err != nil {
		reason := fmt.Sprintf("checker failed: %v", err)
		if detail := strings.TrimSpace(stderr.buffer.String()); detail != "" {
			reason += ": " + detail
		}
		return fail(reason)
	}
	first := true
	attestations := map[string]string{}
	lines := strings.Split(stdout.buffer.String(), "\n")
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

type checkerOutput struct {
	buffer   bytes.Buffer
	exceeded bool
	onLimit  func()
}

func (b *checkerOutput) Write(p []byte) (int, error) {
	n := len(p)
	remaining := checkerOutputLimit - b.buffer.Len()
	if n > remaining {
		if !b.exceeded && b.onLimit != nil {
			b.onLimit()
		}
		b.exceeded = true
		p = p[:remaining]
	}
	_, _ = b.buffer.Write(p)
	// Drain excess output while cancellation kills the checker; stderr only truncates.
	return n, nil
}
