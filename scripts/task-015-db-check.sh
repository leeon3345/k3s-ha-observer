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
# Environment (all optional):
#   CA_BUNDLE   path of the extracted distroless bundle,
#               default $HOME/k3s-ha-observer/task015-ca-distroless.crt on
#               master-1 (see `transfer`) and $HOME/task015-ca-distroless.crt
#               on the Mac (where `ca-extract` writes it)
set -uo pipefail

MASTER_HOST=${MASTER_HOST:-192.168.64.11}
TLS_TIMEOUT=${TLS_TIMEOUT:-10}

die() {
	printf 'ERROR: %s\n' "$1" >&2
	exit 1
}

usage() {
	sed -n '2,29p' "$0"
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

case ${1:-} in
transfer) transfer ;;
ca-extract) ca_extract ;;
tls) tls ;;
-h | --help | help) usage 0 ;;
*) usage 1 ;;
esac
