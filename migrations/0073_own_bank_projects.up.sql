-- =============================================================================
-- 0073 — A SOCIETY ON ITS OWN BANK PAYS ITS PROJECTS FROM ITS OWN BANK
--
-- Decided by the user, 2026-12-12 and 2026-12-14: a society on its own bank
-- (0071) runs its projects without Argon's wallet. 0067's chain stands: an
-- officer names the supplier's account; any officer asks for the payout once
-- the project is funded; the society's quorum signs it (neither its raiser
-- nor the payee's setter); the last signature holds the project's money.
-- What changes on its own bank:
--
--   · THE PAYEE is not checked by VFD (that is the wallet's transfer). The
--     account the officer named, its number, bank and name, is what the
--     signatories see and sign; the setter still never signs.
--   · THE HOLD carries no Argon charges: nothing moves through Argon. The
--     whole committed sum is what the supplier is paid.
--   · THE PAYMENT is made from the society's bank by its treasurer or
--     secretary, who then records it on their own PIN (a withdrawal_payout
--     act: money out of the society's bank, attested), naming the bank's
--     reference: every member's project money out, the bank in, on the hold.
--
-- LEDGER_CONTRACT §10, checked before building: recording the payout is
-- ATTESTING it. The supplier is outside the society; the theft it could hide
-- is paying an account other than the one signed for. So the officer who
-- named the payee never records its payment (project_record_not_payee_setter),
-- as they never sign it; and the signatory whose signature placed the hold
-- never records it (0015's authoriser_never_records, which already reaches
-- an entry naming a hold).
--
-- Tests: test/tier1/tier1_0073_test.go (suite 0073).
-- =============================================================================

BEGIN;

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

CREATE OR REPLACE FUNCTION project_hold_admissible() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r approval_requests%ROWTYPE;
  a credential_acts%ROWTYPE;
  q RECORD;
  c BIGINT;
BEGIN
  IF NEW.project_id IS NULL THEN
    RETURN NEW;
  END IF;
  SELECT * INTO r FROM approval_requests WHERE id = NEW.request_id FOR UPDATE;
  SELECT * INTO a FROM credential_acts WHERE id = NEW.act_id;
  IF r.kind IS DISTINCT FROM 'project_funding' OR r.project_id IS DISTINCT FROM NEW.project_id OR approval_status(r.id) <> 'approved' THEN
    PERFORM auth_refuse('project_hold_request_approved', 'a project''s hold answers its own approved payout request');
  END IF;
  IF a.kind IS DISTINCT FROM 'approval_signature' OR a.act_xid IS DISTINCT FROM pg_current_xact_id()
     OR NOT EXISTS (SELECT 1 FROM signatory_approvals sa WHERE sa.act_id = NEW.act_id AND sa.request_id = r.id) THEN
    PERFORM auth_refuse('project_hold_at_last_signature', 'a project''s hold is placed by the last signature on its request, in that transaction');
  END IF;
  IF EXISTS (SELECT 1 FROM withdrawal_holds h WHERE h.request_id = r.id AND NOT EXISTS (SELECT 1 FROM withdrawal_hold_releases rl WHERE rl.hold_id = h.id)) THEN
    PERFORM auth_refuse('hold_once_open', 'this request already has an open hold');
  END IF;
  -- Everything committed, less the transfer's charges, goes to the supplier.
  c := project_committed_kobo(NEW.project_id);
  NEW.member_id := NULL;
  IF (SELECT plan FROM societies WHERE id = NEW.society_id) = 'own_bank' THEN
    -- 0073: paid from the society's own bank: no transfer through Argon, so
    -- none of Argon's charges; the whole committed sum goes to the supplier.
    NEW.partner_fee_kobo := 0;
    NEW.vat_kobo := 0;
    NEW.statutory_levy_kobo := 0;
    NEW.argon_margin_kobo := 0;
  ELSE
    SELECT * INTO q FROM charge_quote(NEW.society_id, 'withdrawal_out', c, current_date);
    NEW.partner_fee_kobo := q.partner_fee_kobo;
    NEW.vat_kobo := q.vat_kobo;
    NEW.statutory_levy_kobo := q.statutory_levy_kobo;
    NEW.argon_margin_kobo := q.argon_margin_kobo;
  END IF;
  NEW.amount_kobo := c - NEW.partner_fee_kobo - NEW.vat_kobo - NEW.statutory_levy_kobo - NEW.argon_margin_kobo;
  IF NEW.amount_kobo <= 0 OR c <> r.amount_kobo THEN
    PERFORM auth_refuse('project_hold_is_the_projects', format('the project holds %s kobo, the request asked %s: nothing to pay, or the money moved', c, r.amount_kobo));
  END IF;
  IF NOT EXISTS (SELECT 1 FROM project_payee_current c WHERE c.project_id = NEW.project_id
                   AND (c.found OR (SELECT plan FROM societies WHERE id = NEW.society_id) = 'own_bank')) THEN
    PERFORM auth_refuse('project_payout_needs_payee', 'the project''s payee is not confirmed by VFD');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

-- ---- the payment, recorded -------------------------------------------------------------
CREATE FUNCTION project_record_payout(p_project UUID, p_act UUID, p_post TEXT, p_value_date DATE, p_reference TEXT) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  pr projects%ROWTYPE;
  a  credential_acts%ROWTYPE;
  h  withdrawal_holds%ROWTYPE;
  e  UUID;
BEGIN
  SELECT * INTO pr FROM projects WHERE id = p_project FOR UPDATE;
  IF pr.id IS NULL THEN
    PERFORM auth_refuse('project_known', 'no such project');
  END IF;
  SELECT * INTO a FROM credential_acts WHERE id = p_act;
  IF a.id IS NULL OR a.kind::text IS DISTINCT FROM 'withdrawal_payout' THEN
    PERFORM auth_refuse('project_record_act_kind', 'recording a project''s payment rests on the recorder''s own withdrawal_payout step-up');
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('project_record_same_transaction', 'the act and the record are one event: the act is written in its transaction');
  END IF;
  IF (SELECT plan FROM societies WHERE id = pr.society_id) IS DISTINCT FROM 'own_bank' THEN
    PERFORM auth_refuse('project_record_own_bank', 'this society keeps its money on Argon''s wallet: its projects are paid by transfer and recorded on VFD''s confirmation');
  END IF;
  IF p_post IS NULL OR p_post NOT IN ('treasurer', 'secretary') OR NOT EXISTS (
       SELECT 1 FROM appointments ap JOIN members m ON m.id = ap.member_id
        WHERE m.user_id = a.actor_user_id AND ap.society_id = pr.society_id AND ap.post::text = p_post
          AND ap.held_from <= auth_today() AND (ap.held_until IS NULL OR ap.held_until >= auth_today())) THEN
    PERFORM auth_refuse('project_record_by_recorder', 'a project''s payment is recorded by the society''s treasurer or secretary, in the post they hold today');
  END IF;
  IF EXISTS (SELECT 1 FROM project_payee_current c WHERE c.project_id = pr.id AND c.set_by_user = a.actor_user_id) THEN
    PERFORM auth_refuse('project_record_not_payee_setter', 'you named this project''s payee: you never attest that it was paid (LEDGER_CONTRACT §10). Another executive records it');
  END IF;
  SELECT h2.* INTO h FROM withdrawal_holds h2
   WHERE h2.project_id = pr.id
     AND NOT EXISTS (SELECT 1 FROM withdrawal_hold_releases rl WHERE rl.hold_id = h2.id)
     AND NOT EXISTS (SELECT 1 FROM ledger_entries le WHERE le.hold_id = h2.id)
   ORDER BY h2.held_at DESC LIMIT 1;
  IF h.id IS NULL THEN
    PERFORM auth_refuse('project_record_needs_hold', 'this project''s payout is not approved, or is already recorded: the signatories approve it first');
  END IF;
  IF p_value_date IS NULL OR p_value_date > (auth_now() AT TIME ZONE 'Africa/Lagos')::date THEN
    PERFORM auth_refuse('project_record_not_future', 'money is recorded on the day it moved, never a day still to come');
  END IF;
  IF p_reference IS NULL OR btrim(p_reference) = '' OR length(p_reference) > 100 THEN
    PERFORM auth_refuse('project_record_reference', 'name the bank''s reference for the transfer to the supplier (at most 100 characters)');
  END IF;
  INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, request_id, hold_id, project_id, act_id, bank_reference)
    VALUES (pr.society_id, 'project_funding', p_value_date, a.actor_user_id, p_post::officer_post,
            CASE p_post WHEN 'treasurer' THEN 'Treasurer' ELSE 'Secretary' END || ', paid to the supplier from the society''s own bank',
            h.request_id, h.id, pr.id, a.id, btrim(p_reference))
    RETURNING id INTO e;
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, ac.id, x.k, x.member_id
      FROM (SELECT l.member_id, -sum(l.amount_kobo) AS k
              FROM ledger_lines l JOIN ledger_entries le ON le.id = l.entry_id JOIN accounts acc ON acc.id = l.account_id
             WHERE le.project_id = pr.id AND acc.role = 'member_project'
             GROUP BY l.member_id HAVING sum(l.amount_kobo) < 0) x
      JOIN accounts ac ON ac.society_id = pr.society_id AND ac.role = 'member_project';
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, id, -h.amount_kobo, NULL FROM accounts WHERE society_id = pr.society_id AND role = 'bank';
  RETURN e;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION project_record_payout(UUID, UUID, TEXT, DATE, TEXT) FROM PUBLIC;

COMMIT;
