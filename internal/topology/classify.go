package topology

import (
	"net/netip"

	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// This file is the classification of ADR-011 D2 (TASK-014 Scope 4): which
// entry of which node's conntrack table is an Edge, and between which
// workloads. It reads one k8s.Snapshot and nothing else, so a table test can
// state every case with plain values (AC1).
//
// The order is fixed, and a rule that matches ends the decision:
//
//  0. infrastructure: the source is a node address, or the `.0` (flannel) or
//     `.1` (cni0, where kubelet probes come from) of a node's Pod range. Those
//     two sit inside the Pod range, so they are judged before rule 1.
//  1. Pod origin: the source is the address of a real Pod, scheduled on the
//     node whose table this is, not on the host network. A Pod on another
//     node is a copy of a connection that node reports itself, and is dropped.
//  2. external entry: the source is outside the cluster, the destination is
//     this node's address and the port is a Service's NodePort.
//  3. anything else is dropped.
//
// Only the origin node's entry makes an Edge, so a connection that crosses
// two nodes is counted once. A connection whose origin node has no entry is
// lost rather than rebuilt from the other node's copy (ADR-011 D2 "남는 위험").

// External is the name of the node that stands for traffic from outside the
// cluster, the entry point of the graph.
const External = "external"

// Drop reasons, for the counters of a table test and /diag.
const (
	dropInfra      = "infra"
	dropOtherNode  = "other_node_pod"
	dropNotService = "no_service"
	dropOutside    = "outside"
)

// podInfo is what the index keeps of a Pod.
type podInfo struct {
	node      string
	namespace string
	workload  string
	observer  bool
}

// svcInfo is a Service as the graph names it.
type svcInfo struct {
	name      string
	namespace string
	// observer is true for a Service of the observer itself: the Hub's own
	// ports, which the operator's browser reaches through a NodePort.
	observer bool
	// kubeAPI is the `default/kubernetes` Service: every controller and
	// operator Pod talks to it, so it says nothing about the application.
	kubeAPI bool
}

// index is the lookup structure of one snapshot, built once per Build call.
type index struct {
	namespace string
	pods      map[netip.Addr]podInfo
	// ambiguous holds the addresses more than one Pod reports, which happens
	// for a moment after an address is reused. They map to no Pod, like
	// k8s.Snapshot.PodByIP (ADR-004 D4).
	ambiguous map[netip.Addr]bool
	services  map[netip.Addr]svcInfo
	nodePorts map[int]svcInfo
	nodeIP    map[netip.Addr]string // node address -> node name
	infra     map[netip.Addr]bool   // the .0 and .1 of every node's Pod range
	podCIDRs  []netip.Prefix
}

// observerNamespaces are the Namespaces the observer itself runs in. A Pod in
// one of them, or labelled as part of the project, is "Observer 발" (ADR-011
// D6).
var observerNamespaces = map[string]bool{
	"observer-system":       true,
	"observer-net":          true,
	"observer-net-precheck": true,
}

const partOfLabel = "app.kubernetes.io/part-of"
const partOfValue = "k3s-ha-observer"

// infraNamespaces are the Namespaces of the platform itself (TASK-016 Q5). An
// Edge whose caller is a Pod there is `system`, hidden by default like the
// observer's own Edges but under its own toggle, because it is the cluster's
// traffic and not the observer's.
var infraNamespaces = map[string]bool{
	"kube-system": true,
}

func isObserverObject(namespace string, labels map[string]string) bool {
	return observerNamespaces[namespace] || labels[partOfLabel] == partOfValue
}

func newIndex(snap k8s.Snapshot, namespace string) *index {
	ix := &index{
		namespace: namespace,
		pods:      map[netip.Addr]podInfo{},
		ambiguous: map[netip.Addr]bool{},
		services:  map[netip.Addr]svcInfo{},
		nodePorts: map[int]svcInfo{},
		nodeIP:    map[netip.Addr]string{},
		infra:     map[netip.Addr]bool{},
	}

	for _, n := range snap.Nodes {
		for _, a := range n.NodeAddresses("InternalIP") {
			if addr, err := netip.ParseAddr(a); err == nil {
				ix.nodeIP[addr] = n.Metadata.Name
			}
		}
		cidrs := n.Spec.PodCIDRs
		if len(cidrs) == 0 && n.Spec.PodCIDR != "" {
			cidrs = []string{n.Spec.PodCIDR}
		}
		for _, c := range cidrs {
			p, err := netip.ParsePrefix(c)
			if err != nil || !p.Addr().Is4() {
				continue
			}
			p = p.Masked()
			ix.podCIDRs = append(ix.podCIDRs, p)
			base := p.Addr()
			ix.infra[base] = true        // 10.42.N.0, the flannel address
			ix.infra[base.Next()] = true // 10.42.N.1, cni0
		}
	}

	for i := range snap.Pods {
		p := &snap.Pods[i]
		// A Pod on the host network carries the node's address, which several
		// share: those are classified by node address, not attributed to a Pod.
		if p.Spec.HostNetwork {
			continue
		}
		info := podInfo{
			node:      p.Spec.NodeName,
			namespace: p.Metadata.Namespace,
			workload:  ix.qualify(p.Metadata.Namespace, k8s.WorkloadName(*p)),
			observer:  isObserverObject(p.Metadata.Namespace, p.Metadata.Labels),
		}
		ips := []string{p.Status.PodIP}
		for _, x := range p.Status.PodIPs {
			ips = append(ips, x.IP)
		}
		seen := map[netip.Addr]bool{}
		for _, s := range ips {
			addr, err := netip.ParseAddr(s)
			if err != nil || seen[addr] {
				continue
			}
			seen[addr] = true
			if _, dup := ix.pods[addr]; dup {
				ix.ambiguous[addr] = true
				continue
			}
			ix.pods[addr] = info
		}
	}
	for addr := range ix.ambiguous {
		delete(ix.pods, addr)
	}

	for i := range snap.Services {
		s := &snap.Services[i]
		info := svcInfo{
			name:      ix.qualify(s.Metadata.Namespace, s.Metadata.Name),
			namespace: s.Metadata.Namespace,
			observer:  isObserverObject(s.Metadata.Namespace, s.Metadata.Labels),
			kubeAPI:   s.Metadata.Namespace == "default" && s.Metadata.Name == "kubernetes",
		}
		ips := append([]string{s.Spec.ClusterIP}, s.Spec.ClusterIPs...)
		for _, ip := range ips {
			if ip == "" || ip == "None" {
				continue
			}
			if addr, err := netip.ParseAddr(ip); err == nil {
				ix.services[addr] = info
			}
		}
		for _, port := range s.Spec.Ports {
			if port.NodePort != 0 {
				ix.nodePorts[port.NodePort] = info
			}
		}
	}
	return ix
}

// qualify names a workload or Service. The observed Namespace's names stand
// bare, as the dashboard shows services; any other Namespace is prefixed so
// two workloads of the same name cannot be one node of the graph.
func (ix *index) qualify(namespace, name string) string {
	if ix.namespace == "" || namespace == "" || namespace == ix.namespace {
		return name
	}
	return namespace + "/" + name
}

// inPodRange reports whether the address is inside any node's Pod range.
func (ix *index) inPodRange(a netip.Addr) bool {
	for _, p := range ix.podCIDRs {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// hit is one classified entry: the Edge it belongs to and what makes the Edge.
type hit struct {
	from, to string
	via      string
	// observer: the caller or the destination belongs to the observer itself
	// (ADR-011 D6, TASK-016 Q5 rule 1). system: the caller is a Pod of an
	// infrastructure Namespace or the destination is the Kubernetes API Service
	// (TASK-016 Q5 rule 2). The screen hides both by default.
	observer bool
	system   bool
}

// dest is where a Pod-origin entry went, as far as the two quiet-Edge rules
// need to know.
type dest struct {
	to, via  string
	observer bool
	kubeAPI  bool
}

// classify decides one entry of the table of node. ok is false for an entry
// that is not an Edge, with the reason.
func (ix *index) classify(node string, f wire.Flow) (h hit, reason string, ok bool) {
	src := f.OrigSrc

	// Rule 0: infrastructure.
	if _, isNode := ix.nodeIP[src]; isNode || ix.infra[src] {
		return hit{}, dropInfra, false
	}

	// Rule 1: Pod origin.
	if p, isPod := ix.pods[src]; isPod {
		if p.node != node {
			return hit{}, dropOtherNode, false
		}
		d, found := ix.target(f)
		if !found {
			return hit{}, dropNotService, false
		}
		return hit{
			from: p.workload, to: d.to, via: d.via,
			observer: p.observer || d.observer,
			system:   infraNamespaces[p.namespace] || d.kubeAPI,
		}, "", true
	}

	// Rule 2: external entry. The source is outside every node's Pod range
	// (a client on the nodes' own subnet is outside too, which is why this is
	// not judged by the subnet), the destination is this node's address and
	// the port is a real NodePort. API server and kubelet ports are node ports
	// and not Service entries.
	if !ix.inPodRange(src) && ix.nodeIP[f.OrigDst] == node {
		if svc, isNodePort := ix.nodePorts[int(f.OrigDport)]; isNodePort {
			to, obs := svc.name, svc.observer
			if b, isPod := ix.pods[f.ReplySrc]; isPod {
				to, obs = b.workload, obs || b.observer
			}
			return hit{from: External, to: to, via: svc.name, observer: obs}, "", true
		}
		return hit{}, dropNotService, false
	}

	// Rule 3.
	if ix.inPodRange(src) {
		return hit{}, dropOtherNode, false
	}
	return hit{}, dropOutside, false
}

// target resolves where a Pod-origin entry went: a Service ClusterIP, a Pod
// directly, or a node's NodePort. The backend is the reply source when that is
// a Pod; a backend that is not a Pod (the API server on a node address, or a
// NodePort of another node that is not translated yet) leaves the Service
// itself as the target, which is the "백엔드 미상" Edge of the Task.
func (ix *index) target(f wire.Flow) (d dest, ok bool) {
	dst := f.OrigDst
	if svc, isSvc := ix.services[dst]; isSvc {
		return ix.viaService(f, svc), true
	}
	if p, isPod := ix.pods[dst]; isPod {
		return dest{to: p.workload, observer: p.observer}, true
	}
	if _, isNode := ix.nodeIP[dst]; isNode {
		if svc, isNodePort := ix.nodePorts[int(f.OrigDport)]; isNodePort {
			return ix.viaService(f, svc), true
		}
	}
	return dest{}, false
}

// viaService is the destination of a call that went through a Service: the
// backend workload when the reply names a Pod, the Service itself otherwise.
func (ix *index) viaService(f wire.Flow, svc svcInfo) dest {
	d := dest{to: svc.name, via: svc.name, observer: svc.observer, kubeAPI: svc.kubeAPI}
	if b, isPod := ix.pods[f.ReplySrc]; isPod {
		d.to, d.observer = b.workload, d.observer || b.observer
	}
	return d
}

// isOpen reports whether the entry is a connection that is still open: a
// TIME_WAIT or CLOSE entry is a closed one waiting to expire.
func isOpen(f wire.Flow) bool {
	return f.State != tcpTimeWait && f.State != tcpClose
}

// The conntrack TCP state numbers the contract carries (wire.FlowStateMax).
const (
	tcpEstablished = 3
	tcpTimeWait    = 7
	tcpClose       = 8
)

// recentSlackS is how far below the largest timeout an ESTABLISHED entry may
// be and still count as having seen a packet: "최대값 − 남은 timeout ≤ 60초"
// (ADR-011 D2 "활성 판정").
const recentSlackS = 60

// hasActivity reports whether the entry shows something happened lately. A
// new connection, a failed attempt, a state that is not steady (handshake,
// teardown, TIME_WAIT, CLOSE) is activity by itself. An ESTABLISHED entry is
// activity only if its remaining timeout is near the maximum, which means a
// packet reset it a moment ago; with the maximum unknown it cannot be told, so
// the entry counts rather than letting a live Edge go idle on a guess.
func hasActivity(f wire.Flow, establishedMaxS uint32) bool {
	if f.New || f.Unanswered || f.State != tcpEstablished {
		return true
	}
	if establishedMaxS == 0 {
		return true
	}
	return int64(establishedMaxS)-int64(f.TimeoutS) <= recentSlackS
}
