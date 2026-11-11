// Package buildinfo carries the build-time identity of the binary.
package buildinfo

import "runtime"

// Version and GitSHA are injected at build time with
//
//	-ldflags "-X github.com/leeon3345/k3s-ha-observer/internal/buildinfo.Version=sha-abc1234
//	          -X github.com/leeon3345/k3s-ha-observer/internal/buildinfo.GitSHA=<40 hex>"
//
// A build without injection reports the defaults below (ADR-010 D3, TASK-001 Scope 3).
var (
	Version = "dev"
	GitSHA  = "unknown"
)

// GoVersion reports the Go toolchain version this binary was built with.
func GoVersion() string { return runtime.Version() }
