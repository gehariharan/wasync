# Old name. Install Watsagent and keep a wasync command that points at it.
cask "wasync" do
  version "0.1.0-preview.20261128112536"
  sha256 "7e2845a78273b51583df0b11a572c1852fcf938f715f51467e874f94c364cd0e"

  url "https://github.com/gehariharan/wasync/releases/download/v#{version}/wasync_#{version}_darwin_arm64.tar.gz"
  name "wasync"
  desc "Old name of Watsagent"
  homepage "https://github.com/gehariharan/wasync"

  depends_on macos: :sequoia
  depends_on cask: "gehariharan/tap/watsagent"

  deprecate! date: "2026-11-29", because: "is now watsagent: brew install --cask gehariharan/tap/watsagent"

  caveats <<~EOS
    wasync is now Watsagent. Install it with:
      brew install --cask gehariharan/tap/watsagent
  EOS
end
