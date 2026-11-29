# Names come from brand.json. The old formula wasync installs this and keeps the wasync command.
class Watsagent < Formula
  desc "Local WhatsApp archive, terminal UI, and API for people and agents"
  homepage "https://github.com/gehariharan/wasync"
  url "https://api.github.com/repos/gehariharan/wasync/tarball/v0.1.0-preview.20261128112536"
  version "0.1.0-preview.20261128112536"
  sha256 "6ce1bd021f985c8e2f21c9a87b9cfd741cc85e3e8ca9cf600582f9fdc0f40dba"
  license "MIT"

  depends_on :linux
  depends_on "go" => :build

  def install
    ENV["CGO_ENABLED"] = "1"
    ENV["GOWORK"] = "off"
    ENV["GOTOOLCHAIN"] = "auto"
    ldflags = %W[
      -s -w
      -X github.com/gehariharan/wasync/internal/buildinfo.Version=#{version}
      -X github.com/gehariharan/wasync/internal/buildinfo.Commit=9eada17a0581
      -X github.com/gehariharan/wasync/internal/buildinfo.BuiltAt=#{time.iso8601}
    ]
    system "go", "build", *std_go_args(ldflags:), "-tags", "sqlite_fts5", "./cmd/watsagent"
  end

  test do
    assert_match "watsagent #{version} ", shell_output("#{bin}/watsagent version")
    system bin/"watsagent", "query", "version", "--v1", "--json"
  end
end
