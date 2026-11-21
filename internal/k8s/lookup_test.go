package k8s

import (
	"testing"
	"time"
)

// The read functions of ADR-004 D4, on the decoded fixture of cache_test.go.

func TestPodByUIDAndIP(t *testing.T) {
	snap := decodedSnapshot(t)

	const frontendUID = "11112222-1f2e-4a3b-8c7d-333344445555"
	p, ok := snap.PodByUID(frontendUID)
	if !ok {
		t.Fatalf("Pod %s not found", frontendUID)
	}
	if p.Metadata.Name != "frontend-6c5b8d7f49-abcde" {
		t.Errorf("found %q", p.Metadata.Name)
	}
	if _, ok := snap.PodByUID("no-such-uid"); ok {
		t.Error("an unknown UID was matched")
	}
	if _, ok := snap.PodByUID(""); ok {
		t.Error("an empty UID was matched")
	}

	byIP, ok := snap.PodByIP("10.42.0.51")
	if !ok || byIP.Metadata.UID != frontendUID {
		t.Errorf("PodByIP(10.42.0.51) = %q/%v, want the frontend Pod", byIP.Metadata.UID, ok)
	}
	// An unmapped IP stays unknown rather than being guessed (ADR-004 D4).
	if _, ok := snap.PodByIP("10.42.9.9"); ok {
		t.Error("an unknown IP was matched")
	}
	// A host-network Pod carries its node's IP, which several Pods share, so
	// it is not attributed to one Pod.
	if p, ok := snap.PodByIP("192.168.64.11"); ok {
		t.Errorf("a host-network IP was attributed to Pod %q", p.Metadata.Name)
	}
}

// TestPodByIPAmbiguous covers the moment after an IP is reused: two Pods
// report the same address, and ADR-004 D4 leaves the mapping unknown rather
// than picking one.
func TestPodByIPAmbiguous(t *testing.T) {
	snap := decodedSnapshot(t)
	twin := snap.Pods[0]
	twin.Metadata.UID = "99998888-1f2e-4a3b-8c7d-777766665555"
	twin.Metadata.Name = "frontend-6c5b8d7f49-zzzzz"
	snap.Pods = append(snap.Pods, twin)

	if p, ok := snap.PodByIP("10.42.0.51"); ok {
		t.Errorf("a reused IP was attributed to Pod %q", p.Metadata.Name)
	}
}

func TestServiceLookups(t *testing.T) {
	snap := decodedSnapshot(t)

	svc, ok := snap.ServiceByClusterIP("10.43.193.37")
	if !ok || svc.Metadata.Name != "frontend" {
		t.Errorf("ServiceByClusterIP = %q/%v, want frontend", svc.Metadata.Name, ok)
	}
	if _, ok := snap.ServiceByClusterIP("10.43.0.99"); ok {
		t.Error("an unknown ClusterIP was matched")
	}
	if _, ok := snap.ServiceByClusterIP("None"); ok {
		t.Error("a headless Service's ClusterIP was matched")
	}

	svc, port, ok := snap.ServiceByNodePort(30349)
	if !ok || svc.Metadata.Name != "frontend-external" || port.Port != 80 {
		t.Errorf("ServiceByNodePort(30349) = %q/%d/%v, want frontend-external/80",
			svc.Metadata.Name, port.Port, ok)
	}
	if _, _, ok := snap.ServiceByNodePort(31500); ok {
		t.Error("an unknown NodePort was matched")
	}
}

func TestNodeAndPodReady(t *testing.T) {
	snap := decodedSnapshot(t)

	ready, known := snap.NodeReady("master-1")
	if !known || !ready {
		t.Errorf("NodeReady(master-1) = %v/%v, want true/true", ready, known)
	}
	// A node that is not in the snapshot is unknown, which ADR-005 keeps
	// apart from not ready.
	if _, known := snap.NodeReady("master-9"); known {
		t.Error("an unknown node was reported as known")
	}

	p, ok := snap.PodByIP("10.42.0.51")
	if !ok {
		t.Fatal("frontend Pod not found")
	}
	if ready, known := p.Ready(); !known || !ready {
		t.Errorf("Pod Ready = %v/%v, want true/true", ready, known)
	}
	p.Status.Conditions = nil
	if _, known := p.Ready(); known {
		t.Error("a Pod with no conditions was reported as known")
	}

	nodes := snap.Nodes
	if len(nodes) != 1 {
		t.Fatalf("%d nodes", len(nodes))
	}
	if got := nodes[0].NodeAddresses("InternalIP"); len(got) != 1 || got[0] != "192.168.64.11" {
		t.Errorf("InternalIP = %v, want [192.168.64.11]", got)
	}
	if got := nodes[0].NodeAddresses("ExternalIP"); len(got) != 0 {
		t.Errorf("ExternalIP = %v, want none", got)
	}
}

func TestContainerLimitsAndRestarts(t *testing.T) {
	snap := decodedSnapshot(t)
	p, ok := snap.PodByIP("10.42.0.51")
	if !ok {
		t.Fatal("frontend Pod not found")
	}

	for _, tc := range []struct {
		resource string
		want     string
	}{{"cpu", "200m"}, {"memory", "128Mi"}} {
		got, ok := p.ContainerLimit("server", tc.resource)
		if !ok || got != tc.want {
			t.Errorf("limit %s = %q/%v, want %q", tc.resource, got, ok, tc.want)
		}
	}
	if got, ok := p.ContainerRequest("server", "memory"); !ok || got != "64Mi" {
		t.Errorf("memory request = %q/%v, want 64Mi", got, ok)
	}
	// A container with no limit for a resource must not read as a limit of
	// zero (ADR-003 D4 divides by it).
	if _, ok := p.ContainerLimit("server", "ephemeral-storage"); ok {
		t.Error("an unset limit was reported as set")
	}
	if _, ok := p.ContainerLimit("sidecar", "cpu"); ok {
		t.Error("an unknown container was matched")
	}

	if got, ok := p.RestartCount("server"); !ok || got != 3 {
		t.Errorf("restartCount = %d/%v, want 3", got, ok)
	}
	if _, ok := p.RestartCount("sidecar"); ok {
		t.Error("an unknown container had a restart count")
	}
}

func TestPresentAndSelector(t *testing.T) {
	snap := decodedSnapshot(t)
	p, ok := snap.PodByIP("10.42.0.51")
	if !ok {
		t.Fatal("frontend Pod not found")
	}

	if !p.Present() {
		t.Error("a running Pod with an IP is not present")
	}
	if p.Terminating() {
		t.Error("a Pod with no deletionTimestamp reads as terminating")
	}

	terminating := p
	at := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	terminating.Metadata.DeletionTimestamp = &at
	if terminating.Present() || !terminating.Terminating() {
		t.Error("a Pod being deleted is still present")
	}

	noIP := p
	noIP.Status.PodIP = ""
	if noIP.Present() {
		t.Error("a Pod with no IP is present")
	}

	if !p.MatchesSelector(map[string]string{"app": "frontend"}) {
		t.Error("the frontend Pod does not match its own Service selector")
	}
	if p.MatchesSelector(map[string]string{"app": "frontend", "tier": "web"}) {
		t.Error("a selector with an extra label matched")
	}
	// An empty selector matches nothing: ADR-004 D3 leaves a Service without
	// a selector at "backend unknown".
	if p.MatchesSelector(nil) {
		t.Error("an empty selector matched a Pod")
	}
}

func TestWorkloadNameEdgeCases(t *testing.T) {
	snap := decodedSnapshot(t)
	p, ok := snap.PodByIP("10.42.0.51")
	if !ok {
		t.Fatal("frontend Pod not found")
	}
	if got := WorkloadName(p); got != "frontend" {
		t.Errorf("WorkloadName = %q, want frontend", got)
	}

	// A ReplicaSet-owned Pod without the pod-template-hash label keeps its
	// owner's name rather than being cut at a guessed separator.
	noHash := p
	noHash.Metadata.Labels = map[string]string{"app": "frontend"}
	if got := WorkloadName(noHash); got != "frontend-6c5b8d7f49" {
		t.Errorf("WorkloadName without the hash label = %q, want the ReplicaSet name", got)
	}

	// The host-network DaemonSet Pod of the fixture.
	ds, ok := snap.PodByUID("66667777-1f2e-4a3b-8c7d-888899990000")
	if !ok {
		t.Fatal("DaemonSet Pod not found")
	}
	if got := WorkloadName(ds); got != "svclb-traefik" {
		t.Errorf("WorkloadName of a DaemonSet Pod = %q, want svclb-traefik", got)
	}
}

func TestResolvePort(t *testing.T) {
	snap := decodedSnapshot(t)
	p, ok := snap.PodByIP("10.42.0.51")
	if !ok {
		t.Fatal("frontend Pod not found")
	}

	if got, ok := p.ResolvePort(IntOrString{Str: "http"}, 0); !ok || got != 8080 {
		t.Errorf("named port = %d/%v, want 8080", got, ok)
	}
	if got, ok := p.ResolvePort(IntOrString{IsInt: true, Int: 9090}, 0); !ok || got != 9090 {
		t.Errorf("numeric port = %d/%v, want 9090", got, ok)
	}
	if got, ok := p.ResolvePort(IntOrString{}, 80); !ok || got != 80 {
		t.Errorf("absent port = %d/%v, want the fallback 80", got, ok)
	}
	if _, ok := p.ResolvePort(IntOrString{Str: "nope"}, 0); ok {
		t.Error("an undeclared port name resolved")
	}
	if _, ok := p.ResolvePort(IntOrString{}, 0); ok {
		t.Error("an absent port with no fallback resolved")
	}
}
