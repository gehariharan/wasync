package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gehariharan/wasync/axi/internal/testutil"
)

func TestHomeBriefAndDoctorReportPermanentDisconnectsAndRecovery(t *testing.T) {
	cases := []struct {
		reason   string
		state    string
		detail   string
		wantHint string
	}{
		{
			reason:   "logged_out",
			state:    "unlinked",
			detail:   "WhatsApp unlinked this computer; the owner must relink in Watsagent; nothing new is being archived since 2026-11-28T10:53:00Z",
			wantHint: "open Watsagent to link again",
		},
		{
			reason:   "stream_replaced",
			state:    "attention_required",
			detail:   "WhatsApp session was replaced by another client; the owner must stop the other copy and reconnect in Watsagent; nothing new is being archived since 2026-11-28T10:53:00Z",
			wantHint: "stop any other copy",
		},
		{
			reason:   "temporary_ban",
			state:    "attention_required",
			detail:   "WhatsApp temporarily restricted this account; the owner must check WhatsApp on their phone and wait; nothing new is being archived since 2026-11-28T10:53:00Z",
			wantHint: "do not relink",
		},
		{
			reason:   "client_outdated",
			state:    "attention_required",
			detail:   "WhatsApp rejected this Watsagent version; the owner must update Watsagent; nothing new is being archived since 2026-11-28T10:53:00Z",
			wantHint: "update Watsagent",
		},
	}

	for _, tc := range cases {
		t.Run(tc.reason, func(t *testing.T) {
			diag := testutil.FakeDiagnostics("api")
			diag.Health = tc.state
			for i := range diag.Checks {
				if diag.Checks[i].Name == "health" {
					diag.Checks[i].Status = "fail"
					diag.Checks[i].Detail = tc.detail
					diag.Checks[i].Fix = "fix"
				}
			}
			h, srv := onlineHarness(t, diag)
			srv.Routes["/health/deep"] = testutil.Envelope(map[string]any{
				"state": tc.state, "owner_running": true, "connected": false,
				"disconnect_reason": tc.reason, "disconnected_at": "2026-11-28T10:53:00Z",
				"keepalive_failing": false, "archive_ready": true, "schema_version": 9,
				"open_gaps": 1, "history_jobs_active": 0, "capture_error": tc.detail,
			})
			srv.Routes["/chats"] = testutil.Envelope(map[string]any{"account_id": 1, "items": []any{}})

			// Home view (text & JSON)
			out, code := h.run(t)
			if code != ExitOK {
				t.Fatalf("home exit %d:\n%s", code, out)
			}
			mustContain(t, out, "warning:", tc.detail, "state: "+tc.state, tc.wantHint)

			jsonOut, code := h.run(t, "--json")
			if code != ExitOK {
				t.Fatalf("home --json exit %d:\n%s", code, jsonOut)
			}
			var homeObj map[string]any
			if err := json.Unmarshal([]byte(jsonOut), &homeObj); err != nil {
				t.Fatal(err)
			}
			if homeObj["warning"] != tc.detail {
				t.Fatalf("home --json warning = %v, want %q", homeObj["warning"], tc.detail)
			}

			// Brief view (used by session hooks and MCP whatsapp_status)
			brief, code := h.run(t, "--brief")
			if code != ExitOK {
				t.Fatalf("brief exit %d:\n%s", code, brief)
			}
			mustContain(t, brief, "whatsapp: "+tc.state, "warning:", tc.detail, tc.wantHint)

			// Doctor view (used by MCP whatsapp_doctor)
			doc, code := h.run(t, "doctor")
			if code != ExitError {
				t.Fatalf("doctor exit %d, want 1:\n%s", code, doc)
			}
			mustContain(t, doc, "state: "+tc.state, "disconnect_reason: "+tc.reason, "disconnected_at: \"2026-11-28T10:53:00Z\"", tc.detail)
		})
	}

	// Transition back to normal: no warning in home or brief.
	h, srv := onlineHarness(t, testutil.FakeDiagnostics("api"))
	srv.Routes["/chats"] = testutil.Envelope(map[string]any{"account_id": 1, "items": []any{}})
	brief, code := h.run(t, "--brief")
	if code != ExitOK || strings.Contains(brief, "warning:") || strings.Contains(brief, "unlinked") {
		t.Fatalf("healthy brief had unexpected warning:\n%s", brief)
	}
}

func TestOfflineBriefReportsPersistedDisconnectFromQueryDoctor(t *testing.T) {
	detail := "WhatsApp unlinked this computer; the owner must relink in Watsagent; nothing new is being archived since 2026-11-28T10:53:00Z"
	diag := testutil.FakeDiagnostics("query")
	diag.Health = "unlinked"
	for i := range diag.Checks {
		if diag.Checks[i].Name == "health" {
			diag.Checks[i].Status = "fail"
			diag.Checks[i].Detail = detail
			diag.Checks[i].Fix = "open Watsagent and link WhatsApp again"
		}
	}
	bin, log := testutil.FakeWasync(t, testutil.ModeOK)
	h := newHarness(t)
	h.env["WASYNC_BIN"] = bin
	testutil.FakeDoctorEnvelope(t, log, testutil.Envelope(map[string]any{
		"transport": "query", "wasync_version": "0.1.0", "distribution": "standalone", "os": "darwin", "arch": "arm64",
		"data_dir_private": true, "archive": diag.Archive, "paired": false, "owner": diag.Owner,
		"health": "unlinked", "disconnect": map[string]any{"kind": "logged_out", "at": "2026-11-28T10:53:00Z"},
		"disconnect_summary": detail, "agents_registry_private": true, "journal_available": true, "checks": diag.Checks,
	}))

	brief, code := h.run(t, "--brief")
	if code != ExitOK {
		t.Fatalf("offline brief exit %d:\n%s", code, brief)
	}
	mustContain(t, brief, "whatsapp: unlinked", detail)
}
