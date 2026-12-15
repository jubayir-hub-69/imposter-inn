import { useEffect, useState } from 'react';
import { BeanIcon, ChainBadgeIcon, MaskIcon } from './art/PixelIcons';
import { CharacterAvatar } from './art/CharacterAvatar';
import { ConfettiCanvas } from './art/ConfettiCanvas';
import { tavernAudio } from '../engine/sound';
import type { MatchViewState } from '../engine/matchReducer';

interface RevealOverlayProps {
  view: MatchViewState;
  speed: number;
  paused: boolean;
  onRematch: () => void;
  onReplay: () => void;
}

// 8-12 second dramatic reveal sequence (Section 11.4):
// stage 0 (0.0s): Dim room + drumroll + raised vote hands
// stage 1 (1.5s): Votes land one-by-one (voteIndex 1..4) with thud
// stage 2 (4.2s): Spotlight on most-voted seat (or tie)
// stage 3 (5.6s): Pause -> IMPOSTER! / INSIDER! / TIE! wax stamp with shake
// stage 4 (7.4s): Secret & hint/alt cards flip + bean splash for leakers
// stage 5 (9.4s): Winner confetti + cheering/slumping + final banner & CTAs
export function RevealOverlay({
  view,
  speed,
  paused,
  onRematch,
  onReplay,
}: RevealOverlayProps) {
  const [stage, setStage] = useState(0);
  const [landedVotes, setLandedVotes] = useState(0);

  const reveal = view.reveal;
  const settled = view.settled;
  const safeLeakers = reveal?.leakers ?? [];
  const voterTargets: number[] =
    view.votes.length === 4
      ? [0, 1, 2, 3].map((s) => view.votes.find((v) => v.seat === s)?.suspect ?? -1)
      : settled?.votes ?? [];

  useEffect(() => {
    if (!reveal || !settled) return;
    setStage(0);
    setLandedVotes(0);
    tavernAudio.playDrumroll();
    if (window.innerWidth <= 800) {
      window.scrollTo({ top: 0, behavior: 'smooth' });
    }
  }, [reveal?.commit, settled?.tableUrl]);

  useEffect(() => {
    if (!reveal || !settled || paused) return;
    const scale = 1 / Math.max(1, Math.min(2, speed));

    const timers: number[] = [];

    if (stage === 0) {
      timers.push(window.setTimeout(() => setStage(1), Math.round(1500 * scale)));
    } else if (stage === 1) {
      if (landedVotes < 4) {
        timers.push(
          window.setTimeout(() => {
            tavernAudio.playThud();
            setLandedVotes((n) => n + 1);
          }, Math.round(620 * scale)),
        );
      } else {
        timers.push(window.setTimeout(() => setStage(2), Math.round(700 * scale)));
      }
    } else if (stage === 2) {
      timers.push(
        window.setTimeout(() => {
          tavernAudio.playStamp();
          setStage(3);
        }, Math.round(1450 * scale)),
      );
    } else if (stage === 3) {
      timers.push(
        window.setTimeout(() => {
          if (safeLeakers.length > 0) {
            tavernAudio.playBeanSpill();
          } else {
            tavernAudio.playBell();
          }
          setStage(4);
        }, Math.round(1800 * scale)),
      );
    } else if (stage === 4) {
      timers.push(
        window.setTimeout(() => {
          if (settled.insidersWin) {
            tavernAudio.playConfettiFanfare();
          } else {
            tavernAudio.playComedicFail();
          }
          setStage(5);
        }, Math.round(2000 * scale)),
      );
    }

    return () => timers.forEach((id) => window.clearTimeout(id));
  }, [stage, landedVotes, paused, speed, reveal, settled]);

  if (!reveal || !settled) return null;

  const impSeat = view.seats[reveal.imposterSeat];
  const accusedSeat = settled.accused >= 0 ? view.seats[settled.accused] : null;
  const isTie = settled.accused === -1;

  const runningTallies = [0, 0, 0, 0];
  for (let i = 0; i < Math.min(landedVotes, voterTargets.length); i++) {
    const target = voterTargets[i];
    if (target >= 0 && target < 4) {
      runningTallies[target] += 1;
    }
  }

  const stampLabel = isTie
    ? 'TIE VOTE!'
    : settled.accused === reveal.imposterSeat
      ? 'IMPOSTER!'
      : 'INSIDER!';

  const stampVariant = isTie
    ? 'stamp-tie'
    : settled.accused === reveal.imposterSeat
      ? 'stamp-imposter'
      : 'stamp-insider';

  const resultHeadline = settled.insidersWin
    ? 'Insiders win!'
    : isTie
      ? 'Tie vote - The imposter survives!'
      : 'The imposter fooled the room!';

  return (
    <div
      className={`reveal-overlay ${stage === 3 ? 'reveal-shake' : ''}`}
      role="region"
      aria-label="Match Vote Reveal Sequence"
    >
      <ConfettiCanvas active={stage >= 5} insidersWin={settled.insidersWin} />

      <div className="reveal-panel">
        <div className="reveal-header">
          <span className="reveal-kicker">
            {stage < 2
              ? 'TALLYING SIGNED VOTES...'
              : stage < 4
                ? 'SPOTLIGHT ON THE ACCUSED'
                : 'ON-CHAIN COMMITMENT VERIFIED'}
          </span>
          {stage >= 5 && <h2 className="reveal-headline">{resultHeadline}</h2>}
        </div>

        {/* 4 Seats Vote Tally & Spotlight Row */}
        <div className="reveal-seats-row">
          {view.seats.map((seat, idx) => {
            const isSpotlight =
              stage >= 2 && (accusedSeat ? idx === accusedSeat.info.idx : runningTallies[idx] >= 2);
            const isImp = idx === reveal.imposterSeat;
            const isWinner = settled.insidersWin ? !isImp : isImp;
            const charName = seat.personality?.name || seat.info.nickname || `Seat ${idx + 1}`;
            const expr =
              stage >= 5
                ? isWinner
                  ? 'victorious'
                  : isImp
                    ? 'caught'
                    : 'sweating'
                : stage >= 3 && isImp
                  ? 'caught'
                  : stage >= 1 && runningTallies[idx] >= 2
                    ? 'sweating'
                    : 'suspicious';

            return (
              <div
                key={`${idx}-${seat.info.agentId}`}
                className={`reveal-seat-box ${isSpotlight ? 'reveal-spotlight' : ''} ${stage >= 5 && isWinner ? 'reveal-winner-box' : ''}`}
              >
                <div className="reveal-mascot-holder">
                  <CharacterAvatar
                    personalityId={seat.personality?.id || seat.info.personalityId || seat.info.mascot}
                    avatarUrl={seat.personality?.avatar || seat.info.avatar}
                    name={charName}
                    expression={expr}
                    size={64}
                  />
                  {stage === 0 && <span className="raised-hand-chip">VOTE READY</span>}
                </div>

                <div className="reveal-seat-name">{charName}</div>
                <div className="reveal-seat-model">{seat.info.label}</div>

                <div className="reveal-vote-pips" aria-label={`${runningTallies[idx]} votes`}>
                  {runningTallies[idx] > 0 ? (
                    <span className="vote-count-pill">
                      {runningTallies[idx]} {runningTallies[idx] === 1 ? 'vote' : 'votes'}
                    </span>
                  ) : (
                    <span className="vote-count-zero">0 votes</span>
                  )}
                </div>

                {stage >= 3 && isImp && (
                  <div className="reveal-role-tag role-imp">
                    <MaskIcon size={14} />
                    <span>IMPOSTER</span>
                  </div>
                )}

                {stage >= 4 && safeLeakers.includes(idx) && (
                  <div className="reveal-bean-splash" role="status">
                    <BeanIcon size={16} />
                    <span>Spilled the beans!</span>
                  </div>
                )}
              </div>
            );
          })}
        </div>

        {/* Vote log strip as each vote thuds in */}
        {stage >= 1 && stage < 4 && (
          <div className="reveal-vote-feed">
            {voterTargets.slice(0, landedVotes).map((targetIdx, voterIdx) => {
              const vName =
                view.seats[voterIdx]?.personality?.name ||
                view.seats[voterIdx]?.info.nickname ||
                `P${voterIdx + 1}`;
              const tName =
                view.seats[targetIdx]?.personality?.name ||
                view.seats[targetIdx]?.info.nickname ||
                `P${targetIdx + 1}`;
              return (
                <span key={voterIdx} className="vote-feed-chip">
                  {vName} -&gt; {tName}
                </span>
              );
            })}
          </div>
        )}

        {/* Giant Wax-Seal Stamp */}
        {stage >= 3 && (
          <div className={`reveal-stamp ${stampVariant}`} role="status">
            {stampLabel}
          </div>
        )}

        {/* Flipped Secret + Hint/Decoy + Commit Proof Cards */}
        {stage >= 4 && (
          <div className="reveal-cards-grid">
            <div className="reveal-info-card">
              <span className="reveal-card-label">THE SECRET WORD</span>
              <strong className="reveal-card-val">{reveal.secret}</strong>
              <span className="reveal-card-note">
                Forbidden: {reveal.forbidden.join(', ')}
              </span>
            </div>
            <div className="reveal-info-card">
              <span className="reveal-card-label">
                {view.mode === 'chaos' ? 'ODD AGENT DECOY CARD' : 'IMPOSTER HINT CARD'}
              </span>
              <strong className="reveal-card-val">
                {view.mode === 'chaos'
                  ? view.roles?.alt || '(Chaos decoy)'
                  : view.roles?.hint || '(Vague hint)'}
              </strong>
              <span className="reveal-card-note">
                Held by: {impSeat?.personality?.name || impSeat?.info.nickname || `Seat ${reveal.imposterSeat + 1}`}{' '}
                ({impSeat?.info.label})
              </span>
            </div>
            <div className="reveal-info-card">
              <span className="reveal-card-label">SHA-256 COMMITMENT PROOF</span>
              <code className="reveal-commit-code">{reveal.commit.slice(0, 28)}...</code>
              <span className="reveal-card-note">Salt: {reveal.salt.slice(0, 16)}...</span>
            </div>
          </div>
        )}

        {/* Final Action Buttons */}
        {stage >= 5 && (
          <div className="reveal-actions">
            <button type="button" className="btn-tavern-primary" onClick={onRematch}>
              Rematch
            </button>
            <button type="button" className="btn-tavern-secondary" onClick={onReplay}>
              Watch replay
            </button>
            <a
              href={settled.tableUrl}
              target="_blank"
              rel="noopener noreferrer"
              className="btn-tavern-outline"
            >
              <ChainBadgeIcon size={15} />
              <span>Open on-chain page</span>
            </a>
          </div>
        )}
      </div>
    </div>
  );
}
