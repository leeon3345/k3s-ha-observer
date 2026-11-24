package persist

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeTestCA writes a self-signed CA certificate, standing in for the
// database provider's root (Supabase Root 2021 CA is not in the distroless
// bundle, so the DSN has to name it: TASK-015 P9).
func writeTestCA(t *testing.T) (string, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Provider Root CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	return p, cert
}

// TestDSNWithProviderRootCert: verify-full with sslrootcert is accepted and
// trusts exactly that file (the roots are the provider's, not the system's);
// the checks of the host name and the chain stay on.
func TestDSNWithProviderRootCert(t *testing.T) {
	t.Setenv("PGSSLMODE", "")
	ca, caCert := writeTestCA(t)
	_, otherCert := writeTestCA(t)
	cfg, _, err := parseDSN("postgres://u:pw@db.example.com:5432/postgres?sslmode=verify-full&sslrootcert="+ca, false)
	if err != nil {
		t.Fatalf("parseDSN = %v, want it accepted", err)
	}
	if cfg.TLSConfig == nil || cfg.TLSConfig.RootCAs == nil {
		t.Fatalf("no root pool from sslrootcert: %+v", cfg.TLSConfig)
	}
	if cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName != "db.example.com" {
		t.Errorf("verification is off or has no host name: skip=%v name=%q",
			cfg.TLSConfig.InsecureSkipVerify, cfg.TLSConfig.ServerName)
	}
	// The pool trusts the provider's root and nothing else: a root that is not
	// in the file does not verify against it.
	if _, err := caCert.Verify(x509.VerifyOptions{Roots: cfg.TLSConfig.RootCAs}); err != nil {
		t.Errorf("the provider root does not verify against the pool: %v", err)
	}
	if _, err := otherCert.Verify(x509.VerifyOptions{Roots: cfg.TLSConfig.RootCAs}); err == nil {
		t.Error("a certificate that is not in the file verifies against the pool")
	}
}

// TestDSNRootCertMissingFileRefusesToStart: a DSN that names a CA file the Pod
// does not have (the ConfigMap is not mounted) is refused at start, loudly,
// rather than connecting without the check.
func TestDSNRootCertMissingFileRefusesToStart(t *testing.T) {
	t.Setenv("PGSSLMODE", "")
	_, _, err := parseDSN("postgres://u:pw-not-shown@db.example.com/postgres?sslmode=verify-full&sslrootcert=/etc/observer/db-ca/absent.crt", false)
	if !errors.Is(err, ErrInvalidDSN) {
		t.Fatalf("parseDSN = %v, want ErrInvalidDSN", err)
	}
	if strings.Contains(err.Error(), "pw-not-shown") {
		t.Errorf("the error holds the password: %v", err)
	}
}

// TestRootCertDoesNotWeakenTheMode: sslrootcert with a mode that does not
// verify the host name is still refused.
func TestRootCertDoesNotWeakenTheMode(t *testing.T) {
	t.Setenv("PGSSLMODE", "")
	ca, _ := writeTestCA(t)
	for _, mode := range []string{"require", "verify-ca", "prefer", "disable"} {
		_, _, err := parseDSN("postgres://u:pw@db.example.com/postgres?sslmode="+mode+"&sslrootcert="+ca, false)
		if !errors.Is(err, ErrInsecureDSN) {
			t.Errorf("sslmode=%s with a root cert: %v, want ErrInsecureDSN", mode, err)
		}
	}
}
