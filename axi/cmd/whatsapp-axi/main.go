// Command whatsapp-axi is a hidden alias of watsagent-axi. It still works.
// It is not offered on the site, in Homebrew, or in the docs.
package main

import (
	"github.com/gehariharan/wasync/axi/internal/entry"
	"github.com/gehariharan/wasync/internal/brand"
	"github.com/gehariharan/wasync/internal/commandshim"
)

func main() {
	commandshim.Notice(brand.HiddenAxiCommand, brand.AxiCommand)
	entry.Main()
}
