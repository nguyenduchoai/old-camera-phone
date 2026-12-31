#!/bin/bash
# Đóng gói phần trạm viết bằng Go thành thư viện cho app Host. Chạy lại mỗi khi sửa mã Go hay trang web.
set -euo pipefail
cd "$(dirname "$0")/.."
export ANDROID_HOME="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
export ANDROID_NDK_HOME="${ANDROID_NDK_HOME:-$(ls -d "$ANDROID_HOME"/ndk/* | sort -V | tail -1)}"
export JAVA_HOME="${JAVA_HOME:-/Applications/Android Studio.app/Contents/jbr/Contents/Home}"
bin="$(pwd)/android/build/bin"
mkdir -p "$bin" android/host/libs
go build -o "$bin/" golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
# checklinkname=0: thư viện anet cần chạm vào phần trong của Go để đọc cổng mạng trên Android 11 trở lên.
# trimpath bỏ phần lớn đường dẫn trên máy người dựng, nhưng Go vẫn ghi lại thư mục của repo.
PATH="$bin:$JAVA_HOME/bin:$PATH" gomobile bind -trimpath -target=android/arm64 -androidapi 26 -javapkg=ai.bizino.camera \
  -ldflags="-s -w -checklinkname=0" -o android/host/libs/tram.aar ./mobile
