-- MySQL 8.4 / InnoDB. Apply in baseline.txt order.

CREATE TABLE approval_request (
  id BINARY(16) PRIMARY KEY,
  kind ENUM('register','join','transfer','assign_child','leave','resign','bootstrap') NOT NULL,
  initiator_id BINARY(16),
  subject_id BINARY(16),
  declared_base_id BINARY(16),
  requested_email VARCHAR(320),
  requested_display_name VARCHAR(160),
  target_org_id BINARY(16),
  old_membership_id BINARY(16),
  duty_id BINARY(16),
  bootstrap_membership BOOLEAN,
  reason VARCHAR(1000),
  resolved_at DATETIME(6),
  resolution_code VARCHAR(96),
  state ENUM('pending','approved','rejected','withdrawn','expired','invalid') NOT NULL,
  version BIGINT UNSIGNED NOT NULL DEFAULT 1,
  created_at DATETIME(6) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  KEY subject_requests (subject_id,state,created_at),
  KEY target_requests (target_org_id,state,created_at),
  KEY old_relation_requests (old_membership_id,state),
  KEY review_expiry (state,expires_at),
  FOREIGN KEY (initiator_id) REFERENCES account(id),
  FOREIGN KEY (subject_id) REFERENCES account(id),
  FOREIGN KEY (declared_base_id) REFERENCES organization(id),
  FOREIGN KEY (target_org_id) REFERENCES organization(id),
  FOREIGN KEY (old_membership_id) REFERENCES membership(id),
  FOREIGN KEY (duty_id) REFERENCES admin_duty(id),
  CHECK (expires_at>created_at),
  CHECK ((kind='bootstrap') = (bootstrap_membership IS NOT NULL)),
  CHECK (bootstrap_membership IS NULL OR bootstrap_membership IN (0,1)),
  CHECK ((state='pending' AND resolved_at IS NULL AND resolution_code IS NULL)
      OR (state<>'pending' AND resolved_at IS NOT NULL AND resolution_code IS NOT NULL)),
  CHECK (resolved_at IS NULL OR resolved_at>=created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE approval_step (
  request_id BINARY(16) NOT NULL,
  side ENUM('source','target','superior','system') NOT NULL,
  org_id BINARY(16),
  actor_id BINARY(16),
  actor_duty_id BINARY(16),
  acting_org_id BINARY(16),
  reason VARCHAR(1000),
  decision ENUM('approve','reject'),
  decided_at DATETIME(6),
  PRIMARY KEY (request_id,side),
  KEY pending_by_org (org_id,decision),
  FOREIGN KEY (request_id) REFERENCES approval_request(id),
  FOREIGN KEY (org_id) REFERENCES organization(id),
  FOREIGN KEY (actor_id) REFERENCES account(id),
  FOREIGN KEY (actor_duty_id,actor_id,acting_org_id) REFERENCES admin_duty(id,account_id,org_id),
  CHECK ((actor_duty_id IS NULL) = (acting_org_id IS NULL)),
  CHECK ((decision IS NULL AND actor_id IS NULL AND actor_duty_id IS NULL AND decided_at IS NULL)
      OR (decision IS NOT NULL AND actor_id IS NOT NULL AND decided_at IS NOT NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
