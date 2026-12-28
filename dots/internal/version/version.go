// Package version reports the build details that go-makefile sets.
package version

var (
	// Version identifies the release tag or development build.
	Version = "dev"
	// Commit identifies the source revision.
	Commit = "unknown"
	// Dirty records whether the checkout had uncommitted changes.
	Dirty = "true"
	// BuildTime records when the build ran.
	BuildTime = "unknown"
)
