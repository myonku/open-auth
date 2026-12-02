ALTER TABLE app_registration ADD COLUMN launch_uri VARCHAR(2048) NULL;

CREATE TABLE oidc_launch_context (
  fingerprint_version SMALLINT UNSIGNED NOT NULL CHECK (fingerprint_version>0),
  digest BINARY(32) NOT NULL,
  account_id BINARY(16) NOT NULL,
  sid BINARY(16) NOT NULL,
  management_session_id BINARY(16) NOT NULL,
  registration_id BINARY(16) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  consumed_at DATETIME(6),
  PRIMARY KEY (fingerprint_version,digest),
  KEY launch_expiry (expires_at),
  FOREIGN KEY (sid,account_id) REFERENCES sso_session(sid,account_id),
  FOREIGN KEY (registration_id) REFERENCES app_registration(id),
  CHECK (expires_at>created_at AND expires_at<=TIMESTAMPADD(MINUTE,2,created_at)),
  CHECK (consumed_at IS NULL OR (consumed_at>=created_at AND consumed_at<expires_at))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

UPDATE schema_baseline SET baseline_version=8,applied_at=UTC_TIMESTAMP(6) WHERE singleton=1 AND baseline_version=7;
