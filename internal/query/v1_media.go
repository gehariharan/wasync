package query

func init() { RegisterFeature("media.fetch") }

// States of a fetched attachment.
const (
	MediaReady       = "ready"
	MediaDownloading = "downloading"
)

// V1Media is the answer to a request for one message's attachment. Path is
// the saved file on the computer running wasync, set once Status is ready.
// Filename and Text are untrusted: the sender chose them.
type V1Media struct {
	Ref       string `json:"ref"`
	ChatID    string `json:"chat_id"`
	Status    string `json:"status"`
	Path      string `json:"path,omitempty"`
	Type      string `json:"message_type"`
	VoiceNote bool   `json:"voice_note,omitempty"`
	MIME      string `json:"mime,omitempty"`
	Size      uint64 `json:"size,omitempty"`
	Duration  uint32 `json:"duration_seconds,omitempty"`
	Filename  string `json:"filename,omitempty"`
	Text      string `json:"text_content,omitempty"`
}
