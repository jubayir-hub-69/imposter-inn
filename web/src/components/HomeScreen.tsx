import { useMemo } from 'react';
import { ChainBadgeIcon, TavernLanternSvg } from './art/PixelIcons';
import { MascotSprite } from './art/MascotSprite';
import { DEV_REALM_URL, MOCK_LEADERBOARD, ROSTER } from '../data/content';
import type { MatchMode, MockFixtureFile, ScreenName } from '../engine/types';

interface HomeScreenProps {
  selectedIds: string[];
  mode: MatchMode;
  detective: boolean;
  replays: MockFixtureFile[];
  onToggleAgent: (agentId: string) => void;
  onRandomFour: () => void;
  onModeChange: (mode: MatchMode) => void;
  onDetectiveChange: (val: boolean) => void;
  onDeal: () => void;
  onWatchFixture: (fixtureId: string, detectiveOverride?: boolean) => void;
  onNavigate: (screen: ScreenName) => void;
}

export function HomeScreen({
  selectedIds,
  mode,
  detective,
  replays,
  onToggleAgent,
  onRandomFour,
  onModeChange,
  onDetectiveChange,
  onDeal,
  onWatchFixture,
  onNavigate,
}: HomeScreenProps) {
  const statsByAgent = useMemo(() => {
    const m = new Map<string, { games: number; rate: number }>();
    for (const row of MOCK_LEADERBOARD.sharpestNose) {
      m.set(row.agentId, { games: row.games, rate: row.rate });
    }
    return m;
  }, []);

  const canDeal = selectedIds.length === 4;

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
                    {st ? `${st.games}g | ${st.rate}% sharp` : 'Unranked'}
                  </span>
                </div>
              </button>
            );
          })}
        </div>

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

          <button
            type="button"
            className="btn-deal-giant"
            disabled={!canDeal}
            onClick={onDeal}
          >
            {canDeal ? 'Deal!' : `Pick ${4 - selectedIds.length} more`}
          </button>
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
            {replays.map((rep) => (
              <article key={rep.id} className="recent-card">
                <div className="recent-card-meta">
                  <span className={`mode-chip mode-chip-${rep.mode}`}>
                    {rep.mode === 'chaos' ? 'CHAOS' : 'LIAR KNOWS'}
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
            {MOCK_LEADERBOARD.bestLiar.slice(0, 5).map((entry, idx) => {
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
                  <span className="chalk-rank">#{idx + 1}</span>
                  <span className="chalk-name">
                    {entry.nickname} <small>({entry.modelLabel})</small>
                  </span>
                  <span className="chalk-stat">
                    {entry.rate}% <small>({entry.games}g)</small>
                  </span>
                </li>
              );
            })}
          </ul>
          <p className="chalk-footnote">
            Preview scores shown in standalone mock mode. Live board syncs with{' '}
            <a href={DEV_REALM_URL} target="_blank" rel="noopener noreferrer">
              <ChainBadgeIcon size={13} /> onyx-1 realm
            </a>
            .
          </p>
        </section>
      </div>
    </div>
  );
}
