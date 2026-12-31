package ai.bizino.camera.host

import ai.bizino.camera.mobile.Host
import ai.bizino.camera.mobile.Remote
import ai.bizino.camera.mobile.Tile
import android.os.Handler
import android.os.Looper
import android.view.Surface
import kotlin.concurrent.thread

/** Nối một máy khác với ô của nó. Mọi hàm công khai gọi từ luồng giao diện. */
class RemoteTile(val url: String, private val view: TileView, private val out: Out) : Tile {
    /** Được gọi trên luồng giao diện. */
    interface Out {
        fun named(url: String, name: String)
        fun changed(url: String, state: String)
        fun moved(url: String)
    }

    private val main = Handler(Looper.getMainLooper())
    @Volatile private var remote: Remote? = null
    @Volatile private var picture: LivePicture? = null
    private var surface: Surface? = null
    private var closed = false

    /** Máy mở nén không nổi: hình vẫn tới nhưng không hiện được. */
    var broken = false
        private set
    var state = "connecting"
        private set

    init {
        view.drawFrom { s ->
            surface = s
            if (s == null) stopPicture() else startPicture()
        }
    }

    fun open(host: Host) {
        remote = host.watch(url, this)
    }

    fun close() {
        closed = true
        view.drawFromNobody()
        stopPicture()
        remote?.let { r -> thread(name = "dong-o") { r.close() } } // chờ mạng buông tay, không làm trên luồng giao diện
        remote = null
    }

    private fun startPicture() {
        val s = surface ?: return
        if (picture != null || closed) return
        broken = false
        picture = LivePicture(s, { remote?.requestKeyframe() }, { size -> main.post { view.pictureSize(size) } }, { main.post { broken = true; out.changed(url, state) } })
        remote?.requestKeyframe()
    }

    private fun stopPicture() {
        picture?.release()
        picture = null
    }

    private fun onMain(work: () -> Unit) { main.post { if (!closed) work() } }

    // ---- trạm gọi vào, từ luồng của Go ----

    override fun info(name: String, rotation: Long) = onMain {
        view.turnTo(rotation.toInt())
        out.named(url, name)
    }

    override fun state(state: String) = onMain {
        this.state = state
        out.changed(url, state)
    }

    override fun picture(data: ByteArray, micros: Long) { picture?.frame(data, micros) }

    override fun motion() = onMain { out.moved(url) }
}
