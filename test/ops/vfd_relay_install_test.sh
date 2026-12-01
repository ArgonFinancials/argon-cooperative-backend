#!/usr/bin/env bash
# deploy/vfd-proxy/install.sh --set: a value's shape is checked BEFORE it is
# written (2026-12-01: a mangled paste wrote a 20-character key, and a relay
# refusing every call was the only sign). Through --check-value, which never
# writes and needs no root. Exit status: 0 = the value is WRONG (a reason is
# printed), 1 = it is right.
#
#   bash test/ops/vfd_relay_install_test.sh
# Sabotaged by test/ops/sabotage_vfd_relay_install.sh.
set -uo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
script=${VFD_INSTALL_SCRIPT:-"$here/../../deploy/vfd-proxy/install.sh"}
key=$(printf 'a1%.0s' {1..32})   # 64 hex
key2=$(printf 'b2%.0s' {1..32})
fail=0
right() {  # ID NAME VALUE
  out=$(bash "$script" --check-value "$2" "$3" 2>&1); rc=$?
  if ((rc == 1)) && [[ -z $out ]]; then echo "  ok   $1"; else echo "  RED  $1 (rc=$rc: $out)"; fail=1; fi
}
wrong() {  # ID NAME VALUE WANT-IN-REASON
  out=$(bash "$script" --check-value "$2" "$3" 2>&1); rc=$?
  if ((rc == 0)) && [[ $out == *"$4"* && $out != *"$3"* ]]; then echo "  ok   $1"; else echo "  RED  $1 (rc=$rc: $out)"; fail=1; fi
}
right I01 PROXY_KEYS "$key"
right I02 PROXY_KEYS "$key,$key2"                      # rotating
right I03 PROXY_KEYS "$key$key"                         # longer is allowed
wrong I04 PROXY_KEYS "0123456789abcdef0123" "20 characters"   # the paste of 2026-12-01
wrong I05 PROXY_KEYS "${key%?}z" "not all hex"
wrong I06 PROXY_KEYS "${key^^}" "lowercase"
wrong I07 PROXY_KEYS "${key}a" "65 characters"         # odd: not whole bytes
wrong I08 PROXY_KEYS "$key,$key2,$key" "one key, or two"
wrong I09 PROXY_KEYS "$key " "65 characters"           # a trailing space
right I10 VFD_BASE_URL "https://vfd.example.com/vtech-wallet/api/v2/wallet2"
wrong I11 VFD_BASE_URL "https://vfd.example.com/wallet2/" "must not end in /"
wrong I12 VFD_BASE_URL "http://vfd.example.com/wallet2" "https"
wrong I13 VFD_BASE_URL "https://vfd.example.com/a b" "no spaces"
right I14 VFD_ACCESS_TOKEN "eyJhbGciOiJIUzI1NiJ9.e30.abc-_"
wrong I15 VFD_ACCESS_TOKEN "Bearer eyJhbGciOiJIUzI1NiJ9" "no 'Bearer '"
wrong I16 VFD_ACCESS_TOKEN "\"eyJhbGciOiJIUzI1NiJ9\"" "no quotes"
((fail)) && { echo "vfd relay install: RED"; exit 1; }
echo "vfd relay install: all green"
