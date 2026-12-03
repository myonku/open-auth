package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"time"

	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/credential"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/config/secret"
)

func configurePlatform(ctx context.Context, p *session.Service) error {
	version, err := strconv.ParseUint(os.Getenv("OPEN_AUTH_ADMIN_CONFIG_VERSION"), 10, 64)
	if err != nil {
		return errors.New("OPEN_AUTH_ADMIN_CONFIG_VERSION must be a positive integer")
	}
	data, err := secret.ReadSecret("env:OPEN_AUTH_ADMIN_PASSWORD", "administrator-password")
	if err != nil {
		return errors.New("OPEN_AUTH_ADMIN_PASSWORD is required")
	}
	defer clear(data)
	if err := p.Initialize(ctx, version, os.Getenv("OPEN_AUTH_ADMIN_LOGIN"), os.Getenv("OPEN_AUTH_ADMIN_ALIAS"), string(data)); err != nil {
		return fmt.Errorf("administrator initialization or recovery refused: %w", safeInitializationError(err))
	}
	return p.CheckReady(ctx)
}

func safeInitializationError(err error) error {
	if errors.Is(err, authenticator.ErrConflict) {
		return err
	}
	return errors.New("check the deployment inputs, configured platform client and database")
}

func (p mailProbe) send(ctx context.Context, from string, m credential.DeliveryMail) error {
	host, _, _ := net.SplitHostPort(p.endpoint)
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", p.endpoint)
	if err != nil {
		return err
	}
	defer conn.Close()
	cancel := context.AfterFunc(ctx, func() { conn.Close() })
	defer cancel()
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer c.Close()
	if p.requireTLS {
		if err := c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	}
	if p.username != "" {
		if err := c.Auth(smtp.PlainAuth("", p.username, p.password, host)); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	if err := c.Rcpt(m.Recipient); err != nil {
		return err
	}
	d, err := c.Data()
	if err != nil {
		return err
	}
	message := strings.Join([]string{"From: " + from, "To: " + m.Recipient, "Subject: " + mime.QEncoding.Encode("UTF-8", m.Subject),
		"MIME-Version: 1.0", "Content-Type: text/plain; charset=UTF-8", "", "" + m.Body}, "\r\n")
	if _, err := d.Write([]byte(message)); err != nil {
		return err
	}
	return d.Close()
}

func (d *dependencies) deliver(ctx context.Context, p *credential.Service, from string) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		work, cancel := context.WithTimeout(ctx, requestBudget)
		m, err := p.PendingMail(work)
		cancel()
		if err == nil {
			var sendErr error
			if m.Sendable() {
				send, cancel := context.WithTimeout(ctx, requestBudget)
				sendErr = d.smtp.send(send, from, m)
				cancel()
			}
			complete, cancel := context.WithTimeout(ctx, requestBudget)
			_ = p.FinishMail(complete, m, sendErr)
			cancel()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
