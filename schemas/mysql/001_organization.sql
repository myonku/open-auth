-- MySQL 8.4 / InnoDB. Apply in baseline.txt order.

CREATE TABLE organization (
  id BINARY(16) PRIMARY KEY,
  parent_id BINARY(16),
  kind ENUM('base','department','subdepartment','group') NOT NULL,
  name VARCHAR(160) NOT NULL,
  state ENUM('draft','active','archived') NOT NULL,
  version BIGINT UNSIGNED NOT NULL DEFAULT 1,
  FOREIGN KEY (parent_id) REFERENCES organization(id),
  CHECK ((kind='base') = (parent_id IS NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
