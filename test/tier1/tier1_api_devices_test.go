//go:build tier1

// ACCEPTANCE TESTS — THE CALLER'S OWN DEVICES OVER HTTP (0057).
// GET /me/devices lists their devices and no one else's: which is in use,
// which has someone signed in. POST /me/devices/{d}/revocation, on a step-up
// for device_revocation, revokes one of their other devices and signs it out;
// another person's device is 404; the device in use and a revoked one are 409.
package tier1

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/argon/backend/internal/auth"
)

type ownDeviceOut struct {
	DeviceId  string  `json:"deviceId"`
	RevokedAt *string `json:"revokedAt"`
	SignedIn  bool    `json:"signedIn"`
	Current   bool    `json:"current"`
}

// onTok: a request on the session behind tok.
func (w *mapi) onTok(t *testing.T, method, tok, path string, body any) resp {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, w.srv.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	r, err := http.DefaultClient.Do(req)
	fixture(t, err, method+" "+path)
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return resp{r.StatusCode, b}
}

func (w *mapi) devices(t *testing.T, tok string) map[string]ownDeviceOut {
	t.Helper()
	r := w.onTok(t, http.MethodGet, tok, "/me/devices", nil)
	if r.status != http.StatusOK {
		t.Fatalf("REFUSED — GET /me/devices: %d %s", r.status, r.body)
	}
	var list []ownDeviceOut
	fixture(t, json.Unmarshal(r.body, &list), "the device list")
	out := map[string]ownDeviceOut{}
	for _, d := range list {
		out[d.DeviceId] = d
	}
	return out
}

func (w *mapi) revokeDev(t *testing.T, tok, dev, proof string) resp {
	t.Helper()
	return w.onTok(t, http.MethodPost, tok, "/me/devices/"+dev+"/revocation", map[string]string{"pinProofId": proof})
}

func deviceOf(t *testing.T, tok string) (dev string) {
	t.Helper()
	fixture(t, db.QueryRow(bg(), `SELECT device_id::text FROM auth_sessions WHERE token_digest = $1`, auth.TokenDigest(tok)).Scan(&dev), "the session's device")
	return
}

func TestApiDevices01_TheirDevicesAndNoOneElses(t *testing.T) {
	w := newMoneyAPI(t)
	user, _ := vfdMember(t, w.mworld, "active")
	tok := signIn(t, user)
	other := signIn(t, user)
	gone := signIn(t, user)
	fixture(t, one(`UPDATE auth_sessions SET ended_at = now(), ended_by_session = id WHERE token_digest = $1`, auth.TokenDigest(gone)), "a session that signed out")
	stranger, _ := vfdMember(t, w.mworld, "active")
	theirs := deviceOf(t, signIn(t, stranger))

	got := w.devices(t, tok)
	if _, ok := got[theirs]; ok {
		t.Fatalf("TOLD — another person's device is in the list")
	}
	if len(got) != 3 {
		t.Fatalf("WRONG LIST — %d devices; want their 3", len(got))
	}
	here, there, out := got[deviceOf(t, tok)], got[deviceOf(t, other)], got[deviceOf(t, gone)]
	if !here.Current || there.Current || out.Current {
		t.Fatalf("WRONG CURRENT — the device in use is not the only one marked current (%v %v %v)", here.Current, there.Current, out.Current)
	}
	if !here.SignedIn || !there.SignedIn || out.SignedIn {
		t.Fatalf("WRONG SIGNED IN — want in use and other signed in, the signed-out one not (%v %v %v)", here.SignedIn, there.SignedIn, out.SignedIn)
	}
}

func TestApiDevices02_ARevokedDeviceIsSignedOut(t *testing.T) {
	w := newMoneyAPI(t)
	user, _ := vfdMember(t, w.mworld, "active")
	tok := signIn(t, user)
	lost := signIn(t, user)
	dev := deviceOf(t, lost)
	if r := w.revokeDev(t, tok, dev, stepUp(t, user, "device_revocation")); r.status != http.StatusNoContent {
		t.Fatalf("REFUSED — revoking another of their own devices: %d %s; want 204", r.status, r.body)
	}
	if r := w.onTok(t, http.MethodGet, lost, "/me/devices", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("STILL SIGNED IN — the revoked device's session answered %d; want 401", r.status)
	}
	d := w.devices(t, tok)[dev]
	if d.RevokedAt == nil || d.SignedIn {
		t.Fatalf("NOT SHOWN — the revoked device listed as revoked %v, signed in %v", d.RevokedAt != nil, d.SignedIn)
	}
	if !sessionLive(t, tok) {
		t.Fatalf("SIGNED OUT — the session that revoked it ended")
	}
}

func TestApiDevices03_OnlyTheirOwnOnTheirOwnProof(t *testing.T) {
	w := newMoneyAPI(t)
	user, _ := vfdMember(t, w.mworld, "active")
	tok := signIn(t, user)
	stranger, _ := vfdMember(t, w.mworld, "active")
	theirs := deviceOf(t, signIn(t, stranger))
	wantProblem(t, w.revokeDev(t, tok, theirs, stepUp(t, user, "device_revocation")), http.StatusNotFound, "not_found", "another person's device")
	mine := deviceOf(t, signIn(t, user))
	wantProblem(t, w.revokeDev(t, tok, mine, stepUp(t, user, "pin_change")), http.StatusForbidden, "step_up_required", "a proof for another act")
	wantProblem(t, w.revokeDev(t, tok, mine, stepUp(t, stranger, "device_revocation")), http.StatusForbidden, "step_up_required", "another person's proof")
	if deviceRevoked(t, mine) || deviceRevoked(t, theirs) {
		t.Fatalf("REVOKED — on a refused request")
	}
}

func TestApiDevices04_NotTheOneInUseNorTwice(t *testing.T) {
	w := newMoneyAPI(t)
	user, _ := vfdMember(t, w.mworld, "active")
	tok := signIn(t, user)
	wantProblem(t, w.revokeDev(t, tok, deviceOf(t, tok), stepUp(t, user, "device_revocation")), http.StatusConflict, "device_not_this_one", "the device in use")
	dev := deviceOf(t, signIn(t, user))
	if r := w.revokeDev(t, tok, dev, stepUp(t, user, "device_revocation")); r.status != http.StatusNoContent {
		t.Fatalf("FIXTURE: the first revocation: %d %s", r.status, r.body)
	}
	wantProblem(t, w.revokeDev(t, tok, dev, stepUp(t, user, "device_revocation")), http.StatusConflict, "device_revoked_already", "a revoked device again")
}
