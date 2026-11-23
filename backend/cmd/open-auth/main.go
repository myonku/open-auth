package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"open-auth/internal/authenticator"
	"open-auth/internal/config"
	"open-auth/internal/engine"
	"open-auth/internal/gateway"
)

const requestBudget = 3 * time.Second

func main() {
	if len(os.Args) < 2 || (os.Args[1] != "check-config" && os.Args[1] != "serve" && os.Args[1] != "seed-m1" && os.Args[1] != "initialize") {
		fmt.Fprintln(os.Stderr, "usage: open-auth {check-config|serve|initialize|seed-m1} [-config <path>]")
		os.Exit(2)
	}
	command := os.Args[1]
	flags := flag.NewFlagSet(command, flag.ExitOnError)
	path := flags.String("config", "config.toml", "path to the TOML configuration")
	m1 := false
	frontendDir := ""
	if command == "serve" {
		flags.StringVar(&frontendDir, "frontend", "web/frontend/dist", "frontend build directory")
		flags.BoolVar(&m1, "m1", false, "enable the loopback-only M1 fixture routes")
	}
	callbackOrigin := "http://127.0.0.1:19090"
	if command == "seed-m1" {
		flags.StringVar(&callbackOrigin, "callback-origin", callbackOrigin, "browser callback origin for the M1 fixture applications")
	}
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
	if err := run(settings, command, m1, callbackOrigin, frontendDir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(settings config.Settings, command string, m1 bool, callbackOrigin, frontendDir string) error {
	if m1 || command == "seed-m1" {
		host, _, _ := net.SplitHostPort(settings.HTTP.Listen)
		if settings.Environment == "production" || !net.ParseIP(host).IsLoopback() {
			return errors.New("M1 fixtures require a development or test environment and a loopback listener")
		}
	}
	deps, err := openDependencies(settings, true)
	if err != nil {
		return err
	}
	defer deps.close()
	authority := authenticator.Authority{DB: deps.db}
	e, err := engine.NewService(deps.db, authority, settings, deps.fingerprints)
	if err != nil {
		return fmt.Errorf("oidc.signing_keyring_ref: %w", err)
	}
	gate := authenticator.NewGate(authority, e, deps.fingerprints)
	if command == "seed-m1" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := deps.checkSchema(ctx); err != nil {
			return err
		}
		err := gate.SeedFixture(ctx, settings, callbackOrigin, authenticator.FixtureSecrets{
			Password: os.Getenv("OPEN_AUTH_M1_PASSWORD"), PlatformSecret: os.Getenv("OPEN_AUTH_M1_PLATFORM_SECRET"),
			ASecret: os.Getenv("OPEN_AUTH_M1_A_SECRET"), BSecret: os.Getenv("OPEN_AUTH_M1_B_SECRET"),
			ACredential: os.Getenv("OPEN_AUTH_M1_A_CREDENTIAL"), BCredential: os.Getenv("OPEN_AUTH_M1_B_CREDENTIAL"),
		})
		if err != nil {
			return errors.New("could not seed M1 fixture; check the fixture inputs and use a fresh M1 schema")
		}
		fmt.Println("M1 fixture seeded")
		return nil
	}
	deps.oidc = e
	var frontend *gateway.Frontend
	if !m1 {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := deps.checkSchema(ctx); err != nil {
			return err
		}
		secret, err := config.ReadSecret("env:OPEN_AUTH_PLATFORM_SECRET", "platform-client-secret")
		if err != nil {
			return errors.New("OPEN_AUTH_PLATFORM_SECRET is required")
		}
		defer clear(secret)
		deps.platform = authenticator.NewPlatform(deps.db, e, deps.fingerprints, deps.payload, settings, string(secret))
		if command == "serve" {
			frontend, err = gateway.OpenFrontend(frontendDir)
			if err != nil {
				return errors.New("frontend build directory is unavailable")
			}
		}
		if err := configurePlatform(ctx, deps.platform); err != nil {
			return err
		}
		if err := e.CheckSigningReadiness(ctx); err != nil {
			return err
		}
		if command == "initialize" {
			fmt.Println("Platform administrator configured")
			return nil
		}
	}
	return serve(settings, deps, e, gate, frontend)
}

func serve(settings config.Settings, deps *dependencies, e *engine.Service, gate *authenticator.Gate, frontend *gateway.Frontend) error {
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
	gateway.RegisterOIDC(mux, settings.OIDC.Issuer, e, gate, requestBudget, frontend)
	if deps.platform != nil {
		gateway.RegisterPlatform(mux, settings, e, gate, deps.platform, requestBudget)
		frontend.Register(mux)
		mailDone := make(chan struct{})
		go func() { defer close(mailDone); deps.deliver(ctx, deps.platform, settings.SMTP.Sender) }()
		defer func() { stop(); <-mailDone }()
	}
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
