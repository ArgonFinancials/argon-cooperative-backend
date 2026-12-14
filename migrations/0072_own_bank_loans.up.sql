-- =============================================================================
-- 0072 — A SOCIETY ON ITS OWN BANK RECORDS ITS LOANS' MONEY (2026-12-14)
--
-- Decided by the user, 2026-12-12 and 2026-12-14 ("two plans", "let's get on
-- all of them"): a society on its own bank (0071) runs every cooperative
-- operation without Argon's wallet. Its money moves through its own bank, so
-- an executive records what moved; nothing here calls VFD.
--
--   · A LOAN PAID OUT. The signatories approve the disbursement as ever (0008,
--     0009). The last signature pays nothing here (0062 pays only a society on
--     VFD): the treasurer or secretary pays the borrower from the society's
--     bank, then records it, on their own PIN (a withdrawal_payout act: money
--     out of the society's bank, attested), naming the bank's reference or
--     the cash receipt. The entry is 0008's: the borrower's loan debited by
--     the principal, the bank credited. Every rule a disbursement already
--     meets (approved, guaranteed, once, exactly the principal) still holds.
--   · A REPAYMENT MADE IN CASH OR BY TRANSFER. The treasurer or secretary
--     records money the borrower paid into the society's bank, on their own
--     PIN (a contribution_record act: money into the society's bank,
--     attested), naming the reference. Split in the loan's ratio (0059),
--     never beyond what the loan still owes (the rest of a larger payment is
--     a contribution, recorded as one). A retried request names the same
--     client reference and is recorded once (0015's index).
--
-- LEDGER_CONTRACT §10, checked before building: recording a movement is
-- ATTESTING it. The borrower benefits from both (the loan paid; the debt
-- reduced) and every current guarantor has an interest in both (their
-- liability starts; it shrinks). None of them records either.
--
-- And for a society on its own bank, a loan's disbursement or repayment by a
-- person rests on that person's act of its own kind, in its transaction: one
-- written any other way is refused (own_bank_loan_needs_act). The borrower's
-- early repayment from savings (0061, loan_prepayment) and the system's
-- collection (0060) are unchanged.
--
-- Tests: test/tier1/tier1_0072_test.go (suite 0072).
-- =============================================================================

BEGIN;

-- What the bank or the receipt calls the movement: told to the member and
-- the auditor, never a key (payout_reference is VFD's, unique everywhere).
ALTER TABLE ledger_entries ADD COLUMN bank_reference TEXT;

-- ---- who may record: not the borrower, not a guarantor -----------------------------
CREATE FUNCTION loan_recorder_admissible(p_loan UUID, p_actor UUID, p_post TEXT) RETURNS void
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  l loans%ROWTYPE;
BEGIN
  SELECT * INTO l FROM loans WHERE id = p_loan;
  IF l.id IS NULL THEN
    PERFORM auth_refuse('loan_record_unknown', 'no such loan');
  END IF;
  IF (SELECT plan FROM societies WHERE id = l.society_id) IS DISTINCT FROM 'own_bank' THEN
    PERFORM auth_refuse('loan_record_own_bank', 'this society keeps its money on Argon''s wallet: its loans are paid into the wallet and collected from savings, not recorded by hand');
  END IF;
  IF p_post IS NULL OR p_post NOT IN ('treasurer', 'secretary') OR NOT EXISTS (
       SELECT 1 FROM appointments a JOIN members m ON m.id = a.member_id
        WHERE m.user_id = p_actor AND a.society_id = l.society_id AND a.post::text = p_post
          AND a.held_from <= auth_today() AND (a.held_until IS NULL OR a.held_until >= auth_today())) THEN
    PERFORM auth_refuse('loan_record_by_recorder', 'a loan''s money is recorded by the society''s treasurer or secretary, in the post they hold today');
  END IF;
  IF EXISTS (SELECT 1 FROM members WHERE id = l.member_id AND user_id = p_actor) THEN
    PERFORM auth_refuse('loan_record_not_borrowers', 'nobody attests to a movement they benefit from (LEDGER_CONTRACT §10): this is the recorder''s own loan. Another executive records it');
  END IF;
  IF EXISTS (SELECT 1 FROM loan_guarantees g WHERE g.loan_id = l.id AND g.guarantor_user_id = p_actor
               AND NOT EXISTS (SELECT 1 FROM loan_guarantee_withdrawals w WHERE w.guarantee_id = g.id)) THEN
    PERFORM auth_refuse('loan_record_not_guarantors', 'nobody attests to a movement they have an interest in (LEDGER_CONTRACT §10): the recorder guarantees this loan. Another executive records it');
  END IF;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION loan_recorder_admissible(UUID, UUID, TEXT) FROM PUBLIC;

CREATE FUNCTION loan_record_act(p_act UUID, p_kind TEXT) RETURNS credential_acts
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a credential_acts%ROWTYPE;
BEGIN
  SELECT * INTO a FROM credential_acts WHERE id = p_act;
  IF a.id IS NULL OR a.kind::text IS DISTINCT FROM p_kind THEN
    PERFORM auth_refuse('loan_record_act_kind', format('recording this rests on the recorder''s own %s step-up', p_kind));
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('loan_record_same_transaction', 'the act and the record are one event: the act is written in its transaction');
  END IF;
  RETURN a;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION loan_record_act(UUID, TEXT) FROM PUBLIC;

CREATE FUNCTION loan_record_date(p_date DATE) RETURNS void
SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF p_date IS NULL OR p_date > (auth_now() AT TIME ZONE 'Africa/Lagos')::date THEN
    PERFORM auth_refuse('loan_record_not_future', 'money is recorded on the day it moved, never a day still to come');
  END IF;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION loan_record_date(DATE) FROM PUBLIC;

CREATE FUNCTION loan_record_reference(p_reference TEXT) RETURNS void
SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF p_reference IS NULL OR btrim(p_reference) = '' OR length(p_reference) > 100 THEN
    PERFORM auth_refuse('loan_record_reference', 'name the bank''s reference for the transfer, or the cash receipt''s number (at most 100 characters)');
  END IF;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION loan_record_reference(TEXT) FROM PUBLIC;

-- ---- a loan paid out of the society's bank ------------------------------------------
CREATE FUNCTION loan_record_disbursement(p_loan UUID, p_act UUID, p_post TEXT, p_value_date DATE, p_reference TEXT) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  l loans%ROWTYPE;
  a credential_acts%ROWTYPE;
  e UUID;
BEGIN
  a := loan_record_act(p_act, 'withdrawal_payout');
  PERFORM loan_recorder_admissible(p_loan, a.actor_user_id, p_post);
  PERFORM loan_record_date(p_value_date);
  PERFORM loan_record_reference(p_reference);
  SELECT * INTO l FROM loans WHERE id = p_loan FOR UPDATE;
  INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, loan_id, act_id, bank_reference)
    VALUES (l.society_id, 'loan_disbursement', p_value_date, a.actor_user_id, p_post::officer_post,
            CASE p_post WHEN 'treasurer' THEN 'Treasurer' ELSE 'Secretary' END || ', paid from the society''s own bank',
            l.id, a.id, btrim(p_reference))
    RETURNING id INTO e;
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, id, l.principal_kobo, l.member_id FROM accounts WHERE society_id = l.society_id AND role = 'member_loan';
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, id, -l.principal_kobo, NULL FROM accounts WHERE society_id = l.society_id AND role = 'bank';
  RETURN e;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION loan_record_disbursement(UUID, UUID, TEXT, DATE, TEXT) FROM PUBLIC;

-- ---- a repayment paid into the society's bank, or in cash ------------------------------
CREATE FUNCTION loan_record_repayment(p_loan UUID, p_act UUID, p_post TEXT, p_value_date DATE, p_amount BIGINT,
                                      p_reference TEXT, p_key TEXT) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  l    loans%ROWTYPE;
  a    credential_acts%ROWTYPE;
  paid RECORD;
  p    BIGINT;
  i    BIGINT;
  pp   BIGINT;
  e    UUID;
BEGIN
  a := loan_record_act(p_act, 'contribution_record');
  PERFORM loan_recorder_admissible(p_loan, a.actor_user_id, p_post);
  PERFORM loan_record_date(p_value_date);
  PERFORM loan_record_reference(p_reference);
  IF p_amount IS NULL OR p_amount <= 0 THEN
    PERFORM auth_refuse('loan_record_positive', 'a repayment of nothing is not recorded');
  END IF;
  SELECT * INTO l FROM loans WHERE id = p_loan FOR UPDATE;
  IF p_amount > loan_owed_total(l.id) THEN
    PERFORM auth_refuse('loan_record_within_owed', format('%s kobo is more than the %s the loan still owes: record the rest as a contribution', p_amount, loan_owed_total(l.id)));
  END IF;
  p := l.principal_kobo;
  i := loan_interest_total(l.id);
  SELECT * INTO paid FROM loan_repaid(l.id);
  pp := floor((paid.principal + paid.interest + p_amount)::numeric * p / (p + i))::bigint - paid.principal;
  INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, loan_id, act_id, bank_reference, client_reference)
    VALUES (l.society_id, 'loan_repayment', p_value_date, a.actor_user_id, p_post::officer_post,
            CASE p_post WHEN 'treasurer' THEN 'Treasurer' ELSE 'Secretary' END || ', received into the society''s own bank',
            l.id, a.id, btrim(p_reference), p_key)
    RETURNING id INTO e;
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, id, p_amount, NULL FROM accounts WHERE society_id = l.society_id AND role = 'bank';
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, id, -pp, l.member_id FROM accounts WHERE society_id = l.society_id AND role = 'member_loan';
  IF p_amount - pp <> 0 THEN
    INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
      SELECT e, id, -(p_amount - pp), NULL FROM accounts WHERE society_id = l.society_id AND role = 'loan_interest_income';
  END IF;
  RETURN e;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION loan_record_repayment(UUID, UUID, TEXT, DATE, BIGINT, TEXT, TEXT) FROM PUBLIC;

-- ---- on its own bank, a person's loan movement rests on its own act ------------------
CREATE FUNCTION own_bank_loan_needs_act() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  k TEXT;
BEGIN
  IF NEW.kind::text NOT IN ('loan_disbursement', 'loan_repayment') OR NEW.actor_user_id IS NULL
     OR NEW.reverses_id IS NOT NULL OR NEW.adjusts_id IS NOT NULL
     OR (SELECT plan FROM societies WHERE id = NEW.society_id) IS DISTINCT FROM 'own_bank' THEN
    RETURN NEW;
  END IF;
  SELECT kind::text INTO k FROM credential_acts WHERE id = NEW.act_id AND actor_user_id = NEW.actor_user_id;
  -- No act (k NULL) is no act of the right kind: coalesce, never a NULL IF.
  IF NOT coalesce((NEW.kind::text = 'loan_disbursement' AND k = 'withdrawal_payout')
       OR (NEW.kind::text = 'loan_repayment' AND k IN ('contribution_record', 'loan_prepayment')), false) THEN
    PERFORM auth_refuse('own_bank_loan_needs_act', 'a society on its own bank records a loan''s money on the recorder''s own PIN: its disbursement or repayment names that act');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER ledger_entries_own_bank_loan BEFORE INSERT ON ledger_entries
  FOR EACH ROW EXECUTE FUNCTION own_bank_loan_needs_act();

COMMIT;
