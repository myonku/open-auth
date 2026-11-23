-- MySQL 8.4 / InnoDB. Apply in baseline.txt order.

CREATE TABLE mail_delivery (
  id BINARY(16) PRIMARY KEY,
  operation_id BINARY(16) NOT NULL,
  kind ENUM('verify_address','credential_action','notice','address_changed') NOT NULL,
  account_id BINARY(16),
  recipient VARCHAR(320) CHARACTER SET ascii NOT NULL,
  expected_email_version BIGINT UNSIGNED,
  action_id BINARY(16),
  challenge_id BINARY(16),
  template_key VARCHAR(96) NOT NULL,
  secret_envelope JSON,
  state ENUM('pending','sent','cancelled','failed') NOT NULL,
  created_at DATETIME(6) NOT NULL,
  next_attempt_at DATETIME(6) NOT NULL,
  completed_at DATETIME(6),
  attempts INT UNSIGNED NOT NULL DEFAULT 0,
  last_error_code VARCHAR(96),
  UNIQUE (operation_id,kind,recipient),
  KEY mail_work (state,next_attempt_at),
  FOREIGN KEY (account_id) REFERENCES account(id),
  FOREIGN KEY (action_id) REFERENCES credential_action(id),
  FOREIGN KEY (challenge_id) REFERENCES email_challenge(id),
  CHECK ((kind='credential_action') = (action_id IS NOT NULL)),
  CHECK ((kind='verify_address') = (challenge_id IS NOT NULL)),
  CHECK (kind='verify_address' OR account_id IS NOT NULL),
  CHECK ((account_id IS NULL) = (expected_email_version IS NULL)),
  CHECK ((state='pending' AND kind IN ('verify_address','credential_action')) = (secret_envelope IS NOT NULL)),
  CHECK (secret_envelope IS NULL OR JSON_TYPE(secret_envelope)='OBJECT'),
  CHECK ((state='pending') = (completed_at IS NULL)),
  CHECK (next_attempt_at>=created_at),
  CHECK (completed_at IS NULL OR completed_at>=created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

-- The current pointer and its version commit with the profile audit.
CREATE TABLE avatar (
  account_id BINARY(16) PRIMARY KEY,
  blob_id BINARY(16) UNIQUE,
  version BIGINT UNSIGNED NOT NULL CHECK (version>0),
  updated_at DATETIME(6) NOT NULL,
  FOREIGN KEY (account_id) REFERENCES account(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE audit_entry (
  id BINARY(16) PRIMARY KEY,
  occurred_at DATETIME(6) NOT NULL,
  retain_until DATETIME(6) NOT NULL,
  category ENUM('routine_read','security','business_write') NOT NULL,
  actor_id BINARY(16),
  acting_org_id BINARY(16),
  subject_id BINARY(16),
  registration_id BINARY(16),
  scope_org_id BINARY(16),
  action VARCHAR(96) NOT NULL,
  outcome ENUM('success','denied','error') NOT NULL,
  result_code VARCHAR(96) NOT NULL,
  request_id BINARY(16),
  operation_id BINARY(16),
  safe_details JSON,
  KEY audit_org_time (scope_org_id,occurred_at,id),
  KEY audit_time (occurred_at,id),
  KEY audit_retention (retain_until,id),
  KEY audit_operation (operation_id),
  CHECK (safe_details IS NULL OR JSON_TYPE(safe_details)='OBJECT'),
  CHECK (retain_until=TIMESTAMPADD(DAY,IF(category='routine_read' AND outcome='success',30,365),occurred_at))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
