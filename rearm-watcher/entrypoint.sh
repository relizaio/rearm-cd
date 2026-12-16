#!/bin/bash
# ReARM watcher. Every pass lists the pods of each namespace it watches and,
# when they changed since the last pass, sends them to ReARM with the rearm CLI.
#
# Environment:
#   NAMESPACE      the namespaces to watch, joined by commas; the whole value
#                  allnamespaces means every namespace of the cluster. Every
#                  element must be an RFC 1123 label (lower-case letters, digits
#                  and dashes, at most 63 characters, no dash at either end); an
#                  element that is not one is skipped and only its position is
#                  logged. An empty element is passed over.
#   SENDER_ID      put before the namespace to make the sender id of a report;
#                  at most 193 bytes and no control character.
#   REARM_URI, REARM_API_ID, REARM_API_KEY
#                  read by the rearm CLI from this environment; they are never
#                  put on a command line.
#
# The functions are separate so that tests/run.sh can call them one by one; the
# loop starts only when this file is run, not when it is read by a test.
set -u
set -o pipefail
export LC_ALL=C
export KUBECTL_KUBERC=false
resources=/resources

# valid_label TEXT: TEXT is an RFC 1123 label. The alphabet is written out, so
# no locale or shell option changes what passes.
valid_label() {
    case "$1" in
        ''|*[!abcdefghijklmnopqrstuvwxyz0123456789-]*|-*|*-) return 1 ;;
    esac
    [ "${#1}" -le 63 ]
}

# valid_sender TEXT: at most 193 bytes and no control character, so that the
# sender id with a namespace of 63 stays within the 256 ReARM accepts.
valid_sender() {
    case "$1" in
        *[[:cntrl:]]*) return 1 ;;
    esac
    [ "${#1}" -le 193 ]
}

# split_list TEXT: fills the array raw with the pieces of TEXT between commas.
# Parameter expansion only: a backslash or a line break stays inside its piece.
split_list() {
    local rest="$1"
    raw=()
    [ -n "$rest" ] || return 0
    while :; do
        case "$rest" in
            *,*) raw+=("${rest%%,*}"); rest="${rest#*,}" ;;
            *)   raw+=("$rest"); break ;;
        esac
    done
}

# check_start: the settings that must hold before the loop starts.
check_start() {
    if [ -z "${REARM_URI-}" ]; then
        echo "REARM_URI must be defined"
        return 1
    fi
    if [ -z "${REARM_API_ID-}" ]; then
        echo "REARM_API_ID must be defined"
        return 1
    fi
    if [ -z "${REARM_API_KEY-}" ]; then
        echo "REARM_API_KEY must be defined"
        return 1
    fi
    if ! valid_sender "${SENDER_ID-}"; then
        echo "SENDER_ID must be at most 193 bytes and hold no control character"
        return 1
    fi
}

# build_list: fills the array raw with the elements of this pass; returns 1 when
# the cluster's namespaces could not be listed.
build_list() {
    local out
    raw=()
    if [ "${NAMESPACE-}" = "allnamespaces" ]; then
        if ! out=$(kubectl get namespaces --output=custom-columns=NAME:.metadata.name --no-headers); then
            echo "could not list namespaces; nothing is watched in this pass"
            return 1
        fi
        if [ -n "$out" ]; then
            readarray -t raw <<< "$out"
        fi
    else
        split_list "${NAMESPACE-}"
    fi
}

# watch_namespace NS: reads the pods of NS (a checked label) and sends them when
# they differ from what was read last time.
watch_namespace() {
    local ns="$1"
    local new="$resources/ns/${ns}_images_new"
    local old="$resources/ns/${ns}_images"
    local status
    # A pod without container statuses (not scheduled yet) adds nothing to the list.
    if ! kubectl get pods --namespace="$ns" --output=json | jq '[.items[] | {namespace:.metadata.namespace, labels:.metadata.labels, annotations:.metadata.annotations, pod:.metadata.name, status:(.status.containerStatuses // [])[]}]' > "$new"; then
        echo "could not read the pods of namespace $ns; nothing is sent for it in this pass"
        rm -f -- "$new"
        return 0
    fi
    # initialize old file if it doesn't exist
    if [ ! -f "$old" ]; then
        echo "[]" > "$old"
    fi
    if ! diff -q -- "$new" "$old" > /dev/null; then
        echo "$(date) - change in images detected for namespace $ns - shipping to ReARM"
        status=0
        rearm devops instdata --sender="${SENDER_ID-}${ns}" --namespace="$ns" --imagestyle=k8s --imagefile="$new" || status=$?
        if [ "$status" -eq 0 ]; then
            date +%s > "$resources/last_sent"
        else
            echo "the report for namespace $ns was not accepted (status $status)"
        fi
    fi
    mv -f -- "$new" "$old"
}

# watch_pass: one pass over the list. An element that is not a label is left
# out and counted; the log line gives positions, never the element's text.
watch_pass() {
    local ns position=0 refused=0 positions=""
    build_list || return 0
    for ns in "${raw[@]}"; do
        position=$((position + 1))
        [ -n "$ns" ] || continue
        if ! valid_label "$ns"; then
            refused=$((refused + 1))
            positions="$positions $position"
            continue
        fi
        watch_namespace "$ns"
        sleep 5
    done
    if [ "$refused" -gt 0 ]; then
        echo "namespace list: $refused elements refused (positions$positions): not an RFC 1123 label; the others are watched"
    fi
}

main() {
    check_start || exit 1
    echo "REARM_URI is set to $REARM_URI"
    date +%s > "$resources/last_sent"
    while :; do
        watch_pass
        sleep 30
    done
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then main "$@"; fi
