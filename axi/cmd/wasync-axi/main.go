// Command wasync-axi is the old name of watsagent-axi. It still works.
package main

import (
	"github.com/gehariharan/wasync/axi/internal/entry"
	"github.com/gehariharan/wasync/internal/brand"
	"github.com/gehariharan/wasync/internal/commandshim"
)

func main() {
	commandshim.Notice(brand.LegacyAxiCommand, brand.AxiCommand)
	entry.Main()
}
