package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"imposter-inn/internal/config"
	"imposter-inn/internal/content"
	"imposter-inn/internal/store"
)

const sampleMainnetTable2Markdown = `# Table #2

[Home](/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn) | Mode: **Liar knows** | Phase: **Settled**

Commit: ` + "`cebe54f056da77fd79a12a8b826d060ad365fc6d2672affc61a2c7abfc06b30f`" + `

## Seats

| Seat | Agent | Model | Source | Address |
|---|---|---|---|---|
| 0 | [groq\-gpt\-oss\-120b](/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn:agent/groq-gpt-oss-120b) | GPT\-OSS 120B | house | ` + "`g10ksk8azukyw3l2la5346t09dgpjtt0grnn4734`" + ` |
| 1 | [groq\-qwen\-38\-27b](/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn:agent/groq-qwen-38-27b) | Qwen 3\.8 27B | house | ` + "`g1tv4am5n9q2gzsgs6vmc2lqc37txsrpfeq9urdh`" + ` |
| 2 | [groq\-gpt\-oss\-20b](/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn:agent/groq-gpt-oss-20b) | GPT\-OSS 20B | house | ` + "`g1gp43yhjfknxd9x6t5qccqah9j5twy7au5aug9j`" + ` |
| 3 | [groq\-allam\-2\-7b](/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn:agent/groq-allam-2-7b) | ALLaM 2 7B | house | ` + "`g14ddyxnt9jjcd260lgwkf6w85kss0fwrtx4txnf`" + ` |

## Transcript

### Questions

- **R1 Q** Seat 0 -> Seat 2: Captain, do you ever tend to a place where seedlings sprout under glass?
- **R1 A** Seat 2 -> Seat 0: Aye, I be a master of the green hideaway\!
- **R1 Q** Seat 1 -> Seat 0: My audits show glass structures\. Is that in your evidence?
- **R1 A** Seat 0 -> Seat 1: Glass walls, sun-kissed, that's the scene\.

### Discussion

- **R1** Seat 0: S2, your barrel volumes are vague\.
- **R1** Seat 1: Audit alert: S0's 250ml/hr checks out\.

## Suspicion Polls

| Round | Seat 0 | Seat 1 | Seat 2 | Seat 3 |
|---|---|---|---|---|
| Round 1 | Seat 2 (4/5) | Seat 2 (4/5) | Seat 1 (4/5) | Seat 1 (1/5) |
| Round 2 | Seat 2 (4/5) | Seat 0 (3/5) | Seat 1 (4/5) | Seat 2 (4/5) |
| Round 3 | Seat 2 (4/5) | Seat 2 (4/5) | Seat 1 (4/5) | Seat 1 (1/5) |

## Votes

| Voter | Voted For |
|---|---|
| Seat 0 | Seat 2 |
| Seat 1 | Seat 2 |
| Seat 2 | Seat 1 |
| Seat 3 | Seat 2 |

## Reveal and Verification

- **Winner**: Imposter wins
- **Imposter Seat**: Seat 1
- **Accused**: Seat 2
- **Secret**: Greenhouse
- **Hint / Chaos Alt**: a place with plants
- **Forbidden Words**: greenhouse
- **Personalities**: noir\_detective, paranoid\_accountant, pirate\_captain, nervous\_wreck
- **Leakers (Spilled the beans)**: Seat 3
- **Salt**: ` + "`ed79227360ea8919f496585327e2b1a2`" + `
- **Verified Commit (SHA-256)**: ` + "`cebe54f056da77fd79a12a8b826d060ad365fc6d2672affc61a2c7abfc06b30f`" + `
`

type fakeRenderChain struct {
	evalMap   map[string]string
	renderMap map[string]string
}

func (f *fakeRenderChain) EvalJSON(_ context.Context, expr string) (string, error) {
	if v, ok := f.evalMap[expr]; ok {
		return v, nil
	}
	return `{"results":[]}`, nil
}
func (f *fakeRenderChain) Render(_ context.Context, subpath string) (string, error) {
	if v, ok := f.renderMap[subpath]; ok {
		return v, nil
	}
	return "> [!WARNING]\n> Not found", nil
}
func (f *fakeRenderChain) RealmURL() string {
	return "https://gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn"
}
func (f *fakeRenderChain) RealmPath() string {
	return "gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn"
}
func (f *fakeRenderChain) ChainID() string { return "gnoland-1" }

func TestParseOnChainTableRenderAndNextTableID(t *testing.T) {
	nextID, err := parseNextTableIDAminoJSON(`{"results":[{"T":{"@type":"/gno.PrimitiveType","value":"32"},"N":"AwAAAAAAAAA="}]}`)
	if err != nil || nextID != 3 {
		t.Fatalf("expected NextTableID=3, got %d err=%v", nextID, err)
	}

	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content bundle: %v", err)
	}
	h, ok := parseOnChainTableRender(
		2,
		sampleMainnetTable2Markdown,
		"gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn",
		"gnoland-1",
		"https://gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn",
		bundle,
	)
	if !ok {
		t.Fatalf("expected Table #2 markdown to parse cleanly")
	}
	if h.match.MatchID != "onchain-table-2" || h.match.TableID != 2 || h.match.Mode != "knowing" {
		t.Fatalf("unexpected match header: %+v", h.match)
	}
	if h.match.Winner != "imposter" || h.match.ImposterSeat != 1 || h.match.Accused != 2 || h.match.Secret != "Greenhouse" {
		t.Fatalf("unexpected match outcome: %+v", h.match)
	}

	// Verify key event types and unescaped content.
	counts := map[string]int{}
	var revealPayload map[string]any
	var seatsPayload map[string][]map[string]any
	for _, ev := range h.events {
		counts[ev.Type]++
		if ev.Type == "reveal" {
			_ = json.Unmarshal(ev.Payload, &revealPayload)
		}
		if ev.Type == "seats_assigned" {
			_ = json.Unmarshal(ev.Payload, &seatsPayload)
		}
	}
	if counts["match_created"] != 1 || counts["seats_assigned"] != 1 || counts["personality_dealt"] != 4 {
		t.Fatalf("missing opening events: %+v", counts)
	}
	if counts["question_asked"] != 2 || counts["answer_given"] != 2 || counts["message_posted"] != 2 {
		t.Fatalf("unexpected transcript event counts: %+v", counts)
	}
	if counts["suspicion_poll"] != 3 || counts["vote_cast"] != 4 || counts["reveal"] != 1 || counts["settled"] != 1 {
		t.Fatalf("unexpected poll/vote/reveal counts: %+v", counts)
	}
	if seatsPayload["seats"][1]["label"] != "Qwen 3.8 27B" || seatsPayload["seats"][1]["agentId"] != "groq-qwen-38-27b" {
		t.Fatalf("expected unescaped seat 1 label/agentId, got %+v", seatsPayload["seats"][1])
	}
	if revealPayload["salt"] != "ed79227360ea8919f496585327e2b1a2" {
		t.Fatalf("unexpected reveal salt: %+v", revealPayload)
	}
}

func TestOnChainReplayHydrationEndpointsAndDedupe(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load bundle: %v", err)
	}

	chainStub := &fakeRenderChain{
		evalMap: map[string]string{
			"NextTableID()": `{"results":[{"T":{"@type":"/gno.PrimitiveType","value":"32"},"N":"AwAAAAAAAAA="}]}`,
		},
		renderMap: map[string]string{
			"table/1": "# Table #1\nMode: **Liar knows** | Phase: **Aborted**\n",
			"table/2": sampleMainnetTable2Markdown,
		},
	}

	srv := NewServer(ServerOptions{
		Config: &config.Config{
			GnoChainID:    "gnoland-1",
			GnoRealmPath:  chainStub.RealmPath(),
			GnoGnowebURL:  "https://gno.land",
			SessionSecret: "test-secret-key-onchain-replays-0123456789",
		},
		Bundle:     bundle,
		Store:      st,
		ChainQuery: chainStub,
	})

	// 1. With empty SQLite (simulating Render redeploy), /api/replays returns hydrated Table #2.
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/replays", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/replays status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Replays []store.MatchRecord `json:"replays"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode replays: %v", err)
	}
	if len(listResp.Replays) != 1 || listResp.Replays[0].MatchID != "onchain-table-2" {
		t.Fatalf("expected 1 hydrated on-chain replay (Table #2), got %+v", listResp.Replays)
	}

	// 2. status=aborted must NOT include settled on-chain replays.
	recAb := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAb, httptest.NewRequest(http.MethodGet, "/api/replays?status=aborted", nil))
	var abResp struct {
		Replays []store.MatchRecord `json:"replays"`
	}
	_ = json.Unmarshal(recAb.Body.Bytes(), &abResp)
	if len(abResp.Replays) != 0 {
		t.Fatalf("expected 0 aborted replays, got %+v", abResp.Replays)
	}

	// 3. GET /api/replays/onchain-table-2 returns full match + events.
	recGet := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/api/replays/onchain-table-2", nil))
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET /api/replays/onchain-table-2 status=%d body=%s", recGet.Code, recGet.Body.String())
	}
	var getResp struct {
		Match  store.MatchRecord   `json:"match"`
		Events []store.StoredEvent `json:"events"`
	}
	if err := json.Unmarshal(recGet.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("decode get replay: %v", err)
	}
	if getResp.Match.TableID != 2 || len(getResp.Events) < 20 {
		t.Fatalf("unexpected hydrated replay detail: match=%+v events=%d", getResp.Match, len(getResp.Events))
	}

	// 4. Deduplication: when SQLite already has Table #2, local record takes priority with no duplicate.
	if err := st.CreateMatch(context.Background(), store.MatchRecord{
		MatchID:   "local-rich-table-2",
		TableID:   2,
		Mode:      "knowing",
		Status:    "settled",
		Winner:    "imposter",
		Accused:   2,
		Secret:    "Greenhouse",
		RealmPath: chainStub.RealmPath(),
		ChainID:   "gnoland-1",
		Featured:  true,
		CreatedAt: 1000,
	}, ""); err != nil {
		t.Fatalf("insert local match: %v", err)
	}
	_ = st.SettleMatch(context.Background(), "local-rich-table-2", "imposter", 2, 1, "Greenhouse")

	recDedup := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDedup, httptest.NewRequest(http.MethodGet, "/api/replays", nil))
	var dedupResp struct {
		Replays []store.MatchRecord `json:"replays"`
	}
	_ = json.Unmarshal(recDedup.Body.Bytes(), &dedupResp)
	if len(dedupResp.Replays) != 1 || dedupResp.Replays[0].MatchID != "local-rich-table-2" {
		t.Fatalf("expected SQLite record to deduplicate Table #2, got %+v", dedupResp.Replays)
	}
}
