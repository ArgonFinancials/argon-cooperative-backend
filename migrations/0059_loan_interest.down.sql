-- 0059 down: back to no interest. Refused by the restored constraint while any
-- product carries a rate, and by the lines' foreign key while 4101 holds one:
-- interest charged is money, and it is not undone by a schema change.
BEGIN;
DROP TRIGGER ledger_lines_loan_proportion ON ledger_lines;
DROP FUNCTION loan_repaid_in_proportion();
DROP TRIGGER loan_instalments_interest ON loan_instalments;
DROP TRIGGER loans_schedule_interest ON loans;
DROP FUNCTION loan_schedule_interest();
DROP FUNCTION loan_interest_total(UUID);
ALTER TABLE loan_instalments DROP COLUMN interest_kobo;
DELETE FROM accounts WHERE role = 'loan_interest_income';
DELETE FROM standard_chart WHERE role = 'loan_interest_income';
ALTER TABLE accounts DROP CONSTRAINT account_role_known;
ALTER TABLE accounts ADD CONSTRAINT account_role_known CHECK (role IN (
  'member_savings', 'member_wallet', 'member_loan', 'bank',
  'charges_partner', 'charges_margin', 'migration_control', 'general', 'loan_loss', 'loan_recovery_income',
  'charges_vat', 'statutory_levy_payable'));
ALTER TABLE loan_products DROP CONSTRAINT product_rate_sane;
ALTER TABLE loan_products ADD CONSTRAINT interest_method_undecided CHECK (interest_rate_bp = 0);
COMMIT;
