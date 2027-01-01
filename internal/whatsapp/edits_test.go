package whatsapp

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gehariharan/wasync/internal/storage"
	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"go.mau.fi/whatsmeow/util/gcmutil"
	"go.mau.fi/whatsmeow/util/hkdfutil"
	"google.golang.org/protobuf/proto"
)

var editSecret = bytes.Repeat([]byte{7}, 32)

func groupKey(id, participant string) *waCommon.MessageKey {
	return &waCommon.MessageKey{RemoteJID: proto.String("123@g.us"), ID: proto.String(id), Participant: proto.String(participant), FromMe: proto.Bool(false)}
}

func editOf(key *waCommon.MessageKey, content *waE2E.Message, at time.Time) *waE2E.Message {
	return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: key, EditedMessage: content, TimestampMS: proto.Int64(at.UnixMilli())}}
}

// lockedEdit is an edit as newer WhatsApp apps send it: the plain edit, locked
// with the secret of the message it changes.
func lockedEdit(t *testing.T, key *waCommon.MessageKey, author string, plain *waE2E.Message) *waE2E.Message {
	t.Helper()
	body, err := proto.Marshal(plain)
	if err != nil {
		t.Fatal(err)
	}
	secret := hkdfutil.SHA256(editSecret, nil, []byte(key.GetID()+author+author+"Message Edit"), 32)
	iv := bytes.Repeat([]byte{3}, 12)
	locked, err := gcmutil.Encrypt(secret, iv, body, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{TargetMessageKey: key, EncPayload: locked, EncIV: iv, SecretEncType: waE2E.SecretEncryptedMessage_MESSAGE_EDIT.Enum()}}
}

func groupEvent(id string, at time.Time, m *waE2E.Message) *events.Message {
	e := fixture(m)
	e.Info.ID, e.Info.Timestamp = id, at
	return e
}

// editClient captures 123@g.us and can keep message secrets, like a linked
// device. The identity is made up: nothing pairs with or contacts WhatsApp.
func editClient(t *testing.T) (*Client, func() []storage.Message) {
	t.Helper()
	c, s, account := historyClient(t)
	device := c.wa().Store
	own := types.NewADJID("15550000000", 0, 1)
	device.ID = &own
	device.Account = &waAdv.ADVSignedDeviceIdentity{Details: []byte("fixture"), AccountSignature: make([]byte, 64), AccountSignatureKey: make([]byte, 32), DeviceSignature: make([]byte, 64)}
	if err := device.Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c, func() []storage.Message {
		p, err := s.Messages(context.Background(), account, "123@g.us", storage.MessageQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return p.Items
	}
}

func deliver(t *testing.T, c *Client, evt any) {
	t.Helper()
	if err := c.captureSent(evt, ""); err != nil {
		t.Fatal(err)
	}
}

func TestALockedEditFromAHiddenAddressReplacesTheTextAndAddsNothing(t *testing.T) {
	c, items := editClient(t)
	at := time.Now().Add(-time.Minute)
	deliver(t, c, groupEvent("original", at, &waE2E.Message{Conversation: proto.String("open at nine")}))
	chat, sender := types.NewJID("123", types.GroupServer), types.NewJID("456", types.HiddenUserServer)
	if err := c.wa().Store.MsgSecrets.PutMessageSecret(context.Background(), chat, sender, "original", editSecret); err != nil {
		t.Fatal(err)
	}
	key := groupKey("original", "456@lid")
	plain := editOf(key, &waE2E.Message{Conversation: proto.String("open at ten")}, at.Add(30*time.Second))
	deliver(t, c, groupEvent("edit-1", at.Add(30*time.Second), lockedEdit(t, key, "456@lid", plain)))
	got := items()
	if len(got) != 1 || got[0].MessageID != "original" || got[0].Text != "open at ten" || got[0].Type != "text" || got[0].EditedAt == nil || got[0].EditUnread {
		t.Fatalf("after a locked edit: %+v", got)
	}
}

func TestAnEditThatCannotBeOpenedMarksTheMessageInsteadOfAddingABlankOne(t *testing.T) {
	c, items := editClient(t)
	at := time.Now().Add(-time.Minute)
	deliver(t, c, groupEvent("original", at, &waE2E.Message{Conversation: proto.String("open at nine")}))
	key := groupKey("original", "456@lid")
	// No secret was kept for the original, as for one from before pairing.
	deliver(t, c, groupEvent("edit-1", at.Add(30*time.Second), lockedEdit(t, key, "456@lid", editOf(key, &waE2E.Message{Conversation: proto.String("open at ten")}, at))))
	got := items()
	if len(got) != 1 || got[0].Text != "open at nine" || !got[0].EditUnread || got[0].EditedAt == nil {
		t.Fatalf("after an unreadable edit: %+v", got)
	}
	// A later edit that can be read clears the mark.
	deliver(t, c, groupEvent("edit-2", at.Add(50*time.Second), editOf(key, &waE2E.Message{Conversation: proto.String("open at eleven")}, at.Add(50*time.Second))))
	if got = items(); len(got) != 1 || got[0].Text != "open at eleven" || got[0].EditUnread {
		t.Fatalf("after a readable edit: %+v", got)
	}
}

func TestALockedEditOfSomeoneElsesMessageChangesNothing(t *testing.T) {
	c, items := editClient(t)
	at := time.Now().Add(-time.Minute)
	deliver(t, c, groupEvent("original", at, &waE2E.Message{Conversation: proto.String("open at nine")}))
	opened := 0
	c.decryptEdit = func(context.Context, *events.Message) (*waE2E.Message, error) {
		opened++
		return &waE2E.Message{Conversation: proto.String("forged")}, nil
	}
	for name, participant := range map[string]string{"names the author": "456@lid", "names the forger": "999@lid"} {
		key := groupKey("original", participant)
		e := groupEvent("edit-1", at.Add(time.Second), &waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{TargetMessageKey: key, SecretEncType: waE2E.SecretEncryptedMessage_MESSAGE_EDIT.Enum()}})
		e.Info.Sender = types.NewJID("999", types.HiddenUserServer)
		deliver(t, c, e)
		if got := items(); len(got) != 1 || got[0].Text != "open at nine" || got[0].EditedAt != nil {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	if opened != 1 {
		t.Fatalf("opened %d edits; one that names another author must not be opened", opened)
	}
}

func TestOpenedEditMustNameTheMessageItsEnvelopeNames(t *testing.T) {
	c, items := editClient(t)
	at := time.Now().Add(-time.Minute)
	deliver(t, c, groupEvent("original", at, &waE2E.Message{Conversation: proto.String("open at nine")}))
	key := groupKey("original", "456@lid")
	envelope := &waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{TargetMessageKey: key, SecretEncType: waE2E.SecretEncryptedMessage_MESSAGE_EDIT.Enum()}}
	c.decryptEdit = func(context.Context, *events.Message) (*waE2E.Message, error) {
		return editOf(groupKey("another", "456@lid"), &waE2E.Message{Conversation: proto.String("wrong")}, at), nil
	}
	deliver(t, c, groupEvent("edit-1", at.Add(20*time.Second), envelope))
	if got := items(); len(got) != 1 || got[0].Text != "open at nine" || !got[0].EditUnread {
		t.Fatalf("mismatched edit: %+v", got)
	}
	// Bare new content, without an edit around it, belongs to the named message.
	c.decryptEdit = func(context.Context, *events.Message) (*waE2E.Message, error) {
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("open at noon")}}, nil
	}
	deliver(t, c, groupEvent("edit-2", at.Add(40*time.Second), envelope))
	if got := items(); len(got) != 1 || got[0].Text != "open at noon" || got[0].EditUnread {
		t.Fatalf("bare content: %+v", got)
	}
}

func TestHistoryOpensAnEditWithTheSecretInTheSameBatch(t *testing.T) {
	c, items := editClient(t)
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	key := groupKey("original", "456@lid")
	web := func(id string, stamp time.Time, m *waE2E.Message, secret []byte) *waHistorySync.HistorySyncMsg {
		return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{Key: groupKey(id, "456@lid"), Participant: proto.String("456@lid"), MessageTimestamp: proto.Uint64(uint64(stamp.Unix())), Message: m, MessageSecret: secret}}
	}
	// Newest first, as WhatsApp sends history: the edit comes before its original.
	deliver(t, c, &events.HistorySync{Data: &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_RECENT.Enum(), Conversations: []*waHistorySync.Conversation{{ID: proto.String("123@g.us"), Messages: []*waHistorySync.HistorySyncMsg{
		web("edit-1", at.Add(time.Minute), lockedEdit(t, key, "456@lid", editOf(key, &waE2E.Message{Conversation: proto.String("open at ten")}, at.Add(time.Minute))), nil),
		web("original", at, &waE2E.Message{Conversation: proto.String("open at nine")}, editSecret),
	}}}}})
	got := items()
	if len(got) != 1 || got[0].MessageID != "original" || got[0].Text != "open at ten" || got[0].EditedAt == nil || got[0].EditUnread {
		t.Fatalf("history: %+v", got)
	}
}

func TestDirectChatEditsAndDeletesNameTheReadersOwnAddress(t *testing.T) {
	now := time.Now()
	direct := func(m *waE2E.Message) *events.Message {
		e := fixture(m)
		e.Info.Chat, e.Info.Sender, e.Info.IsGroup = types.NewJID("456", types.HiddenUserServer), types.NewJID("456", types.HiddenUserServer), false
		return e
	}
	key := &waCommon.MessageKey{RemoteJID: proto.String("15550000000@s.whatsapp.net"), ID: proto.String("target"), FromMe: proto.Bool(true)}
	m, ok := Normalize(direct(editOf(key, &waE2E.Message{Conversation: proto.String("new")}, now)), "live", now)
	if !ok || m.Kind != "edit" || m.GroupID != "456@lid" || m.MessageID != "target" || m.Text != "new" {
		t.Fatalf("direct edit: %+v %v", m, ok)
	}
	m, ok = Normalize(direct(&waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: key}}), "live", now)
	if !ok || m.Kind != "delete" || m.MessageID != "target" {
		t.Fatalf("direct delete: %+v %v", m, ok)
	}
	key.RemoteJID = proto.String("123@g.us")
	if m, ok = Normalize(direct(editOf(key, &waE2E.Message{Conversation: proto.String("new")}, now)), "live", now); ok {
		t.Fatalf("a direct chat edited a group's message: %+v", m)
	}
}

func TestEditsInADisappearingChatAreKeptButNotForLong(t *testing.T) {
	now := time.Now()
	e := fixture(editOf(groupKey("target", "456@lid"), &waE2E.Message{Conversation: proto.String("new")}, now))
	e.IsEphemeral = true
	m, ok := Normalize(e, "live", now)
	if !ok || m.Kind != "edit" || m.ExpiresAt == nil || m.ExpiresAt.After(now.Add(editWait)) {
		t.Fatalf("edit in a disappearing chat: %+v %v", m, ok)
	}
}

func TestRoundVideosAndAlbumsAreArchivedAsAPersonSeesThem(t *testing.T) {
	now := time.Now()
	m, ok := Normalize(fixture(&waE2E.Message{PtvMessage: &waE2E.VideoMessage{Mimetype: proto.String("video/mp4"), Seconds: proto.Uint32(9)}}), "live", now)
	if !ok || m.Type != "video" || !bytes.Contains([]byte(m.Media), []byte(`"video_note":true`)) {
		t.Fatalf("round video: %+v %v", m, ok)
	}
	if m, ok = Normalize(fixture(&waE2E.Message{PtvMessage: &waE2E.VideoMessage{ViewOnce: proto.Bool(true)}}), "live", now); ok {
		t.Fatalf("view-once round video retained: %+v", m)
	}
	if m, ok = Normalize(fixture(&waE2E.Message{AlbumMessage: &waE2E.AlbumMessage{ExpectedImageCount: proto.Uint32(2)}}), "live", now); ok {
		t.Fatalf("album announcement archived as a message: %+v", m)
	}
	child := func(kind waE2E.MessageAssociation_AssociationType) *events.Message {
		return fixture(&waE2E.Message{
			AssociatedChildMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("menu"), Mimetype: proto.String("image/jpeg")}}},
			MessageContextInfo:     &waE2E.MessageContextInfo{MessageAssociation: &waE2E.MessageAssociation{AssociationType: kind.Enum()}},
		})
	}
	if m, ok = Normalize(child(waE2E.MessageAssociation_MEDIA_ALBUM), "live", now); !ok || m.Type != "image" || m.Text != "menu" {
		t.Fatalf("album photo: %+v %v", m, ok)
	}
	if m, ok = Normalize(child(waE2E.MessageAssociation_HD_IMAGE_DUAL_UPLOAD), "live", now); ok {
		t.Fatalf("second copy of a photo archived: %+v", m)
	}
}

func TestErrorsFromOpeningAnEditDoNotStopCapture(t *testing.T) {
	c, items := editClient(t)
	c.decryptEdit = func(context.Context, *events.Message) (*waE2E.Message, error) { return nil, errors.New("cannot open") }
	at := time.Now().Add(-time.Minute)
	envelope := &waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{TargetMessageKey: groupKey("never seen", "456@lid"), SecretEncType: waE2E.SecretEncryptedMessage_MESSAGE_EDIT.Enum()}}
	deliver(t, c, groupEvent("edit-1", at, envelope))
	if got := items(); len(got) != 0 {
		t.Fatalf("an edit of an unknown message is shown: %+v", got)
	}
	deliver(t, c, groupEvent("next", at, &waE2E.Message{Conversation: proto.String("still here")}))
	if got := items(); len(got) != 1 || got[0].Text != "still here" {
		t.Fatalf("capture stopped: %+v", got)
	}
}
