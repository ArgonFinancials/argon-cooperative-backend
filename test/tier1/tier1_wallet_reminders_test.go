//go:build tier1

// The wallet worker's tick reminds, on a society's reminder day (0077), every
// active member short of the month's target, in the app.
package tier1

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/argon/backend/internal/wallet"
)

func TestWalletWorker36_OnItsReminderDayTheSocietyRemindsTheShort(t *testing.T) {
	w := newTargetWorld(t)
	fixture(t, one(`UPDATE societies SET monthly_target_kobo = 500000 WHERE id = $1`, w.c.s.id), "a ₦5,000 target")
	setRule(t, w.c.s.id, "contribution_due_day", 12)
	setRule(t, w.c.s.id, "contribution_reminder_days", 2)
	var first time.Time
	fixture(t, db.QueryRow(bg(), `SELECT date_trunc('month', (now() AT TIME ZONE 'Africa/Lagos'))::date::timestamp`).Scan(&first), "this month")
	tenth := time.Date(first.Year(), first.Month(), 10, 11, 0, 0, 0, time.UTC) // noon WAT, the reminder day
	walletCfg = func(c *wallet.Config) { c.DB = shifted(t, c.DB, time.Until(tenth)) }
	vfd := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(vfd.Close)
	r := tick(t, walletWorkerFor(t, w.c.s.id, vfd.URL))
	if n, short := w.autoReminders(t, w.bMem); r.Reminded == 0 || n != 1 || short != 500000 {
		t.Fatalf("NOT REMINDED — the tick on the 10th (due the 12th, 2 days before) reminded %d; the borrower, who paid nothing, has %d reminders of %d; want one of 500000",
			r.Reminded, n, short)
	}
}
