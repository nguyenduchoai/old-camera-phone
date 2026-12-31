package hub

import (
	"embed"
	"net/http"
	"path"
)

// Liệt kê từng loại tệp để tệp test nằm cạnh không bị phục vụ ra ngoài.
//
//go:embed web/*.html web/*.css web/*.js web/*.svg
var webFiles embed.FS

// Trang chỉ được chạy mã của chính trạm: tên camera hay lý do từ điện thoại
// có lọt mã lạ vào trang thì trình duyệt cũng không chạy.
const contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob:; " +
	"media-src 'self' blob:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func servePage(name string) func(http.ResponseWriter, *http.Request, access) {
	return func(w http.ResponseWriter, r *http.Request, _ access) {
		http.ServeFileFS(w, r, webFiles, "web/"+name)
	}
}

func (h *Hub) handleHome(w http.ResponseWriter, r *http.Request, a access) {
	if !a.view { // máy camera không xem được gì, đưa thẳng về trang của nó
		http.Redirect(w, r, "/camera", http.StatusSeeOther)
		return
	}
	servePage("xem.html")(w, r, a)
}

// playbackPage đứng riêng để gửi được đường dẫn tới đúng một thời điểm.
var playbackPage = servePage("xem-lai.html")

func (h *Hub) handleAsset(w http.ResponseWriter, r *http.Request, a access) {
	switch path.Ext(r.PathValue("file")) {
	case ".js", ".css", ".svg":
		servePage(r.PathValue("file"))(w, r, a)
	default:
		http.NotFound(w, r)
	}
}

// handleInviteAsset chỉ đưa những tệp trang nhận mời cần. Người chưa được mời không lấy được
// các tệp còn lại của trạm.
func (h *Hub) handleInviteAsset(w http.ResponseWriter, r *http.Request, a access) {
	switch f := r.PathValue("file"); f {
	case "moi.js", "chung.js", "style.css", "icon.svg":
		servePage(f)(w, r, a)
	default:
		http.NotFound(w, r)
	}
}

// handleMe cho trang web biết máy này được làm gì, để không bày nút bấm vào là bị từ chối.
func (h *Hub) handleMe(w http.ResponseWriter, r *http.Request, a access) {
	out := struct {
		Name     string  `json:"name"`
		View     bool    `json:"view"`
		Manage   bool    `json:"manage"`
		Register bool    `json:"register"`
		Camera   *Camera `json:"camera"`
	}{a.NodeName, a.view, a.manage, a.register, nil}
	h.mu.Lock()
	if cam, ok := h.cameras.get(a.NodeID); ok {
		out.Camera = &cam
	}
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}
