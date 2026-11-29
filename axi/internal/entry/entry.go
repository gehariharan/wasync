// Package entry is the main program of watsagent-axi, shared by its command
// package and the packages of its older names.
package entry

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/gehariharan/wasync/axi/internal/brand"
	"github.com/gehariharan/wasync/axi/internal/cli"
)

// Main runs watsagent-axi with the process arguments and exits.
func Main() {
	if old := legacyName(os.Args[0]); old != "" {
		fmt.Fprintln(os.Stderr, old+" is now "+brand.AxiCommand)
	}
	args := os.Args[1:]
	if cli.FastPath(args, os.Stdout) {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	app := cli.New(os.Stdout)
	app.MCP = serveMCP
	code := app.Run(ctx, args)
	stop()
	os.Exit(code)
}

// legacyName returns the older name the program was run by, or "" when it
// was run by its current name. Installs keep the older names as aliases.
func legacyName(argv0 string) string {
	base := strings.TrimSuffix(strings.ToLower(argv0[strings.LastIndexAny(argv0, `/\`)+1:]), ".exe")
	if slices.Contains(brand.LegacyAxiCommands, base) {
		return base
	}
	return ""
}
