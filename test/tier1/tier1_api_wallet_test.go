//go:build tier1

// ACCEPTANCE TESTS — A MEMBER'S WALLET OVER HTTP (0062, 0063, 2026-12-07).
// Their own wallet, read by them and no one else: the loan paid into it, not
// their savings; what is on its way out and what may still be moved. Moved to
// their own bank on their own PIN; refusals by name.
package tier1

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
)

type walletView struct {
	BalanceKobo   string `json:"balanceKobo"`
	OnItsWayKobo  string `json:"onItsWayKobo"`
	AvailableKobo string `json:"availableKobo"`
	Payouts       []struct {
		Id          string `json:"id"`
		AmountKobo  string `json:"amountKobo"`
		ChargesKobo string `json:"chargesKobo"`
		State       string `json:"state"`
	} `json:"payouts"`
}

type walletAPI struct {
	*vworld
	api *mapi
}

func newWalletAPI(t *testing.T, bank bool) *walletAPI {
	t.Helper()
	return &walletAPI{vworld: newWalletOutWorld(t, bank), api: &mapi{srv: apiServer(t)}}
}

func (w *walletAPI) read(t *testing.T, user, member string) (resp, walletView) {
	t.Helper()
	r := w.api.onTok(t, http.MethodGet, signIn(t, user), "/members/"+member+"/wallet", nil)
	var v walletView
	json.Unmarshal(r.body, &v)
	return r, v
}

func (w *walletAPI) move(t *testing.T, user, member string, kobo int64) (resp, walletView) {
	t.Helper()
	r := w.api.onTok(t, http.MethodPost, signIn(t, user), "/members/"+member+"/wallet/withdrawals",
		map[string]any{"amountKobo": strconv.FormatInt(kobo, 10), "pinProofId": stepUp(t, user, "wallet_withdrawal")})
	var v walletView
	json.Unmarshal(r.body, &v)
	return r, v
}


func TestApiWallet01_TheMemberReadsTheirOwnWallet(t *testing.T) {
	w := newWalletAPI(t, true)
	r, v := w.read(t, w.borrower, w.bMem)
	if r.status != http.StatusOK || v.BalanceKobo != ks(loanPrincipal) || v.AvailableKobo != ks(loanPrincipal) || v.OnItsWayKobo != "0" || len(v.Payouts) != 0 {
		t.Fatalf("WRONG WALLET — %d %s; want the loan paid in, ₦24,000, all of it free, nothing on its way", r.status, r.body)
	}
	if r, _ := w.read(t, w.g1, w.bMem); r.status != http.StatusNotFound {
		t.Fatalf("SHOWN — the borrower's wallet to a guarantor: %d; want 404", r.status)
	}
}

func TestApiWallet02_TheMemberMovesItToTheirBank(t *testing.T) {
	w := newWalletAPI(t, true)
	ch := walletCharges(t, w.vworld, payKobo)
	r, v := w.move(t, w.borrower, w.bMem, payKobo)
	if r.status != http.StatusCreated || len(v.Payouts) != 1 || v.Payouts[0].State != "on_its_way" || v.Payouts[0].AmountKobo != ks(payKobo) || v.Payouts[0].ChargesKobo != ks(ch) {
		t.Fatalf("NOT ASKED — ₦6,000 to their bank: %d %s; want 201, one payout on its way with its charges", r.status, r.body)
	}
	if v.OnItsWayKobo != ks(payKobo+ch) || v.AvailableKobo != ks(loanPrincipal-payKobo-ch) || v.BalanceKobo != ks(loanPrincipal) {
		t.Fatalf("WRONG FIGURES — %s; want ₦24,000 held, %d on its way, %d free", r.body, payKobo+ch, loanPrincipal-payKobo-ch)
	}
	if _, g := w.read(t, w.g1, w.g1Mem); len(g.Payouts) != 0 {
		t.Fatalf("LISTED — the borrower's payout in a guarantor's own wallet: %+v", g.Payouts)
	}
}

func TestApiWallet03_RefusalsByName(t *testing.T) {
	w := newWalletAPI(t, true)
	if r, _ := w.move(t, w.g1, w.bMem, payKobo); r.status != http.StatusNotFound {
		t.Fatalf("FOUND — a guarantor moving the borrower's wallet: %d %s; want 404", r.status, r.body)
	}
	if r, _ := w.move(t, w.borrower, w.bMem, loanPrincipal); r.status != http.StatusUnprocessableEntity || codeOf(r) != "wallet_out_within_balance" {
		t.Fatalf("NOT NAMED — the whole wallet with its charges on top: %d %s; want 422 wallet_out_within_balance", r.status, r.body)
	}
	nb := newWalletAPI(t, false)
	if r, _ := nb.move(t, nb.borrower, nb.bMem, payKobo); r.status != http.StatusUnprocessableEntity || codeOf(r) != "needs_bank_account" {
		t.Fatalf("NOT NAMED — a payout with no bank details: %d %s; want 422 needs_bank_account", r.status, r.body)
	}
}

// A guarantor withdraws after the request is sent: the last signature, which
// would pay the loan into the wallet, is refused by name, and nothing is paid.
func TestApiWallet04_AWithdrawnGuaranteeStopsTheLastSignatureByName(t *testing.T) {
	w := newPaidWorld(t, true)
	srv := &mapi{srv: apiServer(t)}
	loan, err := w.agreeFlat(even())
	fixture(t, err, "the loan at 10%")
	g1 := w.guaranteed(t, loan, w.g1, w.g1Mem)
	w.guaranteed(t, loan, w.g2, w.g2Mem)
	req, err := w.requestFor(loan, "loan_disbursement", w.bMem, flatPrincipal, `now() + interval '7 days'`)
	fixture(t, err, "the disbursement request")
	sign := func(user string) resp {
		return srv.onTok(t, http.MethodPost, signIn(t, user), "/approvals/"+req+"/signatures",
			map[string]string{"pinProofId": stepUp(t, user, "approval_signature")})
	}
	if r := sign(w.s1); r.status != http.StatusCreated {
		t.Fatalf("REFUSED — the first signature: %d %s", r.status, r.body)
	}
	fixture(t, w.withdrawAs(t, w.g1, g1), "the guarantor withdraws")
	if r := sign(w.s2); r.status != http.StatusUnprocessableEntity || codeOf(r) != "loan_guarantors_met" {
		t.Fatalf("NOT NAMED — the last signature with a guarantee withdrawn: %d %s; want 422 loan_guarantors_met", r.status, r.body)
	}
	if got := walletOf(t, w.bMem); got != 0 {
		t.Fatalf("PAID — %d kobo in the wallet on a refused signature", got)
	}
}
