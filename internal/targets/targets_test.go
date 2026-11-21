package targets

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/leeon3345/k3s-ha-observer/internal/k8s"
	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// loadFixture reads the synthetic Online Boutique snapshot of
// testdata/README.md and decodes it with the production types, so the
// decoding of ADR-004 D3 is exercised by this test too.
func loadFixture(t *testing.T) k8s.Snapshot {
	t.Helper()
	var (
		pods     k8s.PodList
		services k8s.ServiceList
		nodes    k8s.NodeList
	)
	decode(t, "pods.json", &pods)
	decode(t, "services.json", &services)
	decode(t, "nodes.json", &nodes)
	return k8s.Snapshot{Pods: pods.Items, Services: services.Items, Nodes: nodes.Items, Ready: true}
}

func decode(t *testing.T, name string, out any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("decode fixture %s: %v", name, err)
	}
}

// want is one row of the baseline §2.3 table, written out by hand: the probe
// method and the Service port the target list has to come out with. AC1
// compares the built list against this.
type want struct {
	id        string
	service   string
	merged    []string
	clusterIP string
	port      int
	method    string
	path      string
	headers   []wire.HTTPHeader
	business  bool
	podIP     string
}

// baseline is cluster-baseline.md §2.3's 11 targets. emailservice's Service
// port is 5000 while its readinessProbe watches container port 8080, and
// frontend's is 80 while its probe watches 8080: ADR-002 D2 asks for the
// Service port whose targetPort is the probe's port, which is what these two
// rows check.
var baseline = []want{
	{id: "online-boutique/adservice:9555", service: "adservice", clusterIP: "10.43.11.21", port: 9555, method: wire.ProbeMethodGRPC, podIP: "10.42.2.33"},
	{id: "online-boutique/cartservice:7070", service: "cartservice", clusterIP: "10.43.22.142", port: 7070, method: wire.ProbeMethodGRPC, podIP: "10.42.2.34"},
	{id: "online-boutique/checkoutservice:5050", service: "checkoutservice", clusterIP: "10.43.37.88", port: 5050, method: wire.ProbeMethodGRPC, podIP: "10.42.0.49"},
	{id: "online-boutique/currencyservice:7000", service: "currencyservice", clusterIP: "10.43.48.203", port: 7000, method: wire.ProbeMethodGRPC, podIP: "10.42.2.35"},
	{id: "online-boutique/emailservice:5000", service: "emailservice", clusterIP: "10.43.59.17", port: 5000, method: wire.ProbeMethodGRPC, podIP: "10.42.0.50"},
	{
		id: "online-boutique/frontend:80", service: "frontend",
		merged:    []string{"frontend-external"},
		clusterIP: "10.43.193.37", port: 80,
		method:   wire.ProbeMethodHTTP,
		path:     "/_healthz",
		headers:  []wire.HTTPHeader{{Name: "Cookie", Value: "shop_session-id=x-readiness-probe"}},
		business: true,
		podIP:    "10.42.0.51",
	},
	{id: "online-boutique/paymentservice:50051", service: "paymentservice", clusterIP: "10.43.64.112", port: 50051, method: wire.ProbeMethodGRPC, podIP: "10.42.1.47"},
	{id: "online-boutique/productcatalogservice:3550", service: "productcatalogservice", clusterIP: "10.43.75.9", port: 3550, method: wire.ProbeMethodGRPC, podIP: "10.42.2.36"},
	{id: "online-boutique/recommendationservice:8080", service: "recommendationservice", clusterIP: "10.43.86.231", port: 8080, method: wire.ProbeMethodGRPC, podIP: "10.42.0.52"},
	{id: "online-boutique/redis-cart:6379", service: "redis-cart", clusterIP: "10.43.108.76", port: 6379, method: wire.ProbeMethodTCP, podIP: "10.42.1.48"},
	{id: "online-boutique/shippingservice:50051", service: "shippingservice", clusterIP: "10.43.97.54", port: 50051, method: wire.ProbeMethodGRPC, podIP: "10.42.2.37"},
}

// TestBuildBaselineTargets is AC1: the fixture's 12 Services and 11
// Deployments produce the baseline's 11 targets, with the method and port of
// the baseline table, and frontend-external folded into frontend.
func TestBuildBaselineTargets(t *testing.T) {
	snap := loadFixture(t)
	version, list := Build(snap, DefaultNamespace)

	if version == "" {
		t.Fatal("version is empty")
	}
	if !wire.ValidTargetsVersion(version) {
		t.Errorf("version %q is not a valid wire targets_version", version)
	}
	if len(list) != len(baseline) {
		var got []string
		for _, target := range list {
			got = append(got, target.ID)
		}
		t.Fatalf("built %d targets, want %d (baseline §2.3)\n  got: %v", len(list), len(baseline), got)
	}

	for i, w := range baseline {
		got := list[i]
		if got.ID != w.id {
			t.Errorf("target %d: ID = %q, want %q", i, got.ID, w.id)
			continue
		}
		if !wire.ValidTargetID(got.ID) {
			t.Errorf("%s: ID is not a valid wire target_id", got.ID)
		}
		if got.Namespace != DefaultNamespace {
			t.Errorf("%s: Namespace = %q, want %q", w.id, got.Namespace, DefaultNamespace)
		}
		if got.Service != w.service {
			t.Errorf("%s: Service = %q, want %q", w.id, got.Service, w.service)
		}
		if !reflect.DeepEqual(got.MergedServices, w.merged) {
			t.Errorf("%s: MergedServices = %v, want %v", w.id, got.MergedServices, w.merged)
		}
		if got.ClusterIP != w.clusterIP {
			t.Errorf("%s: ClusterIP = %q, want %q", w.id, got.ClusterIP, w.clusterIP)
		}
		if got.Port != w.port {
			t.Errorf("%s: Port = %d, want %d", w.id, got.Port, w.port)
		}
		if got.Method != w.method {
			t.Errorf("%s: Method = %q, want %q", w.id, got.Method, w.method)
		}
		if got.HTTPPath != w.path {
			t.Errorf("%s: HTTPPath = %q, want %q", w.id, got.HTTPPath, w.path)
		}
		if !reflect.DeepEqual(got.HTTPHeaders, w.headers) {
			t.Errorf("%s: HTTPHeaders = %v, want %v", w.id, got.HTTPHeaders, w.headers)
		}
		if got.Business != w.business {
			t.Errorf("%s: Business = %v, want %v", w.id, got.Business, w.business)
		}
		if len(got.Pods) != 1 {
			t.Errorf("%s: %d Pods, want 1", w.id, len(got.Pods))
			continue
		}
		if got.Pods[0].IP != w.podIP {
			t.Errorf("%s: Pod IP = %q, want %q", w.id, got.Pods[0].IP, w.podIP)
		}
		if !wire.ValidPodUID(got.Pods[0].UID) {
			t.Errorf("%s: Pod UID %q is not a valid UID", w.id, got.Pods[0].UID)
		}
	}

	// The Services ADR-002 D2 leaves out must not appear under any ID.
	for _, target := range list {
		switch target.Service {
		case "frontend-external", "redis-cart-headless", "observer-hub-external", "kubernetes", "kube-dns":
			t.Errorf("%s should not be a target", target.Service)
		}
	}
	t.Logf("version %s, %d targets", version, len(list))
	for _, target := range list {
		t.Logf("  %-44s %-4s %s:%d path=%q merged=%v business=%v pods=%d",
			target.ID, target.Method, target.ClusterIP, target.Port,
			target.HTTPPath, target.MergedServices, target.Business, len(target.Pods))
	}
}

// TestBuildIsDeterministic checks ADR-002 D5's premise: the version changes
// when the list changes, and only then. The API does not promise an order, so
// a reordered LIST must produce the same version.
func TestBuildIsDeterministic(t *testing.T) {
	snap := loadFixture(t)
	v1, list1 := Build(snap, DefaultNamespace)
	v2, list2 := Build(snap, DefaultNamespace)
	if v1 != v2 {
		t.Errorf("two builds of one snapshot gave %q and %q", v1, v2)
	}
	if !reflect.DeepEqual(list1, list2) {
		t.Error("two builds of one snapshot gave different lists")
	}

	reversed := k8s.Snapshot{Ready: true}
	for i := len(snap.Pods) - 1; i >= 0; i-- {
		reversed.Pods = append(reversed.Pods, snap.Pods[i])
	}
	for i := len(snap.Services) - 1; i >= 0; i-- {
		reversed.Services = append(reversed.Services, snap.Services[i])
	}
	v3, list3 := Build(reversed, DefaultNamespace)
	if v3 != v1 {
		t.Errorf("reordered snapshot gave version %q, want %q", v3, v1)
	}
	if !reflect.DeepEqual(list3, list1) {
		t.Error("reordered snapshot gave a different list")
	}

	// A changed ClusterIP has to change the version, or an Agent would keep
	// probing the old address.
	changed := k8s.Snapshot{Ready: true, Pods: snap.Pods}
	changed.Services = append([]k8s.Service(nil), snap.Services...)
	for i := range changed.Services {
		if changed.Services[i].Metadata.Name == "adservice" {
			changed.Services[i].Spec.ClusterIP = "10.43.11.22"
			changed.Services[i].Spec.ClusterIPs = []string{"10.43.11.22"}
		}
	}
	v4, _ := Build(changed, DefaultNamespace)
	if v4 == v1 {
		t.Error("a changed ClusterIP left the version unchanged")
	}
}

// TestBuildEmptyNamespace is TASK-008's rule (2026-11-21, Human): a Namespace
// with no eligible Service gives an empty, non-nil list, which encodes as
// `[]` and means "no targets". `null` is reserved for "your version is
// current".
func TestBuildEmptyNamespace(t *testing.T) {
	snap := loadFixture(t)
	version, list := Build(snap, "nowhere")
	if list == nil {
		t.Fatal("list is nil; TASK-008 needs a non-nil empty slice so the response carries []")
	}
	if len(list) != 0 {
		t.Fatalf("built %d targets in an empty Namespace", len(list))
	}
	if version == "" {
		t.Error("an empty list still needs a version")
	}
	data, err := json.Marshal(list)
	if err != nil {
		t.Fatalf("encode empty list: %v", err)
	}
	if string(data) != "[]" {
		t.Errorf("empty list encodes as %s, want []", data)
	}
}

// TestBuildDefaultNamespace checks that an empty namespace argument falls back
// to the observed Namespace rather than matching every Namespace.
func TestBuildDefaultNamespace(t *testing.T) {
	snap := loadFixture(t)
	wantVersion, wantList := Build(snap, DefaultNamespace)
	version, list := Build(snap, "")
	if version != wantVersion || len(list) != len(wantList) {
		t.Errorf("Build with no namespace gave %q/%d, want %q/%d",
			version, len(list), wantVersion, len(wantList))
	}
}
