-- =============================================================================
-- 0064 — A MONTHLY CONTRIBUTION TARGET PER SOCIETY, AND REMINDING WHO IS SHORT
--
-- Decided by the user, 2026-12-04 (piece 5 of the redesign): one monthly
-- contribution amount per society, set at founding and changeable by the
-- society's signatories; members see paid against the target; officers see
-- who has not paid. 2026-12-08: "Remind unpaid" reminds in the app only (SMS
-- stays for money moving).
--
-- LEDGER_CONTRACT §10, checked before building:
--   · the TARGET moves no money and protects nobody's savings: it is a goal,
--     not a rule like the quorum or the floor that a member's money rests on.
--     Nobody benefits from setting it. Staff set it on the society's
--     resolution (as any setting, 0051); a current SIGNATORY changes it on
--     their own PIN with a reason, recorded in the society's settings log with
--     who did it. A non-signatory officer does not;
--   · a REMINDER moves no money and is only a notice to the member. Any
--     current officer sends it, on their own PIN; it reaches only an active
--     member of their own society who is short this month, at most once a
--     day, its shortfall computed here, never the caller's.
--
-- Tests: test/tier1/tier1_0064_test.go (suite 0064).
-- =============================================================================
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

-- ---- the target ---------------------------------------------------------------------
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

CREATE FUNCTION operator_set_monthly_target(p_society UUID, p_kobo BIGINT, p_operator TEXT, p_login TEXT, p_ref TEXT, p_date DATE, p_reason TEXT)
  RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  v_old BIGINT;
BEGIN
  IF p_operator IS NULL OR btrim(p_operator) = '' THEN PERFORM auth_refuse('operator_names_themselves', 'an operator names themselves: someone with shell access is not attribution'); END IF;
  IF p_login IS NULL OR btrim(p_login) = '' THEN PERFORM auth_refuse('operator_login_recorded', 'the server login that ran this is recorded beside the operator'); END IF;
  IF p_reason IS NULL OR btrim(p_reason) = '' THEN PERFORM auth_refuse('operator_gives_reason', 'a change to a society''s rules says why'); END IF;
  IF p_ref IS NULL OR btrim(p_ref) = '' OR p_date IS NULL THEN PERFORM auth_refuse('society_resolution_required', 'the operator carries out the society''s decision: name its resolution (minutes reference and date)'); END IF;
  IF p_date > current_date THEN PERFORM auth_refuse('society_resolution_not_future', 'a resolution is passed before it is carried out; this one is dated in the future'); END IF;
  IF p_kobo IS NULL OR p_kobo <= 0 THEN PERFORM auth_refuse('monthly_target_positive', 'a monthly target is an amount above nothing'); END IF;
  SELECT monthly_target_kobo INTO v_old FROM societies WHERE id = p_society FOR UPDATE;
  UPDATE societies SET monthly_target_kobo = p_kobo WHERE id = p_society;
  INSERT INTO society_settings_log (society_id, setting, old_value, new_value, operator_name, server_login, resolution_ref, resolution_date, reason)
    VALUES (p_society, 'monthly_target_kobo', v_old::text, p_kobo::text, p_operator, p_login, p_ref, p_date, p_reason);
END $$ LANGUAGE plpgsql;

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
  WHEN 'monthly_target'    THEN PERFORM operator_set_monthly_target(p_society, p_value, op, lg, p_ref, p_date, p_reason);
  ELSE PERFORM auth_refuse('staff_setting_known', format('no such setting: %s', p_setting));
  END CASE;
  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (p_staff, p_society, 'setting', p_setting || ' = ' || p_value::text, p_reason);
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION staff_set_society_setting(UUID, UUID, UUID, TEXT, BIGINT, TEXT, DATE, TEXT) FROM PUBLIC;

-- A signatory's change: one row per change, on their own monthly_target act.
CREATE TABLE monthly_target_changes (
  act_id     UUID PRIMARY KEY REFERENCES credential_acts(id),
  society_id UUID NOT NULL REFERENCES societies(id),
  new_kobo   BIGINT NOT NULL,
  reason     TEXT NOT NULL,
  at         TIMESTAMPTZ NOT NULL DEFAULT auth_now()
);

CREATE FUNCTION monthly_target_change_admissible() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a     credential_acts%ROWTYPE;
  v_old BIGINT;
BEGIN
  SELECT * INTO a FROM credential_acts WHERE id = NEW.act_id;
  IF a.kind IS DISTINCT FROM 'monthly_target' THEN
    PERFORM auth_refuse('monthly_target_act', format('a monthly target is changed on a monthly_target act, not %s', a.kind));
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('monthly_target_same_transaction', 'the act and the change are one event: the act is written in the change''s transaction');
  END IF;
  IF NOT EXISTS (SELECT 1 FROM appointments ap JOIN members m ON m.id = ap.member_id
                  WHERE m.user_id = a.actor_user_id AND ap.society_id = NEW.society_id AND ap.is_signatory
                    AND ap.held_from <= current_date AND (ap.held_until IS NULL OR ap.held_until >= current_date)) THEN
    PERFORM auth_refuse('monthly_target_by_signatory', 'only a current signatory of the society changes its monthly target');
  END IF;
  IF NEW.new_kobo IS NULL OR NEW.new_kobo <= 0 THEN
    PERFORM auth_refuse('monthly_target_positive', 'a monthly target is an amount above nothing');
  END IF;
  IF length(btrim(coalesce(NEW.reason, ''))) < 10 THEN
    PERFORM auth_refuse('monthly_target_reason', 'say why the target changes, in a sentence the members can read');
  END IF;
  NEW.at := auth_now();
  SELECT monthly_target_kobo INTO v_old FROM societies WHERE id = NEW.society_id FOR UPDATE;
  UPDATE societies SET monthly_target_kobo = NEW.new_kobo WHERE id = NEW.society_id;
  INSERT INTO society_settings_log (society_id, setting, old_value, new_value, reason, signatory_user_id)
    VALUES (NEW.society_id, 'monthly_target_kobo', v_old::text, NEW.new_kobo::text, btrim(NEW.reason), a.actor_user_id);
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER monthly_target_changes_admissible BEFORE INSERT ON monthly_target_changes
  FOR EACH ROW EXECUTE FUNCTION monthly_target_change_admissible();

CREATE FUNCTION monthly_target_immutable() RETURNS TRIGGER AS $$
BEGIN
  RAISE EXCEPTION 'a % row is never altered or removed: % refused', TG_TABLE_NAME, TG_OP
    USING ERRCODE = 'check_violation', CONSTRAINT = 'monthly_target_records_immutable';
END $$ LANGUAGE plpgsql;
CREATE TRIGGER monthly_target_changes_immutable BEFORE UPDATE OR DELETE ON monthly_target_changes
  FOR EACH ROW EXECUTE FUNCTION monthly_target_immutable();

-- ---- reminding a member who is short ------------------------------------------------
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

CREATE FUNCTION contribution_reminder_admissible() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a      credential_acts%ROWTYPE;
  target BIGINT;
  paid   BIGINT;
BEGIN
  SELECT * INTO a FROM credential_acts WHERE id = NEW.act_id;
  IF a.kind IS DISTINCT FROM 'contribution_reminder' THEN
    PERFORM auth_refuse('contribution_reminder_act', format('a reminder is sent on a contribution_reminder act, not %s', a.kind));
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('contribution_reminder_same_transaction', 'the act and its reminders are one event: the act is written in their transaction');
  END IF;
  IF NOT person_holds_post(a.actor_user_id, NEW.society_id) THEN
    PERFORM auth_refuse('contribution_reminder_by_officer', 'only a current officer of the society reminds its members');
  END IF;
  IF NOT EXISTS (SELECT 1 FROM members WHERE id = NEW.member_id AND society_id = NEW.society_id AND status = 'active') THEN
    PERFORM auth_refuse('contribution_reminder_to_member', 'a reminder goes to an active member of the society');
  END IF;
  SELECT monthly_target_kobo INTO target FROM societies WHERE id = NEW.society_id;
  IF target IS NULL THEN
    PERFORM auth_refuse('contribution_reminder_needs_target', 'the society has no monthly target: there is nothing to be short of');
  END IF;
  -- The month, the day and the shortfall are the database's, never the caller's.
  NEW.on_day := lagos_today();
  NEW.month := date_trunc('month', NEW.on_day)::date;
  NEW.at := auth_now();
  paid := member_month_paid(NEW.member_id, NEW.month);
  IF paid >= target THEN
    PERFORM auth_refuse('contribution_reminder_only_short', 'this member has paid the month''s target: nothing to remind');
  END IF;
  NEW.target_kobo := target;
  NEW.shortfall_kobo := target - greatest(paid, 0);
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER contribution_reminders_admissible BEFORE INSERT ON contribution_reminders
  FOR EACH ROW EXECUTE FUNCTION contribution_reminder_admissible();
CREATE TRIGGER contribution_reminders_immutable BEFORE UPDATE OR DELETE ON contribution_reminders
  FOR EACH ROW EXECUTE FUNCTION monthly_target_immutable();

COMMIT;
