-- 0049 down: no staff; the proof kinds as 0044 left them.
BEGIN;
DROP VIEW IF EXISTS staff_reads_daily;
DROP VIEW IF EXISTS society_staff;
DROP FUNCTION IF EXISTS staff_reads_prune();
DROP TABLE IF EXISTS staff_reads;
DROP FUNCTION IF EXISTS staff_read_admissible();
DROP FUNCTION IF EXISTS staff_can_read(UUID, UUID);
DROP TABLE IF EXISTS staff_assignments;
DROP FUNCTION IF EXISTS staff_assignment_admissible();
DROP FUNCTION IF EXISTS staff_proof_spend(UUID, UUID, TEXT);
DROP FUNCTION IF EXISTS operator_end_staff(UUID, TEXT, TEXT, TEXT);
DROP FUNCTION IF EXISTS operator_create_staff(TEXT, TEXT, BOOLEAN, TEXT, TEXT, TEXT);
DROP FUNCTION IF EXISTS staff_operator_said(TEXT, TEXT, TEXT);
DROP TRIGGER IF EXISTS members_never_staff ON members;
DROP FUNCTION IF EXISTS member_never_staff();
DROP TABLE IF EXISTS staff_accounts;
DROP FUNCTION IF EXISTS staff_account_admissible();
DROP FUNCTION IF EXISTS staff_super_admin(UUID);
DROP FUNCTION IF EXISTS staff_active(UUID);
ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision'));
COMMIT;
