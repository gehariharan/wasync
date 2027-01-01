// Package api exposes the shared archive to authenticated local applications.
package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gehariharan/wasync/internal/agentauth"
	"github.com/gehariharan/wasync/internal/agentconnect"
	"github.com/gehariharan/wasync/internal/approval"
	"github.com/gehariharan/wasync/internal/approvecred"
	"github.com/gehariharan/wasync/internal/avatars"
	"github.com/gehariharan/wasync/internal/datadir"
	"github.com/gehariharan/wasync/internal/humancheck"
	"github.com/gehariharan/wasync/internal/localfs"
	"github.com/gehariharan/wasync/internal/prefs"
	"github.com/gehariharan/wasync/internal/query"
	"github.com/gehariharan/wasync/internal/sentlog"
	"github.com/gehariharan/wasync/internal/service"
	linking "github.com/gehariharan/wasync/internal/setup"
	"github.com/gehariharan/wasync/internal/storage"
	"github.com/gehariharan/wasync/internal/whatsapp"
)

type Server struct {
	HTTP   *http.Server
	URL    string
	Errors <-chan error
	// NewLink returns a one-time address that opens the page "approvals" or
	// "setup". It works once for two minutes.
	NewLink func(page string) string
}

// ValidateAddr permits only literal loopback addresses, avoiding DNS rebinding.
func ValidateAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	number, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || number < 0 || number > 65535 || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return fmt.Errorf("API address must be a literal loopback address, e.g. 127.0.0.1:8787")
	}
	return nil
}

func loadToken(dir string) (token string, result error) { return loadNamedToken(dir, "api.token") }
func loadNamedToken(dir, name string) (token string, result error) {
	f, err := localfs.OpenFile(filepath.Join(dir, name))
	if err != nil {
		return "", err
	}
	defer func() { result = errors.Join(result, f.Close()) }()
	b, err := io.ReadAll(io.LimitReader(f, 1024))
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		key := make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return "", err
		}
		token = hex.EncodeToString(key)
		if _, err = f.WriteString(token + "\n"); err != nil {
			return "", err
		}
		if err = f.Sync(); err != nil {
			return "", err
		}
		return token, nil
	}
	token = strings.TrimSpace(string(b))
	key, err := hex.DecodeString(token)
	if err != nil || len(key) != 32 {
		return "", fmt.Errorf("invalid %s; remove it with Watsagent stopped to generate a replacement", name)
	}
	return token, nil
}

// Start shares the caller's store; it never opens a WhatsApp session.
func Start(addr, dir string, store *storage.Store, status func() whatsapp.CaptureStatus, sender ...whatsapp.Sender) (*Server, error) {
	return StartWithApprovals(addr, dir, store, status, nil, sender...)
}
func StartWithApprovals(addr, dir string, store *storage.Store, status func() whatsapp.CaptureStatus, approvals *approval.Queue, sender ...whatsapp.Sender) (*Server, error) {
	return StartControlled(addr, dir, store, status, approvals, nil, nil, sender...)
}

// StartControlled shares one device owner across the TUI and CLI command channel.
func StartControlled(addr, dir string, store *storage.Store, status func() whatsapp.CaptureStatus, approvals *approval.Queue, approve func(int64, string) error, syncer whatsapp.Syncer, sender ...whatsapp.Sender) (*Server, error) {
	return StartMediaControlled(addr, dir, store, status, approvals, approve, syncer, nil, sender...)
}

func StartMediaControlled(addr, dir string, store *storage.Store, status func() whatsapp.CaptureStatus, approvals *approval.Queue, approve func(int64, string) error, syncer whatsapp.Syncer, media whatsapp.MediaDownloader, sender ...whatsapp.Sender) (*Server, error) {
	return StartOperations(addr, dir, store, status, approvals, approve, syncer, media, whatsapp.Operations{}, sender...)
}

// StartOperations also serves reply, reaction and edit through ops, which are
// nil while the owner has no live WhatsApp client.
func StartOperations(addr, dir string, store *storage.Store, status func() whatsapp.CaptureStatus, approvals *approval.Queue, approve func(int64, string) error, syncer whatsapp.Syncer, media whatsapp.MediaDownloader, ops whatsapp.Operations, sender ...whatsapp.Sender) (*Server, error) {
	o := Owner{Addr: addr, Dir: dir, Store: store, Status: status, Approvals: approvals, Approve: approve, Sync: syncer, Media: media, Ops: ops}
	if len(sender) > 0 {
		o.Sender = sender[0]
	}
	return StartOwner(o)
}

// Owner is everything a running owner (the TUI or serve) lends the local API.
type Owner struct {
	Addr, Dir string
	Store     *storage.Store
	Status    func() whatsapp.CaptureStatus
	Approvals *approval.Queue
	Approve   func(int64, string) error
	// Reject closes a pending request without acting on it.
	Reject func(int64, string) error
	Sync   whatsapp.Syncer
	Media  whatsapp.MediaDownloader
	Ops    whatsapp.Operations
	Sender whatsapp.Sender
	// Setup, when set, is what the setup page shows while WhatsApp is linked.
	Setup *linking.State
	// Relink starts a fresh QR pairing on the running owner after WhatsApp
	// unlinked this device; nil when this owner cannot link from the web UI.
	Relink func() bool
	// Reconnect retries the saved WhatsApp session on the running owner
	// without clearing it (for example after stream_replaced); nil offline.
	Reconnect func() error
	// Service installs the start-at-login item; Spec says what it starts.
	Service     service.Manager
	ServiceSpec service.Spec
	// AxiPath says where wasync-axi reads its credential; nil uses its default.
	AxiPath func() (string, error)
	// AgentConnect is the computer "Connect an agent" writes app settings
	// on; nil is this one (agentconnect.SystemEnv).
	AgentConnect *agentconnect.Env
	// Human, when enabled, makes every approval wait for the person to confirm
	// with the operating system's own prompt (see internal/humancheck).
	Human *humancheck.Gate
	// Info says which wasync this is; commands show it so a person can see
	// what they reached.
	Info OwnerInfo
	// Paired reports whether a phone is linked; nil while there is no WhatsApp connection.
	Paired func() bool
	// Unlink removes the linked device through the live connection; nil
	// while there is no WhatsApp connection (offline), when there is nothing to unlink.
	Unlink func(context.Context) error
	// Stop shuts the owner down cleanly.
	Stop func()
	// ShowFolder opens a folder in the file manager; nil uses the system's
	// (datadir.Show).
	ShowFolder func(dir string) error
	// Update checks for and installs a newer wasync; nil when this owner cannot.
	Update Updater
	// Pictures fetches a chat's profile picture from WhatsApp; nil while there
	// is no WhatsApp connection, when only cached pictures are shown.
	Pictures avatars.Fetcher
	// PhoneOf returns the "+digits" number of a direct chat when WhatsApp has
	// shared it, or ""; nil while there is no WhatsApp connection.
	PhoneOf func(context.Context, string) string
	// Remover starts the helper that removes wasync (Settings, Remove
	// wasync); the zero value uses the real one.
	Remover Remover
}

// StartOwner starts the local API for a running owner.
func StartOwner(o Owner) (*Server, error) {
	addr, dir, store, status, approvals, approve, syncer, media, ops := o.Addr, o.Dir, o.Store, o.Status, o.Approvals, o.Approve, o.Sync, o.Media, o.Ops
	if err := ValidateAddr(addr); err != nil {
		return nil, err
	}
	token, err := loadToken(dir)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("start local API (change --api-addr or use --no-api): %w", err)
	}
	h := &handler{dataDir: dir, agents: agentauth.NewAuthorizer(dir), mediaDownload: media, store: store, token: token, status: status, authority: listener.Addr().String(), approvals: approvals, approve: approve, reject: o.Reject, syncer: syncer, ops: ops, human: o.Human}
	h.sender = o.Sender
	h.sent = sentlog.New(dir)
	h.setup, h.relink, h.reconnect = o.Setup, o.Relink, o.Reconnect
	h.service, h.serviceSpec, h.axiPath, h.agentEnv = o.Service, o.ServiceSpec, o.AxiPath, o.AgentConnect
	h.info, h.paired, h.unlink, h.stop = o.Info, o.Paired, o.Unlink, o.Stop
	h.update = o.Update
	h.remover = o.Remover
	h.showFolder = o.ShowFolder
	if h.showFolder == nil {
		h.showFolder = datadir.Show
	}
	h.prefs, h.phoneOf = prefs.Open(dir), o.PhoneOf
	h.avatars = avatars.New(dir, o.Pictures)
	{ // Policy configuration is available even when the media owner is offline.
		h.sendToken, err = loadNamedToken(dir, "send.token")
		if err != nil {
			listener.Close()
			return nil, err
		}
	}
	if approve != nil {
		h.approveToken, err = approvecred.Owner(dir, func() (string, error) { return loadNamedToken(dir, approvecred.FileName) })
		if err != nil {
			listener.Close()
			return nil, err
		}
	}
	if store != nil {
		// Chats synced while no owner ran apply to connected agents now.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = markEarlierListChats(ctx, store, dir) // best effort: tried again before any agent's chats are set
		_ = h.syncAgentChats(ctx)                 // best effort: every request from such an agent tries again
		h.recordSetupStart(ctx)
		cancel()
	}
	srv := &http.Server{Handler: h.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 2 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	done := make(chan error, 1)
	go func() {
		err := srv.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		done <- err
		close(done)
	}()
	return &Server{HTTP: srv, URL: "http://" + listener.Addr().String(), Errors: done, NewLink: func(page string) string { return h.uiURL(h.ui.newLink(), page) }}, nil
}

func (s *Server) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.HTTP.Shutdown(ctx); err != nil {
		return errors.Join(err, s.HTTP.Close())
	}
	return nil
}

type handler struct {
	dataDir          string
	v1Once           sync.Once
	v1Mux            *http.ServeMux
	agents           *agentauth.Authorizer
	mediaDownload    whatsapp.MediaDownloader
	mediaWait        time.Duration // how long a fetch waits for its file; 0 means mediaFetchWait
	fetches          fetchCap
	approve          func(int64, string) error
	reject           func(int64, string) error
	human            *humancheck.Gate
	ui               uiState
	passkeys         passkeyState
	setup            *linking.State
	relink           func() bool
	reconnect        func() error
	reconnecting     sync.Mutex
	reconnectBusy    bool
	reconnectErr     string
	service          service.Manager
	serviceSpec      service.Spec
	axiPath          func() (string, error)
	agentEnv         *agentconnect.Env
	connectMu        sync.Mutex
	info             OwnerInfo
	paired           func() bool
	unlink           func(context.Context) error
	stop             func()
	update           Updater
	showFolder       func(string) error
	approveToken     string
	syncer           whatsapp.Syncer
	approvals        *approval.Queue
	sendToken        string
	sendAuthMu       sync.Mutex
	sendNonces       map[string]time.Time
	sender           whatsapp.Sender
	ops              whatsapp.Operations
	store            *storage.Store
	token, authority string
	status           func() whatsapp.CaptureStatus
	sent             *sentlog.Log
	openMu           sync.Mutex
	prefs            *prefs.Store
	avatars          *avatars.Cache
	phoneOf          func(context.Context, string) string
	remover          Remover
	removal          removal
}

func (h *handler) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if err := h.store.Ping(r.Context()); err != nil {
			fail(w, 503, "archive unavailable")
			return
		}
		writeJSON(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /api/status", h.getStatus)
	mux.HandleFunc("GET "+ownerPath, h.getOwner)
	mux.HandleFunc("POST "+stopPath, h.stopOwner)
	mux.HandleFunc("POST "+logoutPath, h.logoutOwner)
	mux.HandleFunc("POST /api/send", h.send)
	mux.HandleFunc("POST /api/reply", h.reply)
	mux.HandleFunc("POST /api/react", h.react)
	mux.HandleFunc("POST /api/edit", h.edit)
	mux.HandleFunc("POST /api/media/policy", h.mediaControl)
	mux.HandleFunc("POST /api/media/download", h.mediaControl)
	mux.HandleFunc("POST /api/sync", h.syncNow)
	mux.HandleFunc("POST /api/actions/{id}/approve", h.approveAction)
	mux.HandleFunc("POST /api/groups/enable-all", h.enableAll)
	mux.HandleFunc("POST /api/groups/disable-all", h.enableAll)
	mux.HandleFunc("POST /api/chats/enable-all", h.enableAll)
	mux.HandleFunc("POST /api/chats/disable-all", h.enableAll)
	mux.HandleFunc("POST /api/actions", h.requestAction)
	mux.HandleFunc("POST "+uiLinkPath, h.uiLink)
	mux.HandleFunc("GET "+agentRequestsPath, h.listAgentRequests)
	mux.HandleFunc("POST "+agentRequestsPath+"/decline-all", h.declineAllAgentRequests)
	mux.HandleFunc("POST "+agentRequestsPath+"/{id}/approve", h.approveAgentRequest)
	mux.HandleFunc("POST "+agentRequestsPath+"/{id}/decline", h.declineAgentRequest)
	mux.HandleFunc("GET /api/actions", h.listActions)
	mux.HandleFunc("GET /api/actions/{id}", h.actionStatus)
	mux.HandleFunc("GET /api/groups", h.groups)
	mux.HandleFunc("GET /api/chats", h.groups)
	mux.HandleFunc("GET /api/chats/{id}", h.group)
	mux.HandleFunc("POST /api/chats/{id}/enable", h.enable)
	mux.HandleFunc("POST /api/chats/{id}/disable", h.enable)
	mux.HandleFunc("POST /api/chats/{id}/history", h.history)
	mux.HandleFunc("GET /api/chats/{id}/messages", h.messages)
	mux.HandleFunc("GET /api/groups/{id}", h.group)
	mux.HandleFunc("POST /api/groups/{id}/enable", h.enable)
	mux.HandleFunc("POST /api/groups/{id}/disable", h.enable)
	mux.HandleFunc("POST /api/groups/{id}/history", h.history)
	mux.HandleFunc("GET /api/groups/{id}/messages", h.messages)
	mux.HandleFunc("GET /api/messages/search", h.search)
	mux.HandleFunc("GET /api/messages/{id}", h.message)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		deny := fail
		if isV1(r.URL.Path) {
			deny = func(w http.ResponseWriter, code int, message string) {
				id := query.NewRequestID()
				w.Header().Set("X-Request-Id", id)
				v1Fail(w, id, code, query.CodeForbidden, message, "connect to the loopback address Watsagent listens on")
			}
		}
		if r.Host != h.authority {
			// The only other host served is the owner's opt-in tailnet name,
			// reached through `tailscale serve`, and only for the web app.
			login, known := h.tailnetLogin(r)
			switch {
			case !known:
				deny(w, 403, "invalid host")
			case login == "":
				fail(w, 403, "tailscale login not allowed")
			case !isUI(r.URL.Path):
				fail(w, 403, "only the web app is served on this address")
			case !sameHTTPSOrigin(r):
				fail(w, 403, "foreign origin")
			case isWebAsset(r.URL.Path):
				serveWebAsset(w, r)
			default:
				h.serveUI(w, r.WithContext(context.WithValue(r.Context(), remoteKey{}, login)))
			}
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Scheme != "http" || u.Host != h.authority {
				deny(w, 403, "foreign origin")
				return
			}
		}
		if isV1(r.URL.Path) {
			h.serveV1(w, r)
			return
		}
		if isWebAsset(r.URL.Path) {
			serveWebAsset(w, r)
			return
		}
		if isUI(r.URL.Path) {
			h.serveUI(w, r)
			return
		}
		requiredToken := h.token
		if (isWritePath(r.URL.Path) || r.URL.Path == "/api/sync") || strings.HasPrefix(r.URL.Path, "/api/actions") || strings.HasPrefix(r.URL.Path, agentRequestsPath) || strings.HasPrefix(r.URL.Path, "/api/media/") || r.URL.Path == uiLinkPath || r.URL.Path == stopPath || r.URL.Path == logoutPath {
			if r.URL.Path == "/api/send" && h.sender == nil || (strings.HasPrefix(r.URL.Path, "/api/actions") || strings.HasPrefix(r.URL.Path, agentRequestsPath)) && h.approvals == nil {
				fail(w, 503, "sending unavailable")
				return
			}
			requiredToken = h.sendToken
			if strings.HasSuffix(r.URL.Path, "/approve") || r.URL.Path == uiLinkPath || r.URL.Path == stopPath || r.URL.Path == logoutPath {
				if h.approve == nil || h.approveToken == "" {
					fail(w, 503, "interactive approval unavailable")
					return
				}
				requiredToken = h.approveToken
			}
			if requiredToken == "" || r.Header.Get("X-Wasync-Signature") == "" {
				fail(w, 401, "signed request required")
				return
			}
			if !h.authenticateSend(w, r, requiredToken) {
				return
			}
			requiredToken = ""
		}
		if requiredToken != "" && r.Header.Get("X-Wasync-Signature") != "" {
			if !h.authenticateSend(w, r, requiredToken) {
				return
			}
			requiredToken = ""
		}
		if requiredToken != "" && r.URL.Path != "/health" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+requiredToken)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			fail(w, 401, "bearer token required")
			return
		}
		// An explicitly requested attachment upload may take longer than the
		// ordinary command deadline. The caller's context still cancels on disconnect.
		if isWritePath(r.URL.Path) {
			if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
				fail(w, 500, "could not configure transfer response")
				return
			}
			mux.ServeHTTP(w, r)
			return
		}
		timeout := 10 * time.Second
		if r.URL.Path == "/api/sync" || strings.HasSuffix(r.URL.Path, "/approve") || r.URL.Path == logoutPath {
			timeout = 90 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

const (
	ownerPath  = "/api/owner"
	stopPath   = "/api/stop"
	logoutPath = "/api/logout"
)

func writeJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, code int, message string) {
	writeJSON(w, code, map[string]string{"error": message})
}

func (h *handler) account(w http.ResponseWriter, r *http.Request) *storage.Account {
	a, err := h.store.Account(r.Context())
	if err != nil {
		fail(w, 500, "archive unavailable")
		return nil
	}
	if a == nil {
		fail(w, 409, "no paired account in archive")
		return nil
	}
	return a
}
