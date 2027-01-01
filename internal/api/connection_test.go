package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gehariharan/wasync/internal/linkstate"
	"github.com/gehariharan/wasync/internal/prefs"
	"github.com/gehariharan/wasync/internal/query"
	linking "github.com/gehariharan/wasync/internal/setup"
	"github.com/gehariharan/wasync/internal/whatsapp"
)

func TestConnectionScreenAllPermanentDisconnectStatesAndRecovery(t *testing.T) {
	at := time.Date(2026, 11, 28, 10, 53, 0, 0, time.UTC)
	var mu sync.Mutex
	curStatus := whatsapp.CaptureStatus{Connection: "online", Paired: true}
	setStatus := func(s whatsapp.CaptureStatus) {
		mu.Lock()
		curStatus = s
		mu.Unlock()
	}
	getStatus := func() whatsapp.CaptureStatus {
		mu.Lock()
		defer mu.Unlock()
		return curStatus
	}

	setupState := &linking.State{}
	setupState.SetPaired()
	var relinkCalls, reconnectCalls atomic.Int32
	var reconnectErr error

	f, c, csrf := newConnectFixture(t, true, func(o *Owner) {
		o.Status = getStatus
		o.Setup = setupState
		o.Paired = func() bool { return getStatus().Paired }
		o.Relink = func() bool {
			relinkCalls.Add(1)
			setupState.StartLinking()
			setupState.SetQR("2@RELINKQR")
			return true
		}
		o.Reconnect = func() error {
			reconnectCalls.Add(1)
			if reconnectErr != nil {
				return reconnectErr
			}
			setStatus(whatsapp.CaptureStatus{Connection: "online", Paired: true})
			return nil
		}
	})
	done := true
	_, _ = prefs.Open(f.dir).Update(func(s *prefs.Settings) {
		s.Use = prefs.UseAgents
		s.SetupDone = &done
	})

	// 1. LoggedOut: Home, /, /ui/setup, and /ui/chats redirect straight to /ui/connection.
	setStatus(whatsapp.CaptureStatus{
		Connection: "attention required",
		Error:      whatsapp.ErrUnlinked.Error(),
		Paired:     false,
		Disconnect: linkstate.Disconnect{Kind: linkstate.LoggedOut, At: at},
	})
	setupState.SetUnlinked()

	for _, path := range []string{"/ui/", "/ui/home", "/ui/setup"} {
		code, _, hd := c.get(path)
		if code != http.StatusSeeOther || hd.Get("Location") != connectionPath {
			t.Fatalf("GET %s = %d Location=%q, want 303 %s", path, code, hd.Get("Location"), connectionPath)
		}
	}
	code, page, _ := c.get(connectionPath)
	if code != 200 {
		t.Fatalf("GET %s = %d", connectionPath, code)
	}
	for _, want := range []string{"WhatsApp unlinked this computer", "saved messages are kept", "Link WhatsApp again", `action="/ui/connection/relink"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("logged_out screen lacks %q:\n%s", want, page)
		}
	}
	// The sidebar says so in red and leads to the way back; Settings offers it too.
	_, settings, _ := c.get("/ui/settings")
	for _, want := range []string{`<a class="side-state" href="/ui/connection" role="status"><span class="dot bad"></span>Not connected</a>`, "No phone is linked"} {
		if !strings.Contains(settings, want) {
			t.Fatalf("settings lacks %q:\n%s", want, settings)
		}
	}

	// Clicking "Link WhatsApp again" starts QR pairing inline.
	code, _, hd := c.post(connectionRelinkPath, url.Values{"csrf": {csrf}})
	if code != http.StatusSeeOther || !strings.HasPrefix(hd.Get("Location"), connectionPath) {
		t.Fatalf("POST relink = %d %v", code, hd)
	}
	if relinkCalls.Load() != 1 {
		t.Fatalf("relinkCalls = %d, want 1", relinkCalls.Load())
	}
	_, page, _ = c.get(connectionPath + "?from=relink")
	if !strings.Contains(page, "<svg") || !strings.Contains(page, "Waiting for your phone") || !strings.Contains(page, `http-equiv="refresh"`) {
		t.Fatalf("relinking QR page missing QR or refresh:\n%s", page)
	}

	// Phone scans QR -> Connected clears disconnect -> next refresh redirects back to normal Home.
	setStatus(whatsapp.CaptureStatus{Connection: "online", Paired: true})
	setupState.SetPaired()
	code, _, hd = c.get(connectionPath + "?from=relink")
	if code != http.StatusSeeOther || hd.Get("Location") != "/ui/home?n=relinked" {
		t.Fatalf("after relink: %d Location=%q", code, hd.Get("Location"))
	}
	code, homePage, _ := c.get("/ui/home?n=relinked")
	if code != 200 || !strings.Contains(homePage, "WhatsApp linked again") || strings.Contains(homePage, "dot bad") {
		t.Fatalf("normal home after relink: %d\n%s", code, homePage)
	}

	// 2. TemporaryBan: tells user to check phone and wait; MUST NOT offer relink or call relink/reconnect.
	setStatus(whatsapp.CaptureStatus{
		Connection: "attention required",
		Paired:     true,
		Disconnect: linkstate.Disconnect{Kind: linkstate.TemporaryBan, At: at},
	})
	_, page, _ = c.get(connectionPath)
	for _, want := range []string{"WhatsApp temporarily restricted this account", "Check WhatsApp on your phone and wait", "View saved archive", "/ui/home?stay=1"} {
		if !strings.Contains(page, want) {
			t.Fatalf("temporary_ban lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "/ui/connection/relink") || strings.Contains(page, "Link WhatsApp again") {
		t.Fatalf("temporary_ban must never offer relink:\n%s", page)
	}
	beforeRelink, beforeReconnect := relinkCalls.Load(), reconnectCalls.Load()
	_, _, _ = c.post(connectionRelinkPath, url.Values{"csrf": {csrf}})
	_, _, _ = c.post(connectionReconnectPath, url.Values{"csrf": {csrf}})
	if relinkCalls.Load() != beforeRelink || reconnectCalls.Load() != beforeReconnect {
		t.Fatal("temporary_ban accepted relink or reconnect POST")
	}
	// Clicking "View saved archive" lets them view Home without redirecting back.
	code, homeStay, _ := c.get("/ui/home?stay=1")
	if code != 200 || !strings.Contains(homeStay, "WhatsApp temporarily restricted this account.") {
		t.Fatalf("home?stay=1: %d\n%s", code, homeStay)
	}

	// 3. ClientOutdated: offers Check for updates -> /ui/settings#update, never relink.
	setStatus(whatsapp.CaptureStatus{
		Connection: "attention required",
		Paired:     true,
		Disconnect: linkstate.Disconnect{Kind: linkstate.ClientOutdated, At: at},
	})
	_, page, _ = c.get(connectionPath)
	for _, want := range []string{"Update Watsagent to reconnect", "Check for updates", "/ui/settings#update"} {
		if !strings.Contains(page, want) {
			t.Fatalf("client_outdated lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "/ui/connection/relink") {
		t.Fatalf("client_outdated must not offer relink:\n%s", page)
	}

	// 4. StreamReplaced: offers Reconnect (not relink), and reconnect transitions back to normal.
	setStatus(whatsapp.CaptureStatus{
		Connection: "attention required",
		Paired:     true,
		Disconnect: linkstate.Disconnect{Kind: linkstate.StreamReplaced, At: at},
	})
	_, page, _ = c.get(connectionPath)
	for _, want := range []string{"WhatsApp session replaced elsewhere", "Reconnect", `action="/ui/connection/reconnect"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("stream_replaced lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "/ui/connection/relink") {
		t.Fatalf("stream_replaced must not offer relink:\n%s", page)
	}
	_, _, _ = c.post(connectionReconnectPath, url.Values{"csrf": {csrf}})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && getStatus().Disconnect.Active() {
		time.Sleep(10 * time.Millisecond)
	}
	if getStatus().Disconnect.Active() || reconnectCalls.Load() != beforeReconnect+1 {
		t.Fatalf("reconnect did not recover: status=%+v calls=%d", getStatus(), reconnectCalls.Load())
	}
	code, _, hd = c.get(connectionPath + "?from=reconnect")
	if code != http.StatusSeeOther || hd.Get("Location") != "/ui/home?n=reconnected" {
		t.Fatalf("after reconnect: %d Location=%q", code, hd.Get("Location"))
	}
}

func TestV1HealthAndDiagnosticsReportEveryPermanentDisconnect(t *testing.T) {
	f := setup(t)
	live := &liveStatus{}
	g := f.withStatus(t, live.get)
	at := time.Date(2026, 11, 28, 10, 53, 0, 0, time.UTC)

	cases := []struct {
		kind        string
		wantState   string
		wantPaired  bool
		wantSnippet string
	}{
		{linkstate.LoggedOut, query.StateUnlinked, false, "WhatsApp unlinked this computer; the owner must relink in Watsagent; nothing new is being archived since 2026-11-28T10:53:00Z"},
		{linkstate.StreamReplaced, query.StateAttentionRequired, true, "replaced by another client"},
		{linkstate.TemporaryBan, query.StateAttentionRequired, true, "check WhatsApp on their phone and wait"},
		{linkstate.ClientOutdated, query.StateAttentionRequired, true, "must update Watsagent"},
		{linkstate.Other, query.StateAttentionRequired, true, "rejected the connection"},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			live.set(whatsapp.CaptureStatus{
				Connection: "attention required",
				Paired:     tc.wantPaired,
				Disconnect: linkstate.Disconnect{Kind: tc.kind, At: at},
			})
			res, body := g.v1(t, "GET", "/api/v1/health/deep", f.agent)
			if res.StatusCode != 200 {
				t.Fatalf("health/deep: %d %s", res.StatusCode, body)
			}
			hd := decodeV1[query.HealthDeep](t, body)
			if hd.State != tc.wantState || hd.Connected || hd.DisconnectReason != tc.kind || hd.DisconnectedAt == nil || !hd.DisconnectedAt.Equal(at) {
				t.Fatalf("health/deep = %+v", hd)
			}
			if hd.CaptureError == nil || !strings.Contains(*hd.CaptureError, tc.wantSnippet) {
				t.Fatalf("capture_error = %v, want %q", hd.CaptureError, tc.wantSnippet)
			}

			res, body = g.v1(t, "GET", "/api/v1/diagnostics", f.agent)
			if res.StatusCode != 200 {
				t.Fatalf("diagnostics: %d %s", res.StatusCode, body)
			}
			diag := decodeV1[query.Diagnostics](t, body)
			if diag.Health != tc.wantState || diag.Disconnect == nil || diag.Disconnect.Kind != tc.kind || !strings.Contains(diag.DisconnectSummary, tc.wantSnippet) {
				t.Fatalf("diagnostics = %+v", diag)
			}
			if diag.Paired == nil || *diag.Paired != tc.wantPaired {
				t.Fatalf("paired = %v, want %v", diag.Paired, tc.wantPaired)
			}
			var healthCheck *query.DiagnosticCheck
			for i := range diag.Checks {
				if diag.Checks[i].Name == "health" {
					healthCheck = &diag.Checks[i]
				}
			}
			if healthCheck == nil || healthCheck.Status != "fail" || !strings.Contains(healthCheck.Detail, tc.wantSnippet) || healthCheck.Fix == "" {
				t.Fatalf("health check = %+v", healthCheck)
			}
		})
	}

	// Back to normal clears disconnect fields from health/deep and diagnostics.
	live.set(whatsapp.CaptureStatus{Connection: "online", Paired: true})
	_, body := g.v1(t, "GET", "/api/v1/health/deep", f.agent)
	var raw map[string]any
	_ = json.Unmarshal([]byte(body), &raw)
	data := raw["data"].(map[string]any)
	if data["state"] != "online" || data["connected"] != true || data["disconnect_reason"] != nil {
		t.Fatalf("recovered health/deep = %s", body)
	}
	_ = context.Background()
}
