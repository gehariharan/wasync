# Generated from the wasync monorepo release. Do not edit by hand.
class Watsagent < Formula
  desc "Local WhatsApp archive, terminal UI, and API for people and agents"
  homepage "https://github.com/gehariharan/wasync"
  url "https://api.github.com/repos/gehariharan/wasync/tarball/v0.1.0-preview.20261129192033"
  version "0.1.0-preview.20261129192033"
  sha256 "46948ec666ec5556fd086d1b6e02c5acf4ad7918d11d28793c479ddc0a217f94"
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
      -X github.com/gehariharan/wasync/internal/buildinfo.Commit=58d5b1ec8687
      -X github.com/gehariharan/wasync/internal/buildinfo.BuiltAt=#{time.iso8601}
    ]
    system "go", "build", *std_go_args(ldflags:), "-tags", "sqlite_fts5", "./cmd/watsagent"
  end

  test do
    assert_match "watsagent #{version} ", shell_output("#{bin}/watsagent version")
    system bin/"watsagent", "query", "version", "--v1", "--json"
  end
end
