# Suite 0008 — the loan book's rules (LOAN_SHAPE.md, approved 2026-10-05).
# Sourced by mutate.sh. The loan holds what was agreed, the ledger what moved;
# guarantors consent by their own step-up; a signatory never guarantees.
SUITE_INCLUDE='^TestLoan'
SUITE_EXCLUDE='^$'
SUITE_SKIP=''
SUITE_RUN='^TestLoan'
SUITE_BASE='migrations/0001_init.up.sql,migrations/0002_tier1.up.sql,migrations/0003_auth.up.sql,migrations/0004_roles.up.sql,migrations/0005_step_up.up.sql,migrations/0006_line_society.up.sql,migrations/0007_approvals.up.sql,test/tier1/0008_interface.sql'
SUITE_MUTDIR='mutants_0008'
SUITE_GREEN_NEEDS='migrations/0008_loans.up.sql'   # absent until after review
CONTROL_RE='Control'
declare -gA SVC_TARGET_OF=()
# loan_same_society has NO mutant, deliberately (decided 2026-10-19). It is a
# FIRST, CLEARER guard whose removal no test can observe: every movement of a
# loan's money into another society is also refused by loan_line_is_borrowers
# (a loan line names the borrower) and ledger_line_member_in_society (a line's
# member belongs to the entry's society), whichever the line breaks. Its mutant
# was red only for those rules (mutate.sh: RED FOR ANOTHER RULE), which claimed
# a proof we do not have. If either of those two rules ever moves or narrows,
# this becomes reachable again: give it a mutant back and a test that reaches it.
# m_rate_small_allowed and TestLoan1 are retired: 0059 replaced
# interest_method_undecided with the flat method (suite 0059).
declare -gA TARGET_OF=(
  [M0]='TestLoan[0-9]'
  [m_snapshot_without_guarantors]='TestLoan2_LoanCarriesItsProductsTerms'
  [m_term_read_as_half_years]='TestLoan3_TermWithinTheProductsMaximum'
  [m_multiple_plus_savings]='TestLoan4_PrincipalWithinTheSavingsMultiple'
  [m_agreement_update_only]='TestLoan5_AgreementIsImmutable'
  [m_schedule_at_most_principal]='TestLoan6_ScheduleSumsToThePrincipal'
  [m_schedule_count_at_most_term]='TestLoan7_ScheduleHasOneInstalmentPerMonthOfTerm'
  [m_schedule_update_only]='TestLoan8_ScheduleIsImmutable'
  [m_schedule_closed_at_disbursement]='TestLoan9_ScheduleCannotGrowAfterAgreement'
  [m_due_dates_distinct]='TestLoan10_ScheduleDueDatesIncrease'
  [m_product_society_only]='TestLoan11_BorrowerIsAMemberOfTheLoansSociety'
  [m_borrower_society_only]='TestLoan12_ProductIsTheLoansSocietys'
  [m_officer_may_record_consent]='TestLoan13_GuaranteeRestsOnTheGuarantorsOwnAct'
  [m_act_actor_only]='TestLoan14_GuaranteeRestsOnAGuaranteeAct'
  [m_not_borrower_by_record]='TestLoan15_BorrowerNeverGuaranteesTheirOwnLoan'
  [m_one_per_member_record]='TestLoan16_OneGuaranteePerPerson'
  [m_guarantor_society_not_status]='TestLoan17_GuarantorIsAnActiveMemberOfTheBorrowersSociety'
  [m_withdrawal_timing_only]='TestLoan18_WithdrawalIsTheGuarantorsOwnAct'
  [m_withdrawal_actor_only]='TestLoan19_NoWithdrawalAfterDisbursement'
  [m_guarantors_counted_with_withdrawn]='TestLoan20_RequestNeedsTheProductsGuarantors'
  [m_no_guarantee_after_signing_only]='TestLoan21_GuarantorCannotSignTheLoan'
  [m_no_signing_by_guarantor_only]='TestLoan22_SignatoryCannotThenGuarantee'
  [m_request_amount_only]='TestLoan23_RequestIsForThisLoan'
  [m_names_loan_on_repayment_only]='TestLoan24_LoanMovementNamesItsLoan'
  [m_loan_id_allowed_anywhere]='TestLoan25_OnlyLoanMovementsNameALoan'
  [m_disburse_on_any_signature]='TestLoan26_DisbursementNeedsAnApprovedRequest'
  [m_guarantors_checked_at_request_only]='TestLoan33_DisbursementRechecksTheGuarantors'
  [m_principal_but_not_once]='TestLoan27_DisbursedOnce'
  [m_principal_at_most]='TestLoan28_DisbursementIsThePrincipal'
  [m_borrower_line_on_repayments_only]='TestLoan29_DisbursementIsToTheBorrower'
  [m_repayment_after_approval]='TestLoan30_NoRepaymentBeforeDisbursement'
  [m_borrower_line_on_disbursements_only]='TestLoan31_RepaymentIsTheBorrowersLoan'
  [c_overpayment_refused]='TestLoan_Control_FullLifecycle'
  [c_terms_read_live]='TestLoan_Control_ProductChangeLeavesAgreedLoansAlone'
  [c_no_guarantee_after_withdrawal]='TestLoan_Control_WithdrawnGuarantorReplaced'
)
