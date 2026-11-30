# Generated from release archive checksums. Installs a prebuilt executable.
cask "watsagent" do
  arch arm: "arm64", intel: "amd64"

  version "1.0.0"
  sha256 arm:   "ffd4f919ff6c691039241da024c0690e4e1f00628bf1d3b64b1bef93a969eee4",
         intel: "41129a88b1e1b3832c1dbf81fe468166113ab4b24ac2b4caabe674d46a8eaaa1"

  url "https://github.com/gehariharan/wasync/releases/download/v#{version}/wasync_#{version}_darwin_#{arch}.tar.gz"
  name "Watsagent"
  desc "Local WhatsApp archive with a terminal UI and agent query CLI"
  homepage "https://github.com/gehariharan/wasync"

  depends_on macos: :sequoia

  binary "watsagent"

  caveats <<~EOS
    Watsagent is installed. To let AI agents such as Claude Code, Codex or OpenCode use it,
    also install the optional AXI for agents tool (it changes no agent settings by itself):
      brew install gehariharan/tap/watsagent-axi
  EOS
end
