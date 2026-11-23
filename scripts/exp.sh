#!/usr/bin/env bash
# Experiment recorder (TASK-013 Scope 3). Runs on a node that stays up during
# the experiment, with the repository checked out there.
#
#   scripts/exp.sh begin   <E#> [target]      folder, placement, bundle, start
#   scripts/exp.sh mark    <E#> <kind> [--at <UTC>] [memo...]
#   scripts/exp.sh end     <E#>               bundle for the run, open incidents
#   scripts/exp.sh bundle  <E#> [label]       one more bundle (E5-H: hub-ready)
#   scripts/exp.sh commands <E#>              print the commands (shows only)
#
#   <E#>   E1 E1-b E2-a E2-b E2-c E3 E4 E5 E5-H, or NORMAL for the one-hour
#          run with no fault that measures false positives.
#   <kind> inject | recover | restored | note
#            inject    the fault was injected
#            recover   the human started the recovery action (Playbook §9
#                      "복구 시작"). Leave it out when nobody acts; the
#                      summary then takes the injection time.
#            restored  the service was really back, by something other than the
#                      detection engine (Pod Ready, first 200 of ob-traffic).
#
# THIS SCRIPT NEVER CHANGES THE CLUSTER. The fault and the recovery commands
# are typed by a human (Playbook §7.4, §7.5, §7 Level 3). `commands` only
# prints them. The only kubectl verbs used here are get and top. The dashboard
# is read with GET requests only.
#
# The dashboard token is asked for on every run that talks to the Hub and is
# never written to a file or an argument list. The bundle comes from the query
# port (NodePort 30080) at /api/v1/export (ADR-007 D4).
#
# Record folder: docs/experiments/<E#>/<UTC date>-r<N>/
#   meta.txt  timeline  placement.txt  preflight.txt  clock-before.txt
#   pods-wide-before.txt  nodes-before.txt  top-before.txt
#   summary-before.json  incidents-before.json  bundle-before.json
#   bundle-run.json  pods-wide-after.txt  nodes-after.txt  open-incidents-end.txt
# `timeline` is tab separated: <event time> <logged time> <kind> <memo>.
# The event time is the --at time if given, else the logged time.
#
# Environment
#   KUBECTL             kubectl command, e.g. "sudo k3s kubectl"
#   OBSERVER_QUERY_URL  default http://127.0.0.1:30080. Use a node IP if the
#                       local NodePort does not answer.
#   EXP_ROOT            default <repo>/docs/experiments
#   OB_NS               default online-boutique
#   EXP_BEFORE_MIN      history in bundle-before, minutes (default 10). Keep it
#                       under the Hub's memory retention (15 minutes while the
#                       Hub has no database), or the bundle reports a gap at its edge.
#   EXP_PAD_MIN         normal minutes before the start in the run bundle
#                       (default 5, TASK-013 Q1)
#   EXP_SKIP_QUIET=1    start although an incident is open or closed < 60 s ago
#
# Needs bash, curl, python3 (JSON and time arithmetic), kubectl.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
EXP_ROOT=${EXP_ROOT:-$ROOT/docs/experiments}
KUBECTL_BIN=${KUBECTL:-kubectl}
QUERY_URL=${OBSERVER_QUERY_URL:-http://127.0.0.1:30080}
OB_NS=${OB_NS:-online-boutique}
BEFORE_MIN=${EXP_BEFORE_MIN:-10}
PAD_MIN=${EXP_PAD_MIN:-5}
RECURRENCE_WINDOW_S=60 # ADR-006 D6
MAX_EXPORT_H=24        # internal/api DefaultMaxExportRange

TOKEN=""

die() {
	echo "exp.sh: $*" >&2
	exit 2
}

info() { echo "exp.sh: $*"; }

utc() { date -u +%Y-%m-%dT%H:%M:%SZ; }

kube() {
	# Unquoted on purpose: KUBECTL may be "sudo k3s kubectl".
	# shellcheck disable=SC2086
	$KUBECTL_BIN "$@"
}

need_tools() {
	command -v curl >/dev/null 2>&1 || die "curl not found"
	command -v python3 >/dev/null 2>&1 || die "python3 not found (JSON and time arithmetic)"
	command -v "${KUBECTL_BIN%% *}" >/dev/null 2>&1 || die "kubectl not found: $KUBECTL_BIN (set KUBECTL=\"sudo k3s kubectl\")"
}

valid_exp() {
	case "$1" in
	E1 | E1-b | E2-a | E2-b | E2-c | E3 | E4 | E5 | E5-H | NORMAL) return 0 ;;
	esac
	die "unknown experiment '$1' (E1 E1-b E2-a E2-b E2-c E3 E4 E5 E5-H NORMAL)"
}

valid_time() {
	[[ "$1" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?Z$ ]]
}

# shift_utc <UTC time> <seconds> prints the time moved by that many seconds.
shift_utc() {
	python3 - "$1" "$2" <<'PYEOF'
import datetime, sys
t = datetime.datetime.strptime(sys.argv[1].split(".")[0].rstrip("Z"), "%Y-%m-%dT%H:%M:%S")
print((t + datetime.timedelta(seconds=int(sys.argv[2]))).strftime("%Y-%m-%dT%H:%M:%SZ"))
PYEOF
}

# --- the record folder -------------------------------------------------------

latest_run() { # <E#> prints the newest run folder, or nothing
	local base=$EXP_ROOT/$1
	[ -d "$base" ] || return 0
	find "$base" -mindepth 1 -maxdepth 1 -type d | sort | tail -n 1
}

run_finished() { # <dir>
	grep -q $'\tend\t' "$1/timeline" 2>/dev/null
}

current_run() { # <E#> prints the run folder that has begun and not ended
	local d
	d=$(latest_run "$1")
	[ -n "$d" ] || die "no run for $1: start one with 'exp.sh begin $1'"
	echo "$d"
}

new_run() { # <E#> creates and prints the next folder
	local day n=1 d
	day=$(date -u +%Y-%m-%d)
	while [ -e "$EXP_ROOT/$1/$day-r$n" ]; do n=$((n + 1)); done
	d=$EXP_ROOT/$1/$day-r$n
	mkdir -p "$d" || die "cannot create $d"
	echo "$d"
}

tl_append() { # <dir> <event time> <kind> <memo>
	local memo=${4//$'\t'/ }
	memo=${memo//$'\n'/ }
	printf '%s\t%s\t%s\t%s\n' "$2" "$(utc)" "$3" "$memo" >>"$1/timeline"
}

begin_time() { # <dir>
	awk -F'\t' '$3 == "begin" { print $1; exit }' "$1/timeline"
}

# --- the dashboard -----------------------------------------------------------

read_token() {
	[ -n "$TOKEN" ] && return 0
	[ -r /dev/tty ] || die "no terminal to read the dashboard token from"
	printf 'dashboard token (not echoed, not saved): ' >&2
	IFS= read -rs TOKEN </dev/tty
	printf '\n' >&2
	[ -n "$TOKEN" ] || die "empty token"
}

# api_get <path and query> <outfile> prints the HTTP status. The token goes in
# through stdin so it is not in the process list. A non-200 body is kept out of
# the file and shown (the error body carries no secret).
api_get() {
	local path=$1 out=$2 code tmp
	tmp=$(mktemp "${TMPDIR:-/tmp}/exp-api.XXXXXX") || die "mktemp failed"
	code=$(printf 'Authorization: Bearer %s\n' "$TOKEN" |
		curl -sS -H @- -o "$tmp" -w '%{http_code}' --max-time 30 "$QUERY_URL$path") || code=000
	if [ "$code" = 200 ]; then
		mv "$tmp" "$out"
	else
		echo "exp.sh: GET $path -> HTTP $code $(head -c 300 "$tmp" 2>/dev/null)" >&2
		rm -f "$tmp"
	fi
	echo "$code"
}

# json_report <file> prints one line of the bundle's contents.
json_report() {
	python3 - "$1" <<'PYEOF'
import json, sys
with open(sys.argv[1]) as f:
    d = json.load(f)
inc = d.get("incidents") or []
print("  %d bytes, hub_instance_id=%s, incidents=%d (open %d), events=%d, metrics=%d, edges=%d, gaps=%d, generated_at=%s" % (
    len(json.dumps(d)), d.get("hub_instance_id", "-"), len(inc), sum(1 for i in inc if i.get("open")),
    len(d.get("events") or []), len(d.get("metrics") or []), len(d.get("edges") or []),
    len(d.get("gaps") or []), d.get("generated_at", "-")))
PYEOF
}

# fetch_bundle <dir> <label> <since> <until>
fetch_bundle() {
	local dir=$1 label=$2 since=$3 until=$4 out code
	out=$dir/bundle-$label.json
	info "bundle $label: $since .. $until"
	code=$(api_get "/api/v1/export?since=$since&until=$until" "$out")
	[ "$code" = 200 ] || die "bundle $label failed (HTTP $code); nothing saved"
	json_report "$out"
}

# range_since <until> <since>: moves since up so that the range fits the API
# limit, with a warning.
clamp_since() {
	local until=$1 since=$2 floor
	floor=$(shift_utc "$until" $((-MAX_EXPORT_H * 3600)))
	if [[ "$since" < "$floor" ]]; then
		echo "exp.sh: range longer than ${MAX_EXPORT_H}h, since moved to $floor" >&2
		echo "$floor"
	else
		echo "$since"
	fi
}

# --- checks ------------------------------------------------------------------

# quiet_check <summary.json> <incidents.json>: exits 0 when the system is calm.
quiet_check() {
	python3 - "$1" "$2" "$RECURRENCE_WINDOW_S" <<'PYEOF'
import datetime, json, re, sys

def ts(s):
    m = re.match(r"(\d+)-(\d+)-(\d+)T(\d+):(\d+):(\d+)(?:\.(\d+))?Z$", s)
    y, mo, d, h, mi, se = (int(x) for x in m.groups()[:6])
    return datetime.datetime(y, mo, d, h, mi, se, tzinfo=datetime.timezone.utc)

summary = json.load(open(sys.argv[1]))
incs = json.load(open(sys.argv[2])).get("incidents") or []
window = int(sys.argv[3])
now = ts(summary["generated_at"])
bad = []
if summary.get("open_incidents", 0) > 0:
    bad.append("%d incident(s) are open" % summary["open_incidents"])
obs = summary.get("observer") or {}
if obs.get("restart_grace"):
    bad.append("the Hub is in its restart grace period (%ss left)" % obs.get("grace_remaining_s", "?"))
for k, why in (("store_lagging", "storage is lagging"), ("k8s_lagging", "the Kubernetes cache is stale")):
    if obs.get(k):
        print("  note: %s (observer, not a target)" % why)
newest = None
for i in incs:
    if i.get("closed_at"):
        c = ts(i["closed_at"])
        newest = c if newest is None or c > newest else newest
if newest is not None:
    ago = (now - newest).total_seconds()
    if ago < window:
        bad.append("an incident closed %.0f s ago; wait %.0f s more (recurrence window %d s)" % (ago, window - ago, window))
if bad:
    for b in bad:
        print("  NOT QUIET: " + b)
    sys.exit(1)
print("  quiet: no open incident, none closed in the last %d s" % window)
PYEOF
}

# hub_clock_offset <summary.json> <before ms> <after ms> prints ms (Hub - this host).
hub_clock_offset() {
	python3 - "$1" "$2" "$3" <<'PYEOF'
import datetime, json, re, sys
g = json.load(open(sys.argv[1]))["generated_at"]
m = re.match(r"(\d+)-(\d+)-(\d+)T(\d+):(\d+):(\d+)(?:\.(\d+))?Z$", g)
y, mo, d, h, mi, se = (int(x) for x in m.groups()[:6])
frac = int((m.group(7) or "0").ljust(6, "0")[:6])
hub = datetime.datetime(y, mo, d, h, mi, se, frac, tzinfo=datetime.timezone.utc).timestamp() * 1000
mid = (int(sys.argv[2]) + int(sys.argv[3])) / 2
print(int(round(hub - mid)))
PYEOF
}

now_ms() { python3 -c 'import time; print(int(time.time()*1000))'; }

print_open_incidents() { # <incidents.json>
	python3 - "$1" <<'PYEOF'
import json, sys
incs = json.load(open(sys.argv[1])).get("incidents") or []
op = [i for i in incs if i.get("open")]
if not op:
    print("no open incident")
for i in op:
    print("OPEN %s kind=%s target=%s severity=%s class=%s opened_at=%s" % (
        i.get("id"), i.get("kind"), i.get("target"), i.get("severity"), i.get("class", "-"), i.get("opened_at")))
PYEOF
}

# --- begin -------------------------------------------------------------------

pod_node() { # <name prefix> prints the node of the first pod of this namespace
	kube -n "$OB_NS" get pods -o custom-columns=NAME:.metadata.name,NODE:.spec.nodeName --no-headers 2>/dev/null |
		awk -v p="^$1-" '$1 ~ p { print $2; exit }'
}

cmd_begin() {
	local exp=${1:-} target=${2:-} dir t0 local_node hub_node dns_nodes code
	local ms0 ms1 offset pf
	[ -n "$exp" ] || die "usage: exp.sh begin <E#> [target]"
	valid_exp "$exp"
	need_tools

	dir=$(latest_run "$exp")
	if [ -n "$dir" ] && ! run_finished "$dir"; then
		die "the last run of $exp is not ended: $dir (run 'exp.sh end $exp' first)"
	fi

	read_token
	kube get nodes >/dev/null 2>&1 || die "kubectl cannot reach the cluster ($KUBECTL_BIN get nodes failed)"

	local tmp
	tmp=$(mktemp -d "${TMPDIR:-/tmp}/exp-begin.XXXXXX") || die "mktemp failed"
	# shellcheck disable=SC2064
	trap "rm -rf '$tmp'" EXIT

	info "preflight against $QUERY_URL"
	ms0=$(now_ms)
	code=$(api_get /api/v1/summary "$tmp/summary.json")
	ms1=$(now_ms)
	[ "$code" = 200 ] || die "the dashboard does not answer (HTTP $code). Check OBSERVER_QUERY_URL and the token"
	code=$(api_get /api/v1/incidents "$tmp/incidents.json")
	[ "$code" = 200 ] || die "incidents not readable (HTTP $code)"
	offset=$(hub_clock_offset "$tmp/summary.json" "$ms0" "$ms1") || die "cannot read generated_at from the summary"
	info "Hub clock minus this host: ${offset} ms (round trip $((ms1 - ms0)) ms)"
	if [ "${offset#-}" -gt 2000 ]; then
		echo "exp.sh: WARNING clock offset above 2 s. Fix the clocks or read the timeline with the offset in mind" >&2
	fi

	if ! quiet_check "$tmp/summary.json" "$tmp/incidents.json"; then
		if [ "${EXP_SKIP_QUIET:-}" = 1 ]; then
			echo "exp.sh: EXP_SKIP_QUIET=1, going on" >&2
		else
			die "wait until the earlier incidents are closed and ${RECURRENCE_WINDOW_S} s have passed (Playbook/TASK-013 common procedure)"
		fi
	fi

	local_node=$(hostname -s 2>/dev/null || hostname)
	hub_node=$(kube -n observer-system get pods -l app.kubernetes.io/component=hub -o jsonpath='{.items[0].spec.nodeName}' 2>/dev/null || true)
	dns_nodes=$(kube -n kube-system get pods -l k8s-app=kube-dns -o jsonpath='{.items[*].spec.nodeName}' 2>/dev/null || true)
	pf=$tmp/preflight.txt
	{
		echo "this shell runs on:   $local_node"
		echo "Hub node:             ${hub_node:-?}"
		echo "CoreDNS node(s):      ${dns_nodes:-?}"
		echo "target argument:      ${target:--}"
	} >"$pf"

	case "$exp" in
	E4)
		local fe pc
		fe=$(pod_node frontend)
		pc=$(pod_node productcatalogservice)
		{
			echo "frontend node:        ${fe:-?}"
			echo "productcatalog node:  ${pc:-?}"
		} >>"$pf"
		if [ -z "$fe" ] || [ -z "$pc" ]; then
			die "cannot find the frontend or productcatalogservice Pod in $OB_NS"
		fi
		if [ "$fe" = "$pc" ]; then
			echo "exp.sh: frontend and productcatalogservice are on the same node ($fe)." >&2
			echo "        E4 needs them on different nodes (ADR-011 Consequences). Move one first, or EXP_ALLOW_SAME_NODE=1 to record it as a limitation." >&2
			[ "${EXP_ALLOW_SAME_NODE:-}" = 1 ] || die "stopped"
		fi
		;;
	E2-c | E3)
		# crictl and nsenter run on the node of the target Pod, and the mark has
		# to be typed on the same line as the fault, so this shell must be there.
		if [ -n "$target" ]; then
			local tn
			tn=$(pod_node "$target")
			echo "target Pod node:      ${tn:-?}" >>"$pf"
			if [ -z "$tn" ]; then
				die "cannot find a Pod named $target-* in $OB_NS"
			fi
			if [ "$tn" != "$local_node" ] && [ "${EXP_ALLOW_REMOTE_TARGET:-}" != 1 ]; then
				die "the $target Pod runs on $tn but this shell is on $local_node. Open the shell on $tn and begin there (docs/experiments/PROCEDURES.md section 0), or EXP_ALLOW_REMOTE_TARGET=1"
			fi
		fi
		;;
	E5)
		[ -n "$target" ] || die "E5 needs the node to stop: exp.sh begin E5 <node>"
		[ "$target" != "$local_node" ] || die "this shell runs on $target, the node to be stopped. Open the shell on a node that stays up"
		[ "$target" != "$hub_node" ] || die "$target has the Hub. That is E5-H, not E5"
		case " $dns_nodes " in
		*" $target "*) die "$target has CoreDNS. E5 needs a node with neither the Hub nor CoreDNS" ;;
		esac
		kube get node "$target" >/dev/null 2>&1 || die "no such node: $target"
		;;
	E5-H)
		[ -n "$target" ] || die "E5-H needs the node to stop: exp.sh begin E5-H <hub node>"
		[ "$target" != "$local_node" ] || die "this shell runs on $target, the node to be stopped. Open the shell on a node that stays up"
		[ "$target" = "$hub_node" ] || die "$target is not the Hub node ($hub_node). E5-H stops the node that has the Hub"
		;;
	esac

	dir=$(new_run "$exp") || exit 2
	cp "$tmp/preflight.txt" "$dir/preflight.txt"
	cp "$tmp/summary.json" "$dir/summary-before.json"
	cp "$tmp/incidents.json" "$dir/incidents-before.json"
	t0=$(utc)
	{
		echo "exp=$exp"
		echo "run=$(basename "$dir")"
		echo "target=${target:-}"
		echo "begin_at=$t0"
		echo "recorded_on=$local_node"
		echo "hub_node=${hub_node:-}"
		echo "hub_clock_offset_ms=$offset"
		echo "query_url=$QUERY_URL"
		echo "pad_min=$PAD_MIN"
	} >"$dir/meta.txt"

	info "recording placement into $dir"
	kube get pods -A -o wide >"$dir/pods-wide-before.txt" 2>&1 || info "pods get failed (see the file)"
	kube get nodes -o wide >"$dir/nodes-before.txt" 2>&1 || true
	{
		kube top nodes
		kube top pods -A
	} >"$dir/top-before.txt" 2>&1 || true
	{
		date -u
		timedatectl 2>&1 || true
		timedatectl timesync-status 2>&1 || true
		chronyc tracking 2>&1 || true
	} >"$dir/clock-before.txt" 2>&1
	echo "  (clock-before.txt is this node only. Note the other nodes' offsets with: exp.sh mark $exp note \"clock master-2 +0.3s\")"

	local since
	since=$(shift_utc "$t0" $((-BEFORE_MIN * 60))) || die "time arithmetic failed"
	fetch_bundle "$dir" before "$since" "$t0"

	printf '%s\t%s\tbegin\t%s\n' "$t0" "$t0" "target=${target:--} host=$local_node hub_clock_offset_ms=$offset" >>"$dir/timeline"
	cat "$pf" 2>/dev/null || cat "$dir/preflight.txt"
	echo
	info "run folder: $dir"
	echo "next: turn the traffic on (Mac: OB_BASE=... scripts/ob-traffic.sh run), then write it down:"
	echo "      scripts/exp.sh mark $exp note --at <time printed by ob-traffic> \"traffic on\""
	echo "      check the dashboard is normal, save a screenshot of the normal state"
	echo
	cmd_commands "$exp"
}

# --- mark --------------------------------------------------------------------

cmd_mark() {
	local exp=${1:-} kind=${2:-} at="" dir t memo n
	[ $# -ge 2 ] || die "usage: exp.sh mark <E#> <inject|recover|restored|note> [--at <UTC>] [memo...]"
	shift 2
	valid_exp "$exp"
	case "$kind" in
	inject | recover | restored | note) ;;
	*) die "unknown kind '$kind' (inject recover restored note)" ;;
	esac
	if [ "${1:-}" = "--at" ]; then
		[ $# -ge 2 ] || die "--at needs a UTC time like 2026-11-24T05:01:02Z"
		valid_time "$2" || die "--at '$2' is not a UTC time like 2026-11-24T05:01:02Z"
		at=$2
		shift 2
	fi
	memo="$*"
	dir=$(current_run "$exp") || exit 2
	run_finished "$dir" && die "the last run of $exp already ended: $dir"
	t=$(utc)
	if [ "$kind" = inject ] || [ "$kind" = recover ] || [ "$kind" = restored ]; then
		n=$(awk -F'\t' -v k="$kind" '$3 == k { c++ } END { print c + 0 }' "$dir/timeline")
		if [ "$n" -gt 0 ]; then
			echo "exp.sh: this run already has $n '$kind' mark(s). The summary uses the first one." >&2
		fi
	fi
	tl_append "$dir" "${at:-$t}" "$kind" "$memo"
	printf '%s  %s  %s%s\n' "${at:-$t}" "$kind" "$exp" "${memo:+  $memo}"
}

# --- end and bundle ----------------------------------------------------------

cmd_bundle() {
	local exp=${1:-} label=${2:-run} dir b since until
	[ -n "$exp" ] || die "usage: exp.sh bundle <E#> [label]"
	valid_exp "$exp"
	need_tools
	case "$label" in
	*[!A-Za-z0-9_-]* | '') die "label may hold letters, digits, - and _ only" ;;
	esac
	dir=$(current_run "$exp") || exit 2
	b=$(begin_time "$dir")
	[ -n "$b" ] || die "no begin row in $dir/timeline"
	read_token
	until=$(utc)
	since=$(clamp_since "$until" "$(shift_utc "$b" $((-PAD_MIN * 60)))") || die "time arithmetic failed"
	fetch_bundle "$dir" "$label" "$since" "$until"
	tl_append "$dir" "$until" note "bundle $label saved"
}

cmd_end() {
	local exp=${1:-} dir t1 tmp code
	[ -n "$exp" ] || die "usage: exp.sh end <E#>"
	valid_exp "$exp"
	need_tools
	dir=$(current_run "$exp") || exit 2
	run_finished "$dir" && die "the last run of $exp already ended: $dir"
	read_token

	tmp=$(mktemp -d "${TMPDIR:-/tmp}/exp-end.XXXXXX") || die "mktemp failed"
	# shellcheck disable=SC2064
	trap "rm -rf '$tmp'" EXIT

	t1=$(utc)
	code=$(api_get /api/v1/incidents "$tmp/incidents.json")
	[ "$code" = 200 ] || die "incidents not readable (HTTP $code); the run is not ended"
	print_open_incidents "$tmp/incidents.json" | tee "$dir/open-incidents-end.txt"
	if grep -q '^OPEN' "$dir/open-incidents-end.txt"; then
		echo "exp.sh: incidents are still open. Ending now records them as open; wait and end later if they should close first." >&2
	fi

	cmd_bundle "$exp" run || die "no bundle; the run is not ended"
	kube get pods -A -o wide >"$dir/pods-wide-after.txt" 2>&1 || true
	kube get nodes -o wide >"$dir/nodes-after.txt" 2>&1 || true
	tl_append "$dir" "$t1" end "open incidents: $(grep -c '^OPEN' "$dir/open-incidents-end.txt" || true)"

	echo
	info "ended: $dir"
	ls -1 "$dir"
	cat <<EOF

still to do (TASK-013 common procedure, ADR-007 D5):
  1. within 6 hours of the end: the bundle above is the run's evidence. Re-run
     'exp.sh bundle $exp <label>' if incidents closed after this moment.
  2. dashboard screenshots: during the fault and after recovery.
  3. turn the traffic off and write it down (ob-traffic prints the command).
  4. look at the files, remove anything that should not be committed, then commit them.
  5. before the next experiment: every incident closed, then ${RECURRENCE_WINDOW_S} s more.
  6. on the Mac: python3 scripts/exp-summary.py $dir
EOF
}

# --- commands (print only) ---------------------------------------------------

cmd_commands() {
	local exp=${1:-}
	[ -n "$exp" ] || die "usage: exp.sh commands <E#>"
	valid_exp "$exp"
	echo "== $exp: commands to type yourself (exp.sh does not run any of them)"
	echo "   Chain the mark in front with && so the mark precedes the fault by well under a second."
	echo "   Details, expected verdicts and rollback: docs/experiments/PROCEDURES.md"
	echo
	case "$exp" in
	E1)
		cat <<'EOF'
# before: run the interpreter in the target container yourself, then note it
kubectl -n online-boutique exec deploy/<target> -- python3 --version     # emailservice, recommendationservice
kubectl -n online-boutique exec deploy/<target> -- node -v               # currencyservice
# inject: a busy loop that ends by itself after 120 s; the mark after it is the end of the load
scripts/exp.sh mark E1 inject && kubectl -n online-boutique exec deploy/<target> -- python3 -c "import time; e=time.time()+120; exec('while time.time()<e: pass')" ; scripts/exp.sh mark E1 recover "load ended"
#   node version:  ... -- node -e "const e=Date.now()+120000; while(Date.now()<e){}"
# rollback: none needed. If the exec command is cut short the loop may keep running:
#   kubectl -n online-boutique delete pod <pod>      (last resort, ends the experiment)
EOF
		;;
	E1-b)
		cat <<'EOF'
# on the Mac, with OB_BASE on a node that stays up
OB_BASE=http://<node IP>:30349 scripts/ob-traffic.sh burst 30 60
# then here, with the burst start and end times it printed
scripts/exp.sh mark E1-b inject --at <burst start>
scripts/exp.sh mark E1-b recover --at <burst end>
# rollback: none (the burst ends by itself)
EOF
		;;
	E2-a)
		cat <<'EOF'
kubectl -n online-boutique get pods -o wide | grep <target>
scripts/exp.sh mark E2-a inject && kubectl -n online-boutique delete pod <pod>
# nobody acts, so no recover mark (the summary takes the injection time)
# really restored: the new Pod's Ready time
kubectl -n online-boutique get pods | grep <target>
kubectl -n online-boutique get pod <new pod> -o jsonpath='{.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
scripts/exp.sh mark E2-a restored --at <that time>
# rollback: none (the Deployment recreates the Pod)
EOF
		;;
	E2-b)
		cat <<'EOF'
scripts/exp.sh mark E2-b inject && kubectl -n online-boutique scale deploy/<target> --replicas=0
# about 2 minutes later
scripts/exp.sh mark E2-b recover && kubectl -n online-boutique scale deploy/<target> --replicas=1
kubectl -n online-boutique rollout status deploy/<target>
kubectl -n online-boutique get pods | grep <target>
kubectl -n online-boutique get pod <new pod> -o jsonpath='{.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
scripts/exp.sh mark E2-b restored --at <that time>
# rollback if the run is abandoned: kubectl -n online-boutique scale deploy/<target> --replicas=1
EOF
		;;
	E2-c)
		cat <<'EOF'
# on the node that runs the target Pod (distroless image: no kubectl exec; ADR-002 V4, TASK-006 AC5)
cid=$(sudo k3s crictl ps | awk '/<pod name>/ {print $1; exit}')
pid=$(sudo k3s crictl inspect --output go-template --template '{{.info.pid}}' "$cid")
echo "$pid"
scripts/exp.sh mark E2-c inject && sudo kill -STOP "$pid"
# about 1 minute later
scripts/exp.sh mark E2-c recover && sudo kill -CONT "$pid"
# rollback if SIGCONT was forgotten: sudo kill -CONT "$pid"   (or delete the Pod)
EOF
		;;
	E3)
		cat <<'EOF'
# on the node that runs the target Pod (Q2: the Pod's own netns)
modinfo sch_netem > /dev/null && echo netem-available
cid=$(sudo k3s crictl ps | awk '/<pod name>/ {print $1; exit}')
pid=$(sudo k3s crictl inspect --output go-template --template '{{.info.pid}}' "$cid")
sudo nsenter -t "$pid" -n ip -br link        # find the interface name, usually eth0
scripts/exp.sh mark E3 inject && sudo nsenter -t "$pid" -n tc qdisc add dev eth0 root netem delay 200ms
# about 2 minutes later
scripts/exp.sh mark E3 recover && sudo nsenter -t "$pid" -n tc qdisc del dev eth0 root
sudo nsenter -t "$pid" -n tc qdisc show dev eth0     # no netem line left
# rollback: the same qdisc del line (the qdisc is gone with the Pod if it is deleted)
EOF
		;;
	E4)
		cat <<'EOF'
# before: labels, nodes, and the rehearsal (docs/experiments/PROCEDURES.md "E4")
kubectl -n online-boutique get pods -o wide --show-labels | grep -E 'frontend|productcatalogservice'
scripts/exp.sh mark E4 note "policy apply" && kubectl apply -f deploy/experiments/e4-deny-productcatalog.yaml
kubectl -n online-boutique rollout restart deploy/frontend
kubectl -n online-boutique rollout status deploy/frontend
kubectl -n online-boutique get pods | grep frontend
kubectl -n online-boutique get pod <new frontend pod> -o jsonpath='{.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
scripts/exp.sh mark E4 inject --at <that Ready time> "new frontend Pod Ready, measure from here"
# recovery
scripts/exp.sh mark E4 recover && kubectl delete -f deploy/experiments/e4-deny-productcatalog.yaml
# really restored: the first 200 for home in the ob-traffic log after the recover mark
scripts/exp.sh mark E4 restored --at <that line's time>
# rollback: the same delete line
EOF
		;;
	E5)
		cat <<'EOF'
# this shell must be on a node that stays up. The node to stop has neither the Hub nor CoreDNS.
# In UTM: Force Stop of the target VM (not Pause: a paused VM skews clocks and Heartbeat).
scripts/exp.sh mark E5 inject            # then press Force Stop at once
# recovery: start the VM in UTM
scripts/exp.sh mark E5 recover           # then press Start at once
kubectl get node <node> -o jsonpath='{.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
scripts/exp.sh mark E5 restored --at <that time>
# rollback: start the VM; then record the placement again: kubectl get pods -A -o wide
EOF
		;;
	E5-H)
		cat <<'EOF'
# this shell must be on a node that stays up. The node to stop has the Hub.
# optional, to see an open incident carry over: scale one service to 0 first (see E2-b), keep it,
# and save the bundle right before the stop:
scripts/exp.sh bundle E5-H pre-stop
# In UTM: Force Stop of the Hub node VM (not Pause).
scripts/exp.sh mark E5-H inject          # then press Force Stop at once
# after the node is NotReady and the new Hub Pod is Ready, write each time down:
kubectl get node <node> -o jsonpath='{range .spec.taints[*]}{.key}{" "}{.timeAdded}{"\n"}{end}'
scripts/exp.sh mark E5-H note --at <taint timeAdded> "taint"
kubectl -n observer-system get pods -l app.kubernetes.io/component=hub -o wide
kubectl -n observer-system get pod <new hub pod> -o jsonpath='{.status.conditions[?(@.type=="Ready")].lastTransitionTime}'
scripts/exp.sh mark E5-H note --at <that time> "hub-ready"
scripts/exp.sh bundle E5-H hub-ready      # ADR-007 D5: saved again after the new Hub is Ready
# recovery: start the VM in UTM
scripts/exp.sh mark E5-H recover
EOF
		;;
	NORMAL)
		cat <<'EOF'
# no fault. Leave the system alone for 1 hour with the traffic on, then:
scripts/exp.sh end NORMAL
# every incident opened in that hour is a false positive candidate
EOF
		;;
	esac
}

usage() {
	sed -n '2,19p' "$0" | sed 's/^# \{0,1\}//'
	echo "(the rest of the header of this script says what it records and which variables it reads)"
}

case "${1:-}" in
begin)
	shift
	cmd_begin "$@"
	;;
mark)
	shift
	cmd_mark "$@"
	;;
end)
	shift
	cmd_end "$@"
	;;
bundle)
	shift
	cmd_bundle "$@"
	;;
commands)
	shift
	cmd_commands "$@"
	;;
-h | --help | help | '')
	usage
	;;
*)
	usage >&2
	exit 2
	;;
esac
