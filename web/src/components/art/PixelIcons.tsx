export function MaskIcon({ size = 18 }: { size?: number }) {
  return (
    <svg viewBox="0 0 16 16" width={size} height={size} shapeRendering="crispEdges" aria-hidden="true">
      <rect x="1" y="4" width="14" height="8" fill="#a82020" />
      <rect x="2" y="3" width="12" height="10" fill="#d93232" />
      <rect x="3" y="6" width="4" height="3" fill="#1a0e0e" />
      <rect x="9" y="6" width="4" height="3" fill="#1a0e0e" />
      <rect x="4" y="7" width="2" height="1" fill="#ffe484" />
      <rect x="10" y="7" width="2" height="1" fill="#ffe484" />
      <rect x="6" y="10" width="4" height="2" fill="#701313" />
    </svg>
  );
}

export function ScrollIcon({ size = 26 }: { size?: number }) {
  return (
    <svg viewBox="0 0 20 20" width={size} height={size} shapeRendering="crispEdges" aria-hidden="true">
      <rect x="3" y="2" width="14" height="4" fill="#c7954c" />
      <rect x="2" y="3" width="16" height="2" fill="#e6ba73" />
      <rect x="4" y="6" width="12" height="8" fill="#faecc8" />
      <rect x="6" y="8" width="8" height="1" fill="#6b4b2a" />
      <rect x="6" y="10" width="6" height="1" fill="#6b4b2a" />
      <rect x="6" y="12" width="7" height="1" fill="#6b4b2a" />
      <rect x="3" y="14" width="14" height="4" fill="#c7954c" />
      <rect x="2" y="15" width="16" height="2" fill="#e6ba73" />
    </svg>
  );
}

export function BeanIcon({ size = 20 }: { size?: number }) {
  return (
    <svg viewBox="0 0 16 16" width={size} height={size} shapeRendering="crispEdges" aria-hidden="true">
      <rect x="4" y="3" width="8" height="10" fill="#7a3e1c" />
      <rect x="3" y="5" width="10" height="6" fill="#9c5328" />
      <rect x="6" y="5" width="2" height="6" fill="#4a220c" />
      <rect x="5" y="4" width="2" height="2" fill="#c97b49" />
    </svg>
  );
}

export function PointingHandIcon({
  size = 20,
  direction = 'right',
}: {
  size?: number;
  direction?: 'left' | 'right';
}) {
  return (
    <svg
      viewBox="0 0 16 16"
      width={size}
      height={size}
      shapeRendering="crispEdges"
      style={direction === 'left' ? { transform: 'scaleX(-1)' } : undefined}
      aria-hidden="true"
    >
      <rect x="2" y="6" width="6" height="6" fill="#f2c499" />
      <rect x="8" y="6" width="7" height="3" fill="#f7d3b0" />
      <rect x="8" y="9" width="4" height="3" fill="#d9a173" />
      <rect x="1" y="6" width="2" height="6" fill="#8f542e" />
    </svg>
  );
}

export function ChainBadgeIcon({ size = 16 }: { size?: number }) {
  return (
    <svg viewBox="0 0 16 16" width={size} height={size} shapeRendering="crispEdges" aria-hidden="true">
      <rect x="2" y="5" width="6" height="6" fill="#f2bc42" />
      <rect x="3" y="6" width="4" height="4" fill="#23160f" />
      <rect x="8" y="5" width="6" height="6" fill="#5cf2b8" />
      <rect x="9" y="6" width="4" height="4" fill="#23160f" />
      <rect x="6" y="7" width="4" height="2" fill="#fff0a6" />
    </svg>
  );
}

export function SoundToggleIcon({ muted, size = 16 }: { muted: boolean; size?: number }) {
  return (
    <svg viewBox="0 0 16 16" width={size} height={size} shapeRendering="crispEdges" aria-hidden="true">
      <rect x="2" y="6" width="3" height="4" fill="currentColor" />
      <rect x="5" y="4" width="2" height="8" fill="currentColor" />
      <rect x="7" y="3" width="2" height="10" fill="currentColor" />
      {muted ? (
        <g>
          <rect x="11" y="5" width="2" height="2" fill="#e85848" />
          <rect x="13" y="7" width="2" height="2" fill="#e85848" />
          <rect x="11" y="9" width="2" height="2" fill="#e85848" />
          <rect x="13" y="5" width="2" height="2" fill="#e85848" />
          <rect x="11" y="7" width="2" height="2" fill="#e85848" />
          <rect x="13" y="9" width="2" height="2" fill="#e85848" />
        </g>
      ) : (
        <g>
          <rect x="11" y="6" width="1" height="4" fill="#f7c454" />
          <rect x="13" y="4" width="1" height="8" fill="#f7c454" />
        </g>
      )}
    </svg>
  );
}

export function TavernLanternSvg({ size = 34 }: { size?: number }) {
  return (
    <svg viewBox="0 0 24 32" width={size} height={Math.round((size * 32) / 24)} shapeRendering="crispEdges" aria-hidden="true">
      <rect x="11" y="0" width="2" height="5" fill="#5e4124" />
      <rect x="8" y="5" width="8" height="3" fill="#4a2e16" />
      <rect x="5" y="8" width="14" height="3" fill="#6b4420" />
      <rect x="7" y="11" width="10" height="12" fill="#f7c454" />
      <rect x="9" y="13" width="6" height="8" fill="#fff5be" />
      <rect x="6" y="11" width="2" height="12" fill="#4a2e16" />
      <rect x="16" y="11" width="2" height="12" fill="#4a2e16" />
      <rect x="5" y="23" width="14" height="3" fill="#6b4420" />
      <rect x="9" y="26" width="6" height="3" fill="#4a2e16" />
    </svg>
  );
}
