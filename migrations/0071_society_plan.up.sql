-- =============================================================================
-- 0071 — TWO PLANS: A SOCIETY ON ARGON'S WALLET, OR ON ITS OWN BANK
--
-- The user, 2026-12-12: some societies keep their money in a bank they already
-- use and will not move it. Each society is on one of two plans, chosen by
-- Argon staff at onboarding: 'wallet' (VFD accounts, as until now) or
-- 'own_bank' (no VFD account at all; the executives record what moves through
-- the society's own bank). Every existing society is on 'wallet'.
--
-- LEDGER_CONTRACT §10, checked before building: a plan only refuses; it never
-- moves money.
--   · A SOCIETY on its own bank has no VFD account, its own or a member's
--     (society_plan_own_bank), and its members do not ask for one;
--   · A SOCIETY with a VFD account, or a member's request for one, stays on
--     the wallet (society_plan_has_wallet): its money is in Argon's pool;
--   · ITS OWN BANK's details (bank, 10-digit account number, account name)
--     are kept on the own-bank plan only, and the account number is a NUBAN;
--   · THE PLAN is set by the operator or assigned staff on their PIN, with a
--     reason, logged; staff acts record it.
--   · AN APPROVED payout in an own-bank society says to pay it from the
--     society's bank and record it (wallet_exceptions), not that it waits for
--     a VFD account that will never come.
--
-- Tests: test/tier1/tier1_0071_test.go (suite 0071).
-- =============================================================================
BEGIN;

ALTER TABLE societies ADD COLUMN plan TEXT NOT NULL DEFAULT 'wallet' CONSTRAINT society_plan_known CHECK (plan IN ('wallet', 'own_bank'));
ALTER TABLE societies ADD COLUMN own_bank_name TEXT;
ALTER TABLE societies ADD COLUMN own_bank_account_number TEXT CONSTRAINT own_bank_account_nuban CHECK (own_bank_account_number ~ '^[0-9]{10}$');
ALTER TABLE societies ADD COLUMN own_bank_account_name TEXT;
ALTER TABLE societies ADD CONSTRAINT own_bank_details_on_own_bank CHECK (plan = 'own_bank'
  OR (own_bank_name IS NULL AND own_bank_account_number IS NULL AND own_bank_account_name IS NULL));

CREATE FUNCTION operator_set_society_plan(p_society UUID, p_plan TEXT, p_bank TEXT, p_number TEXT, p_name TEXT,
    p_operator TEXT, p_login TEXT, p_reason TEXT) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  s   societies%ROWTYPE;
  nw  TEXT;
BEGIN
  IF p_operator IS NULL OR btrim(p_operator) = '' THEN PERFORM auth_refuse('operator_names_themselves', 'an operator names themselves: someone with shell access is not attribution'); END IF;
  IF p_login IS NULL OR btrim(p_login) = '' THEN PERFORM auth_refuse('operator_login_recorded', 'the server login that ran this is recorded beside the operator'); END IF;
  IF p_reason IS NULL OR btrim(p_reason) = '' THEN PERFORM auth_refuse('operator_gives_reason', 'a change to a society''s plan says why'); END IF;
  SELECT * INTO s FROM societies WHERE id = p_society FOR UPDATE;   -- one plan decision at a time
  IF NOT FOUND THEN PERFORM auth_refuse('society_known', 'no such society'); END IF;
  IF p_plan IS NULL OR p_plan NOT IN ('wallet', 'own_bank') THEN
    PERFORM auth_refuse('society_plan_known', 'a society is on the wallet or on its own bank');
  END IF;
  IF p_plan = 'own_bank' THEN
    IF EXISTS (SELECT 1 FROM vfd_accounts WHERE society_id = p_society)
       OR EXISTS (SELECT 1 FROM account_openings o JOIN members m ON m.id = o.member_id WHERE m.society_id = p_society) THEN
      PERFORM auth_refuse('society_plan_has_wallet', 'this society has VFD accounts, or a member has asked for one: its money is in Argon''s pool, so it stays on the wallet');
    END IF;
    IF p_bank IS NULL OR btrim(p_bank) = '' OR p_name IS NULL OR btrim(p_name) = '' OR p_number IS NULL THEN
      PERFORM auth_refuse('society_plan_bank_details', 'a society on its own bank names the bank, the account number and the account''s name');
    END IF;
    IF p_number !~ '^[0-9]{10}$' THEN
      PERFORM auth_refuse('society_plan_bank_number', 'a Nigerian bank account number is 10 digits');
    END IF;
    UPDATE societies SET plan = 'own_bank', own_bank_name = btrim(p_bank), own_bank_account_number = p_number,
           own_bank_account_name = btrim(p_name) WHERE id = p_society;
    nw := format('own_bank: %s %s (%s)', btrim(p_bank), p_number, btrim(p_name));
  ELSE
    UPDATE societies SET plan = 'wallet', own_bank_name = NULL, own_bank_account_number = NULL, own_bank_account_name = NULL WHERE id = p_society;
    nw := 'wallet';
  END IF;
  INSERT INTO society_settings_log (society_id, setting, old_value, new_value, operator_name, server_login, reason)
    VALUES (p_society, 'plan',
            CASE WHEN s.plan = 'own_bank' THEN format('own_bank: %s %s (%s)', s.own_bank_name, s.own_bank_account_number, s.own_bank_account_name) ELSE s.plan END,
            nw, p_operator, p_login, p_reason);
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION operator_set_society_plan(UUID, TEXT, TEXT, TEXT, TEXT, TEXT, TEXT, TEXT) FROM PUBLIC;

CREATE FUNCTION staff_set_society_plan(p_staff UUID, p_proof UUID, p_society UUID, p_plan TEXT, p_bank TEXT, p_number TEXT, p_name TEXT, p_reason TEXT)
  RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM staff_may_act(p_staff, p_society);
  PERFORM staff_proof_spend(p_proof, p_staff, 'society_setting');
  PERFORM operator_set_society_plan(p_society, p_plan, p_bank, p_number, p_name, staff_as_operator(p_staff), staff_as_login(p_staff), p_reason);
  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (p_staff, p_society, 'setting', 'plan = ' || p_plan, p_reason);
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION staff_set_society_plan(UUID, UUID, UUID, TEXT, TEXT, TEXT, TEXT, TEXT) FROM PUBLIC;

-- No VFD account in a society on its own bank: neither its own nor a member's,
-- nor a member's request for one (the worker would send their BVN to VFD).
CREATE FUNCTION society_plan_allows_vfd() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE soc UUID;
BEGIN
  soc := coalesce(NEW.society_id, (SELECT society_id FROM members WHERE id = NEW.member_id));
  IF (SELECT plan FROM societies WHERE id = soc FOR SHARE) = 'own_bank' THEN
    PERFORM auth_refuse('society_plan_own_bank', 'this society keeps its money in its own bank: it has no VFD accounts');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER vfd_accounts_plan BEFORE INSERT ON vfd_accounts FOR EACH ROW EXECUTE FUNCTION society_plan_allows_vfd();
CREATE TRIGGER account_openings_plan BEFORE INSERT ON account_openings FOR EACH ROW EXECUTE FUNCTION society_plan_allows_vfd();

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
         CASE WHEN (SELECT plan FROM societies WHERE id = h.society_id) = 'own_bank'
              THEN format('hold %s: approved; this society keeps its money in its own bank: pay the member from it and record the payout', h.id)
              WHEN NOT EXISTS (SELECT 1 FROM vfd_accounts va WHERE va.society_id = h.society_id AND va.member_id IS NULL)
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
