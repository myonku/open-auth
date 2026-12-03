package directorypilot

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"open-auth/appdirectory"
)

func (p *Service) maintenance(w http.ResponseWriter, r *http.Request, preset string) (string, appdirectory.DirectoryStatus, bool) {
	current, ok := p.current(w, r)
	if !ok {
		return "", appdirectory.DirectoryStatus{}, false
	}
	if current.Kind != "maintenance" || p.cfg.Preset != preset {
		fail(w, 403)
		return "", appdirectory.DirectoryStatus{}, false
	}
	policy, ok := p.activePolicy(r.Context())
	if !ok {
		fail(w, 403)
		return "", policy, false
	}
	return current.ID, policy, true
}

func (p *Service) commitPersonnel(w http.ResponseWriter, r *http.Request, tx *sql.Tx, scopeVersion uint64) bool {
	policy, ok := p.activePolicy(r.Context())
	if !ok || policy.ScopeVersion != scopeVersion {
		fail(w, 403)
		return false
	}
	if err := tx.Commit(); err != nil {
		fail(w, 503)
		return false
	}
	return true
}

func (p *Service) projection(w http.ResponseWriter, r *http.Request) {
	_, status, ok := p.maintenance(w, r, Administrative)
	if !ok {
		return
	}
	if status.Permission != "mirror" || !status.Ready {
		fail(w, 409)
		return
	}
	ctx := r.Context()
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		fail(w, 503)
		return
	}
	defer tx.Rollback()
	reg := p.cfg.Registration.String()
	var active bool
	err = tx.QueryRowContext(ctx, `SELECT active AND epoch=? FROM open_auth_directory_state WHERE registration_id=?`, status.Epoch.String(), reg).Scan(&active)
	if err != nil || !active {
		fail(w, 409)
		return
	}
	type projectedPerson struct {
		person
		appdirectory.PersonStatus
	}
	out := struct {
		People        []projectedPerson `json:"people"`
		Organizations uint64            `json:"organization_count"`
		Relationships uint64            `json:"relation_count"`
	}{People: []projectedPerson{}}
	err = tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM open_auth_directory_org WHERE registration_id=?),
		(SELECT COUNT(*) FROM open_auth_directory_relation WHERE registration_id=?)`, reg, reg).Scan(&out.Organizations, &out.Relationships)
	if err != nil {
		fail(w, 503)
		return
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id,a.kind,m.display_name,m.issuer,m.subject,m.state,m.frozen FROM open_auth_directory_person m
		JOIN pilot_person a ON a.issuer=m.issuer AND a.subject=m.subject WHERE m.registration_id=? ORDER BY a.id LIMIT 1000`, reg)
	if err != nil {
		fail(w, 503)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var item projectedPerson
		if err := rows.Scan(&item.ID, &item.Kind, &item.Name, &item.Issuer, &item.Subject, &item.State, &item.Frozen); err != nil {
			fail(w, 503)
			return
		}
		out.People = append(out.People, item)
	}
	if rows.Err() != nil || tx.Commit() != nil {
		fail(w, 503)
		return
	}
	reply(w, 200, out)
}

func label(name string) (string, bool) {
	name = strings.TrimSpace(name)
	return name, name != "" && utf8.RuneCountInString(name) <= 160
}

func (p *Service) organization(w http.ResponseWriter, r *http.Request) {
	_, policy, ok := p.maintenance(w, r, Production)
	if !ok {
		return
	}
	var in struct{ Name string }
	if !read(w, r, &in) {
		fail(w, 400)
		return
	}
	name, ok := label(in.Name)
	if !ok {
		fail(w, 400)
		return
	}
	id := uuid.NewString()
	ctx := r.Context()
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, 503)
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO pilot_org VALUES (?,?)", id, name); err != nil {
		fail(w, 503)
		return
	}
	if p.commitPersonnel(w, r, tx, policy.ScopeVersion) {
		reply(w, 201, map[string]string{"id": id})
	}
}

type newPerson struct {
	Name     string                 `json:"display_name"`
	Identity *appdirectory.Identity `json:"identity"`
	Login    string                 `json:"login"`
	Password string                 `json:"password"`
}

type verifiedPerson struct {
	person
	identity *appdirectory.Identity
	login    *string
	hash     []byte
}

func (p *Service) preparePerson(ctx context.Context, in newPerson, allowLocal bool) (verifiedPerson, error) {
	name, ok := label(in.Name)
	if !ok {
		return verifiedPerson{}, errors.New("invalid person")
	}
	out := verifiedPerson{person: person{ID: uuid.NewString(), Name: name, Kind: "unmapped"}, identity: in.Identity}
	switch {
	case in.Identity != nil:
		if in.Login != "" || in.Password != "" {
			return out, errors.New("invalid mapped personnel")
		}
		if _, err := p.directory.Lookup(ctx, *in.Identity); err != nil {
			return out, err
		}
		out.Kind = "mapped"
	case in.Login != "" || in.Password != "":
		if !validLogin(in.Login, in.Password) || !allowLocal {
			return out, errors.New("local login unavailable")
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
		if err != nil {
			return out, err
		}
		out.login, out.hash = &in.Login, hash
	}
	return out, nil
}

func (p *Service) addPeople(batch bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, policy, ok := p.maintenance(w, r, Production)
		if !ok {
			return
		}
		var items []newPerson
		if batch {
			var input struct{ People []newPerson }
			if !read(w, r, &input) || len(input.People) == 0 || len(input.People) > 50 {
				fail(w, 400)
				return
			}
			items = input.People
		} else {
			var input newPerson
			if !read(w, r, &input) {
				fail(w, 400)
				return
			}
			items = []newPerson{input}
		}
		ctx := r.Context()
		values := make([]verifiedPerson, 0, len(items))
		for _, item := range items {
			value, err := p.preparePerson(ctx, item, policy.LocalAccounts == "unmapped")
			if err != nil {
				fail(w, 403)
				return
			}
			values = append(values, value)
		}
		tx, err := p.db.BeginTx(ctx, nil)
		if err != nil {
			fail(w, 503)
			return
		}
		defer tx.Rollback()
		out := make([]person, 0, len(items))
		for _, value := range values {
			var issuer, subject *string
			if value.identity != nil {
				issuer, subject = &value.identity.Issuer, &value.identity.Subject
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO pilot_person (id,kind,display_name,issuer,subject,login,password_hash) VALUES (?,?,?,?,?,?,?)`,
				value.ID, value.Kind, value.Name, issuer, subject, value.login, value.hash)
			if err != nil {
				fail(w, 409)
				return
			}
			out = append(out, value.person)
		}
		if !p.commitPersonnel(w, r, tx, policy.ScopeVersion) {
			return
		}
		if batch {
			reply(w, 201, out)
		} else {
			reply(w, 201, out[0])
		}
	}
}

func (p *Service) mapPerson(w http.ResponseWriter, r *http.Request) {
	actor, policy, ok := p.maintenance(w, r, Production)
	if !ok {
		return
	}
	var in struct {
		Identity appdirectory.Identity
		Confirm  bool
	}
	if !read(w, r, &in) || !in.Confirm {
		fail(w, 400)
		return
	}
	ctx := r.Context()
	if _, err := p.directory.Lookup(ctx, in.Identity); err != nil {
		fail(w, 403)
		return
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, 503)
		return
	}
	defer tx.Rollback()
	id := r.PathValue("id")
	result, err := tx.ExecContext(ctx, `UPDATE pilot_person SET kind='mapped',issuer=?,subject=?,login=NULL,password_hash=NULL WHERE id=? AND kind='unmapped'`,
		in.Identity.Issuer, in.Identity.Subject, id)
	if !oneRow(result, err) {
		fail(w, 409)
		return
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM pilot_session WHERE person_id=?", id); err != nil {
		fail(w, 503)
		return
	}
	if err := pilotAudit(ctx, tx, actor, id, "person_mapped", "allowed"); err != nil {
		fail(w, 503)
		return
	}
	if p.commitPersonnel(w, r, tx, policy.ScopeVersion) {
		reply(w, 200, map[string]string{"id": id})
	}
}

func oneRow(result sql.Result, err error) bool {
	if err != nil {
		return false
	}
	n, err := result.RowsAffected()
	return err == nil && n == 1
}

func (p *Service) disablePerson(w http.ResponseWriter, r *http.Request) {
	actor, policy, ok := p.maintenance(w, r, Production)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, 503)
		return
	}
	defer tx.Rollback()
	id := r.PathValue("id")
	result, err := tx.ExecContext(ctx, "UPDATE pilot_person SET enabled=FALSE WHERE id=? AND kind='unmapped' AND enabled", id)
	if !oneRow(result, err) {
		fail(w, 409)
		return
	}
	if err := pilotAudit(ctx, tx, actor, id, "person_disabled", "allowed"); err != nil {
		fail(w, 503)
		return
	}
	if p.commitPersonnel(w, r, tx, policy.ScopeVersion) {
		reply(w, 200, map[string]string{"state": "disabled"})
	}
}

func (p *Service) relation(w http.ResponseWriter, r *http.Request) {
	_, policy, ok := p.maintenance(w, r, Production)
	if !ok {
		return
	}
	var in struct {
		Organization uuid.UUID `json:"organization_id"`
		Person       string    `json:"person_id"`
		Position     string    `json:"position"`
	}
	if !read(w, r, &in) {
		fail(w, 400)
		return
	}
	name, ok := label(in.Position)
	if !ok || in.Organization == uuid.Nil || in.Person == "" {
		fail(w, 400)
		return
	}
	ctx := r.Context()
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, 503)
		return
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO pilot_relation (organization_id,person_id,position)
		SELECT ?,id,? FROM pilot_person WHERE id=? AND kind IN ('mapped','unmapped') AND enabled`, in.Organization.String(), name, in.Person)
	if !oneRow(result, err) {
		fail(w, 409)
		return
	}
	if p.commitPersonnel(w, r, tx, policy.ScopeVersion) {
		reply(w, 201, map[string]string{"organization_id": in.Organization.String(), "person_id": in.Person})
	}
}

func (p *Service) activity(w http.ResponseWriter, r *http.Request) {
	current, ok := p.current(w, r)
	if !ok {
		return
	}
	if current.Kind == "maintenance" {
		fail(w, 403)
		return
	}
	var in struct {
		Organization uuid.UUID `json:"organization_id"`
		Detail       string    `json:"detail"`
	}
	if !read(w, r, &in) {
		fail(w, 400)
		return
	}
	detail, ok := label(in.Detail)
	if !ok || in.Organization == uuid.Nil {
		fail(w, 400)
		return
	}
	ctx := r.Context()
	status, ok := p.activePolicy(ctx)
	if !ok {
		fail(w, 403)
		return
	}
	id := uuid.NewString()
	var result sql.Result
	var err error
	if p.cfg.Preset == Administrative {
		if current.admission == nil || status.Permission != "mirror" || !status.Ready {
			fail(w, 409)
			return
		}
		result, err = p.db.ExecContext(ctx, `INSERT INTO pilot_activity (id,person_id,organization_id,detail,occurred_at)
			SELECT ?,a.id,r.organization_id,?,UTC_TIMESTAMP(6) FROM open_auth_directory_relation r
			JOIN open_auth_directory_person m ON m.registration_id=r.registration_id AND m.issuer=r.issuer AND m.subject=r.subject
			JOIN open_auth_directory_state d ON d.registration_id=r.registration_id JOIN pilot_person a ON a.issuer=r.issuer AND a.subject=r.subject
			WHERE a.id=? AND a.enabled AND m.state='active' AND NOT m.frozen AND r.registration_id=? AND r.kind='membership'
				AND r.organization_id=? AND d.epoch=? AND d.active AND d.fresh_at>=TIMESTAMPADD(SECOND,-30,UTC_TIMESTAMP(6))`,
			id, detail, current.ID, p.cfg.Registration.String(), in.Organization.String(), status.Epoch.String())
		if !oneRow(result, err) {
			fail(w, 409)
			return
		}
	} else {
		result, err = p.db.ExecContext(ctx, `INSERT INTO pilot_activity (id,person_id,organization_id,detail,occurred_at)
			SELECT ?,a.id,r.organization_id,?,UTC_TIMESTAMP(6) FROM pilot_relation r JOIN pilot_person a ON a.id=r.person_id
			WHERE r.person_id=? AND r.organization_id=? AND a.enabled AND a.kind=?`, id, detail, current.ID, in.Organization.String(), current.Kind)
		if !oneRow(result, err) {
			fail(w, 403)
			return
		}
	}
	reply(w, 201, map[string]string{"id": id})
}

func (p *Service) activities(w http.ResponseWriter, r *http.Request) {
	current, ok := p.current(w, r)
	if !ok {
		return
	}
	if current.Kind == "maintenance" {
		fail(w, 403)
		return
	}
	rows, err := p.db.QueryContext(r.Context(), `SELECT id,organization_id,detail FROM pilot_activity WHERE person_id=? ORDER BY occurred_at,id LIMIT 100`, current.ID)
	if err != nil {
		fail(w, 503)
		return
	}
	defer rows.Close()
	type entry struct{ ID, Organization, Detail string }
	out := []entry{}
	for rows.Next() {
		var item entry
		if err := rows.Scan(&item.ID, &item.Organization, &item.Detail); err != nil {
			fail(w, 503)
			return
		}
		out = append(out, item)
	}
	if rows.Err() != nil {
		fail(w, 503)
		return
	}
	reply(w, 200, out)
}
