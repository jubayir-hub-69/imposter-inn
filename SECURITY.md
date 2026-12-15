# Security Policy

## Supported Versions

Security updates are applied to the active `main` branch and the live production deployment.

| Version / Branch | Supported |
| --- | --- |
| `main` (current production) | Yes |
| Older commits / forks | No |

---

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities, exposed secrets, or exploitable flaws.

Instead, report vulnerabilities privately through GitHub Security Advisories:

- **Private Advisory Form:** https://github.com/jubayir-hub-69/imposter-inn/security/advisories/new

When submitting a report, please include:

1. A clear description of the vulnerability and its potential impact.
2. Step-by-step reproduction steps or a minimal proof of concept.
3. The affected file path, API endpoint, or Gno realm function.
4. Any suggested mitigation or fix (optional).

### Response Targets

- **Initial acknowledgment:** within 48 hours.
- **Triage and severity assessment:** within 5 business days.
- **Fix and disclosure:** coordinated privately until a patch is deployed to `main`.

---

## Security Architecture and Controls

Imposter Inn is designed with defense-in-depth across the Gno.land referee realm, Go orchestrator backend, and React web client:

### 1. Secrets Hygiene and Key Redaction
- `.env` files, private keys, and mnemonics are strictly gitignored and never committed.
- `scripts/secret_scan.sh` runs in both the local Git pre-commit hook and GitHub Actions CI on every push and pull request.
- API keys, session tokens, and mnemonics are automatically redacted from server logs, availability checks, and error responses.

### 2. BYOK and Gno.land Adena Wallet Security
- Persistent BYOK profiles are bound to an authenticated Gno.land `g1` address verified via server-issued challenge nonces and Adena ADR-036 wallet signatures (address claims alone are never trusted).
- Saved BYOK API keys are encrypted at rest with **AES-256-GCM** using a server-side encryption key, decrypted only in server memory for active requests, wiped immediately after use, and never logged, written on-chain, or returned to the browser.
- Unsaved one-off BYOK keys are held in memory only for the duration of a single match or connection test.
- Availability caching hashes key material with SHA-256 in memory rather than storing plaintext keys.

### 3. On-Chain Referee Integrity (Gno.land)
- Pre-play SHA-256 commitment locks the imposter seat, secret word, hint/alternate word, forbidden words, dealt personalities, and random salt before turn one.
- `Ask`, `Answer`, `Say`, `SubmitPoll`, and `CastVote` enforce direct EOA calls (`cur.Previous().IsUserCall()`), matching seat signer addresses, strict phase/turn ordering, bounds checks, and UTF-8 rune limits.
- Forbidden-word leak detection and vote tallying execute deterministically on-chain at `Reveal`.

### 4. Web, Session, and API Hardening
- Strict HTTP response headers: `Content-Security-Policy` (`script-src 'self'`, `object-src 'none'`, `frame-ancestors 'none'`), `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`, and HSTS on HTTPS.
- Strict `ALLOWED_ORIGIN` CORS validation (no wildcard origin on mutating endpoints).
- `HttpOnly`, `SameSite=Lax`, `Secure` (on HTTPS) 128-bit session cookies rotated on match creation and wallet sign-in.
- Plain-text React rendering throughout (zero `dangerouslySetInnerHTML`).
- Per-IP and per-visitor rate limiting across match creation, seat availability checks, BYOK endpoints, and authentication flows.

### 5. Admin Isolation and Cost Controls
- Administrative actions (`/admin/status`, `/admin/kill-switch`, `/admin/seed-match`, remote house-provider switching) require constant-time `ADMIN_TOKEN` verification.
- Pre-deal availability checks block matches before spending on-chain GNOT or consuming visitor hourly limits when an agent is out of credit, auth-rejected, or unavailable.
- Server-enforced per-match LLM call caps, output token caps, wall-clock timeouts, concurrency limits, hourly/daily match caps, USD budget caps, and an instant kill switch protect against abuse and spend overrun.

---

## Scope

### In Scope
- `cmd/`, `internal/`, and `web/` application code in this repository
- `realm/imposterinn/` Gno.land smart contract code
- Authentication, session handling, BYOK encryption, CORS/CSP headers, and rate limits

### Out of Scope
- Vulnerabilities or outages in upstream third-party LLM providers (Groq, OpenRouter, OpenAI, Anthropic, xAI, Google Gemini, DeepSeek)
- Upstream Gno.land node/RPC network outages or third-party browser extension vulnerabilities
- Denial-of-service testing against the live hosted demo instance (please test locally)
