package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

// said runs f and returns what went to My Phone, one map per line.
func said(t *testing.T, f func()) []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	out.Lock()
	before := out.w
	out.w = bufio.NewWriter(&buf)
	out.Unlock()
	f()
	out.Lock()
	out.w = before
	out.Unlock()
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, v)
	}
	return lines
}

// short is each line as its event and the word that matters in it.
func short(lines []map[string]any) string {
	var words []string
	for _, l := range lines {
		word := fmt.Sprint(l["event"])
		for _, key := range []string{"state", "reason"} {
			if v, ok := l[key]; ok {
				word += ":" + fmt.Sprint(v)
			}
		}
		words = append(words, word)
	}
	return strings.Join(words, " ")
}

// testBridge is connected, and never asks Google for anything.
func testBridge(t *testing.T) *bridge {
	b := newBridge(zerolog.Nop())
	b.activate = func(context.Context) error { return nil }
	t.Cleanup(b.cancel)
	said(t, b.connected)
	return b
}

func alert(a gmproto.AlertType) *gmproto.UserAlertEvent {
	return &gmproto.UserAlertEvent{AlertType: a}
}

func TestAQueuedMessageIsPassedOnMarkedOld(t *testing.T) {
	b := testBridge(t)
	m := &gmproto.Message{MessageID: "1", ConversationID: "c", TmpID: "t", MessageStatus: &gmproto.MessageStatus{Status: gmproto.MessageStatusType_INCOMING_COMPLETE}}
	lines := said(t, func() { b.onEvent(&libgm.WrappedMessage{Message: m, IsOld: true}) })
	if len(lines) != 1 || lines[0]["event"] != "message" || lines[0]["old"] != true {
		t.Fatalf("old: %v", lines)
	}
	if got := lines[0]["message"].(map[string]any)["tmpId"]; got != "t" {
		t.Errorf("the id it was sent with: %v", got)
	}
	if lines = said(t, func() { b.onEvent(&libgm.WrappedMessage{Message: m}) }); len(lines) != 1 || lines[0]["old"] != nil {
		t.Fatalf("new: %v", lines)
	}
}

func TestATakeOverIsReportedAndItsEndAsksForWhatWasMissed(t *testing.T) {
	b := testBridge(t)
	if got := short(said(t, func() { b.onEvent(alert(gmproto.AlertType_BROWSER_INACTIVE)) })); got != "state:otherSessionActive" {
		t.Fatal(got)
	}
	// The stream itself is fine or not: the other one still has the messages.
	if got := short(said(t, func() {
		b.onEvent(&events.ListenTemporaryError{Error: errors.New("x")})
		b.onEvent(&events.ListenRecovered{})
		b.onEvent(&events.PhoneRespondingAgain{})
	})); got != "" {
		t.Fatal(got)
	}
	if got := short(said(t, func() { b.onEvent(alert(gmproto.AlertType_BROWSER_ACTIVE)) })); got != "state:connected resync:active" {
		t.Fatal(got)
	}
	if got := short(said(t, func() { b.onEvent(alert(gmproto.AlertType_BROWSER_ACTIVE)) })); got != "" {
		t.Fatalf("active already: %s", got)
	}
}

func TestATakeOverIsLeftAloneForLongerEachTime(t *testing.T) {
	b := testBridge(t)
	tries := make(chan struct{}, 10)
	b.activate = func(context.Context) error { tries <- struct{}{}; return nil }
	said(t, func() {
		b.onEvent(alert(gmproto.AlertType_BROWSER_INACTIVE))
		select {
		case <-tries:
			t.Error("taken back at once from the person's own browser")
		case <-time.After(50 * time.Millisecond):
		}
		b.linkMu.Lock()
		b.link.tookBackAt = time.Now()
		b.linkMu.Unlock()
		b.onEvent(alert(gmproto.AlertType_BROWSER_INACTIVE))
	})
	if b.link.streak != 1 {
		t.Errorf("streak %d", b.link.streak)
	}
}

func TestOurOwnReplacedSessionIsNotATakeOver(t *testing.T) {
	b := testBridge(t)
	got := short(said(t, func() {
		b.onEvent(alert(gmproto.AlertType_BROWSER_ACTIVE))
		b.onEvent(alert(gmproto.AlertType_BROWSER_INACTIVE))
	}))
	if got != "" || b.link.inactive != timedOut {
		t.Fatalf("%q, %v", got, b.link.inactive)
	}
	// Again straight after: someone really is there.
	if got = short(said(t, func() { b.onEvent(alert(gmproto.AlertType_BROWSER_INACTIVE)) })); got != "state:otherSessionActive" {
		t.Fatal(got)
	}
}

func TestAnInactiveConnectionIsTakenBackAndOnlyReportedWhenThatFails(t *testing.T) {
	waits := reactivateWaits
	reactivateWaits = []time.Duration{time.Millisecond}
	defer func() { reactivateWaits = waits }()
	b := testBridge(t)
	tries := make(chan struct{}, 100)
	b.activate = func(context.Context) error { tries <- struct{}{}; return errors.New("no") }
	got := short(said(t, func() {
		b.changeLink(func(l *link) { l.inactive = timedOut })
		b.reactivate(time.Millisecond)
		for range 3 {
			<-tries
		}
		b.onEvent(alert(gmproto.AlertType_BROWSER_ACTIVE))
	}))
	if !strings.Contains(got, "state:retrying") || !strings.Contains(got, "state:connected") || !strings.HasSuffix(got, "resync:active") {
		t.Fatal(got)
	}
}

func TestAFailedFirstActivationIsNoticed(t *testing.T) {
	b := testBridge(t)
	said(t, func() { b.onEvent(&events.PingFailed{Error: errors.New("failed to set active session")}) })
	if b.link.inactive != timedOut {
		t.Fatal("not noticed")
	}
}

func TestWhatMayHaveBeenMissedIsAskedFor(t *testing.T) {
	b := testBridge(t)
	for want, evt := range map[string]any{
		"resync:silence":  &events.NoDataReceived{},
		"resync:throttle": alert(gmproto.AlertType_PUSH_THROTTLE_ENDED),
		"resync:rebuilt":  alert(gmproto.AlertType_MOBILE_DATABASE_SYNC_COMPLETE),
	} {
		if got := short(said(t, func() { b.onEvent(evt) })); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	said(t, func() { b.onEvent(alert(gmproto.AlertType_MOBILE_DATABASE_SYNC_STARTED)) })
	if !b.rebuilding() {
		t.Error("the phone is rebuilding its messages")
	}
}

func TestStatesAreReportedOnceAndOnlyWhileConnected(t *testing.T) {
	b := testBridge(t)
	got := short(said(t, func() {
		b.onEvent(&events.ListenRecovered{})
		b.onEvent(&events.PhoneNotResponding{})
		b.onEvent(&events.PhoneNotResponding{})
		b.onEvent(&events.PhoneRespondingAgain{})
		b.ended()
		b.onEvent(&events.PhoneNotResponding{})
	}))
	if got != "state:phoneNotResponding state:connected" {
		t.Fatal(got)
	}
}

func TestAnUnknownAnswerMayHaveGone(t *testing.T) {
	if got := sendErrorCode(errors.New("unexpected response type")); got != "send_unconfirmed" {
		t.Error(got)
	}
	if got := sendErrorCode(&url.Error{Op: "Post", Err: errors.New("no such host")}); got != "send_failed" {
		t.Error(got)
	}
}

func TestARefusalIsOnlyTriedAgainWithTimeLeftForAnAnswer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !timeToRetry(ctx, 3*time.Second) || timeToRetry(ctx, 20*time.Second) {
		t.Error("wrong")
	}
}

func TestAPhoneThatDoesNotAnswerIsNotARefusal(t *testing.T) {
	for want, err := range map[string]error{
		"no_answer":      fmt.Errorf("x: %w", libgm.ErrPhoneNotResponding),
		"request_failed": events.ErrInvalidCredentials,
	} {
		if got := requestErrorCode(err); got != want {
			t.Errorf("%v: got %s, want %s", err, got, want)
		}
	}
}
