package api

import (
	"net/http"

	"github.com/gehariharan/wasync/internal/update"
)

// appStarted is how an owner started by the wasync app describes itself
// (internal/cli startedByApp).
const appStarted = "wasync app"

// The four setup steps (decision D1): link the phone, choose chats to sync,
// keep wasync running, connect an agent. They share a plain top bar and a
// centred stepper instead of the rail; the rail appears once setup is done.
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

// setupFrame is what the top bar and the stepper show.
type setupFrame struct {
	Steps []stepView
	// Status is the top bar's pill ("Running", "Waiting for your phone");
	// Tone colours it: "ok", "wait" or "bad".
	Status, Tone string
}

// setupFrameFor builds the frame for step current. Steps before it are done
// and can be gone back to; a later step opens only once a phone is linked.
func (h *handler) setupFrameFor(current int, paired bool) *setupFrame {
	f := &setupFrame{Status: "Running", Tone: "ok"}
	if !paired {
		f.Status, f.Tone = "Waiting for your phone", "wait"
	}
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

// updateBanner is the short banner every app page shows when a newer Watsagent
// release is available (or while an update is being installed).
type updateBanner struct {
	Version     string
	Page        string
	CanInstall  bool
	Instruction string
	State       string
	Percent     int
	HasTotal    bool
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
		return &updateBanner{
			Version:     s.Latest.Version,
			Page:        s.Latest.Page,
			CanInstall:  s.CanInstall,
			Instruction: s.Note,
			State:       s.State,
		}
	case update.StateDownloading, update.StateVerifying, update.StateInstalling:
		b := &updateBanner{Version: s.Latest.Version, Page: s.Latest.Page, State: s.State}
		if s.Progress != nil && s.Progress.Total > 0 {
			b.Percent, b.HasTotal = s.Progress.Percent(), true
		}
		return b
	}
	return nil
}
