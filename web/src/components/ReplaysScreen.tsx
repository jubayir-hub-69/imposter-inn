import { useState } from 'react';
import {
  formatFriendlyAbortReason,
  isFinishedReplayStatus,
  type ApiReplaySummary,
} from '../engine/api';
import type { MatchMode } from '../engine/types';

interface ReplaysScreenProps {
  apiReplays: ApiReplaySummary[];
  loading: boolean;
  replayError: string | null;
  loadingReplayKey?: string | null;
  onWatchApiReplay: (matchId: string, detective: boolean) => void;
  onDealLive: () => void;
}

export function ReplaysScreen({
  apiReplays,
  loading,
  replayError,
  loadingReplayKey = null,
  onWatchApiReplay,
  onDealLive,
}: ReplaysScreenProps) {
  const [modeFilter, setModeFilter] = useState<'all' | MatchMode>('all');

  const filteredReplays = apiReplays.filter(
    (r) => modeFilter === 'all' || r.mode === modeFilter,
  );

  return (
    <section className="replays-page" aria-labelledby="replays-heading">
      <div className="wood-panel">
        <header className="section-head-row">
          <div>
            <h1 id="replays-heading" className="section-title">
              Tavern Replays Shelf
            </h1>
            <p className="section-sub">
              Every settled live match on Gno.land plays back through the exact same reducer at 1x,
              2x, or 4x speed. Aborted deals are also archived here with their partial transcripts.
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

        {replayError && (
          <div className="deal-notice-banner" role="alert">
            <strong>Replay Error:</strong> {replayError}
          </div>
        )}

        {loading && apiReplays.length === 0 ? (
          <div className="tavern-empty-state" role="status">
            <h2 className="empty-state-title">Loading live replays...</h2>
            <p className="empty-state-copy">Fetching settled matches from the server.</p>
          </div>
        ) : apiReplays.length === 0 ? (
          <div className="tavern-empty-state">
            <h2 className="empty-state-title">No live matches recorded yet</h2>
            <p className="empty-state-copy">
              Deal a live table on Gno.land to record the first on-chain replay. Every settled game
              is archived automatically with full turn transcripts, suspicion polls, and SHA-256
              commitment proof.
            </p>
            <div className="empty-state-actions">
              <button type="button" className="btn-tavern-primary" onClick={onDealLive}>
                Deal a Live Match
              </button>
            </div>
          </div>
        ) : filteredReplays.length === 0 ? (
          <div className="tavern-empty-state">
            <h2 className="empty-state-title">
              No {modeFilter === 'chaos' ? 'Chaos' : 'Liar knows'} replays yet
            </h2>
            <p className="empty-state-copy">
              No settled live matches in this mode have been recorded yet.
            </p>
            <div className="empty-state-actions">
              <button
                type="button"
                className="btn-tavern-secondary"
                onClick={() => setModeFilter('all')}
              >
                Show All Replays
              </button>
              <button type="button" className="btn-tavern-primary" onClick={onDealLive}>
                Deal a Live Match
              </button>
            </div>
          </div>
        ) : (
          <div className="replays-shelf-grid">
            {filteredReplays.map((rep) => {
              const isAborted = rep.status === 'aborted' || !isFinishedReplayStatus(rep.status);
              const outcomeText =
                rep.winner === 'insiders'
                  ? 'Insiders Won'
                  : rep.accused === -1
                    ? 'Tie - Odd Agent Survived'
                    : 'Imposter Fooled the Room';

              if (isAborted) {
                return (
                  <article
                    key={rep.matchId}
                    className="replay-shelf-card replay-shelf-card-aborted"
                  >
                    <div className="replay-card-top">
                      <span className={`mode-chip mode-chip-${rep.mode}`}>
                        {rep.mode === 'chaos' ? 'CHAOS' : 'LIAR KNOWS'}
                        {rep.tableId > 0 ? ` | TABLE #${rep.tableId}` : ''}
                      </span>
                      <span className="replay-status-badge replay-badge-aborted">ABORTED</span>
                    </div>

                    <h2 className="replay-card-title">
                      {rep.tableId > 0
                        ? `Table #${rep.tableId} (${rep.chainId || 'gnoland-1'})`
                        : `Aborted Table (${rep.chainId || 'gnoland-1'})`}
                    </h2>
                    <p className="replay-card-sub replay-abort-reason">
                      {formatFriendlyAbortReason(rep.abortReason)}
                    </p>

                    <div className="replay-card-footer">
                      <button
                        type="button"
                        className="btn-tavern-secondary"
                        disabled={loadingReplayKey !== null}
                        aria-busy={loadingReplayKey === `${rep.matchId}:std`}
                        onClick={() => onWatchApiReplay(rep.matchId, false)}
                      >
                        {loadingReplayKey === `${rep.matchId}:std`
                          ? 'Loading...'
                          : 'Inspect Transcript'}
                      </button>
                    </div>
                  </article>
                );
              }

              return (
                <article key={rep.matchId} className="replay-shelf-card">
                  <div className="replay-card-top">
                    <span className={`mode-chip mode-chip-${rep.mode}`}>
                      {rep.mode === 'chaos' ? 'CHAOS' : 'LIAR KNOWS'} | ON-CHAIN #{rep.tableId}
                    </span>
                    <span className="replay-outcome-pill">{outcomeText}</span>
                  </div>

                  <h2 className="replay-card-title">
                    Table #{rep.tableId} ({rep.chainId})
                  </h2>
                  <p className="replay-card-sub">
                    Settled on Gno.land. Replay all turns, polls, votes, and verified SHA-256
                    reveal.
                  </p>

                  <div className="replay-card-footer">
                    <button
                      type="button"
                      className="btn-tavern-primary"
                      disabled={loadingReplayKey !== null}
                      aria-busy={loadingReplayKey === `${rep.matchId}:std`}
                      onClick={() => onWatchApiReplay(rep.matchId, false)}
                    >
                      {loadingReplayKey === `${rep.matchId}:std` ? 'Loading...' : 'Play Replay'}
                    </button>
                    <button
                      type="button"
                      className="btn-tavern-secondary"
                      disabled={loadingReplayKey !== null}
                      aria-busy={loadingReplayKey === `${rep.matchId}:det`}
                      onClick={() => onWatchApiReplay(rep.matchId, true)}
                    >
                      {loadingReplayKey === `${rep.matchId}:det`
                        ? 'Loading...'
                        : 'Detective Mode'}
                    </button>
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </div>
    </section>
  );
}
