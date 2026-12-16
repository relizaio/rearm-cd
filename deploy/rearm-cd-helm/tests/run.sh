#!/bin/bash
# Tests of the ReARM CD chart (TPF-383 and TPF-345, child 4):
#
#   bash deploy/rearm-cd-helm/tests/run.sh
#
# TPF-383. The first three read the chart's committed files as text and need
# no Helm: the value strictImages and the line that hands it to the pod
# (T-5202); the rule that every value of a manifest template is written
# through quote, as the whole value of its key (T-5252; templates/NOTES.txt
# renders no manifest, so the rule does not read it: T-4252 covers it); and
# that the rule refuses each of the fourteen near misses in
# tests/refused-lines.txt (T-5253). Two render the chart with real Helm, the
# program named by HELM (the CI job uses helm 4.3.2, the version the agent
# ships):
#
#   helm template rearm-cd <chart> --namespace rearm-cd --values <case file>
#
# which reaches no cluster and no network: the plain values, each written as
# one quoted text (T-5254), and hostile values, each a plain value with a line
# break and a line of YAML, which add no line, no key and no object (T-5255).
#
# TPF-345, child 4. T-4252 reads the chart's files as text: templates/NOTES.txt
# reads no value but the three of the role template and holds no function that
# can refuse, its pointer has a target in the README, and the defaults that
# make the cluster-wide form are unchanged. The others render the chart with
#
#   helm install rearm-cd <chart> --namespace rearm-cd --dry-run=client --values <case file>
#
# which reaches no cluster and no network, and prints the manifests and then,
# after a line NOTES:, the notes. A case passes on Helm's exit status, on the
# notes compared whole with a literal of this script, and on whole lines of
# the manifests compared from their first column: the notes name the form the
# role template made (T-4253 to T-4255), and the value argoNamespace reaches
# the pod (T-4256).
#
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

# TPF-366: the chart's own default adopts only what the agent knows (KNOWN),
# and the setting reaches the pod under the name the agent reads. No Helm.
begin "TPF-366 the value adoptObjects is KNOWN by default and reaches the pod as ADOPT_OBJECTS"
values="$chart/values.yaml"
template="$chart/templates/rearm-cd.yaml"
n=$(grep -c -x -F -- 'adoptObjects: KNOWN' "$values")
[ "$n" = 1 ] || fail "values.yaml has $n lines 'adoptObjects: KNOWN'"
got=$(next_line "$template" '- name: ADOPT_OBJECTS')
[ "$got" = 'value: {{ .Values.adoptObjects | quote }}' ] || fail "the line after ADOPT_OBJECTS is '$got'"
finish

# T-5252: every value of every template is written through quote.
begin "T-5252 every template writes each value through quote, as the whole value of its key"
files=0
total=0
for f in "$chart"/templates/*; do
    case $(basename "$f") in
        _* | NOTES.txt) continue ;;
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

# render_template NAME FILE [HELM ARGUMENT...]: renders the chart with the case
# file through helm template.
render_template() {
    local out=$work/$1.out err=$work/$1.err
    shift
    local values=$1
    shift
    "$helm" template rearm-cd "$chart" --namespace rearm-cd --values "$values" "$@" > "$out" 2> "$err"
}

# T-5254: the plain values, each one quoted text at its place.
begin "T-5254 plain values render as one quoted text each"
if render_template plain "$here/values-plain.yaml"; then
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
if ! render_template plainmore "$here/values-plain.yaml" "${plain_more[@]}"; then
    fail "helm ended with status $? for the plain case: $(head -c 400 "$work/plainmore.err")"
elif ! render_template hostile "$here/values-hostile.yaml"; then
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

# column_lines FILE TEXT: how many lines of the file are exactly TEXT, from
# the first column, so that kind: ClusterRole does not match the indented
# line of a binding's reference.
column_lines() {
    grep -c -x -F -- "$2" "$1"
}

expect_column_lines() {   # expect_column_lines FILE N TEXT
    local got
    got=$(column_lines "$1" "$3")
    [ "$got" = "$2" ] || fail "expected $2 lines '$3' from the first column, found $got"
}

# after_line FILE TEXT: the line after the one line that is TEXT, leading and
# trailing blanks aside, without its leading blanks.
after_line() {
    sed -e 's/^[[:blank:]]*//' -e 's/[[:blank:]]*$//' "$1" | grep -x -F -A1 -- "$2" | sed -n 2p
}

# The notes of each form (templates/NOTES.txt), each with the closing lines.
closing='What works in each form: README, "RBAC Configuration"
https://github.com/relizaio/rearm-cd#rbac-configuration'
notes_cluster_wide="ReARM CD is installed cluster-wide (the chart's default).
It may act on every object of the cluster.
Where its limits fit, we recommend the namespace-scoped install (rbac.namespaces).
$closing"
notes_namespaced() {   # notes_namespaced LIST-LINE
    printf '%s\n%s\n%s\n%s\n%s\n%s\n%s' \
        'ReARM CD is installed namespace-scoped. It may act in these namespaces only:' \
        "$1" \
        'By itself it cannot create namespaces or install charts that hold cluster-wide objects.' \
        "With mode EXISTING_ARGO, Argo CD applies ReARM CD's Applications with Argo CD's own rights." \
        'Upgrades of ReARM CD from ReARM do not apply in this form: use helm upgrade.' \
        'Reading the sealing certificate needs deploy/sealed-secrets-rbac.yaml, applied once.' \
        "$closing"
}
notes_own_roles() {   # notes_own_roles SERVICE-ACCOUNT
    printf '%s\n%s\n%s\n%s' \
        "ReARM CD is installed without the chart's cluster-wide role or its binding." \
        "What its service account $1 may do" \
        'is decided by the roles bound to it.' \
        "$closing"
}

# T-4252: the notes read no value a secret could be in, their pointer has a
# target, and the default does not change. No Helm.
begin "T-4252 the notes read only the role values, point at a heading that is there, and the defaults stay"
notes="$chart/templates/NOTES.txt"
values="$chart/values.yaml"
readme="$chart/../../README.md"
if [ ! -f "$notes" ]; then
    fail "templates/NOTES.txt is missing"
else
    n=$(LC_ALL=C tr -d '\n\040-\176' < "$notes" | wc -c)
    [ "$n" = 0 ] || fail "NOTES.txt holds $n bytes that are neither printable ASCII nor a line feed"
    LC_ALL=C grep -o -E '\.Values(\.[A-Za-z0-9_]+)*' "$notes" | sort -u > "$work/values-named"
    while IFS= read -r v; do
        case $v in
            .Values.rbac.namespaces | .Values.rbac.createClusterRole | .Values.rbac.createClusterRoleBinding) ;;
            *) fail "NOTES.txt names $v" ;;
        esac
    done < "$work/values-named"
    [ -s "$work/values-named" ] || fail "NOTES.txt names no value"
    for word in required fail lookup tpl; do
        n=$(grep -c -w -F -- "$word" "$notes")
        [ "$n" = 0 ] || fail "NOTES.txt holds the word $word on $n lines"
    done
    expect_column_lines "$notes" 1 'https://github.com/relizaio/rearm-cd#rbac-configuration'
fi
if [ ! -f "$readme" ]; then
    fail "README.md is missing at $readme"
else
    expect_column_lines "$readme" 1 '## RBAC Configuration'
fi
expect_column_lines "$values" 1 '  createClusterRole: true'
expect_column_lines "$values" 1 '  createClusterRoleBinding: true'
expect_column_lines "$values" 1 '  # namespaces: []'
finish

# render NAME CASE-FILE-TEXT: renders the chart with the case file and splits
# Helm's output into $work/NAME.manifests (before the line NOTES:) and
# $work/NAME.notes (after it). Returns Helm's exit status.
render() {
    local name=$1 status
    printf '%s\n' "$2" > "$work/$name.values.yaml"
    "$helm" install rearm-cd "$chart" --namespace rearm-cd --dry-run=client \
        --values "$work/$name.values.yaml" > "$work/$name.out" 2> "$work/$name.err"
    status=$?
    sed -n '/^NOTES:$/q;p' "$work/$name.out" > "$work/$name.manifests"
    sed -n '/^NOTES:$/,$p' "$work/$name.out" | sed 1d > "$work/$name.notes"
    return "$status"
}

# expect_notes NAME TEXT: the notes are exactly TEXT, Helm's last line break
# aside.
expect_notes() {
    local got
    got=$(cat "$work/$1.notes")
    [ "$got" = "$2" ] || fail "the notes of $1 are:
$got
--- wanted:
$2"
}

# render_ok NAME CASE-FILE-TEXT: render, and fail the test on a status other
# than 0.
render_ok() {
    local status=0
    render "$1" "$2" || status=$?
    [ "$status" = 0 ] && return 0
    fail "helm ended with status $status for $1: $(head -c 400 "$work/$1.err")"
    return 1
}

# T-4253: the default form is named, and is what it was.
begin "T-4253 default values: the cluster-wide notes, one ClusterRole and one ClusterRoleBinding"
if render_ok default '{}'; then
    expect_notes default "$notes_cluster_wide"
    expect_column_lines "$work/default.manifests" 1 'kind: ClusterRole'
    expect_column_lines "$work/default.manifests" 1 'kind: ClusterRoleBinding'
fi
finish

# T-4254: the namespace-scoped form is named with its list; an empty list is
# the default form, as in the role template.
begin "T-4254 rbac.namespaces: the namespace-scoped notes with the list; an empty list is the default form"
if render_ok two 'rbac:
  namespaces:
    - rearm-cd
    - ns-a'; then
    expect_notes two "$(notes_namespaced 'rearm-cd, ns-a')"
    expect_column_lines "$work/two.manifests" 0 'kind: ClusterRole'
    expect_column_lines "$work/two.manifests" 0 'kind: ClusterRoleBinding'
    expect_column_lines "$work/two.manifests" 2 'kind: Role'
fi
if render_ok one 'rbac:
  namespaces:
    - rearm-cd'; then
    expect_notes one "$(notes_namespaced 'rearm-cd')"
fi
if render_ok empty 'rbac:
  namespaces: []'; then
    expect_notes empty "$notes_cluster_wide"
fi
finish

# T-4255: never "cluster-wide" for an install whose role or binding the chart
# did not make; a list decides before the switches, as in the role template.
begin "T-4255 a create switch false: the notes of roles bound by others; a list decides first"
if render_ok norole 'rbac:
  createClusterRole: false'; then
    expect_notes norole "$(notes_own_roles 'rearm-cd-rearm-cd-rearm-cd')"
fi
if render_ok nobinding 'rbac:
  createClusterRoleBinding: false'; then
    expect_notes nobinding "$(notes_own_roles 'rearm-cd-rearm-cd-rearm-cd')"
fi
if render_ok ownsa 'rbac:
  createClusterRole: false
  createClusterRoleBinding: false
  serviceAccountName: my-sa'; then
    expect_notes ownsa "$(notes_own_roles 'my-sa')"
fi
if render_ok bothlist 'rbac:
  createClusterRole: false
  createClusterRoleBinding: false
  namespaces:
    - rearm-cd'; then
    expect_notes bothlist "$(notes_namespaced 'rearm-cd')"
fi
finish

# T-4256: child 1's variable reaches the pod.
begin "T-4256 argoNamespace reaches the pod as ARGO_NAMESPACE"
if render_ok argo 'mode: EXISTING_ARGO
argoNamespace: gitops'; then
    got=$(after_line "$work/argo.manifests" '- name: ARGO_NAMESPACE')
    [ "$got" = 'value: "gitops"' ] || fail "with argoNamespace gitops the line after ARGO_NAMESPACE is '$got'"
fi
if render_ok argodefault '{}'; then
    got=$(after_line "$work/argodefault.manifests" '- name: ARGO_NAMESPACE')
    [ "$got" = 'value: ""' ] || fail "with default values the line after ARGO_NAMESPACE is '$got'"
fi
finish

say "$tests tests, $failures failed"
[ "$failures" = 0 ]
