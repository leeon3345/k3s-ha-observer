// Package k8s reads the Kubernetes API with the standard library on a fixed
// cycle and keeps the result in memory.
//
// ADR-004 D1 chose periodic LIST over client-go and over watch: at this
// cluster's size (about 30 Pods, 15 Services, 3 nodes) every cycle is a full
// resync, so there is no resourceVersion, bookmark or 410 Gone path to
// maintain and a restart or a disconnection recovers along the normal path.
// The cost is that a change is reflected up to one cycle late and an object
// that appears and disappears inside one cycle is never seen.
//
// Only the Hub calls the API (ADR-004 D2), and only `pods`, `services` and
// `nodes`, cluster-wide, with `list` (ADR-004 D3). EndpointSlice, Deployment,
// ReplicaSet, Secret and ConfigMap are not read.
//
// Cache.Run does the listing and Cache.Snapshot hands out the current view.
// The two are split because one LIST may take up to its timeout, and nothing
// that reads the cache may wait for it.
package k8s

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Cycle defaults (ADR-004 D1·D4). StaleAfter is three cycles: past that the
// snapshot is reported as delayed so a stale cache cannot be read as the
// current state of the cluster.
const (
	DefaultInterval   = 5 * time.Second
	DefaultTimeout    = 3 * time.Second
	DefaultStaleCycle = 3
)

// Paths kubelet mounts into the Pod for the ServiceAccount.
const (
	DefaultTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	DefaultCAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
)

// The three resources, in the order they are listed and reported.
const (
	ResourcePods     = "pods"
	ResourceServices = "services"
	ResourceNodes    = "nodes"
)

// resources is the listing order, which is also the order of
// Snapshot.Resources.
var resources = []string{ResourcePods, ResourceServices, ResourceNodes}

// Options configures a Cache. Everything with a default may be left zero.
type Options struct {
	// Host and Port are the API server address. ADR-004 D1 takes them from
	// the KUBERNETES_SERVICE_HOST and KUBERNETES_SERVICE_PORT environment
	// variables rather than resolving a DNS name, so a CoreDNS failure does
	// not stop the Hub from reading the API. HostPortFromEnv reads them.
	// Both are required.
	Host string
	Port string
	// TokenPath is the ServiceAccount token file, re-read on every request
	// because kubelet rotates it (ADR-004 D1). Defaults to DefaultTokenPath.
	TokenPath string
	// CAPath is the CA bundle the API server's serving certificate is
	// verified against: the Pod's own ca.crt. There is deliberately no option
	// to skip verification. Defaults to DefaultCAPath.
	CAPath string
	// Interval is the listing cycle. Defaults to DefaultInterval.
	Interval time.Duration
	// Timeout bounds one LIST. Defaults to DefaultTimeout and must be below
	// Interval, so a slow cycle cannot outlive its own period.
	Timeout time.Duration
	// StaleAfter is the age past which a resource's snapshot is reported as
	// delayed. Defaults to DefaultStaleCycle * Interval.
	StaleAfter time.Duration
	// Now defaults to time.Now.
	Now func() time.Time
	// Logger defaults to a discarding logger.
	Logger *slog.Logger
}

// Cache holds the latest snapshot of each resource and replaces it whole on a
// successful LIST (ADR-004 D4). The three resources are listed separately, so
// they may be up to one cycle out of step with each other.
//
// The cache is never written to storage: a Hub restart rebuilds it from the
// first LIST.
type Cache struct {
	opts Options
	host string
	log  *slog.Logger

	// Run goroutine only.
	client *http.Client
	stale  map[string]bool

	mu       sync.RWMutex
	pods     []Pod
	services []Service
	nodes    []Node
	state    map[string]*resourceState
}

// resourceState is one resource's bookkeeping: when it was last read, and why
// the last attempt failed if it did.
type resourceState struct {
	lastSuccess time.Time
	lastError   string
	objects     int
}

// ResourceStatus is what one resource's listing looks like from outside: the
// age of the data and the last failure. The Hub's diagnostic API reports it
// and the detection engine reads Stale before it judges on API-derived
// signals (ADR-004 D4).
type ResourceStatus struct {
	Resource string
	// LastSuccess is zero when no LIST of this resource has ever succeeded.
	LastSuccess time.Time
	// Age is how long ago that was. It is zero while LastSuccess is zero:
	// Loaded says which case this is.
	Age    time.Duration
	Loaded bool
	// Stale is true once Age passes StaleAfter. This is the "K8s 조회 지연"
	// condition of ADR-004 D4.
	Stale bool
	// LastError is the last failure's message, empty if the last attempt
	// succeeded. It never holds a response body.
	LastError string
	Objects   int
}

// Snapshot is one view of the cluster: the three resource snapshots plus how
// fresh each one is.
//
// Ready is false until the first LIST of all three resources has succeeded.
// ADR-004 D4 keeps mapping and API-derived signals unused until then, and
// deliberately does not tie this to the Hub's readiness: the collection API
// opens first.
type Snapshot struct {
	Pods     []Pod
	Services []Service
	Nodes    []Node

	Ready bool
	// Resources is one entry per resource, in the order pods, services,
	// nodes.
	Resources []ResourceStatus
}

// Stale reports whether any resource's data has passed StaleAfter.
func (s Snapshot) Stale() bool {
	for _, r := range s.Resources {
		if r.Stale {
			return true
		}
	}
	return false
}

// StaleResources names the resources whose data has passed StaleAfter, in
// listing order.
func (s Snapshot) StaleResources() []string {
	var out []string
	for _, r := range s.Resources {
		if r.Stale {
			out = append(out, r.Resource)
		}
	}
	return out
}

// New validates the options and builds a Cache. It reads no file and opens no
// connection: the CA and the token are read when a LIST is made, so a file
// that is not in place yet cannot stop the Hub from starting and receiving
// batches (ADR-004 D4).
func New(opts Options) (*Cache, error) {
	if opts.TokenPath == "" {
		opts.TokenPath = DefaultTokenPath
	}
	if opts.CAPath == "" {
		opts.CAPath = DefaultCAPath
	}
	if opts.Interval == 0 {
		opts.Interval = DefaultInterval
	}
	if opts.Timeout == 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.StaleAfter == 0 {
		opts.StaleAfter = DefaultStaleCycle * opts.Interval
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}

	var problems []string
	if opts.Host == "" {
		problems = append(problems, "Host is required")
	} else if strings.ContainsAny(opts.Host, "/?# \t") {
		problems = append(problems, "Host must be a host, not a URL")
	}
	port, err := strconv.Atoi(opts.Port)
	if opts.Port == "" {
		problems = append(problems, "Port is required")
	} else if err != nil || port < 1 || port > 65535 {
		problems = append(problems, "Port must be a number between 1 and 65535")
	}
	if opts.Interval <= 0 {
		problems = append(problems, "Interval must be positive")
	}
	if opts.Timeout <= 0 {
		problems = append(problems, "Timeout must be positive")
	}
	if opts.Interval > 0 && opts.Timeout > 0 && opts.Timeout >= opts.Interval {
		problems = append(problems, "Timeout must be below Interval")
	}
	if opts.StaleAfter <= 0 {
		problems = append(problems, "StaleAfter must be positive")
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("k8s: %s", strings.Join(problems, "; "))
	}

	c := &Cache{
		opts:  opts,
		host:  net.JoinHostPort(opts.Host, opts.Port),
		log:   opts.Logger.With("component", "k8s"),
		stale: make(map[string]bool, len(resources)),
		state: make(map[string]*resourceState, len(resources)),
	}
	for _, r := range resources {
		c.state[r] = &resourceState{}
	}
	return c, nil
}

// HostPortFromEnv reads the API server address out of the environment
// (ADR-004 D1). The two variables are set in every Pod that has a
// ServiceAccount, so a missing one is a deployment error rather than a
// condition to work around.
func HostPortFromEnv(getenv func(string) string) (host, port string, err error) {
	host = strings.TrimSpace(getenv("KUBERNETES_SERVICE_HOST"))
	port = strings.TrimSpace(getenv("KUBERNETES_SERVICE_PORT"))
	if host == "" || port == "" {
		return "", "", errors.New("KUBERNETES_SERVICE_HOST and KUBERNETES_SERVICE_PORT must be set")
	}
	return host, port, nil
}

// Run lists until ctx is done. It lists once before waiting, so the first
// snapshot is available a request-time after start-up rather than a cycle
// after it.
//
// Run must be called at most once per Cache.
func (c *Cache) Run(ctx context.Context) {
	c.listOnce(ctx)
	ticker := time.NewTicker(c.opts.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.listOnce(ctx)
		}
	}
}

// listOnce performs one cycle: the three resources are listed concurrently,
// each under its own timeout, so one slow or hanging resource does not push
// the cycle past its own period.
//
// A resource that fails keeps its last snapshot and its last success time
// (ADR-004 D4): a failed read is the observer's problem, not the target's,
// and must never be read as "no Pods".
func (c *Cache) listOnce(ctx context.Context) {
	var (
		wg       sync.WaitGroup
		pods     PodList
		services ServiceList
		nodes    NodeList
		errs     [3]error
	)

	// The client is built here rather than inside the three goroutines: they
	// run concurrently and would otherwise race to create it. A CA that
	// cannot be read is every resource's failure for this cycle.
	client, err := c.httpClient()
	if err != nil {
		for i := range errs {
			errs[i] = err
		}
	} else {
		into := []any{&pods, &services, &nodes}
		for i, resource := range resources {
			wg.Add(1)
			go func(i int, resource string) {
				defer wg.Done()
				errs[i] = c.list(ctx, client, resource, into[i])
			}(i, resource)
		}
		wg.Wait()
	}

	if ctx.Err() != nil {
		// Shutting down. The snapshot stays as it was rather than recording
		// the failures the cancellation caused.
		return
	}

	now := c.opts.Now().UTC()
	anyFailed := false
	c.mu.Lock()
	for i, resource := range resources {
		st := c.state[resource]
		if errs[i] != nil {
			anyFailed = true
			st.lastError = errs[i].Error()
			continue
		}
		st.lastError = ""
		st.lastSuccess = now
		switch resource {
		case ResourcePods:
			c.pods = pods.Items
			st.objects = len(pods.Items)
		case ResourceServices:
			c.services = services.Items
			st.objects = len(services.Items)
		case ResourceNodes:
			c.nodes = nodes.Items
			st.objects = len(nodes.Items)
		}
	}
	c.mu.Unlock()

	for i, resource := range resources {
		if errs[i] != nil {
			c.log.Warn("kubernetes list failed", "resource", resource, "error", errs[i].Error())
		}
	}
	if anyFailed && c.client != nil {
		// An API server that stopped answering may still hold an idle
		// keep-alive connection here, and the next cycle would reuse it and
		// wait for its timeout again. Dropping idle connections lets the next
		// cycle redial, which may land on one of the other two API servers
		// (ADR-004 Consequences).
		c.client.CloseIdleConnections()
	}

	c.logStaleTransitions()
}

// logStaleTransitions leaves the ADR-004 D4 observer event when a resource's
// data passes three cycles, and one more when it recovers, rather than a line
// on every cycle.
//
// It is called only from the Run goroutine.
func (c *Cache) logStaleTransitions() {
	snap := c.Snapshot()
	for _, r := range snap.Resources {
		was := c.stale[r.Resource]
		if r.Stale == was {
			continue
		}
		c.stale[r.Resource] = r.Stale
		if r.Stale {
			c.log.Warn("kubernetes list delayed",
				"resource", r.Resource,
				"age", r.Age.String(),
				"stale_after", c.opts.StaleAfter.String(),
				"last_error", r.LastError,
			)
			continue
		}
		c.log.Info("kubernetes list recovered", "resource", r.Resource)
	}
}

// Snapshot returns the current view. The three object slices are the cached
// ones and are never written to again: a successful LIST replaces the slice
// whole rather than editing it, so a caller may hold a snapshot across cycles.
//
// It is safe to call from any goroutine.
func (c *Cache) Snapshot() Snapshot {
	now := c.opts.Now().UTC()
	c.mu.RLock()
	defer c.mu.RUnlock()

	snap := Snapshot{
		Pods:      c.pods,
		Services:  c.services,
		Nodes:     c.nodes,
		Ready:     true,
		Resources: make([]ResourceStatus, 0, len(resources)),
	}
	for _, resource := range resources {
		st := c.state[resource]
		status := ResourceStatus{
			Resource:    resource,
			LastSuccess: st.lastSuccess,
			LastError:   st.lastError,
			Objects:     st.objects,
			Loaded:      !st.lastSuccess.IsZero(),
		}
		if status.Loaded {
			status.Age = now.Sub(st.lastSuccess)
			if status.Age < 0 {
				// The clock stepped backwards. Data cannot be fresher than
				// the moment it was read, so the age is clamped rather than
				// reported as negative.
				status.Age = 0
			}
			status.Stale = status.Age > c.opts.StaleAfter
		} else {
			snap.Ready = false
		}
		snap.Resources = append(snap.Resources, status)
	}
	return snap
}

// newHTTPClient builds the client used for every LIST.
func newHTTPClient(pool *x509.CertPool, timeout time.Duration) *http.Client {
	transport := &http.Transport{
		// No proxy: the API server is inside the cluster, and an environment
		// proxy would send the ServiceAccount token to a third party.
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   timeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig: &tls.Config{
			RootCAs:    pool,
			MinVersion: tls.VersionTLS12,
		},
		TLSHandshakeTimeout: timeout,
		// Three concurrent LISTs per cycle, so three connections are kept.
		MaxIdleConns:        3,
		MaxIdleConnsPerHost: 3,
		// Shorter than the default 90s: an API server that goes away should
		// not leave an idle connection that the next cycle picks up and waits
		// on (ADR-004 Consequences).
		IdleConnTimeout: 30 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		// A redirect is refused rather than followed: following one would
		// send the bearer token to whatever host the response named.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("API server redirect refused")
		},
	}
}
