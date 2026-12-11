# Suite 0069 — a society's withdrawal limits, per request and per month
# (0069_withdrawal_limits). M0: test/tier1/0069_interface.sql (gen0069.py),
# every refusal a no-op.
SUITE_INCLUDE='^TestWithdrawLimit'
SUITE_EXCLUDE='^$'
SUITE_SKIP=''
SUITE_RUN='^TestWithdrawLimit'
SUITE_BASE='migrations/0001_init.up.sql,migrations/0002_tier1.up.sql,migrations/0003_auth.up.sql,migrations/0004_roles.up.sql,migrations/0005_step_up.up.sql,migrations/0006_line_society.up.sql,migrations/0007_approvals.up.sql,migrations/0008_loans.up.sql,migrations/0009_write_offs.up.sql,migrations/0010_sign_step_up.up.sql,migrations/0011_money_movements.up.sql,migrations/0012_payout_holds.up.sql,migrations/0013_vat_on_argon_fee.up.sql,migrations/0014_operator_settings.up.sql,migrations/0015_benefit_and_duties.up.sql,migrations/0016_withdrawal_requests.up.sql,migrations/0017_quotes_and_largest.up.sql,migrations/0018_member_position.up.sql,migrations/0019_sms_sends.up.sql,migrations/0020_account_role_once.up.sql,migrations/0021_decided_requests.up.sql,migrations/0022_lockout_by_device.up.sql,migrations/0023_society_founding.up.sql,migrations/0024_enrolment_codes.up.sql,migrations/0025_slip_device.up.sql,migrations/0026_enrolment_halves.up.sql,migrations/0027_founding_officers.up.sql,migrations/0028_vfd_wallet.up.sql,migrations/0029_vfd_inflows.up.sql,migrations/0030_slip_used.up.sql,migrations/0031_member_register.up.sql,migrations/0032_contribution_claims.up.sql,migrations/0033_payment_resolutions.up.sql,migrations/0034_enrol_by_email.up.sql,migrations/0035_demo_societies.up.sql,migrations/0036_founding_officers_active.up.sql,migrations/0037_defaults_said.up.sql,migrations/0038_member_status.up.sql,migrations/0039_vfd_as_proven.up.sql,migrations/0040_member_bank_accounts.up.sql,migrations/0041_coop_reference.up.sql,migrations/0042_disputes.up.sql,migrations/0043_corrections.up.sql,migrations/0044_period_close.up.sql,migrations/0045_resets_and_phone_changes.up.sql,migrations/0046_vfd_banks.up.sql,migrations/0047_signing_power_and_raiser.up.sql,migrations/0048_payout_waits_for_society_account.up.sql,migrations/0049_staff.up.sql,migrations/0050_staff_sign_in.up.sql,migrations/0051_staff_operator_acts.up.sql,migrations/0052_argon_id.up.sql,migrations/0053_staff_onboarding.up.sql,migrations/0054_no_slips.up.sql,migrations/0055_member_account_opening.up.sql,migrations/0056_member_deposits.up.sql,migrations/0057_device_revocation.up.sql,migrations/0058_money_notices.up.sql,migrations/0059_loan_interest.up.sql,migrations/0060_loan_collections.up.sql,migrations/0061_loan_applications.up.sql,migrations/0062_loan_to_wallet.up.sql,migrations/0063_wallet_out.up.sql,migrations/0064_monthly_target.up.sql,migrations/0065_next_of_kin.up.sql,migrations/0066_projects.up.sql,migrations/0067_project_payout.up.sql,migrations/0068_rule_changes.up.sql,test/tier1/0069_interface.sql'
SUITE_MUTDIR='mutants_0069'
SUITE_GREEN_NEEDS='migrations/0069_withdrawal_limits.up.sql'
CONTROL_RE='Control'
declare -gA SVC_TARGET_OF=()
declare -gA TARGET_OF=(
  [M0]='TestWithdrawLimit0[12]_'
  [m_caps_never]='TestWithdrawLimit01_ARequestAboveTheSocietysLimitIsRefused'
  [m_request_cap_off]='TestWithdrawLimit01_ARequestAboveTheSocietysLimitIsRefused'
  [m_request_cap_strict]='TestWithdrawLimit01_ARequestAboveTheSocietysLimitIsRefused'
  [m_month_cap_off]='TestWithdrawLimit02_AMonthsRequestsStayWithinTheMonthlyLimit'
  [m_month_counts_rejected]='TestWithdrawLimit03_ARejectedRequestDoesNotCountAgainstTheMonth'
  [m_zero_kept]='TestWithdrawLimit04_TheSocietySetsItsLimitsThroughItsOwnRuleChange'
  [m_rule_path_off]='TestWithdrawLimit04_TheSocietySetsItsLimitsThroughItsOwnRuleChange'
  [c_caps_everything]='TestWithdrawLimit_Control_ARequestWithinTheLimitsIsRaised'
)
