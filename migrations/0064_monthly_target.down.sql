BEGIN;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM monthly_target_changes) OR EXISTS (SELECT 1 FROM contribution_reminders)
     OR EXISTS (SELECT 1 FROM societies WHERE monthly_target_kobo IS NOT NULL) THEN
    RAISE EXCEPTION 'refusing to roll back 0064: monthly targets or reminders are recorded';
  END IF;
END $$;
DROP TABLE contribution_reminders;
DROP FUNCTION contribution_reminder_admissible();
DROP TABLE monthly_target_changes;
DROP FUNCTION monthly_target_change_admissible();
DROP FUNCTION monthly_target_immutable();

CREATE OR REPLACE FUNCTION staff_set_society_setting(p_staff UUID, p_proof UUID, p_society UUID, p_setting TEXT, p_value BIGINT,
    p_ref TEXT, p_date DATE, p_reason TEXT)
  RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE op TEXT; lg TEXT;
BEGIN
  PERFORM staff_may_act(p_staff, p_society);
  PERFORM staff_proof_spend(p_proof, p_staff, 'society_setting');
  op := staff_as_operator(p_staff); lg := staff_as_login(p_staff);
  CASE p_setting
  WHEN 'withdrawal_quorum' THEN PERFORM operator_set_withdrawal_quorum(p_society, p_value::int, op, lg, p_ref, p_date, p_reason);
  WHEN 'write_off_quorum'  THEN PERFORM operator_set_write_off_quorum(p_society, p_value::int, op, lg, p_ref, p_date, p_reason);
  WHEN 'signature_count'   THEN PERFORM operator_set_signature_count(p_society, p_value::int, op, lg, p_ref, p_date, p_reason);
  WHEN 'account_floor'     THEN PERFORM operator_set_account_floor(p_society, p_value, op, lg, p_ref, p_date, p_reason);
  WHEN 'guard_threshold'   THEN PERFORM operator_set_guard_threshold(p_society, p_value, op, lg, p_ref, p_date, p_reason);
  ELSE PERFORM auth_refuse('staff_setting_known', format('no such setting: %s', p_setting));
  END CASE;
  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (p_staff, p_society, 'setting', p_setting || ' = ' || p_value::text, p_reason);
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION staff_set_society_setting(UUID, UUID, UUID, TEXT, BIGINT, TEXT, DATE, TEXT) FROM PUBLIC;

DROP FUNCTION operator_set_monthly_target(UUID, BIGINT, TEXT, TEXT, TEXT, DATE, TEXT);
DROP FUNCTION member_month_paid(UUID, DATE);
DROP FUNCTION lagos_today();
ALTER TABLE society_settings_log DROP COLUMN signatory_user_id;
ALTER TABLE societies DROP COLUMN monthly_target_kobo;

ALTER TABLE credential_acts DROP CONSTRAINT credential_acts_kind_check;
ALTER TABLE credential_acts ADD CONSTRAINT credential_acts_kind_check CHECK (kind IN ('pin_change', 'member_reset',
  'phone_change', 'lock_release', 'signatory_reset_request', 'signatory_phone_request', 'signatory_approval',
  'ledger_batch', 'guarantee', 'guarantee_withdrawal', 'approval_signature', 'approval_rejection',
  'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request', 'enrolment_issue',
  'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account', 'bank_name_confirmation',
  'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal'));
ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment',
  'society_founding', 'founding_officer', 'society_setting', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal'));
COMMIT;
