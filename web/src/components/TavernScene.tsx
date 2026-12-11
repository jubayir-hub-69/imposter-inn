import { useEffect, useState } from 'react';
import {
  BeanIcon,
  MaskIcon,
  PointingHandIcon,
  ScrollIcon,
  TavernLanternSvg,
} from './art/PixelIcons';
import { MascotSprite } from './art/MascotSprite';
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
    // Under reduced motion, show text immediately without character-by-character stepping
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
        if (next % 4 === 1) {
          tavernAudio.playBlip(390 + (seq % 5) * 35);
        }
        return next;
      });
    }, intervalMs);
    return () => window.clearTimeout(id);
  }, [count, text, seq, speed, paused, onTypingChange]);

  // Ghost full-text spacer prevents layout shift while typing out messages (Section 11.9)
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

  return (
    <div
      className={`seat-slot ${positionClass} ${isActive ? 'seat-active' : ''} ${seat.leaked ? 'seat-leaked' : ''}`}
      data-seat={seat.info.idx}
    >
      {/* Thought bubble (Spectator mode only; hidden in Detective mode until reveal) */}
      {showThought && seat.thought && (
        <div className="thought-bubble" role="note" aria-label={`${seat.info.nickname} private thought`}>
          <span className="bubble-tag">THOUGHT</span>
          <p className="bubble-text">{seat.thought.text}</p>
        </div>
      )}

      {/* Speech bubble (plain text only, zero layout shift) */}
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

      {/* Character + Plate + Card + Meter */}
      <div className="seat-avatar-row">
        <div className="mascot-pedestal">
          <MascotSprite
            mascot={seat.info.mascot}
            expression={seat.expression}
            isTalking={isActive && isTyping}
            size={84}
          />
          {seat.leaked && (
            <div className="bean-splash-tag" role="status">
              <BeanIcon size={16} />
              <span>Spilled the beans!</span>
            </div>
          )}
        </div>

        <div className="seat-meta">
          <div className="nameplate">
            <div className="nameplate-top">
              <span className="seat-index">P{seat.info.idx + 1}</span>
              <span className="seat-nickname">{seat.info.nickname}</span>
              {showImposterBadge && seat.isImposter && (
                <span className="imposter-mask-badge" title="Imposter (spectator view)">
                  <MaskIcon size={15} />
                  <span className="sr-only">Imposter</span>
                </span>
              )}
            </div>
            <div className="seat-model">{seat.info.label}</div>
          </div>

          {/* Personality card with flip deal animation */}
          <div className={`personality-card ${seat.personality ? 'card-flipped' : ''}`}>
            <div className="card-inner">
              <div className="card-face card-back">CARD FACE DOWN</div>
              <div className="card-face card-front">
                <span className="card-label">PERSONA</span>
                <span className="card-name">
                  {seat.personality ? seat.personality.name : '...'}
                </span>
              </div>
            </div>
          </div>

          {/* Suspicion bar (uses transform: scaleX for GPU compositing) */}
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

          {/* Pointing hand after suspicion poll */}
          {pointingTargetName && (
            <div className="poll-pointer">
              <PointingHandIcon
                size={16}
                direction={seat.info.idx % 2 === 1 ? 'left' : 'right'}
              />
              <span className="poll-pointer-text">
                Suspects {pointingTargetName} ({pointingConfidence}/5)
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
  speed: number;
  paused: boolean;
  detectiveMode: boolean;
  bannerFlashKey: number;
}

const SEAT_POSITIONS = ['seat-tl', 'seat-tr', 'seat-bl', 'seat-br'];

export function TavernScene({
  view,
  speed,
  paused,
  detectiveMode,
  bannerFlashKey,
}: TavernSceneProps) {
  const showSpoilers = !detectiveMode || view.reveal !== null;

  const pollMap = new Map<number, { targetName: string; confidence: number }>();
  if (view.latestPolls.length > 0) {
    for (const p of view.latestPolls) {
      const targetName = view.seats[p.suspect]?.info.nickname ?? `P${p.suspect + 1}`;
      pollMap.set(p.seat, { targetName, confidence: p.confidence });
    }
  }

  return (
    <div className={`tavern-stage ${bannerFlashKey > 0 ? 'lantern-pulse' : ''}`}>
      {/* Decorative tavern wall props */}
      <div className="tavern-bg-decor" aria-hidden="true">
        <div className="lantern-holder lantern-left">
          <TavernLanternSvg size={32} />
        </div>
        <div className="lantern-holder lantern-right">
          <TavernLanternSvg size={32} />
        </div>
        <div className="tavern-shelf-strip" />
      </div>

      {/* Phase transition banner */}
      <div className="phase-banner-bar" key={bannerFlashKey} role="status" aria-live="polite">
        <span className="phase-banner-mode">
          {view.mode === 'chaos' ? 'CHAOS MODE' : 'LIAR KNOWS'}
        </span>
        <span className="phase-banner-title">{view.phaseBanner}</span>
      </div>

      {/* Round wooden tavern table + 4 seats (non-overlapping top row -> oak centerpiece -> bottom row) */}
      <div className="tavern-table-arena">
        {/* Top Row: Seats 0 and 1 */}
        <div className="seats-row seats-row-top">
          {view.seats.slice(0, 2).map((seat, idx) => {
            const pointer = pollMap.get(idx);
            return (
              <SeatCard
                key={seat.info.agentId + '-' + idx}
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

        {/* Center: Round wooden tabletop with Secret Card + Flying Scroll (never overlapped!) */}
        <div className="oak-table-band">
          <div className="oak-table-top">
            <div className="oak-table-ring" aria-hidden="true" />
            <div className="oak-table-center">
              {showSpoilers && view.roles ? (
                <div className="center-secret-card">
                  <span className="center-card-tag">SECRET WORD</span>
                  <strong className="center-card-value">{view.roles.secret}</strong>
                  {view.mode === 'knowing' && view.roles.hint && (
                    <span className="center-card-sub">Hint: {view.roles.hint}</span>
                  )}
                  {view.mode === 'chaos' && view.roles.alt && (
                    <span className="center-card-sub">Decoy: {view.roles.alt}</span>
                  )}
                </div>
              ) : (
                <div className="center-secret-card center-secret-hidden">
                  <span className="center-card-tag">DETECTIVE MODE</span>
                  <strong className="center-card-value">SECRET SEALED</strong>
                  <span className="center-card-sub">Spot the liar before reveal!</span>
                </div>
              )}
            </div>

            {/* Flying question scroll between asker and target */}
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
                key={seat.info.agentId + '-' + idx}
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
