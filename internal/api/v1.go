package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gehariharan/wasync/internal/agentauth"
	"github.com/gehariharan/wasync/internal/msgref"
	"github.com/gehariharan/wasync/internal/query"
)

func isV1(path string) bool { return path == "/api/v1" || strings.HasPrefix(path, "/api/v1/") }

// serveV1 runs after the shared Host and Origin checks; legacy auth and error
// shapes never apply to /api/v1.
func (h *handler) serveV1(w http.ResponseWriter, r *http.Request) {
	id := query.NewRequestID()
	w.Header().Set("X-Request-Id", id)
	if r.URL.Path == "/api/v1/version" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			v1Fail(w, id, 405, query.CodeInvalidArgument, "method not allowed", "use GET /api/v1/version")
			return
		}
		v := query.Version()
		if st, ok := h.requiredUpdate(); ok {
			v.UpdateRequired = true
			v.MinVersion = st.MinVersion
		}
		writeJSON(w, 200, query.V1Response{RequestID: id, Data: v})
		return
	}
	h.v1Once.Do(h.buildV1)
	h.v1Mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), v1IDKey{}, id)))
}

type v1IDKey struct{}

// v1Route is one versioned endpoint. Scope names the agent permission the
// route needs; Chat, when set, extracts the chat JID the request touches so
// chat allowlists can be enforced before the handler runs. Mutation marks a
// write: its authorization is audited even when allowed, and refused when the
// audit log cannot be written.
type v1Route struct {
	Pattern, Scope string
	Chat           func(*http.Request) string
	Mutation       bool
	// ListRead marks a route that reads chats, which an agent may also do
	// on the chats its approved recipient list allows (see v1Authorize).
	ListRead bool
	Handle   func(h *handler, w http.ResponseWriter, r *http.Request, id string)
	// Authorize, when set, makes the whole credential decision for the route
	// in place of the scope-and-chat check, and writes the refusal itself. It
	// is for the one route that can also be authorized by open sending.
	Authorize func(h *handler, w http.ResponseWriter, r *http.Request, id string) bool
}

// pathChat reads the chat JID from a path value such as {chat}.
func pathChat(name string) func(*http.Request) string {
	return func(r *http.Request) string { return r.PathValue(name) }
}

// refChat reads the chat JID from a message ref path value; invalid refs yield "".
func refChat(name string) func(*http.Request) string {
	return func(r *http.Request) string {
		ref, err := msgref.Decode(r.PathValue(name))
		if err != nil {
			return ""
		}
		return ref.Chat
	}
}

// v1Routes is filled by feature files in init, keeping endpoints independent.
var v1Routes []v1Route

func registerV1(route v1Route) { v1Routes = append(v1Routes, route) }

func (h *handler) v1RequireUpdate(w http.ResponseWriter, id string) bool {
	st, ok := h.requiredUpdate()
	if !ok {
		return false
	}
	msg := "Watsagent update required"
	if st.Current != "" && st.MinVersion != "" {
		msg = "Watsagent update required: running " + st.Current + ", minimum supported version is " + st.MinVersion
	}
	help := "Ask the user to update Watsagent in the Watsagent app"
	if st.Latest != nil && st.Latest.Version != "" {
		help = "Ask the user to update Watsagent to " + st.Latest.Version + " in the Watsagent app"
	}
	v1Fail(w, id, http.StatusUpgradeRequired, query.CodeUpdateRequired, msg, help)
	return true
}

func (h *handler) buildV1() {
	h.v1Mux = http.NewServeMux()
	for _, route := range v1Routes {
		h.v1Mux.HandleFunc(route.Pattern, func(w http.ResponseWriter, r *http.Request) {
			id, _ := r.Context().Value(v1IDKey{}).(string)
			if h.v1RequireUpdate(w, id) {
				return
			}
			if route.Authorize != nil {
				if !route.Authorize(h, w, r, id) {
					return
				}
				route.Handle(h, w, r, id)
				return
			}
			chat := ""
			if route.Chat != nil {
				chat = route.Chat(r)
			}
			if !h.v1Authorize(w, r, id, route.Scope, chat, route.Mutation, route.ListRead) {
				return
			}
			route.Handle(h, w, r, id)
		})
	}
	h.v1Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		id, _ := r.Context().Value(v1IDKey{}).(string)
		if h.v1RequireUpdate(w, id) {
			return
		}
		if !h.v1Authorize(w, r, id, "", "", false, false) {
			return
		}
		v1Fail(w, id, 404, query.CodeNotFound, "unknown v1 endpoint", "see GET /api/v1/version for supported features")
	})
}

type v1ClientKey struct{}

// v1Client returns the authenticated agent for a v1 request.
func v1Client(r *http.Request) *agentauth.Client {
	c, _ := r.Context().Value(v1ClientKey{}).(*agentauth.Client)
	return c
}

// v1Authorize is the single v1 credential decision and writes the failure
// itself. Only scoped agent credentials are accepted; legacy tokens never are.
// Reads are audited on denial, mutations always; the authenticated client is
// stored on r.
//
// On a ListRead route, a restricted agent with an approved recipient list may
// also read, with the read scopes it holds, the chats of the numbers its list
// messaged (see listReads): those chats are added to the client for this request, and a read
// naming one only the list allows is authorized and audited as a list read.
// A chat list or a search over every chat audits the list chats it returns
// itself (see auditListReads).
func (h *handler) v1Authorize(w http.ResponseWriter, r *http.Request, id, scope, chat string, mutation, listRead bool) bool {
	var check func(*agentauth.Client) error
	if scope != "" {
		check = func(c *agentauth.Client) error {
			if listRead && agentauth.ListReadable(scope) && c.Restricted() && c.HasScope(scope) {
				c.ListChats = h.listReads(r.Context(), c.ID)
				if chat != "" && c.OnlyListAllows(scope, chat) {
					return h.agents.AuthorizeListRead(c, scope, chat, r.PathValue("ref"), id)
				}
			}
			return h.agents.AuthorizeAndAudit(c, scope, chat, r.PathValue("ref"), id, mutation)
		}
	}
	return h.v1Decide(w, r, id, scope, chat, check)
}

// auditListReads records each of chats, the chats a response over every chat
// the agent may see returns, that only its approved list allows, before the
// response is written. It writes the refusal itself when the audit log cannot
// be written.
func (h *handler) auditListReads(w http.ResponseWriter, r *http.Request, id, scope string, chats []string) bool {
	c := v1Client(r)
	var listOnly []string
	for _, chat := range chats {
		if c.OnlyListAllows(scope, chat) && !slices.Contains(listOnly, chat) {
			listOnly = append(listOnly, chat)
		}
	}
	if len(listOnly) == 0 {
		return true
	}
	if err := h.agents.AuditListReads(c, scope, listOnly, id); err != nil {
		v1Fail(w, id, 500, query.CodeInternal, "audit log unavailable", "check permissions of agent-audit.log in the Watsagent data directory")
		return false
	}
	return true
}

// v1Decide authenticates the agent, runs check on it (when there is one) and
// writes the refusal itself. scope and chat are only for the audit record of an
// unauthenticated attempt.
func (h *handler) v1Decide(w http.ResponseWriter, r *http.Request, id, scope, chat string, check func(*agentauth.Client) error) bool {
	if h.agents == nil {
		v1Fail(w, id, 503, query.CodeInternal, "agent authorization unavailable", "restart Watsagent")
		return false
	}
	c, err := h.agents.Authenticate(r.Header.Get("Authorization"))
	if err == nil && c.SyncedChats {
		// Bring its chats in step with the synced chats first (see
		// agent_chats.go), then read the credential again with them.
		if syncErr := h.syncAgentChats(r.Context()); syncErr != nil {
			v1Fail(w, id, 503, query.CodeArchiveUnavailable, "the synced chats cannot be read, so this agent's chats are unknown", "check the Watsagent owner log")
			return false
		}
		c, err = h.agents.Authenticate(r.Header.Get("Authorization"))
	}
	if err == nil && check != nil {
		err = check(c)
	} else if err != nil {
		_ = h.agents.Audit(agentauth.AuditEntry{Time: time.Now(), Event: "request", Scope: scope, Chat: chat, Outcome: agentauth.OutcomeDenied, Code: query.CodeUnauthorized, RequestID: id})
	}
	if err != nil {
		var denied *agentauth.Error
		if !errors.As(err, &denied) {
			v1Fail(w, id, 500, query.CodeInternal, "agent registry unavailable", "check permissions of agents.json in the Watsagent data directory")
			return false
		}
		if denied.Status == 401 {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		if denied.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(denied.RetryAfter.Seconds()))))
		}
		v1Fail(w, id, denied.Status, denied.Code, denied.Message, denied.Help)
		return false
	}
	*r = *r.WithContext(context.WithValue(r.Context(), v1ClientKey{}, c))
	return true
}

func v1Fail(w http.ResponseWriter, id string, code int, errorCode, message, help string) {
	writeJSON(w, code, query.V1Error{RequestID: id, ErrorCode: errorCode, Error: message, Help: help})
}

func init() { query.RegisterFeature("auth.scopes") }
