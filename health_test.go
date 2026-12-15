package main

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

// listening is a bridge with the library's own client, which is handed items as if Google had sent them.
func listening(t *testing.T) (*bridge, *libgm.Client) {
	t.Helper()
	b := newBridge(zerolog.New(io.Discard).Level(zerolog.WarnLevel))
	b.health.reportSoon = nil
	auth := libgm.NewAuthData()
	auth.Browser = &gmproto.Device{SourceID: "b"}
	auth.Mobile = &gmproto.Device{SourceID: "m"}
	b.client = b.newClient(auth)
	t.Cleanup(b.cancel)
	return b, b.client
}

func pushed(t *testing.T, cli *libgm.Client, id string, plain []byte) {
	t.Helper()
	enc, err := cli.AuthData.RequestCrypto.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	data, err := proto.Marshal(&gmproto.RPCMessageData{SessionID: "s", Action: gmproto.ActionType_GET_UPDATES, EncryptedData: enc})
	if err != nil {
		t.Fatal(err)
	}
	cli.HandleRPCMsg(&gmproto.IncomingRPCMessage{ResponseID: id, BugleRoute: gmproto.BugleRoute_DataEvent, MessageData: data})
}

func update(t *testing.T, messages ...*gmproto.Message) []byte {
	t.Helper()
	plain, err := proto.Marshal(&gmproto.UpdateEvents{Event: &gmproto.UpdateEvents_MessageEvent{MessageEvent: &gmproto.MessageEvent{Data: messages}}})
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

func TestTheLibrarysWordsForWhatItDrops(t *testing.T) {
	b, cli := listening(t)
	lines := said(t, func() {
		pushed(t, cli, "1", update(t, &gmproto.Message{MessageID: "1", ConversationID: "a", Timestamp: 1}))
		pushed(t, cli, "2", update(t, &gmproto.Message{Timestamp: 2}))
		pushed(t, cli, "3", []byte{0xff, 0xff, 0xff})
		pushed(t, cli, "4", nil)
		b.health.report()
		b.health.report()
	})
	var reports []map[string]any
	for _, l := range lines {
		if l["event"] == "health" {
			reports = append(reports, l)
		}
	}
	if len(reports) != 2 {
		t.Fatalf("reports: %v", lines)
	}
	first := reports[0]
	if first["items"] != 3.0 || first["withoutId"] != 1.0 || first["undecoded"] != 1.0 || first["unknown"] != 1.0 {
		t.Errorf("counted %v", first)
	}
	if reports[1]["items"] != 0.0 || reports[1]["undecoded"] != 0.0 {
		t.Errorf("not started again: %v", reports[1])
	}
}

func TestOnlyTheFirstProblemAsksForAReport(t *testing.T) {
	h := &health{}
	asked := 0
	h.reportSoon = func() { asked++ }
	h.item(true, false)
	if asked != 0 {
		t.Error("asked when all was well")
	}
	h.item(false, false)
	h.Run(nil, zerolog.ErrorLevel, saysUndecodable)
	h.Run(nil, zerolog.ErrorLevel, "something else")
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
	if h.items != 3 {
		t.Errorf("items %d", h.items)
	}
}

func TestNeverPairsUnasked(t *testing.T) {
	unfinished, err := json.Marshal(libgm.NewAuthData())
	if err != nil {
		t.Fatal(err)
	}
	for name, session := range map[string]json.RawMessage{"none": nil, "null": json.RawMessage("null"), "unfinished": unfinished} {
		b := newBridge(zerolog.Nop())
		lines := said(t, func() { b.start(Command{ID: 1, Session: session}) })
		if len(lines) != 1 || lines[0]["ok"] != false || lines[0]["code"] != "not_paired" || b.current() != nil {
			t.Errorf("%s: %v", name, lines)
		}
		b.cancel()
	}
}

func TestAnUnfinishedPairingIsNotKept(t *testing.T) {
	b, _ := listening(t)
	b.pairing = true
	if lines := said(t, func() { b.onEvent(&events.AuthTokenRefreshed{}) }); len(lines) != 0 {
		t.Errorf("kept: %d lines", len(lines))
	}
	b.pairing = false
	if lines := said(t, func() { b.onEvent(&events.AuthTokenRefreshed{}) }); short(lines) != "session" {
		t.Error("a finished one was not kept")
	}
}

func TestSentAsChat(t *testing.T) {
	for _, c := range []struct {
		kind gmproto.ConversationType
		mode gmproto.ConversationSendMode
		want bool
	}{
		{gmproto.ConversationType_RCS, gmproto.ConversationSendMode_SEND_MODE_AUTO, true},
		{gmproto.ConversationType_RCS, gmproto.ConversationSendMode_SEND_MODE_XMS, false},
		{gmproto.ConversationType_RCS, gmproto.ConversationSendMode_SEND_MODE_XMS_LATCH, false},
		{gmproto.ConversationType_SMS, gmproto.ConversationSendMode_SEND_MODE_AUTO, false},
	} {
		if got := convertConversation(&gmproto.Conversation{Type: c.kind, SendMode: c.mode}).SentAsChat; got != c.want {
			t.Errorf("%v %v: %v", c.kind, c.mode, got)
		}
	}
}
