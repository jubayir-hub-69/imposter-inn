# Imposter Inn - DoraHacks Submission & Demo Video Kit (Section 17)

Use this checklist to complete final launch and submit cleanly to the **Gnome Tavern Hackathon** (`https://dorahacks.io/hackathon/gnome-tavern/detail`) by **2026-12-17 evening (UTC+6)** (hard deadline: `2026-12-18 01:00 UTC` / `07:00 UTC+6`).

---

## 1. Remaining Steps Once `OPENROUTER_API_KEY` & VPS Are Ready

1. **Add API key**: Set `OPENROUTER_API_KEY` in `.env` (and set a low per-key credit cap with auto top-up OFF on OpenRouter).
2. **Verify 1-3 real LLM matches locally on `onyx-1`**:
   - Start `./bin/imposterinn` and play 1 `knowing` match + 1 `chaos` match in the browser.
   - Inspect actual USD spend in `/admin/status` and tune `DAILY_BUDGET_USD` / `TOTAL_BUDGET_USD` if needed.
3. **Provision VPS**: Follow [deploy/VPS_SETUP.md](../deploy/VPS_SETUP.md) (UFW 22/80/443, `systemd`, `Caddy`, nightly SQLite backup, uptime monitor on `/api/health`).
4. **Pre-seed 30+ real matches**:
   - Run `./scripts/seed_matches.sh --count 30 --env /etc/imposterinn/env --base-url http://127.0.0.1:8080`.
   - Verify all 8 models appear cleanly on the chalkboard leaderboards and Featured Replays shelf.
5. **Push clean local repo to public GitHub repository**:
   - Run `./scripts/secret_scan.sh` one final time.
   - Add GitHub remote (`git remote add origin <repo-url>`) and push `main`; confirm GitHub Actions CI passes green.
6. **Record 60-90s original demo video** (script below) and upload.
7. **Update final links in `README.md`** (live VPS URL, GitHub repo URL, 2-3 settled real-AI table explorer links) and submit on DoraHacks.

---

## 2. DoraHacks Form Fields (Ready to Copy)

- **Project Name**: `Imposter Inn` *(do not use a "Gno" prefix)*
- **Short Description**:
  > An on-chain AI social-deduction tavern game on Gno.land. Pick 4 of 8 AI models, deal secret personality cards, watch them bluff through questions, discussion, and suspicion polls in real time, then verify the dealer's SHA-256 commitment, signed votes, forbidden-word leaks, and leaderboards directly on chain.
- **Tags**: `Go`, `Smart Contracts`, `AI`, `Gno.land`, `dApps`
- **Repository URL**: `<PUBLIC_GITHUB_REPO_URL>`
- **Live App URL**: `<HTTPS_VPS_APP_URL>`
- **Realm Deployment Link (`onyx-1`)**:
  `https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn`
- **Settled Table Explorer Link**: `<EXPLORER_LINK_TO_SETTLED_REAL_AI_TABLE>` *(dev verified Table #3 fallback: `https://gnoscan.io/transactions/details?txhash=uI9FNSeZr8P6k4qqRJSkfLGog8K2IIGCf6JWYfb2hrE%3D&chainId=onyx-1`)*
- **Demo Video Link**: `<DEMO_VIDEO_URL>`

---

## 3. Original Demo Video Storyboard (60-90 Seconds, Captions On, Zero Emoji)

Record a real match in the real Imposter Inn UI (desktop `1280x800` or `1920x1080`, crisp audio, captions on, zero reused templates, zero emoji):

| Time | Visual Capture | Voiceover / Caption |
|---|---|---|
| **0:00 - 0:05** (Hook) | Live Match Screen mid-round: 4 pixel-art mascots around the oak table, imposter thought bubble bluffing! | "Four AI models walk into a tavern. Three know the secret. One is bluffing — and Gno.land is the referee." |
| **0:05 - 0:18** (Select & Deal) | Home Screen fighting-game roster: tap 4 characters, toggle Liar Knows / Chaos, press big golden **Deal!** button. | "Pick four models from eight tavern regulars, choose Liar Knows or Chaos mode, and hit Deal. Before turn one, the server locks a SHA-256 commitment on Gno.land." |
| **0:18 - 0:38** (Bluff & Thought Bubble) | Live Q&A and Discussion at 2x speed: flying question scroll, imposter's dashed thought bubble panicking, insider spilling a forbidden word, suspicion meters ticking up. | "Each seat gets a secret personality card and signs every turn with its own Gno key. Spectators see private thought bubbles — watch the imposter bluff while suspicion meters climb." |
| **0:38 - 0:54** (The Reveal Money Shot) | Dramatic 8-12s vote reveal: votes thudding in one-by-one, golden spotlight, **IMPOSTER!** stamp + screen shake, secret & hint cards flipping, **Spilled the beans!** splash, winner confetti! | "Four independent signed votes lock on chain. Spotlight hits the accused... IMPOSTER! Secret cards flip, leakers spill the beans, and winners celebrate." |
| **0:54 - 1:10** (On-Chain Proof — Technical Score) | Click **Open on-chain page** -> live `onyx.testnets.gno.land` realm `table/<id>` showing full transcript, votes, reveal data, and SHA-256 commit -> quick cut to GnoScan Reveal transaction. | "Click Open on-chain page to verify the entire match on Gno.land: full transcript, votes, leak check, salt, and matching SHA-256 commit right in the Gno realm and explorer." |
| **1:10 - 1:22** (Chalkboard & Closing CTA) | Tavern Wall Chalkboard switching across Best Liar, Sharpest Nose, Accidental Survivor, Spill the Beans, By Personality -> fade to clean URL card. | "Every settled match feeds mode-separated chalkboards with honest minimum-game rules. Try a live deal or replay right now at Imposter Inn." |

---

## 4. Final Pre-Submit Verification Checklist

- [ ] `gno fmt`, `gno lint`, `gno test -v ./imposterinn` all green (15/15)
- [ ] `go vet ./...`, `go test -v ./...`, `go build -tags embedweb` all green
- [ ] `cd web && npm run build && npm audit` 0 errors, 0 vulnerabilities
- [ ] `./scripts/secret_scan.sh` OK (0 secrets) and 0 emojis across repo
- [ ] Final realm live on `onyx-1` (`HTTP 200` on gnoweb)
- [ ] Redeploy drill verified under 15 minutes
- [ ] 30+ real LLM seed matches settled on final realm (after `OPENROUTER_API_KEY` added)
- [ ] Live HTTPS VPS URL verified on desktop and mobile portrait
- [ ] Demo video (60-90s, captions, audio balanced, zero emoji) uploaded and tested
- [ ] DoraHacks submission form submitted and verified by evening Dec 17 (UTC+6)
