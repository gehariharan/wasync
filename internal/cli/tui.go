package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"

	"github.com/gehariharan/wasync/internal/approval"
	"github.com/gehariharan/wasync/internal/config"
	"github.com/gehariharan/wasync/internal/linkstate"
	"github.com/gehariharan/wasync/internal/localfs"
	"github.com/gehariharan/wasync/internal/storage"
	"github.com/gehariharan/wasync/internal/tui"
	"github.com/gehariharan/wasync/internal/whatsapp"
)

// tuiRetirement is said when the terminal screen closes, so it is still on the
// screen afterwards. The screen keeps working while the browser app takes over.
const tuiRetirement = "The terminal screen is being retired. Chats, sent messages, agents and approvals now live in the browser: run `watsagent web`. Setting up and syncing run without it too: `watsagent serve`."

func (a *App) tuiAction(offline bool) action {
	return func(ctx context.Context, cfg config.Config, store *storage.Store, _ *slog.Logger) (result error) {
		defer func() {
			if a.Interactive {
				fmt.Fprintln(a.Err, tuiRetirement)
			}
		}()
		if !a.Interactive {
			return fmt.Errorf("the TUI requires an interactive terminal; use watsagent help for scriptable commands")
		}
		a.MediaDownload = nil
		a.Setup = nil
		a.Relink = nil
		a.Reconnect = nil
		a.ownerClient = nil
		a.Approvals = &approval.Queue{OnSend: func(r approval.Request) {
			a.announce("Agent " + printable(r.Send.Agent) + " asks to send a WhatsApp message.")
		}, OnRequest: func(approval.Request) {
			a.announce("A request to delete data is waiting for you.")
		}}
		if err := a.Approvals.Persist(cfg.DataDir); err != nil {
			a.announce(err.Error())
		}
		if offline {
			session := tui.NewSession(ctx, store, nil)
			session.Approvals = a.Approvals
			session.MediaRoot, session.DataDir = filepath.Join(cfg.DataDir, "media"), cfg.DataDir
			session.Human = a.Human
			a.Approve = session.ApproveAction
			a.Reject = session.RejectAction
			a.Sync = session.Sync
			return a.withAPI(ctx, cfg, store, nil, func(ctx context.Context, url string) error {
				session.APIURL = url
				session.Approvals = a.Approvals
				session.MediaRoot, session.DataDir = filepath.Join(cfg.DataDir, "media"), cfg.DataDir
				return tui.Run(ctx, session, a.In, a.Out)
			})
		}
		file, err := localfs.OpenFile(filepath.Join(cfg.DataDir, "wasync.log"))
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, file.Close()) }()
		if _, err = file.Seek(0, io.SeekEnd); err != nil {
			return err
		}
		log := slog.New(slog.NewJSONHandler(file, &slog.HandlerOptions{Level: slog.LevelInfo}))
		clientCtx, cancel := context.WithCancel(ctx)
		client, err := a.OpenClient(clientCtx, filepath.Join(cfg.DataDir, "session.db"), log)
		if err != nil {
			cancel()
			return err
		}
		defer func() { cancel(); result = errors.Join(result, client.Close()) }()
		live, ok := client.(tui.Client)
		if !ok {
			return fmt.Errorf("this client does not implement capture")
		}
		if history, ok := client.(interface{ ConfigurePairingHistory(bool) }); ok {
			history.ConfigurePairingHistory(cfg.PairingFullHistory)
		}
		configureMedia(client, cfg)
		if lists, ok := client.(interface{ ConfigureLists(string) }); ok {
			lists.ConfigureLists(cfg.DataDir)
		}
		if err = recordEarlierUnlink(clientCtx, cfg.DataDir, store, client); err != nil {
			return err
		}
		if stateDir, ok := client.(interface{ ConfigureStateDir(string) }); ok {
			stateDir.ConfigureStateDir(cfg.DataDir)
		}
		if onDisc, ok := client.(interface {
			ConfigureOnDisconnect(func(linkstate.Disconnect))
		}); ok {
			onDisc.ConfigureOnDisconnect(func(d linkstate.Disconnect) {
				a.announce(linkstate.Describe(d).Notification)
			})
		}
		if err = live.EnableCapture(clientCtx, store); err != nil {
			return err
		}
		var send whatsapp.Sender
		if active, ok := client.(interface {
			Send(context.Context, whatsapp.SendInput) (whatsapp.SendResult, error)
		}); ok {
			send = active.Send
		}
		a.Operations = operationsOf(client)
		a.ownerClient = client
		session := tui.NewSession(clientCtx, store, live)
		session.Approvals = a.Approvals
		session.MediaRoot, session.DataDir = filepath.Join(cfg.DataDir, "media"), cfg.DataDir
		session.Human = a.Human
		session.Send = send
		a.Approve = session.ApproveAction
		a.Reject = session.RejectAction
		a.Sync = session.Sync
		if media, ok := client.(interface {
			RequestMedia(context.Context, string, string) (whatsapp.MediaResult, error)
		}); ok {
			a.MediaDownload = media.RequestMedia
		}
		return a.withAPI(clientCtx, cfg, store, live.Status, func(ctx context.Context, url string) error {
			session.APIURL = url
			session.Approvals = a.Approvals
			session.MediaRoot, session.DataDir = filepath.Join(cfg.DataDir, "media"), cfg.DataDir
			return tui.Run(ctx, session, a.In, a.Out)
		}, send)
	}
}
