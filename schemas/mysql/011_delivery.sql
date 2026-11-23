-- MySQL 8.4 / InnoDB. Apply in baseline.txt order.

CREATE TABLE delivery_progress (
  registration_id BINARY(16) PRIMARY KEY,
  stream_epoch BINARY(16) NOT NULL,
  committed_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
  materialized_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
  delivered_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
  ack_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
  instant_cutoff BIGINT UNSIGNED NOT NULL DEFAULT 0,
  needs_reconcile BOOLEAN NOT NULL DEFAULT FALSE,
  FOREIGN KEY (registration_id) REFERENCES app_registration(id),
  CHECK (ack_seq<=delivered_seq AND delivered_seq<=materialized_seq AND materialized_seq<=committed_seq),
  CHECK (instant_cutoff<=committed_seq),
  CHECK (needs_reconcile IN (0,1))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE outbox_event (
  event_id BINARY(16) PRIMARY KEY,
  operation_id BINARY(16) NOT NULL,
  registration_id BINARY(16) NOT NULL,
  stream_epoch BINARY(16) NOT NULL,
  seq BIGINT UNSIGNED NOT NULL CHECK (seq>0),
  event_type VARCHAR(96) NOT NULL,
  safe_payload JSON NOT NULL,
  committed_at DATETIME(6) NOT NULL,
  next_attempt_at DATETIME(6) NOT NULL,
  materialized_at DATETIME(6),
  attempts INT UNSIGNED NOT NULL DEFAULT 0,
  last_error_code VARCHAR(96),
  UNIQUE (registration_id,stream_epoch,seq),
  KEY outbox_work (materialized_at,next_attempt_at,registration_id,seq),
  FOREIGN KEY (registration_id) REFERENCES app_registration(id),
  CHECK (JSON_TYPE(safe_payload)='OBJECT'),
  CHECK (next_attempt_at>=committed_at),
  CHECK (materialized_at IS NULL OR materialized_at>=committed_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE app_event (
  registration_id BINARY(16) NOT NULL,
  stream_epoch BINARY(16) NOT NULL,
  seq BIGINT UNSIGNED NOT NULL,
  event_id BINARY(16) NOT NULL UNIQUE,
  event_type VARCHAR(96) NOT NULL,
  public_payload JSON NOT NULL,
  committed_at DATETIME(6) NOT NULL,
  PRIMARY KEY (registration_id,stream_epoch,seq),
  FOREIGN KEY (registration_id) REFERENCES app_registration(id),
  KEY event_retention (committed_at),
  CHECK (seq>0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE reconcile_batch (
  id BINARY(16) PRIMARY KEY,
  fingerprint_version SMALLINT UNSIGNED NOT NULL CHECK (fingerprint_version>0),
  ref_digest BINARY(32) NOT NULL,
  UNIQUE (fingerprint_version,ref_digest),
  registration_id BINARY(16) NOT NULL,
  stream_epoch BINARY(16) NOT NULL,
  watermark BIGINT UNSIGNED NOT NULL,
  registration_cutoff BIGINT UNSIGNED NOT NULL,
  snapshot_payload JSON NOT NULL,
  item_count INT UNSIGNED NOT NULL,
  delivered_count INT UNSIGNED NOT NULL DEFAULT 0,
  created_at DATETIME(6) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  acknowledged_at DATETIME(6),
  FOREIGN KEY (registration_id) REFERENCES app_registration(id),
  KEY reconcile_expiry (expires_at),
  CHECK (registration_cutoff<=watermark),
  CHECK (delivered_count<=item_count),
  CHECK (JSON_TYPE(snapshot_payload)='ARRAY' AND JSON_LENGTH(snapshot_payload)=item_count),
  CHECK (expires_at>created_at AND expires_at<=TIMESTAMPADD(MINUTE,15,created_at)),
  CHECK (acknowledged_at IS NULL OR (delivered_count=item_count
    AND acknowledged_at>=created_at AND acknowledged_at<expires_at))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
