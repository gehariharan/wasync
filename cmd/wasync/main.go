package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/gehariharan/wasync/internal/brand"
	"github.com/gehariharan/wasync/internal/cli"
	"github.com/gehariharan/wasync/internal/commandshim"
)

func main() {
	commandshim.Notice(brand.LegacyCommand, brand.Command)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := cli.New().Run(ctx, os.Args[1:])
	stop()
	if err != nil {
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, "Cancelled.")
			os.Exit(130)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			fmt.Fprintln(os.Stderr, "Command timed out; retry or increase --timeout.")
			os.Exit(1)
		}
		var reported *cli.ReportedError
		if errors.As(err, &reported) {
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, brand.Command+":", err)
		os.Exit(1)
	}
}
