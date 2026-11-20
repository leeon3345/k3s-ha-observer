package metrics

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Kubelet read-only Summary API. ADR-003 D1 has each Agent call its own node's
// kubelet only, at the address the downward API puts in the environment
// (status.hostIP, TASK-011).
const (
	// DefaultKubeletPort is the kubelet's authenticated read-only port.
	DefaultKubeletPort = 10250
	// SummaryPath needs `nodes/stats` `get`, which is a different permission
	// from the `nodes/metrics` metrics-server holds: with the metrics-server
	// token this path answered 403 on all three nodes (ADR-003 Context).
	SummaryPath = "/stats/summary"
)

// Paths kubelet mounts into the Pod for the ServiceAccount. The token is read
// again on every request because kubelet rotates the file and nobody manages
// it by hand (ADR-003 D2).
const (
	DefaultTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	DefaultCAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
)

// maxSummaryBytes bounds the response body that is decoded. The Summary of a
// node running nine Pods is tens of kilobytes (review-log §6.2); this only
// keeps a wrong address from feeding an unbounded body into the decoder.
const maxSummaryBytes = 8 << 20

// maxTokenBytes bounds the token file read. A projected ServiceAccount token
// is about one kilobyte.
const maxTokenBytes = 1 << 16

// summary is the part of the kubelet Summary response this Agent decodes.
// Only the fields ADR-003 D1 names are here, so a kubelet version that adds
// or renames anything else changes nothing (Task Scope 1).
//
// The shape follows the structure measured on this cluster on 2026-11-17
// (review-log §6.2): `node` carries `cpu`, `memory`, `network`, `fs` and
// `runtime`, `node.network` has no totals of its own and only an `interfaces`
// list, and each statistics block carries its own measurement time.
type summary struct {
	Node summaryNode  `json:"node"`
	Pods []summaryPod `json:"pods"`
}

type summaryNode struct {
	NodeName string        `json:"nodeName"`
	CPU      *cpuStats     `json:"cpu"`
	Network  *networkStats `json:"network"`
	FS       *fsStats      `json:"fs"`
}

type summaryPod struct {
	PodRef     podRef             `json:"podRef"`
	CPU        *cpuStats          `json:"cpu"`
	Network    *networkStats      `json:"network"`
	Containers []summaryContainer `json:"containers"`
}

type podRef struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	UID       string `json:"uid"`
}

type summaryContainer struct {
	Name   string       `json:"name"`
	CPU    *cpuStats    `json:"cpu"`
	Memory *memoryStats `json:"memory"`
}

// cpuStats holds the cumulative CPU time and the pressure stall average.
// usageNanoCores is deliberately not decoded: ADR-003 D3 has the Agent
// difference usageCoreNanoSeconds itself rather than trust a value kubelet
// computed over an interval of its own choosing.
type cpuStats struct {
	Time                 time.Time `json:"time"`
	UsageCoreNanoSeconds *uint64   `json:"usageCoreNanoSeconds"`
	PSI                  *psiStats `json:"psi"`
}

// psiStats is pressure stall information. Only `some.avg10` is decoded: it is
// the signal review-log DR-13 found and the one TASK-005 Scope 2 asks for.
type psiStats struct {
	Some psiData `json:"some"`
}

type psiData struct {
	Avg10 *float64 `json:"avg10"`
}

// fsStats is a filesystem's use. ADR-003 D1 takes the node's disk use from
// `node.fs`.
type fsStats struct {
	Time          time.Time `json:"time"`
	UsedBytes     *uint64   `json:"usedBytes"`
	CapacityBytes *uint64   `json:"capacityBytes"`
}

type memoryStats struct {
	Time            time.Time `json:"time"`
	WorkingSetBytes *uint64   `json:"workingSetBytes"`
}

// networkStats is used for both a Pod and the node. A Pod's counters are the
// whole network namespace and sit at the top level; the node has no totals,
// only the interface list (review-log DR-9), so which interface counts is a
// setting (Options.Interface).
type networkStats struct {
	Time       time.Time        `json:"time"`
	RxBytes    *uint64          `json:"rxBytes"`
	TxBytes    *uint64          `json:"txBytes"`
	RxErrors   *uint64          `json:"rxErrors"`
	TxErrors   *uint64          `json:"txErrors"`
	Interfaces []interfaceStats `json:"interfaces"`
}

type interfaceStats struct {
	Name     string  `json:"name"`
	RxBytes  *uint64 `json:"rxBytes"`
	TxBytes  *uint64 `json:"txBytes"`
	RxErrors *uint64 `json:"rxErrors"`
	TxErrors *uint64 `json:"txErrors"`
}

// psiSomeAvg10 returns the 10 second `some` pressure average if the kubelet
// reported one.
func (c *cpuStats) psiSomeAvg10() (float64, bool) {
	if c.PSI == nil || c.PSI.Some.Avg10 == nil {
		return 0, false
	}
	return *c.PSI.Some.Avg10, true
}

// findInterface returns the named interface from a node's interface list.
func findInterface(list []interfaceStats, name string) (interfaceStats, bool) {
	for _, in := range list {
		if in.Name == name {
			return in, true
		}
	}
	return interfaceStats{}, false
}

// fetchSummary performs one GET /stats/summary.
//
// Every failure comes back as a wire.MetricsError rather than an error, so the
// caller keeps sending batches and the Hub records an observer error instead
// of reading a missing value as a healthy node (ADR-003 D5).
//
// It is called only from the Run goroutine.
func (c *Collector) fetchSummary(ctx context.Context) (*summary, *wire.MetricsError) {
	client, err := c.httpClient()
	if err != nil {
		// A CA that cannot be loaded is a verification failure, not a
		// transport error: ADR-003 D2 forbids an option to skip verification,
		// so this is as far as the request gets.
		return nil, kubeletError(wire.MetricsErrorKubeletTLS, err.Error())
	}
	token, err := readToken(c.opts.TokenPath)
	if err != nil {
		return nil, kubeletError(wire.MetricsErrorKubeletOther, err.Error())
	}

	reqCtx, cancel := context.WithTimeout(ctx, c.opts.Timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, c.summaryURL, nil)
	if err != nil {
		return nil, kubeletError(wire.MetricsErrorKubeletOther, err.Error())
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, classifyTransportError(ctx, err)
	}
	defer func() {
		// Drain a little so the connection can be reused, then close.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp.StatusCode)
	}

	var out summary
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxSummaryBytes))
	if err := dec.Decode(&out); err != nil {
		// The body is not echoed: it is kubelet output of unknown size and
		// content, and the detail reaches the Hub's /diag (TASK-004 Scope 2).
		return nil, kubeletError(wire.MetricsErrorKubeletOther, "decode summary response")
	}
	return &out, nil
}

// statusError maps a kubelet status code to a collection failure kind. 401 and
// 403 keep their own kinds because they mean the deployment is wrong (a
// missing token, or a ServiceAccount without `nodes/stats`), while a timeout
// may be the node itself (ADR-003 D5).
func statusError(code int) *wire.MetricsError {
	switch code {
	case http.StatusUnauthorized:
		return kubeletError(wire.MetricsErrorKubeletUnauthorized, "kubelet returned 401")
	case http.StatusForbidden:
		return kubeletError(wire.MetricsErrorKubeletForbidden, "kubelet returned 403")
	default:
		return kubeletError(wire.MetricsErrorKubeletOther, fmt.Sprintf("kubelet returned %d", code))
	}
}

// classifyTransportError sorts a failed request into a collection failure
// kind. parent is the Run context: when it is already done the process is
// shutting down, which is not a kubelet timeout.
func classifyTransportError(parent context.Context, err error) *wire.MetricsError {
	if parent.Err() != nil {
		return kubeletError(wire.MetricsErrorKubeletOther, "collection stopped")
	}
	// The per-request deadline and a TCP or TLS handshake timeout are the same
	// observation: the node's kubelet did not answer in time.
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) ||
		(errors.As(err, &netErr) && netErr.Timeout()) {
		return kubeletError(wire.MetricsErrorKubeletTimeout, timeoutDetail(err))
	}
	// Certificate verification failed. ADR-003 D2 sends this to a person
	// rather than to an option that skips verification, so the kind is kept
	// apart from kubelet_other.
	var (
		certErr      *tls.CertificateVerificationError
		unknownAuth  x509.UnknownAuthorityError
		hostnameErr  x509.HostnameError
		invalidCert  x509.CertificateInvalidError
		recordHeader tls.RecordHeaderError
	)
	if errors.As(err, &certErr) || errors.As(err, &unknownAuth) ||
		errors.As(err, &hostnameErr) || errors.As(err, &invalidCert) ||
		errors.As(err, &recordHeader) {
		return kubeletError(wire.MetricsErrorKubeletTLS, err.Error())
	}
	return kubeletError(wire.MetricsErrorKubeletOther, err.Error())
}

// timeoutDetail describes a timeout without the Go error's wording, which
// differs between a dial timeout and a context deadline and would otherwise
// make the detail unstable.
func timeoutDetail(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Sprintf("timeout after %s", urlErr.Op)
	}
	return "timeout"
}

// httpClient returns the client, building it on first use.
//
// It is built lazily rather than in New so that a CA file that is missing at
// start-up does not stop the Agent: ADR-003 D5 keeps the heartbeat running
// when collection cannot be done, and a failure here is reported as a
// collection failure on every round until the file can be read.
//
// It is called only from the Run goroutine.
func (c *Collector) httpClient() (*http.Client, error) {
	if c.client != nil {
		return c.client, nil
	}
	pem, err := os.ReadFile(c.opts.CAPath)
	if err != nil {
		return nil, fmt.Errorf("read kubelet CA: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("kubelet CA file holds no certificate")
	}
	transport := &http.Transport{
		// No proxy: the kubelet is on this node, and an environment proxy
		// would send the ServiceAccount token to a third party.
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   c.opts.Timeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig: &tls.Config{
			RootCAs:    pool,
			MinVersion: tls.VersionTLS12,
		},
		TLSHandshakeTimeout: c.opts.Timeout,
		MaxIdleConns:        2,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     90 * time.Second,
	}
	c.client = &http.Client{
		Transport: transport,
		Timeout:   c.opts.Timeout,
		// A redirect is refused rather than followed: following one would send
		// the bearer token to whatever host the response named.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("kubelet redirect refused")
		},
	}
	return c.client, nil
}

// readToken reads the ServiceAccount token. It is read on every request
// because kubelet replaces the file when the token is rotated (ADR-003 D2).
//
// The token value never appears in an error: these messages reach the Hub's
// /diag and the Agent log.
func readToken(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("read service account token: %v", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxTokenBytes))
	if err != nil {
		return "", fmt.Errorf("read service account token: %v", err)
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", errors.New("service account token file is empty")
	}
	// A token is a JWT: printable ASCII with no spaces. Checking it here keeps
	// a damaged file from becoming an invalid HTTP header, and keeps the value
	// out of the transport's own error message.
	for i := 0; i < len(token); i++ {
		if token[i] <= ' ' || token[i] > '~' {
			return "", errors.New("service account token holds an unexpected byte")
		}
	}
	return token, nil
}

func kubeletError(kind, detail string) *wire.MetricsError {
	return &wire.MetricsError{Kind: kind, Detail: sanitizeDetail(detail)}
}
