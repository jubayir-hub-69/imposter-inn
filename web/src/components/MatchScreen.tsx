import { useEffect, useMemo, useRef, useState } from 'react';
import { ChainBadgeIcon, SoundToggleIcon } from './art/PixelIcons';
import { TavernScene } from './TavernScene';
import { RevealOverlay } from './RevealOverlay';
import { DEFAULT_NARRATOR_LINES } from '../data/content';
import { reduceMatchEvents } from '../engine/matchReducer';
import { abortLiveMatch, formatFriendlyAbortReason, subscribeMatchSSE } from '../engine/api';
import { tavernAudio } from '../engine/sound';
import type { MatchEvent, MatchMode, MatchStatus } from '../engine/types';

interface MatchScreenProps {
  title: string;
  allEvents: MatchEvent[];
  liveMatchId?: string;
  modeInitial?: MatchMode;
  replayStatus?: MatchStatus;
  replayAbortReason?: string;
  narratorCatalog?: Record<string, string[]>;
  realmUrl: string;
  explorerBaseUrl: string;
  chainId: string;
  detectiveInitial: boolean;
  onBackHome: () => void;
  onRematch: () => void;
  onMatchSettled?: () => void;
  onMatchAborted?: () => void;
}

type TranscriptFilter = 'all' | 'question' | 'discussion' | 'thought' | 'poll_chain';

export function MatchScreen({
  title,
  allEvents,
  liveMatchId,
  modeInitial = 'knowing',
  replayStatus,
  replayAbortReason,
  narratorCatalog = DEFAULT_NARRATOR_LINES,
  realmUrl,
  explorerBaseUrl,
  chainId,
  detectiveInitial,
  onBackHome,
  onRematch,
  onMatchSettled,
  onMatchAborted,
}: MatchScreenProps) {
  const [liveEvents, setLiveEvents] = useState<MatchEvent[]>([]);
  const [liveEnded, setLiveEnded] = useState(false);
  const [streamError, setStreamError] = useState(false);
  const [replayingLive, setReplayingLive] = useState(false);
  const [aborting, setAborting] = useState(false);
  const [abortedDismissed, setAbortedDismissed] = useState(false);

  const [visibleCount, setVisibleCount] = useState(1);
  const [speed, setSpeed] = useState<1 | 2 | 4>(1);
  const [paused, setPaused] = useState(false);
  const [detective, setDetective] = useState(detectiveInitial);
  const [muted, setMuted] = useState(() => tavernAudio.isMuted());
  const [filter, setFilter] = useState<TranscriptFilter>('all');
  const [mobileSheetOpen, setMobileSheetOpen] = useState(false);
  const [bannerFlashKey, setBannerFlashKey] = useState(0);
  const prevPhaseRef = useRef('');
  const prevLastSeqRef = useRef(0);
  const settledNotifiedRef = useRef(false);
  const abortedNotifiedRef = useRef(false);
  const onSettledRef = useRef(onMatchSettled);
  onSettledRef.current = onMatchSettled;
  const onAbortedRef = useRef(onMatchAborted);
  onAbortedRef.current = onMatchAborted;

  const isLiveStream = Boolean(liveMatchId) && !replayingLive;
  const sourceEvents = liveMatchId ? liveEvents : allEvents;
  const isAbortedArchive = !isLiveStream && replayStatus === 'aborted';

  useEffect(() => {
    if (!liveMatchId) return;
    setLiveEvents([]);
    setLiveEnded(false);
    setStreamError(false);
    setReplayingLive(false);
    setAborting(false);
    setAbortedDismissed(false);
    setDetective(detectiveInitial);
    settledNotifiedRef.current = false;
    abortedNotifiedRef.current = false;
    prevPhaseRef.current = '';
    prevLastSeqRef.current = 0;

    const unsubscribe = subscribeMatchSSE(liveMatchId, {
      onEvent: (ev) => {
        setStreamError(false);
        setLiveEvents((prev) => {
          if (prev.some((p) => p.seq === ev.seq)) return prev;
          return [...prev, ev];
        });
        if (ev.type === 'settled' && !settledNotifiedRef.current) {
          settledNotifiedRef.current = true;
          onSettledRef.current?.();
        }
        if (ev.type === 'aborted' && !abortedNotifiedRef.current) {
          abortedNotifiedRef.current = true;
          onAbortedRef.current?.();
        }
      },
      onComplete: () => {
        setLiveEnded(true);
      },
      onError: () => {
        setLiveEnded(true);
        setStreamError(true);
      },
    });
    return unsubscribe;
  }, [liveMatchId, detectiveInitial]);

  useEffect(() => {
    if (isLiveStream) return;
    setVisibleCount(Math.min(sourceEvents.length, 3));
    setPaused(false);
    setAbortedDismissed(false);
    setDetective(detectiveInitial);
    prevPhaseRef.current = '';
    prevLastSeqRef.current = 0;
  }, [allEvents, detectiveInitial, isLiveStream, replayingLive]);

  useEffect(() => {
    if (isLiveStream || paused || visibleCount >= sourceEvents.length) return;
    const prev = sourceEvents[visibleCount - 1];
    const next = sourceEvents[visibleCount];
    const rawDelay = prev && next ? Math.max(220, next.t - prev.t) : 800;
    const clampedDelay = Math.min(2400, rawDelay);
    const delayMs = Math.max(90, Math.round(clampedDelay / speed));

    const id = window.setTimeout(() => {
      setVisibleCount((c) => Math.min(sourceEvents.length, c + 1));
    }, delayMs);
    return () => window.clearTimeout(id);
  }, [isLiveStream, visibleCount, sourceEvents, speed, paused]);

  const visibleEvents = useMemo(
    () => (isLiveStream ? liveEvents : sourceEvents.slice(0, visibleCount)),
    [isLiveStream, liveEvents, sourceEvents, visibleCount],
  );

  const view = useMemo(
    () => reduceMatchEvents(visibleEvents, detective, narratorCatalog, modeInitial),
    [visibleEvents, detective, narratorCatalog, modeInitial],
  );

  // Trigger CC0 Kenney audio cues on phase changes, card deals, question scrolls, and polls
  useEffect(() => {
    const key = `${view.phase}-${view.round}`;
    if (prevPhaseRef.current && prevPhaseRef.current !== key) {
      setBannerFlashKey((k) => k + 1);
      if (view.phase === 'polling') {
        tavernAudio.playTick();
      } else if (view.phase !== 'settled') {
        tavernAudio.playBell();
      }
    }
    prevPhaseRef.current = key;
  }, [view.phase, view.round]);

  useEffect(() => {
    if (view.lastEventSeq <= prevLastSeqRef.current) return;
    prevLastSeqRef.current = view.lastEventSeq;
    if (view.lastEventType === 'personality_dealt') {
      tavernAudio.playCardDeal();
    } else if (view.lastEventType === 'question_asked') {
      tavernAudio.playScroll();
    } else if (view.lastEventType === 'suspicion_poll') {
      tavernAudio.playTick();
    }
  }, [view.lastEventSeq, view.lastEventType]);

  const filteredTranscript = useMemo(() => {
    return view.transcript.filter((item) => {
      if (filter === 'all') return true;
      if (filter === 'question') return item.category === 'question';
      if (filter === 'discussion') return item.category === 'discussion';
      if (filter === 'thought') return item.category === 'thought';
      return item.category === 'poll' || item.category === 'vote' || item.category === 'chain';
    });
  }, [view.transcript, filter]);

  const tableUrl = view.settled?.tableUrl
    ? view.settled.tableUrl
    : view.tableId
      ? `${realmUrl}:table/${view.tableId}`
      : realmUrl;

  const explorerUrl =
    view.settled?.explorerUrl ?? `${explorerBaseUrl}/?chainId=${encodeURIComponent(chainId)}`;

  const handleToggleMute = () => {
    const next = tavernAudio.toggleMute();
    setMuted(next);
  };

  const handleSkipToReveal = () => {
    tavernAudio.unlock();
    setVisibleCount(sourceEvents.length);
  };

  const handleRestartReplay = () => {
    tavernAudio.unlock();
    if (liveMatchId) {
      setReplayingLive(true);
    }
    setVisibleCount(Math.min(sourceEvents.length, 3));
    setPaused(false);
  };

  const handleAbortLive = async () => {
    if (!liveMatchId || aborting) return;
    setAborting(true);
    await abortLiveMatch(liveMatchId);
  };

  const progressPct =
    !isLiveStream && sourceEvents.length > 0
      ? Math.round((visibleCount / sourceEvents.length) * 100)
      : 0;

  return (
    <div className="match-screen">
      {/* Top Bar */}
      <header className="match-topbar">
        <div className="topbar-left">
          <button type="button" className="btn-tavern-small" onClick={onBackHome}>
            &lt;- Tavern
          </button>
          <div className="match-title-group">
            <h1 className="match-heading">{title}</h1>
            <span className="match-submeta">
              {isLiveStream ? (
                <>
                  LIVE ON-CHAIN |{' '}
                  {view.chainStatus && view.chainStatus.state !== 'confirmed'
                    ? view.chainStatus.message
                    : view.phaseBanner}{' '}
                  | {view.chainTxs.length} txs
                </>
              ) : isAbortedArchive || view.phase === 'aborted' ? (
                <>
                  ABORTED ARCHIVE | {view.phaseBanner} | {progressPct}%
                </>
              ) : (
                <>
                  ON-CHAIN REPLAY | {view.phaseBanner} | {progressPct}%
                </>
              )}
            </span>
          </div>
        </div>

        <div className="topbar-controls">
          {!isLiveStream && (
            <>
              <div className="speed-group" role="group" aria-label="Playback speed">
                {([1, 2, 4] as const).map((s) => (
                  <button
                    key={s}
                    type="button"
                    className={`btn-speed ${speed === s ? 'btn-speed-active' : ''}`}
                    onClick={() => setSpeed(s)}
                  >
                    {s}x
                  </button>
                ))}
              </div>

              <button
                type="button"
                className="btn-tavern-small"
                onClick={() => setPaused((p) => !p)}
              >
                {paused ? 'Play' : 'Pause'}
              </button>

              {visibleCount < sourceEvents.length && (
                <button
                  type="button"
                  className="btn-tavern-small btn-jump-reveal"
                  onClick={handleSkipToReveal}
                >
                  {isAbortedArchive ? 'Jump to End' : 'Jump to Reveal'}
                </button>
              )}
            </>
          )}

          {isLiveStream && !liveEnded && (
            <button
              type="button"
              className="btn-tavern-small btn-jump-reveal"
              disabled={aborting}
              onClick={handleAbortLive}
            >
              {aborting ? 'Ending...' : 'End Match'}
            </button>
          )}

          <button
            type="button"
            className={`btn-tavern-small ${detective ? 'btn-detective-on' : ''}`}
            disabled={isLiveStream && detectiveInitial && !view.reveal && !view.abortedReason}
            onClick={() => setDetective((d) => !d)}
            title={
              isLiveStream && detectiveInitial && !view.reveal && !view.abortedReason
                ? 'Server is withholding spoilers until reveal in Detective mode'
                : 'Hide imposter mark and thoughts until reveal'
            }
          >
            {detective ? 'Detective: ON' : 'Spectator View'}
          </button>

          <button
            type="button"
            className="btn-tavern-icon"
            onClick={handleToggleMute}
            aria-label={muted ? 'Unmute tavern sound effects' : 'Mute tavern sound effects'}
            title={muted ? 'Sound OFF' : 'Sound ON'}
          >
            <SoundToggleIcon muted={muted} size={16} />
          </button>

          <a
            href={tableUrl}
            target="_blank"
            rel="noopener noreferrer"
            className="onchain-badge"
            title={`Inspect on ${view.chainId || chainId} gnoweb`}
          >
            <ChainBadgeIcon size={15} />
            <span>{view.chainId || chainId}</span>
            {view.tableId ? <span>#{view.tableId}</span> : null}
          </a>
        </div>
      </header>

      {/* Main Split: Wide Animated Tavern Scene + Clean Transcript Drawer */}
      <div className="match-layout">
        <section className="match-stage-col" aria-label="Tavern Table Scene">
          <TavernScene
            view={view}
            chainId={chainId}
            speed={isLiveStream ? 1 : speed}
            paused={isLiveStream ? false : paused}
            detectiveMode={detective}
            bannerFlashKey={bannerFlashKey}
          />

          {isLiveStream && view.seats.length === 0 && streamError && !view.abortedReason && (
            <div className="live-aborted-banner" role="alert">
              <span className="aborted-banner-badge">CONNECTION CLOSED</span>
              <strong>Live stream disconnected</strong>
              <span>The live match event stream closed before seats were dealt.</span>
              <div className="aborted-actions">
                <button type="button" className="btn-tavern-primary" onClick={onRematch}>
                  Deal Again
                </button>
                <button type="button" className="btn-tavern-secondary" onClick={onBackHome}>
                  Back to Tavern
                </button>
              </div>
            </div>
          )}

          {(view.abortedReason || (isAbortedArchive && sourceEvents.length === 0)) &&
            !abortedDismissed && (
              <div className="live-aborted-banner" role="alert">
                <span className="aborted-banner-badge">MATCH ABORTED</span>
                <strong>Table closed early</strong>
                <p className="aborted-reason-text">
                  {view.abortedReason || formatFriendlyAbortReason(replayAbortReason)}
                </p>
                {isLiveStream && (
                  <p className="aborted-footnote">
                    Partial events are archived in Replays and this deal did not count against your
                    hourly limit.
                  </p>
                )}
                <div className="aborted-actions">
                  <button type="button" className="btn-tavern-primary" onClick={onRematch}>
                    Deal Again
                  </button>
                  <button type="button" className="btn-tavern-secondary" onClick={onBackHome}>
                    Back to Tavern
                  </button>
                  {view.transcript.length > 0 && (
                    <button
                      type="button"
                      className="btn-tavern-small"
                      onClick={() => setAbortedDismissed(true)}
                    >
                      Inspect Table
                    </button>
                  )}
                </div>
              </div>
            )}

          {(view.abortedReason || isAbortedArchive) && abortedDismissed && (
            <div className="replay-aborted-strip" role="status">
              <span className="replay-status-badge replay-badge-aborted">ABORTED</span>
              <span className="replay-aborted-strip-text">
                {view.abortedReason || formatFriendlyAbortReason(replayAbortReason)}
              </span>
              <button type="button" className="btn-tavern-small" onClick={onBackHome}>
                Back to Tavern
              </button>
            </div>
          )}

          {view.reveal && view.settled && (
            <RevealOverlay
              view={view}
              speed={isLiveStream ? 1 : speed}
              paused={isLiveStream ? false : paused}
              onRematch={onRematch}
              onReplay={handleRestartReplay}
            />
          )}

          <footer className="narrator-ticker" aria-live="polite">
            <span className="narrator-badge">TAVERN NARRATOR</span>
            <span className="narrator-line">{view.narratorText}</span>
          </footer>
        </section>

        <div className="mobile-sheet-bar">
          <button
            type="button"
            className="btn-tavern-secondary mobile-sheet-toggle"
            onClick={() => setMobileSheetOpen((o) => !o)}
          >
            {mobileSheetOpen
              ? 'Close Transcript'
              : `Open Transcript (${view.transcript.length})`}
          </button>
        </div>

        <aside
          className={`transcript-drawer ${mobileSheetOpen ? 'drawer-open' : ''}`}
          aria-label="Match Transcript"
        >
          <div className="drawer-header">
            <h2 className="drawer-title">Transcript</h2>
            <a
              href={explorerUrl}
              target="_blank"
              rel="noopener noreferrer"
              className="drawer-explorer-link"
            >
              Explorer -&gt;
            </a>
          </div>

          <div className="filter-tablist" role="tablist" aria-label="Transcript filters">
            {(
              [
                ['all', 'All'],
                ['question', 'Q&A'],
                ['discussion', 'Discuss'],
                ['thought', 'Thoughts'],
                ['poll_chain', 'Polls & Chain'],
              ] as const
            ).map(([key, label]) => (
              <button
                key={key}
                type="button"
                role="tab"
                aria-selected={filter === key}
                className="filter-tab"
                onClick={() => setFilter(key)}
              >
                {label}
              </button>
            ))}
          </div>

          <div className="transcript-list">
            {filteredTranscript.length === 0 ? (
              <p className="transcript-empty">
                {filter === 'thought' && detective && !view.reveal
                  ? 'Thoughts stay hidden in Detective mode until the reveal!'
                  : 'Waiting for tavern chatter...'}
              </p>
            ) : (
              filteredTranscript.map((item) => (
                <article
                  key={item.seq}
                  className={`transcript-entry entry-${item.category}`}
                >
                  <div className="entry-meta">
                    <span className="entry-label">{item.label}</span>
                    <span className="entry-seq">#{item.seq}</span>
                  </div>
                  <p className="entry-text">{item.text}</p>
                </article>
              ))
            )}
          </div>
        </aside>
      </div>
    </div>
  );
}
