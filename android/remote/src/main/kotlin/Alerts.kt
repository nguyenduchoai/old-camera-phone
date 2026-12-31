package ai.bizino.camera.remote

/** Một tin báo đã nhận trọn vẹn; data là JSON do Host gửi. */
data class AlertMessage(val id: String, val data: String)

/** Ghép các dòng của đường báo thành tin. Mốc chỉ dời khi đã nhận đủ cả khối, đứt giữa chừng thì hỏi lại được. */
class AlertReader(lastId: String? = null) {
    /** Mốc gửi lại cho Host khi nối lại, để nhận phần đã lỡ. */
    var lastId: String? = lastId
        private set
    private var id: String? = null
    private var data: String? = null
    private var event: String? = null
    private var status: String? = null

    /** Lấy ra tình trạng mới nhất Host đã gửi trọn vẹn, là JSON; null nếu chưa có gì mới từ lần lấy trước. */
    fun takeStatus(): String? = status.also { status = null }

    fun line(text: String): AlertMessage? {
        when {
            text.startsWith("id:") -> id = text.substring(3).trim()
            text.startsWith("event:") -> event = text.substring(6).trim()
            text.startsWith("data:") -> data = text.substring(5).trim()
            text.isEmpty() -> {
                val (i, d) = id to data
                if (event == "status" && d != null) status = d
                id = null
                data = null
                event = null
                if (i == null) return null // dòng trống sau nhịp giữ đường
                lastId = i
                return d?.let { AlertMessage(i, it) }
            }
        }
        return null
    }
}

/** Quyết định tin nào được kêu, để người đi lại trong nhà không làm điện thoại kêu liên hồi. */
class Ringer {
    private companion object {
        const val QUIET = 2 * 60_000L
    }

    private val last = HashMap<String, Long>()

    @Synchronized fun rings(camera: String, now: Long): Boolean {
        val before = last[camera]
        if (before != null && now - before < QUIET) return false
        last[camera] = now
        return true
    }
}

/** Khoảng chờ trước mỗi lần nối lại, tính bằng mili giây. */
class Retry {
    private companion object {
        const val FIRST = 1_000L
        const val MOST = 60_000L
    }

    private var wait = FIRST

    fun next(): Long = wait.also { wait = minOf(wait * 2, MOST) }
    fun connected() { wait = FIRST }
}
