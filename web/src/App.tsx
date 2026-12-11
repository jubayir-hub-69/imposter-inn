import { useCallback, useEffect, useMemo, useState } from 'react';
import knowingFixtureRaw from '../fixtures/knowing.json';
import chaosFixtureRaw from '../fixtures/chaos.json';
import { HomeScreen } from './components/HomeScreen';
import { MatchScreen } from './components/MatchScreen';
import { LeaderboardScreen } from './components/LeaderboardScreen';
import { ReplaysScreen } from './components/ReplaysScreen';
import { AboutScreen } from './components/AboutScreen';
import { SoundToggleIcon, TavernLanternSvg } from './components/art/PixelIcons';
import { DEV_REALM_URL, EXPLORER_BASE_URL, ONYX_CHAIN_ID, ROSTER } from './data/content';
import {
  createLiveMatch,
  fetchApiLeaderboard,
  fetchApiReplayDetail,
  fetchApiReplays,
  fetchApiRoster,
  fetchAppConfig,
  type ApiLeaderboardData,
  type ApiReplaySummary,
  type ApiRosterAgent,
  type PublicAppConfig,
} from './engine/api';
import { tavernAudio } from './engine/sound';
import type {
  MatchEvent,
  MatchMode,
  MockFixtureFile,
  ScreenName,
} from './engine/types';

const KNOWING_FIXTURE = knowingFixtureRaw as unknown as MockFixtureFile;
const CHAOS_FIXTURE = chaosFixtureRaw as unknown as MockFixtureFile;
const ALL_FIXTURES: MockFixtureFile[] = [KNOWING_FIXTURE, CHAOS_FIXTURE];

function remapFixtureSeats(fixture: MockFixtureFile, selectedIds: string[]): MatchEvent[] {
  if (selectedIds.length !== 4) return fixture.events;
  const chosen = selectedIds
    .map((id) => ROSTER.find((r) => r.id === id))
    .filter((r): r is (typeof ROSTER)[number] => Boolean(r));
  if (chosen.length !== 4) return fixture.events;

  return fixture.events.map((ev) => {
    if (ev.type !== 'seats_assigned') return ev;
    return {
      ...ev,
      payload: {
        seats: chosen.map((agent, idx) => ({
          idx,
          agentId: agent.id,
          label: agent.label,
          nickname: agent.nickname,
          mascot: agent.mascot,
          source: 'house',
          tier: agent.tier,
        })),
      },
    };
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
  const [selectedIds, setSelectedIds] = useState<string[]>([
    ROSTER[0].id,
    ROSTER[1].id,
    ROSTER[2].id,
    ROSTER[3].id,
  ]);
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

  // Live backend state (null when running standalone Vite without Go server)
  const [appConfig, setAppConfig] = useState<PublicAppConfig | null>(null);
  const [apiRoster, setApiRoster] = useState<ApiRosterAgent[] | null>(null);
  const [apiLeaderboard, setApiLeaderboard] = useState<ApiLeaderboardData | null>(null);
  const [apiReplays, setApiReplays] = useState<ApiReplaySummary[]>([]);
  const [dealBlocked, setDealBlocked] = useState<{ reason: string; replaySuggestion: string } | null>(null);
  const [isDealing, setIsDealing] = useState(false);

  const refreshLiveData = useCallback(async () => {
    const [cfg, roster, board, reps] = await Promise.all([
      fetchAppConfig(),
      fetchApiRoster(),
      fetchApiLeaderboard(),
      fetchApiReplays(20),
    ]);
    if (cfg) {
      setAppConfig(cfg);
      if (cfg.killSwitch) {
        setDealBlocked({
          reason: 'Live deals are currently paused. Watch a featured on-chain replay!',
          replaySuggestion: reps && reps.length > 0 ? reps[0].matchId : '',
        });
      }
    }
    if (roster) setApiRoster(roster);
    if (board) setApiLeaderboard(board);
    if (reps) setApiReplays(reps);
  }, []);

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

  const handleToggleAgent = useCallback((agentId: string) => {
    setDealBlocked(null);
    setSelectedIds((prev) => {
      if (prev.includes(agentId)) {
        return prev.filter((id) => id !== agentId);
      }
      if (prev.length >= 4) {
        return [...prev.slice(1), agentId];
      }
      return [...prev, agentId];
    });
  }, []);

  const handleRandomFour = useCallback(() => {
    setDealBlocked(null);
    const copy = [...ROSTER];
    for (let i = copy.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [copy[i], copy[j]] = [copy[j], copy[i]];
    }
    setSelectedIds(copy.slice(0, 4).map((a) => a.id));
  }, []);

  const handleDeal = useCallback(async () => {
    tavernAudio.unlock();
    tavernAudio.playBell();
    setDealBlocked(null);

    // If Go server is connected, create a real on-chain match via POST /api/matches!
    if (appConfig) {
      setIsDealing(true);
      const res = await createLiveMatch(mode, selectedIds, detective);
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
    const remapped = remapFixtureSeats(base, selectedIds);
    setActiveLiveMatchId(undefined);
    setActiveIsMock(true);
    setActiveMatchTitle(
      mode === 'chaos' ? 'Chaos Table (Mock Deal)' : 'Liar Knows Table (Mock Deal)',
    );
    setActiveEvents(remapped);
    setMatchNonce((n) => n + 1);
    setScreen('match');
  }, [appConfig, apiReplays, mode, selectedIds, detective]);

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

  const handleWatchApiReplay = useCallback(async (matchId: string, detectiveOverride?: boolean) => {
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
  }, [handleWatchFixture]);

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
            selectedIds={selectedIds}
            mode={mode}
            detective={detective}
            replays={ALL_FIXTURES}
            apiReplays={apiReplays}
            apiRoster={apiRoster}
            apiLeaderboard={apiLeaderboard}
            appConfig={appConfig}
            dealBlocked={dealBlocked}
            isDealing={isDealing}
            onToggleAgent={handleToggleAgent}
            onRandomFour={handleRandomFour}
            onModeChange={(m) => {
              setMode(m);
              setDealBlocked(null);
            }}
            onDetectiveChange={setDetective}
            onDeal={() => void handleDeal()}
            onWatchFixture={handleWatchFixture}
            onWatchApiReplay={(id, det) => void handleWatchApiReplay(id, det)}
            onNavigate={setScreen}
          />
        )}

        {screen === 'match' && (
          <MatchScreen
            key={matchNonce}
            title={activeMatchTitle}
            allEvents={activeEvents}
            liveMatchId={activeLiveMatchId}
            realmUrl={appConfig?.realmUrl || DEV_REALM_URL}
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
    </div>
  );
}
