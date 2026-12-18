# Run from the repo root:  python3 test/tier1/genwalletfake.py
# Generates test/tier1/walletfake_test.go from internal/wallet/{wallet,inflow,open,notices}.go,
# one named break at a time. Every break must apply exactly once, or it stops.
import re

def body(path):
    t = open(path, encoding='utf-8').read()
    i = t.index('\n)\n', t.index('import (')) + 3  # after the import block
    return t[i:]

w = body('internal/wallet/wallet.go')
f = body('internal/wallet/inflow.go')

# Drop the declarations the fake takes from package wallet.
def cut(t, start, end_marker):
    a = t.index(start)
    b = t.index(end_marker, a) + len(end_marker)
    return t[:a] + t[b:]

w = cut(w, '// Worker pays and asks.', '\n}\n')
w = cut(w, '// Round: what one tick did', '\n}\n')
w = cut(w, 'type Config struct {', '\n}\n')
w = cut(w, 'type worker struct {', '\n}\n')
w = cut(w, '// New returns the worker', '\n}\n')

o_open = body('internal/wallet/open.go')
for old, new in [('openingRow', 'refOpeningRow'), ('splitName(', 'refSplitName('), ('localPhone(', 'refLocalPhone('),
                 ('last4(', 'refLast4('), ('nzs(', 'refNzs('), ('refusalWords(', 'refRefusalWords('), ('sentence(', 'refSentence(')]:
    o_open = o_open.replace(old, new)
o_notices = body('internal/wallet/notices.go')
for old, new in [('moneyNotice', 'refMoneyNotice'), ('moneyText(', 'refMoneyText('), ('naira(', 'refNaira('), ('nzs(', 'refNzs(')]:
    o_notices = o_notices.replace(old, new)
o_up = body('internal/wallet/upgrade.go')
for old, new in [('upgradeRow', 'refUpgradeRow'), ('upgradeWords(', 'refUpgradeWords('), ('nzs(', 'refNzs('),
                 ('refusalWords(', 'refRefusalWords('), ('sentence(', 'refSentence(')]:
    o_up = o_up.replace(old, new)
src = w + '\n' + f + '\n' + o_open + '\n' + o_notices + '\n' + o_up
src = src.replace('(w *worker)', '(w *refWallet)')
src = re.sub(r'\bRound\b', 'wallet.Round', src)
src = re.sub(r'\binflowNote\b', 'refInflowNote', src)
src = re.sub(r'\binflowBody\b', 'refInflowBody', src)
src = re.sub(r'\btail\(', 'refTail(', src)
src = re.sub(r'\bsweepPages\b', 'refSweepPages', src)
src = re.sub(r'\bsameName\(', 'refSameName(', src)
src = re.sub(r'\bnormName\(', 'refNormName(', src)
src = src.replace('func sameName(', 'func refSameName(').replace('func normName(', 'func refNormName(')
src = src.replace('func refTail(', 'func refTail(')

BREAKS = [
 ('pays_officer_holds', "		  JOIN credential_acts a ON a.id = h.act_id AND a.kind IN ('approval_signature', 'wallet_withdrawal')\n",
  "		  JOIN credential_acts a ON a.id = h.act_id AND ((a.kind IN ('approval_signature', 'wallet_withdrawal') AND NOT (a.kind = 'wallet_withdrawal' AND $4)) OR $2)\n"),
 ('project_holds_unsent', "		 WHERE (b.member_id IS NOT NULL OR p.project_id IS NOT NULL)\n",
  "		 WHERE (b.member_id IS NOT NULL OR (p.project_id IS NOT NULL AND NOT $5))\n"),
 ('payees_unchecked', "	return w.checkPayees(ctx, r)\n", "	if w.brk == \"payees_unchecked\" {\n		return nil\n	}\n	return w.checkPayees(ctx, r)\n"),
 ('no_enquiry', '	if look.Outcome != vfd.Accepted {', '	if look.Outcome != vfd.Accepted && w.brk != "no_enquiry" {'),
 ('send_00_waits', '	if sent.Outcome == vfd.Accepted && sent.Code == "00" {', '	if sent.Outcome == vfd.Accepted && sent.Code == "00" && w.brk != "send_00_waits" {'),
 ('refused_released', '''	// §1.6.3: anything else, a refusal included, is a pending check: in 3 of''',
  '''	if sent.Outcome == vfd.Refused && w.brk == "refused_released" {
		return w.outcome(ctx, r, transfer, "failed", ev)
	}
	// §1.6.3: anything else, a refusal included, is a pending check: in 3 of'''),
 ('reply_unkept', '''	if httpStatus > 0 {
		hs = httpStatus
	}''', '''	if httpStatus > 0 {
		hs = httpStatus
	}
	if w.brk == "reply_unkept" {
		hs, reply = nil, ""
	}'''),
 ('schedule_ignored', '''		   AND CASE WHEN pr.at IS NULL THEN now() >= s.at + make_interval(secs => $1)''',
  '''		   AND ($6 OR CASE WHEN pr.at IS NULL THEN now() >= s.at + make_interval(secs => $1)'''),
 ('resend_unknown', '''	for _, o := range opens {
		q, err := w.cfg.VFD.Requery(ctx, o.ref)''', '''	for _, o := range opens {
		if w.brk == "resend_unknown" {
			w.cfg.VFD.Transfer(ctx, vfd.Transfer{Reference: o.ref, From: vfd.Party{AccountNo: "1000000001"}, To: vfd.Party{AccountNo: "1000000002"}, AmountKobo: 1})
		}
		q, err := w.cfg.VFD.Requery(ctx, o.ref)'''),
 ('success_unrecorded', '''		case q.State == vfd.Succeeded:
			err = w.outcome(ctx, r, o.transfer, "paid", ev)''', '''		case q.State == vfd.Succeeded && w.brk == "success_unrecorded":
			r.Waiting++
		case q.State == vfd.Succeeded:
			err = w.outcome(ctx, r, o.transfer, "paid", ev)'''),
 ('notfound_once', '''		case q.State == vfd.NotFound && o.pastWindow && o.one108:''',
  '''		case q.State == vfd.NotFound && o.pastWindow && w.brk == "notfound_once":
			err = w.outcome(ctx, r, o.transfer, "failed", ev)
		case q.State == vfd.NotFound && w.brk == "notfound_fails_now":
			err = w.outcome(ctx, r, o.transfer, "failed", ev)
		case q.State == vfd.NotFound && o.pastWindow && o.one108:'''),
 ('needs_vfd_silent', '''		case q.State == vfd.Pending:
			// VFD said something else''', '''		case q.State == vfd.Pending && w.brk == "needs_vfd_silent":
			r.Waiting++
		case q.State == vfd.Pending:
			// VFD said something else'''),
 ('lost_ignored', '''func (w *refWallet) recordLost(ctx context.Context) error {''', '''func (w *refWallet) recordLost(ctx context.Context) error {
	if w.brk == "lost_ignored" {
		return nil
	}'''),
 ('outflow_as_inflow', '''	if q.TxnType != "INFLOW" {''', '''	if q.TxnType != "INFLOW" && w.brk != "outflow_as_inflow" && w.brk != "unconfirmed_believed" {'''),
 ('body_amount_believed', '''		b.Reference, society, q.ToAcct, q.AmountKobo,''', '''		b.Reference, society, q.ToAcct, map[bool]int64{true: 1000000, false: q.AmountKobo}[w.brk == "body_amount_believed"],'''),
 ('unconfirmed_believed', '''	if q.State != vfd.Succeeded {
		return w.attempt(ctx, n.id, "not_confirmed"''', '''	if q.State != vfd.Succeeded && w.brk != "unconfirmed_believed" {
		return w.attempt(ctx, n.id, "not_confirmed"'''),
 ('dup_attempt_unrecorded', '''	if seen {
		return w.attempt(ctx, n.id, "duplicate", "")
	}''', '''	if seen {
		if w.brk == "dup_attempt_unrecorded" {
			return nil
		}
		return w.attempt(ctx, n.id, "duplicate", "")
	}'''),
 ('unmatched_unsaid', '''	if errors.Is(err, pgx.ErrNoRows) {
		return w.attempt(ctx, n.id, "unmatched",''', '''	if errors.Is(err, pgx.ErrNoRows) {
		if w.brk == "unmatched_unsaid" {
			return w.attempt(ctx, n.id, "confirmed", "")
		}
		return w.attempt(ctx, n.id, "unmatched",'''),
 ('sweep_silent', '''func (w *refWallet) sweep(ctx context.Context, r *wallet.Round) error {''', '''func (w *refWallet) sweep(ctx context.Context, r *wallet.Round) error {
	if w.brk == "sweep_silent" {
		return nil
	}'''),
 ('sweep_page_one', '''		if len(h.Rows) == 0 {
			break
		}''', '''		if len(h.Rows) == 0 {
			break
		}
		if w.brk == "sweep_page_one" && page > 0 {
			break
		}'''),
 ('sweep_could_not_as_matched', '''		if h.Outcome != vfd.Accepted {
			return "could_not_run",''', '''		if h.Outcome != vfd.Accepted && w.brk == "sweep_could_not_as_matched" {
			return "matched", "nothing missing", found, nil
		}
		if h.Outcome != vfd.Accepted {
			return "could_not_run","''' if False else '''		if h.Outcome != vfd.Accepted && w.brk == "sweep_could_not_as_matched" {
			return "matched", "nothing missing", found, nil
		}
		if h.Outcome != vfd.Accepted {
			return "could_not_run",'''),
 ('sweep_believed', '''			found++
		}''', '''			found++
			if w.brk == "sweep_believed" {
				var society string
				w.cfg.DB.QueryRow(ctx, `SELECT society_id::text FROM vfd_accounts WHERE account_number = $1 AND member_id IS NULL`, row.ToAcct).Scan(&society)
				w.cfg.DB.Exec(ctx, `INSERT INTO vfd_inflows (vfd_reference, society_id, account_number, amount_kobo) VALUES ($1, $2, $3, $4)`, row.TxnID, society, row.ToAcct, row.AmountKobo)
			}
		}'''),
 ('bank_unchecked', '''func (w *refWallet) checkBanks(ctx context.Context, r *wallet.Round) error {''', '''func (w *refWallet) checkBanks(ctx context.Context, r *wallet.Round) error {
	if w.brk == "bank_unchecked" {
		return nil
	}'''),
 ('bank_refused_unrecorded', '''		look, err := w.cfg.VFD.NameEnquiry(ctx, u.acct, u.bank)
		if err != nil {
			return err
		}
''', '''		look, err := w.cfg.VFD.NameEnquiry(ctx, u.acct, u.bank)
		if err != nil {
			return err
		}
		if w.brk == "bank_refused_unrecorded" && look.Outcome == vfd.Refused {
			continue
		}
		if w.brk == "bank_silence_as_not_found" && look.Outcome != vfd.Accepted {
			look.Outcome = vfd.Refused
		}
'''),
 ('name_unchecked_at_send', '''	if !refSameName(look.Party.Name, recorded) {''', '''	if !refSameName(look.Party.Name, recorded) && w.brk != "name_unchecked_at_send" && w.brk != "no_enquiry" {'''),
 ('banks_never_taken', """	if fresh {
		return 0, nil
	}""", """	if fresh || w.brk == "banks_never_taken" {
		return 0, nil
	}"""),
 ('banks_taken_every_time', """SELECT EXISTS (SELECT 1 FROM vfd_bank_lists WHERE taken_at > now() - make_interval(secs => $1))`, w.cfg.BanksEvery.Seconds()).Scan(&fresh)""",
  """SELECT EXISTS (SELECT 1 FROM vfd_bank_lists WHERE taken_at > now() - make_interval(secs => $1)) AND NOT $2`, w.cfg.BanksEvery.Seconds(), w.brk == "banks_taken_every_time").Scan(&fresh)"""),
 ('pays_unopened_society', '''		   AND EXISTS (SELECT 1 FROM vfd_accounts va WHERE va.society_id = h.society_id AND va.member_id IS NULL)\n''',
  '''		   AND ($3 OR EXISTS (SELECT 1 FROM vfd_accounts va WHERE va.society_id = h.society_id AND va.member_id IS NULL))\n'''),
 ('deposits_unmatched', '''`SELECT society_id::text FROM vfd_accounts WHERE account_number = $1`, q.ToAcct)''',
  '''`SELECT society_id::text FROM vfd_accounts WHERE account_number = $1 AND (member_id IS NULL OR NOT $2)`, q.ToAcct, w.brk == "deposits_unmatched")'''),
 ('accounts_never_opened',
  '\tif w.cfg.Opener == nil {',
  '\tif w.cfg.Opener == nil || w.brk == "accounts_never_opened" {'),
 ('opens_used_bvn',
  '\tif used {',
  '\tif used && w.brk != "opens_used_bvn" {'),
 ('names_swapped_here',
  '\tsurname, others := refSplitName(o.name)',
  '\tsurname, others := refSplitName(o.name)\n\tif w.brk == "names_swapped_here" {\n\t\tsurname, others = others, surname\n\t}'),
 ('open_unrecorded',
  '\t\t\t_, err := x.Exec(ctx, `INSERT INTO account_opening_outcomes (opening_id, result, vfd_code, vfd_account_id, bvn_hash)',
  '\t\t\tif w.brk == "open_unrecorded" {\n\t\t\t\treturn nil\n\t\t\t}\n\t\t\t_, err := x.Exec(ctx, `INSERT INTO account_opening_outcomes (opening_id, result, vfd_code, vfd_account_id, bvn_hash)'),
 ('refusal_as_failed',
  '\t\treturn w.said(ctx, r, o.id, "refused", ans.Code, refRefusalWords(ans.Code, ans.Message))',
  '\t\tif w.brk == "refusal_as_failed" {\n\t\t\treturn w.said(ctx, r, o.id, "failed", ans.Code, "VFD did not give a clear answer: please try again")\n\t\t}\n\t\treturn w.said(ctx, r, o.id, "refused", ans.Code, refRefusalWords(ans.Code, ans.Message))'),
 ('unclear_as_refused',
  '\t\treturn w.said(ctx, r, o.id, "failed", ans.Code, "VFD did not give a clear answer: please try again")\n\t}',
  '\t\tif w.brk == "unclear_as_refused" {\n\t\t\treturn w.said(ctx, r, o.id, "refused", ans.Code, "VFD refused")\n\t\t}\n\t\treturn w.said(ctx, r, o.id, "failed", ans.Code, "VFD did not give a clear answer: please try again")\n\t}'),
 ('reminders_never_sent',
  '\tif err := w.cfg.DB.QueryRow(ctx, `SELECT contribution_remind_due(nullif($1, \'\')::uuid)`, w.cfg.Society).Scan(&r.Reminded); err != nil {',
  '\tif w.brk == "reminders_never_sent" {\n\t} else if err := w.cfg.DB.QueryRow(ctx, `SELECT contribution_remind_due(nullif($1, \'\')::uuid)`, w.cfg.Society).Scan(&r.Reminded); err != nil {'),
 ('upgrades_never',
  '\tif opener := w.cfg.Opener; opener == nil {',
  '\tif opener := w.cfg.Opener; opener == nil || w.brk == "upgrades_never" {'),
 ('upgrades_used_nin',
  '\tif ninUsed {',
  '\tif ninUsed && w.brk != "upgrades_used_nin" {'),
 ('upgrade_unrecorded',
  '\t\tif _, err := w.cfg.DB.Exec(ctx, `INSERT INTO tier_upgrade_outcomes (upgrade_id, result, tier, vfd_code, nin_hash)',
  '\t\tif w.brk == "upgrade_unrecorded" {\n\t\t\treturn nil\n\t\t}\n\t\tif _, err := w.cfg.DB.Exec(ctx, `INSERT INTO tier_upgrade_outcomes (upgrade_id, result, tier, vfd_code, nin_hash)'),
 ('upgrade_refusal_as_failed',
  '\t\treturn w.upgradeSaid(ctx, r, u.id, "refused", ans.Code, refUpgradeWords(ans.Code, ans.Message))',
  '\t\tif w.brk == "upgrade_refusal_as_failed" {\n\t\t\treturn w.upgradeSaid(ctx, r, u.id, "failed", ans.Code, "VFD did not give a clear answer")\n\t\t}\n\t\treturn w.upgradeSaid(ctx, r, u.id, "refused", ans.Code, refUpgradeWords(ans.Code, ans.Message))'),
 ('notices_never_told', '\t// Last: the notices of whatever this tick paid or credited go out now.\n\treturn r, w.tellMoney(ctx, &r)',
  '\tif w.brk == "notices_never_told" {\n\t\treturn r, nil\n\t}\n\treturn r, w.tellMoney(ctx, &r)'),
 ('notices_told_twice', '\t\t WHERE NOT EXISTS (SELECT 1 FROM money_notice_sends x WHERE x.notice_id = n.id)\n',
  '\t\t WHERE (NOT EXISTS (SELECT 1 FROM money_notice_sends x WHERE x.notice_id = n.id) OR $2)\n'),
 ('notices_unknown_retried', '\t\toutcome, msgID, code := w.tellOne(ctx, n)\n',
  '\t\toutcome, msgID, code := w.tellOne(ctx, n)\n\t\tif w.brk == "notices_unknown_retried" && outcome == string(auth.SendUnknown) {\n\t\t\tcontinue\n\t\t}\n'),
 ('notices_late_sent', '\tcase n.late:\n', '\tcase n.late && w.brk != "notices_late_sent":\n'),
 ('notices_no_sender_sent', '\tcase w.cfg.SMS == nil:\n\t\treturn "no_sender", "", ""', '\tcase w.cfg.SMS == nil:\n\t\tif w.brk == "notices_no_sender_sent" {\n\t\t\treturn "unknown", "", ""\n\t\t}\n\t\treturn "no_sender", "", ""'),
 ('notices_wrong_account', '\t\t       coalesce((SELECT right(t.to_account, 4)', '\t\t       coalesce((SELECT right(CASE WHEN $3 THEN t.from_account ELSE t.to_account END, 4)'),
 ('notices_amount_wrong', '\tsent, err := w.cfg.SMS.Send(ctx, n.phone, refMoneyText(n))',
  '\tif w.brk == "notices_amount_wrong" {\n\t\tn.amount /= 10\n\t}\n\tsent, err := w.cfg.SMS.Send(ctx, n.phone, refMoneyText(n))'),
 ('loans_never_collected', '''	if err := w.cfg.DB.QueryRow(ctx, `SELECT loan_collect_due(nullif($1, '')::uuid)`, w.cfg.Society).Scan(&r.Collected); err != nil {''',
  '''	if w.brk == "loans_never_collected" {
	} else if err := w.cfg.DB.QueryRow(ctx, `SELECT loan_collect_due(nullif($1, '')::uuid)`, w.cfg.Society).Scan(&r.Collected); err != nil {'''),
 ('rematch_skipped', '''	if err := w.cfg.DB.QueryRow(ctx, `SELECT contribution_rematch()`).Scan(&r.Rematched); err != nil {''',
  '''	if w.brk == "rematch_skipped" {
		return r, w.sweep(ctx, &r)
	}
	if err := w.cfg.DB.QueryRow(ctx, `SELECT contribution_rematch()`).Scan(&r.Rematched); err != nil {'''),
]
for name, o, n in BREAKS:
    assert src.count(o) == 1, (name, src.count(o), o[:70])
    src = src.replace(o, n)
# The notices' query carries its two breaks' switches ($2, $3).
o = " LIMIT 200`, w.cfg.Society)"
assert src.count(o) == 1
src = src.replace(o, ' LIMIT 200`, w.cfg.Society, w.brk == "notices_told_twice", w.brk == "notices_wrong_account")')

# Query argument changes the breaks need.
o = '''		 ORDER BY h.held_at`, w.cfg.Society)'''
assert src.count(o) == 1
src = src.replace(o, '''		 ORDER BY h.held_at`, w.cfg.Society, w.brk == "pays_officer_holds", w.brk == "pays_unopened_society", w.brk == "wallet_holds_unsent", w.brk == "project_holds_unsent")''')
o = '''		   AND ($5 = '' OR h.society_id::text = $5)
		 ORDER BY s.at`, w.cfg.FirstAsk.Seconds(), w.cfg.AskEvery.Seconds(), w.cfg.LateAfter.Seconds(), w.cfg.LateAskEvery.Seconds(), w.cfg.Society)'''
assert src.count(o) == 1
src = src.replace(o, '''		   ) AND ($5 = '' OR h.society_id::text = $5)
		 ORDER BY s.at`, w.cfg.FirstAsk.Seconds(), w.cfg.AskEvery.Seconds(), w.cfg.LateAfter.Seconds(), w.cfg.LateAskEvery.Seconds(), w.cfg.Society, w.brk == "schedule_ignored")''')

hdr = '''//go:build tier1

// THE MUTATION VEHICLE FOR THE WALLET WORKER — test code, NOT the worker.
// GENERATED from internal/wallet/wallet.go and inflow.go (the same code, so it
// cannot drift), with one break per run (ARGON_TEST_WALLET_FAKE=<break>):
//
//	pays_officer_holds          pays a hold an officer authorised by hand
//	pays_unopened_society       pays a hold in a society whose VFD account is not recorded (0048)
//	wallet_holds_unsent         never sends a member's hold on their own wallet (0063)
//	no_enquiry                  sends without VFD confirming the member's account
//	send_00_waits               VFD's 00 to the send not taken as the payment
//	refused_released            a refused send released at once (VFD had sent 3 of 32 of those)
//	reply_unkept                VFD's replies not kept
//	schedule_ignored            asked about on every tick, not on §1.6's schedule
//	resend_unknown              a send with no answer sent again (how a payment goes out twice)
//	success_unrecorded          VFD's 00/00 not recorded as paid
//	notfound_once               released on one 108 past the window
//	notfound_fails_now          released on 108 moments after the send
//	needs_vfd_silent            91, 25, 99 held and told to nobody
//	lost_ignored                a send whose answer was lost never asked about
//	outflow_as_inflow           money going out taken as a deposit
//	unconfirmed_believed        a deposit VFD does not confirm, recorded anyway
//	body_amount_believed        a deposit recorded at the notification's amount, not VFD's
//	dup_attempt_unrecorded      a second delivery left with no attempt
//	unmatched_unsaid            money to no society's account marked confirmed
//	sweep_silent                no history read, a missed deposit never found
//	sweep_page_one              only the history's first page read
//	sweep_could_not_as_matched  a history VFD did not give recorded as nothing missing
//	sweep_believed              a deposit in the history credited without VFD's requery
//	rematch_skipped             claims a race missed never matched
//	loans_never_collected       loan instalments due never taken from savings (0060)
//	banks_never_taken           VFD's list of banks never taken
//	banks_taken_every_time      VFD's list taken on every tick, not once a day
//	bank_unchecked              a member's bank details never checked with VFD (0040)
//	bank_refused_unrecorded     VFD's no-such-account not recorded
//	bank_silence_as_not_found   VFD's silence recorded as no such account
//	name_unchecked_at_send      paid to a name that is not the one recorded
//	deposits_unmatched          money into a member's own account taken as no account of ours (0056)
//	accounts_never_opened       members' requests never opened (0055)
//	opens_used_bvn              a BVN that opened an account sent to VFD again
//	names_swapped_here          the register's surname sent as the other names
//	open_unrecorded             an account VFD opened recorded without its outcome
//	refusal_as_failed           VFD's refusal recorded as an unclear answer
//	unclear_as_refused          an unclear answer recorded as VFD's refusal
//	reminders_never_sent        no member short of the month's target reminded on the society's day (0077)
//	upgrades_never              members' tier upgrades never asked of VFD (0080)
//	upgrades_used_nin           a NIN that upgraded one member sent to VFD for another
//	upgrade_unrecorded          an upgrade VFD made never recorded (asked again every tick)
//	upgrade_refusal_as_failed   VFD's refusal of an upgrade recorded as an unclear answer
//	notices_never_told          no member told of their money (0058)
//	notices_told_twice          a notice sent again on every tick
//	notices_unknown_retried     an unclear answer left unrecorded, so sent again
//	notices_late_sent           a day-old notice sent anyway
//	notices_no_sender_sent      with no sender, recorded as if it might have gone
//	notices_wrong_account       a payout told as paid to the account it left
//	notices_amount_wrong        a deposit told at the wrong amount
//	project_holds_unsent        a funded project's payout never sent to its supplier (0067)
//	payees_unchecked            a project's payee never checked with VFD (0067)
package tier1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/argon/backend/internal/auth"
	"github.com/argon/backend/internal/vfd"
	"github.com/argon/backend/internal/wallet"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func newRefWallet(cfg wallet.Config, brk string) (wallet.Worker, error) {
	if cfg.DB == nil || cfg.VFD == nil {
		return nil, errors.New("wallet: the worker needs its database and the VFD client")
	}
	if cfg.FirstAsk <= 0 {
		cfg.FirstAsk = 2 * time.Minute
	}
	if cfg.AskEvery <= 0 {
		cfg.AskEvery = 10 * time.Minute
	}
	if cfg.LateAfter <= 0 {
		cfg.LateAfter = 24 * time.Hour
	}
	if cfg.LateAskEvery <= 0 {
		cfg.LateAskEvery = time.Hour
	}
	if cfg.SweepEvery <= 0 {
		cfg.SweepEvery = 15 * time.Minute
	}
	if cfg.LostAfter <= 0 {
		cfg.LostAfter = 2 * time.Minute
	}
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	return &refWallet{cfg: cfg, log: log, brk: brk}, nil
}

type refWallet struct {
	cfg wallet.Config
	log *slog.Logger
	brk string
}
'''
open('test/tier1/walletfake_test.go', 'w', encoding='utf-8', newline='\n').write(hdr + src)
print('ok')
