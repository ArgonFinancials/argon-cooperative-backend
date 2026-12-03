//go:build tier1

// THE MUTATION VEHICLE FOR THE SMTP SENDER — test code, NOT the sender. A
// reference implementation of what tier1_email_smtp_test.go pins, breakable
// one named way per run (ARGON_TEST_EMAIL_FAKE=<break>):
//
//	starttls_optional     no STARTTLS offered, it logs in and sends in clear anyway
//	auth_skipped          never logs in (the server refuses MAIL; nothing goes)
//	id_unmatched          hands back an id the message does not carry
//	from_is_username      From is the login name, not the configured address
//	to_unchecked          the recipient is not checked before connecting
//	log_password          the account logged at each send, password included
//	log_recipient         the recipient's full address logged
//	password_optional     a sender built with no password
//	port_465_allowed      port 465 accepted (it would hang on a TLS-first server)
//	no_timeout            no deadline on the connection: a silent server hangs the send
//	rcpt_refusal_ignored  a refused recipient is carried on past, the message sent anyway
//	refusal_unredacted    the server's refusal kept as written, the address in it
//	helo_from_domain      greets as the From domain: the real server refused it (550 Bad HELO, 2026-12-03)
//	login_words_lost     a refused login reported without the server's words (535: a wrong password looks like an outage)
package tier1

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/smtp"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/argon/backend/internal/email"
)

var refOneAddress = regexp.MustCompile(`^[^@\s,;<>]+@[^@\s,;<>]+\.[^@\s,;<>.]+$`)

type refSMTP struct {
	c   email.SMTPConfig
	brk string
	log *slog.Logger
}

func newRefSMTP(c email.SMTPConfig, brk string) (email.Sender, error) {
	if c.Host == "" || c.Port <= 0 || c.Username == "" || (c.Password == "" && brk != "password_optional") {
		return nil, errors.New("smtp: host, port, username and password are all required")
	}
	if c.Port == 465 && brk != "port_465_allowed" {
		return nil, errors.New("smtp: port 465 is TLS-first: use 587")
	}
	if !refOneAddress.MatchString(c.From) {
		return nil, errors.New("smtp: From must be one bare address")
	}
	if c.Timeout == 0 {
		c.Timeout = 20 * time.Second
	}
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	return &refSMTP{c: c, brk: brk, log: log}, nil
}

func (r *refSMTP) Send(ctx context.Context, m email.Message) (string, error) {
	if r.brk == "log_password" {
		r.log.DebugContext(ctx, "smtp send", "account", fmt.Sprintf("%+v", r.c))
	}
	if r.brk == "log_recipient" {
		r.log.InfoContext(ctx, "smtp send", "to", m.To)
	}
	if r.brk != "to_unchecked" && !refOneAddress.MatchString(m.To) {
		return "", errors.New("smtp: not one address")
	}
	dom := m.To[strings.LastIndex(m.To, "@")+1:]
	id, err := r.once(ctx, m)
	if err != nil {
		if r.brk != "refusal_unredacted" {
			err = errors.New(strings.ReplaceAll(err.Error(), m.To, email.Masked(m.To)))
		}
		r.log.ErrorContext(ctx, "email not sent", "to_domain", dom, "err", err.Error())
		return "", err
	}
	r.log.InfoContext(ctx, "email sent", "to_domain", dom, "provider_id", id)
	return id, nil
}

func (r *refSMTP) once(ctx context.Context, m email.Message) (string, error) {
	d := net.Dialer{}
	if r.brk != "no_timeout" {
		d.Deadline = time.Now().Add(r.c.Timeout)
	}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(r.c.Host, strconv.Itoa(r.c.Port)))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if r.brk != "no_timeout" {
		conn.SetDeadline(time.Now().Add(r.c.Timeout))
	}
	c, err := smtp.NewClient(conn, r.c.Host)
	if err != nil {
		return "", err
	}
	defer c.Close()
	helo := "localhost"
	if r.brk == "helo_from_domain" {
		helo = r.c.From[strings.LastIndex(r.c.From, "@")+1:]
	}
	if err := c.Hello(helo); err != nil {
		return "", err
	}
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: r.c.Host, RootCAs: r.c.RootCAs}); err != nil {
			return "", err
		}
	} else if r.brk != "starttls_optional" {
		return "", errors.New("no STARTTLS offered: not sending")
	}
	if r.brk != "auth_skipped" {
		if err := c.Auth(smtp.PlainAuth("", r.c.Username, r.c.Password, r.c.Host)); err != nil {
			if r.brk == "login_words_lost" {
				return "", errors.New("could not send the email")
			}
			return "", err
		}
	}
	from := r.c.From
	if r.brk == "from_is_username" {
		from = r.c.Username
	}
	if err := c.Mail(from); err != nil {
		return "", err
	}
	if err := c.Rcpt(m.To); err != nil && r.brk != "rcpt_refusal_ignored" {
		return "", err
	}
	id := fmt.Sprintf("ref%d@example.com", time.Now().UnixNano())
	hdrID := id
	if r.brk == "id_unmatched" {
		hdrID = "other" + id
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: <%s>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=\"utf-8\"\r\n\r\n%s\r\n",
		from, m.To, m.Subject, hdrID, strings.ReplaceAll(m.Text, "\n", "\r\n"))
	w, err := c.Data()
	if err != nil {
		return "", err
	}
	if _, err := w.Write(b.Bytes()); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	c.Quit()
	return id, nil
}
