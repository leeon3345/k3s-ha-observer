package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// env builds a getenv function from a map.
func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func noEnv() func(string) string { return env(nil) }

func TestLoadAgentDefaults(t *testing.T) {
	c, err := LoadAgent([]string{}, env(map[string]string{
		EnvNodeName: "master-1",
		EnvHubURL:   "http://hub:8080",
		EnvHostIP:   "192.168.64.11",
	}))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	if c.ListenAddr != DefaultAgentListenAddr {
		t.Errorf("ListenAddr = %q, want %q", c.ListenAddr, DefaultAgentListenAddr)
	}
	if c.LogLevel != DefaultLogLevel {
		t.Errorf("LogLevel = %q, want %q", c.LogLevel, DefaultLogLevel)
	}
	if c.ShutdownTimeout != DefaultShutdownTimeout {
		t.Errorf("ShutdownTimeout = %v, want %v", c.ShutdownTimeout, DefaultShutdownTimeout)
	}
	if c.Interval != DefaultInterval {
		t.Errorf("Interval = %v, want %v", c.Interval, DefaultInterval)
	}
	if c.HubTimeout != DefaultHubTimeout {
		t.Errorf("HubTimeout = %v, want %v", c.HubTimeout, DefaultHubTimeout)
	}
}

func TestLoadHubDefaults(t *testing.T) {
	c, err := LoadHub([]string{}, noEnv())
	if err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}
	if c.ListenAddr != DefaultHubListenAddr {
		t.Errorf("ListenAddr = %q, want %q", c.ListenAddr, DefaultHubListenAddr)
	}
	if c.MaxBodyBytes != DefaultMaxBodyBytes {
		t.Errorf("MaxBodyBytes = %d, want %d", c.MaxBodyBytes, DefaultMaxBodyBytes)
	}
	if c.MaxClockSkew != DefaultMaxClockSkew {
		t.Errorf("MaxClockSkew = %v, want %v", c.MaxClockSkew, DefaultMaxClockSkew)
	}
	if c.MaxAgents != DefaultMaxAgents {
		t.Errorf("MaxAgents = %d, want %d", c.MaxAgents, DefaultMaxAgents)
	}
	if c.BootTakeoverAfter != DefaultBootTakeoverAfter {
		t.Errorf("BootTakeoverAfter = %v, want %v", c.BootTakeoverAfter, DefaultBootTakeoverAfter)
	}
	if c.AgentExpiry != DefaultAgentExpiry {
		t.Errorf("AgentExpiry = %v, want %v", c.AgentExpiry, DefaultAgentExpiry)
	}
}

// Precedence is flag > environment variable > default.
func TestAgentPrecedenceFlagBeatsEnv(t *testing.T) {
	c, err := LoadAgent(
		[]string{"-listen", ":9999", "-interval", "7s", "-node-name", "from-flag", "-log-level", "debug"},
		env(map[string]string{
			EnvListenAddr: ":1111",
			EnvInterval:   "11s",
			EnvNodeName:   "from-env",
			EnvLogLevel:   "warn",
			EnvHubURL:     "http://hub:8080",
			EnvHostIP:     "192.168.64.11",
		}),
	)
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	if c.ListenAddr != ":9999" {
		t.Errorf("ListenAddr = %q, want the flag value", c.ListenAddr)
	}
	if c.Interval != 7*time.Second {
		t.Errorf("Interval = %v, want the flag value 7s", c.Interval)
	}
	if c.NodeName != "from-flag" {
		t.Errorf("NodeName = %q, want the flag value", c.NodeName)
	}
	if c.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want the flag value", c.LogLevel)
	}
}

func TestAgentPrecedenceEnvBeatsDefault(t *testing.T) {
	c, err := LoadAgent([]string{}, env(map[string]string{
		EnvNodeName:        "master-2",
		EnvHubURL:          "https://hub.example:8443",
		EnvListenAddr:      "127.0.0.1:7000",
		EnvInterval:        "9s",
		EnvHubTimeout:      "2s",
		EnvLogLevel:        "error",
		EnvShutdownTimeout: "4s",
		EnvHostIP:          "192.168.64.12",
	}))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	if c.ListenAddr != "127.0.0.1:7000" || c.Interval != 9*time.Second ||
		c.HubTimeout != 2*time.Second || c.LogLevel != "error" || c.ShutdownTimeout != 4*time.Second {
		t.Errorf("env values were not applied: %+v", c)
	}
}

func TestHubPrecedenceFlagBeatsEnv(t *testing.T) {
	c, err := LoadHub(
		[]string{"-max-agents", "3", "-max-body-bytes", "1024", "-agent-expiry", "90s"},
		env(map[string]string{
			EnvMaxAgents:    "99",
			EnvMaxBodyBytes: "4096",
			EnvAgentExpiry:  "5s",
		}),
	)
	if err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}
	if c.MaxAgents != 3 || c.MaxBodyBytes != 1024 || c.AgentExpiry != 90*time.Second {
		t.Errorf("flags did not win over env: %+v", c)
	}
}

func TestLoadAgentInvalid(t *testing.T) {
	tests := []struct {
		name string
		args []string
		vars map[string]string
		want string
	}{
		{"node name missing", nil, map[string]string{EnvHubURL: "http://hub:8080"}, "node-name"},
		{
			"node name invalid characters", nil,
			map[string]string{EnvHubURL: "http://hub:8080", EnvNodeName: "Master_1"},
			"node-name",
		},
		{"hub url missing", nil, map[string]string{EnvNodeName: "master-1"}, "hub-url"},
		{
			"hub url bad scheme", nil,
			map[string]string{EnvNodeName: "master-1", EnvHubURL: "ftp://hub:8080"},
			"scheme",
		},
		{
			"hub url without host", nil,
			map[string]string{EnvNodeName: "master-1", EnvHubURL: "http:///path"},
			"host",
		},
		{
			"hub timeout not below interval",
			[]string{"-interval", "3s", "-hub-timeout", "3s"},
			map[string]string{EnvNodeName: "master-1", EnvHubURL: "http://hub:8080"},
			"below -interval",
		},
		{
			"interval not positive",
			[]string{"-interval", "0s"},
			map[string]string{EnvNodeName: "master-1", EnvHubURL: "http://hub:8080"},
			"-interval must be positive",
		},
		{
			"log level unknown",
			[]string{"-log-level", "trace"},
			map[string]string{EnvNodeName: "master-1", EnvHubURL: "http://hub:8080"},
			"log-level",
		},
		{
			"listen address without port",
			[]string{"-listen", "localhost"},
			map[string]string{EnvNodeName: "master-1", EnvHubURL: "http://hub:8080"},
			"host:port",
		},
		{
			"shutdown timeout not positive",
			[]string{"-shutdown-timeout", "0s"},
			map[string]string{EnvNodeName: "master-1", EnvHubURL: "http://hub:8080"},
			"shutdown-timeout",
		},
		{
			"env duration malformed", nil,
			map[string]string{EnvNodeName: "master-1", EnvHubURL: "http://hub:8080", EnvInterval: "5 seconds"},
			"not a duration",
		},
		{
			"unknown flag",
			[]string{"-nope"},
			map[string]string{EnvNodeName: "master-1", EnvHubURL: "http://hub:8080"},
			"",
		},
		{
			"unexpected positional argument",
			[]string{"extra"},
			map[string]string{EnvNodeName: "master-1", EnvHubURL: "http://hub:8080"},
			"unexpected arguments",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadAgent(tc.args, env(tc.vars))
			if err == nil {
				t.Fatal("LoadAgent() = nil, want an error")
			}
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("error does not wrap ErrInvalid: %v", err)
			}
			if tc.want != "" && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func TestLoadHubInvalid(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"max body bytes zero", []string{"-max-body-bytes", "0"}, "max-body-bytes"},
		{"max body bytes negative", []string{"-max-body-bytes", "-1"}, "max-body-bytes"},
		{"max agents zero", []string{"-max-agents", "0"}, "max-agents"},
		{"negative clock skew", []string{"-max-clock-skew", "-1s"}, "max-clock-skew"},
		{"boot takeover zero", []string{"-boot-takeover-after", "0s"}, "boot-takeover-after"},
		{"agent expiry zero", []string{"-agent-expiry", "0s"}, "agent-expiry"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadHub(tc.args, noEnv())
			if err == nil {
				t.Fatal("LoadHub() = nil, want an error")
			}
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("error does not wrap ErrInvalid: %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

// A malformed env integer is reported even though a flag overrides it, so a
// typo cannot pass unnoticed.
func TestHubMalformedEnvIntReportedEvenWhenFlagOverrides(t *testing.T) {
	_, err := LoadHub([]string{"-max-agents", "4"}, env(map[string]string{EnvMaxAgents: "sixteen"}))
	if err == nil || !strings.Contains(err.Error(), "not an integer") {
		t.Fatalf("LoadHub() = %v, want a report about the malformed env value", err)
	}
}

func TestRedactURL(t *testing.T) {
	tests := []struct{ in, want string }{
		{"http://u:p@hub:8080/?token=x", "http://REDACTED@hub:8080/?REDACTED"},
		{"http://hub:8080", "http://hub:8080"},
		{"http://hub:8080/v1?a=1&b=2", "http://hub:8080/v1?REDACTED"},
		{"https://user@hub.example", "https://REDACTED@hub.example"},
		{"http://hub:8080/x#frag", "http://hub:8080/x#REDACTED"},
		{"", ""},
		{"ht tp://bad url", "REDACTED"},
	}
	for _, tc := range tests {
		if got := RedactURL(tc.in); got != tc.want {
			t.Errorf("RedactURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// AC4: the settings summary hides URL credentials and the query.
func TestAgentSummaryRedactsHubURL(t *testing.T) {
	c, err := LoadAgent(nil, env(map[string]string{
		EnvNodeName: "master-1",
		EnvHubURL:   "http://alice:s3cr3t@hub:8080/?token=SECRETQ",
		EnvHostIP:   "192.168.64.11",
	}))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	summary := c.Summary()
	joined := strings.Join(values(summary), " ")
	for _, secret := range []string{"s3cr3t", "SECRETQ", "alice"} {
		if strings.Contains(joined, secret) {
			t.Errorf("summary leaks %q: %v", secret, summary)
		}
	}
	if summary["hub_url"] != "http://REDACTED@hub:8080/?REDACTED" {
		t.Errorf("hub_url = %q", summary["hub_url"])
	}
}

// AC4: the summary is an allow-list, so a secret variable that is not in the
// settings table cannot reach the diagnostic output.
func TestSummaryIsAllowListOnly(t *testing.T) {
	// These values are invented fixtures, not real credentials. They exist to
	// prove that a variable outside the settings table never reaches the
	// summary, so they must stay recognisable in the assertions below.
	vars := map[string]string{
		EnvNodeName: "master-1",
		EnvHubURL:   "http://hub:8080",
		EnvHostIP:   "192.168.64.11",
		// Not part of the settings table; stands in for a future secret.
		"OBSERVER_DB_DSN":   "postgres://u:fake-dsn-password@db/observer",
		"OBSERVER_API_KEY":  "fake-api-key-value",
		"OBSERVER_PASSWORD": "fake-password-value",
	}
	agentCfg, err := LoadAgent(nil, env(vars))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	hubCfg, err := LoadHub(nil, env(vars))
	if err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}

	wantAgentKeys := []string{
		"listen_addr", "log_level", "shutdown_timeout",
		"node_name", "hub_url", "interval", "hub_timeout",
		"hub_token_file", "host_ip", "buffer_capacity", "max_body_bytes",
	}
	assertExactKeys(t, "agent", agentCfg.Summary(), wantAgentKeys)

	wantHubKeys := []string{
		"listen_addr", "log_level", "shutdown_timeout", "max_body_bytes",
		"max_clock_skew", "max_agents", "boot_takeover_after", "agent_expiry",
		"query_listen_addr", "dashboard_token_file", "target_namespace",
		"max_flow_body_bytes", "collector_stale",
	}
	assertExactKeys(t, "hub", hubCfg.Summary(), wantHubKeys)

	for _, summary := range []map[string]string{agentCfg.Summary(), hubCfg.Summary()} {
		joined := strings.Join(values(summary), " ")
		for _, secret := range []string{"fake-password-value", "fake-api-key-value", "postgres://", "fake-dsn-password"} {
			if strings.Contains(joined, secret) {
				t.Errorf("summary leaks %q: %v", secret, summary)
			}
		}
	}
}

func TestHubSummaryValues(t *testing.T) {
	c, err := LoadHub(nil, noEnv())
	if err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}
	s := c.Summary()
	if s["max_body_bytes"] != "65536" {
		t.Errorf("max_body_bytes = %q, want 65536", s["max_body_bytes"])
	}
	if s["max_agents"] != "16" {
		t.Errorf("max_agents = %q, want 16", s["max_agents"])
	}
	// An hour since ADR-005 D5: the bound defends against garbage values, it
	// does not check clocks (TASK-004 Scope 4).
	if s["max_clock_skew"] != "1h0m0s" {
		t.Errorf("max_clock_skew = %q, want 1h0m0s", s["max_clock_skew"])
	}
}

// AC4: a rejected Hub URL must not be echoed, because the error reaches the log.
func TestHubURLErrorDoesNotEchoTheURL(t *testing.T) {
	_, err := LoadAgent(nil, env(map[string]string{
		EnvNodeName: "master-1",
		EnvHubURL:   "ftp://alice:s3cr3t@hub:8080/?token=SECRETQ",
	}))
	if err == nil {
		t.Fatal("LoadAgent() = nil, want an error")
	}
	for _, secret := range []string{"s3cr3t", "SECRETQ", "alice", "ftp://"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error leaks %q: %v", secret, err)
		}
	}
}

func assertExactKeys(t *testing.T, name string, got map[string]string, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s summary has %d keys, want %d: %v", name, len(got), len(want), keys(got))
	}
	for _, k := range want {
		if _, ok := got[k]; !ok {
			t.Errorf("%s summary is missing key %q", name, k)
		}
	}
	allowed := make(map[string]bool, len(want))
	for _, k := range want {
		allowed[k] = true
	}
	for k := range got {
		if !allowed[k] {
			t.Errorf("%s summary has unexpected key %q", name, k)
		}
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func values(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// TASK-012 AC5: the new variables, their defaults and their ranges.

func agentVars(extra map[string]string) map[string]string {
	m := map[string]string{
		EnvNodeName: "master-1",
		EnvHubURL:   "http://hub:8080",
		EnvHostIP:   "192.168.64.11",
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func TestAgentTask012Defaults(t *testing.T) {
	c, err := LoadAgent(nil, env(agentVars(nil)))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	if c.HostIP != "192.168.64.11" {
		t.Errorf("HostIP = %q", c.HostIP)
	}
	if c.HubTokenFile != "" {
		t.Errorf("HubTokenFile = %q, want empty (no Authorization header)", c.HubTokenFile)
	}
	if c.BufferCapacity != DefaultBufferCapacity || DefaultBufferCapacity != 12 {
		t.Errorf("BufferCapacity = %d, want 12", c.BufferCapacity)
	}
	if c.MaxBodyBytes != DefaultMaxBodyBytes {
		t.Errorf("MaxBodyBytes = %d, want %d", c.MaxBodyBytes, DefaultMaxBodyBytes)
	}
}

// The Agent reads the same OBSERVER_MAX_BODY_BYTES as the Hub, so the size it
// checks before queueing is the size the Hub answers 413 above.
func TestAgentMaxBodyBytesComesFromTheHubVariable(t *testing.T) {
	vars := agentVars(map[string]string{EnvMaxBodyBytes: "32768"})
	a, err := LoadAgent(nil, env(vars))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	h, err := LoadHub(nil, env(vars))
	if err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}
	if a.MaxBodyBytes != 32768 || h.MaxBodyBytes != 32768 {
		t.Errorf("agent %d, hub %d, want both 32768", a.MaxBodyBytes, h.MaxBodyBytes)
	}
}

func TestAgentTask012Overrides(t *testing.T) {
	c, err := LoadAgent([]string{"-buffer-capacity", "30"}, env(agentVars(map[string]string{
		EnvHubTokenFile:   "/var/run/secrets/observer/hub-token/token",
		EnvBufferCapacity: "20",
	})))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	if c.HubTokenFile != "/var/run/secrets/observer/hub-token/token" {
		t.Errorf("HubTokenFile = %q", c.HubTokenFile)
	}
	if c.BufferCapacity != 30 {
		t.Errorf("BufferCapacity = %d, want the flag value 30", c.BufferCapacity)
	}
}

func TestAgentTask012Invalid(t *testing.T) {
	tests := []struct {
		name  string
		extra map[string]string
		drop  string
		want  string
	}{
		{"host ip missing", nil, EnvHostIP, "host-ip"},
		{"host ip not an ip", map[string]string{EnvHostIP: "master-1"}, "", "host-ip"},
		{"buffer zero", map[string]string{EnvBufferCapacity: "0"}, "", "buffer-capacity"},
		{"buffer negative", map[string]string{EnvBufferCapacity: "-3"}, "", "buffer-capacity"},
		{"buffer too large", map[string]string{EnvBufferCapacity: "100000"}, "", "buffer-capacity"},
		{"buffer not a number", map[string]string{EnvBufferCapacity: "many"}, "", EnvBufferCapacity},
		{"max body zero", map[string]string{EnvMaxBodyBytes: "0"}, "", "max-body-bytes"},
		{"max body not a number", map[string]string{EnvMaxBodyBytes: "big"}, "", EnvMaxBodyBytes},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			vars := agentVars(tc.extra)
			if tc.drop != "" {
				delete(vars, tc.drop)
			}
			_, err := LoadAgent(nil, env(vars))
			if err == nil {
				t.Fatal("LoadAgent() = nil, want an error")
			}
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("error does not wrap ErrInvalid: %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func TestHubTask012Defaults(t *testing.T) {
	c, err := LoadHub(nil, noEnv())
	if err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}
	if c.QueryListenAddr != ":8090" {
		t.Errorf("QueryListenAddr = %q, want :8090", c.QueryListenAddr)
	}
	if c.DashboardTokenFile != "/etc/observer/dashboard/token" {
		t.Errorf("DashboardTokenFile = %q", c.DashboardTokenFile)
	}
	if c.TargetNamespace != "online-boutique" {
		t.Errorf("TargetNamespace = %q, want online-boutique", c.TargetNamespace)
	}
}

func TestHubTask012Overrides(t *testing.T) {
	c, err := LoadHub([]string{"-target-namespace", "shop"}, env(map[string]string{
		EnvQueryListenAddr:    "127.0.0.1:9000",
		EnvDashboardTokenFile: "/tmp/token",
		EnvTargetNamespace:    "ignored-by-flag",
	}))
	if err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}
	if c.QueryListenAddr != "127.0.0.1:9000" || c.DashboardTokenFile != "/tmp/token" || c.TargetNamespace != "shop" {
		t.Errorf("overrides not applied: %+v", c)
	}
}

func TestHubTask012Invalid(t *testing.T) {
	tests := []struct {
		name string
		args []string
		vars map[string]string
		want string
	}{
		{"query listen not host:port", nil, map[string]string{EnvQueryListenAddr: "8090"}, "query-listen"},
		{"query listen equals listen", []string{"-listen", ":8080"}, map[string]string{EnvQueryListenAddr: ":8080"}, "must differ"},
		{"token file empty by flag", []string{"-dashboard-token-file", ""}, nil, "dashboard-token-file"},
		{"namespace upper case", nil, map[string]string{EnvTargetNamespace: "Boutique"}, "target-namespace"},
		{"namespace with slash", nil, map[string]string{EnvTargetNamespace: "a/b"}, "target-namespace"},
		{"namespace leading dash", nil, map[string]string{EnvTargetNamespace: "-a"}, "target-namespace"},
		{"namespace too long", nil, map[string]string{EnvTargetNamespace: strings.Repeat("a", 64)}, "target-namespace"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadHub(tc.args, env(tc.vars))
			if err == nil {
				t.Fatal("LoadHub() = nil, want an error")
			}
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("error does not wrap ErrInvalid: %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

// Two ephemeral ports (port 0) never collide, which is how the tests start a
// Hub, so they are not "the same port".
func TestHubTwoEphemeralPortsAreAllowed(t *testing.T) {
	if _, err := LoadHub([]string{"-listen", "127.0.0.1:0", "-query-listen", "127.0.0.1:0"}, noEnv()); err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}
}

// The API server address comes from the environment kubelet sets and is not a
// secret-bearing setting: it is read, trimmed, kept out of the summary and not
// required at load time (the Hub refuses to start without it, in internal/hub).
func TestHubKubeAddressFromEnvironment(t *testing.T) {
	c, err := LoadHub(nil, env(map[string]string{EnvKubeHost: " 10.43.0.1 ", EnvKubePort: "443"}))
	if err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}
	if c.KubeHost != "10.43.0.1" || c.KubePort != "443" {
		t.Errorf("kube address = %q:%q", c.KubeHost, c.KubePort)
	}
	for k, v := range c.Summary() {
		if strings.Contains(k, "kube") || strings.Contains(v, "10.43.0.1") {
			t.Errorf("summary carries the API server address: %s=%s", k, v)
		}
	}
	empty, err := LoadHub(nil, noEnv())
	if err != nil {
		t.Fatalf("LoadHub() without the address = %v", err)
	}
	if empty.KubeHost != "" || empty.KubePort != "" {
		t.Errorf("expected an empty address, got %q:%q", empty.KubeHost, empty.KubePort)
	}
}

// TASK-014: the conntrack mode and its diagnostic form.

func TestAgentModeDefaultsToAgent(t *testing.T) {
	c, err := LoadAgent([]string{}, env(map[string]string{
		EnvNodeName: "master-1", EnvHubURL: "http://hub:8080", EnvHostIP: "192.168.64.11",
	}))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	if c.Mode != ModeAgent || c.Once {
		t.Errorf("Mode, Once = %q, %v; want %q, false", c.Mode, c.Once, ModeAgent)
	}
}

func TestAgentConntrackOnceNeedsNoIdentity(t *testing.T) {
	// The diagnostic dump talks to no Hub, so a bare pod with only the flags
	// is enough (S1·S2 run it that way).
	c, err := LoadAgent([]string{"-mode=conntrack", "-once"}, noEnv())
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	if c.Mode != ModeConntrack || !c.Once {
		t.Errorf("Mode, Once = %q, %v", c.Mode, c.Once)
	}
	// The mode also comes from the environment, the flag stays optional.
	c, err = LoadAgent([]string{"-once"}, env(map[string]string{EnvMode: ModeConntrack}))
	if err != nil || c.Mode != ModeConntrack {
		t.Errorf("LoadAgent(env mode) = %+v, %v", c, err)
	}
}

func TestAgentConntrackOnceStillChecksTheCommonSettings(t *testing.T) {
	_, err := LoadAgent([]string{"-mode=conntrack", "-once", "-log-level=loud"}, noEnv())
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestAgentModeInvalid(t *testing.T) {
	good := map[string]string{EnvNodeName: "master-1", EnvHubURL: "http://hub:8080", EnvHostIP: "192.168.64.11"}
	for name, args := range map[string][]string{
		"unknown mode":                 {"-mode=sniffer"},
		"once without conntrack mode":  {"-once"},
		"once with the agent mode set": {"-mode=agent", "-once"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadAgent(args, env(good)); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestAgentConntrackModeNeedsNoHostIP(t *testing.T) {
	// The collector reads the kernel and never calls a kubelet.
	_, err := LoadAgent([]string{"-mode=conntrack"}, env(map[string]string{
		EnvNodeName: "master-1", EnvHubURL: "http://hub:8080",
	}))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
}

// TASK-014: the collector's own settings.

func TestConntrackCollectorDefaults(t *testing.T) {
	c, err := LoadAgent([]string{"-mode=conntrack"}, env(map[string]string{
		EnvNodeName: "master-1", EnvHubURL: "http://10.43.0.50:8080",
	}))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	if c.ConntrackInterval != DefaultConntrackInterval {
		t.Errorf("interval = %v, want %v", c.ConntrackInterval, DefaultConntrackInterval)
	}
	if len(c.ConntrackNets) != 2 || c.ConntrackNets[0].String() != "10.42.0.0/16" || c.ConntrackNets[1].String() != "10.43.0.0/16" {
		t.Errorf("nets = %v", c.ConntrackNets)
	}
	if c.MaxFlowBodyBytes != 1<<20 {
		t.Errorf("max flow body = %d", c.MaxFlowBodyBytes)
	}
}

func TestConntrackCollectorOverrides(t *testing.T) {
	c, err := LoadAgent([]string{"-mode=conntrack", "-conntrack-interval", "5s"}, env(map[string]string{
		EnvNodeName: "master-1", EnvHubURL: "http://10.43.0.50:8080",
		EnvConntrackNets:    "10.42.0.0/16, 10.43.0.0/16 ,192.168.64.0/24",
		EnvMaxFlowBodyBytes: "2097152",
	}))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	if c.ConntrackInterval != 5*time.Second || len(c.ConntrackNets) != 3 || c.ConntrackNets[2].String() != "192.168.64.0/24" || c.MaxFlowBodyBytes != 2<<20 {
		t.Errorf("config = %+v", c)
	}
}

func TestConntrackCollectorInvalid(t *testing.T) {
	good := map[string]string{EnvNodeName: "master-1", EnvHubURL: "http://10.43.0.50:8080"}
	for name, tc := range map[string]struct {
		args []string
		vars map[string]string
	}{
		"interval zero":          {[]string{"-conntrack-interval", "0s"}, nil},
		"timeout not below tick": {[]string{"-conntrack-interval", "3s"}, nil}, // -hub-timeout defaults to 3s
		"not a cidr":             {[]string{"-conntrack-nets", "10.42.0.0"}, nil},
		"no cidr":                {[]string{"-conntrack-nets", " , "}, nil},
		"body zero":              {[]string{"-max-flow-body-bytes", "0"}, nil},
		"bad duration in env":    {nil, map[string]string{EnvConntrackInterval: "soon"}},
		"hub url missing":        {nil, map[string]string{EnvHubURL: ""}},
	} {
		t.Run(name, func(t *testing.T) {
			vars := map[string]string{}
			for k, v := range good {
				vars[k] = v
			}
			for k, v := range tc.vars {
				vars[k] = v
			}
			args := append([]string{"-mode=conntrack"}, tc.args...)
			if _, err := LoadAgent(args, env(vars)); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

// The Agent's own settings do not leak into the collector mode: its -interval
// and buffer are not checked, and the collector's settings do not touch the
// Agent mode.
func TestConntrackModeIgnoresTheAgentsIntervalAndBuffer(t *testing.T) {
	_, err := LoadAgent([]string{"-mode=conntrack", "-interval", "0s", "-buffer-capacity", "0"}, env(map[string]string{
		EnvNodeName: "master-1", EnvHubURL: "http://10.43.0.50:8080",
	}))
	if err != nil {
		t.Fatalf("LoadAgent() = %v", err)
	}
	// The same flags still fail in the Agent mode.
	if _, err := LoadAgent([]string{"-interval", "0s"}, env(map[string]string{
		EnvNodeName: "master-1", EnvHubURL: "http://hub:8080", EnvHostIP: "192.168.64.11",
	})); !errors.Is(err, ErrInvalid) {
		t.Fatalf("agent mode with -interval 0s: err = %v", err)
	}
}

func TestHubFlowPathSettings(t *testing.T) {
	c, err := LoadHub(nil, noEnv())
	if err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}
	if c.MaxFlowBodyBytes != 1<<20 || c.CollectorStale != 30*time.Second {
		t.Errorf("defaults = %d, %v", c.MaxFlowBodyBytes, c.CollectorStale)
	}
	c, err = LoadHub([]string{"-collector-stale-after", "45s"}, env(map[string]string{EnvMaxFlowBodyBytes: "2097152"}))
	if err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}
	if c.MaxFlowBodyBytes != 2<<20 || c.CollectorStale != 45*time.Second {
		t.Errorf("overrides = %d, %v", c.MaxFlowBodyBytes, c.CollectorStale)
	}
	for name, tc := range map[string]struct {
		args []string
		vars map[string]string
	}{
		"body zero":      {[]string{"-max-flow-body-bytes", "0"}, nil},
		"stale zero":     {[]string{"-collector-stale-after", "0s"}, nil},
		"stale not time": {nil, map[string]string{EnvCollectorStale: "soon"}},
		"body not int":   {nil, map[string]string{EnvMaxFlowBodyBytes: "big"}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadHub(tc.args, env(tc.vars)); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

// The collector and the Hub read the flow body limit from one variable with one
// default, so neither can send what the other refuses.
func TestFlowBodyLimitHasOneDefaultForBothBinaries(t *testing.T) {
	a, err := LoadAgent([]string{"-mode=conntrack"}, env(map[string]string{EnvNodeName: "master-1", EnvHubURL: "http://hub:8080"}))
	if err != nil {
		t.Fatal(err)
	}
	h, err := LoadHub(nil, noEnv())
	if err != nil {
		t.Fatal(err)
	}
	if a.MaxFlowBodyBytes != h.MaxFlowBodyBytes {
		t.Fatalf("collector %d, hub %d", a.MaxFlowBodyBytes, h.MaxFlowBodyBytes)
	}
}
