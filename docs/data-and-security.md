# Data, files and security

Everything Watsagent keeps stays in one private folder on your computer. This page lists what is
in it, which credentials protect what, and what Watsagent does and does not protect against. The
[threat model](architecture/threat-model.md) goes deeper.

## The data directory

All commands use the same private data directory, normally:

- macOS: `~/Library/Application Support/watsagent`
- Linux: `$XDG_DATA_HOME/watsagent` or `~/.local/share/watsagent`
- Windows Setup/ZIP: `%LOCALAPPDATA%\watsagent`
- Windows Microsoft Store build: `%USERPROFILE%\.watsagent` (see
  [Store archive location and migration](windows.md#store-archive-location-and-migration))

The **About** section of Settings says where it is, and **Show folder** opens it in
Finder, File Explorer or your file manager.

Override it using `WASYNC_DATA_DIR` or the global `--data-dir` flag; flags win.
Global flags precede the command.

### Moving from an older version's folder

Versions before the rename to Watsagent kept the data in a `wasync` folder in the same place:
`~/Library/Application Support/wasync` on macOS, `%LOCALAPPDATA%\wasync` on Windows,
`%USERPROFILE%\.wasync` for the Microsoft Store edition and `$XDG_DATA_HOME/wasync` on Linux.
Older versions still used `%APPDATA%\wasync` on Windows, which Windows copies between computers on
managed profiles, and `$XDG_CONFIG_HOME/wasync` (`~/.config/wasync`) on Linux, which is meant for
settings. The first time Watsagent starts after the update (`watsagent
setup`, `watsagent serve`, the login item, the terminal UI or a command such as `watsagent status`), it
moves the data to the new folder by itself; until then, read-only queries and agents keep reading
the old one:

1. It waits until no other copy of Watsagent uses the old folder, then holds it so none can start.
2. It copies everything to a temporary folder beside the new one and checks the copy: every
   file and folder is there with its size, nothing changed in the old folder meanwhile, and each
   SQLite database passes `PRAGMA integrity_check`.
3. Only then does the copy become the new folder. The old one is renamed to
   `wasync.moved-DATE` with a note, `MOVED-TO-NEW-FOLDER.txt`, saying where the data went, and
   the new folder gets a note, `OLD-FOLDER-KEPT.txt`, saying where the old one is. On Windows it
   goes to `%LOCALAPPDATA%\wasync.moved-DATE`, so it no longer roams between computers; if it
   cannot be moved there, it stays beside where it was and Watsagent says so. On Linux it stays
   beside where it was. Delete it once everything works.

If anything fails, Watsagent says why, removes the copy and keeps using the old folder as it was;
the next start tries again. A login item or script that still passes the old folder with
`--data-dir` (or `WASYNC_DATA_DIR`) keeps working: naming either default folder means the one in
use. Any other `--data-dir` or `WASYNC_DATA_DIR` is never moved. The setting names still start
with `WASYNC_`.

```sh
watsagent --data-dir "$PWD/.local/watsagent" serve
WASYNC_DATA_DIR="$PWD/.local/watsagent" watsagent serve
```

The directory is created with 0700 permissions, and managed files with 0600 (a private ACL for
your user and SYSTEM on Windows). Shared existing directories and symlink data files are
rejected. Use a dedicated location owned by your OS user with trusted parent directories. No
credentials, QR payloads or message bodies are written to logs. Filesystem permissions do not
encrypt data at rest.

| File | Purpose |
| --- | --- |
| `session.db` | Whatsmeow credentials and protocol state; protect as a secret |
| `archive.db` | Accounts, chats, messages, FTS5, sync progress, history jobs, gap records, the change journal, and when each chat was last active (a time only, also for chats that are not synced, so Choose chats can list recent chats first) |
| `api.token` | Archive API bearer token; keep private |
| `send.token` | Separate send/action-request credential; keep private |
| `approve.token` | Approval credential (on macOS kept in the login Keychain instead); never give it to agents |
| `agents.json` | Agent credentials (hashes only), their scopes and chats (for a connected agent, kept equal to the synced chats) |
| `agent-connections.json` | Apps connected from the setup page: which credential each got, the settings file Watsagent changed, its backup, the entry Watsagent wrote and any entry it replaced, so Disconnect undoes exactly that |
| `codex-marketplace/` | The WhatsApp plugin as a local Codex marketplace, written from the copy built into Watsagent when Codex is connected; removed again on Disconnect |
| `access-mode.json` | Only in data folders from earlier releases, for the removed access mode; no longer read, and safe to delete |
| `settings.json` | Everyday settings: "For my AI agents only" or "Also read my chats here", whether photos, videos and files are saved, the Appearance choice (light or dark; absent means follow the system), and whether the setup steps are finished and the furthest one reached, so an unfinished setup opens where it was left |
| `connection-state.json` | Only after WhatsApp ended the connection for good (for example the phone unlinked this computer, or another copy replaced the session): the kind and time only, so the app, tray, terminal UI, `query status`, `query doctor` and agents can say so after a restart; removed when WhatsApp connects again. After `watsagent logout` or **Unlink** it holds a note that the unlinking was yours instead |
| `pending-approvals.json` | Requests waiting for a person, so a restart does not lose them |
| `send-lists.json` | Approved phone-number lists for agents, their pacing, the numbers each list dropped after a STOP (so its agent's list status can name them), and for up to 30 days who a removed list already messaged |
| `send-record.json` | Kept for good: when each number first and last got a list message, and the numbers that replied STOP (numbers and times only, never message text) |
| `open-sending.json` | Whether open sending is on, and until when |
| `tailnet.json` | The tailnet name and Tailscale login allowed to open the web app from other devices ([Tailscale](tailscale.md)); absent when off |
| `tailnet-devices.json` | Devices set up to approve from the tailnet: each passkey's public key, name and when it was added and last used ([Tailscale](tailscale.md)); never a secret; removed by `watsagent tailnet off` |
| `sent-log.jsonl` | Every send by you or an agent: who, which chat, when, message ID and outcome, never the text |
| `sent-log-backfill.done` | Empty; says earlier list messages were already added to their chats from the sent log, so that runs only once |
| `agent-audit.log` | Agent requests, grants, approvals, reads that only an approved list allowed, and webhook deliveries: identifiers and outcomes only |
| `webhooks.json` | Webhook endpoints and their signing secrets; keep private |
| `webhook-state.json` | Per-endpoint delivery position (journal sequence and retry timing) |
| `webhook-deadletter.jsonl` | Events webhooks gave up on: identifiers and outcomes only |
| `media/`, `media-refs/` | Downloaded attachments and their download keys (see [Media](media.md)) |
| `avatars/` | Small profile pictures of chats, fetched only when a Watsagent page shows that chat, and asked about again at most once a day |
| `wasync.log` | Structured lifecycle logs from the terminal UI and interactive login, including warnings and errors from the WhatsApp encryption library, which never print to the terminal |
| `service.log` | Output of the macOS login item's `watsagent serve` |
| `desktop.log` | The [Watsagent app](desktop.md)'s messages and what the `watsagent` it started says for a person |
| `remove.pending` | Says Watsagent is stopping to be removed, so the Watsagent app quits; cleared once the removal is done or given up ([Removing Watsagent](install.md#removing-watsagent)) |
| `remove.log` | What **Settings > Remove Watsagent** did, when you kept your data |
| `first-open.done` | Says the Watsagent app's First open screen was seen |
| `device.lock` | Process ownership lock, retained after exit |
| `owner.json` | Who holds the lock right now (command, PID, start time, how it was started, API address); removed when that Watsagent exits, and ignored when it names a process that no longer runs |
| `*-wal`, `*-shm` | SQLite WAL sidecars when present |

Only one Watsagent process owns a data directory at a time; see
[the command line](cli.md#one-running-watsagent-owns-the-data). The OS releases the lock after
crashes. Never delete the lock file to bypass an active process or run copies of the same device
credentials concurrently.

## Backups

Both databases use WAL, foreign keys, a busy timeout and synchronous FULL. Stop
Watsagent (`watsagent stop`) before a file-copy backup or use SQLite's backup API. Copying only the
live `.db` file can omit WAL contents. Keep session files, archives and backups private
and outside Git. Installers and upgrades never touch this directory.

## Credentials and the Keychain

| Credential | Grants | Who holds it |
| --- | --- | --- |
| `api.token` | Archive queries and capture selection over the [local API](api.md) | You and your own scripts |
| `send.token` | Explicit sending, sync requests, media control and queuing cleanup requests | The `watsagent` CLI |
| `approve.token` | Carrying out a request after a person's confirmation; stopping and unlinking through the local API | The running Watsagent and the interactive CLI |
| Agent credentials (`wsa_…`) | Only the scopes and chats you granted, through `/api/v1` | Agents, via `watsagent-axi` (see [Agents](agents.md)) |

None of these is printed in command output (an agent credential is printed once only if you
decline to save it for watsagent-axi). The default loopback channel is local HTTP, not transport
encryption. A holder of `send.token` can request sending any regular local file the owner
process can read; it is a privileged credential, not a read-only API key. Agents should receive
only their own scoped credential; filesystem access as your OS user is not a security boundary
against a malicious agent.

On macOS and Windows the running Watsagent also asks you to confirm every approval
with Touch ID or your password (macOS) or Windows Hello or your password (Windows), whichever
way the approval arrived; see [Agents](agents.md#approving-without-a-terminal). Where a computer
has no such prompt (Linux, or a session with no screen), the typed phrase is the only check and
is enforced by the interactive CLI and terminal UI, not by the HTTP endpoint.

On macOS the signed Watsagent release keeps `approve.token` in your login Keychain instead of a
file (an existing file is moved there when Watsagent next starts), so another program that asks
for it makes macOS ask for your password; Windows and Linux keep the private file, and so does
a Watsagent built from source (see below). Watsagent itself never makes macOS ask for your password
to use its own credential. Each Keychain item is named after the data directory and the
signature of the release that keeps it (`approve:` plus a short hash of the folder's path,
then `@` and the signing team and identifier; service `wasync`), and the Keychain hands an
item without asking to programs with the signature that made it: the app, its `watsagent`
command and every later release. Watsagent's Keychain calls never show a window: an item that
another program made (an older build, a Watsagent built from source) is left alone, and the
release keeps its own beside it. Reading, searching, replying and reacting from a connected
agent never use the approval credential at all; the running Watsagent reads it once when it
starts. Watsagent never asks you to unlock a locked login Keychain either: if it is locked when
Watsagent starts, Watsagent stops without restarting and shows one notification: approvals stay off
until you unlock the Keychain and run Watsagent again. A command that would need your
password to read the credential (a different build from the running Watsagent, or a locked
Keychain) fails and says why instead of asking. A shell outside your desktop session, such as
SSH, cannot open the Keychain at all, so commands that need the approval credential
(approving, `watsagent logout`) fail there; `watsagent stop` still works, because it then asks your
own Watsagent process to stop as Ctrl-C would.

The Keychain recognises a program by its code signature, and a Watsagent built from source (with
`go build`, or by Homebrew on Linux) has none that lasts: every build looks like a different
program. Such a build therefore keeps the private `approve.token` file in the data directory,
as on Linux, rather than an item each later build could read only by asking you.
`WASYNC_TEST_KEYCHAIN=1` makes it use the login Keychain anyway.

There is one Keychain item per data directory, so a release started with a temporary
`--data-dir` leaves an item behind, and items from earlier releases use the shorter name
without the signature. `watsagent keychain` lists them without reading any secret, and
`watsagent keychain prune --apply` removes the ones whose recorded folder is gone, always
keeping the item for the data directory you are using; without `--apply` it only shows the
plan. Items made before Watsagent recorded the folder are listed as "unknown folder - not
removed" and are never deleted, because prune cannot tell whether a running Watsagent still uses
them; to remove one, open Keychain Access, search for wasync and delete the named item. An
item another program made can be removed only in Keychain Access.

## Encryption at rest

**Watsagent does not encrypt `archive.db`, `session.db`, SQLite sidecars, backups or
downloaded media.** WhatsApp's end-to-end transport encryption ends before local
archiving. Private Unix permissions / Windows ACLs restrict other OS users; they
do not isolate data from software running as your own user. FileVault / BitLocker
can protect powered-off disks when enabled.

An encrypted-database edition requires an encrypted SQLite implementation,
OS-backed or passphrase-based key management, and explicit migration of both the
archive and linked-device store. That upgrade is not included in these installers.
Do not treat a protected directory or a separate session database as encryption.

## The web app is local

The web app (`watsagent web`, `watsagent setup`, `watsagent approvals`) is served by your running Watsagent
on its loopback address. It opens through a one-time link that works for two minutes and is
never printed. A signed-in page stays signed in while you use it (30 minutes after the last
page, at most 12 hours; a page that refreshes by itself with nobody at it does not count); after that, or after Watsagent restarts, **Sign in** on the page asks your
computer to confirm (Touch ID, your password or Windows Hello), or run `watsagent web` again. The
page shows message text, so open it only on a computer you trust.

If you turn it on, your other devices on your Tailscale network can open it too, through
`tailscale serve`; see [Opening the web app from your other computers](tailscale.md).

Watsagent asks GitHub for its newest release at start, about once a day (unless you turn
**Check for updates automatically** off in Settings) and when you press **Check for updates**;
the request carries no credential and nothing about you. Installing an update
needs your confirmation on the computer running Watsagent, and the download must match its
published checksum and signature first; see
[Updating from the web app](install.md#updating-from-the-web-app).

## Linked-device identity

New pairings identify the client as **Watsagent (macOS)**, **Watsagent (Windows)** or
**Watsagent (Linux)** with the desktop platform type. WhatsApp chooses the linked-device
icon and final label; there is no supported custom icon upload. This is an
unofficial client, not an official browser or verified WhatsApp application.
Existing linked devices may keep their old label until you explicitly logout and
pair again. Updating does not automatically logout or delete an archive.

## Using an unofficial client

Watsagent is an unofficial WhatsApp client built on [whatsmeow](https://github.com/tulir/whatsmeow):
protocol compatibility, WhatsApp terms and account restriction risks apply. Obtain appropriate
permission before archiving or sharing conversations. Watsagent posts to conversations only when
asked: `send`, `reply`, `react` and `edit` (and the web app's message box) act on your command,
or on an agent credential you granted the matching scope, and deletions are never sent
automatically. There is no cloud service and no AI processing in Watsagent itself; the web app and
API run only on your computer. Attachments of synced chats download by default; see
[Media](media.md) to keep text only.
