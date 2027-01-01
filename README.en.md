# Turn an old phone into a security camera

[Tiếng Việt](README.md)

Install **Camera Host** on an old Android phone and it becomes a camera that records to its own storage. Install **Camera Remote** on your current phone, scan a QR code once, and watch from anywhere. On an iPhone or a computer, use the browser.

No camera vendor's cloud is involved. The devices talk to each other over [Tailscale](https://tailscale.com), encrypted, with no ports to open on your router.

![Left to right: start recording, QR code on the camera phone, camera list, live view, playback](docs/anh/app-host-va-remote.png)

**The app itself is in Vietnamese only.** Help with translation is welcome.

## Features

- Live view, with remote control of lens, torch, zoom and quality.
- Continuous recording and playback. Old footage is deleted after 7 days or at a storage limit; both can be changed.
- Motion alerts with a picture, plus watch areas, sensitivity and alert hours.
- Optional person-only alerts, processed on the camera phone or on a faster phone of yours. In the second case small frames go straight to that phone over Tailscale and are not stored.
- Optional copying of motion clips to the photo gallery, so Google Photos can back them up.
- Alerts when a camera goes offline. An overheating phone lowers its quality, then stops.
- Several cameras on one screen, and one-time invite codes for family.
- Optional remote control of the old phone's screen, useful when the screen is broken.

## Requirements

- Camera phone: Android 8+, 64-bit ARM, plugged in.
- Viewer: Android 8+ with Camera Remote, or a browser on an iPhone or computer.
- A Tailscale account. The viewer needs the Tailscale app; the camera phone does not. Tailscale's free plan is for personal use.

## Download

Get both apps from the [latest release](https://github.com/nguyenduchoai/old-camera-phone/releases/latest): `camera-host` for the old phone, `camera-remote` for the phone you watch from. They are not on Google Play, so Android will ask you to allow installing from an outside source.

## Build

You only need this to change the code. The scripts have been tested on macOS (Apple silicon) with Go 1.27.5, Android Studio, Android SDK 36 and the NDK.

```bash
git clone https://github.com/nguyenduchoai/old-camera-phone.git
cd old-camera-phone
export ANDROID_HOME="$HOME/Library/Android/sdk"
export JAVA_HOME="/Applications/Android Studio.app/Contents/jbr/Contents/Home"

./android/tai-mo-hinh.sh   # downloads the person model from Google
./android/dung-tram.sh     # packages the Go code as an Android library
cd android && ./gradlew :host:assembleRelease :remote:assembleRelease
```

The APKs are written to `android/host/build/outputs/apk/release/` and `android/remote/build/outputs/apk/release/`. They are signed with your machine's debug key, so they cannot be installed over the downloaded version: uninstall it first, which deletes the recordings kept in the app.

## First run

1. On the old phone, open Camera Host, tap **Bắt đầu quay** (Start recording), allow the camera and sign in to Tailscale.
2. On the viewing phone, install Tailscale and sign in with the same account.
3. Open Camera Remote and tap **Quét mã QR trên Host** (Scan the QR code on the Host). On an iPhone or computer, open the address shown below the code.
4. On the old phone, allow Camera Host to run in the background without restrictions.

## Before you leave it running

- **An old battery on constant charge can swell or catch fire.** Use a charge limit if the phone has one, keep it ventilated and away from anything flammable, and check it now and then. Do not use a phone with a swollen battery.
- **Record only where you have the right to**, and tell the people there.
- **Do not make this your only security system.** A power cut, lost network, overheating or Android itself can stop it.

## Known limits

- Used for real on one phone so far, a Galaxy Z Fold 4. Everything else was tested on emulators.
- After the camera phone restarts, you have to open the app and press **Bắt đầu quay** (start recording).
- Person detection has not been tested at night and can miss people who are far away or partly hidden.
- Asking another phone to detect people was measured on a Galaxy Z Fold 4 with a computer sending 16 frames per second for 5 minutes. It has not been tried with several real phones. If the helper cannot be reached, the camera phone does it itself.
- The NPU is used only on Snapdragon 8 Gen 1 and 8+ Gen 1. Other phones use the CPU.

## License

The code in this repository is [MIT](LICENSE). Some parts have their own terms:

- Qualcomm's NPU libraries are proprietary. They are not in this repository; Gradle downloads them, and using them means accepting Qualcomm's license. Read it before you distribute an app.
- The EfficientDet-Lite0 model comes from Google MediaPipe under [Apache 2.0](https://huggingface.co/litert-community/MediaPipe-ObjectDetector-EfficientDet-Lite0). It is downloaded at build time and is not in this repository.
- The test photos come from COCO under Creative Commons Attribution; sources are in `android/person/src/androidTest/assets/nguon-anh.txt`.

This is an independent project, not affiliated with Tailscale, Google, Samsung or Qualcomm.
