//go:build tier1

// ACCEPTANCE TESTS — NEXT OF KIN OVER HTTP (0065, 2026-12-09). The member
// names who inherits their savings, on their own PIN, and reads it back;
// nobody else reads or names them; a next of kin that is not whole is refused
// by name.
package tier1

import (
	"encoding/json"
	"net/http"
	"testing"
)

type kinAPI struct {
	*lworld
	api *mapi
}

type kinView struct {
	MemberId  string  `json:"memberId"`
	ChangedAt *string `json:"changedAt"`
	NextOfKin *struct {
		FullName     string `json:"fullName"`
		Phone        string `json:"phone"`
		Relationship string `json:"relationship"`
	} `json:"nextOfKin"`
}

func newKinAPI(t *testing.T) *kinAPI {
	t.Helper()
	return &kinAPI{lworld: newLoanWorld(t), api: &mapi{srv: apiServer(t)}}
}

func (w *kinAPI) call(t *testing.T, method, user, path string, body any, v any) resp {
	t.Helper()
	r := w.api.onTok(t, method, signIn(t, user), path, body)
	if v != nil {
		json.Unmarshal(r.body, v)
	}
	return r
}

func (w *kinAPI) name(t *testing.T, user, member, name, phone, rel string, v any) resp {
	t.Helper()
	return w.call(t, http.MethodPut, user, "/members/"+member+"/next-of-kin",
		map[string]any{"fullName": name, "phone": phone, "relationship": rel, "pinProofId": stepUp(t, user, "next_of_kin")}, v)
}

func TestApiKin01_TheMemberNamesAndReadsTheirOwn(t *testing.T) {
	w := newKinAPI(t)
	var before kinView
	if r := w.call(t, http.MethodGet, w.borrower, "/members/"+w.bMem+"/next-of-kin", nil, &before); r.status != http.StatusOK || before.NextOfKin != nil {
		t.Fatalf("WRONG — the member's own next of kin before naming anyone: %d %s; want 200, nobody named", r.status, r.body)
	}
	var set kinView
	r := w.name(t, w.borrower, w.bMem, "Ada Okafor", "0803 123 4567", "wife", &set)
	if r.status != http.StatusOK || set.NextOfKin == nil || set.NextOfKin.Phone != kinPhone || set.NextOfKin.FullName != "Ada Okafor" || set.ChangedAt == nil {
		t.Fatalf("NOT NAMED — the member names their wife by a local number: %d %s; want 200, Ada Okafor at %s, when", r.status, r.body, kinPhone)
	}
	var got kinView
	if r := w.call(t, http.MethodGet, w.borrower, "/members/"+w.bMem+"/next-of-kin", nil, &got); r.status != http.StatusOK ||
		got.NextOfKin == nil || got.NextOfKin.Relationship != "wife" {
		t.Fatalf("NOT READ BACK — %d %s; want 200, the wife", r.status, r.body)
	}
}

func TestApiKin02_NoOneElseReadsOrNamesThem(t *testing.T) {
	w := newKinAPI(t)
	fixture(t, nameKin(t, w.borrower, "next_of_kin", w.bMem, "Ada Okafor", kinPhone, "wife", false), "the member names their wife")
	if r := w.call(t, http.MethodGet, w.g1, "/members/"+w.bMem+"/next-of-kin", nil, nil); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — another member reads the borrower's next of kin: %d %s; want 404", r.status, r.body)
	}
	if r := w.name(t, w.g1, w.bMem, "The guarantor", kinPhone, "friend", nil); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — another member names the borrower's next of kin: %d %s; want 404", r.status, r.body)
	}
	if r := w.name(t, w.s1, w.bMem, "Treasurer's cousin", kinPhone, "cousin", nil); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — a signatory names the borrower's next of kin: %d %s; want 404", r.status, r.body)
	}
}

func TestApiKin03_RefusalsAreNamed(t *testing.T) {
	w := newKinAPI(t)
	if r := w.name(t, w.borrower, w.bMem, "Ada Okafor", "12345", "wife", nil); r.status != http.StatusUnprocessableEntity || codeOf(r) != "next_of_kin_whole" {
		t.Fatalf("NOT NAMED — a phone that is not Nigerian: %d %s; want 422 next_of_kin_whole", r.status, r.body)
	}
	fixture(t, one(`UPDATE members SET status = 'exited' WHERE id = $1`, w.bMem), "the member has left")
	if r := w.name(t, w.borrower, w.bMem, "Ada Okafor", kinPhone, "wife", nil); r.status != http.StatusUnprocessableEntity || codeOf(r) != "next_of_kin_member_here" {
		t.Fatalf("NOT NAMED — a member who has left: %d %s; want 422 next_of_kin_member_here", r.status, r.body)
	}
}
