package ai.bizino.camera.host

import ai.bizino.camera.common.hostAddress
import java.net.URI
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

/** Một máy khác đang được hiện trên màn này. [name] là tên biết được lần cuối, để lúc mất máy vẫn ghi đúng tên. */
data class WallCamera(val url: String, val name: String)

enum class Added { OK, NOT_HOST, SELF, ALREADY }

data class Adding(val list: List<WallCamera>, val result: Added)

/** Thêm máy theo địa chỉ in dưới mã QR của nó. [own] là địa chỉ của chính máy này. */
fun addCamera(list: List<WallCamera>, text: String, own: String): Adding {
    val url = hostAddress(text) ?: return Adding(list, Added.NOT_HOST)
    if (url == own) return Adding(list, Added.SELF)
    if (list.any { it.url == url }) return Adding(list, Added.ALREADY)
    return Adding(list + WallCamera(url, URI(url).host), Added.OK)
}

/** Mỗi máy một dòng, để hỏng một dòng thì các dòng khác vẫn đọc được. */
fun saveCameras(list: List<WallCamera>): String = list.joinToString("\n") { "${it.url}\t${it.name.replace(Regex("\\s+"), " ")}" }

/** Kiểm lại địa chỉ khi đọc: app sẽ tự gọi tới những địa chỉ này. */
fun readCameras(text: String?): List<WallCamera> = text.orEmpty().lines().mapNotNull { line ->
    val parts = line.split('\t')
    if (parts.size == 2 && hostAddress(parts[0]) == parts[0]) WallCamera(parts[0], parts[1]) else null
}

data class Grid(val columns: Int, val rows: Int)

/** Lưới đều cho [count] ô trên màn hình ngang. */
fun gridFor(count: Int): Grid {
    var columns = 1
    while (columns * columns < count) columns++
    return Grid(columns, (count + columns - 1) / columns)
}

/** Chữ hiện trên một ô; null khi đang có hình bình thường. [since] là lúc bắt đầu tình trạng này, theo giờ đồng hồ. */
fun tileText(state: String, since: Long, now: Long, zone: ZoneId): String? = when (state) {
    "live" -> null
    "paused" -> "Đang tạm dừng quay"
    "no_picture" -> "Camera không gửi hình"
    "refused" -> "Máy này chưa cho xem"
    "lost" -> {
        val t = Instant.ofEpochMilli(since).atZone(zone)
        val today = t.toLocalDate() == Instant.ofEpochMilli(now).atZone(zone).toLocalDate()
        "Mất kết nối từ " + t.format(DateTimeFormatter.ofPattern(if (today) "HH:mm" else "HH:mm 'ngày' d/M"))
    }
    else -> "Đang nối"
}

/** Có được để hình trên ô không. Hình cũ đứng im trông y như đang xem trực tiếp. */
fun tileShowsPicture(state: String): Boolean = state == "live"

/** Ô nào đang lớn. [now] là đồng hồ chỉ tăng của máy, tính bằng mili giây. */
class Wall(private var cameras: List<String>) {
    companion object {
        /** Camera của chính máy này. */
        const val OWN = ""

        /** Dài hơn nhịp báo của máy camera (MotionDetector nghỉ 30 giây giữa hai lần), không thì cảnh động liên tục làm hình nhảy qua nhảy lại. */
        const val HOLD = 40_000L
    }

    private class Move(val from: Long, val until: Long)

    /** Đang xem lưới đều, không có ô nào lớn. */
    var even = false
    private var home = OWN
    private var keepUntil = Long.MIN_VALUE // vừa bấm chọn thì chưa ai được chiếm chỗ
    private var visitor: String? = null // ô đang tạm lên lớn vì có chuyển động
    private val moves = HashMap<String, Move>()

    fun set(cameras: List<String>) {
        this.cameras = cameras
        moves.keys.retainAll { known(it) }
        if (!known(home)) home = OWN
    }

    fun pick(camera: String, now: Long) {
        home = camera
        keepUntil = now + HOLD
        visitor = null
        even = false
    }

    fun motion(camera: String, now: Long) {
        if (!known(camera)) return
        moves[camera] = Move(moves[camera]?.takeIf { now < it.until }?.from ?: now, now + HOLD)
    }

    /** Mất máy thì không giữ chỗ cho một ô trống. */
    fun gone(camera: String) { moves.remove(camera) }

    fun big(now: Long): String {
        if (now < keepUntil) return home
        val active = moves.filterValues { now < it.until }
        if (visitor !in active) visitor = active.minByOrNull { it.value.from }?.key
        return visitor ?: home
    }

    fun moving(now: Long): Set<String> = moves.filterValues { now < it.until }.keys

    private fun known(camera: String) = camera == OWN || camera in cameras
}
