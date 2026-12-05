//go:build tier1

// ACCEPTANCE TESTS — THE CALLER CHANGES THEIR OWN PIN (PUT /me/pin).
// On a step-up for pin_change (the CURRENT PIN); the new PIN meets the one
// rule (six digits, not trivial, not the end of their own phone) before the
// proof is spent; only its argon2id hash is stored; every OTHER session ends,
// this one stays.
package tier1

import (
	"bytes"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/argon/backend/internal/auth"
	"golang.org/x/crypto/argon2"
)

// pinIs: the user's stored PIN hash verifies pin.
func pinIs(t *testing.T, user, pin string) bool {
	t.Helper()
	var phc string
	fixture(t, db.QueryRow(bg(), `SELECT pin_hash FROM auth_credentials WHERE user_id = $1`, user).Scan(&phc), "the stored PIN")
	f := strings.Split(phc, "$") // "", argon2id, v=19, m=..,t=..,p=.., salt, hash
	if len(f) != 6 || f[1] != "argon2id" {
		t.Fatalf("NOT ARGON2ID — the stored PIN is not an argon2id hash")
	}
	var m, it uint32
	var p uint8
	if _, err := fmt.Sscanf(f[3], "m=%d,t=%d,p=%d", &m, &it, &p); err != nil {
		t.Fatalf("FIXTURE: the hash's parameters: %v", err)
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(f[4])
	sum, err2 := base64.RawStdEncoding.DecodeString(f[5])
	if err1 != nil || err2 != nil {
		t.Fatalf("FIXTURE: the hash's salt or sum")
	}
	return subtle.ConstantTimeCompare(argon2.IDKey([]byte(pin), salt, it, m, p, uint32(len(sum))), sum) == 1
}

// changePin: PUT /me/pin on the session behind tok.
func (w *mapi) changePin(t *testing.T, tok, newPin, proof string) resp {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"newPin": newPin, "pinProofId": proof})
	req, _ := http.NewRequest(http.MethodPut, w.srv.URL+"/me/pin", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("FIXTURE: PUT /me/pin: %v", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return resp{status: res.StatusCode, body: body}
}

func sessionLive(t *testing.T, tok string) bool {
	t.Helper()
	var live bool
	fixture(t, db.QueryRow(bg(), `SELECT ended_at IS NULL FROM auth_sessions WHERE token_digest = $1`, auth.TokenDigest(tok)).Scan(&live), "the session")
	return live
}

func TestApiOwnPin01_TheirNewPINIsStoredHashed(t *testing.T) {
	w := newMoneyAPI(t)
	user, _ := vfdMember(t, w.mworld, "active")
	tok := signIn(t, user)
	r := w.changePin(t, tok, "583914", stepUp(t, user, "pin_change"))
	if r.status != http.StatusNoContent {
		t.Fatalf("REFUSED — a member changing their own PIN: %d %s; want 204", r.status, r.body)
	}
	if bytes.Contains(r.body, []byte("583914")) {
		t.Fatalf("TOLD — the answer carries the new PIN")
	}
	if !pinIs(t, user, "583914") || pinIs(t, user, "4827") {
		t.Fatalf("NOT CHANGED — the stored PIN is not the new one (or is still the old)")
	}
}

func TestApiOwnPin02_OtherSessionsEndThisOneStays(t *testing.T) {
	w := newMoneyAPI(t)
	user, _ := vfdMember(t, w.mworld, "active")
	other := signIn(t, user)
	tok := signIn(t, user)
	if r := w.changePin(t, tok, "583914", stepUp(t, user, "pin_change")); r.status != http.StatusNoContent {
		t.Fatalf("REFUSED — %d %s", r.status, r.body)
	}
	if sessionLive(t, other) {
		t.Fatalf("STILL SIGNED IN — another device's session lives on after the PIN changed; it must ask for the new PIN")
	}
	if !sessionLive(t, tok) {
		t.Fatalf("SIGNED OUT — the session that changed the PIN ended; only the others end")
	}
}

// The rule first: a refused PIN spends nothing, and the same proof then works.
func TestApiOwnPin03_TheNewPINMeetsTheRuleFirst(t *testing.T) {
	w := newMoneyAPI(t)
	user, mem := vfdMember(t, w.mworld, "active")
	var phone string
	fixture(t, db.QueryRow(bg(), `SELECT phone FROM members WHERE id = $1`, mem).Scan(&phone), "the member's phone")
	tok := signIn(t, user)
	proof := stepUp(t, user, "pin_change")
	for pin, what := range map[string]string{"123456": "a straight run", "000000": "one digit", "12345": "five digits", "58391a": "a letter", phone[len(phone)-6:]: "the end of their own phone number"} {
		wantProblem(t, w.changePin(t, tok, pin, proof), http.StatusUnprocessableEntity, "pin_not_allowed", "a new PIN that is "+what)
	}
	if !pinIs(t, user, "4827") {
		t.Fatalf("CHANGED — a refused PIN changed the stored one")
	}
	if r := w.changePin(t, tok, "583914", proof); r.status != http.StatusNoContent {
		t.Fatalf("SPENT — the proof, after refusals of the PIN alone: %d %s; want 204", r.status, r.body)
	}
}

func TestApiOwnPin04_OnTheirOwnCurrentPIN(t *testing.T) {
	w := newMoneyAPI(t)
	user, _ := vfdMember(t, w.mworld, "active")
	tok := signIn(t, user)
	wantProblem(t, w.changePin(t, tok, "583914", stepUp(t, user, "member_bank_account")), http.StatusForbidden, "step_up_required", "a proof for another act")
	other, _ := vfdMember(t, w.mworld, "active")
	wantProblem(t, w.changePin(t, tok, "583914", stepUp(t, other, "pin_change")), http.StatusForbidden, "step_up_required", "another person's proof")
	if !pinIs(t, user, "4827") {
		t.Fatalf("CHANGED — on a proof that was not theirs for this act")
	}
}
