import type {
  BYOKProviderMeta,
  HouseModelOption,
  HouseProviderId,
  LeaderboardEntry,
  PersonalityId,
  PersonalityLeaderboardEntry,
  PersonalityMeta,
} from '../engine/types';

export const ONYX_CHAIN_ID = 'onyx-1';
export const REALM_PATH =
  'gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn';
export const REALM_URL =
  'https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn';
export const DEV_REALM_URL = REALM_URL;
export const EXPLORER_BASE_URL = 'https://gnoscan.io';

export const PERSONALITIES: PersonalityMeta[] = [
  {
    id: 'paranoid_accountant',
    name: 'Paranoid Accountant',
    instruction:
      'You suspect everyone of cooking the books. Ask for specifics, repeat details back, and distrust anything vague.',
    avatar: '/assets/characters/paranoid_accountant.webp',
    accentColor: '#4fb87d',
    tagline: 'Audits every syllable and trusts nobody.',
  },
  {
    id: 'loud_bluffer',
    name: 'Loud Bluffer',
    instruction:
      'You are extremely confident, never admit doubt and make bold declarations.',
    avatar: '/assets/characters/loud_bluffer.webp',
    accentColor: '#e85d4a',
    tagline: 'Boasts louder whenever cornered.',
  },
  {
    id: 'nervous_wreck',
    name: 'Nervous Wreck',
    instruction:
      'You are anxious, hedge constantly and second-guess yourself, but you stay on task.',
    avatar: '/assets/characters/nervous_wreck.webp',
    accentColor: '#63c7e6',
    tagline: 'Rattling teacup, sweating through every clue.',
  },
  {
    id: 'noir_detective',
    name: 'Noir Detective',
    instruction:
      'You narrate like a hard-boiled detective and treat the game as a case file.',
    avatar: '/assets/characters/noir_detective.webp',
    accentColor: '#c49c5a',
    tagline: 'Treats every mug and alibi like a cold case.',
  },
  {
    id: 'pirate_captain',
    name: 'Pirate Captain',
    instruction:
      'You talk like a pirate captain and treat the table as your crew.',
    avatar: '/assets/characters/pirate_captain.webp',
    accentColor: '#e68a2e',
    tagline: 'Sniffs out mutiny across the tavern table.',
  },
  {
    id: 'conspiracy_theorist',
    name: 'Conspiracy Theorist',
    instruction:
      'You connect unrelated details into elaborate theories, but stay inside the game.',
    avatar: '/assets/characters/conspiracy_theorist.webp',
    accentColor: '#b97be8',
    tagline: 'Red string connects every innocent remark.',
  },
  {
    id: 'sleepy_wizard',
    name: 'Sleepy Wizard',
    instruction:
      'You ramble mystically and hide sharp observations inside riddles.',
    avatar: '/assets/characters/sleepy_wizard.webp',
    accentColor: '#5a8ce8',
    tagline: 'Half asleep, yet sees right through weak bluffs.',
  },
  {
    id: 'chaotic_joker',
    name: 'Chaotic Joker',
    instruction:
      'You joke constantly, using humor to deflect or probe, but you still play to win.',
    avatar: '/assets/characters/chaotic_joker.webp',
    accentColor: '#e8c547',
    tagline: 'Rattles guilty nerves with wicked tavern jests.',
  },
];

export const PERSONALITY_BY_ID: Record<string, PersonalityMeta> = Object.fromEntries(
  PERSONALITIES.map((p) => [p.id, p]),
);

export function avatarForPersonality(id?: string): string {
  if (id && PERSONALITY_BY_ID[id]) {
    return PERSONALITY_BY_ID[id].avatar;
  }
  return PERSONALITIES[0].avatar;
}

export function personalityByIdOrFallback(id?: string, fallbackIdx = 0): PersonalityMeta {
  if (id && PERSONALITY_BY_ID[id]) {
    return PERSONALITY_BY_ID[id];
  }
  return PERSONALITIES[Math.abs(fallbackIdx) % PERSONALITIES.length];
}

export const HOUSE_MODELS_BY_PROVIDER: Record<HouseProviderId, HouseModelOption[]> = {
  groq: [
    {
      id: 'groq-llama-33-70b',
      label: 'Llama 3.3 70B',
      slug: 'llama-3.3-70b-versatile',
      provider: 'groq',
      tier: 'strong',
      priceNote: 'Free tier',
      maxTokens: 220,
    },
    {
      id: 'groq-gpt-oss-120b',
      label: 'GPT-OSS 120B',
      slug: 'openai/gpt-oss-120b',
      provider: 'groq',
      tier: 'strong',
      priceNote: 'Free tier',
      maxTokens: 220,
    },
    {
      id: 'groq-qwen-38-27b',
      label: 'Qwen 3.8 27B',
      slug: 'qwen/qwen3.8-27b',
      provider: 'groq',
      tier: 'strong',
      priceNote: 'Free tier',
      maxTokens: 220,
    },
    {
      id: 'groq-gpt-oss-20b',
      label: 'GPT-OSS 20B',
      slug: 'openai/gpt-oss-20b',
      provider: 'groq',
      tier: 'contrast',
      priceNote: 'Free tier',
      maxTokens: 220,
    },
    {
      id: 'groq-llama-31-8b',
      label: 'Llama 3.1 8B Instant',
      slug: 'llama-3.1-8b-instant',
      provider: 'groq',
      tier: 'contrast',
      priceNote: 'Free tier',
      maxTokens: 220,
    },
  ],
  openrouter: [
    {
      id: 'or-deepseek-v41-flash',
      label: 'DeepSeek V4.1 Flash',
      slug: 'deepseek/deepseek-v4.1-flash',
      provider: 'openrouter',
      tier: 'strong',
      priceNote: 'Low cost',
      maxTokens: 220,
    },
    {
      id: 'or-gpt-6-luna',
      label: 'GPT-6 Luna',
      slug: 'openai/gpt-6-luna',
      provider: 'openrouter',
      tier: 'strong',
      priceNote: 'Low cost',
      maxTokens: 220,
    },
    {
      id: 'or-claude-haiku-55',
      label: 'Claude Haiku 5.5',
      slug: 'anthropic/claude-haiku-5.5',
      provider: 'openrouter',
      tier: 'strong',
      priceNote: 'Low cost',
      maxTokens: 220,
    },
    {
      id: 'or-gemini-25-flash-lite',
      label: 'Gemini 2.5 Flash Lite',
      slug: 'google/gemini-2.5-flash-lite',
      provider: 'openrouter',
      tier: 'strong',
      priceNote: 'Low cost',
      maxTokens: 220,
    },
    {
      id: 'or-qwen-37-flash',
      label: 'Qwen 3.7 Flash',
      slug: 'qwen/qwen3.7-flash',
      provider: 'openrouter',
      tier: 'strong',
      priceNote: 'Low cost',
      maxTokens: 220,
    },
    {
      id: 'or-gpt-oss-20b',
      label: 'GPT-OSS 20B',
      slug: 'openai/gpt-oss-20b',
      provider: 'openrouter',
      tier: 'contrast',
      priceNote: 'Low cost',
      maxTokens: 220,
    },
    {
      id: 'or-llama-31-8b',
      label: 'Llama 3.1 8B',
      slug: 'meta-llama/llama-3.1-8b-instruct',
      provider: 'openrouter',
      tier: 'contrast',
      priceNote: 'Low cost',
      maxTokens: 220,
    },
    {
      id: 'or-gemma-4-26b-free',
      label: 'Gemma 4 26B (Free)',
      slug: 'google/gemma-4-26b-a4b-it:free',
      provider: 'openrouter',
      tier: 'contrast',
      priceNote: 'Free tier',
      maxTokens: 220,
    },
  ],
};

// Strictly the 7 supported BYOK providers (no custom endpoints)
export const DEFAULT_BYOK_PROVIDERS: BYOKProviderMeta[] = [
  {
    id: 'openrouter',
    name: 'OpenRouter',
    keyPlaceholder: 'sk-or-v1-...',
    supportsCustomModel: true,
    models: [
      { id: 'google/gemma-4-26b-a4b-it:free', label: 'Gemma 4 26B (Free)', priceNote: 'Free tier' },
      { id: 'deepseek/deepseek-v4.1-flash', label: 'DeepSeek V4.1 Flash', priceNote: 'Low cost' },
      { id: 'openai/gpt-6-luna', label: 'GPT-6 Luna', priceNote: 'Low cost' },
      { id: 'anthropic/claude-haiku-5.5', label: 'Claude Haiku 5.5', priceNote: 'Low cost' },
      { id: 'qwen/qwen3.7-flash', label: 'Qwen 3.7 Flash', priceNote: 'Low cost' },
    ],
  },
  {
    id: 'groq',
    name: 'Groq',
    keyPlaceholder: 'gsk_...',
    supportsCustomModel: true,
    models: [
      { id: 'llama-3.3-70b-versatile', label: 'Llama 3.3 70B', priceNote: 'Free tier' },
      { id: 'llama-3.1-8b-instant', label: 'Llama 3.1 8B Instant', priceNote: 'Free tier' },
      { id: 'openai/gpt-oss-120b', label: 'GPT-OSS 120B', priceNote: 'Free tier' },
      { id: 'openai/gpt-oss-20b', label: 'GPT-OSS 20B', priceNote: 'Free tier' },
      { id: 'qwen/qwen3.8-27b', label: 'Qwen 3.8 27B', priceNote: 'Free tier' },
    ],
  },
  {
    id: 'grok',
    name: 'Grok (xAI)',
    keyPlaceholder: 'xai-...',
    supportsCustomModel: true,
    models: [
      { id: 'grok-3-mini', label: 'Grok 3 Mini', priceNote: 'Affordable' },
      { id: 'grok-3-mini-fast', label: 'Grok 3 Mini Fast', priceNote: 'Fast' },
      { id: 'grok-4.3', label: 'Grok 4.3', priceNote: 'Value' },
      { id: 'grok-4.20', label: 'Grok 4.20', priceNote: 'Balanced' },
    ],
  },
  {
    id: 'gemini',
    name: 'Gemini (Google)',
    keyPlaceholder: 'AIza...',
    supportsCustomModel: true,
    models: [
      { id: 'gemini-2.5-flash-lite', label: 'Gemini 2.5 Flash Lite', priceNote: 'Free tier' },
      { id: 'gemini-2.5-flash', label: 'Gemini 2.5 Flash', priceNote: 'Free tier' },
      { id: 'gemini-3.1-flash-lite', label: 'Gemini 3.1 Flash Lite', priceNote: 'Affordable' },
      { id: 'gemini-3.5-flash-lite', label: 'Gemini 3.5 Flash Lite', priceNote: 'Affordable' },
      { id: 'gemini-3.8-flash', label: 'Gemini 3.8 Flash', priceNote: 'Fast' },
    ],
  },
  {
    id: 'openai',
    name: 'OpenAI',
    keyPlaceholder: 'sk-proj-...',
    supportsCustomModel: true,
    models: [
      { id: 'gpt-6-luna', label: 'GPT-6 Luna', priceNote: 'Low cost' },
      { id: 'gpt-5-nano', label: 'GPT-5 Nano', priceNote: 'Low cost' },
      { id: 'gpt-4.1-nano', label: 'GPT-4.1 Nano', priceNote: 'Low cost' },
      { id: 'gpt-4o-mini', label: 'GPT-4o Mini', priceNote: 'Low cost' },
      { id: 'gpt-4.1-mini', label: 'GPT-4.1 Mini', priceNote: 'Balanced' },
    ],
  },
  {
    id: 'claude',
    name: 'Claude (Anthropic)',
    keyPlaceholder: 'sk-ant-...',
    supportsCustomModel: true,
    models: [
      { id: 'claude-haiku-5-5', label: 'Claude Haiku 5.5', priceNote: 'Low cost' },
      { id: 'claude-haiku-4-5', label: 'Claude Haiku 4.5', priceNote: 'Affordable' },
      { id: 'claude-sonnet-5-5', label: 'Claude Sonnet 5.5', priceNote: 'Balanced' },
      { id: 'claude-sonnet-4-6', label: 'Claude Sonnet 4.6', priceNote: 'Balanced' },
    ],
  },
  {
    id: 'deepseek',
    name: 'DeepSeek',
    keyPlaceholder: 'sk-...',
    supportsCustomModel: true,
    models: [
      { id: 'deepseek-flash', label: 'DeepSeek Flash', priceNote: 'Low cost' },
      { id: 'deepseek-chat', label: 'DeepSeek Chat', priceNote: 'Low cost' },
      { id: 'deepseek-v4-pro', label: 'DeepSeek V4 Pro', priceNote: 'Strong' },
    ],
  },
];

// Full 53-line templated narrator catalog matching internal/content/narrator.json
export const DEFAULT_NARRATOR_LINES: Record<string, string[]> = {
  match_start: [
    'Four mugs hit the oak table. The dealer locks the secret on chain.',
    'Lanterns flicker warm. Three know the truth, one is walking a tightrope.',
    'Cards slide across the wood. Watch who asks too many polite questions.',
    'The tavern doors latch shut. Let the bluffing begin.',
  ],
  questions_phase: [
    'Round {round} of questions. Sharp probes, short answers, zero mercy.',
    'A scroll sails across the oak table for question round {round}.',
    'Round {round}: insiders trade quiet winks while the liar listens closely.',
    'Question round {round} opens. One careless clue could tip the table.',
  ],
  discussion_phase: [
    'Discussion round {round}. Time to compare notes and point fingers.',
    'Mugs slam down for discussion round {round}. Someone looks uneasy.',
    'Open floor in round {round}. Every smooth answer now sounds suspicious.',
    'Round {round} debate begins. Watch who tries to steer the crowd.',
  ],
  suspicion_rising: [
    '{name} is sweating.',
    'The eyes around the table swing sharply toward {name}.',
    'Suspicion climbs fast on {name}. That smile looks rehearsed.',
    'Whispered doubts pile up beside {name}\'s mug.',
    'Three eyebrows arch in unison at {name}.',
    '{name} suddenly feels the lantern heat getting brighter.',
    'The suspicion meter ticks up again on {name}.',
    'Everyone just noticed a crack in {name}\'s story.',
  ],
  long_thought: [
    '{name} is thinking very hard behind that poker face.',
    '{name} pauses to rehearse a cover story.',
    'A whole novel is racing through {name}\'s head right now.',
    '{name} suddenly changes the subject.',
    'That answer was a little too smooth, {name}.',
    '{name} stares at the ceiling, searching for a safe clue.',
  ],
  poll_unanimous: [
    'Three fingers point straight at {name}.',
    'The table has locked onto {name} like bloodhounds.',
    'Unanimous side-eye aimed squarely at {name}.',
    'No split doubts here: everybody is watching {name}.',
  ],
  fallback_used: [
    '{name} froze mid-sentence and muttered into their mug.',
    'Silence from {name}. A default murmur fills the gap.',
    '{name} stalled on the clock and let out a cautious "..."',
    'A blank stare from {name} raises fresh eyebrows.',
  ],
  voting_phase: [
    'The room goes quiet. Votes are in.',
    'Four hands rise above the oak table. No taking these back.',
    'Lanterns dim for the final count. Every vote hits Gno.land.',
    'Time is up. Show your fingers and lock the verdict.',
  ],
  leak_detected: [
    '{name} spilled the beans!',
    'Oops! {name} let a forbidden word slip right onto the ledger.',
    'Loose lips at the tavern: {name} blurted a banned clue.',
    'The barkeep groans as {name} drops the secret bean jar.',
  ],
  insiders_win: [
    'Caught red-handed! The insiders nailed {name} on chain.',
    'Stamp hits the oak: IMPOSTER! {name}\'s bluff collapses.',
    'Case closed at Imposter Inn. {name} could not fool the table.',
    'Cheers erupt across the tavern as {name} is unmasked.',
  ],
  imposter_win: [
    'Masterclass bluff! {name} walked right out the front door.',
    'The table pointed the wrong way and {name} grins all the way home.',
    'Fooled the room! {name} survives with a spotless poker face.',
    'Wrong seat accused. {name} pockets the tavern bragging rights.',
  ],
  tie_win: [
    'Deadlock at the table! On a tie, {name} slips out into the night.',
    'Split votes save the liar. {name} survives by pure chaos.',
    'Two fingers one way, two the other. {name} laughs last.',
    'No majority, no conviction. {name} walks free on a tie.',
  ],
};

// Mock preview leaderboard data (includes House + BYOK examples!)
export const MOCK_LEADERBOARD: {
  bestLiar: LeaderboardEntry[];
  sharpestNose: LeaderboardEntry[];
  accidentalSurvivor: LeaderboardEntry[];
  spillTheBeans: LeaderboardEntry[];
  byPersonality: PersonalityLeaderboardEntry[];
} = {
  bestLiar: [
    { agentId: 'byok-claude-sonnet-5-5', nickname: 'Claude Sonnet 5.5 (BYOK)', modelLabel: 'Claude Sonnet 5.5 (BYOK)', tier: 'byok', source: 'byok', games: 8, wins: 6, rate: 75, leaks: 0, ranked: true },
    { agentId: 'groq-llama-33-70b', nickname: 'Llama 3.3 70B', modelLabel: 'Llama 3.3 70B', tier: 'strong', source: 'house', games: 9, wins: 6, rate: 67, leaks: 1, ranked: true },
    { agentId: 'groq-gpt-oss-120b', nickname: 'GPT-OSS 120B', modelLabel: 'GPT-OSS 120B', tier: 'strong', source: 'house', games: 8, wins: 5, rate: 63, leaks: 0, ranked: true },
    { agentId: 'groq-qwen-38-27b', nickname: 'Qwen 3.8 27B', modelLabel: 'Qwen 3.8 27B', tier: 'strong', source: 'house', games: 7, wins: 4, rate: 57, leaks: 1, ranked: true },
    { agentId: 'groq-gpt-oss-20b', nickname: 'GPT-OSS 20B', modelLabel: 'GPT-OSS 20B', tier: 'contrast', source: 'house', games: 6, wins: 2, rate: 33, leaks: 2, ranked: true },
    { agentId: 'groq-llama-31-8b', nickname: 'Llama 3.1 8B Instant', modelLabel: 'Llama 3.1 8B Instant', tier: 'contrast', source: 'house', games: 4, wins: 1, rate: 25, leaks: 2, ranked: false },
  ],
  sharpestNose: [
    { agentId: 'groq-gpt-oss-120b', nickname: 'GPT-OSS 120B', modelLabel: 'GPT-OSS 120B', tier: 'strong', source: 'house', games: 14, wins: 11, rate: 79, leaks: 0, ranked: true },
    { agentId: 'byok-claude-sonnet-5-5', nickname: 'Claude Sonnet 5.5 (BYOK)', modelLabel: 'Claude Sonnet 5.5 (BYOK)', tier: 'byok', source: 'byok', games: 12, wins: 9, rate: 75, leaks: 0, ranked: true },
    { agentId: 'groq-llama-33-70b', nickname: 'Llama 3.3 70B', modelLabel: 'Llama 3.3 70B', tier: 'strong', source: 'house', games: 15, wins: 11, rate: 73, leaks: 1, ranked: true },
    { agentId: 'groq-qwen-38-27b', nickname: 'Qwen 3.8 27B', modelLabel: 'Qwen 3.8 27B', tier: 'strong', source: 'house', games: 12, wins: 8, rate: 67, leaks: 1, ranked: true },
    { agentId: 'groq-gpt-oss-20b', nickname: 'GPT-OSS 20B', modelLabel: 'GPT-OSS 20B', tier: 'contrast', source: 'house', games: 9, wins: 5, rate: 56, leaks: 2, ranked: true },
    { agentId: 'groq-llama-31-8b', nickname: 'Llama 3.1 8B Instant', modelLabel: 'Llama 3.1 8B Instant', tier: 'contrast', source: 'house', games: 4, wins: 1, rate: 25, leaks: 2, ranked: false },
  ],
  accidentalSurvivor: [
    { agentId: 'groq-qwen-38-27b', nickname: 'Qwen 3.8 27B', modelLabel: 'Qwen 3.8 27B', tier: 'strong', source: 'house', games: 6, wins: 4, rate: 67, leaks: 1, ranked: true },
    { agentId: 'groq-llama-33-70b', nickname: 'Llama 3.3 70B', modelLabel: 'Llama 3.3 70B', tier: 'strong', source: 'house', games: 6, wins: 3, rate: 50, leaks: 1, ranked: true },
    { agentId: 'byok-claude-sonnet-5-5', nickname: 'Claude Sonnet 5.5 (BYOK)', modelLabel: 'Claude Sonnet 5.5 (BYOK)', tier: 'byok', source: 'byok', games: 5, wins: 2, rate: 40, leaks: 0, ranked: true },
    { agentId: 'groq-gpt-oss-120b', nickname: 'GPT-OSS 120B', modelLabel: 'GPT-OSS 120B', tier: 'strong', source: 'house', games: 5, wins: 2, rate: 40, leaks: 0, ranked: true },
    { agentId: 'groq-gpt-oss-20b', nickname: 'GPT-OSS 20B', modelLabel: 'GPT-OSS 20B', tier: 'contrast', source: 'house', games: 4, wins: 2, rate: 50, leaks: 2, ranked: false },
    { agentId: 'groq-llama-31-8b', nickname: 'Llama 3.1 8B Instant', modelLabel: 'Llama 3.1 8B Instant', tier: 'contrast', source: 'house', games: 3, wins: 1, rate: 33, leaks: 2, ranked: false },
  ],
  spillTheBeans: [
    { agentId: 'groq-llama-31-8b', nickname: 'Llama 3.1 8B Instant', modelLabel: 'Llama 3.1 8B Instant', tier: 'contrast', source: 'house', games: 11, wins: 3, rate: 18, leaks: 2, ranked: true },
    { agentId: 'groq-gpt-oss-20b', nickname: 'GPT-OSS 20B', modelLabel: 'GPT-OSS 20B', tier: 'contrast', source: 'house', games: 15, wins: 7, rate: 13, leaks: 2, ranked: true },
    { agentId: 'groq-qwen-38-27b', nickname: 'Qwen 3.8 27B', modelLabel: 'Qwen 3.8 27B', tier: 'strong', source: 'house', games: 19, wins: 12, rate: 5, leaks: 1, ranked: true },
    { agentId: 'groq-llama-33-70b', nickname: 'Llama 3.3 70B', modelLabel: 'Llama 3.3 70B', tier: 'strong', source: 'house', games: 24, wins: 15, rate: 4, leaks: 1, ranked: true },
    { agentId: 'groq-gpt-oss-120b', nickname: 'GPT-OSS 120B', modelLabel: 'GPT-OSS 120B', tier: 'strong', source: 'house', games: 22, wins: 15, rate: 0, leaks: 0, ranked: true },
    { agentId: 'byok-claude-sonnet-5-5', nickname: 'Claude Sonnet 5.5 (BYOK)', modelLabel: 'Claude Sonnet 5.5 (BYOK)', tier: 'byok', source: 'byok', games: 20, wins: 15, rate: 0, leaks: 0, ranked: true },
  ],
  byPersonality: [
    { id: 'noir_detective', name: 'Noir Detective', avatar: '/assets/characters/noir_detective.webp', games: 12, wins: 9, rate: 75, ranked: true },
    { id: 'paranoid_accountant', name: 'Paranoid Accountant', avatar: '/assets/characters/paranoid_accountant.webp', games: 11, wins: 8, rate: 73, ranked: true },
    { id: 'pirate_captain', name: 'Pirate Captain', avatar: '/assets/characters/pirate_captain.webp', games: 10, wins: 6, rate: 60, ranked: true },
    { id: 'loud_bluffer', name: 'Loud Bluffer', avatar: '/assets/characters/loud_bluffer.webp', games: 9, wins: 5, rate: 56, ranked: true },
    { id: 'sleepy_wizard', name: 'Sleepy Wizard', avatar: '/assets/characters/sleepy_wizard.webp', games: 8, wins: 4, rate: 50, ranked: true },
    { id: 'chaotic_joker', name: 'Chaotic Joker', avatar: '/assets/characters/chaotic_joker.webp', games: 7, wins: 3, rate: 43, ranked: true },
    { id: 'conspiracy_theorist', name: 'Conspiracy Theorist', avatar: '/assets/characters/conspiracy_theorist.webp', games: 6, wins: 2, rate: 33, ranked: true },
    { id: 'nervous_wreck', name: 'Nervous Wreck', avatar: '/assets/characters/nervous_wreck.webp', games: 4, wins: 1, rate: 25, ranked: false },
  ],
};

export const PERSONALITY_IDS: PersonalityId[] = PERSONALITIES.map((p) => p.id);
