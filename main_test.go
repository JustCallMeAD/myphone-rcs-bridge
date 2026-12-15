package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"

	"github.com/rs/zerolog"
)

func line(conversation string, at int64, status gmproto.MessageStatusType) *gmproto.Message {
	return &gmproto.Message{MessageID: fmt.Sprint(at), ConversationID: conversation, Timestamp: at, MessageStatus: &gmproto.MessageStatus{Status: status}}
}

func TestEncryptionFollowsTheNewestLine(t *testing.T) {
	b := newBridge(zerolog.Nop())
	on := gmproto.MessageStatusType_MESSAGE_STATUS_TOMBSTONE_PROTOCOL_SWITCH_RCS_TO_E2EE
	off := gmproto.MessageStatusType_MESSAGE_STATUS_TOMBSTONE_PROTOCOL_SWITCH_E2EE_TO_TEXT
	// Newest first, as a loaded conversation comes.
	b.noteEncryption(line("a", 30, on))
	b.noteEncryption(line("a", 20, off))
	b.noteEncryption(line("b", 10, on))
	b.noteEncryption(line("b", 15, off))
	b.noteEncryption(line("c", 10, gmproto.MessageStatusType_INCOMING_COMPLETE))
	if !b.encrypted["a"].on || b.encrypted["b"].on || b.encrypted["c"].on {
		t.Fatalf("got %+v", b.encrypted)
	}
}

func TestSendErrorCodes(t *testing.T) {
	for want, err := range map[string]error{
		"send_phone_asleep":   fmt.Errorf("x: %w", libgm.ErrPhoneNotResponding),
		"send_unconfirmed":    fmt.Errorf("%w: reset", libgm.ErrNoServerResponse),
		"send_account_switch": libgm.ErrResponseWasAccountChange,
		"send_failed":         &url.Error{Op: "Post", Err: errors.New("not sent")},
	} {
		if got := sendErrorCode(err); got != want {
			t.Errorf("%v: got %s, want %s", err, got, want)
		}
	}
	if got := sendErrorCode(events.HTTPError{Resp: &http.Response{StatusCode: 502}}); got != "send_unconfirmed" {
		t.Errorf("502: got %s", got)
	}
	if got := sendErrorCode(events.HTTPError{Resp: &http.Response{StatusCode: 400}}); got != "send_failed" {
		t.Errorf("400: got %s", got)
	}
}

func TestRefusalCodes(t *testing.T) {
	two := &gmproto.SendMessageResponse{Status: gmproto.SendMessageResponse_FAILURE_2}
	if refusalCode(two, false) != "send_refused_unknown" || refusalCode(two, true) != "send_no_sim" {
		t.Error("failure 2")
	}
	if refusalCode(&gmproto.SendMessageResponse{}, false) != "send_rejected" {
		t.Error("no status")
	}
}
