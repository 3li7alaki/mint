# mint: atomic completion ledger contract

> Drivers organize and execute work. mint records why an atomic unit is allowed to be called done.

mint is driver-, agent-, and user-agnostic. A human shell, CI job, SlayZone card, or any other
driver uses the same commands and clears the same floor. mint never launches makers, manages
tickets, owns terminals, or creates and removes your Git worktrees. Besides git itself and its
own temporary replay worktrees, the only processes it starts are the gates and `<prepare>`
command a unit declares and the checkers and reviewers a driver hands it.
[docs/examples.sh](docs/examples.sh) runs this flow against the current build, including its
failure cases, and fails if any of it stops behaving as written here.

## The flow

1. Define the unit with `mint spec new`.
2. Start an attempt with honest provenance: `mint exec init`.
3. Work only inside scope.
4. Run the declared gates: `mint verify`.
5. Get independent review: a checker mint launches, `mint exec run-review`, or
   `mint exec run-reviews` for several lenses at once.
6. Run `mint done` and treat only its receipt as proof.
7. Use `mint status --json` to inspect units, attempts, missing evidence, receipts and freshness.

If work spawns a separate future task, give it to the external driver. `mint note` is only for
unit and floor reasoning; mint has no backlog, handoff, session, project, or retry loop.

## 1. One unit, one claim

A unit holds one goal, an explicit `can-modify` scope, observable EARS acceptance criteria, its
declared gates and review lenses, and the target branch its diff is measured against.

```bash
mint spec new "harden token validation" --slug harden-token \
  --goal "Reject empty tokens" --scope "src/auth/**,tests/auth/**" \
  --acceptance "WHEN an empty token is supplied, THE system SHALL reject it" \
  --gate "tests: go test ./..." --reviews "security,adversarial" --target main
```

The JSON response holds the unit ID and the absolute spec path. Specs are operational state, not
repository files. `mint spec set <spec-path>` can change the goal, scope, acceptance, target,
protected paths, prepare, steps and commit; gates and reviews are fixed at creation. Each attempt
is graded against the spec it started with: `exec init` records a digest of the spec, `done`,
`verify`, `run-review` and `run-reviews` refuse a spec that changed since then however it was changed, and
`spec set` refuses while any attempt of the unit is running. An edit made after every attempt has
ended applies only to attempts started afterwards. Attempts started by a mint that predates spec
digests carry none and are not checked. Prefer a new unit when the claim itself
changes, so each receipt keeps describing one claim.

`--target` names the branch the lane will merge into. Without it, `spec new` considers the branch
`origin/HEAD` points to, `main` and `master`, and records the one the lane forked from most
recently: the candidate whose merge-base with `HEAD` contains every other candidate's. Candidates are tried in that
order, so on a tie the earlier one wins. If no candidate's fork point contains every other
candidate's (diverged or unrelated histories), or the repository has no commits, the first
candidate in that order wins. When none resolves (for example outside a
repository) it records nothing and `init` resolves the same default later. Short names resolve as
branches (`refs/heads/`, then `refs/remotes/`), so a tag with the same name cannot steer it. The
JSON from `spec new` includes the recorded `target`, so a surprising default is visible.

Optional top-level blocks:

- `<protected>` adds paths whose edits the anti-gaming clause flags even inside scope. Defaults
  always protect CI and hook configuration: `.github/workflows`, `.gitlab-ci.yml`, `.husky`,
  `.pre-commit-config.yaml`, `lefthook.yml`, `.claude/settings.json`,
  `.claude/settings.local.json`, `.claude/hooks` and `.codex`.
- `<prepare>` is a shell command run in the replay worktree before gates, with
  `MINT_SOURCE_ROOT` pointing at the live worktree (for example `cp "$MINT_SOURCE_ROOT/.env" .`).
- `<risk>safety</risk>` declares the safety tier outright.

Set protected paths and prepare with `--protected` and `--prepare` on `spec new` or `spec set`.

## 2. Attempts and the baseline

An attempt is one bounded effort against a unit:

```bash
mint exec init harden-token 001 --attempt maker-1 \
  --executor codex --vendor openai --model gpt-6.1-sol \
  --locality local --execution-ref driver-run-42
```

The baseline is the merge-base of `HEAD` with the spec's target, the same anchor a pull request
diff uses. Lane work committed before `init` and uncommitted work are both inside the diff. One
exception: a changed file outside this unit's scope but inside the scope of another unit in the
same worktree, whose attempt is running or ended after this one started, is set aside as that
sibling lane's work instead of failing this lane's scope check. A
repository with no commits yet uses the empty tree. After rebasing the lane onto a newer target,
run `exec init` again for the same spec: the new attempt captures the new merge-base. If a unit
has several attempts, commands require `--attempt`; mint never guesses which effort gets evidence.

`executor`, `vendor`, `model`, `locality` and `executionRef` are opaque attributable claims. A
driver may add `--observed-by` and `--attestation`; mint stores them but owns no executor
registry, adapter, or process lifecycle. Typed provenance is declared evidence, not
authenticated identity.

Attempt evidence is immutable once the attempt reaches a terminal outcome, and repeating a
terminal status with a different `--commit` is refused. Read-modify-write updates are serialized
by a per-attempt `flock`, which the kernel releases when its holder dies, so a crashed mint
never leaves an attempt locked.

## 3. Gates

```bash
mint verify harden-token 001 --attempt maker-1
```

mint runs only the declared gates and never guesses stack commands. When the attempt has a
baseline, gates run in a clean replay worktree built from the candidate tree:

- Protected paths are restored to their baseline content, and after checkout mint hashes every
  protected regular file on disk (symlinks and submodules are skipped) and fails unless it
  matches the graded tree byte for byte. A repository that applies smudge filters, `ident`,
  `working-tree-encoding` or line-ending conversion that changes the bytes of
  protected files therefore fails replay.
- Ignored files are absent; use `<prepare>` for dependencies and local environment files.
- Every git call that reads objects or history (baselines, merge-bases, trees, diffs, replay)
  ignores replace objects, grafts, commit-graph files and shallow files; only the calls that
  locate the repository and worktree run without that lockdown. A shallow clone therefore fails
  closed when mint walks past its depth.
- A unit that declares gates gets them even when the change is documentation only.
- If the source changes while gates run, `done`, `run-review` and `run-reviews` refuse to grade it; rerun once
  the worktree is quiet. A standalone `mint verify` does not make that comparison.

Gate and prepare output is saved in full under `<state>/attempts/<slug>/<spec>/<attempt>.logs/`,
and `mint verify` prints the tail of each gate that did not pass. A gate is inconclusive if
prepare failed, its command could not start, it exited 126 or 127, or a signal killed it
directly (a child that exits 137 is still a failure).
Inconclusive never counts as a pass. One verify runs per attempt at a time.

## 4. Reviews

A required lens counts only when mint saw the review happen. There are two ways:

- A checker mint launches with `mint done --checker` (section 5) attests the lens with an
  `ATTEST <lens>: <reason>` line.
- `mint exec run-review` runs the reviewer itself:

```bash
mint exec run-review harden-token 001 security --attempt maker-1 \
  --executor opencode --vendor zai --model glm-5.2 --locality remote \
  --execution-ref reviewer-run-9 -- review-command --args
```

The reviewer gets the same JSON on stdin as a checker. Its first non-empty stdout line must be
`PASS: <reason>` or `FAIL: <reason>`; anything else, a non-zero exit, a timeout (`--timeout`,
default `15m`, counted in wall-clock time including system sleep) or more than 1 MiB on stdout
records a `no-verdict` review, unless the first line already said `FAIL`, which stays `failed`.
`no-verdict` means the reviewer never judged the work (a crash, a refusal, an empty output); it
fails the lens like `failed` does, and `mint status` lists it as `review:<lens>:no-verdict`. mint stores stdout and stderr
(each kept up to 1 MiB; longer stderr is truncated, not failed) as `review-<lens>.log` and records
digests of that log, of the command, and of the source the review saw. Every round is kept in
`reviewRounds` with its own log; only the latest per lens counts. An adapter whose reviewer said
nothing must print nothing: printing `FAIL: no verdict` itself records a real failure. A review of a source that
has since changed does not count.

For more than one lens, `run-reviews` runs the gates once and then every reviewer at the same
time, instead of rerunning the gates before each lens:

```bash
mint exec run-reviews harden-token 001 reviews.json --attempt maker-1
```

```json
{"schemaVersion": 1, "reviews": [
  {"lens": "security", "executor": "opencode", "vendor": "zai", "model": "glm-5.2",
   "locality": "remote", "executionRef": "reviewer-run-9", "timeout": "20m",
   "command": "review-command --args"}
]}
```

Every field but `timeout` is required (`observedBy` and `attestation` are accepted too); without
it the `--timeout` flag or `15m` applies. A lens may appear once. A bad plan is refused before
gates run. When the gates are not green no reviewer starts and nothing is recorded. Each lens
gets its own verdict and round, under the rules above. The command exits 0 only when every lens
passed, and prints one `<lens>: <verdict>: <reason>` line each on stderr. All reviewers share the
worktree, so they must only read it: an edit makes every review of that source stale. Keep
the plan file outside the worktree or ignored, or it becomes part of the diff.

`mint exec record-review` still exists for bookkeeping, but it records the review as declared and
it never satisfies a required lens. `mint review --<lens>` prints a lens prompt and launches
nothing.

`run-review` and `run-reviews` refuse, before gates, a reviewer from the maker's own vendor for a
safety lens the spec requires (`security`, `trust-boundary`, `accessibility`, `data-loss`,
`safety`): `done` could never accept that review.

**Independence.** Normal work may be checked by the same vendor only from a distinct execution
reference; a different executor under the same vendor does not establish it. Safety reviews and
safety-tier acceptance need a different vendor from the maker. The safety tier is declared by
`<risk>safety</risk>` (absolute), or inferred by the floor from the diff. The safety review
lenses are `security`, `trust-boundary`, `accessibility`, `data-loss` and `safety`; a spec that
asks for one always needs a reviewer from a different vendor than the maker. A box with one
vendor is not locked out of a safety tier the floor only inferred: a checker mint launched may
print `ATTEST vendorDiversity: <reason>`, which drops that tier's acceptance to normal
independence rather than none and makes the receipt record `vendorDiverse: false`. The waiver
never covers a declared `<risk>safety</risk>` tier or a declared safety review lens.

## 5. Done

Prefer a checker mint launches:

```bash
mint done harden-token 001 --attempt maker-1 \
  --checker 'review-script --strict' \
  --checker-executor claude-code --checker-vendor anthropic --checker-model opus-5.5 \
  --checker-locality local --checker-execution-ref acceptance-run-10
```

mint runs the gates, then the checker, with the spec, changed files, patch and gate results as
JSON on stdin. The checker's first non-empty stdout line must be `ALLOW: <reason>` or
`BLOCK: <reason>`. Later lines may attest, one per line with the reason on that line:

```text
ATTEST adversarial: tried empty, oversized and malformed tokens
ATTEST safety: checked the bypass and leakage paths
ATTEST tampering: confirmed no existing assertion was weakened
```

Any lens name except `vendorDiversity` counts toward the matching required review;
`vendorDiversity` is only the waiver described in section 4. The adversarial, safety and tampering
attestations also meet the floor's own requirements when the diff falls into those tiers. Stderr
is never parsed. A timeout (`--checker-timeout`, default `15m`, counted in wall-clock time
including system sleep), a crash or malformed output
rejects completion. The checker's stdout and stderr, each kept up to 1 MiB, are saved as
`checker.log` in the gate log directory; more than 1 MiB on stdout fails the check, and longer
stderr is truncated. Checker provenance flags are required and validated before any gate runs.

`--verdict <file>` remains for checkers mint cannot launch. Such a verdict is recorded as
`declared` (or the source it names, other than `checker`), which is weaker evidence because
anything with file access can write it. A verdict file whose source is `checker`, in any case or
spacing, is refused, and a verdict file can never supply the vendor-diversity waiver.

`done` evaluates the seven clauses, terminates the attempt, and writes an immutable receipt for
that exact source digest. The receipt records the maker and checker provenance, the verdict
source, `baseCommit` and `target`. `mint receipt verify <path>` reports whether it is still
current. The source digest covers file paths relative to the worktree root and file contents, and
does not depend on where the checkout lives.

The seven clauses are fixed: verifiable completion; maker and checker independence; the safety
carve-out; anti-gaming; scope; bounded terminal state; and floor-gated consequential action. Only
`done-verified`, `budget-exhausted`, `stuck-escalated` and `external-stop` are terminal outcomes.

## 6. State, refs and cleanup

mint writes no `.mint` directory and never edits `.gitignore`. State lives at:

```text
$MINT_STATE_HOME/repos/<repo-id>/worktrees/<worktree-id>/{units,attempts,receipts,notes}
```

Without `MINT_STATE_HOME`, the base is `$XDG_STATE_HOME/mint`, or `~/.local/state/mint`.
Repository identity comes from the canonical common Git directory, and worktree identity from the
worktree root and its Git directory, so linked worktrees share a repository but keep their
evidence apart.

Each attempt pins its baseline under
`refs/mint/baselines/<wt16>/<slug>/<specId>/<attemptId>/<rand>` and deletes the local ref when
the attempt ends. To verify on another machine, the driver publishes them first:

```bash
git push origin 'refs/mint/baselines/*:refs/mint/baselines/*'
```

When a baseline object is missing, mint fetches that one ref by name from `origin`. `mint clean`
previews stale baseline refs and incomplete receipt claims, and `mint clean --yes` removes them;
it never removes the ref of an attempt whose lock is held, never deletes lock files (removing one
a waiter has open would split the lock), and never touches remote refs.

`mint done` checks scope (clause 5) before anything else. When a changed file is outside the
unit's scope it refuses at once, without running the gates or the checker, and reports clause 5
only, so `clauses` holds one entry. Nothing can waive scope, so the outcome is the same. When
scope is clean, `done` always runs every gate again.

## 7. What the floor cannot stop

mint runs as the same user as the agents it checks. An agent that can write the repository's
`.git` directory or mint's state directory can still forge evidence there. mint closes the known
tricks (replace objects, grafts, forged commit-graph and shallow files, filters that rewrite
protected files, tampered protected objects) but it cannot fence off the same user. That needs
isolation: gates and checkers in a separate machine or VM against a read-only copy of the
repository. It is planned and not built. Until then, treat a receipt as strong evidence against
an honest mistake and a lazy shortcut, not against an agent set on forging one.
