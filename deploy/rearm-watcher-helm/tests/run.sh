#!/bin/bash
# Tests of the watcher's chart. Each case renders the chart with helm template
# and looks at the exit status and at exact lines of the output:
#
#   bash deploy/rearm-watcher-helm/tests/run.sh
#
# HELM names the helm binary (default: helm on PATH); the CI job uses helm 4.3.2,
# the version the agent ships. Every case renders
#
#   helm template rearm-watcher <chart> --namespace rearm-cd --values <case file>
#
# with a case file written here (JSON, which helm reads as YAML), except the
# agent's file, cases/agent-values.json, which is exactly the file ReARM CD
# writes for the namespaces ns-a and ns-b. Lines that hold the chart's own
# version are never compared, because a workflow changes them. No value used
# here does anything when it is run. Ends with status 1 when a case failed.
set -u

here=$(cd "$(dirname "$0")" && pwd)
chart=$(dirname "$here")
helm=${HELM:-helm}
release_namespace=rearm-cd
uri=https://rearm.example.com

work=$(mktemp -d "${TMPDIR:-/tmp}/watcher-chart-tests.XXXXXX") || exit 1
trap 'rm -rf "$work"' EXIT
trap 'exit 1' INT TERM

failures=0
cases=0
case_name=
say() { printf 'chart-test: %s\n' "$*"; }
fail() { say "FAILED: $case_name: $*"; failures=$((failures + 1)); }

repeat() {   # repeat TEXT N
    local out="" i
    for ((i = 0; i < $2; i++)); do out+="$1"; done
    printf '%s' "$out"
}

# render NAME VALUES-JSON [HELM ARGUMENT...]: writes the case file and renders
# the chart with it. Sets status, and leaves the output in $out and helm's
# messages in $err.
render() {
    case_name=$1
    cases=$((cases + 1))
    local values="$work/case-$cases.json"
    printf '%s\n' "$2" > "$values"
    shift 2
    render_file "$values" "$@"
}

# render_file VALUES-FILE [HELM ARGUMENT...]: as render, with a given case file.
render_file() {
    local values=$1
    shift
    out="$work/out-$cases"
    err="$work/err-$cases"
    local namespace=$release_namespace
    if [ "$#" -ge 2 ] && [ "$1" = "--namespace" ]; then
        namespace=$2
        shift 2
    fi
    "$helm" template rearm-watcher "$chart" --namespace "$namespace" --values "$values" "$@" > "$out" 2> "$err"
    status=$?
}

# lines TEXT: how many lines of the output are exactly TEXT, leading and
# trailing blanks aside.
lines() {
    sed -e 's/^[[:blank:]]*//' -e 's/[[:blank:]]*$//' "$out" | grep -c -x -F -- "$1"
}

expect_lines() {   # expect_lines N TEXT
    local got
    got=$(lines "$2")
    [ "$got" = "$1" ] || fail "expected $1 lines '$2', found $got"
}

# objects KIND: how many objects of that kind were rendered (the line kind: at
# the start of a line; a roleRef's kind is indented).
objects() {
    grep -c -x -F -- "kind: $1" "$out"
}

expect_kinds() {   # expect_kinds ROLES ROLEBINDINGS CLUSTERROLES CLUSTERROLEBINDINGS DEPLOYMENTS
    local kind want got
    for kind in Role RoleBinding ClusterRole ClusterRoleBinding Deployment; do
        want=$1
        shift
        got=$(objects "$kind")
        [ "$got" = "$want" ] || fail "expected $want objects of kind $kind, found $got"
    done
}

expect_ok() {
    [ "$status" = 0 ] || fail "helm ended with status $status: $(head -c 400 "$err")"
}

# expect_refused KEY: helm refused the values, its message names KEY, and
# nothing was rendered.
expect_refused() {
    if [ "$status" = 0 ]; then
        fail "helm accepted the values"
        return
    fi
    grep -q -F -- "'/$1'" "$err" || fail "the message does not name $1: $(head -c 400 "$err")"
    grep -q -F -- "values don't meet the specifications of the schema" "$err" \
        || fail "the message is not the schema's: $(head -c 400 "$err")"
    [ ! -s "$out" ] || fail "something was rendered"
}

say "helm: $("$helm" version --short 2>&1)"

# The chart's defaults and an address: the cluster-wide branch, as before.
render "defaults: cluster-wide" "{\"rearmUri\": \"$uri\"}"
expect_ok
expect_kinds 0 0 1 1 1
expect_lines 1 'value: "allnamespaces"'
expect_lines 1 'value: "default"'
expect_lines 1 "value: \"$uri\""
expect_lines 3 'name: "rearm-watcher-rearm-cd"'
expect_lines 1 'name: "rearm-watcher-deployment"'

# One Role and one RoleBinding per element, each namespace quoted.
render "two namespaces" "{\"rearmUri\": \"$uri\", \"namespace\": \"ns-a,ns-b\"}"
expect_ok
expect_kinds 2 2 0 0 1
expect_lines 2 'namespace: "ns-a"'
expect_lines 2 'namespace: "ns-b"'
expect_lines 1 'value: "ns-a,ns-b"'

# The empty list: no Role, no RoleBinding, still the Deployment.
render "empty list" "{\"rearmUri\": \"$uri\", \"namespace\": \"\"}"
expect_ok
expect_kinds 0 0 0 0 1
expect_lines 1 'value: ""'

# Texts that YAML would read as a number, a truth value or no value.
for text in 123 true null 1e3; do
    render "namespace text $text" "{\"rearmUri\": \"$uri\", \"namespace\": \"$text\"}"
    expect_ok
    expect_kinds 1 1 0 0 1
    expect_lines 2 "namespace: \"$text\""
    expect_lines 1 "value: \"$text\""
done

# The schema refuses a list that is not labels joined by commas.
long=$(repeat a 64)
for json in '"a b"' '"a;b"' '"A"' '"-x"' '"a.b"' "\"$long\"" '"ns-a\nns-b"' '"ns-a, ns-b"' '123'; do
    render "namespace refused: $json" "{\"rearmUri\": \"$uri\", \"namespace\": $json}"
    expect_refused namespace
done

# Empty elements are passed over.
render "namespace a,,b" "{\"rearmUri\": \"$uri\", \"namespace\": \"a,,b\"}"
expect_ok
expect_kinds 2 2 0 0 1
expect_lines 2 'namespace: "a"'
expect_lines 2 'namespace: "b"'
render "namespace a," "{\"rearmUri\": \"$uri\", \"namespace\": \"a,\"}"
expect_ok
expect_kinds 1 1 0 0 1
expect_lines 2 'namespace: "a"'

# A label of 63 characters is the longest the schema accepts.
long63=$(repeat a 63)
render "namespace of 63 characters" "{\"rearmUri\": \"$uri\", \"namespace\": \"ns-a,$long63\"}"
expect_ok
expect_kinds 2 2 0 0 1
expect_lines 2 "namespace: \"$long63\""

# The sender is one quoted text whatever it holds.
for sender in 'a b' 'a;b' '-x' 'a: b' 'a #b' '123' 'true'; do
    render "sender $sender" "{\"rearmUri\": \"$uri\", \"sender\": \"$sender\"}"
    expect_ok
    expect_lines 1 "value: \"$sender\""
    expect_kinds 0 0 1 1 1
done

# The schema refuses a sender over 193 characters, with a control character,
# or that is no text; 193 characters pass.
sender193=$(repeat s 193)
render "sender of 193 characters" "{\"rearmUri\": \"$uri\", \"sender\": \"$sender193\"}"
expect_ok
expect_lines 1 "value: \"$sender193\""
for json in "\"$(repeat s 194)\"" '"a\tb"' '"a\nb"' '123'; do
    render "sender refused: $json" "{\"rearmUri\": \"$uri\", \"sender\": $json}"
    expect_refused sender
done

# The address and the image are one quoted line each, whole.
render "address and image quoted" \
    '{"rearmUri": "https://rearm.example.com/a,b c#d", "image": {"repository": "registry.example.com/w:1,a b#c"}}'
expect_ok
expect_lines 1 'value: "https://rearm.example.com/a,b c#d"'
expect_lines 1 'image: "registry.example.com/w:1,a b#c"'

# enabled: false renders no object.
render "disabled" "{\"rearmUri\": \"$uri\", \"enabled\": false}"
expect_ok
n=$(grep -c '^kind:' "$out")
[ "$n" = 0 ] || fail "expected no object, found $n"

# The release's own namespace is quoted wherever it is written.
render "release namespace 123" "{\"rearmUri\": \"$uri\", \"namespace\": \"ns-a\"}" --namespace 123
expect_ok
expect_kinds 1 1 0 0 1
expect_lines 3 'namespace: "123"'
expect_lines 2 'namespace: "ns-a"'
n=$(grep -c -E '^[[:blank:]]*namespace:' "$out")
[ "$n" = 5 ] || fail "expected 5 lines with the key namespace, found $n"
n=$(grep -E '^[[:blank:]]*namespace:' "$out" | grep -c -v -E '^[[:blank:]]*namespace: "[^"]*"$')
[ "$n" = 0 ] || fail "$n lines with the key namespace hold an unquoted value"

# helm lint loads the chart and the schema.
case_name="helm lint"
cases=$((cases + 1))
lint_values="$work/lint.json"
printf '{"rearmUri": "%s"}\n' "$uri" > "$lint_values"
if ! "$helm" lint "$chart" --values "$lint_values" > "$work/lint-out" 2>&1; then
    fail "helm lint failed: $(head -c 400 "$work/lint-out")"
fi

# The file ReARM CD writes for the namespaces ns-a and ns-b, byte for byte.
case_name="the agent's values file"
cases=$((cases + 1))
render_file "$here/cases/agent-values.json"
expect_ok
expect_kinds 2 2 0 0 1
expect_lines 2 'namespace: "ns-a"'
expect_lines 2 'namespace: "ns-b"'
expect_lines 1 "value: \"$uri\""
expect_lines 1 'value: "ns-a,ns-b"'

say "$cases cases, $failures failed"
[ "$failures" = 0 ]
