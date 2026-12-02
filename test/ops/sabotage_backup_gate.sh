#!/usr/bin/env bash
# Every check in backup_gate_test.sh made to fire: each sabotage breaks one
# rule of write_backup_gate (deploy/lib.sh), and the test must go red where named.
#
#   bash test/ops/sabotage_backup_gate.sh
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
  patch "$repo/deploy/lib.sh" "$3" "$4" "$d/deploy/lib.sh" || { echo "$1: text not found once"; bad=1; return; }
  BACKUP_GATE_LIB="$d/deploy/lib.sh" bash "$here/backup_gate_test.sh" >"$d/log" 2>&1; rc=$?
  reds=$(grep -oE '^  RED  G[0-9]+' "$d/log" | awk '{print $2}' | sort -u | tr '\n' ' ')
  miss=""; for e in $2; do [[ " $reds" == *" $e "* ]] || miss+=" $e"; done
  if ((rc == 0)); then echo "$1 | WHOLE SUITE GREEN"; bad=1
  elif [[ -n $miss ]]; then echo "$1 | STAYED GREEN on:$miss"; bad=1
  else echo "$1 | red: $reds| red as expected"; fi
}
W='printf '"'"'store=%s\ndrill=%s\ndrill_at=%s\nwritten_at=%s\n'"'"' "$store" "$drill" "$at" "$now"'
brk drill_time_now "G01" '[[ -n $drill ]] && at=$(( now - $(age_of "$drill") ))' '[[ -n $drill ]] && at=$now'
brk written_unsaid "G01" "$W" "${W/written_at=%s\\n/}"
brk no_drill_invented "G02" '[[ -n $drill ]] && at=$(( now - $(age_of "$drill") ))' 'at=$(( now - $(age_of "$drill") ))'
brk temp_left "G03" '&& mv "$tmp" "$dir/backup-gate"' '&& cp "$tmp" "$dir/backup-gate"'
brk failure_silent "G04" '  install -d -m 0755 "$dir" || return 1' '  install -d -m 0755 "$dir" 2>/dev/null || return 0'
((bad)) && { echo "SABOTAGE: a check did not fire"; exit 1; }
echo "sabotage backup gate: every check fired"
