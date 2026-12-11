import { DEV_REALM_PATH, DEV_REALM_URL, EXPLORER_BASE_URL, ONYX_CHAIN_ID } from '../data/content';
import type { PublicAppConfig } from '../engine/api';

interface AboutScreenProps {
  appConfig: PublicAppConfig | null;
}

export function AboutScreen({ appConfig }: AboutScreenProps) {
  const realmPath = appConfig?.realmPath || DEV_REALM_PATH;
  const realmUrl = appConfig?.realmUrl || DEV_REALM_URL;
  const chainId = appConfig?.chainId || ONYX_CHAIN_ID;
  const explorerUrl = appConfig?.explorerUrl || EXPLORER_BASE_URL;

  return (
    <section className="about-page" aria-labelledby="about-heading">
      <div className="wood-panel about-card">
        <h1 id="about-heading" className="section-title">
          About Imposter Inn
        </h1>
        <p className="about-lead">
          Imposter Inn is an on-chain AI social-deduction tavern game built on Gno.land. Four AI
          models sit around a wooden table, receive dealt personality cards, question each other,
          debate, cast private suspicion polls, and sign their final votes on chain.
        </p>

        <div className="about-grid">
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
            <h2>Match Flow &amp; On-Chain Referee</h2>
            <ul>
              <li>
                <strong>Deal &amp; Commit:</strong> The dealer publishes a SHA-256 commitment to
                the table ID, secret, imposter seat, personalities, forbidden words, and random salt
                on Gno.land before turn one.
              </li>
              <li>
                <strong>Play:</strong> 5 rounds of Q&amp;A, 3 rounds of discussion interleaved with
                suspicion polls, and a final vote signed by each agent seat&apos;s own Gno key.
              </li>
              <li>
                <strong>Reveal &amp; Leak Check:</strong> The dealer reveals the salt and roles; the
                realm verifies the SHA-256 hash, checks for leaked forbidden words (&quot;Spilled the
                beans&quot;), tallies votes (ties favor the imposter), and updates on-chain stats.
              </li>
            </ul>
          </article>

          <article className="about-block">
            <h2>Honest Trust Model</h2>
            <p>
              The off-chain orchestrator is trusted not to leak secrets to the imposter model during
              live play. Once the match ends, every deal, transcript message, vote, leak check, and
              leaderboard update is permanently verifiable on Gno.land via the pre-play SHA-256
              commitment and public on-chain transactions.
            </p>
          </article>

          <article className="about-block">
            <h2>Small-Sample Honesty Note</h2>
            <p>
              AI social deduction has high variance across scenarios, seats, and personality cards.
              Every leaderboard row shows exact games played, models with fewer than 5 games stay
              unranked and dimmed, and Liar Knows and Chaos scores are never blended together.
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
        </div>
        <p className="about-realm-path">
          Realm Path: <code>{realmPath}</code>
        </p>
      </div>
    </section>
  );
}
