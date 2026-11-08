# mint formats v0

These files define three wire contracts. Any tool can implement them without the mint binary.
They do not change the CLI's current storage structs or serialization.

> **Status: draft (v0).** These formats are designed for signed, portable receipts. The mint CLI does not emit them yet; today it writes its own unsigned receipts to its state directory. v0 may change incompatibly. v1 is cut, and frozen under the versioning rules below, when mint first emits a signed receipt.

| Format | Purpose | Specification | Schema |
| --- | --- | --- | --- |
| Unit manifest | One atomic unit's goal, acceptance, scope, and evidence contract. | [unit-manifest-v0.md](unit-manifest-v0.md) | [unit-manifest-v0.schema.json](schemas/unit-manifest-v0.schema.json) |
| Receipt | A signed completion claim about one input closure. | [receipt-v0.md](receipt-v0.md) | [receipt-v0.schema.json](schemas/receipt-v0.schema.json) and [dsse-envelope-v0.schema.json](schemas/dsse-envelope-v0.schema.json) |
| Claim | A driver's time-limited claim and fencing token for one subject. | [claim-v0.md](claim-v0.md) | [claim-v0.schema.json](schemas/claim-v0.schema.json) |

The receipt schema validates the decoded in-toto Statement, not the DSSE envelope.
Envelope validation, payload validation, and signature verification are separate operations.
The format boundary follows [mint's principles](../docs/principles.md): drivers organize work, while mint certifies completion.

## Versioning

The v0 line is a draft and may break freely: any v0 field, constant, or file name can change incompatibly.
The rules in this section apply from v1 on.

Each format starts at revision 0.1. File names carry the major version.
Adding an OPTIONAL field is a minor change. Record it in that format's changelog section.
Keep the major file name and any `schemaVersion` constant unchanged for a minor change.
The receipt document also records changes to its companion envelope schema.

Removing, renaming, or retyping a field requires a new major version.
Adding a REQUIRED field also requires a new major version.
Create new file names, such as `receipt-v2.md` and `receipt-v2.schema.json`.
Keep the old major available for existing consumers.

All object schemas use `additionalProperties: false`.
An older minor schema rejects an optional field introduced by a newer minor schema.
Producers must check consumer support before emitting that field. Update validators when adopting a minor revision.

## Shared values

| Value | Required syntax |
| --- | --- |
| Digest | `^sha256:[0-9a-f]{64}$` |
| Git object id | `^([0-9a-f]{40}|[0-9a-f]{64})$` |
| Slug | `^[a-z0-9]+(-[a-z0-9]+)*$` |
| Qualified id | `^[a-z0-9]+(-[a-z0-9]+)*(/[a-z0-9]+(-[a-z0-9]+)*)+$` |
| Repository UUID | RFC 9562 lowercase textual form: eight, four, four, four, and twelve hexadecimal digits, separated by hyphens. |
| Time | RFC 3339 string, checked with `format: date-time`. |

An id described as a slug or qualified id accepts one or more slug segments.
A qualified id requires at least two segments. A non-empty string has at least one character.
Globs are non-empty strings. The schemas check their shape, not their matching behavior.
Use a validator with date-time format checks enabled.

## Fixtures and checks

Run from the repository root:

```sh
sh formats/check.sh
```

The checker runs `check-jsonschema` 0.39.0 through `uvx`, once per schema, with JSON output.
It uses `jq` to require no errors for every valid fixture and at least one schema error for every invalid fixture.
Parse errors and validator failures fail the check rather than count as expected rejections.
It prints one line per mismatch and returns 1 if any mismatch exists. Success is silent and returns 0.
Install `uv` and `jq` before running it. The checker uses the normal UV cache and tool directories when writable.
If a write probe fails, it copies mutable cache metadata under `$TMPDIR` (or `/tmp`), reuses cached package archives,
and runs offline with writable cache and tool directories there. This fallback requires the pinned validator and its dependencies to be cached.

Valid fixture paths remain `fixtures/valid/<schema>--<name>.json`.
Invalid fixture paths are `fixtures/invalid/<schema>--r<N>-<what>.json`.
`<schema>` is the schema file name without `.schema.json`; `<what>` is a short lowercase hyphenated slug.
`N` names a numbered rule in that schema's validation-rule list.
For example, `receipt-v0--r4-passed-without-done.json` tests Statement rule 4.
The envelope schema uses "Envelope validation rules" in [receipt-v0.md](receipt-v0.md#envelope-validation-rules).
The receipt schema uses that document's "Statement validation rules"; the other schemas use their own documents' "Validation rules".

Keep at most 15 invalid fixtures per schema and 50 invalid fixtures total.
A rule bundling generic checks gets at most three representative fixtures, such as missing top-level and nested fields and an unknown field.
Cover distinct format conditions individually, including enums, constants, judged-reference requirements and prohibitions, and PASSED cross-field conditions.
Within the receipt's 15-fixture cap, sample its generic enum and constant checks while keeping a separate fixture for all ten PASSED conditions.
Start every invalid fixture from an existing valid fixture and change exactly one thing so it fails only for its named reason.
Split coarse numbered rules when necessary without changing their meaning or field definitions.

Every numbered schema rule must have an invalid fixture, and every invalid fixture must name an existing rule.
Mark rules requiring runtime checks with the literal text `(runtime)` on the numbered rule's line; those rules need no invalid fixture.
Missing schemas, malformed labels, missing fixture classes, cap violations, and rule parity mismatches all fail the checker.

Valid means schema-valid. It does not establish signature validity, current authorization, expiry, or global exclusivity.
Signature examples contain illustrative armor, not usable signatures.
Fixtures test documented format rules rather than repeat every JSON Schema keyword for every field.
Runtime rules need verification or external state and are described separately in each specification.
