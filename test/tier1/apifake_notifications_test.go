//go:build tier1

// The reference for GET /me/notifications and PUT /me/notifications/seen,
// with its breaks (ARGON_TEST_API_FAKE):
//
//	notif_everyones      every member's notifications, not only the caller's
//	notif_no_money       money in and out left out
//	notif_no_signed      signatures on their withdrawal left out
//	notif_no_failed      a failed withdrawal left out
//	notif_no_opening     the answer to their account request left out
//	notif_no_pin         a PIN change left out
//	notif_no_device      a removed device left out
//	notif_no_reminder    a contribution reminder left out (0064; suite target_api)
//	notif_unread_all     every notification counted unread, read or not
//	notif_seen_back      an older mark moves the read mark back
//	notif_seen_future    a mark in the future taken as given (later news hidden)
package tier1

import (
	"context"
	"strings"
	"time"

	"github.com/argon/backend/internal/api"
	"github.com/jackc/pgx/v5"
)

func (f *fakeAPI) notificationFeed() string {
	mine := `WHERE m.user_id = $1`
	if f.brk == "notif_everyones" {
		mine = `WHERE $1::uuid IS NOT NULL`
	}
	parts := map[string]string{
		"money": `SELECT n.id::text AS id, n.kind, n.at, m.society, n.amount_kobo AS amount, NULL::text AS detail
    FROM money_notices n JOIN mine m ON m.id = n.member_id`,
		"signed": `SELECT sa.id::text, 'withdrawal_signed', sa.signed_at, m.society, r.amount_kobo, sa.post_at_signing::text
    FROM signatory_approvals sa JOIN approval_requests r ON r.id = sa.request_id JOIN mine m ON m.id = r.member_id
   WHERE r.kind = 'withdrawal_out'`,
		"failed": `SELECT o.id::text, 'withdrawal_failed', o.at, m.society, t.amount_kobo, NULL
    FROM vfd_transfer_outcomes o JOIN vfd_transfers t ON t.id = o.transfer_id
    JOIN withdrawal_holds h ON h.id = t.hold_id JOIN mine m ON m.id = h.member_id
   WHERE o.result = 'failed'`,
		"opening": `SELECT a.id::text, CASE WHEN a.state = 'opened' THEN 'account_opened' ELSE 'account_not_opened' END, a.decided_at, m.society, NULL, a.detail
    FROM member_account_openings a JOIN mine m ON m.id = a.member_id
   WHERE a.state <> 'opening'`,
		"pin": `SELECT c.id::text, 'pin_changed', c.at, NULL, NULL, CASE c.kind WHEN 'pin_change' THEN 'by_you' ELSE 'reset_by_your_society' END
    FROM credential_acts c
   WHERE c.kind IN ('pin_change', 'member_reset')
     AND coalesce(c.target_user_id, (SELECT tm.user_id FROM members tm WHERE tm.id = c.target_member_id)) = $1`,
		"device": `SELECT c.id::text, 'device_removed', c.at, NULL, NULL, NULL
    FROM credential_acts c
   WHERE c.kind = 'device_revocation' AND c.actor_user_id = $1`,
		"reminder": `SELECT r.id::text, 'contribution_reminder', r.at, m.society, r.shortfall_kobo, to_char(r.month, 'YYYY-MM')
    FROM contribution_reminders r JOIN mine m ON m.id = r.member_id`,
	}
	var keep []string
	for _, k := range []string{"money", "signed", "failed", "opening", "pin", "device", "reminder"} {
		if f.brk == "notif_no_"+k {
			continue
		}
		keep = append(keep, parts[k])
	}
	// The device and PIN parts name $1 only through credential_acts; when
	// they are cut, $1 is still typed by mine.
	return `WITH mine AS (SELECT m.id, s.registered_name AS society FROM members m JOIN societies s ON s.id = m.society_id ` + mine + `),
feed AS (` + strings.Join(keep, "\n  UNION ALL\n  ") + `)`
}

func (f *fakeAPI) ListOwnNotifications(ctx context.Context, _ api.ListOwnNotificationsRequestObject) (api.ListOwnNotificationsResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	var out api.NotificationList
	unread := `f.at > coalesce(r.seen_up_to, '-infinity')`
	if f.brk == "notif_unread_all" {
		unread = `true`
	}
	err := f.db.QueryRow(ctx, f.notificationFeed()+`
		SELECT r.seen_up_to, (SELECT count(*) FROM feed f WHERE `+unread+`)
		  FROM (SELECT $1::uuid AS user_id) u LEFT JOIN notification_reads r ON r.user_id = u.user_id`, caller).Scan(&out.SeenUpTo, &out.Unread)
	if err != nil {
		return nil, err
	}
	rows, err := f.db.Query(ctx, f.notificationFeed()+` SELECT id, kind, at, society, amount::text, detail FROM feed ORDER BY at DESC, id LIMIT 50`, caller)
	if err != nil {
		return nil, err
	}
	out.Items, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.Notification, error) {
		var n api.Notification
		var kind string
		err := r.Scan(&n.Id, &kind, &n.At, &n.SocietyName, &n.AmountKobo, &n.Detail)
		n.Kind = api.NotificationKind(kind)
		return n, err
	})
	if err != nil {
		return nil, err
	}
	if out.Items == nil {
		out.Items = []api.Notification{}
	}
	return api.ListOwnNotifications200JSONResponse(out), nil
}

func (f *fakeAPI) MarkOwnNotificationsSeen(ctx context.Context, req api.MarkOwnNotificationsSeenRequestObject) (api.MarkOwnNotificationsSeenResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	if req.Body == nil {
		return api.MarkOwnNotificationsSeen400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	upTo := `least($2::timestamptz, now())`
	if f.brk == "notif_seen_future" {
		upTo = `$2::timestamptz`
	}
	set := `greatest(notification_reads.seen_up_to, EXCLUDED.seen_up_to)`
	if f.brk == "notif_seen_back" {
		set = `EXCLUDED.seen_up_to`
	}
	_, err := f.db.Exec(ctx, `INSERT INTO notification_reads (user_id, seen_up_to) VALUES ($1, `+upTo+`)
		ON CONFLICT (user_id) DO UPDATE SET seen_up_to = `+set, caller, req.Body.UpTo.UTC().Truncate(time.Microsecond))
	if err != nil {
		return nil, err
	}
	return api.MarkOwnNotificationsSeen204Response{}, nil
}
