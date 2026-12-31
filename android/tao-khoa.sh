#!/bin/bash
# Tạo khoá ký riêng, chỉ chạy một lần. Mất khoá hay mật khẩu thì không ra được bản cập nhật cho máy đã cài.
# Khoá nằm ngoài repo; mật khẩu do máy tự sinh và cất trong Keychain của macOS, không in ra màn hình.
set -euo pipefail
cd "$(dirname "$0")"
thu_muc="${CAMERA_THU_MUC_KHOA:-$HOME/.old-camera-phone}"
muc="${CAMERA_MUC_KEYCHAIN:-old-camera-phone-khoa-ky}"
khoa="$thu_muc/camera.p12"
export JAVA_HOME="${JAVA_HOME:-/Applications/Android Studio.app/Contents/jbr/Contents/Home}"
if [ -e "$khoa" ]; then echo "Đã có khoá ở $khoa, không tạo đè." >&2; exit 1; fi
if security find-generic-password -s "$muc" >/dev/null 2>&1; then
  echo "Keychain đã có mục $muc nhưng không thấy tệp khoá. Tìm lại tệp khoá cũ trước đã." >&2; exit 1
fi
umask 077
mkdir -p "$thu_muc"
CAMERA_MAT_KHAU="$(openssl rand -hex 24)"; export CAMERA_MAT_KHAU
# Cất mật khẩu trước: có khoá mà không có mật khẩu thì khoá bỏ đi. Đưa qua ống để mật khẩu không hiện trong danh sách tiến trình.
printf 'add-generic-password -a camera -s %s -w %s\n' "$muc" "$CAMERA_MAT_KHAU" | security -i
[ "$(security find-generic-password -s "$muc" -w)" = "$CAMERA_MAT_KHAU" ] || { echo "Keychain không nhận mật khẩu, chưa tạo khoá." >&2; exit 1; }
"$JAVA_HOME/bin/keytool" -genkeypair -storetype PKCS12 -keystore "$khoa" -alias camera -keyalg RSA -keysize 4096 \
  -validity 10950 -dname "CN=Old Camera Phone" -storepass:env CAMERA_MAT_KHAU
# Vân tay của khoá là thông tin công khai: phat-hanh.sh và người tải app dùng nó để biết app đúng do khoá này ký.
"$JAVA_HOME/bin/keytool" -exportcert -keystore "$khoa" -alias camera -storepass:env CAMERA_MAT_KHAU 2>/dev/null | shasum -a 256 | cut -d' ' -f1 > chung-chi.txt
echo
echo "Đã tạo khoá: $khoa"
echo "Vân tay đã ghi vào android/chung-chi.txt, nhớ commit tệp này."
echo "Sao lưu ngay hai thứ, để ở hai nơi khác nhau:"
echo "  1. Tệp khoá:   open -R \"$khoa\""
echo "  2. Mật khẩu:   security find-generic-password -s $muc -w | pbcopy"
echo "     (lệnh này chép vào bộ nhớ tạm, dán vào trình quản lý mật khẩu)"
