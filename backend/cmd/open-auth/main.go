package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"open-auth/internal/config"
	"open-auth/internal/gateway"
)

const requestBudget = 3 * time.Second

func main() {
	if len(os.Args) < 2 || (os.Args[1] != "check-config" && os.Args[1] != "serve") {
		fmt.Fprintln(os.Stderr, "usage: open-auth {check-config|serve} [-config <path>]")
		os.Exit(2)
	}
	command := os.Args[1]
	flags := flag.NewFlagSet(command, flag.ExitOnError)
	path := flags.String("config", "config.toml", "path to the TOML configuration")
	flags.Parse(os.Args[2:])
	if flags.NArg() != 0 {
		flags.Usage()
		os.Exit(2)
	}
	settings, err := config.Load(*path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if command == "check-config" {
		fmt.Println("configuration valid")
		return
	}
	if err := serve(settings); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func serve(settings config.Settings) error {
	deps, err := openDependencies(settings)
	if err != nil {
		return err
	}
	defer deps.close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	monitorCtx, cancelMonitor := context.WithCancel(ctx)
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		deps.monitor(monitorCtx)
	}()
	defer func() {
		stop()
		cancelMonitor()
		<-monitorDone
	}()

	mux := http.NewServeMux()
	gateway.RegisterIntegrationDocs(mux)
	gateway.RegisterHealth(mux, requestBudget, func(requestCtx context.Context) bool {
		return ctx.Err() == nil && deps.ready(requestCtx) == nil && ctx.Err() == nil
	})
	server := &http.Server{
		Addr:              settings.HTTP.Listen,
		Handler:           mux,
		ReadHeaderTimeout: requestBudget,
		ReadTimeout:       requestBudget,
		WriteTimeout:      2 * requestBudget,
		IdleTimeout:       60 * time.Second,
	}

	listenDone := make(chan error, 1)
	go func() {
		listenDone <- server.ListenAndServe()
	}()
	select {
	case err := <-listenDone:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-listenDone; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
