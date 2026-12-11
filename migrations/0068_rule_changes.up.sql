-- =============================================================================
-- 0068 — A SOCIETY CHANGES ITS OWN RULES: AN EXECUTIVE PROPOSES, THE
-- SIGNATORIES APPROVE
--
-- Decided by the user, 2026-12-11: a society sets its own rules ("no strict
-- rules works for all society"). Any executive (a current post) proposes a new
-- value with the meeting's resolution (reference and date) and a reason; it
-- takes effect when the society's signatories approve it, as a withdrawal is
-- approved. Every signature count stays at least two (the user's choice, the
-- same day): the operator's setters keep that rule, and a change is carried
-- out through them, so every bound they hold, holds here.
--
-- This piece: the rules the society already has (signatures for its
-- decisions, for withdrawals, for write-offs; the days a withdrawal request
-- stays open; the minimum balance; the guard threshold). Later pieces add the
-- new options (withdrawal caps, loans, contributions, projects) to the same
-- path.
--
-- LEDGER_CONTRACT §10, checked before building:
--   · THE PROPOSAL is a current officer's, on their own rule_change_proposal
--     act, in its transaction; it names a resolution dated no later than today
--     and says why; its value is within the setter's bounds and differs from
--     today's; one open proposal per setting at a time;
--   · THE REQUEST is an approval request of kind rule_change: the society's
--     signature count, fixed when raised; open 14 days; refused at the start
--     if too few signatories could ever sign it (the raiser never signs);
--   · THE LAST SIGNATURE carries it out, through the operator's setter, the
--     proposer named and the request as the login; the society's settings
--     log records it with the resolution.
--
-- Tests: test/tier1/tier1_0068_test.go (suite 0068).
-- =============================================================================
BEGIN;

-- IF NOT EXISTS: a down cannot drop an enum value (finding 21).
ALTER TYPE movement_kind ADD VALUE IF NOT EXISTS 'rule_change';

ALTER TABLE credential_acts DROP CONSTRAINT credential_acts_kind_check;
ALTER TABLE credential_acts ADD CONSTRAINT credential_acts_kind_check CHECK (kind IN ('pin_change', 'member_reset',
  'phone_change', 'lock_release', 'signatory_reset_request', 'signatory_phone_request', 'signatory_approval',
  'ledger_batch', 'guarantee', 'guarantee_withdrawal', 'approval_signature', 'approval_rejection',
  'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request', 'enrolment_issue',
  'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account', 'bank_name_confirmation',
  'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal', 'monthly_target', 'contribution_reminder', 'next_of_kin',
  'project_open', 'project_commitment', 'project_payee', 'project_payout_request', 'rule_change_proposal'));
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
  'project_open', 'project_commitment', 'project_payee', 'project_payout_request', 'rule_change_proposal'));

-- ---- what a setting is today, and whether a value is one it may take ---------------
CREATE FUNCTION society_setting_value(p_society UUID, p_setting TEXT) RETURNS BIGINT
STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT CASE p_setting
    WHEN 'signature_count'         THEN signatures_required::bigint
    WHEN 'withdrawal_quorum'       THEN withdrawal_signatures_required::bigint
    WHEN 'write_off_quorum'        THEN write_off_signatures_required::bigint
    WHEN 'withdrawal_request_days' THEN withdrawal_request_days::bigint
    WHEN 'account_floor'           THEN account_floor_kobo
    WHEN 'guard_threshold'         THEN guard_threshold_kobo
  END FROM societies WHERE id = p_society
$$ LANGUAGE sql;

-- The setters' bounds, said at the proposal so nobody signs a change that
-- cannot be carried out. The setters check again when it is.
CREATE FUNCTION rule_value_admissible(p_setting TEXT, p_value BIGINT) RETURNS void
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
  WHEN 'account_floor', 'guard_threshold' THEN
    IF p_value < 0 THEN
      PERFORM auth_refuse('rule_change_not_negative', 'an amount is never negative');
    END IF;
  ELSE
    PERFORM auth_refuse('rule_change_setting_known', format('a society does not set %s itself', coalesce(p_setting, 'nothing')));
  END CASE;
END $$ LANGUAGE plpgsql;

-- ---- the proposal ------------------------------------------------------------------
CREATE TABLE rule_changes (
  id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  request_id      UUID NOT NULL UNIQUE REFERENCES approval_requests(id),
  society_id      UUID NOT NULL REFERENCES societies(id),
  setting         TEXT NOT NULL,
  old_value       BIGINT,
  new_value       BIGINT NOT NULL,
  resolution_ref  TEXT NOT NULL,
  resolution_date DATE NOT NULL,
  reason          TEXT NOT NULL,
  act_id          UUID NOT NULL UNIQUE REFERENCES credential_acts(id),
  proposed_by     UUID NOT NULL REFERENCES users(id),
  proposed_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX rule_changes_society ON rule_changes (society_id, proposed_at DESC);

CREATE FUNCTION rule_change_immutable() RETURNS TRIGGER AS $$
BEGIN
  RAISE EXCEPTION 'a rule change, as proposed, is never altered or removed'
    USING ERRCODE = 'check_violation', CONSTRAINT = 'rule_change_immutable';
END $$ LANGUAGE plpgsql;
CREATE TRIGGER rule_changes_immutable BEFORE UPDATE OR DELETE ON rule_changes FOR EACH ROW EXECUTE FUNCTION rule_change_immutable();

-- A rule_change request is raised only by rule_change_propose: its act, its
-- officer, its quorum, its window, its reachability.
CREATE FUNCTION rule_change_request_admissible() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a credential_acts%ROWTYPE;
  q SMALLINT;
  v_eligible INT;
BEGIN
  IF NEW.kind::text IS DISTINCT FROM 'rule_change' THEN
    RETURN NEW;
  END IF;
  SELECT * INTO a FROM credential_acts WHERE id = NEW.act_id;
  IF a.kind IS DISTINCT FROM 'rule_change_proposal' THEN
    PERFORM auth_refuse('rule_change_act', format('a rule change is proposed on a rule_change_proposal act, not %s', coalesce(a.kind, 'none')));
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('rule_change_same_transaction', 'the act and the proposal are one event: the act is written in its transaction');
  END IF;
  IF NOT person_holds_post(a.actor_user_id, NEW.society_id) THEN
    PERFORM auth_refuse('rule_change_by_officer', 'only a current executive of the society proposes a change to its rules');
  END IF;
  SELECT signatures_required INTO q FROM societies WHERE id = NEW.society_id;
  -- The database's, never the caller's.
  NEW.member_id := NULL;
  NEW.raised_by_user_id := a.actor_user_id;
  NEW.amount_kobo := 1;
  NEW.required := q;
  NEW.raised_at := now();
  NEW.expires_at := now() + interval '14 days';
  SELECT count(DISTINCT m.user_id) INTO v_eligible
    FROM appointments ap JOIN members m ON m.id = ap.member_id
   WHERE ap.society_id = NEW.society_id AND ap.is_signatory
     AND ap.held_from <= current_date AND (ap.held_until IS NULL OR ap.held_until >= current_date)
     AND m.user_id IS NOT NULL AND m.user_id IS DISTINCT FROM NEW.raised_by_user_id;
  IF v_eligible < q THEN
    PERFORM auth_refuse('rule_change_cannot_reach_quorum', format('this change could never be approved: %s signatories may sign it (its proposer never signs), and this society needs %s. Appoint another signatory first', v_eligible, q));
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER approval_requests_rule_change BEFORE INSERT ON approval_requests FOR EACH ROW EXECUTE FUNCTION rule_change_request_admissible();

-- The app proposes through this alone: the request and the proposal, one event.
CREATE FUNCTION rule_change_propose(p_society UUID, p_act UUID, p_setting TEXT, p_value BIGINT,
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
REVOKE ALL ON FUNCTION rule_change_propose(UUID, UUID, TEXT, BIGINT, TEXT, DATE, TEXT) FROM PUBLIC;

-- ---- the last signature carries it out -------------------------------------------------
CREATE FUNCTION rule_change_at_last_signature() RETURNS TRIGGER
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
  END CASE;
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER signatory_approvals_rule_change AFTER INSERT ON signatory_approvals FOR EACH ROW EXECUTE FUNCTION rule_change_at_last_signature();

-- What officers see: each proposal and where it stands.
CREATE VIEW rule_change_state AS
  SELECT c.id, c.request_id, c.society_id, c.setting, c.old_value, c.new_value, c.resolution_ref, c.resolution_date,
         c.reason, c.proposed_by, u.full_name AS proposed_by_name, c.proposed_at, r.reference, r.required, r.expires_at,
         approval_status(c.request_id)::text AS state,
         (SELECT count(DISTINCT sa.user_id) FROM signatory_approvals sa WHERE sa.request_id = c.request_id)::int AS signatures
    FROM rule_changes c JOIN approval_requests r ON r.id = c.request_id JOIN users u ON u.id = c.proposed_by;

COMMIT;
