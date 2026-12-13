package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"imposter-inn/internal/api"
	"imposter-inn/internal/config"
	"imposter-inn/internal/content"
	"imposter-inn/internal/engine"
	"imposter-inn/internal/llm"
	"imposter-inn/internal/store"
	webassets "imposter-inn/web"
)

func main() {
	envFile := flag.String("env", ".env", "path to optional .env file")
	realmOverride := flag.String("realm", "", "optional GNO_REALM_PATH override")
	webDir := flag.String("web-dir", "./web/dist", "directory of built static web assets (ignored when built with -tags embedweb)")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load(*envFile)
	if err != nil {
		logger.Error("failed to load config", "err", err)
		os.Exit(1)
	}
	if *realmOverride != "" {
		cfg.GnoRealmPath = *realmOverride
	}

	bundle, err := content.Load()
	if err != nil {
		logger.Error("failed to load embedded content", "err", err)
		os.Exit(1)
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		logger.Error("failed to open sqlite store", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	if aborted, err := st.MarkInterruptedAborted(context.Background()); err == nil && aborted > 0 {
		logger.Warn("marked interrupted running matches as aborted", "count", aborted)
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()

	chainProxy := newLiveChainProxy(cfg, logger)
	chainProxy.StartConnect(bgCtx, 6*time.Second, 15*time.Second)

	llmClient := llm.NewClient(cfg, st, logger)
	if savedProv, err := st.GetSetting(context.Background(), "house_provider"); err == nil && (savedProv == "groq" || savedProv == "openrouter") {
		_ = llmClient.SetHouseProvider(savedProv)
		logger.Info("restored saved house provider setting", "house_provider", savedProv)
	}

	// Validate OpenRouter house slugs & populate pricing on startup (best-effort in background; never blocks server boot).
	go func() {
		vctx, vcancel := context.WithTimeout(bgCtx, 10*time.Second)
		defer vcancel()
		missing, verr := llmClient.ValidateRosterSlugs(vctx, bundle.HouseModelsForProvider("openrouter"))
		if verr != nil {
			logger.Warn("could not validate openrouter house slugs against live catalog at startup", "err", verr)
		} else if len(missing) > 0 {
			logger.Warn("some openrouter house slugs were not found in live catalog", "missing", missing)
		} else {
			logger.Info("openrouter house model slugs verified against live catalog")
		}
	}()
	if !llmClient.IsConfigured() {
		logger.Warn("active house provider API key is empty; house seats require configuring the active house API key, while 4-seat BYOK matches remain live", "house_provider", llmClient.HouseProvider())
	}

	eng := engine.New(
		bundle,
		chainProxy,
		st,
		llmClient,
		cfg.MaxLLMCallsPerMatch,
		time.Duration(cfg.MatchWallClockLimitSec)*time.Second,
		logger,
	)

	apiSrv := api.NewServer(api.ServerOptions{
		Config:     cfg,
		Bundle:     bundle,
		Store:      st,
		Engine:     eng,
		ChainQuery: chainProxy,
		LLMControl: llmClient,
		WebFS:      webassets.DistFS(*webDir),
		LLMReady:   llmClient.IsConfigured(),
		Logger:     logger,
	})

	addr := fmt.Sprintf(":%d", cfg.Port)
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0, // Required for long-lived SSE streams
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		logger.Info("imposter inn HTTP server listening",
			"addr", addr,
			"chain_id", cfg.GnoChainID,
			"realm", cfg.GnoRealmPath,
			"chain_ready", chainProxy.Ready(),
			"house_provider", llmClient.HouseProvider(),
			"house_key_configured", llmClient.IsConfigured(),
		)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "err", err)
			os.Exit(1)
		}
	}()

	<-sigCh
	logger.Info("shutting down imposter inn HTTP server")
	bgCancel()
	apiSrv.Shutdown()
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutCtx)
}
