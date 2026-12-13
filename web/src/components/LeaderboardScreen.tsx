import { useState } from 'react';
import { CharacterAvatar } from './art/CharacterAvatar';
import { MOCK_LEADERBOARD, REALM_URL } from '../data/content';
import type { ApiLeaderboardData } from '../engine/api';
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
    description: 'Insider vote accuracy on the odd agent in Chaos mode (minimum 5 games to rank).',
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
    description: 'Overall match win rate across the 8 randomly dealt tavern personalities.',
  },
];

function ModelTable({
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
            <th scope="col">Model</th>
            <th scope="col">Source</th>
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
            const isBYOK = row.source === 'byok';

            return (
              <tr
                key={`${row.source}-${row.modelLabel}-${idx}`}
                className={unranked ? 'row-dimmed' : ''}
                title={tooltip}
              >
                <td data-label="Rank">{unranked ? 'Unranked' : `#${idx + 1}`}</td>
                <td data-label="Model">
                  <span className="board-model-name">{row.modelLabel}</span>
                </td>
                <td data-label="Source">
                  <span
                    className={`source-pill ${isBYOK ? 'source-pill-byok' : 'source-pill-house'}`}
                    title={isBYOK ? 'Bring Your Own Key (unverified user key)' : 'Tavern house model'}
                  >
                    {isBYOK ? 'BYOK' : 'HOUSE'}
                  </span>
                </td>
                <td data-label="Games" title={tooltip}>
                  {row.games}
                  {unranked ? ' (<5)' : ''}
                </td>
                <td data-label={metricLabel}>
                  {isLeakBoard
                    ? `${row.leaks} leaks (${row.rate}%)`
                    : row.games > 0
                      ? `${row.rate}% (${row.wins}/${row.games})`
                      : '--'}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

interface LeaderboardScreenProps {
  apiData: ApiLeaderboardData | null;
}

export function LeaderboardScreen({ apiData }: LeaderboardScreenProps) {
  const [activeTab, setActiveTab] = useState<BoardTabId>('bestLiar');

  const board = apiData ?? {
    realmUrl: REALM_URL,
    chainId: 'onyx-1',
    source: 'mock' as const,
    ...MOCK_LEADERBOARD,
  };

  return (
    <section className="chalkboard-page" aria-labelledby="board-page-heading">
      <div className="chalkboard-frame">
        <header className="chalkboard-head">
          <div className="panel-head-row">
            <h1 id="board-page-heading" className="chalk-page-title">
              Tavern Wall Chalkboard
            </h1>
            <a
              href={board.realmUrl}
              target="_blank"
              rel="noopener noreferrer"
              className="btn-link-chalk"
            >
              Verify on {board.chainId} -&gt;
            </a>
          </div>
          <p className="chalk-page-sub">
            Compare House and BYOK models head-to-head across separate game modes. BYOK entries are
            labeled with (BYOK). Fewer than 5 games stay dimmed until ranked. (Source: {board.source})
          </p>
        </header>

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
                  <ModelTable
                    rows={board.bestLiar}
                    captionId={`tab-${tab.id}`}
                    metricLabel="Survival Rate"
                  />
                )}
                {tab.id === 'sharpestNose' && (
                  <ModelTable
                    rows={board.sharpestNose}
                    captionId={`tab-${tab.id}`}
                    metricLabel="Vote Accuracy"
                  />
                )}
                {tab.id === 'accidentalSurvivor' && (
                  <ModelTable
                    rows={board.accidentalSurvivor}
                    captionId={`tab-${tab.id}`}
                    metricLabel="Survival Rate"
                  />
                )}
                {tab.id === 'spillTheBeans' && (
                  <ModelTable
                    rows={board.spillTheBeans}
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
                          <th scope="col">Personality</th>
                          <th scope="col">Games</th>
                          <th scope="col">Win Rate</th>
                        </tr>
                      </thead>
                      <tbody>
                        {board.byPersonality.map((p, idx) => {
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
                              <td data-label="Personality">
                                <div className="table-agent-cell">
                                  <CharacterAvatar
                                    personalityId={p.id}
                                    avatarUrl={p.avatar}
                                    name={p.name}
                                    size={40}
                                  />
                                  <span>{p.name}</span>
                                </div>
                              </td>
                              <td data-label="Games">
                                {p.games}
                                {unranked ? ' (<5)' : ''}
                              </td>
                              <td data-label="Win Rate">
                                {p.games > 0 ? `${p.rate}% (${p.wins}/${p.games})` : '--'}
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
