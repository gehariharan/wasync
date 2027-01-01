package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"html/template"
	"net/http"

	"github.com/gehariharan/wasync/internal/humancheck"
	"github.com/gehariharan/wasync/internal/update"
)

// Updates are owner-only. The routes live in the web app, so they need a
// signed-in browser session (a one-time link from the approval credential, or
// the system prompt), never an agent credential or the archive token; and
// installing needs the operating system's own confirmation on the computer
// running wasync, as anything else that changes installed software does.
//
//	GET  /ui/update/progress  where updates stand (see update.Status)
//	POST /ui/update/check     ask GitHub for the newest release now
//	POST /ui/update/start     download, check, install and restart (confirmed)
//
// POST routes need the session's form token as the "csrf" form field or the
// X-Wasync-CSRF header. Besides the checks the owner asks for, the update
// manager checks GitHub's public release list in the background (see
// update.Manager.StartAuto): at start and about once a day while automatic
// checks are on, and for a required update even when they are off. A
// background check only shows a banner; installing still needs the owner.

// Updater is the running owner's update manager (internal/update.Manager).
type Updater interface {
	Status() update.Status
	Check(ctx context.Context) update.Status
	// Start installs version, the one the person confirmed.
	Start(version string) (update.Status, error)
}

const (
	updateProgressPath = "/ui/update/progress"
	updateCheckPath    = "/ui/update/check"
	updateStartPath    = "/ui/update/start"
	setupUpdatePath    = "/ui/setup/update"
)

// uiDispatchUpdate serves the update routes; it reports whether it did.
func (h *handler) uiDispatchUpdate(w http.ResponseWriter, r *http.Request, sess uiSession) bool {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == updateProgressPath:
		h.updateProgress(w, r)
	case r.Method == http.MethodPost && r.URL.Path == updateCheckPath:
		h.updateCheck(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == updateStartPath:
		h.updateStart(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == setupUpdatePath:
		h.setupUpdate(w, r, sess)
	default:
		return false
	}
	return true
}

// uiPostToken checks a JSON route's request-forgery token, sent as a header
// by a page script or as a form field.
func (h *handler) uiPostToken(w http.ResponseWriter, r *http.Request, sess uiSession) bool {
	token := r.Header.Get("X-Wasync-CSRF")
	if token == "" {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
		if err := r.ParseForm(); err == nil {
			token = r.PostForm.Get("csrf")
		}
	}
	if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(sess.csrf)) != 1 {
		fail(w, http.StatusForbidden, "invalid form token")
		return false
	}
	return true
}

func (h *handler) noUpdater(w http.ResponseWriter) bool {
	if h.update == nil {
		fail(w, http.StatusServiceUnavailable, "this Watsagent cannot check for updates")
		return true
	}
	return false
}

func (h *handler) updateProgress(w http.ResponseWriter, r *http.Request) {
	if h.noUpdater(w) {
		return
	}
	writeJSON(w, http.StatusOK, h.update.Status())
}

func (h *handler) updateCheck(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiPostToken(w, r, sess) || h.noUpdater(w) {
		return
	}
	writeJSON(w, http.StatusOK, h.update.Check(r.Context()))
}

func (h *handler) updateStart(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiPostToken(w, r, sess) || h.noUpdater(w) {
		return
	}
	status, err := h.startUpdate(r)
	if err != nil {
		code := http.StatusConflict
		var se statusError
		if errors.As(err, &se) {
			code = se.code
		}
		writeJSON(w, code, map[string]any{"error": err.Error(), "update": status})
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

// startUpdate checks there is an update to install and that the person at
// this computer confirms it, then starts it.
func (h *handler) startUpdate(r *http.Request) (update.Status, error) {
	status := h.update.Status()
	if remoteLogin(r) != "" {
		return status, statusError{code: http.StatusForbidden, msg: "update Watsagent on the computer running it", notice: "updhere"}
	}
	if !status.CanInstall || status.Latest == nil {
		return status, statusError{code: http.StatusConflict, msg: update.ErrNotReady.Error(), notice: "updnone"}
	}
	if !h.canConfirm(r) {
		return status, statusError{code: http.StatusServiceUnavailable, msg: "this computer cannot show a system confirmation, so Watsagent cannot update itself from here", notice: "nogate"}
	}
	prompt := "Approve: update Watsagent from " + humancheck.Clean(status.Current, 60) + " to " + humancheck.Clean(status.Latest.Version, 60) + ". Watsagent downloads it from GitHub, checks it, installs it and restarts."
	if err := h.confirmError(r.Context(), prompt); err != nil {
		return status, err
	}
	status, err := h.update.Start(status.Latest.Version)
	switch {
	case errors.Is(err, update.ErrBusy):
		return status, statusError{code: http.StatusConflict, msg: err.Error(), notice: "updbusy"}
	case err != nil:
		return status, statusError{code: http.StatusConflict, msg: err.Error(), notice: "updnone"}
	}
	return status, nil
}

// setupUpdate is the setup page's form: check for an update, or install it.
func (h *handler) setupUpdate(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) {
		return
	}
	if h.update == nil {
		h.uiBack(w, r, "failed")
		return
	}
	switch r.PostForm.Get("action") {
	case "check":
		h.update.Check(r.Context())
		h.uiBack(w, r, "")
	case "install":
		if _, err := h.startUpdate(r); err != nil {
			h.uiRefused(w, r, err, func(n string) { h.uiBack(w, r, n) })
			return
		}
		h.uiBack(w, r, "updstart")
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}

// uiUpdateSection is Settings' Updates section.
var uiUpdateSection = `{{define "update"}}{{with .Update}}<section class="group" id="update"><h2>Updates</h2><div class="rows">
{{if eq .State "downloading" "verifying" "installing"}}<div class="row" role="status"><span class="spin"></span><span class="grow"><strong>{{if eq .State "downloading"}}Downloading Watsagent {{.Latest.Version}}{{with .Progress}}{{if .Total}} ({{.Percent}}%){{end}}{{end}}{{else if eq .State "verifying"}}Checking the download{{else}}Installing{{end}}</strong>{{if eq .State "installing"}}<span class="cap">Watsagent restarts in a moment, and this page stops answering until it is back.</span>{{end}}</span></div>
{{else}}{{if and .Latest (eq .State "available")}}<div class="row"><span class="grow"><strong>Watsagent {{.Latest.Version}} is available</strong><span class="cap">{{if and .CanInstall $.Remote}}Update it on the computer running it.{{else if and .CanInstall (not $.Gate)}}This computer cannot show a system confirmation, so Watsagent cannot update itself here.{{else}}You have {{.Current}}.{{end}}{{if .Latest.Page}} <a href="{{.Latest.Page}}" target="_blank" rel="noopener">What is new</a>{{end}}</span></span>
{{if and .CanInstall $.Gate (not $.Remote)}}<form method="post" action="/ui/setup/update"><input type="hidden" name="csrf" value="{{$.CSRF}}"><button class="go" name="action" value="install" data-wait="Waiting for {{$.Gate}}">Update and restart</button></form>{{end}}</div>
{{else}}<div class="row"><span class="grow"><strong{{if eq .State "failed"}} class="bad-text"{{end}}>{{if eq .State "up-to-date"}}You have the newest version{{else if eq .State "failed"}}{{.Error}}{{else}}Version {{.Current}}{{end}}</strong>{{if .CheckedAt}}<span class="cap">Checked {{.CheckedAt.Local.Format "2 Jan 15:04"}}</span>{{end}}</span>
<form method="post" action="/ui/setup/update"><input type="hidden" name="csrf" value="{{$.CSRF}}"><button name="action" value="check">Check for updates</button></form></div>{{end}}{{end}}
<form method="post" action="/ui/settings" class="row"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="action" value="autoupdate"><input type="hidden" name="on" value="{{not $.AutoUpdate}}">
<span class="grow"><strong id="autoupdate-label">Check automatically</strong><span class="cap">About once a day, from GitHub's public list. No personal data is sent. Required updates are always checked for.</span></span>
<button class="switch" role="switch" aria-checked="{{$.AutoUpdate}}" aria-labelledby="autoupdate-label"></button></form></div>
{{with .LastResult}}{{if .OK}}<p class="cap">Updated from {{.From}} to {{.To}}. {{.Restart}}</p>{{else}}<p class="cap bad-text">The update to {{.To}} was not installed: {{.Error}} {{.Restart}}</p>{{end}}{{end}}
{{if .Note}}<p class="cap">{{.Note}}</p>{{end}}</section>{{end}}{{end}}`

// requiredUpdate reports whether the latest release declared a minimum
// supported version newer than this running copy.
func (h *handler) requiredUpdate() (update.Status, bool) {
	if h.update == nil {
		return update.Status{}, false
	}
	st := h.update.Status()
	if !st.Required {
		return update.Status{}, false
	}
	return st, true
}

type updateRequiredData struct {
	uiData
	Update update.Status
}

// serveUpdateRequired renders the blocking Update required screen instead of
// the normal app, and refuses non-update mutations with 426 Upgrade Required.
func (h *handler) serveUpdateRequired(w http.ResponseWriter, r *http.Request, sess uiSession, st update.Status) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Watsagent update required", http.StatusUpgradeRequired)
		return
	}
	d := &updateRequiredData{
		uiData: uiData{
			CSRF:           sess.csrf,
			Gate:           h.confirmName(r),
			Title:          "Update required",
			Remote:         remoteLogin(r) != "",
			UpdateRequired: true,
		},
		Update: st,
	}
	h.noticeFrom(r, &d.uiData)
	if updateBusy(&st) {
		d.Refresh = 3
	}
	h.webRender(w, r, updateRequiredTemplate, d)
}

var updateRequiredTemplate = template.Must(template.New("update-required").Funcs(uiFuncs).Parse(uiHead + `{{template "head" .}}
<div class="hello"><img class="brand-mark" src="/ui/icon.svg" alt="" width="56" height="56"><h1>Update required</h1>
{{template "notice" .}}
<p><strong>Watsagent {{.Update.Current}} is no longer supported.</strong>{{if .Update.MinVersion}} Version {{.Update.MinVersion}} or newer is required to continue.{{end}}</p>
{{with .Update.LastResult}}{{if not .OK}}<p class="bad-text">The update to {{.To}} was not installed: {{.Error}} {{.Restart}}</p>{{end}}{{end}}
{{if eq .Update.State "downloading" "verifying" "installing"}}
<p class="waiting" role="status"><span class="spin"></span>{{if eq .Update.State "downloading"}}Downloading Watsagent {{with .Update.Latest}}{{.Version}}{{end}}{{with .Update.Progress}}{{if .Total}} ({{.Percent}}%){{end}}{{end}}{{else if eq .Update.State "verifying"}}Checking the download{{else}}Installing. Watsagent restarts in a moment, and this page stops answering until it is back.{{end}}</p>
{{else}}
{{if eq .Update.State "failed"}}<p class="bad-text">{{.Update.Error}}</p>{{end}}
{{with .Update.Latest}}
{{if $.Update.CanInstall}}
{{if $.Remote}}<p class="mut">Update Watsagent on the computer running it.</p>
{{else if $.Gate}}<form method="post" action="/ui/setup/update"><input type="hidden" name="csrf" value="{{$.CSRF}}"><button class="go big" name="action" value="install" data-wait="Waiting for {{$.Gate}}">Install Watsagent {{.Version}}</button></form><p class="cap">Asks for {{$.Gate}}, then installs it and restarts.</p>
{{else}}<p class="bad-text">This computer cannot show a system confirmation, so Watsagent cannot update itself here.{{if .Page}} <a href="{{.Page}}" target="_blank" rel="noopener">Download Watsagent {{.Version}}</a>{{end}}</p>{{end}}
{{else}}
{{if $.Update.Note}}<p>{{$.Update.Note}}</p>{{end}}
{{if .Page}}<p><a class="btn go big" href="{{.Page}}" target="_blank" rel="noopener">Download Watsagent {{.Version}}</a></p>{{end}}
{{end}}
{{end}}
<form method="post" action="/ui/setup/update"><input type="hidden" name="csrf" value="{{$.CSRF}}"><button class="quiet" name="action" value="check">Check again</button></form>
{{end}}</div>
{{template "foot" .}}`))

// updateBusy reports whether an update is under way, so the page refreshes.
func updateBusy(s *update.Status) bool {
	if s == nil {
		return false
	}
	switch s.State {
	case update.StateChecking, update.StateDownloading, update.StateVerifying, update.StateInstalling:
		return true
	}
	return false
}
