# Biến điện thoại cũ thành camera giám sát

[English](README.en.md)

Điện thoại Android cũ cài app **Camera Host** là thành camera: tự quay, tự lưu trong máy. Điện thoại đang dùng cài **Camera Remote**, quét mã QR một lần rồi xem ở bất cứ đâu. iPhone và máy tính thì xem bằng trình duyệt.

Hình không đi qua đám mây của hãng camera nào. Hai máy nối với nhau bằng [Tailscale](https://tailscale.com), được mã hoá, không phải mở cổng modem.

![Từ trái sang: bắt đầu quay, mã QR trên máy camera, danh sách camera, xem trực tiếp, xem lại](docs/anh/app-host-va-remote.png)

## Làm được gì

- Xem trực tiếp; đổi ống kính trước/sau, bật đèn, phóng to, chỉnh chất lượng từ xa.
- Ghi liên tục và xem lại theo giờ. Tự xoá hình cũ khi quá 7 ngày hoặc chạm mức dung lượng, cả hai chỉnh được.
- Báo chuyển động kèm ảnh về máy xem. Khoanh vùng cần canh, chỉnh độ nhạy, đặt giờ báo.
- Chỉ báo khi thấy người (mặc định tắt). Việc nhận người chạy ngay trên máy camera, hoặc nhờ một máy khoẻ hơn của bạn nhận giúp. Khi nhờ, ảnh nhỏ được gửi thẳng sang máy đó qua Tailscale và không được lưu lại.
- Tự chép đoạn có chuyển động vào thư viện ảnh, để Google Photos sao lưu nếu bạn muốn.
- Báo khi mất camera. Máy nóng quá thì tự giảm chất lượng rồi dừng quay.
- Hiện nhiều camera trên một màn hình.
- Mời người nhà xem bằng mã dùng một lần.
- Điều khiển màn hình máy cũ từ xa, hợp với máy hỏng màn hình. Mặc định tắt.

![Xem lại trên máy tính](docs/anh/xem-lai-may-tinh.png)

## Cần có

| | Yêu cầu |
|---|---|
| Máy làm camera | Android 8 trở lên, chip ARM 64 bit, cắm sạc |
| Máy xem | Android 8 trở lên với Camera Remote, hoặc trình duyệt trên iPhone, máy tính |
| Mạng | Tài khoản Tailscale. Máy xem phải cài app Tailscale; máy camera thì không cần, app đã có sẵn |

Gói miễn phí của Tailscale chỉ dành cho cá nhân. Dùng cho cửa hàng, công ty thì xem [bảng giá](https://tailscale.com/pricing).

## Tải app

Vào [trang tải](https://github.com/nguyenduchoai/old-camera-phone/releases/latest): cài `camera-host` lên điện thoại cũ, `camera-remote` lên điện thoại để xem. App không có trên Google Play nên Android sẽ hỏi cho phép cài từ nguồn ngoài. Cài xong thì xem [Bắt đầu dùng](#bắt-đầu-dùng).

## Tự dựng app

Không bắt buộc, chỉ cần khi bạn muốn sửa mã. Kịch bản được thử trên macOS (chip Apple). Cần:

- Go 1.27.5 trở lên
- Android Studio, kèm Android SDK 36 và NDK

```bash
git clone https://github.com/nguyenduchoai/old-camera-phone.git
cd old-camera-phone
export ANDROID_HOME="$HOME/Library/Android/sdk"
export JAVA_HOME="/Applications/Android Studio.app/Contents/jbr/Contents/Home"

./android/tai-mo-hinh.sh   # tải mô hình nhận người từ Google
./android/dung-tram.sh     # đóng gói phần Go thành thư viện Android
cd android && ./gradlew :host:assembleRelease :remote:assembleRelease
```

Hai tệp cài nằm ở `android/host/build/outputs/apk/release/` và `android/remote/build/outputs/apk/release/`.

App bạn tự dựng được ký bằng khoá thử trên máy bạn, nên không cài đè được lên bản tải sẵn hay bản dựng ở máy khác. Phải gỡ app cũ trước, và gỡ app là mất hình đã ghi trong app.

Lúc dựng, Gradle tải thư viện NPU của Qualcomm. Dùng thư viện đó nghĩa là bạn chấp nhận giấy phép của Qualcomm, xem mục [Giấy phép](#giấy-phép).

## Bắt đầu dùng

1. Trên máy cũ, mở **Camera Host**, bấm **Bắt đầu quay**, cho phép dùng máy ảnh rồi đăng nhập Tailscale theo hướng dẫn trên màn hình.
2. Trên máy xem, cài Tailscale và đăng nhập cùng tài khoản.
3. Mở **Camera Remote**, bấm **Quét mã QR trên Host**. Trên iPhone hoặc máy tính thì mở địa chỉ ghi dưới mã QR.
4. Trên máy cũ, cho Camera Host chạy nền không giới hạn, nếu không Android có thể tắt app.

## Đọc trước khi cắm máy chạy ngày đêm

- **Pin cũ cắm sạc liên tục có thể phồng, cháy.** Bật giới hạn sạc nếu máy có, để chỗ thoáng, xa đồ dễ cháy, thỉnh thoảng kiểm tra. Máy phồng pin thì đừng dùng.
- **Chỉ quay nơi bạn có quyền quay**, và cho người trong nhà, khách, nhân viên biết có camera. Đừng dùng để theo dõi lén.
- **Đừng coi đây là hệ thống an ninh duy nhất.** Mất điện, mất mạng, máy nóng hay Android tắt app đều làm camera ngừng.

## Giới hạn đã biết

- Mới dùng thật trên một máy là Galaxy Z Fold 4. Các máy khác mới thử trên máy ảo.
- Máy camera khởi động lại thì phải mở app và bấm **Bắt đầu quay**, vì Android không cho app tự bật camera từ nền.
- Mất máy camera là mất hình ghi liên tục. Muốn giữ thì bật chép vào thư viện ảnh hoặc lưu đoạn sang máy xem.
- Nhận người chưa được thử ban đêm và có thể bỏ sót người ở xa hay bị che. Khi bật mục này, hình ghi liên tục vẫn đầy đủ.
- Nhờ máy khác nhận người đã đo trên Galaxy Z Fold 4 với một máy tính giả làm máy hỏi, 16 ảnh mỗi giây trong 5 phút. Chưa thử với nhiều điện thoại thật. Không gọi được máy giúp thì máy camera tự nhận.
- NPU chỉ chạy trên Snapdragon 8 Gen 1 và 8+ Gen 1. Máy khác tự dùng CPU.
- Ứng dụng chỉ có tiếng Việt.

## Chạy trạm trên máy tính

Nếu muốn gom nhiều điện thoại quay bằng trình duyệt về một máy tính:

```bash
go run ./cmd/tram -chu ten@example.com
```

`-chu` là tài khoản Tailscale của bạn. Lần đầu chạy, lệnh in ra đường dẫn đăng nhập. Phần này chưa được thử đủ với mạng Tailscale thật.

## Trong repo có gì

| Thư mục | Nội dung |
|---|---|
| `hub/` | Phần chính viết bằng Go: quyền xem, phát hình WebRTC, ghi hình, xem lại, trang web |
| `tram/`, `mobile/`, `cmd/tram/` | Nối phần chính vào Tailscale, Android và dòng lệnh |
| `retention/` | Quy tắc xoá hình cũ |
| `android/host`, `android/remote` | Hai app Android, viết bằng Kotlin |
| `android/person` | Nhận người bằng LiteRT, chạy trên NPU hoặc CPU |

Chạy test:

```bash
go test ./...
node --test hub/web/*.test.mjs
cd android && ./gradlew :host:testDebugUnitTest :remote:testDebugUnitTest
```

Báo lỗi hay góp ý thì mở issue, nhớ ghi đời máy và bản Android. Đừng gửi hình trong nhà hoặc mã QR còn dùng.

## Giấy phép

Mã trong repo này theo giấy phép [MIT](LICENSE). Vài thành phần có điều kiện riêng:

- **Thư viện NPU của Qualcomm** (`qnn-runtime`, `qnn-litert-delegate`) không phải mã nguồn mở và không nằm trong repo. Giấy phép nằm trong gói tải về. Theo cách tôi hiểu, giấy phép cấm lập kho khuôn mặt từ hình camera và nhận diện cảm xúc ở nơi làm việc, trường học. Hãy tự đọc trước khi phát hành app.
- **Mô hình EfficientDet-Lite0** của Google MediaPipe theo [Apache 2.0](https://huggingface.co/litert-community/MediaPipe-ObjectDetector-EfficientDet-Lite0). Tệp này được tải lúc dựng, không nằm trong repo.
- **Ảnh thử** trong `android/person/src/androidTest/assets` lấy từ bộ COCO, theo Creative Commons Attribution. Nguồn từng ảnh nằm trong `nguon-anh.txt`.

Dự án độc lập, không thuộc Tailscale, Google, Samsung hay Qualcomm.
