package ai.bizino.camera.remote

import ai.bizino.camera.common.clipName
import java.net.URLDecoder
import java.net.URLEncoder
import java.time.ZoneId

/** Khi nào tự lưu đoạn hình có chuyển động về máy này. */
enum class Saving {
    OFF, WIFI, ALWAYS;

    fun allows(wifi: Boolean): Boolean = this == ALWAYS || this == WIFI && wifi
    fun save(): String = name

    companion object {
        /** Không đọc được thì tắt: không tự ý tốn 4G và bộ nhớ của người dùng. */
        fun parse(text: String?): Saving = entries.firstOrNull { it.name == text } ?: OFF
    }
}

/** Đoạn hình của một lần chuyển động; [at] là giờ có chuyển động, tính bằng mili giây. */
data class Clip(val host: String, val cameraId: String, val camera: String, val at: Long) {
    val from: Long get() = at - 5_000
    val to: Long get() = at + 20_000

    fun name(zone: ZoneId): String = clipName(camera, at, zone)
}

/** ALL: Host gửi trọn. PART: đứt giữa chừng, nên hỏi lại. NOTHING: Host không có đoạn này. */
enum class Got { ALL, PART, NOTHING }

/** Những đoạn còn phải lấy. [saved] là chữ do [save] trả về lần trước. */
class ClipQueue(saved: String? = null) {
    private companion object {
        const val MOST = 50
        const val RETRY = 60_000L
        const val KEEP = 24 * 3_600_000L
    }

    private class Item(val clip: Clip) {
        var after = 0L // chưa thử lại trước giờ này
        var busy = false
        val key get() = Triple(clip.host, clip.cameraId, clip.at)
    }

    private val items = saved.orEmpty().lines().mapNotNullTo(ArrayList(), ::read)

    val empty: Boolean get() = items.isEmpty()

    fun add(clip: Clip) {
        val item = Item(clip)
        if (items.any { it.key == item.key }) return
        items += item
        if (items.size > MOST) items.filter { !it.busy }.minByOrNull { it.clip.at }?.let(items::remove)
    }

    /** Đoạn nên lấy lúc này, mới nhất trước; phải báo lại bằng [done]. */
    fun take(now: Long): Clip? {
        items.removeAll { !it.busy && now - it.clip.at > KEEP }
        return items.filter { !it.busy && it.after <= now }.maxByOrNull { it.clip.at }?.also { it.busy = true }?.clip
    }

    fun done(clip: Clip, got: Got, now: Long) {
        val item = items.firstOrNull { it.key == Item(clip).key } ?: return
        if (got != Got.PART) items.remove(item)
        else {
            item.busy = false
            item.after = now + RETRY
        }
    }

    /** Gồm cả đoạn đang tải dở: app bị tắt lúc đó thì lần sau lấy lại. */
    fun save(): String = items.joinToString("\n") { i ->
        i.clip.run { listOf(host, cameraId, camera, at.toString()) }.joinToString(" ") { URLEncoder.encode(it, "UTF-8") }
    }

    private fun read(line: String): Item? = runCatching {
        val (host, cameraId, camera, at) = line.split(' ').map { URLDecoder.decode(it, "UTF-8") }
        Item(Clip(host, cameraId, camera, at.toLong()))
    }.getOrNull()
}

/** Đo phần đầu của tệp MP4 đang tải về mà phát được: phần khai báo và những mảnh hình đã về trọn. */
class PlayablePart {
    var length = 0L
        private set
    private var read = 0L
    private var left = 0L // còn bao nhiêu byte của khối đang đọc
    private val head = ByteArray(8)
    private var headSize = 0
    private var broken = false
    private var described = false
    private var indexed = false

    fun feed(bytes: ByteArray, count: Int = bytes.size) {
        var i = 0
        while (i < count && !broken) {
            if (left > 0) {
                val n = minOf(left, (count - i).toLong())
                i += n.toInt()
                read += n
                left -= n
            } else {
                head[headSize++] = bytes[i++]
                read++
                if (headSize < head.size) continue
                headSize = 0
                left = head.take(4).fold(0L) { n, b -> n shl 8 or (b.toLong() and 0xff) } - head.size
            }
            if (left < 0) broken = true
            else if (left == 0L) boxEnded()
        }
    }

    private fun boxEnded() {
        when (String(head, 4, 4, Charsets.US_ASCII)) {
            "moov" -> described = true
            "moof" -> indexed = true
            "mdat" -> {
                if (described && indexed) length = read
                indexed = false
            }
        }
    }
}

typealias Kept = ai.bizino.camera.common.Kept

fun tooMany(kept: List<Kept>, limit: Long): List<Kept> = ai.bizino.camera.common.tooMany(kept, limit)
