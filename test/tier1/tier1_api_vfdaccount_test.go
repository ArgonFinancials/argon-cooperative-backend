//go:build tier1

// ACCEPTANCE TESTS — A MEMBER OPENS THEIR OWN VFD ACCOUNT OVER HTTP (0055).
// POST /members/{m}/vfd-account: the member, on their own PIN, gives their BVN
// and date of birth; they are sealed for the wallet worker and recorded with
// the BVN's last four only. The answer says "opening": the worker asks VFD,
// never this server. GET /members/{m}/vfd-account: the member's account, or
// where its opening stands, in the worker's words.
package tier1

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/argon/backend/internal/api"
	"github.com/argon/backend/internal/auth"
)

const testBVN = "22212345678"

type vfdAccountOut struct {
	State, BvnLast4, RequestedAt string
	AccountNumber, BankName      *string
	DecidedAt, Detail            *string
	Tier                         *int
	Upgrade                      *struct {
		State, NinLast4, RequestedAt string
		DecidedAt, Detail            *string
	}
}

// vfdMember: an active member of the money world who can sign in.
func vfdMember(t *testing.T, w *mworld, status string) (user, member string) {
	t.Helper()
	user = w.c.s.user(fmt.Sprintf("Opener %d", seq.Add(1)))
	fixture(t, db.QueryRow(bg(), `INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on, user_id)
		VALUES ($1, $2, $3, 'Adaeze Okonkwo', $4, $5, 'cash', '2020-01-01', $6) RETURNING id`,
		w.c.s.id, w.c.s.branch, fmt.Sprintf("V-%d", seq.Add(1)), fmt.Sprintf("+23481%08d", seq.Add(1)), status, user).Scan(&member), "the member")
	fixture(t, one(`INSERT INTO auth_credentials (user_id, pin_hash) VALUES ($1, $2)`, user, hashPIN("4827")), "the member's PIN")
	return
}

func (w *mapi) vfdAsk(t *testing.T, srv *httptest.Server, as, member, bvn, dob, proof string) resp {
	t.Helper()
	if proof == "" {
		proof = stepUp(t, as, "member_vfd_account")
	}
	on := *w
	on.srv = srv
	return on.call(t, http.MethodPost, as, "/members/"+member+"/vfd-account", map[string]string{"bvn": bvn, "dateOfBirth": dob, "pinProofId": proof})
}

func (w *mapi) vfdAccount(t *testing.T, as, member string) vfdAccountOut {
	t.Helper()
	r := w.call(t, http.MethodGet, as, "/members/"+member+"/vfd-account", nil)
	var out vfdAccountOut
	if r.status != http.StatusOK || json.Unmarshal(r.body, &out) != nil {
		t.Fatalf("NOT READ — the member's VFD account: %d %s", r.status, r.body)
	}
	return out
}

func vfdFrom(t *testing.T, r resp, status int, what string) vfdAccountOut {
	t.Helper()
	var out vfdAccountOut
	if r.status != status || json.Unmarshal(r.body, &out) != nil {
		t.Fatalf("REFUSED — %s: %d %s; want %d", what, r.status, r.body, status)
	}
	return out
}

// openingID: the member's latest request, as recorded.
func openingID(t *testing.T, member string) string {
	t.Helper()
	var id string
	fixture(t, db.QueryRow(bg(), `SELECT id::text FROM account_openings WHERE member_id = $1 ORDER BY requested_at DESC LIMIT 1`, member).Scan(&id), "the member's request")
	return id
}

func openings(t *testing.T, member string) int {
	t.Helper()
	var n int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM account_openings WHERE member_id = $1`, member).Scan(&n), "the member's requests")
	return n
}

// apiServerNoSeal: as apiServer, with no seal key configured.
func apiServerNoSeal(t *testing.T) *httptest.Server {
	t.Helper()
	var h http.Handler
	if brk, ok := os.LookupEnv("ARGON_TEST_API_FAKE"); ok {
		h = newFakeAPIWith(&fakeAPI{db: db, brk: brk, noSeal: true})
	} else {
		app, authp := rolePools(t, 0)
		svc, err := auth.New(auth.Deps{DB: authp, SMS: &fakeSMS{}, Notify: &fakeNotifier{}, CodeKey: []byte("test-code-key-not-a-secret"), Argon: testArgon})
		if err != nil {
			t.Fatalf("FIXTURE: cannot construct the auth service: %v", err)
		}
		if h, err = api.NewServer(api.Deps{DB: app, Auth: svc, CSRFKey: testCSRFKey, Email: testMail, SMS: testNoticeSMS, GateFile: testGateFile}); err != nil {
			t.Fatalf("FIXTURE: cannot construct the API: %v", err)
		}
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// The BVN goes in sealed for the wallet: only the wallet's key opens it, and
// the answer and the record keep its last four only.
func TestApiVfdAccount01_TheMemberAsksAndItIsSealedForTheWallet(t *testing.T) {
	w := newMoneyAPI(t)
	user, mem := vfdMember(t, w.mworld, "active")
	r := w.vfdAsk(t, w.srv, user, mem, testBVN, "1990-04-12", "")
	if bytes.Contains(r.body, []byte(testBVN)) {
		t.Fatalf("TOLD — the answer gives the whole BVN back: %s", r.body)
	}
	out := vfdFrom(t, r, http.StatusAccepted, "the member asking for their account")
	if out.State != "opening" || out.BvnLast4 != "5678" || out.RequestedAt == "" || out.AccountNumber != nil {
		t.Fatalf("WRONG ANSWER — %+v; want opening, last four 5678, when asked, no account yet", out)
	}
	var sealed []byte
	fixture(t, db.QueryRow(bg(), `SELECT sealed FROM account_openings WHERE id = $1`, openingID(t, mem)).Scan(&sealed), "the sealed copy")
	if bytes.Contains(sealed, []byte(testBVN)) || bytes.Contains(sealed, []byte("5678")) {
		t.Fatalf("NOT SEALED — the BVN is readable in what was stored")
	}
	d, err := testOpener.Open(sealed)
	if err != nil || d.BVN != testBVN || d.DOB.Format("2006-01-02") != "1990-04-12" {
		t.Fatalf("NOT SEALED FOR THE WALLET — the wallet's key does not open it to the BVN and date given (%v)", err)
	}
	if got := w.vfdAccount(t, user, mem); got.State != "opening" || got.BvnLast4 != "5678" {
		t.Fatalf("NOT SHOWN — the member reads %+v; want opening, 5678", got)
	}
}

// Another member is told nothing; the shape is checked before the proof is
// spent: the same proof then records the request.
func TestApiVfdAccount02_OnlyTheirOwnAndTheShapeFirst(t *testing.T) {
	w := newMoneyAPI(t)
	user, mem := vfdMember(t, w.mworld, "active")
	other, _ := vfdMember(t, w.mworld, "active")
	if r := w.vfdAsk(t, w.srv, other, mem, testBVN, "1990-04-12", ""); r.status != http.StatusNotFound {
		t.Fatalf("TOLD — another member asking for this member's account: %d %s; want 404", r.status, r.body)
	}
	if r := w.call(t, http.MethodGet, other, "/members/"+mem+"/vfd-account", nil); r.status != http.StatusNotFound {
		t.Fatalf("TOLD — another member reading this member's account: %d %s; want 404", r.status, r.body)
	}
	if n := openings(t, mem); n != 0 {
		t.Fatalf("RECORDED — %d requests from another member; want none", n)
	}
	proof := stepUp(t, user, "member_vfd_account")
	wantProblem(t, w.vfdAsk(t, w.srv, user, mem, "2221234567", "1990-04-12", proof), http.StatusUnprocessableEntity, "bad_bvn", "a BVN of ten digits")
	wantProblem(t, w.vfdAsk(t, w.srv, user, mem, "2221234567a", "1990-04-12", proof), http.StatusUnprocessableEntity, "bad_bvn", "a BVN with a letter")
	young := time.Now().AddDate(-15, 0, 0).Format("2006-01-02")
	wantProblem(t, w.vfdAsk(t, w.srv, user, mem, testBVN, young, proof), http.StatusUnprocessableEntity, "bad_date_of_birth", "a date of birth 15 years ago")
	wantProblem(t, w.vfdAsk(t, w.srv, user, mem, testBVN, "1899-12-31", proof), http.StatusUnprocessableEntity, "bad_date_of_birth", "a date of birth before 1900")
	vfdFrom(t, w.vfdAsk(t, w.srv, user, mem, testBVN, "1990-04-12", proof), http.StatusAccepted, "the same proof, once the details are right")
}

// One request at a time: a second while one waits is refused in words, not a 500.
func TestApiVfdAccount03_OneRequestAtATime(t *testing.T) {
	w := newMoneyAPI(t)
	user, mem := vfdMember(t, w.mworld, "active")
	vfdFrom(t, w.vfdAsk(t, w.srv, user, mem, testBVN, "1990-04-12", ""), http.StatusAccepted, "the first request")
	wantProblem(t, w.vfdAsk(t, w.srv, user, mem, testBVN, "1990-04-12", ""), http.StatusConflict, "opening_waiting", "a second request while the first waits")
	if n := openings(t, mem); n != 1 {
		t.Fatalf("RECORDED — %d requests; want the first only", n)
	}
}

// The read follows the wallet: refused in its words, then (asked again) opened
// with the account number.
func TestApiVfdAccount04_TheReadSaysWhatTheWalletRecorded(t *testing.T) {
	w := newMoneyAPI(t)
	bvn := freshBVN() // the drill runs this on the live data (2026-12-06)
	user, mem := vfdMember(t, w.mworld, "active")
	if got := w.vfdAccount(t, user, mem); got.State != "none" {
		t.Fatalf("WRONG STATE — %+v before any request; want none", got)
	}
	vfdFrom(t, w.vfdAsk(t, w.srv, user, mem, bvn, "1990-04-12", ""), http.StatusAccepted, "the first request")
	fixture(t, walletSays(openingID(t, mem), "refused"), "the wallet's refusal")
	got := w.vfdAccount(t, user, mem)
	if got.State != "refused" || got.Detail == nil || *got.Detail != "the date of birth does not match" || got.DecidedAt == nil {
		t.Fatalf("WRONG STATE — %+v; want refused, in the wallet's words, with when", got)
	}
	vfdFrom(t, w.vfdAsk(t, w.srv, user, mem, bvn, "1990-05-12", ""), http.StatusAccepted, "asking again after a refusal")
	fixture(t, walletOpens(w.c.s.id, mem, openingID(t, mem), bvn), "the wallet opening the account")
	got = w.vfdAccount(t, user, mem)
	var number string
	fixture(t, db.QueryRow(bg(), `SELECT account_number FROM vfd_accounts WHERE member_id = $1`, mem).Scan(&number), "the account")
	if got.State != "opened" || got.AccountNumber == nil || *got.AccountNumber != number || got.BankName == nil || *got.BankName == "" {
		t.Fatalf("WRONG STATE — %+v; want opened, account %s at VFD", got, number)
	}
}

// A server without the key says so, and records nothing it could not seal.
func TestApiVfdAccount05_NoKeyNoRequest(t *testing.T) {
	w := newMoneyAPI(t)
	user, mem := vfdMember(t, w.mworld, "active")
	wantProblem(t, w.vfdAsk(t, apiServerNoSeal(t), user, mem, testBVN, "1990-04-12", ""), http.StatusServiceUnavailable, "opening_unavailable", "a server with no seal key")
	if n := openings(t, mem); n != 0 {
		t.Fatalf("RECORDED — %d requests on a server with no key; want none", n)
	}
}

// An active member, on a proof for this act; one with an account is told so.
func TestApiVfdAccount06_RefusedInWords(t *testing.T) {
	w := newMoneyAPI(t)
	user, mem := vfdMember(t, w.mworld, "pending")
	wantProblem(t, w.vfdAsk(t, w.srv, user, mem, testBVN, "1990-04-12", ""), http.StatusForbidden, "member_not_active", "a member not yet active")
	user, mem = vfdMember(t, w.mworld, "active")
	wantProblem(t, w.vfdAsk(t, w.srv, user, mem, testBVN, "1990-04-12", stepUp(t, user, "member_bank_account")), http.StatusForbidden, "step_up_required", "a proof for another act")
	user, mem = vfdMember(t, w.mworld, "active")
	fixture(t, memberAccount(w.c.s.id, mem, vfdNumber(), fmt.Sprintf("C-%d", seq.Add(1))), "the member's account, already recorded")
	wantProblem(t, w.vfdAsk(t, w.srv, user, mem, testBVN, "1990-04-12", ""), http.StatusConflict, "account_exists", "a member who already has an account")
	if got := w.vfdAccount(t, user, mem); got.State != "opened" || got.AccountNumber == nil {
		t.Fatalf("WRONG STATE — %+v; want opened, with the account recorded", got)
	}
}

// ---- 0080: the member moves their account to tier 2 with their NIN ---------------

const testNIN = "70123456789"

func (w *mapi) upAsk(t *testing.T, srv *httptest.Server, as, member, nin, proof string) resp {
	t.Helper()
	if proof == "" {
		proof = stepUp(t, as, "member_tier_upgrade")
	}
	on := *w
	on.srv = srv
	return on.call(t, http.MethodPost, as, "/members/"+member+"/vfd-account/upgrade", map[string]string{"nin": nin, "pinProofId": proof})
}

// upMember: an active member with their own VFD account, recorded.
func upMember(t *testing.T, w *mapi) (user, member string) {
	t.Helper()
	user, member = vfdMember(t, w.mworld, "active")
	fixture(t, memberAccount(w.c.s.id, member, vfdNumber(), fmt.Sprintf("C-%d", seq.Add(1))), "the member's own account")
	return
}

func upgrades(t *testing.T, member string) int {
	t.Helper()
	var n int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM tier_upgrades WHERE member_id = $1`, member).Scan(&n), "the member's upgrades")
	return n
}

func upgradeID(t *testing.T, member string) string {
	t.Helper()
	var id string
	fixture(t, db.QueryRow(bg(), `SELECT id::text FROM tier_upgrades WHERE member_id = $1 ORDER BY requested_at DESC LIMIT 1`, member).Scan(&id), "the member's upgrade")
	return id
}

// The NIN goes in sealed for the wallet: only the wallet's key opens it, and
// the answer and the record keep its last four only. The account reads tier 1
// until VFD says otherwise.
func TestApiVfdAccount07_TheNINIsSealedForTheWallet(t *testing.T) {
	w := newMoneyAPI(t)
	user, mem := upMember(t, w)
	r := w.upAsk(t, w.srv, user, mem, testNIN, "")
	if bytes.Contains(r.body, []byte(testNIN)) {
		t.Fatalf("TOLD — the answer gives the whole NIN back: %s", r.body)
	}
	out := vfdFrom(t, r, http.StatusAccepted, "the member asking to move to tier 2")
	if out.State != "opened" || out.Tier == nil || *out.Tier != 1 || out.Upgrade == nil || out.Upgrade.State != "asking" || out.Upgrade.NinLast4 != "6789" {
		t.Fatalf("WRONG ANSWER — %+v; want opened, tier 1, the upgrade asking with last four 6789", out)
	}
	var sealed []byte
	fixture(t, db.QueryRow(bg(), `SELECT sealed FROM tier_upgrades WHERE id = $1`, upgradeID(t, mem)).Scan(&sealed), "the sealed copy")
	if bytes.Contains(sealed, []byte(testNIN)) {
		t.Fatalf("NOT SEALED — the NIN is readable in what was stored")
	}
	if nin, err := testOpener.OpenNIN(sealed); err != nil || nin != testNIN {
		t.Fatalf("NOT SEALED FOR THE WALLET — the wallet's key does not open it to the NIN given (%v)", err)
	}
}

// Another member is told nothing; the shape is checked before the proof is spent.
func TestApiVfdAccount08_TheUpgradeIsTheirOwnAndTheShapeFirst(t *testing.T) {
	w := newMoneyAPI(t)
	user, mem := upMember(t, w)
	other, _ := vfdMember(t, w.mworld, "active")
	if r := w.upAsk(t, w.srv, other, mem, testNIN, ""); r.status != http.StatusNotFound {
		t.Fatalf("TOLD — another member asking to upgrade this member's account: %d %s; want 404", r.status, r.body)
	}
	if n := upgrades(t, mem); n != 0 {
		t.Fatalf("RECORDED — %d upgrades asked by another member; want none", n)
	}
	proof := stepUp(t, user, "member_tier_upgrade")
	wantProblem(t, w.upAsk(t, w.srv, user, mem, "7012345678", proof), http.StatusUnprocessableEntity, "bad_nin", "a NIN of ten digits")
	wantProblem(t, w.upAsk(t, w.srv, user, mem, "7012345678x", proof), http.StatusUnprocessableEntity, "bad_nin", "a NIN with a letter")
	vfdFrom(t, w.upAsk(t, w.srv, user, mem, testNIN, proof), http.StatusAccepted, "the same proof, once the NIN is right")
}

// Refused in words: no account yet, one waiting, already on tier 2, not
// active. Once VFD upgrades it, the read says tier 2.
func TestApiVfdAccount09_UpgradeRefusedInWordsAndTheTierIsVFDs(t *testing.T) {
	w := newMoneyAPI(t)
	user, mem := vfdMember(t, w.mworld, "active")
	wantProblem(t, w.upAsk(t, w.srv, user, mem, testNIN, ""), http.StatusConflict, "no_account", "a member with no account of their own")
	user, mem = upMember(t, w)
	vfdFrom(t, w.upAsk(t, w.srv, user, mem, testNIN, ""), http.StatusAccepted, "the first request")
	wantProblem(t, w.upAsk(t, w.srv, user, mem, testNIN, ""), http.StatusConflict, "upgrade_waiting", "a second request while the first waits")
	fixture(t, walletUpgrades(upgradeID(t, mem), freshNIN()), "VFD's upgrade, recorded by the wallet")
	got := w.vfdAccount(t, user, mem)
	if got.Tier == nil || *got.Tier != 2 || got.Upgrade == nil || got.Upgrade.State != "upgraded" || got.Upgrade.DecidedAt == nil {
		t.Fatalf("WRONG STATE — %+v; want tier 2, the upgrade upgraded, with when", got)
	}
	wantProblem(t, w.upAsk(t, w.srv, user, mem, testNIN, ""), http.StatusConflict, "already_upgraded", "a member already on tier 2")
	user, mem = upMember(t, w)
	fixture(t, one(`UPDATE members SET status = 'suspended' WHERE id = $1`, mem), "the member suspended")
	wantProblem(t, w.upAsk(t, w.srv, user, mem, testNIN, ""), http.StatusForbidden, "member_not_active", "a suspended member")
}

// A server without the key says so, and records nothing it could not seal.
func TestApiVfdAccount10_NoKeyNoUpgrade(t *testing.T) {
	w := newMoneyAPI(t)
	user, mem := upMember(t, w)
	wantProblem(t, w.upAsk(t, apiServerNoSeal(t), user, mem, testNIN, ""), http.StatusServiceUnavailable, "upgrade_unavailable", "a server with no seal key")
	if n := upgrades(t, mem); n != 0 {
		t.Fatalf("RECORDED — %d upgrades on a server with no key; want none", n)
	}
}
