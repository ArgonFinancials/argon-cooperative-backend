package wallet

// MONEY NOTICES (0058; the reviewer, 2026-12-06: "an SMS for money only").
// The database writes a notice with every money event (money into a member's
// savings, a withdrawal VFD paid); this sends each one once, by SMS, and
// records what came of it. Never twice: an unknown answer is recorded as
// unknown and left (a second SMS for one payment is worse than none). A
// notice a day old is recorded too_late, not sent: money news a day late
// misleads more than it tells. No sender: recorded no_sender, so nothing
// piles up to go out late when one is set.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/argon/backend/internal/auth"
	"github.com/jackc/pgx/v5"
)

type moneyNotice struct {
	id, kind, phone, society, last4 string
	amount                          int64
	late                            bool
}

func (w *worker) tellMoney(ctx context.Context, r *Round) error {
	rows, err := w.cfg.DB.Query(ctx, `
		SELECT n.id::text, n.kind, n.amount_kobo, n.at < now() - interval '24 hours', m.phone, s.registered_name,
		       coalesce((SELECT right(t.to_account, 4) FROM vfd_transfer_outcomes o JOIN vfd_transfers t ON t.id = o.transfer_id
		                  WHERE o.id = n.transfer_outcome_id), '')
		  FROM money_notices n
		  JOIN members m ON m.id = n.member_id
		  JOIN societies s ON s.id = m.society_id
		 WHERE NOT EXISTS (SELECT 1 FROM money_notice_sends x WHERE x.notice_id = n.id)
		   AND ($1 = '' OR m.society_id::text = $1)
		 ORDER BY n.at
		 LIMIT 200`, w.cfg.Society)
	if err != nil {
		return fmt.Errorf("wallet: reading the money notices to send: %w", err)
	}
	notices, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (moneyNotice, error) {
		var n moneyNotice
		return n, row.Scan(&n.id, &n.kind, &n.amount, &n.late, &n.phone, &n.society, &n.last4)
	})
	if err != nil {
		return fmt.Errorf("wallet: reading the money notices to send: %w", err)
	}
	for _, n := range notices {
		outcome, msgID, code := w.tellOne(ctx, n)
		if _, err := w.cfg.DB.Exec(ctx, `INSERT INTO money_notice_sends (notice_id, outcome, provider_message_id, provider_code) VALUES ($1, $2, $3, $4)`,
			n.id, outcome, nzs(msgID), nzs(code)); err != nil {
			return fmt.Errorf("wallet: recording what came of money notice %s (%s): %w", n.id, outcome, err)
		}
		if outcome == string(auth.SendAccepted) {
			r.Told++
		} else {
			r.Untold++
			w.log.WarnContext(ctx, "a member was not told of their money by SMS", "notice", n.id, "outcome", outcome)
		}
	}
	return nil
}

// tellOne: the SMS for one notice, and what came of it.
func (w *worker) tellOne(ctx context.Context, n moneyNotice) (outcome, msgID, code string) {
	switch {
	case n.late:
		return "too_late", "", ""
	case w.cfg.SMS == nil:
		return "no_sender", "", ""
	}
	sent, err := w.cfg.SMS.Send(ctx, n.phone, moneyText(n))
	switch {
	case errors.Is(err, auth.ErrSMSUnavailable):
		return "no_sender", "", ""
	case sent.Outcome == "":
		return string(auth.SendUnknown), "", ""
	case sent.Outcome == auth.SendAccepted && sent.MessageID != "":
		return string(auth.SendAccepted), sent.MessageID, ""
	case sent.Outcome == auth.SendAccepted:
		return string(auth.SendUnknown), "", "" // accepted with no id to quote: not known
	case sent.Outcome == auth.SendRefused:
		return string(auth.SendRefused), "", sent.ProviderCode
	}
	return string(sent.Outcome), "", ""
}

// moneyText: the SMS. Plain ASCII ("NGN", not the naira sign): one SMS part,
// not a Unicode one at less than half the length.
func moneyText(n moneyNotice) string {
	if n.kind == "money_out" {
		return fmt.Sprintf("Argon: %s from %s has been paid to your bank account ending %s.", naira(n.amount), n.society, n.last4)
	}
	return fmt.Sprintf("Argon: %s is now in your savings at %s.", naira(n.amount), n.society)
}

// naira: kobo as "NGN 1,234,567.89".
func naira(kobo int64) string {
	whole := strconv.FormatInt(kobo/100, 10)
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return fmt.Sprintf("NGN %s.%02d", b.String(), kobo%100)
}
