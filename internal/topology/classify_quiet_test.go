package topology

import (
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
)

// TASK-016 Q5: the two rules that keep the cluster's own traffic off the
// default screen. They are tested in their own file so the TASK-014 tables
// stay as they were; the cases at the end are the Online Boutique's own Edges,
// whose classification must not move.

// quietSnapshot is the fixture plus the Hub, with its ingest Service and the
// NodePort the operator's browser uses (30080 -> 8090).
func quietSnapshot() k8s.Snapshot {
	snap := snapshot()
	hub := deployPod("observer-system", "observer-hub", "10.42.2.40", "master-3")
	hub.Metadata.Labels["app.kubernetes.io/part-of"] = "k3s-ha-observer"
	snap.Pods = append(snap.Pods, hub)
	snap.Services = append(snap.Services,
		service("observer-system", "observer-hub", "10.43.0.50", 8080, 0),
		service("observer-system", "observer-hub-query", "10.43.0.51", 8090, 30080),
	)
	return snap
}

func TestClassifyQuietEdges(t *testing.T) {
	ix := newIndex(quietSnapshot(), ns)

	tests := []struct {
		name          string
		node          string
		f             fl
		from, to, via string
		observer      bool
		system        bool
	}{
		// --- rule 1: the destination is the observer's ---
		{name: "rule 1: the operator's browser reaches the Hub's query port through a NodePort",
			node: "master-3", f: fl{src: "192.168.64.1", dst: "192.168.64.13", dport: 30080, rsrc: "10.42.2.40", rdst: "10.42.2.0"},
			from: External, to: "observer-system/observer-hub", via: "observer-system/observer-hub-query", observer: true},
		{name: "rule 1: the same NodePort entry when the backend is not translated yet (Service as target)",
			node: "master-3", f: fl{src: "192.168.64.1", dst: "192.168.64.13", dport: 30080, rsrc: "192.168.64.13"},
			from: External, to: "observer-system/observer-hub-query", via: "observer-system/observer-hub-query", observer: true},
		{name: "rule 1: an application Pod calling the Hub is an observer Edge",
			node: "master-2", f: fl{src: "10.42.1.26", dst: "10.43.0.50", dport: 8080, rsrc: "10.42.2.40"},
			from: "frontend", to: "observer-system/observer-hub", via: "observer-system/observer-hub", observer: true},
		{name: "rule 1: a Pod calling the Hub Pod directly",
			node: "master-2", f: fl{src: "10.42.1.26", dst: "10.42.2.40", dport: 8080},
			from: "frontend", to: "observer-system/observer-hub", observer: true},
		{name: "rule 1 keeps the caller rule: the Agent calling an application is still observer",
			node: "master-2", f: fl{src: "10.42.1.30", dst: "10.43.193.37", dport: 80, rsrc: "10.42.1.26"},
			from: "observer-system/observer-agent", to: "frontend", via: "frontend", observer: true},

		// --- rule 2: the caller is in kube-system, or the destination is the API Service ---
		{name: "rule 2: a kube-system Pod to the Kubernetes API Service",
			node: "master-2", f: fl{src: "10.42.1.5", dst: "10.43.0.1", dport: 443, rsrc: "192.168.64.12"},
			from: "kube-system/coredns", to: "default/kubernetes", via: "default/kubernetes", system: true},
		{name: "rule 2: an application Pod to the Kubernetes API Service",
			node: "master-1", f: fl{src: "10.42.0.49", dst: "10.43.0.1", dport: 443, rsrc: "192.168.64.11"},
			from: "checkoutservice", to: "default/kubernetes", via: "default/kubernetes", system: true},
		{name: "rule 2: a kube-system Pod calling an application is system too (the caller rule)",
			node: "master-2", f: fl{src: "10.42.1.5", dst: "10.43.193.37", dport: 80, rsrc: "10.42.1.26"},
			from: "kube-system/coredns", to: "frontend", via: "frontend", system: true},
		{name: "rule 2 and rule 1 are independent: a kube-system Pod calling the Hub is both",
			node: "master-2", f: fl{src: "10.42.1.5", dst: "10.43.0.50", dport: 8080, rsrc: "10.42.2.40"},
			from: "kube-system/coredns", to: "observer-system/observer-hub", via: "observer-system/observer-hub", observer: true, system: true},

		// --- the Online Boutique's own Edges do not move (Q5 "바뀌면 안 된다") ---
		{name: "unchanged: frontend -> currencyservice through its Service (DR-8)",
			node: "master-2", f: fl{src: "10.42.1.26", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26"},
			from: "frontend", to: "currencyservice", via: "currencyservice"},
		{name: "unchanged: checkoutservice -> currencyservice on one node",
			node: "master-1", f: fl{src: "10.42.0.49", dst: "10.43.74.79", dport: 7000, rsrc: "10.42.0.26"},
			from: "checkoutservice", to: "currencyservice", via: "currencyservice"},
		{name: "unchanged: Pod to Pod without a Service",
			node: "master-1", f: fl{src: "10.42.0.49", dst: "10.42.0.26", dport: 7000},
			from: "checkoutservice", to: "currencyservice"},
		{name: "unchanged: external client -> frontend NodePort (V12 b)",
			node: "master-1", f: fl{src: "192.168.64.1", dst: "192.168.64.11", dport: 30349, sport: 49001, rsrc: "10.42.1.26", rdst: "10.42.0.0"},
			from: External, to: "frontend", via: "frontend-external"},
		{name: "unchanged: Pod -> own node's NodePort (V12 c)",
			node: "master-1", f: fl{src: "10.42.0.68", dst: "192.168.64.11", dport: 30349, rsrc: "10.42.1.26", rdst: "10.42.0.1"},
			from: "loadgen", to: "frontend", via: "frontend-external"},
		{name: "unchanged: Pod -> another node's NodePort, backend unknown",
			node: "master-1", f: fl{src: "10.42.0.68", dst: "192.168.64.12", dport: 30349, rsrc: "192.168.64.12", rdst: "192.168.64.11"},
			from: "loadgen", to: "frontend-external", via: "frontend-external"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, reason, ok := ix.classify(tc.node, tc.f.wire())
			if !ok {
				t.Fatalf("dropped (%s), want %s -> %s", reason, tc.from, tc.to)
			}
			if h.from != tc.from || h.to != tc.to || h.via != tc.via || h.observer != tc.observer || h.system != tc.system {
				t.Fatalf("classify = %+v, want %s -> %s via %q observer=%v system=%v", h, tc.from, tc.to, tc.via, tc.observer, tc.system)
			}
		})
	}
}

// The flags reach the Edge the screen reads, and a second dump keeps them.
func TestQuietFlagsReachTheEdges(t *testing.T) {
	quiet := quietSnapshot()
	at := t0.Add(10 * time.Second)
	flows := []fl{
		{id: 1, src: "10.42.1.5", dst: "10.43.0.1", dport: 443, rsrc: "192.168.64.12", timeout: estMax},
		feCurrency(estMax),
	}
	s := NewState(Options{Namespace: ns})
	for i := 0; i < 2; i++ {
		at = at.Add(10 * time.Second)
		s2, graph := Build(s, []FlowBatchFromNode{batch("master-2", at, estMax, flows...)}, quiet, nil, at)
		s = s2
		kube := findEdge(t, graph, "kube-system/coredns", "default/kubernetes")
		if !kube.System || kube.Observer {
			t.Fatalf("dump %d: kube-system -> kubernetes = %+v", i, kube)
		}
		app := findEdge(t, graph, "frontend", "currencyservice")
		if app.System || app.Observer {
			t.Fatalf("dump %d: frontend -> currencyservice = %+v", i, app)
		}
	}
}
