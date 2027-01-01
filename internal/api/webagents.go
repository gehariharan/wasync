package api

import (
	"crypto/subtle"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gehariharan/wasync/internal/agentauth"
	"github.com/gehariharan/wasync/internal/agentconnect"
	"github.com/gehariharan/wasync/internal/humancheck"
	"github.com/gehariharan/wasync/internal/opensend"
	"github.com/gehariharan/wasync/internal/sendlist"
	"github.com/gehariharan/wasync/internal/sentlog"
)

// The Agents page lists the connected agents and holds the one switch that is
// about all of them, open sending. Each agent has its own page: what it may do
// (send messages, open photos and files), the numbers it may message without
// asking, and Disconnect.
//
// Widening what an agent may do (letting it send or open files, turning open
// sending on, approving a list) ends in the operating system's confirmation
// prompt, like every other approval in the web app (or, from another device on
// the tailnet, in that device's passkey), and is read-only where neither is
// available. Resuming a paused list widens it again, so it asks too. Narrowing
// (stopping sending, turning open sending off, pausing or removing a list)
// needs no confirmation: stopping is always safe.

const (
	agentViewPath    = "/ui/agents/view"
	agentNumbersPath = "/ui/agents/numbers"
)

// agentRow is what one agent may do.
type agentRow struct {
	CanSend  bool
	CanOpen  bool // may have photos, videos, voice notes and files downloaded
	ReadsAll bool
	Synced   bool // uses every synced chat, now and later
	Chats    int
	Expires  string
}

// openView is where open sending stands.
type openView struct {
	On                  bool
	Until               string
	Used, NewUsed       int
	MaxMessages, MaxNew int
	Gate                bool
	GateName            string
}

// listRow is one approved recipient list.
type listRow struct {
	Agent                                  string
	Numbers, NotMessaged, Stopped, PerHour int
	Until                                  string // "" for a list with no end
	Gone                                   bool   // its agent is no longer active
	Paused, Ended                          bool
}

type agentsData struct {
	uiData
	// Cards are the active agents as Home lists them.
	Cards []homeAgent
	Open  openView
	// Gone are lists left by agents that are no longer connected.
	Gone []listRow
}

func (h *handler) agentsPage(w http.ResponseWriter, r *http.Request, sess uiSession) {
	d := &agentsData{uiData: uiData{CSRF: sess.csrf, Title: "Agents", Remote: remoteLogin(r) != ""}}
	h.noticeFrom(r, &d.uiData)
	now := time.Now()
	d.Cards = h.homeAgents(now)
	clients, err := agentauth.List(h.dataDir)
	if err != nil {
		http.Error(w, "agent registry unavailable", http.StatusInternalServerError)
		return
	}
	for _, l := range h.listRows(r, clients, now) {
		if l.Gone {
			d.Gone = append(d.Gone, l)
		}
	}
	d.Open = h.openSending(r, now)
	h.webRender(w, r, agentsTemplate, d)
}

// openSending reads where open sending stands and how much of its hourly
// limits is used.
func (h *handler) openSending(r *http.Request, now time.Time) openView {
	v := openView{GateName: h.confirmName(r), MaxMessages: opensend.MaxMessages, MaxNew: opensend.MaxNewNumbers}
	v.Gate = v.GateName != ""
	state, on := opensend.ActiveNow(h.dataDir, now)
	if !on {
		return v
	}
	v.On, v.Until = true, state.Until.Local().Format("15:04")
	since := now.Add(-opensend.Window)
	fresh := map[string]bool{}
	if entries, err := h.sent.Recent(1000); err == nil {
		for _, e := range entries {
			if !e.Open || e.Time.Before(since) {
				continue
			}
			v.Used++
			if e.NewNumber {
				fresh[e.Chat] = true
			}
		}
	}
	v.NewUsed = len(fresh)
	return v
}

// listRows are the approved recipient lists as the pages show them.
func (h *handler) listRows(r *http.Request, clients []agentauth.Client, now time.Time) []listRow {
	_ = h.dropStopped(r.Context(), now, "")
	lists, err := sendlist.Load(h.dataDir)
	if err != nil {
		return nil
	}
	active := map[string]bool{}
	for i := range clients {
		active[clients[i].ID] = clients[i].Status(now) == "active"
	}
	var out []listRow
	for _, l := range lists {
		row := listRow{Agent: humancheck.Clean(l.Agent, 40), Numbers: len(l.Numbers), NotMessaged: l.NotMessaged(), Stopped: l.Stopped, PerHour: l.NewPerHour(), Gone: !active[l.AgentID], Paused: l.Paused()}
		if l.Until != nil {
			row.Until, row.Ended = l.Until.Local().Format("2 Jan 15:04"), !l.Active(now)
		}
		out = append(out, row)
	}
	return out
}

type agentData struct {
	uiData
	Agent homeAgent
	May   agentRow
	Lists []listRow
	Open  openView
	// Paces are the new-numbers-an-hour choices of the Add numbers form.
	Paces []int
}

// agentPage is one agent: what it may do, its numbers, and Disconnect.
func (h *handler) agentPage(w http.ResponseWriter, r *http.Request, sess uiSession) {
	h.agentView(w, r, sess, agentTemplate)
}

// agentNumbersPage is the form that approves the numbers an agent may message.
func (h *handler) agentNumbersPage(w http.ResponseWriter, r *http.Request, sess uiSession) {
	h.agentView(w, r, sess, agentNumbersTemplate)
}

func (h *handler) agentView(w http.ResponseWriter, r *http.Request, sess uiSession, t *template.Template) {
	now, name := time.Now(), r.URL.Query().Get("a")
	d := &agentData{uiData: uiData{CSRF: sess.csrf, Gate: h.confirmName(r), Remote: remoteLogin(r) != ""}, Open: h.openSending(r, now)}
	h.noticeFrom(r, &d.uiData)
	_ = h.syncAgentChats(r.Context()) // best effort: count the chats as they are synced now
	clients, err := agentauth.List(h.dataDir)
	if err != nil {
		http.Error(w, "agent registry unavailable", http.StatusInternalServerError)
		return
	}
	found := false
	for _, card := range h.homeAgents(now) {
		if card.Name == name {
			d.Agent, d.Title, found = card, card.Title, true
		}
	}
	if !found {
		http.Redirect(w, r, "/ui/agents", http.StatusSeeOther)
		return
	}
	for i := range clients {
		c := &clients[i]
		if c.Name != name || c.Status(now) != "active" {
			continue
		}
		d.May = agentRow{CanSend: c.HasScope(agentauth.ScopeSend), CanOpen: c.HasScope(agentauth.ScopeReadMedia), ReadsAll: !c.Restricted(), Synced: c.SyncedChats, Chats: len(c.AllowedChats())}
		if c.ExpiresAt != nil {
			d.May.Expires = c.ExpiresAt.Local().Format("2 Jan 15:04")
		}
	}
	for _, l := range h.listRows(r, clients, now) {
		if l.Agent == name && !l.Gone {
			d.Lists = append(d.Lists, l)
		}
	}
	for n := sendlist.MinPerHour; n <= sendlist.MaxPerHour; n += 5 {
		d.Paces = append(d.Paces, n)
	}
	h.webRender(w, r, t, d)
}

// chatNames maps chat IDs to the archive's names for them.
func (h *handler) chatNames(r *http.Request) map[string]string {
	names := map[string]string{}
	account, err := h.store.Account(r.Context())
	if err != nil || account == nil {
		return names
	}
	groups, err := h.store.GroupSummaries(r.Context(), account.ID)
	if err != nil {
		return names
	}
	for _, g := range groups {
		names[g.ID] = humancheck.Clean(g.Name, 80)
	}
	return names
}

// sentOutcome is the plain-words outcome of one sent-log entry. WhatsApp's own
// delivery and read ticks are not tracked.
func sentOutcome(e sentlog.Entry) string {
	switch e.Outcome {
	case sentlog.OutcomeSent:
		return "Sent"
	case sentlog.OutcomeUnknown:
		return "Not confirmed. Check WhatsApp before sending it again."
	case sentlog.OutcomeBlocked:
		return "Blocked"
	}
	return "Not sent"
}

// listUpload is the most a list form may carry: the pasted text plus a file.
const listUpload = 256 << 10

// listEnds are the end choices offered for a list.
var listEnds = map[string]time.Duration{"1d": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "none": 0}

// scopeSwitch is a permission the page turns on and off for one agent.
type scopeSwitch struct {
	scope   string
	on      bool
	may     string // what it allows, for the confirmation: "let the agent X <may> <where>"
	changed string // the notice once it is done
}

var scopeSwitches = map[string]scopeSwitch{
	"allowsend":  {agentauth.ScopeSend, true, "send messages in", "sendon"},
	"stopsend":   {agentauth.ScopeSend, false, "", "sendoff"},
	"allowmedia": {agentauth.ScopeReadMedia, true, "open photos, videos, voice notes and files, one at a time, in", "mediaon"},
	"stopmedia":  {agentauth.ScopeReadMedia, false, "", "mediaoff"},
}

func (h *handler) agentsAct(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, listUpload+8<<10)
		if err := r.ParseMultipartForm(listUpload); err != nil || subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(sess.csrf)) != 1 {
			http.Error(w, "invalid form", http.StatusForbidden)
			return
		}
		defer r.MultipartForm.RemoveAll()
	} else if !h.uiForm(w, r, sess) {
		return
	}
	name := r.PostForm.Get("agent")
	back := func(notice string) {
		// A form on an agent's own page names where it was; everything else,
		// and an agent that is gone, returns to the list.
		to, q := "/ui/agents", url.Values{"n": {notice}}
		if agentauth.ValidName(name) == nil && r.PostForm.Get("action") != "revoke" {
			switch from := r.PostForm.Get("back"); {
			case from == "numbers" && !notices[notice].ok:
				to = agentNumbersPath
				q.Set("a", name)
			case from == "view" || from == "numbers":
				to = agentViewPath
				q.Set("a", name)
			}
		}
		http.Redirect(w, r, to+"?"+q.Encode(), http.StatusSeeOther)
	}
	audit := func(event, agent string) {
		_ = agentauth.NewAuditLog(h.dataDir).Append(agentauth.AuditEntry{Event: event, ClientName: humancheck.Clean(agent, 40), Outcome: agentauth.OutcomeAllowed})
	}
	switch action := r.PostForm.Get("action"); action {
	case "allowsend", "stopsend", "allowmedia", "stopmedia":
		change := scopeSwitches[action]
		if err := agentauth.ValidName(name); err != nil {
			back("invalid")
			return
		}
		if !change.on {
			if _, err := agentauth.RemoveScope(h.dataDir, name, change.scope, time.Now()); err != nil {
				back("failed")
				return
			}
			audit("scope_remove", name)
			back(change.changed)
			return
		}
		if !h.canConfirm(r) {
			back(noGate(r))
			return
		}
		// Check the change would be accepted before bothering the person.
		clients, err := agentauth.List(h.dataDir)
		if err != nil {
			back("failed")
			return
		}
		var target *agentauth.Client
		for i := range clients {
			if clients[i].Name == name && clients[i].Status(time.Now()) == "active" {
				target = &clients[i]
			}
		}
		switch {
		case target == nil:
			back("failed")
			return
		case agentauth.RequiresAllowlist(change.scope) && !target.Restricted():
			back("agentall")
			return
		}
		where := fmt.Sprintf("the %d chat(s) it can already reach", len(target.AllowedChats()))
		if target.SyncedChats {
			where = fmt.Sprintf("every chat you sync in Watsagent (%d now) and any you sync later", len(target.Chats))
		} else if !target.Restricted() {
			where = "every chat you sync in Watsagent"
		}
		if err := h.confirmError(r.Context(), "Approve: let the agent "+agentauth.QuotedName(name)+" "+change.may+" "+where); err != nil {
			h.uiRefused(w, r, err, back)
			return
		}
		if _, err := agentauth.AddScope(h.dataDir, name, change.scope, time.Now()); err != nil {
			back("failed")
			return
		}
		audit("scope_add", name)
		back(change.changed)
	case "openon":
		if !h.canConfirm(r) {
			back(noGate(r))
			return
		}
		if err := h.confirmError(r.Context(), "Approve: "+opensend.Effect()); err != nil {
			h.uiRefused(w, r, err, back)
			return
		}
		if _, err := opensend.Start(h.dataDir, time.Now()); err != nil {
			back("failed")
			return
		}
		audit("open_send_on", "")
		back("openon")
	case "liston":
		h.listOn(w, r, name, back, audit)
	case "listoff", "listpause":
		lists, err := sendlist.Load(h.dataDir)
		if err != nil {
			back("failed")
			return
		}
		pause := r.PostForm.Get("action") == "listpause"
		for _, l := range lists {
			if l.Agent != name {
				continue
			}
			if pause {
				err = sendlist.Pause(h.dataDir, l.AgentID, true, time.Now())
			} else {
				err = sendlist.Remove(h.dataDir, l.AgentID)
			}
			if err != nil {
				back("failed")
				return
			}
		}
		if pause {
			audit("send_list_pause", name)
			back("listpause")
			return
		}
		audit("send_list_off", name)
		back("listoff")
	case "listresume":
		h.listResume(w, r, name, back, audit)
	case "revoke":
		// Revoking asks like granting does, because revoking one agent and
		// granting another is how a credential is swapped. An app wasync
		// connected is disconnected instead, which also takes wasync's entry
		// out of its settings.
		if err := agentauth.ValidName(name); err != nil {
			back("invalid")
			return
		}
		if !h.canConfirm(r) {
			back(noGate(r))
			return
		}
		if err := h.confirmError(r.Context(), agentauth.RevokeEffect(name)); err != nil {
			h.uiRefused(w, r, err, back)
			return
		}
		active, err := agentauth.ActiveByName(h.dataDir, name)
		if err != nil || active == nil {
			back("failed")
			return
		}
		if conns, err := agentconnect.Connections(h.dataDir); err == nil {
			for _, c := range conns {
				if c.ClientID == active.ID {
					h.connectMu.Lock()
					notice := h.disconnect(r.Context(), c)
					h.connectMu.Unlock()
					back(notice)
					return
				}
			}
		}
		if _, err := agentauth.Revoke(h.dataDir, name, time.Now()); err != nil {
			back("failed")
			return
		}
		audit("revoke", name)
		back("agentremoved")
	case "openoff":
		if err := opensend.Stop(h.dataDir); err != nil {
			back("failed")
			return
		}
		audit("open_send_off", "")
		back("openoff")
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}

// listOn approves a recipient list for one agent after the system confirmation.
func (h *handler) listOn(w http.ResponseWriter, r *http.Request, name string, back func(string), audit func(string, string)) {
	if !h.canConfirm(r) {
		back(noGate(r))
		return
	}
	end, ok := listEnds[r.PostForm.Get("ends")]
	perHour, err := strconv.Atoi(r.PostForm.Get("rate"))
	if agentauth.ValidName(name) != nil || !ok || err != nil || !sendlist.ValidPerHour(perHour) {
		back("invalid")
		return
	}
	text := r.PostForm.Get("numbers")
	if r.MultipartForm != nil && len(r.MultipartForm.File["file"]) > 0 {
		f, err := r.MultipartForm.File["file"][0].Open()
		if err != nil {
			back("failed")
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, listUpload))
		f.Close()
		if err != nil {
			back("failed")
			return
		}
		text += "\n" + string(data)
	}
	// A confirmation from another device runs this form again from what is
	// kept here, with the file's numbers already in it.
	r.PostForm.Set("numbers", text)
	chats, bad := sendlist.Parse(text)
	switch {
	case bad != "":
		back("badlist")
		return
	case len(chats) == 0:
		back("nolist")
		return
	case len(chats) > sendlist.MaxNumbers:
		back("biglist")
		return
	}
	target, err := agentauth.ActiveByName(h.dataDir, name)
	now := time.Now()
	if err != nil || target == nil || target.Status(now) != "active" {
		back("failed")
		return
	}
	if !target.HasScope(agentauth.ScopeSend) {
		back("needsend")
		return
	}
	list := sendlist.List{AgentID: target.ID, Agent: target.Name, GrantedAt: now.UTC(), PerHour: perHour}
	ends := "until you remove it"
	if end > 0 {
		until := askedAt(r).Add(end).UTC().Truncate(time.Second)
		list.Until = &until
		ends = "until " + until.Local().Format("2 Jan 15:04")
	}
	examples := ""
	for i, c := range chats {
		if i == 3 {
			examples += fmt.Sprintf(" and %d more", len(chats)-3)
			break
		}
		if i > 0 {
			examples += ", "
		}
		examples += sendlist.Shown(c)
	}
	prompt := fmt.Sprintf("Approve: let the agent %s message these %d number(s), and no others, %s: %s. At most %d new numbers an hour, spaced at random, one message each until they reply.", agentauth.QuotedName(name), len(chats), ends, examples, perHour)
	if err = h.confirmError(r.Context(), prompt); err != nil {
		h.uiRefused(w, r, err, back)
		return
	}
	for _, c := range chats {
		list.Numbers = append(list.Numbers, sendlist.Number{Chat: c})
	}
	if err = sendlist.Put(h.dataDir, list); err != nil {
		back("failed")
		return
	}
	audit("send_list_on", name)
	back("liston")
}

// listResume lets a paused list send again after the system confirmation.
func (h *handler) listResume(w http.ResponseWriter, r *http.Request, name string, back func(string), audit func(string, string)) {
	if !h.canConfirm(r) {
		back(noGate(r))
		return
	}
	now := time.Now()
	lists, err := sendlist.Load(h.dataDir)
	if err != nil {
		back("failed")
		return
	}
	var list *sendlist.List
	for i := range lists {
		if lists[i].Agent == name && lists[i].Active(now) && lists[i].Paused() {
			list = &lists[i]
		}
	}
	if list == nil {
		back("failed")
		return
	}
	prompt := fmt.Sprintf("Approve: let the agent %s message the %d number(s) on its list again (%d not messaged yet), at most %d new numbers an hour.", agentauth.QuotedName(name), len(list.Numbers), list.NotMessaged(), list.NewPerHour())
	if err = h.confirmError(r.Context(), prompt); err != nil {
		h.uiRefused(w, r, err, back)
		return
	}
	if err = sendlist.Pause(h.dataDir, list.AgentID, false, now); err != nil {
		back("failed")
		return
	}
	audit("send_list_resume", name)
	back("listresume")
}

// uiGateNote says why nothing on a page can give an agent more power.
const uiGateNote = `{{define "gatenote"}}{{if .Remote}}<p class="notice">To give agents more power from this device, <a href="/ui/settings#devices">set it up with a passkey</a> once.</p>{{else}}<p class="notice">This computer cannot show a system confirmation, so here you can only take power away from agents, not give them more.</p>{{end}}{{end}}`

var agentsTemplate = template.Must(template.New("agents").Funcs(uiFuncs).Parse(uiHead + uiAgentIcons + uiGateNote + `{{template "head" .}}
<header class="page-h"><h1 class="grow">Agents</h1>{{if .Cards}}<a class="btn" href="/ui/agents/connect">Connect another agent</a>{{end}}</header>
{{template "notice" .}}
{{if not .Open.Gate}}{{template "gatenote" .}}{{end}}
{{if .Cards}}<div class="rows group">{{range .Cards}}<a class="row" data-key="{{.Name}}" href="/ui/agents/view?a={{.Name}}">{{template "agenticon" .Kind}}<span class="grow"><strong>{{.Title}}</strong><span class="cap">{{.Used}}</span></span><span class="val">{{.Can}}</span>{{template "icon" "chev"}}</a>
{{end}}</div>
{{else}}<div class="empty">{{template "icon" "agents"}}<strong>No agent is connected</strong><span>Connect the AI app you use, and it can read and answer the chats you sync.</span><a class="btn go" href="/ui/agents/connect">Connect an agent</a></div>{{end}}
{{if or .Cards .Open.On}}<section class="group"><h2>Sending</h2><div class="rows">
<form class="row" method="post" action="/ui/agents"><input type="hidden" name="csrf" value="{{.CSRF}}"><span class="grow"><strong id="open-label">Let agents message anyone for 1 hour</strong><span class="cap">{{if .Open.On}}On until {{.Open.Until}}. {{.Open.Used}} of {{.Open.MaxMessages}} messages and {{.Open.NewUsed}} of {{.Open.MaxNew}} new numbers used this hour.{{else}}Off: outside the chats you sync, they ask you about every message.{{end}}</span></span>
{{if or .Open.On .Open.Gate}}<button class="switch" role="switch" name="action" value="{{if .Open.On}}openoff{{else}}openon{{end}}" aria-checked="{{.Open.On}}" aria-labelledby="open-label"{{if not .Open.On}} data-wait="Waiting for {{.Open.GateName}}"{{end}}></button>{{end}}</form>
<a class="row" href="/ui/sent?by=agents"><span class="grow"><strong>What agents sent</strong></span>{{template "icon" "chev"}}</a>
</div></section>{{end}}
{{if .Gone}}<section class="group"><h2>Numbers left by agents no longer connected</h2><div class="rows">{{range .Gone}}{{template "listrow" (listctx $.CSRF "" false .)}}{{end}}</div></section>{{end}}
{{template "foot" .}}` + uiListRow))

// listView is one list and the page it sits on.
type listView struct {
	CSRF, Back string
	Gate       string
	L          listRow
}

const uiListRow = `{{define "listrow"}}{{$l := .L}}<form class="row stack" data-key="list {{$l.Agent}}" method="post" action="/ui/agents"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="agent" value="{{$l.Agent}}"><input type="hidden" name="back" value="{{.Back}}">
<span class="grow"><strong>{{$l.Numbers}} {{if eq $l.Numbers 1}}number{{else}}numbers{{end}}{{if $l.Gone}} for {{$l.Agent}}{{end}}{{if $l.Ended}}, ended{{else if $l.Paused}}, paused{{end}}</strong><span class="cap">{{$l.NotMessaged}} not messaged yet{{if $l.Stopped}}, {{$l.Stopped}} removed after they replied STOP{{end}}. At most {{$l.PerHour}} new ones an hour{{if $l.Until}}, {{if $l.Ended}}ended{{else}}until{{end}} {{$l.Until}}{{end}}.</span></span>
{{if or $l.Ended $l.Gone}}{{else if not $l.Paused}}<button name="action" value="listpause">Pause</button>{{else if .Gate}}<button name="action" value="listresume" data-wait="Waiting for {{.Gate}}">Resume</button>{{end}}<button class="quiet" name="action" value="listoff">Remove</button></form>{{end}}`

var agentTemplate = template.Must(template.New("agent").Funcs(uiFuncs).Parse(uiHead + uiAgentIcons + uiGateNote + uiListRow + `{{template "head" .}}
<a class="back" href="/ui/agents">{{template "icon" "back"}}Agents</a>
{{template "notice" .}}
{{if not .Gate}}{{template "gatenote" .}}{{end}}
<section class="hero">{{template "agenticon" .Agent.Kind}}<div class="grow"><h1>{{.Agent.Title}}</h1><span class="cap">{{if .Agent.Waiting}}Connected, but it has not called Watsagent yet.{{with .Agent.Next}} {{.}}{{end}}{{else}}{{.Agent.Used}}{{end}}</span></div>
<form method="post" action="/ui/agents"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="agent" value="{{.Agent.Name}}">{{if .Gate}}<button name="action" value="revoke" data-wait="Waiting for {{.Gate}}">{{if .Agent.Kind}}Disconnect{{else}}Remove{{end}}</button>{{end}}</form></section>
<section class="group"><h2>What it may do</h2><div class="rows">
<div class="row"><span class="grow"><strong>Read {{if .May.ReadsAll}}every chat{{else if .May.Synced}}the chats you sync{{else}}{{.May.Chats}} {{if eq .May.Chats 1}}chat{{else}}chats{{end}}{{end}}</strong><span class="cap">{{if .May.ReadsAll}}It was set up in a terminal to read everything saved here.{{else if .May.Synced}}{{.May.Chats}} now, and any you add later{{else}}Approved earlier. Connect it again to use every chat you sync.{{end}}{{if .May.Expires}} Expires {{.May.Expires}}.{{end}}</span></span>{{if .May.Synced}}<a class="btn" href="/ui/chats/pick">Choose chats</a>{{end}}</div>
<form class="row" method="post" action="/ui/agents"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="agent" value="{{.Agent.Name}}"><input type="hidden" name="back" value="view"><span class="grow"><strong id="send-label">Send messages</strong><span class="cap">{{if and .May.ReadsAll (not .May.CanSend)}}It reads every chat, so set it up again in a terminal to let it send.{{else}}In those chats. Anywhere else, it asks you about each message.{{end}}</span></span>
{{if or .May.CanSend (and .Gate (not .May.ReadsAll))}}<button class="switch" role="switch" name="action" value="{{if .May.CanSend}}stopsend{{else}}allowsend{{end}}" aria-checked="{{.May.CanSend}}" aria-labelledby="send-label"{{if not .May.CanSend}} data-wait="Waiting for {{.Gate}}"{{end}}></button>{{else}}<span class="val">Off</span>{{end}}</form>
<form class="row" method="post" action="/ui/agents"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="agent" value="{{.Agent.Name}}"><input type="hidden" name="back" value="view"><span class="grow"><strong id="open-label">Open photos and files</strong><span class="cap">One at a time, saved on this computer. This sends nothing.</span></span>
{{if or .May.CanOpen .Gate}}<button class="switch" role="switch" name="action" value="{{if .May.CanOpen}}stopmedia{{else}}allowmedia{{end}}" aria-checked="{{.May.CanOpen}}" aria-labelledby="open-label"{{if not .May.CanOpen}} data-wait="Waiting for {{.Gate}}"{{end}}></button>{{else}}<span class="val">Off</span>{{end}}</form>
</div></section>
<section class="group"><h2>Numbers it may message without asking</h2><div class="rows">
{{range .Lists}}{{template "listrow" (listctx $.CSRF $.Gate true .)}}{{end}}
{{if not .May.CanSend}}<div class="row"><span class="grow mut">Turn on Send messages to approve numbers.</span></div>{{else if .Gate}}<a class="row" href="/ui/agents/numbers?a={{.Agent.Name}}"><span class="grow"><strong>{{if .Lists}}Replace these numbers{{else}}Add numbers{{end}}</strong><span class="cap">Such as a guest list. No other number is allowed by this.</span></span>{{template "icon" "chev"}}</a>{{else if not .Lists}}<div class="row"><span class="grow mut">None</span></div>{{end}}
</div></section>
<div class="rows group"><a class="row" href="/ui/sent?by=agents"><span class="grow"><strong>What agents sent</strong></span>{{template "icon" "chev"}}</a></div>
{{template "foot" .}}`))

var agentNumbersTemplate = template.Must(template.New("numbers").Funcs(uiFuncs).Parse(uiHead + uiGateNote + `{{template "head" .}}
<a class="back" href="/ui/agents/view?a={{.Agent.Name}}">{{template "icon" "back"}}{{.Agent.Title}}</a>
<header class="page-h"><h1>Numbers {{.Agent.Title}} may message</h1></header>
{{template "notice" .}}
{{if not .Gate}}{{template "gatenote" .}}
{{else if not .May.CanSend}}<p>Turn on Send messages for {{.Agent.Title}} first.</p>
{{else}}<form method="post" action="/ui/agents" enctype="multipart/form-data"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="back" value="numbers"><input type="hidden" name="agent" value="{{.Agent.Name}}">
<label class="field"><span>Phone numbers, one on each line</span><textarea name="numbers" rows="7" placeholder="+15551230000" spellcheck="false"></textarea></label>
<label class="field"><span>Or a file with the numbers (.txt or .csv)</span><input type="file" name="file" accept=".txt,.csv,text/plain,text/csv"></label>
<div class="pair"><label class="field"><span>New numbers an hour</span><select name="rate">{{range .Paces}}<option>{{.}}</option>{{end}}</select></label>
<label class="field"><span>Ends</span><select name="ends"><option value="1d">In 1 day</option><option value="7d" selected>In 7 days</option><option value="30d">In 30 days</option><option value="none">When I remove it</option></select></label></div>
<p class="cap">Each number gets one message until it replies, spaced at random. A number that replies STOP is removed.{{if .Lists}} This replaces the numbers approved before, and keeps track of who was messaged.{{end}}</p>
<div class="foot"><a class="btn quiet" href="/ui/agents/view?a={{.Agent.Name}}">Cancel</a><button class="go" name="action" value="liston" data-wait="Waiting for {{.Gate}}">Approve numbers</button></div></form>{{end}}
{{template "foot" .}}`))
