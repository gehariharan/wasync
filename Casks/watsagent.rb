# Names come from brand.json. The archive name stays wasync_ so installed copies can update.
cask "watsagent" do
  arch arm: "arm64", intel: "amd64"

  version "0.1.0-preview.20261128112536"
  sha256 arm:   "7e2845a78273b51583df0b11a572c1852fcf938f715f51467e874f94c364cd0e",
         intel: "fd224bff7a3bd138310b449e6dee119f6ea613f9f3fa7d85e279cc1c10a0b53f"

  url "https://github.com/gehariharan/wasync/releases/download/v#{version}/wasync_#{version}_darwin_#{arch}.tar.gz"
  name "Watsagent"
  desc "Local WhatsApp archive with a terminal UI and an agent command"
  homepage "https://github.com/gehariharan/wasync"

  depends_on macos: :sequoia

  # This release's archive still contains the wasync binary. The next archive contains watsagent.
  binary "wasync", target: "watsagent"

  caveats <<~EOS
    Watsagent is installed as the watsagent command. The wasync command still works and prints the new name.
    To let AI agents use it, also install:
      brew install gehariharan/tap/watsagent-axi
  EOS
end
