# Evaluates the generated casks with a minimal stand-in for Homebrew's cask DSL
# and checks what each installs. Usage: ruby test-homebrew-cask.rb DIR VERSION [private]
dir, version, mode = ARGV
private_mode = mode == "private"

class CaskSpec
  attr_reader :token, :fields, :binaries, :depends

  def initialize(token)
    @token, @fields, @binaries, @depends = token, {}, [], []
  end

  def arch(**options) = options.empty? ? "ARCH" : nil

  def version(value = nil)
    return @fields[:version] if value.nil?
    @fields[:version] = value
  end
  def caveats(text) = @fields[:caveats] = text
  def sha256(**hashes) = @fields[:sha256] = hashes
  def binary(name) = @binaries << name
  def depends_on(**dependency) = @depends << dependency
  def deprecate!(date:, because:) = @fields[:deprecate] = {date: date, because: because}

  %i[name desc homepage].each do |key|
    define_method(key) { |value| @fields[key] = value }
  end

  def url(value, **options)
    @fields[:url] = value
    @fields[:url_options] = options
  end
end

class WasyncGitHubReleaseDownloadStrategy; end

$casks = {}
define_method(:require_relative) { |_| true }
define_method(:cask) do |token, &block|
  spec = CaskSpec.new(token)
  spec.instance_eval(&block)
  $casks[token] = spec
end

def check(ok, message) = (ok or raise message)

%w[watsagent wasync].each { |token| load File.join(dir, "#{token}.rb") }
new_cask, old_cask = $casks.fetch("watsagent"), $casks.fetch("wasync")
archive = "https://github.com/gehariharan/wasync/releases/download/v#{version}/wasync_#{version}_darwin_ARCH.tar.gz"
[new_cask, old_cask].each do |c|
  check c.fields[:version] == version, "#{c.token}: wrong version #{c.fields[:version].inspect}"
  check c.fields[:url] == archive, "#{c.token}: wrong archive #{c.fields[:url].inspect}"
  check c.fields[:sha256].keys.sort == %i[arm intel], "#{c.token}: wrong checksums"
  check c.depends.include?(macos: :sequoia), "#{c.token}: lost the macOS requirement"
  check c.depends.include?(formula: "gh") == private_mode, "#{c.token}: wrong gh dependency"
  check (c.fields[:url_options][:using] == WasyncGitHubReleaseDownloadStrategy) == private_mode, "#{c.token}: wrong download strategy"
end
check new_cask.fields[:name] == "Watsagent", "watsagent cask has the wrong name"
check new_cask.binaries == ["watsagent"], "watsagent cask installs #{new_cask.binaries.inspect}"
check new_cask.fields[:deprecate].nil?, "watsagent cask is deprecated"
check new_cask.fields[:caveats].include?("brew install gehariharan/tap/watsagent-axi"), "watsagent cask does not offer watsagent-axi"
check old_cask.binaries == ["wasync"], "wasync cask installs #{old_cask.binaries.inspect}"
check old_cask.depends.include?(cask: "gehariharan/tap/watsagent"), "wasync cask does not install watsagent"
check old_cask.fields.dig(:deprecate, :because).to_s.include?("brew install --cask gehariharan/tap/watsagent"), "wasync cask is not deprecated toward watsagent"
check (new_cask.binaries & old_cask.binaries).empty?, "both casks install the same command"
