package main

import (
	"context"
	"log/slog"
	"os/signal"
	"syscall"
	"time"

	"github.com/argon/backend/internal/auth"
	"github.com/argon/backend/internal/config"
	"github.com/argon/backend/internal/db"
	"github.com/argon/backend/internal/seal"
	"github.com/argon/backend/internal/vfd"
	"github.com/argon/backend/internal/wallet"
)

// runWallet: one tick at a time, until told to stop. A tick that fails is
// logged with its error and the next one runs: every record a tick writes is
// its own transaction, so a failure part-way leaves what was written true
// and the rest for the next tick.
func runWallet(log *slog.Logger) int {
	cfg, err := config.LoadWallet()
	if err != nil {
		log.Error("wallet configuration", "err", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("wallet database", "err", err)
		return 1
	}
	defer pool.Close()
	client, err := vfd.New(vfd.Config{BaseURL: cfg.VFDBaseURL, AccessToken: cfg.VFDToken, ProxyKey: cfg.VFDProxyKey, Log: log})
	if err != nil {
		log.Error("vfd client", "err", err)
		return 1
	}
	wc := wallet.Config{DB: pool, VFD: client, Log: log}
	// A member's sealed BVN, opened here alone (0055). None: no account is
	// opened, and the API's requests wait.
	if cfg.SealPrivateKey != "" {
		o, err := seal.NewOpener(cfg.SealPrivateKey)
		if err != nil {
			log.Error("ARGON_SEAL_PRIVATE_KEY", "err", err)
			return 1
		}
		wc.Opener = &o
	}
	log.Info("opening members' accounts", "on", wc.Opener != nil)
	// Members told of their money by SMS (0058). refusing: no sender, and
	// every notice is recorded no_sender.
	if cfg.SMS == "termii" {
		sms, err := auth.NewTermii(auth.TermiiConfig{URL: cfg.TermiiURL, APIKey: cfg.TermiiAPIKey, SenderID: cfg.TermiiSenderID, Log: log})
		if err != nil {
			log.Error("the money SMS sender", "err", err)
			return 1
		}
		wc.SMS = sms
	}
	log.Info("telling members of their money by SMS", "on", wc.SMS != nil)
	w, err := wallet.New(wc)
	if err != nil {
		log.Error("wallet", "err", err)
		return 1
	}
	log.Info("wallet worker running", "tick", cfg.Tick.String())
	t := time.NewTicker(cfg.Tick)
	defer t.Stop()
	for {
		// VFD's list of banks, when the one kept is a day old (0046).
		if n, err := w.RefreshBanks(ctx); err != nil {
			log.Error("the bank list could not be taken; the next tick tries again", "err", err)
		} else if n > 0 {
			log.Info("VFD's bank list taken", "banks", n)
		}
		r, err := w.Tick(ctx)
		if err != nil {
			log.Error("wallet tick failed; the next tick tries again", "err", err)
		} else if r != (wallet.Round{}) {
			log.Info("wallet tick", "sent", r.Sent, "asked", r.Asked, "paid", r.Paid, "failed", r.Failed, "waiting", r.Waiting, "opened", r.Opened, "not_opened", r.OpenRefused, "told", r.Told, "untold", r.Untold)
		}
		select {
		case <-ctx.Done():
			log.Info("wallet worker stopping")
			return 0
		case <-t.C:
		}
	}
}
