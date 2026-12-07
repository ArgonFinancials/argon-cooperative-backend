-- 0062's INTERFACE: "M0" for suite 0062, GENERATED (gen0062.py): the wallet
-- read; nothing pays a loan into it.
BEGIN;
-- What a member's wallet holds: the credits less the debits on their lines.
CREATE FUNCTION member_wallet_kobo(p_member UUID) RETURNS BIGINT
SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT (-coalesce(sum(l.amount_kobo), 0))::bigint
    FROM ledger_lines l JOIN accounts a ON a.id = l.account_id
   WHERE l.member_id = p_member AND a.role = 'member_wallet';
$$ LANGUAGE sql STABLE;

COMMIT;
