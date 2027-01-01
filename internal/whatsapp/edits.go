package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gehariharan/wasync/internal/storage"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// editWait bounds how long an edit of a disappearing message is kept while its
// original is missing. The original's own deadline applies once it arrives.
const editWait = time.Hour

var errEditMismatch = errors.New("the encrypted edit does not hold an edit of the message it names")

// encryptedEdit returns the encrypted edit e carries, or nil. WhatsApp sends
// many edits this way: the new content is locked with a secret that came with
// the original message, and arrives as a message of its own.
func encryptedEdit(e *events.Message) *waE2E.SecretEncryptedMessage {
	if e == nil {
		return nil
	}
	secret := e.Message.GetSecretEncryptedMessage()
	if secret == nil {
		secret = unwrap(e.RawMessage).GetSecretEncryptedMessage()
	}
	switch secret.GetSecretEncType() {
	case waE2E.SecretEncryptedMessage_MESSAGE_EDIT, waE2E.SecretEncryptedMessage_POLL_EDIT, waE2E.SecretEncryptedMessage_EVENT_EDIT:
		return secret
	}
	return nil
}

// normalize turns an event into an archive change, opening an encrypted edit
// first. An edit that cannot be opened becomes a mark on the original, never a
// message of its own: the archived text is then known to be out of date.
func (c *Client) normalize(ctx context.Context, e *events.Message, source string, now time.Time) (storage.Message, bool) {
	if e != nil && e.Message.GetEncReactionMessage() != nil {
		return c.lockedReaction(ctx, e, source, now)
	}
	secret := encryptedEdit(e)
	if secret == nil {
		return Normalize(e, source, now)
	}
	if viewOnceEvent(e) || !editsOwnMessage(e, secret.GetTargetMessageKey()) {
		return storage.Message{}, false
	}
	opened, err := c.openEdit(ctx, e, secret)
	if err != nil {
		// The library's error text can name people, so only its kind is logged.
		c.log.Warn("an edit could not be opened; the message is marked as edited", "error_kind", fmt.Sprintf("%T", err))
		return unreadEdit(e, secret.GetTargetMessageKey(), source)
	}
	return Normalize(opened, source, now)
}

// openEdit decrypts an encrypted edit into the plain edit event it stands for.
func (c *Client) openEdit(ctx context.Context, e *events.Message, secret *waE2E.SecretEncryptedMessage) (*events.Message, error) {
	envelope := *e
	envelope.Message = &waE2E.Message{SecretEncryptedMessage: secret}
	decrypt := c.decryptEdit
	if decrypt == nil {
		decrypt = c.wa().DecryptSecretEncryptedMessage
	}
	content, err := decrypt(ctx, &envelope)
	if err != nil {
		return nil, err
	}
	target := secret.GetTargetMessageKey()
	protocol := unwrap(content).GetProtocolMessage()
	if protocol == nil {
		// Only the new content: the envelope names the message it replaces.
		content = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: target, EditedMessage: content}}
	} else if protocol.GetType() != waE2E.ProtocolMessage_MESSAGE_EDIT || protocol.GetKey().GetID() != target.GetID() {
		return nil, errEditMismatch
	}
	opened := *e
	opened.RawMessage = content
	return opened.UnwrapRaw(), nil
}

// unreadEdit marks the message key names as edited with content unknown.
func unreadEdit(e *events.Message, key *waCommon.MessageKey, source string) (storage.Message, bool) {
	out := storage.Message{Kind: storage.KindUnreadEdit, GroupID: e.Info.Chat.String(), MessageID: key.GetID(), SenderID: e.Info.Sender.String(), FromMe: e.Info.IsFromMe, Source: source, MutationAt: e.Info.Timestamp}
	if !e.Info.SenderAlt.IsEmpty() {
		out.SenderAlt = e.Info.SenderAlt.String()
	}
	return out, SupportedChat(e.Info.Chat) && out.MessageID != "" && !out.MutationAt.IsZero() && mutationInChat(e, key.GetRemoteJID())
}

// editsOwnMessage reports whether an edit names a message of its own sender.
// Everyone in a group holds the secret of every message there, so an encrypted
// edit alone does not prove who may change a message.
func editsOwnMessage(e *events.Message, key *waCommon.MessageKey) bool {
	if key.GetFromMe() {
		return true
	}
	if e.Info.Chat.Server != types.GroupServer {
		return !e.Info.IsFromMe
	}
	author, err := types.ParseJID(key.GetParticipant())
	if err != nil || author.IsEmpty() {
		return false
	}
	return author.ToNonAD() == e.Info.Sender.ToNonAD() || !e.Info.SenderAlt.IsEmpty() && author.ToNonAD() == e.Info.SenderAlt.ToNonAD()
}

// mutationInChat reports whether the chat an edit, delete or reaction names can
// be the chat it arrived in. In a direct chat the sender names the chat as they
// see it, which is the reader's own address or either address of the contact,
// so only a group's name can be compared.
func mutationInChat(e *events.Message, remote string) bool {
	if remote == "" || remote == e.Info.Chat.String() {
		return true
	}
	if e.Info.IsGroup || e.Info.Chat.Server == types.GroupServer {
		return false
	}
	jid, err := types.ParseJID(remote)
	return err == nil && SupportedChat(jid) && jid.Server != types.GroupServer
}

// keepEditSecret saves the secret of the message an encrypted edit in a history
// batch replaces, when the batch holds that message too. The library saves the
// batch's secrets in the background and may not have finished yet.
func (c *Client) keepEditSecret(ctx context.Context, conv *waHistorySync.Conversation, e *events.Message) {
	target := encryptedEdit(e).GetTargetMessageKey().GetID()
	secrets := c.wa().Store.MsgSecrets
	if target == "" || secrets == nil {
		return
	}
	for _, item := range conv.GetMessages() {
		web := item.GetMessage()
		if web.GetKey().GetID() != target {
			continue
		}
		secret := web.GetMessageSecret()
		if len(secret) == 0 {
			secret = web.GetMessage().GetMessageContextInfo().GetMessageSecret()
		}
		if len(secret) == 0 || web.GetKey().GetFromMe() != e.Info.IsFromMe {
			return
		}
		if err := secrets.PutMessageSecret(ctx, e.Info.Chat, e.Info.Sender, target, secret); err != nil {
			c.log.Warn("the secret of an edited message was not saved", "error_kind", fmt.Sprintf("%T", err))
		}
		return
	}
}
