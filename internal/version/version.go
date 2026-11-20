// Package version holds build metadata injected at link time.
package version

// These are overridden with -ldflags "-X ..." by the Makefile.
var (
	Version = "0.0.0-dev"
	Commit  = "unknown"
)

// Name is the product name. It is a placeholder and kept in one place so a
// rename only touches this constant (plus module path and docs).
const Name = "freeRaid"
