package targets

import (
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// The cases below are built from structs rather than from the fixture: each
// one is a single rule of ADR-002 D2, and a hand-built object keeps the rule
// and its input next to each other.

const ns = "online-boutique"

func num(n int) k8s.IntOrString     { return k8s.IntOrString{IsInt: true, Int: n} }
func name(s string) k8s.IntOrString { return k8s.IntOrString{Str: s} }

type podOpt func(*k8s.Pod)

func pod(svc, uid, ip string, ports []k8s.ContainerPort, probe *k8s.Probe, opts ...podOpt) k8s.Pod {
	p := k8s.Pod{
		Metadata: k8s.ObjectMeta{
			Name:      svc + "-5d8c7f6b49-" + uid,
			Namespace: ns,
			UID:       uid,
			Labels:    map[string]string{"app": svc, "pod-template-hash": "5d8c7f6b49"},
			OwnerReferences: []k8s.OwnerReference{{
				Kind:       "ReplicaSet",
				Name:       svc + "-5d8c7f6b49",
				Controller: boolPtr(true),
			}},
		},
		Spec: k8s.PodSpec{
			NodeName: "master-1",
			Containers: []k8s.Container{{
				Name:           "server",
				Ports:          ports,
				ReadinessProbe: probe,
			}},
		},
		Status: k8s.PodStatus{
			Phase:      "Running",
			PodIP:      ip,
			PodIPs:     []k8s.PodIP{{IP: ip}},
			Conditions: []k8s.Condition{{Type: "Ready", Status: "True"}},
		},
	}
	for _, o := range opts {
		o(&p)
	}
	return p
}

func notReady(p *k8s.Pod) {
	p.Status.Conditions = []k8s.Condition{{Type: "Ready", Status: "False", Reason: "ContainersNotReady"}}
}

func terminating(p *k8s.Pod) {
	at := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	p.Metadata.DeletionTimestamp = &at
}

func noIP(p *k8s.Pod) {
	p.Status.PodIP = ""
	p.Status.PodIPs = nil
}

func boolPtr(b bool) *bool { return &b }

func service(name, clusterIP, svcType string, selector map[string]string, ports ...k8s.ServicePort) k8s.Service {
	return k8s.Service{
		Metadata: k8s.ObjectMeta{Name: name, Namespace: ns},
		Spec: k8s.ServiceSpec{
			Type:       svcType,
			ClusterIP:  clusterIP,
			ClusterIPs: []string{clusterIP},
			Selector:   selector,
			Ports:      ports,
		},
	}
}

func snapshot(pods []k8s.Pod, services []k8s.Service) k8s.Snapshot {
	return k8s.Snapshot{Pods: pods, Services: services, Ready: true}
}

func only(t *testing.T, snap k8s.Snapshot) wire.Target {
	t.Helper()
	_, list := Build(snap, ns)
	if len(list) != 1 {
		t.Fatalf("built %d targets, want 1: %+v", len(list), list)
	}
	return list[0]
}

// TestNamedTargetPortResolvesToContainerPort is the ADR-002 D2 rule that a
// named targetPort is compared as the container port number it stands for.
// Online Boutique numbers its targetPorts, so this rule has no example in the
// baseline and is checked here instead.
func TestNamedTargetPortResolvesToContainerPort(t *testing.T) {
	ports := []k8s.ContainerPort{{Name: "http", ContainerPort: 8080, Protocol: "TCP"}}
	probe := &k8s.Probe{HTTPGet: &k8s.HTTPGetAction{Path: "/healthz", Port: name("http")}}
	snap := snapshot(
		[]k8s.Pod{pod("api", "aaaa1111", "10.42.0.10", ports, probe)},
		[]k8s.Service{service("api", "10.43.1.1", "ClusterIP", map[string]string{"app": "api"},
			k8s.ServicePort{Name: "http", Port: 80, TargetPort: name("http")})},
	)
	got := only(t, snap)
	if got.Port != 80 {
		t.Errorf("Port = %d, want the Service port 80", got.Port)
	}
	if got.Method != wire.ProbeMethodHTTP || got.HTTPPath != "/healthz" {
		t.Errorf("Method/HTTPPath = %q/%q, want http//healthz", got.Method, got.HTTPPath)
	}
}

// TestMergeAcrossPortSpellings checks that the fold of ADR-002 D2 compares
// resolved targetPorts, not the text in the manifest: one Service names the
// port and the other numbers it, and they are still one target.
func TestMergeAcrossPortSpellings(t *testing.T) {
	ports := []k8s.ContainerPort{{Name: "http", ContainerPort: 8080, Protocol: "TCP"}}
	probe := &k8s.Probe{HTTPGet: &k8s.HTTPGetAction{Path: "/_healthz", Port: num(8080)}}
	snap := snapshot(
		[]k8s.Pod{pod("frontend", "bbbb2222", "10.42.0.11", ports, probe)},
		[]k8s.Service{
			service("frontend-external", "10.43.218.152", "LoadBalancer", map[string]string{"app": "frontend"},
				k8s.ServicePort{Name: "http", Port: 80, TargetPort: name("http"), NodePort: 30349}),
			service("frontend", "10.43.193.37", "ClusterIP", map[string]string{"app": "frontend"},
				k8s.ServicePort{Name: "http", Port: 80, TargetPort: num(8080)}),
		},
	)
	got := only(t, snap)
	if got.Service != "frontend" {
		t.Errorf("representative Service = %q, want the ClusterIP one, frontend", got.Service)
	}
	if got.ClusterIP != "10.43.193.37" {
		t.Errorf("ClusterIP = %q, want the ClusterIP Service's address", got.ClusterIP)
	}
	if len(got.MergedServices) != 1 || got.MergedServices[0] != "frontend-external" {
		t.Errorf("MergedServices = %v, want [frontend-external]", got.MergedServices)
	}
	if !got.Business {
		t.Error("the frontend target is the business call target (ADR-002 D8)")
	}
}

// TestDifferentTargetPortStaysSeparate is the other side of the fold: the
// same selector with a different targetPort is a different Pod port, so it is
// a different target.
func TestDifferentTargetPortStaysSeparate(t *testing.T) {
	ports := []k8s.ContainerPort{
		{Name: "grpc", ContainerPort: 7070, Protocol: "TCP"},
		{Name: "admin", ContainerPort: 9090, Protocol: "TCP"},
	}
	probe := &k8s.Probe{GRPC: &k8s.GRPCAction{Port: 7070}}
	snap := snapshot(
		[]k8s.Pod{pod("cartservice", "cccc3333", "10.42.0.12", ports, probe)},
		[]k8s.Service{
			service("cartservice", "10.43.22.142", "ClusterIP", map[string]string{"app": "cartservice"},
				k8s.ServicePort{Name: "grpc", Port: 7070, TargetPort: num(7070)}),
			service("cartservice-admin", "10.43.22.143", "ClusterIP", map[string]string{"app": "cartservice"},
				k8s.ServicePort{Name: "admin", Port: 9090, TargetPort: num(9090)}),
		},
	)
	_, list := Build(snap, ns)
	if len(list) != 2 {
		t.Fatalf("built %d targets, want 2", len(list))
	}
	// The admin Service has no readinessProbe on its port, so ADR-002 D2's
	// "no definition" case applies and it is a connect-only target.
	for _, got := range list {
		switch got.Service {
		case "cartservice":
			if got.Method != wire.ProbeMethodGRPC || got.Port != 7070 {
				t.Errorf("cartservice: %s:%d, want grpc:7070", got.Method, got.Port)
			}
		case "cartservice-admin":
			if got.Method != wire.ProbeMethodTCP || got.Port != 9090 {
				t.Errorf("cartservice-admin: %s:%d, want tcp:9090", got.Method, got.Port)
			}
		default:
			t.Errorf("unexpected target %s", got.ID)
		}
	}
}

// TestPodListMembership is ADR-002 D2's membership rule: present means not
// terminating and holding an IP, and a Pod that is not Ready stays in, so the
// failure record of a Pod that stopped answering is not lost.
func TestPodListMembership(t *testing.T) {
	ports := []k8s.ContainerPort{{Name: "grpc", ContainerPort: 9555, Protocol: "TCP"}}
	probe := &k8s.Probe{GRPC: &k8s.GRPCAction{Port: 9555}}
	pods := []k8s.Pod{
		pod("adservice", "dddd4444", "10.42.0.20", ports, probe),
		pod("adservice", "eeee5555", "10.42.0.21", ports, probe, notReady),
		pod("adservice", "ffff6666", "10.42.0.22", ports, probe, terminating),
		pod("adservice", "aaab7777", "", ports, probe, noIP),
	}
	snap := snapshot(pods, []k8s.Service{
		service("adservice", "10.43.11.21", "ClusterIP", map[string]string{"app": "adservice"},
			k8s.ServicePort{Name: "grpc", Port: 9555, TargetPort: num(9555)}),
	})
	got := only(t, snap)
	if len(got.Pods) != 2 {
		t.Fatalf("Pods = %+v, want the two present ones", got.Pods)
	}
	// Sorted by UID: dddd4444 then eeee5555.
	if got.Pods[0].UID != "dddd4444" || got.Pods[1].UID != "eeee5555" {
		t.Errorf("Pods = %+v, want dddd4444 and eeee5555 in UID order", got.Pods)
	}
}

// TestNoReadinessProbeIsConnectOnly covers the two "no definition" cases of
// ADR-002 D2: no readinessProbe at all, and an exec probe, which is none of
// the three handlers.
func TestNoReadinessProbeIsConnectOnly(t *testing.T) {
	ports := []k8s.ContainerPort{{Name: "tcp", ContainerPort: 6379, Protocol: "TCP"}}
	for _, tc := range []struct {
		what  string
		probe *k8s.Probe
	}{
		{"no readinessProbe", nil},
		{"exec readinessProbe", &k8s.Probe{}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			snap := snapshot(
				[]k8s.Pod{pod("redis-cart", "bbbc8888", "10.42.1.48", ports, tc.probe)},
				[]k8s.Service{service("redis-cart", "10.43.108.76", "ClusterIP",
					map[string]string{"app": "redis-cart"},
					k8s.ServicePort{Name: "tcp", Port: 6379, TargetPort: num(6379)})},
			)
			got := only(t, snap)
			if got.Method != wire.ProbeMethodTCP {
				t.Errorf("Method = %q, want tcp", got.Method)
			}
			if got.Port != 6379 {
				t.Errorf("Port = %d, want 6379", got.Port)
			}
			if got.HTTPPath != "" || len(got.HTTPHeaders) != 0 {
				t.Errorf("a tcp target carries no HTTP path or headers: %q %v", got.HTTPPath, got.HTTPHeaders)
			}
		})
	}
}

// TestProbePortNotExposedFallsBackToConnect covers the case ADR-002 D2 does
// not name: the readinessProbe watches a port the Service does not expose.
// Probing the exposed port with the probe's method would be a different check
// than the cluster's own, so the target becomes connect-only.
func TestProbePortNotExposedFallsBackToConnect(t *testing.T) {
	ports := []k8s.ContainerPort{
		{Name: "grpc", ContainerPort: 8080, Protocol: "TCP"},
		{Name: "health", ContainerPort: 8081, Protocol: "TCP"},
	}
	probe := &k8s.Probe{GRPC: &k8s.GRPCAction{Port: 8081}}
	snap := snapshot(
		[]k8s.Pod{pod("api", "cccd9999", "10.42.0.30", ports, probe)},
		[]k8s.Service{service("api", "10.43.1.2", "ClusterIP", map[string]string{"app": "api"},
			k8s.ServicePort{Name: "grpc", Port: 5000, TargetPort: num(8080)})},
	)
	got := only(t, snap)
	if got.Method != wire.ProbeMethodTCP || got.Port != 5000 {
		t.Errorf("%s:%d, want tcp:5000", got.Method, got.Port)
	}
}

// TestUnresolvableNamedTargetPortIsDropped covers a Service whose only port
// names a targetPort that no backend Pod declares: there is no address to
// probe, and guessing one would publish a target that can only fail.
func TestUnresolvableNamedTargetPortIsDropped(t *testing.T) {
	ports := []k8s.ContainerPort{{Name: "grpc", ContainerPort: 9555, Protocol: "TCP"}}
	probe := &k8s.Probe{GRPC: &k8s.GRPCAction{Port: 9555}}
	snap := snapshot(
		[]k8s.Pod{pod("adservice", "ddde0000", "10.42.0.31", ports, probe)},
		[]k8s.Service{service("adservice", "10.43.11.21", "ClusterIP",
			map[string]string{"app": "adservice"},
			k8s.ServicePort{Name: "grpc", Port: 9555, TargetPort: name("does-not-exist")})},
	)
	_, list := Build(snap, ns)
	if len(list) != 0 {
		t.Errorf("built %d targets, want none: %+v", len(list), list)
	}
}

// TestServiceWithoutBackendsKeepsItsTarget is the other side of the previous
// case: a numeric targetPort gives an address even with every Pod gone, and
// ADR-002 D2 keeps that target so the outage is recorded rather than the
// target disappearing from the list.
func TestServiceWithoutBackendsKeepsItsTarget(t *testing.T) {
	snap := snapshot(nil, []k8s.Service{
		service("adservice", "10.43.11.21", "ClusterIP", map[string]string{"app": "adservice"},
			k8s.ServicePort{Name: "grpc", Port: 9555, TargetPort: num(9555)}),
	})
	got := only(t, snap)
	if got.Method != wire.ProbeMethodTCP || got.Port != 9555 {
		t.Errorf("%s:%d, want tcp:9555", got.Method, got.Port)
	}
	if len(got.Pods) != 0 {
		t.Errorf("Pods = %+v, want none", got.Pods)
	}
}

// TestUDPPortIsNotProbed checks that a non-TCP Service port is left out: all
// three ADR-002 D1 probes are TCP.
func TestUDPPortIsNotProbed(t *testing.T) {
	snap := snapshot(nil, []k8s.Service{
		service("kube-dns-like", "10.43.0.11", "ClusterIP", map[string]string{"k8s-app": "dns"},
			k8s.ServicePort{Name: "dns", Protocol: "UDP", Port: 53, TargetPort: num(53)}),
	})
	_, list := Build(snap, ns)
	if len(list) != 0 {
		t.Errorf("built %d targets from a UDP-only Service, want none", len(list))
	}
}

// TestEmptyTargetPortMeansServicePort checks the API default: a Service port
// with no targetPort serves on its own number.
func TestEmptyTargetPortMeansServicePort(t *testing.T) {
	ports := []k8s.ContainerPort{{Name: "grpc", ContainerPort: 7000, Protocol: "TCP"}}
	probe := &k8s.Probe{GRPC: &k8s.GRPCAction{Port: 7000}}
	snap := snapshot(
		[]k8s.Pod{pod("currencyservice", "eeef1111", "10.42.2.35", ports, probe)},
		[]k8s.Service{service("currencyservice", "10.43.48.203", "ClusterIP",
			map[string]string{"app": "currencyservice"},
			k8s.ServicePort{Name: "grpc", Port: 7000})},
	)
	got := only(t, snap)
	if got.Method != wire.ProbeMethodGRPC || got.Port != 7000 {
		t.Errorf("%s:%d, want grpc:7000", got.Method, got.Port)
	}
}

// TestSelectorlessAndHeadlessAreLeftOut repeats the ADR-002 D2 eligibility
// rule on hand-built Services, so the reason a fixture row is missing is
// stated once per rule.
func TestSelectorlessAndHeadlessAreLeftOut(t *testing.T) {
	snap := snapshot(nil, []k8s.Service{
		service("no-selector", "10.43.0.50", "ClusterIP", nil,
			k8s.ServicePort{Port: 8080, TargetPort: num(8080)}),
		service("headless", "None", "ClusterIP", map[string]string{"app": "x"},
			k8s.ServicePort{Port: 6379, TargetPort: num(6379)}),
		service("no-cluster-ip", "", "ExternalName", map[string]string{"app": "y"},
			k8s.ServicePort{Port: 80, TargetPort: num(80)}),
	})
	_, list := Build(snap, ns)
	if len(list) != 0 {
		t.Errorf("built %d targets, want none: %+v", len(list), list)
	}
}

// TestWorkloadNameFromReplicaSet is the ADR-004 D3 workload name: the owning
// ReplicaSet's name with the pod-template-hash removed, without listing
// Deployments.
func TestWorkloadNameFromReplicaSet(t *testing.T) {
	ports := []k8s.ContainerPort{{Name: "grpc", ContainerPort: 9555, Protocol: "TCP"}}
	p := pod("adservice", "ffff2222", "10.42.2.33", ports, nil)
	if got := k8s.WorkloadName(p); got != "adservice" {
		t.Errorf("WorkloadName = %q, want adservice", got)
	}

	ds := p
	ds.Metadata.Labels = map[string]string{"app": "svclb-traefik"}
	ds.Metadata.OwnerReferences = []k8s.OwnerReference{{
		Kind: "DaemonSet", Name: "svclb-traefik", Controller: boolPtr(true),
	}}
	if got := k8s.WorkloadName(ds); got != "svclb-traefik" {
		t.Errorf("WorkloadName of a DaemonSet Pod = %q, want svclb-traefik", got)
	}

	orphan := p
	orphan.Metadata.OwnerReferences = nil
	if got := k8s.WorkloadName(orphan); got != orphan.Metadata.Name {
		t.Errorf("WorkloadName of an unowned Pod = %q, want its own name %q", got, orphan.Metadata.Name)
	}
}
