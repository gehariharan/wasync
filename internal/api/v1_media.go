package api

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/gehariharan/wasync/internal/agentauth"
	"github.com/gehariharan/wasync/internal/localfs"
	"github.com/gehariharan/wasync/internal/mediafiles"
	"github.com/gehariharan/wasync/internal/query"
	"github.com/gehariharan/wasync/internal/storage"
	"github.com/gehariharan/wasync/internal/whatsapp"
)

const (
	// mediaFetchWait is how long one request waits for a download. A longer
	// download goes on without it, and asking again picks up the file.
	mediaFetchWait = 25 * time.Second
	mediaFetchPoll = 150 * time.Millisecond
	// maxMediaFetches is how many attachments an agent may have downloaded in
	// an hour, so it opens the ones a question needs and cannot copy a chat's
	// files wholesale. Files already saved do not count.
	maxMediaFetches = 30
)

func init() {
	registerV1(v1Route{Pattern: "POST /api/v1/messages/{ref}/media", Scope: agentauth.ScopeReadMedia, Chat: refChat("ref"), Mutation: true, Handle: (*handler).v1FetchMedia})
	registerV1(v1Route{Pattern: "/api/v1/messages/{ref}/media", Scope: agentauth.ScopeReadMedia, Chat: refChat("ref"), Handle: v1MethodNotAllowed("POST", "use POST /api/v1/messages/{ref}/media, one message at a time")})
}

// fetchCap counts each agent's downloads in the last hour.
type fetchCap struct {
	mu   sync.Mutex
	when map[string][]time.Time
}

// take records one download, or returns how long until the agent may start
// another. A pending one was recorded when it started.
func (f *fetchCap) take(agent string, now time.Time, pending bool) time.Duration {
	if pending {
		return 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	recent := f.when[agent][:0]
	for _, at := range f.when[agent] {
		if now.Sub(at) < time.Hour {
			recent = append(recent, at)
		}
	}
	if f.when == nil {
		f.when = map[string][]time.Time{}
	}
	if len(recent) >= maxMediaFetches {
		f.when[agent] = recent
		return time.Hour - now.Sub(recent[0])
	}
	f.when[agent] = append(recent, now)
	return 0
}

// savedMedia returns the path of a message's downloaded attachment, or "" when
// there is no such file in wasync's own media folder.
func (h *handler) savedMedia(m storage.Message) string {
	var meta mediaMeta
	if json.Unmarshal([]byte(m.Media), &meta) != nil || meta.State != "downloaded" || meta.Relative == "" {
		return ""
	}
	root := filepath.Join(h.dataDir, "media")
	file := filepath.Join(root, filepath.FromSlash(meta.Relative))
	if !mediafiles.ManagedPath(root, file) || localfs.CheckPrivateFile(file) != nil {
		return ""
	}
	return file
}

// v1FetchMedia downloads the attachment of one message, if it is not saved
// yet, and answers with the file's path. Nothing is sent on WhatsApp.
func (h *handler) v1FetchMedia(w http.ResponseWriter, r *http.Request, id string) {
	a, m := h.v1Anchor(w, r, id)
	if m == nil {
		return
	}
	// The agent's own chat list was checked already. A chat can still be in it
	// without the person having synced it, and those files stay out of reach.
	chat := h.v1FindChat(w, r, id, a, m.GroupID)
	if chat == nil {
		return
	}
	if !chat.PersonSynced() {
		v1Fail(w, id, 403, query.CodeForbidden, "files are available only in chats synced in Watsagent", "ask the person to sync this chat in Watsagent")
		return
	}
	if m.DeletedAt != nil {
		v1Fail(w, id, 409, query.CodeTargetUnavailable, "this message was deleted", "choose a message that is still present in the conversation")
		return
	}
	if !attachmentKind(m.Type) {
		v1Fail(w, id, 400, query.CodeInvalidArgument, "this message has no photo, video, voice note or file", "pass the ref of a message whose type is image, video, audio, document or sticker")
		return
	}
	var meta mediaMeta
	_ = json.Unmarshal([]byte(m.Media), &meta)
	if meta.Lottie {
		h.v1MediaGone(w, id, "animated stickers of this kind cannot be downloaded")
		return
	}
	file := h.savedMedia(*m)
	if file == "" {
		if h.mediaDownload == nil {
			v1WriteOffline(w, id, "fetching a file")
			return
		}
		// Asking again about a download still under way is not another one.
		pending := meta.State == "queued" || meta.State == "downloading"
		if wait := h.fetches.take(v1Client(r).ID, time.Now(), pending); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			v1Fail(w, id, 429, query.CodeRateLimited, "this agent already downloaded "+strconv.Itoa(maxMediaFetches)+" files in the last hour", "fetch only the files the person's question needs; the limit frees up within the hour")
			return
		}
		if _, err := h.mediaDownload(r.Context(), m.GroupID, m.MessageID); err != nil {
			switch {
			case errors.Is(err, whatsapp.ErrMediaOffline):
				v1WriteOffline(w, id, "fetching a file")
			case errors.Is(err, whatsapp.ErrMediaQueueFull):
				v1Fail(w, id, 409, query.CodeMediaUnavailable, "Watsagent is busy downloading other files", "try this message again in a minute")
			default:
				h.v1MediaGone(w, id, "Watsagent cannot download this file")
			}
			return
		}
		var failed, ok bool
		if file, failed, ok = h.awaitMedia(r, a, m); !ok {
			v1Fail(w, id, 503, query.CodeArchiveUnavailable, "archive query failed", "check watsagent status")
			return
		}
		if failed {
			h.v1MediaGone(w, id, "WhatsApp did not deliver this file")
			return
		}
	}
	out := query.V1Media{Ref: query.RefFor(a.JID, *m), ChatID: m.GroupID, Status: query.MediaReady, Path: file, Type: m.Type, VoiceNote: meta.VoiceNote, MIME: meta.MIME, Size: meta.Size, Duration: meta.Duration, Filename: meta.Filename, Text: m.Text}
	if file == "" {
		out.Status = query.MediaDownloading
	}
	v1OK(w, id, out, nil)
}

// v1MediaGone answers when asking again will not produce the file.
func (h *handler) v1MediaGone(w http.ResponseWriter, id, why string) {
	v1Fail(w, id, 409, query.CodeMediaUnavailable, why, "it may have arrived before syncing was on, or WhatsApp may no longer keep it; ask the person to open it in WhatsApp and share it with you")
}

// awaitMedia waits for a requested download to finish. It returns the file, or
// failed when the download ended without one; neither means it is still going.
// ok is false when the archive could not be read.
func (h *handler) awaitMedia(r *http.Request, a *storage.Account, m *storage.Message) (file string, failed, ok bool) {
	wait := h.mediaWait
	if wait == 0 {
		wait = mediaFetchWait
	}
	deadline := time.Now().Add(wait)
	for {
		now, err := h.store.MessageByWhatsAppID(r.Context(), a.ID, m.GroupID, m.MessageID)
		if err != nil {
			return "", false, false
		}
		if file = h.savedMedia(now); file != "" {
			return file, false, true
		}
		var meta mediaMeta
		_ = json.Unmarshal([]byte(now.Media), &meta)
		if meta.State != "queued" && meta.State != "downloading" {
			return "", true, true
		}
		if !time.Now().Before(deadline) {
			return "", false, true
		}
		select {
		case <-r.Context().Done():
			return "", false, true
		case <-time.After(mediaFetchPoll):
		}
	}
}
