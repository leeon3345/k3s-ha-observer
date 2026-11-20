// Package config loads and validates the Agent and Hub settings and builds the
// redacted summary shown in the start-up log and the diagnostic API.
//
// Precedence is flag > environment variable > default (TASK-001 Scope 4).
// Invalid values stop start-up; the caller turns that into exit code 2.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Environment variable names. This list is also the allow-list used by
// Summary: a secret variable added later cannot leak through the diagnostic
// API before it is added to the summary on purpose (TASK-001 Scope 4).
const (
	EnvListenAddr        = "OBSERVER_LISTEN_ADDR"
	EnvLogLevel          = "OBSERVER_LOG_LEVEL"
	EnvShutdownTimeout   = "OBSERVER_SHUTDOWN_TIMEOUT"
	EnvNodeName          = "OBSERVER_NODE_NAME"
	EnvHubURL            = "OBSERVER_HUB_URL"
	EnvInterval          = "OBSERVER_INTERVAL"
	EnvHubTimeout        = "OBSERVER_HUB_TIMEOUT"
	EnvMaxBodyBytes      = "OBSERVER_MAX_BODY_BYTES"
	EnvMaxClockSkew      = "OBSERVER_MAX_CLOCK_SKEW"
	EnvMaxAgents         = "OBSERVER_MAX_AGENTS"
	EnvBootTakeoverAfter = "OBSERVER_BOOT_TAKEOVER_AFTER"
	EnvAgentExpiry       = "OBSERVER_AGENT_EXPIRY"
)

// Defaults from the TASK-001 settings table.
const (
	DefaultHubListenAddr   = ":8080"
	DefaultAgentListenAddr = ":8081"
	DefaultLogLevel        = "info"
	DefaultShutdownTimeout = 10 * time.Second
	DefaultInterval        = 5 * time.Second
	DefaultHubTimeout      = 3 * time.Second
	DefaultMaxBodyBytes    = int64(65536)
	// DefaultMaxClockSkew is a garbage-value bound on the input range, not a
	// clock check: ADR-005 D5 raised it from the 30 seconds of TASK-001 to an
	// hour because a rejected batch is not a heartbeat, so a clock error
	// alone could make a live node Unreachable. Skew itself is recorded and
	// warned about by the detection engine instead (TASK-004 Scope 4).
	DefaultMaxClockSkew      = time.Hour
	DefaultMaxAgents         = 16
	DefaultBootTakeoverAfter = 15 * time.Second
	DefaultAgentExpiry       = 60 * time.Second
)

// ErrInvalid wraps every configuration failure. main maps it to exit code 2.
var ErrInvalid = errors.New("invalid configuration")

// LogLevels are the accepted values of OBSERVER_LOG_LEVEL / -log-level.
var LogLevels = []string{"debug", "info", "warn", "error"}

// Common holds the settings both binaries share.
type Common struct {
	ListenAddr      string
	LogLevel        string
	ShutdownTimeout time.Duration
}

// Agent holds the Agent settings.
type Agent struct {
	Common
	NodeName   string
	HubURL     string
	Interval   time.Duration
	HubTimeout time.Duration
}

// Hub holds the Hub settings.
type Hub struct {
	Common
	MaxBodyBytes      int64
	MaxClockSkew      time.Duration
	MaxAgents         int
	BootTakeoverAfter time.Duration
	AgentExpiry       time.Duration
}

// loader reads environment variables and collects the values it cannot parse.
// A malformed variable is reported even when a flag overrides it, so a typo
// cannot pass unnoticed.
type loader struct {
	getenv func(string) string
	errs   []string
}

func (l *loader) str(key, def string) string {
	if v := l.getenv(key); v != "" {
		return v
	}
	return def
}

func (l *loader) duration(key string, def time.Duration) time.Duration {
	v := l.getenv(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		l.errs = append(l.errs, fmt.Sprintf("%s: not a duration: %q", key, v))
		return def
	}
	return d
}

func (l *loader) int64val(key string, def int64) int64 {
	v := l.getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		l.errs = append(l.errs, fmt.Sprintf("%s: not an integer: %q", key, v))
		return def
	}
	return n
}

func (l *loader) intval(key string, def int) int {
	n := l.int64val(key, int64(def))
	return int(n)
}

// LoadAgent builds the Agent configuration from args and getenv.
func LoadAgent(args []string, getenv func(string) string) (*Agent, error) {
	l := &loader{getenv: getenv}
	c := &Agent{}

	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&c.ListenAddr, "listen", l.str(EnvListenAddr, DefaultAgentListenAddr), "address to serve the diagnostic API on")
	fs.StringVar(&c.LogLevel, "log-level", l.str(EnvLogLevel, DefaultLogLevel), "log level: debug, info, warn or error")
	fs.DurationVar(&c.ShutdownTimeout, "shutdown-timeout", l.duration(EnvShutdownTimeout, DefaultShutdownTimeout), "how long graceful shutdown may take")
	fs.StringVar(&c.NodeName, "node-name", l.str(EnvNodeName, ""), "this node's name, used as agent_id (required)")
	fs.StringVar(&c.HubURL, "hub-url", l.str(EnvHubURL, ""), "Hub base URL, http or https (required)")
	fs.DurationVar(&c.Interval, "interval", l.duration(EnvInterval, DefaultInterval), "heartbeat interval")
	fs.DurationVar(&c.HubTimeout, "hub-timeout", l.duration(EnvHubTimeout, DefaultHubTimeout), "per-request timeout towards the Hub, must be below -interval")

	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if len(fs.Args()) > 0 {
		return nil, fmt.Errorf("%w: unexpected arguments: %v", ErrInvalid, fs.Args())
	}
	errs := l.errs
	errs = append(errs, c.Common.problems()...)
	if c.NodeName == "" {
		errs = append(errs, EnvNodeName+" / -node-name is required")
	} else if !wire.ValidAgentID(c.NodeName) {
		errs = append(errs, "-node-name must be 1-253 characters of lowercase letters, digits, '-' or '.'")
	}
	errs = append(errs, hubURLProblems(c.HubURL)...)
	if c.Interval <= 0 {
		errs = append(errs, "-interval must be positive")
	}
	if c.HubTimeout <= 0 {
		errs = append(errs, "-hub-timeout must be positive")
	}
	if c.HubTimeout > 0 && c.Interval > 0 && c.HubTimeout >= c.Interval {
		errs = append(errs, "-hub-timeout must be below -interval")
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, strings.Join(errs, "; "))
	}
	return c, nil
}

// LoadHub builds the Hub configuration from args and getenv.
func LoadHub(args []string, getenv func(string) string) (*Hub, error) {
	l := &loader{getenv: getenv}
	c := &Hub{}

	fs := flag.NewFlagSet("hub", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&c.ListenAddr, "listen", l.str(EnvListenAddr, DefaultHubListenAddr), "address to serve the API on")
	fs.StringVar(&c.LogLevel, "log-level", l.str(EnvLogLevel, DefaultLogLevel), "log level: debug, info, warn or error")
	fs.DurationVar(&c.ShutdownTimeout, "shutdown-timeout", l.duration(EnvShutdownTimeout, DefaultShutdownTimeout), "how long graceful shutdown may take")
	fs.Int64Var(&c.MaxBodyBytes, "max-body-bytes", l.int64val(EnvMaxBodyBytes, DefaultMaxBodyBytes), "largest accepted request body")
	fs.DurationVar(&c.MaxClockSkew, "max-clock-skew", l.duration(EnvMaxClockSkew, DefaultMaxClockSkew), "how far into the future an Agent clock may be")
	fs.IntVar(&c.MaxAgents, "max-agents", l.intval(EnvMaxAgents, DefaultMaxAgents), "largest number of agents held in memory")
	fs.DurationVar(&c.BootTakeoverAfter, "boot-takeover-after", l.duration(EnvBootTakeoverAfter, DefaultBootTakeoverAfter), "silence after which another boot may take over the current one")
	fs.DurationVar(&c.AgentExpiry, "agent-expiry", l.duration(EnvAgentExpiry, DefaultAgentExpiry), "silence after which a table entry may be evicted to make room")

	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if len(fs.Args()) > 0 {
		return nil, fmt.Errorf("%w: unexpected arguments: %v", ErrInvalid, fs.Args())
	}
	errs := l.errs
	errs = append(errs, c.Common.problems()...)
	if c.MaxBodyBytes <= 0 {
		errs = append(errs, "-max-body-bytes must be positive")
	}
	if c.MaxClockSkew < 0 {
		errs = append(errs, "-max-clock-skew must not be negative")
	}
	if c.MaxAgents <= 0 {
		errs = append(errs, "-max-agents must be positive")
	}
	if c.BootTakeoverAfter <= 0 {
		errs = append(errs, "-boot-takeover-after must be positive")
	}
	if c.AgentExpiry <= 0 {
		errs = append(errs, "-agent-expiry must be positive")
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, strings.Join(errs, "; "))
	}
	return c, nil
}

func (c *Common) problems() []string {
	var errs []string
	if _, _, err := net.SplitHostPort(c.ListenAddr); err != nil {
		errs = append(errs, fmt.Sprintf("-listen must be host:port, got %q", c.ListenAddr))
	}
	if !validLogLevel(c.LogLevel) {
		errs = append(errs, fmt.Sprintf("-log-level must be one of %s, got %q", strings.Join(LogLevels, ", "), c.LogLevel))
	}
	if c.ShutdownTimeout <= 0 {
		errs = append(errs, "-shutdown-timeout must be positive")
	}
	return errs
}

func validLogLevel(s string) bool {
	for _, l := range LogLevels {
		if s == l {
			return true
		}
	}
	return false
}

// hubURLProblems validates the Hub URL. The messages never echo the value:
// the URL may carry credentials in userinfo or a token in the query, and this
// error reaches the log (TASK-001 Scope 4, AC4).
func hubURLProblems(raw string) []string {
	if raw == "" {
		return []string{EnvHubURL + " / -hub-url is required"}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return []string{"-hub-url is not a valid URL"}
	}
	var errs []string
	if u.Scheme != "http" && u.Scheme != "https" {
		errs = append(errs, "-hub-url scheme must be http or https")
	}
	if u.Host == "" {
		errs = append(errs, "-hub-url must contain a host")
	}
	return errs
}

// Summary returns the allow-listed, secret-free settings summary for the
// start-up log and GET /diag.
func (c *Agent) Summary() map[string]string {
	return map[string]string{
		"listen_addr":      c.ListenAddr,
		"log_level":        c.LogLevel,
		"shutdown_timeout": c.ShutdownTimeout.String(),
		"node_name":        c.NodeName,
		"hub_url":          RedactURL(c.HubURL),
		"interval":         c.Interval.String(),
		"hub_timeout":      c.HubTimeout.String(),
	}
}

// Summary returns the allow-listed, secret-free settings summary for the
// start-up log and GET /diag.
func (c *Hub) Summary() map[string]string {
	return map[string]string{
		"listen_addr":         c.ListenAddr,
		"log_level":           c.LogLevel,
		"shutdown_timeout":    c.ShutdownTimeout.String(),
		"max_body_bytes":      fmt.Sprint(c.MaxBodyBytes),
		"max_clock_skew":      c.MaxClockSkew.String(),
		"max_agents":          fmt.Sprint(c.MaxAgents),
		"boot_takeover_after": c.BootTakeoverAfter.String(),
		"agent_expiry":        c.AgentExpiry.String(),
	}
}

// RedactURL replaces the userinfo and the whole query of a URL with REDACTED.
// Example: http://u:p@hub:8080/?token=x -> http://REDACTED@hub:8080/?REDACTED
// A URL that cannot be parsed is replaced entirely, so nothing unexpected is
// printed.
func RedactURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "REDACTED"
	}
	if u.User != nil {
		u.User = url.User("REDACTED")
	}
	if u.RawQuery != "" {
		u.RawQuery = "REDACTED"
	}
	if u.Fragment != "" {
		u.Fragment = "REDACTED"
	}
	return u.String()
}
