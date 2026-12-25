#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-0.1.0}"
ARCH="${ARCH:-$(uname -m)}"
GOARCH="amd64"
if [ "$ARCH" = "arm64" ]; then
  GOARCH="arm64"
fi

APP_NAME="FlClash Traffic Monitor"
BUNDLE_DIR="$ROOT/dist/${APP_NAME}.app"
BIN_PATH="$BUNDLE_DIR/Contents/MacOS/flclash-traffic-monitor"

rm -rf "$BUNDLE_DIR"
mkdir -p "$BUNDLE_DIR/Contents/MacOS" "$BUNDLE_DIR/Contents/Resources"

echo "Building macOS ($GOARCH) v$VERSION..."
(
  cd "$ROOT"
  CGO_ENABLED=1 GOOS=darwin GOARCH="$GOARCH" \
    go build -trimpath -ldflags="-s -w -X main.Version=$VERSION" \
    -o "$BIN_PATH" ./cmd/flclash-monitor
)

cat > "$BUNDLE_DIR/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>${APP_NAME}</string>
  <key>CFBundleDisplayName</key>
  <string>${APP_NAME}</string>
  <key>CFBundleIdentifier</key>
  <string>com.duzc01.flclash-traffic-monitor</string>
  <key>CFBundleExecutable</key>
  <string>flclash-traffic-monitor</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>${VERSION}</string>
  <key>CFBundleVersion</key>
  <string>${VERSION}</string>
  <key>LSUIElement</key>
  <true/>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>NSAppTransportSecurity</key>
  <dict>
    <key>NSAllowsLocalNetworking</key>
    <true/>
  </dict>
</dict>
</plist>
EOF

# Ad-hoc sign the entire .app bundle (required on Apple Silicon macOS).
if command -v codesign >/dev/null 2>&1; then
  codesign --force --deep --sign - "$BUNDLE_DIR"
  codesign --verify --deep --strict "$BUNDLE_DIR"
fi

file "$BIN_PATH"
echo "Built: $BUNDLE_DIR"
