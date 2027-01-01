package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gehariharan/wasync/internal/firstopen"
	"github.com/gehariharan/wasync/internal/linkstate"
)

// The approval page is a plain server-rendered page on the same loopback
// listener, with no script. It is a convenience for people without a terminal,
// not a security boundary: a program that can reach the listener can open the
// page too, so the page never approves anything by itself. Every approval it
// forwards still waits for the operating system's confirmation prompt, which
// only the person at the computer can answer. When the computer has no such
// prompt the page is read-only for approvals.

const (
	uiLinkPath = "/api/ui/link"
	// uiApprovalsPath is the approval page; the app itself opens on Chats.
	uiApprovalsPath = "/ui/approvals"
	uiCookie        = "wasync_ui"
	uiLinkTTL       = 2 * time.Minute
	// uiSessionTTL is how long a session lasts without a request; each request
	// starts it again, up to uiSessionMax after signing in.
	uiSessionTTL = 30 * time.Minute
	uiSessionMax = 12 * time.Hour
	uiMaxTokens  = 8
)

type uiSession struct {
	csrf    string
	started time.Time
	expires time.Time
	// login is the Tailscale login a remote session belongs to; "" for a
	// session opened on this computer with a one-time link.
	login string
}

// uiState holds single-use sign-in links and the sessions they were swapped for.
// It lives in memory only, so restarting the owner signs everyone out.
type uiState struct {
	mu       sync.Mutex
	links    map[string]time.Time
	sessions map[string]uiSession
}

func token() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic("random source unavailable: " + err.Error())
	}
	return hex.EncodeToString(b)
}

func (s *uiState) prune(now time.Time) {
	for k, t := range s.links {
		if now.After(t) {
			delete(s.links, k)
		}
	}
	for k, v := range s.sessions {
		if now.After(v.expires) {
			delete(s.sessions, k)
		}
	}
}

// newLink returns a one-time address that opens the approval page. It works
// once, for two minutes.
func (s *uiState) newLink() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.prune(now)
	if s.links == nil {
		s.links = map[string]time.Time{}
	}
	if len(s.links) >= uiMaxTokens {
		for k := range s.links {
			delete(s.links, k)
			break
		}
	}
	t := token()
	s.links[t] = now.Add(uiLinkTTL)
	return t
}

// enter swaps a sign-in link for a session and returns its cookie value.
func (s *uiState) enter(link string) (cookie string, sess uiSession, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.prune(now)
	expiry, found := s.links[link]
	if !found || now.After(expiry) {
		return "", uiSession{}, false
	}
	delete(s.links, link)
	cookie, sess = s.add(now, "")
	return cookie, sess, true
}

// start opens a session for a remote browser whose Tailscale login was checked.
func (s *uiState) start(login string) (cookie string, sess uiSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.prune(now)
	return s.add(now, login)
}

// add records a new session; the caller holds s.mu.
func (s *uiState) add(now time.Time, login string) (string, uiSession) {
	if s.sessions == nil {
		s.sessions = map[string]uiSession{}
	}
	if len(s.sessions) >= uiMaxTokens {
		for k := range s.sessions {
			delete(s.sessions, k)
			break
		}
	}
	cookie := token()
	sess := uiSession{csrf: token(), started: now, expires: now.Add(uiSessionTTL), login: login}
	s.sessions[cookie] = sess
	return cookie, sess
}

// session finds the request's session and, since it is in use, extends it by
// uiSessionTTL, never past uiSessionMax after it started. cookie is its value,
// to send again with the new lifetime.
func (s *uiState) session(r *http.Request) (sess uiSession, cookie string, ok bool) {
	c, err := r.Cookie(uiCookie)
	if err != nil {
		return uiSession{}, "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.prune(now)
	sess, ok = s.sessions[c.Value]
	if !ok {
		return uiSession{}, "", false
	}
	sess.expires = now.Add(uiSessionTTL)
	if limit := sess.started.Add(uiSessionMax); sess.expires.After(limit) {
		sess.expires = limit
	}
	s.sessions[c.Value] = sess
	return sess, c.Value, true
}

// setSessionCookie sends the session cookie, living as long as the session.
// A session opened through the tailnet arrives over HTTPS, so its cookie is
// marked Secure.
func setSessionCookie(w http.ResponseWriter, cookie string, sess uiSession) {
	life := int(time.Until(sess.expires) / time.Second)
	if life < 1 {
		life = 1
	}
	http.SetCookie(w, &http.Cookie{Name: uiCookie, Value: cookie, Path: "/ui/", HttpOnly: true, Secure: sess.login != "", SameSite: http.SameSiteStrictMode, MaxAge: life})
}

// uiURL is the one-time address for a page; only the pages listed here can be named.
func (h *handler) uiURL(link, page string) string {
	next := ""
	if page == "setup" || page == "chats" || page == "connection" {
		next = "&next=" + page
	}
	return "http://" + h.authority + "/ui/enter?t=" + url.QueryEscape(link) + next
}

// uiLink hands a signed caller a one-time address for the approval page.
func (h *handler) uiLink(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Page string `json:"page"`
	}
	if body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<10)); len(body) > 0 {
		if json.Unmarshal(body, &in) != nil || (in.Page != "" && in.Page != "setup" && in.Page != "chats" && in.Page != "connection") {
			fail(w, 400, `page must be "", "setup", "chats" or "connection"`)
			return
		}
	}
	writeJSON(w, 200, map[string]string{"url": h.uiURL(h.ui.newLink(), in.Page)})
}

func isUI(path string) bool { return path == "/ui" || strings.HasPrefix(path, "/ui/") }

var notices = map[string]struct {
	text string
	ok   bool
}{
	"approved":    {"Approved. Watsagent carried out exactly what you confirmed.", true},
	"done":        {"Done.", true},
	"rejected":    {"Not now. Nothing was sent or changed.", true},
	"declined":    {"Not confirmed on this computer, so nothing changed.", false},
	"busy":        {"A confirmation prompt is already open on this computer. Answer it first.", false},
	"locked":      {"Too many prompts went unconfirmed. Try again in a few minutes.", false},
	"invalid":     {"That choice is not valid for this request, so nothing changed.", false},
	"failed":      {"That did not work and nothing changed. The request may have expired.", false},
	"nogate":      {"This computer cannot show a system confirmation, so this cannot be done on this page.", false},
	"remote":      {"Set up this device with a passkey first (Set up, Approve from this device), or do this on the computer running Watsagent.", false},
	"pkfail":      {"Not confirmed with your passkey, so nothing changed.", false},
	"pkexpired":   {"That page waited too long or was already used, so nothing changed. Try again.", false},
	"pkchanged":   {"What you were confirming changed in the meantime, so nothing changed. Try again.", false},
	"badcode":     {"That code is not valid. Codes work once, for 10 minutes; get a new one on the computer running Watsagent.", false},
	"deviceon":    {"This device is set up. Approvals here now ask for its passkey.", true},
	"deviceoff":   {"That device can no longer approve anything.", true},
	"devicehere":  {"Add devices on the computer running Watsagent.", false},
	"toomany":     {"Too many devices are set up. Remove one first.", false},
	"notailnet":   {"Opening Watsagent from your tailnet is off. Turn it on with watsagent tailnet allow.", false},
	"saved":       {"Saved.", true},
	"sentok":      {"Sent: WhatsApp accepted it. It shows in the chat once WhatsApp passes it back.", true},
	"sendfail":    {"That was not sent, or WhatsApp did not confirm it. Check WhatsApp before sending it again.", false},
	"offline":     {"Watsagent is not connected to WhatsApp, so nothing was sent.", false},
	"notext":      {"Write a message first.", false},
	"badto":       {"Enter the phone number with its country code, such as +15551230000.", false},
	"dlqueued":    {"Downloading. Refresh in a moment to see it.", true},
	"dlfail":      {"That could not be downloaded. WhatsApp may be disconnected or no longer have the file.", false},
	"dlpolicy":    {"Saved. New attachments in this chat follow it.", true},
	"sendon":      {"That agent may now send in the chats it can use.", true},
	"sendoff":     {"That agent can no longer send.", true},
	"mediaon":     {"That agent may now open photos and files in the chats you sync.", true},
	"mediaoff":    {"That agent can no longer open photos and files.", true},
	"openon":      {"Open sending is on for the next hour.", true},
	"openoff":     {"Open sending is off.", true},
	"liston":      {"Approved. That agent may now message the numbers on its list.", true},
	"listoff":     {"The list is removed. That agent can no longer message those numbers.", true},
	"listpause":   {"Paused. Nothing is sent until you resume it.", true},
	"listresume":  {"Resumed.", true},
	"badlist":     {"Every line must be one phone number with its country code, such as +15551230000. Nothing changed.", false},
	"nolist":      {"Paste some numbers or choose a file first.", false},
	"biglist":     {"A list can hold at most 1000 numbers. Nothing changed.", false},
	"needsend":    {"Allow sending for that agent first.", false},
	"agentall":    {"That agent reads every chat, so it cannot be given sending here. Set it up again in a terminal with a chat list.", false},
	"unpaired":    {"Link WhatsApp first (step 1).", false},
	"newcode":     {"Asking WhatsApp for a new code…", true},
	"relinked":    {"WhatsApp linked again. Syncing resumed.", true},
	"reconnected": {"Reconnected to WhatsApp. Syncing resumed.", true},
	"exists":      {"An agent with that name already exists. Choose another name, or revoke it first.", false},
	"replace":     {"watsagent-axi already has a different saved credential. Tick the box to replace it, or choose another place.", false},
	"badname":     {"The name must be 1 to 32 characters: a to z, 0 to 9 and dashes.", false},
	"connected":   {"Connected. watsagent-axi has its credential.", true},
	"loginon":     {"On. Watsagent starts at every login.", true},
	"loginhere":   {"Start-at-login is about the computer running Watsagent. Change it there.", false},
	"loginoff":    {"Watsagent will no longer start by itself when you log in.", true},
	"updstart":    {"Updating. Watsagent downloads and checks the update, installs it and restarts.", true},
	"updnone":     {"There is no update to install. Check for updates again.", false},
	"updbusy":     {"An update is already under way.", false},
	"updhere":     {"Update Watsagent on the computer running it.", false},
	"nofolder":    {"Watsagent could not open the folder on this computer.", false},
	"folderhere":  {"Open the folder on the computer running Watsagent.", false},
}

// pagePolicy runs no script. A page that lists Scripts (only Choose chats)
// gets scriptPolicy instead, which runs wasync's own files and no others.
const (
	pagePolicy   = "default-src 'none'; style-src 'self'; font-src 'self'; img-src 'self'; media-src 'self'; manifest-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	scriptPolicy = "default-src 'none'; script-src 'self'; connect-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; media-src 'self'; manifest-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
)

func (h *handler) serveUI(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Content-Security-Policy", pagePolicy)
	hd.Set("X-Frame-Options", "DENY")
	hd.Set("Referrer-Policy", "same-origin")
	login := remoteLogin(r)
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/ui/enter" && login != "":
		http.Redirect(w, r, "/ui/", http.StatusSeeOther)
		return
	case r.Method == http.MethodGet && r.URL.Path == "/ui/enter":
		h.uiEnter(w, r)
		return
	case r.Method == http.MethodPost && r.URL.Path == "/ui/signin" && login == "":
		h.uiSignIn(w, r)
		return
	}
	sess, cookie, ok := h.ui.session(r)
	if ok && sess.login != login {
		ok = false // a session belongs to the one place and login it was opened for
	}
	if !ok && login != "" && r.Method == http.MethodGet {
		// The Tailscale login was checked on this request; it signs the browser in.
		cookie, sess = h.ui.start(login)
		ok = true
	}
	if !ok {
		h.signedOut(w, r, "")
		return
	}
	setSessionCookie(w, cookie, sess)
	if login != "" {
		r = h.withRemoteAsk(r, cookie, sess)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == passkeyConfirmPath:
			h.passkeyAnswer(w, r, sess)
			return
		case r.Method == http.MethodPost && r.URL.Path == passkeyBeginPath:
			h.passkeyBegin(w, r, sess)
			return
		case r.Method == http.MethodPost && r.URL.Path == passkeyRegisterPath:
			h.passkeyRegister(w, r, sess)
			return
		}
	}
	if h.uiDispatchUpdate(w, r, sess) {
		return
	}
	if st, ok := h.requiredUpdate(); ok {
		h.serveUpdateRequired(w, r, sess, st)
		return
	}
	h.uiDispatch(w, r, sess)
}

// uiDispatch runs the page or form a signed-in request names.
func (h *handler) uiDispatch(w http.ResponseWriter, r *http.Request, sess uiSession) {
	get, post := r.Method == http.MethodGet, r.Method == http.MethodPost
	if get && h.agentOnly() && (r.URL.Path == "/ui/chats" || r.URL.Path == "/ui/chats/new") {
		// For AI agents only: wasync's own chat screens are hidden.
		http.Redirect(w, r, "/ui/home", http.StatusSeeOther)
		return
	}
	switch {
	case get && (r.URL.Path == "/ui/" || r.URL.Path == "/ui"):
		h.uiStart(w, r, sess)
	case get && r.URL.Path == welcomePath:
		h.welcomePage(w, r, sess)
	case post && r.URL.Path == welcomePath:
		h.welcomeDone(w, r, sess)
	case get && r.URL.Path == "/ui/home":
		h.homePage(w, r, sess)
	case get && r.URL.Path == connectionPath:
		h.connectionPage(w, r, sess)
	case post && r.URL.Path == connectionRelinkPath:
		h.connectionRelink(w, r, sess)
	case post && r.URL.Path == connectionReconnectPath:
		h.connectionReconnect(w, r, sess)
	case get && r.URL.Path == "/ui/settings":
		h.settingsPage(w, r, sess)
	case post && r.URL.Path == "/ui/settings":
		h.settingsChange(w, r, sess)
	case get && r.URL.Path == removePath:
		h.removePage(w, r, sess)
	case post && r.URL.Path == removePath:
		h.removeAct(w, r, sess)
	case get && r.URL.Path == "/ui/agents/connect":
		h.agentsConnect(w, r, sess)
	case get && r.URL.Path == "/ui/setup/link":
		h.linkStep(w, r, sess)
	case post && r.URL.Path == "/ui/setup/use":
		h.setupUse(w, r, sess)
	case get && r.URL.Path == pickSetupPath:
		h.chatsStep(w, r, sess)
	case post && r.URL.Path == pickSetupPath:
		h.pickSave(w, r, sess)
	case get && r.URL.Path == "/ui/setup/running":
		h.runningStep(w, r, sess)
	case get && r.URL.Path == "/ui/setup/agent":
		h.agentStep(w, r, sess)
	case post && r.URL.Path == "/ui/setup/finish":
		h.setupFinish(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == uiApprovalsPath:
		h.uiHome(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/decide":
		h.uiDecide(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == "/ui/chats":
		h.chatsPage(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == "/ui/agents":
		h.agentsPage(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/agents":
		h.agentsAct(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == "/ui/sent":
		h.sentPage(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == "/ui/chats/new":
		h.composeNewPage(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == "/ui/media":
		h.mediaFile(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/chats/media":
		h.chatsMedia(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/chats/send":
		h.composeSend(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == "/ui/chats/pick":
		h.pickPage(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/chats/pick":
		h.pickSave(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == "/ui/api/chats":
		h.pickChatsJSON(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/api/chats/sync":
		h.pickSyncJSON(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == "/ui/api/settings":
		h.settingsGetJSON(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/api/settings":
		h.settingsPostJSON(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == "/ui/avatar":
		h.avatar(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == "/ui/setup":
		h.setupRoute(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/setup/link" && h.setup != nil:
		h.setupLink(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/setup/agent":
		h.setupAgent(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/setup/connect":
		h.setupConnect(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/setup/disconnect":
		h.setupDisconnect(w, r, sess)
	case r.Method == http.MethodGet && r.URL.Path == "/ui/setup/connections":
		h.setupConnections(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/setup/folder":
		h.setupFolder(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/setup/service":
		h.setupService(w, r, sess)
	case r.Method == http.MethodPost && r.URL.Path == "/ui/setup/devices":
		h.setupDevices(w, r, sess)
	case r.URL.Path == desktopPath || strings.HasPrefix(r.URL.Path, desktopPath+"/"):
		if !h.desktopRoute(w, r, sess) {
			http.NotFound(w, r)
		}
	default:
		http.NotFound(w, r)
	}
}

// signInPages are the pages a sign-in may return to.
var signInPages = map[string]bool{"/ui/": true, uiApprovalsPath: true, "/ui/chats": true, "/ui/sent": true, "/ui/agents": true, "/ui/setup": true, "/ui/home": true, "/ui/settings": true, connectionPath: true}

// uiStart opens the app's first page: the setup steps until the First open
// screen was seen, a phone is linked and the steps were finished or skipped,
// the connection screen when WhatsApp permanently disconnected this device,
// and Home or the chats otherwise.
func (h *handler) uiStart(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if h.activeDisconnect().Active() {
		http.Redirect(w, r, connectionPath, http.StatusSeeOther)
		return
	}
	account, err := h.store.Account(r.Context())
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	pending, _ := firstopen.Pending(h.dataDir)
	settings, _ := h.prefs.Get()
	if account == nil || (pending || settings.SettingUp()) && remoteLogin(r) == "" {
		http.Redirect(w, r, "/ui/setup", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, h.homePath(), http.StatusSeeOther)
}

// signedOut answers a request with no session: the page says how to sign in
// again, and on this computer offers to do it with the system confirmation.
func (h *handler) signedOut(w http.ResponseWriter, r *http.Request, notice string) {
	d := &uiData{Signedout: true, Title: "Watsagent", Remote: remoteLogin(r) != "", Next: "/ui/"}
	if !d.Remote && h.human.Enabled() {
		d.Gate = h.human.Name()
	}
	if signInPages[r.URL.Path] {
		d.Next = r.URL.Path
	}
	if n, ok := notices[notice]; ok {
		d.Notice, d.NoticeOK = n.text, n.ok
	}
	h.uiRender(w, r, http.StatusUnauthorized, d)
}

// uiSignIn opens a session for this browser once the person confirms it with
// the system prompt, so a signed-out page needs no terminal. Like an approval,
// it cannot happen by itself: only the person at the computer can answer the
// prompt, and it is never offered through the tailnet, where the Tailscale
// login signs a browser in.
func (h *handler) uiSignIn(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	next := r.PostForm.Get("next")
	if !signInPages[next] {
		next = "/ui/"
	}
	r.URL.Path = next // the signed-out page returns to it
	if !h.human.Enabled() {
		h.signedOut(w, r, "nogate")
		return
	}
	if err := h.confirmError(r.Context(), "Approve: sign in to the Watsagent web app in this browser. It shows your chats and lets you manage agents."); err != nil {
		h.signedOut(w, r, noticeFor(err))
		return
	}
	cookie, sess := h.ui.start("")
	setSessionCookie(w, cookie, sess)
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (h *handler) uiEnter(w http.ResponseWriter, r *http.Request) {
	cookie, sess, ok := h.ui.enter(r.URL.Query().Get("t"))
	if !ok {
		h.signedOut(w, r, "")
		return
	}
	setSessionCookie(w, cookie, sess)
	to := uiApprovalsPath // Watsagent approvals asks for no page
	switch r.URL.Query().Get("next") {
	case "setup":
		to = "/ui/setup"
	case "chats":
		if h.activeDisconnect().Active() {
			to = connectionPath
		} else {
			to = "/ui/chats"
		}
	case "connection":
		to = connectionPath
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// uiForm reads a small POST form after checking its request-forgery token.
func (h *handler) uiForm(w http.ResponseWriter, r *http.Request, sess uiSession) bool {
	return h.uiFormLimit(w, r, sess, 8<<10)
}

// uiFormLimit is uiForm for a form that may be larger, such as a message.
func (h *handler) uiFormLimit(w http.ResponseWriter, r *http.Request, sess uiSession, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseForm(); err != nil || subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(sess.csrf)) != 1 {
		http.Error(w, "invalid form", http.StatusForbidden)
		return false
	}
	return true
}

// uiBack returns a form to its page with a notice: the approvals for a
// decision, and for setup and settings forms the page the form names (see
// formBack), keeping the app it was about.
func (h *handler) uiBack(w http.ResponseWriter, r *http.Request, notice string) {
	to := uiApprovalsPath
	switch {
	case r.URL.Path == "/ui/home":
		to = "/ui/home"
	case strings.HasPrefix(r.URL.Path, "/ui/setup") || strings.HasPrefix(r.URL.Path, "/ui/settings"):
		to = formBack(r)
	}
	v := url.Values{}
	if app := r.PostForm.Get("app"); app != "" && (app == otherApp || validApp(app)) && to != "/ui/settings" {
		v.Set("app", app)
	}
	if notice != "" {
		v.Set("n", notice)
	}
	if len(v) > 0 {
		to += "?" + v.Encode()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func noticeFor(err error) string {
	var se statusError
	switch {
	case errors.As(err, &se) && se.notice != "":
		return se.notice
	case errors.As(err, &se) && se.code == http.StatusTooManyRequests:
		if strings.Contains(se.msg, "already open") {
			return "busy"
		}
		return "locked"
	case errors.As(err, &se) && se.code == http.StatusForbidden:
		return "declined"
	case errors.As(err, &se) && se.code == http.StatusConflict:
		return "invalid"
	}
	return "failed"
}

func (h *handler) uiDecide(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) {
		return
	}
	if r.PostForm.Get("back") == "/ui/home" {
		r.URL.Path = "/ui/home" // Home's rows return to Home
	}
	account, err := h.store.Account(r.Context())
	if err != nil || account == nil || h.approvals == nil {
		h.uiBack(w, r, "failed")
		return
	}
	id := r.PostForm.Get("id")
	switch r.PostForm.Get("action") {
	case "reject":
		if h.reject == nil || h.reject(account.ID, id) != nil {
			h.uiBack(w, r, "failed")
			return
		}
		h.uiBack(w, r, "rejected")
	case "decline-all":
		h.declineAgentRequests(account.ID)
		h.uiBack(w, r, "rejected")
	case "approve":
		if !h.canConfirm(r) || h.approve == nil {
			h.uiBack(w, r, noGate(r))
			return
		}
		if err := h.approveRequest(r.Context(), account.ID, id); err != nil {
			h.uiRefused(w, r, err, func(n string) { h.uiBack(w, r, n) })
			return
		}
		h.uiBack(w, r, "approved")
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}

// uiRequest is one of the owner's own delete confirmations.
type uiRequest struct {
	ID, Short string
	Effect    string
	Minutes   int
}

// uiAgentRequest is one agent send request, with the whole message. Kind is
// the agent's app, for its icon; Asked says how long ago it asked.
type uiAgentRequest struct {
	ID, Short   string
	Agent, Kind string
	Where       string
	Text        string
	Minutes     int
	Asked       string
}

type uiData struct {
	CSRF, Notice string
	NoticeOK     bool
	Gate         string
	AgentPending []uiAgentRequest // agents asking to send, oldest first
	Pending      []uiRequest      // the owner's own delete confirmations
	Signedout    bool
	Next         string // where signing in again returns to
	Remote       bool   // opened from another computer through the tailnet
	Title        string
	Script       bool // the page runs Watsagent's passkey script
	Refresh      int
	Wide         bool // use the wide two-pane frame
	Full         bool // with Wide, fill the whole browser window
	// Fit, with Wide, fits the page to the window on wider screens: the page
	// does not scroll, and its own list scrolls instead.
	Fit bool
	// Warn is a short line on every page while wasync would stop with its
	// terminal; WarnSetup links it to Start at login.
	Warn      string
	WarnSetup bool
	// Page names the rail item to mark as current; Waiting is the count of
	// requests waiting for approval, shown on the rail.
	Page    string
	Waiting int
	// AgentOnly is "For my AI agents only": the rail offers Home instead of
	// Chats, and no screen shows message text.
	AgentOnly bool
	// Setup is set on the setup steps, which show a plain top bar and the
	// stepper instead of the rail.
	Setup *setupFrame
	// Welcome is the First open screen, which has neither.
	Welcome bool
	// Scripts are wasync's own scripts the page runs; every page works
	// without them.
	Scripts []string
	// LinkAlert is shown on every page (except /ui/connection itself) while
	// WhatsApp has permanently disconnected this device; LinkAlertAction names
	// the short link back to /ui/connection.
	LinkAlert       string
	LinkAlertAction string
	// LinkBad turns the rail status dot red whenever a permanent disconnect is active.
	LinkBad bool
	// UpdateBanner shows a short update banner on every app page when a newer
	// release is ready (or while installing).
	UpdateBanner *updateBanner
	// UpdateRequired marks the blocking Update required screen, which hides
	// the normal app navigation.
	UpdateRequired bool
	// Theme is the Appearance setting, "light" or "dark"; empty follows the
	// system.
	Theme string
}

func (d *uiData) frame() *uiData { return d }

// framed is page data built on uiData.
type framed interface{ frame() *uiData }

// warnBackground fills the line every page shows while this wasync runs from
// a terminal instead of in the background, so closing that terminal would
// stop capture, approvals and list sends. A computer without a login item,
// or a wasync whose start cannot be told and that has one, shows nothing.
func (h *handler) warnBackground(data any) {
	f, ok := data.(framed)
	if !ok || f.frame().Signedout || f.frame().UpdateRequired || f.frame().Welcome || f.frame().Setup != nil || h.service == nil || h.service.Where() == "" || h.info.StartedBy == "login item" || h.info.StartedBy == appStarted {
		// The wasync app keeps the wasync it started running behind its icon.
		return
	}
	d := f.frame()
	switch installed, err := h.service.Installed(); {
	case err != nil:
	case !installed:
		d.Warn, d.WarnSetup = "Watsagent stops when its terminal closes.", true
	case h.info.StartedBy != "":
		d.Warn = "Not in the background: Watsagent stops when its terminal closes. It runs by itself from your next login."
	}
}

// railPage names the rail item a page's address marks as current: its first
// part after /ui/, so a form posted under /ui/setup/ stays on Set up.
func railPage(path string) string {
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/ui/"), "/")
	switch first {
	case "chats", "agents", "approvals", "home", "settings":
		return first
	case "sent":
		return "agents" // what was sent is reached from Agents
	case "setup":
		return "settings"
	}
	return ""
}

// frameFor fills what every page's frame shows: the Appearance setting and,
// signed in, the background warning, the current rail item and how many
// requests wait for approval.
func (h *handler) frameFor(r *http.Request, data any) {
	h.warnBackground(data)
	f, ok := data.(framed)
	if !ok {
		return
	}
	d := f.frame()
	s, _ := h.prefs.Get()
	d.Theme = s.Theme
	if d.Signedout || d.UpdateRequired {
		return
	}
	d.Remote = remoteLogin(r) != ""
	if d.Gate == "" {
		d.Gate = h.confirmName(r)
	}
	d.Page = railPage(r.URL.Path)
	d.AgentOnly = h.agentOnly()
	if d.Page == "chats" && d.AgentOnly && strings.HasPrefix(r.URL.Path, "/ui/chats/pick") {
		d.Page = "home" // choosing chats belongs to Home when the chats are hidden
	}
	d.UpdateBanner = h.updateBanner(r)
	if d.UpdateBanner != nil && d.Refresh == 0 && (d.UpdateBanner.State == "downloading" || d.UpdateBanner.State == "verifying" || d.UpdateBanner.State == "installing") {
		d.Refresh = 3
	}
	if disc := h.activeDisconnect(); disc.Active() {
		info := linkstate.Describe(disc)
		d.LinkBad = true
		if r.URL.Path != connectionPath {
			d.LinkAlert = info.Headline + "."
			d.LinkAlertAction = info.ActionLabel
			if info.Action == linkstate.ActionArchive || info.Action == linkstate.ActionUpdate {
				d.LinkAlertAction = "Details"
			}
		}
	}
	if h.approvals == nil {
		return
	}
	if account, err := h.store.Account(r.Context()); err == nil && account != nil {
		d.Waiting = len(h.approvals.PendingList(account.ID))
	}
}

func (h *handler) uiHome(w http.ResponseWriter, r *http.Request, sess uiSession) {
	data := &uiData{CSRF: sess.csrf, Gate: h.confirmName(r), Title: "Approvals · Watsagent", Remote: remoteLogin(r) != ""}
	if n, ok := notices[r.URL.Query().Get("n")]; ok {
		data.Notice, data.NoticeOK = n.text, n.ok
	}
	account, err := h.store.Account(r.Context())
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	if account != nil && h.approvals != nil {
		// Grouped by agent, oldest first within each.
		reqs := h.agentRequestRows(r.Context(), account.ID)
		sort.SliceStable(reqs, func(i, j int) bool { return reqs[i].Agent < reqs[j].Agent })
		data.AgentPending = reqs
		for _, p := range h.approvals.PendingList(account.ID) {
			if p.IsAgentRequest() {
				continue
			}
			data.Pending = append(data.Pending, uiRequest{ID: p.ID, Short: p.ID[len(p.ID)-6:], Minutes: int(time.Until(p.Expires).Round(time.Minute) / time.Minute), Effect: "Destructive request: " + p.Effect(h.chatName(r.Context(), account.ID, p.Chat))})
		}
	}
	h.uiRender(w, r, http.StatusOK, data)
}

func (h *handler) uiRender(w http.ResponseWriter, r *http.Request, code int, data *uiData) {
	h.frameFor(r, data)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_ = uiTemplate.Execute(w, data)
}

// uiHead is the page frame every web app page shares: the design system's
// stylesheets, the icon rail and the notices. Pages carry no styles of their
// own; components.css holds them all.
const uiHead = `{{define "head"}}<!doctype html>
<html lang="en"{{with .Theme}} data-theme="{{.}}"{{end}}><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Refresh}}<meta http-equiv="refresh" content="{{.Refresh}}">{{end}}
<title>{{.Title}}</title>
<link rel="manifest" href="/ui/manifest.webmanifest"><link rel="icon" href="/ui/favicon.ico" sizes="48x48"><link rel="icon" href="/ui/icon.svg" type="image/svg+xml"><link rel="apple-touch-icon" href="/ui/apple-touch-icon.png">
<meta name="application-name" content="Watsagent"><meta name="apple-mobile-web-app-title" content="Watsagent">
{{if eq .Theme "light"}}<meta name="theme-color" content="#f6f7f5">{{else if eq .Theme "dark"}}<meta name="theme-color" content="#111513">{{else}}<meta name="theme-color" content="#f6f7f5" media="(prefers-color-scheme: light)"><meta name="theme-color" content="#111513" media="(prefers-color-scheme: dark)">{{end}}
<link rel="preload" href="/ui/inter.woff2" as="font" type="font/woff2" crossorigin>
<link rel="stylesheet" href="/ui/tokens.css?v={{tokensv}}"><link rel="stylesheet" href="/ui/components.css?v={{componentsv}}">
{{if .Script}}<script src="/ui/passkey.js" defer></script>{{end}}{{range .Scripts}}<script src="{{.}}" defer></script>{{end}}
</head><body class="{{if or .Signedout .UpdateRequired}}bare{{else if .Welcome}}bare welcome-shell{{else if .Setup}}setup-shell{{else}}app-shell{{end}}{{if .Fit}} fit{{end}}{{if .Refresh}} refreshing{{end}}">
{{if or .Signedout .UpdateRequired}}{{else if .Welcome}}{{else if .Setup}}{{template "topbar" .}}{{else}}{{template "rail" .}}{{end}}<main{{if .Full}} class="full"{{else if .Wide}} class="wide{{if .Fit}} fit{{end}}"{{end}}>
{{with .Setup}}{{template "stepper" .}}{{end}}{{if .LinkAlert}}<p class="notice bad" role="status"><strong>{{.LinkAlert}}</strong> <a href="/ui/connection">{{.LinkAlertAction}}</a></p>{{end}}{{if .Warn}}<p class="notice warn" role="status"><strong>{{.Warn}}</strong>{{if .WarnSetup}} <a href="/ui/settings#login">Start at login</a>{{end}}</p>{{end}}{{with .UpdateBanner}}<div class="notice ok notice-row" role="status"><span>{{if eq .State "downloading"}}Downloading Watsagent {{.Version}}{{if .HasTotal}} ({{.Percent}}%){{end}}…{{else if eq .State "verifying"}}Checking Watsagent {{.Version}}…{{else if eq .State "installing"}}Installing Watsagent {{.Version}}. Watsagent restarts in a moment.{{else}}<strong>Watsagent {{.Version}} is ready.</strong>{{if not .CanInstall}}{{if .Instruction}} {{.Instruction}}{{end}}{{else if $.Remote}} Update Watsagent on the computer running it.{{end}}{{end}}</span>{{if eq .State "available"}}{{if and .CanInstall $.Gate (not $.Remote)}}<form method="post" action="/ui/setup/update" class="inline"><input type="hidden" name="csrf" value="{{$.CSRF}}"><button class="go" name="action" value="install">Install</button></form>{{else if .Page}}<a href="{{.Page}}" target="_blank" rel="noopener">Release notes</a>{{else}}<a href="/ui/settings#update">Update</a>{{end}}{{end}}</div>{{end}}{{end}}
{{define "notice"}}{{if .Notice}}<p role="status" class="notice {{if .NoticeOK}}ok{{else}}bad{{end}}"><strong>{{.Notice}}</strong></p>{{end}}{{end}}
{{define "rail"}}<nav class="rail" aria-label="Watsagent">
<a class="rail-logo" href="/ui/" title="{{if .LinkAlert}}{{.LinkAlert}}{{else if .LinkBad}}WhatsApp needs attention{{else if .Warn}}{{.Warn}}{{else}}Watsagent is running{{end}}"><img src="/ui/icon.svg" alt="Watsagent" width="36" height="36"><span class="rail-dot{{if .LinkBad}} bad{{else if .Warn}} warn{{end}}"></span></a>
{{if .AgentOnly}}<a class="rail-i" href="/ui/home" title="Home" aria-label="Home"{{if eq .Page "home"}} aria-current="page"{{end}}>{{template "icon" "home"}}</a>
{{else}}<a class="rail-i" href="/ui/chats" title="Chats" aria-label="Chats"{{if eq .Page "chats"}} aria-current="page"{{end}}>{{template "icon" "chats"}}</a>
{{end}}<a class="rail-i" href="/ui/agents" title="Agents" aria-label="Agents"{{if eq .Page "agents"}} aria-current="page"{{end}}>{{template "icon" "agents"}}</a>
<a class="rail-i" href="/ui/approvals" title="Approvals{{if .Waiting}}: {{.Waiting}} waiting{{end}}" aria-label="Approvals{{if .Waiting}}, {{.Waiting}} waiting{{end}}"{{if eq .Page "approvals"}} aria-current="page"{{end}}>{{template "icon" "approvals"}}{{if .Waiting}}<span class="rail-badge" aria-hidden="true">{{.Waiting}}</span>{{end}}</a>
<span class="rail-sp"></span>
<a class="rail-i" href="/ui/settings" title="Settings" aria-label="Settings"{{if eq .Page "settings"}} aria-current="page"{{end}}>{{template "icon" "settings"}}</a>
</nav>{{end}}
{{define "topbar"}}<header class="topbar"><span class="brand"><img src="/ui/icon.svg" alt="" width="28" height="28">Watsagent</span>{{with .Setup}}{{if .Status}}<span class="pill {{.Tone}}" role="status">{{.Status}}</span>{{end}}{{end}}</header>{{end}}
{{define "stepper"}}<ol class="stepper" aria-label="Setup steps">{{range .Steps}}<li{{if .Done}} class="done"{{end}}{{if .Current}} aria-current="step"{{end}}>{{if .Href}}<a href="{{.Href}}">{{end}}<span class="dot">{{if .Done}}✓{{else}}{{.N}}{{end}}</span> {{.Label}}{{if .Href}}</a>{{end}}</li>{{end}}</ol>{{end}}
` + uiIcons

// uiIcons are the line icons the rail and the chats tools use, drawn inline
// so they follow the text colour. Each is decorative: its link names it.
const uiIcons = `{{define "icon"}}<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">{{if eq . "chats"}}<path d="M4 5h16v11H9l-5 4z"/>{{else if eq . "home"}}<path d="M4 11l8-7 8 7v9h-5v-6H9v6H4z"/>{{else if eq . "sent"}}<path d="M21 3 10 14"/><path d="m21 3-7 18-4-7-7-4z"/>{{else if eq . "agents"}}<rect x="5" y="8" width="14" height="11" rx="3"/><path d="M12 8V4"/><circle cx="12" cy="3.5" r="1"/><circle cx="9.5" cy="13" r="1"/><circle cx="14.5" cy="13" r="1"/>{{else if eq . "approvals"}}<path d="M12 3l7 3v6c0 4.5-3 7.5-7 9-4-1.5-7-4.5-7-9V6z"/><path d="m9 12 2 2 4-4"/>{{else if eq . "settings"}}<path d="M10.8 4.9L11.0 2.5L13.0 2.5L13.2 4.9L16.1 6.1L18.0 4.6L19.4 6.0L17.9 7.9L19.1 10.8L21.5 11.0L21.5 13.0L19.1 13.2L17.9 16.1L19.4 18.0L18.0 19.4L16.1 17.9L13.2 19.1L13.0 21.5L11.0 21.5L10.8 19.1L7.9 17.9L6.0 19.4L4.6 18.0L6.1 16.1L4.9 13.2L2.5 13.0L2.5 11.0L4.9 10.8L6.1 7.9L4.6 6.0L6.0 4.6L7.9 6.1z"/><circle cx="12" cy="12" r="3"/>{{else if eq . "all"}}<path d="M4 6h16M4 12h16M4 18h16"/>{{else if eq . "pick"}}<rect x="4" y="4" width="16" height="16" rx="3"/><path d="m8 12 3 3 5-6"/>{{else if eq . "new"}}<path d="M4 20h4L19 9l-4-4L4 16z"/><path d="m13 7 4 4"/>{{end}}</svg>{{end}}`

// uiFuncs are the helpers every page template may call.
var uiFuncs = template.FuncMap{
	"tokensv":     func() string { return tokensCSSVersion },
	"componentsv": func() string { return componentsCSSVersion },
	"requests": func(reqs []uiAgentRequest, csrf, gate, back string) requestsView {
		return requestsView{Requests: reqs, CSRF: csrf, Gate: gate, Back: back}
	},
}

var uiTemplate = template.Must(template.New("ui").Funcs(uiFuncs).Parse(uiHead + uiAgentIcons + uiRequestRows + `{{template "head" .}}
{{if .Signedout}}<div class="brand-head"><img src="/ui/icon.svg" alt="" width="40" height="40"><h1>Watsagent</h1></div>
{{template "notice" .}}<section class="card">{{if .Remote}}
<p>Signed out. Reload the page.</p>{{else}}
<p>Signed out.</p>
{{if .Gate}}<form method="post" action="/ui/signin" class="btn-row"><input type="hidden" name="next" value="{{.Next}}"><button class="go">Sign in</button> <span class="mut">Asks for {{.Gate}}.</span></form>
<p class="mut">Or open Watsagent again from its icon, or run <code>watsagent web</code> in a terminal.</p>{{else}}
<p>Open Watsagent again from its icon, or run <code>watsagent web</code> in a terminal, to sign in.</p>{{end}}{{end}}</section>
{{else}}
<h1>Approvals</h1>
{{template "notice" .}}
{{if .Gate}}<p class="mut">Each approval asks for {{.Gate}} on this {{if .Remote}}device{{else}}computer{{end}}, showing exactly what you approve. This page cannot approve anything by itself.</p>
{{else if .Remote}}<p class="notice bad">To approve from this device, <a href="/ui/settings#devices">set it up with a passkey</a> once. Or approve on the computer running Watsagent.</p>
{{else}}<p class="notice bad">This computer cannot show a system confirmation, so this page only shows requests. Approve in a terminal with <code>watsagent actions approve REQUEST_ID</code>.</p>{{end}}
<div class="label label-row"><span>Agents asking to send{{with .AgentPending}} · {{len .}}{{end}}</span>{{if gt (len .AgentPending) 1}}<form method="post" action="/ui/decide"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="ghost" name="action" value="decline-all">Not now to all</button></form>{{end}}</div>
{{if .AgentPending}}{{template "requests" (requests .AgentPending .CSRF .Gate "")}}
<p class="sub">Approving sends exactly that message once. The agent gets no other access.</p>
{{else}}<p class="card mut">No agent is asking to send anything.</p>{{end}}
<p class="label">Your delete confirmations</p>
{{if .Pending}}<div class="card rows">{{range .Pending}}<div class="item"><div class="grow"><strong>{{.Effect}}</strong><div class="meta">Request {{.Short}}, about {{.Minutes}} min left</div></div>
<form method="post" action="/ui/decide"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="id" value="{{.ID}}"><button class="ghost" name="action" value="reject">Reject</button>{{if $.Gate}}<button class="go" name="action" value="approve">Approve</button>{{end}}</form></div>
{{end}}</div>{{else}}<p class="card mut">Nothing is waiting.</p>{{end}}
<p><a href="/ui/approvals">Refresh</a></p>
{{end}}
</main></body></html>
`))
