package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/gehariharan/wasync/internal/humancheck"
	"github.com/gehariharan/wasync/internal/prefs"
	"github.com/gehariharan/wasync/internal/query"
	"github.com/gehariharan/wasync/internal/update"
)

// fakeUpdater stands in for internal/update.Manager.
type fakeUpdater struct {
	mu     sync.Mutex
	status update.Status
	checks int
	starts int
}

func (f *fakeUpdater) Status() update.Status { f.mu.Lock(); defer f.mu.Unlock(); return f.status }
func (f *fakeUpdater) Check(context.Context) update.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks++
	return f.status
}
func (f *fakeUpdater) Start(version string) (update.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.status.Latest == nil || version != f.status.Latest.Version {
		return f.status, update.ErrNotReady
	}
	f.starts++
	f.status.State, f.status.CanInstall, f.status.Progress = update.StateDownloading, false, &update.Progress{Done: 25, Total: 100}
	return f.status, nil
}
func (f *fakeUpdater) counts() (checks, starts int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checks, f.starts
}

func availableUpdate() update.Status {
	return update.Status{Current: "0.1.0-preview.1", State: update.StateAvailable, CanInstall: true,
		Channel: update.Channel{Kind: update.KindMacApp, OneClick: true},
		Latest:  &update.Latest{Version: "0.1.0-preview.2", Page: "https://github.com/gehariharan/wasync/releases/tag/v0.1.0-preview.2"}}
}

type updateFixture struct {
	accessFixture
	updater *fakeUpdater
	stub    *promptStub
	page    *pageClient
	csrf    string
}

func newUpdateFixture(t *testing.T, withPrompt bool, status update.Status) updateFixture {
	t.Helper()
	f := updateFixture{updater: &fakeUpdater{status: status}, stub: &promptStub{}}
	var gate *humancheck.Gate
	if withPrompt {
		gate = humancheck.NewGate(f.stub)
	}
	f.accessFixture = setupAccessOwner(t, gate, func(o *Owner) { o.Update = f.updater })
	f.page = newPageClient(t, f.accessFixture)
	f.page.get(linkPath(t, f.accessFixture))
	_, setup, _ := f.page.get("/ui/settings")
	f.csrf = csrfOf(t, setup)
	return f
}

// postJSON is what a page script sends: the form token in a header.
func (f updateFixture) postJSON(t *testing.T, path, csrf string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("POST", f.page.base+path, nil)
	req.Header.Set("Origin", f.page.origin())
	if csrf != "" {
		req.Header.Set("X-Wasync-CSRF", csrf)
	}
	code, body, _ := f.page.do(req)
	var out map[string]any
	_ = json.Unmarshal([]byte(body), &out)
	return code, out
}

func TestUpdatesNeedTheOwnersBrowserSession(t *testing.T) {
	f := newUpdateFixture(t, true, availableUpdate())
	f.stub.set(true)
	for _, token := range []string{f.jit, f.approver, ""} {
		if code, _ := f.do(t, "GET", updateProgressPath, token, nil); code != http.StatusUnauthorized {
			t.Errorf("GET %s with an agent or owner token and no session: %d", updateProgressPath, code)
		}
		for _, path := range []string{updateCheckPath, updateStartPath} {
			if code, _ := f.do(t, "POST", path, token, nil); code != http.StatusUnauthorized {
				t.Errorf("POST %s with an agent or owner token and no session: %d", path, code)
			}
		}
	}
	if code, _ := f.signed(t, "POST", updateStartPath, f.approver, nil); code != http.StatusUnauthorized {
		t.Errorf("a signed owner request is not a browser session: %d", code)
	}
	if checks, starts := f.updater.counts(); checks != 0 || starts != 0 {
		t.Fatalf("checked %d, started %d without a session", checks, starts)
	}
	if got := f.stub.seen(); len(got) != 0 {
		t.Fatalf("prompted without a session: %v", got)
	}
}

func TestUpdateRoutesNeedTheFormToken(t *testing.T) {
	f := newUpdateFixture(t, true, availableUpdate())
	f.stub.set(true)
	for _, path := range []string{updateCheckPath, updateStartPath} {
		if code, _ := f.postJSON(t, path, ""); code != http.StatusForbidden {
			t.Errorf("%s without the token: %d", path, code)
		}
		if code, _ := f.postJSON(t, path, "wrong"); code != http.StatusForbidden {
			t.Errorf("%s with a wrong token: %d", path, code)
		}
	}
	if checks, starts := f.updater.counts(); checks != 0 || starts != 0 {
		t.Fatalf("checked %d, started %d without the token", checks, starts)
	}
	req, _ := http.NewRequest("POST", f.page.base+updateStartPath, nil)
	req.Header.Set("Origin", "http://evil.example")
	req.Header.Set("X-Wasync-CSRF", f.csrf)
	if code, _, _ := f.page.do(req); code != http.StatusForbidden {
		t.Errorf("a foreign origin: %d", code)
	}
}

func TestUpdateProgressCheckAndResult(t *testing.T) {
	status := availableUpdate()
	status.LastResult = &update.Result{From: "0.1.0-preview.0", To: "0.1.0-preview.1", OK: true}
	f := newUpdateFixture(t, true, status)
	code, body, _ := f.page.get(updateProgressPath)
	var got update.Status
	if code != 200 || json.Unmarshal([]byte(body), &got) != nil || got.State != update.StateAvailable || !got.CanInstall || got.Latest.Version != "0.1.0-preview.2" || got.LastResult == nil || got.LastResult.To != "0.1.0-preview.1" {
		t.Fatalf("progress: %d %s", code, body)
	}
	if code, out := f.postJSON(t, updateCheckPath, f.csrf); code != 200 || out["state"] != update.StateAvailable {
		t.Fatalf("check: %d %v", code, out)
	}
	if checks, _ := f.updater.counts(); checks != 1 {
		t.Fatalf("checks %d", checks)
	}
}

func TestStartingAnUpdateAsksThePersonFirst(t *testing.T) {
	f := newUpdateFixture(t, true, availableUpdate())
	code, out := f.postJSON(t, updateStartPath, f.csrf)
	if code != http.StatusForbidden {
		t.Fatalf("declined: %d %v", code, out)
	}
	if _, starts := f.updater.counts(); starts != 0 {
		t.Fatal("a declined prompt must not start the update")
	}
	prompts := f.stub.seen()
	if len(prompts) != 1 || !strings.Contains(prompts[0], "from 0.1.0-preview.1 to 0.1.0-preview.2") {
		t.Fatalf("prompts %v", prompts)
	}
	f.stub.set(true)
	if code, out = f.postJSON(t, updateStartPath, f.csrf); code != http.StatusAccepted || out["state"] != update.StateDownloading {
		t.Fatalf("confirmed: %d %v", code, out)
	}
	if _, starts := f.updater.counts(); starts != 1 {
		t.Fatalf("starts %d", starts)
	}
	// Nothing to install now, so nobody is asked again.
	if code, _ = f.postJSON(t, updateStartPath, f.csrf); code != http.StatusConflict {
		t.Fatalf("second start: %d", code)
	}
	if len(f.stub.seen()) != 2 {
		t.Fatalf("prompts %v", f.stub.seen())
	}
}

func TestNoUpdateWithoutASystemPromptOrSomethingToInstall(t *testing.T) {
	f := newUpdateFixture(t, false, availableUpdate())
	if code, _ := f.postJSON(t, updateStartPath, f.csrf); code != http.StatusServiceUnavailable {
		t.Fatalf("no prompt on this computer: %d", code)
	}
	brew := update.Status{Current: "1.0.0", State: update.StateAvailable, Note: "Update it with brew.", Latest: &update.Latest{Version: "1.1.0"}}
	f = newUpdateFixture(t, true, brew)
	f.stub.set(true)
	if code, _ := f.postJSON(t, updateStartPath, f.csrf); code != http.StatusConflict {
		t.Fatalf("not one-click: %d", code)
	}
	if len(f.stub.seen()) != 0 {
		t.Fatal("nobody should be asked when there is nothing to install")
	}
	if _, starts := f.updater.counts(); starts != 0 {
		t.Fatal("started an update that cannot be installed")
	}
}

func TestSetupPageOffersTheUpdate(t *testing.T) {
	f := newUpdateFixture(t, true, availableUpdate())
	_, page, _ := f.page.get("/ui/settings")
	for _, want := range []string{`id="update"`, "Watsagent 0.1.0-preview.2 is available", "You have 0.1.0-preview.1.", `value="install"`, "Update and restart", "Waiting for the test prompt"} {
		if !strings.Contains(page, want) {
			t.Errorf("setup page lacks %q", want)
		}
	}
	if strings.Contains(page[strings.Index(page, `id="update"`):], "style=") {
		t.Error("the update notice must stay unstyled")
	}
	code, _, hdr := f.page.post(setupUpdatePath, url.Values{"csrf": {f.csrf}, "action": {"check"}})
	if code != http.StatusSeeOther || !strings.HasPrefix(hdr.Get("Location"), "/ui/settings") {
		t.Fatalf("check form: %d %v", code, hdr)
	}
	f.stub.set(true)
	code, _, hdr = f.page.post(setupUpdatePath, url.Values{"csrf": {f.csrf}, "action": {"install"}})
	if code != http.StatusSeeOther || hdr.Get("Location") != "/ui/settings?n=updstart" {
		t.Fatalf("install form: %d %v", code, hdr)
	}
	if checks, starts := f.updater.counts(); checks != 1 || starts != 1 {
		t.Fatalf("checks %d, starts %d", checks, starts)
	}
	_, page, _ = f.page.get("/ui/settings")
	if !strings.Contains(page, "Downloading Watsagent 0.1.0-preview.2 (25%)") || !strings.Contains(page, `http-equiv="refresh"`) {
		t.Fatalf("an update under way must show and refresh:\n%s", page)
	}
}

func TestSetupPageWithoutAnUpdaterHasNoUpdateSection(t *testing.T) {
	f, c, _ := newSetupFixture(t, true)
	_ = f
	if _, page, _ := c.get("/ui/settings"); strings.Contains(page, `id="update"`) {
		t.Fatal("no updater, no update section")
	}
	if code, _, _ := c.get(updateProgressPath); code != http.StatusServiceUnavailable {
		t.Fatalf("progress without an updater: %d", code)
	}
}

func TestUpdateBannerShowsInstallButtonAndChannelInstructions(t *testing.T) {
	// One-click channel (Mac app / Windows Setup): banner has Install button that starts the update.
	oneClick := update.Status{
		Current: "0.1.0-preview.20261129192033", State: update.StateAvailable, CanInstall: true,
		Channel: update.Channel{Kind: update.KindMacApp, OneClick: true},
		Latest:  &update.Latest{Version: "1.0.0", Page: "https://github.com/gehariharan/wasync/releases/tag/v1.0.0"},
	}
	f := newUpdateFixture(t, true, oneClick)
	_, chatsPage, _ := f.page.get("/ui/chats")
	for _, want := range []string{"Version 1.0.0 is ready", `action="/ui/setup/update"`, `value="install"`, ">Update<"} {
		if !strings.Contains(chatsPage, want) {
			t.Errorf("one-click banner on /ui/chats lacks %q:\n%s", want, chatsPage)
		}
	}
	f.stub.set(true)
	code, _, hdr := f.page.post(setupUpdatePath, url.Values{"csrf": {csrfOf(t, chatsPage)}, "action": {"install"}})
	if code != http.StatusSeeOther || hdr.Get("Location") != "/ui/settings?n=updstart" {
		t.Fatalf("banner install post: %d %v", code, hdr)
	}
	if _, starts := f.updater.counts(); starts != 1 {
		t.Fatalf("banner install did not start update: starts=%d", starts)
	}

	// Other channels lead to Settings, which has the right one-line instruction; neither has an Install button.
	for _, tc := range []struct {
		name string
		host update.Host
		want string
	}{
		{"mac homebrew", update.Host{GOOS: "darwin", Version: "0.1.0-preview.20261129192033", Exe: "/opt/homebrew/bin/watsagent"}, "brew upgrade --cask gehariharan/tap/watsagent"},
		{"linux homebrew", update.Host{GOOS: "linux", Version: "0.1.0-preview.20261129192033", Exe: "/home/linuxbrew/.linuxbrew/Cellar/watsagent/0.1.0/bin/watsagent"}, "brew upgrade gehariharan/tap/watsagent"},
		{"linux archive", update.Host{GOOS: "linux", Version: "0.1.0-preview.20261129192033", Exe: "/usr/local/bin/watsagent"}, "install.sh"},
		{"microsoft store", update.Host{GOOS: "windows", GOARCH: "amd64", Distribution: "msix", Version: "0.1.0-preview.20261129192033", Exe: `C:\Program Files\WindowsApps\wasync\wasync.exe`}, "Microsoft Store"},
	} {
		ch := update.Detect(tc.host)
		st := update.Status{
			Current: tc.host.Version, State: update.StateAvailable, CanInstall: false,
			Channel: ch, Note: ch.Note,
			Latest: &update.Latest{Version: "1.0.0", Page: "https://github.com/gehariharan/wasync/releases/tag/v1.0.0"},
		}
		fx := newUpdateFixture(t, true, st)
		_, page, _ := fx.page.get("/ui/chats")
		if !strings.Contains(page, "Version 1.0.0 is ready") || !strings.Contains(page, `<a href="/ui/settings#update">See how</a>`) {
			t.Errorf("%s banner missing version or the way to the instruction:\n%s", tc.name, page)
		}
		_, settings, _ := fx.page.get("/ui/settings")
		if !strings.Contains(settings, tc.want) {
			t.Errorf("%s: Settings lacks the instruction %q:\n%s", tc.name, tc.want, settings)
		}
		if strings.Contains(page, `value="install"`) || strings.Contains(settings, `value="install"`) {
			t.Errorf("%s banner must not offer one-click Install button", tc.name)
		}
	}
}

func TestSettingsAutoUpdateSwitchPersistsChoice(t *testing.T) {
	f := newUpdateFixture(t, true, availableUpdate())
	_, page, _ := f.page.get("/ui/settings")
	if !strings.Contains(page, `id="autoupdate-label"`) || !strings.Contains(page, `aria-checked="true" aria-labelledby="autoupdate-label"`) {
		t.Fatalf("settings should default auto-update switch to on:\n%s", page)
	}
	code, _, _ := f.page.post("/ui/settings", url.Values{"csrf": {f.csrf}, "action": {"autoupdate"}, "on": {"false"}})
	if code != http.StatusSeeOther {
		t.Fatalf("autoupdate off: %d", code)
	}
	if s, err := prefs.Open(f.dir).Get(); err != nil || s.AutoUpdateOn() {
		t.Fatalf("prefs after turning off: %+v %v", s, err)
	}
	_, page, _ = f.page.get("/ui/settings")
	if !strings.Contains(page, `aria-checked="false" aria-labelledby="autoupdate-label"`) {
		t.Fatalf("settings switch did not show off:\n%s", page)
	}
	code, _, _ = f.page.post("/ui/settings", url.Values{"csrf": {f.csrf}, "action": {"autoupdate"}, "on": {"true"}})
	if code != http.StatusSeeOther {
		t.Fatalf("autoupdate on: %d", code)
	}
	if s, err := prefs.Open(f.dir).Get(); err != nil || !s.AutoUpdateOn() {
		t.Fatalf("prefs after turning back on: %+v %v", s, err)
	}
}

func TestForcedUpdateBlocksAppAndReportsUpdateRequiredToAgents(t *testing.T) {
	forced := update.Status{
		Current: "0.1.0-preview.20261129192033", State: update.StateAvailable, CanInstall: true,
		MinVersion: "1.0.0", Required: true,
		Channel: update.Channel{Kind: update.KindMacApp, OneClick: true},
		Latest:  &update.Latest{Version: "1.0.0", Page: "https://github.com/gehariharan/wasync/releases/tag/v1.0.0"},
	}
	f := newUpdateFixture(t, true, forced)

	// Every normal UI page shows the blocking Update required screen without the app sidebar.
	for _, path := range []string{"/ui/chats", "/ui/home", "/ui/agents", "/ui/approvals", "/ui/settings"} {
		code, page, _ := f.page.get(path)
		if code != http.StatusOK {
			t.Fatalf("%s: status %d", path, code)
		}
		for _, want := range []string{"<h1>Update required</h1>", "Version 1.0.0 or newer is required", `value="install"`, "Install Watsagent 1.0.0"} {
			if !strings.Contains(page, want) {
				t.Errorf("%s blocking screen lacks %q", path, want)
			}
		}
		if strings.Contains(page, `class="side"`) {
			t.Errorf("%s blocking screen must not show the app sidebar", path)
		}
	}

	// Non-update UI POSTs are blocked with 426.
	if code, _, _ := f.page.post("/ui/settings", url.Values{"csrf": {f.csrf}, "action": {"autoupdate"}, "on": {"false"}}); code != http.StatusUpgradeRequired {
		t.Fatalf("blocked UI POST status %d, want 426", code)
	}

	// Clicking Install on the blocking screen still works and refreshes showing download progress.
	f.stub.set(true)
	code, _, hdr := f.page.post(setupUpdatePath, url.Values{"csrf": {f.csrf}, "action": {"install"}})
	if code != http.StatusSeeOther || hdr.Get("Location") != "/ui/settings?n=updstart" {
		t.Fatalf("forced install post: %d %v", code, hdr)
	}
	_, progressPage, _ := f.page.get("/ui/settings?n=updstart")
	if !strings.Contains(progressPage, "<h1>Update required</h1>") || !strings.Contains(progressPage, "Downloading Watsagent 1.0.0 (25%)") || !strings.Contains(progressPage, `http-equiv="refresh"`) {
		t.Fatalf("blocking screen during download:\n%s", progressPage)
	}

	// /api/v1/version stays 200 with update_required=true so watsagent-axi does not fall back to offline query.
	code, body := f.do(t, "GET", "/api/v1/version", "", nil)
	var verEnv struct {
		Data query.VersionInfo `json:"data"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &verEnv) != nil || !verEnv.Data.UpdateRequired || verEnv.Data.MinVersion != "1.0.0" {
		t.Fatalf("/api/v1/version: %d %s", code, body)
	}

	// Agent /api/v1 endpoints report 426 update_required.
	for _, req := range []struct{ method, path string }{
		{"GET", "/api/v1/chats"},
		{"GET", "/api/v1/diagnostics"},
		{"POST", "/api/v1/messages"},
	} {
		code, body := f.do(t, req.method, req.path, f.jit, nil)
		var e query.V1Error
		if code != http.StatusUpgradeRequired || json.Unmarshal(body, &e) != nil || e.ErrorCode != query.CodeUpdateRequired || !strings.Contains(strings.ToLower(e.Error), "update required") {
			t.Fatalf("%s %s: %d %s", req.method, req.path, code, body)
		}
	}
}
