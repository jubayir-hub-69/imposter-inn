import { NARRATOR_LINES } from '../data/content';
import type {
  ChainTxPayload,
  ExpressionState,
  MatchEvent,
  MatchMode,
  MatchPhase,
  RevealPayload,
  RolesPayload,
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
  personality: { id: string; name: string; text: string } | null;
  thought: SeatThought | null;
  speech: SeatSpeech | null;
  suspicion: number; // 0..100
  prevSuspicion: number;
  expression: ExpressionState;
  isImposter: boolean;
  leaked: boolean;
  votedFor: number | null;
  votesReceived: number;
  fallbackCount: number;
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
  chainTxs: ChainTxPayload[];
  transcript: TranscriptItem[];
  narratorText: string;
  lastEventType: MatchEvent['type'] | null;
  lastEventSeq: number;
}

function pickNarrator(key: string, seed: number): string {
  const arr = NARRATOR_LINES[key];
  if (!arr || arr.length === 0) return 'Lanterns glow warmly across the tavern table.';
  return arr[Math.abs(seed) % arr.length];
}

function phaseLabel(phase: MatchPhase, round: number): string {
  switch (phase) {
    case 'created':
      return 'Dealing the cards...';
    case 'questions':
      return `Round ${round || 1} of Questions`;
    case 'discussion':
      return `Discussion Round ${round || 1}`;
    case 'polling':
      return `Suspicion Poll ${round || 1}`;
    case 'voting':
      return 'Final Vote!';
    case 'awaiting_reveal':
      return 'Revealing the Commitment...';
    case 'settled':
      return 'Match Settled On Chain';
    case 'aborted':
      return 'Table Aborted';
    default:
      return 'At the Tavern Table';
  }
}

export function reduceMatchEvents(
  events: MatchEvent[],
  detectiveOverride: boolean,
): MatchViewState {
  const state: MatchViewState = {
    matchId: '',
    mode: 'knowing',
    detective: detectiveOverride,
    realmPath: '',
    chainId: 'onyx-1',
    tableId: null,
    phase: 'created',
    round: 1,
    phaseBanner: 'Dealing the cards...',
    seats: [],
    roles: null,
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
    chainTxs: [],
    transcript: [],
    narratorText: 'Pull up a stool. The tavern deck is shuffling.',
    lastEventType: null,
    lastEventSeq: 0,
  };

  // Pre-scan to see if reveal has arrived in this visible slice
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
        state.detective = detectiveOverride || ev.payload.detective;
        state.realmPath = ev.payload.realmPath;
        state.chainId = ev.payload.chainId;
        state.tableId = ev.payload.tableId ?? null;
        state.narratorText = pickNarrator(
          ev.payload.mode === 'chaos' ? 'match_start_chaos' : 'match_start_knowing',
          ev.seq,
        );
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
          expression: 'neutral',
          isImposter: false,
          leaked: false,
          votedFor: null,
          votesReceived: 0,
          fallbackCount: 0,
        }));
        break;
      }

      case 'personality_dealt': {
        const seat = state.seats[ev.payload.seat];
        if (seat) {
          seat.personality = {
            id: ev.payload.personalityId,
            name: ev.payload.name,
            text: ev.payload.text,
          };
          state.activeSeat = ev.payload.seat;
        }
        break;
      }

      case 'roles': {
        if (!hideSpoilers) {
          state.roles = ev.payload;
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
        if (state.phase === 'questions' && state.round === 1) {
          state.narratorText = pickNarrator('questions_start', ev.seq);
        } else if (state.phase === 'discussion' && state.round === 1) {
          state.narratorText = pickNarrator('discussion_start', ev.seq);
        } else if (state.phase === 'voting') {
          state.narratorText = pickNarrator('voting_start', ev.seq);
        }
        break;
      }

      case 'thought': {
        if (!hideSpoilers) {
          const seat = state.seats[ev.payload.seat];
          if (seat) {
            seat.thought = { text: ev.payload.text, seq: ev.seq };
            state.activeSeat = ev.payload.seat;
            state.transcript.push({
              seq: ev.seq,
              t: ev.t,
              category: 'thought',
              seat: ev.payload.seat,
              label: `${seat.info.nickname} (thought)`,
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
            label: `R${ev.payload.round} Q: ${seat.info.nickname} -> ${target ? target.info.nickname : `Seat ${ev.payload.to}`}`,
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
            label: `R${ev.payload.round} A: ${seat.info.nickname} -> ${asker ? asker.info.nickname : `Seat ${ev.payload.to}`}`,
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
            label: `Discuss R${ev.payload.round}: ${seat.info.nickname}`,
            text: ev.payload.text,
          });
        }
        break;
      }

      case 'suspicion_poll': {
        state.latestPolls = ev.payload.polls;
        state.pollRound = ev.payload.round;
        state.pollHistory.push(ev.payload);

        // Compute weighted suspicion score 0..100 for each seat (max 3 other voters * 5 conf = 15)
        const scores = [0, 0, 0, 0];
        for (const p of ev.payload.polls) {
          if (p.suspect >= 0 && p.suspect < 4) {
            scores[p.suspect] += Math.max(1, Math.min(5, p.confidence));
          }
        }
        for (let i = 0; i < state.seats.length; i++) {
          state.seats[i].prevSuspicion = state.seats[i].suspicion;
          state.seats[i].suspicion = Math.min(100, Math.round((scores[i] / 15) * 100));
        }

        state.narratorText = pickNarrator('poll_rising', ev.seq);
        const summary = ev.payload.polls
          .map((p) => {
            const fromName = state.seats[p.seat]?.info.nickname ?? `S${p.seat}`;
            const toName = state.seats[p.suspect]?.info.nickname ?? `S${p.suspect}`;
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
          text: `${voter?.info.nickname ?? `Seat ${ev.payload.seat}`} voted for ${suspect?.info.nickname ?? `Seat ${ev.payload.suspect}`}`,
        });
        break;
      }

      case 'reveal': {
        state.reveal = ev.payload;
        if (!state.roles && storedRoles) {
          state.roles = storedRoles;
        }
        const imp = state.seats[ev.payload.imposterSeat];
        if (imp) imp.isImposter = true;
        const leakers = Array.isArray(ev.payload.leakers) ? ev.payload.leakers : [];
        for (const leakerIdx of leakers) {
          if (state.seats[leakerIdx]) {
            state.seats[leakerIdx].leaked = true;
          }
        }
        if (leakers.length > 0) {
          state.narratorText = pickNarrator('leak', ev.seq);
        }
        state.transcript.push({
          seq: ev.seq,
          t: ev.t,
          category: 'system',
          label: 'Reveal Verified',
          text: `Secret: "${ev.payload.secret}" | Imposter: ${imp?.info.nickname ?? `Seat ${ev.payload.imposterSeat}`} | Commit: ${ev.payload.commit.slice(0, 16)}...`,
        });
        break;
      }

      case 'settled': {
        state.settled = ev.payload;
        state.phase = 'settled';
        state.phaseBanner = ev.payload.insidersWin
          ? 'Insiders Win!'
          : ev.payload.accused === -1
            ? 'Tie Vote - Imposter Survives!'
            : 'The Imposter Fooled the Room!';
        if (ev.payload.insidersWin) {
          state.narratorText = pickNarrator('insiders_win', ev.seq);
        } else if (ev.payload.accused === -1) {
          state.narratorText = pickNarrator('tie_imposter_win', ev.seq);
        } else {
          state.narratorText = pickNarrator('imposter_win', ev.seq);
        }
        break;
      }

      case 'chain_tx': {
        state.chainTxs.push(ev.payload);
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

      case 'fallback': {
        const seat = state.seats[ev.payload.seat];
        if (seat) seat.fallbackCount += 1;
        state.narratorText = pickNarrator('fallback', ev.seq);
        state.transcript.push({
          seq: ev.seq,
          t: ev.t,
          category: 'system',
          seat: ev.payload.seat,
          label: 'Fallback Used',
          text: `${seat?.info.nickname ?? `Seat ${ev.payload.seat}`} used fallback ("...") due to ${ev.payload.reason}.`,
        });
        break;
      }

      case 'aborted': {
        state.phase = 'aborted';
        state.abortedReason = ev.payload.reason;
        state.phaseBanner = 'Match Aborted';
        state.narratorText = `Table closed early: ${ev.payload.reason}`;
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
