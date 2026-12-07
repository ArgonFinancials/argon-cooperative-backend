-- =============================================================================
-- 0061 — A MEMBER APPLIES FOR A LOAN, ASKS GUARANTORS, AND REPAYS EARLY
--
-- Decided by the user, 2026-12-07 (loans, piece 4 of the redesign): members
-- apply in the app; guarantors consent on their own PIN; repayment is taken
-- from savings on the due dates (0060), and the member can also repay early
-- in the app.
--
-- LEDGER_CONTRACT §10, checked before building:
--   · the APPLICATION benefits the borrower. It is their own act (a
--     loan_application step-up, in the agreement's transaction), and it is
--     the consent to 0060's collections. The borrower never signs the
--     disbursement (0009 borrower_never_signs_own_loan);
--   · a GUARANTEE is the guarantor's own act (0008). On an application it is
--     given only by a member the borrower ASKED, in the agreement: nobody is
--     made a guarantor of a loan that did not name them;
--   · an EARLY REPAYMENT moves the borrower's own savings onto their own
--     debt: no third party's money and nothing attested that happened
--     elsewhere. It is their own act (loan_prepayment), within what they may
--     withdraw (member_position, 0018), never beyond what is owed, and
--     never ahead of the terms when the product does not allow prepayment.
--
-- Loans written before 0061 (and the operator's) name no application act:
-- act_id is NULL there, and the rules below bind only a loan that names one.
--
-- Tests: test/tier1/tier1_0061_test.go (suite 0061).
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
  'loan_application', 'loan_prepayment'));
ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment',
  'society_founding', 'founding_officer', 'society_setting', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment'));

-- ---- the application: the borrower's own act -----------------------------------------
ALTER TABLE loans ADD COLUMN act_id UUID REFERENCES credential_acts(id);

CREATE FUNCTION loan_application_admissible() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a credential_acts%ROWTYPE;
BEGIN
  IF NEW.act_id IS NULL THEN
    RETURN NEW;
  END IF;
  SELECT * INTO a FROM credential_acts WHERE id = NEW.act_id;
  IF a.kind IS DISTINCT FROM 'loan_application' THEN
    PERFORM auth_refuse('loan_application_act', format('a loan is applied for on a loan_application act, not %s', a.kind));
  END IF;
  IF a.actor_user_id IS DISTINCT FROM (SELECT user_id FROM members WHERE id = NEW.member_id) THEN
    PERFORM auth_refuse('loan_application_is_borrowers', 'a loan is applied for by the borrower, on their own step-up');
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('loan_application_same_transaction', 'the application and the loan are one event: the act is written in the loan''s transaction');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER loans_application BEFORE INSERT ON loans FOR EACH ROW EXECUTE FUNCTION loan_application_admissible();

-- ---- whom the borrower asks to guarantee it ----------------------------------------
CREATE TABLE loan_guarantor_asks (
  loan_id   UUID NOT NULL REFERENCES loans(id),
  member_id UUID NOT NULL REFERENCES members(id),
  at        TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  PRIMARY KEY (loan_id, member_id)
);
CREATE TRIGGER loan_guarantor_asks_append_only BEFORE UPDATE OR DELETE ON loan_guarantor_asks
  FOR EACH ROW EXECUTE FUNCTION loan_schedule_immutable();

CREATE FUNCTION loan_guarantor_ask_admissible() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  l loans%ROWTYPE;
  m members%ROWTYPE;
BEGIN
  SELECT * INTO l FROM loans WHERE id = NEW.loan_id;
  IF l.agreed_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('loan_asks_closed', 'the guarantors a loan asks are named in its application, and never after');
  END IF;
  SELECT * INTO m FROM members WHERE id = NEW.member_id;
  IF m.society_id IS DISTINCT FROM l.society_id OR m.status <> 'active'
     OR m.user_id = (SELECT user_id FROM members WHERE id = l.member_id) THEN
    PERFORM auth_refuse('loan_ask_of_member', 'a guarantor asked is another active member of the borrower''s society');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER loan_guarantor_asks_admissible BEFORE INSERT ON loan_guarantor_asks
  FOR EACH ROW EXECUTE FUNCTION loan_guarantor_ask_admissible();

-- At commit: an application asks at least as many guarantors as it needs.
CREATE FUNCTION loan_asks_enough() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  l loans%ROWTYPE;
BEGIN
  SELECT * INTO l FROM loans WHERE id = NEW.id;
  IF l.act_id IS NOT NULL AND (SELECT count(*) FROM loan_guarantor_asks WHERE loan_id = l.id) < l.guarantors_required THEN
    PERFORM auth_refuse('loan_asks_enough', format('the product needs %s guarantors; the application asks %s',
                        l.guarantors_required, (SELECT count(*) FROM loan_guarantor_asks WHERE loan_id = l.id)));
  END IF;
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE CONSTRAINT TRIGGER loans_asks_enough AFTER INSERT ON loans
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION loan_asks_enough();

-- A guarantee of an application is given by someone it asked.
CREATE FUNCTION loan_guarantee_was_asked() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF (SELECT act_id FROM loans WHERE id = NEW.loan_id) IS NOT NULL
     AND NOT EXISTS (SELECT 1 FROM loan_guarantor_asks WHERE loan_id = NEW.loan_id AND member_id = NEW.guarantor_member_id) THEN
    PERFORM auth_refuse('guarantee_was_asked', 'a guarantee is given by a member the borrower asked in the application');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER loan_guarantees_asked BEFORE INSERT ON loan_guarantees
  FOR EACH ROW EXECUTE FUNCTION loan_guarantee_was_asked();

-- ---- early repayment from savings: the borrower's own act --------------------------
-- What a loan still owes, principal and interest together.
CREATE FUNCTION loan_owed_total(p_loan UUID) RETURNS BIGINT
SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT l.principal_kobo + loan_interest_total(l.id) - r.principal - r.interest
    FROM loans l, loan_repaid(l.id) r WHERE l.id = p_loan;
$$ LANGUAGE sql STABLE;

-- What is due and unpaid as at today: instalments due, less what was repaid.
CREATE FUNCTION loan_due_unpaid(p_loan UUID) RETURNS BIGINT
SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT greatest(coalesce((SELECT sum(s.amount_kobo + s.interest_kobo) FROM loan_instalments s
                             WHERE s.loan_id = p_loan AND s.due_on <= (auth_now() AT TIME ZONE 'Africa/Lagos')::date), 0)
                  - (SELECT r.principal + r.interest FROM loan_repaid(p_loan) r), 0)::bigint;
$$ LANGUAGE sql STABLE;

CREATE FUNCTION loan_prepay(p_loan UUID, p_act UUID, p_amount BIGINT) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  l      loans%ROWTYPE;
  a      credential_acts%ROWTYPE;
  pos    RECORD;
  paid   RECORD;
  p      BIGINT;
  i      BIGINT;
  pp     BIGINT;
  e      UUID;
BEGIN
  SELECT * INTO l FROM loans WHERE id = p_loan;
  SELECT * INTO a FROM credential_acts WHERE id = p_act;
  IF a.kind IS DISTINCT FROM 'loan_prepayment' OR a.actor_user_id IS DISTINCT FROM (SELECT user_id FROM members WHERE id = l.member_id) THEN
    PERFORM auth_refuse('prepay_is_borrowers', 'a loan is repaid from savings by the borrower, on their own loan_prepayment step-up');
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('prepay_same_transaction', 'the act and the repayment are one event: the act is written in its transaction');
  END IF;
  IF p_amount IS NULL OR p_amount <= 0 THEN
    PERFORM auth_refuse('prepay_positive', 'a repayment of nothing is not made');
  END IF;
  PERFORM 1 FROM members WHERE id = l.member_id FOR UPDATE;   -- one taking at a time per member, as 0060
  PERFORM 1 FROM loans WHERE id = l.id FOR UPDATE;
  IF p_amount > loan_owed_total(l.id) THEN
    PERFORM auth_refuse('prepay_within_owed', format('%s kobo is more than the %s the loan still owes', p_amount, loan_owed_total(l.id)));
  END IF;
  IF NOT l.allows_prepayment AND p_amount > loan_due_unpaid(l.id) THEN
    PERFORM auth_refuse('prepay_not_ahead_of_terms', format('this loan''s product does not allow early repayment: %s kobo is due and unpaid', loan_due_unpaid(l.id)));
  END IF;
  SELECT * INTO pos FROM member_position(l.member_id);
  IF pos.withdrawable_kobo IS NULL THEN
    PERFORM auth_refuse('account_floor_unset', 'this society has not set its account floor');
  END IF;
  IF p_amount > pos.withdrawable_kobo THEN
    PERFORM auth_refuse('prepay_within_withdrawable', format('%s kobo against %s they may withdraw: savings %s, held for guarantees %s, floor %s, already authorised %s',
                        p_amount, pos.withdrawable_kobo, pos.savings_kobo, pos.held_kobo, pos.floor_kobo, pos.open_holds_kobo));
  END IF;
  p := l.principal_kobo;
  i := loan_interest_total(l.id);
  SELECT * INTO paid FROM loan_repaid(l.id);
  pp := floor((paid.principal + paid.interest + p_amount)::numeric * p / (p + i))::bigint - paid.principal;
  INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, loan_id, act_id)
    VALUES (l.society_id, 'loan_repayment', (auth_now() AT TIME ZONE 'Africa/Lagos')::date, a.actor_user_id, NULL,
            'Member, repaying from their savings', l.id, a.id)
    RETURNING id INTO e;
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, id, p_amount, l.member_id FROM accounts WHERE society_id = l.society_id AND role = 'member_savings';
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, id, -pp, l.member_id FROM accounts WHERE society_id = l.society_id AND role = 'member_loan';
  IF p_amount - pp <> 0 THEN
    INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
      SELECT e, id, -(p_amount - pp), NULL FROM accounts WHERE society_id = l.society_id AND role = 'loan_interest_income';
  END IF;
  RETURN e;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION loan_prepay(UUID, UUID, BIGINT) FROM PUBLIC;

COMMIT;
