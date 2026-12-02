#!/usr/bin/env bash
# THE SERVER. The record of staff reads is kept three years, then pruned
# (0049; the reviewer, 2026-11-30: "who looked at my member's savings" is
# answerable for three years). staff_reads_prune() removes reads past three
# years and nothing younger: the database refuses any other deletion.
#
#   69-prune-staff-reads.sh --db NAME
#
# Pruned (none or some): exit 0, saying how many. The prune could not run: an
# alert saying so, exit 3; never silence. 65-check-freshness.sh runs it on its
# daily timer. STAFF_PRUNE_ALERT (the tests') is a command given the alert's
# title and its text on stdin.
source "$(dirname "$0")/lib.sh"
set +E

db=
while (($#)); do
  case $1 in
    --db) db=${2-}; shift 2 ;;
    *) die "unknown argument '$1' (69-prune-staff-reads.sh --db NAME)" ;;
  esac
done
[[ -n $db ]] || die "--db is required: name the database (on the server, the one in ARGON_DB). The script never chooses one itself (finding 69)."

alert() {  # title; text on stdin
  if [[ -n ${STAFF_PRUNE_ALERT:-} ]]; then "$STAFF_PRUNE_ALERT" "$1"; else bash "$DEPLOY_DIR/alert.sh" raise "$1" -; fi
}

# A schema before 0049 has nothing to prune.
has=$(pg_as argon_migrator "$db" -At -c "SELECT (to_regproc('staff_reads_prune') IS NOT NULL)::int" </dev/null 2>/dev/null) || has=""
if [[ $has == 0 ]]; then
  ok "no record of staff reads in $db (before 0049): nothing to prune"
  exit 0
fi
n=$(pg_as argon_migrator "$db" -At -v ON_ERROR_STOP=1 -c "SELECT staff_reads_prune()" </dev/null 2>"${TMPDIR:-/tmp}/prune.$$.err") || n=""
err=$(head -c 400 "${TMPDIR:-/tmp}/prune.$$.err" 2>/dev/null); rm -f "${TMPDIR:-/tmp}/prune.$$.err"
if [[ ! $n =~ ^[0-9]+$ ]]; then
  echo "  !! the record of staff reads could not be pruned" >&2
  { echo "The record of staff reads in $db could not be pruned: ${err:-no answer from the database}."
    echo "Nothing was removed. Reads past three years stay until this runs; nothing younger is at risk."
    echo; echo "Check:  sudo -u postgres psql -d $db -c 'SELECT staff_reads_prune()'"
  } | alert "staff reads not pruned"
  exit 3
fi
ok "pruned $n staff read(s) past three years from $db"
