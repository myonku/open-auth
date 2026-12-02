package application

import (
	"context"

	"github.com/google/uuid"
	"open-auth/internal/authenticator"
	"open-auth/internal/authenticator/entitlement"
	"open-auth/internal/authenticator/organization"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
)

func (p *Service) LookupRegistration(ctx context.Context, a session.Actor, org, exact uuid.UUID) ([]ApplicationView, error) {
	return p.lookupRegistrations(ctx, a, org, exact, uuid.Nil, uuid.Nil, "", 200, false)
}

func (p *Service) FilterRegistrations(ctx context.Context, a session.Actor, after, base uuid.UUID, state string, limit int) ([]ApplicationView, error) {
	if !a.System {
		return nil, authenticator.ErrForbidden
	}
	return p.lookupRegistrations(ctx, a, uuid.Nil, uuid.Nil, after, base, state, limit, true)
}

func (p *Service) lookupRegistrations(ctx context.Context, a session.Actor, org, exact, after, base uuid.UUID, state string, limit int, page bool) ([]ApplicationView, error) {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return nil, err
	}
	if !a.System {
		if _, err := organization.ActiveDuty(ctx, tx, a.ID, org); err != nil {
			return nil, err
		}
	}
	id := dbx.NullableID(exact)
	order := "r.name,r.id"
	if page {
		order = "r.id"
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.base_id,r.name,r.state,r.app_key,c.id,c.audience,r.version,
		r.branding_version,r.state<>'closed' AND EXISTS(SELECT 1 FROM app_logo l WHERE l.registration_id=r.id),
		IF(?,c.redirect_uri,''),IF(?,r.ttl_seconds,0),? AND r.sync_display_name,r.credential_version,c.secret_version,b.name,IF(?,COALESCE(r.launch_uri,''),'')
		FROM app_registration r JOIN oidc_client c ON c.registration_id=r.id JOIN organization b ON b.id=r.base_id
		WHERE r.id>? AND (? IS NULL OR r.id=?) AND (? IS NULL OR r.base_id=?) AND (?='' OR r.state=?)
		AND (? OR EXISTS(SELECT 1 FROM grant_source g
			WHERE g.registration_id=r.id AND g.holder_org_id=? AND g.ended_at IS NULL)) ORDER BY `+order+` LIMIT ?`,
		a.System, a.System, a.System, a.System, after[:], id, id, dbx.NullableID(base), base[:], state, state, a.System, org[:], limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ApplicationView{}
	for rows.Next() {
		var v ApplicationView
		if err := rows.Scan(&v.ID, &v.Base, &v.Name, &v.State, &v.Key, &v.Client, &v.Audience,
			&v.Version, &v.BrandingVersion, &v.HasLogo, &v.Redirect, &v.TTL, &v.SyncDisplay, &v.CredentialVersion, &v.OIDCSecretVersion, &v.BaseName, &v.LaunchURI); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if err := dbx.AuditRead(ctx, tx, a.ID, org, uuid.Nil, uuid.Nil, "registration_list"); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

type ApplicationView struct {
	ID                uuid.UUID `json:"id"`
	Base              uuid.UUID `json:"base_id"`
	BaseName          string    `json:"base_name"`
	Name              string    `json:"name"`
	State             string    `json:"state"`
	Key               string    `json:"app_key"`
	Client            string    `json:"client_id"`
	Audience          string    `json:"audience"`
	Version           uint64    `json:"version,string"`
	BrandingVersion   uint64    `json:"branding_version,string"`
	HasLogo           bool      `json:"has_logo"`
	Redirect          string    `json:"redirect_uri,omitempty"`
	LaunchURI         string    `json:"launch_uri,omitempty"`
	TTL               uint32    `json:"ttl_seconds,omitempty"`
	SyncDisplay       bool      `json:"sync_display_name"`
	CredentialVersion uint64    `json:"credential_version,string"`
	OIDCSecretVersion uint64    `json:"oidc_secret_version,string"`
}

type SourceView struct {
	ID                uuid.UUID `json:"id"`
	Registration      uuid.UUID `json:"registration_id"`
	Upstream          uuid.UUID `json:"upstream_id"`
	Holder            uuid.UUID `json:"organization_id"`
	Name              string    `json:"organization"`
	Kind              string    `json:"kind"`
	Active            bool      `json:"active"`
	CanRevoke         bool      `json:"can_revoke"`
	ActiveDescendants *int      `json:"active_descendants,omitempty"`
}

func (p *Service) Sources(ctx context.Context, a session.Actor, org, registration, exact uuid.UUID) ([]SourceView, error) {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return nil, err
	}
	if _, err := organization.RequireDuty(ctx, tx, a, org); err != nil {
		return nil, err
	}
	id := dbx.NullableID(exact)
	rows, err := tx.QueryContext(ctx, entitlement.EffectiveSources+`, visible AS (
		SELECT s.id FROM grant_source s WHERE s.registration_id=? AND (? OR s.holder_org_id=? OR s.issuer_org_id=?)
		UNION DISTINCT
		SELECT e.child_id FROM grant_edge e JOIN visible v ON v.id=e.upstream_id
	), issued AS (
		SELECT s.id FROM grant_source s WHERE s.registration_id=? AND s.issuer_org_id=?
		UNION DISTINCT
		SELECT e.child_id FROM grant_edge e JOIN issued i ON i.id=e.upstream_id
	), downstream AS (
		SELECT child_id FROM grant_edge WHERE upstream_id=? AND registration_id=?
		UNION ALL
		SELECT e.child_id FROM grant_edge e JOIN downstream d ON d.child_id=e.upstream_id
	) SELECT s.id,e.upstream_id,s.holder_org_id,o.name,s.kind,l.id IS NOT NULL,
		l.id IS NOT NULL AND r.state<>'closed' AND s.kind<>'root_distribution' AND (? OR i.id IS NOT NULL),
		IF(s.id=?,(SELECT COUNT(*) FROM downstream d JOIN live branch ON branch.id=d.child_id),NULL)
		FROM visible v JOIN grant_source s ON s.id=v.id JOIN organization o ON o.id=s.holder_org_id
		JOIN app_registration r ON r.id=s.registration_id
		LEFT JOIN grant_edge e ON e.child_id=s.id
		LEFT JOIN live l ON l.id=s.id LEFT JOIN issued i ON i.id=s.id
		WHERE (? IS NULL OR s.id=?) ORDER BY l.id IS NULL,o.name,s.id LIMIT 250`,
		registration[:], registration[:], a.System, org[:], org[:], registration[:], org[:], id, registration[:], a.System, id, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceView{}
	for rows.Next() {
		v := SourceView{Registration: registration}
		if err := rows.Scan(&v.ID, &v.Upstream, &v.Holder, &v.Name, &v.Kind, &v.Active, &v.CanRevoke, &v.ActiveDescendants); err != nil {
			return nil, err
		}
		if !v.CanRevoke {
			v.ActiveDescendants = nil
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, tx.Commit()
}
