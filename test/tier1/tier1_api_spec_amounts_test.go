//go:build tier1

// EVERY AMOUNT IN THE SPEC IS A KOBO STRING (LEDGER_CONTRACT §0, 2026-09-30:
// "an amount is a decimal kobo string ... never a JSON number"). Found by the
// frontend, 2026-12-07: 0058's Notification.amountKobo was written as an
// integer, and the client's parseKobo refuses a JSON number by design. A rule
// kept by hand beside the spec drifts; this reads the spec the server serves.
package tier1

import (
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/argon/backend/internal/api"
)

// isString: the schema is a string, itself or through every allOf part.
func isString(s *openapi3.SchemaRef) bool {
	if s == nil || s.Value == nil {
		return false
	}
	v := s.Value
	if v.Type != nil {
		return v.Type.Is("string")
	}
	if len(v.AllOf) == 0 {
		return false
	}
	for _, p := range v.AllOf {
		if !isString(p) {
			return false
		}
	}
	return true
}

// amountsNotStrings: every property named for kobo, anywhere in the spec's
// schemas (inline objects, arrays and parts included), that is not a string.
func amountsNotStrings(doc *openapi3.T) []string {
	var bad []string
	var visit func(where string, s *openapi3.SchemaRef)
	visit = func(where string, s *openapi3.SchemaRef) {
		if s == nil || s.Value == nil {
			return
		}
		v := s.Value
		for name, p := range v.Properties {
			at := where + "." + name
			if strings.HasSuffix(name, "Kobo") && !isString(p) {
				bad = append(bad, at)
			}
			if p.Ref == "" { // a named schema is visited on its own
				visit(at, p)
			}
		}
		if v.Items != nil && v.Items.Ref == "" {
			visit(where+"[]", v.Items)
		}
		for _, part := range append(append(append([]*openapi3.SchemaRef{}, v.AllOf...), v.OneOf...), v.AnyOf...) {
			if part.Ref == "" {
				visit(where, part)
			}
		}
	}
	for name, s := range doc.Components.Schemas {
		visit(name, s)
	}
	sort.Strings(bad)
	return bad
}

func TestApiSpec03_EveryAmountIsAKoboString(t *testing.T) {
	doc, err := api.GetSwagger()
	fixture(t, err, "the spec the server serves")
	// The sabotage that proves the check can fail: an amount written as a number.
	if os.Getenv("ARGON_TEST_API_FAKE") == "spec_amount_number" {
		doc.Components.Schemas["Notification"].Value.Properties["amountKobo"] = openapi3.NewInt64Schema().NewRef()
	}
	if bad := amountsNotStrings(doc); len(bad) > 0 {
		t.Fatalf("A NUMBER — amounts the spec does not write as a decimal kobo string (LEDGER_CONTRACT §0): %s", strings.Join(bad, ", "))
	}
}
