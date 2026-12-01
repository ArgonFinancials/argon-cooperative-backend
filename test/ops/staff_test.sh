#!/usr/bin/env bash
# Tests for deploy/44-staff.sh (0049, stage 5): Argon's staff accounts are the
# operator's, never the app's; Argon keeps at least two super admins.
#
#   bash test/ops/staff_test.sh [--keep]
#   STAFF_SCRIPT=/path/to/copy   runs the script from another copy (sabotage runs)
# Runs against a scratch argon_verify_staff_<ts>_<pid>, never a real database.
source "$(dirname "$0")/../../deploy/lib.sh"
set +e

SCRIPT="${STAFF_SCRIPT:-$DEPLOY_DIR/44-staff.sh}"
keep=0; [[ ${1:-} == --keep ]] && keep=1
W=$(mktemp -d)
db="argon_verify_staff_$(date -u +%Y%m%dt%H%M%S)_$$"
create_scratch_db "$db" >/dev/null || die "cannot create $db"
cleanup() { rm -rf "$W"; ((keep)) || drop_scratch_db "$db" >/dev/null 2>&1 || true; }
trap cleanup EXIT
run_migrate "$db" up >/dev/null 2>&1 || die "migrations did not apply to $db"
apply_grants "$db" || die "grants did not apply to $db"
sql() { pg_as argon_migrator "$db" -At -q -c "$1" </dev/null; }

T=""; RED=(); PASSED=0
red()  { echo "  RED  $T — $*"; RED+=("${T%% *}"); }
pass() { echo "  pass $T"; PASSED=$((PASSED+1)); }
OP=(--operator "Adaeze Okafor (Argon operations)" --reason "joining Argon's support team this week" --db "$db")
run() { bash "$SCRIPT" "$@" >"$W/out" 2>&1; }
n_staff() { sql "SELECT count(*) FROM staff_accounts"; }

T="S01 without --confirm it creates nothing (exit 3)"
before=$(n_staff); run create --name "Bola Ade" --email bola@example.com "${OP[@]}"; rc=$?
[[ $rc == 3 && $(n_staff) == "$before" ]] && pass || red "exit $rc, accounts $before -> $(n_staff)"

T="S02 --confirm creates the account as asked, the email lower-cased, the operator, login and reason recorded"
run create --name "Bola Ade" --email " Bola@Example.COM " --super-admin "${OP[@]}" --confirm; rc=$?
row=$(sql "SELECT super_admin, created_by, created_login LIKE '%@%[login, verified by id -un]%', created_reason FROM staff_accounts WHERE email = 'bola@example.com'")
[[ $rc == 0 && $row == "t|Adaeze Okafor (Argon operations)|t|joining Argon's support team this week" ]] && pass || red "exit $rc, row '$row': $(tail -3 "$W/out")"

T="S03 with one super admin, it says loudly that Argon needs two"
grep -q "needs at least two" "$W/out" && pass || red "after the first super admin, nothing said: $(cat "$W/out")"

T="S04 --db is required, never defaulted"
run create --name "C" --email c@example.com --operator x --reason "a reason long enough"; rc=$?
[[ $rc != 0 && $rc != 3 ]] && grep -q -- "--db is required" "$W/out" && pass || red "exit $rc: $(tail -2 "$W/out")"

T="S05 --login is refused: the script records the login itself"
run create --name "C" --email c@example.com --login fake@host "${OP[@]}" --confirm; rc=$?
[[ $rc != 0 ]] && grep -q -- "--login is refused" "$W/out" && pass || red "exit $rc: $(tail -2 "$W/out")"

T="S06 ending one of the last two super admins is refused, saying what to do, and nothing changes"
run create --name "Chidi Obi" --email chidi@example.com --super-admin "${OP[@]}" --confirm
run end --email chidi@example.com "${OP[@]}" --confirm; rc=$?
ended=$(sql "SELECT count(*) FROM staff_accounts WHERE email = 'chidi@example.com' AND ended_at IS NOT NULL")
[[ $rc != 0 && $ended == 0 ]] && grep -q "Create another super admin first" "$W/out" && pass || red "exit $rc, ended $ended: $(tail -3 "$W/out")"

T="S07 with three super admins, one is ended (the email as typed, any case), and the record is kept"
run create --name "Dayo Bello" --email dayo@example.com --super-admin "${OP[@]}" --confirm
run end --email " Chidi@Example.COM " "${OP[@]}" --confirm; rc=$?
row=$(sql "SELECT ended_at IS NOT NULL, ended_by FROM staff_accounts WHERE email = 'chidi@example.com'")
[[ $rc == 0 && $row == "t|Adaeze Okafor (Argon operations)" ]] && pass || red "exit $rc, row '$row': $(tail -3 "$W/out")"

T="S09 ending without --confirm ends nothing (exit 3)"
run end --email dayo@example.com "${OP[@]}"; rc=$?
ended=$(sql "SELECT count(*) FROM staff_accounts WHERE email = 'dayo@example.com' AND ended_at IS NOT NULL")
[[ $rc == 3 && $ended == 0 ]] && pass || red "exit $rc, ended $ended"

T="S08 list shows the accounts and how many super admins there are"
run list --db "$db"; rc=$?
[[ $rc == 0 ]] && grep -q "bola@example.com" "$W/out" && grep -q "2 current super admins" "$W/out" && pass || red "exit $rc: $(cat "$W/out")"

echo
if ((${#RED[@]})); then echo "RED: ${RED[*]}"; exit 1; fi
declared=$(grep -cE '^T="S[0-9]+ ' "${BASH_SOURCE[0]}")
if ((PASSED != declared)); then echo "INCOMPLETE: $PASSED of $declared declared tests passed, and none was red"; exit 1; fi
echo "all $declared green"
