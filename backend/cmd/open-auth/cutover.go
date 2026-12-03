package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

type cutoverRegistration struct {
	ID                string     `json:"registration_id"`
	Key               string     `json:"app_key"`
	State             string     `json:"state"`
	Preset            string     `json:"preset"`
	RecordedInstances uint64     `json:"recorded_instances"`
	LastHeartbeat     *time.Time `json:"last_heartbeat,omitempty"`
	BlocksCutover     bool       `json:"blocks_cutover"`
}

func checkApplicationCutover(ctx context.Context, db *sql.DB, output io.Writer) error {
	rows, err := db.QueryContext(ctx, `SELECT LOWER(BIN_TO_UUID(r.id)),r.app_key,r.state,COALESCE(d.preset,''),
		COALESCE(i.instances,0),i.last_heartbeat FROM app_registration r
		LEFT JOIN app_directory d ON d.registration_id=r.id
		LEFT JOIN (SELECT registration_id,COUNT(*) AS instances,MAX(last_heartbeat) AS last_heartbeat
			FROM app_instance GROUP BY registration_id) i ON i.registration_id=r.id
		ORDER BY r.app_key`)
	if err != nil {
		return errors.New("application cutover inventory is unavailable")
	}
	defer rows.Close()
	registrations := make([]cutoverRegistration, 0)
	blockers := 0
	for rows.Next() {
		var r cutoverRegistration
		if err := rows.Scan(&r.ID, &r.Key, &r.State, &r.Preset, &r.RecordedInstances, &r.LastHeartbeat); err != nil {
			return errors.New("application cutover inventory is unavailable")
		}
		r.BlocksCutover = r.State != "closed" && r.Preset != "administrative" && r.Preset != "production"
		if r.BlocksCutover {
			blockers++
		}
		if output != nil {
			registrations = append(registrations, r)
		}
	}
	if err := rows.Err(); err != nil {
		return errors.New("application cutover inventory is unavailable")
	}
	if output != nil {
		if err := json.NewEncoder(output).Encode(registrations); err != nil {
			return err
		}
	}
	if blockers != 0 {
		return fmt.Errorf("application v2 cutover blocked by %d unclassified registrations; see check-application-cutover", blockers)
	}
	return nil
}
