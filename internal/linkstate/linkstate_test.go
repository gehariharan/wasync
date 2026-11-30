package linkstate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecordReadAndClear(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if _, ok := Read(dir); ok {
		t.Fatal("missing dir must report no disconnect")
	}
	at := time.Date(2026, 11, 28, 10, 53, 0, 0, time.UTC)
	want := Disconnect{Kind: LoggedOut, At: at}
	if err := Record(dir, want); err != nil {
		t.Fatal(err)
	}
	got, ok := Read(dir)
	if !ok || got.Kind != want.Kind || !got.At.Equal(at) {
		t.Fatalf("read %+v ok=%v, want %+v", got, ok, want)
	}
	if err := Clear(dir); err != nil {
		t.Fatal(err)
	}
	if _, ok := Read(dir); ok {
		t.Fatal("cleared disconnect was still read")
	}
	// Clearing again is harmless.
	if err := Clear(dir); err != nil {
		t.Fatal(err)
	}
}

func TestReadIgnoresCorruptOrUnknownKind(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	for _, body := range []string{"not json", `{"kind":"bogus"}`, `{}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if d, ok := Read(dir); ok {
			t.Fatalf("body %q yielded %+v", body, d)
		}
	}
}

func TestDescribeCoversEveryPermanentDisconnect(t *testing.T) {
	at := time.Date(2026, 11, 28, 10, 53, 0, 0, time.UTC)
	cases := []struct {
		kind       string
		action     string
		queryState string
		wantHead   string
		wantAgent  string
		noRelink   bool
	}{
		{LoggedOut, ActionRelink, "unlinked", "WhatsApp unlinked this computer", "must relink in Watsagent", false},
		{StreamReplaced, ActionReconnect, "session_replaced", "WhatsApp session replaced elsewhere", "replaced by another client", true},
		{TemporaryBan, ActionArchive, "temporarily_restricted", "WhatsApp temporarily restricted this account", "check WhatsApp on their phone and wait", true},
		{ClientOutdated, ActionUpdate, "client_outdated", "Update Watsagent to reconnect", "must update Watsagent", true},
		{Other, ActionReconnect, "attention_required", "WhatsApp stopped syncing", "rejected the connection", true},
	}
	for _, tc := range cases {
		d := Disconnect{Kind: tc.kind, At: at}
		info := Describe(d)
		if info.Action != tc.action || info.QueryState != tc.queryState || info.Headline != tc.wantHead {
			t.Fatalf("%s: got %+v", tc.kind, info)
		}
		if info.Body == "" || info.ActionLabel == "" || info.TrayMenu == "" || info.Notification == "" || info.TUIBanner == "" {
			t.Fatalf("%s: incomplete copy %+v", tc.kind, info)
		}
		if tc.noRelink && info.Action == ActionRelink {
			t.Fatalf("%s must not offer relink", tc.kind)
		}
		summary := AgentSummary(d)
		if !strings.Contains(summary, tc.wantAgent) || !strings.Contains(summary, "2026-11-28T10:53:00Z") || !strings.Contains(summary, "nothing new is being archived") {
			t.Fatalf("%s: summary %q", tc.kind, summary)
		}
		if fix := AgentFix(d, "brew upgrade"); fix == "" {
			t.Fatalf("%s: empty fix", tc.kind)
		}
	}
}
