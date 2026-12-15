//go:build tier1

// ACCEPTANCE TESTS — THE REDESIGN'S READS OVER HTTP (2026-12-08). The register
// shows each member's savings and account tier; a loan, its guarantees given
// and not withdrawn; officers read the society's rules and their history; a
// member finds fellow members to ask as guarantors (names and numbers, ten at
// most, never themselves, never an exited member); contributions by month,
// net of reversals, counted without them.
package tier1

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"
)

type readsAPI struct {
	*paidWorld
	api *mapi
}

func newReadsAPI(t *testing.T) *readsAPI {
	t.Helper()
	return &readsAPI{paidWorld: newPaidWorld(t, true), api: &mapi{srv: apiServer(t)}}
}

func (w *readsAPI) get(t *testing.T, user, path string, v any) resp {
	t.Helper()
	r := w.api.onTok(t, http.MethodGet, signIn(t, user), path, nil)
	if v != nil {
		json.Unmarshal(r.body, v)
	}
	return r
}

// namedMember: a member of w's society with a sign-in, named and in a status.
func (w *readsAPI) namedMember(t *testing.T, name, status string) (user, member, number string) {
	t.Helper()
	user = w.c.s.user(name)
	number = fmt.Sprintf("R-%d", seq.Add(1))
	fixture(t, db.QueryRow(bg(), `INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on, user_id)
		VALUES ($1, $2, $3, $4, $5, $6, 'cash', '2020-01-01', $7) RETURNING id`,
		w.c.s.id, w.c.s.branch, number, name, fmt.Sprintf("+23480%08d", seq.Add(1)), status, user).Scan(&member), "the member "+name)
	return
}

type regRowView struct {
	MemberId     string `json:"memberId"`
	MemberNumber string `json:"memberNumber"`
	SavingsKobo  string `json:"savingsKobo"`
	AccountTier  *int   `json:"accountTier"`
}

func (w *readsAPI) registerRow(t *testing.T, member string) regRowView {
	t.Helper()
	var number string
	fixture(t, db.QueryRow(bg(), `SELECT member_number FROM members WHERE id = $1`, member).Scan(&number), "the member's number")
	var page struct {
		Items []regRowView `json:"items"`
	}
	r := w.get(t, w.s1, "/societies/"+w.c.s.id+"/members?q="+url.QueryEscape(number), &page)
	for _, m := range page.Items {
		if m.MemberId == member {
			return m
		}
	}
	t.Fatalf("NOT FOUND — the member in the register: %d %s", r.status, r.body)
	return regRowView{}
}

func TestApiReads01_TheRegisterShowsSavingsAndTheAccountTier(t *testing.T) {
	w := newReadsAPI(t)
	var savings int64
	fixture(t, db.QueryRow(bg(), `SELECT savings_kobo FROM member_position($1)`, w.bMem).Scan(&savings), "the borrower's savings")
	row := w.registerRow(t, w.bMem)
	if savings == 0 || row.SavingsKobo != strconv.FormatInt(savings, 10) {
		t.Fatalf("WRONG SAVINGS — the register shows %q; want %d, their balance", row.SavingsKobo, savings)
	}
	if row.AccountTier != nil {
		t.Fatalf("WRONG TIER — %d for a member with no account of their own; want null", *row.AccountTier)
	}
	fixture(t, one(`INSERT INTO auth_credentials (user_id, pin_hash) VALUES ($1, $2) ON CONFLICT DO NOTHING`, w.borrower, hashPIN("4827")), "the borrower's PIN")
	id, err := askOpen(t, ask{actor: w.borrower, member: w.bMem})
	fixture(t, err, "the borrower asks for their account")
	fixture(t, walletOpens(w.c.s.id, w.bMem, id, freshBVN()), "VFD opens it")
	if row := w.registerRow(t, w.bMem); row.AccountTier == nil || *row.AccountTier != 1 {
		t.Fatalf("NO TIER — the register after VFD opened the member's account: %+v; want accountTier 1", row)
	}
}

func TestApiReads02_ALoanCountsGuaranteesGivenAndNotWithdrawn(t *testing.T) {
	w := newReadsAPI(t)
	loan, err := w.agreeFlat(even())
	fixture(t, err, "the loan")
	g1 := w.guaranteed(t, loan, w.g1, w.g1Mem)
	w.guaranteed(t, loan, w.g2, w.g2Mem)
	fixture(t, w.withdrawAs(t, w.g1, g1), "the first guarantor withdraws")
	var p struct {
		Received *int `json:"guaranteesReceived"`
		Required *int `json:"guaranteesRequired"`
	}
	r := w.get(t, w.borrower, "/loans/"+loan+"?asOf="+refToday().Format("2006-01-02"), &p)
	if r.status != http.StatusOK || p.Received == nil || p.Required == nil || *p.Received != 1 || *p.Required != 2 {
		t.Fatalf("WRONG GUARANTEES — %d %s; want 1 received of 2 required (one withdrawn)", r.status, r.body)
	}
}

func TestApiReads03_OfficersReadTheRulesAndTheirHistory(t *testing.T) {
	w := newReadsAPI(t)
	fixture(t, setCap(t, w.c.s.id, "request", 100000), "a limit of ₦1,000 a request")
	fixture(t, setQuorum(w.c.s.id, 2, opName, opHost, "Minutes 2026/14", today(t, 0), "The committee resolved two signatures for withdrawals"), "the quorum set")
	var rules struct {
		CapRequest *string `json:"withdrawalCapRequestKobo"`
		CapMonth   *string `json:"withdrawalCapMonthKobo"`
		Withdrawal *int    `json:"withdrawalSignaturesRequired"`
		Changes    []struct {
			NewValue      string  `json:"newValue"`
			ResolutionRef *string `json:"resolutionRef"`
		} `json:"changes"`
	}
	r := w.get(t, w.s1, "/societies/"+w.c.s.id+"/settings", &rules)
	if r.status != http.StatusOK || rules.Withdrawal == nil || *rules.Withdrawal != 2 {
		t.Fatalf("WRONG RULES — %d %s; want withdrawals at 2 signatures", r.status, r.body)
	}
	if len(rules.Changes) == 0 || rules.Changes[0].NewValue != "2" || rules.Changes[0].ResolutionRef == nil || *rules.Changes[0].ResolutionRef != "Minutes 2026/14" {
		t.Fatalf("NO HISTORY — %s; want the change to 2 first, on Minutes 2026/14", r.body)
	}
	if rules.CapRequest == nil || *rules.CapRequest != "100000" || rules.CapMonth != nil {
		t.Fatalf("WRONG LIMITS — %s; want ₦1,000 a request and no monthly limit", r.body)
	}
	if r := w.get(t, w.borrower, "/societies/"+w.c.s.id+"/settings", nil); r.status != http.StatusNotFound {
		t.Fatalf("SHOWN — the rules to a member with no post: %d; want 404", r.status)
	}
}

func TestApiReads04_AMemberFindsGuarantorsByNameOrNumber(t *testing.T) {
	w := newReadsAPI(t)
	caller, _, _ := w.namedMember(t, "Kelechi Abara Caller", "active")
	var eleventh string
	for i := 1; i <= 11; i++ {
		_, _, eleventh = w.namedMember(t, fmt.Sprintf("Kelechi Abara %02d", i), "active")
	}
	w.namedMember(t, "Kelechi Abara Gone", "exited")
	find := func(user, q string) (resp, []string) {
		var c struct {
			Candidates []struct {
				FullName     string `json:"fullName"`
				MemberNumber string `json:"memberNumber"`
			} `json:"candidates"`
		}
		r := w.get(t, user, "/societies/"+w.c.s.id+"/guarantor-candidates?q="+url.QueryEscape(q), &c)
		names := []string{}
		for _, x := range c.Candidates {
			names = append(names, x.FullName)
		}
		return r, names
	}
	if r, names := find(caller, "abara"); r.status != http.StatusOK || len(names) != 10 {
		t.Fatalf("WRONG LIST — %d, %d names for 11 matching members; want 200 and 10 at most: %v", r.status, len(names), names)
	}
	if _, names := find(caller, "Abara Caller"); len(names) != 0 {
		t.Fatalf("OFFERED — the caller as their own guarantor: %v", names)
	}
	if _, names := find(caller, "Abara Gone"); len(names) != 0 {
		t.Fatalf("OFFERED — an exited member as a guarantor: %v", names)
	}
	if _, names := find(caller, eleventh); len(names) != 1 || names[0] != "Kelechi Abara 11" {
		t.Fatalf("NOT FOUND — a member by their number %s: %v", eleventh, names)
	}
	stranger := newChart(t).s.user("A member of another society")
	if r, _ := find(stranger, "abara"); r.status != http.StatusNotFound {
		t.Fatalf("SEARCHED — the society's members by someone not a member: %d; want 404", r.status)
	}
	if r, _ := find(caller, "ab"); r.status != http.StatusBadRequest {
		t.Fatalf("ANSWERED — two letters: %d; want 400", r.status)
	}
}

func TestApiReads05_ContributionsByMonthNetOfReversals(t *testing.T) {
	w := newReadsAPI(t)
	var day string
	fixture(t, db.QueryRow(bg(), `SELECT ((auth_now() AT TIME ZONE 'Africa/Lagos')::date)::text`).Scan(&day), "today in Lagos")
	month := day[:7]
	contribute := func(kobo int64, on string) string {
		id, err := w.c.s.postEntry(entry{kind: "contribution_in", valueDate: on},
			line{acct: w.c.bank, kobo: kobo}, line{acct: w.c.savings, kobo: -kobo, member: w.bMem})
		fixture(t, err, "a contribution")
		return id
	}
	contribute(500000, day)
	twice := contribute(300000, day)
	_, err := w.c.s.postEntry(entry{kind: "contribution_in", valueDate: day, reverses: twice, reason: "Posted twice in error by the treasurer"},
		line{acct: w.c.bank, kobo: -300000}, line{acct: w.c.savings, kobo: 300000, member: w.bMem})
	fixture(t, err, "the reversal")
	var m struct {
		Months []struct {
			Period     string `json:"period"`
			AmountKobo string `json:"amountKobo"`
			Count      int    `json:"count"`
		} `json:"months"`
		Today struct {
			AmountKobo string `json:"amountKobo"`
			Count      int    `json:"count"`
		} `json:"today"`
	}
	r := w.get(t, w.s1, "/societies/"+w.c.s.id+"/reports/monthly-contributions?months=2", &m)
	if r.status != http.StatusOK || len(m.Months) != 2 || m.Months[1].Period != month {
		t.Fatalf("WRONG MONTHS — %d %s; want two, %s last", r.status, r.body, month)
	}
	if m.Months[1].AmountKobo != "500000" || m.Today.AmountKobo != "500000" {
		t.Fatalf("WRONG AMOUNT — %s; want ₦5,000 this month and today, the reversed ₦3,000 netted", r.body)
	}
	if m.Months[1].Count != 1 || m.Today.Count != 1 {
		t.Fatalf("WRONG COUNT — %s; want 1, the reversed contribution not counted", r.body)
	}
	if r := w.get(t, w.borrower, "/societies/"+w.c.s.id+"/reports/monthly-contributions", nil); r.status != http.StatusNotFound {
		t.Fatalf("SHOWN — the society's contributions to a member with no post: %d; want 404", r.status)
	}
}

type standingView struct {
	Members, SignedIn, DetailsSent, NotReached int
}

// codeFor: a login code for the member, written as the issuing would leave it
// (triggers off: the issuing's own rules are its suite's), used or not, with
// what came of sending it.
func codeFor(t *testing.T, user, member string, used bool, email, sms string) {
	t.Helper()
	fixture(t, asReplica(func(x pgx.Tx) error {
		var code string
		if err := x.QueryRow(bg(), `INSERT INTO enrolment_codes (user_id, member_id, code_digest, delivery, used_at)
			VALUES ($1, $2, encode(sha256(gen_random_uuid()::text::bytea), 'hex'), 'email', CASE WHEN $3 THEN now() END) RETURNING id`,
			user, member, used).Scan(&code); err != nil {
			return err
		}
		if email != "" {
			if _, err := x.Exec(bg(), `INSERT INTO email_sends (member_id, code_id, kind, sent_to, outcome, detail)
				VALUES ($1, CASE WHEN $2 = 'sent' THEN $3::uuid END, 'whole', 'm@example.com', $2, CASE WHEN $2 = 'failed' THEN 'bounced' END)`,
				member, email, code); err != nil {
				return err
			}
		}
		if sms != "" {
			if _, err := x.Exec(bg(), `INSERT INTO enrolment_sms_sends (code_id, sent_to, outcome) VALUES ($1, '+2348000000000', $2)`, code, sms); err != nil {
				return err
			}
		}
		return nil
	}), "a login code and its sends")
}

func TestApiReads06_OfficersSeeWhereMembersStandOnSigningIn(t *testing.T) {
	w := newReadsAPI(t)
	path := "/societies/" + w.c.s.id + "/members/standing"
	var before, after standingView
	if r := w.get(t, w.s1, path, &before); r.status != http.StatusOK {
		t.Fatalf("NOT SHOWN — to a signatory: %d %s", r.status, r.body)
	}
	u, m, _ := w.namedMember(t, "Standing Signed In", "active")
	codeFor(t, u, m, true, "failed", "") // used: signed in, whatever came of a send
	u, m, _ = w.namedMember(t, "Standing Emailed", "active")
	codeFor(t, u, m, false, "sent", "")
	u, m, _ = w.namedMember(t, "Standing Texted", "active")
	codeFor(t, u, m, false, "", "accepted")
	u, m, _ = w.namedMember(t, "Standing Every Send Failed", "active")
	codeFor(t, u, m, false, "failed", "refused")
	w.namedMember(t, "Standing Never Sent", "active")
	u, m, _ = w.namedMember(t, "Standing Exited", "exited")
	codeFor(t, u, m, false, "failed", "")
	r := w.get(t, w.s1, path, &after)
	got := standingView{after.Members - before.Members, after.SignedIn - before.SignedIn, after.DetailsSent - before.DetailsSent, after.NotReached - before.NotReached}
	if want := (standingView{5, 1, 2, 2}); r.status != http.StatusOK || got != want {
		t.Fatalf("WRONG STANDING — five members added (one signed in, two sent details, one whose every send failed, one never sent) and one who exited: %+v more; want %+v (%d %s)", got, want, r.status, r.body)
	}
	if after.SignedIn+after.DetailsSent+after.NotReached != after.Members {
		t.Fatalf("NOT EACH ONCE — %+v", after)
	}
	if r := w.get(t, w.borrower, path, nil); r.status != http.StatusNotFound {
		t.Fatalf("SHOWN — to a member with no post: %d; want 404", r.status)
	}
}

func TestApiReads07_AnExecutiveProposesARuleAndTheSignatoriesApproveIt(t *testing.T) {
	rw := newRuleWorld(t)
	w := &readsAPI{api: &mapi{srv: apiServer(t)}}
	call := func(user, method, path string, body, v any) resp {
		r := w.api.onTok(t, method, signIn(t, user), path, body)
		if v != nil {
			json.Unmarshal(r.body, v)
		}
		return r
	}
	type change struct {
		RequestId string `json:"requestId"`
		Setting   string `json:"setting"`
		NewValue  int64  `json:"newValue"`
		State     string `json:"state"`
	}
	propose := func(user string, v any) resp {
		return call(user, http.MethodPost, "/societies/"+rw.c.s.id+"/rule-changes", map[string]any{
			"pinProofId": stepUp(t, user, "rule_change_proposal"), "setting": "withdrawal_request_days", "value": 10,
			"resolutionRef": "AGM-2026-11", "resolutionDate": "2026-11-30", "reason": "members asked for longer"}, v)
	}
	var made change
	if r := propose(rw.sec, &made); r.status != http.StatusCreated || made.State != "awaiting" || made.NewValue != 10 || made.RequestId == "" {
		t.Fatalf("NOT PROPOSED — the secretary proposes ten days: %d %s; want 201, awaiting, 10", r.status, r.body)
	}
	if r := propose(rw.sec, nil); r.status != http.StatusUnprocessableEntity || codeOf(r) != "rule_change_one_at_a_time" {
		t.Fatalf("NOT SAID — a second proposal while the first waits: %d %s; want 422 rule_change_one_at_a_time", r.status, r.body)
	}
	if r := propose(rw.borrower, nil); r.status != http.StatusNotFound {
		t.Fatalf("PROPOSED — by a member with no post: %d %s; want 404", r.status, r.body)
	}
	var rules struct {
		Days      int      `json:"withdrawalRequestDays"`
		Proposals []change `json:"proposals"`
	}
	if r := call(rw.s1, http.MethodGet, "/societies/"+rw.c.s.id+"/settings", nil, &rules); r.status != http.StatusOK ||
		len(rules.Proposals) != 1 || rules.Proposals[0].RequestId != made.RequestId {
		t.Fatalf("NOT LISTED — the proposal on the rules: %d %s", r.status, r.body)
	}
	var appr struct {
		RuleChange *change `json:"ruleChange"`
	}
	if r := call(rw.s1, http.MethodGet, "/approvals/"+made.RequestId, nil, &appr); r.status != http.StatusOK ||
		appr.RuleChange == nil || appr.RuleChange.NewValue != 10 || appr.RuleChange.Setting != "withdrawal_request_days" {
		t.Fatalf("NOT SHOWN — the change on its approval: %d %s", r.status, r.body)
	}
	fixture(t, rw.c.s.sign(made.RequestId, rw.s1Mem, "treasurer"), "the treasurer signs")
	fixture(t, rw.c.s.sign(made.RequestId, rw.s2Mem, "chairman"), "the chairman signs")
	if r := call(rw.s1, http.MethodGet, "/societies/"+rw.c.s.id+"/settings", nil, &rules); r.status != http.StatusOK ||
		rules.Days != 10 || len(rules.Proposals) != 1 || rules.Proposals[0].State != "approved" {
		t.Fatalf("NOT CARRIED OUT — after both signatures: %d %s; want 10 days, the proposal approved", r.status, r.body)
	}
}

func TestApiReads08_ALoanProductsRateIsProposedOnTheProduct(t *testing.T) {
	lw := newLoanRuleWorld(t)
	w := &readsAPI{api: &mapi{srv: apiServer(t)}}
	_, err := db.Exec(bg(), `SELECT operator_set_loan_min_membership($1, 6, $2, $3, 'Minutes 2026/21', current_date, 'six months first')`, lw.c.s.id, opName, opHost)
	fixture(t, err, "six months' membership before borrowing")
	var made struct {
		ProductId   *string `json:"productId"`
		ProductName *string `json:"productName"`
		NewValue    int64   `json:"newValue"`
	}
	r := w.api.onTok(t, http.MethodPost, signIn(t, lw.sec), "/societies/"+lw.c.s.id+"/rule-changes", map[string]any{
		"pinProofId": stepUp(t, lw.sec, "rule_change_proposal"), "setting": "loan_rate_bp", "value": 500, "productId": lw.product,
		"resolutionRef": "AGM-2026-12", "resolutionDate": "2026-11-30", "reason": "the members agreed 5%"})
	json.Unmarshal(r.body, &made)
	if r.status != http.StatusCreated || made.ProductId == nil || *made.ProductId != lw.product || made.ProductName == nil || made.NewValue != 500 {
		t.Fatalf("NOT PROPOSED — 5%% on the flat-rate product: %d %s; want 201 naming the product", r.status, r.body)
	}
	var rules struct {
		Months int `json:"loanMinMembershipMonths"`
	}
	r = w.api.onTok(t, http.MethodGet, signIn(t, lw.s1), "/societies/"+lw.c.s.id+"/settings", nil)
	json.Unmarshal(r.body, &rules)
	if r.status != http.StatusOK || rules.Months != 6 {
		t.Fatalf("NOT SHOWN — the months of membership before borrowing: %d %s; want 6", r.status, r.body)
	}
}

// 0077: an executive proposes the society's contribution due day over HTTP;
// the officers read the society's contribution and project rules.
func TestApiReads09_ContributionAndProjectRulesAreProposedAndRead(t *testing.T) {
	lw := newLoanRuleWorld(t)
	w := &readsAPI{api: &mapi{srv: apiServer(t)}}
	r := w.api.onTok(t, http.MethodPost, signIn(t, lw.sec), "/societies/"+lw.c.s.id+"/rule-changes", map[string]any{
		"pinProofId": stepUp(t, lw.sec, "rule_change_proposal"), "setting": "contribution_due_day", "value": 12,
		"resolutionRef": "AGM-2026-12", "resolutionDate": "2026-11-30", "reason": "contributions by the 12th"})
	if r.status != http.StatusCreated {
		t.Fatalf("NOT PROPOSED — the 12th as the due day: %d %s; want 201", r.status, r.body)
	}
	for setting, v := range map[string]int64{"contribution_due_day": 12, "contribution_reminder_days": 2, "project_payout_quorum": 3, "project_deadline_days": 30} {
		setRule(t, lw.c.s.id, setting, v)
	}
	var rules struct {
		Due      *int `json:"contributionDueDay"`
		Remind   *int `json:"contributionReminderDays"`
		Quorum   *int `json:"projectPayoutSignaturesRequired"`
		Deadline *int `json:"projectDeadlineDays"`
	}
	r = w.api.onTok(t, http.MethodGet, signIn(t, lw.s1), "/societies/"+lw.c.s.id+"/settings", nil)
	json.Unmarshal(r.body, &rules)
	if r.status != http.StatusOK || rules.Due == nil || *rules.Due != 12 || rules.Remind == nil || *rules.Remind != 2 ||
		rules.Quorum == nil || *rules.Quorum != 3 || rules.Deadline == nil || *rules.Deadline != 30 {
		t.Fatalf("NOT SHOWN — the contribution and project rules: %d %s; want due the 12th, reminded 2 days before, 3 signatures, 30 days", r.status, r.body)
	}
}
