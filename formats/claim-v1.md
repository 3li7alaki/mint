# Claim v1

A driver issues a claim for a requirement or unit.
A driver is whatever schedules agents, including an automated runner or a human shell.
The schema is [claim-v1.schema.json](schemas/claim-v1.schema.json).
Shared lexical rules appear in [README.md](README.md#shared-values).

A consumer that computes startable work reads claims as JSON Lines: one complete JSON object per line.
The multi-line example below is for reading. Compact it onto one line for that stream.
mint checks the fencing token on consequential writes.

## Fields

All fields are required. Every object rejects unknown fields.

| Field | Meaning and shape |
| --- | --- |
| `schemaVersion` | Integer constant `1`. |
| `kind` | String constant `claim`. |
| `id` | Non-empty claim identifier. It need not be a slug. |
| `subject` | Requirement or unit id, expressed as a slug or qualified id. |
| `holder` | Object identifying the holder. |
| `holder.driver` | Non-empty identifier of the issuing driver. |
| `holder.agent` | Non-empty identifier of the agent holding the claim. |
| `holder.host` | Non-empty identifier of that agent's host. |
| `scope` | Non-empty array of non-empty globs naming the claimed modification scope. |
| `issuedAt` | RFC 3339 issue time. |
| `expiresAt` | RFC 3339 expiry time. |
| `fencingToken` | Integer between `1` and `9007199254740991` (2^53 - 1, the largest integer every JSON consumer represents exactly). |

## Validation rules

1. Require every documented field and type. Reject unknown fields on both the claim and holder objects.
2. Require `schemaVersion` to equal `1` and `kind` to equal `claim`.
3. Enforce subject id syntax. Require non-empty `id`, holder strings, and scope globs.
4. Require at least one scope glob. Require RFC 3339 values for both time fields.
5. Require an integer `fencingToken` between `1` and `9007199254740991` (2^53 - 1, the largest integer every JSON consumer represents exactly).

## Expiry and fencing

The driver's clock is authoritative for expiry. A claim is expired when that clock reaches `expiresAt`.
`next` ignores expired claims. Schema validation does not establish whether a claim is currently live.

The fencing token MUST strictly increase per subject across all holders.
Changing an agent, host, or driver does not reset the subject's token sequence.
A consumer tracks the highest token it has seen for each subject.
It refuses any write carrying a token lower than that value.
An equal token is not stale under this comparison. Other authorization and expiry checks still apply.

Token order requires coordination outside this JSON object.
Offline claims cannot give global exclusivity. Two disconnected holders may both believe they hold the same subject.
Consumers must enforce fencing where consequential writes occur, not only when claims are selected.
These runtime rules are not schema-checkable because they depend on time or shared state.

## Full example

```json
{
  "schemaVersion": 1,
  "kind": "claim",
  "id": "claim-1",
  "subject": "input/reject-empty",
  "holder": {
    "driver": "driver-a",
    "agent": "agent-a",
    "host": "host-a"
  },
  "scope": [
    "src/input/**"
  ],
  "issuedAt": "2026-11-02T12:00:00Z",
  "expiresAt": "2026-11-02T13:00:00Z",
  "fencingToken": 1
}
```

## Changelog

### 1.0

Bound `fencingToken` at `9007199254740991` in the contract and schema, with an invalid fixture above that maximum.

Initial claim contract, schema, and fixtures.
