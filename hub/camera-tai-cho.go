package hub

import (
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
)

// LocalCameraID không trùng được với mã thiết bị của Tailscale vì mã đó luôn có chữ hoa và số.
const LocalCameraID = "host"

const rtpPayload = 1188 // gói 1200 byte cả phần đầu, vừa đường hầm Tailscale

// LocalCamera là camera nằm ngay trong máy chạy trạm: hình đi thẳng trong bộ nhớ, không qua mạng.
// Từ đó trở đi (người xem, ghi hình, điều khiển, sự kiện) nó giống hệt camera nối từ xa.
type LocalCamera struct {
	h *Hub
	s *session

	mu       sync.Mutex // máy ảnh và app gọi từ nhiều luồng
	feed     *feed
	closed   bool
	payload  codecs.H264Payloader
	seq      uint16
	sps, pps []byte
}

// LocalDriver là phía app: làm lệnh và nén khung đầy đủ khi được xin.
type LocalDriver struct {
	Control  func(action string, value any) error
	Keyframe func()
	// Helped nhận tên máy đang nhận người giúp máy này, lúc mở và mỗi khi đổi; rỗng là không có. Phải trả về ngay.
	Helped func(name string)
}

func (h *Hub) OpenLocalCamera(name string, rotation int, d LocalDriver) (*LocalCamera, error) {
	if !validRotation(rotation) {
		return nil, errRotation
	}
	s := newSession(nil)
	s.rotation.Store(int64(rotation))
	h.mu.Lock()
	cam, _ := h.cameras.get(LocalCameraID) // vùng canh đã đặt phải còn sau khi mở lại app
	cam.ID, cam.Name, cam.Approved, cam.Rotation = LocalCameraID, name, true, rotation
	err := h.cameras.put(cam)
	old := h.sessions[LocalCameraID]
	if err == nil {
		h.sessions[LocalCameraID] = s
	}
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if old != nil {
		old.close()
	}
	c := &LocalCamera{h: h, s: s}
	c.feed = h.openFeed(LocalCameraID, s, webrtc.RTPCodecCapability{
		MimeType: webrtc.MimeTypeH264, ClockRate: clockRate,
		SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
	})
	if c.feed == nil {
		h.endSession(LocalCameraID, s)
		return nil, errors.New("không mở được luồng hình")
	}
	go s.sendKeyframeRequests(func() error { d.Keyframe(); return nil })
	go func() { // trạm tắt thì tệp đang ghi phải được đóng, không chờ app
		<-s.done
		c.Close()
	}()
	s.openControl(func(b []byte) error {
		var cmd command
		if err := json.Unmarshal(b, &cmd); err != nil {
			return err
		}
		go func() { // làm lệnh có thể mất vài giây, người gọi còn chờ có hạn
			r := map[string]any{"type": "reply", "id": cmd.ID, "ok": true}
			if err := d.Control(cmd.Action, cmd.Value); err != nil {
				r["ok"], r["error"] = false, err.Error()
			}
			b, _ := json.Marshal(r)
			s.fromPhone(b)
		}()
		return nil
	})
	go h.greetMotion(LocalCameraID, s)
	h.helping.tell(d.Helped)
	return c, nil
}

var errRotation = errors.New("góc xoay phải là 0, 90, 180 hoặc 270")

func validRotation(d int) bool { return d == 0 || d == 90 || d == 180 || d == 270 }

// SetRotation đổi góc xoay: ống kính trước và sau thường được gắn ngược chiều nhau.
func (c *LocalCamera) SetRotation(degrees int) error {
	if !validRotation(degrees) {
		return errRotation
	}
	if c.s.rotation.Swap(int64(degrees)) == int64(degrees) {
		return nil
	}
	c.s.requestKeyframe() // đoạn ghi mang góc mới bắt đầu từ khung đầy đủ kế tiếp
	c.h.mu.Lock()
	defer c.h.mu.Unlock()
	cam, _ := c.h.cameras.get(LocalCameraID)
	cam.Rotation = degrees
	return c.h.cameras.put(cam)
}

// WriteFrame nhận một khung H.264 dạng Annex B từ bộ nén của máy. at là giờ của khung, tăng dần.
func (c *LocalCamera) WriteFrame(annexB []byte, at time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	frame := c.withParameters(annexB)
	if frame == nil {
		return
	}
	parts := c.payload.Payload(rtpPayload, frame)
	for i, p := range parts {
		c.seq++
		c.feed.write(&rtp.Packet{
			Header: rtp.Header{Version: 2, SequenceNumber: c.seq, SSRC: 1, Marker: i == len(parts)-1,
				Timestamp: uint32(uint64(at.Microseconds()) * clockRate / 1e6)},
			Payload: p,
		})
	}
}

// withParameters ghép khai báo SPS, PPS vào trước mỗi khung đầy đủ: Android chỉ đưa khai báo
// một lần lúc bật máy, còn người vào xem giữa chừng thì cần có nó. Trả nil nếu chưa có gì để gửi.
func (c *LocalCamera) withParameters(annexB []byte) []byte {
	var picture, key, declared bool
	eachNAL(annexB, func(nal []byte) {
		switch nal[0] & 31 {
		case 7:
			c.sps, declared = append([]byte(nil), nal...), true
		case 8:
			c.pps = append([]byte(nil), nal...)
		case 5:
			picture, key = true, true
		case 1:
			picture = true
		}
	})
	if !picture {
		return nil
	}
	if !key || declared || c.sps == nil || c.pps == nil {
		return annexB
	}
	start := []byte{0, 0, 0, 1}
	out := make([]byte, 0, len(annexB)+len(c.sps)+len(c.pps)+8)
	for _, b := range [][]byte{start, c.sps, start, c.pps, annexB} {
		out = append(out, b...)
	}
	return out
}

// eachNAL duyệt các khối giữa những dấu 00 00 01.
func eachNAL(b []byte, fn func([]byte)) {
	begin := -1
	for i := 0; i+3 <= len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 || b[i+2] != 1 {
			continue
		}
		if begin >= 0 {
			end := i
			if b[end-1] == 0 { // dấu dài bốn byte
				end--
			}
			if end > begin {
				fn(b[begin:end])
			}
		}
		begin = i + 3
		i += 2
	}
	if begin >= 0 && begin < len(b) {
		fn(b[begin:])
	}
}

// SetState báo tình trạng máy ảnh cho người xem; false là tin không hợp lệ và bị bỏ qua.
func (c *LocalCamera) SetState(st CameraState) bool {
	if !st.valid() {
		return false
	}
	c.s.mu.Lock()
	c.s.control.state = &st
	c.s.mu.Unlock()
	return true
}

// Motion lưu một sự kiện chuyển động kèm ảnh JPEG.
func (c *LocalCamera) Motion(jpeg []byte) error {
	_, err := c.h.events.add(LocalCameraID, time.Now(), jpeg)
	return err
}

func (c *LocalCamera) Close() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		c.feed.close()
	}
	c.mu.Unlock()
	c.h.endSession(LocalCameraID, c.s)
}
