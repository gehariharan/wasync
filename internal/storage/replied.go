package storage

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"
)

// RepliedTo returns the messages of one chat with the given WhatsApp IDs, by
// ID: what other messages there answer. An ID that is not archived is left out.
func (s *Store) RepliedTo(ctx context.Context, account int64, chat string, ids []string) (map[string]Message, error) {
	out := make(map[string]Message, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+messageColumns+` FROM archived_messages WHERE account_id=? AND group_id=? AND message_id IN (SELECT value FROM json_each(?))`, account, chat, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out[m.MessageID] = m
	}
	return out, rows.Err()
}

// LastMessages returns the newest message of each chat, by chat: what a chat
// list shows under its name. Reactions are left out, since they belong to the
// message they answer, and a chat with nothing archived is absent.
func (s *Store) LastMessages(ctx context.Context, account int64, chats []string) (map[string]Message, error) {
	out := make(map[string]Message, len(chats))
	if len(chats) == 0 {
		return out, nil
	}
	list, err := json.Marshal(chats)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+messageColumns+`,(SELECT sent_by FROM messages x WHERE x.id=archived_messages.id) FROM archived_messages WHERE id IN (
 SELECT (SELECT id FROM archived_messages m WHERE m.account_id=? AND m.group_id=c.value AND m.message_type<>'reaction' ORDER BY m.timestamp DESC,m.id DESC LIMIT 1) FROM json_each(?) c)`, account, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var by string
		m, err := scanMessage(rows, &by)
		if err != nil {
			return nil, err
		}
		m.SentBy = by
		out[m.GroupID] = m
	}
	return out, rows.Err()
}

// Reaction is one person's current reaction to a message. Emoji is what they
// sent: normally an emoji, but it is other people's content like any text.
type Reaction struct {
	Emoji, SenderID string
	FromMe          bool
	At              time.Time
}

// Reactions returns the current reactions to messages of one chat, by message
// ID, in the order people reacted. Each reaction is archived as a message of
// its own; a later one by the same person replaces it, and an empty one takes
// it back. since is the time of the oldest of the messages.
func (s *Store) Reactions(ctx context.Context, account int64, chat string, ids []string, since time.Time) (map[string][]Reaction, error) {
	out := map[string][]Reaction{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	// A reaction is never older than its message, so the time bound keeps this
	// from reading the whole chat. The slack covers clocks that disagree.
	rows, err := s.db.QueryContext(ctx, `SELECT `+messageColumns+` FROM archived_messages WHERE account_id=? AND group_id=? AND timestamp>=? AND message_type='reaction' AND deleted_at IS NULL AND reply_to_message_id IN (SELECT value FROM json_each(?))`, account, chat, since.Add(-time.Minute).UnixMilli(), string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type sent struct {
		m  Message
		at int64
	}
	var all []sent
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, sent{m, reactedAt(m)})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(all, func(a, b sent) int {
		return cmp.Or(cmp.Compare(a.at, b.at), a.m.ReceivedAt.Compare(b.m.ReceivedAt), cmp.Compare(a.m.ID, b.m.ID))
	})
	latest := map[string][]sent{}
	for _, r := range all {
		target := r.m.ReplyTo
		latest[target] = append(slices.DeleteFunc(latest[target], func(old sent) bool { return samePerson(old.m, r.m) }), r)
	}
	for target, people := range latest {
		for _, r := range people {
			if r.m.Text != "" {
				out[target] = append(out[target], Reaction{Emoji: r.m.Text, SenderID: r.m.SenderID, FromMe: r.m.FromMe, At: r.m.Timestamp})
			}
		}
	}
	return out, nil
}

// reactedAt is when a person reacted, in Unix milliseconds. WhatsApp's own
// message times are whole seconds, too coarse to order quick changes of mind,
// so the sender's clock decides when it was sent along.
func reactedAt(m Message) int64 {
	var at int64
	_ = json.Unmarshal(mediaFields(m.Media)["sender_timestamp_ms"], &at)
	if server := m.Timestamp.UnixMilli(); at < server || at >= server+int64(time.Second/time.Millisecond) {
		return server
	}
	return at
}

// samePerson reports whether two messages were sent by one person: they share
// an address of the same kind.
func samePerson(a, b Message) bool {
	if a.FromMe || b.FromMe {
		return a.FromMe == b.FromMe
	}
	for _, x := range []string{a.SenderID, a.SenderAlt} {
		for _, y := range []string{b.SenderID, b.SenderAlt} {
			userX, serverX := splitAddress(x)
			userY, serverY := splitAddress(y)
			if userX != "" && userX == userY && serverX == serverY {
				return true
			}
		}
	}
	return false
}
