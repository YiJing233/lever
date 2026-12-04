#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
ANDROID_DIR="$ROOT/mobile/android"
JNI_SRC="$ANDROID_DIR/jni/lever_jni.c"
BUILD_DIR="$ANDROID_DIR/build/core"
JNI_LIBS_DIR="$ANDROID_DIR/app/src/main/jniLibs"
MIN_API="${ANDROID_MIN_API:-26}"
ABIS="${ANDROID_ABIS:-arm64-v8a}"

resolve_ndk() {
  if [[ -n "${ANDROID_NDK_HOME:-}" && -d "$ANDROID_NDK_HOME" ]]; then
    echo "$ANDROID_NDK_HOME"
    return
  fi
  local sdk="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}"
  if [[ -z "$sdk" ]]; then
    for candidate in "$HOME/Library/Android/sdk" "/opt/homebrew/share/android-commandlinetools" "$HOME/Android/Sdk"; do
      if [[ -d "$candidate/ndk" ]]; then
        sdk="$candidate"
        break
      fi
    done
  fi
  if [[ -n "$sdk" && -d "$sdk/ndk" ]]; then
    local latest
    latest="$(ls -1 "$sdk/ndk" | sort -V | tail -n 1)"
    if [[ -n "$latest" ]]; then
      echo "$sdk/ndk/$latest"
      return
    fi
  fi
  echo "Android NDK not found. Set ANDROID_NDK_HOME or ANDROID_HOME." >&2
  exit 1
}

NDK_DIR="$(resolve_ndk)"
HOST_OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
HOST_ARCH="$(uname -m)"
if [[ "$HOST_OS" == "darwin" ]]; then
  TOOLCHAIN="$NDK_DIR/toolchains/llvm/prebuilt/darwin-x86_64"
  [[ -d "$NDK_DIR/toolchains/llvm/prebuilt/darwin-arm64" ]] && TOOLCHAIN="$NDK_DIR/toolchains/llvm/prebuilt/darwin-arm64"
else
  TOOLCHAIN="$NDK_DIR/toolchains/llvm/prebuilt/linux-${HOST_ARCH}"
  [[ -d "$NDK_DIR/toolchains/llvm/prebuilt/linux-x86_64" && ! -d "$TOOLCHAIN" ]] && TOOLCHAIN="$NDK_DIR/toolchains/llvm/prebuilt/linux-x86_64"
fi

if [[ ! -d "$TOOLCHAIN/bin" ]]; then
  echo "NDK LLVM toolchain not found at $TOOLCHAIN" >&2
  exit 1
fi

build_abi() {
  local abi="$1"
  local goarch clang_triple
  case "$abi" in
    arm64-v8a)
      goarch="arm64"
      clang_triple="aarch64-linux-android${MIN_API}-clang"
      ;;
    x86_64)
      goarch="amd64"
      clang_triple="x86_64-linux-android${MIN_API}-clang"
      ;;
    armeabi-v7a)
      goarch="arm"
      clang_triple="armv7a-linux-androideabi${MIN_API}-clang"
      ;;
    *)
      echo "Unsupported ABI: $abi" >&2
      exit 1
      ;;
  esac

  local cc="$TOOLCHAIN/bin/$clang_triple"
  if [[ ! -x "$cc" ]]; then
    echo "Compiler not found: $cc" >&2
    exit 1
  fi

  local out_build="$BUILD_DIR/$abi"
  local out_jni="$JNI_LIBS_DIR/$abi"
  mkdir -p "$out_build" "$out_jni"

  echo "Building LeverCore Go c-shared library for $abi (GOARCH=$goarch)..."
  (
    cd "$ROOT"
    CGO_ENABLED=1 GOOS=android GOARCH="$goarch" \
      CC="$cc" \
      CGO_CFLAGS="-fPIC" \
      CGO_LDFLAGS="-Wl,-z,max-page-size=16384" \
      go build -trimpath -buildmode=c-shared \
      -ldflags="-s -w -extldflags '-Wl,-soname,libLeverCore.so -Wl,-z,max-page-size=16384'" \
      -o "$out_jni/libLeverCore.so" ./mobile/core
  )
  mv "$out_jni/libLeverCore.h" "$out_build/libLeverCore.h"

  echo "Building libLeverCoreJNI.so bridge for $abi..."
  "$cc" -shared -fPIC -O2 \
    -I"$out_build" \
    "$JNI_SRC" \
    -L"$out_jni" -lLeverCore \
    -llog \
    -Wl,-z,max-page-size=16384 \
    -Wl,-soname,libLeverCoreJNI.so \
    -o "$out_jni/libLeverCoreJNI.so"

  ls -lh "$out_jni/libLeverCore.so" "$out_jni/libLeverCoreJNI.so"
}

IFS=',' read -r -a ABI_LIST <<< "$ABIS"
for abi in "${ABI_LIST[@]}"; do
  abi="$(echo "$abi" | tr -d '[:space:]')"
  [[ -n "$abi" ]] && build_abi "$abi"
done

echo "Built LeverCore JNI libraries into $JNI_LIBS_DIR"
