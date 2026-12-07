-- =============================================================================
-- ARGON — 0062: A LOAN IS PAID INTO THE BORROWER'S WALLET (2026-12-07)
--
-- Written against test/tier1/tier1_0062_test.go; mutation-tested with
-- test/tier1/mutants_0062. The reviewer's decisions:
--   · 2026-12-07: a loan is paid into the member's own account, by a rule of
--     its own, so that it is never counted as savings; and they can move it
--     out.
--   · 2026-12-01 (LEDGER_CONTRACT, "THE PAYOUT ... LANDS IN THE MEMBER'S
--     WALLET"): money paid to a member lands in their wallet, a balance that
--     is Argon's record, the money in the pool. The last signature credits it
--     at once, a ledger move with no VFD call (a transfer into a member's VFD
--     sub-account is swept back into the pool: it would say "paid" while the
--     money never moved). Moving it to their own bank is the member's own act
--     (0063).
--
--   · THE LAST SIGNATURE PAYS. The signature that makes a loan's disbursement
--     request approved, in a society on VFD, posts the disbursement in its
--     own transaction: the borrower's loan debited by the principal, their
--     wallet (2201, member_wallet, a liability) credited by it. Its actor is
--     the last signatory, its act their signature. Every rule a disbursement
--     already meets (approved, guaranteed, once, exactly the principal: 0008)
--     still holds: one that fails refuses the signature with it.
--   · NOT SAVINGS. The wallet is its own account: member_position, what may
--     be withdrawn and what 0060 takes on a due date never read it.
--   · A SOCIETY NOT ON VFD is as before: an officer records how the cash went.
-- =============================================================================

BEGIN;

-- Every society has its member wallets account (the standard chart's 2201
-- since 0023; written here for those founded before it).
INSERT INTO accounts (society_id, code, name, kind, role)
  SELECT s.id, '2201', 'Member wallets', 'liability', 'member_wallet' FROM societies s
   WHERE NOT EXISTS (SELECT 1 FROM accounts a WHERE a.society_id = s.id AND a.role = 'member_wallet')
     AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.society_id = s.id AND a.code = '2201');

-- What a member's wallet holds: the credits less the debits on their lines.
CREATE FUNCTION member_wallet_kobo(p_member UUID) RETURNS BIGINT
SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT (-coalesce(sum(l.amount_kobo), 0))::bigint
    FROM ledger_lines l JOIN accounts a ON a.id = l.account_id
   WHERE l.member_id = p_member AND a.role = 'member_wallet';
$$ LANGUAGE sql STABLE;

-- ---- the last signature pays --------------------------------------------------------
CREATE FUNCTION loan_paid_at_last_signature() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r       approval_requests%ROWTYPE;
  l       loans%ROWTYPE;
  who     UUID;
  wallet  UUID;
  loan_ac UUID;
  e       UUID;
BEGIN
  SELECT * INTO r FROM approval_requests WHERE id = NEW.request_id;
  IF r.kind IS DISTINCT FROM 'loan_disbursement' OR r.loan_id IS NULL THEN
    RETURN NULL;
  END IF;
  IF NOT society_on_vfd(r.society_id) THEN
    RETURN NULL;   -- an officer records how the cash went (0008)
  END IF;
  IF approval_status(r.id) <> 'approved' THEN
    RETURN NULL;   -- not yet the last signature
  END IF;
  SELECT * INTO l FROM loans WHERE id = r.loan_id;
  SELECT actor_user_id INTO who FROM credential_acts WHERE id = NEW.act_id;
  SELECT id INTO wallet FROM accounts WHERE society_id = r.society_id AND role = 'member_wallet';
  SELECT id INTO loan_ac FROM accounts WHERE society_id = r.society_id AND role = 'member_loan';
  IF wallet IS NULL OR loan_ac IS NULL THEN
    PERFORM auth_refuse('loan_wallet_accounts', 'this society''s chart has no member wallets (2201) or member loans account: the loan cannot be paid until it does');
  END IF;
  INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, loan_id, act_id)
    VALUES (r.society_id, 'loan_disbursement', (auth_now() AT TIME ZONE 'Africa/Lagos')::date, who, NEW.post_at_signing,
            'Signatory, the last signature: paid into the borrower''s wallet', l.id, NEW.act_id)
    RETURNING id INTO e;
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id) VALUES (e, loan_ac, l.principal_kobo, l.member_id);
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id) VALUES (e, wallet, -l.principal_kobo, l.member_id);
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER signatory_approvals_pay_loan AFTER INSERT ON signatory_approvals
  FOR EACH ROW EXECUTE FUNCTION loan_paid_at_last_signature();

COMMIT;
