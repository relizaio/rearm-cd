#!/bin/bash
# Tests of the ReARM CD chart (TPF-383):
#
#   bash deploy/rearm-cd-helm/tests/run.sh
#
# The first three read the chart's committed files as text and need no Helm:
# the value strictImages and the line that hands it to the pod (T-5202); the
# rule that every value of a template is written through quote, as the whole
# value of its key (T-5252); and that the rule refuses each of the fourteen
# near misses in tests/refused-lines.txt (T-5253). The last two render the
# chart with real Helm, the program named by HELM (the CI job uses helm 4.3.2,
# the version the agent ships):
#
#   helm template rearm-cd <chart> --namespace rearm-cd --values <case file>
#
# which reaches no cluster and no network: the plain values, each written as
# one quoted text (T-5254), and hostile values, each a plain value with a line
# break and a line of YAML, which add no line, no key and no object (T-5255).
# When HELM names no program that can be started, the script fails. No value
# used here does anything when it is run. Ends with status 1 when a test failed.
set -u

here=$(cd "$(dirname "$0")" && pwd)
chart=$(dirname "$here")
helm=${HELM:-helm}

work=$(mktemp -d "${TMPDIR:-/tmp}/rearm-cd-chart-tests.XXXXXX") || exit 1
trap 'rm -rf "$work"' EXIT
trap 'exit 1' INT TERM

failures=0
tests=0
test_name=
test_failed=0
say() { printf 'chart-test: %s\n' "$*"; }
fail() { say "FAILED: $test_name: $*"; test_failed=1; }
begin() { test_name=$1; test_failed=0; tests=$((tests + 1)); }
finish() {
    if [ "$test_failed" = 0 ]; then
        say "ok: $test_name"
    else
        failures=$((failures + 1))
    fi
}

# lines FILE TEXT: how many lines of the file are exactly TEXT, leading and
# trailing blanks aside.
lines() {
    sed -e 's/^[[:blank:]]*//' -e 's/[[:blank:]]*$//' "$1" | grep -c -x -F -- "$2"
}

expect_lines() {   # expect_lines FILE N TEXT
    local got
    got=$(lines "$1" "$3")
    [ "$got" = "$2" ] || fail "expected $2 lines '$3', found $got"
}

# next_line FILE TEXT: the line after the one line that is TEXT (blanks
# aside), without its leading blanks.
next_line() {
    sed -e 's/^[[:blank:]]*//' -e 's/[[:blank:]]*$//' "$1" | grep -x -F -A1 -- "$2" | sed -n 2p
}

# The rule of T-5252 for one line of a template. Kind (a): one control action
# alone on its line. Kind (b): a key, a colon, one blank and one action that
# hands a value to quote (or to b64enc and then quote), nothing after it.
# Kind (c): every action is exactly .Release.Name, .Release.Namespace or
# .Chart.Name.
control_re='^[[:blank:]]*\{\{-?[[:blank:]]*((if|range)[[:blank:]][^{}]*|else|end|\$[A-Za-z_][A-Za-z0-9_]*[[:blank:]]*:=[^{}]*)[[:blank:]]*-?\}\}[[:blank:]]*$'
value_x='(\$?\.Values(\.[A-Za-z0-9_]+)+|\$saName|\$relNamespace|\.|include "rearm-cd\.serviceAccountName" \.)'
quoted_re='^[[:blank:]]*(- )?[A-Za-z0-9._/-]+: \{\{ '"$value_x"' \| (b64enc \| )?quote \}\}$'

# line_kind LINE: prints a, b or c, or nothing when the line breaks the rule.
line_kind() {
    local line=$1 rest
    if printf '%s\n' "$line" | grep -q -E -- "$control_re"; then
        echo a
        return
    fi
    if printf '%s\n' "$line" | grep -q -E -- "$quoted_re"; then
        echo b
        return
    fi
    rest=${line//'{{ .Release.Name }}'/}
    rest=${rest//'{{ .Release.Namespace }}'/}
    rest=${rest//'{{ .Chart.Name }}'/}
    case $rest in
        *'{{'* | *'}}'*) ;;
        *) echo c ;;
    esac
}

# check_rule FILE: prints the number of every line that holds {{ and breaks
# the rule, one per line, and sets quoted to the number of kind (b) lines.
quoted=0
check_rule() {
    local n=0 line kind
    quoted=0
    while IFS= read -r line || [ -n "$line" ]; do
        n=$((n + 1))
        case $line in
            *'{{'*) ;;
            *) continue ;;
        esac
        kind=$(line_kind "$line")
        case $kind in
            b) quoted=$((quoted + 1)) ;;
            a | c) ;;
            *) echo "$n" ;;
        esac
    done < "$1"
}

say "helm: $("$helm" version --short 2>&1)"

# T-5202: the value and the variable that hands it to the pod.
begin "T-5202 the value strictImages reaches the pod, quoted"
values="$chart/values.yaml"
template="$chart/templates/rearm-cd.yaml"
n=$(grep -c -x -F -- 'strictImages: false' "$values")
[ "$n" = 1 ] || fail "values.yaml has $n lines 'strictImages: false'"
n=$(grep -c -E -- '^[[:blank:]]*- name: STRICT_IMAGES$' "$template")
[ "$n" = 1 ] || fail "the template has $n lines '- name: STRICT_IMAGES'"
force_name=$(grep -E -- '^[[:blank:]]*- name: HELM_FORCE_CONFLICTS$' "$template")
force_value=$(grep -E -A1 -- '^[[:blank:]]*- name: HELM_FORCE_CONFLICTS$' "$template" | sed -n 2p)
strict_name=$(grep -E -- '^[[:blank:]]*- name: STRICT_IMAGES$' "$template")
strict_value=$(grep -E -A1 -- '^[[:blank:]]*- name: STRICT_IMAGES$' "$template" | sed -n 2p)
[ "$strict_name" = "${force_name%%-*}- name: STRICT_IMAGES" ] || fail "the name line is not at the indentation of HELM_FORCE_CONFLICTS: '$strict_name'"
[ "$strict_value" = "${force_value%%value:*}value: {{ .Values.strictImages | quote }}" ] || fail "the value line is '$strict_value'"
finish

# T-5252: every value of every template is written through quote.
begin "T-5252 every template writes each value through quote, as the whole value of its key"
files=0
total=0
for f in "$chart"/templates/*; do
    case $(basename "$f") in
        _*) continue ;;
    esac
    files=$((files + 1))
    check_rule "$f" > "$work/bad"
    bad=$(cat "$work/bad")
    total=$((total + quoted))
    say "  $(basename "$f"): $quoted quoted values"
    for n in $bad; do
        fail "$(basename "$f") line $n: $(sed -n "${n}p" "$f")"
    done
done
[ "$files" -ge 3 ] || fail "read $files templates, fewer than 3"
[ "$total" -ge 35 ] || fail "found $total quoted values, fewer than 35"
finish

# T-5253: the rule refuses each near miss, and nothing else.
begin "T-5253 the rule refuses each of the fourteen near misses"
check_rule "$here/refused-lines.txt" > "$work/bad"
got=$(tr '\n' ' ' < "$work/bad")
want="1 2 3 4 5 6 7 8 9 10 11 12 13 14 "
[ "$got" = "$want" ] || fail "reported lines '$got', want '$want'"
finish

# render NAME FILE [HELM ARGUMENT...]: renders the chart with the case file.
render() {
    local out=$work/$1.out err=$work/$1.err
    shift
    local values=$1
    shift
    "$helm" template rearm-cd "$chart" --namespace rearm-cd --values "$values" "$@" > "$out" 2> "$err"
}

# T-5254: the plain values, each one quoted text at its place.
begin "T-5254 plain values render as one quoted text each"
if render plain "$here/values-plain.yaml"; then
    out=$work/plain.out
    expect_lines "$out" 1 "image: \"registry.example.com/library/rearm-cd-app:1.0.0@sha256:$(printf 'a%.0s' $(seq 64))\""
    expect_lines "$out" 1 'imagePullPolicy: "IfNotPresent"'
    expect_lines "$out" 1 'serviceAccount: "agent-sa"'
    expect_lines "$out" 1 'storage: "1G"'
    [ "$(next_line "$out" '- name: MODE')" = 'value: "STANDALONE"' ] || fail "MODE is not 'value: \"STANDALONE\"'"
    [ "$(next_line "$out" '- name: ARGO_HELM_VERSION')" = 'value: "6.6.0"' ] || fail "ARGO_HELM_VERSION is not 'value: \"6.6.0\"'"
    [ "$(next_line "$out" '- name: STRICT_IMAGES')" = 'value: "true"' ] || fail "STRICT_IMAGES is not 'value: \"true\"'"
    expect_lines "$out" 2 'namespace: "ns-a"'
    expect_lines "$out" 2 'namespace: "ns-b"'
    expect_lines "$out" 0 'kind: ClusterRole'
else
    fail "helm ended with status $?: $(head -c 400 "$work/plain.err")"
fi
finish

# T-5255: hostile values add no line, no key and no object.
begin "T-5255 a line break, a separator, a quote or a backslash in a value adds nothing"
plain_more=(
    --set-string 'watcherImage=registry.example.com/library/rearm-watcher-app:1.0.0'
    --set-string 'watcherHelmVersion=0.1.25'
    --set-string 'watcherHelmChart=oci://registry.example.com/library/rearm-watcher'
    --set-string 'backup.schedule=0 2 * * *'
    --set-string 'backup.awsRegion=ca-central-1'
    --set-string 'backup.prefix=rearm-cd-backup'
)
if ! render plainmore "$here/values-plain.yaml" "${plain_more[@]}"; then
    fail "helm ended with status $? for the plain case: $(head -c 400 "$work/plainmore.err")"
elif ! render hostile "$here/values-hostile.yaml"; then
    fail "helm ended with status $? for the hostile case: $(head -c 400 "$work/hostile.err")"
else
    plain_out=$work/plainmore.out
    hostile_out=$work/hostile.out
    a=$(wc -l < "$plain_out")
    b=$(wc -l < "$hostile_out")
    [ "$a" = "$b" ] || fail "the hostile output has $b lines, the plain one $a"
    a=$(grep -c -E '^kind:' "$plain_out")
    b=$(grep -c -E '^kind:' "$hostile_out")
    [ "$a" = "$b" ] || fail "the hostile output has $b lines kind:, the plain one $a"
    n=$(sed -e 's/^[[:blank:]]*//' -e 's/^- //' "$hostile_out" | grep -c -E '^(injected|command|kind: Injected)')
    [ "$n" = 0 ] || fail "$n lines begin with injected, command or kind: Injected"
    expect_lines "$hostile_out" 1 'imagePullPolicy: "IfNotPresent\n          command: [\"/bin/sh\", \"-c\", \"injected\"]"'
    expect_lines "$hostile_out" 1 'serviceAccount: "agent-sa\ninjected: yes"'
fi
finish

say "$tests tests, $failures failed"
[ "$failures" = 0 ]
