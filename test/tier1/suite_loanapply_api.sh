# Suite loanapply_api — a member's loan over HTTP (0059, 0060, 0061,
# 2026-12-07): the society's products to its members; an application whose
# schedule the server writes, a month on, interest in proportion; guarantors
# who see what asked them and guarantee on their own PIN, once; the borrower,
# and no one else, sending it to the signatories, once; the borrower repaying
# from savings, refusals by the database's name; and (0072) an executive of a
# society on its own bank recording its loans' money; (0075) a member's
# payment report, its receipt, and an executive confirming or rejecting it;
# (0076) the society's bank statement uploaded and matched to its books. The breaks are in the
# reference (apifake_loanapply_test.go, apifake_loans_test.go, apifake_payreports_test.go, apifake_bankstmt_test.go). Run with --svc.
SUITE_INCLUDE='^TestApiBorrow'
SUITE_EXCLUDE='^$'
SUITE_SKIP=''
SUITE_RUN='^TestApiBorrow'
SVC_RUN='^TestApiBorrow'
SVC_ENV='ARGON_TEST_API_FAKE'
SUITE_BASE='migrations/0001_init.up.sql,migrations/0002_tier1.up.sql,migrations/0003_auth.up.sql,migrations/0004_roles.up.sql,migrations/0005_step_up.up.sql,migrations/0006_line_society.up.sql,migrations/0007_approvals.up.sql,migrations/0008_loans.up.sql,migrations/0009_write_offs.up.sql,migrations/0010_sign_step_up.up.sql,migrations/0011_money_movements.up.sql,migrations/0012_payout_holds.up.sql,migrations/0013_vat_on_argon_fee.up.sql,migrations/0014_operator_settings.up.sql,migrations/0015_benefit_and_duties.up.sql,migrations/0016_withdrawal_requests.up.sql,migrations/0017_quotes_and_largest.up.sql,migrations/0018_member_position.up.sql,migrations/0019_sms_sends.up.sql,migrations/0020_account_role_once.up.sql,migrations/0021_decided_requests.up.sql,migrations/0022_lockout_by_device.up.sql,migrations/0023_society_founding.up.sql,migrations/0024_enrolment_codes.up.sql,migrations/0025_slip_device.up.sql,migrations/0026_enrolment_halves.up.sql,migrations/0027_founding_officers.up.sql,migrations/0028_vfd_wallet.up.sql,migrations/0029_vfd_inflows.up.sql,migrations/0030_slip_used.up.sql,migrations/0031_member_register.up.sql,migrations/0032_contribution_claims.up.sql,migrations/0033_payment_resolutions.up.sql,migrations/0034_enrol_by_email.up.sql,migrations/0035_demo_societies.up.sql,migrations/0036_founding_officers_active.up.sql,migrations/0037_defaults_said.up.sql,migrations/0038_member_status.up.sql,migrations/0039_vfd_as_proven.up.sql,migrations/0040_member_bank_accounts.up.sql,migrations/0041_coop_reference.up.sql,migrations/0042_disputes.up.sql,migrations/0043_corrections.up.sql,migrations/0044_period_close.up.sql,migrations/0045_resets_and_phone_changes.up.sql,migrations/0046_vfd_banks.up.sql,migrations/0047_signing_power_and_raiser.up.sql,migrations/0048_payout_waits_for_society_account.up.sql,migrations/0049_staff.up.sql,migrations/0050_staff_sign_in.up.sql,migrations/0051_staff_operator_acts.up.sql,migrations/0052_argon_id.up.sql,migrations/0053_staff_onboarding.up.sql,migrations/0054_no_slips.up.sql,migrations/0055_member_account_opening.up.sql,migrations/0056_member_deposits.up.sql,migrations/0057_device_revocation.up.sql,migrations/0058_money_notices.up.sql,migrations/0059_loan_interest.up.sql,migrations/0060_loan_collections.up.sql,migrations/0061_loan_applications.up.sql,migrations/0062_loan_to_wallet.up.sql,migrations/0063_wallet_out.up.sql,migrations/0064_monthly_target.up.sql,migrations/0065_next_of_kin.up.sql,migrations/0066_projects.up.sql,migrations/0067_project_payout.up.sql,migrations/0068_rule_changes.up.sql,migrations/0069_withdrawal_limits.up.sql,migrations/0070_loan_rules.up.sql,migrations/0071_society_plan.up.sql,migrations/0072_own_bank_loans.up.sql,migrations/0073_own_bank_projects.up.sql,migrations/0074_own_bank_charges.up.sql,migrations/0075_payment_reports.up.sql,migrations/0076_bank_statements.up.sql'
SUITE_MUTDIR='mutants_api_none'
SUITE_GREEN_NEEDS='internal/api/loan_apply.go'
CONTROL_RE='^$'
declare -gA TARGET_OF=()
declare -gA SVC_TARGET_OF=(
  [products_anyones]='TestApiBorrow01_ProductsAreForTheSocietysMembers'
  [apply_due_today]='TestApiBorrow02_AnApplicationWritesTheScheduleWithItsInterest'
  [apply_refusal_500]='TestApiBorrow02_AnApplicationWritesTheScheduleWithItsInterest'
  [loans_no_interest]='TestApiBorrow02_AnApplicationWritesTheScheduleWithItsInterest|TestApiBorrow05_TheBorrowerRepaysFromSavings'
  [asks_everyones]='TestApiBorrow03_GuarantorsSeeAndGiveTheirGuarantee'
  [guarantee_unasked_found]='TestApiBorrow03_GuarantorsSeeAndGiveTheirGuarantee'
  [guarantee_twice]='TestApiBorrow03_GuarantorsSeeAndGiveTheirGuarantee'
  [disburse_anyones]='TestApiBorrow04_TheBorrowerSendsItToTheSignatories'
  [disburse_twice]='TestApiBorrow04_TheBorrowerSendsItToTheSignatories'
  [repay_anyones]='TestApiBorrow05_TheBorrowerRepaysFromSavings'
  [repay_refusal_500]='TestApiBorrow05_TheBorrowerRepaysFromSavings'
  [own_loan_any_officer_records]='TestApiBorrow06_AnExecutiveRecordsAnOwnBankLoansMoney'
  [own_loan_retry_records_twice]='TestApiBorrow06_AnExecutiveRecordsAnOwnBankLoansMoney'
  [own_loan_refusal_500]='TestApiBorrow06_AnExecutiveRecordsAnOwnBankLoansMoney'
  [payrep_any_officer_decides]='TestApiBorrow07_AMembersPaymentReportIsConfirmedByAnExecutive'
  [payrep_receipt_to_anyone]='TestApiBorrow07_AMembersPaymentReportIsConfirmedByAnExecutive'
  [payrep_list_to_members]='TestApiBorrow07_AMembersPaymentReportIsConfirmedByAnExecutive'
  [payrep_refusal_500]='TestApiBorrow07_AMembersPaymentReportIsConfirmedByAnExecutive'
  [bankstmt_any_officer_uploads]='TestApiBorrow08_AnExecutiveUploadsTheBankStatementAndMatchesIt'
  [bankstmt_read_by_members]='TestApiBorrow08_AnExecutiveUploadsTheBankStatementAndMatchesIt'
  [bankstmt_out_as_in]='TestApiBorrow08_AnExecutiveUploadsTheBankStatementAndMatchesIt'
  [bankstmt_refusal_500]='TestApiBorrow08_AnExecutiveUploadsTheBankStatementAndMatchesIt'
)
