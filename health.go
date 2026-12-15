package main

import (
	"runtime/debug"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

// The library acknowledges what it can't read and says so only in its log, so whatever Google sends in a
// new form is gone without a word. This file counts those lines (never what is in them) and reports the
// counts, so My Phone can tell the person that something changed.

// The library's fixed words for what it dropped. TestTheLibrarysWordsForWhatItDrops drives the library
// itself, so an update that rewords them fails there instead of silently counting nothing.
const (
	saysUndecodable = "Failed to decode incoming RPC message"
	saysWrongType   = "Unexpected data type in GET_UPDATES event"
	saysUnknown     = "Got unknown event type"
)

const (
	healthEvery = 30 * time.Minute
	// After something went wrong the counts go out this soon, with what else goes wrong meanwhile.
	healthSoon = time.Minute
)

// health counts what came by itself since the last report. Answers to requests are counted in them.
type health struct {
	mu         sync.Mutex
	items      int // conversations and messages that came, readable or not
	withoutID  int
	undecoded  int
	unknown    int
	old        int
	lastItem   time.Time
	soon       bool // a report is already on its way
	reportSoon func()
}

// Run is called by the logger for each line it writes; only the fixed words are looked at.
func (h *health) Run(_ *zerolog.Event, _ zerolog.Level, message string) {
	switch message {
	case saysUndecodable, saysWrongType:
		h.count(func() { h.items++; h.undecoded++ }, true)
	case saysUnknown:
		h.count(func() { h.unknown++ }, true)
	}
}

func (h *health) item(hasID, old bool) {
	h.count(func() {
		h.items++
		h.lastItem = time.Now()
		if !hasID {
			h.withoutID++
		}
		if old {
			h.old++
		}
	}, !hasID)
}

func (h *health) count(add func(), wrong bool) {
	h.mu.Lock()
	add()
	tell := wrong && !h.soon && h.reportSoon != nil
	h.soon = h.soon || tell
	h.mu.Unlock()
	if tell {
		h.reportSoon()
	}
}

// report sends the counts and starts again from zero.
func (h *health) report() {
	h.mu.Lock()
	fields := map[string]any{
		"items": h.items, "withoutId": h.withoutID, "undecoded": h.undecoded, "unknown": h.unknown, "old": h.old,
	}
	if !h.lastItem.IsZero() {
		fields["lastItemSeconds"] = int64(time.Since(h.lastItem).Seconds())
	}
	h.items, h.withoutID, h.undecoded, h.unknown, h.old, h.soon = 0, 0, 0, 0, 0, false
	h.mu.Unlock()
	event("health", fields)
}

// watchHealth reports every half hour, and soon after something could not be read, until the helper stops.
func (b *bridge) watchHealth() {
	ticker := time.NewTicker(healthEvery)
	defer ticker.Stop()
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-ticker.C:
			b.linkMu.Lock()
			up := b.link.up
			b.linkMu.Unlock()
			if up {
				b.health.report()
			}
		}
	}
}

// libraryVersion is the libgm this helper was built with.
func libraryVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "go.mau.fi/mautrix-gmessages" {
				return dep.Version
			}
		}
	}
	return ""
}
