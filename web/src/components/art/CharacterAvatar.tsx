import { avatarForPersonality, personalityByIdOrFallback } from '../../data/content';
import type { ExpressionState } from '../../engine/types';

interface CharacterAvatarProps {
  personalityId?: string;
  avatarUrl?: string;
  name?: string;
  expression?: ExpressionState;
  isTalking?: boolean;
  faceDown?: boolean;
  size?: number;
  className?: string;
}

/**
 * Renders one of the 8 cohesive Nano Banana 16-bit pixel-art personality portraits
 * inside an ornate tavern medallion with GPU-composited expression animations and pixel overlays.
 */
export function CharacterAvatar({
  personalityId,
  avatarUrl,
  name,
  expression = 'neutral',
  isTalking = false,
  faceDown = false,
  size = 86,
  className = '',
}: CharacterAvatarProps) {
  const effectiveExpr: ExpressionState = isTalking ? 'talking' : expression;
  const meta = personalityByIdOrFallback(personalityId);
  const src = faceDown
    ? '/assets/card-back.webp'
    : avatarUrl || avatarForPersonality(personalityId);
  const altText = faceDown
    ? 'Face-down personality card'
    : name || meta.name;

  return (
    <div
      className={`char-avatar-frame char-expr-${effectiveExpr} ${faceDown ? 'char-facedown' : ''} ${className}`}
      style={{
        ['--char-size' as string]: `${size}px`,
        ['--char-accent' as string]: meta.accentColor,
      }}
    >
      <div className="char-avatar-motion">
        <img
          src={src}
          alt={altText}
          width={size}
          height={size}
          decoding="async"
          className="char-avatar-img"
        />
      </div>

      {/* Expression pixel-art overlays (animated via GPU transforms/opacity) */}
      {!faceDown && effectiveExpr === 'talking' && (
        <span className="char-fx char-fx-talking" aria-hidden="true">
          <i />
          <i />
          <i />
        </span>
      )}

      {!faceDown && effectiveExpr === 'thinking' && (
        <span className="char-fx char-fx-thinking" aria-hidden="true">
          <i />
          <i />
          <i />
        </span>
      )}

      {!faceDown && effectiveExpr === 'sweating' && (
        <span className="char-fx char-fx-sweat" aria-hidden="true">
          <svg viewBox="0 0 16 16" width="18" height="18" shapeRendering="crispEdges">
            <rect x="7" y="1" width="2" height="3" fill="#8ce8ff" />
            <rect x="5" y="4" width="6" height="4" fill="#32b8f5" />
            <rect x="4" y="8" width="8" height="4" fill="#1e9ad6" />
            <rect x="6" y="12" width="4" height="2" fill="#1e9ad6" />
            <rect x="6" y="5" width="2" height="3" fill="#dcf8ff" />
          </svg>
        </span>
      )}

      {!faceDown && effectiveExpr === 'caught' && (
        <span className="char-fx char-fx-caught" aria-hidden="true">
          <svg viewBox="0 0 20 20" width="22" height="22" shapeRendering="crispEdges">
            <rect x="8" y="2" width="4" height="10" fill="#ff4545" />
            <rect x="8" y="14" width="4" height="4" fill="#ff4545" />
            <rect x="9" y="3" width="2" height="8" fill="#ffd9d9" />
          </svg>
        </span>
      )}

      {!faceDown && effectiveExpr === 'victorious' && (
        <span className="char-fx char-fx-victory" aria-hidden="true">
          <svg viewBox="0 0 24 24" width="24" height="24" shapeRendering="crispEdges">
            <rect x="4" y="2" width="2" height="6" fill="#ffe169" />
            <rect x="2" y="4" width="6" height="2" fill="#ffe169" />
            <rect x="18" y="4" width="2" height="6" fill="#fff3b0" />
            <rect x="16" y="6" width="6" height="2" fill="#fff3b0" />
          </svg>
        </span>
      )}

      {!faceDown && effectiveExpr === 'suspicious' && (
        <span className="char-fx char-fx-suspicious" aria-hidden="true" />
      )}
    </div>
  );
}
