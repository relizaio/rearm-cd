#!/bin/bash
# Tests of the watcher's script, entrypoint.sh. The image build runs them (stage
# script-test of the Dockerfile) with the bash, jq and busybox the image ships,
# as the user the pod runs as:
#
#   bash /tests/run.sh
#
# Elsewhere, point WATCHER_SCRIPT at the script: WATCHER_SCRIPT=entrypoint.sh bash tests/run.sh
#
# Each case starts a fresh bash with a clean environment, reads the script into
# it (its guarded last line then starts nothing), points resources at a
# temporary directory, defines a function sleep that returns at once and calls
# one function of the script. kubectl and rearm are the stand-ins in stubs/,
# first on PATH: each call is appended to a log that the case reads back, so the
# real kubectl and the real rearm CLI are never started. jq, date, diff, mv and
# rm are the image's own. No value used here does anything when it is run.
set -u

here=$(cd "$(dirname "$0")" && pwd)
script=${WATCHER_SCRIPT:-/entrypoint.sh}
case "$script" in
    /*) ;;
    *) script="$PWD/$script" ;;
esac
stubs="$here/stubs"
stubs_run="$here/stubs-run"
fixtures="$here/fixtures"
base_path=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

work=$(mktemp -d "${TMPDIR:-/tmp}/watcher-tests.XXXXXX") || exit 1
trap 'rm -rf "$work"' EXIT
trap 'exit 1' INT TERM

failures=0
cases=0
case_name=
say() { printf 'script-test: %s\n' "$*"; }
fail() { say "FAILED: $case_name: $*"; failures=$((failures + 1)); }

# Golden values.
GOLDEN_URI=https://rearm.example.com
GOLDEN_KEY_ID=id-marker-1
GOLDEN_KEY=key-marker-1

# The two-byte letter e with an acute accent, and the shapes that hold a
# line break, a tab and the byte 0x7F, written as escapes so this file stays
# plain ASCII.
LETTER=$'\303\251'
NL=$'\n'
TAB=$'\t'
DEL=$'\177'

repeat() {   # repeat TEXT N
    local out="" i
    for ((i = 0; i < $2; i++)); do out+="$1"; done
    printf '%s' "$out"
}

# new_case NAME [RESOURCES-DIR-NAME]: a fresh directory, the golden environment,
# the fixtures for ns-a and ns-b.
new_case() {
    case_name=$1
    cases=$((cases + 1))
    case_dir="$work/case-$cases"
    res="$case_dir/${2:-res}"
    fx="$case_dir/fx"
    calls="$case_dir/calls"
    envlog="$case_dir/env"
    out="$case_dir/out"
    mkdir -p "$res/ns" "$fx"
    : > "$calls"
    : > "$envlog"
    cp "$fixtures/pods-ns-a.json" "$fx/ns-a.json"
    cp "$fixtures/pods-ns-b.json" "$fx/ns-b.json"
    declare -gA case_env=(
        [NAMESPACE]="ns-a,ns-b"
        [SENDER_ID]=default
        [REARM_URI]=$GOLDEN_URI
        [REARM_API_ID]=$GOLDEN_KEY_ID
        [REARM_API_KEY]=$GOLDEN_KEY
    )
}

# run_script SNIPPET [ARG...]: a fresh bash reads the script and runs SNIPPET,
# a fixed text of this file, with ARG... as $1...; its output goes to $out and
# its status to $rc. The values under test travel as arguments or in the
# environment, never inside the snippet.
run_script() {
    local snippet=$1 k
    shift
    local -a envs=()
    for k in "${!case_env[@]}"; do envs+=("$k=${case_env[$k]}"); done
    rc=0
    env -i PATH="$stubs:$base_path" HOME="$case_dir" LANG=C.UTF-8 \
        STUB_LOG="$calls" STUB_ENV_LOG="$envlog" STUB_FIXTURES="$fx" \
        STUB_ASK="REARM_URI REARM_API_ID REARM_API_KEY KUBECTL_KUBERC" \
        "${envs[@]}" \
        bash -c 'case_script=$1; case_resources=$2; shift 2
. "$case_script" || exit 99
resources=$case_resources
sleep() { :; }
'"$snippet" run-case "$script" "$res" "$@" > "$out" 2>&1 || rc=$?
}

# rec PROGRAM ARG...: the record a stand-in writes for one call.
rec() {
    local p=$1 a
    shift
    printf 'program %s\nargc %s\n' "$p" "$#"
    for a in "$@"; do printf 'arg %s\n' "$a"; done
}
pods_call() { rec kubectl get pods --namespace="$1" --output=json; }
send_call() { rec rearm devops instdata --sender="$2$1" --namespace="$1" --imagestyle=k8s --imagefile="$res/ns/$1_images_new"; }
golden_calls() { pods_call ns-a; send_call ns-a default; pods_call ns-b; send_call ns-b default; }

# expect_text WHAT ACTUAL EXPECTED
expect_text() {
    if [ "$2" != "$3" ]; then
        fail "$1"
        printf '%s\n' "  expected:" "$3" "  actual:" "$2" | sed 's/^/    /'
    fi
}
expect_calls() { expect_text "calls" "$(cat "$calls")" "$1"; }
# The output with the date that begins a change line cut off.
output() { sed 's/^.* - change in images detected/change in images detected/' "$out"; }
expect_output() { expect_text "output" "$(output)" "$1"; }
expect_rc() { [ "$rc" -eq "$1" ] || fail "status $rc, expected $1"; }
expect_no_b() { grep -q '^program b$' "$calls" && fail "the stand-in b was started"; return 0; }
files_in() { (cd "$1" && ls -A); }
CHANGE_A="change in images detected for namespace ns-a - shipping to ReARM"
CHANGE_B="change in images detected for namespace ns-b - shipping to ReARM"
CHANGE_C="change in images detected for namespace ns-c - shipping to ReARM"

# The label test.
new_case "valid_label"
for v in ns-a a 0 "$(repeat a 63)"; do
    run_script 'valid_label "$1"' "$v"
    [ "$rc" -eq 0 ] || fail "refused a label of ${#v} characters: $(printf '%q' "$v")"
done
for v in "$(repeat a 64)" A -x a- a.b a_b "a b" "a;b" "a,b" "*" "" "a${NL}b" "a${TAB}b" "a${LETTER}b"; do
    run_script 'valid_label "$1"' "$v"
    [ "$rc" -eq 1 ] || fail "status $rc for $(printf '%q' "$v"), expected 1"
done
expect_calls ""

# The sender rule counts bytes.
new_case "valid_sender"
for v in default "" "a b" "a;b" -x "$(repeat s 193)" "$(repeat "$LETTER" 96)"; do
    run_script 'valid_sender "$1"' "$v"
    [ "$rc" -eq 0 ] || fail "refused $(printf '%q' "$v")"
done
for v in "$(repeat s 194)" "$(repeat "$LETTER" 97)" "a${TAB}b" "a${NL}b" "a${DEL}b"; do
    run_script 'valid_sender "$1"' "$v"
    [ "$rc" -eq 1 ] || fail "status $rc for $(printf '%q' "$v"), expected 1"
done

# The split keeps what it is given.
new_case "split_list"
split_case() {   # split_case LIST EXPECTED
    run_script 'split_list "$1"; printf "%s\n" "${#raw[@]}"; for e in "${raw[@]}"; do printf "[%s]\n" "$e"; done' "$1"
    expect_text "split of $(printf '%q' "$1")" "$(cat "$out")" "$2"
}
split_case "a,b" "2${NL}[a]${NL}[b]"
split_case "a,,b" "3${NL}[a]${NL}[]${NL}[b]"
split_case "a," "2${NL}[a]${NL}[]"
split_case "" "0"
split_case "," "2${NL}[]${NL}[]"
split_case "x,a${NL}b,y" "3${NL}[x]${NL}[a${NL}b]${NL}[y]"

# One pass, golden calls.
new_case "one pass, golden calls"
run_script 'watch_pass'
expect_rc 0
expect_calls "$(golden_calls)"
grep -qE '^arg (-u|-i|-k)$' "$calls" && fail "an argument is -u, -i or -k"
expect_output "${CHANGE_A}${NL}${CHANGE_B}"

# The key is not an argument (the same pass).
case_name="the key is not an argument"
grep '^arg ' "$calls" | grep -qF -e "$GOLDEN_KEY_ID" -e "$GOLDEN_KEY" && fail "an argument holds the key id or the key"
for v in "REARM_URI=$GOLDEN_URI" "REARM_API_ID=$GOLDEN_KEY_ID" "REARM_API_KEY=$GOLDEN_KEY"; do
    [ "$(grep -cxF "rearm set $v" "$envlog")" -eq 2 ] || fail "rearm did not find ${v%%=*} in its environment"
done

# kubectl reads no preferences file (the same pass).
case_name="KUBECTL_KUBERC"
[ "$(grep -cxF "kubectl set KUBECTL_KUBERC=false" "$envlog")" -eq 2 ] || fail "kubectl did not find KUBECTL_KUBERC=false"

# A refused element runs nothing; the rest is reported.
for shape in "a b" "a;b" -x A a.b "a${NL}b"; do
    new_case "refused element $(printf '%q' "$shape")"
    case_env[NAMESPACE]="ns-a,$shape,ns-b"
    run_script 'watch_pass'
    expect_rc 0
    expect_calls "$(golden_calls)"
    expect_no_b
    expect_text "files" "$(files_in "$res/ns")" "ns-a_images${NL}ns-b_images"
    # The exact output holds no element: only the two change lines and the count.
    expect_output "${CHANGE_A}${NL}${CHANGE_B}${NL}namespace list: 1 elements refused (positions 2): not an RFC 1123 label; the others are watched"
done

# The loop goes on; an empty element is nothing.
new_case "refused element first"
case_env[NAMESPACE]="A,ns-a,ns-b"
run_script 'watch_pass'
expect_rc 0
expect_calls "$(golden_calls)"
expect_output "${CHANGE_A}${NL}${CHANGE_B}${NL}namespace list: 1 elements refused (positions 1): not an RFC 1123 label; the others are watched"

new_case "every element refused"
case_env[NAMESPACE]="A,-x"
run_script 'watch_pass'
expect_rc 0
expect_calls ""
expect_output "namespace list: 2 elements refused (positions 1 2): not an RFC 1123 label; the others are watched"

new_case "the empty list"
case_env[NAMESPACE]=""
run_script 'watch_pass'
expect_rc 0
expect_calls ""
expect_output ""

new_case "an empty element"
case_env[NAMESPACE]="ns-a,,ns-b"
run_script 'watch_pass'
expect_rc 0
expect_calls "$(golden_calls)"
expect_output "${CHANGE_A}${NL}${CHANGE_B}"

# The sender is one argument.
for shape in "a b" "a;b" -x "*" '$x'; do
    new_case "sender $(printf '%q' "$shape")"
    case_env[NAMESPACE]=ns-a
    case_env[SENDER_ID]=$shape
    run_script 'watch_pass'
    expect_rc 0
    expect_calls "$(pods_call ns-a; send_call ns-a "$shape")"
    expect_no_b
done

# The start checks.
new_case "start checks pass"
run_script 'check_start'
expect_rc 0
expect_output ""
start_case() {   # start_case NAME MESSAGE: check_start with the environment the caller set
    run_script 'check_start'
    expect_rc 1
    expect_calls ""
    expect_output "$2"
}
new_case "sender of 194 bytes"
case_env[SENDER_ID]=$(repeat s 194)
start_case "sender" "SENDER_ID must be at most 193 bytes and hold no control character"
new_case "sender with a tab"
case_env[SENDER_ID]="a${TAB}b"
start_case "sender" "SENDER_ID must be at most 193 bytes and hold no control character"
new_case "no address"
unset 'case_env[REARM_URI]'
start_case "address" "REARM_URI must be defined"
new_case "no key id"
unset 'case_env[REARM_API_ID]'
start_case "key id" "REARM_API_ID must be defined"
grep -qF "$GOLDEN_KEY" "$out" && fail "the message holds the key"
new_case "no key"
case_env[REARM_API_KEY]=""
start_case "key" "REARM_API_KEY must be defined"

# kubectl fails for a namespace: nothing is sent for it, its old file stays.
# The same when its answer is no JSON (jq fails; pipefail), when it is JSON
# without a list in items, and when a pod's containerStatuses is not a list:
# only a missing or null containerStatuses is passed over.
for how in "kubectl fails" "no JSON" "no items" "statuses not a list"; do
    new_case "$how for ns-a"
    printf 'old-content-a\n' > "$res/ns/ns-a_images"
    if [ "$how" = "kubectl fails" ]; then
        printf '1\n' > "$fx/ns-a.exit"
    elif [ "$how" = "no JSON" ]; then
        cp "$fixtures/not-json.txt" "$fx/ns-a.json"
    elif [ "$how" = "no items" ]; then
        cp "$fixtures/no-items.json" "$fx/ns-a.json"
    else
        cp "$fixtures/pods-statuses-text.json" "$fx/ns-a.json"
    fi
    run_script 'watch_pass'
    expect_rc 0
    expect_calls "$(pods_call ns-a; pods_call ns-b; send_call ns-b default)"
    expect_text "old file of ns-a" "$(cat "$res/ns/ns-a_images")" "old-content-a"
    expect_text "files" "$(files_in "$res/ns")" "ns-a_images${NL}ns-b_images"
    [ "$(output | grep -c 'could not read the pods of namespace ns-a; nothing is sent for it in this pass')" -eq 1 ] || fail "no line names ns-a"
    output | grep -q 'namespace ns-b - shipping' || fail "ns-b was not reported"
done

# A pod without container statuses (not scheduled yet) is passed over; the
# other pods of the namespace are reported in the same pass. A pod whose
# containers are still being created (imageID empty) is reported as before.
new_case "a pending pod"
case_env[NAMESPACE]=ns-a
cp "$fixtures/pods-ns-a-pending.json" "$fx/ns-a.json"
run_script 'watch_pass'
expect_rc 0
expect_calls "$(pods_call ns-a; send_call ns-a default)"
expect_output "$CHANGE_A"
expect_text "sent list of ns-a" "$(jq -c . "$res/ns/ns-a_images")" \
    '[{"namespace":"ns-a","labels":{"app":"web-1"},"annotations":{"note":"fixture"},"pod":"web-1","status":{"name":"main","image":"registry.example.com/web:1.0.0","imageID":"registry.example.com/web:1.0.0","ready":true}},{"namespace":"ns-a","labels":{"app":"web-3"},"annotations":{"note":"fixture"},"pod":"web-3","status":{"name":"main","image":"registry.example.com/web:3.0.0","imageID":"","ready":false}}]'

# A namespace where no pod has container statuses reports the empty list, sent
# when it differs from the last list and not again while it stays the same.
new_case "no pod with statuses"
case_env[NAMESPACE]=ns-a
run_script 'watch_pass'
expect_calls "$(pods_call ns-a; send_call ns-a default)"
: > "$calls"
cp "$fixtures/pods-ns-a-none.json" "$fx/ns-a.json"
run_script 'watch_pass'
expect_rc 0
expect_calls "$(pods_call ns-a; send_call ns-a default)"
expect_output "$CHANGE_A"
expect_text "sent list of ns-a" "$(jq -c . "$res/ns/ns-a_images")" "[]"
: > "$calls"
run_script 'watch_pass'
expect_rc 0
expect_calls "$(pods_call ns-a)"
expect_output ""

# The comparison.
new_case "the comparison"
case_env[NAMESPACE]=ns-a
run_script 'watch_pass'
expect_calls "$(pods_call ns-a; send_call ns-a default)"
: > "$calls"
run_script 'watch_pass'
expect_calls "$(pods_call ns-a)"
: > "$calls"
cp "$fixtures/pods-ns-a-changed.json" "$fx/ns-a.json"
run_script 'watch_pass'
expect_calls "$(pods_call ns-a; send_call ns-a default)"

# A failed send is logged and not repeated while the pods stay the same.
new_case "a failed send"
printf '1\n' > "$fx/ns-a.rearm-exit"
run_script 'watch_pass'
expect_rc 0
expect_calls "$(golden_calls)"
expect_output "${CHANGE_A}${NL}the report for namespace ns-a was not accepted (status 1)${NL}${CHANGE_B}"
: > "$calls"
run_script 'watch_pass'
expect_calls "$(pods_call ns-a; pods_call ns-b)"

# The cluster-wide mode.
list_call() { rec kubectl get namespaces --output=custom-columns=NAME:.metadata.name --no-headers; }
new_case "allnamespaces"
case_env[NAMESPACE]=allnamespaces
cp "$fixtures/pods-ns-c.json" "$fx/ns-c.json"
printf 'ns-a\nns-b\nns-c\n' > "$fx/namespaces.txt"
run_script 'watch_pass'
expect_rc 0
expect_calls "$(list_call; golden_calls; pods_call ns-c; send_call ns-c default)"
expect_output "${CHANGE_A}${NL}${CHANGE_B}${NL}${CHANGE_C}"
new_case "allnamespaces, the listing fails"
case_env[NAMESPACE]=allnamespaces
printf '1\n' > "$fx/namespaces.exit"
run_script 'watch_pass'
expect_rc 0
expect_calls "$(list_call)"
expect_output "could not list namespaces; nothing is watched in this pass"
new_case "allnamespaces, an empty answer"
case_env[NAMESPACE]=allnamespaces
: > "$fx/namespaces.txt"
run_script 'watch_pass'
expect_rc 0
expect_calls "$(list_call)"
expect_output ""

# Paths are quoted.
new_case "resources with a blank" "res dir"
run_script 'watch_pass'
expect_rc 0
expect_calls "$(golden_calls)"
expect_text "files" "$(files_in "$res/ns")" "ns-a_images${NL}ns-b_images"
[ -f "$res/last_sent" ] || fail "no last_sent in the directory with a blank"

# The guarded start runs the loop when the file is run as a program.
new_case "started as a program"
# The subshell keeps the shell's own report of the signal out of the output.
(
    env -i PATH="$stubs_run:$stubs:$base_path" HOME="$case_dir" \
        STUB_LOG="$calls" STUB_ENV_LOG="$envlog" STUB_FIXTURES="$fx" \
        NAMESPACE=ns-a,ns-b SENDER_ID=default \
        REARM_URI="$GOLDEN_URI" REARM_API_ID="$GOLDEN_KEY_ID" REARM_API_KEY="$GOLDEN_KEY" \
        "$script" > "$out" 2>&1
    echo "$?" > "$case_dir/rc"
) 2>/dev/null
rc=$(cat "$case_dir/rc")
expect_rc 143
grep -qxF "REARM_URI is set to $GOLDEN_URI" "$out" || fail "no start line"
expect_text "first call" "$(head -n 6 "$calls")" "$(pods_call ns-a)"

if [ "$failures" -eq 0 ]; then
    say "PASS ($cases cases)"
    exit 0
fi
say "FAIL ($failures)"
exit 1
