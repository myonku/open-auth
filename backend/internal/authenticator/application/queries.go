package application

import (
	"context"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/session"
)

func (p *Service) LookupRegistration(ctx context.Context, a session.Actor, org uuid.UUID) ([]ApplicationView, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT r.id,r.base_id,r.name,r.state,r.app_key,c.id,c.audience FROM app_registration r JOIN oidc_client c ON c.registration_id=r.id
		WHERE ? OR EXISTS(SELECT 1 FROM grant_source g JOIN admin_duty d ON d.account_id=? AND d.org_id=g.holder_org_id AND d.live_slot=1
			WHERE g.registration_id=r.id AND g.holder_org_id=? AND g.ended_at IS NULL) ORDER BY r.name,r.id LIMIT 200`, a.System, a.ID[:], org[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ApplicationView{}
	for rows.Next() {
		var v ApplicationView
		if err := rows.Scan(&v.ID, &v.Base, &v.Name, &v.State, &v.Key, &v.Client, &v.Audience); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

type ApplicationView struct {
	ID       uuid.UUID `json:"id"`
	Base     uuid.UUID `json:"base_id"`
	Name     string    `json:"name"`
	State    string    `json:"state"`
	Key      string    `json:"app_key"`
	Client   string    `json:"client_id"`
	Audience string    `json:"audience"`
}

type SourceView struct {
	ID           uuid.UUID `json:"id"`
	Registration uuid.UUID `json:"registration_id"`
	Upstream     uuid.UUID `json:"upstream_id"`
	Holder       uuid.UUID `json:"organization_id"`
	Name         string    `json:"organization"`
	Kind         string    `json:"kind"`
	Active       bool      `json:"active"`
}

func (p *Service) Sources(ctx context.Context, a session.Actor, org, registration uuid.UUID) ([]SourceView, error) {
	rows, err := p.db.QueryContext(ctx, `WITH RECURSIVE visible AS (
		SELECT s.id FROM grant_source s WHERE s.registration_id=? AND (? OR s.holder_org_id=? OR s.issuer_org_id=?)
		UNION DISTINCT
		SELECT e.child_id FROM grant_edge e JOIN visible v ON v.id=e.upstream_id
	) SELECT s.id,e.upstream_id,s.holder_org_id,o.name,s.kind,s.ended_at IS NULL AND o.state='active' FROM visible v
		JOIN grant_source s ON s.id=v.id JOIN organization o ON o.id=s.holder_org_id LEFT JOIN grant_edge e ON e.child_id=s.id
		ORDER BY o.name,s.id LIMIT 250`, registration[:], a.System, org[:], org[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceView{}
	for rows.Next() {
		v := SourceView{Registration: registration}
		if err := rows.Scan(&v.ID, &v.Upstream, &v.Holder, &v.Name, &v.Kind, &v.Active); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
