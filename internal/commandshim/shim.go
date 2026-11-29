// Package commandshim prints the new command name and then does that command's work.
package commandshim

import (
	"fmt"
	"os"

	"github.com/gehariharan/wasync/internal/brand"
)

// Notice prints the one line an old command owes the person, on stderr.
func Notice(old, next string) {
	fmt.Fprintln(os.Stderr, brand.Notice(old, next))
}
