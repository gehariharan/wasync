#!/usr/bin/env bash
# Maintainer tool: build the native watsagent and watsagent-axi binaries, their
# older names wasync and wasync-axi, the archive, and on macOS the installer and
# the app's disk image. Every program carries the same VERSION. The macOS
# installer always installs both tools, and the app always carries watsagent-axi,
# unused until an agent is connected.
set -euo pipefail

version="${1:-}"
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9.-]*)?$ ]]; then
  echo "Usage: scripts/package.sh VERSION (example: 0.1.0-preview.1)" >&2
  exit 1
fi
project_dir="$(cd "$(dirname "$0")/.." && pwd)"
cd "$project_dir"
platform="$(go env GOHOSTOS)"
architecture="$(go env GOHOSTARCH)"
case "$platform/$architecture" in
  darwin/arm64|darwin/amd64|linux/arm64|linux/amd64) ;;
  *) echo "Unsupported native release target: $platform/$architecture" >&2; exit 1 ;;
esac
out="$project_dir/dist/$version/${platform}_${architecture}"
mkdir -p "$out"
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
commit="$(git rev-parse --short=12 HEAD)"
if [[ -n "$(git status --porcelain --untracked-files=normal)" ]]; then commit="$commit-dirty"; fi
built_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
if [[ "$platform" == darwin ]]; then
  export MACOSX_DEPLOYMENT_TARGET=15.0
  if [[ -n "${WASYNC_NOTARY_PROFILE:-}" && ( -z "${WASYNC_CODESIGN_IDENTITY:-}" || -z "${WASYNC_INSTALLER_IDENTITY:-}" ) ]]; then
    echo 'Notarized packages require Developer ID Application and Developer ID Installer identities.' >&2
    exit 1
  fi
fi
for command in watsagent wasync; do
  CGO_ENABLED=1 GOOS="$platform" GOARCH="$architecture" go build -trimpath -tags sqlite_fts5 \
    -ldflags "-s -w -X github.com/gehariharan/wasync/internal/buildinfo.Version=$version -X github.com/gehariharan/wasync/internal/buildinfo.Commit=$commit -X github.com/gehariharan/wasync/internal/buildinfo.BuiltAt=$built_at" \
    -o "$stage/$command" "./cmd/$command"
done
axi_buildinfo=github.com/gehariharan/wasync/axi/internal/buildinfo
for command in watsagent-axi wasync-axi; do
  (cd axi && CGO_ENABLED=0 GOOS="$platform" GOARCH="$architecture" go build -trimpath \
    -ldflags "-s -w -X $axi_buildinfo.Version=$version -X $axi_buildinfo.Commit=$commit -X $axi_buildinfo.Date=$built_at" \
    -o "$stage/$command" "./cmd/$command")
done
if [[ "$platform" == darwin ]]; then
  for command in watsagent wasync watsagent-axi wasync-axi; do
    identifier=com.gehariharan.wasynctuicli
    if [[ "$command" == *-axi ]]; then identifier=com.gehariharan.wasynctuicli.axi; fi
    if [[ -n "${WASYNC_CODESIGN_IDENTITY:-}" ]]; then
      codesign --force --options runtime --timestamp --identifier "$identifier" --sign "$WASYNC_CODESIGN_IDENTITY" "$stage/$command"
    else
      codesign --force --sign - "$stage/$command"
    fi
  done
fi
"$stage/watsagent" version
"$stage/wasync" version
for command in watsagent-axi wasync-axi; do
  if [[ "$("$stage/$command" --version)" != "$version" ]]; then
    echo "$command does not report version $version; every tool must ship from one release." >&2
    exit 1
  fi
done
cp README.md "$stage/README.md"
cp LICENSE "$stage/LICENSE"
python3 scripts/collect-licenses.py "$stage/THIRD_PARTY_LICENSES"
name="wasync_${version}_${platform}_${architecture}"
if [[ "$platform" == darwin ]]; then
  # The signing step and the Homebrew cask expect watsagent and wasync alone in the Mac archive.
  tar -czf "$out/$name.tar.gz" -C "$stage" watsagent wasync README.md LICENSE THIRD_PARTY_LICENSES
else
  # Linux: install.sh installs both tools; extracting installs nothing.
  install -m 755 packaging/linux/install.sh "$stage/install.sh"
  tar -czf "$out/$name.tar.gz" -C "$stage" watsagent watsagent-axi wasync wasync-axi install.sh README.md LICENSE THIRD_PARTY_LICENSES
fi

if [[ "$platform" == darwin ]]; then
  # Two component packages joined by packaging/macos/distribution.xml; both are
  # always installed.
  mkdir -p "$stage/payload/usr/local/bin" "$stage/payload/usr/local/share/wasync" "$stage/hooks" \
    "$stage/axi-payload/usr/local/bin" "$stage/axi-hooks" "$stage/components"
  cp -R "$stage/THIRD_PARTY_LICENSES" "$stage/payload/usr/local/share/wasync/"
  cp LICENSE "$stage/payload/usr/local/share/wasync/LICENSE"
  install -m 755 "$stage/watsagent" "$stage/payload/usr/local/bin/watsagent"
  install -m 755 "$stage/wasync" "$stage/payload/usr/local/bin/wasync"
  install -m 755 "$stage/watsagent-axi" "$stage/axi-payload/usr/local/bin/watsagent-axi"
  install -m 755 "$stage/wasync-axi" "$stage/axi-payload/usr/local/bin/wasync-axi"
  install -m 755 packaging/macos/scripts/axi-preinstall "$stage/axi-hooks/preinstall"
  install -m 755 packaging/macos/scripts/axi-postinstall "$stage/axi-hooks/postinstall"
  # Refuse installation on the wrong CPU rather than installing an unusable CLI.
  if [[ "$architecture" == arm64 ]]; then expected_cpu=arm64; else expected_cpu=x86_64; fi
  cat > "$stage/hooks/preinstall" <<HOOK
#!/bin/sh
set -eu
if [ "\$(uname -m)" != "$expected_cpu" ]; then
  echo "Download the Watsagent installer matching this Mac's CPU ($expected_cpu required)." >&2
  exit 1
fi
major="\$(sw_vers -productVersion | cut -d. -f1)"
if [ "\$major" -lt 15 ]; then
  echo "This Watsagent package requires macOS 15 or later." >&2
  exit 1
fi
for command in watsagent wasync; do
  if [ -L "/usr/local/bin/\$command" ]; then
    echo "A symlink already owns /usr/local/bin/\$command. Uninstall that installation before using this package." >&2
    exit 1
  fi
done
HOOK
  chmod 755 "$stage/hooks/preinstall"
  component_args=(--install-location / --ownership recommended --version "${version%%-*}")
  pkgbuild --root "$stage/payload" --scripts "$stage/hooks" --identifier com.gehariharan.wasynctuicli \
    "${component_args[@]}" "$stage/components/wasync.pkg"
  pkgbuild --root "$stage/axi-payload" --scripts "$stage/axi-hooks" --identifier com.gehariharan.wasynctuicli.axi \
    "${component_args[@]}" "$stage/components/wasync-axi.pkg"
  sed "s/HOST_ARCHITECTURE/$expected_cpu/" packaging/macos/distribution.xml > "$stage/distribution.xml"
  product_args=(--distribution "$stage/distribution.xml" --resources packaging/macos/resources
    --package-path "$stage/components")
  if [[ -n "${WASYNC_INSTALLER_IDENTITY:-}" ]]; then product_args+=(--sign "$WASYNC_INSTALLER_IDENTITY" --timestamp); fi
  productbuild "${product_args[@]}" "$out/$name.pkg"
  if [[ -n "${WASYNC_NOTARY_PROFILE:-}" ]]; then
    bash scripts/notarize.sh "$WASYNC_NOTARY_PROFILE" "$stage/watsagent" "$stage/wasync" "$out/$name.pkg"
  fi
fi

if [[ "$platform" == darwin ]]; then
  # The app (cmd/wasync-desktop): its window and menu-bar icon, with watsagent,
  # watsagent-axi and their older names beside it, in a drag-to-Applications disk image.
  CGO_ENABLED=1 GOOS="$platform" GOARCH="$architecture" go build -trimpath -tags sqlite_fts5 \
    -ldflags "-s -w -X github.com/gehariharan/wasync/internal/buildinfo.Version=$version -X github.com/gehariharan/wasync/internal/buildinfo.Commit=$commit -X github.com/gehariharan/wasync/internal/buildinfo.BuiltAt=$built_at" \
    -o "$stage/wasync-desktop" ./cmd/wasync-desktop
  app="$stage/app/wasync.app"
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
  # CFBundleVersion is numbers only: the release number, then a preview's serial.
  bundle_version="${version%%-*}"
  serial="${version##*.}"
  if [[ "$version" == *-* && "$serial" =~ ^[0-9]+$ ]]; then bundle_version="$bundle_version.$serial"; fi
  sed -e "s/@VERSION@/$version/" -e "s/@BUNDLE_VERSION@/$bundle_version/" packaging/macos/app/Info.plist > "$app/Contents/Info.plist"
  plutil -lint "$app/Contents/Info.plist" >/dev/null
  cp packaging/macos/app/wasync.icns "$app/Contents/Resources/wasync.icns"
  install -m 755 "$stage/wasync-desktop" "$stage/watsagent" "$stage/wasync" "$stage/watsagent-axi" "$stage/wasync-axi" "$app/Contents/MacOS/"
  bash scripts/sign-app-macos.sh "$app" "${WASYNC_CODESIGN_IDENTITY:-}"
  if [[ -n "${WASYNC_NOTARY_PROFILE:-}" ]]; then
    bash scripts/notarize.sh "$WASYNC_NOTARY_PROFILE" "$app"
  fi
  go run ./packaging/macos/mkdmg -app "$app" -out "$out/$name.dmg"
  if [[ -n "${WASYNC_CODESIGN_IDENTITY:-}" ]]; then
    codesign --force --timestamp --sign "$WASYNC_CODESIGN_IDENTITY" "$out/$name.dmg"
  fi
  if [[ -n "${WASYNC_NOTARY_PROFILE:-}" ]]; then
    bash scripts/notarize.sh "$WASYNC_NOTARY_PROFILE" "$out/$name.dmg"
  fi
fi
(
  cd "$out"
  shasum -a 256 "$name.tar.gz" > "$name.tar.gz.sha256"
  for extra in pkg dmg; do
    if [[ -f "$name.$extra" ]]; then shasum -a 256 "$name.$extra" > "$name.$extra.sha256"; fi
  done
)
printf 'Release packages: %s\n' "$out"
