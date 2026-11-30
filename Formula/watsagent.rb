# Generated from the wasync monorepo release. Do not edit by hand.
class Watsagent < Formula
  desc "Local WhatsApp archive, terminal UI, and API for people and agents"
  homepage "https://github.com/gehariharan/wasync"
  url "https://api.github.com/repos/gehariharan/wasync/tarball/v1.0.0"
  version "1.0.0"
  sha256 "fe9c2910df87e2097a72d0784b3c1dab09e2cb08e18c5b0feddb56d5dd8c359f"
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
      -X github.com/gehariharan/wasync/internal/buildinfo.Commit=72a0634f06f8
      -X github.com/gehariharan/wasync/internal/buildinfo.BuiltAt=#{time.iso8601}
    ]
    system "go", "build", *std_go_args(ldflags:), "-tags", "sqlite_fts5", "./cmd/watsagent"
  end

  test do
    assert_match "watsagent #{version} ", shell_output("#{bin}/watsagent version")
    system bin/"watsagent", "query", "version", "--v1", "--json"
  end
end
