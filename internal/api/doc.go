// Package api is the Hub's read-only query API and the dashboard it serves
// (TASK-010, ADR-009). It exposes an http.Handler for the screen and the
// /api/v1 endpoints, and a token middleware for the paths that belong to
// other packages, such as /diag.
//
// The package takes its data through function fields on Options and never
// reaches into the store or the engine: TASK-012 converts those into the
// response types in types.go. It imports nothing else from this module
// (internal/archtest allow list).
package api
