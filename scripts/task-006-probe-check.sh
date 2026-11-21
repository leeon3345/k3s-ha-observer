#!/usr/bin/env bash
# Runs the TASK-006 cluster checks the AI session may not run itself
# (Playbook §7.4·§7.5): the probe code is compiled into a test binary, copied
# into one short-lived Pod and run from there.
#
#   AC4 (ADR-002 V1)  the standard library gRPC Health implementation gets
#                     SERVING from an Online Boutique gRPC service
#   AC5 (ADR-002 V4)  a target whose process is stopped with SIGSTOP is
#                     recorded as a successful connect and a health timeout
#
# Two steps, because the two halves need different machines. The Go toolchain
# is on the workstation (ADR-010 D1) and `sudo k3s kubectl` is on master-1,
# which is where this project's scripts are run (TASK-011). So:
#
#   1. on the workstation, in this repository:
#        scripts/task-006-probe-check.sh build
#      It cross-compiles for linux/arm64 and prints the two copy commands.
#
#   2. on master-1, with the script and the binary copied over:
#        PROBE_BIN=/tmp/observer-probe.test KUBECTL="sudo k3s kubectl" \
#          ./task-006-probe-check.sh ac4 productcatalogservice
#        PROBE_BIN=/tmp/observer-probe.test KUBECTL="sudo k3s kubectl" \
#          ./task-006-probe-check.sh ac5 productcatalogservice
#
# One machine with both the toolchain and a working kubectl can do it in one
# step, with no PROBE_BIN: then ac4 and ac5 build the binary themselves.
#
#   KUBECTL=kubectl NS=default scripts/task-006-probe-check.sh ac4
#
# Nothing in the observed Namespace is modified: one Pod is created in it and
# deleted again, and the probes are the read-only calls kubelet already makes
# (ADR-002 D1, Playbook §2). Stopping a process for AC5 is an injection, so
# this script never does it: it prints the command and you run it in another
# shell while the probe rounds are going.
#
# ac4 and ac5 need a kubectl that can create and delete a Pod in NS. The Pod
# image has a shell and tar, which `kubectl cp` needs; it is a test tool and
# is not digest-pinned (ADR-010 D5), the same choice scripts/verify.sh makes.
set -uo pipefail

NS=${NS:-default}
SERVICE=${2:-productcatalogservice}
POD=${POD:-observer-task006-probe}
PROBE_IMAGE=${PROBE_IMAGE:-busybox:1.37.0}
# AC5 watches for this many rounds, one second apart, which is long enough to
# stop the process and let it go again.
AC5_ROUNDS=${AC5_ROUNDS:-60}
# Where `build` writes the binary, and where the Pod gets it.
BUILD_OUT=${BUILD_OUT:-${TMPDIR:-/tmp}/observer-probe.test}
BIN_POD=/tmp/probe.test

KUBECTL_BIN=${KUBECTL:-kubectl}
SCRIPT_DIR=$(cd "$(dirname "$0")" && pwd)

kube() {
	# shellcheck disable=SC2086
	$KUBECTL_BIN "$@"
}

die() {
	echo "error: $*" >&2
	exit 1
}

mode=${1:-}
case "$mode" in
build | ac4 | ac5) ;;
*) die "usage: $0 {build|ac4|ac5} [service]" ;;
esac

# build_binary cross-compiles the probe package's test binary for the cluster
# (linux/arm64, ADR-010 D3) into $BUILD_OUT. It needs the repository, so it
# only runs where the repository is.
build_binary() {
	local repo_root
	repo_root=$(cd "$SCRIPT_DIR/.." && pwd)
	[ -f "$repo_root/go.mod" ] || die "no go.mod above $SCRIPT_DIR: run build from a checkout of the repository"
	command -v go >/dev/null || die "no go on PATH: run '$0 build' on the workstation and pass the result as PROBE_BIN"

	echo "== building the probe test binary for linux/arm64 =="
	(cd "$repo_root" && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOTOOLCHAIN=local \
		go test -c -o "$BUILD_OUT" ./internal/probe) || die "build failed"
	ls -l "$BUILD_OUT"
}

if [ "$mode" = build ]; then
	build_binary
	echo
	echo "== next, on master-1 =="
	echo "Copy the binary and this script over, then run the check there:"
	echo
	echo "  scp $BUILD_OUT <user>@<master-1>:/tmp/observer-probe.test"
	echo "  scp $SCRIPT_DIR/$(basename "$0") <user>@<master-1>:/tmp/"
	echo
	echo "  ssh <user>@<master-1>"
	echo "  cd /tmp && chmod +x task-006-probe-check.sh"
	echo "  PROBE_BIN=/tmp/observer-probe.test KUBECTL=\"sudo k3s kubectl\" \\"
	echo "    ./task-006-probe-check.sh ac4 $SERVICE"
	echo "  PROBE_BIN=/tmp/observer-probe.test KUBECTL=\"sudo k3s kubectl\" \\"
	echo "    ./task-006-probe-check.sh ac5 $SERVICE"
	echo
	echo "The binary carries no credential and reads no file: it probes the"
	echo "address it is given and prints what it saw."
	exit 0
fi

# ac4 and ac5 from here on. Decide which binary to use before anything is
# created in the cluster, so a missing toolchain fails before a Pod exists.
if [ -n "${PROBE_BIN:-}" ]; then
	[ -f "$PROBE_BIN" ] || die "PROBE_BIN=$PROBE_BIN does not exist"
	probe_bin=$PROBE_BIN
	built_here=
	echo "== probe binary =="
	ls -l "$probe_bin"
elif command -v go >/dev/null && [ -f "$SCRIPT_DIR/../go.mod" ]; then
	build_binary
	probe_bin=$BUILD_OUT
	built_here=1
else
	die "no PROBE_BIN and no Go toolchain here.
  On the workstation, in the repository:  scripts/task-006-probe-check.sh build
  Then copy the binary over and run:      PROBE_BIN=/tmp/observer-probe.test $0 $mode $SERVICE"
fi

# The binary to look for is the first word that is not sudo or a flag of it,
# so "sudo k3s kubectl" is checked as k3s and not as sudo. Checking sudo would
# pass on a workstation that has no k3s and only fail later, after a password
# prompt.
kubectl_binary() {
	local rest=$KUBECTL_BIN first
	while :; do
		first=${rest%% *}
		case "$first" in
		sudo | -*)
			local tail=${rest#* }
			[ "$tail" = "$rest" ] && break
			rest=$tail
			;;
		*) break ;;
		esac
	done
	printf '%s' "$first"
}

kubectl_bin=$(kubectl_binary)
command -v "$kubectl_bin" >/dev/null ||
	die "$kubectl_bin is not on PATH, so KUBECTL=\"$KUBECTL_BIN\" cannot run here.
  On master-1 use:    KUBECTL=\"sudo k3s kubectl\" $0 $mode $SERVICE
  With a kubeconfig:  KUBECTL=kubectl $0 $mode $SERVICE"

cleanup() {
	[ -n "$built_here" ] && rm -f "$probe_bin"
	if [ -n "${POD_CREATED:-}" ]; then
		echo
		echo "== deleting the probe Pod =="
		kube -n "$NS" delete pod "$POD" --wait=false --ignore-not-found
	fi
}
trap cleanup EXIT

echo
echo "== target =="
cluster_ip=$(kube -n "$NS" get svc "$SERVICE" -o jsonpath='{.spec.clusterIP}') ||
	die "could not read the ClusterIP of $SERVICE in $NS"
[ -n "$cluster_ip" ] || die "$SERVICE in $NS has no ClusterIP"
port=$(kube -n "$NS" get svc "$SERVICE" -o jsonpath='{.spec.ports[0].port}') ||
	die "could not read the port of $SERVICE in $NS"
[ -n "$port" ] || die "$SERVICE in $NS has no port"
addr="$cluster_ip:$port"
echo "$NS/$SERVICE -> $addr"
echo
echo "the readinessProbe behind it, which is what the probe method follows (ADR-002 D2):"
kube -n "$NS" get pods -l "app=$SERVICE" \
	-o jsonpath='{range .items[*]}{.metadata.name}{"  "}{.spec.containers[0].readinessProbe}{"\n"}{end}' |
	head -5

echo
echo "== starting the probe Pod in $NS =="
kube -n "$NS" delete pod "$POD" --ignore-not-found --wait=true >/dev/null 2>&1
# No hostNetwork and no extra capability, so this Pod is accepted under PSA
# `baseline` and under `restricted` (ADR-008 D3).
cat <<YAML | kube -n "$NS" apply -f - || die "could not create the Pod"
apiVersion: v1
kind: Pod
metadata:
  name: $POD
  labels:
    app.kubernetes.io/name: observer-probe-check
spec:
  restartPolicy: Never
  terminationGracePeriodSeconds: 1
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
  containers:
    - name: shell
      image: $PROBE_IMAGE
      command: ["sleep", "900"]
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: false
        capabilities:
          drop: ["ALL"]
      resources:
        requests:
          cpu: 10m
          memory: 32Mi
        limits:
          cpu: 200m
          memory: 128Mi
YAML
POD_CREATED=1
kube -n "$NS" wait --for=condition=Ready "pod/$POD" --timeout=120s || die "the Pod did not become Ready"

echo
echo "== copying the binary in =="
kube -n "$NS" cp "$probe_bin" "$POD:$BIN_POD" || die "kubectl cp failed"
kube -n "$NS" exec "$POD" -- chmod +x "$BIN_POD" || die "chmod failed"

echo
case "$mode" in
ac4)
	echo "== AC4: one probe round against $NS/$SERVICE =="
	echo "pass means connect ok and health ok, which for a gRPC target means SERVING (ADR-002 V1)."
	echo
	kube -n "$NS" exec "$POD" -- env \
		OBSERVER_PROBE_ADDR="$addr" \
		OBSERVER_PROBE_METHOD=grpc \
		"$BIN_POD" -test.run '^TestClusterTarget$' -test.v
	status=$?
	;;
ac5)
	echo "== AC5: $AC5_ROUNDS probe rounds, one second apart, against $NS/$SERVICE =="
	echo "While they run, stop the target process in ANOTHER shell and let it go again:"
	echo
	pod_name=$(kube -n "$NS" get pods -l "app=$SERVICE" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null)
	echo "  $KUBECTL_BIN -n $NS exec ${pod_name:-<target-pod>} -- kill -STOP 1   # stop"
	echo "  $KUBECTL_BIN -n $NS exec ${pod_name:-<target-pod>} -- kill -CONT 1   # let it go again"
	echo
	echo "Expected while it is stopped: connect ok, health timeout (ADR-002 V4)."
	echo "Some images have no shell to exec into; then stop it from the node that runs it,"
	echo "with crictl, which is a node action and yours to make (Playbook §7.5)."
	echo
	kube -n "$NS" exec "$POD" -- env \
		OBSERVER_PROBE_ADDR="$addr" \
		OBSERVER_PROBE_METHOD=grpc \
		OBSERVER_PROBE_REPEAT="$AC5_ROUNDS" \
		OBSERVER_PROBE_INTERVAL=1000 \
		"$BIN_POD" -test.run '^TestClusterTarget$' -test.v -test.timeout 10m
	status=$?
	;;
esac

echo
if [ "${status:-1}" -eq 0 ]; then
	echo "RESULT: the probe test binary exited 0"
else
	echo "RESULT: the probe test binary exited ${status:-1}"
fi
echo "Record the output above as the evidence for $mode (Task Expected Evidence)."
exit "${status:-1}"
