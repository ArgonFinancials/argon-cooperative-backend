-- =============================================================================
-- 0070 — A SOCIETY'S LOAN RULES
--
-- The user, 2026-12-11: loans are among the rules a society sets itself. Through
-- 0068's path (an executive proposes, the signatories approve) or by the
-- operator on its resolution:
--   · per loan product: its interest rate, longest term, guarantors needed,
--     and how much a member borrows against savings (a percentage multiple).
--     A loan keeps the terms it was agreed on (0008 copies them): a change
--     applies to loans applied for after it;
--   · for the society: the months a member has belonged before they may
--     apply (loan_min_membership_months, 0 = no wait), checked when a member
--     applies (loan_membership_too_short).
--
-- LEDGER_CONTRACT §10, checked before building: these change only what a new
-- loan may be; no money moves. A product change names a product of the
-- proposing society (rule_change_product); a society rule names none.
--
-- Tests: test/tier1/tier1_0070_test.go (suite 0070).
-- =============================================================================
BEGIN;

ALTER TABLE societies ADD COLUMN loan_min_membership_months SMALLINT NOT NULL DEFAULT 0
  CONSTRAINT loan_min_membership_sane CHECK (loan_min_membership_months BETWEEN 0 AND 120);
ALTER TABLE rule_changes ADD COLUMN product_id UUID REFERENCES loan_products(id);

-- ---- the operator's setters ------------------------------------------------------------
CREATE FUNCTION operator_set_loan_min_membership(p_society UUID, p_months INT, p_operator TEXT, p_login TEXT, p_ref TEXT, p_date DATE, p_reason TEXT) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  v_old SMALLINT;
BEGIN
  IF p_operator IS NULL OR btrim(p_operator) = '' THEN PERFORM auth_refuse('operator_names_themselves', 'an operator names themselves: someone with shell access is not attribution'); END IF;
  IF p_login IS NULL OR btrim(p_login) = '' THEN PERFORM auth_refuse('operator_login_recorded', 'the server login that ran this is recorded beside the operator'); END IF;
  IF p_reason IS NULL OR btrim(p_reason) = '' THEN PERFORM auth_refuse('operator_gives_reason', 'a change to a society''s rules says why'); END IF;
  IF p_ref IS NULL OR btrim(p_ref) = '' OR p_date IS NULL THEN PERFORM auth_refuse('society_resolution_required', 'name the society''s resolution (minutes reference and date)'); END IF;
  IF p_date > current_date THEN PERFORM auth_refuse('society_resolution_not_future', 'a resolution is passed before it is carried out; this one is dated in the future'); END IF;
  IF p_months IS NULL OR p_months < 0 OR p_months > 120 THEN PERFORM auth_refuse('loan_min_membership_sane', 'a member waits 0 to 120 months before borrowing'); END IF;
  SELECT loan_min_membership_months INTO v_old FROM societies WHERE id = p_society FOR UPDATE;
  UPDATE societies SET loan_min_membership_months = p_months WHERE id = p_society;
  INSERT INTO society_settings_log (society_id, setting, old_value, new_value, operator_name, server_login, resolution_ref, resolution_date, reason)
    VALUES (p_society, 'loan_min_membership_months', v_old::text, p_months::text, p_operator, p_login, p_ref, p_date, p_reason);
END $$ LANGUAGE plpgsql;

-- One product's term; logged on its society as "<setting>" with "<code>: value".
CREATE FUNCTION operator_set_loan_product_term(p_product UUID, p_setting TEXT, p_value BIGINT, p_operator TEXT, p_login TEXT, p_ref TEXT, p_date DATE, p_reason TEXT) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  p     loan_products%ROWTYPE;
  v_old BIGINT;
BEGIN
  IF p_operator IS NULL OR btrim(p_operator) = '' THEN PERFORM auth_refuse('operator_names_themselves', 'an operator names themselves: someone with shell access is not attribution'); END IF;
  IF p_login IS NULL OR btrim(p_login) = '' THEN PERFORM auth_refuse('operator_login_recorded', 'the server login that ran this is recorded beside the operator'); END IF;
  IF p_reason IS NULL OR btrim(p_reason) = '' THEN PERFORM auth_refuse('operator_gives_reason', 'a change to a society''s rules says why'); END IF;
  IF p_ref IS NULL OR btrim(p_ref) = '' OR p_date IS NULL THEN PERFORM auth_refuse('society_resolution_required', 'name the society''s resolution (minutes reference and date)'); END IF;
  IF p_date > current_date THEN PERFORM auth_refuse('society_resolution_not_future', 'a resolution is passed before it is carried out; this one is dated in the future'); END IF;
  SELECT * INTO p FROM loan_products WHERE id = p_product FOR UPDATE;
  IF NOT FOUND THEN PERFORM auth_refuse('loan_product_known', 'no such loan product'); END IF;
  PERFORM rule_value_admissible(p_setting, p_value);
  CASE p_setting
  WHEN 'loan_rate_bp'              THEN v_old := p.interest_rate_bp;     UPDATE loan_products SET interest_rate_bp = p_value WHERE id = p_product;
  WHEN 'loan_max_term_months'      THEN v_old := p.max_term_months;      UPDATE loan_products SET max_term_months = p_value WHERE id = p_product;
  WHEN 'loan_guarantors'           THEN v_old := p.guarantors_required;  UPDATE loan_products SET guarantors_required = p_value WHERE id = p_product;
  WHEN 'loan_savings_multiple_pct' THEN v_old := p.savings_multiple_pct; UPDATE loan_products SET savings_multiple_pct = p_value WHERE id = p_product;
  ELSE PERFORM auth_refuse('loan_product_setting_known', format('a loan product has no setting %s', p_setting));
  END CASE;
  INSERT INTO society_settings_log (society_id, setting, old_value, new_value, operator_name, server_login, resolution_ref, resolution_date, reason)
    VALUES (p.society_id, p_setting, p.code || ': ' || v_old, p.code || ': ' || p_value, p_operator, p_login, p_ref, p_date, p_reason);
END $$ LANGUAGE plpgsql;

-- ---- a member who joined too recently does not apply --------------------------------------
CREATE FUNCTION loan_membership_long_enough() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  n      SMALLINT;
  joined DATE;
BEGIN
  IF NEW.act_id IS NULL THEN
    RETURN NEW;   -- not an application (an import, a restructure)
  END IF;
  SELECT loan_min_membership_months INTO n FROM societies WHERE id = NEW.society_id;
  SELECT joined_on INTO joined FROM members WHERE id = NEW.member_id;
  IF n > 0 AND joined > (lagos_today() - make_interval(months => n))::date THEN
    PERFORM auth_refuse('loan_membership_too_short', format('this society lends to members of at least %s months; you joined on %s. You may apply from %s', n, joined, (joined + make_interval(months => n))::date));
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER loans_membership BEFORE INSERT ON loans FOR EACH ROW EXECUTE FUNCTION loan_membership_long_enough();

-- ---- 0068's path, with the loan rules ---------------------------------------------------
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

-- A rule's value today: a product's term, or the society's own.
CREATE FUNCTION society_rule_value(p_society UUID, p_product UUID, p_setting TEXT) RETURNS BIGINT
STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT CASE
    WHEN p_setting IN ('loan_rate_bp', 'loan_max_term_months', 'loan_guarantors', 'loan_savings_multiple_pct') THEN
      (SELECT CASE p_setting WHEN 'loan_rate_bp' THEN interest_rate_bp::bigint WHEN 'loan_max_term_months' THEN max_term_months::bigint
                             WHEN 'loan_guarantors' THEN guarantors_required::bigint ELSE savings_multiple_pct::bigint END
         FROM loan_products WHERE id = p_product AND society_id = p_society)
    ELSE society_setting_value(p_society, p_setting) END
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

CREATE FUNCTION rule_change_propose(p_society UUID, p_act UUID, p_setting TEXT, p_value BIGINT,
    p_ref TEXT, p_date DATE, p_reason TEXT, p_product UUID) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r     UUID;
  old   BIGINT;
  pcode TEXT;
BEGIN
  PERFORM 1 FROM societies WHERE id = p_society FOR UPDATE;   -- one proposal at a time per society
  IF NOT FOUND THEN
    PERFORM auth_refuse('society_known', 'no such society');
  END IF;
  PERFORM rule_value_admissible(p_setting, p_value);
  IF p_setting IN ('loan_rate_bp', 'loan_max_term_months', 'loan_guarantors', 'loan_savings_multiple_pct') THEN
    SELECT code INTO pcode FROM loan_products WHERE id = p_product AND society_id = p_society;
    IF pcode IS NULL THEN
      PERFORM auth_refuse('rule_change_product', 'a loan term is changed on one of this society''s loan products: name it');
    END IF;
  ELSIF p_product IS NOT NULL THEN
    PERFORM auth_refuse('rule_change_product', format('%s is the society''s, not a loan product''s', p_setting));
  END IF;
  IF p_ref IS NULL OR btrim(p_ref) = '' OR p_date IS NULL THEN
    PERFORM auth_refuse('rule_change_resolution', 'name the meeting''s resolution: its reference and date');
  END IF;
  IF p_date > current_date THEN   -- the setters' own clock
    PERFORM auth_refuse('rule_change_resolution_not_future', 'a resolution is passed before it is carried out; this one is dated in the future');
  END IF;
  IF p_reason IS NULL OR btrim(p_reason) = '' THEN
    PERFORM auth_refuse('rule_change_reason', 'a change to the society''s rules says why');
  END IF;
  old := society_rule_value(p_society, p_product, p_setting);
  IF old IS NOT DISTINCT FROM p_value THEN
    PERFORM auth_refuse('rule_change_no_change', format('%s is already %s', p_setting, p_value));
  END IF;
  IF EXISTS (SELECT 1 FROM rule_changes c WHERE c.society_id = p_society AND c.setting = p_setting
                AND c.product_id IS NOT DISTINCT FROM p_product AND approval_status(c.request_id) = 'awaiting') THEN
    PERFORM auth_refuse('rule_change_one_at_a_time', 'a change to this rule is already waiting for signatures: let it be decided, or rejected, first');
  END IF;
  INSERT INTO approval_requests (society_id, reference, member_id, kind, amount_kobo, required, expires_at, act_id, raised_by_user_id, reason)
    VALUES (p_society, 'RULE-' || (SELECT count(*) + 1 FROM rule_changes WHERE society_id = p_society), NULL, 'rule_change', 1, 2,
            now() + interval '14 days', p_act, (SELECT actor_user_id FROM credential_acts WHERE id = p_act),
            format('Change %s%s from %s to %s', p_setting, coalesce(' on ' || pcode, ''), coalesce(old::text, 'not set'), p_value))
    RETURNING id INTO r;
  INSERT INTO rule_changes (request_id, society_id, setting, old_value, new_value, resolution_ref, resolution_date, reason, act_id, proposed_by, product_id)
    VALUES (r, p_society, p_setting, old, p_value, btrim(p_ref), p_date, btrim(p_reason), p_act,
            (SELECT actor_user_id FROM credential_acts WHERE id = p_act), p_product);
  RETURN r;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION rule_change_propose(UUID, UUID, TEXT, BIGINT, TEXT, DATE, TEXT, UUID) FROM PUBLIC;

-- The society-wide form, as 0068 gave it.
CREATE OR REPLACE FUNCTION rule_change_propose(p_society UUID, p_act UUID, p_setting TEXT, p_value BIGINT,
    p_ref TEXT, p_date DATE, p_reason TEXT) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT rule_change_propose(p_society, p_act, p_setting, p_value, p_ref, p_date, p_reason, NULL::uuid)
$$ LANGUAGE sql;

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

CREATE OR REPLACE VIEW rule_change_state AS
  SELECT c.id, c.request_id, c.society_id, c.setting, c.old_value, c.new_value, c.resolution_ref, c.resolution_date,
         c.reason, c.proposed_by, u.full_name AS proposed_by_name, c.proposed_at, r.reference, r.required, r.expires_at,
         approval_status(c.request_id)::text AS state,
         (SELECT count(DISTINCT sa.user_id) FROM signatory_approvals sa WHERE sa.request_id = c.request_id)::int AS signatures,
         c.product_id, p.name AS product_name
    FROM rule_changes c JOIN approval_requests r ON r.id = c.request_id JOIN users u ON u.id = c.proposed_by
    LEFT JOIN loan_products p ON p.id = c.product_id;

COMMIT;
