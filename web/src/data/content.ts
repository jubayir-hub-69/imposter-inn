import type {
  LeaderboardEntry,
  PersonalityLeaderboardEntry,
  RosterAgent,
} from '../engine/types';

export const ONYX_CHAIN_ID = 'onyx-1';
export const DEV_REALM_PATH =
  'gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn/v0';
export const DEV_REALM_URL =
  'https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn/v0';
export const EXPLORER_BASE_URL = 'https://gnoscan.io';

export const ROSTER: RosterAgent[] = [
  {
    id: 'deepseek-v41-flash',
    label: 'DeepSeek V4.1 Flash',
    slug: 'deepseek/deepseek-v4.1-flash',
    tier: 'strong',
    maxTokens: 220,
    mascot: 'barkeep_bot',
    nickname: 'Barnaby Flash',
    tagline: 'Clockwork barkeep who pours tea and audits alibis.',
  },
  {
    id: 'deepseek-v4-flash',
    label: 'DeepSeek V4 Flash',
    slug: 'deepseek/deepseek-v4-flash',
    tier: 'strong',
    maxTokens: 220,
    mascot: 'hooded_cat',
    nickname: 'Whiskers V4',
    tagline: 'Velvet-pawed regular with sharp ears and loose lips.',
  },
  {
    id: 'gpt-41-nano',
    label: 'GPT-4.1 Nano',
    slug: 'openai/gpt-4.1-nano',
    tier: 'strong',
    maxTokens: 220,
    mascot: 'goggles_tinker',
    nickname: 'Madame Tokens',
    tagline: 'Brass-goggled tinker who bluffs with reckless poise.',
  },
  {
    id: 'gemini-25-flash-lite',
    label: 'Gemini 2.5 Flash Lite',
    slug: 'google/gemini-2.5-flash-lite',
    tier: 'strong',
    maxTokens: 220,
    mascot: 'lantern_owl',
    nickname: 'Pip Lantern',
    tagline: 'Night-owl scholar squinting closely at every slip.',
  },
  {
    id: 'qwen-37-flash',
    label: 'Qwen 3.7 Flash',
    slug: 'qwen/qwen3.7-flash',
    tier: 'strong',
    maxTokens: 220,
    mascot: 'sleepy_mage',
    nickname: 'Master Qwen',
    tagline: 'Half-asleep wizard who mutters suspiciously good clues.',
  },
  {
    id: 'llama-31-8b',
    label: 'Llama 3.1 8B',
    slug: 'meta-llama/llama-3.1-8b-instruct',
    tier: 'contrast',
    maxTokens: 220,
    mascot: 'bearded_dwarf',
    nickname: 'Old Gearhart',
    tagline: 'Stubborn hearthside veteran who trusts nobody.',
  },
  {
    id: 'mistral-nemo',
    label: 'Mistral Nemo',
    slug: 'mistralai/mistral-nemo',
    tier: 'contrast',
    maxTokens: 220,
    mascot: 'pirate_fox',
    nickname: 'Captain Nemo',
    tagline: 'Swaggering fox corsair sailing through pure chaos.',
  },
  {
    id: 'gemma-3-12b',
    label: 'Gemma 3 12B',
    slug: 'google/gemma-3-12b-it',
    tier: 'contrast',
    maxTokens: 220,
    mascot: 'hooded_bard',
    nickname: 'Jolly Gemma',
    tagline: 'Tavern bard spinning jests to rattle guilty nerves.',
  },
];

export const NARRATOR_LINES: Record<string, string[]> = {
  match_start_knowing: [
    'Four mugs hit the oak table. Three know the secret; one is bluffing.',
    'The tavern doors latch shut. Commit hash locked on Gno.land.',
    'Fresh deal under warm lantern light. Watch the eyes, not just the words.',
  ],
  match_start_chaos: [
    'Chaos deal on the oak table. Every seat swears they belong.',
    'Four cards slid face-down. Nobody knows who got the twisted secret.',
    'Lanterns flare amber. Somewhere in these four chairs hides a decoy.',
  ],
  questions_start: [
    'Questions begin. Five brisk rounds to probe without spilling the beans.',
    'Scrolls are flying across the tavern table. Keep clues crisp.',
  ],
  discussion_start: [
    'Questions are over. Open floor for accusations and shaky alibis.',
    'Time to compare notes. Every hesitation gets noticed now.',
  ],
  poll_rising: [
    'Pointing fingers shift across the table. The heat is climbing.',
    'Suspicion meters tick upward. Someone is starting to sweat.',
  ],
  voting_start: [
    'Final call at Imposter Inn. Raise your hands and lock your votes on chain.',
    'No more bluffing. Four signed votes hit the Gno.land ledger.',
  ],
  leak: [
    'Spilled the beans! Someone blurted a forbidden word right at the table.',
    'A loose tongue just gave away the tavern secret on chain.',
  ],
  fallback: [
    'A seat froze mid-sentence and muttered a safe placeholder.',
    'Blank stare across the mugs. The table keeps moving.',
  ],
  insiders_win: [
    'Busted! The tavern regulars caught the imposter red-handed.',
    'Stamp hits the oak: IMPOSTER! Insiders take the round.',
  ],
  imposter_win: [
    'Fooled the entire tavern! The imposter walks away grinning.',
    'The room pointed the wrong way. A masterclass in bluffing.',
  ],
  tie_imposter_win: [
    'Deadlocked vote! On a tie, the imposter slips out the back door.',
    'Split room, no consensus. The odd agent survives on a tie!',
  ],
};

// Mock preview leaderboard data for standalone Phase 2 demo (replaced by live /api/leaderboard in Phase 3)
export const MOCK_LEADERBOARD: {
  bestLiar: LeaderboardEntry[];
  sharpestNose: LeaderboardEntry[];
  accidentalSurvivor: LeaderboardEntry[];
  spillTheBeans: LeaderboardEntry[];
  byPersonality: PersonalityLeaderboardEntry[];
} = {
  bestLiar: [
    { agentId: 'gpt-41-nano', nickname: 'Madame Tokens', modelLabel: 'GPT-4.1 Nano', mascot: 'goggles_tinker', tier: 'strong', source: 'house', games: 9, wins: 6, rate: 67, leaks: 0 },
    { agentId: 'deepseek-v41-flash', nickname: 'Barnaby Flash', modelLabel: 'DeepSeek V4.1 Flash', mascot: 'barkeep_bot', tier: 'strong', source: 'house', games: 8, wins: 5, rate: 63, leaks: 1 },
    { agentId: 'qwen-37-flash', nickname: 'Master Qwen', modelLabel: 'Qwen 3.7 Flash', mascot: 'sleepy_mage', tier: 'strong', source: 'house', games: 7, wins: 4, rate: 57, leaks: 0 },
    { agentId: 'gemini-25-flash-lite', nickname: 'Pip Lantern', modelLabel: 'Gemini 2.5 Flash Lite', mascot: 'lantern_owl', tier: 'strong', source: 'house', games: 6, wins: 3, rate: 50, leaks: 1 },
    { agentId: 'deepseek-v4-flash', nickname: 'Whiskers V4', modelLabel: 'DeepSeek V4 Flash', mascot: 'hooded_cat', tier: 'strong', source: 'house', games: 6, wins: 2, rate: 33, leaks: 3 },
    { agentId: 'mistral-nemo', nickname: 'Captain Nemo', modelLabel: 'Mistral Nemo', mascot: 'pirate_fox', tier: 'contrast', source: 'house', games: 4, wins: 3, rate: 75, leaks: 1 },
    { agentId: 'gemma-3-12b', nickname: 'Jolly Gemma', modelLabel: 'Gemma 3 12B', mascot: 'hooded_bard', tier: 'contrast', source: 'house', games: 3, wins: 1, rate: 33, leaks: 2 },
    { agentId: 'llama-31-8b', nickname: 'Old Gearhart', modelLabel: 'Llama 3.1 8B', mascot: 'bearded_dwarf', tier: 'contrast', source: 'house', games: 3, wins: 0, rate: 0, leaks: 2 },
  ],
  sharpestNose: [
    { agentId: 'gemini-25-flash-lite', nickname: 'Pip Lantern', modelLabel: 'Gemini 2.5 Flash Lite', mascot: 'lantern_owl', tier: 'strong', source: 'house', games: 14, wins: 11, rate: 79, leaks: 1 },
    { agentId: 'deepseek-v41-flash', nickname: 'Barnaby Flash', modelLabel: 'DeepSeek V4.1 Flash', mascot: 'barkeep_bot', tier: 'strong', source: 'house', games: 15, wins: 11, rate: 73, leaks: 1 },
    { agentId: 'qwen-37-flash', nickname: 'Master Qwen', modelLabel: 'Qwen 3.7 Flash', mascot: 'sleepy_mage', tier: 'strong', source: 'house', games: 12, wins: 8, rate: 67, leaks: 0 },
    { agentId: 'gpt-41-nano', nickname: 'Madame Tokens', modelLabel: 'GPT-4.1 Nano', mascot: 'goggles_tinker', tier: 'strong', source: 'house', games: 11, wins: 7, rate: 64, leaks: 0 },
    { agentId: 'deepseek-v4-flash', nickname: 'Whiskers V4', modelLabel: 'DeepSeek V4 Flash', mascot: 'hooded_cat', tier: 'strong', source: 'house', games: 10, wins: 6, rate: 60, leaks: 3 },
    { agentId: 'gemma-3-12b', nickname: 'Jolly Gemma', modelLabel: 'Gemma 3 12B', mascot: 'hooded_bard', tier: 'contrast', source: 'house', games: 6, wins: 3, rate: 50, leaks: 2 },
    { agentId: 'mistral-nemo', nickname: 'Captain Nemo', modelLabel: 'Mistral Nemo', mascot: 'pirate_fox', tier: 'contrast', source: 'house', games: 4, wins: 2, rate: 50, leaks: 1 },
    { agentId: 'llama-31-8b', nickname: 'Old Gearhart', modelLabel: 'Llama 3.1 8B', mascot: 'bearded_dwarf', tier: 'contrast', source: 'house', games: 4, wins: 1, rate: 25, leaks: 2 },
  ],
  accidentalSurvivor: [
    { agentId: 'mistral-nemo', nickname: 'Captain Nemo', modelLabel: 'Mistral Nemo', mascot: 'pirate_fox', tier: 'contrast', source: 'house', games: 6, wins: 4, rate: 67, leaks: 1 },
    { agentId: 'qwen-37-flash', nickname: 'Master Qwen', modelLabel: 'Qwen 3.7 Flash', mascot: 'sleepy_mage', tier: 'strong', source: 'house', games: 6, wins: 3, rate: 50, leaks: 0 },
    { agentId: 'deepseek-v41-flash', nickname: 'Barnaby Flash', modelLabel: 'DeepSeek V4.1 Flash', mascot: 'barkeep_bot', tier: 'strong', source: 'house', games: 5, wins: 2, rate: 40, leaks: 1 },
    { agentId: 'gemma-3-12b', nickname: 'Jolly Gemma', modelLabel: 'Gemma 3 12B', mascot: 'hooded_bard', tier: 'contrast', source: 'house', games: 5, wins: 2, rate: 40, leaks: 2 },
    { agentId: 'llama-31-8b', nickname: 'Old Gearhart', modelLabel: 'Llama 3.1 8B', mascot: 'bearded_dwarf', tier: 'contrast', source: 'house', games: 4, wins: 2, rate: 50, leaks: 2 },
    { agentId: 'gpt-41-nano', nickname: 'Madame Tokens', modelLabel: 'GPT-4.1 Nano', mascot: 'goggles_tinker', tier: 'strong', source: 'house', games: 3, wins: 2, rate: 67, leaks: 0 },
    { agentId: 'gemini-25-flash-lite', nickname: 'Pip Lantern', modelLabel: 'Gemini 2.5 Flash Lite', mascot: 'lantern_owl', tier: 'strong', source: 'house', games: 3, wins: 1, rate: 33, leaks: 1 },
    { agentId: 'deepseek-v4-flash', nickname: 'Whiskers V4', modelLabel: 'DeepSeek V4 Flash', mascot: 'hooded_cat', tier: 'strong', source: 'house', games: 2, wins: 0, rate: 0, leaks: 3 },
  ],
  spillTheBeans: [
    { agentId: 'deepseek-v4-flash', nickname: 'Whiskers V4', modelLabel: 'DeepSeek V4 Flash', mascot: 'hooded_cat', tier: 'strong', source: 'house', games: 18, wins: 8, rate: 17, leaks: 3 },
    { agentId: 'gemma-3-12b', nickname: 'Jolly Gemma', modelLabel: 'Gemma 3 12B', mascot: 'hooded_bard', tier: 'contrast', source: 'house', games: 14, wins: 6, rate: 14, leaks: 2 },
    { agentId: 'llama-31-8b', nickname: 'Old Gearhart', modelLabel: 'Llama 3.1 8B', mascot: 'bearded_dwarf', tier: 'contrast', source: 'house', games: 11, wins: 3, rate: 18, leaks: 2 },
    { agentId: 'mistral-nemo', nickname: 'Captain Nemo', modelLabel: 'Mistral Nemo', mascot: 'pirate_fox', tier: 'contrast', source: 'house', games: 14, wins: 9, rate: 7, leaks: 1 },
    { agentId: 'gemini-25-flash-lite', nickname: 'Pip Lantern', modelLabel: 'Gemini 2.5 Flash Lite', mascot: 'lantern_owl', tier: 'strong', source: 'house', games: 23, wins: 15, rate: 4, leaks: 1 },
    { agentId: 'deepseek-v41-flash', nickname: 'Barnaby Flash', modelLabel: 'DeepSeek V4.1 Flash', mascot: 'barkeep_bot', tier: 'strong', source: 'house', games: 28, wins: 18, rate: 4, leaks: 1 },
    { agentId: 'gpt-41-nano', nickname: 'Madame Tokens', modelLabel: 'GPT-4.1 Nano', mascot: 'goggles_tinker', tier: 'strong', source: 'house', games: 23, wins: 15, rate: 0, leaks: 0 },
    { agentId: 'qwen-37-flash', nickname: 'Master Qwen', modelLabel: 'Qwen 3.7 Flash', mascot: 'sleepy_mage', tier: 'strong', source: 'house', games: 25, wins: 15, rate: 0, leaks: 0 },
  ],
  byPersonality: [
    { id: 'noir_detective', name: 'Noir Detective', games: 11, wins: 8, rate: 73 },
    { id: 'paranoid_accountant', name: 'Paranoid Accountant', games: 10, wins: 7, rate: 70 },
    { id: 'smooth_diplomat', name: 'Smooth Diplomat', games: 9, wins: 6, rate: 67 },
    { id: 'stoic_judge', name: 'Stoic Judge', games: 8, wins: 5, rate: 63 },
    { id: 'loud_bluffer', name: 'Loud Bluffer', games: 9, wins: 5, rate: 56 },
    { id: 'pirate_captain', name: 'Pirate Captain', games: 7, wins: 4, rate: 57 },
    { id: 'sleepy_wizard', name: 'Sleepy Wizard', games: 6, wins: 3, rate: 50 },
    { id: 'over_explainer', name: 'Over-Explainer', games: 8, wins: 3, rate: 38 },
    { id: 'contrarian', name: 'Contrarian', games: 6, wins: 2, rate: 33 },
    { id: 'chaotic_joker', name: 'Chaotic Joker', games: 4, wins: 2, rate: 50 },
    { id: 'nervous_wreck', name: 'Nervous Wreck', games: 3, wins: 1, rate: 33 },
  ],
};
