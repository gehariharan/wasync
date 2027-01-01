package api

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gehariharan/wasync/internal/agentauth"
	"github.com/gehariharan/wasync/internal/msgref"
	"github.com/gehariharan/wasync/internal/query"
	"github.com/gehariharan/wasync/internal/storage"
	"github.com/gehariharan/wasync/internal/whatsapp"
)

// mediaAgent is an owner whose downloads are fetch, with the family chat
// synced, one photo in it, and an agent that may open files there.
func mediaAgent(t *testing.T, fetch whatsapp.MediaDownloader) (accessFixture, string) {
	t.Helper()
	f := setupAccessOwner(t, nil, func(o *Owner) { o.Media = fetch })
	ctx := context.Background()
	if err := f.store.SetEnabled(ctx, f.account, []string{familyChat}, true); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 1, 12, 5, 0, 0, time.UTC)
	if _, err := f.store.Apply(ctx, f.account, []storage.Message{
		{GroupID: familyChat, MessageID: "p1", SenderID: "alice@lid", Timestamp: at, Type: "image", Text: "The new sign", Media: `{"mime":"image/jpeg","size":4}`, Source: "live"},
		{GroupID: familyChat, MessageID: "t1", SenderID: "alice@lid", Timestamp: at, Type: "text", Text: "words", Source: "live"},
	}); err != nil {
		t.Fatal(err)
	}
	credential, _, err := agentauth.Grant(f.dir, agentauth.GrantRequest{Name: "viewer", Scopes: []string{agentauth.ScopeReadMessages, agentauth.ScopeReadMedia}, Chats: []string{familyChat}, RatePerMinute: agentauth.MaxRatePerMinute}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return f, credential
}

// request sends one v1 request as agent.
func (f accessFixture) request(t *testing.T, method, path, agent, body string) (int, []byte) {
	t.Helper()
	return fixture{server: f.server}.send(t, method, path, agent, body)
}

func (f accessFixture) mediaPath(t *testing.T, id string) string {
	t.Helper()
	a, err := f.store.Account(context.Background())
	if err != nil || a == nil {
		t.Fatalf("account: %+v %v", a, err)
	}
	return "/api/v1/messages/" + msgref.Encode(a.JID, familyChat, id) + "/media"
}

func TestV1FetchMediaDownloadsOneFileWhenAsked(t *testing.T) {
	var f accessFixture
	var calls atomic.Int32
	f, agent := mediaAgent(t, func(_ context.Context, chat, msg string) (whatsapp.MediaResult, error) {
		if calls.Add(1); chat != familyChat || msg != "p1" {
			t.Errorf("asked for %s %s", chat, msg)
		}
		downloaded(t, f, "p1", ".jpg", "JPEG")
		return whatsapp.MediaResult{ChatID: chat, MessageID: msg, Status: "queued"}, nil
	})
	for i := 0; i < 2; i++ {
		status, body := f.request(t, "POST", f.mediaPath(t, "p1"), agent, "{}")
		var got struct{ Data query.V1Media }
		if err := json.Unmarshal(body, &got); err != nil || status != 200 {
			t.Fatalf("%d %s", status, body)
		}
		data, err := os.ReadFile(got.Data.Path)
		if err != nil || string(data) != "JPEG" || !strings.HasPrefix(got.Data.Path, filepath.Join(f.dir, "media")+string(filepath.Separator)) {
			t.Fatalf("path %q: %q %v", got.Data.Path, data, err)
		}
		if got.Data.Status != query.MediaReady || got.Data.Type != "image" || got.Data.MIME != "image/jpeg" || got.Data.Text != "The new sign" {
			t.Fatalf("details %+v", got.Data)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("a saved file was downloaded again: %d", calls.Load())
	}
	audit, err := os.ReadFile(filepath.Join(f.dir, agentauth.AuditFileName))
	if err != nil || strings.Count(string(audit), `"scope":"read.media"`) != 2 {
		t.Fatalf("not audited: %s %v", audit, err)
	}
}

func TestV1FetchMediaNeedsItsOwnPermissionAndASyncedChat(t *testing.T) {
	calls := 0
	f, agent := mediaAgent(t, func(context.Context, string, string) (whatsapp.MediaResult, error) {
		calls++
		return whatsapp.MediaResult{}, errors.New("not reached")
	})
	reader, _, err := agentauth.Grant(f.dir, agentauth.GrantRequest{Name: "reader", Scopes: []string{agentauth.ScopeReadMessages, agentauth.ScopeSend}, Chats: []string{familyChat}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	status, body := f.request(t, "POST", f.mediaPath(t, "p1"), reader, "{}")
	if e := wantV1Error(t, status, body, 403, query.CodeForbidden); !strings.Contains(e.Help, "Allow photos and files") {
		t.Fatalf("help does not name the switch: %q", e.Help)
	}
	status, body = f.request(t, "POST", f.mediaPath(t, "t1"), agent, "{}")
	wantV1Error(t, status, body, 400, query.CodeInvalidArgument)
	status, body = f.request(t, "GET", f.mediaPath(t, "p1"), agent, "")
	wantV1Error(t, status, body, 405, query.CodeInvalidArgument)
	if err := f.store.SetEnabled(context.Background(), f.account, []string{familyChat}, false); err != nil {
		t.Fatal(err)
	}
	status, body = f.request(t, "POST", f.mediaPath(t, "p1"), agent, "{}")
	wantV1Error(t, status, body, 403, query.CodeForbidden)
	if calls != 0 {
		t.Fatalf("a refused request started %d downloads", calls)
	}
}

func TestV1FetchMediaSaysWhenAFileCannotBeHad(t *testing.T) {
	for want, tc := range map[string]struct {
		err    error
		status int
	}{
		query.CodeOwnerOffline:     {whatsapp.ErrMediaOffline, 503},
		query.CodeMediaUnavailable: {whatsapp.ErrMediaNoReference, 409},
	} {
		f, agent := mediaAgent(t, func(context.Context, string, string) (whatsapp.MediaResult, error) {
			return whatsapp.MediaResult{}, tc.err
		})
		status, body := f.request(t, "POST", f.mediaPath(t, "p1"), agent, "{}")
		wantV1Error(t, status, body, tc.status, want)
	}
}

func TestFetchCapLimitsNewDownloadsPerAgent(t *testing.T) {
	var limit fetchCap
	now := time.Now()
	for i := range maxMediaFetches {
		if wait := limit.take("one", now, false); wait != 0 {
			t.Fatalf("download %d refused: %s", i, wait)
		}
	}
	if wait := limit.take("one", now.Add(time.Minute), false); wait != 59*time.Minute {
		t.Fatalf("wait %s", wait)
	}
	if limit.take("one", now, true) != 0 || limit.take("two", now, false) != 0 {
		t.Fatal("a pending download, or another agent, was held back")
	}
	if wait := limit.take("one", now.Add(time.Hour), false); wait != 0 {
		t.Fatalf("still refused an hour later: %s", wait)
	}
}

func TestV1MessagesQuoteWhatTheyAnswer(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 10, 1, 13, 0, 0, 0, time.UTC)
	reply := func(chat, id, target string) storage.Message {
		return storage.Message{GroupID: chat, MessageID: id, SenderID: "bob@lid", Timestamp: at, Type: "text", Text: "yes", ReplyTo: target, Source: "live"}
	}
	long := storage.Message{GroupID: "one@g.us", MessageID: "long", SenderID: "alice@lid", Timestamp: at.Add(-time.Minute), Type: "text", Text: strings.Repeat("é", 300), Source: "live"}
	// "c" exists only in two@g.us: a reply in one@g.us must not quote it.
	if _, err := f.store.Apply(context.Background(), f.account, []storage.Message{long, reply("one@g.us", "r1", "b"), reply("one@g.us", "r2", "c"), reply("one@g.us", "r3", "long"), reply("one@g.us", "r4", "a"), {GroupID: "one@g.us", MessageID: "a", SenderID: "bob@lid", Kind: "delete", MutationAt: at, Source: "live"}}); err != nil {
		t.Fatal(err)
	}
	got := map[string]*query.V1Reply{}
	for _, m := range decodeInto[v1List[query.V1Message]](t, f.get(t, "/api/v1/chats/one@g.us/messages", f.agent, 200).Data).Items {
		got[m.MessageID] = m.Reply
	}
	if r := got["r1"]; r == nil || !r.Archived || r.SenderID != "alice@lid" || r.Text != "hello archive b" || r.Ref != writerRef("one@g.us", "b") {
		t.Fatalf("reply: %+v", r)
	}
	if r := got["r2"]; r == nil || r.Archived || r.Text != "" || r.SenderID != "" {
		t.Fatalf("reply to a message of another chat: %+v", r)
	}
	if r := got["r3"]; r == nil || !r.Cut || r.Text != strings.Repeat("é", 200) {
		t.Fatalf("long quote: %+v", r)
	}
	if r := got["r4"]; r == nil || !r.Deleted || r.Text != "" {
		t.Fatalf("reply to a deleted message: %+v", r)
	}
	if got["b"] != nil {
		t.Fatalf("a message that answers nothing has a reply: %+v", got["b"])
	}
	one := decodeInto[query.V1Message](t, f.get(t, "/api/v1/messages/"+writerRef("one@g.us", "r1"), f.agent, 200).Data)
	if one.Reply == nil || one.Reply.Text != "hello archive b" {
		t.Fatalf("single message: %+v", one.Reply)
	}
}

func TestV1MessagesListTheReactionsOnThem(t *testing.T) {
	f := setup(t)
	at := time.Date(2026, 10, 1, 13, 0, 0, 0, time.UTC)
	reaction := func(chat, id, emoji string) storage.Message {
		return storage.Message{GroupID: chat, MessageID: id, SenderID: "bob@lid", Timestamp: at, Type: "reaction", Text: emoji, ReplyTo: "b", Source: "live"}
	}
	if _, err := f.store.Apply(context.Background(), f.account, []storage.Message{reaction("one@g.us", "r1", "👍"), reaction("two@g.us", "r2", "👎")}); err != nil {
		t.Fatal(err)
	}
	check := func(where string, m query.V1Message) {
		t.Helper()
		if len(m.Reactions) != 1 || m.Reactions[0].Emoji != "👍" || m.Reactions[0].SenderID != "bob@lid" || !m.Reactions[0].At.Equal(at) {
			t.Fatalf("%s: %+v", where, m.Reactions)
		}
	}
	for _, m := range decodeInto[v1List[query.V1Message]](t, f.get(t, "/api/v1/chats/one@g.us/messages", f.agent, 200).Data).Items {
		switch m.MessageID {
		case "b":
			check("list", m)
		case "r1":
			if m.Reply == nil || m.Reply.Text != "hello archive b" || m.Reactions != nil {
				t.Fatalf("the reaction itself: %+v", m)
			}
		}
	}
	check("message", decodeInto[query.V1Message](t, f.get(t, "/api/v1/messages/"+writerRef("one@g.us", "b"), f.agent, 200).Data))
	check("thread", decodeInto[query.V1Thread](t, f.get(t, "/api/v1/messages/"+writerRef("one@g.us", "b")+"/thread", f.agent, 200).Data).Anchor)
}
