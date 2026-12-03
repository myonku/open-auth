package application

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json/v2"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"open-auth/appdirectory"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type DirectoryPolicy = appdirectory.DirectoryPolicy

type DirectoryConfig struct {
	DirectoryPolicy
	Roots  []uuid.UUID `json:"root_ids"`
	Duties bool        `json:"include_duties"`
}

type DirectoryConfiguration struct {
	DirectoryConfig
	Version uint64 `json:"expected_version,string"`
	Reason  string `json:"reason"`
}

type DirectoryStatus = appdirectory.DirectoryStatus

type DirectoryAdminView struct {
	DirectoryStatus
	Roots      []uuid.UUID `json:"root_ids"`
	Duties     bool        `json:"include_duties"`
	Snapshot   *uint64     `json:"snapshot_watermark,string,omitempty"`
	SourceAck  uint64      `json:"source_ack,string"`
	Pending    uint64      `json:"source_pending,string"`
	LagSeconds int64       `json:"lag_seconds"`
}

type directoryState struct {
	DirectoryStatus
	roots          []uuid.UUID
	duties         bool
	sourceAck      uint64
	sourceHigh     uint64
	sourceFloor    uint64
	storedRecovery uint64
}

func initializeDirectory(ctx context.Context, tx *sql.Tx, id uuid.UUID, preset string) error {
	local := "disabled"
	if preset == "administrative" {
		local = "maintenance"
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO app_directory (registration_id,preset,root_ids,local_accounts,epoch)
		VALUES (?,?,JSON_ARRAY(),?,?)`, id[:], preset, local, uuid.Nil[:])
	return err
}

func (p *Service) ConfigureDirectory(ctx context.Context, a session.Actor, id uuid.UUID, key string, in DirectoryConfiguration) (operation.Result, error) {
	if !a.System {
		return operation.Result{}, authenticator.ErrForbidden
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if id == uuid.Nil || in.Version == 0 || !operation.ValidReason(in.Reason) || !in.DirectoryConfig.valid() {
		return operation.Result{}, engine.ErrInput
	}
	in.Roots = append([]uuid.UUID{}, in.Roots...)
	slices.SortFunc(in.Roots, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	if len(slices.Compact(slices.Clone(in.Roots))) != len(in.Roots) || slices.Contains(in.Roots, uuid.Nil) {
		return operation.Result{}, engine.ErrInput
	}
	const action = "registration_directory_configure"
	return p.operations.RunChecked(ctx, a.ID.String(), action, key, struct {
		ID    uuid.UUID
		Input DirectoryConfiguration
	}{id, in}, func(ctx context.Context, tx *sql.Tx) error {
		return session.LockActor(ctx, tx, a)
	}, func(ctx context.Context, tx *sql.Tx, op uuid.UUID) (operation.Result, error) {
		// Roots are checked under the registration configuration transaction.
		// They are identifiers for immutable branches, including after archival.
		d, err := lockDirectoryState(ctx, tx, id)
		if err != nil {
			return operation.Result{}, err
		}
		r, err := lockRegistration(ctx, tx, id)
		if err != nil {
			return operation.Result{}, err
		}
		if r.state == "closed" || r.due() {
			return operation.Result{}, authenticator.ErrTerminal
		}
		if r.version != in.Version {
			return operation.Result{}, authenticator.ErrVersion
		}
		if in.Permission != "none" && len(in.Roots) == 0 {
			in.Roots = []uuid.UUID{r.base}
		}
		for _, root := range in.Roots {
			chain, err := organization.Hierarchy(ctx, tx, root)
			if err != nil {
				return operation.Result{}, err
			}
			if slices.ContainsFunc(chain, func(o organization.Organization) bool { return o.State != "active" }) {
				return operation.Result{}, authenticator.ErrConflict
			}
		}
		roots, err := json.Marshal(in.Roots)
		if err != nil {
			return operation.Result{}, err
		}
		epoch := uuid.New()
		if _, err := tx.ExecContext(ctx, `UPDATE app_directory SET preset=?,permission=?,local_accounts=?,root_ids=?,include_duties=?,
			scope_version=scope_version+1,epoch=?,ready=FALSE,source_ack=0,snapshot_watermark=NULL,ack_seq=0,delivered_seq=0,last_ack_at=NULL WHERE registration_id=?`,
			in.Preset, in.Permission, in.LocalAccounts, roots, in.Duties, epoch[:], id[:]); err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_directory_snapshot WHERE registration_id=?`, id[:]); err != nil {
			return operation.Result{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE app_registration SET version=version+1 WHERE id=?`, id[:]); err != nil {
			return operation.Result{}, err
		}
		if err := operation.Audit(ctx, tx, a.ID, r.base, uuid.Nil, id, op, action, in.Reason); err != nil {
			return operation.Result{}, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE audit_entry SET safe_details=JSON_SET(safe_details,'$.registration_version',?,'$.scope_version',?,
			'$.preset',?,'$.permission',?,'$.root_ids',CAST(? AS JSON),'$.include_duties',?,'$.local_accounts',?) WHERE operation_id=? AND action=?`,
			strconv.FormatUint(r.version+1, 10), strconv.FormatUint(d.ScopeVersion+1, 10), in.Preset, in.Permission, roots, in.Duties, in.LocalAccounts, op[:], action)
		return operation.Result{ID: id, State: r.state, Version: strconv.FormatUint(r.version+1, 10)}, err
	})
}

func (c DirectoryConfig) valid() bool {
	if len(c.Roots) > 64 || (c.Permission == "none" && len(c.Roots) != 0) || (c.Duties && c.Permission != "mirror") {
		return false
	}
	switch c.Preset {
	case "administrative":
		return (c.Permission == "mirror" || c.Permission == "none") && c.LocalAccounts == "maintenance"
	case "production":
		return (c.Permission == "lookup" || c.Permission == "none") && (c.LocalAccounts == "disabled" || c.LocalAccounts == "unmapped")
	}
	return false
}

func lockDirectoryState(ctx context.Context, tx *sql.Tx, id uuid.UUID) (directoryState, error) {
	out := directoryState{DirectoryStatus: DirectoryStatus{Registration: id}}
	var roots []byte
	err := tx.QueryRowContext(ctx, `SELECT preset,permission,local_accounts,root_ids,include_duties,scope_version,epoch,
		recovery_generation,ready,source_ack,ack_seq,delivered_seq,last_ack_at FROM app_directory WHERE registration_id=? FOR UPDATE`, id[:]).
		Scan(&out.Preset, &out.Permission, &out.LocalAccounts, &roots, &out.duties, &out.ScopeVersion, &out.Epoch,
			&out.storedRecovery, &out.Ready, &out.sourceAck, &out.Acked, &out.Delivered, &out.LastAck)
	if err != nil {
		return out, operation.DomainError(err)
	}
	err = json.Unmarshal(roots, &out.roots)
	return out, err
}

func (p *Service) AdminDirectory(ctx context.Context, a session.Actor, id uuid.UUID) (DirectoryAdminView, error) {
	var out DirectoryAdminView
	if !a.System {
		return out, authenticator.ErrForbidden
	}
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return out, err
	}
	d, err := lockDirectoryState(ctx, tx, id)
	if err != nil {
		return out, err
	}
	r, err := readRegistration(ctx, tx, id, "")
	if err != nil {
		return out, err
	}
	if err := readDirectoryProgress(ctx, tx, r, &d); err != nil {
		return out, err
	}
	out = DirectoryAdminView{DirectoryStatus: d.DirectoryStatus, Roots: d.roots, Duties: d.duties, SourceAck: d.sourceAck}
	err = tx.QueryRowContext(ctx, `SELECT (SELECT snapshot_watermark FROM app_directory WHERE registration_id=?),
		GREATEST(high_seq,?)-?,COALESCE((SELECT GREATEST(0,TIMESTAMPDIFF(SECOND,committed_at,UTC_TIMESTAMP(6)))
		FROM directory_outbox WHERE seq>? ORDER BY seq LIMIT 1),0) FROM directory_clock WHERE singleton=1`,
		id[:], d.sourceAck, d.sourceAck, d.sourceAck).Scan(&out.Snapshot, &out.Pending, &out.LagSeconds)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func readDirectoryProgress(ctx context.Context, tx *sql.Tx, r registration, d *directoryState) error {
	d.State = r.state
	err := tx.QueryRowContext(ctx, `SELECT r.generation,c.pruned_through,c.high_seq FROM recovery_state r JOIN directory_clock c
		ON c.singleton=r.singleton WHERE r.singleton=1`).Scan(&d.Recovery, &d.sourceFloor, &d.sourceHigh)
	d.Ready = d.Ready && d.storedRecovery == d.Recovery && d.sourceAck >= d.sourceFloor && d.sourceAck <= d.sourceHigh && r.state == "active"
	return err
}

func directoryCall[T any](ctx context.Context, p *Service, raw, action, permission string, isolation sql.IsolationLevel,
	run func(*sql.Tx, directoryState) (T, error)) (T, error) {
	var out T
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{Isolation: isolation})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	match, err := findCredential(ctx, tx, p.keys, raw)
	if err != nil {
		return out, err
	}
	d, err := lockDirectoryState(ctx, tx, match.Registration)
	if err != nil {
		return out, err
	}
	// Status uses the current registration, including when pause or resume
	// commits while this request is waiting for the directory lock.
	lock := ""
	if permission == "" {
		lock = " FOR SHARE"
	}
	r, err := readRegistration(ctx, tx, match.Registration, lock)
	if err != nil {
		return out, err
	}
	if !p.validCredential(r, raw) {
		return out, authenticator.ErrAppCredential
	}
	if err := readDirectoryProgress(ctx, tx, r, &d); err != nil {
		return out, err
	}
	if permission != "" && (r.state != "active" || d.Permission != permission) {
		return out, authenticator.ErrForbidden
	}
	out, runErr := run(tx, d)
	if permission != "" {
		// Take a shared registration lock at commit so snapshot generation
		// and directory delivery do not hold up safety-event delivery.
		current, err := readRegistration(ctx, tx, r.id, " FOR SHARE")
		if err != nil {
			return out, err
		}
		if !p.validCredential(current, raw) {
			return out, authenticator.ErrAppCredential
		}
		if current.state != "active" {
			return out, authenticator.ErrForbidden
		}
	}
	if runErr != nil {
		return out, runErr
	}
	var recovery uint64
	if err := tx.QueryRowContext(ctx, `SELECT generation FROM recovery_state WHERE singleton=1 FOR SHARE`).Scan(&recovery); err != nil {
		return out, err
	}
	if recovery != d.Recovery {
		return out, authenticator.ErrReconcile
	}
	if err := dbx.AuditRead(ctx, tx, uuid.Nil, uuid.Nil, uuid.Nil, r.id, action); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (p *Service) DirectoryStatus(ctx context.Context, raw string) (DirectoryStatus, error) {
	return directoryCall(ctx, p, raw, "directory_status", "", sql.LevelReadCommitted, func(_ *sql.Tx, d directoryState) (DirectoryStatus, error) {
		return d.DirectoryStatus, nil
	})
}
