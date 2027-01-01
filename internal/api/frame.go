package api

import (
	"net/http"

	"github.com/gehariharan/wasync/internal/update"
)

// appStarted is how an owner started by the wasync app describes itself
// (internal/cli startedByApp).
const appStarted = "wasync app"

// The four setup steps (decision D1): link the phone, choose chats to sync,
// keep wasync running, connect an agent. They share one centred column under
// a line that fills up step by step; the sidebar appears once setup is done.
const (
	stepLink = iota + 1
	stepChats
	stepRunning
	stepAgent
)

var setupSteps = []struct {
	label, path string
}{
	{"Link", "/ui/setup/link"},
	{"Chats", "/ui/setup/chats"},
	{"Keep running", "/ui/setup/running"},
	{"Agent", "/ui/setup/agent"},
}

// stepView is one step in the stepper.
type stepView struct {
	N             int
	Label, Href   string
	Done, Current bool
}

// setupFrame is what the line above a setup step shows; At is the step's number.
type setupFrame struct {
	Steps []stepView
	At    int
}

// setupFrameFor builds the frame for step current. Steps before it are done
// and can be gone back to; a later step opens only once a phone is linked.
func (h *handler) setupFrameFor(current int, paired bool) *setupFrame {
	f := &setupFrame{At: current}
	for i, s := range setupSteps {
		n := i + 1
		v := stepView{N: n, Label: s.label, Done: n < current, Current: n == current}
		if n != current && (paired || n == stepLink) {
			v.Href = s.path
		}
		f.Steps = append(f.Steps, v)
	}
	return f
}

// agentOnly reports whether wasync is used for AI agents only, so its own
// chat screens are hidden. A damaged settings file keeps the default.
func (h *handler) agentOnly() bool {
	s, _ := h.prefs.Get()
	return s.AgentOnly()
}

// homePath is where the app opens once set up: Home for agents only, the
// chats otherwise.
func (h *handler) homePath() string {
	if h.agentOnly() {
		return "/ui/home"
	}
	return "/ui/chats"
}

// updateBanner is the sidebar's note when a newer Watsagent
// release is available (or while an update is being installed).
type updateBanner struct {
	Version    string
	CanInstall bool
	State      string
	Percent    int
	HasTotal   bool
}

func (h *handler) updateBanner(r *http.Request) *updateBanner {
	if h.update == nil || r.URL.Path == "/ui/settings" {
		return nil
	}
	s := h.update.Status()
	if s.Latest == nil {
		return nil
	}
	switch s.State {
	case update.StateAvailable:
		return &updateBanner{Version: s.Latest.Version, CanInstall: s.CanInstall, State: s.State}
	case update.StateDownloading, update.StateVerifying, update.StateInstalling:
		b := &updateBanner{Version: s.Latest.Version, State: s.State}
		if s.Progress != nil && s.Progress.Total > 0 {
			b.Percent, b.HasTotal = s.Progress.Percent(), true
		}
		return b
	}
	return nil
}
