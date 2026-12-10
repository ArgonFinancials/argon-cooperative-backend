BEGIN;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM project_payees) OR EXISTS (SELECT 1 FROM approval_requests WHERE project_id IS NOT NULL) THEN
    RAISE EXCEPTION 'refusing to roll back 0067: project payees or payouts are recorded';
  END IF;
END $$;
DROP TRIGGER signatory_approvals_project_hold ON signatory_approvals;
DROP FUNCTION project_hold_at_last_signature();
DROP TRIGGER signatory_approvals_payee_setter ON signatory_approvals;
DROP FUNCTION signature_not_payee_setter();
DROP FUNCTION project_request_payout(UUID, UUID);
DROP TRIGGER approval_requests_project ON approval_requests;
DROP FUNCTION project_request_admissible();
DROP TRIGGER withdrawal_holds_a_project ON withdrawal_holds;
DROP FUNCTION project_hold_admissible();
-- withdrawal_hold_admissible, as 0063_wallet_out.up.sql left it
CREATE OR REPLACE FUNCTION withdrawal_hold_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r        approval_requests%ROWTYPE;
  a        RECORD;
  q        RECORD;
  p        RECORD;
BEGIN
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
    -- An authorisation (0012), or the signature that reached quorum on THIS
    -- request, in this transaction (§13: the last approval pays).
    IF a.kind = 'approval_signature' THEN
      IF NOT EXISTS (SELECT 1 FROM signatory_approvals sa WHERE sa.act_id = NEW.act_id AND sa.request_id = NEW.request_id) THEN
        PERFORM auth_refuse('hold_rests_on_this_requests_signature', 'a hold rests on a signature on its own request, not another''s');
      END IF;
    ELSIF a.kind IS DISTINCT FROM 'withdrawal_authorisation' THEN PERFORM auth_refuse('hold_act_kind', format('a hold rests on a withdrawal_authorisation act or the last signature, not %s', a.kind)); END IF;
    IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN PERFORM auth_refuse('hold_act_same_transaction', 'the act and the hold are one event: the act is written in the hold''s transaction'); END IF;
  END IF;
  SELECT * INTO r FROM approval_requests WHERE id = NEW.request_id FOR UPDATE;   -- one authorisation at a time per request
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
  PERFORM 1 FROM members WHERE id = NEW.member_id FOR UPDATE;   -- one authorisation at a time per member
  SELECT * INTO p FROM member_position(NEW.member_id);              -- the one arithmetic (0018)
  IF p.floor_kobo IS NULL THEN
    PERFORM auth_refuse('account_floor_unset', 'this society has not set its account floor');
  END IF;
  IF NEW.amount_kobo + q.partner_fee_kobo + q.vat_kobo + q.statutory_levy_kobo + q.argon_margin_kobo > p.withdrawable_kobo THEN
    PERFORM auth_refuse('withdrawal_within_withdrawable', format('%s kobo out (the amount and its charges) against %s withdrawable: savings %s, held for guarantees %s, floor %s, already authorised %s', NEW.amount_kobo + q.partner_fee_kobo + q.vat_kobo + q.statutory_levy_kobo + q.argon_margin_kobo, p.withdrawable_kobo, p.savings_kobo, p.held_kobo, p.floor_kobo, p.open_holds_kobo));
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

-- withdrawal_hold_bank, as 0063_wallet_out.up.sql left it
CREATE OR REPLACE FUNCTION withdrawal_hold_bank() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  b RECORD;
BEGIN
  IF NOT EXISTS (SELECT 1 FROM credential_acts WHERE id = NEW.act_id AND kind IN ('approval_signature', 'wallet_withdrawal')) THEN
    RETURN NEW;   -- an officer's authorisation (0012): the officers pay it by hand
  END IF;
  IF NOT society_on_vfd(NEW.society_id) THEN
    RETURN NEW;   -- a society not on VFD: no system payout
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
  -- Whoever set the details never signs (signature_not_bank_setter, below):
  -- the last signature is checked as it is written, with this hold.
  RETURN NEW;
END $$ LANGUAGE plpgsql;

-- vfd_transfer_to_bank, as 0040_member_bank_accounts.up.sql left it
CREATE OR REPLACE FUNCTION vfd_transfer_to_bank() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM member_bank_current b JOIN withdrawal_holds h ON h.member_id = b.member_id
                  WHERE h.id = NEW.hold_id AND b.account_number = NEW.to_account AND b.bank_code = NEW.to_bank AND b.name_settled) THEN
    PERFORM auth_refuse('vfd_transfer_to_members_bank', 'a payout goes into the member''s own bank account, as their current bank details name it, its name settled (0040)');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

-- vfd_entry_admissible, as 0032_contribution_claims.up.sql left it
CREATE OR REPLACE FUNCTION vfd_entry_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  o vfd_transfer_outcomes%ROWTYPE;
  t vfd_transfers%ROWTYPE;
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
    IF o.result IS DISTINCT FROM 'paid' OR NEW.kind <> 'withdrawal_out' OR NEW.hold_id IS DISTINCT FROM t.hold_id OR NEW.payout_reference IS DISTINCT FROM t.reference THEN
      PERFORM auth_refuse('vfd_payout_is_the_outcomes', 'an entry naming VFD''s outcome is that outcome''s payout: paid, on its hold, under its reference');
    END IF;
  ELSIF NEW.hold_id IS NOT NULL AND EXISTS (SELECT 1 FROM vfd_transfers WHERE hold_id = NEW.hold_id) THEN
    PERFORM auth_refuse('payout_at_vfd_by_system', 'this hold''s transfer is at VFD: the system records its payout on VFD''s confirmation, not a person');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

-- vfd_outcome_recorded, as 0063_wallet_out.up.sql left it
CREATE OR REPLACE FUNCTION vfd_outcome_recorded() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  t     vfd_transfers%ROWTYPE;
  h     withdrawal_holds%ROWTYPE;
  ev    vfd_transfer_events%ROWTYPE;
  sent  TIMESTAMPTZ;
  e     UUID;
  acct  RECORD;
BEGIN
  -- Paid on the send's 00 (0039): what was sent, the transfer's amount; on a
  -- requery's 00/00: what VFD says it paid.
  SELECT * INTO t FROM vfd_transfers WHERE id = NEW.transfer_id;
  SELECT * INTO h FROM withdrawal_holds WHERE id = t.hold_id;
  SELECT * INTO ev FROM vfd_transfer_events WHERE id = NEW.evidence_id;
  IF NEW.result = 'failed' THEN
    INSERT INTO withdrawal_hold_releases (hold_id, actor_user_id, reason, vfd_outcome_id)
      VALUES (h.id, NULL, format('VFD: the transfer %s failed (%s %s%s)', t.reference, ev.kind, ev.result, coalesce(', code ' || ev.code, '')), NEW.id);
    RETURN NULL;
  END IF;
  SELECT at INTO sent FROM vfd_transfer_events WHERE transfer_id = t.id AND kind = 'sent';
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

-- project_commit, as 0066_projects.up.sql left it
CREATE OR REPLACE FUNCTION project_commit(p_project UUID, p_act UUID, p_amount BIGINT) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  pr   projects%ROWTYPE;
  a    credential_acts%ROWTYPE;
  m    UUID;
  pos  RECORD;
  v_left BIGINT;
  e    UUID;
BEGIN
  SELECT * INTO pr FROM projects WHERE id = p_project FOR UPDATE;   -- one commitment at a time per project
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
  IF pr.deadline < lagos_today() OR EXISTS (SELECT 1 FROM project_refunds WHERE project_id = pr.id) THEN
    PERFORM auth_refuse('project_commit_open', 'this project''s deadline has passed');
  END IF;
  v_left := pr.target_kobo - project_committed_kobo(pr.id);
  IF p_amount > v_left THEN
    PERFORM auth_refuse('project_commit_within_target', format('the project needs %s kobo more; %s is more than that', greatest(v_left, 0), p_amount));
  END IF;
  PERFORM 1 FROM members WHERE id = m FOR UPDATE;                 -- one taking at a time per member, as 0060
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

-- project_refund_expired, as 0066_projects.up.sql left it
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

-- money_notice_on_payout, as 0058_money_notices.up.sql left it
CREATE OR REPLACE FUNCTION money_notice_on_payout() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NEW.result = 'paid' THEN
    INSERT INTO money_notices (kind, member_id, amount_kobo, transfer_outcome_id)
    SELECT 'money_out', h.member_id, coalesce(e.amount_kobo, t.amount_kobo), NEW.id
      FROM vfd_transfers t JOIN withdrawal_holds h ON h.id = t.hold_id
      JOIN vfd_transfer_events e ON e.id = NEW.evidence_id
     WHERE t.id = NEW.transfer_id;
  END IF;
  RETURN NULL;
END $$ LANGUAGE plpgsql;

DROP VIEW project_payee_current;
DROP TABLE project_payee_checks;
DROP FUNCTION project_payee_check_timed();
DROP TABLE project_payees;
DROP FUNCTION project_payee_admissible();
DROP FUNCTION project_payout_open(UUID);
ALTER TABLE withdrawal_holds DROP CONSTRAINT hold_for_member_or_project;
ALTER TABLE withdrawal_holds ALTER COLUMN member_id SET NOT NULL;
ALTER TABLE withdrawal_holds DROP COLUMN project_id;
ALTER TABLE approval_requests DROP CONSTRAINT project_request_names_project;
ALTER TABLE approval_requests DROP COLUMN project_id;
ALTER TABLE credential_acts DROP CONSTRAINT credential_acts_kind_check;
ALTER TABLE credential_acts ADD CONSTRAINT credential_acts_kind_check CHECK (kind IN ('pin_change', 'member_reset',
  'phone_change', 'lock_release', 'signatory_reset_request', 'signatory_phone_request', 'signatory_approval',
  'ledger_batch', 'guarantee', 'guarantee_withdrawal', 'approval_signature', 'approval_rejection',
  'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request', 'enrolment_issue',
  'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account', 'bank_name_confirmation',
  'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal', 'monthly_target', 'contribution_reminder', 'next_of_kin',
  'project_open', 'project_commitment'));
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
  'project_open', 'project_commitment'));
COMMIT;
