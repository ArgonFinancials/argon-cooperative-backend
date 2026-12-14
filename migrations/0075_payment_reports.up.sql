-- =============================================================================
-- 0075 — A MEMBER OF A SOCIETY ON ITS OWN BANK REPORTS A PAYMENT, WITH ITS
-- RECEIPT; AN EXECUTIVE CONFIRMS OR REJECTS IT (2026-12-14)
--
-- Decided by the user, 2026-12-12 ("Members report payments"): a member who
-- paid into their society's own bank, or in cash, says so in the app with a
-- photo of the receipt; the treasurer or secretary checks it against the
-- society's bank and confirms it (the money is then recorded) or rejects it,
-- saying why. Only for a society on its own bank (0071): on the wallet,
-- money into its VFD account is seen by VFD (0032's claims, 0056).
--
-- A report is the member's own, for their own savings (a contribution) or
-- their own loan (a repayment); paid on a day that has come; its reference
-- named; its receipt a JPEG, PNG or PDF of at most 700 KB (the frontend
-- shrinks a photo; the API takes no more than 1 MB). Nothing moves when it
-- is reported.
--
-- LEDGER_CONTRACT §10, checked before building: CONFIRMING is ATTESTING that
-- the money arrived. The reporting member benefits; for a repayment so does
-- every guarantor. So the confirmer is never the reporter (and 0015 and 0072
-- refuse the rest by the entries they post: contribution_not_recorded_by_
-- beneficiary, loan_record_not_borrowers, loan_record_not_guarantors).
-- REJECTING denies a member's claim: the reporter never decides their own.
-- Each is the treasurer's or secretary's, on their own PIN (a
-- contribution_record act), once per report.
--
-- Confirmed: a contribution is 0011's entry (the bank in, the member's
-- savings credited, no charges on its own bank: 0074); a repayment is 0072's
-- (loan_record_repayment). Either names the report as its client reference
-- and the member's reference as its bank reference.
--
-- Tests: test/tier1/tier1_0075_test.go (suite 0075).
-- =============================================================================

BEGIN;

CREATE TABLE payment_reports (
  id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  society_id   UUID NOT NULL REFERENCES societies(id),
  member_id    UUID NOT NULL REFERENCES members(id),
  reported_by  UUID NOT NULL REFERENCES users(id),
  purpose      TEXT NOT NULL CONSTRAINT payment_report_purpose_known CHECK (purpose IN ('contribution', 'loan_repayment')),
  loan_id      UUID REFERENCES loans(id),
  amount_kobo  BIGINT NOT NULL,
  paid_on      DATE NOT NULL,
  reference    TEXT NOT NULL,
  receipt      BYTEA NOT NULL,
  receipt_type TEXT NOT NULL,
  reported_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT payment_report_loan_on_repayment CHECK ((purpose = 'loan_repayment') = (loan_id IS NOT NULL))
);
CREATE INDEX payment_reports_society ON payment_reports (society_id, reported_at DESC);
CREATE INDEX payment_reports_member ON payment_reports (member_id, reported_at DESC);

CREATE TABLE payment_report_decisions (
  report_id  UUID PRIMARY KEY REFERENCES payment_reports(id),   -- once per report
  decision   TEXT NOT NULL CHECK (decision IN ('confirmed', 'rejected')),
  decided_by UUID NOT NULL REFERENCES users(id),
  act_id     UUID NOT NULL UNIQUE REFERENCES credential_acts(id),
  entry_id   UUID REFERENCES ledger_entries(id),
  reason     TEXT,
  decided_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT payment_report_confirmed_posts CHECK ((decision = 'confirmed') = (entry_id IS NOT NULL)),
  CONSTRAINT payment_report_rejected_says_why CHECK (decision = 'confirmed' OR (reason IS NOT NULL AND btrim(reason) <> ''))
);

CREATE FUNCTION payment_report_immutable() RETURNS trigger AS $$
BEGIN
  RAISE EXCEPTION 'a payment report and its decision are the record: never changed'
    USING ERRCODE = 'check_violation', CONSTRAINT = 'payment_report_immutable';
END $$ LANGUAGE plpgsql;
CREATE TRIGGER payment_reports_immutable BEFORE UPDATE OR DELETE ON payment_reports FOR EACH ROW EXECUTE FUNCTION payment_report_immutable();
CREATE TRIGGER payment_report_decisions_immutable BEFORE UPDATE OR DELETE ON payment_report_decisions FOR EACH ROW EXECUTE FUNCTION payment_report_immutable();

-- ---- the report: the member's own ------------------------------------------------------
CREATE FUNCTION payment_report_file(p_user UUID, p_member UUID, p_purpose TEXT, p_loan UUID, p_amount BIGINT,
                                    p_paid_on DATE, p_reference TEXT, p_receipt BYTEA, p_type TEXT) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  m members%ROWTYPE;
  r UUID;
BEGIN
  SELECT * INTO m FROM members WHERE id = p_member;
  IF m.id IS NULL OR m.user_id IS DISTINCT FROM p_user OR m.status = 'exited' THEN
    PERFORM auth_refuse('payment_report_own', 'a member reports their own payment');
  END IF;
  IF (SELECT plan FROM societies WHERE id = m.society_id) IS DISTINCT FROM 'own_bank' THEN
    PERFORM auth_refuse('payment_report_own_bank', 'this society keeps its money on Argon''s wallet: money paid into its account is seen there, not reported');
  END IF;
  IF p_purpose = 'loan_repayment' AND NOT EXISTS (SELECT 1 FROM loans WHERE id = p_loan AND member_id = m.id) THEN
    PERFORM auth_refuse('payment_report_own_loan', 'a repayment is reported for the member''s own loan');
  END IF;
  IF p_amount IS NULL OR p_amount <= 0 THEN
    PERFORM auth_refuse('payment_report_positive', 'a payment of nothing is not reported');
  END IF;
  IF p_paid_on IS NULL OR p_paid_on > (auth_now() AT TIME ZONE 'Africa/Lagos')::date THEN
    PERFORM auth_refuse('payment_report_not_future', 'a payment is reported on or after the day it was made');
  END IF;
  IF p_reference IS NULL OR btrim(p_reference) = '' OR length(p_reference) > 100 THEN
    PERFORM auth_refuse('payment_report_reference', 'name the bank''s reference for the transfer, or the cash receipt''s number (at most 100 characters)');
  END IF;
  IF p_receipt IS NULL OR length(p_receipt) = 0 OR length(p_receipt) > 716800
     OR p_type IS NULL OR p_type NOT IN ('image/jpeg', 'image/png', 'application/pdf') THEN
    PERFORM auth_refuse('payment_report_receipt', 'attach the receipt: a JPEG, PNG or PDF of at most 700 KB');
  END IF;
  INSERT INTO payment_reports (society_id, member_id, reported_by, purpose, loan_id, amount_kobo, paid_on, reference, receipt, receipt_type)
    VALUES (m.society_id, m.id, p_user, p_purpose, CASE WHEN p_purpose = 'loan_repayment' THEN p_loan END, p_amount, p_paid_on,
            btrim(p_reference), p_receipt, p_type)
    RETURNING id INTO r;
  RETURN r;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION payment_report_file(UUID, UUID, TEXT, UUID, BIGINT, DATE, TEXT, BYTEA, TEXT) FROM PUBLIC;

-- ---- deciding it: the treasurer's or secretary's, never the reporter's -----------------
CREATE FUNCTION payment_report_decidable(p_report UUID, p_act UUID, p_post TEXT) RETURNS payment_reports
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r payment_reports%ROWTYPE;
  a credential_acts%ROWTYPE;
BEGIN
  SELECT * INTO r FROM payment_reports WHERE id = p_report FOR UPDATE;
  IF r.id IS NULL THEN
    PERFORM auth_refuse('payment_report_known', 'no such payment report');
  END IF;
  SELECT * INTO a FROM credential_acts WHERE id = p_act;
  IF a.id IS NULL OR a.kind::text IS DISTINCT FROM 'contribution_record' OR a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('payment_report_act', 'deciding a payment report rests on the decider''s own contribution_record step-up, in its transaction');
  END IF;
  IF p_post IS NULL OR p_post NOT IN ('treasurer', 'secretary') OR NOT EXISTS (
       SELECT 1 FROM appointments ap JOIN members m ON m.id = ap.member_id
        WHERE m.user_id = a.actor_user_id AND ap.society_id = r.society_id AND ap.post::text = p_post
          AND ap.held_from <= auth_today() AND (ap.held_until IS NULL OR ap.held_until >= auth_today())) THEN
    PERFORM auth_refuse('payment_report_by_recorder', 'a payment report is decided by the society''s treasurer or secretary, in the post they hold today');
  END IF;
  IF a.actor_user_id = r.reported_by THEN
    PERFORM auth_refuse('payment_report_not_reporters', 'nobody decides their own payment report (LEDGER_CONTRACT §10). Another executive decides it');
  END IF;
  IF EXISTS (SELECT 1 FROM payment_report_decisions WHERE report_id = r.id) THEN
    PERFORM auth_refuse('payment_report_once', 'this payment report is already decided');
  END IF;
  RETURN r;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION payment_report_decidable(UUID, UUID, TEXT) FROM PUBLIC;

CREATE FUNCTION payment_report_confirm(p_report UUID, p_act UUID, p_post TEXT) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r payment_reports%ROWTYPE;
  e UUID;
BEGIN
  r := payment_report_decidable(p_report, p_act, p_post);
  IF r.purpose = 'loan_repayment' THEN
    e := loan_record_repayment(r.loan_id, p_act, p_post, r.paid_on, r.amount_kobo, r.reference, 'report-' || r.id::text);
  ELSE
    INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, act_id, client_reference, bank_reference)
      VALUES (r.society_id, 'contribution_in', r.paid_on, (SELECT actor_user_id FROM credential_acts WHERE id = p_act), p_post::officer_post,
              CASE p_post WHEN 'treasurer' THEN 'Treasurer' ELSE 'Secretary' END || ', confirming the member''s report against the society''s own bank',
              p_act, 'report-' || r.id::text, r.reference)
      RETURNING id INTO e;
    INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
      SELECT e, id, r.amount_kobo, NULL FROM accounts WHERE society_id = r.society_id AND role = 'bank';
    INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
      SELECT e, id, -r.amount_kobo, r.member_id FROM accounts WHERE society_id = r.society_id AND role = 'member_savings';
  END IF;
  INSERT INTO payment_report_decisions (report_id, decision, decided_by, act_id, entry_id)
    VALUES (r.id, 'confirmed', (SELECT actor_user_id FROM credential_acts WHERE id = p_act), p_act, e);
  RETURN e;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION payment_report_confirm(UUID, UUID, TEXT) FROM PUBLIC;

CREATE FUNCTION payment_report_reject(p_report UUID, p_act UUID, p_post TEXT, p_reason TEXT) RETURNS void
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r payment_reports%ROWTYPE;
BEGIN
  r := payment_report_decidable(p_report, p_act, p_post);
  IF p_reason IS NULL OR btrim(p_reason) = '' OR length(p_reason) > 500 THEN
    PERFORM auth_refuse('payment_report_says_why', 'say why the report is rejected, so the member can put it right (at most 500 characters)');
  END IF;
  INSERT INTO payment_report_decisions (report_id, decision, decided_by, act_id, reason)
    VALUES (r.id, 'rejected', (SELECT actor_user_id FROM credential_acts WHERE id = p_act), p_act, btrim(p_reason));
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION payment_report_reject(UUID, UUID, TEXT, TEXT) FROM PUBLIC;

COMMIT;
