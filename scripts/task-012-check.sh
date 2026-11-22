#!/usr/bin/env bash
# The human checks that TASK-012 and earlier Tasks left until the Hub and the
# Agents run together in the cluster (TASK-012 Scope 7). One file, one
# subcommand per check. Every subcommand says where it runs and what it
# expects; none of them changes the cluster except where it says so, and the
# steps that would (deleting the Hub Pod) are printed for you to run, never
# run here (Playbook §7.4·§7.5). The AI session runs none of this.
#
#   where      subcommand      what                                      comes from
#   ---------  --------------  ----------------------------------------  -------------------------------
#   Mac        transfer        print the two commands that move this     -
#                              script to master-1
#   master-1   preflight       Hub 1/1, Agents 3/3, same image, auth on  TASK-012 AC7
#   master-1   metrics         Agent values next to `kubectl top`        TASK-005 AC5, ADR-003 V5
#   master-1   targets         /diag targets vs `kubectl get svc,pods`   TASK-007 AC4, ADR-002 V3, ADR-004 V5
#   master-1   tokens          four tokens against the collection port   ADR-008 V3
#                              (creates one short-lived test Pod)
#   master-1   netpol          allow/deny pair, probed after a wait        ADR-008 V4, allowed source (see the netpol function)
#   master-1   netpol-timing   when the allowed source first reaches 8080 ADR-008 V4, why verify.sh failed
#   master-1   hub-restart     before | after: Hub Pod replacement        TASK-002, ADR-001, ADR-008 V7
#   master-1   dashboard       no/wrong/right token, token not in log    ADR-009 V3, V5
#   master-1   business        business call distribution from /diag     ADR-002 V2 again, TASK-006
#
# Environment (all optional):
#   KUBECTL          kubectl command, e.g. "sudo k3s kubectl"
#   HUB_QUERY_URL    query port, default http://192.168.64.11:30080 (NodePort)
#   TARGET_NS        observed Namespace, default online-boutique
#   PROBE_IMAGE      image of the test Pod in `tokens`, default busybox:1.37.0
#
# The dashboard token is read from the Secret into a shell variable, handed to
# curl on stdin (never on a command line) and never printed.
set -uo pipefail

NS=observer-system
TARGET_NS=${TARGET_NS:-online-boutique}
KUBECTL_BIN=${KUBECTL:-kubectl}
MASTER_HOST=${MASTER_HOST:-192.168.64.11}
HUB_QUERY_URL=${HUB_QUERY_URL:-http://$MASTER_HOST:30080}
HUB_INGEST_URL=http://10.43.0.50:8080
PROBE_IMAGE=${PROBE_IMAGE:-busybox:1.37.0}
TEST_POD=observer-task012-token-check
NETPOL_ALLOW=observer-task012-netpol-allow
NETPOL_DENY=observer-task012-netpol-deny
NETPOL_DENY_NS=default
NETPOL_TIMING=observer-task012-netpol-timing
STATE_DIR=${STATE_DIR:-$HOME/.task012}

pass_count=0
fail_count=0

kube() {
	# Unquoted on purpose: KUBECTL may be "sudo k3s kubectl".
	# shellcheck disable=SC2086
	$KUBECTL_BIN "$@"
}

head2() { printf '\n== %s\n' "$1"; }
ok() {
	printf '  PASS  %s\n' "$1"
	pass_count=$((pass_count + 1))
}
bad() {
	printf '  FAIL  %s\n' "$1"
	fail_count=$((fail_count + 1))
}
note() { printf '        %s\n' "$1"; }
die() {
	printf 'ERROR: %s\n' "$1" >&2
	exit 1
}

summary() {
	printf '\n== %s PASS, %s FAIL ==\n' "$pass_count" "$fail_count"
	[ "$fail_count" = 0 ]
}

# ---------------------------------------------------------------- Mac

transfer() {
	local repo_root
	repo_root=$(cd "$(dirname "$0")/.." && pwd)
	cat <<TXT
== 1. on the Mac: send scripts/ and deploy/ to master-1 ==
(run it from the checkout that holds this script; it asks for the password once)

  cd "$repo_root"
  tar -czf - scripts deploy | ssh <user>@$MASTER_HOST \\
    'mkdir -p ~/k3s-ha-observer && tar -C ~/k3s-ha-observer -xzf - \\
     && chmod +x ~/k3s-ha-observer/scripts/*.sh && ls ~/k3s-ha-observer/scripts'

== 2. on master-1: run the checks ==

  ssh <user>@$MASTER_HOST
  cd ~/k3s-ha-observer
  export KUBECTL="sudo k3s kubectl"

  scripts/task-012-check.sh preflight       # Hub 1/1, Agents 3/3, auth on
  scripts/verify.sh                         # TASK-012 AC7: ADR-008 V4, V6
  scripts/task-012-check.sh targets         # TASK-007 AC4, ADR-002 V3, ADR-004 V5
  scripts/task-012-check.sh metrics         # TASK-005 AC5, ADR-003 V5
  scripts/task-012-check.sh tokens          # ADR-008 V3
  scripts/task-012-check.sh netpol          # ADR-008 V4 allowed source, probed after a wait
  scripts/task-012-check.sh netpol-timing   # ADR-008 V4: when the allowed source first gets through
  scripts/task-012-check.sh dashboard       # ADR-009 V5, V3 (V3 needs a browser, see its output)
  scripts/task-012-check.sh business        # ADR-002 V2 again
  scripts/task-012-check.sh hub-restart before   # then run the delete command it prints
  scripts/task-012-check.sh hub-restart after

Send each output back; the AI session records it in the Evidence of the
Task or ADR named in the table at the top of this script. Do not paste
anything that looks like a token: none of these commands print one.
TXT
}

# ---------------------------------------------------------------- master-1

need_tools() {
	command -v "${KUBECTL_BIN%% *}" >/dev/null 2>&1 || die "kubectl not found: $KUBECTL_BIN (set KUBECTL=\"sudo k3s kubectl\")"
	command -v curl >/dev/null 2>&1 || die "curl not found"
	command -v python3 >/dev/null 2>&1 || die "python3 not found (it reads the JSON)"
	kube version --request-timeout=10s >/dev/null 2>&1 || die "cannot reach the API server with: $KUBECTL_BIN"
}

TOKEN=""
load_token() {
	[ -n "$TOKEN" ] && return 0
	TOKEN=$(kube -n "$NS" get secret observer-dashboard-token -o jsonpath='{.data.token}' 2>/dev/null | base64 -d 2>/dev/null)
	[ -n "$TOKEN" ] || die "cannot read secret $NS/observer-dashboard-token (scripts/create-secrets.sh makes it)"
}

# hub_get PATH [TOKEN]: body of a GET on the query port. The token goes to
# curl on stdin as a config file, so it is not in the process list.
hub_get() {
	local path=$1 tok=${2-$TOKEN}
	if [ -n "$tok" ]; then
		printf 'header = "Authorization: Bearer %s"\n' "$tok" | curl -fsS -m 15 -K - "$HUB_QUERY_URL$path"
	else
		curl -fsS -m 15 "$HUB_QUERY_URL$path"
	fi
}

# hub_status PATH [TOKEN]: HTTP status of a GET, "000" when unreachable.
hub_status() {
	local path=$1 tok=${2-}
	if [ -n "$tok" ]; then
		printf 'header = "Authorization: Bearer %s"\n' "$tok" | curl -s -o /dev/null -w '%{http_code}' -m 15 -K - "$HUB_QUERY_URL$path"
	else
		curl -s -o /dev/null -w '%{http_code}' -m 15 "$HUB_QUERY_URL$path"
	fi
}

work_dir() {
	WORK=$(mktemp -d "${TMPDIR:-/tmp}/task012.XXXXXX") || die "mktemp failed"
	trap 'rm -rf "$WORK"' EXIT
}

# Agents: "<pod> <node> <podIP>" per line.
agent_pods() {
	kube -n "$NS" get pods -l app.kubernetes.io/component=agent \
		-o jsonpath='{range .items[*]}{.metadata.name} {.spec.nodeName} {.status.podIP}{"\n"}{end}'
}

agent_diag() { curl -s -m 5 "http://$1:8081/diag"; }

preflight() {
	need_tools
	load_token
	head2 "Hub and Agents are up (TASK-012 AC7: Agent 3/3, Hub 1/1 Ready)"
	local ready desired
	ready=$(kube -n "$NS" get deployment observer-hub -o jsonpath='{.status.readyReplicas}' 2>/dev/null)
	[ "${ready:-0}" = 1 ] && ok "Hub Ready 1/1" || bad "Hub readyReplicas=${ready:-0}"
	desired=$(kube -n "$NS" get daemonset observer-agent -o jsonpath='{.status.desiredNumberScheduled}' 2>/dev/null)
	ready=$(kube -n "$NS" get daemonset observer-agent -o jsonpath='{.status.numberReady}' 2>/dev/null)
	if [ "${desired:-0}" = 3 ] && [ "${ready:-0}" = 3 ]; then ok "Agent Ready 3/3"; else bad "Agent ready=${ready:-0} desired=${desired:-0}"; fi
	kube -n "$NS" get pods -o wide 2>&1 | sed 's/^/        /'

	head2 "Hub and Agents run the same image, and it is the TASK-012 image"
	local himg aimg
	himg=$(kube -n "$NS" get deployment observer-hub -o jsonpath='{.spec.template.spec.containers[0].image}')
	aimg=$(kube -n "$NS" get daemonset observer-agent -o jsonpath='{.spec.template.spec.containers[0].image}')
	note "hub   $himg"
	note "agent $aimg"
	[ "$himg" = "$aimg" ] && ok "same image reference" || bad "Hub and Agent images differ"

	head2 "Hub query port"
	[ "$(hub_status /healthz)" = 200 ] && ok "GET /healthz without a token = 200" || bad "GET /healthz is not 200 at $HUB_QUERY_URL"
	[ "$(hub_status /diag)" = 401 ] && ok "GET /diag without a token = 401" || bad "GET /diag without a token is not 401"
	work_dir
	if ! hub_get /diag >"$WORK/diag.json" 2>/dev/null; then
		bad "cannot read /diag with the dashboard token"
		summary
		return
	fi
	python3 - "$WORK/diag.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
print("        version=%s git_sha=%s boot_id=%s" % (d.get("version"), str(d.get("git_sha"))[:12], d.get("boot_id")))
a = d.get("auth", {})
print("        auth.enabled=%s service_account=%s" % (a.get("enabled"), a.get("service_account")))
e = d.get("engine", {})
print("        engine steps=%s incidents_open=%s grace=%s" % (e.get("steps_total"), e.get("incidents_open"), e.get("grace")))
print("        storage.degraded=%s" % d.get("storage", {}).get("degraded"))
hb = d.get("heartbeats") or []
for h in sorted(hb, key=lambda x: x["agent_id"]):
    print("        heartbeat %-10s last_seq=%s recv_time=%s" % (h["agent_id"], h["last_seq"], h["recv_time"]))
sys.exit(0 if a.get("enabled") is True else 3)
PY
	[ $? = 0 ] && ok "/diag auth.enabled = true (ADR-008 D5)" || bad "/diag auth.enabled is not true: this image runs without the token check"
	local n
	n=$(python3 -c 'import json,sys; print(len(json.load(open(sys.argv[1])).get("heartbeats") or []))' "$WORK/diag.json")
	[ "$n" = 3 ] && ok "the Hub has heard from 3 Agents" || bad "the Hub has heard from $n Agents, expected 3"
	printf '\nNext (AC7): scripts/verify.sh   (ADR-008 V4, V6)\n'
	summary
}

targets() {
	need_tools
	load_token
	work_dir
	head2 "kubectl get svc,pods -n $TARGET_NS -o wide (for your eyes)"
	kube get svc,pods -n "$TARGET_NS" -o wide 2>&1 | sed 's/^/        /'
	hub_get /diag >"$WORK/diag.json" || die "cannot read /diag"
	kube get svc,pods -n "$TARGET_NS" -o json >"$WORK/kube.json" || die "kubectl get failed"

	head2 "Hub /diag target list vs the cluster (TASK-007 AC4, ADR-002 V3, ADR-004 V5)"
	python3 - "$WORK/diag.json" "$WORK/kube.json" <<'PY' | tee "$WORK/targets.out"
import json, sys
diag = json.load(open(sys.argv[1]))
kube = json.load(open(sys.argv[2]))
targets = (diag.get("targets") or {}).get("list") or []
fails = 0
def ok(m): print("  PASS  " + m)
def bad(m):
    global fails
    fails += 1
    print("  FAIL  " + m)

svcs = {}
pods = {}
for it in kube["items"]:
    if it["kind"] == "Service":
        svcs[it["metadata"]["name"]] = it
    elif it["kind"] == "Pod":
        pods[it["metadata"]["uid"]] = it

with_selector = {n for n, s in svcs.items() if s["spec"].get("selector") and s["spec"].get("clusterIP") not in (None, "", "None")}
no_selector = sorted(set(svcs) - with_selector)
covered = set()
for t in targets:
    covered.add(t["service"])
    covered.update(t.get("merged_services") or [])
print("        hub targets: %d   cluster Services with selector and ClusterIP: %d" % (len(targets), len(with_selector)))
for t in sorted(targets, key=lambda x: x["id"]):
    print("        %-34s %-5s %-12s port=%-5s merged=%s pods=%d%s" % (
        t["id"], t["probe_method"], t["cluster_ip"], t["port"], ",".join(t.get("merged_services") or []) or "-",
        len(t["pods"]), "  business" if t.get("business") else ""))
if no_selector:
    print("        Services without a selector (not probed): %s" % ", ".join(no_selector))

if covered == with_selector:
    ok("every Service with a selector is a target or folded into one, and no other name appears")
else:
    bad("Services not covered: %s; names the cluster does not have: %s" % (sorted(with_selector - covered), sorted(covered - with_selector)))

bad_ip = [t["id"] for t in targets if t["service"] in svcs and svcs[t["service"]]["spec"]["clusterIP"] != t["cluster_ip"]]
ok("every target's ClusterIP is its Service's ClusterIP") if not bad_ip else bad("ClusterIP differs for %s" % bad_ip)

def svc_ports(s):
    return {p["port"] for p in s["spec"].get("ports", [])}
bad_port = [t["id"] for t in targets if t["service"] in svcs and t["port"] not in svc_ports(svcs[t["service"]])]
ok("every target's port is one of its Service's ports") if not bad_port else bad("port is not a Service port for %s" % bad_port)

merged_ok = all(m in svcs for t in targets for m in (t.get("merged_services") or []))
ok("every folded Service exists") if merged_ok else bad("a folded Service does not exist")

# Pods: the Hub's Pod list of a target is the Pods its Service selects that are
# present (not terminating, with an IP), Ready or not (ADR-002 D2).
def selects(sel, pod):
    labels = pod["metadata"].get("labels") or {}
    return bool(sel) and all(labels.get(k) == v for k, v in sel.items())
mismatch = []
for t in targets:
    s = svcs.get(t["service"])
    if not s:
        continue
    want = {u for u, p in pods.items()
            if selects(s["spec"].get("selector"), p)
            and not p["metadata"].get("deletionTimestamp")
            and (p.get("status") or {}).get("podIP")}
    have = set(t["pods"])
    if want != have:
        mismatch.append("%s (cluster %d, hub %d)" % (t["id"], len(want), len(have)))
ok("every target's Pod list equals the Pods its selector matches") if not mismatch else bad("Pod lists differ: %s" % "; ".join(mismatch))

k = diag.get("k8s") or {}
hub_pods = {p["uid"] for p in k.get("pods") or []}
ok("the Hub's Pod cache has all %d Pods of %s" % (len(pods), k.get("namespace"))) if hub_pods == set(pods) \
    else bad("Hub Pod cache has %d, cluster has %d (missing %s)" % (len(hub_pods), len(pods), sorted(set(pods) - hub_pods)[:5]))
print("        baseline §2.3 lists 10 apps + redis-cart = 11 targets; this cluster has %d" % len(targets))
sys.exit(1 if fails else 0)
PY
	# The checks above print their own PASS/FAIL lines; count them here.
	pass_count=$((pass_count + $(grep -c '^  PASS' "$WORK/targets.out")))
	fail_count=$((fail_count + $(grep -c '^  FAIL' "$WORK/targets.out")))
	summary
}

metrics() {
	need_tools
	load_token
	work_dir
	head2 "same moment: kubectl top and the Hub's Agent values (TASK-005 AC5, ADR-003 V5)"
	date -u +'        sampled at %FT%TZ'
	kube top nodes --no-headers >"$WORK/top-nodes.txt" 2>&1 || note "kubectl top nodes failed: $(head -c 200 "$WORK/top-nodes.txt")"
	kube top pods -n "$TARGET_NS" --containers --no-headers >"$WORK/top-pods.txt" 2>&1 || note "kubectl top pods failed: $(head -c 200 "$WORK/top-pods.txt")"
	kube get pods -n "$TARGET_NS" -o json >"$WORK/pods.json" 2>&1
	hub_get /api/v1/nodes >"$WORK/nodes.json" || die "cannot read /api/v1/nodes"
	hub_get /api/v1/services >"$WORK/services.json" || die "cannot read /api/v1/services"
	hub_get /api/v1/summary >"$WORK/summary.json" || die "cannot read /api/v1/summary"
	python3 - "$WORK" <<'PY'
import json, re, sys
w = sys.argv[1]

def q(s):
    m = re.fullmatch(r"([0-9.]+)([a-zA-Z]*)", s.strip())
    if not m:
        return None
    v, u = float(m.group(1)), m.group(2)
    mult = {"": 1, "m": 1e-3, "Ki": 1024, "Mi": 1024**2, "Gi": 1024**3, "k": 1e3, "M": 1e6, "G": 1e9}.get(u)
    return None if mult is None else v * mult

def fmt(v, d=0):
    return "-" if v is None else ("%.*f" % (d, v))

def diff(a, b):
    return "-" if a is None or b is None else "%+.1f" % (b - a)

nodes = {n["name"]: n for n in json.load(open(w + "/nodes.json"))["nodes"]}
print()
print("        NODES   kubectl top gives % of the node's allocatable; the Agent's CPU is /proc busy time and its memory is")
print("                (MemTotal - MemAvailable) / MemTotal, so the two are close but not the same definition")
print("        %-10s %10s %10s %7s   %10s %10s %7s" % ("node", "top cpu%", "agent cpu%", "diff", "top mem%", "agent mem%", "diff"))
try:
    for line in open(w + "/top-nodes.txt"):
        f = line.split()
        if len(f) < 5:
            continue
        name = f[0]
        tc = float(f[2].rstrip("%")) if f[2].endswith("%") else None
        tm = float(f[4].rstrip("%")) if f[4].endswith("%") else None
        a = nodes.get(name, {})
        ac, am = a.get("cpu_pct"), a.get("mem_pct")
        print("        %-10s %10s %10s %7s   %10s %10s %7s" % (name, fmt(tc), fmt(ac, 1), diff(tc, ac), fmt(tm), fmt(am, 1), diff(tm, am)))
except OSError:
    pass

# Per service: the highest container ratio against its limit, as the Hub shows it.
limits = {}
svc_of = {}
for p in json.load(open(w + "/pods.json")).get("items", []):
    name = p["metadata"]["name"]
    svc_of[name] = (p["metadata"].get("labels") or {}).get("app") or name.rsplit("-", 2)[0]
    for c in p["spec"]["containers"]:
        lim = (c.get("resources") or {}).get("limits") or {}
        limits[(name, c["name"])] = (q(lim["cpu"]) if "cpu" in lim else None, q(lim["memory"]) if "memory" in lim else None)
tcpu, tmem = {}, {}
try:
    for line in open(w + "/top-pods.txt"):
        f = line.split()
        if len(f) < 4:
            continue
        pod, cont, cpu, mem = f[0], f[1], q(f[2]), q(f[3])
        lc, lm = limits.get((pod, cont), (None, None))
        svc = svc_of.get(pod, pod)
        if cpu is not None and lc:
            tcpu[svc] = max(tcpu.get(svc, 0), cpu / lc * 100)
        if mem is not None and lm:
            tmem[svc] = max(tmem.get(svc, 0), mem / lm * 100)
except OSError:
    pass
svcs = {s["name"]: s for s in json.load(open(w + "/services.json"))["services"]}
print()
print("        SERVICES   percent of the container limit, the highest container of the service")
print("        %-24s %10s %10s %7s   %10s %10s %7s" % ("service", "top cpu%", "agent cpu%", "diff", "top mem%", "agent mem%", "diff"))
for name in sorted(svcs):
    s = svcs[name]
    print("        %-24s %10s %10s %7s   %10s %10s %7s%s" % (
        name, fmt(tcpu.get(name), 1), fmt(s.get("cpu_pct"), 1), diff(tcpu.get(name), s.get("cpu_pct")),
        fmt(tmem.get(name), 1), fmt(s.get("mem_pct"), 1), diff(tmem.get(name), s.get("mem_pct")),
        "   (no limit)" if s.get("no_limit") else ""))
obs = json.load(open(w + "/summary.json")).get("observer", {})
for n in obs.get("notes") or []:
    print("        observer note: %s" % n)
print()
print("        kubectl top lags: metrics-server averages over its own window (tens of seconds), the Agent reads the kubelet")
print("        Summary every 5 s. ADR-003 V5 asks for the difference to be recorded; the tolerance is decided after this")
print("        measurement, so there is no PASS/FAIL here. Run it 2-3 times, once while the load is steady.")
PY
	printf '\nRecord the three outputs in TASK-005 Evidence (AC5) and ADR-003 Verification V5.\n'
}

tokens() {
	need_tools
	load_token
	work_dir
	head2 "four tokens against the collection port (ADR-008 V3)"
	local pod node pod_uid other tmp
	read -r pod node _ <<<"$(agent_pods | head -1)"
	[ -n "${pod:-}" ] || die "no Agent Pod found"
	pod_uid=$(kube -n "$NS" get pod "$pod" -o jsonpath='{.metadata.uid}')
	other=$(kube get nodes -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' | grep -vx "$node" | head -1)
	[ -n "$other" ] || die "need a second node for the node-mismatch case"
	note "Agent Pod $pod on $node; mismatch case uses agent_id=$other"

	local t_ok t_aud t_acct
	t_ok=$(kube -n "$NS" create token agent --audience observer-hub --duration 10m \
		--bound-object-kind Pod --bound-object-name "$pod" --bound-object-uid "$pod_uid") || die "cannot create the Agent's token"
	# No --audience: the API server's own audience, which the Hub must refuse.
	t_aud=$(kube -n "$NS" create token agent --duration 10m \
		--bound-object-kind Pod --bound-object-name "$pod" --bound-object-uid "$pod_uid") || die "cannot create the other-audience token"
	t_acct=$(kube -n "$NS" create token hub --audience observer-hub --duration 10m) || die "cannot create the other-account token"

	# The test Pod carries the label the NetworkPolicy allows on the ingest
	# port, so what it sees is what an Agent sees. The tokens are fed on stdin
	# to `kubectl exec`, not written into the Pod spec.
	cat >"$WORK/pod.yaml" <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $TEST_POD
  namespace: $NS
  labels:
    observer.k3s/hub-client: "true"
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
  containers:
    - name: probe
      image: $PROBE_IMAGE
      command: ["sh", "-c", "sleep 300"]
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: ["ALL"]
      resources:
        requests: {cpu: 10m, memory: 16Mi}
        limits: {memory: 32Mi}
YAML
	trap 'kube -n "$NS" delete pod "$TEST_POD" --ignore-not-found --now >/dev/null 2>&1; rm -rf "$WORK"' EXIT
	kube -n "$NS" delete pod "$TEST_POD" --ignore-not-found --now >/dev/null 2>&1
	kube apply -f "$WORK/pod.yaml" >/dev/null || die "cannot create the test Pod"
	kube -n "$NS" wait --for=condition=Ready "pod/$TEST_POD" --timeout=90s >/dev/null || die "the test Pod did not become Ready"

	hub_get /diag >"$WORK/diag-before.json"
	local now seq
	now=$(date -u +%FT%TZ)
	seq=$(date +%s)
	# boot_started_at is far in the past on purpose: for a node whose real Agent
	# is running, this boot is the older one, so the Hub answers stale_boot and
	# the real Agent's state is not touched (ADR-001 D3).
	send() { # label token agent_id seq expected
		local body status
		body="{\"schema_version\":1,\"agent_id\":\"$3\",\"boot_id\":\"00000000000000000000000000000012\",\"seq\":$4,\"boot_started_at\":\"2020-01-01T00:00:00Z\",\"agent_time\":\"$now\"}"
		# The script below runs inside the test Pod (busybox sh). Its first two
		# lines carry the token and the body as single-quoted literals; a JWT
		# and this JSON hold no single quote.
		status=$(
			{
				printf "T='%s'\n" "$2"
				printf "BODY='%s'\n" "$body"
				cat <<SH
if [ -n "\$T" ]; then AUTH="Authorization: Bearer \$T"; else AUTH="X-Observer-Check: no-token"; fi
wget -S -T 5 -O /dev/null --header "Content-Type: application/json" --header "\$AUTH" --post-data "\$BODY" $HUB_INGEST_URL/v1/batches 2>&1 | grep -Eo 'HTTP/[0-9.]+ [0-9]{3}' | head -1 | cut -d' ' -f2
SH
			} | kube -n "$NS" exec -i "$TEST_POD" -- sh -s 2>/dev/null
		)
		status=${status:-none}
		if [ "$status" = "$5" ]; then ok "$1 -> $status"; else bad "$1 -> $status (expected $5)"; fi
	}
	send "no token" "" "$node" "$((seq + 0))" 401
	send "correct token, audience observer-hub, its own node" "$t_ok" "$node" "$((seq + 1))" 200
	send "token of the API server's audience" "$t_aud" "$node" "$((seq + 2))" 401
	send "token of another account (hub)" "$t_acct" "$node" "$((seq + 3))" 403
	send "correct token, agent_id of another node ($other)" "$t_ok" "$other" "$((seq + 4))" 403

	hub_get /diag >"$WORK/diag-after.json"
	python3 - "$WORK/diag-before.json" "$WORK/diag-after.json" <<'PY'
import json, sys
b, a = (json.load(open(p)) for p in sys.argv[1:3])
def c(d, *path):
    for p in path:
        d = (d or {}).get(p)
    return d or 0
print()
print("        Hub counters (before -> after)")
for label, path in [("unauthenticated_total", ("counters", "unauthenticated_total")),
                    ("forbidden_total", ("counters", "forbidden_total")),
                    ("stale_boot_total", ("counters", "stale_boot_total")),
                    ("node_check_skipped_total", ("counters", "node_check_skipped_total")),
                    ("tokenreview node_name_missing_total", ("auth", "verifier", "counters", "node_name_missing_total")),
                    ("tokenreview review_total", ("auth", "verifier", "counters", "review_total"))]:
    print("        %-40s %s -> %s" % (label, c(b, *path), c(a, *path)))
skipped = c(a, "counters", "node_check_skipped_total") - c(b, "counters", "node_check_skipped_total")
missing = c(a, "auth", "verifier", "counters", "node_name_missing_total") - c(b, "auth", "verifier", "counters", "node_name_missing_total")
print()
if skipped:
    print("        RECORD: %d verified request(s) carried NO node name, so the node check was skipped for them" % skipped)
else:
    print("        RECORD: every verified request carried a node name (node_check_skipped_total did not move), so the node check ran")
if missing:
    print("        NOTE: %d TokenReview answer(s) had no node name; the test's account-of-another-service token is not bound to a Pod," % missing)
    print("        and it is refused (403) on its account before the node is looked at. Pod-bound Agent tokens are what ADR-008 V3 is about.")
PY
	summary
}

dashboard() {
	need_tools
	load_token
	work_dir
	local until since
	until=$(date -u +%FT%TZ)
	since=$(date -u -d '5 minutes ago' +%FT%TZ 2>/dev/null || date -u -v-5M +%FT%TZ)

	head2 "token on the screen, the API and the bundle (ADR-009 V5: 401 / 401 / 200)"
	local p s0 s1 s2
	for p in "/" "/api/v1/summary" "/api/v1/export?since=$since&until=$until"; do
		s0=$(hub_status "$p")
		s1=$(hub_status "$p" "wrong-$TOKEN")
		s2=$(hub_status "$p" "$TOKEN")
		if [ "$s0" = 401 ] && [ "$s1" = 401 ] && [ "$s2" = 200 ]; then
			ok "${p%%\?*}: no token $s0, wrong token $s1, right token $s2"
		else
			bad "${p%%\?*}: no token $s0, wrong token $s1, right token $s2 (expected 401 401 200)"
		fi
	done

	head2 "the token is not in the Hub's log"
	kube -n "$NS" logs deploy/observer-hub --tail=-1 >"$WORK/hub.log" 2>&1
	if [ -s "$WORK/hub.log" ]; then
		note "$(wc -l <"$WORK/hub.log") log lines read"
		if grep -qFf <(printf '%s\n' "$TOKEN") "$WORK/hub.log"; then
			bad "the dashboard token appears in the Hub's log"
		else
			ok "the dashboard token does not appear in the Hub's log"
		fi
		note "auth failure lines (counts only, ADR-009 D5):"
		grep -c 'dashboard auth failure' "$WORK/hub.log" | sed 's/^/        /'
	else
		bad "could not read the Hub's log"
	fi

	head2 "5 second refresh (ADR-009 V3) — needs a browser"
	# Read the file first: `curl | grep -q` makes curl fail on the closed pipe
	# and pipefail then reports a miss that is not one.
	if hub_get /app.js >"$WORK/app.js" 2>/dev/null && grep -Eq '(^|[^0-9])5000([^0-9]|$)' "$WORK/app.js"; then
		ok "app.js carries a 5000 ms refresh interval"
	else
		bad "app.js has no 5000 ms interval"
	fi
	cat <<'TXT'
        The measured interval has to be read in a browser (Mac):
          1. open http://<node-ip>:30080 and enter the dashboard token
          2. DevTools -> Network, filter "api/v1": the requests repeat about every 5 s
          3. the "N초 전 갱신" text counts up to ~5 and resets
        Write the observed interval and what the text showed into ADR-009 Verification V3.
TXT
	summary
}

business() {
	need_tools
	load_token
	work_dir
	head2 "business call (GET / on frontend) as the Agents see it (ADR-002 V2 again, TASK-006)"
	date -u +'        sampled at %FT%TZ'
	hub_get /diag >"$WORK/diag.json" || die "cannot read /diag"
	python3 - "$WORK/diag.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
rows = d.get("business") or []
if not rows:
    print("        no business results yet: the Agents have not reported the frontend call (is a target marked business?)")
    sys.exit(2)
print("        %-10s %-22s %6s %5s %6s %8s %8s %8s" % ("agent", "target", "count", "ok", "failed", "p50 ms", "p95 ms", "max ms"))
for r in sorted(rows, key=lambda r: r["agent"]):
    print("        %-10s %-22s %6d %5d %6d %8.1f %8.1f %8.1f" % (r["agent"], r["target_id"], r["count"], r["ok"], r["failed"], r["p50_ms"], r["p95_ms"], r["max_ms"]))
print()
print("        ADR-002 V2 (2026-11-17, calls from the workstation): median 23 ms, per-service CPU +7m at most.")
print("        Rows cover the memory window (15 min); sample again later for a longer run.")
PY
	head2 "kubectl top pods -n $TARGET_NS (the calls' cost on the targets; compare with the 2026-11-17 figure)"
	kube top pods -n "$TARGET_NS" 2>&1 | sed 's/^/        /'
	printf '\nThe verdict (is the load acceptable, is 5 s kept) is yours (ADR-002 V2). Record both blocks in\n'
	printf 'ADR-002 Verification V2 and the TASK-006 Evidence.\n'
}

# A short-lived Pod that sleeps, so a probe can be exec'd into it once the
# NetworkPolicy has had time to learn about it. $1 name, $2 namespace,
# $3 label lines (already indented by 4).
sleeper_pod() {
	cat <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $1
  namespace: $2
  labels:
$3
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
  containers:
    - name: probe
      image: $PROBE_IMAGE
      command: ["sh", "-c", "sleep 300"]
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: ["ALL"]
      resources:
        requests: {cpu: 10m, memory: 16Mi}
        limits: {memory: 32Mi}
YAML
}

# probe_port POD NAMESPACE IP PORT -> REACHED or BLOCKED
probe_port() {
	if kube -n "$2" exec "$1" -- sh -c "timeout 5 nc -w 3 $3 $4 </dev/null >/dev/null 2>&1" >/dev/null 2>&1; then
		echo REACHED
	else
		echo BLOCKED
	fi
}

# ADR-008 V4 again, for the allowed source. scripts/verify.sh probes from a Pod
# that starts probing the moment it starts; the NetworkPolicy controller needs a
# few seconds to learn a new Pod's labels, so that first probe can be refused
# for a source the policy allows (seen 2026-11-22). Here the Pod is already
# running and is probed twice, at once and after a wait, so the difference is on
# record.
netpol() {
	need_tools
	# Globals, not locals: the EXIT trap runs after this function has returned,
	# when a local is gone (and `set -u` turns that into an error).
	local allow=$NETPOL_ALLOW deny=$NETPOL_DENY deny_ns=$NETPOL_DENY_NS
	trap 'kube -n "$NS" delete pod "$NETPOL_ALLOW" --ignore-not-found --now >/dev/null 2>&1; kube -n "$NETPOL_DENY_NS" delete pod "$NETPOL_DENY" --ignore-not-found --now >/dev/null 2>&1' EXIT
	head2 "NetworkPolicy allow/deny pair on the collection port (ADR-008 V4)"
	kube -n "$NS" delete pod "$allow" --ignore-not-found --now >/dev/null 2>&1
	kube -n "$deny_ns" delete pod "$deny" --ignore-not-found --now >/dev/null 2>&1
	sleeper_pod "$allow" "$NS" '    observer.k3s/hub-client: "true"' | kube apply -f - >/dev/null || die "cannot create the allowed-source Pod"
	sleeper_pod "$deny" "$deny_ns" '    observer.k3s/probe: netpol' | kube apply -f - >/dev/null || die "cannot create the denied-source Pod"
	kube -n "$NS" wait --for=condition=Ready "pod/$allow" --timeout=90s >/dev/null || die "the allowed-source Pod did not become Ready"
	kube -n "$deny_ns" wait --for=condition=Ready "pod/$deny" --timeout=90s >/dev/null || die "the denied-source Pod did not become Ready"

	local ip=10.43.0.50 qip first later
	qip=$(kube -n "$NS" get service observer-hub-query -o jsonpath='{.spec.clusterIP}')
	first=$(probe_port "$allow" "$NS" "$ip" 8080)
	note "allowed source, ingest 8080, right after Ready: $first"
	sleep 15
	later=$(probe_port "$allow" "$NS" "$ip" 8080)
	note "allowed source, ingest 8080, 15 s later: $later"
	[ "$later" = REACHED ] && ok "allowed source (hub-client label, $NS) reaches the collection port" || bad "allowed source cannot reach the collection port after 15 s"
	[ "$(probe_port "$allow" "$NS" "$qip" 8090)" = REACHED ] && ok "allowed source reaches the query port" || bad "allowed source cannot reach the query port"
	[ "$(probe_port "$deny" "$deny_ns" "$ip" 8080)" = BLOCKED ] && ok "denied source ($deny_ns) is blocked on the collection port" || bad "denied source reaches the collection port"
	[ "$(probe_port "$deny" "$deny_ns" "$qip" 8090)" = REACHED ] && ok "denied source reaches the query port (no source restriction there)" || bad "denied source cannot reach the query port"
	if [ "$first" = BLOCKED ] && [ "$later" = REACHED ]; then
		note "RECORD: the allowed source was refused right after the Pod started and allowed 15 s later: a policy-sync delay, not a rule problem."
	fi
	summary
}

# timing_report FILE: reads the log of the timing Pod ("t=<n> ingest=<R|B>
# query=<R|B>", one line per second since the container started) and says
# when each port first answered. Prints PASS/FAIL lines and a RECORD line.
timing_report() {
	awk '
	/^t=/ {
		split($1, a, "="); t = a[2] + 0
		split($2, b, "="); ing = b[2]
		split($3, c, "="); qry = c[2]
		n++
		if (ing == "REACHED" && first_ing == "") first_ing = t
		if (ing == "BLOCKED" && first_ing != "") flapped = 1
		if (qry == "REACHED" && first_qry == "") first_qry = t
		if (t == 0) { ing0 = ing; qry0 = qry }
	}
	END {
		printf "samples=%d first_ingest=%s first_query=%s ingest_t0=%s query_t0=%s flapped=%d\n", n, (first_ing == "" ? "never" : first_ing), (first_qry == "" ? "never" : first_qry), ing0, qry0, flapped + 0
	}' "$1"
}

# ADR-008 V4: why does the allowed source fail in scripts/verify.sh? verify.sh
# starts probing the moment its Pod starts. The ingest rule admits a source by
# its label, which the NetworkPolicy controller has to learn first; the query
# rule has no source condition and does not wait for that. This Pod is labelled
# like verify.sh's allowed source and probes both ports once a second from its
# first second, so the moment the ingest port first answers is on record.
netpol_timing() {
	need_tools
	work_dir
	trap 'kube -n "$NS" delete pod "$NETPOL_TIMING" --ignore-not-found --now >/dev/null 2>&1; rm -rf "$WORK"' EXIT
	head2 "when does the allowed source first reach the collection port? (ADR-008 V4)"
	local qip
	qip=$(kube -n "$NS" get service observer-hub-query -o jsonpath='{.spec.clusterIP}')
	[ -n "$qip" ] || die "cannot read the query Service's clusterIP"
	kube -n "$NS" delete pod "$NETPOL_TIMING" --ignore-not-found --now >/dev/null 2>&1
	cat <<YAML | kube apply -f - >/dev/null || die "cannot create the timing Pod"
apiVersion: v1
kind: Pod
metadata:
  name: $NETPOL_TIMING
  namespace: $NS
  labels:
    observer.k3s/hub-client: "true"
    observer.k3s/probe: netpol
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
  containers:
    - name: probe
      image: $PROBE_IMAGE
      command: ["sh", "-c"]
      args:
        - |
          i=0
          while [ \$i -lt 30 ]; do
            if timeout 3 nc -w 2 10.43.0.50 8080 </dev/null >/dev/null 2>&1; then a=REACHED; else a=BLOCKED; fi
            if timeout 3 nc -w 2 $qip 8090 </dev/null >/dev/null 2>&1; then b=REACHED; else b=BLOCKED; fi
            echo "t=\$i ingest=\$a query=\$b"
            i=\$((i + 1))
            sleep 1
          done
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: ["ALL"]
      resources:
        requests: {cpu: 10m, memory: 16Mi}
        limits: {memory: 32Mi}
YAML
	kube -n "$NS" wait --for=jsonpath='{.status.phase}'=Succeeded "pod/$NETPOL_TIMING" --timeout=240s >/dev/null 2>&1 || note "the Pod did not finish in time; reading what it logged so far"
	kube -n "$NS" logs "$NETPOL_TIMING" >"$WORK/timing.log" 2>&1
	sed 's/^/        /' "$WORK/timing.log"
	local r first_ing first_qry flapped ing0 qry0
	r=$(timing_report "$WORK/timing.log")
	note "$r"
	first_ing=$(printf '%s' "$r" | sed -n 's/.*first_ingest=\([^ ]*\).*/\1/p')
	first_qry=$(printf '%s' "$r" | sed -n 's/.*first_query=\([^ ]*\).*/\1/p')
	flapped=$(printf '%s' "$r" | sed -n 's/.*flapped=\([0-9]*\).*/\1/p')
	ing0=$(printf '%s' "$r" | sed -n 's/.*ingest_t0=\([^ ]*\).*/\1/p')
	qry0=$(printf '%s' "$r" | sed -n 's/.*query_t0=\([^ ]*\).*/\1/p')
	if [ "$first_ing" = never ] || [ -z "$first_ing" ]; then
		bad "the allowed source never reached the collection port in the whole run: not a timing problem"
	else
		ok "the allowed source reached the collection port, first at t=${first_ing}s after the container started"
		if [ "$flapped" != 0 ]; then bad "the collection port went BLOCKED again after it first answered"; fi
		if [ "$first_ing" -gt 0 ] && [ "$ing0" = BLOCKED ]; then
			note "RECORD: BLOCKED for the first ${first_ing}s while the query port answered from t=${first_qry}s: the ingest rule admits the Pod only after the policy controller has learned its label. verify.sh probes at once and reads that window as a failure."
		else
			note "RECORD: REACHED from t=0. The first-second refusal seen in verify.sh is not explained by label timing; look at the probe Pod in verify.sh next."
		fi
	fi
	summary
}

hub_restart() {
	need_tools
	load_token
	mkdir -p "$STATE_DIR"
	local phase=${1:-}
	case $phase in
	before)
		head2 "before: Hub Pod and Agent state"
		local pod uid
		pod=$(kube -n "$NS" get pods -l app.kubernetes.io/component=hub -o jsonpath='{.items[0].metadata.name}')
		uid=$(kube -n "$NS" get pods -l app.kubernetes.io/component=hub -o jsonpath='{.items[0].metadata.uid}')
		[ -n "$pod" ] || die "no Hub Pod"
		printf '%s %s\n' "$pod" "$uid" >"$STATE_DIR/hub-restart.before"
		note "Hub Pod $pod ($uid)"
		agent_pods | while read -r apod anode aip; do
			printf '        %-10s %-28s ' "$anode" "$apod"
			agent_diag "$aip" | python3 -c 'import json,sys; h=json.load(sys.stdin)["hub"]; print("state=%s buffer_len=%s overwritten=%s acked_seq=%s" % (h["state"],h["buffer_len"],h["overwritten_total"],h["acked_seq"]))' 2>/dev/null || echo "(Agent /diag unreachable)"
		done
		cat <<TXT

Now delete the Hub Pod yourself (this changes the cluster, so it is not run here):

    $KUBECTL_BIN -n $NS delete pod -l app.kubernetes.io/component=hub

Then, within a few seconds (the sooner, the more of the reconnect it sees):

    scripts/task-012-check.sh hub-restart after
TXT
		;;
	after)
		[ -f "$STATE_DIR/hub-restart.before" ] || die "run 'hub-restart before' first"
		local oldpod olduid
		read -r oldpod olduid <"$STATE_DIR/hub-restart.before"
		head2 "after: waiting for the replacement Hub Pod (up to 180 s)"
		local deadline=$((SECONDS + 180)) newpod="" newuid=""
		while [ $SECONDS -lt $deadline ]; do
			newuid=$(kube -n "$NS" get pods -l app.kubernetes.io/component=hub -o jsonpath='{.items[0].metadata.uid}' 2>/dev/null)
			if [ -n "$newuid" ] && [ "$newuid" != "$olduid" ]; then
				newpod=$(kube -n "$NS" get pods -l app.kubernetes.io/component=hub -o jsonpath='{.items[0].metadata.name}')
				break
			fi
			sleep 2
		done
		[ -n "$newpod" ] || die "no replacement Hub Pod appeared; was the old one deleted?"
		note "replacement Pod $newpod (the old one was $oldpod)"
		start=$SECONDS
		deadline=$((SECONDS + 120))
		max_buf=0
		connected_at=""
		printf '        %5s  %-8s  %s\n' "t(s)" "hub" "agents (state/buffer_len)"
		while [ $SECONDS -lt $deadline ]; do
			hubok=down
			[ "$(hub_status /healthz)" = 200 ] && hubok=up
			line=""
			conn=0
			total=0
			while read -r apod anode aip; do
				total=$((total + 1))
				out=$(agent_diag "$aip" | python3 -c 'import json,sys; h=json.load(sys.stdin)["hub"]; print(h["state"], h["buffer_len"])' 2>/dev/null) || out="? ?"
				st=${out% *}
				bl=${out#* }
				line="$line $anode=$st/$bl"
				[ "$st" = connected ] && conn=$((conn + 1))
				case $bl in '' | '?') ;; *) [ "$bl" -gt "$max_buf" ] && max_buf=$bl ;; esac
			done < <(agent_pods)
			printf '        %5d  %-8s %s\n' "$((SECONDS - start))" "$hubok" "$line"
			if [ "$conn" = "$total" ] && [ "$total" -gt 0 ] && [ "$hubok" = up ]; then
				connected_at=$((SECONDS - start))
				break
			fi
			sleep 3
		done
		if [ -n "$connected_at" ]; then ok "all Agents connected again after ${connected_at} s (measured from the Pod appearing)"; else bad "not every Agent was connected within 120 s"; fi
		note "largest Agent buffer_len seen: $max_buf (ring capacity 12)"
		sleep 5
		work_dir
		if hub_get /diag >"$WORK/diag.json" 2>/dev/null; then
			python3 - "$WORK/diag.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
c = d.get("counters", {})
a = (d.get("auth", {}).get("verifier") or {})
print()
print("        new Hub: started_at=%s boot_id=%s" % (d.get("started_at"), d.get("boot_id")))
print("        received=%s applied=%s duplicate=%s stale_seq=%s stale_boot=%s late=%s resent=%s" % tuple(
    c.get(k) for k in ("received_total", "applied_total", "duplicate_total", "stale_seq_total", "stale_boot_total", "late_total", "resent_total")))
print("        auth: unauthenticated=%s forbidden=%s auth_unavailable(503)=%s" % (
    c.get("unauthenticated_total"), c.get("forbidden_total"), c.get("auth_unavailable_total")))
print("        tokenreview first_success_at=%s review_total=%s cache_entries=%s" % (
    a.get("first_success_at"), (a.get("counters") or {}).get("review_total"), a.get("cache_entries")))
from datetime import datetime
def t(x):
    return datetime.fromisoformat(x.replace("Z", "+00:00")[:26] + "+00:00") if x else None
st, fs = t(d.get("started_at")), t(a.get("first_success_at"))
if st and fs:
    print("        first TokenReview success %.1f s after the new Hub started (ADR-008 V7: time to the first accepted batch)" % (fs - st).total_seconds())
for h in sorted(d.get("heartbeats") or [], key=lambda x: x["agent_id"]):
    print("        heartbeat %-10s last_seq=%-6s recv_time=%s" % (h["agent_id"], h["last_seq"], h["recv_time"]))
print()
print("        RECORD (ADR-008 V7): auth_unavailable_total above is the number of 503s before the first TokenReview success;")
print("        RECORD (ADR-001 Verification): late/resent/duplicate show the Agents replaying what they buffered.")
PY
		else
			bad "cannot read the new Hub's /diag"
		fi
		summary
		;;
	*)
		die "usage: $0 hub-restart before|after"
		;;
	esac
}

usage() {
	sed -n '2,26p' "$0"
	exit "${1:-0}"
}

case ${1:-} in
transfer) transfer ;;
preflight) preflight ;;
metrics) metrics ;;
netpol) netpol ;;
netpol-timing) netpol_timing ;;
targets) targets ;;
tokens) tokens ;;
dashboard) dashboard ;;
business) business ;;
hub-restart)
	shift
	hub_restart "${1:-}"
	;;
-h | --help | help) usage 0 ;;
"") usage 1 ;;
*)
	printf 'unknown subcommand: %s\n\n' "$1" >&2
	usage 1
	;;
esac
