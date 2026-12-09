//go:build tier1

// 0065 — A MEMBER NAMES THEIR OWN NEXT OF KIN. Only the member, on their own
// next_of_kin act in the change's transaction; a whole next of kin (name,
// +234 phone, relationship); not once they have left; every change kept,
// never edited.
package tier1

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

const kinPhone = "+2348031234567"

// nameKin: actor names (name, phone, relationship) for member on an act of
// kind; the caller's time is junk the database must replace.
func nameKin(t *testing.T, actor, kind, member, name, phone, rel string, apart bool) error {
	return actThen(t, actor, kind, apart, func(x pgx.Tx, a string) error {
		_, err := x.Exec(bg(), `INSERT INTO next_of_kin_changes (act_id, member_id, full_name, phone, relationship, at)
			VALUES ($1, $2, $3, $4, $5, '2000-01-01')`, a, member, name, phone, rel)
		return err
	})
}

func kinOf(t *testing.T, member string) (name, phone, rel string) {
	t.Helper()
	fixture(t, db.QueryRow(bg(), `SELECT coalesce(next_of_kin_name, ''), coalesce(next_of_kin_phone, ''), coalesce(next_of_kin_relationship, '')
		FROM members WHERE id = $1`, member).Scan(&name, &phone, &rel), "the member's next of kin")
	return
}

func TestKin01_AMemberNamesTheirOwnAndItIsKept(t *testing.T) {
	w := newLoanWorld(t)
	accepted(t, nameKin(t, w.borrower, "next_of_kin", w.bMem, "  Ada Okafor ", kinPhone, " wife ", false), "the member names their wife")
	if n, p, r := kinOf(t, w.bMem); n != "Ada Okafor" || p != kinPhone || r != "wife" {
		t.Fatalf("NOT APPLIED — the member's record names %q, %q, %q; want Ada Okafor, %s, wife", n, p, r, kinPhone)
	}
	accepted(t, nameKin(t, w.borrower, "next_of_kin", w.bMem, "Chidi Okafor", "+2348099999999", "son", false), "the member names their son instead")
	if n, _, r := kinOf(t, w.bMem); n != "Chidi Okafor" || r != "son" {
		t.Fatalf("NOT APPLIED — after the second change the record names %q (%q); want Chidi Okafor (son)", n, r)
	}
	var count int
	var recent bool
	fixture(t, db.QueryRow(bg(), `SELECT count(*), bool_and(at > '2001-01-01') FROM next_of_kin_changes WHERE member_id = $1`, w.bMem).
		Scan(&count, &recent), "the changes")
	if count != 2 || !recent {
		t.Fatalf("NOT KEPT — %d changes recorded (times the database's: %v); want both, timed by the database", count, recent)
	}
}

func TestKin02_NoOneElseNamesThem(t *testing.T) {
	w := newLoanWorld(t)
	refused(t, nameKin(t, w.s1, "next_of_kin", w.bMem, "Treasurer's cousin", kinPhone, "cousin", false),
		"a signatory naming a member's next of kin", refusedAs("next_of_kin_by_member"))
	refused(t, nameKin(t, w.g1, "next_of_kin", w.bMem, "The guarantor", kinPhone, "friend", false),
		"another member naming themselves", refusedAs("next_of_kin_by_member"))
	refused(t, nameKin(t, w.borrower, "next_of_kin", w.bMem, "Ada Okafor", kinPhone, "wife", true),
		"the member's act from an earlier transaction", refusedAs("next_of_kin_same_transaction"))
	refused(t, nameKin(t, w.borrower, "loan_application", w.bMem, "Ada Okafor", kinPhone, "wife", false),
		"the member's act of another kind", refusedAs("next_of_kin_act"))
	if n, _, _ := kinOf(t, w.bMem); n != "" {
		t.Fatalf("NAMED — %q is the next of kin after only refusals", n)
	}
}

func TestKin03_ANextOfKinIsWhole(t *testing.T) {
	w := newLoanWorld(t)
	refused(t, nameKin(t, w.borrower, "next_of_kin", w.bMem, "Ada Okafor", "08031234567", "wife", false),
		"a phone not in +234 form", refusedAs("next_of_kin_whole"))
	refused(t, nameKin(t, w.borrower, "next_of_kin", w.bMem, "Ada Okafor", kinPhone, "  ", false),
		"no relationship", refusedAs("next_of_kin_whole"))
	refused(t, nameKin(t, w.borrower, "next_of_kin", w.bMem, " ", kinPhone, "wife", false),
		"no name", refusedAs("next_of_kin_whole"))
}

func TestKin04_NotOnceTheyHaveLeft(t *testing.T) {
	w := newLoanWorld(t)
	fixture(t, one(`UPDATE members SET status = 'exited' WHERE id = $1`, w.bMem), "the member has left")
	refused(t, nameKin(t, w.borrower, "next_of_kin", w.bMem, "Ada Okafor", kinPhone, "wife", false),
		"a member who has left", refusedAs("next_of_kin_member_here"))
}

func TestKin05_ChangesAreNeverEdited(t *testing.T) {
	w := newLoanWorld(t)
	accepted(t, nameKin(t, w.borrower, "next_of_kin", w.bMem, "Ada Okafor", kinPhone, "wife", false), "the member names their wife")
	refused(t, one(`UPDATE next_of_kin_changes SET full_name = 'Someone else' WHERE member_id = $1`, w.bMem),
		"a change rewritten", refusedAs("next_of_kin_records_immutable"))
	refused(t, one(`DELETE FROM next_of_kin_changes WHERE member_id = $1`, w.bMem),
		"a change removed", refusedAs("next_of_kin_records_immutable"))
}

func TestKin_Control_AMemberNamesTheirNextOfKin(t *testing.T) {
	w := newLoanWorld(t)
	accepted(t, nameKin(t, w.borrower, "next_of_kin", w.bMem, "Ada Okafor", kinPhone, "wife", false), "the member names their wife")
}
