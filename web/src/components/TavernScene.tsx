import { useEffect, useState } from 'react';
import {
  BeanIcon,
  MaskIcon,
  PointingHandIcon,
  ScrollIcon,
} from './art/PixelIcons';
import { CharacterAvatar } from './art/CharacterAvatar';
import { tavernAudio } from '../engine/sound';
import type { MatchViewState, SeatState } from '../engine/matchReducer';

interface TypewriterTextProps {
  text: string;
  seq: number;
  speed: number;
  paused: boolean;
  onTypingChange?: (typing: boolean) => void;
}

function TypewriterText({ text, seq, speed, paused, onTypingChange }: TypewriterTextProps) {
  const [count, setCount] = useState(0);

  useEffect(() => {
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      setCount(text.length);
      onTypingChange?.(false);
      return;
    }
    setCount(0);
    onTypingChange?.(text.length > 0);
  }, [seq, text, onTypingChange]);

  useEffect(() => {
    if (paused || count >= text.length) {
      if (count >= text.length) onTypingChange?.(false);
      return;
    }
    const intervalMs = Math.max(8, Math.round(25 / Math.max(1, speed))); // ~40 chars/sec at 1x
    const id = window.setTimeout(() => {
      setCount((c) => {
        const next = Math.min(text.length, c + 1);
        if (next % 5 === 1) {
          tavernAudio.playBlip(390 + (seq % 5) * 30);
        }
        return next;
      });
    }, intervalMs);
    return () => window.clearTimeout(id);
  }, [count, text, seq, speed, paused, onTypingChange]);

  return (
    <span className="typewriter-box">
      <span className="typewriter-ghost" aria-hidden="true">
        {text}
      </span>
      <span className="typewriter-live">{text.slice(0, count)}</span>
    </span>
  );
}

interface SeatCardProps {
  seat: SeatState;
  positionClass: string;
  isActive: boolean;
  speed: number;
  paused: boolean;
  showImposterBadge: boolean;
  showThought: boolean;
  pointingTargetName: string | null;
  pointingConfidence: number;
}

function SeatCard({
  seat,
  positionClass,
  isActive,
  speed,
  paused,
  showImposterBadge,
  showThought,
  pointingTargetName,
  pointingConfidence,
}: SeatCardProps) {
  const [isTyping, setIsTyping] = useState(false);

  const suspicionTier =
    seat.suspicion >= 65 ? 'high' : seat.suspicion >= 30 ? 'mid' : 'low';
  const charName = seat.personality?.name || seat.info.nickname || `Seat ${seat.info.idx + 1}`;
  const isBYOK = seat.info.source === 'byok';
  const isDealt = seat.personality !== null;
  const availIssue = seat.availability && !seat.availability.available ? seat.availability : null;
  const availLabel = availIssue
    ? availIssue.status === 'out_of_credit'
      ? 'OUT OF CREDIT'
      : availIssue.status === 'rate_limited'
        ? 'RATE LIMITED'
        : availIssue.status === 'auth_error'
          ? 'AUTH ERROR'
          : 'UNAVAILABLE'
    : null;

  return (
    <div
      className={`seat-slot ${positionClass} ${isActive ? 'seat-active' : ''} ${seat.leaked ? 'seat-leaked' : ''} ${isDealt ? 'seat-dealt' : ''} ${availIssue ? 'seat-avail-down' : ''}`}
      data-seat={seat.info.idx}
    >
      {/* Thought bubble (Spectator mode only; withheld in Detective mode until reveal) */}
      {showThought && seat.thought && (
        <div
          className="thought-bubble"
          role="note"
          aria-label={`${charName} private thought`}
        >
          <span className="bubble-tag">INNER VOICE</span>
          <p className="bubble-text">{seat.thought.text}</p>
        </div>
      )}

      {/* Speech bubble (parchment style with comic tail, plain text only, zero layout shift) */}
      {seat.speech && (
        <div
          className={`speech-bubble ${isActive ? 'speech-current' : 'speech-recent'} ${seat.speech.isFallback ? 'speech-fallback' : ''}`}
          aria-live={isActive ? 'polite' : 'off'}
        >
          <span className="bubble-tag">
            {seat.speech.kind === 'question'
              ? 'ASKS'
              : seat.speech.kind === 'answer'
                ? 'ANSWERS'
                : 'SAYS'}
          </span>
          <p className="bubble-text">
            {isActive ? (
              <TypewriterText
                text={seat.speech.text}
                seq={seat.speech.seq}
                speed={speed}
                paused={paused}
                onTypingChange={setIsTyping}
              />
            ) : (
              seat.speech.text
            )}
          </p>
          {seat.speech.isFallback && (
            <span className="fallback-pill">Fallback used</span>
          )}
        </div>
      )}

      {/* Character Medallion + Nameplate + Dealable Card + Suspicion Bar */}
      <div className="seat-avatar-row">
        <div className="mascot-pedestal">
          <CharacterAvatar
            personalityId={seat.personality?.id || seat.info.personalityId || seat.info.mascot}
            avatarUrl={seat.personality?.avatar || seat.info.avatar}
            name={charName}
            expression={seat.expression}
            isTalking={isActive && isTyping}
            faceDown={!isDealt}
            size={90}
          />
          {seat.leaked && (
            <div className="bean-splash-tag" role="status">
              <BeanIcon size={15} />
              <span>Spilled!</span>
            </div>
          )}
        </div>

        <div className="seat-meta">
          <div className="nameplate">
            <div className="nameplate-top">
              <span className="seat-index">P{seat.info.idx + 1}</span>
              <span className="seat-nickname">{isDealt ? charName : 'Dealing...'}</span>
              {showImposterBadge && seat.isImposter && (
                <span className="imposter-mask-badge" title="Imposter (spectator view)">
                  <MaskIcon size={14} />
                  <span className="sr-only">Imposter</span>
                </span>
              )}
            </div>
            <div className="seat-model-row">
              <span className="seat-model">{seat.info.label}</span>
              {isBYOK && <span className="source-pill-byok">BYOK</span>}
              {availLabel && (
                <span
                  className={`seat-health-pill seat-health-${availIssue?.status || 'unavailable'}`}
                  title={availIssue?.reason || 'Agent unavailable'}
                >
                  {availLabel}
                </span>
              )}
            </div>
            {availIssue?.reason && (
              <p className="seat-health-note" role="status">
                {availIssue.reason}
              </p>
            )}
          </div>

          {/* Flip-dealt ornate personality card */}
          <div className={`personality-card ${isDealt ? 'card-flipped' : ''}`}>
            <div className="card-inner">
              <div className="card-face card-back">
                <img
                  src="/assets/card-back.webp"
                  alt=""
                  width={22}
                  height={32}
                  className="mini-card-back-art"
                />
                <span>SHUFFLING CARD</span>
              </div>
              <div className="card-face card-front">
                <span className="card-label">DEALT CARD</span>
                <span className="card-name">
                  {seat.personality ? seat.personality.name : '...'}
                </span>
              </div>
            </div>
          </div>

          {/* Suspicion bar (GPU transform: scaleX) */}
          <div className="suspicion-meter" aria-label={`Suspicion ${seat.suspicion}%`}>
            <div className="suspicion-header">
              <span>SUSPICION</span>
              <span>{seat.suspicion}%</span>
            </div>
            <div className="suspicion-track">
              <div
                className={`suspicion-fill suspicion-${suspicionTier}`}
                style={{ transform: `scaleX(${Math.max(0.03, seat.suspicion / 100)})` }}
              />
            </div>
          </div>

          {/* Pointing hand with confidence pips */}
          {pointingTargetName && (
            <div className="poll-pointer">
              <PointingHandIcon
                size={16}
                direction={seat.info.idx % 2 === 1 ? 'left' : 'right'}
              />
              <span className="poll-pointer-text">
                Points at {pointingTargetName}
              </span>
              <span
                className="confidence-pips"
                aria-label={`Confidence ${pointingConfidence} out of 5`}
              >
                {[1, 2, 3, 4, 5].map((lvl) => (
                  <i
                    key={lvl}
                    className={lvl <= pointingConfidence ? 'pip-on' : 'pip-off'}
                  />
                ))}
              </span>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

interface TavernSceneProps {
  view: MatchViewState;
  chainId?: string;
  speed: number;
  paused: boolean;
  detectiveMode: boolean;
  bannerFlashKey: number;
}

const SEAT_POSITIONS = ['seat-tl', 'seat-tr', 'seat-bl', 'seat-br'];

export function TavernScene({
  view,
  chainId,
  speed,
  paused,
  detectiveMode,
  bannerFlashKey,
}: TavernSceneProps) {
  const showSpoilers = !detectiveMode || view.reveal !== null;
  const secretWord = view.secretWord || view.roles?.secret || view.reveal?.secret || '';
  const activeChainId = (view.chainId || chainId || 'gnoland-1').toUpperCase();
  const activeChainStatus =
    view.chainStatus && view.chainStatus.state !== 'confirmed' && !view.abortedReason
      ? view.chainStatus
      : null;
  const activeAgentStatus =
    view.agentStatus && (view.agentStatus.checking || !view.agentStatus.allAvailable) && !view.abortedReason
      ? view.agentStatus
      : null;

  const pollMap = new Map<number, { targetName: string; confidence: number }>();
  if (view.latestPolls.length > 0) {
    for (const p of view.latestPolls) {
      const targetSeat = view.seats[p.suspect];
      const targetName =
        targetSeat?.personality?.name || targetSeat?.info.nickname || `P${p.suspect + 1}`;
      pollMap.set(p.seat, { targetName, confidence: p.confidence });
    }
  }

  return (
    <div className={`tavern-stage ${bannerFlashKey > 0 ? 'lantern-pulse' : ''}`}>
      {/* Real illustrated 16-bit pixel-art tavern interior backdrop (LCP image prioritized) */}
      <img
        src="/assets/tavern-bg.webp"
        alt=""
        width={1280}
        height={720}
        fetchPriority="high"
        className="tavern-bg-art"
        aria-hidden="true"
      />
      <div className="tavern-bg-vignette" aria-hidden="true" />
      <div className="tavern-hearth-glow" aria-hidden="true" />

      {/* Phase transition banner */}
      <div className="phase-banner-bar" key={bannerFlashKey} role="status" aria-live="polite">
        <span className="phase-banner-mode">
          {view.mode === 'chaos' ? 'CHAOS MODE' : 'LIAR KNOWS'}
        </span>
        <span className="phase-banner-title">{view.phaseBanner}</span>
      </div>

      {/* Real-time pre-round / live agent credit & availability status bar */}
      {activeAgentStatus && (
        <div
          className={`chain-status-bar agent-status-bar ${activeAgentStatus.checking ? 'chain-status-checking' : 'chain-status-failed'}`}
          role={activeAgentStatus.checking ? 'status' : 'alert'}
          aria-live="polite"
        >
          <span className="chain-status-dot" aria-hidden="true" />
          <span className="chain-status-kind">
            {activeAgentStatus.checking ? 'AGENT CHECK' : 'AGENT ALERT'}
          </span>
          <span className="chain-status-msg">{activeAgentStatus.summary}</span>
        </div>
      )}

      {/* Real-time chain sync/retry progress indicator (clears once confirmed) */}
      {activeChainStatus && (
        <div
          className={`chain-status-bar chain-status-${activeChainStatus.state}`}
          role="status"
          aria-live="polite"
        >
          <span className="chain-status-dot" aria-hidden="true" />
          <span className="chain-status-kind">
            {activeChainStatus.state === 'retrying'
              ? 'RETRYING'
              : activeChainStatus.state === 'checking'
                ? 'VERIFYING'
                : activeChainStatus.state === 'failed'
                  ? 'CHAIN ERROR'
                  : 'ON-CHAIN'}
          </span>
          <span className="chain-status-msg">{activeChainStatus.message}</span>
        </div>
      )}

      {/* 4 animated characters seated around the detailed pixel-art round oak table */}
      <div className="tavern-table-arena">
        {/* Top Row: Seats 0 and 1 */}
        <div className="seats-row seats-row-top">
          {view.seats.slice(0, 2).map((seat, idx) => {
            const pointer = pollMap.get(idx);
            return (
              <SeatCard
                key={`${seat.info.idx}-${seat.info.agentId}`}
                seat={seat}
                positionClass={SEAT_POSITIONS[idx] ?? 'seat-tl'}
                isActive={view.activeSeat === idx}
                speed={speed}
                paused={paused}
                showImposterBadge={showSpoilers}
                showThought={showSpoilers}
                pointingTargetName={pointer ? pointer.targetName : null}
                pointingConfidence={pointer ? pointer.confidence : 0}
              />
            );
          })}
        </div>

        {/* Centerpiece: Detailed pixel-art round carved oak tavern table */}
        <div className="oak-table-band">
          <div className="oak-table-stage">
            <img
              src="/assets/oak-table.png"
              alt="Round carved oak tavern table"
              width={436}
              height={379}
              className="oak-table-art"
            />

            <div className="oak-table-center">
              {showSpoilers && secretWord ? (
                <div className="center-secret-card">
                  <span className="center-card-tag">SECRET WORD</span>
                  <strong className="center-card-value">{secretWord}</strong>
                  {view.mode === 'knowing' && view.roles?.hint && (
                    <span className="center-card-sub">Hint: {view.roles.hint}</span>
                  )}
                  {view.mode === 'chaos' && view.roles?.alt && (
                    <span className="center-card-sub">Decoy: {view.roles.alt}</span>
                  )}
                </div>
              ) : view.abortedReason || view.phase === 'aborted' ? (
                <div className="center-secret-card center-secret-aborted">
                  <span className="center-card-tag">TABLE CLOSED</span>
                  <strong className="center-card-value">MATCH ABORTED</strong>
                  <span className="center-card-sub">Ended before on-chain settlement</span>
                </div>
              ) : detectiveMode && view.reveal === null ? (
                <div className="center-secret-card center-secret-hidden">
                  <img
                    src="/assets/card-back.webp"
                    alt=""
                    width={28}
                    height={42}
                    className="sealed-card-thumb"
                  />
                  <div>
                    <span className="center-card-tag">DETECTIVE MODE</span>
                    <strong className="center-card-value">SECRET SEALED</strong>
                    <span className="center-card-sub">
                      {activeChainStatus?.message || 'Spot the liar before reveal!'}
                    </span>
                  </div>
                </div>
              ) : (
                <div className="center-secret-card center-secret-dealing">
                  <img
                    src="/assets/card-back.webp"
                    alt=""
                    width={28}
                    height={42}
                    className="sealed-card-thumb"
                  />
                  <div>
                    <span className="center-card-tag">DEALING ON {activeChainId}</span>
                    <strong className="center-card-value">
                      {activeChainStatus?.state === 'retrying'
                        ? 'RETRYING CHAIN...'
                        : activeChainStatus?.state === 'checking'
                          ? 'CHECKING CHAIN...'
                          : 'SHUFFLING TABLE...'}
                    </strong>
                    <span className="center-card-sub">
                      {activeChainStatus?.message || 'Locking commitment and dealing roles...'}
                    </span>
                  </div>
                </div>
              )}
            </div>

            {/* Flying question scroll cleanly positioned above the tabletop */}
            {view.activeScroll && view.phase === 'questions' && (
              <div
                key={view.activeScroll.seq}
                className={`flying-scroll scroll-from-${view.activeScroll.from} scroll-to-${view.activeScroll.to}`}
                aria-hidden="true"
              >
                <ScrollIcon size={28} />
              </div>
            )}
          </div>
        </div>

        {/* Bottom Row: Seats 2 and 3 */}
        <div className="seats-row seats-row-bottom">
          {view.seats.slice(2, 4).map((seat, offset) => {
            const idx = offset + 2;
            const pointer = pollMap.get(idx);
            return (
              <SeatCard
                key={`${seat.info.idx}-${seat.info.agentId}`}
                seat={seat}
                positionClass={SEAT_POSITIONS[idx] ?? 'seat-bl'}
                isActive={view.activeSeat === idx}
                speed={speed}
                paused={paused}
                showImposterBadge={showSpoilers}
                showThought={showSpoilers}
                pointingTargetName={pointer ? pointer.targetName : null}
                pointingConfidence={pointer ? pointer.confidence : 0}
              />
            );
          })}
        </div>
      </div>
    </div>
  );
}
