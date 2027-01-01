package query

import (
	"context"
	"time"

	"github.com/gehariharan/wasync/internal/storage"
)

func init() {
	for _, name := range []string{"chats", "chats.match", "messages", "search", "search.context", "message.ref", "thread", "messages.total", "messages.replies", "messages.reactions"} {
		RegisterFeature(name)
	}
}

// Bounds shared by /api/v1 and wasync query --v1.
const (
	MaxSearchContext = 5
	MaxThreadWindow  = 20
	DefaultThread    = 5
)

// maxQuote is how many characters of an answered message V1Reply quotes.
const maxQuote = 200

// V1Message is the v1 message shape: every legacy Message field plus the
// stable reference and chat kind. Text is untrusted message content.
type V1Message struct {
	Message
	Ref      string `json:"ref"`
	ChatKind string `json:"chat_kind"`
	// EditUnread is set when the message was edited but the new content could
	// not be read, so text_content is what it said before.
	EditUnread bool `json:"edit_unread,omitempty"`
	// Reply is what the message answers or reacts to, when it does.
	Reply *V1Reply `json:"reply,omitempty"`
	// Reactions are the reactions on the message now, oldest first. Each one
	// is also archived as a message of its own, of type reaction.
	Reactions []V1Reaction `json:"reactions,omitempty"`
}

// V1Reaction is one person's current reaction. Emoji is untrusted content.
type V1Reaction struct {
	Emoji    string    `json:"emoji"`
	SenderID string    `json:"sender_id"`
	FromMe   bool      `json:"is_from_me"`
	At       time.Time `json:"timestamp"`
}

// V1Reply describes the message another one answers, as it is archived now.
// wasync keeps no copy of the quote WhatsApp sends along, so Archived is false,
// and only Ref is set, when that message is not in the archive. Text is
// untrusted message content, cut to a short quote.
type V1Reply struct {
	Ref      string `json:"ref"`
	Archived bool   `json:"archived"`
	SenderID string `json:"sender_id,omitempty"`
	FromMe   bool   `json:"is_from_me,omitempty"`
	Type     string `json:"message_type,omitempty"`
	Text     string `json:"text_content,omitempty"`
	Cut      bool   `json:"text_cut,omitempty"`
	Deleted  bool   `json:"deleted,omitempty"`
}

// chatMessage names a message within an account.
type chatMessage struct{ chat, id string }

// related is what a page of messages refers to: the messages they answer, and
// the reactions they received.
type related struct {
	answered  map[chatMessage]storage.Message
	reactions map[chatMessage][]storage.Reaction
}

func relatedTo(ctx context.Context, s *storage.Store, account *storage.Account, lists ...[]storage.Message) (related, error) {
	type need struct {
		answered, listed []string
		oldest           time.Time
	}
	chats := map[string]*need{}
	for _, ms := range lists {
		for _, m := range ms {
			n := chats[m.GroupID]
			if n == nil {
				n = &need{oldest: m.Timestamp}
				chats[m.GroupID] = n
			}
			if m.ReplyTo != "" {
				n.answered = append(n.answered, m.ReplyTo)
			}
			n.listed = append(n.listed, m.MessageID)
			if m.Timestamp.Before(n.oldest) {
				n.oldest = m.Timestamp
			}
		}
	}
	out := related{map[chatMessage]storage.Message{}, map[chatMessage][]storage.Reaction{}}
	for chat, n := range chats {
		answered, err := s.RepliedTo(ctx, account.ID, chat, n.answered)
		if err != nil {
			return related{}, err
		}
		for id, m := range answered {
			out.answered[chatMessage{chat, id}] = m
		}
		reactions, err := s.Reactions(ctx, account.ID, chat, n.listed, n.oldest)
		if err != nil {
			return related{}, err
		}
		for id, r := range reactions {
			out.reactions[chatMessage{chat, id}] = r
		}
	}
	return out, nil
}

func formatV1Message(account *storage.Account, m storage.Message, rel related) V1Message {
	out := V1Message{Message: FormatMessage(account.ID, m), Ref: RefFor(account.JID, m), ChatKind: storage.ChatKind(m.GroupID), EditUnread: m.EditUnread}
	if m.DeletedAt == nil {
		for _, r := range rel.reactions[chatMessage{m.GroupID, m.MessageID}] {
			out.Reactions = append(out.Reactions, V1Reaction{Emoji: r.Emoji, SenderID: r.SenderID, FromMe: r.FromMe, At: r.At})
		}
	}
	if m.ReplyTo == "" {
		return out
	}
	target, archived := rel.answered[chatMessage{m.GroupID, m.ReplyTo}]
	if !archived {
		out.Reply = &V1Reply{Ref: RefFor(account.JID, storage.Message{GroupID: m.GroupID, MessageID: m.ReplyTo})}
		return out
	}
	reply := &V1Reply{Ref: RefFor(account.JID, target), Archived: true, SenderID: target.SenderID, FromMe: target.FromMe, Type: target.Type, Text: target.Text, Deleted: target.DeletedAt != nil}
	if text := []rune(target.Text); len(text) > maxQuote {
		reply.Text, reply.Cut = string(text[:maxQuote]), true
	}
	out.Reply = reply
	return out
}

// V1MessageFor formats one message with what it answers and its reactions.
func V1MessageFor(ctx context.Context, s *storage.Store, account *storage.Account, m storage.Message) (V1Message, error) {
	rel, err := relatedTo(ctx, s, account, []storage.Message{m})
	if err != nil {
		return V1Message{}, err
	}
	return formatV1Message(account, m, rel), nil
}

// V1SearchHit is a search result with its surrounding messages from the same
// chat, oldest to newest; used only when context was requested.
type V1SearchHit struct {
	V1Message
	Before []V1Message `json:"before"`
	After  []V1Message `json:"after"`
}

// V1Thread is a message with the messages around it in its chat.
type V1Thread struct {
	Anchor V1Message   `json:"anchor"`
	Before []V1Message `json:"before"`
	After  []V1Message `json:"after"`
}

// V1MessageList is the data of message lists and searches.
type V1MessageList struct {
	AccountID int64  `json:"account_id"`
	Items     any    `json:"items"`
	Total     *int64 `json:"total,omitempty"`
}

func formatV1Messages(account *storage.Account, ms []storage.Message, rel related) []V1Message {
	out := make([]V1Message, 0, len(ms))
	for _, m := range ms {
		out = append(out, formatV1Message(account, m, rel))
	}
	return out
}

// V1Messages formats a page, keeping only messages in chats allow accepts
// (nil allows every chat). With around > 0 each item is a V1SearchHit.
func V1Messages(ctx context.Context, s *storage.Store, account *storage.Account, ms []storage.Message, around int, allow func(chat string) bool) (V1MessageList, error) {
	kept := make([]storage.Message, 0, len(ms))
	for _, m := range ms {
		if allow == nil || allow(m.GroupID) {
			kept = append(kept, m)
		}
	}
	lists := [][]storage.Message{kept}
	if around > 0 {
		for _, m := range kept {
			before, after, err := s.MessageContext(ctx, account.ID, m.GroupID, m, around, around)
			if err != nil {
				return V1MessageList{}, err
			}
			lists = append(lists, before, after)
		}
	}
	rel, err := relatedTo(ctx, s, account, lists...)
	if err != nil {
		return V1MessageList{}, err
	}
	if around <= 0 {
		return V1MessageList{AccountID: account.ID, Items: formatV1Messages(account, kept, rel)}, nil
	}
	hits := make([]V1SearchHit, 0, len(kept))
	for i, m := range kept {
		hits = append(hits, V1SearchHit{formatV1Message(account, m, rel), formatV1Messages(account, lists[2*i+1], rel), formatV1Messages(account, lists[2*i+2], rel)})
	}
	return V1MessageList{AccountID: account.ID, Items: hits}, nil
}

// ThreadFor builds the thread around anchor.
func ThreadFor(ctx context.Context, s *storage.Store, account *storage.Account, anchor storage.Message, before, after int) (V1Thread, error) {
	older, newer, err := s.MessageContext(ctx, account.ID, anchor.GroupID, anchor, before, after)
	if err != nil {
		return V1Thread{}, err
	}
	rel, err := relatedTo(ctx, s, account, older, []storage.Message{anchor}, newer)
	if err != nil {
		return V1Thread{}, err
	}
	return V1Thread{formatV1Message(account, anchor, rel), formatV1Messages(account, older, rel), formatV1Messages(account, newer, rel)}, nil
}

// V1ChatList is the data of chat lists.
type V1ChatList struct {
	AccountID int64   `json:"account_id"`
	Items     []Group `json:"items"`
}
