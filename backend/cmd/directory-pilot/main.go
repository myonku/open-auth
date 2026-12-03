package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"open-auth/internal/directorypilot"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8091", "loopback address for the sample application")
	flag.Parse()
	if err := run(*listen); err != nil {
		slog.Error("directory pilot could not run", "reason", err.Error())
		os.Exit(1)
	}
}

func run(listen string) error {
	host, _, err := net.SplitHostPort(listen)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return errors.New("pilot listener must be a loopback IP")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	settings, err := mysql.ParseDSN(os.Getenv("PILOT_MYSQL_DSN"))
	if err != nil || settings.DBName == "" {
		return errors.New("PILOT_MYSQL_DSN must name the business database")
	}
	settings.ParseTime, settings.Loc = true, time.UTC
	db, err := sql.Open("mysql", settings.FormatDSN())
	if err != nil {
		return errors.New("could not open the pilot database")
	}
	defer db.Close()
	id, err := uuid.Parse(os.Getenv("PILOT_REGISTRATION_ID"))
	if err != nil {
		return errors.New("invalid PILOT_REGISTRATION_ID")
	}
	service, err := directorypilot.New(ctx, db, nil, directorypilot.Config{
		Origin: os.Getenv("PILOT_ORIGIN"), Issuer: os.Getenv("PILOT_ISSUER"), Preset: os.Getenv("PILOT_PRESET"),
		Instance: os.Getenv("PILOT_INSTANCE"), Registration: id, ClientID: os.Getenv("PILOT_CLIENT_ID"),
		ClientSecret: os.Getenv("PILOT_CLIENT_SECRET"), Credential: os.Getenv("PILOT_APPLICATION_CREDENTIAL"),
		Maintainer: os.Getenv("PILOT_MAINTAINER"), MaintainerPassword: os.Getenv("PILOT_MAINTAINER_PASSWORD"),
	})
	if err != nil {
		return errors.New("check registration, pilot schema and configuration")
	}
	safetyDone := make(chan struct{})
	directoryDone := make(chan struct{})
	go poll(ctx, safetyDone, "safety", service.SyncSafety)
	go poll(ctx, directoryDone, "directory", service.SyncDirectory)
	defer func() { stop(); <-safetyDone; <-directoryDone }()
	server := http.Server{Addr: listen, Handler: service.Handler(), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	case <-done:
		return errors.New("pilot listener stopped")
	}
}

func poll(ctx context.Context, done chan<- struct{}, name string, sync func(context.Context) error) {
	defer close(done)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		attempt, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if err := sync(attempt); err != nil && ctx.Err() == nil {
			slog.Warn("pilot synchronization delayed", "stream", name)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
