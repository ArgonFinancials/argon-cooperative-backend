//go:build tier1

// ACCEPTANCE TESTS — A SOCIETY ON ITS OWN BANK RECORDS ITS LOANS' MONEY OVER
// HTTP (0072). The treasurer records the approved loan paid from the society's
// bank, once; a repayment paid in, split in the loan's ratio, recorded once
// under its Idempotency-Key; the chairman, without the recording duty, is
// told so; the borrower finds nothing; refusals by the database's name.
package tier1

import (
	"encoding/base64"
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

// 0075: a member reports a payment into the society's own bank with its
// receipt; the treasurer confirms it into their savings, once, or rejects
// another saying why. The receipt and the society's list are the member's
// and the executives', no one else's; the chairman, without the recording
// duty, is told so.
func TestApiBorrow07_AMembersPaymentReportIsConfirmedByAnExecutive(t *testing.T) {
	w := newBorrowAPI(t)
	fixture(t, ownBank(w.c.s.id), "the society on its own bank")
	ow := &ownLoanWorld{w.flatWorld}
	photo := base64.StdEncoding.EncodeToString(jpegReceipt)
	file := func(user, member, ref string) resp {
		return w.api.call(t, http.MethodPost, user, "/members/"+member+"/payment-reports", map[string]any{"purpose": "contribution",
			"amountKobo": "500000", "paidOn": lagosDay(0), "reference": ref, "receipt": map[string]any{"contentType": "image/jpeg", "dataBase64": photo}})
	}
	var rep struct {
		Id      string  `json:"id"`
		State   string  `json:"state"`
		Reason  *string `json:"reason"`
		EntryId *string `json:"entryId"`
	}
	if r := file(w.g1, w.bMem, "GTB/TRF/7788"); r.status != http.StatusNotFound {
		t.Fatalf("FILED — a guarantor reporting a payment for the borrower: %d %s; want 404", r.status, r.body)
	}
	r := file(w.borrower, w.bMem, "GTB/TRF/7788")
	json.Unmarshal(r.body, &rep)
	if r.status != http.StatusCreated || rep.State != "pending" {
		t.Fatalf("NOT FILED — the borrower's report of ₦5,000 paid into the society's bank: %d %s; want 201 pending", r.status, r.body)
	}
	id := rep.Id

	if r := w.api.call(t, http.MethodGet, w.g1, "/payment-reports/"+id+"/receipt", nil); r.status != http.StatusNotFound {
		t.Fatalf("SHOWN — the borrower's receipt to another member: %d %s; want 404", r.status, r.body)
	}
	var rc struct {
		DataBase64 string `json:"dataBase64"`
	}
	r = w.api.call(t, http.MethodGet, w.s1, "/payment-reports/"+id+"/receipt", nil)
	json.Unmarshal(r.body, &rc)
	if r.status != http.StatusOK || rc.DataBase64 != photo {
		t.Fatalf("NOT SHOWN — the receipt to the treasurer deciding it: %d; want 200 with the photo as sent", r.status)
	}
	if r := w.api.call(t, http.MethodGet, w.g1, "/societies/"+w.c.s.id+"/payment-reports", nil); r.status != http.StatusNotFound {
		t.Fatalf("LISTED — the society's reports to a member with no post: %d %s; want 404", r.status, r.body)
	}
	var list struct {
		Reports []struct {
			Id string `json:"id"`
		} `json:"reports"`
	}
	r = w.api.call(t, http.MethodGet, w.s1, "/societies/"+w.c.s.id+"/payment-reports?state=pending", nil)
	json.Unmarshal(r.body, &list)
	if r.status != http.StatusOK || len(list.Reports) != 1 || list.Reports[0].Id != id {
		t.Fatalf("NOT LISTED — the pending report to the treasurer: %d %s; want it alone", r.status, r.body)
	}

	decide := func(user, path string, body map[string]any) resp {
		body["pinProofId"] = stepUp(t, user, "contribution_record")
		return w.api.call(t, http.MethodPost, user, "/payment-reports/"+path, body)
	}
	if r := decide(w.s2, id+"/confirmation", map[string]any{}); r.status != http.StatusForbidden || codeOf(r) != "not_permitted" {
		t.Fatalf("CONFIRMED — by the chairman, who has no recording duty: %d %s; want 403 not_permitted", r.status, r.body)
	}
	before := ow.savingsOf(t)
	r = decide(w.s1, id+"/confirmation", map[string]any{})
	json.Unmarshal(r.body, &rep)
	if r.status != http.StatusCreated || rep.State != "confirmed" || rep.EntryId == nil || ow.savingsOf(t) != before+500000 {
		t.Fatalf("NOT CONFIRMED — the treasurer's confirmation: %d %s, savings %d from %d; want 201 confirmed, ₦5,000 more savings",
			r.status, r.body, ow.savingsOf(t), before)
	}
	if r := decide(w.s1, id+"/confirmation", map[string]any{}); r.status != http.StatusUnprocessableEntity || codeOf(r) != "payment_report_once" {
		t.Fatalf("DECIDED TWICE — the same report confirmed again: %d %s; want 422 payment_report_once", r.status, r.body)
	}

	r = file(w.borrower, w.bMem, "GTB/TRF/9911")
	json.Unmarshal(r.body, &rep)
	r = decide(w.s1, rep.Id+"/rejection", map[string]any{"reason": "No such credit on the statement"})
	json.Unmarshal(r.body, &rep)
	if r.status != http.StatusCreated || rep.State != "rejected" || rep.Reason == nil || *rep.Reason != "No such credit on the statement" {
		t.Fatalf("NOT REJECTED — the treasurer's rejection, saying why: %d %s; want 201 rejected with the reason", r.status, r.body)
	}
	r = w.api.call(t, http.MethodGet, w.borrower, "/members/"+w.bMem+"/payment-reports", nil)
	json.Unmarshal(r.body, &list)
	if r.status != http.StatusOK || len(list.Reports) != 2 {
		t.Fatalf("NOT LISTED — the borrower's own two reports: %d %s; want both", r.status, r.body)
	}
}

// 0076: the treasurer uploads the society's bank statement; each line reads
// with what explains it; a line is matched to its entry, or refused by name;
// a match undone. The chairman reads it but keeps no books; a member with no
// post finds nothing.
func TestApiBorrow08_AnExecutiveUploadsTheBankStatementAndMatchesIt(t *testing.T) {
	w := newBorrowAPI(t)
	fixture(t, ownBank(w.c.s.id), "the society on its own bank")
	ow := &ownLoanWorld{w.flatWorld}
	e := ow.inBooks(t, 500000, -2, "FBN/TRF/1001")
	body := map[string]any{"fileName": "firstbank-dec.csv", "periodFrom": lagosDay(-30), "periodTo": lagosDay(0), "lines": []map[string]any{
		{"valueDate": lagosDay(-2), "description": "TRF FROM ADA OBI", "reference": "FBN/TRF/1001", "direction": "in", "amountKobo": "500000"},
		{"valueDate": lagosDay(-1), "description": "SMS ALERT CHARGES", "direction": "out", "amountKobo": "20000"}}}
	base := "/societies/" + w.c.s.id + "/bank-statements"
	if r := w.api.call(t, http.MethodPost, w.s2, base, body); r.status != http.StatusForbidden || codeOf(r) != "not_permitted" {
		t.Fatalf("UPLOADED — by the chairman, who keeps no books: %d %s; want 403 not_permitted", r.status, r.body)
	}
	type line struct {
		Id               string  `json:"id"`
		Direction        string  `json:"direction"`
		AmountKobo       string  `json:"amountKobo"`
		MatchedEntryId   *string `json:"matchedEntryId"`
		SuggestedEntryId *string `json:"suggestedEntryId"`
	}
	var st struct {
		Id           string `json:"id"`
		OutKobo      string `json:"outKobo"`
		MatchedCount int    `json:"matchedCount"`
		Lines        []line `json:"lines"`
	}
	r := w.api.call(t, http.MethodPost, w.s1, base, body)
	json.Unmarshal(r.body, &st)
	if r.status != http.StatusCreated || len(st.Lines) != 2 || bsShow(st.Lines[0].SuggestedEntryId) != e ||
		st.Lines[1].Direction != "out" || st.Lines[1].AmountKobo != "20000" || st.OutKobo != "20000" {
		t.Fatalf("NOT AS GIVEN — the treasurer's upload: %d %s; want 201, line 1 suggesting %s, line 2 ₦200 out", r.status, r.body, e)
	}
	if r := w.api.call(t, http.MethodGet, w.g1, "/bank-statements/"+st.Id, nil); r.status != http.StatusNotFound {
		t.Fatalf("SHOWN — the society's statement to a member with no post: %d %s; want 404", r.status, r.body)
	}
	if r := w.api.call(t, http.MethodGet, w.s2, "/bank-statements/"+st.Id, nil); r.status != http.StatusOK {
		t.Fatalf("NOT SHOWN — the statement to the chairman: %d %s; want 200", r.status, r.body)
	}
	lines := "/bank-statement-lines/"
	if r := w.api.call(t, http.MethodPost, w.s1, lines+st.Lines[1].Id+"/match", map[string]any{"entryId": e}); r.status != http.StatusUnprocessableEntity || codeOf(r) != "bank_match_same_money" {
		t.Fatalf("NOT NAMED — ₦200 out matched to ₦5,000 in: %d %s; want 422 bank_match_same_money", r.status, r.body)
	}
	var l line
	r = w.api.call(t, http.MethodPost, w.s1, lines+st.Lines[0].Id+"/match", map[string]any{"entryId": e})
	json.Unmarshal(r.body, &l)
	if r.status != http.StatusCreated || bsShow(l.MatchedEntryId) != e {
		t.Fatalf("NOT MATCHED — line 1 to its entry: %d %s; want 201 matched to %s", r.status, r.body, e)
	}
	r = w.api.call(t, http.MethodPost, w.s1, lines+st.Lines[0].Id+"/unmatch", nil)
	l = line{}
	json.Unmarshal(r.body, &l)
	if r.status != http.StatusOK || l.MatchedEntryId != nil || bsShow(l.SuggestedEntryId) != e {
		t.Fatalf("NOT UNDONE — line 1's match: %d %s; want 200, unmatched, suggesting %s again", r.status, r.body, e)
	}
}
