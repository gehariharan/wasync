package whatsapp

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gehariharan/wasync/internal/linkstate"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func TestPermanentDisconnectPersistenceNotificationAndRecovery(t *testing.T) {
	cases := []struct {
		name  string
		event events.PermanentDisconnect
		kind  string
	}{
		{"logged_out", &events.LoggedOut{Reason: events.ConnectFailureLoggedOut}, linkstate.LoggedOut},
		{"stream_replaced", &events.StreamReplaced{}, linkstate.StreamReplaced},
		{"temporary_ban", &events.TemporaryBan{}, linkstate.TemporaryBan},
		{"client_outdated", &events.ClientOutdated{}, linkstate.ClientOutdated},
		{"other", &events.ConnectFailure{Reason: events.ConnectFailureGeneric}, linkstate.Other},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			dir := privateTestDir(t)
			session := filepath.Join(dir, "session.db")
			savePairedFixture(t, session)

			c, err := Open(ctx, session, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.ConfigureStateDir(dir)

			var mu sync.Mutex
			var notified []linkstate.Disconnect
			done := make(chan struct{}, 4)
			c.ConfigureOnDisconnect(func(d linkstate.Disconnect) {
				mu.Lock()
				notified = append(notified, d)
				mu.Unlock()
				done <- struct{}{}
			})

			c.handleEvent(tc.event)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("onDisconnect callback did not fire")
			}
			// A duplicate event in the same episode must not send a second notification.
			c.handleEvent(tc.event)
			time.Sleep(30 * time.Millisecond)
			mu.Lock()
			gotCount := len(notified)
			mu.Unlock()
			if gotCount != 1 {
				t.Fatalf("notifications = %d, want 1", gotCount)
			}

			st := c.Status()
			if st.Disconnect.Kind != tc.kind || st.Disconnect.At.IsZero() || st.Connection != "attention required" {
				t.Fatalf("status = %+v, want kind %q", st, tc.kind)
			}
			persisted, ok := linkstate.Read(dir)
			if !ok || persisted.Kind != tc.kind {
				t.Fatalf("persisted = %+v ok=%v, want %q", persisted, ok, tc.kind)
			}

			// A fresh client opened against the same data directory restores the disconnect.
			c2, err := Open(ctx, session, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			c2.ConfigureStateDir(dir)
			if restored := c2.Status().Disconnect; restored.Kind != tc.kind {
				t.Fatalf("restored disconnect = %+v, want %q", restored, tc.kind)
			}
			_ = c2.Close()

			// Reconnecting clears memory and disk state.
			c.handleEvent(&events.Connected{})
			st = c.Status()
			if st.Disconnect.Active() || st.Connection != "online" || st.Error != "" {
				t.Fatalf("after Connected: %+v", st)
			}
			if _, ok := linkstate.Read(dir); ok {
				t.Fatal("connection-state.json was not cleared after Connected")
			}
		})
	}
}

func TestLoggedOutRelinkTransitionBackToNormalAndFailedRetryKeepsDisconnect(t *testing.T) {
	ctx := context.Background()
	dir := privateTestDir(t)
	session := filepath.Join(dir, "session.db")
	savePairedFixture(t, session)

	c, err := Open(ctx, session, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.ConfigureStateDir(dir)

	c.handleEvent(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
	if c.Status().Disconnect.Kind != linkstate.LoggedOut {
		t.Fatalf("disconnect = %+v", c.Status().Disconnect)
	}

	// First attempt times out: disconnect state must stay LoggedOut (not fall back to offline).
	c.pairing = &openPairer{attempts: [][]whatsmeow.QRChannelItem{
		{{Event: "timeout"}},
		{{Event: whatsmeow.QRChannelEventCode, Code: "2@RELINKED"}, whatsmeow.QRChannelSuccess},
	}}
	if err := c.LoginWithQR(ctx, func(string) {}); err == nil {
		t.Fatal("expected timeout error")
	}
	if st := c.Status(); st.Connection != "attention required" || st.Disconnect.Kind != linkstate.LoggedOut {
		t.Fatalf("after failed relink: %+v", st)
	}

	// Second attempt succeeds: transitions back to online and clears persisted disconnect.
	jid, _ := types.ParseJID("15550000000:2@s.whatsapp.net")
	err = c.LoginWithQR(ctx, func(string) {
		c.wa().Store.ID = &jid
		c.handleEvent(&events.Connected{})
	})
	if err != nil {
		t.Fatalf("relink failed: %v", err)
	}
	if st := c.Status(); st.Connection != "online" || st.Disconnect.Active() || !st.Paired {
		t.Fatalf("after relink: %+v", st)
	}
	if _, ok := linkstate.Read(dir); ok {
		t.Fatal("connection-state.json remained after relink")
	}
}

func TestReconnectAfterPermanentDisconnectReportsTheNewAttempt(t *testing.T) {
	ctx := context.Background()
	dir := privateTestDir(t)
	session := filepath.Join(dir, "session.db")
	savePairedFixture(t, session)

	c, err := Open(ctx, session, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.ConfigureStateDir(dir)

	// A permanent disconnect while nothing waits on the connection leaves its error queued.
	c.handleEvent(&events.StreamReplaced{})
	if c.Status().Disconnect.Kind != linkstate.StreamReplaced {
		t.Fatalf("disconnect = %+v", c.Status().Disconnect)
	}

	// The next dial authenticates; Connect must report that success, not the earlier error.
	c.dial = func(context.Context) error {
		go c.handleEvent(&events.Connected{})
		return nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := c.Connect(waitCtx); err != nil {
		t.Fatalf("Connect after an earlier permanent disconnect = %v, want nil", err)
	}
	if st := c.Status(); st.Connection != "online" || st.Disconnect.Active() {
		t.Fatalf("after reconnect: %+v", st)
	}
}

func TestDeliberateLogoutLeavesASignOutNoteThatIsNoAlertAndRelinkingClearsIt(t *testing.T) {
	ctx := context.Background()
	dir := privateTestDir(t)
	session := filepath.Join(dir, "session.db")
	savePairedFixture(t, session)

	c, err := Open(ctx, session, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.ConfigureStateDir(dir)
	c.signOut = func(ctx context.Context) error {
		return c.container.DeleteDevice(ctx, c.wa().Store)
	}

	if err := c.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if !linkstate.WasSignedOut(dir) {
		t.Fatal("deliberate logout left no sign-out note")
	}
	if d, ok := linkstate.Read(dir); ok {
		t.Fatalf("deliberate logout recorded a permanent disconnect: %+v", d)
	}
	if st := c.Status(); st.Disconnect.Active() || st.Paired {
		t.Fatalf("after logout: %+v", st)
	}

	// A restarted client reads no alert from the note.
	c2, err := Open(ctx, session, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	c2.ConfigureStateDir(dir)
	if st := c2.Status(); st.Disconnect.Active() || st.Connection == "attention required" || c2.Paired() {
		t.Fatalf("restart after deliberate logout: %+v", st)
	}
	_ = c2.Close()

	// Linking again clears the note.
	c.handleEvent(&events.Connected{})
	if linkstate.WasSignedOut(dir) {
		t.Fatal("sign-out note remained after linking again")
	}
}
