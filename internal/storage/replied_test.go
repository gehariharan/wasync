package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestLastMessagesAreTheNewestOfEachChatWithoutReactions(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	account, err := s.UseAccount(ctx, "me@s.whatsapp.net")
	if err != nil {
		t.Fatal(err)
	}
	a, b, quiet := "120363000000000001@g.us", "120363000000000002@g.us", "120363000000000003@g.us"
	if err = s.SaveGroups(ctx, account, []Group{{ID: a, Name: "A"}, {ID: b, Name: "B"}, {ID: quiet, Name: "Quiet"}}); err != nil {
		t.Fatal(err)
	}
	if err = s.SetEnabled(ctx, account, []string{a, b, quiet}, true); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour).UTC().Truncate(time.Millisecond)
	if _, err = s.Apply(ctx, account, []Message{
		{GroupID: a, MessageID: "a2", SenderID: "x@lid", Timestamp: at.Add(time.Minute), Type: "text", Text: "newest in A"},
		{GroupID: a, MessageID: "a1", SenderID: "x@lid", Timestamp: at, Type: "text", Text: "older in A"},
		{GroupID: a, MessageID: "a3", SenderID: "y@lid", Timestamp: at.Add(2 * time.Minute), Type: "reaction", Text: "👍", ReplyTo: "a2"},
		{GroupID: b, MessageID: "b1", SenderID: "me@s.whatsapp.net", Timestamp: at, Type: "text", Text: "written by an agent", FromMe: true, SentBy: "helper"},
	}); err != nil {
		t.Fatal(err)
	}
	last, err := s.LastMessages(ctx, account, []string{a, b, quiet, "made-up@g.us"})
	if err != nil || len(last) != 2 {
		t.Fatalf("last messages: %+v %v", last, err)
	}
	if last[a].MessageID != "a2" || last[a].Text != "newest in A" {
		t.Fatalf("A: %+v", last[a])
	}
	if last[b].MessageID != "b1" || last[b].SentBy != "helper" || !last[b].FromMe {
		t.Fatalf("B does not say which agent wrote it: %+v", last[b])
	}
	if last, err = s.LastMessages(ctx, account, []string{b}); err != nil || len(last) != 1 {
		t.Fatalf("a chat that was not asked about: %+v %v", last, err)
	}
	if last, err = s.LastMessages(ctx, account, nil); err != nil || len(last) != 0 {
		t.Fatalf("no chats: %+v %v", last, err)
	}
	if last, err = s.LastMessages(ctx, account+1, []string{a}); err != nil || len(last) != 0 {
		t.Fatalf("another account's chats: %+v %v", last, err)
	}
}
