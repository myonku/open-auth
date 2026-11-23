package main

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/smtp"
	"time"

	"github.com/go-sql-driver/mysql"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"open-auth/internal/authenticator"
	"open-auth/internal/config"
	"open-auth/internal/engine"
)

const schemaBaseline = 3

type dependencies struct {
	db           *sql.DB
	mongo        *mongo.Client
	avatarDB     *mongo.Database
	signing      engine.SigningReadiness
	fingerprints config.Fingerprints
	production   bool
	platform     *authenticator.Platform
	payload      config.PayloadCipher
	oidc         *engine.Service
	smtp         mailProbe
}

func openDependencies(c config.Settings, m1 bool) (*dependencies, error) {
	production := c.Environment == "production"
	var signing engine.SigningReadiness
	if !m1 {
		var err error
		signing, err = engine.CheckSigningConfiguration(c.OIDC.SigningKeyringRef)
		if err != nil {
			return nil, fmt.Errorf("oidc.signing_keyring_ref: %w", err)
		}
	}
	fingerprints, err := config.ReadFingerprints(c.Secrets.FingerprintKeyringRef)
	if err != nil {
		return nil, fmt.Errorf("secrets.fingerprint_keyring_ref: %w", err)
	}
	envelopeKey, err := config.ReadBase64Key(c.Secrets.EnvelopeKeyRef, "mail-envelope-key")
	if err != nil {
		return nil, fmt.Errorf("secrets.envelope_key_ref: %w", err)
	}
	payload, err := config.NewPayloadCipher(envelopeKey)
	clear(envelopeKey)
	if err != nil {
		return nil, err
	}
	mail, err := newMailProbe(c)
	if err != nil {
		return nil, err
	}
	db, err := openMySQL(c, production)
	if err != nil {
		return nil, err
	}
	avatars, err := openMongo(c, production)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &dependencies{
		db: db, mongo: avatars, avatarDB: avatars.Database(c.Mongo.Database),
		signing: signing, fingerprints: fingerprints, production: production, smtp: mail, payload: payload,
	}, nil
}

func openMySQL(c config.Settings, production bool) (*sql.DB, error) {
	secret, err := config.ReadSecret(c.Database.DSNRef, "mysql-dsn")
	if err != nil {
		return nil, fmt.Errorf("database.dsn_ref: %w", err)
	}
	defer clear(secret)
	settings, err := mysql.ParseDSN(string(secret))
	if err != nil || settings.DBName == "" || settings.User == "" {
		return nil, errors.New("database.dsn_ref: invalid MySQL DSN or missing user/database")
	}
	if production && settings.Net != "unix" && (settings.TLS == nil || settings.TLS.InsecureSkipVerify || settings.AllowFallbackToPlaintext) {
		return nil, errors.New("database.dsn_ref: production TCP requires verified TLS")
	}
	if settings.MultiStatements {
		return nil, errors.New("database.dsn_ref: multiStatements must be disabled")
	}
	settings.Timeout = requestBudget
	settings.ParseTime = true
	settings.Loc = time.UTC
	if settings.Params == nil {
		settings.Params = make(map[string]string)
	}
	settings.Params["time_zone"] = "'+00:00'"
	connector, err := mysql.NewConnector(settings)
	if err != nil {
		return nil, errors.New("database.dsn_ref: invalid MySQL connection settings")
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(c.Database.MaxConns)
	db.SetMaxIdleConns(c.Database.MaxConns)
	db.SetConnMaxIdleTime(5 * time.Minute)
	return db, nil
}

func openMongo(c config.Settings, production bool) (*mongo.Client, error) {
	secret, err := config.ReadSecret(c.Mongo.URIRef, "mongo-uri")
	if err != nil {
		return nil, fmt.Errorf("mongo.uri_ref: %w", err)
	}
	defer clear(secret)
	settings := options.Client().ApplyURI(string(secret))
	if err := settings.Validate(); err != nil {
		return nil, errors.New("mongo.uri_ref: invalid MongoDB URI")
	}
	if production && (settings.Auth == nil || settings.TLSConfig == nil || settings.TLSConfig.InsecureSkipVerify) {
		return nil, errors.New("mongo.uri_ref: production requires authentication and verified TLS")
	}
	client, err := mongo.Connect(settings)
	if err != nil {
		return nil, errors.New("mongo.uri_ref: invalid MongoDB connection settings")
	}
	return client, nil
}

func (d *dependencies) ready(ctx context.Context) error {
	if err := d.checkSchema(ctx); err != nil {
		return err
	}
	if d.oidc != nil {
		if err := d.oidc.CheckSigningReadiness(ctx); err != nil {
			return err
		}
		if d.platform != nil {
			return d.platform.CheckReady(ctx)
		}
		return nil
	}
	if err := d.signing.Check(ctx, d.db, d.production); err != nil {
		return err
	}
	if d.production {
		return authenticator.CheckInitialization(ctx, d.db)
	}
	return nil
}

func (d *dependencies) checkSchema(ctx context.Context) error {
	var version int
	if err := d.db.QueryRowContext(ctx, "SELECT baseline_version FROM schema_baseline WHERE singleton = 1").Scan(&version); err != nil {
		return errors.New("MySQL or schema baseline is unavailable")
	}
	if version != schemaBaseline {
		return errors.New("unexpected MySQL schema baseline version")
	}
	return nil
}

func (d *dependencies) close() {
	ctx, cancel := context.WithTimeout(context.Background(), requestBudget)
	defer cancel()
	d.mongo.Disconnect(ctx)
	d.db.Close()
}

func (d *dependencies) monitor(ctx context.Context) {
	checks := []struct {
		name     string
		check    func(context.Context) error
		previous string
	}{
		{name: "readiness", check: d.ready},
		{name: "mongo", check: d.checkAvatars},
		{name: "smtp", check: d.smtp.check},
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		for i := range checks {
			probe := &checks[i]
			checkCtx, cancel := context.WithTimeout(ctx, requestBudget)
			err := probe.check(checkCtx)
			cancel()
			if ctx.Err() != nil {
				return
			}
			state := "available"
			if err != nil {
				state = "unavailable"
				if probe.name == "readiness" {
					state = err.Error() // Only local, fixed diagnostic messages.
				}
			}
			if state != probe.previous {
				if err != nil {
					slog.Warn("dependency check", "component", probe.name, "result", state)
				} else {
					slog.Info("dependency check", "component", probe.name, "result", state)
				}
				probe.previous = state
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *dependencies) checkAvatars(ctx context.Context) error {
	const collection = "avatar_blob"
	filter := bson.D{{Key: "name", Value: collection}, {Key: "type", Value: "collection"}}
	names, err := d.avatarDB.ListCollectionNames(ctx, filter, options.ListCollections().SetAuthorizedCollections(true))
	if err != nil || len(names) != 1 || names[0] != collection {
		return errors.New("MongoDB avatar collection is unavailable")
	}
	return nil
}

type mailProbe struct {
	endpoint   string
	requireTLS bool
	username   string
	password   string
}

func newMailProbe(c config.Settings) (mailProbe, error) {
	probe := mailProbe{endpoint: c.SMTP.Endpoint, requireTLS: c.SMTP.RequireTLS}
	if c.SMTP.AuthRef == "" {
		return probe, nil
	}
	data, err := config.ReadSecret(c.SMTP.AuthRef, "smtp-auth")
	if err != nil {
		return mailProbe{}, fmt.Errorf("smtp.auth_ref: %w", err)
	}
	defer clear(data)
	var auth struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(data, &auth, json.RejectUnknownMembers(true)); err != nil || auth.Username == "" || auth.Password == "" {
		return mailProbe{}, errors.New("smtp.auth_ref: username and password are required")
	}
	probe.username, probe.password = auth.Username, auth.Password
	return probe, nil
}

func (p mailProbe) check(ctx context.Context) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", p.endpoint)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	host, _, _ := net.SplitHostPort(p.endpoint)
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	if err := client.Hello("localhost"); err != nil {
		return err
	}
	if p.requireTLS {
		if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	}
	if p.username != "" {
		return client.Auth(smtp.PlainAuth("", p.username, p.password, host))
	}
	return nil
}
