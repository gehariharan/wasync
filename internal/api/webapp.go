package api

import (
	"context"
	"fmt"
	"hash/fnv"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gehariharan/wasync/internal/agentauth"
	"github.com/gehariharan/wasync/internal/humancheck"
	"github.com/gehariharan/wasync/internal/sentlog"
	"github.com/gehariharan/wasync/internal/storage"
)

// Chats is the screen people have open most: the chats being synced with what
// was last said in each, the open one beside them, and one field to write in.
// It shows message text, so it is only served to a browser that holds a
// session. Choosing whether a chat syncs is a capture choice that needs no
// system prompt: an agent still sees nothing it has not been given.

const (
	maxChatRows  = 300
	threadPage   = 100  // messages shown when a chat opens
	threadMore   = 200  // how many each "Earlier messages" adds
	threadMax    = 1100 // the most one page shows
	maxBodyRunes = 4000
	previewRunes = 90
	// runGap is how long after a message the next one by the same person still
	// belongs to the same run, under one name and one time.
	runGap = 5 * time.Minute
)

type chatRow struct {
	ID, Name          string
	Syncing, Selected bool
	// By and Preview are who wrote the newest message and what it says;
	// ByAgent marks one an agent sent.
	By, Preview   string
	ByAgent, Mine bool
	Last          string
	LastID        string // the newest message, so the page can tell what is new
}

// chatQuote is the start of the message another one answers.
type chatQuote struct{ Key, Who, Text string }

// chatReaction is one emoji under a message and who chose it.
type chatReaction struct {
	Emoji, Who string
	N          int
	Mine       bool
}

type chatMsg struct {
	Key   string // the message's ID, so a redrawn page keeps it in place
	Me    bool
	Agent bool // sent by an agent, in the person's name
	Kind  string
	// Who is the name above a run of messages, Tint its colour; both empty
	// where the chat says it already.
	Who, Tint, Text, Time string
	Edited, Deleted       bool
	EditUnread            bool // edited, but the new text could not be read
	Emoji                 bool // nothing but a few emoji
	Day                   string
	First, End            bool // starts, ends a run
	Quote                 *chatQuote
	Reactions             []chatReaction
	Att                   *chatAttachment
}

// openChat is the chat on the right.
type openChat struct {
	ID, Name string
	Syncing  bool
	// Readers names the agents that may read it, in words; "" when none may.
	Readers string
	Count   int64
}

type chatsData struct {
	uiData
	Paired         bool
	Query          string
	Rows           []chatRow
	More           int
	All            bool
	Cur            *openChat
	Messages       []chatMsg
	EarlierHref    string
	Syncing, Total int
	CanSend        bool
	New            bool // the right pane is a new message
	MediaMode      string
	CanDownload    bool
}

func initials(name string) string {
	var out []rune
	for _, w := range strings.Fields(name) {
		for _, r := range w {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out = append(out, unicode.ToUpper(r))
				break
			}
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "#"
	}
	return string(out)
}

// tint picks one of n colours for a name or address, always the same one.
func tint(s string, n uint32) uint32 {
	sum := fnv.New32a()
	_, _ = sum.Write([]byte(s))
	return sum.Sum32() % n
}

// bodyText makes message text safe to show: control characters other than line
// breaks are dropped and very long text is cut.
func bodyText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r == '\u200d' || r == '\ufe0f' {
			return r // these hold emoji such as families and hearts together
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxBodyRunes {
		s = string(r[:maxBodyRunes-1]) + "…"
	}
	return strings.TrimSpace(s)
}

// oneLine is message text on a single line, cut to n characters.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(bodyText(s)), " ")
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// emojiOnly reports whether s is one to three emoji and nothing else.
func emojiOnly(s string) bool {
	n := 0
	for _, r := range s {
		switch {
		case r == '\u200d' || r == '\ufe0f' || r >= 0x1f3fb && r <= 0x1f3ff: // joins and skin tones
		case r >= 0x1f000 || r >= 0x2600 && r <= 0x27bf:
			n++
		default:
			return false
		}
	}
	return n > 0 && n <= 3
}

func shortTime(t time.Time) string {
	t = t.Local()
	if time.Since(t) < 20*time.Hour {
		return t.Format("15:04")
	}
	return t.Format("2 Jan 15:04")
}

// daysAgo is how many midnights lie between t and now.
func daysAgo(t, now time.Time) int {
	t, now = t.Local(), now.Local()
	day := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, time.UTC)
	}
	return int(day(now).Sub(day(t)).Hours() / 24)
}

// listTime is when a chat was last active, as short as it can be said.
func listTime(t, now time.Time) string {
	switch n := daysAgo(t, now); {
	case n <= 0:
		return t.Local().Format("15:04")
	case n == 1:
		return "Yesterday"
	case n < 7:
		return t.Local().Format("Mon")
	case t.Local().Year() == now.Local().Year():
		return t.Local().Format("2 Jan")
	}
	return t.Local().Format("2 Jan 2006")
}

// dayName heads the messages of one day.
func dayName(t, now time.Time) string {
	switch n := daysAgo(t, now); {
	case n <= 0:
		return "Today"
	case n == 1:
		return "Yesterday"
	case n < 7:
		return t.Local().Format("Monday")
	case t.Local().Year() == now.Local().Year():
		return t.Local().Format("Monday 2 January")
	}
	return t.Local().Format("2 January 2006")
}

// readingAgents lists the active agents that may read message text, with
// the chats their approved recipient lists let them read.
func (h *handler) readingAgents(ctx context.Context) []agentauth.Client {
	clients, _ := agentauth.List(h.dataDir)
	now := time.Now()
	var out []agentauth.Client
	for _, c := range clients {
		if c.Status(now) == "active" && c.HasScope(agentauth.ScopeReadMessages) {
			if c.Restricted() {
				c.ListChats = h.listReads(ctx, c.ID)
			}
			out = append(out, c)
		}
	}
	return out
}

// agentFace is how screens show an agent: its app's name and icon.
type agentFace struct{ Title, Kind string }

// agentFaces maps the names of agents, past ones too, to how they are shown.
func (h *handler) agentFaces() map[string]agentFace {
	out := map[string]agentFace{}
	kinds := h.agentKinds()
	clients, _ := agentauth.List(h.dataDir)
	for _, c := range clients {
		if f, ok := out[c.Name]; ok && f.Kind != "" {
			continue
		}
		out[c.Name] = agentFace{humancheck.Clean(agentTitle(kinds[c.ID], c.Name), 40), kinds[c.ID]}
	}
	return out
}

func faceOf(faces map[string]agentFace, name string) agentFace {
	if f, ok := faces[name]; ok {
		return f
	}
	return agentFace{Title: humancheck.Clean(name, 40)}
}

// andList joins names the way a sentence does.
func andList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func (h *handler) webRender(w http.ResponseWriter, r *http.Request, t *template.Template, data any) {
	h.frameFor(r, data)
	if f, ok := data.(framed); ok && len(f.frame().Scripts) > 0 {
		w.Header().Set("Content-Security-Policy", scriptPolicy)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.Execute(w, data); err != nil {
		http.Error(w, "page error", http.StatusInternalServerError)
	}
}

func (h *handler) chatsPage(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if h.activeDisconnect().Active() && r.URL.Query().Get("stay") != "1" && r.URL.Query().Get("c") == "" && r.URL.Query().Get("all") == "" && r.URL.Query().Get("q") == "" {
		http.Redirect(w, r, connectionPath, http.StatusSeeOther)
		return
	}
	h.chatsView(w, r, sess, false)
}

// chatsView renders the chats screen; with newMessage the right pane is a new
// message instead of an open chat.
func (h *handler) chatsView(w http.ResponseWriter, r *http.Request, sess uiSession, newMessage bool) {
	d := &chatsData{uiData: uiData{CSRF: sess.csrf, Title: "Chats", Full: true, View: "chats"}, CanSend: h.sender != nil, CanDownload: h.mediaDownload != nil}
	h.noticeFrom(r, &d.uiData)
	account, err := h.store.Account(r.Context())
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	if account == nil {
		d.Full = false
		h.webRender(w, r, chatsTemplate, d)
		return
	}
	d.Paired = true
	groups, err := h.store.GroupSummaries(r.Context(), account.ID)
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	// Newest conversation first, like a chat app; chats that are not syncing follow.
	sort.SliceStable(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		switch {
		case a.Enabled != b.Enabled:
			return a.Enabled
		case a.LastMessage == nil || b.LastMessage == nil:
			return a.LastMessage != nil
		}
		return a.LastMessage.After(*b.LastMessage)
	})
	q := r.URL.Query()
	d.All = q.Get("all") == "1"
	d.Query = humancheck.Clean(q.Get("q"), 60)
	needle := strings.ToLower(strings.TrimSpace(d.Query))
	want := q.Get("c")
	d.New = newMessage
	d.Picked = (want != "" || newMessage) && q.Get("list") != "1"
	names := map[string]string{}
	d.Total = len(groups)
	var cur *storage.Group
	now := time.Now()
	var listed []string
	for i := range groups {
		g := &groups[i]
		names[g.ID] = humancheck.Clean(g.Name, 80)
		if g.Enabled {
			d.Syncing++
		}
		if g.ID == want {
			cur = g
		}
		// The list holds the chats that sync; a search looks through all.
		if needle == "" && !g.Enabled && !d.All || needle != "" && !strings.Contains(strings.ToLower(names[g.ID]), needle) {
			continue
		}
		if len(d.Rows) == maxChatRows {
			d.More++
			continue
		}
		row := chatRow{ID: g.ID, Name: names[g.ID], Syncing: g.Enabled}
		if g.LastMessage != nil {
			row.Last = listTime(*g.LastMessage, now)
		}
		d.Rows = append(d.Rows, row)
		listed = append(listed, g.ID)
		if cur == nil && want == "" && !newMessage && len(d.Rows) == 1 && needle == "" {
			cur = g
		}
	}
	faces := h.agentFaces()
	newest, err := h.store.LastMessages(r.Context(), account.ID, listed)
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	for i := range d.Rows {
		row := &d.Rows[i]
		row.Selected = cur != nil && row.ID == cur.ID
		m, ok := newest[row.ID]
		if !ok {
			row.Preview = "No messages yet"
			if !row.Syncing {
				row.Preview = "Not syncing"
			}
			continue
		}
		row.LastID, row.Preview, row.Mine = m.MessageID, previewText(m), m.FromMe
		switch {
		case m.FromMe && m.SentBy != "":
			row.By, row.ByAgent = faceOf(faces, m.SentBy).Title, true
		case m.FromMe:
			row.By = "You"
		case storage.ChatKind(row.ID) != "direct":
			row.By, _, _ = strings.Cut(senderName(names, m), " ")
		}
	}
	if cur != nil {
		if err := h.openThread(r, d, account.ID, cur, names, faces); err != nil {
			http.Error(w, "archive unavailable", http.StatusInternalServerError)
			return
		}
		d.Title = d.Cur.Name
	}
	h.webRender(w, r, chatsTemplate, d)
}

// openThread fills the right pane with chat g and its newest messages.
func (h *handler) openThread(r *http.Request, d *chatsData, account int64, g *storage.Group, names map[string]string, faces map[string]agentFace) error {
	ctx := r.Context()
	d.Cur = &openChat{ID: g.ID, Name: names[g.ID], Syncing: g.Enabled, Count: g.MessageCount}
	if g.Enabled {
		var readers []string
		for _, c := range h.readingAgents(ctx) {
			if c.AllowsChat(g.ID) {
				readers = append(readers, faceOf(faces, c.Name).Title)
			}
		}
		if len(readers) > 3 {
			readers = append(readers[:2:2], fmt.Sprintf("%d more agents", len(readers)-2))
		}
		d.Cur.Readers = andList(readers)
	}
	var err error
	if d.MediaMode, err = h.store.MediaPolicy(ctx, account, g.ID); err != nil {
		d.MediaMode = "inherit"
	}
	show, _ := strconv.Atoi(r.URL.Query().Get("show"))
	show = min(max(show, threadPage), threadMax)
	var items []storage.Message
	at := storage.MessageQuery{}
	for len(items) < show {
		at.Limit = min(show-len(items), 200)
		page, err := h.store.Messages(ctx, account, g.ID, at)
		if err != nil {
			return err
		}
		items = append(items, page.Items...)
		if at.Before = page.Next; page.Next == (storage.Cursor{}) {
			break
		}
	}
	if at.Before != (storage.Cursor{}) && show < threadMax {
		v := url.Values{"c": {g.ID}, "show": {strconv.Itoa(min(show+threadMore, threadMax))}}
		if d.Query != "" {
			v.Set("q", d.Query)
		}
		d.EarlierHref = "/ui/chats?" + v.Encode()
	}
	d.Messages, err = h.threadRows(ctx, account, g.ID, items, names, faces)
	return err
}

// threadRows turns messages, newest first, into what the thread shows, oldest
// first: days, runs by one person, what each message answers and the
// reactions on it. A reaction is archived as a message of its own; it belongs
// under its message, so it never gets a bubble.
func (h *handler) threadRows(ctx context.Context, account int64, chat string, items []storage.Message, names map[string]string, faces map[string]agentFace) ([]chatMsg, error) {
	if len(items) == 0 {
		return nil, nil
	}
	direct := storage.ChatKind(chat) == "direct"
	who := func(m storage.Message) string {
		switch {
		case m.FromMe && m.SentBy != "":
			return faceOf(faces, m.SentBy).Title
		case m.FromMe:
			return "You"
		case direct:
			return names[chat]
		}
		return senderName(names, m)
	}
	var ids, answered []string
	for _, m := range items {
		if m.Type == "reaction" {
			continue
		}
		ids = append(ids, m.MessageID)
		if m.ReplyTo != "" {
			answered = append(answered, m.ReplyTo)
		}
	}
	replied, err := h.store.RepliedTo(ctx, account, chat, answered)
	if err != nil {
		return nil, err
	}
	reactions, err := h.store.Reactions(ctx, account, chat, ids, items[len(items)-1].Timestamp)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var out []chatMsg
	var last storage.Message
	for i := len(items) - 1; i >= 0; i-- {
		m := items[i]
		if m.Type == "reaction" {
			continue
		}
		msg := chatMsg{Key: m.MessageID, Me: m.FromMe, Agent: m.FromMe && m.SentBy != "", Time: m.Timestamp.Local().Format("15:04"), Edited: m.EditedAt != nil, EditUnread: m.EditUnread, Deleted: m.DeletedAt != nil, Att: attachmentFor(chat, m)}
		if msg.Agent {
			msg.Kind = faceOf(faces, m.SentBy).Kind
		}
		switch {
		case m.DeletedAt != nil:
			msg.Text = "This message was deleted."
		case strings.TrimSpace(m.Text) != "":
			msg.Text = bodyText(m.Text)
			msg.Emoji = msg.Att == nil && m.ReplyTo == "" && emojiOnly(msg.Text)
		case msg.Att != nil:
		default:
			msg.Text = noText(m)
		}
		if q, ok := replied[m.ReplyTo]; ok && m.DeletedAt == nil {
			msg.Quote = &chatQuote{Key: q.MessageID, Who: who(q), Text: previewText(q)}
		}
		msg.Reactions = reactionRow(reactions[m.MessageID], names, chat, direct)
		if len(out) == 0 || daysAgo(last.Timestamp, now) != daysAgo(m.Timestamp, now) {
			msg.Day = dayName(m.Timestamp, now)
		}
		msg.First = msg.Day != "" || who(last) != who(m) || m.Timestamp.Sub(last.Timestamp) > runGap
		if msg.First {
			if len(out) > 0 {
				out[len(out)-1].End = true
			}
			if msg.Agent || !m.FromMe && !direct {
				msg.Who = who(m)
				msg.Tint = fmt.Sprintf("c%d", tint(m.SenderID, 6))
			}
		}
		out = append(out, msg)
		last = m
	}
	if len(out) > 0 {
		out[len(out)-1].End = true
	}
	return out, nil
}

// reactionRow gathers the same emoji together, in the order they came.
func reactionRow(rs []storage.Reaction, names map[string]string, chat string, direct bool) []chatReaction {
	var out []chatReaction
	at := map[string]int{}
	for _, r := range rs {
		emoji := oneLine(r.Emoji, 12)
		if emoji == "" {
			continue
		}
		name := "You"
		if !r.FromMe {
			if name = names[chat]; !direct {
				name = senderName(names, storage.Message{SenderID: r.SenderID})
			}
		}
		i, ok := at[emoji]
		if !ok {
			i = len(out)
			at[emoji] = i
			out = append(out, chatReaction{Emoji: emoji})
		} else {
			out[i].Who += ", "
		}
		out[i].Who += name
		out[i].N++
		out[i].Mine = out[i].Mine || r.FromMe
	}
	return out
}

// noText says what a message without text or a file is.
func noText(m storage.Message) string {
	if m.Source == storage.SourceSentLog {
		return "The text of this message was not kept."
	}
	switch m.Type {
	case "poll":
		return "Poll"
	case "location", "live_location":
		return "Location"
	case "contact", "contacts":
		return "Contact"
	}
	return "Watsagent cannot show this kind of message yet."
}

// previewText is a message in one short line.
func previewText(m storage.Message) string {
	if m.DeletedAt != nil {
		return "Message deleted"
	}
	if t := oneLine(m.Text, previewRunes); t != "" {
		return t
	}
	if a := attachmentFor(m.GroupID, m); a != nil {
		return a.Name
	}
	return noText(m)
}

func senderName(names map[string]string, m storage.Message) string {
	for _, id := range []string{m.SenderID, m.SenderAlt} {
		if n := names[id]; n != "" {
			return n
		}
	}
	id := m.SenderID
	if id == "" {
		id = m.SenderAlt
	}
	if user, server, ok := strings.Cut(id, "@"); ok && server == "s.whatsapp.net" && user != "" {
		return "+" + humancheck.Clean(user, 20)
	}
	return "Member"
}

type sentRow struct {
	Key                      string
	Day, Time, Who, Kind, To string
	Text, Outcome, How       string
	Agent, Problem           bool
}

type sentData struct {
	uiData
	Paired bool
	// By is "agents", "me" or "" for everyone.
	By   string
	Rows []sentRow
}

const sentLogLimit = 100

// sentPage lists what was sent from this computer, by the owner or an agent,
// newest first. The log keeps no message text, so the text shown here is read
// back from the archive by its WhatsApp message ID, and is absent when the
// message never got an ID or is no longer archived.
func (h *handler) sentPage(w http.ResponseWriter, r *http.Request, sess uiSession) {
	d := &sentData{uiData: uiData{CSRF: sess.csrf, Title: "Sent", View: "approvals"}}
	h.noticeFrom(r, &d.uiData)
	if by := r.URL.Query().Get("by"); by == "agents" || by == "me" {
		d.By = by
	}
	account, err := h.store.Account(r.Context())
	if err != nil {
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	if account == nil {
		h.webRender(w, r, sentTemplate, d)
		return
	}
	d.Paired = true
	entries, err := h.sent.Recent(sentLogLimit)
	if err != nil {
		http.Error(w, "sent log unavailable", http.StatusInternalServerError)
		return
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Time.After(entries[j].Time) })
	names, faces, now := h.chatNames(r), h.agentFaces(), time.Now()
	for i, e := range entries {
		agent := e.Actor != sentlog.Owner
		if d.By == "agents" && !agent || d.By == "me" && agent {
			continue
		}
		row := h.sentRowFor(e, names, faces)
		row.Key = strconv.FormatInt(e.Time.UnixNano(), 36) + "-" + strconv.Itoa(len(entries)-i)
		if n := len(d.Rows); n == 0 || lastSentDay(d.Rows) != dayName(e.Time, now) {
			row.Day = dayName(e.Time, now)
		}
		if e.MessageID != "" {
			if m, err := h.store.MessageByWhatsAppID(r.Context(), account.ID, e.Chat, e.MessageID); err == nil && m.DeletedAt == nil {
				row.Text = bodyText(m.Text)
			}
		}
		d.Rows = append(d.Rows, row)
	}
	h.webRender(w, r, sentTemplate, d)
}

func lastSentDay(rows []sentRow) string {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Day != "" {
			return rows[i].Day
		}
	}
	return ""
}

// sentRowFor is one sent-log entry in words, without the message's text.
func (h *handler) sentRowFor(e sentlog.Entry, names map[string]string, faces map[string]agentFace) sentRow {
	row := sentRow{Time: e.Time.Local().Format("15:04"), Who: "You", To: names[e.Chat], Outcome: sentOutcome(e), Problem: e.Outcome != sentlog.OutcomeSent, Agent: e.Actor != sentlog.Owner}
	if row.To == "" {
		if row.To = phoneOfID(e.Chat); row.To == "" {
			row.To = "a chat without a name"
		}
	}
	if row.Agent {
		f := faceOf(faces, e.Actor)
		row.Who, row.Kind = f.Title, f.Kind
	}
	switch {
	case e.Approved:
		row.How = "You approved this message"
	case e.List && e.NewNumber:
		row.How = "Approved number, first message"
	case e.List:
		row.How = "Approved number"
	case e.Open && e.NewNumber:
		row.How = "Open sending, new number"
	case e.Open:
		row.How = "Open sending"
	}
	return row
}

// attView is what the attachment template needs: the attachment and the page
// it sits on, for the form token and the open chat.
type attView struct {
	D *chatsData
	A *chatAttachment
}

// uiAttachment draws one attachment inside a message. A photo or video keeps
// its shape from its pixel size before it loads; one not downloaded yet holds
// that shape with an empty drawing of the same proportions, so no style is
// needed on the page.
const uiAttachment = `{{define "getbtn"}}{{if eq .A.State "pending"}}<span class="ic" data-pending role="status" aria-label="Downloading"><span class="spin"></span></span>{{else if and .D.CanDownload .D.Cur.Syncing}}<form method="post" action="/ui/chats/media"><input type="hidden" name="csrf" value="{{.D.CSRF}}"><input type="hidden" name="chat" value="{{.D.Cur.ID}}"><input type="hidden" name="msg" value="{{.A.MsgID}}"><button class="ic" name="action" value="download" title="{{if eq .A.State "failed"}}Try again{{else}}Download{{end}}" aria-label="{{if eq .A.State "failed"}}Try downloading {{.A.Name}} again{{else}}Download {{.A.Name}}{{end}}">{{template "icon" "load"}}</button></form>{{end}}{{end}}
{{define "att"}}{{$a := .A}}{{if and (eq $a.State "ready") (eq $a.Show "img")}}<a href="{{$a.URL}}" target="_blank" rel="noopener"><img class="media" src="{{$a.URL}}" alt="{{$a.Label}}"{{if $a.W}} width="{{$a.W}}" height="{{$a.H}}"{{end}}></a>
{{else if and (eq $a.State "ready") (eq $a.Show "video")}}<video class="media" controls preload="metadata" src="{{$a.URL}}"{{if $a.W}} width="{{$a.W}}" height="{{$a.H}}"{{end}}></video>
{{else if and (eq $a.State "ready") (eq $a.Show "audio")}}<audio controls preload="metadata" src="{{$a.URL}}" aria-label="{{$a.Label}}"></audio>
{{else if eq $a.State "ready"}}<a class="file" href="{{$a.URL}}" target="_blank" rel="noopener"><span class="ico">{{template "icon" $a.Kind}}</span><span class="grow"><span class="fn">{{$a.Name}}</span><span class="cap">{{$a.Meta}}</span></span></a>
{{else if $a.W}}<div class="hold"><svg class="hold-size" viewBox="0 0 {{$a.W}} {{$a.H}}" aria-hidden="true" focusable="false"></svg><div class="hold-body">{{template "getbtn" .}}<span>{{$a.Name}}{{if $a.Meta}}, {{$a.Meta}}{{end}}</span>{{if eq $a.State "failed"}}<span class="bad-text">Could not download</span>{{end}}</div></div>
{{else}}<div class="file"><span class="ico">{{template "icon" $a.Kind}}</span><span class="grow"><span class="fn">{{$a.Name}}</span><span class="cap">{{if eq $a.State "failed"}}Could not download{{else}}{{$a.Meta}}{{end}}</span></span>{{template "getbtn" .}}</div>{{end}}{{end}}`

var chatsTemplate = template.Must(template.New("chats").Funcs(uiFuncs).Funcs(template.FuncMap{"attctx": func(d *chatsData, a *chatAttachment) attView { return attView{d, a} }}).Parse(uiHead + uiAgentIcons + uiAttachment + `{{template "head" .}}
{{if not .Paired}}<div class="empty">{{template "icon" "phone"}}<strong>No phone is linked</strong><span>Link WhatsApp to see your chats here.</span><a class="btn go" href="/ui/setup">Link your phone</a></div>
{{else}}
<section class="list" aria-label="Chats">
<header class="list-h"><form class="search" role="search" method="get" action="/ui/chats" data-search>{{template "icon" "search"}}<input type="search" name="q" value="{{.Query}}" placeholder="Search" aria-label="Search chats" autocomplete="off" spellcheck="false">{{with .Cur}}<input type="hidden" name="c" value="{{.ID}}"><input type="hidden" name="list" value="1">{{end}}{{if .All}}<input type="hidden" name="all" value="1">{{end}}</form>
{{if .CanSend}}<a class="ic" href="/ui/chats/new" title="New message" aria-label="New message"{{if .New}} aria-current="page"{{end}}>{{template "icon" "new"}}</a>{{end}}</header>
<nav class="chats" aria-label="Chats" data-slide data-list>
{{if .Waiting}}<a class="need" data-key="need" href="/ui/approvals">{{template "icon" "approvals"}}<span>{{if eq .Waiting 1}}1 message needs{{else}}{{.Waiting}} messages need{{end}} your OK</span>{{template "icon" "chev"}}</a>{{end}}
{{range .Rows}}<a class="chat{{if not .Syncing}} off{{end}}" data-key="{{.ID}}" data-last="{{.LastID}}"{{if .Mine}} data-mine{{end}} href="/ui/chats?c={{.ID}}{{if $.All}}&amp;all=1{{end}}{{with $.Query}}&amp;q={{.}}{{end}}"{{if .Selected}} aria-current="true"{{end}}><span class="av"><img src="/ui/avatar?c={{.ID}}" alt="" width="42" height="42" loading="lazy"></span>
<span><span class="top"><span class="nm">{{.Name}}</span><span class="at">{{.Last}}</span></span><span class="say">{{if .By}}<b{{if .ByAgent}} class="by-agent"{{end}}>{{.By}}:</b> {{end}}{{.Preview}}</span></span></a>
{{else}}<div class="empty">{{if .Query}}<span>No chat is called “{{.Query}}”.</span>{{else}}<strong>No chats yet</strong><span>Choose which chats Watsagent keeps up to date.</span><a class="btn go" href="/ui/chats/pick">Choose chats</a>{{end}}</div>{{end}}
{{if .More}}<p class="cap">{{.More}} more chats are not listed. Search to find them.</p>{{end}}
</nav>
<footer class="list-f"><a href="/ui/chats/pick">{{.Syncing}} {{if eq .Syncing 1}}chat{{else}}chats{{end}} syncing<span>Choose chats</span></a></footer>
</section>
{{if and .New (not .CanSend)}}<section class="thread" data-key="new" aria-label="New message"><div class="empty">{{template "icon" "phone"}}<strong>Nothing can be sent right now</strong><span>Watsagent is not connected to WhatsApp. You can read your chats, and write again once it is back.</span><a class="btn" href="/ui/chats">Back to chats</a></div></section>
{{else if .New}}<section class="thread" data-key="new" aria-label="New message">
<form class="fresh-msg" method="post" action="/ui/chats/send" data-new><input type="hidden" name="csrf" value="{{.CSRF}}">
<div class="to-row"><a class="ic to-list" href="/ui/chats" aria-label="Back to chats">{{template "icon" "back"}}</a><label>To <input type="text" name="to" placeholder="Name or phone number" aria-label="Name, or a phone number with its country code" autocomplete="off" spellcheck="false" required autofocus></label></div>
{{template "notice" .}}
<div class="hint" data-found><p class="cap">Type a name to open that chat, or a phone number with its country code, such as +15551230000.</p></div>
{{template "compose" "Message"}}</form></section>
{{else if .Cur}}{{with .Cur}}<section class="thread" data-key="{{.ID}}" aria-label="{{.Name}}">
<header class="thread-h"><a class="ic to-list" href="/ui/chats{{if $.All}}?all=1{{end}}" aria-label="Back to chats">{{template "icon" "back"}}</a><span class="av sm"><img src="/ui/avatar?c={{.ID}}" alt="" width="32" height="32"></span>
<div class="grow"><h1>{{.Name}}</h1>{{if not .Syncing}}<span class="cap">Not syncing</span>{{else if .Readers}}<span class="cap">{{.Readers}} can read this chat</span>{{end}}</div>
<details class="menu"><summary class="ic" title="Chat options" aria-label="Chat options">{{template "icon" "more"}}</summary><div class="sheet">
<form class="row" method="post" action="/ui/chats/pick"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="back" value="chat"><span class="grow"><strong id="sync-label">Sync this chat</strong><span class="cap">Keeps new messages here, for you and your agents</span></span><button class="switch" role="switch" name="{{if .Syncing}}stop{{else}}sync{{end}}" value="{{.ID}}" aria-checked="{{.Syncing}}" aria-labelledby="sync-label"></button></form>
{{if .Syncing}}<hr><form method="post" action="/ui/chats/media"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="chat" value="{{.ID}}"><input type="hidden" name="action" value="policy"><h2>Photos and files</h2>
<button class="pick" name="mode" value="inherit" aria-pressed="{{eq $.MediaMode "inherit"}}">As chosen in Settings{{if eq $.MediaMode "inherit"}}{{template "icon" "check"}}{{end}}</button><button class="pick" name="mode" value="auto" aria-pressed="{{eq $.MediaMode "auto"}}">Always download{{if eq $.MediaMode "auto"}}{{template "icon" "check"}}{{end}}</button><button class="pick" name="mode" value="manual" aria-pressed="{{eq $.MediaMode "manual"}}">Only when I ask{{if eq $.MediaMode "manual"}}{{template "icon" "check"}}{{end}}</button></form>{{end}}
</div></details></header>
{{template "notice" $}}
<div class="log" role="log" aria-label="Messages in {{.Name}}" tabindex="0"><div class="msgs">
{{with $.EarlierHref}}<a class="earlier btn quiet" data-key="earlier" data-auto href="{{.}}">Earlier messages</a>{{end}}
{{range $.Messages}}{{if .Day}}<div class="day" data-key="day {{.Day}}">{{.Day}}</div>{{end}}<div class="msg{{if .Me}} me{{end}}{{if .Agent}} agent{{end}}{{if .First}} first{{end}}{{if .End}} last{{end}}" id="m-{{.Key}}" data-key="{{.Key}}">{{if .Who}}<span class="who {{if .Agent}}agent{{else}}{{.Tint}}{{end}}">{{if .Agent}}{{template "agenticon" .Kind}}{{end}}{{.Who}}</span>{{end}}
<div class="bub{{if .Deleted}} gone{{end}}{{if .Emoji}} emoji{{end}}{{if .Att}} has-media{{end}}">{{with .Quote}}<a class="quote" href="#m-{{.Key}}"><b>{{.Who}}</b><span>{{.Text}}</span></a>{{end}}{{with .Att}}{{template "att" (attctx $ .)}}{{end}}{{if .Text}}<span class="text">{{.Text}}</span>{{end}}</div>
{{if .Reactions}}<div class="reacts">{{range .Reactions}}<span class="react{{if .Mine}} mine{{end}}" title="{{.Who}}" data-key="{{.Emoji}}">{{.Emoji}}{{if gt .N 1}}<i>{{.N}}</i>{{end}}<span class="sr-only"> from {{.Who}}</span></span>{{end}}</div>{{end}}
<span class="stamp{{if or .Edited .EditUnread}} keep{{end}}">{{.Time}}{{if .EditUnread}}, edited since; the new text is only on your phone{{else if .Edited}}, edited{{end}}</span></div>
{{else}}<div class="empty"><span>No messages kept for this chat yet.</span></div>{{end}}
</div></div>
{{if not .Syncing}}<div class="unsynced"><span class="grow">New messages in this chat are not saved here.</span><form method="post" action="/ui/chats/pick"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="back" value="chat"><button class="go" name="sync" value="{{.ID}}">Sync this chat</button></form></div>{{end}}
{{if $.CanSend}}<form method="post" action="/ui/chats/send" data-send><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="chat" value="{{.ID}}">{{template "compose" (print "Message " .Name)}}</form>{{end}}
</section>{{end}}
{{else}}<section class="thread" data-key="none"><div class="empty">{{template "icon" "chats"}}<span>Choose a chat to read it here.</span></div></section>{{end}}
{{end}}
{{template "foot" .}}
{{define "compose"}}<div class="compose"><div class="compose-box"><textarea name="text" rows="1" maxlength="16000" required placeholder="{{.}}" aria-label="{{.}}"></textarea><button class="send" title="Send" aria-label="Send">{{template "icon" "up"}}</button></div></div>{{end}}`))

var sentTemplate = template.Must(template.New("sent").Funcs(uiFuncs).Parse(uiHead + uiAgentIcons + uiOutTabs + `{{template "head" .}}
{{template "outtabs" (outtabs "sent" .AgentOnly .Waiting)}}
{{template "notice" .}}
{{if not .Paired}}<div class="empty">{{template "icon" "phone"}}<strong>No phone is linked</strong><a class="btn go" href="/ui/setup">Link your phone</a></div>
{{else if or .Rows .By}}
<nav class="btns group" aria-label="Sent by"><span class="seg" data-slide><a href="/ui/sent"{{if not .By}} aria-current="true"{{end}}>Everyone</a><a href="/ui/sent?by=agents"{{if eq .By "agents"}} aria-current="true"{{end}}>Agents</a><a href="/ui/sent?by=me"{{if eq .By "me"}} aria-current="true"{{end}}>Me</a></span></nav>
{{range $i, $r := .Rows}}{{if .Day}}{{if $i}}</div></section>{{end}}<section class="group"><h2>{{.Day}}</h2><div class="rows">{{end}}
<div class="row sent" data-key="{{.Key}}">{{if .Agent}}{{template "agenticon" .Kind}}{{else}}<span class="me-ic" aria-hidden="true">You</span>{{end}}<div class="grow"><strong>{{.Who}} to {{.To}}</strong>{{if .Text}}<p class="txt">{{.Text}}</p>{{else}}<p class="txt mut">Its text was not kept.</p>{{end}}{{if .Problem}}<span class="cap bad-text">{{.Outcome}}</span>{{else if .How}}<span class="cap">{{.How}}</span>{{end}}</div><span class="at">{{.Time}}</span></div>{{end}}
{{if .Rows}}</div></section><p class="cap">Sent means WhatsApp accepted the message, not that it was read.</p>
{{else}}<div class="empty"><span>{{if eq .By "agents"}}No agent has sent anything.{{else}}You have not sent anything from here.{{end}}</span></div>{{end}}
{{else}}<div class="empty">{{template "icon" "sent"}}<strong>Nothing sent yet</strong><span>Messages you or an agent send from here are listed on this page.</span></div>{{end}}
{{template "foot" .}}`))
