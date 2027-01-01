# Watsagent

Watsagent keeps a private archive of the WhatsApp chats you choose, on your own computer, and lets
you and the AI agents you trust read it, and send messages only where you allow.
The command is `watsagent`. `wasync` still works and prints the new name.
Setting names still start with `WASYNC_`.

It links to your WhatsApp account as a linked device (like WhatsApp on a desktop), stores the
chats you pick in a local SQLite database, and keeps capturing new messages while it runs. You
use it from a local web app in your browser, from the command line, or through an HTTP API on
your own computer. Agents such as Claude Code, Codex and OpenCode use it through a small
companion command, **`watsagent-axi`** (`wasync-axi` still works and prints the new name). In the normal setup an agent uses the chats you sync, and
anything it wants to send elsewhere waits for you to approve it on your own computer. Nothing
goes to a cloud service, agents can never delete anything, and every cleanup or deletion needs a
person's confirmation.

Watsagent is written in Go on top of [whatsmeow](https://github.com/tulir/whatsmeow). It is an
unofficial client; see [Using an unofficial client](docs/data-and-security.md#using-an-unofficial-client).

## Ways to use it

| You want to | Use | Details |
| --- | --- | --- |
| Link WhatsApp, pick chats, read and write messages, approve agents | The web app: `watsagent setup` the first time, then `watsagent web` | [The web app](#the-web-app) |
| Keep Watsagent syncing in the background | `watsagent serve`, or start it at login with `watsagent service install` | [Running in the background](#running-in-the-background) |
| Script it from a terminal | `watsagent query …`, `watsagent send …` and the other commands | [Command line](#command-line), [docs/cli.md](docs/cli.md) |
| Let an AI agent read (and, if you allow, write) | `watsagent-axi`, or the Codex plugin | [Agents](#agents), [docs/agents.md](docs/agents.md) |
| Connect your own program | The local HTTP API and webhooks | [Local API and webhooks](#local-api-and-webhooks) |
| Browse in a terminal | The terminal UI (`watsagent`), which is being retired | [Terminal UI](#terminal-ui) |

## Install

### Install a prebuilt package

Prebuilt downloads are on the [Releases page](https://github.com/gehariharan/wasync/releases).
You do not need Go or a compiler.

| Platform | Download | How |
| --- | --- | --- |
| macOS 15+ (Apple Silicon or Intel), the Watsagent app | `wasync_VERSION_darwin_arm64.dmg` / `_amd64.dmg` | Drag Watsagent to Applications, eject the Watsagent disk, then open Watsagent from Applications or Spotlight ([the Watsagent app](docs/desktop.md)) |
| macOS 15+ (Apple Silicon or Intel), the command only | `wasync_VERSION_darwin_arm64.pkg` / `_amd64.pkg` | Open the package and follow Installer |
| Linux x86-64 or ARM64, glibc 2.35+ | `wasync_VERSION_linux_amd64.tar.gz` / `_arm64.tar.gz` | Extract and run `./install.sh` |
| Windows 10/11 x64 | `wasync_VERSION_windows_amd64-setup.exe` or `.zip` | Per-user Setup of the Watsagent app, or portable ZIP ([Windows](docs/windows.md)) |

Each release has a `checksums.txt` with SHA-256 hashes. Upgrades keep your archive, chat choices
and pairing. Platform details, signing, checksums and the Microsoft Store edition are in
[docs/install.md](docs/install.md) and [docs/windows.md](docs/windows.md).

### AXI for agents

`watsagent-axi` ("AXI for agents") is the command agents use to work with your archive. The Watsagent
app (the macOS disk image and Windows Setup) always carries it, and the macOS `.pkg` and the
Linux `./install.sh` always install it next to Watsagent; the Windows ZIP includes it. On Homebrew
it is a separate formula, and the Microsoft Store edition does not include it. Both programs
come from the same release. Installing it never changes your agents' settings: it stays
inactive until you connect an agent from Watsagent's **Connect an agent** step. It was previously
called `whatsapp-axi`, which still works as an alias. See
[docs/install.md](docs/install.md#axi-for-agents-watsagent-axi).

### Homebrew installation

The repository is also the Homebrew tap. On macOS, install the signed app and, if you want it,
the agent command:

```sh
brew tap --custom-remote gehariharan/tap https://github.com/gehariharan/wasync.git
brew trust --cask gehariharan/tap/watsagent   # only on Homebrew versions with tap trust
brew install --cask gehariharan/tap/watsagent
brew install gehariharan/tap/watsagent-axi    # optional: AXI for agents
```

On Linux, Homebrew builds both from source:

```sh
brew tap --custom-remote gehariharan/tap https://github.com/gehariharan/wasync.git
if brew help trust >/dev/null 2>&1; then brew trust --formula gehariharan/tap/watsagent; fi
brew install gehariharan/tap/watsagent-axi
```

Existing users of the former standalone tap should run the `brew tap --custom-remote` command
once to migrate. Upgrading, trust and PATH details are in [docs/install.md](docs/install.md#homebrew).

## Pair your phone

```sh
watsagent setup
```

`watsagent setup` starts Watsagent and opens the setup steps in your browser (the
[Watsagent app](docs/desktop.md) opens the same steps in its window). The very first time, a
welcome screen says that Watsagent is an independent project, not made by WhatsApp or Meta, and
waits for **I understand**. Then four steps:

1. **Link.** Scan the QR code with WhatsApp on your phone (*Settings → Linked devices → Link a
   device*). The code refreshes by itself; if it expires, the page offers **Get a new code**.
   Once linked, choose how you will use Watsagent: **For my AI agents only** (the default: Watsagent
   hides its own chat screens and opens on Home) or **Also read my chats here**. You can change
   it later in Settings.
2. **Chats.** Switch on the chats Watsagent should keep on this computer, with search and Syncing,
   Groups and People tabs. Nothing else is archived, and agents see none of them until you
   connect one. Untick **Save photos, videos and files** to keep text only.
3. **Keep running.** Turn on **Start when I log in** (macOS and Windows). It adds a login
   item for your account only, with no administrator rights, that runs `watsagent serve` (or, when
   the [Watsagent app](docs/desktop.md#start-when-i-log-in) started Watsagent, opens the app). Turning
   it on or off asks nothing, and only works on the computer running Watsagent.
4. **Agent** (optional). Pick ChatGPT & Codex, Claude Code or Claude Desktop. **What this
   changes** shows the exact lines Watsagent will add to that app's own settings file. When you
   press **Connect** and confirm, Watsagent gives the app its own credential (read, reply and react
   in every chat you sync, now and later; editing is off; to message any other chat or a new
   number it asks you to approve each message), saves it where only that app's WhatsApp tools
   read it, keeps a copy of the settings file, and adds the tools; for Codex it also adds the
   WhatsApp plugin. Restart the app, and the page shows when it last called Watsagent.
   **Disconnect** takes the entry out and revokes the credential. For any other app, pick
   **Another app**: Watsagent creates a credential with the same abilities, saves it straight to where
   `watsagent-axi` reads it, never showing it, and shows the block to paste into the app.

Connecting an agent widens what runs on your behalf, so it asks your computer to confirm (Touch
ID or password on macOS, Windows Hello or password on Windows). Where a computer cannot show
that prompt, the page says so. `setup` keeps running as the active Watsagent until you press
Ctrl-C; if Watsagent is already running, it opens that copy's setup steps.

Watsagent only captures while it is running. Once you enable a chat, Watsagent also asks your phone for
its older messages, best effort. See [History and capture](docs/history.md) for what is stored
and the limits.

## The web app

```sh
watsagent web
```

With Watsagent running, `watsagent web` opens the web app in your browser through a one-time link
that works for two minutes and is never printed. It stays signed in while you use it; if a page
signs you out, press **Sign in** and confirm. Its pages are in the sidebar on the
left (along the bottom on a phone), which also says whether WhatsApp is connected:

- **Home** (when Watsagent is for your AI agents only): what needs your OK (agents asking to send
  a message), your connected agents and the chats they can use. Message text is not shown.
- **Chats** (when you also read your chats here): your synced chats, newest first, beside the open
  chat, with replies, reactions, edits, photos and files. Its header says when an agent can read
  it. Write in the box under the messages (Return sends, Shift-Return starts a new line), or start
  a message to anyone with the pencil (Cmd-N or Ctrl-N in the app); messages you send go out once, as you.
  **Choose chats**, under the list, picks which chats sync, and the open chat's options menu
  chooses how its photos and files download ([Media](docs/media.md)).
- **Approvals**: messages agents are asking to send (also `watsagent approvals`), each approved on
  its own, and your own delete confirmations. Its **Sent** tab lists what you and your agents sent.
- **Agents**: your connected agents, one page each. There you choose whether it may send messages
  or open photos and files, approve a paced list of phone numbers for it, or disconnect it.
  Beside them is the switch that lets agents message anyone for an hour.
- **Settings**: how you use Watsagent, Appearance (Automatic, Light or Dark), start at login, chats
  and media, other devices, updates, where your data is stored, and **Remove Watsagent**.

Open pages follow along by themselves: new messages and requests appear without a reload.

Anything that gives an agent more power asks your computer to confirm, and the operating-system
prompt names exactly what you are approving. Stopping things never needs confirmation. The page
shows message text, so open it only on a computer you trust. Details:
[docs/agents.md](docs/agents.md).

To open it from your other computers on your Tailscale network, turn on `watsagent tailnet allow`
and share it with `tailscale serve`. A device you set up once with a passkey can approve there
too, confirming each time with Touch ID, Face ID or Windows Hello: see
[docs/tailscale.md](docs/tailscale.md).

## Running in the background

`watsagent setup` and `watsagent serve` keep Watsagent running without a window: capturing chats, serving
the web app and the local API, and handling approvals. Only one Watsagent runs per data folder, and
every other command works through it.

```sh
watsagent serve                 # run in the foreground until Ctrl-C (needs a linked phone)
watsagent service install       # run watsagent in the background now and at every login (macOS, Windows)
watsagent service restart       # start it again after watsagent stop or an upgrade
watsagent service status
watsagent status                # pairing state and chats, from the running watsagent
watsagent stop                  # stop the running watsagent cleanly
watsagent logout                # unlink this computer from WhatsApp; the archive is kept
```

`watsagent stop` does not unlink the phone or remove the login item (`watsagent service uninstall`
does). After `logout`, run `watsagent setup` again to link a phone. See
[docs/cli.md](docs/cli.md#one-running-watsagent-owns-the-data).

## Agents

An agent never talks to WhatsApp directly. It uses a credential you create, which carries only
the scopes you chose (read, send, react, edit its own messages, and so on), and Watsagent checks
every request. Reading needs a read scope; replies, reactions and edits need a scope you granted.
No agent scope can delete anything. A connected agent (as below, and as the setup page does)
reads, replies and reacts in every chat you sync in Watsagent, now and later, without asking; you
widen or narrow that by syncing or unsyncing chats. Sending to any other chat or a new number
waits for you to approve that one message. A read-only agent granted without `--synced-chats`
or `--chat` can read every archived chat.

### Set up an agent, start to finish

1. **Install** Watsagent and AXI for agents (see [Install](#install)).
2. **Pair your phone** with `watsagent setup`, and keep Watsagent running (`watsagent serve` or the login
   item) whenever an agent should use it.
3. **Create the agent's credential**, either with **Connect** on the setup page (see
   [Pair your phone](#pair-your-phone): ChatGPT & Codex, Claude Code, Claude Desktop or any
   other named agent), or in a terminal, with any name:

   ```sh
   watsagent agents grant helper --scope read.chats,read.messages,send,react --synced-chats
   ```

   `--synced-chats` lets the agent read, reply and react in every chat you sync in Watsagent, now
   and later. Editing its own messages (`edit.own`) stays off unless you add it. Type the
   agent's name to confirm. Watsagent then offers to save the credential straight into
   watsagent-axi's private credential file; if you decline, it prints it once for
   `WASYNC_AXI_TOKEN` or your agent's secret store.
4. **Check the agent can reach Watsagent:** `watsagent-axi doctor`.
5. **Choose what the agent can use** by syncing chats: in setup or under **Choose chats**, with
   `watsagent chats enable` or `watsagent chats disable`, or in the terminal UI. The agent follows
   your synced chats by itself.
6. **To send to any other chat or a new number, the agent asks**, for example
   `watsagent-axi send-request --to +15551234567 --text "Hello"`. You approve that one message on
   the Approvals page (`watsagent approvals`), or with `watsagent actions list` and
   `watsagent actions approve REQUEST_ID` in a terminal. You see the agent, the chat and the whole
   message; approving sends exactly that message once and gives the agent nothing more.

Revoke an agent any time with `watsagent agents revoke helper`. Pre-approving chats with
`--chat "Family"`, send requests, approved number lists and open sending are covered in
[docs/agents.md](docs/agents.md). The agent command itself is documented in
[axi/README.md](axi/README.md).

### Let your agent set this up

If you use the **Codex desktop app** on macOS or Windows, you can ask Codex to install Watsagent
and set up WhatsApp for you. Paste this into a Codex conversation (the same words on both):

> Set up WhatsApp for me with Watsagent from https://github.com/gehariharan/wasync. Follow the
> "Let your agent set this up" section of its README: install Watsagent and watsagent-axi on this
> computer, add the WhatsApp plugin, then start the setup page by running `watsagent setup`
> through its full installed path, outside the sandbox, as a background process that keeps
> running, and ask for my approval to run it outside the sandbox. Tell me whenever I need to do
> something on my own computer, and tell me to restart Codex only at the very end.

Codex then installs Watsagent and `watsagent-axi`, adds the plugin
(`codex plugin marketplace add gehariharan/wasync`, then `codex plugin add whatsapp@wasync`) and
starts the setup page, asking your approval for each step. You scan the QR code, choose chats,
press **Connect** for the agent, and later approve any message Codex asks to send to a chat
you have not synced. Restart Codex last
so it loads the WhatsApp tools. No tool Codex has can approve anything, create a credential or
read one. **The exact commands for each platform, which Codex follows, are in
[docs/codex.md](docs/codex.md).**

## Command line

`watsagent help` lists every command, and `watsagent help COMMAND` explains one; neither connects to
anything. Global flags such as `--data-dir` go before the command.

### Agent CLI queries

`watsagent query …` reads the archive and prints JSON. It never sends, never changes the archive,
and works whether or not Watsagent is running:

```sh
watsagent query chats --enabled
watsagent query messages --chat '123456789@g.us' --limit 50
watsagent query search "meeting" --chat '123456789@g.us'
watsagent query status
```

Sending is always an explicit command that acts once, as you:

```sh
watsagent send --to '123456789@g.us' --text 'Hello'
watsagent reply --chat '123456789@g.us' --message-id 'ABCDEF123' --text 'On my way'
watsagent react --chat '123456789@g.us' --message-id 'ABCDEF123' --emoji '👍'
watsagent edit --chat '123456789@g.us' --message-id 'ABCDEF123' --text 'Meet at 7, not 6'
```

Chat selection (`watsagent chats`), one-off syncs (`watsagent sync`), media downloads (`watsagent media`)
and cleanup or deletion requests (`watsagent clean`, `watsagent delete`, which a person must approve)
are covered in [docs/cli.md](docs/cli.md), [docs/media.md](docs/media.md) and
[docs/cleanup-and-deletion.md](docs/cleanup-and-deletion.md).

## Local API and webhooks

While Watsagent runs, it serves an HTTP API on `http://127.0.0.1:8787` (loopback only; change it
with `--api-addr`). Your own scripts can read the archive with the bearer token in `api.token`;
agents use the scoped `/api/v1` with their own credential. Webhooks push a small,
identifier-only notification to your HTTPS service whenever the archive changes; a person
registers each endpoint with `watsagent webhooks add`. You can also read the SQLite archive
directly, read-only. See [docs/api.md](docs/api.md) and [docs/webhooks.md](docs/webhooks.md).

## Terminal UI

Running `watsagent` with no command opens a full-screen terminal UI that captures chats and lets
you browse them, toggle capture and approve requests with the keyboard. **It is being retired**:
the web app and `watsagent serve` now do everything it does, and it will be removed in a later
release. Its keys and screens are documented in [docs/tui.md](docs/tui.md).

## Your data

Everything lives in one private folder: `~/Library/Application Support/watsagent` on macOS,
`~/.local/share/watsagent` (or `$XDG_DATA_HOME/watsagent`) on Linux, and `%LOCALAPPDATA%\watsagent` on
Windows (`%USERPROFILE%\.watsagent` for the Microsoft Store edition). You never have to pick it:
Watsagent creates it, the Set up page shows where it is, and data from an older version's `wasync`
folder moves there by itself, so you do not link WhatsApp again. Override it with `--data-dir` or `WASYNC_DATA_DIR`. It holds the archive,
the WhatsApp session, credentials and settings, with owner-only permissions. Watsagent does **not** encrypt them at rest, so use full-disk encryption and
keep backups private. See [docs/data-and-security.md](docs/data-and-security.md).

<a id="store-privacy-policy"></a>

## Privacy policy

Watsagent is a local, personal-use WhatsApp client. The developer operates no data
collection backend and does not collect analytics or receive your archived chats,
credentials, searches or downloaded attachments. Your account connects to
WhatsApp servers through the unofficial whatsmeow linked-device implementation;
authentication, protocol acknowledgements, synchronization requests, and messages
you explicitly send are exchanged with WhatsApp under its own service policies.

You choose which chats have content captured. Chat discovery metadata is cached
for selection; disabled chats' message bodies are discarded. Enabled chats can
store sender identifiers, timestamps, message text and attachment metadata.
Attachment files (images, documents, video, audio, stickers) of enabled chats download by
default; turn off **Save photos, videos and files** to keep text only
([Media](docs/media.md)). Search,
the web app and the authenticated loopback API operate on your computer. Watsagent sends nothing to
an AI service; an agent you connect yourself reads only what you grant it.

The archive, session and downloaded files are plaintext with restrictive OS
permissions; software running as your user can access them. Shared or exported
copies are your responsibility. Local cleanup and WhatsApp remote deletion have
different scopes and require explicit confirmation. **Settings > Remove Watsagent**, after
you confirm with Touch ID, your password or Windows Hello, disconnects your agents, unlinks
the device, removes the start-at-login items and then removes the program the way you
installed it; it keeps the data directory unless you tick **Also delete my chats and data** ([Removing Watsagent](docs/install.md#removing-watsagent)). Uninstalling any
other way keeps the data directory too; stop Watsagent and remove that directory if you
want to delete the local archive and pairing credentials, and use `watsagent logout`
first to unlink the device. Questions can be raised via
our public GitHub issue tracker; do not post private messages or credentials there.

## Documentation

- [Installing Watsagent](docs/install.md) and [Watsagent on Windows](docs/windows.md), including the Microsoft Store edition
- [The Watsagent app](docs/desktop.md) for macOS and Windows
- [Agents: access, approvals and sending](docs/agents.md) and [using Watsagent from Codex](docs/codex.md)
- [The command line](docs/cli.md)
- [Local API](docs/api.md) and [webhooks](docs/webhooks.md)
- [Opening the web app from your other computers](docs/tailscale.md) with Tailscale
- [History and capture](docs/history.md): what is stored, older messages and their limits
- [Media and attachments](docs/media.md)
- [Cleanup and deletion](docs/cleanup-and-deletion.md)
- [Data, files and security](docs/data-and-security.md)
- [The terminal UI](docs/tui.md)
- [watsagent-axi, the agent command](axi/README.md)
- Design records: [architecture decisions and threat model](docs/architecture/)

## Development

This monorepo holds both `watsagent` and `watsagent-axi` (in [`axi/`](axi/)), their release automation
and Homebrew definitions. To build from source:

```sh
git clone https://github.com/gehariharan/wasync.git
cd wasync
go build -tags sqlite_fts5 -o bin/watsagent ./cmd/watsagent
bash scripts/check.sh
```

See [docs/development.md](docs/development.md), [CONTRIBUTING.md](CONTRIBUTING.md) and the
[release guide](docs/releasing.md).

## License

Watsagent is open source under the [MIT license](LICENSE). Dependencies retain
their own licenses; prebuilt archives and installers include third-party notices.
