-- 0059's INTERFACE: "M0" for suite 0059, GENERATED (gen0059.py): the rate's
-- old refusal gone, the interest account and the instalment's interest
-- column, knowing no rule.
BEGIN;
ALTER TABLE loan_products DROP CONSTRAINT interest_method_undecided;
ALTER TABLE accounts DROP CONSTRAINT account_role_known;
ALTER TABLE accounts ADD CONSTRAINT account_role_known CHECK (role IN (
  'member_savings', 'member_wallet', 'member_loan', 'bank',
  'charges_partner', 'charges_margin', 'migration_control', 'general', 'loan_loss', 'loan_recovery_income',
  'charges_vat', 'statutory_levy_payable', 'loan_interest_income'));
INSERT INTO standard_chart (code, name, kind, role) VALUES ('4101', 'Loan interest', 'income', 'loan_interest_income');
ALTER TABLE loan_instalments ADD COLUMN interest_kobo BIGINT NOT NULL DEFAULT 0;
COMMIT;
