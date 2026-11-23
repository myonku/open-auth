-- MySQL 8.4 / InnoDB. Apply in baseline.txt order.

-- A single address key covers pending applications, pending bindings, and verified bindings.
CREATE TABLE email_claim (
  normalized VARCHAR(320) CHARACTER SET ascii COLLATE ascii_bin PRIMARY KEY,
  display_email VARCHAR(320) CHARACTER SET ascii NOT NULL,
  kind ENUM('registration','reservation','bound') NOT NULL,
  request_id BINARY(16) UNIQUE,
  account_id BINARY(16),
  bound_account_id BINARY(16) GENERATED ALWAYS AS (IF(kind='bound',account_id,NULL)) STORED UNIQUE,
  reserved_account_id BINARY(16) GENERATED ALWAYS AS (IF(kind='reservation',account_id,NULL)) STORED UNIQUE,
  created_at DATETIME(6) NOT NULL,
  verified_at DATETIME(6),
  expires_at DATETIME(6),
  KEY email_claim_expiry (expires_at),
  FOREIGN KEY (request_id) REFERENCES approval_request(id),
  FOREIGN KEY (account_id) REFERENCES account(id),
  CHECK (normalized=LOWER(TRIM(display_email)) AND normalized LIKE '%_@_%'),
  CHECK ((kind='registration' AND request_id IS NOT NULL AND account_id IS NULL)
      OR (kind IN ('reservation','bound') AND request_id IS NULL AND account_id IS NOT NULL)),
  CHECK ((kind='bound') = (expires_at IS NULL)),
  CHECK (kind<>'bound' OR verified_at IS NOT NULL),
  CHECK (expires_at IS NULL OR expires_at>created_at),
  CHECK (verified_at IS NULL OR (verified_at>=created_at AND (expires_at IS NULL OR verified_at<expires_at)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE email_challenge (
  id BINARY(16) PRIMARY KEY,
  fingerprint_version SMALLINT UNSIGNED NOT NULL CHECK (fingerprint_version>0),
  digest BINARY(32) NOT NULL,
  purpose ENUM('register','bind','change') NOT NULL,
  normalized VARCHAR(320) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  account_id BINARY(16),
  expected_email_version BIGINT UNSIGNED,
  created_at DATETIME(6) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  consumed_at DATETIME(6),
  cancelled_at DATETIME(6),
  live_slot TINYINT GENERATED ALWAYS AS (IF(consumed_at IS NULL AND cancelled_at IS NULL,1,NULL)) STORED,
  UNIQUE (fingerprint_version,digest),
  UNIQUE (normalized,purpose,live_slot),
  KEY challenge_expiry (expires_at),
  FOREIGN KEY (account_id) REFERENCES account(id),
  CHECK ((purpose='register') = (account_id IS NULL)),
  CHECK ((account_id IS NULL) = (expected_email_version IS NULL)),
  CHECK (expires_at>created_at AND expires_at<=TIMESTAMPADD(MINUTE,30,created_at)),
  CHECK (consumed_at IS NULL OR (cancelled_at IS NULL AND consumed_at>=created_at AND consumed_at<expires_at)),
  CHECK (cancelled_at IS NULL OR cancelled_at>=created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE registration_verification_session (
  id BINARY(16) PRIMARY KEY,
  challenge_id BINARY(16) NOT NULL UNIQUE,
  fingerprint_version SMALLINT UNSIGNED NOT NULL CHECK (fingerprint_version>0),
  digest BINARY(32) NOT NULL,
  submitted_request_id BINARY(16) UNIQUE,
  created_at DATETIME(6) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  UNIQUE (fingerprint_version,digest),
  KEY verification_session_expiry (expires_at),
  FOREIGN KEY (challenge_id) REFERENCES email_challenge(id),
  FOREIGN KEY (submitted_request_id) REFERENCES approval_request(id),
  CHECK (expires_at>created_at AND expires_at<=TIMESTAMPADD(MINUTE,30,created_at))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
