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
	if err := serve(settings.HTTP.Listen); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func serve(address string) error {
	mux := http.NewServeMux()
	gateway.RegisterIntegrationDocs(mux)
	server := &http.Server{
		Addr:              address,
		Handler:           mux,
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       3 * time.Second,
		WriteTimeout:      3 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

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
