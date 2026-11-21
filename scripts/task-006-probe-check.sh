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
#   1. on the workstation, in this repository, stage the binary and this
#      script into one directory and print the transfer command:
#        scripts/task-006-probe-check.sh build
#
#   2. on master-1, with both files copied over:
#        PROBE_BIN=$HOME/task006/observer-probe.test KUBECTL="sudo k3s kubectl" \
#          ./task-006-probe-check.sh ac4 productcatalogservice
#        PROBE_BIN=$HOME/task006/observer-probe.test KUBECTL="sudo k3s kubectl" \
#          ./task-006-probe-check.sh ac5 productcatalogservice
#
# One machine with both the toolchain and a working kubectl can do it in one
# step, with no PROBE_BIN: then ac4 and ac5 build the binary themselves.
#
#   KUBECTL=kubectl scripts/task-006-probe-check.sh ac4
#
# Nothing of the target's own is modified: one Pod is created and deleted
# again, and the probes are the read-only calls kubelet already makes
# (ADR-002 D1, Playbook §2). The Pod goes in the observed Namespace by
# default, which the Task's Test Plan sanctions; POD_NS puts it elsewhere and
# leaves the observed Namespace read-only. Stopping a process for AC5 is an
# injection, so this script never does it: it prints the command and you run
# it in another shell while the probe rounds are going.
#
# ac4 and ac5 need a kubectl that can read Services in NS and create and
# delete a Pod in POD_NS. The Pod image has a shell and tar, which
# `kubectl cp` needs; it is a test tool and is not digest-pinned
# (ADR-010 D5), the same choice scripts/verify.sh makes.
set -uo pipefail

# The observed Namespace, where the Service is looked up. Online Boutique was
# moved out of `default` on 2026-11-17 (ADR-008 D2, baseline §2.1), so
# `default` holds only the `kubernetes` Service now.
NS=${NS:-online-boutique}
SERVICE=${2:-productcatalogservice}
# Where the probe Pod itself runs. It defaults to the observed Namespace,
# which is what the Task's Test Plan sanctions ("대상 Namespace 무수정, 실행
# 후 삭제"): the Pod is created there and deleted again, and nothing of the
# target's own is touched. Set POD_NS to keep the observed Namespace read-only
# instead; a ClusterIP is reachable from any Namespace, because ADR-008 D3
# restricts Hub ingress only and puts no policy on `online-boutique`.
POD_NS=${POD_NS:-$NS}
POD=${POD:-observer-task006-probe}
PROBE_IMAGE=${PROBE_IMAGE:-busybox:1.37.0}
# AC5 watches for this many rounds, one second apart, which is long enough to
# stop the process and let it go again.
AC5_ROUNDS=${AC5_ROUNDS:-60}
# Where `build` stages the binary, alongside a copy of this script, and where
# the Pod gets it. A directory of its own so one tar carries exactly the two
# files the node needs.
BUILD_OUT=${BUILD_OUT:-$HOME/task006/observer-probe.test}
BIN_POD=/tmp/probe.test
# Only printed, in the transfer command the build step suggests
# (baseline §2.1). Nothing here connects to it.
MASTER_HOST=${MASTER_HOST:-192.168.64.11}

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

	mkdir -p "$(dirname "$BUILD_OUT")" || die "could not create $(dirname "$BUILD_OUT")"
	echo "== building the probe test binary for linux/arm64 =="
	(cd "$repo_root" && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOTOOLCHAIN=local \
		go test -c -o "$BUILD_OUT" ./internal/probe) || die "build failed"
	ls -l "$BUILD_OUT"
}

if [ "$mode" = build ]; then
	# Both files go into one directory, so a single tar carries everything the
	# node needs and nothing else. The directory has to exist before its path
	# can be resolved, so it is created first.
	mkdir -p "$(dirname "$BUILD_OUT")" || die "could not create $(dirname "$BUILD_OUT")"
	stage_dir=$(cd "$(dirname "$BUILD_OUT")" && pwd) || die "could not resolve $(dirname "$BUILD_OUT")"
	build_binary
	cp "$SCRIPT_DIR/$(basename "$0")" "$stage_dir/" || die "could not stage the script next to the binary"
	chmod +x "$stage_dir/$(basename "$0")"
	echo
	echo "== staged in $stage_dir =="
	ls -l "$stage_dir"
	echo
	echo "== next, on master-1 =="
	echo "Send both files over in one stream (it asks for the password once):"
	echo
	echo "  tar -C $stage_dir -czf - . | ssh <user>@$MASTER_HOST \\"
	echo "    'mkdir -p ~/$(basename "$stage_dir") && tar -C ~/$(basename "$stage_dir") -xzf - \\"
	echo "     && chmod +x ~/$(basename "$stage_dir")/$(basename "$0") && ls -l ~/$(basename "$stage_dir")'"
	echo
	echo "Then run the checks there:"
	echo
	echo "  ssh <user>@$MASTER_HOST"
	echo "  cd ~/$(basename "$stage_dir")"
	echo "  PROBE_BIN=\$HOME/$(basename "$stage_dir")/$(basename "$BUILD_OUT") KUBECTL=\"sudo k3s kubectl\" \\"
	echo "    ./$(basename "$0") ac4 $SERVICE"
	echo "  PROBE_BIN=\$HOME/$(basename "$stage_dir")/$(basename "$BUILD_OUT") KUBECTL=\"sudo k3s kubectl\" \\"
	echo "    ./$(basename "$0") ac5 $SERVICE"
	echo
	echo "NS defaults to $NS, where Online Boutique lives since 2026-11-17"
	echo "(ADR-008 D2). The binary carries no credential and reads no file: it"
	echo "probes the address it is given and prints what it saw."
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
		kube -n "$POD_NS" delete pod "$POD" --wait=false --ignore-not-found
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
echo "== starting the probe Pod in $POD_NS =="
kube -n "$POD_NS" delete pod "$POD" --ignore-not-found --wait=true >/dev/null 2>&1
# No hostNetwork and no extra capability, so this Pod is accepted under PSA
# `baseline` and under `restricted` (ADR-008 D3).
cat <<YAML | kube -n "$POD_NS" apply -f - || die "could not create the Pod"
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
kube -n "$POD_NS" wait --for=condition=Ready "pod/$POD" --timeout=120s || die "the Pod did not become Ready"

echo
echo "== copying the binary in =="
kube -n "$POD_NS" cp "$probe_bin" "$POD:$BIN_POD" || die "kubectl cp failed"
kube -n "$POD_NS" exec "$POD" -- chmod +x "$BIN_POD" || die "chmod failed"

echo
case "$mode" in
ac4)
	echo "== AC4: one probe round against $NS/$SERVICE =="
	echo "pass means connect ok and health ok, which for a gRPC target means SERVING (ADR-002 V1)."
	echo
	kube -n "$POD_NS" exec "$POD" -- env \
		OBSERVER_PROBE_ADDR="$addr" \
		OBSERVER_PROBE_METHOD=grpc \
		"$BIN_POD" -test.run '^TestClusterTarget$' -test.v
	status=$?
	;;
ac5)
	echo "== AC5: $AC5_ROUNDS probe rounds, one second apart, against $NS/$SERVICE =="
	echo
	# The target runs on whichever node scheduled it, and the container is
	# only visible to that node's runtime, so both are read here rather than
	# left for you to find. Stopping the process is the injection itself and
	# stays yours (Playbook §7.5).
	pod_name=$(kube -n "$NS" get pods -l "app=$SERVICE" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null)
	pod_node=$(kube -n "$NS" get pods -l "app=$SERVICE" -o jsonpath='{.items[0].spec.nodeName}' 2>/dev/null)
	echo "target pod ${pod_name:-<unknown>} on node ${pod_node:-<unknown>}"
	echo
	echo "In ANOTHER shell, ON THAT NODE, find the host PID and stop it:"
	echo
	echo "  ssh <user>@${pod_node:-<node>}"
	echo "  cid=\$(sudo k3s crictl ps | awk '/${pod_name:-<target-pod>}/ {print \$1; exit}')"
	echo "  pid=\$(sudo k3s crictl inspect --output go-template --template '{{.info.pid}}' \"\$cid\")"
	echo "  echo \"cid=\$cid pid=\$pid\"      # both must have a value"
	echo "  sudo kill -STOP \$pid              # once a round or two has been logged"
	echo "  sudo kill -CONT \$pid              # about 20 seconds later, see below"
	echo
	echo "The container is matched by the Pod name, not by '--name': every Online"
	echo "Boutique container is called 'server'. STOP and CONT must run in the same"
	echo "shell, because \$pid is a variable of that shell."
	echo
	echo "Expected while it is stopped: connect ok, health timeout (ADR-002 V4)."
	echo "'$KUBECTL_BIN exec -- kill -STOP 1' is not an alternative here: these images"
	echo "are distroless and carry no shell and no kill."
	echo
	echo "Let it go again within about failureThreshold x periodSeconds of the"
	echo "readinessProbe printed above (30s for this target). After that kubelet"
	echo "marks the Pod NotReady, the Service loses its only endpoint, and the probe"
	echo "turns into connect/refused, which is a service outage rather than the V4"
	echo "case of a process that answers TCP and nothing else."
	echo
	kube -n "$POD_NS" exec "$POD" -- env \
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
