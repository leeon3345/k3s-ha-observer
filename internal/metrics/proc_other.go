//go:build !linux

package metrics

// DefaultProcRoot is empty off Linux: there is no procfs to read, so node CPU
// and memory collection reports an observer error instead (ADR-003 D5). The
// deployment target is linux/arm64 (ADR-010 D3); this file exists so the
// package still builds and its pure parsers can be tested on a developer Mac
// (ADR-010 Consequences). A test may set Options.ProcRoot to a fixture
// directory on any platform.
const DefaultProcRoot = ""
