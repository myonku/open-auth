// Package appinbox implements the security event consumer for a business
// application. Each process uses the same application database for API checks.
package appinbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

type Consumer struct {
	db                               *sql.DB
	http                             *http.Client
	origin, registration, credential string
	fingerprint                      [32]byte
	rejected                         atomic.Bool
}

func New(db *sql.DB, client *http.Client, origin, registration, credential string) (*Consumer, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()))) {
		return nil, errors.New("platform origin must use HTTPS or loopback HTTP")
	}
	if id, err := uuid.Parse(registration); err != nil || id == uuid.Nil || id.String() != registration || len(credential) != 43 {
		return nil, errors.New("invalid registration or credential configuration")
	}
	if client == nil {
		client = http.DefaultClient
	}
	// Do not forward the application credential on redirects.
	httpClient := *client
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Consumer{db: db, http: &httpClient, origin: strings.TrimRight(origin, "/"), registration: registration, credential: credential,
		fingerprint: sha256.Sum256([]byte(credential))}, nil
}

type responseError struct {
	status int
	code   string
}

const credentialInvalid = "APP_CREDENTIAL_INVALID"

func (e *responseError) rejectsCredential() bool {
	return e.status == http.StatusUnauthorized && e.code == credentialInvalid
}

func (e *responseError) Error() string {
	return fmt.Sprintf("OpenAuth application API: HTTP %d %s", e.status, e.code)
}

func (c *Consumer) post(ctx context.Context, path string, in any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/v2/application"+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.credential)
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	dec := json.NewDecoder(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode == http.StatusOK {
		return dec.Decode(out)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = dec.Decode(&body)
	apiErr := &responseError{res.StatusCode, body.Error.Code}
	if apiErr.rejectsCredential() {
		// An explicit denial remains effective across restarts and timeouts.
		c.rejected.Store(true)
		persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if err := c.connection(persist, false); err != nil {
			return errors.Join(apiErr, err)
		}
	}
	return apiErr
}

func (c *Consumer) connection(ctx context.Context, usable bool) error {
	_, err := c.db.ExecContext(ctx, `INSERT INTO open_auth_connection(registration_id,credential_fingerprint,usable)
		VALUES (?,?,?) ON DUPLICATE KEY UPDATE usable=usable AND ?`, c.registration, c.fingerprint[:], usable, usable)
	return err
}

// Admission is the original basis kept in the application's trusted session store.
// Use the earlier of the platform and application policy deadlines.
type Admission struct {
	Registration string    `json:"registration_id"`
	Epoch        string    `json:"stream_epoch"`
	Subject      string    `json:"sub"`
	Sequence     uint64    `json:"admitted_seq,string"`
	ExpiresAt    time.Time `json:"expires_at"`
}

func (c *Consumer) Allows(ctx context.Context, a Admission) (bool, error) {
	if c.rejected.Load() || a.Registration != c.registration || a.Epoch == "" || a.Subject == "" || !a.ExpiresAt.After(time.Now()) {
		return false, nil
	}
	var permitted bool
	err := c.db.QueryRowContext(ctx, `SELECT c.usable AND s.stream_epoch=? AND ?>=GREATEST(s.instant_cutoff,COALESCE(u.instant_cutoff,0))
		FROM open_auth_stream s JOIN open_auth_connection c ON c.registration_id=s.registration_id AND c.credential_fingerprint=?
		LEFT JOIN open_auth_subject_cutoff u ON u.registration_id=s.registration_id AND u.subject=? WHERE s.registration_id=?`,
		a.Epoch, a.Sequence, c.fingerprint[:], a.Subject, c.registration).Scan(&permitted)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return permitted, err
}

type progress struct {
	epoch    string
	seq      uint64
	ref      string
	baseline sql.NullTime
}

func (c *Consumer) status(ctx context.Context) (progress, error) {
	var p progress
	err := c.db.QueryRowContext(ctx, `SELECT stream_epoch,seq,COALESCE(snapshot_ref,''),reconciled_at
		FROM open_auth_stream WHERE registration_id=?`, c.registration).Scan(&p.epoch, &p.seq, &p.ref, &p.baseline)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return p, err
}

// Sync authenticates the instance and brings persisted revocation state current.
// Run from one logical poller per registration, with retry and a request deadline.
// Each service instance should also heartbeat using its own stable instance name.
func (c *Consumer) Sync(ctx context.Context, instance string) error {
	if c.rejected.Load() {
		return &responseError{http.StatusUnauthorized, credentialInvalid}
	}
	epoch, _, err := c.Heartbeat(ctx, instance)
	if err != nil {
		return err
	}
	return c.Poll(ctx, epoch)
}

// Poll consumes with the epoch most recently returned by a successful heartbeat.
func (c *Consumer) Poll(ctx context.Context, epoch string) error {
	if c.rejected.Load() {
		return &responseError{http.StatusUnauthorized, credentialInvalid}
	}
	if epoch == "" {
		return errors.New("heartbeat required before polling")
	}
	p, err := c.status(ctx)
	if err != nil {
		return err
	}
	if p.epoch != epoch || !p.baseline.Valid || time.Since(p.baseline.Time) >= 24*time.Hour && p.ref == "" {
		if err := c.reconcile(ctx, epoch, p, "initialize"); err != nil {
			return err
		}
	} else if p.ref != "" {
		if err := c.confirmBaseline(ctx, p.ref); err != nil {
			if !recoverable(err, true) {
				return err
			}
			if err := c.reconcile(ctx, epoch, p, "gap"); err != nil {
				return err
			}
		}
	} else if err := c.ack(ctx, epoch, p.seq); err != nil {
		if !recoverable(err, false) {
			return err
		}
		if err := c.reconcile(ctx, epoch, p, "gap"); err != nil {
			return err
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err = c.status(ctx)
		if err != nil {
			return err
		}
		var batch struct {
			Events []event `json:"events"`
		}
		err = c.post(ctx, "/events/pull", struct {
			Epoch string `json:"stream_epoch"`
			Seq   uint64 `json:"acked_seq,string"`
		}{epoch, p.seq}, &batch)
		if err != nil {
			if !recoverable(err, false) {
				return err
			}
			if err := c.reconcile(ctx, epoch, p, "gap"); err != nil {
				return err
			}
			continue
		}
		if len(batch.Events) == 0 {
			return c.connection(ctx, true)
		}
		seq, err := c.apply(ctx, p, batch.Events)
		if err != nil {
			return err
		}
		if err := c.ack(ctx, epoch, seq); err != nil {
			return err
		}
		if len(batch.Events) < 100 {
			return c.connection(ctx, true)
		}
	}
}

func (c *Consumer) Heartbeat(ctx context.Context, instance string) (string, time.Duration, error) {
	var reply struct {
		Registration string  `json:"registration_id"`
		Epoch        string  `json:"stream_epoch"`
		Interval     float64 `json:"heartbeat_interval_seconds"`
	}
	err := c.post(ctx, "/heartbeat", map[string]string{"instance_name": instance}, &reply)
	if err == nil && (reply.Registration != c.registration || reply.Epoch == "" || reply.Interval <= 0) {
		err = errors.New("unexpected heartbeat identity or interval")
	}
	return reply.Epoch, time.Duration(reply.Interval * float64(time.Second)), err
}

func (c *Consumer) ack(ctx context.Context, epoch string, seq uint64) error {
	return c.post(ctx, "/events/ack", struct {
		Epoch string `json:"stream_epoch"`
		Seq   uint64 `json:"seq,string"`
	}{epoch, seq}, &struct{}{})
}

func recoverable(err error, snapshot bool) bool {
	var response *responseError
	return errors.As(err, &response) && (response.code == "RECONCILE_REQUIRED" && !snapshot ||
		snapshot && (response.status == http.StatusGone || response.status == http.StatusNotFound))
}
