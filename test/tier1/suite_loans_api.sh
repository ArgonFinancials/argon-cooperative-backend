# Suite loans_api — the loan READ side (LOAN_SHAPE.md §1, §5, §6): a loan's
# position from the ledger, arrears with reasons, the conditions including
# disagreement. Sourced by mutate.sh. Run with --svc.
#
# No SQL baseline: the schema is the real 0001–0008. The mutants are the named
# breaks of the reference handlers in apifake_loans_test.go.
SUITE_INCLUDE='^TestApiLoans'
SUITE_EXCLUDE='^$'
SUITE_SKIP=''
SUITE_RUN='^TestApiLoans'
SVC_RUN='^TestApiLoans'
SVC_ENV='ARGON_TEST_API_FAKE'
SUITE_BASE='migrations/0001_init.up.sql,migrations/0002_tier1.up.sql,migrations/0003_auth.up.sql,migrations/0004_roles.up.sql,migrations/0005_step_up.up.sql,migrations/0006_line_society.up.sql,migrations/0007_approvals.up.sql,migrations/0008_loans.up.sql,migrations/0009_write_offs.up.sql,migrations/0010_sign_step_up.up.sql,migrations/0011_money_movements.up.sql,migrations/0012_payout_holds.up.sql,migrations/0013_vat_on_argon_fee.up.sql,migrations/0014_operator_settings.up.sql,migrations/0015_benefit_and_duties.up.sql,migrations/0016_withdrawal_requests.up.sql,migrations/0017_quotes_and_largest.up.sql,migrations/0018_member_position.up.sql,migrations/0019_sms_sends.up.sql,migrations/0020_account_role_once.up.sql,migrations/0021_decided_requests.up.sql,migrations/0022_lockout_by_device.up.sql,migrations/0023_society_founding.up.sql,migrations/0024_enrolment_codes.up.sql,migrations/0025_slip_device.up.sql,migrations/0026_enrolment_halves.up.sql,migrations/0027_founding_officers.up.sql,migrations/0028_vfd_wallet.up.sql,migrations/0029_vfd_inflows.up.sql,migrations/0030_slip_used.up.sql,migrations/0031_member_register.up.sql,migrations/0032_contribution_claims.up.sql,migrations/0033_payment_resolutions.up.sql,migrations/0034_enrol_by_email.up.sql,migrations/0035_demo_societies.up.sql,migrations/0036_founding_officers_active.up.sql,migrations/0037_defaults_said.up.sql,migrations/0038_member_status.up.sql,migrations/0039_vfd_as_proven.up.sql,migrations/0040_member_bank_accounts.up.sql,migrations/0041_coop_reference.up.sql,migrations/0042_disputes.up.sql,migrations/0043_corrections.up.sql,migrations/0044_period_close.up.sql,migrations/0045_resets_and_phone_changes.up.sql,migrations/0046_vfd_banks.up.sql,migrations/0047_signing_power_and_raiser.up.sql,migrations/0048_payout_waits_for_society_account.up.sql,migrations/0049_staff.up.sql,migrations/0050_staff_sign_in.up.sql,migrations/0051_staff_operator_acts.up.sql,migrations/0052_argon_id.up.sql,migrations/0053_staff_onboarding.up.sql,migrations/0054_no_slips.up.sql,migrations/0055_member_account_opening.up.sql,migrations/0056_member_deposits.up.sql,migrations/0057_device_revocation.up.sql,migrations/0058_money_notices.up.sql,migrations/0059_loan_interest.up.sql,migrations/0060_loan_collections.up.sql,migrations/0061_loan_applications.up.sql'
SUITE_MUTDIR='mutants_api_none'
SUITE_GREEN_NEEDS='internal/api/loans.go'          # the real handlers, written after review
CONTROL_RE='^$'
declare -gA TARGET_OF=()
declare -gA SVC_TARGET_OF=(
  [loans_borrower_refused]='TestApiLoans1_TheBorrowerReadsTheirLoan'
  [loans_auditor_refused]='TestApiLoans2_AnOfficerAndTheAuditorRead'
  [loans_any_member_reads]='TestApiLoans3_AnotherMemberGetsNotFound'
  [loans_officer_ever]='TestApiLoans4_AFormerOfficerGetsNotFound'
  [loans_officer_any_society]='TestApiLoans5_AnOfficerOfAnotherSocietyGetsNotFound'
  [loans_not_found_says_why]='TestApiLoans3_AnotherMemberGetsNotFound|TestApiLoans4_AFormerOfficerGetsNotFound|TestApiLoans5_AnOfficerOfAnotherSocietyGetsNotFound|TestApiLoans6_TheLoanBookIsForOfficersOnly|TestApiLoans7_AMembersLoansAreTheirsToRead'
  [loans_book_for_members]='TestApiLoans6_TheLoanBookIsForOfficersOnly'
  [loans_member_list_any]='TestApiLoans7_AMembersLoansAreTheirsToRead'
  [loans_outstanding_from_schedule]='TestApiLoans8_OutstandingIsFromTheLedger'
  [loans_posting_basis]='TestApiLoans9_AsOfIsAValueDate'
  [loans_newest_first]='TestApiLoans10_RepaymentsAllocateOldestFirst'
  [loans_part_paid_not_missed]='TestApiLoans11_MissedInstalmentsAndDaysInArrears'
  [loans_reason_count_only]='TestApiLoans12_TheArrearsReasonIsInWords'
  [loans_asof_optional]='TestApiLoans13_AsOfIsRequired'
  [loans_agreed_unchecked]='TestApiLoans14_NotYetDisbursedReadsAgreed'
  [loans_paid_ignored]='TestApiLoans15_OnScheduleReadsActive'
  [loans_settled_reads_early]='TestApiLoans16_ScheduleEndedAndNothingOwedReadsSettled'
  [loans_early_reads_settled]='TestApiLoans17_RepaidEarlyOnAProductThatAllowsItReadsSettledEarly'
  [loans_prepay_terms_ignored]='TestApiLoans18_RepaidEarlyAgainstTheTermsIsADisagreement'
  [loans_underpaid_as_arrears]='TestApiLoans19_ScheduleEndedWithMoneyOwedIsADisagreement'
  [loans_overpaid_clamped]='TestApiLoans20_OverpaidIsADisagreementNotAZero'
  [loans_condition_filter_ignored]='TestApiLoans21_OfficersListTheDisagreements'
  [money_as_numbers]='TestApiLoans22_MoneyIsAStringOnTheWire'
  [nil_slices]='TestApiLoans23_EmptyListsAreArraysNotNull'
  # "written off" (approved 2026-10-07; tier1_api_loans_wo_test.go)
  [loans_written_off_reads_settled]='TestApiLoansWrittenOff1_AWrittenOffLoanSaysSoAndWhy|TestApiLoansWrittenOff2_ARecoveryIsReportedNotRepaid'
  [loans_write_off_reason_dropped]='TestApiLoansWrittenOff1_AWrittenOffLoanSaysSoAndWhy'
  [loans_recovery_as_repayment]='TestApiLoansWrittenOff2_ARecoveryIsReportedNotRepaid'
  [loans_write_off_ignores_date]='TestApiLoansWrittenOff3_AWriteOffIsAsAtItsValueDate'
)
