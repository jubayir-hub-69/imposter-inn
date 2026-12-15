export type MatchMode = 'knowing' | 'chaos';

export type MatchStatus = 'running' | 'settled' | 'finished' | 'aborted';

export type ChainStatusState =
  | 'submitting'
  | 'retrying'
  | 'checking'
  | 'confirmed'
  | 'failed';

export type AgentHealthStatus =
  | 'available'
  | 'checking'
  | 'out_of_credit'
  | 'rate_limited'
  | 'auth_error'
  | 'unavailable';

export interface SeatAvailability {
  seat: number;
  agentId?: string;
  label: string;
  provider: string;
  modelId: string;
  source: 'house' | 'byok';
  status: AgentHealthStatus;
  available: boolean;
  reason?: string;
  latencyMs?: number;
  checkedAt?: number;
}

export interface AgentStatusPayload {
  phase: string;
  round: number;
  checking: boolean;
  allAvailable: boolean;
  summary: string;
  seats: SeatAvailability[];
}

export type MatchPhase =
  | 'created'
  | 'questions'
  | 'discussion'
  | 'polling'
  | 'voting'
  | 'awaiting_reveal'
  | 'settled'
  | 'aborted';

export type PersonalityId =
  | 'paranoid_accountant'
  | 'loud_bluffer'
  | 'nervous_wreck'
  | 'noir_detective'
  | 'pirate_captain'
  | 'conspiracy_theorist'
  | 'sleepy_wizard'
  | 'chaotic_joker';

export type HouseProviderId = 'groq' | 'openrouter';

export type BYOKProviderId =
  | 'openrouter'
  | 'groq'
  | 'grok'
  | 'gemini'
  | 'openai'
  | 'claude'
  | 'deepseek';

export type ExpressionState =
  | 'neutral'
  | 'talking'
  | 'thinking'
  | 'suspicious'
  | 'sweating'
  | 'smug'
  | 'caught'
  | 'victorious';

export interface PersonalityMeta {
  id: PersonalityId;
  name: string;
  instruction: string;
  avatar: string;
  accentColor: string;
  tagline: string;
}

export interface HouseModelOption {
  id: string;
  label: string;
  slug: string;
  provider: HouseProviderId;
  tier: 'strong' | 'contrast';
  priceNote?: string;
  maxTokens: number;
  games?: number;
  winRate?: number;
  ranked?: boolean;
}

export interface BYOKModelOption {
  id: string;
  label: string;
  priceNote?: string;
}

export interface BYOKProviderMeta {
  id: BYOKProviderId;
  name: string;
  keyPlaceholder: string;
  supportsCustomModel: boolean;
  models: BYOKModelOption[];
}

export interface WalletAuthState {
  provider: 'adena';
  authenticated: boolean;
  walletAddress: string;
}

export interface SavedBYOKConfig {
  id: string;
  label: string;
  provider: BYOKProviderId;
  modelId: string;
  modelLabel: string;
  customModel: boolean;
  customValidated: boolean;
  keyHint: string;
  createdAt: number;
  updatedAt: number;
}

export interface PlayerSeatPref {
  source: 'house' | 'byok';
  agentId?: string;
  byokConfigId?: string;
}

export interface SeatSelection {
  source: 'house' | 'byok';
  // House fields
  agentId?: string;
  // Saved authenticated BYOK config reference (encrypted key resolved server-side)
  byokConfigId?: string;
  keyHint?: string;
  // BYOK fields (inline apiKey stays in browser memory only; never persisted in localStorage)
  provider?: BYOKProviderId;
  modelId?: string;
  modelLabel?: string;
  apiKey?: string;
  customModel?: boolean;
  customValidated?: boolean;
}

export interface SeatInfo {
  idx: number;
  agentId: string;
  label: string; // Model display name, e.g. "GPT-OSS 120B" or "Claude Sonnet 5.5 (BYOK)"
  nickname: string; // Dealt personality name (separate from model)
  mascot: string; // Personality ID
  avatar?: string; // Pixel-art portrait URL (/assets/characters/<personalityId>.webp)
  personalityId?: string;
  source: 'house' | 'byok';
  provider?: string;
  tier: string;
}

export interface MatchCreatedPayload {
  matchId: string;
  mode: MatchMode;
  detective: boolean;
  realmPath: string;
  chainId: string;
  tableId?: number;
}

export interface SeatsAssignedPayload {
  seats: SeatInfo[];
}

export interface PersonalityDealtPayload {
  seat: number;
  personalityId: string;
  name: string;
  text: string;
  avatar?: string;
  accentColor?: string;
}

export interface RolesPayload {
  imposterSeat: number;
  secret: string;
  hint: string;
  alt: string;
}

export interface PhaseChangedPayload {
  phase: MatchPhase;
  round?: number;
}

export interface ThoughtPayload {
  seat: number;
  text: string;
}

export interface QuestionAskedPayload {
  seat: number;
  to: number;
  text: string;
  round: number;
}

export interface AnswerGivenPayload {
  seat: number;
  to: number;
  text: string;
  round: number;
}

export interface MessagePostedPayload {
  seat: number;
  text: string;
  round: number;
}

export interface SuspicionPollEntry {
  seat: number;
  suspect: number;
  confidence: number;
}

export interface SuspicionPollPayload {
  round: number;
  polls: SuspicionPollEntry[];
}

export interface VoteCastPayload {
  seat: number;
  suspect: number;
}

export interface RevealPayload {
  imposterSeat: number;
  secret: string;
  forbidden: string[];
  personalities: string[];
  leakers: number[];
  commit: string;
  salt: string;
}

export interface SettledPayload {
  accused: number;
  insidersWin: boolean;
  votes: number[];
  txHashes: Record<string, string> | string[];
  tableUrl: string;
  explorerUrl: string;
}

export interface ChainTxPayload {
  kind: string;
  seat?: number;
  hash: string;
  status: 'pending' | 'confirmed' | 'failed';
}

export interface ChainStatusPayload {
  kind: string;
  state: ChainStatusState;
  attempt?: number;
  maxAttempts?: number;
  message: string;
  txHash?: string;
}

export interface FallbackPayload {
  seat: number;
  reason: string;
}

export interface AbortedPayload {
  reason: string;
}

export type MatchEvent =
  | { seq: number; t: number; type: 'match_created'; payload: MatchCreatedPayload }
  | { seq: number; t: number; type: 'seats_assigned'; payload: SeatsAssignedPayload }
  | { seq: number; t: number; type: 'personality_dealt'; payload: PersonalityDealtPayload }
  | { seq: number; t: number; type: 'roles'; payload: RolesPayload }
  | { seq: number; t: number; type: 'phase_changed'; payload: PhaseChangedPayload }
  | { seq: number; t: number; type: 'thought'; payload: ThoughtPayload }
  | { seq: number; t: number; type: 'question_asked'; payload: QuestionAskedPayload }
  | { seq: number; t: number; type: 'answer_given'; payload: AnswerGivenPayload }
  | { seq: number; t: number; type: 'message_posted'; payload: MessagePostedPayload }
  | { seq: number; t: number; type: 'suspicion_poll'; payload: SuspicionPollPayload }
  | { seq: number; t: number; type: 'vote_cast'; payload: VoteCastPayload }
  | { seq: number; t: number; type: 'reveal'; payload: RevealPayload }
  | { seq: number; t: number; type: 'settled'; payload: SettledPayload }
  | { seq: number; t: number; type: 'chain_tx'; payload: ChainTxPayload }
  | { seq: number; t: number; type: 'chain_status'; payload: ChainStatusPayload }
  | { seq: number; t: number; type: 'agent_status'; payload: AgentStatusPayload }
  | { seq: number; t: number; type: 'fallback'; payload: FallbackPayload }
  | { seq: number; t: number; type: 'aborted'; payload: AbortedPayload };

export interface LeaderboardEntry {
  agentId: string;
  nickname: string;
  modelLabel: string;
  mascot?: string;
  tier: string;
  source: 'house' | 'byok';
  games: number;
  wins: number;
  rate: number;
  leaks: number;
  ranked?: boolean;
}

export interface PersonalityLeaderboardEntry {
  id: string;
  name: string;
  avatar?: string;
  games: number;
  wins: number;
  rate: number;
  ranked?: boolean;
}

export type ScreenName = 'home' | 'match' | 'leaderboard' | 'replays' | 'about';
