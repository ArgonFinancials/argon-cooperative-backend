-- 0062 down: refused once a loan has been paid into a wallet (the money is
-- the member's; taking the rule away would leave it unexplained). The 2201
-- accounts written for older societies stay: the standard chart has them.
BEGIN;
DO $$ BEGIN
  IF EXISTS (SELECT 1 FROM ledger_lines l JOIN accounts a ON a.id = l.account_id WHERE a.role = 'member_wallet') THEN
    RAISE EXCEPTION '0062 down refused: money has been paid into member wallets';
  END IF;
END $$;
DROP TRIGGER signatory_approvals_pay_loan ON signatory_approvals;
DROP FUNCTION loan_paid_at_last_signature();
DROP FUNCTION member_wallet_kobo(UUID);
COMMIT;
