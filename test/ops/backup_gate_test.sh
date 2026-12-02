#!/usr/bin/env bash
# Tests for write_backup_gate (deploy/lib.sh; 2026-12-02): the record the host
# writes for the API's backup gate (internal/api/gate.go reads it before a
# society is founded in the app). What it found, whole, readable by the API's
# user, and never half-written.
#
#   bash test/ops/backup_gate_test.sh
#   BACKUP_GATE_LIB=/path/to/lib.sh   runs another copy (sabotage runs)
source "$(dirname "$0")/../../deploy/lib.sh"
set +e

LIB="${BACKUP_GATE_LIB:-$DEPLOY_DIR/lib.sh}"
W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT

T=""; RED=(); PASSED=0
red()  { echo "  RED  $T — $*"; RED+=("${T%% *}"); }
pass() { echo "  pass $T"; PASSED=$((PASSED+1)); }
# The function as the freshness check calls it, from the copy under test.
gate() { ARGON_ENV="$ARGON_ENV" bash -c 'source "$1" && write_backup_gate "$2" "$3" "$4"' _ "$LIB" "$@" >"$W/out" 2>&1; }
field() { grep -E "^$2=" "$1/backup-gate" 2>/dev/null | head -1 | cut -d= -f2-; }
near() { local a=$1 b=$2; ((a - b < 120 && b - a < 120)); }

key="drills/$(date -u -d '2 days ago' +%Y/%m/%d)/drill-$(date -u -d '2 days ago' +%Y%m%dT%H%M%SZ).ok"
drill_epoch=$(date -u -d '2 days ago' +%s)

T="G01 it records the store, the drill, the drill's time and when it was written"
d="$W/g1"; gate "$d" "s3://argon-backups/prod" "$key"; rc=$?
now=$(date -u +%s)
if [[ $rc == 0 && $(field "$d" store) == "s3://argon-backups/prod" && $(field "$d" drill) == "$key" ]] &&
   near "$(field "$d" drill_at)" "$drill_epoch" && near "$(field "$d" written_at)" "$now"; then pass
else red "exit $rc: $(cat "$d/backup-gate" 2>/dev/null) $(cat "$W/out")"; fi

T="G02 with no passing drill it says so: no drill, no time"
d="$W/g2"; gate "$d" "s3://argon-backups/prod" ""; rc=$?
[[ $rc == 0 && $(field "$d" drill) == "" && $(field "$d" drill_at) == "" ]] && grep -q '^drill_at=$' "$d/backup-gate" && pass ||
  red "exit $rc: $(cat "$d/backup-gate" 2>/dev/null)"

T="G03 the API's user can read it (0644), and no half-written file is left beside it"
d="$W/g3"; gate "$d" "s3://x" "$key"; gate "$d" "file:///var/backups" "$key"; rc=$?
mode=$(stat -c %a "$d/backup-gate" 2>/dev/null)
left=$(find "$d" -name '.backup-gate.*' | wc -l)
[[ $rc == 0 && $(field "$d" store) == "file:///var/backups" && $left == 0 ]] && { [[ $mode == 644 ]] || [[ $OSTYPE == msys* || $OSTYPE == cygwin* ]]; } && pass ||
  red "exit $rc, mode $mode, temp files left $left, store '$(field "$d" store)'"

T="G04 a gate it cannot write is a failure, never silence"
: > "$W/afile"
gate "$W/afile/sub" "s3://x" "$key"; rc=$?
[[ $rc != 0 ]] && pass || red "exit $rc writing under a file"

echo
if ((${#RED[@]})); then echo "RED: ${RED[*]}"; exit 1; fi
declared=$(grep -cE '^T="G[0-9]+ ' "${BASH_SOURCE[0]}")
if ((PASSED != declared)); then echo "INCOMPLETE: $PASSED of $declared declared tests passed, and none was red"; exit 1; fi
echo "all $declared green"
