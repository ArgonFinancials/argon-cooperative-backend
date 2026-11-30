//go:build tier1

// ACCEPTANCE TESTS — 0047, WHO NEEDS TWO, AND THE RAISER NEVER APPROVES
// (2026-11-30, the reviewer's decisions on 0045; LEDGER_CONTRACT §12):
//
//   - two signatories are for SIGNING POWER, not for a post: an officer who
//     does not sign is reset, and has their number changed, by the secretary
//     alone, like any member; the two-signatory path is for a signatory;
//   - the secretary is the one exception: nobody does their own, so the
//     secretary's PIN goes the two-signatory way, signing or not;
//   - whoever raises a request never approves it (§10): two OTHER signatories.
//
// The world is 0045's (newResetWorld): a non-signing secretary, three
// signatories (chairman, treasurer, branch officer), a non-signing loan
// officer and an ordinary member.
package tier1

import "testing"

func TestSigningPower01_ANonSigningOfficersPINIsTheSecretarysAlone(t *testing.T) {
	w := newResetWorld(t)
	_, err := rpAct(t, rpA{kind: "member_reset", actor: w.sec, member: w.loanMem, reason: rpWhy})
	accepted(t, err, "the secretary resetting a loan officer's PIN (they sign nothing: their PIN is worth a member's)")
	if pin, s, d := w.alive(t, w.loanOfficer); pin || s != 0 || d != 0 {
		t.Fatalf("STILL ALIVE — after the reset the loan officer keeps PIN=%v, %d sessions, %d devices", pin, s, d)
	}
}

func TestSigningPower02_ANonSigningOfficersNumberIsTheSecretarysAlone(t *testing.T) {
	w := newResetWorld(t)
	fresh := unregistered()
	_, err := rpAct(t, rpA{kind: "phone_change", actor: w.sec, member: w.loanMem, newPhone: fresh, reason: rpWhy, present: rpYes})
	accepted(t, err, "the secretary changing a loan officer's number, the officer present")
	if got := phoneOf(t, w.loanMem); got != fresh {
		t.Fatalf("NOT APPLIED — the loan officer's number is %s; want %s", got, fresh)
	}
}

func TestSigningPower03_TheTwoSignatoryPathIsForSigningPower(t *testing.T) {
	w := newResetWorld(t)
	_, err := rpAct(t, rpA{kind: "signatory_reset_request", actor: w.chair, member: w.loanMem, reason: rpWhy})
	refused(t, err, "a two-signatory request about a loan officer (one PIN, one path: theirs is the secretary's)", refusedAs("signatory_reset_needs_two"))
}

// Nobody resets their own, so a secretary who signs nothing would otherwise
// have no path at all.
func TestSigningPower04_TheSecretaryIsResetByTwoSignatories(t *testing.T) {
	w := newResetWorld(t)
	w.signedIn(t, w.sec)
	req, err := rpAct(t, rpA{kind: "signatory_reset_request", actor: w.loanOfficer, member: w.secMem, reason: rpWhy})
	accepted(t, err, "a request about the (non-signing) secretary, raised by another officer")
	for _, by := range []string{w.chair, w.treas} {
		_, err = rpAct(t, rpA{kind: "signatory_approval", actor: by, request: req, reason: "I know them; they asked me in person today"})
		accepted(t, err, "an approval of the secretary's reset")
	}
	if pin, s, d := w.alive(t, w.sec); pin || s != 0 || d != 0 {
		t.Fatalf("STILL ALIVE — two signatories approved; the secretary keeps PIN=%v, %d sessions, %d devices", pin, s, d)
	}
}

func TestSigningPower05_TheRaiserNeverApproves(t *testing.T) {
	w := newResetWorld(t)
	req, err := rpAct(t, rpA{kind: "signatory_reset_request", actor: w.chair, member: w.treasMem, reason: rpWhy})
	fixture(t, err, "the chairman's request about the treasurer")
	_, err = rpAct(t, rpA{kind: "signatory_approval", actor: w.chair, request: req, reason: "I raised it and I approve it too"})
	refused(t, err, "the chairman approving the request they raised (§10)", refusedAs("approval_not_by_raiser"))
}

func TestSigningPower06_ASignatoryStillNeedsTwo(t *testing.T) {
	w := newResetWorld(t)
	_, err := rpAct(t, rpA{kind: "member_reset", actor: w.sec, member: w.treasMem, reason: rpWhy})
	refused(t, err, "the secretary alone resetting the treasurer (a signatory's PIN authorises money)", refusedAs("signatory_reset_needs_two"))
}

// The control: a request raised by one officer, approved by two OTHER
// signatories, resets a signatory.
func TestSigningPower_Control_ThreePeopleResetASignatory(t *testing.T) {
	w := newResetWorld(t)
	_, err := w.officerPath(t, "signatory_reset_request", "", w.chair, w.third)
	accepted(t, err, "the secretary's request about the treasurer, approved by the chairman and the branch officer")
	if pin, s, d := w.alive(t, w.treas); pin || s != 0 || d != 0 {
		t.Fatalf("STILL ALIVE — the treasurer keeps PIN=%v, %d sessions, %d devices", pin, s, d)
	}
}
