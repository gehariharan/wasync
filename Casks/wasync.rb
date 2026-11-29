# Generated from release archive checksums. Installs a prebuilt executable.
cask "wasync" do
  arch arm: "arm64", intel: "amd64"

  version "0.1.0-preview.20261129192033"
  sha256 arm:   "99e46e70c900d2f9b5cd1fe22f9ee542aca950b75c6c53aeaa6f752634b5a8a6",
         intel: "77b2d8046be5a91a1f33c412c38711364227f7d3b637f7b1a778aca9aa8c0398"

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
