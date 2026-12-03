-- Install in the business database. The security event Inbox has its own tables.
CREATE TABLE IF NOT EXISTS open_auth_directory_state (
  registration_id CHAR(36) PRIMARY KEY,
  epoch CHAR(36) NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
  scope_version BIGINT UNSIGNED NOT NULL DEFAULT 0,
  recovery_generation BIGINT UNSIGNED NOT NULL DEFAULT 0,
  seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
  installed BOOLEAN NOT NULL DEFAULT FALSE,
  active BOOLEAN NOT NULL DEFAULT FALSE,
  fresh_at DATETIME(6)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS open_auth_directory_org (
  registration_id CHAR(36) NOT NULL,
  id CHAR(36) NOT NULL,
  parent_id CHAR(36),
  kind ENUM('base','department','subdepartment','group') NOT NULL,
  name VARCHAR(160) NOT NULL,
  state ENUM('draft','active','archived') NOT NULL,
  PRIMARY KEY (registration_id,id),
  KEY directory_parent (registration_id,parent_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS open_auth_directory_person (
  registration_id CHAR(36) NOT NULL,
  issuer VARCHAR(255) NOT NULL,
  subject VARCHAR(255) NOT NULL,
  display_name VARCHAR(160) NOT NULL,
  state ENUM('pending','active','disabled') NOT NULL,
  frozen BOOLEAN NOT NULL,
  PRIMARY KEY (registration_id,issuer,subject)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS open_auth_directory_relation (
  registration_id CHAR(36) NOT NULL,
  id CHAR(36) NOT NULL,
  kind ENUM('membership','duty') NOT NULL,
  organization_id CHAR(36) NOT NULL,
  issuer VARCHAR(255) NOT NULL,
  subject VARCHAR(255) NOT NULL,
  PRIMARY KEY (registration_id,kind,id),
  FOREIGN KEY (registration_id,organization_id) REFERENCES open_auth_directory_org(registration_id,id),
  FOREIGN KEY (registration_id,issuer,subject) REFERENCES open_auth_directory_person(registration_id,issuer,subject) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS open_auth_directory_inbox (
  registration_id CHAR(36) NOT NULL,
  seq BIGINT UNSIGNED NOT NULL,
  event_id CHAR(36) NOT NULL,
  PRIMARY KEY (registration_id,seq),
  UNIQUE (registration_id,event_id)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS open_auth_directory_snapshot_stage (
  registration_id CHAR(36) NOT NULL,
  epoch CHAR(36) NOT NULL,
  page INT UNSIGNED NOT NULL,
  payload JSON NOT NULL CHECK (JSON_TYPE(payload)='ARRAY'),
  PRIMARY KEY (registration_id,epoch,page)
) ENGINE=InnoDB;
