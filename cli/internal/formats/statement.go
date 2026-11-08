package formats

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

// Patterns mirror formats/schemas/receipt-v0.schema.json.
var (
	closureHex     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	gitObjectID    = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	repoUUID       = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	keyFingerprint = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)
)

// ValidateStatement checks decoded receipt evidence, without verifying signatures or recomputing digests.
func ValidateStatement(data []byte) []Problem {
	stringValue := text("r1", "", nil)
	const floorNames = "completion independence safety antiGaming scope termination consequentialAction"
	floorFields := map[string]check{}
	for _, name := range strings.Fields(floorNames) {
		floorFields[name] = choice("r3", "pass", "fail", "notApplicable")
	}
	subject := array("r2", 1, object("name digest", map[string]check{
		"name":   choice("r2", "closure"),
		"digest": object("sha256", map[string]check{"sha256": pattern(closureHex)}),
	}))
	predicate := object("receiptId repo base unit attempt candidateTree gradedTree requirements contract gates reviews maker checker policy floor vendorDiverse verdict issuedAt", map[string]check{
		"receiptId": pattern(digest), "repo": pattern(repoUUID), "base": pattern(gitObjectID),
		"unit": object("id manifestDigest", map[string]check{"id": pattern(id), "manifestDigest": pattern(digest)}),
		"attempt": object("id baselineDigest outcome", map[string]check{
			"id": pattern(slug), "baselineDigest": pattern(digest),
			"outcome": choice("r3", "done-verified", "budget-exhausted", "stuck-escalated", "external-stop"),
		}),
		"candidateTree": pattern(gitObjectID), "gradedTree": pattern(gitObjectID),
		"prepare": object("commandDigest allowedByContract", map[string]check{
			"commandDigest": pattern(digest), "allowedByContract": boolean,
		}),
		"requirements": array("r1", 0, object("id fingerprint", map[string]check{
			"id": pattern(qualified), "fingerprint": pattern(digest),
		})),
		"contract": pattern(digest),
		"gates": array("r1", 0, object("name commandDigest toolchainDigest envDigest inputsDigest result durationMs", map[string]check{
			"name": pattern(slug), "commandDigest": pattern(digest), "toolchainDigest": pattern(digest),
			"envDigest": pattern(digest), "inputsDigest": pattern(digest),
			"result": choice("r3", "pass", "fail", "inconclusive"), "durationMs": nonnegative(true),
		})),
		"reviews": array("r1", 0, object("lens result reviewer closureDigest", map[string]check{
			"lens": pattern(slug), "result": choice("r3", "pass", "fail"), "closureDigest": pattern(digest),
			"reviewer": object("executor vendor model executionRef", map[string]check{
				"executor": stringValue, "vendor": stringValue, "model": stringValue, "executionRef": stringValue,
			}),
		})),
		"maker": object("executor vendor model locality executionRef", map[string]check{
			"executor": stringValue, "vendor": stringValue, "model": stringValue, "executionRef": stringValue,
			"locality": choice("r3", "local", "remote"),
		}),
		"checker": object("keyFingerprint executor vendor model", map[string]check{
			"keyFingerprint": pattern(keyFingerprint), "executor": stringValue, "vendor": stringValue, "model": stringValue,
		}),
		"policy": pattern(digest), "floor": object(floorNames, floorFields), "vendorDiverse": boolean,
		"verdict": choice("r3", "PASSED", "FAILED"), "issuedAt": dateTime("r3"),
		"signals": object("humanMinutes gateBounces gateCacheHits interpreterDisagreements", map[string]check{
			"humanMinutes": func(out *[]Problem, value any, path string) {
				if value != nil {
					nonnegative(false)(out, value, path)
				}
			},
			"gateBounces": nonnegative(true), "gateCacheHits": nonnegative(true), "interpreterDisagreements": nonnegative(true),
		}),
	})
	return validate(data, object("_type subject predicateType predicate", map[string]check{
		"_type":         choice("r1", "https://in-toto.io/Statement/v1"),
		"predicateType": choice("r1", "https://github.com/3li7alaki/mint/receipt/v0"),
		"subject": func(out *[]Problem, value any, path string) {
			subject(out, value, path)
			if a, ok := value.([]any); ok && len(a) > 1 {
				problem(out, "r2", path, "must contain exactly one subject")
			}
		},
		"predicate": func(out *[]Problem, value any, path string) {
			predicate(out, value, path)
			m, ok := value.(map[string]any)
			if !ok || m["verdict"] != "PASSED" {
				return
			}
			if attempt, ok := m["attempt"].(map[string]any); ok {
				if outcome, present := attempt["outcome"]; present && outcome != "done-verified" {
					problem(out, "r4", path+"/attempt/outcome", "PASSED requires done-verified")
				}
			}
			for _, field := range []struct{ name, rule string }{{"gates", "r5"}, {"reviews", "r6"}} {
				items, _ := m[field.name].([]any)
				for i, item := range items {
					if evidence, ok := item.(map[string]any); ok {
						if result, present := evidence["result"]; present && result != "pass" {
							problem(out, field.rule, fmt.Sprintf("%s/%s/%d/result", path, field.name, i), "PASSED requires pass")
						}
					}
				}
			}
			floor, _ := m["floor"].(map[string]any)
			for _, name := range strings.Fields(floorNames) {
				if floor[name] == "fail" {
					problem(out, "r7", path+"/floor/"+name, "PASSED forbids fail")
				}
			}
		},
	}))
}

func boolean(out *[]Problem, value any, path string) {
	if _, ok := value.(bool); !ok {
		problem(out, "r1", path, "must be a boolean")
	}
}

func nonnegative(integer bool) check {
	return func(out *[]Problem, value any, path string) {
		n, ok := value.(json.Number)
		if !ok {
			problem(out, "r1", path, "must be a number")
			return
		}
		if len(n) > MaxNumberLen {
			problem(out, "r3", path, "number literal is too long")
			return
		}
		mantissa, exponent, _ := strings.Cut(strings.ToLower(string(n)), "e")
		whole, fraction, _ := strings.Cut(strings.TrimPrefix(mantissa, "-"), ".")
		digits := strings.TrimLeft(whole+fraction, "0")
		if digits == "" { // Signed zero is non-negative, regardless of exponent.
			return
		}
		if strings.HasPrefix(mantissa, "-") {
			problem(out, "r3", path, "must be non-negative")
		} else if integer {
			if exponent == "" {
				exponent = "0"
			}
			// Match number's decimal-scale check without expanding untrusted exponents.
			scale, _ := new(big.Int).SetString(exponent, 10)
			scale.Add(scale, big.NewInt(int64(len(digits)-len(strings.TrimRight(digits, "0"))-len(fraction))))
			if scale.Sign() < 0 {
				problem(out, "r3", path, "must be an integer")
			}
		}
	}
}
