# Generated from the wasync monorepo release. Do not edit by hand.
class Wasync < Formula
  desc "Old name of watsagent; installs it and keeps the wasync command"
  homepage "https://github.com/gehariharan/wasync"
  url "https://api.github.com/repos/gehariharan/wasync/tarball/v0.1.0-preview.20261129192033"
  version "0.1.0-preview.20261129192033"
  sha256 "46948ec666ec5556fd086d1b6e02c5acf4ad7918d11d28793c479ddc0a217f94"
  license "MIT"

  deprecate! date: "2026-11-29", because: "is now watsagent: brew install gehariharan/tap/watsagent"

  depends_on :linux
  depends_on "gehariharan/tap/watsagent"

  def install
    bin.install_symlink Formula["gehariharan/tap/watsagent"].opt_bin/"watsagent" => "wasync"
  end

  test do
    assert_match "#{version} ", shell_output("#{bin}/wasync version")
  end
end
