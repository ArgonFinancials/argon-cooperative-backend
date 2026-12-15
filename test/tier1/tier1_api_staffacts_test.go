//go:build tier1

// API TESTS — THE OPERATOR'S ACTS, BY STAFF IN THE APP (stage 5, piece C2;
// 0051; the reviewer's decisions of 2026-11-28 and 2026-12-02). Against the
// real server, and (suite staff_api, --svc) against the reference in
// apifake_staffacts_test.go broken one named way per run.
//
//   - founding is a super admin's, and only behind the backup gate: backups
//     to s3://, a passing drill at most 8 days old, the gate's record at most
//     26 hours old; refused at the gate, nothing is spent;
//   - founding officers and settings: staff who may act on the society, on
//     their own PIN, the database's refusals told as written;
//   - a founding officer's code goes by SMS to the officer's own phone, is
//     the code the database holds the digest of, is never in the response,
//     and what came of the send is recorded; a refusal is said;
//   - officers see what staff did; nobody else does.
package tier1

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/argon/backend/internal/auth"
)

// testGateFile: the backup gate every API server in these tests reads (the
// real one through Deps.GateFile, the reference directly). Rewritten per test.
var testGateFile = filepath.Join(os.TempDir(), fmt.Sprintf("argon-test-backup-gate-%d", os.Getpid()))

// writeGate: the host's record, as write_backup_gate (deploy/lib.sh) writes it.
func writeGate(t *testing.T, store string, drillAge, fileAge time.Duration) {
	t.Helper()
	now := time.Now()
	drill, at := "drills/2026/11/30/drill-20261130T050000Z.ok", fmt.Sprint(now.Add(-drillAge).Unix())
	if drillAge < 0 {
		drill, at = "", ""
	}
	body := fmt.Sprintf("store=%s\ndrill=%s\ndrill_at=%s\nwritten_at=%d\n", store, drill, at, now.Add(-fileAge).Unix())
	fixture(t, os.WriteFile(testGateFile, []byte(body), 0o644), "the backup gate")
	t.Cleanup(func() { os.Remove(testGateFile) })
}

func gateOpen(t *testing.T) { writeGate(t, "s3://argon-backups/prod", 24*time.Hour, time.Hour) }

// codeShape: a one-time code standing on its own. Bounded so that a UUID's
// all-digit groups ("…-1234-5678-9012-3456…") are not taken for one: that
// matched by chance, about once in a few hundred responses (CI 49503989288).
var codeShape = regexp.MustCompile(`(?:^|[^0-9A-Za-z-])([0-9A-HJKMNP-TV-Z]{4}(?:-[0-9A-HJKMNP-TV-Z]{4}){3})(?:[^0-9A-Za-z-]|$)`)

// loginCodeIn: the first code standing in s, without what bounds it; "" if none.
func loginCodeIn(s string) string {
	if m := codeShape.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

// wholeDigest: a whole enrolment code's digest under the tests' code key, as
// the auth service computes it (internal/auth/codes.go), written out again
// here so the test does not trust the code under test.
func wholeDigest(code string) string {
	half := func(h string) string {
		m := hmac.New(sha256.New, []byte("test-code-key-not-a-secret"))
		m.Write([]byte("enrolment-half:" + h))
		return hex.EncodeToString(m.Sum(nil))
	}
	p := strings.Split(code, "-")
	a, b := half(p[0]+p[1]), half(p[2]+p[3])
	if b < a {
		a, b = b, a
	}
	s := sha256.Sum256([]byte(a + b))
	return hex.EncodeToString(s[:])
}

func foundBody(t *testing.T, proof string) map[string]any {
	return map[string]any{"code": fmt.Sprintf("APIF%d", seq.Add(1)), "registeredName": "Founded In The App Cooperative",
		"registrationNumber": "REG-API", "stateDirectorate": "Lagos", "withdrawalQuorum": 2, "writeOffQuorum": 3,
		"signatureCount": 2, "requestDays": 7, "guardThresholdKobo": "10000000", "resolutionRef": "Founding resolution 1",
		"resolutionDate": "2026-11-01", "reason": inAppWhy, "pinProofId": proof}
}

// founded: a society founded through the API by super admin w.sa1.
func (w *sapi) founded(t *testing.T) string {
	t.Helper()
	r := w.call(t, http.MethodPost, w.sa1, "/staff/societies", foundBody(t, stepUp(t, w.sa1, "society_founding")))
	var x struct{ SocietyId string }
	fixture(t, jsonInto(r, &x), "the founding")
	if r.status != http.StatusCreated || x.SocietyId == "" {
		t.Fatalf("FIXTURE: founding through the API: %d %s", r.status, r.body)
	}
	return x.SocietyId
}

func (w *sapi) appoint(t *testing.T, as, society, phone string) resp {
	t.Helper()
	return w.call(t, http.MethodPost, as, "/staff/societies/"+society+"/founding-officers", map[string]any{
		"fullName": "Amaka Obi", "phone": phone, "memberNumber": fmt.Sprintf("FO-%d", seq.Add(1)), "joinedOn": "2026-11-01",
		"post": "secretary", "signatory": true, "resolutionRef": "Founding resolution 1", "resolutionDate": "2026-11-01",
		"reason": inAppWhy, "pinProofId": stepUp(t, as, "founding_officer")})
}

func newPhone() string { return fmt.Sprintf("+23481%08d", seq.Add(1)) }

func jsonInto(r resp, v any) error {
	if err := json.Unmarshal(r.body, v); err != nil {
		return fmt.Errorf("%d %s: %w", r.status, r.body, err)
	}
	return nil
}

// gjson: one top-level string field of a response.
func gjson(r resp, field string) string {
	var m map[string]any
	_ = json.Unmarshal(r.body, &m)
	s, _ := m[field].(string)
	return s
}

func TestApiStaffActs01_FoundingIsASuperAdminsBehindTheBackupGate(t *testing.T) {
	w := newStaffAPI(t)
	gateOpen(t)
	if r := w.call(t, http.MethodPost, w.staffer, "/staff/societies", foundBody(t, stepUp(t, w.staffer, "society_founding"))); r.status != http.StatusForbidden || codeOf(r) != "not_permitted" {
		t.Fatalf("WRONG ANSWER — founding by staff who are not super admins: %d %s; want 403 not_permitted", r.status, r.body)
	}
	proof := stepUp(t, w.sa1, "society_founding")
	for _, c := range []struct {
		what            string
		store           string
		drill, fileAged time.Duration
	}{
		{"backups kept on this instance", "file:///var/backups/argon", 24 * time.Hour, time.Hour},
		{"no passing drill", "s3://argon-backups/prod", -1, time.Hour},
		{"a drill 9 days old", "s3://argon-backups/prod", 9 * 24 * time.Hour, time.Hour},
		{"a gate not rewritten for 27 hours", "s3://argon-backups/prod", 24 * time.Hour, 27 * time.Hour},
	} {
		writeGate(t, c.store, c.drill, c.fileAged)
		if r := w.call(t, http.MethodPost, w.sa1, "/staff/societies", foundBody(t, proof)); r.status != http.StatusServiceUnavailable || codeOf(r) != "backup_gate_closed" {
			t.Fatalf("FOUNDED PAST THE GATE — %s: %d %s; want 503 backup_gate_closed", c.what, r.status, r.body)
		}
	}
	// Refused at the gate, nothing was spent: the same PIN proof founds now.
	gateOpen(t)
	body := foundBody(t, proof)
	r := w.call(t, http.MethodPost, w.sa1, "/staff/societies", body)
	if r.status != http.StatusCreated {
		t.Fatalf("NOT FOUNDED — a super admin, the gate open, on a proof the gate's refusals left unspent: %d %s", r.status, r.body)
	}
	var acts int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM staff_acts a JOIN societies s ON s.id = a.society_id WHERE s.code = $1 AND a.staff_user = $2 AND a.act = 'founding'`,
		body["code"], w.sa1).Scan(&acts), "the founding's act")
	if acts != 1 {
		t.Fatalf("UNRECORDED — %d staff acts for the founding; want one", acts)
	}
}

func TestApiStaffActs02_FoundingOfficersByStaffOnTheirSociety(t *testing.T) {
	w := newStaffAPI(t)
	gateOpen(t)
	soc := w.founded(t)
	if r := w.appoint(t, w.staffer, soc, newPhone()); r.status != http.StatusNotFound {
		t.Fatalf("WRONG ANSWER — a founding officer appointed by staff not assigned the society: %d %s; want 404", r.status, r.body)
	}
	fixture(t, assignStaff(t, w.sa2, w.staffer, soc, staffProof(t, w.sa2, "staff_assignment")), "the assignment")
	r := w.call(t, http.MethodPost, w.staffer, "/staff/societies/"+soc+"/founding-officers", map[string]any{
		"fullName": "Amaka Obi", "phone": newPhone(), "memberNumber": "FO-X", "joinedOn": "2026-11-01", "post": "secretary", "signatory": true,
		"resolutionRef": "Founding resolution 1", "resolutionDate": "2026-11-01", "reason": inAppWhy, "pinProofId": stepUp(t, w.staffer, "society_setting")})
	if r.status != http.StatusForbidden || codeOf(r) != "step_up_required" {
		t.Fatalf("WRONG ANSWER — an appointment on a PIN entered for another act: %d %s; want 403 step_up_required", r.status, r.body)
	}
	r = w.appoint(t, w.staffer, soc, newPhone())
	if r.status != http.StatusCreated || !strings.Contains(string(r.body), "memberId") {
		t.Fatalf("NOT APPOINTED — by assigned staff: %d %s", r.status, r.body)
	}
	// A rule the operator's function keeps: the database's refusal, told as written.
	r = w.call(t, http.MethodPost, w.staffer, "/staff/societies/"+soc+"/founding-officers", map[string]any{
		"fullName": "Amaka Obi", "phone": newPhone(), "memberNumber": "FO-Y", "joinedOn": "2026-11-01", "post": "treasurer", "signatory": true,
		"resolutionRef": "Founding resolution 1", "resolutionDate": time.Now().AddDate(0, 0, 3).Format("2006-01-02"), "reason": inAppWhy,
		"pinProofId": stepUp(t, w.staffer, "founding_officer")})
	if r.status != http.StatusUnprocessableEntity || codeOf(r) != "society_resolution_not_future" {
		t.Fatalf("WRONG ANSWER — an appointment on a resolution dated in the future: %d %s; want 422 society_resolution_not_future, the database's words", r.status, r.body)
	}
}

func TestApiStaffActs03_AnOfficersCodeGoesToTheirPhoneNeverToStaff(t *testing.T) {
	sms := noticesAnswer(t, auth.SendAccepted)
	w := newStaffAPI(t)
	gateOpen(t)
	soc := w.founded(t)
	phone := newPhone()
	var a struct{ MemberId string }
	fixture(t, jsonInto(w.appoint(t, w.sa1, soc, phone), &a), "the appointment")
	r := w.call(t, http.MethodPost, w.sa1, "/staff/societies/"+soc+"/founding-officers/"+a.MemberId+"/code",
		map[string]any{"reason": inAppWhy, "pinProofId": stepUp(t, w.sa1, "founding_officer")})
	if r.status != http.StatusCreated {
		t.Fatalf("NOT SENT — a founding officer's code: %d %s", r.status, r.body)
	}
	texts := sms.to(phone)
	if len(texts) != 1 {
		t.Fatalf("NOT TO THEIR PHONE — %d texts to the officer's own phone (all sends: %d); want one", len(texts), len(sms.sent))
	}
	code := loginCodeIn(texts[0])
	if code == "" || strings.Contains(string(r.body), code) || codeShape.Match(r.body) {
		t.Fatalf("SHOWN — the code %q in the text, and the response %s; want a code in the text, none in the response", code, r.body)
	}
	if !strings.HasSuffix(strings.TrimSpace(gjson(r, "sentTo")), phone[len(phone)-4:]) {
		t.Fatalf("UNSAID — the response names where it went as %q; want the phone's last four", gjson(r, "sentTo"))
	}
	var digest, outcome string
	fixture(t, db.QueryRow(bg(), `SELECT c.code_digest, coalesce((SELECT s.outcome FROM enrolment_sms_sends s WHERE s.code_id = c.id), 'none')
		FROM enrolment_codes c WHERE c.member_id = $1 AND c.voided_at IS NULL`, a.MemberId).Scan(&digest, &outcome), "the code issued")
	if digest != wholeDigest(code) {
		t.Fatalf("NOT THE CODE ISSUED — the text's code is not the one the database holds the digest of: the officer could never use it")
	}
	if outcome != "accepted" {
		t.Fatalf("UNRECORDED — what came of the send is %q; want accepted", outcome)
	}
}

func TestApiStaffActs04_ACodeTheProviderRefusedIsSaidAndRecorded(t *testing.T) {
	noticesAnswer(t, auth.SendRefused)
	w := newStaffAPI(t)
	gateOpen(t)
	soc := w.founded(t)
	var a struct{ MemberId string }
	fixture(t, jsonInto(w.appoint(t, w.sa1, soc, newPhone()), &a), "the appointment")
	r := w.call(t, http.MethodPost, w.sa1, "/staff/societies/"+soc+"/founding-officers/"+a.MemberId+"/code",
		map[string]any{"reason": inAppWhy, "pinProofId": stepUp(t, w.sa1, "founding_officer")})
	if r.status != http.StatusBadGateway || codeOf(r) != "code_not_sent" {
		t.Fatalf("WRONG ANSWER — the provider refused the code: %d %s; want 502 code_not_sent", r.status, r.body)
	}
	var outcome, provider string
	fixture(t, db.QueryRow(bg(), `SELECT coalesce(s.outcome, 'none'), coalesce(s.provider_code, '') FROM enrolment_codes c
		LEFT JOIN enrolment_sms_sends s ON s.code_id = c.id WHERE c.member_id = $1`, a.MemberId).Scan(&outcome, &provider), "the code issued")
	if outcome != "refused" || provider != "R07" {
		t.Fatalf("UNRECORDED — the refusal recorded as %q (%q); want refused, with the provider's code", outcome, provider)
	}
}

func TestApiStaffActs05_SettingsOnTheResolutionByStaffWhoMayAct(t *testing.T) {
	w := newStaffAPI(t)
	set := func(as string, value string) resp {
		return w.call(t, http.MethodPost, as, "/staff/societies/"+w.s.id+"/settings", map[string]any{"setting": "withdrawal_quorum", "value": value,
			"resolutionRef": "Resolution 4", "resolutionDate": "2026-11-20", "reason": inAppWhy, "pinProofId": stepUp(t, as, "society_setting")})
	}
	if r := set(w.staffer, "3"); r.status != http.StatusNotFound {
		t.Fatalf("WRONG ANSWER — a setting by staff not assigned the society: %d %s; want 404", r.status, r.body)
	}
	w.assigned(t)
	if r := set(w.staffer, "1"); r.status != http.StatusUnprocessableEntity || codeOf(r) != "withdrawal_quorum_at_least_two" {
		t.Fatalf("WRONG ANSWER — a quorum of one: %d %s; want 422 withdrawal_quorum_at_least_two, the database's words", r.status, r.body)
	}
	r := set(w.staffer, "3")
	if r.status != http.StatusOK || gjson(r, "subject") != "withdrawal_quorum = 3" {
		t.Fatalf("NOT SET — a quorum of three by assigned staff: %d %s", r.status, r.body)
	}
	var q int
	fixture(t, db.QueryRow(bg(), `SELECT withdrawal_signatures_required FROM societies WHERE id = $1`, w.s.id).Scan(&q), "the quorum")
	if q != 3 {
		t.Fatalf("NOT SET — the society's withdrawal quorum is %d; want 3", q)
	}
}

func TestApiStaffActs06_OfficersSeeWhatStaffDidNobodyElse(t *testing.T) {
	w := newStaffAPI(t)
	w.assigned(t)
	r := w.call(t, http.MethodPost, w.staffer, "/staff/societies/"+w.s.id+"/settings", map[string]any{"setting": "signature_count", "value": "2",
		"resolutionRef": "Resolution 5", "resolutionDate": "2026-11-20", "reason": inAppWhy, "pinProofId": stepUp(t, w.staffer, "society_setting")})
	if r.status != http.StatusOK {
		t.Fatalf("FIXTURE: a setting by assigned staff: %d %s", r.status, r.body)
	}
	r = w.call(t, http.MethodGet, w.officer, "/societies/"+w.s.id+"/staff-acts", nil)
	if r.status != http.StatusOK || !strings.Contains(string(r.body), w.staffer) || !strings.Contains(string(r.body), "signature_count = 2") {
		t.Fatalf("UNSEEN — the officers' list of what staff did: %d %s", r.status, r.body)
	}
	if r := w.call(t, http.MethodGet, w.staffer, "/societies/"+w.s.id+"/staff-acts", nil); r.status != http.StatusNotFound {
		t.Fatalf("SEEN BY STAFF — the officers' list answered staff who are not officers: %d %s; want 404", r.status, r.body)
	}
}

// 0071: staff put a society on its own bank; everyone who reads the society
// is told, and its members pay into its own account.
func TestApiStaffActs07_StaffPutASocietyOnItsOwnBankAndEveryoneIsTold(t *testing.T) {
	w := newStaffAPI(t)
	w.assigned(t)
	plan := func(p string) resp {
		body := map[string]any{"plan": p, "reason": inAppWhy, "pinProofId": stepUp(t, w.staffer, "society_setting")}
		if p == "own_bank" {
			body["bankName"], body["accountNumber"], body["accountName"] = "First Bank", "3012345678", "TEST COOPERATIVE"
		}
		return w.call(t, http.MethodPost, w.staffer, "/staff/societies/"+w.s.id+"/plan", body)
	}
	if r := plan("own_bank"); r.status != http.StatusOK || gjson(r, "subject") != "plan = own_bank" {
		t.Fatalf("NOT SET — the society put on its own bank by assigned staff: %d %s", r.status, r.body)
	}
	if r := w.call(t, http.MethodGet, w.staffer, "/staff/societies", nil); !strings.Contains(string(r.body), `"plan":"own_bank"`) || !strings.Contains(string(r.body), "3012345678") {
		t.Fatalf("UNTOLD — staff's list of societies: %d %s; want the plan and the society's own account", r.status, r.body)
	}
	// The field itself: the rules' history also names the account, as logged.
	var rules struct {
		Plan    string `json:"plan"`
		OwnBank *struct {
			AccountNumber string `json:"accountNumber"`
		} `json:"ownBank"`
	}
	r := w.call(t, http.MethodGet, w.officer, "/societies/"+w.s.id+"/settings", nil)
	if err := jsonInto(r, &rules); err != nil || rules.Plan != "own_bank" || rules.OwnBank == nil || rules.OwnBank.AccountNumber != "3012345678" {
		t.Fatalf("UNTOLD — the officers' rules: %d %s; want plan own_bank and ownBank naming the society's own account", r.status, r.body)
	}
	if r := w.call(t, http.MethodGet, w.officer, "/me", nil); !strings.Contains(string(r.body), `"societyPlan":"own_bank"`) {
		t.Fatalf("UNTOLD — the officer's own memberships: %d %s; want societyPlan own_bank, so the app hides the wallet", r.status, r.body)
	}
	var mem string
	fixture(t, db.QueryRow(bg(), `SELECT id::text FROM members WHERE user_id = $1`, w.officer).Scan(&mem), "the officer's member record")
	if r := w.call(t, http.MethodGet, w.officer, "/members/"+mem+"/contribution-account", nil); r.status != http.StatusOK ||
		gjson(r, "accountNumber") != "3012345678" || gjson(r, "bankName") != "First Bank" || gjson(r, "plan") != "own_bank" {
		t.Fatalf("WRONG ACCOUNT — where a member of an own-bank society pays in: %d %s; want its own account at First Bank", r.status, r.body)
	}
	// A society with a VFD account stays on the wallet: the database's words.
	if r := plan("wallet"); r.status != http.StatusOK {
		t.Fatalf("FIXTURE: back to the wallet: %d %s", r.status, r.body)
	}
	_, err := recordSocietyAccount(w.s.id, vfdNumber(), opName, opHost, socAcctReason)
	fixture(t, err, "the society's VFD account")
	if r := plan("own_bank"); r.status != http.StatusUnprocessableEntity || codeOf(r) != "society_plan_has_wallet" {
		t.Fatalf("WRONG ANSWER — a society with a VFD account put on its own bank: %d %s; want 422 society_plan_has_wallet", r.status, r.body)
	}
}
