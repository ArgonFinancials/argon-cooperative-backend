//go:build tier1

// ACCEPTANCE TESTS — THE VFD RELAY (cmd/vfd-proxy, internal/vfdproxy;
// decided 2026-11-28). It carries the cooperative's five VFD calls through the
// wallet's server, the one address VFD accepts, and holds VFD's token so the
// cooperative never does.
//
//   - a signed call on the allowlist passes ONCE, to VFD, with the token, and
//     VFD's status, content type and body come back byte for byte;
//   - unsigned, wrongly signed, a changed body, stale, replayed, or any other
//     path: refused by the relay, marked as the relay's, VFD never asked;
//   - VFD not reached and VFD too slow are said apart, never retried;
//   - every call is recorded, the BVN never in the record, nor the token;
//   - a previous key is accepted during a rotation;
//   - every answer carries the relay's clock.
package tier1

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/argon/backend/internal/vfdproxy"
	"github.com/argon/backend/internal/vfdsign"
)

var (
	pxKey      = []byte("proxy-key-for-the-tests-only-0123456789abcdef")
	pxOldKey   = []byte("proxy-old-key-for-the-tests-only-9876543210ab")
	pxToken    = "vfd-token-for-the-proxy-tests-not-a-secret-77aa"
	pxBVN      = "22212345678"
	pxNIN      = "70123456789"
	pxVFDReply = []byte("{\"status\":\"00\",  \"message\":\"Account found\",\"data\":{\"name\":\"ADEBAYO FOLAKE\",\"bvn\":\"" + "22212345678" + "\"}}\n")
)

// upstream: VFD as the relay meets it. It records what it was sent.
type upstream struct {
	mu     sync.Mutex
	calls  []*http.Request
	bodies [][]byte
	srv    *httptest.Server
}

func newUpstream(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) *upstream {
	t.Helper()
	u := &upstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.calls, u.bodies = append(u.calls, r), append(u.bodies, b)
		u.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *upstream) count() int { u.mu.Lock(); defer u.mu.Unlock(); return len(u.calls) }

func proxyFor(t *testing.T, upstreamURL string, keys [][]byte, log *bytes.Buffer, timeout time.Duration) *httptest.Server {
	t.Helper()
	return proxyWithKYC(t, upstreamURL, "", keys, log, timeout)
}

// pxKYCFor: KYCUpstreamFor, the relay's or (under a break) the reference's.
func pxKYCFor(wallet string) string {
	if _, fake := os.LookupEnv("ARGON_TEST_PROXY_FAKE"); fake {
		return refKYCUpstreamFor(wallet)
	}
	return vfdproxy.KYCUpstreamFor(wallet)
}

func proxyWithKYC(t *testing.T, upstreamURL, kycURL string, keys [][]byte, log *bytes.Buffer, timeout time.Duration) *httptest.Server {
	t.Helper()
	cfg := vfdproxy.Config{Upstream: upstreamURL, KYC: kycURL, Token: pxToken, Keys: keys, Log: log, Timeout: timeout}
	var h http.Handler
	var err error
	if brk, fake := os.LookupEnv("ARGON_TEST_PROXY_FAKE"); fake {
		h, err = newRefProxyWith(cfg, brk)
	} else {
		h, err = vfdproxy.New(cfg)
	}
	fixture(t, err, "the relay")
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// pxCall: a call to the relay, signed with key over `signed` (nil: the body),
// at `at` (zero: now).
func pxCall(t *testing.T, srv *httptest.Server, method, pathQuery string, body, signed []byte, key []byte, at time.Time) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+pathQuery, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if key != nil {
		if at.IsZero() {
			at = time.Now()
		}
		if signed == nil {
			signed = body
		}
		ts := at.Unix()
		req.Header.Set(vfdsign.HeaderTime, strconv.FormatInt(ts, 10))
		req.Header.Set(vfdsign.HeaderSignature, vfdsign.Sign(key, method, req.URL.EscapedPath(), req.URL.RawQuery, ts, signed))
	}
	resp, err := http.DefaultClient.Do(req)
	fixture(t, err, "the call to the relay")
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func pxBody(r *http.Response) []byte { b, _ := io.ReadAll(r.Body); return b }

func okVFD(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	w.Write(pxVFDReply)
}

func TestVfdProxy01_ASignedCallPassesOnceAndVFDsAnswerComesBackUnchanged(t *testing.T) {
	up := newUpstream(t, okVFD)
	var log bytes.Buffer
	px := proxyFor(t, up.srv.URL, [][]byte{pxKey}, &log, time.Second)
	req := []byte(`{"amount":"6000.00","toAccount":"0123456789"}`)
	resp := pxCall(t, px, http.MethodPost, "/transfer", req, nil, pxKey, time.Time{})
	got := pxBody(resp)
	if resp.StatusCode != http.StatusAccepted || !bytes.Equal(got, pxVFDReply) || resp.Header.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("CHANGED — VFD answered 202 %q; the relay returned %d %q (%s); want VFD's status, body and content type byte for byte", pxVFDReply, resp.StatusCode, got, resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get(vfdsign.HeaderProxy) != "" {
		t.Fatalf("MARKED — VFD's own answer came back marked as the relay's (%s)", resp.Header.Get(vfdsign.HeaderProxy))
	}
	if up.count() != 1 || up.calls[0].Header.Get("AccessToken") != pxToken || !bytes.Equal(up.bodies[0], req) || up.calls[0].URL.Path != "/transfer" {
		t.Fatalf("WRONG FORWARD — VFD saw %d calls; want one, to /transfer, the body as sent, with VFD's token", up.count())
	}
}

func TestVfdProxy02_AnUnsignedOrWronglySignedCallIsRefusedAndVFDNeverAsked(t *testing.T) {
	up := newUpstream(t, okVFD)
	var log bytes.Buffer
	px := proxyFor(t, up.srv.URL, [][]byte{pxKey}, &log, time.Second)
	for _, c := range []struct {
		key  []byte
		what string
	}{{nil, "unsigned"}, {[]byte("some-other-key-0123456789abcdef-0123456789"), "signed with another key"}} {
		resp := pxCall(t, px, http.MethodGet, "/account/enquiry", nil, nil, c.key, time.Time{})
		if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get(vfdsign.HeaderProxy) != "bad_signature" {
			t.Fatalf("PASSED — a call %s: %d (%q); want 401, marked bad_signature as the relay's own", c.what, resp.StatusCode, resp.Header.Get(vfdsign.HeaderProxy))
		}
	}
	if up.count() != 0 {
		t.Fatalf("ASKED — VFD saw %d calls the relay should have refused", up.count())
	}
}

func TestVfdProxy03_TheSignatureCoversTheBody(t *testing.T) {
	up := newUpstream(t, okVFD)
	var log bytes.Buffer
	px := proxyFor(t, up.srv.URL, [][]byte{pxKey}, &log, time.Second)
	resp := pxCall(t, px, http.MethodPost, "/transfer", []byte(`{"amount":"600000.00"}`), []byte(`{"amount":"6000.00"}`), pxKey, time.Time{})
	if resp.StatusCode != http.StatusUnauthorized || up.count() != 0 {
		t.Fatalf("PASSED — a transfer's amount changed in transit, signed for 6000: %d, VFD saw %d calls; want 401, none", resp.StatusCode, up.count())
	}
}

func TestVfdProxy04_AStaleOrReplayedCallIsRefused(t *testing.T) {
	up := newUpstream(t, okVFD)
	var log bytes.Buffer
	px := proxyFor(t, up.srv.URL, [][]byte{pxKey}, &log, time.Second)
	if r := pxCall(t, px, http.MethodGet, "/account/enquiry", nil, nil, pxKey, time.Now().Add(-2*time.Minute)); r.StatusCode != http.StatusUnauthorized || r.Header.Get(vfdsign.HeaderProxy) != "stale" {
		t.Fatalf("PASSED — a call signed two minutes ago: %d (%q); want 401 stale", r.StatusCode, r.Header.Get(vfdsign.HeaderProxy))
	}
	at := time.Now()
	first := pxCall(t, px, http.MethodGet, "/account/enquiry", nil, nil, pxKey, at)
	again := pxCall(t, px, http.MethodGet, "/account/enquiry", nil, nil, pxKey, at)
	if first.StatusCode != http.StatusAccepted || again.StatusCode != http.StatusUnauthorized || again.Header.Get(vfdsign.HeaderProxy) != "replayed" || up.count() != 1 {
		t.Fatalf("REPLAYED — the same signed call twice: %d then %d (%q), VFD saw %d; want the second refused as replayed, VFD asked once", first.StatusCode, again.StatusCode, again.Header.Get(vfdsign.HeaderProxy), up.count())
	}
}

func TestVfdProxy05_OnlyTheCooperativesFiveCalls(t *testing.T) {
	up := newUpstream(t, okVFD)
	var log bytes.Buffer
	px := proxyFor(t, up.srv.URL, [][]byte{pxKey}, &log, time.Second)
	// Not approved: the docs' "tiers" spelling of the member's call, a
	// corporate sub-account, converting to corporate, VFD's other KYC calls,
	// a GET of an approved POST, and the old refusals.
	for _, c := range [][2]string{{http.MethodPost, "/client/tiers/individual"}, {http.MethodPost, "/client/corporate/sub-account"},
		{http.MethodPost, "/client/upgrade"}, {http.MethodPost, "/verify/nin"}, {http.MethodGet, "/bulk-upload/kyc-bundle"}, {http.MethodGet, "/client/update"},
		{http.MethodPost, "/credit"}, {http.MethodPost, "/transactions"}, {http.MethodGet, "/transfer"}, {http.MethodGet, "/virtualaccount"}} {
		r := pxCall(t, px, c[0], c[1], []byte(`{}`), nil, pxKey, time.Time{})
		if r.StatusCode != http.StatusForbidden || r.Header.Get(vfdsign.HeaderProxy) != "not_allowed" {
			t.Fatalf("PASSED — %s %s, signed: %d; want 403 not_allowed (the relay passes the approved calls and nothing else)", c[0], c[1], r.StatusCode)
		}
	}
	if up.count() != 0 {
		t.Fatalf("ASKED — VFD saw %d calls outside the approved ones", up.count())
	}
}

func TestVfdProxy06_UnreachableAndSlowAreSaidApartAndNeverRetried(t *testing.T) {
	var log bytes.Buffer
	// VFD down: the connection is refused.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := "http://" + ln.Addr().String()
	ln.Close()
	px := proxyFor(t, dead, [][]byte{pxKey}, &log, time.Second)
	if r := pxCall(t, px, http.MethodGet, "/account/enquiry", nil, nil, pxKey, time.Time{}); r.StatusCode != http.StatusBadGateway || r.Header.Get(vfdsign.HeaderProxy) != "vfd_unreachable" {
		t.Fatalf("WRONG — VFD down: %d (%q); want 502 vfd_unreachable", r.StatusCode, r.Header.Get(vfdsign.HeaderProxy))
	}
	// VFD slow: it took the send and did not answer in time. It may have acted.
	slow := newUpstream(t, func(w http.ResponseWriter, r *http.Request) { time.Sleep(600 * time.Millisecond) })
	px2 := proxyFor(t, slow.srv.URL, [][]byte{pxKey}, &log, 200*time.Millisecond)
	r := pxCall(t, px2, http.MethodPost, "/transfer", []byte(`{"amount":"6000.00"}`), nil, pxKey, time.Time{})
	if r.StatusCode != http.StatusGatewayTimeout || r.Header.Get(vfdsign.HeaderProxy) != "vfd_timeout" {
		t.Fatalf("WRONG — VFD slow: %d (%q); want 504 vfd_timeout (it may have acted: the cooperative asks, never assumes)", r.StatusCode, r.Header.Get(vfdsign.HeaderProxy))
	}
	time.Sleep(700 * time.Millisecond)
	if n := slow.count(); n != 1 {
		t.Fatalf("RETRIED — VFD saw the send %d times; want once (a send retried is a payment made twice)", n)
	}
}

func TestVfdProxy07_EveryCallIsRecordedNeverTheBVNNorTheToken(t *testing.T) {
	up := newUpstream(t, okVFD)
	var log bytes.Buffer
	px := proxyFor(t, up.srv.URL, [][]byte{pxKey}, &log, time.Second)
	pxCall(t, px, http.MethodGet, "/transfer/recipient?accountNo=0123456789&bank=000013&transfer_type=inter", nil, nil, pxKey, time.Time{})
	pxCall(t, px, http.MethodPost, "/transfer", []byte(`{"amount":"6000.00","toBvn":"`+pxBVN+`","toAccount":"0123456789"}`), nil, pxKey, time.Time{})
	pxCall(t, px, http.MethodGet, "/account/enquiry", nil, nil, nil, time.Time{}) // refused, recorded too
	rec := log.String()
	if n := strings.Count(rec, "\n"); n != 3 {
		t.Fatalf("UNRECORDED — %d lines for 3 calls: %s", n, rec)
	}
	var lines []struct{ Path, Query, Request, Response, Outcome string }
	for _, l := range strings.Split(strings.TrimSpace(rec), "\n") {
		var e struct{ Path, Query, Request, Response, Outcome string }
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatalf("UNREADABLE — a record line is not one JSON object: %s", l)
		}
		lines = append(lines, e)
	}
	// Verbatim but for the BVN: the same bytes, key order and spacing kept.
	wantReq := `{"amount":"6000.00","toBvn":"[redacted]","toAccount":"0123456789"}`
	wantResp := strings.Replace(string(pxVFDReply), `"bvn":"`+pxBVN+`"`, `"bvn":"[redacted]"`, 1)
	if lines[0].Path != "/transfer/recipient" || lines[0].Query != "accountNo=0123456789&bank=000013&transfer_type=inter" ||
		lines[1].Request != wantReq || lines[1].Response != wantResp || lines[2].Outcome != "bad_signature" {
		t.Fatalf("NOT VERBATIM — the record does not hold what was asked and answered, as it was, but for the BVN:\n%s\nwant request %s\nwant answer %q", rec, wantReq, wantResp)
	}
	if strings.Contains(rec, pxBVN) {
		t.Fatalf("BVN RECORDED — the record holds a BVN: %s", rec)
	}
	if strings.Contains(rec, pxToken) {
		t.Fatalf("TOKEN RECORDED — the record holds VFD's token")
	}
}

func TestVfdProxy08_ThePreviousKeyIsAcceptedDuringARotation(t *testing.T) {
	up := newUpstream(t, okVFD)
	var log bytes.Buffer
	px := proxyFor(t, up.srv.URL, [][]byte{pxKey, pxOldKey}, &log, time.Second)
	if r := pxCall(t, px, http.MethodGet, "/account/enquiry", nil, nil, pxOldKey, time.Time{}); r.StatusCode != http.StatusAccepted {
		t.Fatalf("REFUSED — a call signed with the previous key, mid-rotation: %d; want it passed", r.StatusCode)
	}
}

func TestVfdProxy09_EveryAnswerCarriesTheRelaysClock(t *testing.T) {
	up := newUpstream(t, okVFD)
	var log bytes.Buffer
	px := proxyFor(t, up.srv.URL, [][]byte{pxKey}, &log, time.Second)
	for _, r := range []*http.Response{
		pxCall(t, px, http.MethodGet, "/account/enquiry", nil, nil, pxKey, time.Time{}),
		pxCall(t, px, http.MethodGet, "/account/enquiry", nil, nil, nil, time.Time{}),
	} {
		at, err := strconv.ParseInt(r.Header.Get(vfdsign.HeaderProxyTime), 10, 64)
		if err != nil || at < time.Now().Unix()-5 {
			t.Fatalf("NO CLOCK — an answer (%d) carries the relay's time as %q; want it on every answer, so drift is seen before signatures fail", r.StatusCode, r.Header.Get(vfdsign.HeaderProxyTime))
		}
	}
}

// THE ACCOUNT-OPENING CALLS (approved 2026-12-04, exactly these six): each
// passes, signed, to VFD; and the record never holds a BVN or a NIN, in a
// body (the company account names a director's BVN AND NIN) or in a query
// (BVN consent carries the BVN in its URL).
func TestVfdProxy10_TheAccountOpeningCallsPassAndNeitherBVNNorNINIsRecorded(t *testing.T) {
	up := newUpstream(t, okVFD)
	var log bytes.Buffer
	px := proxyFor(t, up.srv.URL, [][]byte{pxKey}, &log, time.Second)
	corporate := []byte(`{"rcNumber":"RC123456","companyName":"Ifelodun Cooperative","incorporationDate":"05 January 2021","bvn":"` + pxBVN + `","nin":"` + pxNIN + `","businessType":"RC"}`)
	member := []byte(`{"firstname":"Folake","lastname":"Adebayo","bvn":"` + pxBVN + `","dateOfBirth":"1990-01-31"}`)
	calls := []struct {
		method, pathQuery string
		body              []byte
	}{
		{http.MethodPost, "/client/tiers/corporate", corporate},
		{http.MethodPost, "/client/tier/individual", member},
		{http.MethodPost, "/client/create?bvn=" + pxBVN + "&dateOfBirth=31-Jan-1990", nil},
		{http.MethodPost, "/client/individual", []byte(`{"previousAccountNo":"1001234567"}`)},
		{http.MethodGet, "/bvn-consent?type=02&bvn=" + pxBVN, nil},
		{http.MethodPost, "/client/release", []byte(`{"accountNo":"1001234567"}`)},
	}
	for _, c := range calls {
		if r := pxCall(t, px, c.method, c.pathQuery, c.body, nil, pxKey, time.Time{}); r.StatusCode != http.StatusAccepted {
			t.Fatalf("REFUSED — %s %s, signed: %d (%q); want it passed to VFD (approved 2026-12-04)", c.method, c.pathQuery, r.StatusCode, r.Header.Get(vfdsign.HeaderProxy))
		}
	}
	if up.count() != len(calls) {
		t.Fatalf("NOT ASKED — VFD saw %d of the %d opening calls", up.count(), len(calls))
	}
	rec := log.String()
	if strings.Count(rec, "\n") != len(calls) {
		t.Fatalf("UNRECORDED — %d lines for %d calls", strings.Count(rec, "\n"), len(calls))
	}
	for what, secret := range map[string]string{"a BVN": pxBVN, "a NIN": pxNIN} {
		if strings.Contains(rec, secret) {
			t.Fatalf("%s RECORDED — the record holds %s: %s", strings.ToUpper(what[2:]), what, rec)
		}
	}
	if !strings.Contains(rec, `\"rcNumber\":\"RC123456\"`) || !strings.Contains(rec, `\"nin\":\"[redacted]\"`) {
		t.Fatalf("NOT VERBATIM — the company call's record lost what it may keep, or the NIN is not shown redacted: %s", rec)
	}
}

// VFD'S KYC NOTICE (approved 2026-12-16 and 2026-12-18): a member's tier
// upgrade (POST /client/update, the NIN for tier 2) and an Own bank co-op's
// fee account (POST /virtualaccount) pass, signed, to VFD's wallet service;
// the NIN is never in the record.
func TestVfdProxy11_TheUpgradeAndFeeAccountCallsPassAndTheNINIsNotRecorded(t *testing.T) {
	up := newUpstream(t, okVFD)
	var log bytes.Buffer
	px := proxyFor(t, up.srv.URL, [][]byte{pxKey}, &log, time.Second)
	calls := []struct {
		path string
		body []byte
	}{
		{"/client/update", []byte(`{"accountNo":"1001640294","nin":"` + pxNIN + `"}`)},
		{"/client/update", []byte(`{"accountNo":"1001640335","address":"5, Johnson Str, Ikeja, Lagos"}`)},
		{"/virtualaccount", []byte(`{"amount":"0","merchantName":"Ifelodun Cooperative","merchantId":"ARGON","reference":"FEE-IFE-2027-01","validityTime":"4320","amountValidation":"A3"}`)},
	}
	for _, c := range calls {
		if r := pxCall(t, px, http.MethodPost, c.path, c.body, nil, pxKey, time.Time{}); r.StatusCode != http.StatusAccepted {
			t.Fatalf("REFUSED — POST %s, signed: %d (%q); want it passed to VFD (approved for VFD's KYC notice)", c.path, r.StatusCode, r.Header.Get(vfdsign.HeaderProxy))
		}
	}
	if up.count() != len(calls) {
		t.Fatalf("NOT ASKED — VFD saw %d of the %d calls", up.count(), len(calls))
	}
	if !bytes.Equal(up.bodies[0], calls[0].body) {
		t.Fatalf("CHANGED — VFD was sent %s; want the body as signed", up.bodies[0])
	}
	if rec := log.String(); strings.Contains(rec, pxNIN) || !strings.Contains(rec, `\"nin\":\"[redacted]\"`) {
		t.Fatalf("NIN RECORDED, OR NOT SHOWN REDACTED — %s", rec)
	}
}

// A CO-OP'S DOCUMENTS go to VFD's KYC service, not its wallet service, whole
// (a 3 MB body arrives byte for byte), and the record says what was sent
// (account, document type, size, a hash) and never what it held.
func TestVfdProxy12_ADocumentGoesWholeToTheKYCServiceAndIsNeverRecorded(t *testing.T) {
	wallet := newUpstream(t, okVFD)
	kycReply := []byte(`{"status":"00","message":"Document upload successful.","data":{"uploadResults":[{"documentType":"CAC_CERTIFICATE","status":"SUCCESS"}]}}`)
	kyc := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(kycReply)
	})
	var log bytes.Buffer
	px := proxyWithKYC(t, wallet.srv.URL, kyc.srv.URL, [][]byte{pxKey}, &log, 5*time.Second)
	doc := strings.Repeat("QUJDRA", 3<<20/6) // 3 MB of base64, a document's bytes
	const who = "Folasade Okonkwo-Unique"
	body := []byte(`{"accountNo":"1000053589","documentType":"cacCertificate","cacCertificate":{"base64Image":"data:image/png;base64,` + doc + `"},"note":"` + who + `"}`)
	r := pxCall(t, px, http.MethodPost, "/bulk-upload/kyc-bundle", body, nil, pxKey, time.Time{})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("REFUSED — a 3 MB document upload, signed: %d (%q); want it passed to VFD's KYC service", r.StatusCode, r.Header.Get(vfdsign.HeaderProxy))
	}
	if got := pxBody(r); !bytes.Equal(got, kycReply) {
		t.Fatalf("CHANGED — the KYC service's answer came back as %s", got)
	}
	if wallet.count() != 0 || kyc.count() != 1 {
		t.Fatalf("WRONG SERVICE — the wallet service saw %d, the KYC service %d; want the document at the KYC service only", wallet.count(), kyc.count())
	}
	if !bytes.Equal(kyc.bodies[0], body) {
		t.Fatalf("CUT — the KYC service got %d bytes of %d; a document passes whole or not at all", len(kyc.bodies[0]), len(body))
	}
	rec := log.String()
	if strings.Contains(rec, "QUJDRA") || strings.Contains(rec, who) {
		t.Fatalf("DOCUMENT RECORDED — the record holds the document or a person's details (%d bytes of record)", len(rec))
	}
	sum := sha256.Sum256(body)
	if !strings.Contains(rec, `cacCertificate`) || !strings.Contains(rec, `1000053589`) || !strings.Contains(rec, hex.EncodeToString(sum[:])) {
		t.Fatalf("UNACCOUNTED — the record does not say which document went for which account, with its hash: %.400s", rec)
	}
}

// THE KYC ADDRESS is VFD's own, beside its wallet service, found from the
// wallet's base URL; without one a document is refused, never sent to the
// wallet service. A body over the cap is refused whole, never passed cut.
func TestVfdProxy13_TheKYCAddressIsFoundAndAnOversizeBodyIsRefusedWhole(t *testing.T) {
	for in, want := range map[string]string{
		"https://api-apps.vfdbank.systems/vtech-wallet/api/v2/wallet2":    "https://api-apps.vfdbank.systems/vtech-kyc/api/v2/kyc",
		"https://api-devapps.vfdbank.systems/vtech-wallet/api/v1/wallet2": "https://api-devapps.vfdbank.systems/vtech-kyc/api/v2/kyc",
		"https://vfd.example.com/somewhere-else":                          "",
	} {
		if got := pxKYCFor(in); got != want {
			t.Fatalf("WRONG ADDRESS — KYC for %s is %q; want %q", in, got, want)
		}
	}
	wallet := newUpstream(t, okVFD)
	var log bytes.Buffer
	px := proxyFor(t, wallet.srv.URL, [][]byte{pxKey}, &log, time.Second) // a test URL: no KYC address
	r := pxCall(t, px, http.MethodPost, "/bulk-upload/kyc-bundle", []byte(`{"accountNo":"1000053589","documentType":"tin"}`), nil, pxKey, time.Time{})
	if r.StatusCode != http.StatusServiceUnavailable || r.Header.Get(vfdsign.HeaderProxy) != "kyc_unconfigured" || wallet.count() != 0 {
		t.Fatalf("WRONG — no KYC address: %d (%q), the wallet service asked %d times; want 503 kyc_unconfigured and nothing sent", r.StatusCode, r.Header.Get(vfdsign.HeaderProxy), wallet.count())
	}
	big := []byte(`{"accountNo":"1001640294","nin":"` + strings.Repeat("7", 1<<20) + `"}`) // over 1 MB on a wallet call
	r = pxCall(t, px, http.MethodPost, "/client/update", big, nil, pxKey, time.Time{})
	if r.StatusCode != http.StatusRequestEntityTooLarge || wallet.count() != 0 {
		t.Fatalf("PASSED CUT — a body over the cap: %d, VFD asked %d times; want 413 and VFD never asked (a cut body is a different request)", r.StatusCode, wallet.count())
	}
}
