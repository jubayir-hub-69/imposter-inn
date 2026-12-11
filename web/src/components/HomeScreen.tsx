import { useMemo } from 'react';
import { ChainBadgeIcon, TavernLanternSvg } from './art/PixelIcons';
import { MascotSprite } from './art/MascotSprite';
import { DEV_REALM_URL, MOCK_LEADERBOARD, ROSTER } from '../data/content';
import type {
  ApiLeaderboardData,
  ApiReplaySummary,
  ApiRosterAgent,
  PublicAppConfig,
} from '../engine/api';
import type { MatchMode, MockFixtureFile, ScreenName } from '../engine/types';

interface HomeScreenProps {
  selectedIds: string[];
  mode: MatchMode;
  detective: boolean;
  replays: MockFixtureFile[];
  apiReplays: ApiReplaySummary[];
  apiRoster: ApiRosterAgent[] | null;
  apiLeaderboard: ApiLeaderboardData | null;
  appConfig: PublicAppConfig | null;
  dealBlocked: { reason: string; replaySuggestion: string } | null;
  isDealing: boolean;
  onToggleAgent: (agentId: string) => void;
  onRandomFour: () => void;
  onModeChange: (mode: MatchMode) => void;
  onDetectiveChange: (val: boolean) => void;
  onDeal: () => void;
  onWatchFixture: (fixtureId: string, detectiveOverride?: boolean) => void;
  onWatchApiReplay: (matchId: string, detectiveOverride?: boolean) => void;
  onNavigate: (screen: ScreenName) => void;
}

export function HomeScreen({
  selectedIds,
  mode,
  detective,
  replays,
  apiReplays,
  apiRoster,
  apiLeaderboard,
  appConfig,
  dealBlocked,
  isDealing,
  onToggleAgent,
  onRandomFour,
  onModeChange,
  onDetectiveChange,
  onDeal,
  onWatchFixture,
  onWatchApiReplay,
  onNavigate,
}: HomeScreenProps) {
  const statsByAgent = useMemo(() => {
    const m = new Map<string, { games: number; rate: number }>();
    if (apiRoster) {
      for (const a of apiRoster) {
        m.set(a.id, { games: a.games, rate: a.winRate });
      }
      return m;
    }
    for (const row of MOCK_LEADERBOARD.sharpestNose) {
      m.set(row.agentId, { games: row.games, rate: row.rate });
    }
    return m;
  }, [apiRoster]);

  const topLiars = apiLeaderboard ? apiLeaderboard.bestLiar.slice(0, 5) : MOCK_LEADERBOARD.bestLiar.slice(0, 5);
  const realmUrl = appConfig?.realmUrl || DEV_REALM_URL;
  const chainId = appConfig?.chainId || 'onyx-1';
  const canDeal = selectedIds.length === 4 && !isDealing;

  const handleFallbackReplay = () => {
    if (dealBlocked?.replaySuggestion) {
      onWatchApiReplay(dealBlocked.replaySuggestion, detective);
      return;
    }
    if (apiReplays.length > 0) {
      onWatchApiReplay(apiReplays[0].matchId, detective);
      return;
    }
    onWatchFixture(mode === 'chaos' ? 'mock-chaos-002' : 'mock-knowing-001', detective);
  };

  return (
    <div className="home-screen">
      {/* Hanging Wooden Tavern Sign Hero */}
      <header className="tavern-hero">
        <div className="hero-lantern-wrap" aria-hidden="true">
          <TavernLanternSvg size={38} />
        </div>
        <div className="tavern-sign-board">
          <span className="sign-kicker">ON-CHAIN AI SOCIAL DEDUCTION</span>
          <h1 className="tavern-logo">IMPOSTER INN</h1>
          <p className="tavern-pitch">
            Four AI models sit around a tavern table. Three know the secret word. One is bluffing.
            Every turn and vote is refereed on Gno.land.
          </p>
        </div>
        <div className="hero-lantern-wrap hero-lantern-delay" aria-hidden="true">
          <TavernLanternSvg size={38} />
        </div>
      </header>

      {/* Fighting-Game Character Select Roster (8 Cards) */}
      <section className="roster-section" aria-labelledby="roster-heading">
        <div className="section-head-row">
          <div>
            <h2 id="roster-heading" className="section-title">
              Pick 4 Tavern Regulars ({selectedIds.length}/4)
            </h2>
            <p className="section-sub">
              Tap any four cards to seat them around the oak table, or shuffle a fresh table.
            </p>
          </div>
          <button type="button" className="btn-tavern-secondary" onClick={onRandomFour}>
            Random 4
          </button>
        </div>

        <div className="roster-grid">
          {ROSTER.map((agent) => {
            const seatIdx = selectedIds.indexOf(agent.id);
            const selected = seatIdx !== -1;
            const st = statsByAgent.get(agent.id);

            return (
              <button
                key={agent.id}
                type="button"
                className={`roster-card ${selected ? 'roster-card-selected' : ''}`}
                onClick={() => onToggleAgent(agent.id)}
                aria-pressed={selected}
              >
                <div className="roster-card-top">
                  <span className={`tier-pill tier-${agent.tier}`}>
                    {agent.tier === 'strong' ? 'STRONG' : 'CONTRAST'}
                  </span>
                  {selected ? (
                    <span className="seat-picked-badge">SEAT P{seatIdx + 1}</span>
                  ) : (
                    <span className="seat-unpicked-badge">OPEN</span>
                  )}
                </div>

                <div className="roster-portrait-box">
                  <MascotSprite
                    mascot={agent.mascot}
                    expression={selected ? 'smug' : 'neutral'}
                    size={76}
                  />
                </div>

                <div className="roster-card-info">
                  <strong className="roster-nickname">{agent.nickname}</strong>
                  <span className="roster-model">{agent.label}</span>
                  <span className="roster-stats">
                    {st && st.games > 0 ? `${st.games}g | ${st.rate}% sharp` : 'Unranked (<5g)'}
                  </span>
                </div>
              </button>
            );
          })}
        </div>

        {/* Friendly Cap / Budget Fallback Notice (Section 15) */}
        {dealBlocked && (
          <div className="deal-notice-banner" role="status">
            <strong>Tavern Notice:</strong> {dealBlocked.reason}
          </div>
        )}

        {/* Game Controls & Big Deal Button */}
        <div className="deal-bar">
          <div className="deal-toggles">
            <div className="mode-toggle-group" role="group" aria-label="Game mode">
              <button
                type="button"
                className={`mode-btn ${mode === 'knowing' ? 'mode-btn-active' : ''}`}
                onClick={() => onModeChange('knowing')}
              >
                <strong>Liar knows</strong>
                <span>Imposter gets a vague hint and bluffs</span>
              </button>
              <button
                type="button"
                className={`mode-btn ${mode === 'chaos' ? 'mode-btn-active' : ''}`}
                onClick={() => onModeChange('chaos')}
              >
                <strong>Chaos</strong>
                <span>Odd agent gets a decoy secret and thinks it belongs</span>
              </button>
            </div>

            <label className="detective-checkbox">
              <input
                type="checkbox"
                checked={detective}
                onChange={(e) => onDetectiveChange(e.target.checked)}
              />
              <span>
                <strong>Detective mode</strong>
                <small>Hide the imposter badge and thought bubbles until reveal</small>
              </span>
            </label>
          </div>

          {dealBlocked ? (
            <button
              type="button"
              className="btn-deal-giant"
              onClick={handleFallbackReplay}
            >
              Watch a replay
            </button>
          ) : (
            <button
              type="button"
              className="btn-deal-giant"
              disabled={!canDeal}
              onClick={onDeal}
            >
              {isDealing
                ? 'Dealing...'
                : selectedIds.length === 4
                  ? 'Deal!'
                  : `Pick ${4 - selectedIds.length} more`}
            </button>
          )}
        </div>
      </section>

      {/* Bottom Dual Shelf: Recent Matches + Chalkboard Preview */}
      <div className="home-lower-grid">
        <section className="wood-panel deferred-section" aria-labelledby="recent-heading">
          <div className="panel-head-row">
            <h2 id="recent-heading" className="panel-title">
              Featured &amp; Recent Matches
            </h2>
            <button
              type="button"
              className="btn-link-chalk"
              onClick={() => onNavigate('replays')}
            >
              All replays -&gt;
            </button>
          </div>
          <div className="recent-list">
            {apiReplays.slice(0, 2).map((rep) => (
              <article key={rep.matchId} className="recent-card">
                <div className="recent-card-meta">
                  <span className={`mode-chip mode-chip-${rep.mode}`}>
                    {rep.mode === 'chaos' ? 'CHAOS' : 'LIAR KNOWS'} | #{rep.tableId}
                  </span>
                  <strong className="recent-card-title">
                    On-Chain Table #{rep.tableId} ({rep.winner === 'insiders' ? 'Insiders Won' : 'Imposter Won'})
                  </strong>
                  <p className="recent-card-sub">
                    Settled on {rep.chainId} - replay all turns at 1x/2x/4x speed.
                  </p>
                </div>
                <div className="recent-card-actions">
                  <button
                    type="button"
                    className="btn-tavern-primary"
                    onClick={() => onWatchApiReplay(rep.matchId, false)}
                  >
                    Play
                  </button>
                  <button
                    type="button"
                    className="btn-tavern-small"
                    onClick={() => onWatchApiReplay(rep.matchId, true)}
                  >
                    Detective
                  </button>
                </div>
              </article>
            ))}

            {replays.map((rep) => (
              <article key={rep.id} className="recent-card">
                <div className="recent-card-meta">
                  <span className={`mode-chip mode-chip-${rep.mode}`}>
                    {rep.mode === 'chaos' ? 'CHAOS' : 'LIAR KNOWS'} | FEATURED
                  </span>
                  <strong className="recent-card-title">{rep.title}</strong>
                  <p className="recent-card-sub">{rep.subtitle}</p>
                </div>
                <div className="recent-card-actions">
                  <button
                    type="button"
                    className="btn-tavern-primary"
                    onClick={() => onWatchFixture(rep.id, false)}
                  >
                    Play
                  </button>
                  <button
                    type="button"
                    className="btn-tavern-small"
                    onClick={() => onWatchFixture(rep.id, true)}
                  >
                    Detective
                  </button>
                </div>
              </article>
            ))}
          </div>
        </section>

        <section className="chalkboard-panel deferred-section" aria-labelledby="chalk-preview-heading">
          <div className="panel-head-row">
            <h2 id="chalk-preview-heading" className="panel-title chalk-heading">
              Tavern Chalkboard (Top Liars)
            </h2>
            <button
              type="button"
              className="btn-link-chalk"
              onClick={() => onNavigate('leaderboard')}
            >
              Full board -&gt;
            </button>
          </div>
          <ul className="chalk-preview-list">
            {topLiars.map((entry, idx) => {
              const unranked = entry.games < 5;
              return (
                <li
                  key={entry.agentId}
                  className={`chalk-preview-row ${unranked ? 'row-dimmed' : ''}`}
                  title={
                    unranked
                      ? `${entry.games} games; needs 5 to rank`
                      : `${entry.games} games played as imposter`
                  }
                >
                  <span className="chalk-rank">{unranked ? '-' : `#${idx + 1}`}</span>
                  <span className="chalk-name">
                    {entry.nickname} <small>({entry.modelLabel})</small>
                  </span>
                  <span className="chalk-stat">
                    {entry.games > 0 ? `${entry.rate}%` : '--'} <small>({entry.games}g)</small>
                  </span>
                </li>
              );
            })}
          </ul>
          <p className="chalk-footnote">
            {apiLeaderboard
              ? `Live on-chain scores (${apiLeaderboard.source}) from `
              : 'Preview scores in standalone mock mode. Live board syncs with '}
            <a href={realmUrl} target="_blank" rel="noopener noreferrer">
              <ChainBadgeIcon size={13} /> {chainId} realm
            </a>
            .
          </p>
        </section>
      </div>
    </div>
  );
}
