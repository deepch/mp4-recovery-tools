#!/bin/sh
# Package the window program for the host operating system.
# Prints the archive path on success.
# Exits 2 when the webview libraries are not available.
set -eu

out_dir=${1:-dist}
version=${VERSION:-${GITHUB_REF_NAME:-dev}}
version=${version#v}

mkdir -p "$out_dir"

arch=$(uname -s)
machine=$(uname -m)
case "$machine" in
  x86_64|amd64) goarch=amd64 ;;
  aarch64|arm64) goarch=arm64 ;;
  *) goarch=$machine ;;
esac

skip() {
  echo "window package skipped: webview libraries are not available" >&2
  exit 2
}

case "$arch" in
  Linux)
    if pkg-config --exists webkit2gtk-4.0 'gtk+-3.0' 2>/dev/null; then
      tags=desktop
    elif pkg-config --exists webkit2gtk-4.1 'gtk+-3.0' libsoup-3.0 2>/dev/null; then
      tags=desktop,webkit2_41
    else
      skip
    fi
    CGO_ENABLED=1 go build -trimpath -tags "$tags" -o "$out_dir/mp4recover-desktop" ./cmd/mp4recover-desktop
    archive="$out_dir/mp4recover-desktop_${version}_linux_${goarch}.tar.gz"
    tar -C "$out_dir" -czf "$archive" mp4recover-desktop
    rm -f "$out_dir/mp4recover-desktop"
    ;;
  Darwin)
    if ! xcrun --show-sdk-path >/dev/null 2>&1; then
      skip
    fi
    COPYFILE_DISABLE=1
    export COPYFILE_DISABLE
    CGO_ENABLED=1 go build -trimpath -tags desktop -o "$out_dir/mp4recover" ./cmd/mp4recover-desktop
    app="$out_dir/mp4recover.app"
    rm -rf "$app"
    mkdir -p "$app/Contents/MacOS"
    mv "$out_dir/mp4recover" "$app/Contents/MacOS/mp4recover"
    chmod 755 "$app/Contents/MacOS/mp4recover"
    cat > "$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key>
  <string>mp4recover</string>
  <key>CFBundleIdentifier</key>
  <string>com.deepch.mp4recover</string>
  <key>CFBundleInfoDictionaryVersion</key>
  <string>6.0</string>
  <key>CFBundleName</key>
  <string>mp4recover</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>${version}</string>
  <key>CFBundleVersion</key>
  <string>${version}</string>
  <key>NSHighResolutionCapable</key>
  <true/>
</dict>
</plist>
EOF
    if command -v codesign >/dev/null 2>&1; then
      codesign --force --sign - "$app"
    fi
    find "$app" -name '._*' -delete
    archive="$out_dir/mp4recover-desktop_${version}_darwin_${goarch}.zip"
    rm -f "$archive"
    ditto --norsrc -c -k --keepParent "$app" "$archive"
    rm -rf "$app"
    ;;
  MINGW*|MSYS*|CYGWIN*)
    CGO_ENABLED=0 go build -trimpath -tags desktop -o "$out_dir/mp4recover-desktop.exe" ./cmd/mp4recover-desktop
    archive="$out_dir/mp4recover-desktop_${version}_windows_${goarch}.zip"
    rm -f "$archive"
    python3 - "$archive" "$out_dir/mp4recover-desktop.exe" <<'PY'
import sys
import zipfile
archive, binary = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED) as zf:
    zf.write(binary, "mp4recover-desktop.exe")
PY
    rm -f "$out_dir/mp4recover-desktop.exe"
    ;;
  *)
    skip
    ;;
esac

printf '%s\n' "$archive"
