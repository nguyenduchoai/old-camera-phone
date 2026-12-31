package ai.bizino.camera.remote

/** Quyết định lúc nào thì coi là mất hẳn Host, để mạng chập chờn vài giây không làm điện thoại kêu. */
class Outage {
    private companion object {
        const val SURE = 3 * 60_000L
        /** Máy ngủ sâu thì hai lần thử có thể cách nhau mười phút, nên chỉ nhìn đồng hồ là chưa đủ. */
        const val TRIES = 3
    }

    private var since: Long? = null
    private var tries = 0
    private var told = false

    /** Đang mất mà chưa đủ căn cứ để báo. */
    val confirming: Boolean get() = since != null && !told

    /** Vừa thử nối mà không được; [online] là máy này có mạng. Trả về true đúng một lần, khi tới lúc phải báo. */
    fun failed(now: Long, online: Boolean): Boolean {
        if (told) return false
        if (!online) { // chính máy này mất mạng thì không biết gì về Host cả
            since = null
            tries = 0
            return false
        }
        val start = since ?: now.also { since = it }
        tries++
        told = tries >= TRIES && now - start >= SURE
        return told
    }

    /** Vừa nối được. Trả về số mili giây đã mất nếu trước đó đã báo mất, còn không thì null. */
    fun connected(now: Long): Long? {
        val gone = if (told) now - since!! else null
        since = null
        tries = 0
        told = false
        return gone
    }
}

/** Một trục trặc Host đang báo. */
data class Problem(val cameraId: String, val camera: String, val kind: String)

/** So danh sách trục trặc Host vừa gửi với lần trước. */
class Problems {
    private companion object {
        val LOUD = setOf("no_picture", "too_hot", "unplugged", "low_battery")
        /** Máy đã tự xử lý, chỉ cần cho biết. */
        val SOFT = setOf("hot")
    }

    /** ring: báo có tiếng; quiet: báo im lặng; over: đã hết, gỡ thông báo. */
    data class Change(val ring: List<Problem> = emptyList(), val quiet: List<Problem> = emptyList(), val over: List<Problem> = emptyList())

    private var last = emptyMap<Pair<String, String>, Problem>()

    fun update(now: List<Problem>): Change {
        val known = now.filter { it.kind in LOUD || it.kind in SOFT }.associateBy { it.cameraId to it.kind }
        val fresh = (known - last.keys).values
        val over = (last - known.keys).values.toList()
        last = known
        return Change(fresh.filter { it.kind in LOUD }, fresh.filter { it.kind in SOFT }, over)
    }
}
