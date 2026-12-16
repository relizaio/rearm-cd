#!/bin/bash
# Tests of the ReARM CD chart (TPF-345, child 4):
#
#   bash deploy/rearm-cd-helm/tests/run.sh
#
# The first test reads the chart's committed files as text and needs no Helm:
# templates/NOTES.txt reads no value but the three of the role template and
# holds no function that can refuse, its pointer has a target in the README,
# and the defaults that make the cluster-wide form are unchanged (T-4252). The
# others render the chart with real Helm, the program named by HELM (the CI job
# uses helm 4.3.2, the version the agent ships):
#
#   helm install rearm-cd <chart> --namespace rearm-cd --dry-run=client --values <case file>
#
# which reaches no cluster and no network, and prints the manifests and then,
# after a line NOTES:, the notes. A case passes on Helm's exit status, on the
# notes compared whole with a literal of this script, and on whole lines of
# the manifests compared from their first column: the notes name the form the
# role template made (T-4253 to T-4255), and the value argoNamespace reaches
# the pod (T-4256). When HELM names no program that can be started, the
# script fails. Ends with status 1 when a test failed.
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

say "helm: $("$helm" version --short 2>&1)"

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
