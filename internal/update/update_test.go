package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gehariharan/wasync/internal/localfs"
)

func TestNewerComparesPreviewsAndRefusesUnreadableVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.1.0-preview.20261126111622", "0.1.0-preview.20261126105548", true},
		{"0.1.0-preview.20261126105548", "0.1.0-preview.20261126111622", false},
		{"0.1.0", "0.1.0-preview.20261126111622", true},
		{"0.1.0", "0.1.0-preview.20261129192033", true},
		{"1.0.0", "0.1.0-preview.20261129192033", true},
		{"0.1.0-preview.20261129192033", "0.1.0", false},
		{"0.1.0-preview.20261129192033", "1.0.0", false},
		{"0.1.0-preview.1", "0.1.0", false},
		{"v0.2.0", "0.1.9", true},
		{"0.1.10", "0.1.9", true},
		{"0.1.0-preview.2", "0.1.0-preview.10", false},
		{"0.1.0-beta", "0.1.0-alpha", true},
		{"0.1.0-alpha.1", "0.1.0-alpha", true},
		{"0.1.0", "0.1.0", false},
		{"0.1.0-preview.1", "dev", false},
		{"dev", "0.1.0", false},
		{"01.0.0", "0.1.0", false},
		{"1.0", "0.1.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestNewestSkipsDraftsAndOtherTags(t *testing.T) {
	list := []Release{
		{Tag: "v0.1.0-preview.30000000000000", Draft: true},
		{Tag: "axi/v0.1.0-preview.20261126111622"},
		{Tag: "v0.1.0-preview.20261126105548", Prerelease: true},
		{Tag: "v0.1.0-preview.20261126111622", Prerelease: true},
		{Tag: "nightly"},
	}
	if got := newest(list, true); got == nil || got.Tag != "v0.1.0-preview.20261126111622" {
		t.Fatalf("newest = %+v", got)
	}
	if newest(nil, true) != nil {
		t.Fatal("no releases should give nil")
	}
}

func TestNewestPrefersFinalReleaseOverPreviewsAndOffersItToPreviewUsers(t *testing.T) {
	later := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	earlier := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, finalTag := range []string{"v0.1.0", "v1.0.0"} {
		list := []Release{
			{Tag: "v0.1.0-preview.20261129192033", Prerelease: true, PublishedAt: later},
			{Tag: finalTag, Prerelease: false, PublishedAt: earlier},
		}
		if got := newest(list, true); got == nil || got.Tag != finalTag {
			t.Fatalf("newest with %s beside preview = %+v", finalTag, got)
		}
	}

	// An existing preview install checking GitHub sees the final release and can install it.
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `[
			{"tag_name":"v0.1.0-preview.20261129192033","draft":false,"prerelease":true,"published_at":"2026-12-05T00:00:00Z","html_url":"https://github.com/gehariharan/wasync/releases/tag/v0.1.0-preview.20261129192033","assets":[{"name":"wasync_0.1.0-preview.20261129192033_windows_amd64-setup.exe","browser_download_url":"%s/prev.exe","size":10}]},
			{"tag_name":"v1.0.0","draft":false,"prerelease":false,"published_at":"2026-12-01T00:00:00Z","html_url":"https://github.com/gehariharan/wasync/releases/tag/v1.0.0","assets":[{"name":"wasync_1.0.0_windows_amd64-setup.exe","browser_download_url":"%s/final.exe","size":20},{"name":"checksums.txt","browser_download_url":"%s/sums.txt","size":10}]}
		]`, srv.URL, srv.URL, srv.URL)
	}))
	defer srv.Close()

	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	m := NewManager(context.Background(), Config{
		DataDir:  dir,
		Current:  "0.1.0-preview.20261129192033",
		Channel:  windowsChannel,
		Source:   GitHub{ListURL: srv.URL + "/releases"},
		Platform: &fakePlatform{},
		Launch:   func(string) error { return nil },
		Stop:     func() {},
	})
	s := m.Check(context.Background())
	if s.State != StateAvailable || !s.CanInstall || s.Latest == nil || s.Latest.Version != "1.0.0" || s.Latest.Asset != "wasync_1.0.0_windows_amd64-setup.exe" {
		t.Fatalf("preview user checking against final release: %+v", s)
	}
}

func TestChecksumsMatchTheReleaseListAndGitHubsDigest(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	other := strings.Repeat("cd", 32)
	sums := parseChecksums([]byte(sum + "  ./wasync_1.0.0_windows_amd64-setup.exe\n" + other + " *wasync_1.0.0_darwin_arm64.dmg\nnot a line\nzz  bad\n"))
	if sums["wasync_1.0.0_windows_amd64-setup.exe"] != sum || sums["wasync_1.0.0_darwin_arm64.dmg"] != other || len(sums) != 2 {
		t.Fatalf("parsed %v", sums)
	}
	a := Asset{Name: "wasync_1.0.0_windows_amd64-setup.exe"}
	if err := checkDigest(sum, a, sums); err != nil {
		t.Fatal(err)
	}
	if err := checkDigest(other, a, sums); err == nil || !strings.Contains(err.Error(), "does not match its published checksum") {
		t.Fatalf("a wrong file must be refused: %v", err)
	}
	if err := checkDigest(sum, Asset{Name: "missing.exe"}, sums); err == nil {
		t.Fatal("a file the list does not name must be refused")
	}
	a.Digest = "sha256:" + other
	if err := checkDigest(sum, a, sums); err == nil || !strings.Contains(err.Error(), "GitHub's digest") {
		t.Fatalf("a digest mismatch must be refused: %v", err)
	}
}

func TestDownloadsStayOnGitHub(t *testing.T) {
	g := GitHub{}
	for raw, want := range map[string]bool{
		"https://github.com/gehariharan/wasync/releases/download/v1/x.exe": true,
		"https://objects.githubusercontent.com/x":                          true,
		"https://release-assets.githubusercontent.com/x":                   true,
		"https://api.github.com/repos/gehariharan/wasync/releases":         true,
		"http://github.com/x":                          false,
		"https://evil.example/x":                       false,
		"https://githubusercontent.com.evil.example/x": false,
		"https://user:pw@github.com/x":                 false,
		"http://127.0.0.1:9/x":                         false,
	} {
		u, _ := url.Parse(raw)
		if got := g.allowed(u); got != want {
			t.Errorf("allowed(%s) = %v, want %v", raw, got, want)
		}
	}
	local := GitHub{ListURL: "http://127.0.0.1:4000/releases"}
	for raw, want := range map[string]bool{"http://127.0.0.1:4000/a": true, "http://127.0.0.1:4001/a": false, "https://github.com/x": false} {
		u, _ := url.Parse(raw)
		if got := local.allowed(u); got != want {
			t.Errorf("loopback allowed(%s) = %v, want %v", raw, got, want)
		}
	}
}

func TestGitHubListsAndDownloadsFromATestServer(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 200<<10)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != userAgent {
			t.Errorf("user agent %q", r.Header.Get("User-Agent"))
		}
		switch r.URL.Path {
		case "/releases":
			fmt.Fprintf(w, `[{"tag_name":"v9.9.9","draft":true},{"tag_name":"v1.2.3","html_url":"https://github.com/gehariharan/wasync/releases/tag/v1.2.3","assets":[{"name":"a.exe","browser_download_url":"%s/dl/a.exe","size":%d}]}]`, srv.URL, len(payload))
		case "/dl/a.exe":
			http.Redirect(w, r, "/files/a.exe", http.StatusFound)
		case "/files/a.exe":
			w.Write(payload)
		case "/elsewhere":
			http.Redirect(w, r, "https://evil.example/a.exe", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	g := GitHub{ListURL: srv.URL + "/releases"}
	rel, err := g.Latest(context.Background(), false)
	if err != nil || rel == nil || rel.Version() != "1.2.3" || len(rel.Assets) != 1 {
		t.Fatalf("latest: %+v %v", rel, err)
	}
	var buf bytes.Buffer
	var seen int64
	if err := g.Fetch(context.Background(), rel.Assets[0].URL, &buf, int64(len(payload)), func(n int64) { seen = n }); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), payload) || seen != int64(len(payload)) {
		t.Fatalf("got %d bytes, progress %d", buf.Len(), seen)
	}
	if err := g.Fetch(context.Background(), rel.Assets[0].URL, io.Discard, 10, nil); err == nil {
		t.Fatal("a download over its size must be refused")
	}
	if err := g.Fetch(context.Background(), srv.URL+"/elsewhere", io.Discard, 10, nil); err == nil {
		t.Fatal("a redirect away from the test server must be refused")
	}
}

func TestDetectTellsInstallsApart(t *testing.T) {
	exists := func(set ...string) func(string) bool {
		return func(p string) bool {
			for _, s := range set {
				if p == s {
					return true
				}
			}
			return false
		}
	}
	yes := func(string) bool { return true }
	no := func(string) bool { return false }
	win := `C:\Users\me\AppData\Local\Programs\wasync\wasync.exe`
	cases := []struct {
		name     string
		host     Host
		kind     string
		oneClick bool
	}{
		{"dev", Host{GOOS: "darwin", Version: "dev", Exe: "/Applications/wasync.app/Contents/MacOS/wasync", Writable: yes}, KindDevelopment, false},
		{"mac app", Host{GOOS: "darwin", GOARCH: "arm64", Version: "1.0.0", Exe: "/Applications/wasync.app/Contents/MacOS/wasync", Writable: yes}, KindMacApp, true},
		{"mac app read-only folder", Host{GOOS: "darwin", Version: "1.0.0", Exe: "/Applications/wasync.app/Contents/MacOS/wasync", Writable: no}, KindMacApp, false},
		{"mac translocated", Host{GOOS: "darwin", Version: "1.0.0", Exe: "/private/var/folders/x/AppTranslocation/ABC/d/wasync.app/Contents/MacOS/wasync", Writable: yes}, KindMacApp, false},
		{"mac cask", Host{GOOS: "darwin", Version: "1.0.0", Exe: "/opt/homebrew/bin/wasync", Resolved: "/opt/homebrew/Caskroom/wasync/1.0.0/wasync"}, KindHomebrew, false},
		{"mac pkg", Host{GOOS: "darwin", Version: "1.0.0", Exe: "/usr/local/bin/wasync"}, KindMacCommand, false},
		{"linux brew", Host{GOOS: "linux", Version: "1.0.0", Exe: "/home/linuxbrew/.linuxbrew/Cellar/wasync/1.0.0/bin/wasync"}, KindHomebrew, false},
		{"linux archive", Host{GOOS: "linux", Version: "1.0.0", Exe: "/usr/local/bin/wasync"}, KindLinux, false},
		{"windows setup", Host{GOOS: "windows", GOARCH: "amd64", Version: "1.0.0", Exe: win, Exists: exists(filepath.Join(filepath.Dir(win), "unins000.exe"))}, KindWindowsSetup, true},
		{"windows zip", Host{GOOS: "windows", GOARCH: "amd64", Version: "1.0.0", Exe: win, Exists: no}, KindWindowsZIP, false},
		{"windows store", Host{GOOS: "windows", GOARCH: "amd64", Version: "1.0.0", Distribution: "msix", Exe: win, Exists: yes}, KindStore, false},
	}
	for _, c := range cases {
		ch := Detect(c.host)
		if ch.Kind != c.kind || ch.OneClick != c.oneClick {
			t.Errorf("%s: got %+v", c.name, ch)
		}
		if !ch.OneClick && ch.Note == "" {
			t.Errorf("%s: an install that cannot update itself must say how to update", c.name)
		}
	}
	mac := Detect(cases[1].host)
	if mac.Target != filepath.FromSlash("/Applications/wasync.app") {
		t.Fatalf("mac target %q", mac.Target)
	}
	if got := mac.AssetNames("1.0.0"); got[0] != "watsagent_1.0.0_darwin_arm64.dmg" || got[2] != "wasync_1.0.0_darwin_arm64.dmg" {
		t.Fatalf("mac asset %v", got)
	}
	if got := Detect(cases[8].host).AssetNames("1.0.0"); got[0] != "watsagent_1.0.0_windows_amd64-setup.exe" || got[1] != "wasync_1.0.0_windows_amd64-setup.exe" {
		t.Fatalf("windows asset %v", got)
	}
}

// fakeSource serves a release from memory.
type fakeSource struct {
	mu      sync.Mutex
	release *Release
	files   map[string][]byte
	err     error
	calls   int
}

func (f *fakeSource) Latest(context.Context, bool) (*Release, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.release, f.err
}
func (f *fakeSource) Fetch(_ context.Context, rawURL string, w io.Writer, limit int64, progress func(int64)) error {
	f.mu.Lock()
	b, ok := f.files[rawURL]
	f.mu.Unlock()
	if !ok {
		return errors.New("not found")
	}
	if int64(len(b)) > limit {
		return errors.New("too large")
	}
	if _, err := w.Write(b); err != nil {
		return err
	}
	if progress != nil {
		progress(int64(len(b)))
	}
	return nil
}
func (f *fakeSource) latestCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// fakePlatform records what it was asked to do.
type fakePlatform struct {
	mu         sync.Mutex
	probed     int
	prepared   string
	prepareErr error
	installed  []Plan
	installErr error
}

func (p *fakePlatform) Probe(_ context.Context, ch *Channel) {
	p.mu.Lock()
	p.probed++
	p.mu.Unlock()
	ch.Team = "ABCDE12345"
}
func (p *fakePlatform) Prepare(_ context.Context, ch Channel, download, staging string) (Staged, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prepared = download
	if p.prepareErr != nil {
		return Staged{}, p.prepareErr
	}
	sum, _ := fileSHA256(download)
	return Staged{Path: download, SHA256: sum, Requirement: ch.Team}, nil
}
func (p *fakePlatform) Install(_ context.Context, plan Plan) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.installed = append(p.installed, plan)
	return p.installErr
}

const setupName = "wasync_1.1.0_windows_amd64-setup.exe"

func releaseWith(payload []byte, listed string) (*Release, map[string][]byte) {
	files := map[string][]byte{"https://github.com/dl/setup.exe": payload, "https://github.com/dl/checksums.txt": []byte(listed + "  ./" + setupName + "\n")}
	return &Release{Tag: "v1.1.0", PageURL: "https://github.com/gehariharan/wasync/releases/tag/v1.1.0", Assets: []Asset{
		{Name: setupName, URL: "https://github.com/dl/setup.exe", Size: int64(len(payload))},
		{Name: ChecksumsAsset, URL: "https://github.com/dl/checksums.txt", Size: 100},
	}}, files
}

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

type managerFixture struct {
	m        *Manager
	dir      string
	platform *fakePlatform
	launched chan string
	stopped  chan struct{}
}

func newManagerFixture(t *testing.T, src Source, ch Channel) managerFixture {
	t.Helper()
	f := managerFixture{dir: filepath.Join(t.TempDir(), "data"), platform: &fakePlatform{}, launched: make(chan string, 1), stopped: make(chan struct{}, 1)}
	if err := os.Mkdir(f.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.m = NewManager(context.Background(), Config{
		DataDir: f.dir, Current: "1.0.0", Channel: ch, Source: src, Platform: f.platform,
		Relaunch: Relaunch{How: RelaunchCommand, Exe: "/bin/wasync", Args: []string{"serve"}},
		Launch:   func(d string) error { f.launched <- d; return nil },
		Stop:     func() { f.stopped <- struct{}{} },
	})
	return f
}

var windowsChannel = Channel{Kind: KindWindowsSetup, OneClick: true, Target: filepath.Join(os.TempDir(), "wasync", "wasync.exe"), Arch: "amd64"}

func waitState(t *testing.T, m *Manager, want string) Status {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s := m.Status()
		if s.State == want {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("state %q, want %q (error %q)", s.State, want, s.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOneClickDownloadsChecksPlansAndHandsOver(t *testing.T) {
	payload := []byte("new setup program")
	rel, files := releaseWith(payload, sha(payload))
	f := newManagerFixture(t, &fakeSource{release: rel, files: files}, windowsChannel)
	if _, err := f.m.Start("1.1.0"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("starting before a check: %v", err)
	}
	s := f.m.Check(context.Background())
	if _, err := f.m.Start("1.2.0"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("starting a version nobody agreed to: %v", err)
	}
	if s.State != StateAvailable || !s.CanInstall || s.Latest.Version != "1.1.0" || s.Latest.Asset != setupName {
		t.Fatalf("check: %+v", s)
	}
	if f.platform.probed != 1 {
		t.Fatalf("probed %d times", f.platform.probed)
	}
	if _, err := f.m.Start("1.1.0"); err != nil {
		t.Fatal(err)
	}
	select {
	case d := <-f.launched:
		if d != f.dir {
			t.Fatalf("helper got %q", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("helper never started: %+v", f.m.Status())
	}
	<-f.stopped
	s = f.m.Status()
	if s.State != StateInstalling || s.Progress.Done != int64(len(payload)) {
		t.Fatalf("after hand-over: %+v", s)
	}
	var p Plan
	if err := readJSONFile(filepath.Join(Folder(f.dir), planFile), &p); err != nil {
		t.Fatal(err)
	}
	if p.From != "1.0.0" || p.To != "1.1.0" || p.Kind != KindWindowsSetup || p.SHA256 != sha(payload) || p.Relaunch.How != RelaunchCommand || p.check(Folder(f.dir)) != nil {
		t.Fatalf("plan %+v", p)
	}
	if _, err := f.m.Start("1.1.0"); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second start: %v", err)
	}
}

func TestAWrongChecksumInstallsNothing(t *testing.T) {
	payload := []byte("tampered setup program")
	rel, files := releaseWith(payload, sha([]byte("the published one")))
	f := newManagerFixture(t, &fakeSource{release: rel, files: files}, windowsChannel)
	f.m.Check(context.Background())
	if _, err := f.m.Start("1.1.0"); err != nil {
		t.Fatal(err)
	}
	s := waitState(t, f.m, StateFailed)
	if !strings.Contains(s.Error, "does not match its published checksum") {
		t.Fatalf("error %q", s.Error)
	}
	if f.platform.prepared != "" || len(f.launched) != 0 || len(f.stopped) != 0 {
		t.Fatal("nothing may be prepared, launched or stopped after a bad checksum")
	}
	entries, _ := os.ReadDir(Folder(f.dir))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stagingPrefix) || e.Name() == planFile {
			t.Fatalf("left %s behind", e.Name())
		}
	}
}

func TestAFailedSignatureCheckInstallsNothing(t *testing.T) {
	payload := []byte("setup program")
	rel, files := releaseWith(payload, sha(payload))
	f := newManagerFixture(t, &fakeSource{release: rel, files: files}, windowsChannel)
	f.platform.prepareErr = errors.New("the update is not signed by Watsagent's publisher")
	f.m.Check(context.Background())
	if _, err := f.m.Start("1.1.0"); err != nil {
		t.Fatal(err)
	}
	if s := waitState(t, f.m, StateFailed); !strings.Contains(s.Error, "publisher") {
		t.Fatalf("error %q", s.Error)
	}
	if len(f.launched) != 0 || len(f.stopped) != 0 {
		t.Fatal("a refused update must not stop Watsagent")
	}
}

func TestChecksSayWhyOneClickIsNotOffered(t *testing.T) {
	payload := []byte("x")
	rel, files := releaseWith(payload, sha(payload))
	brew := Channel{Kind: KindHomebrew, Note: "Update it with brew."}
	f := newManagerFixture(t, &fakeSource{release: rel, files: files}, brew)
	s := f.m.Check(context.Background())
	if s.State != StateAvailable || s.CanInstall || s.Note != "Update it with brew." {
		t.Fatalf("homebrew: %+v", s)
	}
	mac := Channel{Kind: KindMacApp, OneClick: true, Target: "/Applications/wasync.app", Arch: "arm64"}
	f = newManagerFixture(t, &fakeSource{release: rel, files: files}, mac)
	if s = f.m.Check(context.Background()); s.CanInstall || !strings.Contains(s.Note, "no download for this computer") {
		t.Fatalf("no disk image yet: %+v", s)
	}
	current := &Release{Tag: "v1.0.0"}
	f = newManagerFixture(t, &fakeSource{release: current}, windowsChannel)
	if s = f.m.Check(context.Background()); s.State != StateCurrent || s.CanInstall {
		t.Fatalf("up to date: %+v", s)
	}
	f = newManagerFixture(t, &fakeSource{err: errors.New("offline")}, windowsChannel)
	if s = f.m.Check(context.Background()); s.State != StateFailed || s.Error != "offline" {
		t.Fatalf("offline: %+v", s)
	}
}

func TestTheLastResultShowsOnlyWhileItDescribesTheRunningVersion(t *testing.T) {
	f := newManagerFixture(t, &fakeSource{release: &Release{Tag: "v1.0.0"}}, windowsChannel)
	for _, c := range []struct {
		r    Result
		show bool
	}{
		{Result{From: "0.9.0", To: "1.0.0", OK: true}, true},
		{Result{From: "1.0.0", To: "1.1.0", Error: "Setup did not finish"}, true},
		{Result{From: "0.8.0", To: "0.9.0", OK: true}, false},
		{Result{From: "0.9.0", To: "0.9.5", Error: "Setup did not finish"}, false},
		{Result{From: "0.9.0", To: "1.0.0", Error: "Setup did not finish"}, false},
	} {
		if err := writeJSONFile(Folder(f.dir), resultFile, c.r); err != nil {
			t.Fatal(err)
		}
		for name, s := range map[string]Status{"status": f.m.Status(), "check": f.m.Check(context.Background())} {
			if got := s.LastResult != nil; got != c.show {
				t.Errorf("%s on 1.0.0 with %+v: shown %v, want %v", name, c.r, got, c.show)
			}
		}
	}
}

// applyFixture is a data directory with a staged update and a plan.
func applyFixture(t *testing.T, kind string) (dir string, plan Plan) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "data")
	// Like Manager.start, make the update folder private before staging in it.
	if err := localfs.EnsureDir(Folder(dir)); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(Folder(dir), stagingPrefix+"1")
	if err := os.Mkdir(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(staging, "setup.exe")
	if err := os.WriteFile(staged, []byte("setup"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan = Plan{Kind: kind, From: "1.0.0", To: "1.1.0", Target: filepath.Join(dir, "wasync.exe"), Staged: staged, SHA256: sha([]byte("setup")), Requirement: "req", Relaunch: Relaunch{How: RelaunchCommand, Exe: "/bin/wasync"}}
	if kind == KindMacApp {
		plan.Target = filepath.Join(dir, "wasync.app")
	}
	if err := writeJSONFile(Folder(dir), planFile, plan); err != nil {
		t.Fatal(err)
	}
	return dir, plan
}

func TestTheHelperInstallsRestartsAndRecordsTheResult(t *testing.T) {
	dir, _ := applyFixture(t, KindWindowsSetup)
	platform := &fakePlatform{}
	var order []string
	err := Apply(context.Background(), dir, ApplyDeps{
		Platform: platform,
		WaitOwner: func(context.Context) (func(), error) {
			order = append(order, "wait")
			return func() { order = append(order, "release") }, nil
		},
		Start: func(r Relaunch) error { order = append(order, "start:"+r.Exe); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(platform.installed) != 1 || strings.Join(order, ",") != "wait,release,start:/bin/wasync" {
		t.Fatalf("installed %d, order %v", len(platform.installed), order)
	}
	r, err := LastResult(dir)
	if err != nil || r == nil || !r.OK || r.From != "1.0.0" || r.To != "1.1.0" || !strings.Contains(r.Restart, "background") {
		t.Fatalf("result %+v %v", r, err)
	}
	if Pending(dir) {
		t.Fatal("the plan must be removed once handled")
	}
	if _, err := os.Stat(filepath.Join(Folder(dir), stagingPrefix+"1")); !os.IsNotExist(err) {
		t.Fatal("the download must be removed once handled")
	}
}

func TestAFailedInstallStillStartsTheOldVersionAgain(t *testing.T) {
	dir, _ := applyFixture(t, KindWindowsSetup)
	platform := &fakePlatform{installErr: errors.New("Setup did not finish")}
	started := false
	err := Apply(context.Background(), dir, ApplyDeps{
		Platform:  platform,
		WaitOwner: func(context.Context) (func(), error) { return func() {}, nil },
		Start:     func(Relaunch) error { started = true; return nil },
	})
	if err == nil || !started {
		t.Fatalf("err %v, started %v", err, started)
	}
	if r, _ := LastResult(dir); r == nil || r.OK || !strings.Contains(r.Error, "Setup did not finish") {
		t.Fatalf("result %+v", r)
	}
}

func TestTheHelperInstallsNothingWhileWasyncKeepsRunning(t *testing.T) {
	dir, _ := applyFixture(t, KindWindowsSetup)
	platform := &fakePlatform{}
	started := false
	err := Apply(context.Background(), dir, ApplyDeps{
		Platform:  platform,
		WaitOwner: func(context.Context) (func(), error) { return nil, context.DeadlineExceeded },
		Start:     func(Relaunch) error { started = true; return nil },
	})
	if err == nil || started || len(platform.installed) != 0 {
		t.Fatalf("err %v, started %v, installed %d", err, started, len(platform.installed))
	}
	if r, _ := LastResult(dir); r == nil || r.OK || !strings.Contains(r.Restart, "still running") {
		t.Fatalf("result %+v", r)
	}
}

func TestTheHelperRefusesAPlanOutsideItsDownloads(t *testing.T) {
	dir, plan := applyFixture(t, KindWindowsSetup)
	plan.Staged = filepath.Join(t.TempDir(), "elsewhere.exe")
	if err := writeJSONFile(Folder(dir), planFile, plan); err != nil {
		t.Fatal(err)
	}
	platform := &fakePlatform{}
	err := Apply(context.Background(), dir, ApplyDeps{Platform: platform, WaitOwner: func(context.Context) (func(), error) { return func() {}, nil }, Start: func(Relaunch) error { return nil }})
	if err == nil || len(platform.installed) != 0 {
		t.Fatalf("err %v, installed %d", err, len(platform.installed))
	}
}

func TestHomebrewUpdateNoteNamesOnlyThisProductsPackages(t *testing.T) {
	for goos, want := range map[string]string{
		"darwin": "brew upgrade --cask gehariharan/tap/watsagent; brew upgrade --cask gehariharan/tap/wasync (a line that says a package is not installed is fine)",
		"linux":  "brew upgrade gehariharan/tap/watsagent; brew upgrade gehariharan/tap/wasync (a line that says a package is not installed is fine)",
	} {
		ch := Detect(Host{GOOS: goos, Version: "1.0.0", Exe: "/home/linuxbrew/.linuxbrew/Cellar/wasync/1.0.0/bin/wasync"})
		if ch.Kind != KindHomebrew || !strings.HasSuffix(ch.Note, "Update it with: "+want) {
			t.Errorf("%s: %+v", goos, ch)
		}
	}
}

func releaseWithPolicy(version, minVersion string, tamperPolicy bool) (*Release, map[string][]byte) {
	setup := "wasync_" + version + "_windows_amd64-setup.exe"
	payload := []byte("setup " + version)
	policy := []byte(`{"min_version":"` + minVersion + `"}` + "\n")
	policySum := sha(policy)
	if tamperPolicy {
		policySum = sha([]byte(`{"min_version":"0.0.1"}`))
	}
	sums := sha(payload) + "  ./" + setup + "\n" + policySum + "  ./" + PolicyAsset + "\n"
	files := map[string][]byte{
		"https://github.com/dl/setup.exe": payload,
		"https://github.com/dl/policy":    policy,
		"https://github.com/dl/checksums": []byte(sums),
	}
	return &Release{
		Tag:     "v" + version,
		PageURL: "https://github.com/gehariharan/wasync/releases/tag/v" + version,
		Assets: []Asset{
			{Name: setup, URL: "https://github.com/dl/setup.exe", Size: int64(len(payload))},
			{Name: PolicyAsset, URL: "https://github.com/dl/policy", Size: int64(len(policy))},
			{Name: ChecksumsAsset, URL: "https://github.com/dl/checksums", Size: int64(len(sums))},
		},
	}, files
}

func TestMinimumSupportedVersionRequiresUpdateForOlderCopiesOnly(t *testing.T) {
	rel, files := releaseWithPolicy("1.0.0", "1.0.0", false)
	for _, tc := range []struct {
		current  string
		wantReq  bool
		wantStat string
	}{
		{"0.1.0-preview.20261129192033", true, StateAvailable},
		{"0.9.0", true, StateAvailable},
		{"1.0.0", false, StateCurrent},
		{"1.1.0", false, StateCurrent},
		{"dev", false, StateCurrent},
	} {
		dir := filepath.Join(t.TempDir(), "data")
		_ = os.Mkdir(dir, 0o700)
		m := NewManager(context.Background(), Config{
			DataDir: dir, Current: tc.current, Channel: windowsChannel,
			Source: &fakeSource{release: rel, files: files}, Platform: &fakePlatform{},
			Launch: func(string) error { return nil }, Stop: func() {},
		})
		s := m.Check(context.Background())
		if s.Required != tc.wantReq || s.State != tc.wantStat || s.MinVersion != "1.0.0" {
			t.Errorf("current=%q: got Required=%v State=%q MinVersion=%q", tc.current, s.Required, s.State, s.MinVersion)
		}
	}

	// A tampered or failing policy file must not set Required, and must not
	// hide the valid newer release either.
	badRel, badFiles := releaseWithPolicy("1.0.0", "1.0.0", true)
	dir := filepath.Join(t.TempDir(), "data")
	_ = os.Mkdir(dir, 0o700)
	m := NewManager(context.Background(), Config{
		DataDir: dir, Current: "0.9.0", Channel: windowsChannel,
		Source: &fakeSource{release: badRel, files: badFiles}, Platform: &fakePlatform{},
		Launch: func(string) error { return nil }, Stop: func() {},
	})
	if s := m.Check(context.Background()); s.State != StateAvailable || s.Required || s.MinVersion != "" || s.Latest == nil || s.Latest.Version != "1.0.0" {
		t.Fatalf("tampered policy must not set Required and must still offer release: %+v", s)
	}

	// Once a valid policy has been verified, a later transient policy failure
	// keeps the last known MinVersion and Required=true while still offering the release.
	goodAndThenBad := &fakeSource{release: rel, files: files}
	dir2 := filepath.Join(t.TempDir(), "data")
	_ = os.Mkdir(dir2, 0o700)
	m2 := NewManager(context.Background(), Config{
		DataDir: dir2, Current: "0.9.0", Channel: windowsChannel,
		Source: goodAndThenBad, Platform: &fakePlatform{},
		Launch: func(string) error { return nil }, Stop: func() {},
	})
	if s := m2.Check(context.Background()); !s.Required || s.MinVersion != "1.0.0" {
		t.Fatalf("initial verified policy: %+v", s)
	}
	goodAndThenBad.mu.Lock()
	goodAndThenBad.files = map[string][]byte{} // policy + checksums transiently unavailable
	goodAndThenBad.mu.Unlock()
	if s := m2.Check(context.Background()); s.State != StateAvailable || !s.Required || s.MinVersion != "1.0.0" {
		t.Fatalf("transient policy failure must keep last verified MinVersion and offer release: %+v", s)
	}
}

func TestFinalReleaseOlderThanManyPreviewsStillWins(t *testing.T) {
	if !strings.Contains(releasesURL, "per_page=100") {
		t.Fatalf("releasesURL should request per_page=100, got %q", releasesURL)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var list []Release
	// 25 previews published after 1.0.0 (more than the old 20-release window).
	for i := 25; i >= 1; i-- {
		list = append(list, Release{
			Tag:         fmt.Sprintf("v0.1.0-preview.202612%02d000000", i),
			Prerelease:  true,
			PublishedAt: base.Add(time.Duration(i) * 24 * time.Hour),
		})
	}
	list = append(list, Release{
		Tag:         "v1.0.0",
		Prerelease:  false,
		PublishedAt: base,
	})
	if got := newest(list, true); got == nil || got.Tag != "v1.0.0" {
		t.Fatalf("newest with 25 newer previews ahead of v1.0.0 = %+v", got)
	}
}

type blockingSource struct {
	release     *Release
	latestEnter chan struct{}
	latestGate  chan struct{}
	fetchEnter  chan struct{}
	fetchGate   chan struct{}
}

func (b *blockingSource) Latest(context.Context, bool) (*Release, error) {
	select {
	case b.latestEnter <- struct{}{}:
	default:
	}
	<-b.latestGate
	return b.release, nil
}

func (b *blockingSource) Fetch(_ context.Context, _ string, _ io.Writer, _ int64, _ func(int64)) error {
	select {
	case b.fetchEnter <- struct{}{}:
	default:
	}
	<-b.fetchGate
	return errors.New("canceled")
}

func TestBackgroundCheckDoesNotClobberInProgressInstall(t *testing.T) {
	rel := &Release{
		Tag:     "v1.0.0",
		PageURL: "https://github.com/gehariharan/wasync/releases/tag/v1.0.0",
		Assets: []Asset{
			{Name: "wasync_1.0.0_windows_amd64-setup.exe", URL: "https://github.com/dl/setup.exe", Size: 16},
		},
	}
	src := &blockingSource{
		release:     rel,
		latestEnter: make(chan struct{}, 2),
		latestGate:  make(chan struct{}),
		fetchEnter:  make(chan struct{}, 1),
		fetchGate:   make(chan struct{}),
	}
	dir := filepath.Join(t.TempDir(), "data")
	_ = os.Mkdir(dir, 0o700)
	m := NewManager(context.Background(), Config{
		DataDir: dir, Current: "0.1.0-preview.20261129192033", Channel: windowsChannel,
		Source: src, Platform: &fakePlatform{},
		Launch: func(string) error { return nil }, Stop: func() {},
	})
	// Prime m into StateAvailable.
	src.latestGate = make(chan struct{})
	close(src.latestGate)
	if s := m.Check(context.Background()); s.State != StateAvailable || !s.CanInstall {
		t.Fatalf("initial check: %+v", s)
	}

	// Now block the next background check inside Latest().
	src.latestEnter = make(chan struct{}, 1)
	src.latestGate = make(chan struct{})
	bgDone := make(chan Status, 1)
	go func() { s, _ := m.check(context.Background(), checkAuto); bgDone <- s }()
	<-src.latestEnter

	// While the background check is waiting on GitHub, the user clicks Install.
	if st, err := m.Start("1.0.0"); err != nil || st.State != StateDownloading {
		t.Fatalf("Start during background check: %+v %v", st, err)
	}
	<-src.fetchEnter

	// Let the background check finish: it must NOT overwrite StateDownloading.
	close(src.latestGate)
	<-bgDone
	if st := m.Status(); st.State != StateDownloading || st.CanInstall {
		t.Fatalf("background check clobbered active download: %+v", st)
	}
	if _, err := m.Start("1.0.0"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second Start while downloading should return ErrBusy, got %v", err)
	}
	close(src.fetchGate)
}

func TestAutoCheckRunsAtStartAndPeriodicallyAndRespectsSetting(t *testing.T) {
	payload := []byte("setup 1.0.0")
	rel := &Release{
		Tag:     "v1.0.0",
		PageURL: "https://github.com/gehariharan/wasync/releases/tag/v1.0.0",
		Assets: []Asset{
			{Name: "wasync_1.0.0_windows_amd64-setup.exe", URL: "https://github.com/dl/setup.exe", Size: int64(len(payload))},
		},
	}

	// 1. With auto-update on, StartAuto checks immediately at start and again on each interval.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &fakeSource{release: rel}
	dir := filepath.Join(t.TempDir(), "data")
	_ = os.Mkdir(dir, 0o700)
	m := NewManager(ctx, Config{
		DataDir: dir, Current: "0.1.0-preview.20261129192033", Channel: windowsChannel,
		Source: src, Platform: &fakePlatform{},
		Launch: func(string) error { return nil }, Stop: func() {},
		AutoEnabled: func() bool { return true }, CheckInterval: 15 * time.Millisecond,
	})
	m.StartAuto()
	s := waitState(t, m, StateAvailable)
	if s.Latest == nil || s.Latest.Version != "1.0.0" || !s.CanInstall || s.Required {
		t.Fatalf("auto-check status: %+v", s)
	}
	deadline := time.Now().Add(2 * time.Second)
	for src.latestCalls() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if src.latestCalls() < 2 {
		t.Fatalf("expected periodic check after start, got %d calls", src.latestCalls())
	}
	// A transient background failure must not wipe the available update.
	src.mu.Lock()
	src.err = errors.New("offline")
	src.mu.Unlock()
	time.Sleep(40 * time.Millisecond)
	if st := m.Status(); st.State != StateAvailable || st.Error != "" {
		t.Fatalf("background failure clobbered status: %+v", st)
	}
	cancel()

	// 2. With auto-update off and NO minimum version, StartAuto checks once at start
	//    for forced updates, stays quiet (StateIdle), and skips periodic checks.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	src2 := &fakeSource{release: rel}
	dir2 := filepath.Join(t.TempDir(), "data")
	_ = os.Mkdir(dir2, 0o700)
	m2 := NewManager(ctx2, Config{
		DataDir: dir2, Current: "0.1.0-preview.20261129192033", Channel: windowsChannel,
		Source: src2, Platform: &fakePlatform{},
		Launch: func(string) error { return nil }, Stop: func() {},
		AutoEnabled: func() bool { return false }, CheckInterval: 15 * time.Millisecond,
	})
	m2.StartAuto()
	deadline = time.Now().Add(2 * time.Second)
	for src2.latestCalls() < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	cancel2()
	if got := src2.latestCalls(); got != 1 {
		t.Fatalf("with auto-update off, expected only the startup forced-update check, got %d calls", got)
	}
	if st := m2.Status(); st.State != StateIdle || st.Required {
		t.Fatalf("with auto-update off and no min_version, status must stay idle: %+v", st)
	}

	// 3. With auto-update off and a forced minimum version, the startup check still enforces it.
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	forcedRel, forcedFiles := releaseWithPolicy("1.0.0", "1.0.0", false)
	src3 := &fakeSource{release: forcedRel, files: forcedFiles}
	dir3 := filepath.Join(t.TempDir(), "data")
	_ = os.Mkdir(dir3, 0o700)
	m3 := NewManager(ctx3, Config{
		DataDir: dir3, Current: "0.1.0-preview.20261129192033", Channel: windowsChannel,
		Source: src3, Platform: &fakePlatform{},
		Launch: func(string) error { return nil }, Stop: func() {},
		AutoEnabled: func() bool { return false }, CheckInterval: time.Hour,
	})
	m3.StartAuto()
	st := waitState(t, m3, StateAvailable)
	if !st.Required || st.MinVersion != "1.0.0" || st.Latest == nil || st.Latest.Version != "1.0.0" {
		t.Fatalf("forced update must still apply when auto-update is off: %+v", st)
	}
}

func TestFinalCopiesAreNeverOfferedAPreRelease(t *testing.T) {
	list := []Release{
		{Tag: "v1.1.0-rc.1", Prerelease: true},
		{Tag: "v1.2.0-beta.1", Prerelease: false},
		{Tag: "v1.0.0"},
		{Tag: "v0.1.0-preview.20261129192033", Prerelease: true},
	}
	if got := newest(list, false); got == nil || got.Tag != "v1.0.0" {
		t.Fatalf("final-only newest = %+v, want v1.0.0", got)
	}
	if got := newest(list, true); got == nil || got.Tag != "v1.2.0-beta.1" {
		t.Fatalf("newest including pre-releases = %+v, want v1.2.0-beta.1", got)
	}
	if got := newest([]Release{{Tag: "v1.1.0-rc.1", Prerelease: true}}, false); got != nil {
		t.Fatalf("with only a pre-release, a final copy is offered nothing, got %+v", got)
	}

	// The pre-release publishes a minimum version that would lock out 1.0.0.
	rcPolicy := []byte(`{"min_version":"1.1.0-rc.1"}`)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			fmt.Fprintf(w, `[
				{"tag_name":"v1.1.0-rc.1","prerelease":true,"html_url":"https://github.com/gehariharan/wasync/releases/tag/v1.1.0-rc.1","assets":[{"name":"wasync_1.1.0-rc.1_windows_amd64-setup.exe","browser_download_url":"%[1]s/rc.exe","size":10},{"name":"update-policy.json","browser_download_url":"%[1]s/rc-policy","size":%[2]d,"digest":"sha256:%[3]s"}]},
				{"tag_name":"v1.0.0","prerelease":false,"html_url":"https://github.com/gehariharan/wasync/releases/tag/v1.0.0","assets":[{"name":"wasync_1.0.0_windows_amd64-setup.exe","browser_download_url":"%[1]s/final.exe","size":20}]}
			]`, srv.URL, len(rcPolicy), sha(rcPolicy))
		case "/rc-policy":
			w.Write(rcPolicy)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for _, tc := range []struct {
		current, state, latest string
		required               bool
	}{
		{"1.0.0", StateCurrent, "1.0.0", false},
		{"0.1.0-preview.20261129192033", StateAvailable, "1.1.0-rc.1", true},
	} {
		dir := filepath.Join(t.TempDir(), "data")
		_ = os.Mkdir(dir, 0o700)
		m := NewManager(context.Background(), Config{
			DataDir: dir, Current: tc.current, Channel: windowsChannel,
			Source: GitHub{ListURL: srv.URL + "/releases"}, Platform: &fakePlatform{},
			Launch: func(string) error { return nil }, Stop: func() {},
		})
		s := m.Check(context.Background())
		if s.State != tc.state || s.Latest == nil || s.Latest.Version != tc.latest || s.Required != tc.required {
			t.Errorf("%s checking beside a newer pre-release: %+v", tc.current, s)
		}
	}
}

func TestPolicyWithNeitherChecksumsNorDigestIsRefused(t *testing.T) {
	policy := []byte(`{"min_version":"1.0.0"}`)
	rel := Release{Tag: "v1.0.0", Assets: []Asset{{Name: PolicyAsset, URL: "https://github.com/dl/policy", Size: int64(len(policy))}}}
	src := &fakeSource{files: map[string][]byte{"https://github.com/dl/policy": policy}}
	if p, err := fetchPolicy(context.Background(), src, rel); err == nil {
		t.Fatalf("an unverifiable policy must be refused, got %+v", p)
	}
	rel.Assets[0].Digest = "sha256:" + sha(policy)
	if p, err := fetchPolicy(context.Background(), src, rel); err != nil || p.MinVersion != "1.0.0" {
		t.Fatalf("a policy matching GitHub's digest: %+v %v", p, err)
	}
	rel.Assets[0].Digest = "sha256:" + sha([]byte("other"))
	if _, err := fetchPolicy(context.Background(), src, rel); err == nil {
		t.Fatal("a policy not matching GitHub's digest must be refused")
	}
}

// fakeClock is a wall clock a test moves by hand, as time asleep would.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func waitCalls(t *testing.T, src *fakeSource, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for src.latestCalls() < want {
		if time.Now().After(deadline) {
			t.Fatalf("got %d checks, want %d", src.latestCalls(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAutoCheckFollowsTheWallClockAndRetriesFailures(t *testing.T) {
	old := autoPollInterval
	autoPollInterval = 5 * time.Millisecond
	t.Cleanup(func() { autoPollInterval = old })

	rel := &Release{Tag: "v1.0.0", PageURL: "https://github.com/gehariharan/wasync/releases/tag/v1.0.0"}
	clock := &fakeClock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &fakeSource{release: rel}
	dir := filepath.Join(t.TempDir(), "data")
	_ = os.Mkdir(dir, 0o700)
	m := NewManager(ctx, Config{
		DataDir: dir, Current: "0.9.0", Channel: windowsChannel,
		Source: src, Platform: &fakePlatform{}, Now: clock.Now,
		AutoEnabled: func() bool { return true }, CheckInterval: 24 * time.Hour,
	})
	m.StartAuto()
	waitCalls(t, src, 1)
	time.Sleep(50 * time.Millisecond)
	if got := src.latestCalls(); got != 1 {
		t.Fatalf("no check is due before a day has passed on the wall clock, got %d checks", got)
	}

	// A night asleep moves the wall clock a day on while little time passes here.
	src.mu.Lock()
	src.err = errors.New("offline")
	src.mu.Unlock()
	clock.advance(25 * time.Hour)
	waitCalls(t, src, 2)

	// The failed check is retried soon, without waiting another day.
	src.mu.Lock()
	src.err = nil
	src.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for st := m.Status(); st.CheckedAt == nil || !st.CheckedAt.Equal(clock.Now()); st = m.Status() {
		if time.Now().After(deadline) {
			t.Fatalf("the failed check was not retried: %+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}
	n := src.latestCalls()
	time.Sleep(50 * time.Millisecond)
	if got := src.latestCalls(); got != n {
		t.Fatalf("after a successful retry no check is due for a day, got %d checks after %d", got, n)
	}
}

func TestRequiredUpdateCheckIsRetriedUntilItSucceedsWhenAutoChecksAreOff(t *testing.T) {
	old := autoPollInterval
	autoPollInterval = 5 * time.Millisecond
	t.Cleanup(func() { autoPollInterval = old })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	forcedRel, forcedFiles := releaseWithPolicy("1.0.0", "1.0.0", false)
	src := &fakeSource{release: forcedRel, files: forcedFiles, err: errors.New("network is not up yet")}
	dir := filepath.Join(t.TempDir(), "data")
	_ = os.Mkdir(dir, 0o700)
	m := NewManager(ctx, Config{
		DataDir: dir, Current: "0.9.0", Channel: windowsChannel,
		Source: src, Platform: &fakePlatform{},
		Launch: func(string) error { return nil }, Stop: func() {},
		AutoEnabled: func() bool { return false }, CheckInterval: 24 * time.Hour,
	})
	m.StartAuto()
	waitCalls(t, src, 2)
	src.mu.Lock()
	src.err = nil
	src.mu.Unlock()
	st := waitState(t, m, StateAvailable)
	if !st.Required || st.MinVersion != "1.0.0" {
		t.Fatalf("a required update found on a retry must apply: %+v", st)
	}
	n := src.latestCalls()
	time.Sleep(50 * time.Millisecond)
	if got := src.latestCalls(); got != n {
		t.Fatalf("with automatic checks off, nothing more is checked after a success, got %d after %d", got, n)
	}
}

func TestTurningAutoChecksOnChecksSoonAfterARequiredOnlyCheck(t *testing.T) {
	old := autoPollInterval
	autoPollInterval = 5 * time.Millisecond
	t.Cleanup(func() { autoPollInterval = old })

	rel := &Release{
		Tag:     "v1.0.1",
		PageURL: "https://github.com/gehariharan/wasync/releases/tag/v1.0.1",
		Assets:  []Asset{{Name: "wasync_1.0.1_windows_amd64-setup.exe", URL: "https://github.com/dl/setup.exe", Size: 10}},
	}
	clock := &fakeClock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	var autoOn sync.Mutex
	enabled := false
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &fakeSource{release: rel}
	dir := filepath.Join(t.TempDir(), "data")
	_ = os.Mkdir(dir, 0o700)
	m := NewManager(ctx, Config{
		DataDir: dir, Current: "1.0.0", Channel: windowsChannel,
		Source: src, Platform: &fakePlatform{}, Now: clock.Now,
		Launch: func(string) error { return nil }, Stop: func() {},
		AutoEnabled:   func() bool { autoOn.Lock(); defer autoOn.Unlock(); return enabled },
		CheckInterval: 24 * time.Hour,
	})
	m.StartAuto()
	waitCalls(t, src, 1)
	time.Sleep(50 * time.Millisecond)
	if st := m.Status(); src.latestCalls() != 1 || st.State != StateIdle {
		t.Fatalf("with automatic checks off, only the required-update check runs and shows nothing: %d checks, %+v", src.latestCalls(), st)
	}

	clock.advance(5 * time.Minute)
	autoOn.Lock()
	enabled = true
	autoOn.Unlock()
	st := waitState(t, m, StateAvailable)
	if st.Latest == nil || st.Latest.Version != "1.0.1" || !st.CanInstall {
		t.Fatalf("turning automatic checks on must surface the update without waiting a day: %+v", st)
	}
}
