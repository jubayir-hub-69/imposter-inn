import { DEFAULT_NARRATOR_LINES, personalityByIdOrFallback } from '../data/content';
import { formatFriendlyAbortReason } from './api';
import type {
  AgentStatusPayload,
  ChainStatusPayload,
  ChainTxPayload,
  ExpressionState,
  MatchEvent,
  MatchMode,
  MatchPhase,
  RevealPayload,
  RolesPayload,
  SeatAvailability,
  SeatInfo,
  SettledPayload,
  SuspicionPollEntry,
  SuspicionPollPayload,
  VoteCastPayload,
} from './types';

export interface SeatSpeech {
  text: string;
  kind: 'question' | 'answer' | 'discuss';
  to?: number;
  seq: number;
  isFallback?: boolean;
}

export interface SeatThought {
  text: string;
  seq: number;
}

export interface SeatState {
  info: SeatInfo;
  personality: {
    id: string;
    name: string;
    text: string;
    avatar: string;
    accentColor: string;
  } | null;
  thought: SeatThought | null;
  speech: SeatSpeech | null;
  suspicion: number; // 0..100
  prevSuspicion: number;
  rawSuspicionScore: number; // 0..15 sum of confidences
  expression: ExpressionState;
  isImposter: boolean;
  leaked: boolean;
  votedFor: number | null;
  votesReceived: number;
  fallbackCount: number;
  availability: SeatAvailability | null;
}

export interface TranscriptItem {
  seq: number;
  t: number;
  category: 'question' | 'discussion' | 'thought' | 'poll' | 'vote' | 'chain' | 'system';
  seat?: number;
  to?: number;
  round?: number;
  label: string;
  text: string;
  txHash?: string;
}

export interface MatchViewState {
  matchId: string;
  mode: MatchMode;
  detective: boolean;
  realmPath: string;
  chainId: string;
  tableId: number | null;
  phase: MatchPhase;
  round: number;
  phaseBanner: string;
  seats: SeatState[];
  roles: RolesPayload | null;
  secretWord: string | null;
  activeSeat: number | null;
  activeSpeakerSeq: number;
  activeScroll: { from: number; to: number; seq: number } | null;
  latestPolls: SuspicionPollEntry[];
  pollRound: number;
  pollHistory: SuspicionPollPayload[];
  votes: VoteCastPayload[];
  reveal: RevealPayload | null;
  settled: SettledPayload | null;
  abortedReason: string | null;
  chainStatus: ChainStatusPayload | null;
  agentStatus: AgentStatusPayload | null;
  chainTxs: ChainTxPayload[];
  transcript: TranscriptItem[];
  narratorText: string;
  lastEventType: MatchEvent['type'] | null;
  lastEventSeq: number;
}

function pickNarrator(
  narratorCatalog: Record<string, string[]>,
  key: string,
  seed: number,
  vars?: { name?: string; round?: number },
): string {
  const arr = narratorCatalog[key] || DEFAULT_NARRATOR_LINES[key];
  if (!arr || arr.length === 0) return 'Lanterns glow warmly across the oak table.';
  let line = arr[Math.abs(seed) % arr.length];
  if (vars?.name) {
    line = line.replaceAll('{name}', vars.name);
  }
  if (vars?.round !== undefined) {
    line = line.replaceAll('{round}', String(vars.round));
  }
  return line;
}

function seatDisplayName(seat: SeatState | undefined, fallbackIdx: number): string {
  if (!seat) return `Seat ${fallbackIdx + 1}`;
  return seat.personality?.name || seat.info.nickname || `Seat ${fallbackIdx + 1}`;
}

function phaseLabel(phase: MatchPhase, round: number): string {
  switch (phase) {
    case 'created':
      return 'Dealing Personality Cards...';
    case 'questions':
      return `Round ${round || 1} of Questions`;
    case 'discussion':
      return `Discussion Round ${round || 1}`;
    case 'polling':
      return `Suspicion Poll ${round || 1}`;
    case 'voting':
      return 'Final Vote!';
    case 'awaiting_reveal':
      return 'Verifying On-Chain Commitment...';
    case 'settled':
      return 'Match Settled On Chain';
    case 'aborted':
      return 'Table Aborted';
    default:
      return 'At the Oak Table';
  }
}

export function reduceMatchEvents(
  events: MatchEvent[],
  detectiveOverride: boolean,
  narratorCatalog: Record<string, string[]> = DEFAULT_NARRATOR_LINES,
  modeInitial: MatchMode = 'knowing',
): MatchViewState {
  const state: MatchViewState = {
    matchId: '',
    mode: modeInitial,
    detective: detectiveOverride,
    realmPath: '',
    chainId: 'onyx-1',
    tableId: null,
    phase: 'created',
    round: 1,
    phaseBanner: 'Dealing Personality Cards...',
    seats: [],
    roles: null,
    secretWord: null,
    activeSeat: null,
    activeSpeakerSeq: 0,
    activeScroll: null,
    latestPolls: [],
    pollRound: 0,
    pollHistory: [],
    votes: [],
    reveal: null,
    settled: null,
    abortedReason: null,
    chainStatus: null,
    agentStatus: null,
    chainTxs: [],
    transcript: [],
    narratorText: 'Pull up a stool. The personality deck is shuffling on the oak table.',
    lastEventType: null,
    lastEventSeq: 0,
  };

  let hasReveal = false;
  let storedRoles: RolesPayload | null = null;
  for (const ev of events) {
    if (ev.type === 'reveal') hasReveal = true;
    if (ev.type === 'roles') storedRoles = ev.payload;
  }

  const hideSpoilers = detectiveOverride && !hasReveal;

  for (const ev of events) {
    state.lastEventType = ev.type;
    state.lastEventSeq = ev.seq;

    switch (ev.type) {
      case 'match_created': {
        state.matchId = ev.payload.matchId;
        state.mode = ev.payload.mode;
        state.detective = detectiveOverride;
        state.realmPath = ev.payload.realmPath;
        state.chainId = ev.payload.chainId;
        state.tableId = ev.payload.tableId ?? null;
        state.narratorText = pickNarrator(narratorCatalog, 'match_start', ev.seq);
        state.transcript.push({
          seq: ev.seq,
          t: ev.t,
          category: 'system',
          label: 'Table Opened',
          text: `Mode: ${ev.payload.mode === 'chaos' ? 'Chaos' : 'Liar knows'} | Chain: ${ev.payload.chainId}${ev.payload.tableId ? ` | Table #${ev.payload.tableId}` : ''}`,
        });
        break;
      }

      case 'seats_assigned': {
        state.seats = ev.payload.seats.map((info) => ({
          info,
          personality: null,
          thought: null,
          speech: null,
          suspicion: 0,
          prevSuspicion: 0,
          rawSuspicionScore: 0,
          expression: 'neutral',
          isImposter: false,
          leaked: false,
          votedFor: null,
          votesReceived: 0,
          fallbackCount: 0,
          availability: null,
        }));
        // Populate initial personality avatar fallback if seat already carries personalityId
        for (let i = 0; i < state.seats.length; i++) {
          const s = state.seats[i];
          if (s.info.personalityId && !s.info.avatar) {
            s.info.avatar = personalityByIdOrFallback(s.info.personalityId, i).avatar;
          }
        }
        break;
      }

      case 'personality_dealt': {
        const seat = state.seats[ev.payload.seat];
        if (seat) {
          const meta = personalityByIdOrFallback(ev.payload.personalityId, ev.payload.seat);
          seat.personality = {
            id: ev.payload.personalityId,
            name: ev.payload.name || meta.name,
            text: ev.payload.text || meta.instruction,
            avatar: ev.payload.avatar || meta.avatar,
            accentColor: ev.payload.accentColor || meta.accentColor,
          };
          seat.info = {
            ...seat.info,
            nickname: seat.personality.name,
            mascot: seat.personality.id,
            avatar: seat.personality.avatar,
            personalityId: seat.personality.id,
          };
          state.activeSeat = ev.payload.seat;
        }
        break;
      }

      case 'roles': {
        if (!hideSpoilers) {
          state.roles = ev.payload;
          state.secretWord = ev.payload.secret || null;
          const imp = state.seats[ev.payload.imposterSeat];
          if (imp) {
            imp.isImposter = true;
          }
        }
        break;
      }

      case 'phase_changed': {
        state.phase = ev.payload.phase;
        if (ev.payload.round !== undefined) {
          state.round = ev.payload.round;
        }
        state.phaseBanner = phaseLabel(state.phase, state.round);
        if (state.phase === 'questions') {
          state.narratorText = pickNarrator(narratorCatalog, 'questions_phase', ev.seq, {
            round: state.round || 1,
          });
        } else if (state.phase === 'discussion') {
          state.narratorText = pickNarrator(narratorCatalog, 'discussion_phase', ev.seq, {
            round: state.round || 1,
          });
        } else if (state.phase === 'voting') {
          state.narratorText = pickNarrator(narratorCatalog, 'voting_phase', ev.seq);
        }
        break;
      }

      case 'thought': {
        if (!hideSpoilers) {
          const seat = state.seats[ev.payload.seat];
          if (seat) {
            const name = seatDisplayName(seat, ev.payload.seat);
            seat.thought = { text: ev.payload.text, seq: ev.seq };
            state.activeSeat = ev.payload.seat;
            if (ev.payload.text.length >= 75) {
              state.narratorText = pickNarrator(narratorCatalog, 'long_thought', ev.seq, { name });
            }
            state.transcript.push({
              seq: ev.seq,
              t: ev.t,
              category: 'thought',
              seat: ev.payload.seat,
              label: `${name} (${seat.info.label}) - thought`,
              text: ev.payload.text,
            });
          }
        }
        break;
      }

      case 'question_asked': {
        const seat = state.seats[ev.payload.seat];
        const target = state.seats[ev.payload.to];
        if (seat) {
          seat.speech = {
            text: ev.payload.text,
            kind: 'question',
            to: ev.payload.to,
            seq: ev.seq,
          };
          state.activeSeat = ev.payload.seat;
          state.activeSpeakerSeq = ev.seq;
          state.activeScroll = {
            from: ev.payload.seat,
            to: ev.payload.to,
            seq: ev.seq,
          };
          state.transcript.push({
            seq: ev.seq,
            t: ev.t,
            category: 'question',
            seat: ev.payload.seat,
            to: ev.payload.to,
            round: ev.payload.round,
            label: `R${ev.payload.round} Q: ${seatDisplayName(seat, ev.payload.seat)} -> ${seatDisplayName(target, ev.payload.to)}`,
            text: ev.payload.text,
          });
        }
        break;
      }

      case 'answer_given': {
        const seat = state.seats[ev.payload.seat];
        const asker = state.seats[ev.payload.to];
        if (seat) {
          const isFallback = ev.payload.text.trim() === '...';
          seat.speech = {
            text: ev.payload.text,
            kind: 'answer',
            to: ev.payload.to,
            seq: ev.seq,
            isFallback,
          };
          state.activeSeat = ev.payload.seat;
          state.activeSpeakerSeq = ev.seq;
          state.transcript.push({
            seq: ev.seq,
            t: ev.t,
            category: 'question',
            seat: ev.payload.seat,
            to: ev.payload.to,
            round: ev.payload.round,
            label: `R${ev.payload.round} A: ${seatDisplayName(seat, ev.payload.seat)} -> ${seatDisplayName(asker, ev.payload.to)}`,
            text: ev.payload.text,
          });
        }
        break;
      }

      case 'message_posted': {
        const seat = state.seats[ev.payload.seat];
        if (seat) {
          seat.speech = {
            text: ev.payload.text,
            kind: 'discuss',
            seq: ev.seq,
          };
          state.activeSeat = ev.payload.seat;
          state.activeSpeakerSeq = ev.seq;
          state.activeScroll = null;
          state.transcript.push({
            seq: ev.seq,
            t: ev.t,
            category: 'discussion',
            seat: ev.payload.seat,
            round: ev.payload.round,
            label: `Discuss R${ev.payload.round}: ${seatDisplayName(seat, ev.payload.seat)}`,
            text: ev.payload.text,
          });
        }
        break;
      }

      case 'suspicion_poll': {
        state.latestPolls = ev.payload.polls;
        state.pollRound = ev.payload.round;
        state.pollHistory.push(ev.payload);

        const scores = [0, 0, 0, 0];
        const counts = [0, 0, 0, 0];
        for (const p of ev.payload.polls) {
          if (p.suspect >= 0 && p.suspect < 4) {
            scores[p.suspect] += Math.max(1, Math.min(5, p.confidence));
            counts[p.suspect] += 1;
          }
        }

        let biggestRiseSeat = -1;
        let biggestRiseDelta = 0;
        let unanimousSeat = -1;

        for (let i = 0; i < state.seats.length; i++) {
          const prevRaw = state.seats[i].rawSuspicionScore;
          const delta = scores[i] - prevRaw;
          if (delta >= 2 && delta > biggestRiseDelta) {
            biggestRiseDelta = delta;
            biggestRiseSeat = i;
          }
          if (counts[i] >= 3) {
            unanimousSeat = i;
          }
          state.seats[i].prevSuspicion = state.seats[i].suspicion;
          state.seats[i].rawSuspicionScore = scores[i];
          state.seats[i].suspicion = Math.min(100, Math.round((scores[i] / 15) * 100));
        }

        if (unanimousSeat >= 0) {
          state.narratorText = pickNarrator(narratorCatalog, 'poll_unanimous', ev.seq, {
            name: seatDisplayName(state.seats[unanimousSeat], unanimousSeat),
          });
        } else if (biggestRiseSeat >= 0) {
          state.narratorText = pickNarrator(narratorCatalog, 'suspicion_rising', ev.seq, {
            name: seatDisplayName(state.seats[biggestRiseSeat], biggestRiseSeat),
          });
        }

        const summary = ev.payload.polls
          .map((p) => {
            const fromName = seatDisplayName(state.seats[p.seat], p.seat);
            const toName = seatDisplayName(state.seats[p.suspect], p.suspect);
            return `${fromName} -> ${toName} (${p.confidence}/5)`;
          })
          .join(' | ');
        state.transcript.push({
          seq: ev.seq,
          t: ev.t,
          category: 'poll',
          round: ev.payload.round,
          label: `Poll R${ev.payload.round}`,
          text: summary,
        });
        break;
      }

      case 'vote_cast': {
        state.votes.push(ev.payload);
        const voter = state.seats[ev.payload.seat];
        const suspect = state.seats[ev.payload.suspect];
        if (voter) voter.votedFor = ev.payload.suspect;
        if (suspect) suspect.votesReceived += 1;
        state.transcript.push({
          seq: ev.seq,
          t: ev.t,
          category: 'vote',
          seat: ev.payload.seat,
          to: ev.payload.suspect,
          label: 'Vote Cast',
          text: `${seatDisplayName(voter, ev.payload.seat)} voted for ${seatDisplayName(suspect, ev.payload.suspect)}`,
        });
        break;
      }

      case 'reveal': {
        state.reveal = ev.payload;
        if (!state.roles && storedRoles) {
          state.roles = storedRoles;
        }
        state.secretWord = ev.payload.secret || state.roles?.secret || null;
        const imp = state.seats[ev.payload.imposterSeat];
        if (imp) imp.isImposter = true;
        const leakers = Array.isArray(ev.payload.leakers) ? ev.payload.leakers : [];
        for (const leakerIdx of leakers) {
          if (state.seats[leakerIdx]) {
            state.seats[leakerIdx].leaked = true;
          }
        }
        if (leakers.length > 0) {
          state.narratorText = pickNarrator(narratorCatalog, 'leak_detected', ev.seq, {
            name: seatDisplayName(state.seats[leakers[0]], leakers[0]),
          });
        }
        state.transcript.push({
          seq: ev.seq,
          t: ev.t,
          category: 'system',
          label: 'Reveal Verified',
          text: `Secret: "${ev.payload.secret}" | Imposter: ${seatDisplayName(imp, ev.payload.imposterSeat)} (${imp?.info.label ?? ''}) | Commit: ${ev.payload.commit.slice(0, 16)}...`,
        });
        break;
      }

      case 'settled': {
        state.settled = ev.payload;
        state.phase = 'settled';
        state.chainStatus = null;
        if (state.agentStatus?.checking) {
          state.agentStatus = null;
        }
        const impSeatIdx = state.reveal?.imposterSeat ?? -1;
        const impName = impSeatIdx >= 0 ? seatDisplayName(state.seats[impSeatIdx], impSeatIdx) : 'the imposter';

        state.phaseBanner = ev.payload.insidersWin
          ? 'Insiders Win!'
          : ev.payload.accused === -1
            ? 'Tie Vote - Imposter Survives!'
            : 'The Imposter Fooled the Room!';

        if (ev.payload.insidersWin) {
          state.narratorText = pickNarrator(narratorCatalog, 'insiders_win', ev.seq, { name: impName });
        } else if (ev.payload.accused === -1) {
          state.narratorText = pickNarrator(narratorCatalog, 'tie_win', ev.seq, { name: impName });
        } else {
          state.narratorText = pickNarrator(narratorCatalog, 'imposter_win', ev.seq, { name: impName });
        }
        break;
      }

      case 'chain_tx': {
        state.chainTxs.push(ev.payload);
        if (ev.payload.status === 'confirmed') {
          state.chainStatus = null;
        }
        state.transcript.push({
          seq: ev.seq,
          t: ev.t,
          category: 'chain',
          seat: ev.payload.seat,
          label: `Chain TX (${ev.payload.kind})`,
          text: `${ev.payload.status.toUpperCase()} - ${ev.payload.hash.slice(0, 18)}`,
          txHash: ev.payload.hash,
        });
        break;
      }

      case 'chain_status': {
        const cs = ev.payload;
        if (cs.state === 'confirmed') {
          state.chainStatus = null;
          if (cs.message) {
            state.transcript.push({
              seq: ev.seq,
              t: ev.t,
              category: 'chain',
              label: `Chain Sync (${cs.kind || 'Gno'})`,
              text: cs.message,
              txHash: cs.txHash,
            });
          }
        } else {
          state.chainStatus = cs;
          if (cs.message) {
            const attemptTag =
              cs.attempt && cs.maxAttempts
                ? ` ${cs.attempt}/${cs.maxAttempts}`
                : cs.attempt
                  ? ` #${cs.attempt}`
                  : '';
            const statusLabel =
              cs.state === 'retrying'
                ? `Chain Retry (${cs.kind}${attemptTag})`
                : cs.state === 'checking'
                  ? `Chain Check (${cs.kind})`
                  : cs.state === 'failed'
                    ? `Chain Error (${cs.kind})`
                    : `Chain (${cs.kind})`;
            state.transcript.push({
              seq: ev.seq,
              t: ev.t,
              category: 'chain',
              label: statusLabel,
              text: cs.message,
              txHash: cs.txHash,
            });
          }
        }
        break;
      }

      case 'agent_status': {
        const as = ev.payload;
        state.agentStatus = as;
        if (Array.isArray(as.seats)) {
          for (const st of as.seats) {
            if (typeof st.seat === 'number' && state.seats[st.seat]) {
              state.seats[st.seat].availability = st;
            }
          }
        }
        if (!as.checking && !as.allAvailable && as.summary) {
          state.transcript.push({
            seq: ev.seq,
            t: ev.t,
            category: 'system',
            label: `Agent Alert (${as.phase || 'Round'} ${as.round || ''})`.trim(),
            text: as.summary,
          });
        }
        break;
      }

      case 'fallback': {
        const seat = state.seats[ev.payload.seat];
        if (seat) seat.fallbackCount += 1;
        const name = seatDisplayName(seat, ev.payload.seat);
        const rawReason = ev.payload.reason || '';
        const friendlyReason = rawReason.startsWith('out_of_credit')
          ? 'provider out of credits'
          : rawReason.startsWith('auth_error')
            ? 'API key rejected'
            : rawReason.startsWith('rate_limited')
              ? 'provider rate limit reached'
              : rawReason.startsWith('unavailable')
                ? 'model/provider temporarily unavailable'
                : rawReason;
        state.narratorText = pickNarrator(narratorCatalog, 'fallback_used', ev.seq, { name });
        state.transcript.push({
          seq: ev.seq,
          t: ev.t,
          category: 'system',
          seat: ev.payload.seat,
          label: 'Fallback Used',
          text: `${name} used fallback ("...") due to ${friendlyReason}.`,
        });
        break;
      }

      case 'aborted': {
        const friendlyReason = formatFriendlyAbortReason(ev.payload.reason);
        state.phase = 'aborted';
        state.abortedReason = friendlyReason;
        state.chainStatus = null;
        state.phaseBanner = 'Match Aborted';
        state.narratorText = `Table closed early: ${friendlyReason}`;
        state.transcript.push({
          seq: ev.seq,
          t: ev.t,
          category: 'system',
          label: 'Match Aborted',
          text: friendlyReason,
        });
        break;
      }
    }
  }

  // Derive live expression state for every seat
  for (let i = 0; i < state.seats.length; i++) {
    const seat = state.seats[i];
    if (state.settled && state.reveal) {
      const impIdx = state.reveal.imposterSeat;
      const isWinner = state.settled.insidersWin ? i !== impIdx : i === impIdx;
      if (isWinner) {
        seat.expression = 'victorious';
      } else if (i === impIdx && state.settled.insidersWin) {
        seat.expression = 'caught';
      } else {
        seat.expression = 'sweating';
      }
      continue;
    }

    if (state.reveal && i === state.reveal.imposterSeat && state.votes.length > 0) {
      seat.expression = 'caught';
      continue;
    }

    if (state.activeSeat === i) {
      if (state.lastEventType === 'thought') {
        seat.expression = seat.isImposter && seat.suspicion >= 50 ? 'sweating' : 'thinking';
      } else if (
        state.lastEventType === 'question_asked' ||
        state.lastEventType === 'answer_given' ||
        state.lastEventType === 'message_posted'
      ) {
        seat.expression = 'talking';
      } else {
        seat.expression = 'neutral';
      }
      continue;
    }

    if (seat.suspicion >= 60) {
      seat.expression = 'sweating';
    } else if (seat.isImposter && !hideSpoilers && seat.suspicion < 25 && state.phase !== 'created') {
      seat.expression = 'smug';
    } else if (state.phase === 'polling' || state.phase === 'discussion' || state.phase === 'voting') {
      seat.expression = 'suspicious';
    } else {
      seat.expression = 'neutral';
    }
  }

  return state;
}
