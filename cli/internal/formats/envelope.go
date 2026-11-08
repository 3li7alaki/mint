package formats

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
)

// ValidateEnvelope checks DSSE transport without inspecting the payload or verifying signatures.
func ValidateEnvelope(data []byte) []Problem {
	encoded := func(rule string) check {
		return text(rule, "must be non-empty standard base64 with padding and no whitespace", func(s string) bool {
			// Strict still ignores CR and LF, which the wire contract forbids.
			if s == "" || strings.ContainsAny(s, "\r\n") {
				return false
			}
			_, err := base64.StdEncoding.Strict().DecodeString(s)
			return err == nil
		})
	}
	signature := object("", map[string]check{
		"sig": encoded("r5"),
		"keyid": func(out *[]Problem, value any, path string) {
			if _, ok := value.(string); !ok {
				problem(out, "r5", path, "must be a string")
			}
		},
	})
	return validate(data, object("payloadType payload signatures", map[string]check{
		"payloadType": choice("r2", "application/vnd.in-toto+json"), "payload": encoded("r3"),
		"signatures": array("r4", 1, func(out *[]Problem, value any, path string) {
			signature(out, value, path)
			if m, ok := value.(map[string]any); ok {
				if _, present := m["sig"]; !present {
					problem(out, "r4", path+"/sig", "required field is missing")
				}
			}
		}),
	}))
}

// ReceiptID hashes the documented UTF-8 components without a trailing newline.
// closureSHA256Hex is bare hex; contract and policy retain their sha256: prefixes.
// Empty components and line feeds are rejected to keep the encoding unambiguous.
func ReceiptID(repo, attemptID, closureSHA256Hex, contract, policy string) (string, error) {
	components := []string{"mint-receipt-id-v0", repo, attemptID, closureSHA256Hex, contract, policy}
	for i, component := range components[1:] {
		if component == "" || strings.Contains(component, "\n") {
			return "", fmt.Errorf("receipt id input %d must be non-empty and contain no line feed", i+1)
		}
	}
	data := strings.Join(components, "\n")
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(data))), nil
}

// PAE constructs DSSE pre-authentication encoding using byte lengths and the exact payload bytes.
func PAE(payloadType string, payload []byte) []byte {
	return append([]byte(fmt.Sprintf("DSSEv1 %d %s %d ", len(payloadType), payloadType, len(payload))), payload...)
}
