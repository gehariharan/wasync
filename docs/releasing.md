# Releasing Watsagent

Both `watsagent` and `watsagent-axi` ship from this repository. The root module owns
the TUI, WhatsApp connection and archive; the nested `axi` module owns the agent
CLI. Repository and release ownership is defined in
[ADR-002](architecture/ADR-002-monorepo.md).

## Validation

PR CI runs core tests on Linux x64/ARM64, macOS Intel/Apple Silicon and Windows,
Windows installer/MSIX tests, AXI tests and reproducible packaging checks, the
real synthetic API/offline pair smoke test, the offline terminal UI smoke check
(`scripts/smoke-installed.py`, the same one that verifies signed releases), and Homebrew publisher tests.
PRs touching Homebrew definitions, generators, module requirements or the
installation workflow also run native Linux, Intel Mac and Apple Silicon
installation checks against the PR checkout's tap definitions before merge.
These install the published versions referenced by those definitions. CI
explicitly trusts only the owned formulas and cask it installs, including the
Linux core dependency. See [Homebrew installation](../README.md#homebrew-installation)
for dependency trust and source-build toolchain behavior.

Installer checks cover AXI for agents (see [Installers and AXI for agents](#installers-and-axi-for-agents)):
PR CI builds the unsigned macOS installer, checks that both components are locked on and
installs it on the hosted Mac runners, builds the Linux archive and runs its `install.sh`
(which must install both tools and ask nothing, accept `--with-axi` as a no-op, run
`watsagent-axi setup skill` or `setup hooks` only for `--axi-skill` or `--axi-hooks`, and refuse
`--without-axi`), and builds the Windows Setup program and ZIP, runs Setup silently, which
must install both tools, and starts the Watsagent app. The release
workflow repeats those checks on the packages it is about to publish, and
`scripts/verify-signed-release.sh` repeats the Mac ones on the signed installer.

Locally use `bash scripts/check.sh` with Go 1.27.2 on PATH. CI and packaging
never use a paired account. Review both modules and run no-mistakes before merge.

## Installers and AXI for agents

Watsagent (the app and engine) and `watsagent-axi` (the agent command) stay separate
programs, as in [ADR-002](architecture/ADR-002-monorepo.md), but the Watsagent app (the macOS
disk image and Windows Setup), the macOS package and the Linux archive's `install.sh` always
carry `watsagent-axi` from the same release, inactive until the user connects an agent from
Watsagent's Connect an agent step. Both binaries get the same `VERSION`, and installers refuse
to build or verify if they do not.

| Channel | What ships | How AXI for agents is installed |
| --- | --- | --- |
| macOS `.dmg` | The Watsagent app (`wasync.app`), which carries `wasync-desktop`, `watsagent` and `watsagent-axi`, plus the old names `wasync` and `wasync-axi` | Always inside the app; it does nothing until an agent is connected |
| macOS `.pkg` | A product archive with two components, `watsagent` (with `wasync`) and `watsagent-axi` (with `wasync-axi`), both locked on, defined by `packaging/macos/distribution.xml` | Always |
| macOS Homebrew cask | `watsagent` only; the deprecated `wasync` cask depends on it and adds the `wasync` command | `brew install gehariharan/tap/watsagent-axi` (the cask prints this) |
| Linux archive | `watsagent`, `watsagent-axi`, the old names `wasync` and `wasync-axi`, and `install.sh` (from `packaging/linux/`) | Always, without asking |
| Linux Homebrew | The `watsagent-axi` formula depends on `watsagent`; the deprecated `wasync`, `wasync-axi` and `whatsapp-axi` formulas depend on them and add the old names | Install the formula or not |
| Windows Setup | `watsagent-axi.exe` beside `watsagent.exe` and the Watsagent app (`wasync-desktop.exe`), plus the old names `wasync.exe` and `wasync-axi.exe`, from `packaging/windows/wasync.iss` | Always, including silent installs, as in the Mac app; it does nothing until an agent is connected |
| Windows ZIP | Both executables | Portable; nothing is installed or configured by extracting |
| Microsoft Store MSIX | `wasync.exe` only (the Store package keeps the old name for now) | Not offered, by design |

The MSIX stays Watsagent only. A Store package cannot prompt, so including
`watsagent-axi` would install it for every Store user and add a second executable to the
certified package; a real choice there would mean a separate Store add-on, which needs
a new Partner Center product and certification. That is an **owner-only action**
and was not started. Nothing was submitted to the Store.

No installer changes agent configuration on its own: only the Linux `install.sh` runs
`watsagent-axi setup skill` or `setup hooks`, and only when given `--axi-skill` or
`--axi-hooks`. Connecting an agent happens later, from Watsagent's Connect an agent step.

macOS details. `scripts/package.sh` builds `wasync.pkg` and `wasync-axi.pkg`
with `pkgbuild` and joins them with `productbuild` (signed with the Developer ID
Installer identity). The signing step expands the installer, replaces both executables
with the signed ones, rebuilds both components with the same identifiers
(`com.gehariharan.wasynctuicli` and `com.gehariharan.wasynctuicli.axi`) and the
installer's own `Distribution` and `Resources`, then signs and notarizes it. The
signed standalone `watsagent-axi` is the one placed in the installer, so the two are
byte-identical; `verify-signed-release.sh` checks that.

The Watsagent app's disk image. `scripts/package.sh` also builds `cmd/wasync-desktop`,
puts it in `wasync.app` beside `watsagent` and `watsagent-axi`
(`packaging/macos/app/Info.plist`, bundle identifier `com.gehariharan.wasynctuicli`),
signs it with `scripts/sign-app-macos.sh` and builds `wasync_VERSION_darwin_ARCH.dmg`
with `packaging/macos/mkdmg` (no Finder scripting, so it runs without a logged-in
session). The signing step opens each image, replaces the app's `watsagent` and
`watsagent-axi` with the signed ones, signs, notarizes and staples the app, compresses the
image again, then signs, notarizes and staples the image. It uses the same identities,
Keychain and notary profile as the rest of the step. `scripts/test-macos-dmg.sh` checks
an image, and on GitHub-hosted runners starts the app from it with a new data directory.

## Release publication

Releases are cut by hand with three workflows: **Build prebuilt installers**
(`release.yml`), **Sign draft macOS release** (`sign-release.yml`), and
**Verify and publish signed release** (`publish-signed.yml`). Pushes to `main`
do not cut releases automatically.

A release version without a `-` pre-release suffix (such as `1.0.0`) produces a
normal (final, non-pre-release) GitHub release and release notes without
"preview" wording. A version with a pre-release suffix (such as
`0.1.0-preview.YYYYMMDDHHMMSS`) keeps GitHub pre-release status and preview
release notes. The in-app updater, Homebrew tap publisher
(`scripts/publish-tap.sh`), Windows install script and website release metadata
builder all order versions with Semantic Versioning (reading up to 100 releases so
older previews never push a final release out of view), so a final release
outranks every `0.1.0-preview.*` build and existing preview installs are
offered it automatically. Once a final release exists, a later pre-release
(such as `1.1.0-rc.1`) is never offered to a copy running a final release: the
in-app updater checks final releases only for those copies, the website and
Windows install script serve the highest final release, the Homebrew tap keeps
the final release, and `release.yml` carries `min_version` forward from the
latest final release's `update-policy.json`.

To cut a release:

1. Dispatch **Build prebuilt installers** (`release.yml`) with the target
   version (for example `1.0.0`). It creates `vVERSION` and `axi/vVERSION` at
   the same commit, tests and builds all native packages (the Mac and Linux
   jobs build `watsagent-axi` from the same checkout and version; Windows does
   the same in `scripts/package-windows.ps1` and signs executables and Setup
   with Microsoft Artifact Signing), runs native AXI smoke tests, generates the
   Homebrew casks and source formulas, and creates a draft release.
2. Run **Sign draft macOS release** (`sign-release.yml`) with that version or
   tag to download the draft, sign and notarize both Mac architectures on the
   `wasync-signing` runner, and upload the signed Mac assets, `checksums.txt`,
   `watsagent.rb` and `wasync.rb` back to the draft. Certificates and notary
   credentials stay in that runner's Keychain. The certificate organization and
   core installer identifier are unchanged by the repository rename; AXI's
   signing identifier is `com.gehariharan.wasynctuicli.axi`. Legacy standalone
   AXI Mac archives were unsigned.
3. Run **Verify and publish signed release** (`publish-signed.yml`) with the
   version. It independently verifies the signed draft on both Mac CPUs and
   Windows, checks the full asset checksum manifest and generated formula
   contents, and publishes it (as a normal release for plain versions, or as a
   pre-release when the version carries a pre-release suffix). It updates
   `Casks/watsagent.rb`, `Formula/watsagent.rb`, `Formula/watsagent-axi.rb` and
   the deprecated `Casks/wasync.rb`, `Formula/wasync.rb`, `Formula/wasync-axi.rb`
   and `Formula/whatsapp-axi.rb` on this repository's `main` branch with the
   normal workflow token, then runs Homebrew installation checks. A failed
   publishing step can be retried; it must not change already published binaries
   or tags. Do not bypass notarization by publishing a draft directly.

To require older copies to update, pass the optional `min_version` input (for
example `1.0.0`) when dispatching `release.yml`. When set, the workflow
publishes `update-policy.json` (`{"min_version":"1.0.0"}`) with the release and
covers it in `checksums.txt`. Once a published release sets `min_version`,
subsequent releases carry that minimum forward automatically when `min_version`
is left empty; passing a higher version raises the minimum, and passing a lower
version is refused. Copies older than `min_version` show a blocking **Update
required** screen with the install action (even when automatic checks are
turned off) and tell `watsagent-axi` and MCP clients that an update is required.

Linux core binaries target glibc 2.35+; AXI binaries are static.

### Signing runner operation

The signing runner is `wasync-thor` (label `wasync-signing`) on thor. It must be
awake, online and logged in as the signing user, with its login Keychain unlocked.
Signing runs as a user LaunchAgent (`actions.runner.gehariharan-wasync.wasync-thor`)
in thor's auto-login desktop session.
The job prevents idle sleep while signing, but does not wake an offline Mac or
unlock a locked Keychain. After reboot, log in again. Jobs wait for an offline
runner; a failed build or signing check leaves a draft and keeps the tap on the
previous published version. Homebrew checks run after publication and report
failures in Actions. Do not run untrusted pull-request code on the signing runner.

The workflow uses existing local Apple credentials; no Apple private key or
password is exported to GitHub. First-time signing-tool approvals must be
completed in Terminal on thor. The runner starts at login and reconnects
automatically. Its installation is outside this repository at
`~/wasync-actions-runner` on thor.

Signing runs one at a time without cancelling an in-flight notarization.
Re-dispatching `sign-release.yml` or `publish-signed.yml` retries a failed
draft without a new commit.

### Manual packaging

Run on macOS or Linux with Go, a C compiler, Python 3 and the platform's packaging
tools installed:

```sh
scripts/package.sh 1.0.0
```

Outputs are written under `dist/VERSION/OS_ARCH/` (ignored by Git). Each build
contains version, commit and timestamp metadata, dependency license notices (for both
tools), a compressed executable archive and checksums. The Linux archive holds both
executables and `install.sh`; the macOS archive holds `watsagent` and `wasync` only. macOS builds
additionally contain a native `.pkg` with a separate, always-installed `watsagent-axi` component (with `wasync-axi`). The build compiles SQLite with FTS5 enabled and embeds the
result in the executable; it requires no separately installed SQLite package.
Linux executables use the build platform's libc, so the workflow uses Ubuntu
22.04 (glibc 2.35). macOS builds target macOS 15 or later.

For AXI's cross-platform archive packaging, see [its packaging helpers](../axi/docs/releasing.md).
For Windows core packaging, see the [Windows guide](windows.md).
The coordinated workflow and publication safeguards are described above.

The release job uses its temporary `GITHUB_TOKEN` to publish assets and update
this repository's Homebrew definitions. It no longer needs a deploy key for a
separate tap. Public Homebrew downloads do not require authentication. The
optional private-release download strategy uses `gh`; credentials are never
embedded in casks, download URLs or cache metadata.

### Signing a local core package with a Keychain profile

For a Gatekeeper-accepted core package, use Developer ID Application for the
executable and Developer ID Installer for the package, plus Apple notarization.
An Apple Development certificate or an Xcode account alone is not sufficient.

On the signing Mac, reuse the existing signing identities and `notarytool`
Keychain profile:

```sh
WASYNC_CODESIGN_IDENTITY='Developer ID Application: YOUR NAME (TEAMID)' \
WASYNC_INSTALLER_IDENTITY='Developer ID Installer: YOUR NAME (TEAMID)' \
WASYNC_NOTARY_PROFILE='wasync-notary' \
WASYNC_SIGNING_KEYCHAIN="$HOME/Library/Keychains/login.keychain-db" \
  scripts/package.sh 0.1.0
```

The optional notarization step rejects development/ad hoc signatures, submits
both the exact signed executable (in a temporary ZIP) and installer to Apple,
requires an `Accepted` result, staples and validates the installer ticket, and
checks the installer with Gatekeeper. Checksums are calculated after stapling.
Credentials are read from the signing Mac's Keychain profile; no Apple password
is passed in a script argument or committed to Git.

The raw CLI executable cannot hold a stapled ticket. Its code hash is registered
by notarization; Homebrew downloads the same signed executable and Gatekeeper
uses Apple's notarization lookup. The `.pkg` carries its own stapled ticket.
A signed release must run Homebrew E2E with `allow_unsigned_preview=false`.

Apple references: [Developer ID certificates](https://developer.apple.com/help/account/certificates/create-developer-id-certificates/)
and [Customizing the notarization workflow](https://developer.apple.com/documentation/security/customizing-the-notarization-workflow).

### Release signing on a separate Mac

The signing Mac does not need Go or GitHub credentials. Apple private keys and
the notarization profile remain in its login Keychain. Signing needs an
interactive unlock in the same SSH session; unlocking a previous SSH session
does not make credentials available to later connections.

1. Run **Build prebuilt installers** with a new version to create a draft.
   Download the resulting draft assets using `gh release download vVERSION`.
2. Copy all six macOS assets (two core archives, two core installers and two AXI
   archives) and `scripts/notarize.sh` and
   `scripts/sign-release-macos.sh` to the signing Mac. Run:

   ```sh
   WASYNC_CODESIGN_IDENTITY='Developer ID Application: YOUR NAME (TEAMID)' \
   WASYNC_INSTALLER_IDENTITY='Developer ID Installer: YOUR NAME (TEAMID)' \
   WASYNC_NOTARY_PROFILE=wasync-notary \
   WASYNC_SIGNING_KEYCHAIN="$HOME/Library/Keychains/login.keychain-db" \
     bash scripts/sign-release-macos.sh VERSION assets
   ```

   Enter the Mac login password at the Keychain prompt. Approve signing-key
   access on that Mac if macOS requests it. The script verifies CPU types and
   matching core archive/installer executables, requires the installer's AXI
   component to match the release version and CPU, signs and notarizes both binaries
   on both architectures, rebuilds the two-component installer around the signed
   binaries, validates Gatekeeper acceptance, and replaces the six
   assets only after all checks succeed. No executable is launched during signing.
   For first-time signing-key approval, run this from Terminal directly on the
   signing Mac and choose Always Allow for the signing tools when prompted.
   SSH cannot present those approval dialogs. CLI notarization is validated with
   `codesign --verify -R='notarized' --check-notarization`; `spctl --type execute`
   expects an app bundle. Installer validation uses `spctl --type install`.
3. Retrieve the signed assets. Recompute `checksums.txt` across all core and AXI
   archives and installers, and regenerate the cask with `scripts/homebrew-cask.py`
   (`--private` is only for private forks).
   Replace these assets, `checksums.txt`, `watsagent.rb` and `wasync.rb` in the **draft only**.
   Never overwrite a published release.
4. Run **Verify and publish signed release** with the version. It verifies the
   expected signing team, both architectures, notarization, installer tickets,
   checksums, and generated Homebrew definitions before publishing and updating
   the tap. Homebrew E2E then runs on Linux, Intel Mac and Apple Silicon with
   `allow_unsigned_preview=false`.

The signed publication workflow requires no Apple passwords or private keys in GitHub
Actions. Manual SSH signing requires an interactive Keychain unlock in that
session. The `sign-release.yml` workflow sets `WASYNC_SIGNING_UNATTENDED=1` and runs in
the logged-in desktop session, using its already-unlocked Keychain.

## Homebrew migration

See [Homebrew installation](../README.md#homebrew-installation) for the tap's
custom remote and platform-specific installation commands.
The [consolidation decision](architecture/ADR-002-monorepo.md) owns compatibility
and historical repository retention requirements.

TODO: once a release publishes `Formula/watsagent-axi.rb` to the tap, switch the Codex plugin's server command (`plugins/whatsapp/mcp.json`) and its setup skill's missing-tools check and Homebrew line (`plugins/whatsapp/skills/setup/SKILL.md`), plus the Codex plugin steps in `README.md`, `docs/architecture/ADR-003-mcp-tool-server.md` and `docs/architecture/threat-model.md`, to `watsagent-axi`.
