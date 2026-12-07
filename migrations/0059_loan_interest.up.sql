-- =============================================================================
-- 0059 — LOAN INTEREST: A FLAT RATE, SPLIT IN PROPORTION
--
-- Decided by the user, 2026-12-07 (LOAN_SHAPE §2's open decision, answered):
--   - a product's rate is FLAT on the principal, for the whole loan:
--     ₦100,000 at 10% (1,000 bp) over 10 months is ₦10,000 of interest,
--     ₦11,000 a month;
--   - every naira repaid is part principal, part interest, in the loan's own
--     ratio: ₦1,000 of each ₦11,000 is interest, always;
--   - interest posts as its own income line on each repayment (LOAN_SHAPE §2,
--     D-03), to the society's loan-interest income account (4101).
--
-- interest_method_undecided is replaced by the method, as 0008 said it would
-- be. Nothing else about the loan moves: an instalment's amount_kobo is still
-- its PRINCIPAL part, so the schedule still sums to the principal, and what is
-- owed is still the member_loan balance (loan_owed); interest_kobo sits beside
-- it. What a member pays on an instalment is the two together.
--
-- The rules, all at commit:
--   loan_interest_in_proportion  every instalment's interest, cumulatively,
--       is floor(principal so far × I / P), where P is the principal and
--       I = floor(P × rate_bp / 10000). At the last instalment that is I.
--   loan_repaid_in_proportion    across a loan's repayments, the principal
--       repaid is floor(R × P / (P + I)), R being principal and interest
--       repaid together; the rest of R is interest, on 4101.
-- Cumulative floors, not per-payment rounding: the kobo never drift, and the
-- last payment lands on P and I exactly.
--
-- Tests: test/tier1/tier1_0059_test.go (suite 0059).
-- =============================================================================
BEGIN;

-- ---- the rate: a method now, and a sane one ----------------------------------------
ALTER TABLE loan_products DROP CONSTRAINT interest_method_undecided;
ALTER TABLE loan_products ADD CONSTRAINT product_rate_sane CHECK (interest_rate_bp BETWEEN 0 AND 10000);

-- ---- the income account --------------------------------------------------------
ALTER TABLE accounts DROP CONSTRAINT account_role_known;
ALTER TABLE accounts ADD CONSTRAINT account_role_known CHECK (role IN (
  'member_savings', 'member_wallet', 'member_loan', 'bank',
  'charges_partner', 'charges_margin', 'migration_control', 'general', 'loan_loss', 'loan_recovery_income',
  'charges_vat', 'statutory_levy_payable', 'loan_interest_income'));

DO $$
DECLARE
  taken TEXT;
BEGIN
  SELECT string_agg(s.code, ', ') INTO taken FROM accounts a JOIN societies s ON s.id = a.society_id WHERE a.code = '4101';
  IF taken IS NOT NULL THEN
    RAISE EXCEPTION '0059: account 4101 is already used in %. Loan interest income is 4101 in the standard chart; move that account deliberately before applying 0059.', taken;
  END IF;
END $$;
INSERT INTO standard_chart (code, name, kind, role) VALUES ('4101', 'Loan interest', 'income', 'loan_interest_income');
-- Every society founded before today gets the account its founding would now give it.
INSERT INTO accounts (society_id, code, name, kind, role)
  SELECT s.id, '4101', 'Loan interest', 'income', 'loan_interest_income' FROM societies s
   WHERE EXISTS (SELECT 1 FROM accounts a WHERE a.society_id = s.id AND a.role = 'member_loan');

-- ---- the schedule carries interest ------------------------------------------------
ALTER TABLE loan_instalments ADD COLUMN interest_kobo BIGINT NOT NULL DEFAULT 0;

-- I: the loan's whole interest, flat on the principal.
CREATE FUNCTION loan_interest_total(p_loan UUID) RETURNS BIGINT
SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT floor(principal_kobo::numeric * interest_rate_bp / 10000)::bigint FROM loans WHERE id = p_loan;
$$ LANGUAGE sql STABLE;

CREATE FUNCTION loan_schedule_interest() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  lid UUID;
  p   BIGINT;
  i   BIGINT;
BEGIN
  IF TG_TABLE_NAME = 'loans' THEN
    lid := NEW.id;
  ELSE
    lid := NEW.loan_id;
  END IF;
  SELECT principal_kobo INTO p FROM loans WHERE id = lid;
  i := loan_interest_total(lid);
  IF EXISTS (
    SELECT 1 FROM (
      SELECT n, sum(amount_kobo) OVER w AS principal_so_far, sum(interest_kobo) OVER w AS interest_so_far
        FROM loan_instalments WHERE loan_id = lid
      WINDOW w AS (ORDER BY n ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW)) c
     WHERE c.interest_so_far <> floor(c.principal_so_far::numeric * i / p)) THEN
    RAISE EXCEPTION 'loan % carries % kobo of interest on % kobo; its instalments do not carry it in proportion to their principal', lid, i, p
      USING ERRCODE = 'check_violation', CONSTRAINT = 'loan_interest_in_proportion';
  END IF;
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE CONSTRAINT TRIGGER loans_schedule_interest AFTER INSERT ON loans
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION loan_schedule_interest();
CREATE CONSTRAINT TRIGGER loan_instalments_interest AFTER INSERT ON loan_instalments
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION loan_schedule_interest();

-- ---- a repayment is principal and interest, in the loan's ratio ---------------------
CREATE FUNCTION loan_repaid_in_proportion() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  e         ledger_entries%ROWTYPE;
  p         BIGINT;
  i         BIGINT;
  principal BIGINT;
  interest  BIGINT;
BEGIN
  SELECT * INTO e FROM ledger_entries WHERE id = NEW.entry_id;
  IF e.kind::text <> 'loan_repayment' THEN
    RETURN NULL;
  END IF;
  SELECT principal_kobo INTO p FROM loans WHERE id = e.loan_id;
  i := loan_interest_total(e.loan_id);
  SELECT -coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'member_loan'), 0),
         -coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'loan_interest_income'), 0)
    INTO principal, interest
    FROM ledger_lines l JOIN ledger_entries r ON r.id = l.entry_id JOIN accounts a ON a.id = l.account_id
   WHERE r.loan_id = e.loan_id AND r.kind::text = 'loan_repayment';
  IF principal <> floor((principal + interest)::numeric * p / (p + i)) THEN
    RAISE EXCEPTION 'loan % has been repaid % kobo of principal and % of interest; at % kobo interest on % principal, % repaid is % principal',
                    e.loan_id, principal, interest, i, p, principal + interest, floor((principal + interest)::numeric * p / (p + i))
      USING ERRCODE = 'check_violation', CONSTRAINT = 'loan_repaid_in_proportion';
  END IF;
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE CONSTRAINT TRIGGER ledger_lines_loan_proportion AFTER INSERT ON ledger_lines
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION loan_repaid_in_proportion();

COMMIT;
