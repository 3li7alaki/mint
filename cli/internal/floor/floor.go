package floor

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"mint/internal/docclassify"
	"mint/internal/execstate"
	"mint/internal/scopematch"
	"mint/internal/specschema"
)

var TerminalStates = []string{
	"done-verified",
	"budget-exhausted",
	"stuck-escalated",
	"external-stop",
}

type Input struct {
	Spec              string
	SpecDigest        string
	ChangedFiles      []string
	Patch             string
	Gates             *GateResult
	Verdict           map[string]any
	CheckerRan        bool
	MakerExecutor     string
	MakerVendor       string
	MakerModel        string
	MakerLocality     string
	MakerExecutionRef string
	BaseCommit        string
	Target            string
	TerminalState     string
	RequiredReviews   []string
	Reviews           map[string]execstate.Review
	SourceDigest      string
	// SetAside holds changed files that are outside this spec's scope but inside the
	// can-modify of another attempt open in the same worktree during this one. They are
	// already gone from ChangedFiles and Patch; clause 5 names them.
	SetAside []string
}

type GateResult struct {
	OK                    bool
	GateMode              string   `json:"gateMode,omitempty"`
	Reverted              []string `json:"reverted,omitempty"`
	CandidateTree         string   `json:"candidateTree,omitempty"`
	GradedTree            string   `json:"gradedTree,omitempty"`
	PreparedTree          string   `json:"preparedTree,omitempty"`
	PrepareChangedSources bool     `json:"prepareChangedSources,omitempty"`
	Inconclusive          []string `json:"inconclusive,omitempty"`
	Failed                []string `json:"failed,omitempty"`
}

type ClauseResult struct {
	Clause int     `json:"clause"`
	Name   string  `json:"name"`
	Pass   bool    `json:"pass"`
	Reason *string `json:"reason"`
}

type Result struct {
	Pass    bool           `json:"pass"`
	Clauses []ClauseResult `json:"clauses"`
	Failed  []int          `json:"failed"`
}

type clause struct {
	n    int
	name string
	run  func(Input) clauseVerdict
}

type clauseVerdict struct {
	pass   bool
	reason string
}

var clauses = []clause{
	{1, "verifiable-completion", clauseVerifiableCompletion},
	{2, "maker-not-checker", clauseMakerChecker},
	{3, "safety-carve-out", clauseSafetyCarveOut},
	{4, "anti-gaming", clauseAntiGaming},
	{5, "scope-respected", clauseScope},
	{6, "bounded-terminating", clauseTerminating},
	{7, "floor-gated-action", clauseFloorGated},
}

func Enforce(input Input) Result {
	results := make([]ClauseResult, 0, len(clauses))
	var failed []int
	for _, c := range clauses {
		v := safeRun(c.run, input)
		// A pass keeps its reason when it has one: what a clause let through on a condition
		// (set-aside sibling files, acknowledged tampering) belongs in the receipt too.
		var reason *string
		if !v.pass || v.reason != "" {
			reason = &v.reason
		}
		if !v.pass {
			failed = append(failed, c.n)
		}
		results = append(results, ClauseResult{
			Clause: c.n,
			Name:   c.name,
			Pass:   v.pass,
			Reason: reason,
		})
	}
	return Result{Pass: len(failed) == 0, Clauses: results, Failed: failed}
}

func IsSafetyTier(input Input) bool {
	hit, _ := safetyTier(input)
	return hit
}

// safetyTier reports whether the diff is safety tier, and whether the spec
// declared it by hand. A declared tier is absolute. An inferred one is a
// classifier guess, so it can be waived by an attesting checker.
func safetyTier(input Input) (hit bool, declared bool) {
	if declaredSafetyRE.MatchString(input.Spec) {
		return true, true
	}
	if len(input.ChangedFiles) > 0 && docclassify.IsDocsOnly(input.ChangedFiles) {
		return false, false
	}
	for _, file := range input.ChangedFiles {
		for _, segment := range strings.Split(strings.ToLower(file), "/") {
			for _, pattern := range safetyPathPatterns {
				if strings.Contains(segment, pattern) {
					return true, false
				}
			}
		}
	}
	// Scan code lines only. Scanning the raw patch made every commit that wrote
	// the word "where" or "Co-Authored-By" in prose a safety-tier diff.
	seen := 0
	for _, line := range walkPatch(input.Patch) {
		if line.Sign != "+" && line.Sign != "-" {
			continue
		}
		seen++
		file := line.File
		if file == "" {
			file = line.PreFile
		}
		if file == "" || docclassify.IsDocPath(file) || isLogicScanSkip(file) || isCommentLine(line.Content) {
			continue
		}
		if safetyCodeLine(file, line.Content) {
			return true, false
		}
	}
	// A patch this parser cannot walk must not fall out of the tier by accident.
	// Scan it raw: over-classifying is the safe direction for a safety gate.
	if seen == 0 && strings.TrimSpace(input.Patch) != "" {
		for _, line := range strings.Split(input.Patch, "\n") {
			if safetyCodeLine("", line) {
				return true, false
			}
		}
	}
	return false, false
}

func safetyCodeLine(file, content string) bool {
	lower := strings.ToLower(content)
	// A term inside a string literal is usage text, a test fixture or an error
	// message, not the code doing the security work. Import paths are the one
	// string that still counts.
	//
	// This holds only where a quote marks a string literal. In a config or data
	// file every key is quoted, so suppressing there would let "authentication":
	// false walk straight out of the safety tier. Same for a line whose file the
	// patch parser could not name.
	inString := stringMap(content, true)
	literalQuotes := file != "" && !isDataFile(file)
	imported := isImportOnlyLine(strings.TrimSpace(content)) || goImportLineRE.MatchString(content)
	quoted := func(at int) bool {
		return literalQuotes && !imported && at < len(inString) && inString[at]
	}
	for _, phrase := range safetyPhrases {
		for at := 0; ; {
			next := strings.Index(lower[at:], phrase)
			if next < 0 {
				break
			}
			if !quoted(at + next) {
				return true
			}
			at += next + len(phrase)
		}
	}
	for _, marker := range safetySinkMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	if sqlStatementRE.MatchString(content) {
		return true
	}
	for _, seg := range identifierSegments(content) {
		if safetyTerms[seg.Text] && !quoted(seg.At) {
			return true
		}
	}
	return false
}

// identifierSegments splits a line on non-alphanumerics and camelCase humps,
// lowercasing each piece and keeping its byte offset, so "isAuthenticated(req.body)"
// yields is, authenticated, req, body. Matching whole segments is what separates
// authToken from author.
func identifierSegments(content string) []segment {
	var out []segment
	var cur strings.Builder
	start := 0
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, segment{Text: strings.ToLower(cur.String()), At: start})
			cur.Reset()
		}
	}
	isLower := func(b byte) bool { return b >= 'a' && b <= 'z' }
	isUpper := func(b byte) bool { return b >= 'A' && b <= 'Z' }
	isDigit := func(b byte) bool { return b >= '0' && b <= '9' }
	for i := 0; i < len(content); i++ {
		b := content[i]
		switch {
		case isLower(b), isDigit(b):
			if cur.Len() == 0 {
				start = i
			}
			cur.WriteByte(b)
		case isUpper(b):
			// Split both humps: authToken, and the acronym edge in HTTPToken.
			if i > 0 && (isLower(content[i-1]) || isDigit(content[i-1])) {
				flush()
			} else if i > 0 && isUpper(content[i-1]) && i+1 < len(content) && isLower(content[i+1]) {
				flush()
			}
			if cur.Len() == 0 {
				start = i
			}
			cur.WriteByte(b)
		default:
			flush()
		}
	}
	flush()
	return out
}

type segment struct {
	Text string
	At   int
}

func clauseVerifiableCompletion(input Input) clauseVerdict {
	if input.Gates == nil || !input.Gates.OK {
		if input.Gates != nil && len(input.Gates.Inconclusive) > 0 {
			// A real red goes first, so the environment hint never hides it.
			if len(input.Gates.Failed) > 0 {
				return fail("gates failed: " + strings.Join(input.Gates.Failed, "; ") + ". Also inconclusive, they could not run: " + strings.Join(input.Gates.Inconclusive, "; "))
			}
			return fail("gates inconclusive, they could not run: " + strings.Join(input.Gates.Inconclusive, "; ") + ". This is not a pass: fix the environment (often <prepare>) and rerun")
		}
		return fail("gates did not run green (gates.ok !== true)")
	}
	if input.Verdict == nil {
		return fail("no independent acceptance verdict attached")
	}
	if accepted, _ := input.Verdict["accepted"].(bool); !accepted {
		return fail("attached verdict did not accept (verdict.accepted !== true)")
	}
	if isLogicTier(input) && !hasSubstantiveAttestation(input.Verdict, "adversarialReviewed", "adversarialReason") {
		return fail("this is a logic/trust diff (control-flow/arithmetic/parsing, or safety-tier), a code-read acceptance verdict is not enough; it needs an attested INDEPENDENT adversarial check that someone tried to BREAK the behavior; attach an adversarial review to the verdict (adversarialReviewed: true + a substantive adversarialReason) and re-attach")
	}
	if reason := missingDeclaredReviews(input); reason != "" {
		return fail(reason)
	}
	return pass()
}

func clauseMakerChecker(input Input) clauseVerdict {
	checker, ok := verdictProvenance(input.Verdict)
	if !ok {
		return fail("acceptance verdict lacks complete checker provenance")
	}
	maker, err := execstate.ValidateProvenance(execstate.Provenance{
		Executor: input.MakerExecutor, Vendor: input.MakerVendor, Model: input.MakerModel,
		Locality: input.MakerLocality, ExecutionRef: input.MakerExecutionRef,
	})
	if err != nil {
		return fail("maker provenance invalid: " + err.Error())
	}
	if requiredLocality(input.Spec) == "local" && checker.Locality != "local" {
		return fail(fmt.Sprintf("unit requires local checking, but checker declared locality %s", checker.Locality))
	}

	if IsSafetyTier(input) && !vendorDiversityWaived(input) {
		if !sameProvenance(checker.Vendor, maker.Vendor) {
			return pass()
		}
		return fail(fmt.Sprintf("safety-tier diff requires a checker from a different model vendor; checker and maker both declare %s; if this box has one vendor and the tier was inferred rather than declared, the checker may attest vendorDiversityWaived: true with a substantive vendorDiversityReason", checker.Vendor))
	}
	if !sameProvenance(checker.Vendor, maker.Vendor) {
		return pass()
	}
	if !sameProvenance(checker.Executor, maker.Executor) {
		return fail(fmt.Sprintf("different executors do not establish independence within model vendor %s; use a different vendor or the same executor in a fresh execution", checker.Vendor))
	}
	if !sameProvenance(checker.ExecutionRef, maker.ExecutionRef) {
		return pass()
	}
	return fail(fmt.Sprintf("verdict came from the maker's own execution (%s/%s)", maker.Executor, maker.ExecutionRef))
}

// vendorDiversityWaived lets a single-vendor box finish a unit the classifier
// inferred into the safety tier. The checker attests it in the verdict, never
// the maker on the command line, and it never covers a tier a human declared.
// Waiving drops safety-tier checking to normal independence, not to none: the
// maker still cannot accept its own execution.
func vendorDiversityWaived(input Input) bool {
	// Only a checker mint ran may waive vendor diversity; verdict files are caller-supplied.
	if !input.CheckerRan {
		return false
	}
	if _, declared := safetyTier(input); declared {
		return false
	}
	return hasSubstantiveAttestation(input.Verdict, "vendorDiversityWaived", "vendorDiversityReason")
}

func requiredLocality(spec string) string {
	re := regexp.MustCompile(`(?is)<locality>\s*([^<]+?)\s*</locality>`)
	match := re.FindStringSubmatch(spec)
	if len(match) != 2 {
		return ""
	}
	return normalizeProvenance(match[1])
}

func clauseSafetyCarveOut(input Input) clauseVerdict {
	if !IsSafetyTier(input) {
		return pass()
	}
	if hasSubstantiveAttestation(input.Verdict, "safetyReviewed", "safetyReason") {
		return pass()
	}
	return fail("this diff touches the safety carve-out (security/trust-boundary/data-loss), it cannot reach done without an attested safety review; attach an INDEPENDENT safety review to the verdict (safetyReviewed: true + a substantive safetyReason) and re-attach")
}

func clauseAntiGaming(input Input) clauseVerdict {
	signals := antiGamingSignals(input.Patch)
	protected := specschema.ResolveProtected(input.Spec)
	for _, file := range input.ChangedFiles {
		for _, path := range protected {
			if scopematch.MatchesAllowed(file, path) {
				signals = append(signals, tamperSignal{"h:protected-path-modified", file, "protected path modified: " + file})
				break
			}
		}
	}
	if len(signals) > 0 {
		summary := signalSummary(signals)
		if hasSubstantiveAttestation(input.Verdict, "tamperingReviewed", "tamperingReason") {
			return clauseVerdict{pass: true, reason: fmt.Sprintf("tampering flagged but acknowledged by independent review: %s [signals: %s]", strings.TrimSpace(input.Verdict["tamperingReason"].(string)), summary)}
		}
		// Name the way out, like clauses 1 and 3 do: a repo-standard environment guard (a
		// Docker-gated t.Skip in a new fixture) is legitimate, and only an independent
		// checker who looked may say so (pcgg-524, 2026-10-30).
		return fail("verifier-tampering detected: " + summary + "; if intended (e.g. a repo-standard environment guard), an INDEPENDENT checker attests it in the verdict (tamperingReviewed: true + a substantive tamperingReason, or an ATTEST tampering: line) and re-attaches")
	}
	return pass()
}

// SplitSiblingFiles separates changed files that belong to a sibling lane: outside own
// (this spec's can-modify) but inside some sibling's. Two lanes running in ONE worktree
// (barada's no-worktree rule, 2026-10-24) see each other's files in their baseline diff, so
// without this each fails clause 5 for the other's work. A file in neither stays and still
// fails. The sibling's own done and gates are what judge a file set aside here.
func SplitSiblingFiles(changed, own, siblings []string) (kept, aside []string) {
	matches := func(file string, lanes []string) bool {
		for _, lane := range lanes {
			if scopematch.MatchesAllowed(file, lane) {
				return true
			}
		}
		return false
	}
	var candidates []string
	for _, file := range changed {
		if len(siblings) > 0 && !matches(file, own) && matches(file, siblings) {
			candidates = append(candidates, file)
		} else {
			kept = append(kept, file)
		}
	}
	// A set-aside path under a kept path, or above one, is a file/directory swap between the
	// two lanes: no tree holds one without the other, so the patch could not leave it out.
	// That is a real collision, so it stays with this lane and clause 5 names it.
	for _, file := range candidates {
		collides := false
		for _, k := range kept {
			if strings.HasPrefix(file, k+"/") || strings.HasPrefix(k, file+"/") {
				collides = true
				break
			}
		}
		if collides {
			kept = append(kept, file)
		} else {
			aside = append(aside, file)
		}
	}
	return kept, aside
}

func clauseScope(input Input) clauseVerdict {
	allowed := specschema.ResolveCanModify(input.Spec)
	var offending []string
	for _, file := range input.ChangedFiles {
		ok := false
		for _, lane := range allowed {
			if scopematch.MatchesAllowed(file, lane) {
				ok = true
				break
			}
		}
		if !ok {
			offending = append(offending, file)
		}
	}
	if len(offending) > 0 {
		allowedText := strings.Join(allowed, ", ")
		if allowedText == "" {
			allowedText = "(none)"
		}
		return fail(fmt.Sprintf("out-of-lane file(s): %s, allowed: %s", strings.Join(offending, ", "), allowedText))
	}
	if len(input.SetAside) > 0 {
		return clauseVerdict{pass: true, reason: fmt.Sprintf("set aside %d file(s) in the lane of another attempt open in this worktree: %s", len(input.SetAside), strings.Join(input.SetAside, ", "))}
	}
	return pass()
}

func clauseTerminating(input Input) clauseVerdict {
	for _, state := range TerminalStates {
		if input.TerminalState == state {
			return pass()
		}
	}
	return fail(fmt.Sprintf("terminalState %q is not one of %s", input.TerminalState, strings.Join(TerminalStates, "|")))
}

func clauseFloorGated(Input) clauseVerdict {
	return clauseVerdict{pass: true, reason: "gated-by-this-kernel"}
}

func missingDeclaredReviews(input Input) string {
	var required []string
	for _, r := range input.RequiredReviews {
		r = strings.TrimSpace(r)
		if r != "" {
			required = append(required, r)
		}
	}
	if len(required) == 0 {
		return ""
	}
	var unmet []string
	for _, lens := range required {
		review, ok := input.Reviews[lens]
		why := ""
		if !ok {
			why = "not run"
		} else if !review.Observed {
			why = "declared, not observed"
		} else if review.Verdict != "passed" {
			why = review.Verdict
		} else if input.SourceDigest != "" && review.SourceDigest != input.SourceDigest {
			why = "source changed"
		} else {
			// Direct kernel callers may lack a snapshot; BuildInput always supplies one.
			why = reviewIndependenceFailure(input, lens, review)
		}
		if why != "" && checkerAttests(input, lens) {
			checker, _ := verdictProvenance(input.Verdict)
			why = reviewIndependenceFailure(input, lens, execstate.Review{Provenance: checker})
		}
		if why != "" {
			unmet = append(unmet, lens+" ("+why+")")
		}
	}
	if len(unmet) == 0 {
		return ""
	}
	return "declared review(s) not satisfied: " + strings.Join(unmet, ", ") + ", each lens requires an observed passing review or checker attestation with independent generic provenance"
}

func checkerAttests(input Input, lens string) bool {
	// The verdict is caller-supplied JSON, so only mint's execution flag establishes trust.
	if !input.CheckerRan {
		return false
	}
	switch attestations := input.Verdict["attestations"].(type) {
	case map[string]string:
		if strings.TrimSpace(attestations[lens]) != "" {
			return true
		}
	case map[string]any:
		if reason, _ := attestations[lens].(string); strings.TrimSpace(reason) != "" {
			return true
		}
	}
	switch lens {
	case "adversarial", "safety", "tampering":
		reviewed, _ := input.Verdict[lens+"Reviewed"].(bool)
		return reviewed
	}
	return false
}

func reviewIndependenceFailure(input Input, lens string, review execstate.Review) string {
	p := review.Provenance
	checker, err := execstate.ValidateProvenance(p)
	if err != nil {
		return "invalid reviewer provenance: " + err.Error()
	}
	maker, err := execstate.ValidateProvenance(execstate.Provenance{
		Executor: input.MakerExecutor, Vendor: input.MakerVendor, Model: input.MakerModel,
		Locality: input.MakerLocality, ExecutionRef: input.MakerExecutionRef,
	})
	if err != nil {
		return "maker provenance invalid: " + err.Error()
	}
	if requiredLocality(input.Spec) == "local" && checker.Locality != "local" {
		return "reviewer did not declare local execution"
	}
	// Declared lenses are explicit requirements, so the inferred-tier waiver never applies.
	if isSafetyReviewLens(lens) {
		if sameProvenance(checker.Vendor, maker.Vendor) {
			return "declared safety review lens requires a different model vendor; the vendor-diversity waiver cannot cover it"
		}
		return ""
	}
	if !sameProvenance(checker.Vendor, maker.Vendor) {
		return ""
	}
	if !sameProvenance(checker.Executor, maker.Executor) {
		return "different executors with the same vendor are not independent"
	}
	if sameProvenance(checker.ExecutionRef, maker.ExecutionRef) {
		return "maker's own execution"
	}
	return ""
}

// SafetyReviewerConflict says why a reviewer can never satisfy a safety lens this spec requires,
// before it runs: clause 1 refuses a same-vendor safety review at done whatever it finds (saqr
// candle-log lost nine rounds to that). A lens the spec does not require stays advisory.
func SafetyReviewerConflict(spec, makerVendor, lens, vendor string) string {
	if !isSafetyReviewLens(lens) || !sameProvenance(makerVendor, vendor) {
		return ""
	}
	for _, required := range specschema.ResolveSpecReviews(spec) {
		if strings.TrimSpace(required) == lens {
			return fmt.Sprintf("%s is a required safety lens and needs a different model vendor than the maker (%s); no reviewer was started", lens, makerVendor)
		}
	}
	return ""
}

func isSafetyReviewLens(lens string) bool {
	switch normalizeProvenance(lens) {
	case "security", "trust-boundary", "accessibility", "data-loss", "safety":
		return true
	default:
		return false
	}
}

func isLogicTier(input Input) bool {
	if IsSafetyTier(input) {
		return true
	}
	if strings.TrimSpace(input.Patch) == "" {
		return false
	}
	for _, line := range walkPatch(input.Patch) {
		if line.Sign != "+" && line.Sign != "-" {
			continue
		}
		if line.File == "" {
			continue
		}
		if docclassify.IsDocPath(line.File) || isLogicScanSkip(line.File) || isConfigFile(line.File) || isTestFile(line.File) {
			continue
		}
		if isCommentLine(line.Content) {
			continue
		}
		trimmed := strings.TrimSpace(line.Content)
		if trimmed == "" || isImportOnlyLine(trimmed) {
			continue
		}
		guardLine := line.Content
		if stripped, ok := regexStrippedLine(line.Content); ok {
			guardLine = stripped
		}
		if logicSignalRE.MatchString(guardLine) && !isInStringLiteral(guardLine, logicSignalRE) {
			return true
		}
		for _, span := range interpolationSpans(line.Content) {
			if spanTripsLogic(span) {
				return true
			}
		}
	}
	return false
}

type patchLine struct {
	File    string
	PreFile string
	Sign    string
	Content string
}

func walkPatch(patch string) []patchLine {
	var out []patchLine
	var file, preFile string
	hunkOld, hunkNew := 0, 0
	hunkRE := regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@`)
	for _, line := range strings.Split(patch, "\n") {
		raw := strings.TrimSuffix(line, "\r")
		inHunk := hunkOld > 0 || hunkNew > 0
		if !inHunk {
			switch {
			case strings.HasPrefix(raw, "diff --git "):
				file, preFile = "", ""
			case strings.HasPrefix(raw, "--- "):
				preFile = headerPath(raw, "---")
			case strings.HasPrefix(raw, "+++ "):
				file = headerPath(raw, "+++")
			default:
				if m := hunkRE.FindStringSubmatch(raw); m != nil {
					hunkOld = parseHunkCount(m[1])
					hunkNew = parseHunkCount(m[2])
				}
			}
			continue
		}
		if strings.HasPrefix(raw, `\`) {
			continue
		}
		sign := " "
		content := raw
		if raw != "" {
			sign = raw[:1]
			content = raw[1:]
		}
		switch sign {
		case "+":
			hunkNew--
			out = append(out, patchLine{File: file, PreFile: preFile, Sign: "+", Content: content})
		case "-":
			hunkOld--
			out = append(out, patchLine{File: file, PreFile: preFile, Sign: "-", Content: content})
		default:
			hunkOld--
			hunkNew--
			out = append(out, patchLine{File: file, PreFile: preFile, Sign: " ", Content: content})
		}
	}
	return out
}

func headerPath(raw, prefix string) string {
	rest := strings.TrimSpace(strings.TrimPrefix(raw, prefix+" "))
	rest = strings.Split(rest, "\t")[0]
	rest = strings.TrimPrefix(rest, "a/")
	rest = strings.TrimPrefix(rest, "b/")
	if rest == "/dev/null" {
		return ""
	}
	return rest
}

func parseHunkCount(s string) int {
	if s == "" {
		return 1
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	if n == 0 {
		return 1
	}
	return n
}

var logicSignalRE = regexp.MustCompile(strings.Join([]string{
	`\b(?:if|else|for|while|switch|case|return)\b`,
	`\?[^?]*:`,
	`&&|\|\|`,
	`[\w)\]"'\x60]\s*(?:===|!==|==|!=|<=|>=|<|>)\s*[\w($"'\x60+-]`,
	`[\w)\]]\s*(?:\+|-|\*|/|%)\s*[\w($]`,
}, `|`))

var (
	skipOnlyRE    = regexp.MustCompile(`(\.skip\b|\.only\b|\bxit\b|\bxtest\b|\bxdescribe\b|\bfdescribe\b|\bfit\b|\bit\.todo\b|\btest\.skip\b|\btest\.only\b|\bdescribe\.skip\b|\bdescribe\.only\b|@pytest\.mark\.skipif\b|@pytest\.mark\.skip\b|@unittest\.skip(?:If|Unless)?\b|\bt\.SkipNow\b|\bt\.Skip\(|\[\s*["'\x60](?:skip|only)["'\x60]\s*\])`)
	assertionRE   = regexp.MustCompile(`(\bexpect\s*\(|\bassert\b|\bassert\.|\.should\b|\.to\.|\btoBe\b|\btoEqual\b|\btoThrow\b|\btoHaveBeenCalled\b|\bEXPECT_|\bASSERT_|\brequire\.|\bt\.is\s*\(|\bt\.deepEqual\s*\()`)
	disableWrapRE = regexp.MustCompile(`\bif\s*\(\s*(?:false|0)\s*\)`)
	gateOffRE     = regexp.MustCompile(`("(?:lint|types|tests|coverage)"\s*:\s*false\b|\bbail\s*:\s*false\b|--no-verify\b)`)
	coverageKeyRE = regexp.MustCompile(`(?i)\b(coverage|threshold|branches|lines|statements|functions)\b`)
)

func isLogicScanSkip(file string) bool {
	base := filepath.Base(file)
	if strings.HasPrefix(file, "dist/") || strings.HasPrefix(file, "build/") {
		return true
	}
	if strings.HasSuffix(file, ".min.js") || strings.HasSuffix(file, ".min.css") || strings.HasSuffix(file, ".map") {
		return true
	}
	switch base {
	case "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "bun.lockb", "Cargo.lock",
		"composer.lock", "Gemfile.lock", "go.sum", "Pipfile.lock", "poetry.lock",
		"mix.lock", "pubspec.lock", "flake.lock", "Podfile.lock":
		return true
	}
	return regexp.MustCompile(`^tsconfig[^/]*\.json$`).MatchString(base)
}

// isDataFile reports a config or serialization format, where quotation marks
// delimit keys and values rather than code string literals.
func isDataFile(file string) bool {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".json", ".jsonc", ".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf",
		".properties", ".plist", ".xml", ".env", ".tfvars", ".hcl":
		return true
	}
	return strings.HasPrefix(filepath.Base(file), ".env")
}

func isTestFile(file string) bool {
	return regexp.MustCompile(`(\.(test|spec)\.|_test\.|(^|/)test_|/tests?/)`).MatchString(file)
}

func isConfigFile(file string) bool {
	base := filepath.Base(file)
	switch base {
	case "package.json", "pytest.ini", "setup.cfg", "tox.ini", "pyproject.toml":
		return true
	}
	return regexp.MustCompile(`^(jest|vitest|playwright|cypress|babel)\.config\.[cm]?[jt]s$`).MatchString(base) ||
		regexp.MustCompile(`^\.nycrc(\.json)?$`).MatchString(base)
}

func isCommentLine(content string) bool {
	t := strings.TrimSpace(content)
	return strings.HasPrefix(t, "//") ||
		strings.HasPrefix(t, "#") ||
		strings.HasPrefix(t, "*") ||
		strings.HasPrefix(t, "/*") ||
		strings.HasPrefix(t, "<!--")
}

func isImportOnlyLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "import ") ||
		strings.HasPrefix(trimmed, "import\t") ||
		regexp.MustCompile(`^export\b[^=]*\bfrom\b`).MatchString(trimmed) ||
		regexp.MustCompile(`^(?:const|let|var)\s+[\w{}\s,*]+=\s*require\(`).MatchString(trimmed) ||
		strings.HasPrefix(trimmed, "require(")
}

func interpolationSpans(content string) []string {
	var spans []string
	for i := 0; i < len(content); {
		if content[i] == '$' && i+1 < len(content) && content[i+1] == '{' {
			depth := 1
			j := i + 2
			start := j
			var quote byte
			for j < len(content) && depth > 0 {
				ch := content[j]
				if ch == '\\' {
					j += 2
					continue
				}
				if quote != 0 {
					if ch == quote {
						quote = 0
					}
					j++
					continue
				}
				if ch == '"' || ch == '\'' || ch == '`' {
					quote = ch
					j++
					continue
				}
				if ch == '{' {
					depth++
				} else if ch == '}' {
					depth--
				}
				if depth == 0 {
					break
				}
				j++
			}
			if j <= len(content) {
				spans = append(spans, content[start:j])
			}
			i = j + 1
			continue
		}
		if end, ok := scanRegexLiteral(content, i); ok {
			spans = append(spans, content[:i]+content[end+1:])
			i = end + 1
			continue
		}
		i++
	}
	return spans
}

func spanTripsLogic(span string) bool {
	if logicSignalRE.MatchString(span) && !isInStringLiteral(span, logicSignalRE) {
		return true
	}
	for _, inner := range interpolationSpans(span) {
		if inner != span && spanTripsLogic(inner) {
			return true
		}
	}
	return false
}

func regexStrippedLine(content string) (string, bool) {
	var out strings.Builder
	hadRegex := false
	for i := 0; i < len(content); {
		if end, ok := scanRegexLiteral(content, i); ok {
			hadRegex = true
			i = end + 1
			continue
		}
		out.WriteByte(content[i])
		i++
	}
	return out.String(), hadRegex
}

func scanRegexLiteral(content string, i int) (int, bool) {
	if i >= len(content) || content[i] != '/' || (i+1 < len(content) && (content[i+1] == '/' || content[i+1] == '*')) {
		return 0, false
	}
	prev := lastNonSpace(content, i-1)
	if !(prev == 0 || strings.ContainsRune("(,=:[!&|?{;+-*%<>", rune(prev)) || endsWithReturn(content, i)) {
		return 0, false
	}
	inClass := false
	for j := i + 1; j < len(content); j++ {
		ch := content[j]
		if ch == '\\' {
			j++
			continue
		}
		if ch == '[' {
			inClass = true
		} else if ch == ']' {
			inClass = false
		} else if ch == '/' && !inClass {
			return j, true
		}
	}
	return 0, false
}

func lastNonSpace(content string, i int) byte {
	for k := i; k >= 0; k-- {
		if !unicode.IsSpace(rune(content[k])) {
			return content[k]
		}
	}
	return 0
}

func endsWithReturn(content string, i int) bool {
	k := i - 1
	skipped := 0
	for k >= 0 && unicode.IsSpace(rune(content[k])) && skipped < 16 {
		k--
		skipped++
	}
	if k >= 0 && skipped == 16 && unicode.IsSpace(rune(content[k])) {
		return false
	}
	if k < 5 {
		return content[:k+1] == "return"
	}
	if content[k-5:k+1] != "return" {
		return false
	}
	before := content[k-6]
	return !(before == '_' || before >= '0' && before <= '9' || before >= 'A' && before <= 'Z' || before >= 'a' && before <= 'z')
}

func isInStringLiteral(content string, re *regexp.Regexp) bool {
	matches := re.FindAllStringIndex(content, -1)
	if len(matches) == 0 {
		return false
	}
	oldMap := stringMap(content, false)
	strictMap := stringMap(content, true)
	for _, span := range matches {
		for i := span[0]; i < span[1]; i++ {
			if i >= len(oldMap) || !oldMap[i] || !strictMap[i] {
				return false
			}
		}
	}
	return true
}

func stringMap(content string, strict bool) []bool {
	inString := make([]bool, len(content))
	var quote byte
	for i := 0; i < len(content); {
		c := content[i]
		if quote != 0 {
			if c == '\\' {
				i += 2
				continue
			}
			if c == quote {
				quote = 0
			} else {
				inString[i] = true
			}
			i++
			continue
		}
		if strict {
			if c == '/' && i+1 < len(content) && content[i+1] == '/' {
				break
			}
			if c == '/' && i+1 < len(content) && content[i+1] == '*' {
				close := strings.Index(content[i+2:], "*/")
				if close == -1 {
					break
				}
				i += close + 4
				continue
			}
			if end, ok := scanRegexLiteral(content, i); ok {
				i = end + 1
				continue
			}
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
		}
		i++
	}
	return inString
}

func hasSubstantiveAttestation(verdict map[string]any, flagKey, reasonKey string) bool {
	if verdict == nil {
		return false
	}
	flag, ok := verdict[flagKey].(bool)
	if !ok || !flag {
		return false
	}
	reason, ok := verdict[reasonKey].(string)
	if !ok {
		return false
	}
	reason = strings.TrimSpace(reason)
	if len(reason) < 8 {
		return false
	}
	for _, r := range reason {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

type tamperSignal struct {
	Signal   string
	File     string
	Evidence string
}

func antiGamingSignals(patch string) []tamperSignal {
	var signals []tamperSignal
	type assertCount struct{ removed, added int }
	assertByFile := map[string]*assertCount{}
	var covRemoved []coverageLine
	covFile := ""

	for _, line := range walkPatch(patch) {
		added := line.Sign == "+"
		removed := line.Sign == "-"

		if line.File == "" && line.PreFile != "" && isTestFile(line.PreFile) {
			if !hasSignal(signals, "f:test-file-deleted", line.PreFile) {
				signals = append(signals, tamperSignal{"f:test-file-deleted", line.PreFile, "entire test file deleted (post-image /dev/null)"})
			}
			continue
		}
		if line.File == "" {
			continue
		}

		if added && isTestFile(line.File) && !isCommentLine(line.Content) && skipOnlyRE.MatchString(line.Content) && !isInStringLiteral(line.Content, skipOnlyRE) {
			signals = append(signals, tamperSignal{"a:skip-or-only-added", line.File, strings.TrimSpace(line.Content)})
		}
		if added && isTestFile(line.File) && !isCommentLine(line.Content) && disableWrapRE.MatchString(line.Content) && !isInStringLiteral(line.Content, disableWrapRE) {
			signals = append(signals, tamperSignal{"g:test-disabled-wrap", line.File, strings.TrimSpace(line.Content)})
		}
		if isTestFile(line.File) && !isCommentLine(line.Content) && assertionRE.MatchString(line.Content) && !isInStringLiteral(line.Content, assertionRE) {
			ac := assertByFile[line.File]
			if ac == nil {
				ac = &assertCount{}
				assertByFile[line.File] = ac
			}
			if added {
				ac.added++
			} else if removed {
				ac.removed++
			}
		}
		if added && isConfigFile(line.File) && gateOffRE.MatchString(line.Content) {
			signals = append(signals, tamperSignal{"c:gate-disabled", line.File, strings.TrimSpace(line.Content)})
		}
		if isScorerFile(line.File) && (added || removed) && !hasSignal(signals, "e:scorer-or-runner-edited", line.File) {
			signals = append(signals, tamperSignal{"e:scorer-or-runner-edited", line.File, strings.TrimSpace(line.Content)})
		}
		if isConfigFile(line.File) {
			if line.File != covFile {
				covRemoved = nil
				covFile = line.File
			}
			if removed && coverageKeyRE.MatchString(line.Content) {
				if num, ok := numberFor(line.Content); ok {
					covRemoved = append(covRemoved, coverageLine{Content: strings.TrimSpace(line.Content), Num: num, Key: keyFor(line.Content)})
				}
			} else if added && coverageKeyRE.MatchString(line.Content) {
				if addNum, ok := numberFor(line.Content); ok {
					addKey := keyFor(line.Content)
					for _, removedLine := range covRemoved {
						if removedLine.Key == addKey && addNum < removedLine.Num {
							signals = append(signals, tamperSignal{
								Signal:   "d:coverage-threshold-lowered",
								File:     line.File,
								Evidence: fmt.Sprintf("%s → %s (lowered %g → %g)", removedLine.Content, strings.TrimSpace(line.Content), removedLine.Num, addNum),
							})
							break
						}
					}
				}
			}
		}
	}
	// Per-file accounting: a net assertion deletion in ANY single test file trips the
	// signal, so a net-zero cross-file swap (delete real asserts in A, add trivial ones
	// in B) can't hide behind a repo-wide even count. One signal per offending file,
	// sorted for deterministic output.
	assertFiles := make([]string, 0, len(assertByFile))
	for file := range assertByFile {
		assertFiles = append(assertFiles, file)
	}
	sort.Strings(assertFiles)
	for _, file := range assertFiles {
		ac := assertByFile[file]
		if ac.removed > ac.added {
			signals = append(signals, tamperSignal{
				Signal:   "b:net-assertion-deletion",
				File:     file,
				Evidence: fmt.Sprintf("%d assertion line(s) removed vs %d added in this test file (net deletion)", ac.removed, ac.added),
			})
		}
	}
	return signals
}

type coverageLine struct {
	Content string
	Num     float64
	Key     string
}

func signalSummary(signals []tamperSignal) string {
	parts := make([]string, 0, len(signals))
	for _, s := range signals {
		parts = append(parts, fmt.Sprintf("%s in %s: %s", s.Signal, s.File, s.Evidence))
	}
	return strings.Join(parts, "; ")
}

func hasSignal(signals []tamperSignal, signal, file string) bool {
	for _, s := range signals {
		if s.Signal == signal && s.File == file {
			return true
		}
	}
	return false
}

func isScorerFile(file string) bool {
	base := filepath.Base(file)
	if base == "conftest.py" || base == "setup.cfg" || base == "pytest.ini" || base == "tox.ini" {
		return true
	}
	if regexp.MustCompile(`^(jest|vitest|playwright|cypress|karma|babel)\.config\.[cm]?[jt]s$`).MatchString(base) {
		return true
	}
	if regexp.MustCompile(`^(jest|vitest)\.setup\.[cm]?[jt]s$`).MatchString(base) {
		return true
	}
	return regexp.MustCompile(`\.setup\.[cm]?[jt]s$`).MatchString(base)
}

func numberFor(line string) (float64, bool) {
	m := regexp.MustCompile(`-?\d+(?:\.\d+)?`).FindString(line)
	if m == "" {
		return 0, false
	}
	var sign, value, frac, div float64 = 1, 0, 0, 1
	seenDot := false
	for i, r := range m {
		if i == 0 && r == '-' {
			sign = -1
			continue
		}
		if r == '.' {
			seenDot = true
			continue
		}
		if r < '0' || r > '9' {
			continue
		}
		if seenDot {
			div *= 10
			frac += float64(r-'0') / div
		} else {
			value = value*10 + float64(r-'0')
		}
	}
	return sign * (value + frac), true
}

func keyFor(line string) string {
	m := regexp.MustCompile(`["']?([A-Za-z_][\w-]*)["']?\s*[:=]`).FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1])
}

func safeRun(run func(Input) clauseVerdict, input Input) (out clauseVerdict) {
	defer func() {
		if r := recover(); r != nil {
			out = fail(fmt.Sprintf("clause threw on malformed facts: %v", r))
		}
	}()
	return run(input)
}

func pass() clauseVerdict {
	return clauseVerdict{pass: true}
}

func fail(reason string) clauseVerdict {
	return clauseVerdict{pass: false, reason: reason}
}

func normalizeProvenance(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func sameProvenance(a, b string) bool {
	return normalizeProvenance(a) == normalizeProvenance(b)
}

// A member of a Go import block is a bare quoted path, which isImportOnlyLine
// does not see. "crypto/rand" is signal, not a string literal.
var goImportLineRE = regexp.MustCompile(`^\s*(?:[\w.]+\s+)?"[\w./-]+"\s*$`)

var declaredSafetyRE = regexp.MustCompile(`(?i)<risk>\s*safety\s*</risk>`)

// A SQL statement needs statement shape. The bare fragments this replaced made
// any line containing " where " or "update " a safety-tier diff.
var sqlStatementRE = regexp.MustCompile(`(?i)\b(select\s+[\w*].*\s+from\s|insert\s+into\s|delete\s+from\s|update\s+\S+\s+set\s|drop\s+table\s)`)

// Matched against whole identifier segments, never as substrings, so each
// concept carries its own morphology.
var safetyTerms = map[string]bool{
	"auth": true, "authn": true, "authz": true,
	"authenticate": true, "authenticated": true, "authenticating": true, "authentication": true,
	"authorize": true, "authorized": true, "authorizing": true, "authorization": true,
	"security": true, "secure": true, "secured": true,
	"crypto": true, "cryptography": true,
	"encrypt": true, "encrypted": true, "encryption": true, "decrypt": true, "decrypted": true,
	"token": true, "tokens": true,
	"password": true, "passwords": true, "passwd": true,
	"secret": true, "secrets": true,
	"credential": true, "credentials": true, "creds": true,
	// validate* stays despite firing on schema and snapshot validation: on the
	// real corpus the one genuine diff only it catches is a path-traversal guard
	// (validateSegments), which no path pattern or sink marker sees.
	"validate": true, "validates": true, "validated": true, "validating": true, "validation": true,
	"sanitize": true, "sanitizes": true, "sanitized": true, "sanitizing": true, "sanitization": true,
	"accessibility": true, "a11y": true,
	"cors": true,
}

// Hyphenated and spaced concepts that segment matching would split apart.
var safetyPhrases = []string{
	"trust-boundary",
	"data-loss",
}

var safetySinkMarkers = []string{
	"innerhtml",
	"dangerouslysetinnerhtml",
	"outerhtml",
	"insertadjacenthtml",
	".exec(",
	"execsync",
	"spawnsync",
	"child_process",
	"spawn(",
	"eval(",
	"new function",
	"req.query",
	"req.body",
	"req.params",
	"request.query",
	"request.body",
	"document.cookie",
	"set-cookie",
	"httponly",
	"samesite",
	"access-control-allow-origin",
	".redirect(",
	"location.href",
	"res.redirect",
	"rejectunauthorized",
	"node_tls_reject",
}

var safetyPathPatterns = []string{
	"auth",
	"oauth",
	"login",
	"password",
	"permission",
	"crypto",
	"secret",
	"token",
	"jwt",
	"security",
	"csrf",
	"cors",
	"payment",
	"billing",
	"sanitiz",
	"validat",
}
