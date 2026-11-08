# Unit manifest v0

A unit manifest is mint's standalone contract for one atomic unit.
A driver supplies it. A definition tool can emit the same shape.
The schema is [unit-manifest-v0.schema.json](schemas/unit-manifest-v0.schema.json).
Shared lexical rules appear in [README.md](README.md#shared-values).

## Fields

All fields are required unless marked optional. Every object rejects unknown fields.
An optional array may be empty. `gates` is required but may be empty.

| Field | Meaning and shape |
| --- | --- |
| `schemaVersion` | Integer constant `0`. |
| `kind` | String constant `mint.unit-manifest`. |
| `id` | Unit id, a slug or qualified id. |
| `goal` | Non-empty description of the unit's intended result. |
| `acceptance` | Non-empty array of acceptance objects. |
| `requirements` | Optional array of requirement references. |
| `scope` | Non-empty array of non-empty globs describing files the unit may modify. |
| `closure` | Optional array of non-empty globs adding inputs to the closure. These may name shared libraries, generated-code sources, or gate configuration. |
| `protected` | Optional array of non-empty globs identifying protected files. |
| `prepare` | Optional string containing a preparation command. Empty strings are permitted. |
| `gates` | Array of named commands that supply verification evidence. |
| `reviews` | Optional array of review lens slugs. |
| `tier` | One of `chore`, `normal`, or `consequential`. |
| `contractVersion` | Integer constant `0`, identifying the unit contract version. |

### Acceptance objects

| Field | Meaning and shape |
| --- | --- |
| `acceptance[].id` | Slug identifying this acceptance criterion. |
| `acceptance[].ears` | Non-empty EARS requirement text. The schema does not parse EARS grammar. |
| `acceptance[].fit` | Object describing how the requirement's fitness is checked. |
| `fit.kind` | One of `test`, `property`, or `judged`. |
| `fit.criterion` | Non-empty description of the observable fitness criterion. |
| `fit.reference` | Required only for `judged`. Forbidden for `test` and `property`. |
| `reference.path` | String identifying the reference artifact's path. No non-empty constraint is imposed. |
| `reference.digest` | Digest identifying the reference artifact. |

### Requirements and gates

| Field | Meaning and shape |
| --- | --- |
| `requirements[].id` | Qualified requirement id. A bare slug is not sufficient. |
| `requirements[].fingerprint` | Digest identifying that requirement's content. |
| `gates[].name` | Slug naming the gate. |
| `gates[].command` | Non-empty command string. |

Gate names MUST be unique within the manifest.
The JSON Schema cannot enforce uniqueness by one property of an array item.
Consumers MUST check gate-name uniqueness separately. Whole-object uniqueness would not enforce this rule.

## Validation rules

1. Require the documented fields and types. Reject unknown fields on every object.
2. Enforce slug, qualified-id, and digest syntax on their respective fields.
3. Require non-empty `goal`, `ears`, `criterion`, gate commands, and globs. Require at least one acceptance item and scope glob.
4. Limit `tier` and `fit.kind` to their documented values.
5. Require `fit.reference` for `judged`. Forbid it for `test` and `property`. Validate both reference fields when present.
6. Require `schemaVersion` to equal `0`.
7. Require `contractVersion` to equal `0`.
8. Require `kind` to equal `mint.unit-manifest`.
9. (runtime) Require gate names to be unique within the manifest.

Rules 1 to 8 are schema checks. Rule 9 requires a separate semantic check.
No schema rule requires an optional array or the gate array to contain an item.

## Full example

```json
{
  "schemaVersion": 0,
  "kind": "mint.unit-manifest",
  "id": "formats/check-input",
  "goal": "Reject malformed input.",
  "acceptance": [
    {
      "id": "reject-empty",
      "ears": "WHEN input is empty, THE system SHALL reject it.",
      "fit": {
        "kind": "judged",
        "criterion": "The rejection explains which input is empty.",
        "reference": {
          "path": "tests/fixtures/rejection.txt",
          "digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
        }
      }
    }
  ],
  "requirements": [
    {
      "id": "input/reject-empty",
      "fingerprint": "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
    }
  ],
  "scope": [
    "src/input/**",
    "tests/input/**"
  ],
  "closure": [
    "shared/**",
    "gates/**"
  ],
  "protected": [
    "policy/**"
  ],
  "prepare": "sh gates/prepare.sh",
  "gates": [
    {
      "name": "input-tests",
      "command": "sh gates/input-tests.sh"
    }
  ],
  "reviews": [
    "adversarial"
  ],
  "tier": "normal",
  "contractVersion": 0
}
```

## Changelog

### 0.1

Initial unit manifest contract, schema, and fixtures.
