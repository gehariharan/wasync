package api

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/gehariharan/wasync/internal/sentlog"
	"github.com/gehariharan/wasync/internal/whatsapp"
)

// The owner's composer: a plain form to write to a chat that is open on the
// chats page, or to start a new message to a phone number. It is the person at
// the browser sending as themselves, the same as `wasync send`, so it needs the
// signed-in page session and its form token but no extra confirmation. The
// message is sent once and the page then redirects, so reloading cannot send it
// again. app.js asks for JSON instead (composeReply): the message shows in the
// chat at once, and stays there with a way to send it again when it did not go.

const composeFormLimit = 32 << 10

// composeReply answers a message sent by app.js.
type composeReply struct {
	OK     bool   `json:"ok"`
	Notice string `json:"notice"`
	// ID is the WhatsApp message ID, which the chat's own copy will carry.
	ID string `json:"id,omitempty"`
	// Unsure says WhatsApp did not answer in time: the message may have gone.
	Unsure bool `json:"unsure,omitempty"`
}

// composeNewPage is the chats page with a new message to a phone number open
// in the right pane.
func (h *handler) composeNewPage(w http.ResponseWriter, r *http.Request, sess uiSession) {
	h.chatsView(w, r, sess, true)
}

func (h *handler) composeSend(w http.ResponseWriter, r *http.Request, sess uiSession) {
	if !h.uiFormLimit(w, r, sess, composeFormLimit) {
		return
	}
	chat, to, text := strings.TrimSpace(r.PostForm.Get("chat")), strings.TrimSpace(r.PostForm.Get("to")), r.PostForm.Get("text")
	result := whatsapp.SendResult{}
	back := func(path string, q url.Values, notice string) {
		if r.Header.Get("Accept") == "application/json" {
			writeJSON(w, http.StatusOK, composeReply{OK: notices[notice].ok, Notice: notices[notice].text, ID: result.MessageID, Unsure: !notices[notice].ok && result.MessageID != ""})
			return
		}
		q.Set("n", notice)
		http.Redirect(w, r, path+"?"+q.Encode(), http.StatusSeeOther)
	}
	newPage := func(notice string) { back("/ui/chats/new", url.Values{}, notice) }
	target, viaNumber := chat, false
	if target == "" {
		var ok bool
		if target, ok = numberJID(to); !ok {
			newPage("badto")
			return
		}
		viaNumber = true
	}
	if strings.TrimSpace(text) == "" {
		if viaNumber {
			newPage("notext")
		} else {
			back("/ui/chats", url.Values{"c": {chat}}, "notext")
		}
		return
	}
	in := whatsapp.SendInput{To: target, Text: text}
	if err := in.Validate(); err != nil {
		if viaNumber {
			newPage("sendfail")
		} else {
			back("/ui/chats", url.Values{"c": {chat}}, "sendfail")
		}
		return
	}
	if h.sender == nil {
		if viaNumber {
			newPage("offline")
		} else {
			back("/ui/chats", url.Values{"c": {chat}}, "offline")
		}
		return
	}
	var err error
	result, err = h.sender(r.Context(), in)
	h.recordSent(sentlog.Owner, "send", in.To, result, err)
	notice := "sentok"
	if err != nil {
		notice = "sendfail"
	}
	if viaNumber {
		back("/ui/sent", url.Values{}, notice)
		return
	}
	back("/ui/chats", url.Values{"c": {chat}}, notice)
}
