import { useEffect, useState } from 'react';
import type { ExpressionState, MascotId } from '../../engine/types';

interface MascotSpriteProps {
  mascot: MascotId;
  expression?: ExpressionState;
  isTalking?: boolean;
  size?: number;
  className?: string;
}

interface FaceAnchor {
  eyeY: number;
  mouthY: number;
  eyeColor: string;
  skinColor: string;
  mouthColor: string;
}

const ANCHORS: Record<MascotId, FaceAnchor> = {
  barkeep_bot: { eyeY: 28, mouthY: 37, eyeColor: '#5cf2e6', skinColor: '#c98842', mouthColor: '#2a1a10' },
  hooded_cat: { eyeY: 29, mouthY: 37, eyeColor: '#ffd447', skinColor: '#f2dec2', mouthColor: '#3a2220' },
  goggles_tinker: { eyeY: 28, mouthY: 38, eyeColor: '#1f2d38', skinColor: '#f3c39b', mouthColor: '#5c281c' },
  lantern_owl: { eyeY: 28, mouthY: 36, eyeColor: '#1e1610', skinColor: '#f7e5c4', mouthColor: '#e08b26' },
  sleepy_mage: { eyeY: 31, mouthY: 39, eyeColor: '#1b1d36', skinColor: '#eac09d', mouthColor: '#3a221c' },
  bearded_dwarf: { eyeY: 27, mouthY: 36, eyeColor: '#1f1612', skinColor: '#f0b88f', mouthColor: '#5a261a' },
  pirate_fox: { eyeY: 29, mouthY: 37, eyeColor: '#1a1a1a', skinColor: '#e8782c', mouthColor: '#2d1810' },
  hooded_bard: { eyeY: 29, mouthY: 38, eyeColor: '#1f261c', skinColor: '#f6c8a4', mouthColor: '#662b2b' },
};

function MascotBase({ mascot }: { mascot: MascotId }) {
  switch (mascot) {
    case 'barkeep_bot':
      return (
        <g>
          {/* Steam pipe & bowler hat */}
          <rect x="44" y="6" width="4" height="10" fill="#8f5a2b" />
          <rect x="43" y="4" width="6" height="3" fill="#b87b44" />
          <rect x="18" y="8" width="28" height="10" fill="#3a2c24" />
          <rect x="14" y="16" width="36" height="4" fill="#261c17" />
          <rect x="20" y="14" width="24" height="2" fill="#e0a44c" />
          {/* Brass automaton head */}
          <rect x="16" y="20" width="32" height="24" fill="#c98842" />
          <rect x="18" y="22" width="28" height="20" fill="#dca058" />
          <rect x="13" y="27" width="3" height="8" fill="#8f5a2b" />
          <rect x="48" y="27" width="3" height="8" fill="#8f5a2b" />
          {/* Rivets */}
          <rect x="18" y="22" width="2" height="2" fill="#8f5a2b" />
          <rect x="44" y="22" width="2" height="2" fill="#8f5a2b" />
          {/* Shoulders & red bow tie */}
          <rect x="12" y="44" width="40" height="16" fill="#4f3526" />
          <rect x="24" y="44" width="16" height="16" fill="#f2e6cf" />
          <rect x="24" y="46" width="6" height="5" fill="#c93b2b" />
          <rect x="34" y="46" width="6" height="5" fill="#c93b2b" />
          <rect x="30" y="47" width="4" height="3" fill="#8f2116" />
          {/* Chest lantern dial */}
          <rect x="29" y="53" width="6" height="5" fill="#f7c454" />
        </g>
      );

    case 'hooded_cat':
      return (
        <g>
          {/* Cat ears poking above indigo hood */}
          <rect x="16" y="8" width="8" height="10" fill="#3b2f5c" />
          <rect x="18" y="10" width="4" height="6" fill="#e89b9b" />
          <rect x="40" y="8" width="8" height="10" fill="#3b2f5c" />
          <rect x="42" y="10" width="4" height="6" fill="#e89b9b" />
          {/* Hood */}
          <rect x="12" y="16" width="40" height="30" fill="#3b2f5c" />
          <rect x="14" y="18" width="36" height="26" fill="#291f42" />
          {/* Cat face */}
          <rect x="18" y="22" width="28" height="20" fill="#5e556e" />
          <rect x="22" y="32" width="20" height="10" fill="#f2dec2" />
          {/* Whiskers */}
          <rect x="14" y="34" width="6" height="2" fill="#f2dec2" />
          <rect x="14" y="38" width="6" height="2" fill="#f2dec2" />
          <rect x="44" y="34" width="6" height="2" fill="#f2dec2" />
          <rect x="44" y="38" width="6" height="2" fill="#f2dec2" />
          {/* Cloak & gold clasp */}
          <rect x="10" y="45" width="44" height="15" fill="#3b2f5c" />
          <rect x="28" y="46" width="8" height="6" fill="#f2b830" />
          <rect x="30" y="48" width="4" height="2" fill="#fff0a6" />
        </g>
      );

    case 'goggles_tinker':
      return (
        <g>
          {/* Wild auburn tinker hair */}
          <rect x="12" y="10" width="40" height="14" fill="#9c3f24" />
          <rect x="10" y="16" width="6" height="14" fill="#9c3f24" />
          <rect x="48" y="16" width="6" height="14" fill="#9c3f24" />
          <rect x="18" y="7" width="10" height="5" fill="#b85030" />
          <rect x="36" y="8" width="10" height="5" fill="#b85030" />
          {/* Face */}
          <rect x="16" y="20" width="32" height="24" fill="#f3c39b" />
          {/* Oversized brass goggles strap + rims */}
          <rect x="12" y="25" width="40" height="4" fill="#5e3a1c" />
          <rect x="16" y="23" width="14" height="11" fill="#c98c32" />
          <rect x="34" y="23" width="14" height="11" fill="#c98c32" />
          <rect x="18" y="25" width="10" height="7" fill="#c7f0f7" />
          <rect x="36" y="25" width="10" height="7" fill="#c7f0f7" />
          {/* Leather workshop apron */}
          <rect x="12" y="44" width="40" height="16" fill="#3d5c5c" />
          <rect x="20" y="46" width="24" height="14" fill="#7a4b2a" />
          <rect x="22" y="48" width="4" height="4" fill="#e0a846" />
          <rect x="38" y="48" width="4" height="4" fill="#e0a846" />
        </g>
      );

    case 'lantern_owl':
      return (
        <g>
          {/* Scholar mortarboard cap */}
          <rect x="10" y="10" width="44" height="4" fill="#232c3d" />
          <rect x="18" y="14" width="28" height="6" fill="#2f3b52" />
          <rect x="48" y="14" width="3" height="10" fill="#f2bc42" />
          {/* Owl head & feathered tufts */}
          <rect x="15" y="18" width="6" height="6" fill="#8f5d32" />
          <rect x="43" y="18" width="6" height="6" fill="#8f5d32" />
          <rect x="16" y="20" width="32" height="24" fill="#a8703d" />
          {/* Cream facial disc */}
          <rect x="19" y="23" width="12" height="12" fill="#f7e5c4" />
          <rect x="33" y="23" width="12" height="12" fill="#f7e5c4" />
          <rect x="24" y="31" width="16" height="10" fill="#f7e5c4" />
          {/* Warm amber scarf & feathers */}
          <rect x="12" y="44" width="40" height="16" fill="#7a4d28" />
          <rect x="16" y="44" width="32" height="6" fill="#d97b29" />
          <rect x="38" y="48" width="7" height="11" fill="#f09a3e" />
        </g>
      );

    case 'sleepy_mage':
      return (
        <g>
          {/* Crooked starry wizard hat */}
          <rect x="26" y="2" width="10" height="6" fill="#1e2d5e" />
          <rect x="22" y="8" width="18" height="6" fill="#1e2d5e" />
          <rect x="18" y="14" width="28" height="7" fill="#263973" />
          <rect x="10" y="20" width="44" height="4" fill="#18244a" />
          {/* Stars on hat */}
          <rect x="28" y="10" width="3" height="3" fill="#ffd95c" />
          <rect x="37" y="15" width="3" height="3" fill="#ffd95c" />
          <rect x="21" y="16" width="2" height="2" fill="#ffd95c" />
          {/* Face & silver moon-beard */}
          <rect x="18" y="24" width="28" height="18" fill="#eac09d" />
          <rect x="16" y="36" width="32" height="16" fill="#d8e2eb" />
          <rect x="22" y="50" width="20" height="6" fill="#eef5fa" />
          {/* Teal wizard robe */}
          <rect x="10" y="46" width="44" height="14" fill="#1c646d" />
          <rect x="22" y="46" width="20" height="10" fill="#eef5fa" />
        </g>
      );

    case 'bearded_dwarf':
      return (
        <g>
          {/* Steel hearthside half-helm */}
          <rect x="16" y="9" width="32" height="12" fill="#63707d" />
          <rect x="14" y="18" width="36" height="5" fill="#465059" />
          <rect x="29" y="9" width="6" height="14" fill="#c98842" />
          <rect x="18" y="19" width="3" height="3" fill="#e0a846" />
          <rect x="43" y="19" width="3" height="3" fill="#e0a846" />
          {/* Face */}
          <rect x="17" y="23" width="30" height="14" fill="#f0b88f" />
          {/* Bushy eyebrows */}
          <rect x="20" y="24" width="9" height="3" fill="#8f3b1b" />
          <rect x="35" y="24" width="9" height="3" fill="#8f3b1b" />
          {/* Braided auburn beard with brass beads */}
          <rect x="14" y="34" width="36" height="16" fill="#9e421e" />
          <rect x="18" y="48" width="28" height="8" fill="#853516" />
          <rect x="20" y="50" width="4" height="4" fill="#e0a846" />
          <rect x="40" y="50" width="4" height="4" fill="#e0a846" />
          {/* Tunic shoulders */}
          <rect x="10" y="46" width="10" height="14" fill="#4f3322" />
          <rect x="44" y="46" width="10" height="14" fill="#4f3322" />
          <rect x="20" y="56" width="24" height="4" fill="#4f3322" />
        </g>
      );

    case 'pirate_fox':
      return (
        <g>
          {/* Tricorn pirate hat with white plume */}
          <rect x="42" y="4" width="8" height="10" fill="#f2ede0" />
          <rect x="14" y="10" width="36" height="10" fill="#1e2230" />
          <rect x="10" y="16" width="44" height="5" fill="#141721" />
          <rect x="16" y="17" width="32" height="2" fill="#e0a838" />
          {/* Fox ears & bright rust fur */}
          <rect x="14" y="18" width="7" height="8" fill="#d9621c" />
          <rect x="43" y="18" width="7" height="8" fill="#d9621c" />
          <rect x="16" y="21" width="32" height="23" fill="#e8782c" />
          {/* Cream fox cheeks & muzzle */}
          <rect x="16" y="33" width="32" height="11" fill="#faebd7" />
          <rect x="29" y="32" width="6" height="4" fill="#231610" />
          {/* Gold hoop earring */}
          <rect x="48" y="31" width="4" height="5" fill="#f2bc38" />
          <rect x="49" y="32" width="2" height="3" fill="#23160f" />
          {/* Coat & crimson neckerchief */}
          <rect x="10" y="44" width="44" height="16" fill="#22324d" />
          <rect x="20" y="44" width="24" height="7" fill="#bd2b2b" />
          <rect x="28" y="51" width="8" height="6" fill="#bd2b2b" />
        </g>
      );

    case 'hooded_bard':
      return (
        <g>
          {/* Emerald minstrel cap + crimson feather */}
          <rect x="42" y="4" width="6" height="12" fill="#d93838" />
          <rect x="45" y="2" width="4" height="6" fill="#f26b5e" />
          <rect x="16" y="10" width="30" height="10" fill="#1f6b47" />
          <rect x="14" y="18" width="36" height="4" fill="#144a31" />
          <rect x="18" y="18" width="28" height="2" fill="#e8ba46" />
          {/* Face & hair */}
          <rect x="14" y="22" width="5" height="14" fill="#61371f" />
          <rect x="45" y="22" width="5" height="14" fill="#61371f" />
          <rect x="18" y="22" width="28" height="22" fill="#f6c8a4" />
          {/* Rosy cheeks */}
          <rect x="20" y="34" width="4" height="2" fill="#eb8a8a" />
          <rect x="40" y="34" width="4" height="2" fill="#eb8a8a" />
          {/* Forest cloak & leather lute strap */}
          <rect x="10" y="44" width="44" height="16" fill="#1f6b47" />
          <rect x="18" y="44" width="6" height="16" fill="#8f5326" />
          <rect x="24" y="50" width="6" height="10" fill="#8f5326" />
          <rect x="32" y="46" width="12" height="5" fill="#f0dfb8" />
        </g>
      );
  }
}

function ExpressionOverlay({
  mascot,
  expression,
  blinking,
  talkOpen,
}: {
  mascot: MascotId;
  expression: ExpressionState;
  blinking: boolean;
  talkOpen: boolean;
}) {
  const { eyeY, mouthY, eyeColor, mouthColor } = ANCHORS[mascot];
  const leftX = 21;
  const rightX = 37;

  return (
    <g>
      {/* EYES */}
      {expression === 'victorious' ? (
        <g>
          {/* Happy crescent pixel eyes */}
          <rect x={leftX} y={eyeY + 1} width="2" height="2" fill={eyeColor} />
          <rect x={leftX + 2} y={eyeY - 1} width="4" height="2" fill={eyeColor} />
          <rect x={leftX + 6} y={eyeY + 1} width="2" height="2" fill={eyeColor} />
          <rect x={rightX} y={eyeY + 1} width="2" height="2" fill={eyeColor} />
          <rect x={rightX + 2} y={eyeY - 1} width="4" height="2" fill={eyeColor} />
          <rect x={rightX + 6} y={eyeY + 1} width="2" height="2" fill={eyeColor} />
          {/* Victory sparkles */}
          <rect x="7" y="14" width="3" height="3" fill="#ffe169" />
          <rect x="54" y="18" width="3" height="3" fill="#ffe169" />
        </g>
      ) : expression === 'caught' ? (
        <g>
          {/* Shocked wide white eyes with pinpoint pupils */}
          <rect x={leftX - 1} y={eyeY - 2} width="8" height="7" fill="#ffffff" />
          <rect x={rightX - 1} y={eyeY - 2} width="8" height="7" fill="#ffffff" />
          <rect x={leftX + 2} y={eyeY + 1} width="2" height="2" fill="#1a1210" />
          <rect x={rightX + 2} y={eyeY + 1} width="2" height="2" fill="#1a1210" />
          {/* Shock exclamation marks */}
          <rect x="6" y="16" width="3" height="9" fill="#ff4d4d" />
          <rect x="6" y="27" width="3" height="3" fill="#ff4d4d" />
          <rect x="55" y="16" width="3" height="9" fill="#ff4d4d" />
          <rect x="55" y="27" width="3" height="3" fill="#ff4d4d" />
        </g>
      ) : blinking ? (
        <g>
          <rect x={leftX} y={eyeY + 2} width="7" height="2" fill={eyeColor} />
          <rect x={rightX} y={eyeY + 2} width="7" height="2" fill={eyeColor} />
        </g>
      ) : expression === 'suspicious' ? (
        <g>
          {/* Narrowed side-eye glancing right */}
          <rect x={leftX} y={eyeY} width="7" height="4" fill="#ffffff" />
          <rect x={rightX} y={eyeY} width="7" height="4" fill="#ffffff" />
          <rect x={leftX + 4} y={eyeY + 1} width="3" height="3" fill={eyeColor} />
          <rect x={rightX + 4} y={eyeY + 1} width="3" height="3" fill={eyeColor} />
          <rect x={leftX - 1} y={eyeY - 2} width="8" height="2" fill="#2a1a10" />
          <rect x={rightX - 1} y={eyeY - 2} width="8" height="2" fill="#2a1a10" />
        </g>
      ) : expression === 'smug' ? (
        <g>
          {/* Half-lidded confident eyes */}
          <rect x={leftX} y={eyeY + 1} width="7" height="4" fill="#ffffff" />
          <rect x={rightX} y={eyeY + 1} width="7" height="4" fill="#ffffff" />
          <rect x={leftX + 2} y={eyeY + 2} width="3" height="3" fill={eyeColor} />
          <rect x={rightX + 2} y={eyeY + 2} width="3" height="3" fill={eyeColor} />
          <rect x={leftX} y={eyeY} width="7" height="2" fill="#3a2418" />
          <rect x={rightX} y={eyeY} width="7" height="2" fill="#3a2418" />
        </g>
      ) : expression === 'thinking' ? (
        <g>
          {/* Glancing up */}
          <rect x={leftX} y={eyeY - 1} width="7" height="5" fill="#ffffff" />
          <rect x={rightX} y={eyeY - 1} width="7" height="5" fill="#ffffff" />
          <rect x={leftX + 2} y={eyeY - 1} width="3" height="3" fill={eyeColor} />
          <rect x={rightX + 2} y={eyeY - 1} width="3" height="3" fill={eyeColor} />
        </g>
      ) : (
        <g>
          {/* Neutral / talking / sweating alert eyes */}
          <rect x={leftX} y={eyeY - 1} width="7" height="5" fill="#ffffff" />
          <rect x={rightX} y={eyeY - 1} width="7" height="5" fill="#ffffff" />
          <rect x={leftX + 2} y={eyeY} width="3" height="4" fill={eyeColor} />
          <rect x={rightX + 2} y={eyeY} width="3" height="4" fill={eyeColor} />
          <rect x={leftX + 2} y={eyeY} width="1" height="1" fill="#ffffff" />
          <rect x={rightX + 2} y={eyeY} width="1" height="1" fill="#ffffff" />
        </g>
      )}

      {/* SWEAT DROP for sweating */}
      {expression === 'sweating' && (
        <g>
          <rect x="47" y="21" width="3" height="3" fill="#63d9ff" />
          <rect x="46" y="24" width="5" height="4" fill="#32b8f5" />
          <rect x="47" y="28" width="3" height="2" fill="#32b8f5" />
          <rect x="47" y="24" width="1" height="2" fill="#d9f7ff" />
        </g>
      )}

      {/* MOUTH */}
      {expression === 'caught' ? (
        <rect x="29" y={mouthY - 1} width="6" height="6" fill={mouthColor} />
      ) : expression === 'victorious' ? (
        <g>
          <rect x="26" y={mouthY} width="12" height="4" fill={mouthColor} />
          <rect x="28" y={mouthY} width="8" height="2" fill="#ffffff" />
        </g>
      ) : expression === 'smug' ? (
        <g>
          <rect x="27" y={mouthY + 1} width="8" height="2" fill={mouthColor} />
          <rect x="35" y={mouthY - 1} width="3" height="2" fill={mouthColor} />
        </g>
      ) : expression === 'sweating' ? (
        <g>
          <rect x="26" y={mouthY + 1} width="3" height="2" fill={mouthColor} />
          <rect x="29" y={mouthY} width="3" height="2" fill={mouthColor} />
          <rect x="32" y={mouthY + 1} width="3" height="2" fill={mouthColor} />
          <rect x="35" y={mouthY} width="3" height="2" fill={mouthColor} />
        </g>
      ) : expression === 'talking' && talkOpen ? (
        <g>
          <rect x="27" y={mouthY - 1} width="10" height="5" fill={mouthColor} />
          <rect x="29" y={mouthY + 2} width="6" height="2" fill="#d65c5c" />
        </g>
      ) : mascot === 'lantern_owl' ? (
        <g>
          {/* Owl beak */}
          <rect x="29" y={mouthY - 1} width="6" height="3" fill="#e08b26" />
          <rect x="30" y={mouthY + 2} width="4" height="2" fill="#c77014" />
        </g>
      ) : (
        <rect x="28" y={mouthY + 1} width="8" height="2" fill={mouthColor} />
      )}
    </g>
  );
}

export function MascotSprite({
  mascot,
  expression = 'neutral',
  isTalking = false,
  size = 84,
  className = '',
}: MascotSpriteProps) {
  const [blinking, setBlinking] = useState(false);
  const [talkOpen, setTalkOpen] = useState(false);

  // Subtle random idle blink loop (pauses automatically when caught/victorious)
  useEffect(() => {
    if (expression === 'caught' || expression === 'victorious') {
      setBlinking(false);
      return;
    }
    let timerId = 0;
    let closeId = 0;
    const schedule = () => {
      const delay = 2200 + Math.floor(Math.random() * 2800);
      timerId = window.setTimeout(() => {
        setBlinking(true);
        closeId = window.setTimeout(() => {
          setBlinking(false);
          schedule();
        }, 140);
      }, delay);
    };
    schedule();
    return () => {
      window.clearTimeout(timerId);
      window.clearTimeout(closeId);
    };
  }, [expression]);

  // Talking mouth flap synced while typewriter is speaking
  useEffect(() => {
    if (!isTalking && expression !== 'talking') {
      setTalkOpen(false);
      return;
    }
    const id = window.setInterval(() => {
      setTalkOpen((prev) => !prev);
    }, 135);
    return () => window.clearInterval(id);
  }, [isTalking, expression]);

  const effectiveExpr: ExpressionState = isTalking ? 'talking' : expression;

  // Animate wrapper DIV (not SVG element directly) per rendering-animate-svg-wrapper
  return (
    <div
      className={`mascot-wrap mascot-expr-${effectiveExpr} ${className}`}
      style={{ width: size, height: size }}
      aria-hidden="true"
    >
      <svg
        viewBox="0 0 64 64"
        width={size}
        height={size}
        shapeRendering="crispEdges"
        className="mascot-svg"
      >
        <MascotBase mascot={mascot} />
        <ExpressionOverlay
          mascot={mascot}
          expression={effectiveExpr}
          blinking={blinking}
          talkOpen={talkOpen}
        />
      </svg>
    </div>
  );
}
