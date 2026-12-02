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

	"open-auth/internal/authenticator/access"
	"open-auth/internal/authenticator/account"
	"open-auth/internal/authenticator/delivery"
	"open-auth/internal/authenticator/platform"
	"open-auth/internal/authenticator/profile"
	"open-auth/internal/config"
	"open-auth/internal/config/secret"
	"open-auth/internal/engine"
	"open-auth/internal/gateway"
	"open-auth/internal/gateway/webui"
)

const requestBudget = 3 * time.Second

func main() {
	if len(os.Args) < 2 || (os.Args[1] != "check-config" && os.Args[1] != "serve" && os.Args[1] != "initialize") {
		fmt.Fprintln(os.Stderr, "usage: open-auth {check-config|serve|initialize} [-config <path>]")
		os.Exit(2)
	}
	command := os.Args[1]
	flags := flag.NewFlagSet(command, flag.ExitOnError)
	path := flags.String("config", "config.toml", "path to the TOML configuration")
	var frontendDir string
	if command == "serve" {
		flags.StringVar(&frontendDir, "frontend", "web/frontend/dist", "frontend build directory")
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
	if err := run(settings, command, frontendDir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(settings config.Settings, command, frontendDir string) error {
	deps, err := openDependencies(settings)
	if err != nil {
		return err
	}
	defer deps.close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := deps.checkSchema(ctx); err != nil {
		return err
	}
	authority := account.Authority{DB: deps.db}
	e, err := engine.NewService(deps.db, authority, settings, deps.fingerprints)
	if err != nil {
		return fmt.Errorf("oidc.signing_keyring_ref: %w", err)
	}
	clientSecret, err := secret.ReadSecret("env:OPEN_AUTH_PLATFORM_SECRET", "platform-client-secret")
	if err != nil {
		return errors.New("OPEN_AUTH_PLATFORM_SECRET is required")
	}
	defer clear(clientSecret)
	avatars := profile.NewAvatars(deps.avatarDB)
	p := platform.New(deps.db, e, deps.fingerprints, deps.payload, settings, string(clientSecret), avatars)
	var pages *webui.Pages
	if command == "serve" {
		pages, err = webui.Open(frontendDir)
		if err != nil {
			return errors.New("frontend build directory is unavailable")
		}
	}
	if err := configurePlatform(ctx, p.Sessions); err != nil {
		return err
	}
	if err := e.CheckSigningReadiness(ctx); err != nil {
		return err
	}
	if command == "initialize" {
		fmt.Println("Platform administrator configured")
		return nil
	}
	cancel()
	deps.platform, deps.oidc = p, e
	return serve(settings, deps, access.NewGate(authority, e, deps.fingerprints), pages)
}

func serve(settings config.Settings, deps *dependencies, gate *access.Gate, pages *webui.Pages) error {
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

	mailDone := make(chan struct{})
	go func() { defer close(mailDone); deps.deliver(ctx, deps.platform.Credentials, settings.SMTP.Sender) }()
	defer func() { stop(); <-mailDone }()
	eventDone := make(chan struct{})
	go func() {
		defer close(eventDone)
		delivery.Worker{DB: deps.db}.Run(ctx, deps.platform.Applications.CloseDue)
	}()
	defer func() { stop(); <-eventDone }()
	notificationDone := make(chan struct{})
	go func() {
		defer close(notificationDone)
		deps.platform.RunNotifications(ctx)
	}()
	defer func() { stop(); <-notificationDone }()
	avatarDone := make(chan struct{})
	go func() {
		defer close(avatarDone)
		deps.reapAvatars(ctx)
	}()
	defer func() { stop(); <-avatarDone }()

	handler := gateway.Handler(settings, deps.oidc, gate, deps.platform, pages, requestBudget, func(requestCtx context.Context) bool {
		return ctx.Err() == nil && deps.ready(requestCtx) == nil && ctx.Err() == nil
	})
	server := &http.Server{
		Addr:              settings.HTTP.Listen,
		Handler:           handler,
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
