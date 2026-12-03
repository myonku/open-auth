package appdirectory

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/google/uuid"
)

func validPersonStatus(value PersonStatus) bool {
	return value.Issuer != "" && utf8.RuneCountInString(value.Issuer) <= 255 &&
		value.Subject != "" && utf8.RuneCountInString(value.Subject) <= 255 &&
		slices.Contains([]string{"pending", "active", "disabled"}, value.State)
}

func clearProjection(ctx context.Context, tx *sql.Tx, reg string) error {
	for _, query := range []string{
		"DELETE FROM open_auth_directory_relation WHERE registration_id=?",
		"DELETE FROM open_auth_directory_person WHERE registration_id=?",
		"DELETE FROM open_auth_directory_org WHERE registration_id=?",
		"DELETE FROM open_auth_directory_inbox WHERE registration_id=?",
	} {
		if _, err := tx.ExecContext(ctx, query, reg); err != nil {
			return err
		}
	}
	return nil
}

func validateProjection(ctx context.Context, tx *sql.Tx, reg string) error {
	var valid bool
	err := tx.QueryRowContext(ctx, `WITH RECURSIVE tree (id) AS (
		SELECT id FROM open_auth_directory_org WHERE registration_id=? AND parent_id IS NULL
		UNION DISTINCT
		SELECT o.id FROM open_auth_directory_org o JOIN tree t ON t.id=o.parent_id WHERE o.registration_id=?
	) SELECT (SELECT COUNT(*) FROM tree)=(SELECT COUNT(*) FROM open_auth_directory_org WHERE registration_id=?)
		AND NOT EXISTS(SELECT 1 FROM open_auth_directory_person p WHERE registration_id=? AND NOT EXISTS(
			SELECT 1 FROM open_auth_directory_relation r WHERE r.registration_id=p.registration_id AND r.issuer=p.issuer AND r.subject=p.subject
		)) AND NOT EXISTS(SELECT 1 FROM open_auth_directory_relation r JOIN open_auth_directory_org o
			ON o.registration_id=r.registration_id AND o.id=r.organization_id WHERE r.registration_id=? AND o.state<>'active')`,
		reg, reg, reg, reg, reg).Scan(&valid)
	if err == nil && !valid {
		return errors.New("inconsistent directory projection")
	}
	return err
}

func installItem(ctx context.Context, tx *sql.Tx, reg string, item SnapshotItem) error {
	switch {
	case item.Organization != nil && item.Person == nil && item.Relation == nil:
		return putOrganization(ctx, tx, reg, *item.Organization, false)
	case item.Organization == nil && item.Person != nil && item.Relation == nil:
		return putPerson(ctx, tx, reg, *item.Person, false)
	case item.Organization == nil && item.Person == nil && item.Relation != nil:
		return putRelation(ctx, tx, reg, item.Relation.Identity, item.Relation.Relation)
	default:
		return errors.New("invalid directory snapshot item")
	}
}

func putOrganization(ctx context.Context, tx *sql.Tx, reg string, org Organization, update bool) error {
	if org.ID == uuid.Nil || org.Name == "" || (org.Parent != nil && (*org.Parent == uuid.Nil || *org.Parent == org.ID)) {
		return errors.New("invalid directory organization")
	}
	var parent *string
	if org.Parent != nil {
		value := org.Parent.String()
		parent = &value
	}
	query := `INSERT INTO open_auth_directory_org (registration_id,id,parent_id,kind,name,state) VALUES (?,?,?,?,?,?)`
	if update {
		query += ` AS incoming ON DUPLICATE KEY UPDATE
			parent_id=incoming.parent_id,kind=incoming.kind,name=incoming.name,state=incoming.state`
	}
	_, err := tx.ExecContext(ctx, query, reg, org.ID.String(), parent, org.Kind, org.Name, org.State)
	return err
}

func putPerson(ctx context.Context, tx *sql.Tx, reg string, person Person, update bool) error {
	if !validPersonStatus(person.PersonStatus) || person.DisplayName == "" {
		return errors.New("invalid directory person")
	}
	query := `INSERT INTO open_auth_directory_person (registration_id,issuer,subject,display_name,state,frozen) VALUES (?,?,?,?,?,?)`
	if update {
		query += ` AS incoming ON DUPLICATE KEY UPDATE display_name=incoming.display_name,state=incoming.state,frozen=incoming.frozen`
	}
	_, err := tx.ExecContext(ctx, query, reg, person.Issuer, person.Subject, person.DisplayName, person.State, person.Frozen)
	return err
}

func putRelation(ctx context.Context, tx *sql.Tx, reg string, who Identity, relation Relation) error {
	if relation.ID == uuid.Nil || relation.Organization == uuid.Nil || (relation.Kind != "membership" && relation.Kind != "duty") {
		return errors.New("invalid directory relationship")
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO open_auth_directory_relation (registration_id,id,kind,organization_id,issuer,subject)
		VALUES (?,?,?,?,?,?)`, reg, relation.ID.String(), relation.Kind, relation.Organization.String(), who.Issuer, who.Subject)
	return err
}

func applyBatch(ctx context.Context, conn *sql.Conn, reg string, seq uint64, events []Event) (uint64, error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return seq, err
	}
	defer tx.Rollback()
	for index, event := range events {
		if event.ID == uuid.Nil || event.Seq == 0 || event.At.IsZero() || (index > 0 && event.Seq != events[index-1].Seq+1) {
			return seq, errors.New("invalid directory event")
		}
		if event.Seq <= seq {
			var previous uuid.UUID
			err := tx.QueryRowContext(ctx, `SELECT event_id FROM open_auth_directory_inbox WHERE registration_id=? AND seq=?`, reg, event.Seq).Scan(&previous)
			if err != nil || previous != event.ID {
				return seq, errors.New("directory replay does not match the Inbox")
			}
			continue
		}
		if event.Seq != seq+1 {
			return seq, errors.New("directory event gap")
		}
		if err := applyEvent(ctx, tx, reg, event.Changes); err != nil {
			return seq, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO open_auth_directory_inbox (registration_id,seq,event_id) VALUES (?,?,?)`, reg, event.Seq, event.ID.String()); err != nil {
			return seq, err
		}
		seq = event.Seq
	}
	if err := validateProjection(ctx, tx, reg); err != nil {
		return seq, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE open_auth_directory_state SET seq=? WHERE registration_id=?`, seq, reg); err != nil {
		return seq, err
	}
	return seq, tx.Commit()
}

func applyEvent(ctx context.Context, tx *sql.Tx, reg string, changes Changes) error {
	for _, org := range changes.Organizations {
		if err := putOrganization(ctx, tx, reg, org, true); err != nil {
			return err
		}
	}
	for _, item := range changes.People {
		if item.Issuer == "" || item.Subject == "" || (item.Person == nil) != (len(item.Relations) == 0) {
			return errors.New("invalid directory person update")
		}
		if item.Person == nil {
			if _, err := tx.ExecContext(ctx, `DELETE FROM open_auth_directory_person WHERE registration_id=? AND issuer=? AND subject=?`,
				reg, item.Issuer, item.Subject); err != nil {
				return err
			}
			continue
		}
		if item.Person.Identity != item.Identity {
			return errors.New("directory person update has inconsistent identities")
		}
		if err := putPerson(ctx, tx, reg, *item.Person, true); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM open_auth_directory_relation WHERE registration_id=? AND issuer=? AND subject=?`,
			reg, item.Issuer, item.Subject); err != nil {
			return err
		}
		for _, relation := range item.Relations {
			if err := putRelation(ctx, tx, reg, item.Identity, relation); err != nil {
				return err
			}
		}
	}
	return nil
}
