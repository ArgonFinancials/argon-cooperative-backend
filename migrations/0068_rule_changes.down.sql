BEGIN;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM rule_changes) THEN
    RAISE EXCEPTION 'refusing to roll back 0068: rule changes are recorded';
  END IF;
END $$;
DROP VIEW rule_change_state;
DROP TRIGGER signatory_approvals_rule_change ON signatory_approvals;
DROP FUNCTION rule_change_at_last_signature();
DROP FUNCTION rule_change_propose(UUID, UUID, TEXT, BIGINT, TEXT, DATE, TEXT);
DROP TRIGGER approval_requests_rule_change ON approval_requests;
DROP FUNCTION rule_change_request_admissible();
DROP TABLE rule_changes;
DROP FUNCTION rule_change_immutable();
DROP FUNCTION rule_value_admissible(TEXT, BIGINT);
DROP FUNCTION society_setting_value(UUID, TEXT);
-- The act kinds as 0067 left them. movement_kind keeps 'rule_change' (a value
-- cannot be dropped; finding 21).
ALTER TABLE credential_acts DROP CONSTRAINT credential_acts_kind_check;
ALTER TABLE credential_acts ADD CONSTRAINT credential_acts_kind_check CHECK (kind IN ('pin_change', 'member_reset',
  'phone_change', 'lock_release', 'signatory_reset_request', 'signatory_phone_request', 'signatory_approval',
  'ledger_batch', 'guarantee', 'guarantee_withdrawal', 'approval_signature', 'approval_rejection',
  'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request', 'enrolment_issue',
  'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account', 'bank_name_confirmation',
  'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal', 'monthly_target', 'contribution_reminder', 'next_of_kin',
  'project_open', 'project_commitment', 'project_payee', 'project_payout_request'));
ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment',
  'society_founding', 'founding_officer', 'society_setting', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal', 'monthly_target', 'contribution_reminder', 'next_of_kin',
  'project_open', 'project_commitment', 'project_payee', 'project_payout_request'));
COMMIT;
