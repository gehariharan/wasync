package whatsapp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gehariharan/wasync/internal/storage"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func byID(items []storage.Message) map[string]storage.Message {
	out := map[string]storage.Message{}
	for _, m := range items {
		out[m.MessageID] = m
	}
	return out
}

func TestHistoryKeepsTheReactionsOnAMessage(t *testing.T) {
	c, items := editClient(t)
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	reaction := func(id, participant, emoji string, fromMe bool, when time.Time) *waWeb.Reaction {
		key := groupKey(id, participant)
		key.FromMe = proto.Bool(fromMe)
		return &waWeb.Reaction{Key: key, Text: proto.String(emoji), SenderTimestampMS: proto.Int64(when.UnixMilli())}
	}
	deliver(t, c, &events.HistorySync{Data: &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_RECENT.Enum(), Conversations: []*waHistorySync.Conversation{{ID: proto.String("123@g.us"), Messages: []*waHistorySync.HistorySyncMsg{{Message: &waWeb.WebMessageInfo{
		Key: groupKey("original", "456@lid"), Participant: proto.String("456@lid"), MessageTimestamp: proto.Uint64(uint64(at.Unix())), Message: &waE2E.Message{Conversation: proto.String("open at nine")},
		Reactions: []*waWeb.Reaction{
			reaction("r1", "789@lid", "👍", false, at.Add(time.Minute)),
			reaction("r2", "", "❤️", true, at.Add(-time.Hour)),          // a clock that runs behind
			reaction("r5", "791@lid", "🎉", false, at.Add(48*time.Hour)), // a clock that runs ahead
			reaction("r3", "", "👍", false, at),                          // from nobody
			reaction("r4", "790@lid", "", false, at),                    // taken back
		},
	}}}}}}})
	got := byID(items())
	if len(got) != 4 {
		t.Fatalf("archived %+v", got)
	}
	if r := got["r1"]; r.Type != "reaction" || r.Text != "👍" || r.ReplyTo != "original" || r.SenderID != "789@lid" || r.FromMe || !r.Timestamp.Equal(at.Add(time.Minute)) {
		t.Fatalf("someone's reaction: %+v", r)
	}
	if r := got["r2"]; r.Text != "❤️" || !r.FromMe || r.SenderID != "15550000000@s.whatsapp.net" || r.Timestamp.Before(at) {
		t.Fatalf("own reaction: %+v", r)
	}
	if r := got["r5"]; r.Text != "🎉" || r.Timestamp.After(time.Now()) {
		t.Fatalf("reaction from the future: %+v", r)
	}
}

func TestALockedReactionIsArchivedWithItsEmojiOrNotAtAll(t *testing.T) {
	c, items := editClient(t)
	at := time.Now().Add(-time.Minute)
	envelope := func(id string) *events.Message {
		return groupEvent(id, at, &waE2E.Message{EncReactionMessage: &waE2E.EncReactionMessage{TargetMessageKey: groupKey("original", "456@lid")}})
	}
	c.decryptReaction = func(context.Context, *events.Message) (*waE2E.ReactionMessage, error) {
		return &waE2E.ReactionMessage{Text: proto.String("👍")}, nil
	}
	deliver(t, c, envelope("r1"))
	c.decryptReaction = func(context.Context, *events.Message) (*waE2E.ReactionMessage, error) {
		return nil, errors.New("cannot open")
	}
	deliver(t, c, envelope("r2"))
	if got := items(); len(got) != 1 || got[0].Type != "reaction" || got[0].Text != "👍" || got[0].ReplyTo != "original" {
		t.Fatalf("locked reactions: %+v", got)
	}
}

func TestAContactsReactionToTheReadersMessageIsKept(t *testing.T) {
	key := &waCommon.MessageKey{RemoteJID: proto.String("15550000000@s.whatsapp.net"), ID: proto.String("mine"), FromMe: proto.Bool(false)}
	e := fixture(&waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: key, Text: proto.String("👍")}})
	e.Info.Chat, e.Info.IsGroup = e.Info.Sender, false
	if m, ok := Normalize(e, "live", time.Now()); !ok || m.GroupID != "456@lid" || m.ReplyTo != "mine" || m.Text != "👍" {
		t.Fatalf("%+v %v", m, ok)
	}
}
