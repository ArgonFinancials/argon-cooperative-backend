// Command api is the Argon backend.
//
// Read /LEDGER_CONTRACT.md before changing anything in internal/ledger or
// migrations/. The constraints there are Tier 1: a human writes the failing
// acceptance test before any of them is implemented.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/argon/backend/internal/api"
	"github.com/argon/backend/internal/auth"
	"github.com/argon/backend/internal/config"
	"github.com/argon/backend/internal/db"
	"github.com/argon/backend/internal/email"
	"github.com/argon/backend/internal/seal"
)

func main() {
	// The operator's one-shot (deploy/47-founding-officer.sh): a fresh
	// enrolment code and its digest under the server's AUTH_CODE_KEY, the
	// slip's text and the digest on one line. Nothing is stored or logged
	// here; the script stores the digest and shows the text once.
	if len(os.Args) == 2 && os.Args[1] == "enrolment-code" {
		key, err := hex.DecodeString(os.Getenv("AUTH_CODE_KEY"))
		if err != nil || len(key) < 32 {
			fmt.Fprintln(os.Stderr, "enrolment-code: AUTH_CODE_KEY must be set, at least 32 bytes as hex")
			os.Exit(2)
		}
		text, digest := auth.DrawEnrolmentCode(key)
		fmt.Println(text, digest)
		return
	}

	// The operator's one-shot (deploy/49-demo-society.sh, 0035): a demo
	// person's PIN and its hash. A PIN on stdin is checked by the same rule
	// as any new PIN; none (an empty line) draws one that passes. Prints the
	// PIN and the hash on one line; nothing is stored or logged here.
	// The operator's one-time step (0055): the key pair a member's BVN is
	// sealed with. Printed once: the public half for the API, the private
	// half for the wallet worker only.
	if len(os.Args) == 2 && os.Args[1] == "seal-keygen" {
		os.Exit(runSealKeygen())
	}
	if len(os.Args) >= 2 && os.Args[1] == "demo-pin" {
		os.Exit(runDemoPIN(os.Args[2:]))
	}

	// The operator's one-shot (deploy/48-society-vfd-account.sh): VFD's own
	// answer for a society's account, never the operator's typing.
	if len(os.Args) >= 2 && os.Args[1] == "vfd-account-lookup" {
		os.Exit(runVFDLookup(os.Args[2:]))
	}

	// The operator's one-shot (deploy/44-staff.sh code, 0050): a staff
	// account's enrolment code, emailed; the code on stdin, never an argument.
	if len(os.Args) == 2 && os.Args[1] == "staff-code-email" {
		os.Exit(runStaffCodeEmail())
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	// The wallet worker (stage 3): its own process, as argon_wallet. Sends the
	// transfers the last signature authorised and asks VFD what happened.
	if len(os.Args) == 2 && os.Args[1] == "wallet-worker" {
		os.Exit(runWallet(log))
	}

	cfg, err := config.Load()
	if err != nil {
		log.Error("configuration", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("database", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	// Every route comes from api/openapi.yaml through the generated router; a
	// path that is not in the spec does not exist.
	deps := api.Deps{DB: pool, Log: log, AllowedOrigins: api.ParseOrigins(cfg.AllowedOrigins), CSRFKey: cfg.CSRFKey,
		VFDWebhook: api.Webhook{Mode: cfg.VFDWebhook, Secret: cfg.VFDWebhookSecret},
		// The host's backup gate, mounted read-only (founding in the app, 0051).
		GateFile: api.DefaultGateFile}
	log.Info("VFD's notifications", "mode", cfg.VFDWebhook)
	// A member's BVN, sealed for the wallet worker (0055): with its public key
	// only. None: asking for an account answers 503 opening_unavailable.
	if cfg.SealPublicKey != "" {
		sl, err := seal.NewSealer(cfg.SealPublicKey)
		if err != nil {
			log.Error("ARGON_SEAL_PUBLIC_KEY", "err", err)
			os.Exit(1)
		}
		deps.Sealer = &sl
	}
	log.Info("account opening from the app", "on", deps.Sealer != nil)
	// Officers' enrolment codes by email (0034): SES with the instance's role,
	// or off (the slip still works; issuing by email answers 503).
	// Or smtp (2026-12-03): the mail account the wallet's kind of sender uses.
	switch cfg.Email {
	case "ses":
		sender, err := email.NewSES(ctx, cfg.AWSRegion, cfg.EmailFrom, log)
		if err != nil {
			log.Error("email sender", "err", err)
			os.Exit(1)
		}
		deps.Email = sender
	case "smtp":
		sender, err := email.NewSMTP(email.SMTPConfig{Host: cfg.MailHost, Port: cfg.MailPort,
			Username: cfg.MailUsername, Password: cfg.MailPassword, From: cfg.EmailFrom, Log: log})
		if err != nil {
			log.Error("email sender", "err", err)
			os.Exit(1)
		}
		deps.Email = sender
	}
	log.Info("officers' enrolment email", "mode", cfg.Email)
	if len(deps.AllowedOrigins) == 0 {
		log.Info("no browser origin may call this API (ARGON_ALLOWED_ORIGINS is empty: closed by default)")
	} else {
		log.Info("browser origins allowed", "origins", deps.AllowedOrigins)
	}
	if cfg.AuthDatabaseURL == "" {
		// Deliberate: sign-in and the PIN step-up answer 503 until the auth
		// service has its own argon_auth connection (AUTH_DATABASE_URL).
		log.Warn("auth service not configured: sign-in and the PIN step-up answer 503, and imports cannot be authorised",
			"needs", "AUTH_DATABASE_URL and AUTH_CODE_KEY")
	} else {
		authPool, err := db.Open(ctx, cfg.AuthDatabaseURL) // as argon_auth: the only role that writes auth state
		if err != nil {
			log.Error("auth database", "err", err)
			os.Exit(1)
		}
		defer authPool.Close()
		// The code sender is chosen, never defaulted (ARGON_SMS). refusing: every
		// send is refused loudly and a new device is routed to an officer.
		// Known devices and the step-up need no SMS.
		var sms auth.SMS = auth.UnavailableSMS{Log: log}
		if cfg.SMS == "termii" {
			if sms, err = auth.NewTermii(auth.TermiiConfig{URL: cfg.TermiiURL, APIKey: cfg.TermiiAPIKey, SenderID: cfg.TermiiSenderID, Log: log}); err != nil {
				log.Error("sms sender", "err", err)
				os.Exit(1)
			}
		}
		svc, err := auth.New(auth.Deps{
			DB:      authPool,
			SMS:     sms,
			Notify:  auth.LogNotifier{Log: log},
			CodeKey: cfg.AuthCodeKey,
			Argon:   auth.ServerArgon,
			Email:   deps.Email, // staff accounts' new-device codes (0050); nil when ARGON_EMAIL=off
		})
		if err != nil {
			log.Error("auth service", "err", err)
			os.Exit(1)
		}
		if cfg.SMS == "termii" {
			log.Info("sign-in codes are sent through Termii", "sender_id", cfg.TermiiSenderID)
		} else {
			log.Warn("sign-in runs with the REFUSING SMS sender (ARGON_SMS=refusing): new devices are routed to an officer")
		}
		deps.Auth = svc
		// A changed number's OLD phone is told through the same sender (0045).
		// Refusing: none, and each notice is recorded as no_sender.
		if cfg.SMS == "termii" {
			deps.SMS = sms
		}
	}
	h, err := api.NewServer(deps)
	if err != nil {
		log.Error("api", "err", err)
		os.Exit(1)
	}
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.RealIP, middleware.Recoverer)
	r.Mount("/", h)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Info("listening", "port", cfg.Port, "env", cfg.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
