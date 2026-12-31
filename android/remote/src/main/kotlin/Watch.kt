package ai.bizino.camera.remote

import android.os.SystemClock
import java.net.HttpURLConnection
import java.net.URL
import kotlin.concurrent.thread

/** Tình trạng đường báo của một Host, để người dùng biết lúc nào không trông vào nó được. */
enum class Link { CONNECTING, WATCHING, LOST, REFUSED, OLD_HOST }

/** Giữ một kết nối tới Host và kể lại những gì nghe được cho [out]. */
class Watch(val host: SavedHost, private val hosts: Hosts, private val out: Out) {
    /** Mọi hàm được gọi từ luồng riêng của kết nối này. */
    interface Out {
        fun changed()
        fun arrived(batch: List<AlertMessage>)
        /** Toàn bộ trục trặc Host đang có, dạng JSON. */
        fun status(json: String)
        /** Mất hẳn Host; [heardAt] là giờ đồng hồ lần cuối còn nghe được, null là từ lúc app chạy chưa nghe được lần nào. */
        fun lost(heardAt: Long?)
        /** Vừa liên lạc được; [gone] là đã mất bao lâu, null nếu lần này chưa từng báo mất. */
        fun back(gone: Long?)
        fun online(): Boolean
        /** Đang thử lại để biết chắc có mất hẳn không: máy phải thức cho tới khi có kết luận. */
        fun confirming(on: Boolean)
    }

    private companion object {
        /** Host gửi nhịp 2 phút một lần; quá mức này mà im thì đường đã chết. */
        const val SILENCE = 150_000
        /** Lúc đang chờ biết chắc thì thử dày hơn, kẻo tin mất camera trễ thêm cả phút. */
        const val CONFIRM = 20_000L
        /** Vừa có mạng lại thì tin lỡ tới dồn dập: gom lại, vì Android bỏ bớt thông báo gửi quá dày. */
        const val GATHER = 300L
    }

    private val lock = Object()
    private val retry = Retry()
    private val outage = Outage()
    private var heardAt: Long? = null
    @Volatile private var stopped = false
    @Volatile private var connection: HttpURLConnection? = null
    @Volatile private var heard = SystemClock.elapsedRealtime()
    @Volatile var link = Link.CONNECTING
        private set

    fun start() = thread(name = "bao ${host.url}") {
        while (!stopped) {
            val end = try {
                listen()
            } catch (e: Exception) {
                Link.LOST
            }
            connection?.disconnect()
            connection = null
            if (stopped) break
            tell(end)
            if (end == Link.LOST) lost() else reached() // Host từ chối tức là Host vẫn sống
            val pause = retry.next().let { if (outage.confirming) minOf(it, CONFIRM) else it }
            synchronized(lock) { if (!stopped) lock.wait(pause) }
        }
        out.confirming(false)
    }

    fun stop() {
        stopped = true
        cut()
    }

    /** Vừa có mạng, hoặc máy vừa thức: nối lại ngay thay vì chờ hết giờ, và bỏ đường đã im quá lâu. */
    fun nudge() {
        if (connection == null) synchronized(lock) { lock.notifyAll() }
        else if (SystemClock.elapsedRealtime() - heard > SILENCE) cut()
    }

    private fun cut() {
        synchronized(lock) { lock.notifyAll() }
        thread { runCatching { connection?.disconnect() } } // đóng kết nối cũng là việc mạng, không làm trên luồng giao diện
    }

    private fun tell(now: Link) {
        if (link == now) return
        link = now
        out.changed()
    }

    private fun lost() {
        if (outage.failed(SystemClock.elapsedRealtime(), out.online())) out.lost(heardAt)
        out.confirming(outage.confirming)
    }

    private fun reached() {
        val now = System.currentTimeMillis()
        // Lần thử hỏng đầu tiên tới sau lần cuối còn nghe được vài phút, nên phải tính từ lúc còn nghe được.
        out.back(outage.connected(SystemClock.elapsedRealtime())?.let { gone -> heardAt?.let { maxOf(now - it, gone) } ?: gone })
        out.confirming(false)
    }

    private fun listen(): Link {
        val c = URL("${host.url}/api/alerts").openConnection() as HttpURLConnection
        heard = SystemClock.elapsedRealtime()
        connection = c
        c.connectTimeout = 10_000
        c.readTimeout = SILENCE
        c.instanceFollowRedirects = false
        hosts.mark(host.url)?.let { c.setRequestProperty("Last-Event-ID", it) }
        when (c.responseCode) {
            200 -> Unit
            403 -> return Link.REFUSED
            404 -> return Link.OLD_HOST
            else -> return Link.LOST
        }
        val reader = AlertReader()
        val batch = ArrayList<AlertMessage>()
        val input = c.inputStream.bufferedReader()
        try {
            while (!stopped) {
                val line = input.readLine() ?: return Link.LOST
                heard = SystemClock.elapsedRealtime()
                retry.connected()
                if (link != Link.WATCHING) reached()
                heardAt = System.currentTimeMillis()
                tell(Link.WATCHING)
                reader.line(line)?.let(batch::add)
                reader.takeStatus()?.let { if (!stopped) out.status(it) }
                if (line.isNotEmpty() || input.ready()) continue
                if (batch.isNotEmpty()) {
                    Thread.sleep(GATHER)
                    if (input.ready()) continue
                }
                deliver(batch, reader)
            }
        } finally {
            deliver(batch, reader)
        }
        return Link.LOST
    }

    /** Báo xong mới ghi mốc: app bị tắt đúng lúc này thì lần sau báo lại, còn hơn là mất tin. */
    private fun deliver(batch: MutableList<AlertMessage>, reader: AlertReader) {
        if (stopped) return
        if (batch.isNotEmpty()) out.arrived(batch.toList())
        batch.clear()
        reader.lastId?.let { hosts.setMark(host.url, it) }
    }
}
