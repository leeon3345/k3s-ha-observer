package persist

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ErrInsecureDSN is returned for a connection string that does not verify the
// server's certificate and its host name. ADR-007 Security asks for
// sslmode=verify-full and "받지 않고 시작 시 거부한다": require, verify-ca, prefer,
// allow and disable all fail here.
var ErrInsecureDSN = errors.New("persist: connection string must use sslmode=verify-full")

// ErrInvalidDSN is returned for a connection string that cannot be parsed.
var ErrInvalidDSN = errors.New("persist: connection string cannot be parsed")

// errNoDSN means the DSN file does not exist: no database is configured.
var errNoDSN = errors.New("persist: no connection string file")

// readDSN reads the connection string from the mounted Secret file. A missing
// file is errNoDSN, so the Hub can run without a database (storage disabled);
// any other read error is returned as it is.
func readDSN(path string) (string, error) {
	if path == "" {
		return "", errNoDSN
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", errNoDSN
	}
	if err != nil {
		// The path is a setting, not a secret.
		return "", fmt.Errorf("read connection string file %s: %w", path, err)
	}
	dsn := strings.TrimSpace(string(b))
	if dsn == "" {
		return "", errNoDSN
	}
	return dsn, nil
}

// parseDSN parses the connection string and refuses a configuration that does
// not verify the server. allowPlain lets a test use a local PostgreSQL without
// TLS; the Hub never sets it.
//
// pgx maps sslmode=verify-full to a TLS config that checks the certificate
// chain and the host name; verify-ca and require leave InsecureSkipVerify on,
// and prefer and allow add a plaintext fallback. The check looks at that
// result rather than at the text of the string, so a PGSSLMODE in the
// environment or a different spelling cannot get around it.
func parseDSN(dsn string, allowPlain bool) (*pgx.ConnConfig, *redactor, error) {
	r := newRedactor(dsn)
	// Text in front of the scheme makes the driver read the whole string as
	// key=value pairs, which can succeed with a garbage key and hide the real
	// mistake behind a later one ("must use verify-full"). Say it first.
	if i := strings.Index(dsn, "://"); i >= 0 {
		if scheme := strings.TrimSpace(dsn[:i]); scheme != "postgres" && scheme != "postgresql" || dsn[:i] != scheme {
			return nil, r, fmt.Errorf("%w: %s", ErrInvalidDSN, describeParseFailure(dsn))
		}
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		// The driver's text quotes the whole string, with the password masked
		// but the user name and the rest as they are, and a string that does not
		// parse gives the redactor nothing to find (it learns the user and the
		// password from a parsed URL). So none of the driver's text is kept: the
		// message says what to check instead.
		return nil, r, fmt.Errorf("%w: %s", ErrInvalidDSN, describeParseFailure(dsn))
	}
	r.add(cfg.Password, cfg.User)
	if !allowPlain {
		if err := requireVerifyFull(cfg); err != nil {
			return nil, r, err
		}
		for _, fb := range cfg.Fallbacks {
			c := *cfg
			c.Host, c.Port, c.TLSConfig = fb.Host, fb.Port, fb.TLSConfig
			if err := requireVerifyFull(&c); err != nil {
				return nil, r, err
			}
		}
	}
	return cfg, r, nil
}

// describeParseFailure names what is probably wrong with a connection string
// that did not parse, without quoting any of it. The usual mistakes are text
// in front of the scheme (a "$ " copied with a shell prompt, a quote) and an
// unencoded special character in the password.
func describeParseFailure(dsn string) string {
	s := strings.TrimSpace(dsn)
	if i := strings.Index(s, "://"); i >= 0 {
		if scheme := s[:i]; scheme != "postgres" && scheme != "postgresql" {
			return "the text before :// is not postgres or postgresql (is there a leading \"$ \", a space or a quote in front of the string?)"
		}
		return "check the host and the port, and percent-encode special characters in the password (@ : / ? # & % and spaces)"
	}
	if !strings.Contains(s, "=") {
		return "the string is neither postgres://… nor postgresql://… nor key=value pairs"
	}
	return "check the key=value pairs, and quote values that hold spaces"
}

func requireVerifyFull(cfg *pgx.ConnConfig) error {
	t := cfg.TLSConfig
	if t == nil || t.InsecureSkipVerify || t.ServerName == "" {
		return ErrInsecureDSN
	}
	return nil
}

// redactor removes secrets from text. It knows the whole connection string,
// the password and the user name, each also in URL-escaped form, so a driver
// error that quotes any of them cannot reach a log, /diag or an error message
// (TASK-015 AC5). The host stays: it is what an operator needs.
type redactor struct {
	secrets []string
}

func newRedactor(dsn string) *redactor {
	r := &redactor{}
	r.add(dsn)
	if u, err := url.Parse(dsn); err == nil && u.User != nil {
		pw, _ := u.User.Password()
		r.add(pw, u.User.Username())
	}
	return r
}

func (r *redactor) add(secrets ...string) {
	for _, s := range secrets {
		if len(s) < 3 {
			continue
		}
		r.secrets = append(r.secrets, s, url.QueryEscape(s), url.PathEscape(s))
	}
}

// clean returns s with every known secret replaced by REDACTED. Longer
// secrets go first, so the whole string is replaced before its parts.
func (r *redactor) clean(s string) string {
	if r == nil {
		return s
	}
	secrets := append([]string(nil), r.secrets...)
	for i := 0; i < len(secrets); i++ {
		for j := i + 1; j < len(secrets); j++ {
			if len(secrets[j]) > len(secrets[i]) {
				secrets[i], secrets[j] = secrets[j], secrets[i]
			}
		}
	}
	for _, sec := range secrets {
		s = strings.ReplaceAll(s, sec, "REDACTED")
	}
	return s
}

// scrubbed is an error whose text has been through the redactor. It keeps the
// original for errors.Is and errors.As, so the writer can still read the
// PostgreSQL error code.
type scrubbed struct {
	msg string
	err error
}

func (e *scrubbed) Error() string { return e.msg }
func (e *scrubbed) Unwrap() error { return e.err }

func (r *redactor) scrub(err error) error {
	if err == nil {
		return nil
	}
	return &scrubbed{msg: r.clean(err.Error()), err: err}
}
