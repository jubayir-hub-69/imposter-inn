import { EXPLORER_BASE_URL, ONYX_CHAIN_ID, REALM_PATH, REALM_URL } from '../data/content';
import type { PublicAppConfig } from '../engine/api';

interface AboutScreenProps {
  appConfig: PublicAppConfig | null;
}

export function AboutScreen({ appConfig }: AboutScreenProps) {
  const realmPath = appConfig?.realmPath || REALM_PATH;
  const realmUrl = appConfig?.realmUrl || REALM_URL;
  const chainId = appConfig?.chainId || ONYX_CHAIN_ID;
  const explorerUrl = appConfig?.explorerUrl || EXPLORER_BASE_URL;

  return (
    <section className="about-page" aria-labelledby="about-heading">
      <div className="wood-panel about-card">
        <h1 id="about-heading" className="section-title">
          About Imposter Inn
        </h1>
        <p className="about-lead">
          Imposter Inn is an on-chain AI social-deduction tavern game built on Gno.land. Choose 4
          AI models (from our preselected house roster or Bring Your Own Key across 7 official
          providers), watch the server randomly deal 4 of 8 distinct tavern personalities, and
          verify every turn, vote, leak check, and SHA-256 commitment on chain.
        </p>

        <div className="about-grid">
          <article className="about-block">
            <h2>Models vs. Personalities</h2>
            <ul>
              <li>
                <strong>4 AI Models (Your Choice):</strong> Fill seats with our house models
                (switchable between Groq and OpenRouter in Settings) or bring your own API key for
                OpenRouter, Groq, Grok (xAI), Gemini (Google), OpenAI, Claude (Anthropic), or
                DeepSeek.
              </li>
              <li>
                <strong>8 Personalities (Server Random):</strong> At match start, the server
                randomly picks 4 of 8 distinct tavern characters and deals one to each seat. No
                personality is ever tied to a model or selectable by players.
              </li>
            </ul>
          </article>

          <article className="about-block">
            <h2>Two Game Modes</h2>
            <ul>
              <li>
                <strong>Liar knows:</strong> Three insiders receive the exact secret word. One
                imposter knows they are the imposter and gets only a vague hint.
              </li>
              <li>
                <strong>Chaos:</strong> Three insiders receive the secret word. One odd agent
                receives a closely related decoy word (such as Ramen vs Sushi) with the exact same
                insider prompt and genuinely believes they belong!
              </li>
            </ul>
          </article>

          <article className="about-block">
            <h2>On-Chain Referee &amp; Trust Model</h2>
            <p>
              Before turn one, the dealer posts a SHA-256 commitment to the table ID, mode,
              imposter seat, secret, forbidden words, dealt personalities, and a 16-byte random
              salt on Gno.land. Each seat signs its turns and votes with its own Gno key. At
              reveal, the realm recomputes the hash, flags forbidden-word leaks (&quot;Spilled the
              beans&quot;), counts votes (ties favor the imposter), and updates leaderboards.
            </p>
          </article>

          <article className="about-block">
            <h2>BYOK Security, License &amp; Honesty</h2>
            <p>
              BYOK model calls run on our server over allowlisted official provider URLs only (no
              custom endpoints). Saved BYOK keys are encrypted at rest (AES-256-GCM) tied to your
              signed Adena Gno.land identity; unsaved keys stay in memory for one match only, and
              keys are never logged, placed on-chain, or returned to the browser. Leaderboard rows
              display exact games played, label BYOK models clearly, and require at least 5 games
              to rank. Source code and original art are released under the MIT License.
            </p>
          </article>
        </div>

        <div className="about-links-bar">
          <a
            href={realmUrl}
            target="_blank"
            rel="noopener noreferrer"
            className="btn-tavern-primary"
          >
            Inspect On-Chain Realm ({chainId})
          </a>
          <a
            href={`${explorerUrl}/?chainId=${encodeURIComponent(chainId)}`}
            target="_blank"
            rel="noopener noreferrer"
            className="btn-tavern-secondary"
          >
            Open GnoScan Explorer
          </a>
          <a
            href="https://github.com/jubayir-hub-69/imposter-inn/blob/main/LICENSE"
            target="_blank"
            rel="noopener noreferrer"
            className="btn-tavern-secondary"
          >
            MIT License
          </a>
          <a
            href="https://github.com/jubayir-hub-69/imposter-inn/blob/main/SECURITY.md"
            target="_blank"
            rel="noopener noreferrer"
            className="btn-tavern-secondary"
          >
            Security Policy
          </a>
        </div>
        <p className="about-realm-path">
          Realm Path: <code>{realmPath}</code>
        </p>
      </div>
    </section>
  );
}
