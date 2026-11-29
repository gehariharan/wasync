//go:build darwin || windows

// Command wasync-desktop is the wasync app: wasync's own local pages in a
// window of the system web view (WKWebView on macOS, WebView2 on Windows), and
// a menu-bar or tray icon to open them, see how wasync is doing, and quit.
// Closing the window leaves wasync running behind the icon. Only one copy runs
// for each person; opening the app again shows its window.
//
// The app starts `wasync setup --app` beside it (see internal/desktop), or
// shows the pages of a wasync already running for the data directory, such
// as one started in a terminal.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/gehariharan/wasync/internal/brand"
	"github.com/gehariharan/wasync/internal/buildinfo"
	"github.com/gehariharan/wasync/internal/cli"
	"github.com/gehariharan/wasync/internal/config"
	"github.com/gehariharan/wasync/internal/desktop"
	"github.com/gehariharan/wasync/internal/localfs"
	"github.com/gehariharan/wasync/internal/service"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed icons/tray-template.png
var trayTemplateIcon []byte

//go:embed icons/tray-template-attention.png
var trayTemplateAttentionIcon []byte

//go:embed icons/tray.png
var trayIcon []byte

//go:embed icons/tray-attention.png
var trayAttentionIcon []byte

// singleInstanceID names the app to the operating system so a second copy
// hands over to the first. It is per person, like the app itself.
const singleInstanceID = "com.gehariharan.wasync.app"

// stopWait is how long quitting waits for wasync to finish cleanly.
const stopWait = 20 * time.Second

// starting is what the window shows until wasync gives a page.
const starting = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Watsagent</title></head><body><p>Starting Watsagent…</p></body></html>`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Watsagent:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Default()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("wasync-desktop", flag.ContinueOnError)
	background := flags.Bool(service.BackgroundFlag[2:], false, "start in the menu bar or notification area only, as at login")
	flags.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "dedicated private data directory")
	flags.StringVar(&cfg.APIAddr, "api-addr", cfg.APIAddr, "local API loopback address for the Watsagent the app starts")
	wasync := flags.String("wasync", "", "the watsagent command to start (default: the one beside this app)")
	version := flags.Bool("version", false, "show installed build information")
	if err = flags.Parse(os.Args[1:]); err != nil {
		return err
	}
	if *version {
		fmt.Println(buildinfo.String())
		return nil
	}
	if cfg, err = cfg.Validate(); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if *wasync == "" {
		*wasync = besideApp(filepath.Dir(self))
	}
	cfg, logFile, err := openData(context.Background(), cfg)
	if err != nil {
		return err
	}
	logOut := &logSink{w: os.Stderr}
	if logFile != nil {
		defer logFile.Close()
		logOut.w = logFile
	}
	log := slog.New(slog.NewTextHandler(logOut, nil))
	log.Info("wasync app starting", "version", buildinfo.Version, "data_dir", cfg.DataDir, "background", *background)

	host := &desktop.Host{Wasync: *wasync, App: self, Config: cfg, Log: logOut, CLI: &cli.App{Out: io.Discard, Err: logOut}, Command: wasyncCommand}
	d := &desktopApp{host: host, log: log, logOut: logOut, held: logFile == nil, moved: make(chan struct{})}
	host.OnUpdate = func() {
		log.Info("wasync stopped to install an update; the update opens the app again")
		d.app.Quit()
	}
	host.OnRemove = func() {
		log.Info("wasync stopped because it is being removed; the app quits so it can be removed too")
		d.app.Quit()
	}
	return d.run(*background)
}

// openData moves the data out of the folder earlier versions used, as every
// wasync does before it opens anything there, and opens the app's log in the
// folder in use, starting with what the move did. While another wasync holds
// the old folder, which may be moving it, nothing is opened there and the log
// file is nil: this app then only reaches that wasync, or is a second copy
// that hands over to the first.
func openData(ctx context.Context, cfg config.Config) (config.Config, *os.File, error) {
	var report bytes.Buffer
	dir, held := cli.MoveData(ctx, cfg.DataDir, &report)
	cfg.DataDir = dir
	if held {
		return cfg, nil, nil
	}
	if err := localfs.EnsureDir(cfg.DataDir); err != nil {
		return cfg, nil, err
	}
	logFile, err := localfs.OpenFile(filepath.Join(cfg.DataDir, "desktop.log"))
	if err != nil {
		return cfg, nil, err
	}
	if _, err = logFile.Seek(0, io.SeekEnd); err == nil {
		_, err = logFile.Write(report.Bytes())
	}
	if err != nil {
		return cfg, nil, errors.Join(err, logFile.Close())
	}
	return cfg, logFile, nil
}

// heldWait bounds how long the app waits for another wasync to let go of
// the old data folder before it opens its log there.
const heldWait = 5 * time.Minute

// logSink is where the app logs: stderr until its log file is open.
type logSink struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func (s *logSink) use(w io.Writer) {
	s.mu.Lock()
	s.w = w
	s.mu.Unlock()
}

// openDataWhenFree opens the app's log once no other wasync holds the old
// data folder, moving the data first where that is still to do, as openData
// does. It gives up at until, returning no file.
func openDataWhenFree(ctx context.Context, cfg config.Config, until time.Time) (*os.File, error) {
	for {
		_, f, err := openData(ctx, cfg)
		if err != nil || f != nil || !time.Now().Before(until) {
			return f, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

type desktopApp struct {
	host   *desktop.Host
	log    *slog.Logger
	logOut *logSink
	// held is set when another wasync held the old data folder as the app
	// started, so its log is not open yet.
	held bool
	// moved is closed once the app has checked for the `wasync service
	// install` login item (see moveLoginItem); wasync is started only after.
	moved chan struct{}
	app   *application.App

	mu        sync.Mutex
	window    *application.WebviewWindow
	tray      *application.SystemTray
	attention *application.MenuItem
	status    *application.MenuItem
}

func (d *desktopApp) run(background bool) error {
	policy := application.ActivationPolicyRegular
	if background {
		policy = application.ActivationPolicyAccessory
	}
	d.app = application.New(application.Options{
		Name:        "Watsagent",
		Description: "Watsagent keeps the WhatsApp chats you choose on this computer for you and your AI agents.",
		// No Icon: the Dock and the app switcher then show the app's own
		// icon (wasync.icns, drawn on Apple's icon grid) at the same size as
		// other apps. An icon set while the app runs replaces it there, edge
		// to edge, so it looked bigger. Windows takes the window and taskbar
		// icon from the program's icon resource (ID 3).
		Logger: d.log,
		Mac: application.MacOptions{
			ActivationPolicy: policy,
			// Closing the window keeps wasync running behind the menu-bar icon.
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: singleInstanceID,
			OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
				// Opening the app again shows it; a second start at login does not.
				for _, arg := range data.Args[1:] {
					if arg == service.BackgroundFlag {
						return
					}
				}
				d.openWindow()
			},
		},
		// Links to other websites, sent by desktop.LinkScript, open in the browser.
		RawMessageHandler: func(_ application.Window, message string, origin *application.OriginInfo) {
			from := ""
			if origin != nil {
				from = origin.Origin
			}
			link, ok := desktop.ExternalLink(message, from)
			if !ok {
				return
			}
			if err := d.app.Browser.OpenURL(link); err != nil {
				d.log.Warn("opening a link in the browser", "error", err)
			}
		},
		OnShutdown: func() {
			if err := d.host.Stop(stopWait); err != nil {
				d.log.Warn("stopping wasync", "error", err)
			}
			d.log.Info("wasync app quit")
		},
	})
	d.trayIcon()
	d.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { d.openWindow() })
	d.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		if d.held {
			go d.openLog()
		}
		go d.moveLoginItem()
		go d.keepStatus()
		if background {
			go func() {
				<-d.moved
				if _, err := d.host.Ensure(context.Background()); err != nil {
					d.log.Warn("starting wasync", "error", err)
				}
			}()
			return
		}
		d.openWindow()
	})
	return d.app.Run()
}

// moveLoginItem moves the person from the `wasync service install` login
// item to the app's own when the old one starts wasync for the app's data
// directory, so only one of them starts wasync at login. The person chose to
// start at login already, so it asks nothing.
func (d *desktopApp) moveLoginItem() {
	defer close(d.moved)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := d.host.MoveLoginItem(ctx, service.System(), service.App(), d.log); err != nil {
		d.log.Warn("moving to the app's own login item", "error", err)
	}
}

// openLog opens the app's log once the wasync that held the old data folder
// as the app started lets go of it. Only the one copy of the app that runs
// does this.
func (d *desktopApp) openLog() {
	f, err := openDataWhenFree(context.Background(), d.host.Config, time.Now().Add(heldWait))
	if err != nil {
		d.log.Warn("opening the app's log", "error", err)
		return
	}
	if f == nil {
		d.log.Warn("another wasync still holds the data folder; the app logs here until it is opened again", "data_dir", d.host.DataDir())
		return
	}
	d.logOut.use(f)
	d.log.Info("wasync app log opened", "data_dir", d.host.DataDir())
}

// trayIcon adds the menu-bar (macOS) or notification-area (Windows) icon.
func (d *desktopApp) trayIcon() {
	tray := d.app.SystemTray.New()
	d.tray = tray
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(trayTemplateIcon)
	} else {
		tray.SetIcon(trayIcon)
	}
	tray.SetTooltip("Watsagent")
	menu := d.app.NewMenu()
	d.attention = menu.Add("").SetHidden(true)
	d.attention.OnClick(func(*application.Context) { d.openPage("connection") })
	menu.Add("Open Watsagent").OnClick(func(*application.Context) { d.openWindow() })
	d.status = menu.Add("Starting…").SetEnabled(false)
	menu.AddSeparator()
	menu.Add("Quit Watsagent").OnClick(func(*application.Context) { d.app.Quit() })
	tray.SetMenu(menu)
	if runtime.GOOS == "windows" {
		// A click opens the window; the menu is on the right button.
		tray.OnClick(d.openWindow)
	}
}

// keepStatus refreshes the tray icon, attention action and status line in the icon's menu.
func (d *desktopApp) keepStatus() {
	var last desktop.TrayState
	first := true
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		st := d.host.TrayState(ctx)
		cancel()
		if first || st != last {
			first = false
			prev := last
			last = st
			application.InvokeAsync(func() {
				d.status.SetLabel(st.Status)
				d.tray.SetTooltip(st.Tooltip)
				if st.Attention {
					d.attention.SetLabel(st.Action)
					d.attention.SetHidden(false)
				} else {
					d.attention.SetHidden(true)
				}
				if st.Attention != prev.Attention {
					if runtime.GOOS == "darwin" {
						if st.Attention {
							d.tray.SetTemplateIcon(trayTemplateAttentionIcon)
							d.tray.SetLabel("!")
						} else {
							d.tray.SetTemplateIcon(trayTemplateIcon)
							d.tray.SetLabel("")
						}
					} else {
						if st.Attention {
							d.tray.SetIcon(trayAttentionIcon)
						} else {
							d.tray.SetIcon(trayIcon)
						}
					}
				}
			})
		}
		time.Sleep(5 * time.Second)
	}
}

// openWindow shows the window, opening it on wasync's start page when it is
// not open yet. Each new window signs in with a fresh one-time link.
func (d *desktopApp) openWindow() {
	d.openPage("")
}

// openPage shows the window; when page is non-empty, even an already-open
// window navigates straight to that page (used by the attention menu item).
func (d *desktopApp) openPage(page string) {
	d.mu.Lock()
	if w := d.window; w != nil {
		d.mu.Unlock()
		showInDock(true)
		w.Show()
		w.Restore()
		w.Focus()
		if page != "" {
			go d.loadPage(w, page)
		}
		return
	}
	w := d.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:      "wasync",
		Title:     "Watsagent",
		Width:     1100,
		Height:    760,
		MinWidth:  720,
		MinHeight: 520,
		HTML:      starting,
		// Runs in every page the window loads (after each load on macOS, as
		// each page starts on Windows), so other websites open in the browser.
		JS:               desktop.LinkScript,
		BackgroundColour: application.NewRGB(255, 255, 255),
	})
	d.window = w
	d.mu.Unlock()
	// Closing the window frees its web view; wasync keeps running behind the icon.
	w.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
		d.mu.Lock()
		if d.window == w {
			d.window = nil
		}
		d.mu.Unlock()
		showInDock(false)
	})
	showInDock(true)
	w.Show()
	w.Focus()
	go d.loadPage(w, page)
}

// loadPage starts wasync if needed and opens page (or StartPage when empty) in w.
func (d *desktopApp) loadPage(w *application.WebviewWindow, page string) {
	<-d.moved
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var (
		link string
		err  error
	)
	if page == "" {
		link, err = d.host.StartLink(ctx)
	} else {
		link, err = d.host.Link(ctx, page)
	}
	if err != nil {
		d.log.Warn("opening wasync", "error", err)
		if !errors.Is(err, desktop.ErrStopped) {
			w.SetHTML(problemPage(err))
		}
		return
	}
	w.SetURL(link)
}

func problemPage(err error) string {
	return `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Watsagent</title></head><body><h1>Watsagent could not start</h1><p>` +
		html.EscapeString(err.Error()) + `</p><p>Close this window and open Watsagent again from its icon to try again.</p></body></html>`
}

// besideApp is the core command in dir: watsagent, or the older wasync when
// only that one is there.
func besideApp(dir string) string {
	path := filepath.Join(dir, wasyncName(brand.Command))
	if _, err := os.Stat(path); err != nil {
		legacy := filepath.Join(dir, wasyncName(brand.LegacyCommand))
		if _, err := os.Stat(legacy); err == nil {
			return legacy
		}
	}
	return path
}
