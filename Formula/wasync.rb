# Old name of watsagent. Installs it and keeps the wasync command.
class Wasync < Formula
  desc "Old name of watsagent; installs it and keeps the wasync command"
  homepage "https://github.com/gehariharan/wasync"
  url "https://api.github.com/repos/gehariharan/wasync/tarball/v0.1.0-preview.20261128112536"
  version "0.1.0-preview.20261128112536"
  sha256 "6ce1bd021f985c8e2f21c9a87b9cfd741cc85e3e8ca9cf600582f9fdc0f40dba"
  license "MIT"

  deprecate! date: "2026-11-29", because: "is now watsagent: brew install gehariharan/tap/watsagent"

  depends_on "gehariharan/tap/watsagent"

  def install
    bin.install_symlink Formula["gehariharan/tap/watsagent"].opt_bin/"watsagent" => "wasync"
  end

  test do
    assert_match "watsagent #{version} ", shell_output("#{bin}/wasync version 2>&1")
  end
end
