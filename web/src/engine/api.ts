import type {
  LeaderboardEntry,
  MatchEvent,
  MatchMode,
  PersonalityLeaderboardEntry,
} from './types';

export interface PublicAppConfig {
  realmPath: string;
  realmUrl: string;
  chainId: string;
  gnowebUrl: string;
  explorerUrl: string;
  llmReady: boolean;
  scriptedMode: boolean;
  killSwitch: boolean;
}

export interface ApiRosterAgent {
  id: string;
  label: string;
  slug: string;
  tier: 'strong' | 'contrast';
  maxTokens: number;
  mascot: string;
  nickname: string;
  games: number;
  winRate: number;
  ranked: boolean;
}

export interface ApiLeaderboardData {
  realmUrl: string;
  realmPath: string;
  chainId: string;
  minGamesToRank: number;
  source: 'on-chain' | 'cached' | 'empty';
  updatedAt: number;
  bestLiar: LeaderboardEntry[];
  sharpestNose: LeaderboardEntry[];
  accidentalSurvivor: LeaderboardEntry[];
  spillTheBeans: LeaderboardEntry[];
  byPersonality: PersonalityLeaderboardEntry[];
}

export interface ApiReplaySummary {
  matchId: string;
  tableId: number;
  mode: MatchMode;
  detective: boolean;
  status: string;
  winner: string;
  accused: number;
  imposterSeat: number;
  secret: string;
  realmPath: string;
  chainId: string;
  featured: boolean;
  createdAt: number;
  finishedAt: number;
}

export type CreateMatchResult =
  | { ok: true; matchId: string }
  | { ok: false; rateLimited: true; reason: string; replaySuggestion: string }
  | { ok: false; rateLimited: false; error: string };

const MATCH_EVENT_TYPES: MatchEvent['type'][] = [
  'match_created',
  'seats_assigned',
  'personality_dealt',
  'roles',
  'phase_changed',
  'thought',
  'question_asked',
  'answer_given',
  'message_posted',
  'suspicion_poll',
  'vote_cast',
  'reveal',
  'settled',
  'chain_tx',
  'fallback',
  'aborted',
];

async function getJSON<T>(url: string): Promise<T | null> {
  try {
    const res = await fetch(url, { credentials: 'same-origin' });
    if (!res.ok) return null;
    const ct = res.headers.get('content-type') || '';
    if (!ct.includes('application/json')) return null;
    return (await res.json()) as T;
  } catch {
    return null;
  }
}

export async function fetchAppConfig(): Promise<PublicAppConfig | null> {
  return getJSON<PublicAppConfig>('/api/config');
}

export async function fetchApiRoster(): Promise<ApiRosterAgent[] | null> {
  const data = await getJSON<{ agents: ApiRosterAgent[] }>('/api/roster');
  return data?.agents ?? null;
}

export async function fetchApiLeaderboard(): Promise<ApiLeaderboardData | null> {
  return getJSON<ApiLeaderboardData>('/api/leaderboard');
}

export async function fetchApiReplays(
  limit = 20,
  mode?: MatchMode,
): Promise<ApiReplaySummary[] | null> {
  const params = new URLSearchParams({ limit: String(limit) });
  if (mode) params.set('mode', mode);
  const data = await getJSON<{ replays: ApiReplaySummary[] }>(`/api/replays?${params.toString()}`);
  return data?.replays ?? null;
}

export async function fetchApiReplayDetail(
  matchId: string,
): Promise<{ match: ApiReplaySummary; events: MatchEvent[] } | null> {
  return getJSON<{ match: ApiReplaySummary; events: MatchEvent[] }>(
    `/api/replays/${encodeURIComponent(matchId)}`,
  );
}

export async function createLiveMatch(
  mode: MatchMode,
  seatAgentIds: string[],
  detective: boolean,
): Promise<CreateMatchResult> {
  try {
    const res = await fetch('/api/matches', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mode, seatAgentIds, detective }),
    });
    const data = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (res.status === 201 && typeof data.matchId === 'string') {
      return { ok: true, matchId: data.matchId };
    }
    if (res.status === 429) {
      return {
        ok: false,
        rateLimited: true,
        reason:
          typeof data.reason === 'string'
            ? data.reason
            : 'Tavern tables are busy right now. Enjoy a featured replay!',
        replaySuggestion:
          typeof data.replaySuggestion === 'string' ? data.replaySuggestion : '',
      };
    }
    return {
      ok: false,
      rateLimited: false,
      error: typeof data.error === 'string' ? data.error : `HTTP ${res.status}`,
    };
  } catch (err) {
    return {
      ok: false,
      rateLimited: false,
      error: err instanceof Error ? err.message : 'Network error',
    };
  }
}

export async function abortLiveMatch(matchId: string): Promise<boolean> {
  try {
    const res = await fetch(`/api/matches/${encodeURIComponent(matchId)}/abort`, {
      method: 'POST',
      credentials: 'same-origin',
    });
    return res.ok;
  } catch {
    return false;
  }
}

export function subscribeMatchSSE(
  matchId: string,
  callbacks: {
    onEvent: (ev: MatchEvent) => void;
    onComplete?: () => void;
    onError?: () => void;
  },
): () => void {
  const es = new EventSource(`/api/matches/${encodeURIComponent(matchId)}/events`);
  const seenSeqs = new Set<number>();
  let closed = false;

  const closeClean = () => {
    if (closed) return;
    closed = true;
    es.close();
  };

  const handleMessage = (raw: MessageEvent<string>) => {
    try {
      const ev = JSON.parse(raw.data) as MatchEvent;
      if (typeof ev.seq === 'number') {
        if (seenSeqs.has(ev.seq)) return;
        seenSeqs.add(ev.seq);
      }
      callbacks.onEvent(ev);
      if (ev.type === 'settled' || ev.type === 'aborted') {
        closeClean();
        callbacks.onComplete?.();
      }
    } catch {
      // Ignore malformed SSE frames
    }
  };

  for (const evType of MATCH_EVENT_TYPES) {
    es.addEventListener(evType, handleMessage as EventListener);
  }

  es.onerror = () => {
    if (closed) return;
    if (es.readyState === EventSource.CLOSED) {
      callbacks.onError?.();
    }
  };

  return closeClean;
}
