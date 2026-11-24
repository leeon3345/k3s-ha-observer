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
	"net/netip"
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

	// TASK-012. The names are the contract deploy/40 and deploy/50 already
	// offer; OBSERVER_MAX_BODY_BYTES is read by both binaries so the Agent's
	// size check and the Hub's 413 limit cannot drift apart.
	EnvQueryListenAddr    = "OBSERVER_QUERY_LISTEN_ADDR"
	EnvDashboardTokenFile = "OBSERVER_DASHBOARD_TOKEN_FILE"
	// EnvDBDSNFile is the mounted file holding the database connection string
	// (TASK-015, ADR-007). The name is the one deploy/40 already sets.
	EnvDBDSNFile       = "OBSERVER_DB_DSN_FILE"
	EnvTargetNamespace = "OBSERVER_TARGET_NAMESPACE"
	EnvHubTokenFile    = "OBSERVER_HUB_TOKEN_FILE"
	EnvHostIP          = "OBSERVER_HOST_IP"
	EnvBufferCapacity  = "OBSERVER_BUFFER_CAPACITY"

	// TASK-014. EnvMode picks what the agent binary runs; the default is the
	// per-node Agent, and "conntrack" is the collector of ADR-011 D5.
	EnvMode = "OBSERVER_MODE"
	// EnvConntrackInterval is the collector's dump period; EnvConntrackNets
	// lists the networks an entry must touch to be kept (ADR-011 D1);
	// EnvMaxFlowBodyBytes is read by the collector and the Hub alike so the
	// collector's size check and the Hub's 413 limit cannot drift apart, the
	// same arrangement as OBSERVER_MAX_BODY_BYTES.
	EnvConntrackInterval = "OBSERVER_CONNTRACK_INTERVAL"
	EnvConntrackNets     = "OBSERVER_CONNTRACK_NETS"
	EnvMaxFlowBodyBytes  = "OBSERVER_MAX_FLOW_BODY_BYTES"
	// EnvCollectorStale is how long the Hub waits for a flow batch before it
	// shows a node's collector as stopped (TASK-014 Q3).
	EnvCollectorStale = "OBSERVER_COLLECTOR_STALE_AFTER"

	// Set by kubelet in every Pod, not by this project's manifests.
	EnvKubeHost = "KUBERNETES_SERVICE_HOST"
	EnvKubePort = "KUBERNETES_SERVICE_PORT"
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

	// DefaultQueryListenAddr is the query port of ADR-009 D5, kept apart from
	// the collection port so a NetworkPolicy can treat them differently.
	DefaultQueryListenAddr = ":8090"
	// DefaultDashboardTokenFile is where deploy/40 mounts the read-only
	// dashboard token Secret.
	DefaultDashboardTokenFile = "/etc/observer/dashboard/token"
	// DefaultDBDSNFile is where deploy/40 mounts the optional observer-db
	// Secret. The Secret is optional, so the file may not exist: that is
	// "storage disabled", not an error.
	DefaultDBDSNFile = "/etc/observer/db/dsn"
	// DefaultTargetNamespace mirrors targets.DefaultNamespace: config may not
	// import it (internal/archtest), and the value is a setting rather than a
	// code path because the Namespace has moved once already (baseline §2.1).
	DefaultTargetNamespace = "online-boutique"
	// DefaultBufferCapacity mirrors agent.DefaultBufferCapacity (ADR-001 승인
	// 항목 3). MaxBufferCapacity bounds the setting: a ring of a thousand
	// batches is a day of backlog, and a typo of a few more digits would only
	// be memory.
	DefaultBufferCapacity = 12
	MaxBufferCapacity     = 1024
)

// The values of the Agent's -mode (ADR-011 D5: one binary, a mode for the
// conntrack collector).
const (
	ModeAgent     = "agent"
	ModeConntrack = "conntrack"
)

// Defaults of TASK-014. The networks are this cluster's Pod and Service CIDRs
// (baseline §2.1); the node network is added by the manifest, because the
// node addresses are not something this package can know.
const (
	DefaultConntrackInterval = 10 * time.Second
	DefaultConntrackNets     = "10.42.0.0/16,10.43.0.0/16"
	// DefaultCollectorStale is three missed 10 s dumps (Q3).
	DefaultCollectorStale = 30 * time.Second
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
	// HubTokenFile is the projected Hub-audience token (ADR-008 D4). Empty
	// sends no Authorization header; only the path is kept here, never the
	// token.
	HubTokenFile string
	// HostIP is this node's address, from the downward API, used to reach the
	// kubelet on this node (ADR-003 D1).
	HostIP         string
	BufferCapacity int
	// MaxBodyBytes is the same OBSERVER_MAX_BODY_BYTES the Hub reads.
	MaxBodyBytes int64
	// Mode is ModeAgent or ModeConntrack. Once is the diagnostic form of the
	// conntrack mode: dump once, print counts, exit (TASK-014 Scope 1).
	Mode string
	Once bool
	// The conntrack collector's settings (ModeConntrack, TASK-014).
	ConntrackInterval time.Duration
	ConntrackNets     []netip.Prefix
	// MaxFlowBodyBytes is the same OBSERVER_MAX_FLOW_BODY_BYTES the Hub reads.
	MaxFlowBodyBytes int64
}

// Hub holds the Hub settings.
type Hub struct {
	Common
	// QueryListenAddr is the query port: the dashboard, /api/v1/*, /diag and
	// the health endpoints (ADR-009 D5). ListenAddr is the collection port.
	QueryListenAddr string
	// DashboardTokenFile is the mounted token Secret. Only the path is kept.
	DashboardTokenFile string
	// DBDSNFile is the mounted file with the database connection string
	// (TASK-015). Only the path is kept, here and in Summary: the string
	// carries a password and is read by internal/persist alone. A missing file
	// or an empty path means no database; the Hub then keeps its state in
	// memory (ADR-007 U1, "storage disabled").
	DBDSNFile string
	// TargetNamespace is the observed Namespace.
	TargetNamespace string
	// KubeHost and KubePort are the API server's address, read from the
	// KUBERNETES_SERVICE_HOST and KUBERNETES_SERVICE_PORT variables kubelet
	// sets in every Pod (ADR-004 D1: an address, so a DNS failure cannot stop
	// the Hub from reading the API). They are not flags and not in Summary.
	// They may be empty here; the Hub refuses to start without them.
	KubeHost          string
	KubePort          string
	MaxBodyBytes      int64
	MaxClockSkew      time.Duration
	MaxAgents         int
	BootTakeoverAfter time.Duration
	AgentExpiry       time.Duration
	// MaxFlowBodyBytes is the flow path's body limit, the same
	// OBSERVER_MAX_FLOW_BODY_BYTES the collector reads. CollectorStale is how
	// long a collector may be silent before it is shown as stopped
	// (TASK-014 Q3).
	MaxFlowBodyBytes int64
	CollectorStale   time.Duration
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
	fs.StringVar(&c.HubTokenFile, "hub-token-file", l.str(EnvHubTokenFile, ""), "projected Hub-audience token file; empty sends no Authorization header")
	fs.StringVar(&c.HostIP, "host-ip", l.str(EnvHostIP, ""), "this node's address, used to reach its kubelet (required)")
	fs.IntVar(&c.BufferCapacity, "buffer-capacity", l.intval(EnvBufferCapacity, DefaultBufferCapacity), "batches held while the Hub is unreachable")
	fs.Int64Var(&c.MaxBodyBytes, "max-body-bytes", l.int64val(EnvMaxBodyBytes, DefaultMaxBodyBytes), "largest batch body, the same limit the Hub enforces")
	fs.StringVar(&c.Mode, "mode", l.str(EnvMode, ModeAgent), "what to run: agent or conntrack")
	fs.BoolVar(&c.Once, "once", false, "with -mode=conntrack: dump once, print counts only, exit")
	fs.DurationVar(&c.ConntrackInterval, "conntrack-interval", l.duration(EnvConntrackInterval, DefaultConntrackInterval), "with -mode=conntrack: dump period")
	nets := fs.String("conntrack-nets", l.str(EnvConntrackNets, DefaultConntrackNets), "with -mode=conntrack: comma-separated CIDRs an entry must touch to be kept")
	fs.Int64Var(&c.MaxFlowBodyBytes, "max-flow-body-bytes", l.int64val(EnvMaxFlowBodyBytes, int64(wire.MaxFlowBodyBytes)), "with -mode=conntrack: largest flow batch body, the same limit the Hub enforces")

	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if len(fs.Args()) > 0 {
		return nil, fmt.Errorf("%w: unexpected arguments: %v", ErrInvalid, fs.Args())
	}
	errs := l.errs
	errs = append(errs, c.Common.problems()...)
	switch c.Mode {
	case ModeAgent:
		if c.Once {
			errs = append(errs, "-once is only for -mode=conntrack")
		}
	case ModeConntrack:
		if c.Once {
			// The diagnostic dump talks to no Hub and needs no identity, so
			// none of the Agent's own settings is required.
			if len(errs) > 0 {
				return nil, fmt.Errorf("%w: %s", ErrInvalid, strings.Join(errs, "; "))
			}
			return c, nil
		}
	default:
		errs = append(errs, fmt.Sprintf("-mode must be %q or %q", ModeAgent, ModeConntrack))
	}
	if c.NodeName == "" {
		errs = append(errs, EnvNodeName+" / -node-name is required")
	} else if !wire.ValidAgentID(c.NodeName) {
		errs = append(errs, "-node-name must be 1-253 characters of lowercase letters, digits, '-' or '.'")
	}
	errs = append(errs, hubURLProblems(c.HubURL)...)
	if c.HubTimeout <= 0 {
		errs = append(errs, "-hub-timeout must be positive")
	}
	if c.Mode == ModeConntrack {
		// The collector has its own period; the Agent's -interval and buffer
		// do not apply to it.
		if c.ConntrackInterval <= 0 {
			errs = append(errs, "-conntrack-interval must be positive")
		}
		if c.HubTimeout > 0 && c.ConntrackInterval > 0 && c.HubTimeout >= c.ConntrackInterval {
			errs = append(errs, "-hub-timeout must be below -conntrack-interval")
		}
		parsed, problems := parseNets(*nets)
		c.ConntrackNets = parsed
		errs = append(errs, problems...)
		if c.MaxFlowBodyBytes <= 0 {
			errs = append(errs, "-max-flow-body-bytes must be positive")
		}
	} else {
		if c.Interval <= 0 {
			errs = append(errs, "-interval must be positive")
		}
		if c.HubTimeout > 0 && c.Interval > 0 && c.HubTimeout >= c.Interval {
			errs = append(errs, "-hub-timeout must be below -interval")
		}
	}
	if c.HostIP == "" {
		// Only the Agent reaches this node's kubelet; the collector reads the
		// kernel and needs no host address.
		if c.Mode == ModeAgent {
			errs = append(errs, EnvHostIP+" / -host-ip is required")
		}
	} else if net.ParseIP(c.HostIP) == nil {
		errs = append(errs, "-host-ip must be an IP address")
	}
	if c.Mode == ModeAgent {
		if c.BufferCapacity < 1 || c.BufferCapacity > MaxBufferCapacity {
			errs = append(errs, fmt.Sprintf("-buffer-capacity must be between 1 and %d", MaxBufferCapacity))
		}
		if c.MaxBodyBytes <= 0 {
			errs = append(errs, "-max-body-bytes must be positive")
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, strings.Join(errs, "; "))
	}
	return c, nil
}

// parseNets reads a comma-separated CIDR list. Each problem is reported
// without echoing more than the offending element's position, since the value
// is a setting, not a secret, but a long list is not worth repeating.
func parseNets(list string) ([]netip.Prefix, []string) {
	var out []netip.Prefix
	var problems []string
	for i, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			problems = append(problems, fmt.Sprintf("-conntrack-nets element %d is not a CIDR", i+1))
			continue
		}
		out = append(out, p.Masked())
	}
	if len(out) == 0 && len(problems) == 0 {
		problems = append(problems, "-conntrack-nets needs at least one CIDR")
	}
	return out, problems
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
	fs.StringVar(&c.QueryListenAddr, "query-listen", l.str(EnvQueryListenAddr, DefaultQueryListenAddr), "address to serve the dashboard, the query API and /diag on")
	fs.StringVar(&c.DashboardTokenFile, "dashboard-token-file", l.str(EnvDashboardTokenFile, DefaultDashboardTokenFile), "mounted read-only dashboard token file")
	fs.StringVar(&c.DBDSNFile, "db-dsn-file", l.str(EnvDBDSNFile, DefaultDBDSNFile), "mounted file with the database connection string; absent means no database")
	fs.StringVar(&c.TargetNamespace, "target-namespace", l.str(EnvTargetNamespace, DefaultTargetNamespace), "Namespace whose Services are probed")
	fs.Int64Var(&c.MaxBodyBytes, "max-body-bytes", l.int64val(EnvMaxBodyBytes, DefaultMaxBodyBytes), "largest accepted request body")
	fs.DurationVar(&c.MaxClockSkew, "max-clock-skew", l.duration(EnvMaxClockSkew, DefaultMaxClockSkew), "how far into the future an Agent clock may be")
	fs.IntVar(&c.MaxAgents, "max-agents", l.intval(EnvMaxAgents, DefaultMaxAgents), "largest number of agents held in memory")
	fs.DurationVar(&c.BootTakeoverAfter, "boot-takeover-after", l.duration(EnvBootTakeoverAfter, DefaultBootTakeoverAfter), "silence after which another boot may take over the current one")
	fs.DurationVar(&c.AgentExpiry, "agent-expiry", l.duration(EnvAgentExpiry, DefaultAgentExpiry), "silence after which a table entry may be evicted to make room")
	fs.Int64Var(&c.MaxFlowBodyBytes, "max-flow-body-bytes", l.int64val(EnvMaxFlowBodyBytes, int64(wire.MaxFlowBodyBytes)), "largest accepted flow batch body, the same limit the collector sizes for")
	fs.DurationVar(&c.CollectorStale, "collector-stale-after", l.duration(EnvCollectorStale, DefaultCollectorStale), "silence after which a node's conntrack collector is shown as stopped")

	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if len(fs.Args()) > 0 {
		return nil, fmt.Errorf("%w: unexpected arguments: %v", ErrInvalid, fs.Args())
	}
	c.KubeHost = strings.TrimSpace(getenv(EnvKubeHost))
	c.KubePort = strings.TrimSpace(getenv(EnvKubePort))
	errs := l.errs
	errs = append(errs, c.Common.problems()...)
	if _, port, err := net.SplitHostPort(c.QueryListenAddr); err != nil {
		errs = append(errs, fmt.Sprintf("-query-listen must be host:port, got %q", c.QueryListenAddr))
	} else if c.QueryListenAddr == c.ListenAddr && port != "0" {
		// Port 0 asks for any free port, so two of them do not collide.
		errs = append(errs, "-query-listen must differ from -listen: the two ports carry different trust (ADR-009 D5)")
	}
	if c.DashboardTokenFile == "" {
		errs = append(errs, "-dashboard-token-file must not be empty")
	}
	if !validNamespace(c.TargetNamespace) {
		errs = append(errs, "-target-namespace must be a Kubernetes Namespace name")
	}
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
	if c.MaxFlowBodyBytes <= 0 {
		errs = append(errs, "-max-flow-body-bytes must be positive")
	}
	if c.CollectorStale <= 0 {
		errs = append(errs, "-collector-stale-after must be positive")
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

// validNamespace reports whether s is a DNS-1123 label, which is what a
// Kubernetes Namespace name is.
func validNamespace(s string) bool {
	if s == "" || len(s) > 63 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-' && i > 0 && i < len(s)-1:
		default:
			return false
		}
	}
	return true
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
		// The token file's path is a setting; its content is never read here.
		"hub_token_file":  c.HubTokenFile,
		"host_ip":         c.HostIP,
		"buffer_capacity": fmt.Sprint(c.BufferCapacity),
		"max_body_bytes":  fmt.Sprint(c.MaxBodyBytes),
	}
}

// Summary returns the allow-listed, secret-free settings summary for the
// start-up log and GET /diag.
func (c *Hub) Summary() map[string]string {
	return map[string]string{
		"listen_addr":          c.ListenAddr,
		"query_listen_addr":    c.QueryListenAddr,
		"dashboard_token_file": c.DashboardTokenFile,
		"target_namespace":     c.TargetNamespace,
		"log_level":            c.LogLevel,
		"shutdown_timeout":     c.ShutdownTimeout.String(),
		"max_body_bytes":       fmt.Sprint(c.MaxBodyBytes),
		"max_clock_skew":       c.MaxClockSkew.String(),
		"max_agents":           fmt.Sprint(c.MaxAgents),
		"boot_takeover_after":  c.BootTakeoverAfter.String(),
		"agent_expiry":         c.AgentExpiry.String(),
		"max_flow_body_bytes":  fmt.Sprint(c.MaxFlowBodyBytes),
		"collector_stale":      c.CollectorStale.String(),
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
