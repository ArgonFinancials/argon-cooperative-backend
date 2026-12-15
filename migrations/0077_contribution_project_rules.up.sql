-- =============================================================================
-- 0077 — A SOCIETY'S CONTRIBUTION AND PROJECT RULES (2026-12-15)
--
-- The user, 2026-12-11: contributions (monthly target, due day, reminder
-- timing) and projects (payout signers, default deadline) are among the rules
-- a society sets itself, through 0068's path (an executive proposes, the
-- signatories approve) or by the operator on its resolution:
--   · monthly_target: the amount each member is to pay in a month (0064's
--     setter; a signatory may still change it alone on their own act, 0064);
--   · contribution_due_day: the day of the month it is due, 1 to 28 (0: none);
--   · contribution_reminder_days: how many days before the due day the
--     society reminds, by itself, every active member still short of the
--     month's target (0: no automatic reminder; a day before the 1st is the
--     1st). The wallet worker's tick runs contribution_remind_due: once a day
--     per society, a run recorded, each reminder in the member's notifications
--     as an executive's is (0064, 0058's bell). No SMS: reminders are not money
--     (the user, 2026-12-06);
--   · project_payout_quorum: signatures a project's payout needs, 2 to 9
--     (0: as many as a withdrawal, as before), fixed when the payout is asked;
--   · project_deadline_days: the deadline a new project is given by default,
--     days ahead, 1 to 366 (0: none). The frontend proposes it; 0066 still
--     holds every deadline to after today and within a year.
--
-- LEDGER_CONTRACT §10, checked before building: these change what is asked and
-- when members are reminded; no money moves. An automatic reminder names no
-- person: it is the society's own rule, carried out by the run of the day; the
-- app cannot write one (it has no grant on the runs).
--
-- Tests: test/tier1/tier1_0077_test.go (suite 0077).
-- =============================================================================
BEGIN;

ALTER TABLE societies ADD COLUMN contribution_due_day SMALLINT
  CONSTRAINT contribution_due_day_sane CHECK (contribution_due_day BETWEEN 1 AND 28);
ALTER TABLE societies ADD COLUMN contribution_reminder_days SMALLINT
  CONSTRAINT contribution_reminder_days_sane CHECK (contribution_reminder_days BETWEEN 1 AND 27);
ALTER TABLE societies ADD COLUMN project_payout_signatures_required SMALLINT
  CONSTRAINT project_payout_quorum_at_least_two CHECK (project_payout_signatures_required BETWEEN 2 AND 9);
ALTER TABLE societies ADD COLUMN project_deadline_days SMALLINT
  CONSTRAINT project_deadline_days_sane CHECK (project_deadline_days BETWEEN 1 AND 366);

-- ---- the operator's setter: 0 clears ------------------------------------------------
CREATE FUNCTION operator_set_society_rule(p_society UUID, p_setting TEXT, p_value BIGINT, p_operator TEXT, p_login TEXT,
    p_ref TEXT, p_date DATE, p_reason TEXT) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  v_old BIGINT;
  v_new SMALLINT;
BEGIN
  IF p_operator IS NULL OR btrim(p_operator) = '' THEN PERFORM auth_refuse('operator_names_themselves', 'an operator names themselves: someone with shell access is not attribution'); END IF;
  IF p_login IS NULL OR btrim(p_login) = '' THEN PERFORM auth_refuse('operator_login_recorded', 'the server login that ran this is recorded beside the operator'); END IF;
  IF p_reason IS NULL OR btrim(p_reason) = '' THEN PERFORM auth_refuse('operator_gives_reason', 'a change to a society''s rules says why'); END IF;
  IF p_ref IS NULL OR btrim(p_ref) = '' OR p_date IS NULL THEN PERFORM auth_refuse('society_resolution_required', 'name the society''s resolution (minutes reference and date)'); END IF;
  IF p_date > current_date THEN PERFORM auth_refuse('society_resolution_not_future', 'a resolution is passed before it is carried out; this one is dated in the future'); END IF;
  IF p_setting NOT IN ('contribution_due_day', 'contribution_reminder_days', 'project_payout_quorum', 'project_deadline_days') THEN
    PERFORM auth_refuse('rule_change_setting_known', format('not a contribution or project rule: %s', coalesce(p_setting, 'nothing')));
  END IF;
  PERFORM rule_value_admissible(p_setting, p_value);
  v_old := society_setting_value(p_society, p_setting);
  v_new := nullif(p_value, 0);
  CASE p_setting
  WHEN 'contribution_due_day'       THEN UPDATE societies SET contribution_due_day = v_new WHERE id = p_society;
  WHEN 'contribution_reminder_days' THEN UPDATE societies SET contribution_reminder_days = v_new WHERE id = p_society;
  WHEN 'project_payout_quorum'      THEN UPDATE societies SET project_payout_signatures_required = v_new WHERE id = p_society;
  WHEN 'project_deadline_days'      THEN UPDATE societies SET project_deadline_days = v_new WHERE id = p_society;
  END CASE;
  INSERT INTO society_settings_log (society_id, setting, old_value, new_value, operator_name, server_login, resolution_ref, resolution_date, reason)
    VALUES (p_society, p_setting, v_old::text, p_value::text, p_operator, p_login, p_ref, p_date, p_reason);
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION operator_set_society_rule(UUID, TEXT, BIGINT, TEXT, TEXT, TEXT, DATE, TEXT) FROM PUBLIC;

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
    WHEN 'monthly_target'             THEN monthly_target_kobo
    WHEN 'contribution_due_day'       THEN coalesce(contribution_due_day, 0)::bigint
    WHEN 'contribution_reminder_days' THEN coalesce(contribution_reminder_days, 0)::bigint
    WHEN 'project_payout_quorum'      THEN coalesce(project_payout_signatures_required, 0)::bigint
    WHEN 'project_deadline_days'      THEN coalesce(project_deadline_days, 0)::bigint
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
  WHEN 'monthly_target' THEN
    IF p_value <= 0 THEN
      PERFORM auth_refuse('rule_change_target_positive', 'a monthly target is an amount above nothing');
    END IF;
  WHEN 'contribution_due_day' THEN
    IF p_value < 0 OR p_value > 28 THEN
      PERFORM auth_refuse('rule_change_due_day_sane', 'contributions are due on a day from the 1st to the 28th of the month (0: no due day)');
    END IF;
  WHEN 'contribution_reminder_days' THEN
    IF p_value < 0 OR p_value > 27 THEN
      PERFORM auth_refuse('rule_change_reminder_days_sane', 'members are reminded 1 to 27 days before the due day (0: no automatic reminder)');
    END IF;
  WHEN 'project_payout_quorum' THEN
    IF p_value <> 0 AND (p_value < 2 OR p_value > 9) THEN
      PERFORM auth_refuse('rule_change_quorum_at_least_two', 'a signature count is between 2 and 9: with one, a single person would decide alone (0: as many as a withdrawal)');
    END IF;
  WHEN 'project_deadline_days' THEN
    IF p_value < 0 OR p_value > 366 THEN
      PERFORM auth_refuse('rule_change_deadline_days_sane', 'a project''s deadline is set 1 to 366 days ahead by default (0: none)');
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
  WHEN 'monthly_target' THEN PERFORM operator_set_monthly_target(c.society_id, c.new_value, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  WHEN 'contribution_due_day', 'contribution_reminder_days', 'project_payout_quorum', 'project_deadline_days' THEN
    PERFORM operator_set_society_rule(c.society_id, c.setting, c.new_value, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  WHEN 'loan_rate_bp', 'loan_max_term_months', 'loan_guarantors', 'loan_savings_multiple_pct' THEN
    PERFORM operator_set_loan_product_term(c.product_id, c.setting, c.new_value, op, lg, c.resolution_ref, c.resolution_date, c.reason);
  END CASE;
  RETURN NULL;
END $$ LANGUAGE plpgsql;

-- ---- project payouts: the society's own signature count -----------------------------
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
  -- 0077: the society's own count for project payouts, else its withdrawal count.
  SELECT coalesce(project_payout_signatures_required, withdrawal_signatures_required) INTO q FROM societies WHERE id = pr.society_id;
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

-- ---- the society's automatic reminder ----------------------------------------------
CREATE TABLE contribution_reminder_runs (
  society_id UUID NOT NULL REFERENCES societies(id),
  on_day     DATE NOT NULL,
  reminded   INT NOT NULL DEFAULT 0,
  run_xid    xid8 NOT NULL DEFAULT pg_current_xact_id(),
  at         TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (society_id, on_day)
);
CREATE TRIGGER contribution_reminder_runs_immutable BEFORE DELETE ON contribution_reminder_runs
  FOR EACH ROW EXECUTE FUNCTION monthly_target_immutable();

ALTER TABLE contribution_reminders ALTER COLUMN act_id DROP NOT NULL;

CREATE OR REPLACE FUNCTION contribution_reminder_admissible() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a      credential_acts%ROWTYPE;
  target BIGINT;
  paid   BIGINT;
BEGIN
  -- 0077: the society's own automatic reminder, sent by the run of the day,
  -- in its transaction; never an executive's reminder without its act.
  IF NEW.act_id IS NULL THEN
    IF NOT EXISTS (SELECT 1 FROM contribution_reminder_runs WHERE society_id = NEW.society_id
                      AND on_day = lagos_today() AND run_xid = pg_current_xact_id()) THEN
      PERFORM auth_refuse('contribution_reminder_act', 'a reminder is an executive''s, on a contribution_reminder act, or the society''s automatic one on its day');
    END IF;
  ELSE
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

-- The day a society reminds this month: its due day less its reminder days,
-- never before the 1st. NULL when it has no due day or no reminder days.
CREATE FUNCTION contribution_reminder_day(p_society UUID, p_day DATE) RETURNS DATE
STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT CASE WHEN contribution_due_day IS NULL OR contribution_reminder_days IS NULL THEN NULL
    ELSE date_trunc('month', p_day)::date + greatest(contribution_due_day - contribution_reminder_days, 1) - 1 END
    FROM societies WHERE id = p_society
$$ LANGUAGE sql;
REVOKE ALL ON FUNCTION contribution_reminder_day(UUID, DATE) FROM PUBLIC;

-- The worker's tick: every society (or one) whose reminder day is today, with a
-- monthly target, reminds each active member short of it, once a day.
CREATE FUNCTION contribution_remind_due(p_society UUID) RETURNS INT
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  s RECORD;
  n INT;
  total INT := 0;
  today DATE := lagos_today();
BEGIN
  FOR s IN SELECT id, monthly_target_kobo FROM societies
            WHERE (p_society IS NULL OR id = p_society) AND monthly_target_kobo IS NOT NULL
              AND contribution_reminder_day(id, today) = today
              AND NOT EXISTS (SELECT 1 FROM contribution_reminder_runs r WHERE r.society_id = societies.id AND r.on_day = today)
            ORDER BY id LOOP
    INSERT INTO contribution_reminder_runs (society_id, on_day) VALUES (s.id, today);
    INSERT INTO contribution_reminders (act_id, society_id, member_id, month, on_day, target_kobo, shortfall_kobo)
      SELECT NULL, s.id, m.id, date_trunc('month', today)::date, today, 0, 0 FROM members m
       WHERE m.society_id = s.id AND m.status = 'active'
         AND member_month_paid(m.id, date_trunc('month', today)::date) < s.monthly_target_kobo
         AND NOT EXISTS (SELECT 1 FROM contribution_reminders r WHERE r.member_id = m.id AND r.on_day = today);
    GET DIAGNOSTICS n = ROW_COUNT;
    UPDATE contribution_reminder_runs SET reminded = n WHERE society_id = s.id AND on_day = today;
    total := total + n;
  END LOOP;
  RETURN total;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION contribution_remind_due(UUID) FROM PUBLIC;

COMMIT;
