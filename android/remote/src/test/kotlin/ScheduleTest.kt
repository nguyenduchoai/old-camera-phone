package ai.bizino.camera.remote

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.DayOfWeek
import java.time.DayOfWeek.FRIDAY
import java.time.DayOfWeek.MONDAY
import java.time.DayOfWeek.SATURDAY
import java.time.DayOfWeek.SUNDAY
import java.time.LocalDateTime
import java.time.LocalTime
import java.time.ZoneId

/** Lịch chỉ áp cho tin chuyển động. Mất camera, mất điện, nóng máy thì giờ nào cũng báo. */
class ScheduleTest {
    private val vn = ZoneId.of("Asia/Ho_Chi_Minh")
    private val moiNgay = DayOfWeek.entries.toSet()

    private fun lich(tu: String, den: String, ngay: Set<DayOfWeek> = moiNgay) = Schedule(ngay, LocalTime.parse(tu), LocalTime.parse(den))
    /** Tháng 1 năm 2027: mùng 1 là thứ Sáu. */
    private fun luc(ngay: Int, gio: String, vung: ZoneId = vn) = LocalDateTime.parse("2027-01-%02dT%s".format(ngay, gio)).atZone(vung).toInstant().toEpochMilli()
    private fun Schedule.bao(ngay: Int, gio: String) = covers(luc(ngay, gio), vn)

    @Test fun trongNgay() {
        val l = lich("08:00", "17:30")
        assertEquals(listOf(false, true, true, true, false, false),
            listOf("07:59:59", "08:00:00", "12:00:00", "17:29:59", "17:30:00", "23:00:00").map { l.bao(4, it) })
    }

    @Test fun quaDem() {
        val l = lich("22:00", "06:00")
        assertEquals(listOf(false, true, true, true, true, false, false),
            listOf("21:59:59", "22:00:00", "23:59:59", "00:00:00", "05:59:59", "06:00:00", "12:00:00").map { l.bao(4, it) })
    }

    @Test fun demTinhTheoNgayBatDau() {
        val l = lich("22:00", "06:00", setOf(FRIDAY))
        assertTrue("tối thứ Sáu", l.bao(1, "23:00:00"))
        assertTrue("rạng sáng thứ Bảy vẫn là đêm thứ Sáu", l.bao(2, "03:00:00"))
        assertFalse("rạng sáng thứ Sáu là đêm thứ Năm", l.bao(1, "03:00:00"))
        assertFalse("tối thứ Bảy", l.bao(2, "23:00:00"))
        // Chủ nhật sang thứ Hai: chỗ dễ sai khi lùi một ngày.
        assertTrue("rạng sáng thứ Hai là đêm Chủ nhật", lich("22:00", "06:00", setOf(SUNDAY)).bao(4, "03:00:00"))
    }

    @Test fun chiNhungNgayDaChon() {
        val l = lich("08:00", "17:00", setOf(MONDAY, SATURDAY))
        assertEquals(listOf(false, true, false, true), listOf(1, 2, 3, 4).map { l.bao(it, "10:00:00") })
    }

    @Test fun trungGioLaCaNgay() {
        val l = lich("07:00", "07:00", setOf(SATURDAY))
        assertEquals(listOf(true, true, true), listOf("07:00:00", "12:00:00", "23:59:59").map { l.bao(2, it) })
        assertTrue("tới 7 giờ sáng hôm sau", l.bao(3, "06:59:59"))
        assertFalse(l.bao(2, "06:59:59"))
        assertFalse(l.bao(3, "07:00:00"))
    }

    /** Host gửi giờ quốc tế; người dùng đặt theo đồng hồ trên máy mình. */
    @Test fun theoGioCuaMayXem() {
        val l = lich("22:00", "06:00")
        val at = luc(4, "23:00:00")
        assertTrue(l.covers(at, vn))
        assertFalse("cùng lúc đó ở Paris là 17 giờ", l.covers(at, ZoneId.of("Europe/Paris")))
    }

    @Test fun nhoVaDocLai() {
        for (l in listOf(lich("22:00", "06:00"), lich("00:00", "23:59", setOf(SUNDAY)), lich("07:05", "07:05", setOf(MONDAY, FRIDAY)))) {
            assertEquals(l, Schedule.parse(l.save()))
        }
    }

    /** Đọc sai mà ra lịch rỗng thì máy im luôn, không ai biết. */
    @Test fun hongThiLucNaoCungBao() {
        val dung = lich("22:00", "06:00").save()
        assertEquals("bản đúng phải đọc được", lich("22:00", "06:00"), Schedule.parse(dung))
        for (s in listOf(null, "", "abc", "22:00-06:00", dung.dropLast(3), dung.replace("22", "25"), "$dung x")) assertNull("đọc «$s»", Schedule.parse(s))
        assertNull("không chọn ngày nào", Schedule.parse(lich("22:00", "06:00", emptySet()).save()))
    }
}
