import { useState } from 'react';
import { MascotSprite } from './art/MascotSprite';
import type { MatchMode, MockFixtureFile } from '../engine/types';

interface ReplaysScreenProps {
  replays: MockFixtureFile[];
  onWatchFixture: (fixtureId: string, detective: boolean) => void;
}

export function ReplaysScreen({ replays, onWatchFixture }: ReplaysScreenProps) {
  const [modeFilter, setModeFilter] = useState<'all' | MatchMode>('all');

  const filtered = replays.filter((r) => modeFilter === 'all' || r.mode === modeFilter);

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
          {filtered.map((rep) => {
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
                    {rep.mode === 'chaos' ? 'CHAOS' : 'LIAR KNOWS'}
                  </span>
                  <span className="replay-outcome-pill">{outcomeText}</span>
                </div>

                <h2 className="replay-card-title">{rep.title}</h2>
                <p className="replay-card-sub">{rep.subtitle}</p>

                <div className="replay-seats-strip">
                  {seats.map((s) => (
                    <div key={s.agentId} className="replay-mini-seat" title={`${s.nickname} (${s.label})`}>
                      <MascotSprite mascot={s.mascot} expression="neutral" size={44} />
                      <span>{s.nickname.split(' ')[0]}</span>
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
