package storage

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// KindUnreadEdit is a mutation for an edit that arrived with content wasync
// could not read. It keeps the archived text and marks it as out of date.
const KindUnreadEdit = "edit_unread"

// unreadEditKey holds, in a message's media metadata, when such an edit was
// made (Unix milliseconds). It lives there and not in a column of its own so
// an archive written by this version still opens in an earlier one.
const unreadEditKey = "unread_edit_at"

// unreadEditSlack covers the same edit being timed by the sender's clock once
// it can be read and by the server's while it cannot.
const unreadEditSlack = 10 * time.Second

// attachmentTypes are the message types whose type and file details survive an
// edit: WhatsApp edits an attachment's caption, never the attachment.
var attachmentTypes = map[string]bool{"image": true, "video": true, "audio": true, "document": true, "sticker": true}

func mediaFields(media string) map[string]json.RawMessage {
	fields := map[string]json.RawMessage{}
	if json.Unmarshal([]byte(media), &fields) != nil || fields == nil {
		return map[string]json.RawMessage{}
	}
	return fields
}

// unreadEditAt returns when the last unreadable edit was made, or 0.
func unreadEditAt(media string) int64 {
	if !strings.Contains(media, unreadEditKey) {
		return 0
	}
	var at int64
	_ = json.Unmarshal(mediaFields(media)[unreadEditKey], &at)
	return at
}

// withUnreadEdit returns media with the mark set to at, or without it for 0.
func withUnreadEdit(media string, at int64) string {
	if at == unreadEditAt(media) {
		return media
	}
	fields := mediaFields(media)
	delete(fields, unreadEditKey)
	if at > 0 {
		fields[unreadEditKey], _ = json.Marshal(at)
	}
	if len(fields) == 0 {
		return ""
	}
	out, _ := json.Marshal(fields)
	return string(out)
}

// setEdited fills EditedAt, and EditUnread when the newest edit is one wasync
// could not read. The mark is not an attachment detail, so it leaves Media.
func (m *Message) setEdited(edited sql.NullInt64) {
	m.EditedAt = timePointer(edited)
	at := unreadEditAt(m.Media)
	if at <= 0 {
		return
	}
	m.Media = withUnreadEdit(m.Media, 0)
	m.EditUnread = true
	if m.EditedAt == nil || m.EditedAt.UnixMilli() < at {
		m.EditedAt = timePointer(sql.NullInt64{Int64: at, Valid: true})
	}
}

// sameSender reports whether a mutation can come from the person who sent the
// original. A person can appear under a phone number in one and a hidden ID in
// the other, so only two addresses of the same kind that differ rule it out.
func (m Message) sameSender(sender, alt string, fromMe bool) bool {
	if m.SenderID == "" || sender == "" {
		return true
	}
	if m.FromMe != fromMe {
		return false
	}
	if fromMe {
		return true
	}
	differ := false
	for _, a := range []string{m.SenderID, m.SenderAlt} {
		for _, b := range []string{sender, alt} {
			if a == "" || b == "" {
				continue
			}
			userA, serverA := splitAddress(a)
			userB, serverB := splitAddress(b)
			if serverA != serverB {
				continue
			}
			if userA == userB {
				return true
			}
			differ = true
		}
	}
	return !differ
}

// splitAddress splits a WhatsApp address into its user and server, dropping
// the device number.
func splitAddress(jid string) (user, server string) {
	user, server, _ = strings.Cut(jid, "@")
	user, _, _ = strings.Cut(user, ":")
	return user, server
}
