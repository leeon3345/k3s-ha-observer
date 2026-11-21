package k8s

import "strings"

// The read functions of ADR-004 D4. They all work on a Snapshot rather than
// on the Cache, so a caller reads one consistent view instead of three
// separate locked reads, and may keep that view while the next cycle runs.
//
// Every one of them reports "not found" rather than guessing: an IP that
// matches nothing stays unknown (ADR-004 D4), and a stale snapshot must not
// be turned into a verdict about a target.

// Ready condition values as the API writes them.
const (
	conditionTrue  = "True"
	conditionReady = "Ready"
)

// podTemplateHashLabel is the label a ReplicaSet's name ends with. ADR-004 D3
// takes the workload name from the owning ReplicaSet's name with this suffix
// removed, rather than listing Deployments.
const podTemplateHashLabel = "pod-template-hash"

// PodByUID returns the Pod with this UID. Pods are identified by UID because
// an IP can be reused (ADR-002 D2).
func (s Snapshot) PodByUID(uid string) (Pod, bool) {
	if uid == "" {
		return Pod{}, false
	}
	for i := range s.Pods {
		if s.Pods[i].Metadata.UID == uid {
			return s.Pods[i], true
		}
	}
	return Pod{}, false
}

// PodByIP returns the Pod holding this IP.
//
// A Pod on the host network carries the node's own IP, which several Pods
// share; those are skipped, so a host-network Pod's address is classified as
// infrastructure by node address rather than attributed to one Pod.
//
// When more than one Pod reports the same IP, which happens for a moment
// after an IP is reused, no Pod is returned: ADR-004 D4 leaves an ambiguous
// mapping unknown rather than picking one.
func (s Snapshot) PodByIP(ip string) (Pod, bool) {
	if ip == "" {
		return Pod{}, false
	}
	var found *Pod
	for i := range s.Pods {
		p := &s.Pods[i]
		if p.Spec.HostNetwork {
			continue
		}
		if !podHasIP(p, ip) {
			continue
		}
		if found != nil {
			return Pod{}, false
		}
		found = p
	}
	if found == nil {
		return Pod{}, false
	}
	return *found, true
}

func podHasIP(p *Pod, ip string) bool {
	if p.Status.PodIP == ip {
		return true
	}
	for _, extra := range p.Status.PodIPs {
		if extra.IP == ip {
			return true
		}
	}
	return false
}

// ServiceByClusterIP returns the Service with this ClusterIP.
func (s Snapshot) ServiceByClusterIP(ip string) (Service, bool) {
	if ip == "" || ip == clusterIPNone {
		return Service{}, false
	}
	for i := range s.Services {
		svc := &s.Services[i]
		if svc.Spec.ClusterIP == ip {
			return *svc, true
		}
		for _, extra := range svc.Spec.ClusterIPs {
			if extra == ip {
				return *svc, true
			}
		}
	}
	return Service{}, false
}

// ServiceByNodePort returns the Service and the port entry serving this
// NodePort. A NodePort is unique across the cluster, so one match is the
// most there can be.
func (s Snapshot) ServiceByNodePort(nodePort int) (Service, ServicePort, bool) {
	if nodePort == 0 {
		return Service{}, ServicePort{}, false
	}
	for i := range s.Services {
		svc := &s.Services[i]
		for _, p := range svc.Spec.Ports {
			if p.NodePort == nodePort {
				return *svc, p, true
			}
		}
	}
	return Service{}, ServicePort{}, false
}

// NodeReady reports the node's Ready condition. The second return is false
// when the node is not in the snapshot or has no Ready condition, which is
// not the same as being not ready: ADR-005 keeps "unknown" apart from "not
// ready" when it judges a node.
func (s Snapshot) NodeReady(name string) (ready bool, known bool) {
	for i := range s.Nodes {
		if s.Nodes[i].Metadata.Name != name {
			continue
		}
		for _, c := range s.Nodes[i].Status.Conditions {
			if c.Type == conditionReady {
				return c.Status == conditionTrue, true
			}
		}
		return false, false
	}
	return false, false
}

// Ready reports a Pod's Ready condition, with the same "unknown" case as
// Snapshot.NodeReady.
func (p Pod) Ready() (ready bool, known bool) {
	for _, c := range p.Status.Conditions {
		if c.Type == conditionReady {
			return c.Status == conditionTrue, true
		}
	}
	return false, false
}

// ContainerLimit returns one container's limit for a resource ("cpu",
// "memory") as the API's own string, for example "300m" or "180Mi". It is
// what ADR-003 D4 computes E1's limit ratio against; the second return is
// false when the container sets no limit for that resource, which must not
// read as a limit of zero.
func (p Pod) ContainerLimit(container, resource string) (string, bool) {
	for _, c := range p.Spec.Containers {
		if c.Name != container {
			continue
		}
		v, ok := c.Resources.Limits[resource]
		if !ok || v == "" {
			return "", false
		}
		return v, true
	}
	return "", false
}

// ContainerRequest is ContainerLimit for requests.
func (p Pod) ContainerRequest(container, resource string) (string, bool) {
	for _, c := range p.Spec.Containers {
		if c.Name != container {
			continue
		}
		v, ok := c.Resources.Requests[resource]
		if !ok || v == "" {
			return "", false
		}
		return v, true
	}
	return "", false
}

// WorkloadName returns the name of the workload a Pod belongs to.
//
// ADR-004 D3 does not list Deployments or ReplicaSets: a ReplicaSet-owned
// Pod's workload name is its owner's name with the pod-template-hash suffix
// removed, and a DaemonSet- or StatefulSet-owned Pod uses its owner's name as
// it stands. A Pod with no controller owner is its own workload.
func WorkloadName(p Pod) string {
	owner, ok := controllerOwner(p)
	if !ok {
		return p.Metadata.Name
	}
	if owner.Kind != "ReplicaSet" {
		return owner.Name
	}
	hash := p.Metadata.Labels[podTemplateHashLabel]
	if hash != "" {
		if trimmed, ok := strings.CutSuffix(owner.Name, "-"+hash); ok {
			return trimmed
		}
	}
	// No pod-template-hash label, or a ReplicaSet whose name does not end
	// with it: the owner's name is reported as it stands rather than cut at a
	// guessed separator.
	return owner.Name
}

// controllerOwner returns the owner reference marked controller, or the only
// owner reference when none is marked.
func controllerOwner(p Pod) (OwnerReference, bool) {
	for _, o := range p.Metadata.OwnerReferences {
		if o.Controller != nil && *o.Controller {
			return o, true
		}
	}
	if len(p.Metadata.OwnerReferences) == 1 {
		return p.Metadata.OwnerReferences[0], true
	}
	return OwnerReference{}, false
}

// clusterIPNone is the ClusterIP of a headless Service, which has no address
// to probe.
const clusterIPNone = "None"

// Terminating reports whether the Pod is being deleted.
func (p Pod) Terminating() bool { return p.Metadata.DeletionTimestamp != nil }

// Present reports whether the Pod is one ADR-002 D2 puts in a target's Pod
// list: not terminating and holding an IP. Readiness is deliberately not part
// of it — dropping a not-ready Pod would erase the failure record of a Pod
// that stopped answering.
func (p Pod) Present() bool {
	return !p.Terminating() && p.Status.PodIP != ""
}

// MatchesSelector reports whether the Pod's labels satisfy a Service
// selector. An empty selector matches nothing: ADR-004 D3 leaves a Service
// without a selector at "backend unknown" rather than treating it as matching
// every Pod.
func (p Pod) MatchesSelector(selector map[string]string) bool {
	if len(selector) == 0 {
		return false
	}
	for k, v := range selector {
		if p.Metadata.Labels[k] != v {
			return false
		}
	}
	return true
}

// ContainerPortNumber resolves a port name against the Pod's container ports.
// A Service targetPort and a readinessProbe port may both name a port instead
// of numbering it (ADR-002 D2).
func (p Pod) ContainerPortNumber(name string) (int, bool) {
	if name == "" {
		return 0, false
	}
	// A quoted number in a manifest is already resolved by IntOrString, but a
	// name that is a number cannot be a port name, so this stays a lookup.
	for _, c := range p.Spec.Containers {
		for _, port := range c.Ports {
			if port.Name == name {
				return port.ContainerPort, true
			}
		}
	}
	return 0, false
}

// ResolvePort turns an IntOrString port into a number against this Pod.
// fallback is used when the field was absent, which for a Service port means
// "same as port".
func (p Pod) ResolvePort(port IntOrString, fallback int) (int, bool) {
	if port.Empty() {
		return fallback, fallback > 0
	}
	if port.IsInt {
		return port.Int, port.Int > 0
	}
	return p.ContainerPortNumber(port.Str)
}

// NodeAddresses returns a node's addresses of one type, for example
// "InternalIP". ADR-011 D2 classifies an address as infrastructure by these.
func (n Node) NodeAddresses(addressType string) []string {
	var out []string
	for _, a := range n.Status.Addresses {
		if a.Type == addressType {
			out = append(out, a.Address)
		}
	}
	return out
}

// RestartCount returns one container's cumulative restart count, the E2
// supporting signal of ADR-004 D3. The count is cumulative, so a restart
// inside one cycle is seen late but never missed.
func (p Pod) RestartCount(container string) (int, bool) {
	for _, cs := range p.Status.ContainerStatuses {
		if cs.Name == container {
			return cs.RestartCount, true
		}
	}
	return 0, false
}
