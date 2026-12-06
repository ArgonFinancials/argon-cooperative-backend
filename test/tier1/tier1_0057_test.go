//go:build tier1

// ACCEPTANCE TESTS — 0057: A PERSON REVOKES ONE OF THEIR OWN DEVICES.
//
//	WHO: the person, on their own step-up (device_revocation), from their own
//	live session.
//	WHICH: their own device, not yet revoked, not the one this session is on.
//	THE EFFECT: the device revoked, every live session on it ended (by this
//	session); nothing else touched.
//	A device is named on this act and no other.
package tier1

import (
	"testing"

	"github.com/argon/backend/internal/auth"
	"github.com/jackc/pgx/v5"
)

type devWorld struct {
	user, other string
	here        string // the session the person acts from
	hereDevice  string
}

// device: a trusted device of user, with one live session on it.
func device(t *testing.T, user string) (dev, session string) {
	t.Helper()
	fixture(t, db.QueryRow(bg(), `INSERT INTO auth_devices (user_id, token_digest) VALUES ($1, $2) RETURNING id::text`, user, auth.TokenDigest(randHex())).Scan(&dev), "a device")
	fixture(t, db.QueryRow(bg(), `INSERT INTO auth_sessions (user_id, device_id, token_digest) VALUES ($1, $2, $3) RETURNING id::text`, user, dev, auth.TokenDigest(randHex())).Scan(&session), "a session on it")
	return
}

// bareDevice: a trusted device of user with no session on it (one that only
// this act revokes: 0003 already revokes a device whose session another ends).
func bareDevice(t *testing.T, user string) (dev string) {
	t.Helper()
	fixture(t, db.QueryRow(bg(), `INSERT INTO auth_devices (user_id, token_digest) VALUES ($1, $2) RETURNING id::text`, user, auth.TokenDigest(randHex())).Scan(&dev), "a device")
	return
}

func newDevWorld(t *testing.T) *devWorld {
	t.Helper()
	s := newSociety(t)
	w := &devWorld{user: s.user("Device Owner"), other: s.user("Someone Else")}
	w.hereDevice, w.here = device(t, w.user)
	return w
}

type revoke struct {
	actor, session, device string
	kind                   string // "" = device_revocation
}

func revokeDevice(t *testing.T, r revoke) error {
	t.Helper()
	if r.kind == "" {
		r.kind = "device_revocation"
	}
	proof := stepUp(t, r.actor, r.kind)
	return tx(func(x pgx.Tx) error {
		_, err := x.Exec(bg(), `INSERT INTO credential_acts (kind, actor_user_id, proof_id, actor_session_id, target_device_id) VALUES ($1, $2, $3, $4, $5)`,
			r.kind, r.actor, proof, nz(r.session), nz(r.device))
		return err
	})
}

func deviceRevoked(t *testing.T, dev string) bool {
	t.Helper()
	var yes bool
	fixture(t, db.QueryRow(bg(), `SELECT revoked_at IS NOT NULL FROM auth_devices WHERE id = $1`, dev).Scan(&yes), "the device")
	return yes
}

func sessionEndedBy(t *testing.T, session string) (ended bool, by string) {
	t.Helper()
	var b *string
	fixture(t, db.QueryRow(bg(), `SELECT ended_at IS NOT NULL, ended_by_session::text FROM auth_sessions WHERE id = $1`, session).Scan(&ended, &b), "the session")
	if b != nil {
		by = *b
	}
	return
}

func TestRevokeDevice01_FromTheirOwnLiveSession(t *testing.T) {
	w := newDevWorld(t)
	dev, _ := device(t, w.user)
	refused(t, revokeDevice(t, revoke{actor: w.user, device: dev}), "a revocation from no session", refusedAs("device_revocation_from_own_session"))
	_, theirs := device(t, w.other)
	refused(t, revokeDevice(t, revoke{actor: w.user, session: theirs, device: dev}), "a revocation from another person's session", refusedAs("device_revocation_from_own_session"))
	_, ended := device(t, w.user)
	fixture(t, one(`UPDATE auth_sessions SET ended_at = now(), ended_by_session = id WHERE id = $1`, ended), "an ended session")
	refused(t, revokeDevice(t, revoke{actor: w.user, session: ended, device: dev}), "a revocation from an ended session", refusedAs("device_revocation_from_own_session"))
}

func TestRevokeDevice02_OnlyTheirOwnDevice(t *testing.T) {
	w := newDevWorld(t)
	refused(t, revokeDevice(t, revoke{actor: w.user, session: w.here, device: bareDevice(t, w.other)}), "someone else's device", refusedAs("device_is_theirs"))
}

func TestRevokeDevice03_NotTheOneInUse(t *testing.T) {
	w := newDevWorld(t)
	refused(t, revokeDevice(t, revoke{actor: w.user, session: w.here, device: w.hereDevice}), "the device this session is on", refusedAs("device_not_this_one"))
}

func TestRevokeDevice04_RevokedOnce(t *testing.T) {
	w := newDevWorld(t)
	dev, _ := device(t, w.user)
	accepted(t, revokeDevice(t, revoke{actor: w.user, session: w.here, device: dev}), "the first revocation")
	refused(t, revokeDevice(t, revoke{actor: w.user, session: w.here, device: dev}), "a revoked device revoked again", refusedAs("device_revoked_already"))
}

func TestRevokeDevice05_TheRevocationNamesTheDevice(t *testing.T) {
	w := newDevWorld(t)
	refused(t, revokeDevice(t, revoke{actor: w.user, session: w.here}), "a revocation naming no device", refusedAs("device_revocation_names_device"))
}

func TestRevokeDevice06_ADeviceIsNamedOnlyOnItsRevocation(t *testing.T) {
	w := newDevWorld(t)
	dev, _ := device(t, w.user)
	refused(t, revokeDevice(t, revoke{actor: w.user, session: w.here, device: dev, kind: "member_bank_account"}), "another act naming a device", refusedAs("device_only_on_revocation"))
}

func TestRevokeDevice07_TheDeviceIsRevokedAndItsSessionsEnd(t *testing.T) {
	w := newDevWorld(t)
	dev, onIt := device(t, w.user)
	var second string
	fixture(t, db.QueryRow(bg(), `INSERT INTO auth_sessions (user_id, device_id, token_digest) VALUES ($1, $2, $3) RETURNING id::text`, w.user, dev, auth.TokenDigest(randHex())).Scan(&second), "a second session on it")
	keep, keepSession := device(t, w.user)
	accepted(t, revokeDevice(t, revoke{actor: w.user, session: w.here, device: dev}), "the revocation")
	if !deviceRevoked(t, dev) {
		t.Fatalf("NOT REVOKED — the device named is still trusted")
	}
	idle := bareDevice(t, w.user)
	accepted(t, revokeDevice(t, revoke{actor: w.user, session: w.here, device: idle}), "revoking a device with nobody signed in on it")
	if !deviceRevoked(t, idle) {
		t.Fatalf("NOT REVOKED — a device with no session on it is still trusted after its revocation")
	}
	for _, s := range []string{onIt, second} {
		if ended, by := sessionEndedBy(t, s); !ended || by != w.here {
			t.Fatalf("STILL SIGNED IN — a session on the revoked device: ended %v, by %q; want ended by the revoking session %s", ended, by, w.here)
		}
	}
	if deviceRevoked(t, keep) || deviceRevoked(t, w.hereDevice) {
		t.Fatalf("TOO MUCH — another of their devices was revoked")
	}
	for _, s := range []string{keepSession, w.here} {
		if ended, _ := sessionEndedBy(t, s); ended {
			t.Fatalf("TOO MUCH — a session on another device ended")
		}
	}
}

func TestRevokeDevice_Control_TheyRevokeAnotherOfTheirDevices(t *testing.T) {
	w := newDevWorld(t)
	dev, _ := device(t, w.user)
	accepted(t, revokeDevice(t, revoke{actor: w.user, session: w.here, device: dev}), "a person revoking another of their own devices")
}
