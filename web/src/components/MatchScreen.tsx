import { useEffect, useMemo, useRef, useState } from 'react';
import { ChainBadgeIcon, SoundToggleIcon } from './art/PixelIcons';
import { TavernScene } from './TavernScene';
import { RevealOverlay } from './RevealOverlay';
import { reduceMatchEvents } from '../engine/matchReducer';
import { tavernAudio } from '../engine/sound';
import { DEV_REALM_URL, EXPLORER_BASE_URL, ONYX_CHAIN_ID } from '../data/content';
import type { MatchEvent } from '../engine/types';

interface MatchScreenProps {
  title: string;
  allEvents: MatchEvent[];
  detectiveInitial: boolean;
  isMock: boolean;
  onBackHome: () => void;
  onRematch: () => void;
}

type TranscriptFilter = 'all' | 'question' | 'discussion' | 'thought' | 'poll_chain';

export function MatchScreen({
  title,
  allEvents,
  detectiveInitial,
  isMock,
  onBackHome,
  onRematch,
}: MatchScreenProps) {
  const [visibleCount, setVisibleCount] = useState(1);
  const [speed, setSpeed] = useState<1 | 2 | 4>(1);
  const [paused, setPaused] = useState(false);
  const [detective, setDetective] = useState(detectiveInitial);
  const [muted, setMuted] = useState(() => tavernAudio.isMuted());
  const [filter, setFilter] = useState<TranscriptFilter>('all');
  const [mobileSheetOpen, setMobileSheetOpen] = useState(false);
  const [bannerFlashKey, setBannerFlashKey] = useState(0);
  const prevPhaseRef = useRef('');

  // Reset playback cleanly when a new fixture or match loads
  useEffect(() => {
    setVisibleCount(Math.min(allEvents.length, 3));
    setPaused(false);
    setDetective(detectiveInitial);
    prevPhaseRef.current = '';
  }, [allEvents, detectiveInitial]);

  // Realistic playback timer through the real event stream (same path for mock & replay!)
  useEffect(() => {
    if (paused || visibleCount >= allEvents.length) return;
    const prev = allEvents[visibleCount - 1];
    const next = allEvents[visibleCount];
    const rawDelay = prev && next ? Math.max(220, next.t - prev.t) : 800;
    const clampedDelay = Math.min(2400, rawDelay);
    const delayMs = Math.max(90, Math.round(clampedDelay / speed));

    const id = window.setTimeout(() => {
      setVisibleCount((c) => Math.min(allEvents.length, c + 1));
    }, delayMs);
    return () => window.clearTimeout(id);
  }, [visibleCount, allEvents, speed, paused]);

  const visibleEvents = useMemo(
    () => allEvents.slice(0, visibleCount),
    [allEvents, visibleCount],
  );

  const view = useMemo(
    () => reduceMatchEvents(visibleEvents, detective),
    [visibleEvents, detective],
  );

  // Trigger bell & lantern pulse on phase transitions, tick sound on suspicion polls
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
      ? `${DEV_REALM_URL}:table/${view.tableId}`
      : DEV_REALM_URL;

  const explorerUrl =
    view.settled?.explorerUrl ?? `${EXPLORER_BASE_URL}/?chainId=${ONYX_CHAIN_ID}`;

  const handleToggleMute = () => {
    const next = tavernAudio.toggleMute();
    setMuted(next);
  };

  const handleSkipToReveal = () => {
    tavernAudio.unlock();
    setVisibleCount(allEvents.length);
  };

  const handleRestartReplay = () => {
    tavernAudio.unlock();
    setVisibleCount(Math.min(allEvents.length, 3));
    setPaused(false);
  };

  const progressPct =
    allEvents.length > 0 ? Math.round((visibleCount / allEvents.length) * 100) : 0;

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
              {isMock ? 'MOCK REPLAY' : 'LIVE ON-CHAIN'} | {view.phaseBanner} | {progressPct}%
            </span>
          </div>
        </div>

        <div className="topbar-controls">
          {/* Speed selector */}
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

          {/* Pause / Play control (explicit label without aria-pressed conflict) */}
          <button
            type="button"
            className="btn-tavern-small"
            onClick={() => setPaused((p) => !p)}
          >
            {paused ? 'Play' : 'Pause'}
          </button>

          {/* Skip directly to Vote Reveal for fast judging */}
          {visibleCount < allEvents.length && (
            <button
              type="button"
              className="btn-tavern-small btn-jump-reveal"
              onClick={handleSkipToReveal}
            >
              Jump to Reveal
            </button>
          )}

          {/* Detective Spoiler Toggle */}
          <button
            type="button"
            className={`btn-tavern-small ${detective ? 'btn-detective-on' : ''}`}
            onClick={() => setDetective((d) => !d)}
            title="Hide imposter mark and thoughts until reveal"
          >
            {detective ? 'Detective: ON' : 'Spectator View'}
          </button>

          {/* Sound Mute Toggle */}
          <button
            type="button"
            className="btn-tavern-icon"
            onClick={handleToggleMute}
            aria-label={muted ? 'Unmute tavern sound effects' : 'Mute tavern sound effects'}
            title={muted ? 'Sound OFF' : 'Sound ON'}
          >
            <SoundToggleIcon muted={muted} size={16} />
          </button>

          {/* On-Chain Badge linking to gnoweb & explorer */}
          <a
            href={tableUrl}
            target="_blank"
            rel="noopener noreferrer"
            className="onchain-badge"
            title={`Inspect on ${view.chainId} gnoweb`}
          >
            <ChainBadgeIcon size={15} />
            <span>{view.chainId}</span>
            {view.tableId ? <span>#{view.tableId}</span> : null}
          </a>
        </div>
      </header>

      {/* Main Split: Wide Table Scene + Transcript Drawer */}
      <div className="match-layout">
        <section className="match-stage-col" aria-label="Tavern Table Scene">
          <TavernScene
            view={view}
            speed={speed}
            paused={paused}
            detectiveMode={detective}
            bannerFlashKey={bannerFlashKey}
          />

          {/* Dramatic 8-12s Reveal Overlay once reveal + settled arrive */}
          {view.reveal && view.settled && (
            <RevealOverlay
              view={view}
              speed={speed}
              paused={paused}
              onRematch={onRematch}
              onReplay={handleRestartReplay}
            />
          )}

          {/* Bottom Narrator Ticker */}
          <footer className="narrator-ticker" aria-live="polite">
            <span className="narrator-badge">TAVERN NARRATOR</span>
            <span className="narrator-line">{view.narratorText}</span>
          </footer>
        </section>

        {/* Mobile Bottom Sheet Trigger */}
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

        {/* Transcript Side Drawer (Desktop) / Bottom Sheet (Mobile Portrait) */}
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

          {/* Semantic horizontal filter tabs */}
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
