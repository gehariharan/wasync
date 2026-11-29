#!/usr/bin/env bash
# Run on the signing Mac. The private keys and notary credentials stay there.
set -euo pipefail
version="${1:?Usage: scripts/sign-release-macos.sh VERSION ASSET_DIRECTORY}"
assets="${2:?Usage: scripts/sign-release-macos.sh VERSION ASSET_DIRECTORY}"
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9.-]*)?$ ]]; then
  echo 'Invalid release version' >&2; exit 1
fi
scripts_dir="$(cd "$(dirname "$0")" && pwd)"
assets="$(cd "$assets" && pwd)"
: "${WASYNC_CODESIGN_IDENTITY:?Set the Developer ID Application identity}"
: "${WASYNC_INSTALLER_IDENTITY:?Set the Developer ID Installer identity}"
: "${WASYNC_NOTARY_PROFILE:?Set the notarytool profile}"
: "${WASYNC_SIGNING_KEYCHAIN:?Set the signing Keychain path}"
work="$(mktemp -d)"
trap 'result=$?; set +e; for m in "$work"/*-mount; do [[ -d "$m" ]] && hdiutil detach "$m" -quiet -force >/dev/null 2>&1 || true; done; if [[ $result == 0 ]]; then rm -rf "$work"; else printf "Signing stopped; diagnostic files retained in %s\n" "$work" >&2; fi; exit "$result"' EXIT

# Unlock and use credentials in this same SSH session. Password input is handled
# by security's terminal prompt, never an argument or a script variable.
if [[ "${WASYNC_SIGNING_UNATTENDED:-0}" != 1 ]]; then
  security unlock-keychain "$WASYNC_SIGNING_KEYCHAIN"
fi
xcrun notarytool history --keychain-profile "$WASYNC_NOTARY_PROFILE" \
  --keychain "$WASYNC_SIGNING_KEYCHAIN" --output-format json > "$work/history.json"
for architecture in arm64 amd64; do
  name="wasync_${version}_darwin_${architecture}"
  axi_name="wasync-axi_${version}_darwin_${architecture}"
  archive="$assets/$name.tar.gz"
  package="$assets/$name.pkg"
  mkdir "$work/$architecture" "$work/axi-$architecture"
  tar -xzf "$archive" -C "$work/$architecture"
  tar -xzf "$assets/$axi_name.tar.gz" -C "$work/axi-$architecture"
  core_dir="$work/$architecture"
  axi_dir="$work/axi-$architecture"
  expected_cpu="$architecture"
  if [[ "$architecture" == amd64 ]]; then expected_cpu=x86_64; fi
  for program in watsagent wasync; do
    if [[ "$(lipo -archs "$core_dir/$program")" != "$expected_cpu" ]]; then
      echo "Unexpected executable architecture: $name/$program" >&2; exit 1
    fi
  done
  for program in watsagent-axi wasync-axi; do
    [[ "$(lipo -archs "$axi_dir/$program")" == "$expected_cpu" ]]
  done
  # The installer is a product archive with two components, watsagent and
  # watsagent-axi (each with its older name), both always installed.
  expanded="$work/$architecture-pkg"
  pkgutil --expand-full "$package" "$expanded"
  payload="$expanded/wasync.pkg/Payload"
  axi_payload="$expanded/wasync-axi.pkg/Payload"
  # Confirm archive and installer contain identical original executables.
  for program in watsagent wasync; do
    cmp "$core_dir/$program" "$payload/usr/local/bin/$program"
  done
  # The installer's AXI was built beside the standalone one but not necessarily
  # byte for byte; require the same CPU and release version, then ship the one
  # signed standalone executable in both places so the two cannot differ.
  for program in watsagent-axi wasync-axi; do
    [[ "$(lipo -archs "$axi_payload/usr/local/bin/$program")" == "$expected_cpu" ]]
    grep -qF "$version" "$axi_payload/usr/local/bin/$program"
    grep -qF "$version" "$axi_dir/$program"
  done
  for program in watsagent wasync; do
    codesign --force --options runtime --timestamp \
      --keychain "$WASYNC_SIGNING_KEYCHAIN" \
      --identifier com.gehariharan.wasynctuicli \
      --sign "$WASYNC_CODESIGN_IDENTITY" "$core_dir/$program"
    install -m 755 "$core_dir/$program" "$payload/usr/local/bin/$program"
  done
  for program in watsagent-axi wasync-axi; do
    codesign --force --options runtime --timestamp \
      --keychain "$WASYNC_SIGNING_KEYCHAIN" \
      --identifier com.gehariharan.wasynctuicli.axi \
      --sign "$WASYNC_CODESIGN_IDENTITY" "$axi_dir/$program"
    install -m 755 "$axi_dir/$program" "$axi_payload/usr/local/bin/$program"
  done
  components="$work/$architecture-components"
  mkdir "$components"
  pkgbuild --root "$payload" --scripts "$expanded/wasync.pkg/Scripts" \
    --identifier com.gehariharan.wasynctuicli --version "${version%%-*}" \
    --install-location / --ownership recommended "$components/wasync.pkg"
  pkgbuild --root "$axi_payload" --scripts "$expanded/wasync-axi.pkg/Scripts" \
    --identifier com.gehariharan.wasynctuicli.axi --version "${version%%-*}" \
    --install-location / --ownership recommended "$components/wasync-axi.pkg"
  productbuild --distribution "$expanded/Distribution" --resources "$expanded/Resources" \
    --package-path "$components" \
    --keychain "$WASYNC_SIGNING_KEYCHAIN" \
    --sign "$WASYNC_INSTALLER_IDENTITY" --timestamp "$work/$name.pkg"
  bash "$scripts_dir/notarize.sh" "$WASYNC_NOTARY_PROFILE" "$core_dir/watsagent" "$core_dir/wasync" "$work/$name.pkg"
  # spctl's execute assessment expects an app bundle and rejects standalone
  # Mach-O tools even when notarized. Require Apple's ticket for the CLI itself.
  for program in watsagent wasync; do
    codesign --verify --strict --verbose=2 -R='notarized' --check-notarization "$core_dir/$program"
  done
  archive_files=(watsagent wasync README.md THIRD_PARTY_LICENSES)
  if [[ -f "$core_dir/LICENSE" ]]; then archive_files+=(LICENSE); fi
  tar -czf "$work/$name.tar.gz" -C "$core_dir" "${archive_files[@]}"

  # The standalone AXI executables are notarized by their own submissions; the
  # same bytes inside the installer are covered by the installer's submission.
  bash "$scripts_dir/notarize.sh" "$WASYNC_NOTARY_PROFILE" "$axi_dir/watsagent-axi" "$axi_dir/wasync-axi"
  for program in watsagent-axi wasync-axi; do
    codesign --verify --strict --verbose=2 -R='notarized' --check-notarization "$axi_dir/$program"
  done
  tar -czf "$work/$axi_name.tar.gz" -C "$axi_dir" watsagent-axi wasync-axi whatsapp-axi README.md LICENSE

  # The app's disk image. Its window layout is kept: the image is made
  # writable, the app inside is signed and stapled in place, and it is
  # compressed again. The app carries the very watsagent, watsagent-axi and
  # older-name commands signed and notarized above, so only its own program and
  # seal are new.
  rw="$work/$architecture-app.dmg"
  hdiutil convert "$assets/$name.dmg" -format UDRW -o "$rw" -quiet
  hdiutil resize -size "$(( $(stat -f %z "$rw") / 1048576 + 64 ))m" "$rw"
  mnt="$work/$architecture-mount"
  mkdir "$mnt"
  hdiutil attach "$rw" -nobrowse -noautoopen -mountpoint "$mnt" -quiet
  app="$mnt/wasync.app"
  for program in wasync-desktop watsagent wasync watsagent-axi wasync-axi; do
    [[ "$(lipo -archs "$app/Contents/MacOS/$program")" == "$expected_cpu" ]]
  done
  grep -qF "$version" "$app/Contents/MacOS/wasync-desktop"
  for program in watsagent wasync; do
    install -m 755 "$core_dir/$program" "$app/Contents/MacOS/$program"
  done
  for program in watsagent-axi wasync-axi; do
    install -m 755 "$axi_dir/$program" "$app/Contents/MacOS/$program"
  done
  codesign --force --options runtime --timestamp \
    --keychain "$WASYNC_SIGNING_KEYCHAIN" \
    --sign "$WASYNC_CODESIGN_IDENTITY" "$app"
  codesign --verify --strict --deep --verbose=2 "$app"
  bash "$scripts_dir/notarize.sh" "$WASYNC_NOTARY_PROFILE" "$app"
  hdiutil detach "$mnt" -quiet
  hdiutil convert "$rw" -format UDZO -o "$work/$name.dmg" -quiet
  codesign --force --timestamp --keychain "$WASYNC_SIGNING_KEYCHAIN" \
    --sign "$WASYNC_CODESIGN_IDENTITY" "$work/$name.dmg"
  bash "$scripts_dir/notarize.sh" "$WASYNC_NOTARY_PROFILE" "$work/$name.dmg"
done
# Replace inputs only after both architectures pass signing and notarization.
for architecture in arm64 amd64; do
  name="wasync_${version}_darwin_${architecture}"
  cp "$work/$name.tar.gz" "$work/$name.pkg" "$work/$name.dmg" "$assets/"
  cp "$work/wasync-axi_${version}_darwin_${architecture}.tar.gz" "$assets/"
  (cd "$assets"; for ext in tar.gz pkg dmg; do shasum -a 256 "$name.$ext" > "$name.$ext.sha256"; done)
done
printf 'Signed and notarized both macOS architectures (archives, installers and app disk images) in %s\n' "$assets"
