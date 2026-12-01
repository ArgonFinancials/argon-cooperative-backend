//go:build tier1

// SERVICE TESTS — STAFF SIGN IN (stage 5, piece B; 0050). The reviewer,
// 2026-11-28: staff sign in by email and a one-time code that sets a PIN;
// never a password. Run against the real auth service, and (suite
// staffauth, --svc) against the reference in authfake_test.go broken one
// named way per run.
//
//   - a current staff account signs in by its email, in any case, and PIN;
//   - an ended one is refused exactly as an unknown email is;
//   - a new device's code goes to the account's own email, never by SMS, and
//     the send is recorded; with no email sender it is not sent, and that is
//     recorded and said;
//   - the operator's emailed code sets the first PIN, and signs them in.
package tier1

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/argon/backend/internal/auth"
)

type staffAuth struct {
	*svcT
	mail *mailbox
}

// newStaffAuth: the service under test, with an email sender (nil: none).
func newStaffAuth(t *testing.T, withMail bool) *staffAuth {
	t.Helper()
	s := &staffAuth{svcT: newSvc(t), mail: &mailbox{}}
	deps := auth.Deps{DB: db, SMS: s.sms, Notify: s.notify, CodeKey: []byte("test-code-key-not-a-secret"), Argon: testArgon}
	if withMail {
		deps.Email = s.mail
	}
	if brk, ok := os.LookupEnv("ARGON_TEST_AUTH_FAKE"); ok {
		s.svc = newFakeService(deps, brk)
	} else {
		svc, err := auth.New(deps)
		fixture(t, err, "the service")
		s.svc = svc
	}
	return s
}

type staffer struct{ user, email, pin, device string }

// staffWithPIN: a current staff account with a PIN and a trusted device.
func (s *staffAuth) staffWithPIN() staffer {
	s.t.Helper()
	st := staffer{user: newStaff(s.t, false), pin: "4827"}
	st.email = staffEmail(s.t, st.user)
	fixture(s.t, one(`INSERT INTO auth_credentials (user_id, pin_hash) VALUES ($1, $2)`, st.user, hashPIN(st.pin)), "their PIN")
	st.device = "device-" + digest()
	fixture(s.t, one(`INSERT INTO auth_devices (user_id, token_digest) VALUES ($1, $2)`, st.user, auth.TokenDigest(st.device)), "their trusted device")
	return st
}

var mailCode = regexp.MustCompile(`\b\d{6}\b`)

func TestSignInStaff01_AStaffAccountSignsInByItsEmailAndPIN(t *testing.T) {
	s := newStaffAuth(t, true)
	st := s.staffWithPIN()
	r, err := s.signIn(st.email, st.pin, st.device)
	if err != nil || r.SessionToken == "" {
		t.Fatalf("NOT SIGNED IN — a current staff account, its email, PIN and trusted device: %+v, %v", r, err)
	}
}

func TestSignInStaff02_TheEmailInAnyCase(t *testing.T) {
	s := newStaffAuth(t, true)
	st := s.staffWithPIN()
	upper := ""
	for _, r := range st.email {
		if r >= 'a' && r <= 'z' {
			r -= 32
		}
		upper += string(r)
	}
	r, err := s.signIn(upper, st.pin, st.device)
	if err != nil || r.SessionToken == "" {
		t.Fatalf("CASE MATTERS — %q signs in as %q does not: %+v, %v; an email is the same address in any case", upper, st.email, r, err)
	}
}

func TestSignInStaff03_AnEndedAccountIsRefusedAsAnUnknownOne(t *testing.T) {
	s := newStaffAuth(t, true)
	st := s.staffWithPIN()
	fixture(t, one(`SELECT operator_end_staff($1, 'Test Operator', 'tester@host', 'left Argon last week')`, st.user), "the account, ended")
	r1, e1 := s.signIn(st.email, st.pin, st.device)
	r2, e2 := s.signIn(fmt.Sprintf("nobody%d@example.com", seq.Add(1)), st.pin, "")
	if e1 == nil || r1.SessionToken != "" {
		t.Fatalf("STILL IN — an ended staff account signed in: %+v", r1)
	}
	if e2 == nil || e1.Error() != e2.Error() || r1 != r2 {
		t.Fatalf("TELLS — an ended account is refused as %q %+v, an unknown email as %q %+v; want the same answer", e1, r1, e2, r2)
	}
}

func TestSignInStaff04_ANewDevicesCodeGoesToTheirEmailAndIsRecorded(t *testing.T) {
	s := newStaffAuth(t, true)
	st := s.staffWithPIN()
	r, err := s.signIn(st.email, st.pin, "")
	if err != nil || r.Challenge == "" {
		t.Fatalf("NO CODE — a staff account on a new device: %+v, %v; want a code on its way", r, err)
	}
	if len(s.sms.sent) != 0 {
		t.Fatalf("BY SMS — a staff account's code went by SMS (%v); it goes to their own email", s.sms.sent)
	}
	got := s.mail.to(st.email)
	if len(got) != 1 {
		t.Fatalf("NOT EMAILED — %d messages to %s; want the one code", len(got), st.email)
	}
	var sends int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM email_sends WHERE staff_user = $1 AND kind = 'new_device' AND outcome = 'sent' AND auth_code_id IS NOT NULL`, st.user).Scan(&sends), "the sends")
	if sends != 1 {
		t.Fatalf("UNRECORDED — %d sends recorded for the staff account's code; want the one, naming the code", sends)
	}
	done, err := s.svc.VerifyCode(bg(), r.Challenge, mailCode.FindString(got[0].Text))
	if err != nil || done.SessionToken == "" {
		t.Fatalf("CODE REFUSED — the emailed code did not sign them in: %+v, %v", done, err)
	}
}

func TestSignInStaff05_NoEmailSenderIsSaidAndRecorded(t *testing.T) {
	s := newStaffAuth(t, false)
	st := s.staffWithPIN()
	_, err := s.signIn(st.email, st.pin, "")
	if !errors.Is(err, auth.ErrCodeNotSent) {
		t.Fatalf("UNSAID — with no email sender the staff account's code was answered %v; want ErrCodeNotSent", err)
	}
	var failed int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM email_sends WHERE staff_user = $1 AND outcome = 'failed'`, st.user).Scan(&failed), "the sends")
	if failed != 1 || len(s.sms.sent) != 0 {
		t.Fatalf("UNRECORDED — %d failed sends recorded, %d SMS sent; want the failure recorded, and no SMS", failed, len(s.sms.sent))
	}
}

func TestSignInStaff06_TheOperatorsCodeSetsTheFirstPIN(t *testing.T) {
	s := newStaffAuth(t, true)
	user := newStaff(t, false)
	text, dig := auth.DrawEnrolmentCode([]byte("test-code-key-not-a-secret"))
	fixture(t, one(`SELECT operator_issue_staff_enrolment($1, $2, 'Test Operator', 'tester@host', 'their first PIN, as they join')`, user, dig), "the operator's code")
	r, err := s.svc.Enrol(bg(), auth.EnrolRequest{Credential: staffEmail(t, user), Code: text, NewPIN: "583921"})
	if err != nil || r.SessionToken == "" || r.DeviceToken == "" {
		t.Fatalf("NOT ENROLLED — the operator's code and a new PIN: %+v, %v; want a session and a trusted device", r, err)
	}
	var pins int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM auth_credentials WHERE user_id = $1`, user).Scan(&pins), "the PIN")
	if pins != 1 {
		t.Fatalf("NO PIN — the staff account has %d PINs after enrolling", pins)
	}
}

// What must not change: a member still gets their code by SMS.
func TestSignInStaff_Control_AMemberStillGetsAnSMS(t *testing.T) {
	s := newStaffAuth(t, true)
	m := s.member("Member")
	r, err := s.signIn(m.phone, m.pin, "")
	if err != nil || r.Challenge == "" || len(s.sms.sent) != 1 || len(s.mail.sent) != 0 {
		t.Fatalf("MEMBER CHANGED — a member on a new device: %+v, %v, %d SMS, %d emails; want one SMS and no email", r, err, len(s.sms.sent), len(s.mail.sent))
	}
}
