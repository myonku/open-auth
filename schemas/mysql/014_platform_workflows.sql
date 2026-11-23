-- Apply after baseline 2. Stop the backend while applying this migration.
ALTER TABLE approval_request ADD COLUMN candidate_accepted_at DATETIME(6) NULL,
  ADD CHECK (candidate_accepted_at IS NULL OR (kind='bootstrap' AND candidate_accepted_at>=created_at AND candidate_accepted_at<expires_at));

UPDATE schema_baseline SET baseline_version=3,applied_at=UTC_TIMESTAMP(6) WHERE singleton=1 AND baseline_version=2;
