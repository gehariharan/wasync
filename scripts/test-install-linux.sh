#!/usr/bin/env bash
# Tests packaging/linux/install.sh, the script shipped in the Linux archive.
#
#   scripts/test-install-linux.sh                    stub programs, any platform
#   scripts/test-install-linux.sh ARCHIVE VERSION    also the real archive's binaries
#
# Everything runs under a temporary HOME, so no real agent settings are touched.
set -euo pipefail
project_dir="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fail() { echo "test-install-linux: FAIL: $*" >&2; exit 1; }
pass() { echo "test-install-linux: ok - $*"; }

# A fake extracted archive: stub programs that log any `setup` request.
stage="$work/archive"
mkdir -p "$stage"
cp "$project_dir/packaging/linux/install.sh" "$stage/install.sh"
for command in watsagent wasync; do
  cat > "$stage/$command" <<'STUB'
#!/bin/sh
echo "watsagent 0.0.0-stub linux/amd64"
STUB
done
cat > "$stage/watsagent-axi" <<'STUB'
#!/bin/sh
if [ "${1:-}" = setup ]; then echo "$*" >> "$STUB_LOG"; exit 0; fi
echo 0.0.0-stub
STUB
cat > "$stage/wasync-axi" <<'STUB'
#!/bin/sh
if [ "${1:-}" = setup ]; then echo "old name $*" >> "$STUB_LOG"; exit 0; fi
echo 0.0.0-stub
STUB
chmod 755 "$stage/install.sh" "$stage/watsagent" "$stage/wasync" "$stage/watsagent-axi" "$stage/wasync-axi"
all_installed() { [[ -x "$1/watsagent" && -x "$1/wasync" && -x "$1/watsagent-axi" && -x "$1/wasync-axi" ]]; }

# run NAME ARGS...: fresh HOME and non-interactive stdin; sets $bin and $log.
run() {
  name="$1"; shift
  home="$work/$name-home"; mkdir -p "$home"
  bin="$home/bin"; log="$work/$name.log"; : > "$log"
  STUB_LOG="$log" HOME="$home" "$stage/install.sh" --bin-dir "$bin" "$@" < /dev/null > "$work/$name.out" 2>&1
}

run default
all_installed "$bin" || fail "a run without flags did not install watsagent, watsagent-axi and their older names"
[[ ! -s "$log" ]] || fail "installing changed agent settings"
grep -q 'Connect an agent' "$work/default.out" || fail "output does not say agents are connected later from Watsagent"
pass "a run without flags installs watsagent, watsagent-axi, wasync and wasync-axi and changes no agent settings"

[[ -L "$bin/whatsapp-axi" && "$(readlink "$bin/whatsapp-axi")" == wasync-axi ]] || fail "install.sh did not link the old name whatsapp-axi"
pass "the old name whatsapp-axi links to wasync-axi"

home="$work/oldname-home"; mkdir -p "$home/bin"
printf 'old build of github.com/gehariharan/wasync/axi\n' > "$home/bin/whatsapp-axi"
HOME="$home" "$stage/install.sh" --bin-dir "$home/bin" < /dev/null > /dev/null 2>&1
[[ -L "$home/bin/whatsapp-axi" ]] || fail "an old wasync whatsapp-axi was not replaced by the link"
home="$work/foreign-home"; mkdir -p "$home/bin"
printf '#!/bin/sh\necho another tool\n' > "$home/bin/whatsapp-axi"
HOME="$home" "$stage/install.sh" --bin-dir "$home/bin" < /dev/null > "$work/foreign.out" 2>&1
[[ ! -L "$home/bin/whatsapp-axi" ]] && grep -q 'another tool' "$home/bin/whatsapp-axi" || fail "another program named whatsapp-axi was replaced"
grep -q 'Left .*whatsapp-axi alone' "$work/foreign.out" || fail "install.sh did not say it left another whatsapp-axi alone"
pass "an old wasync whatsapp-axi becomes the link; another program of that name is kept"

home="$work/brewlink-home"; mkdir -p "$home/bin" "$home/Cellar"
printf 'brew build of github.com/gehariharan/wasync/axi\n' > "$home/Cellar/whatsapp-axi"
ln -s ../Cellar/whatsapp-axi "$home/bin/whatsapp-axi"
HOME="$home" "$stage/install.sh" --bin-dir "$home/bin" < /dev/null > "$work/brewlink.out" 2>&1
[[ "$(readlink "$home/bin/whatsapp-axi")" == ../Cellar/whatsapp-axi ]] || fail "a package manager's whatsapp-axi link was replaced"
grep -q 'Left .*whatsapp-axi alone' "$work/brewlink.out" || fail "install.sh did not say it left a foreign whatsapp-axi link alone"
HOME="$work/default-home" "$stage/install.sh" --bin-dir "$work/default-home/bin" < /dev/null > /dev/null 2>&1
[[ "$(readlink "$work/default-home/bin/whatsapp-axi")" == wasync-axi ]] || fail "re-installing lost the whatsapp-axi link"
pass "a whatsapp-axi link owned by another installer is kept; our own link survives a re-install"

# An archive without the AXI commands still installs watsagent and wasync.
noaxi="$work/noaxi-archive"; mkdir -p "$noaxi"
cp "$stage/install.sh" "$stage/watsagent" "$stage/wasync" "$noaxi/"
home="$work/noaxi-home"; mkdir -p "$home"
HOME="$home" "$noaxi/install.sh" --bin-dir "$home/bin" < /dev/null > /dev/null 2>&1 || fail "an archive without the AXI commands did not install"
[[ -x "$home/bin/watsagent" && -x "$home/bin/wasync" && ! -e "$home/bin/watsagent-axi" && ! -e "$home/bin/wasync-axi" && ! -e "$home/bin/whatsapp-axi" ]] || fail "an archive without the AXI commands installed the wrong files"
pass "an archive without the AXI commands installs watsagent and wasync alone"

home="$work/defaultdir-home"; mkdir -p "$home"
HOME="$home" "$stage/install.sh" < /dev/null > /dev/null 2>&1
all_installed "$home/.local/bin" || fail "default directory is not ~/.local/bin"
pass "default install directory is ~/.local/bin"

"$stage/install.sh" --help > "$work/help.out" 2>&1 || fail "--help failed"
grep -q -- '--axi-skill' "$work/help.out" || fail "--help does not describe the options"
if grep -qE '^(set |bin_dir=|usage\(\))' "$work/help.out"; then fail "--help printed script code: $(cat "$work/help.out")"; fi
pass "--help prints the comment header only"

# Older invocations keep working: --with-axi changes nothing, and --axi-skill
# and --axi-hooks run only the setup they name.
run withaxi --with-axi || fail "--with-axi was refused"
all_installed "$bin" && [[ ! -s "$log" ]] || fail "--with-axi did not install both tools without touching agent settings"
pass "--with-axi is accepted and changes no agent settings"
run skill --axi-skill || fail "--axi-skill was refused"
[[ "$(cat "$log")" == "setup skill" ]] || fail "--axi-skill ran: $(cat "$log")"
run hooks --axi-hooks || fail "--axi-hooks was refused"
[[ "$(cat "$log")" == "setup hooks" ]] || fail "--axi-hooks ran: $(cat "$log")"
run both --axi-skill --axi-hooks || fail "--axi-skill --axi-hooks was refused"
[[ "$(cat "$log")" == $'setup skill\nsetup hooks' ]] || fail "--axi-skill --axi-hooks ran: $(cat "$log")"
pass "--axi-skill and --axi-hooks run only the setup they name"

for option in --nonsense --without-axi; do
  if run "refused$option" "$option"; then fail "option $option should be refused"; fi
  [[ ! -s "$log" && ! -e "$bin/watsagent" && ! -e "$bin/wasync" ]] || fail "option $option installed something or changed agent settings"
done
grep -q 'watsagent-axi is always installed' "$work/refused--without-axi.out" || fail "--without-axi refusal does not say why"
pass "unknown options and --without-axi are refused"

# In a real terminal the script must not ask anything or change agent settings.
python3 - "$stage/install.sh" "$work/tty-home" "$work/tty.log" <<'PY2' || fail "interactive run failed"
import os, pty, select, subprocess, sys
script, home, log = sys.argv[1:]
os.makedirs(home, exist_ok=True)
open(log, "w").close()
master, slave = pty.openpty()
proc = subprocess.Popen([script, "--bin-dir", home + "/bin"], stdin=slave, stdout=slave, stderr=slave,
                        env=dict(os.environ, HOME=home, STUB_LOG=log), close_fds=True)
os.close(slave)
seen = b""
while True:
    ready, _, _ = select.select([master], [], [], 15)
    if not ready:
        proc.kill()
        sys.exit("timed out; the installer may be waiting for an answer; saw: " + seen.decode(errors="replace"))
    try:
        chunk = os.read(master, 4096)
    except OSError:
        break
    if not chunk:
        break
    seen += chunk
code = proc.wait()
if b"[y/N]" in seen:
    sys.exit("the installer asked a question: " + seen.decode(errors="replace"))
sys.exit(code)
PY2
all_installed "$work/tty-home/bin" || fail "interactive run did not install both tools"
[[ ! -s "$work/tty.log" ]] || fail "interactive run changed agent settings"
pass "in a terminal it asks nothing, installs both tools and changes no agent settings"

if [[ $# -ge 2 ]]; then
  archive="$1"; version="$2"
  real="$work/real"; mkdir -p "$real"
  tar -xzf "$archive" -C "$real"
  for file in watsagent watsagent-axi wasync wasync-axi install.sh README.md LICENSE THIRD_PARTY_LICENSES; do
    [[ -e "$real/$file" ]] || fail "archive is missing $file"
  done
  home="$work/real-home"; mkdir -p "$home"
  HOME="$home" "$real/install.sh" --bin-dir "$home/bin" < /dev/null > /dev/null
  for command in watsagent-axi wasync-axi; do
    [[ "$("$home/bin/$command" --version 2>/dev/null)" == "$version" ]] || fail "installed $command is not version $version"
  done
  [[ "$("$home/bin/whatsapp-axi" --version 2>/dev/null)" == "$version" ]] || fail "the old name whatsapp-axi does not run wasync-axi $version"
  for command in watsagent wasync; do
    "$home/bin/$command" version 2>/dev/null | grep -qF "watsagent $version " || fail "installed $command is not version $version"
  done
  [[ -z "$(find "$home" -mindepth 1 -maxdepth 1 ! -name bin)" ]] || fail "installing wrote outside the bin directory"
  pass "real archive $version: installs both tools at one version and writes nothing else"
fi
echo "test-install-linux: all checks passed"
