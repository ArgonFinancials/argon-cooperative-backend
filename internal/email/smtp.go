package email

// The SMTP sender (2026-12-03): codes by email through an ordinary SMTP mail
// account, the same kind the wallet sends with (MAIL_HOST, MAIL_PORT,
// MAIL_USERNAME, MAIL_PASSWORD). STARTTLS only, required: the password never
// crosses the wire in clear. Tests: test/tier1/tier1_email_smtp_test.go.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// SMTPConfig: the mail account. RootCAs is nil in production (the system's
// roots); the tests trust their fake server's certificate through it.
type SMTPConfig struct {
	Host               string
	Port               int
	Username, Password string
	From               string // one bare address
	Timeout            time.Duration
	RootCAs            *x509.CertPool
	Log                *slog.Logger
}

type SMTP struct {
	c   SMTPConfig
	log *slog.Logger
}

// NewSMTP refuses an incomplete account, and port 465: that port speaks TLS
// before SMTP, and this sender speaks STARTTLS (587).
func NewSMTP(c SMTPConfig) (*SMTP, error) {
	switch {
	case c.Host == "" || c.Port <= 0 || c.Username == "" || c.Password == "":
		return nil, errors.New("email: SMTP needs MAIL_HOST, MAIL_PORT, MAIL_USERNAME and MAIL_PASSWORD")
	case c.Port == 465:
		return nil, errors.New("email: MAIL_PORT 465 is TLS-first, which this sender does not speak: use 587 (STARTTLS) on the same server")
	case !oneAddress.MatchString(c.From):
		return nil, errors.New("email: EMAIL_FROM must be one bare address (no display name)")
	}
	if c.Timeout == 0 {
		c.Timeout = 20 * time.Second
	}
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	return &SMTP{c: c, log: log}, nil
}

func (s *SMTP) Send(ctx context.Context, m Message) (string, error) {
	if !oneAddress.MatchString(m.To) {
		return "", errors.New("email: not one address")
	}
	domain := m.To[strings.LastIndex(m.To, "@")+1:]
	id, err := s.send(ctx, m)
	if err != nil {
		// Servers echo the recipient back in their refusals: name its domain only.
		err = errors.New(strings.ReplaceAll(err.Error(), m.To, Masked(m.To)))
		s.log.ErrorContext(ctx, "email not sent", "to_domain", domain, "err", err.Error())
		return "", fmt.Errorf("email: SMTP: %w", err)
	}
	s.log.InfoContext(ctx, "email sent", "to_domain", domain, "provider_id", id)
	return id, nil
}

func (s *SMTP) send(ctx context.Context, m Message) (string, error) {
	deadline := time.Now().Add(s.c.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	addr := net.JoinHostPort(s.c.Host, strconv.Itoa(s.c.Port))
	conn, err := (&net.Dialer{Deadline: deadline}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", fmt.Errorf("connecting to %s: %w", addr, err)
	}
	defer conn.Close()
	conn.SetDeadline(deadline) // every read and write after, TLS included
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	c, err := smtp.NewClient(conn, s.c.Host)
	if err != nil {
		return "", fmt.Errorf("the server's greeting: %w", err)
	}
	defer c.Close()
	// "localhost", as the wallet's mail library says. Never the From domain:
	// a server refuses an outside machine naming itself as the server's own
	// domain (550 "Bad HELO - Host impersonating domain name", 2026-12-03).
	if err := c.Hello("localhost"); err != nil {
		return "", fmt.Errorf("EHLO: %w", err)
	}
	if ok, _ := c.Extension("STARTTLS"); !ok {
		return "", errors.New("the server offers no STARTTLS: nothing sent, the password is never sent without TLS")
	}
	if err := c.StartTLS(&tls.Config{ServerName: s.c.Host, RootCAs: s.c.RootCAs, MinVersion: tls.VersionTLS12}); err != nil {
		return "", fmt.Errorf("STARTTLS: %w", err)
	}
	if err := c.Auth(smtp.PlainAuth("", s.c.Username, s.c.Password, s.c.Host)); err != nil {
		return "", fmt.Errorf("login: %w", err)
	}
	if err := c.Mail(s.c.From); err != nil {
		return "", fmt.Errorf("MAIL FROM: %w", err)
	}
	if err := c.Rcpt(m.To); err != nil {
		return "", fmt.Errorf("RCPT TO: %w", err)
	}
	id, msg, err := s.compose(m)
	if err != nil {
		return "", err
	}
	w, err := c.Data()
	if err != nil {
		return "", fmt.Errorf("DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return "", fmt.Errorf("writing the message: %w", err)
	}
	if err := w.Close(); err != nil { // the server's answer to the message: 250 is "taken"
		return "", fmt.Errorf("the message: %w", err)
	}
	c.Quit() // taken already; a lost goodbye is not a lost message
	return id, nil
}

// compose: the message, plain text, UTF-8, quoted-printable, with a
// Message-ID of our own making that is the id handed back.
func (s *SMTP) compose(m Message) (string, []byte, error) {
	r := make([]byte, 16)
	if _, err := rand.Read(r); err != nil {
		return "", nil, fmt.Errorf("a message id: %w", err)
	}
	id := hex.EncodeToString(r) + "@" + s.c.From[strings.LastIndex(s.c.From, "@")+1:]
	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", s.c.From}, {"To", m.To},
		{"Subject", mime.QEncoding.Encode("utf-8", m.Subject)},
		{"Date", time.Now().Format(time.RFC1123Z)}, {"Message-ID", "<" + id + ">"},
		{"MIME-Version", "1.0"}, {"Content-Type", `text/plain; charset="utf-8"`},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		if strings.ContainsAny(h[1], "\r\n") {
			return "", nil, fmt.Errorf("the %s header would break a line", h[0])
		}
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	if _, err := qp.Write([]byte(strings.ReplaceAll(m.Text, "\r\n", "\n"))); err != nil {
		return "", nil, err
	}
	if err := qp.Close(); err != nil {
		return "", nil, err
	}
	return id, b.Bytes(), nil
}
