#!/usr/bin/env bash
# Every check in staff_prune_test.sh made to fire: each sabotage breaks one
# rule of deploy/69-prune-staff-reads.sh, and the test must go red where named.
#
#   bash test/ops/sabotage_staff_prune.sh
set -uo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
M=$(mktemp -d); trap 'rm -rf "$M"' EXIT
python3 -c '' 2>/dev/null && py=python3 || py=python

patch() { "$py" - "$@" <<'PY'
import sys
p, old, new, out = sys.argv[1:]
t = open(p, encoding="utf-8").read()
if t.count(old) != 1: sys.exit(1)
open(out, "w", encoding="utf-8", newline="\n").write(t.replace(old, new))
PY
}
bad=0
brk() {  # NAME EXPECT OLD NEW
  local d="$M/$1"; mkdir -p "$d"; cp -r "$repo/deploy" "$d/deploy"
  patch "$repo/deploy/69-prune-staff-reads.sh" "$3" "$4" "$d/deploy/69-prune-staff-reads.sh" || { echo "$1: text not found once"; bad=1; return; }
  STAFF_PRUNE_SCRIPT="$d/deploy/69-prune-staff-reads.sh" bash "$here/staff_prune_test.sh" >"$d/log" 2>&1; rc=$?
  reds=$(grep -oE '^  RED  P[0-9]+' "$d/log" | awk '{print $2}' | sort -u | tr '\n' ' ')
  miss=""; for e in $2; do [[ " $reds" == *" $e "* ]] || miss+=" $e"; done
  if ((rc == 0)); then echo "$1 | WHOLE SUITE GREEN"; bad=1
  elif [[ -n $miss ]]; then echo "$1 | STAYED GREEN on:$miss"; bad=1
  else echo "$1 | red: $reds| red as expected"; fi
}
brk never_prunes "P01" '"SELECT staff_reads_prune()"' '"SELECT 0"'
brk count_unsaid "P01" 'ok "pruned $n staff read(s) past three years from $db"' 'ok "pruned"'
brk db_defaulted "P02" '[[ -n $db ]] || die "--db is required' 'db=${db:-$ARGON_DB}; [[ -n $db ]] || die "--db is required'
brk failure_silent "P03" '  } | alert "staff reads not pruned"
  exit 3' '  } >/dev/null
  exit 0'
((bad)) && { echo "SABOTAGE: a check did not fire"; exit 1; }
echo "sabotage staff prune: every check fired"
