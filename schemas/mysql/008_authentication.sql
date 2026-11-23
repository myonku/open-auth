-- MySQL 8.4 / InnoDB. Apply in baseline.txt order.

CREATE TABLE password_credential (
  account_id BINARY(16) PRIMARY KEY,
  password_hash VARCHAR(512) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  hash_version BIGINT UNSIGNED NOT NULL CHECK (hash_version>0),
  updated_at DATETIME(6) NOT NULL,
  FOREIGN KEY (account_id) REFERENCES engine_subject(account_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

-- Owns the client, audience, and exact callback for each registration or the platform.
CREATE TABLE oidc_client (
  id VARCHAR(255) PRIMARY KEY,
  audience VARCHAR(255) NOT NULL UNIQUE,
  redirect_uri VARCHAR(2048) NOT NULL,
  registration_id BINARY(16) UNIQUE,
  kind ENUM('platform','application') NOT NULL,
  platform_slot TINYINT GENERATED ALWAYS AS (IF(kind='platform',1,NULL)) STORED UNIQUE,
  config_version BIGINT UNSIGNED NOT NULL CHECK (config_version>0),
  secret_version BIGINT UNSIGNED NOT NULL CHECK (secret_version>0),
  fingerprint_version SMALLINT UNSIGNED NOT NULL CHECK (fingerprint_version>0),
  secret_digest BINARY(32) NOT NULL,
  enabled BOOLEAN NOT NULL,
  FOREIGN KEY (registration_id) REFERENCES app_registration(id),
  CHECK ((kind='platform') = (registration_id IS NULL)),
  CHECK (enabled IN (0,1))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE signing_key (
  kid VARCHAR(128) PRIMARY KEY,
  public_jwk JSON NOT NULL,
  state ENUM('published','active','retiring','revoked') NOT NULL,
  active_slot TINYINT GENERATED ALWAYS AS (IF(state='active',1,NULL)) STORED UNIQUE,
  published_at DATETIME(6) NOT NULL,
  retire_after DATETIME(6),
  CHECK (JSON_TYPE(public_jwk)='OBJECT'),
  CHECK (JSON_CONTAINS_PATH(public_jwk,'one','$.d','$.p','$.q','$.dp','$.dq','$.qi','$.oth','$.k')=0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE sso_session (
  sid BINARY(16) PRIMARY KEY,
  account_id BINARY(16) NOT NULL,
  fingerprint_version SMALLINT UNSIGNED NOT NULL CHECK (fingerprint_version>0),
  cookie_digest BINARY(32) NOT NULL,
  auth_epoch BIGINT UNSIGNED NOT NULL,
  credential_epoch BIGINT UNSIGNED NOT NULL,
  recovery_generation BIGINT UNSIGNED NOT NULL,
  authenticated_at DATETIME(6) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  ended_at DATETIME(6),
  UNIQUE (fingerprint_version,cookie_digest),
  UNIQUE (sid,account_id),
  KEY sso_account (account_id,expires_at),
  KEY sso_expiry (expires_at),
  FOREIGN KEY (account_id) REFERENCES engine_subject(account_id),
  CHECK (expires_at>authenticated_at AND expires_at<=TIMESTAMPADD(HOUR,12,authenticated_at)),
  CHECK (ended_at IS NULL OR ended_at>=authenticated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE oidc_authorization_request (
  id BINARY(16) PRIMARY KEY,
  client_id VARCHAR(255) NOT NULL,
  client_config_version BIGINT UNSIGNED NOT NULL,
  fingerprint_version SMALLINT UNSIGNED NOT NULL CHECK (fingerprint_version>0),
  interaction_digest BINARY(32) NOT NULL,
  redirect_uri VARCHAR(2048) NOT NULL,
  oauth_state VARCHAR(512) NOT NULL,
  nonce VARCHAR(512) NOT NULL,
  pkce_s256 BINARY(32) NOT NULL,
  recovery_generation BIGINT UNSIGNED NOT NULL,
  created_at DATETIME(6) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  consumed_at DATETIME(6),
  UNIQUE (fingerprint_version,interaction_digest),
  KEY auth_request_expiry (expires_at),
  FOREIGN KEY (client_id) REFERENCES oidc_client(id),
  CHECK (expires_at>created_at AND expires_at<=TIMESTAMPADD(MINUTE,10,created_at)),
  CHECK (consumed_at IS NULL OR (consumed_at>=created_at AND consumed_at<expires_at))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE authorization_code (
  id BINARY(16) PRIMARY KEY,
  request_id BINARY(16) NOT NULL UNIQUE,
  sid BINARY(16) NOT NULL,
  fingerprint_version SMALLINT UNSIGNED NOT NULL CHECK (fingerprint_version>0),
  digest BINARY(32) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  consumed_at DATETIME(6),
  UNIQUE (fingerprint_version,digest),
  KEY code_expiry (expires_at),
  FOREIGN KEY (request_id) REFERENCES oidc_authorization_request(id),
  FOREIGN KEY (sid) REFERENCES sso_session(sid),
  CHECK (expires_at>created_at AND expires_at<=TIMESTAMPADD(SECOND,60,created_at)),
  CHECK (consumed_at IS NULL OR (consumed_at>=created_at AND consumed_at<expires_at))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE refresh_family (
  id BINARY(16) PRIMARY KEY,
  sid BINARY(16) NOT NULL,
  client_id VARCHAR(255) NOT NULL,
  client_config_version BIGINT UNSIGNED NOT NULL,
  created_at DATETIME(6) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  ended_at DATETIME(6),
  end_reason ENUM('logout','credential_change','replay','revoked','recovery'),
  KEY family_expiry (expires_at),
  FOREIGN KEY (sid) REFERENCES sso_session(sid),
  FOREIGN KEY (client_id) REFERENCES oidc_client(id),
  CHECK (expires_at>created_at),
  CHECK ((ended_at IS NULL) = (end_reason IS NULL)),
  CHECK (ended_at IS NULL OR ended_at>=created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE refresh_token (
  id BINARY(16) PRIMARY KEY,
  family_id BINARY(16) NOT NULL,
  predecessor_id BINARY(16) UNIQUE,
  root_slot TINYINT GENERATED ALWAYS AS (IF(predecessor_id IS NULL,1,NULL)) STORED,
  fingerprint_version SMALLINT UNSIGNED NOT NULL CHECK (fingerprint_version>0),
  digest BINARY(32) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  consumed_at DATETIME(6),
  UNIQUE (family_id,id),
  UNIQUE (family_id,root_slot),
  UNIQUE (fingerprint_version,digest),
  FOREIGN KEY (family_id) REFERENCES refresh_family(id),
  FOREIGN KEY (family_id,predecessor_id) REFERENCES refresh_token(family_id,id),
  CHECK (predecessor_id IS NULL OR predecessor_id<>id),
  CHECK (consumed_at IS NULL OR consumed_at>=created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE token_issuance (
  id BINARY(16) PRIMARY KEY,
  client_id VARCHAR(255) NOT NULL,
  client_config_version BIGINT UNSIGNED NOT NULL,
  sid BINARY(16) NOT NULL,
  kid VARCHAR(128) NOT NULL,
  code_id BINARY(16) UNIQUE,
  previous_refresh_id BINARY(16) UNIQUE,
  refresh_id BINARY(16) UNIQUE,
  access_jti BINARY(16) NOT NULL UNIQUE,
  fingerprint_version SMALLINT UNSIGNED NOT NULL CHECK (fingerprint_version>0),
  access_digest BINARY(32) NOT NULL,
  id_token_digest BINARY(32),
  issued_at DATETIME(6) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  KEY issuance_expiry (expires_at),
  FOREIGN KEY (client_id) REFERENCES oidc_client(id),
  FOREIGN KEY (sid) REFERENCES sso_session(sid),
  FOREIGN KEY (kid) REFERENCES signing_key(kid),
  FOREIGN KEY (code_id) REFERENCES authorization_code(id),
  FOREIGN KEY (previous_refresh_id) REFERENCES refresh_token(id),
  FOREIGN KEY (refresh_id) REFERENCES refresh_token(id),
  CHECK ((code_id IS NULL) <> (previous_refresh_id IS NULL)),
  CHECK (previous_refresh_id IS NULL OR (refresh_id IS NOT NULL AND refresh_id<>previous_refresh_id)),
  CHECK (expires_at>issued_at AND expires_at<=TIMESTAMPADD(MINUTE,5,issued_at))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
