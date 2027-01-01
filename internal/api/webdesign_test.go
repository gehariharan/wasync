package api

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The web app's look lives in two shared stylesheets. These tests keep it
// there: a page that brings its own <style> block or style attribute fails,
// and so does any template source that would.

var inlineStyle = regexp.MustCompile(`(?i)<style[\s>]|\sstyle\s*=`)

func TestNoTemplateCarriesItsOwnStyles(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(body), "\n") {
			if strings.HasPrefix(line, "var initialsSVG = ") { // a picture, not a page: it carries its own two colours
				continue
			}
			if loc := inlineStyle.FindStringIndex(line); loc != nil {
				t.Errorf("%s:%d has an inline style; add a class to webassets/components.css instead: %.120s", f, i+1, line[loc[0]:])
			}
		}
	}
}

func TestEveryPageUsesTheSharedStylesheetsAndNoInlineStyles(t *testing.T) {
	f := setupAccess(t)
	c := newPageClient(t, f)
	_, signedOut, signedOutHd := c.get("/ui/chats")
	c.get(linkPath(t, f))
	pages := map[string]string{"signed out": signedOut}
	headers := map[string]string{"signed out": signedOutHd.Get("Content-Security-Policy")}
	for _, path := range []string{"/ui/approvals", "/ui/chats", "/ui/chats/pick", "/ui/chats/new", "/ui/sent", "/ui/agents", "/ui/settings", "/ui/home", "/ui/setup/link", "/ui/setup/chats", "/ui/setup/running", "/ui/setup/agent", "/ui/agents/connect", "/ui/settings/remove"} {
		code, page, hd := c.get(path)
		if code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
		pages[path], headers[path] = page, hd.Get("Content-Security-Policy")
	}
	for path, page := range pages {
		if loc := inlineStyle.FindStringIndex(page); loc != nil {
			t.Errorf("%s has an inline style: %.120s", path, page[loc[0]:])
		}
		for _, want := range []string{`<link rel="stylesheet" href="/ui/tokens.css?v=` + tokensCSSVersion + `">`, `<link rel="stylesheet" href="/ui/components.css?v=` + componentsCSSVersion + `">`} {
			if !strings.Contains(page, want) {
				t.Errorf("%s does not link %s", path, want)
			}
		}
		csp := headers[path]
		if !strings.Contains(csp, "style-src 'self'") || !strings.Contains(csp, "font-src 'self'") || strings.Contains(csp, "unsafe-inline") {
			t.Errorf("%s: the content policy must allow only Watsagent's own styles and font: %q", path, csp)
		}
	}
}

// Choose chats fits the window, so its own list scrolls and Back, Next and
// Done stay in view; the other pages scroll as a whole.
func TestOnlyChooseChatsFitsTheWindow(t *testing.T) {
	f := setupAccess(t)
	c := newPageClient(t, f)
	c.get(linkPath(t, f))
	fitBody := regexp.MustCompile(`<body class="[^"]*\bfit\b`)
	for _, path := range []string{"/ui/approvals", "/ui/chats", "/ui/chats/pick", "/ui/sent", "/ui/agents", "/ui/settings", "/ui/setup/link", "/ui/setup/chats", "/ui/setup/running", "/ui/setup/agent"} {
		_, page, _ := c.get(path)
		want := path == "/ui/chats/pick" || path == "/ui/setup/chats"
		if got := fitBody.MatchString(page) && strings.Contains(page, `class="page fit">`); got != want {
			t.Errorf("%s: fits the window %v, want %v", path, got, want)
		}
		if want && !strings.Contains(page, `class="pick-form"`) {
			t.Errorf("%s: the chats form lacks the class the fitted layout uses", path)
		}
	}
}

// Every setup step has one plain button that goes on.
func TestEverySetupStepSaysHowToContinue(t *testing.T) {
	f := setupAccess(t)
	c := newPageClient(t, f)
	c.get(linkPath(t, f))
	for path, want := range map[string]string{
		"/ui/setup/link":    ">Continue</",
		"/ui/setup/chats":   ">Continue</",
		"/ui/setup/running": ">Continue</",
		"/ui/setup/agent":   ">Skip for now</",
	} {
		if _, page, _ := c.get(path); !strings.Contains(page, want) {
			t.Errorf("%s does not say %q", path, want)
		}
	}
}

func TestTheSidebarMarksTheCurrentPageAndCountsWaitingRequests(t *testing.T) {
	f := setupAccess(t)
	c := newPageClient(t, f)
	_, signedOut, _ := c.get("/ui/chats")
	if strings.Contains(signedOut, `class="side"`) {
		t.Fatal("the signed-out page shows the app's navigation")
	}
	c.get(linkPath(t, f))
	for path, item := range map[string]string{"/ui/chats": "Chats", "/ui/chats/pick": "Chats", "/ui/sent": "Approvals", "/ui/agents/view?a=jit": "Agents", "/ui/agents": "Agents", "/ui/agents/connect": "Agents", "/ui/approvals": "Approvals", "/ui/settings": "Settings", "/ui/settings/remove": "Settings"} {
		_, page, _ := c.get(path)
		current := regexp.MustCompile(`<a class="side-i" href="[^"]+" aria-current="page"><svg.*</svg>(\w+)`).FindAllStringSubmatch(page, -1)
		if len(current) != 1 || current[0][1] != item {
			t.Fatalf("%s: current sidebar item %q, want only %q", path, current, item)
		}
		// Sent is a tab beside Approvals and a row under Agents, not a place of its own.
		if strings.Contains(page, `<a class="side-i" href="/ui/sent"`) {
			t.Fatalf("%s: Sent is back in the sidebar", path)
		}
		for _, link := range []string{"/ui/chats", "/ui/agents", "/ui/approvals", "/ui/settings"} {
			if !strings.Contains(page, `<a class="side-i" href="`+link+`"`) {
				t.Fatalf("%s: the sidebar does not reach %s", path, link)
			}
		}
	}
	for _, path := range []string{"/ui/agents", "/ui/approvals"} {
		if _, page, _ := c.get(path); !strings.Contains(page, `href="/ui/sent`) {
			t.Fatalf("%s does not reach Sent:\n%s", path, page)
		}
	}
	if _, page, _ := c.get("/ui/chats"); strings.Contains(page, `class="badge"`) {
		t.Fatal("a badge shows with nothing waiting")
	}
	f.askSend(t, familyChat, "synthetic message waiting for approval")
	_, page, _ := c.get("/ui/chats")
	if !strings.Contains(page, `<span class="badge" data-key="waiting"><span class="sr-only">, </span>1<span class="sr-only"> waiting</span></span>`) || !strings.Contains(page, "1 message needs your OK") {
		t.Fatalf("the sidebar and the list do not count the waiting request:\n%s", page)
	}
}

func TestTheDesignSystemFilesNeedNoSession(t *testing.T) {
	f := setupAccess(t)
	c := newPageClient(t, f)
	for path, kind := range map[string]string{
		"/ui/tokens.css":        "text/css; charset=utf-8",
		"/ui/components.css":    "text/css; charset=utf-8",
		"/ui/inter.woff2":       "font/woff2",
		"/ui/inter-license.txt": "text/plain; charset=utf-8",
	} {
		code, body, hd := c.get(path)
		if code != 200 || hd.Get("Content-Type") != kind || len(body) == 0 || hd.Get("Set-Cookie") != "" || hd.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: %d %q %d bytes", path, code, hd.Get("Content-Type"), len(body))
		}
	}
	_, tokens, _ := c.get("/ui/tokens.css")
	// The font URL is relative to /ui/tokens.css, so it resolves to the /ui/inter.woff2 served above.
	if !strings.Contains(tokens, `url("inter.woff2")`) || !strings.Contains(tokens, "--leaf: #128254") {
		t.Fatal("tokens.css lost the bundled typeface or the brand colour")
	}
	if _, license, _ := c.get("/ui/inter-license.txt"); !strings.Contains(license, "SIL Open Font License") {
		t.Fatal("the typeface ships without its licence")
	}
}
