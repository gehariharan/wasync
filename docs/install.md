# Installing Watsagent

The command is `watsagent`. `wasync` still works and prints the new name. Setting names still start with `WASYNC_`.
The [README](../README.md#install) has the short version. This page has the details for each
platform, the agent command, Homebrew, checksums and upgrades. Windows Setup, the
portable ZIP and the Microsoft Store edition are covered in [Windows](windows.md). To build from
source, see [Development](development.md).

## Prebuilt packages

End users do not need Go, Xcode Command Line Tools, or a C compiler. The native
release workflow produces these downloads:

| Platform | Download | Installation |
| --- | --- | --- |
| macOS 15+, Apple Silicon, the Watsagent app | `wasync_VERSION_darwin_arm64.dmg` | Open the disk image and follow the [macOS app](#macos-app) steps |
| macOS 15+, Intel, the Watsagent app | `wasync_VERSION_darwin_amd64.dmg` | Open the disk image and follow the [macOS app](#macos-app) steps |
| macOS 15+, Apple Silicon, the command only | `wasync_VERSION_darwin_arm64.pkg` | Open the package and follow Installer |
| macOS 15+, Intel, the command only | `wasync_VERSION_darwin_amd64.pkg` | Open the package and follow Installer |
| Linux x86-64, glibc 2.35+ | `wasync_VERSION_linux_amd64.tar.gz` | Extract and run `./install.sh` |
| Linux ARM64, glibc 2.35+ | `wasync_VERSION_linux_arm64.tar.gz` | Extract and run `./install.sh` |
| Windows 10/11 x64 | `wasync_VERSION_windows_amd64-setup.exe` or `.zip` | Per-user Setup or portable ZIP (see [Windows](windows.md)) |

The release workflow builds native Intel/Apple Silicon macOS packages and
Linux and Windows packages. Manual builds can remain drafts; publishing also updates the
Homebrew tap and runs the [installation checks](releasing.md#validation). Downloadable
versions appear on the
[GitHub Releases page](https://github.com/gehariharan/wasync/releases).
Source code and prebuilt downloads are public. No GitHub account is needed to install.

The Watsagent app is Watsagent in its own window, with a menu-bar icon; it carries the
`watsagent` and `watsagent-axi` commands inside it. See [The Watsagent app](desktop.md).

## AXI for agents (`watsagent-axi`)

Watsagent is the app and engine for people. **`watsagent-axi`** ("AXI for agents") is a
separate, small command that AI agents such as Claude Code, Codex and OpenCode use
to work with your local Watsagent archive. The Watsagent app (the macOS disk image
and Windows Setup) always carries it, and the macOS package and the Linux archive's
`install.sh` always install it next to Watsagent. It stays inactive until you connect an
agent from Watsagent's **Connect an agent** step. Both programs always come from the same
release and have the same version.

`watsagent-axi` was called `whatsapp-axi`. The installers keep `whatsapp-axi` as an alias
(on Homebrew, the old `whatsapp-axi` formula now installs `watsagent-axi` plus the alias),
and the old environment variables, config folder, skill and hooks still work.

| Where you install from | How you get AXI for agents |
| --- | --- |
| macOS `.pkg` | Always installed. The installer lists **AXI for agents (watsagent-axi)** next to Watsagent, both locked on. |
| Linux archive | Always installed by `./install.sh`, without asking. |
| macOS `.dmg` (the Watsagent app) | Always inside `wasync.app`. |
| Windows Setup | Always installed beside `watsagent.exe` and the Watsagent app, including by a silent install. |
| Windows ZIP | The ZIP already contains `watsagent-axi.exe` next to `watsagent.exe`; extracting installs and configures nothing. |
| Homebrew | `brew install gehariharan/tap/watsagent-axi` (see [Homebrew](#homebrew)). |
| Microsoft Store | Not offered: the Store edition is Watsagent only (see [Windows](windows.md#microsoft-store-edition)). |

No installer changes your agents' settings. When you want an AI agent to use your
archive, connect it from Watsagent's **Connect an agent** step.

## macOS app

Open the downloaded disk image, then:

1. Drag Watsagent (wasync) to Applications.
2. Eject the "Watsagent" installer disk.
3. Open Watsagent from Applications or Spotlight.

The disk image window says the same. The mounted disk stays on the desktop until you eject it; its icon opens that installer window again, not the app.

## macOS package

The package installs `/usr/local/bin/watsagent` and dependency notices under
`/usr/local/share/wasync`, and **AXI for agents** at `/usr/local/bin/watsagent-axi`. It asks
for administrator approval. After installation,
open Terminal and run:

```sh
watsagent version
watsagent setup
```

If an earlier manual or Homebrew installation is still on PATH, check
`command -v watsagent`. This package installs `/usr/local/bin/watsagent`; use that
explicit path to verify it, and keep only one installation method active.

macOS executables in current releases (and previews from `0.1.0-preview.5`
onward) use Developer ID Application signatures and Apple notarization.
Installers use Developer ID Installer signatures and include validated stapled
notarization tickets. Older previews were unsigned/ad hoc. No installer removes
quarantine or bypasses Gatekeeper.

The package rejects the wrong CPU architecture, unsupported macOS versions and an existing
`/usr/local/bin/watsagent` symlink owned by another installation method (for example Homebrew).
When another installation method already owns `/usr/local/bin/watsagent-axi` as a symlink, the
package keeps that copy and installs Watsagent as usual.

## Linux archive

Linux users can extract the matching archive and install without administrator
access. The archive holds `watsagent`, `watsagent-axi` and `install.sh`; extracting it
installs nothing:

```sh
tar -xzf wasync_VERSION_linux_amd64.tar.gz
./install.sh                # installs watsagent and watsagent-axi to ~/.local/bin
export PATH="$HOME/.local/bin:$PATH"
watsagent version
```

`install.sh --bin-dir DIR` installs somewhere else. It asks no questions and changes no
agent settings unless you pass `--axi-skill` or `--axi-hooks`, which run
`watsagent-axi setup skill` or `watsagent-axi setup hooks` after installing. `--with-axi` is
still accepted and changes nothing; `--without-axi` is refused, because watsagent-axi is
always installed and stays inactive until you connect an agent. To install by hand instead, copy `watsagent` and `watsagent-axi` with
`install -m 755` into a directory on your PATH.

On Linux there is no system confirmation prompt (Touch ID, Windows Hello) and no
start-at-login item, so approvals happen in a terminal and you start `watsagent serve`
yourself; see [Agents](agents.md#approving-without-a-terminal).

## Checksums and upgrades

The `checksums.txt` release asset contains SHA-256 hashes of each download. On
Linux use `sha256sum --ignore-missing -c checksums.txt` in the download directory;
on macOS compare `shasum -a 256 FILE.pkg` with its line in `checksums.txt`.

Stop Watsagent before upgrading (`watsagent stop`), and start it again afterwards with
`watsagent service restart` if it runs at login. Installers only replace program files; archives,
chat choices and pairing state remain in the per-user data directory:
`~/Library/Application Support/watsagent` on macOS, `%LOCALAPPDATA%\watsagent` on Windows and
`~/.local/share/watsagent` on Linux. Upgrading from a version that used a `wasync` folder
(`~/Library/Application Support/wasync`, `%LOCALAPPDATA%\wasync`, `%APPDATA%\wasync`,
`~/.local/share/wasync` or `~/.config/wasync`) moves the data there on the first start, after
checking the copy; see
[Data, files and security](data-and-security.md#moving-from-an-older-versions-folder).

### Updating from the web app

Watsagent checks GitHub's public release list automatically at start and about
once a day (sending no personal data). When a newer release is ready, the
sidebar says so, with an **Update** button (on the macOS app and Windows Setup)
or **See how**, which opens the matching one-line upgrade instruction in Settings
(for Homebrew, Linux and the Microsoft Store). You can turn automatic checks off
in **Settings > Updates** (**Check automatically**).

The **Updates** section of Settings also shows the version you have and lets
you run **Check for updates** any time. Final releases sort above older preview
builds, so existing preview installations are offered a final release such as
`1.0.0` automatically. If a release declares a minimum supported version, older
copies still detect it at start (even when automatic checks are off), show a
blocking **Update required** screen with the install action, and report
`update_required` to connected agents until updated.

On a copy installed by Windows Setup, and on the macOS app in your Applications
folder, **Update** / **Update and restart** asks you to confirm (Touch ID, your
password or Windows Hello), downloads the installer for your computer and checks
its SHA-256 against the release's `checksums.txt` and against GitHub's own
digest of the file. Then:

- Windows: when your installed `watsagent.exe` is signed, the new Setup must be signed by the
  same publisher (older unsigned previews use the checksum alone). Setup runs silently, in
  the same folder and with the choices you made before.
- macOS: Watsagent copies the app out of the release's disk image
  (`wasync_VERSION_darwin_ARCH.dmg`), requires it to be notarized and signed by the same Apple
  developer team as the app you have, and puts it in place of your app.

Watsagent then stops; a short-lived helper installs the update once it has, and starts Watsagent
again the way it was running: through its login item, as the same background command, or
by opening the app. A terminal UI is left for you to start again. If the install fails,
the version you had starts again, and Settings says what happened. Updating is only
offered on the computer running Watsagent, never to an agent or from another device.

Homebrew, the Linux archive, the Microsoft Store, the Windows ZIP and the macOS
command-line package update the way you installed them; the page says how.

## Removing Watsagent

In the Watsagent app or the web app, **Settings > Remove Watsagent** removes Watsagent without a
terminal. It first asks you to confirm with Touch ID, your password or Windows Hello; declining
changes nothing. Then, in order, it:

1. disconnects every agent: it takes Watsagent's entry out of each app's settings file (putting
   back any entry Watsagent replaced), revokes every agent credential, and runs
   `watsagent-axi setup hooks --remove` and `watsagent-axi setup skill --remove` for you, so no
   agent is left with hooks or a skill pointing at a removed program;
2. unlinks this computer from WhatsApp. If it cannot do 1 or 2 (for example, the phone is
   offline), the page says what is left and how to finish it, and waits for **Finish removing**;
3. stops Watsagent and quits the Watsagent app, then removes both start-at-login items: the app's own
   and the older `watsagent service install` one;
4. only if you ticked **Also delete my chats and data** (it starts unticked; the confirmation
   then says the data is deleted too): deletes the data directory, the approval
   credential in the macOS Keychain and the agent credentials Watsagent saved for `watsagent-axi`;
5. removes the program the way it was installed:
   - Windows Setup: opens Setup's own uninstaller (the one Settings > Apps runs), which asks
     whether you are sure and removes the program files and the PATH entry;
   - the macOS app: moves `wasync.app` to the Bin. If the macOS package also installed
     `/usr/local/bin/watsagent-axi` and `/usr/local/bin/wasync-axi`, macOS asks for an
     administrator's password to remove them; a copy that Homebrew owns is left alone.

Your data is kept unless you ticked the box, so installing Watsagent again later finds your chats
and settings. A short-lived helper does steps 3 to 5 once Watsagent has stopped; if Watsagent or the app
does not stop within two minutes, it gives up and changes nothing. It logs what it did to
`remove.log` in the data directory, or, when the data was deleted, in a `wasync-remove-` folder in
your temporary folder.

Other installs leave the program files for you to remove, and the page says how:

- Homebrew on macOS: `brew uninstall --cask gehariharan/tap/wasync; brew uninstall --cask
  gehariharan/tap/watsagent`, and `brew uninstall gehariharan/tap/wasync-axi; brew uninstall
  gehariharan/tap/watsagent-axi` if you added it. A line that says a package is not installed
  is fine.
- Homebrew on Linux: `brew uninstall gehariharan/tap/wasync-axi; brew uninstall
  gehariharan/tap/watsagent-axi; brew uninstall gehariharan/tap/wasync; brew uninstall
  gehariharan/tap/watsagent`.
- Linux archive: delete `watsagent`, `watsagent-axi`, `wasync` and `wasync-axi` from the folder
  `install.sh` put them in (`~/.local/bin` unless you chose another).
- macOS package: `sudo rm -f /usr/local/bin/watsagent /usr/local/bin/watsagent-axi
  /usr/local/bin/wasync /usr/local/bin/wasync-axi /usr/local/bin/whatsapp-axi && sudo rm -rf
  /usr/local/share/wasync`.
- Windows ZIP: delete the folder you unpacked it into.
- Microsoft Store: uninstall it from the Start menu or Settings > Apps.

## Homebrew

The source repository is also the Homebrew tap. Existing users should run the
custom-remote command below once to migrate from the former standalone tap.

Linux Homebrew installs both tools from source:

```sh
brew tap --custom-remote gehariharan/tap https://github.com/gehariharan/wasync.git
# On Homebrew versions with tap trust, authorize the core dependency:
if brew help trust >/dev/null 2>&1; then brew trust --formula gehariharan/tap/watsagent; fi
brew install gehariharan/tap/watsagent-axi
```

On macOS, install the signed core cask below. AXI for agents is your choice there:
add it with `brew install gehariharan/tap/watsagent-axi` (the cask prints this
reminder after installing). The standalone `watsagent-axi` formula stays separate on
purpose, so the agent tool can be installed, upgraded or removed on its own. The
combined release's core source formula is Linux-only. The source formulas use Homebrew's Go and allow
Go to download the project-selected toolchain when needed.

Each release generates `watsagent.rb`, a Homebrew **cask** that installs the
prebuilt native macOS executable and verifies its archive checksum. It performs
no source build. The public tap downloads signed release assets without GitHub
authentication:

```sh
brew tap --custom-remote gehariharan/tap https://github.com/gehariharan/wasync.git
# On Homebrew versions with tap trust:
brew trust --cask gehariharan/tap/watsagent
brew install --cask gehariharan/tap/watsagent
```

After migrating the tap, upgrade an existing Mac installation with:

```sh
brew update
brew upgrade --cask gehariharan/tap/watsagent; brew upgrade --cask gehariharan/tap/wasync
watsagent version
```

A line that says a package is not installed is fine: a copy from before the rename has only
`wasync`, and a new installation may have only `watsagent`.

If AXI is installed, upgrade it with
`brew upgrade gehariharan/tap/watsagent-axi; brew upgrade gehariharan/tap/wasync-axi`
(a line that says a package is not installed is fine). The `wasync` and `wasync-axi`
commands still work for existing installs.
Homebrew upgrades preserve the local archive, capture preferences and pairing.

Current releases (and previews from `0.1.0-preview.5` onward) are Developer ID signed and notarized.
Homebrew's quarantine behavior is preserved; no cask hook disables Gatekeeper.
Existing manual launchers may
precede the Homebrew binary; check `command -v watsagent` and use
`/usr/local/bin/watsagent` on Intel or `/opt/homebrew/bin/watsagent` on Apple Silicon to
select the installed release explicitly.
