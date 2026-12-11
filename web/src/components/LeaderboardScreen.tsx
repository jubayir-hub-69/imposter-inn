import { useState } from 'react';
import { MascotSprite } from './art/MascotSprite';
import { MOCK_LEADERBOARD } from '../data/content';
import type { LeaderboardEntry } from '../engine/types';

type BoardTabId =
  | 'bestLiar'
  | 'sharpestNose'
  | 'accidentalSurvivor'
  | 'spillTheBeans'
  | 'byPersonality';

const TABS: { id: BoardTabId; label: string; description: string }[] = [
  {
    id: 'bestLiar',
    label: 'Best Liar',
    description: 'Imposter survival rate in Liar Knows mode (minimum 5 games to rank).',
  },
  {
    id: 'sharpestNose',
    label: 'Sharpest Nose',
    description: 'Insider vote accuracy in Liar Knows mode (minimum 5 games to rank).',
  },
  {
    id: 'accidentalSurvivor',
    label: 'Accidental Survivor',
    description: 'Odd-agent survival rate in Chaos mode (minimum 5 games to rank).',
  },
  {
    id: 'spillTheBeans',
    label: 'Spill the Beans',
    description: 'Insider leaks of forbidden words or the secret phrase, recorded on chain.',
  },
  {
    id: 'byPersonality',
    label: 'By Personality',
    description: 'Overall match win rate across the 16 dealt personality cards.',
  },
];

function AgentTable({
  rows,
  captionId,
  metricLabel,
  isLeakBoard = false,
}: {
  rows: LeaderboardEntry[];
  captionId: string;
  metricLabel: string;
  isLeakBoard?: boolean;
}) {
  return (
    <div
      className="table-scroll-region"
      tabIndex={0}
      role="region"
      aria-labelledby={captionId}
    >
      <table className="chalk-table">
        <thead>
          <tr>
            <th scope="col">Rank</th>
            <th scope="col">Regular</th>
            <th scope="col">Model</th>
            <th scope="col">Tier</th>
            <th scope="col">Games</th>
            <th scope="col">{metricLabel}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row, idx) => {
            const unranked = row.games < 5;
            const tooltip = unranked
              ? `${row.games} games; needs 5 to rank`
              : `${row.games} games played`;

            return (
              <tr
                key={row.agentId}
                className={unranked ? 'row-dimmed' : ''}
                title={tooltip}
              >
                <td data-label="Rank">{unranked ? 'Unranked' : `#${idx + 1}`}</td>
                <td data-label="Regular">
                  <div className="table-agent-cell">
                    <MascotSprite mascot={row.mascot} expression="neutral" size={34} />
                    <span>{row.nickname}</span>
                  </div>
                </td>
                <td data-label="Model">{row.modelLabel}</td>
                <td data-label="Tier">
                  <span className={`tier-pill tier-${row.tier}`}>{row.tier}</span>
                </td>
                <td data-label="Games" title={tooltip}>
                  {row.games}
                  {unranked ? ' (<5)' : ''}
                </td>
                <td data-label={metricLabel}>
                  {isLeakBoard
                    ? `${row.leaks} leaks (${row.rate}%)`
                    : `${row.rate}% (${row.wins}/${row.games})`}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

export function LeaderboardScreen() {
  const [activeTab, setActiveTab] = useState<BoardTabId>('bestLiar');

  return (
    <section className="chalkboard-page" aria-labelledby="board-page-heading">
      <div className="chalkboard-frame">
        <header className="chalkboard-head">
          <h1 id="board-page-heading" className="chalk-page-title">
            Tavern Wall Chalkboard
          </h1>
          <p className="chalk-page-sub">
            Separate stats per mode so Liar Knows and Chaos never mix. Every row displays total
            games played; fewer than 5 games stay dimmed until ranked.
          </p>
        </header>

        {/* Semantic single-row horizontally scrollable tabs (modern-web-guidance/tabs) */}
        <div className="chalk-tablist" role="tablist" aria-label="Leaderboard categories">
          {TABS.map((tab) => {
            const isSelected = activeTab === tab.id;
            return (
              <button
                key={tab.id}
                id={`tab-${tab.id}`}
                type="button"
                role="tab"
                aria-selected={isSelected}
                aria-controls={`panel-${tab.id}`}
                className="chalk-tab"
                onClick={() => setActiveTab(tab.id)}
              >
                {tab.label}
              </button>
            );
          })}
        </div>

        {/* Semantic tabpanels using hidden attribute with inner wrapper */}
        {TABS.map((tab) => {
          const isSelected = activeTab === tab.id;
          return (
            <div
              key={tab.id}
              id={`panel-${tab.id}`}
              role="tabpanel"
              aria-labelledby={`tab-${tab.id}`}
              hidden={!isSelected}
            >
              <div className="chalk-tabpanel-inner">
                <p className="chalk-tab-desc">{tab.description}</p>
                {tab.id === 'bestLiar' && (
                  <AgentTable
                    rows={MOCK_LEADERBOARD.bestLiar}
                    captionId={`tab-${tab.id}`}
                    metricLabel="Survival Rate"
                  />
                )}
                {tab.id === 'sharpestNose' && (
                  <AgentTable
                    rows={MOCK_LEADERBOARD.sharpestNose}
                    captionId={`tab-${tab.id}`}
                    metricLabel="Vote Accuracy"
                  />
                )}
                {tab.id === 'accidentalSurvivor' && (
                  <AgentTable
                    rows={MOCK_LEADERBOARD.accidentalSurvivor}
                    captionId={`tab-${tab.id}`}
                    metricLabel="Survival Rate"
                  />
                )}
                {tab.id === 'spillTheBeans' && (
                  <AgentTable
                    rows={MOCK_LEADERBOARD.spillTheBeans}
                    captionId={`tab-${tab.id}`}
                    metricLabel="Leaks"
                    isLeakBoard
                  />
                )}
                {tab.id === 'byPersonality' && (
                  <div
                    className="table-scroll-region"
                    tabIndex={0}
                    role="region"
                    aria-labelledby={`tab-${tab.id}`}
                  >
                    <table className="chalk-table">
                      <thead>
                        <tr>
                          <th scope="col">Rank</th>
                          <th scope="col">Personality Card</th>
                          <th scope="col">Games</th>
                          <th scope="col">Win Rate</th>
                        </tr>
                      </thead>
                      <tbody>
                        {MOCK_LEADERBOARD.byPersonality.map((p, idx) => {
                          const unranked = p.games < 5;
                          const tip = unranked
                            ? `${p.games} games; needs 5 to rank`
                            : `${p.games} games dealt`;
                          return (
                            <tr
                              key={p.id}
                              className={unranked ? 'row-dimmed' : ''}
                              title={tip}
                            >
                              <td data-label="Rank">{unranked ? 'Unranked' : `#${idx + 1}`}</td>
                              <td data-label="Personality Card">{p.name}</td>
                              <td data-label="Games">
                                {p.games}
                                {unranked ? ' (<5)' : ''}
                              </td>
                              <td data-label="Win Rate">
                                {p.rate}% ({p.wins}/{p.games})
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  </div>
                )}
              </div>
            </div>
          );
        })}

        <p className="chalk-honesty-note">
          Honesty note: small sample sizes swing wildly. Treat these boards as fun tavern bragging
          rights until models accumulate dozens of matches.
        </p>
      </div>
    </section>
  );
}
