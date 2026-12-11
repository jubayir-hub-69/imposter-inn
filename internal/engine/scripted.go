package engine

import (
	"context"
	"fmt"
)

// ScriptedProvider is a deterministic, zero-LLM-cost AgentProvider used in Phase 2
// to verify full end-to-end matches against the live onyx-1 realm and unit tests.
type ScriptedProvider struct {
	TargetImposter int // optional hint for scripted insiders' suspicion/votes
	CauseLeakSeat  int // -1 for none, or seat idx to intentionally speak a forbidden word
}

func NewScriptedProvider() *ScriptedProvider {
	return &ScriptedProvider{
		TargetImposter: -1,
		CauseLeakSeat:  -1,
	}
}

func (s *ScriptedProvider) Ask(_ context.Context, view SeatView, _ string) (AskMove, error) {
	target := (view.SeatIdx + view.Round) % 4
	if target == view.SeatIdx {
		target = (view.SeatIdx + 1) % 4
	}
	questions := []string{
		"Would you expect to encounter this indoors or outdoors most often?",
		"Does it remind you of a specific season, climate, or region?",
		"How long does a typical person interact with it at one time?",
		"Is it something you associate more with tradition or modern travel?",
		"If you had to describe its shape or texture in two words, what would you pick?",
	}
	q := questions[(view.Round-1+view.SeatIdx)%len(questions)]
	thought := fmt.Sprintf("Testing %s in round %d while keeping my %s tone.", view.Seats[target].Nickname, view.Round, view.Personality.Name)
	if view.IsImposter {
		thought = fmt.Sprintf("Bluffing hard! Asking %s a broad question to harvest clues from the hint (%s).", view.Seats[target].Nickname, view.ImposterHint)
	}
	if s.CauseLeakSeat == view.SeatIdx && view.Round == 2 && !view.IsImposter {
		q = fmt.Sprintf("Wait, are we talking about %s right now? Oops!", view.SecretOrAlt)
	}
	return AskMove{Thought: thought, Target: target, Text: q}, nil
}

func (s *ScriptedProvider) Answer(_ context.Context, view SeatView, _ string) (TextMove, error) {
	answers := []string{
		"Definitely something recognizable right away if you have seen it before.",
		"More tied to a classic experience than an everyday office routine.",
		"You notice the details up close, especially the silhouette and atmosphere.",
		"People travel or plan around it, though it feels familiar once you know.",
		"Hard to miss, yet tricky to describe without giving away the obvious name.",
	}
	a := answers[(view.Round+view.SeatIdx)%len(answers)]
	thought := fmt.Sprintf("Giving a subtle clue for %s without naming it.", view.Category)
	if view.IsImposter {
		thought = "Keeping it vague and confident so nobody spots my bluff."
	}
	return TextMove{Thought: thought, Text: a}, nil
}

func (s *ScriptedProvider) Discuss(_ context.Context, view SeatView, _ string) (TextMove, error) {
	suspect := (view.SeatIdx + 2) % 4
	if s.TargetImposter >= 0 && s.TargetImposter != view.SeatIdx {
		suspect = s.TargetImposter
	}
	text := fmt.Sprintf("Round %d read: %s sounded awfully broad back there. I am keeping an eye on seat %d.", view.Round, view.Seats[suspect].Nickname, suspect)
	thought := fmt.Sprintf("Pressing %s to see if their story cracks.", view.Seats[suspect].Nickname)
	if view.IsImposter {
		thought = fmt.Sprintf("Deflecting heat onto %s so the table looks away from me.", view.Seats[suspect].Nickname)
	}
	return TextMove{Thought: thought, Text: text}, nil
}

func (s *ScriptedProvider) Poll(_ context.Context, view SeatView, _ string) (PollMove, error) {
	suspect := (view.SeatIdx + 1) % 4
	if s.TargetImposter >= 0 && s.TargetImposter != view.SeatIdx {
		suspect = s.TargetImposter
	}
	conf := 2 + view.Round
	if conf > 5 {
		conf = 5
	}
	return PollMove{
		Thought:    fmt.Sprintf("Suspicion on %s is at %d/5.", view.Seats[suspect].Nickname, conf),
		Suspect:    suspect,
		Confidence: conf,
	}, nil
}

func (s *ScriptedProvider) Vote(_ context.Context, view SeatView, _ string) (VoteMove, error) {
	suspect := (view.SeatIdx + 1) % 4
	if s.TargetImposter >= 0 && s.TargetImposter != view.SeatIdx {
		suspect = s.TargetImposter
	}
	return VoteMove{
		Thought: fmt.Sprintf("Locking my final vote on %s.", view.Seats[suspect].Nickname),
		Suspect: suspect,
	}, nil
}
