-- MySQL 8.4 / InnoDB. Apply in baseline.txt order.

CREATE TABLE grant_source (
  id BINARY(16) PRIMARY KEY,
  registration_id BINARY(16) NOT NULL,
  holder_org_id BINARY(16) NOT NULL,
  membership_id BINARY(16),
  kind ENUM('root_distribution','distribution','org_use','member_use') NOT NULL,
  granted_by BINARY(16) NOT NULL,
  issuer_duty_id BINARY(16),
  issuer_org_id BINARY(16),
  created_at DATETIME(6) NOT NULL,
  ended_at DATETIME(6),
  live_root TINYINT GENERATED ALWAYS AS
    (IF(kind='root_distribution' AND ended_at IS NULL,1,NULL)) STORED,
  UNIQUE (registration_id,id),
  UNIQUE (registration_id,live_root),
  KEY org_rights (holder_org_id,registration_id,ended_at),
  KEY membership_sources (membership_id,ended_at),
  FOREIGN KEY (registration_id) REFERENCES app_registration(id),
  FOREIGN KEY (holder_org_id) REFERENCES organization(id),
  FOREIGN KEY (membership_id) REFERENCES membership(id),
  FOREIGN KEY (issuer_duty_id,granted_by,issuer_org_id) REFERENCES admin_duty(id,account_id,org_id),
  CHECK ((issuer_duty_id IS NULL) = (issuer_org_id IS NULL)),
  CHECK (kind='root_distribution' OR issuer_duty_id IS NOT NULL),
  FOREIGN KEY (granted_by) REFERENCES account(id),
  CHECK ((kind='member_use') = (membership_id IS NOT NULL)),
  CHECK (ended_at IS NULL OR ended_at>=created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE grant_edge (
  child_id BINARY(16) PRIMARY KEY,
  registration_id BINARY(16) NOT NULL,
  upstream_id BINARY(16) NOT NULL,
  FOREIGN KEY (registration_id,child_id) REFERENCES grant_source(registration_id,id),
  FOREIGN KEY (registration_id,upstream_id) REFERENCES grant_source(registration_id,id),
  KEY grant_children (registration_id,upstream_id),
  CHECK (child_id<>upstream_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
