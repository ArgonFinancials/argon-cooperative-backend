-- =============================================================================
-- ARGON — 0056: MONEY INTO A MEMBER'S OWN ACCOUNT IS THEIR SAVINGS (2026-12-05)
--
-- Written against test/tier1/tier1_0056_test.go; mutation-tested with
-- test/tier1/mutants_0056. LEDGER_CONTRACT §12: the reviewer's decision of
-- 2026-12-01 ("a deposit into it is theirs, no claim; their balance is
-- Argon's record") and of 2026-12-05 (that balance IS their savings: a
-- deposit is posted at once as their contribution; no separate wallet).
--
--   · AN INFLOW may now land in a member's own VFD account, of the society it
--     is recorded for (0029 allowed the society's account only). Any other
--     account is still refused.
--   · IT IS POSTED AT ONCE as the member's contribution (the system's
--     posting, as a confirmed claim's: contribution_post_inflow, how
--     'deposit'), no claim, no officer.
--   · EXCEPT ARGON'S OWN MONEY: an inflow from Argon's VFD pool or from any
--     society's account is never credited as savings (it would credit money
--     the books already hold); it waits for an officer, said so on
--     wallet_exceptions.
--   · A CLAIM never matches money into a member's account: claims are for
--     payments into the society's account.
-- =============================================================================

BEGIN;

ALTER TABLE vfd_inflow_postings DROP CONSTRAINT vfd_inflow_postings_how_check;
ALTER TABLE vfd_inflow_postings ADD CONSTRAINT vfd_inflow_postings_how_check CHECK (how IN ('claim', 'own_account', 'officers', 'deposit'));

-- ---- where an inflow may land: the society's account, or its member's own ----
CREATE OR REPLACE FUNCTION vfd_inflow_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM vfd_accounts WHERE society_id = NEW.society_id AND account_number = NEW.account_number) THEN
    PERFORM auth_refuse('vfd_inflow_to_society_account', 'an inflow is money arriving in the society''s own VFD account or one of its members'' own: this is not it');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

-- ---- a deposit is the member's savings, at once ----
CREATE OR REPLACE FUNCTION vfd_inflow_recorded() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  m UUID;
BEGIN
  SELECT member_id INTO m FROM vfd_accounts
   WHERE account_number = NEW.account_number AND society_id = NEW.society_id AND member_id IS NOT NULL;
  IF m IS NOT NULL THEN
    -- Argon's own money (the pool, a society's account) is never a deposit.
    IF NEW.originator_account IS NOT NULL
       AND (EXISTS (SELECT 1 FROM vfd_pool WHERE account_number = NEW.originator_account)
            OR EXISTS (SELECT 1 FROM vfd_accounts WHERE account_number = NEW.originator_account AND member_id IS NULL)) THEN
      RETURN NULL;   -- waits for an officer (wallet_exceptions)
    END IF;
    PERFORM contribution_post_inflow(NEW.id, m, NULL, 'deposit');
    RETURN NULL;
  END IF;
  -- Into the society's account (0032's, unchanged).
  SELECT member_id INTO m FROM vfd_accounts
   WHERE account_number = NEW.originator_account AND society_id = NEW.society_id AND member_id IS NOT NULL;
  IF m IS NOT NULL THEN
    PERFORM contribution_post_inflow(NEW.id, m, NULL, 'own_account');
    RETURN NULL;
  END IF;
  PERFORM contribution_match(NEW.society_id, NEW.session_id);
  RETURN NULL;
END $$ LANGUAGE plpgsql;

-- ---- a claim is for the society's account (0033's match, member accounts left out) ----
CREATE OR REPLACE FUNCTION contribution_match(p_society UUID, p_session TEXT) RETURNS VOID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  i       vfd_inflows%ROWTYPE;
  c       contribution_claims%ROWTYPE;
  n       INT;
BEGIN
  IF p_session IS NULL THEN
    RETURN;
  END IF;
  SELECT count(*) INTO n FROM vfd_inflows WHERE society_id = p_society AND session_id = p_session;
  IF n <> 1 THEN
    RETURN;   -- no payment yet, or two with one session: a person's to decide
  END IF;
  SELECT * INTO i FROM vfd_inflows WHERE society_id = p_society AND session_id = p_session;
  IF EXISTS (SELECT 1 FROM vfd_accounts WHERE account_number = i.account_number AND member_id IS NOT NULL) THEN
    RETURN;   -- into a member's own account: never a claim's
  END IF;
  -- One match at a time per payment: a second claim waits here, then sees the first's posting.
  PERFORM 1 FROM vfd_inflows WHERE id = i.id FOR UPDATE;
  IF EXISTS (SELECT 1 FROM vfd_inflow_postings WHERE inflow_id = i.id) THEN
    RETURN;
  END IF;
  SELECT count(DISTINCT member_id) INTO n FROM contribution_claims WHERE society_id = p_society AND session_id = p_session AND NOT claim_declined(id);
  IF n <> 1 THEN
    RETURN;   -- nobody's claim yet, or two members': never a guess
  END IF;
  SELECT * INTO c FROM contribution_claims WHERE society_id = p_society AND session_id = p_session AND NOT claim_declined(id);
  IF c.amount_kobo <> i.amount_kobo THEN
    RETURN;
  END IF;
  PERFORM contribution_post_inflow(i.id, c.member_id, c.id, 'claim');
END $$ LANGUAGE plpgsql;

-- ---- what a person must act on (0048's view; member accounts named) ----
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
    FROM withdrawal_holds h JOIN credential_acts a ON a.id = h.act_id AND a.kind = 'approval_signature'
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
