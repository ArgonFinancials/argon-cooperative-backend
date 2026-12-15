//go:build tier1

// THE MUTATION VEHICLE FOR THE API TESTS — test code, NOT the API.
//
// A reference implementation of GET /members/{id}/statement, mounted through
// the GENERATED router and strict-server types (so it already conforms to
// api/openapi.yaml), and breakable one named way per run
// (ARGON_TEST_API_FAKE=<break>). With no break it shows the tests are
// satisfiable; the real handlers live in internal/api and must pass the same
// tests on their own.
//
// Breaks:
//
//	member_sees_attribution  the member projection carries postedBy
//	officer_unattributed     the officer projection omits postedBy
//	two_queries              the officer's statement is a separate query that drops reversals
//	auditor_refused          (over-strict) the read-only auditor may not read statements
//	member_refused           (over-strict) a member may not read their own statement
//	charges_summed           every charge component returned as one combined line
//	charges_two_roles_only   only the partner's and Argon's lines are read: VAT and the levy vanish (the real handler until 2026-10-22)
//	period_drops_vat_levy    the period's VAT and levy totals read zero
//	charges_reversed_order   every component present and right, sent levy first (the order a client renders)
//	gross_skips_levy         every charge line shown, the levy left out of the gross (finding 55's gross, lines intact)
//	refund_as_charge         charge amounts unsigned: a refund reads as another charge
//	value_date_filled        a NULL value date is sent as the posting date
//	balance_contract_sign    balances sent §0-signed (in credit = negative)
//	direction_from_bank      direction read from a bank line ("in" when there is none)
//	unordered                rows ordered by entry id, not value date then posting time
//	posting_order            rows ordered by posting time, not value date (pre-2026-10-05)
//	money_as_numbers         money fields sent as JSON numbers
//	nil_slices               empty lists sent as null
//	period_ignored           from/to ignored
//	period_by_posting        from/to compare the posting date, not the value date (pre-2026-10-05)
//	leak_other_lines         every savings line of the entry is summed, other members' included
//	any_member_reads         any member of the society may read any member's statement
//	officer_any_society      an officer of ANY society may read
//	officer_ever             a post held at any time counts, not just now
//	not_found_says_why       a refusal says "not permitted" (distinguishable from "no such member")
//	ended_session_ok         an ended session still authenticates
//	period_totals_swapped    the period's partner and margin totals are swapped
package tier1

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/argon/backend/internal/api"
	"github.com/argon/backend/internal/auth"
)

type (
	ctxUser  struct{}
	ctxToken struct{}
)

type fakeAPI struct {
	db     *pgxpool.Pool
	brk    string
	noAuth bool      // started without an auth service, as the deployed binary is for now
	deps   auth.Deps // the reference auth service's dependencies (sign-in); defaults in authDeps
	// csrfKey: the server's CSRF key (apifake_session_test.go); the test key
	// unless the test sets its own. A fake built by newFakeServer with none
	// refuses to start, as the real server must.
	csrfKey []byte
	// webhook: how VFD's notifications are taken (apifake_webhook_test.go).
	webhook api.Webhook
	// noEmail: started with no email sender (0034), as a server is until SES is set up.
	noEmail bool
	// noSeal: started with no seal key (0055): asking for an account answers 503.
	noSeal bool
}

// The paths that need no session, as in the real server.
var fakePublic = map[string]bool{"/healthz": true, "/auth/sign-in": true, "/auth/codes/verify": true, "/auth/enrol": true, api.WebhookPath: true}

func newFakeAPI(pool *pgxpool.Pool, brk string) http.Handler {
	return newFakeAPIWith(&fakeAPI{db: pool, brk: brk})
}

func newFakeAPIWith(f *fakeAPI) http.Handler {
	if f.csrfKey == nil {
		f.csrfKey = testCSRFKey
	}
	if firstKey == nil {
		firstKey = f.csrfKey
	}
	opts := api.ChiServerOptions{ErrorHandlerFunc: api.RequestError} // the router's own errors in the one format
	if f.brk == "router_errors_plain" {
		opts = api.ChiServerOptions{} // the generated default: text/plain
	}
	h := api.HandlerWithOptions(api.NewStrictHandlerWithOptions(f, []api.StrictMiddlewareFunc{f.appCookies}, api.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: api.RequestError, ResponseErrorHandlerFunc: api.ResponseError}), opts)
	return f.applicationLayer(h, f.keepRawBody(f.sessionLayer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := f.caller(r)
		if !ok {
			user, ok = f.deviceCaller(r) // device_cookie_authenticates only
		}
		if (fakePublic[r.URL.Path] && !(f.brk == "enrol_not_public" && r.URL.Path == "/auth/enrol")) || (f.brk == "no_token_reaches" && r.Header.Get("Authorization") == "") || (f.brk == "me_public" && r.URL.Path == "/me" && r.Header.Get("Authorization") == "") {
			ok = true // no_token_reaches: a request with no token reaches the handlers as nobody
		}
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(api.Problem{Code: "unauthenticated", Message: "sign in again"})
			return
		}
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		r = r.WithContext(context.WithValue(context.WithValue(r.Context(), ctxUser{}, user), ctxToken{}, tok))
		// books_asof_optional: a trial balance with no asOf is served as at
		// "today" instead of refused. (The router refuses a missing required
		// parameter before any handler, so the break has to act before it.)
		isLoans := strings.HasPrefix(r.URL.Path, "/loans/") || strings.HasSuffix(r.URL.Path, "/loans")
		if ((f.brk == "books_asof_optional" && strings.HasSuffix(r.URL.Path, "/trial-balance")) ||
			(f.brk == "loans_asof_optional" && isLoans)) && r.URL.Query().Get("asOf") == "" {
			q := r.URL.Query()
			q.Set("asOf", time.Now().Format("2006-01-02"))
			r.URL.RawQuery = q.Encode()
		}
		// money_key_optional: a contribution with no Idempotency-Key is given
		// one (the router refuses a missing required header before any handler).
		if f.brk == "req_key_optional" && strings.HasSuffix(r.URL.Path, "/withdrawal-requests") && r.Method == http.MethodPost && r.Header.Get("Idempotency-Key") == "" {
			r.Header.Set("Idempotency-Key", "AUTO-"+digest()[:16])
		}
		if f.brk == "money_key_optional" && strings.HasSuffix(r.URL.Path, "/contributions") && r.Header.Get("Idempotency-Key") == "" {
			r.Header.Set("Idempotency-Key", "AUTO-"+digest()[:16])
		}
		if f.brk != "money_as_numbers" {
			h.ServeHTTP(w, r)
			return
		}
		rec := &recorder{header: http.Header{}}
		h.ServeHTTP(rec, r)
		body := regexp.MustCompile(`("[A-Za-z]*Kobo"):"(-?[0-9]+)"`).ReplaceAll(rec.buf.Bytes(), []byte(`$1:$2`))
		for k, v := range rec.header {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.status)
		w.Write(body)
	}))))
}

type recorder struct {
	header http.Header
	buf    bytes.Buffer
	status int
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) Write(b []byte) (int, error) { return r.buf.Write(b) }
func (r *recorder) WriteHeader(s int)           { r.status = s }

func (f *fakeAPI) caller(r *http.Request) (string, bool) {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if tok == "" {
		return "", false
	}
	var user string
	q := `SELECT user_id::text FROM auth_sessions WHERE token_digest = $1 AND session_valid($1)`
	if f.brk == "ended_session_ok" {
		q = `SELECT user_id::text FROM auth_sessions WHERE token_digest = $1`
	}
	if err := f.db.QueryRow(r.Context(), q, auth.TokenDigest(tok)).Scan(&user); err != nil {
		return "", false
	}
	return user, true
}

var notFound = api.GetMemberStatement404JSONResponse{Code: "not_found", Message: "no such member"}

func (f *fakeAPI) GetMemberStatement(ctx context.Context, req api.GetMemberStatementRequestObject) (api.GetMemberStatementResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	var m struct {
		id, number, name, society string
		user                      *string
	}
	if err := f.db.QueryRow(ctx, `SELECT id::text, member_number, full_name, society_id::text, user_id::text FROM members WHERE id = $1`,
		req.MemberId.String()).Scan(&m.id, &m.number, &m.name, &m.society, &m.user); err != nil {
		return notFound, nil
	}
	refuse := func() (api.GetMemberStatementResponseObject, error) {
		if f.brk == "not_found_says_why" {
			return api.GetMemberStatement404JSONResponse{Code: "not_permitted", Message: "you may not read this statement"}, nil
		}
		return notFound, nil
	}

	// Who may read, and which projection.
	projection := ""
	if m.user != nil && *m.user == caller && f.brk != "member_refused" {
		projection = "member"
	} else {
		term := `AND a.held_from <= current_date AND (a.held_until IS NULL OR a.held_until >= current_date)`
		if f.brk == "officer_ever" {
			term = ""
		}
		soc := `AND a.society_id = $2`
		if f.brk == "officer_any_society" {
			soc = `AND $2::text IS NOT NULL`
		}
		aud := ""
		if f.brk == "auditor_refused" {
			aud = `AND a.post <> 'internal_auditor'`
		}
		var officer bool
		f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM appointments a JOIN members am ON am.id = a.member_id
			WHERE am.user_id = $1 `+soc+` `+term+` `+aud+`)`, caller, m.society).Scan(&officer)
		if officer {
			projection = "officer"
		} else if f.brk == "any_member_reads" {
			var same bool
			f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE user_id = $1 AND society_id = $2)`, caller, m.society).Scan(&same)
			if same {
				projection = "member"
			}
		}
	}
	if projection == "" {
		return refuse()
	}

	// The ONE query (two_queries gives the officer a different one).
	savingsFilter := `l.member_id = $1`
	if f.brk == "leak_other_lines" {
		savingsFilter = `true`
	}
	extra := ""
	if f.brk == "two_queries" && projection == "officer" {
		extra = `AND e.reverses_id IS NULL`
	}
	order := `e.value_date NULLS FIRST, e.posted_at, e.id`
	switch f.brk {
	case "unordered":
		order = `e.id`
	case "posting_order":
		order = `e.posted_at, e.id`
	}
	rows, err := f.db.Query(ctx, `
		SELECT e.id::text, e.posted_at, e.value_date::text, e.kind::text, b.reference, e.reverses_id::text, e.adjusts_id::text, e.reason,
		       e.actor_user_id::text, e.actor_post::text, e.actor_post_label,
		       (SELECT coalesce(sum(l.amount_kobo), 0) FROM ledger_lines l JOIN accounts a ON a.id = l.account_id
		         WHERE l.entry_id = e.id AND a.role = 'member_savings' AND `+savingsFilter+`),
		       (SELECT coalesce(sum(l.amount_kobo), 0) FROM ledger_lines l WHERE l.entry_id = e.id AND l.charge_role = 'partner_charge'),
		       (SELECT coalesce(sum(l.amount_kobo), 0) FROM ledger_lines l WHERE l.entry_id = e.id AND l.charge_role = 'argon_margin'),
		       (SELECT coalesce(sum(l.amount_kobo), 0) FROM ledger_lines l WHERE l.entry_id = e.id AND l.charge_role = 'vat'),
		       (SELECT coalesce(sum(l.amount_kobo), 0) FROM ledger_lines l WHERE l.entry_id = e.id AND l.charge_role = 'statutory_levy'),
		       EXISTS (SELECT 1 FROM ledger_lines l JOIN accounts a ON a.id = l.account_id WHERE l.entry_id = e.id AND a.role = 'bank' AND l.amount_kobo < 0)
		  FROM ledger_entries e LEFT JOIN ledger_batches b ON b.id = e.batch_id
		 WHERE e.id IN (SELECT l.entry_id FROM ledger_lines l JOIN accounts a ON a.id = l.account_id
		                 WHERE l.member_id = $1 AND a.role = 'member_savings') `+extra+`
		 ORDER BY `+order, m.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var (
		out             []api.StatementRow
		opening, run    int64
		partner, margin int64
		vat, levy       int64
	)
	if f.brk != "nil_slices" {
		out = []api.StatementRow{}
	}
	from, to := req.Params.From, req.Params.To
	for rows.Next() {
		var (
			id, kind                               string
			postedAt                               time.Time
			valueDate, ref, rev, adj, reason, post *string
			label                                  string
			actor                                  *string // null: the system (0028)
			sav, pc, am, vt, lv                    int64
			bankOut                                bool
		)
		if err := rows.Scan(&id, &postedAt, &valueDate, &kind, &ref, &rev, &adj, &reason, &actor, &post, &label, &sav, &pc, &am, &vt, &lv, &bankOut); err != nil {
			return nil, err
		}
		day := "" // the value date; undated is before every date
		if valueDate != nil {
			day = *valueDate
		}
		if f.brk == "period_by_posting" {
			day = postedAt.Format("2006-01-02")
		}
		if f.brk != "period_ignored" {
			if from != nil && (day == "" || day < from.Time.Format("2006-01-02")) {
				opening -= sav
				run -= sav
				continue
			}
			if to != nil && day != "" && day > to.Time.Format("2006-01-02") {
				continue
			}
		}
		if f.brk == "charges_two_roles_only" { // the defect until 2026-10-22: VAT and the levy unread
			vt, lv = 0, 0
		}
		run -= sav
		partner -= pc
		margin -= am
		vat -= vt
		levy -= lv
		if f.brk == "refund_as_charge" {
			partner += pc + abs(pc) // count every charge line as charged, refunds included
			margin += am + abs(am)
			vat += vt + abs(vt)
			levy += lv + abs(lv)
		}

		gross := abs(sav + pc + am + vt + lv)
		if f.brk == "gross_skips_levy" { // every line shown, the levy left out of the gross
			gross = abs(sav + pc + am + vt)
		}
		r := api.StatementRow{
			EntryId: uuidOf(id), PostedAt: postedAt, Kind: api.MovementKind(kind), Reference: ref,
			GrossKobo:          api.Magnitude(strconv.FormatInt(gross, 10)),
			SavingsLineKobo:    api.Kobo(strconv.FormatInt(sav, 10)),
			SavingsBalanceKobo: api.SavingsBalance(strconv.FormatInt(run, 10)),
			Reason:             reason,
		}
		if f.brk == "balance_contract_sign" {
			r.SavingsBalanceKobo = api.SavingsBalance(strconv.FormatInt(-run, 10))
		}
		if valueDate != nil {
			d, _ := time.Parse("2006-01-02", *valueDate)
			r.ValueDate = &openapi_types.Date{Time: d}
		} else if f.brk == "value_date_filled" {
			r.ValueDate = &openapi_types.Date{Time: postedAt}
		}
		r.Direction = "in"
		if sav > 0 {
			r.Direction = "out"
		}
		if f.brk == "direction_from_bank" { // the frontend's defect: "in" unless a BANK line is a credit
			r.Direction = "in"
			if bankOut {
				r.Direction = "out"
			}
		}
		if rev != nil {
			u := uuidOf(*rev)
			r.ReversesEntryId = &u
		}
		if adj != nil {
			u := uuidOf(*adj)
			r.AdjustsEntryId = &u
		}
		if f.brk != "nil_slices" {
			r.Charges = []api.ChargeLine{}
		}
		amt := func(v int64) api.Kobo {
			if f.brk == "refund_as_charge" {
				return api.Kobo(strconv.FormatInt(-abs(v), 10))
			}
			return api.Kobo(strconv.FormatInt(v, 10))
		}
		if f.brk == "charges_summed" && (pc != 0 || am != 0 || vt != 0 || lv != 0) {
			r.Charges = append(r.Charges, api.ChargeLine{Role: "argon_margin", AmountKobo: amt(pc + am + vt + lv)})
		} else {
			// Every component its own line, a zero component no line (D-03).
			for _, c := range []struct {
				role api.ChargeLineRole
				v    int64
			}{{"partner_charge", pc}, {"argon_margin", am}, {"vat", vt}, {"statutory_levy", lv}} {
				if c.v != 0 {
					r.Charges = append(r.Charges, api.ChargeLine{Role: c.role, AmountKobo: amt(c.v)})
				}
			}
			if f.brk == "charges_reversed_order" {
				slices.Reverse(r.Charges)
			}
		}
		attributed := projection == "officer"
		if f.brk == "member_sees_attribution" {
			attributed = true
		}
		if f.brk == "officer_unattributed" {
			attributed = false
		}
		if attributed {
			pb := api.PostedBy{PostLabel: label, UserId: uuidPtr(actor)}
			if post != nil {
				p := api.PostedByPost(*post)
				pb.Post = &p
			}
			r.PostedBy = &pb
		}
		out = append(out, r)
	}
	st := api.MemberStatement{
		BooksClosedThrough: f.fpClosedThrough(ctx, m.society),
		MemberId:           uuidOf(m.id), MemberNumber: m.number, MemberName: m.name, SocietyId: uuidOf(m.society),
		Projection: api.MemberStatementProjection(projection), From: from, To: to,
		OpeningSavingsBalanceKobo: api.SavingsBalance(strconv.FormatInt(opening, 10)),
		ClosingSavingsBalanceKobo: api.SavingsBalance(strconv.FormatInt(run, 10)),
		ChargedInPeriod: api.ChargedInPeriod{
			PartnerChargeKobo: api.SavingsBalance(strconv.FormatInt(partner, 10)),
			ArgonMarginKobo:   api.SavingsBalance(strconv.FormatInt(margin, 10)),
			VatKobo:           api.SavingsBalance(strconv.FormatInt(vat, 10)),
			StatutoryLevyKobo: api.SavingsBalance(strconv.FormatInt(levy, 10)),
		},
		Rows: out,
	}
	if f.brk == "period_drops_vat_levy" {
		st.ChargedInPeriod.VatKobo, st.ChargedInPeriod.StatutoryLevyKobo = "0", "0"
	}
	if f.brk == "period_totals_swapped" {
		st.ChargedInPeriod.PartnerChargeKobo, st.ChargedInPeriod.ArgonMarginKobo = st.ChargedInPeriod.ArgonMarginKobo, st.ChargedInPeriod.PartnerChargeKobo
	}
	if f.brk == "balance_contract_sign" {
		st.ClosingSavingsBalanceKobo = api.SavingsBalance(strconv.FormatInt(-run, 10))
	}
	return api.GetMemberStatement200JSONResponse(st), nil
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func uuidOf(s string) openapi_types.UUID {
	var u openapi_types.UUID
	u.UnmarshalText([]byte(s))
	return u
}

// The other paths in the spec, so the fake satisfies the generated interface.
// Not under test here.
func (f *fakeAPI) GetHealthz(context.Context, api.GetHealthzRequestObject) (api.GetHealthzResponseObject, error) {
	return api.GetHealthz200Response{}, nil
}

// PostLedgerBatch: see apifake_batch_test.go.
