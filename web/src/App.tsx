import { useCallback, useEffect, useRef, useState } from 'react';
import { HomeScreen } from './components/HomeScreen';
import { MatchScreen } from './components/MatchScreen';
import { LeaderboardScreen } from './components/LeaderboardScreen';
import { ReplaysScreen } from './components/ReplaysScreen';
import { AboutScreen } from './components/AboutScreen';
import { SettingsModal } from './components/SettingsModal';
import { SoundToggleIcon, TavernLanternSvg } from './components/art/PixelIcons';
import {
  DEFAULT_BYOK_PROVIDERS,
  DEFAULT_NARRATOR_LINES,
  EXPLORER_BASE_URL,
  HOUSE_MODELS_BY_PROVIDER,
  ONYX_CHAIN_ID,
  PERSONALITIES,
  REALM_URL,
} from './data/content';
import {
  checkSeatsAvailability,
  createLiveMatch,
  deletePlayerBYOKConfig,
  fetchApiLeaderboard,
  fetchApiReplayDetail,
  fetchApiReplays,
  fetchApiRoster,
  fetchAppConfig,
  fetchPlayerBYOKConfigs,
  isFinishedReplayStatus,
  logoutWalletSession,
  savePlayerBYOKConfig,
  savePlayerSeatPrefs,
  type ApiLeaderboardData,
  type ApiReplaySummary,
  type PublicAppConfig,
} from './engine/api';
import {
  connectAndSignInWithAdena,
  shortGnoAddress,
  subscribeAdenaAccountChange,
} from './engine/adena';
import { tavernAudio } from './engine/sound';
import type {
  BYOKProviderId,
  BYOKProviderMeta,
  HouseModelOption,
  HouseProviderId,
  MatchEvent,
  MatchMode,
  MatchStatus,
  PersonalityMeta,
  PlayerSeatPref,
  SavedBYOKConfig,
  ScreenName,
  SeatAvailability,
  SeatSelection,
  WalletAuthState,
} from './engine/types';

function defaultHouseSeats(models: HouseModelOption[]): SeatSelection[] {
  return [0, 1, 2, 3].map((idx) => ({
    source: 'house',
    agentId: models[idx % models.length]?.id || '',
  }));
}

function seatFromSavedConfig(cfg: SavedBYOKConfig): SeatSelection {
  return {
    source: 'byok',
    byokConfigId: cfg.id,
    keyHint: cfg.keyHint,
    provider: cfg.provider,
    modelId: cfg.modelId,
    modelLabel: cfg.modelLabel,
    apiKey: '',
    customModel: cfg.customModel,
    customValidated: cfg.customValidated,
  };
}

function hydrateSeatsFromPrefs(
  prefs: PlayerSeatPref[],
  configs: SavedBYOKConfig[],
  validHouseModels: HouseModelOption[],
): SeatSelection[] | null {
  if (!Array.isArray(prefs) || prefs.length !== 4) return null;
  return prefs.map((pref, idx) => {
    if (pref.source === 'byok' && pref.byokConfigId) {
      const found = configs.find((c) => c.id === pref.byokConfigId);
      if (found) return seatFromSavedConfig(found);
    }
    const houseMatch = validHouseModels.find((m) => m.id === pref.agentId);
    return {
      source: 'house',
      agentId: houseMatch?.id || validHouseModels[idx % validHouseModels.length]?.id || '',
    };
  });
}

export function App() {
  const [screen, setScreen] = useState<ScreenName>('home');
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [navWide, setNavWide] = useState(false);
  const [fallbackMenuOpen, setFallbackMenuOpen] = useState(false);
  const headerRef = useRef<HTMLElement | null>(null);
  const headerInnerRef = useRef<HTMLDivElement | null>(null);
  const navMenuRef = useRef<HTMLUListElement | null>(null);
  const lastCollapsedWidthRef = useRef(0);
  const supportsNativePopover =
    typeof HTMLElement !== 'undefined' && Object.hasOwn(HTMLElement.prototype, 'popover');

  // Independent House Provider state (defaults to Groq; affects ONLY house seats, never BYOK!)
  const [houseProvider, setHouseProvider] = useState<HouseProviderId>('groq');
  const [houseProvidersReady, setHouseProvidersReady] = useState<Record<HouseProviderId, boolean>>({
    groq: false,
    openrouter: false,
  });
  const [houseModels, setHouseModels] = useState<HouseModelOption[]>(HOUSE_MODELS_BY_PROVIDER.groq);
  const [byokProviders, setByokProviders] = useState<BYOKProviderMeta[]>(DEFAULT_BYOK_PROVIDERS);
  const [personalities, setPersonalities] = useState<PersonalityMeta[]>(PERSONALITIES);
  const [narratorCatalog, setNarratorCatalog] =
    useState<Record<string, string[]>>(DEFAULT_NARRATOR_LINES);

  const [seats, setSeats] = useState<SeatSelection[]>(() =>
    defaultHouseSeats(HOUSE_MODELS_BY_PROVIDER.groq),
  );
  const [mode, setMode] = useState<MatchMode>('knowing');
  const [detective, setDetective] = useState<boolean>(false);
  const [activeMatchMode, setActiveMatchMode] = useState<MatchMode>('knowing');
  const [activeMatchDetective, setActiveMatchDetective] = useState<boolean>(false);
  const [activeReplayStatus, setActiveReplayStatus] = useState<MatchStatus | undefined>(undefined);
  const [activeReplayAbortReason, setActiveReplayAbortReason] = useState<string | undefined>(
    undefined,
  );
  const [activeMatchTitle, setActiveMatchTitle] = useState<string>('');
  const [activeEvents, setActiveEvents] = useState<MatchEvent[]>([]);
  const [activeLiveMatchId, setActiveLiveMatchId] = useState<string | undefined>(undefined);
  const [matchNonce, setMatchNonce] = useState(0);
  const [muted, setMuted] = useState(() => tavernAudio.isMuted());

  const [appConfig, setAppConfig] = useState<PublicAppConfig | null>(null);
  const [walletAuth, setWalletAuth] = useState<WalletAuthState>({
    provider: 'adena',
    authenticated: false,
    walletAddress: '',
  });
  const [savedBYOKConfigs, setSavedBYOKConfigs] = useState<SavedBYOKConfig[]>([]);
  const [walletBusy, setWalletBusy] = useState(false);
  const [walletNotice, setWalletNotice] = useState<{ text: string; installLink?: boolean } | null>(
    null,
  );
  const [apiLeaderboard, setApiLeaderboard] = useState<ApiLeaderboardData | null>(null);
  const [apiReplays, setApiReplays] = useState<ApiReplaySummary[]>([]);
  const [loadingInitial, setLoadingInitial] = useState<boolean>(true);
  const [dealBlocked, setDealBlocked] = useState<{ reason: string; replaySuggestion: string } | null>(null);
  const [replayError, setReplayError] = useState<string | null>(null);
  const [loadingReplayKey, setLoadingReplayKey] = useState<string | null>(null);
  const loadingReplayRef = useRef(false);
  const [isDealing, setIsDealing] = useState(false);
  const [seatAvailability, setSeatAvailability] = useState<(SeatAvailability | null)[]>([
    null,
    null,
    null,
    null,
  ]);
  const [checkingSeats, setCheckingSeats] = useState(false);
  const houseAvailCacheRef = useRef<Record<string, SeatAvailability>>({});
  const seatCheckReqRef = useRef(0);
  const seatsRef = useRef(seats);
  seatsRef.current = seats;

  const cacheHouseAvailability = useCallback((items: (SeatAvailability | null)[]) => {
    for (const item of items) {
      if (item && item.source === 'house' && item.agentId) {
        houseAvailCacheRef.current[item.agentId] = item;
      }
    }
  }, []);

  const runSeatAvailabilityCheck = useCallback(
    async (targetSeats: SeatSelection[], liveProbe = false) => {
      if (targetSeats.length !== 4) return;
      const reqId = ++seatCheckReqRef.current;
      setCheckingSeats(true);
      const res = await checkSeatsAvailability(targetSeats, liveProbe);
      if (reqId !== seatCheckReqRef.current) return;
      setCheckingSeats(false);
      if (res && res.seats.length === 4) {
        cacheHouseAvailability(res.seats);
        setSeatAvailability(res.seats);
      }
    },
    [cacheHouseAvailability],
  );

  const applyHouseCatalog = useCallback(
    (nextProvider: HouseProviderId, nextModels: HouseModelOption[]) => {
      houseAvailCacheRef.current = {};
      setHouseProvider(nextProvider);
      const validModels = nextModels.length > 0 ? nextModels : HOUSE_MODELS_BY_PROVIDER[nextProvider];
      setHouseModels(validModels);
      // Update ONLY house seats whose model ID isn't in the newly active house catalog.
      // NEVER touch BYOK seats!
      setSeats((prev) =>
        prev.map((s, idx) => {
          if (s.source === 'byok') return s;
          if (validModels.some((m) => m.id === s.agentId)) return s;
          return {
            source: 'house',
            agentId: validModels[idx % validModels.length]?.id || '',
          };
        }),
      );
    },
    [],
  );

  const refreshLiveData = useCallback(async () => {
    const [cfg, roster, board, reps] = await Promise.all([
      fetchAppConfig(),
      fetchApiRoster(),
      fetchApiLeaderboard(),
      fetchApiReplays(20),
    ]);
    if (cfg) {
      setAppConfig(cfg);
      if (cfg.houseProvidersReady) {
        setHouseProvidersReady(cfg.houseProvidersReady);
      }
      if (cfg.byokProviders && cfg.byokProviders.length > 0) {
        setByokProviders(cfg.byokProviders);
      }
      if (cfg.personalities && cfg.personalities.length === 8) {
        setPersonalities(cfg.personalities);
      }
      if (cfg.narrator) {
        setNarratorCatalog(cfg.narrator);
      }
      if (cfg.killSwitch) {
        const firstFinished = (reps ?? []).find((r) => isFinishedReplayStatus(r.status));
        setDealBlocked({
          reason: firstFinished
            ? 'Live deals are currently paused. Check back shortly or watch a replay.'
            : 'Live deals are currently paused. Please check back shortly.',
          replaySuggestion: firstFinished ? firstFinished.matchId : '',
        });
      }
    }
    const resolvedHouseModels =
      roster && roster.models.length > 0
        ? roster.models
        : HOUSE_MODELS_BY_PROVIDER[cfg?.houseProvider || 'groq'];

    if (roster) {
      applyHouseCatalog(roster.houseProvider, roster.models);
    } else if (cfg?.houseProvider) {
      applyHouseCatalog(cfg.houseProvider, HOUSE_MODELS_BY_PROVIDER[cfg.houseProvider]);
    }

    let activeSeatsForCheck = defaultHouseSeats(resolvedHouseModels);
    if (cfg?.walletAuth?.authenticated && cfg.walletAuth.walletAddress) {
      setWalletAuth({
        provider: 'adena',
        authenticated: true,
        walletAddress: cfg.walletAuth.walletAddress,
      });
      const playerBYOK = await fetchPlayerBYOKConfigs();
      if (playerBYOK.ok) {
        setSavedBYOKConfigs(playerBYOK.configs);
        const hydrated = hydrateSeatsFromPrefs(
          playerBYOK.seatPrefs,
          playerBYOK.configs,
          resolvedHouseModels,
        );
        if (hydrated) {
          setSeats(hydrated);
          activeSeatsForCheck = hydrated;
        }
      }
    } else {
      setWalletAuth({ provider: 'adena', authenticated: false, walletAddress: '' });
      setSavedBYOKConfigs([]);
    }

    if (board) setApiLeaderboard(board);
    if (reps) setApiReplays(reps);
    setLoadingInitial(false);

    if (cfg) {
      void runSeatAvailabilityCheck(activeSeatsForCheck, false);
    }
  }, [applyHouseCatalog, runSeatAvailabilityCheck]);

  const refreshBoardAndReplays = useCallback(async () => {
    const [board, reps] = await Promise.all([fetchApiLeaderboard(), fetchApiReplays(20)]);
    if (board) setApiLeaderboard(board);
    if (reps) setApiReplays(reps);
  }, []);

  useEffect(() => {
    void refreshLiveData();
  }, [refreshLiveData]);

  // Listen for Adena account switches so saved BYOK profiles never bleed across accounts.
  useEffect(() => {
    const subscribed = subscribeAdenaAccountChange((nextAddress) => {
      const clean = (nextAddress || '').trim();
      if (walletAuth.authenticated && clean && clean !== walletAuth.walletAddress) {
        void logoutWalletSession();
        setWalletAuth({ provider: 'adena', authenticated: false, walletAddress: '' });
        setSavedBYOKConfigs([]);
        setSeats((prev) =>
          prev.map((s, idx) =>
            s.source === 'byok' && s.byokConfigId
              ? { source: 'house', agentId: houseModels[idx % houseModels.length]?.id || '' }
              : s,
          ),
        );
        setWalletNotice({
          text: `Adena switched to ${shortGnoAddress(clean)}. Click Connect Adena to sign in with this account and load its saved BYOK configurations.`,
        });
      }
    });
    void subscribed;
  }, [walletAuth.authenticated, walletAuth.walletAddress, houseModels]);

  // While live chain RPC is reconnecting in the background, gently re-check /api/config every 15s.
  useEffect(() => {
    if (!appConfig || appConfig.chainReady !== false) return;
    let active = true;
    const id = window.setInterval(async () => {
      const cfg = await fetchAppConfig();
      if (!active || !cfg) return;
      setAppConfig(cfg);
      if (cfg.chainReady) {
        void refreshLiveData();
      }
    }, 15000);
    return () => {
      active = false;
      window.clearInterval(id);
    };
  }, [appConfig, refreshLiveData]);

  useEffect(() => {
    const names: Record<ScreenName, string> = {
      home: 'Imposter Inn - AI Social Deduction on Gno.land',
      match: `${activeMatchTitle || 'Live Table'} - Imposter Inn`,
      leaderboard: 'Tavern Chalkboard - Imposter Inn',
      replays: 'Replays Shelf - Imposter Inn',
      about: 'About - Imposter Inn',
    };
    document.title = names[screen];
  }, [screen, activeMatchTitle]);

  const closeMobileMenu = useCallback(() => {
    setFallbackMenuOpen(false);
    const menu = navMenuRef.current;
    if (menu && supportsNativePopover && menu.matches(':popover-open')) {
      try {
        menu.hidePopover();
      } catch {
        // Ignore if popover attribute was already removed for wide layout
      }
    }
  }, [supportsNativePopover]);

  // Adaptive single-tree navbar measurement per modern-web-guidance `navbar`:
  // Collapses into a native popover only when the inline row doesn't fit,
  // remeasuring on width growth / font / label changes via ResizeObserver.
  useEffect(() => {
    if (screen === 'match') return;
    const header = headerRef.current;
    const inner = headerInnerRef.current;
    const menu = navMenuRef.current;
    if (!header || !inner || !menu) return;

    let rafId = 0;

    const measureLayout = (force = false) => {
      const currentWidth = header.clientWidth;
      const isCurrentlyWide = header.classList.contains('is-wide');
      // Avoid layout thrash: while collapsed, only remeasure when width grows (or on initial/label changes).
      if (!force && !isCurrentlyWide && currentWidth <= lastCollapsedWidthRef.current) {
        return;
      }

      const wasPopoverOpen = supportsNativePopover && menu.hasAttribute('popover') && menu.matches(':popover-open');
      header.classList.add('is-measuring', 'is-wide');
      if (supportsNativePopover) {
        menu.removeAttribute('popover');
      }

      const fitsInline = inner.scrollWidth <= inner.clientWidth + 1;

      if (fitsInline) {
        setNavWide(true);
        setFallbackMenuOpen(false);
        lastCollapsedWidthRef.current = 0;
      } else {
        header.classList.remove('is-wide');
        if (supportsNativePopover) {
          menu.setAttribute('popover', 'auto');
          if (wasPopoverOpen) {
            try {
              menu.showPopover();
            } catch {
              // Ignore if detached
            }
          }
        }
        setNavWide(false);
        lastCollapsedWidthRef.current = currentWidth;
      }

      window.cancelAnimationFrame(rafId);
      rafId = window.requestAnimationFrame(() => {
        header.classList.remove('is-measuring');
      });
    };

    measureLayout(true);

    const ro = new ResizeObserver(() => {
      measureLayout(false);
    });
    ro.observe(header);
    ro.observe(menu);

    let fontsActive = true;
    if (document.fonts && document.fonts.ready) {
      void document.fonts.ready.then(() => {
        if (fontsActive) measureLayout(true);
      });
    }

    return () => {
      fontsActive = false;
      window.cancelAnimationFrame(rafId);
      ro.disconnect();
    };
  }, [screen, walletAuth.authenticated, walletAuth.walletAddress, walletBusy, supportsNativePopover]);

  const navigateTo = useCallback(
    (next: ScreenName) => {
      closeMobileMenu();
      setReplayError(null);
      setScreen(next);
      if (next === 'home' || next === 'leaderboard' || next === 'replays') {
        void refreshBoardAndReplays();
      }
    },
    [closeMobileMenu, refreshBoardAndReplays],
  );

  const handleConnectWallet = useCallback(async () => {
    setWalletBusy(true);
    setWalletNotice(null);
    const res = await connectAndSignInWithAdena();
    setWalletBusy(false);

    if (!res.ok || !res.walletAddress || !res.verifyResult) {
      setWalletNotice({
        text: res.error || 'Could not authenticate with Adena wallet.',
        installLink: Boolean(res.notInstalled),
      });
      return;
    }

    const configs = res.verifyResult.byokConfigs ?? [];
    const prefs = res.verifyResult.seatPrefs ?? [];
    setWalletAuth({
      provider: 'adena',
      authenticated: true,
      walletAddress: res.walletAddress,
    });
    setSavedBYOKConfigs(configs);
    const hydrated = hydrateSeatsFromPrefs(prefs, configs, houseModels);
    if (hydrated) {
      setSeats(hydrated);
    }
    setWalletNotice({
      text: `Signed in with Adena (${shortGnoAddress(res.walletAddress)}). Saved BYOK configurations are now synced to your Gno.land identity.`,
    });
  }, [houseModels]);

  const handleDisconnectWallet = useCallback(async () => {
    setWalletBusy(true);
    await logoutWalletSession();
    setWalletBusy(false);
    setWalletAuth({ provider: 'adena', authenticated: false, walletAddress: '' });
    setSavedBYOKConfigs([]);
    setSeats((prev) =>
      prev.map((s, idx) =>
        s.source === 'byok' && s.byokConfigId
          ? { source: 'house', agentId: houseModels[idx % houseModels.length]?.id || '' }
          : s,
      ),
    );
    setWalletNotice({ text: 'Disconnected Adena wallet session.' });
  }, [houseModels]);

  const handleSaveBYOKConfig = useCallback(
    async (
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
    ): Promise<{ ok: boolean; error?: string }> => {
      const res = await savePlayerBYOKConfig(payload);
      if (!res.ok || !res.config) {
        return { ok: false, error: res.error || 'Failed to save BYOK configuration.' };
      }
      const saved = res.config;
      setSavedBYOKConfigs((prev) => {
        const rest = prev.filter((c) => c.id !== saved.id);
        return [saved, ...rest];
      });
      setSeats((prev) => {
        const nextSeats = prev.map((s, idx) => {
          if (idx === seatIdx || (s.source === 'byok' && s.byokConfigId === saved.id)) {
            return seatFromSavedConfig(saved);
          }
          return s;
        });
        if (walletAuth.authenticated) {
          void savePlayerSeatPrefs(nextSeats);
        }
        return nextSeats;
      });
      return { ok: true };
    },
    [walletAuth.authenticated],
  );

  const handleDeleteBYOKConfig = useCallback(
    async (configId: string): Promise<{ ok: boolean; error?: string }> => {
      const res = await deletePlayerBYOKConfig(configId);
      if (!res.ok) {
        return { ok: false, error: res.error || 'Failed to delete BYOK configuration.' };
      }
      setSavedBYOKConfigs((prev) => prev.filter((c) => c.id !== configId));
      const defaultProvider = byokProviders[0] ?? DEFAULT_BYOK_PROVIDERS[0];
      const firstModel = defaultProvider.models[0];
      setSeats((prev) => {
        const nextSeats: SeatSelection[] = prev.map((s) =>
          s.source === 'byok' && s.byokConfigId === configId
            ? {
                source: 'byok',
                provider: defaultProvider.id,
                modelId: firstModel?.id || '',
                modelLabel: firstModel?.label || '',
                apiKey: '',
                customModel: false,
                customValidated: false,
              }
            : s,
        );
        if (walletAuth.authenticated) {
          void savePlayerSeatPrefs(nextSeats);
        }
        return nextSeats;
      });
      return { ok: true };
    },
    [byokProviders, walletAuth.authenticated],
  );

  const handleUpdateSeat = useCallback(
    (seatIdx: number, next: SeatSelection) => {
      setDealBlocked(null);
      const cachedHouse =
        next.source === 'house' && next.agentId
          ? houseAvailCacheRef.current[next.agentId] ?? null
          : null;
      setSeatAvailability((prev) =>
        prev.map((item, i) =>
          i === seatIdx ? (cachedHouse ? { ...cachedHouse, seat: seatIdx } : null) : item,
        ),
      );
      const nextSeats = seatsRef.current.map((s, i) => (i === seatIdx ? next : s));
      seatsRef.current = nextSeats;
      setSeats(nextSeats);
      if (walletAuth.authenticated) {
        void savePlayerSeatPrefs(nextSeats);
      }
      if (next.source === 'house' && next.agentId && !cachedHouse) {
        void runSeatAvailabilityCheck(nextSeats, false);
      }
    },
    [walletAuth.authenticated, runSeatAvailabilityCheck],
  );

  const handleRandomFourHouse = useCallback(() => {
    setDealBlocked(null);
    const pool = [...houseModels];
    for (let i = pool.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [pool[i], pool[j]] = [pool[j], pool[i]];
    }
    const nextSeats: SeatSelection[] = [0, 1, 2, 3].map((idx) => ({
      source: 'house',
      agentId: pool[idx % pool.length]?.id || '',
    }));
    setSeats(nextSeats);
    setSeatAvailability([null, null, null, null]);
    void runSeatAvailabilityCheck(nextSeats, false);
    if (walletAuth.authenticated) {
      void savePlayerSeatPrefs(nextSeats);
    }
  }, [houseModels, walletAuth.authenticated, runSeatAvailabilityCheck]);

  const handleSwitchAllToBYOK = useCallback(() => {
    setDealBlocked(null);
    const defaultProvider = byokProviders[0] ?? DEFAULT_BYOK_PROVIDERS[0];
    const firstModel = defaultProvider.models[0];
    setSeats((prev) => {
      const nextSeats: SeatSelection[] = prev.map((s, idx) => {
        if (s.source === 'byok') return s;
        if (walletAuth.authenticated && savedBYOKConfigs.length > 0) {
          return seatFromSavedConfig(savedBYOKConfigs[idx % savedBYOKConfigs.length]);
        }
        return {
          source: 'byok',
          provider: defaultProvider.id,
          modelId: firstModel?.id || '',
          modelLabel: firstModel?.label || '',
          apiKey: '',
          customModel: false,
          customValidated: false,
        };
      });
      if (walletAuth.authenticated) {
        void savePlayerSeatPrefs(nextSeats);
      }
      return nextSeats;
    });
  }, [byokProviders, walletAuth.authenticated, savedBYOKConfigs]);

  const handleHouseProviderChanged = useCallback(
    async (next: HouseProviderId, readyMap?: Record<HouseProviderId, boolean>) => {
      setDealBlocked(null);
      if (readyMap) {
        setHouseProvidersReady(readyMap);
      }
      const [roster, cfg] = await Promise.all([fetchApiRoster(), fetchAppConfig()]);
      const nextModels = roster?.models?.length
        ? roster.models
        : HOUSE_MODELS_BY_PROVIDER[next];
      if (roster) {
        applyHouseCatalog(roster.houseProvider, roster.models);
      } else {
        applyHouseCatalog(next, HOUSE_MODELS_BY_PROVIDER[next]);
      }
      if (cfg) {
        setAppConfig(cfg);
        if (cfg.houseProvidersReady) {
          setHouseProvidersReady(cfg.houseProvidersReady);
        }
      }
      setSeatAvailability([null, null, null, null]);
      void runSeatAvailabilityCheck(defaultHouseSeats(nextModels), false);
    },
    [applyHouseCatalog, runSeatAvailabilityCheck],
  );

  const handleDeal = useCallback(async () => {
    tavernAudio.unlock();
    tavernAudio.playBell();
    setDealBlocked(null);
    setReplayError(null);

    setIsDealing(true);
    if (!appConfig) {
      const freshCfg = await fetchAppConfig();
      if (freshCfg) {
        setAppConfig(freshCfg);
        if (freshCfg.houseProvidersReady) {
          setHouseProvidersReady(freshCfg.houseProvidersReady);
        }
      } else {
        setIsDealing(false);
        setDealBlocked({
          reason: 'Live server API is unreachable. Start the Go server and refresh to deal a live match.',
          replaySuggestion: '',
        });
        return;
      }
    }

    const res = await createLiveMatch(mode, seats, detective);
    setIsDealing(false);

    if (res.ok) {
      setActiveMatchMode(mode);
      setActiveMatchDetective(detective);
      setActiveReplayStatus(undefined);
      setActiveReplayAbortReason(undefined);
      setActiveLiveMatchId(res.matchId);
      setActiveMatchTitle(
        mode === 'chaos' ? 'Chaos Table (Live on Gno.land)' : 'Liar Knows Table (Live on Gno.land)',
      );
      setActiveEvents([]);
      setMatchNonce((n) => n + 1);
      setScreen('match');
      return;
    }

    if (res.rateLimited) {
      setDealBlocked({
        reason: res.reason,
        replaySuggestion: res.replaySuggestion,
      });
      setActiveLiveMatchId(undefined);
      setScreen('home');
      return;
    }

    if (res.seats && res.seats.length === 4) {
      cacheHouseAvailability(res.seats);
      setSeatAvailability(res.seats);
    }
    setDealBlocked({
      reason: res.error,
      replaySuggestion: '',
    });
    setActiveLiveMatchId(undefined);
    setScreen('home');
  }, [appConfig, mode, seats, detective, cacheHouseAvailability]);

  const handleWatchApiReplay = useCallback(
    async (matchId: string, detectiveOverride?: boolean) => {
      if (loadingReplayRef.current) return;
      loadingReplayRef.current = true;
      const key = `${matchId}:${detectiveOverride ? 'det' : 'std'}`;
      setLoadingReplayKey(key);
      tavernAudio.unlock();
      tavernAudio.playBell();
      setReplayError(null);
      try {
        const detail = await fetchApiReplayDetail(matchId);
        if (!detail || !detail.match) {
          setReplayError('Could not load recorded events for that match. Refresh and try again.');
          return;
        }
        const events = Array.isArray(detail.events) ? detail.events : [];
        const isAborted = detail.match.status === 'aborted';
        if (events.length === 0 && !isAborted) {
          setReplayError('Could not load recorded events for that match. Refresh and try again.');
          return;
        }
        setActiveMatchMode(detail.match.mode);
        setActiveMatchDetective(isAborted ? false : (detectiveOverride ?? false));
        setActiveReplayStatus(detail.match.status);
        setActiveReplayAbortReason(detail.match.abortReason);
        setActiveLiveMatchId(undefined);
        setActiveMatchTitle(
          isAborted
            ? detail.match.tableId > 0
              ? `Table #${detail.match.tableId} (Aborted)`
              : 'Aborted Match Archive'
            : `On-Chain Table #${detail.match.tableId} Replay`,
        );
        setActiveEvents(events);
        setMatchNonce((n) => n + 1);
        setScreen('match');
      } finally {
        loadingReplayRef.current = false;
        setLoadingReplayKey(null);
      }
    },
    [],
  );

  const handleToggleMute = () => {
    const next = tavernAudio.toggleMute();
    setMuted(next);
  };

  return (
    <div className="app-shell">
      {screen !== 'match' && (
        <header
          ref={headerRef}
          className={`site-header tavern-nav ${navWide ? 'is-wide' : ''}`}
        >
          <div ref={headerInnerRef} className="header-inner">
            <button
              type="button"
              className="nav-brand"
              onClick={() => navigateTo('home')}
            >
              <TavernLanternSvg size={22} />
              <span>IMPOSTER INN</span>
            </button>

            <div className="nav-right-cluster">
              <nav className="site-nav" aria-label="Main navigation">
                <button
                  type="button"
                  className="nav-menu-btn"
                  aria-controls="tavern-nav-menu"
                  aria-expanded={supportsNativePopover || navWide ? undefined : fallbackMenuOpen}
                  popoverTarget={supportsNativePopover ? 'tavern-nav-menu' : undefined}
                  popoverTargetAction={supportsNativePopover ? 'toggle' : undefined}
                  onClick={
                    supportsNativePopover
                      ? undefined
                      : () => setFallbackMenuOpen((open) => !open)
                  }
                >
                  <svg
                    viewBox="0 0 16 16"
                    width="16"
                    height="16"
                    aria-hidden="true"
                    shapeRendering="crispEdges"
                  >
                    <rect x="2" y="3" width="12" height="2" fill="currentColor" />
                    <rect x="2" y="7" width="12" height="2" fill="currentColor" />
                    <rect x="2" y="11" width="12" height="2" fill="currentColor" />
                  </svg>
                  <span>Menu</span>
                </button>

                <ul
                  id="tavern-nav-menu"
                  ref={navMenuRef}
                  className={`nav-links site-menu ${!supportsNativePopover && fallbackMenuOpen ? 'menu-fallback-open' : ''}`}
                >
                  {(
                    [
                      ['home', 'Tavern'],
                      ['leaderboard', 'Leaderboard'],
                      ['replays', 'Replays'],
                      ['about', 'About'],
                    ] as const
                  ).map(([key, label]) => (
                    <li key={key}>
                      <button
                        type="button"
                        className={`nav-link-btn ${screen === key ? 'nav-link-active' : ''}`}
                        aria-current={screen === key ? 'page' : undefined}
                        onClick={() => navigateTo(key)}
                      >
                        {label}
                      </button>
                    </li>
                  ))}

                  <li>
                    <button
                      type="button"
                      className="nav-link-btn nav-settings-btn"
                      onClick={() => {
                        closeMobileMenu();
                        setSettingsOpen(true);
                      }}
                    >
                      Settings
                    </button>
                  </li>

                  <li className="nav-wallet-item">
                    {walletAuth.authenticated ? (
                      <div className="nav-wallet-group">
                        <span className="nav-wallet-pill" title={walletAuth.walletAddress}>
                          Adena: {shortGnoAddress(walletAuth.walletAddress)}
                        </span>
                        <button
                          type="button"
                          className="nav-link-btn nav-wallet-logout"
                          disabled={walletBusy}
                          onClick={() => {
                            closeMobileMenu();
                            void handleDisconnectWallet();
                          }}
                        >
                          Disconnect
                        </button>
                      </div>
                    ) : (
                      <button
                        type="button"
                        className="nav-link-btn nav-wallet-btn"
                        disabled={walletBusy}
                        onClick={() => {
                          closeMobileMenu();
                          void handleConnectWallet();
                        }}
                      >
                        {walletBusy ? 'Signing...' : 'Connect Adena'}
                      </button>
                    )}
                  </li>
                </ul>
              </nav>

              <button
                type="button"
                className="btn-tavern-icon nav-sound-btn"
                onClick={handleToggleMute}
                aria-label={muted ? 'Unmute sound effects' : 'Mute sound effects'}
                title={muted ? 'Sound OFF' : 'Sound ON'}
              >
                <SoundToggleIcon muted={muted} size={16} />
              </button>
            </div>
          </div>
        </header>
      )}

      {screen !== 'match' && walletNotice && (
        <div className="wallet-notice-banner" role="status" aria-live="polite">
          <span>
            {walletNotice.text}
            {walletNotice.installLink && (
              <>
                {' '}
                <a href="https://adena.app/" target="_blank" rel="noopener noreferrer">
                  Get Adena Wallet -&gt;
                </a>
              </>
            )}
          </span>
          <button
            type="button"
            className="btn-inline-toggle"
            onClick={() => setWalletNotice(null)}
          >
            Dismiss
          </button>
        </div>
      )}

      <main className={screen === 'match' ? 'main-match' : 'main-tavern'}>
        {screen === 'home' && (
          <HomeScreen
            seats={seats}
            houseProvider={houseProvider}
            houseModels={houseModels}
            byokProviders={byokProviders}
            personalities={personalities}
            walletAuth={walletAuth}
            walletBusy={walletBusy}
            savedBYOKConfigs={savedBYOKConfigs}
            mode={mode}
            detective={detective}
            apiReplays={apiReplays}
            apiLeaderboard={apiLeaderboard}
            appConfig={appConfig}
            loadingInitial={loadingInitial}
            dealBlocked={dealBlocked}
            replayError={replayError}
            loadingReplayKey={loadingReplayKey}
            isDealing={isDealing}
            seatAvailability={seatAvailability}
            checkingSeats={checkingSeats}
            onUpdateSeat={handleUpdateSeat}
            onCheckSeats={() => void runSeatAvailabilityCheck(seats, true)}
            onConnectWallet={() => void handleConnectWallet()}
            onSaveBYOKConfig={handleSaveBYOKConfig}
            onDeleteBYOKConfig={handleDeleteBYOKConfig}
            onRandomFourHouse={handleRandomFourHouse}
            onSwitchAllToBYOK={handleSwitchAllToBYOK}
            onModeChange={(m) => {
              setMode(m);
              setDealBlocked(null);
            }}
            onDetectiveChange={setDetective}
            onDeal={() => void handleDeal()}
            onWatchApiReplay={(id, det) => void handleWatchApiReplay(id, det)}
            onNavigate={navigateTo}
            onOpenSettings={() => setSettingsOpen(true)}
            onRefreshStatus={() => void refreshLiveData()}
          />
        )}

        {screen === 'match' && (
          <MatchScreen
            key={matchNonce}
            title={activeMatchTitle}
            allEvents={activeEvents}
            liveMatchId={activeLiveMatchId}
            modeInitial={activeMatchMode}
            replayStatus={activeReplayStatus}
            replayAbortReason={activeReplayAbortReason}
            narratorCatalog={narratorCatalog}
            realmUrl={appConfig?.realmUrl || REALM_URL}
            explorerBaseUrl={appConfig?.explorerUrl || EXPLORER_BASE_URL}
            chainId={appConfig?.chainId || ONYX_CHAIN_ID}
            detectiveInitial={activeMatchDetective}
            onBackHome={() => {
              setActiveLiveMatchId(undefined);
              setScreen('home');
              void refreshBoardAndReplays();
            }}
            onRematch={() => void handleDeal()}
            onMatchSettled={() => {
              // Give the server a brief moment to invalidate leaderboard cache and commit SQLite settlement.
              window.setTimeout(() => {
                void refreshBoardAndReplays();
              }, 600);
            }}
            onMatchAborted={() => {
              window.setTimeout(() => {
                void refreshBoardAndReplays();
              }, 400);
            }}
          />
        )}

        {screen === 'leaderboard' && (
          <LeaderboardScreen
            apiData={apiLeaderboard}
            appConfig={appConfig}
            loading={loadingInitial}
            onDealLive={() => navigateTo('home')}
          />
        )}

        {screen === 'replays' && (
          <ReplaysScreen
            apiReplays={apiReplays}
            loading={loadingInitial}
            replayError={replayError}
            loadingReplayKey={loadingReplayKey}
            onWatchApiReplay={(id, det) => void handleWatchApiReplay(id, det)}
            onDealLive={() => navigateTo('home')}
          />
        )}

        {screen === 'about' && <AboutScreen appConfig={appConfig} />}
      </main>

      <SettingsModal
        open={settingsOpen}
        houseProvider={houseProvider}
        houseProvidersReady={houseProvidersReady}
        canSwitchHouseProvider={appConfig?.canSwitchHouseProvider ?? false}
        backendConnected={Boolean(appConfig)}
        onHouseProviderChanged={(next, ready) => void handleHouseProviderChanged(next, ready)}
        onClose={() => setSettingsOpen(false)}
      />
    </div>
  );
}
