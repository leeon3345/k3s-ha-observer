#!/usr/bin/env bash
# Traffic for the experiments (TASK-013 Scope 5, ADR-011 D6). Runs on the Mac
# against the frontend NodePort. It only sends HTTP requests with curl; it
# changes nothing in the cluster.
#
#   OB_BASE=http://192.168.64.12:30349 scripts/ob-traffic.sh run
#   OB_BASE=http://192.168.64.12:30349 scripts/ob-traffic.sh burst 20 30
#
# run     A low-rate user: home page, a product page, and now and then an
#         add-to-cart plus an order. This is what makes the checkout, payment,
#         shipping and email edges appear (ADR-011 D6). One line per round,
#         in UTC, so the first 200 after a fault is an observer-independent
#         "actually recovered" time (Playbook §9). Stop with Ctrl-C.
# burst   E1-b: <concurrency> workers send GET / back to back for <seconds>.
#         Prints the UTC start and end times and a summary of the answers.
#
# OB_BASE is required, on purpose. It must be a node that is up for the whole
# experiment: E5 stops master-1 and E5-H stops the Hub node (master-3 by
# default), and a NodePort on a dead node answers nothing. Any node's NodePort
# reaches the frontend Pod wherever it runs.
#
# Environment
#   OB_BASE            http://<node IP>:30349 (required)
#   OB_INTERVAL        seconds between rounds of `run` (default 3)
#   OB_ORDER_EVERY     place an order every N rounds, 0 = never (default 10)
#   OB_MAX_TIME        curl --max-time per request, seconds (default 5)
#   OB_LOG             also append the `run` lines to this file
#   OB_CARD            demo credit card number for the order form, digits only
#                      (the frontend refuses the dashed form). Default is a
#                      fake number; Online Boutique does not charge anything.
#
# The script has no authentication and sends no credentials. bash 3.2 (the
# macOS /bin/bash) is enough.
set -uo pipefail

OB_INTERVAL=${OB_INTERVAL:-3}
OB_ORDER_EVERY=${OB_ORDER_EVERY:-10}
OB_MAX_TIME=${OB_MAX_TIME:-5}
# Digits only. The upstream loadgenerator writes this number with dashes, but the
# frontend of this cluster refuses the dashed form (422, "Field 'CcNumber' is
# invalid: credit_card"), so no order went through and the checkout, payment,
# shipping and email Edges never appeared (TASK-016, 2026-11-27). 16 digits,
# a valid Visa number for the form's check; nothing is charged.
OB_CARD=${OB_CARD:-4432801561520454}

# Upstream product IDs (microservices-demo productcatalogservice).
PRODUCTS=(OLJCESPC7Z 66VCHSJNUP 1YMWWN1N4O L9ECAV7KIM 2ZYFJ3GM2N 0PUK6V6EV0 LS4PSXUNUM 9SIQT8TOJO 6E92ZMYYFZ)

die() {
	echo "ob-traffic: $*" >&2
	exit 2
}

utc() { date -u +%Y-%m-%dT%H:%M:%SZ; }

usage() {
	cat <<'EOF'
usage: ob-traffic.sh run
       ob-traffic.sh burst <concurrency> <seconds>

  OB_BASE=http://<node IP>:30349 is required (a node that stays up).
  See the header of this script for the other settings.
EOF
}

need_int() { # name value min max
	case "$2" in
	'' | *[!0-9]*) die "$1 must be a whole number, got '$2'" ;;
	esac
	if [ "$2" -lt "$3" ] || [ "$2" -gt "$4" ]; then
		die "$1 must be between $3 and $4, got $2"
	fi
}

check_env() {
	command -v curl >/dev/null 2>&1 || die "curl not found"
	[ -n "${OB_BASE:-}" ] || die "OB_BASE is not set. Example: OB_BASE=http://192.168.64.12:30349 (a node that stays up during the experiment)"
	case "$OB_BASE" in
	http://* | https://*) ;;
	*) die "OB_BASE must start with http:// or https://" ;;
	esac
	OB_BASE=${OB_BASE%/}
	need_int OB_INTERVAL "$OB_INTERVAL" 1 3600
	need_int OB_ORDER_EVERY "$OB_ORDER_EVERY" 0 100000
	need_int OB_MAX_TIME "$OB_MAX_TIME" 1 120
}

# code <jar> <method> <path> [curl args...] prints the HTTP status, 000 when
# the request failed.
code() {
	local jar=$1 method=$2 path=$3
	shift 3
	curl -s -o /dev/null -w '%{http_code}' --max-time "$OB_MAX_TIME" \
		-c "$jar" -b "$jar" -X "$method" "$@" "$OB_BASE$path"
}

emit() {
	echo "$1"
	if [ -n "${OB_LOG:-}" ]; then
		echo "$1" >>"$OB_LOG"
	fi
}

# remind <UTC time> <memo>: the exp.sh line to type on the node that runs it.
remind() {
	cat <<EOF
  -> on the node where exp.sh runs, write this down:
     scripts/exp.sh mark <E#> note --at $1 "$2"
EOF
}

cmd_run() {
	check_env
	local jar round=0 idx pid c_home c_prod c_cart c_order started order_warned=no
	jar=$(mktemp "${TMPDIR:-/tmp}/ob-traffic.XXXXXX") || die "mktemp failed"
	started=$(utc)

	stop() {
		local t
		t=$(utc)
		rm -f "$jar"
		echo
		echo "ob-traffic run stopped at $t after $round rounds"
		remind "$t" "traffic off (ob-traffic.sh run)"
		exit 0
	}
	trap stop INT TERM

	echo "ob-traffic run started at $started against $OB_BASE (interval ${OB_INTERVAL}s, order every ${OB_ORDER_EVERY} rounds, Ctrl-C to stop)"
	remind "$started" "traffic on (ob-traffic.sh run)"
	echo "columns: time round home product cart order   (000 = no answer, - = not sent)"

	while true; do
		round=$((round + 1))
		idx=$(((round - 1) % ${#PRODUCTS[@]}))
		pid=${PRODUCTS[$idx]}
		c_home=$(code "$jar" GET /)
		c_prod=$(code "$jar" GET "/product/$pid")
		c_cart=-
		c_order=-
		if [ "$OB_ORDER_EVERY" -gt 0 ] && [ $((round % OB_ORDER_EVERY)) -eq 0 ]; then
			c_cart=$(code "$jar" POST /cart -d "product_id=$pid" -d "quantity=1")
			# Look at the cart, as a shopper does after adding to it: the page asks
			# the shipping service for a quote, which is the frontend ->
			# shippingservice call of the upstream architecture. Without this the
			# only shipping call is the one the order makes, from checkout. Its
			# answer is not a column of the log.
			code "$jar" GET /cart >/dev/null
			c_order=$(code "$jar" POST /cart/checkout \
				-d "email=someone@example.com" \
				-d "street_address=1600 Amphitheatre Parkway" \
				-d "zip_code=94043" -d "city=Mountain View" -d "state=CA" -d "country=United States" \
				-d "credit_card_number=$OB_CARD" \
				-d "credit_card_expiration_month=1" -d "credit_card_expiration_year=2039" \
				-d "credit_card_cvv=672")
		fi
		emit "$(utc) $round $c_home $c_prod $c_cart $c_order"
		# An order that is not answered with 200 makes no checkout, payment,
		# shipping or email Edge. Say so once per run of failures, on stderr, so
		# a refused order is not mistaken for traffic that is going well.
		if [ "$c_order" != "-" ]; then
			if [ "$c_order" = 200 ]; then
				order_warned=no
			elif [ "$order_warned" = no ]; then
				order_warned=yes
				echo "ob-traffic: WARNING the order was answered $c_order, not 200 (round $round). The checkout, payment, shipping and email Edges will not appear. Check OB_CARD and the form values; the frontend's answer says which field it refused." >&2
			fi
		fi
		sleep "$OB_INTERVAL"
	done
}

cmd_burst() {
	check_env
	if [ $# -ne 2 ]; then
		usage >&2
		exit 2
	fi
	local conc=$1 secs=$2 i start_s now_s t0 t1
	need_int concurrency "$conc" 1 200
	need_int seconds "$secs" 1 600
	# Global, not local: the EXIT trap runs after this function has returned.
	BURST_DIR=$(mktemp -d "${TMPDIR:-/tmp}/ob-burst.XXXXXX") || die "mktemp failed"
	trap 'rm -rf "${BURST_DIR:-}"' EXIT
	local dir=$BURST_DIR

	t0=$(utc)
	echo "burst start $t0: $conc workers, $secs s, GET $OB_BASE/"
	remind "$t0" "burst start c=$conc s=$secs"
	echo "  (for the injection time use: mark <E#> inject --at $t0)"

	start_s=$(date +%s)
	i=0
	while [ "$i" -lt "$conc" ]; do
		(
			while :; do
				now_s=$(date +%s)
				[ $((now_s - start_s)) -ge "$secs" ] && break
				curl -s -o /dev/null -w '%{http_code} %{time_total}\n' --max-time "$OB_MAX_TIME" \
					"$OB_BASE/" >>"$dir/w$i" 2>/dev/null || true
			done
		) &
		i=$((i + 1))
	done
	wait
	t1=$(utc)
	echo "burst end   $t1"
	remind "$t1" "burst end"

	cat "$dir"/w* >"$dir/all" 2>/dev/null || true
	if [ ! -s "$dir/all" ]; then
		echo "no request completed"
		exit 1
	fi
	# Counts and error rate.
	awk '{ n++; c = $1; if (c ~ /^2/) ok++; else if (c == "000") dead++; else bad++ }
	     END { printf "requests %d  2xx %d  non-2xx %d  no-answer %d  error-rate %.1f%%\n", n, ok, bad, dead, 100 * (n - ok) / n }' "$dir/all"
	# Percentiles with sort, so the BSD awk of macOS is enough.
	sort -k2 -n "$dir/all" | awk '{ v[NR] = $2; s += $2 }
	     END { printf "time_total  avg %.3fs  p50 %.3fs  p95 %.3fs  max %.3fs\n", s / NR, v[int((NR + 1) / 2)], v[int(NR * 0.95 + 0.5)], v[NR] }'
}

case "${1:-}" in
run)
	shift
	if [ $# -ne 0 ]; then
		usage >&2
		exit 2
	fi
	cmd_run
	;;
burst)
	shift
	cmd_burst "$@"
	;;
-h | --help | help | '')
	usage
	;;
*)
	usage >&2
	exit 2
	;;
esac
