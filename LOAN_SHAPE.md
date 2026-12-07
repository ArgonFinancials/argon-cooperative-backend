# Loans: the shape (APPROVED 2026-10-05)

**Status: approved; the contract the loan tests are written against**, as
LEDGER_CONTRACT.md is for the ledger. Kept in particular, at review: the
boundary (outstanding is always derived, never stored), consent only by the
guarantor's own step-up, and nobody marking a loan settled. Each **Decision** is marked with its owner. Nothing below
invents a figure a society has not agreed.

## 1. The boundary: the loan says what was agreed, the ledger says what is owed

A loan is two representations of one thing. Each owns one half, and neither
copies the other's half.

| The LOAN record owns | The LEDGER owns |
|---|---|
| that a member was lent money, on which product's terms | every kobo that moved: disbursement, repayments, write-off |
| principal, term, schedule (what is due, when) | the outstanding balance, **always derived, never stored on the loan** |
| guarantors and their consent | which money arrived, and on which value date |
| who approved it (the PRD 8.4 approval request) | who posted each movement, frozen at posting (§4) |

**The link:** every `loan_disbursement` and `loan_repayment` entry names its
loan (`ledger_entries.loan_id`). The column is required for those two kinds and
refused for every other. The loan's outstanding balance is the sum of its
entries' lines on the `member_loan` account, read with the books' value-date
basis. There is no `outstanding_kobo` column. A stored balance that could drift
from its entries is the failure the journal exists to prevent (§5), and the
frontend's `Loan.outstandingKobo` becomes a derived read.

**Rules at the boundary (database-enforced, like §3):**
- A loan has at most one disbursement entry, and its amount is the principal.
  A loan is active **because** its disbursement is posted, not because a flag
  says so.
- A repayment cannot be posted to a loan that is not disbursed, or to another
  member's loan, or across societies (0006's lesson, at this boundary too).
- A repayment is not refused for being more than is owed. An overpayment is
  money that arrived, and refusing to record it would make the books lie. It
  surfaces as a disagreement (§6).

## 2. What a loan is, as a record

- **Agreement:** society, borrower (member), product, principal (kobo), term,
  purpose, the approval request that authorised it, and `agreed_at`.
- **Terms snapshotted at agreement**, as attribution is (§4). The product's
  term limits, guarantor count and savings multiple are copied onto the loan
  when it is agreed. Changing a product later never rewrites a past loan.
- **The schedule:** instalment rows (number, due date, amount), fixed at
  agreement and summing to the principal. Immutable, like ledger rows. A
  reschedule is a NEW agreement that supersedes the old one, with a reason and
  its own approval, never an edit.
- **Lifecycle as append-only events**, not an editable state column: applied,
  guarantor consented or declined, approved or rejected (the approval
  request's outcome), disbursed (the ledger entry), written off (a decision,
  §6). The frontend's `review | committee | active | arrears | closed` are
  **derived** from these events and the ledger. "Arrears" in particular is a
  condition of an active loan, not a state (§5).

**Decided 2026-12-07 (0060): instalments repay themselves from savings on their due dates** when what the borrower may withdraw covers them; otherwise they are missed, and taken when covered (LEDGER_CONTRACT, 0060).

**Decided 2026-12-07 (0059): interest is a flat rate, split in proportion.** The user: ₦100,000 at 10% over 10 months is ₦11,000 a month, ₦1,000 of it interest, always. The rate is the product's, flat on the principal for the whole loan; each instalment carries its share beside its principal, and each repayment credits principal and interest income (4101) in the loan's ratio (LEDGER_CONTRACT, 0059). Penalties: still none. What follows is the decision as it stood before.

**Decision: interest and penalties.** *Owner: the society, with the Tier 1
accountant and Commercial (being chased).* Neither is in the PRD, and the
frontend shows no rate on purpose ("a figure an officer will quote to a
member"). Until decided, **a schedule is principal only**, and the rate is a
**configuration of the product, not an assumption in the code**: each product
carries `interest_rate_bp` (basis points, an integer, never a float). Today
the only value the schema accepts is 0, refused otherwise by name
(`interest_method_undecided`), because a rate without an agreed method of
applying it is still invented policy. When the answer comes, that refusal is
replaced by the method; no loan or code path assumed zero. When a rate is agreed, it becomes a product
term, snapshotted onto the loan. Interest then posts as its own income line on
each repayment (a separate line, as charges are, D-03). That leaves the
boundary above unchanged.

**Decision: charges on loan movements.** *Owner: Commercial.* The requirements
capture lists loans among the movements that might carry a charge. If they do,
it is the same three-line rule as contributions (§3.3). Until decided:
none.

**Decision: in-kind loans.** *Owner: Tier 1 accountant.* An "input loan" is
disbursed as seed and fertiliser, not cash. Its disbursement credits a goods or
supplier account, not the bank. That account does not exist in the chart yet.

## 3. Guarantors: a different consent from a signatory

| | Signatory (PRD 8.4, built) | Guarantor (proposed) |
|---|---|---|
| Who | an officer in a current signing post | a member of the society, not the borrower |
| Acts for | the society: releasing its money | themselves: pledging their own standing for another member |
| When | after the loan is agreed, before disbursement | **before** the approval request can be raised |
| Consent | approval of a request, quorum N of M | a personal pledge on one loan; no quorum, but the product's count must be met |
| Attribution | post at signing, frozen | the person, the time, a PIN step-up (a new act kind, `guarantee`) |
| Can refuse | yes (reject) | yes (decline), and withdraw until disbursement |

**Rules (proposed, database-enforced):**
- An approval request for a loan cannot be raised until the snapshotted number
  of current, un-withdrawn guarantor consents exists.
- A guarantor is an active member of the borrower's society, is not the
  borrower, and counts once per loan **per person, not per member record**
  (the per-user lesson from signatory_approvals).
- Consent is the guarantor's own act, through their own step-up. An officer
  cannot record it on their behalf, or the consent is decorative.

**Decision: what a guarantor is liable for.** *Owner: the society (bye-laws),
with Legal (being chased).* Is it a share of the principal, the whole, or only
what remains after the borrower's savings? Are the guarantor's own savings
**locked** (withdrawable falls, as with project commitments) or only pledged?
On default, recovery from a guarantor is a ledger movement with its own
approval, never an automatic sweep.

**Decided 2026-10-05: a signatory on a loan may NOT also guarantee it**, in
either order. The signatory releases the society's money; the guarantor
pledges their own standing against the same loan. One person doing both puts
the control that protects the society and the control that protects the loan
on one judgement.

## 4. Who may do what (summary)

The member applies for themselves. Guarantors consent for themselves. The
approval request follows the existing signatory flow (PRD 8.4, quorum and
expiry as built). Disbursement and repayment entries are posted like any other
entry (§4 attribution). The internal auditor reads everything and does nothing.

## 5. Arrears: computed by the server, never stored, never by the client

For an active loan **as at a value date D**:
- **due** = the sum of instalments with a due date on or before D;
- **paid** = the loan's repayment lines on `member_loan` with value date on or before D;
- **arrears** = due − paid, when positive.

**Missed instalments:** repayments are allocated to the **oldest instalment
first**. An instalment is missed when its due date has passed and the
allocated payments have not covered it. **Days in arrears** run from the due
date of the oldest uncovered instalment.

Returned by the server with its reason in words, for the same reason as the
inbox's urgency: two clients computing it would be two answers. For example:
"2 instalments missed: ₦41,666 due 5 August, unpaid; ₦41,667 due 5 September,
₦20,000 paid." The frontend's `Loan.missed` and its arrears tab read this.

**Decided 2026-10-05:** the build specification's "no arrears state in the
product" means **fees**. It came from dropping society billing: there is no
invoice, so no society can be behind on one. Loan arrears are a different
thing and they exist. The specification now says so.

## 6. "Settled", when the ledger is the authority on the balance

**Nobody marks a loan settled.** A loan's condition is derived from the two
halves:

| Schedule | Ledger balance (derived) | Condition |
|---|---|---|
| complete | zero | **settled** |
| incomplete | zero | **settled early** (if the product allows prepayment; *Decision, society*) |
| complete or not | above zero, schedule fully due | **disagreement: underpaid** |
| any | below zero | **disagreement: overpaid**. The society owes the member. |

A **disagreement** is not resolved on the loan. The ledger wins on what is
owed, and the loan record never overrides it. It surfaces as an item in an
officer's queue (the inbox, with its reason). It is resolved by correcting the
MONEY, never by editing the loan:
- a missing repayment is posted;
- a wrong one is reversed;
- an overpayment is refunded as its own movement;
- a debt that will not be recovered is **written off**. That is a decision with
  its own approval (proposed 2-of-N, like a reversal over the threshold),
  posting Dr bad-debt expense / Cr `member_loan`. The balance reaches zero, and
  the condition then reads **written off**, not settled.

Each of those is an attributable ledger act with a reason. After it, the
condition follows by derivation. So "settled" can never be true while the
ledger says money is owed, and it can never be set by someone typing it.

## 6a. Write-off: the shape (APPROVED 2026-10-06)

A write-off is the society's decision that money owed **will not be
recovered**. It doesn't make the debt vanish. It records where the loss went,
who decided, and why, and it leaves the loan exactly as agreed.

**The quorum is a setting, not a number.** Each society sets
`societies.write_off_signatures_required` from its bye-laws. It is a number
from 1 to 9 with **no default**. Until a society has set it, every write-off is
refused by name (`write_off_quorum_unset`). Leaving it unset doesn't fall back
to some other number; it simply means "this society hasn't decided". This is
the same posture as the interest rate and the reversal charge. The number is
copied onto each write-off request when it's raised, so changing the setting
later never re-judges a decision already taken.

**The decision is an approval request** of a new kind, `loan_write_off`,
naming the loan:
- It is approved by `approval_status`, with signatures, rejections and expiry as built in 0007.
- The rejection reasons are Stage 5's four. `looks_wrong` is the natural one when a write-off itself seems wrong.
- **The borrower and the loan's guarantors never sign it.** The guarantors have a stake in whether the debt is written off; their liability is undecided, but the stake exists either way.
- A **reason** is required on the request itself, in words. A write-off is recorded only with the reason the society gave for it.

**The money:** a `loan_write_off` entry (a new movement kind) naming the loan.
- It debits a bad-debt expense account (a new account role, `loan_loss`) and credits the borrower's `member_loan` line.
- It is **for exactly the outstanding balance** at its value date: never partial, never more. A partial loss is a decision this shape doesn't make.
- It needs the approved write-off request, and **once** per loan.

**After a write-off:**
- **The condition reads `written_off`**, with its reason: *"Written off on {date}: {amount} was not recovered. {reason given}."* It is not "settled": the money was lost, not paid.
- **Repayments to the loan are refused** (`loan_written_off`).
- Money recovered later (from the borrower, or under a guarantee once that liability is decided) is posted as its **own movement**, `loan_recovery`, to a recovery income account. It does not reopen the loan or quietly turn the write-off into an overpayment.
- **A mistaken write-off is undone the way any entry is**, by a reversal with its own approval. Nothing is ever deleted.

**Proposed rules (database-enforced, each to get a test):** quorum set and
snapshotted; request names a disbursed loan with a positive balance; borrower
and guarantors never sign; reason required; entry exactly the outstanding,
once, only on an approved request; no repayment after; recovery only on a
written-off loan.

**Decided 2026-10-06:**
1. **Any disbursed loan with money owed** can be written off, not only one
   whose schedule has ended. Carrying a debt known to be lost until a calendar
   date is bookkeeping theatre.
2. **The guarantors are barred from signing, alongside the borrower.** Their
   liability is undecided, which is exactly why they must not vote on whether
   the debt survives.
3. **One quorum per society, for now.** A single number is what a bye-law
   says today. Amount bands will come, as more settings, once someone
   specifies them.

**Held while building:**
- An unset quorum refuses **in words that say so**: "this society has not
  decided how many signatures a write-off needs". A bare refusal sends
  someone hunting a bug.
- The quorum is **copied onto the request when it is raised** and never
  re-read. The same point-in-time rule as the officer's post at posting; the
  code says so, because reading the current setting looks simpler.

## 7. What the tests would hold (once approved)

- **Schema:**
  - loan_id required on loan movements and refused on others;
  - one disbursement per loan, equal to its principal;
  - no repayment before disbursement, nor to another member's loan, nor across societies;
  - the schedule is immutable and sums to the principal;
  - guarantor consents are per person, and the count is met before the request is raised;
  - a guarantor is never the borrower.
- **Reads:**
  - outstanding is derived and agrees with the general ledger for `member_loan` (two reads, one record);
  - arrears and missed instalments for a fixture with partial payments;
  - each settled / settled-early / underpaid / overpaid / written-off condition, and every disagreement surfacing with its reason.
- **The discriminating question (finding 12)** for each: what would this test do if the decision had gone the other way?

## 8. Open decisions, by owner

| Decision | Owner |
|---|---|
| ~~Interest: none until set~~ | **Decided 2026-12-07: flat rate, split in proportion** (0059). Penalties: none until set |
| Charges on loan movements | Commercial |
| In-kind disbursement account | Tier 1 accountant |
| Guarantor liability; are their savings locked | Society bye-laws, Legal |
| May a guarantor read the loan they back? Built as **no** (borrower and officers only), recorded as a question, not a rule: defensible on privacy, arguable on fairness. Answered with guarantor liability. | Society, with the liability question |
| ~~May a signatory also guarantee the same loan~~ | **Decided: no**, in either order |
| Prepayment allowed (settled early) | Society |
| Write-off approval quorum | Society (proposed: as reversals over threshold) |
| ~~"No arrears state" applies to fees, not loans~~ | **Decided: fees only**; spec amended |
| Loans funding projects (requirements capture) | Later; routes through this same loan |
