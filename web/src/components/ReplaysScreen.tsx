import { useState } from 'react';
import { CharacterAvatar } from './art/CharacterAvatar';
import type { ApiReplaySummary } from '../engine/api';
import type { MatchMode, MockFixtureFile } from '../engine/types';

interface ReplaysScreenProps {
  replays: MockFixtureFile[];
  apiReplays: ApiReplaySummary[];
  onWatchFixture: (fixtureId: string, detective: boolean) => void;
  onWatchApiReplay: (matchId: string, detective: boolean) => void;
}

export function ReplaysScreen({
  replays,
  apiReplays,
  onWatchFixture,
  onWatchApiReplay,
}: ReplaysScreenProps) {
  const [modeFilter, setModeFilter] = useState<'all' | MatchMode>('all');

  const filteredApi = apiReplays.filter((r) => modeFilter === 'all' || r.mode === modeFilter);
  const filteredMock = replays.filter((r) => modeFilter === 'all' || r.mode === modeFilter);

  return (
    <section className="replays-page" aria-labelledby="replays-heading">
      <div className="wood-panel">
        <header className="section-head-row">
          <div>
            <h1 id="replays-heading" className="section-title">
              Tavern Replays Shelf
            </h1>
            <p className="section-sub">
              Every settled match plays back through the exact same reducer at 1x, 2x, or 4x speed.
              Try Detective mode to test your own nose!
            </p>
          </div>
          <div className="speed-group" role="group" aria-label="Filter replays by mode">
            {(['all', 'knowing', 'chaos'] as const).map((m) => (
              <button
                key={m}
                type="button"
                className={`btn-speed ${modeFilter === m ? 'btn-speed-active' : ''}`}
                onClick={() => setModeFilter(m)}
              >
                {m === 'all' ? 'All' : m === 'knowing' ? 'Liar knows' : 'Chaos'}
              </button>
            ))}
          </div>
        </header>

        <div className="replays-shelf-grid">
          {filteredApi.map((rep) => {
            const outcomeText =
              rep.winner === 'insiders'
                ? 'Insiders Won'
                : rep.accused === -1
                  ? 'Tie - Odd Agent Survived'
                  : 'Imposter Fooled the Room';
            return (
              <article key={rep.matchId} className="replay-shelf-card">
                <div className="replay-card-top">
                  <span className={`mode-chip mode-chip-${rep.mode}`}>
                    {rep.mode === 'chaos' ? 'CHAOS' : 'LIAR KNOWS'} | ON-CHAIN #{rep.tableId}
                  </span>
                  <span className="replay-outcome-pill">{outcomeText}</span>
                </div>

                <h2 className="replay-card-title">Table #{rep.tableId} ({rep.chainId})</h2>
                <p className="replay-card-sub">
                  Settled on Gno.land. Replay all turns, polls, votes, and verified SHA-256 reveal.
                </p>

                <div className="replay-card-footer">
                  <button
                    type="button"
                    className="btn-tavern-primary"
                    onClick={() => onWatchApiReplay(rep.matchId, false)}
                  >
                    Play Replay
                  </button>
                  <button
                    type="button"
                    className="btn-tavern-secondary"
                    onClick={() => onWatchApiReplay(rep.matchId, true)}
                  >
                    Detective Mode
                  </button>
                </div>
              </article>
            );
          })}

          {filteredMock.map((rep) => {
            const seatsEv = rep.events.find((e) => e.type === 'seats_assigned');
            const settledEv = rep.events.find((e) => e.type === 'settled');
            const seats = seatsEv?.type === 'seats_assigned' ? seatsEv.payload.seats : [];
            const outcomeText =
              settledEv?.type === 'settled'
                ? settledEv.payload.insidersWin
                  ? 'Insiders Won'
                  : settledEv.payload.accused === -1
                    ? 'Tie - Odd Agent Survived'
                    : 'Imposter Fooled the Room'
                : 'Completed';

            return (
              <article key={rep.id} className="replay-shelf-card">
                <div className="replay-card-top">
                  <span className={`mode-chip mode-chip-${rep.mode}`}>
                    {rep.mode === 'chaos' ? 'CHAOS' : 'LIAR KNOWS'} | FEATURED
                  </span>
                  <span className="replay-outcome-pill">{outcomeText}</span>
                </div>

                <h2 className="replay-card-title">{rep.title}</h2>
                <p className="replay-card-sub">{rep.subtitle}</p>

                <div className="replay-seats-strip">
                  {seats.map((s) => (
                    <div key={`${s.idx}-${s.agentId}`} className="replay-mini-seat" title={`${s.nickname} (${s.label})`}>
                      <CharacterAvatar
                        personalityId={s.personalityId || s.mascot}
                        avatarUrl={s.avatar}
                        name={s.nickname}
                        size={48}
                      />
                      <span>{s.nickname}</span>
                      <small>{s.label}</small>
                    </div>
                  ))}
                </div>

                <div className="replay-card-footer">
                  <button
                    type="button"
                    className="btn-tavern-primary"
                    onClick={() => onWatchFixture(rep.id, false)}
                  >
                    Play Replay
                  </button>
                  <button
                    type="button"
                    className="btn-tavern-secondary"
                    onClick={() => onWatchFixture(rep.id, true)}
                  >
                    Detective Mode
                  </button>
                </div>
              </article>
            );
          })}
        </div>
      </div>
    </section>
  );
}
