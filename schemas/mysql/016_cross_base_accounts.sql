-- MySQL 8.4 / InnoDB. Upgrade baseline 5 to 6.
ALTER TABLE account
  ADD COLUMN kind ENUM('standard','cross_base') NOT NULL DEFAULT 'standard',
  ADD CONSTRAINT cross_base_account_unassigned CHECK (kind<>'cross_base' OR home_base_id IS NULL);

UPDATE schema_baseline SET baseline_version=6,applied_at=UTC_TIMESTAMP(6) WHERE singleton=1 AND baseline_version=5;
