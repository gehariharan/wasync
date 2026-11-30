package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gehariharan/wasync/internal/firstopen"
	"github.com/gehariharan/wasync/internal/humancheck"
	"github.com/gehariharan/wasync/internal/linkstate"
	"github.com/gehariharan/wasync/internal/localfs"
	"github.com/gehariharan/wasync/internal/prefs"
	"github.com/gehariharan/wasync/internal/storage"
	"github.com/gehariharan/wasync/internal/whatsapp"
)

func TestQueryStatusAndDoctorReportPersistedPermanentDisconnects(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	if err := localfs.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, filepath.Join(dir, "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	account, err := store.UseAccount(ctx, "15550000000@s.whatsapp.net")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveGroups(ctx, account, []storage.Group{{ID: "g1@g.us", Name: "Family"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 11, 28, 10, 53, 0, 0, time.UTC)
	cases := []struct {
		kind        string
		wantConn    string
		wantHealth  string
		wantSummary string
	}{
		{linkstate.LoggedOut, "unlinked", "unlinked", "WhatsApp unlinked this computer"},
		{linkstate.StreamReplaced, "session_replaced", "attention_required", "replaced by another client"},
		{linkstate.TemporaryBan, "temporarily_restricted", "attention_required", "temporarily restricted this account"},
		{linkstate.ClientOutdated, "client_outdated", "attention_required", "must update Watsagent"},
		{linkstate.Other, "attention_required", "attention_required", "rejected the connection"},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			if err := linkstate.Record(dir, linkstate.Disconnect{Kind: tc.kind, At: at}); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			app := &App{Out: &out, Err: io.Discard}
			if err := app.Run(ctx, []string{"--data-dir", dir, "query", "status", "--v1"}); err != nil {
				t.Fatalf("query status: %v", err)
			}
			var statusEnv struct {
				Data storage.ArchiveSnapshot `json:"data"`
			}
			if err := json.Unmarshal(out.Bytes(), &statusEnv); err != nil {
				t.Fatalf("decode status: %v\n%s", err, out.String())
			}
			if statusEnv.Data.Connection != tc.wantConn || statusEnv.Data.DisconnectReason != tc.kind || statusEnv.Data.DisconnectedAt == nil || !statusEnv.Data.DisconnectedAt.Equal(at) || !strings.Contains(statusEnv.Data.DisconnectSummary, tc.wantSummary) {
				t.Fatalf("query status = %+v", statusEnv.Data)
			}

			out.Reset()
			if err := app.Run(ctx, []string{"--data-dir", dir, "query", "doctor"}); err != nil {
				t.Fatalf("query doctor: %v", err)
			}
			if !strings.Contains(out.String(), `"health":"`+tc.wantHealth+`"`) || !strings.Contains(out.String(), tc.wantSummary) {
				t.Fatalf("query doctor output = %s", out.String())
			}

			out.Reset()
			if err := app.Run(ctx, []string{"--data-dir", dir, "status"}); err != nil {
				t.Fatalf("status: %v", err)
			}
			if !strings.Contains(out.String(), tc.wantSummary) {
				t.Fatalf("watsagent status output = %s", out.String())
			}
		})
	}

	// Clearing the disconnect restores "unknown" offline connection and omits disconnect fields.
	if err := linkstate.Clear(dir); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	app := &App{Out: &out, Err: io.Discard}
	if err := app.Run(ctx, []string{"--data-dir", dir, "query", "status", "--v1"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"connection":"unknown"`) || strings.Contains(out.String(), "disconnect_reason") {
		t.Fatalf("cleared query status = %s", out.String())
	}
}

// dropClient simulates a connected WhatsApp client that loses its link mid-run,
// notifies once, and recovers via in-app LoginWithQR.
type dropClient struct {
	boundedSyncClient
	mu           sync.Mutex
	linked       bool
	status       whatsapp.CaptureStatus
	stateDir     string
	onDisconnect func(linkstate.Disconnect)
	connected    chan struct{}
	connectOnce  sync.Once
	scanned      chan struct{}
}

func (c *dropClient) ConfigureStateDir(dir string) { c.mu.Lock(); c.stateDir = dir; c.mu.Unlock() }
func (c *dropClient) ConfigureOnDisconnect(fn func(linkstate.Disconnect)) {
	c.mu.Lock()
	c.onDisconnect = fn
	c.mu.Unlock()
}
func (c *dropClient) Paired() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.linked }
func (c *dropClient) Status() whatsapp.CaptureStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

func (c *dropClient) Connect(ctx context.Context) error {
	c.mu.Lock()
	c.linked = true
	c.status = whatsapp.CaptureStatus{Connection: "online", Paired: true, AccountID: 1}
	c.mu.Unlock()
	c.connectOnce.Do(func() { close(c.connected) })
	return nil
}

func (c *dropClient) drop(kind string, at time.Time) {
	c.mu.Lock()
	d := linkstate.Disconnect{Kind: kind, At: at}
	c.status = whatsapp.CaptureStatus{Connection: "attention required", Paired: kind != linkstate.LoggedOut, Disconnect: d, AccountID: 1}
	if kind == linkstate.LoggedOut {
		c.linked = false
	}
	dir := c.stateDir
	cb := c.onDisconnect
	c.mu.Unlock()
	if dir != "" {
		_ = linkstate.Record(dir, d)
	}
	if cb != nil {
		cb(d)
	}
}

func (c *dropClient) LoginWithQR(ctx context.Context, display func(string)) error {
	display("2@RELINKEDINAPP")
	select {
	case <-c.scanned:
	case <-ctx.Done():
		return ctx.Err()
	}
	c.mu.Lock()
	c.linked = true
	c.status = whatsapp.CaptureStatus{Connection: "online", Paired: true, AccountID: 1}
	dir := c.stateDir
	c.mu.Unlock()
	if dir != "" {
		_ = linkstate.Clear(dir)
	}
	return nil
}

func TestServeNotifiesOnLoggedOutAndRelinksInAppBackToNormal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := localfs.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	_ = firstopen.Done(dir, time.Now().Add(-time.Hour))
	doneSetup := true
	_, _ = prefs.Open(dir).Update(func(s *prefs.Settings) { s.Use = prefs.UseAgents; s.SetupDone = &doneSetup })

	client := &dropClient{linked: true, connected: make(chan struct{}), scanned: make(chan struct{})}
	var noteMu sync.Mutex
	var notes []string
	var out bytes.Buffer
	app := &App{
		Out: &lockedWriter{w: &out}, Err: io.Discard,
		Human:      humancheck.NewGate(&humanStub{}),
		Notify:     func(_, text string) { noteMu.Lock(); notes = append(notes, text); noteMu.Unlock() },
		OpenClient: func(context.Context, string, *slog.Logger) (Client, error) { return client, nil },
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	apiAddr := "127.0.0.1:" + freePort(t)
	runDone := make(chan error, 1)
	go func() {
		runDone <- app.Run(ctx, []string{"--data-dir", dir, "--api-addr", apiAddr, "serve"})
	}()

	// Wait for serve to start and authenticate (a.NewLink is set before Connect runs).
	select {
	case <-client.connected:
	case err := <-runDone:
		t.Fatalf("serve exited early: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not become online")
	}

	// Simulate WhatsApp dropping the link while the service is running.
	droppedAt := time.Now().UTC().Truncate(time.Second)
	client.drop(linkstate.LoggedOut, droppedAt)

	noteMu.Lock()
	gotNotes := append([]string(nil), notes...)
	noteMu.Unlock()
	if len(gotNotes) != 1 || !strings.Contains(gotNotes[0], "WhatsApp unlinked this computer") {
		t.Fatalf("desktop notifications = %q, want one unlinked notification", gotNotes)
	}

	// Open a web session and verify /ui/ redirects to /ui/connection with relink button.
	jar := &simpleJarCLI{}
	browser := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	base := "http://" + apiAddr
	enterResp, err := browser.Get(app.NewLink("chats"))
	if err != nil {
		t.Fatal(err)
	}
	enterResp.Body.Close()
	if enterResp.Header.Get("Location") != "/ui/connection" {
		t.Fatalf("NewLink('chats') redirected to %q, want /ui/connection", enterResp.Header.Get("Location"))
	}

	res, err := browser.Get(base + "/ui/connection")
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, _ := io.ReadAll(res.Body)
	res.Body.Close()
	page := string(bodyBytes)
	if !strings.Contains(page, "WhatsApp unlinked this computer") || !strings.Contains(page, "Link WhatsApp again") {
		t.Fatalf("connection page:\n%s", page)
	}
	i := strings.Index(page, `name="csrf" value="`) + len(`name="csrf" value="`)
	csrf := page[i : i+strings.Index(page[i:], `"`)]

	// Click "Link WhatsApp again" -> QR appears inline.
	postRes, err := browser.PostForm(base+"/ui/connection/relink", url.Values{"csrf": {csrf}})
	if err != nil {
		t.Fatal(err)
	}
	postRes.Body.Close()

	qrSeen := false
	for tries := 0; tries < 80; tries++ {
		r, err := browser.Get(base + "/ui/connection?from=relink")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if strings.Contains(string(b), "<svg") {
			qrSeen = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !qrSeen {
		t.Fatal("QR code never appeared after clicking Link WhatsApp again")
	}

	// Scan the QR -> transitions back to normal and clears persisted disconnect.
	close(client.scanned)
	recovered := false
	for tries := 0; tries < 80; tries++ {
		r, err := browser.Get(base + "/ui/connection?from=relink")
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode == http.StatusSeeOther && r.Header.Get("Location") == "/ui/home?n=relinked" {
			recovered = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !recovered {
		t.Fatal("app did not transition back to normal home after relinking")
	}
	if _, ok := linkstate.Read(dir); ok {
		t.Fatal("persisted disconnect remained after relinking")
	}

	cancel()
	if err := <-runDone; err != nil {
		t.Fatalf("serve exit: %v", err)
	}
}

func openRealClient(ctx context.Context, path string, log *slog.Logger) (Client, error) {
	return whatsapp.Open(ctx, path, log)
}

func TestServeShowsUnlinkedScreenWhenAnEarlierReleaseSawTheLogout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := filepath.Join(t.TempDir(), "data")
	if err := localfs.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	_ = firstopen.Done(dir, time.Now().Add(-time.Hour))
	doneSetup := true
	_, _ = prefs.Open(dir).Update(func(s *prefs.Settings) { s.Use = prefs.UseAgents; s.SetupDone = &doneSetup })

	// The archive belongs to an account that received messages, but session.db
	// has no device: WhatsApp logged this computer out under an earlier release,
	// which neither kept the device nor wrote connection-state.json.
	store, err := storage.Open(ctx, filepath.Join(dir, "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	account, err := store.UseAccount(ctx, "15550000000@s.whatsapp.net")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveGroups(ctx, account, []storage.Group{{ID: "g1@g.us", Name: "Family"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetEnabled(ctx, account, []string{"g1@g.us"}, true); err != nil {
		t.Fatal(err)
	}
	beforeLast := time.Now().Add(-time.Millisecond)
	if _, err := store.Apply(ctx, account, []storage.Message{{GroupID: "g1@g.us", MessageID: "LAST", Timestamp: time.Now(), Type: "text", Text: "hi", Source: "live"}}); err != nil {
		t.Fatal(err)
	}
	afterLast := time.Now()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)

	// serve prints its "Local API" line only after it has set app.NewLink, so
	// waiting for that line through a locked writer orders the read below.
	said := &lockedBuffer{}
	app := &App{Out: said, Err: io.Discard, Human: humancheck.NewGate(&humanStub{}), OpenClient: openRealClient}
	apiAddr := "127.0.0.1:" + freePort(t)
	runDone := make(chan error, 1)
	go func() { runDone <- app.Run(ctx, []string{"--data-dir", dir, "--api-addr", apiAddr, "serve"}) }()

	jar := &simpleJarCLI{}
	browser := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var enter *http.Response
	for deadline := time.Now().Add(10 * time.Second); ; {
		select {
		case err := <-runDone:
			t.Fatalf("serve exited instead of staying up for relinking: %v", err)
		default:
		}
		if strings.Contains(said.String(), "Local API") {
			if enter, err = browser.Get(app.NewLink("chats")); err == nil {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("serve did not start its local API")
		}
		time.Sleep(25 * time.Millisecond)
	}
	enter.Body.Close()
	if enter.Header.Get("Location") != "/ui/connection" {
		t.Fatalf("NewLink('chats') redirected to %q, want /ui/connection", enter.Header.Get("Location"))
	}
	res, err := browser.Get("http://" + apiAddr + "/ui/connection")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(page), "WhatsApp unlinked this computer") || !strings.Contains(string(page), "Link WhatsApp again") {
		t.Fatalf("connection page:\n%s", page)
	}

	d, ok := linkstate.Read(dir)
	if !ok || d.Kind != linkstate.LoggedOut {
		t.Fatalf("recorded disconnect = %+v ok=%v, want logged_out", d, ok)
	}
	if d.At.Before(beforeLast.Truncate(time.Millisecond)) || d.At.After(afterLast) {
		t.Fatalf("disconnect time %v is not the last received message (between %v and %v)", d.At, beforeLast, afterLast)
	}

	cancel()
	if err := <-runDone; err != nil {
		t.Fatalf("serve exit: %v", err)
	}
}

func TestServeOnFreshInstallKeepsFirstRunAndRecordsNoUnlink(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := localfs.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	app := &App{Out: io.Discard, Err: io.Discard, Human: humancheck.NewGate(&humanStub{}), OpenClient: openRealClient}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := app.Run(ctx, []string{"--data-dir", dir, "--api-addr", "127.0.0.1:" + freePort(t), "serve"})
	if err == nil || !strings.Contains(err.Error(), "pair using watsagent login first") {
		t.Fatalf("serve on a fresh install = %v, want the first-run pairing error", err)
	}
	if d, ok := linkstate.Read(dir); ok {
		t.Fatalf("fresh install recorded a disconnect: %+v", d)
	}
}

func TestServeAfterADeliberateLogoutAsksToPairWithoutAnUnlinkAlert(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	if err := localfs.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, filepath.Join(dir, "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UseAccount(ctx, "15550000000@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// The owner unlinked on purpose: session.db holds no device and the
	// connection state carries the sign-out note.
	if err := linkstate.RecordSignedOut(dir, time.Now()); err != nil {
		t.Fatal(err)
	}

	app := &App{Out: io.Discard, Err: io.Discard, Human: humancheck.NewGate(&humanStub{}), OpenClient: openRealClient}
	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err = app.Run(runCtx, []string{"--data-dir", dir, "--api-addr", "127.0.0.1:" + freePort(t), "serve"})
	if err == nil || !strings.Contains(err.Error(), "pair using watsagent login first") {
		t.Fatalf("serve after a deliberate logout = %v, want the pairing error", err)
	}
	if d, ok := linkstate.Read(dir); ok {
		t.Fatalf("deliberate logout was recorded as a disconnect: %+v", d)
	}

	var out bytes.Buffer
	app = &App{Out: &out, Err: io.Discard}
	if err := app.Run(ctx, []string{"--data-dir", dir, "query", "status", "--v1"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "disconnect_reason") || strings.Contains(out.String(), "unlinked this computer") {
		t.Fatalf("query status after a deliberate logout = %s", out.String())
	}
}
