import { useCallback, useEffect, useMemo, useState } from 'react';
import knowingFixtureRaw from '../fixtures/knowing.json';
import chaosFixtureRaw from '../fixtures/chaos.json';
import { HomeScreen } from './components/HomeScreen';
import { MatchScreen } from './components/MatchScreen';
import { LeaderboardScreen } from './components/LeaderboardScreen';
import { ReplaysScreen } from './components/ReplaysScreen';
import { AboutScreen } from './components/AboutScreen';
import { SoundToggleIcon, TavernLanternSvg } from './components/art/PixelIcons';
import { ROSTER } from './data/content';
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
  const [matchNonce, setMatchNonce] = useState(0);
  const [muted, setMuted] = useState(() => tavernAudio.isMuted());

  // Keep browser title synchronized with active screen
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
    const copy = [...ROSTER];
    for (let i = copy.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [copy[i], copy[j]] = [copy[j], copy[i]];
    }
    setSelectedIds(copy.slice(0, 4).map((a) => a.id));
  }, []);

  const handleDeal = useCallback(() => {
    tavernAudio.unlock();
    tavernAudio.playBell();
    const base = mode === 'chaos' ? CHAOS_FIXTURE : KNOWING_FIXTURE;
    const remapped = remapFixtureSeats(base, selectedIds);
    setActiveMatchTitle(
      mode === 'chaos' ? 'Chaos Table (Mock Deal)' : 'Liar Knows Table (Mock Deal)',
    );
    setActiveEvents(remapped);
    setMatchNonce((n) => n + 1);
    setScreen('match');
  }, [mode, selectedIds]);

  const handleWatchFixture = useCallback((fixtureId: string, detectiveOverride?: boolean) => {
    tavernAudio.unlock();
    tavernAudio.playBell();
    const found = ALL_FIXTURES.find((f) => f.id === fixtureId) ?? KNOWING_FIXTURE;
    if (detectiveOverride !== undefined) {
      setDetective(detectiveOverride);
    }
    setActiveMatchTitle(found.title);
    setActiveEvents(found.events);
    setMatchNonce((n) => n + 1);
    setScreen('match');
  }, []);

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
            onToggleAgent={handleToggleAgent}
            onRandomFour={handleRandomFour}
            onModeChange={setMode}
            onDetectiveChange={setDetective}
            onDeal={handleDeal}
            onWatchFixture={handleWatchFixture}
            onNavigate={setScreen}
          />
        )}

        {screen === 'match' && (
          <MatchScreen
            key={matchNonce}
            title={activeMatchTitle}
            allEvents={activeEvents}
            detectiveInitial={detective}
            isMock
            onBackHome={() => setScreen('home')}
            onRematch={handleDeal}
          />
        )}

        {screen === 'leaderboard' && <LeaderboardScreen />}

        {screen === 'replays' && (
          <ReplaysScreen
            replays={ALL_FIXTURES}
            onWatchFixture={(id, det) => handleWatchFixture(id, det)}
          />
        )}

        {screen === 'about' && <AboutScreen />}
      </main>
    </div>
  );
}
