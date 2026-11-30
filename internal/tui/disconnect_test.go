package tui

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/gehariharan/wasync/internal/linkstate"
	"github.com/gehariharan/wasync/internal/whatsapp"
)

func TestTUIDisconnectTopBannerAndConnectKeyBehavior(t *testing.T) {
	at := time.Date(2026, 11, 28, 10, 53, 0, 0, time.UTC)
	cases := []struct {
		kind          string
		wantBanner    string
		allowConnectC bool
	}{
		{linkstate.LoggedOut, "WhatsApp unlinked this computer", true},
		{linkstate.StreamReplaced, "WhatsApp session replaced elsewhere", true},
		{linkstate.TemporaryBan, "WhatsApp temporarily restricted this account", false},
		{linkstate.ClientOutdated, "WhatsApp rejected this Watsagent version", false},
		{linkstate.Other, "WhatsApp stopped syncing", true},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			m, _ := fixtureModel()
			m.width, m.height = 120, 30
			m.snapshot.Status = whatsapp.CaptureStatus{
				Connection: "attention required",
				Disconnect: linkstate.Disconnect{Kind: tc.kind, At: at},
			}
			view := m.View().Content
			lines := strings.Split(view, "\n")
			if len(lines) < 3 || !strings.Contains(lines[2], tc.wantBanner) {
				t.Fatalf("expected top banner %q on line 3, got:\n%s", tc.wantBanner, strings.Join(lines[:min(5, len(lines))], "\n"))
			}
			if len(lines) > m.height {
				t.Fatalf("view height %d exceeds %d", len(lines), m.height)
			}
			for _, line := range lines {
				if lipgloss.Width(line) > m.width {
					t.Fatalf("line overflows width %d", m.width)
				}
			}

			m2, cmd := update(m, key("c"))
			if tc.allowConnectC {
				if cmd == nil || !m2.networkBusy {
					t.Fatalf("%s: pressing c should start connect/relink", tc.kind)
				}
			} else {
				if cmd != nil || m2.networkBusy {
					t.Fatalf("%s: pressing c must not start connect/relink", tc.kind)
				}
			}
		})
	}

	// Transition back to normal clears the top disconnect banner.
	m, _ := fixtureModel()
	m.width, m.height = 120, 30
	m.snapshot.Status = whatsapp.CaptureStatus{Connection: "online", Paired: true}
	view := m.View().Content
	if strings.Contains(view, "WhatsApp unlinked") || strings.Contains(view, "  ! ") {
		t.Fatalf("disconnect banner remained after recovery:\n%s", view)
	}
}
