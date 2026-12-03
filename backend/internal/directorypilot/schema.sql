-- Install alongside appdirectory/schema.sql and appinbox/schema.sql in a pilot database.
CREATE TABLE pilot_config (
  singleton TINYINT PRIMARY KEY CHECK (singleton=1),
  registration_id CHAR(36) NOT NULL,
  preset ENUM('administrative','production') NOT NULL
) ENGINE=InnoDB;

CREATE TABLE pilot_person (
  id VARCHAR(64) PRIMARY KEY,
  kind ENUM('mapped','unmapped','maintenance') NOT NULL,
  display_name VARCHAR(160) NOT NULL,
  issuer VARCHAR(255),
  subject VARCHAR(255),
  login VARCHAR(64) UNIQUE,
  password_hash VARBINARY(72),
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  UNIQUE (issuer,subject),
  CHECK ((issuer IS NULL)=(subject IS NULL)),
  CHECK ((kind='mapped')=(issuer IS NOT NULL)),
  CHECK ((login IS NULL)=(password_hash IS NULL)),
  CHECK (kind<>'mapped' OR login IS NULL)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE pilot_org (
  id CHAR(36) PRIMARY KEY,
  name VARCHAR(160) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE pilot_relation (
  organization_id CHAR(36) NOT NULL,
  person_id VARCHAR(64) NOT NULL,
  position VARCHAR(160) NOT NULL,
  PRIMARY KEY (organization_id,person_id),
  FOREIGN KEY (organization_id) REFERENCES pilot_org(id),
  FOREIGN KEY (person_id) REFERENCES pilot_person(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE pilot_flow (
  digest BINARY(32) PRIMARY KEY,
  state VARCHAR(64) NOT NULL,
  nonce VARCHAR(64) NOT NULL,
  verifier VARCHAR(128) NOT NULL,
  expires DATETIME(6) NOT NULL,
  KEY (expires)
) ENGINE=InnoDB;

CREATE TABLE pilot_session (
  digest BINARY(32) PRIMARY KEY,
  person_id VARCHAR(64) NOT NULL,
  admission JSON,
  expires DATETIME(6) NOT NULL,
  FOREIGN KEY (person_id) REFERENCES pilot_person(id),
  KEY (expires)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE pilot_activity (
  id CHAR(36) PRIMARY KEY,
  person_id VARCHAR(64) NOT NULL,
  organization_id CHAR(36) NOT NULL,
  detail VARCHAR(160) NOT NULL,
  occurred_at DATETIME(6) NOT NULL,
  FOREIGN KEY (person_id) REFERENCES pilot_person(id),
  KEY (person_id,occurred_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE pilot_audit (
  id CHAR(36) PRIMARY KEY,
  actor_id VARCHAR(64),
  person_id VARCHAR(64),
  action VARCHAR(64) NOT NULL,
  outcome ENUM('allowed','denied') NOT NULL,
  occurred_at DATETIME(6) NOT NULL
) ENGINE=InnoDB;
