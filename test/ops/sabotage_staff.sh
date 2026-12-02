#!/usr/bin/env bash
# Every check in staff_test.sh made to fire: each sabotage breaks one rule of
# deploy/44-staff.sh, and the test must go red where named.
#
#   bash test/ops/sabotage_staff.sh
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
  patch "$repo/deploy/44-staff.sh" "$3" "$4" "$d/deploy/44-staff.sh" || { echo "$1: text not found once"; bad=1; return; }
  STAFF_SCRIPT="$d/deploy/44-staff.sh" bash "$here/staff_test.sh" >"$d/log" 2>&1; rc=$?
  reds=$(grep -oE '^  RED  S[0-9]+' "$d/log" | awk '{print $2}' | sort -u | tr '\n' ' ')
  miss=""; for e in $2; do [[ " $reds" == *" $e "* ]] || miss+=" $e"; done
  if ((rc == 0)); then echo "$1 | WHOLE SUITE GREEN"; bad=1
  elif [[ -n $miss ]]; then echo "$1 | STAYED GREEN on:$miss"; bad=1
  else echo "$1 | red: $reds| red as expected"; fi
}
brk acts_unconfirmed "S01" '((confirm)) || { info "nothing done: run again with --confirm"; exit 3; }
  id=$(' 'id=$('
brk email_as_typed "S07" 'email=$(tr '"'"'[:upper:]'"'"' '"'"'[:lower:]'"'"' <<<"${v[email]}" | tr -d '"'"'[:space:]'"'"')' 'email=${v[email]}'
brk super_ignored "S02" 'super=true; shift ;;' 'shift ;;'
brk one_super_silent "S03" '  n=$(supers) && ((n < 2)) && echo' '  false && echo'
brk db_defaulted "S04" '[[ -n $db ]] || die "--db is required' 'db=${db:-$ARGON_DB}; [[ -n $db ]] || die "--db is required'
brk login_taken "S05" '    --login)       die' '    --login)       login_given=$2; shift 2; continue; die'
brk end_unconfirmed "S09" '((confirm)) || { info "nothing done: run again with --confirm"; exit 3; }
q -v u=' 'q -v u='
brk list_count_unsaid "S08" '    ok "$n current super admins (at least two are needed)"' '    ok "super admins listed"'
brk code_unconfirmed "S10" '  ((confirm)) || { info "nothing done: run again with --confirm"; exit 3; }
  # Drawn by the API image' '  # Drawn by the API image'
brk code_shown "S11" '  unset digest
' '  unset digest; echo "the code: $code" >&2
'
brk send_unrecorded "S11" 'INSERT INTO email_sends (staff_user, code_id, kind, sent_to, outcome, provider_id) VALUES (:'"'"'u'"'"', :'"'"'c'"'"', '"'"'whole'"'"', :'"'"'to'"'"', '"'"'sent'"'"', :'"'"'pid'"'"');' 'SELECT 1;'
brk code_replaces_pin "S12" '  if [[ $has_pin != 0 ]] && ((!reset)); then' '  if false; then'
brk reset_skipped "S13" '  if ((reset)); then
    q -v u=' '  if false; then
    q -v u='
brk failure_unrecorded "S14" 'INSERT INTO email_sends (staff_user, kind, sent_to, outcome, detail) VALUES (:'"'"'u'"'"', '"'"'whole'"'"', :'"'"'to'"'"', '"'"'failed'"'"', :'"'"'why'"'"');' 'SELECT 1;'
brk failure_as_sent "S14" '  if ((rc == 0)) && [[ -n $sent ]]; then' '  if true; then'
brk email_unchecked "S15" '[[ $email =~ ^[^@,\;\<\>]+@' '[[ x =~ x ]] || [[ $email =~ ^[^@,\;\<\>]+@'
((bad)) && { echo "SABOTAGE: a check did not fire"; exit 1; }
echo "sabotage staff: every check fired"
