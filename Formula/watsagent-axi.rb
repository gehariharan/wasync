# Names come from brand.json. The old formula wasync-axi installs this and keeps the wasync-axi command.
class WatsagentAxi < Formula
  desc "Agent-facing CLI that reads a local Watsagent WhatsApp archive"
  homepage "https://github.com/gehariharan/wasync"
  url "https://api.github.com/repos/gehariharan/wasync/tarball/v0.1.0-preview.20261128112536"
  version "0.1.0-preview.20261128112536"
  sha256 "6ce1bd021f985c8e2f21c9a87b9cfd741cc85e3e8ca9cf600582f9fdc0f40dba"
  license "MIT"

  livecheck do
    url "https://github.com/gehariharan/wasync"
    strategy :github_latest
  end

  depends_on "go" => :build
  on_linux do
    depends_on "gehariharan/tap/watsagent"
  end

  def install
    ENV["CGO_ENABLED"] = "0"
    ENV["GOWORK"] = "off"
    ENV["GOTOOLCHAIN"] = "auto"
    ldflags = %W[
      -s -w
      -X github.com/gehariharan/wasync/axi/internal/buildinfo.Version=#{version}
      -X github.com/gehariharan/wasync/axi/internal/buildinfo.Commit=9eada17a0581
      -X github.com/gehariharan/wasync/axi/internal/buildinfo.Date=#{time.iso8601}
    ]
    cd "axi" do
      system "go", "build", *std_go_args(ldflags:), "./cmd/watsagent-axi"
    end
  end

  def caveats
    if OS.linux?
      return "Watsagent is installed as a dependency. Run watsagent to pair and capture WhatsApp."
    end
    <<~EOS
      watsagent-axi reads WhatsApp data only through Watsagent; install it with:
        brew install --cask gehariharan/tap/watsagent
    EOS
  end

  test do
    assert_equal version.to_s, shell_output("#{bin}/watsagent-axi --version").strip
  end
end
