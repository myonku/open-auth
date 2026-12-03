package application

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"open-auth/appdirectory"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/directory"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/engine"
)

type DirectoryEpoch = appdirectory.DirectoryEpoch
type DirectoryManifest = appdirectory.DirectoryManifest
type DirectoryPageRequest = appdirectory.DirectoryPageRequest
type DirectoryPage = appdirectory.DirectoryPage
type DirectoryBatch = appdirectory.DirectoryBatch
type DirectoryAck = appdirectory.DirectoryAck

type directoryReceipt struct {
	Base, End, Source uint64
	Until             int64
}

const snapshotTTL = 30 * time.Minute

func (d directoryState) checkEpoch(epoch uuid.UUID) error {
	if epoch != d.Epoch || epoch == uuid.Nil {
		return authenticator.ErrStaleEpoch
	}
	if d.Recovery != d.storedRecovery {
		return authenticator.ErrReconcile
	}
	return nil
}

func (p *Service) DirectoryLookup(ctx context.Context, raw string, who appdirectory.Identity) (appdirectory.PersonStatus, error) {
	if who.Issuer == "" || who.Subject == "" || len(who.Issuer) > 1020 || len(who.Subject) > 1020 {
		return appdirectory.PersonStatus{}, engine.ErrInput
	}
	return directoryCall(ctx, p, raw, "directory_lookup", "lookup", sql.LevelReadCommitted, func(tx *sql.Tx, d directoryState) (appdirectory.PersonStatus, error) {
		out, err := directory.Lookup(ctx, tx, d.roots, who)
		return out, operation.DomainError(err)
	})
}

func (p *Service) StartDirectorySnapshot(ctx context.Context, raw string, in DirectoryEpoch) (DirectoryManifest, error) {
	return directoryCall(ctx, p, raw, "directory_snapshot_start", "mirror", sql.LevelRepeatableRead, func(tx *sql.Tx, d directoryState) (DirectoryManifest, error) {
		var out DirectoryManifest
		var previous uuid.UUID
		var watermark uint64
		var live bool
		err := tx.QueryRowContext(ctx, `SELECT epoch,previous_epoch,watermark,page_count,expires_at,expires_at>UTC_TIMESTAMP(6)
			FROM app_directory_snapshot WHERE registration_id=? FOR UPDATE`, d.Registration[:]).Scan(&out.Epoch, &previous, &watermark, &out.Pages, &out.Expires, &live)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		if live && watermark >= d.sourceFloor && d.Recovery == d.storedRecovery && (in.Epoch == previous || (in.Epoch == d.Epoch && !d.Ready)) {
			return out, nil
		}
		if in.Epoch != d.Epoch || in.Epoch == uuid.Nil {
			return out, authenticator.ErrStaleEpoch
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_directory_snapshot WHERE registration_id=?`, d.Registration[:]); err != nil {
			return out, err
		}
		if err := tx.QueryRowContext(ctx, `SELECT high_seq FROM directory_clock WHERE singleton=1`).Scan(&watermark); err != nil {
			return out, err
		}
		out = DirectoryManifest{DirectoryEpoch: DirectoryEpoch{Epoch: uuid.New()}, Expires: time.Now().UTC().Truncate(time.Microsecond).Add(snapshotTTL)}
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_directory_snapshot (registration_id,epoch,previous_epoch,watermark,page_count,expires_at)
			VALUES (?,?,?,?,0,?)`, d.Registration[:], out.Epoch[:], d.Epoch[:], watermark, out.Expires); err != nil {
			return out, err
		}
		if err := directory.Snapshot(ctx, tx, d.roots, d.duties, func(items []directory.SnapshotItem) error {
			data, err := json.Marshal(items)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO app_directory_page (registration_id,page,payload) VALUES (?,?,?)`, d.Registration[:], out.Pages, data)
			out.Pages++
			return err
		}); err != nil {
			return out, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE app_directory_snapshot SET page_count=? WHERE registration_id=?`, out.Pages, d.Registration[:]); err != nil {
			return out, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE app_directory SET epoch=?,recovery_generation=?,ready=FALSE,source_ack=?,snapshot_watermark=?,
			ack_seq=0,delivered_seq=0,last_ack_at=NULL WHERE registration_id=?`, out.Epoch[:], d.Recovery, watermark, watermark, d.Registration[:])
		return out, err
	})
}

func (p *Service) DirectorySnapshotPage(ctx context.Context, raw string, in DirectoryPageRequest) (DirectoryPage, error) {
	return directoryCall(ctx, p, raw, "directory_snapshot_page", "mirror", sql.LevelReadCommitted, func(tx *sql.Tx, d directoryState) (DirectoryPage, error) {
		out := DirectoryPage{DirectoryEpoch: in.DirectoryEpoch}
		if err := d.checkEpoch(in.Epoch); err != nil {
			return out, err
		}
		if in.Page == nil {
			return out, engine.ErrInput
		}
		out.Page = *in.Page
		var pages, delivered uint32
		err := tx.QueryRowContext(ctx, `SELECT page_count,delivered_pages FROM app_directory_snapshot
			WHERE registration_id=? AND expires_at>UTC_TIMESTAMP(6) FOR UPDATE`, d.Registration[:]).Scan(&pages, &delivered)
		if errors.Is(err, sql.ErrNoRows) {
			return out, authenticator.ErrReconcile
		}
		if err != nil {
			return out, err
		}
		if out.Page >= pages || out.Page > delivered {
			return out, authenticator.ErrConflict
		}
		var payload []byte
		if err := tx.QueryRowContext(ctx, `SELECT payload FROM app_directory_page WHERE registration_id=? AND page=?`,
			d.Registration[:], out.Page).Scan(&payload); err != nil {
			return out, err
		}
		if err := json.Unmarshal(payload, &out.Items); err != nil {
			return out, err
		}
		if out.Page == delivered {
			_, err = tx.ExecContext(ctx, `UPDATE app_directory_snapshot SET delivered_pages=delivered_pages+1 WHERE registration_id=?`, d.Registration[:])
		}
		return out, err
	})
}

func (p *Service) AckDirectorySnapshot(ctx context.Context, raw string, in DirectoryEpoch) (DirectoryStatus, error) {
	return directoryCall(ctx, p, raw, "directory_snapshot_ack", "mirror", sql.LevelReadCommitted, func(tx *sql.Tx, d directoryState) (DirectoryStatus, error) {
		out := d.DirectoryStatus
		if err := d.checkEpoch(in.Epoch); err != nil {
			return out, err
		}
		if out.Ready {
			return out, nil
		}
		var complete bool
		var watermark, floor uint64
		err := tx.QueryRowContext(ctx, `SELECT page_count=delivered_pages,watermark,c.pruned_through FROM app_directory_snapshot s
			JOIN directory_clock c ON c.singleton=1 WHERE s.registration_id=? AND expires_at>UTC_TIMESTAMP(6)`, d.Registration[:]).Scan(&complete, &watermark, &floor)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && watermark < floor) {
			return out, authenticator.ErrReconcile
		}
		if err != nil {
			return out, err
		}
		if !complete {
			return out, authenticator.ErrConflict
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		out.Ready, out.LastAck = true, &now
		_, err = tx.ExecContext(ctx, `UPDATE app_directory SET ready=TRUE,last_ack_at=? WHERE registration_id=?`, now, d.Registration[:])
		return out, err
	})
}

func (p *Service) PullDirectory(ctx context.Context, raw string, in DirectoryEpoch) (DirectoryBatch, error) {
	return directoryCall(ctx, p, raw, "directory_pull", "mirror", sql.LevelReadCommitted, func(tx *sql.Tx, d directoryState) (DirectoryBatch, error) {
		out := DirectoryBatch{DirectoryEpoch: in, Events: []appdirectory.Event{}}
		if err := d.checkEpoch(in.Epoch); err != nil {
			return out, err
		}
		if !d.Ready {
			return out, authenticator.ErrReconcile
		}
		rows, err := tx.QueryContext(ctx, `SELECT seq,event_id,committed_at,payload FROM directory_outbox WHERE seq>? ORDER BY seq LIMIT 128`, d.sourceAck)
		if err != nil {
			return out, err
		}
		defer rows.Close()
		source, seq := d.sourceAck, d.Acked
		for rows.Next() {
			var next uint64
			var event appdirectory.Event
			var data []byte
			if err := rows.Scan(&next, &event.ID, &event.At, &data); err != nil {
				return out, err
			}
			if next != source+1 {
				return out, authenticator.ErrReconcile
			}
			source = next
			var facts directory.Facts
			if err := json.Unmarshal(data, &facts); err != nil {
				return out, err
			}
			event.Changes = facts.Project(d.roots, d.duties)
			if len(event.Organizations) == 0 && len(event.People) == 0 {
				continue
			}
			seq++
			event.Seq = seq
			out.Events = append(out.Events, event)
			if len(out.Events) == 25 {
				break
			}
		}
		if err := rows.Close(); err != nil {
			return out, err
		}
		if err := rows.Err(); err != nil {
			return out, err
		}
		out.CaughtUp = source >= d.sourceHigh
		if len(out.Events) == 0 {
			if source != d.sourceAck {
				_, err = tx.ExecContext(ctx, `UPDATE app_directory SET source_ack=? WHERE registration_id=?`, source, d.Registration[:])
			}
			return out, err
		}
		data, err := json.Marshal(directoryReceipt{d.Acked, seq, source, time.Now().Add(15 * time.Minute).Unix()})
		if err != nil {
			return out, err
		}
		seal, err := p.cipher.Seal(d.receiptScope(), string(data))
		if err != nil {
			return out, err
		}
		out.Receipt = base64.RawURLEncoding.EncodeToString(seal)
		_, err = tx.ExecContext(ctx, `UPDATE app_directory SET delivered_seq=GREATEST(delivered_seq,?) WHERE registration_id=?`, seq, d.Registration[:])
		return out, err
	})
}

func (d directoryState) receiptScope() string {
	return "directory-ack/" + d.Registration.String() + "/" + d.Epoch.String() + "/" + strconv.FormatUint(d.Recovery, 10)
}

func (p *Service) AckDirectory(ctx context.Context, raw string, in DirectoryAck) (DirectoryStatus, error) {
	return directoryCall(ctx, p, raw, "directory_ack", "mirror", sql.LevelReadCommitted, func(tx *sql.Tx, d directoryState) (DirectoryStatus, error) {
		out := d.DirectoryStatus
		if err := d.checkEpoch(in.Epoch); err != nil {
			return out, err
		}
		if !d.Ready {
			return out, authenticator.ErrReconcile
		}
		if in.Receipt == "" || len(in.Receipt) > 512 {
			return out, engine.ErrInput
		}
		seal, err := base64.RawURLEncoding.DecodeString(in.Receipt)
		if err != nil {
			return out, engine.ErrInput
		}
		data, err := p.cipher.Open(d.receiptScope(), seal)
		var ack directoryReceipt
		if err != nil || json.Unmarshal([]byte(data), &ack) != nil || ack.Until <= time.Now().Unix() {
			return out, engine.ErrInput
		}
		if ack.Base > d.Acked || ack.End > d.Delivered {
			return out, authenticator.ErrConflict
		}
		if ack.End <= d.Acked {
			return out, nil
		}
		if ack.Source <= d.sourceAck {
			return out, authenticator.ErrConflict
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		out.Acked, out.LastAck = ack.End, &now
		_, err = tx.ExecContext(ctx, `UPDATE app_directory SET ack_seq=?,source_ack=?,last_ack_at=? WHERE registration_id=?`,
			ack.End, ack.Source, now, d.Registration[:])
		return out, err
	})
}
