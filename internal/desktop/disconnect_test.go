package desktop

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gehariharan/wasync/internal/cli"
	"github.com/gehariharan/wasync/internal/config"
	"github.com/gehariharan/wasync/internal/firstopen"
	"github.com/gehariharan/wasync/internal/linkstate"
	"github.com/gehariharan/wasync/internal/localfs"
	"github.com/gehariharan/wasync/internal/prefs"
	"github.com/gehariharan/wasync/internal/processlock"
)

func TestDescribeTrayCoversAllPermanentDisconnectsAndRecovery(t *testing.T) {
	yes, no := true, false
	at := time.Date(2026, 11, 28, 10, 53, 0, 0, time.UTC)

	for _, tc := range []struct {
		kind       string
		paired     *bool
		wantAction string
		wantStatus string
	}{
		{linkstate.LoggedOut, &no, "WhatsApp unlinked - Link again…", "WhatsApp unlinked this computer"},
		{linkstate.StreamReplaced, &yes, "Session replaced - Reconnect…", "WhatsApp session replaced elsewhere"},
		{linkstate.TemporaryBan, &yes, "Account restricted - Open Watsagent…", "WhatsApp temporarily restricted this account"},
		{linkstate.ClientOutdated, &yes, "Update required - Open Watsagent…", "Update Watsagent to reconnect"},
		{linkstate.Other, &yes, "WhatsApp needs attention - Open Watsagent…", "WhatsApp stopped syncing"},
	} {
		st := cli.OwnerStatus{
			Running:    true,
			Answered:   true,
			Paired:     tc.paired,
			Connection: "attention required",
			Disconnect: &linkstate.Disconnect{Kind: tc.kind, At: at},
		}
		got := DescribeTray(st, true, "")
		if !got.Attention || got.Action != tc.wantAction || got.ActionPage != "connection" || got.Status != tc.wantStatus {
			t.Fatalf("%s: DescribeTray = %+v", tc.kind, got)
		}
	}

	for _, conn := range []string{"attention required", "capture stopped", "unlinked"} {
		got := DescribeTray(cli.OwnerStatus{Running: true, Answered: true, Paired: &yes, Connection: conn}, true, "")
		if got.Attention || got.Action != "" || got.ActionPage != "" || got.Tooltip != "Watsagent" {
			t.Fatalf("connection %q without a recorded disconnect raised tray attention: %+v", conn, got)
		}
	}

	// Transition back to normal clears attention state and action.
	normal := DescribeTray(cli.OwnerStatus{Running: true, Answered: true, Paired: &yes, Connection: "online", SyncedChats: 3}, true, "")
	if normal.Attention || normal.Action != "" || normal.Tooltip != "Watsagent" || normal.Status != "Syncing 3 chats" {
		t.Fatalf("normal tray state = %+v", normal)
	}
}

func TestStartPageOpensConnectionScreenWhenDisconnectedAndChatsAfterRecovery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := localfs.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := firstopen.Done(dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	done := true
	if _, err := prefs.Open(dir).Update(func(s *prefs.Settings) { s.SetupDone = &done }); err != nil {
		t.Fatal(err)
	}
	lock, err := processlock.Acquire(filepath.Join(dir, "device.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := os.WriteFile(filepath.Join(dir, "api.token"), []byte("fake-token"), 0o600); err != nil {
		t.Fatal(err)
	}

	var resp map[string]any
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/owner":
			_ = json.NewEncoder(w).Encode(resp)
		case "/api/status":
			_, _ = w.Write([]byte(`{"enabled_chats":2}`))
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()

	if err := processlock.WriteOwner(dir, processlock.Owner{Kind: "setup", PID: os.Getpid(), DataDir: dir, APIAddr: ln.Addr().String()}); err != nil {
		t.Fatal(err)
	}
	h := &Host{Config: config.Config{DataDir: dir, APIAddr: ln.Addr().String()}, CLI: &cli.App{Out: io.Discard, Err: io.Discard}}

	// Disconnected -> StartPage must open "connection".
	resp = map[string]any{
		"owner":      map[string]any{"pid": os.Getpid()},
		"connection": "attention required",
		"paired":     false,
		"disconnect": linkstate.Disconnect{Kind: linkstate.LoggedOut, At: time.Now().UTC()},
	}
	if page := h.StartPage(context.Background()); page != "connection" {
		t.Fatalf("StartPage while logged out = %q, want connection", page)
	}
	if ts := h.TrayState(context.Background()); !ts.Attention || ts.ActionPage != "connection" {
		t.Fatalf("TrayState while logged out = %+v", ts)
	}

	// Recovered -> StartPage returns "chats" and tray attention clears.
	resp = map[string]any{
		"owner":      map[string]any{"pid": os.Getpid()},
		"connection": "online",
		"paired":     true,
	}
	if page := h.StartPage(context.Background()); page != "chats" {
		t.Fatalf("StartPage after recovery = %q, want chats", page)
	}
	if ts := h.TrayState(context.Background()); ts.Attention || ts.Action != "" {
		t.Fatalf("TrayState after recovery = %+v", ts)
	}
}
