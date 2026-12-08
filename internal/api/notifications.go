package api

// THE CALLER'S NOTIFICATIONS (0058; the reviewer, 2026-12-06: a list behind
// the bell, an unread dot). Built from what happened, never written for the
// list, and only the caller's own: their members' money, withdrawals and
// account requests, their own PIN changes and devices.

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// notificationFeed: every notification of the caller ($1), as rows of
// (id, kind, at, society, amount, detail).
const notificationFeed = `
WITH mine AS (SELECT m.id, s.registered_name AS society FROM members m JOIN societies s ON s.id = m.society_id WHERE m.user_id = $1),
feed AS (
  SELECT n.id::text AS id, n.kind, n.at, m.society, n.amount_kobo AS amount, NULL::text AS detail
    FROM money_notices n JOIN mine m ON m.id = n.member_id
  UNION ALL
  SELECT sa.id::text, 'withdrawal_signed', sa.signed_at, m.society, r.amount_kobo, sa.post_at_signing::text
    FROM signatory_approvals sa JOIN approval_requests r ON r.id = sa.request_id JOIN mine m ON m.id = r.member_id
   WHERE r.kind = 'withdrawal_out'
  UNION ALL
  SELECT o.id::text, 'withdrawal_failed', o.at, m.society, t.amount_kobo, NULL
    FROM vfd_transfer_outcomes o JOIN vfd_transfers t ON t.id = o.transfer_id
    JOIN withdrawal_holds h ON h.id = t.hold_id JOIN mine m ON m.id = h.member_id
   WHERE o.result = 'failed'
  UNION ALL
  SELECT a.id::text, CASE WHEN a.state = 'opened' THEN 'account_opened' ELSE 'account_not_opened' END, a.decided_at, m.society, NULL, a.detail
    FROM member_account_openings a JOIN mine m ON m.id = a.member_id
   WHERE a.state <> 'opening'
  UNION ALL
  SELECT c.id::text, 'pin_changed', c.at, NULL, NULL, CASE c.kind WHEN 'pin_change' THEN 'by_you' ELSE 'reset_by_your_society' END
    FROM credential_acts c
   WHERE c.kind IN ('pin_change', 'member_reset')
     AND coalesce(c.target_user_id, (SELECT tm.user_id FROM members tm WHERE tm.id = c.target_member_id)) = $1
  UNION ALL
  SELECT c.id::text, 'device_removed', c.at, NULL, NULL, NULL
    FROM credential_acts c
   WHERE c.kind = 'device_revocation' AND c.actor_user_id = $1
  UNION ALL
  SELECT r.id::text, 'contribution_reminder', r.at, m.society, r.shortfall_kobo, to_char(r.month, 'YYYY-MM')
    FROM contribution_reminders r JOIN mine m ON m.id = r.member_id
)`

func (s *server) ListOwnNotifications(ctx context.Context, _ ListOwnNotificationsRequestObject) (ListOwnNotificationsResponseObject, error) {
	caller := callerOf(ctx)
	var out NotificationList
	err := s.db.QueryRow(ctx, notificationFeed+`
		SELECT r.seen_up_to, (SELECT count(*) FROM feed f WHERE f.at > coalesce(r.seen_up_to, '-infinity'))
		  FROM (SELECT $1::uuid AS user_id) u LEFT JOIN notification_reads r ON r.user_id = u.user_id`, caller).Scan(&out.SeenUpTo, &out.Unread)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, notificationFeed+` SELECT id, kind, at, society, amount::text, detail FROM feed ORDER BY at DESC, id LIMIT 50`, caller)
	if err != nil {
		return nil, err
	}
	out.Items, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Notification, error) {
		var n Notification
		var kind string
		err := r.Scan(&n.Id, &kind, &n.At, &n.SocietyName, &n.AmountKobo, &n.Detail)
		n.Kind = NotificationKind(kind)
		return n, err
	})
	if err != nil {
		return nil, err
	}
	if out.Items == nil {
		out.Items = []Notification{}
	}
	return ListOwnNotifications200JSONResponse(out), nil
}

func (s *server) MarkOwnNotificationsSeen(ctx context.Context, req MarkOwnNotificationsSeenRequestObject) (MarkOwnNotificationsSeenResponseObject, error) {
	if req.Body == nil {
		return MarkOwnNotificationsSeen400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	// Never past now, never back.
	_, err := s.db.Exec(ctx, `INSERT INTO notification_reads (user_id, seen_up_to) VALUES ($1, least($2::timestamptz, now()))
		ON CONFLICT (user_id) DO UPDATE SET seen_up_to = greatest(notification_reads.seen_up_to, EXCLUDED.seen_up_to)`,
		callerOf(ctx), req.Body.UpTo.UTC().Truncate(time.Microsecond))
	if err != nil {
		return nil, err
	}
	return MarkOwnNotificationsSeen204Response{}, nil
}
