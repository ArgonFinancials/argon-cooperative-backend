//go:build tier1

// 0076 — A SOCIETY ON ITS OWN BANK UPLOADS ITS BANK STATEMENT AND MATCHES IT
// TO ITS BOOKS. The treasurer or secretary uploads it, on its own bank only:
// a period that has come, 1 to 3,000 lines each on a day within it, a sum in
// or out, its words as the bank gave them. A line is matched to the entry of
// this society that moves its bank by exactly that sum, in that direction;
// once each, a match undone staying on the record. The read suggests the
// entry (its bank reference first, then the nearest day, within three days,
// not already matched) or a member's undecided report of that sum.
package tier1

import (
	"encoding/json"
	"strings"
	"testing"
)

type stLine struct {
	day  int
	kobo int64
	ref  string
	desc string
}

type statement struct {
	user, post, file, from, to string
	lines                      []stLine
	raw                        []map[string]any
}

func (w *ownLoanWorld) statement(t *testing.T, s statement) (string, error) {
	t.Helper()
	if s.user == "" {
		s.user, s.post = w.s1, "treasurer"
	}
	if s.file == "" {
		s.file = "firstbank-dec.csv"
	}
	if s.from == "" {
		s.from = lagosDay(-30)
	}
	if s.to == "" {
		s.to = lagosDay(0)
	}
	raw := s.raw
	if raw == nil {
		for _, l := range s.lines {
			m := map[string]any{"valueDate": lagosDay(l.day), "amountKobo": l.kobo, "description": "TRF FROM MEMBER"}
			if l.desc != "" {
				m["description"] = l.desc
			}
			if l.ref != "" {
				m["reference"] = l.ref
			}
			raw = append(raw, m)
		}
	}
	js, err := json.Marshal(raw)
	fixture(t, err, "the lines as JSON")
	var id string
	err = db.QueryRow(bg(), `SELECT bank_statement_file($1, $2, $3, $4, $5::date, $6::date, $7::jsonb)`,
		s.user, w.c.s.id, s.post, s.file, s.from, s.to, string(js)).Scan(&id)
	return id, err
}

type bsRow struct {
	id                       string
	no                       int
	kobo                     int64
	ref                      *string
	matched, entry, reportID *string
}

func linesOf(t *testing.T, statement string) []bsRow {
	t.Helper()
	rows, err := db.Query(bg(), `SELECT line_id, line_no, amount_kobo, reference, matched_entry, suggested_entry, suggested_report
		FROM bank_statement_lines_of($1)`, statement)
	fixture(t, err, "the statement's lines")
	defer rows.Close()
	var out []bsRow
	for rows.Next() {
		var r bsRow
		fixture(t, rows.Scan(&r.id, &r.no, &r.kobo, &r.ref, &r.matched, &r.entry, &r.reportID), "a line")
		out = append(out, r)
	}
	return out
}

// inBooks: a member's report confirmed by the treasurer, paid `day` days from
// today: an entry moving the society's bank by kobo in.
func (w *ownLoanWorld) inBooks(t *testing.T, kobo int64, day int, ref string) string {
	t.Helper()
	id, err := w.report(t, report{kobo: kobo, day: lagosDay(day), ref: ref})
	fixture(t, err, "the member's report")
	fixture(t, w.decide(t, id, decide{}), "the treasurer confirming it")
	var e string
	fixture(t, db.QueryRow(bg(), `SELECT entry_id FROM payment_report_decisions WHERE report_id = $1`, id).Scan(&e), "the entry")
	return e
}

func (w *ownLoanWorld) match(user, post, line, entry string) error {
	_, err := db.Exec(bg(), `SELECT bank_statement_match($1, $2, $3, $4)`, user, post, line, entry)
	return err
}

func bsShow(p *string) string {
	if p == nil {
		return "none"
	}
	return *p
}

func (w *ownLoanWorld) unmatch(user, post, line string) error {
	_, err := db.Exec(bg(), `SELECT bank_statement_unmatch($1, $2, $3)`, user, post, line)
	return err
}

func TestBankStmt01_TheTreasurerUploadsItAsTheBankGaveIt(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	lines := []stLine{{day: -3, kobo: 500000, ref: "FBN/TRF/1001"}, {day: -2, kobo: -20000}}
	_, err := w.statement(t, statement{user: w.s2, post: "chairman", lines: lines})
	refused(t, err, "the chairman, who keeps no books, uploading the statement", refusedAs("bank_statement_by_recorder"))
	_, err = w.statement(t, statement{user: w.s2, post: "treasurer", lines: lines})
	refused(t, err, "the chairman uploading it in a post they do not hold", refusedAs("bank_statement_by_recorder"))
	id, err := w.statement(t, statement{lines: lines})
	accepted(t, err, "the treasurer uploading two lines")
	got := linesOf(t, id)
	if len(got) != 2 || got[0].kobo != 500000 || bsShow(got[0].ref) != "FBN/TRF/1001" || got[1].kobo != -20000 || got[1].ref != nil {
		t.Fatalf("NOT AS THE BANK GAVE IT — %+v; want ₦5,000 in under FBN/TRF/1001, then ₦200 out with no reference", got)
	}
}

func TestBankStmt02_OnlyOnItsOwnBank(t *testing.T) {
	w := newOwnLoanWorld(t, false)
	_, err := w.statement(t, statement{lines: []stLine{{day: -1, kobo: 500000}}})
	refused(t, err, "a statement uploaded by a society on the wallet", refusedAs("bank_statement_own_bank"))
}

func TestBankStmt03_APeriodThatHasComeEachLineWithinIt(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	ok := []stLine{{day: -1, kobo: 500000}}
	many := make([]stLine, 3001)
	for i := range many {
		many[i] = stLine{day: -1, kobo: 100}
	}
	for _, c := range []struct {
		s    statement
		code string
		what string
	}{
		{statement{to: lagosDay(2), lines: ok}, "bank_statement_period", "a period ending on a day still to come"},
		{statement{from: lagosDay(-1), to: lagosDay(-5), lines: ok}, "bank_statement_period", "a period ending before it begins"},
		{statement{from: lagosDay(-10), to: lagosDay(-5), lines: ok}, "bank_statement_line", "a line on a day after the period"},
		{statement{lines: []stLine{{day: -40, kobo: 100}}}, "bank_statement_line", "a line on a day before the period"},
		{statement{lines: []stLine{{day: -1, kobo: 100, desc: strings.Repeat("x", 301)}}}, "bank_statement_line", "a description of 301 characters"},
		{statement{lines: []stLine{{day: -1, kobo: 100, ref: strings.Repeat("R", 101)}}}, "bank_statement_line", "a reference of 101 characters"},
		{statement{raw: []map[string]any{{"valueDate": "the first", "amountKobo": 100}}}, "bank_statement_line", "a day that is no day"},
		{statement{file: " ", lines: ok}, "bank_statement_file_name", "no file named"},
		{statement{raw: []map[string]any{}}, "bank_statement_lines", "no lines"},
		{statement{lines: many}, "bank_statement_lines", "3,001 lines"},
	} {
		_, err := w.statement(t, c.s)
		refused(t, err, c.what, refusedAs(c.code))
	}
	_, err := w.statement(t, statement{lines: []stLine{{day: -30, kobo: 100}, {day: 0, kobo: -100}}})
	accepted(t, err, "lines on the period's first and last days")
}

func TestBankStmt04_ALineIsMatchedToTheEntryMovingThatMoney(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	e := w.inBooks(t, 500000, -2, "FBN/TRF/1001")
	id, err := w.statement(t, statement{lines: []stLine{{day: -2, kobo: 500000, ref: "FBN/TRF/1001"}, {day: -2, kobo: 400000}, {day: -2, kobo: -500000}}})
	fixture(t, err, "the statement")
	l := linesOf(t, id)
	other := newOwnLoanWorld(t, true)
	elsewhere := other.inBooks(t, 500000, -2, "FBN/TRF/1001")

	refused(t, w.match(w.s1, "treasurer", l[1].id, e), "₦4,000 matched to an entry of ₦5,000", refusedAs("bank_match_same_money"))
	refused(t, w.match(w.s1, "treasurer", l[2].id, e), "₦5,000 out matched to ₦5,000 in", refusedAs("bank_match_same_money"))
	refused(t, w.match(w.s1, "treasurer", l[0].id, elsewhere), "a line matched to another society's entry", refusedAs("bank_match_same_money"))
	refused(t, w.match(w.s2, "chairman", l[0].id, e), "the chairman matching a line", refusedAs("bank_statement_by_recorder"))
	accepted(t, w.match(w.s1, "treasurer", l[0].id, e), "the treasurer matching the line to the entry")
	if got := linesOf(t, id)[0]; bsShow(got.matched) != e || got.entry != nil {
		t.Fatalf("NOT SHOWN MATCHED — line 1 reads matched %s, suggesting %s; want matched to %s, suggesting nothing", bsShow(got.matched), bsShow(got.entry), e)
	}
}

func TestBankStmt05_OnceEachAndAnUndoneMatchStaysOnTheRecord(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	e1 := w.inBooks(t, 500000, -2, "FBN/TRF/1001")
	e2 := w.inBooks(t, 500000, -2, "FBN/TRF/1002")
	id, err := w.statement(t, statement{lines: []stLine{{day: -2, kobo: 500000}, {day: -2, kobo: 500000}}})
	fixture(t, err, "the statement")
	l := linesOf(t, id)
	fixture(t, w.match(w.s1, "treasurer", l[0].id, e1), "line 1 matched to the first entry")
	refused(t, w.match(w.s1, "treasurer", l[0].id, e2), "line 1 matched again, to the second entry", refusedAs("bank_match_line_once"))
	refused(t, w.match(w.s1, "treasurer", l[1].id, e1), "line 2 matched to the entry line 1 holds", refusedAs("bank_match_entry_once"))
	refused(t, w.unmatch(w.s1, "treasurer", l[1].id), "undoing a match line 2 does not have", refusedAs("bank_match_none"))
	accepted(t, w.unmatch(w.s1, "treasurer", l[0].id), "the treasurer undoing line 1's match")
	accepted(t, w.match(w.s1, "treasurer", l[1].id, e1), "line 2 matched to the first entry, now free")
	var kept int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM bank_statement_matches WHERE line_id = $1 AND undone_by = $2`, l[0].id, w.s1).Scan(&kept), "the undone match")
	if kept != 1 {
		t.Fatalf("NOT ON THE RECORD — %d undone matches of line 1 by the treasurer; want the one, kept", kept)
	}
}

func TestBankStmt06_TheReadSuggestsWhatExplainsALine(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	near := w.inBooks(t, 500000, -2, "CASH-77")
	named := w.inBooks(t, 500000, -4, "FBN/TRF/1001")
	far := w.inBooks(t, 700000, -10, "FBN/TRF/2002")
	pending, err := w.report(t, report{kobo: 300000, day: lagosDay(-1), ref: "FBN/TRF/3003"})
	fixture(t, err, "a member's report still undecided")
	id, err := w.statement(t, statement{lines: []stLine{{day: -2, kobo: 500000, ref: "FBN/TRF/1001"}, {day: -2, kobo: 500000},
		{day: -2, kobo: 700000, ref: "FBN/TRF/2002"}, {day: -1, kobo: 300000}}})
	fixture(t, err, "the statement")
	l := linesOf(t, id)
	if bsShow(l[0].entry) != named {
		t.Fatalf("NOT BY ITS REFERENCE — line 1 (FBN/TRF/1001, 2 days ago) suggests %s; want the entry under that reference (%s), not the nearer one (%s)", bsShow(l[0].entry), named, near)
	}
	if l[2].entry != nil {
		t.Fatalf("TOO FAR — line 3 suggests %s, an entry 8 days from it; want none beyond three days (%s is 8 days off)", bsShow(l[2].entry), far)
	}
	if bsShow(l[3].reportID) != pending || l[3].entry != nil {
		t.Fatalf("NOT SUGGESTED — line 4 (₦3,000, nothing in the books) suggests report %s, entry %s; want the member's report %s", bsShow(l[3].reportID), bsShow(l[3].entry), pending)
	}
	fixture(t, w.match(w.s1, "treasurer", l[0].id, named), "line 1 matched")
	fixture(t, w.match(w.s1, "treasurer", l[1].id, near), "line 2 matched")
	other, err := w.statement(t, statement{lines: []stLine{{day: -2, kobo: 500000}}})
	fixture(t, err, "a second statement over the same days")
	if got := linesOf(t, other)[0]; got.entry != nil {
		t.Fatalf("SUGGESTED TWICE — a line of the second statement suggests %s, already matched; want none", bsShow(got.entry))
	}
	fixture(t, w.decide(t, pending, decide{}), "the treasurer confirming the report")
	if got := linesOf(t, id)[3]; got.reportID != nil || got.entry == nil {
		t.Fatalf("STILL THE REPORT — line 4 suggests report %s, entry %s after the report was confirmed; want its entry, not the report", bsShow(got.reportID), bsShow(got.entry))
	}
}

func TestBankStmt07_TheStatementIsNeverChanged(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	id, err := w.statement(t, statement{lines: []stLine{{day: -1, kobo: 500000}}})
	fixture(t, err, "the statement")
	refused(t, one(`UPDATE bank_statement_lines SET amount_kobo = 900000 WHERE statement_id = $1`, id), "a line's sum changed", refusedAs("bank_statement_immutable"))
	refused(t, one(`DELETE FROM bank_statements WHERE id = $1`, id), "the statement deleted", refusedAs("bank_statement_immutable"))
}

func TestBankStmt_Control_AStatementIsUploadedAndMatched(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	e := w.inBooks(t, 500000, -1, "FBN/TRF/1001")
	id, err := w.statement(t, statement{lines: []stLine{{day: -1, kobo: 500000}}})
	accepted(t, err, "the statement")
	accepted(t, w.match(w.s1, "treasurer", linesOf(t, id)[0].id, e), "its line matched")
}
