# Suite reads_api — the redesign's reads over HTTP (2026-12-08): savings and
# the account tier in the register; a loan's guarantees given and not
# withdrawn; the society's rules and history for its officers; fellow members
# to ask as guarantors; contributions by month, net of reversals; where the
# members stand on signing in (2026-12-09); a society's own rule changes,
# proposed and approved (0068, 2026-12-11). The breaks
# are in the reference (apifake_reads_test.go, and the register's and loan
# book's fakes). Run with --svc.
SUITE_INCLUDE='^TestApiReads'
SUITE_EXCLUDE='^$'
SUITE_SKIP=''
SUITE_RUN='^TestApiReads'
SVC_RUN='^TestApiReads'
SVC_ENV='ARGON_TEST_API_FAKE'
SUITE_BASE='migrations/0001_init.up.sql,migrations/0002_tier1.up.sql,migrations/0003_auth.up.sql,migrations/0004_roles.up.sql,migrations/0005_step_up.up.sql,migrations/0006_line_society.up.sql,migrations/0007_approvals.up.sql,migrations/0008_loans.up.sql,migrations/0009_write_offs.up.sql,migrations/0010_sign_step_up.up.sql,migrations/0011_money_movements.up.sql,migrations/0012_payout_holds.up.sql,migrations/0013_vat_on_argon_fee.up.sql,migrations/0014_operator_settings.up.sql,migrations/0015_benefit_and_duties.up.sql,migrations/0016_withdrawal_requests.up.sql,migrations/0017_quotes_and_largest.up.sql,migrations/0018_member_position.up.sql,migrations/0019_sms_sends.up.sql,migrations/0020_account_role_once.up.sql,migrations/0021_decided_requests.up.sql,migrations/0022_lockout_by_device.up.sql,migrations/0023_society_founding.up.sql,migrations/0024_enrolment_codes.up.sql,migrations/0025_slip_device.up.sql,migrations/0026_enrolment_halves.up.sql,migrations/0027_founding_officers.up.sql,migrations/0028_vfd_wallet.up.sql,migrations/0029_vfd_inflows.up.sql,migrations/0030_slip_used.up.sql,migrations/0031_member_register.up.sql,migrations/0032_contribution_claims.up.sql,migrations/0033_payment_resolutions.up.sql,migrations/0034_enrol_by_email.up.sql,migrations/0035_demo_societies.up.sql,migrations/0036_founding_officers_active.up.sql,migrations/0037_defaults_said.up.sql,migrations/0038_member_status.up.sql,migrations/0039_vfd_as_proven.up.sql,migrations/0040_member_bank_accounts.up.sql,migrations/0041_coop_reference.up.sql,migrations/0042_disputes.up.sql,migrations/0043_corrections.up.sql,migrations/0044_period_close.up.sql,migrations/0045_resets_and_phone_changes.up.sql,migrations/0046_vfd_banks.up.sql,migrations/0047_signing_power_and_raiser.up.sql,migrations/0048_payout_waits_for_society_account.up.sql,migrations/0049_staff.up.sql,migrations/0050_staff_sign_in.up.sql,migrations/0051_staff_operator_acts.up.sql,migrations/0052_argon_id.up.sql,migrations/0053_staff_onboarding.up.sql,migrations/0054_no_slips.up.sql,migrations/0055_member_account_opening.up.sql,migrations/0056_member_deposits.up.sql,migrations/0057_device_revocation.up.sql,migrations/0058_money_notices.up.sql,migrations/0059_loan_interest.up.sql,migrations/0060_loan_collections.up.sql,migrations/0061_loan_applications.up.sql,migrations/0062_loan_to_wallet.up.sql,migrations/0063_wallet_out.up.sql,migrations/0064_monthly_target.up.sql,migrations/0065_next_of_kin.up.sql,migrations/0066_projects.up.sql,migrations/0067_project_payout.up.sql,migrations/0068_rule_changes.up.sql,migrations/0069_withdrawal_limits.up.sql,migrations/0070_loan_rules.up.sql,migrations/0071_society_plan.up.sql,migrations/0072_own_bank_loans.up.sql,migrations/0073_own_bank_projects.up.sql,migrations/0074_own_bank_charges.up.sql,migrations/0075_payment_reports.up.sql,migrations/0076_bank_statements.up.sql,migrations/0077_contribution_project_rules.up.sql'
SUITE_MUTDIR='mutants_api_none'
SUITE_GREEN_NEEDS='internal/api/reads.go'
CONTROL_RE='^$'
declare -gA TARGET_OF=()
declare -gA SVC_TARGET_OF=(
  [reads_savings_blind]='TestApiReads01_TheRegisterShowsSavingsAndTheAccountTier'
  [reads_tier_blind]='TestApiReads01_TheRegisterShowsSavingsAndTheAccountTier'
  [reads_guarantees_withdrawn_counted]='TestApiReads02_ALoanCountsGuaranteesGivenAndNotWithdrawn'
  [rules_any_reader]='TestApiReads03_OfficersReadTheRulesAndTheirHistory'
  [rules_changes_missing]='TestApiReads03_OfficersReadTheRulesAndTheirHistory'
  [caps_hidden]='TestApiReads03_OfficersReadTheRulesAndTheirHistory'
  [rule_product_dropped]='TestApiReads08_ALoanProductsRateIsProposedOnTheProduct'
  [contribution_rules_hidden]='TestApiReads09_ContributionAndProjectRulesAreProposedAndRead'
  [membership_hidden]='TestApiReads08_ALoanProductsRateIsProposedOnTheProduct'
  [candidates_any_reader]='TestApiReads04_AMemberFindsGuarantorsByNameOrNumber'
  [candidates_include_caller]='TestApiReads04_AMemberFindsGuarantorsByNameOrNumber'
  [candidates_inactive]='TestApiReads04_AMemberFindsGuarantorsByNameOrNumber'
  [candidates_unbounded]='TestApiReads04_AMemberFindsGuarantorsByNameOrNumber'
  [monthly_gross]='TestApiReads05_ContributionsByMonthNetOfReversals'
  [monthly_count_reversed]='TestApiReads05_ContributionsByMonthNetOfReversals'
  [standing_any_reader]='TestApiReads06_OfficersSeeWhereMembersStandOnSigningIn'
  [standing_issued_signed_in]='TestApiReads06_OfficersSeeWhereMembersStandOnSigningIn'
  [standing_failed_sent]='TestApiReads06_OfficersSeeWhereMembersStandOnSigningIn'
  [standing_exited_counted]='TestApiReads06_OfficersSeeWhereMembersStandOnSigningIn'
  [rule_refusal_500]='TestApiReads07_AnExecutiveProposesARuleAndTheSignatoriesApproveIt'
  [proposals_missing]='TestApiReads07_AnExecutiveProposesARuleAndTheSignatoriesApproveIt'
  [approval_rule_hidden]='TestApiReads07_AnExecutiveProposesARuleAndTheSignatoriesApproveIt'
)
