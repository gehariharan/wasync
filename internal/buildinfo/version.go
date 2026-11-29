// Package buildinfo contains version metadata injected into release binaries.
package buildinfo

import (
	"fmt"
	"runtime"

	"github.com/gehariharan/wasync/internal/brand"
)

var (
	Distribution = "standalone"
	Version      = "dev"
	Commit       = "unknown"
	BuiltAt      = "unknown"
)

func String() string {
	return fmt.Sprintf("%s %s (%s/%s; distribution %s; commit %s; built %s)", brand.Command, Version, runtime.GOOS, runtime.GOARCH, Distribution, Commit, BuiltAt)
}
