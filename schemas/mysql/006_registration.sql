-- MySQL 8.4 / InnoDB. Apply in baseline.txt order.

CREATE TABLE app_registration (
  id BINARY(16) PRIMARY KEY,
  app_key VARCHAR(128) NOT NULL,
  name VARCHAR(160) NOT NULL,
  base_id BINARY(16) NOT NULL,
  state ENUM('provisioning','active','paused','closed') NOT NULL,
  current_slot TINYINT GENERATED ALWAYS AS (IF(state='closed',NULL,1)) STORED,
  UNIQUE (app_key,current_slot),
  ttl_seconds INT UNSIGNED NOT NULL CHECK (ttl_seconds>0),
  credential_version BIGINT UNSIGNED NOT NULL DEFAULT 0,
  credential_digest BINARY(32),
  fingerprint_version SMALLINT UNSIGNED,
  UNIQUE (fingerprint_version,credential_digest),
  credential_expires_at DATETIME(6),
  close_at DATETIME(6),
  branding_version BIGINT UNSIGNED NOT NULL DEFAULT 0,
  sync_display_name BOOLEAN NOT NULL DEFAULT FALSE,
  KEY scheduled_close (state,close_at),
  FOREIGN KEY (base_id) REFERENCES organization(id),
  CHECK ((credential_digest IS NULL) = (credential_expires_at IS NULL)),
  CHECK ((credential_digest IS NULL) = (fingerprint_version IS NULL)),
  CHECK (credential_digest IS NULL OR (credential_version>0 AND fingerprint_version>0)),
  CHECK (state<>'closed' OR (credential_digest IS NULL AND close_at IS NULL)),
  CHECK (sync_display_name IN (0,1))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE app_logo (
  registration_id BINARY(16) PRIMARY KEY,
  media_type ENUM('image/jpeg','image/png') NOT NULL,
  image_bytes MEDIUMBLOB NOT NULL,
  width SMALLINT UNSIGNED NOT NULL,
  height SMALLINT UNSIGNED NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  FOREIGN KEY (registration_id) REFERENCES app_registration(id),
  CHECK (OCTET_LENGTH(image_bytes) BETWEEN 1 AND 262144),
  CHECK (width BETWEEN 1 AND 1024 AND height BETWEEN 1 AND 1024)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE app_instance (
  registration_id BINARY(16) NOT NULL,
  instance_name VARCHAR(160) NOT NULL,
  last_heartbeat DATETIME(6) NOT NULL,
  credential_version BIGINT UNSIGNED NOT NULL,
  PRIMARY KEY (registration_id,instance_name),
  FOREIGN KEY (registration_id) REFERENCES app_registration(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
