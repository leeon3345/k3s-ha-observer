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
	}
	assertExactKeys(t, "agent", agentCfg.Summary(), wantAgentKeys)

	wantHubKeys := []string{
		"listen_addr", "log_level", "shutdown_timeout", "max_body_bytes",
		"max_clock_skew", "max_agents", "boot_takeover_after", "agent_expiry",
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
