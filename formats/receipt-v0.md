# Receipt v0

A receipt is a DSSE envelope containing an in-toto Statement v1.
The Statement describes one closure, one attempt, and its completion evidence.
The envelope schema is [dsse-envelope-v0.schema.json](schemas/dsse-envelope-v0.schema.json).
The decoded Statement schema is [receipt-v0.schema.json](schemas/receipt-v0.schema.json).
Shared lexical rules appear in [README.md](README.md#shared-values).

Validate the envelope, decode `payload`, and validate that JSON Statement separately.
The envelope schema does not inspect decoded payload content or verify signatures.
The examples are schema examples. Their digest and signature placeholders are not usable verification evidence.

## Envelope fields

All fields are required except `keyid`. Every object rejects unknown fields.

| Field | Meaning and shape |
| --- | --- |
| `payloadType` | String constant `application/vnd.in-toto+json`. |
| `payload` | Non-empty standard base64 encoding of the Statement's UTF-8 JSON bytes. |
| `signatures` | Array containing at least one signature object. |
| `signatures[].keyid` | Optional string. An unauthenticated hint for locating a key, not proof of identity. |
| `signatures[].sig` | Non-empty standard base64 encoding of the armored SSH signature. |

Base64 strings use the standard alphabet with padding when needed, without whitespace or line breaks.
Encoders must produce canonical base64 (unused padding bits zero); the reference implementation rejects non-canonical input, so `Zh==` is invalid even though the schema pattern admits it.
The schemas check base64 syntax. Consumers must decode the bytes and apply the protocol checks below.

### DSSE pre-authentication encoding

Construct the PAE exactly as follows:

```text
"DSSEv1" SP LEN(type) SP type SP LEN(body) SP body
```

The quotation marks delimit the literal here and are not bytes in the PAE.
`SP` is one byte, `0x20`.
`type` is the UTF-8 payload type, here `application/vnd.in-toto+json`.
`body` is the decoded payload bytes, not the base64 text.
`LEN` is the ASCII decimal byte length, with no leading zeros. Zero is written `0`.
There is no separator or newline after `body`.
Sign the exact payload bytes. Do not parse and reserialize JSON before constructing the PAE for verification.

mint signs these PAE bytes with `ssh-keygen -Y sign -n mint-receipt-v0`.
`sig` is base64 of the resulting armored SSH signature, including its armor.
The SSH encoding and `mint-receipt-v0` signing namespace are mint conventions, not part of DSSE.

### Envelope validation rules

1. Require the documented fields and types. Reject unknown fields on the envelope and signature objects.
2. Require `payloadType` to equal `application/vnd.in-toto+json`.
3. Require `payload` to match the documented non-empty base64 syntax.
4. Require at least one signature object. Each signature requires `sig`; `keyid` is optional.
5. Require every `sig` to match the documented non-empty base64 syntax. Require `keyid` to be a string when present.

## Statement fields

All fields are required unless marked optional. Every object rejects unknown fields.
Empty arrays are allowed for `requirements`, `gates`, and `reviews`.

| Field | Meaning and shape |
| --- | --- |
| `_type` | String constant `https://in-toto.io/Statement/v1`. |
| `subject` | Array containing exactly one closure subject. |
| `subject[0].name` | String constant `closure`. |
| `subject[0].digest` | Object containing only the required `sha256` member. |
| `subject[0].digest.sha256` | Closure SHA-256 digest as 64 lowercase hexadecimal characters, without `sha256:`. |
| `predicateType` | String constant `https://github.com/3li7alaki/mint/receipt/v0`. |
| `predicate` | Receipt evidence object described below. |

`predicateType` is an identifier. It is never fetched and need not resolve.

### Predicate fields

| Field | Meaning and shape |
| --- | --- |
| `receiptId` | Digest computed by the receipt id algorithm below. |
| `repo` | Repository UUID in RFC 9562 lowercase textual form. |
| `base` | Git object id of the base commit. |
| `unit` | Object with unit identity and manifest digest. |
| `attempt` | Object with attempt identity, baseline, and terminal outcome. |
| `candidateTree` | Git object id of the candidate tree before grading preparation. |
| `gradedTree` | Git object id of the tree that was graded. |
| `prepare` | Optional preparation evidence object. |
| `requirements` | Array of requirement identity and fingerprint objects. |
| `contract` | Digest identifying the governing contract. |
| `gates` | Array of gate evidence objects. |
| `reviews` | Array of review evidence objects. |
| `maker` | Declared maker provenance. These strings are not authenticated identity. |
| `checker` | Checker key fingerprint and declared provenance strings. |
| `policy` | Digest identifying the applicable trust policy. |
| `floor` | Object containing all seven fixed clause results. |
| `vendorDiverse` | Boolean recording whether maker and checker used different vendors. |
| `verdict` | One of `PASSED` or `FAILED`. |
| `issuedAt` | RFC 3339 issue time. It is not part of `receiptId`. |
| `signals` | Optional measurements object. If present, all four measurement fields are required. |

### Unit, attempt, preparation, and requirements

| Field | Meaning and shape |
| --- | --- |
| `unit.id` | Slug or qualified unit id. |
| `unit.manifestDigest` | Digest identifying the unit manifest. |
| `attempt.id` | Attempt slug. |
| `attempt.baselineDigest` | Digest identifying the attempt baseline. |
| `attempt.outcome` | One of `done-verified`, `budget-exhausted`, `stuck-escalated`, or `external-stop`. |
| `prepare.commandDigest` | Digest identifying the preparation command. |
| `prepare.allowedByContract` | Boolean recording whether the contract allowed that preparation. |
| `requirements[].id` | Qualified requirement id. |
| `requirements[].fingerprint` | Digest identifying that requirement's content. |

### Gates and reviews

| Field | Meaning and shape |
| --- | --- |
| `gates[].name` | Gate slug. |
| `gates[].commandDigest` | Digest identifying the gate command. |
| `gates[].toolchainDigest` | Digest identifying the gate toolchain. |
| `gates[].envDigest` | Digest identifying the gate environment. |
| `gates[].inputsDigest` | Digest identifying the gate inputs. |
| `gates[].result` | One of `pass`, `fail`, or `inconclusive`. |
| `gates[].durationMs` | Integer duration in milliseconds, greater than or equal to zero. |
| `reviews[].lens` | Review lens slug. |
| `reviews[].result` | One of `pass` or `fail`. |
| `reviews[].reviewer` | Object containing the reviewer's declared provenance. |
| `reviewer.executor` | String identifying the declared review executor. |
| `reviewer.vendor` | String identifying the declared review vendor. |
| `reviewer.model` | String identifying the declared review model. |
| `reviewer.executionRef` | String identifying the review execution. |
| `reviews[].closureDigest` | Digest identifying the closure examined by the reviewer. |

### Maker and checker

| Field | Meaning and shape |
| --- | --- |
| `maker.executor` | String identifying the declared executor. |
| `maker.vendor` | String identifying the declared vendor. |
| `maker.model` | String identifying the declared model. |
| `maker.locality` | One of `local` or `remote`. |
| `maker.executionRef` | String identifying the maker's execution. |
| `checker.keyFingerprint` | SSH key fingerprint matching `^SHA256:[A-Za-z0-9+/]{43}$`. |
| `checker.executor` | String identifying the declared checker executor. |
| `checker.vendor` | String identifying the declared checker vendor. |
| `checker.model` | String identifying the declared checker model. |

Provenance strings have no non-empty constraint in this format.
A signature authenticates the signing key and signed bytes, not the truth of declared maker provenance.
Use the verified signing key's fingerprint when checking `checker.keyFingerprint`, not the envelope's unauthenticated `keyid` hint.

### Floor

Each required floor field is one of `pass`, `fail`, or `notApplicable`.
These fields preserve the seven decisions named in [floor.go](../cli/internal/floor/floor.go).

| Field | Decision | Existing clause name |
| --- | --- | --- |
| `completion` | Verifiable completion. | `verifiable-completion` |
| `independence` | Maker/checker independence. | `maker-not-checker` |
| `safety` | Safety carve-out. | `safety-carve-out` |
| `antiGaming` | Anti-gaming. | `anti-gaming` |
| `scope` | Scope respected. | `scope-respected` |
| `termination` | Bounded terminal state. | `bounded-terminating` |
| `consequentialAction` | Floor-gated consequential action. | `floor-gated-action` |

### Signals

| Field | Meaning and shape |
| --- | --- |
| `signals.humanMinutes` | Non-negative number of human minutes, or `null` when unknown. Fractions are allowed. |
| `signals.gateBounces` | Non-negative integer count of gate bounces. |
| `signals.gateCacheHits` | Non-negative integer count of gate cache hits. |
| `signals.interpreterDisagreements` | Non-negative integer count of interpreter disagreements. |

## Statement validation rules

1. Require the documented fields and types. Reject unknown fields on every object. Enforce `_type` and `predicateType` constants.
2. Require exactly one subject named `closure`. Enforce its bare SHA-256 hex syntax, all prefixed digests, ids, repository UUID, and key fingerprint syntax.
3. Enforce documented enum values, non-negative measurement bounds, integer counts and durations, and the RFC 3339 issue time.
4. When `verdict` is `PASSED`, require `attempt.outcome` to be `done-verified`.
5. When `verdict` is `PASSED`, require every gate result to be `pass`.
6. When `verdict` is `PASSED`, require every review result to be `pass`.
7. When `verdict` is `PASSED`, forbid `fail` in every floor clause. Both `pass` and `notApplicable` remain allowed.

The schema uses `if` and `then` for the passed-verdict rules.
A `FAILED` receipt may still contain passing evidence or a `done-verified` outcome.
The schema does not infer a verdict from the evidence. Empty gate and review arrays satisfy the universal passed-result checks.

## Receipt id

Compute the SHA-256 hash of the concatenation below, using UTF-8 bytes:

```text
mint-receipt-id-v0\n
repo\n
attempt.id\n
closure sha256 hex\n
contract\n
policy
```

Here `\n` denotes one byte `0x0a`, not two literal characters.
The displayed line breaks only separate the six components for reading.
The closure component is `subject[0].digest.sha256`, without a prefix.
The contract and policy components retain their `sha256:` prefixes.
There is no trailing newline after `policy`.
Inputs never contain a line feed because they are ids and digests.

`receiptId` is `sha256:` followed by the lowercase hexadecimal hash.
It is deliberately not a hash of the payload.
Reissuing the same repository, attempt id, closure, contract, and policy gives the same id even when `issuedAt` differs.
Consumers recompute the id from these components. The schema checks only its syntax.

### Worked example

This command uses the values in the full Statement example:

```sh
printf 'mint-receipt-id-v0\n%s\n%s\n%s\n%s\n%s' \
  '123e4567-e89b-42d3-a456-426614174000' \
  'maker-1' \
  'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' \
  'sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb' \
  'sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' \
  | shasum -a 256
```

Observed output:

```text
ddae98d1e44ed9bf55089b9cd8f573c5433b56356e6c37bb8c678716915ed7e3  -
```

The resulting id is `sha256:ddae98d1e44ed9bf55089b9cd8f573c5433b56356e6c37bb8c678716915ed7e3`.

## Verification beyond the schema

A receipt is valid only when its signature verifies against a trust policy read from the target branch.
Never read that trust policy from the candidate branch.
The checker key must be currently authorized, and the policy digest must be compatible with the trusted policy.
The subject closure digest must recompute equal to the recorded value.
These checks require cryptography, trusted policy, or source inputs. They are not schema-checkable.

## Full Statement example

```json
{
  "_type": "https://in-toto.io/Statement/v1",
  "subject": [
    {
      "name": "closure",
      "digest": {
        "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
      }
    }
  ],
  "predicateType": "https://github.com/3li7alaki/mint/receipt/v0",
  "predicate": {
    "receiptId": "sha256:ddae98d1e44ed9bf55089b9cd8f573c5433b56356e6c37bb8c678716915ed7e3",
    "repo": "123e4567-e89b-42d3-a456-426614174000",
    "base": "1111111111111111111111111111111111111111",
    "unit": {
      "id": "formats/check-input",
      "manifestDigest": "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
    },
    "attempt": {
      "id": "maker-1",
      "baselineDigest": "sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
      "outcome": "done-verified"
    },
    "candidateTree": "2222222222222222222222222222222222222222",
    "gradedTree": "3333333333333333333333333333333333333333333333333333333333333333",
    "prepare": {
      "commandDigest": "sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
      "allowedByContract": true
    },
    "requirements": [
      {
        "id": "input/reject-empty",
        "fingerprint": "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
      }
    ],
    "contract": "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    "gates": [
      {
        "name": "input-tests",
        "commandDigest": "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
        "toolchainDigest": "sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
        "envDigest": "sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
        "inputsDigest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
        "result": "pass",
        "durationMs": 0
      }
    ],
    "reviews": [
      {
        "lens": "adversarial",
        "result": "pass",
        "reviewer": {
          "executor": "executor-b",
          "vendor": "vendor-b",
          "model": "model-b",
          "executionRef": "review-1"
        },
        "closureDigest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
      }
    ],
    "maker": {
      "executor": "executor-a",
      "vendor": "vendor-a",
      "model": "model-a",
      "locality": "remote",
      "executionRef": "make-1"
    },
    "checker": {
      "keyFingerprint": "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
      "executor": "executor-b",
      "vendor": "vendor-b",
      "model": "model-b"
    },
    "policy": "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
    "floor": {
      "completion": "pass",
      "independence": "pass",
      "safety": "notApplicable",
      "antiGaming": "pass",
      "scope": "pass",
      "termination": "pass",
      "consequentialAction": "pass"
    },
    "vendorDiverse": true,
    "verdict": "PASSED",
    "issuedAt": "2026-11-02T12:00:00Z",
    "signals": {
      "humanMinutes": null,
      "gateBounces": 0,
      "gateCacheHits": 1,
      "interpreterDisagreements": 0
    }
  }
}
```

## Full envelope example

This envelope carries a complete Statement with empty gate, review, and requirement arrays.
Its signature is illustrative armor. It demonstrates transport shape, not signature verification.

```json
{
  "payloadType": "application/vnd.in-toto+json",
  "payload": "eyJfdHlwZSI6Imh0dHBzOi8vaW4tdG90by5pby9TdGF0ZW1lbnQvdjEiLCJzdWJqZWN0IjpbeyJuYW1lIjoiY2xvc3VyZSIsImRpZ2VzdCI6eyJzaGEyNTYiOiJhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhIn19XSwicHJlZGljYXRlVHlwZSI6Imh0dHBzOi8vZ2l0aHViLmNvbS8zbGk3YWxha2kvbWludC9yZWNlaXB0L3YwIiwicHJlZGljYXRlIjp7InJlY2VpcHRJZCI6InNoYTI1NjpkZGFlOThkMWU0NGVkOWJmNTUwODliOWNkOGY1NzNjNTQzM2I1NjM1NmU2YzM3YmI4YzY3ODcxNjkxNWVkN2UzIiwicmVwbyI6IjEyM2U0NTY3LWU4OWItNDJkMy1hNDU2LTQyNjYxNDE3NDAwMCIsImJhc2UiOiIxMTExMTExMTExMTExMTExMTExMTExMTExMTExMTExMTExMTExMTExIiwidW5pdCI6eyJpZCI6ImZvcm1hdHMvY2hlY2staW5wdXQiLCJtYW5pZmVzdERpZ2VzdCI6InNoYTI1NjpkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkIn0sImF0dGVtcHQiOnsiaWQiOiJtYWtlci0xIiwiYmFzZWxpbmVEaWdlc3QiOiJzaGEyNTY6ZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZWVlZSIsIm91dGNvbWUiOiJkb25lLXZlcmlmaWVkIn0sImNhbmRpZGF0ZVRyZWUiOiIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyIiwiZ3JhZGVkVHJlZSI6IjMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMzMiLCJyZXF1aXJlbWVudHMiOltdLCJjb250cmFjdCI6InNoYTI1NjpiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiIiwiZ2F0ZXMiOltdLCJyZXZpZXdzIjpbXSwibWFrZXIiOnsiZXhlY3V0b3IiOiJleGVjdXRvci1hIiwidmVuZG9yIjoidmVuZG9yLWEiLCJtb2RlbCI6Im1vZGVsLWEiLCJsb2NhbGl0eSI6InJlbW90ZSIsImV4ZWN1dGlvblJlZiI6Im1ha2UtMSJ9LCJjaGVja2VyIjp7ImtleUZpbmdlcnByaW50IjoiU0hBMjU2OkFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUEiLCJleGVjdXRvciI6ImV4ZWN1dG9yLWIiLCJ2ZW5kb3IiOiJ2ZW5kb3ItYiIsIm1vZGVsIjoibW9kZWwtYiJ9LCJwb2xpY3kiOiJzaGEyNTY6Y2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjYyIsImZsb29yIjp7ImNvbXBsZXRpb24iOiJwYXNzIiwiaW5kZXBlbmRlbmNlIjoicGFzcyIsInNhZmV0eSI6Im5vdEFwcGxpY2FibGUiLCJhbnRpR2FtaW5nIjoicGFzcyIsInNjb3BlIjoicGFzcyIsInRlcm1pbmF0aW9uIjoicGFzcyIsImNvbnNlcXVlbnRpYWxBY3Rpb24iOiJwYXNzIn0sInZlbmRvckRpdmVyc2UiOnRydWUsInZlcmRpY3QiOiJQQVNTRUQiLCJpc3N1ZWRBdCI6IjIwMjYtMTEtMDJUMTI6MDA6MDBaIn19",
  "signatures": [
    {
      "sig": "LS0tLS1CRUdJTiBTU0ggU0lHTkFUVVJFLS0tLS0KVTFOSVUwbEgKLS0tLS1FTkQgU1NIIFNJR05BVFVSRS0tLS0tCg=="
    }
  ]
}
```

## Changelog

### 0.1

Initial receipt Statement and companion DSSE envelope contracts, schemas, and fixtures.
