package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gehariharan/wasync/internal/agentauth"
	"github.com/gehariharan/wasync/internal/storage"
)

// idle asks for path the way an open page does by itself, with nobody at it.
func (c *pageClient) idle(path string) (int, string, http.Header) {
	req, _ := http.NewRequest("GET", c.base+path, nil)
	req.Header.Set(idleHeader, "1")
	return c.do(req)
}

func liveOf(t *testing.T, c *pageClient) string {
	t.Helper()
	code, body, hd := c.idle(livePath)
	var got struct{ Live string }
	if code != 200 || json.Unmarshal([]byte(body), &got) != nil || got.Live == "" || hd.Get("Cache-Control") != "no-store" {
		t.Fatalf("live: %d %s", code, body)
	}
	return got.Live
}

// An open page follows along: the token it was drawn from changes when a
// message, a request or a setting does, stays put otherwise, and says nothing
// about what changed.
func TestOpenPagesLearnThatSomethingChangedAndNotWhat(t *testing.T) {
	f, c, csrf := chatsFixture(t)
	if code, body, _ := newPageClient(t, f).get(livePath); code != 401 || strings.Contains(body, `"live"`) {
		t.Fatalf("live without a session: %d %s", code, body)
	}
	_, page, _ := c.get("/ui/chats")
	before := liveOf(t, c)
	if !strings.Contains(page, ` data-live="`+before+`"`) {
		t.Fatalf("the page was not drawn from the token %s:\n%s", before, page)
	}
	if again := liveOf(t, c); again != before {
		t.Fatal("the token changed with nothing new")
	}
	seen := map[string]bool{before: true}
	changed := func(what string) {
		t.Helper()
		now := liveOf(t, c)
		if seen[now] {
			t.Fatalf("%s did not change the token", what)
		}
		if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(now) {
			t.Fatalf("the token says more than that something changed: %q", now)
		}
		seen[now] = true
	}
	if _, err := f.store.Apply(context.Background(), f.account, []storage.Message{{GroupID: familyChat, MessageID: "new1", SenderID: "alice@lid", Timestamp: time.Now(), Type: "text", Text: "synthetic news", Source: "live"}}); err != nil {
		t.Fatal(err)
	}
	changed("a message")
	f.askSend(t, otherChat, "synthetic question")
	changed("a request")
	c.post("/ui/settings", url.Values{"csrf": {csrf}, "action": {"theme"}, "theme": {"dark"}})
	changed("a setting")
	if _, err := agentauth.Revoke(f.dir, "jit", time.Now()); err != nil {
		t.Fatal(err)
	}
	changed("a removed agent")
}

// A window left open looks for news by itself. That never keeps it signed in.
func TestAPageLookingForNewsByItselfDoesNotExtendTheSession(t *testing.T) {
	var s uiState
	cookie, _ := s.start("")
	left := func() time.Duration {
		s.mu.Lock()
		defer s.mu.Unlock()
		return time.Until(s.sessions[cookie].expires)
	}
	s.mu.Lock()
	old := s.sessions[cookie]
	old.expires = time.Now().Add(5 * time.Minute)
	s.sessions[cookie] = old
	s.mu.Unlock()

	req := httptest.NewRequest("GET", livePath, nil)
	req.AddCookie(&http.Cookie{Name: uiCookie, Value: cookie})
	req.Header.Set(idleHeader, "1")
	if sess, _, ok := s.session(req); !ok || time.Until(sess.expires) > 5*time.Minute || left() > 5*time.Minute {
		t.Fatalf("an unattended page extended its session: %v %v", ok, left())
	}
	req.Header.Del(idleHeader)
	if _, _, ok := s.session(req); !ok || left() < uiSessionTTL-time.Minute {
		t.Fatalf("a person's request did not extend it: %v %v", ok, left())
	}
	s.mu.Lock()
	old.expires = time.Now().Add(-time.Second)
	s.sessions[cookie] = old
	s.mu.Unlock()
	req.Header.Set(idleHeader, "1")
	if _, _, ok := s.session(req); ok {
		t.Fatal("an expired session answered an unattended page")
	}
}

// On a tailnet device the Tailscale login signs a person in, not a page that
// was left open after its session ended.
func TestAnUnattendedPageOnAnotherDeviceDoesNotSignItselfInAgain(t *testing.T) {
	f := setupAccess(t)
	allowTailnet(t, f)
	c := newTailnetClient(t, f, tailnetLogin)
	req, _ := http.NewRequest("GET", c.base+"/ui/chats", nil)
	req.Header.Set(idleHeader, "1")
	if code, page, hd := c.do(req); code != 401 || hd.Get("Set-Cookie") != "" || strings.Contains(page, "Family Group") {
		t.Fatalf("an unattended page signed in: %d %q", code, hd.Get("Set-Cookie"))
	}
	if code, _, hd := c.get("/ui/chats"); code != 200 || hd.Get("Set-Cookie") == "" {
		t.Fatalf("a person opening the page was not signed in: %d", code)
	}
}

// Sending without leaving the page answers with the same outcome the page
// would show, and needs the same form token.
func TestTheComposerAnswersThePageItIsOn(t *testing.T) {
	rec := &sendRecorder{}
	_, c, csrf := composeFixture(t, rec)
	send := func(token, text string) (int, composeReply) {
		form := url.Values{"csrf": {token}, "chat": {familyChat}, "text": {text}}
		req, _ := http.NewRequest("POST", c.base+"/ui/chats/send", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", c.origin())
		req.Header.Set("Accept", "application/json")
		code, body, _ := c.do(req)
		var got composeReply
		_ = json.Unmarshal([]byte(body), &got)
		return code, got
	}
	if code, got := send("forged", "hi"); code != 403 || got.OK || rec.count() != 0 {
		t.Fatalf("forged: %d %+v sent %d", code, got, rec.count())
	}
	if code, got := send(csrf, "  \n"); code != 200 || got.OK || got.Notice == "" || rec.count() != 0 {
		t.Fatalf("blank: %d %+v sent %d", code, got, rec.count())
	}
	if code, got := send(csrf, "synthetic hello"); code != 200 || !got.OK || got.ID == "" || got.Unsure || rec.count() != 1 {
		t.Fatalf("sent: %d %+v sent %d", code, got, rec.count())
	}
	// It may have left, so the page must not offer to send it again.
	rec.err, rec.id = errors.New("connection lost"), "MAYBE1"
	if code, got := send(csrf, "synthetic maybe"); code != 200 || got.OK || !got.Unsure || got.ID != "MAYBE1" {
		t.Fatalf("not confirmed: %d %+v", code, got)
	}
	// It did not leave.
	rec.id = ""
	if code, got := send(csrf, "synthetic no"); code != 200 || got.OK || got.Unsure || got.Notice == "" {
		t.Fatalf("not sent: %d %+v", code, got)
	}
}

// A page showing the list alone, on a phone, still knows which chat is open.
func TestTheChatListKeepsTheOpenChatWhenItRefreshes(t *testing.T) {
	_, c, _ := chatsFixture(t)
	open := "/ui/chats?c=" + url.QueryEscape(familyChat)
	if _, page, _ := c.get(open); !strings.Contains(page, `class="split picked"`) {
		t.Fatalf("an opened chat is not in front:\n%s", page)
	}
	_, page, _ := c.get(open + "&list=1")
	if strings.Contains(page, "split picked") || !strings.Contains(page, `<section class="thread" data-key="`+familyChat+`"`) {
		t.Fatalf("the list lost its open chat, or the chat covers it:\n%s", page)
	}
}

// The chat shows what a person sees in WhatsApp: what a message answers, who
// reacted with what, and that it was edited. All of it is other people's text.
func TestTheChatShowsRepliesReactionsAndEditsSafely(t *testing.T) {
	f, c, _ := chatsFixture(t)
	at := time.Now().Add(-time.Hour)
	if _, err := f.store.Apply(context.Background(), f.account, []storage.Message{
		{GroupID: familyChat, MessageID: "q1", SenderID: "alice@lid", Timestamp: at, Type: "text", Text: "<i>dinner</i> at 7?", Source: "live"},
		{GroupID: familyChat, MessageID: "a1", SenderID: "me@lid", Timestamp: at.Add(time.Minute), Type: "text", Text: "synthetic yes", FromMe: true, ReplyTo: "q1", Source: "live"},
		{GroupID: familyChat, MessageID: "r1", SenderID: "alice@lid", Timestamp: at.Add(2 * time.Minute), Type: "reaction", Text: "👍", ReplyTo: "a1", Source: "live"},
		{GroupID: familyChat, MessageID: "r2", SenderID: "bob@lid", Timestamp: at.Add(3 * time.Minute), Type: "reaction", Text: "<b>x</b>", ReplyTo: "a1", Source: "live"},
	}); err != nil {
		t.Fatal(err)
	}
	_, page, _ := c.get("/ui/chats?c=" + url.QueryEscape(familyChat))
	i := strings.Index(page, `id="m-a1"`)
	if i < 0 {
		t.Fatalf("no answer:\n%s", page)
	}
	answer := page[i:]
	if j := strings.Index(answer, `<div class="msg`); j > 0 {
		answer = answer[:j]
	}
	for _, want := range []string{`<a class="quote" href="#m-q1">`, "&lt;i&gt;dinner&lt;/i&gt; at 7?", "synthetic yes", `<span class="react"`, "👍", "&lt;b&gt;x&lt;/b&gt;"} {
		if !strings.Contains(answer, want) {
			t.Fatalf("the answer lacks %q:\n%s", want, answer)
		}
	}
	if strings.Contains(page, "<i>dinner") || strings.Contains(page, "<b>x</b>") {
		t.Fatalf("other people's text was not escaped:\n%s", page)
	}
	// A reaction belongs to its message; it is not one of its own.
	if strings.Contains(page, `id="m-r1"`) || strings.Contains(page, `data-last="r2"`) {
		t.Fatalf("a reaction was listed as a message:\n%s", page)
	}
}

// Each agent has one page with what it may do; a made-up name leads back.
func TestAnAgentsPageShowsWhatItMayDo(t *testing.T) {
	f, c, _ := agentsFixture(t, &promptStub{confirm: true})
	grantLegacyOnDemand(t, f.dir, "helper", agentauth.ScopeReadChats, agentauth.ScopeReadMessages, agentauth.ScopeSend)
	for _, path := range []string{agentViewPath, agentNumbersPath} {
		if code, _, hd := c.get(path + "?a=no-such-agent"); code != 303 || hd.Get("Location") != "/ui/agents" {
			t.Fatalf("%s for a made-up agent: %d %q", path, code, hd.Get("Location"))
		}
		if code, page, _ := newPageClient(t, f).get(path + "?a=helper"); code != 401 || strings.Contains(page, `value="helper"`) {
			t.Fatalf("%s without a session: %d", path, code)
		}
	}
	_, page, _ := c.get(agentViewPath + "?a=helper")
	for _, want := range []string{`value="stopsend" aria-checked="true"`, `value="allowmedia" aria-checked="false"`, `value="revoke"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("the agent's page lacks %q:\n%s", want, page)
		}
	}
	// Taking power away asks for nothing, so it does not say it waits for a yes.
	if regexp.MustCompile(`value="stopsend"[^>]*data-wait`).MatchString(page) || !regexp.MustCompile(`value="allowmedia"[^>]*data-wait="Waiting for the test prompt"`).MatchString(page) {
		t.Fatalf("which switches ask for a confirmation:\n%s", page)
	}
}
