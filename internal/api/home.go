package api

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gehariharan/wasync/internal/agentauth"
	"github.com/gehariharan/wasync/internal/agentconnect"
	"github.com/gehariharan/wasync/internal/humancheck"
)

// Home is the app's first page for "For my AI agents only" (decision D13):
// whether all is well, the send requests that need the person, the connected
// agents and the chats they can use. It never shows message text, apart from
// the message an agent asks to send, which the person must read to decide.

// homeRequests is how many waiting requests Home shows before "See all".
const homeRequests = 3

// homeAgent is one connected agent on Home.
type homeAgent struct {
	// Name is the agent's credential; Kind its app, when wasync connected one.
	Name, Kind, Title, Can, Used string
	// Next says how to make an app that never called pick up the tools.
	Next    string
	Waiting bool
}

type homeData struct {
	uiData
	Headline, Status string
	StatusWarn       bool
	Requests         []uiAgentRequest
	AllWaiting       int
	Agents           []homeAgent
	Chats            int
	Faces            []pickRow
	Names            string
}

func (h *handler) homePage(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if h.activeDisconnect().Active() && r.URL.Query().Get("stay") != "1" {
		http.Redirect(w, r, connectionPath, http.StatusSeeOther)
		return
	}
	d := &homeData{uiData: uiData{CSRF: sess.csrf, Gate: h.confirmName(r), Title: "Watsagent", Remote: remoteLogin(r) != ""}}
	h.noticeFrom(r, &d.uiData)
	account, err := h.store.Account(r.Context())
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	if account == nil {
		http.Redirect(w, r, "/ui/setup", http.StatusSeeOther)
		return
	}
	reqs := h.agentRequestRows(r.Context(), account.ID)
	d.AllWaiting = len(reqs)
	if len(reqs) > homeRequests {
		reqs = reqs[:homeRequests]
	}
	d.Requests = reqs
	d.Agents = h.homeAgents(time.Now())
	groups, err := h.store.GroupSummaries(r.Context(), account.ID)
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	var last *time.Time
	var names []string
	for _, g := range groups {
		if !g.PersonSynced() {
			continue
		}
		d.Chats++
		if g.LastMessage != nil && (last == nil || g.LastMessage.After(*last)) {
			last = g.LastMessage
		}
		name := humancheck.Clean(g.Name, 40)
		if len(names) < 3 {
			names = append(names, name)
		}
		if len(d.Faces) < 5 {
			d.Faces = append(d.Faces, pickRow{ID: g.ID, Name: name, Picture: avatarPath(g.ID)})
		}
	}
	if d.Chats > len(names) {
		d.Names = fmt.Sprintf("%s and %d more", strings.Join(names, ", "), d.Chats-len(names))
	} else {
		d.Names = strings.Join(names, ", ")
	}
	d.Headline, d.Status, d.StatusWarn = h.statusLine(d.Chats, last)
	h.webRender(w, r, homeTemplate, d)
}

// statusLine is what Home opens with: whether WhatsApp is connected, then how
// many chats sync and when the last message came.
func (h *handler) statusLine(chats int, last *time.Time) (string, string, bool) {
	head, warn := "Running", false
	if h.status != nil {
		switch h.status().Connection {
		case "online", "":
		case "connecting", "reconnecting":
			head, warn = "Connecting to WhatsApp", true
		default:
			head, warn = "WhatsApp is not connected", true
		}
	}
	line := "Syncing " + plural(chats, "chat") + "."
	if last != nil {
		line += " Last message " + ago(time.Since(*last)) + "."
	}
	return head, line, warn
}

// homeAgents lists the active agents: the apps wasync connected first, then
// agents connected by name.
func (h *handler) homeAgents(now time.Time) []homeAgent {
	clients, _ := agentauth.List(h.dataDir)
	kinds := h.agentKinds()
	var out []homeAgent
	for i := range clients {
		c := &clients[i]
		if c.Status(now) != "active" {
			continue
		}
		kind := kinds[c.ID]
		a := homeAgent{Name: c.Name, Kind: kind, Title: humancheck.Clean(agentTitle(kind, c.Name), 40), Can: canDo(c), Used: "Never used"}
		if app, ok := agentconnect.Lookup(kind); ok {
			a.Next = app.Next
		}
		if seen := h.agents.LastSeen(c.ID); !seen.IsZero() {
			a.Used = "Used " + ago(now.Sub(seen))
		} else {
			a.Waiting = true
		}
		out = append(out, a)
	}
	// Apps wasync connected come first, in a stable order.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Kind != "" && out[j-1].Kind == ""; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// canDo says in words what an agent's credential lets it do.
func canDo(c *agentauth.Client) string {
	var can []string
	if c.HasScope(agentauth.ScopeReadMessages) || c.HasScope(agentauth.ScopeReadChats) {
		can = append(can, "read")
	}
	if c.HasScope(agentauth.ScopeReadMedia) {
		can = append(can, "open files")
	}
	if c.HasScope(agentauth.ScopeSend) {
		can = append(can, "reply")
	}
	if c.HasScope(agentauth.ScopeReact) {
		can = append(can, "react")
	}
	if c.HasScope(agentauth.ScopeEditOwn) {
		can = append(can, "edit")
	}
	switch len(can) {
	case 0:
		return "Can do nothing yet"
	case 1:
		return "Can " + can[0]
	}
	return "Can " + strings.Join(can[:len(can)-1], ", ") + " and " + can[len(can)-1]
}

func avatarPath(chat string) string { return "/ui/avatar?c=" + url.QueryEscape(chat) }

// agentRequestRows are the waiting agent send requests as the approval rows
// on Home and the Approvals page show them, oldest first.
func (h *handler) agentRequestRows(ctx context.Context, account int64) []uiAgentRequest {
	kinds := h.agentKinds()
	now := time.Now()
	var out []uiAgentRequest
	for _, p := range h.agentRequests(ctx, account) {
		v := uiAgentRequest{ID: p.ID, Short: p.ID[len(p.ID)-6:], Kind: kinds[p.agentID], Text: p.Text, Minutes: int(p.ExpiresAt.Sub(now).Round(time.Minute) / time.Minute), Asked: ago(now.Sub(p.AskedAt))}
		v.Agent = agentTitle(v.Kind, p.Agent)
		switch {
		case p.NewNumber:
			v.To, v.Note = p.Phone, "A new number, not in your chats"
		case p.ChatName != "" && !numberName(p.Chat, p.ChatName):
			v.To = p.ChatName
		case p.Phone != "":
			// Raw addresses are never shown: a chat known only by its number shows the number.
			v.To = p.Phone
		default:
			v.To = "a chat without a name"
		}
		switch {
		case v.Note != "":
		case p.Synced:
			v.Note = "You sync this chat, but this agent may not use it"
		default:
			v.Note = "Not one of the chats you sync"
		}
		out = append(out, v)
	}
	return out
}

// requestsView is what the request rows need from their page.
type requestsView struct {
	Requests         []uiAgentRequest
	CSRF, Gate, Back string
}

// uiRequestRows draws each waiting request as a card: who wants to write to
// whom, and the message exactly as it would go out. Approving is one request
// at a time, each with its own system prompt naming that message; there is
// deliberately no "Approve all".
const uiRequestRows = `{{define "requests"}}{{range .Requests}}<article class="ask" data-key="{{.ID}}"><header class="ask-h">{{template "agenticon" .Kind}}<div class="grow"><p><strong>{{.Agent}}</strong> wants to message <strong>{{.To}}</strong></p><span class="cap">{{.Note}}</span></div></header>
<div class="bub">{{.Text}}</div>
<footer class="ask-f"><span class="cap">Asked {{.Asked}}, expires in {{.Minutes}} min</span><form method="post" action="/ui/decide"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="back" value="{{$.Back}}"><button name="action" value="reject">Decline</button>{{if $.Gate}}<button class="go" name="action" value="approve" data-wait="Waiting for {{$.Gate}}">Approve and send</button>{{end}}</form></footer></article>
{{end}}{{end}}`

var homeTemplate = template.Must(template.New("home").Funcs(uiFuncs).Parse(uiHead + uiAgentIcons + uiRequestRows + `{{template "head" .}}
{{template "notice" .}}
<section class="hero" role="status"><span class="hero-ic{{if .StatusWarn}} warn{{end}}">{{if .StatusWarn}}{{template "icon" "warn"}}{{else}}{{template "icon" "check"}}{{end}}</span><div class="grow"><h1>{{.Headline}}</h1><span class="cap">{{.Status}}</span></div></section>
{{if .Requests}}<section class="group"><div class="group-h"><h2>{{if eq .AllWaiting 1}}1 message needs{{else}}{{.AllWaiting}} messages need{{end}} your OK</h2>{{if gt .AllWaiting 1}}<form method="post" action="/ui/decide"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="back" value="/ui/home"><button class="quiet" name="action" value="decline-all">Decline all</button></form>{{end}}</div>
{{template "requests" (requests .Requests .CSRF .Gate "/ui/home")}}
{{if gt .AllWaiting (len .Requests)}}<p><a href="/ui/approvals">See all {{.AllWaiting}}</a></p>{{end}}
{{if .Gate}}<p class="cap">Approving asks for {{.Gate}}, then sends exactly that message once.</p>{{else if .Remote}}<p class="cap">To approve from this device, <a href="/ui/settings#devices">set it up with a passkey</a>.</p>{{else}}<p class="cap">This computer cannot show a system confirmation, so requests can only be declined here.</p>{{end}}</section>{{end}}
<section class="group"><h2>Agents</h2><div class="rows">{{range .Agents}}<a class="row" data-key="{{.Name}}" href="/ui/agents/view?a={{.Name}}">{{template "agenticon" .Kind}}<span class="grow"><strong>{{.Title}}</strong><span class="cap">{{.Used}}</span></span>{{template "icon" "chev"}}</a>
{{else}}<div class="row"><span class="grow mut">No agent is connected yet.</span><a class="btn go" href="/ui/agents/connect">Connect an agent</a></div>{{end}}</div></section>
<section class="group"><h2>Chats they can use</h2><div class="rows"><a class="row" href="/ui/chats/pick">{{if .Faces}}<span class="faces">{{range .Faces}}<span class="av sm"><img src="{{.Picture}}" alt="" width="32" height="32"></span>{{end}}</span>{{end}}<span class="grow"><strong>{{.Chats}} {{if eq .Chats 1}}chat{{else}}chats{{end}}</strong>{{if .Names}}<span class="cap">{{.Names}}</span>{{end}}</span>{{template "icon" "chev"}}</a></div>
<p class="cap">Your messages are not shown here. To read chats in Watsagent, turn that on in <a href="/ui/settings#use">Settings</a>.</p></section>
{{template "foot" .}}`))
