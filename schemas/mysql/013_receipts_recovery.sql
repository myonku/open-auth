-- MySQL 8.4 / InnoDB. Apply in baseline.txt order.

CREATE TABLE operation_receipt (
  actor_scope VARCHAR(160) NOT NULL,
  operation_name VARCHAR(96) NOT NULL,
  idem_key VARCHAR(128) NOT NULL,
  request_hash BINARY(32) NOT NULL,
  operation_id BINARY(16) NOT NULL UNIQUE,
  result_ref VARCHAR(255),
  result_code VARCHAR(64) NOT NULL,
  safe_result JSON,
  retain_until DATETIME(6),
  KEY receipt_retention (retain_until,operation_id),
  CHECK (safe_result IS NULL OR JSON_TYPE(safe_result)='OBJECT'),
  CHECK (retain_until IS NULL OR retain_until>=TIMESTAMPADD(DAY,30,created_at)),
  created_at DATETIME(6) NOT NULL,
  PRIMARY KEY (actor_scope,operation_name,idem_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;


-- The operator-controlled generation ledger lives outside database backups.
CREATE TABLE recovery_state (
  singleton TINYINT PRIMARY KEY CHECK (singleton=1),
  generation BIGINT UNSIGNED NOT NULL,
  applied_at DATETIME(6) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE schema_baseline (
  singleton TINYINT PRIMARY KEY CHECK (singleton=1),
  baseline_version INT UNSIGNED NOT NULL CHECK (baseline_version>0),
  applied_at DATETIME(6) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

INSERT INTO recovery_state VALUES (1,0,UTC_TIMESTAMP(6));
INSERT INTO schema_baseline VALUES (1,2,UTC_TIMESTAMP(6));
