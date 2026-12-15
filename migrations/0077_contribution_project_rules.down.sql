-- 0077 down: refused once the society has reminded by itself (a reminder with no act).
BEGIN;

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM contribution_reminders WHERE act_id IS NULL) THEN
    RAISE EXCEPTION 'automatic reminders are on the record: 0077 is not undone over them';
  END IF;
END $$;

DROP FUNCTION contribution_remind_due(UUID);
DROP FUNCTION contribution_reminder_day(UUID, DATE);
CREATE OR REPLACE FUNCTION contribution_reminder_admissible() RETURNS TRIGGER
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
ALTER TABLE contribution_reminders ALTER COLUMN act_id SET NOT NULL;
DROP TABLE contribution_reminder_runs;

CREATE OR REPLACE FUNCTION project_request_admissible() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a  credential_acts%ROWTYPE;
  pr projects%ROWTYPE;
  py RECORD;
  q  SMALLINT;
BEGIN
  IF NEW.kind IS DISTINCT FROM 'project_funding' THEN
    RETURN NEW;
  END IF;
  SELECT * INTO pr FROM projects WHERE id = NEW.project_id FOR UPDATE;   -- one request at a time per project
  SELECT * INTO a FROM credential_acts WHERE id = NEW.act_id;
  IF a.kind IS DISTINCT FROM 'project_payout_request' THEN
    PERFORM auth_refuse('project_payout_act', format('a project''s payout is asked for on a project_payout_request act, not %s', coalesce(a.kind, 'none')));
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('project_payout_same_transaction', 'the act and the request are one event: the act is written in its transaction');
  END IF;
  IF NOT person_holds_post(a.actor_user_id, pr.society_id) OR NEW.society_id IS DISTINCT FROM pr.society_id THEN
    PERFORM auth_refuse('project_payout_by_officer', 'only a current officer of the project''s society asks for its payout');
  END IF;
  IF EXISTS (SELECT 1 FROM project_refunds WHERE project_id = pr.id) OR project_committed_kobo(pr.id) < pr.target_kobo THEN
    PERFORM auth_refuse('project_payout_funded', 'a project is paid out once it is funded, and never after its refund');
  END IF;
  IF project_payout_open(pr.id) THEN
    PERFORM auth_refuse('project_payout_once', 'this project''s payout is already asked for, being paid or paid');
  END IF;
  SELECT * INTO py FROM project_payee_current WHERE project_id = pr.id;
  -- 0073: a society on its own bank pays from its own bank: the payee named
  -- is what its signatories see and sign; VFD's check is the wallet's.
  IF NOT FOUND OR NOT (py.found OR (SELECT plan FROM societies WHERE id = pr.society_id) = 'own_bank') THEN
    PERFORM auth_refuse('project_payout_needs_payee', 'name the supplier''s bank account, and let VFD confirm it, before asking for the payout');
  END IF;
  SELECT withdrawal_signatures_required INTO q FROM societies WHERE id = pr.society_id;
  IF q IS NULL THEN
    PERFORM auth_refuse('withdrawal_quorum_unset', 'this society has not decided how many signatures a payout needs');
  END IF;
  -- The database's, never the caller's: who, how much, how many signatures, how long.
  NEW.member_id := NULL;
  NEW.raised_by_user_id := a.actor_user_id;
  NEW.amount_kobo := project_committed_kobo(pr.id);
  NEW.required := q;
  NEW.raised_at := now();
  NEW.expires_at := now() + interval '14 days';
  RETURN NEW;
END $$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION society_setting_value(p_society UUID, p_setting TEXT) RETURNS BIGINT
STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT CASE p_setting
    WHEN 'signature_count'         THEN signatures_required::bigint
    WHEN 'withdrawal_quorum'       THEN withdrawal_signatures_required::bigint
    WHEN 'write_off_quorum'        THEN write_off_signatures_required::bigint
    WHEN 'withdrawal_request_days' THEN withdrawal_request_days::bigint
    WHEN 'account_floor'           THEN account_floor_kobo
    WHEN 'guard_threshold'         THEN guard_threshold_kobo
    WHEN 'withdrawal_cap_request'  THEN coalesce(withdrawal_cap_request_kobo, 0)
    WHEN 'withdrawal_cap_month'    THEN coalesce(withdrawal_cap_month_kobo, 0)
    WHEN 'loan_min_membership_months' THEN loan_min_membership_months::bigint
  END FROM societies WHERE id = p_society
$$ LANGUAGE sql;

CREATE OR REPLACE FUNCTION rule_value_admissible(p_setting TEXT, p_value BIGINT) RETURNS void
IMMUTABLE AS $$
BEGIN
  IF p_value IS NULL THEN
    PERFORM auth_refuse('rule_change_value', 'a new value is given');
  END IF;
  CASE p_setting
  WHEN 'signature_count', 'withdrawal_quorum', 'write_off_quorum' THEN
    IF p_value < 2 OR p_value > 9 THEN
      PERFORM auth_refuse('rule_change_quorum_at_least_two', 'a signature count is between 2 and 9: with one, a single person would decide alone');
    END IF;
  WHEN 'withdrawal_request_days' THEN
    IF p_value < 1 OR p_value > 366 THEN
      PERFORM auth_refuse('rule_change_days_sane', 'a request stays open at least one day and at most a year');
    END IF;
  WHEN 'account_floor', 'guard_threshold', 'withdrawal_cap_request', 'withdrawal_cap_month' THEN
    IF p_value < 0 THEN
      PERFORM auth_refuse('rule_change_not_negative', 'an amount is never negative');
    END IF;
  WHEN 'loan_rate_bp' THEN
    IF p_value < 0 OR p_value > 10000 THEN
      PERFORM auth_refuse('rule_change_rate_sane', 'a loan''s interest is between 0 and 100% (0 to 10000 basis points)');
    END IF;
  WHEN 'loan_max_term_months' THEN
    IF p_value < 1 OR p_value > 120 THEN
      PERFORM auth_refuse('rule_change_term_sane', 'a loan is repaid over 1 to 120 months');
    END IF;
  WHEN 'loan_guarantors' THEN
    IF p_value < 0 OR p_value > 9 THEN
      PERFORM auth_refuse('rule_change_guarantors_sane', 'a loan needs 0 to 9 guarantors');
    END IF;
  WHEN 'loan_savings_multiple_pct' THEN
    IF p_value < 1 OR p_value > 100000 THEN
      PERFORM auth_refuse('rule_change_multiple_sane', 'a member borrows a positive multiple of their savings, as a percentage (300 is 3 times)');
    END IF;
  WHEN 'loan_min_membership_months' THEN
    IF p_value < 0 OR p_value > 120 THEN
      PERFORM auth_refuse('rule_change_membership_sane', 'a member waits 0 to 120 months before borrowing');
    END IF;
  ELSE
    PERFORM auth_refuse('rule_change_setting_known', format('a society does not set %s itself', coalesce(p_setting, 'nothing')));
  END CASE;
END $$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION rule_change_at_last_signature() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r  approval_requests%ROWTYPE;
  c  rule_changes%ROWTYPE;
  op TEXT;
  lg TEXT;
BEGIN
  SELECT * INTO r FROM approval_requests WHERE id = NEW.request_id;
  IF r.kind::text IS DISTINCT FROM 'rule_change' OR approval_status(r.id) <> 'approved' THEN
    RETURN NULL;
  END IF;
  SELECT * INTO c FROM rule_changes WHERE request_id = r.id;
  IF NOT FOUND THEN
    RETURN NULL;
  END IF;
  op := (SELECT full_name FROM users WHERE id = c.proposed_by) || ', proposed; approved by the society''s signatories';
  lg := 'society request ' || r.reference;
  CASE c.setting
  WHEN 'signature_count'         THEN PERFORM operator_set_signature_count(c.society_id, c.new_value::int, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  WHEN 'withdrawal_quorum'       THEN PERFORM operator_set_withdrawal_quorum(c.society_id, c.new_value::int, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  WHEN 'write_off_quorum'        THEN PERFORM operator_set_write_off_quorum(c.society_id, c.new_value::int, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  WHEN 'withdrawal_request_days' THEN PERFORM operator_set_withdrawal_request_days(c.society_id, c.new_value::int, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  WHEN 'account_floor'           THEN PERFORM operator_set_account_floor(c.society_id, c.new_value, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  WHEN 'guard_threshold'         THEN PERFORM operator_set_guard_threshold(c.society_id, c.new_value, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  WHEN 'withdrawal_cap_request'  THEN PERFORM operator_set_withdrawal_cap_request(c.society_id, c.new_value, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  WHEN 'withdrawal_cap_month'    THEN PERFORM operator_set_withdrawal_cap_month(c.society_id, c.new_value, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  WHEN 'loan_min_membership_months' THEN PERFORM operator_set_loan_min_membership(c.society_id, c.new_value::int, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  WHEN 'loan_rate_bp', 'loan_max_term_months', 'loan_guarantors', 'loan_savings_multiple_pct' THEN
    PERFORM operator_set_loan_product_term(c.product_id, c.setting, c.new_value, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  END CASE;
  RETURN NULL;
END $$ LANGUAGE plpgsql;

DROP FUNCTION operator_set_society_rule(UUID, TEXT, BIGINT, TEXT, TEXT, TEXT, DATE, TEXT);
ALTER TABLE societies DROP COLUMN project_deadline_days;
ALTER TABLE societies DROP COLUMN project_payout_signatures_required;
ALTER TABLE societies DROP COLUMN contribution_reminder_days;
ALTER TABLE societies DROP COLUMN contribution_due_day;

COMMIT;
