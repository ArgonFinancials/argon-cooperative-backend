//go:build tier1

// 0074 — A SOCIETY ON ITS OWN BANK PAYS NONE OF ARGON'S TRANSFER CHARGES.
// charge_quote, the one place every charge is obQuote, quotes a society on its
// own bank zero on every component: with no series set (where it once
// refused its withdrawals), and with one. A society on the wallet is obQuote
// its series as before.
package tier1

import "testing"

type obQuote struct{ fee, vat, levy, margin int64 }

func quoteOf(society, kind string, kobo int64) (obQuote, error) {
	var q obQuote
	err := db.QueryRow(bg(), `SELECT partner_fee_kobo, vat_kobo, statutory_levy_kobo, argon_margin_kobo FROM charge_quote($1, $2, $3, current_date)`,
		society, kind, kobo).Scan(&q.fee, &q.vat, &q.levy, &q.margin)
	return q, err
}

// fiftyNairaFee: a withdrawal series of a ₦50 partner fee, the rest zero.
func fiftyNairaFee(t *testing.T, society string) {
	t.Helper()
	for _, comp := range []string{"partner_fee", vatComponent(), "statutory_levy", "argon_margin"} {
		b := band{}
		if comp == "partner_fee" {
			b = band{flat: projFee}
		}
		_, err := chargeSeries(society, "withdrawal_out", comp, "2021-01-01", "TEST DATA ONLY: a ₦50 fee", b)
		fixture(t, err, "the "+comp+" series")
	}
}

func TestOwnBankCharges01_NoSeriesNoRefusalNothingCharged(t *testing.T) {
	c := newChart(t)
	fixture(t, ownBank(c.s.id), "the society on its own bank")
	q, err := quoteOf(c.s.id, "withdrawal_out", 2000000)
	accepted(t, err, "a ₦20,000 withdrawal obQuote for a society on its own bank with no charge series")
	if q != (obQuote{}) {
		t.Fatalf("CHARGED — %+v on a withdrawal from its own bank; want nothing", q)
	}
}

func TestOwnBankCharges02_ASeriesSetIsNotCharged(t *testing.T) {
	c := newChart(t)
	fiftyNairaFee(t, c.s.id)
	fixture(t, ownBank(c.s.id), "the society on its own bank")
	q, err := quoteOf(c.s.id, "withdrawal_out", 2000000)
	fixture(t, err, "the quote")
	if q != (obQuote{}) {
		t.Fatalf("CHARGED — %+v on a withdrawal from its own bank, a ₦50 series set; want nothing", q)
	}
}

func TestOwnBankCharges_Control_AWalletSocietyIsQuotedItsSeries(t *testing.T) {
	c := newChart(t)
	fiftyNairaFee(t, c.s.id)
	q, err := quoteOf(c.s.id, "withdrawal_out", 2000000)
	accepted(t, err, "the quote on the wallet")
	if q.fee != projFee {
		t.Fatalf("NOT CHARGED — %+v on the wallet with a ₦50 fee series; want the ₦50", q)
	}
}
