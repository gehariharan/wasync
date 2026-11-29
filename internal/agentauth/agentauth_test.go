package agentauth

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gehariharan/wasync/internal/localfs"
)

const (
	chatA = "120363000000000001@g.us"
	chatB = "120363000000000002@g.us"
)

func grant(t *testing.T, dir string, req GrantRequest) (string, Client) {
	t.Helper()
	cred, c, err := Grant(dir, req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return cred, c
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err != nil {
		return "other:" + err.Error()
	}
	return ""
}

func TestCredentialFormatAndParse(t *testing.T) {
	for i := 0; i < 200; i++ { // secrets often contain '_' and '-'
		id, _ := newClientID()
		secret, _ := newSecret()
		cred := FormatCredential(id, secret)
		if len(cred) != credentialLen || !strings.HasPrefix(cred, "wsa_") {
			t.Fatalf("bad credential %q", cred)
		}
		gotID, gotSecret, err := ParseCredential(cred)
		if err != nil || gotID != id || gotSecret != secret {
			t.Fatalf("round trip failed: %v", err)
		}
	}
	secret, _ := newSecret()
	for _, bad := range []string{"", "wsa_", "wsa_ABCDEF01_" + secret, "wsa_0123456_x" + secret, "wsa_01234567-" + secret, "wsx_01234567_" + secret, "wsa_01234567_" + secret + "A", "wsa_01234567_" + secret[:42] + "=", strings.Repeat("a", 64)} {
		if _, _, err := ParseCredential(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if !IsAgentCredential("Bearer wsa_x") || IsAgentCredential("Bearer "+strings.Repeat("a", 64)) {
		t.Fatal("IsAgentCredential")
	}
}

func TestNameAndScopeValidation(t *testing.T) {
	for _, ok := range []string{"a", "claude-axi", "agent-01", strings.Repeat("a", 32)} {
		if ValidName(ok) != nil {
			t.Fatalf("rejected %q", ok)
		}
	}
	for _, bad := range []string{"", "Agent", "a_b", "a b", "a.b", strings.Repeat("a", 33), "é"} {
		if ValidName(bad) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	scopes, err := ParseScopes()
	if err != nil || strings.Join(scopes, ",") != "read.chats,read.messages" {
		t.Fatalf("default scopes %v %v", scopes, err)
	}
	if _, err = ParseScopes("destructive"); err == nil {
		t.Fatal("granted destructive")
	}
	if _, err = ParseScopes("read.chats,admin"); err == nil {
		t.Fatal("granted unknown scope")
	}
	scopes, _ = ParseScopes("send,read.chats", "send")
	if strings.Join(scopes, ",") != "read.chats,send" {
		t.Fatalf("canonical order %v", scopes)
	}
	dir := privateDir(t)
	for _, s := range []string{ScopeSend, ScopeReact, ScopeEditOwn, ScopeChatState, ScopeGroupAdmin, ScopeCaptureManage} {
		if _, _, err = Grant(dir, GrantRequest{Name: "x", Scopes: []string{s}}, time.Now()); err == nil {
			t.Fatalf("%s granted without allowlist", s)
		}
	}
	if _, _, err = Grant(dir, GrantRequest{Name: "x", Chats: []string{"not a jid"}}, time.Now()); err == nil {
		t.Fatal("accepted invalid JID")
	}
	if _, _, err = Grant(dir, GrantRequest{Name: "x", RatePerMinute: MaxRatePerMinute + 1}, time.Now()); err == nil {
		t.Fatal("accepted huge rate")
	}
	grant(t, dir, GrantRequest{Name: "x"})
	if _, _, err = Grant(dir, GrantRequest{Name: "x"}, time.Now()); err == nil {
		t.Fatal("duplicate active name")
	}
	if _, err = Revoke(dir, "x", time.Now()); err != nil {
		t.Fatal(err)
	}
	grant(t, dir, GrantRequest{Name: "x"}) // name reusable after revoke
}

func TestHashOnlyStorageAndFormat(t *testing.T) {
	dir := privateDir(t)
	cred, c := grant(t, dir, GrantRequest{Name: "axi", Scopes: []string{"read.chats,send"}, Chats: []string{chatA}, Expires: time.Hour})
	_, secret, _ := ParseCredential(cred)
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), secret) || strings.Contains(string(data), cred) {
		t.Fatal("secret written to disk")
	}
	if !strings.Contains(string(data), hashSecret(secret)) {
		t.Fatal("hash missing")
	}
	var reg struct {
		Version int              `json:"version"`
		Clients []map[string]any `json:"clients"`
	}
	if err = json.Unmarshal(data, &reg); err != nil || reg.Version != 1 || len(reg.Clients) != 1 {
		t.Fatalf("format %v %s", err, data)
	}
	for _, key := range []string{"id", "name", "scopes", "chats", "rate_per_minute", "created_at", "expires_at", "secret_sha256"} {
		if _, ok := reg.Clients[0][key]; !ok {
			t.Fatalf("missing %s", key)
		}
	}
	if c.RatePerMinute != 60 || c.ExpiresAt == nil {
		t.Fatalf("defaults %+v", c)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatal("temp file left behind")
		}
	}
	clients, _ := List(dir)
	b, _ := json.Marshal(clients)
	if strings.Contains(string(b), hashSecret(secret)) || strings.Contains(string(b), "secret") {
		t.Fatal("List exposes hash")
	}
}

func TestPrivatePermissionEnforcement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ACL-based on Windows")
	}
	dir := privateDir(t)
	cred, _ := grant(t, dir, GrantRequest{Name: "axi"})
	path := filepath.Join(dir, FileName)
	if info, _ := os.Stat(path); info.Mode().Perm() != 0600 {
		t.Fatalf("mode %v", info.Mode())
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := List(dir); err == nil {
		t.Fatal("loaded a world-readable registry")
	}
	a := NewAuthorizer(dir)
	if _, err := a.Authenticate("Bearer " + cred); err == nil {
		t.Fatal("authenticated against a public registry")
	}
	if _, _, err := Grant(dir, GrantRequest{Name: "other"}, time.Now()); err == nil {
		t.Fatal("updated a public registry")
	}
	os.Chmod(path, 0600)
	if _, err := a.Authenticate("Bearer " + cred); err != nil {
		t.Fatal(err)
	}
	// Symlinked registries are refused.
	os.Rename(path, path+".real")
	os.Symlink(path+".real", path)
	if _, err := List(dir); err == nil {
		t.Fatal("followed symlink")
	}
}

func TestAuthenticate(t *testing.T) {
	dir := privateDir(t)
	cred, c := grant(t, dir, GrantRequest{Name: "axi"})
	a := NewAuthorizer(dir)
	got, err := a.Authenticate("Bearer " + cred)
	if err != nil || got.ID != c.ID || got.Name != "axi" {
		t.Fatalf("%v %+v", err, got)
	}
	legacy := strings.Repeat("ab", 32) // shape of api.token, send.token, approve.token
	for _, h := range []string{"", cred, "Basic " + cred, "Bearer " + legacy, "Bearer wsa_" + legacy, "bearer " + cred, "Bearer " + cred[:len(cred)-1] + "A", "Bearer " + strings.Replace(cred, c.ID, "00000000", 1)} {
		if h == "Bearer "+cred[:len(cred)-1]+"A" && strings.HasSuffix(cred, "A") {
			continue
		}
		_, err := a.Authenticate(h)
		var e *Error
		if !errors.As(err, &e) || e.Code != CodeUnauthorized || e.Status != 401 || e.Help == "" {
			t.Fatalf("header %q: %v", h, err)
		}
		if strings.Contains(e.Message+e.Help, cred) {
			t.Fatal("credential echoed")
		}
	}
	_, err = a.Authenticate("Bearer " + legacy)
	var e *Error
	errors.As(err, &e)
	if !strings.Contains(e.Message, "legacy") {
		t.Fatalf("legacy message %q", e.Message)
	}
}

func TestRevokedAndExpiredRejected(t *testing.T) {
	dir := privateDir(t)
	cred, _ := grant(t, dir, GrantRequest{Name: "axi"})
	short, _ := grant(t, dir, GrantRequest{Name: "short", Expires: time.Hour})
	a := NewAuthorizer(dir)
	if _, err := a.Authenticate("Bearer " + short); err != nil {
		t.Fatal(err)
	}
	a.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, err := a.Authenticate("Bearer " + short); code(err) != CodeUnauthorized {
		t.Fatalf("expired accepted: %v", err)
	}
	a.now = time.Now
	c, err := a.Authenticate("Bearer " + cred)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Revoke(dir, "axi", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Authenticate("Bearer " + cred); code(err) != CodeUnauthorized {
		t.Fatalf("revoked accepted: %v", err)
	}
	// A client authenticated before revocation loses access immediately.
	if err = a.Authorize(c, ScopeReadChats, ""); code(err) != CodeUnauthorized {
		t.Fatalf("revoked client authorized: %v", err)
	}
	if _, err = Revoke(dir, "axi", time.Now()); err == nil {
		t.Fatal("double revoke")
	}
}

func TestEachScopeAllowedAndDenied(t *testing.T) {
	dir := privateDir(t)
	a := NewAuthorizer(dir)
	for i, scope := range AllScopes {
		name := "c" + string(rune('a'+i))
		req := GrantRequest{Name: name, Scopes: []string{scope}}
		if RequiresAllowlist(scope) {
			req.Chats = []string{chatA}
		}
		cred, _ := grant(t, dir, req)
		c, err := a.Authenticate("Bearer " + cred)
		if err != nil {
			t.Fatal(err)
		}
		if err = a.Authorize(c, scope, chatA); err != nil {
			t.Fatalf("%s denied: %v", scope, err)
		}
		for _, other := range AllScopes {
			if other == scope {
				continue
			}
			err = a.Authorize(c, other, chatA)
			var e *Error
			if !errors.As(err, &e) || e.Code != CodeForbidden || e.Status != 403 {
				t.Fatalf("%s granted %s: %v", scope, other, err)
			}
			if !strings.Contains(e.Help, other) || !strings.Contains(e.Help, "watsagent agents grant "+name) {
				t.Fatalf("help %q", e.Help)
			}
		}
		if err = a.Authorize(c, "destructive", chatA); code(err) != CodeForbidden {
			t.Fatal("destructive authorized")
		}
	}
}

func TestAllowlistEnforcement(t *testing.T) {
	dir := privateDir(t)
	a := NewAuthorizer(dir)
	cred, _ := grant(t, dir, GrantRequest{Name: "writer", Scopes: []string{"read.chats,read.messages,send"}, Chats: []string{chatA}})
	c, _ := a.Authenticate("Bearer " + cred)
	if err := a.Authorize(c, ScopeSend, chatA); err != nil {
		t.Fatal(err)
	}
	if err := a.Authorize(c, ScopeSend, chatB); code(err) != CodeForbidden {
		t.Fatalf("send outside allowlist: %v", err)
	}
	var e *Error
	errors.As(a.Authorize(c, ScopeSend, chatB), &e)
	if !strings.Contains(e.Help, "--chat "+chatB) || !strings.Contains(e.Help, "--chat "+chatA) {
		t.Fatalf("help %q", e.Help)
	}
	if err := a.Authorize(c, ScopeSend, ""); code(err) != CodeForbidden {
		t.Fatal("send without chat")
	}
	// Reads are restricted to the allowlist when one is set.
	if err := a.Authorize(c, ScopeReadMessages, chatB); code(err) != CodeForbidden {
		t.Fatal("read outside allowlist")
	}
	if err := a.Authorize(c, ScopeReadMessages, chatA); err != nil {
		t.Fatal(err)
	}
	if err := a.Authorize(c, ScopeReadChats, ""); err != nil {
		t.Fatal("list reads must be permitted and filtered by the handler")
	}
	if c.AllowsChat(chatB) || !c.AllowsChat(chatA) {
		t.Fatal("AllowsChat")
	}
	// Without an allowlist, reads cover every chat.
	reader, _ := grant(t, dir, GrantRequest{Name: "reader"})
	r, _ := a.Authenticate("Bearer " + reader)
	if err := a.Authorize(r, ScopeReadMessages, chatB); err != nil || !r.AllowsChat(chatB) {
		t.Fatal(err)
	}
}

func TestRateLimit(t *testing.T) {
	dir := privateDir(t)
	a := NewAuthorizer(dir)
	now := time.Now()
	a.now = func() time.Time { return now }
	cred, _ := grant(t, dir, GrantRequest{Name: "slow", RatePerMinute: 3})
	other, _ := grant(t, dir, GrantRequest{Name: "other", RatePerMinute: 3})
	c, _ := a.Authenticate("Bearer " + cred)
	o, _ := a.Authenticate("Bearer " + other)
	for i := 0; i < 3; i++ {
		if err := a.Authorize(c, ScopeReadChats, ""); err != nil {
			t.Fatal(err)
		}
	}
	err := a.Authorize(c, ScopeReadChats, "")
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeRateLimited || e.Status != 429 || e.RetryAfter <= 0 || e.RetryAfter > 20*time.Second || !strings.Contains(e.Help, "--rate 6") {
		t.Fatalf("%v %+v", err, e)
	}
	if err = a.Authorize(o, ScopeReadChats, ""); err != nil {
		t.Fatal("rate limit is per client")
	}
	now = now.Add(21 * time.Second)
	if err = a.Authorize(c, ScopeReadChats, ""); err != nil {
		t.Fatalf("bucket did not refill: %v", err)
	}
	if err = a.Authorize(c, ScopeReadChats, ""); code(err) != CodeRateLimited {
		t.Fatal("refilled too much")
	}
}

func readAudit(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []map[string]any
	s := bufio.NewScanner(f)
	for s.Scan() {
		var m map[string]any
		if err := json.Unmarshal(s.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func TestAuditContentAndRotation(t *testing.T) {
	dir := privateDir(t)
	a := NewAuthorizer(dir)
	cred, _ := grant(t, dir, GrantRequest{Name: "writer", Scopes: []string{"read.messages,send"}, Chats: []string{chatA}})
	c, _ := a.Authenticate("Bearer " + cred)
	if err := a.AuthorizeAndAudit(c, ScopeSend, chatA, "MSGREF1", "req-1", true); err != nil {
		t.Fatal(err)
	}
	if err := a.AuthorizeAndAudit(c, ScopeSend, chatB, "", "req-2", true); code(err) != CodeForbidden {
		t.Fatal(err)
	}
	if err := a.AuthorizeAndAudit(c, ScopeReadMessages, chatA, "", "req-3", false); err != nil {
		t.Fatal(err)
	}
	if err := a.AuthorizeAndAudit(c, ScopeReadMessages, chatB, "", "req-4", false); code(err) != CodeForbidden {
		t.Fatal(err)
	}
	path := filepath.Join(dir, AuditFileName)
	entries := readAudit(t, path)
	if len(entries) != 3 {
		t.Fatalf("want 3 entries (allowed mutation, two denials), got %v", entries)
	}
	first := entries[0]
	if first["client_id"] != c.ID || first["client_name"] != "writer" || first["scope"] != "send" || first["chat"] != chatA || first["ref"] != "MSGREF1" || first["outcome"] != "allowed" || first["request_id"] != "req-1" {
		t.Fatalf("entry %v", first)
	}
	if ts, _ := time.Parse(time.RFC3339, first["time"].(string)); ts.IsZero() || !strings.HasSuffix(first["time"].(string), "Z") {
		t.Fatalf("time %v", first["time"])
	}
	if entries[1]["outcome"] != "denied" || entries[1]["error_code"] != "forbidden" || entries[2]["request_id"] != "req-4" {
		t.Fatalf("denials %v", entries[1:])
	}
	_, secret, _ := ParseCredential(cred)
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), hashSecret(secret)) || strings.Contains(string(raw), "body") || strings.Contains(string(raw), "text") {
		t.Fatal("audit leaks secrets or bodies")
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(path); info.Mode().Perm() != 0600 {
			t.Fatal("audit log not private")
		}
	}
	log := NewAuditLog(dir)
	log.maxBytes = 1024
	for i := 0; i < 60; i++ {
		if err := log.Append(AuditEntry{ClientName: "writer", Scope: "send", Chat: chatA, Ref: strings.Repeat("r", 1000), Outcome: OutcomeAllowed}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{AuditFileName, AuditFileName + ".1", AuditFileName + ".2"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.Size() > 1024 {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, AuditFileName+".3")); err == nil {
		t.Fatal("kept more than two old files")
	}
	if entries := readAudit(t, filepath.Join(dir, AuditFileName)); len(entries[0]["ref"].(string)) != 256 {
		t.Fatal("fields not truncated")
	}
	if err := log.Append(AuditEntry{Outcome: "maybe"}); err == nil {
		t.Fatal("accepted invalid outcome")
	}
}

func TestReloadOnChange(t *testing.T) {
	dir := privateDir(t)
	a := NewAuthorizer(dir)
	if _, err := a.Authenticate("Bearer " + FormatCredential("01234567", strings.Repeat("A", 43))); code(err) != CodeUnauthorized {
		t.Fatalf("missing registry: %v", err)
	}
	cred, _ := grant(t, dir, GrantRequest{Name: "axi"})
	c, err := a.Authenticate("Bearer " + cred)
	if err != nil {
		t.Fatalf("grant not picked up: %v", err)
	}
	if err = a.Authorize(c, ScopeObserve, ""); code(err) != CodeForbidden {
		t.Fatal("observe granted by default")
	}
	// Replace with broader scopes: the same cached *Client sees new scopes.
	Revoke(dir, "axi", time.Now())
	cred2, _ := grant(t, dir, GrantRequest{Name: "axi", Scopes: []string{"read.chats,observe"}})
	if _, err = a.Authenticate("Bearer " + cred); code(err) != CodeUnauthorized {
		t.Fatal("old credential still valid")
	}
	c2, err := a.Authenticate("Bearer " + cred2)
	if err != nil || a.Authorize(c2, ScopeObserve, "") != nil {
		t.Fatalf("reload: %v", err)
	}
}

func TestConcurrentGrantAndReload(t *testing.T) {
	dir := privateDir(t)
	a := NewAuthorizer(dir)
	var wg sync.WaitGroup
	creds := make([]string, 8)
	for i := range creds {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cred, _, err := Grant(dir, GrantRequest{Name: "c" + string(rune('a'+i))}, time.Now())
			if err != nil {
				t.Error(err)
			}
			creds[i] = cred
		}(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.Authenticate("Bearer " + FormatCredential("01234567", strings.Repeat("A", 43)))
		}()
	}
	wg.Wait()
	clients, err := List(dir)
	if err != nil || len(clients) != len(creds) {
		t.Fatalf("lost updates: %d %v", len(clients), err)
	}
	for _, cred := range creds {
		if _, err := a.Authenticate("Bearer " + cred); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMalformedRegistryFailsClosed(t *testing.T) {
	dir := privateDir(t)
	path := filepath.Join(dir, FileName)
	for _, body := range []string{"{", `{"version":3,"clients":[]}`, `{"version":1,"clients":[{"id":"zz","name":"x"}]}`, `{"version":1,"clients":[],"extra":1}`} {
		os.WriteFile(path, []byte(body), 0600)
		if _, err := List(dir); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}

func privateDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := localfs.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

// legacyOnDemand stores a credential the way wasync stored an on-demand agent
// before agents used every synced chat: no chats of its own, plus the chat
// grants a person approved one by one.
func legacyOnDemand(t *testing.T, dir, name string, scopes []string, grants ...ChatGrant) (string, Client) {
	t.Helper()
	cred, c := grant(t, dir, GrantRequest{Name: name, Scopes: scopes, Chats: []string{chatA}})
	if err := update(dir, func(reg *registry) error {
		for i := range reg.Clients {
			if reg.Clients[i].ID == c.ID {
				reg.Clients[i].Chats, reg.Clients[i].OnDemand, reg.Clients[i].Grants = []string{}, true, grants
				c = reg.Clients[i].Client
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return cred, c
}

func TestLegacyOnDemandClientKeepsOnlyTheChatsAPersonApproved(t *testing.T) {
	dir := privateDir(t)
	cred, c := legacyOnDemand(t, dir, "jit", []string{ScopeReadChats, ScopeReadMessages, ScopeSend}, ChatGrant{Chat: chatA, Scopes: []string{ScopeReadChats, ScopeReadMessages}, GrantedAt: time.Now().UTC().Truncate(time.Second)})
	if !c.OnDemand || !c.Restricted() || !c.AllowsChat(chatA) || c.AllowsChat(chatB) {
		t.Fatalf("client %+v", c)
	}
	a := NewAuthorizer(dir)
	client, err := a.Authenticate("Bearer " + cred)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Authorize(client, ScopeReadMessages, chatA); err != nil {
		t.Fatalf("read in an approved chat: %v", err)
	}
	for _, check := range []struct{ scope, chat string }{{ScopeSend, chatA}, {ScopeReadMessages, chatB}, {ScopeSend, chatB}} {
		err = a.Authorize(client, check.scope, check.chat)
		var e *Error
		if !errors.As(err, &e) || e.Status != 403 || strings.Contains(e.Help, "access request") || strings.Contains(e.Help, "--on-demand") {
			t.Fatalf("%s in %s: %v", check.scope, check.chat, err)
		}
		if check.scope == ScopeSend && !strings.Contains(e.Help, "watsagent-axi send-request --chat "+check.chat) {
			t.Fatalf("send help does not point at a send request: %q", e.Help)
		}
	}
	// A replacement keeps exactly the chats it was approved for, never more.
	if got := regrantCommand(&c, "", "", 0); !strings.Contains(got, "--chat "+chatA) || strings.Contains(got, "--synced-chats") || strings.Contains(got, "--on-demand") {
		t.Fatalf("regrant %q", got)
	}
}

func TestConnectedAgentUsesExactlyTheSyncedChats(t *testing.T) {
	dir := privateDir(t)
	req := ConnectRequest("codex", []string{chatA, chatA, " " + chatA, "not a jid"})
	cred, c := grant(t, dir, req)
	if !c.SyncedChats || c.OnDemand || strings.Join(c.Scopes, ",") != "read.chats,read.messages,send,react" || strings.Join(c.Chats, ",") != chatA {
		t.Fatalf("connected client %+v", c)
	}
	a := NewAuthorizer(dir)
	agent, err := a.Authenticate("Bearer " + cred)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{ScopeReadMessages, ScopeSend, ScopeReact} {
		if err = a.Authorize(agent, scope, chatA); err != nil {
			t.Fatalf("%s in a synced chat: %v", scope, err)
		}
	}
	if code(a.Authorize(agent, ScopeEditOwn, chatA)) != CodeForbidden {
		t.Fatal("editing is not off by default")
	}
	var e *Error
	if err = a.Authorize(agent, ScopeSend, chatB); !errors.As(err, &e) || e.Code != CodeForbidden || !strings.Contains(e.Help, "not synced") || !strings.Contains(e.Help, "send-request --chat "+chatB) || strings.Contains(e.Help, "agents grant") {
		t.Fatalf("send outside the synced chats: %v", err)
	}
	// Syncing a chat later lets the running agent use it at once.
	changed, err := SetSyncedChats(dir, []string{chatB, chatA})
	if err != nil || len(changed) != 1 || changed[0].Name != "codex" || strings.Join(changed[0].Chats, ",") != chatA+","+chatB {
		t.Fatalf("sync %+v %v", changed, err)
	}
	if err = a.Authorize(agent, ScopeReact, chatB); err != nil {
		t.Fatalf("react in a chat synced later: %v", err)
	}
	// Unsyncing a chat takes it away, reading included.
	if _, err = SetSyncedChats(dir, []string{chatB}); err != nil {
		t.Fatal(err)
	}
	if code(a.Authorize(agent, ScopeReadMessages, chatA)) != CodeForbidden || code(a.Authorize(agent, ScopeSend, chatA)) != CodeForbidden {
		t.Fatal("an unsynced chat is still usable")
	}
	// With nothing synced the agent uses no chat at all, not every chat.
	if _, err = SetSyncedChats(dir, nil); err != nil {
		t.Fatal(err)
	}
	if code(a.Authorize(agent, ScopeReadMessages, chatB)) != CodeForbidden || !mustActive(t, dir, "codex").Restricted() {
		t.Fatal("an agent with no synced chats can read")
	}
	if got := regrantCommand(mustActive(t, dir, "codex"), "", "", 0); !strings.Contains(got, "--synced-chats") || strings.Contains(got, "--chat") {
		t.Fatalf("regrant %q", got)
	}
}

func TestSetSyncedChatsChangesOnlySyncedCredentialsAndOnlyWhenNeeded(t *testing.T) {
	dir := privateDir(t)
	grant(t, dir, GrantRequest{Name: "fixed", Scopes: []string{ScopeSend}, Chats: []string{chatA}})
	grant(t, dir, GrantRequest{Name: "reader", Scopes: []string{ScopeReadChats}})
	grant(t, dir, ConnectRequest("gone", nil))
	if _, err := Revoke(dir, "gone", time.Now()); err != nil {
		t.Fatal(err)
	}
	if has, err := HasSyncedChats(dir); err != nil || has {
		t.Fatalf("only a revoked synced credential: %v %v", has, err)
	}
	grant(t, dir, ConnectRequest("codex", []string{chatA}))
	if has, err := HasSyncedChats(dir); err != nil || !has {
		t.Fatalf("has synced: %v %v", has, err)
	}
	before, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := SetSyncedChats(dir, []string{chatA}); err != nil || len(changed) != 0 {
		t.Fatalf("no change expected: %+v %v", changed, err)
	}
	after, _ := os.Stat(filepath.Join(dir, FileName))
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("an unchanged synced set rewrote agents.json")
	}
	if _, err = SetSyncedChats(dir, []string{chatB}); err != nil {
		t.Fatal(err)
	}
	clients, _ := List(dir)
	for _, c := range clients {
		switch c.Name {
		case "fixed":
			if strings.Join(c.Chats, ",") != chatA {
				t.Fatalf("a fixed allowlist followed the synced chats: %+v", c)
			}
		case "reader":
			if len(c.Chats) != 0 || c.Restricted() {
				t.Fatalf("an every-chat reader became restricted: %+v", c)
			}
		case "gone":
			if len(c.Chats) != 0 {
				t.Fatalf("a revoked credential was changed: %+v", c)
			}
		case "codex":
			if strings.Join(c.Chats, ",") != chatB {
				t.Fatalf("synced chats: %+v", c)
			}
		}
	}
}

func TestRegistryVersionMarksSyncedCredentialsAndOldFilesStillLoad(t *testing.T) {
	dir := privateDir(t)
	path := filepath.Join(dir, FileName)
	// agents.json as the previous release wrote it: an every-chat reader, an
	// allowlisted sender and an on-demand agent with one approved chat.
	old := `{"version":1,"clients":[
 {"id":"0123abcd","name":"reader","scopes":["read.chats","read.messages"],"chats":[],"rate_per_minute":60,"created_at":"2026-11-01T00:00:00Z","secret_sha256":"` + strings.Repeat("a", 64) + `"},
 {"id":"0123abce","name":"poster","scopes":["send"],"chats":["` + chatA + `"],"rate_per_minute":60,"created_at":"2026-11-01T00:00:00Z","secret_sha256":"` + strings.Repeat("b", 64) + `"},
 {"id":"0123abcf","name":"wasync-axi","scopes":["read.chats","read.messages"],"chats":[],"on_demand":true,"grants":[{"chat":"` + chatB + `","scopes":["read.chats","read.messages"],"granted_at":"2026-11-02T00:00:00Z","request_id":"r1"}],"rate_per_minute":60,"created_at":"2026-11-01T00:00:00Z","secret_sha256":"` + strings.Repeat("c", 64) + `"}]}
`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	clients, err := List(dir)
	if err != nil || len(clients) != 3 {
		t.Fatalf("old file: %v %v", clients, err)
	}
	for _, c := range clients {
		if c.SyncedChats {
			t.Fatalf("an old credential was turned into a synced-chats one: %+v", c)
		}
	}
	jit := mustActive(t, dir, "wasync-axi")
	if !jit.OnDemand || !jit.AllowsChat(chatB) || jit.AllowsChat(chatA) || !jit.AllowsChatScope(ScopeReadMessages, chatB) {
		t.Fatalf("on-demand agent changed: %+v", jit)
	}
	// Following the synced chats never touches the old credentials.
	if changed, err := SetSyncedChats(dir, []string{chatA, chatB}); err != nil || len(changed) != 0 {
		t.Fatalf("old credentials changed: %+v %v", changed, err)
	}
	// Any other write keeps version 1, so the previous release can still read it.
	if _, err = Revoke(dir, "reader", time.Now()); err != nil {
		t.Fatal(err)
	}
	if v := fileVersion(t, path); v != FileVersion {
		t.Fatalf("version %d without a synced credential", v)
	}
	grant(t, dir, ConnectRequest("codex", nil))
	if v := fileVersion(t, path); v != FileVersionSynced {
		t.Fatalf("version %d with a synced credential", v)
	}
	if after := mustActive(t, dir, "wasync-axi"); !after.OnDemand || len(after.Grants) != 1 || after.SyncedChats {
		t.Fatalf("on-demand agent changed by the upgrade: %+v", after)
	}
	for _, body := range []string{`{"version":3,"clients":[]}`, strings.Replace(old, `"on_demand":true`, `"on_demand":true,"synced_chats":true`, 1)} {
		os.WriteFile(path, []byte(body), 0o600)
		if _, err := List(dir); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}

func fileVersion(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reg struct {
		Version int `json:"version"`
	}
	if err = json.Unmarshal(data, &reg); err != nil {
		t.Fatal(err)
	}
	return reg.Version
}

func TestConnectEffectNamesTheAgentTheAbilitiesAndTheChats(t *testing.T) {
	got := GrantEffect("codex", ConnectScopes, []string{chatA, chatB}, true, 0)
	if got != `Approve: let the agent "codex" read, reply and react in every chat you sync in Watsagent (2 now) and any you sync later (it asks you before sending anywhere else)` {
		t.Fatalf("effect %q", got)
	}
	if got = GrantEffect("x", []string{ScopeReadChats}, nil, false, 0); !strings.Contains(got, "ALL chats") || !strings.Contains(got, "read.chats") {
		t.Fatalf("effect %q", got)
	}
}

func TestPreApprovedChatsKeepEveryScopeAndRateLimitCoversRequests(t *testing.T) {
	dir := privateDir(t)
	cred, _ := grant(t, dir, GrantRequest{Name: "mixed", Scopes: []string{"read.messages,send"}, Chats: []string{chatA}, RatePerMinute: 2})
	a := NewAuthorizer(dir)
	client, _ := a.Authenticate("Bearer " + cred)
	if a.Authorize(client, ScopeSend, chatA) != nil || a.Authorize(client, ScopeReadMessages, chatA) != nil {
		t.Fatal("pre-approved chat lost a scope")
	}
	if code(a.AllowRequest(client)) != CodeRateLimited {
		t.Fatal("requests without a scope are not rate limited")
	}
}

func mustActive(t *testing.T, dir, name string) *Client {
	t.Helper()
	c, err := ActiveByName(dir, name)
	if err != nil || c == nil {
		t.Fatalf("no client %s: %v", name, err)
	}
	return c
}

func TestListChatsAllowOnlyTheReadScopesTheCredentialHolds(t *testing.T) {
	dir := privateDir(t)
	cred, _ := grant(t, dir, GrantRequest{Name: "lister", Scopes: []string{"read.messages,read.media,send"}, SyncedChats: true})
	a := NewAuthorizer(dir)
	c, err := a.Authenticate("Bearer " + cred)
	if err != nil {
		t.Fatal(err)
	}
	c.ListChats = []string{chatA}
	if !c.AllowsChat(chatA) || c.AllowsChat(chatB) || strings.Join(c.AllowedChats(), ",") != chatA {
		t.Fatalf("list chat visibility: %+v", c)
	}
	for scope, want := range map[string]bool{ScopeReadMessages: true, ScopeReadChats: true, ScopeReadMedia: false, ScopeSend: false, ScopeObserve: false} {
		if c.AllowsChatScope(scope, chatA) != want {
			t.Fatalf("%s on a list chat: want %v", scope, want)
		}
	}
	if err = a.AuthorizeListRead(c, ScopeReadMessages, chatA, "ref1", "req1"); err != nil {
		t.Fatalf("list read: %v", err)
	}
	// It holds no read.chats, and media is never a list read.
	if code(a.AuthorizeListRead(c, ScopeReadChats, chatA, "", "req2")) != CodeForbidden || code(a.AuthorizeListRead(c, ScopeReadMedia, chatA, "", "req3")) != CodeForbidden {
		t.Fatal("a list read went beyond the read scopes the credential holds")
	}
	entries := readAudit(t, filepath.Join(dir, AuditFileName))
	if len(entries) != 3 || entries[0]["event"] != "read_list" || entries[0]["outcome"] != OutcomeAllowed || entries[0]["chat"] != chatA || entries[0]["ref"] != "ref1" || entries[1]["outcome"] != OutcomeDenied || entries[2]["outcome"] != OutcomeDenied {
		t.Fatalf("audit: %+v", entries)
	}
	// ListChats are never stored with the client.
	if got := mustActive(t, dir, "lister"); len(got.ListChats) != 0 {
		t.Fatalf("stored list chats: %+v", got)
	}
	if _, err = Revoke(dir, "lister", time.Now()); err != nil {
		t.Fatal(err)
	}
	if code(a.AuthorizeListRead(c, ScopeReadMessages, chatA, "", "req4")) != CodeUnauthorized {
		t.Fatal("a revoked agent read its list chat")
	}
}
