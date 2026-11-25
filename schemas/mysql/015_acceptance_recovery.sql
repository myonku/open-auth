-- MySQL 8.4 / InnoDB. Additive upgrade from baseline 4.
CREATE TABLE avatar_storage_owner (
  singleton TINYINT UNSIGNED PRIMARY KEY CHECK (singleton=1),
  dataset_id BINARY(16) NOT NULL
) ENGINE=InnoDB;

INSERT INTO avatar_storage_owner (singleton,dataset_id)
SELECT 1, CONCAT(SUBSTRING(random_id,1,6),
  CHAR((ORD(SUBSTRING(random_id,7,1)) & 15) | 64 USING binary),
  SUBSTRING(random_id,8,1), CHAR((ORD(SUBSTRING(random_id,9,1)) & 63) | 128 USING binary),
  SUBSTRING(random_id,10))
FROM (SELECT RANDOM_BYTES(16) AS random_id) AS entropy;

ALTER TABLE admission ADD KEY admission_stream_subject (registration_id,account_id,stream_epoch,admitted_seq);
ALTER TABLE outbox_event
  ADD COLUMN subject_scope_confirmed BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN event_delivered BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN event_acked BOOLEAN NOT NULL DEFAULT FALSE,
  ADD CHECK (NOT event_acked OR event_delivered);
ALTER TABLE delivery_progress
  ADD COLUMN reconciled_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
  ADD COLUMN legacy_acked_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
  ADD CHECK (reconciled_seq<=committed_seq AND legacy_acked_seq<=materialized_seq);

-- Preserve the old effective cursor. Only retained snapshot receipts prove a
-- historical baseline, and only delivery above the old ACK proves event delivery.
UPDATE delivery_progress p JOIN (
  SELECT registration_id,stream_epoch,MAX(watermark) AS watermark FROM reconcile_batch
  WHERE acknowledged_at IS NOT NULL GROUP BY registration_id,stream_epoch
) b ON b.registration_id=p.registration_id AND b.stream_epoch=p.stream_epoch
SET p.reconciled_seq=b.watermark;

UPDATE outbox_event e JOIN delivery_progress p
  ON p.registration_id=e.registration_id AND p.stream_epoch=e.stream_epoch
SET e.event_delivered=TRUE WHERE e.materialized_at IS NOT NULL AND e.seq>p.ack_seq AND e.seq<=p.delivered_seq;

UPDATE delivery_progress SET legacy_acked_seq=ack_seq, delivered_seq=IF(delivered_seq>ack_seq,delivered_seq,0), ack_seq=0;

-- Older workers committed the terminal registration and audit with the same outbox operation.
-- If retention already removed the outbox row, the audit and terminal registration still prove the summary.
INSERT INTO operation_receipt
  (actor_scope,operation_name,idem_key,request_hash,operation_id,result_ref,result_code,safe_result,created_at)
SELECT 'system:scheduled',a.action,BIN_TO_UUID(a.operation_id),UNHEX(SHA2(r.id,256)),a.operation_id,BIN_TO_UUID(r.id),'OK',
  JSON_OBJECT('id',BIN_TO_UUID(r.id),'state','closed','version',CAST(r.version AS CHAR),'operation_id',BIN_TO_UUID(a.operation_id)),a.occurred_at
FROM audit_entry a JOIN app_registration r ON r.id=a.registration_id AND r.base_id=a.scope_org_id
LEFT JOIN operation_receipt existing ON existing.operation_id=a.operation_id
WHERE a.action='registration_close_due' AND a.category='business_write' AND a.result_code='OK' AND a.outcome='success'
  AND a.operation_id IS NOT NULL AND a.actor_id IS NULL AND r.state='closed' AND existing.operation_id IS NULL;

UPDATE schema_baseline SET baseline_version=5,applied_at=UTC_TIMESTAMP(6) WHERE singleton=1 AND baseline_version=4;
