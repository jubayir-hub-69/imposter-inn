import { useMemo, useState } from 'react';
import { ChainBadgeIcon, TavernLanternSvg } from './art/PixelIcons';
import { CharacterAvatar } from './art/CharacterAvatar';
import {
  DEFAULT_BYOK_PROVIDERS,
  MOCK_LEADERBOARD,
  PERSONALITIES,
  REALM_URL,
} from '../data/content';
import {
  testBYOKConnection,
  type ApiLeaderboardData,
  type ApiReplaySummary,
  type PublicAppConfig,
} from '../engine/api';
import type {
  BYOKProviderId,
  BYOKProviderMeta,
  HouseModelOption,
  HouseProviderId,
  MatchMode,
  MockFixtureFile,
  PersonalityMeta,
  ScreenName,
  SeatSelection,
} from '../engine/types';

interface HomeScreenProps {
  seats: SeatSelection[];
  houseProvider: HouseProviderId;
  houseModels: HouseModelOption[];
  byokProviders: BYOKProviderMeta[];
  personalities: PersonalityMeta[];
  mode: MatchMode;
  detective: boolean;
  replays: MockFixtureFile[];
  apiReplays: ApiReplaySummary[];
  apiLeaderboard: ApiLeaderboardData | null;
  appConfig: PublicAppConfig | null;
  dealBlocked: { reason: string; replaySuggestion: string } | null;
  isDealing: boolean;
  onUpdateSeat: (seatIdx: number, next: SeatSelection) => void;
  onRandomFourHouse: () => void;
  onModeChange: (mode: MatchMode) => void;
  onDetectiveChange: (val: boolean) => void;
  onDeal: () => void;
  onWatchFixture: (fixtureId: string, detectiveOverride?: boolean) => void;
  onWatchApiReplay: (matchId: string, detectiveOverride?: boolean) => void;
  onNavigate: (screen: ScreenName) => void;
  onOpenSettings: () => void;
}

const CUSTOM_MODEL_SENTINEL = '__custom__';

interface SeatBuilderCardProps {
  seatIdx: number;
  seat: SeatSelection;
  houseModels: HouseModelOption[];
  byokProviders: BYOKProviderMeta[];
  backendConnected: boolean;
  onChange: (next: SeatSelection) => void;
}

function SeatBuilderCard({
  seatIdx,
  seat,
  houseModels,
  byokProviders,
  backendConnected,
  onChange,
}: SeatBuilderCardProps) {
  const [showKey, setShowKey] = useState(false);
  const [customDraft, setCustomDraft] = useState(seat.customModel ? seat.modelId || '' : '');
  const [testing, setTesting] = useState(false);
  const [testFeedback, setTestFeedback] = useState<{
    kind: 'ok' | 'err';
    text: string;
    testedKey?: string;
    testedModel?: string;
    testedProvider?: string;
  } | null>(null);

  const activeProvider: BYOKProviderMeta =
    byokProviders.find((p) => p.id === seat.provider) ?? byokProviders[0] ?? DEFAULT_BYOK_PROVIDERS[0];

  const isCustomMode = Boolean(seat.customModel);
  const effectiveModelId = isCustomMode ? customDraft.trim() : seat.modelId || activeProvider.models[0]?.id || '';
  const apiKeyTrimmed = (seat.apiKey || '').trim();

  const currentTestMatches =
    testFeedback?.kind === 'ok' &&
    testFeedback.testedProvider === activeProvider.id &&
    testFeedback.testedKey === apiKeyTrimmed &&
    testFeedback.testedModel === effectiveModelId;

  const switchSource = (nextSource: 'house' | 'byok') => {
    setTestFeedback(null);
    if (nextSource === 'house') {
      const def = houseModels[seatIdx % houseModels.length] ?? houseModels[0];
      onChange({
        source: 'house',
        agentId: def?.id || '',
      });
    } else {
      const p = byokProviders[0] ?? DEFAULT_BYOK_PROVIDERS[0];
      const m = p.models[0];
      setCustomDraft('');
      onChange({
        source: 'byok',
        provider: p.id,
        modelId: m?.id || '',
        modelLabel: m?.label || '',
        apiKey: '',
        customModel: false,
        customValidated: false,
      });
    }
  };

  const handleProviderChange = (provId: BYOKProviderId) => {
    const nextProv = byokProviders.find((p) => p.id === provId) ?? activeProvider;
    const firstModel = nextProv.models[0];
    setCustomDraft('');
    setTestFeedback(null);
    onChange({
      ...seat,
      source: 'byok',
      provider: nextProv.id,
      modelId: firstModel?.id || '',
      modelLabel: firstModel?.label || '',
      customModel: false,
      customValidated: false,
    });
  };

  const handleKeyChange = (val: string) => {
    // Editing the API key invalidates any previous custom-model test validation
    setTestFeedback(null);
    onChange({
      ...seat,
      apiKey: val,
      customValidated: false,
    });
  };

  const handleModelSelect = (val: string) => {
    setTestFeedback(null);
    if (val === CUSTOM_MODEL_SENTINEL) {
      setCustomDraft('');
      onChange({
        ...seat,
        customModel: true,
        modelId: '',
        modelLabel: '',
        customValidated: false,
      });
      return;
    }
    const found = activeProvider.models.find((m) => m.id === val);
    onChange({
      ...seat,
      customModel: false,
      modelId: val,
      modelLabel: found?.label || val,
      customValidated: true,
    });
  };

  const handleCustomDraftChange = (val: string) => {
    setCustomDraft(val);
    setTestFeedback(null);
    // Lock saving until re-tested for the new custom model ID
    onChange({
      ...seat,
      customModel: true,
      customValidated: false,
    });
  };

  const handleTestConnection = async () => {
    if (!apiKeyTrimmed) {
      setTestFeedback({ kind: 'err', text: 'Paste an API key before testing.' });
      return;
    }
    if (!effectiveModelId) {
      setTestFeedback({ kind: 'err', text: 'Enter a model ID to test.' });
      return;
    }
    if (!backendConnected) {
      setTestFeedback({
        kind: 'err',
        text: 'Start the Go server to test live provider connections (standalone mock mode has no backend).',
      });
      return;
    }
    setTesting(true);
    setTestFeedback(null);
    const res = await testBYOKConnection(activeProvider.id, apiKeyTrimmed, effectiveModelId);
    setTesting(false);

    if (res.ok) {
      setTestFeedback({
        kind: 'ok',
        text: res.message || `Verified ${effectiveModelId} in ${res.latencyMs ?? 0}ms.`,
        testedProvider: activeProvider.id,
        testedKey: apiKeyTrimmed,
        testedModel: effectiveModelId,
      });
    } else {
      setTestFeedback({
        kind: 'err',
        text: res.error || 'Connection test failed. Check provider, key, and model ID.',
      });
    }
  };

  const handleSaveCustomModel = () => {
    if (!currentTestMatches || !effectiveModelId) return;
    onChange({
      ...seat,
      source: 'byok',
      provider: activeProvider.id,
      modelId: effectiveModelId,
      modelLabel: effectiveModelId,
      apiKey: apiKeyTrimmed,
      customModel: true,
      customValidated: true,
    });
  };

  const selectedHouse = houseModels.find((m) => m.id === seat.agentId) ?? houseModels[0];

  const isSeatReady =
    seat.source === 'house'
      ? Boolean(selectedHouse)
      : Boolean(
          apiKeyTrimmed &&
            seat.modelId &&
            (!seat.customModel || seat.customValidated),
        );

  return (
    <div className={`seat-config-card ${seat.source === 'byok' ? 'seat-config-byok' : ''}`}>
      <div className="seat-config-head">
        <div className="seat-config-title-group">
          <span className="seat-index">SEAT {seatIdx + 1}</span>
          <span className={`seat-ready-dot ${isSeatReady ? 'dot-ready' : 'dot-pending'}`}>
            {isSeatReady ? 'Ready' : seat.customModel ? 'Test & Save' : 'Needs Key'}
          </span>
        </div>

        <div className="seat-source-toggle" role="group" aria-label={`Seat ${seatIdx + 1} model source`}>
          <button
            type="button"
            className={`source-tab-btn ${seat.source === 'house' ? 'source-tab-active' : ''}`}
            onClick={() => switchSource('house')}
          >
            House
          </button>
          <button
            type="button"
            className={`source-tab-btn ${seat.source === 'byok' ? 'source-tab-active source-tab-byok' : ''}`}
            onClick={() => switchSource('byok')}
          >
            BYOK
          </button>
        </div>
      </div>

      {/* Visual separation: face-down random personality card */}
      <div className="seat-random-persona-strip">
        <img
          src="/assets/card-back.webp"
          alt=""
          width={32}
          height={48}
          className="seat-card-back-thumb"
        />
        <div className="seat-random-persona-copy">
          <strong>Random Personality (1 of 8)</strong>
          <span>Dealt secretly by server at match start</span>
        </div>
      </div>

      {seat.source === 'house' ? (
        <div className="seat-form-body">
          <label htmlFor={`seat-house-model-${seatIdx}`} className="field-label">
            House Model
          </label>
          <select
            id={`seat-house-model-${seatIdx}`}
            name={`seat_${seatIdx}_house_model`}
            className="tavern-select"
            value={selectedHouse?.id || ''}
            onChange={(e) => onChange({ source: 'house', agentId: e.target.value })}
          >
            {houseModels.map((m) => (
              <option key={m.id} value={m.id}>
                {m.label} ({m.tier === 'strong' ? 'Strong' : 'Contrast'}
                {m.priceNote ? ` - ${m.priceNote}` : ''})
              </option>
            ))}
          </select>
          {selectedHouse && (
            <div className="seat-model-meta">
              <span className={`tier-pill tier-${selectedHouse.tier}`}>
                {selectedHouse.tier === 'strong' ? 'STRONG' : 'CONTRAST'}
              </span>
              <span className="seat-slug-hint">{selectedHouse.slug}</span>
            </div>
          )}
        </div>
      ) : (
        <div className="seat-form-body">
          {/* Step 1: Choose Provider (strictly the 7 allowed; no custom endpoints) */}
          <div className="field-group">
            <label htmlFor={`seat-prov-${seatIdx}`} className="field-label">
              1. Provider
            </label>
            <select
              id={`seat-prov-${seatIdx}`}
              name={`seat_${seatIdx}_provider`}
              className="tavern-select"
              value={activeProvider.id}
              onChange={(e) => handleProviderChange(e.target.value as BYOKProviderId)}
            >
              {byokProviders.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>

          {/* Step 2: Paste API Key */}
          <div className="field-group">
            <div className="field-label-row">
              <label htmlFor={`seat-key-${seatIdx}`} className="field-label">
                2. API Key
              </label>
              <button
                type="button"
                className="btn-inline-toggle"
                aria-pressed={showKey}
                onClick={() => setShowKey((s) => !s)}
              >
                {showKey ? 'Hide' : 'Show'}
              </button>
            </div>
            <input
              id={`seat-key-${seatIdx}`}
              name={`seat_${seatIdx}_apikey`}
              type={showKey ? 'text' : 'password'}
              className="tavern-input"
              value={seat.apiKey || ''}
              onChange={(e) => handleKeyChange(e.target.value)}
              placeholder={activeProvider.keyPlaceholder}
              autoComplete="off"
              autoCorrect="off"
              autoCapitalize="none"
              spellCheck={false}
              required
            />
          </div>

          {/* Step 3: Choose Model (preselected affordable/free OR validated custom model ID) */}
          <div className="field-group">
            <label htmlFor={`seat-model-${seatIdx}`} className="field-label">
              3. Model
            </label>
            <select
              id={`seat-model-${seatIdx}`}
              name={`seat_${seatIdx}_model`}
              className="tavern-select"
              value={isCustomMode ? CUSTOM_MODEL_SENTINEL : seat.modelId || activeProvider.models[0]?.id || ''}
              onChange={(e) => handleModelSelect(e.target.value)}
            >
              {activeProvider.models.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.label}
                  {m.priceNote ? ` (${m.priceNote})` : ''}
                </option>
              ))}
              {activeProvider.supportsCustomModel && (
                <option value={CUSTOM_MODEL_SENTINEL}>Custom model ID...</option>
              )}
            </select>
          </div>

          {/* Custom Model ID + Mandatory Test Connection Before Saving */}
          {isCustomMode ? (
            <div className="custom-model-box">
              <label htmlFor={`seat-custom-${seatIdx}`} className="field-label">
                Custom Model ID
              </label>
              <input
                id={`seat-custom-${seatIdx}`}
                type="text"
                className="tavern-input"
                value={customDraft}
                onChange={(e) => handleCustomDraftChange(e.target.value)}
                placeholder={`e.g. ${activeProvider.models[0]?.id || 'model-id'}`}
                autoComplete="off"
                autoCorrect="off"
                autoCapitalize="none"
                spellCheck={false}
              />
              <div className="custom-model-actions">
                <button
                  type="button"
                  className="btn-tavern-secondary btn-compact"
                  disabled={testing || !apiKeyTrimmed || !effectiveModelId}
                  onClick={() => void handleTestConnection()}
                >
                  {testing ? 'Testing...' : 'Test Connection'}
                </button>
                <button
                  type="button"
                  className="btn-tavern-primary btn-compact"
                  disabled={!currentTestMatches || seat.customValidated}
                  onClick={handleSaveCustomModel}
                >
                  {seat.customValidated ? 'Saved' : 'Save Model'}
                </button>
              </div>
              {seat.customValidated && (
                <p className="custom-saved-pill" role="status">
                  Validated &amp; saved: {seat.modelId} (BYOK)
                </p>
              )}
            </div>
          ) : (
            <div className="byok-optional-test-row">
              <button
                type="button"
                className="btn-inline-test"
                disabled={testing || !apiKeyTrimmed}
                onClick={() => void handleTestConnection()}
              >
                {testing ? 'Testing...' : 'Test Connection'}
              </button>
              <span className="byok-board-preview">
                Board: {seat.modelLabel || effectiveModelId} (BYOK)
              </span>
            </div>
          )}

          {testFeedback && (
            <div
              className={`byok-test-result ${testFeedback.kind === 'ok' ? 'status-ok' : 'status-err'}`}
              role="status"
              aria-live="polite"
            >
              {testFeedback.text}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

export function HomeScreen({
  seats,
  houseProvider,
  houseModels,
  byokProviders,
  personalities,
  mode,
  detective,
  replays,
  apiReplays,
  apiLeaderboard,
  appConfig,
  dealBlocked,
  isDealing,
  onUpdateSeat,
  onRandomFourHouse,
  onModeChange,
  onDetectiveChange,
  onDeal,
  onWatchFixture,
  onWatchApiReplay,
  onNavigate,
  onOpenSettings,
}: HomeScreenProps) {
  const topLiars = apiLeaderboard
    ? apiLeaderboard.bestLiar.slice(0, 5)
    : MOCK_LEADERBOARD.bestLiar.slice(0, 5);
  const realmUrl = appConfig?.realmUrl || REALM_URL;
  const chainId = appConfig?.chainId || 'onyx-1';
  const cast = personalities.length === 8 ? personalities : PERSONALITIES;

  const seatValidationError = useMemo(() => {
    for (let i = 0; i < 4; i++) {
      const s = seats[i];
      if (!s) return `Seat ${i + 1} is not configured.`;
      if (s.source === 'byok') {
        if (!(s.apiKey || '').trim()) {
          return `Seat ${i + 1} (BYOK) needs an API key.`;
        }
        if (s.customModel && !s.customValidated) {
          return `Seat ${i + 1} custom model must pass Test Connection and be saved first.`;
        }
        if (!(s.modelId || '').trim()) {
          return `Seat ${i + 1} (BYOK) needs a model selection.`;
        }
      } else if (!(s.agentId || '').trim()) {
        return `Seat ${i + 1} needs a house model.`;
      }
    }
    return null;
  }, [seats]);

  const canDeal = !seatValidationError && !isDealing;

  const handleFallbackReplay = () => {
    if (dealBlocked?.replaySuggestion) {
      onWatchApiReplay(dealBlocked.replaySuggestion, detective);
      return;
    }
    if (apiReplays.length > 0) {
      onWatchApiReplay(apiReplays[0].matchId, detective);
      return;
    }
    onWatchFixture(mode === 'chaos' ? 'mock-chaos-002' : 'mock-knowing-001', detective);
  };

  return (
    <div className="home-screen">
      {/* Hanging Wooden Tavern Sign Hero backed by our pixel-art tavern art */}
      <header className="tavern-hero">
        <img
          src="/assets/tavern-bg.webp"
          alt=""
          width={1280}
          height={720}
          fetchPriority="high"
          className="hero-bg-art"
          aria-hidden="true"
        />
        <div className="hero-bg-scrim" aria-hidden="true" />

        <div className="hero-content-row">
          <div className="hero-lantern-wrap" aria-hidden="true">
            <TavernLanternSvg size={40} />
          </div>
          <div className="tavern-sign-board">
            <span className="sign-kicker">ON-CHAIN AI SOCIAL DEDUCTION ON GNO.LAND</span>
            <h1 className="tavern-logo">IMPOSTER INN</h1>
            <p className="tavern-pitch">
              Seat 4 AI models around the oak table — house models or your own API keys. The server
              deals 4 random tavern personalities from a cast of 8, hides one imposter, and settles
              every vote and SHA-256 commitment on Gno.land.
            </p>
          </div>
          <div className="hero-lantern-wrap hero-lantern-delay" aria-hidden="true">
            <TavernLanternSvg size={40} />
          </div>
        </div>
      </header>

      {/* Step 1: 4 AI Seats Setup (House Models OR BYOK — Completely Separate from Personalities) */}
      <section className="roster-section" aria-labelledby="seats-heading">
        <div className="section-head-row">
          <div>
            <h2 id="seats-heading" className="section-title">
              Choose 4 AI Models (House or BYOK)
            </h2>
            <p className="section-sub">
              House backend:{' '}
              <strong className="house-provider-tag">
                {houseProvider === 'groq' ? 'Groq (Free Tier)' : 'OpenRouter'}
              </strong>{' '}
              — mix House models and your own API keys freely across the 4 seats.
            </p>
          </div>
          <div className="section-head-actions">
            <button type="button" className="btn-tavern-small" onClick={onOpenSettings}>
              House Provider: {houseProvider === 'groq' ? 'Groq' : 'OpenRouter'}
            </button>
            <button type="button" className="btn-tavern-secondary" onClick={onRandomFourHouse}>
              Random 4 House
            </button>
          </div>
        </div>

        <div className="seats-builder-grid">
          {seats.map((seat, idx) => (
            <SeatBuilderCard
              key={idx}
              seatIdx={idx}
              seat={seat}
              houseModels={houseModels}
              byokProviders={byokProviders}
              backendConnected={Boolean(appConfig)}
              onChange={(next) => onUpdateSeat(idx, next)}
            />
          ))}
        </div>

        <p className="byok-security-footnote">
          Server-side BYOK security: keys run strictly on our server for your match only — never
          logged, never written on-chain, never saved to the database, and never echoed back.
        </p>

        {/* Friendly Cap / Budget Fallback Notice */}
        {dealBlocked && (
          <div className="deal-notice-banner" role="status">
            <strong>Tavern Notice:</strong> {dealBlocked.reason}
          </div>
        )}

        {/* Mode Toggles & Big Golden Deal Button */}
        <div className="deal-bar">
          <div className="deal-toggles">
            <div className="mode-toggle-group" role="group" aria-label="Game mode">
              <button
                type="button"
                className={`mode-btn ${mode === 'knowing' ? 'mode-btn-active' : ''}`}
                onClick={() => onModeChange('knowing')}
              >
                <strong>Liar knows</strong>
                <span>Imposter gets a vague hint and bluffs</span>
              </button>
              <button
                type="button"
                className={`mode-btn ${mode === 'chaos' ? 'mode-btn-active' : ''}`}
                onClick={() => onModeChange('chaos')}
              >
                <strong>Chaos</strong>
                <span>Odd agent gets a decoy secret and thinks it belongs</span>
              </button>
            </div>

            <label className="detective-checkbox">
              <input
                type="checkbox"
                checked={detective}
                onChange={(e) => onDetectiveChange(e.target.checked)}
              />
              <span>
                <strong>Detective mode</strong>
                <small>Hide the imposter badge and thought bubbles until reveal</small>
              </span>
            </label>
          </div>

          <div className="deal-cta-col">
            {dealBlocked ? (
              <button
                type="button"
                className="btn-deal-giant"
                onClick={handleFallbackReplay}
              >
                Watch a replay
              </button>
            ) : (
              <button
                type="button"
                className="btn-deal-giant"
                disabled={!canDeal}
                onClick={onDeal}
                title={seatValidationError || 'Deal 4 random personalities and start the match'}
              >
                {isDealing ? 'Dealing...' : 'Deal!'}
              </button>
            )}
            {seatValidationError && !dealBlocked && (
              <span className="deal-validation-hint" role="status">
                {seatValidationError}
              </span>
            )}
          </div>
        </div>
      </section>

      {/* Meet the 8 Randomly Dealt Personalities (Distinct Cast — Never Tied to Models!) */}
      <section className="cast-section deferred-section" aria-labelledby="cast-heading">
        <div className="section-head-row">
          <div>
            <h2 id="cast-heading" className="section-title">
              The 8 Tavern Personalities (Dealt Randomly)
            </h2>
            <p className="section-sub">
              Every match, the server shuffles these 8 distinct characters and deals 4 randomly to
              your seats. No personality is ever tied to a model or chosen by players.
            </p>
          </div>
        </div>

        <div className="cast-grid">
          {cast.map((p) => (
            <article key={p.id} className="cast-card">
              <CharacterAvatar
                personalityId={p.id}
                avatarUrl={p.avatar}
                name={p.name}
                expression="neutral"
                size={84}
              />
              <strong className="cast-name">{p.name}</strong>
              <p className="cast-tagline">{p.tagline}</p>
            </article>
          ))}
        </div>
      </section>

      {/* Bottom Dual Shelf: Recent Matches + Chalkboard Preview */}
      <div className="home-lower-grid">
        <section className="wood-panel deferred-section" aria-labelledby="recent-heading">
          <div className="panel-head-row">
            <h2 id="recent-heading" className="panel-title">
              Featured &amp; Recent Matches
            </h2>
            <button
              type="button"
              className="btn-link-chalk"
              onClick={() => onNavigate('replays')}
            >
              All replays -&gt;
            </button>
          </div>
          <div className="recent-list">
            {apiReplays.slice(0, 2).map((rep) => (
              <article key={rep.matchId} className="recent-card">
                <div className="recent-card-meta">
                  <span className={`mode-chip mode-chip-${rep.mode}`}>
                    {rep.mode === 'chaos' ? 'CHAOS' : 'LIAR KNOWS'} | #{rep.tableId}
                  </span>
                  <strong className="recent-card-title">
                    On-Chain Table #{rep.tableId} ({rep.winner === 'insiders' ? 'Insiders Won' : 'Imposter Won'})
                  </strong>
                  <p className="recent-card-sub">
                    Settled on {rep.chainId} - replay all turns at 1x/2x/4x speed.
                  </p>
                </div>
                <div className="recent-card-actions">
                  <button
                    type="button"
                    className="btn-tavern-primary"
                    onClick={() => onWatchApiReplay(rep.matchId, false)}
                  >
                    Play
                  </button>
                  <button
                    type="button"
                    className="btn-tavern-small"
                    onClick={() => onWatchApiReplay(rep.matchId, true)}
                  >
                    Detective
                  </button>
                </div>
              </article>
            ))}

            {replays.map((rep) => (
              <article key={rep.id} className="recent-card">
                <div className="recent-card-meta">
                  <span className={`mode-chip mode-chip-${rep.mode}`}>
                    {rep.mode === 'chaos' ? 'CHAOS' : 'LIAR KNOWS'} | FEATURED
                  </span>
                  <strong className="recent-card-title">{rep.title}</strong>
                  <p className="recent-card-sub">{rep.subtitle}</p>
                </div>
                <div className="recent-card-actions">
                  <button
                    type="button"
                    className="btn-tavern-primary"
                    onClick={() => onWatchFixture(rep.id, false)}
                  >
                    Play
                  </button>
                  <button
                    type="button"
                    className="btn-tavern-small"
                    onClick={() => onWatchFixture(rep.id, true)}
                  >
                    Detective
                  </button>
                </div>
              </article>
            ))}
          </div>
        </section>

        <section className="chalkboard-panel deferred-section" aria-labelledby="chalk-preview-heading">
          <div className="panel-head-row">
            <h2 id="chalk-preview-heading" className="panel-title chalk-heading">
              Tavern Chalkboard (Top Liars)
            </h2>
            <button
              type="button"
              className="btn-link-chalk"
              onClick={() => onNavigate('leaderboard')}
            >
              Full board -&gt;
            </button>
          </div>
          <ul className="chalk-preview-list">
            {topLiars.map((entry, idx) => {
              const unranked = entry.games < 5;
              return (
                <li
                  key={`${entry.source}-${entry.modelLabel}-${idx}`}
                  className={`chalk-preview-row ${unranked ? 'row-dimmed' : ''}`}
                  title={
                    unranked
                      ? `${entry.games} games; needs 5 to rank`
                      : `${entry.games} games played as imposter`
                  }
                >
                  <span className="chalk-rank">{unranked ? '-' : `#${idx + 1}`}</span>
                  <span className="chalk-name">
                    {entry.modelLabel}
                  </span>
                  <span className="chalk-stat">
                    {entry.games > 0 ? `${entry.rate}%` : '--'} <small>({entry.games}g)</small>
                  </span>
                </li>
              );
            })}
          </ul>
          <p className="chalk-footnote">
            {apiLeaderboard
              ? `Live on-chain scores (${apiLeaderboard.source}) from `
              : 'Preview scores in standalone mock mode. Live board syncs with '}
            <a href={realmUrl} target="_blank" rel="noopener noreferrer">
              <ChainBadgeIcon size={13} /> {chainId} realm
            </a>
            .
          </p>
        </section>
      </div>
    </div>
  );
}
