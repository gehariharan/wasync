// Package linkstate holds the structured state of a permanent WhatsApp
// disconnect (such as the phone unlinking this computer), its private on-disk
// record in the data directory, and the plain-English messages shown across
// the app, tray, terminal UI, offline queries and agent tools.
package linkstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/gehariharan/wasync/internal/localfs"
)

// FileName is the private JSON record written in the data directory when a
// permanent disconnect occurs, or as the SignedOut note after a deliberate
// logout, and removed as soon as WhatsApp connects again.
const FileName = "connection-state.json"

// Known permanent disconnect kinds distinguished by the WhatsApp client.
const (
	LoggedOut      = "logged_out"
	StreamReplaced = "stream_replaced"
	TemporaryBan   = "temporary_ban"
	ClientOutdated = "client_outdated"
	Other          = "other"
)

// Actions offered on the connection screen.
const (
	ActionRelink    = "relink"
	ActionReconnect = "reconnect"
	ActionUpdate    = "update"
	ActionArchive   = "archive"
)

// Disconnect is one permanent disconnect recorded by the WhatsApp client.
// It carries only the kind and timestamp, never account identifiers or content.
type Disconnect struct {
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
}

// Active reports whether d represents a recorded permanent disconnect.
func (d Disconnect) Active() bool { return ValidKind(d.Kind) }

// ValidKind reports whether kind is one of the known permanent disconnect kinds.
func ValidKind(kind string) bool {
	switch kind {
	case LoggedOut, StreamReplaced, TemporaryBan, ClientOutdated, Other:
		return true
	}
	return false
}

// Info holds the short, consistent wording and behavior for one disconnect kind.
type Info struct {
	Kind         string
	Headline     string
	Body         string
	ActionLabel  string
	Action       string
	TrayMenu     string
	TrayTooltip  string
	Notification string
	TUIBanner    string
	QueryState   string
	HealthState  string
}

// Describe returns the screen, tray, notification, TUI and status wording for d.
func Describe(d Disconnect) Info {
	switch d.Kind {
	case LoggedOut:
		return Info{
			Kind:         LoggedOut,
			Headline:     "WhatsApp unlinked this computer",
			Body:         "Your saved messages are kept. Link again with a new QR code to resume syncing.",
			ActionLabel:  "Link WhatsApp again",
			Action:       ActionRelink,
			TrayMenu:     "WhatsApp unlinked - Link again…",
			TrayTooltip:  "Watsagent - WhatsApp unlinked",
			Notification: "WhatsApp unlinked this computer. Open Watsagent to link again; saved messages are kept.",
			TUIBanner:    "WhatsApp unlinked this computer · saved messages are kept · press c to link again",
			QueryState:   "unlinked",
			HealthState:  "unlinked",
		}
	case StreamReplaced:
		return Info{
			Kind:         StreamReplaced,
			Headline:     "WhatsApp session replaced elsewhere",
			Body:         "Another Watsagent or WhatsApp client used this login. Stop the other copy, then reconnect.",
			ActionLabel:  "Reconnect",
			Action:       ActionReconnect,
			TrayMenu:     "Session replaced - Reconnect…",
			TrayTooltip:  "Watsagent - Session replaced",
			Notification: "WhatsApp session was replaced by another client. Stop the other copy, then reconnect in Watsagent.",
			TUIBanner:    "WhatsApp session replaced elsewhere · stop any other copy, then press c to reconnect",
			QueryState:   "session_replaced",
			HealthState:  "attention_required",
		}
	case TemporaryBan:
		return Info{
			Kind:         TemporaryBan,
			Headline:     "WhatsApp temporarily restricted this account",
			Body:         "Check WhatsApp on your phone and wait before reconnecting. Your saved messages are kept.",
			ActionLabel:  "View saved archive",
			Action:       ActionArchive,
			TrayMenu:     "Account restricted - Open Watsagent…",
			TrayTooltip:  "Watsagent - Account temporarily restricted",
			Notification: "WhatsApp temporarily restricted this account. Check WhatsApp on your phone and wait.",
			TUIBanner:    "WhatsApp temporarily restricted this account · check WhatsApp on your phone and wait",
			QueryState:   "temporarily_restricted",
			HealthState:  "attention_required",
		}
	case ClientOutdated:
		return Info{
			Kind:         ClientOutdated,
			Headline:     "Update Watsagent to reconnect",
			Body:         "WhatsApp rejected this older version of Watsagent. Update Watsagent to resume syncing; your saved messages are kept.",
			ActionLabel:  "Check for updates",
			Action:       ActionUpdate,
			TrayMenu:     "Update required - Open Watsagent…",
			TrayTooltip:  "Watsagent - Update required",
			Notification: "WhatsApp rejected this version of Watsagent. Update Watsagent to resume syncing.",
			TUIBanner:    "WhatsApp rejected this Watsagent version · update Watsagent to resume syncing",
			QueryState:   "client_outdated",
			HealthState:  "attention_required",
		}
	default:
		return Info{
			Kind:         Other,
			Headline:     "WhatsApp stopped syncing",
			Body:         "WhatsApp rejected this connection. Check WhatsApp on your phone, then reconnect; your saved messages are kept.",
			ActionLabel:  "Reconnect",
			Action:       ActionReconnect,
			TrayMenu:     "WhatsApp needs attention - Open Watsagent…",
			TrayTooltip:  "Watsagent - Needs attention",
			Notification: "WhatsApp stopped syncing. Open Watsagent to check the connection.",
			TUIBanner:    "WhatsApp stopped syncing · check WhatsApp on your phone, then press c to reconnect",
			QueryState:   "attention_required",
			HealthState:  "attention_required",
		}
	}
}

// AgentSummary returns one plain, secret-free sentence for agents and
// diagnostics, including when syncing stopped when known.
func AgentSummary(d Disconnect) string {
	var base string
	switch d.Kind {
	case LoggedOut:
		base = "WhatsApp unlinked this computer; the owner must relink in Watsagent; nothing new is being archived"
	case StreamReplaced:
		base = "WhatsApp session was replaced by another client; the owner must stop the other copy and reconnect in Watsagent; nothing new is being archived"
	case TemporaryBan:
		base = "WhatsApp temporarily restricted this account; the owner must check WhatsApp on their phone and wait; nothing new is being archived"
	case ClientOutdated:
		base = "WhatsApp rejected this Watsagent version; the owner must update Watsagent; nothing new is being archived"
	default:
		base = "WhatsApp rejected the connection; the owner must check WhatsApp on their phone; nothing new is being archived"
	}
	if !d.At.IsZero() {
		return base + " since " + d.At.UTC().Format(time.RFC3339)
	}
	return base
}

// AgentFix returns the concrete repair guidance for diagnostics.
func AgentFix(d Disconnect, upgradeFix string) string {
	switch d.Kind {
	case LoggedOut:
		return "open Watsagent and link WhatsApp again (or run watsagent login)"
	case StreamReplaced:
		return "stop any other client using this data directory, then reconnect in Watsagent"
	case TemporaryBan:
		return "check WhatsApp on your phone and wait for the restriction to lift"
	case ClientOutdated:
		if upgradeFix != "" {
			return upgradeFix
		}
		return "update Watsagent to the latest release"
	default:
		return "check WhatsApp on your phone, then open Watsagent"
	}
}

// SignedOut is the kind kept when the owner unlinked this computer on purpose.
// It is not a permanent disconnect: Active is false and Read ignores it.
const SignedOut = "signed_out"

// Record persists d atomically in dir as a private file.
func Record(dir string, d Disconnect) error {
	if !d.Active() {
		return nil
	}
	return write(dir, d)
}

// RecordSignedOut notes in dir that the owner unlinked this computer on
// purpose at at, so a later start does not report it as WhatsApp unlinking it.
func RecordSignedOut(dir string, at time.Time) error {
	return write(dir, Disconnect{Kind: SignedOut, At: at})
}

// WasSignedOut reports whether dir holds the note left by RecordSignedOut.
func WasSignedOut(dir string) bool {
	d, ok := readFile(dir)
	return ok && d.Kind == SignedOut
}

func write(dir string, d Disconnect) (result error) {
	if dir == "" {
		return nil
	}
	if !d.At.IsZero() {
		d.At = d.At.UTC()
	}
	if err := localfs.EnsureDir(dir); err != nil {
		return err
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, FileName)
	tmp := filepath.Join(dir, "."+FileName+".tmp")
	f, err := localfs.OpenFile(tmp)
	if err != nil {
		return err
	}
	defer func() {
		if result != nil {
			_ = os.Remove(tmp)
		}
	}()
	if err = f.Truncate(0); err == nil {
		_, err = f.Write(append(data, '\n'))
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	return localfs.SyncDir(dir)
}

// Clear removes the persisted disconnect record from dir, if present.
func Clear(dir string) error {
	if dir == "" {
		return nil
	}
	err := os.Remove(filepath.Join(dir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("clear connection state: %w", err)
	}
	return nil
}

// Read returns the last recorded permanent disconnect from dir without creating
// or modifying any files. It returns (Disconnect{}, false) if absent or invalid.
func Read(dir string) (Disconnect, bool) {
	d, ok := readFile(dir)
	if !ok || !d.Active() {
		return Disconnect{}, false
	}
	return d, true
}

func readFile(dir string) (Disconnect, bool) {
	if dir == "" {
		return Disconnect{}, false
	}
	path := filepath.Join(dir, FileName)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return Disconnect{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return Disconnect{}, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return Disconnect{}, false
	}
	var d Disconnect
	if json.Unmarshal(data, &d) != nil {
		return Disconnect{}, false
	}
	if !d.At.IsZero() {
		d.At = d.At.UTC()
	}
	return d, true
}
