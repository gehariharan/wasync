package api

import (
	"context"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gehariharan/wasync/internal/agentauth"
	"github.com/gehariharan/wasync/internal/axicred"
	"github.com/gehariharan/wasync/internal/firstopen"
	"github.com/gehariharan/wasync/internal/prefs"
	linking "github.com/gehariharan/wasync/internal/setup"
)

// The setup steps walk a first-time person through what the terminal used to,
// in four steps (decision D1): link WhatsApp by QR code and say how wasync
// will be used, choose chats to sync, keep wasync running, and connect an
// agent. Like every page here they need no script and are not a security
// boundary: choices that widen what an agent can do still end in the
// operating system's confirmation prompt (or a passkey, from another device
// on the tailnet). /ui/setup itself leads to the step that is due; once setup
// is done it opens Settings, which holds everything the steps set.

func (h *handler) axiCredentialPath() (string, error) {
	if h.axiPath != nil {
		return h.axiPath()
	}
	return axicred.Path(os.Getenv)
}

// linkState is where linking the phone stands.
type linkState struct {
	Paired, Pairing bool
	QR              template.HTML
	Failure         string
	// Linking is false for an owner that does not link phones (a terminal UI).
	Linking bool
}

func (h *handler) linkState(r *http.Request) (linkState, error) {
	account, err := h.store.Account(r.Context())
	if err != nil {
		return linkState{}, err
	}
	snap := h.setup.Snapshot()
	// While this page links WhatsApp, only the live link counts: an archive
	// kept from an unlinked device must not hide the code to scan again.
	st := linkState{Paired: snap.Paired || (h.setup == nil && account != nil), Failure: snap.Failure, Linking: h.setup != nil}
	if !st.Paired && snap.QR != "" {
		if svg, err := linking.SVG(snap.QR); err == nil {
			st.QR, st.Pairing = template.HTML(svg), true // the SVG is drawn here from numbers, not from page input
		}
	}
	return st, nil
}

// recordSetupStart records, once, whether this installation still has the
// setup steps ahead of it. One that has no record and whose phone is already
// linked was set up before the steps existed, so it never sees them.
func (h *handler) recordSetupStart(ctx context.Context) {
	if s, err := h.prefs.Get(); err != nil || s.SetupDone != nil {
		return
	}
	account, err := h.store.Account(ctx)
	if err != nil {
		return
	}
	done := account != nil
	_, _ = h.prefs.Update(func(s *prefs.Settings) {
		if s.SetupDone == nil {
			s.SetupDone = &done
		}
	})
}

// reachedStep records step n as reached while setup is unfinished.
func (h *handler) reachedStep(n int) {
	if s, err := h.prefs.Get(); err != nil || !s.SettingUp() || s.SetupStep >= n {
		return
	}
	_, _ = h.prefs.Update(func(s *prefs.Settings) { s.SetupStep = max(s.SetupStep, n) })
}

// setupRoute leads /ui/setup to the step that is due: the First open screen
// once, then linking until a phone is linked, then the steps until setup is
// done, at the furthest step reached once step 1 saved how wasync will be
// used, and Settings after that.
func (h *handler) setupRoute(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if h.activeDisconnect().Active() {
		http.Redirect(w, r, connectionPath, http.StatusSeeOther)
		return
	}
	to := "/ui/settings"
	st, err := h.linkState(r)
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	settings, _ := h.prefs.Get()
	switch pending, _ := firstopen.Pending(h.dataDir); {
	case remoteLogin(r) != "":
		// Another device only sets itself up to approve, under Settings.
	case pending:
		to = welcomePath
	case !st.Paired:
		to = "/ui/setup/link"
	case settings.SettingUp() && settings.Use == "":
		to = "/ui/setup/link" // linked: the step asks how Watsagent will be used
	case settings.SettingUp():
		to = setupSteps[min(max(settings.SetupStep, stepChats), stepAgent)-1].path
	}
	if n := r.URL.Query().Get("n"); n != "" {
		to += "?n=" + url.QueryEscape(n)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

type linkData struct {
	uiData
	linkState
	Use string
}

// linkStep is step 1: the QR code to scan, and once linked, how wasync will
// be used ("For my AI agents only" or "Also read my chats here").
func (h *handler) linkStep(w http.ResponseWriter, r *http.Request, sess uiSession) {
	st, err := h.linkState(r)
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	d := &linkData{uiData: uiData{CSRF: sess.csrf, Title: "Link your phone", Setup: h.setupFrameFor(stepLink, st.Paired)}, linkState: st}
	h.noticeFrom(r, &d.uiData)
	if !st.Paired && h.setup != nil && (st.Pairing || st.Failure == "") {
		d.Refresh = 3 // the code changes, and the scan moves this page on
	}
	if st.Paired {
		d.View = "use"
	}
	s, _ := h.prefs.Get()
	switch d.Use = s.Use; d.Use {
	case prefs.UseAgents, prefs.UseChats:
	default:
		d.Use = prefs.UseAgents // the first choice; nothing is saved until Continue
	}
	h.webRender(w, r, linkTemplate, d)
}

// setupUse saves how wasync will be used and moves on to choosing chats.
func (h *handler) setupUse(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) {
		return
	}
	use := r.PostForm.Get("use")
	if use != prefs.UseAgents && use != prefs.UseChats {
		http.Redirect(w, r, "/ui/setup/link?n=invalid", http.StatusSeeOther)
		return
	}
	if _, err := h.prefs.Update(func(s *prefs.Settings) { s.Use = use }); err != nil {
		http.Redirect(w, r, "/ui/setup/link?n=failed", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/ui/setup/chats", http.StatusSeeOther)
}

type runningData struct {
	uiData
	Available, On, Remote bool
	Where, Quietly        string
}

// quietly says where wasync waits once its window is closed.
func quietly(where string) string {
	if strings.Contains(where, "Windows") {
		return "Runs quietly in the notification area."
	}
	return "Runs quietly in the menu bar."
}

// runningStep is step 3: start wasync when the person logs in.
func (h *handler) runningStep(w http.ResponseWriter, r *http.Request, sess uiSession) {
	h.reachedStep(stepRunning)
	d := &runningData{uiData: uiData{CSRF: sess.csrf, Title: "Keep it running", Setup: h.setupFrameFor(stepRunning, true)}, Remote: remoteLogin(r) != ""}
	h.noticeFrom(r, &d.uiData)
	if h.service != nil && h.service.Where() != "" {
		d.Available, d.Where = true, h.service.Where()
		d.On, _ = h.service.Installed()
		d.Quietly = quietly(d.Where)
	}
	h.webRender(w, r, runningTemplate, d)
}

// setupFinish marks setup done and opens the app's first page.
func (h *handler) setupFinish(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) {
		return
	}
	done := true
	if _, err := h.prefs.Update(func(s *prefs.Settings) { s.SetupDone, s.SetupStep = &done, 0 }); err != nil {
		http.Redirect(w, r, "/ui/setup/agent?n=failed", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, h.homePath(), http.StatusSeeOther)
}

// noticeFrom shows the notice a redirect named.
func (h *handler) noticeFrom(r *http.Request, d *uiData) {
	if n, ok := notices[r.URL.Query().Get("n")]; ok {
		d.Notice, d.NoticeOK = n.text, n.ok
	}
}

// backPages are the pages a form may name in its "back" field to return to.
var backPages = map[string]bool{"/ui/settings": true, "/ui/setup/running": true, "/ui/setup/agent": true, "/ui/agents/connect": true}

// formBack is where a setup or settings form returns: the page it names, or Settings.
func formBack(r *http.Request) string {
	if b := r.PostForm.Get("back"); backPages[b] {
		return b
	}
	return "/ui/settings"
}

// setupAgent creates an agent credential and saves it where wasync-axi reads
// it, so the secret is never shown on the page. It needs the system prompt.
func (h *handler) setupAgent(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) {
		return
	}
	account, err := h.store.Account(r.Context())
	if err != nil || account == nil {
		h.uiBack(w, r, "unpaired")
		return
	}
	if !h.canConfirm(r) {
		h.uiBack(w, r, noGate(r))
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("name"))
	if agentauth.ValidName(name) != nil {
		h.uiBack(w, r, "badname")
		return
	}
	if existing, err := agentauth.ActiveByName(h.dataDir, name); err != nil {
		h.uiBack(w, r, "failed")
		return
	} else if existing != nil {
		h.uiBack(w, r, "exists")
		return
	}
	path, err := h.axiCredentialPath()
	if err != nil {
		h.uiBack(w, r, "failed")
		return
	}
	if saved, err := axicred.Existing(path); err != nil {
		h.uiBack(w, r, "failed")
		return
	} else if saved != "" && r.PostForm.Get("replace") != "yes" {
		h.uiBack(w, r, "replace")
		return
	}
	// Read, reply and react in every synced chat, now and later, until
	// revoked. Sending anywhere else waits for the person to approve that
	// one message.
	synced, err := syncedChats(r.Context(), h.store, h.dataDir)
	if err != nil {
		h.uiBack(w, r, "failed")
		return
	}
	req := agentauth.ConnectRequest(name, synced)
	if agentauth.ValidateGrant(req) != nil {
		h.uiBack(w, r, "invalid")
		return
	}
	if err := h.confirmError(r.Context(), agentauth.GrantEffect(name, req.Scopes, synced, true, 0)); err != nil {
		h.uiRefused(w, r, err, func(n string) { h.uiBack(w, r, n) })
		return
	}
	credential, client, err := agentauth.Grant(h.dataDir, req, time.Now())
	if err != nil {
		h.uiBack(w, r, "failed")
		return
	}
	_ = agentauth.NewAuditLog(h.dataDir).Append(agentauth.AuditEntry{Event: "grant", ClientID: client.ID, ClientName: client.Name, Scope: strings.Join(client.Scopes, ","), Outcome: agentauth.OutcomeAllowed})
	if err := axicred.Save(path, credential); err != nil {
		// A credential nobody can read is worse than none: take it back.
		_, _ = agentauth.Revoke(h.dataDir, name, time.Now())
		h.uiBack(w, r, "failed")
		return
	}
	h.uiBack(w, r, "connected")
}

// setupFolder opens the data folder in the file manager of the computer
// running wasync. It is only for the person at that computer: from another
// device it would open a window nobody there sees.
func (h *handler) setupFolder(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) {
		return
	}
	if remoteLogin(r) != "" {
		h.uiBack(w, r, "folderhere")
		return
	}
	if err := h.showFolder(h.dataDir); err != nil {
		h.uiBack(w, r, "nofolder")
		return
	}
	h.uiBack(w, r, "")
}

// setupLink asks for a new pairing code after linking stopped.
func (h *handler) setupLink(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) {
		return
	}
	to := "/ui/setup/link"
	if h.setup.Retry() {
		to += "?n=newcode"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// setupService turns start-at-login on or off. Neither asks for the system
// prompt; setLoginItem says why.
func (h *handler) setupService(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) || h.service == nil {
		return
	}
	var on bool
	switch r.PostForm.Get("action") {
	case "install":
		on = true
	case "remove":
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if err := h.setLoginItem(r, on); err != nil {
		h.uiRefused(w, r, err, func(n string) { h.uiBack(w, r, n) })
		return
	}
	if on {
		h.uiBack(w, r, "loginon")
	} else {
		h.uiBack(w, r, "loginoff")
	}
}

// uiQR is the code to scan and how to scan it, for linking and linking again.
const uiQR = `{{define "qr"}}<div class="qr-row"><div class="qr">{{.}}</div>
<div><ol class="steps"><li>Open WhatsApp on your phone</li><li>Go to Settings, then Linked devices</li><li>Tap Link a device and scan this code</li></ol>
<p class="waiting" role="status"><span class="spin"></span>Waiting for your phone</p></div></div>{{end}}`

var linkTemplate = template.Must(template.New("link").Funcs(uiFuncs).Parse(uiHead + uiQR + `{{template "head" .}}
{{if .Paired}}<header class="stage-h"><h1>How will you use Watsagent?</h1><p class="lead">Your phone is linked. You can change this later in Settings.</p></header>
{{template "notice" .}}
<form method="post" action="/ui/setup/use"><input type="hidden" name="csrf" value="{{.CSRF}}">
<label class="choice"><input type="radio" name="use" value="agents"{{if eq .Use "agents"}} checked{{end}}><span><strong>For my AI agents only</strong><span class="cap">Agents use the chats you choose. You keep reading WhatsApp on your phone.</span></span></label>
<label class="choice"><input type="radio" name="use" value="chats"{{if eq .Use "chats"}} checked{{end}}><span><strong>Also read my chats here</strong><span class="cap">The chats you choose show up in Watsagent too, and you can answer them.</span></span></label>
<div class="foot"><span></span><button class="go big">Continue</button></div>
</form>
{{else}}<header class="stage-h"><h1>Link your phone</h1></header>
{{template "notice" .}}
{{if .Pairing}}{{template "qr" .QR}}
{{else if .Failure}}<p class="notice bad">{{.Failure}}</p>
<form method="post" action="/ui/setup/link"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="go big">Get a new code</button></form>
{{else if .Linking}}<p class="waiting" role="status"><span class="spin"></span>Getting a code from WhatsApp</p>
{{else}}<p class="notice bad">This Watsagent is not linking a phone. Quit it and open the Watsagent app to link one.</p>{{end}}
{{end}}
{{template "foot" .}}`))

var runningTemplate = template.Must(template.New("running").Funcs(uiFuncs).Parse(uiHead + `{{template "head" .}}
<header class="stage-h"><h1>Keep Watsagent running</h1><p class="lead">It keeps your chats up to date and answers your agents only while it runs.</p></header>
{{template "notice" .}}
<div class="rows">
{{if not .Available}}<div class="row"><span class="grow">On this computer Watsagent runs while its window or terminal is open.</span></div>
{{else if .Remote}}<div class="row"><span class="grow"><strong>Start when I log in</strong><span class="cap">Change it on the computer running Watsagent.</span></span><span class="val">{{if .On}}On{{else}}Off{{end}}</span></div>
{{else}}<form method="post" action="/ui/setup/service" class="row"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="back" value="/ui/setup/running">
<span class="grow"><strong id="login-label">Start when I log in</strong><span class="cap">{{.Quietly}}</span></span>
<button class="switch" role="switch" aria-checked="{{.On}}" aria-labelledby="login-label" name="action" value="{{if .On}}remove{{else}}install{{end}}"></button></form>{{end}}
</div>
<div class="foot"><a class="btn quiet" href="/ui/setup/chats">Back</a><a class="btn go big" href="/ui/setup/agent">Continue</a></div>
{{template "foot" .}}`))
