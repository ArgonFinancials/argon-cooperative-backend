# Suite 0050 — staff sign in (stage 5, piece B: the database; the reviewer,
# 2026-11-28). M0: test/tier1/0050_interface.sql (gen0050.py).
SUITE_INCLUDE='^TestArgonStaff'
SUITE_EXCLUDE='^$'
SUITE_SKIP=''
SUITE_RUN='^TestArgonStaff'
SUITE_BASE='migrations/0001_init.up.sql,migrations/0002_tier1.up.sql,migrations/0003_auth.up.sql,migrations/0004_roles.up.sql,migrations/0005_step_up.up.sql,migrations/0006_line_society.up.sql,migrations/0007_approvals.up.sql,migrations/0008_loans.up.sql,migrations/0009_write_offs.up.sql,migrations/0010_sign_step_up.up.sql,migrations/0011_money_movements.up.sql,migrations/0012_payout_holds.up.sql,migrations/0013_vat_on_argon_fee.up.sql,migrations/0014_operator_settings.up.sql,migrations/0015_benefit_and_duties.up.sql,migrations/0016_withdrawal_requests.up.sql,migrations/0017_quotes_and_largest.up.sql,migrations/0018_member_position.up.sql,migrations/0019_sms_sends.up.sql,migrations/0020_account_role_once.up.sql,migrations/0021_decided_requests.up.sql,migrations/0022_lockout_by_device.up.sql,migrations/0023_society_founding.up.sql,migrations/0024_enrolment_codes.up.sql,migrations/0025_slip_device.up.sql,migrations/0026_enrolment_halves.up.sql,migrations/0027_founding_officers.up.sql,migrations/0028_vfd_wallet.up.sql,migrations/0029_vfd_inflows.up.sql,migrations/0030_slip_used.up.sql,migrations/0031_member_register.up.sql,migrations/0032_contribution_claims.up.sql,migrations/0033_payment_resolutions.up.sql,migrations/0034_enrol_by_email.up.sql,migrations/0035_demo_societies.up.sql,migrations/0036_founding_officers_active.up.sql,migrations/0037_defaults_said.up.sql,migrations/0038_member_status.up.sql,migrations/0039_vfd_as_proven.up.sql,migrations/0040_member_bank_accounts.up.sql,migrations/0041_coop_reference.up.sql,migrations/0042_disputes.up.sql,migrations/0043_corrections.up.sql,migrations/0044_period_close.up.sql,migrations/0045_resets_and_phone_changes.up.sql,migrations/0046_vfd_banks.up.sql,migrations/0047_signing_power_and_raiser.up.sql,migrations/0048_payout_waits_for_society_account.up.sql,migrations/0049_staff.up.sql,test/tier1/0050_interface.sql'
SUITE_MUTDIR='mutants_0050'
SUITE_GREEN_NEEDS='migrations/0050_staff_sign_in.up.sql'
CONTROL_RE='Control'
declare -gA SVC_TARGET_OF=()
declare -gA TARGET_OF=(
  [M0]='TestArgonStaff0[1-9]_'
  [m_code_by_anyone]='TestArgonStaff01_AStaffCodeIsTheOperatorsWhole'
  [m_code_names_member]='TestArgonStaff02_ItGoesToTheirOwnEmailForTheEmailWindow'
  [m_code_any_address]='TestArgonStaff02_ItGoesToTheirOwnEmailForTheEmailWindow'
  [m_code_slip_window]='TestArgonStaff02_ItGoesToTheirOwnEmailForTheEmailWindow'
  [m_ended_gets_code]='TestArgonStaff03_AnEndedAccountGetsNoCode'
  [m_reissue_keeps_old]='TestArgonStaff04_AReissueVoidsTheLastAndNamesIt'
  [m_otp_staff_unreachable]='TestArgonStaff05_ANewDevicesCodeGoesToTheirEmail'
  [m_otp_ended_reachable]='TestArgonStaff05_ANewDevicesCodeGoesToTheirEmail'
  [m_ended_session_lives]='TestArgonStaff06_AnEndedAccountsSessionsEndWithIt'
  [m_staff_session_30_days]='TestArgonStaff07_AStaffSessionLastsEightHours'
  [m_reset_keeps_sessions]='TestArgonStaff08_TheOperatorClearsAForgottenPIN'
  [m_reset_unrecorded]='TestArgonStaff08_TheOperatorClearsAForgottenPIN'
  [m_send_two_people]='TestArgonStaff09_WhatWasEmailedIsTheirs'
  [c_members_unreachable]='TestArgonStaff_Control_MembersAreUntouched'
  [c_every_session_short]='TestArgonStaff_Control_MembersAreUntouched'
)
