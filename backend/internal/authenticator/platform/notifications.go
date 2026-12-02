package platform

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/dbx"
)

func enqueueNotification(ctx context.Context, tx *sql.Tx, request uuid.UUID, version uint64, kind, side, state string) error {
	id := uuid.New()
	_, err := tx.ExecContext(ctx, `INSERT INTO platform_notification_event
		(id,request_id,request_version,kind,side,result_state,created_at,next_attempt_at)
		VALUES (?,?,?,?,?,NULLIF(?,''),UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`, id[:], request[:], version, kind, side, state)
	return err
}

// MaterializeNotification atomically fans out one committed event and advances its delivery marker.
func (p *Service) MaterializeNotification(ctx context.Context) (bool, error) {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id uuid.UUID
	err = tx.QueryRowContext(ctx, `SELECT id FROM platform_notification_event WHERE delivered_at IS NULL
		AND next_attempt_at<=UTC_TIMESTAMP(6) ORDER BY next_attempt_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Set the UUIDv4 version and variant bits while generating one ID per recipient.
	_, err = tx.ExecContext(ctx, `INSERT INTO platform_message (id,event_id,recipient_id,created_at)
	SELECT CONCAT(RANDOM_BYTES(6),CHAR((ORD(RANDOM_BYTES(1)) & 15) | 64 USING binary),RANDOM_BYTES(1),
		CHAR((ORD(RANDOM_BYTES(1)) & 63) | 128 USING binary),RANDOM_BYTES(7)),e.id,a.id,e.created_at
		FROM platform_notification_event e JOIN approval_request r ON r.id=e.request_id
		LEFT JOIN approval_step s ON s.request_id=r.id AND s.side=e.side
		JOIN account a ON a.kind='standard' AND (
			(e.kind='invitation' AND a.id=r.subject_id AND a.state IN ('pending','active'))
			OR (a.state='active' AND NOT a.frozen AND (
				(e.kind='result' AND (a.id=r.subject_id OR a.id=r.initiator_id))
				OR (e.kind='approval' AND (r.subject_id IS NULL OR r.subject_id<>a.id)
					AND (r.kind IN ('bootstrap','assign_child') OR r.initiator_id IS NULL OR r.initiator_id<>a.id)
					AND ((e.side='system' AND EXISTS(SELECT 1 FROM system_admin sa WHERE sa.account_id=a.id))
						OR (e.side<>'system' AND EXISTS(SELECT 1 FROM admin_duty d JOIN organization o ON o.id=d.org_id
							WHERE d.org_id=s.org_id AND d.account_id=a.id AND d.live_slot=1 AND o.state='active')))))))
		LEFT JOIN platform_message sent ON sent.event_id=e.id AND sent.recipient_id=a.id
		WHERE e.id=? AND sent.id IS NULL`, id[:])
	if err == nil {
		_, err = tx.ExecContext(ctx, "UPDATE platform_notification_event SET delivered_at=UTC_TIMESTAMP(6) WHERE id=?", id[:])
	}
	if err != nil {
		_ = tx.Rollback()
		if ctx.Err() == nil {
			_, deferErr := p.db.ExecContext(ctx, `UPDATE platform_notification_event SET next_attempt_at=TIMESTAMPADD(SECOND,10,UTC_TIMESTAMP(6))
				WHERE id=? AND delivered_at IS NULL`, id[:])
			err = errors.Join(err, deferErr)
		}
		return false, err
	}
	return true, tx.Commit()
}

func (p *Service) RunNotifications(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	nextCleanup := time.Now()
	for ctx.Err() == nil {
		if !time.Now().Before(nextCleanup) {
			work, cancel := context.WithTimeout(ctx, 3*time.Second)
			err := p.engine.PruneLaunches(work)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Print("application launch context cleanup will retry")
			}
			nextCleanup = time.Now().Add(time.Minute)
		}
		for range 32 {
			work, cancel := context.WithTimeout(ctx, 3*time.Second)
			done, err := p.MaterializeNotification(work)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Print("platform notification delivery will retry")
			}
			if err != nil || !done {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
