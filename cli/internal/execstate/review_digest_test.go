package execstate

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestOlderReviewOmitsCommandDigest(t *testing.T) {
	var review Review
	if err := json.Unmarshal([]byte(`{"verdict":"passed","observed":true,"outputDigest":"sha256:old-output"}`), &review); err != nil {
		t.Fatal(err)
	}
	if review.CommandDigest != "" || review.OutputDigest != "sha256:old-output" {
		t.Fatalf("older review=%#v", review)
	}
	data, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(`"commandDigest"`)) {
		t.Fatalf("older review acquired command evidence: %s", data)
	}
}
