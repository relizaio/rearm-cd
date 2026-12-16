#!/bin/sh
# Strict image gate (TPF-383 design 3.11, tests T-5241 to T-5246 and T-5251):
# runs the Helm, the Helm plug-in rearm-checkimages and the ReARM CLI that this
# image ships, without a cluster and without a hub. helm template takes the
# same post-renderer flags as the agent's install command; the list of images
# comes from list.txt beside this script (--tagsource, --type=text) instead of
# the hub.
#
# POSIX sh (busybox). Run in the image as the agent's user (the Dockerfile's
# stage strict-gate). Inputs (environment):
#   GATE_HELM   the Helm program (default /app/tools/helm)
#   GATE_REARM  the ReARM CLI (default /app/tools/rearm)
# Output: one line per test with its id; the last line is
# "strict-gate: PASS" or "strict-gate: FAIL (<n> tests)", and the exit status
# is 0 only on PASS.

here=$(cd "$(dirname "$0")" && pwd)
GATE_HELM=${GATE_HELM:-/app/tools/helm}
GATE_REARM=${GATE_REARM:-/app/tools/rearm}
chart="$here/chart"
list="$here/list.txt"

A="example/gate-a@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
H="example/gate-hook@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
S="example/gate-sub@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
X="example/gate-crd@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"

work=$(mktemp -d) || exit 1
trap 'rm -rf "$work"' EXIT
failed=0
runs=0

# fail <id> <text>: one failed assertion of a test.
fail() {
	echo "$1 FAIL: $2"
	bad=1
}

# begin <id> / end <id>: one test; a test fails when any of its assertions did.
begin() {
	bad=0
}
end() {
	if [ "$bad" = 0 ]; then
		echo "$1 ok"
	else
		failed=$((failed + 1))
	fi
}

# holds <file> <text>: the file holds the text, as a fixed string.
holds() {
	grep -qsF -- "$2" "$1"
}

# render <args...>: helm template of the fixture chart with the post-renderer
# flags and a new result path; sets st, out, err and result.
render() {
	render_with rearm-checkimages "$@"
}

# render_with <plug-in> <args...>: as render, with the named post-renderer
# plug-in in place of rearm-checkimages (Helm takes one --post-renderer only).
render_with() {
	plugin=$1
	shift
	runs=$((runs + 1))
	result="$work/result-$runs/check.json"
	mkdir "$work/result-$runs" || exit 1
	out="$work/out-$runs"
	err="$work/err-$runs"
	"$GATE_HELM" template gate "$chart" --namespace gate \
		--post-renderer="$plugin" \
		--post-renderer-args=--resultfile="$result" \
		--post-renderer-args=--tagsource="$list" \
		--post-renderer-args=--type=text \
		"$@" >"$out" 2>"$err"
	st=$?
}

# plain <args...>: helm template of the fixture chart without the flags.
plain() {
	runs=$((runs + 1))
	out="$work/out-$runs"
	err="$work/err-$runs"
	"$GATE_HELM" template gate "$chart" --namespace gate "$@" >"$out" 2>"$err"
	st=$?
}

show_err() {
	sed 's/^/    /' "$err"
}

# T-5241: the plug-in comes from the image and is the only one Helm is given;
# the CLI holds the command.
begin T-5241
[ "$HELM_PLUGINS" = /app/helm-plugins ] || fail T-5241 "HELM_PLUGINS is '$HELM_PLUGINS', not /app/helm-plugins"
entries=$(ls -A /app/helm-plugins 2>&1)
[ "$entries" = rearm-checkimages ] || fail T-5241 "/app/helm-plugins holds '$entries'"
[ -d /app/helm-plugins/rearm-checkimages ] && [ ! -L /app/helm-plugins/rearm-checkimages ] || fail T-5241 "rearm-checkimages is not a directory"
entries=$(ls -A /app/helm-plugins/rearm-checkimages 2>&1)
[ "$entries" = plugin.yaml ] || fail T-5241 "rearm-checkimages holds '$entries'"
[ -f /app/helm-plugins/rearm-checkimages/plugin.yaml ] && [ ! -L /app/helm-plugins/rearm-checkimages/plugin.yaml ] || fail T-5241 "plugin.yaml is not a file"
"$GATE_REARM" devops checkimages --help >"$work/help" 2>&1
hst=$?
[ "$hst" = 0 ] || fail T-5241 "rearm devops checkimages --help ended with $hst"
holds "$work/help" --passthrough || fail T-5241 "the help does not name --passthrough"
holds "$work/help" --resultfile || fail T-5241 "the help does not name --resultfile"
end T-5241

# T-5242: the plug-in is found and runs; the hook, the templates and the
# sub-chart are judged in one run; crds/ is not in the stream.
begin T-5242
render
[ "$st" = 0 ] || { fail T-5242 "helm ended with $st"; show_err; }
holds "$result" '"result":"PASSED"' || fail T-5242 "the result is not PASSED"
holds "$result" '"listSource":"TAG_SOURCE_FILE"' || fail T-5242 "the list source is not TAG_SOURCE_FILE"
holds "$result" '"images":3' || fail T-5242 "the result does not count 3 images"
for i in "$A" "$H" "$S"; do
	holds "$out" "$i" || fail T-5242 "stdout does not hold $i"
done
! holds "$out" "$X" || fail T-5242 "stdout holds the crds/ image"
end T-5242

# T-5243: a chart whose second render differs is refused in that run; a
# refusal ends Helm with a failure and passes nothing on.
begin T-5243
render --is-upgrade
[ "$st" != 0 ] || fail T-5243 "helm ended with 0"
holds "$result" '"result":"FAILED"' || fail T-5243 "the result is not FAILED"
holds "$result" 'example/second-render:1' || fail T-5243 "the result does not name example/second-render:1"
! grep -q '^kind:' "$out" || fail T-5243 "stdout holds a manifest"
end T-5243

# T-5244: the hook and the sub-chart are judged.
begin T-5244
for set in hookImage=example/hook-unregistered:1 sub.image=example/sub-unregistered:1; do
	render --set "$set"
	[ "$st" != 0 ] || fail T-5244 "--set $set: helm ended with 0"
	holds "$result" '"result":"FAILED"' || fail T-5244 "--set $set: the result is not FAILED"
	holds "$result" "${set#*=}" || fail T-5244 "--set $set: the result does not name ${set#*=}"
done
end T-5244

# T-5245: helm show crds prints the crds/ file, and the plain check refuses it.
begin T-5245
{
	"$GATE_HELM" show crds "$chart" 2>"$work/crds-err"
	echo $? >"$work/crds-st"
} | tee "$work/crds" | "$GATE_REARM" devops checkimages --rendered=- --format=json --tagsource="$list" --type=text >"$work/crds-check" 2>&1
cst=$?
[ "$(cat "$work/crds-st")" = 0 ] || fail T-5245 "helm show crds ended with $(cat "$work/crds-st")"
holds "$work/crds" 'kind: Pod' || fail T-5245 "helm show crds does not print the Pod"
[ "$cst" = 3 ] || fail T-5245 "the check ended with $cst, not 3"
holds "$work/crds-check" '"result":"FAILED"' || fail T-5245 "the check is not FAILED"
holds "$work/crds-check" "$X" || fail T-5245 "the check does not name the crds/ image"
end T-5245

# T-5246: a template error and a missing plug-in leave no result.
begin T-5246
render --set broken=true
[ "$st" != 0 ] || fail T-5246 "broken=true: helm ended with 0"
[ ! -e "$result" ] || fail T-5246 "broken=true: a result file was written"
render_with no-such-plugin
[ "$st" != 0 ] || fail T-5246 "no-such-plugin: helm ended with 0"
[ ! -e "$result" ] || fail T-5246 "no-such-plugin: a result file was written"
# the refusal is the plug-in lookup, not a command line Helm refused first
{ holds "$err" no-such-plugin && holds "$err" 'not found'; } || { fail T-5246 "no-such-plugin: helm did not report the plug-in as not found"; show_err; }
! holds "$err" 'more than once' || fail T-5246 "no-such-plugin: helm refused a repeated flag"
end T-5246

# T-5251: a --set stands above a values file in either order, and true in a
# --set is written by quote as "true".
begin T-5251
for args in \
	"--values $here/values-false.yaml --set strictImages=true" \
	"--set strictImages=true --values $here/values-false.yaml" \
	"--values $here/values-text.yaml --set strictImages=true"; do
	# shellcheck disable=SC2086 # the words of one case
	plain $args
	[ "$st" = 0 ] || { fail T-5251 "$args: helm ended with $st"; show_err; }
	holds "$out" 'strict: "true"' || fail T-5251 "$args: stdout does not hold strict: \"true\""
	! holds "$out" 'strict: "false"' || fail T-5251 "$args: stdout holds strict: \"false\""
	! holds "$out" 'strict: "off"' || fail T-5251 "$args: stdout holds strict: \"off\""
done
plain --values "$here/values-false.yaml"
[ "$st" = 0 ] || { fail T-5251 "values-false alone: helm ended with $st"; show_err; }
holds "$out" 'strict: "false"' || fail T-5251 "values-false alone: stdout does not hold strict: \"false\""
end T-5251

if [ "$failed" = 0 ]; then
	echo "strict-gate: PASS"
	exit 0
fi
echo "strict-gate: FAIL ($failed tests)"
exit 1
