//go:build tier1

// ACCEPTANCE TESTS — A MEMBER'S LOAN OVER HTTP, FROM APPLICATION TO REPAYMENT
// (0059, 0060, 0061). The products of their society; an application whose
// schedule the server writes, interest in proportion; guarantors who see what
// asked them and give their guarantee on their own PIN; the borrower sending
// it to the signatories; the borrower repaying from savings. Refusals by name.
package tier1

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
)

type loanPos struct {
	LoanId           string `json:"loanId"`
	InterestRateBp   int    `json:"interestRateBp"`
	InterestKobo     string `json:"interestKobo"`
	InterestPaidKobo string `json:"interestPaidKobo"`
	ApprovalStatus   *string
	Instalments      []struct {
		N            int    `json:"n"`
		DueOn        string `json:"dueOn"`
		AmountKobo   string `json:"amountKobo"`
		InterestKobo string `json:"interestKobo"`
	} `json:"instalments"`
}

type borrowAPI struct {
	*flatWorld
	api *mapi
}

func newBorrowAPI(t *testing.T) *borrowAPI {
	t.Helper()
	w := &borrowAPI{flatWorld: newFlatWorld(t), api: &mapi{srv: apiServer(t)}}
	fixture(t, one(`UPDATE societies SET withdrawal_signatures_required = 2, withdrawal_request_days = coalesce(withdrawal_request_days, 7) WHERE id = $1`, w.c.s.id),
		"the society's quorum and window")
	return w
}

func (w *borrowAPI) applyVia(t *testing.T, principal int64, asks []string) resp {
	t.Helper()
	return w.api.onTok(t, http.MethodPost, signIn(t, w.borrower), "/societies/"+w.c.s.id+"/loan-applications", map[string]any{
		"productId": w.product, "principalKobo": strconv.FormatInt(principal, 10), "termMonths": flatTerm,
		"purpose": "School fees", "guarantorMemberIds": asks, "pinProofId": stepUp(t, w.borrower, "loan_application")})
}

func (w *borrowAPI) applied(t *testing.T) loanPos {
	t.Helper()
	r := w.applyVia(t, flatPrincipal, w.both())
	if r.status != http.StatusCreated {
		t.Fatalf("REFUSED — the borrower's application: %d %s", r.status, r.body)
	}
	var p loanPos
	fixture(t, json.Unmarshal(r.body, &p), "the position")
	return p
}

func (w *borrowAPI) guaranteeVia(t *testing.T, loan, user string) resp {
	t.Helper()
	return w.api.onTok(t, http.MethodPost, signIn(t, user), "/loans/"+loan+"/guarantees", map[string]any{"pinProofId": stepUp(t, user, "guarantee")})
}

func TestApiBorrow01_ProductsAreForTheSocietysMembers(t *testing.T) {
	w := newBorrowAPI(t)
	r := w.api.onTok(t, http.MethodGet, signIn(t, w.borrower), "/societies/"+w.c.s.id+"/loan-products", nil)
	var l struct {
		Products []struct {
			Id             string `json:"id"`
			InterestRateBp int    `json:"interestRateBp"`
		} `json:"products"`
	}
	json.Unmarshal(r.body, &l)
	found := false
	for _, p := range l.Products {
		found = found || (p.Id == w.product && p.InterestRateBp == flatRate)
	}
	if r.status != http.StatusOK || !found {
		t.Fatalf("NOT LISTED — the society's products to its member: %d %s; want the 10%% product", r.status, r.body)
	}
	stranger := newChart(t).s.user("A member of another society")
	if r := w.api.onTok(t, http.MethodGet, signIn(t, stranger), "/societies/"+w.c.s.id+"/loan-products", nil); r.status != http.StatusNotFound {
		t.Fatalf("SHOWN — the products to someone with no record or post in the society: %d; want 404", r.status)
	}
}

func TestApiBorrow02_AnApplicationWritesTheScheduleWithItsInterest(t *testing.T) {
	w := newBorrowAPI(t)
	p := w.applied(t)
	first := refToday().AddDate(0, 1, 0).Format("2006-01-02")
	if p.InterestRateBp != flatRate || p.InterestKobo != strconv.FormatInt(flatInterest*flatTerm, 10) || len(p.Instalments) != flatTerm {
		t.Fatalf("WRONG LOAN — %+v; want 10%%, ₦2,000 interest, 10 instalments", p)
	}
	for _, in := range p.Instalments {
		if in.AmountKobo != strconv.FormatInt(flatEach, 10) || in.InterestKobo != strconv.FormatInt(flatInterest, 10) {
			t.Fatalf("WRONG INSTALMENT — %+v; want ₦2,000 and ₦200", in)
		}
	}
	if p.Instalments[0].DueOn != first {
		t.Fatalf("WRONG DATE — the first instalment falls due %s; want a month after today, %s", p.Instalments[0].DueOn, first)
	}
	if r := w.applyVia(t, 3*loanSavings+1, w.both()); r.status != http.StatusUnprocessableEntity || codeOf(r) != "loan_within_savings_multiple" {
		t.Fatalf("NOT NAMED — a kobo over three times savings: %d %s; want 422 loan_within_savings_multiple", r.status, r.body)
	}
}

func TestApiBorrow03_GuarantorsSeeAndGiveTheirGuarantee(t *testing.T) {
	w := newBorrowAPI(t)
	loan := w.applied(t).LoanId
	asked := func(user string) (bool, bool) {
		r := w.api.onTok(t, http.MethodGet, signIn(t, user), "/me/guarantee-requests", nil)
		var l struct {
			Requests []struct {
				LoanId     string `json:"loanId"`
				Guaranteed bool   `json:"guaranteed"`
			} `json:"requests"`
		}
		json.Unmarshal(r.body, &l)
		for _, q := range l.Requests {
			if q.LoanId == loan {
				return true, q.Guaranteed
			}
		}
		return false, false
	}
	if in, _ := asked(w.g1); !in {
		t.Fatalf("NOT LISTED — the loan that asked them, to a guarantor")
	}
	if in, _ := asked(w.borrower); in {
		t.Fatalf("LISTED — another member's guarantee request, to the borrower")
	}
	if r := w.guaranteeVia(t, loan, w.s1); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — a guarantee from a member the application did not ask: %d %s; want 404", r.status, r.body)
	}
	if r := w.guaranteeVia(t, loan, w.g1); r.status != http.StatusNoContent {
		t.Fatalf("REFUSED — the guarantee of a member it asked: %d %s", r.status, r.body)
	}
	if _, g := asked(w.g1); !g {
		t.Fatalf("NOT SHOWN — the guarantor's list does not say they guaranteed it")
	}
	if r := w.guaranteeVia(t, loan, w.g1); r.status != http.StatusConflict {
		t.Fatalf("TAKEN TWICE — a second guarantee by the same member: %d %s; want 409", r.status, r.body)
	}
}

func TestApiBorrow04_TheBorrowerSendsItToTheSignatories(t *testing.T) {
	w := newBorrowAPI(t)
	loan := w.applied(t).LoanId
	path := "/loans/" + loan + "/disbursement-request"
	if r := w.api.onTok(t, http.MethodPost, signIn(t, w.borrower), path, nil); r.status != http.StatusUnprocessableEntity || codeOf(r) != "loan_guarantors_met" {
		t.Fatalf("WRONG — sent with no guarantees: %d %s; want 422 loan_guarantors_met", r.status, r.body)
	}
	w.guaranteeVia(t, loan, w.g1)
	w.guaranteeVia(t, loan, w.g2)
	if r := w.api.onTok(t, http.MethodPost, signIn(t, w.g1), path, nil); r.status != http.StatusNotFound {
		t.Fatalf("SENT — by a guarantor, not the borrower: %d %s; want 404", r.status, r.body)
	}
	r := w.api.onTok(t, http.MethodPost, signIn(t, w.borrower), path, nil)
	var p loanPos
	json.Unmarshal(r.body, &p)
	if r.status != http.StatusCreated || p.ApprovalStatus == nil || *p.ApprovalStatus != "awaiting" {
		t.Fatalf("NOT SENT — the borrower's guaranteed loan: %d %s; want 201, awaiting", r.status, r.body)
	}
	if r := w.api.onTok(t, http.MethodPost, signIn(t, w.borrower), path, nil); r.status != http.StatusConflict {
		t.Fatalf("SENT TWICE — a second request while one is open: %d %s; want 409", r.status, r.body)
	}
}

func TestApiBorrow05_TheBorrowerRepaysFromSavings(t *testing.T) {
	w := newBorrowAPI(t)
	loan := w.disbursed(t)
	w.floor(t, 0)
	path := "/loans/" + loan + "/repayments"
	body := func(user string, kobo int64) map[string]any {
		return map[string]any{"amountKobo": strconv.FormatInt(kobo, 10), "pinProofId": stepUp(t, user, "loan_prepayment")}
	}
	if r := w.api.onTok(t, http.MethodPost, signIn(t, w.g1), path, body(w.g1, flatDue)); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — a repayment by a member who is not the borrower: %d %s; want 404", r.status, r.body)
	}
	r := w.api.onTok(t, http.MethodPost, signIn(t, w.borrower), path, body(w.borrower, flatDue))
	var p loanPos
	json.Unmarshal(r.body, &p)
	if r.status != http.StatusCreated || p.InterestPaidKobo != strconv.FormatInt(flatInterest, 10) {
		t.Fatalf("NOT REPAID — ₦2,200 from savings: %d %s; want 201 with ₦200 of interest repaid", r.status, r.body)
	}
	w.floor(t, w.savingsOf(t)-flatDue+1)
	if r := w.api.onTok(t, http.MethodPost, signIn(t, w.borrower), path, body(w.borrower, flatDue)); r.status != http.StatusUnprocessableEntity || codeOf(r) != "prepay_within_withdrawable" {
		t.Fatalf("NOT NAMED — a kobo more than may be withdrawn: %d %s; want 422 prepay_within_withdrawable", r.status, r.body)
	}
}
