import type {
  BYOKProviderId,
  BYOKProviderMeta,
  HouseModelOption,
  HouseProviderId,
  LeaderboardEntry,
  MatchEvent,
  MatchMode,
  MatchStatus,
  PersonalityLeaderboardEntry,
  PersonalityMeta,
  PlayerSeatPref,
  SavedBYOKConfig,
  SeatAvailability,
  SeatSelection,
  WalletAuthState,
} from './types';

export interface PublicAppConfig {
  live: boolean;
  realmPath: string;
  realmUrl: string;
  chainId: string;
  gnowebUrl: string;
  explorerUrl: string;
  chainReady: boolean;
  houseProvider: HouseProviderId;
  houseKeyConfigured: boolean;
  houseProvidersReady: Record<HouseProviderId, boolean>;
  canSwitchHouseProvider: boolean;
  llmReady: boolean;
  killSwitch: boolean;
  csrfToken?: string;
  walletAuth?: WalletAuthState;
  personalities?: PersonalityMeta[];
  byokProviders?: BYOKProviderMeta[];
  narrator?: Record<string, string[]>;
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
  status: MatchStatus;
  abortReason?: string;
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

export function isFinishedReplayStatus(status?: string): boolean {
  return status === 'settled' || status === 'finished';
}

export function formatFriendlyAbortReason(raw?: string): string {
  const trimmed = (raw || '').trim();
  if (!trimmed) {
    return 'This match closed before finishing on chain. Partial events are archived in Replays.';
  }
  if (
    /https?:\/\//i.test(trimmed) ||
    /context deadline exceeded|dial tcp|i\/o timeout|goroutine\s+\d+|rpc\./i.test(trimmed)
  ) {
    return 'The Gno.land network took too long to respond and this table closed early. Please deal a new match.';
  }
  return trimmed;
}

export type CreateMatchResult =
  | { ok: true; matchId: string }
  | { ok: false; rateLimited: true; reason: string; replaySuggestion: string }
  | {
      ok: false;
      rateLimited: false;
      code?: string;
      houseProvider?: string;
      error: string;
      seats?: SeatAvailability[];
    };

export interface SeatsCheckResult {
  ok: boolean;
  allAvailable: boolean;
  summary: string;
  seats: SeatAvailability[];
  error?: string;
}

export interface BYOKTestResult {
  ok: boolean;
  provider?: string;
  modelId?: string;
  latencyMs?: number;
  message?: string;
  error?: string;
}

export interface HouseProviderSwitchResult {
  ok: boolean;
  houseProvider?: HouseProviderId;
  houseKeyConfigured?: boolean;
  llmReady?: boolean;
  houseProvidersReady?: Record<HouseProviderId, boolean>;
  error?: string;
}

let cachedCSRFToken = '';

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
  'chain_status',
  'agent_status',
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

function postHeaders(extra?: Record<string, string>): Record<string, string> {
  const h: Record<string, string> = { 'Content-Type': 'application/json', ...extra };
  if (cachedCSRFToken) {
    h['X-CSRF-Token'] = cachedCSRFToken;
  }
  return h;
}

export async function fetchAppConfig(): Promise<PublicAppConfig | null> {
  const cfg = await getJSON<PublicAppConfig>('/api/config');
  if (cfg?.csrfToken) {
    cachedCSRFToken = cfg.csrfToken;
  }
  return cfg;
}

export async function fetchApiRoster(): Promise<{
  houseProvider: HouseProviderId;
  models: HouseModelOption[];
} | null> {
  const data = await getJSON<{
    houseProvider?: HouseProviderId;
    models?: HouseModelOption[];
    agents?: HouseModelOption[];
  }>('/api/roster');
  if (!data) return null;
  return {
    houseProvider: data.houseProvider === 'openrouter' ? 'openrouter' : 'groq',
    models: data.models ?? data.agents ?? [],
  };
}

export async function fetchApiLeaderboard(): Promise<ApiLeaderboardData | null> {
  return getJSON<ApiLeaderboardData>('/api/leaderboard');
}

export async function fetchApiReplays(
  limit = 20,
  mode?: MatchMode,
  status?: 'settled' | 'aborted' | 'all',
): Promise<ApiReplaySummary[] | null> {
  const params = new URLSearchParams({ limit: String(limit) });
  if (mode) params.set('mode', mode);
  if (status) params.set('status', status);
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

export async function testBYOKConnection(
  provider: BYOKProviderId,
  apiKey: string,
  modelId: string,
  configId?: string,
): Promise<BYOKTestResult> {
  try {
    const res = await fetch('/api/byok/test', {
      method: 'POST',
      credentials: 'same-origin',
      headers: postHeaders(),
      body: JSON.stringify({
        provider,
        apiKey,
        modelId,
        ...(configId ? { configId } : {}),
      }),
    });
    const data = (await res.json().catch(() => ({}))) as BYOKTestResult;
    if (!res.ok && !data.error) {
      return { ok: false, error: `HTTP ${res.status}` };
    }
    return data;
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : 'Network error testing connection',
    };
  }
}

export interface WalletChallengeResult {
  ok: boolean;
  nonce?: string;
  message?: string;
  purpose?: string;
  origin?: string;
  chainId?: string;
  expiresAt?: number;
  error?: string;
}

export async function requestWalletChallenge(address: string): Promise<WalletChallengeResult> {
  try {
    const res = await fetch('/api/auth/wallet/challenge', {
      method: 'POST',
      credentials: 'same-origin',
      headers: postHeaders(),
      body: JSON.stringify({ address }),
    });
    const data = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) {
      if (res.status === 404) {
        return {
          ok: false,
          error:
            'Wallet sign-in endpoint (/api/auth/wallet/challenge) returned 404. Restart/rebuild the Go backend server on :8080 from the latest code so the wallet auth routes are active.',
        };
      }
      return {
        ok: false,
        error: typeof data.error === 'string' ? data.error : `HTTP ${res.status}`,
      };
    }
    return {
      ok: true,
      nonce: typeof data.nonce === 'string' ? data.nonce : undefined,
      message: typeof data.message === 'string' ? data.message : undefined,
      purpose: typeof data.purpose === 'string' ? data.purpose : undefined,
      origin: typeof data.origin === 'string' ? data.origin : undefined,
      chainId: typeof data.chainId === 'string' ? data.chainId : undefined,
      expiresAt: typeof data.expiresAt === 'number' ? data.expiresAt : undefined,
    };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : 'Network error requesting wallet challenge',
    };
  }
}

export interface WalletVerifyPayload {
  nonce: string;
  address: string;
  mode: 'arbitrary' | 'tx';
  signed?: Record<string, unknown>;
  signature?: {
    pubKey: { typeUrl: string; value: string };
    signature: string;
  };
  encodedTransaction?: string;
  chainId?: string;
  accountNumber?: string;
  sequence?: string;
}

export interface WalletVerifyResult {
  ok: boolean;
  authenticated?: boolean;
  walletAddress?: string;
  byokConfigs?: SavedBYOKConfig[];
  seatPrefs?: PlayerSeatPref[];
  error?: string;
}

export async function verifyWalletSignature(
  payload: WalletVerifyPayload,
): Promise<WalletVerifyResult> {
  try {
    const res = await fetch('/api/auth/wallet/verify', {
      method: 'POST',
      credentials: 'same-origin',
      headers: postHeaders(),
      body: JSON.stringify(payload),
    });
    const data = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (typeof data.csrfToken === 'string' && data.csrfToken) {
      cachedCSRFToken = data.csrfToken;
    }
    if (!res.ok) {
      if (res.status === 404) {
        return {
          ok: false,
          error:
            'Wallet verification endpoint (/api/auth/wallet/verify) returned 404. Restart/rebuild the Go backend server on :8080 from the latest code.',
        };
      }
      return {
        ok: false,
        error: typeof data.error === 'string' ? data.error : `HTTP ${res.status}`,
      };
    }
    return {
      ok: true,
      authenticated: Boolean(data.authenticated),
      walletAddress: typeof data.walletAddress === 'string' ? data.walletAddress : '',
      byokConfigs: Array.isArray(data.byokConfigs) ? (data.byokConfigs as SavedBYOKConfig[]) : [],
      seatPrefs: Array.isArray(data.seatPrefs) ? (data.seatPrefs as PlayerSeatPref[]) : [],
    };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : 'Network error verifying wallet signature',
    };
  }
}

export async function logoutWalletSession(): Promise<boolean> {
  try {
    const res = await fetch('/api/auth/wallet/logout', {
      method: 'POST',
      credentials: 'same-origin',
      headers: postHeaders(),
    });
    const data = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (typeof data.csrfToken === 'string' && data.csrfToken) {
      cachedCSRFToken = data.csrfToken;
    }
    return res.ok;
  } catch {
    return false;
  }
}

export async function fetchPlayerBYOKConfigs(): Promise<{
  ok: boolean;
  walletAddress?: string;
  configs: SavedBYOKConfig[];
  seatPrefs: PlayerSeatPref[];
}> {
  try {
    const res = await fetch('/api/byok/configs', { credentials: 'same-origin' });
    if (!res.ok) {
      return { ok: false, configs: [], seatPrefs: [] };
    }
    const data = (await res.json()) as {
      walletAddress?: string;
      configs?: SavedBYOKConfig[];
      seatPrefs?: PlayerSeatPref[];
    };
    return {
      ok: true,
      walletAddress: data.walletAddress,
      configs: Array.isArray(data.configs) ? data.configs : [],
      seatPrefs: Array.isArray(data.seatPrefs) ? data.seatPrefs : [],
    };
  } catch {
    return { ok: false, configs: [], seatPrefs: [] };
  }
}

export async function savePlayerBYOKConfig(payload: {
  id?: string;
  label?: string;
  provider: BYOKProviderId;
  modelId: string;
  modelLabel?: string;
  apiKey?: string;
  customModel: boolean;
  customValidated: boolean;
}): Promise<{ ok: boolean; config?: SavedBYOKConfig; error?: string }> {
  try {
    const res = await fetch('/api/byok/configs', {
      method: 'POST',
      credentials: 'same-origin',
      headers: postHeaders(),
      body: JSON.stringify(payload),
    });
    const data = (await res.json().catch(() => ({}))) as {
      config?: SavedBYOKConfig;
      error?: string;
    };
    if (!res.ok || !data.config) {
      return { ok: false, error: data.error || `HTTP ${res.status}` };
    }
    return { ok: true, config: data.config };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : 'Network error saving BYOK config',
    };
  }
}

export async function deletePlayerBYOKConfig(
  configId: string,
): Promise<{ ok: boolean; error?: string }> {
  try {
    const res = await fetch(`/api/byok/configs/${encodeURIComponent(configId)}`, {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: postHeaders(),
    });
    const data = (await res.json().catch(() => ({}))) as { error?: string };
    if (!res.ok) {
      return { ok: false, error: data.error || `HTTP ${res.status}` };
    }
    return { ok: true };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : 'Network error deleting BYOK config',
    };
  }
}

export async function savePlayerSeatPrefs(seats: SeatSelection[]): Promise<boolean> {
  try {
    const prefs: PlayerSeatPref[] = seats.map((s) =>
      s.source === 'byok'
        ? { source: 'byok', byokConfigId: s.byokConfigId || '' }
        : { source: 'house', agentId: s.agentId || '' },
    );
    const res = await fetch('/api/byok/seats', {
      method: 'PUT',
      credentials: 'same-origin',
      headers: postHeaders(),
      body: JSON.stringify({ seats: prefs }),
    });
    return res.ok;
  } catch {
    return false;
  }
}

export async function switchHouseProvider(
  provider: HouseProviderId,
  adminToken?: string,
): Promise<HouseProviderSwitchResult> {
  try {
    const extra: Record<string, string> = {};
    if (adminToken && adminToken.trim()) {
      extra['X-Admin-Token'] = adminToken.trim();
    }
    const res = await fetch('/api/settings/house-provider', {
      method: 'POST',
      credentials: 'same-origin',
      headers: postHeaders(extra),
      body: JSON.stringify({ provider }),
    });
    const data = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) {
      return {
        ok: false,
        error: typeof data.error === 'string' ? data.error : `HTTP ${res.status}`,
      };
    }
    return {
      ok: true,
      houseProvider: data.houseProvider === 'openrouter' ? 'openrouter' : 'groq',
      houseKeyConfigured: Boolean(data.houseKeyConfigured ?? data.llmReady),
      llmReady: Boolean(data.llmReady),
      houseProvidersReady: data.houseProvidersReady as Record<HouseProviderId, boolean> | undefined,
    };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : 'Network error switching house provider',
    };
  }
}

function serializeSeatPayloads(seats: SeatSelection[]) {
  return seats.map((s) =>
    s.source === 'byok'
      ? s.byokConfigId && !(s.apiKey || '').trim()
        ? {
            source: 'byok',
            byokConfigId: s.byokConfigId,
          }
        : {
            source: 'byok',
            provider: s.provider,
            modelId: s.modelId,
            modelLabel: s.modelLabel,
            apiKey: s.apiKey,
            customModel: Boolean(s.customModel),
          }
      : {
          source: 'house',
          agentId: s.agentId,
        },
  );
}

export async function checkSeatsAvailability(
  seats: SeatSelection[],
  liveProbe = false,
): Promise<SeatsCheckResult | null> {
  try {
    const res = await fetch('/api/seats/check', {
      method: 'POST',
      credentials: 'same-origin',
      headers: postHeaders(),
      body: JSON.stringify({
        seats: serializeSeatPayloads(seats),
        liveProbe,
      }),
    });
    const data = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) {
      return {
        ok: false,
        allAvailable: false,
        summary: typeof data.error === 'string' ? data.error : `HTTP ${res.status}`,
        seats: [],
        error: typeof data.error === 'string' ? data.error : `HTTP ${res.status}`,
      };
    }
    const seatList = Array.isArray(data.seats) ? (data.seats as SeatAvailability[]) : [];
    return {
      ok: Boolean(data.ok),
      allAvailable: Boolean(data.allAvailable),
      summary: typeof data.summary === 'string' ? data.summary : '',
      seats: seatList,
    };
  } catch (err) {
    return {
      ok: false,
      allAvailable: false,
      summary: err instanceof Error ? err.message : 'Network error checking agents',
      seats: [],
      error: err instanceof Error ? err.message : 'Network error checking agents',
    };
  }
}

export async function createLiveMatch(
  mode: MatchMode,
  seats: SeatSelection[],
  detective: boolean,
): Promise<CreateMatchResult> {
  try {
    const payloadSeats = serializeSeatPayloads(seats);
    const res = await fetch('/api/matches', {
      method: 'POST',
      credentials: 'same-origin',
      headers: postHeaders(),
      body: JSON.stringify({ mode, seats: payloadSeats, detective }),
    });
    const data = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (typeof data.csrfToken === 'string' && data.csrfToken) {
      cachedCSRFToken = data.csrfToken;
    }
    if (res.status === 201 && typeof data.matchId === 'string') {
      return { ok: true, matchId: data.matchId };
    }
    if (res.status === 429) {
      return {
        ok: false,
        rateLimited: true,
        reason:
          typeof data.reason === 'string' && data.reason.trim()
            ? data.reason
            : 'Tavern tables are busy right now. Please wait a bit before dealing again.',
        replaySuggestion:
          typeof data.replaySuggestion === 'string' ? data.replaySuggestion.trim() : '',
      };
    }
    return {
      ok: false,
      rateLimited: false,
      code: typeof data.code === 'string' ? data.code : undefined,
      houseProvider: typeof data.houseProvider === 'string' ? data.houseProvider : undefined,
      seats: Array.isArray(data.seats) ? (data.seats as SeatAvailability[]) : undefined,
      error:
        typeof data.error === 'string'
          ? data.error
          : typeof data.reason === 'string'
            ? data.reason
            : `HTTP ${res.status}`,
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
      headers: postHeaders(),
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
