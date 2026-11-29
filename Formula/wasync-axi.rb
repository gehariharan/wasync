# Old name of watsagent-axi. Installs it and keeps the wasync-axi command.
class WasyncAxi < Formula
  desc "Old name of watsagent-axi; installs it and keeps the wasync-axi command"
  homepage "https://github.com/gehariharan/wasync"
  url "https://api.github.com/repos/gehariharan/wasync/tarball/v0.1.0-preview.20261128112536"
  version "0.1.0-preview.20261128112536"
  sha256 "6ce1bd021f985c8e2f21c9a87b9cfd741cc85e3e8ca9cf600582f9fdc0f40dba"
  license "MIT"

  deprecate! date: "2026-11-29", because: "is now watsagent-axi: brew install gehariharan/tap/watsagent-axi"

  depends_on "gehariharan/tap/watsagent-axi"

  def install
    bin.install_symlink Formula["gehariharan/tap/watsagent-axi"].opt_bin/"watsagent-axi" => "wasync-axi"
  end

  test do
    assert_equal version.to_s, shell_output("#{bin}/wasync-axi --version").strip
  end
end
