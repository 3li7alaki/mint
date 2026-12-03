#!/bin/sh
# Runs the README walkthrough and the AGENTS.md flow, failure cases included, against mint built
# from this tree, and fails if any command stops behaving the way the docs say. Run from anywhere.
#   sh docs/examples.sh       quiet on success
#   sh docs/examples.sh -v    print the transcript the docs quote
set -eu

VERBOSE=false
[ "${1:-}" = "-v" ] && VERBOSE=true

ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/mint-examples.XXXXXX")
WORK=$(printf '%s' "$WORK" | sed 's#//*#/#g') # macOS TMPDIR ends in a slash
trap 'rm -rf "$WORK"' EXIT INT TERM

(cd "$ROOT/cli" && go build -o "$WORK/bin/mint" ./cmd/mint)
PATH="$WORK/bin:$PATH"
# A private state home and git identity, so the examples never touch real mint state or config.
export MINT_STATE_HOME="$WORK/state" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
# Never inherit a caller's repository: mint verify runs this script inside its own replay worktree.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_NAMESPACE GIT_CEILING_DIRECTORIES
# Nor injected config or templates, which could set hooks that run on the commits below.
unset GIT_CONFIG GIT_CONFIG_COUNT GIT_CONFIG_PARAMETERS GIT_TEMPLATE_DIR
export GIT_AUTHOR_NAME=example GIT_AUTHOR_EMAIL=example@invalid
export GIT_COMMITTER_NAME=example GIT_COMMITTER_EMAIL=example@invalid

OUT="$WORK/out.txt"
fail() { printf 'docs example broke: %s\n' "$*" >&2; cat "$OUT" >&2; exit 1; }

# run <cmd...>: run a documented command, keep its combined output in $OUT, never abort on its exit code.
run() {
    status=0
    "$@" >"$OUT" 2>&1 || status=$?
    if [ "$VERBOSE" = true ]; then
        printf '$ %s\n' "$*" | sed "s#$WORK#...#g"
        sed "s#$WORK#...#g" "$OUT"
        printf '\n'
    fi
}
expect() { grep -qF -- "$1" "$OUT" || fail "expected '$1'"; }
expect_status() { [ "$status" = "$1" ] || fail "expected exit $1, got $status"; }

CHECKER="$WORK/checker.sh"
cat >"$CHECKER" <<'EOF'
#!/bin/sh
cat >/dev/null
echo "ALLOW: health endpoint returns its status; the gate passed"
echo "ATTEST adversarial: tried empty and malformed status values"
echo "ATTEST safety: no auth, secrets or data paths touched"
EOF
chmod +x "$CHECKER"
CHECK_FLAGS="--checker-executor claude-code --checker-vendor anthropic --checker-model opus-5.5 --checker-locality local"

mkdir -p "$WORK/repo/src"
cd "$WORK/repo"
git init -q -b main
printf 'package app\n\nfunc Health() string { return "ok" }\n' >src/app.go
git add -A && git commit -qm "service"
git checkout -qb health

# 1. Define the unit. With no --target and no origin, the target defaults to local main.
run mint spec new "expose service health" --slug health-check \
    --goal "Expose service health" --scope "src/**" \
    --acceptance "WHEN the health endpoint is called, THE service SHALL return its status" \
    --gate "tests: test -f src/app.go" --reviews adversarial
expect_status 0
expect '"slug": "health-check"'
expect '"target": "main"'

# 2. Lane work, part committed before the attempt starts, part uncommitted.
printf 'package app\n\nfunc Health() string { return "healthy" }\n' >src/app.go
git commit -qam "health returns healthy"
printf '\nfunc Ready() bool { return true }\n' >>src/app.go

# 3. Start the attempt. The baseline is the merge-base with main, so both parts are in the diff.
run mint exec init health-check 001 --attempt maker-1 \
    --executor codex --vendor openai --model gpt-6.1-sol \
    --locality local --execution-ref run-42
expect_status 0
expect '"target": "main"'
expect "\"baseCommit\": \"$(git rev-parse main)\""

# 4. Declared gates, in a clean replay of the tree.
run mint verify health-check 001 --attempt maker-1
expect_status 0
expect 'tier: full - ok tests'

# 5. done with a checker mint launches. Its ATTEST line meets the required adversarial review.
run mint done health-check 001 --attempt maker-1 --checker "$CHECKER" $CHECK_FLAGS --checker-execution-ref check-7
expect_status 0
expect 'PASS - floor clean, done'
for clause in "1: verifiable-completion" "2: maker-not-checker" "3: safety-carve-out" \
    "4: anti-gaming" "5: scope-respected" "6: bounded-terminating" "7: floor-gated-action"; do
    expect "ok clause $clause"
done
RECEIPT=$(sed -n 's/^  receipt: //p' "$OUT")
[ -f "$RECEIPT" ] || fail "no receipt file at '$RECEIPT'"

# 6. The receipt is bound to this exact source.
run mint receipt verify "$RECEIPT"
expect_status 0
expect 'current sha256:'
run mint status --json
expect_status 0
expect '"slug": "health-check"'
printf '// one more line\n' >>src/app.go
run mint receipt verify "$RECEIPT"
expect_status 1
expect 'stale sha256:'
expect 'source snapshot changed after receipt issuance'

# 7. Lane work outside the scope is caught even when it was committed before init.
git stash -q -u
git checkout -qb sneaky main
printf 'notes\n' >README.md
git add README.md && git commit -qm "sneak a file in"
run mint spec new "second" --slug sneaky --goal "Touch only src" --scope "src/**" \
    --acceptance "WHEN anything changes, THE change SHALL stay in src" --gate "tests: true"
SNEAKY_SPEC=$(sed -n 's/.*"specPath": "\(.*\)".*/\1/p' "$OUT")
[ -f "$SNEAKY_SPEC" ] || fail "no spec path from spec new"
run mint exec init sneaky 001 --attempt maker-2 --executor codex --vendor openai \
    --model gpt-6.1-sol --locality local --execution-ref run-43
run mint done sneaky 001 --attempt maker-2 --checker "$CHECKER" $CHECK_FLAGS --checker-execution-ref check-8
expect_status 1
expect 'FAIL - floor not clean (failed clauses: 5)'
expect 'fail clause 5: scope-respected - out-of-lane file(s): README.md, allowed: src/**'

# 8. A verdict file is declared evidence: it cannot pose as a checker mint ran.
cat >"$WORK/verdict.json" <<'EOF'
{"schemaVersion":1,"accepted":true,"source":"Checker","executor":"x","vendor":"anthropic","model":"m","locality":"local","executionRef":"r","attestations":{"adversarial":"trust me"}}
EOF
run mint done sneaky 001 --attempt maker-2 --verdict "$WORK/verdict.json"
expect_status 1
expect 'source "checker" is reserved for a checker mint runs; use --checker'

# 9. A typed-in review is recorded, but as declared evidence that meets no required lens.
run mint exec record-review sneaky 001 adversarial passed --attempt maker-2 --executor x \
    --vendor anthropic --model m --locality local --execution-ref typed-1
expect_status 0
expect 'Review recorded as declared; it will not satisfy a required review lens.'

# 10. run-review: mint runs the reviewer itself, and that observed review meets a required lens
#     the checker never attested. A typed-in review of the same lens would not.
git checkout -q health
git stash pop -q
REVIEWER="$WORK/reviewer.sh"
printf '#!/bin/sh\ncat >/dev/null\necho "PASS: token handling unchanged, no secrets in the diff"\n' >"$REVIEWER"
chmod +x "$REVIEWER"
run mint spec new "reviewed" --slug reviewed --goal "Keep health honest" --scope "src/**" \
    --acceptance "WHEN health is read, THE value SHALL be truthful" --gate "tests: true" --reviews security
run mint exec init reviewed 001 --attempt maker-3 --executor codex --vendor openai \
    --model gpt-6.1-sol --locality local --execution-ref run-44
run mint exec record-review reviewed 001 security passed --attempt maker-3 --executor x \
    --vendor anthropic --model m --locality local --execution-ref typed-2
run mint done reviewed 001 --attempt maker-3 --checker "$CHECKER" $CHECK_FLAGS --checker-execution-ref check-9
expect_status 1
expect 'declared, not observed'
run mint exec init reviewed 001 --attempt maker-4 --executor codex --vendor openai \
    --model gpt-6.1-sol --locality local --execution-ref run-45
run mint exec run-review reviewed 001 security --attempt maker-4 --executor opencode \
    --vendor zai --model glm-5.2 --locality local --execution-ref reviewer-1 -- "$REVIEWER"
expect_status 0
expect '"observed": true'
run mint done reviewed 001 --attempt maker-4 --checker "$CHECKER" $CHECK_FLAGS --checker-execution-ref check-10
expect_status 0
expect 'PASS - floor clean, done'

# 10b. run-reviews: one gate run, then every reviewer in the plan together.
run mint exec init reviewed 001 --attempt maker-5 --executor codex --vendor openai \
    --model gpt-6.1-sol --locality local --execution-ref run-46
printf '{"schemaVersion":1,"reviews":[{"lens":"security","executor":"opencode","vendor":"zai","model":"glm-5.2","locality":"local","executionRef":"reviewer-2","command":"%s"},{"lens":"adversarial","executor":"opencode","vendor":"zai","model":"glm-5.2","locality":"local","executionRef":"reviewer-3","command":"echo FAIL: one bug"}]}' "$REVIEWER" >"$WORK/plan.json"
run mint exec run-reviews reviewed 001 "$WORK/plan.json" --attempt maker-5
expect_status 1
expect 'security: passed: token handling unchanged'
expect 'adversarial: failed: one bug'

# 11. Each attempt is graded against the spec it started with. spec set works when no attempt
#     runs, is refused while one does, and a hand edit of the spec file is refused at grading.
run mint spec new "loose" --slug loose --goal "Edit freely until work starts" --scope "src/**" \
    --acceptance "WHEN work starts, THE spec SHALL be fixed" --gate "tests: true"
LOOSE_SPEC=$(sed -n 's/.*"specPath": "\(.*\)".*/\1/p' "$OUT")
run mint spec set "$LOOSE_SPEC" --scope "src/**,tests/**"
expect_status 0
grep -qF "tests/**" "$LOOSE_SPEC" || fail "spec set did not write the new scope"
run mint spec set "$SNEAKY_SPEC" --scope "**"
expect_status 1
expect 'maker-2'
printf '<!-- hand edit -->\n' >>"$SNEAKY_SPEC"
run mint done sneaky 001 --attempt maker-2 --checker "$CHECKER" $CHECK_FLAGS --checker-execution-ref check-11
expect_status 1
expect 'specs are frozen once an attempt starts'
