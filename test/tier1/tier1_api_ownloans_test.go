//go:build tier1

// ACCEPTANCE TESTS — A SOCIETY ON ITS OWN BANK RECORDS ITS LOANS' MONEY OVER
// HTTP (0072). The treasurer records the approved loan paid from the society's
// bank, once; a repayment paid in, split in the loan's ratio, recorded once
// under its Idempotency-Key; the chairman, without the recording duty, is
// told so; the borrower finds nothing; refusals by the database's name.
package tier1

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
)

func TestApiBorrow06_AnExecutiveRecordsAnOwnBankLoansMoney(t *testing.T) {
	w := newBorrowAPI(t)
	fixture(t, ownBank(w.c.s.id), "the society on its own bank")
	loan := (&ownLoanWorld{w.flatWorld}).approved(t)
	base := "/societies/" + w.c.s.id + "/loans/" + loan
	out := func(user string) map[string]any {
		return map[string]any{"reference": loanRef, "valueDate": lagosDay(0), "pinProofId": stepUp(t, user, "withdrawal_payout")}
	}
	if r := w.api.call(t, http.MethodPost, w.borrower, base+"/disbursement", out(w.borrower)); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — the borrower, no officer, recording their own loan: %d %s; want 404", r.status, r.body)
	}
	if r := w.api.call(t, http.MethodPost, w.s2, base+"/disbursement", out(w.s2)); r.status != http.StatusForbidden || codeOf(r) != "not_permitted" {
		t.Fatalf("RECORDED — by the chairman, who has no recording duty: %d %s; want 403 not_permitted", r.status, r.body)
	}
	r := w.api.call(t, http.MethodPost, w.s1, base+"/disbursement", out(w.s1))
	var p struct {
		DisbursedOn      *string `json:"disbursedOn"`
		InterestPaidKobo string  `json:"interestPaidKobo"`
	}
	json.Unmarshal(r.body, &p)
	if r.status != http.StatusCreated || p.DisbursedOn == nil || *p.DisbursedOn != lagosDay(0) {
		t.Fatalf("NOT RECORDED — the treasurer's record of the loan paid from the bank: %d %s; want 201, disbursed today", r.status, r.body)
	}
	if r := w.api.call(t, http.MethodPost, w.s1, base+"/disbursement", out(w.s1)); r.status != http.StatusUnprocessableEntity || codeOf(r) != "loan_disbursed_once" {
		t.Fatalf("RECORDED TWICE — the same loan paid out again: %d %s; want 422 loan_disbursed_once", r.status, r.body)
	}

	key := "REPAY-" + digest()[:16]
	in := func(kobo int64, k string) resp {
		return w.api.callH(t, http.MethodPost, w.s1, base+"/repayments", map[string]any{"amountKobo": strconv.FormatInt(kobo, 10), "reference": "CASH-0042",
			"valueDate": lagosDay(0), "pinProofId": stepUp(t, w.s1, "contribution_record")}, map[string]string{"Idempotency-Key": k})
	}
	r = in(flatDue, key)
	json.Unmarshal(r.body, &p)
	if r.status != http.StatusCreated || p.InterestPaidKobo != strconv.FormatInt(flatInterest, 10) {
		t.Fatalf("NOT RECORDED — ₦2,200 paid in cash: %d %s; want 201 with ₦200 of interest repaid", r.status, r.body)
	}
	r = in(flatDue, key)
	json.Unmarshal(r.body, &p)
	if r.status != http.StatusOK || p.InterestPaidKobo != strconv.FormatInt(flatInterest, 10) {
		t.Fatalf("RECORDED AGAIN — a retry under the same key: %d %s; want 200, still ₦200 of interest repaid", r.status, r.body)
	}
	if r := in(flatPrincipal+flatInterest*flatTerm, "REPAY-"+digest()[:16]); r.status != http.StatusUnprocessableEntity || codeOf(r) != "loan_record_within_owed" {
		t.Fatalf("NOT NAMED — more than the loan still owes: %d %s; want 422 loan_record_within_owed", r.status, r.body)
	}
}
