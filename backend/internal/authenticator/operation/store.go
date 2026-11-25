package operation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"regexp"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/dbx"
	"open-auth/internal/engine"
)

type Store struct{ DB *sql.DB }

var idemPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{8,128}$`)

func ValidKey(key string) bool { return idemPattern.MatchString(key) }

type Result struct {
	ID                uuid.UUID `json:"id"`
	State             string    `json:"state,omitempty"`
	Login             string    `json:"login_name,omitempty"`
	Action            string    `json:"action_code,omitempty"`
	OIDCSecret        string    `json:"client_secret,omitempty"`
	AppCredential     string    `json:"application_credential,omitempty"`
	Operation         uuid.UUID `json:"operation_id"`
	SecretUnavailable bool      `json:"secret_unavailable,omitempty"`
	Version           string    `json:"version,omitempty"`
	Branding          *Branding `json:"branding,omitempty"`
}

type Branding struct {
	Name    string `json:"name"`
	HasLogo bool   `json:"has_logo"`
	Version uint64 `json:"branding_version,string"`
}

func (result Result) receipt() Result {
	result.SecretUnavailable = result.Action != "" || result.OIDCSecret != "" || result.AppCredential != ""
	result.Action, result.OIDCSecret, result.AppCredential = "", "", ""
	return result
}

// RecordSystem persists a terminal background operation in its business transaction.
func RecordSystem(ctx context.Context, tx *sql.Tx, name string, result Result) error {
	safe, err := json.Marshal(result.receipt())
	if err != nil {
		return err
	}
	hash := sha256.Sum256(result.ID[:])
	_, err = tx.ExecContext(ctx, `INSERT INTO operation_receipt
		(actor_scope,operation_name,idem_key,request_hash,operation_id,result_ref,result_code,safe_result,created_at)
		VALUES ('system:scheduled',?,?,?,?,?,'OK',?,UTC_TIMESTAMP(6))`,
		name, result.Operation.String(), hash[:], result.Operation[:], result.ID.String(), safe)
	return err
}

type change func(context.Context, *sql.Tx, uuid.UUID) (Result, error)

// HasReceipt lets external I/O skip work already committed by RunChecked.
func (p *Store) HasReceipt(ctx context.Context, scope, name, key string, input any) (bool, error) {
	if !idemPattern.MatchString(key) {
		return false, engine.ErrInput
	}
	data, err := json.Marshal(input)
	if err != nil {
		return false, err
	}
	hash := sha256.Sum256(data)
	var prior []byte
	err = p.DB.QueryRowContext(ctx, `SELECT request_hash FROM operation_receipt WHERE actor_scope=? AND operation_name=? AND idem_key=?`,
		scope, name, key).Scan(&prior)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if string(prior) != string(hash[:]) {
		return false, authenticator.ErrIdempotency
	}
	return true, nil
}

func (p *Store) Run(ctx context.Context, scope, name, key string, input any, run change) (Result, error) {
	return p.RunChecked(ctx, scope, name, key, input, nil, run)
}

// RunChecked revalidates the caller while the receipt transaction is open, including on replay.
func (p *Store) RunChecked(ctx context.Context, scope, name, key string, input any, check func(context.Context, *sql.Tx) error, run change) (Result, error) {
	var result Result
	if !idemPattern.MatchString(key) {
		return result, engine.ErrInput
	}
	data, err := json.Marshal(input)
	if err != nil {
		return result, err
	}
	hash := sha256.Sum256(data)
	tx, err := dbx.Begin(ctx, p.DB)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	id := uuid.New()
	_, err = tx.ExecContext(ctx, `INSERT INTO operation_receipt (actor_scope,operation_name,idem_key,request_hash,operation_id,result_code,created_at)
		VALUES (?,?,?,?,?,'PENDING',UTC_TIMESTAMP(6)) ON DUPLICATE KEY UPDATE idem_key=idem_key`, scope, name, key, hash[:], id[:])
	if err != nil {
		return result, err
	}
	var storedID uuid.UUID
	var storedHash, safe []byte
	if err := tx.QueryRowContext(ctx, `SELECT operation_id,request_hash,safe_result FROM operation_receipt WHERE actor_scope=? AND operation_name=? AND idem_key=? FOR UPDATE`,
		scope, name, key).Scan(&storedID, &storedHash, &safe); err != nil {
		return result, err
	}
	if check != nil {
		if err := check(ctx, tx); err != nil {
			return result, err
		}
	}
	if string(storedHash) != string(hash[:]) {
		return result, errors.Join(authenticator.ErrIdempotency, authenticator.ErrConflict)
	}
	if storedID != id {
		if err := json.Unmarshal(safe, &result); err != nil {
			return result, err
		}
		return result, tx.Commit()
	}
	result, err = run(ctx, tx, id)
	if err != nil {
		if errors.Is(err, authenticator.ErrForbidden) {
			if txErr := tx.Rollback(); txErr != nil {
				return Result{}, txErr
			}
			if a, parseErr := uuid.Parse(scope); parseErr == nil {
				if auditErr := p.auditDenial(ctx, a, name); auditErr != nil {
					return Result{}, auditErr
				}
			}
		}
		return Result{}, DomainError(err)
	}
	result.Operation = id
	safe, err = json.Marshal(result.receipt())
	if err != nil {
		return Result{}, err
	}
	_, err = tx.ExecContext(ctx, "UPDATE operation_receipt SET result_code='OK',result_ref=?,safe_result=? WHERE operation_id=?", result.ID.String(), safe, id[:])
	if err != nil {
		return Result{}, err
	}
	if err := tx.Commit(); err != nil {
		return Result{}, err
	}
	return result, nil
}

func (p *Store) auditDenial(ctx context.Context, a uuid.UUID, name string) error {
	tx, err := dbx.Begin(ctx, p.DB)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	dbx.RequestAudit(ctx).Actor = a
	if err := dbx.Audit(ctx, tx, uuid.Nil, uuid.Nil, name, "denied", "ACCESS_DENIED"); err != nil {
		return err
	}
	return tx.Commit()
}

func DomainError(err error) error {
	var e *mysql.MySQLError
	if errors.As(err, &e) && (e.Number == 1062 || e.Number == 1452) {
		return authenticator.ErrConflict
	}
	if errors.Is(err, sql.ErrNoRows) {
		return authenticator.ErrMissing
	}
	return err
}

func LookupByKey(ctx context.Context, tx *sql.Tx, actor uuid.UUID, key string) (Result, error) {
	var result Result
	if !idemPattern.MatchString(key) {
		return result, engine.ErrInput
	}
	rows, err := tx.QueryContext(ctx, "SELECT safe_result FROM operation_receipt WHERE actor_scope=? AND idem_key=? LIMIT 2", actor.String(), key)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return result, err
		}
		return result, authenticator.ErrMissing
	}
	var data []byte
	if err := rows.Scan(&data); err != nil {
		return result, err
	}
	if rows.Next() {
		return result, authenticator.ErrConflict
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	err = json.Unmarshal(data, &result)
	return result, err
}

func ValidReason(reason string) bool {
	return strings.TrimSpace(reason) != "" && len([]rune(reason)) <= 1000
}

func Audit(ctx context.Context, tx *sql.Tx, actor, org, target, reg, operation uuid.UUID, action string, reason ...string) error {
	id := uuid.New()
	var details []byte
	if len(reason) > 0 && reason[0] != "" {
		var err error
		details, err = json.Marshal(map[string]string{"reason": reason[0]})
		if err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_entry (id,occurred_at,retain_until,category,actor_id,acting_org_id,subject_id,registration_id,
		scope_org_id,action,outcome,result_code,operation_id,request_id,safe_details) VALUES (?,UTC_TIMESTAMP(6),TIMESTAMPADD(DAY,365,UTC_TIMESTAMP(6)),'business_write',
		?,?,?,?,?,?,'success','OK',?,?,?)`, id[:], dbx.NullableID(actor), dbx.NullableID(org), dbx.NullableID(target), dbx.NullableID(reg), dbx.NullableID(org), action, operation[:], dbx.NullableID(dbx.RequestID(ctx)), details)
	return err
}
