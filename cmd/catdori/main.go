package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/happyaspic-byte/CatDori/internal/cli"
	"github.com/happyaspic-byte/CatDori/internal/worker"
	"github.com/happyaspic-byte/CatDori/web"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "worker-agent" {
		if err := worker.Agent(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Execute(ctx, web.Handler())
	cancel()
	os.Exit(code)
}
