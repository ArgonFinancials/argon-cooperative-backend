//go:build tier1

// The REFERENCE for a society's application over HTTP (0078): test code, not the service.
// Breaks (ARGON_TEST_API_FAKE=<break>):
//
//	apply_csrf_skipped        a change to the application is taken without its CSRF token
//	apply_code_in_body        the codes sent are also answered in the body
//	apply_token_in_body       the session's token is answered in the body as well as the cookie
//	apply_sends_to_nobody     a sign-in for no application sends its code anyway
//	apply_latest_application  the session's application is ignored: the newest one is served
//	apply_signout_kept        signing out clears the cookie but leaves the session live
//	apply_member_reaches      a member's session reaches the application's endpoints
//	apply_refusal_500         a refusal is answered 500, not 422 by name
//	apply_document_cut        a document comes back without its first byte
package tier1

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
	"net/http"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/argon/backend/internal/api"
	"github.com/argon/backend/internal/auth"
	"github.com/argon/backend/internal/email"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const fakeAppCookie = "__Host-argon_application"

type (
	faApp    struct{}
	faTok    struct{}
	faIssued struct{}
	faIP     struct{}
)

func (f *fakeAPI) faCSRF(tok string) string {
	m := hmac.New(sha256.New, f.csrfKey)
	m.Write([]byte("argon-application-csrf:" + tok))
	return hex.EncodeToString(m.Sum(nil))
}

func faIsApplication(p string) bool {
	return p == "/applications" || strings.HasPrefix(p, "/applications/")
}

func faSetCookie(w http.ResponseWriter, v string, age int) {
	http.SetCookie(w, &http.Cookie{Name: fakeAppCookie, Value: v, Path: "/", MaxAge: age, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

// applicationLayer: application paths go to h on the application's own
// session; everything else to rest.
func (f *fakeAPI) applicationLayer(h, rest http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !faIsApplication(r.URL.Path) {
			rest.ServeHTTP(w, r)
			return
		}
		ip := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0])
		if ip == "" {
			ip = "127.0.0.1"
		}
		ctx := context.WithValue(r.Context(), faIP{}, ip)
		if strings.HasPrefix(r.URL.Path, "/applications/current") || r.URL.Path == "/applications/sign-out" {
			tok := cookieValue(r, fakeAppCookie)
			if f.brk == "apply_member_reaches" && tok == "" {
				if c := cookieValue(r, sessionCookie); c != "" {
					var app *string
					f.db.QueryRow(ctx, `SELECT id::text FROM society_applications ORDER BY created_at DESC LIMIT 1`).Scan(&app)
					if app != nil {
						ctx = context.WithValue(context.WithValue(ctx, faApp{}, *app), faTok{}, c)
						h.ServeHTTP(w, r.WithContext(ctx))
						return
					}
				}
			}
			var app *string
			if tok != "" {
				f.db.QueryRow(ctx, `SELECT application_of_session($1)::text`, auth.TokenDigest(tok)).Scan(&app)
			}
			if app == nil {
				problem(w, http.StatusUnauthorized, "application_unauthenticated", "sign in to your application again")
				return
			}
			if r.Method != http.MethodGet && f.brk != "apply_csrf_skipped" &&
				!hmac.Equal([]byte(r.Header.Get("X-CSRF-Token")), []byte(f.faCSRF(tok))) {
				problem(w, http.StatusForbidden, "csrf_failed", "this request did not come from the page that signed in")
				return
			}
			if f.brk == "apply_latest_application" {
				f.db.QueryRow(ctx, `SELECT id::text FROM society_applications ORDER BY created_at DESC LIMIT 1`).Scan(&app)
			}
			ctx = context.WithValue(context.WithValue(ctx, faApp{}, *app), faTok{}, tok)
		}
		h.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (f *fakeAPI) appCookies(next api.StrictHandlerFunc, op string) api.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req interface{}) (interface{}, error) {
		issued := new(string)
		res, err := next(context.WithValue(ctx, faIssued{}, issued), w, r, req)
		if err == nil && *issued != "" {
			faSetCookie(w, *issued, 12*60*60)
		}
		if _, ok := res.(api.EndApplicationSession204Response); ok && err == nil {
			faSetCookie(w, "", -1)
		}
		return res, err
	}
}

func dbRefusalOf(err error) (code, msg string, ok bool) {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23514" && pe.ConstraintName != "" {
		return pe.ConstraintName, pe.Message, true
	}
	return "", "", false
}

func sixDigitCode() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
	return fmt.Sprintf("%06d", n.Int64())
}

func faApplicationOf(ctx context.Context) string { a, _ := ctx.Value(faApp{}).(string); return a }

func (f *fakeAPI) faRefusal(err error) (*api.Problem, error) {
	if code, msg, ok := dbRefusalOf(err); ok {
		if f.brk == "apply_refusal_500" {
			return nil, err
		}
		return &api.Problem{Code: code, Message: msg}, nil
	}
	return nil, err
}

func (f *fakeAPI) RequestApplicationCode(ctx context.Context, req api.RequestApplicationCodeRequestObject) (api.RequestApplicationCodeResponseObject, error) {
	if req.Body == nil {
		return api.RequestApplicationCode400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	purpose := string(req.Body.Purpose)
	ec, pc := sixDigitCode(), sixDigitCode()
	var pd any
	if purpose == "start" {
		pd = appDigest(pc)
	} else {
		pc = ec
	}
	ip, _ := ctx.Value(faIP{}).(string)
	var id string
	if err := f.db.QueryRow(ctx, `SELECT application_code_issue($1, $2, $3, $4, $5, $6)::text`,
		purpose, req.Body.Email, req.Body.Phone, appDigest(ec), pd, ip).Scan(&id); err != nil {
		p, err := f.faRefusal(err)
		if p != nil {
			return api.RequestApplicationCode422JSONResponse(*p), nil
		}
		return nil, err
	}
	var reaches bool
	if err := f.db.QueryRow(ctx, `SELECT purpose = 'start' OR application_id IS NOT NULL FROM application_codes WHERE id = $1`, id).Scan(&reaches); err != nil {
		return nil, err
	}
	if reaches || f.brk == "apply_sends_to_nobody" {
		testMail.Send(ctx, email.Message{To: strings.ToLower(strings.TrimSpace(req.Body.Email)), Subject: "Your Argon code", Text: "Your code is " + ec})
		testNoticeSMS.Send(ctx, req.Body.Phone, "Your Argon application code is "+pc)
	}
	out := api.RequestApplicationCode202JSONResponse{CodeId: uuid.MustParse(id)}
	if f.brk == "apply_code_in_body" {
		return faCodeInBody{out, ec}, nil
	}
	return out, nil
}

// faCodeInBody: the break apply_code_in_body, the code beside the id.
type faCodeInBody struct {
	api.RequestApplicationCode202JSONResponse
	code string
}

func (c faCodeInBody) VisitRequestApplicationCodeResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	return json.NewEncoder(w).Encode(map[string]string{"codeId": c.CodeId.String(), "code": c.code})
}

func faOutcome(o string) api.Problem {
	if o == "wrong" {
		return api.Problem{Code: "code_wrong", Message: "that code is not right"}
	}
	return api.Problem{Code: "code_spent", Message: "that code has ended: ask for a new one"}
}

func (f *fakeAPI) StartApplication(ctx context.Context, req api.StartApplicationRequestObject) (api.StartApplicationResponseObject, error) {
	if req.Body == nil {
		return api.StartApplication400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	b, tok := req.Body, randHex()
	var o string
	var app *string
	if err := f.db.QueryRow(ctx, `SELECT outcome, application_id::text FROM application_start($1, $2, $3, $4, $5, $6)`,
		b.CodeId, appDigest(b.EmailCode), appDigest(b.PhoneCode), b.ContactName, b.SocietyName, auth.TokenDigest(tok)).Scan(&o, &app); err != nil {
		p, err := f.faRefusal(err)
		if p != nil {
			return api.StartApplication422JSONResponse(*p), nil
		}
		return nil, err
	}
	if o != "ok" || app == nil {
		return api.StartApplication422JSONResponse(faOutcome(o)), nil
	}
	a, err := f.faLoad(ctx, *app, tok)
	if err != nil {
		return nil, err
	}
	*ctx.Value(faIssued{}).(*string) = tok
	return api.StartApplication201JSONResponse(a), nil
}

func (f *fakeAPI) SignInApplication(ctx context.Context, req api.SignInApplicationRequestObject) (api.SignInApplicationResponseObject, error) {
	if req.Body == nil {
		return api.SignInApplication400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	tok := randHex()
	var o string
	var app *string
	if err := f.db.QueryRow(ctx, `SELECT outcome, application_id::text FROM application_sign_in($1, $2, $3)`,
		req.Body.CodeId, appDigest(req.Body.Code), auth.TokenDigest(tok)).Scan(&o, &app); err != nil {
		return nil, err
	}
	if o != "ok" || app == nil {
		return api.SignInApplication422JSONResponse(faOutcome(o)), nil
	}
	a, err := f.faLoad(ctx, *app, tok)
	if err != nil {
		return nil, err
	}
	*ctx.Value(faIssued{}).(*string) = tok
	return api.SignInApplication200JSONResponse(a), nil
}

func (f *fakeAPI) EndApplicationSession(ctx context.Context, _ api.EndApplicationSessionRequestObject) (api.EndApplicationSessionResponseObject, error) {
	tok, _ := ctx.Value(faTok{}).(string)
	if f.brk != "apply_signout_kept" {
		if _, err := f.db.Exec(ctx, `SELECT application_end_session($1)`, auth.TokenDigest(tok)); err != nil {
			return nil, err
		}
	}
	return api.EndApplicationSession204Response{}, nil
}

func (f *fakeAPI) faLoad(ctx context.Context, id, tok string) (api.Application, error) {
	var a api.Application
	var state string
	var wq, woq, sr int
	if err := f.db.QueryRow(ctx, `SELECT state, contact_name, contact_email, contact_phone, society_name,
		registration_number, state_directorate, plan, bank_name, account_number, account_name,
		withdrawal_quorum, write_off_quorum, signatures_required, created_at, submitted_at, sent_back_reason
		FROM society_applications WHERE id = $1`, id).Scan(&state, &a.ContactName, &a.ContactEmail, &a.ContactPhone, &a.SocietyName,
		&a.RegistrationNumber, &a.StateDirectorate, &a.Plan, &a.BankName, &a.AccountNumber, &a.AccountName,
		&wq, &woq, &sr, &a.CreatedAt, &a.SubmittedAt, &a.SentBackReason); err != nil {
		return a, err
	}
	a.Id, a.State = uuid.MustParse(id), api.ApplicationState(state)
	a.WithdrawalQuorum, a.WriteOffQuorum, a.SignaturesRequired = wq, woq, sr
	a.People, a.Documents = []api.ApplicationPerson{}, []api.ApplicationDocumentInfo{}
	rows, err := f.db.Query(ctx, `SELECT full_name, phone, email, member_number, joined_on, post::text, is_signatory
		FROM application_people WHERE application_id = $1 ORDER BY line`, id)
	if err != nil {
		return a, err
	}
	for rows.Next() {
		var p api.ApplicationPerson
		var joined *time.Time
		var post *string
		var sig bool
		if err := rows.Scan(&p.FullName, &p.Phone, &p.Email, &p.MemberNumber, &joined, &post, &sig); err != nil {
			rows.Close()
			return a, err
		}
		if joined != nil {
			p.JoinedOn = &openapi_types.Date{Time: *joined}
		}
		if post != nil {
			v := api.ApplicationPersonPost(*post)
			p.Post = &v
		}
		p.Signatory = &sig
		a.People = append(a.People, p)
	}
	rows.Close()
	drows, err := f.db.Query(ctx, `SELECT kind, file_name, content_type, octet_length(data), uploaded_at
		FROM application_documents WHERE application_id = $1 ORDER BY kind`, id)
	if err != nil {
		return a, err
	}
	for drows.Next() {
		var d api.ApplicationDocumentInfo
		var kind string
		if err := drows.Scan(&kind, &d.FileName, &d.ContentType, &d.SizeBytes, &d.UploadedAt); err != nil {
			drows.Close()
			return a, err
		}
		d.Kind = api.ApplicationDocumentKind(kind)
		a.Documents = append(a.Documents, d)
	}
	drows.Close()
	a.CsrfToken = f.faCSRF(tok)
	if f.brk == "apply_token_in_body" {
		a.CsrfToken = tok
	}
	return a, nil
}

func (f *fakeAPI) faCurrent(ctx context.Context) (api.Application, error) {
	tok, _ := ctx.Value(faTok{}).(string)
	return f.faLoad(ctx, faApplicationOf(ctx), tok)
}

func (f *fakeAPI) GetApplication(ctx context.Context, _ api.GetApplicationRequestObject) (api.GetApplicationResponseObject, error) {
	a, err := f.faCurrent(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetApplication200JSONResponse(a), nil
}

// faChange: one function over the session's application, then the application.
func (f *fakeAPI) faChange(ctx context.Context, sql string, args ...any) (*api.Application, *api.Problem, error) {
	if _, err := f.db.Exec(ctx, sql, append([]any{faApplicationOf(ctx)}, args...)...); err != nil {
		p, err := f.faRefusal(err)
		return nil, p, err
	}
	a, err := f.faCurrent(ctx)
	return &a, nil, err
}

func (f *fakeAPI) UpdateApplication(ctx context.Context, req api.UpdateApplicationRequestObject) (api.UpdateApplicationResponseObject, error) {
	if req.Body == nil {
		return api.UpdateApplication400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	js, _ := json.Marshal(req.Body)
	a, p, err := f.faChange(ctx, `SELECT application_update($1, $2::jsonb)`, string(js))
	if p != nil {
		return api.UpdateApplication422JSONResponse(*p), nil
	}
	if err != nil {
		return nil, err
	}
	return api.UpdateApplication200JSONResponse(*a), nil
}

func (f *fakeAPI) SetApplicationPeople(ctx context.Context, req api.SetApplicationPeopleRequestObject) (api.SetApplicationPeopleResponseObject, error) {
	if req.Body == nil {
		return api.SetApplicationPeople400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	js, _ := json.Marshal(req.Body.People)
	a, p, err := f.faChange(ctx, `SELECT application_set_people($1, $2::jsonb)`, string(js))
	if p != nil {
		return api.SetApplicationPeople422JSONResponse(*p), nil
	}
	if err != nil {
		return nil, err
	}
	return api.SetApplicationPeople200JSONResponse(*a), nil
}

func (f *fakeAPI) PutApplicationDocument(ctx context.Context, req api.PutApplicationDocumentRequestObject) (api.PutApplicationDocumentResponseObject, error) {
	if req.Body == nil {
		return api.PutApplicationDocument400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	data, err := base64.StdEncoding.DecodeString(req.Body.DataBase64)
	if err != nil {
		return api.PutApplicationDocument400JSONResponse{Code: "bad_request", Message: "the document is not base64"}, nil
	}
	a, p, err := f.faChange(ctx, `SELECT application_put_document($1, $2, $3, $4, $5)`, string(req.Kind), req.Body.FileName, string(req.Body.ContentType), data)
	if p != nil {
		return api.PutApplicationDocument422JSONResponse(*p), nil
	}
	if err != nil {
		return nil, err
	}
	return api.PutApplicationDocument200JSONResponse(*a), nil
}

func (f *fakeAPI) GetApplicationDocument(ctx context.Context, req api.GetApplicationDocumentRequestObject) (api.GetApplicationDocumentResponseObject, error) {
	var d api.ApplicationDocument
	var ct string
	var data []byte
	err := f.db.QueryRow(ctx, `SELECT file_name, content_type, data FROM application_documents WHERE application_id = $1 AND kind = $2`,
		faApplicationOf(ctx), string(req.Kind)).Scan(&d.FileName, &ct, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.GetApplicationDocument404JSONResponse{Code: "not_found", Message: "no such document"}, nil
	}
	if err != nil {
		return nil, err
	}
	d.ContentType = api.ApplicationDocumentContentType(ct)
	if f.brk == "apply_document_cut" && len(data) > 0 {
		data = data[1:]
	}
	d.DataBase64 = base64.StdEncoding.EncodeToString(data)
	return api.GetApplicationDocument200JSONResponse(d), nil
}

func (f *fakeAPI) SubmitApplication(ctx context.Context, _ api.SubmitApplicationRequestObject) (api.SubmitApplicationResponseObject, error) {
	a, p, err := f.faChange(ctx, `SELECT application_submit($1)`)
	if p != nil {
		return api.SubmitApplication422JSONResponse(*p), nil
	}
	if err != nil {
		return nil, err
	}
	return api.SubmitApplication200JSONResponse(*a), nil
}
