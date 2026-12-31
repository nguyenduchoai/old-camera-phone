package ai.bizino.camera.host

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class FrameClockTest {
    private var real = 5_000_000L
    private val clock = FrameClock { real }
    private fun khung(us: Long, sau: Long = 50_000): Long {
        real += sau
        return clock.steady(us)
    }

    @Test fun chayDeuThiGiuNguyenKhoangCach() {
        val a = khung(900_000_000)
        assertEquals(50_000, khung(900_050_000) - a)
        assertEquals(40_000, khung(900_090_000, 60_000) - a - 50_000) // giờ máy ảnh chính xác hơn giờ nhận
    }

    @Test fun doiOngKinhCoMocGioKhac() {
        val a = khung(900_000_000)
        val b = khung(1_000, 800_000)
        assertEquals(800_000, b - a)
        assertEquals(50_000, khung(51_000) - b)
    }

    @Test fun tamDungLauThiGioNhayDungBangDo() {
        val a = khung(900_000_000)
        assertEquals(60_000_000, khung(960_000_000, 60_000_000) - a)
    }

    @Test fun khungTrungGioVanTien() {
        val a = khung(900_000_000)
        assertTrue(khung(900_000_000, 10) > a)
    }
}
