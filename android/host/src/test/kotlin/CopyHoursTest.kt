package ai.bizino.camera.host

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.LocalDateTime
import java.time.ZoneId

/** Giờ chép của máy camera. Cách tính giờ qua đêm và ngày trong tuần đã có ScheduleTest lo. */
class CopyHoursTest {
    private val vn = ZoneId.of("Asia/Ho_Chi_Minh")

    /** Tháng 1 năm 2027: mùng 1 là thứ Sáu. */
    private fun luc(ngay: Int, gio: String) = LocalDateTime.parse("2027-01-%02dT%s".format(ngay, gio)).atZone(vn).toInstant().toEpochMilli()

    /** Bản 0.7 chưa có giờ chép: nâng cấp lên thì phải chép như cũ. Lịch hỏng cũng vậy, thà chép thừa còn hơn mất hình. */
    @Test fun chuaDatGioThiLucNaoCungChep() {
        for (lich in listOf(null, "", "abc", "0000000 22:00-06:00")) {
            for (gio in listOf("00:00:00", "12:00:00", "23:59:59")) assertTrue("lịch «$lich» lúc $gio", wantsCopy(lich, luc(4, gio), vn))
        }
    }

    @Test fun datGioThiTheoDongHoMayCamera() {
        val dem = "1111111 22:00-06:00"
        assertEquals(listOf(false, true, true, false), listOf("21:59:59", "22:00:00", "05:59:59", "06:00:00").map { wantsCopy(dem, luc(4, it), vn) })
        assertEquals("chỉ đêm thứ Sáu", listOf(true, true, false), listOf(luc(1, "23:00:00"), luc(2, "03:00:00"), luc(2, "23:00:00")).map { wantsCopy("0000100 22:00-06:00", it, vn) })
        assertEquals("cùng lúc đó ở Paris là 17 giờ", false, wantsCopy(dem, luc(4, "23:00:00"), ZoneId.of("Europe/Paris")))
    }
}
