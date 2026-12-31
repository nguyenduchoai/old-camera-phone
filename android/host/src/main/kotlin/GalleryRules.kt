package ai.bizino.camera.host

import ai.bizino.camera.common.Kept
import ai.bizino.camera.common.Schedule
import java.time.Instant
import java.time.ZoneId

private const val MOST = 2L shl 30
private const val RESERVE = 1L shl 30 // đầy máy là camera thôi ghi được

/** Album tự chép được chiếm tối đa bao nhiêu byte, khi nó đang chiếm [used] và máy còn trống [free]. */
fun albumLimit(used: Long, free: Long): Long = (used + free - RESERVE).coerceIn(0, MOST)

data class Today(val clips: Int, val bytes: Long)

/** Những đoạn từ nửa đêm tới giờ, để chủ ước được mỗi ngày tốn chừng nào dung lượng Google. */
fun today(kept: List<Kept>, now: Long, zone: ZoneId): Today {
    val midnight = Instant.ofEpochMilli(now).atZone(zone).toLocalDate().atStartOfDay(zone).toInstant().toEpochMilli()
    val clips = kept.filter { it.at in midnight..now }
    return Today(clips.size, clips.sumOf { it.bytes })
}

/** Chuyển động lúc [at] có nằm trong giờ chép không. [hours] là lịch đã nhớ trong máy, null là chưa đặt. */
fun wantsCopy(hours: String?, at: Long, zone: ZoneId): Boolean = Schedule.parse(hours)?.covers(at, zone) ?: true
