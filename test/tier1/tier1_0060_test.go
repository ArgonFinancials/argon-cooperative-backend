//go:build tier1

// ACCEPTANCE TESTS — A LOAN REPAYS ITSELF FROM SAVINGS ON ITS DUE DATES (0060).
// The user, 2026-12-07: "Auto from savings on due dates": on each due date the
// instalment is taken from the borrower's savings when what they may withdraw
// covers it; otherwise it shows as missed. Oldest first, once, never ahead of
// its date, never more than is due, in the loan's ratio (0059).
//
// The world is 0059's: ₦20,000 at 10% over 10 months from 5 November 2026,
// ₦2,200 an instalment; the borrower has ₦10,000 of savings.
package tier1

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const flatDue = flatEach + flatInterest // ₦2,200

// collectOn runs the wallet worker's collection with the database clock at
// noon in Lagos on `day`, for this world's society only.
func (w *flatWorld) collectOn(t *testing.T, day string) int {
	t.Helper()
	at, err := time.Parse("2006-01-02 15:04 -0700", day+" 12:00 +0100")
	fixture(t, err, "the day")
	var n int
	fixture(t, shifted(t, db, time.Until(at)).QueryRow(bg(), `SELECT loan_collect_due($1)`, w.c.s.id).Scan(&n), "the collection on "+day)
	return n
}

func (w *flatWorld) floor(t *testing.T, kobo int64) {
	t.Helper()
	fixture(t, one(`UPDATE societies SET account_floor_kobo = $2 WHERE id = $1`, w.c.s.id, kobo), "the account floor")
}

func (w *flatWorld) savingsOf(t *testing.T) int64 {
	t.Helper()
	var v int64
	fixture(t, db.QueryRow(bg(), `SELECT savings_kobo FROM member_position($1)`, w.bMem).Scan(&v), "the borrower's savings")
	return v
}

type collected struct {
	n                     int
	amount                int64
	principal, interest   int64
	actorless, savingsOut bool
}

func collectionsOf(t *testing.T, loan string) []collected {
	t.Helper()
	rows, err := db.Query(bg(), `SELECT c.n, c.amount_kobo,
		       -coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'member_loan'), 0),
		       -coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'loan_interest_income'), 0),
		       e.actor_user_id IS NULL,
		       coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'member_savings'), 0) = c.amount_kobo
		  FROM loan_collections c JOIN ledger_entries e ON e.loan_collection_id = c.id
		  JOIN ledger_lines l ON l.entry_id = e.id JOIN accounts a ON a.id = l.account_id
		 WHERE c.loan_id = $1 GROUP BY c.id, c.n, c.amount_kobo, e.actor_user_id ORDER BY c.n, c.at`, loan)
	fixture(t, err, "the collections")
	defer rows.Close()
	var out []collected
	for rows.Next() {
		var c collected
		fixture(t, rows.Scan(&c.n, &c.amount, &c.principal, &c.interest, &c.actorless, &c.savingsOut), "a collection")
		out = append(out, c)
	}
	return out
}

func TestCollect01_ADueInstalmentIsTakenFromSavings(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	w.floor(t, 0)
	before := w.savingsOf(t)
	if n := w.collectOn(t, "2026-11-05"); n != 1 {
		t.Fatalf("NOT TAKEN — %d collections on the first due date; want 1", n)
	}
	got := collectionsOf(t, loan)
	if len(got) != 1 || got[0] != (collected{1, flatDue, flatEach, flatInterest, true, true}) {
		t.Fatalf("WRONG COLLECTION — %+v; want instalment 1: ₦2,200 from savings, ₦2,000 off the loan, ₦200 interest, by the system", got)
	}
	if after := w.savingsOf(t); before-after != flatDue {
		t.Fatalf("WRONG SAVINGS — %d kobo taken from savings; want %d", before-after, flatDue)
	}
}

func TestCollect02_NothingIsTakenBeforeItIsDue(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	w.floor(t, 0)
	if n := w.collectOn(t, "2026-11-04"); n != 0 || len(collectionsOf(t, loan)) != 0 {
		t.Fatalf("TAKEN EARLY — %d collections the day before the first due date", n)
	}
}

// What the borrower may withdraw, not their savings: the floor counts.
func TestCollect03_OnlyWhatTheyMayWithdraw(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	w.floor(t, w.savingsOf(t)-flatDue+1)
	if n := w.collectOn(t, "2026-11-05"); n != 0 || len(collectionsOf(t, loan)) != 0 {
		t.Fatalf("TAKEN PAST THE FLOOR — %d collections with a kobo less than the instalment above the floor", n)
	}
	w.floor(t, w.savingsOf(t)-flatDue)
	if n := w.collectOn(t, "2026-11-05"); n != 1 {
		t.Fatalf("NOT TAKEN — %d collections with exactly the instalment above the floor; want 1", n)
	}
}

// Oldest first, whole instalments, once: on 5 December two are due and only
// ₦3,000 may be withdrawn: the first is taken, the second is missed, not
// taken in part.
func TestCollect04_OldestFirstWholeAndOnce(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	w.floor(t, w.savingsOf(t)-300000)
	if n := w.collectOn(t, "2026-12-05"); n != 1 {
		t.Fatalf("WRONG — %d collections with two instalments due and ₦3,000 free; want the first, 1", n)
	}
	if got := collectionsOf(t, loan); len(got) != 1 || got[0].n != 1 || got[0].amount != flatDue {
		t.Fatalf("WRONG COLLECTION — %+v; want instalment 1 whole, the second missed", got)
	}
	w.floor(t, 0)
	if n := w.collectOn(t, "2026-12-05"); n != 1 {
		t.Fatalf("NOT TAKEN — %d collections once the second is covered; want 1", n)
	}
	if n := w.collectOn(t, "2026-12-05"); n != 0 || len(collectionsOf(t, loan)) != 2 {
		t.Fatalf("TAKEN TWICE — a second run on the same day took %d more", n)
	}
}

// What the borrower repaid themselves is not taken again.
func TestCollect05_WhatWasRepaidIsNotTakenAgain(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	w.floor(t, 0)
	fixture(t, w.repayFlat(loan, flatEach/2, flatInterest/2), "half the first instalment repaid by hand")
	if n := w.collectOn(t, "2026-11-05"); n != 1 {
		t.Fatalf("NOT TAKEN — %d collections; want the rest of instalment 1", n)
	}
	if got := collectionsOf(t, loan); len(got) != 1 || got[0].amount != flatDue/2 || got[0].principal != flatEach/2 {
		t.Fatalf("WRONG COLLECTION — %+v; want ₦1,100, the half not yet repaid", got)
	}
}

// systemTakes: a collection of instalment 1, recorded and posted by hand as
// loan_collect_due posts it: from savings, naming its collection, no person.
func (w *flatWorld) systemTakes(t *testing.T, loan string) (collection string, err error) {
	t.Helper()
	fixture(t, db.QueryRow(bg(), `INSERT INTO loan_collections (loan_id, n, amount_kobo) VALUES ($1, 1, $2) RETURNING id`, loan, flatDue).Scan(&collection), "a collection")
	return collection, w.postFor(collection, loan)
}

func (w *flatWorld) postFor(collection, loan string) error {
	return tx(func(x pgx.Tx) error {
		var e string
		if err := x.QueryRow(bg(), `INSERT INTO ledger_entries (society_id, kind, value_date, actor_post_label, loan_id, loan_collection_id)
			VALUES ($1, 'loan_repayment', '2026-11-05', 'Argon system, on the loan''s due date', $2, $3) RETURNING id`, w.c.s.id, loan, collection).Scan(&e); err != nil {
			return err
		}
		return w.c.s.insertLines(x, e, line{acct: w.c.savings, kobo: flatDue, member: w.bMem},
			line{acct: w.c.loan, kobo: -flatEach, member: w.bMem}, line{acct: w.interest, kobo: -flatInterest})
	})
}

// An entry names who posted it, or what did: a collection names its
// collection, and one collection is posted once.
func TestCollect06_ACollectionIsPostedOnceAndNamesItself(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	c, err := w.systemTakes(t, loan)
	fixture(t, err, "the collection posted")
	refused(t, w.postFor(c, loan), "a second entry for one collection", uniqueOrCheck("loan_collection_posted_once"))
	refused(t, one(`INSERT INTO ledger_entries (society_id, kind, value_date, actor_post_label, loan_id)
		VALUES ($1, 'loan_repayment', '2026-11-05', 'Nobody', $2)`, w.c.s.id, loan),
		"a repayment naming neither a person nor a collection", refusedAs("entry_names_actor_or_vfd"))
}

// The control: a collection's entry is the system's to post.
func TestCollect_Control_ACollectionIsPostedByTheSystem(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	_, err := w.systemTakes(t, loan)
	accepted(t, err, "instalment 1 taken from savings by the system, naming its collection")
}
