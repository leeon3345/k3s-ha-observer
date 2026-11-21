// Package targets turns a Kubernetes snapshot into the probe target list the
// Hub sends to the Agents.
//
// ADR-002 D2 makes the target a Service address (ClusterIP:port), never a DNS
// name, so a CoreDNS failure stays separable from a target failure, and has
// the Hub discover the list from the API rather than read service names out
// of configuration (bonus L3). The probe method comes from the
// readinessProbe of the Pods behind the Service, so nothing about how a
// service answers is configured by hand either.
//
// Build is a pure function of the snapshot: the same snapshot always produces
// the same list and the same version. The version is a hash of the list's
// content, so it changes when, and only when, the list changes
// (ADR-002 D5, Task Scope 3).
package targets

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// DefaultNamespace is the observed Namespace. Online Boutique was moved there
// from `default` on 2026-11-17 (baseline §2.1, ADR-008 D2). It is the default
// of a setting rather than a constant in the code path, because the Namespace
// has moved once already.
const DefaultNamespace = "online-boutique"

// BusinessService is the Service that also gets the read-only business call:
// GET / on the frontend, the home page only (ADR-002 D1·D8). The Agent makes
// the call; this only marks which target it belongs to.
const BusinessService = "frontend"

// versionPrefix keeps a target list version recognisable in a log line and
// leaves room to change how the hash is computed later. The whole value stays
// inside wire.MaxTargetsVersionLen and the character set
// wire.ValidTargetsVersion accepts.
const versionPrefix = "v1-"

// versionBytes is how much of the hash goes into the version: 12 bytes is 24
// hex characters, which is far past any accidental collision between two
// target lists of this cluster.
const versionBytes = 12

// Build returns the probe target list for one Namespace and its version.
//
// The list holds the Namespace's Services that have both a selector and a
// ClusterIP (ADR-002 D2). Services sharing a selector and a targetPort are
// folded into one target so one Pod set cannot open two Incidents, and the
// ClusterIP Service is the representative one.
//
// The returned list is never nil: a Namespace with no eligible Service gives
// an empty, non-nil list, which TASK-008 encodes as `"targets": []`, meaning
// "no targets". `null` is reserved for "your version is current"
// (TASK-008 Scope, 2026-11-21).
func Build(snap k8s.Snapshot, namespace string) (version string, list []wire.Target) {
	if namespace == "" {
		namespace = DefaultNamespace
	}

	pods := presentPods(snap, namespace)
	groups := groupServices(snap, namespace, pods)

	list = make([]wire.Target, 0, len(groups))
	for _, g := range groups {
		t, ok := g.target()
		if !ok {
			continue
		}
		list = append(list, t)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })

	return hashVersion(list), list
}

// presentPods returns the Namespace's Pods that ADR-002 D2 counts as present:
// not terminating and holding an IP. A Pod that is not Ready stays in, so the
// failure of a Pod that stopped answering is still recorded.
//
// They are sorted by UID so a target's Pod list, and with it the version, does
// not change just because the API returned the Pods in another order.
func presentPods(snap k8s.Snapshot, namespace string) []k8s.Pod {
	var out []k8s.Pod
	for _, p := range snap.Pods {
		if p.Metadata.Namespace != namespace || !p.Present() {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.UID < out[j].Metadata.UID })
	return out
}

// group is one probe target under construction: the Services that share a
// selector and a resolved targetPort set, and the Pods behind them.
type group struct {
	key      string
	selector map[string]string
	// services are the group's Services, sorted by name.
	services []k8s.Service
	// ports maps a resolved targetPort number to the Service port number
	// reached through it, taken from the representative Service.
	ports map[int]int
	// backends are the Pods matching the selector.
	backends []k8s.Pod
}

// groupServices collects the Namespace's eligible Services into groups,
// returned in a stable order.
func groupServices(snap k8s.Snapshot, namespace string, pods []k8s.Pod) []*group {
	byKey := make(map[string]*group)
	var order []string

	for _, svc := range snap.Services {
		if !eligible(svc, namespace) {
			continue
		}
		backends := matchingPods(pods, svc.Spec.Selector)
		resolved := resolvedTargetPorts(svc, backends)
		if len(resolved) == 0 {
			// Every port of this Service names a targetPort that no backend
			// Pod declares, so there is no address to probe. Guessing a port
			// here would produce a target that always fails.
			continue
		}
		key := groupKey(svc.Spec.Selector, resolved)
		g := byKey[key]
		if g == nil {
			g = &group{
				key:      key,
				selector: svc.Spec.Selector,
				backends: backends,
			}
			byKey[key] = g
			order = append(order, key)
		}
		g.services = append(g.services, svc)
	}

	out := make([]*group, 0, len(order))
	sort.Strings(order)
	for _, key := range order {
		g := byKey[key]
		sort.Slice(g.services, func(i, j int) bool {
			return g.services[i].Metadata.Name < g.services[j].Metadata.Name
		})
		// The representative is the type ClusterIP Service (ADR-002 D2); with
		// none, or with several, the first by name. frontend-external is a
		// LoadBalancer, so frontend represents that pair.
		rep := g.services[0]
		for _, svc := range g.services {
			if svc.Spec.Type == serviceTypeClusterIP {
				rep = svc
				break
			}
		}
		g.ports = resolvedTargetPorts(rep, g.backends)
		g.services = append([]k8s.Service{rep}, others(g.services, rep)...)
		out = append(out, g)
	}
	return out
}

const serviceTypeClusterIP = "ClusterIP"

// others returns the group's Services apart from the representative, in name
// order.
func others(services []k8s.Service, rep k8s.Service) []k8s.Service {
	var out []k8s.Service
	for _, svc := range services {
		if svc.Metadata.Name == rep.Metadata.Name {
			continue
		}
		out = append(out, svc)
	}
	return out
}

// eligible reports whether a Service is a probe target candidate: in the
// observed Namespace, with a selector, and with a ClusterIP. A headless
// Service has no address to probe and a selector-less one has an unknown
// backend set (ADR-002 D2, ADR-004 D3).
func eligible(svc k8s.Service, namespace string) bool {
	if svc.Metadata.Namespace != namespace {
		return false
	}
	if len(svc.Spec.Selector) == 0 {
		return false
	}
	ip := svc.Spec.ClusterIP
	return ip != "" && ip != "None"
}

func matchingPods(pods []k8s.Pod, selector map[string]string) []k8s.Pod {
	var out []k8s.Pod
	for _, p := range pods {
		if p.MatchesSelector(selector) {
			out = append(out, p)
		}
	}
	return out
}

// resolvedTargetPorts maps each of a Service's TCP ports to the container
// port it reaches, resolving a named targetPort against the backend Pods'
// container ports (ADR-002 D2). The result is keyed by the resolved
// targetPort, so two Services that spell the same targetPort differently
// still compare equal.
func resolvedTargetPorts(svc k8s.Service, backends []k8s.Pod) map[int]int {
	out := make(map[int]int)
	for _, p := range svc.Spec.Ports {
		// Only TCP is probed: ADR-002 D1's connect, HTTP and gRPC probes are
		// all TCP. An empty protocol is TCP, which is the API's default.
		if p.Protocol != "" && p.Protocol != "TCP" {
			continue
		}
		target, ok := resolveAgainstBackends(p.TargetPort, p.Port, backends)
		if !ok {
			continue
		}
		// A Service may expose the same container port on two of its own
		// ports; the lower Service port wins so the choice is stable.
		if existing, seen := out[target]; seen && existing <= p.Port {
			continue
		}
		out[target] = p.Port
	}
	return out
}

// resolveAgainstBackends resolves one IntOrString port. A number resolves to
// itself and an absent targetPort to the Service port; a name is looked up in
// the backend Pods, in their sorted order, so the answer does not depend on
// which replica the API listed first.
func resolveAgainstBackends(port k8s.IntOrString, fallback int, backends []k8s.Pod) (int, bool) {
	if port.Empty() {
		return fallback, fallback > 0
	}
	if port.IsInt {
		return port.Int, port.Int > 0
	}
	for _, p := range backends {
		if n, ok := p.ContainerPortNumber(port.Str); ok && n > 0 {
			return n, true
		}
	}
	return 0, false
}

// groupKey is what makes two Services one target: the same selector and the
// same set of resolved targetPorts (ADR-002 D2).
func groupKey(selector map[string]string, ports map[int]int) string {
	var b strings.Builder
	for _, k := range sortedKeys(selector) {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(selector[k])
		b.WriteByte(',')
	}
	b.WriteByte('|')
	nums := make([]int, 0, len(ports))
	for target := range ports {
		nums = append(nums, target)
	}
	sort.Ints(nums)
	for _, n := range nums {
		b.WriteString(strconv.Itoa(n))
		b.WriteByte(',')
	}
	return b.String()
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// target builds the wire target for one group. The second return is false
// when the group cannot be probed, which drops it from the list rather than
// publishing a target the Agent could only fail.
func (g *group) target() (wire.Target, bool) {
	rep := g.services[0]

	method, port, path, headers := g.probe()
	if port == 0 {
		return wire.Target{}, false
	}

	id := rep.Metadata.Namespace + "/" + rep.Metadata.Name + ":" + strconv.Itoa(port)
	if !wire.ValidTargetID(id) {
		// A name outside the Kubernetes object character set cannot become a
		// target ID: the Agent copies the ID into every probe result and the
		// Hub validates it there (wire.ValidTargetID), so a target that could
		// not round-trip is left out here.
		return wire.Target{}, false
	}

	t := wire.Target{
		ID:        id,
		Namespace: rep.Metadata.Namespace,
		Service:   rep.Metadata.Name,
		ClusterIP: rep.Spec.ClusterIP,
		Port:      port,
		Method:    method,
		HTTPPath:  path,
	}
	if len(headers) > 0 {
		t.HTTPHeaders = headers
	}
	for _, svc := range g.services[1:] {
		t.MergedServices = append(t.MergedServices, svc.Metadata.Name)
	}
	// The business call belongs to the frontend, whichever of the group's
	// Services carries that name: frontend represents the pair, but the
	// marking should not depend on which one became the representative.
	for _, svc := range g.services {
		if svc.Metadata.Name == BusinessService {
			t.Business = true
			break
		}
	}
	for _, p := range g.backends {
		t.Pods = append(t.Pods, wire.TargetPod{
			UID: p.Metadata.UID,
			IP:  p.Status.PodIP,
		})
	}
	return t, true
}

// probe picks the probe method and the Service port from the readinessProbe
// of the Pods behind the group (ADR-002 D2): gRPC becomes a gRPC health
// check, HTTP the same path and headers, and TCP or no definition a connect
// only. The port is the Service port whose targetPort is the readinessProbe's
// port.
//
// With no usable readinessProbe the target is still probed, by connecting to
// its lowest Service port: a Service with no readiness definition is still
// worth knowing the reachability of, and ADR-002 D2 maps "no definition" to
// connect only.
func (g *group) probe() (method string, port int, path string, headers []wire.HTTPHeader) {
	for _, pod := range g.backends {
		for _, c := range pod.Spec.Containers {
			if c.ReadinessProbe == nil {
				continue
			}
			m, probePort, p, h, ok := readFromProbe(pod, c.ReadinessProbe)
			if !ok {
				continue
			}
			svcPort, ok := g.ports[probePort]
			if !ok {
				// The readinessProbe watches a port the Service does not
				// expose. Probing another port with this method would be a
				// different check than the one the cluster itself makes.
				continue
			}
			return m, svcPort, p, h
		}
	}
	return wire.ProbeMethodTCP, g.lowestPort(), "", nil
}

// readFromProbe reads one readinessProbe. An exec probe has none of the three
// handlers and is reported as unusable, which ADR-002 D2 treats like "no
// definition".
func readFromProbe(pod k8s.Pod, probe *k8s.Probe) (method string, port int, path string, headers []wire.HTTPHeader, ok bool) {
	switch {
	case probe.GRPC != nil:
		if probe.GRPC.Port <= 0 {
			return "", 0, "", nil, false
		}
		return wire.ProbeMethodGRPC, probe.GRPC.Port, "", nil, true
	case probe.HTTPGet != nil:
		n, ok := pod.ResolvePort(probe.HTTPGet.Port, 0)
		if !ok {
			return "", 0, "", nil, false
		}
		path = probe.HTTPGet.Path
		if path == "" {
			path = "/"
		}
		for _, h := range probe.HTTPGet.HTTPHeaders {
			headers = append(headers, wire.HTTPHeader{Name: h.Name, Value: h.Value})
		}
		return wire.ProbeMethodHTTP, n, path, headers, true
	case probe.TCPSocket != nil:
		n, ok := pod.ResolvePort(probe.TCPSocket.Port, 0)
		if !ok {
			return "", 0, "", nil, false
		}
		return wire.ProbeMethodTCP, n, "", nil, true
	}
	return "", 0, "", nil, false
}

// lowestPort is the group's lowest Service port, used when no readinessProbe
// decides one.
func (g *group) lowestPort() int {
	lowest := 0
	for _, svcPort := range g.ports {
		if lowest == 0 || svcPort < lowest {
			lowest = svcPort
		}
	}
	return lowest
}

// hashVersion is the version of a target list: a hash of the list's content,
// so two snapshots that produce the same list produce the same version and an
// Agent is sent the list again only when something in it actually changed
// (ADR-002 D5).
//
// The list is encoded with encoding/json, which writes struct fields in
// declaration order, and Build has already sorted the list and everything in
// it, so the encoding is canonical.
func hashVersion(list []wire.Target) string {
	data, err := json.Marshal(list)
	if err != nil {
		// wire.Target holds only strings, ints and bools, so this cannot
		// happen; a version that changes every call would make the Hub resend
		// the list forever, so the error is not swallowed into one.
		panic(fmt.Sprintf("targets: encode list for version: %v", err))
	}
	sum := sha256.Sum256(data)
	return versionPrefix + fmt.Sprintf("%x", sum[:versionBytes])
}
