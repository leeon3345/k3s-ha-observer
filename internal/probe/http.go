package probe

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// maxResponseBytes bounds how much of a response body is read. The response
// time is the time to read the body to the end (ADR-002 D1 "응답 완료 시간"),
// so the body has to be read; this is the garbage-value defence on a target
// that answers with an endless one. The frontend home page is far below it.
const maxResponseBytes = 1 << 20

// httpHealth calls the target's readinessProbe path on the connection already
// opened for it and reports the response time and the HTTP status
// (ADR-002 D1). The path and the headers are the readinessProbe's own, so the
// Agent calls exactly what kubelet already calls and the target is not
// modified to be observed (Playbook §2).
func (p *Prober) httpHealth(ctx context.Context, t wire.Target, conn net.Conn) health {
	path := t.HTTPPath
	if path == "" {
		path = "/"
	}
	req, err := p.newRequest(ctx, t, path)
	if err != nil {
		return health{outcome: wire.ProbeOutcomeError, err: err}
	}
	for _, h := range t.HTTPHeaders {
		// The list comes from the Hub, which built it from the Kubernetes
		// API, so a control character in it is not expected; it is dropped
		// rather than sent, because it would split the request.
		if !headerSafe(h.Name) || !headerSafe(h.Value) {
			p.log.Warn("dropped a readinessProbe header that is not printable ASCII",
				"target", t.ID, "header", strconv.Quote(h.Name))
			continue
		}
		// Host is not a header on the request struct: net/http takes it from
		// Request.Host, and a kubelet httpGet probe may set it.
		if http.CanonicalHeaderKey(h.Name) == "Host" {
			req.Host = h.Value
			continue
		}
		req.Header.Add(h.Name, h.Value)
	}
	return p.do(req, conn, false)
}

// businessCall is the read-only business call: GET / on the frontend with the
// fixed session cookie (ADR-002 D1·D8). It opens its own connection, because
// it runs on its own goroutine and must not touch the lap's.
//
// The target's readinessProbe headers are deliberately not sent: this is a
// user-shaped call to the home screen, not the readiness endpoint, and the
// cookie it carries is the one fixed session of Options.SessionCookie.
func (p *Prober) businessCall(ctx context.Context, t wire.Target) health {
	ctx, cancel := context.WithTimeout(ctx, p.opts.BusinessTimeout)
	defer cancel()

	conn, _, err := dialTCP(ctx, targetAddr(t))
	if err != nil {
		// The connect time of the business call is not reported: the batch
		// field for a connect time belongs to the connect kind, and the lap
		// already measures that on this same target (wire ProbeResult).
		return health{outcome: classifyResponse(err), err: err}
	}
	defer conn.Close()

	req, err := p.newRequest(ctx, t, BusinessPath)
	if err != nil {
		return health{outcome: wire.ProbeOutcomeError, err: err}
	}
	req.Header.Set("Cookie", p.opts.SessionCookie)
	return p.do(req, conn, false)
}

// newRequest builds a GET for the target's address. The URL is built from the
// validated parts rather than by joining strings, and the host is the
// ClusterIP, so nothing here resolves a name (ADR-002 D2).
func (p *Prober) newRequest(ctx context.Context, t wire.Target, path string) (*http.Request, error) {
	u := &url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort(t.ClusterIP, strconv.Itoa(t.Port)),
		Path:   path,
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	// The target's logs name the caller, which is the Observer and not a
	// user. The business call's load was measured under this identity
	// (ADR-002 V2).
	req.Header.Set("User-Agent", userAgent)
	return req, nil
}

// userAgent names the Observer in the target's own access log, so a probe
// call is not mistaken for user traffic there (ADR-011 D6 "합성" 표기).
const userAgent = "k3s-ha-observer-probe/1"

// do sends req over conn and measures the time to a complete response: the
// headers and the body read to the end. A 2xx is an ok; any other status is
// reported as that status, which is what ADR-006 D2 reads as a health
// failure.
//
// h2c selects unencrypted HTTP/2 for a gRPC call. The transport is built per
// call because it owns one connection and must not keep it.
func (p *Prober) do(req *http.Request, conn net.Conn, h2c bool) health {
	single := &singleConn{conn: conn}
	tr := &http.Transport{
		DialContext:       single.dial,
		DisableKeepAlives: true,
		// Nothing here may reach a proxy or read the environment for one:
		// the connection is already open to the target address.
		Proxy: nil,
	}
	if h2c {
		// Unencrypted HTTP/2 with net/http alone, no gRPC library
		// (ADR-002 D1, Task Q1). HTTP/1 is left out so the transport cannot
		// fall back to it on the one connection it is given.
		protocols := new(http.Protocols)
		protocols.SetUnencryptedHTTP2(true)
		tr.Protocols = protocols
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport: tr,
		// A redirect would need a second connection, which this transport
		// cannot give. The status is what is reported instead.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return health{responseMS: millis(time.Since(start)), outcome: classifyResponse(err), err: err}
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	elapsed := millis(time.Since(start))
	if readErr != nil {
		return health{
			responseMS: elapsed,
			outcome:    classifyResponse(readErr),
			httpStatus: resp.StatusCode,
			err:        readErr,
		}
	}

	if h2c {
		return grpcHealthResult(resp, body, elapsed)
	}
	out := health{responseMS: elapsed, outcome: wire.ProbeOutcomeOK, httpStatus: resp.StatusCode}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		out.outcome = wire.ProbeOutcomeHTTPStatus
	}
	return out
}
