package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/gehariharan/wasync/internal/brand"
)

func publicCatalog() []commandHelp {
	out := make([]commandHelp, len(commandCatalog))
	for i, c := range commandCatalog {
		c.Usage, c.Description, c.Details = publicText(c.Usage), publicText(c.Description), publicText(c.Details)
		out[i] = c
	}
	return out
}

// publicText shows the current command name. The Keychain item keeps the old name.
func publicText(s string) string {
	const keep = "\x00keychain-name\x00"
	s = strings.ReplaceAll(s, "search for wasync", keep)
	s = strings.ReplaceAll(s, "wasync-axi", brand.AxiCommand)
	s = strings.ReplaceAll(s, "wasync", brand.Command)
	return strings.ReplaceAll(s, keep, "search for "+brand.LegacyCommand)
}

// One catalog backs both command help and agent discovery. Usage includes every
// accepted command-specific flag; global flags are described by the root help.
type commandHelp struct {
	Path        string `json:"path"`
	Usage       string `json:"usage"`
	Description string `json:"description"`
	Details     string `json:"details,omitempty"`
}

var commandCatalog = []commandHelp{
	{"tui", "tui [--offline]", "Open the interactive TUI (default when no command is supplied). Being retired: use `wasync web`.", "Capture enabled chats while connected; --offline browses the local archive. An interactive terminal is required. The browser app (`wasync web`) now has the chats, sent messages, agents and approvals, and `wasync serve` keeps syncing without a terminal screen; the TUI will be removed in a later release."},
	{"run", "run [--offline]", "Alias for tui.", "Capture continues until exit; --offline browses without connecting."},
	{"serve", "serve [--offline]", "Run headless capture and the loopback API.", "--offline serves the local archive without connecting. Cannot be combined with --no-api. Keep this or the TUI running for owner-channel commands."},
	{"setup", "setup [--app]", "Link WhatsApp and set Watsagent up in your browser, without a terminal.", "Starts Watsagent like serve and opens a local page that shows the QR code to scan, lets you choose chats to keep, connects an agent (saving its credential straight where wasync-axi reads it, never showing it) and can start Watsagent when you log in. It keeps running as the capture owner until you press Ctrl-C. If Watsagent is already running it opens the setup page of the running copy instead. The page never opens by a printed link. Connecting an agent and turning on start-at-login ask for Touch ID or your password (macOS) or Windows Hello or your password (Windows); where this computer cannot show that prompt the page shows the terminal command instead. --app is how the Watsagent app starts it: no browser opens, the app asks for its one-time links on standard input and reads them on standard output (what Watsagent says for a person goes to standard error), start-at-login opens the app instead of starting wasync serve, and Watsagent stops when the app closes standard input."},
	{"service", "service install|restart|uninstall|status", "Run Watsagent in the background and at login.", "install adds a login item for your account only (a macOS LaunchAgent or a Windows startup item; no administrator rights) that runs wasync serve with this data directory at every login, and starts it now unless a Watsagent is already running in a terminal. It needs an interactive terminal, a typed confirmation and, where available, the system prompt (Touch ID or password; Windows Hello or password). restart starts it now, stopping any Watsagent already running for this data directory first; run it after wasync stop or an upgrade. uninstall removes it. status says whether it is installed and running. Linux is not set up."},
	{"keychain", "keychain [prune [--apply]]", "List Watsagent's Keychain items, or remove the ones left behind by data directories that are gone (macOS).", "On macOS a signed Watsagent release keeps one approval credential per data directory in your login Keychain, named after the folder and the release's signature, and never makes macOS ask for your password to use it. Without an argument this lists them and says which ones prune would remove; it never reads a secret, so it raises no prompt. Items are kept for this data directory and for any other whose recorded folder still exists. Items whose folder is gone are removable. Older items made before Watsagent recorded the folder are listed as unknown folder - not removed, because prune cannot tell whether a running Watsagent still uses them; remove one by hand in Keychain Access (search for wasync and delete the named item). prune only shows the plan; prune --apply removes it. Elsewhere, and for a Watsagent built from source, the credential is a private file and there is nothing to clean up."},
	{"keychain prune", "keychain prune [--apply]", "Show, or with --apply remove, the Keychain items prune considers leftover.", "Without --apply nothing is removed. The item for this data directory, and any item whose folder was never recorded, is never removed."},
	{"login", "login [--select=true|false] [--observe DURATION]", "Pair by QR or reuse the saved session, discover groups, then open the TUI.", "In an interactive terminal a successful login opens the TUI with capture for enabled groups, as plain Watsagent does. --select=false or --observe keeps the diagnostic output instead: a group table, with an optional selection prompt when --select=true. --select defaults to terminal interactivity. --observe defaults to 0 and counts events without saving message bodies. Without a terminal, login prints the group table and exits; use tui or serve for capture."},
	{"logout", "logout", "Unlink the saved WhatsApp device session.", "Connects to WhatsApp when a saved session exists. Local archives and chat preferences remain on disk. It works from any folder. If another Watsagent (serve, the TUI or run) owns the data directory, logout goes through that one: it says which one it used (kind, PID and data directory), signs the request with the approval credential (read from the Keychain without asking on a signed macOS release; the sending credential is not enough), unlinks the device, and that Watsagent then stops because it cannot capture without a linked phone, so wasync setup or wasync login can pair a new phone straight away."},
	{"stop", "stop", "Stop the Watsagent that owns the data directory (serve, the TUI or run).", "Works from any folder, so nobody has to find the process and kill it. It says which Watsagent it is stopping (kind, PID, how it was started and the data directory), asks it to shut down cleanly through its local API, signed with the approval credential, and waits until the data directory is free. When the owner has no API, or the approval credential cannot be read here (on macOS a shell outside your desktop session, such as SSH, cannot open the Keychain), it asks the process to stop as Ctrl-C would instead; that works only for a Watsagent running as your own user. It does not unlink the phone; use logout for that. Stopping a Watsagent started by the login item does not remove the login item; wasync service uninstall does. With nothing running it says so and succeeds."},
	{"groups", "groups list|enable|disable", "Discover and select group chats for capture.", "Use help groups list, help groups enable, or help groups disable."},
	{"groups list", "groups list [--refresh] [--json]", "List cached groups and capture preferences.", "--refresh connects using the saved session to refresh metadata; otherwise reads local state."},
	{"groups enable", "groups enable GROUP_ID|--all", "Persist capture preference for one group or all cached groups.", "Enabling queues best-effort history when capture runs; it cannot guarantee a complete archive. Example: wasync groups enable '123456789@g.us'"},
	{"groups disable", "groups disable GROUP_ID|--all", "Disable capture for one group or all cached groups.", "Previously archived messages remain local."},
	{"chats", "chats list|enable|disable", "Manage capture for groups and direct chats.", "Direct-chat discovery is best effort, not a complete WhatsApp inbox listing."},
	{"chats list", "chats list [--refresh] [--json]", "List cached groups and direct chats.", "--refresh connects to refresh group metadata; direct chats are discovered from delivered events."},
	{"chats enable", "chats enable CHAT_ID|--all", "Persist capture preference for one chat or all cached chats.", "An explicit direct-chat ID can be added. Enabling does not start a background process: keep tui or serve running."},
	{"chats disable", "chats disable CHAT_ID|--all", "Disable capture for one chat or all cached chats.", "Previously archived messages remain local."},
	{"sync", "sync [--wait DURATION] [--history] [--chat CHAT_ID]", "Capture now, reusing a running owner when available.", "--wait defaults to 30s, allowed 0 to 60s. --history requests best-effort history for enabled chats; --chat restricts it. History needs a known message anchor and phone availability; a successful request does not imply full recovery."},
	{"media", "media policy|download", "Configure automatic media downloads or download one attachment.", "Use help media policy or help media download. No fixed application media-size cap; WhatsApp transfer limits and remote availability apply."},
	{"media policy", "media policy --chat CHAT_ID [--mode auto|manual|inherit]", "Read or persist a per-chat media policy; returns JSON.", "auto downloads media on future deliveries, including delivered history; manual requires an explicit download; inherit follows the Watsagent default: the 'Also save photos, videos and files' setting (on unless unticked), or --download-media / WASYNC_DOWNLOAD_MEDIA, which forces it on. Omit --mode to read the saved policy. This setting persists across restarts and does not bulk-download older archived messages or enable capture."},
	{"media download", "media download --chat CHAT_ID --message-id MESSAGE_ID", "Queue a one-time attachment download; returns JSON.", "Requires a running connected tui or serve owner with its command channel, enabled capture, and retained download metadata. Does not change the saved policy. Older archives may lack the metadata, and WhatsApp may no longer serve the attachment."},
	{"send", "send --to CHAT_ID [--text TEXT] [--file PATH] [--type image|video|document]", "Explicitly send a text message or local attachment.", "At least --text or --file is required. With a file, --text is the caption and --type defaults to document; image supports JPEG/PNG; video sends a playable clip and supports MP4 with H.264 video and AAC audio up to 64 MiB. A video's preview is a frame taken with ffmpeg when it is installed, otherwise a plain frame. Reuses a running owner or connects with the saved session. A server acknowledgement is not proof of recipient delivery; do not automatically retry uncertain sends."},
	{"reply", "reply --chat CHAT_ID --message-id MESSAGE_ID --text TEXT [--mention USER_JID ...]", "Quote an archived message in a reply.", "The target must already be in the local archive of that chat. --mention (repeatable, up to 20) takes a user JID such as 123456789@s.whatsapp.net and the text must contain @123456789 so the mention is visible. Reuses a running owner or connects with the saved session. A server acknowledgement is not proof of recipient delivery; do not automatically retry uncertain sends."},
	{"react", "react --chat CHAT_ID --message-id MESSAGE_ID (--emoji EMOJI|--remove)", "React to an archived message, or clear your reaction.", "The target must already be in the local archive of that chat. --emoji takes one emoji; --remove clears the reaction you gave earlier; give exactly one of them. WhatsApp keeps one reaction per person per message, so a new emoji replaces the old one. Reuses a running owner or connects with the saved session. A server acknowledgement is not proof of delivery; do not automatically retry uncertain sends."},
	{"edit", "edit --chat CHAT_ID --message-id MESSAGE_ID --text TEXT", "Replace the text of one of your own sent messages.", "The target must already be in the local archive of that chat, be a text message you sent, and still be inside WhatsApp's edit window (about 20 minutes after it was first sent); otherwise nothing is sent and the error says why. Reuses a running owner or connects with the saved session. A server acknowledgement is not proof that recipients saw the change; do not automatically retry uncertain sends."},
	{"clean", "clean --chat CHAT_ID (--message-id MESSAGE_ID|--all)", "Request deletion from the local archive only.", "Requires a running owner. Returns an approval request without deleting anything. A human must approve through the TUI or interactive actions approve; there is no --yes."},
	{"delete", "delete --chat CHAT_ID --scope everyone --message-id MESSAGE_ID\n       wasync delete --chat CHAT_ID --scope my-whatsapp-chat", "Request a WhatsApp deletion with human approval.", "everyone requests revocation of your own message, subject to WhatsApp limits. my-whatsapp-chat deletes your WhatsApp chat state and leaves the local archive. Requires a running owner and subsequent human approval; there is no --yes."},
	{"actions", "actions list | status|approve REQUEST_ID", "Inspect or interactively approve a destructive request or an agent's request to send a message.", "Requires the running owner's command channel. REQUEST_ID is the 32-character hexadecimal ID returned by clean or delete, or printed by wasync-axi send-request."},
	{"actions list", "actions list", "List the requests waiting for you, with what each asks for.", "Requires an interactive terminal and the running owner's command channel. Shows the agent, the chat and the message it asks to send, so run it yourself; the serve console line carries only the agent name and request ID."},
	{"actions status", "actions status REQUEST_ID", "Read the status of a pending or completed request as JSON.", "Does not approve or execute the request."},
	{"actions approve", "actions approve REQUEST_ID", "Ask a human to approve a pending destructive request or an agent's send request.", "Requires an interactive terminal and a typed confirmation. Agents cannot bypass confirmation with --yes. An agent's send request shows the agent, the chat and the whole message; approving sends exactly that message once."},
	{"approvals", "approvals", "Open the approval page in your browser.", "Shows, without a terminal, the messages agents are asking to send, each approved on its own, and your own delete confirmations. Needs the TUI or serve running. The link works once for two minutes. Each approval still asks for Touch ID or your password (macOS) or Windows Hello or your password (Windows) and names exactly what you are approving; where this computer cannot show that prompt, the page only lists requests. The link is never printed."},
	{"web", "web", "Open the web app in your browser.", "Shows the chats Watsagent is syncing and their recent messages, and lets you choose which chats to sync. Needs the TUI or serve running. The link works once for two minutes and is never printed. The page shows message text, so open it only on a computer you trust."},
	{"tailnet", "tailnet allow --host NAME --login LOGIN | off | status", "Open the web app from your other computers on your Tailscale network.", "Watsagent keeps listening on loopback only; tailscale serve on this computer forwards HTTPS on its tailnet name to it. allow names the tailnet host name and the Tailscale login that counts as you, each once; it needs an interactive terminal, typing ALLOW and, where available, the system prompt; there is no --yes. Only the web app is served there, never the API. Requests with another host, without the allowed login, or through Tailscale Funnel are refused. Approvals, giving an agent more power and start at login need a passkey on the other device, set up once with a one-time code from the web app's Set up page on this computer; until then they need this computer. off stops it at once and forgets those devices; status shows the setting."},
	{"status", "status", "Inspect saved local pairing state and cached groups.", "Does not check network connectivity. Works from any folder: if another Watsagent (serve, the TUI or run) owns the data directory, status is read from that one and says which one it asked (kind, PID and data directory). For read-only agent queries while capture runs, prefer query status."},
	{"query", "query groups|chats|messages|search|status", "Read-only JSON queries for agents, without an API or WhatsApp connection.", "Use help query messages or help query search for filters and pagination. All results are JSON; exit codes: 0 success (including empty items), 1 error, 130 cancellation. Queries never download media. Also: query version, message, thread, changes, checkpoint and doctor (see help query COMMAND). --v1 on groups, chats, messages, search, status and message emits the versioned v1 envelope; version, thread, changes, checkpoint and doctor always use it."},
	{"query groups", "query groups [--enabled] [--json]", "Read cached group summaries as JSON.", "--enabled restricts results to enabled groups. No WhatsApp connection or running owner required."},
	{"query chats", "query chats [--enabled] [--json]", "Read cached group and direct-chat summaries as JSON.", "--enabled restricts results to enabled chats. No WhatsApp connection or running owner required. --v1 emits the v1 envelope; with --v1, --match QUERY resolves a chat by JID or name (v1 only)."},
	{"query messages", "query messages --chat CHAT_ID [--since RFC3339] [--until RFC3339] [--sender SENDER_ID] [--limit N] [--cursor CURSOR] [--json]", "Read archived messages as paginated JSON, newest first.", "--group is a legacy alias for --chat; do not combine them. --since is inclusive, --until exclusive. --limit is 1 to 200 (default 50). Reuse next_cursor with identical filters; empty items is success. Never downloads attachments."},
	{"query search", "query search PHRASE [--chat CHAT_ID] [--since RFC3339] [--until RFC3339] [--sender SENDER_ID] [--limit N] [--cursor CURSOR] [--json]", "Search archived text and captions using SQLite FTS; returns JSON.", "Quote PHRASE as one argument (maximum 1024 bytes). --group is a legacy alias for --chat. Dates are inclusive --since and exclusive --until; --limit is 1 to 200 (default 50). Pass next_cursor with identical filters. Does not index document bodies or download media. --v1 emits the v1 envelope; with --v1, --context N (0 to 5) adds messages before and after each hit (v1 only)."},
	{"query status", "query status [--json]", "Read persisted sync observations as JSON.", "Current network connectivity is unknown; reconnects do not prove missed messages were recovered."},
	{"query version", "query version [--json]", "Report API, build and archive schema versions as a v1 envelope.", "Report API, build and schema versions as a v1 envelope without opening the archive for writes. Always emits the v1 envelope; --v1 is accepted and ignored."},
	{"query message", "query message --ref REF [--v1] [--json]", "Read one archived message by its stable reference; returns JSON.", "REF is an account-scoped m1_... reference from v1 results. References survive restarts, purge and re-capture; local row ids do not. Expired content is never returned; revoked messages return their tombstone. With --v1 the data is the v1 message shape (legacy fields plus ref and chat_kind)."},
	{"query thread", "query thread --ref REF [--before N] [--after N] [--json]", "Read a message with surrounding context from its chat as a v1 envelope.", "Returns REF as anchor with up to --before earlier and --after later messages (0 to 20 each, default 5) from the same chat, oldest first. Always emits the v1 envelope. Expired content is never returned; revoked messages return their tombstone."},
	{"query changes", "query changes [--after CURSOR] [--limit N] [--v1] [--json]", "Read the change journal of the current account as a v1 envelope, oldest first.", "Entries list sequence, cursor, op, chat_id, message_id and a message ref, never message content. Pass page.next_cursor (c1_...) to --after; omit --after to start from the oldest retained change. --limit is 1 to 1000 (default 100). cursor_expired means the cursor is older than the 30-day retention or from another archive or account: resnapshot. Offline reads cannot commit checkpoints; commit through the running owner's API (PUT /api/v1/checkpoints/{consumer}, scope observe)."},
	{"query checkpoint", "query checkpoint --consumer NAME [--v1] [--json]", "Read a consumer's committed change-journal checkpoint as a v1 envelope.", "NAME is 1 to 64 characters of a-z, 0-9 and -. Read only: committing is a write and goes through the running owner's API (PUT /api/v1/checkpoints/{consumer}, scope observe)."},
	{"query doctor", "query doctor [--json]", "Report installation, data directory, archive, pairing, owner and agent checks as a v1 envelope.", "Each check is pass, warn or fail with a fix command. Never connects to WhatsApp or the network and never creates or changes files. An owner is detected by probing device.lock without holding it; its live connection state is available only from GET /api/v1/health/deep."},
	{"agents", "agents grant|list|revoke", "Manage scoped credentials for agents using the local /api/v1.", "Human only: grant and revoke must be run by a human in an interactive terminal and require typing the client name; there is no --yes, and none of these commands is available over the API. They edit agents.json in the data directory, work whether or not an owner is running (a running owner reloads changes), and never connect to WhatsApp. Use help agents grant, help agents list, or help agents revoke."},
	{"agents grant", "agents grant NAME [--scope S1,S2] [--chat NAME ...] [--synced-chats] [--expires DURATION] [--rate N]", "Create a scoped agent credential; human only, interactive terminal required.", "NAME is 1-32 characters of a-z, 0-9 and -. Scopes: read.chats, read.messages, read.media, observe, send, react, edit.own, chat.state, group.admin, capture.manage, export (default read.chats,read.messages). There is no destructive scope. send, react, edit.own, chat.state, group.admin and capture.manage need a chat list: normally use --synced-chats, which lets the client use every chat you sync in Watsagent, now and later; to message any other chat or a new number it asks (wasync-axi send-request) and you approve each message. --chat (repeatable) pre-approves a chat by name (shown with its JID and confirmed by you) or by JID. --rate is requests per minute (default 60); omit --expires for no expiry. grant offers to save the credential where wasync-axi reads it; if you decline it is printed once; only its hash is stored. Legacy api.token, send.token and approve.token are never accepted as agent credentials."},
	{"agents list", "agents list [--json]", "List agent clients, scopes and limits.", "Never prints credentials or hashes. Does not require an interactive terminal."},
	{"agents revoke", "agents revoke NAME", "Revoke an agent credential; human only, interactive terminal required.", "Requires typing the client name to confirm; there is no --yes. A running owner reloads the change."},
	{"webhooks", "webhooks add|list|remove|test|deadletter", "Push identifier-only change notifications to HTTPS endpoints.", "Human only: every subcommand (add, list, remove, test, deadletter) must be run by a human in an interactive terminal; there is no --yes, no agent scope, and no API route. Events never carry message text; receivers fetch content through the scoped /api/v1. Delivery runs while tui or serve is running. Use help webhooks add, help webhooks list, help webhooks remove, help webhooks test, or help webhooks deadletter."},
	{"webhooks add", "webhooks add NAME --url https://HOST/PATH [--chat CHAT_JID ...] [--op OP,OP]", "Register a webhook endpoint and print its signing secret once; human only.", "HTTPS with a public hostname only; loopback, private, link-local, carrier-grade NAT and metadata addresses are refused, redirects are not followed. --chat (repeatable) and --op limit events. Requires typing the endpoint name; there is no --yes. The secret is also stored in webhooks.json, readable only by your OS user."},
	{"webhooks list", "webhooks list [--json]", "List webhook endpoints, filters and status.", "Never prints signing secrets. Requires an interactive terminal because endpoint URLs may carry tokens."},
	{"webhooks remove", "webhooks remove NAME", "Stop delivery to an endpoint and delete its secret; human only.", "Requires typing the endpoint name; there is no --yes. A running owner reloads the change."},
	{"webhooks test", "webhooks test NAME", "Send a signed ping event to an endpoint now; human only.", "Uses the same SSRF-guarded sender as delivery and reports the outcome. Requires an interactive terminal."},
	{"webhooks deadletter", "webhooks deadletter [NAME] [--json] [--clear]", "List events that could not be delivered, or empty the list.", "Entries are identifiers and outcomes only. Requires an interactive terminal because entries include endpoint URLs and chat IDs."},
	{"version", "version", "Show installed build information.", "Also available as wasync --version."},
	{"help", "help [COMMAND [SUBCOMMAND]]\n       wasync help --json", "Discover all commands without connecting or opening the archive.", "Use wasync COMMAND [SUBCOMMAND] --help as an alternative. --json emits a versioned command catalog, root help, and query conventions. Global flags precede the command."},
}

// extendedHelp appends a command's full reference text to its catalog help.
var extendedHelp = map[string]string{
	"query message":    queryMessageUsage,
	"query thread":     queryThreadUsage,
	"query changes":    queryChangesUsage,
	"query checkpoint": queryCheckpointUsage,
	"query doctor":     queryDoctorUsage,
	"agents":           agentsUsage,
	"agents grant":     agentsUsage,
	"agents list":      agentsUsage,
	"agents revoke":    agentsUsage,

	"webhooks":            webhooksUsage,
	"webhooks add":        webhooksUsage,
	"webhooks list":       webhooksUsage,
	"webhooks remove":     webhooksUsage,
	"webhooks test":       webhooksUsage,
	"webhooks deadletter": webhooksUsage,

	"tailnet": tailnetUsage,
}

func (a *App) printHelp(path string) error {
	return a.writeHelp(a.Out, path)
}

func (a *App) writeHelp(out io.Writer, path string) error {
	if path == "" {
		_, err := fmt.Fprint(out, usage)
		return err
	}
	for _, command := range commandCatalog {
		if command.Path == path {
			_, err := fmt.Fprintf(out, "Usage: %s %s\n\n%s\n\n%s\n\nGlobal flags precede the command. See %s help for global flags.\n", brand.Command, publicText(command.Usage), publicText(command.Description), publicText(command.Details), brand.Command)
			if extended := extendedHelp[path]; err == nil && extended != "" {
				_, err = fmt.Fprint(out, "\n"+publicText(extended))
			}
			return err
		}
	}
	return fmt.Errorf("unknown help topic %q; run %s help --json to list commands", path, brand.Command)
}

// Recognize explicit help paths before configuration validation or local I/O.
// Only interpret a trailing help flag when all preceding arguments are command
// path words; a value such as `send --text --help` must remain a literal value.
func (a *App) dispatchHelp(args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	if args[0] == "help" {
		if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
			return true, a.printHelp("help")
		}
		if len(args) == 2 && args[1] == "--json" {
			return true, json.NewEncoder(a.Out).Encode(struct {
				SchemaVersion int           `json:"schema_version"`
				RootHelp      string        `json:"root_help"`
				QueryHelp     string        `json:"query_help"`
				Commands      []commandHelp `json:"commands"`
			}{1, usage, publicText(queryUsage), publicCatalog()})
		}
		return true, a.printHelp(strings.Join(args[1:], " "))
	}
	last := args[len(args)-1]
	if last != "--help" && last != "-h" {
		return false, nil
	}
	for _, arg := range args[:len(args)-1] {
		if strings.HasPrefix(arg, "-") {
			return false, nil
		}
	}
	path := strings.Join(args[:len(args)-1], " ")
	for _, command := range commandCatalog {
		if command.Path == path {
			return true, a.printHelp(path)
		}
	}
	// A positional argument may precede --help (notably query search PHRASE).
	// Let the command's parser distinguish its arguments from command path words.
	return false, nil
}

// The flag package emits usage both for explicit help and for parse failures.
// Buffer it until the result is known so successful help goes to stdout and
// invalid invocations leave stdout clean for machine-readable command results.
func (a *App) parseFlags(f *flag.FlagSet, args []string) error {
	var output bytes.Buffer
	original := f.Output()
	f.SetOutput(&output)
	defer f.SetOutput(original)
	err := f.Parse(args)
	destination := a.Err
	if errors.Is(err, flag.ErrHelp) {
		destination = a.Out
	}
	_, writeErr := io.Copy(destination, &output)
	if writeErr != nil {
		return writeErr
	}
	return err
}
