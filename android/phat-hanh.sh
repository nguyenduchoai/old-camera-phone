#!/bin/bash
# Đóng gói bản phát hành: dựng hai app từ commit hiện tại, ký bằng khoá riêng, kiểm rồi xếp vào ban-cai/phat-hanh.
# Không đăng lên đâu cả.
set -euo pipefail
cd "$(dirname "$0")/.."
goc="$(pwd)"
khoa="${CAMERA_THU_MUC_KHOA:-$HOME/.old-camera-phone}/camera.p12"
muc="${CAMERA_MUC_KEYCHAIN:-old-camera-phone-khoa-ky}"
export ANDROID_HOME="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
export JAVA_HOME="${JAVA_HOME:-/Applications/Android Studio.app/Contents/jbr/Contents/Home}"
apksigner="$(ls -d "$ANDROID_HOME"/build-tools/* | sort -V | tail -1)/apksigner"
loi() { echo "$1" >&2; exit 1; }

[ -f "$khoa" ] || loi "Chưa có khoá ký. Chạy android/tao-khoa.sh trước."
git ls-files --error-unmatch android/chung-chi.txt >/dev/null 2>&1 || loi "Chưa commit android/chung-chi.txt."
[ -z "$(git status --porcelain)" ] || loi "Còn thay đổi chưa commit: bản phát hành phải đúng bằng một commit."
CAMERA_MAT_KHAU="$(security find-generic-password -s "$muc" -w)" || loi "Không lấy được mật khẩu khoá trong Keychain."
export CAMERA_MAT_KHAU CAMERA_KHOA="$khoa"

# Dựng ở thư mục tạm: Go ghi đường dẫn thư mục repo vào thư viện, dựng tại chỗ là lộ tên người dùng máy này.
tam="$(mktemp -d)"
trap 'rm -rf "$tam"' EXIT
git clone -q --no-hardlinks "$goc" "$tam/old-camera-phone"
cd "$tam/old-camera-phone/android"
[ ! -f "$goc/android/person/src/main/assets/person.tflite" ] || cp "$goc/android/person/src/main/assets/person.tflite" person/src/main/assets/
./tai-mo-hinh.sh
./dung-tram.sh
# no-daemon: tiến trình Gradle chạy nền sẽ giữ mật khẩu trong bộ nhớ mấy giờ sau khi dựng xong.
./gradlew --no-daemon --console=plain :host:testDebugUnitTest :remote:testDebugUnitTest :host:assembleRelease :remote:assembleRelease </dev/null

ban() { sed -n 's/.*versionName = "\(.*\)".*/\1/p' "$1/build.gradle.kts"; }
xep="$tam/xep"; mkdir "$xep"
for app in host remote; do
  tep="camera-$app-$(ban $app).apk"
  cp "$app/build/outputs/apk/release/$app-release.apk" "$xep/$tep"
  van_tay="$("$apksigner" verify --print-certs "$xep/$tep" 2>/dev/null | sed -n 's/^.*certificate SHA-256 digest: //p' | sort -u)"
  # Ký nhầm khoá thì người đã cài không cập nhật được nữa, nên phải dừng ở đây.
  [ "$van_tay" = "$(cat chung-chi.txt)" ] || loi "$tep không được ký bằng khoá ghi trong chung-chi.txt."
  rm -rf "$tam/mo"; unzip -qo "$xep/$tep" -d "$tam/mo"
  if grep -rqaF "$HOME" "$tam/mo"; then loi "$tep còn chứa đường dẫn trên máy này."; fi
done
python3 giay-phep-thu-vien.py > "$xep/giay-phep-thu-vien.txt"
(cd "$xep" && shasum -a 256 *.apk > SHA256SUMS.txt)
ra="$goc/ban-cai/phat-hanh/$(ban host)"
rm -rf "$ra"; mkdir -p "$(dirname "$ra")"; mv "$xep" "$ra"
echo; echo "Xong, dựng từ commit $(git rev-parse --short HEAD): $ra"; ls -l "$ra"
