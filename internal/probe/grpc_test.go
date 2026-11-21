package probe

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// h2cServer starts an httptest server that speaks unencrypted HTTP/2 only,
// which is what a gRPC service in the cluster speaks. HTTP/1 is left out so
// the test fails rather than silently falling back if the client ever stops
// negotiating HTTP/2.
func h2cServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	srv.Config.Protocols = protocols
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// healthFrame is a HealthCheckResponse with the given serving status, in the
// length prefixed framing gRPC puts on an HTTP/2 body.
func healthFrame(status int) []byte {
	var msg []byte
	if status != 0 {
		// Field 1, varint. proto3 writes nothing for the default, which is
		// why UNKNOWN produces an empty message.
		msg = []byte{0x08, byte(status)}
	}
	frame := make([]byte, 5+len(msg))
	binary.BigEndian.PutUint32(frame[1:5], uint32(len(msg)))
	copy(frame[5:], msg)
	return frame
}

// writeHealth answers a Health/Check with a serving status and grpc-status
// OK, the way a healthy gRPC server does: a message in the body, the call
// status in the trailers.
func writeHealth(t *testing.T, w http.ResponseWriter, status int) {
	t.Helper()
	w.Header().Set("Content-Type", "application/grpc")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(healthFrame(status)); err != nil {
		t.Errorf("write health frame: %v", err)
	}
	w.Header().Set(http.TrailerPrefix+"Grpc-Status", "0")
}

// grpcTarget builds a gRPC target pointing at a test server.
func grpcTarget(t *testing.T, srv *httptest.Server, id string) wire.Target {
	t.Helper()
	return target(t, id, addrOf(t, srv), wire.ProbeMethodGRPC)
}

// probeOne runs one lap over one target and returns the health result.
func probeOne(t *testing.T, p *Prober, tgt wire.Target) wire.ProbeResult {
	t.Helper()
	results := p.Round(context.Background(), []wire.Target{tgt})
	assertValid(t, results)
	idx := byKind(results)
	connect, ok := idx[tgt.ID+"/connect"]
	if !ok {
		t.Fatalf("%s: no connect result", tgt.ID)
	}
	if connect.Outcome != wire.ProbeOutcomeOK {
		t.Fatalf("%s connect: outcome %q, want ok", tgt.ID, connect.Outcome)
	}
	health, ok := idx[tgt.ID+"/health"]
	if !ok {
		t.Fatalf("%s: no health result", tgt.ID)
	}
	return health
}

// TestGRPCHealthServingStatuses is AC3: the serving statuses are told apart
// over cleartext HTTP/2 with the standard library alone, no gRPC library
// (Task Q1, ADR-002 D1).
func TestGRPCHealthServingStatuses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   string
	}{
		{"SERVING", grpcStatusServing, wire.ProbeOutcomeOK},
		{"NOT_SERVING", grpcStatusNotServing, wire.ProbeOutcomeNotServing},
		{"SERVICE_UNKNOWN", grpcStatusServiceUnknown, wire.ProbeOutcomeNotServing},
		{"UNKNOWN", grpcStatusUnknown, wire.ProbeOutcomeNotServing},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := h2cServer(t, func(w http.ResponseWriter, r *http.Request) {
				writeHealth(t, w, c.status)
			})
			p := newProber(t, Options{Timeout: 2 * time.Second})
			health := probeOne(t, p, grpcTarget(t, srv, "productcatalogservice"))
			if health.Outcome != c.want {
				t.Errorf("outcome %q, want %q", health.Outcome, c.want)
			}
			if health.HTTPStatus != 0 {
				t.Errorf("http_status %d, want 0: a gRPC call's own 200 carries no information", health.HTTPStatus)
			}
			if health.ResponseMS <= 0 {
				t.Errorf("response_ms %v, want a measured time", health.ResponseMS)
			}
			t.Logf("%s -> outcome=%s response_ms=%v", c.name, health.Outcome, health.ResponseMS)
		})
	}
}

// TestGRPCHealthRequestShape checks what goes on the wire: the Health/Check
// method as a path, the gRPC content type, the trailer announcement, an empty
// HealthCheckRequest asking for the overall server health, and HTTP/2.
func TestGRPCHealthRequestShape(t *testing.T) {
	type seen struct {
		method      string
		path        string
		proto       string
		contentType string
		te          string
		timeout     string
		body        []byte
	}
	got := make(chan seen, 1)
	srv := h2cServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 64))
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		got <- seen{
			method:      r.Method,
			path:        r.URL.Path,
			proto:       r.Proto,
			contentType: r.Header.Get("Content-Type"),
			te:          r.Header.Get("TE"),
			timeout:     r.Header.Get("grpc-timeout"),
			body:        body,
		}
		writeHealth(t, w, grpcStatusServing)
	})

	p := newProber(t, Options{Timeout: 2 * time.Second})
	if health := probeOne(t, p, grpcTarget(t, srv, "cartservice")); health.Outcome != wire.ProbeOutcomeOK {
		t.Fatalf("health outcome %q, want ok", health.Outcome)
	}

	select {
	case s := <-got:
		if s.method != http.MethodPost {
			t.Errorf("method %q, want POST", s.method)
		}
		if s.path != grpcHealthPath {
			t.Errorf("path %q, want %q", s.path, grpcHealthPath)
		}
		if s.proto != "HTTP/2.0" {
			t.Errorf("proto %q, want HTTP/2.0 over cleartext", s.proto)
		}
		if s.contentType != grpcContentType {
			t.Errorf("content-type %q, want %q", s.contentType, grpcContentType)
		}
		if s.te != "trailers" {
			t.Errorf("TE %q, want trailers", s.te)
		}
		if s.timeout == "" {
			t.Error("no grpc-timeout header: the server should get the probe's own limit")
		}
		// Five bytes: the compression flag and a length of zero. An empty
		// HealthCheckRequest means the overall server health, which is what
		// the kubelet gRPC probe asks for.
		if len(s.body) != 5 {
			t.Fatalf("body is %d bytes, want 5", len(s.body))
		}
		if s.body[0] != 0 {
			t.Errorf("compression flag %d, want 0", s.body[0])
		}
		if n := binary.BigEndian.Uint32(s.body[1:5]); n != 0 {
			t.Errorf("message length %d, want 0", n)
		}
		t.Logf("request: %s %s %s content-type=%s te=%s grpc-timeout=%s body=%d bytes",
			s.method, s.path, s.proto, s.contentType, s.te, s.timeout, len(s.body))
	case <-time.After(2 * time.Second):
		t.Fatal("the health call never arrived")
	}
}

// TestGRPCHealthSlowResponse is the delay half of AC3: a response that comes
// back inside the limit is an ok whose response time shows the delay, and one
// that does not is a timeout.
func TestGRPCHealthSlowResponse(t *testing.T) {
	t.Run("delayed but in time", func(t *testing.T) {
		const delay = 200 * time.Millisecond
		srv := h2cServer(t, func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(delay)
			writeHealth(t, w, grpcStatusServing)
		})
		p := newProber(t, Options{Timeout: 2 * time.Second})
		health := probeOne(t, p, grpcTarget(t, srv, "slow"))
		if health.Outcome != wire.ProbeOutcomeOK {
			t.Errorf("outcome %q, want ok", health.Outcome)
		}
		// The response time has to show the delay, or a slow service would
		// look like a fast one (ADR-006 D4 judges on it).
		if want := float64(delay/time.Millisecond) * 0.9; health.ResponseMS < want {
			t.Errorf("response_ms %v, want at least %v", health.ResponseMS, want)
		}
		t.Logf("delayed %v -> outcome=%s response_ms=%v", delay, health.Outcome, health.ResponseMS)
	})

	t.Run("beyond the limit", func(t *testing.T) {
		// The handler outlives the probe, so it must not touch the test's
		// state after it returns.
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		srv := h2cServer(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
		const timeout = 300 * time.Millisecond
		p := newProber(t, Options{Timeout: timeout})
		start := time.Now()
		health := probeOne(t, p, grpcTarget(t, srv, "stuck"))
		elapsed := time.Since(start)
		if health.Outcome != wire.ProbeOutcomeTimeout {
			t.Errorf("outcome %q, want timeout", health.Outcome)
		}
		if elapsed > 3*timeout {
			t.Errorf("the probe took %v, want about the %v limit", elapsed, timeout)
		}
		t.Logf("stuck server -> outcome=%s after %v (limit %v)", health.Outcome, elapsed, timeout)
	})
}

// TestGRPCHealthCallFailure checks that a gRPC status other than OK is an
// error and not a verdict about the target: an unimplemented Health service
// is a problem with the probe, not a service reporting that it is not
// serving. This is the trailers-only shape, where the status is in the
// headers and there is no body at all.
func TestGRPCHealthCallFailure(t *testing.T) {
	srv := h2cServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", grpcContentType)
		w.Header().Set("Grpc-Status", "12") // UNIMPLEMENTED
		w.Header().Set("Grpc-Message", "unknown service grpc.health.v1.Health")
		w.WriteHeader(http.StatusOK)
	})
	p := newProber(t, Options{Timeout: 2 * time.Second})
	health := probeOne(t, p, grpcTarget(t, srv, "no-health"))
	if health.Outcome != wire.ProbeOutcomeError {
		t.Errorf("outcome %q, want error", health.Outcome)
	}
	t.Logf("UNIMPLEMENTED -> outcome=%s", health.Outcome)
}

// TestGRPCHealthMissingStatus checks that a 200 with no grpc-status anywhere
// is an error rather than being read as a healthy answer.
func TestGRPCHealthMissingStatus(t *testing.T) {
	srv := h2cServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", grpcContentType)
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(healthFrame(grpcStatusServing)); err != nil {
			t.Errorf("write: %v", err)
		}
	})
	p := newProber(t, Options{Timeout: 2 * time.Second})
	health := probeOne(t, p, grpcTarget(t, srv, "no-status"))
	if health.Outcome != wire.ProbeOutcomeError {
		t.Errorf("outcome %q, want error", health.Outcome)
	}
}

// TestGRPCHealthNonOKHTTPStatus checks that an HTTP failure is reported as
// the status it was. A proxy or an ingress in front of the service answers
// this way, and the status is the finding.
func TestGRPCHealthNonOKHTTPStatus(t *testing.T) {
	srv := h2cServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	p := newProber(t, Options{Timeout: 2 * time.Second})
	health := probeOne(t, p, grpcTarget(t, srv, "gateway"))
	if health.Outcome != wire.ProbeOutcomeHTTPStatus {
		t.Errorf("outcome %q, want http_status", health.Outcome)
	}
	if health.HTTPStatus != http.StatusBadGateway {
		t.Errorf("http_status %d, want 502", health.HTTPStatus)
	}
}

// TestGRPCMessage covers the framing reader on the malformed bodies a
// misbehaving server could send, which must be errors rather than a wrong
// serving status.
func TestGRPCMessage(t *testing.T) {
	cases := []struct {
		name string
		body []byte
		want error
	}{
		{"empty", nil, errGRPCNoMessage},
		{"short prefix", []byte{0, 0, 0, 0}, errGRPCFrame},
		{"compressed", []byte{1, 0, 0, 0, 2, 0x08, 0x01}, errGRPCCompressed},
		{"length beyond the body", []byte{0, 0, 0, 0, 9, 0x08}, errGRPCFrame},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := grpcMessage(c.body); !errors.Is(err, c.want) {
				t.Errorf("grpcMessage = %v, want %v", err, c.want)
			}
		})
	}

	t.Run("one message, trailing bytes ignored", func(t *testing.T) {
		body := append(healthFrame(grpcStatusServing), healthFrame(grpcStatusNotServing)...)
		msg, err := grpcMessage(body)
		if err != nil {
			t.Fatalf("grpcMessage: %v", err)
		}
		status, err := grpcServingStatus(msg)
		if err != nil {
			t.Fatalf("grpcServingStatus: %v", err)
		}
		if status != grpcStatusServing {
			t.Errorf("status %d, want %d from the first message", status, grpcStatusServing)
		}
	})
}

// TestGRPCServingStatus covers the protobuf reader: the status field, an
// absent field reading as the proto3 default, unknown fields skipped rather
// than rejected, and a truncated message reported as malformed.
func TestGRPCServingStatus(t *testing.T) {
	t.Run("status field", func(t *testing.T) {
		for _, status := range []int{0, 1, 2, 3} {
			msg := []byte{0x08, byte(status)}
			got, err := grpcServingStatus(msg)
			if err != nil {
				t.Fatalf("status %d: %v", status, err)
			}
			if got != status {
				t.Errorf("got %d, want %d", got, status)
			}
		}
	})

	t.Run("absent field is UNKNOWN", func(t *testing.T) {
		got, err := grpcServingStatus(nil)
		if err != nil {
			t.Fatalf("grpcServingStatus: %v", err)
		}
		if got != grpcStatusUnknown {
			t.Errorf("got %d, want %d", got, grpcStatusUnknown)
		}
	})

	t.Run("unknown fields are skipped", func(t *testing.T) {
		msg := []byte{
			0x12, 0x03, 'a', 'b', 'c', // field 2, length-delimited
			0x19, 1, 2, 3, 4, 5, 6, 7, 8, // field 3, 64-bit
			0x25, 1, 2, 3, 4, // field 4, 32-bit
			0x28, 0x07, // field 5, varint
			0x08, 0x01, // field 1, the status
		}
		got, err := grpcServingStatus(msg)
		if err != nil {
			t.Fatalf("grpcServingStatus: %v", err)
		}
		if got != grpcStatusServing {
			t.Errorf("got %d, want SERVING", got)
		}
	})

	t.Run("malformed", func(t *testing.T) {
		cases := [][]byte{
			{0x08},                   // a varint field with no value
			{0x12, 0x09, 'a'},        // a length past the end
			{0x19, 1, 2},             // a 64-bit field cut short
			{0x25, 1},                // a 32-bit field cut short
			{0x0b, 0x01},             // group wire type, removed from proto3
			{0x08, 0xff, 0xff, 0xff}, // an unterminated varint
		}
		for i, msg := range cases {
			if _, err := grpcServingStatus(msg); !errors.Is(err, errGRPCFrame) {
				t.Errorf("case %d: err = %v, want %v", i, err, errGRPCFrame)
			}
		}
	})
}
