-- =============================================================================
-- ARGON — 0063: A MEMBER MOVES THEIR WALLET TO THEIR BANK (2026-12-07)
--
-- Written against test/tier1/tier1_0063_test.go; mutation-tested with
-- test/tier1/mutants_0063. The reviewer's decisions of 2026-12-01 ("moving it
-- to their own bank is the member's own act on their phone, with VFD's name
-- check") and 2026-12-07 (the loan in the wallet, "and they can move it out").
--
--   · THE MEMBER'S OWN ACT. A hold resting on their own wallet_withdrawal
--     step-up, in its transaction, answering no request, in their own
--     society. No signatory: the loan was approved when it was paid in (and
--     only a society on VFD pays into a wallet, 0062; 0048 sends nothing
--     for one that is not).
--   · §10, WITHIN ITS REACH: the member authorises a payout they benefit
--     from, which 0015 refuses for savings. Here it is the rule: the money
--     is already theirs, and it goes only to their own bank account, its
--     name checked (0040). Nobody else may move it.
--   · WITHIN THE WALLET. The amount and its charges (the withdrawal series,
--     as a savings withdrawal's) never more than the wallet holds less what is
--     already on its way out.
--   · NOT SAVINGS. A wallet's hold never counts against what may be
--     withdrawn from savings (member_position), and VFD's confirmation debits
--     the wallet, not savings.
--   · AS EVERY PAYOUT. 0040's bank details and name check, the worker's send
--     from the pool, VFD's outcome, the money-out notice (0058), the
--     exceptions screen: unchanged, now for the wallet's holds too.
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
  'loan_application', 'loan_prepayment', 'wallet_withdrawal'));
ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment',
  'society_founding', 'founding_officer', 'society_setting', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal'));

ALTER TABLE withdrawal_holds ALTER COLUMN request_id DROP NOT NULL;

-- What a wallet may still pay out: its balance less its holds not yet
-- released or paid (each with its charges).
CREATE FUNCTION member_wallet_free_kobo(p_member UUID) RETURNS BIGINT
SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT (member_wallet_kobo(p_member) - coalesce((
    SELECT sum(h.amount_kobo + h.partner_fee_kobo + h.vat_kobo + h.statutory_levy_kobo + h.argon_margin_kobo)
      FROM withdrawal_holds h
     WHERE h.member_id = p_member AND h.request_id IS NULL
       AND NOT EXISTS (SELECT 1 FROM withdrawal_hold_releases rl WHERE rl.hold_id = h.id)
       AND NOT EXISTS (SELECT 1 FROM ledger_entries le WHERE le.hold_id = h.id)), 0))::bigint;
$$ LANGUAGE sql STABLE;

-- ---- the hold: the wallet's branch first (0028's, otherwise unchanged) ----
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

-- ---- savings: a wallet's holds are not counted (0018's, otherwise unchanged) ----
CREATE OR REPLACE FUNCTION member_position(p_member UUID)
RETURNS TABLE (savings_kobo BIGINT, held_kobo BIGINT, floor_kobo BIGINT, open_holds_kobo BIGINT, withdrawable_kobo BIGINT)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  WITH s AS (SELECT coalesce(-sum(l.amount_kobo), 0)::bigint AS v FROM ledger_lines l JOIN accounts ac ON ac.id = l.account_id
              WHERE ac.role = 'member_savings' AND l.member_id = p_member),
       h AS (SELECT (SELECT coalesce(sum(owed_kobo), 0) FROM member_guarantees_held(p_member))::bigint AS v),
       f AS (SELECT so.account_floor_kobo AS v FROM members m JOIN societies so ON so.id = m.society_id WHERE m.id = p_member),
       o AS (SELECT coalesce(sum(h.amount_kobo + h.partner_fee_kobo + h.vat_kobo + h.statutory_levy_kobo + h.argon_margin_kobo), 0)::bigint AS v
               FROM withdrawal_holds h
              WHERE h.member_id = p_member
                AND h.request_id IS NOT NULL   -- 0063: a wallet's holds are the wallet's
                AND NOT EXISTS (SELECT 1 FROM withdrawal_hold_releases rl WHERE rl.hold_id = h.id)
         AND NOT EXISTS (SELECT 1 FROM ledger_entries le WHERE le.hold_id = h.id))
  SELECT s.v, h.v, f.v, o.v, CASE WHEN f.v IS NULL THEN NULL ELSE greatest(s.v - h.v - f.v - o.v, 0) END FROM s, h, f, o
$$;

-- ---- §10: the wallet's member authorises its payout, no one else (0015's, otherwise unchanged) ----
CREATE OR REPLACE FUNCTION hold_not_by_beneficiary() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  -- 0063: a wallet is paid out by its member and no one else (the reviewer,
  -- 2026-12-01): the money is already theirs, paid in on the signatories'
  -- approval; it goes only to their own bank account, its name checked.
  IF EXISTS (SELECT 1 FROM credential_acts WHERE id = NEW.act_id AND kind = 'wallet_withdrawal') THEN
    RETURN NEW;
  END IF;
  IF EXISTS (SELECT 1 FROM members WHERE id = NEW.member_id AND user_id = NEW.actor_user_id) THEN
    PERFORM auth_refuse('authoriser_not_beneficiary', 'nobody authorises a movement they benefit from (LEDGER_CONTRACT §10): this payout comes out of the authoriser''s own savings. Another signatory authorises it');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

-- ---- the bank details and name check, for the wallet's holds too (0040's) ----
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

-- ---- VFD's confirmation debits the wallet (0039's, otherwise unchanged) ----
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

-- ---- a wallet's hold not sent is on the screen too (0056's view) ----
CREATE OR REPLACE VIEW wallet_exceptions AS
  -- No answer from VFD 30 minutes after sending (§13, PROVISIONAL).
  SELECT 'transfer_stuck'::text AS kind, h.society_id, t.id AS subject_id, s.at AS since,
         format('transfer %s: sent %s, VFD has given no definitive answer', t.reference, s.at) AS detail
    FROM vfd_transfers t JOIN withdrawal_holds h ON h.id = t.hold_id
    JOIN vfd_transfer_events s ON s.transfer_id = t.id AND s.kind = 'sent'
   WHERE NOT EXISTS (SELECT 1 FROM vfd_transfer_outcomes o WHERE o.transfer_id = t.id)
     AND s.at < now() - interval '30 minutes'
  UNION ALL
  -- VFD answered something other than 00/00 or 108 (§1.6: 91, 25, 99, ...): it
  -- may have created and sent the transfer. Held, never released by the
  -- system; a person asks VFD to confirm a reversal (0039).
  SELECT 'transfer_needs_vfd', h.society_id, t.id, ev.at,
         format('transfer %s: VFD answered status %s, transaction status %s. VFD may have created and sent it: the money stays held until VFD confirms a reversal, and is never released automatically', t.reference, coalesce(ev.code, 'none'), coalesce(ev.txn_status, 'none'))
    FROM vfd_transfers t JOIN withdrawal_holds h ON h.id = t.hold_id
    JOIN LATERAL (SELECT * FROM vfd_transfer_events e WHERE e.transfer_id = t.id AND e.kind = 'requeried' ORDER BY e.at DESC, e.id::text DESC LIMIT 1) ev ON true
   WHERE ev.result = 'pending'
     AND NOT EXISTS (SELECT 1 FROM vfd_transfer_outcomes o WHERE o.transfer_id = t.id)
  UNION ALL
  -- Failed, and not yet sent again (one signatory's action sends it again, §13).
  SELECT 'transfer_failed', h.society_id, t.id, o.at,
         format('transfer %s failed; the hold was released; a signatory may send it again', t.reference)
    FROM vfd_transfer_outcomes o JOIN vfd_transfers t ON t.id = o.transfer_id JOIN withdrawal_holds h ON h.id = t.hold_id
   WHERE o.result = 'failed'
     AND NOT EXISTS (SELECT 1 FROM withdrawal_holds h2 WHERE h2.request_id = h.request_id AND h2.held_at > h.held_at)
  UNION ALL
  -- A hold the last signature placed that has not gone out (no VFD account,
  -- VFD not confirming the member's account, the worker not running).
  SELECT 'hold_not_sent', h.society_id, h.id, h.held_at,
         CASE WHEN NOT EXISTS (SELECT 1 FROM vfd_accounts va WHERE va.society_id = h.society_id AND va.member_id IS NULL)
              THEN format('hold %s: approved, and WAITING: this society''s VFD account is not recorded, so nothing is paid until it is (the operator records it, 48-society-vfd-account.sh)', h.id)
              ELSE format('hold %s: approved, no transfer sent', h.id) END
    FROM withdrawal_holds h JOIN credential_acts a ON a.id = h.act_id AND a.kind IN ('approval_signature', 'wallet_withdrawal')
   WHERE NOT EXISTS (SELECT 1 FROM vfd_transfers t WHERE t.hold_id = h.id)
     AND NOT EXISTS (SELECT 1 FROM withdrawal_hold_releases rl WHERE rl.hold_id = h.id)
     AND NOT EXISTS (SELECT 1 FROM ledger_entries e WHERE e.hold_id = h.id)
     -- Waiting for the society's account is said at once (0048): no minute
     -- of the worker's will change it.
     AND (h.held_at < now() - interval '10 minutes'
          OR NOT EXISTS (SELECT 1 FROM vfd_accounts va WHERE va.society_id = h.society_id AND va.member_id IS NULL))
  UNION ALL
  -- A notification VFD sent that is not confirmed, ten minutes on.
  -- 0056: a notification for a member's own account is their society's too.
  SELECT 'notification_unconfirmed', (SELECT a.society_id FROM vfd_accounts a WHERE a.account_number = n.account_number ORDER BY a.member_id NULLS FIRST LIMIT 1),
         n.id, n.received_at,
         format('notification %s (reference %s): %s', n.id, coalesce(n.reference, 'none'),
                coalesce((SELECT at.result || ': ' || coalesce(at.detail, '') FROM vfd_notification_attempts at WHERE at.notification_id = n.id ORDER BY at.at DESC LIMIT 1), 'never attempted'))
    FROM vfd_notifications n
   WHERE n.kind = 'inflow'
     AND NOT EXISTS (SELECT 1 FROM vfd_notification_attempts at WHERE at.notification_id = n.id AND at.result IN ('confirmed', 'duplicate'))
     AND n.received_at < now() - interval '10 minutes'
  UNION ALL
  -- Money arrived and nobody has claimed it (§12: it waits for an officer).
  -- 0056: into a member's own account it was not credited because it came
  -- from Argon's own money (the pool, or a society's account): said so.
  SELECT 'inflow_unclaimed', i.society_id, i.id, i.confirmed_at,
         CASE WHEN own.member_id IS NOT NULL
              THEN format('%s kobo arrived in member %s''s own account (VFD reference %s) from %s, Argon''s own money (the pool or a society''s account): not credited as their savings; an officer decides', i.amount_kobo, own.member_id, i.vfd_reference, coalesce(i.originator_name, 'an unnamed sender'))
              ELSE format('%s kobo arrived (VFD reference %s) from %s: nobody has claimed it', i.amount_kobo, i.vfd_reference, coalesce(i.originator_name, 'an unnamed sender')) END
    FROM vfd_inflows i
    LEFT JOIN vfd_accounts own ON own.account_number = i.account_number AND own.member_id IS NOT NULL
   WHERE NOT EXISTS (SELECT 1 FROM vfd_inflow_postings p WHERE p.inflow_id = i.id)
  UNION ALL
  -- Two members claim one payment, or a payment credited to one is claimed by
  -- another: nobody is credited on a guess (§12); a person decides.
  SELECT 'claim_contested', s.society_id, s.claim_id, s.claimed_at,
         format('claim by member %s: %s kobo, session %s, is contested: another member claims the same payment, or it was credited to them', s.member_id, s.amount_kobo, s.session_id)
    FROM contribution_claim_states s WHERE s.state = 'contested'
  UNION ALL
  -- What arrived is not what was claimed.
  SELECT 'claim_amount_differs', s.society_id, s.claim_id, s.claimed_at,
         format('claim by member %s: %s kobo claimed, session %s; VFD confirmed a different amount', s.member_id, s.amount_kobo, s.session_id)
    FROM contribution_claim_states s WHERE s.state = 'amount_differs'
  UNION ALL
  -- A claim VFD has not confirmed a day on (claim_wait_window, PROVISIONAL).
  SELECT 'claim_unconfirmed', s.society_id, s.claim_id, s.claimed_at,
         format('claim by member %s: %s kobo, session %s, made %s: VFD has confirmed no such payment into the society''s account', s.member_id, s.amount_kobo, s.session_id, s.claimed_at)
    FROM contribution_claim_states s WHERE s.state = 'waiting' AND s.claimed_at < now() - claim_wait_window()
  UNION ALL
  -- One officer proposed; a second must confirm or reject it.
  SELECT 'resolution_awaiting_confirmation', r.society_id, r.id, r.proposed_at,
         format('%s proposed by an officer: %s. A second officer confirms or rejects it', CASE r.decision WHEN 'credit' THEN format('crediting payment %s to member %s', r.inflow_id, r.member_id) ELSE format('declining claim %s', r.claim_id) END, r.reason)
    FROM payment_resolutions r JOIN payment_resolutions_open o ON o.resolution_id = r.id
  UNION ALL
  -- The latest reconciliation of an account that could not run.
  SELECT 'reconciliation_not_run', (SELECT a.society_id FROM vfd_accounts a WHERE a.account_number = r.account_number AND a.member_id IS NULL),
         r.id, r.ran_at, r.detail
    FROM vfd_reconciliation_runs r
   WHERE r.outcome = 'could_not_run'
     AND NOT EXISTS (SELECT 1 FROM vfd_reconciliation_runs r2 WHERE r2.account_number = r.account_number AND r2.ran_at > r.ran_at);

COMMIT;
