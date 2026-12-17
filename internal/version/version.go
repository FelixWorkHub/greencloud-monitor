// Package version exposes build metadata injected with -ldflags -X.
package version

import (
	"cmp"
	"fmt"
	"strings"
)

var (
	Version   = "dev"
	Commit    = "none"
	BuildDate = "unknown"
)

// Short returns the release version for settings and startup logs.
func Short() string {
	return cmp.Or(strings.TrimSpace(Version), "dev")
}

// String returns the full build information for the command line.
func String() string {
	return fmt.Sprintf("greencloud-monitor %s (commit: %s, built: %s)", Short(),
		cmp.Or(strings.TrimSpace(Commit), "none"), cmp.Or(strings.TrimSpace(BuildDate), "unknown"))
}
