package appinbox

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type event struct {
	Schema  int     `json:"schema_version"`
	ID      string  `json:"event_id"`
	Reg     string  `json:"registration_id"`
	Epoch   string  `json:"stream_epoch"`
	Seq     uint64  `json:"seq,string"`
	Type    string  `json:"type"`
	Scope   string  `json:"scope"`
	Subject string  `json:"subject"`
	Cutoff  *uint64 `json:"instant_cutoff,string"`
	Mode    string  `json:"revocation_mode"`
}

func (e event) valid() bool {
	if e.Schema != 1 || e.ID == "" || e.Seq == 0 {
		return false
	}
	switch e.Type {
	case "watermark":
		return e.Scope == "registration" && e.Cutoff == nil && e.Subject == ""
	case "eligibility_changed":
		return e.Scope == "subject" && e.Subject != "" && e.Cutoff == nil && e.Mode == "normal"
	case "display_name_changed":
		return e.Scope == "subject" && e.Subject != "" && e.Cutoff == nil
	case "access_revoked":
		return e.Scope == "subject" && e.Subject != "" && e.Mode == "instant" && e.Cutoff != nil && *e.Cutoff == e.Seq
	case "registration_changed":
		return e.Scope == "registration" && (e.Mode == "normal" && e.Cutoff == nil ||
			e.Mode == "instant" && e.Cutoff != nil && *e.Cutoff == e.Seq)
	default:
		return false
	}
}

func (c *Consumer) apply(ctx context.Context, p progress, events []event) (uint64, error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var epoch string
	var local uint64
	err = tx.QueryRowContext(ctx, "SELECT stream_epoch,seq FROM open_auth_stream WHERE registration_id=? FOR UPDATE", c.registration).Scan(&epoch, &local)
	if err != nil {
		return 0, err
	}
	if epoch != p.epoch {
		return 0, errors.New("inbox epoch changed")
	}
	through := p.seq
	for _, e := range events {
		if e.Reg != c.registration || e.Epoch != epoch || !e.valid() || e.Seq != through+1 {
			return 0, errors.New("unknown or non-contiguous event; processing stopped")
		}
		through = e.Seq
		if e.Seq <= local {
			continue
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO open_auth_inbox(registration_id,stream_epoch,seq,event_id) VALUES (?,?,?,?)`,
			c.registration, epoch, e.Seq, e.ID)
		if err != nil {
			return 0, err
		}
		if e.Cutoff != nil {
			if e.Scope == "subject" {
				err = c.subjectCutoff(ctx, tx, e.Subject, *e.Cutoff)
			} else {
				_, err = tx.ExecContext(ctx, "UPDATE open_auth_stream SET instant_cutoff=GREATEST(instant_cutoff,?) WHERE registration_id=?", *e.Cutoff, c.registration)
			}
			if err != nil {
				return 0, err
			}
		}
	}
	_, err = tx.ExecContext(ctx, "UPDATE open_auth_stream SET seq=GREATEST(seq,?) WHERE registration_id=?", through, c.registration)
	if err != nil {
		return 0, err
	}
	return through, tx.Commit()
}

func (c *Consumer) subjectCutoff(ctx context.Context, tx *sql.Tx, subject string, seq uint64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO open_auth_subject_cutoff(registration_id,subject,instant_cutoff) VALUES (?,?,?)
		ON DUPLICATE KEY UPDATE instant_cutoff=GREATEST(instant_cutoff,?)`, c.registration, subject, seq, seq)
	return err
}

type snapshot struct {
	Ref       string         `json:"snapshot_ref"`
	Epoch     string         `json:"stream_epoch"`
	Watermark uint64         `json:"watermark,string"`
	Cutoff    uint64         `json:"instant_cutoff,string"`
	Expires   time.Time      `json:"expires_at"`
	Next      *int           `json:"next_offset"`
	Items     []snapshotItem `json:"items"`
}

type snapshotItem struct {
	Subject string `json:"sub"`
	Cutoff  uint64 `json:"instant_cutoff,string"`
}

func (c *Consumer) reconcile(ctx context.Context, epoch string, expected progress, reason string) error {
	var first snapshot
	if err := c.post(ctx, "/events/reconcile", map[string]string{"reason": reason}, &first); err != nil {
		return err
	}
	if first.Epoch != epoch || first.Ref == "" || first.Cutoff > first.Watermark {
		return errors.New("invalid snapshot")
	}
	items := first.Items
	for next := first.Next; next != nil; {
		var page snapshot
		if *next != len(items) {
			return errors.New("snapshot page gap")
		}
		if err := c.post(ctx, "/events/reconcile", struct {
			Ref    string `json:"snapshot_ref"`
			Offset int    `json:"offset"`
		}{first.Ref, *next}, &page); err != nil {
			return err
		}
		if page.Epoch != epoch || page.Ref != first.Ref || page.Watermark != first.Watermark ||
			page.Cutoff != first.Cutoff || !page.Expires.Equal(first.Expires) || len(page.Items) == 0 {
			return errors.New("snapshot changed between pages")
		}
		items = append(items, page.Items...)
		next = page.Next
	}
	if err := c.persistSnapshot(ctx, first, expected, items); err != nil {
		return err
	}
	return c.confirmBaseline(ctx, first.Ref)
}

func (c *Consumer) persistSnapshot(ctx context.Context, s snapshot, expected progress, items []snapshotItem) error {
	if !s.Expires.After(time.Now()) {
		return errors.New("snapshot expired")
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO open_auth_stream(registration_id,stream_epoch) VALUES (?,'')
		ON DUPLICATE KEY UPDATE registration_id=registration_id`, c.registration); err != nil {
		return err
	}
	var epoch string
	var seq uint64
	if err := tx.QueryRowContext(ctx, "SELECT stream_epoch,seq FROM open_auth_stream WHERE registration_id=? FOR UPDATE", c.registration).
		Scan(&epoch, &seq); err != nil {
		return err
	}
	if epoch != expected.epoch || (epoch == s.Epoch && seq > s.Watermark) {
		return errors.New("inbox advanced during reconciliation")
	}
	if epoch != s.Epoch {
		if _, err := tx.ExecContext(ctx, "DELETE FROM open_auth_subject_cutoff WHERE registration_id=?", c.registration); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE open_auth_stream SET instant_cutoff=0 WHERE registration_id=?", c.registration); err != nil {
			return err
		}
	}
	for _, item := range items {
		if item.Subject == "" || item.Cutoff > s.Watermark {
			return errors.New("invalid snapshot subject")
		}
		if item.Cutoff > 0 {
			if err := c.subjectCutoff(ctx, tx, item.Subject, item.Cutoff); err != nil {
				return err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE open_auth_stream SET stream_epoch=?,seq=?,instant_cutoff=GREATEST(instant_cutoff,?),
		snapshot_ref=?,reconciled_at=UTC_TIMESTAMP(6) WHERE registration_id=?`, s.Epoch, s.Watermark, s.Cutoff, s.Ref, c.registration)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (c *Consumer) confirmBaseline(ctx context.Context, ref string) error {
	if err := c.post(ctx, "/events/reconcile/ack", map[string]string{"snapshot_ref": ref}, &struct{}{}); err != nil {
		return err
	}
	_, err := c.db.ExecContext(ctx, `UPDATE open_auth_stream SET snapshot_ref=NULL
		WHERE registration_id=? AND snapshot_ref=?`, c.registration, ref)
	return err
}
