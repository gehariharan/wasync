package api

import (
	"context"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"net/http"
	"time"

	"github.com/gehariharan/wasync/internal/agentauth"
)

// Open pages follow along: app.js asks livePath every couple of seconds
// whether anything a screen shows has changed, and only then loads the page
// again, in the background, and changes what differs. The answer is one short
// token and never says what changed.

const (
	livePath = "/ui/api/live"
	// idleHeader marks a request a page made by itself with nobody at it. It
	// can only make a request count for less: it never extends a session.
	idleHeader = "Watsagent-Idle"
)

// liveToken stands for everything the screens are drawn from that can change
// without the person doing anything here: messages, requests, agents, the
// connection, settings, linking and updates.
func (h *handler) liveToken(ctx context.Context) string {
	sum := fnv.New64a()
	if h.store != nil {
		if j, err := h.store.Journal(ctx); err == nil {
			fmt.Fprint(sum, j.Epoch, j.Head)
		}
		if a, err := h.store.Account(ctx); err == nil && a != nil {
			fmt.Fprint(sum, "|", a.ID)
			if h.approvals != nil {
				for _, p := range h.approvals.PendingList(a.ID) {
					fmt.Fprint(sum, "|", p.ID)
				}
			}
		}
	}
	if h.status != nil {
		s := h.status()
		fmt.Fprint(sum, "|", s.Connection, s.Disconnect.Kind)
	}
	if h.prefs != nil {
		s, _ := h.prefs.Get()
		fmt.Fprint(sum, "|", s.Use, s.Theme, s.MediaOn(), s.AutoUpdateOn())
	}
	if h.setup != nil {
		s := h.setup.Snapshot()
		fmt.Fprint(sum, "|", s.Paired, s.Linking, s.QR, s.Failure)
	}
	clients, _ := agentauth.List(h.dataDir)
	now := time.Now()
	for i := range clients {
		fmt.Fprint(sum, "|", clients[i].ID, clients[i].Status(now), clients[i].Scopes, h.agents.LastSeen(clients[i].ID).IsZero())
	}
	if h.update != nil {
		s := h.update.Status()
		fmt.Fprint(sum, "|", s.State, s.Latest != nil)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// livePage answers livePath.
func (h *handler) livePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"live": h.liveToken(r.Context())})
}

// connectionState is the sidebar's last line, in a word or two, and its tone:
// "" when all is well, "wait" or "bad".
func (h *handler) connectionState() (string, string) {
	if h.activeDisconnect().Active() {
		return "Not connected", "bad"
	}
	if h.status == nil {
		return "Offline", "wait"
	}
	switch h.status().Connection {
	case "online", "":
		return "Connected", ""
	case "connecting", "reconnecting":
		return "Connecting", "wait"
	case "pairing":
		return "Waiting for phone", "wait"
	default: // offline, or browsing the archive without a connection
		return "Offline", "wait"
	}
}
