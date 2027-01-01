package api

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gehariharan/wasync/internal/agentauth"
	"github.com/gehariharan/wasync/internal/sendlist"
	"github.com/gehariharan/wasync/internal/sentlog"
	"github.com/gehariharan/wasync/internal/storage"
)

// chatsFixture is the access fixture with the family chat syncing and a few
// messages in it, behind a signed-in browser.
func chatsFixture(t *testing.T) (accessFixture, *pageClient, string) {
	t.Helper()
	f := setupAccess(t)
	ctx := context.Background()
	if err := f.store.SetEnabled(ctx, f.account, []string{familyChat}, true); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 1, 12, 5, 0, 0, time.UTC)
	if _, err := f.store.Apply(ctx, f.account, []storage.Message{
		{GroupID: familyChat, MessageID: "m2", SenderID: "alice@lid", Timestamp: at, Type: "text", Text: "<script>alert(1)</script> hello", Source: "live"},
		{GroupID: familyChat, MessageID: "m3", SenderID: "me@lid", Timestamp: at.Add(time.Minute), Type: "text", Text: "my own reply", FromMe: true, Source: "live"},
		{GroupID: familyChat, MessageID: "m4", SenderID: "15551230000@s.whatsapp.net", Timestamp: at.Add(2 * time.Minute), Type: "image", Source: "live"},
	}); err != nil {
		t.Fatal(err)
	}
	c := newPageClient(t, f)
	c.get(linkPath(t, f))
	_, page, _ := c.get("/ui/chats/pick")
	return f, c, csrfOf(t, page)
}

func TestChatsPageNeedsASession(t *testing.T) {
	f := setupAccess(t)
	c := newPageClient(t, f)
	for _, path := range []string{"/ui/chats", "/ui/chats/pick"} {
		if code, page, _ := c.get(path); code != 401 || strings.Contains(page, "synthetic family text") {
			t.Fatalf("%s without a session: %d", path, code)
		}
	}
	if code, _, _ := c.post("/ui/chats/pick", url.Values{"action": {"clearall"}}); code != 401 {
		t.Fatalf("saving without a session: %d", code)
	}
}

func TestChatsPageShowsSyncedChatsAndTheirMessagesSafely(t *testing.T) {
	_, c, _ := chatsFixture(t)
	code, page, hd := c.get("/ui/chats")
	if code != 200 {
		t.Fatalf("chats: %d", code)
	}
	for _, want := range []string{"Family Group", "my own reply", `<span class="fn">Photo</span>`, "&#43;15551230000", "Member", "1 chat syncing"} {
		if !strings.Contains(page, want) {
			t.Fatalf("chats page lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "<script>alert(1)") || !strings.Contains(page, "&lt;script&gt;alert(1)") {
		t.Fatalf("message text was not escaped:\n%s", page)
	}
	if strings.Contains(page, "c=15551234567%40") {
		t.Fatalf("a chat that is not syncing was listed by default:\n%s", page)
	}
	if csp := hd.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "script-src 'self';") || strings.Contains(csp, "unsafe") {
		t.Fatalf("the page policy changed: %q", csp)
	}
	_, all, _ := c.get("/ui/chats?all=1&c=" + url.QueryEscape(phoneChat))
	if !strings.Contains(all, "c=15551234567%40") || !strings.Contains(all, "Not syncing") || !strings.Contains(all, "No messages kept for this chat yet.") {
		t.Fatalf("show-all view:\n%s", all)
	}
}

func TestChatsPageFillsTheWindowAndShowsOnePaneOnAPhone(t *testing.T) {
	_, c, _ := chatsFixture(t)
	_, page, _ := c.get("/ui/chats")
	if !strings.Contains(page, `class="split">`) {
		t.Fatalf("the chats page is not in the full-window frame, or opened a chat nobody asked for on a phone:\n%s", page)
	}
	_, page, _ = c.get("/ui/chats?c=" + url.QueryEscape(familyChat))
	if !strings.Contains(page, `class="split picked">`) || !strings.Contains(page, `aria-label="Back to chats"`) {
		t.Fatalf("a chosen chat does not replace the list on a phone:\n%s", page)
	}
	if _, sent, _ := c.get("/ui/sent"); strings.Contains(sent, `class="split`) || !strings.Contains(sent, `class="page">`) {
		t.Fatalf("the sent page changed frame:\n%s", sent)
	}
}

func TestChatsPageMarksChatsAnAgentCanRead(t *testing.T) {
	f, c, _ := chatsFixture(t)
	// The on-demand test agents have no chats yet, so no chat carries the icon.
	if _, page, _ := c.get("/ui/chats"); strings.Contains(page, "can read this chat") {
		t.Fatalf("an agent with no chats was shown as reading one:\n%s", page)
	}
	if _, _, err := agentauth.Grant(f.dir, agentauth.GrantRequest{Name: "reader", Scopes: []string{agentauth.ScopeReadChats, agentauth.ScopeReadMessages}, Chats: []string{familyChat}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, page, _ := c.get("/ui/chats"); !strings.Contains(page, "can read this chat") {
		t.Fatalf("a chat an agent may read does not say so:\n%s", page)
	}
	// A revoked agent no longer counts.
	if _, err := agentauth.Revoke(f.dir, "reader", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, page, _ := c.get("/ui/chats"); strings.Contains(page, "can read this chat") {
		t.Fatalf("a revoked agent still showed on a chat:\n%s", page)
	}
}

// A chat an agent reads because its approved list messaged the number is
// marked too, from the first message on.
func TestChatsPageMarksTheChatsAnApprovedListLetsItsAgentRead(t *testing.T) {
	f, c, _ := chatsFixture(t)
	ctx := context.Background()
	if err := f.store.SetEnabled(ctx, f.account, []string{phoneChat}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Apply(ctx, f.account, []storage.Message{{GroupID: phoneChat, MessageID: "p1", SenderID: phoneChat, Timestamp: time.Now(), Type: "text", Text: "a reply", Source: "live"}}); err != nil {
		t.Fatal(err)
	}
	agent, err := agentauth.ActiveByName(f.dir, "jit")
	if err != nil || agent == nil {
		t.Fatal(err)
	}
	if err = sendlist.Put(f.dir, sendlist.List{AgentID: agent.ID, Agent: agent.Name, GrantedAt: time.Now(), Numbers: []sendlist.Number{{Chat: phoneChat}}}); err != nil {
		t.Fatal(err)
	}
	if _, page, _ := c.get("/ui/chats?c=" + url.QueryEscape(phoneChat)); strings.Contains(page, "can read this chat") {
		t.Fatalf("a listed number no list messaged yet was shown as read:\n%s", page)
	}
	now := time.Now()
	if err = sendlist.Update(f.dir, agent.ID, now, func(l *sendlist.List) error {
		l.Numbers[0].FirstSentAt, l.Numbers[0].LastSentAt = &now, &now
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, page, _ := c.get("/ui/chats?c=" + url.QueryEscape(phoneChat)); !strings.Contains(page, "can read this chat") {
		t.Fatalf("a messaged list number's chat does not say so:\n%s", page)
	}
}

func TestSentPageShowsWhoSentWhatToWhomAndHowItWent(t *testing.T) {
	f, c, _ := chatsFixture(t)
	ctx := context.Background()
	at := time.Now().Add(-time.Hour)
	if _, err := f.store.Apply(ctx, f.account, []storage.Message{{GroupID: familyChat, MessageID: "OUT1", SenderID: "me@lid", Timestamp: at, Type: "text", Text: "rent is paid <b>today</b>", FromMe: true, Source: "live"}}); err != nil {
		t.Fatal(err)
	}
	log := sentlog.New(f.dir)
	for _, e := range []sentlog.Entry{
		{Time: at, Actor: "wasync-axi", Kind: "send", Chat: familyChat, MessageID: "OUT1", Outcome: sentlog.OutcomeSent},
		{Time: at.Add(time.Minute), Actor: sentlog.Owner, Kind: "reply", Chat: phoneChat, Outcome: sentlog.OutcomeFailed},
		{Time: at.Add(2 * time.Minute), Actor: "<i>helper</i>", Kind: "send", Chat: familyChat, MessageID: "GONE1", Outcome: sentlog.OutcomeUnknown},
	} {
		if err := log.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	code, page, _ := c.get("/ui/sent")
	if code != 200 {
		t.Fatalf("sent page: %d", code)
	}
	for _, want := range []string{"Family Group", "wasync-axi", "Sent means WhatsApp accepted the message", "Not sent", "Not confirmed. Check WhatsApp before sending it again.", "was not kept", "You to", "&lt;b&gt;today&lt;/b&gt;"} {
		if !strings.Contains(page, want) {
			t.Fatalf("sent page lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "<b>today") || strings.Contains(page, "<i>helper") {
		t.Fatalf("untrusted text was not escaped:\n%s", page)
	}
	if strings.Index(page, "&lt;i&gt;helper") > strings.Index(page, "rent is paid") {
		t.Fatalf("not newest first:\n%s", page)
	}
	if code, page, _ = newPageClient(t, f).get("/ui/sent"); code != 401 || strings.Contains(page, "rent is paid") {
		t.Fatalf("the sent page was served without a session: %d", code)
	}
}

func TestSentPageIsEmptyBeforeAnythingIsSent(t *testing.T) {
	_, c, _ := chatsFixture(t)
	if _, page, _ := c.get("/ui/sent"); !strings.Contains(page, "Nothing sent yet") {
		t.Fatalf("empty state:\n%s", page)
	}
}
