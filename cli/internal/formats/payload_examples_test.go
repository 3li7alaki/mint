package formats

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	receiptDoc = "../../../formats/receipt-v0.md"
	// undecodablePayload is the one envelope fixture whose payload must not be base64.
	undecodablePayload = "dsse-envelope-v0--r3-payload-base64.json"
)

// TestPayloadExamples decodes every DSSE payload in the envelope fixtures and in the receipt doc's
// full envelope example, then validates each decoded Statement. Decoding first means JSON escapes
// such as receipt\/v1 cannot hide a stale value, which a text search over base64 cannot see.
func TestPayloadExamples(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(fixtureRoot, "*", "dsse-envelope-v0--*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no dsse-envelope-v0 fixtures found")
	}

	doc, err := os.ReadFile(receiptDoc)
	if err != nil {
		t.Fatal(err)
	}
	examples := map[string][]byte{"receipt-v0.md full envelope example": fullEnvelopeExample(t, string(doc))}

	opened := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		opened++
		examples[filepath.Base(path)] = data
	}
	if opened != len(paths) {
		t.Fatalf("opened %d of %d dsse-envelope-v0 fixtures", opened, len(paths))
	}

	fixturesChecked, docChecked := 0, 0
	for name, envelope := range examples {
		var env struct {
			Payload *string `json:"payload"`
		}
		if err := json.Unmarshal(envelope, &env); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if env.Payload == nil {
			continue // a fixture without a payload field, such as r1-missing-payload, has nothing to decode
		}
		decoded, err := base64.StdEncoding.DecodeString(*env.Payload)
		if name == undecodablePayload {
			if err == nil {
				t.Errorf("%s: payload decoded, want a base64 failure", name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: payload is not standard base64: %v", name, err)
			continue
		}
		if problems := ValidateStatement(decoded); len(problems) != 0 {
			t.Errorf("%s: decoded payload is not a valid Statement: %+v", name, problems)
			continue
		}
		if err := checkReceiptID(decoded); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if strings.HasPrefix(name, "receipt-v0.md") {
			docChecked++
		} else {
			fixturesChecked++
		}
	}
	if fixturesChecked == 0 {
		t.Fatal("no fixture payload was checked")
	}
	if docChecked == 0 {
		t.Fatal("no doc payload was checked")
	}
}

// checkReceiptID recomputes predicate.receiptId from the Statement's own fields, because
// ValidateStatement only checks that the id is a digest and would accept a stale value.
func checkReceiptID(statement []byte) error {
	var s struct {
		Subject []struct {
			Digest struct {
				SHA256 string `json:"sha256"`
			} `json:"digest"`
		} `json:"subject"`
		Predicate struct {
			ReceiptID string `json:"receiptId"`
			Repo      string `json:"repo"`
			Attempt   struct {
				ID string `json:"id"`
			} `json:"attempt"`
			Contract string `json:"contract"`
			Policy   string `json:"policy"`
		} `json:"predicate"`
	}
	if err := json.Unmarshal(statement, &s); err != nil {
		return err
	}
	want, err := ReceiptID(s.Predicate.Repo, s.Predicate.Attempt.ID, s.Subject[0].Digest.SHA256, s.Predicate.Contract, s.Predicate.Policy)
	if err != nil {
		return err
	}
	if s.Predicate.ReceiptID != want {
		return fmt.Errorf("receiptId %s does not match the recomputed %s", s.Predicate.ReceiptID, want)
	}
	return nil
}

// fullEnvelopeExample returns the fenced json block under "## Full envelope example". It fails the
// test if the heading or a closed block is missing, so a renamed section cannot skip the check.
func fullEnvelopeExample(t *testing.T, doc string) []byte {
	t.Helper()
	lines := strings.Split(doc, "\n")
	start := -1
	for i, line := range lines {
		if line == "## Full envelope example" {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatal("receipt-v0.md has no ## Full envelope example heading")
	}
	var block []string
	inBlock := false
	for _, line := range lines[start+1:] {
		if !inBlock && strings.HasPrefix(line, "## ") {
			break
		}
		if !inBlock {
			inBlock = line == "```json"
			continue
		}
		if line == "```" {
			return []byte(strings.Join(block, "\n"))
		}
		block = append(block, line)
	}
	t.Fatal("no closed json block under ## Full envelope example")
	return nil
}
