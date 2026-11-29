#!/usr/bin/env bash
set -euo pipefail

MODE="${1:-simulator}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
IOS_DIR="$ROOT/mobile/ios"
PROJ="$IOS_DIR/Lever.xcodeproj"
BUILD_ROOT="$IOS_DIR/build"
STAGE_DIR=""

cleanup() {
  if [[ -n "$STAGE_DIR" && -d "$STAGE_DIR" ]]; then
    rm -rf "$STAGE_DIR"
  fi
}
trap cleanup EXIT

prepare_project() {
  bash "$IOS_DIR/build-core.sh"
  pnpm --dir "$ROOT/web" exec vite build --mode mobile-note
  python3 "$IOS_DIR/generate-xcodeproj.py"
}

resolve_ios_device() {
  if [[ -n "${IOS_DEVICE:-}" ]]; then
    printf '%s\n' "$IOS_DEVICE"
    return 0
  fi

  python3 - <<'PY'
import json
import subprocess
import sys

proc = subprocess.run(
    ["xcrun", "devicectl", "list", "devices", "--json-output", "-"],
    capture_output=True,
    text=True,
)
if proc.returncode != 0:
    msg = (proc.stderr or proc.stdout).strip()
    print(f"error: failed to list iOS devices via devicectl: {msg}", file=sys.stderr)
    sys.exit(1)

data = json.loads(proc.stdout)
devices = []
for item in data.get("result", {}).get("devices", []):
    props = item.get("properties") or {}
    hw = props.get("hardware") or item.get("hardwareProperties") or {}
    conn = props.get("connection") or item.get("connectionProperties") or {}
    state = props.get("state") or item.get("deviceProperties") or {}
    if hw.get("reality") != "physical":
        continue
    if hw.get("platform") != "iOS":
        continue
    if conn.get("pairingState") != "paired":
        continue
    transport = conn.get("transportType")
    if not transport:
        continue
    udid = hw.get("udid") or item.get("identifier")
    name = state.get("name") or (item.get("deviceProperties") or {}).get("name") or udid
    if udid:
        devices.append((name, udid, transport))

if not devices:
    print(
        "error: no reachable paired physical iOS device found; connect via USB or the same Wi-Fi, or pass IOS_DEVICE=<UDID|NAME>",
        file=sys.stderr,
    )
    sys.exit(1)

if len(devices) > 1:
    print("error: multiple reachable paired iOS devices found; pass IOS_DEVICE=<UDID|NAME>:", file=sys.stderr)
    for name, udid, transport in devices:
        print(f"  - {name} ({udid}, {transport})", file=sys.stderr)
    sys.exit(1)

name, udid, transport = devices[0]
print(f"Target iOS device: {name} ({udid}, {transport})", file=sys.stderr)
print(udid)
PY
}

build_device() {
  TEAM="${IOS_TEAM:-}"
  if [[ -z "$TEAM" ]]; then
    TEAM="$(security find-certificate -c "Apple Development" -p 2>/dev/null | openssl x509 -noout -subject 2>/dev/null | sed -n 's/.*OU=\([A-Z0-9]\{10\}\).*/\1/p' | head -n 1 || true)"
  fi
  if [[ -z "$TEAM" ]]; then
    echo "error: no Apple Development team found; pass IOS_TEAM=<TEAM_ID>" >&2
    exit 1
  fi

  prepare_project

  ARCHIVE="$BUILD_ROOT/Lever.xcarchive"
  EXPORT_DIR="$BUILD_ROOT/export"
  EXPORT_PLIST="$BUILD_ROOT/ExportOptions.plist"
  rm -rf "$ARCHIVE" "$EXPORT_DIR"
  mkdir -p "$BUILD_ROOT"

  cat > "$EXPORT_PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>method</key>
	<string>debugging</string>
	<key>signingStyle</key>
	<string>automatic</string>
	<key>teamID</key>
	<string>${TEAM}</string>
</dict>
</plist>
EOF

  xcodebuild \
    -project "$PROJ" \
    -scheme Lever \
    -clonedSourcePackagesDirPath "$BUILD_ROOT/sim/SourcePackages" \
    -configuration Release \
    -destination 'generic/platform=iOS' \
    -archivePath "$ARCHIVE" \
    DEVELOPMENT_TEAM="$TEAM" \
    -allowProvisioningUpdates \
    archive

  xcodebuild \
    -exportArchive \
    -archivePath "$ARCHIVE" \
    -exportPath "$EXPORT_DIR" \
    -exportOptionsPlist "$EXPORT_PLIST" \
    -allowProvisioningUpdates

  OUT_DIR="$ROOT/mobile/dist/ios-arm64"
  mkdir -p "$OUT_DIR"
  cp "$EXPORT_DIR/Lever.ipa" "$OUT_DIR/Lever.ipa"
  echo "Built $OUT_DIR/Lever.ipa"
}

install_device() {
  local device="$1"
  local ipa="$ROOT/mobile/dist/ios-arm64/Lever.ipa"
  STAGE_DIR="$(mktemp -d)"
  ditto -xk "$ipa" "$STAGE_DIR"

  local app_bundle="$STAGE_DIR/Payload/Lever.app"
  if [[ ! -d "$app_bundle" ]]; then
    echo "error: Payload/Lever.app not found inside $ipa" >&2
    exit 1
  fi

  xcrun devicectl device install app --device "$device" "$app_bundle"
  if [[ "${IOS_LAUNCH:-0}" == "1" ]]; then
    xcrun devicectl device process launch --device "$device" app.lever.mobile
  fi
}

case "$MODE" in
  simulator)
    prepare_project
    DERIVED="$BUILD_ROOT/sim"
    xcodebuild \
      -project "$PROJ" \
      -scheme Lever \
      -configuration Debug \
      -destination 'generic/platform=iOS Simulator' \
      -derivedDataPath "$DERIVED" \
      ARCHS=arm64 \
      ENABLE_DEBUG_DYLIB=NO \
      CODE_SIGN_ENTITLEMENTS="" \
      CODE_SIGN_IDENTITY="-" \
      CODE_SIGN_STYLE=Manual \
      build

    OUT_DIR="$ROOT/mobile/dist/ios-simulator"
    mkdir -p "$OUT_DIR"
    rm -rf "$OUT_DIR/Lever.app"
    cp -R "$DERIVED/Build/Products/Debug-iphonesimulator/Lever.app" "$OUT_DIR/Lever.app"
    echo "Built $OUT_DIR/Lever.app"
    ;;

  device)
    build_device
    ;;

  install)
    DEVICE="$(resolve_ios_device)"
    build_device
    install_device "$DEVICE"
    ;;

  *)
    echo "usage: $0 [simulator|device|install]" >&2
    exit 1
    ;;
esac
