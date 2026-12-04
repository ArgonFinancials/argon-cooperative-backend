//go:build tier1

// ACCEPTANCE TESTS — 0052, THE ARGON ID (the user, 2026-12-04):
//
//   - a society's prefix is "AG" and the first three letters of its name (a
//     leading "The" skipped); a derived prefix already taken gets the next
//     free number after it; a prefix staff choose is AG and 3 to 6 letters,
//     refused when taken; a prefix never changes;
//   - a person's Argon ID is the prefix, a dash, and the order they were added
//     in that society from 0001, whatever was asked; it never changes; it is
//     unique across Argon.
package tier1

import (
	"errors"
	"fmt"
	"math/rand"
	"regexp"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/argon/backend/internal/auth"
	"strings"
	"testing"
)

// argonName: a society name whose first three letters are fresh, so its
// derived prefix's base is known: AG + those letters.
func argonName() (name, base string) {
	b := make([]byte, 3)
	for i := range b {
		b[i] = byte('A' + rand.Intn(26))
	}
	return "The " + string(b) + "AWA Cooperative Society", "AG" + string(b)
}

// argonSociety: a society inserted with this name (and prefix, if chosen),
// with one branch; its id and prefix.
func argonSociety(t *testing.T, name, prefix string) (id, got string, err error) {
	t.Helper()
	code := fmt.Sprintf("A%d-%d", rand.Int63()%1e9, seq.Add(1))
	err = db.QueryRow(bg(), `INSERT INTO societies (code, registered_name, registration_number, state_directorate, id_prefix)
		VALUES ($1, $2, 'T/1', 'Lagos', $3) RETURNING id::text, coalesce(id_prefix, '')`, code, name, nz(prefix)).Scan(&id, &got)
	if err == nil {
		_, err = db.Exec(bg(), `INSERT INTO branches (society_id, code, name) VALUES ($1, 'HQ', 'HQ')`, id)
	}
	return
}

func argonMember(t *testing.T, society string, asked string) (string, error) {
	t.Helper()
	var id string
	err := db.QueryRow(bg(), `INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on, argon_id)
		VALUES ($1, (SELECT id FROM branches WHERE society_id = $1 LIMIT 1), $2, 'Member', $3, 'pending', 'cash', '2020-01-01', $4)
		RETURNING coalesce(argon_id, '')`,
		society, fmt.Sprintf("M-%d", seq.Add(1)), fmt.Sprintf("+23471%08d", seq.Add(1)), nz(asked)).Scan(&id)
	return id, err
}

func TestArgonId01_APrefixFromTheNameAndTheNextFreeWhenTaken(t *testing.T) {
	name, base := argonName()
	_, first, err := argonSociety(t, name, "")
	accepted(t, err, "a society with no prefix chosen")
	again := regexp.MustCompile("^" + base + "[0-9]*$")
	if !again.MatchString(first) {
		t.Fatalf("WRONG PREFIX — %q for %q; want %s (AG and the first three letters, The skipped), or a number after it", first, name, base)
	}
	_, second, err := argonSociety(t, name, "")
	accepted(t, err, "a second society of the same name")
	if second == first || !again.MatchString(second) {
		t.Fatalf("NOT THE NEXT FREE — the second %q got %q; the first has %q", name, second, first)
	}
}

func TestArgonId02_AChosenPrefixIsItsShapeAndNobodyElses(t *testing.T) {
	_, base := argonName()
	chosen := base + "Q"
	_, got, err := argonSociety(t, "Any Society", " "+strings.ToLower(chosen)+" ")
	accepted(t, err, "a chosen prefix")
	if got != chosen {
		t.Fatalf("NOT AS CHOSEN — got %q; want %q (upper-cased, trimmed)", got, chosen)
	}
	_, _, err = argonSociety(t, "Any Society", chosen)
	toldWhy(t, err, "a chosen prefix another society has", "id_prefix_taken")
	for _, bad := range []string{chosen + "7", "AG12", "TAF", "AGTA", "AGTAFAWAX", "AG-TAF"} {
		_, _, err = argonSociety(t, "Any Society", bad)
		toldWhy(t, err, "a chosen prefix "+bad, "id_prefix_shape")
	}
}

// toldWhy: refused, and staff told why (the refusal's own code), not only
// stopped by an index or a check behind it.
func toldWhy(t *testing.T, err error, what, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("ACCEPTED — should have been refused: %s", what)
	}
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.ConstraintName != code {
		t.Fatalf("UNSAID — %s refused without saying why (%s): %v", what, code, err)
	}
}

func TestArgonId03_NumberedInTheOrderAddedWhateverWasAsked(t *testing.T) {
	name, _ := argonName()
	soc, prefix, err := argonSociety(t, name, "")
	fixture(t, err, "the society")
	other, otherPrefix, err := argonSociety(t, name, "")
	fixture(t, err, "another society")
	for i := 1; i <= 3; i++ {
		asked := ""
		if i == 2 {
			asked = "AGZZZ-0001" // asked for: never given
		}
		got, err := argonMember(t, soc, asked)
		accepted(t, err, "a member")
		if want := fmt.Sprintf("%s-%04d", prefix, i); got != want {
			t.Fatalf("WRONG ID — member %d of %s got %q; want %q", i, prefix, got, want)
		}
	}
	got, err := argonMember(t, other, "")
	accepted(t, err, "the other society's first member")
	if want := otherPrefix + "-0001"; got != want {
		t.Fatalf("NUMBERED ACROSS — the other society's first member got %q; want %q", got, want)
	}
}

func TestArgonId04_NeverChanges(t *testing.T) {
	name, _ := argonName()
	soc, _, err := argonSociety(t, name, "")
	fixture(t, err, "the society")
	id, err := argonMember(t, soc, "")
	fixture(t, err, "a member")
	refused(t, one(`UPDATE members SET argon_id = 'AGXYZ-0009' WHERE argon_id = $1`, id), "an Argon ID changed", refusedAs("argon_id_fixed"))
	refused(t, one(`UPDATE members SET argon_no = 9 WHERE argon_id = $1`, id), "an Argon number changed", refusedAs("argon_id_fixed"))
	refused(t, one(`UPDATE societies SET id_prefix = 'AGNEW' WHERE id = $1`, soc), "a prefix changed", refusedAs("id_prefix_fixed"))
	accepted(t, one(`UPDATE members SET full_name = 'Renamed' WHERE argon_id = $1`, id), "anything else about the member")
}

// The Argon ID signs its holder in, in any case, as their phone does: the
// real auth service, on the roles production gives it.
func TestArgonId05_SignsInWithThePIN(t *testing.T) {
	s := newSociety(t)
	p := newSigner(t, s, "Holder", "", false)
	var argonID string
	fixture(t, db.QueryRow(bg(), `SELECT coalesce(argon_id, '') FROM members WHERE id = $1`, p.member).Scan(&argonID), "the Argon ID")
	// As production (argon_auth) where this run has the roles (GREEN); as the
	// owner on the schemas that break 0052, whose runs have none.
	authp := db
	if authDB != nil {
		authp = authDB
	}
	svc, err := auth.New(auth.Deps{DB: authp, SMS: &fakeSMS{}, Notify: &fakeNotifier{}, CodeKey: []byte("test-code-key-not-a-secret"), Argon: testArgon})
	fixture(t, err, "the auth service")
	for _, cred := range []string{argonID, strings.ToLower(argonID), p.phone} {
		r, err := svc.SignIn(bg(), auth.SignInRequest{Credential: cred, PIN: signPIN, DeviceToken: p.device})
		if err != nil || r.SessionToken == "" {
			t.Fatalf("NOT SIGNED IN — credential %q (the Argon ID %q) with the right PIN: %+v %v", cred, argonID, r, err)
		}
	}
	if r, err := svc.SignIn(bg(), auth.SignInRequest{Credential: argonID, PIN: "9999", DeviceToken: p.device}); err == nil && r.SessionToken != "" {
		t.Fatalf("SIGNED IN — the Argon ID with a wrong PIN")
	}
}

func TestArgonId_Control_SocietiesAndMembersAreAddedAsBefore(t *testing.T) {
	s := newSociety(t)
	accepted(t, one(`INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on)
		VALUES ($1, $2, $3, 'Member', $4, 'pending', 'cash', '2020-01-01')`, s.id, s.branch, fmt.Sprintf("M-%d", seq.Add(1)), fmt.Sprintf("+23472%08d", seq.Add(1))), "a member, as before")
}
