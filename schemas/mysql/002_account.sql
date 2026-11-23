-- MySQL 8.4 / InnoDB. Apply in baseline.txt order.

CREATE TABLE account (
  id BINARY(16) PRIMARY KEY,
  home_base_id BINARY(16),
  login_name VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL UNIQUE,
  display_name VARCHAR(160) NOT NULL,
  phone VARCHAR(32) NULL COMMENT 'Optional contact only; never used as an authentication factor',
  state ENUM('pending','active','disabled') NOT NULL,
  frozen BOOLEAN NOT NULL DEFAULT FALSE,
  version BIGINT UNSIGNED NOT NULL DEFAULT 1,
  auth_epoch BIGINT UNSIGNED NOT NULL DEFAULT 0,
  email_version BIGINT UNSIGNED NOT NULL DEFAULT 0,
  session_epoch BIGINT UNSIGNED NOT NULL DEFAULT 0,
  created_at DATETIME(6) NOT NULL,
  CHECK (REGEXP_LIKE(login_name, '^[a-z0-9]', 'c') AND NOT REGEXP_LIKE(login_name, '[^a-z0-9._-]', 'c')),
  CHECK (frozen IN (0,1)),
  KEY accounts_by_base (home_base_id,state,id),
  FOREIGN KEY (home_base_id) REFERENCES organization(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE system_admin (
  singleton TINYINT PRIMARY KEY CHECK (singleton=1),
  account_id BINARY(16) NOT NULL UNIQUE,
  config_version BIGINT UNSIGNED NOT NULL CHECK (config_version>0),
  config_digest BINARY(32) NOT NULL,
  FOREIGN KEY (account_id) REFERENCES account(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE engine_subject (
  account_id BINARY(16) PRIMARY KEY,
  issuer VARCHAR(255) NOT NULL,
  subject VARCHAR(255) NOT NULL,
  credential_epoch BIGINT UNSIGNED NOT NULL DEFAULT 0,
  UNIQUE (issuer, subject),
  FOREIGN KEY (account_id) REFERENCES account(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
