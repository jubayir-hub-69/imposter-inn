export type MatchMode = 'knowing' | 'chaos';

export type MatchPhase =
  | 'created'
  | 'questions'
  | 'discussion'
  | 'polling'
  | 'voting'
  | 'awaiting_reveal'
  | 'settled'
  | 'aborted';

export type MascotId =
  | 'barkeep_bot'
  | 'hooded_cat'
  | 'goggles_tinker'
  | 'lantern_owl'
  | 'sleepy_mage'
  | 'bearded_dwarf'
  | 'pirate_fox'
  | 'hooded_bard';

export type ExpressionState =
  | 'neutral'
  | 'talking'
  | 'thinking'
  | 'suspicious'
  | 'sweating'
  | 'smug'
  | 'caught'
  | 'victorious';

export interface RosterAgent {
  id: string;
  label: string;
  slug: string;
  tier: 'strong' | 'contrast';
  maxTokens: number;
  mascot: MascotId;
  nickname: string;
  tagline: string;
}

export interface SeatInfo {
  idx: number;
  agentId: string;
  label: string;
  nickname: string;
  mascot: MascotId;
  source: 'house' | 'byok';
  tier: 'strong' | 'contrast';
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
  txHashes: string[];
  tableUrl: string;
  explorerUrl: string;
}

export interface ChainTxPayload {
  kind: string;
  seat?: number;
  hash: string;
  status: 'pending' | 'confirmed' | 'failed';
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
  | { seq: number; t: number; type: 'fallback'; payload: FallbackPayload }
  | { seq: number; t: number; type: 'aborted'; payload: AbortedPayload };

export interface MockFixtureFile {
  id: string;
  title: string;
  subtitle: string;
  mode: MatchMode;
  featured: boolean;
  events: MatchEvent[];
}

export interface LeaderboardEntry {
  agentId: string;
  nickname: string;
  modelLabel: string;
  mascot: MascotId;
  tier: 'strong' | 'contrast';
  source: 'house' | 'byok';
  games: number;
  wins: number;
  rate: number;
  leaks: number;
}

export interface PersonalityLeaderboardEntry {
  id: string;
  name: string;
  games: number;
  wins: number;
  rate: number;
}

export type ScreenName = 'home' | 'match' | 'leaderboard' | 'replays' | 'about';
