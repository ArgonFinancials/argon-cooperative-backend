//go:build tier1

// ACCEPTANCE TESTS — THE MONTHLY TARGET OVER HTTP (0064, 2026-12-08). A
// signatory changes it with a reason; an officer who does not sign is told
// so. Officers see who is short this month and remind them in the app, once a
// day. A member sees their own paid against it, and the reminder behind the
// bell.
package tier1

import (
	"encoding/json"
	"net/http"
	"testing"
)

type targetAPI struct {
	*targetWorld
	api *mapi
}

func newTargetAPI(t *testing.T) *targetAPI {
	t.Helper()
	return &targetAPI{targetWorld: newTargetWorld(t), api: &mapi{srv: apiServer(t)}}
}

func (w *targetAPI) call(t *testing.T, method, user, path string, body any, v any) resp {
	t.Helper()
	r := w.api.onTok(t, method, signIn(t, user), path, body)
	if v != nil {
		json.Unmarshal(r.body, v)
	}
	return r
}

func (w *targetAPI) setTarget(t *testing.T, user string, kobo, reason string) resp {
	t.Helper()
	return w.call(t, http.MethodPut, user, "/societies/"+w.c.s.id+"/monthly-target",
		map[string]any{"targetKobo": kobo, "reason": reason, "pinProofId": stepUp(t, user, "monthly_target")}, nil)
}

func (w *targetAPI) targetIs(t *testing.T, kobo int64) {
	t.Helper()
	fixture(t, one(`UPDATE societies SET monthly_target_kobo = $2 WHERE id = $1`, w.c.s.id, kobo), "the society's target")
}

func (w *targetAPI) remind(t *testing.T, user string) (resp, struct{ Reminded, AlreadyRemindedToday int }) {
	t.Helper()
	var out struct{ Reminded, AlreadyRemindedToday int }
	r := w.call(t, http.MethodPost, user, "/societies/"+w.c.s.id+"/contribution-reminders",
		map[string]any{"pinProofId": stepUp(t, user, "contribution_reminder")}, &out)
	return r, out
}

func TestApiTarget01_ASignatorySetsItAndOthersAreToldWhyNot(t *testing.T) {
	w := newTargetAPI(t)
	var rules struct {
		MonthlyTargetKobo *string `json:"monthlyTargetKobo"`
	}
	r := w.call(t, http.MethodPut, w.s1, "/societies/"+w.c.s.id+"/monthly-target",
		map[string]any{"targetKobo": "500000", "reason": targetWhy, "pinProofId": stepUp(t, w.s1, "monthly_target")}, &rules)
	if r.status != http.StatusOK || rules.MonthlyTargetKobo == nil || *rules.MonthlyTargetKobo != "500000" {
		t.Fatalf("NOT SET — a signatory's ₦5,000 target: %d %s; want 200, the rules with 500000", r.status, r.body)
	}
	if r := w.setTarget(t, w.sec, "600000", targetWhy); r.status != http.StatusForbidden || codeOf(r) != "not_a_signatory" {
		t.Fatalf("NOT NAMED — the secretary, who does not sign: %d %s; want 403 not_a_signatory", r.status, r.body)
	}
	if r := w.setTarget(t, w.s1, "600000", "because"); r.status != http.StatusUnprocessableEntity || codeOf(r) != "monthly_target_reason" {
		t.Fatalf("NOT NAMED — no reason worth the name: %d %s; want 422 monthly_target_reason", r.status, r.body)
	}
	if r := w.setTarget(t, w.borrower, "600000", targetWhy); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — a member with no post setting the target: %d; want 404", r.status)
	}
}

func TestApiTarget02_OfficersSeeWhoIsShortThisMonth(t *testing.T) {
	w := newTargetAPI(t)
	w.targetIs(t, 500000)
	w.contribute(t, w.g1Mem, 500000)
	w.contribute(t, w.g2Mem, 200000)
	var m struct {
		Month      string  `json:"month"`
		TargetKobo *string `json:"targetKobo"`
		PaidCount  int     `json:"paidCount"`
		Members    []struct {
			MemberId string `json:"memberId"`
			PaidKobo string `json:"paidKobo"`
			Met      bool   `json:"met"`
		} `json:"members"`
	}
	r := w.call(t, http.MethodGet, w.sec, "/societies/"+w.c.s.id+"/contributions/month", nil, &m)
	if r.status != http.StatusOK || m.Month != w.month[:7] || m.TargetKobo == nil || *m.TargetKobo != "500000" || m.PaidCount != 1 {
		t.Fatalf("WRONG MONTH — %d %s; want %s, target 500000, one member who met it", r.status, r.body, w.month[:7])
	}
	want := map[string]struct {
		paid string
		met  bool
	}{w.g1Mem: {"500000", true}, w.g2Mem: {"200000", false}, w.bMem: {"0", false}}
	for _, x := range m.Members {
		if wnt, ok := want[x.MemberId]; ok {
			if x.PaidKobo != wnt.paid || x.Met != wnt.met {
				t.Fatalf("WRONG MEMBER — %s paid %s met %v; want %s, met %v", x.MemberId, x.PaidKobo, x.Met, wnt.paid, wnt.met)
			}
			delete(want, x.MemberId)
		}
	}
	if len(want) != 0 {
		t.Fatalf("MISSING — %d of the society's active members are not listed: %s", len(want), r.body)
	}
	if r := w.call(t, http.MethodGet, w.borrower, "/societies/"+w.c.s.id+"/contributions/month", nil, nil); r.status != http.StatusNotFound {
		t.Fatalf("SHOWN — who is short, to a member with no post: %d; want 404", r.status)
	}
}

func TestApiTarget03_RemindersGoToTheShortOnceADay(t *testing.T) {
	w := newTargetAPI(t)
	if r, _ := w.remind(t, w.sec); r.status != http.StatusUnprocessableEntity || codeOf(r) != "contribution_reminder_needs_target" {
		t.Fatalf("NOT NAMED — reminders with no target: %d %s; want 422 contribution_reminder_needs_target", r.status, r.body)
	}
	w.targetIs(t, 500000)
	w.contribute(t, w.g1Mem, 500000)
	var short int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) - 1 FROM members WHERE society_id = $1 AND status = 'active'`, w.c.s.id).Scan(&short), "the members short")
	r, sent := w.remind(t, w.sec)
	if r.status != http.StatusCreated || sent.Reminded != short || sent.AlreadyRemindedToday != 0 {
		t.Fatalf("NOT SENT — %d %s; want 201, %d reminded (every active member but the one who paid)", r.status, r.body, short)
	}
	var paidReminded bool
	fixture(t, db.QueryRow(bg(), `SELECT EXISTS (SELECT 1 FROM contribution_reminders WHERE member_id = $1)`, w.g1Mem).Scan(&paidReminded), "the paid member")
	if paidReminded {
		t.Fatalf("REMINDED — a member who has paid the target")
	}
	if r, again := w.remind(t, w.s1); r.status != http.StatusCreated || again.Reminded != 0 || again.AlreadyRemindedToday != short {
		t.Fatalf("REMINDED TWICE — a second send today: %d %s; want 201, 0 reminded, %d already reminded today", r.status, r.body, short)
	}
	if r, _ := w.remind(t, w.borrower); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — reminders from a member with no post: %d %s; want 404", r.status, r.body)
	}
}

func TestApiTarget04_TheMemberSeesTheirOwnAndTheReminder(t *testing.T) {
	w := newTargetAPI(t)
	w.targetIs(t, 500000)
	w.contribute(t, w.g2Mem, 200000)
	var own struct {
		TargetKobo *string `json:"targetKobo"`
		PaidKobo   string  `json:"paidKobo"`
	}
	r := w.call(t, http.MethodGet, w.g2, "/members/"+w.g2Mem+"/contribution-target", nil, &own)
	if r.status != http.StatusOK || own.TargetKobo == nil || *own.TargetKobo != "500000" || own.PaidKobo != "200000" {
		t.Fatalf("WRONG — the member's own month: %d %s; want ₦2,000 paid of ₦5,000", r.status, r.body)
	}
	if r := w.call(t, http.MethodGet, w.borrower, "/members/"+w.g2Mem+"/contribution-target", nil, nil); r.status != http.StatusNotFound {
		t.Fatalf("SHOWN — another member's month: %d; want 404", r.status)
	}
	if r, _ := w.remind(t, w.sec); r.status != http.StatusCreated {
		t.Fatalf("NOT SENT — the reminders: %d %s", r.status, r.body)
	}
	var feed struct {
		Items []struct {
			Kind       string  `json:"kind"`
			AmountKobo *string `json:"amountKobo"`
			Detail     *string `json:"detail"`
		} `json:"items"`
	}
	r = w.call(t, http.MethodGet, w.g2, "/me/notifications", nil, &feed)
	for _, n := range feed.Items {
		if n.Kind == "contribution_reminder" && n.AmountKobo != nil && *n.AmountKobo == "300000" && n.Detail != nil && *n.Detail == w.month[:7] {
			return
		}
	}
	t.Fatalf("NOT TOLD — the member's notifications after the reminder: %d %s; want contribution_reminder, ₦3,000 still to pay, %s", r.status, r.body, w.month[:7])
}
