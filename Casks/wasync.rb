# Generated from release archive checksums. Installs a prebuilt executable.
cask "wasync" do
  arch arm: "arm64", intel: "amd64"

  version "1.0.0"
  sha256 arm:   "ffd4f919ff6c691039241da024c0690e4e1f00628bf1d3b64b1bef93a969eee4",
         intel: "41129a88b1e1b3832c1dbf81fe468166113ab4b24ac2b4caabe674d46a8eaaa1"

  url "https://github.com/gehariharan/wasync/releases/download/v#{version}/wasync_#{version}_darwin_#{arch}.tar.gz"
  name "wasync"
  desc "Local WhatsApp archive with a terminal UI and agent query CLI"
  homepage "https://github.com/gehariharan/wasync"

  deprecate! date: "2026-11-29", because: "is now watsagent: brew install --cask gehariharan/tap/watsagent"

  depends_on macos: :sequoia

  depends_on cask: "gehariharan/tap/watsagent"

  binary "wasync"

  caveats <<~EOS
    wasync is now Watsagent. Its command is watsagent; the wasync command still works for now.
  EOS
end
