package appdirectory

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
)

func (c *Consumer) rebuild(ctx context.Context, conn *sql.Conn, status DirectoryStatus) (projectionState, error) {
	var snapshot DirectoryManifest
	if err := c.request(ctx, http.MethodPost, "/snapshots", DirectoryEpoch{status.Epoch}, &snapshot); err != nil {
		return projectionState{}, err
	}
	if snapshot.Epoch == uuid.Nil || snapshot.Watermark != 0 || !snapshot.Expires.After(time.Now()) {
		return projectionState{}, errors.New("invalid directory snapshot manifest")
	}
	if err := c.stageSnapshot(ctx, conn, snapshot); err != nil {
		return projectionState{}, err
	}
	local := projectionState{epoch: snapshot.Epoch, scope: status.ScopeVersion, recovery: status.Recovery, installed: true}
	if err := c.installSnapshot(ctx, conn, local, snapshot.Pages); err != nil {
		return projectionState{}, err
	}
	return local, c.ackSnapshot(ctx, local.epoch)
}

func validPageSize(number, pages uint32, items []SnapshotItem) bool {
	return len(items) > 0 && len(items) <= 100 && (number+1 == pages || len(items) == 100)
}

func (c *Consumer) stageSnapshot(ctx context.Context, conn *sql.Conn, snapshot DirectoryManifest) error {
	reg, epoch := c.registration.String(), snapshot.Epoch.String()
	if _, err := conn.ExecContext(ctx, `DELETE FROM open_auth_directory_snapshot_stage WHERE registration_id=? AND epoch<>?`, reg, epoch); err != nil {
		return err
	}
	var next uint32
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM open_auth_directory_snapshot_stage WHERE registration_id=? AND epoch=?`,
		reg, epoch).Scan(&next); err != nil {
		return err
	}
	if next > snapshot.Pages {
		return errors.New("invalid staged directory page count")
	}
	// The registration lock serializes consumers. Each successful page is
	// durable before fetching the next, without a transaction across HTTP.
	for number := next; number < snapshot.Pages; number++ {
		var page DirectoryPage
		if err := c.request(ctx, http.MethodPost, "/snapshots/page", DirectoryPageRequest{snapshot.DirectoryEpoch, &number}, &page); err != nil {
			return err
		}
		if page.Epoch != snapshot.Epoch || page.Page != number || !validPageSize(number, snapshot.Pages, page.Items) {
			return errors.New("invalid directory snapshot page")
		}
		payload, err := json.Marshal(page.Items)
		if err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO open_auth_directory_snapshot_stage (registration_id,epoch,page,payload)
			VALUES (?,?,?,?)`, reg, epoch, number, payload); err != nil {
			return err
		}
	}
	return nil
}

func (c *Consumer) installSnapshot(ctx context.Context, conn *sql.Conn, local projectionState, pages uint32) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	reg, epoch := c.registration.String(), local.epoch.String()
	if err := clearProjection(ctx, tx, reg); err != nil {
		return err
	}
	for number := uint32(0); number < pages; number++ {
		var payload []byte
		if err := tx.QueryRowContext(ctx, `SELECT payload FROM open_auth_directory_snapshot_stage
			WHERE registration_id=? AND epoch=? AND page=?`, reg, epoch, number).Scan(&payload); err != nil {
			return err
		}
		var items []SnapshotItem
		if err := json.Unmarshal(payload, &items); err != nil {
			return err
		}
		if !validPageSize(number, pages, items) {
			return errors.New("invalid staged directory page")
		}
		for _, item := range items {
			if err := installItem(ctx, tx, reg, item); err != nil {
				return err
			}
		}
	}
	if err := validateProjection(ctx, tx, reg); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE open_auth_directory_state SET epoch=?,scope_version=?,recovery_generation=?,seq=0,installed=TRUE
		WHERE registration_id=?`, epoch, local.scope, local.recovery, reg); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM open_auth_directory_snapshot_stage WHERE registration_id=? AND epoch=?", reg, epoch); err != nil {
		return err
	}
	return tx.Commit()
}
