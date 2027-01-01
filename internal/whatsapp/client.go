// Package whatsapp isolates whatsmeow and its device store from the CLI.
package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gehariharan/wasync/internal/linkstate"
	"github.com/gehariharan/wasync/internal/storage"
	"github.com/mdp/qrterminal/v3"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

var ErrNotPaired = errors.New("no saved WhatsApp session; run watsagent login")

// ErrUnlinked means WhatsApp removed this device, usually because the phone
// unlinked it. The saved login can never work again, but wasync login clears
// it and starts a new pairing by itself, so this message may point there.
var ErrUnlinked = errors.New("WhatsApp unlinked this device from the phone; your saved messages are kept. Run watsagent login to scan a new QR code and link again")

type Observation struct {
	LiveEvents      int64
	HistoryBatches  int64
	HistoryMessages int64
}
type Client struct {
	mediaConnected  func() bool
	mediaTransfer   func(context.Context, whatsmeow.DownloadableMessage, whatsmeow.File) error
	mediaRequestMu  sync.Mutex
	mediaPending    map[string]bool
	mediaRoot       string
	listDir         string
	mediaEnabled    bool
	saveMedia       func() bool  // the owner's media setting; nil leaves only mediaEnabled
	mediaWrites     atomic.Int64 // files written to the media folders by this process
	mediaEmptyAt    atomic.Int64 // 1 + mediaWrites when a sweep last found the folders empty; 0 unknown
	mediaQueue      chan mediaJob
	mediaCancel     context.CancelFunc
	mediaDone       chan struct{}
	anchorMu        sync.Mutex
	anchors         map[string]types.MessageInfo
	historyCancel   context.CancelFunc
	historyDone     chan struct{}
	sendHistory     historySender
	client          atomic.Pointer[whatsmeow.Client]
	container       *sqlstore.Container
	connected       chan struct{}
	fatal           chan error
	log             *slog.Logger
	live            atomic.Int64
	historyBatches  atomic.Int64
	historyMessages atomic.Int64
	capture         *capture
	connection      atomic.Value
	lastError       atomic.Value
	health          healthFacts
	names           nameSource                  // test seam; nil uses the device's contact and LID stores
	pairing         pairer                      // test seam; nil uses the whatsmeow client
	dial            func(context.Context) error // test seam; nil connects the whatsmeow client
	signOut         func(context.Context) error // test seam; nil logs out through the whatsmeow client
	background      context.Context
	deviceID        atomic.Pointer[types.JID]                                  // the linked device row in session.db, for clearing it
	unlinked        atomic.Bool                                                // WhatsApp rejected the saved login; it must be replaced
	signingOut      atomic.Bool                                                // the owner asked to unlink; WhatsApp's logout reply is not an alert
	disconnect      atomic.Pointer[linkstate.Disconnect]                       // active permanent disconnect; nil when connected/normal
	stateDir        string                                                     // data directory for persisting connection-state.json
	onDisconnect    func(linkstate.Disconnect)                                 // notified once per permanent disconnect episode
	groupInfo       func(context.Context, types.JID) (*types.GroupInfo, error) // test seam; nil uses the whatsmeow client
	outbound        outbound                                                   // test seam; nil sends through the whatsmeow client
	pictureInfo     pictureInfo                                                // test seam; nil asks the whatsmeow client
	pictureGet      pictureGet                                                 // test seam; nil downloads from WhatsApp's picture server
	decryptReaction func(context.Context, *events.Message) (*waE2E.ReactionMessage, error)
	decryptEdit     func(context.Context, *events.Message) (*waE2E.Message, error) // test seam; nil uses the whatsmeow client
}

func Open(ctx context.Context, path string, log *slog.Logger) (*Client, error) {
	if err := storage.Prepare(path); err != nil {
		return nil, err
	}
	// Upstream logs can contain protocol payloads. Only our explicit lifecycle events are logged.
	container, err := sqlstore.New(ctx, "sqlite3", storage.DSN(path), waLog.Noop)
	if err != nil {
		return nil, fmt.Errorf("open device store: %w", err)
	}
	devices, err := container.GetAllDevices(ctx)
	if err != nil {
		container.Close()
		return nil, err
	}
	if len(devices) > 1 {
		container.Close()
		return nil, fmt.Errorf("device store has multiple sessions; only one account can be linked at a time")
	}
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		container.Close()
		return nil, err
	}
	c := &Client{container: container, connected: make(chan struct{}, 1), fatal: make(chan error, 1), log: log, background: ctx}
	c.sendHistory = func(ctx context.Context, to types.JID, m *waE2E.Message, extra whatsmeow.SendRequestExtra) error {
		_, err := c.wa().SendMessage(ctx, to, m, extra)
		return err
	}
	c.connection.Store("offline")
	c.lastError.Store("")
	c.useDevice(device)
	// Package-level loggers inside the libraries (libsignal) must follow our
	// log destination, never the terminal.
	routeLibraryLogs(c.log)
	return c, nil
}

// useDevice points the client at a device from the store. The same setup runs
// again when an unlinked device is replaced by a fresh one.
func (c *Client) useDevice(device *store.Device) {
	wa := whatsmeow.NewClient(device, waLog.Noop)
	wa.BackgroundEventCtx = c.background
	wa.InitialAutoReconnect = true
	wa.SynchronousAck = true
	// Ask the phone for a copy of a message this device could not decrypt or
	// that arrived as unavailable, so the archive can still capture it.
	// whatsmeow only sends these requests when this is enabled.
	wa.AutomaticMessageRerequestFromPhone = true
	wa.AddEventHandlerWithSuccessStatus(c.handleEvent)
	c.client.Store(wa)
	c.health.paired.Store(device.ID != nil)
	if device.ID != nil {
		id := *device.ID
		c.deviceID.Store(&id)
	} else {
		c.deviceID.Store(nil)
	}
}

func (c *Client) Close() error {
	defer stopRoutingLibraryLogs(c.log)
	if c.mediaCancel != nil {
		c.mediaCancel()
	}
	if c.historyCancel != nil {
		c.historyCancel()
	}
	c.wa().Disconnect()
	if c.historyDone != nil {
		<-c.historyDone
	}
	if c.mediaDone != nil {
		<-c.mediaDone
	}
	return errors.Join(c.finishCapture(), c.container.Close())
}
func (c *Client) Paired() bool { return c.wa().Store.ID != nil }
func (c *Client) AccountJID() string {
	id := c.wa().Store.ID
	if id == nil {
		return ""
	}
	return id.ToNonAD().String()
}

// ConfigureStateDir points the client at the data directory where it persists
// permanent disconnect state (for offline query status/doctor) and clears it on
// reconnection. Calling it also restores any previously recorded disconnect.
func (c *Client) ConfigureStateDir(dir string) {
	c.stateDir = dir
	if d, ok := linkstate.Read(dir); ok {
		dCopy := d
		c.disconnect.Store(&dCopy)
		c.connection.Store("attention required")
		if d.Kind == linkstate.LoggedOut {
			c.unlinked.Store(true)
			c.health.paired.Store(false)
			c.lastError.Store(ErrUnlinked.Error())
		} else {
			c.lastError.Store(linkstate.Describe(d).Headline)
		}
	}
}

// ConfigureOnDisconnect registers a callback invoked once per permanent
// disconnect episode (e.g., to send one desktop notification).
func (c *Client) ConfigureOnDisconnect(fn func(linkstate.Disconnect)) {
	c.onDisconnect = fn
}

func (c *Client) onEvent(evt any) {
	switch v := evt.(type) {
	case *events.Connected:
		c.signingOut.Store(false)
		c.connection.Store("online")
		c.lastError.Store("")
		c.unlinked.Store(false)
		c.disconnect.Store(nil)
		if c.stateDir != "" {
			_ = linkstate.Clear(c.stateDir)
		}
		c.log.Info("whatsapp authenticated")
		select {
		case c.connected <- struct{}{}:
		default:
		}
	case *events.PairSuccess:
		id := v.ID
		c.deviceID.Store(&id)
	case events.PermanentDisconnect:
		if _, ok := v.(*events.LoggedOut); ok && c.signingOut.Load() {
			c.log.Info("whatsapp confirmed the requested unlink")
			c.markSignedOut()
			return
		}
		c.connection.Store("attention required")
		c.log.Warn("whatsapp connection requires attention", "event", fmt.Sprintf("%T", v))
		var err error
		var kind string
		switch v.(type) {
		case *events.LoggedOut:
			c.unlinked.Store(true)
			kind = linkstate.LoggedOut
			err = ErrUnlinked
		case *events.StreamReplaced:
			kind = linkstate.StreamReplaced
			err = fmt.Errorf("WhatsApp session replaced; stop any other client using this device store")
		case *events.ClientOutdated:
			kind = linkstate.ClientOutdated
			err = fmt.Errorf("WhatsApp rejected this client version; update the pinned dependency")
		case *events.TemporaryBan:
			kind = linkstate.TemporaryBan
			err = fmt.Errorf("WhatsApp temporarily restricted this account; stop and check the phone")
		default:
			kind = linkstate.Other
			err = fmt.Errorf("WhatsApp rejected the connection (%T); check the phone before retrying", v)
		}
		d := linkstate.Disconnect{Kind: kind, At: time.Now().UTC()}
		prev := c.disconnect.Swap(&d)
		if c.stateDir != "" {
			_ = linkstate.Record(c.stateDir, d)
		}
		if c.onDisconnect != nil && (prev == nil || prev.Kind != d.Kind) {
			go c.onDisconnect(d)
		}
		c.lastError.Store(err.Error())
		select {
		case c.fatal <- err:
		default:
		}
	case *events.Disconnected:
		c.connection.Store("reconnecting")
		c.log.Warn("whatsapp disconnected; any history or downtime coverage remains uncertain")
	case *events.Message:
		c.live.Add(1)
	case *events.HistorySync:
		c.historyBatches.Add(1)
		if v.Data != nil {
			for _, conv := range v.Data.GetConversations() {
				c.historyMessages.Add(int64(len(conv.GetMessages())))
			}
		}
	}
}
func (c *Client) Connect(ctx context.Context) error {
	if c.capture != nil && c.capture.failed.Load() {
		return fmt.Errorf("capture stopped after an archive failure; restart Watsagent before reconnecting")
	}
	if !c.Paired() {
		return ErrNotPaired
	}
	c.signingOut.Store(false)
	c.drainSignals()
	c.connection.Store("connecting")
	connect := c.wa().ConnectContext
	if c.dial != nil {
		connect = c.dial
	}
	if err := connect(ctx); err != nil {
		return fmt.Errorf("connect WhatsApp: %w", err)
	}
	return c.waitAuthenticated(ctx)
}
func (c *Client) Login(ctx context.Context, out io.Writer) error {
	return c.login(ctx, func(code string) { qrterminal.GenerateHalfBlock(code, qrterminal.L, out) }, func(message string) { fmt.Fprintln(out, message) })
}

// LoginWithQR lets a TUI render QR codes without writing over the alternate screen.
func (c *Client) LoginWithQR(ctx context.Context, display func(string)) error {
	return c.login(ctx, display, func(string) {})
}

// pairer is the part of the whatsmeow client that QR linking uses.
type pairer interface {
	GetQRChannel(context.Context) (<-chan whatsmeow.QRChannelItem, error)
	ConnectContext(context.Context) error
	Disconnect()
}

// login links by QR code. When it fails it leaves the connection closed and
// keeps reading the abandoned code channel, so another attempt can start.
func (c *Client) login(ctx context.Context, display func(string), notice func(string)) (err error) {
	if c.Paired() && !c.unlinked.Load() {
		err := c.Connect(ctx)
		if !errors.Is(err, ErrUnlinked) {
			return err
		}
	}
	if c.unlinked.Load() {
		// The phone removed this device, so the saved login is dead. Replace it
		// here instead of asking the person to run the command that just failed.
		c.log.Warn("whatsapp unlinked this device; clearing the saved login and starting a new pairing")
		if err := c.startFreshDevice(ctx); err != nil {
			return err
		}
		notice("The phone unlinked this device from WhatsApp, so the saved login was cleared. Your messages are kept. Starting a new pairing…")
	}
	var p pairer = c.wa()
	if c.pairing != nil {
		p = c.pairing
	}
	qr, err := p.GetQRChannel(ctx)
	if err != nil {
		return fmt.Errorf("start QR pairing: %w", err)
	}
	defer func() {
		if err != nil {
			p.Disconnect()
			if c.disconnect.Load() != nil {
				c.connection.Store("attention required")
			} else {
				c.connection.Store("offline")
			}
			go func() {
				for range qr {
				}
			}()
		}
	}()
	if err = p.ConnectContext(ctx); err != nil {
		return fmt.Errorf("connect for pairing: %w", err)
	}
	c.connection.Store("pairing")
	notice("On your phone: WhatsApp → Linked Devices → Link a Device. Scan the QR below.")
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-c.fatal:
			return err
		case item, ok := <-qr:
			if !ok {
				return fmt.Errorf("QR pairing ended before authentication; run login again")
			}
			switch item.Event {
			case whatsmeow.QRChannelEventCode:
				// QR payload is shown only as a terminal image, never as text or structured logs.
				display(item.Code)
			case whatsmeow.QRChannelSuccess.Event:
				notice("Pairing saved. Waiting for the authenticated connection…")
				return c.waitAuthenticated(ctx)
			case whatsmeow.QRChannelScannedWithoutMultidevice.Event:
				notice("Enable linked devices on your phone and scan again.")
			case whatsmeow.QRChannelEventError:
				return fmt.Errorf("QR pairing failed; check the phone and try again")
			default:
				return fmt.Errorf("QR pairing stopped (%s); check the phone and run login again", item.Event)
			}
		}
	}
}

// startFreshDevice drops the saved device that WhatsApp rejected and switches to
// a new, unpaired one. Only the device row in session.db goes, through the
// library's own delete; the message archive is a separate database.
func (c *Client) startFreshDevice(ctx context.Context) error {
	c.wa().RemoveEventHandlers()
	c.wa().Disconnect()
	// The library also deletes the device after reporting the logout, but
	// that runs in the background and can be cut short when the command ends.
	// Deleting a row that is already gone is harmless.
	if id := c.deviceID.Load(); id != nil {
		if err := c.container.DeleteDevice(ctx, &store.Device{ID: id}); err != nil {
			return fmt.Errorf("clear the unlinked WhatsApp login: %w", err)
		}
	}
	if err := c.forgetCaptureAccount(ctx); err != nil {
		return err
	}
	c.anchorMu.Lock()
	c.anchors = nil
	c.anchorMu.Unlock()
	c.useDevice(c.container.NewDevice())
	c.unlinked.Store(false)
	c.drainSignals()
	c.lastError.Store("")
	c.connection.Store("offline")
	return nil
}

// drainSignals forgets fatal and connected signals left over from an earlier
// connection, so the next wait reports only the attempt that follows.
func (c *Client) drainSignals() {
	select {
	case <-c.fatal:
	default:
	}
	select {
	case <-c.connected:
	default:
	}
}
func (c *Client) waitAuthenticated(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-c.fatal:
		return err
	case <-c.connected:
		return nil
	}
}
func (c *Client) Groups(ctx context.Context) ([]storage.Group, error) {
	groups, err := c.wa().GetJoinedGroups(ctx)
	if err != nil {
		return nil, fmt.Errorf("discover WhatsApp groups: %w", err)
	}
	result := make([]storage.Group, 0, len(groups))
	lookups := 0
	for _, g := range groups {
		name := g.Name
		if strings.TrimSpace(name) == "" && lookups < maxSubjectLookups {
			// The joined-groups list sometimes arrives without a subject; ask
			// for this group's own details before falling back to a placeholder.
			lookups++
			name = c.groupSubject(ctx, g.JID)
		}
		result = append(result, storage.Group{ID: g.JID.String(), Name: name})
	}
	return result, nil
}

// maxSubjectLookups bounds the extra requests one discovery may make for
// groups that arrived without a subject.
const maxSubjectLookups = 25

// groupSubject fetches one group's subject. Failure is not an error: the group
// is simply shown under a placeholder until a later refresh succeeds.
func (c *Client) groupSubject(ctx context.Context, jid types.JID) string {
	fetch := c.groupInfo
	if fetch == nil {
		fetch = c.wa().GetGroupInfo
	}
	lookup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := fetch(lookup, jid)
	if err != nil || info == nil {
		if err != nil {
			c.log.Debug("group subject lookup failed", "error", err)
		}
		return ""
	}
	return strings.TrimSpace(info.Name)
}

// Observe keeps connectivity alive for a bounded, explicit diagnostic window.
// No message bodies or history payloads are persisted.
func (c *Client) Observe(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-c.fatal:
		return err
	case <-timer.C:
		return nil
	}
}
func (c *Client) Observation() Observation {
	return Observation{c.live.Load(), c.historyBatches.Load(), c.historyMessages.Load()}
}

func (c *Client) Logout(ctx context.Context) error {
	signOut := c.wa().Logout
	if c.signOut != nil {
		signOut = c.signOut
	}
	c.signingOut.Store(true)
	if err := signOut(ctx); err != nil && c.Paired() {
		var dropped *whatsmeow.DisconnectedError
		if !errors.As(err, &dropped) {
			c.signingOut.Store(false)
		}
		if !c.wa().IsConnected() {
			c.connection.Store("offline")
		}
		return fmt.Errorf("unlink failed; local session retained unless WhatsApp removed it: %w", err)
	}
	c.markSignedOut()
	return nil
}

// markSignedOut records that this computer was unlinked at the owner's request.
func (c *Client) markSignedOut() {
	c.connection.Store("unlinked")
	c.health.paired.Store(false)
	c.unlinked.Store(false)
	c.disconnect.Store(nil)
	c.lastError.Store("")
	if c.stateDir != "" {
		_ = linkstate.RecordSignedOut(c.stateDir, time.Now())
	}
}

func (c *Client) wa() *whatsmeow.Client { return c.client.Load() }
