#!/bin/sh
# Installs Watsagent (the watsagent command) from this extracted archive,
# together with watsagent-axi (AXI for agents) when the archive has it. The
# older names, wasync and wasync-axi, are installed too and keep working.
# Needs no administrator access.
#
#   ./install.sh [--bin-dir DIR] [--axi-skill] [--axi-hooks]
#
# watsagent-axi is always installed (--with-axi is accepted and changes nothing)
# and stays inactive until you connect an agent from Watsagent's Connect an agent
# step. Without --axi-skill or --axi-hooks it asks nothing and changes no agent
# settings; with them it runs `watsagent-axi setup skill` / `setup hooks` after
# installing, which write to your agents' configuration.
set -eu

bin_dir="${HOME:-}/.local/bin"
skill=no
hooks=no

usage() {
  awk 'NR > 1 && !/^#/ { exit } NR > 1 { sub(/^# ?/, ""); print }' "$0"
}

while [ $# -gt 0 ]; do
  case "$1" in
    --bin-dir)
      [ $# -ge 2 ] || { echo "install.sh: --bin-dir needs a directory" >&2; exit 2; }
      bin_dir="$2"; shift ;;
    --with-axi) ;;
    --without-axi)
      echo "install.sh: --without-axi is no longer supported: watsagent-axi is always installed and stays inactive until you connect an agent from Watsagent" >&2
      exit 2 ;;
    --axi-skill) skill=yes ;;
    --axi-hooks) hooks=yes ;;
    -h|--help) usage; exit 0 ;;
    *) echo "install.sh: unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done
if [ -z "$bin_dir" ] || [ "$bin_dir" = "/.local/bin" ]; then
  echo "install.sh: cannot determine where to install; pass --bin-dir DIR" >&2
  exit 2
fi

here="$(cd "$(dirname "$0")" && pwd)"
for command in watsagent wasync; do
  [ -f "$here/$command" ] || { echo "install.sh: $command is not next to this script" >&2; exit 1; }
done
if { [ "$skill" = yes ] || [ "$hooks" = yes ]; } && [ ! -f "$here/watsagent-axi" ]; then
  echo "install.sh: watsagent-axi is not in this archive" >&2
  exit 1
fi

mkdir -p "$bin_dir"
for command in watsagent wasync; do
  install -m 755 "$here/$command" "$bin_dir/$command"
  echo "Installed $command to $bin_dir/$command"
done
if [ -f "$here/watsagent-axi" ]; then
  for command in watsagent-axi wasync-axi; do
    install -m 755 "$here/$command" "$bin_dir/$command"
    echo "Installed $command to $bin_dir/$command"
  done
  # Keep the old name, whatsapp-axi, as a link unless another program owns it.
  old="$bin_dir/whatsapp-axi"
  if [ -L "$old" ]; then
    [ "$(readlink "$old")" = wasync-axi ] && own=yes || own=no
  elif [ ! -e "$old" ] || LC_ALL=C grep -aq 'gehariharan/wasync/axi' "$old" 2>/dev/null; then
    own=yes
  else
    own=no
  fi
  if [ "$own" = yes ]; then
    ln -sf wasync-axi "$old"
  else
    echo "Left $old alone: it is another program."
  fi
  if [ "$skill" = yes ]; then "$bin_dir/watsagent-axi" setup skill; fi
  if [ "$hooks" = yes ]; then "$bin_dir/watsagent-axi" setup hooks; fi
  if [ "$skill" != yes ] && [ "$hooks" != yes ]; then
    echo "No agent settings were changed. To let an AI agent use Watsagent, use Watsagent's Connect an agent step."
  fi
fi

case ":${PATH:-}:" in
  *":$bin_dir:"*) ;;
  *) echo "Add $bin_dir to your PATH, for example: export PATH=\"$bin_dir:\$PATH\"" ;;
esac
"$bin_dir/watsagent" version
