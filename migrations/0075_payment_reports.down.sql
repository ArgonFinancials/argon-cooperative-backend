-- 0075 down: payment reports no longer. Refused while any report exists:
-- a member's report and its receipt are the society's record.
BEGIN;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM payment_reports) THEN
    RAISE EXCEPTION 'members have reported payments: 0075 is not undone';
  END IF;
END $$;
DROP FUNCTION payment_report_reject(UUID, UUID, TEXT, TEXT);
DROP FUNCTION payment_report_confirm(UUID, UUID, TEXT);
DROP FUNCTION payment_report_decidable(UUID, UUID, TEXT);
DROP FUNCTION payment_report_file(UUID, UUID, TEXT, UUID, BIGINT, DATE, TEXT, BYTEA, TEXT);
DROP TABLE payment_report_decisions;
DROP TABLE payment_reports;
DROP FUNCTION payment_report_immutable();
COMMIT;
