// Package directory keeps the administrative facts used by the application directory.
package directory

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"slices"

	"github.com/google/uuid"
	"open-auth/appdirectory"
	"open-auth/internal/dbx"
)

type Organization = appdirectory.Organization
type Person = appdirectory.Person
type Relation = appdirectory.Relation
type PersonUpdate = appdirectory.PersonUpdate
type Changes = appdirectory.Changes

type organizationFact struct {
	Organization
	Lineage []uuid.UUID `json:"lineage"`
}

type relationFact struct {
	Relation
	Lineage []uuid.UUID `json:"lineage"`
}

type personFact struct {
	Person
	Relations []relationFact `json:"relations"`
	Removed   *relationFact  `json:"removed,omitempty"`
}

type Facts struct {
	Organization *organizationFact `json:"organization,omitempty"`
	People       []personFact      `json:"people"`
}

type AffectedPerson struct {
	ID                 uuid.UUID
	FormerOrganization uuid.UUID
	FormerDuty         bool
}

func lineage(values ...uuid.UUID) []uuid.UUID {
	return slices.DeleteFunc(values, func(id uuid.UUID) bool { return id == uuid.Nil })
}

const ancestors = `LEFT JOIN organization p1 ON p1.id=o.parent_id
	LEFT JOIN organization p2 ON p2.id=p1.parent_id LEFT JOIN organization p3 ON p3.id=p2.parent_id`

func readOrganization(ctx context.Context, tx *sql.Tx, id uuid.UUID) (organizationFact, error) {
	var out organizationFact
	var p1, p2, p3 uuid.UUID
	err := tx.QueryRowContext(ctx, `SELECT o.id,o.kind,o.name,o.state,p1.id,p2.id,p3.id
		FROM organization o `+ancestors+` WHERE o.id=?`, id[:]).Scan(&out.ID, &out.Kind, &out.Name, &out.State, &p1, &p2, &p3)
	out.Lineage = lineage(id, p1, p2, p3)
	if p1 != uuid.Nil {
		out.Parent = &p1
	}
	return out, err
}

func readPerson(ctx context.Context, tx *sql.Tx, affected AffectedPerson) (personFact, error) {
	var out personFact
	err := tx.QueryRowContext(ctx, `SELECT e.issuer,e.subject,a.display_name,a.state,a.frozen FROM account a
		JOIN engine_subject e ON e.account_id=a.id WHERE `+standard+` AND a.id=?`, affected.ID[:]).
		Scan(&out.Issuer, &out.Subject, &out.DisplayName, &out.State, &out.Frozen)
	if err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.kind,o.id,p1.id,p2.id,p3.id FROM (
		SELECT id,org_id,'membership' AS kind FROM membership WHERE account_id=? AND live_slot=1
		UNION ALL SELECT id,org_id,'duty' FROM admin_duty WHERE account_id=? AND live_slot=1
	) r JOIN organization o ON o.id=r.org_id `+ancestors+` WHERE o.state='active' ORDER BY r.kind,r.id`, affected.ID[:], affected.ID[:])
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var fact relationFact
		var p1, p2, p3 uuid.UUID
		if err := rows.Scan(&fact.ID, &fact.Kind, &fact.Organization, &p1, &p2, &p3); err != nil {
			return out, err
		}
		fact.Lineage = lineage(fact.Organization, p1, p2, p3)
		out.Relations = append(out.Relations, fact)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if affected.FormerOrganization != uuid.Nil {
		org, err := readOrganization(ctx, tx, affected.FormerOrganization)
		if err != nil {
			return out, err
		}
		kind := "membership"
		if affected.FormerDuty {
			kind = "duty"
		}
		out.Removed = &relationFact{Relation: Relation{Kind: kind}, Lineage: org.Lineage}
	}
	return out, nil
}

// Publish appends one complete source change at the end of its business transaction.
// The clock row serializes only journal commits. Reads of facts precede its lock.
func Publish(ctx context.Context, tx *sql.Tx, op, organization uuid.UUID, affected ...AffectedPerson) error {
	var facts Facts
	if organization != uuid.Nil {
		value, err := readOrganization(ctx, tx, organization)
		if err != nil {
			return err
		}
		facts.Organization = &value
	}
	for _, change := range affected {
		if change.ID == uuid.Nil {
			continue
		}
		value, err := readPerson(ctx, tx, change)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if len(value.Relations) > 0 || value.Removed != nil {
			facts.People = append(facts.People, value)
		}
	}
	if facts.Organization == nil && len(facts.People) == 0 {
		return nil
	}
	payload, err := json.Marshal(facts)
	if err != nil {
		return err
	}
	var seq uint64
	if err := tx.QueryRowContext(ctx, `SELECT high_seq FROM directory_clock WHERE singleton=1 FOR UPDATE`).Scan(&seq); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE directory_clock SET high_seq=? WHERE singleton=1`, seq+1); err != nil {
		return err
	}
	id := uuid.New()
	_, err = tx.ExecContext(ctx, `INSERT INTO directory_outbox (seq,event_id,operation_id,committed_at,payload) VALUES (?,?,?,UTC_TIMESTAMP(6),?)`,
		seq+1, id[:], op[:], payload)
	return err
}

func (f Facts) Project(roots []uuid.UUID, duties bool) Changes {
	out := Changes{Organizations: []Organization{}, People: []PersonUpdate{}}
	visible := func(path []uuid.UUID) bool {
		return slices.ContainsFunc(path, func(id uuid.UUID) bool { return slices.Contains(roots, id) })
	}
	if fact := f.Organization; fact != nil && visible(fact.Lineage) {
		org := fact.Organization
		if !visible(fact.Lineage[1:]) {
			org.Parent = nil
		}
		out.Organizations = append(out.Organizations, org)
	}
	for _, fact := range f.People {
		person := PersonUpdate{Identity: fact.Identity, Relations: []Relation{}}
		for _, relation := range fact.Relations {
			if (duties || relation.Kind != "duty") && visible(relation.Lineage) {
				person.Relations = append(person.Relations, relation.Relation)
			}
		}
		if len(person.Relations) > 0 {
			person.Person = &fact.Person
		} else if fact.Removed == nil || (!duties && fact.Removed.Kind == "duty") || !visible(fact.Removed.Lineage) {
			continue
		}
		out.People = append(out.People, person)
	}
	return out
}

// Prune reclaims a contiguous expired prefix and old snapshot pages in bounded batches.
func Prune(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM app_directory_snapshot WHERE expires_at<=UTC_TIMESTAMP(6) ORDER BY expires_at LIMIT 8`); err != nil {
		return err
	}
	tx, err := dbx.Begin(ctx, db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var floor, next uint64
	if err := tx.QueryRowContext(ctx, `SELECT pruned_through FROM directory_clock WHERE singleton=1 FOR UPDATE`).Scan(&floor); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MIN(IF(committed_at>=TIMESTAMPADD(DAY,-7,UTC_TIMESTAMP(6)),seq,NULL))-1,MAX(seq),?) FROM (
		SELECT seq,committed_at FROM directory_outbox WHERE seq>? ORDER BY seq LIMIT 256
	) expired`, floor, floor).Scan(&next); err != nil {
		return err
	}
	if next != floor {
		if _, err := tx.ExecContext(ctx, `DELETE FROM directory_outbox WHERE seq>? AND seq<=?`, floor, next); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE directory_clock SET pruned_through=? WHERE singleton=1`, next); err != nil {
			return err
		}
	}
	return tx.Commit()
}
