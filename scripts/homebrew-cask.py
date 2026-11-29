#!/usr/bin/env python3
"""Generate the binary-only Homebrew casks from both native macOS archives.

OUTPUT is the deprecated wasync cask; the watsagent cask is written beside it
as watsagent.rb. Both read the same wasync_VERSION_darwin_ARCH.tar.gz archives,
which carry the watsagent and wasync commands."""
import argparse
import hashlib
from pathlib import Path
import re

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("version")
parser.add_argument("directory")
parser.add_argument("output")
parser.add_argument("--private", action="store_true", help="use GitHub CLI authentication for private assets")
args = parser.parse_args()
version, directory, output = args.version, args.directory, Path(args.output)
if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9][A-Za-z0-9.-]*)?", version):
    parser.error("invalid version")
require = 'require_relative "../lib/wasync_github_release_download_strategy"\n\n' if args.private else ""
strategy = ",\n      using: WasyncGitHubReleaseDownloadStrategy" if args.private else ""
dependency = '  depends_on formula: "gh"\n' if args.private else ""
hashes = {}
for architecture in ("arm64", "amd64"):
    artifact = Path(directory) / f"wasync_{version}_darwin_{architecture}.tar.gz"
    hashes[architecture] = hashlib.sha256(artifact.read_bytes()).hexdigest()


def cask(token, name, middle, body):
    return f'''# Generated from release archive checksums. Installs a prebuilt executable.
{require}cask "{token}" do
  arch arm: "arm64", intel: "amd64"

  version "{version}"
  sha256 arm:   "{hashes['arm64']}",
         intel: "{hashes['amd64']}"

  url "https://github.com/gehariharan/wasync/releases/download/v#{{version}}/wasync_#{{version}}_darwin_#{{arch}}.tar.gz"{strategy}
  name "{name}"
  desc "Local WhatsApp archive with a terminal UI and agent query CLI"
  homepage "https://github.com/gehariharan/wasync"
{middle}
  depends_on macos: :sequoia
{dependency}
{body}end
'''


output.with_name("watsagent.rb").write_text(cask("watsagent", "Watsagent", "", '''  binary "watsagent"

  caveats <<~EOS
    Watsagent is installed. To let AI agents such as Claude Code, Codex or OpenCode use it,
    also install the optional AXI for agents tool (it changes no agent settings by itself):
      brew install gehariharan/tap/watsagent-axi
  EOS
'''), encoding="utf-8")
output.write_text(cask("wasync", "wasync", '''
  deprecate! date: "2026-11-29", because: "is now watsagent: brew install --cask gehariharan/tap/watsagent"
''', '''  depends_on cask: "gehariharan/tap/watsagent"

  binary "wasync"

  caveats <<~EOS
    wasync is now Watsagent. Its command is watsagent; the wasync command still works for now.
  EOS
'''), encoding="utf-8")
