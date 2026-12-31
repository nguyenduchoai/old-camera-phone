package ai.bizino.camera.common

import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

private val UNSAFE = Regex("""[\\/:*?"<>|\p{Cc}]""")
private val SPACES = Regex("""\s+""")
private val TIME: DateTimeFormatter = DateTimeFormatter.ofPattern("yyyy-MM-dd HH.mm.ss")
private const val NAME_BYTES = 160 // cả tên tệp chỉ được 255 byte, một chữ có dấu chiếm tới 3

/** Tên tệp mang tên camera do người dùng đặt, nên phải bỏ những dấu mà hệ thống tệp không nhận. */
fun clipName(camera: String, at: Long, zone: ZoneId): String {
    val clean = camera.replace(UNSAFE, " ").replace(SPACES, " ").trim(' ', '.')
    var end = clean.length
    while (clean.substring(0, end).toByteArray().size > NAME_BYTES) end = clean.offsetByCodePoints(end, -1)
    return "${clean.substring(0, end).ifEmpty { "Camera" }} ${TIME.format(Instant.ofEpochMilli(at).atZone(zone))}.mp4"
}

/** Một đoạn đã nằm trong album; [at] là giờ có chuyển động. */
data class Kept(val name: String, val at: Long, val bytes: Long)

/** Những đoạn phải xoá để còn trong [limit] byte: cũ nhất trước, không bao giờ xoá đoạn mới nhất. */
fun tooMany(kept: List<Kept>, limit: Long): List<Kept> {
    var total = kept.sumOf { it.bytes }
    return kept.sortedBy { it.at }.dropLast(1).takeWhile { k ->
        (total > limit).also { total -= k.bytes }
    }
}
