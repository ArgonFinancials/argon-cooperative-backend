-- 0054's INTERFACE: "M0" for suite 0054, GENERATED (gen0054.py): the
-- function the app calls, knowing nobody; 0053's code rules stand (an
-- officer's code on a slip, never by SMS).
BEGIN;
CREATE FUNCTION member_phone_setters(p_member UUID) RETURNS SETOF UUID LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT NULL::uuid WHERE false
$$;
COMMIT;
