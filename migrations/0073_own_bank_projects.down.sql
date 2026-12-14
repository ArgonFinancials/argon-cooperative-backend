-- 0073 down: a society on its own bank pays its projects through the wallet's
-- chain again (0067's rules restored). Refused while a project's payment from
-- a society's own bank is recorded: those are the society's books.
BEGIN;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM ledger_entries WHERE kind = 'project_funding' AND bank_reference IS NOT NULL) THEN
    RAISE EXCEPTION 'a project''s payment from a society''s own bank is recorded; 0073 is not undone';
  END IF;
END $$;
DROP FUNCTION project_record_payout(UUID, UUID, TEXT, DATE, TEXT);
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
  IF NOT FOUND OR NOT py.found THEN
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
  SELECT * INTO q FROM charge_quote(NEW.society_id, 'withdrawal_out', c, current_date);
  NEW.member_id := NULL;
  NEW.partner_fee_kobo := q.partner_fee_kobo;
  NEW.vat_kobo := q.vat_kobo;
  NEW.statutory_levy_kobo := q.statutory_levy_kobo;
  NEW.argon_margin_kobo := q.argon_margin_kobo;
  NEW.amount_kobo := c - q.partner_fee_kobo - q.vat_kobo - q.statutory_levy_kobo - q.argon_margin_kobo;
  IF NEW.amount_kobo <= 0 OR c <> r.amount_kobo THEN
    PERFORM auth_refuse('project_hold_is_the_projects', format('the project holds %s kobo, the request asked %s: nothing to pay, or the money moved', c, r.amount_kobo));
  END IF;
  IF NOT EXISTS (SELECT 1 FROM project_payee_current c WHERE c.project_id = NEW.project_id AND c.found) THEN
    PERFORM auth_refuse('project_payout_needs_payee', 'the project''s payee is not confirmed by VFD');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
COMMIT;
