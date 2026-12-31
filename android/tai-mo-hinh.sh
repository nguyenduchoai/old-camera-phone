#!/bin/bash
# Tải mô hình nhận người từ Google. Không để sẵn trong repo vì Google không ghi giấy phép riêng cho tệp này.
set -euo pipefail
cd "$(dirname "$0")"
dich=person/src/main/assets/person.tflite
nguon=https://storage.googleapis.com/mediapipe-models/object_detector/efficientdet_lite0/int8/1/efficientdet_lite0.tflite
ma=0720bf247bd76e6594ea28fa9c6f7c5242be774818997dbbeffc4da460c723bb
kiem() { echo "$ma  $1" | shasum -a 256 -c - >/dev/null 2>&1; }
if [ -f "$dich" ] && kiem "$dich"; then echo "Đã có mô hình."; exit 0; fi
curl -fL --retry 3 -o "$dich.tam" "$nguon"
if ! kiem "$dich.tam"; then rm -f "$dich.tam"; echo "Tệp tải về không đúng mã, đã xoá." >&2; exit 1; fi
mv "$dich.tam" "$dich"
echo "Đã tải mô hình."
