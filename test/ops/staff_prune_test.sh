#!/usr/bin/env bash
# Tests for deploy/69-prune-staff-reads.sh (0049): reads past three years are
# pruned, younger ones kept; a prune that cannot run is an alert, never silence.
#
#   bash test/ops/staff_prune_test.sh [--keep]
#   STAFF_PRUNE_SCRIPT=/path/to/copy   runs the script from another copy (sabotage runs)
source "$(dirname "$0")/../../deploy/lib.sh"
set +e

SCRIPT="${STAFF_PRUNE_SCRIPT:-$DEPLOY_DIR/69-prune-staff-reads.sh}"
keep=0; [[ ${1:-} == --keep ]] && keep=1
W=$(mktemp -d)
db="argon_verify_prune_$(date -u +%Y%m%dt%H%M%S)_$$"
create_scratch_db "$db" >/dev/null || die "cannot create $db"
cleanup() { rm -rf "$W"; ((keep)) || drop_scratch_db "$db" >/dev/null 2>&1 || true; }
trap cleanup EXIT
run_migrate "$db" up >/dev/null 2>&1 || die "migrations did not apply to $db"
sql() { pg_as argon_migrator "$db" -At -q -c "$1" </dev/null; }

T=""; RED=(); PASSED=0
red()  { echo "  RED  $T — $*"; RED+=("${T%% *}"); }
pass() { echo "  pass $T"; PASSED=$((PASSED+1)); }
cat >"$W/alert" <<ALERT
#!/usr/bin/env bash
{ echo "TITLE: \$1"; cat; } >> "$W/alerts"
ALERT
chmod +x "$W/alert"
run() { STAFF_PRUNE_ALERT="$W/alert" bash "$SCRIPT" "$@" >"$W/out" 2>&1; }

# A super admin and two reads: one past three years, one recent.
sa=$(sql "SELECT operator_create_staff('Prune Test', 'prune@example.com', true, 'Test Operator', 'tester@host', 'a super admin for the prune tests')")
soc=$(sql "INSERT INTO societies (code, registered_name, registration_number, state_directorate) VALUES ('PRN1', 'Prune Society', 'P/1', 'Lagos') RETURNING id")
sql "INSERT INTO staff_reads (staff_user, society_id, endpoint) VALUES ('$sa', '$soc', 'GET /old'), ('$sa', '$soc', 'GET /recent')" >/dev/null
sql "ALTER TABLE staff_reads DISABLE TRIGGER USER; UPDATE staff_reads SET at = now() - interval '3 years 2 days' WHERE endpoint = 'GET /old'; ALTER TABLE staff_reads ENABLE TRIGGER USER" >/dev/null
left() { sql "SELECT string_agg(endpoint, ',' ORDER BY endpoint) FROM staff_reads"; }

T="P01 reads past three years are pruned, younger ones kept, and it says how many"
run --db "$db"; rc=$?
[[ $rc == 0 && $(left) == "GET /recent" ]] && grep -q "pruned 1 staff read" "$W/out" && pass || red "exit $rc, left '$(left)': $(cat "$W/out")"

T="P02 --db is required, never defaulted"
run; rc=$?
[[ $rc != 0 ]] && grep -q -- "--db is required" "$W/out" && pass || red "exit $rc: $(cat "$W/out")"

T="P03 a prune that cannot run raises an alert and fails, never silent"
run --db "argon_verify_no_such_db_$$"; rc=$?
[[ $rc == 3 ]] && grep -q "TITLE: staff reads not pruned" "$W/alerts" 2>/dev/null && pass || red "exit $rc, alerts: $(cat "$W/alerts" 2>/dev/null): $(cat "$W/out")"

echo
if ((${#RED[@]})); then echo "RED: ${RED[*]}"; exit 1; fi
declared=$(grep -cE '^T="P[0-9]+ ' "${BASH_SOURCE[0]}")
if ((PASSED != declared)); then echo "INCOMPLETE: $PASSED of $declared declared tests passed, and none was red"; exit 1; fi
echo "all $declared green"
