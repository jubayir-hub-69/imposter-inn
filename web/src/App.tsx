import { useCallback, useEffect, useState } from 'react';
import { HomeScreen } from './components/HomeScreen';
import { MatchScreen } from './components/MatchScreen';
import { LeaderboardScreen } from './components/LeaderboardScreen';
import { ReplaysScreen } from './components/ReplaysScreen';
import { AboutScreen } from './components/AboutScreen';
import { SettingsModal } from './components/SettingsModal';
import { SoundToggleIcon, TavernLanternSvg } from './components/art/PixelIcons';
import {
  DEFAULT_BYOK_PROVIDERS,
  DEFAULT_NARRATOR_LINES,
  EXPLORER_BASE_URL,
  HOUSE_MODELS_BY_PROVIDER,
  ONYX_CHAIN_ID,
  PERSONALITIES,
  REALM_URL,
} from './data/content';
import {
  createLiveMatch,
  fetchApiLeaderboard,
  fetchApiReplayDetail,
  fetchApiReplays,
  fetchApiRoster,
  fetchAppConfig,
  isFinishedReplayStatus,
  type ApiLeaderboardData,
  type ApiReplaySummary,
  type PublicAppConfig,
} from './engine/api';
import { tavernAudio } from './engine/sound';
import type {
  BYOKProviderMeta,
  HouseModelOption,
  HouseProviderId,
  MatchEvent,
  MatchMode,
  MatchStatus,
  PersonalityMeta,
  ScreenName,
  SeatSelection,
} from './engine/types';

function defaultHouseSeats(models: HouseModelOption[]): SeatSelection[] {
  return [0, 1, 2, 3].map((idx) => ({
    source: 'house',
    agentId: models[idx % models.length]?.id || '',
  }));
}

export function App() {
  const [screen, setScreen] = useState<ScreenName>('home');
  const [settingsOpen, setSettingsOpen] = useState(false);

  // Independent House Provider state (defaults to Groq; affects ONLY house seats, never BYOK!)
  const [houseProvider, setHouseProvider] = useState<HouseProviderId>('groq');
  const [houseProvidersReady, setHouseProvidersReady] = useState<Record<HouseProviderId, boolean>>({
    groq: false,
    openrouter: false,
  });
  const [houseModels, setHouseModels] = useState<HouseModelOption[]>(HOUSE_MODELS_BY_PROVIDER.groq);
  const [byokProviders, setByokProviders] = useState<BYOKProviderMeta[]>(DEFAULT_BYOK_PROVIDERS);
  const [personalities, setPersonalities] = useState<PersonalityMeta[]>(PERSONALITIES);
  const [narratorCatalog, setNarratorCatalog] =
    useState<Record<string, string[]>>(DEFAULT_NARRATOR_LINES);

  const [seats, setSeats] = useState<SeatSelection[]>(() =>
    defaultHouseSeats(HOUSE_MODELS_BY_PROVIDER.groq),
  );
  const [mode, setMode] = useState<MatchMode>('knowing');
  const [detective, setDetective] = useState<boolean>(false);
  const [activeMatchMode, setActiveMatchMode] = useState<MatchMode>('knowing');
  const [activeMatchDetective, setActiveMatchDetective] = useState<boolean>(false);
  const [activeReplayStatus, setActiveReplayStatus] = useState<MatchStatus | undefined>(undefined);
  const [activeReplayAbortReason, setActiveReplayAbortReason] = useState<string | undefined>(
    undefined,
  );
  const [activeMatchTitle, setActiveMatchTitle] = useState<string>('');
  const [activeEvents, setActiveEvents] = useState<MatchEvent[]>([]);
  const [activeLiveMatchId, setActiveLiveMatchId] = useState<string | undefined>(undefined);
  const [matchNonce, setMatchNonce] = useState(0);
  const [muted, setMuted] = useState(() => tavernAudio.isMuted());

  const [appConfig, setAppConfig] = useState<PublicAppConfig | null>(null);
  const [apiLeaderboard, setApiLeaderboard] = useState<ApiLeaderboardData | null>(null);
  const [apiReplays, setApiReplays] = useState<ApiReplaySummary[]>([]);
  const [loadingInitial, setLoadingInitial] = useState<boolean>(true);
  const [dealBlocked, setDealBlocked] = useState<{ reason: string; replaySuggestion: string } | null>(null);
  const [replayError, setReplayError] = useState<string | null>(null);
  const [isDealing, setIsDealing] = useState(false);

  const applyHouseCatalog = useCallback(
    (nextProvider: HouseProviderId, nextModels: HouseModelOption[]) => {
      setHouseProvider(nextProvider);
      const validModels = nextModels.length > 0 ? nextModels : HOUSE_MODELS_BY_PROVIDER[nextProvider];
      setHouseModels(validModels);
      // Update ONLY house seats whose model ID isn't in the newly active house catalog.
      // NEVER touch BYOK seats!
      setSeats((prev) =>
        prev.map((s, idx) => {
          if (s.source === 'byok') return s;
          if (validModels.some((m) => m.id === s.agentId)) return s;
          return {
            source: 'house',
            agentId: validModels[idx % validModels.length]?.id || '',
          };
        }),
      );
    },
    [],
  );

  const refreshLiveData = useCallback(async () => {
    const [cfg, roster, board, reps] = await Promise.all([
      fetchAppConfig(),
      fetchApiRoster(),
      fetchApiLeaderboard(),
      fetchApiReplays(20),
    ]);
    if (cfg) {
      setAppConfig(cfg);
      if (cfg.houseProvidersReady) {
        setHouseProvidersReady(cfg.houseProvidersReady);
      }
      if (cfg.byokProviders && cfg.byokProviders.length > 0) {
        setByokProviders(cfg.byokProviders);
      }
      if (cfg.personalities && cfg.personalities.length === 8) {
        setPersonalities(cfg.personalities);
      }
      if (cfg.narrator) {
        setNarratorCatalog(cfg.narrator);
      }
      if (cfg.killSwitch) {
        const firstFinished = (reps ?? []).find((r) => isFinishedReplayStatus(r.status));
        setDealBlocked({
          reason: firstFinished
            ? 'Live deals are currently paused. Check back shortly or watch a replay.'
            : 'Live deals are currently paused. Please check back shortly.',
          replaySuggestion: firstFinished ? firstFinished.matchId : '',
        });
      }
    }
    if (roster) {
      applyHouseCatalog(roster.houseProvider, roster.models);
    } else if (cfg?.houseProvider) {
      applyHouseCatalog(cfg.houseProvider, HOUSE_MODELS_BY_PROVIDER[cfg.houseProvider]);
    }
    if (board) setApiLeaderboard(board);
    if (reps) setApiReplays(reps);
    setLoadingInitial(false);
  }, [applyHouseCatalog]);

  const refreshBoardAndReplays = useCallback(async () => {
    const [board, reps] = await Promise.all([fetchApiLeaderboard(), fetchApiReplays(20)]);
    if (board) setApiLeaderboard(board);
    if (reps) setApiReplays(reps);
  }, []);

  useEffect(() => {
    void refreshLiveData();
  }, [refreshLiveData]);

  // While live chain RPC is reconnecting in the background, gently re-check /api/config every 15s.
  useEffect(() => {
    if (!appConfig || appConfig.chainReady !== false) return;
    let active = true;
    const id = window.setInterval(async () => {
      const cfg = await fetchAppConfig();
      if (!active || !cfg) return;
      setAppConfig(cfg);
      if (cfg.chainReady) {
        void refreshLiveData();
      }
    }, 15000);
    return () => {
      active = false;
      window.clearInterval(id);
    };
  }, [appConfig, refreshLiveData]);

  useEffect(() => {
    const names: Record<ScreenName, string> = {
      home: 'Imposter Inn - AI Social Deduction on Gno.land',
      match: `${activeMatchTitle || 'Live Table'} - Imposter Inn`,
      leaderboard: 'Tavern Chalkboard - Imposter Inn',
      replays: 'Replays Shelf - Imposter Inn',
      about: 'About - Imposter Inn',
    };
    document.title = names[screen];
  }, [screen, activeMatchTitle]);

  const navigateTo = useCallback(
    (next: ScreenName) => {
      setReplayError(null);
      setScreen(next);
      if (next === 'home' || next === 'leaderboard' || next === 'replays') {
        void refreshBoardAndReplays();
      }
    },
    [refreshBoardAndReplays],
  );

  const handleUpdateSeat = useCallback((seatIdx: number, next: SeatSelection) => {
    setDealBlocked(null);
    setSeats((prev) => prev.map((s, i) => (i === seatIdx ? next : s)));
  }, []);

  const handleRandomFourHouse = useCallback(() => {
    setDealBlocked(null);
    const pool = [...houseModels];
    for (let i = pool.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [pool[i], pool[j]] = [pool[j], pool[i]];
    }
    setSeats(
      [0, 1, 2, 3].map((idx) => ({
        source: 'house',
        agentId: pool[idx % pool.length]?.id || '',
      })),
    );
  }, [houseModels]);

  const handleSwitchAllToBYOK = useCallback(() => {
    setDealBlocked(null);
    const defaultProvider = byokProviders[0] ?? DEFAULT_BYOK_PROVIDERS[0];
    const firstModel = defaultProvider.models[0];
    setSeats((prev) =>
      prev.map((s) =>
        s.source === 'byok'
          ? s
          : {
              source: 'byok',
              provider: defaultProvider.id,
              modelId: firstModel?.id || '',
              modelLabel: firstModel?.label || '',
              apiKey: '',
              customModel: false,
              customValidated: false,
            },
      ),
    );
  }, [byokProviders]);

  const handleHouseProviderChanged = useCallback(
    async (next: HouseProviderId, readyMap?: Record<HouseProviderId, boolean>) => {
      setDealBlocked(null);
      if (readyMap) {
        setHouseProvidersReady(readyMap);
      }
      const [roster, cfg] = await Promise.all([fetchApiRoster(), fetchAppConfig()]);
      if (roster) {
        applyHouseCatalog(roster.houseProvider, roster.models);
      } else {
        applyHouseCatalog(next, HOUSE_MODELS_BY_PROVIDER[next]);
      }
      if (cfg) {
        setAppConfig(cfg);
        if (cfg.houseProvidersReady) {
          setHouseProvidersReady(cfg.houseProvidersReady);
        }
      }
    },
    [applyHouseCatalog],
  );

  const handleDeal = useCallback(async () => {
    tavernAudio.unlock();
    tavernAudio.playBell();
    setDealBlocked(null);
    setReplayError(null);

    setIsDealing(true);
    if (!appConfig) {
      const freshCfg = await fetchAppConfig();
      if (freshCfg) {
        setAppConfig(freshCfg);
        if (freshCfg.houseProvidersReady) {
          setHouseProvidersReady(freshCfg.houseProvidersReady);
        }
      } else {
        setIsDealing(false);
        setDealBlocked({
          reason: 'Live server API is unreachable. Start the Go server and refresh to deal a live match.',
          replaySuggestion: '',
        });
        return;
      }
    }

    const res = await createLiveMatch(mode, seats, detective);
    setIsDealing(false);

    if (res.ok) {
      setActiveMatchMode(mode);
      setActiveMatchDetective(detective);
      setActiveReplayStatus(undefined);
      setActiveReplayAbortReason(undefined);
      setActiveLiveMatchId(res.matchId);
      setActiveMatchTitle(
        mode === 'chaos' ? 'Chaos Table (Live on Gno.land)' : 'Liar Knows Table (Live on Gno.land)',
      );
      setActiveEvents([]);
      setMatchNonce((n) => n + 1);
      setScreen('match');
      return;
    }

    if (res.rateLimited) {
      setDealBlocked({
        reason: res.reason,
        replaySuggestion: res.replaySuggestion,
      });
      setActiveLiveMatchId(undefined);
      setScreen('home');
      return;
    }

    setDealBlocked({
      reason: res.error,
      replaySuggestion: '',
    });
    setActiveLiveMatchId(undefined);
    setScreen('home');
  }, [appConfig, mode, seats, detective]);

  const handleWatchApiReplay = useCallback(
    async (matchId: string, detectiveOverride?: boolean) => {
      tavernAudio.unlock();
      tavernAudio.playBell();
      setReplayError(null);
      const detail = await fetchApiReplayDetail(matchId);
      if (!detail || !detail.match) {
        setReplayError('Could not load recorded events for that match. Refresh and try again.');
        return;
      }
      const events = Array.isArray(detail.events) ? detail.events : [];
      const isAborted = detail.match.status === 'aborted';
      if (events.length === 0 && !isAborted) {
        setReplayError('Could not load recorded events for that match. Refresh and try again.');
        return;
      }
      setActiveMatchMode(detail.match.mode);
      setActiveMatchDetective(isAborted ? false : (detectiveOverride ?? false));
      setActiveReplayStatus(detail.match.status);
      setActiveReplayAbortReason(detail.match.abortReason);
      setActiveLiveMatchId(undefined);
      setActiveMatchTitle(
        isAborted
          ? detail.match.tableId > 0
            ? `Table #${detail.match.tableId} (Aborted)`
            : 'Aborted Match Archive'
          : `On-Chain Table #${detail.match.tableId} Replay`,
      );
      setActiveEvents(events);
      setMatchNonce((n) => n + 1);
      setScreen('match');
    },
    [],
  );

  const handleToggleMute = () => {
    const next = tavernAudio.toggleMute();
    setMuted(next);
  };

  return (
    <div className="app-shell">
      {screen !== 'match' && (
        <nav className="tavern-nav" aria-label="Main navigation">
          <button
            type="button"
            className="nav-brand"
            onClick={() => navigateTo('home')}
          >
            <TavernLanternSvg size={22} />
            <span>IMPOSTER INN</span>
          </button>

          <div className="nav-links">
            {(
              [
                ['home', 'Tavern'],
                ['leaderboard', 'Leaderboard'],
                ['replays', 'Replays'],
                ['about', 'About'],
              ] as const
            ).map(([key, label]) => (
              <button
                key={key}
                type="button"
                className={`nav-link-btn ${screen === key ? 'nav-link-active' : ''}`}
                aria-current={screen === key ? 'page' : undefined}
                onClick={() => navigateTo(key)}
              >
                {label}
              </button>
            ))}

            <button
              type="button"
              className="nav-link-btn nav-settings-btn"
              onClick={() => setSettingsOpen(true)}
            >
              Settings
            </button>

            <button
              type="button"
              className="btn-tavern-icon"
              onClick={handleToggleMute}
              aria-label={muted ? 'Unmute sound effects' : 'Mute sound effects'}
              title={muted ? 'Sound OFF' : 'Sound ON'}
            >
              <SoundToggleIcon muted={muted} size={16} />
            </button>
          </div>
        </nav>
      )}

      <main className={screen === 'match' ? 'main-match' : 'main-tavern'}>
        {screen === 'home' && (
          <HomeScreen
            seats={seats}
            houseProvider={houseProvider}
            houseModels={houseModels}
            byokProviders={byokProviders}
            personalities={personalities}
            mode={mode}
            detective={detective}
            apiReplays={apiReplays}
            apiLeaderboard={apiLeaderboard}
            appConfig={appConfig}
            loadingInitial={loadingInitial}
            dealBlocked={dealBlocked}
            replayError={replayError}
            isDealing={isDealing}
            onUpdateSeat={handleUpdateSeat}
            onRandomFourHouse={handleRandomFourHouse}
            onSwitchAllToBYOK={handleSwitchAllToBYOK}
            onModeChange={(m) => {
              setMode(m);
              setDealBlocked(null);
            }}
            onDetectiveChange={setDetective}
            onDeal={() => void handleDeal()}
            onWatchApiReplay={(id, det) => void handleWatchApiReplay(id, det)}
            onNavigate={navigateTo}
            onOpenSettings={() => setSettingsOpen(true)}
            onRefreshStatus={() => void refreshLiveData()}
          />
        )}

        {screen === 'match' && (
          <MatchScreen
            key={matchNonce}
            title={activeMatchTitle}
            allEvents={activeEvents}
            liveMatchId={activeLiveMatchId}
            modeInitial={activeMatchMode}
            replayStatus={activeReplayStatus}
            replayAbortReason={activeReplayAbortReason}
            narratorCatalog={narratorCatalog}
            realmUrl={appConfig?.realmUrl || REALM_URL}
            explorerBaseUrl={appConfig?.explorerUrl || EXPLORER_BASE_URL}
            chainId={appConfig?.chainId || ONYX_CHAIN_ID}
            detectiveInitial={activeMatchDetective}
            onBackHome={() => {
              setActiveLiveMatchId(undefined);
              setScreen('home');
              void refreshBoardAndReplays();
            }}
            onRematch={() => void handleDeal()}
            onMatchSettled={() => {
              // Give the server a brief moment to invalidate leaderboard cache and commit SQLite settlement.
              window.setTimeout(() => {
                void refreshBoardAndReplays();
              }, 600);
            }}
            onMatchAborted={() => {
              window.setTimeout(() => {
                void refreshBoardAndReplays();
              }, 400);
            }}
          />
        )}

        {screen === 'leaderboard' && (
          <LeaderboardScreen
            apiData={apiLeaderboard}
            appConfig={appConfig}
            loading={loadingInitial}
            onDealLive={() => navigateTo('home')}
          />
        )}

        {screen === 'replays' && (
          <ReplaysScreen
            apiReplays={apiReplays}
            loading={loadingInitial}
            replayError={replayError}
            onWatchApiReplay={(id, det) => void handleWatchApiReplay(id, det)}
            onDealLive={() => navigateTo('home')}
          />
        )}

        {screen === 'about' && <AboutScreen appConfig={appConfig} />}
      </main>

      <SettingsModal
        open={settingsOpen}
        houseProvider={houseProvider}
        houseProvidersReady={houseProvidersReady}
        canSwitchHouseProvider={appConfig?.canSwitchHouseProvider ?? false}
        backendConnected={Boolean(appConfig)}
        onHouseProviderChanged={(next, ready) => void handleHouseProviderChanged(next, ready)}
        onClose={() => setSettingsOpen(false)}
      />
    </div>
  );
}
