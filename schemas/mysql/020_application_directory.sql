-- MySQL 8.4 / InnoDB. Upgrade baseline 9 to 10.
CREATE TABLE directory_clock (
  singleton TINYINT PRIMARY KEY CHECK (singleton=1),
  high_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
  pruned_through BIGINT UNSIGNED NOT NULL DEFAULT 0,
  CHECK (pruned_through<=high_seq)
) ENGINE=InnoDB;
INSERT INTO directory_clock (singleton) VALUES (1);

CREATE TABLE directory_outbox (
  seq BIGINT UNSIGNED PRIMARY KEY CHECK (seq>0),
  event_id BINARY(16) NOT NULL UNIQUE,
  operation_id BINARY(16) NOT NULL UNIQUE,
  committed_at DATETIME(6) NOT NULL,
  payload JSON NOT NULL
) ENGINE=InnoDB;

CREATE TABLE app_directory (
  registration_id BINARY(16) PRIMARY KEY,
  preset ENUM('legacy','administrative','production') NOT NULL,
  permission ENUM('none','mirror','lookup') NOT NULL DEFAULT 'none',
  root_ids JSON NOT NULL,
  include_duties BOOLEAN NOT NULL DEFAULT FALSE,
  local_accounts ENUM('disabled','maintenance','unmapped') NOT NULL,
  scope_version BIGINT UNSIGNED NOT NULL DEFAULT 1,
  epoch BINARY(16) NOT NULL,
  recovery_generation BIGINT UNSIGNED NOT NULL DEFAULT 0,
  ready BOOLEAN NOT NULL DEFAULT FALSE,
  source_ack BIGINT UNSIGNED NOT NULL DEFAULT 0,
  snapshot_watermark BIGINT UNSIGNED,
  ack_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
  delivered_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
  last_ack_at DATETIME(6),
  CHECK (JSON_TYPE(root_ids)='ARRAY'),
  CHECK (ack_seq<=delivered_seq),
  CHECK ((permission='none')=(JSON_LENGTH(root_ids)=0)),
  CHECK (permission='none' OR (permission='mirror' AND preset='administrative') OR (permission='lookup' AND preset='production')),
  CHECK (NOT include_duties OR permission='mirror'),
  CHECK ((preset='administrative' AND local_accounts='maintenance') OR (preset='production' AND local_accounts IN ('disabled','unmapped'))
    OR (preset='legacy' AND local_accounts='disabled')),
  FOREIGN KEY (registration_id) REFERENCES app_registration(id)
) ENGINE=InnoDB;

INSERT INTO app_directory (registration_id,preset,root_ids,local_accounts,epoch)
  SELECT id,'legacy',JSON_ARRAY(),'disabled',0x00000000000000000000000000000000 FROM app_registration;

CREATE TABLE app_directory_snapshot (
  registration_id BINARY(16) PRIMARY KEY,
  epoch BINARY(16) NOT NULL,
  previous_epoch BINARY(16) NOT NULL,
  watermark BIGINT UNSIGNED NOT NULL,
  page_count INT UNSIGNED NOT NULL,
  delivered_pages INT UNSIGNED NOT NULL DEFAULT 0,
  expires_at DATETIME(6) NOT NULL,
  CHECK (delivered_pages<=page_count),
  KEY directory_snapshot_expiry (expires_at),
  FOREIGN KEY (registration_id) REFERENCES app_directory(registration_id)
) ENGINE=InnoDB;

CREATE TABLE app_directory_page (
  registration_id BINARY(16) NOT NULL,
  page INT UNSIGNED NOT NULL,
  payload JSON NOT NULL,
  PRIMARY KEY (registration_id,page),
  FOREIGN KEY (registration_id) REFERENCES app_directory_snapshot(registration_id) ON DELETE CASCADE
) ENGINE=InnoDB;

UPDATE schema_baseline SET baseline_version=10,applied_at=UTC_TIMESTAMP(6) WHERE singleton=1 AND baseline_version=9;
