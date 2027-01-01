package api

import (
	"html/template"
	"net/http"
	"time"

	"github.com/gehariharan/wasync/internal/agentauth"
	"github.com/gehariharan/wasync/internal/buildinfo"
	"github.com/gehariharan/wasync/internal/linkstate"
	"github.com/gehariharan/wasync/internal/prefs"
	"github.com/gehariharan/wasync/internal/update"
)

// Settings holds everything the setup steps set, to change later: how wasync
// is used, how it looks, which chats sync and whether files are saved,
// start-at-login, the agents, the devices that may approve over the tailnet, where the data is,
// updates, the note that wasync is not WhatsApp, and Remove wasync.

type settingsData struct {
	uiData
	Paired    bool
	ShowChats bool
	SaveMedia bool
	// Appearance is "system", "light" or "dark".
	Appearance string
	Syncing    int
	Agents     int
	// Start-at-login.
	Service          string
	ServiceInstalled bool
	ServiceAvailable bool
	Quietly          string
	// Tailnet is on when the web app opens from other devices on the tailnet.
	Tailnet      bool
	TailnetHost  string
	TailnetLogin string
	Devices      []deviceRow
	// CanAddDevice is set on this computer when it can show the system prompt.
	CanAddDevice bool
	// DeviceCode is a code just made for setting up a device.
	DeviceCode string
	// Update is where updates stand; nil when this wasync cannot update.
	Update *update.Status
	// AutoUpdate is on when Watsagent checks for updates automatically.
	AutoUpdate bool
	// DataDir is the folder that holds everything wasync keeps.
	DataDir string
	Version string
	Note    string
}

func (h *handler) settingsPage(w http.ResponseWriter, r *http.Request, sess uiSession) {
	h.settingsView(w, r, sess, nil)
}

// settingsView renders Settings; tweak, when set, adds to what it shows.
func (h *handler) settingsView(w http.ResponseWriter, r *http.Request, sess uiSession, tweak func(*settingsData)) {
	d := &settingsData{uiData: uiData{CSRF: sess.csrf, Gate: h.confirmName(r), Title: "Settings", Remote: remoteLogin(r) != ""}, DataDir: h.dataDir, Version: buildinfo.Version, Note: notWhatsApp}
	h.noticeFrom(r, &d.uiData)
	account, err := h.store.Account(r.Context())
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	s, _ := h.prefs.Get()
	d.ShowChats, d.SaveMedia, d.AutoUpdate = !s.AgentOnly(), s.MediaOn(), s.AutoUpdateOn()
	d.Appearance = s.Theme
	if d.Appearance == "" {
		d.Appearance = themeSystem
	}
	if account != nil {
		d.Paired = h.activeDisconnect().Kind != linkstate.LoggedOut
		groups, err := h.store.GroupSummaries(r.Context(), account.ID)
		if err != nil {
			http.Error(w, "archive unavailable", http.StatusInternalServerError)
			return
		}
		for _, g := range groups {
			if g.PersonSynced() {
				d.Syncing++
			}
		}
	}
	if clients, err := agentauth.List(h.dataDir); err == nil {
		for i := range clients {
			if clients[i].Status(time.Now()) == "active" {
				d.Agents++
			}
		}
	}
	if h.service != nil && h.service.Where() != "" {
		d.ServiceAvailable, d.Service = true, h.service.Where()
		d.ServiceInstalled, _ = h.service.Installed()
		d.Quietly = quietly(d.Service)
	}
	if st, devices := h.remoteDevices(); st.Host != "" {
		d.Tailnet, d.TailnetHost, d.TailnetLogin = true, st.Host, st.Login
		d.Devices = deviceRows(devices)
		d.CanAddDevice = !d.Remote && h.human.Enabled()
	}
	if h.update != nil {
		st := h.update.Status()
		d.Update = &st
		if updateBusy(d.Update) {
			d.Refresh = 3
		}
	}
	if tweak != nil {
		tweak(d)
	}
	h.webRender(w, r, settingsTemplate, d)
}

// themeSystem is the Appearance choice that follows the system.
const themeSystem = "system"

// settingsChange saves a choice on the page: "Show my chats in wasync",
// Appearance, or "Save photos, videos and files". None lets an agent do
// more.
func (h *handler) settingsChange(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) {
		return
	}
	if r.PostForm.Get("action") == "theme" {
		h.themeChange(w, r)
		return
	}
	var on bool
	switch r.PostForm.Get("on") {
	case "true":
		on = true
	case "false":
	default:
		http.Error(w, `on must be "true" or "false"`, http.StatusBadRequest)
		return
	}
	var change func(*prefs.Settings)
	switch r.PostForm.Get("action") {
	case "chats":
		change = func(s *prefs.Settings) {
			s.Use = prefs.UseAgents
			if on {
				s.Use = prefs.UseChats
			}
		}
	case "media":
		change = func(s *prefs.Settings) { s.SaveMedia = &on }
	case "autoupdate":
		change = func(s *prefs.Settings) { s.AutoUpdate = &on }
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if _, err := h.prefs.Update(change); err != nil {
		h.uiBack(w, r, "failed")
		return
	}
	h.uiBack(w, r, "saved")
}

// themeChange saves Appearance: System, Light or Dark.
func (h *handler) themeChange(w http.ResponseWriter, r *http.Request) {
	theme := r.PostForm.Get("theme")
	switch theme {
	case themeSystem:
		theme = ""
	case prefs.ThemeLight, prefs.ThemeDark:
	default:
		http.Error(w, `theme must be "system", "light" or "dark"`, http.StatusBadRequest)
		return
	}
	if _, err := h.prefs.Update(func(s *prefs.Settings) { s.Theme = theme }); err != nil {
		h.uiBack(w, r, "failed")
		return
	}
	h.uiBack(w, r, "saved")
}

var settingsTemplate = template.Must(template.New("settings").Funcs(uiFuncs).Parse(uiHead + uiUpdateSection + `{{template "head" .}}
<header class="page-h"><h1>Settings</h1></header>
{{template "notice" .}}
<section class="group" id="use"><h2>General</h2><div class="rows">
<form method="post" action="/ui/settings" class="row"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="action" value="chats"><input type="hidden" name="on" value="{{not .ShowChats}}">
<span class="grow"><strong id="chats-label">Show my chats in Watsagent</strong><span class="cap">{{if .ShowChats}}Turn off to use it for your agents only.{{else}}Off: it is for your agents only, and shows no messages.{{end}}</span></span>
<button class="switch" role="switch" aria-checked="{{.ShowChats}}" aria-labelledby="chats-label"></button></form>
<form method="post" action="/ui/settings" class="row stack" id="appearance"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="action" value="theme">
<span class="grow"><strong id="theme-label">Appearance</strong></span>
<span class="seg" data-slide role="group" aria-labelledby="theme-label"><button name="theme" value="system" aria-pressed="{{eq .Appearance "system"}}">Automatic</button><button name="theme" value="light" aria-pressed="{{eq .Appearance "light"}}">Light</button><button name="theme" value="dark" aria-pressed="{{eq .Appearance "dark"}}">Dark</button></span></form>
{{if .ServiceAvailable}}{{if .Remote}}<div class="row" id="login"><span class="grow"><strong>Start when I log in</strong><span class="cap">Change it on the computer running Watsagent.</span></span><span class="val">{{if .ServiceInstalled}}On{{else}}Off{{end}}</span></div>
{{else}}<form method="post" action="/ui/setup/service" class="row" id="login"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="back" value="/ui/settings">
<span class="grow"><strong id="login-label">Start when I log in</strong><span class="cap">{{.Quietly}}</span></span>
<button class="switch" role="switch" aria-checked="{{.ServiceInstalled}}" aria-labelledby="login-label" name="action" value="{{if .ServiceInstalled}}remove{{else}}install{{end}}"></button></form>{{end}}{{end}}
</div></section>

<section class="group" id="chats"><h2>Chats</h2><div class="rows">
{{if .Paired}}<a class="row" href="/ui/chats/pick"><span class="grow"><strong>Choose chats</strong></span><span class="val">{{.Syncing}} syncing</span>{{template "icon" "chev"}}</a>{{else}}<div class="row"><span class="grow"><strong>No phone is linked</strong></span><a class="btn go" href="/ui/setup">Link your phone</a></div>{{end}}
<form method="post" action="/ui/settings" class="row"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="action" value="media"><input type="hidden" name="on" value="{{not .SaveMedia}}">
<span class="grow"><strong id="media-label">Save photos, videos and files</strong><span class="cap">{{if .SaveMedia}}New ones in the chats you sync are saved on this computer.{{else}}Off: they are listed in the chat, and you save the ones you want.{{end}}</span></span>
<button class="switch" role="switch" aria-checked="{{.SaveMedia}}" aria-labelledby="media-label"></button></form>
<a class="row" id="agents" href="/ui/agents"><span class="grow"><strong>Agents</strong></span><span class="val">{{.Agents}} connected</span>{{template "icon" "chev"}}</a>
</div></section>

{{if .Tailnet}}<section class="group" id="devices"><h2>{{if .Remote}}Approve from this device{{else}}Approve from your other devices{{end}}</h2><div class="rows">
{{range .Devices}}<form method="post" action="/ui/setup/devices" class="row" data-key="{{.ID}}"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="action" value="remove"><input type="hidden" name="id" value="{{.ID}}"><span class="grow"><strong>{{.Name}}</strong><span class="cap">Added {{.Added}}, last approved {{.Used}}</span></span><button class="quiet">Remove</button></form>
{{end}}
{{if .Remote}}<form method="post" action="/ui/passkey/begin" class="row ends"><input type="hidden" name="csrf" value="{{.CSRF}}">
<label class="field"><span>Code from the computer running Watsagent</span><input type="text" name="code" autocomplete="one-time-code" autocapitalize="characters" spellcheck="false" size="16" maxlength="20" required></label>
<label class="field"><span>Name this device</span><input type="text" name="name" maxlength="40" placeholder="My laptop"></label>
<button class="go">Set up this device</button><span class="cap">For a code, open Watsagent on that computer, then Settings, Add a device. A device that already has a passkey for Watsagent needs no setting up.</span></form>
{{else if .DeviceCode}}<div class="row ends"><p role="status">On the other device, open <code>https://{{.TailnetHost}}/ui/settings</code> and enter this code within 10 minutes. It works once.</p>
<p class="code-big">{{.DeviceCode}}</p></div>
{{else if .CanAddDevice}}<form method="post" action="/ui/setup/devices#devices" class="row"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="action" value="add"><span class="grow"><strong>Add a device</strong><span class="cap">Shows a one-time code to enter there</span></span><button data-wait="Waiting for {{.Gate}}">Get a code</button></form>
{{else}}<div class="row"><span class="grow bad-text">This computer cannot show a system confirmation, so devices cannot be added.</span></div>{{end}}
</div><p class="cap">Watsagent opens at <code>https://{{.TailnetHost}}/ui/</code> for {{.TailnetLogin}} on your tailnet. A device added here can approve what agents ask, with its own passkey each time.</p></section>{{end}}

{{template "update" .}}

<section class="group" id="about"><h2>About</h2><div class="rows">
<div class="row"><span class="grow"><strong>Watsagent {{.Version}}</strong><span class="cap">By <a href="https://gehariharan.com" target="_blank" rel="noopener">@gehariharan</a></span></span></div>
<form method="post" action="/ui/setup/folder" class="row" id="data"><input type="hidden" name="csrf" value="{{.CSRF}}"><span class="grow"><strong>Your data</strong><span class="cap"><code>{{.DataDir}}</code></span></span>{{if not .Remote}}<button>Show folder</button>{{end}}</form>
<details class="row fold"><summary>Not affiliated with WhatsApp or Meta</summary><p class="cap"><strong>Watsagent is not WhatsApp.</strong> {{.Note}}</p></details>
</div></section>

<section class="group" id="remove"><div class="rows">{{if .Remote}}<div class="row"><span class="grow"><strong>Remove Watsagent</strong><span class="cap">Do this on the computer running it.</span></span></div>{{else}}<a class="row" href="/ui/settings/remove"><span class="grow"><strong class="bad-text">Remove Watsagent</strong><span class="cap">Disconnects your agents and unlinks your phone. You choose whether your chats stay.</span></span>{{template "icon" "chev"}}</a>{{end}}</div></section>
{{template "foot" .}}`))
