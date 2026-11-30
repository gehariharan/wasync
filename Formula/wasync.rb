# Generated from the wasync monorepo release. Do not edit by hand.
class Wasync < Formula
  desc "Old name of watsagent; installs it and keeps the wasync command"
  homepage "https://github.com/gehariharan/wasync"
  url "https://api.github.com/repos/gehariharan/wasync/tarball/v1.0.0"
  version "1.0.0"
  sha256 "fe9c2910df87e2097a72d0784b3c1dab09e2cb08e18c5b0feddb56d5dd8c359f"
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
