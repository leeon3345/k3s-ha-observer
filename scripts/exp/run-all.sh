#!/usr/bin/env bash
# Runs the experiments in the planned order: E0 -> E1 -> E2-a -> E2-b -> E3 ->
# E4 -> E5. Every option is passed on to each script (--dry-run, --repeat N,
# --shots, --no-traffic).
#
#   scripts/exp/run-all.sh [--from e3-delay] [--only e1-cpu,e4-block] [options...]
#
# It stops at the first script that fails; each script recovers its own fault
# before it exits. E0 takes 30 minutes; the whole run takes about 2-3 hours.
# The AC10 check (traffic stopped -> idle) is separate, after these.
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
order="e0-baseline e1-cpu e2-stop e2-hang e3-delay e4-block e5-node"
from=""
only=""
pass=""
while [ $# -gt 0 ]; do
	case "$1" in
	--from)
		from=${2:-}
		shift
		;;
	--only)
		only=${2:-}
		shift
		;;
	-h | --help)
		sed -n '2,/^set /p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*) pass="$pass $1" ;;
	esac
	shift
done
started=0
[ -z "$from" ] && started=1
for s in $order; do
	[ "$s" = "$from" ] && started=1
	[ "$started" = 1 ] || continue
	if [ -n "$only" ]; then
		case ",$only," in *",$s,"*) ;; *) continue ;; esac
	fi
	echo "=== $s ===" >&2
	# shellcheck disable=SC2086
	"$here/$s.sh" $pass || {
		echo "run-all: $s failed; stopping" >&2
		exit 1
	}
done
