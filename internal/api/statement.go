package api

import (
	"context"
	"strconv"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"
)

// One answer for "no such member" and for "not yours to read": byte-identical,
// so the endpoint cannot be used to discover who is a member where.
var statementNotFound = GetMemberStatement404JSONResponse{Code: "not_found", Message: "no such member"}

// GetMemberStatement serves ONE record in two projections, from ONE query.
// The member sees their statement; an officer of the member's society (any
// current post, the read-only auditor included) sees the same figures plus
// who posted each entry. Everyone else: 404.
func (s *server) GetMemberStatement(ctx context.Context, req GetMemberStatementRequestObject) (GetMemberStatementResponseObject, error) {
	caller := callerOf(ctx)

	var m struct {
		id, number, name, society string
		user                      *string
	}
	if err := s.db.QueryRow(ctx, `SELECT id::text, member_number, full_name, society_id::text, user_id::text
		FROM members WHERE id = $1`, req.MemberId.String()).Scan(&m.id, &m.number, &m.name, &m.society, &m.user); err != nil {
		return statementNotFound, nil
	}

	projection := MemberStatementProjection("")
	if m.user != nil && *m.user == caller {
		projection = MemberStatementProjectionMember
	} else {
		var officer bool
		if err := s.db.QueryRow(ctx, `SELECT person_holds_post($1, $2)`, caller, m.society).Scan(&officer); err != nil {
			return nil, err
		}
		if officer {
			projection = MemberStatementProjectionOfficer
		}
	}
	if projection == "" {
		return statementNotFound, nil
	}
	st, err := s.statementOf(ctx, m.id, m.number, m.name, m.society, projection, req.Params.From, req.Params.To)
	if err != nil {
		return nil, err
	}
	return GetMemberStatement200JSONResponse(st), nil
}

// statementOf: a member's statement in one projection, for the member, an
// officer (GetMemberStatement), or staff who may read the society
// (GetMemberStatementAsStaff, the officer projection, recorded first).
func (s *server) statementOf(ctx context.Context, memberID, number, name, society string, projection MemberStatementProjection,
	from, to *openapi_types.Date) (MemberStatement, error) {
	m := struct{ id, number, name, society string }{memberID, number, name, society}

	// The member's own lines only: savings lines naming THIS member. Charges
	// are every charge line of the entry, each component apart (D-03): the
	// partner's, Argon's, VAT on Argon's, the levy (0011, 0013).
	rows, err := s.db.Query(ctx, `
		SELECT e.id::text, e.posted_at, e.value_date::text, e.kind::text, b.reference,
		       e.reverses_id::text, e.adjusts_id::text, e.reason,
		       e.actor_user_id::text, e.actor_post::text, e.actor_post_label,
		       (SELECT coalesce(sum(l.amount_kobo), 0) FROM ledger_lines l JOIN accounts a ON a.id = l.account_id
		         WHERE l.entry_id = e.id AND a.role = 'member_savings' AND l.member_id = $1),
		       (SELECT coalesce(sum(l.amount_kobo), 0) FROM ledger_lines l WHERE l.entry_id = e.id AND l.charge_role = 'partner_charge'),
		       (SELECT coalesce(sum(l.amount_kobo), 0) FROM ledger_lines l WHERE l.entry_id = e.id AND l.charge_role = 'argon_margin'),
		       (SELECT coalesce(sum(l.amount_kobo), 0) FROM ledger_lines l WHERE l.entry_id = e.id AND l.charge_role = 'vat'),
		       (SELECT coalesce(sum(l.amount_kobo), 0) FROM ledger_lines l WHERE l.entry_id = e.id AND l.charge_role = 'statutory_levy')
		  FROM ledger_entries e LEFT JOIN ledger_batches b ON b.id = e.batch_id
		 WHERE e.id IN (SELECT l.entry_id FROM ledger_lines l JOIN accounts a ON a.id = l.account_id
		                 WHERE l.member_id = $1 AND a.role = 'member_savings')
		 ORDER BY e.value_date NULLS FIRST, e.posted_at, e.id`, m.id)
	if err != nil {
		return MemberStatement{}, err
	}
	defer rows.Close()

	var (
		out                = []StatementRow{} // [] not null, when empty
		opening, balance   int64              // member's side: positive = owed to the member
		chargedP, chargedM int64
		chargedV, chargedL int64
	)
	for rows.Next() {
		var (
			id, kind, label                  string
			actor                            *string // null: the system, on VFD's confirmation (0028)
			postedAt                         time.Time
			valueDate, ref, rev, adj, reason *string
			post                             *string
			sav, partner, margin, vat, levy  int64
		)
		if err := rows.Scan(&id, &postedAt, &valueDate, &kind, &ref, &rev, &adj, &reason,
			&actor, &post, &label, &sav, &partner, &margin, &vat, &levy); err != nil {
			return MemberStatement{}, err
		}
		// The VALUE DATE, as the society's books use (decided 2026-10-05): a
		// member's statement and the ledger never disagree about which entries
		// fall in a period. Undated (accumulated before migration) is before
		// every date.
		day := ""
		if valueDate != nil {
			day = *valueDate
		}
		if from != nil && (day == "" || day < from.Time.Format("2006-01-02")) {
			opening -= sav
			balance -= sav
			continue
		}
		if to != nil && day != "" && day > to.Time.Format("2006-01-02") {
			continue
		}
		balance -= sav
		chargedP -= partner // a charge is a credit; a refund a debit, which nets it back
		chargedM -= margin
		chargedV -= vat
		chargedL -= levy

		// THE GROSS MUST INCLUDE EVERY CHARGE COMPONENT. It is the savings
		// line less the charges: what the member asked for. Leave a component
		// out and the gross is wrong by exactly that amount with nothing in
		// the sum looking odd (finding 55: "Moved ₦20,050.75"). A new charge
		// role belongs here, in the query, and in the lines below.
		gross := abs(sav + partner + margin + vat + levy)

		row := StatementRow{
			EntryId:            uuidOf(id),
			PostedAt:           postedAt,
			Kind:               MovementKind(kind),
			Reference:          ref,
			Direction:          In,
			GrossKobo:          Magnitude(strconv.FormatInt(gross, 10)),
			SavingsLineKobo:    Kobo(strconv.FormatInt(sav, 10)),
			SavingsBalanceKobo: SavingsBalance(strconv.FormatInt(balance, 10)),
			Charges:            []ChargeLine{},
			Reason:             reason,
		}
		if sav > 0 { // a debit to savings: the member's savings fell
			row.Direction = Out
		}
		if valueDate != nil { // NULL stays null: "accumulated before migration", never the posting date
			d, err := time.Parse("2006-01-02", *valueDate)
			if err != nil {
				return MemberStatement{}, err
			}
			row.ValueDate = &openapi_types.Date{Time: d}
		}
		if rev != nil {
			u := uuidOf(*rev)
			row.ReversesEntryId = &u
		}
		if adj != nil {
			u := uuidOf(*adj)
			row.AdjustsEntryId = &u
		}
		// One fixed order, the spec's: partner, Argon, VAT, levy; a zero
		// component has no line (the ledger writes no ₦0 line).
		for _, c := range []struct {
			role ChargeLineRole
			v    int64
		}{{ChargeLineRolePartnerCharge, partner}, {ChargeLineRoleArgonMargin, margin}, {ChargeLineRoleVat, vat}, {ChargeLineRoleStatutoryLevy, levy}} {
			if c.v != 0 {
				row.Charges = append(row.Charges, ChargeLine{Role: c.role, AmountKobo: Kobo(strconv.FormatInt(c.v, 10))})
			}
		}
		if projection == MemberStatementProjectionOfficer {
			pb := PostedBy{PostLabel: label, UserId: uuidPtr(actor)}
			if post != nil {
				p := PostedByPost(*post)
				pb.Post = &p
			}
			row.PostedBy = &pb
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return MemberStatement{}, err
	}

	// Where the books are closed (0044): entries on or before it are final.
	var closed *time.Time
	if err := s.db.QueryRow(ctx, `SELECT society_closed_through($1)`, m.society).Scan(&closed); err != nil {
		return MemberStatement{}, err
	}
	return MemberStatement{
		BooksClosedThrough: dateOf(closed),
		MemberId:           uuidOf(m.id), MemberNumber: m.number, MemberName: m.name, SocietyId: uuidOf(m.society),
		Projection: projection, From: from, To: to,
		OpeningSavingsBalanceKobo: SavingsBalance(strconv.FormatInt(opening, 10)),
		ClosingSavingsBalanceKobo: SavingsBalance(strconv.FormatInt(balance, 10)),
		ChargedInPeriod: ChargedInPeriod{
			PartnerChargeKobo: SavingsBalance(strconv.FormatInt(chargedP, 10)),
			ArgonMarginKobo:   SavingsBalance(strconv.FormatInt(chargedM, 10)),
			VatKobo:           SavingsBalance(strconv.FormatInt(chargedV, 10)),
			StatutoryLevyKobo: SavingsBalance(strconv.FormatInt(chargedL, 10)),
		},
		Rows: out,
	}, nil
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func uuidOf(s string) openapi_types.UUID {
	var u openapi_types.UUID
	_ = u.UnmarshalText([]byte(s))
	return u
}
