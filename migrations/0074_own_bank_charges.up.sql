-- =============================================================================
-- 0074 — A SOCIETY ON ITS OWN BANK PAYS NONE OF ARGON'S TRANSFER CHARGES
--
-- Found building the own-bank plan, 2026-12-14: a society on its own bank
-- (0071) moves its money through its own bank, never through Argon's pool
-- and VFD. The transfer charges (the bank's fee, Argon's margin, VAT on it,
-- the statutory levy) are what a transfer through Argon costs, so none is
-- due. Before this, charge_quote asked such a society for a withdrawal
-- charge series it has no reason to have, and refused its withdrawals
-- (charge_partner_fee_unset) until an operator set one.
--
-- charge_quote is the one place every charge is quoted (holds, payouts,
-- requests, what a member may withdraw, the API's quote): a society on its
-- own bank is quoted zero on every component, whatever series it has.
--
-- Tests: test/tier1/tier1_0074_test.go (suite 0074).
-- =============================================================================

BEGIN;

CREATE OR REPLACE FUNCTION charge_quote(p_society UUID, p_kind movement_kind, p_amount BIGINT, p_on DATE)
RETURNS TABLE (partner_fee_kobo BIGINT, vat_kobo BIGINT, statutory_levy_kobo BIGINT, argon_margin_kobo BIGINT) SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  partner_fee_kobo := 0; vat_kobo := 0; statutory_levy_kobo := 0; argon_margin_kobo := 0;
  IF (SELECT plan FROM societies WHERE id = p_society) = 'own_bank' THEN
    RETURN NEXT;   -- 0074: nothing moves through Argon, so nothing is charged
    RETURN;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM charge_schedules WHERE society_id = p_society AND kind = p_kind AND effective_from <= p_on) THEN
    IF p_kind = 'contribution_in' THEN
      RETURN NEXT;   -- a contribution in a society that charges none is free
      RETURN;
    END IF;
  END IF;
  partner_fee_kobo := charge_component(p_society, p_kind, 'partner_fee', p_amount, p_on);
  argon_margin_kobo := charge_component(p_society, p_kind, 'argon_margin', p_amount, p_on);
  -- VAT on Argons own fee: the bank's VAT is inside what the bank charges Argon.
  vat_kobo := charge_component(p_society, p_kind, 'vat_on_argon_fee', argon_margin_kobo, p_on);
  statutory_levy_kobo := charge_component(p_society, p_kind, 'statutory_levy', p_amount, p_on);
  RETURN NEXT;
END $$ LANGUAGE plpgsql STABLE;

COMMIT;
