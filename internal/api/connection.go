package api

import (
	"html/template"
	"net/http"

	"github.com/gehariharan/wasync/internal/linkstate"
	linking "github.com/gehariharan/wasync/internal/setup"
)

const (
	connectionPath          = "/ui/connection"
	connectionRelinkPath    = "/ui/connection/relink"
	connectionReconnectPath = "/ui/connection/reconnect"
)

// activeDisconnect returns the live client's permanent disconnect when one is
// active, or the zero value otherwise.
func (h *handler) activeDisconnect() linkstate.Disconnect {
	if h.status == nil {
		return linkstate.Disconnect{}
	}
	d := h.status().Disconnect
	if !d.Active() {
		return linkstate.Disconnect{}
	}
	return d
}

type connectionData struct {
	uiData
	Headline     string
	Body         string
	Action       string
	ActionLabel  string
	ArchiveHref  string
	CanRelink    bool
	CanReconnect bool
	Pairing      bool
	WaitingQR    bool
	Reconnecting bool
	QR           template.HTML
	Failure      string
}

func (h *handler) connectionPage(w http.ResponseWriter, r *http.Request, sess uiSession) {
	disc := h.activeDisconnect()
	if !disc.Active() {
		h.reconnecting.Lock()
		h.reconnectBusy, h.reconnectErr = false, ""
		h.reconnecting.Unlock()
		to := h.homePath()
		switch r.URL.Query().Get("from") {
		case "relink":
			to += "?n=relinked"
		case "reconnect":
			to += "?n=reconnected"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	info := linkstate.Describe(disc)
	d := &connectionData{
		uiData: uiData{
			CSRF:   sess.csrf,
			Title:  info.Headline + " · Watsagent",
			Remote: remoteLogin(r) != "",
		},
		Headline:     info.Headline,
		Body:         info.Body,
		Action:       info.Action,
		ActionLabel:  info.ActionLabel,
		ArchiveHref:  h.homePath() + "?stay=1",
		CanRelink:    h.relink != nil,
		CanReconnect: h.reconnect != nil,
	}
	h.noticeFrom(r, &d.uiData)
	switch info.Action {
	case linkstate.ActionRelink:
		snap := h.setup.Snapshot()
		switch {
		case snap.QR != "":
			if svg, err := linking.SVG(snap.QR); err == nil {
				d.QR, d.Pairing, d.Refresh = template.HTML(svg), true, 3
			}
		case snap.Linking:
			d.WaitingQR, d.Refresh = true, 3
		case snap.Failure != "":
			d.Failure = snap.Failure
		}
	case linkstate.ActionReconnect:
		h.reconnecting.Lock()
		busy, recErr := h.reconnectBusy, h.reconnectErr
		h.reconnecting.Unlock()
		if busy {
			d.Reconnecting, d.Refresh = true, 3
		} else if recErr != "" {
			d.Failure = recErr
		}
	}
	h.webRender(w, r, connectionTemplate, d)
}

func (h *handler) connectionRelink(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) {
		return
	}
	disc := h.activeDisconnect()
	if disc.Kind != linkstate.LoggedOut || h.relink == nil {
		http.Redirect(w, r, connectionPath, http.StatusSeeOther)
		return
	}
	h.relink()
	http.Redirect(w, r, connectionPath+"?from=relink", http.StatusSeeOther)
}

func (h *handler) connectionReconnect(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiForm(w, r, sess) {
		return
	}
	disc := h.activeDisconnect()
	if !disc.Active() || linkstate.Describe(disc).Action != linkstate.ActionReconnect || h.reconnect == nil {
		http.Redirect(w, r, connectionPath, http.StatusSeeOther)
		return
	}
	h.reconnecting.Lock()
	if !h.reconnectBusy {
		h.reconnectBusy, h.reconnectErr = true, ""
		reconnect := h.reconnect
		go func() {
			err := reconnect()
			h.reconnecting.Lock()
			h.reconnectBusy = false
			if err != nil {
				h.reconnectErr = "Could not reconnect: " + err.Error()
			}
			h.reconnecting.Unlock()
		}()
	}
	h.reconnecting.Unlock()
	http.Redirect(w, r, connectionPath+"?from=reconnect", http.StatusSeeOther)
}

var connectionTemplate = template.Must(template.New("connection").Funcs(uiFuncs).Parse(uiHead + `{{template "head" .}}
<div class="stage">
{{template "notice" .}}
<h1>{{.Headline}}</h1>
<p class="lead">{{.Body}}</p>
{{if .Pairing}}<div class="link-grid"><div class="qr">{{.QR}}</div>
<div><ol class="howto"><li>Open WhatsApp on your phone</li><li>Settings → Linked devices</li><li>Link a device, then scan this code</li></ol>
<p class="waiting">Waiting for your phone…</p><p class="sub">The code refreshes by itself.</p></div></div>
{{else if .WaitingQR}}<p class="waiting">Getting a code from WhatsApp…</p>
{{else if .Reconnecting}}<p class="waiting">Reconnecting to WhatsApp…</p>
{{else}}{{if .Failure}}<p class="notice bad">{{.Failure}}</p>{{end}}
<div class="btn-row">
{{if eq .Action "relink"}}{{if .CanRelink}}<form method="post" action="/ui/connection/relink"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="go">{{if .Failure}}Get a new code{{else}}{{.ActionLabel}}{{end}}</button></form>{{else}}<p class="mut">Run <code>watsagent login</code> in a terminal to link again.</p>{{end}}
{{else if eq .Action "reconnect"}}{{if .CanReconnect}}<form method="post" action="/ui/connection/reconnect"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="go">{{.ActionLabel}}</button></form>{{else}}<p class="mut">Restart Watsagent to reconnect.</p>{{end}}
{{else if eq .Action "update"}}<a class="btn go" href="/ui/settings#update">{{.ActionLabel}}</a>
{{else}}<a class="btn go" href="{{.ArchiveHref}}">{{.ActionLabel}}</a>{{end}}
</div>{{end}}
</div>
</main></body></html>
`))
