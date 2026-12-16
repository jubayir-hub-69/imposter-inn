import { useMemo, useState } from 'react';
import { ChainBadgeIcon, TavernLanternSvg } from './art/PixelIcons';
import { CharacterAvatar } from './art/CharacterAvatar';
import {
  DEFAULT_BYOK_PROVIDERS,
  ONYX_CHAIN_ID,
  PERSONALITIES,
  REALM_URL,
} from '../data/content';
import {
  isFinishedReplayStatus,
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
  PersonalityMeta,
  SavedBYOKConfig,
  ScreenName,
  SeatAvailability,
  SeatSelection,
  WalletAuthState,
} from '../engine/types';
import { shortGnoAddress } from '../engine/adena';

interface HomeScreenProps {
  seats: SeatSelection[];
  houseProvider: HouseProviderId;
  houseModels: HouseModelOption[];
  byokProviders: BYOKProviderMeta[];
  personalities: PersonalityMeta[];
  walletAuth: WalletAuthState;
  walletBusy: boolean;
  savedBYOKConfigs: SavedBYOKConfig[];
  mode: MatchMode;
  detective: boolean;
  apiReplays: ApiReplaySummary[];
  apiLeaderboard: ApiLeaderboardData | null;
  appConfig: PublicAppConfig | null;
  loadingInitial: boolean;
  dealBlocked: { reason: string; replaySuggestion: string } | null;
  replayError: string | null;
  loadingReplayKey?: string | null;
  isDealing: boolean;
  seatAvailability: (SeatAvailability | null)[];
  checkingSeats: boolean;
  onUpdateSeat: (seatIdx: number, next: SeatSelection) => void;
  onCheckSeats: () => void;
  onConnectWallet: () => void;
  onSaveBYOKConfig: (
    seatIdx: number,
    payload: {
      id?: string;
      label?: string;
      provider: BYOKProviderId;
      modelId: string;
      modelLabel?: string;
      apiKey?: string;
      customModel: boolean;
      customValidated: boolean;
    },
  ) => Promise<{ ok: boolean; error?: string }>;
  onDeleteBYOKConfig: (configId: string) => Promise<{ ok: boolean; error?: string }>;
  onRandomFourHouse: () => void;
  onSwitchAllToBYOK: () => void;
  onModeChange: (mode: MatchMode) => void;
  onDetectiveChange: (val: boolean) => void;
  onDeal: () => void;
  onWatchApiReplay: (matchId: string, detectiveOverride?: boolean) => void;
  onNavigate: (screen: ScreenName) => void;
  onOpenSettings: () => void;
  onRefreshStatus: () => void;
}

const CUSTOM_MODEL_SENTINEL = '__custom__';
const NEW_SAVED_PROFILE_SENTINEL = '__new__';

interface SeatBuilderCardProps {
  seatIdx: number;
  seat: SeatSelection;
  houseModels: HouseModelOption[];
  byokProviders: BYOKProviderMeta[];
  walletAuth: WalletAuthState;
  walletBusy: boolean;
  savedBYOKConfigs: SavedBYOKConfig[];
  backendConnected: boolean;
  houseKeyReady: boolean;
  availability: SeatAvailability | null;
  checkingAvailability: boolean;
  onChange: (next: SeatSelection) => void;
  onConnectWallet: () => void;
  onSaveBYOKConfig: HomeScreenProps['onSaveBYOKConfig'];
  onDeleteBYOKConfig: HomeScreenProps['onDeleteBYOKConfig'];
}

function availabilityBadgeLabel(st: SeatAvailability): string {
  switch (st.status) {
    case 'available':
      return 'Available';
    case 'checking':
      return 'Checking...';
    case 'out_of_credit':
      return 'Out of Credit';
    case 'rate_limited':
      return 'Rate Limited';
    case 'auth_error':
      return 'Auth Error';
    default:
      return 'Unavailable';
  }
}

function SeatBuilderCard({
  seatIdx,
  seat,
  houseModels,
  byokProviders,
  walletAuth,
  walletBusy,
  savedBYOKConfigs,
  backendConnected,
  houseKeyReady,
  availability,
  checkingAvailability,
  onChange,
  onConnectWallet,
  onSaveBYOKConfig,
  onDeleteBYOKConfig,
}: SeatBuilderCardProps) {
  const [showKey, setShowKey] = useState(false);
  const [customDraft, setCustomDraft] = useState(seat.customModel ? seat.modelId || '' : '');
  const [editingSavedId, setEditingSavedId] = useState<string | null>(null);
  const [creatingNewSaved, setCreatingNewSaved] = useState(false);
  const [savingProfile, setSavingProfile] = useState(false);
  const [deletingProfile, setDeletingProfile] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testFeedback, setTestFeedback] = useState<{
    kind: 'ok' | 'err';
    text: string;
    testedKey?: string;
    testedConfigId?: string;
    testedModel?: string;
    testedProvider?: string;
  } | null>(null);

  const activeSavedConfig = seat.byokConfigId
    ? savedBYOKConfigs.find((c) => c.id === seat.byokConfigId) ?? null
    : null;
  const editingConfig = editingSavedId
    ? savedBYOKConfigs.find((c) => c.id === editingSavedId) ?? null
    : null;

  const showSavedSummary =
    seat.source === 'byok' &&
    walletAuth.authenticated &&
    Boolean(activeSavedConfig) &&
    !editingSavedId &&
    !creatingNewSaved;

  const activeProvider: BYOKProviderMeta =
    byokProviders.find((p) => p.id === seat.provider) ?? byokProviders[0] ?? DEFAULT_BYOK_PROVIDERS[0];

  const isCustomMode = Boolean(seat.customModel);
  const effectiveModelId = isCustomMode ? customDraft.trim() : seat.modelId || activeProvider.models[0]?.id || '';
  const apiKeyTrimmed = (seat.apiKey || '').trim();
  const canReuseExistingKey = Boolean(editingConfig && editingConfig.provider === activeProvider.id);
  const hasKeyOrSavedRef = Boolean(apiKeyTrimmed || canReuseExistingKey);

  const currentTestMatches =
    testFeedback?.kind === 'ok' &&
    testFeedback.testedProvider === activeProvider.id &&
    testFeedback.testedModel === effectiveModelId &&
    (apiKeyTrimmed
      ? testFeedback.testedKey === apiKeyTrimmed
      : Boolean(canReuseExistingKey && testFeedback.testedConfigId === editingConfig?.id));

  const applySavedConfigToSeat = (cfg: SavedBYOKConfig) => {
    setEditingSavedId(null);
    setCreatingNewSaved(false);
    setTestFeedback(null);
    setCustomDraft(cfg.customModel ? cfg.modelId : '');
    onChange({
      source: 'byok',
      byokConfigId: cfg.id,
      keyHint: cfg.keyHint,
      provider: cfg.provider,
      modelId: cfg.modelId,
      modelLabel: cfg.modelLabel,
      apiKey: '',
      customModel: cfg.customModel,
      customValidated: cfg.customValidated,
    });
  };

  const startNewSavedDraft = () => {
    const p = byokProviders[0] ?? DEFAULT_BYOK_PROVIDERS[0];
    const m = p.models[0];
    setEditingSavedId(null);
    setCreatingNewSaved(true);
    setCustomDraft('');
    setTestFeedback(null);
    onChange({
      source: 'byok',
      byokConfigId: undefined,
      keyHint: undefined,
      provider: p.id,
      modelId: m?.id || '',
      modelLabel: m?.label || '',
      apiKey: '',
      customModel: false,
      customValidated: false,
    });
  };

  const startEditSavedConfig = (cfg: SavedBYOKConfig) => {
    setEditingSavedId(cfg.id);
    setCreatingNewSaved(false);
    setCustomDraft(cfg.customModel ? cfg.modelId : '');
    setTestFeedback(null);
    onChange({
      source: 'byok',
      byokConfigId: cfg.id,
      keyHint: cfg.keyHint,
      provider: cfg.provider,
      modelId: cfg.modelId,
      modelLabel: cfg.modelLabel,
      apiKey: '',
      customModel: cfg.customModel,
      customValidated: cfg.customValidated,
    });
  };

  const switchSource = (nextSource: 'house' | 'byok') => {
    setTestFeedback(null);
    setEditingSavedId(null);
    setCreatingNewSaved(false);
    if (nextSource === 'house') {
      const def = houseModels[seatIdx % houseModels.length] ?? houseModels[0];
      onChange({
        source: 'house',
        agentId: def?.id || '',
      });
    } else if (walletAuth.authenticated && savedBYOKConfigs.length > 0) {
      applySavedConfigToSeat(savedBYOKConfigs[0]);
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

  const handleSavedProfileSelect = (val: string) => {
    if (val === NEW_SAVED_PROFILE_SENTINEL) {
      startNewSavedDraft();
      return;
    }
    const found = savedBYOKConfigs.find((c) => c.id === val);
    if (found) {
      applySavedConfigToSeat(found);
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

  const handleTestConnection = async (savedOverride?: SavedBYOKConfig) => {
    const provToTest = savedOverride ? savedOverride.provider : activeProvider.id;
    const modelToTest = savedOverride ? savedOverride.modelId : effectiveModelId;
    const keyToTest = savedOverride ? '' : apiKeyTrimmed;
    const cfgIdToTest = savedOverride
      ? savedOverride.id
      : !keyToTest && canReuseExistingKey
        ? editingConfig?.id
        : undefined;

    if (!keyToTest && !cfgIdToTest) {
      setTestFeedback({ kind: 'err', text: 'Paste an API key before testing.' });
      return;
    }
    if (!modelToTest) {
      setTestFeedback({ kind: 'err', text: 'Enter a model ID to test.' });
      return;
    }
    if (!backendConnected) {
      setTestFeedback({
        kind: 'err',
        text: 'Live server API is unreachable. Start the Go server to test provider connections.',
      });
      return;
    }
    setTesting(true);
    setTestFeedback(null);
    const res = await testBYOKConnection(provToTest, keyToTest, modelToTest, cfgIdToTest);
    setTesting(false);

    if (res.ok) {
      setTestFeedback({
        kind: 'ok',
        text: res.message || `Verified ${modelToTest} in ${res.latencyMs ?? 0}ms.`,
        testedProvider: provToTest,
        testedKey: keyToTest,
        testedConfigId: cfgIdToTest,
        testedModel: modelToTest,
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

  const canSaveToWallet =
    walletAuth.authenticated &&
    backendConnected &&
    Boolean(effectiveModelId) &&
    hasKeyOrSavedRef &&
    (!isCustomMode || currentTestMatches || Boolean(seat.customValidated && editingConfig?.modelId === effectiveModelId));

  const handleSaveToWallet = async () => {
    if (!canSaveToWallet) return;
    setSavingProfile(true);
    setTestFeedback(null);
    const presetFound = activeProvider.models.find((m) => m.id === effectiveModelId);
    const res = await onSaveBYOKConfig(seatIdx, {
      id: editingConfig?.id,
      provider: activeProvider.id,
      modelId: effectiveModelId,
      modelLabel: presetFound?.label || effectiveModelId,
      apiKey: apiKeyTrimmed || undefined,
      customModel: isCustomMode,
      customValidated: !isCustomMode || currentTestMatches || Boolean(seat.customValidated),
    });
    setSavingProfile(false);
    if (res.ok) {
      setEditingSavedId(null);
      setCreatingNewSaved(false);
      setTestFeedback({
        kind: 'ok',
        text: `Saved ${presetFound?.label || effectiveModelId} encrypted to your Adena wallet profile.`,
      });
    } else {
      setTestFeedback({
        kind: 'err',
        text: res.error || 'Failed to save BYOK configuration.',
      });
    }
  };

  const handleDeleteSaved = async (cfg: SavedBYOKConfig) => {
    setDeletingProfile(true);
    setTestFeedback(null);
    const res = await onDeleteBYOKConfig(cfg.id);
    setDeletingProfile(false);
    if (!res.ok) {
      setTestFeedback({
        kind: 'err',
        text: res.error || 'Failed to delete saved BYOK configuration.',
      });
    } else {
      setEditingSavedId(null);
      setCreatingNewSaved(false);
    }
  };

  const selectedHouse = houseModels.find((m) => m.id === seat.agentId) ?? houseModels[0];

  const isSeatReady =
    seat.source === 'house'
      ? Boolean(selectedHouse) && (!backendConnected || houseKeyReady)
      : showSavedSummary
        ? true
        : Boolean(
            apiKeyTrimmed &&
              seat.modelId &&
              (!seat.customModel || seat.customValidated),
          );

  const seatStatusLabel =
    seat.source === 'house'
      ? backendConnected && !houseKeyReady
        ? 'House Key Not Set'
        : 'Ready'
      : showSavedSummary
        ? 'Saved & Ready'
        : isSeatReady
          ? 'Ready'
          : seat.customModel
            ? 'Test & Save'
            : 'Needs Key';

  const hasLiveIssue = Boolean(availability && !availability.available);
  const statusPillClass = checkingAvailability
    ? 'dot-checking'
    : hasLiveIssue
      ? availability?.status === 'rate_limited'
        ? 'dot-pending'
        : 'dot-error'
      : isSeatReady
        ? 'dot-ready'
        : 'dot-pending';

  const displayStatusLabel = checkingAvailability
    ? 'Checking...'
    : availability
      ? availability.available && isSeatReady
        ? seat.source === 'byok' && showSavedSummary
          ? 'Saved & Available'
          : 'Available'
        : !availability.available
          ? availabilityBadgeLabel(availability)
          : seatStatusLabel
      : seatStatusLabel;

  return (
    <div
      className={`seat-config-card ${seat.source === 'byok' ? 'seat-config-byok' : ''} ${hasLiveIssue ? 'seat-config-issue' : ''}`}
    >
      <div className="seat-config-head">
        <div className="seat-config-title-group">
          <span className="seat-index">SEAT {seatIdx + 1}</span>
          <span
            className={`seat-ready-dot ${statusPillClass}`}
            title={
              availability?.reason ||
              (availability?.available && availability.latencyMs
                ? `Verified in ${availability.latencyMs}ms`
                : undefined)
            }
          >
            {displayStatusLabel}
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

      {hasLiveIssue && availability && (
        <div
          className={`seat-avail-alert ${availability.status === 'rate_limited' ? 'seat-avail-warn' : 'seat-avail-err'}`}
          role="alert"
        >
          <strong>{availabilityBadgeLabel(availability)}:</strong>{' '}
          <span>{availability.reason || 'This agent cannot run right now.'}</span>
        </div>
      )}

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
          {/* Adena Wallet Authenticated Profile Binding */}
          {walletAuth.authenticated ? (
            <div className="byok-saved-bar">
              <label htmlFor={`seat-saved-${seatIdx}`} className="field-label">
                Saved BYOK Profile ({shortGnoAddress(walletAuth.walletAddress)})
              </label>
              <select
                id={`seat-saved-${seatIdx}`}
                name={`seat_${seatIdx}_saved_byok`}
                className="tavern-select"
                value={
                  showSavedSummary && activeSavedConfig
                    ? activeSavedConfig.id
                    : NEW_SAVED_PROFILE_SENTINEL
                }
                onChange={(e) => handleSavedProfileSelect(e.target.value)}
              >
                {savedBYOKConfigs.map((cfg) => (
                  <option key={cfg.id} value={cfg.id}>
                    {cfg.label} ({cfg.keyHint})
                  </option>
                ))}
                <option value={NEW_SAVED_PROFILE_SENTINEL}>
                  {savedBYOKConfigs.length > 0
                    ? '+ Add new saved BYOK key / model...'
                    : '+ Add first saved BYOK key / model'}
                </option>
              </select>
            </div>
          ) : (
            <div className="byok-wallet-prompt">
              <span>Sign in with Adena to save encrypted BYOK keys across refreshes and reconnects.</span>
              <button
                type="button"
                className="btn-tavern-small"
                disabled={walletBusy}
                onClick={onConnectWallet}
              >
                {walletBusy ? 'Signing...' : 'Connect Adena'}
              </button>
            </div>
          )}

          {showSavedSummary && activeSavedConfig ? (
            <div className="byok-saved-summary">
              <div className="byok-saved-meta">
                <strong>
                  {activeSavedConfig.modelLabel || activeSavedConfig.modelId} (BYOK)
                </strong>
                <span>
                  Provider: {byokProviders.find((p) => p.id === activeSavedConfig.provider)?.name || activeSavedConfig.provider}{' '}
                  | Encrypted key {activeSavedConfig.keyHint}
                </span>
              </div>
              <div className="byok-saved-actions">
                <button
                  type="button"
                  className="btn-inline-test"
                  disabled={testing}
                  onClick={() => void handleTestConnection(activeSavedConfig)}
                >
                  {testing ? 'Testing...' : 'Test'}
                </button>
                <button
                  type="button"
                  className="btn-inline-toggle"
                  onClick={() => startEditSavedConfig(activeSavedConfig)}
                >
                  Edit
                </button>
                <button
                  type="button"
                  className="btn-inline-danger"
                  disabled={deletingProfile}
                  onClick={() => void handleDeleteSaved(activeSavedConfig)}
                >
                  {deletingProfile ? 'Deleting...' : 'Delete'}
                </button>
              </div>
            </div>
          ) : (
            <>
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
                  placeholder={
                    canReuseExistingKey && editingConfig
                      ? `Leave blank to keep saved key (${editingConfig.keyHint})`
                      : activeProvider.keyPlaceholder
                  }
                  autoComplete="off"
                  autoCorrect="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  required={!canReuseExistingKey}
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
                      disabled={testing || !hasKeyOrSavedRef || !effectiveModelId}
                      onClick={() => void handleTestConnection()}
                    >
                      {testing ? 'Testing...' : 'Test Connection'}
                    </button>
                    {walletAuth.authenticated ? (
                      <button
                        type="button"
                        className="btn-tavern-primary btn-compact"
                        disabled={savingProfile || !canSaveToWallet}
                        onClick={() => void handleSaveToWallet()}
                      >
                        {savingProfile ? 'Saving...' : 'Save to Wallet'}
                      </button>
                    ) : (
                      <button
                        type="button"
                        className="btn-tavern-primary btn-compact"
                        disabled={!currentTestMatches || seat.customValidated}
                        onClick={handleSaveCustomModel}
                      >
                        {seat.customValidated ? 'Saved' : 'Save Model'}
                      </button>
                    )}
                  </div>
                  {seat.customValidated && !walletAuth.authenticated && (
                    <p className="custom-saved-pill" role="status">
                      Validated &amp; saved: {seat.modelId} (BYOK)
                    </p>
                  )}
                </div>
              ) : (
                <div className="byok-optional-test-row">
                  <div className="byok-action-cluster">
                    <button
                      type="button"
                      className="btn-inline-test"
                      disabled={testing || !hasKeyOrSavedRef}
                      onClick={() => void handleTestConnection()}
                    >
                      {testing ? 'Testing...' : 'Test Connection'}
                    </button>
                    {walletAuth.authenticated && (
                      <button
                        type="button"
                        className="btn-tavern-primary btn-compact"
                        disabled={savingProfile || !canSaveToWallet}
                        onClick={() => void handleSaveToWallet()}
                      >
                        {savingProfile ? 'Saving...' : editingConfig ? 'Update Saved' : 'Save to Wallet'}
                      </button>
                    )}
                    {walletAuth.authenticated && (editingSavedId || creatingNewSaved) && savedBYOKConfigs.length > 0 && (
                      <button
                        type="button"
                        className="btn-inline-toggle"
                        onClick={() => {
                          const restore = editingConfig ?? savedBYOKConfigs[0];
                          if (restore) applySavedConfigToSeat(restore);
                        }}
                      >
                        Cancel
                      </button>
                    )}
                  </div>
                  <span className="byok-board-preview">
                    Board: {seat.modelLabel || effectiveModelId} (BYOK)
                  </span>
                </div>
              )}
            </>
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
  walletAuth,
  walletBusy,
  savedBYOKConfigs,
  mode,
  detective,
  apiReplays,
  apiLeaderboard,
  appConfig,
  loadingInitial,
  dealBlocked,
  replayError,
  loadingReplayKey = null,
  isDealing,
  seatAvailability,
  checkingSeats,
  onUpdateSeat,
  onCheckSeats,
  onConnectWallet,
  onSaveBYOKConfig,
  onDeleteBYOKConfig,
  onRandomFourHouse,
  onSwitchAllToBYOK,
  onModeChange,
  onDetectiveChange,
  onDeal,
  onWatchApiReplay,
  onNavigate,
  onOpenSettings,
  onRefreshStatus,
}: HomeScreenProps) {
  const featuredReplays = useMemo(() => {
    const settled = apiReplays.filter((rep) => isFinishedReplayStatus(rep.status));
    return [...settled].sort((a, b) => {
      if (a.featured !== b.featured) return a.featured ? -1 : 1;
      return (b.createdAt || 0) - (a.createdAt || 0);
    });
  }, [apiReplays]);

  const chalkboardPreview = useMemo(() => {
    const bestLiars = (apiLeaderboard?.bestLiar ?? []).filter((entry) => entry.games > 0).slice(0, 5);
    if (bestLiars.length > 0) {
      return {
        heading: 'Tavern Chalkboard (Top Liars)',
        emptyCategory: 'Best Liar',
        rows: bestLiars,
      };
    }
    const sharpest = (apiLeaderboard?.sharpestNose ?? [])
      .filter((entry) => entry.games > 0)
      .slice(0, 5);
    if (sharpest.length > 0) {
      return {
        heading: 'Tavern Chalkboard (Sharpest Nose)',
        emptyCategory: 'Sharpest Nose',
        rows: sharpest,
      };
    }
    const survivors = (apiLeaderboard?.accidentalSurvivor ?? [])
      .filter((entry) => entry.games > 0)
      .slice(0, 5);
    if (survivors.length > 0) {
      return {
        heading: 'Tavern Chalkboard (Chaos Survivors)',
        emptyCategory: 'Chaos Survivor',
        rows: survivors,
      };
    }
    return {
      heading: 'Tavern Chalkboard (Top Liars)',
      emptyCategory: 'Best Liar',
      rows: [],
    };
  }, [apiLeaderboard]);
  const realmUrl = appConfig?.realmUrl || REALM_URL;
  const chainId = appConfig?.chainId || ONYX_CHAIN_ID;
  const cast = personalities.length === 8 ? personalities : PERSONALITIES;

  const activeHouseReady = appConfig
    ? Boolean(appConfig.houseKeyConfigured ?? appConfig.llmReady)
    : false;
  const otherProvider: HouseProviderId = houseProvider === 'groq' ? 'openrouter' : 'groq';
  const otherHouseReady = Boolean(appConfig?.houseProvidersReady?.[otherProvider]);
  const allSeatsBYOK = seats.length === 4 && seats.every((s) => s.source === 'byok');

  const seatValidationError = useMemo(() => {
    for (let i = 0; i < 4; i++) {
      const s = seats[i];
      if (!s) return `Seat ${i + 1} is not configured.`;
      if (s.source === 'byok') {
        const hasSavedConfig = Boolean(
          walletAuth.authenticated &&
            s.byokConfigId &&
            savedBYOKConfigs.some((c) => c.id === s.byokConfigId),
        );
        if (hasSavedConfig) {
          continue;
        }
        if (!(s.apiKey || '').trim()) {
          return `Seat ${i + 1} (BYOK) needs a saved wallet config or API key.`;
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
  }, [seats, walletAuth.authenticated, savedBYOKConfigs]);

  const canDeal = !seatValidationError && !isDealing;
  // Only show a "Watch Replay" CTA when the server explicitly returned a non-empty replaySuggestion
  const suggestedReplayId = (dealBlocked?.replaySuggestion || '').trim();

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
                {houseProvider === 'groq' ? 'Groq (Free Tier)' : 'OpenRouter (Free $0 Tier)'}
              </strong>{' '}
              — mix House models and your own API keys freely across the 4 seats.
            </p>
          </div>
          <div className="section-head-actions">
            <button
              type="button"
              className="btn-tavern-small"
              disabled={checkingSeats || !appConfig}
              onClick={onCheckSeats}
              title="Verify provider auth, credits, and model availability for all 4 seats"
            >
              {checkingSeats ? 'Checking Agents...' : 'Check Agents'}
            </button>
            <button type="button" className="btn-tavern-small" onClick={onOpenSettings}>
              House Provider: {houseProvider === 'groq' ? 'Groq' : 'OpenRouter'}
            </button>
            <button type="button" className="btn-tavern-secondary" onClick={onRandomFourHouse}>
              Random 4 House
            </button>
          </div>
        </div>

        {/* Honest Live Readiness Notice when Backend API is unreachable, Chain RPC is reconnecting, or Active House Provider Key is missing */}
        {!loadingInitial && !appConfig && (
          <div className="live-readiness-banner live-readiness-err" role="alert">
            <div className="live-readiness-copy">
              <strong>Live Server API Unreachable:</strong> Could not load live configuration from{' '}
              <code>/api/config</code>. Start the Go server and reload to deal live matches.
            </div>
            <div className="live-readiness-actions">
              <button type="button" className="btn-tavern-small" onClick={onRefreshStatus}>
                Retry
              </button>
            </div>
          </div>
        )}

        {appConfig && appConfig.chainReady === false && (
          <div className="live-readiness-banner live-readiness-err" role="status">
            <div className="live-readiness-copy">
              <strong>Live Chain Status ({chainId}):</strong> Live Gno.land ({chainId}) RPC is
              currently unreachable. The server is retrying the live chain connection in the
              background; live matches will unlock automatically once connected.
            </div>
            <div className="live-readiness-actions">
              <button type="button" className="btn-tavern-small" onClick={onRefreshStatus}>
                Check Connection
              </button>
            </div>
          </div>
        )}

        {appConfig && !activeHouseReady && (
          <div
            className={`live-readiness-banner ${allSeatsBYOK && appConfig.chainReady !== false ? 'live-readiness-byok-ok' : ''}`}
            role="status"
          >
            <div className="live-readiness-copy">
              <strong>Live House Provider Status:</strong>{' '}
              {houseProvider === 'groq' ? (
                <>
                  <code>GROQ_API_KEY</code> is not configured on the server. Set{' '}
                  <code>GROQ_API_KEY</code> (or switch to OpenRouter in Settings and set{' '}
                  <code>OPENROUTER_API_KEY</code>
                  {otherHouseReady ? ' - OpenRouter key is ready' : ''}) OR switch all 4 seats to
                  BYOK to deal a live match right away.
                </>
              ) : (
                <>
                  <code>OPENROUTER_API_KEY</code> is not configured on the server. Set{' '}
                  <code>OPENROUTER_API_KEY</code> (or switch to Groq in Settings and set{' '}
                  <code>GROQ_API_KEY</code>
                  {otherHouseReady ? ' - Groq key is ready' : ''}) OR switch all 4 seats to BYOK to
                  deal a live match right away.
                </>
              )}
              {allSeatsBYOK && appConfig.chainReady !== false && (
                <span className="live-readiness-byok-note">
                  {' '}
                  All 4 seats are using BYOK - ready to deal live right now.
                </span>
              )}
            </div>
            <div className="live-readiness-actions">
              <button
                type="button"
                className="btn-tavern-small"
                onClick={onOpenSettings}
              >
                Open Settings
              </button>
              {!allSeatsBYOK && (
                <button
                  type="button"
                  className="btn-tavern-small"
                  onClick={onSwitchAllToBYOK}
                >
                  Switch All 4 to BYOK
                </button>
              )}
            </div>
          </div>
        )}

        <div className="seats-builder-grid">
          {seats.map((seat, idx) => (
            <SeatBuilderCard
              key={idx}
              seatIdx={idx}
              seat={seat}
              houseModels={houseModels}
              byokProviders={byokProviders}
              walletAuth={walletAuth}
              walletBusy={walletBusy}
              savedBYOKConfigs={savedBYOKConfigs}
              backendConnected={Boolean(appConfig)}
              houseKeyReady={activeHouseReady}
              availability={seatAvailability[idx] ?? null}
              checkingAvailability={checkingSeats}
              onChange={(next) => onUpdateSeat(idx, next)}
              onConnectWallet={onConnectWallet}
              onSaveBYOKConfig={onSaveBYOKConfig}
              onDeleteBYOKConfig={onDeleteBYOKConfig}
            />
          ))}
        </div>

        <p className="byok-security-footnote">
          Server-side BYOK security: sign in with Adena to store encrypted (AES-256-GCM) BYOK
          configs under your Gno.land identity — keys are decrypted only in server memory for your
          match and are never logged, written on-chain, or returned to the browser.
        </p>

        {/* Live Match Deal Notice (503 missing house key, 429 rate limit / kill switch, etc.) */}
        {dealBlocked && (
          <div className="deal-notice-banner" role="alert">
            <div className="deal-notice-row">
              <span>
                <strong>Tavern Notice:</strong> {dealBlocked.reason}
              </span>
              {suggestedReplayId && (
                <button
                  type="button"
                  className="btn-tavern-small"
                  disabled={loadingReplayKey !== null}
                  aria-busy={
                    loadingReplayKey ===
                    `${suggestedReplayId}:${detective ? 'det' : 'std'}`
                  }
                  onClick={() => onWatchApiReplay(suggestedReplayId, detective)}
                >
                  {loadingReplayKey ===
                  `${suggestedReplayId}:${detective ? 'det' : 'std'}`
                    ? 'Loading...'
                    : 'Watch Replay'}
                </button>
              )}
            </div>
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
            <button
              type="button"
              className="btn-deal-giant"
              disabled={!canDeal}
              onClick={onDeal}
              title={seatValidationError || 'Deal 4 random personalities and start a live match'}
            >
              {isDealing ? 'Dealing...' : 'Deal!'}
            </button>
            {seatValidationError && (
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

      {/* Bottom Dual Shelf: Recent Live Matches + Live Chalkboard Preview */}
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

          {replayError && (
            <div className="deal-notice-banner" role="alert">
              <strong>Replay Error:</strong> {replayError}
            </div>
          )}

          {loadingInitial && featuredReplays.length === 0 ? (
            <div className="tavern-empty-state tavern-empty-compact" role="status">
              <p className="empty-state-copy">Loading live matches from {chainId}...</p>
            </div>
          ) : featuredReplays.length === 0 ? (
            <div className="tavern-empty-state tavern-empty-compact">
              <strong className="empty-state-title">No settled live matches yet</strong>
              <p className="empty-state-copy">
                Deal a live table above to archive the first on-chain match on {chainId} for
                1x/2x/4x and Detective playback.
              </p>
            </div>
          ) : (
            <div className="recent-list">
              {featuredReplays.slice(0, 4).map((rep) => (
                <article key={rep.matchId} className="recent-card">
                  <div className="recent-card-meta">
                    <span className={`mode-chip mode-chip-${rep.mode}`}>
                      {rep.mode === 'chaos' ? 'CHAOS' : 'LIAR KNOWS'} | #{rep.tableId}
                    </span>
                    <strong className="recent-card-title">
                      On-Chain Table #{rep.tableId} (
                      {rep.winner === 'insiders'
                        ? 'Insiders Won'
                        : rep.accused === -1
                          ? 'Tie - Imposter Survived'
                          : 'Imposter Won'}
                      )
                    </strong>
                    <p className="recent-card-sub">
                      Settled on {rep.chainId} - replay all turns at 1x/2x/4x speed.
                    </p>
                  </div>
                  <div className="recent-card-actions">
                    <button
                      type="button"
                      className="btn-tavern-primary"
                      disabled={loadingReplayKey !== null}
                      aria-busy={loadingReplayKey === `${rep.matchId}:std`}
                      onClick={() => onWatchApiReplay(rep.matchId, false)}
                    >
                      {loadingReplayKey === `${rep.matchId}:std` ? 'Loading...' : 'Play'}
                    </button>
                    <button
                      type="button"
                      className="btn-tavern-small"
                      disabled={loadingReplayKey !== null}
                      aria-busy={loadingReplayKey === `${rep.matchId}:det`}
                      onClick={() => onWatchApiReplay(rep.matchId, true)}
                    >
                      {loadingReplayKey === `${rep.matchId}:det` ? 'Loading...' : 'Detective'}
                    </button>
                  </div>
                </article>
              ))}
            </div>
          )}
        </section>

        <section className="chalkboard-panel deferred-section" aria-labelledby="chalk-preview-heading">
          <div className="panel-head-row">
            <h2 id="chalk-preview-heading" className="panel-title chalk-heading">
              {chalkboardPreview.heading}
            </h2>
            <button
              type="button"
              className="btn-link-chalk"
              onClick={() => onNavigate('leaderboard')}
            >
              Full board -&gt;
            </button>
          </div>

          {loadingInitial && !apiLeaderboard ? (
            <div className="chalk-empty-state chalk-empty-compact" role="status">
              <p className="chalk-empty-copy">Syncing live scores from {chainId}...</p>
            </div>
          ) : chalkboardPreview.rows.length === 0 ? (
            <div className="chalk-empty-state chalk-empty-compact">
              <p className="chalk-empty-title">No live scores yet</p>
              <p className="chalk-empty-copy">
                Settle a live match to record the first {chalkboardPreview.emptyCategory} stats on{' '}
                {chainId}.
              </p>
            </div>
          ) : (
            <ul className="chalk-preview-list">
              {chalkboardPreview.rows.map((entry, idx) => {
                const unranked = entry.games < 5;
                return (
                  <li
                    key={`${entry.source}-${entry.modelLabel}-${idx}`}
                    className={`chalk-preview-row ${unranked ? 'row-dimmed' : ''}`}
                    title={
                      unranked
                        ? `${entry.games} games; needs 5 to rank`
                        : `${entry.games} games played`
                    }
                  >
                    <span className="chalk-rank">{unranked ? '-' : `#${idx + 1}`}</span>
                    <span className="chalk-name">{entry.modelLabel}</span>
                    <span className="chalk-stat">
                      {`${entry.rate}%`} <small>({entry.games}g)</small>
                    </span>
                  </li>
                );
              })}
            </ul>
          )}

          <p className="chalk-footnote">
            Live on-chain scores{apiLeaderboard ? ` (${apiLeaderboard.source})` : ''} synced from{' '}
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
