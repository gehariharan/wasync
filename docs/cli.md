# The Watsagent command line

Everything Watsagent does can be driven from the `watsagent` command. `wasync` still works and prints the new name. This page covers the commands in
more depth than the [README](../README.md#command-line). The built-in help is always the
authoritative reference for the installed version.

## Finding commands

Help never opens the archive or connects to WhatsApp. It is written to stdout and exits
successfully:

```sh
watsagent help                      # global flags and command overview
watsagent help query messages        # detailed help for any command path
watsagent media policy --help        # equivalent command-specific help
watsagent help --json                # versioned command catalog, usage and notes, for agents
```

Global flags such as `--data-dir`, `--timeout`, `--api-addr` and `--no-api` must come before the
command.

## One running Watsagent owns the data

Only one Watsagent process owns a data directory and its WhatsApp connection: `watsagent serve`, the
`watsagent setup` page, the [terminal UI](tui.md) (`watsagent`, `watsagent tui`, `watsagent run`), or the
login item. Any other command, run from any folder, either works through that owner or says
exactly which Watsagent it is (its kind, PID, how it was started, the data directory and its API
address) and the command that stops it, `watsagent stop`. `status`, `logout`, `groups`, `chats`,
`sync`, `send` and the other owner commands go through the running owner over its authenticated
loopback channel; `login`, `serve`, `setup`, `tui` and `run` cannot start a second one. `query`
commands read the archive directly and work with or without an owner. Never delete the lock
file to bypass an active process or run copies of the same device credentials concurrently.

Use the same `--data-dir` and `--api-addr` as the owning process. `--no-api` disables that
cooperation; stop the owner with `watsagent stop` before running a command that needs the device
lock. The commands find the owner from `owner.json`, so they work even when the owner was
started with a different `--api-addr`.

`watsagent stop` stops the owner (a `serve` started by hand or by the login item, the setup page,
the terminal UI or `run`) cleanly and waits until the data directory is free. It asks the owner
through its local API, signed with the approval credential. When the owner runs without the API,
or the approval credential cannot be read (on macOS, a shell outside your desktop session, such
as SSH, cannot open the Keychain), it asks the owner's process to shut down as Ctrl-C would,
which works only for a Watsagent running as your own user (on Windows, end the process it names).
It does not unlink the phone and does not remove the login item (`watsagent service uninstall` does). Nothing restarts it by itself until
your next login; `watsagent service restart` starts the login item's Watsagent again at once, after a
stop or an upgrade, and also moves a Watsagent running in a terminal to the background.

To unlink from the CLI, run `watsagent logout` from any folder. While an owner is running, logout
goes through it: it says which owner it used, unlinks the device, and that owner then stops,
because it cannot capture without a linked phone. Run `watsagent setup` or `watsagent login`
afterwards to pair a new phone; nothing needs to be killed. Unlinking and stopping are signed
with the approval credential, not the sending credential, so something that can only send
messages cannot unlink the phone or stop capture. Logout preserves archived data and reports a
failed remote unlink as an error.

## Working without a browser or terminal UI

```sh
watsagent login --select=false
watsagent groups list
watsagent groups enable GROUP_ID
# Or explicitly opt in to all currently discovered groups:
watsagent groups enable --all
watsagent sync --wait 30s
watsagent sync --chat GROUP_ID --history --wait 60s
watsagent query messages --chat GROUP_ID
watsagent query search --chat GROUP_ID "keyword"
watsagent serve
```

`sync` connects for a bounded observation window (0–60 seconds), refreshes group
metadata, captures enabled chats, and returns JSON. `--history` queues best-effort
older-message requests; enabling a chat already queues its initial history.
History requires a known message anchor and may remain pending after the command
ends; use `serve` for continuous capture and history processing. This is event
observation, not a complete cloud download or a guarantee that the latest server
message or every downtime message has arrived. Direct chats become discoverable
when WhatsApp supplies their metadata; they are disabled by default. See
[History and capture](history.md).

`watsagent groups enable --all` and `watsagent groups disable --all` act on all cached groups; newly
discovered groups remain disabled. `watsagent chats list|enable|disable` does the same for group
and direct chats.

### Diagnostic login and status

In an interactive terminal, plain `watsagent login` pairs (or reuses the saved session), caches
your groups and then opens the terminal UI, which captures enabled chats. `--select=false` or
`--observe` keep diagnostic output instead; without a terminal, `login` always prints the group
table and exits. Log lines go to `wasync.log` in the data directory during an interactive login.

```sh
watsagent login --select=false
watsagent groups list
watsagent groups list --refresh --json
watsagent groups enable '123456789@g.us'
watsagent groups disable '123456789@g.us'
watsagent status
watsagent --timeout 5m login --select=false --observe 60s
watsagent logout
```

Cached list and preference commands open no WhatsApp connection. `--refresh`
connects only to refresh discovery. `status` inspects local state (through the running owner
when there is one); it cannot tell whether the saved device was revoked remotely, except that it
names a permanent disconnect (such as WhatsApp unlinking this computer) that a running Watsagent
recorded. Observation
counts all received events but discards bodies, even for enabled chats.

## Reading the archive (agent CLI queries)

`query` commands are read-only JSON interfaces:

```sh
watsagent query groups --enabled
watsagent query chats --enabled
watsagent query messages --chat '123456789@g.us' --limit 50
watsagent query search "meeting" --chat '123456789@g.us'
watsagent query messages --chat '123456789@g.us' \
  --since 2026-10-01T00:00:00Z --until 2026-10-02T00:00:00Z \
  --sender '123456789@lid'
watsagent query status
watsagent query --help
```

`--group` is a legacy alias for `--chat`; do not combine them. Newer queries emit the versioned v1
envelope (`--v1` opts existing queries in):
`query version`, `query message --ref REF`, `query thread --ref REF [--before N]
[--after N]`, `query chats --v1 --match QUERY`, `query search PHRASE --v1
--context N`, `query changes [--after CURSOR] [--limit N]`, `query checkpoint
--consumer NAME` and `query doctor`. `Watsagent help COMMAND` documents each one.

All query results are JSON on stdout by default; `--json` is also accepted for
explicit agent invocations. Diagnostics go to stderr. Exit codes are 0 for
success (including empty results), 1 for errors and 130 for cancellation. For v1
envelopes and matching totals, see the [interface contract](architecture/axi-contract.md#response-envelope-v1-only).
Legacy group results contain `account_id` and `items`. Legacy message/search
results also contain `next_cursor`. Pass a nonempty cursor as `--cursor 'VALUE'` with the same filters
to retrieve the next page. Page size is 1–200, default 50; newest messages come
first, with stable ordering for equal timestamps. Cursors for the CLI and API
are separate formats. CLI cursors contain no secrets and are scoped to the
current account and filters; they are not an authorization mechanism.

Search uses literal phrase matching with SQLite FTS5. A chat is required for
`messages` and optional for `search`. `--since` is inclusive and `--until` is
exclusive; timestamps are RFC3339. Query output uses the same message and group
fields as the API. Expired and pending messages are excluded; revoked messages
have empty bodies. Disabled chats retain query access to their existing archive.

Queries open the existing archive in SQLite read-only mode, using normal WAL
coordination to see ongoing commits. They acquire no device lock, open no
WhatsApp connection, require no API/token, run no migrations, and create no
credentials. Missing or incompatible archives produce an actionable error;
start the matching version of Watsagent (`watsagent serve` or the terminal UI) once to create or
migrate the archive. `--data-dir` and `WASYNC_DATA_DIR` select the same archive as other commands:

```sh
watsagent --data-dir /absolute/path/to/private/watsagent query groups
```

Each group in `query groups` carries `potential_account_gaps` (every gap the account has
had, the same for all chats) and `potential_chat_gaps` (only those that overlap the time
capture has been on for that chat). `sync_enabled` is the capture state; a chat whose
capture is on only so an agent's approved number list sees replies, not because you synced
it, also carries `list_capture: true`, and connected agents do not get it. `query status` reports persisted archive counts,
capture timestamps, history observations and potential gaps. Its `connection` is `unknown`: an
unfinished capture run or recent heartbeat cannot prove that capture is currently
running or connected. The exception is a permanent disconnect that a running Watsagent recorded
(for example WhatsApp unlinking this computer): then `connection` names it (`unlinked`,
`session_replaced`, `temporarily_restricted`, `client_outdated` or `attention_required`), and
`disconnect_reason`, `disconnected_at` and `disconnect_summary` say what happened and since when,
until WhatsApp connects again. Querying works with capture stopped, but the archive only
updates while capture is active. Pagination reads the live archive rather than a
frozen snapshot and is not a complete replication feed.

## Direct chats and contact names

Direct chats are discovered from WhatsApp history and live events; there is no
promise of a complete server-side inbox listing. Metadata is cached with capture
disabled. Phone-number JIDs (`...@s.whatsapp.net`) and privacy/LID JIDs (`...@lid`)
may represent the same person and are retained as supplied by WhatsApp; do not
assume they have already been merged.

A direct chat's name is the one WhatsApp would show: your address-book full name,
then first name, then the person's own profile (push) name, then a business name,
then the number. Names come from whatsmeow's contact store, which WhatsApp fills
through the linked-device contact sync, and from contact, push-name and
business-name events; `@lid` chats are looked up through whatsmeow's LID-to-phone
mapping. They are refreshed on every connect and when a contact changes (a failed
refresh never stops message capture; it is retried on the next such event), and appear
in `query chats` (including `--v1 --match`, which is case-insensitive and matches
part of a name), the web app, the terminal UI, the local API and `watsagent-axi`. Names are
personal data: they are stored in the local archive only, never logged, and
`watsagent-axi` prints them as untrusted. A contact you have not saved and who has
never messaged you keeps its number as its name.

```sh
watsagent chats list
watsagent chats enable '15551234567@s.whatsapp.net'
watsagent query chats --enabled
watsagent query messages --chat '15551234567@s.whatsapp.net'
watsagent query search 'meeting' --chat '15551234567@s.whatsapp.net'
```

## Sending, replying, reacting and editing

Watsagent posts to a conversation only when asked: each `send`, `reply`, `react` or `edit`
invocation acts once, as you. (Agents use the same operations through `watsagent-axi`; see
[Agents](agents.md#what-agents-can-do).) You can also write from the web app's Chats page.

```sh
# Each invocation explicitly sends one conversation message.
watsagent send --to '123456789@g.us' --text 'Hello'
watsagent send --to '15551234567@s.whatsapp.net' --text 'https://example.com'
watsagent send --to '123456789@g.us' --file ./photo.png --type image --text 'Caption'
watsagent send --to '15551234567@s.whatsapp.net' --file ./report.pdf --type document
watsagent send --to '15551234567@s.whatsapp.net' --file ./explainer.mp4 --type video --text 'Caption'
```

Sending supports text/URLs, JPEG/PNG images, videos and documents. WhatsApp determines
which sizes and formats it accepts; Watsagent adds no fixed file-size cap for images and
documents (see [Media](media.md#media-size)). The default attachment type is document. Rich
link-preview generation is not implemented.

`--type video` sends a clip that plays in the chat, with `--text` as its caption. It accepts
an MP4 file with H.264 video and, when it has sound, AAC audio, up to 64 MiB, the most
WhatsApp's linked devices send as a playable video; anything else is refused before anything
is sent, with a message saying what to change (for example
`ffmpeg -i IN -c:v libx264 -c:a aac -movflags +faststart OUT.mp4`). Send a larger or
different file with `--type document`, where it arrives as a file. Watsagent reads the clip's
length and shape from the file itself. Its preview picture is a frame taken with `ffmpeg`
when it is installed (it is optional, looked up on `PATH` and in the usual Homebrew and system
folders), otherwise a plain dark frame; the video plays the same either way.
Output is JSON with `result.status` and `result.message_id`. A server acknowledgement
is not proof of delivery or reading. An unknown outcome must be checked in WhatsApp
before retrying. Watsagent does not add an application retry loop; whatsmeow may retry
the same protocol frame using its existing message ID.

When an owner runs, `send` reuses its authenticated local API. Supply the same `--api-addr`
if you changed the default. With `--no-api`, stop the owner before sending. When no owner runs,
`send` acquires the device lock, reuses the paired session and closes it after the request. No
test sends real messages automatically. Read-only `query` commands never send messages.

### Replies

`watsagent reply` quotes an archived message and can mention people. The target
must already be in the local archive of that chat (a disabled or purged chat
cannot be replied into), and it must not be deleted or a reaction.

```sh
watsagent reply --chat '123456789@g.us' --message-id 'ABCDEF123' --text 'On my way'
watsagent reply --chat '123456789@g.us' --message-id 'ABCDEF123' \
  --text 'Can you check this, @15551234567?' --mention '15551234567@s.whatsapp.net'
```

Each `--mention` (repeatable, up to 20) is a user JID, and the text must contain
`@NUMBER` for it, not followed by another letter or digit, so a mention is never
invisible. Like `send`, `reply` reuses a
running owner or connects with the saved session, sends exactly once and prints
`result.status`, `result.message_id` and `result.target_message_id` as JSON.
Quoted text is copied into the reply only when the target is a text message.

### Reactions

```sh
watsagent react --chat '123456789@g.us' --message-id 'ABCDEF123' --emoji '👍'
watsagent react --chat '123456789@g.us' --message-id 'ABCDEF123' --remove
```

`react` sets your reaction on an archived message, or clears it with `--remove`;
give exactly one of `--emoji` and `--remove`. WhatsApp keeps one reaction per person
per message, so a new emoji replaces the old one. `--emoji` must be a single emoji
(words, plain digits and ASCII punctuation are refused). The target rules, owner reuse
and one-attempt behaviour are the same as for `reply`. Your own sent reactions are archived
like incoming ones, including removals.

### Editing your own messages

```sh
watsagent edit --chat '123456789@g.us' --message-id 'ABCDEF123' --text 'Meet at 7, not 6'
```

`edit` replaces the text of a message you sent. Watsagent refuses, before connecting or
sending anything, a message that is someone else's, is not plain text (media captions
cannot be edited), was deleted, or was first sent more than WhatsApp's edit window ago
(about 20 minutes, counted from the original send; later edits do not extend it). The
error says which rule applied. Your edit is archived like one made on your phone, so
`edited_at` and the new text appear in queries.

The signed owner routes these commands use are listed in [Local API](api.md#signed-owner-routes).

## Cleanup, deletion and media

- `watsagent clean` and `watsagent delete` only queue requests that a person approves; see
  [Cleanup and deletion](cleanup-and-deletion.md).
- `watsagent media policy` and `watsagent media download` control attachment downloads; see
  [Media](media.md).
