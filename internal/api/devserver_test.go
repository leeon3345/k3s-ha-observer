package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestDevServer serves the real handler, with the real login and cookie, over
// the design mock's data. It is how a person opens the dashboard in a browser
// before TASK-012 connects a Hub (TASK-010 Scope 1 and AC2), and it is skipped
// unless asked for:
//
//	OBSERVER_API_DEV_ADDR=127.0.0.1:8090 go test ./internal/api -run TestDevServer -v -timeout 0
//
// OBSERVER_API_DEV_SCENARIO picks normal or incident (the default). The token
// is generated per run and printed; it protects nothing but this test server.
func TestDevServer(t *testing.T) {
	addr := os.Getenv("OBSERVER_API_DEV_ADDR")
	if addr == "" {
		t.Skip("set OBSERVER_API_DEV_ADDR, for example 127.0.0.1:8090, to serve the dashboard on mock data")
	}
	f := loadMockFile(t)
	sc := f.Incident
	if os.Getenv("OBSERVER_API_DEV_SCENARIO") == "normal" {
		sc = f.Normal
	}
	start := time.Now().UTC()
	sc = rebase(t, sc, start.Sub(f.Base))

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	token := hex.EncodeToString(raw)
	tokenPath := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}

	a := New(Options{
		TokenFile: tokenPath,
		Cluster:   sc.Cluster,
		Observer:  func() Observer { return sc.Observer },
		Nodes: func() []Node {
			// A healthy node has just reported.
			out := append([]Node(nil), sc.Nodes...)
			for i := range out {
				if out[i].State == StateHealthy {
					out[i].LastHeartbeatAt = time.Now().UTC().Add(-time.Duration(1+i) * time.Second)
				}
			}
			return out
		},
		Services:  func() []Service { return sc.Services },
		Incidents: func(time.Time) []Incident { return sc.Incidents },
		Topology:  func() Topology { return sc.Topology },
		Metrics:   func(target string, since time.Time) (Metrics, bool) { return devMetrics(sc, target) },
		Export: func(ctx context.Context, since, until time.Time) (Export, error) {
			return Export{HubInstanceID: "dev", Nodes: sc.Nodes, Services: sc.Services, Incidents: sc.Incidents, Edges: sc.Topology.Edges}, nil
		},
	})

	srv := &http.Server{Addr: addr, Handler: a.Handler(), ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	fmt.Printf("\ndashboard: http://%s/\ntoken:     %s\n\nstop with Ctrl-C\n\n", addr, token)
	select {
	case err := <-errc:
		t.Fatal(err)
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		t.Error(err)
	}
}

var isoTime = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`)

// rebase moves every timestamp in a scenario by delta, so a scenario written
// around a fixed base time reads as "now".
func rebase(t *testing.T, sc mockScenario, delta time.Duration) mockScenario {
	t.Helper()
	b, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	var generic any
	if err := json.Unmarshal(b, &generic); err != nil {
		t.Fatal(err)
	}
	var shift func(v any) any
	shift = func(v any) any {
		switch x := v.(type) {
		case string:
			if isoTime.MatchString(x) {
				tm, err := time.Parse(time.RFC3339, x)
				if err != nil {
					t.Fatal(err)
				}
				return tm.Add(delta).UTC().Format(time.RFC3339)
			}
		case []any:
			for i := range x {
				x[i] = shift(x[i])
			}
		case map[string]any:
			for k := range x {
				x[k] = shift(x[k])
			}
		}
		return v
	}
	b, err = json.Marshal(shift(generic))
	if err != nil {
		t.Fatal(err)
	}
	var out mockScenario
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// devMetrics draws a gentle 15 minute curve for a known node or service. The
// shapes are only there to give the charts something to show.
func devMetrics(sc mockScenario, target string) (Metrics, bool) {
	kind, name, ok := strings.Cut(target, ":")
	if !ok {
		return Metrics{}, false
	}
	now := time.Now().UTC()
	series := func(name, unit string, end, amp float64, th []Threshold) Series {
		pts := make([]Point, 0, 180)
		for i := 0; i < 180; i++ {
			pts = append(pts, Point{
				T: now.Add(-time.Duration(179-i) * 5 * time.Second),
				V: math.Max(0, end+amp*math.Sin(float64(i)/9)),
			})
		}
		return Series{Name: name, Unit: unit, Points: pts, Thresholds: th}
	}
	warn := []Threshold{{Label: "WARN 85%", Value: 85, Level: "warn"}}
	switch kind {
	case "node":
		for _, n := range sc.Nodes {
			if n.Name == name && n.CPUPct != nil && n.MemPct != nil && n.DiskPct != nil {
				return Metrics{Target: target, Series: []Series{
					series("cpu", "%", *n.CPUPct, 4, warn), series("memory", "%", *n.MemPct, 2, warn), series("disk", "%", *n.DiskPct, 0.3, warn),
				}}, true
			}
			if n.Name == name {
				return Metrics{Target: target, Series: []Series{}}, true
			}
		}
	case "service":
		for _, s := range sc.Services {
			if s.Name == name {
				end := 30.0
				if s.ResponseMS != nil {
					end = *s.ResponseMS
				}
				return Metrics{Target: target, Series: []Series{
					series("response_ms", "ms", end, end*0.1, []Threshold{{Label: "WARN 300 ms", Value: 300, Level: "warn"}}),
				}}, true
			}
		}
	}
	return Metrics{}, false
}
