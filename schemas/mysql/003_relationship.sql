-- MySQL 8.4 / InnoDB. Apply in baseline.txt order.

CREATE TABLE membership (
  id BINARY(16) PRIMARY KEY,
  account_id BINARY(16) NOT NULL,
  org_id BINARY(16) NOT NULL,
  started_at DATETIME(6) NOT NULL,
  ended_at DATETIME(6),
  live_slot TINYINT GENERATED ALWAYS AS (IF(ended_at IS NULL,1,NULL)) STORED,
  UNIQUE (account_id,org_id,live_slot),
  KEY member_roster (org_id,live_slot,account_id),
  FOREIGN KEY (account_id) REFERENCES account(id),
  FOREIGN KEY (org_id) REFERENCES organization(id),
  CHECK (ended_at IS NULL OR ended_at>=started_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE admin_duty (
  id BINARY(16) PRIMARY KEY,
  account_id BINARY(16) NOT NULL,
  org_id BINARY(16) NOT NULL,
  started_at DATETIME(6) NOT NULL,
  ended_at DATETIME(6),
  live_slot TINYINT GENERATED ALWAYS AS (IF(ended_at IS NULL,1,NULL)) STORED,
  UNIQUE (account_id,org_id,live_slot),
  UNIQUE (id,account_id,org_id),
  KEY duty_roster (org_id,live_slot,account_id),
  FOREIGN KEY (account_id) REFERENCES account(id),
  FOREIGN KEY (org_id) REFERENCES organization(id),
  CHECK (ended_at IS NULL OR ended_at>=started_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE organization_custody (
  id BINARY(16) PRIMARY KEY,
  org_id BINARY(16) NOT NULL,
  caretaker_id BINARY(16) NOT NULL,
  reason VARCHAR(1000) NOT NULL,
  operation_id BINARY(16) NOT NULL,
  started_at DATETIME(6) NOT NULL,
  ended_at DATETIME(6),
  successor_duty_id BINARY(16),
  live_slot TINYINT GENERATED ALWAYS AS (IF(ended_at IS NULL,1,NULL)) STORED,
  UNIQUE (org_id,live_slot),
  FOREIGN KEY (org_id) REFERENCES organization(id),
  FOREIGN KEY (caretaker_id) REFERENCES system_admin(account_id),
  FOREIGN KEY (successor_duty_id) REFERENCES admin_duty(id),
  CHECK (CHAR_LENGTH(TRIM(reason))>0),
  CHECK (ended_at IS NULL OR ended_at>=started_at),
  CHECK (successor_duty_id IS NULL OR ended_at IS NOT NULL)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
