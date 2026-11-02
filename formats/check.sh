#!/bin/sh
# Run from the repository root. Success is silent.
set -eu

fail() {
    printf 'mismatch: %s\n' "$*" >&2
    exit 1
}

set -- formats/schemas/*.schema.json
[ -f "$1" ] || fail 'no schemas found under formats/schemas'
invalid_count=0
for fixture in formats/fixtures/valid/*.json formats/fixtures/invalid/*.json; do
    [ -f "$fixture" ] || continue
    filename=${fixture##*/}
    schema=${filename%%--*}
    case "$filename" in
        "$schema"--?*.json) ;;
        *) fail "$fixture has no schema--name label" ;;
    esac
    [ -f "formats/schemas/$schema.schema.json" ] || fail "$fixture has no schema"
    case "$fixture" in
        */invalid/*) invalid_count=$((invalid_count + 1)) ;;
    esac
done
[ "$invalid_count" -le 50 ] || fail "$invalid_count invalid fixtures exceed total cap 50"

for schemafile in formats/schemas/*.schema.json; do
    schema=${schemafile##*/}
    schema=${schema%.schema.json}
    doc=formats/$schema.md
    heading='## Validation rules'
    case "$schema" in
        receipt-v1) heading='## Statement validation rules' ;;
        dsse-envelope-v1)
            doc=formats/receipt-v1.md
            heading='### Envelope validation rules'
            ;;
    esac
    [ -f "$doc" ] || fail "$schemafile has no rule document $doc"
    for label in valid invalid; do
        set -- formats/fixtures/"$label"/"$schema"--*.json
        [ -f "$1" ] || fail "$schemafile has no $label fixture"
    done
    set -- formats/fixtures/valid/"$schema"--*.json formats/fixtures/invalid/"$schema"--*.json
    awk -v schema="$schema" -v heading="$heading" '
        BEGIN {
            for (i = 2; i < ARGC; i++) {
                fixture = ARGV[i]
                delete ARGV[i]
                if (fixture !~ /\/invalid\//) continue
                count++
                name = fixture
                sub(/^.*\//, "", name)
                if (name !~ ("^" schema "--r[1-9][0-9]*-[a-z0-9]+(-[a-z0-9]+)*[.]json$")) {
                    print "mismatch: " fixture " must use schema--r<N>-slug.json"
                    failed = 1
                    continue
                }
                rule = name
                sub(/^.*--/, "", rule)
                sub(/-.*/, "", rule)
                covered[rule] = 1
                fixture_rule[fixture] = rule
            }
        }
        /^#/ { active = ($0 == heading) }
        active && /^[0-9]+\. / {
            rule = "r" $1
            sub(/[.]$/, "", rule)
            rules[rule] = 1
            if (index($0, "(runtime)")) runtime[rule] = 1
        }
        END {
            if (count > 15) {
                print "mismatch: " schema " has " count " invalid fixtures, exceeding cap 15"
                failed = 1
            }
            for (rule in rules) {
                found = 1
                if (!(rule in runtime) && !(rule in covered)) {
                    print "mismatch: " schema " rule " rule " has no invalid fixture"
                    failed = 1
                }
            }
            if (!found) {
                print "mismatch: " schema " has no numbered rules under " heading
                failed = 1
            }
            for (fixture in fixture_rule) {
                rule = fixture_rule[fixture]
                if (!(rule in rules)) {
                    print "mismatch: " fixture " names absent rule " rule
                    failed = 1
                }
            }
            exit failed
        }
    ' "$doc" "$@" || exit 1
done

work=$(mktemp -d "${TMPDIR:-/tmp}/mint-formats-check.XXXXXX")
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM

# Probe writes because sandbox permissions can disagree with test -w.
cache_dir=$(uv cache dir)
tool_dir=$(uv tool dir)
writable=1
for directory in "$cache_dir" "$tool_dir"; do
    if mkdir -p "$directory" 2>/dev/null && probe=$(mktemp "$directory/mint-formats.XXXXXX" 2>/dev/null); then
        rm "$probe"
    else
        writable=0
    fi
done
if [ "$writable" -eq 0 ]; then
    fallback=${TMPDIR:-/tmp}/mint-formats-uv
    if [ ! -f "$fallback/ready" ]; then
        mkdir -p "$fallback/cache" "$fallback/tools"
        # Copy mutable metadata, reusing archives instead of copying unrelated tools.
        for metadata in "$cache_dir"/environments-v* "$cache_dir"/interpreter-v* \
            "$cache_dir"/simple-v* "$cache_dir"/wheels-v*; do
            [ ! -d "$metadata" ] || cp -R "$metadata" "$fallback/cache/"
        done
        for bucket in "$cache_dir"/archive-v*; do
            [ -d "$bucket" ] || continue
            destination=$fallback/cache/${bucket##*/}
            mkdir -p "$destination"
            for archive in "$bucket"/*; do
                target=$destination/${archive##*/}
                [ -e "$target" ] || ln -s "$archive" "$target"
            done
        done
        if [ -d "$tool_dir/check-jsonschema" ]; then
            cp -R "$tool_dir/check-jsonschema" "$fallback/tools/"
        fi
        touch "$fallback/ready"
    fi
    UV_CACHE_DIR=$fallback/cache
    UV_TOOL_DIR=$fallback/tools
    UV_OFFLINE=1
    export UV_CACHE_DIR UV_TOOL_DIR UV_OFFLINE
fi

status=0
for schemafile in formats/schemas/*.schema.json; do
    schema=${schemafile##*/}
    schema=${schema%.schema.json}
    set -- formats/fixtures/valid/"$schema"--*.json formats/fixtures/invalid/"$schema"--*.json
    result=0
    uvx --from 'check-jsonschema==0.39.0' check-jsonschema --output-format json \
        --schemafile "$schemafile" "$@" > "$work/result.json" 2> "$work/error" || result=$?
    # A failed validator or unparsable instance is not an expected schema rejection.
    if [ "$result" -gt 1 ] || ! jq -e '
        (.status == "ok" or .status == "fail")
        and (.errors | type == "array") and (.parse_errors | type == "array")
    ' "$work/result.json" >/dev/null 2>&1; then
        cat "$work/error" >&2
        fail "validator failed for $schemafile"
    fi
    jq -r --args '
        . as $report
        | ($report.parse_errors[] | "mismatch: \(.filename) could not be parsed"),
          ($ARGS.positional[] as $file
           | any($report.errors[]; .filename == $file) as $invalid
           | if ($file | contains("/invalid/")) then
                 if $invalid then empty else "mismatch: \($file) expected invalid, got valid" end
             else
                 if $invalid then "mismatch: \($file) expected valid, got invalid" else empty end
             end)
    ' "$@" < "$work/result.json" > "$work/mismatches"
    if [ -s "$work/mismatches" ]; then
        cat "$work/mismatches"
        status=1
    fi
done
exit "$status"
