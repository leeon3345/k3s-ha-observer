package metrics

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// kubeletStub is an https server standing in for the node's kubelet. The
// collector reaches it over real TLS with real certificate verification: there
// is no option to skip verification and the tests do not add one
// (ADR-003 D2).
type kubeletStub struct {
	server *httptest.Server
	// handler is held atomically so a test can swap it between rounds while
	// the server is up.
	handler atomic.Pointer[http.HandlerFunc]
	// lastToken is the bearer token of the most recent request.
	lastToken atomic.Pointer[string]
	requests  atomic.Int64
}

// newKubeletStub starts a TLS server serving handler at SummaryPath.
func newKubeletStub(t *testing.T, handler func(http.ResponseWriter, *http.Request)) *kubeletStub {
	t.Helper()

	stub := &kubeletStub{}
	stub.setHandler(handler)
	mux := http.NewServeMux()
	mux.HandleFunc(SummaryPath, func(w http.ResponseWriter, r *http.Request) {
		stub.requests.Add(1)
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		stub.lastToken.Store(&token)
		(*stub.handler.Load())(w, r)
	})
	stub.server = httptest.NewTLSServer(mux)
	t.Cleanup(stub.server.Close)
	return stub
}

// setHandler replaces what the stub answers with from now on.
func (s *kubeletStub) setHandler(h func(http.ResponseWriter, *http.Request)) {
	hf := http.HandlerFunc(h)
	s.handler.Store(&hf)
}

// hostPort splits the stub's address so it can be given to Options the way the
// manifest gives status.hostIP and the kubelet port (ADR-003 D1).
func (s *kubeletStub) hostPort(t *testing.T) (string, int) {
	t.Helper()
	u, err := url.Parse(s.server.URL)
	if err != nil {
		t.Fatalf("parse stub URL: %v", err)
	}
	host, portText, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("split stub host: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("stub port: %v", err)
	}
	return host, port
}

// caFile writes the stub's own certificate as a one-certificate CA bundle,
// which is what the Pod's ca.crt is to the real kubelet (ADR-003 D2, V3).
func (s *kubeletStub) caFile(t *testing.T) string {
	t.Helper()
	return writeCertPEM(t, s.server.Certificate().Raw)
}

func writeCertPEM(t *testing.T, der []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.crt")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if data == nil {
		t.Fatal("encode certificate to PEM")
	}
	writeFile(t, path, data)
	return path
}

// unrelatedCAFile writes a CA bundle holding a certificate that signed
// nothing, to stand for a ca.crt that does not match the kubelet's serving
// certificate.
func unrelatedCAFile(t *testing.T) string {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "unrelated-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	return writeCertPEM(t, der)
}

// tokenFile writes a token file and returns its path.
func tokenFile(t *testing.T, token string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	writeFile(t, path, []byte(token))
	return path
}

// collectorFor builds a collector pointed at the stub, with overrides applied.
func collectorFor(t *testing.T, stub *kubeletStub, opts Options) *Collector {
	t.Helper()

	host, port := stub.hostPort(t)
	opts.KubeletHost = host
	opts.KubeletPort = port
	if opts.CAPath == "" {
		opts.CAPath = stub.caFile(t)
	}
	if opts.TokenPath == "" {
		opts.TokenPath = tokenFile(t, "test-token")
	}
	if opts.Interval == 0 {
		opts.Interval = time.Second
	}
	if opts.Timeout == 0 {
		opts.Timeout = 500 * time.Millisecond
	}
	c, err := New(opts)
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	return c
}

func serveFixture(t *testing.T, path string) func(http.ResponseWriter, *http.Request) {
	t.Helper()
	data := readFixture(t, path)
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}
}

// TestFetchSummaryOK checks the whole request path against a TLS server whose
// certificate is verified from a CA file: the URL, the bearer token, and the
// decode of the fields ADR-003 D1 reads.
func TestFetchSummaryOK(t *testing.T) {
	t.Parallel()

	var gotPath, gotAccept string
	stub := newKubeletStub(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAccept = r.Header.Get("Accept")
		serveFixture(t, "summary-t1.json")(w, r)
	})
	c := collectorFor(t, stub, Options{TokenPath: tokenFile(t, "the-token\n")})

	sum, collErr := c.fetchSummary(context.Background())
	if collErr != nil {
		t.Fatalf("fetchSummary() error: %+v", collErr)
	}
	if gotPath != SummaryPath {
		t.Errorf("path = %q, want %q", gotPath, SummaryPath)
	}
	if gotAccept != "application/json" {
		t.Errorf("Accept = %q, want application/json", gotAccept)
	}
	// The trailing newline of the file is not part of the token.
	if got := *stub.lastToken.Load(); got != "the-token" {
		t.Errorf("token = %q, want %q", got, "the-token")
	}
	if sum.Node.NodeName != "master-2" {
		t.Errorf("node name = %q, want master-2", sum.Node.NodeName)
	}
	if len(sum.Pods) != 2 {
		t.Fatalf("decoded %d pods, want 2", len(sum.Pods))
	}
	if sum.Node.CPU == nil || sum.Node.CPU.UsageCoreNanoSeconds == nil {
		t.Fatal("node cpu was not decoded")
	}
	if got, want := *sum.Node.CPU.UsageCoreNanoSeconds, uint64(1000000000000); got != want {
		t.Errorf("node usageCoreNanoSeconds = %d, want %d", got, want)
	}
	if psi, ok := sum.Node.CPU.psiSomeAvg10(); !ok || psi != 0.73 {
		t.Errorf("node psi some.avg10 = %v (present %v), want 0.73", psi, ok)
	}
	if sum.Node.Network == nil || len(sum.Node.Network.Interfaces) != 3 {
		t.Fatalf("node network interfaces = %+v, want three", sum.Node.Network)
	}
	if _, ok := findInterface(sum.Node.Network.Interfaces, testIface); !ok {
		t.Errorf("interface %q is missing from %+v", testIface, sum.Node.Network.Interfaces)
	}
	if sum.Node.FS == nil || sum.Node.FS.CapacityBytes == nil {
		t.Fatal("node fs was not decoded")
	}
}

// TestFetchSummaryErrors is AC3: each failure the Agent can meet is sorted
// into its own wire metrics_error kind (ADR-003 D5).
func TestFetchSummaryErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		handler  func(http.ResponseWriter, *http.Request)
		options  func(t *testing.T, stub *kubeletStub) Options
		wantKind string
	}{
		{
			name: "401 from kubelet",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
			},
			wantKind: wire.MetricsErrorKubeletUnauthorized,
		},
		{
			name: "403 without nodes/stats",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusForbidden)
			},
			wantKind: wire.MetricsErrorKubeletForbidden,
		},
		{
			name: "500 from kubelet",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantKind: wire.MetricsErrorKubeletOther,
		},
		{
			name: "404 on the summary path",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNotFound)
			},
			wantKind: wire.MetricsErrorKubeletOther,
		},
		{
			name: "body is not a summary",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("<html>not json</html>"))
			},
			wantKind: wire.MetricsErrorKubeletOther,
		},
		{
			name: "certificate does not verify against the CA file",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			},
			options: func(t *testing.T, _ *kubeletStub) Options {
				return Options{CAPath: unrelatedCAFile(t)}
			},
			wantKind: wire.MetricsErrorKubeletTLS,
		},
		{
			name: "CA file cannot be read",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			},
			options: func(t *testing.T, _ *kubeletStub) Options {
				return Options{CAPath: filepath.Join(t.TempDir(), "absent.crt")}
			},
			wantKind: wire.MetricsErrorKubeletTLS,
		},
		{
			name: "CA file holds no certificate",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			},
			options: func(t *testing.T, _ *kubeletStub) Options {
				path := filepath.Join(t.TempDir(), "empty.crt")
				writeFile(t, path, []byte("not a certificate\n"))
				return Options{CAPath: path}
			},
			wantKind: wire.MetricsErrorKubeletTLS,
		},
		{
			name: "token file is missing",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			},
			options: func(t *testing.T, _ *kubeletStub) Options {
				return Options{TokenPath: filepath.Join(t.TempDir(), "absent")}
			},
			wantKind: wire.MetricsErrorKubeletOther,
		},
		{
			name: "token file is empty",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			},
			options: func(t *testing.T, _ *kubeletStub) Options {
				return Options{TokenPath: tokenFile(t, "   \n")}
			},
			wantKind: wire.MetricsErrorKubeletOther,
		},
		{
			name: "kubelet redirects elsewhere",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "https://elsewhere.invalid/stats/summary", http.StatusFound)
			},
			wantKind: wire.MetricsErrorKubeletOther,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stub := newKubeletStub(t, tc.handler)
			var opts Options
			if tc.options != nil {
				opts = tc.options(t, stub)
			}
			c := collectorFor(t, stub, opts)

			sum, collErr := c.fetchSummary(context.Background())
			if collErr == nil {
				t.Fatalf("fetchSummary() returned a summary (%+v), want %s", sum, tc.wantKind)
			}
			if collErr.Kind != tc.wantKind {
				t.Errorf("kind = %q, want %q (detail %q)", collErr.Kind, tc.wantKind, collErr.Detail)
			}
			assertValidDetail(t, collErr)
		})
	}
}

// TestFetchSummaryTimeout is the timeout case of AC3. It is on its own because
// the handler must be released at the end of the test.
func TestFetchSummaryTimeout(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	stub := newKubeletStub(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	})
	c := collectorFor(t, stub, Options{
		Interval: time.Second,
		Timeout:  100 * time.Millisecond,
	})

	start := time.Now()
	sum, collErr := c.fetchSummary(context.Background())
	elapsed := time.Since(start)

	if collErr == nil {
		t.Fatalf("fetchSummary() returned a summary (%+v), want a timeout", sum)
	}
	if collErr.Kind != wire.MetricsErrorKubeletTimeout {
		t.Errorf("kind = %q, want %q (detail %q)", collErr.Kind, wire.MetricsErrorKubeletTimeout, collErr.Detail)
	}
	assertValidDetail(t, collErr)
	// The call gave up on its own deadline rather than waiting for the server.
	if elapsed > 2*time.Second {
		t.Errorf("the call took %s, want it to give up after about 100ms", elapsed)
	}
}

// TestFetchSummaryUnreachable covers a kubelet that is not listening, which is
// what the Agent meets when the node's kubelet is down (review-log §6.1).
func TestFetchSummaryUnreachable(t *testing.T) {
	t.Parallel()

	stub := newKubeletStub(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	c := collectorFor(t, stub, Options{})
	stub.server.Close()

	_, collErr := c.fetchSummary(context.Background())
	if collErr == nil {
		t.Fatal("fetchSummary() succeeded against a closed server")
	}
	switch collErr.Kind {
	case wire.MetricsErrorKubeletOther, wire.MetricsErrorKubeletTimeout:
	default:
		t.Errorf("kind = %q, want %q or %q", collErr.Kind,
			wire.MetricsErrorKubeletOther, wire.MetricsErrorKubeletTimeout)
	}
	assertValidDetail(t, collErr)
}

// TestFetchSummaryStoppedContext checks that a cancelled Run context is not
// reported as a kubelet timeout: the node did not fail, the Agent is stopping.
func TestFetchSummaryStoppedContext(t *testing.T) {
	t.Parallel()

	stub := newKubeletStub(t, serveFixture(t, "summary-t1.json"))
	c := collectorFor(t, stub, Options{})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, collErr := c.fetchSummary(ctx)
	if collErr == nil {
		t.Fatal("fetchSummary() succeeded with a cancelled context")
	}
	if collErr.Kind != wire.MetricsErrorKubeletOther {
		t.Errorf("kind = %q, want %q", collErr.Kind, wire.MetricsErrorKubeletOther)
	}
}

// TestTokenIsRereadEachRequest is the rotation half of AC3: kubelet replaces
// the token file and the next request must carry the new value
// (ADR-003 D2).
func TestTokenIsRereadEachRequest(t *testing.T) {
	t.Parallel()

	stub := newKubeletStub(t, serveFixture(t, "summary-t1.json"))
	path := tokenFile(t, "first-token")
	c := collectorFor(t, stub, Options{TokenPath: path})

	if _, collErr := c.fetchSummary(context.Background()); collErr != nil {
		t.Fatalf("first fetchSummary() error: %+v", collErr)
	}
	if got := *stub.lastToken.Load(); got != "first-token" {
		t.Fatalf("first token = %q, want first-token", got)
	}

	writeFile(t, path, []byte("second-token\n"))

	if _, collErr := c.fetchSummary(context.Background()); collErr != nil {
		t.Fatalf("second fetchSummary() error: %+v", collErr)
	}
	if got := *stub.lastToken.Load(); got != "second-token" {
		t.Errorf("second token = %q, want second-token", got)
	}
	if got := stub.requests.Load(); got != 2 {
		t.Errorf("the stub saw %d requests, want 2", got)
	}
}

// TestReadToken covers the token file rules directly. The checks exist so a
// damaged file becomes a reported collection failure rather than an invalid
// HTTP header, and so the token value never reaches an error message.
func TestReadToken(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		want    string
		wantErr bool
	}{
		{name: "plain", content: "abc.def.ghi", want: "abc.def.ghi"},
		{name: "trailing newline", content: "abc.def.ghi\n", want: "abc.def.ghi"},
		{name: "surrounding space", content: "  abc  \n", want: "abc"},
		{name: "empty", content: "", wantErr: true},
		{name: "whitespace only", content: " \n\t", wantErr: true},
		{name: "embedded newline", content: "abc\ndef", wantErr: true},
		{name: "control byte", content: "abc\x00def", wantErr: true},
		{name: "non-ASCII", content: "abcé", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := readToken(tokenFile(t, tc.content))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("readToken() = %q, want an error", got)
				}
				if strings.Contains(err.Error(), strings.TrimSpace(tc.content)) && strings.TrimSpace(tc.content) != "" {
					t.Errorf("readToken() error echoes the token: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("readToken() error: %v", err)
			}
			if got != tc.want {
				t.Errorf("readToken() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReadTokenMissingFile(t *testing.T) {
	t.Parallel()

	if _, err := readToken(filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Fatal("readToken() succeeded on a missing file")
	} else if !strings.Contains(err.Error(), "service account token") {
		t.Errorf("readToken() error = %q, want it to name the token file", err)
	}
}

func TestStatusError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		code int
		want string
	}{
		{code: http.StatusUnauthorized, want: wire.MetricsErrorKubeletUnauthorized},
		{code: http.StatusForbidden, want: wire.MetricsErrorKubeletForbidden},
		{code: http.StatusNotFound, want: wire.MetricsErrorKubeletOther},
		{code: http.StatusInternalServerError, want: wire.MetricsErrorKubeletOther},
		{code: http.StatusServiceUnavailable, want: wire.MetricsErrorKubeletOther},
	}
	for _, tc := range tests {
		t.Run(strconv.Itoa(tc.code), func(t *testing.T) {
			t.Parallel()
			got := statusError(tc.code)
			if got.Kind != tc.want {
				t.Errorf("statusError(%d).Kind = %q, want %q", tc.code, got.Kind, tc.want)
			}
			assertValidDetail(t, got)
		})
	}
}

// TestHTTPClientIsCached checks that the CA file is parsed once rather than on
// every request.
func TestHTTPClientIsCached(t *testing.T) {
	t.Parallel()

	stub := newKubeletStub(t, serveFixture(t, "summary-t1.json"))
	ca := stub.caFile(t)
	c := collectorFor(t, stub, Options{CAPath: ca})

	first, err := c.httpClient()
	if err != nil {
		t.Fatalf("httpClient() error: %v", err)
	}
	if err := os.Remove(ca); err != nil {
		t.Fatalf("remove CA file: %v", err)
	}
	second, err := c.httpClient()
	if err != nil {
		t.Fatalf("httpClient() after the CA file went away: %v", err)
	}
	if first != second {
		t.Error("httpClient() built a second client")
	}
}
