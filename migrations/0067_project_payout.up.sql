-- =============================================================================
-- 0067 — A FUNDED PROJECT IS PAID TO ITS SUPPLIER, ON THE SIGNATORIES' APPROVAL
--
-- Decided by the user, 2026-12-09/10: once a project is funded, the society's
-- signatories approve paying it out to the supplier ("go", 2026-12-10). The
-- transfer charges come out of the project's money (my default, told to the
-- user): the supplier receives what was committed less the charges.
--
-- It rides the payout chain withdrawals already use (0012 holds, 0028/0039
-- transfers, VFD's outcome), with a second kind of payee: the project's
-- supplier instead of a member's own bank account.
--
-- LEDGER_CONTRACT §10, checked before building:
--   · THE PAYEE is who receives the money, so it is where a theft would point.
--     A current officer records it on their own project_payee act; VFD's name
--     enquiry (the wallet worker) records the account's real name, which the
--     signatories see before they sign; nothing is asked for while the name
--     is unchecked or not found, and the officer who set the payee never signs
--     its payout (project_payee_setter_never_signs). Payee changes stop while
--     a payout is asked for or being paid;
--   · THE REQUEST is any current officer's, on their own project_payout_request
--     act, only for a funded project (everything committed, exactly), with a
--     payee VFD found, one at a time; the society's withdrawal quorum signs it
--     and its raiser never signs (0016's rule, every kind);
--   · THE LAST SIGNATURE places the hold (§13: the last approval pays), on
--     the project and no member; the transfer goes only to the payee's
--     checked account, from the pool; VFD's confirmation posts the entry:
--     every member's project money out, the bank and the charges in;
--   · a project asked to be paid, being paid or paid takes no more money and
--     is never refunded.
--
-- Tests: test/tier1/tier1_0067_test.go (suite 0067); the worker's send in
-- tier1_wallet_test.go (TestWalletWorker34).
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
  'loan_application', 'loan_prepayment', 'wallet_withdrawal', 'monthly_target', 'contribution_reminder', 'next_of_kin',
  'project_open', 'project_commitment', 'project_payee', 'project_payout_request'));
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
  'project_open', 'project_commitment', 'project_payee', 'project_payout_request'));

ALTER TABLE approval_requests ADD COLUMN project_id UUID REFERENCES projects(id);
ALTER TABLE approval_requests ADD CONSTRAINT project_request_names_project CHECK ((kind = 'project_funding') = (project_id IS NOT NULL));
ALTER TABLE withdrawal_holds ADD COLUMN project_id UUID REFERENCES projects(id);
ALTER TABLE withdrawal_holds ALTER COLUMN member_id DROP NOT NULL;
ALTER TABLE withdrawal_holds ADD CONSTRAINT hold_for_member_or_project CHECK ((member_id IS NULL) = (project_id IS NOT NULL));

-- A project's payout in flight: asked for and not refused, expired or failed;
-- or paid.
CREATE FUNCTION project_payout_open(p_project UUID) RETURNS BOOLEAN
STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT EXISTS (
    SELECT 1 FROM approval_requests r
     WHERE r.project_id = p_project
       AND (approval_status(r.id) = 'awaiting'
            OR (approval_status(r.id) = 'approved'
                AND (NOT EXISTS (SELECT 1 FROM withdrawal_holds h WHERE h.request_id = r.id)
                     OR EXISTS (SELECT 1 FROM withdrawal_holds h WHERE h.request_id = r.id
                                   AND NOT EXISTS (SELECT 1 FROM withdrawal_hold_releases rl WHERE rl.hold_id = h.id))))))
  OR EXISTS (SELECT 1 FROM ledger_entries e WHERE e.project_id = p_project AND e.hold_id IS NOT NULL)
$$ LANGUAGE sql;

-- ---- the payee --------------------------------------------------------------------
CREATE TABLE project_payees (
  id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id     UUID NOT NULL REFERENCES projects(id),
  act_id         UUID NOT NULL UNIQUE REFERENCES credential_acts(id),
  account_number TEXT NOT NULL CONSTRAINT payee_account_number_shape CHECK (account_number ~ '^[0-9]{10}$'),
  bank_code      TEXT NOT NULL CONSTRAINT payee_bank_code_shape CHECK (bank_code ~ '^[0-9]{3,6}$'),
  payee_name     TEXT NOT NULL,
  set_by_user    UUID NOT NULL REFERENCES users(id),
  recorded_at    TIMESTAMPTZ NOT NULL DEFAULT auth_now()
);
CREATE INDEX project_payees_project ON project_payees (project_id, recorded_at DESC);

CREATE FUNCTION project_payee_admissible() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a  credential_acts%ROWTYPE;
  pr projects%ROWTYPE;
BEGIN
  SELECT * INTO a FROM credential_acts WHERE id = NEW.act_id;
  SELECT * INTO pr FROM projects WHERE id = NEW.project_id FOR UPDATE;
  IF a.kind IS DISTINCT FROM 'project_payee' THEN
    PERFORM auth_refuse('project_payee_act', format('a project''s payee is set on a project_payee act, not %s', a.kind));
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('project_payee_same_transaction', 'the act and the payee are one event: the act is written in its transaction');
  END IF;
  IF NOT person_holds_post(a.actor_user_id, pr.society_id) THEN
    PERFORM auth_refuse('project_payee_by_officer', 'only a current officer of the society names a project''s payee');
  END IF;
  IF EXISTS (SELECT 1 FROM project_refunds WHERE project_id = pr.id) OR project_payout_open(pr.id) THEN
    PERFORM auth_refuse('project_payee_settled', 'this project has been refunded, or its payout is asked for or paid: its payee no longer changes');
  END IF;
  NEW.payee_name := btrim(coalesce(NEW.payee_name, ''));
  IF NEW.payee_name = '' OR length(NEW.payee_name) > 200 THEN
    PERFORM auth_refuse('project_payee_named', 'the payee is named, as on their bank account');
  END IF;
  NEW.set_by_user := a.actor_user_id;
  NEW.recorded_at := auth_now();
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER project_payees_admissible BEFORE INSERT ON project_payees FOR EACH ROW EXECUTE FUNCTION project_payee_admissible();
CREATE TRIGGER project_payees_immutable BEFORE UPDATE OR DELETE ON project_payees FOR EACH ROW EXECUTE FUNCTION project_immutable();

-- VFD's answer on the payee's account, as the wallet worker heard it.
CREATE TABLE project_payee_checks (
  id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  payee_id   UUID NOT NULL REFERENCES project_payees(id),
  found      BOOLEAN NOT NULL,
  vfd_code   TEXT NOT NULL,
  vfd_name   TEXT,
  checked_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  CONSTRAINT payee_name_when_found CHECK (found = (vfd_name IS NOT NULL AND btrim(vfd_name) <> '')),
  CONSTRAINT payee_checked_once UNIQUE (payee_id)
);
CREATE FUNCTION project_payee_check_timed() RETURNS TRIGGER AS $$
BEGIN
  NEW.checked_at := clock_timestamp();
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER project_payee_checks_timed BEFORE INSERT ON project_payee_checks FOR EACH ROW EXECUTE FUNCTION project_payee_check_timed();
CREATE TRIGGER project_payee_checks_immutable BEFORE UPDATE OR DELETE ON project_payee_checks FOR EACH ROW EXECUTE FUNCTION project_immutable();

CREATE VIEW project_payee_current AS
  SELECT DISTINCT ON (p.project_id) p.id, p.project_id, p.account_number, p.bank_code, p.payee_name, p.set_by_user, p.recorded_at,
         (k.id IS NOT NULL) AS checked, coalesce(k.found, false) AS found, k.vfd_name, k.checked_at
    FROM project_payees p LEFT JOIN project_payee_checks k ON k.payee_id = p.id
   ORDER BY p.project_id, p.recorded_at DESC, p.id DESC;

-- ---- the request -----------------------------------------------------------------
CREATE FUNCTION project_request_admissible() RETURNS TRIGGER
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
CREATE TRIGGER approval_requests_project BEFORE INSERT ON approval_requests FOR EACH ROW EXECUTE FUNCTION project_request_admissible();

-- The app asks for a payout through this alone: the reference is the database's.
CREATE FUNCTION project_request_payout(p_project UUID, p_act UUID) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  s UUID := (SELECT society_id FROM projects WHERE id = p_project);
  r UUID;
BEGIN
  IF s IS NULL THEN
    PERFORM auth_refuse('project_known', 'no such project');
  END IF;
  INSERT INTO approval_requests (society_id, reference, member_id, kind, amount_kobo, required, expires_at, project_id, act_id, raised_by_user_id)
    VALUES (s, 'PRJ-' || upper(substr(replace(p_project::text, '-', ''), 1, 8)) || '-'
                 || (SELECT count(*) + 1 FROM approval_requests WHERE project_id = p_project),
            NULL, 'project_funding', 1, 1, now() + interval '14 days', p_project, p_act,
            (SELECT actor_user_id FROM credential_acts WHERE id = p_act))
    RETURNING id INTO r;
  RETURN r;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION project_request_payout(UUID, UUID) FROM PUBLIC;

-- Whoever named the payee never signs its payout.
CREATE FUNCTION signature_not_payee_setter() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF EXISTS (SELECT 1 FROM approval_requests r JOIN project_payee_current p ON p.project_id = r.project_id
              WHERE r.id = NEW.request_id AND p.set_by_user = (SELECT user_id FROM members WHERE id = NEW.member_id)) THEN
    PERFORM auth_refuse('project_payee_setter_never_signs', 'you named this project''s payee: you never sign its payout. Another signatory signs');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER signatory_approvals_payee_setter BEFORE INSERT ON signatory_approvals FOR EACH ROW EXECUTE FUNCTION signature_not_payee_setter();

-- The last signature places the hold (§13).
CREATE FUNCTION project_hold_at_last_signature() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r approval_requests%ROWTYPE;
BEGIN
  SELECT * INTO r FROM approval_requests WHERE id = NEW.request_id;
  IF r.kind IS DISTINCT FROM 'project_funding' OR approval_status(r.id) <> 'approved'
     OR EXISTS (SELECT 1 FROM withdrawal_holds WHERE request_id = r.id) THEN
    RETURN NULL;
  END IF;
  INSERT INTO withdrawal_holds (request_id, society_id, member_id, project_id, amount_kobo, actor_user_id, act_id)
    VALUES (r.id, r.society_id, NULL, r.project_id, r.amount_kobo, NEW.user_id, NEW.act_id);
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER signatory_approvals_project_hold AFTER INSERT ON signatory_approvals FOR EACH ROW EXECUTE FUNCTION project_hold_at_last_signature();

-- ---- the hold: the project's branch first (0063's, otherwise unchanged) -----------
CREATE FUNCTION project_hold_admissible() RETURNS TRIGGER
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
-- Named to run before withdrawal_holds_admissible (triggers fire by name).
CREATE TRIGGER withdrawal_holds_a_project BEFORE INSERT ON withdrawal_holds FOR EACH ROW EXECUTE FUNCTION project_hold_admissible();

CREATE OR REPLACE FUNCTION withdrawal_hold_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r        approval_requests%ROWTYPE;
  a        RECORD;
  q        RECORD;
  p        RECORD;
BEGIN
  -- 0067: a project's hold is project_hold_admissible's.
  IF NEW.project_id IS NOT NULL THEN
    RETURN NEW;
  END IF;
  -- 0063: money out of the member's wallet, on their own act; no request.
  IF NEW.act_id IS NOT NULL AND (SELECT kind FROM credential_acts WHERE id = NEW.act_id) = 'wallet_withdrawal' THEN
    SELECT kind, actor_user_id, act_xid INTO a FROM credential_acts WHERE id = NEW.act_id;
    IF a.actor_user_id IS DISTINCT FROM NEW.actor_user_id
       OR a.actor_user_id IS DISTINCT FROM (SELECT user_id FROM members WHERE id = NEW.member_id) THEN
      PERFORM auth_refuse('wallet_out_is_members', 'money leaves a wallet on its member''s own wallet_withdrawal step-up, and no one else''s');
    END IF;
    IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
      PERFORM auth_refuse('wallet_out_same_transaction', 'the act and the hold are one event: the act is written in the hold''s transaction');
    END IF;
    IF NEW.request_id IS NOT NULL OR NEW.society_id IS DISTINCT FROM (SELECT society_id FROM members WHERE id = NEW.member_id) THEN
      PERFORM auth_refuse('wallet_out_is_own', 'a wallet payout is the member''s own, in their own society: it answers no request');
    END IF;
    IF NEW.amount_kobo IS NULL OR NEW.amount_kobo <= 0 THEN
      PERFORM auth_refuse('wallet_out_positive', 'a payout of nothing is not made');
    END IF;
    SELECT * INTO q FROM charge_quote(NEW.society_id, 'withdrawal_out', NEW.amount_kobo, current_date);
    NEW.partner_fee_kobo := q.partner_fee_kobo;
    NEW.vat_kobo := q.vat_kobo;
    NEW.statutory_levy_kobo := q.statutory_levy_kobo;
    NEW.argon_margin_kobo := q.argon_margin_kobo;
    PERFORM 1 FROM members WHERE id = NEW.member_id FOR UPDATE;   -- one at a time per member
    IF NEW.amount_kobo + q.partner_fee_kobo + q.vat_kobo + q.statutory_levy_kobo + q.argon_margin_kobo > member_wallet_free_kobo(NEW.member_id) THEN
      PERFORM auth_refuse('wallet_out_within_balance', format('%s kobo out (the amount and its charges) against %s in the wallet not already on its way out',
                          NEW.amount_kobo + q.partner_fee_kobo + q.vat_kobo + q.statutory_levy_kobo + q.argon_margin_kobo, member_wallet_free_kobo(NEW.member_id)));
    END IF;
    RETURN NEW;
  END IF;
  IF NEW.act_id IS NULL THEN
    PERFORM auth_refuse('hold_needs_step_up', 'a payout is authorised on the authoriser''s own PIN step-up: the hold names its act');
  ELSE
    SELECT kind, actor_user_id, act_xid INTO a FROM credential_acts WHERE id = NEW.act_id;
    IF a.actor_user_id IS DISTINCT FROM NEW.actor_user_id THEN PERFORM auth_refuse('hold_act_is_holders', 'a hold rests on its authoriser''s own step-up, not someone else''s'); END IF;
    IF a.kind = 'approval_signature' THEN
      IF NOT EXISTS (SELECT 1 FROM signatory_approvals sa WHERE sa.act_id = NEW.act_id AND sa.request_id = NEW.request_id) THEN
        PERFORM auth_refuse('hold_rests_on_this_requests_signature', 'a hold rests on a signature on its own request, not another''s');
      END IF;
    ELSIF a.kind IS DISTINCT FROM 'withdrawal_authorisation' THEN PERFORM auth_refuse('hold_act_kind', format('a hold rests on a withdrawal_authorisation act or the last signature, not %s', a.kind)); END IF;
    IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN PERFORM auth_refuse('hold_act_same_transaction', 'the act and the hold are one event: the act is written in the hold''s transaction'); END IF;
  END IF;
  SELECT * INTO r FROM approval_requests WHERE id = NEW.request_id FOR UPDATE;
  IF r.kind IS DISTINCT FROM 'withdrawal_out' OR approval_status(r.id) <> 'approved' THEN
    PERFORM auth_refuse('hold_request_approved', format('request %s is %s, not an approved withdrawal', r.id, approval_status(r.id)));
  END IF;
  IF NEW.amount_kobo <> r.amount_kobo OR NEW.member_id IS DISTINCT FROM r.member_id OR NEW.society_id <> r.society_id THEN
    PERFORM auth_refuse('hold_matches_request', format('a hold is for its request: %s kobo for member %s, not %s for %s', r.amount_kobo, r.member_id, NEW.amount_kobo, NEW.member_id));
  END IF;
  IF EXISTS (SELECT 1 FROM withdrawal_holds h WHERE h.request_id = r.id AND NOT EXISTS (SELECT 1 FROM withdrawal_hold_releases rl WHERE rl.hold_id = h.id)) THEN
    PERFORM auth_refuse('hold_once_open', 'this request already has an open hold: release it before authorising the payout again');
  END IF;
  SELECT * INTO q FROM charge_quote(NEW.society_id, 'withdrawal_out', NEW.amount_kobo, current_date);
  NEW.partner_fee_kobo := q.partner_fee_kobo;
  NEW.vat_kobo := q.vat_kobo;
  NEW.statutory_levy_kobo := q.statutory_levy_kobo;
  NEW.argon_margin_kobo := q.argon_margin_kobo;
  PERFORM 1 FROM members WHERE id = NEW.member_id FOR UPDATE;
  SELECT * INTO p FROM member_position(NEW.member_id);
  IF p.floor_kobo IS NULL THEN
    PERFORM auth_refuse('account_floor_unset', 'this society has not set its account floor');
  END IF;
  IF NEW.amount_kobo + q.partner_fee_kobo + q.vat_kobo + q.statutory_levy_kobo + q.argon_margin_kobo > p.withdrawable_kobo THEN
    PERFORM auth_refuse('withdrawal_within_withdrawable', format('%s kobo out (the amount and its charges) against %s withdrawable: savings %s, held for guarantees %s, floor %s, already authorised %s', NEW.amount_kobo + q.partner_fee_kobo + q.vat_kobo + q.statutory_levy_kobo + q.argon_margin_kobo, p.withdrawable_kobo, p.savings_kobo, p.held_kobo, p.floor_kobo, p.open_holds_kobo));
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION withdrawal_hold_bank() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  b RECORD;
BEGIN
  IF NEW.project_id IS NOT NULL THEN
    RETURN NEW;   -- 0067: a project pays its payee (project_hold_admissible)
  END IF;
  IF NOT EXISTS (SELECT 1 FROM credential_acts WHERE id = NEW.act_id AND kind IN ('approval_signature', 'wallet_withdrawal')) THEN
    RETURN NEW;
  END IF;
  IF NOT society_on_vfd(NEW.society_id) THEN
    RETURN NEW;
  END IF;
  SELECT * INTO b FROM member_bank_current WHERE member_id = NEW.member_id;
  IF NOT FOUND THEN
    PERFORM auth_refuse('payout_needs_bank_account', 'Add your bank account (its number and your bank) before a withdrawal can be paid: it is where the money goes.');
  END IF;
  IF NOT b.checked THEN
    PERFORM auth_refuse('payout_bank_not_checked', 'Your bank account is still being checked with your bank. A withdrawal can be paid into it once that is done.');
  END IF;
  IF NOT b.found THEN
    PERFORM auth_refuse('payout_bank_not_found', 'Your bank says there is no such account. Add your bank account again (its number and your bank) before a withdrawal can be paid.');
  END IF;
  IF NOT b.name_settled THEN
    PERFORM auth_refuse('payout_bank_name_unconfirmed', 'The name your bank gives for your account does not match your name on the register. An officer must confirm it before a withdrawal can be paid into it.');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

-- ---- the transfer goes to the payee's checked account ----------------------------
CREATE OR REPLACE FUNCTION vfd_transfer_to_bank() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  pid UUID := (SELECT project_id FROM withdrawal_holds WHERE id = NEW.hold_id);
BEGIN
  IF pid IS NOT NULL THEN
    IF NOT EXISTS (SELECT 1 FROM project_payee_current p WHERE p.project_id = pid AND p.found
                      AND p.account_number = NEW.to_account AND p.bank_code = NEW.to_bank) THEN
      PERFORM auth_refuse('vfd_transfer_to_payee', 'a project''s payout goes into its payee''s account, as VFD confirmed it');
    END IF;
    RETURN NEW;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM member_bank_current b JOIN withdrawal_holds h ON h.member_id = b.member_id
                  WHERE h.id = NEW.hold_id AND b.account_number = NEW.to_account AND b.bank_code = NEW.to_bank AND b.name_settled) THEN
    PERFORM auth_refuse('vfd_transfer_to_members_bank', 'a payout goes into the member''s own bank account, as their current bank details name it, its name settled (0040)');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

-- ---- VFD's confirmation posts the project's payout --------------------------------
CREATE OR REPLACE FUNCTION vfd_entry_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  o vfd_transfer_outcomes%ROWTYPE;
  t vfd_transfers%ROWTYPE;
  pid UUID;
BEGIN
  IF NEW.vfd_inflow_id IS NOT NULL THEN
    IF NEW.kind <> 'contribution_in' OR NEW.vfd_outcome_id IS NOT NULL
       OR NOT EXISTS (SELECT 1 FROM vfd_inflow_postings p WHERE p.inflow_id = NEW.vfd_inflow_id) THEN
      PERFORM auth_refuse('contribution_from_inflow_is_the_matchs', 'a contribution naming VFD''s inflow is posted by its match (a claim VFD confirmed, or the member''s own account), and by nothing else');
    END IF;
    RETURN NEW;
  END IF;
  IF NEW.vfd_outcome_id IS NOT NULL THEN
    SELECT * INTO o FROM vfd_transfer_outcomes WHERE id = NEW.vfd_outcome_id;
    SELECT * INTO t FROM vfd_transfers WHERE id = o.transfer_id;
    SELECT project_id INTO pid FROM withdrawal_holds WHERE id = t.hold_id;
    IF o.result IS DISTINCT FROM 'paid' OR NEW.kind <> (CASE WHEN pid IS NULL THEN 'withdrawal_out' ELSE 'project_funding' END)::movement_kind
       OR NEW.hold_id IS DISTINCT FROM t.hold_id OR NEW.payout_reference IS DISTINCT FROM t.reference
       OR NEW.project_id IS DISTINCT FROM pid THEN
      PERFORM auth_refuse('vfd_payout_is_the_outcomes', 'an entry naming VFD''s outcome is that outcome''s payout: paid, on its hold, under its reference');
    END IF;
  ELSIF NEW.hold_id IS NOT NULL AND EXISTS (SELECT 1 FROM vfd_transfers WHERE hold_id = NEW.hold_id) THEN
    PERFORM auth_refuse('payout_at_vfd_by_system', 'this hold''s transfer is at VFD: the system records its payout on VFD''s confirmation, not a person');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION vfd_outcome_recorded() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  t     vfd_transfers%ROWTYPE;
  h     withdrawal_holds%ROWTYPE;
  ev    vfd_transfer_events%ROWTYPE;
  sent  TIMESTAMPTZ;
  e     UUID;
  acct  RECORD;
BEGIN
  SELECT * INTO t FROM vfd_transfers WHERE id = NEW.transfer_id;
  SELECT * INTO h FROM withdrawal_holds WHERE id = t.hold_id;
  SELECT * INTO ev FROM vfd_transfer_events WHERE id = NEW.evidence_id;
  IF NEW.result = 'failed' THEN
    INSERT INTO withdrawal_hold_releases (hold_id, actor_user_id, reason, vfd_outcome_id)
      VALUES (h.id, NULL, format('VFD: the transfer %s failed (%s %s%s)', t.reference, ev.kind, ev.result, coalesce(', code ' || ev.code, '')), NEW.id);
    RETURN NULL;
  END IF;
  SELECT at INTO sent FROM vfd_transfer_events WHERE transfer_id = t.id AND kind = 'sent';
  -- 0067: a project's payout. Every member's project money out; the bank and
  -- the charges in. What was sent is what was held.
  IF h.project_id IS NOT NULL THEN
    INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, request_id, hold_id, payout_reference, vfd_outcome_id, project_id)
      VALUES (h.society_id, 'project_funding', (sent AT TIME ZONE 'Africa/Lagos')::date, NULL, NULL,
              'Argon system: the project paid to its supplier, on VFD''s confirmation', h.request_id, h.id, t.reference, NEW.id, h.project_id)
      RETURNING id INTO e;
    INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
      SELECT e, a.id, x.k, x.member_id
        FROM (SELECT l.member_id, -sum(l.amount_kobo) AS k
                FROM ledger_lines l JOIN ledger_entries le ON le.id = l.entry_id JOIN accounts ac ON ac.id = l.account_id
               WHERE le.project_id = h.project_id AND ac.role = 'member_project'
               GROUP BY l.member_id HAVING sum(l.amount_kobo) < 0) x
        JOIN accounts a ON a.society_id = h.society_id AND a.role = 'member_project';
    FOR acct IN
      SELECT a.id, l.kobo, l.charge_role FROM (VALUES
          ('bank', -t.amount_kobo, 'principal'::text),
          ('charges_partner', -h.partner_fee_kobo, 'partner_charge'),
          ('charges_vat', -h.vat_kobo, 'vat'),
          ('statutory_levy_payable', -h.statutory_levy_kobo, 'statutory_levy'),
          ('charges_margin', -h.argon_margin_kobo, 'argon_margin')) AS l(role, kobo, charge_role)
        JOIN accounts a ON a.society_id = h.society_id AND a.role = l.role
       WHERE l.kobo <> 0
    LOOP
      INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id, charge_role) VALUES (e, acct.id, acct.kobo, NULL, acct.charge_role);
    END LOOP;
    RETURN NULL;
  END IF;
  INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, request_id, hold_id, payout_reference, vfd_outcome_id)
    VALUES (h.society_id, 'withdrawal_out', (sent AT TIME ZONE 'Africa/Lagos')::date, NULL, NULL,
            'Argon system, on VFD''s confirmation', h.request_id, h.id, t.reference, NEW.id)
    RETURNING id INTO e;
  FOR acct IN
    SELECT a.id, l.kobo, l.member, l.charge_role FROM (VALUES
        (CASE WHEN h.request_id IS NULL THEN 'member_wallet' ELSE 'member_savings' END, coalesce(ev.amount_kobo, t.amount_kobo) + h.partner_fee_kobo + h.vat_kobo + h.statutory_levy_kobo + h.argon_margin_kobo, h.member_id, 'principal'::text),
        ('bank', -coalesce(ev.amount_kobo, t.amount_kobo), NULL::uuid, 'principal'),
        ('charges_partner', -h.partner_fee_kobo, NULL, 'partner_charge'),
        ('charges_vat', -h.vat_kobo, NULL, 'vat'),
        ('statutory_levy_payable', -h.statutory_levy_kobo, NULL, 'statutory_levy'),
        ('charges_margin', -h.argon_margin_kobo, NULL, 'argon_margin')) AS l(role, kobo, member, charge_role)
      JOIN accounts a ON a.society_id = h.society_id AND a.role = l.role
     WHERE l.kobo <> 0
  LOOP
    INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id, charge_role) VALUES (e, acct.id, acct.kobo, acct.member, acct.charge_role);
  END LOOP;
  RETURN NULL;
END $$ LANGUAGE plpgsql;

-- ---- no more money in, no refund, while a payout is asked for or done ---------------
CREATE OR REPLACE FUNCTION project_commit(p_project UUID, p_act UUID, p_amount BIGINT) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  pr     projects%ROWTYPE;
  a      credential_acts%ROWTYPE;
  m      UUID;
  pos    RECORD;
  v_left BIGINT;
  e      UUID;
BEGIN
  SELECT * INTO pr FROM projects WHERE id = p_project FOR UPDATE;
  IF pr.id IS NULL THEN
    PERFORM auth_refuse('project_known', 'no such project');
  END IF;
  SELECT * INTO a FROM credential_acts WHERE id = p_act;
  IF a.kind IS DISTINCT FROM 'project_commitment' THEN
    PERFORM auth_refuse('project_commit_act', format('savings are committed on a project_commitment act, not %s', a.kind));
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('project_commit_same_transaction', 'the act and the commitment are one event: the act is written in its transaction');
  END IF;
  SELECT id INTO m FROM members WHERE society_id = pr.society_id AND user_id = a.actor_user_id AND status = 'active';
  IF m IS NULL THEN
    PERFORM auth_refuse('project_commit_by_member', 'an active member of the society commits their own savings');
  END IF;
  IF p_amount IS NULL OR p_amount <= 0 THEN
    PERFORM auth_refuse('project_commit_positive', 'a commitment of nothing is not made');
  END IF;
  IF pr.deadline < lagos_today() OR EXISTS (SELECT 1 FROM project_refunds WHERE project_id = pr.id) OR project_payout_open(pr.id) THEN
    PERFORM auth_refuse('project_commit_open', 'this project is closed: its deadline has passed, or its payout is asked for or paid');
  END IF;
  v_left := pr.target_kobo - project_committed_kobo(pr.id);
  IF p_amount > v_left THEN
    PERFORM auth_refuse('project_commit_within_target', format('the project needs %s kobo more; %s is more than that', greatest(v_left, 0), p_amount));
  END IF;
  PERFORM 1 FROM members WHERE id = m FOR UPDATE;
  SELECT * INTO pos FROM member_position(m);
  IF pos.withdrawable_kobo IS NULL THEN
    PERFORM auth_refuse('account_floor_unset', 'this society has not set its account floor');
  END IF;
  IF p_amount > pos.withdrawable_kobo THEN
    PERFORM auth_refuse('project_commit_within_withdrawable', format('%s kobo against %s they may withdraw: savings %s, held for guarantees %s, floor %s, already authorised %s',
                        p_amount, pos.withdrawable_kobo, pos.savings_kobo, pos.held_kobo, pos.floor_kobo, pos.open_holds_kobo));
  END IF;
  INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, project_id, act_id)
    VALUES (pr.society_id, 'project_funding', lagos_today(), a.actor_user_id, NULL, 'Member, committing savings to a project', pr.id, a.id)
    RETURNING id INTO e;
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, id, p_amount, m FROM accounts WHERE society_id = pr.society_id AND role = 'member_savings';
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, id, -p_amount, m FROM accounts WHERE society_id = pr.society_id AND role = 'member_project';
  RETURN e;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION project_commit(UUID, UUID, BIGINT) FROM PUBLIC;

CREATE OR REPLACE FUNCTION project_refund_expired(p_society UUID DEFAULT NULL) RETURNS INT
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  pr  projects%ROWTYPE;
  r   UUID;
  mm  RECORD;
  e   UUID;
  n   INT := 0;
BEGIN
  FOR pr IN SELECT * FROM projects p
             WHERE p.deadline < lagos_today()
               AND (p_society IS NULL OR p.society_id = p_society)
               AND NOT EXISTS (SELECT 1 FROM project_refunds f WHERE f.project_id = p.id)
               AND project_committed_kobo(p.id) < p.target_kobo
               AND NOT project_payout_open(p.id)
             ORDER BY p.deadline, p.id
             FOR UPDATE SKIP LOCKED LOOP
    INSERT INTO project_refunds (project_id, members, refunded_kobo)
      SELECT pr.id, count(*) FILTER (WHERE k > 0), coalesce(sum(k) FILTER (WHERE k > 0), 0)
        FROM (SELECT project_member_kobo(pr.id, x.member_id) AS k
                FROM (SELECT DISTINCT l.member_id FROM ledger_lines l JOIN ledger_entries le ON le.id = l.entry_id
                       WHERE le.project_id = pr.id AND l.member_id IS NOT NULL) x) y
      RETURNING id INTO r;
    FOR mm IN SELECT x.member_id, project_member_kobo(pr.id, x.member_id) AS k
                FROM (SELECT DISTINCT l.member_id FROM ledger_lines l JOIN ledger_entries le ON le.id = l.entry_id
                       WHERE le.project_id = pr.id AND l.member_id IS NOT NULL) x
               ORDER BY x.member_id LOOP
      CONTINUE WHEN mm.k <= 0;
      INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, project_id, project_refund_id)
        VALUES (pr.society_id, 'project_funding', lagos_today(), NULL, NULL, 'Refund: the project''s deadline passed before it was funded', pr.id, r)
        RETURNING id INTO e;
      INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
        SELECT e, id, mm.k, mm.member_id FROM accounts WHERE society_id = pr.society_id AND role = 'member_project';
      INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
        SELECT e, id, -mm.k, mm.member_id FROM accounts WHERE society_id = pr.society_id AND role = 'member_savings';
    END LOOP;
    n := n + 1;
  END LOOP;
  RETURN n;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION project_refund_expired(UUID) FROM PUBLIC;

-- A project's payout has no one member to tell: the paid-out notice (0058)
-- is for a member's own withdrawal only.
CREATE OR REPLACE FUNCTION money_notice_on_payout() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NEW.result = 'paid' THEN
    INSERT INTO money_notices (kind, member_id, amount_kobo, transfer_outcome_id)
    SELECT 'money_out', h.member_id, coalesce(e.amount_kobo, t.amount_kobo), NEW.id
      FROM vfd_transfers t JOIN withdrawal_holds h ON h.id = t.hold_id
      JOIN vfd_transfer_events e ON e.id = NEW.evidence_id
     WHERE t.id = NEW.transfer_id AND h.member_id IS NOT NULL;
  END IF;
  RETURN NULL;
END $$ LANGUAGE plpgsql;

COMMIT;
