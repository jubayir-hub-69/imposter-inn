// Tavern CC0 Game Audio Engine powered by verified Kenney.nl Interface Sounds (CC0 1.0 Universal).
// Locked until explicit user interaction (Deal / unmute) to satisfy browser autoplay policy.
// Mute preference persisted in localStorage.

const MUTE_KEY = 'imposter_inn_sound_muted';

type SfxName =
  | 'blip'
  | 'bell'
  | 'card_deal'
  | 'tick'
  | 'scroll'
  | 'drumroll'
  | 'thud'
  | 'stamp'
  | 'fanfare'
  | 'fail'
  | 'bean_spill';

const SFX_URLS: Record<SfxName, string> = {
  blip: '/assets/sfx/blip.wav',
  bell: '/assets/sfx/bell.wav',
  card_deal: '/assets/sfx/card_deal.wav',
  tick: '/assets/sfx/tick.wav',
  scroll: '/assets/sfx/scroll.wav',
  drumroll: '/assets/sfx/drumroll.wav',
  thud: '/assets/sfx/thud.wav',
  stamp: '/assets/sfx/stamp.wav',
  fanfare: '/assets/sfx/fanfare.wav',
  fail: '/assets/sfx/fail.wav',
  bean_spill: '/assets/sfx/bean_spill.wav',
};

class TavernSoundEngine {
  private ctx: AudioContext | null = null;
  private buffers = new Map<SfxName, AudioBuffer>();
  private loading = false;
  private unlocked = false;
  private muted: boolean;

  constructor() {
    let saved = false;
    try {
      saved = window.localStorage.getItem(MUTE_KEY) === '1';
    } catch {
      saved = false;
    }
    this.muted = saved;
  }

  isMuted(): boolean {
    return this.muted;
  }

  setMuted(next: boolean): void {
    this.muted = next;
    try {
      window.localStorage.setItem(MUTE_KEY, next ? '1' : '0');
    } catch {
      // Ignore storage errors
    }
  }

  toggleMute(): boolean {
    const next = !this.muted;
    this.setMuted(next);
    if (!next) {
      this.unlock();
      this.playBell();
    }
    return next;
  }

  unlock(): void {
    this.unlocked = true;
    const ctx = this.ensureContext();
    if (ctx && ctx.state === 'suspended') {
      void ctx.resume();
    }
    if (ctx && !this.loading && this.buffers.size === 0) {
      void this.preloadAll(ctx);
    }
  }

  private ensureContext(): AudioContext | null {
    if (typeof window === 'undefined') return null;
    if (!this.ctx) {
      const AudioCtor =
        window.AudioContext ||
        (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
      if (!AudioCtor) return null;
      try {
        this.ctx = new AudioCtor();
      } catch {
        return null;
      }
    }
    return this.ctx;
  }

  private async preloadAll(ctx: AudioContext): Promise<void> {
    this.loading = true;
    const entries = Object.entries(SFX_URLS) as [SfxName, string][];
    await Promise.allSettled(
      entries.map(async ([name, url]) => {
        try {
          const res = await fetch(url);
          if (!res.ok) return;
          const arr = await res.arrayBuffer();
          const buf = await ctx.decodeAudioData(arr);
          this.buffers.set(name, buf);
        } catch {
          // Ignore individual decode error (graceful fallback)
        }
      }),
    );
    this.loading = false;
  }

  private canPlay(): AudioContext | null {
    if (this.muted || !this.unlocked) return null;
    const ctx = this.ensureContext();
    if (!ctx) return null;
    if (ctx.state === 'suspended') {
      void ctx.resume();
    }
    return ctx;
  }

  private playBuffer(name: SfxName, volume = 0.32, playbackRate = 1.0): boolean {
    const ctx = this.canPlay();
    if (!ctx) return false;
    const buf = this.buffers.get(name);
    if (!buf) return false;

    const src = ctx.createBufferSource();
    src.buffer = buf;
    src.playbackRate.setValueAtTime(playbackRate, ctx.currentTime);

    const gain = ctx.createGain();
    gain.gain.setValueAtTime(volume, ctx.currentTime);
    src.connect(gain);
    gain.connect(ctx.destination);
    src.start();
    return true;
  }

  private synthFallback(freq: number, dur: number, vol = 0.05): void {
    const ctx = this.canPlay();
    if (!ctx) return;
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.type = 'triangle';
    osc.frequency.setValueAtTime(freq, ctx.currentTime);
    gain.gain.setValueAtTime(vol, ctx.currentTime);
    gain.gain.exponentialRampToValueAtTime(0.0001, ctx.currentTime + dur);
    osc.connect(gain);
    gain.connect(ctx.destination);
    osc.start();
    osc.stop(ctx.currentTime + dur + 0.01);
  }

  playBlip(pitchHz = 440): void {
    const rate = Math.max(0.8, Math.min(1.25, pitchHz / 440));
    if (!this.playBuffer('blip', 0.16, rate)) {
      this.synthFallback(pitchHz, 0.03, 0.03);
    }
  }

  playBell(): void {
    if (!this.playBuffer('bell', 0.28, 1.0)) {
      this.synthFallback(660, 0.18, 0.06);
    }
  }

  playCardDeal(): void {
    if (!this.playBuffer('card_deal', 0.26, 1.05)) {
      this.synthFallback(520, 0.08, 0.04);
    }
  }

  playScroll(): void {
    if (!this.playBuffer('scroll', 0.24, 1.0)) {
      this.synthFallback(580, 0.09, 0.04);
    }
  }

  playTick(): void {
    if (!this.playBuffer('tick', 0.26, 1.0)) {
      this.synthFallback(720, 0.05, 0.05);
    }
  }

  playDrumroll(): void {
    if (!this.playBuffer('drumroll', 0.3, 0.9)) {
      this.synthFallback(220, 0.25, 0.05);
    }
  }

  playThud(): void {
    if (!this.playBuffer('thud', 0.36, 0.92)) {
      this.synthFallback(140, 0.14, 0.08);
    }
  }

  playStamp(): void {
    if (!this.playBuffer('stamp', 0.42, 0.85)) {
      this.synthFallback(180, 0.2, 0.09);
    }
  }

  playBeanSpill(): void {
    if (!this.playBuffer('bean_spill', 0.3, 1.0)) {
      this.synthFallback(420, 0.14, 0.06);
    }
  }

  playConfettiFanfare(): void {
    if (!this.playBuffer('fanfare', 0.36, 1.0)) {
      this.synthFallback(784, 0.24, 0.07);
    }
  }

  playComedicFail(): void {
    if (!this.playBuffer('fail', 0.36, 0.92)) {
      this.synthFallback(240, 0.28, 0.07);
    }
  }
}

export const tavernAudio = new TavernSoundEngine();
