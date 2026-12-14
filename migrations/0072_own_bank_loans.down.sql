-- 0072 down: a society on its own bank records its loans' money no longer.
-- Refused while any entry names a bank reference: those records are the
-- society's books and are not dropped.
BEGIN;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM ledger_entries WHERE bank_reference IS NOT NULL) THEN
    RAISE EXCEPTION 'entries name a bank reference: a society on its own bank recorded its loans'' money; 0072 is not undone';
  END IF;
END $$;
DROP TRIGGER ledger_entries_own_bank_loan ON ledger_entries;
DROP FUNCTION own_bank_loan_needs_act();
DROP FUNCTION loan_record_repayment(UUID, UUID, TEXT, DATE, BIGINT, TEXT, TEXT);
DROP FUNCTION loan_record_disbursement(UUID, UUID, TEXT, DATE, TEXT);
DROP FUNCTION loan_record_reference(TEXT);
DROP FUNCTION loan_record_date(DATE);
DROP FUNCTION loan_record_act(UUID, TEXT);
DROP FUNCTION loan_recorder_admissible(UUID, UUID, TEXT);
ALTER TABLE ledger_entries DROP COLUMN bank_reference;
COMMIT;
