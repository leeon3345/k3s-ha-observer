#!/usr/bin/env bash
# E1 CPU overload: busy loops inside the target container, one per visible core,
# kept for HOLD_E1 seconds (default 180).
#
#   scripts/exp/e1-cpu.sh [--dry-run] [--repeat N] [--hold S] [--shots]
#
# The load is started with `kubectl exec ... python3 -c`, so it runs inside the
# target container's own cgroup (an ephemeral container would not load it). The
# loops detach from the exec session and stop on their own after the hold plus
# 60 s even if this script is gone. Recovery kills them by their marker, so it
# does not depend on a PID file (the image's root file system may be read-only).
#
# Before it injects anything it checks that the engine's rule can be met: the
# rule is "container CPU / limit >= 80% for 3 samples in a row" (ADR-006 D5).
# The cgroup quota caps the load at the limit, so the ratio reaches ~100% when
# the visible cores can supply at least 80% of the limit. When they cannot, or
# there is no limit, the script stops and says so: report that to Design.
set -uo pipefail
# shellcheck source-path=SCRIPTDIR
# shellcheck source=lib.sh
. "$(cd "$(dirname "$0")" && pwd)/lib.sh"

EXP_ID=e1-cpu
EXP_DIR_NAME=E1   # folder under docs/experiments/
EXP_TITLE="E1 CPU overload on $E1_TARGET"
EXP_VARIANTS="load:R"
EXP_HOLD=$HOLD_E1
E1_RULE_PCT=${E1_RULE_PCT:-80}
E1_POD=""
E1_NODE=""

# Forks one busy loop per visible core and prints their PIDs. stdin, stdout and
# stderr of the loops go to /dev/null so that `kubectl exec` can return.
LOAD_PY='
import os, sys, time
EXP_CPU_LOAD = 1
n = os.cpu_count() or 1
dur = int(sys.argv[1])
pids = []
for _ in range(n):
    pid = os.fork()
    if pid == 0:
        fd = os.open(os.devnull, os.O_RDWR)
        for k in (0, 1, 2):
            os.dup2(fd, k)
        end = time.time() + dur + 60
        while time.time() < end:
            pass
        os._exit(0)
    pids.append(pid)
print(" ".join(str(p) for p in pids))
'

# Kills every process whose command line carries the marker (the loops), except
# itself. Safe to run when there are none.
KILL_PY='
import os, signal
me = os.getpid()
killed = []
for d in os.listdir("/proc"):
    if not d.isdigit() or int(d) == me:
        continue
    try:
        cmd = open("/proc/%s/cmdline" % d, "rb").read()
    except OSError:
        continue
    if b"EXP_CPU_" + b"LOAD" in cmd:
        try:
            os.kill(int(d), signal.SIGKILL)
            killed.append(d)
        except OSError:
            pass
print("killed:", " ".join(killed) or "none")
'

exp_variant_setup() {
	EXP_EXPECT=detect
	EXP_PRIMARY_KINDS="resource_cpu"
	EXP_PRIMARY_TARGETS="$E1_TARGET"
	EXP_NOTE="busy loops in the container of $E1_TARGET for ${EXP_HOLD}s"
}

exp_prepare() {
	local lim limit_m cores need
	discover_pod "$E1_TARGET" E1_POD E1_NODE || return 0
	[ "$RECOVER_MODE" = 1 ] && return 0
	qkc lim 200m -n "$NS" get deploy "$E1_TARGET" \
		-o 'jsonpath={.spec.template.spec.containers[0].resources.limits.cpu}'
	[ -n "$lim" ] || die "$E1_TARGET has no CPU limit, so the engine cannot judge 'CPU / limit'. Report to Design; nothing was injected."
	case "$lim" in
	*m) limit_m=${lim%m} ;;
	*.*) limit_m=$(awk -v v="$lim" 'BEGIN { printf "%d", v * 1000 }') ;;
	*) limit_m=$((lim * 1000)) ;;
	esac
	qkc cores 3 -n "$NS" exec "$E1_POD" -- python3 -c 'import os; print(os.cpu_count())'
	case "$cores" in '' | *[!0-9]*) die "python3 is not usable in $E1_POD (got '$cores'). Pick another E1_TARGET with python3; nothing was injected." ;; esac
	need=$((limit_m * E1_RULE_PCT / 100))
	if [ $((cores * 1000)) -lt "$need" ]; then
		die "limit ${limit_m}m needs ${need}m to reach the ${E1_RULE_PCT}% rule but $cores visible core(s) give at most $((cores * 1000))m. The load cannot meet the rule: report to Design; nothing was injected."
	fi
	exp_note "target $E1_POD on $E1_NODE. CPU rule check ok: limit ${limit_m}m, rule ${E1_RULE_PCT}% = ${need}m, load = $cores loop(s) (up to $((cores * 1000))m, capped by the quota at the limit)"
}

E1_PIDS=""
exp_inject() {
	qkc E1_PIDS "101 102 103" -n "$NS" exec "$E1_POD" -- python3 -c "$LOAD_PY" "$EXP_HOLD"
}

E1_PIDS_NOTED=0
exp_tick() {
	local top
	if [ "$E1_PIDS_NOTED" = 0 ]; then
		E1_PIDS_NOTED=1
		exp_note "load processes started inside $E1_POD (PIDs in its namespace): ${E1_PIDS:-none}"
	fi
	[ "$1" -gt 0 ] || return 0
	qkc top "$E1_POD 198m 66Mi" -n "$NS" top pod "$E1_POD" --no-headers
	exp_note "kubectl top at ${1}s: ${top:-n/a}"
}

exp_recover() {
	local out
	E1_PIDS_NOTED=0
	[ -n "$E1_POD" ] || return 0
	qkc out "killed: 101 102 103" -n "$NS" exec "$E1_POD" -- python3 -c "$KILL_PY"
	local rc=$?
	exp_note "load stopped: ${out:-no answer}"
	return $rc
}

exp_main "$@"
