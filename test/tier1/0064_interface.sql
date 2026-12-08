-- 0064's INTERFACE: "M0" for suite 0064, GENERATED (gen0064.py): the act
-- kinds, the target column, the reads, the two tables; no rule.
BEGIN;
ALTER TABLE credential_acts DROP CONSTRAINT credential_acts_kind_check;
ALTER TABLE credential_acts ADD CONSTRAINT credential_acts_kind_check CHECK (kind IN ('pin_change', 'member_reset',
  'phone_change', 'lock_release', 'signatory_reset_request', 'signatory_phone_request', 'signatory_approval',
  'ledger_batch', 'guarantee', 'guarantee_withdrawal', 'approval_signature', 'approval_rejection',
  'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request', 'enrolment_issue',
  'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account', 'bank_name_confirmation',
  'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal', 'monthly_target', 'contribution_reminder'));
ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment',
  'society_founding', 'founding_officer', 'society_setting', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal', 'monthly_target', 'contribution_reminder'));

ALTER TABLE societies ADD COLUMN monthly_target_kobo BIGINT CONSTRAINT monthly_target_positive CHECK (monthly_target_kobo > 0);
-- Who changed a setting, when a signatory did (NULL for the operator and staff,
-- who are named in operator_name).
ALTER TABLE society_settings_log ADD COLUMN signatory_user_id UUID REFERENCES users(id);

-- Lagos today, and the first day of its month.
CREATE FUNCTION lagos_today() RETURNS DATE STABLE SET search_path = public, pg_temp AS $$
  SELECT (auth_now() AT TIME ZONE 'Africa/Lagos')::date
$$ LANGUAGE sql;

-- What a member has contributed to their savings in the month starting p_month,
-- by value date, net of reversals.
CREATE FUNCTION member_month_paid(p_member UUID, p_month DATE) RETURNS BIGINT
STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT coalesce(-sum(l.amount_kobo), 0)::bigint
    FROM ledger_lines l
    JOIN ledger_entries e ON e.id = l.entry_id
    JOIN accounts a ON a.id = l.account_id AND a.role = 'member_savings'
   WHERE l.member_id = p_member AND e.kind = 'contribution_in'
     AND e.value_date >= date_trunc('month', p_month)::date
     AND e.value_date < (date_trunc('month', p_month) + interval '1 month')::date
$$ LANGUAGE sql;

CREATE TABLE monthly_target_changes (
  act_id     UUID PRIMARY KEY REFERENCES credential_acts(id),
  society_id UUID NOT NULL REFERENCES societies(id),
  new_kobo   BIGINT NOT NULL,
  reason     TEXT NOT NULL,
  at         TIMESTAMPTZ NOT NULL DEFAULT auth_now()
);

CREATE TABLE contribution_reminders (
  id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  act_id         UUID NOT NULL REFERENCES credential_acts(id),
  society_id     UUID NOT NULL REFERENCES societies(id),
  member_id      UUID NOT NULL REFERENCES members(id),
  month          DATE NOT NULL,
  on_day         DATE NOT NULL,
  target_kobo    BIGINT NOT NULL,
  shortfall_kobo BIGINT NOT NULL,
  at             TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  CONSTRAINT contribution_reminder_once_a_day UNIQUE (member_id, on_day)
);
CREATE INDEX contribution_reminders_member ON contribution_reminders (member_id, at);

COMMIT;
