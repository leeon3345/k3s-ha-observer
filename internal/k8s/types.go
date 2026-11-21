package k8s

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The decoded subset of the Kubernetes API objects. Only the fields of the
// ADR-004 D3 table are here, plus the container port list that ADR-002 D2
// needs to turn a named targetPort into a number (Task Scope 3).
//
// Everything else the API sends is dropped by the decoder: a Pod definition
// may carry plaintext `env` values, and ADR-004 "Security & Permission
// Impact" keeps those out of the Hub entirely rather than reading them and
// then being careful with them. There is deliberately no field of type
// json.RawMessage, any or map[string]any anywhere in these types, so no part
// of a response can be retained verbatim (AC3).

// ObjectMeta is the metadata this build reads from any object.
type ObjectMeta struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	UID       string `json:"uid"`
	// Labels are needed to match a Service selector to its backend Pods:
	// ADR-004 D3 does not read EndpointSlice, so selector plus label is how
	// the backend set is found.
	Labels          map[string]string `json:"labels"`
	OwnerReferences []OwnerReference  `json:"ownerReferences"`
	// DeletionTimestamp set means the object is terminating. ADR-002 D2 keeps
	// a terminating Pod out of a target's Pod list.
	DeletionTimestamp *time.Time `json:"deletionTimestamp"`
}

// OwnerReference is one entry of metadata.ownerReferences. ADR-004 D3 takes
// the workload name from it rather than listing ReplicaSets and Deployments.
type OwnerReference struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Controller *bool  `json:"controller"`
}

// PodList is the GET /api/v1/pods response.
type PodList struct {
	Items []Pod `json:"items"`
}

// Pod is one Pod.
type Pod struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     PodSpec    `json:"spec"`
	Status   PodStatus  `json:"status"`
}

type PodSpec struct {
	NodeName    string      `json:"nodeName"`
	HostNetwork bool        `json:"hostNetwork"`
	Containers  []Container `json:"containers"`
}

// Container is one container of a Pod spec. The readinessProbe decides the
// probe method (ADR-002 D2) and the resources give E1 its limit ratio
// (ADR-003 D4).
type Container struct {
	Name  string          `json:"name"`
	Ports []ContainerPort `json:"ports"`
	// Resources holds requests and limits only. The container's env,
	// envFrom, volumeMounts, command and args are not decoded.
	Resources      ResourceRequirements `json:"resources"`
	ReadinessProbe *Probe               `json:"readinessProbe"`
}

// ContainerPort is one entry of a container's port list. It is read only to
// resolve a Service targetPort that names a port instead of numbering it
// (ADR-002 D2, Task Scope 3); it carries no new information about the
// container itself.
type ContainerPort struct {
	Name          string `json:"name"`
	ContainerPort int    `json:"containerPort"`
	Protocol      string `json:"protocol"`
}

// ResourceRequirements is the quantity map of a container's requests and
// limits, kept as the API's own strings ("200m", "180Mi"). ParseQuantity
// turns one into a number where a number is needed.
type ResourceRequirements struct {
	Limits   map[string]string `json:"limits"`
	Requests map[string]string `json:"requests"`
}

// Probe is a container's readinessProbe. Only the three handlers ADR-002 D2
// names are decoded; an exec probe decodes to a Probe with no handler, which
// ADR-002 D2 treats like "no definition": connect only.
type Probe struct {
	HTTPGet   *HTTPGetAction   `json:"httpGet"`
	TCPSocket *TCPSocketAction `json:"tcpSocket"`
	GRPC      *GRPCAction      `json:"grpc"`
}

type HTTPGetAction struct {
	Path string      `json:"path"`
	Port IntOrString `json:"port"`
	// HTTPHeaders are copied into the target so the Agent's health call is
	// the same request the kubelet makes (ADR-002 D2). The frontend's probe
	// needs its Cookie header (baseline §2.3).
	HTTPHeaders []HTTPHeader `json:"httpHeaders"`
}

type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type TCPSocketAction struct {
	Port IntOrString `json:"port"`
}

// GRPCAction is a gRPC health probe. Only the port is read: wire.Target has
// no field for the gRPC health service name, so adding one would be a wire
// change, which is a separate PR (INDEX "병렬 진행 규칙" 2).
type GRPCAction struct {
	Port int `json:"port"`
}

type PodStatus struct {
	Phase             string            `json:"phase"`
	PodIP             string            `json:"podIP"`
	PodIPs            []PodIP           `json:"podIPs"`
	Conditions        []Condition       `json:"conditions"`
	ContainerStatuses []ContainerStatus `json:"containerStatuses"`
}

type PodIP struct {
	IP string `json:"ip"`
}

// ContainerStatus carries the restartCount E2 uses as a supporting signal and
// the current state. The state's reason and the ready flag are kept; the
// image, container ID and the last state's exit detail are not needed here.
type ContainerStatus struct {
	Name         string         `json:"name"`
	Ready        bool           `json:"ready"`
	RestartCount int            `json:"restartCount"`
	State        ContainerState `json:"state"`
}

// ContainerState is which of the three states the container is in, with the
// reason the API gives for the two that are not Running.
type ContainerState struct {
	Waiting    *ContainerStateReason  `json:"waiting"`
	Running    *ContainerStateRunning `json:"running"`
	Terminated *ContainerStateReason  `json:"terminated"`
}

type ContainerStateReason struct {
	Reason string `json:"reason"`
}

type ContainerStateRunning struct {
	StartedAt *time.Time `json:"startedAt"`
}

// Condition is one status condition of a Pod or a Node. Only the Ready
// condition is used (ADR-004 D3), but the list is decoded as it comes.
type Condition struct {
	Type               string     `json:"type"`
	Status             string     `json:"status"`
	Reason             string     `json:"reason"`
	LastTransitionTime *time.Time `json:"lastTransitionTime"`
}

// ServiceList is the GET /api/v1/services response.
type ServiceList struct {
	Items []Service `json:"items"`
}

type Service struct {
	Metadata ObjectMeta  `json:"metadata"`
	Spec     ServiceSpec `json:"spec"`
}

type ServiceSpec struct {
	Type                  string            `json:"type"`
	ClusterIP             string            `json:"clusterIP"`
	ClusterIPs            []string          `json:"clusterIPs"`
	Selector              map[string]string `json:"selector"`
	Ports                 []ServicePort     `json:"ports"`
	ExternalTrafficPolicy string            `json:"externalTrafficPolicy"`
}

type ServicePort struct {
	Name       string      `json:"name"`
	Protocol   string      `json:"protocol"`
	Port       int         `json:"port"`
	TargetPort IntOrString `json:"targetPort"`
	NodePort   int         `json:"nodePort"`
}

// NodeList is the GET /api/v1/nodes response.
type NodeList struct {
	Items []Node `json:"items"`
}

type Node struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     NodeSpec   `json:"spec"`
	Status   NodeStatus `json:"status"`
}

type NodeSpec struct {
	PodCIDR  string   `json:"podCIDR"`
	PodCIDRs []string `json:"podCIDRs"`
}

type NodeStatus struct {
	Addresses  []NodeAddress `json:"addresses"`
	Conditions []Condition   `json:"conditions"`
}

type NodeAddress struct {
	Type    string `json:"type"`
	Address string `json:"address"`
}

// IntOrString is the Kubernetes IntOrString: a JSON number or a JSON string.
// A targetPort or a probe port may be either, and ADR-002 D2 resolves the
// string form against the Pod's container ports.
type IntOrString struct {
	// IsInt distinguishes the number 0 from an absent value: a targetPort
	// left out means "same as port", which is not the same as targetPort 0.
	IsInt bool
	Int   int
	Str   string
}

// UnmarshalJSON accepts a number, a string or null.
func (p *IntOrString) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "null" {
		*p = IntOrString{}
		return nil
	}
	if len(s) > 0 && s[0] == '"' {
		var str string
		if err := json.Unmarshal(data, &str); err != nil {
			return err
		}
		// The API itself writes a numeric port as a number, but a manifest
		// that quoted one ("8080") still has to resolve to that number.
		if n, err := strconv.Atoi(str); err == nil {
			*p = IntOrString{IsInt: true, Int: n}
			return nil
		}
		*p = IntOrString{Str: str}
		return nil
	}
	var n int
	if err := json.Unmarshal(data, &n); err != nil {
		return fmt.Errorf("port is neither a number nor a string: %v", err)
	}
	*p = IntOrString{IsInt: true, Int: n}
	return nil
}

// MarshalJSON keeps the two forms apart, so a decoded object can be written
// back in tests without changing shape.
func (p IntOrString) MarshalJSON() ([]byte, error) {
	if p.IsInt {
		return json.Marshal(p.Int)
	}
	if p.Str == "" {
		return []byte("null"), nil
	}
	return json.Marshal(p.Str)
}

// Empty reports whether the field was absent. A Service port with an empty
// targetPort serves on its own port number.
func (p IntOrString) Empty() bool { return !p.IsInt && p.Str == "" }
