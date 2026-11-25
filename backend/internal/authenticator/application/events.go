package application

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"time"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/delivery"
	"open-auth/internal/authenticator/entitlement"
	"open-auth/internal/config/secret"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type PullRequest struct {
	Epoch uuid.UUID `json:"stream_epoch"`
	After *uint64   `json:"acked_seq,string"`
	Limit int       `json:"limit"`
}

type PullResult struct {
	delivery.Progress `json:",inline"`
	Events            []delivery.Event `json:"events"`
}

func (p *Service) Pull(ctx context.Context, raw string, in PullRequest) (PullResult, error) {
	return applicationCall(ctx, p, raw, "events_pull", func(tx *sql.Tx, r registration) (PullResult, error) {
		out := PullResult{Events: []delivery.Event{}}
		if in.After == nil || in.Epoch == uuid.Nil || in.Limit < 0 || in.Limit > 100 {
			return out, engine.ErrInput
		}
		if in.Limit == 0 {
			in.Limit = 100
		}
		progress, err := delivery.ReadProgress(ctx, tx, r.id)
		out.Progress = progress
		if err != nil {
			return out, err
		}
		if in.Epoch != progress.Epoch {
			return out, authenticator.ErrStaleEpoch
		}
		if progress.Reconcile || *in.After > progress.Acked || *in.After < progress.Reconciled {
			return out, authenticator.ErrReconcile
		}
		rows, err := tx.QueryContext(ctx, `SELECT seq,event_id,event_type,public_payload,committed_at FROM app_event
			WHERE registration_id=? AND stream_epoch=? AND seq>? AND seq<=? AND committed_at>?
			ORDER BY seq LIMIT ?`, r.id[:], progress.Epoch[:], *in.After, progress.Materialized, r.now.Add(-delivery.ReplayWindow), in.Limit)
		if err != nil {
			return out, err
		}
		through := *in.After
		for rows.Next() {
			e := delivery.Event{Schema: 1, Registration: r.id, Epoch: progress.Epoch}
			var data []byte
			if err := rows.Scan(&e.Sequence, &e.ID, &e.Type, &data, &e.CommittedAt); err != nil {
				rows.Close()
				return out, err
			}
			if e.Sequence != through+1 {
				break
			}
			if err := json.Unmarshal(data, &e.Payload); err != nil {
				rows.Close()
				return out, err
			}
			if e.Type == "display_name_changed" && !r.syncDisplay {
				e.HideSubject()
			}
			out.Events = append(out.Events, e)
			through = e.Sequence
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
		if len(out.Events) == 0 && through < progress.Materialized {
			return out, authenticator.ErrReconcile
		}
		if through > *in.After {
			if _, err := tx.ExecContext(ctx, `UPDATE outbox_event SET event_delivered=TRUE
				WHERE registration_id=? AND stream_epoch=? AND seq>? AND seq<=? AND NOT event_delivered`,
				r.id[:], progress.Epoch[:], *in.After, through); err != nil {
				return out, err
			}
		}
		if len(out.Events) > 0 && through > progress.Delivered {
			if _, err := tx.ExecContext(ctx, "UPDATE delivery_progress SET delivered_seq=? WHERE registration_id=?", through, r.id[:]); err != nil {
				return out, err
			}
			out.Delivered = through
		}
		return out, dbx.AuditRead(ctx, tx, uuid.Nil, uuid.Nil, uuid.Nil, r.id, "events_pull")
	})
}

type AckRequest struct {
	Epoch   uuid.UUID `json:"stream_epoch"`
	Through *uint64   `json:"seq,string"`
}

func (p *Service) Ack(ctx context.Context, raw string, in AckRequest) (delivery.Progress, error) {
	return applicationCall(ctx, p, raw, "events_ack", func(tx *sql.Tx, r registration) (delivery.Progress, error) {
		progress, err := delivery.ReadProgress(ctx, tx, r.id)
		if err != nil {
			return progress, err
		}
		if in.Through == nil || in.Epoch == uuid.Nil {
			return progress, engine.ErrInput
		}
		if in.Epoch != progress.Epoch {
			return progress, authenticator.ErrStaleEpoch
		}
		if progress.Reconcile || (*in.Through > progress.Acked && *in.Through > progress.Delivered) {
			return progress, authenticator.ErrReconcile
		}
		if *in.Through > progress.Acked {
			if _, err := tx.ExecContext(ctx, `UPDATE outbox_event SET event_acked=TRUE
				WHERE registration_id=? AND stream_epoch=? AND seq>? AND seq<=? AND event_delivered`,
				r.id[:], progress.Epoch[:], progress.Acked, *in.Through); err != nil {
				return progress, err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE delivery_progress SET ack_seq=? WHERE registration_id=?", *in.Through, r.id[:]); err != nil {
				return progress, err
			}
			progress.EventAcked, progress.Acked = *in.Through, *in.Through
		}
		return progress, dbx.AuditRead(ctx, tx, uuid.Nil, uuid.Nil, uuid.Nil, r.id, "events_ack")
	})
}

type ReconcileRequest struct {
	Reason string `json:"reason"`
	Ref    string `json:"snapshot_ref"`
	Offset int    `json:"offset"`
}

type Snapshot struct {
	Ref       string         `json:"snapshot_ref"`
	Epoch     uuid.UUID      `json:"stream_epoch"`
	Watermark uint64         `json:"watermark,string"`
	Cutoff    uint64         `json:"instant_cutoff,string"`
	State     string         `json:"registration_state"`
	ExpiresAt time.Time      `json:"expires_at"`
	Items     []KnownSubject `json:"items"`
	Next      *int           `json:"next_offset,omitempty"`
}

type batch struct {
	Snapshot
	id       uuid.UUID
	received int
	acked    bool
}

func (p *Service) Reconcile(ctx context.Context, raw string, in ReconcileRequest) (Snapshot, error) {
	return applicationCall(ctx, p, raw, "events_reconcile", func(tx *sql.Tx, r registration) (Snapshot, error) {
		var b batch
		var err error
		switch {
		case in.Ref == "" && in.Offset == 0:
			switch in.Reason {
			case "initialize", "reconnect", "scheduled", "gap":
				b, err = p.snapshot(ctx, tx, r)
			default:
				err = engine.ErrInput
			}
		case in.Ref != "" && in.Reason == "" && in.Offset >= 0:
			b, err = p.readBatch(ctx, tx, r, in.Ref)
		default:
			err = engine.ErrInput
		}
		out := b.Snapshot
		if err != nil {
			return out, err
		}
		if in.Offset > b.received || in.Offset > len(b.Items) || in.Offset%100 != 0 {
			return Snapshot{}, authenticator.ErrReconcile
		}
		end := min(in.Offset+100, len(b.Items))
		out.Items = b.Items[in.Offset:end]
		if end < len(b.Items) {
			out.Next = &end
		}
		if !r.syncDisplay {
			for i := range out.Items {
				out.Items[i].DisplayName = ""
			}
		}
		if end > b.received {
			if _, err := tx.ExecContext(ctx, "UPDATE reconcile_batch SET delivered_count=? WHERE id=?", end, b.id[:]); err != nil {
				return Snapshot{}, err
			}
		}
		return out, dbx.AuditRead(ctx, tx, uuid.Nil, uuid.Nil, uuid.Nil, r.id, "events_reconcile")
	})
}

func (p *Service) snapshot(ctx context.Context, tx *sql.Tx, r registration) (batch, error) {
	b := batch{id: uuid.New()}
	b.Ref, b.State, b.ExpiresAt = secret.Opaque(), r.state, r.now.Add(15*time.Minute)
	progress, err := delivery.ReadProgress(ctx, tx, r.id)
	if err != nil {
		return b, err
	}
	b.Epoch, b.Watermark, b.Cutoff = progress.Epoch, progress.Committed, progress.Cutoff
	// All writers that change qualification, cutoffs or admissions for this
	// registration take its lock, so the entire base is at one committed watermark.
	rows, err := tx.QueryContext(ctx, entitlement.EffectiveSources+` SELECT s.external_subject,s.instant_cutoff,a.display_name,
		a.state='active' AND NOT a.frozen AND o.state='active' AND ? AND `+entitlement.EligibilityPredicate+`
		FROM app_subject s JOIN account a ON a.id=s.account_id JOIN organization o ON o.id=?
		WHERE s.registration_id=? AND s.first_admitted_at IS NOT NULL ORDER BY s.external_subject`,
		r.id[:], r.state == "active", r.base[:], r.id[:])
	if err != nil {
		return b, err
	}
	b.Items = []KnownSubject{}
	defer rows.Close()
	for rows.Next() {
		var item KnownSubject
		if err := rows.Scan(&item.Subject, &item.Cutoff, &item.DisplayName, &item.Eligible); err != nil {
			return b, err
		}
		if !r.syncDisplay {
			item.DisplayName = ""
		}
		b.Items = append(b.Items, item)
	}
	if err := rows.Err(); err != nil {
		return b, err
	}
	rows.Close()
	safe, err := json.Marshal(b.Items)
	if err != nil {
		return b, err
	}
	fp := p.keys.Make("reconcile-snapshot", b.Ref)
	_, err = tx.ExecContext(ctx, `INSERT INTO reconcile_batch (id,fingerprint_version,ref_digest,registration_id,stream_epoch,
		watermark,registration_cutoff,registration_state,snapshot_payload,item_count,created_at,expires_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, b.id[:], fp.Version, fp.Digest[:], r.id[:], b.Epoch[:], b.Watermark, b.Cutoff, b.State,
		safe, len(b.Items), r.now, b.ExpiresAt)
	return b, err
}

func (p *Service) readBatch(ctx context.Context, tx *sql.Tx, r registration, ref string) (batch, error) {
	var b batch
	if len(ref) != 43 {
		return b, engine.ErrInput
	}
	b.Ref = ref
	for _, fp := range p.keys.Candidates("reconcile-snapshot", ref) {
		var data []byte
		var currentEpoch uuid.UUID
		err := tx.QueryRowContext(ctx, `SELECT b.id,b.stream_epoch,p.stream_epoch,b.watermark,b.registration_cutoff,b.registration_state,
			b.snapshot_payload,b.delivered_count,b.expires_at,b.acknowledged_at IS NOT NULL FROM reconcile_batch b JOIN delivery_progress p
			ON p.registration_id=b.registration_id WHERE b.fingerprint_version=? AND b.ref_digest=? AND b.registration_id=?`,
			fp.Version, fp.Digest[:], r.id[:]).Scan(&b.id, &b.Epoch, &currentEpoch, &b.Watermark, &b.Cutoff, &b.State, &data, &b.received, &b.ExpiresAt, &b.acked)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return b, err
		}
		if currentEpoch != b.Epoch {
			return b, authenticator.ErrStaleEpoch
		}
		if !b.ExpiresAt.After(r.now) {
			return b, authenticator.ErrTerminal
		}
		return b, json.Unmarshal(data, &b.Items)
	}
	return b, authenticator.ErrMissing
}

func (p *Service) ReconcileAck(ctx context.Context, raw, ref string) (delivery.Progress, error) {
	return applicationCall(ctx, p, raw, "events_reconcile_ack", func(tx *sql.Tx, r registration) (delivery.Progress, error) {
		progress, err := delivery.ReadProgress(ctx, tx, r.id)
		if err != nil {
			return progress, err
		}
		b, err := p.readBatch(ctx, tx, r, ref)
		if err != nil {
			return progress, err
		}
		if !b.acked {
			if b.received != len(b.Items) || b.Watermark < progress.Acked || b.Watermark > progress.Committed ||
				(b.Watermark > max(progress.Materialized, progress.Reconciled) && !progress.Reconcile) {
				return progress, authenticator.ErrReconcile
			}
			if _, err := tx.ExecContext(ctx, `UPDATE delivery_progress SET reconciled_seq=?,needs_reconcile=FALSE
				WHERE registration_id=?`, b.Watermark, r.id[:]); err != nil {
				return progress, err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE reconcile_batch SET acknowledged_at=? WHERE id=?", r.now, b.id[:]); err != nil {
				return progress, err
			}
			progress, err = delivery.ReadProgress(ctx, tx, r.id)
			if err != nil {
				return progress, err
			}
		}
		return progress, dbx.AuditRead(ctx, tx, uuid.Nil, uuid.Nil, uuid.Nil, r.id, "events_reconcile_ack")
	})
}
