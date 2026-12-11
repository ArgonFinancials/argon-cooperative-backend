-- =============================================================================
-- 0069 — A SOCIETY'S WITHDRAWAL LIMITS: PER REQUEST AND PER MONTH
--
-- The user, 2026-12-11: a society sets its own rules, withdrawals among them
-- (a limit per request or per month). Each is the society's to set through
-- 0068's path (an executive proposes, the signatories approve) or by the
-- operator/staff on its resolution. None (NULL) until set: no limit.
--
-- LEDGER_CONTRACT §10, checked before building:
--   · A REQUEST above the per-request limit is refused when raised
--     (withdrawal_over_request_limit);
--   · A MEMBER's requests raised this month (Lagos), waiting or approved, plus
--     this one, never pass the monthly limit (withdrawal_over_month_limit); a
--     rejected or expired request does not count;
--   · A LIMIT is 0 (none) or more; set with a resolution, logged.
--
-- Tests: test/tier1/tier1_0069_test.go (suite 0069).
-- =============================================================================
BEGIN;

ALTER TABLE societies ADD COLUMN withdrawal_cap_request_kobo BIGINT CONSTRAINT withdrawal_cap_request_positive CHECK (withdrawal_cap_request_kobo > 0);
ALTER TABLE societies ADD COLUMN withdrawal_cap_month_kobo BIGINT CONSTRAINT withdrawal_cap_month_positive CHECK (withdrawal_cap_month_kobo > 0);

CREATE FUNCTION operator_set_withdrawal_cap_request(p_society UUID, p_kobo BIGINT, p_operator TEXT, p_login TEXT, p_ref TEXT, p_date DATE, p_reason TEXT) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  v_old BIGINT;
BEGIN
  IF p_operator IS NULL OR btrim(p_operator) = '' THEN PERFORM auth_refuse('operator_names_themselves', 'an operator names themselves: someone with shell access is not attribution'); END IF;
  IF p_login IS NULL OR btrim(p_login) = '' THEN PERFORM auth_refuse('operator_login_recorded', 'the server login that ran this is recorded beside the operator'); END IF;
  IF p_reason IS NULL OR btrim(p_reason) = '' THEN PERFORM auth_refuse('operator_gives_reason', 'a change to a society''s rules says why'); END IF;
  IF p_ref IS NULL OR btrim(p_ref) = '' OR p_date IS NULL THEN PERFORM auth_refuse('society_resolution_required', 'name the society''s resolution (minutes reference and date)'); END IF;
  IF p_date > current_date THEN PERFORM auth_refuse('society_resolution_not_future', 'a resolution is passed before it is carried out; this one is dated in the future'); END IF;
  IF p_kobo IS NULL OR p_kobo < 0 THEN PERFORM auth_refuse('withdrawal_cap_not_negative', 'a limit is 0 (none) or more'); END IF;
  SELECT withdrawal_cap_request_kobo INTO v_old FROM societies WHERE id = p_society FOR UPDATE;
  UPDATE societies SET withdrawal_cap_request_kobo = nullif(p_kobo, 0) WHERE id = p_society;
  INSERT INTO society_settings_log (society_id, setting, old_value, new_value, operator_name, server_login, resolution_ref, resolution_date, reason)
    VALUES (p_society, 'withdrawal_cap_request', v_old::text, CASE WHEN p_kobo = 0 THEN 'none' ELSE p_kobo::text END, p_operator, p_login, p_ref, p_date, p_reason);
END $$ LANGUAGE plpgsql;

CREATE FUNCTION operator_set_withdrawal_cap_month(p_society UUID, p_kobo BIGINT, p_operator TEXT, p_login TEXT, p_ref TEXT, p_date DATE, p_reason TEXT) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  v_old BIGINT;
BEGIN
  IF p_operator IS NULL OR btrim(p_operator) = '' THEN PERFORM auth_refuse('operator_names_themselves', 'an operator names themselves: someone with shell access is not attribution'); END IF;
  IF p_login IS NULL OR btrim(p_login) = '' THEN PERFORM auth_refuse('operator_login_recorded', 'the server login that ran this is recorded beside the operator'); END IF;
  IF p_reason IS NULL OR btrim(p_reason) = '' THEN PERFORM auth_refuse('operator_gives_reason', 'a change to a society''s rules says why'); END IF;
  IF p_ref IS NULL OR btrim(p_ref) = '' OR p_date IS NULL THEN PERFORM auth_refuse('society_resolution_required', 'name the society''s resolution (minutes reference and date)'); END IF;
  IF p_date > current_date THEN PERFORM auth_refuse('society_resolution_not_future', 'a resolution is passed before it is carried out; this one is dated in the future'); END IF;
  IF p_kobo IS NULL OR p_kobo < 0 THEN PERFORM auth_refuse('withdrawal_cap_not_negative', 'a limit is 0 (none) or more'); END IF;
  SELECT withdrawal_cap_month_kobo INTO v_old FROM societies WHERE id = p_society FOR UPDATE;
  UPDATE societies SET withdrawal_cap_month_kobo = nullif(p_kobo, 0) WHERE id = p_society;
  INSERT INTO society_settings_log (society_id, setting, old_value, new_value, operator_name, server_login, resolution_ref, resolution_date, reason)
    VALUES (p_society, 'withdrawal_cap_month', v_old::text, CASE WHEN p_kobo = 0 THEN 'none' ELSE p_kobo::text END, p_operator, p_login, p_ref, p_date, p_reason);
END $$ LANGUAGE plpgsql;

CREATE FUNCTION withdrawal_request_within_caps() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  s       societies%ROWTYPE;
  v_month BIGINT;
BEGIN
  IF NEW.kind <> 'withdrawal_out' OR NEW.member_id IS NULL THEN
    RETURN NEW;
  END IF;
  SELECT * INTO s FROM societies WHERE id = NEW.society_id;
  IF s.withdrawal_cap_request_kobo IS NOT NULL AND NEW.amount_kobo > s.withdrawal_cap_request_kobo THEN
    PERFORM auth_refuse('withdrawal_over_request_limit', format('this society allows at most %s kobo in one withdrawal request; this one asks %s. Ask for less, or in more than one request', s.withdrawal_cap_request_kobo, NEW.amount_kobo));
  END IF;
  IF s.withdrawal_cap_month_kobo IS NOT NULL THEN
    SELECT coalesce(sum(r.amount_kobo), 0) INTO v_month FROM approval_requests r
     WHERE r.member_id = NEW.member_id AND r.kind = 'withdrawal_out'
       AND (r.raised_at AT TIME ZONE 'Africa/Lagos')::date >= date_trunc('month', lagos_today())::date
       AND approval_status(r.id) IN ('awaiting', 'approved');
    IF v_month + NEW.amount_kobo > s.withdrawal_cap_month_kobo THEN
      PERFORM auth_refuse('withdrawal_over_month_limit', format('this society allows at most %s kobo a month in withdrawals; %s is already asked for or approved this month, and this request asks %s', s.withdrawal_cap_month_kobo, v_month, NEW.amount_kobo));
    END IF;
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER approval_requests_withdrawal_r7_caps BEFORE INSERT ON approval_requests FOR EACH ROW EXECUTE FUNCTION withdrawal_request_within_caps();

-- 0068's path, with the two limits.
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
  END CASE;
  RETURN NULL;
END $$ LANGUAGE plpgsql;

COMMIT;
