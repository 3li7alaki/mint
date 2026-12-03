// Package execstate stores bounded attempts and their attributable evidence.
package execstate

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"mint/internal/atomic"
	"mint/internal/snapshot"
	"mint/internal/specschema"
	"mint/internal/statehome"
	"mint/internal/unitstore"
)

const SchemaVersion = 1

type State struct {
	SchemaVersion  int               `json:"schemaVersion"`
	AttemptID      string            `json:"attemptId"`
	SpecDigest     string            `json:"specDigest,omitempty"`
	Status         string            `json:"status"`
	StartedAt      string            `json:"startedAt"`
	CompletedAt    *string           `json:"completedAt,omitempty"`
	Gates          map[string]string `json:"gates"`
	Reviews        map[string]Review `json:"reviews"`
	ReviewRounds   []ReviewRound     `json:"reviewRounds,omitempty"`
	Commit         *string           `json:"commit,omitempty"`
	Maker          *Maker            `json:"maker,omitempty"`
	BaselineTree   *string           `json:"baselineTree,omitempty"`
	BaselineRef    *string           `json:"baselineRef,omitempty"`
	BaselineCommit *string           `json:"baselineCommit,omitempty"`
	BaseCommit     string            `json:"baseCommit,omitempty"`
	Target         string            `json:"target,omitempty"`
}

type Provenance struct {
	Executor     string `json:"executor"`
	Vendor       string `json:"vendor"`
	Model        string `json:"model"`
	Locality     string `json:"locality"`
	ExecutionRef string `json:"executionRef"`
	ObservedBy   string `json:"observedBy,omitempty"`
	Attestation  string `json:"attestation,omitempty"`
}

type Maker = Provenance

type Review struct {
	Verdict       string     `json:"verdict"`
	Provenance    Provenance `json:"provenance"`
	Observed      bool       `json:"observed"`
	OutputDigest  string     `json:"outputDigest,omitempty"`
	CommandDigest string     `json:"commandDigest,omitempty"`
	SourceDigest  string     `json:"sourceDigest,omitempty"`
}

// ReviewRound is one run-review, in order. Reviews keeps only the latest per lens, which is what
// the floor reads; rounds are history and satisfy nothing.
type ReviewRound struct {
	Lens       string `json:"lens"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
	Log        string `json:"log"`
	Review
}

var (
	statuses = map[string]bool{
		"running": true, "done-verified": true, "budget-exhausted": true,
		"stuck-escalated": true, "external-stop": true,
	}
	gateResults    = map[string]bool{"pass": true, "fail": true, "skip": true, "inconclusive": true}
	reviewVerdicts = map[string]bool{"passed": true, "failed": true, "no-verdict": true}
)

func Path(root, slug, specID, attemptID string) string {
	return unitstore.AttemptPath(root, slug, specID, attemptID)
}

func Attempts(root, slug, specID string) []string { return unitstore.Attempts(root, slug, specID) }

func IsLiteralSegment(value string) bool { return atomic.IsLiteralSegment(value) }

func Read(root, slug, specID, attemptID string) (*State, bool) {
	if validateSegments(slug, specID, attemptID) != nil {
		return nil, false
	}
	b, err := os.ReadFile(Path(root, slug, specID, attemptID))
	if err != nil {
		return nil, false
	}
	var state State
	if json.Unmarshal(b, &state) != nil || state.SchemaVersion != SchemaVersion || state.AttemptID != attemptID {
		return nil, false
	}
	if state.Gates == nil {
		state.Gates = map[string]string{}
	}
	if state.Reviews == nil {
		state.Reviews = map[string]Review{}
	}
	return &state, true
}

func Init(root, slug, specID, attemptID string, maker *Maker) (*State, error) {
	if err := validateSegments(slug, specID, attemptID); err != nil {
		return nil, err
	}
	specPath, ok := unitstore.ResolveSpec(root, slug, specID)
	if !ok {
		return nil, fmt.Errorf("unit %s/%s does not exist; create it with mint spec new", slug, specID)
	}
	spec, err := os.ReadFile(specPath)
	if err != nil {
		return nil, err
	}
	if maker == nil {
		return nil, fmt.Errorf("maker provenance is required")
	}
	resolved, err := ValidateProvenance(*maker)
	if err != nil {
		return nil, fmt.Errorf("invalid maker provenance: %w", err)
	}
	unlock, err := lockAttempt(root, slug, specID, attemptID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if _, exists := Read(root, slug, specID, attemptID); exists {
		return nil, fmt.Errorf("attempt %s for %s/%s already exists; maker provenance is immutable", attemptID, slug, specID)
	}
	baseline, baseCommit, target, err := snapshot.ResolveBaseline(root, specschema.ResolveTarget(string(spec)))
	if err != nil {
		return nil, fmt.Errorf("Capture baseline tree: %w", err)
	}
	worktreeID := strings.TrimPrefix(statehome.Resolve(root).WorktreeID, "sha256:")
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return nil, fmt.Errorf("Generate baseline ref suffix: %w", err)
	}
	// Same-path machines with the same attempt ID must not collide when pushing;
	// leftover refs must not block re-init after an attempt state is removed.
	baselineRef := fmt.Sprintf(snapshot.BaselineRefPrefix+"%s/%s/%s/%s/%x", worktreeID[:16], slug, specID, attemptID, random)
	baselineCommit, err := snapshot.PinBaseline(root, baselineRef, baseline)
	if err != nil {
		return nil, fmt.Errorf("Pin baseline tree: %w", err)
	}
	state := &State{
		SchemaVersion:  SchemaVersion,
		AttemptID:      attemptID,
		SpecDigest:     fmt.Sprintf("sha256:%x", sha256.Sum256(spec)),
		Status:         "running",
		StartedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		Gates:          map[string]string{},
		Reviews:        map[string]Review{},
		Maker:          &resolved,
		BaselineTree:   &baseline,
		BaselineRef:    &baselineRef,
		BaselineCommit: &baselineCommit,
		BaseCommit:     baseCommit,
		Target:         target,
	}
	if err := writeNew(root, slug, specID, attemptID, state); err != nil {
		// Preserve the write error and delete only the ref value this attempt created.
		_ = snapshot.DeleteBaselineRef(root, baselineRef, baselineCommit)
		return nil, err
	}
	return state, nil
}

func (state *State) CheckSpec(spec []byte) error {
	// Legacy attempts have no digest and retain their existing grading behavior.
	if state == nil || state.SpecDigest == "" {
		return nil
	}
	if fmt.Sprintf("sha256:%x", sha256.Sum256(spec)) != state.SpecDigest {
		return fmt.Errorf("the unit's spec changed after attempt %s started; specs are frozen once an attempt starts, so create a new unit (or a new attempt, if the change was made before work began)", state.AttemptID)
	}
	return nil
}

func RecordGate(root, slug, specID, gate, result, attemptID string) (*State, error) {
	if strings.TrimSpace(gate) == "" {
		return nil, fmt.Errorf("gate label is required")
	}
	if gate != "tier" && !gateResults[result] {
		return nil, fmt.Errorf("invalid gate result %q", result)
	}
	return mutate(root, slug, specID, attemptID, func(state *State) error {
		state.Gates[gate] = result
		return nil
	})
}

func RecordReview(root, slug, specID, key, verdict, attemptID string, reviewer *Provenance) (*State, error) {
	return recordReview(root, slug, specID, key, verdict, attemptID, reviewer, nil, "", "", time.Time{})
}

func RecordObservedReview(root, slug, specID, key, verdict, attemptID string, reviewer *Provenance, output []byte, sourceDigest, command string, started time.Time) (*State, error) {
	if !IsLiteralSegment(key) || sourceDigest == "" {
		return nil, fmt.Errorf("observed review requires a literal lens and source digest")
	}
	return recordReview(root, slug, specID, key, verdict, attemptID, reviewer, output, sourceDigest, command, started)
}

// Gate verification replaces its logs; review evidence must survive later gate runs.
func ReviewLogPath(root, slug, specID, attemptID, lens string) string {
	return filepath.Join(strings.TrimSuffix(Path(root, slug, specID, attemptID), ".json")+".review-logs", "review-"+lens+".log")
}

func recordReview(root, slug, specID, key, verdict, attemptID string, reviewer *Provenance, output []byte, sourceDigest, command string, started time.Time) (*State, error) {
	if strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("review key is required")
	}
	if !reviewVerdicts[verdict] {
		return nil, fmt.Errorf("invalid review verdict %q", verdict)
	}
	if reviewer == nil {
		return nil, fmt.Errorf("review provenance is required")
	}
	resolved, err := ValidateProvenance(*reviewer)
	if err != nil {
		return nil, fmt.Errorf("invalid review provenance: %w", err)
	}
	return mutate(root, slug, specID, attemptID, func(state *State) error {
		review := Review{Verdict: verdict, Provenance: resolved, Observed: sourceDigest != "", SourceDigest: sourceDigest}
		if review.Observed {
			path := ReviewLogPath(root, slug, specID, attemptID, key)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(path, output, 0o600); err != nil {
				return err
			}
			review.OutputDigest = fmt.Sprintf("sha256:%x", sha256.Sum256(output))
			review.CommandDigest = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(command)))
			name, err := writeRoundLog(filepath.Dir(path), len(state.ReviewRounds)+1, output)
			if err != nil {
				return err
			}
			state.ReviewRounds = append(state.ReviewRounds, ReviewRound{
				Lens: key, Log: name, Review: review,
				StartedAt: started.UTC().Format(time.RFC3339Nano), FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
			})
		}
		state.Reviews[key] = review
		return nil
	})
}

// writeRoundLog takes the first free number: a crash before the state write, or an older mint
// that drops reviewRounds, leaves logs behind that must not be overwritten. The lens is not in
// the name, so a long one cannot pass the filesystem's limit.
func writeRoundLog(dir string, n int, output []byte) (string, error) {
	for ; ; n++ {
		name := fmt.Sprintf("round-%03d.log", n)
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := f.Write(output); err != nil {
			_ = f.Close()
			return "", err
		}
		return name, f.Close()
	}
}

func SetStatus(root, slug, specID, status, attemptID string, commit *string) (*State, error) {
	if !statuses[status] {
		return nil, fmt.Errorf("invalid status %q", status)
	}
	unlock, err := lockAttempt(root, slug, specID, attemptID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	state, ok := Read(root, slug, specID, attemptID)
	if !ok {
		return nil, fmt.Errorf("attempt %s for %s/%s does not exist; run mint exec init", attemptID, slug, specID)
	}
	if state.CompletedAt != nil {
		if state.Status == status {
			if commit != nil && (state.Commit == nil || *state.Commit != *commit) {
				recorded := ""
				if state.Commit != nil {
					recorded = *state.Commit
				}
				return nil, fmt.Errorf("attempt %s is terminal with commit %q; cannot change commit to %q", attemptID, recorded, *commit)
			}
			return state, nil
		}
		return nil, fmt.Errorf("attempt %s is terminal (%s) and immutable", attemptID, state.Status)
	}
	state.Status = status
	if status != "running" {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		state.CompletedAt = &now
	}
	if commit != nil {
		state.Commit = commit
	}
	if err := statehome.WriteJSON(Path(root, slug, specID, attemptID), state); err != nil {
		return nil, err
	}
	if status != "running" && state.BaselineRef != nil && state.BaselineCommit != nil {
		// Cleanup cannot cost a finished attempt its receipt; clean collects leftovers.
		_ = snapshot.DeleteBaselineRef(root, *state.BaselineRef, *state.BaselineCommit)
	}
	return state, nil
}

func ValidateProvenance(value Provenance) (Provenance, error) {
	value.Executor = strings.TrimSpace(value.Executor)
	value.Vendor = strings.TrimSpace(value.Vendor)
	value.Model = strings.TrimSpace(value.Model)
	value.Locality = strings.ToLower(strings.TrimSpace(value.Locality))
	value.ExecutionRef = strings.TrimSpace(value.ExecutionRef)
	value.ObservedBy = strings.TrimSpace(value.ObservedBy)
	value.Attestation = strings.TrimSpace(value.Attestation)
	for name, field := range map[string]string{
		"executor": value.Executor, "vendor": value.Vendor, "model": value.Model,
		"executionRef": value.ExecutionRef,
	} {
		if !visibleASCII(field) {
			return Provenance{}, fmt.Errorf("%s must be non-empty visible ASCII", name)
		}
	}
	if value.Locality != "local" && value.Locality != "remote" {
		return Provenance{}, fmt.Errorf("locality must be local or remote")
	}
	if (value.ObservedBy == "") != (value.Attestation == "") {
		return Provenance{}, fmt.Errorf("observedBy and attestation must be supplied together")
	}
	if value.ObservedBy != "" && (!visibleASCII(value.ObservedBy) || len(value.Attestation) < 8) {
		return Provenance{}, fmt.Errorf("observation attestation is malformed")
	}
	return value, nil
}

func IsVisibleASCII(value string) bool { return visibleASCII(strings.TrimSpace(value)) }

func mutate(root, slug, specID, attemptID string, apply func(*State) error) (*State, error) {
	if err := validateSegments(slug, specID, attemptID); err != nil {
		return nil, err
	}
	unlock, err := lockAttempt(root, slug, specID, attemptID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	state, ok := Read(root, slug, specID, attemptID)
	if !ok {
		return nil, fmt.Errorf("attempt %s for %s/%s does not exist; run mint exec init", attemptID, slug, specID)
	}
	if state.CompletedAt != nil {
		return nil, fmt.Errorf("attempt %s is terminal (%s); evidence is immutable", attemptID, state.Status)
	}
	if err := apply(state); err != nil {
		return nil, err
	}
	if err := statehome.WriteJSON(Path(root, slug, specID, attemptID), state); err != nil {
		return nil, err
	}
	return state, nil
}

func writeNew(root, slug, specID, attemptID string, state *State) error {
	if err := unitstore.Ensure(root); err != nil {
		return err
	}
	path := Path(root, slug, specID, attemptID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	return f.Close()
}

func lockAttempt(root, slug, specID, attemptID string) (func(), error) {
	for i := 0; i < 2000; i++ {
		unlock, err := TryLockAttempt(root, slug, specID, attemptID)
		if err != nil || unlock != nil {
			return unlock, err
		}
		time.Sleep(5 * time.Millisecond)
	}
	message := fmt.Sprintf("attempt %s is locked by another writer", attemptID)
	body, err := os.ReadFile(unitstore.AttemptLockPath(root, slug, specID, attemptID))
	if pid, parseErr := strconv.Atoi(strings.TrimSpace(string(body))); err == nil && parseErr == nil && pid > 0 {
		message += fmt.Sprintf(" (pid %d)", pid)
	}
	return nil, errors.New(message)
}

// TryLockAttempt returns a nil unlock without error when another writer holds it.
// The lock file stays on disk after unlock: removing it would let a waiter that already opened
// it and a newcomer that recreates it hold two different locks on the same attempt.
func TryLockAttempt(root, slug, specID, attemptID string) (func(), error) {
	if err := validateSegments(slug, specID, attemptID); err != nil {
		return nil, err
	}
	if err := unitstore.Ensure(root); err != nil {
		return nil, err
	}
	path := unitstore.AttemptLockPath(root, slug, specID, attemptID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, err
	}
	// The pid is diagnostics only, for the "locked by another writer" message.
	if err := f.Truncate(0); err == nil {
		_, _ = fmt.Fprintf(f, "%d", os.Getpid())
	}
	return func() {
		_ = unlockFile(f)
		_ = f.Close()
	}, nil
}

func validateSegments(slug, specID, attemptID string) error {
	if !atomic.IsLiteralSegment(slug) || !atomic.IsLiteralSegment(specID) || !atomic.IsLiteralSegment(attemptID) {
		return fmt.Errorf("invalid slug/spec-id/attempt %q/%q/%q", slug, specID, attemptID)
	}
	return nil
}

func visibleASCII(value string) bool {
	if value == "" || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}
