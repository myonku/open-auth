-- P-05 platform notifications. Application delivery streams have their own tables.
CREATE TABLE platform_notification_event (
  id BINARY(16) PRIMARY KEY,
  request_id BINARY(16) NOT NULL,
  request_version BIGINT UNSIGNED NOT NULL,
  kind ENUM('approval','invitation','result') NOT NULL,
  side ENUM('','source','target','superior','system') NOT NULL,
  result_state ENUM('pending','approved','rejected','withdrawn','expired','invalid'),
  created_at DATETIME(6) NOT NULL,
  next_attempt_at DATETIME(6) NOT NULL,
  delivered_at DATETIME(6),
  UNIQUE (request_id,request_version,kind,side),
  KEY notification_work (delivered_at,next_attempt_at,id),
  FOREIGN KEY (request_id) REFERENCES approval_request(id),
  CHECK ((kind='result') = (result_state IS NOT NULL)),
  CHECK (kind<>'approval' OR side<>'')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE platform_message (
  id BINARY(16) PRIMARY KEY,
  event_id BINARY(16) NOT NULL,
  recipient_id BINARY(16) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  read_at DATETIME(6),
  UNIQUE (event_id,recipient_id),
  KEY recipient_list (recipient_id,created_at DESC,id),
  KEY recipient_unread (recipient_id,read_at),
  FOREIGN KEY (event_id) REFERENCES platform_notification_event(id) ON DELETE CASCADE,
  FOREIGN KEY (recipient_id) REFERENCES account(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

UPDATE schema_baseline SET baseline_version=7,applied_at=UTC_TIMESTAMP(6) WHERE singleton=1 AND baseline_version=6;
