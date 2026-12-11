package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"imposter-inn/internal/chain"
	"imposter-inn/internal/content"
)

const (
	ModeKnowing      = "knowing"
	ModeChaos        = "chaos"
	QuestionRounds   = 5
	DiscussionRounds = 3
	MaxTextRunes     = 200
	MaxThoughtRunes  = 160
	FallbackText     = "..."
)

type MatchRequest struct {
	MatchID      string
	Mode         string // "knowing" | "chaos"
	SeatAgentIDs [4]string
	Detective    bool
	VisitorID    string
	IPHash       string
	Featured     bool
	// Optional deterministic test hooks (zero-valued in normal live play)
	ForcedScenarioID string
	ForcedImposter   int // -1 for random
}

type Event struct {
	Seq     int             `json:"seq"`
	T       int64           `json:"t"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type SeatAssignment struct {
	Idx        int    `json:"idx"`
	AgentID    string `json:"agentId"`
	Label      string `json:"label"`
	Nickname   string `json:"nickname"`
	Mascot     string `json:"mascot"`
	Source     string `json:"source"`
	Tier       string `json:"tier"`
	KeyRole    string `json:"-"`
	Address    string `json:"-"`
	ModelSlug  string `json:"-"`
	MaxTokens  int    `json:"-"`
}

type PublicMessage struct {
	Kind  string `json:"kind"` // "question" | "answer" | "discuss"
	Round int    `json:"round"`
	From  int    `json:"from"`
	To    int    `json:"to"` // -1 for discuss
	Text  string `json:"text"`
}

// SeatView contains ONLY information visible to one seat (never other seats' thoughts, polls, or roles).
type SeatView struct {
	MatchID       string
	Mode          string
	SeatIdx       int
	SeatName      string
	Seats         [4]SeatAssignment
	Personality   content.Personality
	Category      string
	IsImposter    bool // Only true in knowing mode for the imposter; false in chaos mode!
	SecretOrAlt   string
	ImposterHint  string
	Transcript    []PublicMessage
	Round         int
	PendingAsker  int
	PendingPrompt string
}

type AskMove struct {
	Thought string `json:"thought"`
	Target  int    `json:"target"`
	Text    string `json:"text"`
}

type TextMove struct {
	Thought string `json:"thought"`
	Text    string `json:"text"`
}

type PollMove struct {
	Thought    string `json:"thought"`
	Suspect    int    `json:"suspect"`
	Confidence int    `json:"confidence"`
}

type VoteMove struct {
	Thought string `json:"thought"`
	Suspect int    `json:"suspect"`
}

type AgentProvider interface {
	Ask(ctx context.Context, view SeatView, retryHint string) (AskMove, error)
	Answer(ctx context.Context, view SeatView, retryHint string) (TextMove, error)
	Discuss(ctx context.Context, view SeatView, retryHint string) (TextMove, error)
	Poll(ctx context.Context, view SeatView, retryHint string) (PollMove, error)
	Vote(ctx context.Context, view SeatView, retryHint string) (VoteMove, error)
}

// ChainBackend abstracts on-chain referee calls so engine unit tests can run offline with a mock
// while production and Phase 2 E2E run against the live onyx-1 gnoclient.
type ChainBackend interface {
	AddressForRole(role string) (string, error)
	RealmPath() string
	ChainID() string
	TableURL(tableID int) string
	TxExplorerURL(txHash string) string
	CreateTableWithCommit(
		ctx context.Context,
		mode int,
		seatAddrs [4]string,
		agentIDs [4]string,
		modelLabels [4]string,
		sources [4]string,
		buildCommit func(tableID int) string,
	) (int, string, chain.TxResult, error)
	Ask(ctx context.Context, seatRole string, tableID, to int, text string) (chain.TxResult, error)
	Answer(ctx context.Context, seatRole string, tableID int, text string) (chain.TxResult, error)
	Say(ctx context.Context, seatRole string, tableID int, text string) (chain.TxResult, error)
	SubmitPoll(ctx context.Context, seatRole string, tableID, suspect, confidence int) (chain.TxResult, error)
	CastVote(ctx context.Context, seatRole string, tableID, suspect int) (chain.TxResult, error)
	Reveal(ctx context.Context, tableID, imposterSeat int, secret, forbiddenCSV, personalitiesCSV, hintOrAlt, salt string) (chain.TxResult, error)
	AbortStale(ctx context.Context, tableID int) (chain.TxResult, error)
}

type MatchOutcome struct {
	MatchID      string
	TableID      int
	Mode         string
	ImposterSeat int
	Accused      int
	InsidersWin  bool
	Leakers      []int
	Votes        [4]int
	Commit       string
	Salt         string
	TableURL     string
	ExplorerURL  string
	Events       []Event
}

// ComputeCommitment matches realm/imposterinn/helpers.gno byte-for-byte.
func ComputeCommitment(tableID, mode, imposterSeat int, secret, hintOrAlt, forbiddenCSV, personalitiesCSV, salt string) string {
	canonical := fmt.Sprintf("v1|%d|%d|%d|%s|%s|%s|%s|%s",
		tableID, mode, imposterSeat, secret, hintOrAlt, forbiddenCSV, personalitiesCSV, salt)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

func SanitizeText(raw string, maxRunes int) string {
	var b strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(raw) {
		if r < 32 || r == 127 {
			if r == '\n' || r == '\r' || r == '\t' {
				b.WriteRune(' ')
				count++
			}
			continue
		}
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	out := strings.TrimSpace(b.String())
	for len(out) > 800 && utf8.RuneCountInString(out) > 1 {
		_, size := utf8.DecodeLastRuneInString(out)
		out = out[:len(out)-size]
	}
	return out
}

func ModeToInt(mode string) int {
	if mode == ModeChaos {
		return 1
	}
	return 0
}

func ModeFromInt(m int) string {
	if m == 1 {
		return ModeChaos
	}
	return ModeKnowing
}

func FormatIntList(xs []int) string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = strconv.Itoa(x)
	}
	return strings.Join(out, ",")
}
