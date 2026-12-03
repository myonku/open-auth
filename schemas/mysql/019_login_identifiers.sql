-- MySQL 8.4 / InnoDB. Upgrade baseline 8 to 9, before starting the new gateway.
CREATE TABLE login_identifier (
  name VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin PRIMARY KEY,
  account_id BINARY(16) NOT NULL,
  binding ENUM('login','alias','reserved') NOT NULL,
  active_slot TINYINT GENERATED ALWAYS AS (CASE binding WHEN 'login' THEN 1 WHEN 'alias' THEN 2 END) STORED,
  UNIQUE (account_id,active_slot),
  FOREIGN KEY (account_id) REFERENCES account(id),
  CHECK (REGEXP_LIKE(name,'^[a-z0-9]','c') AND NOT REGEXP_LIKE(name,'[^a-z0-9._-]','c')),
  CHECK (binding<>'alias' OR CHAR_LENGTH(name) BETWEEN 3 AND 32)
) ENGINE=InnoDB;

INSERT INTO login_identifier (name,account_id,binding) SELECT login_name,id,'login' FROM account;

CREATE TRIGGER account_login_insert AFTER INSERT ON account FOR EACH ROW
  INSERT INTO login_identifier (name,account_id,binding) VALUES (NEW.login_name,NEW.id,'login');

CREATE TRIGGER account_login_reserve BEFORE UPDATE ON account FOR EACH ROW
  UPDATE login_identifier SET binding='reserved'
    WHERE OLD.login_name<>NEW.login_name AND name=OLD.login_name AND account_id=OLD.id AND binding='login';

CREATE TRIGGER account_login_reclaim BEFORE UPDATE ON account FOR EACH ROW
  DELETE FROM login_identifier
    WHERE OLD.login_name<>NEW.login_name AND name=NEW.login_name AND account_id=OLD.id AND binding='reserved';

CREATE TRIGGER account_login_update AFTER UPDATE ON account FOR EACH ROW
  INSERT INTO login_identifier (name,account_id,binding)
    SELECT NEW.login_name,NEW.id,'login' WHERE OLD.login_name<>NEW.login_name;

UPDATE schema_baseline SET baseline_version=9,applied_at=UTC_TIMESTAMP(6) WHERE singleton=1 AND baseline_version=8;
