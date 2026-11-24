package topology

import (
	"net/netip"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// The fixture is this cluster as ADR-011 measured it: three nodes on
// 192.168.64.0/24 with Pod ranges 10.42.N.0/24, the Online Boutique in
// online-boutique, and the addresses of DR-8 and V12.

const ns = "online-boutique"

func addr(s string) netip.Addr { return netip.MustParseAddr(s) }

func node(name, ip, cidr string) k8s.Node {
	return k8s.Node{
		Metadata: k8s.ObjectMeta{Name: name},
		Spec:     k8s.NodeSpec{PodCIDR: cidr, PodCIDRs: []string{cidr}},
		Status:   k8s.NodeStatus{Addresses: []k8s.NodeAddress{{Type: "InternalIP", Address: ip}, {Type: "Hostname", Address: name}}},
	}
}

func owned(kind, name string) []k8s.OwnerReference {
	t := true
	return []k8s.OwnerReference{{Kind: kind, Name: name, Controller: &t}}
}

// deployPod is a Pod of a Deployment: owned by a ReplicaSet named
// <deployment>-<hash>, with the pod-template-hash label.
func deployPod(namespace, deployment, ip, nodeName string) k8s.Pod {
	const hash = "64779c878"
	return k8s.Pod{
		Metadata: k8s.ObjectMeta{
			Name: deployment + "-" + hash + "-x", Namespace: namespace, UID: "uid-" + deployment + "-" + ip,
			Labels:          map[string]string{"pod-template-hash": hash},
			OwnerReferences: owned("ReplicaSet", deployment+"-"+hash),
		},
		Spec:   k8s.PodSpec{NodeName: nodeName},
		Status: k8s.PodStatus{PodIP: ip, PodIPs: []k8s.PodIP{{IP: ip}}},
	}
}

func service(namespace, name, clusterIP string, port, nodePort int) k8s.Service {
	return k8s.Service{
		Metadata: k8s.ObjectMeta{Name: name, Namespace: namespace},
		Spec: k8s.ServiceSpec{
			ClusterIP: clusterIP, ClusterIPs: []string{clusterIP},
			Ports: []k8s.ServicePort{{Port: port, NodePort: nodePort}},
		},
	}
}

func snapshot() k8s.Snapshot {
	agent := deployPod("observer-system", "observer-agent", "10.42.1.30", "master-2")
	agent.Metadata.OwnerReferences = owned("DaemonSet", "observer-agent")
	agent.Metadata.Labels = map[string]string{"app.kubernetes.io/part-of": "k3s-ha-observer"}

	svclb := deployPod("kube-system", "svclb-frontend", "192.168.64.12", "master-2")
	svclb.Spec.HostNetwork = true

	return k8s.Snapshot{
		Ready: true,
		Nodes: []k8s.Node{
			node("master-1", "192.168.64.11", "10.42.0.0/24"),
			node("master-2", "192.168.64.12", "10.42.1.0/24"),
			node("master-3", "192.168.64.13", "10.42.2.0/24"),
		},
		Pods: []k8s.Pod{
			deployPod(ns, "frontend", "10.42.1.26", "master-2"),
			deployPod(ns, "currencyservice", "10.42.0.26", "master-1"),
			deployPod(ns, "cartservice", "10.42.2.33", "master-3"),
			deployPod(ns, "checkoutservice", "10.42.0.49", "master-1"),
			deployPod(ns, "loadgen", "10.42.0.68", "master-1"),
			deployPod("kube-system", "coredns", "10.42.1.5", "master-2"),
			// Two Pods holding one address, as for a moment after it is reused.
			deployPod(ns, "ghost-a", "10.42.2.99", "master-3"),
			deployPod(ns, "ghost-b", "10.42.2.99", "master-3"),
			agent,
			svclb,
		},
		Services: []k8s.Service{
			service(ns, "frontend", "10.43.193.37", 80, 0),
			service(ns, "frontend-external", "10.43.218.152", 80, 30349),
			service(ns, "currencyservice", "10.43.74.79", 7000, 0),
			service(ns, "cartservice", "10.43.59.230", 7070, 0),
			service("default", "kubernetes", "10.43.0.1", 443, 0),
		},
	}
}

// flow builds a conntrack entry: orig src:sport -> dst:dport, reply src ->
// reply dst.
type fl struct {
	id                 uint32
	src, dst, rsrc     string
	sport, dport       uint16
	rdst               string
	state              uint8
	timeout            uint32
	isNew, unans, gone bool
}

func (f fl) wire() wire.Flow {
	rdst := f.rdst
	if rdst == "" {
		rdst = f.src
	}
	rsrc := f.rsrc
	if rsrc == "" {
		rsrc = f.dst
	}
	id := f.id
	if id == 0 {
		id = 1
	}
	sport := f.sport
	if sport == 0 {
		sport = 41000
	}
	state := f.state
	if state == 0 {
		state = tcpEstablished
	}
	return wire.Flow{
		ID:      id,
		OrigSrc: addr(f.src), OrigSport: sport, OrigDst: addr(f.dst), OrigDport: f.dport,
		ReplySrc: addr(rsrc), ReplySport: f.dport, ReplyDst: addr(rdst), ReplyDport: sport,
		State: state, Status: wire.FlowSeenReply, TimeoutS: f.timeout,
		New: f.isNew, Unanswered: f.unans, Gone: f.gone,
	}
}

var t0 = time.Date(2026, 11, 24, 3, 0, 0, 0, time.UTC)

const bootHex = "4f0c2a1b4f0c2a1b4f0c2a1b4f0c2a1b"

func batch(node string, at time.Time, estMax uint32, flows ...fl) FlowBatchFromNode {
	b := wire.FlowBatch{
		SchemaVersion: wire.SchemaVersion, AgentID: node, BootID: bootHex, Seq: 1,
		BootStartedAt: t0, AgentTime: at, EstablishedTimeoutS: estMax,
	}
	for _, f := range flows {
		b.Flows = append(b.Flows, f.wire())
	}
	return FlowBatchFromNode{Batch: b, RecvTime: at}
}
