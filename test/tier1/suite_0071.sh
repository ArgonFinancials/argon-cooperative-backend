# Suite 0071 — two plans: a society on Argon's wallet or on its own bank
# (0071_society_plan). M0: test/tier1/0071_interface.sql (gen0071.py), every
# refusal a no-op.
SUITE_INCLUDE='^TestOwnBank(0|_)'
SUITE_EXCLUDE='^$'
SUITE_SKIP=''
SUITE_RUN='^TestOwnBank(0|_)'
SUITE_BASE='migrations/0001_init.up.sql,migrations/0002_tier1.up.sql,migrations/0003_auth.up.sql,migrations/0004_roles.up.sql,migrations/0005_step_up.up.sql,migrations/0006_line_society.up.sql,migrations/0007_approvals.up.sql,migrations/0008_loans.up.sql,migrations/0009_write_offs.up.sql,migrations/0010_sign_step_up.up.sql,migrations/0011_money_movements.up.sql,migrations/0012_payout_holds.up.sql,migrations/0013_vat_on_argon_fee.up.sql,migrations/0014_operator_settings.up.sql,migrations/0015_benefit_and_duties.up.sql,migrations/0016_withdrawal_requests.up.sql,migrations/0017_quotes_and_largest.up.sql,migrations/0018_member_position.up.sql,migrations/0019_sms_sends.up.sql,migrations/0020_account_role_once.up.sql,migrations/0021_decided_requests.up.sql,migrations/0022_lockout_by_device.up.sql,migrations/0023_society_founding.up.sql,migrations/0024_enrolment_codes.up.sql,migrations/0025_slip_device.up.sql,migrations/0026_enrolment_halves.up.sql,migrations/0027_founding_officers.up.sql,migrations/0028_vfd_wallet.up.sql,migrations/0029_vfd_inflows.up.sql,migrations/0030_slip_used.up.sql,migrations/0031_member_register.up.sql,migrations/0032_contribution_claims.up.sql,migrations/0033_payment_resolutions.up.sql,migrations/0034_enrol_by_email.up.sql,migrations/0035_demo_societies.up.sql,migrations/0036_founding_officers_active.up.sql,migrations/0037_defaults_said.up.sql,migrations/0038_member_status.up.sql,migrations/0039_vfd_as_proven.up.sql,migrations/0040_member_bank_accounts.up.sql,migrations/0041_coop_reference.up.sql,migrations/0042_disputes.up.sql,migrations/0043_corrections.up.sql,migrations/0044_period_close.up.sql,migrations/0045_resets_and_phone_changes.up.sql,migrations/0046_vfd_banks.up.sql,migrations/0047_signing_power_and_raiser.up.sql,migrations/0048_payout_waits_for_society_account.up.sql,migrations/0049_staff.up.sql,migrations/0050_staff_sign_in.up.sql,migrations/0051_staff_operator_acts.up.sql,migrations/0052_argon_id.up.sql,migrations/0053_staff_onboarding.up.sql,migrations/0054_no_slips.up.sql,migrations/0055_member_account_opening.up.sql,migrations/0056_member_deposits.up.sql,migrations/0057_device_revocation.up.sql,migrations/0058_money_notices.up.sql,migrations/0059_loan_interest.up.sql,migrations/0060_loan_collections.up.sql,migrations/0061_loan_applications.up.sql,migrations/0062_loan_to_wallet.up.sql,migrations/0063_wallet_out.up.sql,migrations/0064_monthly_target.up.sql,migrations/0065_next_of_kin.up.sql,migrations/0066_projects.up.sql,migrations/0067_project_payout.up.sql,migrations/0068_rule_changes.up.sql,migrations/0069_withdrawal_limits.up.sql,migrations/0070_loan_rules.up.sql,test/tier1/0071_interface.sql'
SUITE_MUTDIR='mutants_0071'
SUITE_GREEN_NEEDS='migrations/0071_society_plan.up.sql'
CONTROL_RE='Control'
declare -gA SVC_TARGET_OF=()
declare -gA TARGET_OF=(
  [M0]='TestOwnBank0[1-4]_'
  [m_vfd_never]='TestOwnBank01_ASocietyOnItsOwnBankHasNoVFDAccount'
  [m_openings_never]='TestOwnBank02_ItsMembersDoNotAskForAVFDAccount'
  [m_accounts_not_counted]='TestOwnBank03_ASocietyWithVFDAccountsStaysOnTheWallet'
  [m_openings_not_counted]='TestOwnBank03_ASocietyWithVFDAccountsStaysOnTheWallet'
  [m_bank_details_off]='TestOwnBank04_ItsOwnBankIsNamedAndKeptOnThatPlanOnly'
  [m_number_shape_off]='TestOwnBank04_ItsOwnBankIsNamedAndKeptOnThatPlanOnly'
  [m_plan_known_off]='TestOwnBank04_ItsOwnBankIsNamedAndKeptOnThatPlanOnly'
  [m_wallet_keeps_details]='TestOwnBank04_ItsOwnBankIsNamedAndKeptOnThatPlanOnly'
  [m_staff_no_pin]='TestOwnBank05_StaffSetThePlanOnTheirPIN'
  [m_staff_unassigned]='TestOwnBank05_StaffSetThePlanOnTheirPIN'
  [m_staff_no_act]='TestOwnBank05_StaffSetThePlanOnTheirPIN'
  [m_exception_says_vfd]='TestOwnBank06_AnApprovedPayoutSaysToPayFromTheSocietysBank'
  [c_no_vfd_anywhere]='TestOwnBank_Control_ASocietyOnTheWalletKeepsItsVFDAccounts'
)
