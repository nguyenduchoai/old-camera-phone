package ai.bizino.camera.common

import java.time.DayOfWeek
import java.time.Instant
import java.time.LocalTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter

/**
 * Những giờ trong tuần chủ đã chọn: giờ báo chuyển động ở app xem, giờ chép vào thư viện ảnh ở app camera.
 * Không có lịch là lúc nào cũng làm.
 * [to] sớm hơn [from] là kéo sang sáng hôm sau, và cả đêm đó tính theo ngày bắt đầu. Trùng nhau là cả ngày.
 */
data class Schedule(val days: Set<DayOfWeek>, val from: LocalTime, val to: LocalTime) {
    /** [at] là giờ xảy ra chuyển động (mili giây), không phải giờ nhận được tin hay giờ cắt đoạn hình. */
    fun covers(at: Long, zone: ZoneId): Boolean {
        val t = Instant.ofEpochMilli(at).atZone(zone)
        val time = t.toLocalTime()
        val today = t.dayOfWeek in days
        if (from < to) return today && time >= from && time < to
        return today && time >= from || t.dayOfWeek.minus(1) in days && time < to
    }

    /** Dạng chữ để nhớ trong máy, đọc lại bằng [parse]. */
    fun save(): String = DayOfWeek.entries.joinToString("") { if (it in days) "1" else "0" } + " ${clock(from)}-${clock(to)}"

    companion object {
        private val HOUR = DateTimeFormatter.ofPattern("HH:mm")
        private val SAVED = Regex("""([01]{7}) (\d\d:\d\d)-(\d\d:\d\d)""")

        fun clock(t: LocalTime): String = t.format(HOUR)

        /** null khi không đọc được, tức là lúc nào cũng làm: hỏng thiết lập thì thà báo thừa, chép thừa. */
        fun parse(text: String?): Schedule? {
            val (days, from, to) = SAVED.matchEntire(text ?: return null)?.destructured ?: return null
            val chosen = DayOfWeek.entries.filter { days[it.ordinal] == '1' }.toSet()
            if (chosen.isEmpty()) return null
            return runCatching { Schedule(chosen, LocalTime.parse(from), LocalTime.parse(to)) }.getOrNull()
        }
    }
}

/** Tên ngắn trong tuần, thứ Hai trước. */
fun shortName(d: DayOfWeek) = if (d == DayOfWeek.SUNDAY) "CN" else "T${d.value + 1}"

fun describe(s: Schedule): String {
    val days = if (s.days.size == 7) "mọi ngày" else DayOfWeek.entries.filter { it in s.days }.joinToString(transform = ::shortName)
    return "${Schedule.clock(s.from)} đến ${Schedule.clock(s.to)}${if (s.from < s.to) "" else " hôm sau"}, $days"
}
