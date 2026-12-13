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
	"imposter-inn/internal/chain"
	"imposter-inn/internal/config"
	"imposter-inn/internal/content"
	"imposter-inn/internal/engine"
	"imposter-inn/internal/llm"
	"imposter-inn/internal/store"
	webassets "imposter-inn/web"
)

func main() {
	envFile := flag.String("env", ".env", "path to optional .env file")
	fakeMatch := flag.Bool("fake-match", false, "run one scripted fake-agent match on the configured Gno chain and exit")
	scriptedAgents := flag.Bool("scripted-agents", false, "run the HTTP server with deterministic scripted agents instead of live LLM API calls (for offline/pre-key E2E testing)")
	mode := flag.String("mode", engine.ModeKnowing, "match mode for --fake-match (knowing or chaos)")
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

	chainClient, err := chain.NewClient(context.Background(), cfg, logger)
	if err != nil {
		logger.Error("failed to initialize chain client", "err", err)
		os.Exit(1)
	}

	if *fakeMatch {
		start := time.Now()
		prov := engine.NewScriptedProvider()
		prov.TargetImposter = 2
		prov.CauseLeakSeat = 1

		eng := engine.New(
			bundle,
			chainClient,
			st,
			prov,
			cfg.MaxLLMCallsPerMatch,
			time.Duration(cfg.MatchWallClockLimitSec)*time.Second,
			logger,
		)

		seats := [4]string{
			bundle.Roster[0].ID,
			bundle.Roster[1].ID,
			bundle.Roster[2].ID,
			bundle.Roster[3].ID,
		}
		logger.Info("starting live scripted fake-agent match", "mode", *mode, "realm", cfg.GnoRealmPath)
		outcome, err := eng.RunMatch(context.Background(), engine.MatchRequest{
			Mode:             *mode,
			SeatAgentIDs:     seats,
			ForcedScenarioID: "landmark_eiffel_tower",
			ForcedImposter:   2,
		}, func(ev engine.Event) {
			if ev.Type == "phase_changed" || ev.Type == "match_created" || ev.Type == "settled" || ev.Type == "aborted" {
				logger.Info("match event", "seq", ev.Seq, "type", ev.Type, "t_ms", ev.T)
			}
		})
		if err != nil {
			logger.Error("fake-agent match failed", "err", err)
			os.Exit(1)
		}

		fmt.Printf("\n=== LIVE FAKE-AGENT MATCH SETTLED ON %s ===\n", cfg.GnoChainID)
		fmt.Printf("Match ID:      %s\n", outcome.MatchID)
		fmt.Printf("Table ID:      %d\n", outcome.TableID)
		fmt.Printf("Mode:          %s\n", outcome.Mode)
		fmt.Printf("Duration:      %s\n", time.Since(start).Round(time.Millisecond))
		fmt.Printf("Imposter Seat: %d\n", outcome.ImposterSeat)
		fmt.Printf("Accused Seat:  %d\n", outcome.Accused)
		fmt.Printf("Insiders Win:  %v\n", outcome.InsidersWin)
		fmt.Printf("Leakers:       %v\n", outcome.Leakers)
		fmt.Printf("Commit:        %s\n", outcome.Commit)
		fmt.Printf("Table URL:     %s\n", outcome.TableURL)
		fmt.Printf("Explorer URL:  %s\n", outcome.ExplorerURL)
		fmt.Printf("Total Events:  %d\n", len(outcome.Events))
		return
	}

	llmClient := llm.NewClient(cfg, st, logger)
	if savedProv, err := st.GetSetting(context.Background(), "house_provider"); err == nil && (savedProv == "groq" || savedProv == "openrouter") {
		_ = llmClient.SetHouseProvider(savedProv)
		logger.Info("restored saved house provider setting", "house_provider", savedProv)
	}
	var provider engine.AgentProvider = llmClient
	if *scriptedAgents {
		logger.Warn("running HTTP server with --scripted-agents provider (no external LLM calls)")
		sp := engine.NewScriptedProvider()
		sp.TargetImposter = 2
		sp.CauseLeakSeat = 1
		provider = sp
	} else {
		// Validate OpenRouter house slugs & populate pricing on startup (best-effort; never crashes if catalog unreachable).
		vctx, vcancel := context.WithTimeout(context.Background(), 10*time.Second)
		missing, verr := llmClient.ValidateRosterSlugs(vctx, bundle.HouseModelsForProvider("openrouter"))
		vcancel()
		if verr != nil {
			logger.Warn("could not validate openrouter house slugs against live catalog at startup", "err", verr)
		} else if len(missing) > 0 {
			logger.Warn("some openrouter house slugs were not found in live catalog", "missing", missing)
		} else {
			logger.Info("openrouter house model slugs verified against live catalog")
		}
		if !llmClient.IsConfigured() {
			logger.Warn("active house provider API key is empty; house deals will return replay fallback until configured (BYOK 4-seat matches still allowed)", "house_provider", llmClient.HouseProvider())
		}
	}

	eng := engine.New(
		bundle,
		chainClient,
		st,
		provider,
		cfg.MaxLLMCallsPerMatch,
		time.Duration(cfg.MatchWallClockLimitSec)*time.Second,
		logger,
	)

	apiSrv := api.NewServer(api.ServerOptions{
		Config:       cfg,
		Bundle:       bundle,
		Store:        st,
		Engine:       eng,
		ChainQuery:   chainClient,
		LLMControl:   llmClient,
		WebFS:        webassets.DistFS(*webDir),
		LLMReady:     llmClient.IsConfigured(),
		ScriptedMode: *scriptedAgents,
		Logger:       logger,
	})

	addr := fmt.Sprintf(":%d", cfg.Port)
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0, // Required for long-lived SSE streams
		IdleTimeout:       120 * time.Second,
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		logger.Info("imposter inn HTTP server listening",
			"addr", addr,
			"chain_id", cfg.GnoChainID,
			"realm", cfg.GnoRealmPath,
			"house_provider", llmClient.HouseProvider(),
			"llm_ready", llmClient.IsConfigured(),
			"scripted_mode", *scriptedAgents,
		)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "err", err)
			os.Exit(1)
		}
	}()

	<-sigCh
	logger.Info("shutting down imposter inn HTTP server")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutCtx)
}
