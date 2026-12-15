import { useEffect, useId, useRef, useState } from 'react';
import { switchHouseProvider } from '../engine/api';
import type { HouseProviderId } from '../engine/types';

interface SettingsModalProps {
  open: boolean;
  houseProvider: HouseProviderId;
  houseProvidersReady: Record<HouseProviderId, boolean>;
  canSwitchHouseProvider: boolean;
  backendConnected: boolean;
  onHouseProviderChanged: (
    next: HouseProviderId,
    readyMap?: Record<HouseProviderId, boolean>,
  ) => void;
  onClose: () => void;
}

/**
 * Native <dialog> settings modal following modern-web-guidance dialog & forms best practices:
 * - Opened via showModal() with native Esc/top-layer/inert handling (no redundant role/aria-modal).
 * - Progressive light-dismiss via closedby="any" + pointer-bounds fallback when unsupported.
 * - Houses the independent House Model Provider switch (Groq <-> OpenRouter) which never affects BYOK seats.
 */
export function SettingsModal({
  open,
  houseProvider,
  houseProvidersReady,
  canSwitchHouseProvider,
  backendConnected,
  onHouseProviderChanged,
  onClose,
}: SettingsModalProps) {
  const dialogRef = useRef<HTMLDialogElement | null>(null);
  const titleId = useId();
  const [adminToken, setAdminToken] = useState('');
  const [switching, setSwitching] = useState(false);
  const [statusMsg, setStatusMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);

  useEffect(() => {
    const dlg = dialogRef.current;
    if (!dlg) return;
    if (open) {
      if (!dlg.open) {
        dlg.showModal();
      }
      setStatusMsg(null);
    } else if (dlg.open) {
      dlg.close();
    }
  }, [open]);

  // Native close event + pointer-bounds fallback for browsers without <dialog closedby="any">
  useEffect(() => {
    const dlg = dialogRef.current;
    if (!dlg) return;

    const handleClose = () => {
      dlg.returnValue = '';
      onClose();
    };
    dlg.addEventListener('close', handleClose);

    if (!('closedBy' in HTMLDialogElement.prototype)) {
      let pressedOutside = false;
      const isOutside = (e: PointerEvent) => {
        const r = dlg.getBoundingClientRect();
        return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
      };
      const onDown = (e: PointerEvent) => {
        pressedOutside = isOutside(e);
      };
      const onUp = (e: PointerEvent) => {
        if (pressedOutside && isOutside(e)) dlg.close();
      };
      dlg.addEventListener('pointerdown', onDown);
      dlg.addEventListener('pointerup', onUp);
      return () => {
        dlg.removeEventListener('close', handleClose);
        dlg.removeEventListener('pointerdown', onDown);
        dlg.removeEventListener('pointerup', onUp);
      };
    }
    return () => {
      dlg.removeEventListener('close', handleClose);
    };
  }, [onClose]);

  const handleSelectHouseProvider = async (target: HouseProviderId) => {
    if (switching || target === houseProvider) return;
    setStatusMsg(null);

    if (!backendConnected) {
      setStatusMsg({
        kind: 'err',
        text: 'Live server API is unreachable. Start the Go server to switch house provider.',
      });
      return;
    }

    setSwitching(true);
    const res = await switchHouseProvider(target, adminToken);
    setSwitching(false);

    if (!res.ok) {
      setStatusMsg({
        kind: 'err',
        text: res.error || 'Could not switch house provider.',
      });
      return;
    }

    onHouseProviderChanged(res.houseProvider ?? target, res.houseProvidersReady);
    setStatusMsg({
      kind: 'ok',
      text: `House models switched to ${target === 'groq' ? 'Groq' : 'OpenRouter'}. Your BYOK seat configs remain untouched.`,
    });
  };

  return (
    <dialog
      ref={dialogRef}
      className="tavern-dialog"
      aria-labelledby={titleId}
      {...({ closedby: 'any' } as Record<string, string>)}
    >
      <div className="dialog-card">
        <header className="dialog-head">
          <h1 id={titleId} className="dialog-title">
            Tavern Settings
          </h1>
          <button
            type="button"
            className="btn-tavern-small"
            onClick={() => dialogRef.current?.close()}
            aria-label="Close settings"
          >
            Close
          </button>
        </header>

        <section className="dialog-section">
          <h2 className="dialog-subtitle">House Model Provider (House Seats Only)</h2>
          <p className="dialog-help">
            Switch the backend provider used for the server&apos;s preselected house models. This
            never alters any BYOK seats or user API keys.
          </p>

          <div className="house-provider-grid" role="radiogroup" aria-label="House model provider">
            <button
              type="button"
              role="radio"
              aria-checked={houseProvider === 'groq'}
              disabled={switching}
              className={`provider-switch-card ${houseProvider === 'groq' ? 'provider-switch-active' : ''}`}
              onClick={() => void handleSelectHouseProvider('groq')}
              autoFocus
            >
              <div className="provider-switch-top">
                <strong>Groq</strong>
                <span className={`ready-pill ${houseProvidersReady.groq ? 'ready-ok' : 'ready-warn'}`}>
                  {houseProvidersReady.groq ? 'Key Ready' : 'Key Not Set'}
                </span>
              </div>
              <span className="provider-switch-desc">
                Default free-tier LPU house models (GPT-OSS 120B, Qwen 3.8 27B, GPT-OSS 20B, ALLaM 2 7B). Requires{' '}
                <code>GROQ_API_KEY</code> on the server.
              </span>
            </button>

            <button
              type="button"
              role="radio"
              aria-checked={houseProvider === 'openrouter'}
              disabled={switching}
              className={`provider-switch-card ${houseProvider === 'openrouter' ? 'provider-switch-active' : ''}`}
              onClick={() => void handleSelectHouseProvider('openrouter')}
            >
              <div className="provider-switch-top">
                <strong>OpenRouter</strong>
                <span className={`ready-pill ${houseProvidersReady.openrouter ? 'ready-ok' : 'ready-warn'}`}>
                  {houseProvidersReady.openrouter ? 'Key Ready' : 'Key Not Set'}
                </span>
              </div>
              <span className="provider-switch-desc">
                Free ($0) long-standing open models (Nemotron 3 Ultra 550B, Nemotron 3.5 Super,
                Lightning, Nano 30B + Free Auto). Limit: 20 RPM, 50 RPD on $0 keys (1,000 RPD with
                $10 lifetime credits). Requires <code>OPENROUTER_API_KEY</code> on the server.
              </span>
            </button>
          </div>

          {backendConnected && !canSwitchHouseProvider && (
            <div className="field-group dialog-admin-field">
              <label htmlFor="settings-admin-token" className="field-label">
                Operator Admin Token (required on remote hosts)
              </label>
              <input
                id="settings-admin-token"
                type="password"
                className="tavern-input"
                value={adminToken}
                onChange={(e) => setAdminToken(e.target.value)}
                placeholder="Paste ADMIN_TOKEN to switch remote house provider"
                autoComplete="off"
                autoCorrect="off"
                spellCheck={false}
              />
            </div>
          )}

          {statusMsg && (
            <div
              className={`dialog-status ${statusMsg.kind === 'ok' ? 'status-ok' : 'status-err'}`}
              role="status"
              aria-live="polite"
            >
              {statusMsg.text}
            </div>
          )}
        </section>

        <section className="dialog-section dialog-security-note">
          <h2 className="dialog-subtitle">BYOK Privacy &amp; Key Safety</h2>
          <p className="dialog-help">
            Sign in with your Gno.land Adena wallet to persist BYOK configurations across refreshes,
            reconnects, and seat switches. Saved API keys are encrypted at rest (AES-256-GCM) tied
            to your authenticated <code>g1</code> address, decrypted only in server memory for your
            match, and never logged, written on-chain, or returned to the browser. Unsaved one-off
            keys remain in memory for a single match only.
          </p>
        </section>
      </div>
    </dialog>
  );
}
