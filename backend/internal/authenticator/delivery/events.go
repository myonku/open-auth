package delivery

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"time"

	"github.com/google/uuid"
)

const ReplayWindow = 7 * 24 * time.Hour

// Payload is the allowlist for both the outbox and the public inbox.
type Payload struct {
	Scope       string     `json:"scope"`
	Subject     string     `json:"subject,omitempty"`
	Eligibility *bool      `json:"eligibility,omitempty"`
	Mode        string     `json:"revocation_mode,omitempty"`
	Cutoff      *uint64    `json:"instant_cutoff,string,omitempty"`
	State       string     `json:"registration_state,omitempty"`
	CloseAt     *time.Time `json:"close_at,omitempty"`
	DisplayName string     `json:"display_name,omitempty"`
}

type Event struct {
	Schema       int       `json:"schema_version"`
	ID           uuid.UUID `json:"event_id"`
	Registration uuid.UUID `json:"registration_id"`
	Epoch        uuid.UUID `json:"stream_epoch"`
	Sequence     uint64    `json:"seq,string"`
	Type         string    `json:"type"`
	CommittedAt  time.Time `json:"committed_at"`
	Payload      `json:",inline"`
}

func (e *Event) HideSubject() {
	e.Type, e.Payload = "watermark", Payload{Scope: "registration"}
}

type Progress struct {
	Epoch        uuid.UUID `json:"stream_epoch"`
	Committed    uint64    `json:"committed_seq,string"`
	Materialized uint64    `json:"materialized_seq,string"`
	Delivered    uint64    `json:"delivered_seq,string"`
	Acked        uint64    `json:"acked_seq,string"`
	EventAcked   uint64    `json:"event_acked_seq,string"`
	Reconciled   uint64    `json:"reconciled_seq,string"`
	Cutoff       uint64    `json:"instant_cutoff,string"`
	Reconcile    bool      `json:"needs_reconcile"`
}

// ReadProgress and Publish run with the registration lock held.
func ReadProgress(ctx context.Context, tx *sql.Tx, reg uuid.UUID) (Progress, error) {
	var p Progress
	var legacyAcked uint64
	err := tx.QueryRowContext(ctx, `SELECT p.stream_epoch,p.committed_seq,p.materialized_seq,p.delivered_seq,p.ack_seq,
		p.reconciled_seq,p.legacy_acked_seq,p.instant_cutoff,p.needs_reconcile OR IF(e.event_id IS NULL,
			GREATEST(p.ack_seq,p.reconciled_seq,p.legacy_acked_seq)<p.materialized_seq,e.committed_at<=TIMESTAMPADD(DAY,-7,UTC_TIMESTAMP(6)))
		FROM delivery_progress p LEFT JOIN outbox_event e ON e.registration_id=p.registration_id
		AND e.stream_epoch=p.stream_epoch AND e.seq=GREATEST(p.ack_seq,p.reconciled_seq,p.legacy_acked_seq)+1 WHERE p.registration_id=?`, reg[:]).
		Scan(&p.Epoch, &p.Committed, &p.Materialized, &p.Delivered, &p.EventAcked, &p.Reconciled, &legacyAcked, &p.Cutoff, &p.Reconcile)
	p.Acked = max(p.EventAcked, p.Reconciled, legacyAcked)
	return p, err
}

func Publish(ctx context.Context, tx *sql.Tx, op, reg uuid.UUID, kind string, payload Payload, instant bool) (uint64, error) {
	p, err := ReadProgress(ctx, tx, reg)
	if err != nil {
		return 0, err
	}
	seq := p.Committed + 1
	if instant {
		if payload.Scope == "registration" {
			p.Cutoff = seq
		}
		payload.Cutoff = &seq
	}
	if _, err := tx.ExecContext(ctx, "UPDATE delivery_progress SET committed_seq=?,instant_cutoff=? WHERE registration_id=?", seq, p.Cutoff, reg[:]); err != nil {
		return 0, err
	}
	safe, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	event := uuid.New()
	_, err = tx.ExecContext(ctx, `INSERT INTO outbox_event
		(event_id,operation_id,registration_id,stream_epoch,seq,event_type,safe_payload,subject_scope_confirmed,committed_at,next_attempt_at)
		VALUES (?,?,?,?,?,?,?,?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`,
		event[:], op[:], reg[:], p.Epoch[:], seq, kind, safe, payload.Scope == "subject")
	return seq, err
}
