package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"clashctl/internal/cli"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	root := cli.NewRootCmd(os.Stdout, os.Stderr, nil)
	if err := root.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "clashctl: %v\n", err)
		os.Exit(1)
	}
}
