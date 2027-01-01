package api

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gehariharan/wasync/internal/humancheck"
	"github.com/gehariharan/wasync/internal/prefs"
)

// The Choose chats page: one list with a switch per chat, the same list as
// /ui/api/chats. Each switch saves that one chat at once, so nothing is lost by
// searching or changing tabs.

type pickRow struct {
	ID, Name, Last, Picture string
	Syncing                 bool
}

type pickTab struct {
	Label, Href string
	N           int
	Current     bool
}

type pickData struct {
	uiData
	Paired bool
	// InSetup is step 2 of setup; Base is the page's own address.
	InSetup        bool
	Base           string
	Tabs           []pickTab
	Tab, Query     string
	Show           int
	Rows           []pickRow
	Unnamed        int
	UnnamedHref    string
	MoreHref       string
	Narrow         bool
	Syncing, Total int
	SelectAll      int
	History        bool
	SaveMedia      bool
	// DoneHref is where Done goes outside setup.
	DoneHref string
}

const (
	pickPagePath  = "/ui/chats/pick"
	pickSetupPath = "/ui/setup/chats"
)

// pickHref is the page address for a tab, search and number of rows shown.
func pickHref(base, tab, query string, show int) string {
	v := url.Values{}
	if tab != pickTabAll {
		v.Set("tab", tab)
	}
	if query != "" {
		v.Set("q", query)
	}
	if show > pickPage {
		v.Set("show", strconv.Itoa(show))
	}
	if len(v) == 0 {
		return base
	}
	return base + "?" + v.Encode()
}

func pickShow(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < pickPage {
		return pickPage
	}
	return min(n, pickMaxShow)
}

// lastActive says when a chat was last active in a few words.
func lastActive(t time.Time, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + " h ago"
	case d < 48*time.Hour:
		return "Yesterday"
	}
	return t.Local().Format("2 Jan")
}

func pickRows(chats []pickChat) []pickRow {
	rows := make([]pickRow, 0, len(chats))
	now := time.Now()
	for _, c := range chats {
		row := pickRow{ID: c.ID, Name: c.Name, Syncing: c.Syncing, Picture: c.Picture}
		if c.LastActive != nil {
			row.Last = lastActive(*c.LastActive, now)
		}
		rows = append(rows, row)
	}
	return rows
}

func (h *handler) pickPage(w http.ResponseWriter, r *http.Request, sess uiSession) {
	h.pickView(w, r, sess, false)
}

func (h *handler) chatsStep(w http.ResponseWriter, r *http.Request, sess uiSession) {
	h.reachedStep(stepChats)
	h.pickView(w, r, sess, true)
}

func (h *handler) pickView(w http.ResponseWriter, r *http.Request, sess uiSession, inSetup bool) {
	d := &pickData{uiData: uiData{CSRF: sess.csrf, Title: "Choose chats", View: "pick", Fit: true}, InSetup: inSetup, Base: pickPagePath, DoneHref: h.homePath()}
	if inSetup {
		d.Base, d.Setup = pickSetupPath, h.setupFrameFor(stepChats, true)
	}
	h.noticeFrom(r, &d.uiData)
	q := r.URL.Query()
	d.Tab, d.Query, d.Show = pickTabKey(q.Get("tab")), humancheck.Clean(q.Get("q"), 60), pickShow(q.Get("show"))
	list, err := h.listPick(r.Context(), pickQuery{Tab: d.Tab, Query: d.Query, Limit: d.Show})
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	if d.Paired = list.Paired; !d.Paired {
		if inSetup {
			http.Redirect(w, r, "/ui/setup/link", http.StatusSeeOther)
			return
		}
		h.webRender(w, r, pickTemplate, d)
		return
	}
	d.Syncing, d.Total, d.SelectAll, d.Rows = list.Syncing, list.Total, list.SelectAll, pickRows(list.Chats)
	for _, t := range []struct {
		key, label string
		n          int
	}{{pickTabAll, "All", list.Counts.All}, {pickTabSelected, "Syncing", list.Counts.Selected}, {pickTabGroups, "Groups", list.Counts.Groups}, {pickTabPeople, "People", list.Counts.People}} {
		d.Tabs = append(d.Tabs, pickTab{Label: t.label, Href: pickHref(d.Base, t.key, d.Query, pickPage), N: t.n, Current: t.key == d.Tab})
	}
	if list.Unnamed != nil {
		d.Unnamed, d.UnnamedHref = list.Unnamed.Count, pickHref(d.Base, pickTabUnnamed, "", pickPage)
	}
	if list.NextOffset != nil {
		if d.Show < pickMaxShow {
			d.MoreHref = pickHref(d.Base, d.Tab, d.Query, d.Show+pickPage)
		} else {
			d.Narrow = true
		}
	}
	s, _ := h.prefs.Get()
	d.History, d.SaveMedia = !s.AgentOnly(), s.MediaOn()
	h.webRender(w, r, pickTemplate, d)
}

// pickSave saves one change from the page: sync=CHAT or stop=CHAT for one
// chat, action=selectall to sync every unselected chat matching the active tab
// and search, action=clearall to stop syncing everything, action=media for the
// "Save photos, videos and files" box, or action=next (setup) and
// action=done, which save the box and move on.
func (h *handler) pickSave(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) {
		return
	}
	base := pickPagePath
	if r.URL.Path == pickSetupPath {
		base = pickSetupPath
	}
	back := func(notice, chat string) {
		if r.PostForm.Get("back") == "chat" && chat != "" { // the switch in an open chat
			if notice == "" {
				notice = "syncon"
				if r.PostForm.Get("stop") != "" {
					notice = "syncoff"
				}
			}
			http.Redirect(w, r, "/ui/chats?"+url.Values{"c": {chat}, "n": {notice}}.Encode(), http.StatusSeeOther)
			return
		}
		to := pickHref(base, pickTabKey(r.PostForm.Get("tab")), humancheck.Clean(r.PostForm.Get("q"), 60), pickShow(r.PostForm.Get("show")))
		if notice != "" {
			sep := "?"
			if strings.Contains(to, "?") {
				sep = "&"
			}
			to += sep + "n=" + url.QueryEscape(notice)
		}
		if chat != "" && safeFragment(chat) {
			to += "#c-" + chat // back to the row that was pressed
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
	switch action := r.PostForm.Get("action"); action {
	case "media", "next", "done":
		on := r.PostForm.Get("save_media") == "on"
		if _, err := h.prefs.Update(func(s *prefs.Settings) { s.SaveMedia = &on }); err != nil {
			back("failed", "")
			return
		}
		switch action {
		case "next":
			http.Redirect(w, r, "/ui/setup/running", http.StatusSeeOther)
		case "done":
			http.Redirect(w, r, h.homePath(), http.StatusSeeOther)
		default:
			back("saved", "")
		}
		return
	}
	account, err := h.store.Account(r.Context())
	if err != nil || account == nil {
		back("unpaired", "")
		return
	}
	var ch pickChange
	chat := ""
	// The page's box says whether to ask for older messages; unticked
	// boxes are not sent, so the box's presence is marked separately.
	wantHistory := func() bool {
		return r.PostForm.Get("history") == "yes" || r.PostForm.Get("historybox") != "1" && h.historyDefault()
	}
	switch {
	case r.PostForm.Get("action") == "clearall":
		ch.All = true
	case r.PostForm.Get("action") == "selectall":
		chats, err := h.store.PickerChats(r.Context(), account.ID)
		if err != nil {
			back("failed", "")
			return
		}
		tab := pickTabKey(r.PostForm.Get("tab"))
		query := humancheck.Clean(r.PostForm.Get("q"), 60)
		ch.Chats, ch.Sync, ch.History = h.filterPickChats(r.Context(), chats, tab, query).unselectedIDs(), true, wantHistory()
	case r.PostForm.Get("sync") != "":
		chat = r.PostForm.Get("sync")
		ch.Chats, ch.Sync, ch.History = []string{chat}, true, wantHistory()
	case r.PostForm.Get("stop") != "":
		chat = r.PostForm.Get("stop")
		ch.Chats = []string{chat}
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if _, err = h.applyPick(r.Context(), account.ID, ch); err != nil {
		if errors.Is(err, errUnknownChat) {
			back("invalid", "")
			return
		}
		back("failed", chat)
		return
	}
	back("", chat)
}

// safeFragment reports whether a chat ID can be put in an address's fragment
// as it is: WhatsApp's IDs are digits, letters, dots, dashes and one @.
func safeFragment(id string) bool {
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '@' || r == '.' || r == '-' || r == '_' || r == ':') {
			return false
		}
	}
	return id != ""
}

var pickTemplate = template.Must(template.New("pick").Funcs(uiFuncs).Parse(uiHead + `{{template "head" .}}
{{if .InSetup}}<header class="stage-h"><h1>Choose chats to sync</h1><p class="lead">Watsagent keeps a copy of these chats on this computer, for you and your agents. Nothing changes on your phone.</p></header>
{{else}}<header class="page-h"><h1 class="grow">Choose chats</h1>{{if .Paired}}<a class="btn go" href="{{.DoneHref}}">Done</a>{{end}}</header>{{end}}
{{template "notice" .}}
{{if not .Paired}}<div class="empty">{{template "icon" "phone"}}<strong>No phone is linked</strong><a class="btn go" href="/ui/setup">Link your phone</a></div>
{{else}}
<div class="pick-bar"><form class="search" role="search" method="get" action="{{.Base}}" data-search>{{template "icon" "search"}}{{if ne .Tab "all"}}<input type="hidden" name="tab" value="{{.Tab}}">{{end}}<input type="search" name="q" value="{{.Query}}" placeholder="Search by name or number" aria-label="Search chats" autocomplete="off" spellcheck="false"></form>
<nav class="seg" data-slide aria-label="Kinds of chat">{{range .Tabs}}<a href="{{.Href}}" data-key="{{.Label}}"{{if .Current}} aria-current="true"{{end}}>{{.Label}} <span class="n">{{.N}}</span></a>{{end}}</nav></div>
<form method="post" action="{{.Base}}" class="pick-form"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="tab" value="{{.Tab}}"><input type="hidden" name="q" value="{{.Query}}"><input type="hidden" name="show" value="{{.Show}}"><input type="hidden" name="historybox" value="1">
<div class="pick-list" tabindex="-1">
{{range .Rows}}<button class="pick-row" role="switch" id="c-{{.ID}}" data-key="{{.ID}}" name="{{if .Syncing}}stop{{else}}sync{{end}}" value="{{.ID}}" aria-checked="{{.Syncing}}" aria-label="Sync {{.Name}}"><span class="av sm"><img src="{{.Picture}}" alt="" width="32" height="32" loading="lazy"></span><span class="grow"><span class="nm">{{.Name}}</span>{{if .Last}}<span class="cap">{{.Last}}</span>{{end}}</span><span class="knob" aria-hidden="true"></span></button>
{{else}}{{if not .Unnamed}}<div class="empty"><span>{{if .Query}}No chat matches “{{.Query}}”.{{else}}Nothing is syncing yet.{{end}}</span></div>{{end}}{{end}}
{{if .Unnamed}}<a class="pick-row" href="{{.UnnamedHref}}"><span class="grow mut">{{.Unnamed}} chats without a name</span>{{template "icon" "chev"}}</a>{{end}}
{{if .MoreHref}}<a class="btn quiet more" data-auto href="{{.MoreHref}}">Show more</a>{{else if .Narrow}}<p class="cap more">More chats match. Search to narrow the list.</p>{{end}}
</div>
<div class="pick-foot"><div class="grow"><label class="tick"><input type="checkbox" name="history" value="yes"{{if .History}} checked{{end}}> <span>Bring in older messages too, when a chat starts syncing</span></label>
{{if .InSetup}}<label class="tick"><input type="checkbox" name="save_media" value="on"{{if .SaveMedia}} checked{{end}}> <span>Save photos, videos and files, not only text</span></label>{{end}}</div>
<span class="mut" role="status">{{.Syncing}} syncing</span>{{if .SelectAll}}<button class="quiet" name="action" value="selectall">Sync all {{.SelectAll}}</button>{{else if and .Syncing (eq .Tab "selected") (not .Query)}}<button class="quiet" name="action" value="clearall">Stop all</button>{{end}}</div>
{{if .InSetup}}<div class="foot"><a class="btn quiet" href="/ui/setup/link">Back</a><button class="go big" name="action" value="next">Continue</button></div>{{end}}
</form>
{{end}}
{{template "foot" .}}`))
