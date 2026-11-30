// Package cli launches the TUI and provides scriptable local commands.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/gehariharan/wasync/internal/brand"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gehariharan/wasync/internal/api"
	"github.com/gehariharan/wasync/internal/approval"
	"github.com/gehariharan/wasync/internal/buildinfo"
	"github.com/gehariharan/wasync/internal/config"
	"github.com/gehariharan/wasync/internal/humancheck"
	"github.com/gehariharan/wasync/internal/linkstate"
	"github.com/gehariharan/wasync/internal/localfs"
	"github.com/gehariharan/wasync/internal/notify"
	"github.com/gehariharan/wasync/internal/processlock"
	"github.com/gehariharan/wasync/internal/service"
	"github.com/gehariharan/wasync/internal/setup"
	"github.com/gehariharan/wasync/internal/storage"
	"github.com/gehariharan/wasync/internal/uninstall"
	"github.com/gehariharan/wasync/internal/update"
	"github.com/gehariharan/wasync/internal/webhook"
	"github.com/gehariharan/wasync/internal/whatsapp"
	"go.mau.fi/whatsmeow/types"
	"golang.org/x/term"
)

type Client interface {
	Close() error
	Paired() bool
	AccountJID() string
	Connect(context.Context) error
	Login(context.Context, io.Writer) error
	Logout(context.Context) error
	Groups(context.Context) ([]storage.Group, error)
	Observe(context.Context, time.Duration) error
	Observation() whatsapp.Observation
}
type App struct {
	Approve       func(int64, string) error
	Reject        func(int64, string) error
	MediaDownload whatsapp.MediaDownloader
	Sync          whatsapp.Syncer
	Operations    whatsapp.Operations
	Approvals     *approval.Queue
	In            io.Reader
	Out, Err      io.Writer
	Interactive   bool
	OpenClient    func(context.Context, string, *slog.Logger) (Client, error)
	// WebhookSender overrides the SSRF-guarded sender, for tests.
	WebhookSender *webhook.Sender
	// OpenTUI replaces the full-screen TUI that an interactive login
	// continues into, for tests.
	OpenTUI action
	// Getenv replaces os.Getenv where a command reads the environment the
	// user's agents will see (the wasync-axi credential location), for tests.
	Getenv func(string) string
	// Human makes approvals wait for the operating system's own confirmation
	// (Touch ID or password, Windows Hello). Nil, or a gate with no prompt on
	// this computer, leaves the typed confirmation in the terminal as the only check.
	Human *humancheck.Gate
	// Notify shows a desktop notification when something waits for the person.
	Notify func(title, text string)
	// OpenURL opens a link in the browser, for tests.
	OpenURL func(string) error
	// Service installs the start-at-login item; nil means this platform has none.
	Service service.Manager
	// AppService replaces the wasync app's own login item (service.App), for
	// tests. It is the item offered when the app started this wasync.
	AppService service.Manager
	// Executable replaces os.Executable when recording what the login item starts, for tests.
	Executable func() (string, error)
	// Setup is what the setup page shows while WhatsApp is linked.
	Setup *setup.State
	// Relink starts a fresh QR pairing after WhatsApp unlinked this device.
	Relink func(context.Context) bool
	// Reconnect retries the saved WhatsApp session without clearing it.
	Reconnect func(context.Context) error
	// NewLink returns a one-time link to a page of the running owner's local web page.
	NewLink func(page string) string
	// UpdateSource, UpdatePlatform and UpdateLaunch replace where updates come
	// from, how they are checked and installed, and how the installing helper
	// starts, for tests.
	UpdateSource   update.Source
	UpdatePlatform update.Platform
	UpdateLaunch   func(dataDir string) error
	// RemoveSystem replaces what the removal helper (remove-apply) does to the
	// computer, for tests.
	RemoveSystem *uninstall.System

	// runArgs are the arguments this command was started with, so an update
	// can start the same command again.
	runArgs []string
	// ownerRec is what this process has recorded about itself as the owner of
	// the data directory; ownerClient is its WhatsApp connection, nil offline.
	ownerRec    processlock.Owner
	ownerClient Client
}

func New() *App {
	return &App{Human: humancheck.NewGate(humancheck.System()), Notify: notify.Send, Service: service.System(), In: os.Stdin, Out: os.Stdout, Err: os.Stderr, Interactive: term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())), OpenClient: func(ctx context.Context, path string, log *slog.Logger) (Client, error) {
		return whatsapp.Open(ctx, path, log)
	}}
}

var usage = brand.DisplayName + strings.ReplaceAll(` — a private archive of the WhatsApp chats you choose

Usage: wasync [--data-dir PATH] [--timeout 3m] [--api-addr 127.0.0.1:8787] [--no-api] COMMAND

  tui [--offline]                            Full-screen group browser and capture (default)
  run                                        Start the TUI with capture
  serve [--offline]                          Headless capture and local API
  setup [--app]                              Link WhatsApp and choose chats in your browser, no terminal
  service install|restart|uninstall|status   Run Watsagent in the background and at login
  keychain [prune [--apply]]                 List or remove leftover Keychain items (macOS)
  login [--select=true|false] [--observe 30s]  Pair or reuse session, then open the TUI
  logout                                     Unlink device; preserve cached groups
  stop                                       Stop the Watsagent that is running (serve, TUI or run)
  groups list [--refresh] [--json]            List cached groups; optionally connect
  groups enable GROUP_ID|--all               Enable selected or all cached groups
  groups disable GROUP_ID|--all              Disable capture preference
  chats list|enable|disable                   Manage group and direct chat capture
  clean --chat CHAT_ID (--message-id ID|--all)  Request local cleanup; human CLI/TUI approval
  delete --chat CHAT_ID --scope SCOPE        Request WhatsApp deletion; human CLI/TUI approval
  sync [--wait 30s] [--history] [--chat ID]    Capture now, reusing any running owner
  actions list                               Requests waiting for you (interactive)
  actions approve REQUEST_ID                 Interactive typed approval, no --yes
  approvals                                  Open the approval page in your browser
  web                                        Open the web app (chats) in your browser
  tailnet allow|off|status                   Open the web app from your other computers via tailscale serve
  actions status REQUEST_ID                  Inspect a pending/completed request
  media policy --chat ID [--mode auto|manual|inherit]  Saved per-chat media setting
  media download --chat ID --message-id ID    One-time attachment download (live owner)
  send --to CHAT_ID [--text TEXT] [--file PATH --type image|video|document]
  reply --chat CHAT_ID --message-id ID --text TEXT [--mention USER_JID ...]
  react --chat CHAT_ID --message-id ID (--emoji EMOJI|--remove)
  edit --chat CHAT_ID --message-id ID --text TEXT
  status                                     Inspect local pairing state
  query [groups|chats|messages|search|status]       Read-only JSON queries for agents
  query [version|message|thread|changes|checkpoint|doctor]  More queries; --v1 envelope
  agents grant|list|revoke                   Scoped agent credentials; human, interactive
  webhooks add|list|remove|test|deadletter   HTTPS change notifications; human, interactive
  version                                    Show installed build information
  help [COMMAND [SUBCOMMAND]]                 Detailed command help, without connecting
  help --json                                Machine-readable command catalog for agents

Global flags (before COMMAND):
  --data-dir PATH          Dedicated private data directory
  --timeout 3m             Overall command timeout
  --api-addr HOST:PORT     Loopback API address (default 127.0.0.1:8787)
  --no-api                Disable the TUI API and command channel
  --download-media        Default automatic media downloads; per-chat policy overrides
  --pairing-full-history  Request fuller history on NEW pairing only (best effort)
  --version               Show installed build information

The TUI captures enabled groups and imports history when WhatsApp delivers it.
Non-interactive login and observation remain diagnostics and discard message bodies.
Global flags precede the command. Ctrl-C cancels network operations.
`, "wasync", brand.Command)

func (a *App) flags(name string) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(a.Err)
	f.Usage = func() { _ = a.writeHelp(f.Output(), name) }
	return f
}
func (a *App) Run(parent context.Context, args []string) (result error) {
	defer func() {
		if errors.Is(result, flag.ErrHelp) {
			result = nil
		}
	}()
	a.runArgs = append([]string(nil), args...)
	cfg, err := config.Default()
	if err != nil {
		return err
	}
	root := a.flags("wasync")
	showVersion := root.Bool("version", false, "show installed build information")
	root.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "dedicated private data directory")
	root.DurationVar(&cfg.Timeout, "timeout", cfg.Timeout, "overall command timeout, including selection and observation")
	root.StringVar(&cfg.APIAddr, "api-addr", cfg.APIAddr, "local API loopback address")
	root.BoolVar(&cfg.PairingFullHistory, "pairing-full-history", os.Getenv("WASYNC_PAIRING_FULL_HISTORY") == "1", "ask for fuller pairing-time history (best effort; new pairing only)")
	root.BoolVar(&cfg.DownloadMedia, "download-media", os.Getenv("WASYNC_DOWNLOAD_MEDIA") == "1", "download images/documents/video/audio/stickers from enabled chats (local plaintext; WhatsApp transfer limits apply)")
	root.BoolVar(&cfg.NoAPI, "no-api", false, "disable the API alongside the TUI")
	root.Usage = func() { fmt.Fprint(root.Output(), usage) }
	if err = a.parseFlags(root, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	args = root.Args()
	// A folder named by an earlier version means wherever the data is now.
	cfg.DataDir = config.Resolve(cfg.DataDir)
	if handled, helpErr := a.dispatchHelp(args); handled {
		return helpErr
	}
	// Agent credential management is file-based and never opens WhatsApp or
	// the archive.
	if len(args) > 0 && args[0] == "agents" {
		return a.runAgents(parent, cfg, args[1:])
	}
	// Webhook management is file-based too; delivery runs inside the owner.
	if len(args) > 0 && args[0] == "webhooks" {
		return a.runWebhooks(parent, cfg, args[1:])
	}
	// The tailnet opt-in is a file too; a running owner reads it on each request.
	if len(args) > 0 && args[0] == "tailnet" {
		return a.runTailnet(parent, cfg, args[1:])
	}
	if *showVersion {
		if len(args) != 0 {
			return fmt.Errorf("usage: " + brand.Command + " --version")
		}
		_, err := fmt.Fprintln(a.Out, buildinfo.String())
		return err
	}
	if len(args) > 0 && args[0] == "version" {
		if len(args) != 1 {
			return fmt.Errorf("usage: " + brand.Command + " version")
		}
		_, err := fmt.Fprintln(a.Out, buildinfo.String())
		return err
	}
	if len(args) == 0 {
		args = []string{"tui"}
	}
	cfg, err = cfg.Validate()
	if err != nil {
		return err
	}
	if args[0] == updateApplyCommand {
		return a.runUpdateApply(parent, cfg, args[1:])
	}
	if args[0] == removeApplyCommand {
		return a.runRemoveApply(parent, args[1:])
	}
	if args[0] == "actions" {
		return a.runActionStatus(parent, cfg, args[1:])
	}
	if args[0] == "access" {
		return fmt.Errorf("Watsagent access was removed: agents you connect use every chat you sync, so choose the chats to sync instead (watsagent chats enable, or the TUI)")
	}
	if args[0] == "approvals" {
		return a.runApprovals(parent, cfg, args[1:])
	}
	if args[0] == "web" {
		return a.runWeb(parent, cfg, args[1:])
	}
	if args[0] == "service" {
		return a.runService(parent, cfg, args[1:])
	}
	if args[0] == "keychain" {
		return a.runKeychain(cfg, args[1:])
	}
	if args[0] == "clean" || args[0] == "delete" {
		return a.runDestructiveRequest(parent, cfg, args)
	}
	if args[0] == "stop" {
		return a.runStop(parent, cfg, args[1:])
	}
	if args[0] == "sync" {
		return a.runSync(parent, cfg, args[1:])
	}
	if args[0] == "media" {
		return a.runMedia(parent, cfg, args[1:])
	}
	if args[0] == "send" {
		return a.runSend(parent, cfg, args[1:])
	}
	if args[0] == "reply" {
		return a.runReply(parent, cfg, args[1:])
	}
	if args[0] == "react" {
		return a.runReact(parent, cfg, args[1:])
	}
	if args[0] == "edit" {
		return a.runEdit(parent, cfg, args[1:])
	}
	if args[0] == "query" {
		ctx, cancel := context.WithTimeout(parent, cfg.Timeout)
		defer cancel()
		return a.runQuery(ctx, cfg, args[1:])
	}
	if !cfg.NoAPI {
		if err := api.ValidateAddr(cfg.APIAddr); err != nil {
			return err
		}
	}
	// Validate command shape before creating or modifying local files.
	action, err := a.parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if (args[0] == "tui" || args[0] == "run") && !a.Interactive {
		return fmt.Errorf("the TUI requires an interactive terminal; use watsagent help for scriptable commands")
	}
	if (args[0] == "serve" || args[0] == "setup") && cfg.NoAPI {
		return fmt.Errorf("%s requires the local API; remove --no-api", args[0])
	}
	cfg.DataDir, _ = MoveData(parent, cfg.DataDir, a.Err)
	if err = localfs.EnsureDir(cfg.DataDir); err != nil {
		return err
	}
	lock, err := acquireData(cfg.DataDir)
	if errors.Is(err, processlock.ErrBusy) {
		return a.throughOwner(parent, cfg, args)
	}
	if errors.Is(err, errDataMoved) {
		return a.Run(parent, a.runArgs)
	}
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, lock.Close()) }()
	// Say who holds the directory, so any other command can name and reach this one.
	a.ownerRec = processlock.Owner{Kind: args[0], PID: os.Getpid(), DataDir: cfg.DataDir, StartedAt: time.Now().UTC(), StartedBy: a.startedBy()}
	if err = processlock.WriteOwner(cfg.DataDir, a.ownerRec); err != nil {
		return err
	}
	defer processlock.RemoveOwner(cfg.DataDir, a.ownerRec.PID)
	ctx := parent
	// Login bounds only its pairing and discovery phase; the TUI it may
	// continue into runs until the user quits.
	if args[0] != "tui" && args[0] != "run" && args[0] != "serve" && args[0] != "setup" && args[0] != "login" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(parent, cfg.Timeout)
		defer cancel()
	}
	store, err := storage.Open(ctx, filepath.Join(cfg.DataDir, "archive.db"))
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, store.Close()) }()
	logOut := a.Err
	if args[0] == "login" && a.Interactive {
		// Raw JSON log lines would scribble over the QR code and the TUI.
		file, err := localfs.OpenFile(filepath.Join(cfg.DataDir, "wasync.log"))
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, file.Close()) }()
		if _, err = file.Seek(0, io.SeekEnd); err != nil {
			return err
		}
		logOut = file
	}
	log := slog.New(slog.NewJSONHandler(logOut, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return action(ctx, cfg, store, log)
}

// throughOwner runs a command while another wasync holds the data directory:
// by working through that wasync where the command can, and otherwise by
// saying plainly which one it is and how to stop it.
func (a *App) throughOwner(ctx context.Context, cfg config.Config, args []string) error {
	switch args[0] {
	case "groups", "chats":
		return a.targetsThroughOwner(ctx, withOwnerAPI(cfg), args)
	case "setup":
		if app, _ := a.parseSetup(args[1:]); app {
			return a.busyError(cfg, "setup")
		}
		// wasync is already running: open its setup page instead of starting a second one.
		return a.openPage(ctx, withOwnerAPI(cfg), "setup")
	case "logout":
		return a.logoutThroughOwner(ctx, cfg)
	case "status":
		return a.statusThroughOwner(ctx, cfg)
	}
	return a.busyError(cfg, args[0])
}

// parseSetup reads setup's flags and reports whether it runs for the wasync app.
func (a *App) parseSetup(args []string) (app bool, err error) {
	fs := a.flags("setup")
	appMode := fs.Bool("app", false, "run for the Watsagent app: open no browser and answer the app on standard input and output")
	if err = a.parseFlags(fs, args); err != nil {
		return false, err
	}
	if fs.NArg() != 0 {
		return false, fmt.Errorf("usage: " + brand.Command + " setup [--app]")
	}
	return *appMode, nil
}

type action func(context.Context, config.Config, *storage.Store, *slog.Logger) error

func (a *App) parse(args []string) (action, error) {
	switch args[0] {
	case "tui", "run", "serve":
		fs := a.flags(args[0])
		offline := fs.Bool("offline", false, "browse the local archive without a WhatsApp connection")
		if err := a.parseFlags(fs, args[1:]); err != nil {
			return nil, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("usage: " + brand.Command + " tui [--offline]")
		}
		if args[0] == "serve" {
			return a.serveAction(*offline), nil
		}
		return a.tuiAction(*offline), nil
	case "setup":
		app, err := a.parseSetup(args[1:])
		if err != nil {
			return nil, err
		}
		return a.setupAction(app), nil
	case "login":
		fs := a.flags("login")
		selectGroups := fs.Bool("select", a.Interactive, "offer additive group selection in terminal")
		observe := fs.Duration("observe", 0, "keep connection open to count events without archiving")
		if err := a.parseFlags(fs, args[1:]); err != nil {
			return nil, err
		}
		if fs.NArg() != 0 || *observe < 0 {
			return nil, fmt.Errorf("usage: " + brand.Command + " login [--select=true|false] [--observe 30s]")
		}
		// An interactive login continues into the TUI; --select=false or
		// --observe keep the plain diagnostic output.
		openTUI := a.Interactive && *selectGroups && *observe == 0
		return func(ctx context.Context, cfg config.Config, s *storage.Store, l *slog.Logger) error {
			phase, cancel := context.WithTimeout(ctx, cfg.Timeout)
			defer cancel()
			err := a.withClient(phase, cfg, l, func(c Client) error {
				if discovery, ok := c.(interface {
					EnableDiscovery(context.Context, *storage.Store) error
				}); ok {
					if err := discovery.EnableDiscovery(phase, s); err != nil {
						return err
					}
				}
				if err := c.Login(phase, a.Out); err != nil {
					return err
				}
				account, groups, err := discover(phase, s, c)
				if err != nil {
					return fmt.Errorf("session saved, but group discovery failed; retry groups list --refresh: %w", err)
				}
				if openTUI {
					fmt.Fprintf(a.Out, "Session authenticated. %d group(s) cached. Opening Watsagent...\n", len(groups))
					return nil
				}
				fmt.Fprintln(a.Out, "Session authenticated. Groups cached; this diagnostic command does not archive messages.")
				if err = a.printGroups(groups, false); err != nil {
					return err
				}
				if *selectGroups && len(groups) > 0 {
					fmt.Fprintln(a.Out, "Enter group numbers to enable (comma separated), or press Enter to leave preferences unchanged:")
					line, err := readLine(phase, a.In)
					if err != nil {
						return err
					}
					ids, err := parseSelection(line, groups)
					if err != nil {
						return err
					}
					if err = s.SetEnabled(phase, account, ids, true); err != nil {
						return err
					}
					fmt.Fprintf(a.Out, "Saved %d group preference(s). Launch Watsagent to start capture.\n", len(ids))
				}
				if *observe > 0 {
					fmt.Fprintf(a.Out, "Observing connectivity for %s; event bodies are discarded. History replay is not guaranteed.\n", *observe)
				}
				if err = c.Observe(phase, *observe); err != nil {
					return err
				}
				o := c.Observation()
				fmt.Fprintf(a.Out, "Observed events (all chats): live=%d history_batches=%d history_messages=%d. No content saved.\n", o.LiveEvents, o.HistoryBatches, o.HistoryMessages)
				return nil
			})
			if err != nil || !openTUI {
				return err
			}
			// The login connection is closed; the TUI opens its own with the
			// saved session and captures enabled groups like plain wasync.
			if a.OpenTUI != nil {
				return a.OpenTUI(ctx, cfg, s, l)
			}
			return a.tuiAction(false)(ctx, cfg, s, l)
		}, nil
	case "logout":
		if len(args) != 1 {
			return nil, fmt.Errorf("usage: " + brand.Command + " logout")
		}
		return func(ctx context.Context, cfg config.Config, s *storage.Store, l *slog.Logger) error {
			return a.withClient(ctx, cfg, l, func(c Client) error {
				if !c.Paired() {
					fmt.Fprintln(a.Out, "No saved session to unlink.")
					return nil
				}
				if err := c.Connect(ctx); err != nil {
					return err
				}
				if err := c.Logout(ctx); err != nil {
					return err
				}
				fmt.Fprintln(a.Out, "Device unlinked. Cached group preferences remain local.")
				return nil
			})
		}, nil
	case "status":
		if len(args) != 1 {
			return nil, fmt.Errorf("usage: " + brand.Command + " status")
		}
		return func(ctx context.Context, cfg config.Config, s *storage.Store, l *slog.Logger) error {
			account, err := s.Account(ctx)
			if err != nil {
				return err
			}
			paired := false
			session := filepath.Join(cfg.DataDir, "session.db")
			if _, err = os.Lstat(session); err == nil {
				err = a.withClient(ctx, cfg, l, func(c Client) error { paired = c.Paired(); return nil })
				if err != nil {
					return err
				}
			} else if !os.IsNotExist(err) {
				return err
			}
			fmt.Fprintf(a.Out, "Saved session: %t (local state only; no network check)\nData directory: %s\n", paired, cfg.DataDir)
			if d, ok := linkstate.Read(cfg.DataDir); ok {
				fmt.Fprintf(a.Out, "Last connection state: %s\n", linkstate.AgentSummary(d))
			}
			if account == nil {
				fmt.Fprintln(a.Out, "No groups discovered. Run watsagent login.")
			} else {
				groups, err := s.GroupSummaries(ctx, account.ID)
				if err != nil {
					return err
				}
				enabled := 0
				for _, g := range groups {
					if g.PersonSynced() {
						enabled++
					}
				}
				fmt.Fprintf(a.Out, "Cached groups: %d; enabled preferences: %d\n", len(groups), enabled)
				if account.LastDiscovery != nil {
					fmt.Fprintf(a.Out, "Last discovery: %s (cached)\n", account.LastDiscovery.Format(time.RFC3339))
				}
			}
			fmt.Fprintln(a.Out, "Launch Watsagent to capture enabled groups. History completeness: unknown.")
			return nil
		}, nil
	case "groups":
		return a.parseGroups(args[1:])
	case "chats":
		return a.parseTargets(args[1:], true)
	default:
		return nil, fmt.Errorf("unknown command %q; run watsagent help", args[0])
	}
}
func (a *App) parseGroups(args []string) (action, error) { return a.parseTargets(args, false) }
func (a *App) parseTargets(args []string, allChats bool) (action, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("usage: " + brand.Command + " groups list|enable|disable")
	}
	switch args[0] {
	case "list":
		name := "groups list"
		if allChats {
			name = "chats list"
		}
		fs := a.flags(name)
		refresh := fs.Bool("refresh", false, "connect using saved session to refresh metadata")
		jsonOut := fs.Bool("json", false, "print cached groups as JSON")
		if err := a.parseFlags(fs, args[1:]); err != nil {
			return nil, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("usage: " + brand.Command + " groups list [--refresh] [--json]")
		}
		return func(ctx context.Context, cfg config.Config, s *storage.Store, l *slog.Logger) error {
			if *refresh {
				if err := a.withClient(ctx, cfg, l, func(c Client) error {
					if err := c.Connect(ctx); err != nil {
						return err
					}
					_, _, err := discover(ctx, s, c)
					return err
				}); err != nil {
					return err
				}
			}
			account, err := s.Account(ctx)
			if err != nil {
				return err
			}
			if account == nil {
				return fmt.Errorf("no cached groups; run watsagent login first")
			}
			groups, err := s.GroupSummaries(ctx, account.ID)
			if err != nil {
				return err
			}
			if !allChats {
				filtered := groups[:0]
				for _, g := range groups {
					if storage.ChatKind(g.ID) == "group" {
						filtered = append(filtered, g)
					}
				}
				groups = filtered
			}
			return a.printGroups(groups, *jsonOut)
		}, nil
	case "enable", "disable":
		if len(args) != 2 {
			return nil, fmt.Errorf("usage: "+brand.Command+" groups %s GROUP_ID|--all", args[0])
		}
		jid, err := whatsapp.ParseChat(args[1])
		if args[1] != "--all" && (err != nil || !allChats && jid.Server != types.GroupServer) {
			return nil, fmt.Errorf("expected a group JID such as 123456789@g.us")
		}
		enable := args[0] == "enable"
		id := args[1]
		return func(ctx context.Context, cfg config.Config, s *storage.Store, l *slog.Logger) error {
			account, err := s.Account(ctx)
			if err != nil {
				return err
			}
			if account == nil {
				return fmt.Errorf("no discovered account; run watsagent login first")
			}
			if allChats && id != "--all" && jid.Server != types.GroupServer {
				if err = s.SaveDiscoveredChat(ctx, account.ID, storage.Group{ID: id, Name: id}); err != nil {
					return err
				}
			}
			ids := []string{id}
			if id == "--all" {
				groups, e := s.Groups(ctx, account.ID)
				if e != nil {
					return e
				}
				ids = nil
				for _, group := range groups {
					if allChats || storage.ChatKind(group.ID) == "group" {
						ids = append(ids, group.ID)
					}
				}
			}
			if err = s.SetEnabled(ctx, account.ID, ids, enable); err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "Saved %d group preference(s), enabled=%t. Launch Watsagent to capture messages; enabling queues available history.\n", len(ids), enable)
			return nil
		}, nil
	default:
		return nil, fmt.Errorf("unknown groups command %q", args[0])
	}
}
func (a *App) withClient(ctx context.Context, cfg config.Config, log *slog.Logger, fn func(Client) error) (err error) {
	c, err := a.OpenClient(ctx, filepath.Join(cfg.DataDir, "session.db"), log)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.Close()) }()
	if history, ok := c.(interface{ ConfigurePairingHistory(bool) }); ok {
		history.ConfigurePairingHistory(cfg.PairingFullHistory)
	}
	if stateDir, ok := c.(interface{ ConfigureStateDir(string) }); ok {
		stateDir.ConfigureStateDir(cfg.DataDir)
	}
	return fn(c)
}
func discover(ctx context.Context, s *storage.Store, c Client) (int64, []storage.Group, error) {
	if c.AccountJID() == "" {
		return 0, nil, fmt.Errorf("authenticated account has no JID")
	}
	account, err := s.UseAccount(ctx, c.AccountJID())
	if err != nil {
		return 0, nil, err
	}
	groups, err := c.Groups(ctx)
	if err != nil {
		return account, nil, err
	}
	if err = s.SaveGroups(ctx, account, groups); err != nil {
		return account, nil, err
	}
	groups, err = s.Groups(ctx, account)
	filtered := groups[:0]
	for _, g := range groups {
		if storage.ChatKind(g.ID) == "group" {
			filtered = append(filtered, g)
		}
	}
	return account, filtered, err
}
func (a *App) printGroups(groups []storage.Group, jsonOut bool) error {
	if jsonOut {
		return json.NewEncoder(a.Out).Encode(groups)
	}
	w := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "#\tGROUP ID\tENABLED\tNAME")
	for i, g := range groups {
		name := strconv.Quote(g.Name)
		if g.ListCapture {
			name += " (archived for an agent's list)"
		}
		fmt.Fprintf(w, "%d\t%s\t%t\t%s\n", i+1, g.ID, g.PersonSynced(), name)
	}
	if len(groups) == 0 {
		fmt.Fprintln(w, "No groups returned by discovery.")
	}
	return w.Flush()
}
func parseSelection(line string, groups []storage.Group) ([]string, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil, nil
	}
	ids := make([]string, 0)
	seen := make(map[int]bool)
	for _, part := range strings.Split(line, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 1 || n > len(groups) {
			return nil, fmt.Errorf("invalid group number %q; use groups enable GROUP_ID to save preferences", part)
		}
		if !seen[n] {
			seen[n] = true
			ids = append(ids, groups[n-1].ID)
		}
	}
	return ids, nil
}
func readLine(ctx context.Context, in io.Reader) (string, error) {
	type answer struct {
		line string
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(io.LimitReader(in, 64*1024)).ReadString('\n')
		if errors.Is(err, io.EOF) {
			err = nil
		}
		done <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case a := <-done:
		return strings.TrimSpace(a.line), a.err
	}
}
