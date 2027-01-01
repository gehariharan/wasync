package storage

import (
	"context"
	"strings"
	"testing"
	"time"
)

func photo(id, caption string) Message {
	m := original(id, caption)
	m.Type, m.Media = "image", `{"mime":"image/jpeg","size":10}`
	return m
}

func change(kind, id, text string, at time.Time) Message {
	m := original(id, text)
	m.Kind, m.MutationAt = kind, at
	return m
}

func only(t *testing.T, s *Store, account int64) Message {
	t.Helper()
	items := page(t, s, account, MessageQuery{}).Items
	if len(items) != 1 {
		t.Fatalf("want one message, got %+v", items)
	}
	return items[0]
}

func TestAnUnreadableEditKeepsTheTextAndSaysItIsOld(t *testing.T) {
	s, id := captureStore(t)
	at := time.Now()
	mustApply(t, s, id, original("m", "before"), change(KindUnreadEdit, "m", "", at))
	m := only(t, s, id)
	if m.Text != "before" || !m.EditUnread || m.EditedAt == nil || m.EditedAt.UnixMilli() != at.UnixMilli() || strings.Contains(m.Media, unreadEditKey) {
		t.Fatalf("unreadable edit: %+v", m)
	}
	// The same edit delivered again changes nothing.
	if r := mustApply(t, s, id, change(KindUnreadEdit, "m", "", at)); r.Stored != 0 {
		t.Fatalf("repeated edit stored again: %+v", r)
	}
	// An older edit that can be read does not make the text current.
	mustApply(t, s, id, change("edit", "m", "between", at.Add(-time.Hour)))
	if m = only(t, s, id); m.Text != "between" || !m.EditUnread {
		t.Fatalf("older edit: %+v", m)
	}
	mustApply(t, s, id, change("edit", "m", "after", at.Add(time.Minute)))
	if m = only(t, s, id); m.Text != "after" || m.EditUnread {
		t.Fatalf("newer edit: %+v", m)
	}
}

func TestAnUnreadableEditMayArriveBeforeItsMessage(t *testing.T) {
	s, id := captureStore(t)
	at := time.Now()
	mustApply(t, s, id, change(KindUnreadEdit, "m", "", at))
	if items := page(t, s, id, MessageQuery{}).Items; len(items) != 0 {
		t.Fatalf("an edit was shown as a message: %+v", items)
	}
	mustApply(t, s, id, photo("m", "caption"))
	m := only(t, s, id)
	if m.Text != "caption" || m.Type != "image" || !m.EditUnread || m.Media != `{"mime":"image/jpeg","size":10}` {
		t.Fatalf("original after its edit: %+v", m)
	}
}

func TestACaptionEditKeepsTheAttachment(t *testing.T) {
	s, id := captureStore(t)
	at := time.Now()
	edit := change("edit", "m", "new caption", at)
	mustApply(t, s, id, photo("m", "old caption"), edit)
	if m := only(t, s, id); m.Text != "new caption" || m.Type != "image" || m.Media != photo("m", "").Media {
		t.Fatalf("caption edit: %+v", m)
	}
	// The other way round: the edit is delivered first.
	edit.MessageID = "n"
	mustApply(t, s, id, edit, photo("n", "old caption"))
	for _, m := range page(t, s, id, MessageQuery{}).Items {
		if m.Text != "new caption" || m.Type != "image" || m.Media == "" || m.EditedAt == nil {
			t.Fatalf("caption edit: %+v", m)
		}
	}
}

func TestOnlyTheSenderCanEditAMessage(t *testing.T) {
	s, id := captureStore(t)
	mustApply(t, s, id, original("m", "mine"))
	for name, forged := range map[string]func(*Message){
		"another person":    func(m *Message) { m.SenderID = "other@lid" },
		"the account owner": func(m *Message) { m.FromMe = true },
	} {
		for _, kind := range []string{"edit", KindUnreadEdit} {
			m := change(kind, "m", "forged", time.Now())
			forged(&m)
			mustApply(t, s, id, m)
			if got := only(t, s, id); got.Text != "mine" || got.EditedAt != nil {
				t.Fatalf("%s, %s: %+v", name, kind, got)
			}
		}
	}
	// The same person under their phone number, or another of their devices.
	edit := change("edit", "m", "changed", time.Now())
	edit.SenderID = "15551230000@s.whatsapp.net"
	mustApply(t, s, id, edit)
	if got := only(t, s, id); got.Text != "changed" {
		t.Fatalf("edit under the other address: %+v", got)
	}
}

func TestRepliedToFindsOnlyTheSameChat(t *testing.T) {
	s, id := captureStore(t)
	ctx := context.Background()
	if err := s.SetEnabled(ctx, id, []string{"two@g.us"}, true); err != nil {
		t.Fatal(err)
	}
	elsewhere := original("other", "in the other chat")
	elsewhere.GroupID = "two@g.us"
	mustApply(t, s, id, original("a", "first"), elsewhere)
	got, err := s.RepliedTo(ctx, id, "one@g.us", []string{"a", "other", "missing"})
	if err != nil || len(got) != 1 || got["a"].Text != "first" {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err = s.RepliedTo(ctx, id, "one@g.us", nil); err != nil || len(got) != 0 {
		t.Fatalf("no IDs: %+v %v", got, err)
	}
}

func TestReactionsShowEachPersonsLatest(t *testing.T) {
	s, id := captureStore(t)
	at := time.Unix(1700000000, 0)
	react := func(message, sender, emoji string, after time.Duration, change ...func(*Message)) Message {
		m := original(message, emoji)
		m.Type, m.ReplyTo, m.SenderID, m.Timestamp = "reaction", "m", sender, at.Add(after)
		for _, c := range change {
			c(&m)
		}
		return m
	}
	mine := func(m *Message) { m.FromMe = true }
	mustApply(t, s, id, original("m", "hello"),
		react("r2", "bob@lid", "❤️", 2*time.Second), // a later one arriving first
		react("r1", "bob@lid", "👍", time.Second),
		react("r3", "carol@lid", "👍", 3*time.Second),
		react("r4", "carol@lid", "", 4*time.Second), // taken back
		react("r5", "me@lid", "🙏", 5*time.Second, mine),
		// One person, first under a phone number and then a hidden address.
		react("r6", "15551230000@s.whatsapp.net", "👍", 6*time.Second, func(m *Message) { m.SenderAlt = "dan@lid" }),
		react("r7", "dan@lid", "😂", 7*time.Second),
		react("r8", "erin@lid", "👍", 8*time.Second, func(m *Message) { m.ReplyTo = "another" }),
		// Two changes within one second: the sender's clock orders them.
		react("r9", "fay@lid", "🎉", 9*time.Second, func(m *Message) { m.Media = `{"sender_timestamp_ms":1700000009900}` }),
		react("r10", "fay@lid", "👎", 9*time.Second, func(m *Message) { m.Media = `{"sender_timestamp_ms":1700000009100}` }))
	got, err := s.Reactions(context.Background(), id, "one@g.us", []string{"m"}, at)
	if err != nil {
		t.Fatal(err)
	}
	var list []string
	for _, r := range got["m"] {
		who := r.SenderID
		if r.FromMe {
			who = "me"
		}
		list = append(list, r.Emoji+" "+who)
	}
	if want := "❤️ bob@lid, 🙏 me, 😂 dan@lid, 🎉 fay@lid"; strings.Join(list, ", ") != want || len(got) != 1 {
		t.Fatalf("got %v, want %s", list, want)
	}
}
