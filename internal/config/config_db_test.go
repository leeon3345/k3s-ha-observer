package config

import (
	"strings"
	"testing"
)

// TestHubDBDSNFile covers the TASK-015 setting: the default is the path
// deploy/40 mounts, the environment and the flag override it, and an empty
// value is allowed (no database).
func TestHubDBDSNFile(t *testing.T) {
	c, err := LoadHub(nil, noEnv())
	if err != nil {
		t.Fatalf("LoadHub() = %v", err)
	}
	if c.DBDSNFile != "/etc/observer/db/dsn" {
		t.Errorf("DBDSNFile = %q, want /etc/observer/db/dsn", c.DBDSNFile)
	}

	c, err = LoadHub([]string{"-db-dsn-file", "/flag/dsn"}, env(map[string]string{EnvDBDSNFile: "/env/dsn"}))
	if err != nil || c.DBDSNFile != "/flag/dsn" {
		t.Errorf("flag over env: %q, %v", c.DBDSNFile, err)
	}
	c, err = LoadHub(nil, env(map[string]string{EnvDBDSNFile: "/env/dsn"}))
	if err != nil || c.DBDSNFile != "/env/dsn" {
		t.Errorf("env over default: %q, %v", c.DBDSNFile, err)
	}
	c, err = LoadHub([]string{"-db-dsn-file", ""}, noEnv())
	if err != nil || c.DBDSNFile != "" {
		t.Errorf("an empty path should mean no database: %q, %v", c.DBDSNFile, err)
	}
}

// TestHubSummaryHoldsNoDSN: the setting is a path, and the summary (start-up
// log and /diag) does not repeat it, so nothing that names the Secret's content
// can get into it by a later edit.
func TestHubSummaryHoldsNoDSN(t *testing.T) {
	c, err := LoadHub(nil, env(map[string]string{EnvDBDSNFile: "/etc/observer/db/dsn"}))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range c.Summary() {
		if strings.Contains(k, "dsn") || strings.Contains(v, "/db/dsn") || strings.Contains(v, "postgres") {
			t.Errorf("summary %s=%q mentions the database setting", k, v)
		}
	}
}
