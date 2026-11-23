#!/usr/bin/env bash
# The human checks that TASK-015 leaves until a real PostgreSQL (Supabase)
# is involved (TASK-015 Scope 7·8). One file, one subcommand per check. None
# of them changes the cluster or the database. The AI session runs none of
# this and holds no database credential (Playbook §7.2).
#
#   where      subcommand   what                                          comes from
#   ---------  -----------  --------------------------------------------  -------------------
#   Mac        transfer     print the scp commands that move this script   -
#                           (and the CA bundle) to master-1
#   Mac        ca-extract   copy the CA bundle out of the Hub image        ADR-007 P9, ADR-010
#                           (needs docker; runs nothing from the image)    TLS memo
#   master-1   tls          does the distroless CA bundle verify the       ADR-007 P9
#                           server certificate? is port 5432 reachable?
#   Mac        latency      received_at -> committed_at of the last hour:  ADR-007 V-L L1
#   (psql)                  count, p50, p95, p99, max
#   Mac        dump         pg_dump of the K3 and K4 tables to a file      ADR-007 U6
#   (pg_dump)               outside the repository
#
# Why `tls` runs on master-1: the Hub Pod leaves the cluster from a node, so
# reachability of the pooler (IPv4, port 5432) and the certificate chain are
# checked from the same network. The CA bundle is the one in the Hub image
# (distroless static-debian12), because that is what the Hub trusts when the
# DSN says sslmode=verify-full and names no sslrootcert.
#
# `tls` asks for the host and port. They are not secrets, and no user name or
# password is needed: the check stops after the TLS handshake. Nothing is
# written to disk. Send the output back as it is; it holds host names and
# certificate subjects, no secret.
#
# `latency` and `dump` talk to the database with psql and pg_dump, so they run
# wherever those exist (the Mac, `brew install libpq`). They ask for host, port,
# user, database and password; the password is read without echo and handed to
# the one command that needs it through its environment, never as an argument,
# never written to a file. The connection verifies the server (sslmode=verify-full).
# pg_dump must not be older than the server (a Supabase server on PostgreSQL 17
# needs pg_dump 17).
#
# Environment (all optional):
#   CA_BUNDLE   path of the extracted distroless bundle,
#               default $HOME/k3s-ha-observer/task015-ca-distroless.crt on
#               master-1 (see `transfer`) and $HOME/task015-ca-distroless.crt
#               on the Mac (where `ca-extract` writes it)
#   DB_CA_FILE  provider CA file for `latency` and `dump`; empty uses the
#               system store (sslrootcert=system, libpq 16 or newer)
#   DUMP_DIR    where `dump` writes, default $HOME/observer-dumps. Must be
#               outside the repository: the file holds Pod and node names
set -uo pipefail

MASTER_HOST=${MASTER_HOST:-192.168.64.11}
TLS_TIMEOUT=${TLS_TIMEOUT:-10}

die() {
	printf 'ERROR: %s\n' "$1" >&2
	exit 1
}

usage() {
	# The comment block at the top of this file is the help text.
	awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "$0"
	exit "${1:-0}"
}

# ---------------------------------------------------------------------- Mac

transfer() {
	local repo_root
	repo_root=$(cd "$(dirname "$0")/.." && pwd)
	cat <<TXT
== 1. on the Mac: extract the CA bundle out of the Hub image ==
(needs docker; pulls the image named in deploy/40, runs nothing from it)

  cd "$repo_root"
  scripts/task-015-db-check.sh ca-extract

== 2. on the Mac: send the script and the bundle to master-1 ==
(each scp asks for the password; <user> is your login on master-1)

  ssh <user>@$MASTER_HOST 'mkdir -p ~/k3s-ha-observer/scripts'
  scp "$repo_root/scripts/task-015-db-check.sh" <user>@$MASTER_HOST:~/k3s-ha-observer/scripts/
  scp "\$HOME/task015-ca-distroless.crt" <user>@$MASTER_HOST:~/k3s-ha-observer/

== 3. on master-1: run the check ==

  ssh <user>@$MASTER_HOST
  cd ~/k3s-ha-observer
  chmod +x scripts/task-015-db-check.sh
  scripts/task-015-db-check.sh tls

Optional: if you downloaded the provider's CA certificate (Supabase
dashboard, Database settings, SSL), send it too and give its path when
\`tls\` asks. It is only used to compare; nothing is decided from it here.

  scp <path-on-the-mac>/<provider-ca>.crt <user>@$MASTER_HOST:~/k3s-ha-observer/

Send the output of step 3 back. The AI session fixes the TLS setting only
after it has that output (TASK-015 Scope 7, ADR-007 P9).
TXT
}

ca_extract() {
	command -v docker >/dev/null 2>&1 || die "docker not found (run this on the Mac)"
	docker info >/dev/null 2>&1 || die "the docker daemon is not running"
	local repo_root manifest image out cid
	repo_root=$(cd "$(dirname "$0")/.." && pwd)
	manifest=$repo_root/deploy/40-hub-deployment.yaml
	[ -f "$manifest" ] || die "not found: $manifest"
	image=$(grep -o 'docker\.io/[^ "]*@sha256:[0-9a-f]\{64\}' "$manifest" | head -1)
	[ -n "$image" ] || die "no image digest in $manifest"
	out=${CA_BUNDLE:-$HOME/task015-ca-distroless.crt}

	printf 'image: %s\n' "$image"
	# `docker create` makes a stopped container; nothing in the image is
	# executed (the image has no ENTRYPOINT, so create needs a command, which
	# is never run). The Hub image has no shell, so docker cp is the way out.
	cid=$(docker create --platform linux/arm64 "$image" hub 2>&1) || die "docker create failed: $cid"
	if ! docker cp "$cid:/etc/ssl/certs/ca-certificates.crt" "$out"; then
		docker rm "$cid" >/dev/null 2>&1
		die "/etc/ssl/certs/ca-certificates.crt is not in the image (ADR-010 Verification: CA bundle)"
	fi
	docker rm "$cid" >/dev/null 2>&1

	local n
	n=$(grep -c 'BEGIN CERTIFICATE' "$out")
	printf 'wrote: %s\n' "$out"
	printf 'certificates in the bundle: %s\n' "$n"
	printf 'sha256: %s\n' "$(shasum -a 256 "$out" | cut -d' ' -f1)"
	[ "$n" -gt 50 ] || die "the bundle has only $n certificates; something is wrong"
	printf '\nnext: scripts/task-015-db-check.sh transfer\n'
}

# ---------------------------------------------------------------- master-1

# subject, issuer and validity of every certificate the server sent.
print_chain() {
	local pem=$1 tmp f i=0
	tmp=$(mktemp -d) || return
	# Split the PEM stream into one file per certificate.
	printf '%s\n' "$pem" | awk -v d="$tmp" '
		/-----BEGIN CERTIFICATE-----/ { n++; f = sprintf("%s/c%02d.pem", d, n) }
		f { print > f }
		/-----END CERTIFICATE-----/ { f = "" }'
	for f in "$tmp"/c*.pem; do
		[ -e "$f" ] || break
		i=$((i + 1))
		printf '  [%d]\n' "$i"
		openssl x509 -in "$f" -noout -subject -issuer -dates 2>/dev/null | sed 's/^/      /'
	done
	rm -rf "$tmp"
	[ "$i" -gt 0 ] || printf '  (the server sent no certificate)\n'
}

# Handshake with one CA file. Prints PASS/FAIL and the verification line.
# Returns 0 when the certificate verifies for the host name.
handshake() {
	local label=$1 cafile=$2 host=$3 port=$4 out rc code
	out=$(timeout "$TLS_TIMEOUT" openssl s_client -starttls postgres \
		-connect "$host:$port" -servername "$host" \
		-CAfile "$cafile" -no-CApath \
		-verify_hostname "$host" -verify_return_error </dev/null 2>&1)
	rc=$?
	code=$(printf '%s\n' "$out" | grep -m1 'Verify return code:' | sed 's/^ *//')
	if [ "$rc" -eq 0 ] && printf '%s\n' "$code" | grep -q 'Verify return code: 0 '; then
		printf '  PASS  %s: %s\n' "$label" "$code"
		return 0
	fi
	[ -n "$code" ] || code=$(printf '%s\n' "$out" | grep -m1 -i -E 'verify error|error:|connect:' | sed 's/^ *//')
	printf '  FAIL  %s: %s (openssl exit %s)\n' "$label" "${code:-no output}" "$rc"
	return 1
}

tls() {
	command -v openssl >/dev/null 2>&1 || die "openssl not found"
	command -v timeout >/dev/null 2>&1 || die "timeout not found (coreutils)"
	local bundle host port provider reach=1 p1=1 p2=2 pem v4
	bundle=${CA_BUNDLE:-$HOME/k3s-ha-observer/task015-ca-distroless.crt}
	[ -f "$bundle" ] || bundle=$HOME/task015-ca-distroless.crt
	[ -f "$bundle" ] || die "CA bundle not found: run \`ca-extract\` on the Mac and send it (see \`transfer\`), or set CA_BUNDLE"

	printf 'Host name of the pooler (for example aws-0-<region>.pooler.supabase.com): '
	read -r host
	[ -n "$host" ] || die "no host"
	printf 'Port [5432] (session mode): '
	read -r port
	port=${port:-5432}
	printf 'Provider CA file, optional (empty to skip): '
	read -r provider

	printf '\n== TLS check: %s:%s ==\n' "$host" "$port"
	printf 'bundle: %s (%s certificates)\n' "$bundle" "$(grep -c 'BEGIN CERTIFICATE' "$bundle")"
	printf 'openssl: %s\n' "$(openssl version)"

	printf '\n-- 1. IPv4 reachability (the Hub Pod has IPv4 only) --\n'
	v4=$(getent ahostsv4 "$host" 2>/dev/null | awk '{print $1}' | sort -u | paste -sd' ' -)
	if ! command -v getent >/dev/null 2>&1; then
		printf '  (getent not found; the address lookup is skipped)\n'
	elif [ -n "$v4" ]; then
		printf '  IPv4 addresses: %s\n' "$v4"
	else
		printf '  FAIL  no IPv4 address for %s\n' "$host"
	fi
	if timeout 5 bash -c "exec 3<>/dev/tcp/$host/$port" 2>/dev/null; then
		printf '  PASS  TCP %s:%s reachable\n' "$host" "$port"
		reach=0
	else
		printf '  FAIL  TCP %s:%s not reachable within 5s\n' "$host" "$port"
	fi

	if [ "$reach" -ne 0 ]; then
		printf '\nstop: without a TCP connection the certificate cannot be checked.\n'
		printf 'Check egress from this node (a firewall, or an IPv6-only host name).\n'
		return 1
	fi

	printf '\n-- 2. certificate chain the server sends --\n'
	pem=$(timeout "$TLS_TIMEOUT" openssl s_client -starttls postgres \
		-connect "$host:$port" -servername "$host" -showcerts </dev/null 2>/dev/null)
	print_chain "$pem"

	printf '\n-- 3. verification (host name must match, as sslmode=verify-full requires) --\n'
	handshake "distroless bundle (what the Hub trusts today)" "$bundle" "$host" "$port"
	p1=$?
	if [ -n "$provider" ]; then
		if [ -f "$provider" ]; then
			handshake "provider CA file ($provider)" "$provider" "$host" "$port"
			p2=$?
		else
			printf '  SKIP  provider CA file not found: %s\n' "$provider"
		fi
	fi

	printf '\n== verdict ==\n'
	if [ "$p1" -eq 0 ]; then
		printf 'The distroless CA bundle verifies the server for this host name.\n'
		printf 'sslmode=verify-full works without mounting a CA.\n'
		return 0
	fi
	printf 'The distroless CA bundle does NOT verify the server.\n'
	if [ "$p2" -eq 0 ]; then
		printf 'The provider CA does. The Hub needs it mounted (ConfigMap) and\n'
		printf 'sslrootcert=<path> in the DSN. Tell the AI session; it reports the plan\n'
		printf '(TASK-015 Scope 7). Nothing is changed here.\n'
	else
		printf 'Send this output back. If you have the provider CA, run again and give its path.\n'
	fi
	return 1
}

# ----------------------------------------------------------- Mac (psql)

need_psql() {
	command -v "$1" >/dev/null 2>&1 || die "$1 not found (brew install libpq, then put its bin directory on PATH)"
}

DB_PASSWORD=""

# Asks for the connection, exports the non-secret parts for libpq, and keeps
# the password in DB_PASSWORD, which is passed to a command only as
# `PGPASSWORD="$DB_PASSWORD" command`.
ask_connection() {
	local host port user db ca
	printf 'Host (the session-mode pooler): '
	read -r host
	printf 'Port [5432]: '
	read -r port
	printf 'User: '
	read -r user
	printf 'Database [postgres]: '
	read -r db
	printf 'Password (not shown): '
	read -rs DB_PASSWORD
	printf '\n'
	[ -n "$host" ] && [ -n "$user" ] || die "host and user are required"
	[ -n "$DB_PASSWORD" ] || die "no password"
	ca=${DB_CA_FILE:-}
	[ -z "$ca" ] || [ -f "$ca" ] || die "DB_CA_FILE not found: $ca"
	export PGHOST=$host PGPORT=${port:-5432} PGUSER=$user PGDATABASE=${db:-postgres}
	export PGSSLMODE=${DB_SSLMODE:-verify-full}
	export PGSSLROOTCERT=${ca:-system}
	export PGCONNECT_TIMEOUT=10
}

# psql with the password for this one command. -X ignores ~/.psqlrc.
run_psql() {
	PGPASSWORD="$DB_PASSWORD" psql -X -v ON_ERROR_STOP=1 "$@"
}

latency() {
	need_psql psql
	ask_connection
	printf '\n== storage delay of the last hour (committed_at - received_at) ==\n'
	printf 'received_at is the Hub clock, committed_at the database clock: a negative\n'
	printf 'minimum means the two clocks differ by that much (ADR-005 D5), not a fast write.\n\n'
	run_psql -A -F ' | ' -P footer=off -c "
WITH rows AS (
    SELECT 'observer_events' AS source, received_at, committed_at FROM observer_events
    UNION ALL
    SELECT 'incident_transitions', received_at, committed_at FROM incident_transitions
), recent AS (
    SELECT source, extract(epoch FROM (committed_at - received_at)) * 1000 AS ms
    FROM rows WHERE committed_at > now() - interval '1 hour'
)
SELECT source,
       count(*) AS n,
       round(min(ms)::numeric, 1)                                        AS min_ms,
       round((percentile_cont(0.50) WITHIN GROUP (ORDER BY ms))::numeric, 1) AS p50_ms,
       round((percentile_cont(0.95) WITHIN GROUP (ORDER BY ms))::numeric, 1) AS p95_ms,
       round((percentile_cont(0.99) WITHIN GROUP (ORDER BY ms))::numeric, 1) AS p99_ms,
       round(max(ms)::numeric, 1)                                        AS max_ms,
       count(*) FILTER (WHERE ms > 10000)                                AS over_10s
FROM recent GROUP BY source ORDER BY source;" || die "the query failed (see the message above)"
	printf '\nover_10s counts writes that waited longer than the save period; they usually\n'
	printf 'mean the database or the network was away (storage degraded), not slow writes.\n'
	printf 'Send this output back. V-L L1 sets the lock_timeout and the retry policy from it.\n'
}

dump() {
	need_psql pg_dump
	local repo_root dir out
	repo_root=$(cd "$(dirname "$0")/.." && pwd -P)
	dir=${DUMP_DIR:-$HOME/observer-dumps}
	# Checked before the directory is made, and again on its real path.
	case $dir/ in
	"$repo_root"/*) die "DUMP_DIR is inside the repository ($dir). The dump holds Pod and node names and must not be committed" ;;
	esac
	mkdir -p "$dir" || die "cannot create $dir"
	dir=$(cd "$dir" && pwd -P)
	case $dir/ in
	"$repo_root"/*)
		rmdir "$dir" 2>/dev/null # the empty directory this call just made, if it did
		die "DUMP_DIR is inside the repository ($dir). The dump holds Pod and node names and must not be committed"
		;;
	esac
	ask_connection
	out=$dir/observer-k3k4-$(date -u +%Y%m%dT%H%M%SZ).sql
	printf '\n== pg_dump of the K3 and K4 tables (ADR-007 U6) ==\n'
	(
		umask 077
		PGPASSWORD="$DB_PASSWORD" pg_dump --no-owner --no-privileges \
			-t incidents -t incident_transitions -t observer_events -t targets_state -t hub_instances \
			-f "$out"
	) || {
		rm -f "$out"
		die "pg_dump failed (a version older than the server stops it; see the message above)"
	}
	printf 'wrote: %s\n' "$out"
	printf 'size: %s bytes\n' "$(wc -c <"$out" | tr -d ' ')"
	printf 'sha256: %s\n' "$(shasum -a 256 "$out" | cut -d' ' -f1)"
	printf 'rows (COPY blocks):\n'
	awk '/^COPY / { name = $2; n = 0; inblk = 1; next } inblk && /^\\\.$/ { printf "  %-24s %d\n", name, n; inblk = 0; next } inblk { n++ }' "$out"
	printf '\nKeep the file outside the repository and do not commit it. Mention its name\n'
	printf 'and checksum in the experiment record (docs/experiments/E*/).\n'
}

case ${1:-} in
transfer) transfer ;;
ca-extract) ca_extract ;;
tls) tls ;;
latency) latency ;;
dump) dump ;;
-h | --help | help) usage 0 ;;
*) usage 1 ;;
esac
