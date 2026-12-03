//go:build tier1

// ACCEPTANCE TESTS — THE SMTP EMAIL SENDER (2026-12-03). Codes by email go
// through the same SMTP mail account the wallet already sends with (the user,
// 2026-12-03: "learn from how the wallet operates"), instead of Amazon SES.
// Tested against a FAKE SMTP server inside the test: no network, no real
// account, its own self-signed certificate.
//
// What they pin:
//   - the password never crosses the wire in clear: no STARTTLS offered, no
//     send (AUTH and the message happen under TLS, or not at all);
//   - sent means the server took the message (250 after DATA); the id handed
//     back is the Message-ID the message carries, so a send can be traced;
//   - From is the configured address, envelope and header alike;
//   - a refused login or recipient is an error, never "sent"; the error and
//     the log name the recipient's domain only;
//   - one address, refused before connecting if it could inject a header;
//   - the password, the code and the recipient's full address are in NO log;
//   - a server that never answers fails in the configured time, never hangs;
//   - no host, port, username, password or From: no sender. Port 465
//     (TLS-first) is refused with the reason: this sender speaks STARTTLS.
package tier1

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"log/slog"
	"math/big"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/argon/backend/internal/email"
)

const (
	smtpUser     = "mailer@example.com"
	smtpPassword = "test-smtp-password-not-a-secret-91c4"
	smtpFrom     = "no-reply@example.com"
	smtpTo       = "officer.adeyemi@example.org"
	smtpCode     = "7K2M-Q9PX-4TRB-W8HD"
	smtpSubject  = "Your Argon code"
	smtpText     = "Your one-time code is " + smtpCode + ". It is good for 72 hours, once."
)

// fakeSMTP: an SMTP submission server inside the test, answering one way.
// It requires AUTH before MAIL, as every real submission server does.
type fakeSMTP struct {
	mode string
	host string
	port int
	tls  *tls.Config
	pool *x509.CertPool

	mu         sync.Mutex
	conns      int
	authSeen   bool // an AUTH command arrived at all
	authClear  bool // ... over a connection that was not TLS
	authed     bool
	mailFrom   string
	rcpt       string
	data       string
	dataOverTL bool
}

func (f *fakeSMTP) snapshot() fakeSMTP {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fakeSMTP{conns: f.conns, authSeen: f.authSeen, authClear: f.authClear, authed: f.authed,
		mailFrom: f.mailFrom, rcpt: f.rcpt, data: f.data, dataOverTL: f.dataOverTL}
}

// selfSigned: a certificate for 127.0.0.1, and a pool that trusts it.
func selfSigned(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	fixture(t, err, "a key for the fake SMTP server")
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake smtp"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	fixture(t, err, "a certificate for the fake SMTP server")
	leaf, err := x509.ParseCertificate(der)
	fixture(t, err, "the certificate parsed")
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

func newFakeSMTP(t *testing.T, mode string) *fakeSMTP {
	t.Helper()
	cert, pool := selfSigned(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	fixture(t, err, "a port for the fake SMTP server")
	f := &fakeSMTP{mode: mode, host: "127.0.0.1", port: l.Addr().(*net.TCPAddr).Port,
		tls: &tls.Config{Certificates: []tls.Certificate{cert}}, pool: pool}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeSMTP) serve(c net.Conn) {
	defer func() { c.Close() }()
	f.mu.Lock()
	f.conns++
	f.mu.Unlock()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if f.mode == "silent" { // takes the connection, never greets
		time.Sleep(3 * time.Second)
		return
	}
	r := bufio.NewReader(c)
	isTLS := false
	say := func(lines ...string) {
		for _, l := range lines {
			io.WriteString(c, l+"\r\n")
		}
	}
	say("220 fake.example ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimRight(line, "\r\n")
		up := strings.ToUpper(cmd)
		switch {
		case strings.HasPrefix(up, "EHLO") || strings.HasPrefix(up, "HELO"):
			// As the real mail server answered (2026-12-03, verbatim but for
			// the domain): a client naming itself as the server's own domain.
			if name := strings.TrimSpace(cmd[4:]); strings.EqualFold(name, smtpFrom[strings.Index(smtpFrom, "@")+1:]) {
				say(`550 "Bad HELO - Host impersonating domain name [` + name + `]"`)
				continue
			}
			if !isTLS && f.mode != "no_starttls" {
				say("250-fake.example", "250-STARTTLS", "250 AUTH PLAIN LOGIN")
			} else {
				say("250-fake.example", "250 AUTH PLAIN LOGIN")
			}
		case up == "STARTTLS":
			if f.mode == "no_starttls" || isTLS {
				say("502 5.5.1 not offered")
				continue
			}
			say("220 2.0.0 ready to start TLS")
			tc := tls.Server(c, f.tls)
			if tc.Handshake() != nil {
				return
			}
			c, r, isTLS = tc, bufio.NewReader(tc), true
		case strings.HasPrefix(up, "AUTH PLAIN"):
			arg := strings.TrimSpace(cmd[len("AUTH PLAIN"):])
			if arg == "" {
				say("334 ")
				l2, err := r.ReadString('\n')
				if err != nil {
					return
				}
				arg = strings.TrimSpace(l2)
			}
			raw, _ := base64.StdEncoding.DecodeString(arg)
			parts := strings.Split(string(raw), "\x00")
			f.mu.Lock()
			f.authSeen = true
			if !isTLS {
				f.authClear = true
			}
			ok := len(parts) == 3 && parts[1] == smtpUser && parts[2] == smtpPassword && f.mode != "auth_refused"
			f.authed = ok
			f.mu.Unlock()
			if ok {
				say("235 2.7.0 Authentication successful")
			} else {
				say("535 5.7.8 Username and Password not accepted")
			}
		case strings.HasPrefix(up, "AUTH"):
			say("504 5.5.4 mechanism not supported here")
		case strings.HasPrefix(up, "MAIL FROM:"):
			f.mu.Lock()
			authed := f.authed
			if authed {
				f.mailFrom = strings.Trim(strings.Fields(cmd[len("MAIL FROM:"):]+" ")[0], "<>")
			}
			f.mu.Unlock()
			if !authed {
				say("530 5.7.0 Authentication Required")
				continue
			}
			say("250 2.1.0 OK")
		case strings.HasPrefix(up, "RCPT TO:"):
			to := strings.Trim(strings.TrimSpace(cmd[len("RCPT TO:"):]), "<>")
			if f.mode == "rcpt_refused" { // as real servers do: the address echoed back
				say("550 5.1.1 <" + to + ">: The email account that you tried to reach does not exist")
				continue
			}
			f.mu.Lock()
			f.rcpt = to
			f.mu.Unlock()
			say("250 2.1.5 OK")
		case up == "DATA":
			say("354 go ahead")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" || l == ".\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(l, "."))
			}
			f.mu.Lock()
			f.data, f.dataOverTL = b.String(), isTLS
			f.mu.Unlock()
			say("250 2.0.0 OK queued as FAKE42")
		case up == "QUIT":
			say("221 2.0.0 bye")
			return
		case up == "RSET" || up == "NOOP":
			say("250 2.0.0 OK")
		default:
			say("500 5.5.2 what")
		}
	}
}

func (f *fakeSMTP) config(logs *bytes.Buffer) email.SMTPConfig {
	return email.SMTPConfig{Host: f.host, Port: f.port, Username: smtpUser, Password: smtpPassword, From: smtpFrom,
		Timeout: 700 * time.Millisecond, RootCAs: f.pool,
		Log: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
}

// newSMTPSender: the real sender, or under ARGON_TEST_EMAIL_FAKE the
// reference (emailfake_smtp_test.go) with its break.
func newSMTPSender(cfg email.SMTPConfig) (email.Sender, error) {
	if brk, ok := os.LookupEnv("ARGON_TEST_EMAIL_FAKE"); ok {
		return newRefSMTP(cfg, brk)
	}
	s, err := email.NewSMTP(cfg)
	if err != nil {
		return nil, err // never a typed nil inside the interface
	}
	return s, nil
}

func smtpSenderFor(t *testing.T, cfg email.SMTPConfig) email.Sender {
	t.Helper()
	s, err := newSMTPSender(cfg)
	if err != nil {
		t.Fatalf("NOT BUILT — the SMTP sender refused a complete configuration: %v", err)
	}
	return s
}

func smtpMessage() email.Message {
	return email.Message{To: smtpTo, Subject: smtpSubject, Text: smtpText}
}

// readBody: the message's text, its transfer encoding undone.
func readBody(t *testing.T, raw string) (*mail.Message, string) {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("UNREADABLE — the message the server received is not a mail message (%v): %q", err, raw)
	}
	var body io.Reader = m.Body
	if strings.EqualFold(m.Header.Get("Content-Transfer-Encoding"), "quoted-printable") {
		body = quotedprintable.NewReader(m.Body)
	}
	b, _ := io.ReadAll(body)
	return m, string(b)
}

func TestSmtp01_ASentMessageWentUnderTLSFromTheConfiguredAddressAndCarriesItsId(t *testing.T) {
	f := newFakeSMTP(t, "ok")
	var logs bytes.Buffer
	id, err := smtpSenderFor(t, f.config(&logs)).Send(context.Background(), smtpMessage())
	got := f.snapshot()
	if err != nil {
		t.Fatalf("NOT SENT — a server that took the message: %v (server saw auth=%v from=%q rcpt=%q)", err, got.authed, got.mailFrom, got.rcpt)
	}
	if !got.authed || got.authClear || !got.dataOverTL {
		t.Fatalf("WRONG — logged in %v, a login in clear %v, the message under TLS %v; want a login, under TLS, and the message under TLS", got.authed, got.authClear, got.dataOverTL)
	}
	if got.mailFrom != smtpFrom || got.rcpt != smtpTo {
		t.Fatalf("WRONG ENVELOPE — MAIL FROM %q, RCPT TO %q; want %q and %q", got.mailFrom, got.rcpt, smtpFrom, smtpTo)
	}
	m, body := readBody(t, got.data)
	from, ferr := mail.ParseAddress(m.Header.Get("From"))
	to, terr := mail.ParseAddress(m.Header.Get("To"))
	if ferr != nil || terr != nil || from.Address != smtpFrom || to.Address != smtpTo {
		t.Fatalf("WRONG HEADERS — From %q, To %q; want %s and %s", m.Header.Get("From"), m.Header.Get("To"), smtpFrom, smtpTo)
	}
	if dec, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject")); dec != smtpSubject {
		t.Fatalf("WRONG SUBJECT — %q; want %q", m.Header.Get("Subject"), smtpSubject)
	}
	if !strings.Contains(body, smtpCode) || !strings.Contains(body, "good for 72 hours") {
		t.Fatalf("WRONG BODY — the code is not in the text the server received: %q", body)
	}
	if id == "" || m.Header.Get("Message-ID") != "<"+id+">" {
		t.Fatalf("UNTRACEABLE — the id answered is %q, the message's Message-ID is %q; want the same id", id, m.Header.Get("Message-ID"))
	}
	if !strings.Contains(logs.String(), id) {
		t.Fatalf("UNTRACEABLE — the log for a sent message lacks its id: %q", logs.String())
	}
}

// No STARTTLS offered: nothing is sent, the password least of all.
func TestSmtp02_NoTLSOfferedNothingSentThePasswordLeastOfAll(t *testing.T) {
	f := newFakeSMTP(t, "no_starttls")
	var logs bytes.Buffer
	_, err := smtpSenderFor(t, f.config(&logs)).Send(context.Background(), smtpMessage())
	got := f.snapshot()
	if got.conns == 0 {
		t.Fatalf("NOT TRIED — the sender never connected; this test needs it to meet a server without TLS")
	}
	if err == nil || got.authSeen || got.data != "" {
		t.Fatalf("SENT IN CLEAR — a server offering no STARTTLS: err %v, a login was sent %v, a message was sent %v; want an error, and neither", err, got.authSeen, got.data != "")
	}
	if !strings.Contains(strings.ToUpper(err.Error()), "TLS") {
		t.Fatalf("UNSAID — the error for a server without TLS does not say so: %v", err)
	}
}

func TestSmtp03_ARefusedLoginIsAnErrorAndNoMessageGoes(t *testing.T) {
	f := newFakeSMTP(t, "auth_refused")
	var logs bytes.Buffer
	_, err := smtpSenderFor(t, f.config(&logs)).Send(context.Background(), smtpMessage())
	got := f.snapshot()
	if err == nil || got.data != "" || !got.authSeen {
		t.Fatalf("TAKEN AS SENT — a refused login: err %v, a message sent %v, a login tried %v; want an error, no message", err, got.data != "", got.authSeen)
	}
	if !strings.Contains(err.Error(), "535") {
		t.Fatalf("UNSAID — the error for a refused login lacks the server's words (535): %v", err)
	}
}

// A refused recipient is an error; the server's words are kept (the code
// 550) but the recipient's full address, which servers echo, is not.
func TestSmtp04_ARefusedRecipientIsAnErrorNamingTheDomainOnly(t *testing.T) {
	f := newFakeSMTP(t, "rcpt_refused")
	var logs bytes.Buffer
	_, err := smtpSenderFor(t, f.config(&logs)).Send(context.Background(), smtpMessage())
	got := f.snapshot()
	if err == nil || got.data != "" {
		t.Fatalf("TAKEN AS SENT — a refused recipient: err %v, a message sent %v; want an error and no message", err, got.data != "")
	}
	if !strings.Contains(err.Error(), "550") {
		t.Fatalf("UNSAID — the error for a refused recipient lacks the server's code (550): %v", err)
	}
	local := smtpTo[:strings.Index(smtpTo, "@")]
	if strings.Contains(err.Error(), local) || strings.Contains(logs.String(), local) {
		t.Fatalf("NAMED — the recipient's full address is in the error or the log (it is stored as the provider's words): %v / %q", err, logs.String())
	}
}

// One address; anything that could add a header or a recipient is refused
// before any connection.
func TestSmtp05_AnAddressThatCouldInjectIsRefusedBeforeConnecting(t *testing.T) {
	f := newFakeSMTP(t, "ok")
	var logs bytes.Buffer
	s := smtpSenderFor(t, f.config(&logs))
	for _, to := range []string{"a@example.org\r\nBcc: x@example.net", "a@example.org, x@example.net", "a@example.org\nBcc: x@example.net", "not-an-address"} {
		if _, err := s.Send(context.Background(), email.Message{To: to, Subject: smtpSubject, Text: smtpText}); err == nil {
			t.Fatalf("SENT — to %q; want refused", to)
		}
	}
	if got := f.snapshot(); got.conns != 0 {
		t.Fatalf("CONNECTED — %d connections for addresses refused before sending; want none", got.conns)
	}
}

// NEVER LOGGED: the password, the code and the recipient's full address, in
// every outcome.
func TestSmtp06_ThePasswordTheCodeAndTheAddressAreNeverLogged(t *testing.T) {
	for _, mode := range []string{"ok", "no_starttls", "auth_refused", "rcpt_refused", "silent"} {
		f := newFakeSMTP(t, mode)
		var logs bytes.Buffer
		smtpSenderFor(t, f.config(&logs)).Send(context.Background(), smtpMessage())
		out := logs.String()
		if out == "" {
			t.Fatalf("SILENT — nothing logged for a send (%s); want a line naming the outcome", mode)
		}
		for what, secret := range map[string]string{"the password": smtpPassword, "the code": smtpCode,
			"the recipient's address": smtpTo[:strings.Index(smtpTo, "@")], "the text": "good for 72 hours"} {
			if strings.Contains(out, secret) {
				t.Fatalf("LOGGED — %s appears in the log (%s): %q", what, mode, out)
			}
		}
	}
}

func TestSmtp07_AnIncompleteConfigurationIsNoSender(t *testing.T) {
	full := email.SMTPConfig{Host: "smtp.example.com", Port: 587, Username: smtpUser, Password: smtpPassword, From: smtpFrom}
	cases := map[string]func(c *email.SMTPConfig){
		"no host":                    func(c *email.SMTPConfig) { c.Host = "" },
		"no port":                    func(c *email.SMTPConfig) { c.Port = 0 },
		"no username":                func(c *email.SMTPConfig) { c.Username = "" },
		"no password":                func(c *email.SMTPConfig) { c.Password = "" },
		"no From":                    func(c *email.SMTPConfig) { c.From = "" },
		"a From of two addresses":    func(c *email.SMTPConfig) { c.From = "a@example.com, b@example.com" },
		"a From with a display name": func(c *email.SMTPConfig) { c.From = "Argon <a@example.com>" },
		"port 465 (TLS first)":       func(c *email.SMTPConfig) { c.Port = 465 },
	}
	for what, change := range cases {
		c := full
		change(&c)
		if s, err := newSMTPSender(c); err == nil || s != nil {
			t.Fatalf("STARTED — an SMTP sender with %s; it must refuse", what)
		}
	}
	if s, err := newSMTPSender(full); err != nil || s == nil {
		t.Fatalf("REFUSED — a complete configuration: %v", err)
	}
	c := full
	c.Port = 465
	if _, err := newSMTPSender(c); err == nil || !strings.Contains(err.Error(), "587") {
		t.Fatalf("UNSAID — port 465 refused without saying to use 587: %v", err)
	}
}

// A server that takes the connection and never answers: the send fails
// within the configured time, it does not hang the request.
func TestSmtp08_ASilentServerFailsInTimeNeverHangs(t *testing.T) {
	f := newFakeSMTP(t, "silent")
	var logs bytes.Buffer
	s := smtpSenderFor(t, f.config(&logs))
	done := make(chan error, 1)
	start := time.Now()
	go func() { _, err := s.Send(context.Background(), smtpMessage()); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("TAKEN AS SENT — a server that never answered")
		}
		if el := time.Since(start); el > 2*time.Second {
			t.Fatalf("SLOW — %s to give up on a silent server, with a 700ms timeout", el)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("HUNG — no answer 2s into a send with a 700ms timeout, to a server that never greets")
	}
}

