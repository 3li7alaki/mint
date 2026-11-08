package formats

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxDocumentBytes bounds parse cost: receipts carry digests and short strings;
// a large receipt is under 64 KiB, so 1 MiB is generous.
const MaxDocumentBytes = 1 << 20

// MaxNumberLen bounds numeric conversion, including untrusted exponents.
const MaxNumberLen = 32

// Problem names a numbered validation rule and the offending JSON pointer.
type Problem struct {
	Rule string
	Path string
	Msg  string
}

// Patterns mirror formats/schemas/unit-manifest-v0.schema.json ($defs and requirement.id).
// The id pattern also mirrors formats/schemas/claim-v0.schema.json (subject).
var (
	slug      = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	id        = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*(/[a-z0-9]+(-[a-z0-9]+)*)*$`)
	qualified = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*(/[a-z0-9]+(-[a-z0-9]+)*)+$`)
	digest    = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// time.Parse alone accepts comma fractions, single-digit hours, and invalid zone offsets.
var dateTimeShape = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt][0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?([Zz]|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

type check func(*[]Problem, any, string)

func problem(out *[]Problem, rule, path, msg string) {
	*out = append(*out, Problem{Rule: rule, Path: path, Msg: msg})
}

// ValidateManifest validates the wire contract, including gate-name uniqueness.
func ValidateManifest(data []byte) []Problem {
	fit := object("kind criterion", map[string]check{
		"kind": choice("r4", "test", "property", "judged"), "criterion": nonempty("r3"),
		"reference": object("path digest", map[string]check{"path": text("r1", "", nil), "digest": pattern(digest)}),
	})
	fitCheck := func(out *[]Problem, value any, path string) {
		fit(out, value, path)
		if m, ok := value.(map[string]any); ok {
			_, present := m["reference"]
			if (m["kind"] == "judged") != present {
				problem(out, "r5", path+"/reference", "reference is required only for judged fitness")
			}
		}
	}
	root := object("schemaVersion kind id goal acceptance scope gates tier contractVersion", map[string]check{
		"schemaVersion": constant("r6", 0), "kind": choice("r8", "mint.unit-manifest"),
		"contractVersion": constant("r7", 0), "id": pattern(id), "goal": nonempty("r3"),
		"acceptance": array("r3", 1, object("id ears fit", map[string]check{
			"id": pattern(slug), "ears": nonempty("r3"), "fit": fitCheck,
		})),
		"requirements": array("r3", 0, object("id fingerprint", map[string]check{"id": pattern(qualified), "fingerprint": pattern(digest)})),
		"scope":        array("r3", 1, nonempty("r3")), "closure": array("r3", 0, nonempty("r3")),
		"protected": array("r3", 0, nonempty("r3")), "prepare": text("r1", "", nil),
		"reviews": array("r3", 0, pattern(slug)), "tier": choice("r4", "chore", "normal", "consequential"),
		"gates": array("r3", 0, object("name command", map[string]check{"name": pattern(slug), "command": nonempty("r3")})),
	})
	return validate(data, func(out *[]Problem, value any, path string) {
		root(out, value, path)
		m, _ := value.(map[string]any)
		gates, _ := m["gates"].([]any)
		seen := map[string]bool{}
		for i, gate := range gates {
			g, _ := gate.(map[string]any)
			if name, ok := g["name"].(string); ok {
				if seen[name] {
					problem(out, "r9", fmt.Sprintf("/gates/%d/name", i), "gate name must be unique")
				}
				seen[name] = true
			}
		}
	})
}

// ValidateClaim validates the wire contract without evaluating expiry or fencing state.
func ValidateClaim(data []byte) []Problem {
	return validate(data, object("schemaVersion kind id subject holder scope issuedAt expiresAt fencingToken", map[string]check{
		"schemaVersion": constant("r2", 0), "kind": choice("r2", "claim"), "id": nonempty("r3"),
		"subject": text("r3", "must be a slug or qualified id", id.MatchString),
		"holder":  object("driver agent host", map[string]check{"driver": nonempty("r3"), "agent": nonempty("r3"), "host": nonempty("r3")}),
		"scope":   array("r4", 1, nonempty("r3")), "issuedAt": dateTime("r4"), "expiresAt": dateTime("r4"),
		"fencingToken": number("r5"),
	}))
}

func dateTime(rule string) check {
	return text(rule, "must be an RFC 3339 time", func(s string) bool {
		_, err := time.Parse(time.RFC3339, strings.ToUpper(s))
		return err == nil && dateTimeShape.MatchString(s)
	})
}

func text(rule, msg string, valid func(string) bool) check {
	return func(out *[]Problem, value any, path string) {
		if s, ok := value.(string); !ok {
			problem(out, "r1", path, "must be a string")
		} else if valid != nil && !valid(s) {
			problem(out, rule, path, msg)
		}
	}
}

func nonempty(rule string) check {
	return text(rule, "must not be empty", func(s string) bool { return s != "" })
}

func pattern(re *regexp.Regexp) check { return text("r2", "must match "+re.String(), re.MatchString) }

func choice(rule string, choices ...string) check {
	return text(rule, "must be one of: "+strings.Join(choices, ", "), func(s string) bool { return slices.Contains(choices, s) })
}

// numberLiteral returns the JSON number at value, or records why it cannot be checked.
func numberLiteral(out *[]Problem, rule string, value any, path string) (json.Number, bool) {
	n, ok := value.(json.Number)
	if !ok {
		problem(out, "r1", path, "must be a number")
		return "", false
	}
	if len(n) > MaxNumberLen {
		problem(out, rule, path, "number literal is too long")
		return "", false
	}
	return n, true
}

// decimal splits a number into its digits (empty only for zero, and keeping a leading minus sign),
// its significand, and its scale as a power of ten. Compare scales without float rounding or
// expanding untrusted exponents: the exponent stays a big.Int.
func decimal(n json.Number) (digits, significand string, scale *big.Int) {
	mantissa, exponent, _ := strings.Cut(strings.ToLower(string(n)), "e")
	if exponent == "" {
		exponent = "0"
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits = strings.TrimLeft(whole+fraction, "0")
	significand = strings.TrimRight(digits, "0")
	scale, _ = new(big.Int).SetString(exponent, 10)
	scale.Add(scale, big.NewInt(int64(len(digits)-len(significand)-len(fraction))))
	return digits, significand, scale
}

// constant accepts exactly the integer want, 0 for v0 and 1 from the v1 cut, in any JSON spelling
// such as 1.0 or 10e-1. Zero has no significant digits, so it matches on empty digits alone.
func constant(rule string, want int) check {
	return func(out *[]Problem, value any, path string) {
		n, ok := numberLiteral(out, rule, value, path)
		if !ok {
			return
		}
		digits, significand, scale := decimal(n)
		var matches bool
		if want == 0 {
			matches = digits == ""
		} else {
			matches = significand == "1" && scale.Sign() == 0
		}
		if !matches {
			problem(out, rule, path, fmt.Sprintf("must equal %d", want))
		}
	}
}

// number accepts a fencing token: an integer from 1 to 1<<53 - 1, in any JSON spelling.
func number(rule string) check {
	return func(out *[]Problem, value any, path string) {
		n, ok := numberLiteral(out, rule, value, path)
		if !ok {
			return
		}
		digits, significand, scale := decimal(n)
		if digits == "" || strings.HasPrefix(digits, "-") || scale.Sign() < 0 {
			problem(out, rule, path, "must be an integer greater than or equal to 1")
			return
		}
		// Fencing tokens must be exactly representable by every JSON consumer.
		const max = "9007199254740991" // 1<<53 - 1
		padding := len(max) - len(significand)
		cmp := scale.Cmp(big.NewInt(int64(padding)))
		if cmp > 0 || (cmp == 0 && significand+strings.Repeat("0", padding) > max) {
			problem(out, rule, path, "must not exceed "+max)
		}
	}
}

func array(rule string, min int, item check) check {
	return func(out *[]Problem, value any, path string) {
		a, ok := value.([]any)
		if !ok {
			problem(out, "r1", path, "must be an array")
			return
		}
		if len(a) < min {
			problem(out, rule, path, "must contain at least one item")
		}
		for i, value := range a {
			item(out, value, path+"/"+strconv.Itoa(i))
		}
	}
}

func object(required string, fields map[string]check) check {
	return func(out *[]Problem, value any, path string) {
		m, ok := value.(map[string]any)
		if !ok {
			problem(out, "r1", path, "must be an object")
			return
		}
		for _, name := range strings.Fields(required) {
			if _, present := m[name]; !present {
				problem(out, "r1", path+"/"+name, "required field is missing")
			}
		}
		keys := make([]string, 0, len(m))
		for name := range m {
			keys = append(keys, name)
		}
		slices.Sort(keys)
		for _, name := range keys {
			at := pointer(path, name)
			if field, exists := fields[name]; exists {
				field(out, m[name], at)
			} else {
				problem(out, "r1", at, "unknown field")
			}
		}
	}
}

func pointer(path, name string) string {
	return path + "/" + strings.ReplaceAll(strings.ReplaceAll(name, "~", "~0"), "/", "~1")
}

func validate(data []byte, root check) []Problem {
	if len(data) > MaxDocumentBytes {
		return []Problem{{Rule: "r1", Msg: "document exceeds MaxDocumentBytes"}}
	}
	if !utf8.Valid(data) {
		return []Problem{{Rule: "r1", Msg: "document must be valid UTF-8"}}
	}
	// Valid rejects trailing values and bounds nesting before recursive token decoding.
	if !json.Valid(data) {
		return []Problem{{Rule: "r1", Msg: "invalid JSON document"}}
	}
	var out []Problem
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	value, err := decode(d, &out, "")
	if err != nil {
		problem(&out, "r1", "", err.Error())
	} else {
		root(&out, value, "")
	}
	return out
}

func decode(d *json.Decoder, out *[]Problem, path string) (any, error) {
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		m := map[string]any{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			name := key.(string)
			at := pointer(path, name)
			if _, exists := m[name]; exists {
				problem(out, "r1", at, "duplicate field")
			}
			m[name], err = decode(d, out, at)
			if err != nil {
				return nil, err
			}
		}
		_, err = d.Token()
		return m, err
	case json.Delim('['):
		a := []any{}
		for d.More() {
			value, err := decode(d, out, path+"/"+strconv.Itoa(len(a)))
			if err != nil {
				return nil, err
			}
			a = append(a, value)
		}
		_, err = d.Token()
		return a, err
	default:
		return token, nil
	}
}
