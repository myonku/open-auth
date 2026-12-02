package application

import (
	"context"

	"github.com/google/uuid"
	"open-auth/internal/authenticator/entitlement"
	"open-auth/internal/authenticator/session"
	"open-auth/internal/dbx"
)

type PersonalApplication struct {
	ID         uuid.UUID        `json:"id"`
	Name       string           `json:"name"`
	State      string           `json:"state"`
	Available  bool             `json:"available"`
	QuickLogin bool             `json:"quick_login"`
	BaseMember bool             `json:"base_member"`
	BaseDuty   bool             `json:"base_duty"`
	Sources    []PersonalSource `json:"sources"`
}

type PersonalSource struct {
	ID           uuid.UUID `json:"id"`
	Kind         string    `json:"kind"`
	Organization string    `json:"organization"`
}

func (p *Service) PersonalApplications(ctx context.Context, a session.Actor) ([]PersonalApplication, error) {
	tx, err := dbx.Begin(ctx, p.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := session.LockActor(ctx, tx, a); err != nil {
		return nil, err
	}
	var base uuid.UUID
	if err := tx.QueryRowContext(ctx, "SELECT home_base_id FROM account WHERE id=?", a.ID[:]).Scan(&base); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, entitlement.EffectiveBaseSources+`, grants AS (
		SELECT s.registration_id,s.id,s.kind,g.name FROM live s
		JOIN membership m ON `+entitlement.GrantedUse+` JOIN organization g ON g.id=s.holder_org_id WHERE m.account_id=?
	), applications AS (
		SELECT r.id,r.name,r.state,COALESCE((`+entitlement.RegistrationAvailable+`) AND c.enabled,FALSE) AS available,r.launch_uri IS NOT NULL AS has_launch,
			`+entitlement.BaseMember+` AS base_member,`+entitlement.BaseDuty+` AS base_duty
		FROM account a JOIN organization o ON o.id=a.home_base_id JOIN app_registration r ON r.base_id=o.id
		JOIN oidc_client c ON c.registration_id=r.id WHERE a.id=? AND r.state<>'closed'
	) SELECT r.id,r.name,r.state,r.available,r.available AND r.has_launch,r.base_member,r.base_duty,g.id,COALESCE(g.kind,''),COALESCE(g.name,'')
		FROM applications r LEFT JOIN grants g ON g.registration_id=r.id
		WHERE r.base_member OR r.base_duty OR g.id IS NOT NULL ORDER BY r.name,r.id,g.name,g.id`, base[:], a.ID[:], a.ID[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PersonalApplication{}
	for rows.Next() {
		var app PersonalApplication
		var source PersonalSource
		if err := rows.Scan(&app.ID, &app.Name, &app.State, &app.Available, &app.QuickLogin, &app.BaseMember, &app.BaseDuty,
			&source.ID, &source.Kind, &source.Organization); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != app.ID {
			app.Sources = []PersonalSource{}
			out = append(out, app)
		}
		if source.ID != uuid.Nil {
			last := &out[len(out)-1]
			last.Sources = append(last.Sources, source)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, tx.Commit()
}
