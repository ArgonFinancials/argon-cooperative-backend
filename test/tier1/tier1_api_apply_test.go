//go:build tier1

// A society's application over HTTP (0078): codes sent and never answered,
// a session of its own in its own cookie, its own CSRF token, and each
// session reaching only its own application.
package tier1

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

const applyCookie = "__Host-argon_application"

type applyClient struct {
	srv          *httptest.Server
	cookie, csrf string
	ip           string
}

func newApplyClient(srv *httptest.Server) *applyClient {
	return &applyClient{srv: srv, ip: "10.20." + appRand(2) + "." + appRand(2)}
}

// do: as a browser (an Origin), the application cookie when held, the CSRF
// token on a change.
func (c *applyClient) do(t *testing.T, method, path string, body any) (resp, *http.Response) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.srv.URL+path, rd)
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("X-Forwarded-For", c.ip)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: applyCookie, Value: c.cookie})
	}
	if c.csrf != "" && method != http.MethodGet {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	r, err := http.DefaultClient.Do(req)
	fixture(t, err, method+" "+path)
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return resp{r.StatusCode, b}, r
}

var sixDigits = regexp.MustCompile(`\b[0-9]{6}\b`)

func lastCode(t *testing.T, texts []string, what string) string {
	t.Helper()
	if len(texts) == 0 {
		t.Fatalf("FIXTURE: no %s was sent", what)
	}
	c := sixDigits.FindString(texts[len(texts)-1])
	if c == "" {
		t.Fatalf("FIXTURE: the %s carries no code", what)
	}
	return c
}

func mailTexts(addr string) []string {
	var out []string
	for _, m := range testMail.to(addr) {
		out = append(out, m.Text)
	}
	return out
}

type applyView struct {
	Id          string `json:"id"`
	State       string `json:"state"`
	SocietyName string `json:"societyName"`
	CsrfToken   string `json:"csrfToken"`
	Plan        *string
}

// startApplying: codes, then the start; the client holds the session.
func startApplying(t *testing.T, c *applyClient, a applicant, society string) applyView {
	t.Helper()
	r, _ := c.do(t, http.MethodPost, "/applications/codes", map[string]string{"purpose": "start", "email": a.email, "phone": a.phone})
	if r.status != http.StatusAccepted {
		t.Fatalf("FIXTURE: codes asked for: %d %s", r.status, r.body)
	}
	var sent struct{ CodeId string }
	json.Unmarshal(r.body, &sent)
	ec, pc := lastCode(t, mailTexts(a.email), "email"), lastCode(t, testNoticeSMS.to(a.phone), "text")
	if strings.Contains(string(r.body), ec) || strings.Contains(string(r.body), pc) {
		t.Fatalf("a code is sent, never answered: %s", r.body)
	}
	r, hr := c.do(t, http.MethodPost, "/applications", map[string]string{"codeId": sent.CodeId, "emailCode": ec, "phoneCode": pc,
		"contactName": "Ada Obi", "societyName": society})
	if r.status != http.StatusCreated {
		t.Fatalf("the start: %d %s", r.status, r.body)
	}
	for _, ck := range hr.Cookies() {
		if ck.Name == applyCookie {
			c.cookie = ck.Value
			if !ck.HttpOnly || !ck.Secure {
				t.Fatalf("the application's cookie is httpOnly and Secure")
			}
		}
	}
	if c.cookie == "" {
		t.Fatalf("the session leaves in its cookie")
	}
	var v applyView
	json.Unmarshal(r.body, &v)
	if strings.Contains(string(r.body), c.cookie) {
		t.Fatalf("the session's token is in the cookie, never the body")
	}
	c.csrf = v.CsrfToken
	return v
}

func TestApiApply01_StartAndFillIn(t *testing.T) {
	srv := apiServer(t)
	c, a := newApplyClient(srv), newApplicant()
	v := startApplying(t, c, a, "Unity Staff Cooperative")
	if v.State != "draft" || v.SocietyName != "Unity Staff Cooperative" {
		t.Fatalf("a new draft: %+v", v)
	}
	r, _ := c.do(t, http.MethodPut, "/applications/current", map[string]any{"registrationNumber": "LAG/COOP/1", "stateDirectorate": "Lagos", "plan": "own_bank"})
	if r.status != http.StatusOK || !strings.Contains(string(r.body), `"own_bank"`) {
		t.Fatalf("the details saved: %d %s", r.status, r.body)
	}
	csrf := c.csrf
	c.csrf = ""
	r, _ = c.do(t, http.MethodPut, "/applications/current", map[string]any{"plan": "wallet"})
	if r.status != http.StatusForbidden || problemCode(t, r) != "csrf_failed" {
		t.Fatalf("a change without the CSRF token is refused: %d %s", r.status, r.body)
	}
	c.csrf = csrf
	r, _ = c.do(t, http.MethodGet, "/applications/current", nil)
	if r.status != http.StatusOK || !strings.Contains(string(r.body), `"own_bank"`) {
		t.Fatalf("the refused change changed nothing: %d %s", r.status, r.body)
	}
}

func TestApiApply02_EachSessionReachesItsOwnApplication(t *testing.T) {
	srv := apiServer(t)
	c1, c2 := newApplyClient(srv), newApplyClient(srv)
	startApplying(t, c1, newApplicant(), "First Society")
	startApplying(t, c2, newApplicant(), "Second Society")
	r, _ := c1.do(t, http.MethodGet, "/applications/current", nil)
	if !strings.Contains(string(r.body), "First Society") {
		t.Fatalf("the first session reaches the first application: %s", r.body)
	}
	r, _ = c2.do(t, http.MethodGet, "/applications/current", nil)
	if !strings.Contains(string(r.body), "Second Society") {
		t.Fatalf("the second session reaches the second: %s", r.body)
	}
}

func TestApiApply03_ASignInForNobodySendsNothing(t *testing.T) {
	srv := apiServer(t)
	c, a := newApplyClient(srv), newApplicant()
	r, _ := c.do(t, http.MethodPost, "/applications/codes", map[string]string{"purpose": "sign_in", "email": a.email, "phone": a.phone})
	if r.status != http.StatusAccepted {
		t.Fatalf("a sign-in for nobody is answered as any other: %d %s", r.status, r.body)
	}
	if len(testMail.to(a.email)) != 0 || len(testNoticeSMS.to(a.phone)) != 0 {
		t.Fatalf("nothing is sent where no application is open")
	}
	// The contact of an open application signs in with the one code.
	b, cb := newApplicant(), newApplyClient(srv)
	startApplying(t, cb, b, "Third Society")
	c2 := newApplyClient(srv)
	r, _ = c2.do(t, http.MethodPost, "/applications/codes", map[string]string{"purpose": "sign_in", "email": b.email, "phone": b.phone})
	var sent struct{ CodeId string }
	json.Unmarshal(r.body, &sent)
	code := lastCode(t, testNoticeSMS.to(b.phone), "text")
	r, hr := c2.do(t, http.MethodPost, "/applications/sessions", map[string]string{"codeId": sent.CodeId, "code": code})
	if r.status != http.StatusOK || !strings.Contains(string(r.body), "Third Society") {
		t.Fatalf("the sign-in: %d %s", r.status, r.body)
	}
	if len(hr.Cookies()) == 0 {
		t.Fatalf("the sign-in leaves its session in the cookie")
	}
}

func TestApiApply04_SigningOutEndsTheSession(t *testing.T) {
	srv := apiServer(t)
	c := newApplyClient(srv)
	startApplying(t, c, newApplicant(), "Fourth Society")
	r, _ := c.do(t, http.MethodPost, "/applications/sign-out", nil)
	if r.status != http.StatusNoContent {
		t.Fatalf("signed out: %d %s", r.status, r.body)
	}
	r, _ = c.do(t, http.MethodGet, "/applications/current", nil)
	if r.status != http.StatusUnauthorized {
		t.Fatalf("the ended session reaches nothing, its cookie or not: %d %s", r.status, r.body)
	}
}

func TestApiApply05_AMembersSessionReachesNothingHere(t *testing.T) {
	srv := apiServer(t)
	startApplying(t, newApplyClient(srv), newApplicant(), "Fifth Society")
	var user string
	fixture(t, db.QueryRow(bg(), `INSERT INTO users (full_name) VALUES ('A Member') RETURNING id`).Scan(&user), "a user")
	tok := signIn(t, user)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/applications/current", nil)
	req.Header.Set("Origin", "https://app.example.com")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
	hr, err := http.DefaultClient.Do(req)
	fixture(t, err, "GET")
	hr.Body.Close()
	if hr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a member's session is not an application's: %d", hr.StatusCode)
	}
}

func TestApiApply06_RefusalsAreNamed(t *testing.T) {
	srv := apiServer(t)
	c := newApplyClient(srv)
	startApplying(t, c, newApplicant(), "Sixth Society")
	r, _ := c.do(t, http.MethodPut, "/applications/current", map[string]any{"withdrawalQuorum": 1})
	if r.status != http.StatusUnprocessableEntity || problemCode(t, r) != "withdrawal_quorum_at_least_two" {
		t.Fatalf("a quorum of one, refused by name: %d %s", r.status, r.body)
	}
	r, _ = c.do(t, http.MethodPost, "/applications/current/submission", nil)
	if r.status != http.StatusUnprocessableEntity || problemCode(t, r) != "application_details_complete" {
		t.Fatalf("an incomplete submission, refused by name: %d %s", r.status, r.body)
	}
}

func TestApiApply07_DocumentsAndSubmission(t *testing.T) {
	srv := apiServer(t)
	c, a := newApplyClient(srv), newApplicant()
	startApplying(t, c, a, "Seventh Society")
	c.do(t, http.MethodPut, "/applications/current", map[string]any{"registrationNumber": "LAG/COOP/7", "stateDirectorate": "Lagos", "plan": "wallet"})
	var people []map[string]any
	json.Unmarshal([]byte(a.executives()), &people)
	r, _ := c.do(t, http.MethodPut, "/applications/current/people", map[string]any{"people": people})
	if r.status != http.StatusOK {
		t.Fatalf("the people: %d %s", r.status, r.body)
	}
	pdf := []byte("%PDF-1.4 the society's certificate")
	for _, k := range []string{"registration_certificate", "cac", "bye_laws"} {
		r, _ = c.do(t, http.MethodPut, "/applications/current/documents/"+k, map[string]string{"fileName": k + ".pdf", "contentType": "application/pdf",
			"dataBase64": base64.StdEncoding.EncodeToString(pdf)})
		if r.status != http.StatusOK {
			t.Fatalf("%s uploaded: %d %s", k, r.status, r.body)
		}
	}
	r, _ = c.do(t, http.MethodGet, "/applications/current/documents/cac", nil)
	var d struct{ DataBase64 string }
	json.Unmarshal(r.body, &d)
	if got, _ := base64.StdEncoding.DecodeString(d.DataBase64); !bytes.Equal(got, pdf) {
		t.Fatalf("the document comes back as it went: %d %s", r.status, r.body)
	}
	r, _ = c.do(t, http.MethodPost, "/applications/current/submission", nil)
	if r.status != http.StatusOK || !strings.Contains(string(r.body), `"submitted"`) {
		t.Fatalf("submitted: %d %s", r.status, r.body)
	}
}
