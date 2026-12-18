package wallet

// MEMBERS' OWN ACCOUNTS TO TIER 2 (0080). Each request the member made, the
// NIN sealed for this worker alone: opened here, sent to VFD with the
// member's account number (POST /client/update, through the relay), and the
// answer recorded. The database empties the sealed copy at the outcome,
// whatever it was.
//
// What it never does:
//   - LOG OR KEEP THE NIN. It lives in this function's memory only; what is
//     kept is its keyed hash with an upgraded outcome (one NIN, one member).
//   - UPGRADE TWO MEMBERS ON ONE NIN: a hash already upgraded is refused
//     before VFD is asked.
//   - ASSUME A TIER. Upgraded only on VFD's 00 naming tier 2 or 3; anything
//     it cannot read is "failed", and the member asks again.

import (
	"context"
	"fmt"

	"github.com/argon/backend/internal/vfd"
)

type upgradeRow struct {
	id, account string
	sealed      []byte
}

// upgradeTiers: every waiting request with a sealed copy, oldest first.
func (w *worker) upgradeTiers(ctx context.Context, r *Round) error {
	if opener := w.cfg.Opener; opener == nil {
		return nil // no key: nothing upgraded here
	}
	rows, err := w.cfg.DB.Query(ctx, `
		SELECT u.id::text, v.account_number, u.sealed
		  FROM tier_upgrades u JOIN vfd_accounts v ON v.id = u.vfd_account_id
		 WHERE u.sealed IS NOT NULL
		   AND NOT EXISTS (SELECT 1 FROM tier_upgrade_outcomes x WHERE x.upgrade_id = u.id)
		   AND ($1 = '' OR u.society_id::text = $1)
		 ORDER BY u.requested_at`, w.cfg.Society)
	if err != nil {
		return err
	}
	var todo []upgradeRow
	for rows.Next() {
		var u upgradeRow
		if err := rows.Scan(&u.id, &u.account, &u.sealed); err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, u := range todo {
		if err := w.upgradeOne(ctx, r, u); err != nil {
			return err
		}
	}
	return nil
}

func (w *worker) upgradeOne(ctx context.Context, r *Round, u upgradeRow) error {
	nin, err := w.cfg.Opener.OpenNIN(u.sealed)
	if err != nil {
		w.log.ErrorContext(ctx, "a member's sealed NIN cannot be opened with this worker's key: recorded failed; they ask again", "upgrade", u.id)
		return w.upgradeSaid(ctx, r, u.id, "failed", "", "your NIN could not be read here: please enter it again")
	}
	hash := w.cfg.Opener.HashNIN(nin)
	var ninUsed bool
	if err := w.cfg.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tier_upgrade_outcomes WHERE result = 'upgraded' AND nin_hash = $1)`, hash).Scan(&ninUsed); err != nil {
		return err
	}
	if ninUsed {
		return w.upgradeSaid(ctx, r, u.id, "refused", "nin_used", "this NIN has already upgraded another member's account on Argon")
	}
	ans, err := w.cfg.VFD.Upgrade(ctx, u.account, nin)
	if err != nil {
		return err
	}
	switch ans.Outcome {
	case vfd.Accepted:
		if _, err := w.cfg.DB.Exec(ctx, `INSERT INTO tier_upgrade_outcomes (upgrade_id, result, tier, vfd_code, nin_hash) VALUES ($1, 'upgraded', $2, $3, $4)`,
			u.id, ans.Tier, nzs(ans.Code), hash); err != nil {
			return fmt.Errorf("wallet: recording the upgrade VFD made (upgrade %s): %w", u.id, err)
		}
		r.Upgraded++
		w.log.InfoContext(ctx, "a member's account upgraded", "upgrade", u.id, "tier", ans.Tier)
		return nil
	case vfd.Refused:
		return w.upgradeSaid(ctx, r, u.id, "refused", ans.Code, upgradeWords(ans.Code, ans.Message))
	default:
		return w.upgradeSaid(ctx, r, u.id, "failed", ans.Code, "VFD did not give a clear answer: please try again")
	}
}

func (w *worker) upgradeSaid(ctx context.Context, r *Round, upgrade, result, code, detail string) error {
	if _, err := w.cfg.DB.Exec(ctx, `INSERT INTO tier_upgrade_outcomes (upgrade_id, result, vfd_code, detail) VALUES ($1, $2, $3, $4)`,
		upgrade, result, nzs(code), sentence(detail)); err != nil {
		return fmt.Errorf("wallet: recording an upgrade's outcome (%s): %w", upgrade, err)
	}
	r.UpgradeRefused++
	w.log.InfoContext(ctx, "a member's account was not upgraded", "upgrade", upgrade, "result", result, "code", code)
	return nil
}

// upgradeWords: VFD's refusals met, in the member's words.
func upgradeWords(code, message string) string {
	if code == "199" {
		return "VFD could not upgrade your account: check the eleven digits of your NIN, and that it is in the same name as your BVN"
	}
	return refusalWords(code, message)
}
