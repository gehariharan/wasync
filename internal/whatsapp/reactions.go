package whatsapp

import (
	"context"
	"fmt"
	"time"

	"github.com/gehariharan/wasync/internal/storage"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// lockedReaction archives a reaction from a community's announcement group,
// where WhatsApp locks reactions with the secret of the message they are on.
// One that cannot be opened says nothing a reader could use, so it is skipped.
func (c *Client) lockedReaction(ctx context.Context, e *events.Message, source string, now time.Time) (storage.Message, bool) {
	decrypt := c.decryptReaction
	if decrypt == nil {
		decrypt = c.wa().DecryptReaction
	}
	reaction, err := decrypt(ctx, e)
	if err != nil {
		c.log.Warn("a reaction could not be opened", "error_kind", fmt.Sprintf("%T", err))
		return storage.Message{}, false
	}
	// The envelope names the message; the locked part holds the emoji.
	if reaction.GetKey().GetID() == "" {
		reaction.Key = e.Message.GetEncReactionMessage().GetTargetMessageKey()
	}
	opened := *e
	opened.Message = &waE2E.Message{ReactionMessage: reaction}
	opened.RawMessage = opened.Message
	return Normalize(&opened, source, now)
}

// historyReactions returns the reactions a message from history carries, as the
// reaction messages they were. Live, each reaction is delivered as a message of
// its own; history lists only the current ones, on the message they are on.
func (c *Client) historyReactions(e *events.Message, on storage.Message, now time.Time) []storage.Message {
	if on.Kind != "" || on.Type == "reaction" {
		return nil
	}
	var out []storage.Message
	for _, r := range e.SourceWebMsg.GetReactions() {
		key := r.GetKey()
		if key.GetID() == "" || r.GetText() == "" {
			continue
		}
		event := &events.Message{Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: e.Info.Chat, IsGroup: e.Info.IsGroup, IsFromMe: key.GetFromMe()}, ID: key.GetID(), Timestamp: time.UnixMilli(r.GetSenderTimestampMS())}}
		switch {
		case key.GetFromMe():
			event.Info.Sender = c.ownAddress(e.Info.Chat)
		case e.Info.IsGroup:
			sender, err := types.ParseJID(key.GetParticipant())
			if err != nil {
				continue
			}
			event.Info.Sender = sender
		default:
			event.Info.Sender = e.Info.Chat
		}
		if event.Info.Sender.IsEmpty() {
			continue
		}
		// The time is the sender's clock, which can be wrong. A reaction cannot
		// precede its message or be in the future.
		if t := event.Info.Timestamp; t.Before(e.Info.Timestamp) || t.After(now) {
			event.Info.Timestamp = e.Info.Timestamp
		}
		event.Message = &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: e.SourceWebMsg.GetKey(), Text: proto.String(r.GetText()), SenderTimestampMS: r.SenderTimestampMS}}
		event.RawMessage = event.Message
		m, ok := Normalize(event, "history", now)
		if !ok {
			continue
		}
		m.ExpiresAt = on.ExpiresAt
		out = append(out, m)
	}
	return out
}

// ownAddress is the account's own address as a chat shows it: the hidden one
// in a chat with a hidden address, else the phone number.
func (c *Client) ownAddress(chat types.JID) types.JID {
	store := c.wa().Store
	if chat.Server == types.HiddenUserServer && !store.GetLID().IsEmpty() {
		return store.GetLID().ToNonAD()
	}
	return store.GetJID().ToNonAD()
}
