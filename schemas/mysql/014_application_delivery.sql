-- MySQL 8.4 / InnoDB. Additive upgrade from baseline 3 for M3.
ALTER TABLE app_registration ADD COLUMN version BIGINT UNSIGNED NOT NULL DEFAULT 1 CHECK (version>0);
ALTER TABLE reconcile_batch ADD COLUMN registration_state ENUM('active','paused') NOT NULL DEFAULT 'active';
ALTER TABLE outbox_event ADD KEY outbox_operation (operation_id,registration_id,seq);
ALTER TABLE audit_entry ADD KEY audit_request_id (request_id);
ALTER TABLE admission ADD COLUMN idem_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin,
  ADD COLUMN request_hash BINARY(32),
  ADD COLUMN derived_reference BOOLEAN NOT NULL DEFAULT FALSE,
  ADD UNIQUE KEY admission_idempotency (registration_id,idem_key),
  ADD CHECK ((idem_key IS NULL) = (request_hash IS NULL));

UPDATE schema_baseline SET baseline_version=4,applied_at=UTC_TIMESTAMP(6) WHERE singleton=1 AND baseline_version=3;
