package main

import (
	"context"
	"errors"
	"net/url"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

// Google delivers new messages to one client at a time, and says with alerts when this one starts or
// stops being it. This file follows those alerts, takes the connection back when it was lost to a
// timeout, and turns everything known about the connection into one state for My Phone.

type inactivity int

const (
	isActive  inactivity = iota
	timedOut             // Google stopped delivering by itself: taken back at once
	takenOver            // Google Messages for web opened somewhere else: the person may be using it
)

type link struct {
	up         bool // "connected" was reported, so later changes are worth reporting
	retrying   bool // the stream to Google is down
	phoneDown  bool
	inactive   inactivity
	tries      int    // tries to become active again since it was lost
	said       string // the last state reported
	generation int    // counts changes of activity, so an older try to become active stops
	streak     int    // take-overs in a row soon after we took it back
	activeAt   time.Time
	tookBackAt time.Time
	quickAt    time.Time
	session    string // the session Google last called active
	rebuilding bool   // the phone is building its message database again: its answers may be incomplete
}

func (l *link) state() string {
	switch {
	case l.inactive == takenOver:
		return "otherSessionActive"
	case l.retrying, l.inactive == timedOut && l.tries > 1:
		// The first try to become active again usually works: not worth a word.
		return "retrying"
	case l.phoneDown:
		return "phoneNotResponding"
	}
	return "connected"
}

const (
	// A take-over this soon after becoming active is most likely our own earlier session being replaced.
	ownReplacement = 30 * time.Second
	// A take-over within this time of taking it back means someone is using the other one.
	takeoverWindow = 10 * time.Minute
	takeoverWait   = 5 * time.Minute
	maxTakeover    = 30 * time.Minute
	firstTry       = 5 * time.Second
)

var reactivateWaits = []time.Duration{10 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute}

// changeLink changes what is known about the connection, and tells My Phone when that changes its state.
// The report goes out under the lock, so two changes can't be reported in the wrong order.
func (b *bridge) changeLink(change func(l *link)) {
	b.linkMu.Lock()
	defer b.linkMu.Unlock()
	change(&b.link)
	if state := b.link.state(); b.link.up && state != b.link.said {
		b.link.said = state
		event("state", map[string]any{"state": state})
	}
}

// connected reports a new connection, and anything already wrong with it.
func (b *bridge) connected() {
	b.changeLink(func(l *link) {
		event("connected", map[string]any{"version": Version, "library": libraryVersion()})
		l.up = true
		l.said = "connected"
	})
}

// ended stops reporting states: what follows is a new connection or none.
func (b *bridge) ended() {
	b.changeLink(func(l *link) {
		generation := l.generation + 1
		*l = link{generation: generation}
	})
}

// resync asks My Phone to look for what it missed. The reason is a fixed word.
func resync(reason string) {
	event("resync", map[string]any{"reason": reason})
}

func (b *bridge) onAlert(alert gmproto.AlertType) {
	switch alert {
	case gmproto.AlertType_BROWSER_ACTIVE:
		session := b.sessionID()
		missed := false
		b.changeLink(func(l *link) {
			// Also after a new session of our own: the old one may have had messages on their way.
			missed = l.inactive != isActive || (l.session != "" && l.session != session)
			l.inactive = isActive
			l.tries = 0
			l.generation++
			l.session = session
			l.activeAt = time.Now()
		})
		if missed {
			resync("active")
		}
	case gmproto.AlertType_BROWSER_INACTIVE:
		wait := firstTry
		b.changeLink(func(l *link) {
			now := time.Now()
			if now.Sub(l.activeAt) < ownReplacement && now.Sub(l.quickAt) > takeoverWindow {
				l.quickAt = now
				l.inactive = timedOut
				return
			}
			if now.Sub(l.tookBackAt) < takeoverWindow {
				l.streak++
			} else {
				l.streak = 0
			}
			l.inactive = takenOver
			wait = min(takeoverWait<<min(l.streak, 4), maxTakeover)
		})
		b.reactivate(wait)
	case gmproto.AlertType_BROWSER_INACTIVE_FROM_TIMEOUT, gmproto.AlertType_BROWSER_INACTIVE_FROM_INACTIVITY:
		b.lostActivity()
	case gmproto.AlertType_PUSH_THROTTLE_ENDED:
		// The phone does not send again what it held back.
		resync("throttle")
	case gmproto.AlertType_MOBILE_DATABASE_SYNC_STARTED:
		b.changeLink(func(l *link) { l.rebuilding = true })
	case gmproto.AlertType_MOBILE_DATABASE_SYNC_COMPLETE:
		b.changeLink(func(l *link) { l.rebuilding = false })
		resync("rebuilt")
	}
}

// lostActivity takes the connection back soon: Google stopped delivering, and nobody else asked for it.
func (b *bridge) lostActivity() {
	b.changeLink(func(l *link) {
		if l.inactive == isActive {
			l.inactive = timedOut
		}
	})
	b.reactivate(firstTry)
}

// reactivate asks Google to deliver here again after a wait, then again at growing waits, until Google
// says it does or something newer happened.
func (b *bridge) reactivate(wait time.Duration) {
	var generation int
	b.changeLink(func(l *link) {
		l.generation++
		l.tries = 0
		generation = l.generation
	})
	go func() {
		for try := 0; ; try++ {
			select {
			case <-b.ctx.Done():
				return
			case <-time.After(wait):
			}
			current := false
			b.changeLink(func(l *link) {
				current = l.generation == generation && l.inactive != isActive
				if current {
					l.tries++
					l.tookBackAt = time.Now()
				}
			})
			if !current {
				return
			}
			if err := b.activate(b.ctx); err != nil {
				progress("could not become active")
			}
			wait = reactivateWaits[min(try, len(reactivateWaits)-1)]
		}
	}()
}

// checkActive asks again when Google has not said this client is active a while after connecting: the
// library warns when its own request may have been lost.
func (b *bridge) checkActive(wait time.Duration) {
	since := time.Now()
	select {
	case <-b.ctx.Done():
		return
	case <-time.After(wait):
	}
	b.linkMu.Lock()
	silent := b.link.activeAt.Before(since) && b.link.inactive == isActive && !b.link.phoneDown
	b.linkMu.Unlock()
	if silent {
		_ = b.activate(b.ctx)
	}
}

func (b *bridge) setActive(ctx context.Context) error {
	cli := b.current()
	if cli == nil {
		return errors.New("not connected")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return cli.SetActiveSession(ctx)
}

func (b *bridge) sessionID() string {
	if cli := b.current(); cli != nil {
		return cli.CurrentSessionID()
	}
	return ""
}

// useHere is the person's own choice to have Google Messages on this PC, also when it is open elsewhere.
func (b *bridge) useHere(cmd Command) {
	b.changeLink(func(l *link) {
		l.streak = 0
		l.tookBackAt = time.Now()
	})
	if err := b.activate(b.ctx); err != nil {
		fail(cmd.ID, requestErrorCode(err), err)
		return
	}
	b.linkMu.Lock()
	waiting := b.link.inactive != isActive
	b.linkMu.Unlock()
	if waiting {
		// Until Google says so.
		b.reactivate(reactivateWaits[0])
	}
	reply(cmd.ID, nil)
}

// reconnect opens the stream again: at once when it is down (the library waits longer after each failure,
// minutes after a night offline), or, with force, also when it looks fine.
func (b *bridge) reconnect(cmd Command) {
	cli := b.current()
	if cli == nil {
		fail(cmd.ID, "not_connected", nil)
		return
	}
	b.linkMu.Lock()
	needed := b.link.up && (b.link.retrying || cmd.Force)
	b.linkMu.Unlock()
	if needed {
		if err := cli.Reconnect(b.ctx); err != nil {
			fail(cmd.ID, requestErrorCode(err), err)
			return
		}
	}
	reply(cmd.ID, map[string]any{"reconnected": needed})
}

// requestErrorCode tells a phone or a network that did not answer from a request that was refused: My
// Phone gives up on a pairing that keeps being refused, and a sleeping phone must not count as that.
func requestErrorCode(err error) string {
	var urlErr *url.Error
	if errors.Is(err, libgm.ErrPhoneNotResponding) || errors.Is(err, libgm.ErrNoServerResponse) ||
		errors.Is(err, libgm.ErrConnectionClosed) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &urlErr) {
		return "no_answer"
	}
	return "request_failed"
}
