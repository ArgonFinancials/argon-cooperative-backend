package main

// The operator's one-shot (deploy/44-staff.sh code, 0050): a staff account's
// enrolment code, emailed to the account's own address. The code arrives on
// stdin (never an argument, so never in ps or a shell's history); the
// address is STAFF_EMAIL_TO; the sender is the API's own (ARGON_EMAIL: smtp
// with the MAIL_* account, or SES in AWS_REGION; EMAIL_FROM either way).
// Prints the message id on success. Nothing is stored here: the
// script records the send, as the API records a member's.
//
//	echo CODE | STAFF_EMAIL_TO=a@b.c EMAIL_FROM=... AWS_REGION=... argon-api staff-code-email
//	exit 0  sent (the message id on stdout)
//	exit 4  not sent (why on stderr)
//	exit 2  misuse: no code on stdin, no address, no sender configured

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/argon/backend/internal/email"
)

var enrolmentCodeShape = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}(-[0-9A-HJKMNP-TV-Z]{4}){3}$`)

func runStaffCodeEmail() int {
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	code := strings.TrimSpace(line)
	to := strings.TrimSpace(os.Getenv("STAFF_EMAIL_TO"))
	if !enrolmentCodeShape.MatchString(code) || to == "" {
		fmt.Fprintln(os.Stderr, "staff-code-email: an enrolment code on stdin, and STAFF_EMAIL_TO")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	var sender email.Sender
	var err error
	switch os.Getenv("ARGON_EMAIL") {
	case "ses":
		sender, err = email.NewSES(ctx, os.Getenv("AWS_REGION"), os.Getenv("EMAIL_FROM"), log)
	case "smtp": // the mail account (2026-12-03), as the API's own sender
		port, _ := strconv.Atoi(os.Getenv("MAIL_PORT"))
		var s *email.SMTP
		if s, err = email.NewSMTP(email.SMTPConfig{Host: os.Getenv("MAIL_HOST"), Port: port, Username: os.Getenv("MAIL_USERNAME"),
			Password: os.Getenv("MAIL_PASSWORD"), From: os.Getenv("EMAIL_FROM"), Log: log}); err == nil {
			sender = s
		}
	default:
		fmt.Fprintln(os.Stderr, "staff-code-email: ARGON_EMAIL is not smtp or ses on this server: no code can be emailed (deploy/README.md, email)")
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "staff-code-email:", err)
		return 2
	}
	id, err := sender.Send(ctx, email.Message{To: to, Subject: "Your Argon staff account",
		Text: "An Argon staff account has been made for you.\n\n" +
			"Your one-time code is " + code + ". It is good for 72 hours, once.\n\n" +
			"Sign in to Argon with this email address, this code, and a PIN you choose. Nobody from Argon will ever ask you for the code or your PIN.\n\n" +
			"If you were not expecting this, tell Argon today."})
	if err != nil {
		fmt.Fprintln(os.Stderr, "staff-code-email: not sent:", err)
		return 4
	}
	fmt.Println(id)
	return 0
}
