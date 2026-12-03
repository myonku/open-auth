package appdirectory

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

type Consumer struct {
	db           *sql.DB
	client       http.Client
	origin       string
	registration uuid.UUID
	credential   string
	rejected     atomic.Bool
}

func New(db *sql.DB, client *http.Client, origin string, registration uuid.UUID, credential string) (*Consumer, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		db == nil || registration == uuid.Nil || len(credential) != 43 {
		return nil, errors.New("invalid directory client settings")
	}
	host := u.Hostname()
	if u.Scheme != "https" && (u.Scheme != "http" || (host != "localhost" && !net.ParseIP(host).IsLoopback())) {
		return nil, errors.New("directory origin requires HTTPS")
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	c := &Consumer{db: db, client: *client, origin: origin, registration: registration, credential: credential}
	c.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c, nil
}

type HTTPError struct {
	Status int
	Code   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("application directory HTTP %d %s", e.Status, e.Code)
}

const credentialInvalid = "APP_CREDENTIAL_INVALID"

// CredentialRejected reports a definitive rejection for this consumer's
// credential. Applications can stop serving directory-dependent requests.
func (c *Consumer) CredentialRejected() bool {
	return c.rejected.Load()
}

func (c *Consumer) request(ctx context.Context, method, path string, input, output any) error {
	if c.CredentialRejected() {
		return &HTTPError{Status: http.StatusUnauthorized, Code: credentialInvalid}
	}
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin+"/v2/application/directory"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.credential)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var envelope struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		data, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		_ = json.Unmarshal(data, &envelope)
		if res.StatusCode == http.StatusUnauthorized && envelope.Error.Code == credentialInvalid {
			c.rejected.Store(true)
		}
		return &HTTPError{Status: res.StatusCode, Code: envelope.Error.Code}
	}
	const limit = 32 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return errors.New("directory response exceeded the consumer limit")
	}
	return json.Unmarshal(data, output)
}

func (c *Consumer) Status(ctx context.Context) (DirectoryStatus, error) {
	var out DirectoryStatus
	err := c.request(ctx, http.MethodGet, "/status", nil, &out)
	if err == nil && (out.Registration != c.registration || out.ScopeVersion == 0 ||
		(out.State != "active" && out.State != "paused") ||
		(out.Permission != "none" && out.Permission != "mirror" && out.Permission != "lookup")) {
		err = errors.New("invalid directory status")
	}
	return out, err
}

func (c *Consumer) Lookup(ctx context.Context, identity Identity) (PersonStatus, error) {
	var out PersonStatus
	err := c.request(ctx, http.MethodPost, "/lookup", identity, &out)
	if err == nil && (out.Identity != identity || !validPersonStatus(out)) {
		err = errors.New("invalid directory lookup")
	}
	return out, err
}

type projectionState struct {
	epoch                uuid.UUID
	scope, recovery, seq uint64
	installed            bool
}

// Sync maintains one local projection. Instances sharing a database use the
// same durable Inbox. Each call advances up to one delta page after any rebuild.
func (c *Consumer) Sync(ctx context.Context) error {
	if c.CredentialRejected() {
		return &HTTPError{Status: http.StatusUnauthorized, Code: credentialInvalid}
	}
	conn, err := c.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	key := "open-auth-directory/" + c.registration.String()
	var acquired bool
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?,0)", key).Scan(&acquired); err != nil || !acquired {
		return err
	}
	defer func() {
		release, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var released bool
		if err := conn.QueryRowContext(release, "SELECT RELEASE_LOCK(?)", key).Scan(&released); err != nil || !released {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	err = c.sync(ctx, conn)
	if suspendOn(err) {
		return errors.Join(err, c.suspend(ctx, conn, false))
	}
	return err
}

func suspendOn(err error) bool {
	var response *HTTPError
	if !errors.As(err, &response) {
		return false
	}
	return response.Status == http.StatusForbidden && response.Code == "ACCESS_DENIED" ||
		response.Status == http.StatusConflict && (response.Code == "STALE_EPOCH" || response.Code == "RECONCILE_REQUIRED" || response.Code == "CONFLICT")
}

func (c *Consumer) sync(ctx context.Context, conn *sql.Conn) error {
	status, err := c.Status(ctx)
	if err != nil {
		return err
	}
	if status.Permission != "mirror" || status.State != "active" {
		// Only a successful status for this registration authorizes erasure.
		return c.suspend(ctx, conn, status.Permission != "mirror")
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO open_auth_directory_state (registration_id) VALUES (?)
		ON DUPLICATE KEY UPDATE registration_id=registration_id`, c.registration.String()); err != nil {
		return err
	}
	var local projectionState
	if err := conn.QueryRowContext(ctx, `SELECT epoch,scope_version,recovery_generation,seq,installed FROM open_auth_directory_state
		WHERE registration_id=?`, c.registration.String()).Scan(&local.epoch, &local.scope, &local.recovery, &local.seq, &local.installed); err != nil {
		return err
	}
	same := local.installed && local.epoch == status.Epoch && local.scope == status.ScopeVersion && local.recovery == status.Recovery
	if same && !status.Ready {
		// Installation may have committed before a response or ACK was lost.
		err = c.ackSnapshot(ctx, local.epoch)
		var response *HTTPError
		if err != nil && !(errors.As(err, &response) && response.Status == http.StatusConflict) {
			return err
		}
		same = err == nil
	}
	if !same || status.Acked > local.seq {
		if err := c.suspend(ctx, conn, false); err != nil {
			return err
		}
		local, err = c.rebuild(ctx, conn, status)
		if err != nil {
			return err
		}
	}
	return c.poll(ctx, conn, local)
}

func (c *Consumer) ackSnapshot(ctx context.Context, epoch uuid.UUID) error {
	var status DirectoryStatus
	if err := c.request(ctx, http.MethodPost, "/snapshots/ack", DirectoryEpoch{epoch}, &status); err != nil {
		return err
	}
	if !status.Ready || status.Registration != c.registration || status.Epoch != epoch {
		return errors.New("invalid snapshot confirmation")
	}
	return nil
}

func (c *Consumer) suspend(ctx context.Context, conn *sql.Conn, clear bool) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	reg := c.registration.String()
	if _, err := tx.ExecContext(ctx, `UPDATE open_auth_directory_state SET active=FALSE,fresh_at=NULL,installed=IF(?,FALSE,installed)
		WHERE registration_id=?`, clear, reg); err != nil {
		return err
	}
	if clear {
		if err := clearProjection(ctx, tx, reg); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM open_auth_directory_snapshot_stage WHERE registration_id=?", reg); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (c *Consumer) poll(ctx context.Context, conn *sql.Conn, local projectionState) error {
	observed := time.Now().UTC()
	var batch DirectoryBatch
	if err := c.request(ctx, http.MethodPost, "/events/pull", DirectoryEpoch{local.epoch}, &batch); err != nil {
		return err
	}
	if batch.Epoch != local.epoch || (batch.Receipt == "") != (len(batch.Events) == 0) {
		return errors.New("invalid directory event batch")
	}
	reg := c.registration.String()
	if len(batch.Events) > 0 {
		seq, err := applyBatch(ctx, conn, reg, local.seq, batch.Events)
		if err != nil {
			return err
		}
		var status DirectoryStatus
		if err := c.request(ctx, http.MethodPost, "/events/ack", DirectoryAck{batch.DirectoryEpoch, batch.Receipt}, &status); err != nil {
			return err
		}
		if !status.Ready || status.Registration != c.registration || status.Epoch != local.epoch ||
			status.Acked < batch.Events[len(batch.Events)-1].Seq || status.Acked > seq {
			return errors.New("invalid directory event confirmation")
		}
	}
	var fresh *time.Time
	if batch.CaughtUp {
		fresh = &observed
	}
	_, err := conn.ExecContext(ctx, `UPDATE open_auth_directory_state SET active=TRUE,fresh_at=COALESCE(?,fresh_at)
		WHERE registration_id=?`, fresh, reg)
	return err
}
