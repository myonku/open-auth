-- Apply to the business application's shared MySQL database.
CREATE TABLE open_auth_stream (
  registration_id CHAR(36) PRIMARY KEY,
  stream_epoch CHAR(36) NOT NULL,
  seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
  instant_cutoff BIGINT UNSIGNED NOT NULL DEFAULT 0,
  snapshot_ref VARCHAR(43),
  reconciled_at DATETIME(6)
) ENGINE=InnoDB;

CREATE TABLE open_auth_subject_cutoff (
  registration_id CHAR(36) NOT NULL,
  subject VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin NOT NULL,
  instant_cutoff BIGINT UNSIGNED NOT NULL,
  PRIMARY KEY (registration_id,subject)
) ENGINE=InnoDB;

CREATE TABLE open_auth_inbox (
  registration_id CHAR(36) NOT NULL,
  stream_epoch CHAR(36) NOT NULL,
  seq BIGINT UNSIGNED NOT NULL,
  event_id CHAR(36) NOT NULL,
  PRIMARY KEY (registration_id,stream_epoch,seq),
  UNIQUE (registration_id,event_id)
) ENGINE=InnoDB;

CREATE TABLE open_auth_connection (
  registration_id CHAR(36) NOT NULL,
  credential_fingerprint BINARY(32) NOT NULL,
  usable BOOLEAN NOT NULL,
  PRIMARY KEY (registration_id,credential_fingerprint)
) ENGINE=InnoDB;
