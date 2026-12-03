# mint principles

## One purpose

Drivers organize and execute work. mint records why an atomic unit is allowed to be called done.

Every surviving feature must define an atomic claim, collect or validate its evidence, preserve
the deterministic floor, or issue/validate a receipt for an exact source snapshot.

## Ownership

Drivers own workflow shape: projects, issues, task decomposition, terminals, agent selection,
processes, browsers, Git worktrees, branches, commits, PRs, retries, schedules, and deployment.

mint owns completion semantics: goal, scope, acceptance, declared gates/reviews, attempts,
attributable provenance, safety, anti-gaming, bounded termination, snapshots, receipts, and
freshness.

## Invariants

1. The same floor applies to every driver, agent, CI job, and human.
2. A unit is one atomic claim, not a ticket or project.
3. Evidence precedes status; `done` derives a result rather than setting a task label.
4. A receipt certifies one exact source digest and becomes stale when relevant source changes.
   The source digest covers file paths relative to the worktree root and file contents, and does not depend on where the checkout lives. Two checkouts give the same digest when their working files are byte-identical: the same untracked files, and the same line-ending, symlink and file-mode handling.
5. mint never owns an implementation/retry loop or executor lifecycle.
6. Provenance is generic and attributable. Typed claims are explicit but unauthenticated;
   external observations carry only the trust of their attester.
7. Observed beats declared. A required review lens counts only when mint watched the review
   happen: a checker it launched attested it, or `run-review` or `run-reviews` ran the reviewer. A verdict file
   mint was handed can still carry acceptance for checkers mint cannot launch, but it is recorded
   as declared (or the non-checker source it names), cannot claim to be the checker, cannot waive
   vendor diversity, and the receipt says which kind of evidence it rests on.
8. The diff is the lane's whole change: everything since it branched off its target, committed
   or not, measured the way a pull request is, minus files that belong to a sibling lane running
   in the same worktree.
9. Unit policy is explicit. mint runs declared gates and never guesses commands, and a declared
   gate or review is never skipped because a change looks like documentation.
10. State is global, private, repository-keyed, and worktree-isolated. No repo-local state exists.
   mint writes nothing in the working tree. In the repository's Git directory it keeps attempt
   baselines under `refs/mint/baselines/` (with their commit objects), deleted locally when the
   attempt ends, and while verifying it creates temporary replay worktrees whose files live in
   the OS temporary directory, with their Git metadata under `.git/worktrees`.
11. JSON schemas are versioned; human output is never the integration protocol.
12. SlayZone and every future driver integrate through the same generic protocol.
13. Limits are stated, not implied. mint runs as the same user as the agents it checks, so it
    defends against mistakes and shortcuts, not against an agent that owns `.git` or mint's
    state. Closing that takes isolation, which mint will name as a requirement rather than fake.

## The floor

The seven fixed decisions are: completion evidence, maker/checker independence, safety carve-out,
anti-gaming, scope, bounded termination, and consequential-action gating. Safety-sensitive work
requires cross-vendor checking; on an inferred safety tier, a checker mint ran may waive that on a
single-vendor box, and the receipt says so. A failed floor is evidence to sharpen the unit or
rerun missing checks, never permission to weaken verifiers.
