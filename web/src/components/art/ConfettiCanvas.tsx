import { useEffect, useRef } from 'react';

interface ConfettiCanvasProps {
  active: boolean;
  insidersWin: boolean;
}

interface Particle {
  x: number;
  y: number;
  vx: number;
  vy: number;
  size: number;
  color: string;
  life: number;
}

const INSIDER_COLORS = ['#f7c454', '#5cf2b8', '#fff0a6', '#e08b26', '#84d9ff'];
const IMPOSTER_COLORS = ['#ff5a52', '#f7c454', '#c978ff', '#ff9b42', '#fff0a6'];

export function ConfettiCanvas({ active, insidersWin }: ConfettiCanvasProps) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null);

  useEffect(() => {
    if (!active) return;
    // Respect prefers-reduced-motion: do not run continuous canvas bursts
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      return;
    }

    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const resize = () => {
      canvas.width = canvas.clientWidth || 640;
      canvas.height = canvas.clientHeight || 420;
    };
    resize();

    const palette = insidersWin ? INSIDER_COLORS : IMPOSTER_COLORS;
    const particles: Particle[] = [];
    for (let i = 0; i < 90; i++) {
      particles.push({
        x: Math.random() * canvas.width,
        y: -10 - Math.random() * canvas.height * 0.45,
        vx: (Math.random() - 0.5) * 3.4,
        vy: 1.8 + Math.random() * 3.6,
        size: 5 + Math.floor(Math.random() * 5),
        color: palette[i % palette.length],
        life: 160 + Math.floor(Math.random() * 120),
      });
    }

    let rafId = 0;
    let paused = false;

    const handleVis = () => {
      paused = document.hidden;
    };
    document.addEventListener('visibilitychange', handleVis);

    const tick = () => {
      if (!paused) {
        ctx.clearRect(0, 0, canvas.width, canvas.height);
        let alive = 0;
        for (const p of particles) {
          if (p.life <= 0) continue;
          alive++;
          p.x += p.vx;
          p.y += p.vy;
          p.vy += 0.035;
          p.life--;
          ctx.fillStyle = p.color;
          ctx.fillRect(Math.round(p.x), Math.round(p.y), p.size, p.size);
        }
        if (alive === 0) return;
      }
      rafId = window.requestAnimationFrame(tick);
    };

    rafId = window.requestAnimationFrame(tick);
    return () => {
      window.cancelAnimationFrame(rafId);
      document.removeEventListener('visibilitychange', handleVis);
      ctx.clearRect(0, 0, canvas.width, canvas.height);
    };
  }, [active, insidersWin]);

  if (!active) return null;
  return <canvas ref={canvasRef} className="confetti-canvas" aria-hidden="true" />;
}
