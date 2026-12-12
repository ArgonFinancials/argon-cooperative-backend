BEGIN;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM rule_changes WHERE product_id IS NOT NULL
               OR setting IN ('loan_rate_bp', 'loan_max_term_months', 'loan_guarantors', 'loan_savings_multiple_pct', 'loan_min_membership_months')) THEN
    RAISE EXCEPTION 'refusing to roll back 0070: loan rules were changed by a society';
  END IF;
END $$;
-- 0069's path, as it was.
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

-- 0068's society-wide propose, as it was.
CREATE OR REPLACE FUNCTION rule_change_propose(p_society UUID, p_act UUID, p_setting TEXT, p_value BIGINT,
    p_ref TEXT, p_date DATE, p_reason TEXT) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r   UUID;
  old BIGINT;
BEGIN
  PERFORM 1 FROM societies WHERE id = p_society FOR UPDATE;   -- one proposal at a time per society
  IF NOT FOUND THEN
    PERFORM auth_refuse('society_known', 'no such society');
  END IF;
  PERFORM rule_value_admissible(p_setting, p_value);
  IF p_ref IS NULL OR btrim(p_ref) = '' OR p_date IS NULL THEN
    PERFORM auth_refuse('rule_change_resolution', 'name the meeting''s resolution: its reference and date');
  END IF;
  IF p_date > current_date THEN   -- the setters' own clock
    PERFORM auth_refuse('rule_change_resolution_not_future', 'a resolution is passed before it is carried out; this one is dated in the future');
  END IF;
  IF p_reason IS NULL OR btrim(p_reason) = '' THEN
    PERFORM auth_refuse('rule_change_reason', 'a change to the society''s rules says why');
  END IF;
  old := society_setting_value(p_society, p_setting);
  IF old IS NOT DISTINCT FROM p_value THEN
    PERFORM auth_refuse('rule_change_no_change', format('%s is already %s', p_setting, p_value));
  END IF;
  IF EXISTS (SELECT 1 FROM rule_changes c WHERE c.society_id = p_society AND c.setting = p_setting
                AND approval_status(c.request_id) = 'awaiting') THEN
    PERFORM auth_refuse('rule_change_one_at_a_time', 'a change to this rule is already waiting for signatures: let it be decided, or rejected, first');
  END IF;
  INSERT INTO approval_requests (society_id, reference, member_id, kind, amount_kobo, required, expires_at, act_id, raised_by_user_id, reason)
    VALUES (p_society, 'RULE-' || (SELECT count(*) + 1 FROM rule_changes WHERE society_id = p_society), NULL, 'rule_change', 1, 2,
            now() + interval '14 days', p_act, (SELECT actor_user_id FROM credential_acts WHERE id = p_act),
            format('Change %s from %s to %s', p_setting, coalesce(old::text, 'not set'), p_value))
    RETURNING id INTO r;
  INSERT INTO rule_changes (request_id, society_id, setting, old_value, new_value, resolution_ref, resolution_date, reason, act_id, proposed_by)
    VALUES (r, p_society, p_setting, old, p_value, btrim(p_ref), p_date, btrim(p_reason), p_act,
            (SELECT actor_user_id FROM credential_acts WHERE id = p_act));
  RETURN r;
END $$ LANGUAGE plpgsql;

DROP VIEW rule_change_state;
CREATE VIEW rule_change_state AS
  SELECT c.id, c.request_id, c.society_id, c.setting, c.old_value, c.new_value, c.resolution_ref, c.resolution_date,
         c.reason, c.proposed_by, u.full_name AS proposed_by_name, c.proposed_at, r.reference, r.required, r.expires_at,
         approval_status(c.request_id)::text AS state,
         (SELECT count(DISTINCT sa.user_id) FROM signatory_approvals sa WHERE sa.request_id = c.request_id)::int AS signatures
    FROM rule_changes c JOIN approval_requests r ON r.id = c.request_id JOIN users u ON u.id = c.proposed_by;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'argon_app') THEN
    GRANT SELECT ON rule_change_state TO argon_app;
  END IF;
END $$;

DROP FUNCTION rule_change_propose(UUID, UUID, TEXT, BIGINT, TEXT, DATE, TEXT, UUID);
DROP FUNCTION society_rule_value(UUID, UUID, TEXT);
DROP TRIGGER loans_membership ON loans;
DROP FUNCTION loan_membership_long_enough();
DROP FUNCTION operator_set_loan_product_term(UUID, TEXT, BIGINT, TEXT, TEXT, TEXT, DATE, TEXT);
DROP FUNCTION operator_set_loan_min_membership(UUID, INT, TEXT, TEXT, TEXT, DATE, TEXT);
ALTER TABLE rule_changes DROP COLUMN product_id;
ALTER TABLE societies DROP COLUMN loan_min_membership_months;
COMMIT;
