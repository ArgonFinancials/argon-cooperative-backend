package wallet

// OPENING MEMBERS' OWN ACCOUNTS (0055). Each request the member made, sealed
// for this worker alone: the BVN and date of birth opened here, sent to VFD
// (POST /client/tier/individual, through the relay), and the answer recorded
// with the account, in one transaction. The database empties the sealed copy
// at the outcome, whatever it was.
//
// What it never does:
//   - LOG OR KEEP THE BVN. It lives in this function's memory only; what is
//     kept is its keyed hash with an opened account (one BVN, one account).
//   - OPEN TWICE ON ONE BVN: a hash already opened is refused before VFD is
//     asked.
//   - GUESS. An answer it cannot read is "failed": the member asks again
//     (typing the BVN again); if VFD did open an account that time, the next
//     answer is VFD's 929 (already a client), recorded as such for a person.

import (
	"context"
	"fmt"
	"strings"

	"github.com/argon/backend/internal/vfd"
	"github.com/jackc/pgx/v5"
)

type openingRow struct {
	id, member, society, name, phone string
	sealed                           []byte
}

// openAccounts: every waiting request with a sealed copy, oldest first.
func (w *worker) openAccounts(ctx context.Context, r *Round) error {
	if w.cfg.Opener == nil {
		return nil // no key: nothing can be opened here (said once, at start)
	}
	rows, err := w.cfg.DB.Query(ctx, `
		SELECT o.id::text, o.member_id::text, o.society_id::text, m.full_name, m.phone, o.sealed
		  FROM account_openings o JOIN members m ON m.id = o.member_id
		 WHERE o.sealed IS NOT NULL
		   AND NOT EXISTS (SELECT 1 FROM account_opening_outcomes x WHERE x.opening_id = o.id)
		   AND ($1 = '' OR o.society_id::text = $1)
		 ORDER BY o.requested_at`, w.cfg.Society)
	if err != nil {
		return err
	}
	var todo []openingRow
	for rows.Next() {
		var o openingRow
		if err := rows.Scan(&o.id, &o.member, &o.society, &o.name, &o.phone, &o.sealed); err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, o := range todo {
		if err := w.openOne(ctx, r, o); err != nil {
			return err
		}
	}
	return nil
}

func (w *worker) openOne(ctx context.Context, r *Round, o openingRow) error {
	d, err := w.cfg.Opener.Open(o.sealed)
	if err != nil {
		// Sealed to another key (a key changed) or damaged: nobody can open it.
		w.log.ErrorContext(ctx, "a member's sealed BVN cannot be opened with this worker's key: recorded failed; they ask again", "opening", o.id)
		return w.said(ctx, r, o.id, "failed", "", "your details could not be read here: please enter them again")
	}
	hash := w.cfg.Opener.Hash(d.BVN)
	var used bool
	if err := w.cfg.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM account_opening_outcomes WHERE result = 'opened' AND bvn_hash = $1)`, hash).Scan(&used); err != nil {
		return err
	}
	if used {
		return w.said(ctx, r, o.id, "refused", "bvn_used", "this BVN has already opened an account on Argon")
	}
	surname, others := splitName(o.name)
	ans, err := w.cfg.VFD.OpenAccount(ctx, vfd.Person{Surname: surname, OtherNames: others, BVN: d.BVN, DOB: d.DOB, Phone: localPhone(o.phone)})
	if err != nil {
		return err
	}
	switch ans.Outcome {
	case vfd.Accepted:
		client := ans.ClientID
		if strings.TrimSpace(client) == "" {
			client = "account:" + ans.AccountNo // VFD gave no client id: the account names it
		}
		err := pgx.BeginFunc(ctx, w.cfg.DB, func(x pgx.Tx) error {
			var acct string
			if err := x.QueryRow(ctx, `INSERT INTO vfd_accounts (society_id, member_id, account_number, vfd_client_id, how)
				VALUES ($1, $2, $3, $4, 'opened_here') RETURNING id::text`, o.society, o.member, ans.AccountNo, client).Scan(&acct); err != nil {
				return err
			}
			_, err := x.Exec(ctx, `INSERT INTO account_opening_outcomes (opening_id, result, vfd_code, vfd_account_id, bvn_hash) VALUES ($1, 'opened', $2, $3, $4)`,
				o.id, ans.Code, acct, hash)
			return err
		})
		if err != nil {
			return fmt.Errorf("wallet: recording the account VFD opened (opening %s): %w", o.id, err)
		}
		r.Opened++
		w.log.InfoContext(ctx, "a member's account opened", "opening", o.id, "account_last4", last4(ans.AccountNo))
		return nil
	case vfd.Exists:
		return w.said(ctx, r, o.id, "refused", ans.Code, "VFD already has an account for this BVN: an officer will look into it with you")
	case vfd.Refused:
		return w.said(ctx, r, o.id, "refused", ans.Code, refusalWords(ans.Code, ans.Message))
	default: // not reached, or an answer that could not be read
		return w.said(ctx, r, o.id, "failed", ans.Code, "VFD did not give a clear answer: please try again")
	}
}

// said: an outcome without an account.
func (w *worker) said(ctx context.Context, r *Round, opening, result, code, detail string) error {
	if _, err := w.cfg.DB.Exec(ctx, `INSERT INTO account_opening_outcomes (opening_id, result, vfd_code, detail) VALUES ($1, $2, $3, $4)`,
		opening, result, nzs(code), sentence(detail)); err != nil {
		return fmt.Errorf("wallet: recording an opening's outcome (%s): %w", opening, err)
	}
	r.OpenRefused++
	w.log.InfoContext(ctx, "a member's account was not opened", "opening", opening, "result", result, "code", code)
	return nil
}

// refusalWords: VFD's refusals met (docs/VFD_INTEGRATION.md), in the member's words.
func refusalWords(code, message string) string {
	switch code {
	case "102":
		return "VFD found no such BVN: check the eleven digits and try again"
	case "103":
		return "the date of birth does not match your BVN: use the one your bank has"
	case "199":
		return "VFD said a detail is missing: check your name and phone with your society, then try again"
	}
	if m := strings.TrimSpace(message); m != "" && len(m) <= 200 && !strings.ContainsAny(m, "0123456789") {
		return "VFD refused: " + m
	}
	return "VFD refused to open the account (code " + code + ")"
}

// splitName: the register's name as VFD's lastname and firstname: the last
// word as the surname, the rest as the other names (a one-word name is both).
func splitName(full string) (surname, others string) {
	f := strings.Fields(full)
	switch len(f) {
	case 0:
		return "", ""
	case 1:
		return f[0], f[0]
	}
	return f[len(f)-1], strings.Join(f[:len(f)-1], " ")
}

// localPhone: +234XXXXXXXXXX as 0XXXXXXXXXX, VFD's form; anything else as is.
func localPhone(p string) string {
	if strings.HasPrefix(p, "+234") && len(p) == 14 {
		return "0" + p[4:]
	}
	return p
}

// sentence: the member reads it as given: a capital first letter, a full stop.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

func last4(s string) string {
	if len(s) < 4 {
		return ""
	}
	return s[len(s)-4:]
}

func nzs(s string) any {
	if s == "" {
		return nil
	}
	return s
}
