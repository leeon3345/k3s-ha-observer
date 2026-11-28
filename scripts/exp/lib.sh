#!/usr/bin/env bash
# shellcheck disable=SC2015
# (SC2015: pf_ok and pf_fail only print and count; they cannot fail.)
# Common library of the fault experiments scripts/exp/e*.sh (E0~E5).
#
# Sourced, not run. Each experiment script sets a few variables and hook
# functions (see "Hooks" below) and ends with `exp_main "$@"`.
#
# WHAT RUNS WHERE. Everything runs on the Mac: kubectl with the K3s kubeconfig,
# ssh to master-1..3 (sudo -n), utmctl (E5), and the Hub's query API. The Hub
# token is read from the environment variable HUB_TOKEN only. It is handed to
# python3 through the environment, never through an argument list, a file or a
# log. Every file the experiments write passes through a filter that replaces
# IPv4 addresses with <ip>, and ssh is logged by node name.
#
# THE HUMAN RUNS THESE SCRIPTS (CLAUDE.md, Playbook 7.4/7.5): nobody else
# touches the cluster. --dry-run prints every command and runs none of them.
#
# Flow of one round (exp_run_round)
#   preflight -> baseline snapshot -> prepare (read-only discovery)
#   -> INJECT (time before/after) -> wait for the Hub to open an incident
#   -> detect snapshot -> keep the fault until HOLD seconds after the injection
#   -> RECOVER (time before/after) -> wait for the Hub to close the incident
#   -> FP_AFTER_S seconds of watching -> final snapshots and the export
#   -> summary.md
# trap EXIT/INT/TERM runs the recovery in every case; the recovery commands are
# safe to run any number of times.
#
# Hooks (functions defined by the experiment script)
#   exp_pre_run        optional, once, before traffic and preflight (read-only)
#   exp_variant_setup  optional, per round: set EXP_* for $VARIANT
#   exp_prepare        discover the target (read-only); set what the hooks need
#   exp_inject         the fault. Run commands through run/kc/nssh only.
#   exp_recover        undo it. IDEMPOTENT. Must work with partly unset state.
#   exp_after_recover  optional: wait for the system to be really back; call
#                      exp_restored to record an observer-independent time
#   exp_tick           optional, every EXP_TICK_S seconds while the fault holds
#   exp_extra_preflight optional: more checks (return non-zero to fail)
#   exp_parse_extra    optional: extra command-line options
# Variables of the experiment script
#   EXP_ID EXP_TITLE EXP_VARIANTS ("a:R,b:1": R = --repeat) EXP_HOLD
#   EXP_DETECT_TIMEOUT EXP_RECOVER_TIMEOUT EXP_TICK_S EXP_NO_INJECT
#   per round: EXP_EXPECT (detect|none) EXP_PRIMARY_KINDS EXP_PRIMARY_TARGETS
#              EXP_RELATED EXP_FORBID EXP_NOTE
#
# bash 3.2 (the macOS /bin/bash) is enough.

EXP_LIB_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
EXP_REPO_ROOT=$(cd "$EXP_LIB_DIR/../.." && pwd)
EXP_TOOL="$EXP_LIB_DIR/exp_tool.py"

# shellcheck source=config.local.env
# shellcheck source-path=SCRIPTDIR
# shellcheck disable=SC1091
[ -f "$EXP_LIB_DIR/config.local.env" ] && . "$EXP_LIB_DIR/config.local.env"
# shellcheck source-path=SCRIPTDIR
# shellcheck source=config.env
. "$EXP_LIB_DIR/config.env"

# exp_tool.py reads this one from its environment.
export DETECT_TOLERANCE_MS

DRY_RUN=0
REPEAT=3
SHOTS=0
NO_TRAFFIC=0
RECOVER_ONLY=0
RECOVER_MODE=0
VARIANTS_OVERRIDE=""
HOLD_OVERRIDE=""
RUN_DIR=""
TRACE=""
COMMANDS_LOG=""
ROUND=0
VARIANT=""
ROUND_ACTIVE=0
CLEANED=0
RESIDUE_LOGGED=0
WATCH_PID=""
TRAFFIC_PID=""
TRAFFIC_LOG_TMP=""
HUB_OFFSET_MS=""
INJ0=""
INJ1=""
REC0=""
REC1=""
DET_STATUS="none"
EXP_DETECT_TIMEOUT=$DETECT_TIMEOUT
EXP_RECOVER_TIMEOUT=$RECOVER_TIMEOUT
EXP_TICK_S=${EXP_TICK_S:-30}
EXP_NO_INJECT=${EXP_NO_INJECT:-0}
EXP_EXPECT=${EXP_EXPECT:-detect}
EXP_RELATED=${EXP_RELATED:-}
EXP_FORBID=${EXP_FORBID:-}
EXP_NOTE=${EXP_NOTE:-}
EXP_NO_RECOVERY_ACTION=${EXP_NO_RECOVERY_ACTION:-0}

read -r -a KC <<<"$KUBECTL"
read -r -a SSHO <<<"$SSH_OPTS"

# ----------------------------------------------------------------- small utils

now_ms() {
	perl -MTime::HiRes=time -e 'printf "%d\n", time() * 1000' 2>/dev/null ||
		python3 -c 'import time; print(int(time.time() * 1000))'
}

utc_str() { date -u +%Y-%m-%dT%H:%M:%SZ; }

ms_str() {
	python3 -I -c 'import sys,datetime as d; t=int(sys.argv[1]); print(d.datetime.fromtimestamp(t/1000, tz=d.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.") + "%03dZ" % (t % 1000))' "$1"
}

# Replace IPv4 addresses. Used on everything that is stored.
redact() { sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/<ip>/g'; }

say() { printf '[%s] %s\n' "$(date -u +%H:%M:%S)" "$*" >&2; }
warn() { printf '[%s] WARNING: %s\n' "$(date -u +%H:%M:%S)" "$*" >&2; }

die() {
	printf '[%s] ERROR: %s\n' "$(date -u +%H:%M:%S)" "$*" >&2
	exit 1
}

dry() { [ "$DRY_RUN" = 1 ]; }

hubtool() { python3 -I "$EXP_TOOL" "$@"; }

# ev TYPE [key=value ...]: one line of events.jsonl, time = now.
ev() {
	dry && return 0
	[ -n "$RUN_DIR" ] || return 0
	EXP_ROUND="${ROUND:-}" EXP_VARIANT="${VARIANT:-}" hubtool event --file "$RUN_DIR/events.jsonl" --type "$@"
}

# ev_at MS TYPE [key=value ...]: the same with a time taken earlier.
ev_at() {
	local t=$1 type=$2
	shift 2
	dry && return 0
	[ -n "$RUN_DIR" ] || return 0
	EXP_ROUND="${ROUND:-}" EXP_VARIANT="${VARIANT:-}" hubtool event --file "$RUN_DIR/events.jsonl" --type "$type" --t "$t" "$@"
}

# log_cmd TEXT: the command as it will run, kept as the "used commands" proof.
log_cmd() {
	local text
	text=$(printf '%s' "$1" | redact)
	if dry; then
		printf '[dry-run] $ %s\n' "$text" >&2
	elif [ -n "$COMMANDS_LOG" ]; then
		printf '%s $ %s\n' "$(ms_str "$(now_ms)")" "$text" >>"$COMMANDS_LOG"
	fi
}

# fmt_cmd ARG...: the command as one line a person could paste: arguments with
# spaces or shell characters are single-quoted.
fmt_cmd() {
	local a out="" sq="'" esc
	esc="'\\''"
	for a in "$@"; do
		case "$a" in
		'' | *[!A-Za-z0-9_./:=@%+,-]*) out="$out $sq${a//$sq/$esc}$sq" ;;
		*) out="$out $a" ;;
		esac
	done
	printf '%s' "${out# }"
}

# run CMD...: log, then run. Returns the command's status. Nothing in dry-run.
run() {
	log_cmd "$(fmt_cmd "$@")"
	dry && return 0
	"$@"
}

# qrun VAR PLACEHOLDER CMD...: capture stdout (stderr dropped) into VAR.
# In dry-run VAR is PLACEHOLDER. The locals have odd names so that a caller's
# variable called `out` or `var` is not shadowed (bash scoping is dynamic).
qrun() {
	local _qv=$1 _qp=$2 _qo _qr
	shift 2
	log_cmd "$(fmt_cmd "$@")"
	if dry; then
		printf -v "$_qv" '%s' "$_qp"
		return 0
	fi
	_qo=$("$@" 2>/dev/null)
	_qr=$?
	printf -v "$_qv" '%s' "$_qo"
	return $_qr
}

kc() { run "${KC[@]}" --request-timeout=30s "$@"; }
qkc() {
	local _kv=$1 _kp=$2
	shift 2
	qrun "$_kv" "$_kp" "${KC[@]}" --request-timeout=30s "$@"
}

# --- nodes ---------------------------------------------------------------

node_field() { # node-name list-of-values
	local want=$1 vals=$2 n i=0 arr
	read -r -a arr <<<"$vals"
	for n in $NODE_NAMES; do
		if [ "$n" = "$want" ]; then
			printf '%s' "${arr[$i]:-}"
			return 0
		fi
		i=$((i + 1))
	done
	return 1
}
node_ip() { node_field "$1" "$NODE_IPS"; }
node_vm() { node_field "$1" "$UTM_VMS"; }
node_target() { printf '%s@%s' "$NODE_USER" "$(node_ip "$1")"; }

# node_from_ip IP -> node name
node_from_ip() {
	local want=$1 n i=0 ip
	for n in $NODE_NAMES; do
		i=$((i + 1))
		ip=$(node_field "$n" "$NODE_IPS")
		[ "$ip" = "$want" ] && {
			printf '%s' "$n"
			return 0
		}
	done
	return 1
}

# nssh NODE CMDSTRING: run on a node over ssh (logged by node name).
nssh() {
	local _nn=$1 _nc=$2
	log_cmd "ssh $_nn -- $(fmt_cmd "$_nc")"
	dry && return 0
	ssh "${SSHO[@]}" "$(node_target "$_nn")" -- "$_nc"
}

qnssh() { # VAR PLACEHOLDER NODE CMDSTRING
	local _nv=$1 _np=$2 _nn=$3 _nc=$4 _no _nr
	log_cmd "ssh $_nn -- $(fmt_cmd "$_nc")"
	if dry; then
		printf -v "$_nv" '%s' "$_np"
		return 0
	fi
	_no=$(ssh "${SSHO[@]}" "$(node_target "$_nn")" -- "$_nc" 2>/dev/null)
	_nr=$?
	printf -v "$_nv" '%s' "$_no"
	return $_nr
}

# discover_pod SVC PODVAR NODEVAR: the running Pod of a Deployment (app=SVC).
discover_pod() {
	local svc=$1 pv=$2 nv=$3 out
	qkc out "${svc}-pod node-x" -n "$NS" get pods -l "app=$svc" --field-selector=status.phase=Running \
		-o 'jsonpath={.items[0].metadata.name} {.items[0].spec.nodeName}'
	local a b
	read -r a b <<<"$out"
	if [ -z "$a" ] || [ -z "$b" ]; then
		# Recovery-only mode must not abort: there may be nothing to recover.
		[ "$RECOVER_MODE" = 1 ] && return 1
		die "no running Pod with app=$svc in $NS"
	fi
	printf -v "$pv" '%s' "$a"
	printf -v "$nv" '%s' "$b"
}

# ctr_pid NODE POD PIDVAR [soft]: host PID of the Pod's main container (crictl).
# With "soft" a failure returns 1 instead of stopping the script (recovery code).
ctr_pid() {
	local node=$1 pod=$2 pv=$3 soft=${4:-} out cmd
	cmd="cid=\$(sudo -n $CRICTL ps -q --state running --label io.kubernetes.pod.name=$pod --label io.kubernetes.pod.namespace=$NS | head -n 1); [ -n \"\$cid\" ] && sudo -n $CRICTL inspect --output go-template --template '{{.info.pid}}' \"\$cid\""
	qnssh out 4242 "$node" "$cmd"
	case "$out" in
	'' | *[!0-9]*)
		[ "$soft" = soft ] && return 1
		die "could not read the container PID of $pod on $node (got: '$out')"
		;;
	esac
	printf -v "$pv" '%s' "$out"
}

# ---------------------------------------------------------------- run folder

setup_run() {
	local root stamp
	root=${RESULTS_ROOT:-$EXP_REPO_ROOT/docs/experiments}
	stamp=$(date -u +%Y%m%dT%H%M%SZ)
	if dry; then
		RUN_DIR=""
		return 0
	fi
	RUN_DIR="$root/${EXP_DIR_NAME:-$EXP_ID}/runs/${stamp}"
	mkdir -p "$RUN_DIR/snapshots" || die "cannot create $RUN_DIR"
	COMMANDS_LOG="$RUN_DIR/commands.log"
	TRACE="$RUN_DIR/incident-trace.jsonl"
	: >"$COMMANDS_LOG"
	printf '{"experiment": "%s", "started": "%s", "repeat": %s}\n' \
		"$EXP_ID" "$(utc_str)" "$REPEAT" >"$RUN_DIR/meta.json"
	say "results: ${RUN_DIR#"$EXP_REPO_ROOT"/}"
	ev run_start "experiment=$EXP_ID" "repeat=$REPEAT" "title=$EXP_TITLE"
}

# --------------------------------------------------------------- the watcher

start_watcher() {
	dry && {
		log_cmd "hub watch: GET /api/v1/incidents every 1 s -> incident-trace.jsonl (python3 exp_tool.py watch)"
		return 0
	}
	if [ -n "$WATCH_PID" ] && kill -0 "$WATCH_PID" 2>/dev/null; then return 0; fi
	hubtool watch --trace "$TRACE" &
	WATCH_PID=$!
	say "incident watcher started"
}

stop_watcher() {
	if [ -n "$WATCH_PID" ]; then
		kill "$WATCH_PID" 2>/dev/null
		wait "$WATCH_PID" 2>/dev/null
		WATCH_PID=""
	fi
}

# ------------------------------------------------------------------ traffic

traffic_running() {
	[ -n "$TRAFFIC_PID" ] && kill -0 "$TRAFFIC_PID" 2>/dev/null && return 0
	pgrep -f 'ob-traffic\.sh' >/dev/null 2>&1
}

traffic_ensure() {
	[ "$NO_TRAFFIC" = 1 ] && return 0
	if dry; then
		log_cmd "pgrep -f ob-traffic.sh || OB_BASE=\$FRONTEND_URL scripts/ob-traffic.sh run &   # starts traffic when none runs"
		return 0
	fi
	if traffic_running; then
		say "traffic generator already running"
		return 0
	fi
	if [ "$TRAFFIC_AUTOSTART" != 1 ]; then
		warn "no traffic generator is running and TRAFFIC_AUTOSTART is not 1"
		return 0
	fi
	TRAFFIC_LOG_TMP=$(mktemp "${TMPDIR:-/tmp}/exp-traffic.XXXXXX")
	log_cmd "OB_BASE=$FRONTEND_URL OB_LOG=<tmp> scripts/ob-traffic.sh run &"
	OB_BASE="$FRONTEND_URL" OB_LOG="$TRAFFIC_LOG_TMP" bash "$EXP_REPO_ROOT/scripts/ob-traffic.sh" run >/dev/null 2>&1 &
	TRAFFIC_PID=$!
	ev traffic_on
	say "traffic generator started (pid $TRAFFIC_PID)"
	sleep 5
}

traffic_stop() {
	if [ -n "$TRAFFIC_PID" ]; then
		kill "$TRAFFIC_PID" 2>/dev/null
		wait "$TRAFFIC_PID" 2>/dev/null
		ev traffic_off
		TRAFFIC_PID=""
	fi
	if [ -n "$TRAFFIC_LOG_TMP" ] && [ -f "$TRAFFIC_LOG_TMP" ]; then
		[ -n "$RUN_DIR" ] && redact <"$TRAFFIC_LOG_TMP" >"$RUN_DIR/ob-traffic.log"
		rm -f "$TRAFFIC_LOG_TMP"
		TRAFFIC_LOG_TMP=""
	fi
}

# ---------------------------------------------------------------- preflight

# The check each node runs for leftovers of an earlier experiment. @NS@ and
# @CRICTL@ are filled in. Prints NO_SUDO, STOPPED:, NETEM:, IPTABLES: lines.
residue_script() {
	local s
	s=$(
		cat <<'EOS'
sudo -n true 2>/dev/null || { echo NO_SUDO; exit 0; }
ps -eo stat=,pid=,comm= | awk '$1 ~ /^T/ { print "STOPPED:" $3 "[" $2 "]" }'
for cid in $(sudo -n @CRICTL@ ps -q --label io.kubernetes.pod.namespace=@NS@ 2>/dev/null); do
  pid=$(sudo -n @CRICTL@ inspect --output go-template --template '{{.info.pid}}' "$cid" 2>/dev/null)
  [ -n "$pid" ] || continue
  name=$(sudo -n @CRICTL@ inspect --output go-template --template '{{index .status.labels "io.kubernetes.pod.name"}}' "$cid" 2>/dev/null)
  sudo -n nsenter -t "$pid" -n tc qdisc show dev eth0 2>/dev/null | grep -q netem && echo "NETEM:${name:-$cid}"
  sudo -n nsenter -t "$pid" -n iptables-save 2>/dev/null | grep -q k3s-exp && echo "IPTABLES:${name:-$cid}"
done
sudo -n iptables-save 2>/dev/null | grep -q k3s-exp && echo "IPTABLES:node"
echo DONE
EOS
	)
	s=${s//@NS@/$NS}
	s=${s//@CRICTL@/$CRICTL}
	printf '%s' "$s"
}

PF_FAILS=0
pf_ok() { say "  ok    $1"; }
pf_fail() {
	say "  FAIL  $1"
	PF_FAILS=$((PF_FAILS + 1))
}

preflight() {
	local out rc n script t0 t1 ep lines http off abs
	PF_FAILS=0
	say "preflight"
	if dry; then
		say "  [dry-run] the checks below are printed, not run"
	fi
	# 1. tools and the token
	for n in kubectl ssh python3 perl curl; do
		command -v "$n" >/dev/null 2>&1 && pf_ok "tool $n" || pf_fail "tool $n is missing"
	done
	if ! dry && [ -z "${HUB_TOKEN:-}" ]; then
		pf_fail "HUB_TOKEN is not set (read -rs HUB_TOKEN && export HUB_TOKEN)"
	fi
	# 2. kubectl reaches the cluster
	if qkc out ok get ns "$NS" -o name; then
		[ -n "$out" ] && pf_ok "kubectl reaches the cluster ($out)" || pf_fail "kubectl returned nothing for namespace $NS"
	else
		pf_fail "kubectl cannot read namespace $NS"
	fi
	# 3. Hub: every service UP, no open incident
	log_cmd "GET /api/v1/summary and /api/v1/incidents on the Hub (python3 exp_tool.py hub-check)"
	if ! dry; then
		out=$(hubtool hub-check 2>&1)
		rc=$?
		[ $rc -eq 0 ] && pf_ok "hub: ${out#OK }" || pf_fail "hub: ${out#FAIL }"
	fi
	# 4. clocks: the nodes among themselves, and the Hub against the Mac
	lines=""
	for n in $NODE_NAMES; do
		t0=$(now_ms)
		qnssh ep 1700000000.000000000 "$n" 'date -u +%s.%N'
		t1=$(now_ms)
		lines="$lines$n $t0 $t1 ${ep:-0}
"
	done
	if ! dry; then
		out=$(printf '%s' "$lines" | hubtool clockdiff --max-s "$CLOCK_MAX_SKEW_S" 2>&1)
		rc=$?
		[ $rc -eq 0 ] && pf_ok "node clocks: ${out#OK }" || pf_fail "node clocks: ${out#FAIL }"
		off=$(hubtool hub-clock 2>/dev/null)
		if [ -n "$off" ]; then
			HUB_OFFSET_MS=$off
			abs=${off#-}
			if [ "$abs" -le $((CLOCK_MAX_SKEW_S * 1000)) ]; then
				pf_ok "Hub clock minus Mac clock: ${off} ms"
			else
				pf_fail "Hub clock minus Mac clock: ${off} ms (limit ${CLOCK_MAX_SKEW_S}s). See scripts/clock-check.sh"
			fi
		else
			pf_fail "could not measure the Hub clock"
		fi
	fi
	# 5. traffic: frontend answers, a generator runs
	qrun http 200 curl -s -o /dev/null -m 6 -w '%{http_code}' "$FRONTEND_URL/"
	[ "$http" = 200 ] && pf_ok "frontend answers 200" || pf_fail "frontend answered '$http' at the frontend URL"
	if ! dry; then
		traffic_running && pf_ok "traffic generator is running" || pf_fail "no traffic generator (scripts/ob-traffic.sh run) is running"
	fi
	# 6. leftovers of an earlier experiment
	script=$(residue_script)
	for n in $NODE_NAMES; do
		if [ "$RESIDUE_LOGGED" = 1 ]; then
			log_cmd "ssh $n -- <the same residue check script as above>"
			if dry; then out="DONE"; else
				out=$(ssh "${SSHO[@]}" "$(node_target "$n")" -- "$script" 2>/dev/null)
			fi
		else
			qnssh out DONE "$n" "$script"
			RESIDUE_LOGGED=1
		fi
		if dry; then continue; fi
		case "$out" in
		*NO_SUDO*) pf_fail "$n: sudo -n does not work (passwordless sudo is needed)" ;;
		*DONE*)
			out=$(printf '%s\n' "$out" | grep -E '^(STOPPED|NETEM|IPTABLES):' | tr '\n' ' ')
			[ -z "$out" ] && pf_ok "$n: no leftover (tc, iptables, stopped process)" || pf_fail "$n: leftover $out"
			;;
		*) pf_fail "$n: the residue check did not complete (ssh failed?)" ;;
		esac
	done
	qkc out "" -n "$NS" get deploy -o 'jsonpath={range .items[*]}{.metadata.name}={.spec.replicas}{"\n"}{end}'
	if ! dry; then
		out=$(printf '%s\n' "$out" | grep -E '=0$' | tr '\n' ' ')
		[ -z "$out" ] && pf_ok "no Deployment at replicas 0" || pf_fail "replicas 0: $out"
	fi
	qkc out "" -n "$NS" get networkpolicy -o name
	if ! dry; then
		[ -z "$out" ] && pf_ok "no NetworkPolicy left in $NS" || pf_fail "NetworkPolicy present: $(printf '%s' "$out" | tr '\n' ' ')"
	fi
	if declare -F exp_extra_preflight >/dev/null; then
		exp_extra_preflight || true
	fi
	if dry; then
		say "preflight: dry-run, the checks were printed and not run"
		return 0
	fi
	if [ "$PF_FAILS" -eq 0 ]; then
		say "preflight passed"
		ev preflight ok=1
		return 0
	fi
	say "preflight FAILED ($PF_FAILS)"
	ev preflight ok=0 "fails=$PF_FAILS"
	return 1
}

preflight_wait() {
	local deadline
	deadline=$(($(date +%s) + PREFLIGHT_WAIT_S))
	while :; do
		preflight && return 0
		[ "$(date +%s)" -ge "$deadline" ] && die "the preflight did not pass within ${PREFLIGHT_WAIT_S}s"
		say "waiting 20 s and checking again (the previous round's incidents may still close)"
		sleep 20
	done
}

# ------------------------------------------------------- snapshots and shots

snap() { # LABEL
	local prefix="r${ROUND}-${VARIANT}-$1"
	log_cmd "GET /api/v1/{summary,services,nodes,incidents,topology} -> snapshots/${prefix}-*.json"
	dry && return 0
	hubtool snapshot --dir "$RUN_DIR/snapshots" --prefix "$prefix" || warn "snapshot $1 incomplete"
	ev snapshot "label=$1"
}

pods_snap() { # LABEL
	local f
	log_cmd "kubectl -n $NS get pods -o custom-columns=NAME,PHASE,READY,RESTARTS,NODE   # -> snapshots/r${ROUND}-${VARIANT}-$1-pods.txt"
	dry && return 0
	f="$RUN_DIR/snapshots/r${ROUND}-${VARIANT}-$1-pods.txt"
	"${KC[@]}" --request-timeout=30s -n "$NS" get pods \
		-o 'custom-columns=NAME:.metadata.name,PHASE:.status.phase,READY:.status.containerStatuses[0].ready,RESTARTS:.status.containerStatuses[0].restartCount,NODE:.spec.nodeName' 2>/dev/null |
		redact >"$f"
}

shots_available() {
	python3 -c 'import playwright' >/dev/null 2>&1
}

shot() { # LABEL
	[ "$SHOTS" = 1 ] || return 0
	local out="$RUN_DIR/screenshots/r${ROUND}-${VARIANT}-$1.png"
	if dry; then
		log_cmd "python3 scripts/exp/shot.py --out screenshots/r${ROUND}-${VARIANT}-$1.png   # 1440x900, login cookie kept in memory"
		return 0
	fi
	mkdir -p "$RUN_DIR/screenshots"
	log_cmd "python3 scripts/exp/shot.py --out screenshots/r${ROUND}-${VARIANT}-$1.png"
	python3 "$EXP_LIB_DIR/shot.py" --out "$out" || warn "screenshot $1 failed"
	ev shot "label=$1"
}

# ---------------------------------------------------- waits and the round

sleep_until_ms() {
	local target=$1 now
	while :; do
		now=$(now_ms)
		[ "$now" -ge "$target" ] && return 0
		sleep 1
	done
}

wait_detect() {
	local deadline_ms out rc now cap det_id det_sev
	DET_STATUS="none"
	if dry; then
		say "[dry-run] would poll the incident trace every 1 s for up to ${EXP_DETECT_TIMEOUT}s: kinds=${EXP_PRIMARY_KINDS:-*} targets=${EXP_PRIMARY_TARGETS:-*}"
		return 0
	fi
	deadline_ms=$((INJ0 + EXP_DETECT_TIMEOUT * 1000))
	cap=$((INJ0 + EXP_HOLD * 1000))
	[ "$deadline_ms" -gt "$cap" ] && deadline_ms=$cap
	say "waiting for the Hub to open an incident (kinds=${EXP_PRIMARY_KINDS:-*}, targets=${EXP_PRIMARY_TARGETS:-*}, up to ${EXP_DETECT_TIMEOUT}s)"
	while :; do
		out=$(hubtool find --trace "$TRACE" --since-ms "$INJ0" --kinds "$EXP_PRIMARY_KINDS" --targets "$EXP_PRIMARY_TARGETS")
		rc=$?
		now=$(now_ms)
		if [ $rc -eq 0 ]; then
			DET_STATUS="confirmed"
			read -r det_id det_sev <<<"$out"
			ev_at "$now" detect_found "incident=$det_id" "severity=${det_sev:-}" "latency_ms=$((now - INJ0))"
			say "DETECTED $det_id (${det_sev:-?}) after $(((now - INJ0) / 1000)).$(((now - INJ0) % 1000 / 100)) s (script first saw it; opened_at is in the report)"
			return 0
		elif [ $rc -eq 3 ]; then
			DET_STATUS="suspected"
		fi
		if [ "$now" -ge "$deadline_ms" ]; then
			ev_at "$now" detect_timeout "status=$DET_STATUS"
			say "NO CONFIRMED INCIDENT within the wait (status: $DET_STATUS)"
			return 1
		fi
		sleep 1
	done
}

wait_recover() {
	local deadline now out rc
	if dry; then
		say "[dry-run] would poll until the target incident(s) are closed (up to ${EXP_RECOVER_TIMEOUT}s)"
		return 0
	fi
	hubtool find --trace "$TRACE" --since-ms "$INJ0" --kinds "$EXP_PRIMARY_KINDS" --targets "$EXP_PRIMARY_TARGETS" >/dev/null
	rc=$?
	if [ $rc -eq 1 ]; then
		ev recover_skipped reason=no-incident
		say "no incident to wait for on recovery"
		return 0
	fi
	deadline=$(($(now_ms) + EXP_RECOVER_TIMEOUT * 1000))
	say "waiting for the Hub to close the incident (up to ${EXP_RECOVER_TIMEOUT}s)"
	while :; do
		out=$(hubtool closed --trace "$TRACE" --since-ms "$INJ0" --kinds "$EXP_PRIMARY_KINDS" --targets "$EXP_PRIMARY_TARGETS")
		rc=$?
		now=$(now_ms)
		if [ $rc -eq 0 ]; then
			ev_at "$now" recover_found "incident=$out" "latency_ms=$((now - REC0))"
			say "CLOSED $out after $(((now - REC0) / 1000)) s from the recovery action"
			return 0
		fi
		if [ "$now" -ge "$deadline" ]; then
			ev_at "$now" recover_timeout
			warn "the incident did not close within ${EXP_RECOVER_TIMEOUT}s"
			return 1
		fi
		sleep 1
	done
}

# exp_restored WHAT [MS]: an observer-independent "really back" time.
exp_restored() {
	local what=$1 t=${2:-}
	[ -n "$t" ] || t=$(now_ms)
	ev_at "$t" restored "what=$what"
	say "restored signal: $what"
}

exp_note() { # TEXT
	say "note: $1"
	ev note "msg=$1"
}

hold_fault() {
	local end_ms now elapsed next_tick=0
	if dry; then
		say "[dry-run] would keep the fault until ${EXP_HOLD}s after the injection (tick every ${EXP_TICK_S}s)"
		return 0
	fi
	end_ms=$((INJ0 + EXP_HOLD * 1000))
	say "holding the fault for ${EXP_HOLD}s from the injection"
	while :; do
		now=$(now_ms)
		[ "$now" -ge "$end_ms" ] && break
		elapsed=$(((now - INJ0) / 1000))
		if [ "$elapsed" -ge "$next_tick" ]; then
			next_tick=$((elapsed + EXP_TICK_S))
			start_watcher
			say "  ... ${elapsed}s of ${EXP_HOLD}s"
			if declare -F exp_tick >/dev/null; then exp_tick "$elapsed"; fi
		fi
		sleep 1
	done
}

exp_run_round() { # N VARIANT
	local rc
	ROUND=$1
	VARIANT=$2
	export EXP_ROUND=$ROUND EXP_VARIANT=$VARIANT
	EXP_EXPECT=detect
	EXP_RELATED=""
	EXP_FORBID=""
	EXP_NOTE=""
	EXP_NO_RECOVERY_ACTION=0
	if declare -F exp_variant_setup >/dev/null; then exp_variant_setup; fi
	[ -n "$HOLD_OVERRIDE" ] && EXP_HOLD=$HOLD_OVERRIDE
	say "================ round $ROUND: $EXP_TITLE [$VARIANT] ================"
	if [ "$ROUND" -gt 1 ] && ! dry; then preflight_wait; fi
	ev round_start "variant=$VARIANT" "expect=$EXP_EXPECT" "primary_kinds=$EXP_PRIMARY_KINDS" \
		"primary_targets=$EXP_PRIMARY_TARGETS" "related=$EXP_RELATED" "forbid=$EXP_FORBID" \
		"hold_s=$EXP_HOLD" "hub_offset_ms=${HUB_OFFSET_MS:-0}" "note=$EXP_NOTE"
	snap baseline
	pods_snap baseline
	shot baseline
	exp_prepare

	if [ "$EXP_NO_INJECT" = 1 ]; then
		INJ0=$(now_ms)
		say "no fault in this experiment: watching for ${EXP_HOLD}s"
		if dry; then
			say "[dry-run] would watch for ${EXP_HOLD}s and record every open incident as a false positive"
		else
			hold_fault_baseline
		fi
		snap final
		finish_round
		return 0
	fi

	# ---- inject
	ROUND_ACTIVE=1
	INJ0=$(now_ms)
	say "INJECT at $(ms_str "$INJ0")"
	exp_inject
	rc=$?
	INJ1=$(now_ms)
	ev_at "$INJ0" inject_before
	ev_at "$INJ1" inject_after "rc=$rc"
	if [ $rc -ne 0 ]; then
		warn "the injection command failed (rc=$rc); recovering"
		die "injection failed"
	fi
	wait_detect
	snap detect
	shot detect
	hold_fault

	# ---- recover
	if [ "$EXP_NO_RECOVERY_ACTION" = 1 ]; then
		# Nobody acts: the system repairs itself (a deleted Pod is recreated).
		REC0=$INJ1
		say "no recovery action in this variant: the system repairs itself"
		ev note "msg=no recovery action; recovery time is counted from the injection"
	else
		REC0=$(now_ms)
		say "RECOVER at $(ms_str "$REC0")"
		exp_recover
		rc=$?
		REC1=$(now_ms)
		ev_at "$REC0" recover_before
		ev_at "$REC1" recover_after "rc=$rc"
		[ $rc -eq 0 ] || warn "the recovery command returned $rc (it is retried by the exit trap)"
	fi
	ROUND_ACTIVE=0
	if declare -F exp_after_recover >/dev/null; then exp_after_recover; fi
	wait_recover
	snap recovered
	shot recovered
	pods_snap recovered
	if dry; then
		say "[dry-run] would watch ${FP_AFTER_S}s more for false positives"
	else
		say "watching ${FP_AFTER_S}s more for false positives"
		sleep "$FP_AFTER_S"
	fi
	finish_round
}

# The baseline run has no injection: hold, with the watcher kept alive.
hold_fault_baseline() {
	local end_ms now last_say=0
	end_ms=$((INJ0 + EXP_HOLD * 1000))
	while :; do
		now=$(now_ms)
		[ "$now" -ge "$end_ms" ] && break
		start_watcher
		if [ $(((now - INJ0) / 60000)) -ge "$last_say" ]; then
			say "  ... $(((now - INJ0) / 60000)) of $((EXP_HOLD / 60)) minutes"
			last_say=$((last_say + 5))
		fi
		sleep 5
	done
}

# The Hub's "incident transition" log lines (TASK-017) of the experiment window,
# masked, as snapshots/rN-<variant>-hub-transitions.jsonl. The window is the
# false-positive window: injection - FP_BEFORE_S to now. An image without that
# log gives no line and the report says "전이 근거 로그 없음". The Pod log is the
# only place these lines exist, so it is read right after the round.
save_hub_log() { # NOW_MS
	local since_ms since n out
	out="snapshots/r${ROUND}-${VARIANT}-hub-transitions.jsonl"
	if dry; then
		since="<injection minus ${FP_BEFORE_S}s as RFC 3339>"
	else
		since_ms=$((${INJ0:-$1} - FP_BEFORE_S * 1000))
		since=$(ms_str "$since_ms")
	fi
	log_cmd "$(fmt_cmd "${KC[@]}" --request-timeout=60s -n "$HUB_NS" logs deploy/observer-hub "--since-time=$since") | python3 exp_tool.py transitions --out $out"
	dry && return 0
	n=$("${KC[@]}" --request-timeout=60s -n "$HUB_NS" logs deploy/observer-hub "--since-time=$since" 2>/dev/null |
		hubtool transitions --out "$RUN_DIR/$out" --since-ms "$since_ms" --until-ms "$(($1 + 1000))")
	ev hub_log "transition_lines=${n:-0}"
	say "Hub log: ${n:-0} transition line(s) saved"
}

finish_round() {
	local now
	if dry; then
		log_cmd "GET /api/v1/export?since=...&until=... -> snapshots/r${ROUND}-${VARIANT}-export.json"
		save_hub_log ""
		log_cmd "python3 exp_tool.py report <run dir>   # -> summary.md, results.json"
		return 0
	fi
	now=$(now_ms)
	hubtool export --dir "$RUN_DIR/snapshots" --prefix "r${ROUND}-${VARIANT}" \
		--since-ms "$((${INJ0:-$now} - (FP_BEFORE_S + 300) * 1000))" --until-ms "$now" || warn "export failed"
	save_hub_log "$now"
	ev_at "$now" round_end
	hubtool report "$RUN_DIR" --fp-before "$FP_BEFORE_S" --fp-after "$FP_AFTER_S" >/dev/null || warn "report failed"
	say "summary updated: ${RUN_DIR#"$EXP_REPO_ROOT"/}/summary.md"
}

# ------------------------------------------------------------ trap and main

exp_cleanup() {
	[ "$CLEANED" = 1 ] && return 0
	CLEANED=1
	set +e
	if [ "$ROUND_ACTIVE" = 1 ]; then
		say "cleanup: running the recovery (safe to repeat)"
		if ! exp_recover; then
			printf '\n!!! THE RECOVERY FAILED. Run it again by hand: %s --recover\n\n' "$0" >&2
		fi
		ev recovery_by_trap
	fi
	stop_watcher
	traffic_stop
	if [ -n "$RUN_DIR" ] && [ -f "$RUN_DIR/events.jsonl" ]; then
		hubtool report "$RUN_DIR" --fp-before "$FP_BEFORE_S" --fp-after "$FP_AFTER_S" >/dev/null 2>&1
		say "results: ${RUN_DIR#"$EXP_REPO_ROOT"/}"
	fi
}

exp_on_signal() {
	say "signal $1 received: recovering before exit"
	exit 130
}

exp_usage() {
	cat >&2 <<EOF
usage: $(basename "$0") [--dry-run] [--repeat N] [--variants a:N,b:N] [--hold SECONDS]
                        [--shots] [--no-traffic] [--recover]
  --dry-run   print every command; run none
  --repeat N  rounds per variant (default 3; a variant count of R follows it)
  --variants  choose the variants and their counts, e.g. scale:3,delete:1
  --hold S    keep the fault S seconds instead of the experiment's default
  --shots     dashboard screenshots 1440x900 at baseline/detect/recovered
              (needs python3 -m playwright; the login cookie stays in memory)
  --no-traffic  do not start scripts/ob-traffic.sh
  --recover   only run this experiment's recovery commands now, then exit
  HUB_TOKEN   read-only dashboard token, from the environment only
EOF
}

exp_parse_args() {
	EXP_EXTRA_SHIFT=0
	while [ $# -gt 0 ]; do
		case "$1" in
		--dry-run) DRY_RUN=1 ;;
		--repeat)
			REPEAT=${2:-}
			shift
			case "$REPEAT" in '' | *[!0-9]* | 0) die "--repeat needs a positive number" ;; esac
			;;
		--variants)
			VARIANTS_OVERRIDE=${2:-}
			shift
			;;
		--hold)
			HOLD_OVERRIDE=${2:-}
			shift
			case "$HOLD_OVERRIDE" in '' | *[!0-9]* | 0) die "--hold needs seconds" ;; esac
			;;
		--shots) SHOTS=1 ;;
		--no-traffic) NO_TRAFFIC=1 ;;
		--recover) RECOVER_ONLY=1 ;;
		-h | --help)
			exp_usage
			exit 0
			;;
		*)
			if declare -F exp_parse_extra >/dev/null; then
				EXP_EXTRA_SHIFT=0
				exp_parse_extra "$@"
				if [ "$EXP_EXTRA_SHIFT" -gt 0 ]; then
					shift $((EXP_EXTRA_SHIFT - 1))
					shift
					continue
				fi
			fi
			exp_usage
			die "unknown option: $1"
			;;
		esac
		shift
	done
}

# Expand "a:R,b:1" into lines "variant" in run order (index first, then variant).
expand_rounds() {
	local spec max=0 name cnt i out="" list
	list=${VARIANTS_OVERRIDE:-$EXP_VARIANTS}
	list=${list//,/ }
	for spec in $list; do
		cnt=${spec#*:}
		[ "$cnt" = "$spec" ] && cnt=1
		[ "$cnt" = R ] && cnt=$REPEAT
		[ "$cnt" -gt "$max" ] && max=$cnt
	done
	i=1
	while [ "$i" -le "$max" ]; do
		for spec in $list; do
			name=${spec%%:*}
			cnt=${spec#*:}
			[ "$cnt" = "$spec" ] && cnt=1
			[ "$cnt" = R ] && cnt=$REPEAT
			[ "$i" -le "$cnt" ] && out="$out$name "
		done
		i=$((i + 1))
	done
	printf '%s' "$out"
}

exp_main() {
	local rounds v n=0 total
	exp_parse_args "$@"
	trap exp_cleanup EXIT
	trap 'exp_on_signal INT' INT
	trap 'exp_on_signal TERM' TERM
	if [ "$SHOTS" = 1 ] && ! dry && ! shots_available; then
		warn "--shots needs Playwright (pip install playwright && playwright install chromium); continuing without screenshots"
		SHOTS=0
	fi
	if [ "$RECOVER_ONLY" = 1 ]; then
		say "recovery only: $EXP_TITLE"
		RECOVER_MODE=1
		VARIANT=$(printf '%s' "${VARIANTS_OVERRIDE:-$EXP_VARIANTS}" | tr ', ' '  ' | awk '{ sub(/:.*/, "", $1); print $1 }')
		if declare -F exp_variant_setup >/dev/null; then exp_variant_setup; fi
		if declare -F exp_pre_run >/dev/null; then exp_pre_run; fi
		exp_prepare
		exp_recover
		exit $?
	fi
	if ! dry; then
		[ -n "${HUB_TOKEN:-}" ] || die "HUB_TOKEN is not set (read -rs HUB_TOKEN && export HUB_TOKEN)"
	fi
	export HUB_URL
	setup_run
	say "$EXP_TITLE"
	if declare -F exp_pre_run >/dev/null; then exp_pre_run; fi
	export HUB_URL
	traffic_ensure
	preflight || die "the preflight failed; nothing was changed"
	start_watcher
	rounds=$(expand_rounds)
	total=0
	for v in $rounds; do total=$((total + 1)); done
	if dry; then
		say "[dry-run] $total round(s) would run: $rounds"
		say "[dry-run] only the first round of each variant is printed below"
	fi
	local seen=" "
	for v in $rounds; do
		n=$((n + 1))
		if dry; then
			case "$seen" in *" $v "*) continue ;; esac
			seen="$seen$v "
		fi
		VARIANT=$v
		exp_run_round "$n" "$v"
	done
	if dry; then
		say "[dry-run] done. Nothing was run."
		return 0
	fi
	say "all rounds done"
	traffic_stop
	stop_watcher
	hubtool report "$RUN_DIR" --fp-before "$FP_BEFORE_S" --fp-after "$FP_AFTER_S"
	say "see ${RUN_DIR#"$EXP_REPO_ROOT"/}/summary.md"
}
