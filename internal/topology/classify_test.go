package topology

import "testing"

// AC1 (ADR-011 V10): the classification table, with the measured values of
// DR-8 and V12 and the exception cases the ADR lists.
func TestClassify(t *testing.T) {
	ix := newIndex(snapshot(), ns)

	tests := []struct {
		name string
		node string // the node whose table this entry is in
		f    fl
		// want: an Edge, or the reason it is dropped.
		from, to, via string
		observer      bool
		drop          string
	}{
		// --- Pod origin, through a Service (DR-8) ---
		{name: "DR-8: caller node, Pod -> ClusterIP, backend from the reply",
			node: "master-2", f: fl{src: "10.42.1.26", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26"},
			from: "frontend", to: "currencyservice", via: "currencyservice"},
		{name: "DR-8: the receiving node's copy of the same connection is dropped",
			node: "master-1", f: fl{src: "10.42.1.26", dst: "10.42.0.26", dport: 7000},
			drop: dropOtherNode},
		{name: "same node Pod call (V1 shape): orig is the caller's Pod IP",
			node: "master-1", f: fl{src: "10.42.0.49", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26"},
			from: "checkoutservice", to: "currencyservice", via: "currencyservice"},
		{name: "Pod to Pod without a Service",
			node: "master-1", f: fl{src: "10.42.0.49", dst: "10.42.0.26", dport: 7000},
			from: "checkoutservice", to: "currencyservice"},
		{name: "Service with a backend that is not a Pod (API server on a node address)",
			node: "master-1", f: fl{src: "10.42.0.49", dst: "10.43.0.1", dport: 443, rsrc: "192.168.64.11"},
			from: "checkoutservice", to: "default/kubernetes", via: "default/kubernetes"},

		// --- infrastructure (rule 0) ---
		{name: "node address as the source (API server, kubelet, etcd)",
			node: "master-1", f: fl{src: "192.168.64.11", dst: "10.43.0.1", dport: 443}, drop: dropInfra},
		{name: "10.42.N.1 as the source (kubelet probe through cni0)",
			node: "master-1", f: fl{src: "10.42.0.1", dst: "10.42.0.49", dport: 5050}, drop: dropInfra},
		{name: "10.42.N.0 as the source (V12: the backend node's copy of a NodePort entry)",
			node: "master-2", f: fl{src: "10.42.0.0", dst: "10.42.1.26", dport: 8080}, drop: dropInfra},
		{name: "the .1 of a node other than this table's is still infrastructure",
			node: "master-1", f: fl{src: "10.42.2.1", dst: "10.42.0.49", dport: 5050}, drop: dropInfra},
		{name: "host-network Pod as the source: its address is the node's",
			node: "master-2", f: fl{src: "192.168.64.12", dst: "10.43.193.37", dport: 80}, drop: dropInfra},

		// --- observer's own calls ---
		{name: "main Agent Pod's call is an Edge marked as the observer's",
			node: "master-2", f: fl{src: "10.42.1.30", dst: "10.43.193.37", dport: 80, rsrc: "10.42.1.26"},
			from: "observer-system/observer-agent", to: "frontend", via: "frontend", observer: true},

		// --- Pod IP reuse and stale Pods ---
		{name: "an address two Pods report maps to no Pod",
			node: "master-3", f: fl{src: "10.42.2.99", dst: "10.43.59.230", dport: 7070}, drop: dropOtherNode},
		{name: "an address no Pod holds (the Pod is gone)",
			node: "master-3", f: fl{src: "10.42.2.77", dst: "10.43.59.230", dport: 7070}, drop: dropOtherNode},

		// --- external entry (rule 2, V12) ---
		{name: "V12 (b): external client -> this node's NodePort, backend from the reply",
			node: "master-1", f: fl{src: "192.168.64.1", dst: "192.168.64.11", dport: 30349, sport: 49001, rsrc: "10.42.1.26", rdst: "10.42.0.0"},
			from: External, to: "frontend", via: "frontend-external"},
		{name: "a client on the nodes' own subnet to an API server port is not an entry",
			node: "master-1", f: fl{src: "192.168.64.1", dst: "192.168.64.11", dport: 6443}, drop: dropNotService},
		{name: "an external client to another node's address is not this table's entry",
			node: "master-1", f: fl{src: "192.168.64.1", dst: "192.168.64.12", dport: 30349}, drop: dropOutside},

		// --- a Pod calling a NodePort (V12 c) ---
		{name: "V12 (c): own node's NodePort, the backend is translated and shows",
			node: "master-1", f: fl{src: "10.42.0.68", dst: "192.168.64.11", dport: 30349, rsrc: "10.42.1.26", rdst: "10.42.0.1"},
			from: "loadgen", to: "frontend", via: "frontend-external"},
		{name: "V12 (c): another node's NodePort, not translated yet, backend unknown",
			node: "master-1", f: fl{src: "10.42.0.68", dst: "192.168.64.12", dport: 30349, rsrc: "192.168.64.12", rdst: "192.168.64.11"},
			from: "loadgen", to: "frontend-external", via: "frontend-external"},
		{name: "Pod to a node port that is not a NodePort (kubelet)",
			node: "master-1", f: fl{src: "10.42.0.68", dst: "192.168.64.11", dport: 10250}, drop: dropNotService},

		// --- elsewhere ---
		{name: "Pod to the internet",
			node: "master-1", f: fl{src: "10.42.0.68", dst: "93.184.216.34", dport: 443}, drop: dropNotService},
		{name: "a source outside the cluster to somewhere that is not a node",
			node: "master-1", f: fl{src: "172.16.0.5", dst: "93.184.216.34", dport: 443}, drop: dropOutside},
		{name: "a Pod of another Namespace is named with it",
			node: "master-2", f: fl{src: "10.42.1.5", dst: "10.43.193.37", dport: 80, rsrc: "10.42.1.26"},
			from: "kube-system/coredns", to: "frontend", via: "frontend"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, reason, ok := ix.classify(tc.node, tc.f.wire())
			if tc.drop != "" {
				if ok || reason != tc.drop {
					t.Fatalf("classify = %+v ok=%v reason=%q, want a drop for %q", h, ok, reason, tc.drop)
				}
				return
			}
			if !ok {
				t.Fatalf("dropped (%s), want %s -> %s", reason, tc.from, tc.to)
			}
			if h.from != tc.from || h.to != tc.to || h.via != tc.via || h.observer != tc.observer {
				t.Fatalf("classify = %+v, want %s -> %s via %q observer=%v", h, tc.from, tc.to, tc.via, tc.observer)
			}
		})
	}
}

// A cache that changes between two calls classifies the same entry
// differently: the answer follows the cache of the moment (V10 "바뀐 캐시로
// 분류").
func TestClassifyFollowsTheCache(t *testing.T) {
	f := fl{src: "10.42.2.77", dst: "10.43.59.230", dport: 7070, rsrc: "10.42.2.33"}.wire()

	before := newIndex(snapshot(), ns)
	if _, _, ok := before.classify("master-3", f); ok {
		t.Fatal("an address no Pod held was classified")
	}

	snap := snapshot()
	snap.Pods = append(snap.Pods, deployPod(ns, "newcomer", "10.42.2.77", "master-3"))
	after := newIndex(snap, ns)
	h, _, ok := after.classify("master-3", f)
	if !ok || h.from != "newcomer" || h.to != "cartservice" {
		t.Fatalf("after the cache changed: %+v ok=%v", h, ok)
	}

	// A Pod that moved to another node is judged by the node it is on now.
	snap = snapshot()
	for i := range snap.Pods {
		if snap.Pods[i].Metadata.Name[:8] == "frontend" {
			snap.Pods[i].Spec.NodeName = "master-3"
		}
	}
	moved := newIndex(snap, ns)
	if _, reason, ok := moved.classify("master-2", fl{src: "10.42.1.26", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26"}.wire()); ok || reason != dropOtherNode {
		t.Fatalf("the old node's entry for a Pod that is elsewhere now: ok=%v reason=%q", ok, reason)
	}
}

// Workload names: a ReplicaSet-owned Pod is its Deployment's name, a
// DaemonSet's is the DaemonSet's, a Pod with no owner is its own name.
func TestWorkloadNames(t *testing.T) {
	snap := snapshot()
	bare := deployPod(ns, "orphan", "10.42.0.90", "master-1")
	bare.Metadata.OwnerReferences = nil
	bare.Metadata.Name = "orphan-pod"
	snap.Pods = append(snap.Pods, bare)
	ix := newIndex(snap, ns)
	for ip, want := range map[string]string{
		"10.42.1.26": "frontend",
		"10.42.1.30": "observer-system/observer-agent",
		"10.42.0.90": "orphan-pod",
	} {
		if got := ix.pods[addr(ip)].workload; got != want {
			t.Errorf("workload of %s = %q, want %q", ip, got, want)
		}
	}
}
