import { useCallback, useEffect, useMemo, useState } from 'react';
import knowingFixtureRaw from '../fixtures/knowing.json';
import chaosFixtureRaw from '../fixtures/chaos.json';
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
  MockFixtureFile,
  PersonalityMeta,
  ScreenName,
  SeatSelection,
} from './engine/types';

const KNOWING_FIXTURE = knowingFixtureRaw as unknown as MockFixtureFile;
const CHAOS_FIXTURE = chaosFixtureRaw as unknown as MockFixtureFile;
const ALL_FIXTURES: MockFixtureFile[] = [KNOWING_FIXTURE, CHAOS_FIXTURE];

function defaultHouseSeats(models: HouseModelOption[]): SeatSelection[] {
  return [0, 1, 2, 3].map((idx) => ({
    source: 'house',
    agentId: models[idx % models.length]?.id || '',
  }));
}

function shufflePersonalities(pool: PersonalityMeta[]): PersonalityMeta[] {
  const copy = [...pool];
  for (let i = copy.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [copy[i], copy[j]] = [copy[j], copy[i]];
  }
  return copy.slice(0, 4);
}

function remapFixtureForStandaloneDeal(
  fixture: MockFixtureFile,
  seats: SeatSelection[],
  houseModels: HouseModelOption[],
  personalities: PersonalityMeta[],
): MatchEvent[] {
  const dealt = shufflePersonalities(personalities.length >= 4 ? personalities : PERSONALITIES);

  return fixture.events.map((ev) => {
    if (ev.type === 'seats_assigned') {
      return {
        ...ev,
        payload: {
          seats: seats.map((sel, idx) => {
            const p = dealt[idx];
            if (sel.source === 'byok') {
              const rawLbl = (sel.modelLabel || sel.modelId || 'BYOK Model').trim();
              const label = rawLbl.toUpperCase().endsWith('(BYOK)') ? rawLbl : `${rawLbl} (BYOK)`;
              return {
                idx,
                agentId: `byok-${sel.provider || 'custom'}-${idx}`,
                label,
                nickname: p.name,
                mascot: p.id,
                avatar: p.avatar,
                personalityId: p.id,
                source: 'byok' as const,
                provider: sel.provider,
                tier: 'byok',
              };
            }
            const hm = houseModels.find((m) => m.id === sel.agentId) ?? houseModels[idx % houseModels.length];
            return {
              idx,
              agentId: hm?.id || `house-${idx}`,
              label: hm?.label || 'House Model',
              nickname: p.name,
              mascot: p.id,
              avatar: p.avatar,
              personalityId: p.id,
              source: 'house' as const,
              provider: hm?.provider || 'groq',
              tier: hm?.tier || 'strong',
            };
          }),
        },
      };
    }
    if (ev.type === 'personality_dealt') {
      const p = dealt[ev.payload.seat];
      if (!p) return ev;
      return {
        ...ev,
        payload: {
          seat: ev.payload.seat,
          personalityId: p.id,
          name: p.name,
          text: p.instruction,
          avatar: p.avatar,
          accentColor: p.accentColor,
        },
      };
    }
    return ev;
  });
}

function readInitialUrlMock(): { fixture: MockFixtureFile; detective: boolean } | null {
  const params = new URLSearchParams(window.location.search);
  const mock = params.get('mock');
  const det = params.get('detective') === '1' || params.get('detective') === 'true';
  if (mock === 'knowing') return { fixture: KNOWING_FIXTURE, detective: det };
  if (mock === 'chaos') return { fixture: CHAOS_FIXTURE, detective: det };
  return null;
}

export function App() {
  const initialMock = useMemo(() => readInitialUrlMock(), []);

  const [screen, setScreen] = useState<ScreenName>(initialMock ? 'match' : 'home');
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
  const [detective, setDetective] = useState<boolean>(initialMock?.detective ?? false);
  const [activeMatchTitle, setActiveMatchTitle] = useState<string>(
    initialMock?.fixture.title ?? KNOWING_FIXTURE.title,
  );
  const [activeEvents, setActiveEvents] = useState<MatchEvent[]>(
    initialMock?.fixture.events ?? KNOWING_FIXTURE.events,
  );
  const [activeLiveMatchId, setActiveLiveMatchId] = useState<string | undefined>(undefined);
  const [activeIsMock, setActiveIsMock] = useState<boolean>(true);
  const [matchNonce, setMatchNonce] = useState(0);
  const [muted, setMuted] = useState(() => tavernAudio.isMuted());

  const [appConfig, setAppConfig] = useState<PublicAppConfig | null>(null);
  const [apiLeaderboard, setApiLeaderboard] = useState<ApiLeaderboardData | null>(null);
  const [apiReplays, setApiReplays] = useState<ApiReplaySummary[]>([]);
  const [dealBlocked, setDealBlocked] = useState<{ reason: string; replaySuggestion: string } | null>(null);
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
        setDealBlocked({
          reason: 'Live deals are currently paused. Watch a featured on-chain replay!',
          replaySuggestion: reps && reps.length > 0 ? reps[0].matchId : '',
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
  }, [applyHouseCatalog]);

  useEffect(() => {
    if (initialMock) return;
    void refreshLiveData();
  }, [initialMock, refreshLiveData]);

  useEffect(() => {
    const names: Record<ScreenName, string> = {
      home: 'Imposter Inn - AI Social Deduction on Gno.land',
      match: `${activeMatchTitle} - Imposter Inn`,
      leaderboard: 'Tavern Chalkboard - Imposter Inn',
      replays: 'Replays Shelf - Imposter Inn',
      about: 'About - Imposter Inn',
    };
    document.title = names[screen];
  }, [screen, activeMatchTitle]);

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
    setSeats([0, 1, 2, 3].map((idx) => ({
      source: 'house',
      agentId: pool[idx % pool.length]?.id || '',
    })));
  }, [houseModels]);

  const handleHouseProviderChanged = useCallback(
    async (next: HouseProviderId, readyMap?: Record<HouseProviderId, boolean>) => {
      setDealBlocked(null);
      if (readyMap) {
        setHouseProvidersReady(readyMap);
      }
      if (appConfig) {
        const roster = await fetchApiRoster();
        if (roster) {
          applyHouseCatalog(roster.houseProvider, roster.models);
        } else {
          applyHouseCatalog(next, HOUSE_MODELS_BY_PROVIDER[next]);
        }
        const cfg = await fetchAppConfig();
        if (cfg) setAppConfig(cfg);
      } else {
        applyHouseCatalog(next, HOUSE_MODELS_BY_PROVIDER[next]);
      }
    },
    [appConfig, applyHouseCatalog],
  );

  const handleDeal = useCallback(async () => {
    tavernAudio.unlock();
    tavernAudio.playBell();
    setDealBlocked(null);

    if (appConfig) {
      setIsDealing(true);
      const res = await createLiveMatch(mode, seats, detective);
      setIsDealing(false);

      if (res.ok) {
        setActiveLiveMatchId(res.matchId);
        setActiveIsMock(false);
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
        return;
      }

      setDealBlocked({
        reason: `Could not open a live table right now (${res.error}). Enjoy a featured replay!`,
        replaySuggestion: apiReplays[0]?.matchId || '',
      });
      return;
    }

    // Standalone Vite mock mode (no backend running)
    const base = mode === 'chaos' ? CHAOS_FIXTURE : KNOWING_FIXTURE;
    const remapped = remapFixtureForStandaloneDeal(base, seats, houseModels, personalities);
    setActiveLiveMatchId(undefined);
    setActiveIsMock(true);
    setActiveMatchTitle(
      mode === 'chaos' ? 'Chaos Table (Mock Deal)' : 'Liar Knows Table (Mock Deal)',
    );
    setActiveEvents(remapped);
    setMatchNonce((n) => n + 1);
    setScreen('match');
  }, [appConfig, apiReplays, mode, seats, detective, houseModels, personalities]);

  const handleWatchFixture = useCallback((fixtureId: string, detectiveOverride?: boolean) => {
    tavernAudio.unlock();
    tavernAudio.playBell();
    const found = ALL_FIXTURES.find((f) => f.id === fixtureId) ?? KNOWING_FIXTURE;
    if (detectiveOverride !== undefined) {
      setDetective(detectiveOverride);
    }
    setActiveLiveMatchId(undefined);
    setActiveIsMock(true);
    setActiveMatchTitle(found.title);
    setActiveEvents(found.events);
    setMatchNonce((n) => n + 1);
    setScreen('match');
  }, []);

  const handleWatchApiReplay = useCallback(
    async (matchId: string, detectiveOverride?: boolean) => {
      tavernAudio.unlock();
      tavernAudio.playBell();
      const detail = await fetchApiReplayDetail(matchId);
      if (!detail || !detail.events || detail.events.length === 0) {
        handleWatchFixture('mock-knowing-001', detectiveOverride);
        return;
      }
      if (detectiveOverride !== undefined) {
        setDetective(detectiveOverride);
      }
      setActiveLiveMatchId(undefined);
      setActiveIsMock(false);
      setActiveMatchTitle(`On-Chain Table #${detail.match.tableId} Replay`);
      setActiveEvents(detail.events);
      setMatchNonce((n) => n + 1);
      setScreen('match');
    },
    [handleWatchFixture],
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
            onClick={() => setScreen('home')}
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
                onClick={() => setScreen(key)}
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
            replays={ALL_FIXTURES}
            apiReplays={apiReplays}
            apiLeaderboard={apiLeaderboard}
            appConfig={appConfig}
            dealBlocked={dealBlocked}
            isDealing={isDealing}
            onUpdateSeat={handleUpdateSeat}
            onRandomFourHouse={handleRandomFourHouse}
            onModeChange={(m) => {
              setMode(m);
              setDealBlocked(null);
            }}
            onDetectiveChange={setDetective}
            onDeal={() => void handleDeal()}
            onWatchFixture={handleWatchFixture}
            onWatchApiReplay={(id, det) => void handleWatchApiReplay(id, det)}
            onNavigate={setScreen}
            onOpenSettings={() => setSettingsOpen(true)}
          />
        )}

        {screen === 'match' && (
          <MatchScreen
            key={matchNonce}
            title={activeMatchTitle}
            allEvents={activeEvents}
            liveMatchId={activeLiveMatchId}
            narratorCatalog={narratorCatalog}
            realmUrl={appConfig?.realmUrl || REALM_URL}
            explorerBaseUrl={appConfig?.explorerUrl || EXPLORER_BASE_URL}
            chainId={appConfig?.chainId || ONYX_CHAIN_ID}
            detectiveInitial={detective}
            isMock={activeIsMock}
            onBackHome={() => {
              setActiveLiveMatchId(undefined);
              setScreen('home');
              if (!initialMock) void refreshLiveData();
            }}
            onRematch={() => void handleDeal()}
            onMatchSettled={() => void refreshLiveData()}
          />
        )}

        {screen === 'leaderboard' && <LeaderboardScreen apiData={apiLeaderboard} />}

        {screen === 'replays' && (
          <ReplaysScreen
            replays={ALL_FIXTURES}
            apiReplays={apiReplays}
            onWatchFixture={(id, det) => handleWatchFixture(id, det)}
            onWatchApiReplay={(id, det) => void handleWatchApiReplay(id, det)}
          />
        )}

        {screen === 'about' && <AboutScreen appConfig={appConfig} />}
      </main>

      <SettingsModal
        open={settingsOpen}
        houseProvider={houseProvider}
        houseProvidersReady={houseProvidersReady}
        canSwitchHouseProvider={appConfig?.canSwitchHouseProvider ?? true}
        backendConnected={Boolean(appConfig)}
        onHouseProviderChanged={(next, ready) => void handleHouseProviderChanged(next, ready)}
        onClose={() => setSettingsOpen(false)}
      />
    </div>
  );
}
