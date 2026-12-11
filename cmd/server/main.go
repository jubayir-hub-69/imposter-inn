package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"imposter-inn/internal/chain"
	"imposter-inn/internal/config"
	"imposter-inn/internal/content"
	"imposter-inn/internal/engine"
	"imposter-inn/internal/store"
)

func main() {
	envFile := flag.String("env", ".env", "path to optional .env file")
	fakeMatch := flag.Bool("fake-match", false, "run one scripted fake-agent match on the configured Gno chain and exit")
	mode := flag.String("mode", engine.ModeKnowing, "match mode for --fake-match (knowing or chaos)")
	realmOverride := flag.String("realm", "", "optional GNO_REALM_PATH override")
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

	logger.Info("orchestrator core ready (HTTP/SSE server wired in Phase 3)", "realm", cfg.GnoRealmPath, "chain_id", cfg.GnoChainID)
}
