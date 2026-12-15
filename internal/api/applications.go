package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/argon/backend/internal/auth"
	"github.com/argon/backend/internal/email"
	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

// A SOCIETY'S APPLICATION (0078). The contact person's own short session,
// apart from every member's: its own cookie, its own CSRF token, and it
// reaches /applications/current only. Nothing here can reach a member's or an
// officer's endpoint, and a member's session reaches nothing here.

const applicationCookie = "__Host-argon_application"

type (
	appKey       struct{} // the application this request's session holds
	appTokenKey  struct{} // that session's token
	appIssuedKey struct{} // where a start or sign-in leaves its new token for the cookie
)

func applicationOf(ctx context.Context) string { a, _ := ctx.Value(appKey{}).(string); return a }

func (s *server) appCSRF(tok string) string {
	m := hmac.New(sha256.New, s.csrfKey)
	m.Write([]byte("argon-application-csrf:" + tok))
	return hex.EncodeToString(m.Sum(nil))
}

// appCodeDigest: a code is kept as its keyed digest, never itself.
func (s *server) appCodeDigest(code string) string {
	m := hmac.New(sha256.New, s.csrfKey)
	m.Write([]byte("argon-application-code:" + strings.TrimSpace(code)))
	return hex.EncodeToString(m.Sum(nil))
}

func appToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func sixDigits() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%06d", n.Int64())
}

// clientIP: nginx sets X-Forwarded-For to the caller's address, replacing any
// the caller sent; the API listens only behind it.
func clientIP(r *http.Request) string {
	if f := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0]); f != "" {
		return f
	}
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}

type ipKey struct{}

func isApplicationPath(p string) bool {
	return p == "/applications" || strings.HasPrefix(p, "/applications/")
}

// applicationGate: before any application handler. The paths that need the
// application's session find it in its cookie, and a change carries its CSRF
// token; a failure writes nothing.
func (s *server) applicationGate(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	ctx := context.WithValue(r.Context(), ipKey{}, clientIP(r))
	if !strings.HasPrefix(r.URL.Path, "/applications/current") && r.URL.Path != "/applications/sign-out" {
		return r.WithContext(ctx), true
	}
	tok := cookieValue(r, applicationCookie)
	var app *string
	if tok != "" {
		if err := s.db.QueryRow(ctx, `SELECT application_of_session($1)::text`, auth.TokenDigest(tok)).Scan(&app); err != nil {
			app = nil
		}
	}
	if app == nil {
		if tok != "" {
			setApplicationCookie(w, "", -1)
		}
		writeProblem(w, http.StatusUnauthorized, Problem{Code: "application_unauthenticated", Message: "sign in to your application again"})
		return nil, false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !hmac.Equal([]byte(r.Header.Get("X-CSRF-Token")), []byte(s.appCSRF(tok))) {
			writeProblem(w, http.StatusForbidden, Problem{Code: "csrf_failed", Message: "this request did not come from the page that signed in"})
			return nil, false
		}
	}
	ctx = context.WithValue(ctx, appKey{}, *app)
	ctx = context.WithValue(ctx, appTokenKey{}, tok)
	return r.WithContext(ctx), true
}

func setApplicationCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: applicationCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

// applicationCookies (strict middleware): a start or sign-in leaves its
// session in the cookie, never the body; signing out clears it.
func (s *server) applicationCookies(f StrictHandlerFunc, operationID string) StrictHandlerFunc {
	switch operationID {
	case "StartApplication", "SignInApplication", "EndApplicationSession":
	default:
		return f
	}
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request interface{}) (interface{}, error) {
		issued := new(string)
		res, err := f(context.WithValue(ctx, appIssuedKey{}, issued), w, r, request)
		if err != nil {
			return res, err
		}
		if *issued != "" {
			setApplicationCookie(w, *issued, 12*60*60)
		}
		if _, ended := res.(EndApplicationSession204Response); ended {
			setApplicationCookie(w, "", -1)
		}
		return res, nil
	}
}

func appRefusal(err error) (*Problem, error) {
	if code, msg, ok := dbRefusal(err); ok {
		return &Problem{Code: code, Message: msg}, nil
	}
	return nil, err
}

// ---- codes ----------------------------------------------------------------

func (s *server) RequestApplicationCode(ctx context.Context, req RequestApplicationCodeRequestObject) (RequestApplicationCodeResponseObject, error) {
	if req.Body == nil {
		return RequestApplicationCode400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	if s.email == nil || s.sms == nil {
		return RequestApplicationCode503JSONResponse{Code: "codes_unavailable", Message: "this server cannot send codes"}, nil
	}
	purpose := string(req.Body.Purpose)
	emailCode, phoneCode := sixDigits(), sixDigits()
	var phoneDigest any
	if purpose == "start" {
		phoneDigest = s.appCodeDigest(phoneCode)
	} else {
		phoneCode = emailCode // one code, sent both ways
	}
	ip, _ := ctx.Value(ipKey{}).(string)
	var id string
	var reaches bool
	err := s.db.QueryRow(ctx, `SELECT application_code_issue($1, $2, $3, $4, $5, $6)::text`,
		purpose, req.Body.Email, req.Body.Phone, s.appCodeDigest(emailCode), phoneDigest, ip).Scan(&id)
	if err != nil {
		p, err := appRefusal(err)
		if p != nil {
			return RequestApplicationCode422JSONResponse(*p), nil
		}
		return nil, err
	}
	if err := s.db.QueryRow(ctx, `SELECT purpose = 'start' OR application_id IS NOT NULL FROM application_codes WHERE id = $1`, id).Scan(&reaches); err != nil {
		return nil, err
	}
	if reaches { // a sign-in for no application sends nothing, and answers the same
		to := strings.ToLower(strings.TrimSpace(req.Body.Email))
		_, errE := s.email.Send(ctx, email.Message{To: to, Subject: "Your Argon code",
			Text: "Your code for your society's application to Argon is " + emailCode + ". It ends in 15 minutes. If you did not ask for it, ignore this email."})
		_, errS := s.sms.Send(ctx, req.Body.Phone, "Your Argon application code is "+phoneCode+". It ends in 15 minutes.")
		if errE != nil {
			s.log.Warn("application code email not sent", "code_id", id, "err", errE)
		}
		if errS != nil {
			s.log.Warn("application code SMS not sent", "code_id", id, "err", errS)
		}
		if errE != nil && errS != nil {
			return RequestApplicationCode503JSONResponse{Code: "codes_unsent", Message: "the codes could not be sent: try again"}, nil
		}
	}
	return RequestApplicationCode202JSONResponse{CodeId: uuidOf(id)}, nil
}

func codeOutcome(outcome string) Problem {
	if outcome == "wrong" {
		return Problem{Code: "code_wrong", Message: "that code is not right"}
	}
	return Problem{Code: "code_spent", Message: "that code has ended: ask for a new one"}
}

// ---- starting and signing in ------------------------------------------------

func (s *server) StartApplication(ctx context.Context, req StartApplicationRequestObject) (StartApplicationResponseObject, error) {
	if req.Body == nil {
		return StartApplication400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	b := req.Body
	tok := appToken()
	var outcome string
	var app *string
	err := s.db.QueryRow(ctx, `SELECT outcome, application_id::text FROM application_start($1, $2, $3, $4, $5, $6)`,
		b.CodeId, s.appCodeDigest(b.EmailCode), s.appCodeDigest(b.PhoneCode), b.ContactName, b.SocietyName, auth.TokenDigest(tok)).Scan(&outcome, &app)
	if err != nil {
		p, err := appRefusal(err)
		if p != nil {
			return StartApplication422JSONResponse(*p), nil
		}
		return nil, err
	}
	if outcome != "ok" || app == nil {
		return StartApplication422JSONResponse(codeOutcome(outcome)), nil
	}
	a, err := s.loadApplication(ctx, *app, tok)
	if err != nil {
		return nil, err
	}
	if issued, ok := ctx.Value(appIssuedKey{}).(*string); ok {
		*issued = tok
	}
	return StartApplication201JSONResponse(a), nil
}

func (s *server) SignInApplication(ctx context.Context, req SignInApplicationRequestObject) (SignInApplicationResponseObject, error) {
	if req.Body == nil {
		return SignInApplication400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	tok := appToken()
	var outcome string
	var app *string
	if err := s.db.QueryRow(ctx, `SELECT outcome, application_id::text FROM application_sign_in($1, $2, $3)`,
		req.Body.CodeId, s.appCodeDigest(req.Body.Code), auth.TokenDigest(tok)).Scan(&outcome, &app); err != nil {
		return nil, err
	}
	if outcome != "ok" || app == nil {
		return SignInApplication422JSONResponse(codeOutcome(outcome)), nil
	}
	a, err := s.loadApplication(ctx, *app, tok)
	if err != nil {
		return nil, err
	}
	if issued, ok := ctx.Value(appIssuedKey{}).(*string); ok {
		*issued = tok
	}
	return SignInApplication200JSONResponse(a), nil
}

func (s *server) EndApplicationSession(ctx context.Context, _ EndApplicationSessionRequestObject) (EndApplicationSessionResponseObject, error) {
	tok, _ := ctx.Value(appTokenKey{}).(string)
	if _, err := s.db.Exec(ctx, `SELECT application_end_session($1)`, auth.TokenDigest(tok)); err != nil {
		return nil, err
	}
	return EndApplicationSession204Response{}, nil
}

// ---- reading ------------------------------------------------------------------

func (s *server) loadApplication(ctx context.Context, id, tok string) (Application, error) {
	var a Application
	var state string
	var plan *string
	var wq, woq, sr int
	err := s.db.QueryRow(ctx, `SELECT id::text, state, contact_name, contact_email, contact_phone, society_name,
		registration_number, state_directorate, plan, bank_name, account_number, account_name,
		withdrawal_quorum, write_off_quorum, signatures_required, created_at, submitted_at, sent_back_reason
		FROM society_applications WHERE id = $1`, id).Scan(&id, &state, &a.ContactName, &a.ContactEmail, &a.ContactPhone, &a.SocietyName,
		&a.RegistrationNumber, &a.StateDirectorate, &plan, &a.BankName, &a.AccountNumber, &a.AccountName,
		&wq, &woq, &sr, &a.CreatedAt, &a.SubmittedAt, &a.SentBackReason)
	if err != nil {
		return a, err
	}
	a.Id, a.State = uuidOf(id), ApplicationState(state)
	a.WithdrawalQuorum, a.WriteOffQuorum, a.SignaturesRequired = wq, woq, sr
	a.Plan = plan
	a.People = []ApplicationPerson{}
	rows, err := s.db.Query(ctx, `SELECT full_name, phone, email, member_number, joined_on, post::text, is_signatory
		FROM application_people WHERE application_id = $1 ORDER BY line`, id)
	if err != nil {
		return a, err
	}
	defer rows.Close()
	for rows.Next() {
		var p ApplicationPerson
		var joined *time.Time
		var post *string
		var sig bool
		if err := rows.Scan(&p.FullName, &p.Phone, &p.Email, &p.MemberNumber, &joined, &post, &sig); err != nil {
			return a, err
		}
		if joined != nil {
			p.JoinedOn = &openapi_types.Date{Time: *joined}
		}
		if post != nil {
			v := ApplicationPersonPost(*post)
			p.Post = &v
		}
		p.Signatory = &sig
		a.People = append(a.People, p)
	}
	if err := rows.Err(); err != nil {
		return a, err
	}
	a.Documents = []ApplicationDocumentInfo{}
	drows, err := s.db.Query(ctx, `SELECT kind, file_name, content_type, octet_length(data), uploaded_at
		FROM application_documents WHERE application_id = $1 ORDER BY kind`, id)
	if err != nil {
		return a, err
	}
	defer drows.Close()
	for drows.Next() {
		var d ApplicationDocumentInfo
		var kind string
		if err := drows.Scan(&kind, &d.FileName, &d.ContentType, &d.SizeBytes, &d.UploadedAt); err != nil {
			return a, err
		}
		d.Kind = ApplicationDocumentKind(kind)
		a.Documents = append(a.Documents, d)
	}
	a.CsrfToken = s.appCSRF(tok)
	return a, drows.Err()
}

func (s *server) currentApplication(ctx context.Context) (Application, error) {
	tok, _ := ctx.Value(appTokenKey{}).(string)
	return s.loadApplication(ctx, applicationOf(ctx), tok)
}

func (s *server) GetApplication(ctx context.Context, _ GetApplicationRequestObject) (GetApplicationResponseObject, error) {
	a, err := s.currentApplication(ctx)
	if err != nil {
		return nil, err
	}
	return GetApplication200JSONResponse(a), nil
}

// ---- filling it in ------------------------------------------------------------

func (s *server) UpdateApplication(ctx context.Context, req UpdateApplicationRequestObject) (UpdateApplicationResponseObject, error) {
	if req.Body == nil {
		return UpdateApplication400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	js, err := json.Marshal(req.Body)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(ctx, `SELECT application_update($1, $2::jsonb)`, applicationOf(ctx), string(js)); err != nil {
		p, err := appRefusal(err)
		if p != nil {
			return UpdateApplication422JSONResponse(*p), nil
		}
		return nil, err
	}
	a, err := s.currentApplication(ctx)
	if err != nil {
		return nil, err
	}
	return UpdateApplication200JSONResponse(a), nil
}

func (s *server) SetApplicationPeople(ctx context.Context, req SetApplicationPeopleRequestObject) (SetApplicationPeopleResponseObject, error) {
	if req.Body == nil {
		return SetApplicationPeople400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	js, err := json.Marshal(req.Body.People)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(ctx, `SELECT application_set_people($1, $2::jsonb)`, applicationOf(ctx), string(js)); err != nil {
		p, err := appRefusal(err)
		if p != nil {
			return SetApplicationPeople422JSONResponse(*p), nil
		}
		return nil, err
	}
	a, err := s.currentApplication(ctx)
	if err != nil {
		return nil, err
	}
	return SetApplicationPeople200JSONResponse(a), nil
}

func (s *server) PutApplicationDocument(ctx context.Context, req PutApplicationDocumentRequestObject) (PutApplicationDocumentResponseObject, error) {
	if req.Body == nil {
		return PutApplicationDocument400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	data, err := base64.StdEncoding.DecodeString(req.Body.DataBase64)
	if err != nil {
		return PutApplicationDocument400JSONResponse{Code: "bad_request", Message: "the document is not base64"}, nil
	}
	if _, err := s.db.Exec(ctx, `SELECT application_put_document($1, $2, $3, $4, $5)`,
		applicationOf(ctx), string(req.Kind), req.Body.FileName, string(req.Body.ContentType), data); err != nil {
		p, err := appRefusal(err)
		if p != nil {
			return PutApplicationDocument422JSONResponse(*p), nil
		}
		return nil, err
	}
	a, err := s.currentApplication(ctx)
	if err != nil {
		return nil, err
	}
	return PutApplicationDocument200JSONResponse(a), nil
}

func (s *server) GetApplicationDocument(ctx context.Context, req GetApplicationDocumentRequestObject) (GetApplicationDocumentResponseObject, error) {
	var d ApplicationDocument
	var ct string
	var data []byte
	err := s.db.QueryRow(ctx, `SELECT file_name, content_type, data FROM application_documents WHERE application_id = $1 AND kind = $2`,
		applicationOf(ctx), string(req.Kind)).Scan(&d.FileName, &ct, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return GetApplicationDocument404JSONResponse(notFound("document")), nil
	}
	if err != nil {
		return nil, err
	}
	d.ContentType = ApplicationDocumentContentType(ct)
	d.DataBase64 = base64.StdEncoding.EncodeToString(data)
	return GetApplicationDocument200JSONResponse(d), nil
}

func (s *server) SubmitApplication(ctx context.Context, _ SubmitApplicationRequestObject) (SubmitApplicationResponseObject, error) {
	if _, err := s.db.Exec(ctx, `SELECT application_submit($1)`, applicationOf(ctx)); err != nil {
		p, err := appRefusal(err)
		if p != nil {
			return SubmitApplication422JSONResponse(*p), nil
		}
		return nil, err
	}
	a, err := s.currentApplication(ctx)
	if err != nil {
		return nil, err
	}
	return SubmitApplication200JSONResponse(a), nil
}
