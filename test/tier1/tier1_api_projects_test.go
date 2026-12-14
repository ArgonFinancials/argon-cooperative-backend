//go:build tier1

// ACCEPTANCE TESTS — PROJECTS OVER HTTP (0066, 2026-12-09). An officer opens
// one; the society's members see it and move their savings into it, each
// seeing their own part; refusals are named; past its deadline it reads
// lapsed, and refunded once the refund has run.
package tier1

import (
	"encoding/json"
	"net/http"
	"testing"
)

type projectAPI struct {
	*projWorld
	api *mapi
}

type projectView struct {
	Id              string `json:"id"`
	State           string `json:"state"`
	CommittedKobo   string `json:"committedKobo"`
	MyCommittedKobo string `json:"myCommittedKobo"`
	Members         int    `json:"members"`
}

func newProjectAPI(t *testing.T) *projectAPI {
	t.Helper()
	return &projectAPI{projWorld: newProjWorld(t), api: &mapi{srv: apiServer(t)}}
}

func (w *projectAPI) call(t *testing.T, method, user, path string, body any, v any) resp {
	t.Helper()
	r := w.api.onTok(t, method, signIn(t, user), path, body)
	if v != nil {
		json.Unmarshal(r.body, v)
	}
	return r
}

func (w *projectAPI) openVia(t *testing.T, user string, v any) resp {
	t.Helper()
	var deadline string
	fixture(t, db.QueryRow(bg(), `SELECT (lagos_today() + 30)::text`).Scan(&deadline), "a deadline")
	return w.call(t, http.MethodPost, user, "/societies/"+w.c.s.id+"/projects",
		map[string]any{"name": "Rice for December", "description": "Bags of rice", "targetKobo": "1000000", "deadline": deadline,
			"pinProofId": stepUp(t, user, "project_open")}, v)
}

func (w *projectAPI) commitVia(t *testing.T, user, project, kobo string, v any) resp {
	t.Helper()
	return w.call(t, http.MethodPost, user, "/projects/"+project+"/commitments",
		map[string]any{"amountKobo": kobo, "pinProofId": stepUp(t, user, "project_commitment")}, v)
}

func TestApiProject01_AnOfficerOpensAndTheSocietySeesIt(t *testing.T) {
	w := newProjectAPI(t)
	var p projectView
	if r := w.openVia(t, w.s1, &p); r.status != http.StatusCreated || p.State != "open" || p.Id == "" {
		t.Fatalf("NOT OPENED — the treasurer opens a project: %d %s; want 201, open", r.status, r.body)
	}
	var list struct {
		Projects []projectView `json:"projects"`
	}
	if r := w.call(t, http.MethodGet, w.borrower, "/societies/"+w.c.s.id+"/projects", nil, &list); r.status != http.StatusOK ||
		len(list.Projects) != 1 || list.Projects[0].Id != p.Id {
		t.Fatalf("NOT SEEN — a member lists the society's projects: %d %s; want 200, the one project", r.status, r.body)
	}
	outsider := w.c.s.user("Not a member")
	if r := w.call(t, http.MethodGet, outsider, "/societies/"+w.c.s.id+"/projects", nil, nil); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — someone outside the society lists its projects: %d %s; want 404", r.status, r.body)
	}
	if r := w.openVia(t, w.borrower, nil); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — a member with no post opens a project: %d %s; want 404", r.status, r.body)
	}
}

func TestApiProject02_AMemberCommitsAndSeesTheirOwnPart(t *testing.T) {
	w := newProjectAPI(t)
	p := w.project(t)
	var after projectView
	if r := w.commitVia(t, w.borrower, p, "300000", &after); r.status != http.StatusOK || after.CommittedKobo != "300000" ||
		after.MyCommittedKobo != "300000" || after.Members != 1 {
		t.Fatalf("NOT COMMITTED — the borrower commits ₦3,000: %d %s; want 200, 300000 in, theirs 300000, one member", r.status, r.body)
	}
	var seen projectView
	if r := w.call(t, http.MethodGet, w.g1, "/projects/"+p, nil, &seen); r.status != http.StatusOK || seen.CommittedKobo != "300000" || seen.MyCommittedKobo != "0" {
		t.Fatalf("WRONG — another member reads the project: %d %s; want 200, 300000 in, theirs 0", r.status, r.body)
	}
	if r := w.commitVia(t, w.borrower, p, "800000", nil); r.status != http.StatusUnprocessableEntity || codeOf(r) != "project_commit_within_target" {
		t.Fatalf("NOT NAMED — more than the project still needs: %d %s; want 422 project_commit_within_target", r.status, r.body)
	}
}

func TestApiProject03_PastItsDeadlineItSaysWhatHappened(t *testing.T) {
	w := newProjectAPI(t)
	p := w.project(t)
	accepted(t, w.commit(t, w.borrower, "project_commitment", p, 300000, false), "the borrower commits ₦3,000")
	lapse(t, p)
	var v projectView
	if r := w.call(t, http.MethodGet, w.borrower, "/projects/"+p, nil, &v); r.status != http.StatusOK || v.State != "lapsed" {
		t.Fatalf("WRONG — a project past its deadline, before the refund: %d %s; want lapsed", r.status, r.body)
	}
	var n int
	fixture(t, db.QueryRow(bg(), `SELECT project_refund_expired($1)`, w.c.s.id).Scan(&n), "the refund")
	if r := w.call(t, http.MethodGet, w.borrower, "/projects/"+p, nil, &v); r.status != http.StatusOK || v.State != "refunded" || v.MyCommittedKobo != "0" {
		t.Fatalf("WRONG — after the refund: %d %s; want refunded, theirs 0", r.status, r.body)
	}
	if r := w.commitVia(t, w.borrower, p, "100000", nil); r.status != http.StatusUnprocessableEntity || codeOf(r) != "project_commit_open" {
		t.Fatalf("NOT NAMED — committing after the deadline: %d %s; want 422 project_commit_open", r.status, r.body)
	}
}

// 0067: an officer names the supplier's account and, once VFD has found it,
// asks the signatories to pay; the project then reads paying, with its payee
// and the request the signatories sign.
func TestApiProject04_AnOfficerNamesThePayeeAndAsksForThePayout(t *testing.T) {
	pw := newPayWorld(t)
	w := &projectAPI{projWorld: pw.projWorld, api: &mapi{srv: apiServer(t)}}
	type payeeView struct {
		AccountNumber string `json:"accountNumber"`
		Checked       bool   `json:"checked"`
		Found         bool   `json:"found"`
		VfdName       string `json:"vfdName"`
	}
	var named struct {
		projectView
		Payee           *payeeView `json:"payee"`
		PayoutRequestId string     `json:"payoutRequestId"`
	}
	if r := w.call(t, http.MethodPut, pw.sec, "/projects/"+pw.p+"/payee", map[string]any{"accountNumber": payeeAcct, "bankCode": testBank,
		"payeeName": "Rice Sellers Ltd", "pinProofId": stepUp(t, pw.sec, "project_payee")}, &named); r.status != http.StatusOK ||
		named.Payee == nil || named.Payee.AccountNumber != payeeAcct || named.Payee.Checked {
		t.Fatalf("NOT NAMED — the secretary names the supplier's account: %d %s; want 200 with the payee, unchecked", r.status, r.body)
	}
	ask := func() resp {
		return w.call(t, http.MethodPost, pw.sec, "/projects/"+pw.p+"/payout", map[string]any{"pinProofId": stepUp(t, pw.sec, "project_payout_request")}, &named)
	}
	if r := ask(); r.status != http.StatusUnprocessableEntity || codeOf(r) != "project_payout_needs_payee" {
		t.Fatalf("NOT NAMED — a payout before VFD has found the payee: %d %s; want 422 project_payout_needs_payee", r.status, r.body)
	}
	vfdSays(t, pw.p, true)
	if r := ask(); r.status != http.StatusCreated || named.State != "paying" || named.PayoutRequestId == "" ||
		named.Payee == nil || !named.Payee.Found || named.Payee.VfdName == "" {
		t.Fatalf("NOT ASKED — the payout once VFD found the payee: %d %s; want 201, paying, the request, the payee found", r.status, r.body)
	}
}

// 0073: a society on its own bank: the payee named is what the signatories
// sign, no VFD check; the treasurer records the payment from the society's
// bank; the chairman, without the recording duty, is told so; once.
func TestApiProject05_AnOwnBankSocietyRecordsThePaymentToTheSupplier(t *testing.T) {
	pw := newOwnPayWorld(t)
	w := &projectAPI{projWorld: pw.projWorld, api: &mapi{srv: apiServer(t)}}
	var v struct {
		projectView
		PayoutRequestId string `json:"payoutRequestId"`
	}
	if r := w.call(t, http.MethodPut, pw.sec, "/projects/"+pw.p+"/payee", map[string]any{"accountNumber": payeeAcct, "bankCode": testBank,
		"payeeName": "Rice Sellers Ltd", "pinProofId": stepUp(t, pw.sec, "project_payee")}, &v); r.status != http.StatusOK {
		t.Fatalf("NOT NAMED — the secretary names the supplier's account: %d %s", r.status, r.body)
	}
	if r := w.call(t, http.MethodPost, pw.sec, "/projects/"+pw.p+"/payout", map[string]any{"pinProofId": stepUp(t, pw.sec, "project_payout_request")}, &v); r.status != http.StatusCreated || v.PayoutRequestId == "" {
		t.Fatalf("NOT ASKED — the payout on its own bank, the payee not checked by VFD: %d %s; want 201", r.status, r.body)
	}
	fixture(t, pw.c.s.sign(v.PayoutRequestId, pw.s1Mem, "treasurer"), "the treasurer signs")
	fixture(t, pw.c.s.sign(v.PayoutRequestId, pw.s2Mem, "chairman"), "the chairman signs, the last")
	record := func(user string) resp {
		return w.call(t, http.MethodPost, user, "/projects/"+pw.p+"/payout-record", map[string]any{"reference": "FBN/TRF/RICE-001",
			"valueDate": lagosDay(0), "pinProofId": stepUp(t, user, "withdrawal_payout")}, &v)
	}
	if r := record(pw.borrower); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — a member who is no officer recording it: %d %s; want 404", r.status, r.body)
	}
	if r := record(pw.s2); r.status != http.StatusForbidden || codeOf(r) != "not_permitted" {
		t.Fatalf("RECORDED — by the chairman, who has no recording duty: %d %s; want 403 not_permitted", r.status, r.body)
	}
	if r := record(pw.s1); r.status != http.StatusCreated || v.State != "paid" {
		t.Fatalf("NOT RECORDED — the treasurer's record of the supplier paid: %d %s; want 201, paid", r.status, r.body)
	}
	if r := record(pw.s1); r.status != http.StatusUnprocessableEntity || codeOf(r) != "project_record_needs_hold" {
		t.Fatalf("RECORDED TWICE — the same payout again: %d %s; want 422 project_record_needs_hold", r.status, r.body)
	}
}
