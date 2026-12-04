//go:build tier1

// API TESTS — ARGON'S STAFF (stage 5, piece C1; 0049-0050; the reviewer's
// decisions of 2026-11-28 and 2026-11-30). Against the real server, and
// (suite staff_api, --svc) against the reference in apifake_staff_test.go
// broken one named way per run.
//
//   - a staff account knows itself; anyone else is told nothing;
//   - staff list the societies they may read: assigned, or all for a super
//     admin;
//   - every read of member data is recorded first, and a read that may not
//     be recorded is refused (404, as for no such society);
//   - a super admin assigns and ends assignments on their own PIN, never of
//     themselves, and is told why when refused;
//   - officers see who is assigned and a daily count of what staff read;
//     nobody else does.
package tier1

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type sapi struct {
	*staffWorld
	srv     *httptest.Server
	officer string
}

func newStaffAPI(t *testing.T) *sapi {
	t.Helper()
	w := &sapi{staffWorld: newStaffWorld(t), srv: apiServer(t)}
	w.officer = w.s.user("Treasurer")
	w.s.signatory(w.officer, "treasurer")
	return w
}

func (w *sapi) call(t *testing.T, method, as, path string, body any) resp {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, w.srv.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+signIn(t, as))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	r, err := http.DefaultClient.Do(req)
	fixture(t, err, method+" "+path)
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return resp{r.StatusCode, b}
}

func codeOf(r resp) string {
	var p struct{ Code string }
	_ = json.Unmarshal(r.body, &p)
	return p.Code
}

func (w *sapi) assign(t *testing.T, by, staff string) resp {
	t.Helper()
	return w.call(t, http.MethodPost, by, "/staff/societies/"+w.s.id+"/assignments",
		map[string]any{"staffUserId": staff, "reason": staffWhy, "pinProofId": stepUp(t, by, "staff_assignment")})
}

func readsBy(t *testing.T, staff, society string) (all, naming int) {
	t.Helper()
	fixture(t, db.QueryRow(bg(), `SELECT count(*), count(member_id) FROM staff_reads WHERE staff_user = $1 AND society_id = $2`, staff, society).Scan(&all, &naming), "the reads recorded")
	return
}

func TestApiStaff01_AStaffAccountKnowsItself(t *testing.T) {
	w := newStaffAPI(t)
	r := w.call(t, http.MethodGet, w.staffer, "/staff/me", nil)
	var me struct {
		UserId     string
		SuperAdmin bool
	}
	_ = json.Unmarshal(r.body, &me)
	if r.status != http.StatusOK || me.UserId != w.staffer || me.SuperAdmin {
		t.Fatalf("NOT ITSELF — /staff/me for a staff account: %d %s", r.status, r.body)
	}
	if r := w.call(t, http.MethodGet, w.officer, "/staff/me", nil); r.status != http.StatusNotFound {
		t.Fatalf("TOLD — /staff/me for an officer who is not staff: %d %s; want 404", r.status, r.body)
	}
}

func TestApiStaff02_StaffListWhatTheyMayRead(t *testing.T) {
	w := newStaffAPI(t)
	listed := func(as string) (bool, bool) {
		r := w.call(t, http.MethodGet, as, "/staff/societies", nil)
		var l struct {
			Items []struct {
				SocietyId  string
				AssignedAt *string
			}
		}
		_ = json.Unmarshal(r.body, &l)
		for _, x := range l.Items {
			if x.SocietyId == w.s.id {
				return true, x.AssignedAt != nil
			}
		}
		return false, false
	}
	if in, _ := listed(w.staffer); in {
		t.Fatalf("LISTED UNASSIGNED — staff see a society they are not assigned")
	}
	if in, at := listed(w.sa1); !in || at {
		t.Fatalf("SUPER ADMIN — listed=%v assignedAt=%v; want every society listed, with no assignment", in, at)
	}
	w.assigned(t)
	if in, at := listed(w.staffer); !in || !at {
		t.Fatalf("NOT LISTED — an assigned society: listed=%v assignedAt=%v", in, at)
	}
}

func TestApiStaff03_AReadIsRecordedFirstOrRefused(t *testing.T) {
	w := newStaffAPI(t)
	path := "/staff/societies/" + w.s.id + "/members"
	if r := w.call(t, http.MethodGet, w.staffer, path, nil); r.status != http.StatusNotFound {
		t.Fatalf("READ UNASSIGNED — staff not assigned the society read its members: %d %s", r.status, r.body)
	}
	if all, _ := readsBy(t, w.staffer, w.s.id); all != 0 {
		t.Fatalf("RECORDED A REFUSAL — %d reads recorded for a refused read", all)
	}
	w.assigned(t)
	r := w.call(t, http.MethodGet, w.staffer, path, nil)
	if r.status != http.StatusOK || !strings.Contains(string(r.body), "items") {
		t.Fatalf("NOT READ — an assigned staff member reading the members: %d %s", r.status, r.body)
	}
	if all, naming := readsBy(t, w.staffer, w.s.id); all != 1 || naming != 0 {
		t.Fatalf("UNRECORDED — %d reads recorded (%d naming a member) for one read of the member list; want one, naming none", all, naming)
	}
}

func TestApiStaff04_AStatementReadIsRecordedNamingTheMember(t *testing.T) {
	w := newStaffAPI(t)
	w.assigned(t)
	r := w.call(t, http.MethodGet, w.staffer, "/staff/societies/"+w.s.id+"/members/"+w.member+"/statement", nil)
	if r.status != http.StatusOK || !strings.Contains(string(r.body), w.member) {
		t.Fatalf("NOT READ — an assigned staff member reading a member's statement: %d %s", r.status, r.body)
	}
	if _, naming := readsBy(t, w.staffer, w.s.id); naming != 1 {
		t.Fatalf("UNRECORDED — %d reads naming the member; want one", naming)
	}
	elsewhere := newSociety(t)
	other := elsewhere.member(elsewhere.user("Elsewhere"))
	if r := w.call(t, http.MethodGet, w.staffer, "/staff/societies/"+w.s.id+"/members/"+other+"/statement", nil); r.status != http.StatusNotFound {
		t.Fatalf("READ ACROSS — another society's member, through this society's path: %d %s", r.status, r.body)
	}
}

func TestApiStaff05_ASuperAdminAssignsOnTheirOwnPINNeverThemselves(t *testing.T) {
	w := newStaffAPI(t)
	r := w.call(t, http.MethodPost, w.sa1, "/staff/societies/"+w.s.id+"/assignments",
		map[string]any{"staffUserId": w.staffer, "reason": staffWhy, "pinProofId": stepUp(t, w.sa2, "staff_assignment")})
	if r.status != http.StatusForbidden || codeOf(r) != "step_up_required" {
		t.Fatalf("WRONG ANSWER — an assignment on another's PIN: %d %s; want 403 step_up_required", r.status, r.body)
	}
	if r := w.assign(t, w.sa1, w.sa1); r.status != http.StatusForbidden || codeOf(r) != "assign_not_self" {
		t.Fatalf("WRONG ANSWER — a super admin assigning themselves: %d %s; want 403 assign_not_self", r.status, r.body)
	}
	if r := w.assign(t, w.staffer, newStaff(t, false)); r.status != http.StatusForbidden || codeOf(r) != "not_permitted" {
		t.Fatalf("WRONG ANSWER — staff who are not super admins assigning: %d %s; want 403 not_permitted", r.status, r.body)
	}
	if r := w.assign(t, w.sa1, w.staffer); r.status != http.StatusCreated {
		t.Fatalf("NOT ASSIGNED — a super admin assigning another staff member: %d %s", r.status, r.body)
	}
	if r := w.assign(t, w.sa2, w.staffer); r.status != http.StatusConflict || codeOf(r) != "already_assigned" {
		t.Fatalf("WRONG ANSWER — assigned twice: %d %s; want 409 already_assigned", r.status, r.body)
	}
}

func TestApiStaff06_AnEndedAssignmentEndsTheReading(t *testing.T) {
	w := newStaffAPI(t)
	a := w.assigned(t)
	end := func() resp {
		return w.call(t, http.MethodPost, w.sa2, "/staff/assignments/"+a+"/end",
			map[string]any{"reason": "no longer needed for this society", "pinProofId": stepUp(t, w.sa2, "staff_unassignment")})
	}
	if r := end(); r.status != http.StatusOK || !strings.Contains(string(r.body), "endedAt") {
		t.Fatalf("NOT ENDED — a super admin ending an assignment: %d %s", r.status, r.body)
	}
	if r := end(); r.status != http.StatusConflict || codeOf(r) != "already_ended" {
		t.Fatalf("WRONG ANSWER — ending it again: %d %s; want 409 already_ended", r.status, r.body)
	}
	if r := w.call(t, http.MethodGet, w.staffer, "/staff/societies/"+w.s.id+"/members", nil); r.status != http.StatusNotFound {
		t.Fatalf("STILL READING — after the assignment ended: %d", r.status)
	}
}

func TestApiStaff08_SuperAdminsListEveryAssignmentWithItsIdNobodyElse(t *testing.T) {
	w := newStaffAPI(t)
	ended := w.assigned(t)
	if r := w.call(t, http.MethodPost, w.sa2, "/staff/assignments/"+ended+"/end",
		map[string]any{"reason": "no longer needed for this society", "pinProofId": stepUp(t, w.sa2, "staff_unassignment")}); r.status != http.StatusOK {
		t.Fatalf("FIXTURE — ending the first assignment: %d %s", r.status, r.body)
	}
	r := w.assign(t, w.sa1, w.staffer)
	var cur struct{ AssignmentId string }
	_ = json.Unmarshal(r.body, &cur)
	if r.status != http.StatusCreated || cur.AssignmentId == "" {
		t.Fatalf("FIXTURE — assigning again: %d %s", r.status, r.body)
	}
	path := "/staff/societies/" + w.s.id + "/assignments"
	r = w.call(t, http.MethodGet, w.sa1, path, nil)
	var l struct {
		Items []struct {
			AssignmentId, StaffUserId, StaffName string
			AssignedAt                           string
			EndedAt                              *string
		}
	}
	_ = json.Unmarshal(r.body, &l)
	if r.status != http.StatusOK || len(l.Items) != 2 {
		t.Fatalf("NOT LISTED — a super admin listing the society's assignments: %d %s; want both, the ended one too", r.status, r.body)
	}
	seen := map[string]bool{}
	for _, x := range l.Items {
		if x.StaffUserId != w.staffer || x.StaffName == "" || x.AssignedAt == "" {
			t.Fatalf("INCOMPLETE — an assignment row without its staff member, name or time: %+v", x)
		}
		seen[x.AssignmentId] = x.EndedAt != nil
	}
	if e, ok := seen[ended]; !ok || !e {
		t.Fatalf("ENDED MISSING — the ended assignment %s not listed as ended: %s", ended, r.body)
	}
	if e, ok := seen[cur.AssignmentId]; !ok || e {
		t.Fatalf("CURRENT MISSING — the current assignment %s not listed as current: %s", cur.AssignmentId, r.body)
	}
	if r := w.call(t, http.MethodGet, w.staffer, path, nil); r.status != http.StatusForbidden || codeOf(r) != "not_permitted" {
		t.Fatalf("SEEN BY STAFF — staff who are not super admins listing assignments: %d %s; want 403 not_permitted", r.status, r.body)
	}
	if r := w.call(t, http.MethodGet, w.officer, path, nil); r.status != http.StatusNotFound {
		t.Fatalf("SEEN BY AN OFFICER — someone not on staff listing assignments: %d %s; want 404", r.status, r.body)
	}
}

func TestApiStaff07_OfficersSeeWhoAndHowMuchNobodyElse(t *testing.T) {
	w := newStaffAPI(t)
	w.assigned(t)
	w.call(t, http.MethodGet, w.staffer, "/staff/societies/"+w.s.id+"/members", nil)
	w.call(t, http.MethodGet, w.staffer, "/staff/societies/"+w.s.id+"/members/"+w.member+"/statement", nil)
	r := w.call(t, http.MethodGet, w.officer, "/societies/"+w.s.id+"/staff", nil)
	if r.status != http.StatusOK || !strings.Contains(string(r.body), w.staffer) {
		t.Fatalf("UNSEEN — the officers' list of assigned staff: %d %s", r.status, r.body)
	}
	r = w.call(t, http.MethodGet, w.officer, "/societies/"+w.s.id+"/staff-reads", nil)
	var days struct {
		Items []struct {
			StaffUserId        string
			Reads, MembersRead int
		}
	}
	_ = json.Unmarshal(r.body, &days)
	if r.status != http.StatusOK || len(days.Items) != 1 || days.Items[0].StaffUserId != w.staffer || days.Items[0].Reads != 2 || days.Items[0].MembersRead != 1 {
		t.Fatalf("MISCOUNTED — the officers' daily summary: %d %s; want today, the staff member, 2 reads of 1 member", r.status, r.body)
	}
	for _, path := range []string{"/societies/" + w.s.id + "/staff", "/societies/" + w.s.id + "/staff-reads"} {
		if r := w.call(t, http.MethodGet, w.staffer, path, nil); r.status != http.StatusNotFound {
			t.Fatalf("SEEN BY STAFF — %s answered staff who are not officers: %d %s; want 404", path, r.status, r.body)
		}
	}
}
