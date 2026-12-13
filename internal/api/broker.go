package api

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"imposter-inn/internal/engine"
)

const maxSSESubscribersPerMatch = 500

var errTooManySubscribers = errors.New("too many concurrent SSE subscribers for match")

type activeMatch struct {
	mu               sync.Mutex
	matchID          string
	mode             string
	detective        bool
	creatorVisitorID string
	cancel           context.CancelFunc
	revealed         bool
	done             bool
	status           string // "running" | "settled" | "aborted"
	events           []engine.Event
	subs             map[chan engine.Event]struct{}
}

type matchHub struct {
	mu      sync.RWMutex
	matches map[string]*activeMatch
}

func newMatchHub() *matchHub {
	return &matchHub{
		matches: make(map[string]*activeMatch),
	}
}

func (h *matchHub) activeCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	cnt := 0
	for _, m := range h.matches {
		m.mu.Lock()
		if !m.done {
			cnt++
		}
		m.mu.Unlock()
	}
	return cnt
}

func (h *matchHub) register(matchID, mode string, detective bool, creatorVisitorID string, cancel context.CancelFunc) *activeMatch {
	m := &activeMatch{
		matchID:          matchID,
		mode:             mode,
		detective:        detective,
		creatorVisitorID: creatorVisitorID,
		cancel:           cancel,
		status:           "running",
		subs:             make(map[chan engine.Event]struct{}),
	}
	h.mu.Lock()
	h.matches[matchID] = m
	h.mu.Unlock()
	return m
}

// tryRegister atomically enforces maxConcurrent under h.mu so concurrent match creation
// requests cannot race past MaxConcurrentMatches.
func (h *matchHub) tryRegister(maxConcurrent int, matchID, mode string, detective bool, creatorVisitorID string, cancel context.CancelFunc) *activeMatch {
	h.mu.Lock()
	defer h.mu.Unlock()

	if maxConcurrent > 0 {
		active := 0
		for _, existing := range h.matches {
			existing.mu.Lock()
			if !existing.done {
				active++
			}
			existing.mu.Unlock()
		}
		if active >= maxConcurrent {
			return nil
		}
	}

	m := &activeMatch{
		matchID:          matchID,
		mode:             mode,
		detective:        detective,
		creatorVisitorID: creatorVisitorID,
		cancel:           cancel,
		status:           "running",
		subs:             make(map[chan engine.Event]struct{}),
	}
	h.matches[matchID] = m
	return m
}

func (h *matchHub) cancelAll() {
	h.mu.RLock()
	list := make([]*activeMatch, 0, len(h.matches))
	for _, m := range h.matches {
		list = append(list, m)
	}
	h.mu.RUnlock()

	for _, m := range list {
		if m.cancel != nil {
			m.cancel()
		}
	}
}

func (h *matchHub) get(matchID string) *activeMatch {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.matches[matchID]
}

func (h *matchHub) remove(matchID string) {
	h.mu.Lock()
	delete(h.matches, matchID)
	h.mu.Unlock()
}

func isSpoilerEvent(evType string) bool {
	return evType == "roles" || evType == "thought"
}

// publish appends ev to the active match and notifies all subscribers,
// enforcing Detective mode spoiler withholding until "reveal" arrives (Section 10).
func (m *activeMatch) publish(ev engine.Event) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.events = append(m.events, ev)

	// If Detective mode is active and reveal just arrived, flush previously withheld spoilers first!
	if m.detective && !m.revealed && ev.Type == "reveal" {
		m.revealed = true
		for _, prev := range m.events[:len(m.events)-1] {
			if isSpoilerEvent(prev.Type) {
				m.broadcastLocked(prev)
			}
		}
		m.broadcastLocked(ev)
		return
	}

	if m.detective && !m.revealed && isSpoilerEvent(ev.Type) {
		return
	}
	m.broadcastLocked(ev)
}

func (m *activeMatch) broadcastLocked(ev engine.Event) {
	for ch := range m.subs {
		select {
		case ch <- ev:
		default:
			// Drop if subscriber buffer is saturated; client can resume via Last-Event-ID.
		}
	}
}

func (m *activeMatch) ensureAbortedEvent(reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done {
		return
	}
	for _, ev := range m.events {
		if ev.Type == "aborted" {
			return
		}
	}
	raw, err := json.Marshal(map[string]any{"reason": reason})
	if err != nil {
		return
	}
	nextSeq := len(m.events) + 1
	if len(m.events) > 0 && m.events[len(m.events)-1].Seq >= nextSeq {
		nextSeq = m.events[len(m.events)-1].Seq + 1
	}
	ev := engine.Event{
		Seq:     nextSeq,
		T:       0,
		Type:    "aborted",
		Payload: raw,
	}
	m.events = append(m.events, ev)
	m.broadcastLocked(ev)
}

func (m *activeMatch) finish(status string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done {
		return
	}
	m.done = true
	m.status = status
	for ch := range m.subs {
		close(ch)
		delete(m.subs, ch)
	}
}

// subscribe returns all visible events with seq > afterSeq and (if still running) a live channel.
func (m *activeMatch) subscribe(afterSeq int) (backlog []engine.Event, ch chan engine.Event, done bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	hideSpoilers := m.detective && !m.revealed
	for _, ev := range m.events {
		if ev.Seq <= afterSeq {
			continue
		}
		if hideSpoilers && isSpoilerEvent(ev.Type) {
			continue
		}
		backlog = append(backlog, ev)
	}
	if m.done {
		return backlog, nil, true, nil
	}
	if len(m.subs) >= maxSSESubscribersPerMatch {
		return nil, nil, false, errTooManySubscribers
	}
	ch = make(chan engine.Event, 256)
	m.subs[ch] = struct{}{}
	return backlog, ch, false, nil
}

func (m *activeMatch) unsubscribe(ch chan engine.Event) {
	if ch == nil {
		return
	}
	m.mu.Lock()
	if _, ok := m.subs[ch]; ok {
		delete(m.subs, ch)
		close(ch)
	}
	m.mu.Unlock()
}

func (m *activeMatch) visibleSnapshot() (status string, events []engine.Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	hideSpoilers := m.detective && !m.revealed
	out := make([]engine.Event, 0, len(m.events))
	for _, ev := range m.events {
		if hideSpoilers && isSpoilerEvent(ev.Type) {
			continue
		}
		out = append(out, ev)
	}
	return m.status, out
}
