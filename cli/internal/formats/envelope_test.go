package formats

import (
	"bytes"
	"strings"
	"testing"
)

func TestEnvelopeBase64(t *testing.T) {
	base := fixture(t, "dsse-envelope-v0")
	for _, field := range []struct{ path, rule string }{
		{"/payload", "r3"}, {"/signatures/0/sig", "r5"},
	} {
		for _, tc := range []struct {
			name, value string
			valid       bool
		}{
			{"empty", "", false},
			{"one-byte", "Zg==", true},
			{"two-bytes", "Zm8=", true},
			{"three-bytes", "Zm9v", true},
			{"standard-alphabet", "+/8=", true},
			{"nonzero-four-padding-bits", "Zh==", false},
			{"nonzero-two-padding-bits", "Zm9=", false},
			{"missing-padding", "Zg", false},
			{"short-padding", "Zg=", false},
			{"extra-padding", "Zg===", false},
			{"url-alphabet", "-_8=", false},
			{"space", "Z g==", false},
			{"tab", "Zg==\t", false},
			{"newline", "Zg==\n", false},
			{"carriage-return", "Zg==\r", false},
			{"embedded-line-break", "Z\r\ng==", false},
			{"trailing-data", "Zg==Zg==", false},
		} {
			t.Run(field.path+"/"+tc.name, func(t *testing.T) {
				data := change(t, base, field.path, tc.value, false)
				problems := ValidateEnvelope(data)
				if tc.valid {
					if len(problems) != 0 {
						t.Fatalf("valid envelope: %+v", problems)
					}
				} else {
					wantProblem(t, problems, field.rule, field.path)
				}
			})
		}
	}
}

func TestEnvelopeFields(t *testing.T) {
	base := fixture(t, "dsse-envelope-v0")
	for _, tc := range []struct {
		name, path, rule string
		value            any
		remove           bool
	}{
		{"missing-sig", "/signatures/0/sig", "r4", nil, true},
		{"missing-keyid", "/signatures/0/keyid", "", nil, true},
		{"empty-keyid", "/signatures/0/keyid", "", "", false},
		{"number-keyid", "/signatures/0/keyid", "r5", 1, false},
		{"null-keyid", "/signatures/0/keyid", "r5", nil, false},
		{"null-payload", "/payload", "r1", nil, false},
		{"number-payload-type", "/payloadType", "r1", 1, false},
		{"null-signatures", "/signatures", "r1", nil, false},
		{"null-signature", "/signatures", "r1", []any{nil}, false},
		{"number-sig", "/signatures/0/sig", "r1", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems := ValidateEnvelope(change(t, base, tc.path, tc.value, tc.remove))
			if tc.rule == "" {
				if len(problems) != 0 {
					t.Fatalf("valid envelope: %+v", problems)
				}
				return
			}
			path := tc.path
			if tc.name == "null-signature" {
				path += "/0"
			}
			wantProblem(t, problems, tc.rule, path)
		})
	}
}

func TestReceiptID(t *testing.T) {
	got, err := ReceiptID(
		"123e4567-e89b-42d3-a456-426614174000", "maker-1",
		strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64), "sha256:"+strings.Repeat("c", 64),
	)
	if err != nil {
		t.Fatal(err)
	}
	const want = "sha256:ddae98d1e44ed9bf55089b9cd8f573c5433b56356e6c37bb8c678716915ed7e3"
	if got != want {
		t.Fatalf("ReceiptID worked example: got %q, want %q", got, want)
	}
}

func TestReceiptIDRejectsAmbiguousInputs(t *testing.T) {
	for i, name := range []string{"repo", "attempt", "closure", "contract", "policy"} {
		for _, value := range []string{"", "\n", "prefix\nsuffix"} {
			t.Run(name+"/"+value, func(t *testing.T) {
				inputs := []string{"repo", "attempt", "closure", "contract", "policy"}
				inputs[i] = value
				got, err := ReceiptID(inputs[0], inputs[1], inputs[2], inputs[3], inputs[4])
				if err == nil || got != "" {
					t.Fatalf("ReceiptID accepted ambiguous %s: got %q, error %v", name, got, err)
				}
			})
		}
	}
}

func TestPAE(t *testing.T) {
	for _, tc := range []struct {
		name, payloadType string
		payload, want     []byte
	}{
		{"documented-vector", "http://example.com/HelloWorld", []byte("hello world"), []byte("DSSEv1 29 http://example.com/HelloWorld 11 hello world")},
		{"empty", "", nil, []byte("DSSEv1 0  0 ")},
		{"utf8-and-binary", "\u00e9", []byte{0, 0xff, '\n'}, []byte("DSSEv1 2 \u00e9 3 \x00\xff\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := PAE(tc.payloadType, tc.payload); !bytes.Equal(got, tc.want) {
				t.Fatalf("PAE: got %q, want %q", got, tc.want)
			}
		})
	}
}
