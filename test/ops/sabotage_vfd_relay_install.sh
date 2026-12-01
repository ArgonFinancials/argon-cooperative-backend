#!/usr/bin/env bash
# Every check in vfd_relay_install_test.sh made to fire: each sabotage breaks
# one rule of install.sh's value_wrong, and the test must go red where named.
#
#   bash test/ops/sabotage_vfd_relay_install.sh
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
  local d="$M/$1"; mkdir -p "$d"
  patch "$repo/deploy/vfd-proxy/install.sh" "$3" "$4" "$d/install.sh" || { echo "$1: text not found once"; bad=1; return; }
  VFD_INSTALL_SCRIPT="$d/install.sh" bash "$here/vfd_relay_install_test.sh" >"$d/log" 2>&1; rc=$?
  reds=$(grep -oE '^  RED  I[0-9]+' "$d/log" | awk '{print $2}' | sort -u | tr '\n' ' ')
  miss=""; for e in $2; do [[ " $reds" == *" $e "* ]] || miss+=" $e"; done
  if ((rc == 0)); then echo "$1 | WHOLE SUITE GREEN"; bad=1
  elif [[ -n $miss ]]; then echo "$1 | STAYED GREEN on:$miss"; bad=1
  else echo "$1 | red: $reds| red as expected"; fi
}
brk any_length "I04 I07" '^[0-9a-f]{64,}$ && $((${#k} % 2)) == 0' '^[0-9a-f]+$'
brk odd_length "I07" '^[0-9a-f]{64,}$ && $((${#k} % 2)) == 0' '^[0-9a-f]{64,}$'
brk upper_hex "I06" '^[0-9a-f]{64,}$ &&' '^[0-9a-fA-F]{64,}$ &&'
brk three_keys "I08" '${#ks[@]} <= 2' '${#ks[@]} <= 3'
brk trailing_slash "I11" '[[ $2 != */ ]] ||' 'true ||'
brk plain_http "I12" '^https://[^[:space:]/]+' '^https?://[^[:space:]/]+'
brk bearer_ok "I15" '^[^[:space:]\"\'"'"']+$' '^[^\"\'"'"']+$'
brk quotes_ok "I16" '^[^[:space:]\"\'"'"']+$' '^[^[:space:]]+$'
brk too_strict "I02" '${#ks[@]} >= 1 && ${#ks[@]} <= 2' '${#ks[@]} == 1'
brk no_check "I04 I05 I06 I07 I08 I09" 'PROXY_KEYS)
      IFS=,' 'PROXY_KEYS) return 1;
      IFS=,'
brk value_shown "I04" 'one given is ${#k} characters' 'one given is $k, ${#k} characters'
((bad)) && { echo "SABOTAGE: a check did not fire"; exit 1; }
echo "sabotage vfd relay install: every check fired"
